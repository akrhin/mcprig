package downstream

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

type partialStartLogFile struct {
	written int
	err     error
}

func (*partialStartLogFile) Write(p []byte) (int, error) { return len(p), nil }
func (f *partialStartLogFile) WriteString(string) (int, error) {
	return f.written, f.err
}
func (*partialStartLogFile) Truncate(int64) error { return nil }

// Фаза 2, п.10: сбой записи метки запуска логируется с текстом причины, а
// частично записанные байты учитываются в w.size.
func TestPhase2ServerLogMarkStartErrorIncludesCauseAndSize(t *testing.T) {
	var buf bytes.Buffer
	f := &partialStartLogFile{written: 4, err: errors.New("диск переполнен")}
	w := &serverLog{
		file:   f,
		log:    slog.New(slog.NewTextHandler(&buf, nil)),
		server: "s1",
	}
	w.markStart()
	if w.size != 4 {
		t.Fatalf("w.size = %d, ожидался учёт частичной записи 4", w.size)
	}
	if log := buf.String(); !strings.Contains(log, "метка запуска не записана") || !strings.Contains(log, "диск переполнен") {
		t.Fatalf("в предупреждении нет текста причины: %s", log)
	}
}

// rawLogHandler пишет сообщение и значения атрибутов в буфер как есть, без
// экранирования slog: так видно, что в лог не просочилась сырая новая строка.
type rawLogHandler struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (h *rawLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *rawLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.buf.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		h.buf.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	h.buf.WriteString("\n")
	return nil
}
func (h *rawLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *rawLogHandler) WithGroup(string) slog.Handler      { return h }

// Раунд 6 CodeQL: враждебное имя сервера и текст ошибки с \n/\r не создают
// поддельную строку журнала: safelog.Value вычищает переводы строк до записи.
func TestPhase2ServerLogHostileValueNoForgedLine(t *testing.T) {
	h := &rawLogHandler{}
	w := &serverLog{server: "s1\nWARN forged\r", log: slog.New(h)}
	w.warn("x")
	w.warn("x", errors.New("boom\nWARN err"))
	got := h.buf.String()
	if strings.Count(got, "\n") != 2 {
		t.Fatalf("ожидались ровно 2 записи без встроенных переводов строк, got %q", got)
	}
	if strings.Contains(got, "\nWARN") || strings.Contains(got, "\r") {
		t.Fatalf("в лог просочилась подделанная строка: %q", got)
	}
	if !strings.Contains(got, "server=s1WARN forged ") || !strings.Contains(got, "err=boomWARN err") {
		t.Fatalf("враждебные значения не очищены: %q", got)
	}
}
