package mcpserver

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// m07FixtureTools builds the full 872-tool catalog from testdata/search_catalog.json.
// The frozen snapshot carries descriptions only; annotations are added by the
// caller when a case needs them.
func m07FixtureTools(t *testing.T, annotate func(server, command string) *mcp.ToolAnnotations) map[string][]*mcp.Tool {
	t.Helper()
	rows := intentLoadCatalog(t)
	byServer := make(map[string][]*mcp.Tool)
	for _, row := range rows {
		var ann *mcp.ToolAnnotations
		if annotate != nil {
			ann = annotate(row.Server, row.Command)
		}
		byServer[row.Server] = append(byServer[row.Server], catTool(row.Command, row.Description, ann))
	}
	return byServer
}

func m07NewManager(t *testing.T, tools map[string][]*mcp.Tool) *Manager {
	t.Helper()
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	servers := make([]*config.Server, 0, len(names))
	for _, name := range names {
		servers = append(servers, stdio(name))
	}
	m := New(&config.Config{Servers: servers}, "test", nil)
	m.dial = catFixtureDial(nil, tools)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// m07DocAnnotations is an explicit annotation layer for the snapshot, which
// has none of its own. It mirrors the upstream hints we have evidence for:
// serena read tools and arcane list/read tools are read-only; code-review-graph
// declares every tool read-only; xerj, socraticode, playwright and the rest
// stay nil so read_only's default-deny can be observed.
func m07DocAnnotations(server, command string) *mcp.ToolAnnotations {
	switch server {
	case "serena":
		if m07SerenaReadOnly(command) {
			return &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: catBoolPtr(false)}
		}
		return &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: catBoolPtr(m07ContainsAny(command, "delete", "execute", "remove")),
		}
	case "arcane-mcp":
		if m07ArcaneReadOnly(command) {
			return &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: catBoolPtr(false)}
		}
		return &mcp.ToolAnnotations{
			ReadOnlyHint: false,
			DestructiveHint: catBoolPtr(m07ContainsAny(command,
				"delete", "remove", "prune", "stop", "restart", "run", "execute", "deploy", "pull", "build")),
		}
	case "code-review-graph":
		return &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: catBoolPtr(false)}
	default:
		return nil
	}
}

func m07ContainsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func m07SerenaReadOnly(command string) bool {
	for _, prefix := range []string{"find_", "get_", "list_", "read_", "search_", "check_"} {
		if strings.HasPrefix(command, prefix) {
			return true
		}
	}
	return command == "initial_instructions"
}

func m07ArcaneReadOnly(command string) bool {
	if strings.HasSuffix(command, "_list") {
		return true
	}
	for _, prefix := range []string{"list_", "get_", "inspect", "status", "search_", "find_", "read_", "describe", "show_"} {
		if strings.HasPrefix(command, prefix) {
			return true
		}
	}
	return false
}

func m07Top(names []string, n int) []string {
	if len(names) > n {
		return names[:n]
	}
	return names
}

func m07Matches(names, wants []string) bool {
	for _, name := range names {
		for _, want := range wants {
			if strings.HasSuffix(want, "/") {
				if strings.HasPrefix(name, want) {
					return true
				}
			} else if name == want {
				return true
			}
		}
	}
	return false
}

func m07IndexOf(names []string, want string) int {
	for i, name := range names {
		if name == want {
			return i
		}
	}
	return -1
}

func m07HitMaps(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, _ := out["results"].([]any)
	hits := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		hit, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("search hit is not an object: %T", item)
		}
		hits = append(hits, hit)
	}
	return hits
}

func m07AssertReadOnlyFlag(t *testing.T, out map[string]any, where string) {
	t.Helper()
	for _, hit := range m07HitMaps(t, out) {
		name, _ := hit["command_name"].(string)
		v, ok := hit["readOnlyHint"]
		if !ok {
			t.Fatalf("%s: %s hit has no readOnlyHint key: %v", where, name, hit)
		}
		if v != true {
			t.Fatalf("%s: read_only returned %s with readOnlyHint=%v", where, name, v)
		}
	}
}

