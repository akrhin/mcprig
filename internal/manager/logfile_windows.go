//go:build windows

package manager

import (
	"os"

	"golang.org/x/sys/windows"

	"github.com/akrhin/mcprig/internal/platform"
)

// openLogFile открывает лог набора на запись с дописыванием в конец.
// FILE_SHARE_DELETE обязателен: иначе ротация (os.Rename открытого файла)
// падает на Windows с sharing violation.
func openLogFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		name,
		windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if _, err := windows.SetFilePointer(h, 0, nil, windows.FILE_END); err != nil {
		_ = windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	if err := platform.ProtectFile(path, 0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
