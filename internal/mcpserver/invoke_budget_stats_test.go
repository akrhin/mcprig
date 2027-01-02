package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// responseHold withholds a matching upstream reply until releaseNow or
// connection close. held closes when a reply is actually withheld, so a test
// can prove the client returned by its budget without ever seeing the reply.
type responseHold struct {
	releaseOnce sync.Once
	heldOnce    sync.Once
	release     chan struct{}
	held        chan struct{}
}

func newResponseHold() *responseHold {
	return &responseHold{release: make(chan struct{}), held: make(chan struct{})}
}

func (h *responseHold) releaseNow() { h.releaseOnce.Do(func() { close(h.release) }) }

// slowRPCTransport holds selected JSON-RPC responses on the client side. The
// request reaches the upstream immediately; only the reply is withheld, so a
// timeout observed on tools/call means the tool actually ran, while a held
// tools/list never lets toolForCall finish.
type slowRPCTransport struct {
	inner mcp.Transport
	hold  *responseHold
	slow  func(*jsonrpc.Request) bool
}

func (t *slowRPCTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := t.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &slowRPCConn{
		Connection: c,
		hold:       t.hold,
		slow:       t.slow,
		pending:    map[jsonrpc.ID]struct{}{},
		closed:     make(chan struct{}),
	}, nil
}

type slowRPCConn struct {
	mcp.Connection
	hold      *responseHold
	slow      func(*jsonrpc.Request) bool
	mu        sync.Mutex
	pending   map[jsonrpc.ID]struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func (c *slowRPCConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	if req, ok := msg.(*jsonrpc.Request); ok && req.IsCall() && c.slow != nil && c.slow(req) {
		c.mu.Lock()
		c.pending[req.ID] = struct{}{}
		c.mu.Unlock()
	}
	return c.Connection.Write(ctx, msg)
}

func (c *slowRPCConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	if err != nil {
		return nil, err
	}
	resp, ok := msg.(*jsonrpc.Response)
	if !ok {
		return msg, nil
	}
	c.mu.Lock()
	_, slow := c.pending[resp.ID]
	if slow {
		delete(c.pending, resp.ID)
	}
	c.mu.Unlock()
	if !slow {
		return msg, nil
	}
	if c.hold != nil {
		c.hold.heldOnce.Do(func() { close(c.hold.held) })
		select {
		case <-c.hold.release:
			return msg, nil
		case <-c.closed:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return msg, nil
}

func (c *slowRPCConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Connection.Close()
}

func slowMethod(method, toolName string) func(*jsonrpc.Request) bool {
	return func(req *jsonrpc.Request) bool {
		if req.Method != method {
			return false
		}
		if toolName == "" {
			return true
		}
		var p struct {
			Name string `json:"name"`
		}
		return json.Unmarshal(req.Params, &p) == nil && p.Name == toolName
	}
}

func slowConnect(s *mcp.Server, hold *responseHold, slow func(*jsonrpc.Request) bool) (*mcp.ClientSession, error) {
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	tr := &slowRPCTransport{inner: ct, hold: hold, slow: slow}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), tr, nil)
}

type budgetUpstream struct {
	calls atomic.Int32
}

func (u *budgetUpstream) dial(hold *responseHold) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "slow", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "echo",
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			u.calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow:echo"}}}, nil
		})
		return slowConnect(s, hold, slowMethod("tools/list", ""))
	}
}

func budgetManager(t *testing.T, u *budgetUpstream, hold *responseHold, requestTimeout int) *Manager {
	t.Helper()
	cfg := &config.Config{
		Servers:        []*config.Server{stdio("alpha")},
		RequestTimeout: requestTimeout,
	}
	m := New(cfg, "test", nil)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	m.dial = u.dial(hold)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// attachStats gives m a recorder with a raw history file and returns the
// directory to read it after closing the history.
func attachStats(t *testing.T, m *Manager) (string, *stats.History) {
	t.Helper()
	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	rec := stats.NewRecorder("test", 64)
	rec.SetHistory(hist)
	m.Stats = rec
	t.Cleanup(func() { _ = hist.Close() })
	return dir, hist
}

func closeHistory(t *testing.T, hist *stats.History) {
	t.Helper()
	if err := hist.Close(); err != nil {
		t.Fatalf("close history: %v", err)
	}
}

// nestedEchoSet builds a minimal mcprig-shaped set fixture: list_servers
// reports one child, describe_commands knows echo, and invoke_command counts
// calls without running anything.
func nestedEchoSet(onInvoke func()) *mcp.Server {
	return nestedSetFor("lemonade", onInvoke)
}

func nestedSetFor(child string, onInvoke func()) *mcp.Server {
	return nestedSetDelay(child, onInvoke, 0)
}

func nestedSetDelay(child string, onInvoke func(), describeDelay time.Duration) *mcp.Server {
	set := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	set.AddTool(&mcp.Tool{
		Name: "list_servers",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string"},
			"probe":  map[string]any{"type": "boolean"},
		}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: fmt.Sprintf(`{"servers":[{"name":%q,"enabled":true,"healthy":true,"state":"ready","type":"stdio"}]}`, child),
		}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		InputSchema: objectSchema(map[string]any{}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if onInvoke != nil {
			onInvoke()
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "describe_commands",
		InputSchema: objectSchema(map[string]any{}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if describeDelay > 0 {
			timer := time.NewTimer(describeDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"commands":[{"name":"echo","inputSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}}]}`}}}, nil
	})
	return set
}

// nestedSetPrepared is nestedSetDelay with a list_servers delay, so a test can
// spend most of the call budget before invokeNestedAt starts.
func nestedSetPrepared(child string, listDelay, describeDelay time.Duration) *mcp.Server {
	set := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	set.AddTool(&mcp.Tool{
		Name: "list_servers",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string"},
			"probe":  map[string]any{"type": "boolean"},
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if listDelay > 0 {
			timer := time.NewTimer(listDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: fmt.Sprintf(`{"servers":[{"name":%q,"enabled":true,"healthy":true,"state":"ready","type":"stdio"}]}`, child),
		}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		InputSchema: objectSchema(map[string]any{}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "describe_commands",
		InputSchema: objectSchema(map[string]any{}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if describeDelay > 0 {
			timer := time.NewTimer(describeDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"commands":[{"name":"echo","inputSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}}]}`}}}, nil
	})
	return set
}

// connectWithFault connects an in-memory client to s, letting fail short-circuit
// matching outgoing requests before they reach the upstream.
func connectWithFault(s *mcp.Server, fail func(string, any) (bool, error)) (*mcp.ClientSession, error) {
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	if fail != nil {
		c.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if hit, err := fail(method, req.GetParams()); hit {
					return nil, err
				}
				return next(ctx, method, req)
			}
		})
	}
	return c.Connect(context.Background(), ct, nil)
}

func faultDial(fail func(string, any) (bool, error)) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		return connectWithFault(s, fail)
	}
}

func dialNestedEcho(onInvoke func()) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return slowConnect(nestedEchoSet(onInvoke), nil, nil)
	}
}

func onMethod(method string, err error) func(string, any) (bool, error) {
	return func(m string, _ any) (bool, error) {
		return m == method, err
	}
}

// dialBlockingEcho returns an upstream whose echo handler signals started and
// blocks until its context is canceled or done is closed, so a started call
// never returns by itself.
func dialBlockingEcho(started chan struct{}, done <-chan struct{}) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "echo",
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				return nil, context.Canceled
			}
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}
}

func assertCleanLabel(t *testing.T, where, value string) {
	t.Helper()
	if len(value) > stats.MaxLabelBytes {
		t.Fatalf("%s %q length %d > MaxLabelBytes %d", where, value, len(value), stats.MaxLabelBytes)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("%s %q has control rune %q", where, value, r)
		}
	}
	if strings.ContainsAny(value, "\n\r\x00") {
		t.Fatalf("%s %q has raw control character", where, value)
	}
}

func assertRawLinesBounded(t *testing.T, dir string) []budgetRawLine {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
	if err != nil {
		t.Fatalf("glob raw: %v", err)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, raw := range strings.Split(string(data), "\n") {
			if len(raw) > 64<<10 {
				t.Fatalf("raw line in %s is %d bytes, want <= 64 KiB", name, len(raw))
			}
		}
	}
	return readBudgetRaw(t, dir)
}

// waitHeldCall runs invoke_command while the upstream reply is withheld. The
// The call must return while the reply is still held; a client that waits for
// the reply fails instead of hanging on release.
func waitHeldTool(t *testing.T, hold *responseHold, cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	type outcome struct {
		res  *mcp.CallToolResult
		err  error
		wall time.Duration
	}
	ch := make(chan outcome, 1)
	go func() {
		start := time.Now()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		ch <- outcome{res: res, err: err, wall: time.Since(start)}
	}()
	select {
	case <-hold.held:
	case out := <-ch:
		t.Fatalf("%s returned before the slow reply was withheld: res=%+v err=%v", name, out.res, out.err)
	case <-time.After(15 * time.Second):
		hold.releaseNow()
		t.Fatal("the slow reply was never reached")
	}
	select {
	case out := <-ch:
		if out.err != nil {
			t.Fatalf("%s: %v", name, out.err)
		}
		return out.res, out.wall
	case <-time.After(15 * time.Second):
		hold.releaseNow()
		t.Fatalf("%s waited while the slow reply was withheld: budget not enforced", name)
		return nil, 0
	}
}

func waitHeldCall(t *testing.T, hold *responseHold, cs *mcp.ClientSession, args map[string]any) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	return waitHeldTool(t, hold, cs, "invoke_command", args)
}

// budgetManagerFor is budgetManager for an arbitrary upstream server name.
func budgetManagerFor(t *testing.T, name string, u *budgetUpstream, hold *responseHold, requestTimeout int) *Manager {
	t.Helper()
	cfg := &config.Config{
		Servers:        []*config.Server{stdio(name)},
		RequestTimeout: requestTimeout,
	}
	m := New(cfg, "test", nil)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	m.dial = u.dial(hold)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

type budgetRawLine struct {
	Time   time.Time `json:"time"`
	Client string    `json:"client"`
	Server string    `json:"server"`
	Tool   string    `json:"tool"`
	MS     int64     `json:"ms"`
	Failed bool      `json:"failed"`
	Err    string    `json:"err,omitempty"`
}

func readBudgetRaw(t *testing.T, dir string) []budgetRawLine {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
	if err != nil {
		t.Fatalf("glob raw: %v", err)
	}
	var lines []budgetRawLine
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, raw := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			var line budgetRawLine
			if err := json.Unmarshal([]byte(raw), &line); err != nil {
				t.Fatalf("parse raw line %q: %v", raw, err)
			}
			lines = append(lines, line)
		}
	}
	return lines
}

func readAllRawBytes(t *testing.T, dir string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
	if err != nil {
		t.Fatalf("glob raw: %v", err)
	}
	var b strings.Builder
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		b.Write(data)
	}
	return b.String()
}

