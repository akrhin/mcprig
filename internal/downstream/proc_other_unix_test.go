//go:build unix && !linux

package downstream

import (
	"os/exec"
	"strconv"
	"strings"

	"github.com/akrhin/mcprig/internal/platform"
)

// descendants на Darwin/BSD без /proc: дерево строится по pid/ppid из ps.
func descendants(pid int) []int {
	out, err := exec.Command("ps", "-axo", "pid,ppid").Output()
	if err != nil {
		return []int{pid}
	}
	kids := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		p, err1 := strconv.Atoi(f[0])
		pp, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			kids[pp] = append(kids[pp], p)
		}
	}
	tree := []int{pid}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, kids[tree[i]]...)
	}
	return tree
}

// processAlive на Darwin/BSD: kill(pid, 0) отвечает ESRCH у мёртвого.
func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	return platform.KillPID(pid, 0) == nil
}
