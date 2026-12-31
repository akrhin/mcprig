package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// M1: resolving a nested path (root/child) is cold catalog work. It must stay
// inside searchCatalogBudget and report the path as pending instead of blocking
// for the upstream's 6 s.
func TestP6ColdNestedPathResolutionWithinCatalogBudget(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", desc: "Echo the given text back.", required: []string{"text"}}}
	stop := make(chan struct{})
	f.raw["lemonade"] = func(ctx context.Context) (*mcp.ClientSession, error) {
		timer := time.NewTimer(6 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-stop:
			return nil, errors.New("test stopped")
		case <-timer.C:
		}
		return nestedSession("downstream", f.tools["lemonade"])
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	t.Cleanup(func() { close(stop) }) // registered last: runs before Close
	cs := clientFor(t, outer.Server())

	started := time.Now()
	res := call(t, cs, "search_tools", map[string]any{"query": "echo", "server": "infra/lemonade"})
	elapsed := time.Since(started)
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("search answer not JSON: %v", err)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("cold nested path resolution took %v; upstream dial blocks 6s, catalog budget is %s", elapsed, searchCatalogBudget)
	}
	if len(out.PendingServers) != 1 || out.PendingServers[0] != "infra/lemonade" {
		t.Fatalf("pending_servers = %v, want [infra/lemonade]", out.PendingServers)
	}
	if out.IndexComplete == nil || *out.IndexComplete {
		t.Fatalf("index_complete = %v, want false", out.IndexComplete)
	}
}

// M2: the layer budget starts after catalog collection. A 900 ms catalog must
// not eat a 600 ms pipeline budget: rerank still runs and applies.
func TestP6LayerBudgetStartsAfterCatalogCollection(t *testing.T) {
	old := searchBudget
	searchBudget = 600 * time.Millisecond
	t.Cleanup(func() { searchBudget = old })

	rerank := rerankUpstream(t, "alpha/find_symbol", http.StatusOK, nil)
	up := catalogUpstream()
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{RerankEndpoint: rerank.URL, RerankModel: "test-rerank"},
	}, "test", nil)
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		timer := time.NewTimer(900 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		return up(ctx)
	}
	cs := clientFor(t, m.Server())
	started := time.Now()
	res := call(t, cs, "search_tools", map[string]any{"query": "find a symbol in code"})
	elapsed := time.Since(started)
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("search answer not JSON: %v", err)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("search finished in %v, before the slow catalog answered", elapsed)
	}
	if len(out.PendingServers) != 0 || (out.IndexComplete != nil && !*out.IndexComplete) {
		t.Fatalf("catalog should have completed inside its own 4s budget: pending=%v complete=%v", out.PendingServers, out.IndexComplete)
	}
	if out.Rerank != "applied" {
		t.Fatalf("layers lost their 600ms budget to catalog: rerank=%q err=%q results=%+v", out.Rerank, out.RerankError, out.Results)
	}
	if len(out.Results) == 0 || out.Results[0].CommandName != "find_symbol" {
		t.Fatalf("rerank result missing: %+v", out.Results)
	}
}

// M2: an expired pipeline budget must not destroy ready lexical hits; the
// optional nested enrichment just stays incomplete.
func TestP6NestedHitsSurviveExpiredPipelineBudget(t *testing.T) {
	old := searchBudget
	searchBudget = time.Nanosecond
	t.Cleanup(func() { searchBudget = old })

	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", desc: "Echo the given text back.", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "search_tools", map[string]any{"query": "echo"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("search answer not JSON: %v", err)
	}
	found := false
	for _, hit := range out.Results {
		if hit.Server == "infra/lemonade" && hit.CommandName == "echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ready nested hit destroyed by expired pipeline budget: %+v (pending=%v)", out.Results, out.PendingServers)
	}
}

