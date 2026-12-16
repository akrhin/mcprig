package manager

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// shutdownOrderManager — менеджер с коротким бюджетом остановки и без
// фоновых проб: тест проверяет порядок «дренаж HTTP → лок data-dir».
func shutdownOrderManager(t *testing.T, dir string, budget time.Duration) *Manager {
	t.Helper()
	m, err := New(Options{
		DataDir:        dir,
		Version:        "test",
		CLIPath:        fakeBin,
		Auth:           AuthOptions{Off: true},
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		healthEvery:    time.Hour,
		shutdownBudget: budget,
		probe:          func(context.Context, *registry.Set) setHealth { return setHealth{} },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

// hangingServer поднимает панель с хендлером /api/test/hang, который висит до
// release и не зависит от отмены контекста запроса. Возвращает сервер, адрес
// и канал, закрытый после входа хендлера.
func hangingServer(t *testing.T, m *Manager) (*http.Server, string, <-chan struct{}, <-chan struct{}, func()) {
	t.Helper()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	m.routes = append(m.routes, route{
		re: regexp.MustCompile(`^/api/test/hang$`),
		methods: map[string]handlerFunc{http.MethodGet: func(req *request) error {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			req.w.WriteHeader(http.StatusNoContent)
			return nil
		}},
	})
	srv := &http.Server{Handler: m.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()
	respDone := make(chan struct{})
	go func() {
		defer close(respDone)
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get("http://" + ln.Addr().String() + "/api/test/hang")
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		unblock()
		t.Fatal("хендлер не начал работу")
	}
	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			unblock()
			select {
			case <-respDone:
			case <-time.After(5 * time.Second):
			}
			<-serveDone
		})
	}
	return srv, ln.Addr().String(), entered, respDone, cleanup
}

// Пока HTTP-хендлер в полёте, Shutdown его ждёт: лок data-dir и контекст
// менеджера обязаны жить до дренажа, иначе второй менеджер возьмёт каталог
// и начнёт писать рядом с ещё работающими хендлерами.
func TestShutdownHoldsDataDirLockUntilHTTPDrain(t *testing.T) {
	dir := t.TempDir()
	m := shutdownOrderManager(t, dir, 2*time.Second)
	srv, _, _, _, cleanup := hangingServer(t, m)
	defer cleanup()

	if r, err := lockDataDir(dir); err == nil {
		r()
		t.Fatal("лок data-dir не держится работающим менеджером")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		m.shutdownWith(ctx, srv)
	}()
	time.Sleep(150 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("shutdown завершился при висящем хендлере")
	default:
	}
	if m.ctx.Err() != nil {
		t.Fatal("контекст менеджера отменён до дренажа HTTP-хендлеров")
	}
	if r, err := lockDataDir(dir); err == nil {
		r()
		t.Fatal("лок data-dir отпущен до завершения Shutdown")
	}

	cleanup()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown не завершился после дренажа хендлера")
	}
	if m.ctx.Err() == nil {
		t.Fatal("контекст менеджера не отменён после остановки")
	}
	r, err := lockDataDir(dir)
	if err != nil {
		t.Fatalf("лок data-dir не освобождён после остановки: %v", err)
	}
	r()
}

// Зависший хендлер не держит остановку дольше бюджета: по дедлайну Shutdown
// возвращается, лок отпускается, а контекст менеджера отменяется.
func TestShutdownReleasesDataDirLockAtDeadline(t *testing.T) {
	budget := 600 * time.Millisecond
	dir := t.TempDir()
	m := shutdownOrderManager(t, dir, budget)
	srv, _, _, _, cleanup := hangingServer(t, m)
	defer cleanup()

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	m.shutdownWith(ctx, srv)
	cancel()
	if elapsed := time.Since(start); elapsed > budget+shutdownTestSlack(budget) {
		t.Fatalf("shutdown вернулся за %s, бюджет %s", elapsed, budget)
	}
	if m.ctx.Err() == nil {
		t.Fatal("контекст менеджера не отменён по дедлайну остановки")
	}
	r, err := lockDataDir(dir)
	if err != nil {
		t.Fatalf("лок data-dir не освобождён по дедлайну остановки: %v", err)
	}
	r()
}
