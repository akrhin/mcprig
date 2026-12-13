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
	waitRunningOn(t, e.m, id)
}

// waitRunningOn — то же ожидание для любого менеджера, в том числе второго на
// том же каталоге данных.
func waitRunningOn(t *testing.T, m *Manager, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if set := m.store.Set(id); set != nil && m.rt.status(set).Running {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("набор %s не поднялся", id)
}

// waitNotRunningOn проверяет, что набор не поднялся за окно: Autostart успел бы
// завести процесс, если бы правило старта его пропустило.
func waitNotRunningOn(t *testing.T, m *Manager, id string) {
	t.Helper()
	for i := 0; i < 20; i++ {
		if m.rt.proc(id) != nil {
			t.Fatalf("набор %s поднят вопреки правилу старта", id)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// reopenManager поднимает второй менеджер на том же каталоге данных.
func reopenManager(t *testing.T, dir string) *Manager {
	t.Helper()
	m, err := New(Options{
		DataDir: dir,
		Version: "test",
		CLIPath: fakeBin,
		Auth:    AuthOptions{Off: true},
		Log:     discardLog(),
	})
	if err != nil {
		t.Fatalf("New на том же каталоге: %v", err)
	}
	t.Cleanup(m.Close)
	return m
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
	e.m.Close()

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

// TestResumeEndToEndAcrossManagerRestart: работавший resume-набор поднимается на
// новом менеджере с тем же каталогом данных после Close; остановленный вручную —
// нет.
func TestResumeEndToEndAcrossManagerRestart(t *testing.T) {
	cases := []struct {
		name     string
		stop     bool
		wantLive bool
	}{
		{"worked-before-shutdown", false, true},
		{"stopped-manually", true, false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Off: true})
			e.addServer(t, "fake")
			id := e.addSet(t, "s", "fake")
			if err := e.m.store.SetResume(id, true); err != nil {
				t.Fatalf("SetResume: %v", err)
			}
			status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
			if c.stop {
				status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil), http.StatusOK)
			}

			e.m.Close()
			wantState := "running"
			if c.stop {
				wantState = "stopped"
			}
			if got := e.m.store.Set(id); got == nil || got.LastState != wantState {
				t.Fatalf("после Close lastState = %+v, ждали %q", got, wantState)
			}

			m2 := reopenManager(t, e.dir)
			m2.Autostart()
			if c.wantLive {
				waitRunningOn(t, m2, id)
			} else {
				waitNotRunningOn(t, m2, id)
				if got := m2.store.Set(id); got == nil || got.LastState != "stopped" {
					t.Fatalf("состояние испорчено рестартом менеджера: %+v", got)
				}
			}
		})
	}
}

// TestDeleteServerWritesStoppedForIdleResumeSet: stopSets — явный демонтаж,
// поэтому stopped пишется и набору без работающего процесса: иначе удаление
// сервера оставило бы lastState=running и boot поднял разобранный набор.
func TestDeleteServerWritesStoppedForIdleResumeSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	if err := e.m.store.SetResume(id, true); err != nil {
		t.Fatalf("SetResume: %v", err)
	}
	if err := e.m.store.SetLastState(id, "running"); err != nil {
		t.Fatalf("SetLastState: %v", err)
	}

	w := e.do(t, http.MethodDelete, "/api/servers/fake", nil)
	status(t, w, http.StatusOK)
	// stopped[] — только работавшие: набор лежал, список пуст.
	got := decode[struct {
		Stopped []string `json:"stopped"`
	}](t, w)
	if len(got.Stopped) != 0 {
		t.Fatalf("stopped = %v, ждали пусто: %s", got.Stopped, w.Body.String())
	}
	if set := e.m.store.Set(id); set == nil || set.LastState != "stopped" {
		t.Fatalf("lastState после stopSets = %+v, ждали stopped", set)
	}
}

// TestRestartSetWritesRunning: рестарт набора пишет lastState=running.
func TestRestartSetWritesRunning(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil), http.StatusOK)
	if got := e.m.store.Set(id); got == nil || got.LastState != "stopped" {
		t.Fatalf("перед рестартом lastState = %+v", got)
	}

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/restart", nil), http.StatusOK)
	if got := e.m.store.Set(id); got == nil || got.LastState != "running" {
		t.Fatalf("после рестарта lastState = %+v", got)
	}
	if !e.m.rt.status(e.m.store.Set(id)).Running {
		t.Fatal("набор не работает после рестарта")
	}
}

// TestResumeRejectsNonBool: небулев resume — 400 с именем поля в POST и PUT.
func TestResumeRejectsNonBool(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"post-string", http.MethodPost, "/api/sets", `{"name":"x","servers":[],"resume":"yes"}`},
		{"post-number", http.MethodPost, "/api/sets", `{"name":"y","servers":[],"resume":1}`},
		{"put-string", http.MethodPut, "/api/sets/" + id, `{"resume":"yes"}`},
		{"put-number", http.MethodPut, "/api/sets/" + id, `{"resume":1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := e.do(t, c.method, c.path, c.body)
			status(t, w, http.StatusBadRequest)
			if !strings.Contains(w.Body.String(), "resume: ожидалось true или false") {
				t.Fatalf("ошибка не назвала поле: %s", w.Body.String())
			}
		})
	}
	// Небулево другое поле по-прежнему даёт общую ошибку.
	w := e.do(t, http.MethodPut, "/api/sets/"+id, `{"port":"yes"}`)
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "тело запроса должно быть JSON") {
		t.Fatalf("общая ошибка тела пропала: %s", w.Body.String())
	}
}

// TestExportRegistryCarriesResumeNotLastState: seedSet экспорта несёт resume и
// не несёт служебный lastState.
func TestExportRegistryCarriesResumeNotLastState(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	if err := e.m.store.SetResume(id, true); err != nil {
		t.Fatalf("SetResume: %v", err)
	}
	if err := e.m.store.SetLastState(id, "running"); err != nil {
		t.Fatalf("SetLastState: %v", err)
	}
	w := e.do(t, http.MethodGet, "/api/export/registry", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	if !strings.Contains(body, `"resume":true`) {
		t.Fatalf("экспорт потерял resume: %s", body)
	}
	if strings.Contains(body, "lastState") {
		t.Fatalf("экспорт отдал lastState: %s", body)
	}
}

// TestUpdateResumeOnStoppedSetOnlySetsFlag: PUT resume на остановленном наборе
// отвечает 200, флаг сохранён, набор не стартует.
func TestUpdateResumeOnStoppedSetOnlySetsFlag(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "s", "fake")
	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"resume": true})
	status(t, w, http.StatusOK)
	if !decode[struct {
		Resume bool `json:"resume"`
	}](t, w).Resume {
		t.Fatalf("ответ не показывает resume: %s", w.Body.String())
	}
	if set := e.m.store.Set(id); set == nil || !set.Resume {
		t.Fatalf("resume не сохранён: %+v", set)
	}
	if e.m.rt.proc(id) != nil || e.m.rt.status(e.m.store.Set(id)).Running {
		t.Fatal("правка resume запустила остановленный набор")
	}
}
