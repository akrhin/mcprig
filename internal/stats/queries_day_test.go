package stats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// §7: смена дня сбрасывает суточный бюджет журнала запросов. day1 в 23:00
// заливается до dropped, затем day2 (+24h) пишет свой файл, не наследуя
// исчерпанный бюджет: каждый файл в пределах бюджета, все dropped — day1.
func TestQueriesLogBudgetResetsOnNextDay(t *testing.T) {
	old := queryMaxDailyBytes
	queryMaxDailyBytes = 512
	t.Cleanup(func() { queryMaxDailyBytes = old })

	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}

	now := time.Now()
	day1 := time.Date(now.Year(), now.Month(), now.Day(), 23, 0, 0, 0, time.Local).AddDate(0, 0, -1)
	day2 := day1.Add(24 * time.Hour)
	day1Line := QueryLine{Time: day1, Query: strings.Repeat("я", 100), Dense: "off", Rerank: "off", MS: 1}
	day2Line := QueryLine{Time: day2, Query: "q", Dense: "off", Rerank: "off", MS: 1}

	// day1: в 512 байт влезает одна строка, остальные отбрасываются.
	const day1Count = 20
	for i := 0; i < day1Count; i++ {
		h.RecordQuery(day1Line)
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.Dropped() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("day1 не упёрся в суточный бюджет")
		}
		time.Sleep(2 * time.Millisecond)
	}

	const day2Count = 2
	for i := 0; i < day2Count; i++ {
		h.RecordQuery(day2Line)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	read := func(day time.Time) []QueryLine {
		t.Helper()
		p := filepath.Join(dir, "queries-"+day.Format(dayLayout)+".jsonl")
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("журнал за %s: %v", day.Format(dayLayout), err)
		}
		if info.Size() == 0 || info.Size() > queryMaxDailyBytes {
			t.Fatalf("размер %s = %d, ожидался в пределах (0, %d]", filepath.Base(p), info.Size(), queryMaxDailyBytes)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("чтение %s: %v", filepath.Base(p), err)
		}
		var out []QueryLine
		for _, raw := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var l QueryLine
			if err := json.Unmarshal([]byte(raw), &l); err != nil {
				t.Fatalf("строка %s не разбирается: %v (%q)", filepath.Base(p), err, raw)
			}
			out = append(out, l)
		}
		return out
	}
	lines1 := read(day1)
	lines2 := read(day2)
	if len(lines1) == 0 || len(lines1) >= day1Count {
		t.Fatalf("day1 записано %d из %d — бюджет не сработал", len(lines1), day1Count)
	}
	if len(lines2) != day2Count {
		t.Fatalf("day2 записано %d из %d — бюджет дня не сбросился", len(lines2), day2Count)
	}
	for _, l := range lines2 {
		if l.Time.Format(dayLayout) != day2.Format(dayLayout) || l.Query != "q" {
			t.Fatalf("day2 строка: %+v", l)
		}
	}
	if got, want := h.Dropped(), int64(day1Count-len(lines1)); got != want {
		t.Fatalf("dropped = %d, ожидалось %d (только переполнение day1)", got, want)
	}
}
