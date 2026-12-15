package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// SEC-02: запрос длиннее searchMaxQueryBytes отклоняется до поиска и журнала,
// ровно максимальный принимается, а строка журнала остаётся ограниченной.
func TestSearchToolsQueryLengthLimit(t *testing.T) {
	dir := t.TempDir()
	h, err := stats.OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := catalogUpstream()
	var dialCalls atomic.Int32
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		dialCalls.Add(1)
		return upstream(ctx)
	}
	m.Stats = stats.NewRecorder("test", 8)
	m.Stats.SetHistory(h)
	defer m.Close()
	cs := clientFor(t, m.Server())

	tooLong := "find_symbol " + strings.Repeat("a", searchMaxQueryBytes+1)
	res := call(t, cs, "search_tools", map[string]any{"query": tooLong})
	if !res.IsError || !strings.Contains(resultText(t, res), "query:") {
		t.Fatalf("query %d байт должен быть отклонён, got %s", len(tooLong), resultText(t, res))
	}
	if got := dialCalls.Load(); got != 0 {
		t.Fatalf("отклонённый запрос поднял каталог downstream: dial=%d", got)
	}

	prefix := "find_symbol "
	maxQuery := prefix + strings.Repeat("я", (searchMaxQueryBytes-len(prefix))/2)
	if len(maxQuery) != searchMaxQueryBytes {
		t.Fatalf("подготовлен запрос %d байт вместо %d", len(maxQuery), searchMaxQueryBytes)
	}
	if res := call(t, cs, "search_tools", map[string]any{"query": maxQuery}); res.IsError {
		t.Fatalf("максимальный запрос %d байт отклонён: %s", len(maxQuery), resultText(t, res))
	}
	if got := dialCalls.Load(); got == 0 {
		t.Fatal("принятый запрос не прочитал каталог downstream: счётчик dial пуст")
	}

	// Защита в глубину: прямой вызов logQuery с запросом больше предела и
	// нечётной границей руны не пишет строку длиннее потолка и не рвёт UTF-8.
	oversized := "a" + strings.Repeat("я", searchMaxQueryBytes)
	m.logQuery(context.Background(), toolReq("search_tools", `{"query":"q"}`), oversized, "", 5, nil, "off", "", "off", "", 0)

	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "queries-"+time.Now().Format("2006-01-02")+".jsonl"))
	if err != nil {
		t.Fatalf("журнал запросов: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("строк в журнале = %d, ожидалось 2 (отклонённый запрос не пишется): %s", len(lines), b)
	}
	for i, line := range lines {
		if len(line) > searchMaxQueryBytes+512 {
			t.Fatalf("строка %d: %d байт, ожидалось не больше %d", i+1, len(line), searchMaxQueryBytes+512)
		}
		var got stats.QueryLine
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("строка %d не разбирается: %v", i+1, err)
		}
		if !utf8.ValidString(got.Query) {
			t.Fatalf("строка %d: запрос обрезан посередине руны", i+1)
		}
		if i == 0 && got.Query != maxQuery {
			t.Fatalf("максимальный запрос искажён: %d байт", len(got.Query))
		}
		if i == 1 && len(got.Query) > searchMaxQueryBytes {
			t.Fatalf("logQuery не обрезал запрос: %d байт", len(got.Query))
		}
	}
}