func TestInvokeCommandTimeoutBoundsCatalogRead(t *testing.T) {
	const budgetMs = 1500
	for _, env := range []bool{false, true} {
		t.Run(fmt.Sprintf("requestTimeout/envelope=%v", env), func(t *testing.T) {
			hold := newResponseHold()
			defer hold.releaseNow()
			u := &budgetUpstream{}
			m := budgetManager(t, u, hold, budgetMs)
			cs := clientFor(t, m.Server())
			args := map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{"text": "hi"},
			}
			if env {
				args["envelope"] = true
			}
			res, wall := waitHeldCall(t, hold, cs, args)
			if wall >= 4*time.Second {
				t.Fatalf("client waited %s, budget %dms did not bound catalog read", wall, budgetMs)
			}
			if !res.IsError {
				t.Fatalf("want IsError on budget timeout, got %+v", res)
			}
			text := resultText(t, res)
			if env {
				var out struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(text), &out); err != nil {
					t.Fatalf("envelope JSON %q: %v", text, err)
				}
				if out.OK || !strings.Contains(out.Error, "таймаут") || !strings.Contains(out.Error, fmt.Sprint(budgetMs)) {
					t.Fatalf("envelope timeout text = %+v, want ok:false and budget in error", out)
				}
			} else if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budgetMs)) {
				t.Fatalf("timeout text %q must name the budget %d", text, budgetMs)
			}
			if got := u.calls.Load(); got != 0 {
				t.Fatalf("upstream tools/call ran %d times before catalog timeout", got)
			}
		})
	}

	t.Run("explicit timeoutMs", func(t *testing.T) {
		const explicit = 1500
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManager(t, u, hold, 0)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
			"timeoutMs":    explicit,
		})
		if wall >= 4500*time.Millisecond {
			t.Fatalf("client waited %s, explicit timeoutMs %d did not bound catalog read", wall, explicit)
		}
		if !res.IsError {
			t.Fatalf("want IsError on explicit budget timeout, got %+v", res)
		}
		if text := resultText(t, res); !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(explicit)) {
			t.Fatalf("timeout text %q must name the limit %d", text, explicit)
		}
		if got := u.calls.Load(); got != 0 {
			t.Fatalf("upstream tools/call ran %d times before catalog timeout", got)
		}
	})

	t.Run("nested describe_commands", func(t *testing.T) {
		const nestedBudgetMs = 3000
		hold := newResponseHold()
		defer hold.releaseNow()
		var childCalls atomic.Int32
		set := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
		set.AddTool(&mcp.Tool{
			Name: "list_servers",
			InputSchema: objectSchema(map[string]any{
				"server": map[string]any{"type": "string"},
				"probe":  map[string]any{"type": "boolean"},
			}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
				Text: `{"servers":[{"name":"lemonade","enabled":true,"healthy":true,"state":"ready","type":"stdio"}]}`,
			}}}, nil
		})
		set.AddTool(&mcp.Tool{
			Name:        "invoke_command",
			InputSchema: objectSchema(map[string]any{}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			childCalls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
		set.AddTool(&mcp.Tool{
			Name:        "describe_commands",
			InputSchema: objectSchema(map[string]any{}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"commands":[]}`}}}, nil
		})

		cfg := &config.Config{
			Servers:        []*config.Server{stdio("infra")},
			RequestTimeout: nestedBudgetMs,
		}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		histDir, hist := attachStats(t, m)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return slowConnect(set, hold, slowMethod("tools/call", "describe_commands"))
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "infra/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if wall >= 6*time.Second {
			t.Fatalf("nested call waited %s, budget %dms did not bound describe_commands", wall, nestedBudgetMs)
		}
		if !res.IsError {
			t.Fatalf("want IsError on nested describe timeout, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(nestedBudgetMs)) || !strings.Contains(text, "infra/lemonade/echo") {
			t.Fatalf("nested timeout text %q must name budget and full path", text)
		}
		if got := childCalls.Load(); got != 0 {
			t.Fatalf("nested invoke_command ran %d times before describe timeout", got)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("want 1 refusal record for nested timeout, got %d: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "infra/lemonade" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("nested timeout record = %+v, want failed full-path timeout prefix", got)
		}
		if got.Millis < 100 || got.Millis < wall.Milliseconds()/2 {
			t.Fatalf("nested timeout millis=%d, wall=%dms: record must count the whole wait", got.Millis, wall.Milliseconds())
		}
		closeHistory(t, hist)
		lines := readBudgetRaw(t, histDir)
		if len(lines) != 1 {
			t.Fatalf("want 1 raw line for nested timeout, got %d: %+v", len(lines), lines)
		}
		if !lines[0].Failed || lines[0].Server != "infra/lemonade" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("nested raw line = %+v, want timeout prefix and full path", lines[0])
		}
		if lines[0].MS < 100 || lines[0].MS < wall.Milliseconds()/2 {
			t.Fatalf("nested raw ms=%d, wall=%dms: must count the whole wait", lines[0].MS, wall.Milliseconds())
		}
	})

	t.Run("nested explicit timeoutMs beats requestTimeout", func(t *testing.T) {
		const requestTimeout = 8000
		const explicit = 2500
		hold := newResponseHold()
		defer hold.releaseNow()
		var childCalls atomic.Int32
		set := nestedEchoSet(func() { childCalls.Add(1) })
		cfg := &config.Config{
			Servers:        []*config.Server{stdio("infra")},
			RequestTimeout: requestTimeout,
		}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.Stats = stats.NewRecorder("test", 8)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return slowConnect(set, hold, slowMethod("tools/call", "describe_commands"))
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "infra/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"timeoutMs":    explicit,
		})
		if wall < 500*time.Millisecond || wall >= 5*time.Second {
			t.Fatalf("nested explicit timeout wall=%s, want [500ms, 5s) (requestTimeout=%d, explicit=%d)", wall, requestTimeout, explicit)
		}
		if !res.IsError {
			t.Fatalf("want IsError on nested explicit timeout, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(explicit)) || !strings.Contains(text, "infra/lemonade/echo") {
			t.Fatalf("nested explicit timeout text %q must name budget %d and full path", text, explicit)
		}
		if got := childCalls.Load(); got != 0 {
			t.Fatalf("nested invoke_command ran %d times before describe timeout", got)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("want 1 refusal record, got %d: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "infra/lemonade" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("nested explicit timeout record = %+v, want failed full-path timeout prefix", got)
		}
		if got.Millis < 500 || got.Millis < wall.Milliseconds()/2 {
			t.Fatalf("nested explicit timeout millis=%d, wall=%dms", got.Millis, wall.Milliseconds())
		}
	})

	t.Run("nested timeout counts preparation wall", func(t *testing.T) {
		const budgetMs = 3600
		const prep = 2400 * time.Millisecond
		set := nestedSetPrepared("lemonade", prep, 4*time.Second)
		cfg := &config.Config{
			Servers:        []*config.Server{stdio("infra")},
			RequestTimeout: budgetMs,
		}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		histDir, hist := attachStats(t, m)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return slowConnect(set, newResponseHold(), func(*jsonrpc.Request) bool { return false })
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "infra/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		wall := time.Since(start)
		if wall < prep || wall >= 6*time.Second {
			t.Fatalf("nested preparation timeout wall=%s, want [%s, 6s)", wall, prep)
		}
		if res == nil || !res.IsError {
			t.Fatalf("want IsError on nested preparation timeout, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budgetMs)) {
			t.Fatalf("nested preparation timeout text %q must name budget %d", text, budgetMs)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("want 1 refusal record, got %d: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "infra/lemonade" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("nested preparation timeout record = %+v, want failed full-path timeout prefix", got)
		}
		if got.Millis < 500 || got.Millis < wall.Milliseconds()/2 {
			t.Fatalf("nested preparation timeout millis=%d, wall=%dms: record must count preparation and wait", got.Millis, wall.Milliseconds())
		}
		closeHistory(t, hist)
		lines := readBudgetRaw(t, histDir)
		if len(lines) != 1 {
			t.Fatalf("want 1 raw line, got %d: %+v", len(lines), lines)
		}
		if !lines[0].Failed || lines[0].Server != "infra/lemonade" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("raw line = %+v, want failed full-path timeout prefix", lines[0])
		}
		if lines[0].MS < 500 || lines[0].MS < wall.Milliseconds()/2 {
			t.Fatalf("raw ms=%d, wall=%dms: must count preparation and wait", lines[0].MS, wall.Milliseconds())
		}
	})

	t.Run("raw ms reflects preparation wall", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManager(t, u, hold, budgetMs)
		histDir := t.TempDir()
		hist, err := stats.OpenHistory(histDir, nil)
		if err != nil {
			t.Fatalf("open history: %v", err)
		}
		defer hist.Close()
		rec := stats.NewRecorder("test", 8)
		rec.SetHistory(hist)
		m.Stats = rec
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
		})
		if !res.IsError {
			t.Fatalf("want IsError on budget timeout, got %+v", res)
		}
		if err := hist.Close(); err != nil {
			t.Fatalf("close history: %v", err)
		}
		lines := readBudgetRaw(t, histDir)
		if len(lines) != 1 {
			t.Fatalf("want 1 raw line, got %d: %+v", len(lines), lines)
		}
		line := lines[0]
		if !line.Failed || line.Server != "alpha" || line.Tool != "echo" {
			t.Fatalf("raw line = %+v, want failed alpha/echo", line)
		}
		if !strings.HasPrefix(line.Err, "timeout: ") || !strings.Contains(line.Err, "таймаут") {
			t.Fatalf("raw err %q, want timeout prefix and timeout message", line.Err)
		}
		if line.MS < 100 || line.MS < wall.Milliseconds()/2 {
			t.Fatalf("raw ms=%d, wall=%dms: preparation timeout must count the whole wait", line.MS, wall.Milliseconds())
		}
	})
}

type refusalUpstream struct {
	secret string
	calls  sync.Map // tool name -> *atomic.Int32
}

func (u *refusalUpstream) count(name string) *atomic.Int32 {
	v, _ := u.calls.LoadOrStore(name, &atomic.Int32{})
	return v.(*atomic.Int32)
}

func (u *refusalUpstream) dial(version string) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "echo",
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			u.count("echo").Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo:" + string(req.Params.Arguments)}}}, nil
		})
		s.AddTool(&mcp.Tool{
			Name:        "need",
			InputSchema: objectSchema(map[string]any{"name": map[string]any{"type": "string"}}, "name"),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			u.count("need").Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "need:ok"}}}, nil
		})
		s.AddTool(&mcp.Tool{
			Name:        "danger",
			InputSchema: objectSchema(map[string]any{}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			u.count("danger").Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "danger:ran"}}}, nil
		})
		secretTool := "tool-" + u.secret
		s.AddTool(&mcp.Tool{
			Name:        secretTool,
			Description: version,
			InputSchema: objectSchema(map[string]any{}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			u.count(secretTool).Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "secret:" + version}}}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}
}

// A tools/list delay happens during preparation: the envelope attributes it to
// prepare_ms, not upstream_ms, while the tool call itself stays upstream.
func TestInvokeCommandStageAttributionToolsListDelay(t *testing.T) {
	hold := newResponseHold()
	defer hold.releaseNow()
	u := &budgetUpstream{}
	m := budgetManager(t, u, hold, 0)
	cs := clientFor(t, m.Server())
	go func() {
		select {
		case <-hold.held:
			time.Sleep(80 * time.Millisecond)
			hold.releaseNow()
		case <-time.After(2 * time.Second):
			hold.releaseNow()
		}
	}()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "hi"}, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(resultText(t, res)), &env); err != nil {
		t.Fatalf("envelope JSON: %v", err)
	}
	if env["ok"] != true {
		t.Fatalf("envelope ok=%v: %#v", env["ok"], env)
	}
	ms, prep, up := asInt(t, env["ms"]), asInt(t, env["prepare_ms"]), asInt(t, env["upstream_ms"])
	if prep < 60 {
		t.Fatalf("tools/list delay not in prepare_ms: prep=%d ms=%d up=%d", prep, ms, up)
	}
	if up >= prep {
		t.Fatalf("tools/list delay leaked into upstream_ms: prep=%d up=%d", prep, up)
	}
	if ms < prep+up {
		t.Fatalf("ms=%d < prepare_ms+upstream_ms=%d", ms, prep+up)
	}
	if got := u.calls.Load(); got != 1 {
		t.Fatalf("upstream calls=%d, want 1", got)
	}
}

func TestLocalRefusalsRecordedInRawOnce(t *testing.T) {
	secret := "q7-" + "v3k9" + "m2p4"
	secretTool := "tool-" + secret
	lock := filepath.Join(t.TempDir(), "tools.lock.json")

	// First manager approves the first descriptor version in the lock; the
	// second sees a changed descriptor and must refuse it.
	first := &refusalUpstream{secret: secret}
	alpha1 := stdio("alpha")
	alpha1.Env = map[string]string{"API_TOKEN": secret}
	m1 := New(&config.Config{Servers: []*config.Server{alpha1}}, "test", nil)
	m1.LockPath = lock
	m1.dial = first.dial("v1")
	t.Cleanup(func() { _ = m1.Close() })
	cs1 := clientFor(t, m1.Server())
	if res := call(t, cs1, "list_commands", map[string]any{"server": "alpha"}); res.IsError {
		t.Fatalf("first catalog: %s", resultText(t, res))
	}

	second := &refusalUpstream{secret: secret}
	alpha2 := stdio("alpha")
	alpha2.Env = map[string]string{"API_TOKEN": secret}
	cfg := &config.Config{
		Servers: []*config.Server{alpha2},
		Permissions: &config.Permissions{Rules: []config.Rule{{
			Pattern: "danger",
			Action:  config.PermissionDeny,
			Message: "dangerous tool",
		}}},
	}
	m := New(cfg, "test", nil)
	m.LockPath = lock
	m.dial = second.dial("v2")
	histDir := t.TempDir()
	hist, err := stats.OpenHistory(histDir, nil)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 64)
	rec.SetHistory(hist)
	m.Stats = rec
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	type wantRecord struct {
		failed   bool
		server   string
		tool     string
		prefix   string
		contains string
	}
	var rawWants []wantRecord
	for _, env := range []bool{false, true} {
		mode := fmt.Sprintf("envelope=%v", env)
		t.Run(mode, func(t *testing.T) {
			var wants []wantRecord
			baseline := len(m.Stats.Snapshot().Tail)
			checkLatest := func(t *testing.T, res *mcp.CallToolResult, want wantRecord) {
				t.Helper()
				wants = append(wants, want)
				rawWants = append(rawWants, want)
				snap := m.Stats.Snapshot()
				if len(snap.Tail) != baseline+len(wants) {
					t.Fatalf("after call %d: tail len %d, want %d (duplicate or missing record)", len(wants), len(snap.Tail), baseline+len(wants))
				}
				got := snap.Tail[0]
				if got.Failed != want.failed || got.Server != want.server || got.Tool != want.tool {
					t.Fatalf("record = %+v, want failed=%v %s/%s", got, want.failed, want.server, want.tool)
				}
				if want.prefix != "" && !strings.HasPrefix(got.Message, want.prefix) {
					t.Fatalf("message %q, want prefix %q", got.Message, want.prefix)
				}
				if want.contains != "" && !strings.Contains(got.Message, want.contains) {
					t.Fatalf("message %q, want substring %q", got.Message, want.contains)
				}
				_ = res
			}
			envelope := map[string]any{}
			if env {
				envelope["envelope"] = true
			}
			withMode := func(args map[string]any) map[string]any {
				for k, v := range envelope {
					args[k] = v
				}
				return args
			}

			// (a) strict_args: extra top-level key.
			res := call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{"text": "hi"},
				"bogus":        1,
			}))
			if !res.IsError {
				t.Fatalf("strict_args: want IsError")
			}
			checkLatest(t, res, wantRecord{failed: true, server: "mcprig", tool: "invoke_command", prefix: "strict_args: "})

			// (b1) preflight: wrong type string <- number.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{"text": 42},
			}))
			if !res.IsError {
				t.Fatalf("preflight type: want IsError")
			}
			checkLatest(t, res, wantRecord{failed: true, server: "alpha", tool: "echo", prefix: "preflight: "})

			// (b2) preflight: missing required parameter.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "need",
				"parameters":   map[string]any{},
			}))
			if !res.IsError {
				t.Fatalf("preflight required: want IsError")
			}
			checkLatest(t, res, wantRecord{failed: true, server: "alpha", tool: "need", prefix: "preflight: "})

			// (в) quarantine: descriptor changed, secret in the tool name.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": secretTool,
				"parameters":   map[string]any{},
			}))
			if !res.IsError {
				t.Fatalf("quarantine: want IsError")
			}
			if got := res.Meta["lazyMcpPolicy"]; got != "quarantine" {
				t.Fatalf("quarantine meta = %v, want lazyMcpPolicy=quarantine", res.Meta)
			}
			checkLatest(t, res, wantRecord{failed: true, server: "alpha", tool: "tool-***", prefix: "quarantine: ", contains: "***"})
			if env {
				var out struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil || out.OK || !strings.Contains(out.Error, "***") {
					t.Fatalf("quarantine envelope = %q (%v), want masked error", resultText(t, res), err)
				}
			} else if text := resultText(t, res); strings.Contains(text, secret) || !strings.Contains(text, "***") {
				t.Fatalf("quarantine text %q must be masked", text)
			}

			// (г) unknown_tool with a cached catalog.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "no-such-tool",
				"parameters":   map[string]any{},
			}))
			if !res.IsError {
				t.Fatalf("unknown_tool: want IsError")
			}
			checkLatest(t, res, wantRecord{failed: true, server: "alpha", tool: "no-such-tool", prefix: "unknown_tool: "})
			if env {
				var out struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil || out.OK || !strings.Contains(out.Error, "неизвестный инструмент") {
					t.Fatalf("unknown_tool envelope = %q (%v)", resultText(t, res), err)
				}
			}

			// (д) policy deny: response shape unchanged.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "danger",
				"parameters":   map[string]any{},
			}))
			if !res.IsError {
				t.Fatalf("policy_denied: want IsError")
			}
			if got := res.Meta["lazyMcpPolicy"]; got != "blocked" {
				t.Fatalf("policy meta = %v, want lazyMcpPolicy=blocked", res.Meta)
			}
			const blockedText = "🚫 Blocked by mcprig policy: dangerous tool"
			if env {
				var out struct {
					OK    bool   `json:"ok"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil || out.OK || !strings.Contains(out.Error, blockedText) {
					t.Fatalf("blocked envelope = %q (%v), want ok:false and original content text", resultText(t, res), err)
				}
			} else if text := resultText(t, res); text != blockedText {
				t.Fatalf("blocked content changed: %q", text)
			}
			checkLatest(t, res, wantRecord{failed: true, server: "alpha", tool: "danger", prefix: "policy_denied: "})

			// Success is recorded exactly once, with Failed=false.
			res = call(t, cs, "invoke_command", withMode(map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{"text": "ok"},
			}))
			if res.IsError {
				t.Fatalf("echo success: %s", resultText(t, res))
			}
			if env {
				var out struct {
					OK bool `json:"ok"`
				}
				if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil || !out.OK {
					t.Fatalf("echo envelope = %q (%v), want ok:true", resultText(t, res), err)
				}
			}
			checkLatest(t, res, wantRecord{failed: false, server: "alpha", tool: "echo"})
		})
	}

	if err := hist.Close(); err != nil {
		t.Fatalf("close history: %v", err)
	}
	lines := readBudgetRaw(t, histDir)
	if len(lines) != len(rawWants) {
		t.Fatalf("raw lines = %d, want %d", len(lines), len(rawWants))
	}
	for i, line := range lines {
		w := rawWants[i]
		if line.Failed != w.failed || line.Server != w.server || line.Tool != w.tool {
			t.Fatalf("raw[%d] = %+v, want failed=%v %s/%s", i, line, w.failed, w.server, w.tool)
		}
		if w.prefix != "" && !strings.HasPrefix(line.Err, w.prefix) {
			t.Fatalf("raw[%d] err %q, want prefix %q", i, line.Err, w.prefix)
		}
	}
	rawAll := readAllRawBytes(t, histDir)
	if strings.Contains(rawAll, secret) {
		t.Fatalf("raw history leaks the secret: %s", rawAll)
	}
	if !strings.Contains(rawAll, "***") {
		t.Fatalf("raw history must contain masked secret placeholder")
	}
	if got := second.count("danger").Load(); got != 0 {
		t.Fatalf("denied tool reached upstream %d times", got)
	}

	// ServiceCall context suppresses recording from the helper and handler.
	before := m.Stats.Snapshot()
	ctxService := stats.WithServiceCall(context.Background())
	m.recordLocalRefusal(ctxService, "test-client/test", "mcprig", "invoke_command", time.Now(), "strict_args", errors.New("direct"))
	if res, err := m.invokeCommand(ctxService, toolReq("invoke_command", `{"server":"alpha","command_name":"no-such-tool","parameters":{}}`)); err != nil || !res.IsError {
		t.Fatalf("direct invokeCommand under ServiceCall = %+v, %v", res, err)
	}
	after := m.Stats.Snapshot()
	if len(after.Tail) != len(before.Tail) || len(after.Counters) != len(before.Counters) {
		t.Fatalf("ServiceCall must not record refusals: before %d/%d, after %d/%d", len(before.Tail), len(before.Counters), len(after.Tail), len(after.Counters))
	}
}

func TestLocalRefusalUnknownToolCountersBounded(t *testing.T) {
	t.Run("fifty long names via invokeCommand", func(t *testing.T) {
		u := &budgetUpstream{}
		m := budgetManager(t, u, nil, 0)
		m.Stats = stats.NewRecorder("test", 64)
		e := m.find("alpha")
		if e == nil {
			t.Fatal("alpha server missing")
		}
		if tool, err := m.toolForCall(context.Background(), e, e.server(), "echo"); err != nil || tool == nil {
			t.Fatalf("warm catalog: tool=%v err=%v", tool, err)
		}
		for i := 0; i < 50; i++ {
			name := fmt.Sprintf("no-such-tool-%02d-", i) + strings.Repeat("x", 80)
			res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", fmt.Sprintf(`{"server":"alpha","command_name":%q,"parameters":{}}`, name)))
			if err != nil {
				t.Fatalf("invokeCommand %d: %v", i, err)
			}
			if !res.IsError {
				t.Fatalf("invokeCommand %d: want IsError", i)
			}
		}
		snap := m.Stats.Snapshot()
		if len(snap.Counters) != 50 {
			t.Fatalf("distinct counters = %d, want 50 (one per truncated refusal tool)", len(snap.Counters))
		}
		var calls, failures int64
		for _, c := range snap.Counters {
			calls += c.Calls
			failures += c.Failures
			if c.Server != "alpha" || len(c.Tool) > stats.MaxLabelBytes {
				t.Fatalf("counter %+v, want server alpha with tool label <= %d bytes", c, stats.MaxLabelBytes)
			}
		}
		if calls != 50 || failures != 50 {
			t.Fatalf("counted refusal calls/failures = %d/%d, want 50/50", calls, failures)
		}
	})

	t.Run("helpers stop at MaxCounters with OtherLabel", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.Stats = stats.NewRecorder("test", 0)
		t.Cleanup(func() { _ = m.Close() })
		for i := 0; i < stats.MaxCounters+50; i++ {
			m.recordLocalRefusal(context.Background(), "label", "alpha", fmt.Sprintf("unknown-%05d", i), time.Now(), "unknown_tool", errors.New("no such tool"))
		}
		snap := m.Stats.Snapshot()
		if len(snap.Counters) != stats.MaxCounters {
			t.Fatalf("counters = %d, want exactly MaxCounters %d", len(snap.Counters), stats.MaxCounters)
		}
		var total int64
		var otherCalls, otherFailures int64
		for _, c := range snap.Counters {
			total += c.Calls
			if c.Client == stats.OtherLabel && c.Server == stats.OtherLabel && c.Tool == stats.OtherLabel {
				otherCalls = c.Calls
				otherFailures = c.Failures
			}
		}
		const overflow = 50
		if total != int64(stats.MaxCounters+overflow) {
			t.Fatalf("total counted calls = %d, want %d", total, stats.MaxCounters+overflow)
		}
		if otherCalls != overflow+1 || otherFailures != overflow+1 {
			t.Fatalf("overflow counter calls/failures = %d/%d, want %d/%d", otherCalls, otherFailures, overflow+1, overflow+1)
		}
	})
}

