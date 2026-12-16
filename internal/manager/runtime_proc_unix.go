//go:build unix

package manager

import (
	"fmt"
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// stopTree — мягкая остановка дерева набора: SIGTERM всей группе процессов.
func stopTree(p *process) {
	_ = platform.KillGroup(p.pid, syscall.SIGTERM)
}

// killTree — принудительная остановка дерева набора: SIGKILL группе (через
// Job, если процесс в него включён).
func killTree(p *process) {
	if p.job != nil {
		_ = p.job.Terminate()
		return
	}
	_ = platform.KillGroup(p.pid, syscall.SIGKILL)
}

// killPid сигналит одному процессу и не трогает его группу.
func killPid(pid int, sig syscall.Signal) error {
	return platform.KillPID(pid, sig)
}

// reloadSignalUnsupported пуст на Unix: SIGHUP доставляется, перезагрузка
// применяется без перезапуска процесса набора.
func reloadSignalUnsupported() string { return "" }

func signalName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGILL:
		return "SIGILL"
	case syscall.SIGTRAP:
		return "SIGTRAP"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGBUS:
		return "SIGBUS"
	case syscall.SIGFPE:
		return "SIGFPE"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGUSR1:
		return "SIGUSR1"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	case syscall.SIGUSR2:
		return "SIGUSR2"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	case syscall.SIGALRM:
		return "SIGALRM"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGCHLD:
		return "SIGCHLD"
	case syscall.SIGCONT:
		return "SIGCONT"
	case syscall.SIGSTOP:
		return "SIGSTOP"
	case syscall.SIGTSTP:
		return "SIGTSTP"
	case syscall.SIGTTIN:
		return "SIGTTIN"
	case syscall.SIGTTOU:
		return "SIGTTOU"
	}
	return fmt.Sprintf("SIG%d", int(sig))
}
