package manager

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/stats"
)

type probeRequest struct {
	auth, caller, proof, path string
}

// probeSet — фальшивый набор: пишет заголовки каждого запроса и отвечает
// инструментами, которые зовут health и промт.
type probeSet struct {
	mu   sync.Mutex
	reqs []probeRequest
}

func (p *probeSet) add(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, probeRequest{
		auth:   r.Header.Get("Authorization"),
		caller: r.Header.Get(stats.ServiceCallHeader),
		proof:  r.Header.Get(stats.ServiceTokenHeader),
		path:   r.URL.Path,
	})
}

func (p *probeSet) all() []probeRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]probeRequest(nil), p.reqs...)
}

func (p *probeSet) start(t *testing.T) (host string, port int) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"servers":[{"name":"a","healthy":true}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	srv.AddTool(
		&mcp.Tool{Name: "list_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"a":[{"name":"run","description":"делает дело"}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	srv.AddTool(
		&mcp.Tool{Name: "describe_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"commands":[{"name":"run","inputSchema":{"type":"object"}}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.add(r)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	var err error
	host, port, err = splitAddr(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	return host, port
}

func splitAddr(addr string) (string, int, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portText)
	return host, port, err
}

// Проба здоровья ходит через общий downstream.HTTPTransport: bearer на месте,
// путь набора /mcp, вызов помечен панельным.
func TestFetchSetHealthUsesSetTransport(t *testing.T) {
	p := &probeSet{}
	host, port := p.start(t)

	got := fetchSetHealth(context.Background(), host, port, "probe-token", "probe-service", false, []string{"a"}, "test")
	if len(got.Servers) != 1 || got.Servers[0].Healthy == nil || !*got.Servers[0].Healthy {
		t.Fatalf("проба не дошла до набора: %+v", got)
	}

	reqs := p.all()
	if len(reqs) == 0 {
		t.Fatal("набор не получил ни одного запроса")
	}
	for i, r := range reqs {
		if r.auth != "Bearer probe-token" {
			t.Fatalf("запрос %d без bearer: %q", i, r.auth)
		}
		if r.path != "/mcp" {
			t.Fatalf("запрос %d не на /mcp: %q", i, r.path)
		}
		if r.caller != stats.ServiceCallerPanel {
			t.Fatalf("запрос %d без метки панели: %q", i, r.caller)
		}
		if r.proof != "probe-service" {
			t.Fatalf("запрос %d без доказательства панели: %q", i, r.proof)
		}
	}
}

// Каталог промта — тот же путь: bearer, /mcp, метка панели.
func TestFetchSetCatalogUsesSetTransport(t *testing.T) {
	p := &probeSet{}
	host, port := p.start(t)

	cat := fetchSetCatalog(context.Background(), host, port, "probe-token", "probe-service", false, []string{"a"}, "test")
	if len(cat.Servers) != 1 || len(cat.Servers[0].Tools) != 1 {
		t.Fatalf("каталог не получен: %+v notes=%v", cat.Servers, cat.Notes)
	}
	if cat.Servers[0].Tools[0].Name != "run" || cat.Servers[0].Tools[0].Schema == "" {
		t.Fatalf("инструмент без схемы: %+v", cat.Servers[0].Tools[0])
	}

	reqs := p.all()
	if len(reqs) == 0 {
		t.Fatal("набор не получил ни одного запроса")
	}
	for i, r := range reqs {
		if r.auth != "Bearer probe-token" {
			t.Fatalf("запрос %d без bearer: %q", i, r.auth)
		}
		if r.path != "/mcp" {
			t.Fatalf("запрос %d не на /mcp: %q", i, r.path)
		}
		if r.caller != stats.ServiceCallerPanel {
			t.Fatalf("запрос %d без метки панели: %q", i, r.caller)
		}
		if r.proof != "probe-service" {
			t.Fatalf("запрос %d без доказательства панели: %q", i, r.proof)
		}
	}
}
