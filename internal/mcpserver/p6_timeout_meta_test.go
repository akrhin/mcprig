package mcpserver

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// p6SlowUpstream returns an in-memory downstream whose delay tool blocks until
// the caller context expires or the test releases it.
func p6SlowUpstream(t *testing.T, release <-chan struct{}, calls *int32) func(context.Context) (*mcp.ClientSession, error) {
	t.Helper()
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "slowdownstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "delay", InputSchema: objectSchema(map[string]any{})},
			func(c context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if calls != nil {
					atomic.AddInt32(calls, 1)
				}
				select {
				case <-release:
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "late"}}}, nil
				case <-c.Done():
					return nil, c.Err()
				case <-time.After(5 * time.Second):
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "late"}}}, nil
				}
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, ct, nil)
	}
}

func assertTimeoutMeta(t *testing.T, res *mcp.CallToolResult, envelope bool, want int, label string) {
	t.Helper()
	if !res.IsError {
		t.Fatalf("%s: expected isError: true, got %s", label, resultText(t, res))
	}
	if got := asInt(t, res.Meta["timeoutMs"]); got != want {
		t.Fatalf("%s: _meta.timeoutMs = %v (meta %v), want %d", label, res.Meta["timeoutMs"], res.Meta, want)
	}
	text := resultText(t, res)
	if !strings.Contains(text, "таймаут вызова") || !strings.Contains(text, "context deadline exceeded") {
		t.Fatalf("%s: timeout text = %q", label, text)
	}
	if envelope {
		env := envelopeOf(t, res)
		if env["ok"] != false {
			t.Fatalf("%s: envelope ok = %v, want false", label, env["ok"])
		}
		if msg, _ := env["error"].(string); !strings.Contains(msg, "таймаут вызова") {
			t.Fatalf("%s: envelope error = %q", label, msg)
		}
	}
}

func TestP6TimeoutMetaOnRealTimeout(t *testing.T) {
	cases := []struct {
		name           string
		envelope       bool
		timeoutMs      int
		requestTimeout int
		want           int
	}{
		{"envelope timeoutMs", true, 1000, 0, 1000},
		{"bare timeoutMs", false, 1000, 0, 1000},
		{"envelope requestTimeout", true, 0, 1200, 1200},
		{"bare requestTimeout", false, 0, 1200, 1200},
		{"timeoutMs wins over requestTimeout", true, 1000, 2000, 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			cfg := &config.Config{Servers: []*config.Server{stdio("alpha")}, RequestTimeout: tc.requestTimeout}
			up := p6SlowUpstream(t, release, nil)
			m := New(cfg, "test", nil)
			m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
			defer m.Close()
			cs := clientFor(t, m.Server())
			args := map[string]any{"server": "alpha", "command_name": "delay"}
			if tc.timeoutMs > 0 {
				args["timeoutMs"] = tc.timeoutMs
			}
			if tc.envelope {
				args["envelope"] = true
			}
			res := call(t, cs, "invoke_command", args)
			assertTimeoutMeta(t, res, tc.envelope, tc.want, tc.name)
		})
	}
}

func TestP6TimeoutMetaBeforeCallStart(t *testing.T) {
	blockingDial := func(dials *int32) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			atomic.AddInt32(dials, 1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}

	t.Run("resolveServer nested root timeout", func(t *testing.T) {
		for _, envelope := range []bool{true, false} {
			name := "bare"
			if envelope {
				name = "envelope"
			}
			t.Run(name, func(t *testing.T) {
				var dials int32
				m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
				m.dial = blockingDial(&dials)
				defer m.Close()
				cs := clientFor(t, m.Server())
				args := map[string]any{"server": "alpha/child", "command_name": "echo", "timeoutMs": 1000}
				if envelope {
					args["envelope"] = true
				}
				res := call(t, cs, "invoke_command", args)
				assertTimeoutMeta(t, res, envelope, 1000, "resolve "+name)
				if atomic.LoadInt32(&dials) == 0 {
					t.Fatal("resolveServer did not try the root catalog")
				}
			})
		}
	})

	t.Run("toolForCall catalog timeout", func(t *testing.T) {
		var dials int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = blockingDial(&dials)
		defer m.Close()
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "echo", "timeoutMs": 1000, "envelope": true,
		})
		assertTimeoutMeta(t, res, true, 1000, "toolForCall")
		if atomic.LoadInt32(&dials) == 0 {
			t.Fatal("toolForCall did not read the catalog")
		}
	})

	t.Run("slot wait timeout", func(t *testing.T) {
		var dials int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = blockingDial(&dials)
		defer m.Close()
		slot := m.slots.get("alpha")
		for i := 0; i < cap(slot); i++ {
			slot <- struct{}{}
		}
		defer func() {
			for i := 0; i < cap(slot); i++ {
				<-slot
			}
		}()
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "echo", "timeoutMs": 1000, "envelope": true,
		})
		if !res.IsError {
			t.Fatalf("slot wait should fail: %s", resultText(t, res))
		}
		if got := asInt(t, res.Meta["timeoutMs"]); got != 1000 {
			t.Fatalf("slot timeout _meta.timeoutMs = %v (meta %v), want 1000", res.Meta["timeoutMs"], res.Meta)
		}
		text := resultText(t, res)
		if !strings.Contains(text, "нет свободного слота") || !strings.Contains(text, "context deadline exceeded") {
			t.Fatalf("slot timeout text = %q", text)
		}
		env := envelopeOf(t, res)
		if env["ok"] != false {
			t.Fatalf("slot envelope ok = %v", env["ok"])
		}
	})
}
