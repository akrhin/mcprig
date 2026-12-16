//go:build unix

package platform

import (
	"os"
	"path/filepath"
)

// DefaultStateDir — каталог состояния: $XDG_STATE_HOME/mcprig, иначе
// ~/.local/state/mcprig, иначе ".mcprig". MCPRIG_DATA_DIR вызывающий проверяет
// сам до вызова DefaultStateDir (как stateDir в cmd/mcprig).
func DefaultStateDir() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "mcprig")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".mcprig"
	}
	return filepath.Join(home, ".local", "state", "mcprig")
}
