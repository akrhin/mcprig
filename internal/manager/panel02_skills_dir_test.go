package manager

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/registry"
)

// PANEL-02/L5: реестр с traversal skills.dir не должен давать панели читать
// каталог вне набора. После normalize невалидный блок отброшен и панель
// показывает умолчание "skills"; вне набора («rogue») в ответе нет.
func TestSetSkillsRegistryTraversalDoesNotReadOutside(t *testing.T) {
	dir := t.TempDir()
	// Каталог вне набора, доступный из sets/sk через ../../outside.
	rogueDir := filepath.Join(dir, "outside", "rogue")
	if err := os.MkdirAll(rogueDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rogueDir, "SKILL.md"),
		[]byte("---\nname: rogue\ndescription: \"Rogue skill.\"\n---\n# rogue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, _ := registry.PortRange()
	raw := fmt.Sprintf(`{"version":1,"servers":[],"sets":[{"id":"sk","name":"sk","servers":[],"port":%d,"keys":[{"id":"k","token":"tok","createdAt":"2026-01-01T00:00:00Z"}],"skills":{"dir":"../../outside"}}],"nextPort":%d}`,
		first+1, first+2)
	if err := os.WriteFile(filepath.Join(dir, registry.RegistryFile), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(Options{
		DataDir: dir, Version: "test", CLIPath: fakeBin,
		Auth: AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	r := httptest.NewRequest(http.MethodGet, "/api/sets/sk/skills", nil)
	r.Host = "example.com"
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /skills: код %d, тело %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "rogue") {
		t.Fatalf("ответ прочитал скилл вне набора: %s", body)
	}
	if !strings.Contains(body, `"dir":"skills"`) {
		t.Fatalf("набор не вернулся к умолчанию skills: %s", body)
	}
}
