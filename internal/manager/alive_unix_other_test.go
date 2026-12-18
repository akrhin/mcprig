//go:build unix && !linux

package manager

import (
	"os/exec"
	"strconv"
	"strings"
)

// alive на macOS/BSD: /proc нет, состояние процесса спрашиваем у ps.
func alive(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return processAlive(pid)
	}
	stat := strings.TrimSpace(string(out))
	return stat != "" && !strings.HasPrefix(stat, "Z")
}
