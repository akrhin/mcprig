package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

type safetyHit struct {
	Server          string  `json:"server"`
	CommandName     string  `json:"command_name"`
	Score           float64 `json:"score"`
	ScoreKind       string  `json:"score_kind"`
	ScoreRaw        float64 `json:"score_raw"`
	ReadOnlyHint    *bool   `json:"readOnlyHint"`
	DestructiveHint *bool   `json:"destructiveHint"`
}

type safetyOut struct {
	Results []safetyHit `json:"results"`
	NoMatch bool        `json:"no_match"`
	Hint    string      `json:"hint"`
	Dense   string      `json:"dense"`
	Rerank  string      `json:"rerank"`
}

func searchSafety(t *testing.T, m *Manager, args map[string]any) safetyOut {
	t.Helper()
	cs := clientFor(t, m.Server())
	res := call(t, cs, "search_tools", args)
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out safetyOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("answer is not JSON: %v", err)
	}
	return out
}

// Три случая аннотаций: явный true, явный false и отсутствие аннотаций дают
// null, а не выдуманный readOnlyHint=true.
func TestSearchHitAnnotationHintsSerialization(t *testing.T) {
	hitJSON := func(ann *mcp.ToolAnnotations) map[string]any {
		t.Helper()
		doc := catalogDoc{server: "s", tool: &mcp.Tool{Name: "x", Description: "d", Annotations: ann}}
		raw, err := json.Marshal(hitOf(doc, 1, "bm25"))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return out
	}
	t.Run("explicit true", func(t *testing.T) {
		got := hitJSON(&mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)})
		if got["readOnlyHint"] != true || got["destructiveHint"] != false {
			t.Fatalf("hints = %v / %v, want true / false", got["readOnlyHint"], got["destructiveHint"])
		}
	})
	t.Run("explicit false", func(t *testing.T) {
		got := hitJSON(&mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true)})
		if got["readOnlyHint"] != false || got["destructiveHint"] != true {
			t.Fatalf("hints = %v / %v, want false / true", got["readOnlyHint"], got["destructiveHint"])
		}
	})
	t.Run("no annotations", func(t *testing.T) {
		got := hitJSON(nil)
		for _, key := range []string{"readOnlyHint", "destructiveHint"} {
			v, ok := got[key]
			if !ok {
				t.Fatalf("%s missing from JSON: %v", key, got)
			}
			if v != nil {
				t.Fatalf("%s = %v, want null", key, v)
			}
		}
	})
	t.Run("destructive not declared", func(t *testing.T) {
		got := hitJSON(&mcp.ToolAnnotations{ReadOnlyHint: false})
		if got["readOnlyHint"] != false {
			t.Fatalf("readOnlyHint = %v, want false", got["readOnlyHint"])
		}
		if v, ok := got["destructiveHint"]; !ok || v != nil {
			t.Fatalf("destructiveHint = %v (present=%v), want null", v, ok)
		}
	})
}

// owaspToolsUpstream — два инструмента про правила OWASP с разными hint и
// третий без аннотаций: деструктивный, безопасный и default-deny.
func owaspToolsUpstream() func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		ok := func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		}
		s.AddTool(&mcp.Tool{
			Name:        "owasp_rule_toggle",
			Description: "Toggle an OWASP rule on live traffic: enable or disable it for requests.",
			InputSchema: objectSchema(map[string]any{}),
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true)},
		}, ok)
		s.AddTool(&mcp.Tool{
			Name:        "owasp_dry_run",
			Description: "Check an OWASP rule against a sample request without affecting traffic.",
			InputSchema: objectSchema(map[string]any{}),
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)},
		}, ok)
		s.AddTool(&mcp.Tool{
			Name:        "owasp_plain",
			Description: "Inspect OWASP rule settings.",
			InputSchema: objectSchema(map[string]any{}),
		}, ok)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