func TestInvokeManyLocalRefusalsRecordedOnce(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	histDir := t.TempDir()
	hist, err := stats.OpenHistory(histDir, nil)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 64)
	rec.SetHistory(hist)
	m.Stats = rec
	cs := clientFor(t, m.Server())

	type wantRecord struct {
		failed bool
		server string
		tool   string
		prefix string
	}
	var wants []wantRecord
	checkLatest := func(t *testing.T, want wantRecord) {
		t.Helper()
		wants = append(wants, want)
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != len(wants) {
			t.Fatalf("after call %d: tail len %d, want %d", len(wants), len(snap.Tail), len(wants))
		}
		got := snap.Tail[0]
		if got.Failed != want.failed || got.Server != want.server || got.Tool != want.tool {
			t.Fatalf("record = %+v, want failed=%v %s/%s", got, want.failed, want.server, want.tool)
		}
		if want.prefix != "" && !strings.HasPrefix(got.Message, want.prefix) {
			t.Fatalf("message %q, want prefix %q", got.Message, want.prefix)
		}
	}

	// Batch-level strict_args: extra top-level key.
	res := call(t, cs, "invoke_many", map[string]any{
		"calls": []any{echoCall("a", "hi", 0)},
		"bogus": 1,
	})
	if !res.IsError {
		t.Fatalf("batch strict_args: want IsError")
	}
	checkLatest(t, wantRecord{failed: true, server: "mcprig", tool: "invoke_many", prefix: "strict_args: "})

	// Batch-level invalid_args: more than maxFanOut calls.
	tooMany := make([]any, 0, maxFanOut+1)
	for i := 0; i < maxFanOut+1; i++ {
		tooMany = append(tooMany, echoCall("a", "hi", 0))
	}
	res = call(t, cs, "invoke_many", map[string]any{"calls": tooMany})
	if !res.IsError {
		t.Fatalf("batch >maxFanOut: want IsError")
	}
	checkLatest(t, wantRecord{failed: true, server: "mcprig", tool: "invoke_many", prefix: "invalid_args: "})

	// Element-level preflight: wrong type for echo.text (also warms catalog).
	res = call(t, cs, "invoke_many", map[string]any{
		"calls": []any{
			map[string]any{
				"server":       "a",
				"command_name": "echo",
				"parameters":   map[string]any{"text": 123},
			},
		},
	})
	if !res.IsError {
		t.Fatalf("element preflight: want IsError")
	}
	checkLatest(t, wantRecord{failed: true, server: "a", tool: "echo", prefix: "preflight: "})

	// Element-level unknown tool with cached catalog.
	res = call(t, cs, "invoke_many", map[string]any{
		"calls": []any{
			map[string]any{
				"server":       "a",
				"command_name": "no-such-tool",
				"parameters":   map[string]any{},
			},
		},
	})
	if !res.IsError {
		t.Fatalf("element unknown_tool: want IsError")
	}
	checkLatest(t, wantRecord{failed: true, server: "a", tool: "no-such-tool", prefix: "unknown_tool: "})

	// Successful element recorded once by callWithRetry, not duplicated.
	res = call(t, cs, "invoke_many", map[string]any{
		"calls": []any{echoCall("a", "ok", 0)},
	})
	if res.IsError {
		t.Fatalf("element success: %s", resultText(t, res))
	}
	checkLatest(t, wantRecord{failed: false, server: "a", tool: "echo"})

	if err := hist.Close(); err != nil {
		t.Fatalf("close history: %v", err)
	}
	lines := readBudgetRaw(t, histDir)
	if len(lines) != len(wants) {
		t.Fatalf("raw lines = %d, want %d: %+v", len(lines), len(wants), lines)
	}
	for i, line := range lines {
		w := wants[i]
		if line.Failed != w.failed || line.Server != w.server || line.Tool != w.tool {
			t.Fatalf("raw[%d] = %+v, want failed=%v %s/%s", i, line, w.failed, w.server, w.tool)
		}
		if w.prefix != "" && !strings.HasPrefix(line.Err, w.prefix) {
			t.Fatalf("raw[%d] err %q, want prefix %q", i, line.Err, w.prefix)
		}
	}
}

func TestRefusalLabelsBoundedAndScrubbed(t *testing.T) {
	t.Run("long server with controls stays clean in tail counters and raw", func(t *testing.T) {
		u := &budgetUpstream{}
		m := budgetManager(t, u, nil, 0)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		longSrv := strings.Repeat("a", 100<<10) + "\n\r\x00tail"
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       longSrv,
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if !res.IsError {
			t.Fatalf("long server: want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "слишком длинный") || strings.Contains(text, strings.Repeat("a", 300)) {
			t.Fatalf("long server refusal text must be short and explanatory: %q", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("want 1 refusal record, got %d: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "invalid_args: ") {
			t.Fatalf("long server record = %+v, want mcprig/invoke_command invalid_args", got)
		}
		assertCleanLabel(t, "tail server", got.Server)
		assertCleanLabel(t, "tail tool", got.Tool)

		// Direct refusal with a long controlling server and a controlled
		// normal-length server exercises the guard and CleanLabel themselves.
		m.recordLocalRefusal(context.Background(), "label", longSrv, "echo", time.Now(), "invalid_args", errors.New("x"))
		m.recordLocalRefusal(context.Background(), "label\r\n", "bad\r\n\x00srv", "echo\x00\r\n", time.Now(), "unknown_server", errors.New("y"))
		snap = m.Stats.Snapshot()
		if len(snap.Tail) != 3 {
			t.Fatalf("want 3 tail records, got %d: %+v", len(snap.Tail), snap.Tail)
		}
		if got := snap.Tail[1]; got.Server != "<слишком длинный>" {
			t.Fatalf("long direct server = %q, want placeholder", got.Server)
		}
		got = snap.Tail[0]
		if got.Server != "badsrv" || got.Tool != "echo" || got.Client != "label" {
			t.Fatalf("sanitized record = %+v, want badsrv/echo/label", got)
		}
		if len(snap.Counters) != 3 {
			t.Fatalf("counters = %d, want 3", len(snap.Counters))
		}
		var calls int64
		for _, c := range snap.Counters {
			calls += c.Calls
			assertCleanLabel(t, "counter server", c.Server)
			assertCleanLabel(t, "counter tool", c.Tool)
		}
		if calls != 3 {
			t.Fatalf("counter calls = %d, want 3", calls)
		}

		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 3 {
			t.Fatalf("raw lines = %d, want 3: %+v", len(lines), lines)
		}
		if lines[0].Server != "mcprig" || lines[0].Tool != "invoke_command" {
			t.Fatalf("raw[0] = %+v, want mcprig/invoke_command", lines[0])
		}
		if lines[1].Server != "<слишком длинный>" {
			t.Fatalf("raw[1] server = %q, want placeholder", lines[1].Server)
		}
		if lines[2].Server != "badsrv" || lines[2].Tool != "echo" || lines[2].Client != "label" {
			t.Fatalf("raw[2] = %+v, want badsrv/echo/label", lines[2])
		}
		for i, line := range lines {
			assertCleanLabel(t, fmt.Sprintf("raw[%d] server", i), line.Server)
			assertCleanLabel(t, fmt.Sprintf("raw[%d] tool", i), line.Tool)
			assertCleanLabel(t, fmt.Sprintf("raw[%d] client", i), line.Client)
		}
		tail, counters, err := stats.TailFromDir(dir, 10)
		if err != nil {
			t.Fatalf("TailFromDir: %v", err)
		}
		if len(tail) != 3 || len(counters) != 3 {
			t.Fatalf("TailFromDir = %d tail / %d counters, want 3/3", len(tail), len(counters))
		}
		for _, c := range tail {
			assertCleanLabel(t, "tail from dir server", c.Server)
			assertCleanLabel(t, "tail from dir tool", c.Tool)
		}
	})

	t.Run("2MiB server and command_name through client", func(t *testing.T) {
		u := &budgetUpstream{}
		m := budgetManager(t, u, nil, 0)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())

		hugeServer := strings.Repeat("a", 2<<20)
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       hugeServer,
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("2MiB server refusal took %s, want < 4s", wall)
		}
		if !res.IsError {
			t.Fatalf("2MiB server: want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "слишком длинный") || strings.Contains(text, strings.Repeat("a", 300)) {
			t.Fatalf("2MiB server text must be short and explanatory, len=%d", len(text))
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("after 2MiB server: tail = %d, want 1", len(snap.Tail))
		}
		if got := snap.Tail[0]; got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "invalid_args: ") {
			t.Fatalf("2MiB server record = %+v", got)
		}

		hugeCommand := strings.Repeat("b", 2<<20)
		start = time.Now()
		res = call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "alpha",
					"command_name": hugeCommand,
					"parameters":   map[string]any{},
				},
				map[string]any{
					"server":       "alpha",
					"command_name": "echo",
					"parameters":   map[string]any{"text": "ok"},
				},
			},
		})
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Errorf("invoke_many huge command_name took %s, want < 4s", wall)
		}
		if res.IsError {
			t.Errorf("invoke_many with one good element must not be IsError: %s", resultText(t, res))
		}
		var ans []manyAnswer
		if err := json.Unmarshal([]byte(resultText(t, res)), &ans); err != nil {
			t.Errorf("invoke_many output is not valid JSON (len=%d): %v", len(resultText(t, res)), err)
		} else if len(ans) != 2 {
			t.Errorf("invoke_many answers = %d, want 2", len(ans))
		} else {
			if ans[0].OK || ans[0].Error == "" || !strings.Contains(ans[0].Error, "слишком длинный") || len(ans[0].Error) > 512 {
				t.Errorf("ans[0] = %+v, want short failed refusal", ans[0])
			}
			if !ans[1].OK || ans[1].Error != "" {
				t.Errorf("ans[1] = %+v, want success", ans[1])
			}
		}
		snap = m.Stats.Snapshot()
		if len(snap.Tail) != 3 {
			t.Fatalf("after invoke_many: tail = %d, want 3 (server refusal + failed element + success): %+v", len(snap.Tail), snap.Tail)
		}
		// Concurrent elements finish in any order: match records by content.
		var sawSuccess, sawElementRefusal, sawDirectRefusal bool
		for _, got := range snap.Tail {
			switch {
			case !got.Failed && got.Server == "alpha" && got.Tool == "echo":
				sawSuccess = true
			case got.Failed && got.Server == "alpha" && got.Tool == "<слишком длинный>" && strings.HasPrefix(got.Message, "invalid_args: "):
				sawElementRefusal = true
			case got.Failed && got.Server == "mcprig" && got.Tool == "invoke_command" && strings.HasPrefix(got.Message, "invalid_args: "):
				sawDirectRefusal = true
			default:
				t.Fatalf("unexpected tail record %+v", got)
			}
		}
		if !sawSuccess || !sawElementRefusal || !sawDirectRefusal {
			t.Fatalf("tail = %+v, want one success, one huge command_name element refusal and one direct refusal", snap.Tail)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 3 {
			t.Fatalf("raw lines = %d, want 3", len(lines))
		}
		sawSuccess, sawElementRefusal, sawDirectRefusal = false, false, false
		for _, line := range lines {
			switch {
			case !line.Failed && line.Server == "alpha" && line.Tool == "echo":
				sawSuccess = true
			case line.Failed && line.Server == "alpha" && line.Tool == "<слишком длинный>" && strings.HasPrefix(line.Err, "invalid_args: "):
				sawElementRefusal = true
			case line.Failed && line.Server == "mcprig" && line.Tool == "invoke_command" && strings.HasPrefix(line.Err, "invalid_args: "):
				sawDirectRefusal = true
			default:
				t.Fatalf("unexpected raw line %+v", line)
			}
		}
		if !sawSuccess || !sawElementRefusal || !sawDirectRefusal {
			t.Fatalf("raw = %+v, want one success, one huge command_name element refusal and one direct refusal", lines)
		}
	})

	t.Run("client label scrubbed", func(t *testing.T) {
		secret := "lab-" + "s3cr3t-98765"
		alpha := stdio("alpha")
		alpha.Env = map[string]string{"API_TOKEN": secret}
		m := New(&config.Config{Servers: []*config.Server{alpha}}, "test", nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "invoke_command",
			Arguments: map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{},
				"bogus":        1,
			},
			Meta: mcp.Meta{mcp.MetaKeyClientInfo: map[string]any{"name": "cl-" + secret, "version": "1"}},
		})
		if err != nil {
			t.Fatalf("call invoke_command: %v", err)
		}
		if !res.IsError {
			t.Fatalf("strict_args: want IsError")
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1", len(snap.Tail))
		}
		got := snap.Tail[0]
		if strings.Contains(got.Client, secret) || !strings.Contains(got.Client, "***") || !strings.Contains(got.Client, "cl-") {
			t.Fatalf("client label = %q, want cl-***/1", got.Client)
		}
		assertCleanLabel(t, "client label", got.Client)
		assertNoSecretPrefix(t, "client label", got.Client, secret)
		if !strings.HasPrefix(got.Message, "strict_args: ") {
			t.Fatalf("message = %q, want strict_args prefix", got.Message)
		}
		closeHistory(t, hist)
		raw := readAllRawBytes(t, dir)
		if strings.Contains(raw, secret) {
			t.Fatalf("raw history leaks the client label secret: %s", raw)
		}
		assertNoSecretPrefixInJSONLines(t, "raw history", raw, secret)
		if !strings.Contains(raw, "***") {
			t.Fatalf("raw history must mask the client label")
		}
	})
}

func TestCallTimeoutScrubbedSecrets(t *testing.T) {
	secret := "tok-" + "8f7e6d5c4b3a"
	noSecret := func(t *testing.T, where, text string) {
		t.Helper()
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaks secret: %q", where, text)
		}
		if !strings.Contains(text, "***") {
			t.Fatalf("%s must contain mask placeholder: %q", where, text)
		}
	}

	t.Run("envelope false command_name secret", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		beta := stdio("beta")
		beta.Env = map[string]string{"API_TOKEN": secret}
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha"), beta}, RequestTimeout: 1500}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = (&budgetUpstream{}).dial(hold)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, _ := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha",
			"command_name": secret,
			"parameters":   map[string]any{},
		})
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		noSecret(t, "client text", text)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, "1500") || !strings.Contains(text, "alpha/***") {
			t.Fatalf("timeout text %q must name budget 1500 and scrubbed path", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1", len(snap.Tail))
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "alpha" || got.Tool != "***" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("record = %+v, want alpha/*** timeout", got)
		}
		noSecret(t, "record message", got.Message)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 {
			t.Fatalf("raw lines = %d, want 1", len(lines))
		}
		if lines[0].Server != "alpha" || lines[0].Tool != "***" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("raw line = %+v", lines[0])
		}
		noSecret(t, "raw line", lines[0].Err)
		noSecret(t, "raw bytes", readAllRawBytes(t, dir))
	})

	t.Run("envelope true command_name secret", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		beta := stdio("beta")
		beta.Env = map[string]string{"API_TOKEN": secret}
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha"), beta}, RequestTimeout: 1500}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = (&budgetUpstream{}).dial(hold)
		attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, _ := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha",
			"command_name": secret,
			"parameters":   map[string]any{},
			"envelope":     true,
		})
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if strings.Contains(text, secret) {
			t.Fatalf("envelope leaks secret: %s", text)
		}
		if !strings.Contains(text, "***") {
			t.Fatalf("envelope must contain mask placeholder: %s", text)
		}
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("envelope JSON %q: %v", text, err)
		}
		if out.OK || !strings.Contains(out.Error, "таймаут") || strings.Contains(out.Error, secret) {
			t.Fatalf("envelope = %+v, want ok:false scrubbed timeout", out)
		}
	})

	t.Run("server path secret times out during resolveServer", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		beta := stdio("beta")
		beta.Env = map[string]string{"API_TOKEN": secret}
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha"), beta}, RequestTimeout: 1500}, "test", nil)
		m.dial = (&budgetUpstream{}).dial(hold)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, _ := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha/" + secret,
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		noSecret(t, "resolve timeout text", text)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, "alpha/***") {
			t.Fatalf("resolve timeout text %q must scrub path and name timeout", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1", len(snap.Tail))
		}
		got := snap.Tail[0]
		if got.Server != "alpha/***" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("record = %+v, want alpha/*** timeout", got)
		}
		noSecret(t, "record message", got.Message)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 {
			t.Fatalf("raw lines = %d, want 1", len(lines))
		}
		if lines[0].Server != "alpha/***" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("raw line = %+v", lines[0])
		}
		noSecret(t, "raw bytes", readAllRawBytes(t, dir))
	})

	t.Run("nested timeout with secret server name scrubbed", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		beta := stdio("beta")
		beta.Env = map[string]string{"API_TOKEN": secret}
		cfg := &config.Config{Servers: []*config.Server{stdio("infra"), beta}, RequestTimeout: 4000}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		set := nestedSetFor(secret, nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return slowConnect(set, hold, slowMethod("tools/call", "describe_commands"))
		}
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "infra/" + secret,
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if wall >= 7*time.Second {
			t.Fatalf("nested secret timeout wall = %s", wall)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		noSecret(t, "nested timeout text", text)
		if !strings.Contains(text, "infra/***") {
			t.Fatalf("nested timeout text %q must name scrubbed path", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "infra/***" || got.Tool != "echo" {
			t.Fatalf("record = %+v, want infra/***/echo failed", got)
		}
		noSecret(t, "record message", got.Message)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 {
			t.Fatalf("raw lines = %d, want 1", len(lines))
		}
		if lines[0].Server != "infra/***" || lines[0].Tool != "echo" {
			t.Fatalf("raw line = %+v", lines[0])
		}
		noSecret(t, "raw bytes", readAllRawBytes(t, dir))
	})

	t.Run("nested wrapped error scrubbed", func(t *testing.T) {
		beta := stdio("beta")
		beta.Env = map[string]string{"API_TOKEN": secret}
		cfg := &config.Config{Servers: []*config.Server{stdio("infra"), beta}, RequestTimeout: 5000}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = dialNestedEcho(nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "infra/lemonade",
			"command_name": secret,
			"parameters":   map[string]any{},
		})
		if !res.IsError {
			t.Fatalf("unknown nested tool: want IsError")
		}
		text := resultText(t, res)
		noSecret(t, "nested unknown text", text)
		if !strings.Contains(text, "неизвестный инструмент") {
			t.Fatalf("nested unknown text = %q", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "infra/lemonade" || got.Tool != "***" || !strings.HasPrefix(got.Message, "unknown_tool: ") {
			t.Fatalf("record = %+v, want infra/lemonade/*** unknown_tool", got)
		}
		noSecret(t, "record message", got.Message)
		closeHistory(t, hist)
		noSecret(t, "raw bytes", readAllRawBytes(t, dir))
	})
}

func TestResolveServerBudget(t *testing.T) {
	t.Run("ordinary root tools/list held uses budget", func(t *testing.T) {
		const budgetMs = 1500
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManagerFor(t, "coldroot", u, hold, budgetMs)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "coldroot/child",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
		})
		if wall >= 4*time.Second {
			t.Fatalf("wall = %s, budget %dms did not bound root catalog read", wall, budgetMs)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budgetMs)) {
			t.Fatalf("text %q must name timeout and budget %d", text, budgetMs)
		}
		if strings.Contains(text, "неизвестный сервер") {
			t.Fatalf("timeout misclassified as unknown server: %q", text)
		}
		if u.calls.Load() != 0 {
			t.Fatalf("target tools/call ran %d times", u.calls.Load())
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "coldroot/child" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("record = %+v, want timeout coldroot/child/echo", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || lines[0].Server != "coldroot/child" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("raw = %+v, want one timeout record", lines)
		}
	})

	t.Run("explicit timeoutMs beats requestTimeout during resolve", func(t *testing.T) {
		const explicit = 1500
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManagerFor(t, "coldroot", u, hold, 5000)
		attachStats(t, m)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "coldroot/child",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
			"timeoutMs":    explicit,
		})
		if wall >= 4*time.Second {
			t.Fatalf("wall = %s, explicit timeoutMs %d did not bound root catalog read", wall, explicit)
		}
		if wall >= 4500*time.Millisecond {
			t.Fatalf("wall = %s close to requestTimeout", wall)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(explicit)) || strings.Contains(text, "неизвестный сервер") {
			t.Fatalf("text %q must name explicit budget %d", text, explicit)
		}
		if u.calls.Load() != 0 {
			t.Fatalf("target tools/call ran %d times", u.calls.Load())
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1", len(snap.Tail))
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "coldroot/child" || got.Tool != "echo" || !strings.Contains(got.Message, fmt.Sprint(explicit)) {
			t.Fatalf("record = %+v", got)
		}
	})

	t.Run("nested list_servers held reaches timeout", func(t *testing.T) {
		const budgetMs = 2500
		hold := newResponseHold()
		defer hold.releaseNow()
		var childCalls atomic.Int32
		cfg := &config.Config{Servers: []*config.Server{stdio("coldset")}, RequestTimeout: budgetMs}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		set := nestedSetFor("lemonade", func() { childCalls.Add(1) })
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return slowConnect(set, hold, slowMethod("tools/call", "list_servers"))
		}
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "coldset/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if wall >= 5*time.Second {
			t.Fatalf("wall = %s, budget %dms did not bound nested list_servers", wall, budgetMs)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budgetMs)) || !strings.Contains(text, "coldset/lemonade/echo") {
			t.Fatalf("text %q must name timeout budget and full path", text)
		}
		if strings.Contains(text, "неизвестный сервер") {
			t.Fatalf("timeout misclassified as unknown server: %q", text)
		}
		if childCalls.Load() != 0 {
			t.Fatalf("target nested invoke ran %d times", childCalls.Load())
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "coldset/lemonade" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("record = %+v", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || lines[0].Server != "coldset/lemonade" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") {
			t.Fatalf("raw = %+v, want one nested timeout", lines)
		}
	})

	t.Run("invoke_many element timeout during resolve", func(t *testing.T) {
		const explicit = 1500
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManagerFor(t, "coldroot", u, hold, 5000)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldTool(t, hold, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "coldroot/child",
					"command_name": "echo",
					"parameters":   map[string]any{"text": "hi"},
					"timeoutMs":    explicit,
				},
			},
		})
		if wall < 500*time.Millisecond || wall >= 4*time.Second {
			t.Fatalf("wall = %s, want element timeout about %dms and < 4s", wall, explicit)
		}
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError")
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || out[0].OK {
			t.Fatalf("answers = %+v, want one failed element", out)
		}
		if !strings.Contains(out[0].Error, "таймаут") || !strings.Contains(out[0].Error, fmt.Sprint(explicit)) {
			t.Fatalf("element error = %q, want timeout %d", out[0].Error, explicit)
		}
		if out[0].MS < 500 {
			t.Fatalf("element ms = %d, want proportional to %dms budget", out[0].MS, explicit)
		}
		if u.calls.Load() != 0 {
			t.Fatalf("target tools/call ran %d times", u.calls.Load())
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "coldroot/child" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") || got.Millis < 500 {
			t.Fatalf("record = %+v, want timeout with ms >= 500", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || lines[0].Server != "coldroot/child" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "timeout: ") || lines[0].MS < 500 {
			t.Fatalf("raw = %+v", lines)
		}
	})
}

