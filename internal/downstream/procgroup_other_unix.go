//go:build unix && !linux

package downstream

import "github.com/akrhin/mcprig/internal/platform"

// groupAlive на Darwin/BSD: /proc нет, поэтому группа жива, пока kill(-pgid, 0)
// (с откатом на сам pgid) не вернёт ESRCH. Так ожидание реально видит смерть
// группы, а не крутит бюджет вхолостую.
func groupAlive(pgid int) bool {
	return platform.KillGroup(pgid, 0) == nil
}
