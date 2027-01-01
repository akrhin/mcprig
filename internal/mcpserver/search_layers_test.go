package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// layerCatalog — два документа без общих слов: плотному слою и решающей
// модели есть из чего выбирать.
func layerCatalog() []catalogDoc {
	return []catalogDoc{
		{server: "alpha", tool: &mcp.Tool{Name: "find_symbol", Description: "Find a symbol in the code."}},
		{server: "alpha", tool: &mcp.Tool{Name: "deploy_project", Description: "Redeploy a docker project."}},
	}
}

func layerHits() []searchHit {
	return []searchHit{
		{Server: "alpha", CommandName: "find_symbol", Description: "Find a symbol in the code."},
		{Server: "alpha", CommandName: "deploy_project", Description: "Redeploy a docker project."},
	}
}

// Пока каталог греется, плотный слой отвечает «считается», а не ждёт.
func TestDenseHitsReportsWarming(t *testing.T) {
	sc := &config.Search{EmbeddingsEndpoint: "http://127.0.0.1:1", EmbeddingsModel: "m"}
	catalog := layerCatalog()
	m := New(&config.Config{}, "test", nil)
	defer m.Close()

	fp := denseFingerprint(sc, catalog)
	m.searchVecs.mu.Lock()
	m.searchVecs.warming = map[string]bool{fp: true}
	m.searchVecs.mu.Unlock()

	if _, err := m.denseHits(context.Background(), sc, catalog, "find symbol", 5, false); !errors.Is(err, errDenseWarming) {
		t.Fatalf("a warming catalog must report errDenseWarming, got %v", err)
	}
}

// Готовый кэш, но сломанный эмбеддинг запроса — отказ слоя, а не тихая
// подмена порядка.
func TestDenseHitsRefusesBrokenQueryEmbedding(t *testing.T) {
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(embed.Close)
	sc := &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "m"}
	catalog := layerCatalog()
	m := New(&config.Config{}, "test", nil)
	defer m.Close()

	m.searchVecs.mu.Lock()
	m.searchVecs.docs = map[string][]float32{"alpha/find_symbol": {1, 0}, "alpha/deploy_project": {0, 1}}
	m.searchVecs.fingerprint = denseFingerprint(sc, catalog)
	m.searchVecs.mu.Unlock()

	if _, err := m.denseHits(context.Background(), sc, catalog, "find symbol", 5, false); err == nil {
		t.Fatal("a failed query embedding must surface as an error")
	}
}

// Отказ эмбеддинга после прогрева не валит поиск: выдача остаётся лексической,
// причина — в dense_error.
func TestSearchToolsKeepsLexicalWhenQueryEmbeddingFails(t *testing.T) {
	var fail atomic.Bool
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		var in struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(in.Input))
		for i, text := range in.Input {
			vec := []float64{0.3, 0.95}
			if strings.Contains(text, "find_symbol") || strings.Contains(text, "symbol in") {
				vec = []float64{1, 0}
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
	defer m.Close()

	warmDense(t, m, "find a symbol in code")
	fail.Store(true)

	out := searchOnce(t, m, "find a symbol in code")
	if out.Dense != "unavailable" || !strings.Contains(out.DenseError, "500") {
		t.Fatalf("a failed query embedding is unavailable with the status, got %q / %q", out.Dense, out.DenseError)
	}
	if len(out.Results) == 0 || out.Results[0].CommandName != "find_symbol" {
		t.Fatalf("lexical order must stay, got %+v", out.Results)
	}
}

// 429 — один повтор, и успешный повтор снимает паузу.
func TestRerankPoolRetriesOnceOn429(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"pick": map[string]any{"choice": "alpha/deploy_project"}},
		})
	}))
	t.Cleanup(srv.Close)
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	sc := &config.Search{RerankEndpoint: srv.URL, RerankModel: "m"}

	got, reason := m.rerankPool(context.Background(), sc, "deploy a project", layerHits())
	if reason != "" {
		t.Fatalf("a repeated 429 must not surface: %q", reason)
	}
	if calls.Load() != 2 {
		t.Fatalf("one repeat means two calls, got %d", calls.Load())
	}
	if len(got) != 2 || got[0].CommandName != "deploy_project" {
		t.Fatalf("the pick must lead the pool, got %+v", got)
	}
	if paused := m.rerankPaused(); paused != "" {
		t.Fatalf("a successful repeat must not open a pause: %q", paused)
	}
}

// Сетевой отказ не повторяется (повтор удвоил бы ожидание) и открывает паузу.
func TestRerankPoolNetworkErrorDoesNotRepeat(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	t.Cleanup(srv.Close)
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	sc := &config.Search{RerankEndpoint: srv.URL, RerankModel: "m"}

	got, reason := m.rerankPool(context.Background(), sc, "deploy a project", layerHits())
	if reason == "" {
		t.Fatal("a dropped connection must be reported")
	}
	if calls.Load() != 1 {
		t.Fatalf("a network error is not repeated, got %d calls", calls.Load())
	}
	if len(got) != 2 || got[0].CommandName != "find_symbol" {
		t.Fatalf("a failed model changes nothing, got %+v", got)
	}
	if m.rerankPaused() == "" {
		t.Fatal("an unreachable endpoint must open the pause")
	}
}

// 5xx повторяется один раз (так же, как у эмбеддингов) и после второго отказа
// открывает паузу. Таймаут и битый ответ не повторяются.
func TestRerankPoolServerErrorRepeatsOnceAndPauses(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	sc := &config.Search{RerankEndpoint: srv.URL, RerankModel: "m"}

	if _, reason := m.rerankPool(context.Background(), sc, "deploy", layerHits()); reason == "" {
		t.Fatal("5xx must be reported")
	}
	if calls.Load() != 2 {
		t.Fatalf("5xx gets one repeat, got %d calls", calls.Load())
	}
	if m.rerankPaused() == "" {
		t.Fatal("a failed repeat must open the pause")
	}
}

// Битый JSON — отказ без паники и без повтора.
func TestRerankPoolBrokenJSONIsRefused(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("not json"))
	}))
	t.Cleanup(srv.Close)
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	sc := &config.Search{RerankEndpoint: srv.URL, RerankModel: "m"}

	got, reason := m.rerankPool(context.Background(), sc, "deploy", layerHits())
	if reason == "" {
		t.Fatal("a broken answer must be a refusal")
	}
	if calls.Load() != 1 {
		t.Fatalf("a broken answer is not repeated, got %d calls", calls.Load())
	}
	if len(got) != 2 || got[0].CommandName != "find_symbol" {
		t.Fatalf("the pool must stay unchanged, got %+v", got)
	}
}