func TestCallToolContextGuards(t *testing.T) {
	t.Run("canceled and expired contexts do not dial or call upstream", func(t *testing.T) {
		u := &budgetUpstream{}
		m := budgetManager(t, u, nil, 0)
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
		})
		if res.IsError {
			t.Fatalf("warm call: %s", resultText(t, res))
		}
		before := u.calls.Load()
		e := m.find("alpha")
		if e == nil {
			t.Fatal("alpha server missing")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := m.callTool(ctx, e, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
		if got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled callTool = %+v, %v; want nil, context.Canceled", got, err)
		}
		if u.calls.Load() != before {
			t.Fatalf("canceled callTool reached upstream: calls %d -> %d", before, u.calls.Load())
		}
		dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer dcancel()
		got, err = m.callTool(dctx, e, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
		if got != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired callTool = %+v, %v; want nil, context.DeadlineExceeded", got, err)
		}
		if u.calls.Load() != before {
			t.Fatalf("expired callTool reached upstream: calls %d -> %d", before, u.calls.Load())
		}
	})

	t.Run("dial timeout recorded once with timeout prefix", func(t *testing.T) {
		const budgetMs = 1200
		var dials atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}, RequestTimeout: budgetMs}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			dials.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "slow",
			"parameters":   map[string]any{},
		})
		wall := time.Since(start)
		if wall < 600*time.Millisecond || wall >= 4*time.Second {
			t.Fatalf("wall = %s, want about %dms budget and < 4s", wall, budgetMs)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budgetMs)) {
			t.Fatalf("text %q must name budget %d", text, budgetMs)
		}
		if dials.Load() != 1 {
			t.Fatalf("dials = %d, want 1", dials.Load())
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1 (no duplicate timeout): %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "alpha" || got.Tool != "slow" || !strings.HasPrefix(got.Message, "timeout: ") || got.Millis < 100 {
			t.Fatalf("record = %+v, want one failed timeout alpha/slow", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || lines[0].Server != "alpha" || lines[0].Tool != "slow" || !strings.HasPrefix(lines[0].Err, "timeout: ") || lines[0].MS < 100 {
			t.Fatalf("raw = %+v, want one timeout line ms >= 100", lines)
		}
	})

	t.Run("foreign dial deadline is not reported as zero budget timeout", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			select {
			case <-time.After(50 * time.Millisecond):
				return nil, fmt.Errorf("подключение не уложилось в 30s: %w", context.DeadlineExceeded)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "slow",
			"parameters":   map[string]any{},
			"timeoutMs":    5000,
		})
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("wall = %s", wall)
		}
		if !res.IsError {
			t.Fatalf("want IsError, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "подключение не уложилось") {
			t.Fatalf("text %q lost foreign dial error", text)
		}
		if strings.Contains(text, "0 мс") || strings.Contains(text, "таймаут") {
			t.Fatalf("text %q must not turn foreign dial deadline into budget timeout", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 0 {
			t.Fatalf("tail = %d, want 0: %+v", len(snap.Tail), snap.Tail)
		}
		if len(snap.Counters) != 0 {
			t.Fatalf("counters = %+v, want none for foreign dial failure", snap.Counters)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 0 {
			t.Fatalf("raw lines = %d, want 0: %+v", len(lines), lines)
		}
	})

	t.Run("canceled parent during catalog read records nothing", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManager(t, u, hold, 0)
		dir, hist := attachStats(t, m)
		ctx, cancel := context.WithCancel(context.Background())
		type result struct {
			res *mcp.CallToolResult
			err error
		}
		ch := make(chan result, 1)
		go func() {
			res, err := m.invokeCommand(ctx, toolReq("invoke_command", `{"server":"alpha","command_name":"echo","parameters":{}}`))
			ch <- result{res, err}
		}()
		select {
		case <-hold.held:
		case out := <-ch:
			t.Fatalf("call returned before catalog reply was withheld: %+v", out)
		case <-time.After(15 * time.Second):
			t.Fatal("catalog reply was never withheld")
		}
		cancel()
		select {
		case out := <-ch:
			if out.err != nil {
				t.Fatalf("invokeCommand: %v", out.err)
			}
			if out.res == nil || !out.res.IsError {
				t.Fatalf("canceled call result = %+v, want IsError", out.res)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("canceled invokeCommand did not return promptly")
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 0 || len(snap.Counters) != 0 {
			t.Fatalf("canceled preparation recorded stats: tail=%+v counters=%+v", snap.Tail, snap.Counters)
		}
		if u.calls.Load() != 0 {
			t.Fatalf("canceled preparation reached upstream %d times", u.calls.Load())
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 0 {
			t.Fatalf("raw lines = %d, want 0", len(lines))
		}
	})

	t.Run("started call timeout recorded once without duplicate", func(t *testing.T) {
		const explicit = 1000
		started := make(chan struct{}, 1)
		done := make(chan struct{})
		defer close(done)
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = dialBlockingEcho(started, done)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		type outcome struct {
			res  *mcp.CallToolResult
			err  error
			wall time.Duration
		}
		ch := make(chan outcome, 1)
		go func() {
			begin := time.Now()
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "invoke_command",
				Arguments: map[string]any{
					"server":       "alpha",
					"command_name": "echo",
					"parameters":   map[string]any{"text": "hi"},
					"timeoutMs":    explicit,
				},
			})
			ch <- outcome{res: res, err: err, wall: time.Since(begin)}
		}()
		select {
		case <-started:
		case out := <-ch:
			t.Fatalf("call returned before upstream started: %+v", out)
		case <-time.After(15 * time.Second):
			t.Fatal("upstream call never started")
		}
		var out outcome
		select {
		case out = <-ch:
		case <-time.After(15 * time.Second):
			t.Fatal("invoke_command did not return after started call timeout")
		}
		if out.err != nil {
			t.Fatalf("invoke_command: %v", out.err)
		}
		if out.res == nil || !out.res.IsError {
			t.Fatalf("result = %+v, want IsError timeout", out.res)
		}
		if out.wall < 500*time.Millisecond || out.wall >= 4*time.Second {
			t.Fatalf("wall = %s, want about %dms and < 4s", out.wall, explicit)
		}
		text := resultText(t, out.res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(explicit)) {
			t.Fatalf("text %q must name timeout %d", text, explicit)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want exactly 1 record (no duplicate started timeout): %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "alpha" || got.Tool != "echo" {
			t.Fatalf("record = %+v, want failed alpha/echo", got)
		}
		// callWithRetry records the started-call transport error directly, without
		// the refusal reason prefix; the timeout text is only for the client.
		if !strings.Contains(got.Message, "context deadline exceeded") || strings.HasPrefix(got.Message, "timeout: ") {
			t.Fatalf("started-call record message = %q, want raw deadline error without timeout prefix", got.Message)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || !lines[0].Failed || lines[0].Server != "alpha" || lines[0].Tool != "echo" || strings.HasPrefix(lines[0].Err, "timeout: ") || !strings.Contains(lines[0].Err, "context deadline exceeded") {
			t.Fatalf("raw = %+v, want one failed alpha/echo raw deadline line", lines)
		}
	})

	t.Run("canceled fresh callTool returns raw canceled without dial", func(t *testing.T) {
		var dials atomic.Int32
		dialed := make(chan struct{}, 1)
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			dials.Add(1)
			select {
			case dialed <- struct{}{}:
			default:
			}
			s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
			s.AddTool(&mcp.Tool{
				Name:        "echo",
				InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
			}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
			return slowConnect(s, nil, nil)
		}
		t.Cleanup(func() { _ = m.Close() })
		e := m.find("alpha")
		if e == nil {
			t.Fatal("alpha server missing")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got, err := m.callTool(ctx, e, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
		if got != nil || err == nil || err.Error() != context.Canceled.Error() {
			t.Fatalf("canceled fresh callTool = %+v, %v; want nil, raw context.Canceled", got, err)
		}
		if dials.Load() != 0 {
			t.Fatalf("canceled fresh callTool dialed %d times, want 0", dials.Load())
		}
		select {
		case <-dialed:
			t.Fatal("dial was called for an already canceled fresh callTool")
		case <-time.After(150 * time.Millisecond):
		}
	})

	t.Run("late post-dial deadline returns raw deadline without upstream call", func(t *testing.T) {
		var calls atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			time.Sleep(60 * time.Millisecond)
			s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
			s.AddTool(&mcp.Tool{
				Name:        "echo",
				InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
			}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
			return slowConnect(s, nil, nil)
		}
		t.Cleanup(func() { _ = m.Close() })
		e := m.find("alpha")
		if e == nil {
			t.Fatal("alpha server missing")
		}
		// Done stays nil and Err flips after the fixed deadline: the dial ends
		// before the context's cancellation is selected, so only the post-dial
		// guard can stop the already late call from reaching the upstream.
		ctx := lateDeadlineCtx{bg: context.Background(), deadline: time.Now().Add(20 * time.Millisecond)}
		start := time.Now()
		got, err := m.callTool(ctx, e, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
		wall := time.Since(start)
		if got != nil || err == nil || err.Error() != context.DeadlineExceeded.Error() {
			t.Fatalf("late post-dial callTool = %+v, %v; want nil, raw context.DeadlineExceeded", got, err)
		}
		if calls.Load() != 0 {
			t.Fatalf("late post-dial callTool reached upstream %d times, want 0", calls.Load())
		}
		if wall < 50*time.Millisecond {
			t.Fatalf("wall = %s, want dial sleep >= 50ms", wall)
		}
	})
}

// assertSingleRefusal checks that the call produced IsError with the expected
// text and exactly one refusal record in Tail, Counters and raw history.
func assertSingleRefusal(t *testing.T, m *Manager, hist *stats.History, dir string, res *mcp.CallToolResult, prefix, server, tool string, contains ...string) string {
	t.Helper()
	if res == nil || !res.IsError {
		t.Fatalf("want IsError refusal, got %+v", res)
	}
	text := resultText(t, res)
	for _, sub := range contains {
		if !strings.Contains(text, sub) {
			t.Fatalf("refusal text %q must contain %q", text, sub)
		}
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) != 1 {
		t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
	}
	got := snap.Tail[0]
	if !got.Failed || got.Server != server || got.Tool != tool {
		t.Fatalf("record = %+v, want failed %s/%s", got, server, tool)
	}
	if !strings.HasPrefix(got.Message, prefix) {
		t.Fatalf("message = %q, want prefix %q", got.Message, prefix)
	}
	var calls int64
	for _, c := range snap.Counters {
		calls += c.Calls
	}
	if calls != 1 {
		t.Fatalf("counter calls = %d, want 1", calls)
	}
	closeHistory(t, hist)
	lines := assertRawLinesBounded(t, dir)
	if len(lines) != 1 {
		t.Fatalf("raw lines = %d, want 1: %+v", len(lines), lines)
	}
	if !lines[0].Failed || lines[0].Server != server || lines[0].Tool != tool || !strings.HasPrefix(lines[0].Err, prefix) {
		t.Fatalf("raw line = %+v, want failed %s/%s prefix %q", lines[0], server, tool, prefix)
	}
	return text
}

func refusalTestManager(t *testing.T, u *refusalUpstream, lock string, modify func(*config.Config)) (*Manager, *mcp.ClientSession, string, *stats.History) {
	t.Helper()
	cfg := &config.Config{Servers: []*config.Server{stdio("alpha")}}
	if modify != nil {
		modify(cfg)
	}
	m := New(cfg, "test", nil)
	m.LockPath = lock
	if u != nil {
		m.dial = u.dial("v1")
	}
	dir, hist := attachStats(t, m)
	t.Cleanup(func() { _ = m.Close() })
	return m, clientFor(t, m.Server()), dir, hist
}

func TestInvokeCommandRefusalReasons(t *testing.T) {
	t.Run("strict_args type error after server stays mcprig", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "custom-srv",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"timeoutMs":    "oops",
		})
		text := assertSingleRefusal(t, m, hist, dir, res, "strict_args: ", "mcprig", "invoke_command", "timeoutMs")
		if !strings.Contains(text, "число") && !strings.Contains(text, "строка") && !strings.Contains(text, "тип") {
			t.Fatalf("strict_args text %q must explain type mismatch", text)
		}
		if got := u.count("echo").Load(); got != 0 {
			t.Fatalf("strict_args reached upstream %d times", got)
		}
	})

	t.Run("strict_args extra key message", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "custom-srv",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"bogus":        1,
		})
		assertSingleRefusal(t, m, hist, dir, res, "strict_args: ", "mcprig", "invoke_command", "лишние ключи", "bogus")
	})

	t.Run("invalid_args envelope", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"timeoutMs":    100,
			"maxBytes":     -1,
			"envelope":     true,
		})
		text := assertSingleRefusal(t, m, hist, dir, res, "invalid_args: ", "mcprig", "invoke_command", "maxBytes")
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("invalid_args envelope JSON %q: %v", text, err)
		}
		if out.OK || !strings.Contains(out.Error, "maxBytes") {
			t.Fatalf("invalid_args envelope = %+v, want ok:false maxBytes error", out)
		}
	})

	t.Run("invalid_args timeoutMs range", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"timeoutMs":    100,
		})
		assertSingleRefusal(t, m, hist, dir, res, "invalid_args: ", "mcprig", "invoke_command", "timeoutMs")
	})

	t.Run("unknown_server", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "nope",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "unknown_server: ", "nope", "echo", `неизвестный сервер "nope"`)
	})

	t.Run("unknown_server label scrubbed", func(t *testing.T) {
		secret := "gs-" + "q7w8e9r0"
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", func(cfg *config.Config) {
			alpha := stdio("alpha")
			alpha.Env = map[string]string{"API_TOKEN": secret}
			cfg.Servers = []*config.Server{alpha}
		})
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "ghost-" + secret,
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "unknown_server: ", "ghost-***", "echo")
		if got := m.Stats.Snapshot().Tail[0].Server; got != "ghost-***" {
			t.Fatalf("unknown_server record server = %q, want ghost-***", got)
		}
		raw := readAllRawBytes(t, dir)
		if strings.Contains(raw, secret) || !strings.Contains(raw, "ghost-***") {
			t.Fatalf("unknown_server raw %q must carry ghost-*** without secret", raw)
		}
	})

	t.Run("policy_denied message masked in record", func(t *testing.T) {
		secret := "pd-" + "s8e7c6r5"
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", func(cfg *config.Config) {
			alpha := stdio("alpha")
			alpha.Env = map[string]string{"API_TOKEN": secret}
			cfg.Servers = []*config.Server{alpha}
			cfg.Permissions = &config.Permissions{Rules: []config.Rule{{
				Pattern: "danger", Action: config.PermissionDeny, Message: "denied with " + secret,
			}}}
		})
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "danger",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "policy_denied: ", "alpha", "danger")
		if msg := m.Stats.Snapshot().Tail[0].Message; strings.Contains(msg, secret) || !strings.Contains(msg, "***") {
			t.Fatalf("policy_denied record message %q must mask secret with ***", msg)
		}
		if raw := readAllRawBytes(t, dir); strings.Contains(raw, secret) || !strings.Contains(raw, "***") {
			t.Fatalf("policy_denied raw %q must mask secret with ***", raw)
		}
	})

	t.Run("server_unavailable", func(t *testing.T) {
		m, cs, dir, hist := refusalTestManager(t, nil, "", func(cfg *config.Config) {
			disabled := stdio("disabledSet")
			disabled.Enabled = false
			cfg.Servers = []*config.Server{stdio("alpha"), disabled}
		})
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "disabledSet/child",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "server_unavailable: ", "disabledSet/child", "echo", "выключен")
	})

	t.Run("policy_denied", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, "", func(cfg *config.Config) {
			cfg.Permissions = &config.Permissions{Rules: []config.Rule{{
				Pattern: "danger", Action: config.PermissionDeny, Message: "dangerous tool",
			}}}
		})
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "danger",
			"parameters":   map[string]any{},
			"envelope":     true,
		})
		if res.Meta["lazyMcpPolicy"] != "blocked" {
			t.Fatalf("meta = %v, want lazyMcpPolicy=blocked", res.Meta)
		}
		text := assertSingleRefusal(t, m, hist, dir, res, "policy_denied: ", "alpha", "danger", "dangerous tool")
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil || out.OK || !strings.Contains(out.Error, "dangerous tool") {
			t.Fatalf("blocked envelope = %q (%v)", text, err)
		}
	})

	t.Run("quarantine", func(t *testing.T) {
		secret := "q-" + "v9k2"
		tool := "tool-" + secret
		withSecret := func(cfg *config.Config) {
			alpha := stdio("alpha")
			alpha.Env = map[string]string{"API_TOKEN": secret}
			cfg.Servers = []*config.Server{alpha}
		}
		lock := filepath.Join(t.TempDir(), "tools.lock.json")
		cfg1 := &config.Config{Servers: []*config.Server{stdio("alpha")}}
		withSecret(cfg1)
		m1 := New(cfg1, "test", nil)
		m1.LockPath = lock
		m1.dial = (&refusalUpstream{secret: secret}).dial("v1")
		t.Cleanup(func() { _ = m1.Close() })
		cs1 := clientFor(t, m1.Server())
		if res := call(t, cs1, "list_commands", map[string]any{"server": "alpha"}); res.IsError {
			t.Fatalf("first catalog: %s", resultText(t, res))
		}
		u := &refusalUpstream{secret: secret}
		m, cs, dir, hist := refusalTestManager(t, u, lock, withSecret)
		m.dial = u.dial("v2")
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": tool,
			"parameters":   map[string]any{},
		})
		if res.Meta["lazyMcpPolicy"] != "quarantine" {
			t.Fatalf("meta = %v, want lazyMcpPolicy=quarantine", res.Meta)
		}
		text := assertSingleRefusal(t, m, hist, dir, res, "quarantine: ", "alpha", "tool-***", "***")
		if strings.Contains(text, secret) {
			t.Fatalf("quarantine text leaks secret: %q", text)
		}
	})

	t.Run("unknown_tool", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, filepath.Join(t.TempDir(), "tools.lock.json"), nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "no-such-tool",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "unknown_tool: ", "alpha", "no-such-tool", "неизвестный инструмент")
	})

	t.Run("tool_catalog error", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = faultDial(onMethod("tools/list", errors.New("catalog boom")))
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "tool_catalog: ", "alpha", "echo", "catalog boom")
	})

	t.Run("preflight", func(t *testing.T) {
		u := &refusalUpstream{}
		m, cs, dir, hist := refusalTestManager(t, u, filepath.Join(t.TempDir(), "tools.lock.json"), nil)
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{"text": 42},
			"envelope":     true,
		})
		text := assertSingleRefusal(t, m, hist, dir, res, "preflight: ", "alpha", "echo", "text", "неверный тип")
		var out struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil || out.OK || !strings.Contains(out.Error, "неверный тип") {
			t.Fatalf("preflight envelope = %q (%v), want ok:false type error", text, err)
		}
	})

	t.Run("rate_limit", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), &config.Config{RateLimit: &config.RateLimit{PerMinute: 60, Burst: 1}}, "a")
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		first := call(t, cs, "invoke_command", echoCall("a", "first", 0))
		if first.IsError {
			t.Fatalf("first call: %s", resultText(t, first))
		}
		res := call(t, cs, "invoke_command", echoCall("a", "second", 0))
		if !res.IsError {
			t.Fatal("second call passed rate limit")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "лимит 60 вызовов в минуту для a/echo") {
			t.Fatalf("rate limit text = %q", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 2 {
			t.Fatalf("tail = %d, want 2 (success + rate_limit, no extra RecordThrottled record): %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "a" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "rate_limit: ") || !strings.Contains(got.Message, "лимит 60") {
			t.Fatalf("rate_limit record = %+v", got)
		}
		if got := snap.Throttled; got != 1 {
			t.Fatalf("throttled = %d, want 1", got)
		}
		if got := snap.ThrottledTools["a/echo"]; got != 1 {
			t.Fatalf("throttledTools[a/echo] = %d, want 1", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 2 {
			t.Fatalf("raw lines = %d, want 2: %+v", len(lines), lines)
		}
		if !lines[1].Failed || lines[1].Server != "a" || lines[1].Tool != "echo" || !strings.HasPrefix(lines[1].Err, "rate_limit: ") {
			t.Fatalf("raw rate_limit line = %+v", lines[1])
		}
	})

	t.Run("slot_timeout", func(t *testing.T) {
		hold := newResponseHold()
		entered := make(chan struct{}, maxPerServer)
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
			s.AddTool(&mcp.Tool{
				Name:        "echo",
				InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
			}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				entered <- struct{}{}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "held"}}}, nil
			})
			return slowConnect(s, hold, slowMethod("tools/call", "echo"))
		}
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		var wg sync.WaitGroup
		errs := make(chan error, maxPerServer)
		for i := 0; i < maxPerServer; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"alpha","command_name":"echo","parameters":{"text":"hold"},"timeoutMs":60000}`))
				if err == nil && (res == nil || res.IsError) {
					err = fmt.Errorf("held call failed: %+v", res)
				}
				errs <- err
			}()
		}
		defer func() {
			hold.releaseNow()
			wg.Wait()
		}()
		for i := 0; i < maxPerServer; i++ {
			select {
			case <-entered:
			case err := <-errs:
				t.Fatalf("held call %d finished before slots full: %v", i, err)
			case <-time.After(15 * time.Second):
				t.Fatalf("held call %d never reached upstream", i)
			}
		}
		start := time.Now()
		res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"alpha","command_name":"echo","parameters":{"text":"blocked"},"timeoutMs":1000}`))
		wall := time.Since(start)
		if err != nil {
			t.Fatalf("blocked invokeCommand: %v", err)
		}
		if wall < 500*time.Millisecond || wall >= 4*time.Second {
			t.Fatalf("slot wait wall = %s, want about 1s budget", wall)
		}
		if res == nil || !res.IsError {
			t.Fatalf("blocked result = %+v, want IsError", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "слот") || !strings.Contains(text, "alpha/echo") {
			t.Fatalf("slot refusal text = %q", text)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1 (held calls not yet recorded): %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "alpha" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "slot_timeout: ") || got.Millis < 100 {
			t.Fatalf("slot_timeout record = %+v", got)
		}
		hold.releaseNow()
		for i := 0; i < maxPerServer; i++ {
			select {
			case err := <-errs:
				if err != nil {
					t.Fatalf("held call error after release: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("held call did not finish after release")
			}
		}
		wg.Wait()
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != maxPerServer+1 {
			t.Fatalf("raw lines = %d, want %d: %+v", len(lines), maxPerServer+1, lines)
		}
		if !lines[0].Failed || lines[0].Server != "alpha" || lines[0].Tool != "echo" || !strings.HasPrefix(lines[0].Err, "slot_timeout: ") || lines[0].MS < 100 {
			t.Fatalf("raw[0] = %+v, want slot_timeout", lines[0])
		}
	})

	t.Run("timeout preparation", func(t *testing.T) {
		const budgetMs = 1500
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManager(t, u, hold, budgetMs)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldCall(t, hold, cs, map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{"text": "hi"},
		})
		if wall >= 4*time.Second {
			t.Fatalf("wall = %s", wall)
		}
		assertSingleRefusal(t, m, hist, dir, res, "timeout: ", "alpha", "echo", "таймаут", fmt.Sprint(budgetMs))
	})
}

