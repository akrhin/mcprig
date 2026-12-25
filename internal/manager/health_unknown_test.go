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
