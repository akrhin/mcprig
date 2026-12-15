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

// capturingTransport exposes the underlying connection so a test can cut the
// wire mid-call without waiting for a graceful session close.
type capturingTransport struct {
	mcp.Transport
	conn *mcp.Connection
}

func (t capturingTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	if err == nil && t.conn != nil {
		*t.conn = c
	}
	return c, err
}

// A late failure of session A must not drop session B that a concurrent
// reconnect already installed: resetIf compares the session under c.mu.
func TestStaleSessionErrorDoesNotDropReconnectedSession(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var dials int32
	var firstConn mcp.Connection

	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		n := atomic.AddInt32(&dials, 1)
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "work", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if n == 1 {
					close(entered)
					<-release
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		tr := capturingTransport{Transport: ct}
		if n == 1 {
			tr.conn = &firstConn
		}
		return mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil).
			Connect(context.Background(), tr, nil)
	}

	cs := clientFor(t, m.Server())
	if res := call(t, cs, "list_commands", map[string]any{"servers": []string{"alpha"}}); res.IsError {
		t.Fatalf("list_commands: %s", resultText(t, res))
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := m.callTool(context.Background(), m.entries[0], &mcp.CallToolParams{Name: "work"})
		errCh <- err
	}()
	<-entered
	defer close(release)

	// Пока вызов на A висит, соседний путь уже сбросил A и поднял B.
	e := m.entries[0]
	e.conn.mu.Lock()
	sessA := e.conn.sess
	e.conn.mu.Unlock()
	m.dropSessionIf(e, sessA)
	sessB, err := e.conn.session(context.Background(), m.dialFor(e.server()), connectDeadline(e.server()))
	if err != nil {
		t.Fatalf("reconnect B: %v", err)
	}
	if res := call(t, cs, "list_commands", map[string]any{"servers": []string{"alpha"}}); res.IsError {
		t.Fatalf("list_commands через B: %s", resultText(t, res))
	}
	// Обрыв транспорта A после подмены c.sess на B: вызов на A получает
	// ErrConnectionClosed и пытается сбросить уже не свою сессию.
	_ = firstConn.Close()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("обрыв сессии A не вернул ошибку")
		}
		if !errors.Is(err, mcp.ErrConnectionClosed) && !droppedCall(nil, err) {
			t.Fatalf("ожидалась ошибка обрыва транспорта A, получено: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("вызов на оборванной сессии A завис")
	}

	e.conn.mu.Lock()
	got := e.conn.sess
	e.conn.mu.Unlock()
	if got != sessB {
		t.Fatalf("в conn не сессия B: got %p, want %p", got, sessB)
	}
	if e.cachedTools() == nil {
		t.Fatal("поздний сброс сессии A очистил кэш инструментов живой сессии B")
	}

	// Следующий вызов идёт по живой B, а не поднимает третью сессию.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "work",
	})
	if res.IsError {
		t.Fatalf("invoke через B: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("B заменена после поздней ошибки A: dials=%d, want 2", n)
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