// p6NestedSetDial builds an in-memory "mcprig" set session whose list_servers
// handler is controlled by listFn.
func p6NestedSetDial(listFn func(ctx context.Context, call int32) (*mcp.CallToolResult, error)) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		var calls atomic.Int32
		s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "list_servers",
			Description: "list nested servers",
			InputSchema: objectSchema(map[string]any{"probe": map[string]any{"type": "boolean"}}),
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return listFn(ctx, calls.Add(1))
		})
		s.AddTool(&mcp.Tool{
			Name:        "invoke_command",
			Description: "invoke nested command",
			InputSchema: objectSchema(map[string]any{"server": map[string]any{"type": "string"}, "command_name": map[string]any{"type": "string"}}),
		}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return nestedText("{}"), nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(ctx, st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

// M3: a caller-canceled inventory call must not be cached as a nested-set
// failure for 15 s; the next request with a live context succeeds. A confirmed
// source fault is still cached.
func TestP6NestedCallerCancelNotCached(t *testing.T) {
	t.Run("caller cancel is not cached", func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			d := p6NestedSetDial(func(ctx context.Context, _ int32) (*mcp.CallToolResult, error) {
				if calls.Add(1) == 1 {
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				raw, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"name": "lemonade", "enabled": true, "kind": "server"}}})
				return nestedText(string(raw)), nil
			})
			return d(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		if _, err := m.serverTools(context.Background(), "infra"); err != nil {
			t.Fatalf("prime catalog: %v", err)
		}
		e := m.find("infra")

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err := m.nestedServers(ctx, e, false)
		cancel()
		if err == nil {
			t.Fatal("first call must fail on caller deadline")
		}
		close(release)
		inv, err := m.nestedServers(context.Background(), e, false)
		if err != nil {
			t.Fatalf("caller cancel was cached as set failure: %v", err)
		}
		if len(inv) != 1 || inv[0].Name != "lemonade" {
			t.Fatalf("inventory = %+v, want lemonade", inv)
		}
		if calls.Load() < 2 {
			t.Fatalf("list_servers handler calls = %d, want second attempt", calls.Load())
		}
	})

	t.Run("own inventory timeout is cached", func(t *testing.T) {
		oldTimeout := nestedInventoryTimeout
		nestedInventoryTimeout = 80 * time.Millisecond
		t.Cleanup(func() { nestedInventoryTimeout = oldTimeout })

		var dials, handlerCalls atomic.Int32
		release := make(chan struct{})
		m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		t.Cleanup(func() { close(release) })
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			dials.Add(1)
			d := p6NestedSetDial(func(ctx context.Context, _ int32) (*mcp.CallToolResult, error) {
				handlerCalls.Add(1)
				select {
				case <-ctx.Done():
				case <-release:
				case <-time.After(2 * time.Second):
				}
				raw, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"name": "lemonade", "enabled": true, "kind": "server"}}})
				return nestedText(string(raw)), nil
			})
			return d(ctx)
		}
		if _, err := m.serverTools(context.Background(), "infra"); err != nil {
			t.Fatalf("prime catalog: %v", err)
		}
		e := m.find("infra")
		_, err := m.nestedServers(context.Background(), e, false)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("first call must fail on own inventory timeout: %v", err)
		}
		_, err = m.nestedServers(context.Background(), e, false)
		if err == nil {
			t.Fatal("own inventory timeout must be cached as set failure")
		}
		if !strings.Contains(err.Error(), "context deadline exceeded") {
			t.Fatalf("second call error = %v, want cached timeout text", err)
		}
		if got := dials.Load(); got != 1 {
			t.Fatalf("own timeout not cached: dials=%d, want 1 (no new upstream call)", got)
		}
		if got := handlerCalls.Load(); got != 1 {
			t.Fatalf("own timeout not cached: list_servers handler calls=%d, want 1", got)
		}
	})

	t.Run("past-deadline DeadlineExceeded chain is not cached", func(t *testing.T) {
		var calls atomic.Int32
		fc := &flipDeadlineCtx{Context: context.Background()}
		m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			d := p6NestedSetDial(func(_ context.Context, _ int32) (*mcp.CallToolResult, error) {
				calls.Add(1)
				raw, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"name": "lemonade", "enabled": true, "kind": "server"}}})
				return nestedText(string(raw)), nil
			})
			return d(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		if _, err := m.serverTools(context.Background(), "infra"); err != nil {
			t.Fatalf("prime catalog: %v", err)
		}
		e := m.find("infra")
		fc.past.Store(true)
		_, err := m.nestedServers(fc, e, false)
		if err == nil {
			t.Fatal("past-deadline call must fail")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("first call error lost DeadlineExceeded chain: %v", err)
		}
		if fc.Err() != nil {
			t.Fatal("test context Err must stay nil")
		}
		inv, err := m.nestedServers(context.Background(), e, false)
		if err != nil {
			t.Fatalf("past-deadline DeadlineExceeded error was cached: %v", err)
		}
		if len(inv) != 1 || inv[0].Name != "lemonade" {
			t.Fatalf("inventory = %+v, want lemonade", inv)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("list_servers handler calls = %d, want 1", got)
		}
	})

	t.Run("expired deadline without ctx.Err is not cached", func(t *testing.T) {
		var calls atomic.Int32
		fc := &flipDeadlineCtx{Context: context.Background()}
		m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			d := p6NestedSetDial(func(_ context.Context, _ int32) (*mcp.CallToolResult, error) {
				if calls.Add(1) == 1 {
					fc.past.Store(true)
					return nil, errors.New("infra: context deadline exceeded")
				}
				raw, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"name": "lemonade", "enabled": true, "kind": "server"}}})
				return nestedText(string(raw)), nil
			})
			return d(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		if _, err := m.serverTools(context.Background(), "infra"); err != nil {
			t.Fatalf("prime catalog: %v", err)
		}
		e := m.find("infra")
		_, err := m.nestedServers(fc, e, false)
		if err == nil {
			t.Fatal("first call must fail on handler error")
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatalf("test needs a plain error, not context chain: %v", err)
		}
		if fc.Err() != nil {
			t.Fatal("test context Err must stay nil")
		}
		inv, err := m.nestedServers(context.Background(), e, false)
		if err != nil {
			t.Fatalf("expired deadline (ctx.Err nil) error was cached: %v", err)
		}
		if len(inv) != 1 || inv[0].Name != "lemonade" {
			t.Fatalf("inventory = %+v, want lemonade", inv)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("list_servers handler calls = %d, want 2", got)
		}
	})

	t.Run("confirmed source fault is cached", func(t *testing.T) {
		var calls atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			d := p6NestedSetDial(func(_ context.Context, _ int32) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return nestedError("список серверов недоступен"), nil
			})
			return d(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		if _, err := m.serverTools(context.Background(), "infra"); err != nil {
			t.Fatalf("prime catalog: %v", err)
		}
		e := m.find("infra")
		if _, err := m.nestedServers(context.Background(), e, false); err == nil || !strings.Contains(err.Error(), "список серверов недоступен") {
			t.Fatalf("first call err = %v", err)
		}
		if _, err := m.nestedServers(context.Background(), e, false); err == nil {
			t.Fatal("cached source fault must still be returned")
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("source fault was not cached: handler calls=%d, want 1", got)
		}
	})
}

// flipDeadlineCtx reports a past deadline after the handler flips it while Err
// stays nil: models a detached timer firing before the parent context catches up.
type flipDeadlineCtx struct {
	context.Context
	past atomic.Bool
}

func (c *flipDeadlineCtx) Deadline() (time.Time, bool) {
	if c.past.Load() {
		return time.Now().Add(-time.Second), true
	}
	return time.Time{}, false
}

func (c *flipDeadlineCtx) Err() error { return nil }
