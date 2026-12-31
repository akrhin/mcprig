package stats

// Разрез истории по периодам: сегодня, 7 суток, 30 суток, архив.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/akrhin/mcprig/internal/safepath"
)

// Периоды, которые принимает панель.
const (
	PeriodToday   = "today"
	Period7d      = "7d"
	Period30d     = "30d"
	PeriodArchive = "archive"
)

// Query is one slice of the history: period, series step and filters.
type Query struct {
	Period string
	// Bucket — шаг графика. hour|day; где данные грубее, шаг задаёт источник.
	Bucket string
	Server string
	Tool   string
	Client string
}

// Totals is the invariant part of every answer.
type Totals struct {
	Calls    int64 `json:"calls"`
	Failures int64 `json:"failures"`
	P50Ms    int64 `json:"p50ms"`
	P95Ms    int64 `json:"p95ms"`
}

// Point is one point of the series.
type Point struct {
	T        time.Time `json:"t"`
	Calls    int64     `json:"calls"`
	Failures int64     `json:"failures"`
	P50Ms    int64     `json:"p50ms"`
	P95Ms    int64     `json:"p95ms"`
}

// Row is one line of the tools, servers or clients breakdown.
type Row struct {
	Client   string `json:"client,omitempty"`
	Server   string `json:"server,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
	P50Ms    int64  `json:"p50ms"`
	P95Ms    int64  `json:"p95ms"`
}

// SetRow is one set's share of an aggregate answer: the panel's set table needs
// the counters per row, and one query serves both it and the totals.
type SetRow struct {
	Set      string `json:"set"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
	TotalMs  int64  `json:"totalMs"`
}

