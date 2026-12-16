package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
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

// needPrlimit обеспечивает prlimit в PATH (на macOS его нет): bwrapArgv требует
// утилиту util-linux, а тесты проверяют сборку argv, не сам бинарь.
func needPrlimit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("prlimit"); err == nil {
		return
	}
	trueBin, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("prlimit и true отсутствуют: %v", err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "prlimit")
	if err := os.Symlink(trueBin, link); err != nil {
		t.Skipf("prlimit недоступен: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func truePath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("true не найден: %v", err)
	}
	return p
}
