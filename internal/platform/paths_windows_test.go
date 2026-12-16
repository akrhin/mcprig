//go:build windows

package platform

import (
	"path/filepath"
	"testing"
)

func TestDefaultDirsWindows(t *testing.T) {
	base := t.TempDir()
	appData := filepath.Join(base, "Roaming")
	local := filepath.Join(base, "Local")
	t.Setenv("AppData", appData)
	t.Setenv("LocalAppData", local)

	if got, want := DefaultConfigDir(), filepath.Join(appData, "mcprig"); got != want {
		t.Fatalf("DefaultConfigDir = %q, ждали %q", got, want)
	}
	if got, want := DefaultStateDir(), filepath.Join(local, "mcprig"); got != want {
		t.Fatalf("DefaultStateDir = %q, ждали %q", got, want)
	}
	if got, want := DefaultDataDir(), filepath.Join(local, "mcprig"); got != want {
		t.Fatalf("DefaultDataDir = %q, ждали %q", got, want)
	}
}
