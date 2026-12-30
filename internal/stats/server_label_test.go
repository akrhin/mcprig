package stats

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hugeServer — метка сервера в 2 МиБ с управляющими символами и внутри первых
// 64 байт, и далеко за ними: без CleanLabel она раздувает tail, ключи счётчиков
// и строку raw-журнала сверх буфера scanRaw (1 МиБ).
func hugeServer() string {
	return "srv\r\n\x00" + strings.Repeat("a", 100000) + "\r\n\x00" + strings.Repeat("b", 2<<20)
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func TestRecordCleansServerLabel(t *testing.T) {
	server := hugeServer()
	want := CleanLabel(server)
	if len(want) > MaxLabelBytes {
		t.Fatalf("CleanLabel(server) = %d байт, потолок %d", len(want), MaxLabelBytes)
	}

	r := NewRecorder("demo", 4)
	r.Record("opencode", server, "echo", 12*time.Millisecond, nil)

	snap := r.Snapshot()
	if len(snap.Tail) != 1 {
		t.Fatalf("tail len = %d, want 1", len(snap.Tail))
	}
	call := snap.Tail[0]
	if len(call.Server) > MaxLabelBytes || hasControl(call.Server) {
		t.Fatalf("Tail[0].Server не очищен: len=%d control=%v", len(call.Server), hasControl(call.Server))
	}
	if call.Server != want {
		t.Fatalf("Tail[0].Server = %q, want %q", call.Server, want)
	}

	if len(snap.Counters) != 1 {
		t.Fatalf("counters = %d, want 1", len(snap.Counters))
	}
	c := snap.Counters[0]
	if len(c.Server) > MaxLabelBytes || hasControl(c.Server) || c.Server != want {
		t.Fatalf("Counter.Server не очищен: len=%d control=%v value=%q want=%q",
			len(c.Server), hasControl(c.Server), c.Server, want)
	}

	// Ключ карты счётчиков строится по тому же очищенному server.
	if len(r.counters) != 1 {
		t.Fatalf("len(r.counters) = %d, want 1", len(r.counters))
	}
	for k := range r.counters {
		if k.server != want || k.client != "opencode" || k.tool != "echo" {
			t.Fatalf("counterKey = {server:%d байт, client:%q, tool:%q}, want server len=%d", len(k.server), k.client, k.tool, len(want))
		}
		if len(k.server) > MaxLabelBytes || hasControl(k.server) {
			t.Fatalf("counterKey.server не очищен: len=%d control=%v", len(k.server), hasControl(k.server))
		}
	}
}

func TestHistoryRecordCleansServerLabel(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	r := NewRecorder("demo", 4)
	r.SetHistory(h)

	server := hugeServer()
	want := CleanLabel(server)
	r.Record("opencode", server, "echo", 12*time.Millisecond, errors.New("boom"))
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	path := filepath.Join(dir, "raw-"+timeNow().Format(dayLayout)+".jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read raw: %v", err)
	}
	for i, line := range bytes.Split(bytes.TrimRight(b, "\n"), []byte("\n")) {
		if len(line) > 64<<10 {
			t.Fatalf("строка %d raw = %d байт, потолок 64 КиБ", i, len(line))
		}
	}

	// Штатное чтение scanRaw (буфер 1 МиБ) не должно падать ErrTooLong.
	var lines []rawLine
	if err := scanRaw(path, func(l rawLine) { lines = append(lines, l) }); err != nil {
		t.Fatalf("scanRaw: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("raw lines = %d, want 1", len(lines))
	}
	if len(lines[0].Server) > MaxLabelBytes || hasControl(lines[0].Server) || lines[0].Server != want {
		t.Fatalf("raw server не очищен: len=%d control=%v value=%q want=%q",
			len(lines[0].Server), hasControl(lines[0].Server), lines[0].Server, want)
	}

	tail, counters, err := TailFromDir(dir, 10)
	if err != nil {
		t.Fatalf("TailFromDir: %v", err)
	}
	if len(tail) != 1 || len(counters) != 1 {
		t.Fatalf("TailFromDir = %d tail / %d counters, want 1/1", len(tail), len(counters))
	}
	if tail[0].Server != want || counters[0].Server != want {
		t.Fatalf("TailFromDir server = %q / %q, want %q", tail[0].Server, counters[0].Server, want)
	}

	// Ретенция сворачивает день через readRawDayTriples → scanRaw без ошибки.
	next := timeNow().AddDate(0, 0, 1)
	if err := Rotate(dir, next, nil); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	df, err := readDayFile(filepath.Join(dir, "day-"+timeNow().Format(dayLayout)+".json"))
	if err != nil {
		t.Fatalf("readDayFile: %v", err)
	}
	if len(df.Triples) != 1 || df.Triples[0].Server != want {
		t.Fatalf("day-файл: %+v, want server=%q", df.Triples, want)
	}
}
