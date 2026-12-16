package toolout

import (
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
