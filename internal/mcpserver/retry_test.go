package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// A dial that fails before the request reaches the upstream is repeated once,
// on a fresh session and after invokeRetryDelay: nothing ran, so the repeat is
// safe.
func TestInvokeRetriesFailedDial(t *testing.T) {
	var dials int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		if atomic.AddInt32(&dials, 1) == 1 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		return upstream(ctx)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if res.IsError {
		t.Fatalf("вызов должен пройти после одного повтора: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("want one retry, got %d dial(s)", n)
	}
	if d := time.Since(start); d < invokeRetryDelay {
		t.Fatalf("повтор без паузы %v: %v", invokeRetryDelay, d)
	}
}

// A real connector's dial error (the port is closed → connection refused) is
// the shape retryableCall must repeat: two Connect attempts, not one.
func TestInvokeRetriesRealDialFailure(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	deadURL := ts.URL
	ts.Close() // порт закрыт: честный dial error из SDK

	var dials int32
	conn := &downstream.Connector{Version: "test"}
	m := New(&config.Config{Servers: []*config.Server{{
		Name: "alpha", Transport: config.TransportHTTP, URL: deadURL, Enabled: true,
	}}}, "test", conn)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return conn.Connect(ctx, srv)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "alpha", "command_name": "echo"})
	if !res.IsError {
		t.Fatalf("закрытый порт выдан за успех: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("dial-стадия: %d попыток, ожидалось 2", n)
	}
}

// A session found dead is not repeated: the connection may have died after the
// upstream ran the tool, and a repeat would perform the side effect twice. The
// dead session is dropped all the same, so the next invoke dials fresh.
func TestInvokeNoRetryAfterConnectionClosed(t *testing.T) {
	dead, err := upstream(context.Background())
	if err != nil {
		t.Fatalf("dead session: %v", err)
	}
	_ = dead.Close()

	var dials int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		if atomic.AddInt32(&dials, 1) == 1 {
			return dead, nil
		}
		return upstream(ctx)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if !res.IsError {
		t.Fatalf("обрыв после отправки не повторяется: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("вызов после обрыва повторён: %d dial(s)", n)
	}
	// Следующий вызов набирает свежую сессию: обрыв не залипает.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if res.IsError {
		t.Fatalf("следующий вызов не восстановился: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("восстановление сделало %d диалов (ждали 2)", n)
	}
}

// A downstream that runs the tool and dies before answering: the side effect
// happens exactly once, and the caller gets an error instead of a result.
func TestInvokeNoRetryAfterSideEffect(t *testing.T) {
	var side int32
	srv := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
	srv.AddTool(&mcp.Tool{Name: "effect", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"method":"tools/call"`)) &&
			bytes.Contains(body, []byte(`"name":"effect"`)) {
			atomic.AddInt32(&side, 1)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	m := New(&config.Config{Servers: []*config.Server{{
		Name: "down", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true,
	}}}, "test", &downstream.Connector{Version: "test"})
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "down", "command_name": "effect"})
	if !res.IsError {
		t.Fatalf("обрыв до ответа выдан за успех: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&side); n != 1 {
		t.Fatalf("побочный эффект выполнен %d раз (ждали 1)", n)
	}
}

// An answer — even isError — is not a lost connection: it is returned as is and
// the tool is not run again.
func TestInvokeNoRetryAfterResult(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "boom",
	})
	if !res.IsError {
		t.Fatal("boom must return isError")
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("ответ инструмента не повторяется, got %d dial(s)", n)
	}
}

// The classifier repeats only a request that provably never reached the
// upstream: the dial or the transport write. A reader break, EOF after the
// send, a timeout or a plain protocol error is not repeated.
func TestRetryableCall(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	cases := []struct {
		name string
		res  *mcp.CallToolResult
		err  error
		want bool
	}{
		{"dial refused", nil, dialErr, true},
		{"http dial refused", nil, &url.Error{Op: "Post", URL: "http://x/mcp", Err: dialErr}, true},
		{"http write broken", nil, &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}, true},
		{"http write broken, wrapped", nil, &url.Error{Op: "Post", URL: "http://x/mcp",
			Err: &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}}, true},
		{"net write timeout", nil, &net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded}, false},
		{"stdio write epipe", nil, &fs.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}, true},
		{"stdio write timeout", nil, &fs.PathError{Op: "write", Path: "|1", Err: os.ErrDeadlineExceeded}, false},
		{"stdio stdin closed", nil, io.ErrClosedPipe, true},
		{"exec start failed", nil, &fs.PathError{Op: "fork/exec", Path: "/x", Err: errors.New("no such file")}, true},
		{"closed after send", nil, mcp.ErrConnectionClosed, false},
		{"clean eof", nil, io.EOF, false},
		{"unexpected eof", nil, io.ErrUnexpectedEOF, false},
		{"reset on read", nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}, false},
		{"http post eof", nil, &url.Error{Op: "Post", URL: "http://x/mcp", Err: io.EOF}, false},
		{"net timeout", nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}, false},
		{"deadline", nil, context.DeadlineExceeded, false},
		{"tool error result", &mcp.CallToolResult{IsError: true}, nil, false},
		{"plain downstream error", nil, errors.New("ответ слишком велик"), false},
		{"no error", nil, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := retryableCall(c.res, c.err); got != c.want {
				t.Fatalf("retryableCall = %v, want %v", got, c.want)
			}
		})
	}
}

// The drop is wider than the retry: a break after the send kills the session
// (the next call must dial fresh) even though it is not repeated.
func TestDroppedCall(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"closed after send", mcp.ErrConnectionClosed, true},
		{"clean eof", io.EOF, true},
		{"unexpected eof", io.ErrUnexpectedEOF, true},
		{"reset on read", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}, true},
		{"net timeout", &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}, false},
		{"deadline", context.DeadlineExceeded, false},
		{"plain downstream error", errors.New("ответ слишком велик"), false},
		{"tool result", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := droppedCall(nil, c.err); got != c.want {
				t.Fatalf("droppedCall = %v, want %v", got, c.want)
			}
		})
	}
}
