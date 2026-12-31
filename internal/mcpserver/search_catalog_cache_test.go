package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toollock"
)

func catSearchMap(t *testing.T, m *Manager, ctx context.Context, args map[string]any) (map[string]any, string) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	res, err := m.searchTools(ctx, toolReq("search_tools", string(raw)))
	if err != nil {
		t.Fatalf("search_tools: %v", err)
	}
	if res == nil || res.IsError {
		t.Fatalf("search_tools error: %s", resultTextForTest(res))
	}
	text := resultTextForTest(res)
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("answer is not JSON: %v\n%s", err, text)
	}
	return out, text
}

func catResults(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["results"].([]any)
	if !ok {
		if _, exists := out["results"]; !exists {
			return nil
		}
		t.Fatalf("results is not an array: %T", out["results"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		mp, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("result item is not an object: %T", item)
		}
		res = append(res, mp)
	}
	return res
}

func catNames(t *testing.T, out map[string]any) []string {
	t.Helper()
	res := catResults(t, out)
	names := make([]string, 0, len(res))
	for _, item := range res {
		names = append(names, item["server"].(string)+"/"+item["command_name"].(string))
	}
	return names
}

func catHasName(out map[string]any, t *testing.T, want string) bool {
	t.Helper()
	for _, name := range catNames(t, out) {
		if name == want {
			return true
		}
	}
	return false
}

type catHitScore struct {
	Server, Command, Kind string
	Score, ScoreRaw       float64
}

func catScores(t *testing.T, out map[string]any) []catHitScore {
	t.Helper()
	res := catResults(t, out)
	scores := make([]catHitScore, 0, len(res))
	for _, item := range res {
		scores = append(scores, catHitScore{
			Server:   item["server"].(string),
			Command:  item["command_name"].(string),
			Kind:     substringOrEmpty(item, "score_kind"),
			Score:    numberOrZero(item, "score"),
			ScoreRaw: numberOrZero(item, "score_raw"),
		})
	}
	return scores
}

func substringOrEmpty(mp map[string]any, key string) string {
	if v, ok := mp[key].(string); ok {
		return v
	}
	return ""
}

func numberOrZero(mp map[string]any, key string) float64 {
	if v, ok := mp[key].(float64); ok {
		return v
	}
	return 0
}

func catBoolPtr(v bool) *bool { return &v }

func catTool(name, desc string, ann *mcp.ToolAnnotations) *mcp.Tool {
	return &mcp.Tool{
		Name:        name,
		Description: desc,
		InputSchema: objectSchema(map[string]any{}),
		Annotations: ann,
	}
}

func catNewSession(tools []*mcp.Tool) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	for _, tool := range tools {
		tl := *tool
		s.AddTool(&tl, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
		Connect(context.Background(), ct, nil)
}

func catFixtureDial(dials *atomic.Int32, byServer map[string][]*mcp.Tool) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if dials != nil {
			dials.Add(1)
		}
		return catNewSession(byServer[srv.Name])
	}
}

func catUnload(t *testing.T, m *Manager, name string) {
	t.Helper()
	e := m.find(name)
	if e == nil {
		t.Fatalf("server %q not found", name)
	}
	if _, ok := e.unloadIfIdle(time.Now().Add(2*time.Hour), time.Minute); !ok {
		t.Fatalf("server %q was not unloaded while idle", name)
	}
	if e.cachedTools() != nil {
		t.Fatalf("server %q still has cached tools after unload", name)
	}
	if e.status(time.Now()).Running {
		t.Fatalf("server %q session is still running after unload", name)
	}
}

// catMutableFixture is a dial fixture whose per-server catalog can be swapped
// between searches: the next dial serves the new tools.
type catMutableFixture struct {
	mu       sync.Mutex
	byServer map[string][]*mcp.Tool
	dials    atomic.Int32
}

func newCatMutableFixture(initial map[string][]*mcp.Tool) *catMutableFixture {
	return &catMutableFixture{byServer: initial}
}

func (f *catMutableFixture) set(name string, tools []*mcp.Tool) {
	f.mu.Lock()
	f.byServer[name] = tools
	f.mu.Unlock()
}

func (f *catMutableFixture) dial(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
	f.dials.Add(1)
	f.mu.Lock()
	tools := append([]*mcp.Tool(nil), f.byServer[srv.Name]...)
	f.mu.Unlock()
	return catNewSession(tools)
}

func catCorpusFingerprint(m *Manager) string {
	m.searchCorpusMu.Lock()
	defer m.searchCorpusMu.Unlock()
	return m.searchCorpus.fingerprint
}

func catStringList(t *testing.T, out map[string]any, key string) ([]string, bool) {
	t.Helper()
	raw, present := out[key]
	if !present {
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("%s is not an array: %T (%v)", key, raw, raw)
	}
	list := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("%s item is not a string: %T (%v)", key, v, v)
		}
		list = append(list, s)
	}
	return list, true
}

func catUnavailable(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, present := out["unavailable"]
	if !present {
		return nil
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("unavailable is not an array: %T (%v)", raw, raw)
	}
	res := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		mp, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("unavailable item is not an object: %T (%v)", item, item)
		}
		if _, ok := mp["server"].(string); !ok {
			t.Fatalf("unavailable item has no string server: %v", mp)
		}
		res = append(res, mp)
	}
	return res
}

func catUnavailableServers(items []map[string]any) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item["server"].(string))
	}
	return names
}

func TestSearchCatalogCacheSurvivesUnload(t *testing.T) {
	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	m.dial = catFixtureDial(&dials, map[string][]*mcp.Tool{
		"alpha": {
			catTool("find_symbol", "Find a symbol in the code and return its body.", nil),
			catTool("deploy_project", "Redeploy a docker project on the host.", nil),
		},
	})
	t.Cleanup(func() { _ = m.Close() })

	first, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "find a symbol in code"})
	if !catHasName(first, t, "alpha/find_symbol") {
		t.Fatalf("first search did not find the symbol tool: %v", catNames(t, first))
	}
	if dials.Load() != 1 {
		t.Fatalf("warm search dialed %d times, want 1", dials.Load())
	}
	e := m.find("alpha")
	if e.cachedTools() == nil {
		t.Fatal("catalog cache was not populated by the first search")
	}

	catUnload(t, m, "alpha")
	if !e.wasUnloaded() {
		t.Fatal("entry is not marked unloaded")
	}

	second, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "find a symbol in code"})
	if !catHasName(second, t, "alpha/find_symbol") {
		t.Fatalf("search after unload lost the cached tool: %v", catNames(t, second))
	}
	if !reflect.DeepEqual(catNames(t, second), catNames(t, first)) {
		t.Fatalf("cached search names changed after unload: before=%v after=%v", catNames(t, first), catNames(t, second))
	}
	if before, after := catScores(t, first), catScores(t, second); !reflect.DeepEqual(after, before) {
		t.Fatalf("cached search scores changed after unload:\n before=%+v\n after=%+v", before, after)
	}
	if dials.Load() != 1 {
		t.Fatalf("search after unload dialed again: dials=%d, want 1", dials.Load())
	}
	if e.cachedTools() != nil {
		t.Fatal("cached search repopulated e.tools instead of using the search catalog cache")
	}
	for _, key := range []string{"index_complete", "pending_servers"} {
		if _, ok := second[key]; ok {
			t.Errorf("complete cached search must omit %q: %v", key, second)
		}
	}

	// toolForCall (quarantine preflight path) must still consult the live catalog.
	tool, err := m.toolForCall(context.Background(), e, e.server(), "find_symbol")
	if err != nil {
		t.Fatalf("toolForCall: %v", err)
	}
	if tool == nil || tool.Name != "find_symbol" {
		t.Fatalf("toolForCall = %+v, want find_symbol", tool)
	}
	if dials.Load() != 2 {
		t.Fatalf("toolForCall did not dial the unloaded server: dials=%d, want 2", dials.Load())
	}
	if e.cachedTools() == nil {
		t.Fatal("toolForCall did not restore e.tools")
	}
}

