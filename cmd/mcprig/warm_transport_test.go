package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// warmEndpoint ходит через общий downstream.HTTPTransport: bearer на месте,
// путь набора /mcp, без панельной метки — warm обычный клиент.
func TestWarmEndpointUsesSetTransport(t *testing.T) {
	var mu sync.Mutex
	var auths, callers, paths []string
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"servers":[{"name":"a"}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	srv.AddTool(
		&mcp.Tool{Name: "list_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := `{"a":[{"name":"run"}]}`
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		callers = append(callers, r.Header.Get("X-MCPRig-Caller"))
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	o := &warmConfig{Token: "warm-token", Timeout: 5 * time.Second}
	res := warmEndpoint(context.Background(), o, "set", ts.URL+"/mcp")
	if res.Error != "" {
		t.Fatalf("прогрев не прошёл: %s", res.Error)
	}
	if res.Tools != 1 {
		t.Fatalf("инструментов %d, ждём 1", res.Tools)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(auths) == 0 {
		t.Fatal("набор не получил ни одного запроса")
	}
	for i := range auths {
		if auths[i] != "Bearer warm-token" {
			t.Fatalf("запрос %d без bearer: %q", i, auths[i])
		}
		if paths[i] != "/mcp" {
			t.Fatalf("запрос %d не на /mcp: %q", i, paths[i])
		}
		if callers[i] != "" {
			t.Fatalf("запрос %d с панельной меткой: %q", i, callers[i])
		}
	}
}
