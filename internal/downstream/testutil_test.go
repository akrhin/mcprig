package downstream

import (
	"runtime"
	"testing"
)

// requireUnix пропускает POSIX-тесты (sh/sleep/kill, сигналы) на Windows:
// там дерево процессов гасит Job Object, см. TestWindowsGroupConnJobKillsTree.
func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("нужен POSIX (sh/sleep/сигналы): на Windows дерево гасит Job Object")
	}
}

// requirePOSIX пропускает POSIX-проверку прав/режимов файлов на Windows:
// там их держит DACL, а Mode().Perm не отражает владельца.
func requirePOSIX(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: " + reason)
	}
}
