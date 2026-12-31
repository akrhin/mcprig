package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// M4: a background prewarm vector timeout must end the warming state (status
// stops saying warming) without opening the backoff pause.
func TestP6PrewarmVectorTimeoutLeavesNoWarmingNoPause(t *testing.T) {
	var hang atomic.Bool
	hang.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hang.Load() {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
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
		for i := range in.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	swapSearchHTTP(t, &http.Client{Timeout: 150 * time.Millisecond})

	cfg := &config.Config{
		Search: &config.Search{
			EmbeddingsEndpoint: srv.URL,
			EmbeddingsModel:    "test",
			VectorCache:        t.TempDir(),
		},
		Servers: []*config.Server{{Name: "a", Command: []string{"x"}, Enabled: true}},
	}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	m.noteContact("tools/list")
	deadline := time.Now().Add(5 * time.Second)
	sawWarming := false
	for time.Now().Before(deadline) {
		m.writeStatus()
		st := readStatus(t, path)
		if st.Search != nil && st.Search.Vectors == "warming" {
			sawWarming = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !sawWarming {
		t.Fatal("prewarm never reported vectors warming")
	}

	deadline = time.Now().Add(2 * time.Second)
	vectors := ""
	for time.Now().Before(deadline) {
		m.writeStatus()
		st := readStatus(t, path)
		if st.Search != nil && st.Search.Vectors != "warming" {
			vectors = st.Search.Vectors
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if vectors != "off" {
		t.Fatalf("after vector timeout векторы = %q, want off (stuck warming)", vectors)
	}
	m.searchVecs.mu.Lock()
	attempts, blocked := m.searchVecs.attempts, m.searchVecs.blocked()
	m.searchVecs.mu.Unlock()
	if attempts != 0 || blocked {
		t.Fatalf("prewarm vector timeout opened a pause: attempts=%d blocked=%v", attempts, blocked)
	}

	hang.Store(false)
	if again := searchOnce(t, m, "find a symbol in code"); again.Dense != "warming" {
		t.Fatalf("next search must warm immediately, got %q / %q", again.Dense, again.DenseError)
	}
	waitDenseReady(t, m)
	if out := searchOnce(t, m, "find a symbol in code"); out.Dense != "applied" {
		t.Fatalf("healthy warm did not reach applied: %q / %q", out.Dense, out.DenseError)
	}
}

// M12: two servers with different fingerprints run one warm each; repeating a
// search for a fingerprint that is already warming must not launch a duplicate.
func TestP6NoDuplicateWarmForRunningFingerprint(t *testing.T) {
	arrived := make(chan string, 16)
	release := make(chan struct{})
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		arrived <- strings.Join(in.Input, "|")
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		data := make([]map[string]any, len(in.Input))
		for i := range in.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(embed.Close)

	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha"), stdio("beta")},
		Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "test-embed"},
	}, "test", nil)
	up := catalogUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return up(ctx)
	}
	var closeOnce sync.Once
	closeRelease := func() { closeOnce.Do(func() { close(release) }) }
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(closeRelease) // runs first: unblocks handlers before Close

	cs := clientFor(t, m.Server())
	search := func(server string) {
		t.Helper()
		res := call(t, cs, "search_tools", map[string]any{"query": "find a symbol in code", "server": server})
		if res.IsError {
			t.Fatalf("search %s: %s", server, resultText(t, res))
		}
	}
	waitArrival := func() string {
		t.Helper()
		select {
		case label := <-arrived:
			return label
		case <-time.After(3 * time.Second):
			t.Fatal("warm did not reach the embeddings endpoint")
			return ""
		}
	}

	search("alpha")
	if label := waitArrival(); !strings.Contains(label, "alpha") {
		t.Fatalf("first warm label = %q, want alpha catalog", label)
	}
	search("beta")
	if label := waitArrival(); !strings.Contains(label, "beta") {
		t.Fatalf("second warm label = %q, want beta catalog", label)
	}
	search("alpha")
	select {
	case dup := <-arrived:
		t.Fatalf("duplicate background warm launched for running alpha fingerprint: %q", dup)
	case <-time.After(300 * time.Millisecond):
	}

	closeRelease()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.searchVecs.mu.Lock()
		n := len(m.searchVecs.warming)
		m.searchVecs.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("warms did not finish: warming=%d", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
