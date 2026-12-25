package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// readonlyPoolUpstream — 30 деструктивных тулов с плотным BM25-весом и один
// read-only helper: и BM25, и плотный слой ставят helper строго на ранг 31.
func readonlyPoolUpstream() func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		ok := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		}
		for i := 0; i < searchPoolTop; i++ {
			s.AddTool(&mcp.Tool{
				Name:        fmt.Sprintf("widget_destructive_%02d", i),
				Description: "Widget widget widget widget action on the host.",
				InputSchema: objectSchema(map[string]any{}),
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true)},
			}, ok)
		}
		s.AddTool(&mcp.Tool{
			Name:        "helper_lookup",
			Description: "Widget lookup helper.",
			InputSchema: objectSchema(map[string]any{}),
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)},
		}, ok)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

// Холодный кэш векторов (warming) + read_only, когда фильтр не оставил ни
// одного кандидата: dense обязан быть skipped, а фоновый прогрев — успеть
// заполнить кэш.
func TestSearchToolsReadOnlyColdWarmingReportsSkipped(t *testing.T) {
	embed := flatEmbeddingsUpstream(t, nil)
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"},
	}, "test", nil)
	up := catalogUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	const query = "find a symbol in code"
	cold := searchSafety(t, m, map[string]any{"query": query, "read_only": true})
	if cold.Dense != "skipped" {
		t.Fatalf("cold warming + read_only without candidates must be skipped, got %q / %q", cold.Dense, cold.DenseError)
	}
	if cold.DenseError != "" {
		t.Fatalf("skipped dense carries no error, got %q", cold.DenseError)
	}
	if !cold.NoMatch || len(cold.Results) != 0 || cold.Hint != searchNoMatchReadOnlyHint {
		t.Fatalf("read_only without annotations must give empty no_match with the read-only hint: %+v", cold)
	}

	waitDenseReady(t, m)
	m.searchVecs.mu.Lock()
	fp := m.searchVecs.fingerprint
	m.searchVecs.mu.Unlock()
	if fp == "" {
		t.Fatal("background warm did not fill the dense cache")
	}
	warm := searchSafety(t, m, map[string]any{"query": query, "read_only": true})
	if warm.Dense != "skipped" || !warm.NoMatch {
		t.Fatalf("warm cache + read_only must still report skipped, got %q / %+v", warm.Dense, warm.Results)
	}
	if full := searchSafety(t, m, map[string]any{"query": query}); full.Dense != "applied" || len(full.Results) == 0 {
		t.Fatalf("cache must still serve unfiltered search, got %q / %+v", full.Dense, full.Results)
	}
}

// Холодный кэш векторов + read_only с непустым read-only пулом: dense обязан
// остаться warming, а не превратиться в skipped; после прогрева — applied.
func TestSearchToolsReadOnlyColdWarmingKeepsNonEmptyPool(t *testing.T) {
	embed := flatEmbeddingsUpstream(t, nil)
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"},
	}, "test", nil)
	up := readonlyPoolUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	const query = "widget"
	cold := searchSafety(t, m, map[string]any{"query": query, "read_only": true})
	if cold.Dense != "warming" {
		t.Fatalf("cold warming with a non-empty read-only pool must stay warming, got %q / %q", cold.Dense, cold.DenseError)
	}
	if cold.DenseError != "" {
		t.Fatalf("warming dense carries no error, got %q", cold.DenseError)
	}
	if cold.NoMatch || len(cold.Results) != 1 || cold.Results[0].CommandName != "helper_lookup" {
		t.Fatalf("read_only must return the lexical read-only hit while warming: %+v", cold)
	}

	waitDenseReady(t, m)
	warm := searchSafety(t, m, map[string]any{"query": query, "read_only": true})
	if warm.Dense != "applied" || warm.DenseError != "" {
		t.Fatalf("warm read-only search must apply dense: %q / %q", warm.Dense, warm.DenseError)
	}
	if warm.NoMatch || len(warm.Results) != 1 || warm.Results[0].CommandName != "helper_lookup" {
		t.Fatalf("warm read-only search must keep the read-only hit: %+v", warm)
	}
}

