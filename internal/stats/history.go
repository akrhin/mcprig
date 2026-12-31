package stats

// История вызовов на диске.
//
// Счётчики Recorder живут в памяти процесса: перезапуск набора их обнуляет, а
// панель спрашивает «что было вчера». Поэтому каждый вызов дублируется в
// каталог stats рядом с конфигом набора:
//
//	raw-YYYY-MM-DD.jsonl   по строке на вызов, сегодня + RawDays
//	queries-YYYY-MM-DD.jsonl  тексты search_tools, тот же день что и строка, до QueryDays
//	day-YYYY-MM-DD.json    суточная агрегация, до DayDays
//	month-YYYY-MM.json     месяцы старше DayDays, хранятся всегда
//
// Запись идёт через канал: вызов инструмента не ждёт диска, а переполненный
// канал теряет строку и считает её в dropped.

import (
	"bufio"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

const (
	// RawDays — сколько суток хранится сырой журнал: сегодня плюс RawDays.
	RawDays = 7
	// DayDays — сколько суток живёт суточная агрегация; старше — только месяц.
	DayDays = 30
	// QueryDays — сколько суток живёт журнал запросов search_tools, как суточная агрегация.
	QueryDays = 30

	// queueSize — длина канала записи. Строка весит около 120 байт, канал
	// переживает всплеск, не блокируя вызов.
	queueSize = 1024
	// rotateEvery — период суточной ротации и уборки.
	rotateEvery = 24 * time.Hour
	// rawSegmentMax — потолок одного файла raw-YYYY-MM-DD[.N].jsonl: при
	// превышении в пределах суток открывается следующий сегмент того же дня.
	rawSegmentMax = 32 << 20
	// rawDailyMax — суточный бюджет сырого журнала суммарно по всем сегментам
	// дня: он ограничивает рост диска, даже когда минутный поток выше сегмента.
	// Исчерпан — новые строки отбрасываются и считаются в dropped.
	rawDailyMax = 256 << 20

	dayLayout   = "2006-01-02"
	monthLayout = "2006-01"
)

// rawMaxSegmentBytes и rawMaxDailyBytes — действующие потолки; швы для тестов.
var (
	rawMaxSegmentBytes int64 = rawSegmentMax
	rawMaxDailyBytes   int64 = rawDailyMax
)

// histBounds — верхние границы корзин гистограммы в миллисекундах. Последняя
// корзина открытая (+∞).
var histBounds = [...]int64{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000}

// Hist — гистограмма латентности в фиксированных корзинах.
type Hist [len(histBounds) + 1]int64

// histIndex — корзина значения ms.
func histIndex(ms int64) int {
	for i, hi := range histBounds {
		if ms <= hi {
			return i
		}
	}
	return len(histBounds)
}

// histMid — середина корзины: латентность, которую гистограмма выдаёт за
// перцентиль. Открытая корзина считается как (10001, 20000).
func histMid(i int) int64 {
	if i >= len(histBounds) {
		lo := histBounds[len(histBounds)-1] + 1
		return lo + lo/2
	}
	var lo int64
	if i > 0 {
		lo = histBounds[i-1] + 1
	}
	return (lo + histBounds[i]) / 2
}

// Triple is one (client, server, tool) aggregate in a day or month file.
type Triple struct {
	Client   string `json:"client"`
	Server   string `json:"server"`
	Tool     string `json:"tool"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
	TotalMs  int64  `json:"totalMs"`
	Hist     Hist   `json:"hist"`
	LastMs   int64  `json:"lastMs"`
}

// rawLine is one line of raw-YYYY-MM-DD.jsonl. Err нужен, чтобы причина провала
// читалась из истории, а не терялась вместе с памятью набора; потолок и одна
// строка — чтобы тело запроса из ошибки апстрима не раздувало журнал.
type rawLine struct {
	Time   time.Time `json:"time"`
	Client string    `json:"client"`
	Server string    `json:"server"`
	Tool   string    `json:"tool"`
	MS     int64     `json:"ms"`
	Failed bool      `json:"failed"`
	Err    string    `json:"err,omitempty"`
}

// maxErrText — потолок текста ошибки в строке журнала, в байтах.
const maxErrText = 300

// cutRune обрезает строку до n байт по границе руны: разрезанная руна в
// журнале и в метках счётчиков выглядела бы мусором.
func cutRune(s string, n int) string {
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// cleanErrText делает текст ошибки пригодным для одной строки JSONL: переводы
// строк заменяются пробелом, длинный текст режется по границе руны.
// Отсутствие поля в старых строках разбор переживает: пустая строка — не ошибка.
func cleanErrText(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	if len(s) <= maxErrText {
		return s
	}
	return cutRune(s, maxErrText) + "…"
}

type dayFile struct {
	Day     string   `json:"day"`
	Triples []Triple `json:"triples"`
}

// monthFile хранит вклад по дням, а не готовую сумму: повторная свёртка того
// же дня перезаписывает его, а не удваивает счётчики.
type monthFile struct {
	Month string              `json:"month"`
	Days  map[string][]Triple `json:"days"`
}

// History пишет историю в один каталог. Одна горутина пишет и раз в сутки
// применяет ретенцию; вызывающие только кладут строку в канал.
type History struct {
	dir     string
	ch      chan rawLine
	qch     chan QueryLine
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	dropped atomic.Int64
	log     *slog.Logger
	// sendMu отделяет отправку от закрытия: Close ставит closed под Lock,
	// поэтому строка, принятая в канал, уже не может потеряться в дребезге
	// «каналы пусты» → return.
	sendMu sync.RWMutex
	closed atomic.Bool
	errMu  sync.Mutex
	err    error
	// stopHook — шов теста: строки, пришедшие в каналы к моменту Stop, до drain.
	stopHook func()
}

// OpenHistory создаёт каталог истории и запускает писателя. Ротация идёт в
// его горутине: набор мог не работать сутки и дольше, но старт из-за уборки
// ждать не должен.
func OpenHistory(dir string, log *slog.Logger) (*History, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	h := &History{
		dir:  dir,
		ch:   make(chan rawLine, queueSize),
		qch:  make(chan QueryLine, queueSize),
		stop: make(chan struct{}),
		done: make(chan struct{}),
		log:  log,
	}
	go h.run()
	return h, nil
}

// Record queues one finished call. A full queue drops the line and counts it:
// the tool call never waits for the disk. Текст ошибки обрезается до maxErrText.
func (h *History) Record(client, server, tool string, ms int64, err error) {
	l := rawLine{Time: timeNow(), Client: client, Server: server, Tool: tool, MS: ms, Failed: err != nil}
	if err != nil {
		l.Err = cleanErrText(err.Error())
	}
	h.sendMu.RLock()
	defer h.sendMu.RUnlock()
	if h.closed.Load() {
		h.dropped.Add(1)
		return
	}
	select {
	case h.ch <- l:
	default:
		h.dropped.Add(1)
	}
}

// RecordQuery queues one search_tools line for the query journal. Same rule as
// Record: the caller never waits for the disk, a full queue drops the line.
func (h *History) RecordQuery(l QueryLine) {
	h.sendMu.RLock()
	defer h.sendMu.RUnlock()
	if h.closed.Load() {
		h.dropped.Add(1)
		return
	}
	select {
	case h.qch <- l:
	default:
		h.dropped.Add(1)
	}
}

// Dropped reports lines lost to a full queue since start.
func (h *History) Dropped() int64 { return h.dropped.Load() }

// Close drains the queue and stops the writer. The flag is set under the same
// lock Record sends under, so a line either reaches the queue before close(stop)
// or is counted as dropped — it never slips between the drain and the return.
// Ошибки записи при дренаже накапливаются и возвращаются вызывающему.
func (h *History) Close() error {
	h.once.Do(func() {
		h.sendMu.Lock()
		h.closed.Store(true)
		close(h.stop)
		h.sendMu.Unlock()
	})
	<-h.done
	h.errMu.Lock()
	defer h.errMu.Unlock()
	return h.err
}

func (h *History) recordErr(what string, err error) {
	if err == nil {
		return
	}
	h.errMu.Lock()
	h.err = errors.Join(h.err, fmt.Errorf("%s: %w", what, err))
	h.errMu.Unlock()
	if h.log != nil {
		h.log.Warn("stats: "+what, "err", err)
	}
}

func (h *History) run() {
	defer close(h.done)
	if err := Rotate(h.dir, timeNow(), h.log); err != nil && h.log != nil {
		h.log.Warn("stats: ротация", "dir", h.dir, "err", err)
	}
	ticker := time.NewTicker(rotateEvery)
	defer ticker.Stop()
	w := &rawWriter{dir: h.dir, dropped: &h.dropped, log: h.log}
	defer func() { h.recordErr("закрытие журнала", w.close()) }()
	qw := &queryWriter{dir: h.dir, dropped: &h.dropped, log: h.log}
	defer func() { h.recordErr("закрытие журнала запросов", qw.close()) }()

	for {
		select {
		case l := <-h.ch:
			if err := w.write(l); err != nil && h.log != nil {
				h.log.Warn("stats: запись", "err", err)
			}
		case l := <-h.qch:
			// A broken journal is reported once per process: a full disk would
			// otherwise turn every search into another log line.
			if err := qw.write(l); err != nil && !qw.warned {
				qw.warned = true
				if h.log != nil {
					h.log.Warn("stats: журнал запросов", "err", err)
				}
			}
		case <-ticker.C:
			h.recordErr("закрытие журнала", w.close())
			h.recordErr("закрытие журнала запросов", qw.close())
			if err := Rotate(h.dir, timeNow(), h.log); err != nil && h.log != nil {
				h.log.Warn("stats: ротация", "err", err)
			}
		case <-h.stop:
			if h.stopHook != nil {
				h.stopHook()
			}
			h.drain(w, qw)
			return
		}
	}
}

// drain дописывает строки, уже принятые в канал до Close: ошибки записи
// накапливаются и возвращаются через Close, а не теряются в `_ =`.
func (h *History) drain(w *rawWriter, qw *queryWriter) {
	for {
		select {
		case l := <-h.ch:
			h.recordErr("дренаж журнала", w.write(l))
		case l := <-h.qch:
			h.recordErr("дренаж журнала запросов", qw.write(l))
		default:
			return
		}
	}
}

// rawWriter appends lines to the journal of the line's own day, rotating the
// day into raw-YYYY-MM-DD.N.jsonl segments once a segment reaches the limit,
// and stops writing once the day's total budget is spent.
type rawWriter struct {
	dir  string
	file *os.File
	day  string
	seg  int
	size int64
	// dayBytes — суммарный размер всех сегментов дня (с диска и дописанный);
	// budgetDay — день, для которого он посчитан.
	dayBytes  int64
	budgetDay string
	dropped   *atomic.Int64
	log       *slog.Logger
	warnedDay string
}

func (w *rawWriter) write(l rawLine) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	day := l.Time.Format(dayLayout)
	if w.budgetDay != day {
		if err := w.close(); err != nil {
			return err
		}
		w.day = day
		w.budgetDay = day
		w.seg, w.size = 0, 0
		w.dayBytes = rawDayBytes(w.dir, day)
	}
	// Суточный бюджет: при исчерпании строки отбрасываются и считаются в
	// dropped, вызов инструмента не ждёт; после рестарта счёт идёт по диску.
	if rawMaxDailyBytes > 0 && w.dayBytes+int64(len(b)) > rawMaxDailyBytes {
		w.drop(day)
		return nil
	}
	if w.file == nil {
		if err := w.open(day, -1); err != nil {
			return err
		}
	}
	if rawMaxSegmentBytes > 0 && w.size > 0 && w.size+int64(len(b)) > rawMaxSegmentBytes {
		next := w.seg + 1
		if err := w.close(); err != nil {
			return err
		}
		if err := w.open(day, next); err != nil {
			return err
		}
	}
	n, err := w.file.Write(b)
	w.size += int64(n)
	w.dayBytes += int64(n)
	return err
}

func (w *rawWriter) drop(day string) {
	if w.dropped != nil {
		w.dropped.Add(1)
	}
	if w.warnedDay == day {
		return
	}
	w.warnedDay = day
	if w.log != nil {
		w.log.Warn("stats: суточный лимит журнала исчерпан — строки отбрасываются",
			"dir", w.dir, "day", day, "limit", rawMaxDailyBytes)
	}
}

// rawDayBytes — суммарный размер существующих сегментов дня на диске.
func rawDayBytes(dir, day string) int64 {
	d, err := time.ParseInLocation(dayLayout, day, time.Local)
	if err != nil {
		return 0
	}
	var total int64
	for _, p := range rawSegments(dir, d) {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	return total
}

// open открывает последний сегмент дня (next < 0), продолжая его после рестарта,
// либо явный next при ротации по размеру.
func (w *rawWriter) open(day string, next int) error {
	d, err := time.ParseInLocation(dayLayout, day, time.Local)
	if err != nil {
		return err
	}
	seg, size := 0, int64(0)
	if next >= 0 {
		seg = next
	} else if segs := rawSegments(w.dir, d); len(segs) > 0 {
		last := segs[len(segs)-1]
		if _, lastSeg, ok := rawDayOf(last); ok {
			seg = lastSeg
			if info, err := os.Stat(last); err == nil {
				size = info.Size()
			}
		}
	}
	if rawMaxSegmentBytes > 0 && next < 0 && size >= rawMaxSegmentBytes {
		seg++
	}
	f, err := os.OpenFile(rawSegmentPath(w.dir, d, seg), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	w.file, w.day, w.seg, w.size = f, day, seg, size
	return nil
}

func (w *rawWriter) close() error {
	var err error
	if w.file != nil {
		err = w.file.Close()
	}
	w.file, w.day, w.seg, w.size = nil, "", 0, 0
	return err
}

// rawSegmentPath возвращает путь сегмента: seg == 0 — исторический
// raw-YYYY-MM-DD.jsonl, дальше raw-YYYY-MM-DD.N.jsonl.
func rawSegmentPath(dir string, day time.Time, seg int) string {
	if seg <= 0 {
		return filepath.Join(dir, "raw-"+day.Format(dayLayout)+".jsonl")
	}
	return filepath.Join(dir, fmt.Sprintf("raw-%s.%d.jsonl", day.Format(dayLayout), seg))
}

// rawSegments отдаёт сегменты одного дня в порядке записи: сначала .jsonl,
// затем .1.jsonl, .2.jsonl (числовой порядок, не лексический).
func rawSegments(dir string, day time.Time) []string {
	paths, _ := filepath.Glob(filepath.Join(dir, "raw-"+day.Format(dayLayout)+"*.jsonl"))
	var out []string
	for _, p := range paths {
		if d, _, ok := rawDayOf(p); ok && d.Equal(day) {
			out = append(out, p)
		}
	}
	sortRawSegmentPaths(out)
	return out
}

// sortRawSegmentPaths ставит сегменты по номеру: .2 раньше .10, а не по
// лексикографическому порядку имён.
func sortRawSegmentPaths(paths []string) {
	sort.Slice(paths, func(i, j int) bool {
		_, si, _ := rawDayOf(paths[i])
		_, sj, _ := rawDayOf(paths[j])
		return si < sj
	})
}

// rawDayOf разбирает дату и номер сегмента имени raw-YYYY-MM-DD[.N].jsonl.
func rawDayOf(path string) (time.Time, int, bool) {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "raw-") || !strings.HasSuffix(base, ".jsonl") {
		return time.Time{}, 0, false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(base, "raw-"), ".jsonl")
	dayStr, segStr, hasSeg := strings.Cut(mid, ".")
	d, err := time.ParseInLocation(dayLayout, dayStr, time.Local)
	if err != nil {
		return time.Time{}, 0, false
	}
	seg := 0
	if hasSeg {
		n, err := strconv.Atoi(segStr)
		if err != nil || n <= 0 || strconv.Itoa(n) != segStr {
			return time.Time{}, 0, false
		}
		seg = n
	}
	return d, seg, true
}

// Rotate применяет ретенцию на момент now и идемпотентен: законченные сутки
// получают day-файл из сырого журнала, дни старше DayDays уходят в месяц,
// сырой журнал старше RawDays и журнал запросов старше QueryDays удаляются.
// log необязателен: битый day-файл пропускается с предупреждением, а не
// останавливает всю уборку.
func Rotate(dir string, now time.Time, log ...*slog.Logger) error {
	warn := func(msg string, args ...any) {
		if len(log) > 0 && log[0] != nil {
			log[0].Warn(msg, args...)
		}
	}
	var errs []error
	remove := func(p string) {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			warn("stats: не удалён файл ретенции", "path", p, "err", err)
			errs = append(errs, fmt.Errorf("удаление %s: %w", p, err))
		}
	}
	today := startOfDay(now)
	raws, _ := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))

	rawDays := map[string][]string{}
	for _, p := range raws {
		day, _, ok := rawDayOf(p)
		if !ok || !day.Before(today) {
			continue
		}
		key := day.Format(dayLayout)
		rawDays[key] = append(rawDays[key], p)
	}
	// Дни, свёртка которых не удалась: их raw-сегменты ретенция не удаляет,
	// иначе ошибка чтения одного дня стёрла бы его журнал навсегда.
	keepRaw := map[string]bool{}
	for key, paths := range rawDays {
		sortRawSegmentPaths(paths)
		day, _, _ := rawDayOf(paths[0])
		dayName := day.Format(dayLayout)
		out := filepath.Join(dir, "day-"+dayName+".json")
		// Готовая свёртка пропускается только прошедшей validateDayFile:
		// битый или неполный day-файл раньше считался доказательством свёртки,
		// после чего ретенция удаляла исправный raw — последнюю копию данных.
		_, derr := readDayFile(out)
		switch {
		case derr == nil:
			continue
		case !errors.Is(derr, os.ErrNotExist):
			warn("stats: неполный или битый day-файл пересобран из raw", "path", out, "err", derr)
		}
		triples, err := readRawDayTriples(paths)
		if err != nil {
			errs = append(errs, err)
			keepRaw[key] = true
			continue
		}
		if err := writeJSONFile(out, dayFile{Day: dayName, Triples: triples}); err != nil {
			errs = append(errs, err)
			keepRaw[key] = true
		}
	}

	cutoff := today.AddDate(0, 0, -(DayDays - 1))
	days, _ := filepath.Glob(filepath.Join(dir, "day-*.json"))
	for _, p := range days {
		day, ok := dayOf(p, "day-", ".json")
		if !ok || !day.Before(cutoff) {
			continue
		}
		df, err := readDayFile(p)
		if err != nil {
			warn("stats: битый day-файл пропущен", "path", p, "err", err)
			continue
		}
		if err := foldMonth(dir, day, df.Triples); err != nil {
			errs = append(errs, err)
			continue
		}
		remove(p)
	}

	rawCutoff := today.AddDate(0, 0, -RawDays)
	for _, p := range raws {
		if day, _, ok := rawDayOf(p); ok && day.Before(rawCutoff) && !keepRaw[day.Format(dayLayout)] {
			remove(p)
		}
	}

	queryCutoff := today.AddDate(0, 0, -(QueryDays - 1))
	queries, _ := filepath.Glob(filepath.Join(dir, "queries-*.jsonl"))
	for _, p := range queries {
		if day, ok := dayOf(p, "queries-", ".jsonl"); ok && day.Before(queryCutoff) {
			remove(p)
		}
	}
	return errors.Join(errs...)
}

// openHistoryFile — точка чтения истории: тест подменяет её и считает открытия.
var openHistoryFile = os.Open

func readHistoryFile(path string) ([]byte, error) {
	f, err := openHistoryFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// scanRaw reads a journal line by line. A broken line is skipped: a process
// killed mid-write leaves a torn last line, and that must not stop the fold
// or the query.
func scanRaw(path string, fn func(rawLine)) error {
	f, err := openHistoryFile(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var l rawLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		fn(l)
	}
	return sc.Err()
}

// readRawDayTriples folds all segments of one day into per-triple aggregates.
func readRawDayTriples(paths []string) ([]Triple, error) {
	acc := map[[3]string]*Triple{}
	for _, path := range paths {
		if err := scanRaw(path, func(l rawLine) {
			k := [3]string{l.Client, l.Server, l.Tool}
			t := acc[k]
			if t == nil {
				t = &Triple{Client: l.Client, Server: l.Server, Tool: l.Tool}
				acc[k] = t
			}
			t.Calls++
			t.TotalMs += l.MS
			t.LastMs = l.MS
			if l.Failed {
				t.Failures++
			}
			t.Hist[histIndex(l.MS)]++
		}); err != nil {
			return nil, err
		}
	}
	out := make([]Triple, 0, len(acc))
	for _, t := range acc {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		if out[i].Client != out[j].Client {
			return out[i].Client < out[j].Client
		}
		return out[i].Tool < out[j].Tool
	})
	return out, nil
}

// TailFromDir читает сырой журнал каталога и отдаёт хвост вызовов и счётчики
// по тройкам — для панели, когда процесс набора остановлен.
//
// Окно — сегодня и RawDays-1 предыдущих суток, ровно как period=7d у
// /api/stats. Строки идут по убыванию времени и не длиннее limit; счётчики —
// агрегат по всему окну, процентили точные, как у запроса за 7 суток. Каталога
// нет — пустые срезы без ошибки, а битая строка журнала пропускается так же,
// как при свёртке. Существующий, но нечитаемый файл попадает в err.
//
// Память — O(limit) на хвост плюс один читаемый сегмент: сегменты дня идут
// с конца (свежий первым), строки потока сканируются, а хвост держит min-heap
// из худших limit строк. Счётчики по всему окну считаются в том же проходе.
func TailFromDir(dir string, limit int) (tail []Call, counters []Counter, err error) {
	tail, counters = []Call{}, []Counter{}
	var errs []error
	groups := map[[3]string]*acc{}
	today := startOfDay(timeNow())
	segLines := make([][]int, RawDays)
	var h tailHeap
	var all []tailRow
	for i := 0; i < RawDays; i++ {
		day := today.AddDate(0, 0, -i)
		segs := rawSegments(dir, day)
		segLines[i] = make([]int, len(segs))
		for si := len(segs) - 1; si >= 0; si-- {
			path := segs[si]
			local := map[[3]string]*acc{}
			var localHeap tailHeap
			var localAll []tailRow
			line := 0
			scanErr := scanRaw(path, func(l rawLine) {
				k := [3]string{l.Client, l.Server, l.Tool}
				a := local[k]
				if a == nil {
					a = &acc{exact: map[int64]int64{}}
					local[k] = a
				}
				a.addCall(l.MS, l.Failed)
				row := tailRow{
					call: Call{
						Time: l.Time, Client: l.Client, Server: l.Server,
						Tool: l.Tool, Millis: l.MS, Failed: l.Failed, Message: l.Err,
					},
					dayIdx: i, segIdx: si, line: line,
				}
				if limit > 0 {
					localHeap.offer(row, limit)
				} else {
					localAll = append(localAll, row)
				}
				line++
			})
			if scanErr != nil {
				errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(path), scanErr))
				continue
			}
			mergeGroups(groups, local)
			segLines[i][si] = line
			if limit > 0 {
				for _, r := range localHeap {
					h.offer(r, limit)
				}
			} else {
				all = append(all, localAll...)
			}
		}
	}
	rows := all
	if limit > 0 {
		rows = append([]tailRow(nil), h...)
	}
	sort.Slice(rows, func(i, j int) bool { return tailRowBefore(rows[i], rows[j]) })
	// seq — место строки в журнале (день файла и номер строки по всем сегментам
	// дня), а не позиция в скользящем окне чтения: номер переживает рестарт
	// набора и полночь. У равных меток файловый порядок даёт старые строки
	// первыми — обратно живому хвосту, но пагинация самосогласована.
	offsets := make([][]int, RawDays)
	for i := range segLines {
		offsets[i] = make([]int, len(segLines[i])+1)
		for si, n := range segLines[i] {
			offsets[i][si+1] = offsets[i][si] + n
		}
	}
	for _, r := range rows {
		r.call.Seq = seqOf(today.AddDate(0, 0, -r.dayIdx), offsets[r.dayIdx][r.segIdx]+r.line)
		tail = append(tail, r.call)
	}
	for k, a := range groups {
		p50, p95 := a.percentiles(false)
		counters = append(counters, Counter{
			Client: k[0], Server: k[1], Tool: k[2],
			Calls: a.calls, Failures: a.failures, TotalMs: a.totalMs, P50Ms: p50, P95Ms: p95,
		})
	}
	sortCounters(counters)
	return tail, counters, errors.Join(errs...)
}

// tailRow stores a tail candidate with its journal position; Seq is filled
// after all segments of the day are counted.
type tailRow struct {
	call           Call
	dayIdx, segIdx int
	line           int
}

// tailRowBefore is the final tail order: newer time first, and for equal times
// the old stable file order (day, segment, line) from the append path.
func tailRowBefore(a, b tailRow) bool {
	if !a.call.Time.Equal(b.call.Time) {
		return a.call.Time.After(b.call.Time)
	}
	if a.dayIdx != b.dayIdx {
		return a.dayIdx < b.dayIdx
	}
	if a.segIdx != b.segIdx {
		return a.segIdx < b.segIdx
	}
	return a.line < b.line
}

// tailHeap is a min-heap by tailRowBefore reversed: the worst kept row (last
// in final order) is at the root, so a new better row replaces it.
type tailHeap []tailRow

func (h tailHeap) Len() int           { return len(h) }
func (h tailHeap) Less(i, j int) bool { return tailRowBefore(h[j], h[i]) }
func (h tailHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *tailHeap) Push(x any)        { *h = append(*h, x.(tailRow)) }
func (h *tailHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

func (h *tailHeap) offer(r tailRow, limit int) {
	if len(*h) < limit {
		heap.Push(h, r)
		return
	}
	if tailRowBefore(r, (*h)[0]) {
		(*h)[0] = r
		heap.Fix(h, 0)
	}
}

func mergeGroups(dst, src map[[3]string]*acc) {
	for k, a := range src {
		g := dst[k]
		if g == nil {
			g = &acc{exact: map[int64]int64{}}
			dst[k] = g
		}
		g.calls += a.calls
		g.failures += a.failures
		g.totalMs += a.totalMs
		for ms, n := range a.exact {
			g.exact[ms] += n
		}
		for i, n := range a.hist {
			g.hist[i] += n
		}
	}
}

func readDayFile(path string) (dayFile, error) {
	var df dayFile
	b, err := readHistoryFile(path)
	if err != nil {
		return df, err
	}
	if err := json.Unmarshal(b, &df); err != nil {
		return df, fmt.Errorf("%s: %w", path, err)
	}
	if err := validateDayFile(path, &df); err != nil {
		return df, err
	}
	return df, nil
}

func readMonthFile(path string) (monthFile, error) {
	b, err := readHistoryFile(path)
	if err != nil {
		return monthFile{}, err
	}
	return parseMonthFile(path, b)
}

func parseMonthFile(path string, b []byte) (monthFile, error) {
	var mf monthFile
	if err := json.Unmarshal(b, &mf); err != nil {
		return mf, fmt.Errorf("%s: %w", path, err)
	}
	if err := validateMonthFile(path, &mf); err != nil {
		return mf, err
	}
	return mf, nil
}

// validateDayFile is the single day-file integrity check shared by rotation
// and history queries. triples must be present and non-null: an empty [] is
// valid, but missing/null means the file is not proof of a completed rollup.
func validateDayFile(path string, df *dayFile) error {
	want, ok := dayOf(path, "day-", ".json")
	if !ok {
		return fmt.Errorf("%s: неверное имя day-файла", path)
	}
	if df.Day == "" {
		return fmt.Errorf("%s: отсутствует поле day", path)
	}
	day, err := time.ParseInLocation(dayLayout, df.Day, time.Local)
	if err != nil || day.Format(dayLayout) != df.Day {
		return fmt.Errorf("%s: неверное поле day %q", path, df.Day)
	}
	if !day.Equal(want) {
		return fmt.Errorf("%s: поле day %s не совпадает с именем %s", path, df.Day, want.Format(dayLayout))
	}
	if df.Triples == nil {
		return fmt.Errorf("%s: отсутствует поле triples", path)
	}
	return nil
}

// validateMonthFile checks the month container and every day entry in it so a
// malformed month cannot be mistaken for a complete archive rollup.
func validateMonthFile(path string, mf *monthFile) error {
	want, ok := monthOf(path)
	if !ok {
		return fmt.Errorf("%s: неверное имя month-файла", path)
	}
	if mf.Month == "" {
		return fmt.Errorf("%s: отсутствует поле month", path)
	}
	month, err := time.ParseInLocation(monthLayout, mf.Month, time.Local)
	if err != nil || month.Format(monthLayout) != mf.Month {
		return fmt.Errorf("%s: неверное поле month %q", path, mf.Month)
	}
	if !month.Equal(want) {
		return fmt.Errorf("%s: поле month %s не совпадает с именем %s", path, mf.Month, want.Format(monthLayout))
	}
	if mf.Days == nil {
		return fmt.Errorf("%s: отсутствует поле days", path)
	}
	for dayStr, triples := range mf.Days {
		day, err := time.ParseInLocation(dayLayout, dayStr, time.Local)
		if err != nil || day.Format(dayLayout) != dayStr {
			return fmt.Errorf("%s: неверный день %q", path, dayStr)
		}
		if day.Format(monthLayout) != want.Format(monthLayout) {
			return fmt.Errorf("%s: день %s не относится к месяцу %s", path, dayStr, want.Format(monthLayout))
		}
		if triples == nil {
			return fmt.Errorf("%s: день %s: отсутствует поле triples", path, dayStr)
		}
	}
	return nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(b, '\n'))
}

// foldMonth merges one day into its month file. A broken month file is an
// error, not a silent reset: the day stays on disk until the merge succeeds.
func foldMonth(dir string, day time.Time, triples []Triple) error {
	path := filepath.Join(dir, "month-"+day.Format(monthLayout)+".json")
	mf := monthFile{Month: day.Format(monthLayout), Days: map[string][]Triple{}}
	existing, err := readMonthFile(path)
	switch {
	case err == nil:
		mf = existing
	case !os.IsNotExist(err):
		return err
	}
	if triples == nil {
		triples = []Triple{}
	}
	mf.Month = day.Format(monthLayout)
	mf.Days[day.Format(dayLayout)] = triples
	return writeJSONFile(path, mf)
}

func dayOf(path, prefix, suffix string) (time.Time, bool) {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, prefix) || !strings.HasSuffix(base, suffix) {
		return time.Time{}, false
	}
	d, err := time.ParseInLocation(dayLayout, strings.TrimSuffix(strings.TrimPrefix(base, prefix), suffix), time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return d, true
}

func monthOf(path string) (time.Time, bool) {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "month-") || !strings.HasSuffix(base, ".json") {
		return time.Time{}, false
	}
	m, err := time.ParseInLocation(monthLayout, strings.TrimSuffix(strings.TrimPrefix(base, "month-"), ".json"), time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return m, true
}

// seqOf кодирует место строки в журнале: старшие 32 бита — день файла от
// эпохи, младшие — номер строки в raw-YYYY-MM-DD.jsonl. Это не позиция в
// скользящем окне чтения, поэтому номер переживает рестарт набора и полночь.
func seqOf(day time.Time, line int) uint64 {
	y, m, d := day.Date()
	ord := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
	// В <<32 попадают только младшие 32 бита ord, а номер строки и так живёт
	// в младшем слове: маски эквивалентны и делают конверсии int64/int ->
	// uint64 доказанно безопасными (старшие биты отбрасываются сдвигом).
	return uint64(ord&0xFFFFFFFF)<<32 | uint64(line&0xFFFFFFFF)
}

// timeNow — часы истории: тест двигает окно через полночь и фиксирует дату.
var timeNow = time.Now

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
