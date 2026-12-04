package manager

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// failingWrite — подмена записи лога: диск «переполнен», файл не принимает
// ни байта.
func failingWrite(t *testing.T) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	orig := logWrite
	logWrite = func(*os.File, []byte) (int, error) {
		calls.Add(1)
		return 0, syscall.ENOSPC
	}
	t.Cleanup(func() { logWrite = orig })
	return &calls
}

// Сбой записи лога не возвращается в io.Copy: Write обязан сообщить об успехе,
// иначе труба закрывается и ребёнок получает EPIPE/SIGPIPE. Ошибка при этом
// видна в статусе и журнале — один раз, а не на каждой строке.
func TestLogWriterSwallowsWriteFailure(t *testing.T) {
	failingWrite(t)

	path := filepath.Join(t.TempDir(), "mcprig.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := &captureHandler{}
	r := &ring{}
	w := &logWriter{file: f, path: path, ring: r, log: slog.New(h)}

	for _, line := range []string{"первая\n", "вторая\n", "третья\n"} {
		n, err := w.Write([]byte(line))
		if err != nil || n != len(line) {
			t.Fatalf("Write(%q) = %d, %v: ошибка записи не должна доходить до io.Copy", line, n, err)
		}
	}
	if r.lastError() == "" {
		t.Fatal("сбой записи не попал в статус набора")
	}
	if got := strings.Join(r.lines, "\n"); !strings.Contains(got, "первая") || !strings.Contains(got, "третья") {
		t.Fatalf("строки потеряны: %q", got)
	}
	if _, n := h.find("лог набора не пишется"); n != 1 {
		t.Fatalf("строк журнала о сбое = %d, ждали 1", n)
	}
}

// Сбой записи лога не убивает процесс набора: он поднимается, работает и не
// тратит бюджет перезапусков. Обёртка пишет две строки с паузой: вторая при
// закрытой трубе добила бы её SIGPIPE до exec фейкового набора.
func TestLogWriteFailureKeepsSetAlive(t *testing.T) {
	calls := failingWrite(t)
	h := &captureHandler{}
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(h))
	e.addServer(t, "fake")
	id := e.addSet(t, "logerr", "fake")
	set := e.m.store.Set(id)

	wrapper := filepath.Join(t.TempDir(), "slowset")
	script := "#!/bin/sh\necho подготовка >&2\nsleep 0.3\necho запуск >&2\nexec " + fakeBin + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.m.rt.cliPath = wrapper

	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт упал: сбой записи лога убил набор: %v", err)
	}
	defer e.m.rt.Stop(set)

	// Дольше первого backoff рестарта: цикл «упал — перезапуск» успел бы начаться.
	time.Sleep(1200 * time.Millisecond)
	st := e.m.rt.status(set)
	if !st.Running || st.Restarts != 0 {
		t.Fatalf("набор не жив: running=%v restarts=%d error=%q", st.Running, st.Restarts, st.Error)
	}
	if calls.Load() < 2 {
		t.Fatalf("сбоев записи = %d: обёртка не дошла до второй строки", calls.Load())
	}
	if _, n := h.find("лог набора не пишется"); n != 1 {
		t.Fatalf("строк журнала о сбое = %d, ждали 1", n)
	}
}
