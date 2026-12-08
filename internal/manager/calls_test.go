package manager

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
)

type callsBody struct {
	Set   string `json:"set"`
	Calls []struct {
		Time   string `json:"time"`
		Seq    uint64 `json:"seq"`
		Set    string `json:"set"`
		Client string `json:"client"`
		Server string `json:"server"`
		Tool   string `json:"tool"`
		MS     int64  `json:"ms"`
		Failed bool   `json:"failed"`
		Error  string `json:"error"`
	} `json:"calls"`
	Counters []struct {
		Client   string `json:"client"`
		Set      string `json:"set"`
		Server   string `json:"server"`
		Tool     string `json:"tool"`
		Calls    int64  `json:"calls"`
		Failures int64  `json:"failures"`
		TotalMs  int64  `json:"totalMs"`
		P50Ms    int64  `json:"p50ms"`
		P95Ms    int64  `json:"p95ms"`
	} `json:"counters"`
	Unreachable []string `json:"unreachable"`
	Schema      *struct {
		Bytes  int64 `json:"schemaBytes"`
		Tokens int64 `json:"schemaTokens"`
		Tools  int   `json:"tools"`
	} `json:"schema"`
}

// addSetBody заводит набор с произвольным телом (open, port).
func (e *env) addSetBody(t *testing.T, body map[string]any) string {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/sets", body)
	status(t, w, http.StatusCreated)
	return decode[struct {
		ID string `json:"id"`
	}](t, w).ID
}

// fakeStats отдаёт снимок на /stats и запоминает Authorization последнего
// запроса: так проверяется, что ключ набора уходит, а у открытого — нет.
func fakeStats(t *testing.T, snap stats.Snapshot) (*httptest.Server, *atomic.Value) {
	t.Helper()
	auth := &atomic.Value{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	}))
	t.Cleanup(srv.Close)
	return srv, auth
}

func serverPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("разбор адреса фейка: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("порт фейка: %v", err)
	}
	return port
}

// markRunning кладёт в runtime фиктивный живой процесс набора на port.
func markRunning(m *Manager, id string, port int) {
	done := make(chan struct{})
	close(done)
	m.rt.mu.Lock()
	m.rt.procs[id] = &process{port: port, startedAt: time.Now(), done: done}
	m.rt.mu.Unlock()
}

