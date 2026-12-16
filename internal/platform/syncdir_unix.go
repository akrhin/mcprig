//go:build unix

package platform

import "os"

// SyncDir сбрасывает метаданные каталога на диск (fsync).
func SyncDir(dir *os.File) error { return dir.Sync() }
