package stats

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// H2: битый day-файл не должен считаться доказательством свёртки. Ротация
// пересобирает его из исправного raw, поэтому ретенция не теряет данные.
func TestP6RotateRepairsCorruptDayFromRaw(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	day := today.AddDate(0, 0, -10) // старше RawDays, младше DayDays
	dayName := day.Format(dayLayout)
	raw := writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 15},
		{Time: day.Add(2 * time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 25, Failed: true},
	})
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	if err := os.WriteFile(dayPath, []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}

	count := &warnCounter{}
	if err := Rotate(dir, now, slog.New(count)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	df, err := readDayFile(dayPath)
	if err != nil {
		t.Fatalf("битый day-файл не пересобран из raw: %v", err)
	}
	if df.Day != dayName || len(df.Triples) != 1 || df.Triples[0].Calls != 2 || df.Triples[0].Failures != 1 {
		t.Fatalf("пересобранная свёртка: %+v", df)
	}
	if _, statErr := os.Stat(raw); !os.IsNotExist(statErr) {
		t.Fatalf("raw старше RawDays остался после успешной пересборки day: %v", statErr)
	}
	if count.n == 0 {
		t.Fatal("пересборка битого day-файла не залогирована предупреждением")
	}
	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
	if res.Totals.Calls != 2 || len(res.Errors) != 0 {
		t.Fatalf("история после пересборки: totals=%+v errors=%v", res.Totals, res.Errors)
	}
}

// H2: битый day-файл старше DayDays пересобирается из raw и уходит в месяц, а
// не теряется вместе с сырым журналом.
func TestP6RotateRepairsOldCorruptDayIntoMonth(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	day := today.AddDate(0, 0, -40)
	dayName := day.Format(dayLayout)
	raw := writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 70},
	})
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	if err := os.WriteFile(dayPath, []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := os.Stat(raw); !os.IsNotExist(err) {
		t.Fatalf("raw старше RawDays остался: %v", err)
	}
	if _, err := os.Stat(dayPath); !os.IsNotExist(err) {
		t.Fatalf("day-файл старше DayDays остался после свёртки в месяц: %v", err)
	}
	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if res.Totals.Calls != 1 || len(res.Errors) != 0 {
		t.Fatalf("архив после пересборки: totals=%+v errors=%v", res.Totals, res.Errors)
	}
	if !res.From.Equal(day) {
		t.Fatalf("from = %s, ожидался %s", res.From, day)
	}
}

// H2: если пересборка из raw не удалась, keepRaw сохраняет журнал.
func TestP6RotateKeepsRawWhenCorruptDayAndRawUnreadable(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)
	day := today.AddDate(0, 0, -10)
	raw := writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "t", MS: 5},
	})
	dayPath := filepath.Join(dir, "day-"+day.Format(dayLayout)+".json")
	if err := os.WriteFile(dayPath, []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}

	prev := openHistoryFile
	openHistoryFile = func(name string) (*os.File, error) {
		if name == raw {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
		}
		return os.Open(name)
	}
	t.Cleanup(func() { openHistoryFile = prev })

	if err := Rotate(dir, now); err == nil {
		t.Fatal("Rotate скрыл ошибку чтения raw при пересборке битого day")
	}
	if _, statErr := os.Stat(raw); statErr != nil {
		t.Fatalf("raw удалён при неудачной пересборке: %v", statErr)
	}
}

// H2: чтение 30 суток при битом day-файле падает обратно на raw и говорит об этом.
func TestP6Read30dFallsBackToRawOnCorruptDay(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -3)
	writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 9},
	})
	dayPath := filepath.Join(dir, "day-"+day.Format(dayLayout)+".json")
	if err := os.WriteFile(dayPath, []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
	if res.Totals.Calls != 1 || len(res.Tools) != 1 || res.Tools[0].Tool != "echo" {
		t.Fatalf("30d не прочитал raw при битом day: totals=%+v tools=%+v", res.Totals, res.Tools)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "raw") || !strings.Contains(res.Errors[0], "day-") {
		t.Fatalf("предупреждение о битом day/фолбэке на raw: %v", res.Errors)
	}
}

// H2: тот же фолбэк в архиве: битый day старше 30 суток считается по raw.
func TestP6ArchiveFallsBackToRawOnCorruptDay(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -45)
	writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 11},
		{Time: day.Add(2 * time.Hour), Client: "opencode", Server: "alpha", Tool: "echo", MS: 13},
	})
	dayPath := filepath.Join(dir, "day-"+day.Format(dayLayout)+".json")
	if err := os.WriteFile(dayPath, []byte("{битый"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if res.Totals.Calls != 2 || !res.From.Equal(day) {
		t.Fatalf("архив не прочитал raw при битом day: totals=%+v from=%s", res.Totals, res.From)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "raw") {
		t.Fatalf("предупреждение архива о битом day/фолбэке: %v", res.Errors)
	}
}

// M10: архив видит сырой день, который никто не свернул в day/month (набор
// давно остановлен, панель не перезапускалась), и не считает день дважды при
// наличии day- или month-файла.
func TestP6ArchiveReadsUncoveredRawDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	today := startOfDay(now)

	rawOnly := today.AddDate(0, 0, -40)
	writeRaw(t, dir, rawOnly, []rawLine{
		{Time: rawOnly.Add(time.Hour), Client: "c", Server: "s", Tool: "rawonly", MS: 10},
	})

	dayAndRaw := today.AddDate(0, 0, -41)
	writeRaw(t, dir, dayAndRaw, []rawLine{
		{Time: dayAndRaw.Add(time.Hour), Client: "c", Server: "s", Tool: "dayraw", MS: 10},
		{Time: dayAndRaw.Add(2 * time.Hour), Client: "c", Server: "s", Tool: "dayraw", MS: 20},
	})
	if err := writeJSONFile(filepath.Join(dir, "day-"+dayAndRaw.Format(dayLayout)+".json"), dayFile{
		Day:     dayAndRaw.Format(dayLayout),
		Triples: []Triple{{Client: "c", Server: "s", Tool: "dayraw", Calls: 2, TotalMs: 30}},
	}); err != nil {
		t.Fatal(err)
	}

	monthAndRaw := today.AddDate(0, 0, -50)
	writeRaw(t, dir, monthAndRaw, []rawLine{
		{Time: monthAndRaw.Add(time.Hour), Client: "c", Server: "s", Tool: "monthraw", MS: 10},
		{Time: monthAndRaw.Add(2 * time.Hour), Client: "c", Server: "s", Tool: "monthraw", MS: 10},
		{Time: monthAndRaw.Add(3 * time.Hour), Client: "c", Server: "s", Tool: "monthraw", MS: 10},
	})
	if err := foldMonth(dir, monthAndRaw, []Triple{{Client: "c", Server: "s", Tool: "monthraw", Calls: 3, TotalMs: 30}}); err != nil {
		t.Fatal(err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if res.Totals.Calls != 6 {
		t.Fatalf("архив: calls = %d, ожидалось 6 (1 raw-only + 2 day + 3 month без двойного счёта)", res.Totals.Calls)
	}
	if !res.From.Equal(monthAndRaw) {
		t.Fatalf("from = %s, ожидался %s", res.From, monthAndRaw)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors = %v", res.Errors)
	}
}
