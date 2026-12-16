//go:build !windows

package manager

import (
	"os"

	"github.com/akrhin/mcprig/internal/platform"
)

// openLogFile открывает лог набора на запись с дописыванием в конец.
func openLogFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if err := platform.ProtectFile(path, 0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
