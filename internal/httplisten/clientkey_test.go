package httplisten

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// The key fingerprint must reach the tool handler on the context even when the
// key has a note: the note replaces the display label, and a rate limit that
// bucketed by the label would give two keys one bucket (or let one caller mint
// quotas by changing its client info). This walks the real HTTP handler.
func TestClientKeyReachesHandler(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-set", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "who", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "key:" + stats.ClientKey(ctx)}}}, nil
		},
	)
	cfg := &config.Config{Transport: &config.HTTPTransport{
		AuthToken: testToken,
		// Подпись ключа: метка для /stats станет этой строкой, отпечатка в ней
		// нет — и всё равно инструмент обязан увидеть отпечаток.
		ClientNames: map[string]string{stats.Fingerprint(testToken): "named-caller"},
	}}
	h, err := New(cfg, srv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}},` +
		`"name":"who","arguments":{}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "who")
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	raw := drain(t, res)
	want := "key:" + stats.Fingerprint(testToken)
	if !strings.Contains(raw, want) {
		t.Fatalf("инструмент не увидел отпечаток ключа (%s): %q", want, raw)
	}
}

// An open set has no key, so the caller's address must reach the handler: it is
// the only thing a rate limit can bucket such a caller by.
func TestClientAddrReachesHandler(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-set", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "who", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "addr:" + stats.ClientAddr(ctx)}}}, nil
		},
	)
	h, err := New(&config.Config{Transport: &config.HTTPTransport{AllowAnonymous: true}}, srv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	body := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}},` +
		`"name":"who","arguments":{}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "who")
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	raw := drain(t, res)
	if !strings.Contains(raw, `addr:127.0.0.1`) {
		t.Fatalf("инструмент не увидел адрес клиента: %q", raw)
	}
}

// The Host must reach the tool handler: on a wildcard bind it is the only
// address the /tool-out marker can name, and the marker must match what the
// client itself used. An absent Host leaves the marker relative.
func TestRequestHostReachesHandler(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-set", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "who", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "host:" + stats.RequestHost(ctx)}}}, nil
		},
	)
	cfg := &config.Config{Transport: &config.HTTPTransport{
		AuthToken: testToken,
		// Политика хостов — своя, поэтому не-loopback имя проходит guard.
		AllowedHosts: []string{"*"},
	}}
	h, err := New(cfg, srv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	body := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}},` +
		`"name":"who","arguments":{}}}`
	for _, c := range []struct{ name, host, want string }{
		// The address the client used includes the set's own port — the same
		// shape a marker has to carry.
		{"authority with port", "example.test:9221", "host:example.test:9221"},
		{"no host header", "", "host:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://example.test:9221/mcp", strings.NewReader(body))
			req.Host = c.host
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2026-07-28")
			req.Header.Set("Mcp-Method", "tools/call")
			req.Header.Set("Mcp-Name", "who")
			req.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			raw := rec.Body.String()
			// Точный текст инструмента, а не подстрока "host:": иначе
			// протёкший "host:example.test:9221" сошёл бы за пустой Host.
			if !strings.Contains(raw, `"text":"`+c.want+`"`) {
				t.Fatalf("инструмент не увидел Host %q (ожидался текст %q): %q", c.host, c.want, raw)
			}
			if c.host == "" && strings.Contains(raw, "example.test") {
				t.Fatalf("пустой Host подменился адресом из URL запроса: %q", raw)
			}
		})
	}
}

// Порт в Host называет клиент или прокси и может быть чужим: /tool-out живёт
// на слушателе набора, поэтому маркер обязан нести порт слушателя, а имя —
// из Host, который клиент уже доказал. Нулевой порт в конфиге — прежнее
// поведение (TestRequestHostReachesHandler): готового порта нет, и Host
// остаётся как пришёл.
func TestRequestHostGetsListenerPort(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-set", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "who", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "host:" + stats.RequestHost(ctx)}}}, nil
		},
	)
	cfg := &config.Config{Transport: &config.HTTPTransport{
		AuthToken:    testToken,
		AllowedHosts: []string{"*"},
		Port:         9611,
	}}
	h, err := New(cfg, srv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	body := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}},` +
		`"name":"who","arguments":{}}}`
	for _, c := range []struct{ name, host, want string }{
		{"foreign port is replaced by the listener's", "127.0.0.1:6633", "host:127.0.0.1:9611"},
		{"host without port gets the listener's", "127.0.0.1", "host:127.0.0.1:9611"},
		{"ipv6 host with foreign port", "[::1]:6633", "host:[::1]:9611"},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9611/mcp", strings.NewReader(body))
			req.Host = c.host
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2026-07-28")
			req.Header.Set("Mcp-Method", "tools/call")
			req.Header.Set("Mcp-Name", "who")
			req.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			raw := rec.Body.String()
			if !strings.Contains(raw, `"text":"`+c.want+`"`) {
				t.Fatalf("инструмент увидел Host %q, ожидался текст %q: %q", c.host, c.want, raw)
			}
		})
	}
}

// N3: связанный порт старше transport.port. Конфиг говорит 9661 (по нему
// SIGHUP сравнивает транспорт), а слушатель занял 9611: authority Host — и
// маркер, который из него строится, — обязаны назвать 9611.
func TestRequestHostGetsBoundListeningPort(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-set", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "who", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "host:" + stats.RequestHost(ctx)}}}, nil
		},
	)
	cfg := &config.Config{Transport: &config.HTTPTransport{
		AuthToken:    testToken,
		AllowedHosts: []string{"*"},
		Port:         9661,
	}}
	h, err := NewListening(cfg, srv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil, 9611)
	if err != nil {
		t.Fatalf("NewListening: %v", err)
	}

	body := `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}},` +
		`"name":"who","arguments":{}}}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9611/mcp", strings.NewReader(body))
	req.Host = "127.0.0.1:6633"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "who")
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw := rec.Body.String()
	if !strings.Contains(raw, `"text":"host:127.0.0.1:9611"`) {
		t.Fatalf("guard назвал configured порт вместо связанного: %q", raw)
	}
	if strings.Contains(raw, "9661") {
		t.Fatalf("authority Host назвал transport.port: %q", raw)
	}
}