func TestCallsMergeAndLimit(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	openID := e.addSetBody(t, map[string]any{"name": "open", "servers": []string{"fs"}, "open": true})
	closedID := e.addSetBody(t, map[string]any{"name": "closed", "servers": []string{"fs"}})
	openSet, closedSet := e.m.store.Set(openID), e.m.store.Set(closedID)
	if openSet.Token != "" || closedSet.Token == "" {
		t.Fatalf("ключи наборов: open=%q closed=%q", openSet.Token, closedSet.Token)
	}

	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	openSrv, openAuth := fakeStats(t, stats.Snapshot{
		Set: openID,
		Counters: []stats.Counter{{
			Client: stats.AnonymousLabel, Server: "fix", Tool: "echo",
			Calls: 3, TotalMs: 31, P50Ms: 9, P95Ms: 14,
		}},
		Tail: []stats.Call{
			{Time: base.Add(3 * time.Second), Client: stats.AnonymousLabel, Server: "fix", Tool: "echo", Millis: 12},
			{Time: base.Add(time.Second), Client: stats.AnonymousLabel, Server: "fix", Tool: "echo", Millis: 10},
		},
	})
	closedSrv, closedAuth := fakeStats(t, stats.Snapshot{
		Set: closedID,
		Schema: &stats.Schema{
			Bytes: 174 * 1024, Tokens: stats.TokensOf(174 * 1024), Tools: 421,
		},
		Counters: []stats.Counter{{
			Client: "opencode/2.2.6", Server: "git", Tool: "status",
			Calls: 1, Failures: 1, TotalMs: 40, P50Ms: 40, P95Ms: 40,
		}},
		Tail: []stats.Call{{
			Time: base.Add(2 * time.Second), Client: "opencode/2.2.6", Server: "git", Tool: "status",
			Millis: 40, Failed: true, Message: "boom",
		}},
	})
	markRunning(e.m, openID, serverPort(t, openSrv))
	markRunning(e.m, closedID, serverPort(t, closedSrv))

	w := e.do(t, http.MethodGet, "/api/calls", nil)
	status(t, w, http.StatusOK)
	var got callsBody
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("разбор /api/calls: %v", err)
	}
	if len(got.Calls) != 3 {
		t.Fatalf("вызовов = %d, ожидалось 3: %s", len(got.Calls), w.Body.String())
	}
	if got.Calls[0].Set != openID || got.Calls[1].Set != closedID || got.Calls[2].Set != openID {
		t.Fatalf("порядок слияния: %+v", got.Calls)
	}
	if got.Schema != nil {
		t.Fatalf("объединённый ответ несёт вес одного набора: %+v", got.Schema)
	}
	if !got.Calls[1].Failed || got.Calls[1].Error == "" || got.Calls[0].Failed {
		t.Fatalf("провал должен быть помечен: %+v", got.Calls)
	}
	if got.Calls[1].Error != "boom" || got.Calls[1].MS != 40 {
		t.Fatalf("хвост закрытого набора: %+v", got.Calls[1])
	}
	if len(got.Counters) != 2 {
		t.Fatalf("счётчиков = %d, ожидалось 2: %s", len(got.Counters), w.Body.String())
	}
	var openRow, closedRow bool
	for _, c := range got.Counters {
		switch c.Set {
		case openID:
			openRow = c.Client == stats.AnonymousLabel && c.Calls == 3 && c.TotalMs == 31 && c.P50Ms == 9 && c.P95Ms == 14
		case closedID:
			closedRow = c.Client == "opencode/2.2.6" && c.Failures == 1
		}
	}
	if !openRow || !closedRow {
		t.Fatalf("счётчики после слияния: %+v", got.Counters)
	}
	if openAuth.Load() != "" {
		t.Fatalf("открытый набор получил Authorization %q", openAuth.Load())
	}
	if want := "Bearer " + closedSet.Token; closedAuth.Load() != want {
		t.Fatalf("закрытый набор: Authorization %q, ожидался %q", closedAuth.Load(), want)
	}

	w = e.do(t, http.MethodGet, "/api/calls?set="+closedID, nil)
	status(t, w, http.StatusOK)
	got = decode[callsBody](t, w)
	if got.Set != closedID || len(got.Calls) != 1 || got.Calls[0].Set != "" || len(got.Counters) != 1 {
		t.Fatalf("/api/calls?set=%s: %s", closedID, w.Body.String())
	}
	if got.Schema == nil || got.Schema.Tools != 421 || got.Schema.Tokens != 44544 {
		t.Fatalf("/api/calls?set=%s: schema = %+v, ожидался вес 174 КБ / 421", closedID, got.Schema)
	}

	w = e.do(t, http.MethodGet, "/api/calls?set="+openID+"&limit=1", nil)
	status(t, w, http.StatusOK)
	got = decode[callsBody](t, w)
	if len(got.Calls) != 1 || got.Calls[0].Time != base.Add(3*time.Second).Format(time.RFC3339Nano) {
		t.Fatalf("limit=1: %s", w.Body.String())
	}
}

