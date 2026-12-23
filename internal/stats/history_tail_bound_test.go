package stats

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TailFromDir не должен держать в памяти всё 7-дневное окно ради limit строк:
// старый путь накапливал []Call на все строки и кэшировал []rawLine каждого
// сегмента, поэтому после GC оставались десятки мегабайт на 70 тысячах строк.
// Новый путь читает сегменты потоково и держит только limit строк хвоста.
func TestTailFromDirBoundedMemory(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = oldNow })
	today := startOfDay(now)

	const perDay = 10000
	for i := 0; i < RawDays; i++ {
		day := today.AddDate(0, 0, -i)
		p := filepath.Join(dir, "raw-"+day.Format(dayLayout)+".jsonl")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		bw := bufio.NewWriterSize(f, 64<<10)
		for j := 0; j < perDay; j++ {
			ts := day.Add(time.Duration(j) * time.Second)
			if _, err := fmt.Fprintf(bw,
				`{"time":%q,"client":"opencode","server":"fs","tool":"read","ms":%d}`+"\n",
				ts.Format(time.RFC3339Nano), j%7,
			); err != nil {
				t.Fatal(err)
			}
		}
		if err := bw.Flush(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	resetCache := func() {
		fileCache.Lock()
		fileCache.m = map[string]cacheEntry{}
		fileCache.bytes = 0
		fileCache.Unlock()
	}
	resetCache()
	t.Cleanup(resetCache)

	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	const limit = 16
	tail, counters, err := TailFromDir(dir, limit)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	// Держим tail живым до замера: старый код оставлял в нём весь массив Call.
	runtime.KeepAlive(tail)

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	if len(tail) != limit {
		t.Fatalf("хвост = %d строк, ожидалось %d", len(tail), limit)
	}
	if len(counters) != 1 || counters[0].Calls != RawDays*perDay {
		t.Fatalf("счётчики = %+v, ожидалось calls=%d", counters, RawDays*perDay)
	}
	wantNewest := today.Add(time.Duration(perDay-1) * time.Second)
	if !tail[0].Time.Equal(wantNewest) {
		t.Fatalf("первая строка хвоста %v, ожидалась %v", tail[0].Time, wantNewest)
	}
	for i := 1; i < len(tail); i++ {
		if tail[i].Time.After(tail[i-1].Time) {
			t.Fatalf("порядок хвоста нарушен на %d: %v после %v", i, tail[i].Time, tail[i-1].Time)
		}
	}

	// Запас щедрый: новый путь держит килобайты, старый — десятки мегабайт.
	const maxRetained = 4 << 20
	if delta := int64(after.HeapAlloc) - int64(before.HeapAlloc); delta > maxRetained {
		t.Fatalf("после TailFromDir удержано %d байт heap, потолок %d (окно читается целиком)", delta, maxRetained)
	}
}

func writeRawSegment(t *testing.T, dir string, day time.Time, seg int, lines []rawLine) {
	t.Helper()
	p := rawSegmentPath(dir, day, seg)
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
}

// Хвост из min-heap совпадает со старым стабильным порядком: время по
// убыванию, равные метки — в файловом порядке (день, сегмент, строка), а
// seq считается по номеру строки внутри дня, а не по порядку чтения с конца.
func TestTailFromDirOrderLimitAcrossSegments(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	oldNow := timeNow
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = oldNow })
	today := startOfDay(now)
	yesterday := today.AddDate(0, 0, -1)
	tie := today.Add(10 * time.Hour)

	writeRawSegment(t, dir, today, 0, []rawLine{
		{Time: tie, Client: "c", Server: "s", Tool: "t0-a", MS: 1},
		{Time: tie, Client: "c", Server: "s", Tool: "t0-b", MS: 2},
		{Time: today.Add(12 * time.Hour), Client: "c", Server: "s", Tool: "t0-late", MS: 3},
	})
	writeRawSegment(t, dir, today, 1, []rawLine{
		{Time: today.Add(11 * time.Hour), Client: "c", Server: "s", Tool: "t1-a", MS: 4},
		{Time: tie, Client: "c", Server: "s", Tool: "t1-b", MS: 5},
	})
	writeRawSegment(t, dir, yesterday, 0, []rawLine{
		{Time: tie, Client: "c", Server: "s", Tool: "y0-a", MS: 6},
		{Time: today.Add(13 * time.Hour), Client: "c", Server: "s", Tool: "y0-late", MS: 7},
	})

	type wantRow struct {
		tool string
		ms   int64
		seq  uint64
	}
	wantAll := []wantRow{
		{"y0-late", 7, seqOf(yesterday, 1)},
		{"t0-late", 3, seqOf(today, 2)},
		{"t1-a", 4, seqOf(today, 3)},
		{"t0-a", 1, seqOf(today, 0)},
		{"t0-b", 2, seqOf(today, 1)},
		{"t1-b", 5, seqOf(today, 4)},
		{"y0-a", 6, seqOf(yesterday, 0)},
	}
	for _, limit := range []int{1, 2, 4, 7, 10, 0} {
		tail, counters, err := TailFromDir(dir, limit)
		if err != nil {
			t.Fatalf("limit=%d: %v", limit, err)
		}
		want := wantAll
		if limit > 0 && len(want) > limit {
			want = want[:limit]
		}
		if len(tail) != len(want) {
			t.Fatalf("limit=%d: хвост = %d строк, ожидалось %d", limit, len(tail), len(want))
		}
		for i, w := range want {
			got := tail[i]
			if got.Tool != w.tool || got.Millis != w.ms || got.Seq != w.seq {
				t.Fatalf("limit=%d строка %d = %+v, ожидалось %+v", limit, i, got, w)
			}
		}
		var calls, total int64
		for _, c := range counters {
			calls += c.Calls
			total += c.TotalMs
		}
		if calls != int64(len(wantAll)) || total != 28 || len(counters) != len(wantAll) {
			t.Fatalf("limit=%d: счётчики = %+v (calls=%d total=%d)", limit, counters, calls, total)
		}
	}
}

