package manager

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// Зависшая проба здоровья не должна держать Manager.Close дольше бюджета:
// systemd ждёт TimeoutStopSec=15 и убивает панель.
func TestCloseWithHangingProbeFitsShutdownBudget(t *testing.T) {
	started := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	dir := t.TempDir()
	m, err := New(Options{
		DataDir:     dir,
		Version:     "test",
		CLIPath:     fakeBin,
		Auth:        AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		healthEvery: 10 * time.Millisecond,
		probe: func(context.Context, *registry.Set) setHealth {
			started <- struct{}{}
			<-releaseCh // отмену контекста проба нарочно игнорирует
			return setHealth{}
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	e := &env{m: m, dir: dir}
	e.addServer(t, "fake")
	id := e.addSet(t, "stopped", "fake")
	set := m.store.Set(id)
	if _, err := m.startSet(context.Background(), set); err != nil {
		t.Fatalf("старт набора: %v", err)
	}

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("фоновый опрос не дошёл до пробы")
	}

	start := time.Now()
	m.Close()
	elapsed := time.Since(start)
	// Худший случай closeSet после дедлайна: closeGrace и дважды по 2 с на
	// подтверждение SIGKILL в kill.
	budget := shutdownBudget + healthStopGrace + closeGrace + 2*time.Second
	if elapsed > budget {
		t.Fatalf("Close вернулся за %s, бюджет остановки %s", elapsed, budget)
	}
	release()
	select {
	case <-m.healthDone:
	case <-time.After(5 * time.Second):
		t.Fatal("опрос здоровья не завершился после освобождения пробы")
	}
}

// Close не ждёт лок набора дольше shutdownBudget: стартующий набор гасится по
// известному pid, и порт освобождается.
func TestCloseKillsSetWhenSetLockHeld(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "locked", "fake")
	set := e.m.store.Set(id)
	if _, err := e.m.startSet(context.Background(), set); err != nil {
		t.Fatalf("старт набора: %v", err)
	}
	st := e.m.rt.status(set)
	if !st.Running || st.PID <= 0 {
		t.Fatalf("набор не запустился: %+v", st)
	}
	pid, port := st.PID, st.Port

	// Держим лок набора: внутренний closeSet обязан упереться в дедлайн.
	l := e.m.rt.SetLock(id)
	l.Lock()
	// Лок отпустит defer в конце теста — горутина closeSet, ждавшая его,
	// тогда закончит.
	defer l.Unlock()

	closed := make(chan struct{})
	start := time.Now()
	go func() {
		e.m.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(shutdownBudget + closeGrace + 2*time.Second + time.Second):
		t.Fatal("Close не вернулся за бюджет остановки")
	}
	if elapsed := time.Since(start); elapsed < shutdownBudget {
		t.Fatalf("Close вернулся за %s: лок набора не был занят", elapsed)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("процесс набора %d жив после Close: %v", pid, err)
	}
	if err := portFree(listenHost(e.m.rt.bindIP), port); err != nil {
		t.Fatalf("порт %d занят после Close: %v", port, err)
	}
}
