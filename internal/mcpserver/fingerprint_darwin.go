//go:build darwin

package mcpserver

import "syscall"

// skillFingerprintCtime returns the inode change time in nanoseconds.
func skillFingerprintCtime(st *syscall.Stat_t) int64 { return st.Ctimespec.Nano() }
