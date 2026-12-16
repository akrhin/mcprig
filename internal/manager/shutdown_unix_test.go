//go:build unix

package manager

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/registry"
)

// Интеграционный тест зависших фаз: проба здоровья игнорирует отмену, набор
// заморожен (SIGSTOP — не отвечает на SIGTERM) и его лок занят, вебхук висит
// без ответа. Close обязан вернуться в пределах общего бюджета, при этом
// процесс убит, порт свободен.
func TestCloseWithAllPhasesHangingFitsBudget(t *testing.T) {
	requirePOSIX(t, "SIGSTOP и SIGTERM-семантика для зависшего набора")
	budget := 1500 * time.Millisecond
	probeStarted := make(chan struct{}, 1)
	probeRelease := make(chan struct{})
	var probeOnce sync.Once
	releaseProbe := func() { probeOnce.Do(func() { close(probeRelease) }) }
	defer releaseProbe()

	hookStarted := make(chan struct{})
	hookRelease := make(chan struct{})
	var hookOnce sync.Once
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hookOnce.Do(func() { close(hookStarted) })
		// Тело дочитываем: иначе сервер не замечает обрыв клиента и не
		// отменяет r.Context() (зависший хендлер держал бы Close сервера).
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done(): // отмена клиента на дедлайне остановки
		case <-hookRelease:
		}
	}))
	defer func() {
		close(hookRelease)
		hookSrv.Close()
	}()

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
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			<-probeRelease // отмену контекста проба нарочно игнорирует
			return setHealth{}
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	e := &env{m: m, dir: dir}
	e.addServer(t, "fake")
	id := e.addSet(t, "hang", "fake")
	set := m.store.Set(id)
	if _, err := m.startSet(context.Background(), set); err != nil {
		t.Fatalf("старт набора: %v", err)
	}
	st := m.rt.status(set)
	if !st.Running || st.PID <= 0 {
		t.Fatalf("набор не запустился: %+v", st)
	}
	pid, port := st.PID, st.Port

	// Замораживаем процесс набора: SIGTERM ему не страшен, порт остаётся занят
	// до SIGKILL. Заодно занимаем лок набора, как это делает стартующий набор.
	if err := platform.KillGroup(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("SIGSTOP набору: %v", err)
	}
	defer func() { _ = platform.KillGroup(pid, syscall.SIGCONT) }()
	l := m.rt.SetLock(id)
	l.Lock()
	lockHeld := true
	defer func() {
		if lockHeld {
			l.Unlock()
		}
	}()

	// Вебхук в полёте: должен дождаться остановки в остатке бюджета.
	m.rt.notify.emit(hookSrv.URL, id, "", "set.crashed", 1)

	select {
	case <-probeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("фоновый опрос не дошёл до зависшей пробы")
	}
	select {
	case <-hookStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("вебхук не дошёл до зависшего сервера")
	}

	start := time.Now()
	m.Close()
	elapsed := time.Since(start)
	// Close обязан вернуться в пределах бюджета; допуск — только на планировщик.
	if elapsed > budget+shutdownTestSlack(budget) {
		t.Fatalf("Close вернулся за %s, бюджет остановки %s", elapsed, budget)
	}
	if processAlive(pid) {
		t.Fatalf("процесс набора %d жив после Close", pid)
	}
	if err := portFree(listenHost(m.rt.bindIP), port); err != nil {
		t.Fatalf("порт %d занят после Close: %v", port, err)
	}

	// Отпускаем лок и пробу: фоновые горутины обязаны завершиться, не течь.
	l.Unlock()
	lockHeld = false
	releaseProbe()
	select {
	case <-m.healthDone:
	case <-time.After(5 * time.Second):
		t.Fatal("опрос здоровья не завершился после освобождения пробы")
	}
}
