package manager

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

// holdToolLock держит межпроцессный замок в горутине, пока тест не отпустит.
func holdToolLock(t *testing.T, path string) func() {
	t.Helper()
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = toollock.UpdateContext(context.Background(), path, func(*toollock.File) bool {
			close(held)
			<-release
			return false
		})
	}()
	select {
	case <-held:
	case <-time.After(2 * time.Second):
		t.Fatal("замок не захвачен")
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			close(release)
			<-done
		})
	}
}

// H5: ожидание замка pruneLock ограничено контекстом, а отмена до записи
// оставляет servers.json нетронутым.
func TestP6WriteSetConfigContextHonoursLockContext(t *testing.T) {
	body := []byte(`{"servers":[{"name":"a"}]}`)
	for _, tc := range []struct {
		name     string
		lockPath func(string) string
	}{
		{"tools lock", func(dir string) string { return toollock.Path(dir, "s") }},
		{"skills lock", func(dir string) string { return toollock.SkillsPath(dir, "s") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stop := holdToolLock(t, tc.lockPath(dir))
			defer stop()
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
			defer cancel()
			path, err := WriteSetConfigContext(ctx, dir, "s", body)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("WriteSetConfigContext err = %v, ждали context deadline exceeded", err)
			}
			if !atomicfile.Committed(err) || path == "" {
				t.Fatalf("после rename ошибка должна быть Committed с путём: path=%q err=%v", path, err)
			}
			if got, rerr := os.ReadFile(path); rerr != nil || string(got) != string(body) {
				t.Fatalf("servers.json: %q, %v", got, rerr)
			}
		})
	}

	t.Run("canceled before write", func(t *testing.T) {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		path, err := WriteSetConfigContext(ctx, dir, "s", body)
		if !errors.Is(err, context.Canceled) || path != "" {
			t.Fatalf("WriteSetConfigContext = %q, %v; ждали context canceled без пути", path, err)
		}
		if _, rerr := os.Stat(filepath.Join(dir, "sets", "s", "servers.json")); !os.IsNotExist(rerr) {
			t.Fatalf("отменённый вызов создал servers.json: %v", rerr)
		}
	})
}

// H5: approve инструментов и скиллов передаёт контекст запроса в toollock и не
// продолжает запись после отмены.
func TestP6ApproveHonoursCanceledRequestContext(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "cancelapprove", "alpha")
	for _, path := range []string{"/api/sets/" + id + "/tools/approve", "/api/sets/" + id + "/skills/approve"} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"all":true}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s: код %d, ждали 500; тело: %s", path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "context canceled") {
			t.Fatalf("%s: ошибка без context canceled: %s", path, w.Body.String())
		}
	}
}

// 4.2: отмена до записи config не трогает servers.json; после коммита
// возвращается committed-исход (RestartNeeded/Error), а не голый ctx.Canceled.
func TestP6ReloadCancelBeforeWriteAndAfterCommit(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	oldHook := reloadPhaseHook
	t.Cleanup(func() { reloadPhaseHook = oldHook })

	newRuntime := func(t *testing.T, setID string, port int) (*Runtime, *registry.Set) {
		t.Helper()
		dir := t.TempDir()
		rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		set := &registry.Set{ID: setID, Port: port, Token: "k"}
		rt.mu.Lock()
		rt.procs[set.ID] = &process{pid: 4242, port: set.Port, done: make(chan struct{})}
		rt.mu.Unlock()
		return rt, set
	}

	t.Run("before write leaves config untouched", func(t *testing.T) {
		rt, set := newRuntime(t, "before", 19981)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reloadPhaseHook = func(phase, id string) {
			if phase == reloadPhaseBeforeWrite {
				cancel()
			}
		}
		_, err := rt.Reload(ctx, set, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Reload err = %v, ждали context canceled", err)
		}
		if _, serr := os.Stat(filepath.Join(rt.dataDir, "sets", set.ID, "servers.json")); !os.IsNotExist(serr) {
			t.Fatalf("отмена до записи создала servers.json: %v", serr)
		}
	})

	t.Run("after commit returns committed outcome", func(t *testing.T) {
		rt, set := newRuntime(t, "after", 19982)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reloadPhaseHook = func(phase, id string) {
			if phase == reloadPhaseAfterCommit {
				cancel()
			}
		}
		out, err := rt.Reload(ctx, set, nil)
		if err != nil {
			t.Fatalf("после коммита нельзя возвращать голую ошибку отмены: %v", err)
		}
		if _, serr := os.Stat(filepath.Join(rt.dataDir, "sets", set.ID, "servers.json")); serr != nil {
			t.Fatalf("servers.json не записан: %v", serr)
		}
		if len(out.RestartNeeded) != 1 || out.RestartNeeded[0] != "process" {
			t.Fatalf("restartNeeded = %v, ждали [process]", out.RestartNeeded)
		}
		if !strings.Contains(out.Error, "конфигурация набора записана") || !strings.Contains(out.Error, "отменён") {
			t.Fatalf("out.Error = %q, ждали committed_not_applied", out.Error)
		}
		if _, serr := os.Stat(ReloadRequestPath(rt.dataDir, set.ID)); !os.IsNotExist(serr) {
			t.Fatalf("отменённый до сигнала reload записал reload.request: %v", serr)
		}
	})

	t.Run("after signal finish uses bounded internal context", func(t *testing.T) {
		// Бюджет до сигнала заведомо достаточный: под нагрузкой запись
		// servers.json/reload.request и SIGHUP не должны упираться в него.
		// Ожидание ack после сигнала ограничено отдельным коротким дедлайном.
		shortenReloadBudget(t, 10*time.Second)
		oldFinishHook := reloadFinishDeadlineHook
		t.Cleanup(func() { reloadFinishDeadlineHook = oldFinishHook })
		var hookCalls atomic.Int32
		reloadFinishDeadlineHook = func(string, time.Time) time.Time {
			hookCalls.Add(1)
			return time.Now().Add(150 * time.Millisecond)
		}
		rt, set := newRuntime(t, "signal", 19983)
		cmd := sleepCmd(t)
		cmd.Env = append(cmd.Env, sleepReadyEnv+"=1")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		})
		if line, rerr := bufio.NewReader(stdout).ReadString('\n'); rerr != nil || strings.TrimSpace(line) != "ready" {
			t.Fatalf("помощник не готов: %q, %v", line, rerr)
		}
		rt.mu.Lock()
		rt.procs[set.ID] = &process{cmd: cmd, pid: cmd.Process.Pid, port: set.Port, done: make(chan struct{})}
		rt.mu.Unlock()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reloadPhaseHook = func(phase, id string) {
			if phase == reloadPhaseAfterSignal {
				cancel()
			}
		}
		started := time.Now()
		out, err := rt.Reload(ctx, set, nil)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("отмена после SIGHUP не должна возвращать голую ошибку: %v", err)
		}
		if elapsed >= 5*time.Second {
			t.Fatalf("Reload ждал %s при бюджете 10s и hook=150ms; hook вызван %d раз", elapsed, hookCalls.Load())
		}
		if got := hookCalls.Load(); got < 1 {
			t.Fatalf("reloadFinishDeadlineHook не вызван (%d)", got)
		}
		if !strings.Contains(out.Error, "не подтвердил перезагрузку") {
			t.Fatalf("out.Error = %q, ждали bounded timeout исхода", out.Error)
		}
		if out.DurabilityError != "" {
			t.Fatalf("неожиданная durability-ошибка: %q", out.DurabilityError)
		}
		if _, serr := os.Stat(ReloadRequestPath(rt.dataDir, set.ID)); serr != nil {
			t.Fatalf("reload.request не записан: %v", serr)
		}
	})
}