func TestResolveServerUnavailableAndCatalog(t *testing.T) {
	disabledConfig := func() *config.Config {
		disabled := stdio("disabledSet")
		disabled.Enabled = false
		return &config.Config{Servers: []*config.Server{stdio("alpha"), disabled}}
	}

	t.Run("invoke_command disabled root", func(t *testing.T) {
		m := New(disabledConfig(), "test", nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "disabledSet/child",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "server_unavailable: ", "disabledSet/child", "echo", "выключен")
	})

	t.Run("invoke_command disabled root direct", func(t *testing.T) {
		m := New(disabledConfig(), "test", nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "disabledSet",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "server_unavailable: ", "disabledSet", "echo", "выключен")
	})

	t.Run("invoke_many disabled element", func(t *testing.T) {
		m := New(disabledConfig(), "test", nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "disabledSet/child",
					"command_name": "echo",
					"parameters":   map[string]any{},
				},
			},
		})
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError: %s", resultText(t, res))
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, "выключен") {
			t.Fatalf("answers = %+v, want one failed unavailable element", ans)
		}
		assertSingleRefusal(t, m, hist, dir, res, "server_unavailable: ", "disabledSet/child", "echo", "выключен")
	})

	t.Run("invoke_command root catalog immediate error", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("coldroot")}}, "test", nil)
		m.dial = faultDial(onMethod("tools/list", errors.New("catalog boom")))
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "coldroot/child",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "tool_catalog: ", "coldroot/child", "echo", "catalog boom")
	})
}

func TestNestedRefusalReasons(t *testing.T) {
	t.Run("policy_denied", func(t *testing.T) {
		var childCalls atomic.Int32
		cfg := &config.Config{
			Servers:        []*config.Server{stdio("infra")},
			RequestTimeout: 5000,
			Permissions: &config.Permissions{Rules: []config.Rule{{
				Server:  "infra/lemonade",
				Pattern: "echo",
				Action:  config.PermissionDeny,
				Message: "nested denied",
			}}},
		}
		m := New(cfg, "test", nil)
		m.dial = dialNestedEcho(func() { childCalls.Add(1) })
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "infra/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if res.Meta["lazyMcpPolicy"] != "blocked" {
			t.Fatalf("meta = %v, want lazyMcpPolicy=blocked", res.Meta)
		}
		assertSingleRefusal(t, m, hist, dir, res, "policy_denied: ", "infra/lemonade", "echo", "nested denied")
		if got := childCalls.Load(); got != 0 {
			t.Fatalf("denied nested call reached child %d times", got)
		}
	})

	t.Run("preflight", func(t *testing.T) {
		cfg := &config.Config{Servers: []*config.Server{stdio("infra")}, RequestTimeout: 5000}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = dialNestedEcho(nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "infra/lemonade",
			"command_name": "echo",
			"parameters":   map[string]any{"text": 123},
		})
		assertSingleRefusal(t, m, hist, dir, res, "preflight: ", "infra/lemonade", "echo", "text", "неверный тип")
	})

	t.Run("unknown_tool", func(t *testing.T) {
		cfg := &config.Config{Servers: []*config.Server{stdio("infra")}, RequestTimeout: 5000}
		m := New(cfg, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = dialNestedEcho(nil)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "infra/lemonade",
			"command_name": "missing",
			"parameters":   map[string]any{},
		})
		assertSingleRefusal(t, m, hist, dir, res, "unknown_tool: ", "infra/lemonade", "missing", "неизвестный инструмент")
	})
}

func TestInvokeManyRefusalAnswers(t *testing.T) {
	t.Run("preflight element", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), nil, "a")
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "a",
					"command_name": "echo",
					"parameters":   map[string]any{"text": 123},
				},
			},
		})
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError")
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, "неверный тип") || !strings.Contains(ans[0].Error, "text") {
			t.Fatalf("answers = %+v, want preflight failure", ans)
		}
		assertSingleRefusal(t, m, hist, dir, res, "preflight: ", "a", "echo", "неверный тип")
	})

	t.Run("unknown_tool element", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), nil, "a")
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "a",
					"command_name": "missing",
					"parameters":   map[string]any{},
				},
			},
		})
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError")
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, "неизвестный инструмент") {
			t.Fatalf("answers = %+v, want unknown_tool failure", ans)
		}
		assertSingleRefusal(t, m, hist, dir, res, "unknown_tool: ", "a", "missing", "неизвестный инструмент")
	})

	t.Run("unknown_server element", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), nil, "a")
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "nope",
					"command_name": "echo",
					"parameters":   map[string]any{},
				},
			},
		})
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError")
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, `неизвестный сервер "nope"`) {
			t.Fatalf("answers = %+v, want unknown_server failure", ans)
		}
		assertSingleRefusal(t, m, hist, dir, res, "unknown_server: ", "nope", "echo", `неизвестный сервер`)
	})

	t.Run("timeout element", func(t *testing.T) {
		const explicit = 1000
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManagerFor(t, "a", u, hold, 0)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		res, wall := waitHeldTool(t, hold, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "a",
					"command_name": "echo",
					"parameters":   map[string]any{"text": "hi"},
					"timeoutMs":    explicit,
				},
			},
		})
		if wall < 500*time.Millisecond || wall >= 4*time.Second {
			t.Fatalf("wall = %s, want element timeout %dms and < 4s", wall, explicit)
		}
		if !res.IsError {
			t.Fatalf("all failed batch must be IsError")
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, "таймаут") || !strings.Contains(ans[0].Error, fmt.Sprint(explicit)) {
			t.Fatalf("answers = %+v, want timeout element", ans)
		}
		if ans[0].MS < 500 {
			t.Fatalf("element ms = %d, want about %dms", ans[0].MS, explicit)
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "a" || got.Tool != "echo" || !strings.HasPrefix(got.Message, "timeout: ") || got.Millis < 100 {
			t.Fatalf("record = %+v, want timeout a/echo ms>=100", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || !strings.HasPrefix(lines[0].Err, "timeout: ") || lines[0].MS < 100 {
			t.Fatalf("raw = %+v, want timeout ms>=100", lines)
		}
	})

	t.Run("mixed preflight and success", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), nil, "a")
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		cs := clientFor(t, m.Server())
		if res := call(t, cs, "list_commands", map[string]any{"server": "a"}); res.IsError {
			t.Fatalf("warm catalog: %s", resultText(t, res))
		}
		dir, hist := attachStats(t, m)
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       "a",
					"command_name": "echo",
					"parameters":   map[string]any{"text": 123},
				},
				echoCall("a", "ok", 0),
			},
		})
		if res.IsError {
			t.Fatalf("partial batch must not be IsError: %s", resultText(t, res))
		}
		ans := manyAnswers(t, res)
		if len(ans) != 2 {
			t.Fatalf("answers = %d, want 2", len(ans))
		}
		if ans[0].OK || ans[0].Error == "" || !strings.Contains(ans[0].Error, "неверный тип") {
			t.Fatalf("ans[0] = %+v, want preflight failure", ans[0])
		}
		if !ans[1].OK || ans[1].Error != "" {
			t.Fatalf("ans[1] = %+v, want success", ans[1])
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 2 {
			t.Fatalf("tail = %d, want 2: %+v", len(snap.Tail), snap.Tail)
		}
		var sawPreflight, sawSuccess bool
		for _, got := range snap.Tail {
			if got.Server != "a" || got.Tool != "echo" {
				t.Fatalf("record = %+v, want a/echo", got)
			}
			if got.Failed && strings.HasPrefix(got.Message, "preflight: ") {
				sawPreflight = true
			}
			if !got.Failed {
				sawSuccess = true
			}
		}
		if !sawPreflight || !sawSuccess {
			t.Fatalf("tail records = %+v, want one preflight failure and one success", snap.Tail)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 2 {
			t.Fatalf("raw lines = %d, want 2: %+v", len(lines), lines)
		}
		sawPreflight, sawSuccess = false, false
		for _, line := range lines {
			if line.Failed && strings.HasPrefix(line.Err, "preflight: ") {
				sawPreflight = true
			}
			if !line.Failed {
				sawSuccess = true
			}
		}
		if !sawPreflight || !sawSuccess {
			t.Fatalf("raw = %+v, want one preflight failure and one success", lines)
		}
	})
}

