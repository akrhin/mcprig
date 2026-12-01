package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// Один вызов search_tools — одна строка журнала: текст запроса, выбор и
// состояние конвейера. Параметров инструментов в строке нет.
func TestSearchToolsLogsQuery(t *testing.T) {
	dir := t.TempDir()
	h, err := stats.OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := catalogUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	m.Stats = stats.NewRecorder("test", 8)
	m.Stats.SetHistory(h)
	defer m.Close()
	cs := clientFor(t, m.Server())

	want := "find a \"symbol\"\nin code"
	res := call(t, cs, "search_tools", map[string]any{"query": want, "limit": 2})
	if res.IsError {
		t.Fatalf("search: %s", resultText(t, res))
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	file := filepath.Join(dir, "queries-"+time.Now().Format("2006-01-02")+".jsonl")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("журнал запросов: %v", err)
	}
	line := strings.TrimSpace(string(b))
	if strings.Contains(line, "name_path_pattern") || strings.Contains(line, "project") {
		t.Fatalf("в журнале оказались параметры инструмента: %s", line)
	}

	var got stats.QueryLine
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("строка журнала не разбирается: %v (%s)", err, line)
	}
	if got.Query != want {
		t.Fatalf("query = %q, ожидалось %q", got.Query, want)
	}
	if got.Client != "test-client/test" {
		t.Fatalf("client = %q, ожидалось метку клиента из _meta", got.Client)
	}
	if got.Limit != 2 || got.Hits == 0 || got.Server != "" {
		t.Fatalf("limit/hits/server = %d/%d/%q", got.Limit, got.Hits, got.Server)
	}
	if len(got.Top) == 0 || got.Top[0] != [2]string{"alpha", "find_symbol"} {
		t.Fatalf("top = %v", got.Top)
	}
	if len(got.Top) > 3 {
		t.Fatalf("top длиннее трёх: %v", got.Top)
	}
	if got.Dense != "off" || got.Rerank != "off" || got.MS < 0 {
		t.Fatalf("состояние конвейера = %s/%s, ms = %d", got.Dense, got.Rerank, got.MS)
	}
}

// Статистика выключена — журнала нет: ни без счётчиков совсем, ни когда
// счётчики живут только в памяти.
func TestQueriesLogDisabled(t *testing.T) {
	dir := t.TempDir()
	h, err := stats.OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := catalogUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())

	if res := call(t, cs, "search_tools", map[string]any{"query": "find a symbol in code"}); res.IsError {
		t.Fatalf("search без счётчиков: %s", resultText(t, res))
	}
	m.Stats = stats.NewRecorder("test", 8) // статистика только в памяти
	if res := call(t, cs, "search_tools", map[string]any{"query": "find a symbol in code"}); res.IsError {
		t.Fatalf("search с памятью без истории: %s", resultText(t, res))
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	files, _ := filepath.Glob(filepath.Join(dir, "queries-*.jsonl"))
	if len(files) != 0 {
		t.Fatalf("выключенная статистика не должна писать журнал, got %v", files)
	}
}

// Ключ решалки не уходит в журнал даже когда отказ модели его эхом повторяет:
// в строке запроса остаётся вычищенная причина, как и в ответе.
func TestSearchToolsQueryLogHidesRerankKey(t *testing.T) {
	const key = "sk-rerank-secret-1234"
	dir := t.TempDir()
	h, err := stats.OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	embed := embeddingsUpstream(t)
	rerank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"bad key: Authorization: Bearer `+key+`"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(rerank.Close)
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search: &config.Search{
			EmbeddingsEndpoint: embed.URL,
			EmbeddingsModel:    "test-embed",
			RerankEndpoint:     rerank.URL,
			RerankModel:        "test-rerank",
			RerankKey:          key,
		},
	}, "test", nil)
	m.Stats = stats.NewRecorder("test", 8)
	m.Stats.SetHistory(h)
	defer m.Close()
	warmDense(t, m, "find a symbol in code")

	out := searchOnce(t, m, "find a symbol in code")
	if out.Rerank != "unavailable" {
		t.Fatalf("отказ решалки не замечен: %q", out.Rerank)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	file := filepath.Join(dir, "queries-"+time.Now().Format("2006-01-02")+".jsonl")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("журнал запросов: %v", err)
	}
	if strings.Contains(string(b), key) {
		t.Fatalf("ключ решалки попал в журнал: %s", b)
	}
	if !strings.Contains(string(b), "rerank_error") || !strings.Contains(string(b), "500") {
		t.Fatalf("в журнале нет причины отказа решалки: %s", b)
	}
}
