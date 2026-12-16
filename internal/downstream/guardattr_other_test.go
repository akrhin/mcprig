//go:build unix && !linux

package downstream

import "syscall"

// guardAttrPipeOnly на Darwin/BSD: Pdeathsig там нет, атрибуты те же, что у
// набора.
func guardAttrPipeOnly() *syscall.SysProcAttr { return childAttr() }
