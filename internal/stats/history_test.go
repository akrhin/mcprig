package stats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeRaw кладёт строки в сырой журнал указанного дня, как это делает
// процесс набора.
func writeRaw(t *testing.T, dir string, day time.Time, lines []rawLine) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "raw-"+day.Format(dayLayout)+".jsonl")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// fixNow фиксирует часы истории на полдень заданного дня: тест, который
// сверяет имя файла с today, не флакает, если прогон пересёк полночь.
func fixNow(t *testing.T, at time.Time) time.Time {
	t.Helper()
	old := timeNow
	timeNow = func() time.Time { return at }
	t.Cleanup(func() { timeNow = old })
	return at
}

// Ротация собирает day-файл из сырого журнала закончившихся суток.
func TestRotateBuildsDayFileFromRaw(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	yesterday := startOfDay(now).AddDate(0, 0, -1)
	raw := writeRaw(t, dir, yesterday, []rawLine{
		{Time: yesterday.Add(2 * time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 12},
		{Time: yesterday.Add(3 * time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 40, Failed: true},
		{Time: yesterday.Add(4 * time.Hour), Client: "claude", Server: "beta", Tool: "fetch", MS: 700},
	})

	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	df, err := readDayFile(filepath.Join(dir, "day-"+yesterday.Format(dayLayout)+".json"))
	if err != nil {
		t.Fatalf("day-файл: %v", err)
	}
	if len(df.Triples) != 2 {
		t.Fatalf("строк = %d, ожидалось 2: %+v", len(df.Triples), df.Triples)
	}
	echo := df.Triples[0]
	if echo.Server != "alpha" || echo.Tool != "echo" || echo.Client != "opencode" {
		t.Fatalf("порядок строк: %+v", df.Triples)
	}
	if echo.Calls != 2 || echo.Failures != 1 || echo.TotalMs != 52 || echo.LastMs != 40 {
		t.Fatalf("alpha/echo = %+v", echo)
	}
	if echo.Hist[histIndex(12)] != 1 || echo.Hist[histIndex(40)] != 1 {
		t.Fatalf("гистограмма: %v", echo.Hist)
	}
	// Корзины фиксированные: 12 мс — это ≤20, 40 мс — это ≤50.
	if echo.Hist[4] != 1 || echo.Hist[5] != 1 {
		t.Fatalf("корзины не совпали со схемой: %v", echo.Hist)
	}
	if _, err := os.Stat(raw); err != nil {
		t.Fatalf("сырой журнал вчерашних суток удалён: %v", err)
	}
	// Сегодняшних суток день ещё не закончился — day-файла быть не должно.
	if _, err := os.Stat(filepath.Join(dir, "day-"+startOfDay(now).Format(dayLayout)+".json")); err == nil {
		t.Fatal("day-файл собран для незакончившихся суток")
	}
}

// Ретенция: raw — сегодня + 7, day — 30, старше — только месяц.
func TestRotateRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	day10 := today.AddDate(0, 0, -10)
	day40 := today.AddDate(0, 0, -40)

	rawToday := writeRaw(t, dir, today, []rawLine{{Time: now.Add(-time.Minute), Client: "c", Server: "s", Tool: "t", MS: 5}})
	writeRaw(t, dir, day10, []rawLine{{Time: day10.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 30}})
	writeRaw(t, dir, day40, []rawLine{{Time: day40.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 300}})

	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	if _, err := os.Stat(rawToday); err != nil {
		t.Fatalf("сырой журнал сегодняшних суток удалён: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "raw-"+day10.Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("raw старше 7 суток остался: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "day-"+day10.Format(dayLayout)+".json")); err != nil {
		t.Fatalf("day-файл 10-суточной давности удалён: %v", err)
	}

	month := filepath.Join(dir, "month-"+day40.Format(monthLayout)+".json")
	if _, err := os.Stat(filepath.Join(dir, "day-"+day40.Format(dayLayout)+".json")); !os.IsNotExist(err) {
		t.Fatalf("day-файл 40-суточной давности остался: %v", err)
	}
	b, err := os.ReadFile(month)
	if err != nil {
		t.Fatalf("месячный файл: %v", err)
	}
	var mf monthFile
	if err := json.Unmarshal(b, &mf); err != nil {
		t.Fatal(err)
	}
	triples := mf.Days[day40.Format(dayLayout)]
	if len(triples) != 1 || triples[0].Calls != 1 || triples[0].TotalMs != 300 {
		t.Fatalf("свёртка в месяц: %+v", mf.Days)
	}

	// Повторная ротация не удваивает счётчики месяца.
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("повторный Rotate: %v", err)
	}
	b, err = os.ReadFile(month)
	if err != nil {
		t.Fatal(err)
	}
	mf = monthFile{}
	if err := json.Unmarshal(b, &mf); err != nil {
		t.Fatal(err)
	}
	if got := mf.Days[day40.Format(dayLayout)]; len(got) != 1 || got[0].Calls != 1 {
		t.Fatalf("повторная свёртка удвоила день: %+v", got)
	}
}

