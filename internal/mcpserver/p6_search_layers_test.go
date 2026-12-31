package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// H3: a fresh process that loads the catalog vectors from the disk cache must
// actually score with them — a query whose only match is semantic returns the
// candidate, not an empty applied answer.
func TestP6DenseAfterDiskCacheLoadReturnsSemanticCandidate(t *testing.T) {
	dir := t.TempDir()
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			http.NotFound(w, r)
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
			vec := []float64{0, 1}
			if strings.Contains(text, "Find a symbol") || strings.Contains(text, "celestial") {
				vec = []float64{1, 0}
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(embed.Close)

	cfg := &config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search: &config.Search{
			EmbeddingsEndpoint: embed.URL,
			EmbeddingsModel:    "test-embed",
			VectorCache:        dir,
		},
	}
	first := New(cfg, "test", nil)
	if got := searchOnce(t, first, "celestial bearing"); got.Dense != "warming" {
		t.Fatalf("first process must warm, got %q / %q", got.Dense, got.DenseError)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		first.searchVecs.mu.Lock()
		warming := len(first.searchVecs.warming)
		first.searchVecs.mu.Unlock()
		files, _ := os.ReadDir(dir)
		if warming == 0 && len(files) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("warm/disk cache did not finish: warming=%d files=%d", warming, len(files))
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = first.Close()

	second := New(cfg, "test", nil)
	defer second.Close()
	out := searchOnce(t, second, "celestial bearing")
	if out.Dense != "applied" {
		t.Fatalf("after restart dense must be applied from disk, got %q / %q", out.Dense, out.DenseError)
	}
	found := false
	for _, hit := range out.Results {
		if hit.Server == "alpha" && hit.CommandName == "find_symbol" {
			found = true
		}
	}
	if !found {
		t.Fatalf("semantic-only candidate missing after disk cache load: %+v", out.Results)
	}
}

// writePartialAndStall answers 200 + partial JSON body, flushes, and waits for
// the client to drop the request (ctx timeout). Before H6 bodyBytes swallowed
// the read error, so the truncated JSON looked like an unreadable answer and
// opened a pause.
func writePartialAndStall(w http.ResponseWriter, r *http.Request, partial string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, partial)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-r.Context().Done():
	case <-timer.C:
	}
}

// H6: a read timeout on a 200 partial rerank body is classified as a timeout:
// unavailable with таймаут, no pause, next search hits the model again.
func TestP6RerankBodyReadTimeoutNoPause(t *testing.T) {
	var calls atomic.Int32
	rerank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		n := calls.Add(1)
		if n == 1 {
			writePartialAndStall(w, r, `{"answers":{"pick":`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"pick": map[string]any{"choice": "alpha/find_symbol"}},
		})
	}))
	t.Cleanup(rerank.Close)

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

	first := searchOnce(t, m, "find a symbol in code")
	if first.Rerank != "unavailable" || !strings.Contains(first.RerankError, "таймаут") {
		t.Fatalf("partial body timeout must be unavailable with таймаут, got %q / %q", first.Rerank, first.RerankError)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("timeout must not retry, calls=%d", got)
	}
	if paused := m.rerankPaused(); paused != "" {
		t.Fatalf("body read timeout opened a rerank pause: %q", paused)
	}

	second := searchOnce(t, m, "find a symbol in code")
	if second.Rerank != "applied" {
		t.Fatalf("next search must call the model immediately, got %q / %q (calls=%d)", second.Rerank, second.RerankError, calls.Load())
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
	if len(second.Results) == 0 || second.Results[0].CommandName != "find_symbol" {
		t.Fatalf("rerank choice not applied: %+v", second.Results)
	}
}

// H6: a query-embedding read timeout on a 200 partial body classifies as
// timeout too: dense unavailable with таймаут, no pause, next search applies.
func TestP6EmbedBodyReadTimeoutNoPause(t *testing.T) {
	var calls atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		n := calls.Add(1)
		if n == 1 {
			writePartialAndStall(w, r, `{"data":[`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float64{1, 0}}},
		})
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

	catalog := []catalogDoc{
		{server: "alpha", tool: &mcp.Tool{Name: "find_symbol", Description: "Find a symbol in the code and return its body."}},
		{server: "alpha", tool: &mcp.Tool{Name: "deploy_project", Description: "Redeploy a docker project on the host."}},
	}
	m.searchVecs.mu.Lock()
	m.searchVecs.docs = map[string][]float32{"alpha/find_symbol": {1, 0}, "alpha/deploy_project": {0, 1}}
	m.searchVecs.fingerprint = denseFingerprint(sc, catalog)
	m.searchVecs.mu.Unlock()

	first := searchOnce(t, m, "find a symbol in code")
	if first.Dense != "unavailable" || !strings.Contains(first.DenseError, "таймаут") {
		t.Fatalf("partial embed body timeout must be unavailable with таймаут, got %q / %q", first.Dense, first.DenseError)
	}
	m.searchVecs.mu.Lock()
	attempts, blocked := m.searchVecs.attempts, m.searchVecs.blocked()
	m.searchVecs.mu.Unlock()
	if attempts != 0 || blocked {
		t.Fatalf("embed read timeout opened a pause: attempts=%d blocked=%v", attempts, blocked)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("timeout must not retry, calls=%d", got)
	}

	second := searchOnce(t, m, "find a symbol in code")
	if second.Dense != "applied" {
		t.Fatalf("next search must embed immediately, got %q / %q", second.Dense, second.DenseError)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
}