func TestSearchCatalogCachePolicyIsolation(t *testing.T) {
	t.Run("profiles and permissions", func(t *testing.T) {
		tools := map[string][]*mcp.Tool{
			"alpha": {
				catTool("echo", "Echo widget telemetry back.", nil),
				catTool("danger-zone", "Delete widget records permanently.", nil),
				catTool("boom", "Trigger widget failure.", nil),
			},
		}
		cfg := &config.Config{
			Servers: []*config.Server{stdio("alpha")},
			Permissions: &config.Permissions{Rules: []config.Rule{
				{Server: "alpha", Pattern: "danger-*", Action: config.PermissionDeny},
			}},
			Profiles: map[string]*config.Profile{
				"readerA":  {Allow: []string{"alpha/echo"}},
				"readerB":  {Allow: []string{"alpha/boom"}},
				"denyEcho": {Deny: []string{"echo"}},
			},
			Transport: &config.HTTPTransport{KeyProfiles: map[string]string{
				"keyA": "readerA",
				"keyB": "readerB",
				"keyD": "denyEcho",
			}},
		}
		var dials atomic.Int32
		m := New(cfg, "test", nil)
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })

		query := map[string]any{"query": "widget", "server": "alpha", "limit": 5}
		ctxA := stats.WithClientKey(context.Background(), "keyA")
		outA, _ := catSearchMap(t, m, ctxA, query)
		if got := catNames(t, outA); !reflect.DeepEqual(got, []string{"alpha/echo"}) {
			t.Fatalf("profile A sees %v, want [alpha/echo]", got)
		}
		if dials.Load() != 1 {
			t.Fatalf("profile A dialed %d times, want 1", dials.Load())
		}

		catUnload(t, m, "alpha")

		ctxB := stats.WithClientKey(context.Background(), "keyB")
		outB, _ := catSearchMap(t, m, ctxB, map[string]any{"query": "echo", "server": "alpha", "limit": 5})
		if len(catResults(t, outB)) != 0 || outB["no_match"] != true {
			t.Fatalf("profile B sees echo after profile A warmed the cache: %v", outB)
		}
		outB2, _ := catSearchMap(t, m, ctxB, query)
		if got := catNames(t, outB2); !reflect.DeepEqual(got, []string{"alpha/boom"}) {
			t.Fatalf("profile B sees %v, want [alpha/boom]", got)
		}

		ctxD := stats.WithClientKey(context.Background(), "keyD")
		outD, _ := catSearchMap(t, m, ctxD, query)
		if catHasName(outD, t, "alpha/echo") {
			t.Fatalf("deny echo profile still sees echo: %v", catNames(t, outD))
		}

		outOpen, _ := catSearchMap(t, m, context.Background(), query)
		gotOpen := catNames(t, outOpen)
		if !reflect.DeepEqual(gotOpen, []string{"alpha/echo", "alpha/boom"}) &&
			!reflect.DeepEqual(gotOpen, []string{"alpha/boom", "alpha/echo"}) {
			t.Fatalf("open caller sees %v, want echo and boom without denied danger-zone", gotOpen)
		}
		if catHasName(outOpen, t, "alpha/danger-zone") {
			t.Fatalf("global deny rule was bypassed over cached catalog: %v", gotOpen)
		}
		if dials.Load() != 1 {
			t.Fatalf("cached policy-isolated searches dialed again: dials=%d, want 1", dials.Load())
		}
	})

	t.Run("reverse warm order", func(t *testing.T) {
		tools := map[string][]*mcp.Tool{
			"alpha": {
				catTool("echo", "Echo widget telemetry back.", nil),
				catTool("danger-zone", "Delete widget records permanently.", nil),
				catTool("boom", "Trigger widget failure.", nil),
			},
		}
		cfg := &config.Config{
			Servers: []*config.Server{stdio("alpha")},
			Permissions: &config.Permissions{Rules: []config.Rule{
				{Server: "alpha", Pattern: "danger-*", Action: config.PermissionDeny},
			}},
			Profiles: map[string]*config.Profile{
				"readerA": {Allow: []string{"alpha/echo"}},
				"readerB": {Allow: []string{"alpha/boom"}},
			},
			Transport: &config.HTTPTransport{KeyProfiles: map[string]string{
				"keyA": "readerA", "keyB": "readerB",
			}},
		}
		var dials atomic.Int32
		m := New(cfg, "test", nil)
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })
		q := map[string]any{"query": "widget", "server": "alpha", "limit": 5}
		ctxB := stats.WithClientKey(context.Background(), "keyB")
		outB, _ := catSearchMap(t, m, ctxB, q)
		if got := catNames(t, outB); !reflect.DeepEqual(got, []string{"alpha/boom"}) {
			t.Fatalf("readerB warmed %v, want [alpha/boom]", got)
		}
		catUnload(t, m, "alpha")
		outOpen, _ := catSearchMap(t, m, context.Background(), q)
		gotOpen := catNames(t, outOpen)
		hasEcho, hasBoom, hasDanger := false, false, false
		for _, n := range gotOpen {
			switch n {
			case "alpha/echo":
				hasEcho = true
			case "alpha/boom":
				hasBoom = true
			case "alpha/danger-zone":
				hasDanger = true
			}
		}
		if !hasEcho || !hasBoom || hasDanger {
			t.Fatalf("open caller after readerB warm sees %v (echo=%v boom=%v danger=%v)", gotOpen, hasEcho, hasBoom, hasDanger)
		}
		outA, _ := catSearchMap(t, m, stats.WithClientKey(context.Background(), "keyA"), q)
		if got := catNames(t, outA); !reflect.DeepEqual(got, []string{"alpha/echo"}) {
			t.Fatalf("readerA after warm sees %v, want [alpha/echo]", got)
		}
		if dials.Load() != 1 {
			t.Fatalf("policy-isolated searches over warm cache dialed again: dials=%d, want 1", dials.Load())
		}
	})
	t.Run("read_only over warm cache", func(t *testing.T) {
		tools := map[string][]*mcp.Tool{
			"alpha": {
				catTool("lookup_symbol", "Look up a widget symbol without changes.",
					&mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: catBoolPtr(false)}),
				catTool("delete_symbol", "Delete a widget symbol permanently.",
					&mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: catBoolPtr(true)}),
				catTool("plain_symbol", "Inspect widget symbol metadata.", nil),
			},
		}
		var dials atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		names := catNames(t, warm)
		for _, want := range []string{"alpha/lookup_symbol", "alpha/delete_symbol", "alpha/plain_symbol"} {
			found := false
			for _, got := range names {
				if got == want {
					found = true
				}
			}
			if !found {
				t.Fatalf("warm unfiltered search misses %s: %v", want, names)
			}
		}
		if dials.Load() != 1 {
			t.Fatalf("warm search dialed %d times, want 1", dials.Load())
		}

		catUnload(t, m, "alpha")

		ro, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5, "read_only": true})
		if got := catNames(t, ro); !reflect.DeepEqual(got, []string{"alpha/lookup_symbol"}) {
			t.Fatalf("read_only search over warm cache returns %v, want [alpha/lookup_symbol]", got)
		}
		if dials.Load() != 1 {
			t.Fatalf("read_only search dialed unloaded server: dials=%d, want 1", dials.Load())
		}

		after, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		if got := len(catResults(t, after)); got != 3 {
			t.Fatalf("unfiltered search after read_only returns %d hits, want 3", got)
		}
		if dials.Load() != 1 {
			t.Fatalf("unfiltered search after read_only dialed: dials=%d, want 1", dials.Load())
		}
	})
}

func TestSearchCatalogCacheListChangedInvalidates(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
	add := func(name, desc string) {
		s.AddTool(&mcp.Tool{Name: name, Description: desc, InputSchema: objectSchema(map[string]any{})},
			func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name}}}, nil
			})
	}
	add("alpha_tool", "Widget alpha summary.")
	add("gone_tool", "Delete obsolete widgets.")

	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	defer ts.Close()

	cfg := &config.Config{Servers: []*config.Server{{
		Name: "down", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true,
	}}}
	conn := &downstream.Connector{Version: "test"}
	m := New(cfg, "test", conn)
	var dials atomic.Int32
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		dials.Add(1)
		return conn.Connect(ctx, srv)
	}
	defer m.Close()

	warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	warmNames := catNames(t, warm)
	for _, want := range []string{"down/alpha_tool", "down/gone_tool"} {
		if !catHasName(warm, t, want) {
			t.Fatalf("warm search misses %s: %v", want, warmNames)
		}
	}
	if dials.Load() != 1 {
		t.Fatalf("warm search dialed %d times, want 1", dials.Load())
	}
	fpBefore := catCorpusFingerprint(m)
	if fpBefore == "" {
		t.Fatal("warm search did not populate the corpus cache")
	}

	catUnload(t, m, "down")
	cached, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	if !catHasName(cached, t, "down/alpha_tool") || !catHasName(cached, t, "down/gone_tool") {
		t.Fatalf("cached search after unload lost tools: %v", catNames(t, cached))
	}
	if dials.Load() != 1 {
		t.Fatalf("cached search after unload dialed: dials=%d, want 1", dials.Load())
	}

	// Reopen a live session so the downstream notification has a listener.
	if _, err := m.serverTools(context.Background(), "down"); err != nil {
		t.Fatalf("reopen session: %v", err)
	}
	if dials.Load() != 2 {
		t.Fatalf("reopen dialed %d times, want 2", dials.Load())
	}
	e := m.find("down")

	add("alpha_tool", "Summarize quarterly revenue reports.")
	add("fresh_tool", "Inspect widget telemetry streams.")
	s.RemoveTools("gone_tool")

	deadline := time.Now().Add(5 * time.Second)
	for {
		_, cachedPresent := m.cachedSearchCatalog("down")
		entryCached := e.cachedTools()
		if !cachedPresent && entryCached == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("list_changed did not invalidate search catalog (%v) and e.tools (%v)", cachedPresent, entryCached != nil)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, ok := e.unloadIfIdle(time.Now().Add(2*time.Hour), time.Minute); !ok {
		t.Fatal("server was not unloaded after invalidation")
	}
	dialsBefore := dials.Load()

	out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	if got := catNames(t, out); !reflect.DeepEqual(got, []string{"down/fresh_tool"}) {
		t.Fatalf("search after list_changed = %v, want [down/fresh_tool]", got)
	}
	if dials.Load() != dialsBefore+1 {
		t.Fatalf("search after invalidation must redial: dials=%d want %d", dials.Load(), dialsBefore+1)
	}

	quarterly, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "quarterly revenue", "limit": 5})
	if got := catNames(t, quarterly); !reflect.DeepEqual(got, []string{"down/alpha_tool"}) {
		t.Fatalf("new description was not indexed: %v", got)
	}
	hits := catResults(t, quarterly)
	if desc, _ := hits[0]["description"].(string); !strings.Contains(desc, "quarterly") {
		t.Fatalf("hit description is stale: %q", desc)
	}
	obsolete, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "obsolete", "limit": 5})
	if len(catResults(t, obsolete)) != 0 || obsolete["no_match"] != true {
		t.Fatalf("removed tool still searchable: %v", obsolete)
	}
	fpAfter := catCorpusFingerprint(m)
	if fpAfter == fpBefore {
		t.Fatal("corpus cache fingerprint did not change after catalog update")
	}
}

