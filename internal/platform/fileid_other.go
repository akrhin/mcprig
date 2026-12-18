//go:build !linux && !darwin && !windows

package platform

import "os"

// FileIdentity вне Linux/macOS/Windows возвращает нули без ошибки: ctime и
// inode там недоступны, отпечаток опирается на size, mtime и mode.
func FileIdentity(root *os.Root, name string, info os.FileInfo) (FileID, error) {
	return FileID{}, nil
}
