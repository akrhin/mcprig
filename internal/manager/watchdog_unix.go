//go:build unix

package manager

import (
	"context"
	"io"
	"os"
	"strconv"
	"syscall"
)

// newParentWatchdog создаёт pipe сторож родителя: read-конец уходит ребёнку
// (fd 3 через ExtraFiles), write-конец остаётся у родителя и закрывается
// ядром при его смерти, даже от SIGKILL.
func newParentWatchdog() (childRead, parentWrite *os.File, err error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	return r, w, nil
}

// ParentWatchdog запускает наблюдение за pipe родителя из окружения serve.
// Канал закрывается, когда родитель погиб (EOF на read-конце); nil — сторож
// не настроен (ручной запуск или Windows, где дерево держит Job Object).
func ParentWatchdog(ctx context.Context) <-chan struct{} {
	raw := os.Getenv(parentWatchdogEnv)
	if raw == "" {
		return nil
	}
	fd, err := strconv.Atoi(raw)
	if err != nil || fd < 3 {
		return nil
	}
	f := os.NewFile(uintptr(fd), "parent-watchdog")
	if f == nil {
		return nil
	}
	// Дескриптор не должен перетекать в дочерние stdio-серверы набора.
	syscall.CloseOnExec(fd)
	died := make(chan struct{})
	go func() {
		defer f.Close()
		_, _ = io.Copy(io.Discard, f)
		if ctx.Err() == nil {
			close(died)
		}
	}()
	go func() {
		<-ctx.Done()
		_ = f.Close()
	}()
	return died
}
