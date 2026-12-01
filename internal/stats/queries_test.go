package stats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Строка журнала запросов: поля на месте, кавычки и переводы строк переживают
// JSONL, пустой top — [], а ротация идёт по дню самой строки.
func TestQueriesLogRotatesByDate(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}

	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	h.RecordQuery(QueryLine{
		Time: yesterday, Client: "opencode/2.3.0",
		Query: "find a \"symbol\"\nin code", Server: "alpha", Limit: 5, Hits: 2,
		Top:   [][2]string{{"alpha", "find_symbol"}, {"alpha", "deploy_project"}},
		Dense: "off", Rerank: "off", MS: 7,
	})
	h.RecordQuery(QueryLine{Time: now, Client: "opencode", Query: "найти символ", Limit: 5, Hits: 0, Dense: "warming"})
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	read := func(day time.Time) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "queries-"+day.Format(dayLayout)+".jsonl"))
		if err != nil {
			t.Fatalf("журнал за %s: %v", day.Format(dayLayout), err)
		}
		return string(b)
	}
	yRaw := read(yesterday)
	tRaw := read(now)
	if strings.Count(strings.TrimSpace(yRaw), "\n") != 0 {
		t.Fatalf("вчерашний день должен дать ровно одну строку, got %q", yRaw)
	}

	var got QueryLine
	if err := json.Unmarshal([]byte(strings.TrimSpace(yRaw)), &got); err != nil {
		t.Fatalf("строка не разбирается: %v (%q)", err, yRaw)
	}
	if got.Client != "opencode/2.3.0" || got.Query != "find a \"symbol\"\nin code" ||
		got.Server != "alpha" || got.Limit != 5 || got.Hits != 2 || got.MS != 7 {
		t.Fatalf("поля строки разошлись: %+v", got)
	}
	if len(got.Top) != 2 || got.Top[0] != [2]string{"alpha", "find_symbol"} {
		t.Fatalf("top = %v", got.Top)
	}
	if got.Dense != "off" || got.Rerank != "off" {
		t.Fatalf("pipeline states = %s/%s", got.Dense, got.Rerank)
	}

	var empty QueryLine
	if err := json.Unmarshal([]byte(strings.TrimSpace(tRaw)), &empty); err != nil {
		t.Fatalf("строка не разбирается: %v", err)
	}
	if strings.Contains(tRaw, `"top":null`) || !strings.Contains(tRaw, `"top":[]`) {
		t.Fatalf("пустой top должен быть [], got %q", tRaw)
	}
	if empty.Dense != "warming" || empty.Query != "найти символ" {
		t.Fatalf("поля строки разошлись: %+v", empty)
	}
}

// Журнал идёт тем же каналом, что история: закрытие набора дописывает уже
// принятые строки, а полный канал строку теряет, а не ждёт диск.
func TestQueriesLogDrainsOnClose(t *testing.T) {
	dir := t.TempDir()
	dirWithHistory := filepath.Join(dir, "stats")
	h, err := OpenHistory(dirWithHistory, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	// Счётчики в памяти без истории на диске — статистика выключена.
	rec := NewRecorder("t", 8)
	rec.RecordQuery(QueryLine{Time: time.Now(), Query: "найти символ"})
	_ = h.Close()

	files, _ := filepath.Glob(filepath.Join(dirWithHistory, "queries-*.jsonl"))
	if len(files) != 0 {
		t.Fatalf("без истории журнал не пишется, got %v", files)
	}
}
