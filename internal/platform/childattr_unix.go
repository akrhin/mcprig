//go:build unix && !linux

package platform

import "syscall"

// ChildAttr — своя группа процессов: Pdeathsig есть только в Linux.
func ChildAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
