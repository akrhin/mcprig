package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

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

// 30 деструктивных хитов выше по BM25 не должны вытеснять read-only хит на
// ранге 31+: при read_only пул не режется до searchPoolTop до фильтра, а
// обычный поиск по-прежнему ограничен top-30.
func TestSearchToolsReadOnlyKeepsHitBelowPoolTop(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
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
