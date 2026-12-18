package manager

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// Выбор поведения по GOOS: на Unix перезагрузка без перезапуска доступна,
// на Windows — нет (SIGHUP не доставляется).
func TestReloadSignalSupportByGOOS(t *testing.T) {
	got := reloadSignalUnsupported()
	if runtime.GOOS == "windows" {
		if got == "" {
			t.Fatal("Windows: reloadSignalUnsupported пуст, ждали restart-needed")
		}
		return
	}
	if got != "" {
		t.Fatalf("%s: reloadSignalUnsupported = %q, ждали пусто", runtime.GOOS, got)
	}
}

// Windows-ветка: конфигурация записывается для следующего старта, но живому
// процессу она не применена — outcome несёт restart-needed/ошибку, а не
// молчаливое «применено»; ожидания подтверждения (reloadBudget) нет.
func TestReloadUnsupportedReportsRestartNeeded(t *testing.T) {
	prev := reloadUnsupportedReason
	reloadUnsupportedReason = func() string {
		return "перезагрузка без перезапуска не поддерживается на Windows — перезапустите набор"
	}
	t.Cleanup(func() { reloadUnsupportedReason = prev })

	dir := t.TempDir()
	rt := NewRuntime(dir, "/bin/true", "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "s", Port: 19991, Token: "k"}
	rt.mu.Lock()
	rt.procs[set.ID] = &process{pid: 4242, port: set.Port, done: make(chan struct{})}
	rt.mu.Unlock()

	start := time.Now()
	out, err := rt.Reload(context.Background(), set, nil)
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Reload ждал подтверждения %s вместо немедленного restart-needed", elapsed)
	}
	if len(out.RestartNeeded) != 1 || out.RestartNeeded[0] != "process" {
		t.Fatalf("restartNeeded = %v, ждали [process]", out.RestartNeeded)
	}
	if !strings.Contains(out.Error, "Windows") {
		t.Fatalf("out.Error = %q, ждали внятную причину Windows", out.Error)
	}
	if _, err := os.Stat(filepath.Join(dir, "sets", set.ID, "servers.json")); err != nil {
		t.Fatalf("servers.json не записан для следующего старта: %v", err)
	}
	if _, err := os.Stat(ReloadRequestPath(dir, set.ID)); !os.IsNotExist(err) {
		t.Fatalf("reload.request записан, хотя сигнал послать нельзя: %v", err)
	}
}

// API не отвечает reloaded:true, когда процесс не перезагружен: reason и
// restartNeeded объясняют, что нужен перезапуск.
func TestReloadUnsupportedAPIResponse(t *testing.T) {
	prev := reloadUnsupportedReason
	reloadUnsupportedReason = func() string {
		return "перезагрузка без перезапуска не поддерживается на Windows — перезапустите набор"
	}
	t.Cleanup(func() { reloadUnsupportedReason = prev })

	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "win", "a")
	cmd := sleepCmd(t)
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт helper: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	done := make(chan struct{})
	close(done) // Close менеджера не должен ждать остановки процесса в этом тесте
	e.m.rt.mu.Lock()
	e.m.rt.procs[id] = &process{cmd: cmd, pid: cmd.Process.Pid, port: 19991, done: done}
	e.m.rt.mu.Unlock()

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded      bool     `json:"reloaded"`
		Reason        string   `json:"reason"`
		Error         string   `json:"error"`
		RestartNeeded []string `json:"restartNeeded"`
	}](t, w)
	if got.Reloaded {
		t.Fatalf("ответ reloaded:true, хотя перезагрузка не применена: %s", w.Body.String())
	}
	if !strings.Contains(got.Reason, "Windows") || !strings.Contains(got.Reason, "перезапуск") {
		t.Fatalf("reason = %q, ждали причину Windows и перезапуск", got.Reason)
	}
	if len(got.RestartNeeded) != 1 || got.RestartNeeded[0] != "process" {
		t.Fatalf("restartNeeded = %v", got.RestartNeeded)
	}
}
