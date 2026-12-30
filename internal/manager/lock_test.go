package manager

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/platform"
)

// lockedPID проверяет, что в manager.pid записан pid текущего процесса. На
// Windows LockFileEx держит обязательный лок на файл, и сторонний хэндл не
// может прочитать его до unlock, поэтому там проверяем размер: запись —
// ровно "<pid>\n", stale-хвост обрезан. На Unix читаем содержимое.
func lockedPID(t *testing.T, path string) {
	t.Helper()
	want := strconv.Itoa(os.Getpid())
	if runtime.GOOS == "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if size, wantSize := info.Size(), int64(len(want)+1); size != wantSize {
			t.Fatalf("размер manager.pid = %d, хотим %d (pid %s и перевод строки)", size, wantSize, want)
		}
		return
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(body)); got != want {
		t.Fatalf("manager.pid = %q, хотим %s", got, want)
	}
}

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
	lockedPID(t, path)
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
	path := filepath.Join(dir, "manager.pid")
	var want string
	if runtime.GOOS == "windows" {
		want = "менеджер уже работает (" + path + ")"
	} else {
		want = "менеджер уже работает (pid " + strconv.Itoa(os.Getpid()) + ", " + path + ")"
	}
	if err.Error() != want {
		t.Fatalf("ошибка = %q, хотим %q", err.Error(), want)
	}
}

// Второй держатель через platform.LockFile: на Unix pid из файла читается и
// попадает в сообщение, на Windows обязательный лок может не дать прочитать
// чужой pid — сообщение тогда без pid, но с путём (без «(pid ,»).
func TestLockDataDirSecondHolderPidBestEffort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.pid")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := platform.LockFile(f); err != nil {
		_ = f.Close()
		t.Fatalf("LockFile: %v", err)
	}
	t.Cleanup(func() {
		_ = platform.UnlockFile(f)
		_ = f.Close()
	})

	_, err = lockDataDir(dir)
	if err == nil {
		t.Fatal("второй lockDataDir при удерживаемом локе не отказан")
	}
	got := err.Error()
	if runtime.GOOS == "windows" {
		want := "менеджер уже работает (" + path + ")"
		if got != want {
			t.Fatalf("Windows: ошибка = %q, ждали %q", got, want)
		}
		return
	}
	want := "менеджер уже работает (pid " + strconv.Itoa(os.Getpid()) + ", " + path + ")"
	if got != want {
		t.Fatalf("Unix: ошибка = %q, ждали %q", got, want)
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
	lockedPID(t, path)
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
	if _, err := m1.store.AddServer(json.RawMessage(`{"name":"lint","command":["/bin/true"]}`)); err != nil {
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

// Ошибка New после захвата лока (битый PasswordHash) отпускает его: повторный
// New на тот же каталог успешен, а manager.pid остаётся на диске.
func TestNewReleasesLockOnAuthError(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	opts := Options{DataDir: dir, Version: "test", CLIPath: "/bin/true",
		Auth: AuthOptions{Off: true, PasswordHash: "not-a-scrypt-hash"}, Log: log}
	if m, err := New(opts); err == nil {
		m.Close()
		t.Fatal("New с битым PasswordHash прошёл")
	} else if !strings.Contains(err.Error(), "MCPRIG_PASSWORD_HASH") {
		t.Fatalf("ошибка New = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "manager.pid")); err != nil {
		t.Fatalf("manager.pid после ошибки New пропал: %v", err)
	}
	opts.Auth = AuthOptions{Off: true}
	m, err := New(opts)
	if err != nil {
		t.Fatalf("повторный New после ошибки авторизации: %v", err)
	}
	m.Close()
}

// Сбой registry.Open или NewSecrets после захвата лока тоже его отпускает:
// после снятия блокера-каталога повторный New успешен, manager.pid на месте.
func TestNewReleasesLockOnRegistryAndSecretsError(t *testing.T) {
	for _, block := range []string{"registry.json", "env.json"} {
		t.Run(block, func(t *testing.T) {
			dir := t.TempDir()
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			opts := Options{DataDir: dir, Version: "test", CLIPath: "/bin/true",
				Auth: AuthOptions{Off: true}, Log: log}
			blocker := filepath.Join(dir, block)
			if err := os.Mkdir(blocker, 0o700); err != nil {
				t.Fatalf("блокер %s: %v", block, err)
			}
			if m, err := New(opts); err == nil {
				m.Close()
				t.Fatalf("New при каталоге вместо %s прошёл", block)
			}
			if _, err := os.Stat(filepath.Join(dir, "manager.pid")); err != nil {
				t.Fatalf("manager.pid после ошибки New пропал: %v", err)
			}
			if err := os.Remove(blocker); err != nil {
				t.Fatalf("снять блокер %s: %v", block, err)
			}
			m, err := New(opts)
			if err != nil {
				t.Fatalf("повторный New после снятия блокера %s: %v", block, err)
			}
			m.Close()
		})
	}
}