// Период 7d считает процентили по сырым значениям точно.
func TestQuery7dExactPercentiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	base := startOfDay(now)
	lines := make([]rawLine, 0, 100)
	for i := 1; i <= 100; i++ {
		lines = append(lines, rawLine{
			Time: base.Add(time.Duration(i) * time.Minute), Client: "opencode",
			Server: "alpha", Tool: "echo", MS: int64(i),
		})
	}
	writeRaw(t, dir, base, lines)

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period7d}, now)
	if res.Approximate {
		t.Fatal("7d должна быть точной")
	}
	if res.Totals.Calls != 100 || res.Totals.P50Ms != 50 || res.Totals.P95Ms != 95 {
		t.Fatalf("totals = %+v", res.Totals)
	}
	if len(res.Series) != 2 { // 100 минут с 00:00 — часы 00 и 01
		t.Fatalf("точек = %d: %+v", len(res.Series), res.Series)
	}
	if res.Series[0].T.Hour() != 0 || res.Series[0].Calls != 59 {
		t.Fatalf("первая точка = %+v", res.Series[0])
	}
	if len(res.Tools) != 1 || res.Tools[0].Server != "alpha" || res.Tools[0].Tool != "echo" {
		t.Fatalf("tools = %+v", res.Tools)
	}
	if len(res.Servers) != 1 || res.Servers[0].Server != "alpha" || len(res.Clients) != 1 {
		t.Fatalf("servers/clients = %+v / %+v", res.Servers, res.Clients)
	}
}