type m07Task struct {
	Name          string
	Lang          string
	Query         string
	Scoped        string
	GlobalWant    []string
	ReadOnlyWant  []string
	ScopedWant    []string
	ScopedWantTop int
	ScopedForbid  []string
	KnownNoMatch  bool
	KnownExpected []string
	KnownGapNote  string
}

func m07NoMatch(out map[string]any) bool {
	v, _ := out["no_match"].(bool)
	return v
}

func m07CheckWants(t *testing.T, task m07Task, mode string, out map[string]any, names, wants []string, top int) {
	t.Helper()
	if len(wants) == 0 {
		if task.KnownNoMatch {
			t.Logf("KNOWN-LIMITATION %s %s (%s): hits=%v no_match=%v", task.Name, mode, task.KnownGapNote, names, m07NoMatch(out))
			if len(names) == 0 {
				if !m07NoMatch(out) {
					t.Errorf("%s %s: empty answer without no_match: %v", task.Name, mode, out)
				}
				return
			}
			if len(task.KnownExpected) > 0 && !m07Matches(m07Top(names, 3), task.KnownExpected) {
				t.Errorf("%s %s: false hits %v, expected only %v", task.Name, mode, m07Top(names, 3), task.KnownExpected)
			}
			return
		}
		t.Logf("KNOWN-LIMITATION %s %s: no hard criterion (%s)", task.Name, mode, task.KnownGapNote)
		return
	}
	if top <= 0 {
		top = 3
	}
	if !m07Matches(m07Top(names, top), wants) {
		t.Errorf("%s %s top-%d = %v, want any of %v", task.Name, mode, top, m07Top(names, top), wants)
	}
}

