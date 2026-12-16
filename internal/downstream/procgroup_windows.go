//go:build windows

package downstream

import (
	"fmt"

	"golang.org/x/sys/windows"

	"github.com/akrhin/mcprig/internal/platform"
)

// adopt включает уже запущенный сервер в Job Object с KILL_ON_JOB_CLOSE:
// при смерти mcprig дескриптор закроется, и дерево сервера умрёт.
func (c *groupConn) adopt() error {
	job, err := platform.Adopt(c.pgid)
	if err != nil {
		return fmt.Errorf("downstream: Job Object для %d: %w", c.pgid, err)
	}
	c.job = job
	return nil
}

// groupAlive на Windows проверяет процесс pgid (группы сигналами там не
// гасятся, дерево гасит Job Object): живой процесс ждёт WAIT_TIMEOUT.
func groupAlive(pgid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pgid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	ev, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return false
	}
	return ev == uint32(windows.WAIT_TIMEOUT)
}
