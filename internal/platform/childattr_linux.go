//go:build linux

package platform

import "syscall"

// ChildAttr — атрибуты прямого ребёнка: своя группа процессов для kill(-pgid)
// и Pdeathsig SIGTERM как бэкстоп. Ядро шлёт Pdeathsig при смерти потока,
// сделавшего fork, а Go держит потоки живыми, поэтому в штатной работе сигнал
// не срабатывает (так уже работают manager и downstream).
func ChildAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
