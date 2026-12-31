package stats

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func p6r4WriteDayJSON(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestP6R4RotateRebuildsValidWrongDayWithDifferentTotals(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -10)
	dayName := day.Format(dayLayout)
	raw := writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "right", MS: 30},
		{Time: day.Add(2 * time.Hour), Client: "c", Server: "s", Tool: "right", MS: 40},
	})
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	otherDay := day.AddDate(0, 0, 1).Format(dayLayout)
	p6r4WriteDayJSON(t, dayPath, `{"day":"`+otherDay+`","triples":[{"client":"c","server":"s","tool":"wrong","calls":99,"totalMs":999}]}`)

	count := &warnCounter{}
	if err := Rotate(dir, now, slog.New(count)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	df, err := readDayFile(dayPath)
	if err != nil {
		t.Fatalf("readDayFile: %v", err)
	}
	if df.Day != dayName || len(df.Triples) != 1 || df.Triples[0].Tool != "right" || df.Triples[0].Calls != 2 || df.Triples[0].TotalMs != 70 {
		t.Fatalf("wrong-day свёртка не пересобрана из raw: %+v", df)
	}
	if _, err := os.Stat(raw); !os.IsNotExist(err) {
		t.Fatalf("raw после успешной пересборки не удалён: %v", err)
	}
	if count.n == 0 {
		t.Fatal("пересборка чужого дня не залогирована")
	}
	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
	if res.Totals.Calls != 2 || len(res.Errors) != 0 {
		t.Fatalf("запрос после пересборки: totals=%+v errors=%v", res.Totals, res.Errors)
	}
}

func TestP6R4RotateRebuildsMissingOrNullTriples(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"missing", `{"day":"%s"}`},
		{"null", `{"day":"%s","triples":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
			day := startOfDay(now).AddDate(0, 0, -10)
			dayName := day.Format(dayLayout)
			raw := writeRaw(t, dir, day, []rawLine{
				{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "echo", MS: 11},
			})
			dayPath := filepath.Join(dir, "day-"+dayName+".json")
			p6r4WriteDayJSON(t, dayPath, strings.Replace(tc.body, "%s", dayName, 1))
			if err := Rotate(dir, now); err != nil {
				t.Fatalf("Rotate: %v", err)
			}
			df, err := readDayFile(dayPath)
			if err != nil {
				t.Fatalf("readDayFile: %v", err)
			}
			if len(df.Triples) != 1 || df.Triples[0].Calls != 1 || df.Triples[0].Tool != "echo" {
				t.Fatalf("неполная свёртка не пересобрана из raw: %+v", df)
			}
			if _, err := os.Stat(raw); !os.IsNotExist(err) {
				t.Fatalf("raw после пересборки не удалён: %v", err)
			}
		})
	}
}

func TestP6R4EmptyTriplesIsValid(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -10)
	dayName := day.Format(dayLayout)
	raw := writeRaw(t, dir, day, nil)
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	p6r4WriteDayJSON(t, dayPath, `{"day":"`+dayName+`","triples":[]}`)
	if err := Rotate(dir, now); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := os.Stat(raw); !os.IsNotExist(err) {
		t.Fatalf("валидная пустая свёртка не дала удалить просроченный raw: %v", err)
	}
	if _, err := os.Stat(dayPath); err != nil {
		t.Fatalf("валидный пустой day-файл исчез: %v", err)
	}
	res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
	if res.Totals.Calls != 0 || len(res.Errors) != 0 {
		t.Fatalf("запрос по пустой валидной свёртке: totals=%+v errors=%v", res.Totals, res.Errors)
	}
}

func TestP6R4RotateDayWriteFailurePreservesRawByteIdentical(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -10)
	dayName := day.Format(dayLayout)
	first := writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "echo", MS: 10},
	})
	second := filepath.Join(dir, "raw-"+dayName+".1.jsonl")
	line, err := json.Marshal(rawLine{Time: day.Add(2 * time.Hour), Client: "c", Server: "s", Tool: "echo", MS: 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeFirst, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	beforeSecond, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	// A directory at the target path makes the atomic rename fail without
	// blocking removal of the expired raw segments.
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	if err := os.Mkdir(dayPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Rotate(dir, now); err == nil {
		t.Fatal("Rotate скрыл ошибку записи day-файла")
	}
	for _, p := range []string{first, second} {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("raw %s потерян после ошибки записи day: %v", p, err)
		}
		want := beforeFirst
		if p == second {
			want = beforeSecond
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("raw %s изменён: got %q want %q", p, got, want)
		}
	}
}

func TestP6R4QueryRejectsWrongDayAndMissingTriples(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"wrong-day", `{"day":"%s","triples":[{"client":"c","server":"s","tool":"wrong","calls":99,"totalMs":99}]}`},
		{"missing-triples", `{"day":"%s"}`},
		{"null-triples", `{"day":"%s","triples":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
			day := startOfDay(now).AddDate(0, 0, -3)
			dayName := day.Format(dayLayout)
			writeRaw(t, dir, day, []rawLine{
				{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "echo", MS: 12},
			})
			body := strings.Replace(tc.body, "%s", day.AddDate(0, 0, 1).Format(dayLayout), 1)
			if tc.name != "wrong-day" {
				body = strings.Replace(tc.body, "%s", dayName, 1)
			}
			p6r4WriteDayJSON(t, filepath.Join(dir, "day-"+dayName+".json"), body)
			res := QuerySets([]Source{{Dir: dir}}, Query{Period: Period30d}, now)
			if res.Totals.Calls != 1 || len(res.Tools) != 1 || res.Tools[0].Tool != "echo" {
				t.Fatalf("запрос не упал на raw при невалидном day: totals=%+v tools=%+v", res.Totals, res.Tools)
			}
			if len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "raw") || !strings.Contains(res.Errors[0], "day-") {
				t.Fatalf("нет явного предупреждения о fallback на raw: %v", res.Errors)
			}
		})
	}
}

