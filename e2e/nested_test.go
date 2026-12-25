package e2e

// Вложенный набор на настоящих бинарях: внешний mcprig по HTTP проксирует
// три внутренних mcprig, внутри которых живут фикстуры testmcp. Проверяется
// проходимость цепочки (list_servers depth:2, list_commands, search_tools,
// invoke_command по пути) и карантин внешнего уровня для stdio-набора без
// своего каталога данных.
//
//	go test ./e2e -run TestNested -v

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/toollock"
)

// nestedBins собирает оба настоящих бинаря во временный каталог теста.
func nestedBins(t *testing.T) (bin, fixture string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "mcprig")
	fixture = filepath.Join(dir, "testmcp")
	for src, out := range map[string]string{"./cmd/mcprig": bin, "./cmd/testmcp": fixture} {
		cmd := exec.Command("go", "build", "-o", out, src)
		cmd.Dir = ".."
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", src, err, b)
		}
	}
	return bin, fixture
}

func nestedWriteJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// nestedEnv применяет переопределения поверх окружения теста, не оставляя
// дублей: иначе унаследованный MCPRIG_DATA_DIR мог бы победить.
func nestedEnv(overrides map[string]string) []string {
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if _, replaced := overrides[name]; replaced {
			continue
		}
		out = append(out, kv)
	}
	for name, value := range overrides {
		out = append(out, name+"="+value)
	}
	return out
}

// nestedStart запускает `mcprig -config` и гарантирует его остановку.
func nestedStart(t *testing.T, bin, cfgPath string, env map[string]string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(bin, "-config", cfgPath)
	cmd.Env = nestedEnv(env)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт %s: %v", cfgPath, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		}
	})
	return cmd
}

// nestedHTTPSet поднимает внутренний набор со своими детьми-фикстурами и
// возвращает его base URL и ключ.
func nestedHTTPSet(t *testing.T, bin, fixture, dir, name string) (base, token string) {
	t.Helper()
	port := freePort(t)
	token = name + "-token"
	setDir := filepath.Join(dir, name)
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(setDir, "servers.json")
	nestedWriteJSON(t, cfg, map[string]any{
		"transport": map[string]any{
			"type": "http", "host": "127.0.0.1", "port": port, "path": "/mcp", "authToken": token,
		},
		"servers": []any{
			map[string]any{"name": "lemonade", "description": fixture, "command": []string{fixture}},
			map[string]any{"name": "context7", "description": fixture, "command": []string{fixture}},
		},
	})
	nestedStart(t, bin, cfg, map[string]string{"MCPRIG_DATA_DIR": filepath.Join(setDir, "data")})
	base = fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base)
	return base, token
}

type nestedServerJSON struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Chain   []string `json:"chain"`
	Parent  string   `json:"parent"`
	Depth   int      `json:"depth"`
	Hint    string   `json:"hint"`
	Healthy *bool    `json:"healthy"`
	State   string   `json:"state"`
	Error   string   `json:"error"`
}

type nestedSearchJSON struct {
	Results []struct {
		Server      string         `json:"server"`
		CommandName string         `json:"command_name"`
		Call        map[string]any `json:"call"`
	} `json:"results"`
	Unavailable []struct {
		Server string `json:"server"`
		Error  string `json:"error"`
	} `json:"unavailable"`
}