func TestSearchBM25CorpusCache(t *testing.T) {
	tools := []*mcp.Tool{
		catTool("find_symbol", "Find a symbol in the code and return its body.", nil),
		catTool("find_references", "List references and callers of a symbol.", nil),
		catTool("prune_unused", "Remove unused dead entries from the store.", nil),
		catTool("get_note", "Get a note's metadata and content by id.", nil),
		catTool("deploy_project", "Redeploy a docker project on the host.", nil),
		catTool("search_logs", "Search application logs by query.", nil),
	}
	var dials atomic.Int32
	srv := stdio("alpha")
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = catFixtureDial(&dials, map[string][]*mcp.Tool{"alpha": tools})
	t.Cleanup(func() { _ = m.Close() })

	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "symbol", "limit": 25}); len(catResults(t, out)) == 0 {
		t.Fatalf("warm search found nothing: %v", out)
	}
	e := m.find("alpha")
	cachedTools := e.cachedTools()
	if len(cachedTools) != len(tools) {
		t.Fatalf("cached tools = %d, want %d", len(cachedTools), len(tools))
	}
	alias := strings.Join(append([]string{srv.Description, srv.Hint}, append(append([]string{}, srv.Tags...), serverAliases(srv)...)...), " ")
	docs := make([]catalogDoc, 0, len(cachedTools))
	for _, tool := range cachedTools {
		docs = append(docs, catalogDoc{
			server:       "alpha",
			tool:         tool,
			nameTokens:   nameTokens(tool.Name),
			descTokens:   queryTokens(tool.Description),
			serverTokens: queryTokens("alpha " + alias),
		})
	}
	sortCatalogDocs(docs)
	aliasOf := map[string]string{"alpha": alias}
	fp := searchCorpusFingerprint(docs, aliasOf)
	cachedCorpus := m.searchBM25Corpus(fp, docs)

	queries := []string{
		"find symbol", "who references this symbol", "unused dead entries", "note metadata",
		"deploy project", "search logs", "docker project", "find a symbol in code",
		"remove unused entries", "list callers", "get note", "read file", "create issue",
		"search web", "list servers", "move note", "browser evaluate", "delete file",
		"symbol", "code symbol",
		"поиск символа в коде", "кто вызывает эту функцию", "мёртвый неиспользуемый код",
		"удалить неиспользуемые записи", "ссылки на символ", "определение символа",
		"найти символ", "заметка metadata", "поиск логов", "развернуть проект",
	}
	for _, q := range queries {
		tokens := queryTokens(q)
		phrase := strings.ToLower(q)
		syn := synonymTokens(tokens)
		fresh := newBM25Corpus(docs)
		gotScores := make([]float64, len(docs))
		wantScores := make([]float64, len(docs))
		for i, doc := range docs {
			gotScores[i] = cachedCorpus.scoreAt(i, tokens, phrase)
			wantScores[i] = fresh.score(tokens, phrase, doc)
			if len(syn) > 0 {
				gotScores[i] += cachedCorpus.scoreAt(i, syn, "") * synonymBoost
				wantScores[i] += fresh.score(syn, "", doc) * synonymBoost
			}
		}
		if !reflect.DeepEqual(gotScores, wantScores) {
			t.Fatalf("query %q: cached corpus scores differ from fresh BM25:\n got=%v\nwant=%v", q, gotScores, wantScores)
		}

		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
		actual := catScores(t, out)
		expectedHits := make([]searchHit, 0, len(docs))
		for _, doc := range docs {
			raw := fresh.score(tokens, phrase, doc)
			if len(syn) > 0 {
				raw += fresh.score(syn, "", doc) * synonymBoost
			}
			if raw <= 0 {
				continue
			}
			expectedHits = append(expectedHits, hitOf(doc, raw, "bm25"))
		}
		sortSearchHits(expectedHits)
		if len(expectedHits) > 25 {
			expectedHits = expectedHits[:25]
		}
		expected := make([]catHitScore, 0, len(expectedHits))
		for _, h := range expectedHits {
			expected = append(expected, catHitScore{
				Server: h.Server, Command: h.CommandName, Kind: h.ScoreKind, Score: h.Score, ScoreRaw: h.ScoreRaw,
			})
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("query %q: search results differ from fresh BM25:\n got=%+v\nwant=%+v", q, actual, expected)
		}
	}

	// Determinism under concurrent cold-cache requests: one corpus build.
	m.searchCorpusMu.Lock()
	m.searchCorpus = searchCorpusEntry{}
	m.searchCorpusMu.Unlock()
	buildsBefore := searchCorpusBuilds.Load()
	const workers = 50
	var wg sync.WaitGroup
	texts := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"query": "find a symbol in code", "limit": 25})
			res, err := m.searchTools(context.Background(), toolReq("search_tools", string(raw)))
			if err != nil {
				errs[i] = err
				return
			}
			if res.IsError {
				errs[i] = &catToolError{text: resultTextForTest(res)}
				return
			}
			texts[i] = resultTextForTest(res)
		}(i)
	}
	wg.Wait()
	delta := searchCorpusBuilds.Load() - buildsBefore
	if delta != 1 {
		t.Fatalf("concurrent cold searches built corpus %d times, want 1", delta)
	}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if texts[i] == "" {
			t.Fatalf("worker %d returned empty output", i)
		}
		var first, other searchOutput
		if err := json.Unmarshal([]byte(texts[0]), &first); err != nil {
			t.Fatalf("worker 0 output: %v", err)
		}
		if err := json.Unmarshal([]byte(texts[i]), &other); err != nil {
			t.Fatalf("worker %d output: %v", i, err)
		}
		if !reflect.DeepEqual(first, other) {
			t.Fatalf("worker %d result differs from worker 0", i)
		}
	}

	// A catalog change invalidates the corpus and changes the ranking.
	updated := make([]*mcp.Tool, 0, len(cachedTools))
	for _, tool := range cachedTools {
		tl := *tool
		switch tl.Name {
		case "find_symbol":
			tl.Description = "Find a symbol in the quarterly revenue report and return its body."
		case "prune_unused":
			tl.Description = "Remove stale records."
		}
		updated = append(updated, &tl)
	}
	if err := m.storeTools(context.Background(), e, updated); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	beforeUpdateBuilds := searchCorpusBuilds.Load()
	updatedOut, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "quarterly", "limit": 25})
	if got := catNames(t, updatedOut); !reflect.DeepEqual(got, []string{"alpha/find_symbol"}) {
		t.Fatalf("updated description is not found: %v", got)
	}
	if got := searchCorpusBuilds.Load() - beforeUpdateBuilds; got != 1 {
		t.Fatalf("catalog change built corpus %d times, want 1", got)
	}
	if fpAfter := catCorpusFingerprint(m); fpAfter == fp {
		t.Fatal("fingerprint did not change after storeTools update")
	}
	repeatBuilds := searchCorpusBuilds.Load()
	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "quarterly", "limit": 25}); !catHasName(out, t, "alpha/find_symbol") {
		t.Fatalf("repeat search lost result: %v", out)
	}
	if got := searchCorpusBuilds.Load() - repeatBuilds; got != 0 {
		t.Fatalf("repeat search rebuilt corpus %d times, want 0", got)
	}
	oldOut, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "dead entries", "limit": 25})
	if catHasName(oldOut, t, "alpha/prune_unused") {
		t.Fatalf("old description still matches after catalog change: %v", catNames(t, oldOut))
	}
}

type catToolError struct{ text string }

func (e *catToolError) Error() string { return e.text }

func resultTextForTest(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, content := range res.Content {
		if tc, ok := content.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestSearchCatalogBudgetPending(t *testing.T) {
	fastTools := []*mcp.Tool{
		catTool("fast_tool", "Fast widget lookup.", nil),
	}
	slowTools := map[string][]*mcp.Tool{
		"aslow": {catTool("aslow_tool", "Slow telemetry archive widget alpha.", nil)},
		"zslow": {catTool("zslow_tool", "Slow telemetry archive widget zeta.", nil)},
	}
	var slow atomic.Bool
	slow.Store(true)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseSlow := func() { releaseOnce.Do(func() { close(release) }) }
	var slowCtxCanceled atomic.Int32

	newSlowSession := func(tools []*mcp.Tool) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == "tools/list" && slow.Load() {
					timer := time.NewTimer(25 * time.Second)
					defer timer.Stop()
					select {
					case <-ctx.Done():
						slowCtxCanceled.Add(1)
						return nil, ctx.Err()
					case <-release:
					case <-timer.C:
					}
				}
				return next(ctx, method, req)
			}
		})
		for _, tool := range tools {
			tl := *tool
			s.AddTool(&tl, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}

	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{stdio("fast"), stdio("zslow"), stdio("aslow")}}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(releaseSlow)
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		dials.Add(1)
		if tools, ok := slowTools[srv.Name]; ok {
			return newSlowSession(tools)
		}
		return catNewSession(fastTools)
	}

	// Порог — константа, а не searchCatalogBudget+1.5s: иначе мутант, поднявший
	// бюджет с 4s до 6s, поднимет и порог и выживет (реальные ~6s < 7.5s).
	const maxElapsed = 5500 * time.Millisecond
	searchTimed := func(args map[string]any) (map[string]any, time.Duration) {
		t.Helper()
		start := time.Now()
		out, _ := catSearchMap(t, m, context.Background(), args)
		elapsed := time.Since(start)
		if elapsed >= maxElapsed {
			t.Fatalf("search %v waited %s, budget=%s, limit=%s", args, elapsed, searchCatalogBudget, maxElapsed)
		}
		return out, elapsed
	}
	checkPending := func(out map[string]any, submit string) {
		t.Helper()
		ic, ok := out["index_complete"]
		if !ok {
			t.Fatalf("%s: incomplete search must carry index_complete: %v", submit, out)
		}
		if b, ok := ic.(bool); !ok || b {
			t.Fatalf("%s: index_complete = %v, want false", submit, ic)
		}
		pending, present := catStringList(t, out, "pending_servers")
		if !present {
			t.Fatalf("%s: pending_servers missing: %v", submit, out)
		}
		if !reflect.DeepEqual(pending, []string{"aslow", "zslow"}) {
			t.Fatalf("%s: pending_servers = %v, want [aslow zslow]", submit, pending)
		}
		if unavailable := catUnavailable(t, out); len(unavailable) != 0 {
			t.Fatalf("%s: pending slow servers must not be unavailable: %v", submit, unavailable)
		}
	}

	out, firstElapsed := searchTimed(map[string]any{"query": "fast widget", "limit": 5})
	if !catHasName(out, t, "fast/fast_tool") {
		t.Fatalf("fast tool missing: %v", catNames(t, out))
	}
	checkPending(out, "fast query")

	deadline := time.Now().Add(2 * time.Second)
	for slowCtxCanceled.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("slow tools/list context was not canceled within 2s of the response")
		}
		time.Sleep(20 * time.Millisecond)
	}

	empty, secondElapsed := searchTimed(map[string]any{"query": "zzzzqwerty", "limit": 5})
	if len(catResults(t, empty)) != 0 || empty["no_match"] != true {
		t.Fatalf("nonsense query must be no_match with empty results: %v", empty)
	}
	hint, _ := empty["hint"].(string)
	if !strings.Contains(hint, "pending_servers") || !strings.Contains(hint, "бюджет") {
		t.Fatalf("no_match hint on incomplete index does not mention pending_servers/budget: %q", hint)
	}
	checkPending(empty, "nonsense query")

	// Remove the delay; the next catalog read fills both slow servers in.
	slow.Store(false)
	releaseSlow()
	deadline = time.Now().Add(6 * time.Second)
	var full map[string]any
	for {
		full, _ = searchTimed(map[string]any{"query": "telemetry archive", "limit": 5})
		if catHasName(full, t, "aslow/aslow_tool") && catHasName(full, t, "zslow/zslow_tool") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow servers never entered the index after the delay was lifted: %v", full)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, key := range []string{"index_complete", "pending_servers"} {
		if _, ok := full[key]; ok {
			t.Errorf("complete index must omit %q: %v", key, full)
		}
	}
	if unavailable := catUnavailable(t, full); len(unavailable) != 0 {
		t.Fatalf("complete index must have no unavailable servers: %v", unavailable)
	}
	if dials.Load() == 0 {
		t.Fatal("no dial counted")
	}
	t.Logf("budget=%s first=%s second=%s", searchCatalogBudget, firstElapsed, secondElapsed)
}