// Result is the panel answer for one period.
type Result struct {
	Period string    `json:"period"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	// Approximate: процентили посчитаны по гистограмме (30d и архив), а не по
	// точным значениям сырого журнала.
	Approximate bool    `json:"approximate"`
	Totals      Totals  `json:"totals"`
	Series      []Point `json:"series"`
	Tools       []Row   `json:"tools"`
	Servers     []Row   `json:"servers"`
	Clients     []Row   `json:"clients"`
	// BySet — разрез по наборам; только у ответа «все наборы», и только по
	// наборам, где в этом периоде были вызовы.
	BySet       []SetRow `json:"bySet,omitempty"`
	Unreachable []string `json:"unreachable,omitempty"`
	// Errors — файлы истории, которые существуют, но не прочитались или не
	// разобрались: без этого списка битый журнал выглядел бы как ноль вызовов.
	Errors []string `json:"errors,omitempty"`
}

// step is the series granularity.
type step int

const (
	stepHour step = iota
	stepDay
	stepMonth
)

func (s step) truncate(t time.Time) time.Time {
	switch s {
	case stepHour:
		return t.Truncate(time.Hour)
	case stepMonth:
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	default:
		return startOfDay(t)
	}
}

// acc accumulates one group of calls, exactly and as a histogram at once: the
// exact distribution is unused when the answer is approximate.
type acc struct {
	calls    int64
	failures int64
	totalMs  int64
	// exact — счётчик значений ms: процентиль остаётся точным, а память —
	// O(различных латентностей), а не O(строк). Журнал за 7 суток читается
	// потоково, поэтому список значений в память не помещается; nil в
	// приблизительном режиме, там процентиль берётся из hist.
	exact map[int64]int64
	hist  Hist
}

func (a *acc) addCall(ms int64, failed bool) {
	a.calls++
	a.totalMs += ms
	if failed {
		a.failures++
	}
	if a.exact != nil {
		a.exact[ms]++
	}
	a.hist[histIndex(ms)]++
}

func (a *acc) addTriple(t Triple) {
	a.calls += t.Calls
	a.failures += t.Failures
	a.totalMs += t.TotalMs
	for i, n := range t.Hist {
		a.hist[i] += n
	}
}

func (a *acc) totals(approx bool) Totals {
	p50, p95 := a.percentiles(approx)
	return Totals{Calls: a.calls, Failures: a.failures, P50Ms: p50, P95Ms: p95}
}

// percentiles: exact from the latency distribution when the period is ≤ 7d,
// otherwise the middle of the histogram bucket.
func (a *acc) percentiles(approx bool) (int64, int64) {
	if !approx {
		return exactQuantile(a.exact, 0.50), exactQuantile(a.exact, 0.95)
	}
	return histQuantile(a.hist, 0.50), histQuantile(a.hist, 0.95)
}

// exactQuantile is quantile over the values the distribution remembers: one
// step per distinct latency, so the sort costs distinct values, not calls.
func exactQuantile(counts map[int64]int64, q float64) int64 {
	if len(counts) == 0 {
		return 0
	}
	values := make([]int64, 0, len(counts))
	var n int64
	for ms, c := range counts {
		values = append(values, ms)
		n += c
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	rank := int64(q * float64(n-1))
	var cum int64
	for _, ms := range values {
		cum += counts[ms]
		if rank < cum {
			return ms
		}
	}
	return values[len(values)-1]
}

// histQuantile is the bucket where rank lands, reported by its middle.
func histQuantile(h Hist, q float64) int64 {
	var n int64
	for _, c := range h {
		n += c
	}
	if n == 0 {
		return 0
	}
	rank := int64(q * float64(n-1))
	var cum int64
	for i, c := range h {
		cum += c
		if rank < cum {
			return histMid(i)
		}
	}
	return histMid(len(h) - 1)
}

// bundle aggregates every group one answer needs in a single pass.
type bundle struct {
	step    step
	approx  bool
	filter  Query
	totals  acc
	tools   map[[2]string]*acc
	servers map[string]*acc
	clients map[string]*acc
	series  map[time.Time]*acc
	sets    map[string]*acc
	errs    []string
}

func newBundle(st step, approx bool, filter Query) *bundle {
	b := &bundle{
		step:    st,
		approx:  approx,
		filter:  filter,
		tools:   map[[2]string]*acc{},
		servers: map[string]*acc{},
		clients: map[string]*acc{},
		series:  map[time.Time]*acc{},
		sets:    map[string]*acc{},
	}
	if !approx {
		b.totals.exact = map[int64]int64{}
	}
	return b
}

func (b *bundle) addErr(src Source, path string, err error) {
	if err == nil {
		return
	}
	label := filepath.Base(path)
	if src.Set != "" {
		label = src.Set + ": " + label
	}
	b.errs = append(b.errs, fmt.Sprintf("%s: %v", label, err))
}

func (b *bundle) matches(client, server, tool string) bool {
	return (b.filter.Client == "" || b.filter.Client == client) &&
		(b.filter.Server == "" || b.filter.Server == server) &&
		(b.filter.Tool == "" || b.filter.Tool == tool)
}

// Source is one set's history directory. The set name labels the answer's
// bySet rows, so an aggregate answer says where the calls came from.
type Source struct {
	Set string
	Dir string
}

func (b *bundle) addRaw(set string, l rawLine) {
	if !b.matches(l.Client, l.Server, l.Tool) {
		return
	}
	for _, a := range b.groups(l.Time, l.Client, l.Server, l.Tool) {
		a.addCall(l.MS, l.Failed)
	}
	if a := b.setAcc(set); a != nil {
		a.addCall(l.MS, l.Failed)
	}
}

func (b *bundle) addTriple(set string, t Triple, when time.Time) {
	if !b.matches(t.Client, t.Server, t.Tool) {
		return
	}
	for _, a := range b.groups(when, t.Client, t.Server, t.Tool) {
		a.addTriple(t)
	}
	if a := b.setAcc(set); a != nil {
		a.addTriple(t)
	}
}

// setAcc is the bySet row of one set. It remembers counters and total time
// only: the breakdown carries no percentiles, so no distribution is kept.
func (b *bundle) setAcc(set string) *acc {
	if set == "" {
		return nil
	}
	a := b.sets[set]
	if a == nil {
		a = &acc{}
		b.sets[set] = a
	}
	return a
}

func (b *bundle) groups(when time.Time, client, server, tool string) []*acc {
	exact := !b.approx
	return []*acc{
		&b.totals,
		bucketOf(&b.tools, [2]string{server, tool}, exact),
		bucketOf(&b.servers, server, exact),
		bucketOf(&b.clients, client, exact),
		bucketOf(&b.series, b.step.truncate(when), exact),
	}
}

func bucketOf[K comparable](m *map[K]*acc, k K, exact bool) *acc {
	a := (*m)[k]
	if a == nil {
		a = &acc{}
		if exact {
			a.exact = map[int64]int64{}
		}
		(*m)[k] = a
	}
	return a
}

func (b *bundle) result(period string, from, to time.Time) Result {
	res := Result{
		Period:      period,
		From:        from,
		To:          to,
		Approximate: b.approx,
		Totals:      b.totals.totals(b.approx),
		Series:      make([]Point, 0, len(b.series)),
		Tools:       make([]Row, 0, len(b.tools)),
		Servers:     make([]Row, 0, len(b.servers)),
		Clients:     make([]Row, 0, len(b.clients)),
		Errors:      b.errs,
	}
	for t, a := range b.series {
		tot := a.totals(b.approx)
		res.Series = append(res.Series, Point{T: t, Calls: tot.Calls, Failures: tot.Failures, P50Ms: tot.P50Ms, P95Ms: tot.P95Ms})
	}
	sort.Slice(res.Series, func(i, j int) bool { return res.Series[i].T.Before(res.Series[j].T) })

	for k, a := range b.tools {
		res.Tools = append(res.Tools, rowOf(Row{Server: k[0], Tool: k[1]}, a, b.approx))
	}
	sort.Slice(res.Tools, func(i, j int) bool {
		if res.Tools[i].Server != res.Tools[j].Server {
			return res.Tools[i].Server < res.Tools[j].Server
		}
		return res.Tools[i].Tool < res.Tools[j].Tool
	})
	for k, a := range b.servers {
		res.Servers = append(res.Servers, rowOf(Row{Server: k}, a, b.approx))
	}
	sort.Slice(res.Servers, func(i, j int) bool { return res.Servers[i].Server < res.Servers[j].Server })
	for k, a := range b.clients {
		res.Clients = append(res.Clients, rowOf(Row{Client: k}, a, b.approx))
	}
	sort.Slice(res.Clients, func(i, j int) bool { return res.Clients[i].Client < res.Clients[j].Client })
	// Набор без вызовов в этом периоде — не строка с нулями, а отсутствие
	// строки: таблица показывает работу, а не список реестра.
	for set, a := range b.sets {
		if a.calls == 0 {
			continue
		}
		res.BySet = append(res.BySet, SetRow{Set: set, Calls: a.calls, Failures: a.failures, TotalMs: a.totalMs})
	}
	sort.Slice(res.BySet, func(i, j int) bool { return res.BySet[i].Set < res.BySet[j].Set })
	return res
}

func rowOf(r Row, a *acc, approx bool) Row {
	t := a.totals(approx)
	r.Calls, r.Failures, r.P50Ms, r.P95Ms = t.Calls, t.Failures, t.P50Ms, t.P95Ms
	return r
}

// QuerySets answers one period from the given sources — one directory per set,
// so set=all is just every source. A missing directory contributes nothing, a
// broken journal line is skipped. With a set attached to each source the answer
// carries the bySet breakdown, counted in the same pass as the totals.
func QuerySets(sources []Source, q Query, now time.Time) Result {
	today := startOfDay(now)
	switch q.Period {
	case PeriodToday:
		b := newBundle(q.stepFor(stepHour), false, q)
		for _, src := range sources {
			readRawDay(src, today, b)
		}
		return b.result(q.Period, today, now)

	case Period7d:
		b := newBundle(q.stepFor(stepHour), false, q)
		for _, src := range sources {
			for i := 0; i < 7; i++ {
				readRawDay(src, today.AddDate(0, 0, -i), b)
			}
		}
		return b.result(q.Period, today.AddDate(0, 0, -6), now)

	case Period30d:
		b := newBundle(q.stepFor(stepDay), true, q)
		for _, src := range sources {
			readLast30(src, today, b)
		}
		return b.result(q.Period, today.AddDate(0, 0, -(DayDays-1)), now)

	case PeriodArchive:
		b := newBundle(q.stepFor(stepMonth), true, q)
		archiveStart := today.AddDate(0, 0, -(DayDays - 1))
		from := time.Time{}
		for _, src := range sources {
			if d := readMonths(src, archiveStart, b); !d.IsZero() && (from.IsZero() || d.Before(from)) {
				from = d
			}
		}
		if from.IsZero() {
			from = archiveStart
		}
		return b.result(q.Period, from, archiveStart)
	}
	return Result{Period: q.Period, From: today, To: today}
}

// stepFor: bucket=day|hour asks for that step; anything finer than the source
// (hour on day files) keeps the source step.
func (q Query) stepFor(dflt step) step {
	switch q.Bucket {
	case "day":
		return stepDay
	case "month":
		return stepMonth
	}
	return dflt
}

// fileCache хранит разобранные файлы истории по пути с проверкой mtime+size:
// панель спрашивает один и тот же период повторно, а файлы меняются только
// записью. Журнал сегодняшнего дня растёт, поэтому он и перечитывается.
type cacheEntry struct {
	mtime time.Time
	size  int64
	val   any
}

const cacheMax = 4096

// cacheMaxBytes — байтовый потолок кэша по размеру файлов на диске: один
// raw-сегмент до 32 МиБ, а разобранный []rawLine тяжелее файла, поэтому без
// потолка окно 7d складывает в память весь журнал. Шов для тестов.
var cacheMaxBytes int64 = 64 << 20

var fileCache = struct {
	sync.Mutex
	m     map[string]cacheEntry
	bytes int64
}{m: map[string]cacheEntry{}}

// cached отдаёт разобранное значение, если файл не менялся с прошлого раза.
// Отсутствующий файл — (nil, nil); битый или нечитаемый файл — ошибка, и не
// кэшируется. Путь вне каталога набора (обход каталога) — тоже ошибка.
func cached(path string, load func() (any, error)) (any, error) {
	if !safepath.Path(path) {
		return nil, errors.New("путь вне каталога набора")
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	fileCache.Lock()
	entry, ok := fileCache.m[path]
	fileCache.Unlock()
	if ok && entry.size == info.Size() && entry.mtime.Equal(info.ModTime()) {
		return entry.val, nil
	}
	val, err := load()
	if err != nil {
		return nil, err
	}
	fileCache.Lock()
	if old, ok := fileCache.m[path]; ok {
		fileCache.bytes -= old.size
		delete(fileCache.m, path)
	}
	entry = cacheEntry{mtime: info.ModTime(), size: info.Size(), val: val}
	if entry.size <= cacheMaxBytes {
		for len(fileCache.m) > 0 && (len(fileCache.m) >= cacheMax || fileCache.bytes+entry.size > cacheMaxBytes) {
			n := len(fileCache.m) / 4
			if n < 1 {
				n = 1
			}
			fileCache.bytes -= evictOldest(fileCache.m, n)
		}
		fileCache.m[path] = entry
		fileCache.bytes += entry.size
	}
	fileCache.Unlock()
	return val, nil
}

// evictOldest освобождает n записей кэша, начиная с самых старых по mtime:
// четверть разом дешевле, чем искать одну запись на каждый файл, а свежие
// записи, к которым панель вернётся в том же запросе, остаются. Возвращает
// освобождённый объём файлов.
func evictOldest(m map[string]cacheEntry, n int) int64 {
	if n < 1 {
		n = 1
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]].mtime.Before(m[keys[j]].mtime) })
	var freed int64
	for _, k := range keys[:min(n, len(keys))] {
		freed += m[k].size
		delete(m, k)
	}
	return freed
}

func loadRaw(path string) ([]rawLine, error) {
	v, err := cached(path, func() (any, error) {
		out := []rawLine{}
		err := scanRaw(path, func(l rawLine) { out = append(out, l) })
		return out, err
	})
	if v == nil {
		return nil, err
	}
	return v.([]rawLine), err
}

func loadDay(path string) (dayFile, bool, error) {
	v, err := cached(path, func() (any, error) { return readDayFile(path) })
	if v == nil {
		return dayFile{}, false, err
	}
	return v.(dayFile), true, err
}

func loadMonth(path string) (monthFile, bool, error) {
	v, err := cached(path, func() (any, error) {
		var mf monthFile
		raw, err := readHistoryFile(path)
		if err != nil {
			return mf, err
		}
		return mf, json.Unmarshal(raw, &mf)
	})
	if v == nil {
		return monthFile{}, false, err
	}
	return v.(monthFile), true, err
}

func readRawDay(src Source, day time.Time, b *bundle) {
	for _, path := range rawSegments(src.Dir, day) {
		lines, err := loadRaw(path)
		if err != nil {
			b.addErr(src, path, err)
			continue
		}
		for _, l := range lines {
			b.addRaw(src.Set, l)
		}
	}
}

// readLast30 prefers the day file and falls back to the raw journal of days
// the rotation has not folded yet (today and everything since it last ran).
// A broken day file with a raw journal still on disk is answered from raw with
// an explicit warning instead of silently dropping the day.
func readLast30(src Source, today time.Time, b *bundle) {
	for i := 0; i < DayDays; i++ {
		day := today.AddDate(0, 0, -i)
		path := filepath.Join(src.Dir, "day-"+day.Format(dayLayout)+".json")
		df, ok, err := loadDay(path)
		if err != nil {
			if raw := rawSegments(src.Dir, day); len(raw) > 0 {
				b.addErr(src, path, fmt.Errorf("%w; чтение по raw-журналу", err))
				readRawDay(src, day, b)
				continue
			}
			b.addErr(src, path, err)
			continue
		}
		if ok {
			for _, t := range df.Triples {
				b.addTriple(src.Set, t, day)
			}
			continue
		}
		readRawDay(src, day, b)
	}
}

// readMonths feeds month files, the day files nobody folded and raw days with
// neither — a set stopped for good keeps its data on disk, and the archive
// must not lose it. Each day is counted once: month over day over raw. Reports
// the earliest archived day.
func readMonths(src Source, archiveStart time.Time, b *bundle) time.Time {
	paths, _ := filepath.Glob(filepath.Join(src.Dir, "month-*.json"))
	from := time.Time{}
	folded := map[string]bool{}
	seen := map[string]bool{}
	emit := func(d time.Time, triples []Triple) {
		if from.IsZero() || d.Before(from) {
			from = d
		}
		for _, t := range triples {
			b.addTriple(src.Set, t, d)
		}
	}
	for _, p := range paths {
		mf, ok, err := loadMonth(p)
		if err != nil {
			b.addErr(src, p, err)
			continue
		}
		if !ok {
			continue
		}
		for day, triples := range mf.Days {
			d, err := time.ParseInLocation(dayLayout, day, time.Local)
			if err != nil {
				continue
			}
			folded[day] = true
			seen[day] = true
			emit(d, triples)
		}
	}
	days, _ := filepath.Glob(filepath.Join(src.Dir, "day-*.json"))
	for _, p := range days {
		d, ok := dayOf(p, "day-", ".json")
		if !ok {
			continue
		}
		key := d.Format(dayLayout)
		if !d.Before(archiveStart) || folded[key] || seen[key] {
			continue
		}
		df, ok, err := loadDay(p)
		if err != nil {
			// Битый day-файл, но raw ещё лежит: считаем по нему и говорим об этом.
			raw := rawSegments(src.Dir, d)
			if len(raw) > 0 {
				triples, rerr := readRawDayTriples(raw)
				if rerr == nil {
					b.addErr(src, p, fmt.Errorf("%w; чтение по raw-журналу", err))
					seen[key] = true
					emit(d, triples)
					continue
				}
				b.addErr(src, p, fmt.Errorf("%w; raw: %w", err, rerr))
				seen[key] = true
				continue
			}
			b.addErr(src, p, err)
			seen[key] = true
			continue
		}
		if !ok {
			continue
		}
		seen[key] = true
		emit(d, df.Triples)
	}
	// Сырые дни без свёртки: набор давно остановлен, ротация его уже не
	// касается, а данные всё ещё лежат на диске.
	raws, _ := filepath.Glob(filepath.Join(src.Dir, "raw-*.jsonl"))
	rawDays := map[string][]string{}
	for _, p := range raws {
		d, _, ok := rawDayOf(p)
		if !ok {
			continue
		}
		key := d.Format(dayLayout)
		if !d.Before(archiveStart) || folded[key] || seen[key] {
			continue
		}
		rawDays[key] = append(rawDays[key], p)
	}
	keys := make([]string, 0, len(rawDays))
	for k := range rawDays {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		paths := rawDays[key]
		sortRawSegmentPaths(paths)
		d, err := time.ParseInLocation(dayLayout, key, time.Local)
		if err != nil {
			continue
		}
		triples, err := readRawDayTriples(paths)
		if err != nil {
			b.addErr(src, paths[0], err)
			continue
		}
		emit(d, triples)
	}
	return from
}