// 4.2 + skills approve: отмена запроса после коммита не теряет записанный
// конфиг и отдаёт reloadError по существующему skillReloadOutcome с подсказкой.
// Шов после skillReloadSelect и барьеры в хуках фиксируют отмену bctx до
// готовности committed-исхода: без ожидания writeStarted approve успел бы
// вернуть формулировку отмены до коммита.
func TestP6SkillApproveCancelAfterCommitKeepsReloadOutcome(t *testing.T) {
	requirePOSIX(t, "живой reload идёт по SIGHUP")
	oldHook := reloadPhaseHook
	oldSelectHook := skillReloadSelectHook
	t.Cleanup(func() {
		reloadPhaseHook = oldHook
		skillReloadSelectHook = oldSelectHook
	})

	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "skillcancel", "alpha")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	started := decode[RuntimeStatus](t, w)
	lockPath := writePendingSkill(t, e, id, "alpha", "sk")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	canceled := make(chan struct{})
	releaseReload := make(chan struct{})
	selected := make(chan struct{})
	releaseSelect := make(chan struct{})
	var releaseReloadOnce, releaseSelectOnce sync.Once
	releaseRL := func() { releaseReloadOnce.Do(func() { close(releaseReload) }) }
	releaseSel := func() { releaseSelectOnce.Do(func() { close(releaseSelect) }) }
	t.Cleanup(releaseRL)
	t.Cleanup(releaseSel)
	reloadPhaseHook = func(phase, id string) {
		if phase == reloadPhaseAfterCommit {
			cancel()
			close(canceled)
			<-releaseReload
		}
	}
	skillReloadSelectHook = func() {
		close(selected)
		<-releaseSelect
	}

	req := httptest.NewRequest(http.MethodPost, "/api/sets/"+id+"/skills/approve",
		strings.NewReader(`{"server":"alpha","skill":"sk"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	reqDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		e.m.ServeHTTP(rec, req)
		reqDone <- rec
	}()

	<-canceled
	<-selected
	releaseSel()
	select {
	case early := <-reqDone:
		t.Fatalf("approve вернул ответ до committed-исхода, пока reload завершался: %s", early.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
	releaseRL()
	select {
	case w = <-reqDone:
	case <-time.After(3 * time.Second):
		t.Fatal("approve не дождался committed-исхода reload")
	}
	status(t, w, http.StatusOK)
	var resp struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ approve: %v (%s)", err, w.Body.String())
	}
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("approved = %v", resp.Approved)
	}
	for _, want := range []string{
		"конфигурация набора записана, но перезагрузка не применена",
		"skills.lock.json",
		"/api/sets/" + id + "/reload",
	} {
		if !strings.Contains(resp.ReloadError, want) {
			t.Errorf("reloadError без %q: %q", want, resp.ReloadError)
		}
	}
	if got := toollock.ReadSkills(lockPath).Skills["alpha/sk"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("запись одобрения потеряна: %+v", got)
	}
	after := e.m.rt.status(e.m.store.Set(id))
	if !after.Running || after.PID != started.PID {
		t.Fatalf("набор изменился после отменённого reload: %+v", after)
	}
}