func TestSearchChangedMarking(t *testing.T) {
	tools := map[string][]*mcp.Tool{
		"alpha": {
			catTool("widget_changed", "Alphabet widget words.", nil),
			catTool("widget_stable", "Widget beta words.", nil),
		},
	}
	lockPath := filepath.Join(t.TempDir(), "tools.lock.json")

	newMgr := func(lock string) (*Manager, *atomic.Int32) {
		t.Helper()
		var dials atomic.Int32
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.LockPath = lock
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })
		return m, &dials
	}
	actualHashes := func(tools []*mcp.Tool) map[string]string {
		t.Helper()
		out := make(map[string]string, len(tools))
		for _, tool := range tools {
			out[toollock.Key("alpha", tool.Name)] = toollock.Hash(tool)
		}
		return out
	}
	writeLock := func(hashes map[string]string) {
		t.Helper()
		file := toollock.File{Tools: map[string]toollock.Entry{}}
		for key, hash := range hashes {
			file.Tools[key] = toollock.Entry{Hash: hash, ApprovedAt: "2026-01-01T00:00:00Z", ApprovedBy: "auto"}
		}
		if err := toollock.Write(lockPath, file); err != nil {
			t.Fatalf("write lock: %v", err)
		}
	}
	changedValue := func(t *testing.T, out map[string]any, name string) (bool, bool) {
		t.Helper()
		for _, hit := range catResults(t, out) {
			if hit["server"] == "alpha" && hit["command_name"] == name {
				v, present := hit["changed"]
				if !present {
					return false, false
				}
				b, ok := v.(bool)
				if !ok {
					t.Fatalf("changed is not bool: %T", v)
				}
				return b, true
			}
		}
		t.Fatalf("%s missing from results %v", name, catNames(t, out))
		return false, false
	}

	m, dials := newMgr(lockPath)
	e := m.find("alpha")
	rawTools, err := m.serverTools(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("serverTools: %v", err)
	}
	if dials.Load() != 1 {
		t.Fatalf("serverTools dialed %d times, want 1", dials.Load())
	}
	hashes := actualHashes(e.cachedTools())
	if len(rawTools) != 2 || len(hashes) != 2 {
		t.Fatalf("unexpected tools: %d", len(rawTools))
	}

	normal, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	normalScores := catScores(t, normal)
	if len(normalScores) != 2 {
		t.Fatalf("normal search hits = %d, want 2", len(normalScores))
	}
	for _, name := range []string{"widget_changed", "widget_stable"} {
		if _, present := changedValue(t, normal, name); present {
			t.Fatalf("normal lock must not mark %s changed", name)
		}
	}
	if dials.Load() != 1 {
		t.Fatalf("warm search dialed: %d", dials.Load())
	}

	// Stable tool keeps its approved hash; changed tool has an older one.
	changedHashes := map[string]string{
		"alpha/widget_stable":  hashes["alpha/widget_stable"],
		"alpha/widget_changed": "old-" + hashes["alpha/widget_changed"][:16],
	}
	writeLock(changedHashes)
	marked, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	if v, present := changedValue(t, marked, "widget_changed"); !present || !v {
		t.Fatalf("widget_changed must have changed:true, got %v present=%v", v, present)
	}
	if _, present := changedValue(t, marked, "widget_stable"); present {
		t.Fatal("unchanged neighbor must not carry a changed key")
	}
	if got := catScores(t, marked); !reflect.DeepEqual(got, normalScores) {
		t.Fatalf("changed marking altered scores/order:\n got=%+v\nwant=%+v", got, normalScores)
	}
	if dials.Load() != 1 {
		t.Fatalf("changed search dialed the server: dials=%d, want 1", dials.Load())
	}

	// limit=1 still marks the changed tool when it is the single final hit.
	one, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "alphabet", "limit": 1})
	if got := catNames(t, one); !reflect.DeepEqual(got, []string{"alpha/widget_changed"}) {
		t.Fatalf("limit=1 query = %v, want [alpha/widget_changed]", got)
	}
	if v, present := changedValue(t, one, "widget_changed"); !present || !v {
		t.Fatalf("limit=1 hit must be marked changed, got %v present=%v", v, present)
	}

	// Restoring the approved hash makes changed disappear.
	writeLock(hashes)
	restored, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	for _, name := range []string{"widget_changed", "widget_stable"} {
		if _, present := changedValue(t, restored, name); present {
			t.Fatalf("%s still marked changed after hash restored", name)
		}
	}
	if got := catScores(t, restored); !reflect.DeepEqual(got, normalScores) {
		t.Fatalf("scores changed after restoring lock:\n got=%+v\nwant=%+v", got, normalScores)
	}

	// Broken JSON: every final hit is marked changed, results and scores stay.
	if err := os.WriteFile(lockPath, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("write broken lock: %v", err)
	}
	broken, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
	for _, name := range []string{"widget_changed", "widget_stable"} {
		if v, present := changedValue(t, broken, name); !present || !v {
			t.Fatalf("broken lock must mark %s changed:true, got %v present=%v", name, v, present)
		}
	}
	if got := catScores(t, broken); !reflect.DeepEqual(got, normalScores) {
		t.Fatalf("broken lock altered scores/order:\n got=%+v\nwant=%+v", got, normalScores)
	}

	// No lock path: no changed key.
	m2, _ := newMgr("")
	out2, _ := catSearchMap(t, m2, context.Background(), map[string]any{"query": "widget", "limit": 5})
	for _, hit := range catResults(t, out2) {
		if _, present := hit["changed"]; present {
			t.Fatalf("LockPath==\"\" must not emit changed: %v", hit)
		}
	}

	// Missing lock file: no changed key.
	missing := filepath.Join(t.TempDir(), "missing", "tools.lock.json")
	m3, _ := newMgr(missing)
	out3, _ := catSearchMap(t, m3, context.Background(), map[string]any{"query": "widget", "limit": 5})
	for _, hit := range catResults(t, out3) {
		if _, present := hit["changed"]; present {
			t.Fatalf("missing lock must not emit changed: %v", hit)
		}
	}
}

func TestSearchSecretsStayMaskedAcrossCache(t *testing.T) {
	secret := "zz" + "-4f8k" + "2m9q"
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": secret}
	tools := map[string][]*mcp.Tool{
		"alpha": {
			catTool("sync_widget", "Sync widget record with token "+secret+" for remote.", nil),
		},
	}
	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = catFixtureDial(&dials, tools)
	t.Cleanup(func() { _ = m.Close() })

	first, firstText := catSearchMap(t, m, context.Background(), map[string]any{"query": "sync widget", "limit": 5})
	if !catHasName(first, t, "alpha/sync_widget") {
		t.Fatalf("fixture tool not found: %v", first)
	}
	if strings.Contains(firstText, secret) {
		t.Fatalf("first search leaked secret: %s", firstText)
	}
	if !strings.Contains(firstText, "***") {
		t.Fatalf("first search did not mask the secret: %s", firstText)
	}

	catUnload(t, m, "alpha")
	second, secondText := catSearchMap(t, m, context.Background(), map[string]any{"query": "sync widget", "limit": 5})
	if !catHasName(second, t, "alpha/sync_widget") {
		t.Fatalf("cached search did not find tool: %v", second)
	}
	if strings.Contains(secondText, secret) {
		t.Fatalf("cached search leaked secret: %s", secondText)
	}
	if !strings.Contains(secondText, "***") {
		t.Fatalf("cached search lost masking: %s", secondText)
	}
	if dials.Load() != 1 {
		t.Fatalf("cached search dialed the server again: dials=%d, want 1", dials.Load())
	}
}

