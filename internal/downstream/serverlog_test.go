package downstream

import (
	"bytes"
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
	requireUnix(t)
	dir := t.TempDir()
	srv := &config.Server{
		Name:      "noisy",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "echo 'лог процесса: строка' >&2; exit 1"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	logs := NewServerLogs(dir, nil)
	defer logs.Close()
	if _, err := (&Connector{Version: "test", ServerLogs: logs}).Connect(ctx, srv); err == nil {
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
	defer logs.Close()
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
	// Место под метку старта отнимается у хвоста, поэтому n меньше потолка.
	if n, err := w.Write([]byte(strings.Repeat("a", serverLogLimit) + "\n")); n <= 0 || n >= serverLogLimit || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("переполненная запись: n=%d err=%v, want короткую запись", n, err)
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

// TestServerLogsTruncateHonorsLimit: после обрезки метка старта сама занимает
// место в файле, и хвост обязан ужаться до остатка — иначе файл выходит за
// потолок ровно на длину метки.
func TestServerLogsTruncateHonorsLimit(t *testing.T) {
	dir := t.TempDir()
	logs := NewServerLogs(dir, nil)
	defer logs.Close()
	w := logs.Writer(&config.Server{Name: "overflow"})
	if w == nil {
		t.Fatal("писатель не создан")
	}
	// Серия записей подводит файл к пределу без обрезки.
	for i := 0; i < 3; i++ {
		if _, err := w.Write(bytes.Repeat([]byte("a"), 64<<10)); err != nil {
			t.Fatal(err)
		}
	}
	// Запись ровно в потолок переполняет файл: старый хвост обрезается, и
	// вместе с меткой старта новая страница обязана влезть в serverLogLimit.
	n, writeErr := w.Write(bytes.Repeat([]byte("b"), serverLogLimit))

	path := ServerLogPath(dir, "overflow")
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if info.Size() > serverLogLimit {
		t.Fatalf("файл хвоста %d байт, потолок %d", info.Size(), serverLogLimit)
	}
	t.Logf("файл хвоста %d байт при потолке %d", info.Size(), serverLogLimit)
	if n <= 0 || !errors.Is(writeErr, io.ErrShortWrite) {
		t.Fatalf("переполняющая запись: n=%d err=%v, want короткую запись", n, writeErr)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.HasPrefix(raw, []byte("— запуск ")) {
		t.Fatalf("после обрезки нет метки старта: %q", raw[:min(len(raw), 40)])
	}
	if sl := w.(*serverLog); sl.size != info.Size() {
		t.Fatalf("w.size=%d, файл %d байт", sl.size, info.Size())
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
	defer logs.Close()
	if w := logs.Writer(&config.Server{Name: "s1"}); w == nil {
		t.Fatal("Writer вернул nil")
	}
	requirePOSIX(t, "Mode().Perm не отражает DACL Windows")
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

// Существующие каталог и файл хвоста с широкими правами чинятся при открытии
// (старая версия или ручная правка): ProtectDir/ProtectFile сужают до 0700/0600.
func TestServerLogsRepairsExistingPermissions(t *testing.T) {
	requirePOSIX(t, "Mode().Perm не отражает DACL Windows")
	base := t.TempDir()
	dir := filepath.Join(base, "serverlogs")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s1.log")
	if err := os.WriteFile(path, []byte("старый вывод\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	logs := NewServerLogs(base, nil)
	defer logs.Close()
	if w := logs.Writer(&config.Server{Name: "s1"}); w == nil {
		t.Fatal("Writer вернул nil")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat файла хвоста: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("файл хвоста %o, ждали 0600", perm)
	}
	info, err = os.Stat(dir)
	if err != nil {
		t.Fatalf("stat каталога хвоста: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("каталог хвоста %o, ждали 0700", perm)
	}
}

// TestServerLogsMarkStart: свежий файл получает метку запуска — без неё
// перезапуск после падения не отличить от первого старта.
func TestServerLogsMarkStart(t *testing.T) {
	dir := t.TempDir()
	logs := NewServerLogs(dir, nil)
	defer logs.Close()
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

// TestServerLogsWriterAppendsToExistingFile: переподключение сервера дописывает
// старый хвост, а не перезаписывает его с нуля. Файл открыт без O_APPEND, поэтому
// позиция в конец ставится явным Seek — регрессия обязана ловиться здесь.
func TestServerLogsWriterAppendsToExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := ServerLogPath(dir, "s1")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const old = "old\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := NewServerLogs(dir, nil)
	defer logs.Close()
	w := logs.Writer(&config.Server{Name: "s1"})
	if w == nil {
		t.Fatal("Writer вернул nil")
	}
	if _, err := w.Write([]byte("new\n")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasPrefix(text, old) {
		t.Fatalf("старый хвост перезаписан: %q", text)
	}
	if rest := text[len(old):]; !strings.HasPrefix(rest, "— запуск ") || !strings.HasSuffix(text, "new\n") {
		t.Fatalf("новая метка запуска/вывод не дописаны в конец: %q", text)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if sl := w.(*serverLog); sl.size != info.Size() {
		t.Fatalf("w.size=%d, файл %d байт", sl.size, info.Size())
	}
}

// Close закрывает файлы хвостов идемпотентно; писатели, полученные до
// закрытия, после него возвращают ошибку записи, а не пишут в закрытый файл.
func TestServerLogsCloseStopsWriters(t *testing.T) {
	logs := NewServerLogs(t.TempDir(), nil)
	w := logs.Writer(&config.Server{Name: "s1"})
	if w == nil {
		t.Fatal("Writer вернул nil")
	}
	if _, err := w.Write([]byte("до закрытия\n")); err != nil {
		t.Fatalf("запись до Close: %v", err)
	}
	if err := logs.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := logs.Close(); err != nil {
		t.Fatalf("повторный Close: %v", err)
	}
	if _, err := w.Write([]byte("после закрытия\n")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("запись после Close: err = %v, ждали io.ErrClosedPipe", err)
	}
}