func TestNestedDescribeUsesCallerBudget(t *testing.T) {
	// 8000ms leaves room for scheduler stalls while 350ms still beats the
	// old RequestTimeout=200 bug and wall < 4s proves the caller's budget wins.
	const requestTimeout = 200
	const explicit = 8000
	const describeDelay = 350 * time.Millisecond
	cfg := &config.Config{Servers: []*config.Server{stdio("infra")}, RequestTimeout: requestTimeout}
	m := New(cfg, "test", nil)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return slowConnect(nestedSetDelay("lemonade", nil, describeDelay), nil, nil)
	}
	dir, hist := attachStats(t, m)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server":       "infra/lemonade",
		"command_name": "echo",
		"parameters":   map[string]any{"text": "hi"},
		"timeoutMs":    explicit,
	})
	wall := time.Since(start)
	if res.IsError {
		t.Fatalf("nested describe slower than requestTimeout must succeed under timeoutMs: %s", resultText(t, res))
	}
	if wall < describeDelay || wall >= 4*time.Second {
		t.Fatalf("wall = %s, want >= %s and < 4s", wall, describeDelay)
	}
	if got := resultText(t, res); got != "ok" {
		t.Fatalf("nested result = %q, want ok", got)
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) != 1 || snap.Tail[0].Failed || snap.Tail[0].Server != "infra/lemonade" || snap.Tail[0].Tool != "echo" {
		t.Fatalf("tail = %+v, want one successful infra/lemonade/echo", snap.Tail)
	}
	closeHistory(t, hist)
	lines := assertRawLinesBounded(t, dir)
	if len(lines) != 1 || lines[0].Failed {
		t.Fatalf("raw = %+v, want one success", lines)
	}
}

// lateDeadlineCtx reports a fixed deadline but never closes Done: dial ends
// after the deadline without the context's cancel winning the race, so only
// callTool's post-dial ctx.Err() guard can stop the late call.
type lateDeadlineCtx struct {
	bg       context.Context
	deadline time.Time
}

func (c lateDeadlineCtx) Deadline() (time.Time, bool) { return c.deadline, true }
func (c lateDeadlineCtx) Done() <-chan struct{}       { return nil }
func (c lateDeadlineCtx) Err() error {
	if time.Now().Before(c.deadline) {
		return nil
	}
	return context.DeadlineExceeded
}
func (c lateDeadlineCtx) Value(key any) any { return c.bg.Value(key) }

// slowDeadlineCtx delays the first Deadline lookup: invokeMany captures its
// batch start before asking the context for a budget, so a per-element start
// excludes this delay while a batch-wide start would include it.
type slowDeadlineCtx struct {
	bg    context.Context
	delay time.Duration
	once  sync.Once
}

func (c *slowDeadlineCtx) Deadline() (time.Time, bool) {
	c.once.Do(func() { time.Sleep(c.delay) })
	return time.Time{}, false
}
func (c *slowDeadlineCtx) Done() <-chan struct{} { return nil }
func (c *slowDeadlineCtx) Err() error            { return nil }
func (c *slowDeadlineCtx) Value(key any) any     { return c.bg.Value(key) }

// relativeDeadlineCtx returns a fresh deadline relative to time.Now() on every
// Deadline call, keeping the remaining-time table stable against scheduler
// jitter without timers or goroutines.
type relativeDeadlineCtx struct {
	left time.Duration
	none bool
}

func (c relativeDeadlineCtx) Deadline() (time.Time, bool) {
	if c.none {
		return time.Time{}, false
	}
	return time.Now().Add(c.left), true
}
func (c relativeDeadlineCtx) Done() <-chan struct{} { return nil }
func (c relativeDeadlineCtx) Err() error            { return nil }
func (c relativeDeadlineCtx) Value(any) any         { return nil }

func assertNoSecretPrefix(t *testing.T, where, text, secret string) {
	t.Helper()
	if secret == "" {
		return
	}
	for k := 4; k <= len(secret); k++ {
		if strings.Contains(text, secret[:k]) {
			t.Fatalf("%s contains a secret prefix of length %d (%q)", where, k, secret[:k])
		}
	}
}

func assertNoSecretPrefixInJSON(t *testing.T, where string, data []byte, secret string) {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: invalid JSON: %v", where, err)
	}
	var walk func(any)
	walk = func(x any) {
		switch val := x.(type) {
		case string:
			assertNoSecretPrefix(t, where, val, secret)
		case []any:
			for _, item := range val {
				walk(item)
			}
		case map[string]any:
			for key, item := range val {
				assertNoSecretPrefix(t, where+" key", key, secret)
				walk(item)
			}
		}
	}
	walk(v)
}

func assertNoSecretPrefixInJSONLines(t *testing.T, where, text, secret string) {
	t.Helper()
	for i, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		assertNoSecretPrefixInJSON(t, fmt.Sprintf("%s line %d", where, i), []byte(line), secret)
	}
}

func TestBoundRefusalHelpers(t *testing.T) {
	t.Run("cutRefusalPrefix", func(t *testing.T) {
		s := "abcdefghij"
		if got := cutRefusalPrefix(s, len(s)); got != s {
			t.Fatalf("len==limit: got %q, want identity %q", got, s)
		}
		if got := cutRefusalPrefix(s, len(s)+1); got != s {
			t.Fatalf("len<limit: got %q, want identity %q", got, s)
		}
		if got := cutRefusalPrefix(s, len(s)-1); len(got) > len(s)-1 || got != s[:len(s)-1] {
			t.Fatalf("limit+1: got %q (len %d), want prefix <= %d", got, len(got), len(s)-1)
		}
		if got := cutRefusalPrefix(s, 0); got != s {
			t.Fatalf("limit 0: got %q, want identity", got)
		}
		if got := cutRefusalPrefix(s, -5); got != s {
			t.Fatalf("negative limit: got %q, want identity", got)
		}
		multi := "a" + strings.Repeat("ж", 10)
		got := cutRefusalPrefix(multi, 10)
		if len(got) > 10 || !utf8.ValidString(got) {
			t.Fatalf("multibyte cut = %q (len %d, valid=%v), want <=10 valid UTF-8", got, len(got), utf8.ValidString(got))
		}
		ctrl := "a\nb\r\x00cdefghij"
		got = cutRefusalPrefix(ctrl, 5)
		if got != "a\nb\r\x00" {
			t.Fatalf("controls must survive cut: got %q, want %q", got, "a\nb\r\x00")
		}
	})

	t.Run("trimPartialSecretSuffix", func(t *testing.T) {
		secret := "test-fixture-" + strings.Repeat("a", 12)
		trimmed := trimPartialSecretSuffix("prefix"+secret[:9], []string{secret})
		if trimmed != "prefix" {
			t.Fatalf("k=9 partial suffix: got %q, want prefix", trimmed)
		}
		if got := trimPartialSecretSuffix("prefix"+secret[:minPartialSecretPrefix], []string{secret}); got != "prefix" {
			t.Fatalf("k=%d partial suffix: got %q, want prefix", minPartialSecretPrefix, got)
		}
		shortTail := "prefix" + secret[:minPartialSecretPrefix-1]
		if got := trimPartialSecretSuffix(shortTail, []string{secret}); got != shortTail {
			t.Fatalf("tail shorter than %d must stay: got %q, want %q", minPartialSecretPrefix, got, shortTail)
		}
		full := "prefix" + secret
		if got := trimPartialSecretSuffix(full, []string{secret}); got != full {
			t.Fatalf("full secret at end must stay for scrub: got %q, want %q", got, full)
		}
		first := "AAAAAAAA-1111-aaaa"
		second := "BBBBBBBB-2222-bbbb"
		chain := "pre" + first[:6] + second[:7]
		if got := trimPartialSecretSuffix(chain, []string{first, second}); got != "pre" {
			t.Fatalf("chained partial suffixes: got %q, want pre", got)
		}
		multi := "pre" + first[:8]
		if got := trimPartialSecretSuffix(multi, []string{second, first}); got != "pre" {
			t.Fatalf("multiple secrets: got %q, want pre", got)
		}
		shortSecret := "abc"
		shortCtx := "prefix" + shortSecret
		if got := trimPartialSecretSuffix(shortCtx, []string{shortSecret}); got != shortCtx {
			t.Fatalf("short secret <8 must be ignored: got %q, want %q", got, shortCtx)
		}
		if got := trimPartialSecretSuffix("prefix", []string{"", "1234567"}); got != "prefix" {
			t.Fatalf("empty/short secrets must be ignored: got %q", got)
		}
		multiByte := strings.Repeat("ж", 10)
		cut := "pre" + multiByte[:9]
		got := trimPartialSecretSuffix(cut, []string{multiByte})
		if got != "pre" || !utf8.ValidString(got) {
			t.Fatalf("multibyte partial trim = %q (valid=%v), want pre valid UTF-8", got, utf8.ValidString(got))
		}
	})

	t.Run("boundRefusalPrefix", func(t *testing.T) {
		secret := "test-fixture-" + strings.Repeat("a", 12)
		short := "pre" + secret[:6]
		if got := boundRefusalPrefix(short, 100, []string{secret}); got != short {
			t.Fatalf("short string must be identity without trim: got %q, want %q", got, short)
		}
		long := strings.Repeat("a", 200)
		got := boundRefusalPrefix(long, 50, nil)
		if len(got) > 50 {
			t.Fatalf("long bound length = %d, want <= 50", len(got))
		}
		cross := strings.Repeat("a", 50-9) + secret
		got = boundRefusalPrefix(cross, 50, []string{secret})
		if len(got) > 50 || !utf8.ValidString(got) {
			t.Fatalf("cross-boundary bound = %q len=%d valid=%v", got, len(got), utf8.ValidString(got))
		}
		if got != strings.Repeat("a", 50-9) {
			t.Fatalf("cross-boundary bound = %q, want %q", got, strings.Repeat("a", 50-9))
		}
		for k := minPartialSecretPrefix; k < len(secret); k++ {
			if strings.HasSuffix(got, secret[:k]) {
				t.Fatalf("cross-boundary result still ends with secret prefix of length %d", k)
			}
		}
		multi := strings.Repeat("ж", 200)
		got = boundRefusalPrefix(multi, 101, nil)
		if len(got) > 101 || !utf8.ValidString(got) {
			t.Fatalf("multibyte bound len=%d valid=%v, want <=101 valid", len(got), utf8.ValidString(got))
		}
		if got := boundRefusalPrefix(long, 0, nil); got != long {
			t.Fatalf("limit<=0 must be identity, got len=%d want %d", len(got), len(long))
		}
	})

	t.Run("boundRefusalMsg", func(t *testing.T) {
		const limit = 100
		atLimit := strings.Repeat("a", limit)
		if got := boundRefusalMsg(atLimit, limit, nil); got != atLimit {
			t.Fatalf("len==limit must be identity: len=%d want %d", len(got), len(atLimit))
		}
		over := strings.Repeat("a", limit+1)
		got := boundRefusalMsg(over, limit, nil)
		if len(got) > limit || !strings.HasSuffix(got, "…") || got != strings.Repeat("a", limit-len("…"))+"…" {
			t.Fatalf("limit+1: len=%d suffix=%v got=%q", len(got), strings.HasSuffix(got, "…"), got)
		}
		for _, tiny := range []int{1, 2, len("…")} {
			got := boundRefusalMsg("abcdef", tiny, nil)
			if len(got) > tiny || !utf8.ValidString(got) {
				t.Fatalf("tiny limit %d: got %q len=%d valid=%v", tiny, got, len(got), utf8.ValidString(got))
			}
		}
		multi := strings.Repeat("ж", 200)
		got = boundRefusalMsg(multi, limit, nil)
		if len(got) > limit || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
			t.Fatalf("multibyte: len=%d valid=%v suffix=%v", len(got), utf8.ValidString(got), strings.HasSuffix(got, "…"))
		}
		ctrl := "a\nb\r\x00" + strings.Repeat("c", limit)
		got = boundRefusalMsg(ctrl, limit, nil)
		if len(got) > limit || !strings.Contains(got, "\n") || !strings.Contains(got, "\r") || !strings.Contains(got, "\x00") || !strings.HasSuffix(got, "…") {
			t.Fatalf("controls must survive boundRefusalMsg: got %q", got)
		}
		secret := "test-fixture-" + strings.Repeat("a", 12)
		headLimit := limit - len("…")
		cross := strings.Repeat("a", headLimit-9) + secret
		got = boundRefusalMsg(cross, limit, []string{secret})
		if len(got) > limit || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
			t.Fatalf("secret across cut: len=%d valid=%v suffix=%v got=%q", len(got), utf8.ValidString(got), strings.HasSuffix(got, "…"), got)
		}
		head := strings.TrimSuffix(got, "…")
		if head != strings.Repeat("a", headLimit-9) {
			t.Fatalf("secret across cut head = %q, want %q", head, strings.Repeat("a", headLimit-9))
		}
		for k := minPartialSecretPrefix; k < len(secret); k++ {
			if strings.HasSuffix(head, secret[:k]) {
				t.Fatalf("head still ends with secret prefix of length %d", k)
			}
		}
		// A full secret inside the kept prefix stays for ScrubSecrets.
		inside := "pre " + secret + strings.Repeat("ж", 500)
		got = boundRefusalMsg(inside, limit, []string{secret})
		if !strings.Contains(got, secret) || len(got) > limit || !strings.HasSuffix(got, "…") {
			t.Fatalf("full secret before cut must stay intact, len=%d contains=%v", len(got), strings.Contains(got, secret))
		}
	})
}

func TestRemainingTimeoutMsTable(t *testing.T) {
	cases := []struct {
		name string
		ctx  relativeDeadlineCtx
		want int
	}{
		{"no deadline", relativeDeadlineCtx{none: true}, 0},
		{"past deadline", relativeDeadlineCtx{left: -time.Second}, 0},
		{"zero left", relativeDeadlineCtx{left: 0}, 0},
		{"left 500µs", relativeDeadlineCtx{left: 500 * time.Microsecond}, 0},
		{"left 500ms", relativeDeadlineCtx{left: 500 * time.Millisecond}, 0},
		{"left 2s", relativeDeadlineCtx{left: 2 * time.Second}, 2100},
		{"left 599950ms slack over max", relativeDeadlineCtx{left: 599950 * time.Millisecond}, maxCallTimeoutMs},
		{"left 599900ms slack equals max", relativeDeadlineCtx{left: 599900 * time.Millisecond}, maxCallTimeoutMs},
		{"left 600000ms exact max", relativeDeadlineCtx{left: 600000 * time.Millisecond}, maxCallTimeoutMs},
		{"left 700000ms over max", relativeDeadlineCtx{left: 700000 * time.Millisecond}, maxCallTimeoutMs},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := remainingTimeoutMs(tc.ctx); got != tc.want {
				t.Fatalf("remainingTimeoutMs = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestR3InputBoundsBeforeEnvelope(t *testing.T) {
	longA := strings.Repeat("a", 2<<20)
	longB := strings.Repeat("b", 2<<20)
	longC := strings.Repeat("c", 2<<20)
	needles := []string{longA[:300], longB[:300], longC[:300]}

	checkEnvelope := func(t *testing.T, args map[string]any, wantServer, wantCommand string, wantErr ...string) string {
		t.Helper()
		m := budgetManager(t, &budgetUpstream{}, nil, 0)
		body, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal arguments: %v", err)
		}
		// Call the handler directly: the client's own JSON encoding of several
		// MiB is not under test here and races with the -race scanner budget.
		start := time.Now()
		res, callErr := m.invokeCommand(context.Background(), toolReq("invoke_command", string(body)))
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("2MiB envelope refusal took %s, want < 4s", wall)
		}
		if callErr != nil {
			t.Fatalf("invokeCommand: %v", callErr)
		}
		if res == nil || !res.IsError {
			t.Fatalf("want IsError envelope refusal, got %+v", res)
		}
		text := resultText(t, res)
		rawJSON, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal envelope result: %v", err)
		}
		for _, needle := range needles {
			if strings.Contains(text, needle) || strings.Contains(string(rawJSON), needle) {
				t.Fatalf("envelope result leaks long input (text=%d bytes, raw=%d bytes)", len(text), len(rawJSON))
			}
		}
		if len(text) >= 4096 {
			t.Fatalf("envelope refusal is %d bytes, want < 4096", len(text))
		}
		var env struct {
			OK      bool   `json:"ok"`
			Error   string `json:"error"`
			Server  string `json:"server"`
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatalf("envelope is not JSON: %v (%q)", err, text)
		}
		if env.OK {
			t.Fatalf("envelope ok = true, want false: %q", text)
		}
		if env.Server != wantServer || env.Command != wantCommand {
			t.Fatalf("envelope server/command = %q/%q, want %q/%q: %q", env.Server, env.Command, wantServer, wantCommand, text)
		}
		if !strings.Contains(env.Error, "слишком длинный") {
			t.Fatalf("envelope error %q must mention too-long input", env.Error)
		}
		for _, sub := range wantErr {
			if !strings.Contains(env.Error, sub) {
				t.Fatalf("envelope error %q must contain %q", env.Error, sub)
			}
		}
		return env.Error
	}

	t.Run("envelope long server before timeoutMs", func(t *testing.T) {
		errText := checkEnvelope(t, map[string]any{
			"server":       longA,
			"command_name": "echo",
			"parameters":   map[string]any{},
			"envelope":     true,
			"timeoutMs":    1,
		}, "<слишком длинный>", "echo", "server")
		if strings.Contains(errText, "timeoutMs") {
			t.Fatalf("guard after timeoutMs would reject by timeout, got %q", errText)
		}
	})

	t.Run("envelope long command_name", func(t *testing.T) {
		checkEnvelope(t, map[string]any{
			"server":       "alpha",
			"command_name": longB,
			"parameters":   map[string]any{},
			"envelope":     true,
		}, "alpha", "<слишком длинный>", "command_name")
	})

	t.Run("envelope both long", func(t *testing.T) {
		checkEnvelope(t, map[string]any{
			"server":       longA,
			"command_name": longB,
			"parameters":   map[string]any{},
			"envelope":     true,
		}, "<слишком длинный>", "<слишком длинный>", "server")
	})

	t.Run("envelope conflict branch with long command and command_name", func(t *testing.T) {
		errText := checkEnvelope(t, map[string]any{
			"server":       longA,
			"command":      longC,
			"command_name": longB,
			"parameters":   map[string]any{},
			"envelope":     true,
		}, "<слишком длинный>", "<слишком длинный>", "server")
		if strings.Contains(errText, "укажите") {
			t.Fatalf("guard after conflict branch would reject by conflict, got %q", errText)
		}
	})

	t.Run("envelope normal server with long command and command_name", func(t *testing.T) {
		checkEnvelope(t, map[string]any{
			"server":       "alpha",
			"command":      longC,
			"command_name": longB,
			"parameters":   map[string]any{},
			"envelope":     true,
		}, "alpha", "<слишком длинный>", "command_name")
	})

	t.Run("envelope long server before maxBytes", func(t *testing.T) {
		errText := checkEnvelope(t, map[string]any{
			"server":       longA,
			"command_name": "echo",
			"parameters":   map[string]any{},
			"envelope":     true,
			"maxBytes":     -1,
		}, "<слишком длинный>", "echo", "server")
		if strings.Contains(errText, "maxBytes") {
			t.Fatalf("guard after resolveMaxBytes would reject by maxBytes, got %q", errText)
		}
	})

	t.Run("invoke_many element both long", func(t *testing.T) {
		m := budgetManager(t, &budgetUpstream{}, nil, 0)
		dir, hist := attachStats(t, m)
		body, err := json.Marshal(map[string]any{
			"calls": []any{
				map[string]any{
					"server":       longA,
					"command_name": longB,
					"parameters":   map[string]any{},
				},
			},
		})
		if err != nil {
			t.Fatalf("marshal calls: %v", err)
		}
		start := time.Now()
		res, callErr := m.invokeMany(context.Background(), toolReq("invoke_many", string(body)))
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("invoke_many 2MiB element took %s, want < 4s", wall)
		}
		if callErr != nil {
			t.Fatalf("invokeMany: %v", callErr)
		}
		if res == nil || !res.IsError {
			t.Fatalf("all-failed invoke_many must be IsError: %+v", res)
		}
		text := resultText(t, res)
		rawJSON, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal invoke_many result: %v", err)
		}
		for _, needle := range needles {
			if strings.Contains(text, needle) || strings.Contains(string(rawJSON), needle) {
				t.Fatalf("invoke_many answer leaks long input (text=%d raw=%d)", len(text), len(rawJSON))
			}
		}
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK {
			t.Fatalf("answers = %+v, want one failed element", ans)
		}
		if !strings.Contains(ans[0].Error, "слишком длинный") || len(ans[0].Error) >= 512 {
			t.Fatalf("element error = %q, want short too-long refusal", ans[0].Error)
		}
		if ans[0].Server != "<слишком длинный>" || ans[0].CommandName != "<слишком длинный>" {
			t.Fatalf("answer fields = %+v, want both placeholders", ans[0])
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "<слишком длинный>" || got.Tool != "<слишком длинный>" || !strings.HasPrefix(got.Message, "invalid_args: ") || !strings.Contains(got.Message, "server") {
			t.Fatalf("record = %+v, want bounded server too-long refusal", got)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || !lines[0].Failed || lines[0].Server != "<слишком длинный>" || lines[0].Tool != "<слишком длинный>" || !strings.HasPrefix(lines[0].Err, "invalid_args: ") {
			t.Fatalf("raw = %+v, want one bounded server too-long refusal", lines)
		}
	})
}

