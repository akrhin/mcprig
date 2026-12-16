//go:build unix

package platform

import "os"

// ProtectFile выставляет права файла (обычно 0600 для секретов).
func ProtectFile(path string, perm os.FileMode) error { return os.Chmod(path, perm) }

// ProtectDir выставляет права каталога (обычно 0700 для каталогов данных).
func ProtectDir(path string, perm os.FileMode) error { return os.Chmod(path, perm) }
