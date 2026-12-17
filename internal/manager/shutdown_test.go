package manager

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// Зависшая проба здоровья не должна держать Manager.Close дольше бюджета:
// systemd ждёт TimeoutStopSec=15 и убивает панель. Бюджет в тесте короткий и
// фазы делят его (health — 1/6), иначе один зависший опрос съел бы всё.
func TestCloseWithHangingProbeFitsShutdownBudget(t *testing.T) {
	started := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	budget := 600 * time.Millisecond
	dir := t.TempDir()
	m, err := New(Options{
		DataDir:        dir,
		Version:        "test",
		CLIPath:        fakeBin,
		Auth:           AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		healthEvery:    10 * time.Millisecond,
		shutdownBudget: budget,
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
	if elapsed > budget+shutdownTestSlack(budget) {
		t.Fatalf("Close вернулся за %s, бюджет остановки %s", elapsed, budget)
	}
	release()
	select {
	case <-m.healthDone:
	case <-time.After(5 * time.Second):
		t.Fatal("опрос здоровья не завершился после освобождения пробы")
	}
}

// Close не ждёт лок набора дольше своей доли бюджета: стартующий набор
// гасится по известному pid, и порт освобождается.
func TestCloseKillsSetWhenSetLockHeld(t *testing.T) {
	budget := 900 * time.Millisecond
	dir := t.TempDir()
	m, err := New(Options{
		DataDir:        dir,
		Version:        "test",
		CLIPath:        fakeBin,
		Auth:           AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		healthEvery:    time.Hour,
		shutdownBudget: budget,
		probe:          func(context.Context, *registry.Set) setHealth { return setHealth{} },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	e := &env{m: m, dir: dir}
	e.addServer(t, "fake")
	id := e.addSet(t, "locked", "fake")
	set := m.store.Set(id)
	if _, err := m.startSet(context.Background(), set); err != nil {
		t.Fatalf("старт набора: %v", err)
	}
	st := m.rt.status(set)
	if !st.Running || st.PID <= 0 {
		t.Fatalf("набор не запустился: %+v", st)
	}
	pid, port := st.PID, st.Port

	// Держим лок набора: внутренний closeSet обязан упереться в свою долю
	// бюджета (1/3) и гасить процесс по известному pid.
	l := m.rt.SetLock(id)
	l.Lock()
	// Лок отпустит defer в конце теста — горутина closeSet, ждавшая его,
	// тогда закончит.
	defer l.Unlock()

	closed := make(chan struct{})
	start := time.Now()
	go func() {
		m.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(budget + shutdownTestSlack(budget)):
		t.Fatal("Close не вернулся за бюджет остановки")
	}
	if elapsed := time.Since(start); elapsed < budget/3-scaledTolerance(budget) {
		t.Fatalf("Close вернулся за %s: лок набора не был занят (ждали ≥ %s)", elapsed, budget/3)
	}
	if processAlive(pid) {
		t.Fatalf("процесс набора %d жив после Close", pid)
	}
	if err := portFree(listenHost(m.rt.bindIP), port); err != nil {
		t.Fatalf("порт %d занят после Close: %v", port, err)
	}
}

func scaledTolerance(budget time.Duration) time.Duration {
	tol := budget / 10
	if tol > 150*time.Millisecond {
		tol = 150 * time.Millisecond
	}
	return tol
}

// shutdownTestSlack — допуск на планировщик к бюджету остановки: растёт с
// бюджетом, чтобы медленный раннер не ронял тест, но итог остаётся много
// меньше systemd TimeoutStopSec=15 с.
func shutdownTestSlack(budget time.Duration) time.Duration {
	if slack := budget / 2; slack > 500*time.Millisecond {
		return slack
	}
	return 500 * time.Millisecond
}

// Run останавливается в общем бюджете, даже если активное HTTP-соединение
// панели не отдало заголовки: Shutdown идёт параллельно CloseUntil под одним
// дедлайном, а не отдельными 5 s до него.
func TestRunHangingHTTPConnectionFitsShutdownBudget(t *testing.T) {
	// Бюджет больше, чем в остальных тестах: фиксированный оверхед
	// планировщика под -race — малая доля от 2 с, поэтому budget+slack
	// (1.5×budget) переживает шум, но остаётся ниже 2×budget: регресс
	// «две последовательные фазы с полным бюджетом» даёт 2×budget и валит тест.
	budget := 2 * time.Second
	limit := budget + shutdownTestSlack(budget)
	tried := []int{}
	for attempt := 1; attempt <= 10; attempt++ {
		port := freePort(t, tried...)
		tried = append(tried, port)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		dir := t.TempDir()
		go func() {
			done <- run(ctx, Options{
				DataDir:        dir,
				Host:           "127.0.0.1",
				Port:           port,
				Version:        "test",
				CLIPath:        fakeBin,
				Auth:           AuthOptions{Off: true},
				Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
				shutdownBudget: budget,
			})
		}()
		var conn net.Conn
		var startErr error
		deadline := time.Now().Add(5 * time.Second)
		for {
			c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 500*time.Millisecond)
			if err == nil {
				conn = c
				break
			}
			select {
			case err := <-done:
				cancel()
				startErr = err
			default:
			}
			if startErr != nil {
				break
			}
			if time.Now().After(deadline) {
				cancel()
				t.Fatal("сервер панели не поднялся")
			}
			time.Sleep(20 * time.Millisecond)
		}
		if startErr == nil {
			select {
			case err := <-done:
				cancel()
				startErr = err
			default:
			}
		}
		if startErr != nil {
			if conn != nil {
				_ = conn.Close()
			}
			if errors.Is(startErr, syscall.EADDRINUSE) && attempt < 10 {
				continue // порт занял параллельный процесс между freePort и bind
			}
			t.Fatalf("run завершился до старта сервера: %v", startErr)
		}
		// Неполный заголовок держит соединение активным: Shutdown ждёт его до
		// ReadHeaderTimeout, но обязан уложиться в общий бюджет.
		if _, err := conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: 127.0.0.1\r\n")); err != nil {
			_ = conn.Close()
			cancel()
			t.Fatalf("запрос в панель: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
		start := time.Now()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				_ = conn.Close()
				if errors.Is(err, syscall.EADDRINUSE) && attempt < 10 {
					continue // dial попал в чужой сервер: наш run не смог занять порт
				}
				t.Fatalf("run: %v", err)
			}
		case <-time.After(limit):
			_ = conn.Close()
			t.Fatal("run не вернулся за бюджет остановки")
		}
		_ = conn.Close()
		if elapsed := time.Since(start); elapsed > limit {
			t.Fatalf("run остановился за %s, бюджет %s", elapsed, budget)
		}
		if err := portFree("127.0.0.1", port); err != nil {
			t.Fatalf("порт %d занят после run: %v", port, err)
		}
		return
	}
	t.Fatal("не удалось запустить панель: все попытки заняли порт")
}