func TestSearchChangedRawDescriptor(t *testing.T) {
	secret := "tok-part-A-" + "99887766"

	t.Run("secret in description", func(t *testing.T) {
		srv := stdio("alpha")
		srv.Env = map[string]string{"API_TOKEN": secret}
		rawTool := catTool("sync_widget", "Sync widget record with token "+secret+" for remote.", nil)
		tools := map[string][]*mcp.Tool{"alpha": {rawTool}}
		lock := filepath.Join(t.TempDir(), "tools.lock.json")
		if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{
			toollock.Key("alpha", rawTool.Name): {
				Hash: toollock.Hash(rawTool), ApprovedAt: "2026-01-01T00:00:00Z", ApprovedBy: "auto",
			},
		}}); err != nil {
			t.Fatalf("write lock: %v", err)
		}
		var dials atomic.Int32
		conn := &downstream.Connector{Version: "test"}
		m := New(&config.Config{Servers: []*config.Server{srv}}, "test", conn)
		m.LockPath = lock
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })

		first, text := catSearchMap(t, m, context.Background(), map[string]any{"query": "sync widget", "limit": 5})
		hits := catResults(t, first)
		if len(hits) != 1 {
			t.Fatalf("want one hit, got %v (%s)", catNames(t, first), text)
		}
		hit := hits[0]
		if v, present := hit["changed"]; present {
			t.Fatalf("approved raw descriptor marked changed: %v", v)
		}
		if strings.Contains(text, secret) {
			t.Fatalf("secret leaked: %s", text)
		}
		desc, _ := hit["description"].(string)
		if !strings.Contains(desc, "***") || strings.Contains(desc, secret) {
			t.Fatalf("description not masked: %q", desc)
		}
		if dials.Load() != 1 {
			t.Fatalf("first search dialed %d times, want 1", dials.Load())
		}

		// Upstream rotates the descriptor (still with the secret): unload +
		// real OnToolsChanged invalidation forces a fresh catalog read.
		catUnload(t, m, "alpha")
		drifted := catTool("sync_widget", "Sync widget record v2 with token "+secret+" for remote.", nil)
		tools["alpha"] = []*mcp.Tool{drifted}
		if conn.OnToolsChanged == nil {
			t.Fatal("OnToolsChanged hook was not installed by New")
		}
		conn.OnToolsChanged(srv)

		second, secondText := catSearchMap(t, m, context.Background(), map[string]any{"query": "sync widget", "limit": 5})
		hits2 := catResults(t, second)
		if len(hits2) != 1 {
			t.Fatalf("want one drifted hit, got %v (%s)", catNames(t, second), secondText)
		}
		if v, present := hits2[0]["changed"]; !present || v != true {
			t.Fatalf("drifted raw descriptor must be changed:true, got %v present=%v", v, present)
		}
		if strings.Contains(secondText, secret) {
			t.Fatalf("secret leaked after drift: %s", secondText)
		}
		if !strings.Contains(secondText, "***") {
			t.Fatalf("drifted hit lost masking: %s", secondText)
		}
		if dials.Load() != 2 {
			t.Fatalf("drifted search dialed %d times, want 2", dials.Load())
		}
	})

	t.Run("secret in tool name", func(t *testing.T) {
		rawName := "telemetry_widget_" + secret
		rawTool := catTool(rawName, "Telemetry widget sync record.", nil)
		srv := stdio("alpha")
		srv.Env = map[string]string{"API_TOKEN": secret}
		tools := map[string][]*mcp.Tool{"alpha": {rawTool}}
		lock := filepath.Join(t.TempDir(), "tools.lock.json")
		if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{
			toollock.Key("alpha", rawName): {
				Hash: toollock.Hash(rawTool), ApprovedAt: "2026-01-01T00:00:00Z", ApprovedBy: "auto",
			},
		}}); err != nil {
			t.Fatalf("write lock: %v", err)
		}
		var dials atomic.Int32
		conn := &downstream.Connector{Version: "test"}
		m := New(&config.Config{Servers: []*config.Server{srv}}, "test", conn)
		m.LockPath = lock
		m.dial = catFixtureDial(&dials, tools)
		t.Cleanup(func() { _ = m.Close() })

		first, text := catSearchMap(t, m, context.Background(), map[string]any{"query": "telemetry widget", "limit": 5})
		hits := catResults(t, first)
		if len(hits) != 1 {
			t.Fatalf("secret-named tool not found: %v (%s)", catNames(t, first), text)
		}
		hit := hits[0]
		if v, present := hit["changed"]; present {
			t.Fatalf("approved secret-named tool marked changed: %v", v)
		}
		cmd, _ := hit["command_name"].(string)
		if strings.Contains(cmd, secret) || !strings.Contains(cmd, "***") {
			t.Fatalf("tool name not masked: %q", cmd)
		}
		if strings.Contains(text, secret) {
			t.Fatalf("secret leaked through name: %s", text)
		}

		catUnload(t, m, "alpha")
		drifted := catTool(rawName, "Telemetry widget sync record updated.", nil)
		tools["alpha"] = []*mcp.Tool{drifted}
		if conn.OnToolsChanged == nil {
			t.Fatal("OnToolsChanged hook was not installed by New")
		}
		conn.OnToolsChanged(srv)

		second, secondText := catSearchMap(t, m, context.Background(), map[string]any{"query": "telemetry widget", "limit": 5})
		hits2 := catResults(t, second)
		if len(hits2) != 1 {
			t.Fatalf("drifted secret-named tool not found: %v (%s)", catNames(t, second), secondText)
		}
		if v, present := hits2[0]["changed"]; !present || v != true {
			t.Fatalf("drifted secret-named tool must be changed:true (raw lockKey), got %v present=%v", v, present)
		}
		cmd2, _ := hits2[0]["command_name"].(string)
		if strings.Contains(cmd2, secret) || !strings.Contains(cmd2, "***") {
			t.Fatalf("drifted tool name not masked: %q", cmd2)
		}
		if strings.Contains(secondText, secret) {
			t.Fatalf("secret leaked through drifted name: %s", secondText)
		}
		if dials.Load() != 2 {
			t.Fatalf("drifted search dialed %d times, want 2", dials.Load())
		}
	})

	t.Run("serialization omits raw lock fields", func(t *testing.T) {
		rawName := "widget_" + secret
		rawTool := catTool(rawName, "Widget sync.", nil)
		hit := searchHit{
			Server:      "alpha",
			CommandName: "widget_sync",
			Score:       1.5,
			ScoreRaw:    1.5,
			ScoreKind:   "bm25",
			Description: "Widget sync.",
			Call:        map[string]any{"server": "alpha", "command_name": "widget_sync"},
			lockKey:     toollock.Key("alpha", rawName),
			lockHash:    toollock.Hash(rawTool),
		}
		raw, err := json.Marshal(hit)
		if err != nil {
			t.Fatalf("marshal searchHit: %v", err)
		}
		encoded := string(raw)
		if !strings.Contains(encoded, `"command_name"`) {
			t.Fatalf("marshal produced unexpected JSON: %s", encoded)
		}
		for _, forbidden := range []string{"lockKey", "lockHash", secret} {
			if strings.Contains(encoded, forbidden) {
				t.Fatalf("searchHit JSON leaks %q: %s", forbidden, encoded)
			}
		}
	})
}

func TestSearchCatalogNestedChangedNotMarked(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", desc: "Echo widget text back.", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	outer.LockPath = lock
	cs := clientFor(t, outer.Server())

	var describeCalls atomic.Int32
	var middlewareOnce sync.Once
	f.raw["infra"] = func(context.Context) (*mcp.ClientSession, error) {
		srv := inner.Server()
		middlewareOnce.Do(func() {
			srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if method == "tools/call" {
						if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p.Name == "describe_commands" {
							describeCalls.Add(1)
						}
					}
					return next(ctx, method, req)
				}
			})
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"},
	})
	if res.IsError {
		t.Fatalf("invoke nested: %s", resultText(t, res))
	}
	locked, err := toollock.ReadFile(lock)
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	entry, ok := locked.Tools["infra/lemonade/echo"]
	if !ok || entry.Hash == "" {
		t.Fatalf("nested approve entry missing: %+v", locked.Tools)
	}

	findEcho := func() map[string]any {
		t.Helper()
		r := call(t, cs, "search_tools", map[string]any{"query": "echo widget", "limit": 10})
		if r.IsError {
			t.Fatalf("search_tools: %s", resultText(t, r))
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(resultText(t, r)), &out); err != nil {
			t.Fatalf("search json: %v", err)
		}
		for _, rawHit := range catResults(t, out) {
			if rawHit["server"] == "infra/lemonade" && rawHit["command_name"] == "echo" {
				return rawHit
			}
		}
		t.Fatalf("nested echo missing from search: %s", resultText(t, r))
		return nil
	}

	firstHit := findEcho()
	if v, present := firstHit["changed"]; present {
		t.Fatalf("approved nested echo marked changed: %v", v)
	}

	listRes := call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade"})
	if listRes.IsError {
		t.Fatalf("list_commands nested: %s", resultText(t, listRes))
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(resultText(t, listRes)), &rows); err != nil {
		t.Fatalf("list_commands json: %v", err)
	}
	foundRow := false
	for _, row := range rows {
		name, _ := row["name"].(string)
		command, _ := row["command"].(string)
		if name != "echo" && command != "echo" {
			continue
		}
		foundRow = true
		if v, present := row["changed"]; present {
			if b, ok := v.(bool); !ok || b {
				t.Fatalf("nested list_commands marks echo changed: %v", v)
			}
		}
	}
	if !foundRow {
		t.Fatalf("nested list_commands has no echo: %v", rows)
	}

	infraDials := f.count("infra")
	lemonadeDials := f.count("lemonade")
	descBefore := describeCalls.Load()

	secondHit := findEcho()
	if v, present := secondHit["changed"]; present {
		t.Fatalf("warm nested search marked echo changed: %v", v)
	}
	if f.count("infra") != infraDials || f.count("lemonade") != lemonadeDials {
		t.Fatalf("warm nested search dialed: infra %d->%d lemonade %d->%d",
			infraDials, f.count("infra"), lemonadeDials, f.count("lemonade"))
	}
	if delta := describeCalls.Load() - descBefore; delta > 1 {
		t.Fatalf("warm nested search called describe_commands %d times, want no extra beyond the single completion lookup (<=1)", delta)
	}

	if err := os.WriteFile(lock, []byte("{broken"), 0o600); err != nil {
		t.Fatalf("corrupt lock: %v", err)
	}
	brokenHit := findEcho()
	if v, present := brokenHit["changed"]; !present || v != true {
		t.Fatalf("broken lock must mark nested echo changed:true, got %v present=%v", v, present)
	}
}

