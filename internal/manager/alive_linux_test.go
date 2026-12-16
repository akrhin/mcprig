//go:build linux

package manager

import (
	"os"
	"strconv"
	"strings"
)

// alive — процесс жив и не зомби: родитель-фейк его не подбирает, и kill(pid,0)
// на зомби отвечает успехом. Linux читает состояние из /proc.
func alive(pid int) bool {
	body, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// Формат: pid (comm) state …; comm в скобках может содержать пробелы.
	i := strings.LastIndexByte(string(body), ')')
	return i >= 0 && i+2 < len(body) && body[i+2] != 'Z'
}
