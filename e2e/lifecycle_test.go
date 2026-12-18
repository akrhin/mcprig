package e2e

// Lifecycle suite: a real panel process supervises a real set process, which
// talks to a real stdio downstream. No E2E_BASE: everything is built and
// started here, so the gate runs without a prepared environment.
//
//	go test ./e2e -run TestLifecycle -v

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/manager"
	"github.com/akrhin/mcprig/internal/platform"
)

type lifecycle struct {
	t        *testing.T
	dir      string
	bin      string
	panel    string // base URL
	cmd      *exec.Cmd
	client   *http.Client
	stopWait time.Duration // переопределяет defaultStopWait в тестах harness
}

// defaultStopWait — запас в 3 с сверх DefaultShutdownBudget панели, иначе
// SIGKILL приходит посреди штатной остановки.
const defaultStopWait = manager.DefaultShutdownBudget + 3*time.Second

func TestLifecycleStartServeStop(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	fixture := l.build("./cmd/testmcp", "testmcp")
	l.post("/api/servers", map[string]any{"name": "fix", "command": []string{fixture}}, http.StatusCreated)
	created := l.post("/api/sets", map[string]any{"name": "life", "servers": []string{"fix"}}, http.StatusCreated)
	port := int(created["port"].(float64))
	// Панель в e2e выдаёт наборы из тестового диапазона: 9100–9199 на машине
	// разработчика занимает живой стенд.
	if port < 9200 || port > 9299 {
		t.Fatalf("порт набора %d вне тестового диапазона 9200–9299", port)
	}
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if len(token) != 48 {
		t.Fatalf("ключ не 48 hex: %q", token)
	}

	started := l.post("/api/sets/life/start", nil, http.StatusOK)
	if running, _ := started["running"].(bool); !running {
		t.Fatalf("набор не запустился: %v", started)
	}
	pid := int(started["pid"].(float64))
	if pid <= 0 {
		t.Fatalf("нет pid в ответе старта: %v", started)
	}

	// Настоящий MCP поверх настоящего прокси: мета-тулы свои, инструменты —
	// из живого stdio-процесса на другом конце.
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)
	meta := l.mcpCall(url, token, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{},
	})
	for _, want := range []string{"list_servers", "list_commands", "describe_commands", "invoke_command"} {
		if !strings.Contains(meta, want) {
			t.Fatalf("в мета-тулах нет %q: %s", want, meta)
		}
	}
	cmds := l.mcpCall(url, token, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name":      "list_commands",
			"arguments": map[string]any{"server": "fix"},
		},
	})
	for _, want := range []string{"echo", "fail"} {
		if !strings.Contains(cmds, want) {
			t.Fatalf("downstream не отдал инструмент %q: %s", want, cmds)
		}
	}

	health := l.get("/api/sets/life/servers")
	if running, _ := health["running"].(bool); !running {
		t.Fatalf("health не видит запущенный набор: %v", health)
	}
	if servers, ok := health["servers"].([]any); ok {
		for _, s := range servers {
			if m, ok := s.(map[string]any); ok {
				if healthy, ok := m["healthy"].(bool); ok && !healthy {
					t.Fatalf("сервер %v нездоров: %v", m["name"], m["error"])
				}
			}
		}
	}

	// Счётчик считает только реальные вызовы инструмента.
	l.mcpCall(url, token, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{
			"name":      "invoke_command",
			"arguments": map[string]any{"server": "fix", "command_name": "echo", "parameters": map[string]any{"text": "e2e"}},
		},
	})
	stats := l.getSetStats(port, token)
	if calls, _ := stats["counters"].([]any); len(calls) == 0 {
		t.Fatalf("/stats пуст после вызова tools/list: %v", stats)
	}

	stopped := l.post("/api/sets/life/stop", nil, http.StatusOK)
	if running, _ := stopped["running"].(bool); running {
		t.Fatalf("набор не остановился: %v", stopped)
	}
	if alive := portOpen(port, 5*time.Second); alive {
		t.Fatalf("порт %d всё ещё слушает после stop", port)
	}
	if processAlive(pid) {
		t.Fatalf("процесс набора %d жив после stop", pid)
	}
}

