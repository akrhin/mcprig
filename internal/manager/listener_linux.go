//go:build linux

package manager

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// listenerOwned сообщает, держит ли процесс pid слушающий TCP-сокет на port.
// known=false — /proc недоступен, и решение остаётся запасной проверке.
// Сверяются inode: слушающие сокеты берутся из /proc/net/tcp{,6}, дескрипторы
// процесса — из /proc/<pid>/fd.
func listenerOwned(pid, port int) (owned, known bool) {
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		// Процесса уже нет — слушатель точно не его.
		if errors.Is(err, fs.ErrNotExist) {
			return false, true
		}
		return false, false
	}
	inodes := make(map[string]bool, len(fds))
	for _, fd := range fds {
		link, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") {
			inodes[link[len("socket:["):len(link)-1]] = true
		}
	}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		body, err := os.ReadFile(table)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return false, false
		}
		// Первая строка — заголовок. Поля: local_address, ..., st, ..., inode.
		for _, line := range strings.Split(string(body), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" { // 0A — LISTEN
				continue
			}
			local := fields[1]
			i := strings.LastIndexByte(local, ':')
			if i < 0 {
				continue
			}
			p, err := strconv.ParseUint(local[i+1:], 16, 16)
			if err != nil || int(p) != port {
				continue
			}
			if inodes[fields[9]] {
				return true, true
			}
		}
	}
	return false, true
}