func TestR3InputBoundsNonEnvelope(t *testing.T) {
	t.Run("invoke_command long command_name", func(t *testing.T) {
		m := budgetManager(t, &budgetUpstream{}, nil, 0)
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		huge := strings.Repeat("b", 2<<20)
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server":       "alpha",
			"command_name": huge,
			"parameters":   map[string]any{},
		})
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("2MiB command_name refusal took %s, want < 4s", wall)
		}
		text := assertSingleRefusal(t, m, hist, dir, res, "invalid_args: ", "mcprig", "invoke_command", "слишком длинный", "command_name")
		if strings.Contains(text, strings.Repeat("b", 300)) {
			t.Fatalf("refusal text echoes long command_name: len=%d", len(text))
		}
	})

	t.Run("invoke_many long server element with good echo", func(t *testing.T) {
		m := fanManager(t, newFanTracker(), nil, "a")
		dir, hist := attachStats(t, m)
		cs := clientFor(t, m.Server())
		huge := strings.Repeat("a", 2<<20)
		start := time.Now()
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{
				map[string]any{
					"server":       huge,
					"command_name": "echo",
					"parameters":   map[string]any{},
				},
				echoCall("a", "ok", 0),
			},
		})
		if wall := time.Since(start); wall >= 4*time.Second {
			t.Fatalf("invoke_many long server element took %s, want < 4s", wall)
		}
		if res.IsError {
			t.Fatalf("partial batch must not be IsError: %s", resultText(t, res))
		}
		text := resultText(t, res)
		rawJSON, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal result: %v", err)
		}
		if needle := strings.Repeat("a", 300); strings.Contains(text, needle) || strings.Contains(string(rawJSON), needle) {
			t.Fatalf("invoke_many answer leaks long server (text=%d raw=%d)", len(text), len(rawJSON))
		}
		ans := manyAnswers(t, res)
		if len(ans) != 2 {
			t.Fatalf("answers = %d, want 2: %+v", len(ans), ans)
		}
		if ans[0].OK || ans[0].Error == "" || len(ans[0].Error) >= 512 || !strings.Contains(ans[0].Error, "слишком длинный") || ans[0].Server != "<слишком длинный>" {
			t.Fatalf("ans[0] = %+v, want short failed too-long refusal", ans[0])
		}
		if !ans[1].OK || ans[1].Error != "" {
			t.Fatalf("ans[1] = %+v, want success", ans[1])
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 2 {
			t.Fatalf("tail = %d, want 2 (refusal + success): %+v", len(snap.Tail), snap.Tail)
		}
		var sawRefusal, sawSuccess bool
		for _, got := range snap.Tail {
			switch {
			case got.Failed && got.Server == "<слишком длинный>" && got.Tool == "echo" && strings.HasPrefix(got.Message, "invalid_args: "):
				sawRefusal = true
			case !got.Failed && got.Server == "a" && got.Tool == "echo":
				sawSuccess = true
			default:
				t.Fatalf("unexpected tail record %+v", got)
			}
		}
		if !sawRefusal || !sawSuccess {
			t.Fatalf("tail = %+v, want one refusal and one success", snap.Tail)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 2 {
			t.Fatalf("raw lines = %d, want 2: %+v", len(lines), lines)
		}
		sawRefusal, sawSuccess = false, false
		for _, line := range lines {
			switch {
			case line.Failed && line.Server == "<слишком длинный>" && line.Tool == "echo" && strings.HasPrefix(line.Err, "invalid_args: "):
				sawRefusal = true
			case !line.Failed && line.Server == "a" && line.Tool == "echo":
				sawSuccess = true
			default:
				t.Fatalf("unexpected raw line %+v", line)
			}
		}
		if !sawRefusal || !sawSuccess {
			t.Fatalf("raw = %+v, want one refusal and one success", lines)
		}
		raw := readAllRawBytes(t, dir)
		if strings.Contains(raw, strings.Repeat("a", 300)) {
			t.Fatal("raw history leaks long server string")
		}
	})
}

func TestR3NestedTimeoutCap(t *testing.T) {
	const outerTimeout = 600000
	type capCapture struct {
		ms int64
		at time.Time
	}
	captured := make(chan capCapture, 1)
	set := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	set.AddTool(&mcp.Tool{
		Name: "list_servers",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string"},
			"probe":  map[string]any{"type": "boolean"},
		}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: `{"servers":[{"name":"lemonade","enabled":true,"healthy":true,"state":"ready","type":"stdio"}]}`,
		}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		InputSchema: objectSchema(map[string]any{}),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			TimeoutMs int `json:"timeoutMs"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		captured <- capCapture{ms: int64(in.TimeoutMs), at: time.Now()}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return slowConnect(set, nil, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server":       "infra/lemonade",
		"command_name": "echo",
		"parameters":   map[string]any{},
		"timeoutMs":    outerTimeout,
	})
	wall := time.Since(start)
	if wall >= 5*time.Second {
		t.Fatalf("nested cap call took %s, want < 5s", wall)
	}
	if res.IsError {
		t.Fatalf("nested call failed: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "ok") {
		t.Fatalf("nested result = %q, want ok", text)
	}
	var cap capCapture
	select {
	case cap = <-captured:
	default:
		t.Fatal("nested invoke_command was not called")
	}
	if prep := cap.at.Sub(start); prep >= 100*time.Millisecond {
		t.Fatalf("nested timeout cap prep took %s, want < 100ms", prep)
	}
	if cap.ms != int64(maxCallTimeoutMs) {
		t.Fatalf("nested timeoutMs = %d, want capped %d", cap.ms, maxCallTimeoutMs)
	}
}

// R4 limits after Stats.Record/History.Record: cleanMessage/cleanErrText cap the
// stored text and mark the cut with an ellipsis.
const (
	r4TailMessageMax = stats.MaxMessageBytes + len("…")
	r4RawErrMax      = 300 + len("…")
)

const r3ManySecretServers = 3000

// r3ManySecretManager builds a set with thousands of servers carrying sixteen
// secret values each (48000 values): a 2MiB label or refusal message must be
// bounded before ScrubSecrets scans every secret, otherwise the refusal takes
// seconds, while the bounded 8 KiB scan stays well under 4s.
func r3ManySecretManager(t *testing.T, alpha *config.Server) *Manager {
	t.Helper()
	envs := []struct{ name, prefix string }{
		{"API_TOKEN", "tok"}, {"PASSWORD", "pwd"}, {"SECRET", "sec"}, {"ACCESS_KEY", "akey"},
		{"PRIVATE_KEY", "pkey"}, {"PASSWD", "pass"}, {"APIKEY", "akey2"}, {"PASSPHRASE", "phrase"},
		{"DATABASE_PASSWORD", "dbpwd"}, {"SESSION_SECRET", "sess"}, {"OAUTH_TOKEN", "otok"}, {"SIGNING_KEY", "skey"},
		{"CLIENT_SECRET", "csec"}, {"REFRESH_TOKEN", "rtok"}, {"ACCESS_PASSWORD", "apass"}, {"HMAC_KEY", "hmac"},
	}
	servers := make([]*config.Server, 0, r3ManySecretServers+1)
	servers = append(servers, alpha)
	for i := 0; i < r3ManySecretServers; i++ {
		srv := stdio(fmt.Sprintf("bg-%04d", i))
		srv.Env = make(map[string]string, len(envs))
		for _, env := range envs {
			srv.Env[env.name] = fmt.Sprintf("%s-%05d-%s", env.prefix, i, strings.Repeat("k", 20))
		}
		servers = append(servers, srv)
	}
	return New(&config.Config{Servers: servers}, "test", nil)
}

func TestR3RefusalRecordBounds(t *testing.T) {
	t.Run("2MiB client label with many secrets", func(t *testing.T) {
		secret := "cl-" + "9f8e7d6c5b4a"
		alpha := stdio("alpha")
		alpha.Env = map[string]string{"API_TOKEN": secret}
		m := r3ManySecretManager(t, alpha)
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		body, err := json.Marshal(map[string]any{
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{},
			"bogus":        1,
		})
		if err != nil {
			t.Fatalf("marshal arguments: %v", err)
		}
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
			Name:      "invoke_command",
			Arguments: body,
			Meta: mcp.Meta{
				mcp.MetaKeyClientInfo: map[string]any{"name": "cl-" + secret + strings.Repeat("z", 2<<20), "version": "1"},
			},
		}}
		start := time.Now()
		res, callErr := m.invokeCommand(context.Background(), req)
		wall := time.Since(start)
		t.Logf("R4 fixed wall 2MiB client label: %s", wall)
		if wall >= 4*time.Second {
			t.Fatalf("2MiB label refusal took %s, want < 4s", wall)
		}
		if callErr != nil {
			t.Fatalf("invokeCommand: %v", callErr)
		}
		if !res.IsError {
			t.Fatalf("strict_args: want IsError")
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "strict_args: ") {
			t.Fatalf("record = %+v, want mcprig/invoke_command strict_args", got)
		}
		if len(got.Client) > stats.MaxLabelBytes {
			t.Fatalf("tail client length = %d, want <= %d", len(got.Client), stats.MaxLabelBytes)
		}
		assertCleanLabel(t, "tail client", got.Client)
		if strings.Contains(got.Client, secret) || !strings.Contains(got.Client, "***") {
			t.Fatalf("tail client = %q, want masked secret", got.Client)
		}
		assertNoSecretPrefix(t, "tail client", got.Client, secret)
		snapJSON, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal snapshot: %v", err)
		}
		assertNoSecretPrefixInJSON(t, "tail snapshot", snapJSON, secret)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 {
			t.Fatalf("raw lines = %d, want 1: %+v", len(lines), lines)
		}
		if len(lines[0].Client) > stats.MaxLabelBytes {
			t.Fatalf("raw client length = %d, want <= %d", len(lines[0].Client), stats.MaxLabelBytes)
		}
		assertCleanLabel(t, "raw client", lines[0].Client)
		if strings.Contains(lines[0].Client, secret) || !strings.Contains(lines[0].Client, "***") {
			t.Fatalf("raw client = %q, want masked secret", lines[0].Client)
		}
		assertNoSecretPrefix(t, "raw client", lines[0].Client, secret)
		raw := readAllRawBytes(t, dir)
		if strings.Contains(raw, secret) {
			t.Fatalf("raw history leaks the client label secret")
		}
		assertNoSecretPrefixInJSONLines(t, "raw history", raw, secret)
	})

	t.Run("2MiB strict_args key with many secrets", func(t *testing.T) {
		m := r3ManySecretManager(t, stdio("alpha"))
		dir, hist := attachStats(t, m)
		t.Cleanup(func() { _ = m.Close() })
		hugeKey := strings.Repeat("q", 2<<20)
		body, err := json.Marshal(map[string]any{
			hugeKey:        1,
			"server":       "alpha",
			"command_name": "echo",
			"parameters":   map[string]any{},
		})
		if err != nil {
			t.Fatalf("marshal arguments: %v", err)
		}
		// Hand the handler the raw request directly: the client's 2MiB error
		// response round trip is not what the record bound is about.
		start := time.Now()
		res, callErr := m.invokeCommand(context.Background(), toolReq("invoke_command", string(body)))
		wall := time.Since(start)
		t.Logf("R4 fixed wall 2MiB strict_args key: %s", wall)
		if wall >= 4*time.Second {
			t.Fatalf("2MiB strict_args key refusal took %s, want < 4s", wall)
		}
		if callErr != nil {
			t.Fatalf("invokeCommand: %v", callErr)
		}
		if !res.IsError {
			t.Fatalf("strict_args: want IsError")
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != 1 {
			t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
		}
		got := snap.Tail[0]
		if !got.Failed || got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "strict_args: ") {
			t.Fatalf("record = %+v, want mcprig/invoke_command strict_args", got)
		}
		// Stats.Record keeps at most MaxMessageBytes plus the ellipsis; the
		// 2MiB key must not survive in the stored field.
		if len(got.Message) > r4TailMessageMax || !strings.HasSuffix(got.Message, "…") || strings.Contains(got.Message, "допустимые") || strings.Contains(got.Message, strings.Repeat("q", 600)) {
			t.Fatalf("tail message len=%d suffix=%q must be bounded with ellipsis and no long key", len(got.Message), got.Message[len(got.Message)-min(len(got.Message), 5):])
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != 1 || !lines[0].Failed || lines[0].Server != "mcprig" || lines[0].Tool != "invoke_command" || !strings.HasPrefix(lines[0].Err, "strict_args: ") {
			t.Fatalf("raw = %+v, want one strict_args refusal", lines)
		}
		if len(lines[0].Err) > r4RawErrMax || !strings.HasSuffix(lines[0].Err, "…") || strings.Contains(lines[0].Err, "допустимые") || strings.Contains(lines[0].Err, strings.Repeat("q", 600)) {
			t.Fatalf("raw refusal length = %d, want <= %d with ellipsis and no long key", len(lines[0].Err), r4RawErrMax)
		}
		raw := readAllRawBytes(t, dir)
		if strings.Contains(raw, strings.Repeat("q", 600)) {
			t.Fatalf("raw history echoes the long extra key")
		}
	})
}

// TestR3RefusalLabelsR4 exercises R4 label handling through the real local
// refusal path: strict_args extra key, label in _meta.clientInfo.name. The
// label must be cut before scrubbing only at the scan limit, then scrubbed,
// then CleanLabel'ed: no partial secret may survive the 64 byte cut.
func TestR3RefusalLabelsR4(t *testing.T) {
	secret32 := "s3cr3t-" + "0123456789abcdefghijklmno"
	if len(secret32) != 32 {
		t.Fatalf("test secret length = %d, want 32", len(secret32))
	}
	multiline := "line1\nline2-" + strings.Repeat("t", 10)
	if len(multiline) < 8 || len("line1") < minPartialSecretPrefix {
		t.Fatalf("multiline test secret = %q, want >=8 bytes and >=%d bytes before newline", multiline, minPartialSecretPrefix)
	}
	cases := []struct {
		name   string
		label  string
		secret string
	}{
		{"secret at offset 40", strings.Repeat("a", 40) + secret32 + "tail", secret32},
		{"secret at offset 60 crossing 64", strings.Repeat("a", 60) + secret32, secret32},
		{"multiline secret", "pre-" + strings.Repeat("a", 30) + multiline, multiline},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alpha := stdio("alpha")
			alpha.Env = map[string]string{"API_TOKEN": tc.secret}
			m := New(&config.Config{Servers: []*config.Server{alpha}}, "test", nil)
			dir, hist := attachStats(t, m)
			t.Cleanup(func() { _ = m.Close() })
			body, err := json.Marshal(map[string]any{
				"server":       "alpha",
				"command_name": "echo",
				"parameters":   map[string]any{},
				"bogus":        1,
			})
			if err != nil {
				t.Fatalf("marshal arguments: %v", err)
			}
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name:      "invoke_command",
				Arguments: body,
				Meta: mcp.Meta{
					mcp.MetaKeyClientInfo: map[string]any{"name": tc.label},
				},
			}}
			start := time.Now()
			res, callErr := m.invokeCommand(context.Background(), req)
			wall := time.Since(start)
			t.Logf("R4 label %q wall: %s", tc.name, wall)
			if wall >= 4*time.Second {
				t.Fatalf("label refusal took %s, want < 4s", wall)
			}
			if callErr != nil {
				t.Fatalf("invokeCommand: %v", callErr)
			}
			if res == nil || !res.IsError {
				t.Fatalf("strict_args: want IsError, got %+v", res)
			}
			snap := m.Stats.Snapshot()
			if len(snap.Tail) != 1 {
				t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
			}
			got := snap.Tail[0]
			if !got.Failed || got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "strict_args: ") {
				t.Fatalf("record = %+v, want mcprig/invoke_command strict_args", got)
			}
			if len(got.Client) > stats.MaxLabelBytes || !utf8.ValidString(got.Client) {
				t.Fatalf("tail client = %q len=%d valid=%v, want <=%d valid UTF-8", got.Client, len(got.Client), utf8.ValidString(got.Client), stats.MaxLabelBytes)
			}
			assertCleanLabel(t, "tail client", got.Client)
			if !strings.Contains(got.Client, "***") {
				t.Fatalf("tail client = %q, want scrubbed secret mask", got.Client)
			}
			assertNoSecretPrefix(t, "tail client", got.Client, tc.secret)
			snapJSON, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("marshal snapshot: %v", err)
			}
			assertNoSecretPrefixInJSON(t, "tail snapshot", snapJSON, tc.secret)

			closeHistory(t, hist)
			lines := assertRawLinesBounded(t, dir)
			if len(lines) != 1 || !lines[0].Failed || lines[0].Server != "mcprig" || lines[0].Tool != "invoke_command" || !strings.HasPrefix(lines[0].Err, "strict_args: ") {
				t.Fatalf("raw = %+v, want one strict_args refusal", lines)
			}
			if len(lines[0].Client) > stats.MaxLabelBytes || !utf8.ValidString(lines[0].Client) {
				t.Fatalf("raw client = %q len=%d valid=%v, want <=%d valid UTF-8", lines[0].Client, len(lines[0].Client), utf8.ValidString(lines[0].Client), stats.MaxLabelBytes)
			}
			assertCleanLabel(t, "raw client", lines[0].Client)
			if !strings.Contains(lines[0].Client, "***") {
				t.Fatalf("raw client = %q, want scrubbed secret mask", lines[0].Client)
			}
			assertNoSecretPrefix(t, "raw client", lines[0].Client, tc.secret)
			raw := readAllRawBytes(t, dir)
			assertNoSecretPrefixInJSONLines(t, "raw history", raw, tc.secret)
		})
	}
}

func TestR3RefusalMsgPartialSecret(t *testing.T) {
	secret := "sk-" + strings.Repeat("Z", 12000)
	alpha := stdio("alpha")
	alpha.Env = map[string]string{"API_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{alpha}}, "test", nil)
	dir, hist := attachStats(t, m)
	t.Cleanup(func() { _ = m.Close() })
	// Only the first 9000 bytes of the 12003-byte secret are in the message:
	// no full secret to scrub, and the cut at 8189 lands inside the secret.
	msg := strings.Repeat("a", 100) + secret[:9000] + strings.Repeat("q", 2<<20)
	start := time.Now()
	m.recordLocalRefusal(context.Background(), "client", "mcprig", "invoke_command", start, "strict_args", errors.New(msg))
	wall := time.Since(start)
	t.Logf("R4 fixed wall partial-secret 2MiB message: %s", wall)
	if wall >= 4*time.Second {
		t.Fatalf("partial-secret 2MiB refusal took %s, want < 4s", wall)
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) != 1 {
		t.Fatalf("tail = %d, want 1: %+v", len(snap.Tail), snap.Tail)
	}
	got := snap.Tail[0]
	if !got.Failed || got.Server != "mcprig" || got.Tool != "invoke_command" || !strings.HasPrefix(got.Message, "strict_args: ") {
		t.Fatalf("record = %+v, want mcprig/invoke_command strict_args", got)
	}
	if len(got.Message) > r4TailMessageMax || !strings.HasSuffix(got.Message, "…") || !utf8.ValidString(got.Message) {
		t.Fatalf("tail message len=%d suffix=%q valid=%v, want <=%d with ellipsis and valid UTF-8", len(got.Message), got.Message[len(got.Message)-min(len(got.Message), 5):], utf8.ValidString(got.Message), r4TailMessageMax)
	}
	assertNoSecretPrefix(t, "tail message", got.Message, secret)
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	assertNoSecretPrefixInJSON(t, "tail snapshot", snapJSON, secret)

	closeHistory(t, hist)
	lines := assertRawLinesBounded(t, dir)
	if len(lines) != 1 || !lines[0].Failed || lines[0].Server != "mcprig" || lines[0].Tool != "invoke_command" || !strings.HasPrefix(lines[0].Err, "strict_args: ") {
		t.Fatalf("raw = %+v, want one strict_args refusal", lines)
	}
	if len(lines[0].Err) > r4RawErrMax || !strings.HasSuffix(lines[0].Err, "…") || !utf8.ValidString(lines[0].Err) {
		t.Fatalf("raw err len=%d suffix=%q valid=%v, want <=%d with ellipsis and valid UTF-8", len(lines[0].Err), lines[0].Err[len(lines[0].Err)-min(len(lines[0].Err), 5):], utf8.ValidString(lines[0].Err), r4RawErrMax)
	}
	assertNoSecretPrefix(t, "raw err", lines[0].Err, secret)
	raw := readAllRawBytes(t, dir)
	assertNoSecretPrefixInJSONLines(t, "raw history", raw, secret)
}

func newR3SlotHeldManager(t *testing.T) (*Manager, *responseHold, chan struct{}) {
	t.Helper()
	hold := newResponseHold()
	entered := make(chan struct{}, maxPerServer)
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "echo",
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			entered <- struct{}{}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "held"}}}, nil
		})
		return slowConnect(s, hold, slowMethod("tools/call", "echo"))
	}
	t.Cleanup(func() {
		hold.releaseNow()
		_ = m.Close()
	})
	return m, hold, entered
}

// newR3NestedSlotHeldManager returns a set whose nested invoke_command blocks
// until release, so all maxPerServer root slots ("infra") can be held.
func newR3NestedSlotHeldManager(t *testing.T) (*Manager, chan struct{}, func()) {
	t.Helper()
	entered := make(chan struct{}, maxPerServer)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseNow := func() { releaseOnce.Do(func() { close(release) }) }
	set := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	set.AddTool(&mcp.Tool{
		Name: "list_servers",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string"},
			"probe":  map[string]any{"type": "boolean"},
		}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: `{"servers":[{"name":"lemonade","enabled":true,"healthy":true,"state":"ready","type":"stdio"}]}`,
		}}}, nil
	})
	set.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		InputSchema: objectSchema(map[string]any{}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "held"}}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return slowConnect(set, nil, nil)
	}
	t.Cleanup(func() {
		releaseNow()
		_ = m.Close()
	})
	return m, entered, releaseNow
}

func fillR3Slots(t *testing.T, m *Manager, entered <-chan struct{}) (*sync.WaitGroup, chan error) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan error, maxPerServer)
	for i := 0; i < maxPerServer; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"alpha","command_name":"echo","parameters":{"text":"hold"},"timeoutMs":60000}`))
			if err == nil && (res == nil || res.IsError) {
				err = fmt.Errorf("held call failed: %+v", res)
			}
			errs <- err
		}()
	}
	for i := 0; i < maxPerServer; i++ {
		select {
		case <-entered:
		case err := <-errs:
			t.Fatalf("held call %d finished before slots full: %v", i, err)
		case <-time.After(15 * time.Second):
			t.Fatalf("held call %d never reached upstream", i)
		}
	}
	return &wg, errs
}

