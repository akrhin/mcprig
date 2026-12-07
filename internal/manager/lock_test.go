package manager

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Регрессия: живой чужой PID в manager.pid (в контейнере это PID 1/2)
// не должен блокировать старт — лок держится flock'ом, а не kill(pid, 0).
func TestLockDataDirStaleLivePID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.pid")
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := lockDataDir(dir)
	if err != nil {
		t.Fatalf("lockDataDir со stale-файлом живого PID: %v", err)
	}
	release()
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
