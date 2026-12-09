package manager

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// waitRunning ждёт, пока набор поднимется: Autostart стартует в горутинах.
func waitRunning(t *testing.T, e *env, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if set := e.m.store.Set(id); set != nil && e.m.rt.status(set).Running {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("набор %s не поднялся", id)
}

// TestAutostartResumePredicate: boot-путь Autostart поднимает autostart=true и
// resume=true с lastState=running; resume со stopped/пустым lastState и набор
// без флагов остаются лежать; при обоих флагах autostart главнее.
func TestAutostartResumePredicate(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	cases := []struct {
		name      string
		autostart bool
		resume    bool
		lastState string
		want      bool
	}{
		{"autostart", true, false, "", true},
		{"resume-running", false, true, "running", true},
		{"resume-stopped", false, true, "stopped", false},
		{"resume-unknown", false, true, "", false},
		{"no-flags", false, false, "", false},
		{"both", true, true, "stopped", true},
	}
	ids := make(map[string]string, len(cases))
	for _, c := range cases {
		w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": c.name, "servers": []string{"fake"}})
		status(t, w, http.StatusCreated)
		id := decode[struct {
			ID string `json:"id"`
		}](t, w).ID
		ids[c.name] = id
		if c.autostart {
			if _, err := e.m.store.UpdateSet(id, json.RawMessage(`{"autostart":true}`)); err != nil {
				t.Fatalf("autostart %s: %v", c.name, err)
			}
		}
		if c.resume {
			if err := e.m.store.SetResume(id, true); err != nil {
				t.Fatalf("resume %s: %v", c.name, err)
			}
		}
		if c.lastState != "" {
			if err := e.m.store.SetLastState(id, c.lastState); err != nil {
				t.Fatalf("lastState %s: %v", c.name, err)
			}
		}
	}

	e.m.Autostart()
	for _, c := range cases {
		if c.want {
			waitRunning(t, e, ids[c.name])
		}
	}
	// К этому моменту Autostart прошёл весь список; лишний старт успел бы
	// завести процесс, поэтому проверяем и его, а не только статус.
	for i := 0; i < 20; i++ {
		for _, c := range cases {
			if c.want {
				continue
			}
			if e.m.rt.proc(ids[c.name]) != nil {
				t.Fatalf("набор %s поднят вопреки правилу старта", c.name)
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// TestSetsExposeResumeNotLastState: GET /api/sets отдаёт resume и не отдаёт
// lastState ни после старта, ни после остановки.
func TestSetsExposeResumeNotLastState(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"name": "r", "servers": []string{"fake"}, "resume": true,
	})
	status(t, w, http.StatusCreated)
	id := decode[struct {
		ID string `json:"id"`
	}](t, w).ID
	if !strings.Contains(w.Body.String(), `"resume":true`) {
		t.Fatalf("создание не вернуло resume: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "lastState") {
		t.Fatalf("создание отдало lastState: %s", w.Body.String())
	}

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	if got := e.m.store.Set(id); got == nil || got.LastState != "running" {
		t.Fatalf("после старта lastState = %+v", got)
	}
	list := e.do(t, http.MethodGet, "/api/sets", nil)
	status(t, list, http.StatusOK)
	if !strings.Contains(list.Body.String(), `"resume":true`) {
		t.Fatalf("список не отдал resume: %s", list.Body.String())
	}
	if strings.Contains(list.Body.String(), "lastState") {
		t.Fatalf("список отдал lastState: %s", list.Body.String())
	}

	// lastState из тела правки — не поле клиента: оно не меняется и не течёт.
	if w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"lastState": "stopped"}); w.Code != http.StatusOK {
		t.Fatalf("правка с lastState: %d %s", w.Code, w.Body.String())
	}
	if got := e.m.store.Set(id); got == nil || got.LastState != "running" {
		t.Fatalf("lastState из тела применён: %+v", got)
	}
	if strings.Contains(e.do(t, http.MethodGet, "/api/sets", nil).Body.String(), "lastState") {
		t.Fatal("список отдал lastState после правки")
	}
}

// TestUpdateResumeDoesNotRestartRunningSet: resume меняется на живом наборе без
// перезапуска процесса.
func TestUpdateResumeDoesNotRestartRunningSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	proc := e.m.rt.proc(id)
	if proc == nil {
		t.Fatal("набор не запущен перед правкой")
	}

	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"resume": true})
	status(t, w, http.StatusOK)
	got := decode[struct {
		Resume  bool          `json:"resume"`
		Runtime RuntimeStatus `json:"runtime"`
	}](t, w)
	if !got.Resume || !got.Runtime.Running {
		t.Fatalf("ответ не показывает resume и работу: %s", w.Body.String())
	}
	if e.m.rt.proc(id) != proc {
		t.Fatal("правка resume перезапустила набор")
	}
	if set := e.m.store.Set(id); set == nil || !set.Resume {
		t.Fatalf("resume не сохранён: %+v", set)
	}
}

// TestManualStartStopWritesLastState: ручные старт и остановка пишут lastState
// running/stopped, и stopped переживает повторное открытие стора.
func TestManualStartStopWritesLastState(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	if got := e.m.store.Set(id); got == nil || got.LastState != "running" {
		t.Fatalf("после старта lastState = %+v", got)
	}
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil), http.StatusOK)
	if got := e.m.store.Set(id); got == nil || got.LastState != "stopped" {
		t.Fatalf("после остановки lastState = %+v", got)
	}

	reopened, err := registry.Open(e.dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := reopened.Set(id); got == nil || got.LastState != "stopped" {
		t.Fatalf("stopped не пережил Open: %+v", got)
	}
}

// TestCloseKeepsLastState: остановка сервиса не пишет stopped — иначе resume
// никогда не сработает.
func TestCloseKeepsLastState(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	e.m.Close()
	if got := e.m.store.Set(id); got == nil || got.LastState != "running" {
		t.Fatalf("Close изменил lastState: %+v", got)
	}
}

// TestRestartManagerLeavesUnflaggedSetStopped: набор без флагов после рестарта
// менеджера на том же каталоге остаётся остановленным — поведение 0.9.3.
func TestRestartManagerLeavesUnflaggedSetStopped(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "plain", "fake")

	m2, err := New(Options{
		DataDir: e.dir,
		Version: "test",
		CLIPath: fakeBin,
		Auth:    AuthOptions{Off: true},
		Log:     discardLog(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer m2.Close()
	m2.Autostart()
	for i := 0; i < 20; i++ {
		if m2.rt.proc(id) != nil {
			t.Fatalf("набор без флагов поднялся после рестарта менеджера")
		}
		time.Sleep(25 * time.Millisecond)
	}
}
