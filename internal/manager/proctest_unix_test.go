//go:build unix

package manager

import "github.com/akrhin/mcprig/internal/platform"

// processAlive проверяет существование процесса без сигналов-убийц:
// на Unix kill(pid, 0); на Windows у платформы свой файл.
func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	return platform.KillPID(pid, 0) == nil
}
