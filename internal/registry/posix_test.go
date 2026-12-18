package registry

import (
	"os"
	"runtime"
	"testing"
)

// requirePOSIX пропускает принципиально POSIX-тесты на Windows с причиной.
func requirePOSIX(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: " + reason)
	}
}

// symlinkOrSkip создаёт симлинк; на Windows без привилегии создания ссылок
// тест пропускается с причиной, а не падает.
func symlinkOrSkip(t *testing.T, oldname, newname string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: симлинки и os.Root на Windows не следуют POSIX-семантике")
	}
	if err := os.Symlink(oldname, newname); err != nil {
		t.Fatal(err)
	}
}
