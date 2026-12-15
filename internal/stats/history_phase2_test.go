package stats

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Существующий, но нечитаемый/битый файл истории попадает в Result.Errors и
// ошибку TailFromDir, а не выглядит как ноль вызовов; рядом лежащие валидные
// файлы при этом дают свои данные (частичный успех).
func TestPhase2HistoryReadErrorsAreVisible(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = oldNow })
	today := startOfDay(now)
	yesterday := today.AddDate(0, 0, -1)

	// Битый day-файл сегодня и валидный day-файл вчера: ошибка видна, а
	// вчерашние данные не теряются.
	todayDay := filepath.Join(dir, "day-"+today.Format(dayLayout)+".json")
	if err := os.WriteFile(todayDay, []byte("{битый json"), 0o600); err != nil {
		t.Fatal(err)
	}
	writePhase2Day(t, dir, yesterday, []Triple{{
		Client: "opencode", Server: "fs", Tool: "valid", Calls: 1, TotalMs: 5, LastMs: 5,
	}})
	res := QuerySets([]Source{{Set: "one", Dir: dir}}, Query{Period: Period30d}, now)
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "day-"+today.Format(dayLayout)) {
		t.Fatalf("битый day-файл не попал в Errors: %+v", res.Errors)
	}
	if res.Totals.Calls != 1 || len(res.Tools) != 1 || res.Tools[0].Tool != "valid" {
		t.Fatalf("валидный day рядом с битым потерян: %+v", res.Totals)
	}
	if err := os.Remove(todayDay); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "day-"+yesterday.Format(dayLayout)+".json")); err != nil {
		t.Fatal(err)
	}

	// Битый month-файл в архиве и валидный другой месяц: ошибка и данные.
	corruptMonth := filepath.Join(dir, "month-"+today.Format(monthLayout)+".json")
	if err := os.WriteFile(corruptMonth, []byte("{битый json"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldMonth := "2020-03"
	if err := os.WriteFile(filepath.Join(dir, "month-"+oldMonth+".json"), []byte(
		`{"month":"`+oldMonth+`","days":{"2020-03-05":[{"client":"opencode","server":"fs","tool":"archived","calls":2,"failures":0,"totalMs":10,"lastMs":5}]}}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	res = QuerySets([]Source{{Set: "one", Dir: dir}}, Query{Period: PeriodArchive}, now)
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "month-") {
		t.Fatalf("битый month-файл не попал в Errors: %+v", res.Errors)
	}
	if res.Totals.Calls != 2 {
		t.Fatalf("валидный месяц рядом с битым потерян: %+v", res.Totals)
	}
	if err := os.Remove(corruptMonth); err != nil {
		t.Fatal(err)
	}

	// Отказ чтения raw-файла вчерашнего дня (EACCES через шов openHistoryFile):
	// и QuerySets, и TailFromDir сообщают об ошибке, сохраняя сегодняшние строки.
	writeRaw(t, dir, today, []rawLine{
		{Time: now.Add(-time.Hour), Client: "opencode", Server: "fs", Tool: "echo", MS: 12},
	})
	rawYesterday := filepath.Join(dir, "raw-"+yesterday.Format(dayLayout)+".jsonl")
	if err := os.WriteFile(rawYesterday, []byte(`{"time":"2020-06-14T10:00:00+03:00","client":"opencode","server":"fs","tool":"old","ms":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := openHistoryFile
	openHistoryFile = func(name string) (*os.File, error) {
		if name == rawYesterday {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
		}
		return os.Open(name)
	}
	t.Cleanup(func() { openHistoryFile = prev })

	res = QuerySets([]Source{{Set: "one", Dir: dir}}, Query{Period: Period7d}, now)
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "raw-"+yesterday.Format(dayLayout)) {
		t.Fatalf("нечитаемый raw-файл не попал в Errors: %+v", res.Errors)
	}
	if res.Totals.Calls != 1 || res.Tools[0].Tool != "echo" {
		t.Fatalf("валидный сегодняшний raw потерян: %+v", res.Totals)
	}
	tail, counters, err := TailFromDir(dir, 10)
	if err == nil {
		t.Fatal("TailFromDir проглотил ошибку чтения raw-файла")
	}
	if len(tail) != 1 || tail[0].Tool != "echo" || len(counters) != 1 {
		t.Fatalf("TailFromDir потерял валидные строки рядом с ошибкой: tail=%+v", tail)
	}
}

// Ошибки записи при дренаже Close возвращаются вызывающему и логируются, в
// том числе по журналу запросов.
func TestPhase2HistoryDrainErrorReturnedByClose(t *testing.T) {
	dir := t.TempDir()
	day := startOfDay(time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local))
	// Каталоги вместо файлов гарантированно ломают запись даже под root.
	for _, name := range []string{"raw-" + day.Format(dayLayout) + ".jsonl", "queries-" + day.Format(dayLayout) + ".jsonl"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	h := &History{
		dir:  dir,
		ch:   make(chan rawLine, 2),
		qch:  make(chan QueryLine, 2),
		stop: make(chan struct{}),
		done: make(chan struct{}),
		log:  slog.New(slog.NewTextHandler(&buf, nil)),
	}
	h.ch <- rawLine{Time: day, Client: "c", Server: "s", Tool: "t", MS: 1}
	h.qch <- QueryLine{Time: day, Query: "q"}

	w := &rawWriter{dir: dir}
	qw := &queryWriter{dir: dir}
	h.drain(w, qw)
	close(h.done)
	err := h.Close()
	for _, want := range []string{"дренаж журнала", "дренаж журнала запросов"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Close не вернул %q: %v", want, err)
		}
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("ошибка %q не залогирована: %s", want, buf.String())
		}
	}
}

// route Stop в run() дренирует оба канала через запись с ошибками: реальный
// Close на OpenHistory с блокерами файлов возвращает обе причины, а не `_ =`.
func TestPhase2HistoryStopDrainErrorsFromRun(t *testing.T) {
	fixed := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return fixed }
	t.Cleanup(func() { timeNow = oldNow })

	dir := t.TempDir()
	day := fixed.Format(dayLayout)
	for _, name := range []string{"raw-" + day + ".jsonl", "queries-" + day + ".jsonl"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	h, err := OpenHistory(dir, slog.New(slog.NewTextHandler(&buf, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	h.stopHook = func() {
		h.ch <- rawLine{Time: fixed, Client: "c", Server: "s", Tool: "t", MS: 1}
		h.qch <- QueryLine{Time: fixed, Query: "q"}
	}
	err = h.Close()
	for _, want := range []string{"дренаж журнала", "дренаж журнала запросов"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Close не вернул %q: %v", want, err)
		}
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("ошибка %q не залогирована: %s", want, buf.String())
		}
	}
}

// Ошибка os.Remove при ретенции логируется и возвращается из Rotate.
func TestPhase2RotateRemoveErrorLoggedAndReturned(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	old := startOfDay(now).AddDate(0, 0, -QueryDays-2)
	// Непустой каталог с именем старого файла журнала запросов: os.Remove
	// падает ENOTEMPTY независимо от прав (включая root).
	blocker := filepath.Join(dir, "queries-"+old.Format(dayLayout)+".jsonl")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err := Rotate(dir, now, slog.New(slog.NewTextHandler(&buf, nil)))
	if err == nil {
		t.Fatal("Rotate скрыл ошибку os.Remove")
	}
	if !strings.Contains(buf.String(), "не удалён файл ретенции") {
		t.Fatalf("ошибка удаления не залогирована: %s", buf.String())
	}
}

// Ошибка свёртки старого дня не удаляет его raw-сегменты, а соседний
// успешный старый день сворачивается и вычищается (частичный успех).
func TestPhase2RotateKeepsRawOnFailedFoldAndRemovesFolded(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	today := startOfDay(now)
	failedDay := today.AddDate(0, 0, -RawDays-2)
	okDay := today.AddDate(0, 0, -RawDays-1)
	failedRaw := writeRaw(t, dir, failedDay, []rawLine{
		{Time: failedDay.Add(time.Hour), Client: "c", Server: "s", Tool: "lost", MS: 1},
	})
	okRaw := writeRaw(t, dir, okDay, []rawLine{
		{Time: okDay.Add(time.Hour), Client: "c", Server: "s", Tool: "kept", MS: 2},
	})

	prev := openHistoryFile
	openHistoryFile = func(name string) (*os.File, error) {
		if name == failedRaw {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
		}
		return os.Open(name)
	}
	t.Cleanup(func() { openHistoryFile = prev })

	err := Rotate(dir, now)
	if err == nil {
		t.Fatal("Rotate скрыл ошибку свёртки дня")
	}
	if _, statErr := os.Stat(failedRaw); statErr != nil {
		t.Fatalf("raw нечитаемого дня удалён (потеря данных): %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "day-"+failedDay.Format(dayLayout)+".json")); !os.IsNotExist(statErr) {
		t.Fatalf("для нечитаемого дня появился day-файл: %v", statErr)
	}
	if _, statErr := os.Stat(okRaw); !os.IsNotExist(statErr) {
		t.Fatalf("raw успешно свёрнутого дня не удалён: %v", statErr)
	}
	df, readErr := readDayFile(filepath.Join(dir, "day-"+okDay.Format(dayLayout)+".json"))
	if readErr != nil {
		t.Fatalf("day-файл успешного дня не создан: %v", readErr)
	}
	if len(df.Triples) != 1 || df.Triples[0].Tool != "kept" || df.Triples[0].Calls != 1 {
		t.Fatalf("свёртка успешного дня: %+v", df.Triples)
	}
}

// Сегменты дня читаются в числовом порядке: LastMs берётся из .11 (последний
// по номеру), а не из файла, последнего лексикографически.
func TestPhase2RotateNumericSegmentOrder(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -1)
	const segs = 12 // .jsonl, .1 ... .11 — больше 10 сегментов
	for seg := 0; seg < segs; seg++ {
		l, err := json.Marshal(rawLine{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: int64(seg + 1)})
		if err != nil {
			t.Fatal(err)
		}
		p := rawSegmentPath(dir, day, seg)
		if err := os.WriteFile(p, append(l, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	df, err := readDayFile(filepath.Join(dir, "day-"+day.Format(dayLayout)+".json"))
	if err != nil {
		t.Fatalf("day-файл: %v", err)
	}
	if len(df.Triples) != 1 {
		t.Fatalf("тройки: %+v", df.Triples)
	}
	tr := df.Triples[0]
	if tr.Calls != segs || tr.LastMs != segs {
		t.Fatalf("LastMs=%d calls=%d, ожидалось LastMs=%d (последний сегмент .11)", tr.LastMs, tr.Calls, segs)
	}
}

// Запись сверх потолка сегмента в пределах суток ротирует журнал в
// raw-YYYY-MM-DD.N.jsonl: данные читаются целиком, день сворачивается из всех
// сегментов, а по истечении RawDays все сегменты удаляются.
func TestPhase2RawSegmentRotation(t *testing.T) {
	prevSeg, prevDaily := rawMaxSegmentBytes, rawMaxDailyBytes
	rawMaxSegmentBytes = 400
	rawMaxDailyBytes = rawDailyMax
	t.Cleanup(func() {
		rawMaxSegmentBytes = prevSeg
		rawMaxDailyBytes = prevDaily
	})

	fixed := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return fixed }
	t.Cleanup(func() { timeNow = oldNow })

	dir := t.TempDir()
	now := fixed
	day := startOfDay(now)
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	const total = 12
	for i := 0; i < total; i++ {
		h.Record("opencode", "fs", "echo", int64(i+1), errors.New(strings.Repeat("x", 120)))
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	segs := rawSegments(dir, day)
	if len(segs) < 2 {
		t.Fatalf("ротация не создала сегменты: %v", segs)
	}
	if filepath.Base(segs[0]) != "raw-"+day.Format(dayLayout)+".jsonl" {
		t.Fatalf("первый сегмент не сохранил контракт имени: %s", segs[0])
	}
	for i, p := range segs {
		if info, err := os.Stat(p); err != nil {
			t.Fatal(err)
		} else if info.Size() <= 0 || info.Size() > 400 {
			t.Fatalf("размер сегмента %s = %d вне (0, 400]", p, info.Size())
		}
		if i > 0 && filepath.Base(p) != "raw-"+day.Format(dayLayout)+"."+strconv.Itoa(i)+".jsonl" {
			t.Fatalf("неожиданное имя сегмента %s", p)
		}
	}

	res := QuerySets([]Source{{Set: "s", Dir: dir}}, Query{Period: Period7d}, now)
	if len(res.Errors) != 0 || res.Totals.Calls != total {
		t.Fatalf("чтение после ротации: calls=%d errors=%v", res.Totals.Calls, res.Errors)
	}
	tail, counters, err := TailFromDir(dir, 0)
	if err != nil || len(tail) != total || len(counters) != 1 || counters[0].Calls != total {
		t.Fatalf("TailFromDir после ротации: tail=%d counters=%v err=%v", len(tail), counters, err)
	}
	seen := map[uint64]bool{}
	for _, row := range tail {
		if seen[row.Seq] {
			t.Fatalf("повторный seq %d после ротации", row.Seq)
		}
		seen[row.Seq] = true
	}

	// Рестарт набора в тот же день: продолжение последнего сегмента, а не
	// перезапись первого.
	h2, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	h2.Record("opencode", "fs", "echo", 99, nil)
	if err := h2.Close(); err != nil {
		t.Fatal(err)
	}
	if res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period7d}, now); res.Totals.Calls != total+1 {
		t.Fatalf("после рестарта потеряны вызовы: %+v", res.Totals)
	}

	// Свёртка закончившихся суток объединяет все сегменты дня.
	if err := Rotate(dir, day.AddDate(0, 0, 1)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	df, err := readDayFile(filepath.Join(dir, "day-"+day.Format(dayLayout)+".json"))
	if err != nil {
		t.Fatalf("day-файл: %v", err)
	}
	var folded int64
	for _, tr := range df.Triples {
		folded += tr.Calls
	}
	if folded != total+1 {
		t.Fatalf("свёртка сегментов: calls=%d, ожидалось %d", folded, total+1)
	}

	// Ретенция удаляет и сегменты старше RawDays.
	oldDay := day.AddDate(0, 0, -RawDays-1)
	oldSeg0 := writeRaw(t, dir, oldDay, []rawLine{{Time: oldDay.Add(time.Hour), Client: "c", Server: "s", Tool: "t"}})
	oldSeg1 := filepath.Join(dir, "raw-"+oldDay.Format(dayLayout)+".1.jsonl")
	if err := os.WriteFile(oldSeg1, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate ретенции: %v", err)
	}
	for _, p := range []string{oldSeg0, oldSeg1} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("старый сегмент %s не удалён: %v", p, err)
		}
	}
}

// Суточный бюджет суммарно по всем сегментам дня: сверх него новые строки не
// пишутся (сегменты не растут/не появляются), dropped растёт, Warn один на
// день, Close не считает это ошибкой; после рестарта счёт идёт по диску.
func TestPhase2RawDailyBudget(t *testing.T) {
	prevSeg, prevDaily := rawMaxSegmentBytes, rawMaxDailyBytes
	rawMaxSegmentBytes = 200
	rawMaxDailyBytes = 350
	t.Cleanup(func() {
		rawMaxSegmentBytes = prevSeg
		rawMaxDailyBytes = prevDaily
	})

	fixed := time.Date(2020, 6, 15, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return fixed }
	t.Cleanup(func() { timeNow = oldNow })

	dir := t.TempDir()
	day := startOfDay(fixed)
	const total = 10
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	h, err := OpenHistory(dir, log)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	for i := 0; i < total; i++ {
		h.Record("c", "s", "t", int64(i+1), nil)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	dayTotal := func() int64 {
		t.Helper()
		var sum int64
		for _, p := range rawSegments(dir, day) {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			sum += info.Size()
		}
		return sum
	}
	written := 0
	for _, p := range rawSegments(dir, day) {
		if err := scanRaw(p, func(rawLine) { written++ }); err != nil {
			t.Fatal(err)
		}
	}
	if written == 0 || written == total || h.Dropped() != int64(total-written) {
		t.Fatalf("записано %d, dropped %d из %d", written, h.Dropped(), total)
	}
	size := dayTotal()
	if size <= 0 || size > rawMaxDailyBytes {
		t.Fatalf("суточный размер сегментов %d вне (0, %d]", size, rawMaxDailyBytes)
	}
	if n := strings.Count(buf.String(), "суточный лимит журнала исчерпан"); n != 1 {
		t.Fatalf("Warn о лимите = %d, ожидался 1: %s", n, buf.String())
	}
	if res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period7d}, fixed); res.Totals.Calls != int64(written) || len(res.Errors) != 0 {
		t.Fatalf("чтение после бюджета: calls=%d errors=%v, ожидалось %d", res.Totals.Calls, res.Errors, written)
	}

	// Рестарт в тот же день: существующие сегменты учтены с диска, лимит
	// соблюдается, новый сегмент не появляется.
	segsBefore := rawSegments(dir, day)
	var buf2 bytes.Buffer
	h2, err := OpenHistory(dir, slog.New(slog.NewTextHandler(&buf2, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h2.Record("c", "s", "t", 99, nil)
	if err := h2.Close(); err != nil {
		t.Fatalf("Close после рестарта: %v", err)
	}
	if h2.Dropped() != 1 {
		t.Fatalf("после рестарта dropped=%d, ожидалось 1", h2.Dropped())
	}
	if got := rawSegments(dir, day); len(got) != len(segsBefore) || dayTotal() != size {
		t.Fatalf("после рестарта сегменты изменились: было %v (%d), стало %v (%d)", segsBefore, size, got, dayTotal())
	}
	if n := strings.Count(buf2.String(), "суточный лимит журнала исчерпан"); n != 1 {
		t.Fatalf("Warn после рестарта = %d, ожидался 1: %s", n, buf2.String())
	}
}

func writePhase2Day(t *testing.T, dir string, day time.Time, triples []Triple) {
	t.Helper()
	b, err := json.Marshal(dayFile{Day: day.Format(dayLayout), Triples: triples})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "day-"+day.Format(dayLayout)+".json"), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
