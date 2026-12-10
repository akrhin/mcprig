//go:build !linux && !darwin

package mcpserver

import "syscall"

// skillFingerprintCtime is 0 off linux/darwin: the fingerprint then rests on
// size, mtime, inode and mode alone — same-size edits with a restored mtime
// stay invisible there.
func skillFingerprintCtime(*syscall.Stat_t) int64 { return 0 }