// TestAgentUXM07SearchFixedTaskBaseline characterizes search_tools ranking on
// a fixed RU/EN task set over the real 872-tool fixture. The logs are the
// before/after baseline table. Assertions state semantic relevance criteria
// (expected relevant tool or server in top-k) without pinning ambiguous order;
// documented gaps are logged as KNOWN-LIMITATION instead of invented passes.
func TestAgentUXM07SearchFixedTaskBaseline(t *testing.T) {
	m := m07NewManager(t, m07FixtureTools(t, m07DocAnnotations))
	tasks := []m07Task{
		{Name: "ru-symbol-search", Lang: "RU", Query: "поиск символа в коде", Scoped: "serena",
			GlobalWant: []string{"serena/find_symbol"}, ReadOnlyWant: []string{"serena/find_symbol"},
			ScopedWant: []string{"serena/find_symbol"}, ScopedWantTop: 5,
			ScopedForbid: []string{"serena/insert_before_symbol", "serena/insert_after_symbol", "serena/rename_symbol", "serena/replace_symbol_body", "serena/safe_delete_symbol"},
			KnownGapNote: "scoped serena IDF: alias word inflates df; find_symbol in top-5, edit tools must not top-3"},
		{Name: "ru-symbol-find", Lang: "RU", Query: "найди символ в коде", Scoped: "serena",
			GlobalWant: []string{"serena/find_symbol"}, ReadOnlyWant: []string{"serena/find_symbol"}, ScopedWant: []string{"serena/find_symbol"},
			KnownGapNote: "verb «найди» outside synonym table"},
		{Name: "ru-who-calls", Lang: "RU", Query: "кто вызывает эту функцию", Scoped: "serena",
			GlobalWant: []string{"serena/find_referencing_symbols"}, ReadOnlyWant: []string{"serena/find_referencing_symbols"}, ScopedWant: []string{"serena/find_referencing_symbols"},
			KnownGapNote: "global read_only order Arcane→Serena is a known limitation and not asserted"},
		{Name: "ru-definition", Lang: "RU", Query: "найди определение символа", Scoped: "serena",
			GlobalWant: []string{"serena/find_declaration"}, ReadOnlyWant: []string{"serena/find_declaration"}, ScopedWant: []string{"serena/find_declaration"}},
		{Name: "ru-logs", Lang: "RU", Query: "поиск в логах", Scoped: "xerj",
			GlobalWant:   []string{"portainer-mcp/container_logs", "arcane-mcp/download_container_logs", "xerj/xerj_search"},
			ScopedWant:   []string{"xerj/xerj_search"},
			KnownGapNote: "read_only returns only annotated serena lookup tools; xerj/portainer annotations are nil in fixture"},
		{Name: "ru-containers", Lang: "RU", Query: "список контейнеров", Scoped: "arcane-mcp",
			KnownNoMatch: true, KnownExpected: []string{"arcane-mcp/containers_list", "portainer-mcp/container_list"},
			KnownGapNote: "«список» stays outside synonym table (TestSynonymSamwafAliasMechanism); empty is documented known limitation"},
		{Name: "ru-deploy", Lang: "RU", Query: "деплой проекта", Scoped: "arcane-mcp",
			GlobalWant: []string{"arcane-mcp/deploy_project"}, ScopedWant: []string{"arcane-mcp/deploy_project"},
			KnownGapNote: "deploy tools mutate; read_only default-deny returns no hits"},
		{Name: "en-find-symbol", Lang: "EN", Query: "find symbol in code", Scoped: "serena",
			GlobalWant: []string{"serena/find_symbol"}, ReadOnlyWant: []string{"serena/find_symbol"},
			ScopedWant:   []string{"serena/find_symbol", "serena/find_declaration"},
			KnownGapNote: "scoped serena alias IDF puts find_declaration/find_implementations above find_symbol"},
		{Name: "en-who-calls", Lang: "EN", Query: "who calls this function", Scoped: "serena",
			GlobalWant: []string{"serena/"}, ScopedWant: []string{"serena/"},
			KnownGapNote: "English has no synonym table; find_referencing_symbols lacks call/function lexemes; read_only shows CRG/Arcane due annotation layer"},
		{Name: "en-screenshot", Lang: "EN", Query: "take page screenshot", Scoped: "playwright",
			GlobalWant: []string{"playwright/browser_take_screenshot"}, ScopedWant: []string{"playwright/browser_take_screenshot"},
			KnownGapNote: "playwright has no annotations -> read_only default-deny returns no hits"},
		{Name: "en-containers", Lang: "EN", Query: "list docker containers", Scoped: "portainer-mcp",
			GlobalWant: []string{"portainer-mcp/container_list", "arcane-mcp/containers_list"}, ReadOnlyWant: []string{"arcane-mcp/containers_list"},
			KnownGapNote: "scoped portainer alias «container» inflates df; container_list not in top-5"},
		{Name: "en-logs", Lang: "EN", Query: "search logs", Scoped: "xerj",
			GlobalWant: []string{"portainer-mcp/container_logs", "xerj/xerj_search"}, ScopedWant: []string{"xerj/xerj_search"},
			KnownGapNote: "xerj/portainer annotations nil; read_only shows annotated serena/arcane tools only"},
		{Name: "en-semantic", Lang: "EN", Query: "semantic search across codebase", Scoped: "socraticode",
			GlobalWant: []string{"socraticode/codebase_search"}, ScopedWant: []string{"socraticode/codebase_search"},
			KnownGapNote: "socraticode annotations nil; read_only default-deny returns serena/arcane tools"},
	}
	for _, task := range tasks {
		globalOut, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": task.Query, "limit": 5})
		global := catNames(t, globalOut)
		roOut, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": task.Query, "limit": 5, "read_only": true})
		ro := catNames(t, roOut)
		m07AssertReadOnlyFlag(t, roOut, task.Name+" global read_only")
		scopedOut, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": task.Query, "limit": 5, "server": task.Scoped})
		scoped := catNames(t, scopedOut)
		for _, name := range scoped {
			if !strings.HasPrefix(name, task.Scoped+"/") {
				t.Fatalf("%s: scoped search returned foreign hit %s", task.Name, name)
			}
		}
		t.Logf("BASELINE %-15s %s query=%q global=%v read_only=%v scoped[%s]=%v scopedTop5=%v",
			task.Name, task.Lang, task.Query, m07Top(global, 3), m07Top(ro, 3), task.Scoped, m07Top(scoped, 3), m07Top(scoped, 5))

		m07CheckWants(t, task, "global", globalOut, global, task.GlobalWant, 3)
		m07CheckWants(t, task, "read_only", roOut, ro, task.ReadOnlyWant, 3)
		m07CheckWants(t, task, "scoped", scopedOut, scoped, task.ScopedWant, task.ScopedWantTop)

		if task.Name == "ru-symbol-search" {
			for _, forbid := range task.ScopedForbid {
				if m07IndexOf(m07Top(scoped, 3), forbid) >= 0 {
					t.Errorf("%s: scoped top-3 contains edit tool %s: %v", task.Name, forbid, m07Top(scoped, 3))
				}
			}
		}
		if task.Name == "ru-symbol-find" {
			for _, names := range [][]string{global, scoped} {
				find := m07IndexOf(m07Top(names, 3), "serena/find_symbol")
				if find < 0 {
					continue
				}
				for _, other := range []string{"serena/rename_symbol", "serena/safe_delete_symbol"} {
					if oi := m07IndexOf(names, other); oi >= 0 && oi < find {
						t.Logf("FACT %s: %s ranks above find_symbol when the verb is untranslated: %v", task.Name, other, names)
					}
				}
			}
		}
		if task.Name == "en-find-symbol" && !m07Matches(m07Top(scoped, 3), []string{"serena/find_symbol"}) {
			t.Logf("FACT %s: scoped serena top-3 lacks find_symbol: %v", task.Name, m07Top(scoped, 3))
		}
		if task.Name == "en-who-calls" && !m07Matches(m07Top(global, 5), []string{"serena/find_referencing_symbols"}) {
			t.Logf("FACT %s: find_referencing_symbols absent from global top-5: %v", task.Name, m07Top(global, 5))
		}
	}
}

