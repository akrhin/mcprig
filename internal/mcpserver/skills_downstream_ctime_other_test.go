//go:build !linux && !darwin && !windows

package mcpserver

// skillTestCtimeAvailable: platform.FileIdentity вне linux/darwin/windows
// возвращает нули, поэтому ctime не задаётся.
const skillTestCtimeAvailable = false
