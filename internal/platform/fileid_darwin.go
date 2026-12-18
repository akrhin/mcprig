//go:build darwin

package platform

import (
	"errors"
	"os"
	"syscall"
)

// FileIdentity возвращает ctime и inode из syscall.Stat_t; root и name не
// нужны — macOS отдаёт их в FileInfo от Lstat.
func FileIdentity(root *os.Root, name string, info os.FileInfo) (FileID, error) {
	if info == nil {
		return FileID{}, errors.New("platform: FileIdentity без FileInfo")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return FileID{}, errors.New("platform: FileInfo без syscall.Stat_t")
	}
	return FileID{CtimeNS: st.Ctimespec.Nano(), Inode: st.Ino}, nil
}
