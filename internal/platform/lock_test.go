package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLockFileContentionAndUnlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("открыть %s: %v", path, err)
		}
		return f
	}
	first := open()
	defer func() { _ = first.Close() }()
	second := open()
	defer func() { _ = second.Close() }()

	if err := LockFile(first); err != nil {
		t.Fatalf("первый LockFile: %v", err)
	}
	if err := LockFile(second); !errors.Is(err, ErrLocked) {
		t.Fatalf("второй LockFile: err = %v, ждали ErrLocked", err)
	}
	if err := UnlockFile(first); err != nil {
		t.Fatalf("UnlockFile: %v", err)
	}
	if err := LockFile(second); err != nil {
		t.Fatalf("LockFile после unlock: %v", err)
	}
	if err := UnlockFile(second); err != nil {
		t.Fatalf("UnlockFile second: %v", err)
	}
}
