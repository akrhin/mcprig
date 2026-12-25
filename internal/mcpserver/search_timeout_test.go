package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Зависший эмбеддинг запроса ограничен коротким бюджетом: пользователь ждёт
// ~2 с и получает лексическую выдачу, а следующий вызов не наследует зависание.
func TestSearchToolsQueryEmbeddingTimeoutKeepsLexical(t *testing.T) {
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(embed.Close)

	sc := &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"}
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  sc,
	}, "test", nil)
	defer m.Close()

	// Готовый кэш каталога: поиск доходит до синхронного эмбеддинга запроса.
	catalog := []catalogDoc{
		{server: "alpha", tool: &mcp.Tool{Name: "find_symbol", Description: "Find a symbol in the code and return its body."}},
		{server: "alpha", tool: &mcp.Tool{Name: "deploy_project", Description: "Redeploy a docker project on the host."}},
	}
	m.searchVecs.mu.Lock()
	m.searchVecs.docs = map[string][]float32{"alpha/find_symbol": {1, 0}, "alpha/deploy_project": {0, 1}}
	m.searchVecs.fingerprint = denseFingerprint(sc, catalog)
	m.searchVecs.mu.Unlock()

	check := func() {
		t.Helper()
		started := time.Now()
		out := searchOnce(t, m, "find a symbol in code")
		elapsed := time.Since(started)
		if elapsed >= 4*time.Second {
			t.Fatalf("search waited %v for a stuck query embedding, budget is %v", elapsed, searchQueryEmbedBudget)
		}
		if out.Dense == "applied" {
			t.Fatalf("a stuck query embedding must not be reported as applied")
		}
		if out.DenseError == "" {
			t.Fatalf("dense failure must name its reason, got %q", out.DenseError)
		}
		if len(out.Results) == 0 || out.Results[0].CommandName != "find_symbol" {
			t.Fatalf("lexical results must survive the timeout, got %+v", out.Results)
		}
		if out.Results[0].ScoreKind != "bm25" || out.Results[0].Score <= 0 || out.Results[0].Score != out.Results[0].ScoreRaw {
			t.Fatalf("timeout must leave the BM25 scale, got %+v", out.Results[0])
		}
	}
	check()
	check()
}
