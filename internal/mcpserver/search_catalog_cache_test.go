package mcpserver

import (
	"context"
	"encoding/json"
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

func catCorpusFingerprint(m *Manager) string {
	m.searchCorpusMu.Lock()
	defer m.searchCorpusMu.Unlock()
	return m.searchCorpus.fingerprint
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
	m.storeTools(e, updated)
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
	slowTools := []*mcp.Tool{
		catTool("slow_tool", "Slow telemetry archive widget.", nil),
	}
	var slow atomic.Bool
	slow.Store(true)
	release := make(chan struct{})
	var slowCtxCanceled atomic.Int32

	newSlowSession := func() (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == "tools/list" && slow.Load() {
					timer := time.NewTimer(20 * time.Second)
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

	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{stdio("fast"), stdio("slow")}}, "test", nil)
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		dials.Add(1)
		if srv.Name == "slow" {
			return newSlowSession()
		}
		return catNewSession(fastTools)
	}
	t.Cleanup(func() { _ = m.Close() })

	start := time.Now()
	out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "fast widget", "limit": 5})
	elapsed := time.Since(start)
	if elapsed >= 9*time.Second {
		t.Fatalf("search waited %s for a slow server, budget is %s", elapsed, searchCatalogBudget)
	}
	if !catHasName(out, t, "fast/fast_tool") {
		t.Fatalf("fast tool missing: %v", catNames(t, out))
	}
	ic, ok := out["index_complete"]
	if !ok {
		t.Fatalf("incomplete search must carry index_complete: %v", out)
	}
	if b, ok := ic.(bool); !ok || b {
		t.Fatalf("index_complete = %v, want false", ic)
	}
	pendingRaw, ok := out["pending_servers"].([]any)
	if !ok {
		t.Fatalf("pending_servers missing or wrong type: %v", out["pending_servers"])
	}
	pending := make([]string, 0, len(pendingRaw))
	for _, v := range pendingRaw {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("pending server is not a string: %v", v)
		}
		pending = append(pending, s)
	}
	if !reflect.DeepEqual(pending, []string{"slow"}) {
		t.Fatalf("pending_servers = %v, want [slow]", pending)
	}
	if unavailable, ok := out["unavailable"].([]any); ok {
		for _, item := range unavailable {
			mp, _ := item.(map[string]any)
			if mp != nil && mp["server"] == "slow" {
				t.Fatalf("pending server must not be reported as unavailable: %v", item)
			}
		}
	}

	empty, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "zzzzqwerty", "limit": 5})
	if len(catResults(t, empty)) != 0 || empty["no_match"] != true {
		t.Fatalf("nonsense query must be no_match with empty results: %v", empty)
	}
	hint, _ := empty["hint"].(string)
	if !strings.Contains(hint, "pending_servers") || !strings.Contains(hint, "бюджет") {
		t.Fatalf("no_match hint on incomplete index does not mention pending_servers/budget: %q", hint)
	}

	// Remove the delay; the next catalog read fills the slow server in.
	slow.Store(false)
	close(release)
	deadline := time.Now().Add(6 * time.Second)
	var full map[string]any
	for {
		full, _ = catSearchMap(t, m, context.Background(), map[string]any{"query": "telemetry archive", "limit": 5})
		if catHasName(full, t, "slow/slow_tool") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow server never entered the index after the delay was lifted: %v", full)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, key := range []string{"index_complete", "pending_servers"} {
		if _, ok := full[key]; ok {
			t.Errorf("complete index must omit %q: %v", key, full)
		}
	}
	if dials.Load() == 0 {
		t.Fatal("no dial counted")
	}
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
