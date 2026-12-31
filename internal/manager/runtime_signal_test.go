package manager

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/registry"
)

func waitContains(t *testing.T, what string, get func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := get(); strings.Contains(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s не содержит %q: %q", what, want, get())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Убитый сигналом набор (SIGKILL — как OOM-killer) не выглядит «упал (код -1)»:
// причина с именем сигнала попадает в журнал, p.err и вебхук.
func TestSignalDeathReportsSignalKill(t *testing.T) {
	requirePOSIX(t, "смерть от сигнала и SignalOf — Unix-семантика")
	h := &captureHandler{}
	hook := newHook(t, 0)
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(h))
	e.addServer(t, "fake")
	id := e.addSet(t, "killed", "fake")
	if _, err := e.m.store.UpdateSet(id, json.RawMessage(`{"notify":{"webhook":"`+hook.srv.URL+`"}}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт: %v", err)
	}
	p := procOf(t, e.m.rt, id)
	if err := platform.KillGroup(p.pid, syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL: %v", err)
	}
	bodies := hook.want(t, 1)
	var ev notifyEvent
	if err := json.Unmarshal([]byte(bodies[0]), &ev); err != nil {
		t.Fatalf("тело события: %v", err)
	}
	if ev.Event != "set.crashed" || !strings.Contains(ev.Error, "убит сигналом SIGKILL") {
		t.Fatalf("webhook без причины смерти: %+v", ev)
	}
	waitContains(t, "p.err", func() string {
		e.m.rt.mu.Lock()
		defer e.m.rt.mu.Unlock()
		return p.err
	}, "убит сигналом SIGKILL")
	rec, n := h.find("набор завершился")
	if n == 0 || rec.attrs["reason"] != "убит сигналом SIGKILL" || rec.attrs["code"] != "-1" {
		t.Fatalf("журнал без причины сигнала: %+v (строк %d)", rec, n)
	}
}

// То же для SIGTERM: сырой процесс без обработчика умирает от сигнала, и
// причина видна в p.err, журнале и событии исчерпанного бюджета рестартов.
func TestSignalDeathReportsSignalTerm(t *testing.T) {
	requirePOSIX(t, "смерть от сигнала и SignalOf — Unix-семантика")
	h := &captureHandler{}
	hook := newHook(t, 0)
	rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, slog.New(h))
	rt.reload = func(string) (*registry.Set, []registry.Server) { return nil, nil }
	t.Cleanup(func() { rt.notify.drain(context.Background()) })
	set := &registry.Set{ID: "term", Notify: &registry.Notify{Webhook: hook.srv.URL}}

	cmd := sleepCmd(t)
	cmd.SysProcAttr = platform.ChildAttr()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.CreateTemp(t.TempDir(), "log-*")
	if err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, pid: cmd.Process.Pid, restarts: maxRestarts, done: make(chan struct{}), writer: &logWriter{file: logFile}}
	rt.mu.Lock()
	rt.procs[set.ID] = p
	rt.mu.Unlock()
	go rt.wait(set.ID, set, nil, p)
	if err := platform.KillGroup(p.pid, syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM: %v", err)
	}

	bodies := hook.want(t, 1)
	var ev notifyEvent
	if err := json.Unmarshal([]byte(bodies[0]), &ev); err != nil {
		t.Fatalf("тело события: %v", err)
	}
	if ev.Event != "set.restart_failed" || !strings.Contains(ev.Error, "убит сигналом SIGTERM") {
		t.Fatalf("webhook без причины сигнала: %+v", ev)
	}
	waitContains(t, "p.err", func() string {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return p.err
	}, "убит сигналом SIGTERM")
	rec, n := h.find("набор завершился")
	if n == 0 || rec.attrs["reason"] != "убит сигналом SIGTERM" {
		t.Fatalf("журнал без причины сигнала: %+v (строк %d)", rec, n)
	}
}
