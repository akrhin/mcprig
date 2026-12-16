//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// LockFile берёт эксклюзивную неблокирующую блокировку flock. Занятый лок
// возвращает ErrLocked.
func LockFile(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return ErrLocked
	}
	if err != nil {
		return os.NewSyscallError("flock", err)
	}
	return nil
}

// UnlockFile снимает блокировку, взятую LockFile.
func UnlockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		return os.NewSyscallError("flock", err)
	}
	return nil
}
