//go:build windows

package manager

// alive на Windows — то же, что processAlive: зомби-процессов нет.
func alive(pid int) bool { return processAlive(pid) }
