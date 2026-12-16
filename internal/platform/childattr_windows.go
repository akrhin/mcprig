//go:build windows

package platform

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// ChildAttr — новая группа процессов Windows (CREATE_NEW_PROCESS_GROUP);
// дерево процессов гасит Job Object, а не группа.
func ChildAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}