func nestedDecodeServers(t *testing.T, text string) []nestedServerJSON {
	t.Helper()
	var out struct {
		Servers []nestedServerJSON `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	return out.Servers
}

func nestedFindServer(rows []nestedServerJSON, name string) *nestedServerJSON {
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i]
		}
	}
	return nil
}

// TestNestedSetChainHTTP — форма issue #44: цепочка из трёх наборов
// проходится без подсказки, а поиск возвращает готовый путевой вызов.
func TestNestedSetChainHTTP(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	bin, fixture := nestedBins(t)
	dir := t.TempDir()

	type innerSet struct{ base, token string }
	inners := make([]innerSet, 0, 3)
	for i := 0; i < 3; i++ {
		base, token := nestedHTTPSet(t, bin, fixture, dir, fmt.Sprintf("proxy%d", i+1))
		inners = append(inners, innerSet{base: base, token: token})
	}

	// Внешний набор: три URL-сервера на внутренние наборы.
	port := freePort(t)
	const outerToken = "outer-token"
	outerDir := filepath.Join(dir, "outer")
	if err := os.MkdirAll(outerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	servers := make([]any, 0, len(inners))
	for i, inner := range inners {
		servers = append(servers, map[string]any{
			"name":      fmt.Sprintf("proxy%d", i+1),
			"transport": "http",
			"url":       inner.base + "/mcp",
			"headers":   map[string]string{"Authorization": "Bearer " + inner.token},
		})
	}
	outerCfg := filepath.Join(outerDir, "servers.json")
	nestedWriteJSON(t, outerCfg, map[string]any{
		"transport": map[string]any{
			"type": "http", "host": "127.0.0.1", "port": port, "path": "/mcp", "authToken": outerToken,
		},
		"servers": servers,
	})
	nestedStart(t, bin, outerCfg, map[string]string{"MCPRIG_DATA_DIR": filepath.Join(outerDir, "data")})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base)

	c := &mcpClient{t: t, url: base + "/mcp", token: outerToken}
	c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e-nested","version":"0"}}}`)

	// list_servers({depth:2}) видит proxyN как набор и его детей с parent/depth.
	rows := nestedDecodeServers(t, c.toolText("list_servers", map[string]any{"depth": 2}))
	for i := range inners {
		name := fmt.Sprintf("proxy%d", i+1)
		row := nestedFindServer(rows, name)
		if row == nil {
			t.Fatalf("list_servers не показал %s: %+v", name, rows)
		}
		if row.Kind != "set" {
			t.Fatalf("%s не опознан как вложенный набор: %+v", name, *row)
		}
		if strings.Join(row.Chain, ",") != "lemonade,context7" {
			t.Fatalf("%s: chain %v", name, row.Chain)
		}
		if !strings.Contains(row.Hint, name+"/") {
			t.Fatalf("%s: нет подсказки адресации: %q", name, row.Hint)
		}
		child := nestedFindServer(rows, name+"/lemonade")
		if child == nil || child.Parent != name || child.Depth != 2 {
			t.Fatalf("%s/lemonade без parent/depth: %+v", name, rows)
		}
		if child.Healthy == nil || !*child.Healthy || child.State != "ready" || child.Error != "" {
			t.Fatalf("%s/lemonade нездоров: %+v", name, *child)
		}
	}

	// list_commands по набору с depth:2 отдаёт настоящие команды детей, а не
	// только meta-tools самого набора.
	var cmds []struct {
		Server  string `json:"server"`
		Name    string `json:"name"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(c.toolText("list_commands", map[string]any{
		"server": "proxy1", "depth": 2,
	})), &cmds); err != nil {
		t.Fatalf("list_commands не JSON: %v", err)
	}
	metaRows, childRows, haveEcho := 0, 0, false
	for _, cmd := range cmds {
		switch cmd.Server {
		case "proxy1":
			metaRows++
		case "proxy1/lemonade":
			childRows++
			if cmd.Name == "echo" && cmd.Command == "echo" {
				haveEcho = true
			}
		}
	}
	if metaRows == 0 || childRows == 0 || !haveEcho {
		t.Fatalf("depth:2 дал meta=%d child=%d echo=%v: %+v", metaRows, childRows, haveEcho, cmds)
	}

	// search_tools находит инструмент внутри и отдаёт готовый путевой вызов.
	var found nestedSearchJSON
	if err := json.Unmarshal([]byte(c.toolText("search_tools", map[string]any{"query": "echo"})), &found); err != nil {
		t.Fatalf("search_tools не JSON: %v", err)
	}
	meta := map[string]bool{
		"list_servers": true, "list_commands": true, "search_tools": true,
		"describe_commands": true, "invoke_command": true, "invoke_many": true,
		"list_resources": true, "read_resource": true, "list_prompts": true, "get_prompt": true,
	}
	var hit *struct {
		Server      string         `json:"server"`
		CommandName string         `json:"command_name"`
		Call        map[string]any `json:"call"`
	}
	for i := range found.Results {
		r := &found.Results[i]
		if meta[r.CommandName] {
			t.Fatalf("meta-tool попал в поиск: %+v", r)
		}
		if strings.HasPrefix(r.Server, "proxy") && strings.HasSuffix(r.Server, "/lemonade") && r.CommandName == "echo" {
			hit = r
		}
	}
	if hit == nil {
		t.Fatalf("search_tools не нашёл echo во вложенном наборе: %+v", found.Results)
	}
	if hit.Call["server"] != hit.Server || hit.Call["command_name"] != "echo" {
		t.Fatalf("готовый вызов не путевой: %+v", hit.Call)
	}
	params, _ := hit.Call["parameters"].(map[string]any)
	if params["text"] != "<text>" {
		t.Fatalf("в готовом вызове нет заглушки обязательного поля: %+v", hit.Call)
	}

	// invoke_command по пути выполняет инструмент фикстуры на другом конце.
	echo := c.toolText("invoke_command", map[string]any{
		"server": hit.Server, "command_name": "echo", "parameters": map[string]any{"text": "nested-e2e"},
	})
	if !strings.Contains(echo, "nested-e2e") {
		t.Fatalf("путевой вызов не дошёл до фикстуры: %q", echo)
	}

	// Неизвестный ребёнок называет доступных.
	missing := c.toolText("invoke_command", map[string]any{
		"server": "proxy1/nope", "command_name": "echo",
	})
	if !strings.Contains(missing, "nope") || !strings.Contains(missing, "lemonade") {
		t.Fatalf("ошибка пути не перечислила детей: %q", missing)
	}
}

// TestNestedSetChainStdioQuarantine — внутренний набор запущен внешним как
// stdio-процесс без MCPRIG_DATA_DIR: своего замка у него нет, а изменение
// дескриптора ловит замок внешнего.
func TestNestedSetChainStdioQuarantine(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	bin, fixture := nestedBins(t)
	dir := t.TempDir()

	innerDir := filepath.Join(dir, "inner")
	if err := os.MkdirAll(innerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	innerCfg := filepath.Join(innerDir, "servers.json")
	nestedWriteJSON(t, innerCfg, map[string]any{
		"servers": []any{
			map[string]any{"name": "child", "command": []string{fixture}},
		},
	})

	// Внешний набор — HTTP, его единственный сервер — внутренний mcprig stdio.
	port := freePort(t)
	const token = "outer-stdio-token"
	outerDir := filepath.Join(dir, "outer")
	if err := os.MkdirAll(outerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	extData := filepath.Join(outerDir, "data")
	outerCfg := filepath.Join(outerDir, "servers.json")
	nestedWriteJSON(t, outerCfg, map[string]any{
		"transport": map[string]any{
			"type": "http", "host": "127.0.0.1", "port": port, "path": "/mcp", "authToken": token,
		},
		"servers": []any{
			map[string]any{"name": "root", "command": []string{bin, "stdio", "--config", innerCfg}},
		},
	})
	// XDG_STATE_HOME уходит внутреннему по whitelist (XDG_*), MCPRIG_DATA_DIR —
	// нет: это зарезервированная переменная. Такой каталог делает отсутствие
	// внутреннего замка проверяемым.
	innerState := filepath.Join(outerDir, "inner-state")
	nestedStart(t, bin, outerCfg, map[string]string{
		"MCPRIG_DATA_DIR": extData,
		"XDG_STATE_HOME":  innerState,
	})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base)

	c := &mcpClient{t: t, url: base + "/mcp", token: token}
	c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e-nested-stdio","version":"0"}}}`)

	rows := nestedDecodeServers(t, c.toolText("list_servers", map[string]any{"server": "root"}))
	child := nestedFindServer(rows, "root/child")
	if child == nil || child.Parent != "root" || child.Depth != 1 {
		t.Fatalf("stdio-вложенность не видна: %+v", rows)
	}

	invoke := func() string {
		return c.toolText("invoke_command", map[string]any{
			"server": "root/child", "command_name": "echo", "parameters": map[string]any{"text": "stdio-nested"},
		})
	}
	if text := invoke(); !strings.Contains(text, "stdio-nested") {
		t.Fatalf("путевой вызов через stdio не прошёл: %q", text)
	}

	// Внешний замок записал путевой ключ; у внутреннего своего замка нет.
	lock := filepath.Join(extData, "tools.lock.json")
	state := toollock.Read(lock)
	entry, ok := state.Tools["root/child/echo"]
	if !ok || entry.Hash == "" || entry.ApprovedBy != "auto" {
		t.Fatalf("внешний карантин не записал root/child/echo: %+v", state.Tools)
	}
	for _, innerLock := range []string{
		filepath.Join(innerDir, "tools.lock.json"),
		filepath.Join(innerState, "mcprig", "tools.lock.json"),
	} {
		if _, err := os.Stat(innerLock); err == nil {
			t.Fatalf("внутренний набор завёл свой замок %s", innerLock)
		}
	}

	// Подмена одобренного хэша — отказ внешнего замка с путевым именем.
	entry.Hash = strings.Repeat("1", 64)
	state.Tools["root/child/echo"] = entry
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись подмены: %v", err)
	}
	blocked := invoke()
	if !strings.Contains(blocked, "root/child/echo") || !strings.Contains(blocked, "изменился") {
		t.Fatalf("подмена не отбита внешним замком: %q", blocked)
	}

	// Одобрение по путевому имени снимает отказ.
	state = toollock.Read(lock)
	entry = state.Tools["root/child/echo"]
	approved, ok := toollock.Approve(entry, "e2e", time.Now().UTC().Format(time.RFC3339))
	if !ok {
		t.Fatalf("одобрять нечего: %+v", entry)
	}
	state.Tools["root/child/echo"] = approved
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись одобрения: %v", err)
	}
	if text := invoke(); !strings.Contains(text, "stdio-nested") {
		t.Fatalf("после одобрения вызов отбит: %q", text)
	}
}