func TestP6R4DayAndMonthValidation(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 9, 20, 0, 0, 0, 0, time.Local)
	dayName := day.Format(dayLayout)
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	monthPath := filepath.Join(dir, "month-2026-09.json")

	validDay := []struct {
		name string
		body string
	}{
		{"triples", `{"day":"2026-09-20","triples":[{"client":"c","server":"s","tool":"t","calls":1,"totalMs":5}]}`},
		{"empty", `{"day":"2026-09-20","triples":[]}`},
	}
	for _, tc := range validDay {
		p6r4WriteDayJSON(t, dayPath, tc.body)
		if _, err := readDayFile(dayPath); err != nil {
			t.Fatalf("валидный day %s отклонён: %v", tc.name, err)
		}
	}
	invalidDay := []string{
		`{"triples":[]}`,
		`{"day":"2026-09-21","triples":[]}`,
		`{"day":"2026-09-20"}`,
		`{"day":"2026-09-20","triples":null}`,
	}
	for _, body := range invalidDay {
		p6r4WriteDayJSON(t, dayPath, body)
		if _, err := readDayFile(dayPath); err == nil {
			t.Fatalf("невалидный day принят: %s", body)
		}
	}

	validMonth := []struct {
		name string
		body string
	}{
		{"days", `{"month":"2026-09","days":{"2026-09-20":[{"client":"c","server":"s","tool":"t","calls":1,"totalMs":5}]}}`},
		{"empty-days", `{"month":"2026-09","days":{}}`},
		{"empty-triples", `{"month":"2026-09","days":{"2026-09-20":[]}}`},
	}
	for _, tc := range validMonth {
		p6r4WriteDayJSON(t, monthPath, tc.body)
		if _, err := readMonthFile(monthPath); err != nil {
			t.Fatalf("валидный month %s отклонён: %v", tc.name, err)
		}
	}
	invalidMonth := []string{
		`{"month":"2026-10","days":{}}`,
		`{"days":{}}`,
		`{"month":"2026-09"}`,
		`{"month":"2026-09","days":null}`,
		`{"month":"2026-09","days":{"2026-10-01":[]}}`,
		`{"month":"2026-09","days":{"2026-09-20":null}}`,
		`{"month":"2026-09","days":{"bad":[]}}`,
	}
	for _, body := range invalidMonth {
		p6r4WriteDayJSON(t, monthPath, body)
		if _, err := readMonthFile(monthPath); err == nil {
			t.Fatalf("невалидный month принят: %s", body)
		}
	}
}

func TestP6R4RotateAndQueryRejectInvalidMonth(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 15, 0, 0, 0, time.Local)
	day := startOfDay(now).AddDate(0, 0, -40)
	dayName := day.Format(dayLayout)
	writeRaw(t, dir, day, []rawLine{
		{Time: day.Add(time.Hour), Client: "c", Server: "s", Tool: "fromraw", MS: 9},
	})
	dayPath := filepath.Join(dir, "day-"+dayName+".json")
	if err := writeJSONFile(dayPath, dayFile{Day: dayName, Triples: []Triple{
		{Client: "c", Server: "s", Tool: "fromday", Calls: 1, TotalMs: 9},
	}}); err != nil {
		t.Fatal(err)
	}
	monthPath := filepath.Join(dir, "month-"+day.Format(monthLayout)+".json")
	otherMonth := day.AddDate(0, -1, 0).Format(monthLayout)
	p6r4WriteDayJSON(t, monthPath, `{"month":"`+otherMonth+`","days":{"`+dayName+`":[{"client":"c","server":"s","tool":"wrong","calls":99,"totalMs":99}]}}`)

	if err := Rotate(dir, now); err == nil {
		t.Fatal("Rotate принял month-файл с чужим month")
	}
	if _, err := os.Stat(dayPath); err != nil {
		t.Fatalf("day-файл удалён при ошибке свёртки в невалидный month: %v", err)
	}

	res := QuerySets([]Source{{Dir: dir}}, Query{Period: PeriodArchive}, now)
	if res.Totals.Calls != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "month-") {
		t.Fatalf("архив принял невалидный month или потерял day: totals=%+v errors=%v", res.Totals, res.Errors)
	}
}
