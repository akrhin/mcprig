//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProtectFileUnix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("запись файла: %v", err)
	}
	if err := ProtectFile(path, 0o600); err != nil {
		t.Fatalf("ProtectFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("права %o, ждали 0600", got)
	}
}

func TestProtectDirUnix(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := ProtectDir(dir, 0o700); err != nil {
		t.Fatalf("ProtectDir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("права %o, ждали 0700", got)
	}
}
