package manager

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Регрессия: живой чужой PID в manager.pid (в контейнере это PID 1/2)
// не должен блокировать старт — лок держится flock'ом, а не kill(pid, 0).
// Старт поверх stale-файла перезаписывает pid своим.
func TestLockDataDirStaleLivePID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.pid")
	if err := os.WriteFile(path, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := lockDataDir(dir)
	if err != nil {
		t.Fatalf("lockDataDir со stale-файлом живого PID: %v", err)
	}
	defer release()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(body)); got != strconv.Itoa(os.Getpid()) {
		t.Fatalf("manager.pid = %q, хотим %d: старт не перезаписал stale-pid", got, os.Getpid())
	}
}

func TestLockDataDirSecondLockRefused(t *testing.T) {
	dir := t.TempDir()
	release, err := lockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	release2, err := lockDataDir(dir)
	if err == nil {
		release2()
		t.Fatal("второй lockDataDir на тот же каталог не вернул ошибку")
	}
	want := "менеджер уже работает (pid " + strconv.Itoa(os.Getpid()) + ", "
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("ошибка = %q, хотим вхождение %q", err, want)
	}
}

func TestLockDataDirReleaseAllowsRelock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.pid")
	release, err := lockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	release()
	// release идемпотентен: sync.Once внутри, повторный вызов безопасен.
	release()
	// Файл не удаляем: unlink(P) при снятом flock на inode X даёт гонку —
	// следующий менеджер откроет новый inode и возьмёт второй лок.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("после release файл пропал: %v", err)
	}
	release, err = lockDataDir(dir)
	if err != nil {
		t.Fatalf("повторный lockDataDir после release: %v", err)
	}
	defer release()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(body)); got != strconv.Itoa(os.Getpid()) {
		t.Fatalf("manager.pid = %q, хотим %d", got, os.Getpid())
	}
}

// D1: pid — только диагностика. Штатная остановка (release в Manager.Close,
// который Run вызывает через defer) оставляет файл пустым, чтобы следующий
// старт не показывал мёртвый pid как актуальный. Файл не удаляем: лок держится
// flock'ом на inode, unlink сломал бы взаимное исключение (два менеджера на
// один каталог).
func TestLockDataDirReleaseTruncatesPID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.pid")
	release, err := lockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	release()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("после release файл пропал: %v", err)
	}
	if len(body) != 0 {
		t.Fatalf("после release manager.pid = %q, хотим пустой файл", body)
	}
}

// New берёт flock каталога до registry.Open: второй менеджер на том же
// каталоге отказан и не трогает registry.json первого, а Close освобождает лок.
func TestNewLocksDataDirBeforeRegistryOpen(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	opts := Options{DataDir: dir, Version: "test", CLIPath: "/bin/true", Auth: AuthOptions{Off: true}, Log: log}
	m1, err := New(opts)
	if err != nil {
		t.Fatalf("первый New: %v", err)
	}
	if err := m1.store.Save(); err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	path := filepath.Join(dir, "registry.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := New(opts)
	if err == nil {
		m2.Close()
		t.Fatal("второй New на тот же каталог не отказан")
	}
	if !strings.Contains(err.Error(), "менеджер уже работает") {
		t.Fatalf("ошибка второго New = %q", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("второй New изменил registry.json:\nбыло %s\nстало %s", before, after)
	}
	m1.Close()
	m3, err := New(opts)
	if err != nil {
		t.Fatalf("New после Close: %v", err)
	}
	m3.Close()
}