// Период 30d отвечает по гистограмме: процентиль — середина корзины.
func TestQuery30dApproximateFromHistogram(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	tenDaysAgo := today.AddDate(0, 0, -10)
	writeRaw(t, dir, tenDaysAgo, []rawLine{
		{Time: tenDaysAgo.Add(time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 12},
	})
	writeRaw(t, dir, today, []rawLine{
		{Time: now.Add(-time.Minute), Client: "opencode", Server: "alpha", Tool: "echo", MS: 12},
	})
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
	if !res.Approximate {
		t.Fatal("30d должна быть приблизительной")
	}
	if res.Totals.Calls != 2 {
		t.Fatalf("30d не добрала сырые сутки: %+v", res.Totals)
	}
	// 12 мс — корзина (11..20), середина 15.
	if res.Totals.P50Ms != 15 || res.Totals.P95Ms != 15 {
		t.Fatalf("процентили по гистограмме = %+v", res.Totals)
	}
}

// Архив читается из месячных файлов.
func TestQueryArchiveFromMonth(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	old := startOfDay(now).AddDate(0, 0, -40)
	writeRaw(t, dir, old, []rawLine{{Time: old.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 12, Failed: true}})
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if !res.Approximate || res.Totals.Calls != 1 || res.Totals.Failures != 1 {
		t.Fatalf("архив = %+v", res.Totals)
	}
	if len(res.Series) != 1 || res.Series[0].T.Month() != old.Month() {
		t.Fatalf("месячный ряд: %+v", res.Series)
	}
	if res.From.Equal(old) == false {
		t.Fatalf("from = %v, ожидалось %v", res.From, old)
	}
}

// set=all — это несколько каталогов в одном ответе.
func TestQueryMergesAllSets(t *testing.T) {
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	d1, d2 := t.TempDir(), t.TempDir()
	writeRaw(t, d1, today, []rawLine{{Time: now.Add(-time.Minute), Client: "opencode", Server: "a", Tool: "t", MS: 10}})
	writeRaw(t, d2, today, []rawLine{
		{Time: now.Add(-time.Minute), Client: "claude", Server: "b", Tool: "u", MS: 20, Failed: true},
		{Time: now.Add(-2 * time.Minute), Client: "claude", Server: "b", Tool: "u", MS: 30},
	})

	res := QuerySets([]Source{{Dir: d1}, {Dir: d2}}, Query{Period: PeriodToday}, now)
	if res.Totals.Calls != 3 || res.Totals.Failures != 1 {
		t.Fatalf("слияние: %+v", res.Totals)
	}
	if len(res.Clients) != 2 || len(res.Servers) != 2 || len(res.Tools) != 2 {
		t.Fatalf("разрезы: %+v %+v %+v", res.Clients, res.Servers, res.Tools)
	}
	if res.Totals.P95Ms != 20 { // 3 значения: индекс int(0.95*2) = 1
		t.Fatalf("p95 = %d, ожидалось 20", res.Totals.P95Ms)
	}
}

// Битая строка журнала не валит ни свёртку, ни запрос.
func TestBrokenJournalLinesAreSkipped(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	p := writeRaw(t, dir, today, []rawLine{{Time: now.Add(-time.Minute), Client: "c", Server: "s", Tool: "t", MS: 10}})
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"time\":\"не дата\"\nне json\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodToday}, now)
	if res.Totals.Calls != 1 {
		t.Fatalf("битые строки учтены: %+v", res.Totals)
	}
	if err := Rotate(dir, now.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("Rotate с битым журналом: %v", err)
	}
	df, err := readDayFile(filepath.Join(dir, "day-"+today.Format(dayLayout)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(df.Triples) != 1 || df.Triples[0].Calls != 1 {
		t.Fatalf("свёртка с битой строкой: %+v", df.Triples)
	}
}

// Файлы истории — 0600, каталог — 0700.
func TestHistoryFilesArePrivate(t *testing.T) {
	requirePOSIX(t, "права 0600/0700 не отражаются в Mode Windows")
	dir := filepath.Join(t.TempDir(), "stats")
	now := fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local))
	day := now.Format(dayLayout)
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	h.Record("opencode", "alpha", "echo", 12, nil)
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	raw := filepath.Join(dir, "raw-"+day+".jsonl")
	if info, err := os.Stat(raw); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("raw: %v, режим %v", err, info.Mode().Perm())
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("каталог: %v, режим %v", err, info.Mode().Perm())
	}

	if err := Rotate(dir, now.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "day-"+day+".json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("day: %v, режим %v", err, info.Mode().Perm())
	}
}

