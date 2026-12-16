//go:build windows

package registry

import (
	"errors"

	"golang.org/x/sys/windows"
)

// addrInUse сообщает, что бинд не удался из-за занятого порта. На Windows это
// WSAEADDRINUSE, а если порт держит сокет с SO_EXCLUSIVEADDRUSE — WSAEACCES.
func addrInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES)
}
