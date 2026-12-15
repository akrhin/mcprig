package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Фаза 2, п.11: ExportSet не отдаёт молча неполный mcpServers при висячей
// ссылке набора на удалённый сервер, а возвращает ошибку с её именем.
func TestPhase2ExportSetMissingServerFails(t *testing.T) {
	dir := t.TempDir()
	body := `{"servers":[{"name":"alive","command":["/bin/true"]}],"sets":[{"id":"s","name":"s","port":19100,"servers":["alive","ghost"]}]}`
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	doc, err := store.ExportSet("s")
	if err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("ExportSet = %v, %v; ждали ошибку с именем ghost", doc, err)
	}
}
