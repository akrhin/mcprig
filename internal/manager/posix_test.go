package manager

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// requirePOSIX пропускает тесты, которые принципиально POSIX (shell, SIGHUP,
// /proc, chmod), на Windows с явной причиной.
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

// logHasPath находит путь в текстовом журнале slog: Windows-слэши там
// экранированы удвоением.
func logHasPath(logged, path string) bool {
	return strings.Contains(logged, path) ||
		strings.Contains(logged, strings.ReplaceAll(path, `\`, `\\`))
}
