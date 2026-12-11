//go:build linux

package manager

import "syscall"

// childSysProcAttr — атрибуты процесса набора: своя группа для kill(-pid) и
// SIGTERM от ядра, когда панель умирает, в том числе от SIGKILL. Pdeathsig
// приходит при завершении потока, сделавшего fork; runtime Go держит потоки
// живыми, поэтому в штатной работе сигнал не срабатывает.
func childSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
