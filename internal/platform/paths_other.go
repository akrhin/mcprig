//go:build !unix && !windows

package platform

import (
	"os"
	"path/filepath"
)

// DefaultStateDir вне Unix и Windows — os.UserCacheDir()/mcprig с запасным
// ".mcprig"; MCPRIG_DATA_DIR проверяет вызывающий.
func DefaultStateDir() string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "mcprig")
	}
	return ".mcprig"
}
