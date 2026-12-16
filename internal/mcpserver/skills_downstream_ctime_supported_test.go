//go:build linux || darwin || windows

package mcpserver

// skillTestCtimeAvailable — platform.FileIdentity отдаёт ctime на этих ОС.
const skillTestCtimeAvailable = true