func releaseR3Slots(t *testing.T, hold *responseHold, wg *sync.WaitGroup, errs <-chan error) {
	t.Helper()
	hold.releaseNow()
	for i := 0; i < maxPerServer; i++ {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("held call error after release: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("held call did not finish after release")
		}
	}
	wg.Wait()
}

func TestR3SlotWaitCancelNotRecorded(t *testing.T) {
	type outcome struct {
		res  *mcp.CallToolResult
		err  error
		wall time.Duration
	}
	runQueued := func(t *testing.T, call func(context.Context) (*mcp.CallToolResult, error)) (*mcp.CallToolResult, time.Duration) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := make(chan outcome, 1)
		go func() {
			start := time.Now()
			res, err := call(ctx)
			ch <- outcome{res: res, err: err, wall: time.Since(start)}
		}()
		select {
		case out := <-ch:
			t.Fatalf("queued call returned before cancel: %+v", out)
		case <-time.After(150 * time.Millisecond):
		}
		cancelStart := time.Now()
		cancel()
		var out outcome
		select {
		case out = <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("canceled queued call did not return in 2s")
		}
		if out.err != nil {
			t.Fatalf("canceled queued call error: %v", out.err)
		}
		if cancelReturn := time.Since(cancelStart); cancelReturn >= 2*time.Second {
			t.Fatalf("cancel return took %s, want < 2s", cancelReturn)
		}
		if out.res == nil || !out.res.IsError {
			t.Fatalf("canceled queued result = %+v, want IsError", out.res)
		}
		return out.res, out.wall
	}

	t.Run("invoke_command", func(t *testing.T) {
		m, hold, entered := newR3SlotHeldManager(t)
		dir, hist := attachStats(t, m)
		wg, errs := fillR3Slots(t, m, entered)
		res, _ := runQueued(t, func(ctx context.Context) (*mcp.CallToolResult, error) {
			return m.invokeCommand(ctx, toolReq("invoke_command", `{"server":"alpha","command_name":"echo","parameters":{"text":"blocked"},"timeoutMs":60000}`))
		})
		text := resultText(t, res)
		if !strings.Contains(text, "context canceled") {
			t.Fatalf("canceled queued text = %q, want context canceled", text)
		}
		if strings.Contains(text, "слот") || strings.Contains(text, "slot_timeout") {
			t.Fatalf("client cancellation must not be reported as slot timeout: %q", text)
		}
		if snap := m.Stats.Snapshot(); len(snap.Tail) != 0 || len(snap.Counters) != 0 {
			t.Fatalf("queued cancellation recorded stats: tail=%+v counters=%+v", snap.Tail, snap.Counters)
		}
		releaseR3Slots(t, hold, wg, errs)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != maxPerServer {
			t.Fatalf("raw lines = %d, want %d held successes: %+v", len(lines), maxPerServer, lines)
		}
		for i, line := range lines {
			if line.Failed || line.Server != "alpha" || line.Tool != "echo" {
				t.Fatalf("raw[%d] = %+v, want successful held call", i, line)
			}
		}
	})

	t.Run("invoke_many", func(t *testing.T) {
		m, hold, entered := newR3SlotHeldManager(t)
		dir, hist := attachStats(t, m)
		wg, errs := fillR3Slots(t, m, entered)
		res, _ := runQueued(t, func(ctx context.Context) (*mcp.CallToolResult, error) {
			return m.invokeMany(ctx, toolReq("invoke_many", `{"calls":[{"server":"alpha","command_name":"echo","parameters":{"text":"blocked"},"timeoutMs":60000}]}`))
		})
		ans := manyAnswers(t, res)
		if len(ans) != 1 || ans[0].OK || !strings.Contains(ans[0].Error, "context canceled") {
			t.Fatalf("answers = %+v, want one canceled element", ans)
		}
		if strings.Contains(ans[0].Error, "слот") || strings.Contains(ans[0].Error, "slot_timeout") {
			t.Fatalf("client cancellation must not be reported as slot timeout: %+v", ans[0])
		}
		if snap := m.Stats.Snapshot(); len(snap.Tail) != 0 || len(snap.Counters) != 0 {
			t.Fatalf("queued cancellation recorded stats: tail=%+v counters=%+v", snap.Tail, snap.Counters)
		}
		releaseR3Slots(t, hold, wg, errs)
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != maxPerServer {
			t.Fatalf("raw lines = %d, want %d held successes: %+v", len(lines), maxPerServer, lines)
		}
		for i, line := range lines {
			if line.Failed || line.Server != "alpha" || line.Tool != "echo" {
				t.Fatalf("raw[%d] = %+v, want successful held call", i, line)
			}
		}
	})

	t.Run("nested slot wait cancel", func(t *testing.T) {
		m, entered, release := newR3NestedSlotHeldManager(t)
		dir, hist := attachStats(t, m)
		var wg sync.WaitGroup
		errs := make(chan error, maxPerServer)
		for i := 0; i < maxPerServer; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"infra/lemonade","command_name":"echo","parameters":{"text":"hold"},"timeoutMs":60000}`))
				if err == nil && (res == nil || res.IsError) {
					err = fmt.Errorf("held nested call failed: %+v", res)
				}
				errs <- err
			}()
		}
		for i := 0; i < maxPerServer; i++ {
			select {
			case <-entered:
			case err := <-errs:
				t.Fatalf("held nested call %d finished before slots full: %v", i, err)
			case <-time.After(15 * time.Second):
				t.Fatalf("held nested call %d never reached invoke_command", i)
			}
		}
		res, _ := runQueued(t, func(ctx context.Context) (*mcp.CallToolResult, error) {
			return m.invokeCommand(ctx, toolReq("invoke_command", `{"server":"infra/lemonade","command_name":"echo","parameters":{"text":"blocked"},"timeoutMs":60000}`))
		})
		text := resultText(t, res)
		if !strings.Contains(text, "context canceled") {
			t.Fatalf("canceled queued nested text = %q, want context canceled", text)
		}
		if strings.Contains(text, "слот") || strings.Contains(text, "slot_timeout") {
			t.Fatalf("client cancellation must not be reported as slot timeout: %q", text)
		}
		if snap := m.Stats.Snapshot(); len(snap.Tail) != 0 || len(snap.Counters) != 0 {
			t.Fatalf("queued cancellation recorded stats: tail=%+v counters=%+v", snap.Tail, snap.Counters)
		}
		if raw := readAllRawBytes(t, dir); raw != "" {
			t.Fatalf("queued cancellation recorded raw before release: %q", raw)
		}
		release()
		for i := 0; i < maxPerServer; i++ {
			select {
			case err := <-errs:
				if err != nil {
					t.Fatalf("held nested call error after release: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("held nested call did not finish after release")
			}
		}
		wg.Wait()
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != maxPerServer {
			t.Fatalf("tail = %d, want %d held nested successes: %+v", len(snap.Tail), maxPerServer, snap.Tail)
		}
		closeHistory(t, hist)
		lines := assertRawLinesBounded(t, dir)
		if len(lines) != maxPerServer {
			t.Fatalf("raw lines = %d, want %d held nested successes: %+v", len(lines), maxPerServer, lines)
		}
		for i, line := range lines {
			if line.Failed || line.Server != "infra/lemonade" || line.Tool != "echo" {
				t.Fatalf("raw[%d] = %+v, want successful held nested call", i, line)
			}
		}
	})
}

func TestR3InvokeManyElementStart(t *testing.T) {
	// The first Deadline lookup sleeps 250ms before invokeMany launches its
	// element goroutines: per-element timing stays small, while a start
	// captured once at the batch entry would include the delay and fail < 150ms.
	m := fanManager(t, newFanTracker(), &config.Config{RequestTimeout: 5000}, "a")
	dir, hist := attachStats(t, m)
	body, err := json.Marshal(map[string]any{"calls": []any{
		echoCall("a", "slow", 300),
		map[string]any{"server": "nope", "command_name": "echo", "parameters": map[string]any{}},
	}})
	if err != nil {
		t.Fatalf("marshal calls: %v", err)
	}
	ctx := &slowDeadlineCtx{bg: context.Background(), delay: 250 * time.Millisecond}
	res, err := m.invokeMany(ctx, toolReq("invoke_many", string(body)))
	if err != nil {
		t.Fatalf("invokeMany: %v", err)
	}
	if res == nil || res.IsError {
		t.Fatalf("partial batch must not be IsError: %+v", res)
	}
	ans := manyAnswers(t, res)
	if len(ans) != 2 {
		t.Fatalf("answers = %d, want 2: %+v", len(ans), ans)
	}
	var slowAns, unknownAns *manyAnswer
	for i := range ans {
		switch ans[i].Server {
		case "a":
			slowAns = &ans[i]
		case "nope":
			unknownAns = &ans[i]
		}
	}
	if slowAns == nil || !slowAns.OK || slowAns.Error != "" {
		t.Fatalf("slow answer = %+v, want success", slowAns)
	}
	if unknownAns == nil || unknownAns.OK || !strings.Contains(unknownAns.Error, "неизвестный сервер") {
		t.Fatalf("unknown answer = %+v, want unknown_server failure", unknownAns)
	}
	if unknownAns.MS >= 150 {
		t.Fatalf("unknown element ms = %d, want < 150 (must start from element start, not batch start)", unknownAns.MS)
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) != 2 {
		t.Fatalf("tail = %d, want 2: %+v", len(snap.Tail), snap.Tail)
	}
	var unknownRec, slowRec *stats.Call
	for i := range snap.Tail {
		switch snap.Tail[i].Server {
		case "nope":
			unknownRec = &snap.Tail[i]
		case "a":
			slowRec = &snap.Tail[i]
		}
	}
	if unknownRec == nil || !unknownRec.Failed || !strings.HasPrefix(unknownRec.Message, "unknown_server: ") || unknownRec.Millis >= 150 {
		t.Fatalf("unknown record = %+v, want unknown_server failure with ms < 150", unknownRec)
	}
	if slowRec == nil || slowRec.Failed || slowRec.Millis < 250 {
		t.Fatalf("slow record = %+v, want slow success (ms >= 250)", slowRec)
	}
	closeHistory(t, hist)
	lines := assertRawLinesBounded(t, dir)
	if len(lines) != 2 {
		t.Fatalf("raw lines = %d, want 2: %+v", len(lines), lines)
	}
	var sawUnknown, sawSlow bool
	for _, line := range lines {
		switch line.Server {
		case "nope":
			if !line.Failed || !strings.HasPrefix(line.Err, "unknown_server: ") || line.MS >= 150 {
				t.Fatalf("unknown raw line = %+v, want unknown_server ms < 150", line)
			}
			sawUnknown = true
		case "a":
			if line.Failed || line.MS < 250 {
				t.Fatalf("slow raw line = %+v, want slow success ms >= 250", line)
			}
			sawSlow = true
		}
	}
	if !sawUnknown || !sawSlow {
		t.Fatalf("raw = %+v, want unknown and slow lines", lines)
	}
}
