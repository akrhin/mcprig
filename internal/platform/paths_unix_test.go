//go:build unix

package platform

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultStateDirXDG(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", tmp)
	if got, want := DefaultStateDir(), filepath.Join(tmp, "mcprig"); got != want {
		t.Fatalf("DefaultStateDir = %q, ждали %q", got, want)
	}
}

func TestDefaultStateDirHome(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", tmp)
	if got, want := DefaultStateDir(), filepath.Join(tmp, ".local", "state", "mcprig"); got != want {
		t.Fatalf("DefaultStateDir = %q, ждали %q", got, want)
	}
}

func TestDefaultConfigDir(t *testing.T) {
	tmp := t.TempDir()
	var want string
	if runtime.GOOS == "darwin" {
		t.Setenv("HOME", tmp)
		want = filepath.Join(tmp, "Library", "Application Support", "mcprig")
	} else {
		t.Setenv("XDG_CONFIG_HOME", tmp)
		want = filepath.Join(tmp, "mcprig")
	}
	if got := DefaultConfigDir(); got != want {
		t.Fatalf("DefaultConfigDir = %q, ждали %q", got, want)
	}
}

func TestDefaultDataDirMatchesState(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", tmp)
	if got, want := DefaultDataDir(), DefaultStateDir(); got != want {
		t.Fatalf("DefaultDataDir = %q, ждали StateDir %q", got, want)
	}
}
