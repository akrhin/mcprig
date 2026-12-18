package platform

import (
	"os"
	"path/filepath"
)

// DefaultConfigDir возвращает каталог конфигурации по умолчанию:
// os.UserConfigDir()/mcprig. На Linux это $XDG_CONFIG_HOME/mcprig или
// ~/.config/mcprig, на macOS — ~/Library/Application Support/mcprig, на
// Windows — %AppData%\mcprig. При ошибке UserConfigDir — "." (прежний
// defaultConfigPath отдавал голое имя файла в текущем каталоге).
func DefaultConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "."
	}
	return filepath.Join(dir, "mcprig")
}

// DefaultDataDir — каталог данных рантайма (реестр, история, сессии). На всех
// платформах совпадает с DefaultStateDir; MCPRIG_DATA_DIR проверяет вызывающий
// до вызова DefaultDataDir.
func DefaultDataDir() string { return DefaultStateDir() }
