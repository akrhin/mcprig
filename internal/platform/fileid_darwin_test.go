//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFileIdentityDarwin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatalf("запись файла: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat("f.txt")
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("Sys() = %T, ждали *syscall.Stat_t", info.Sys())
	}
	id, err := FileIdentity(root, "f.txt", info)
	if err != nil {
		t.Fatalf("FileIdentity: %v", err)
	}
	if id.CtimeNS != st.Ctimespec.Nano() || id.Inode != st.Ino || id.Volume != 0 {
		t.Fatalf("FileIdentity = %+v, Stat_t: ctimespec %d ino %d", id, st.Ctimespec.Nano(), st.Ino)
	}
	idNilRoot, err := FileIdentity(nil, path, info)
	if err != nil || idNilRoot != id {
		t.Fatalf("FileIdentity с nil root = %+v, %v; ждали %+v", idNilRoot, err, id)
	}

	time.Sleep(20 * time.Millisecond)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	info2, err := root.Lstat("f.txt")
	if err != nil {
		t.Fatalf("Lstat после chmod: %v", err)
	}
	id2, err := FileIdentity(root, "f.txt", info2)
	if err != nil {
		t.Fatalf("FileIdentity после chmod: %v", err)
	}
	if id2.Inode != id.Inode {
		t.Fatalf("inode сменился при chmod: %d -> %d", id.Inode, id2.Inode)
	}
	if id2.CtimeNS == id.CtimeNS {
		t.Fatalf("ctime не изменился после chmod: %d", id.CtimeNS)
	}
	if _, err := FileIdentity(root, "f.txt", nil); err == nil {
		t.Fatal("FileIdentity без FileInfo не вернул ошибку")
	}
}