// Запрос /stats уходит как служебный вызов панели: без заявки и доказательства
// набор отдал бы только редактированный снимок, и панель потеряла бы метки
// клиентов и тексты ошибок.
func TestCallsStatsSentAsPanelCall(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "panel", "servers": []string{"fs"}})
	set := e.m.store.Set(id)
	if set == nil || set.ServiceToken == "" {
		t.Fatalf("у набора нет служебного токена: %+v", set)
	}

	caller := make(chan [2]string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claim := r.Header.Get(stats.ServiceCallHeader)
		proof := r.Header.Get(stats.ServiceTokenHeader)
		caller <- [2]string{claim, proof}
		snap := stats.Snapshot{Set: id}
		// Полный снимок — только с заявкой и доказательством: так тест ловит
		// потерю любого из заголовков.
		if claim == stats.ServiceCallerPanel && proof == set.ServiceToken {
			snap = stats.Snapshot{
				Set: id,
				Counters: []stats.Counter{{
					Client: "key:abc", Server: "fs", Tool: "read", Calls: 1,
				}},
				Tail: []stats.Call{{
					Client: "key:abc", Server: "fs", Tool: "read",
					Millis: 12, Failed: true, Message: "boom",
				}},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer srv.Close()
	markRunning(e.m, id, serverPort(t, srv))

	w := e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
	status(t, w, http.StatusOK)
	select {
	case got := <-caller:
		if got[0] != stats.ServiceCallerPanel {
			t.Fatalf("%s = %q, ожидалось %q", stats.ServiceCallHeader, got[0], stats.ServiceCallerPanel)
		}
		if got[1] != set.ServiceToken {
			t.Fatalf("%s = %q, ожидался служебный токен набора", stats.ServiceTokenHeader, got[1])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("/api/calls не сходил в /stats набора")
	}

	got := decode[callsBody](t, w)
	if len(got.Calls) != 1 || got.Calls[0].Client != "key:abc" || got.Calls[0].Error != "boom" {
		t.Fatalf("/api/calls потерял данные полного снимка: %s", w.Body.String())
	}
	if len(got.Counters) != 1 || got.Counters[0].Client != "key:abc" {
		t.Fatalf("/api/calls потерял метку клиента: %s", w.Body.String())
	}
}

// Редирект /stats не должен уносить служебное доказательство на другой хост
// или порт: клиент отклоняет его до второго запроса.
func TestCallsStatsRedirectKeepsProof(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "redirect", "servers": []string{"fs"}})
	set := e.m.store.Set(id)
	if set == nil || set.ServiceToken == "" {
		t.Fatalf("у набора нет служебного токена: %+v", set)
	}

	var leaked, hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get(stats.ServiceTokenHeader) != "" {
			leaked.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	// Другой порт на том же хосте: SameHostRedirect сравнивает Host целиком,
	// поэтому порт тоже отделяет.
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(stats.ServiceTokenHeader); got != set.ServiceToken {
			t.Errorf("набор получил доказательство %q, ожидался токен набора", got)
		}
		http.Redirect(w, r, other.URL+"/stats", http.StatusFound)
	}))
	defer first.Close()

	_, err := e.m.fetchSetStats(context.Background(), set, serverPort(t, first))
	if err == nil {
		t.Fatal("редирект на другой порт не отклонён")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("редирект дошёл до чужого хоста: %d запросов", n)
	}
	if n := leaked.Load(); n != 0 {
		t.Fatalf("доказательство ушло на чужой хост: %d запросов", n)
	}
}

// Остановленный набор отдаёт свой журнал с диска: панель не должна показывать
// «0 вызовов» там, где /api/stats видит те же вызовы в истории.
func TestCallsStoppedReadsHistory(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "stopped", "servers": []string{"fs"}})

	h, err := stats.OpenHistory(e.m.statsDir(id), nil)
	if err != nil {
		t.Fatalf("история набора: %v", err)
	}
	h.Record("opencode", "fs", "read", 12, nil)
	h.Record("opencode", "fs", "read", 30, errors.New("boom"))
	if err := h.Close(); err != nil {
		t.Fatalf("закрытие истории: %v", err)
	}

	w := e.do(t, http.MethodGet, "/api/calls", nil)
	status(t, w, http.StatusOK)
	got := decode[callsBody](t, w)
	if len(got.Unreachable) != 0 {
		t.Fatalf("остановленный набор попал в unreachable: %s", w.Body.String())
	}
	if len(got.Calls) != 2 || len(got.Counters) != 1 {
		t.Fatalf("история остановленного набора: %s", w.Body.String())
	}
	failed := 0
	for _, c := range got.Calls {
		if c.Set != id || c.Client != "opencode" || c.Tool != "read" {
			t.Fatalf("строка хвоста: %+v", c)
		}
		if c.Failed {
			failed++
			if c.Error != "boom" || c.MS != 30 {
				t.Fatalf("провал в хвосте: %+v", c)
			}
		}
	}
	if failed != 1 {
		t.Fatalf("провалов в хвосте = %d, ожидался 1: %+v", failed, got.Calls)
	}
	if c := got.Counters[0]; c.Calls != 2 || c.Failures != 1 || c.TotalMs != 42 || c.Client != "opencode" || c.Server != "fs" {
		t.Fatalf("счётчик остановленного набора: %+v", c)
	}

	w = e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
	status(t, w, http.StatusOK)
	got = decode[callsBody](t, w)
	if got.Set != id || len(got.Calls) != 2 || len(got.Counters) != 1 {
		t.Fatalf("/api/calls?set=%s: %s", id, w.Body.String())
	}
	if got.Calls[0].Set != "" {
		t.Fatalf("в ответе одного набора поле set строки должно быть пустым: %+v", got.Calls[0])
	}
}

