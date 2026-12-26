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

// waitHeldCall runs invoke_command while the upstream reply is withheld. The
// call must return while the reply is still held; a client that waits for the
// reply fails instead of hanging on release.
func waitHeldCall(t *testing.T, hold *responseHold, cs *mcp.ClientSession, args map[string]any) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	type outcome struct {
		res  *mcp.CallToolResult
		err  error
		wall time.Duration
	}
	ch := make(chan outcome, 1)
	go func() {
		start := time.Now()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "invoke_command", Arguments: args})
		ch <- outcome{res: res, err: err, wall: time.Since(start)}
	}()
	select {
	case <-hold.held:
	case out := <-ch:
		t.Fatalf("call returned before the slow reply was withheld: res=%+v err=%v", out.res, out.err)
	case <-time.After(5 * time.Second):
		hold.releaseNow()
		t.Fatal("the slow reply was never reached")
	}
	select {
	case out := <-ch:
		if out.err != nil {
			t.Fatalf("invoke_command: %v", out.err)
		}
		return out.res, out.wall
	case <-time.After(5 * time.Second):
		hold.releaseNow()
		t.Fatal("invoke_command waited while the slow reply was withheld: budget not enforced")
		return nil, 0
	}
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
	const budget = 200
	for _, env := range []bool{false, true} {
		t.Run(fmt.Sprintf("requestTimeout/envelope=%v", env), func(t *testing.T) {
			hold := newResponseHold()
			defer hold.releaseNow()
			u := &budgetUpstream{}
			m := budgetManager(t, u, hold, budget)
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
			if wall >= 2*time.Second {
				t.Fatalf("client waited %s, budget %dms did not bound catalog read", wall, budget)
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
				if out.OK || !strings.Contains(out.Error, "таймаут") || !strings.Contains(out.Error, fmt.Sprint(budget)) {
					t.Fatalf("envelope timeout text = %+v, want ok:false and budget in error", out)
				}
			} else if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budget)) {
				t.Fatalf("timeout text %q must name the budget %d", text, budget)
			}
			if got := u.calls.Load(); got != 0 {
				t.Fatalf("upstream tools/call ran %d times before catalog timeout", got)
			}
		})
	}

	t.Run("explicit timeoutMs", func(t *testing.T) {
		const explicit = 1000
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
		if wall >= 2500*time.Millisecond {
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
			RequestTimeout: budget,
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
		})
		if wall >= 2*time.Second {
			t.Fatalf("nested call waited %s, budget %dms did not bound describe_commands", wall, budget)
		}
		if !res.IsError {
			t.Fatalf("want IsError on nested describe timeout, got %+v", res)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "таймаут") || !strings.Contains(text, fmt.Sprint(budget)) || !strings.Contains(text, "infra/lemonade/echo") {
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
	})

	t.Run("raw ms reflects preparation wall", func(t *testing.T) {
		hold := newResponseHold()
		defer hold.releaseNow()
		u := &budgetUpstream{}
		m := budgetManager(t, u, hold, budget)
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
	var wants []wantRecord
	checkLatest := func(t *testing.T, res *mcp.CallToolResult, want wantRecord) {
		t.Helper()
		wants = append(wants, want)
		snap := m.Stats.Snapshot()
		if len(snap.Tail) != len(wants) {
			t.Fatalf("after call %d: tail len %d, want %d (duplicate or missing record)", len(wants), len(snap.Tail), len(wants))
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

	for _, env := range []bool{false, true} {
		mode := fmt.Sprintf("envelope=%v", env)
		t.Run(mode, func(t *testing.T) {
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
	if len(lines) != len(wants) {
		t.Fatalf("raw lines = %d, want %d", len(lines), len(wants))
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
		if len(snap.Counters) > stats.MaxCounters {
			t.Fatalf("counters %d > MaxCounters %d", len(snap.Counters), stats.MaxCounters)
		}
		var calls int64
		for _, c := range snap.Counters {
			calls += c.Calls
			if len(c.Tool) > stats.MaxLabelBytes {
				t.Fatalf("tool label %q length %d > MaxLabelBytes %d", c.Tool, len(c.Tool), stats.MaxLabelBytes)
			}
		}
		if calls != 50 {
			t.Fatalf("counted refusal calls = %d, want 50", calls)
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
		if len(snap.Counters) > stats.MaxCounters {
			t.Fatalf("counters %d > MaxCounters %d", len(snap.Counters), stats.MaxCounters)
		}
		other := false
		for _, c := range snap.Counters {
			if c.Client == stats.OtherLabel && c.Server == stats.OtherLabel && c.Tool == stats.OtherLabel && c.Calls > 0 {
				other = true
			}
		}
		if !other {
			t.Fatalf("overflow counter %q missing from %d counters", stats.OtherLabel, len(snap.Counters))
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
