package manager

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
)

// ${VAR} из skillsDir — ссылка на значение, как env/headers: имя уходит в
// окружение набора, а {file:…} на импорте отбивается.
func TestServerSkillsDirRefs(t *testing.T) {
	srv := &config.Server{
		Name: "tool", Enabled: true, Command: []string{"x"},
		SkillsDir: "${MCP_TEST_SKILLS_DIR}/vendor",
	}
	if refs := serverEnvRefs(srv); !slices.Contains(refs, "MCP_TEST_SKILLS_DIR") {
		t.Fatalf("serverEnvRefs = %v, want MCP_TEST_SKILLS_DIR", refs)
	}
	if refs := serverValueRefs(srv); !slices.Contains(refs, "MCP_TEST_SKILLS_DIR") {
		t.Fatalf("serverValueRefs = %v, want MCP_TEST_SKILLS_DIR", refs)
	}
	if refs := envRefs([]registry.Server{srv}); !slices.Contains(refs, "MCP_TEST_SKILLS_DIR") {
		t.Fatalf("envRefs = %v, want MCP_TEST_SKILLS_DIR", refs)
	}
	if key, ok := fileRefs(&config.Server{SkillsDir: "{file:/abs/token}"}); !ok || key != "skillsDir" {
		t.Fatalf("fileRefs = %q, %v, want skillsDir", key, ok)
	}
}

// skillsDir доезжает до servers.json без раскрытия ${VAR}: набор сам раскрывает
// его из своего окружения и разрешает относительный путь от каталога набора.
func TestBuildSetConfigCarriesSkillsDir(t *testing.T) {
	set := &registry.Set{ID: "sk", Port: 9101, Token: "tok-active", Servers: []string{"tool"}}
	servers := []registry.Server{{
		Name: "tool", Enabled: true, Command: []string{"x"},
		SkillsDir: "vendor/${MCP_TEST_SKILLS_DIR}",
	}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	if !strings.Contains(string(body), `"skillsDir": "vendor/${MCP_TEST_SKILLS_DIR}"`) {
		t.Fatalf("skillsDir не сохранён в servers.json: %s", body)
	}

	dir := t.TempDir()
	path, err := WriteSetConfig(dir, set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	t.Setenv("MCP_TEST_SKILLS_DIR", "skills")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(dir, "sets", set.ID, "vendor", "skills")
	if got := cfg.Servers[0].SkillsDir; got != want {
		t.Fatalf("SkillsDir после Load = %q, want %q", got, want)
	}
}