// TestAgentUXM07SearchReportedReadOnlyRanking reproduces the reported GPT #9
// query with read_only:true on the annotated fixture. It asserts the semantic
// contract only: every hit carries explicit readOnlyHint:true (default-deny),
// and serena/find_referencing_symbols is present. The current Arcane → Serena
// order is logged as a known limitation and is deliberately not pinned, so a
// future ranking fix that lifts Serena above Arcane keeps this test green.
func TestAgentUXM07SearchReportedReadOnlyRanking(t *testing.T) {
	m := m07NewManager(t, m07FixtureTools(t, m07DocAnnotations))

	ro := searchSafety(t, m, map[string]any{"query": "кто вызывает эту функцию", "limit": 5, "read_only": true})
	names := make([]string, 0, len(ro.Results))
	for _, hit := range ro.Results {
		if hit.ReadOnlyHint == nil || !*hit.ReadOnlyHint {
			t.Fatalf("read_only returned %s/%s without explicit readOnlyHint:true: %+v", hit.Server, hit.CommandName, hit)
		}
		names = append(names, hit.Server+"/"+hit.CommandName)
	}
	t.Logf("REPORTED ru who-calls read_only top5=%v", names)
	if !m07Matches(names, []string{"serena/find_referencing_symbols"}) {
		t.Errorf("read_only result lacks serena/find_referencing_symbols: %v", names)
	}
	t.Logf("KNOWN-LIMITATION GPT#9 order: %v (Arcane first, Serena second; order not asserted)", m07Top(names, 3))

	// xerj declares no readOnlyHint:true (nil annotations) and serena's rename
	// declares readOnlyHint:false; read_only must exclude both (default-deny).
	xerj := searchSafety(t, m, map[string]any{"query": "поищи по логам и pdf", "limit": 5, "read_only": true})
	for _, hit := range xerj.Results {
		if hit.Server == "xerj" {
			t.Fatalf("read_only returned nil-annotated xerj tool %s/%s", hit.Server, hit.CommandName)
		}
		if hit.ReadOnlyHint == nil || !*hit.ReadOnlyHint {
			t.Fatalf("read_only returned %s/%s without explicit true: %+v", hit.Server, hit.CommandName, hit)
		}
	}
	write := searchSafety(t, m, map[string]any{"query": "rename symbol", "limit": 5, "read_only": true})
	for _, hit := range write.Results {
		if hit.Server == "serena" && hit.CommandName == "rename_symbol" {
			t.Fatalf("read_only returned explicit false tool %s/%s", hit.Server, hit.CommandName)
		}
		if hit.ReadOnlyHint == nil || !*hit.ReadOnlyHint {
			t.Fatalf("read_only returned %s/%s without explicit true: %+v", hit.Server, hit.CommandName, hit)
		}
	}
}

