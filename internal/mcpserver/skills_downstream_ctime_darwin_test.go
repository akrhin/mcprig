//go:build darwin

package mcpserver

import "syscall"

func setSkillTestCtime(st *syscall.Stat_t, ts syscall.Timespec) {
	st.Ctimespec = ts
}
