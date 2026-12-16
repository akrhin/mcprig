//go:build windows

package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/akrhin/mcprig/internal/platform"
)

// Windows-tagged: LockFileEx обязательный, чтение pid из заблокированного
// файла может отказать — сообщение обязано остаться без пустого pid.
func TestLockDataDirWindowsSecondHolderMessage(t *testing.T) {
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
	defer func() {
		_ = platform.UnlockFile(f)
		_ = f.Close()
	}()
	if _, err := lockDataDir(dir); err == nil {
		t.Fatal("второй lockDataDir не отказан")
	} else if want := "менеджер уже работает (" + path + ")"; err.Error() != want {
		t.Fatalf("ошибка = %q, ждали %q", err.Error(), want)
	}
}
