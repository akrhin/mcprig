//go:build windows

package manager

import (
	"context"
	"os"
)

// newParentWatchdog на Windows не нужен: дерево процессов набора держит Job
// Object с KILL_ON_JOB_CLOSE, и смерть панели закрывает его хэндл.
func newParentWatchdog() (childRead, parentWrite *os.File, err error) {
	return nil, nil, nil
}

// ParentWatchdog на Windows всегда nil: сигналов и pipe-сторожа нет.
func ParentWatchdog(context.Context) <-chan struct{} { return nil }
