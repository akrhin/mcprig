//go:build windows

package downstream

import "os"

// На Windows ExtraFiles не работает, а сторож с kill(-pgid) нереализуем:
// сервер запускается напрямую, дерево гасит Job Object.
func newWatchdogPipe() (r, w *os.File, err error) { return nil, nil, nil }

func openWatchdog() *os.File { return nil }