// /api/calls — полный снимок панели в любом состоянии набора: редакция для
// анонимного читателя остаётся в /stats самого набора, а не в панели. Раньше
// остановленный открытый набор терял метку клиента и текст ошибки.
func TestCallsSameRedactionRunningAndStopped(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	openID := e.addSetBody(t, map[string]any{"name": "open", "servers": []string{"fs"}, "open": true})
	keyedID := e.addSetBody(t, map[string]any{"name": "keyed", "servers": []string{"fs"}})
	ids := []string{openID, keyedID}

	for _, id := range ids {
		h, err := stats.OpenHistory(e.m.statsDir(id), nil)
		if err != nil {
			t.Fatalf("история набора %s: %v", id, err)
		}
		h.Record("alice", "fs", "read", 12, nil)
		h.Record("alice", "fs", "read", 30, errors.New("boom"))
		if err := h.Close(); err != nil {
			t.Fatalf("закрытие истории %s: %v", id, err)
		}
	}

	// full — метки строк хвоста и счётчиков: ровно то, что раньше терялось у
	// остановленного открытого набора.
	full := func(id string) (rows, counters []string) {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
		status(t, w, http.StatusOK)
		got := decode[callsBody](t, w)
		for _, c := range got.Calls {
			rows = append(rows, c.Client+"/"+c.Error)
		}
		for _, c := range got.Counters {
			counters = append(counters, c.Client)
		}
		return rows, counters
	}
	wantRows := []string{"alice/boom", "alice/"}
	wantCounters := []string{"alice"}

	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	for _, id := range ids {
		rows, counters := full(id)
		if !slices.Equal(rows, wantRows) || !slices.Equal(counters, wantCounters) {
			t.Fatalf("остановленный набор %s: строки %v, счётчики %v", id, rows, counters)
		}
		// Тот же снимок от живого /stats набора.
		srv, _ := fakeStats(t, stats.Snapshot{
			Set: id,
			Counters: []stats.Counter{{
				Client: "alice", Server: "fs", Tool: "read", Calls: 2, Failures: 1,
				TotalMs: 42, P50Ms: 12, P95Ms: 30,
			}},
			Tail: []stats.Call{
				{Time: base.Add(2 * time.Second), Client: "alice", Server: "fs", Tool: "read", Millis: 30, Failed: true, Message: "boom"},
				{Time: base.Add(time.Second), Client: "alice", Server: "fs", Tool: "read", Millis: 12},
			},
		})
		markRunning(e.m, id, serverPort(t, srv))
		rows, counters = full(id)
		if !slices.Equal(rows, wantRows) || !slices.Equal(counters, wantCounters) {
			t.Fatalf("работающий набор %s: строки %v, счётчики %v", id, rows, counters)
		}
	}
}

func TestCallsStoppedAndUnreachable(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	stoppedID := e.addSetBody(t, map[string]any{"name": "stopped", "servers": []string{"fs"}})
	deadID := e.addSetBody(t, map[string]any{"name": "dead", "servers": []string{"fs"}})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("свободный порт: %v", err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	markRunning(e.m, deadID, freePort)

	w := e.do(t, http.MethodGet, "/api/calls?set="+stoppedID, nil)
	status(t, w, http.StatusOK)
	got := decode[callsBody](t, w)
	if len(got.Calls) != 0 || len(got.Counters) != 0 || len(got.Unreachable) != 0 {
		t.Fatalf("остановленный набор: %s", w.Body.String())
	}

	w = e.do(t, http.MethodGet, "/api/calls?set="+deadID, nil)
	status(t, w, http.StatusOK)
	got = decode[callsBody](t, w)
	if len(got.Calls) != 0 || len(got.Counters) != 0 || len(got.Unreachable) != 1 || got.Unreachable[0] != deadID {
		t.Fatalf("недоступный набор: %s", w.Body.String())
	}

	w = e.do(t, http.MethodGet, "/api/calls", nil)
	status(t, w, http.StatusOK)
	got = decode[callsBody](t, w)
	if len(got.Unreachable) != 1 || got.Unreachable[0] != deadID {
		t.Fatalf("слияние всех наборов: %s", w.Body.String())
	}

	w = e.do(t, http.MethodGet, "/api/calls?set=missing", nil)
	status(t, w, http.StatusNotFound)
}