func TestSearchCatalogCacheReloadInvalidates(t *testing.T) {
	t.Run("new entry from Reload", func(t *testing.T) {
		fixture := newCatMutableFixture(map[string][]*mcp.Tool{
			"alpha": {catTool("old_tool", "Old widget lookup.", nil)},
		})
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = fixture.dial
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "old widget", "limit": 5})
		if !catHasName(warm, t, "alpha/old_tool") {
			t.Fatalf("warm old_tool missing: %v", catNames(t, warm))
		}
		oldE := m.find("alpha")
		snap, ok := m.cachedSearchCatalog("alpha")
		if !ok || snap.owner != oldE {
			t.Fatalf("warm snapshot not bound to old entry: ok=%v", ok)
		}
		if time.Since(snap.at) >= searchCatalogCacheTTL {
			t.Fatalf("test precondition: warm snapshot already expired: %v", time.Since(snap.at))
		}

		fixture.set("alpha", []*mcp.Tool{catTool("new_tool", "New widget gadget.", nil)})
		nextSrv := stdio("alpha")
		nextSrv.Env = map[string]string{"MODE": "reloaded"}
		res := m.Reload(&config.Config{Servers: []*config.Server{nextSrv}})
		if res.Err != "" {
			t.Fatalf("Reload error: %s", res.Err)
		}
		if !reflect.DeepEqual(res.Applied, []string{"reset:alpha"}) {
			t.Fatalf("Reload applied = %v, want [reset:alpha]", res.Applied)
		}
		newE := m.find("alpha")
		if newE == nil || newE == oldE {
			t.Fatalf("reset Reload must create a new entry pointer")
		}

		cs := clientFor(t, m.Server())
		listRes := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "names"})
		if listRes.IsError {
			t.Fatalf("list_commands after Reload: %s", resultText(t, listRes))
		}
		var listed []string
		if err := json.Unmarshal([]byte(resultText(t, listRes)), &listed); err != nil {
			t.Fatalf("list_commands json: %v", err)
		}
		hasNew, hasOld := false, false
		for _, name := range listed {
			if name == "new_tool" {
				hasNew = true
			}
			if name == "old_tool" {
				hasOld = true
			}
		}
		if !hasNew || hasOld {
			t.Fatalf("new entry catalog = %v, want new_tool only", listed)
		}
		if tools := newE.cachedTools(); len(tools) != 1 || tools[0].Name != "new_tool" {
			t.Fatalf("new entry tools = %v, want new_tool", tools)
		}

		catUnload(t, m, "alpha")
		if !newE.wasUnloaded() {
			t.Fatal("new entry must be unloaded before the live search")
		}
		dialsBefore := fixture.dials.Load()
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "new widget gadget", "limit": 5})
		if !catHasName(out, t, "alpha/new_tool") {
			t.Fatalf("search after Reload did not find new_tool: %v", catNames(t, out))
		}
		if catHasName(out, t, "alpha/old_tool") {
			t.Fatalf("search after Reload served stale old_tool: %v", catNames(t, out))
		}
		if fixture.dials.Load() != dialsBefore+1 {
			t.Fatalf("search after Reload dialed %d times, want 1", fixture.dials.Load()-dialsBefore)
		}
		refreshed, ok := m.cachedSearchCatalog("alpha")
		if !ok || refreshed.owner != newE {
			t.Fatalf("snapshot after search not bound to new entry: ok=%v", ok)
		}
		if time.Since(refreshed.at) > 5*time.Second {
			t.Fatalf("snapshot after live search is not fresh: age=%s", time.Since(refreshed.at))
		}
	})

	t.Run("updated config pointer", func(t *testing.T) {
		fixture := newCatMutableFixture(map[string][]*mcp.Tool{
			"alpha": {catTool("old_tool", "Old widget lookup.", nil)},
		})
		firstSrv := stdio("alpha")
		firstSrv.Description = "old catalog description"
		m := New(&config.Config{Servers: []*config.Server{firstSrv}}, "test", nil)
		m.dial = fixture.dial
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "old widget", "limit": 5})
		if !catHasName(warm, t, "alpha/old_tool") {
			t.Fatalf("warm old_tool missing: %v", catNames(t, warm))
		}
		e := m.find("alpha")
		snap, ok := m.cachedSearchCatalog("alpha")
		if !ok || snap.owner != e || snap.srvCfg != firstSrv {
			t.Fatalf("warm snapshot not bound to old config pointer: ok=%v", ok)
		}
		catUnload(t, m, "alpha")

		fixture.set("alpha", []*mcp.Tool{catTool("new_tool", "New widget gadget.", nil)})
		nextSrv := *firstSrv
		nextSrv.Description = "new catalog description"
		res := m.Reload(&config.Config{Servers: []*config.Server{&nextSrv}})
		if res.Err != "" {
			t.Fatalf("Reload error: %s", res.Err)
		}
		if !reflect.DeepEqual(res.Applied, []string{"updated:alpha"}) {
			t.Fatalf("Reload applied = %v, want [updated:alpha]", res.Applied)
		}
		if m.find("alpha") != e {
			t.Fatal("updated Reload must keep the same entry pointer")
		}
		if e.server() != &nextSrv {
			t.Fatal("updated Reload must store the new config pointer")
		}

		dialsBefore := fixture.dials.Load()
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "new widget gadget", "limit": 5})
		if !catHasName(out, t, "alpha/new_tool") {
			t.Fatalf("search after config pointer change did not find new_tool: %v", catNames(t, out))
		}
		if catHasName(out, t, "alpha/old_tool") {
			t.Fatalf("search after config pointer change served stale old_tool: %v", catNames(t, out))
		}
		if fixture.dials.Load() != dialsBefore+1 {
			t.Fatalf("search after config pointer change dialed %d times, want 1", fixture.dials.Load()-dialsBefore)
		}
	})
}

func TestSearchCatalogRefreshInvalidates(t *testing.T) {
	t.Run("refresh drops snapshot and reloads live", func(t *testing.T) {
		fixture := newCatMutableFixture(map[string][]*mcp.Tool{
			"alpha": {catTool("old_tool", "Old widget lookup.", nil)},
		})
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = fixture.dial
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "old widget", "limit": 5})
		if !catHasName(warm, t, "alpha/old_tool") {
			t.Fatalf("warm old_tool missing: %v", catNames(t, warm))
		}
		catUnload(t, m, "alpha")
		fixture.set("alpha", []*mcp.Tool{catTool("new_tool", "New gadget widget.", nil)})

		e := m.find("alpha")
		if _, err := m.serverTools(context.Background(), "alpha"); err != nil {
			t.Fatalf("serverTools new catalog: %v", err)
		}
		if tools := e.cachedTools(); len(tools) != 1 || tools[0].Name != "new_tool" {
			t.Fatalf("prepared catalog = %v, want new_tool", tools)
		}

		deferred := m.refreshCatalogs(context.Background(), true, []string{"alpha"})
		if len(deferred) != 0 {
			t.Fatalf("refreshCatalogs deferred %v, want none", deferred)
		}
		if _, present := m.cachedSearchCatalog("alpha"); present {
			t.Fatal("refreshCatalogs must drop the old search snapshot")
		}
		if e.cachedTools() != nil {
			t.Fatal("refreshCatalogs must clear e.tools")
		}

		if _, err := m.serverTools(context.Background(), "alpha"); err != nil {
			t.Fatalf("serverTools after refresh: %v", err)
		}
		if tools := e.cachedTools(); len(tools) != 1 || tools[0].Name != "new_tool" {
			t.Fatalf("post-refresh tools = %v, want new_tool", tools)
		}
		catUnload(t, m, "alpha")

		dialsBefore := fixture.dials.Load()
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "gadget", "limit": 5})
		if !catHasName(out, t, "alpha/new_tool") {
			t.Fatalf("search after refresh/read/unload did not find new_tool: %v", catNames(t, out))
		}
		if catHasName(out, t, "alpha/old_tool") {
			t.Fatalf("search after refresh served stale old_tool: %v", catNames(t, out))
		}
		if fixture.dials.Load() != dialsBefore+1 {
			t.Fatalf("search after refresh dialed %d times, want 1", fixture.dials.Load()-dialsBefore)
		}
	})

	t.Run("nested path invalidation unit", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("root2")}}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		keys := []string{"root", "root/child", "root/child/grand", "root2", "root2/child"}
		seed := func() {
			m.searchCatMu.Lock()
			m.searchCat = make(map[string]searchCatEntry, len(keys))
			for _, k := range keys {
				m.searchCat[k] = searchCatEntry{at: time.Now()}
			}
			m.searchCatMu.Unlock()
		}
		assertKeys := func(want ...string) {
			t.Helper()
			m.searchCatMu.Lock()
			defer m.searchCatMu.Unlock()
			if len(m.searchCat) != len(want) {
				t.Fatalf("searchCat keys = %v, want %v", m.searchCat, want)
			}
			for _, k := range want {
				if _, ok := m.searchCat[k]; !ok {
					t.Fatalf("searchCat missing key %q (has %v)", k, m.searchCat)
				}
			}
		}

		seed()
		m.refreshCatalogs(context.Background(), true, []string{"root/child"})
		assertKeys("root", "root2", "root2/child")

		seed()
		m.invalidateSearchCatalog("root")
		assertKeys("root2", "root2/child")
	})
}

func TestSearchCatalogCacheTTL(t *testing.T) {
	fixture := newCatMutableFixture(map[string][]*mcp.Tool{
		"alpha": {catTool("old_tool", "Old widget lookup.", nil)},
	})
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = fixture.dial
	t.Cleanup(func() { _ = m.Close() })

	warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "old widget", "limit": 5})
	if !catHasName(warm, t, "alpha/old_tool") {
		t.Fatalf("warm old_tool missing: %v", catNames(t, warm))
	}
	e := m.find("alpha")
	snap, ok := m.cachedSearchCatalog("alpha")
	if !ok || snap.owner != e || snap.srvCfg != e.server() {
		t.Fatalf("warm snapshot not bound to current entry/config: ok=%v", ok)
	}
	catUnload(t, m, "alpha")

	cached, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "old widget", "limit": 5})
	if !catHasName(cached, t, "alpha/old_tool") {
		t.Fatalf("within-TTL cached search lost old_tool: %v", catNames(t, cached))
	}
	if fixture.dials.Load() != 1 {
		t.Fatalf("within-TTL cached search dialed: dials=%d, want 1", fixture.dials.Load())
	}

	fixture.set("alpha", []*mcp.Tool{catTool("new_tool", "Fresh gadget widget.", nil)})
	m.searchCatMu.Lock()
	entry := m.searchCat["alpha"]
	entry.at = time.Now().Add(-searchCatalogCacheTTL - time.Second)
	m.searchCat["alpha"] = entry
	m.searchCatMu.Unlock()

	live, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "gadget widget", "limit": 5})
	if !catHasName(live, t, "alpha/new_tool") {
		t.Fatalf("expired snapshot blocked live new_tool: %v", catNames(t, live))
	}
	if catHasName(live, t, "alpha/old_tool") {
		t.Fatalf("expired snapshot served stale old_tool: %v", catNames(t, live))
	}
	if fixture.dials.Load() != 2 {
		t.Fatalf("expired snapshot search dialed %d times total, want 2", fixture.dials.Load())
	}
	refreshed, ok := m.cachedSearchCatalog("alpha")
	if !ok {
		t.Fatal("live search after TTL expiry did not store a fresh snapshot")
	}
	if refreshed.owner != e || refreshed.srvCfg != e.server() {
		t.Fatalf("refreshed snapshot rebound to different entry/config")
	}
	if age := time.Since(refreshed.at); age < 0 || age > 5*time.Second {
		t.Fatalf("refreshed snapshot age = %s, want fresh", age)
	}
	if len(refreshed.tools) != 1 || refreshed.tools[0].Name != "new_tool" {
		t.Fatalf("refreshed snapshot tools = %v, want new_tool", refreshed.tools)
	}
}

