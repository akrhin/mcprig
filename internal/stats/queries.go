package stats

// Журнал запросов search_tools — настоящие запросы для замороженного eval.
//
// Параметры инструментов сюда не попадают: в строке только текст запроса и
// что из него выбралось. Журнал включён ровно там же, где история вызовов:
// нет истории (статистика выключена) — нет и журнала.

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// queryDailyMax — суточный бюджет журнала запросов search_tools: как
// rawDailyMax у сырого журнала, он ограничивает рост диска, даже если
// клиент шлёт большие запросы. Исчерпан — новые строки отбрасываются и
// считаются в dropped.
const queryDailyMax = 64 << 20

// queryMaxDailyBytes — действующий потолок; шов для тестов.
var queryMaxDailyBytes int64 = queryDailyMax

// QueryLine is one search_tools call as it lands in queries-YYYY-MM-DD.jsonl.
// Top carries at most the first three (server, command) picks, in answer order.
type QueryLine struct {
	Time        time.Time   `json:"time"`
	Client      string      `json:"client"`
	Query       string      `json:"query"`
	Server      string      `json:"server"`
	Limit       int         `json:"limit"`
	Hits        int         `json:"hits"`
	Top         [][2]string `json:"top"`
	Dense       string      `json:"dense"`
	DenseError  string      `json:"dense_error,omitempty"`
	Rerank      string      `json:"rerank"`
	RerankError string      `json:"rerank_error,omitempty"`
	MS          int64       `json:"ms"`
}

// queryWriter appends lines to the journal of the line's own day — the same
// rule as rawWriter, so a set that ran past midnight writes two files.
type queryWriter struct {
	dir       string
	file      *os.File
	day       string
	warned    bool
	dayBytes  int64
	budgetDay string
	dropped   *atomic.Int64
	log       *slog.Logger
	warnedDay string
}

func (w *queryWriter) write(l QueryLine) error {
	if l.Top == nil {
		l.Top = [][2]string{}
	}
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
		w.budgetDay = day
		w.dayBytes = queryDayBytes(w.dir, day)
	}
	// Суточный бюджет: при исчерпании строки отбрасываются и считаются в
	// dropped, search_tools не ждёт; после рестарта счёт идёт по файлу на диске.
	if queryMaxDailyBytes > 0 && w.dayBytes+int64(len(b)) > queryMaxDailyBytes {
		w.drop(day)
		return nil
	}
	if w.file == nil || w.day != day {
		if err := w.close(); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(w.dir, "queries-"+day+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		w.file, w.day = f, day
	}
	n, err := w.file.Write(b)
	w.dayBytes += int64(n)
	return err
}

func (w *queryWriter) drop(day string) {
	if w.dropped != nil {
		w.dropped.Add(1)
	}
	if w.warnedDay == day {
		return
	}
	w.warnedDay = day
	if w.log != nil {
		w.log.Warn("stats: суточный лимит журнала запросов исчерпан — строки отбрасываются",
			"dir", w.dir, "day", day, "limit", queryMaxDailyBytes)
	}
}

// queryDayBytes — размер существующего файла журнала за день на диске.
func queryDayBytes(dir, day string) int64 {
	if info, err := os.Stat(filepath.Join(dir, "queries-"+day+".jsonl")); err == nil {
		return info.Size()
	}
	return 0
}

func (w *queryWriter) close() error {
	var err error
	if w.file != nil {
		err = w.file.Close()
	}
	w.file, w.day = nil, ""
	return err
}
