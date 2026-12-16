//go:build windows

package manager

import (
	"fmt"
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// stopTree на Windows гасит дерево набора через Job Object: сигналов нет,
// TerminateJobObject завершает все процессы дерева.
func stopTree(p *process) {
	if p.job != nil {
		_ = p.job.Terminate()
		return
	}
	_ = platform.TerminateProcess(p.pid)
}

// killTree — принудительное завершение дерева; на Windows то же, что stopTree.
func killTree(p *process) { stopTree(p) }

// killPid на Windows сигналов не доставляет: SIGHUP перезагрузки вернёт
// ошибку, а не завершит набор.
func killPid(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return platform.ErrInvalidPID
	}
	return fmt.Errorf("сигнал %s не поддерживается на Windows", sig)
}

func signalName(sig syscall.Signal) string { return sig.String() }

// reloadSignalUnsupported — на Windows SIGHUP не доставляется: честный ответ
// reload — «нужен перезапуск», а не ложное «применено».
func reloadSignalUnsupported() string {
	return "перезагрузка без перезапуска не поддерживается на Windows — перезапустите набор"
}
