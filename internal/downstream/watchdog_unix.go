//go:build unix

package downstream

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// newWatchdogPipe создаёт пайп жизни родителя: write-end остаётся у mcprig,
// read-end уходит сторожу как fd 3 (первый ExtraFiles). Смерть родителя, в том
// числе SIGKILL, закрывает write-end ядром, и сторож читает EOF.
func newWatchdogPipe() (r, w *os.File, err error) {
	r, w, err = os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("watchdog: pipe: %w", err)
	}
	return r, w, nil
}

// openWatchdog открывает read-end, переданный родителем как fd 3.
func openWatchdog() *os.File {
	n, err := strconv.Atoi(os.Getenv(watchdogEnv))
	if err != nil || n <= 2 {
		return nil
	}
	f := os.NewFile(uintptr(n), "mcprig-watchdog")
	if f == nil {
		return nil
	}
	// Сервер-ребёнок не должен наследовать дескриптор сторожа.
	syscall.CloseOnExec(n)
	return f
}
