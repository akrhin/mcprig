//go:build windows

package platform

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

const (
	lockWholeLow  = 0xffffffff
	lockWholeHigh = 0xffffffff
)

// LockFile берёт эксклюзивную неблокирующую блокировку LockFileEx на весь
// файл (смещение 0, длина 2^64-1). Конфликт — ErrLocked.
func LockFile(f *os.File) error {
	var ov windows.Overlapped
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, lockWholeLow, lockWholeHigh, &ov)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	if err != nil {
		return os.NewSyscallError("LockFileEx", err)
	}
	return nil
}

// UnlockFile снимает блокировку LockFileEx тем же диапазоном.
func UnlockFile(f *os.File) error {
	var ov windows.Overlapped
	if err := windows.UnlockFileEx(windows.Handle(f.Fd()), 0, lockWholeLow, lockWholeHigh, &ov); err != nil {
		return os.NewSyscallError("UnlockFileEx", err)
	}
	return nil
}
