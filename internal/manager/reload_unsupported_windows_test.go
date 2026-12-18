//go:build windows

package manager

import (
	"strings"
	"testing"
)

// Windows-tagged: SIGHUP не доставляется, поэтому Reload обязан честно
// сообщать restart-needed вместо ложного «применено».
func TestReloadUnsupportedOnWindows(t *testing.T) {
	msg := reloadSignalUnsupported()
	if !strings.Contains(msg, "Windows") {
		t.Fatalf("reloadSignalUnsupported = %q, ждали упоминание Windows", msg)
	}
}
