//go:build windows

package platform

import (
	"os"
	"path/filepath"
)

// DefaultStateDir — %LocalAppData%\mcprig (os.UserCacheDir); запасной путь —
// %USERPROFILE%\AppData\Local\mcprig. MCPRIG_DATA_DIR проверяет вызывающий.
func DefaultStateDir() string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "mcprig")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "AppData", "Local", "mcprig")
	}
	return ".mcprig"
}
