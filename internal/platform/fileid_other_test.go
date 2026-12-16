//go:build !linux && !darwin && !windows

package platform

import (
	"os"
	"testing"
)

func TestFileIdentityOther(t *testing.T) {
	dir := t.TempDir()
	path := dir + string(os.PathSeparator) + "f.txt"
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatalf("запись файла: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	id, err := FileIdentity(nil, path, info)
	if err != nil || id != (FileID{}) {
		t.Fatalf("FileIdentity = %+v, %v; ждали нули без ошибки", id, err)
	}
}