// Переполненный канал теряет строку и считает её, но не блокирует вызов.
func TestRecordDoesNotBlockWhenQueueIsFull(t *testing.T) {
	h := &History{ch: make(chan rawLine, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 5; i++ {
			h.Record("c", "s", "t", int64(i), nil)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Record заблокировался на полном канале")
	}
	if got := h.Dropped(); got != 4 {
		t.Fatalf("dropped = %d, ожидалось 4", got)
	}
}

// Записанный вызов читается обратно из сырого журнала, включая причину провала.
func TestRecordWritesRawLine(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	day := fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)).Format(dayLayout)
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	h.Record("opencode", "alpha", "echo", 12, errors.New("апстрим упал"))
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var lines []rawLine
	path := filepath.Join(dir, "raw-"+day+".jsonl")
	if err := scanRaw(path, func(l rawLine) { lines = append(lines, l) }); err != nil {
		t.Fatalf("scanRaw: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("строк = %d, ожидалась 1", len(lines))
	}
	l := lines[0]
	if l.Client != "opencode" || l.Server != "alpha" || l.Tool != "echo" || l.MS != 12 || !l.Failed {
		t.Fatalf("строка = %+v", l)
	}
	if l.Err != "апстрим упал" {
		t.Fatalf("err = %q, ожидался текст провала", l.Err)
	}
}

// Длинный текст ошибки режется до maxErrText, переводы строк становятся
// пробелами: строка журнала остаётся одной строкой JSONL.
func TestRecordTruncatesErrText(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	day := fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)).Format(dayLayout)
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	h.Record("opencode", "alpha", "echo", 12, errors.New("первая строка\nвторая\r\n"+strings.Repeat("я", 1000)))
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var lines []rawLine
	if err := scanRaw(filepath.Join(dir, "raw-"+day+".jsonl"), func(l rawLine) { lines = append(lines, l) }); err != nil {
		t.Fatalf("scanRaw: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("строк = %d, ожидалась 1", len(lines))
	}
	got := lines[0].Err
	if len(got) > maxErrText+len("…") {
		t.Fatalf("err %d байт, потолок %d", len(got), maxErrText)
	}
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "первая строка вторая ") {
		t.Fatalf("err = %q", got)
	}
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("перевод строки остался: %q", got)
	}
}

// Фильтры server/tool/client действуют и на totals, и на разрезы: чужая
// тройка не попадает никуда.
func TestQueryTodayFilters(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	writeRaw(t, dir, today, []rawLine{
		{Time: now.Add(-time.Minute), Client: "opencode", Server: "alpha", Tool: "echo", MS: 10},
		{Time: now.Add(-2 * time.Minute), Client: "claude", Server: "beta", Tool: "fetch", MS: 20, Failed: true},
	})

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodToday, Server: "alpha"}, now)
	if res.Totals.Calls != 1 || res.Totals.Failures != 0 || res.Totals.P95Ms != 10 {
		t.Fatalf("фильтр server: %+v", res.Totals)
	}
	if len(res.Servers) != 1 || res.Servers[0].Server != "alpha" || res.Servers[0].Calls != 1 {
		t.Fatalf("servers = %+v", res.Servers)
	}
	for _, row := range res.Tools {
		if row.Tool == "fetch" || row.Server == "beta" {
			t.Fatalf("в tools попал чужой сервер: %+v", row)
		}
	}
	for _, row := range res.Clients {
		if row.Client == "claude" {
			t.Fatalf("в clients попал чужой клиент: %+v", row)
		}
	}

	// Три фильтра вместе оставляют ровно одну тройку.
	res = QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodToday, Server: "alpha", Tool: "echo", Client: "opencode"}, now)
	if res.Totals.Calls != 1 || len(res.Tools) != 1 || len(res.Clients) != 1 {
		t.Fatalf("фильтр тройки: %+v %+v %+v", res.Totals, res.Tools, res.Clients)
	}

	// bucket=day на сегодняшних сутках — одна точка.
	res = QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodToday, Bucket: "day"}, now)
	if len(res.Series) != 1 || res.Series[0].Calls != 2 || !res.Series[0].T.Equal(today) {
		t.Fatalf("серия по дню: %+v", res.Series)
	}
}