// 30 деструктивных хитов выше по BM25 не должны вытеснять read-only хит на
// ранге 31+: при read_only пул отбирается до среза top-30, а обычный поиск
// по-прежнему ограничен top-30 (выдача API — не больше searchMaxHits).
func TestSearchToolsReadOnlyKeepsHitBelowPoolTop(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	up := readonlyPoolUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	plain := searchSafety(t, m, map[string]any{"query": "widget", "limit": searchMaxHits})
	if len(plain.Results) != searchMaxHits {
		t.Fatalf("unfiltered search must still return top-%d, got %d", searchMaxHits, len(plain.Results))
	}
	for _, h := range plain.Results {
		if h.CommandName == "helper_lookup" {
			t.Fatalf("rank 31+ must stay outside the unfiltered top-30: %+v", plain.Results)
		}
	}

	ro := searchSafety(t, m, map[string]any{"query": "widget", "limit": searchMaxHits, "read_only": true})
	if ro.NoMatch || len(ro.Results) != 1 || ro.Results[0].CommandName != "helper_lookup" {
		t.Fatalf("read_only must find the rank 31+ read-only hit: %+v", ro)
	}
	if ro.Results[0].ReadOnlyHint == nil || !*ro.Results[0].ReadOnlyHint {
		t.Fatalf("read_only hit must carry readOnlyHint:true: %+v", ro.Results[0])
	}
}

// При read_only плотный слой тоже отбирает кандидатов до среза top-30:
// read-only цель на 31-м ранге находится и при dense:applied (не через
// fallback на лексику).
func TestSearchToolsReadOnlyKeepsHitBelowPoolTopWithDense(t *testing.T) {
	var calls atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		var in struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(in.Input))
		for i, text := range in.Input {
			vec := []float64{1, 0}
			switch {
			case strings.Contains(text, "widget_destructive"):
				vec = []float64{0.99, 0.141}
			case strings.Contains(text, "helper_lookup"):
				vec = []float64{0.95, 0.312}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(embed.Close)

	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"},
	}, "test", nil)
	up := readonlyPoolUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	defer m.Close()

	const query = "widget"
	if cold := searchSafety(t, m, map[string]any{"query": query}); cold.Dense != "warming" {
		t.Fatalf("cold cache must warm, got %q / %q", cold.Dense, cold.DenseError)
	}
	waitDenseReady(t, m)
	calls.Store(0)

	ro := searchSafety(t, m, map[string]any{"query": query, "read_only": true})
	if ro.Dense != "applied" || ro.DenseError != "" {
		t.Fatalf("dense must be applied on warm cache, got %q / %q", ro.Dense, ro.DenseError)
	}
	if ro.NoMatch || len(ro.Results) != 1 || ro.Results[0].CommandName != "helper_lookup" {
		t.Fatalf("read_only must find the rank-31 dense hit, got %+v", ro)
	}
	if ro.Results[0].ReadOnlyHint == nil || !*ro.Results[0].ReadOnlyHint {
		t.Fatalf("read_only hit must carry readOnlyHint:true: %+v", ro.Results[0])
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("warm read_only search must embed only the query (1 call), got %d", got)
	}
}

// При read_only без dense пул к решающей модели ограничен top-30, а не всем
// каталогом из 50+ read-only кандидатов.
func TestSearchToolsReadOnlyRerankPoolBounded(t *testing.T) {
	var reqs, criteriaLen atomic.Int32
	rerank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		var body struct {
			Questions struct {
				Pick struct {
					Criteria map[string]string `json:"criteria"`
				} `json:"pick"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		criteriaLen.Store(int32(len(body.Questions.Pick.Criteria)))
		choice := ""
		keys := make([]string, 0, len(body.Questions.Pick.Criteria))
		for k := range body.Questions.Pick.Criteria {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			choice = keys[0]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"pick": map[string]any{"choice": choice}},
		})
	}))
	t.Cleanup(rerank.Close)

	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{RerankEndpoint: rerank.URL, RerankModel: "test-rerank"},
	}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		ok := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		}
		for i := 0; i < searchPoolTop+25; i++ {
			s.AddTool(&mcp.Tool{
				Name:        fmt.Sprintf("readonly_widget_%02d", i),
				Description: "Widget read-only action on the host.",
				InputSchema: objectSchema(map[string]any{}),
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false)},
			}, ok)
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	defer m.Close()

	out := searchSafety(t, m, map[string]any{"query": "widget", "read_only": true})
	if got := reqs.Load(); got != 1 {
		t.Fatalf("rerank requests = %d, want 1", got)
	}
	if got := criteriaLen.Load(); got <= 0 || int(got) > searchPoolTop {
		t.Fatalf("rerank criteria = %d, want 1..%d", got, searchPoolTop)
	}
	if out.Rerank != "applied" {
		t.Fatalf("rerank must be applied, got %q / %q", out.Rerank, out.RerankError)
	}
	if out.NoMatch || len(out.Results) != searchDefaultHits {
		t.Fatalf("read_only rerank must return default hits, got %+v", out)
	}
	for _, h := range out.Results {
		if h.ReadOnlyHint == nil || !*h.ReadOnlyHint {
			t.Fatalf("all reranked read_only hits must be read-only: %+v", h)
		}
	}
}
