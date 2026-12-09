package downstream

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
)

// Вывод процесса сервера обязан дожить до панели: раньше stderr ребёнка жил
// только в хвосте ошибки подключения, и у успешно поднятого сервера лога не
// было вовсе.
func TestConnectWritesChildStderrToServerLogs(t *testing.T) {
	dir := t.TempDir()
	srv := &config.Server{
		Name:      "noisy",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "echo 'лог процесса: строка' >&2; exit 1"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := (&Connector{Version: "test", ServerLogs: NewServerLogs(dir, nil)}).Connect(ctx, srv); err == nil {
		t.Fatal("want a connect error from a dead server")
	}

	// Копирование stderr идёт отдельной горутиной exec — ждём, а не читаем сразу.
	path := ServerLogPath(dir, "noisy")
	deadline := time.Now().Add(3 * time.Second)
	for {
		body, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(body), "лог процесса: строка") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("в %s нет вывода процесса: %q, %v", path, body, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Writer один на сервер: переподключение дописывает тот же файл, а не начинает
// его заново, и хвост не растёт выше предела.
func TestServerLogsWriterIsSharedAndBounded(t *testing.T) {
	logs := NewServerLogs(t.TempDir(), nil)
	srv := &config.Server{Name: "s1"}
	w := logs.Writer(srv)
	if w == nil {
		t.Fatal("Writer вернул nil для годного имени")
	}
	if again := logs.Writer(srv); again != w {
		t.Fatal("Writer открывает новый файл на каждое подключение")
	}
	// Один Write больше потолка: голова теряется, и контракт io.Writer требует
	// сказать об этом ошибкой, а не оставить io.Copy гадать по короткой записи.
	if n, err := w.Write([]byte(strings.Repeat("a", serverLogLimit) + "\n")); n != serverLogLimit || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("переполненная запись: n=%d err=%v, want io.ErrShortWrite", n, err)
	}
	if _, err := w.Write([]byte("конец\n")); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(ServerLogPath(logs.setDir, "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > serverLogLimit || !strings.HasSuffix(string(body), "конец\n") {
		t.Fatalf("хвост %d байт, конец %q", len(body), string(body[max(0, len(body)-8):]))
	}
	if nw := logs.Writer(&config.Server{Name: "../escape"}); nw != nil {
		t.Fatal("имя вне сегмента пути принято")
	}
}

// brokenLogFile отказывает и в обрезке, и в записи: так сервер без root
// попадает в ветку broken, не полагаясь на права файловой системы.
type brokenLogFile struct{}

func (*brokenLogFile) Write([]byte) (int, error) { return 0, errors.New("диск отказал") }
func (*brokenLogFile) WriteString(string) (int, error) {
	return 0, errors.New("диск отказал")
}
func (*brokenLogFile) Truncate(int64) error { return errors.New("не обрезать") }

// TestServerLogsBrokenWriterReportsError: неудавшаяся обрезка помечает хвост
// сломанным, и Write обязан вернуть ошибку, а не притвориться, что байты
// приняты: nil здесь останавливает копирование stderr молча.
func TestServerLogsBrokenWriterReportsError(t *testing.T) {
	w := &serverLog{file: &brokenLogFile{}, size: serverLogLimit}
	if n, err := w.Write([]byte("x")); n != 0 || err == nil {
		t.Fatalf("сломанный хвост: n=%d err=%v, want 0 и ошибку", n, err)
	}
	if !w.broken {
		t.Fatal("писатель не помечен сломанным")
	}
	if n, err := w.Write([]byte("y")); n != 0 || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("повторная запись: n=%d err=%v", n, err)
	}
}

// writeFailFile обрезается, но запись отказывает: ошибка file.Write обязана
// выйти из serverLog.Write, а не притвориться принятыми байтами.
type writeFailFile struct{}

func (*writeFailFile) Write([]byte) (int, error) { return 0, errors.New("диск отказал") }
func (*writeFailFile) WriteString(string) (int, error) {
	return 0, errors.New("диск отказал")
}
func (*writeFailFile) Truncate(int64) error { return nil }

func TestServerLogsWriteFailureSurfacesError(t *testing.T) {
	w := &serverLog{file: &writeFailFile{}}
	if n, err := w.Write([]byte("x")); n != 0 || err == nil {
		t.Fatalf("сбой записи: n=%d err=%v, want 0 и ошибку", n, err)
	}
}

// Граница exec: сбой писателя лога не валит drain stderr и Wait ребёнка.
func TestStderrSinkSwallowsWriterErrors(t *testing.T) {
	s := stderrSink{&brokenLogFile{}}
	if n, err := s.Write([]byte("x")); n != 1 || err != nil {
		t.Fatalf("граница: n=%d err=%v, want len(p), nil", n, err)
	}
}

// Права хвоста: вывод сервера может нести значения из env, поэтому файл
// читает только владелец, и каталог тоже.
func TestServerLogsFileIsPrivate(t *testing.T) {
	logs := NewServerLogs(t.TempDir(), nil)
	if w := logs.Writer(&config.Server{Name: "s1"}); w == nil {
		t.Fatal("Writer вернул nil")
	}
	path := ServerLogPath(logs.setDir, "s1")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("файл хвоста %o, ожидался 600", perm)
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dir.Mode().Perm(); perm != 0o700 {
		t.Fatalf("каталог хвоста %o, ожидался 700", perm)
	}
}

// TestServerLogsMarkStart: свежий файл получает метку запуска — без неё
// перезапуск после падения не отличить от первого старта.
func TestServerLogsMarkStart(t *testing.T) {
	dir := t.TempDir()
	logs := NewServerLogs(dir, nil)
	srv := &config.Server{Name: "dap"}
	w := logs.Writer(srv)
	if w == nil {
		t.Fatal("писатель не создан")
	}
	if _, err := w.Write([]byte("вывод сервера\n")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(ServerLogPath(dir, "dap"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasPrefix(text, "— запуск ") {
		t.Fatalf("нет метки запуска: %q", text)
	}
	if !strings.Contains(text, "вывод сервера") {
		t.Fatalf("вывод сервера потерян: %q", text)
	}
}
