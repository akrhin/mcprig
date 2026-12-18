package e2e

import (
	"runtime"
	"testing"
)

// requirePOSIX пропускает e2e-сценарии на Windows: они строят и запускают
// процессы, шлют POSIX-сигналы и используют /bin/sh.
func requirePOSIX(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: " + reason)
	}
}
