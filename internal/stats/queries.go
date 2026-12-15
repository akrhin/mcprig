package stats

// Журнал запросов search_tools — настоящие запросы для замороженного eval.
//
// Параметры инструментов сюда не попадают: в строке только текст запроса и
// что из него выбралось. Журнал включён ровно там же, где история вызовов:
// нет истории (статистика выключена) — нет и журнала.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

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
	dir    string
	file   *os.File
	day    string
	warned bool
}

func (w *queryWriter) write(l QueryLine) error {
	if l.Top == nil {
		l.Top = [][2]string{}
	}
	day := l.Time.Format(dayLayout)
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
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = w.file.Write(append(b, '\n'))
	return err
}

func (w *queryWriter) close() error {
	var err error
	if w.file != nil {
		err = w.file.Close()
	}
	w.file, w.day = nil, ""
	return err
}
