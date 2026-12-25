package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Зависший эмбеддинг запроса ограничен настроенным бюджетом: пользователь
// ждёт ~150ms и получает лексическую выдачу, а следующий вызов не наследует
// зависание. Ожидание в хендлере будит r.Context().Done(), чтобы Close не ждал
// таймер.
func TestSearchToolsQueryEmbeddingTimeoutKeepsLexical(t *testing.T) {
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
	}))
	t.Cleanup(embed.Close)

	sc := &config.Search{
		EmbeddingsEndpoint: embed.URL,
		EmbeddingsModel:    "test-embed",
		QueryEmbedTimeout:  "150ms",
	}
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
		if elapsed >= 3*time.Second {
			t.Fatalf("search waited %v for a stuck query embedding, budget is %v", elapsed, sc.QueryEmbedTimeoutDuration())
		}
		if out.Dense != "unavailable" {
			t.Fatalf("a stuck query embedding must be reported unavailable, got %q", out.Dense)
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

// Зависшая решающая модель ограничена rerank_timeout, не открывает паузу и не
// переписывает BM25-порядок/шкалу; следующий поиск сразу снова идёт в сеть.
func TestSearchToolsRerankTimeoutKeepsBM25AndNoPause(t *testing.T) {
	var calls atomic.Int32
	rerank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
	}))
	t.Cleanup(rerank.Close)

	plain := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
	}, "test", nil)
	defer plain.Close()
	want := searchOnce(t, plain, "find a symbol in code")

	sc := &config.Search{
		RerankEndpoint: rerank.URL,
		RerankModel:    "test-rerank",
		RerankTimeout:  "150ms",
	}
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  sc,
	}, "test", nil)
	defer m.Close()

	check := func(wantCalls int32) searchOutput {
		t.Helper()
		started := time.Now()
		out := searchOnce(t, m, "find a symbol in code")
		elapsed := time.Since(started)
		if elapsed >= 3*time.Second {
			t.Fatalf("search waited %v for a stuck rerank, budget is %v", elapsed, sc.RerankTimeoutDuration())
		}
		if out.Rerank != "unavailable" {
			t.Fatalf("a stuck rerank must be unavailable, got %q", out.Rerank)
		}
		if out.RerankError == "" || !strings.Contains(out.RerankError, "таймаут") {
			t.Fatalf("rerank timeout must name its reason, got %q", out.RerankError)
		}
		if got := calls.Load(); got != wantCalls {
			t.Fatalf("calls = %d, want %d: a timeout is not paused nor retried", got, wantCalls)
		}
		if paused := m.rerankPaused(); paused != "" {
			t.Fatalf("a rerank timeout must not open a pause: %q", paused)
		}
		if len(out.Results) != len(want.Results) {
			t.Fatalf("rerank timeout must keep candidates: %d vs %d", len(out.Results), len(want.Results))
		}
		for i := range want.Results {
			got, exp := out.Results[i], want.Results[i]
			if got.CommandName != exp.CommandName || got.ScoreKind != exp.ScoreKind ||
				got.Score != exp.Score || got.ScoreRaw != exp.ScoreRaw {
				t.Fatalf("rerank timeout changed hit %d: got %+v, want %+v", i, got, exp)
			}
			if got.ScoreKind != "bm25" || got.Score <= 0 || got.Score != got.ScoreRaw {
				t.Fatalf("rerank timeout must leave BM25 scale, got %+v", got)
			}
		}
		return out
	}
	check(1)
	// Паузы нет: второй поиск сразу снова бьёт в эндпоинт.
	check(2)
}

// Решающая модель только переставляет пул: score/score_raw каждого хита
// совпадают с BM25-выдачей без rerank, меняется только порядок.
func TestRerankKeepsScores(t *testing.T) {
	plain := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
	}, "test", nil)
	defer plain.Close()
	without := searchOnce(t, plain, "symbol docker project")
	if without.Rerank != "off" || len(without.Results) < 2 {
		t.Fatalf("нужны минимум два BM25-хита без rerank, got %q / %+v", without.Rerank, without.Results)
	}
	pick := without.Results[len(without.Results)-1]

	rerank := rerankUpstream(t, pick.Server+"/"+pick.CommandName, http.StatusOK, nil)
	withM := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{RerankEndpoint: rerank.URL, RerankModel: "test-rerank"},
	}, "test", nil)
	defer withM.Close()
	with := searchOnce(t, withM, "symbol docker project")
	if with.Rerank != "applied" {
		t.Fatalf("rerank must be applied, got %q / %q", with.Rerank, with.RerankError)
	}
	if len(with.Results) != len(without.Results) {
		t.Fatalf("rerank changed result count: %d vs %d", len(with.Results), len(without.Results))
	}
	if with.Results[0].CommandName != pick.CommandName {
		t.Fatalf("the pick must lead, got %+v", with.Results)
	}
	if with.Results[0].CommandName == without.Results[0].CommandName {
		t.Fatalf("rerank did not change the order: %+v", with.Results)
	}
	scoreOf := func(out searchOutput) map[string]struct {
		score, raw float64
		kind       string
	} {
		m := make(map[string]struct {
			score, raw float64
			kind       string
		}, len(out.Results))
		for _, h := range out.Results {
			m[h.Server+"/"+h.CommandName] = struct {
				score, raw float64
				kind       string
			}{h.Score, h.ScoreRaw, h.ScoreKind}
		}
		return m
	}
	a, b := scoreOf(with), scoreOf(without)
	for key, want := range b {
		got, ok := a[key]
		if !ok || got != want {
			t.Fatalf("hit %s: score changed by rerank: got %+v, want %+v", key, got, want)
		}
	}
	for _, h := range with.Results {
		if h.ScoreKind != "bm25" || h.Score <= 0 || h.Score != h.ScoreRaw {
			t.Fatalf("rerank must not rewrite the BM25 scale, got %+v", h)
		}
	}
}