func TestSearchCatalogCacheStaleAnnotationsWithinTTL(t *testing.T) {
	oldTool := catTool("lookup_symbol", "Old widget lookup description.",
		&mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: catBoolPtr(false)})
	newTool := catTool("lookup_symbol", "Fresh widget lookup description.",
		&mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: catBoolPtr(true)})

	t.Run("stale snapshot within TTL and live after TTL", func(t *testing.T) {
		fixture := newCatMutableFixture(map[string][]*mcp.Tool{"alpha": {oldTool}})
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = fixture.dial
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		if !catHasName(warm, t, "alpha/lookup_symbol") {
			t.Fatalf("warm lookup_symbol missing: %v", catNames(t, warm))
		}
		warmNames := catNames(t, warm)
		warmScores := catScores(t, warm)
		fixture.set("alpha", []*mcp.Tool{newTool})
		catUnload(t, m, "alpha")

		cached, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		if !reflect.DeepEqual(catNames(t, cached), warmNames) {
			t.Fatalf("within-TTL names = %v, want %v", catNames(t, cached), warmNames)
		}
		if got := catScores(t, cached); !reflect.DeepEqual(got, warmScores) {
			t.Fatalf("within-TTL scores changed:\n got=%+v\nwant=%+v", got, warmScores)
		}
		hits := catResults(t, cached)
		if len(hits) != 1 {
			t.Fatalf("within-TTL hits = %d, want 1", len(hits))
		}
		desc, _ := hits[0]["description"].(string)
		if !strings.Contains(desc, "Old widget") || strings.Contains(desc, "Fresh") {
			t.Fatalf("within-TTL description = %q, want old snapshot", desc)
		}
		if ro, ok := hits[0]["readOnlyHint"].(bool); !ok || !ro {
			t.Fatalf("within-TTL readOnlyHint = %v, want true", hits[0]["readOnlyHint"])
		}
		if fixture.dials.Load() != 1 {
			t.Fatalf("within-TTL search dialed: dials=%d, want 1", fixture.dials.Load())
		}

		cachedRO, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5, "read_only": true})
		roHits := catResults(t, cachedRO)
		if len(roHits) != 1 || roHits[0]["readOnlyHint"] != true {
			t.Fatalf("within-TTL read_only should return old read-only hit: %v", cachedRO)
		}
		if fixture.dials.Load() != 1 {
			t.Fatalf("within-TTL read_only search dialed: dials=%d, want 1", fixture.dials.Load())
		}

		m.searchCatMu.Lock()
		entry := m.searchCat["alpha"]
		entry.at = time.Now().Add(-searchCatalogCacheTTL - time.Second)
		m.searchCat["alpha"] = entry
		m.searchCatMu.Unlock()

		live, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		liveHits := catResults(t, live)
		if len(liveHits) != 1 {
			t.Fatalf("post-TTL hits = %d, want 1 (%v)", len(liveHits), catNames(t, live))
		}
		descLive, _ := liveHits[0]["description"].(string)
		if !strings.Contains(descLive, "Fresh widget") || strings.Contains(descLive, "Old widget") {
			t.Fatalf("post-TTL description = %q, want fresh", descLive)
		}
		if ro, ok := liveHits[0]["readOnlyHint"].(bool); !ok || ro {
			t.Fatalf("post-TTL readOnlyHint = %v, want false", liveHits[0]["readOnlyHint"])
		}
		if d, ok := liveHits[0]["destructiveHint"].(bool); !ok || !d {
			t.Fatalf("post-TTL destructiveHint = %v, want true", liveHits[0]["destructiveHint"])
		}
		if fixture.dials.Load() != 2 {
			t.Fatalf("post-TTL search dialed %d times total, want 2", fixture.dials.Load())
		}
	})

	t.Run("toolForCall reads live catalog", func(t *testing.T) {
		fixture := newCatMutableFixture(map[string][]*mcp.Tool{"alpha": {oldTool}})
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		m.dial = fixture.dial
		t.Cleanup(func() { _ = m.Close() })

		warm, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5})
		if !catHasName(warm, t, "alpha/lookup_symbol") {
			t.Fatalf("warm lookup_symbol missing: %v", catNames(t, warm))
		}
		catUnload(t, m, "alpha")
		fixture.set("alpha", []*mcp.Tool{newTool})

		e := m.find("alpha")
		dialsBefore := fixture.dials.Load()
		tool, err := m.toolForCall(context.Background(), e, e.server(), "lookup_symbol")
		if err != nil {
			t.Fatalf("toolForCall: %v", err)
		}
		if tool == nil || tool.Description != "Fresh widget lookup description." {
			t.Fatalf("toolForCall returned stale/nil descriptor: %+v", tool)
		}
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint {
			t.Fatalf("toolForCall annotations stale: %+v", tool.Annotations)
		}
		if fixture.dials.Load() != dialsBefore+1 {
			t.Fatalf("toolForCall dialed %d times, want 1", fixture.dials.Load()-dialsBefore)
		}
		if e.cachedTools() == nil {
			t.Fatal("toolForCall must populate e.tools from the live catalog")
		}
	})
}

func TestSearchServerPendingBudgetClassification(t *testing.T) {
	cases := []struct {
		name       string
		se         searchServerErr
		collectErr error
		want       bool
	}{
		{"not budget with deadline", searchServerErr{}, context.DeadlineExceeded, false},
		{"not budget with deadline text", searchServerErr{Error: "context deadline exceeded"}, context.DeadlineExceeded, false},
		{"not budget with nil", searchServerErr{}, nil, false},
		{"budget with nil", searchServerErr{budget: true}, nil, true},
		{"budget with canceled", searchServerErr{budget: true}, context.Canceled, true},
		{"budget with deadline", searchServerErr{budget: true}, context.DeadlineExceeded, true},
	}
	for _, tc := range cases {
		if got := searchServerPending(tc.se, tc.collectErr); got != tc.want {
			t.Errorf("%s: searchServerPending(%+v, %v) = %v, want %v", tc.name, tc.se, tc.collectErr, got, tc.want)
		}
	}
}

// P7: the collection budget is classified per error through budgetExpired.
// A detached call timer (detachCall) can fire on macOS a hair before collectCtx
// marks Err, so a past wall-clock deadline with DeadlineExceeded in the cause
// chain is pending; an ordinary failure stays unavailable even past the
// deadline, and a live/nonexistent deadline never counts as expired.
func TestSearchBudgetExpiredClassification(t *testing.T) {
	past := &flipDeadlineCtx{Context: context.Background()}
	past.past.Store(true)
	future, cancelFuture := context.WithTimeout(context.Background(), time.Minute)
	defer cancelFuture()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"past deadline with DeadlineExceeded", past, context.DeadlineExceeded, true},
		{"past deadline with wrapped DeadlineExceeded", past, fmt.Errorf("request timeout: %w", context.DeadlineExceeded), true},
		{"past deadline with ordinary cause", past, errors.New("upstream failed"), false},
		{"past deadline with nil cause", past, nil, false},
		{"no deadline with DeadlineExceeded", &flipDeadlineCtx{Context: context.Background()}, context.DeadlineExceeded, false},
		{"future deadline with DeadlineExceeded", future, context.DeadlineExceeded, false},
		{"expired ctx with nil cause", expired, nil, true},
		{"canceled ctx with DeadlineExceeded", canceled, context.DeadlineExceeded, false},
	}
	for _, tc := range cases {
		if got := budgetExpired(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: budgetExpired = %v, want %v (ctx.Err=%v)", tc.name, got, tc.want, tc.ctx.Err())
		}
	}
	if past.Err() != nil {
		t.Fatalf("flipDeadlineCtx Err must stay nil, got %v", past.Err())
	}
	if got := searchServerPending(searchServerErr{budget: budgetExpired(past, context.DeadlineExceeded)}, nil); !got {
		t.Error("past-deadline DeadlineExceeded must classify as pending")
	}
	if got := searchServerPending(searchServerErr{budget: budgetExpired(past, errors.New("upstream failed"))}, nil); got {
		t.Error("ordinary failure past deadline must stay unavailable")
	}
}

