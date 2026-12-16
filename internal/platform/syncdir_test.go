package platform

import (
	"os"
	"testing"
)

func TestSyncDir(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatalf("открыть каталог %s: %v", dir, err)
	}
	defer func() { _ = f.Close() }()
	if err := SyncDir(f); err != nil {
		t.Fatalf("SyncDir: %v", err)
	}
}
