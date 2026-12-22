//go:build unix

package toolout

import (
	"io/fs"
	"os"
	"syscall"
)

// ownedBySelf проверяет владельца по uid: каталог/файл чужого пользователя
// чистка не трогает.
func ownedBySelf(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