// Два дня одного месяца живут в одном month-файле, и повторная ротация не
// удваивает ни один из них.
func TestRotateMonthKeepsTwoDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	d1 := today.AddDate(0, 0, -51) // 20 сентября
	d2 := today.AddDate(0, 0, -50) // 21 сентября
	writeRaw(t, dir, d1, []rawLine{{Time: d1.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 10}})
	writeRaw(t, dir, d2, []rawLine{{Time: d2.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 20}})

	for i := 0; i < 2; i++ {
		if err := Rotate(dir, now); err != nil {
			t.Fatalf("Rotate #%d: %v", i+1, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "month-"+d1.Format(monthLayout)+".json"))
	if err != nil {
		t.Fatalf("месячный файл: %v", err)
	}
	var mf monthFile
	if err := json.Unmarshal(b, &mf); err != nil {
		t.Fatal(err)
	}
	if len(mf.Days) != 2 {
		t.Fatalf("дней в месяце = %d: %+v", len(mf.Days), mf.Days)
	}
	for _, day := range []time.Time{d1, d2} {
		got := mf.Days[day.Format(dayLayout)]
		if len(got) != 1 || got[0].Calls != 1 {
			t.Fatalf("%s: %+v", day.Format(dayLayout), got)
		}
	}
}

// day-файл, который никто не свернул (набор остановили навсегда), архив
// обязан увидеть; день, уже лежащий в месячном файле, не считается дважды.
func TestArchiveSeesUnfoldedDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	day40 := today.AddDate(0, 0, -40)
	day50 := today.AddDate(0, 0, -50)

	writeDay := func(day time.Time, calls int64) {
		t.Helper()
		p := filepath.Join(dir, "day-"+day.Format(dayLayout)+".json")
		if err := writeJSONFile(p, dayFile{Day: day.Format(dayLayout), Triples: []Triple{
			{Client: "opencode", Server: "alpha", Tool: "echo", Calls: calls, TotalMs: 10 * calls},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	writeDay(day40, 1)
	writeDay(day50, 3)
	if err := foldMonth(dir, day40, []Triple{
		{Client: "opencode", Server: "alpha", Tool: "echo", Calls: 1, TotalMs: 10},
	}); err != nil {
		t.Fatal(err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if res.Totals.Calls != 4 {
		t.Fatalf("calls = %d, ожидалось 4 (1 из месяца + 3 из несвёрнутого дня)", res.Totals.Calls)
	}
	if !res.From.Equal(day50) {
		t.Fatalf("from = %s, ожидался самый ранний день %s", res.From, day50)
	}
}

type warnCounter struct{ n int }

func (h *warnCounter) Enabled(context.Context, slog.Level) bool { return true }
func (h *warnCounter) Handle(context.Context, slog.Record) error {
	h.n++
	return nil
}
func (h *warnCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnCounter) WithGroup(string) slog.Handler      { return h }

// Битый day-файл пропускается с предупреждением: остальные дни сворачиваются,
// сырой журнал старше RawDays убирается.
func TestRotateSkipsBrokenDay(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	broken := today.AddDate(0, 0, -45)
	good := today.AddDate(0, 0, -46)
	if err := os.WriteFile(filepath.Join(dir, "day-"+broken.Format(dayLayout)+".json"), []byte("{не json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(dir, "day-"+good.Format(dayLayout)+".json"), dayFile{
		Day:     good.Format(dayLayout),
		Triples: []Triple{{Client: "c", Server: "s", Tool: "t", Calls: 1, TotalMs: 5}},
	}); err != nil {
		t.Fatal(err)
	}
	old := today.AddDate(0, 0, -8)
	rawOld := writeRaw(t, dir, old, []rawLine{{Time: old.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 7}})

	count := &warnCounter{}
	if err := Rotate(dir, now, slog.New(count)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if count.n != 1 {
		t.Fatalf("предупреждений = %d, ожидалось 1", count.n)
	}
	if _, err := os.Stat(filepath.Join(dir, "day-"+broken.Format(dayLayout)+".json")); err != nil {
		t.Fatalf("битый day-файл удалён: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "month-"+good.Format(monthLayout)+".json")); err != nil {
		t.Fatalf("соседний день не свёрнут: %v", err)
	}
	if _, err := os.Stat(rawOld); !os.IsNotExist(err) {
		t.Fatalf("raw старше RawDays остался: %v", err)
	}
}

// TailFromDir отдаёт панели хвост и счётчики остановленного набора: две суток
// журнала, порядок по убыванию времени, лимит и пустой каталог.
func TestTailFromDir(t *testing.T) {
	dir := t.TempDir()
	today := startOfDay(fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)))
	yesterday := today.AddDate(0, 0, -1)
	writeRaw(t, dir, yesterday, []rawLine{
		{Time: yesterday.Add(10 * time.Hour), Client: "opencode", Server: "fs", Tool: "read", MS: 4},
		{Time: yesterday.Add(11 * time.Hour), Client: "opencode", Server: "fs", Tool: "read", MS: 8, Failed: true, Err: "boom"},
	})
	writeRaw(t, dir, today, []rawLine{
		{Time: today.Add(time.Hour), Client: "opencode", Server: "git", Tool: "status", MS: 20},
	})
	// Восьмые сутки назад — за окном period=7d, в ответ не попадают.
	writeRaw(t, dir, today.AddDate(0, 0, -RawDays), []rawLine{
		{Time: today.AddDate(0, 0, -RawDays).Add(time.Hour), Client: "opencode", Server: "old", Tool: "tail", MS: 500},
	})

	tail, counters, err := TailFromDir(dir, 2)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	if len(tail) != 2 {
		t.Fatalf("хвост = %d строк, ожидалось 2 (лимит)", len(tail))
	}
	if !tail[0].Time.Equal(today.Add(time.Hour)) || !tail[1].Time.Equal(yesterday.Add(11*time.Hour)) {
		t.Fatalf("порядок хвоста: %+v", tail)
	}
	// seq — место строки в журнале (день файла и номер строки), а не позиция в
	// скользящем окне: страница и полный журнал дают один и тот же курсор.
	if tail[0].Seq == 0 || tail[1].Seq == 0 || tail[0].Seq <= tail[1].Seq {
		t.Fatalf("seq страницы = %d,%d, ожидалось убывание", tail[0].Seq, tail[1].Seq)
	}
	again, _, err := TailFromDir(dir, 2)
	if err != nil {
		t.Fatalf("TailFromDir повторно: %v", err)
	}
	if again[0].Seq != tail[0].Seq || again[1].Seq != tail[1].Seq {
		t.Fatalf("seq плывёт между читками: %d,%d и %d,%d", tail[0].Seq, tail[1].Seq, again[0].Seq, again[1].Seq)
	}
	if tail[0].Tool != "status" || tail[1].Message != "boom" || !tail[1].Failed || tail[0].Failed {
		t.Fatalf("строки хвоста: %+v", tail)
	}

	if len(counters) != 2 || counters[0].Server != "fs" || counters[1].Server != "git" {
		t.Fatalf("счётчики: %+v", counters)
	}
	if c := counters[0]; c.Calls != 2 || c.Failures != 1 || c.TotalMs != 12 || c.P50Ms != 4 || c.P95Ms != 4 {
		t.Fatalf("агрегат fs/read: %+v", c)
	}
	if c := counters[1]; c.Calls != 1 || c.Failures != 0 || c.TotalMs != 20 {
		t.Fatalf("агрегат git/status: %+v", c)
	}

	tail, _, err = TailFromDir(dir, 10)
	if err != nil {
		t.Fatalf("TailFromDir без лимита: %v", err)
	}
	if len(tail) != 3 {
		t.Fatalf("без урезания: %d строк", len(tail))
	}
	if tail[0].Seq != again[0].Seq || tail[1].Seq != again[1].Seq {
		t.Fatalf("seq страницы не совпал с полным журналом: %d,%d и %d,%d",
			again[0].Seq, again[1].Seq, tail[0].Seq, tail[1].Seq)
	}

	empty, emptyCounters, err := TailFromDir(filepath.Join(dir, "нет"), 5)
	if err != nil {
		t.Fatalf("TailFromDir пустого каталога: %v", err)
	}
	if empty == nil || emptyCounters == nil || len(empty) != 0 || len(emptyCounters) != 0 {
		t.Fatalf("пустой каталог: tail=%v counters=%v", empty, emptyCounters)
	}
}

// Равные метки не ломают seq остановленного набора: две читки дают одинаковые
// номера, ни одна строка не делит номер с соседней, а порядок внутри равной
// метки остаётся файловым.
func TestTailFromDirEqualTimeSeqStable(t *testing.T) {
	dir := t.TempDir()
	today := startOfDay(fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)))
	tie := today.Add(time.Hour)
	lines := make([]rawLine, 0, 8)
	for i := 1; i <= 8; i++ {
		lines = append(lines, rawLine{
			Time: tie, Client: "opencode", Server: "fs",
			Tool: fmt.Sprintf("echo-%d", i), MS: int64(i),
		})
	}
	writeRaw(t, dir, today, lines)

	first, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	second, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir повторно: %v", err)
	}
	if len(first) != len(lines) || len(second) != len(lines) {
		t.Fatalf("хвост = %d и %d строк, ждали %d", len(first), len(second), len(lines))
	}
	seen := map[uint64]bool{}
	for i := range first {
		if first[i].Seq == 0 || seen[first[i].Seq] {
			t.Fatalf("seq[%d] = %d: номер пуст или повторён", i, first[i].Seq)
		}
		seen[first[i].Seq] = true
		if first[i].Seq != second[i].Seq || first[i].Tool != second[i].Tool {
			t.Fatalf("строка %d плывёт между читками: %+v и %+v", i, first[i], second[i])
		}
		if want := fmt.Sprintf("echo-%d", i+1); first[i].Tool != want {
			t.Fatalf("строка %d = %s, ждали %s: файловый порядок не сохранён", i, first[i].Tool, want)
		}
	}
}

// seq остановленного набора — день файла плюс номер строки: он не плывёт от
// рестарта набора и от сдвига скользящего окна через полночь.
func TestTailFromDirSeqStable(t *testing.T) {
	dir := t.TempDir()
	base := startOfDay(fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)))

	yesterday := base.AddDate(0, 0, -1)
	writeRaw(t, dir, yesterday, []rawLine{
		{Time: yesterday.Add(time.Hour), Client: "opencode", Server: "fs", Tool: "yesterday-1", MS: 1},
		{Time: yesterday.Add(2 * time.Hour), Client: "opencode", Server: "fs", Tool: "yesterday-2", MS: 2},
	})
	writeRaw(t, dir, base, []rawLine{
		{Time: base.Add(time.Hour), Client: "opencode", Server: "fs", Tool: "today-1", MS: 3},
		{Time: base.Add(2 * time.Hour), Client: "opencode", Server: "fs", Tool: "today-2", MS: 4},
	})
	// Самые старые сутки окна: после сдвига на день они из него выпадут.
	edge := base.AddDate(0, 0, -(RawDays - 1))
	writeRaw(t, dir, edge, []rawLine{
		{Time: edge.Add(time.Hour), Client: "opencode", Server: "fs", Tool: "edge", MS: 5},
	})

	seqByTool := func(tail []Call) map[string]uint64 {
		t.Helper()
		out := make(map[string]uint64, len(tail))
		for _, c := range tail {
			if seen, ok := out[c.Tool]; ok {
				t.Fatalf("%s пришёл дважды (seq %d и %d)", c.Tool, seen, c.Seq)
			}
			out[c.Tool] = c.Seq
		}
		return out
	}

	first, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	if len(first) != 5 {
		t.Fatalf("хвост = %d строк, ожидалось 5", len(first))
	}
	firstSeq := seqByTool(first)
	// Старшие сутки и поздняя строка файла — больший номер.
	if firstSeq["today-2"] <= firstSeq["today-1"] || firstSeq["today-1"] <= firstSeq["yesterday-2"] ||
		firstSeq["yesterday-2"] <= firstSeq["yesterday-1"] || firstSeq["yesterday-1"] <= firstSeq["edge"] {
		t.Fatalf("seq не растёт с днём и строкой файла: %v", firstSeq)
	}

	// Рестарт набора: те же файлы — те же номера строк.
	again, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	for tool, seq := range seqByTool(again) {
		if seq != firstSeq[tool] {
			t.Fatalf("после рестарта seq %s = %d, был %d", tool, seq, firstSeq[tool])
		}
	}

	// Журнал пополнился строкой в старейшем дне окна: номера уже прочитанных
	// строк не съезжают, как это было с позиционным seq.
	writeRaw(t, dir, edge, []rawLine{
		{Time: edge.Add(2 * time.Hour), Client: "opencode", Server: "fs", Tool: "edge-2", MS: 6},
	})
	grown, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	grownSeq := seqByTool(grown)
	if len(grown) != 6 {
		t.Fatalf("после пополнения журнала хвост = %d строк, ожидалось 6", len(grown))
	}
	for _, tool := range []string{"today-2", "today-1", "yesterday-2", "yesterday-1", "edge"} {
		if grownSeq[tool] != firstSeq[tool] {
			t.Fatalf("после пополнения журнала seq %s = %d, был %d", tool, grownSeq[tool], firstSeq[tool])
		}
	}

	// Полночь: окно today..today-6 сдвинулось на сутки, edge выпал, но номера
	// оставшихся строк не изменились.
	timeNow = func() time.Time { return base.AddDate(0, 0, 1).Add(12 * time.Hour) }
	shifted, _, err := TailFromDir(dir, 0)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	shiftedSeq := seqByTool(shifted)
	if len(shifted) != 4 || shiftedSeq["edge"] != 0 {
		t.Fatalf("после полуночи хвост = %d строк (edge=%d), ожидалось 4 без edge", len(shifted), shiftedSeq["edge"])
	}
	for tool, seq := range shiftedSeq {
		if seq != firstSeq[tool] {
			t.Fatalf("после полуночи seq %s = %d, был %d", tool, seq, firstSeq[tool])
		}
	}
}

