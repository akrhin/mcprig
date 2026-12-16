//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestFileIdentityWindows(t *testing.T) {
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
	id, err := FileIdentity(root, "f.txt", info)
	if err != nil {
		t.Fatalf("FileIdentity: %v", err)
	}
	if id.Inode == 0 || id.Volume == 0 || id.CtimeNS == 0 {
		t.Fatalf("нулевая идентичность: %+v", id)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("открыть файл: %v", err)
	}
	var bh windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &bh); err != nil {
		_ = f.Close()
		t.Fatalf("GetFileInformationByHandle: %v", err)
	}
	_ = f.Close()
	wantInode := uint64(bh.FileIndexHigh)<<32 | uint64(bh.FileIndexLow)
	if id.Inode != wantInode || id.Volume != uint64(bh.VolumeSerialNumber) {
		t.Fatalf("FileIdentity = %+v, WinAPI: inode %d volume %d", id, wantInode, bh.VolumeSerialNumber)
	}

	idNilRoot, err := FileIdentity(nil, path, info)
	if err != nil || idNilRoot != id {
		t.Fatalf("FileIdentity с nil root = %+v, %v; ждали %+v", idNilRoot, err, id)
	}

	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatalf("перезапись файла: %v", err)
	}
	info2, err := root.Lstat("f.txt")
	if err != nil {
		t.Fatalf("Lstat после записи: %v", err)
	}
	id2, err := FileIdentity(root, "f.txt", info2)
	if err != nil {
		t.Fatalf("FileIdentity после записи: %v", err)
	}
	if id2.Inode != id.Inode {
		t.Fatalf("индекс файла сменился при перезаписи: %d -> %d", id.Inode, id2.Inode)
	}
	if id2.CtimeNS == id.CtimeNS {
		t.Fatalf("ChangeTime не изменился после записи: %d", id.CtimeNS)
	}
}

// Вложенный каталог и симлинк не должны ломать отпечаток: каталог открывается
// с FILE_FLAG_BACKUP_SEMANTICS, reparse-точка — с FILE_FLAG_OPEN_REPARSE_POINT.
func TestFileIdentityWindowsDirAndSymlink(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "inner.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("запись внутри каталога: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat("sub")
	if err != nil {
		t.Fatalf("Lstat sub: %v", err)
	}
	if _, err := FileIdentity(root, "../escape", info); err == nil {
		t.Fatal("FileIdentity с root вышел за пределы root")
	}
	id, err := FileIdentity(root, "sub", info)
	if err != nil {
		t.Fatalf("FileIdentity каталога: %v", err)
	}
	if id.Inode == 0 || id.Volume == 0 || id.CtimeNS == 0 {
		t.Fatalf("нулевая идентичность каталога: %+v", id)
	}

	target := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(target, []byte("data"), 0o600); err != nil {
		t.Fatalf("запись target: %v", err)
	}
	if err := os.Symlink("f.txt", filepath.Join(dir, "link")); err != nil {
		t.Logf("симлинки недоступны (нужны права): %v", err)
		return
	}
	linfo, err := root.Lstat("link")
	if err != nil {
		t.Fatalf("Lstat link: %v", err)
	}
	if linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("Lstat link mode = %v, ждали симлинк", linfo.Mode())
	}
	lid, err := FileIdentity(root, "link", linfo)
	if err != nil {
		t.Fatalf("FileIdentity симлинка: %v", err)
	}
	if lid.Inode == 0 || lid.Volume == 0 || lid.CtimeNS == 0 {
		t.Fatalf("нулевая идентичность симлинка: %+v", lid)
	}
}
