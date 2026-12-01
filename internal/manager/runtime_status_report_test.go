package manager

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
)

// Отчёт процесса набора (prewarm, search, servers) панель пересказывает как
// есть, но только у живого набора: файл прошлого запуска — вчерашние цифры.
func TestRuntimeStatusKeepsProcessReportOnlyWhileRunning(t *testing.T) {
	rt := NewRuntime(t.TempDir(), "/bin/true", "", nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	set := &registry.Set{ID: "rep", Port: freePort(t)}
	path := RuntimeStatusPath(rt.dataDir, set.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"prewarm":false,"search":{"rerank_model":"decider"},"servers":[{"name":"alpha","live":true}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rt.mu.Lock()
	rt.procs[set.ID] = &process{pid: os.Getpid(), startedAt: time.Now(), done: make(chan struct{})}
	rt.mu.Unlock()

	st := rt.status(set)
	if !st.Running {
		t.Fatalf("набор не считается живым: %+v", st)
	}
	assertRawJSON(t, "prewarm", st.Prewarm, false)
	assertRawJSONMap(t, "search", st.Search, "rerank_model", "decider")
	assertRawJSONMap(t, "servers", st.Servers, "name", "alpha")

	// Процесс вышел: файл остался, но его поля больше не отчёт.
	rt.mu.Lock()
	rt.procs[set.ID].exited = true
	rt.mu.Unlock()
	st = rt.status(set)
	if st.Running {
		t.Fatal("вышедший процесс считается живым")
	}
	if st.Prewarm != nil || st.Search != nil || st.Servers != nil {
		t.Fatalf("отчёт мёртвого набора ушёл в статус: %s / %s / %s", st.Prewarm, st.Search, st.Servers)
	}
}

func assertRawJSON(t *testing.T, field string, raw json.RawMessage, want any) {
	t.Helper()
	if raw == nil {
		t.Fatalf("%s пуст", field)
	}
	var got any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s не разбирается: %v (%s)", field, err, raw)
	}
	if got != want {
		t.Fatalf("%s = %v, ожидалось %v", field, got, want)
	}
}

func assertRawJSONMap(t *testing.T, field string, raw json.RawMessage, key, want string) {
	t.Helper()
	if raw == nil {
		t.Fatalf("%s пуст", field)
	}
	if !strings.Contains(string(raw), `"`+key+`"`) || !strings.Contains(string(raw), want) {
		t.Fatalf("%s потерял %s=%s: %s", field, key, want, raw)
	}
}
