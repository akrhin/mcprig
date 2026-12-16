//go:build linux

package downstream

import (
	"os"
	"strconv"
)

// descendants обходит /proc по PPid: /proc/<pid>/task/<tid>/children есть не в
// каждом ядре (нужен CONFIG_PROC_CHILDREN).
func descendants(pid int) []int {
	kids := map[int][]int{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []int{pid}
	}
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if _, ppid, _, ok := procInfo(p); ok {
			kids[ppid] = append(kids[ppid], p)
		}
	}
	out := []int{pid}
	for i := 0; i < len(out); i++ {
		out = append(out, kids[out[i]]...)
	}
	return out
}

// processAlive на Linux: зомби не считается живым (см. gone).
func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	state, _, _, ok := procInfo(pid)
	return ok && state != "Z"
}