// Строка, отправленная вокруг Close, не теряется молча: она либо попадает в
// журнал, либо видна в Dropped. Флаг под тем же локом, что и отправка, убирает
// дребезг «каналы пусты» → return, в котором строка исчезала.
func TestRecordAroundCloseIsNeverLost(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	day := fixNow(t, time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)).Format(dayLayout)
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}

	const total = 200
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			h.Record("c", "s", "t", int64(i), nil)
		}(i)
	}
	// Закрытие идёт навстречу записи, а не после неё.
	go func() { _ = h.Close() }()
	wg.Wait()
	if err := h.Close(); err != nil {
		t.Fatalf("повторное Close: %v", err)
	}

	written := 0
	path := filepath.Join(dir, "raw-"+day+".jsonl")
	if err := scanRaw(path, func(rawLine) { written++ }); err != nil && !os.IsNotExist(err) {
		t.Fatalf("scanRaw: %v", err)
	}
	if got := int64(written) + h.Dropped(); got != total {
		t.Fatalf("записано %d, брошено %d, всего %d из %d", written, h.Dropped(), got, total)
	}

	// Запись после Close не паникует и считается брошенной.
	before := h.Dropped()
	h.Record("c", "s", "t", 1, nil)
	h.RecordQuery(QueryLine{Query: "q"})
	if got := h.Dropped() - before; got != 2 {
		t.Fatalf("после Close брошено %d строк, ожидалось 2", got)
	}
}
