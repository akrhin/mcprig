package httplisten

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSlowMCPBodyIsCut(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 250 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = old })

	h, _ := newHandler(t, testToken, nil)
	srv := httptest.NewServer(h)
	defer srv.Close()

	conn, err := net.DialTimeout("tcp", srv.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	const partial = `{"jsonrpc":"2.0","id":1,"method":"initialize"`
	_, err = fmt.Fprintf(conn,
		"POST /mcp HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nAccept: application/json, text/event-stream\r\nAuthorization: Bearer %s\r\nContent-Length: 1000\r\nConnection: close\r\n\r\n%s",
		testToken, partial)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	start := time.Now()
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodPost})
	elapsed := time.Since(start)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("сервер не оборвал медленное тело /mcp за %v: %v", elapsed, err)
		}
		if elapsed > time.Second {
			t.Fatalf("соединение оборвано слишком поздно: %v", elapsed)
		}
		return
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode < 400 {
		t.Fatalf("код %d, ожидалась ошибка: %s", res.StatusCode, body)
	}
	if elapsed > time.Second {
		t.Fatalf("дедлайн сработал слишком поздно: %v", elapsed)
	}
	t.Logf("slow /mcp body cut: status %d in %v, body %q", res.StatusCode, elapsed, strings.TrimSpace(string(body)))
}

// A long tool call runs after the request body is already read: the body read
// deadline must not abort its response (write side) or SSE streaming.
func TestLongMCPToolSurvivesBodyTimeout(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 150 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = old })

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "slow-set", Version: "0"}, nil)
	mcpSrv.AddTool(
		&mcp.Tool{Name: "slow", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
		},
	)
	cfg := &config.Config{Transport: &config.HTTPTransport{AuthToken: testToken}}
	h, err := New(cfg, mcpSrv, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow","arguments":{}}}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+testToken)
	start := time.Now()
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	got := drain(t, res)
	elapsed := time.Since(start)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("долгий вызов: статус %d, тело %q", res.StatusCode, got)
	}
	if !strings.Contains(got, "done") {
		t.Fatalf("долгий вызов: в ответе нет результата: %q", got)
	}
	if elapsed < 400*time.Millisecond {
		t.Fatalf("вызов завершился слишком рано (%v): тест не проверил долгий вызов", elapsed)
	}
}