func TestSafeIntentMarkers(t *testing.T) {
	for _, q := range []string{
		"dry run migration", "dry-run migration", "check without affecting traffic",
		"update without changing data", "patch without modifying files",
		"read only lookup", "read-only lookup", "safe cleanup", "simulate deploy",
		"run in sandbox", "TEST OWASP RULE WITHOUT AFFECTING TRAFFIC",
	} {
		if !safeIntent(q) {
			t.Errorf("%q must be a safe-intent query", q)
		}
	}
	for _, q := range []string{
		"toggle OWASP rule", "delete files", "unsafe operation", "safeguard backups",
		"sandboxed command", "read something",
	} {
		if safeIntent(q) {
			t.Errorf("%q must not be a safe-intent query", q)
		}
	}
}

func TestPreferSafeHitsStableReorder(t *testing.T) {
	tr, fa := true, false
	hits := []searchHit{
		{CommandName: "toggle", Score: 9, ScoreKind: "bm25", ScoreRaw: 9, DestructiveHint: &tr},
		{CommandName: "dry", Score: 7, ScoreKind: "bm25", ScoreRaw: 7, DestructiveHint: &fa},
		{CommandName: "plain", Score: 5, ScoreKind: "bm25", ScoreRaw: 5},
		{CommandName: "toggle2", Score: 4, ScoreKind: "bm25", ScoreRaw: 4, DestructiveHint: &tr},
	}
	preferSafeHits(hits)
	want := []string{"dry", "plain", "toggle", "toggle2"}
	for i, name := range want {
		if hits[i].CommandName != name {
			t.Fatalf("order = %+v, want %v", hits, want)
		}
	}
	if hits[0].Score != 7 || hits[1].Score != 5 || hits[2].Score != 9 || hits[3].Score != 4 {
		t.Fatalf("scores must not change, got %+v", hits)
	}
}

func TestSearchToolsReadOnlyFilter(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	up := owaspToolsUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	all := searchSafety(t, m, map[string]any{"query": "OWASP rule toggle traffic", "limit": 5})
	foundToggle := false
	for _, h := range all.Results {
		if h.CommandName == "owasp_rule_toggle" {
			foundToggle = true
		}
	}
	if !foundToggle {
		t.Fatalf("unfiltered search must see the destructive tool: %+v", all.Results)
	}

	ro := searchSafety(t, m, map[string]any{"query": "OWASP rule toggle traffic", "limit": 5, "read_only": true})
	if len(ro.Results) != 1 || ro.Results[0].CommandName != "owasp_dry_run" {
		t.Fatalf("read_only must keep only explicit readOnlyHint=true tools: %+v", ro.Results)
	}
	if ro.Results[0].ReadOnlyHint == nil || !*ro.Results[0].ReadOnlyHint {
		t.Fatalf("hit must carry readOnlyHint:true: %+v", ro.Results[0])
	}

	// Инструмент без аннотаций — default-deny.
	plain := searchSafety(t, m, map[string]any{"query": "inspect plain settings", "read_only": true})
	if len(plain.Results) != 0 || !plain.NoMatch {
		t.Fatalf("a tool without annotations must be excluded by read_only: %+v", plain)
	}
}

func TestSearchToolsSafeIntentRanksDestructiveLast(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	up := owaspToolsUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	safe := searchSafety(t, m, map[string]any{
		"query": "test OWASP rule against sample request without affecting traffic",
		"limit": 5,
	})
	idx := map[string]int{}
	for i, h := range safe.Results {
		idx[h.CommandName] = i
	}
	dry, okDry := idx["owasp_dry_run"]
	toggle, okToggle := idx["owasp_rule_toggle"]
	if !okDry || !okToggle {
		t.Fatalf("both OWASP tools must be results: %+v", safe.Results)
	}
	if dry > toggle || toggle == 0 {
		t.Fatalf("safe intent must rank dry_run before destructive toggle (and not #1): %+v", safe.Results)
	}
	if plain, ok := idx["owasp_plain"]; ok && plain > toggle {
		t.Fatalf("non-destructive hit must stay before destructive: %+v", safe.Results)
	}

	plain := searchSafety(t, m, map[string]any{"query": "toggle OWASP rule", "limit": 5})
	if len(plain.Results) == 0 || plain.Results[0].CommandName != "owasp_rule_toggle" {
		t.Fatalf("without safe intent the toggle tool stays #1: %+v", plain.Results)
	}
}

