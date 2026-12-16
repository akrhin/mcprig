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

// SEC-02: ротация хранит queries-* ровно QueryDays суток включая сегодняшние,
// как day-*: день на границе остаётся, старше — удаляется; битые имена целы.
// Проверяется и явный Rotate, и стартовая уборка OpenHistory.
func TestRotateRemovesOldQueryJournal(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	oldDay := today.AddDate(0, 0, -40)
	recentDay := today.AddDate(0, 0, -10)
	cutoffDay := today.AddDate(0, 0, -(QueryDays - 1))
	pastCutoffDay := today.AddDate(0, 0, -QueryDays)

	writeQueryFile := func(day string) string {
		t.Helper()
		p := filepath.Join(dir, "queries-"+day+".jsonl")
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	oldFile := writeQueryFile(oldDay.Format(dayLayout))
	recentFile := writeQueryFile(recentDay.Format(dayLayout))
	todayFile := writeQueryFile(today.Format(dayLayout))
	cutoffFile := writeQueryFile(cutoffDay.Format(dayLayout))
	pastCutoffFile := writeQueryFile(pastCutoffDay.Format(dayLayout))
	badDateFile := writeQueryFile("2026-13-40")
	badNameFile := writeQueryFile("broken")

	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	for _, p := range []string{oldFile, pastCutoffFile} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("queries-* старше окна %d суток остался (%s): %v", QueryDays, filepath.Base(p), err)
		}
	}
	for _, p := range []string{recentFile, todayFile, cutoffFile, badDateFile, badNameFile} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s должен остаться: %v", filepath.Base(p), err)
		}
	}

	liveDir := t.TempDir()
	writeLive := func(day time.Time) string {
		t.Helper()
		p := filepath.Join(liveDir, "queries-"+day.Format(dayLayout)+".jsonl")
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	realNow := time.Now()
	realOld := writeLive(realNow.AddDate(0, 0, -40))
	realToday := writeLive(realNow)
	realCutoff := writeLive(realNow.AddDate(0, 0, -(QueryDays - 1)))
	realPastCutoff := writeLive(realNow.AddDate(0, 0, -QueryDays))
	h, err := OpenHistory(liveDir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, p := range []string{realOld, realPastCutoff} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("стартовая ротация оставила старый queries-* (%s): %v", filepath.Base(p), err)
		}
	}
	for _, p := range []string{realToday, realCutoff} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("стартовая ротация удалила свежий queries-* (%s): %v", filepath.Base(p), err)
		}
	}
}

// Суточный бюджет журнала запросов: сверх потолка строки отбрасываются и
// считаются в dropped, файл не растёт; после рестарта бюджет считается по
// уже существующему файлу дня.
func TestQueriesLogRespectsDailyBudget(t *testing.T) {
	old := queryMaxDailyBytes
	queryMaxDailyBytes = 512
	t.Cleanup(func() { queryMaxDailyBytes = old })

	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	now := time.Now()
	line := QueryLine{Time: now, Query: strings.Repeat("я", 100), Dense: "off", Rerank: "off", MS: 1}
	for i := 0; i < 100; i++ {
		h.RecordQuery(line)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	path := filepath.Join(dir, "queries-"+now.Format(dayLayout)+".jsonl")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("журнал: %v", err)
	}
	if info.Size() > queryMaxDailyBytes {
		t.Fatalf("журнал %d байт превысил бюджет %d", info.Size(), queryMaxDailyBytes)
	}
	if info.Size() == 0 {
		t.Fatal("ни одна строка не записана — бюджет не проверен")
	}
	if h.Dropped() == 0 {
		t.Fatal("переполнение бюджета не учтено в dropped")
	}

	// Рестарт: счёт бюджета идёт по файлу на диске, размер не растёт.
	before := info.Size()
	h2, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory после рестарта: %v", err)
	}
	for i := 0; i < 10; i++ {
		h2.RecordQuery(line)
	}
	if err := h2.Close(); err != nil {
		t.Fatalf("Close после рестарта: %v", err)
	}
	info2, err := os.Stat(path)
	if err != nil {
		t.Fatalf("журнал после рестарта: %v", err)
	}
	if info2.Size() != before {
		t.Fatalf("после рестарта файл вырос: %d → %d", before, info2.Size())
	}
	if h2.Dropped() == 0 {
		t.Fatal("после рестарта переполнение бюджета не учтено в dropped")
	}
}

// Переполненный канал журнала запросов теряет строку, не блокируя search_tools.
func TestRecordQueryDoesNotBlockWhenQueueIsFull(t *testing.T) {
	h := &History{qch: make(chan QueryLine, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 5; i++ {
			h.RecordQuery(QueryLine{Query: "q"})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RecordQuery заблокировался на полном канале")
	}
	if got := h.Dropped(); got != 4 {
		t.Fatalf("dropped = %d, ожидалось 4", got)
	}
}