func TestSearchUnavailableVsPending(t *testing.T) {
	brokenSecret := "brk-" + "5544" + "7788"
	fastTools := []*mcp.Tool{catTool("fast_tool", "Fast widget lookup.", nil)}
	slowTools := []*mcp.Tool{catTool("slow_tool", "Slow archive telemetry.", nil)}
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseSlow := func() { releaseOnce.Do(func() { close(release) }) }

	newSlowSession := func() (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == "tools/list" {
					timer := time.NewTimer(25 * time.Second)
					defer timer.Stop()
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-release:
					case <-timer.C:
					}
				}
				return next(ctx, method, req)
			}
		})
		for _, tool := range slowTools {
			tl := *tool
			s.AddTool(&tl, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}

	brokenSrv := stdio("broken")
	brokenSrv.Env = map[string]string{"API_TOKEN": brokenSecret}
	servers := []*config.Server{stdio("fast"), brokenSrv, stdio("deadline"), stdio("slow")}
	var dials atomic.Int32
	m := New(&config.Config{Servers: servers}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(releaseSlow)
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		dials.Add(1)
		switch srv.Name {
		case "broken":
			return nil, errors.New("broken upstream: context deadline exceeded (token " + brokenSecret + ")")
		case "deadline":
			time.Sleep(100 * time.Millisecond)
			return nil, fmt.Errorf("request timeout: %w", context.DeadlineExceeded)
		case "slow":
			return newSlowSession()
		default:
			return catNewSession(fastTools)
		}
	}

	start := time.Now()
	out, raw := catSearchMap(t, m, context.Background(), map[string]any{"query": "fast widget", "limit": 5})
	elapsed := time.Since(start)
	// Тот же жёсткий предел, не зависящий от searchCatalogBudget: ловит рост бюджета.
	if elapsed >= 5500*time.Millisecond {
		t.Fatalf("search waited %s, budget=%s, limit=5.5s", elapsed, searchCatalogBudget)
	}
	if !catHasName(out, t, "fast/fast_tool") {
		t.Fatalf("fast tool missing: %v", catNames(t, out))
	}
	if catHasName(out, t, "slow/slow_tool") {
		t.Fatalf("pending slow tool unexpectedly indexed: %v", catNames(t, out))
	}
	ic, ok := out["index_complete"]
	if !ok {
		t.Fatalf("incomplete search must carry index_complete: %v", out)
	}
	if b, ok := ic.(bool); !ok || b {
		t.Fatalf("index_complete = %v, want false", ic)
	}
	pending, present := catStringList(t, out, "pending_servers")
	if !present || !reflect.DeepEqual(pending, []string{"slow"}) {
		t.Fatalf("pending_servers = %v present=%v, want [slow]", pending, present)
	}
	unavailable := catUnavailable(t, out)
	byServer := make(map[string]map[string]any, len(unavailable))
	for _, item := range unavailable {
		byServer[item["server"].(string)] = item
	}
	if len(byServer) != 2 {
		t.Fatalf("unavailable servers = %v, want broken and deadline only", catUnavailableServers(unavailable))
	}
	brokenErr, ok := byServer["broken"]["error"].(string)
	if !ok {
		t.Fatalf("broken unavailable error missing: %v", byServer["broken"])
	}
	if !strings.Contains(brokenErr, "context deadline exceeded") {
		t.Fatalf("broken error = %q, want context deadline exceeded", brokenErr)
	}
	if strings.Contains(brokenErr, brokenSecret) || !strings.Contains(brokenErr, "***") {
		t.Fatalf("broken error not scrubbed: %q", brokenErr)
	}
	deadlineErr, ok := byServer["deadline"]["error"].(string)
	if !ok || !strings.Contains(deadlineErr, "context deadline exceeded") {
		t.Fatalf("deadline unavailable error = %v, want context deadline exceeded", byServer["deadline"])
	}
	if _, ok := byServer["slow"]; ok {
		t.Fatalf("pending slow must not be unavailable: %v", unavailable)
	}
	if strings.Contains(raw, brokenSecret) {
		t.Fatalf("raw response leaked broken secret: %s", raw)
	}
	if !strings.Contains(raw, "***") {
		t.Fatalf("raw response did not show masked secret: %s", raw)
	}
	t.Logf("elapsed=%s pending=%v unavailable=%v", elapsed, pending, catUnavailableServers(unavailable))
}

func TestSearchBM25CorpusQueryIndependent(t *testing.T) {
	tools := []*mcp.Tool{
		catTool("find_symbol", "Find a symbol in the code and return its body.", nil),
		catTool("prune_unused", "Remove unused dead entries from the store.", nil),
		catTool("get_note", "Get a note's metadata and content by id.", nil),
	}
	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = catFixtureDial(&dials, map[string][]*mcp.Tool{"alpha": tools})
	t.Cleanup(func() { _ = m.Close() })
	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "symbol", "limit": 5}); len(catResults(t, out)) == 0 {
		t.Fatal("warm search found nothing")
	}
	before := searchCorpusBuilds.Load()
	for _, q := range []string{"unused dead", "note metadata", "symbol code", "find"} {
		if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 5}); len(catResults(t, out)) == 0 {
			t.Fatalf("query %q found nothing", q)
		}
	}
	if delta := searchCorpusBuilds.Load() - before; delta != 0 {
		t.Fatalf("different queries rebuilt corpus %d times, want 0", delta)
	}
}

func TestSearchCorpusCacheAliasReload(t *testing.T) {
	tools := []*mcp.Tool{
		catTool("lookup_widget", "Return widget record.", nil),
		catTool("deploy_info", "Deploy docker project.", nil),
	}
	var dials atomic.Int32
	firstSrv := stdio("alpha")
	m := New(&config.Config{Servers: []*config.Server{firstSrv}}, "test", nil)
	m.dial = catFixtureDial(&dials, map[string][]*mcp.Tool{"alpha": tools})
	t.Cleanup(func() { _ = m.Close() })
	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "widget", "limit": 5}); !catHasName(out, t, "alpha/lookup_widget") {
		t.Fatalf("warm search missed lookup_widget: %v", catNames(t, out))
	}
	e := m.find("alpha")
	before := searchCorpusBuilds.Load()

	nextSrv := *firstSrv
	nextSrv.Aliases = []string{"xylophonic"}
	res := m.Reload(&config.Config{Servers: []*config.Server{&nextSrv}})
	if res.Err != "" {
		t.Fatalf("Reload error: %s", res.Err)
	}
	if !reflect.DeepEqual(res.Applied, []string{"updated:alpha"}) {
		t.Fatalf("Reload applied = %v, want [updated:alpha]", res.Applied)
	}
	if m.find("alpha") != e {
		t.Fatal("alias-only Reload must keep the same entry")
	}
	if e.server() != &nextSrv {
		t.Fatal("alias-only Reload must store the new config pointer")
	}

	q := "xylophonic"
	out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
	if !catHasName(out, t, "alpha/lookup_widget") {
		t.Fatalf("new alias word did not find lookup_widget: %v", catNames(t, out))
	}
	if delta := searchCorpusBuilds.Load() - before; delta != 1 {
		t.Fatalf("alias change rebuilt corpus %d times, want exactly 1", delta)
	}

	cachedTools := e.cachedTools()
	if len(cachedTools) != len(tools) {
		t.Fatalf("cached tools = %d, want %d", len(cachedTools), len(tools))
	}
	alias := strings.Join(append([]string{nextSrv.Description, nextSrv.Hint},
		append(append([]string{}, nextSrv.Tags...), serverAliases(&nextSrv)...)...), " ")
	docs := make([]catalogDoc, 0, len(cachedTools))
	for _, tool := range cachedTools {
		docs = append(docs, catalogDoc{
			server:       "alpha",
			tool:         tool,
			nameTokens:   nameTokens(tool.Name),
			descTokens:   queryTokens(tool.Description),
			serverTokens: queryTokens("alpha " + alias),
		})
	}
	sortCatalogDocs(docs)
	fresh := newBM25Corpus(docs)
	tokens := queryTokens(q)
	phrase := strings.ToLower(q)
	syn := synonymTokens(tokens)
	expectedHits := make([]searchHit, 0, len(docs))
	for _, doc := range docs {
		raw := fresh.score(tokens, phrase, doc)
		if len(syn) > 0 {
			raw += fresh.score(syn, "", doc) * synonymBoost
		}
		if raw <= 0 {
			continue
		}
		expectedHits = append(expectedHits, hitOf(doc, raw, "bm25"))
	}
	sortSearchHits(expectedHits)
	if len(expectedHits) == 0 {
		t.Fatal("fresh BM25 for the new alias found nothing")
	}
	if len(expectedHits) > 25 {
		expectedHits = expectedHits[:25]
	}
	expected := make([]catHitScore, 0, len(expectedHits))
	for _, h := range expectedHits {
		expected = append(expected, catHitScore{
			Server: h.Server, Command: h.CommandName, Kind: h.ScoreKind, Score: h.Score, ScoreRaw: h.ScoreRaw,
		})
	}
	if got := catScores(t, out); !reflect.DeepEqual(got, expected) {
		t.Fatalf("alias-reloaded scores differ from fresh BM25:\n got=%+v\nwant=%+v", got, expected)
	}

	repeatBefore := searchCorpusBuilds.Load()
	repeat, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
	if delta := searchCorpusBuilds.Load() - repeatBefore; delta != 0 {
		t.Fatalf("repeat alias query rebuilt corpus %d times, want 0", delta)
	}
	if got := catScores(t, repeat); !reflect.DeepEqual(got, expected) {
		t.Fatalf("repeat alias query changed scores:\n got=%+v\nwant=%+v", got, expected)
	}

	// Raw alias text is part of the fingerprint even when its tokens are
	// identical (only letter case changes): the corpus must rebuild once.
	caseSrv := stdio("alpha")
	caseSrv.Description = "old catalog description."
	var caseDials atomic.Int32
	caseM := New(&config.Config{Servers: []*config.Server{caseSrv}}, "test", nil)
	caseM.dial = catFixtureDial(&caseDials, map[string][]*mcp.Tool{"alpha": tools})
	t.Cleanup(func() { _ = caseM.Close() })
	if out, _ := catSearchMap(t, caseM, context.Background(), map[string]any{"query": "widget", "limit": 5}); !catHasName(out, t, "alpha/lookup_widget") {
		t.Fatalf("case test warm missed lookup_widget: %v", catNames(t, out))
	}
	caseBefore := searchCorpusBuilds.Load()
	up := *caseSrv
	up.Description = "OLD CATALOG DESCRIPTION."
	caseRes := caseM.Reload(&config.Config{Servers: []*config.Server{&up}})
	if caseRes.Err != "" {
		t.Fatalf("case Reload error: %s", caseRes.Err)
	}
	if !reflect.DeepEqual(caseRes.Applied, []string{"updated:alpha"}) {
		t.Fatalf("case Reload applied = %v, want [updated:alpha]", caseRes.Applied)
	}
	if out, _ := catSearchMap(t, caseM, context.Background(), map[string]any{"query": "widget", "limit": 5}); !catHasName(out, t, "alpha/lookup_widget") {
		t.Fatalf("case reload search missed lookup_widget: %v", catNames(t, out))
	}
	if delta := searchCorpusBuilds.Load() - caseBefore; delta != 1 {
		t.Fatalf("raw alias text change rebuilt corpus %d times, want 1 even when tokens match", delta)
	}
	caseRepeatBefore := searchCorpusBuilds.Load()
	if out, _ := catSearchMap(t, caseM, context.Background(), map[string]any{"query": "widget", "limit": 5}); !catHasName(out, t, "alpha/lookup_widget") {
		t.Fatalf("case repeat search missed lookup_widget: %v", catNames(t, out))
	}
	if delta := searchCorpusBuilds.Load() - caseRepeatBefore; delta != 0 {
		t.Fatalf("case repeat query rebuilt corpus %d times, want 0", delta)
	}
}