func TestSearchToolsNoMatchHint(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	up := catalogUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	out := searchSafety(t, m, map[string]any{"query": "zzz qqq"})
	if !out.NoMatch || out.Results == nil || len(out.Results) != 0 {
		t.Fatalf("no candidate must set no_match with results:[]: %+v", out)
	}
	if !strings.Contains(out.Hint, "английск") || !strings.Contains(out.Hint, "server") {
		t.Fatalf("no_match must carry an actionable Russian hint, got %q", out.Hint)
	}
	if hit := searchSafety(t, m, map[string]any{"query": "find a symbol in code"}); hit.Hint != "" {
		t.Fatalf("a non-empty answer must not carry a no_match hint, got %q", hit.Hint)
	}
}

func TestSearchToolsScoreKindMatchesScale(t *testing.T) {
	t.Run("bm25 only", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		defer m.Close()
		out := searchOnce(t, m, "find a symbol in code")
		if out.Dense != "off" {
			t.Fatalf("dense must be off, got %q", out.Dense)
		}
		if len(out.Results) == 0 {
			t.Fatal("expected BM25 hits")
		}
		for _, h := range out.Results {
			if h.ScoreKind != "bm25" {
				t.Fatalf("bm25-only path must report score_kind=bm25, got %q", h.ScoreKind)
			}
			if h.Score <= 0 || h.Score != h.ScoreRaw {
				t.Fatalf("bm25 score must equal raw and be >0, got score=%v raw=%v", h.Score, h.ScoreRaw)
			}
		}
	})
	t.Run("dense fused rrf", func(t *testing.T) {
		embed := embeddingsUpstream(t)
		m := New(&config.Config{
			Servers: []*config.Server{stdio("alpha")},
			Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"},
		}, "test", nil)
		defer m.Close()
		warmDense(t, m, "find a symbol in code")
		out := searchOnce(t, m, "find a symbol in code")
		if out.Dense != "applied" {
			t.Fatalf("dense must be applied, got %q / %q", out.Dense, out.DenseError)
		}
		if len(out.Results) < 2 {
			t.Fatalf("expected dense+lexical hits, got %+v", out.Results)
		}
		for _, h := range out.Results {
			if h.ScoreKind != "rrf" {
				t.Fatalf("fused hit must report score_kind=rrf, got %q", h.ScoreKind)
			}
			if h.Score <= 0 || h.Score >= 0.1 {
				t.Fatalf("rrf score must be ~0.016-0.033, got %v", h.Score)
			}
			if h.ScoreRaw <= 0 {
				t.Fatalf("fused hit must keep a raw bm25/cosine score_raw, got %v", h.ScoreRaw)
			}
		}
	})
	t.Run("rerank keeps scale", func(t *testing.T) {
		rerank := rerankUpstream(t, "alpha/deploy_project", http.StatusOK, nil)
		m := New(&config.Config{
			Servers: []*config.Server{stdio("alpha")},
			Search:  &config.Search{RerankEndpoint: rerank.URL, RerankModel: "test-rerank"},
		}, "test", nil)
		defer m.Close()
		out := searchOnce(t, m, "symbol docker project")
		if out.Rerank != "applied" {
			t.Fatalf("rerank must be applied, got %q", out.Rerank)
		}
		if len(out.Results) < 2 || out.Results[0].CommandName != "deploy_project" {
			t.Fatalf("the reranked pick must lead, got %+v", out.Results)
		}
		for _, h := range out.Results {
			if h.ScoreKind != "bm25" {
				t.Fatalf("rerank only reorders; score_kind must stay bm25, got %q", h.ScoreKind)
			}
			if h.Score <= 0 || h.Score != h.ScoreRaw {
				t.Fatalf("score scale must stay honest, got score=%v raw=%v", h.Score, h.ScoreRaw)
			}
		}
	})
}
