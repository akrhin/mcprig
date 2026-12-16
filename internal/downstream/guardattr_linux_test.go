//go:build linux

package downstream

import (
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// guardAttrPipeOnly — как childAttr, но без Pdeathsig: тест проверяет именно
// pipe-watchdog, который на Linux не должен маскироваться бэкстопом.
func guardAttrPipeOnly() *syscall.SysProcAttr {
	attr := platform.ChildAttr()
	attr.Pdeathsig = 0
	return attr
}