// TestAgentUXM07SearchAnnotationsSurviveScrubAndReadOnly checks the raw JSON of
// search_tools content[0].text: readOnlyHint and destructiveHint stay
// true/false/null for explicit true, explicit false, false without
// destructiveHint, and no annotations; scrubbing a secret from description and
// annotation title does not drop the booleans; read_only:true keeps only the
// explicit true tool.
func TestAgentUXM07SearchAnnotationsSurviveScrubAndReadOnly(t *testing.T) {
	const secret = "m07-secret-token-123"
	desc := "Project status endpoint using credential " + secret
	tools := []*mcp.Tool{
		catTool("annot_read", desc, &mcp.ToolAnnotations{
			ReadOnlyHint: true, DestructiveHint: catBoolPtr(false), Title: "Read " + secret,
		}),
		catTool("annot_write", desc, &mcp.ToolAnnotations{
			ReadOnlyHint: false, DestructiveHint: catBoolPtr(true),
		}),
		catTool("annot_no_hint", desc, &mcp.ToolAnnotations{ReadOnlyHint: false}),
		catTool("annot_none", desc, nil),
	}
	srv := stdio("m07annotated")
	srv.Env = map[string]string{"M07_API_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = catFixtureDial(nil, map[string][]*mcp.Tool{srv.Name: tools})
	t.Cleanup(func() { _ = m.Close() })

	cs := clientFor(t, m.Server())
	rawSearch := func(args map[string]any) map[string]any {
		t.Helper()
		res := call(t, cs, "search_tools", args)
		if res.IsError {
			t.Fatalf("search_tools: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, secret) {
			t.Fatalf("search_tools leaked secret in JSON: %s", text)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("answer is not JSON: %v", err)
		}
		return out
	}
	byName := func(out map[string]any) map[string]map[string]any {
		t.Helper()
		hits := map[string]map[string]any{}
		for _, hit := range m07HitMaps(t, out) {
			name, _ := hit["command_name"].(string)
			hits[name] = hit
		}
		return hits
	}

	all := byName(rawSearch(map[string]any{"query": "project status", "limit": 10}))
	if len(all) != 4 {
		t.Fatalf("want 4 annotated hits, got %d: %v", len(all), all)
	}
	want := map[string]struct {
		ro, destructive any
	}{
		"annot_read":    {true, false},
		"annot_write":   {false, true},
		"annot_no_hint": {false, nil},
		"annot_none":    {nil, nil},
	}
	for name, exp := range want {
		hit, ok := all[name]
		if !ok {
			t.Fatalf("missing hit %s in %v", name, all)
		}
		ro, hasRO := hit["readOnlyHint"]
		des, hasDes := hit["destructiveHint"]
		if !hasRO || !hasDes {
			t.Fatalf("%s: readOnlyHint/destructiveHint keys missing: %v", name, hit)
		}
		if ro != exp.ro || des != exp.destructive {
			t.Fatalf("%s: hints = readOnlyHint:%v destructiveHint:%v, want %v/%v", name, ro, des, exp.ro, exp.destructive)
		}
	}
	annotRead, ok := all["annot_read"]
	if !ok {
		t.Fatal("annot_read missing")
	}
	if d, _ := annotRead["description"].(string); strings.Contains(d, secret) || !strings.Contains(d, "***") {
		t.Fatalf("annot_read description was not scrubbed: %q", d)
	}

	roOut := rawSearch(map[string]any{"query": "project status", "limit": 10, "read_only": true})
	roHits := byName(roOut)
	if len(roHits) != 1 {
		t.Fatalf("read_only want only annot_read, got %v", roHits)
	}
	hit, ok := roHits["annot_read"]
	if !ok {
		t.Fatalf("read_only returned wrong hits: %v", roHits)
	}
	if hit["readOnlyHint"] != true || hit["destructiveHint"] != false {
		t.Fatalf("read_only hit lost hints: %v", hit)
	}
	for _, bad := range []string{"annot_write", "annot_no_hint", "annot_none"} {
		if _, ok := roHits[bad]; ok {
			t.Fatalf("read_only returned %s, default-deny violated", bad)
		}
	}
}
