package downstream

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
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
