package manager

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// healthFixture поднимает фейковый набор, чей list_servers отдаёт text.
func healthFixture(t *testing.T, text string) (string, int) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	host, portText, err := net.SplitHostPort(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port: %v", err)
	}
	return host, port
}

// fetchSetHealth должен донести unknown до панели и не выдумывать health
// для сервера, которого нет в ответе.
func TestFetchSetHealthCarriesUnknown(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"servers":[{"name":"a","healthy":true,"unknown":true}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	host, portText, err := net.SplitHostPort(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	got := fetchSetHealth(context.Background(), host, port, "", "", true, []string{"a", "b"}, "test")
	if len(got.Servers) != 2 {
		t.Fatalf("серверов %d, ждём 2", len(got.Servers))
	}
	a := got.Servers[0]
	if a.Healthy == nil || !*a.Healthy || !a.Unknown {
		t.Fatalf("a: ждём healthy:true, unknown:true, получили healthy=%v unknown=%v", a.Healthy, a.Unknown)
	}
	b := got.Servers[1]
	if b.Healthy != nil || b.Unknown {
		t.Fatalf("b: ждём healthy:null, unknown:false, получили healthy=%v unknown=%v", b.Healthy, b.Unknown)
	}
}

// healthy:null из list_servers — «неизвестно», а не false: иначе idle-unload
// читается как отказ сервера.
func TestFetchSetHealthNullHealthy(t *testing.T) {
	host, port := healthFixture(t,
		`{"servers":[{"name":"idle1","healthy":null,"unknown":true,"state":"unloaded"},{"name":"ok1","healthy":true,"unknown":false},{"name":"bad1","healthy":false,"unknown":false,"error":"dial refused"}]}`)
	got := fetchSetHealth(context.Background(), host, port, "", "", true, []string{"idle1", "ok1", "bad1"}, "test")
	if len(got.Servers) != 3 {
		t.Fatalf("серверов %d, ждём 3", len(got.Servers))
	}
	idle, ok, bad := got.Servers[0], got.Servers[1], got.Servers[2]
	if idle.Healthy != nil || !idle.Unknown {
		t.Fatalf("idle1: ждём healthy:nil, unknown:true, получили healthy=%v unknown=%v", idle.Healthy, idle.Unknown)
	}
	if ok.Healthy == nil || !*ok.Healthy || ok.Unknown {
		t.Fatalf("ok1: ждём healthy:true, unknown:false, получили healthy=%v unknown=%v", ok.Healthy, ok.Unknown)
	}
	if bad.Healthy == nil || *bad.Healthy || bad.Unknown || bad.Error != "dial refused" {
		t.Fatalf("bad1: ждём healthy:false, unknown:false, error:dial refused, получили %+v", bad)
	}
}

// unknown-сервер (healthy:null) не порождает ложных server.unhealthy и строк
// журнала, даже если раньше он был здоров; реальный отказ — ровно одно событие.
func TestNoteHealthIgnoresUnknown(t *testing.T) {
	h := newHook(t, 0)
	logh := &captureHandler{}
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(logh))
	e.addServer(t, "idle1")
	e.addServer(t, "ok1")
	e.addServer(t, "bad1")
	id := e.addSet(t, "web", "idle1", "ok1", "bad1")
	if _, err := e.m.store.UpdateSet(id, json.RawMessage(`{"notify":{"webhook":"`+h.srv.URL+`"}}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}

	up := true
	e.m.noteHealth(id, setHealth{Servers: []serverHealth{
		{Name: "idle1", Healthy: &up},
		{Name: "ok1", Healthy: &up},
		{Name: "bad1", Healthy: &up},
	}})

	host, port := healthFixture(t,
		`{"servers":[{"name":"idle1","healthy":null,"unknown":true,"state":"unloaded"},{"name":"ok1","healthy":true,"unknown":false},{"name":"bad1","healthy":false,"unknown":false,"error":"dial refused"}]}`)
	view := fetchSetHealth(context.Background(), host, port, "", "", true, []string{"idle1", "ok1", "bad1"}, "test")
	e.m.noteHealth(id, view)
	e.m.noteHealth(id, view)
	e.m.rt.notify.drain(context.Background())

	h.want(t, 1)
	events, _ := h.got()
	if len(events) != 1 || events[0].Event != "server.unhealthy" || events[0].Server != "bad1" {
		t.Fatalf("события: %+v", events)
	}
	if _, n := logh.find("набор " + id + ": сервер idle1 unhealthy"); n != 0 {
		t.Fatalf("idle1 получил строку unhealthy: %d", n)
	}
	if _, n := logh.find("набор " + id + ": сервер bad1 unhealthy"); n != 1 {
		t.Fatalf("bad1: строк unhealthy %d, ждём 1", n)
	}
}

// Последовательность unhealthy → healthy:null (unknown/unloaded) → unhealthy:
// шаг с null полностью нейтрален — не сбрасывает notify.last/состояние, не
// пишет recovered и не даёт повторных события/строк на следующем отказе.
func TestNoteHealthNullSequenceNeutral(t *testing.T) {
	h := newHook(t, 0)
	logh := &captureHandler{}
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(logh))
	e.addServer(t, "bad1")
	id := e.addSet(t, "web", "bad1")
	if _, err := e.m.store.UpdateSet(id, json.RawMessage(`{"notify":{"webhook":"`+h.srv.URL+`"}}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	msg := "набор " + id + ": сервер bad1 unhealthy"
	key := id + "/bad1"
	lastEvent := func() string {
		e.m.rt.notify.mu.Lock()
		defer e.m.rt.notify.mu.Unlock()
		return e.m.rt.notify.last[key]
	}
	prev := func() (bool, bool) {
		e.m.health.mu.Lock()
		defer e.m.health.mu.Unlock()
		v, ok := e.m.health.last[id]["bad1"]
		return v, ok
	}
	down := false
	failure := func() setHealth {
		return setHealth{Servers: []serverHealth{{Name: "bad1", Healthy: &down, Error: "dial refused"}}}
	}

	// 1) Реальный отказ: unhealthy, одно событие и одна строка.
	e.m.noteHealth(id, failure())
	h.want(t, 1)
	if got := lastEvent(); got != "server.unhealthy" {
		t.Fatalf("notify.last = %q, ждём server.unhealthy", got)
	}
	if was, ok := prev(); !ok || was {
		t.Fatalf("состояние bad1 = %v (есть: %v), ждём healthy=false", was, ok)
	}
	if _, n := logh.find(msg); n != 1 {
		t.Fatalf("bad1 unhealthy строк: %d, ждём 1", n)
	}

	// 2) healthy:null/unknown:true/state:unloaded — полностью нейтрально.
	host, port := healthFixture(t,
		`{"servers":[{"name":"bad1","healthy":null,"unknown":true,"state":"unloaded"}]}`)
	view := fetchSetHealth(context.Background(), host, port, "", "", true, []string{"bad1"}, "test")
	if got := view.Servers[0]; got.Healthy != nil || !got.Unknown {
		t.Fatalf("фикстура: healthy=%v unknown=%v, ждём nil/true", got.Healthy, got.Unknown)
	}
	e.m.noteHealth(id, view)
	e.m.rt.notify.drain(context.Background())
	if got := lastEvent(); got != "server.unhealthy" {
		t.Fatalf("healthy:null сбросил notify.last: %q", got)
	}
	if was, ok := prev(); !ok || was {
		t.Fatalf("healthy:null изменил состояние bad1: %v (есть: %v)", was, ok)
	}
	if events, _ := h.got(); len(events) != 1 {
		t.Fatalf("healthy:null породил события: %+v", events)
	}
	if _, n := logh.find(msg); n != 1 {
		t.Fatalf("healthy:null добавил строк unhealthy: %d", n)
	}

	// 3) Снова unhealthy: состояние осталось прежним — ни нового события,
	// ни новой строки (мутант «nil = recovered» сбросил бы метку и повторил).
	e.m.noteHealth(id, failure())
	e.m.rt.notify.drain(context.Background())
	if was, ok := prev(); !ok || was {
		t.Fatalf("повторный отказ: состояние bad1 = %v (есть: %v), ждём unhealthy", was, ok)
	}
	if events, _ := h.got(); len(events) != 1 {
		t.Fatalf("повторный отказ после null породил события: %+v", events)
	}
	if _, n := logh.find(msg); n != 1 {
		t.Fatalf("повторный отказ после null добавил строк unhealthy: %d", n)
	}
	if got := lastEvent(); got != "server.unhealthy" {
		t.Fatalf("notify.last после повтора = %q, ждём server.unhealthy", got)
	}
}
