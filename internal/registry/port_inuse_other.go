//go:build !windows

package registry

import (
	"errors"
	"syscall"
)

// addrInUse сообщает, что бинд не удался именно из-за занятого порта.
func addrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
