//go:build !linux && !darwin

package mcpserver

import "syscall"

// skillFingerprintCtime вне linux/darwin возвращает 0, поэтому ctime не задаётся.
func setSkillTestCtime(*syscall.Stat_t, syscall.Timespec) {}