func TestLifecycleServerLogShowsChildOutput(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	// Короче 8 символов: более длинное значение env маска логов заменит на
	// `***` (это отдельно проверяет manager), а тест — про показ вывода.
	const (
		marker       = "kid-out"
		waitBudget   = 15 * time.Second
		requestLimit = 5 * time.Second
	)
	contains := func(lines []any, needle string) bool {
		for _, line := range lines {
			if text, _ := line.(string); strings.Contains(text, needle) {
				return true
			}
		}
		return false
	}
	fixture := l.build("./cmd/testmcp", "testmcp")
	l.post("/api/servers", map[string]any{
		"name": "fix", "command": []string{fixture},
		"env": map[string]string{"TESTMCP_STDERR": marker},
	}, http.StatusCreated)
	l.post("/api/sets", map[string]any{"name": "slog", "servers": []string{"fix"}}, http.StatusCreated)
	l.post("/api/sets/slog/start", nil, http.StatusOK)

	// Процесс сервера поднимается пробой list_servers (GET /api/sets/<id>/servers)
	// или тикером здоровья раз в 30 с: будим его явно, как это делает панель.
	// Дедлайн 15s короче периода тикера — без явной пробы ребёнок не успеет
	// подняться, и тест падает, а не зеленеет случайно.
	path := "/api/sets/slog/servers/fix/logs?lines=20"
	probe := "/api/sets/slog/servers"
	get := func(parent context.Context, path string) (map[string]any, error) {
		reqCtx, cancel := context.WithTimeout(parent, requestLimit)
		defer cancel()
		return l.getCtx(reqCtx, path)
	}
	var lastLogs []any
	var lastProbeErr, lastLogErr error
	found := false
	deadline := time.Now().Add(waitBudget)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	for !found && time.Now().Before(deadline) {
		if _, err := get(ctx, probe); err != nil {
			if ctx.Err() != nil {
				break
			}
			lastProbeErr = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		out, err := get(ctx, path)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			lastLogErr = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		lastLogs, _ = out["logs"].([]any)
		found = contains(lastLogs, marker)
		if !found {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !found {
		t.Fatalf("в логе сервера нет вывода его процесса: логи=%v; проба=%v; чтение лога=%v", lastLogs, lastProbeErr, lastLogErr)
	}

	// Остановка хвост не стирает: вывод объясняет, почему сервер умер, и
	// кнопка «перезапустить» не должна уничтожать единственную улику.
	l.post("/api/sets/slog/stop", nil, http.StatusOK)
	afterStop, _ := l.get(path)["logs"].([]any)
	if len(afterStop) == 0 {
		t.Fatal("после остановки вывод прошлого запуска пропал")
	}
	if !contains(afterStop, marker) {
		t.Fatalf("после остановки в логе пропал вывод процесса (%q): %v", marker, afterStop)
	}

	// А новый запуск начинает файл заново: метка запуска одна, и строка процесса
	// в хвосте одна — своя, а не накопленная с прошлого раза.
	l.post("/api/sets/slog/start", nil, http.StatusOK)
	deadline = time.Now().Add(waitBudget)
	ctx2, cancel2 := context.WithDeadline(context.Background(), deadline)
	defer cancel2()
	var after []any
	marks, hits := 0, 0
	var lastProbeErr2, lastLogErr2 error
	for time.Now().Before(deadline) {
		if _, err := get(ctx2, probe); err != nil {
			if ctx2.Err() != nil {
				break
			}
			lastProbeErr2 = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		out, err := get(ctx2, path)
		if err != nil {
			if ctx2.Err() != nil {
				break
			}
			lastLogErr2 = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		after, _ = out["logs"].([]any)
		marks, hits = 0, 0
		for _, line := range after {
			text, _ := line.(string)
			if strings.Contains(text, "— запуск ") {
				marks++
			}
			if strings.Contains(text, marker) {
				hits++
			}
		}
		if marks == 1 && hits == 1 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("после нового запуска в хвосте %d меток и %d строк процесса: %v; проба=%v; чтение лога=%v", marks, hits, after, lastProbeErr2, lastLogErr2)
}

func TestLifecycleRestartAfterKill(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("супервизия и backoff — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	fixture := l.build("./cmd/testmcp", "testmcp")
	l.post("/api/servers", map[string]any{"name": "fix", "command": []string{fixture}}, http.StatusCreated)
	l.post("/api/sets", map[string]any{"name": "rest", "servers": []string{"fix"}}, http.StatusCreated)
	started := l.post("/api/sets/rest/start", nil, http.StatusOK)
	first := int(started["pid"].(float64))

	// Убиваем процесс набора мимо панели: супервизия обязана поднять его снова.
	if err := platform.TerminateProcess(first); err != nil {
		t.Fatalf("kill %d: %v", first, err)
	}

	deadline := time.Now().Add(45 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	var last map[string]any
	for time.Now().Before(deadline) {
		set, err := l.findSet(ctx, "rest")
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			t.Fatalf("найти набор: %v", err)
		}
		last = set
		rt, _ := last["runtime"].(map[string]any)
		running, _ := rt["running"].(bool)
		pid, _ := rt["pid"].(float64)
		restarts, _ := rt["restarts"].(float64)
		if running && int(pid) != first && restarts >= 1 {
			// Панель не имеет права оставить набор сиротой.
			second := int(pid)
			l.close()
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if !processAlive(second) {
					return
				}
				time.Sleep(200 * time.Millisecond)
			}
			t.Fatalf("после завершения панели процесс набора %d остался жив", second)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("набор не поднялся после kill за 45 с: %v", last)
}

// ─── harness ─────────────────────────────────────────────────────────────────

func newLifecycle(t *testing.T) *lifecycle {
	t.Helper()
	dir := t.TempDir()
	l := &lifecycle{t: t, dir: dir, client: &http.Client{Timeout: 60 * time.Second}}
	l.bin = l.build("./cmd/mcprig", "mcprig")
	l.panel = fmt.Sprintf("http://127.0.0.1:%d", freePort(t))
	l.start()
	return l
}

func (l *lifecycle) build(pkg, name string) string {
	l.t.Helper()
	out := filepath.Join(l.dir, name)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", out, pkg)
	cmd.Dir = ".."
	if b, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			l.t.Fatalf("сборка %s: таймаут 5m", pkg)
		}
		l.t.Fatalf("сборка %s: %v\n%s", pkg, err, b)
	}
	return out
}

func (l *lifecycle) start() {
	l.t.Helper()
	cmd := exec.Command(l.bin, "panel")
	cmd.Env = append(os.Environ(),
		"MCPRIG_DATA_DIR="+filepath.Join(l.dir, "data"),
		"MCPRIG_PORT="+strings.TrimPrefix(l.panel, "http://127.0.0.1:"),
		// Наборы панели в тестах слушают 9200–9299: 9100–9199 на машине
		// разработчика занимает живой стенд, и общий диапазон давал гонку «порт
		// занят» между выделением порта и стартом набора.
		"MCPRIG_TEST_PORT_BASE=9200",
		"MCPRIG_AUTH=off",
		"MCPRIG_CLI="+l.bin,
		"MCPRIG_BIND_IP=127.0.0.1",
	)
	log, err := os.Create(filepath.Join(l.dir, "panel.log"))
	if err != nil {
		l.t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		l.t.Fatalf("старт панели: %v", err)
	}
	l.cmd = cmd
	// Дочерний процесс держит свою копию fd: родителю она больше не нужна.
	_ = log.Close()

	deadline := time.Now().Add(20 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, l.panel+"/healthz", nil)
		resp, err := l.client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, _ := os.ReadFile(filepath.Join(l.dir, "panel.log"))
	l.t.Fatalf("панель не ответила за 20 с: %s", b)
}

func (l *lifecycle) close() {
	if l.cmd == nil || l.cmd.Process == nil {
		return
	}
	cmd := l.cmd
	l.cmd = nil
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		l.t.Logf("SIGINT панели: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	wait := l.stopWait
	if wait <= 0 {
		wait = defaultStopWait
	}
	var err error
	select {
	case err = <-done:
	case <-time.After(wait):
		if kerr := cmd.Process.Kill(); kerr != nil {
			l.t.Logf("SIGKILL панели: %v", kerr)
		}
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			l.t.Errorf("панель (pid %d): cmd.Wait не вернулся за 5 с после SIGKILL", cmd.Process.Pid)
			return
		}
	}
	if err != nil {
		l.t.Logf("ожидание панели: %v", err)
	}
}

func (l *lifecycle) findSet(ctx context.Context, id string) (map[string]any, error) {
	state, err := l.getBody(ctx, "/api/sets")
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(state)
	var sets []map[string]any
	_ = json.Unmarshal(raw, &sets)
	for _, set := range sets {
		if set["id"] == id {
			return set, nil
		}
	}
	return nil, fmt.Errorf("в списке нет набора %q: %s", id, raw)
}

func (l *lifecycle) getBody(ctx context.Context, path string) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.panel+path, nil)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("GET %s: не JSON (%d): %s", path, resp.StatusCode, body)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	return out, nil
}

func (l *lifecycle) getCtx(ctx context.Context, path string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.panel+path, nil)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("GET %s: не JSON (%d): %s", path, resp.StatusCode, body)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	return out, nil
}

func (l *lifecycle) get(path string) map[string]any {
	l.t.Helper()
	out, err := l.getCtx(context.Background(), path)
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

func (l *lifecycle) postCtx(ctx context.Context, path string, payload any, want int) (map[string]any, error) {
	var body io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.panel+path, body)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != want {
		return nil, fmt.Errorf("POST %s: %d (ждали %d): %s", path, resp.StatusCode, want, raw)
	}
	return out, nil
}

func (l *lifecycle) post(path string, payload any, want int) map[string]any {
	l.t.Helper()
	out, err := l.postCtx(context.Background(), path, payload, want)
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

// mcpInit проходит initialize по HTTP-транспорту набора.
func (l *lifecycle) mcpInit(url, token string) string {
	l.t.Helper()
	init := l.mcpCall(url, token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1"},
		},
	})
	if !strings.Contains(init, "protocolVersion") {
		l.t.Fatalf("initialize не ответил: %s", init)
	}
	return init
}

func (l *lifecycle) mcpCall(url, token string, payload map[string]any) string {
	l.t.Helper()
	raw, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := l.client.Do(req)
	if err != nil {
		l.t.Fatalf("MCP %v: %v", payload["method"], err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		l.t.Fatalf("MCP %v: %d %s", payload["method"], resp.StatusCode, body)
	}
	return string(body)
}

func (l *lifecycle) getSetStats(port int, token string) map[string]any {
	l.t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/stats", port)
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := l.client.Do(req)
	if err != nil {
		l.t.Fatalf("GET /stats: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		l.t.Fatalf("/stats: не JSON (%d): %s", resp.StatusCode, body)
	}
	return out
}

func TestLifecycleCloseWaitsBudgetAndReaps(t *testing.T) {
	requirePOSIX(t, "close шлёт os.Interrupt и SIGKILL — POSIX-сигналы")
	if testing.Short() {
		t.Skip("процесс и сигналы — сценарий не для -short")
	}
	if defaultStopWait < manager.DefaultShutdownBudget+time.Second {
		t.Fatalf("бюджет close %s меньше DefaultShutdownBudget панели (%s) + 1 с", defaultStopWait, manager.DefaultShutdownBudget)
	}

	// SIGINT игнорируется: close обязан выждать бюджет и добить процесс SIGKILL.
	cmd := exec.Command("sh", "-c", `trap '' INT; echo ready; exec sleep 30`)
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("pipe sh: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт sh: %v", err)
	}
	if _, err := io.ReadFull(ready, make([]byte, len("ready\n"))); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("sh не установил ловушку SIGINT: %v", err)
	}
	_ = ready.Close()
	const budget = 150 * time.Millisecond
	l := &lifecycle{t: t, cmd: cmd, stopWait: budget}
	start := time.Now()
	l.close()
	elapsed := time.Since(start)
	if elapsed < budget {
		t.Fatalf("close убил процесс через %s, не дождавшись бюджета %s", elapsed, budget)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("close с stopWait=%s ждал %s: override проигнорирован", budget, elapsed)
	}
	if l.cmd != nil {
		t.Fatal("close не обнулил l.cmd")
	}
	if cmd.ProcessState == nil {
		t.Fatal("close вернулся до cmd.Wait: процесс не перехоронен")
	}
	if cmd.ProcessState.ExitCode() != -1 {
		t.Fatalf("процесс завершён не сигналом: %v", cmd.ProcessState)
	}
	if processAlive(cmd.Process.Pid) {
		t.Fatalf("процесс %d жив после close", cmd.Process.Pid)
	}
}

func portOpen(port int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err != nil {
			return false
		}
		conn.Close()
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

func processAlive(pid int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "kill", "-0", fmt.Sprint(pid)).Run(); err != nil {
		return false
	}
	return true
}
