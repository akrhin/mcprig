package manager

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// TestCloseStopsStartingSet: панель гаснет, пока набор ещё стартует — процесс
// обязан умереть, а порт закрыться.
func TestCloseStopsStartingSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "race", "fake")
	set := e.m.store.Set(id)

	done := make(chan struct{})
	go func() {
		_, _ = e.m.rt.Start(context.Background(), set, e.m.store.Servers())
		close(done)
	}()

	var p *process
	// Под общим прогоном набор стартует дольше двух секунд — ждём запас.
	deadline := time.Now().Add(10 * time.Second)
	for p == nil && time.Now().Before(deadline) {
		p = e.m.rt.proc(id)
		time.Sleep(10 * time.Millisecond)
	}
	if p == nil {
		t.Fatal("набор не дошёл до запуска процесса")
	}
	time.Sleep(100 * time.Millisecond)
	pid := p.pid
	e.m.Close()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Start не завершился после Close")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("процесс набора %d жив после Close", pid)
	}
	if conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(set.Port)), 300*time.Millisecond); err == nil {
		conn.Close()
		t.Fatalf("порт %d слушает после Close", set.Port)
	}
}

// TestLoopbackAddr: проба идёт на bindIP, а для «все интерфейсы» — на loopback.
func TestLoopbackAddr(t *testing.T) {
	cases := map[string]string{
		"":         "127.0.0.1",
		"0.0.0.0":  "127.0.0.1",
		"::":       "::1",
		"[::]":     "::1",
		"10.1.2.3": "10.1.2.3",
	}
	for bindIP, want := range cases {
		if got := LoopbackAddr(bindIP); got != want {
			t.Errorf("LoopbackAddr(%q) = %q, ждали %q", bindIP, got, want)
		}
	}
}

// Отмена клиента прерывает ожидание готовности: старт возвращает
// context.Canceled, не висит до бюджета и не оставляет живой процесс (§C6).
func TestStartHonorsCanceledContext(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "cancel", "fake")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := e.m.rt.Start(ctx, e.m.store.Set(id), e.m.store.Servers())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, ожидался context.Canceled", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("отмена не уважена: старт вернулся за %s", d)
	}
	if p := e.m.rt.proc(id); p != nil {
		if err := syscall.Kill(p.pid, 0); err == nil {
			t.Fatalf("процесс набора %d жив после отмены", p.pid)
		}
	}
}

// TestStartRefusesBusyPort: чужой процесс на порту набора — ошибка, а не
// «набор поднялся».
func TestStartRefusesBusyPort(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	port := freePort(t)
	set := &registry.Set{ID: "busy", Name: "busy", Port: port, Open: true}

	ln, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", port, err)
	}
	defer ln.Close()

	if _, err := e.m.rt.Start(context.Background(), set, nil); err == nil {
		t.Fatal("старт на занятом порту объявлен успешным")
	} else if !strings.Contains(err.Error(), "занят") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if p := e.m.rt.proc(set.ID); p != nil {
		t.Fatalf("на занятом порту всё же запущен процесс %d", p.pid)
	}
}

// freePort ищет свободный порт тестового диапазона (границы — registry.PortRange):
// 9100–9199 занимает живой стенд, и тест не должен от этого падать.
func freePort(t *testing.T, skip ...int) int {
	t.Helper()
	first, last := registry.PortRange()
	for port := first; port <= last; port++ {
		if slices.Contains(skip, port) {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		ln.Close()
		return port
	}
	t.Fatalf("нет свободного порта в диапазоне %d–%d", first, last)
	return 0
}
