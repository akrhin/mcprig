//go:build !linux

package manager

import "syscall"

// childSysProcAttr — только своя группа процессов: Pdeathsig есть лишь в Linux,
// вне его набор переживает панель.
func childSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