// Байтовый потолок кэша: запись вытесняет старые файлы по mtime, новый файл
// остаётся, слишком большой файл не кэшируется, а перезапись того же пути не
// удваивает учтённые байты.
func TestCacheByteCapEvicts(t *testing.T) {
	reset := func() {
		fileCache.Lock()
		fileCache.m = map[string]cacheEntry{}
		fileCache.bytes = 0
		fileCache.Unlock()
	}
	reset()
	t.Cleanup(reset)
	oldCap := cacheMaxBytes
	cacheMaxBytes = 100
	t.Cleanup(func() { cacheMaxBytes = oldCap })

	dir := t.TempDir()
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.Local)
	mk := func(name string, size int, mtime time.Time) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}
	f1 := mk("one.json", 60, base)
	f2 := mk("two.json", 60, base.Add(time.Minute))
	f3 := mk("three.json", 20, base.Add(2*time.Minute))

	got, err := cached(f1, func() (any, error) { return "one", nil })
	if err != nil || got != "one" {
		t.Fatalf("cached(f1) = %v, %v", got, err)
	}
	got, err = cached(f2, func() (any, error) { return "two", nil })
	if err != nil || got != "two" {
		t.Fatalf("cached(f2) = %v, %v", got, err)
	}
	got, err = cached(f3, func() (any, error) { return "three", nil })
	if err != nil || got != "three" {
		t.Fatalf("cached(f3) = %v, %v", got, err)
	}
	fileCache.Lock()
	if _, ok := fileCache.m[f1]; ok {
		fileCache.Unlock()
		t.Fatal("старый f1 не вытеснен байтовым потолком")
	}
	if _, ok := fileCache.m[f2]; !ok {
		fileCache.Unlock()
		t.Fatal("свежий f2 вытеснен")
	}
	if _, ok := fileCache.m[f3]; !ok {
		fileCache.Unlock()
		t.Fatal("f3 не закэширован")
	}
	if fileCache.bytes != 80 {
		fileCache.Unlock()
		t.Fatalf("учтено байт %d, ожидалось 80", fileCache.bytes)
	}
	fileCache.Unlock()

	// f2 вырос больше потолка: старую запись снимаем, новую не кэшируем.
	if err := os.WriteFile(f2, []byte(strings.Repeat("y", 120)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f2, base.Add(3*time.Minute), base.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err = cached(f2, func() (any, error) { return "two-big", nil })
	if err != nil || got != "two-big" {
		t.Fatalf("cached(f2 big) = %v, %v", got, err)
	}
	fileCache.Lock()
	if _, ok := fileCache.m[f2]; ok {
		fileCache.Unlock()
		t.Fatal("файл больше потолка попал в кэш")
	}
	if _, ok := fileCache.m[f3]; !ok || fileCache.bytes != 20 {
		bytes := fileCache.bytes
		fileCache.Unlock()
		t.Fatalf("после большого f2: f3=%v bytes=%d, ожидалось f3=true bytes=20", ok, bytes)
	}
	fileCache.Unlock()

	// Перезапись f3 в пределах потолка заменяет запись, а не удваивает байты.
	if err := os.WriteFile(f3, []byte(strings.Repeat("z", 30)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f3, base.Add(4*time.Minute), base.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err = cached(f3, func() (any, error) { return "three-new", nil })
	if err != nil || got != "three-new" {
		t.Fatalf("cached(f3 new) = %v, %v", got, err)
	}
	fileCache.Lock()
	defer fileCache.Unlock()
	if len(fileCache.m) != 1 || fileCache.bytes != 30 {
		t.Fatalf("после замены f3: записей %d, байт %d, ожидалось 1 и 30", len(fileCache.m), fileCache.bytes)
	}
	if e := fileCache.m[f3]; e.size != 30 || e.val != "three-new" {
		t.Fatalf("запись f3 = %+v", e)
	}
}
