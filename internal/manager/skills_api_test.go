package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/registry"
)

// Блок skills реестра доходит до servers.json набора: процесс читает каталог
// скиллов, а не теряет его при пересборке конфига.
func TestBuildSetConfigCarriesSkills(t *testing.T) {
	off := false
	set := &registry.Set{
		ID: "sk", Port: 9101, Token: "tok-active", Servers: []string{"a"},
		Skills: &config.Skills{Enabled: &off, Dir: "own/skills"},
	}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil)
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	path, err := WriteSetConfig(t.TempDir(), set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Skills == nil || cfg.Skills.Enabled == nil || *cfg.Skills.Enabled || cfg.Skills.Dir != "own/skills" {
		t.Fatalf("набор не прочитал блок skills: %+v", cfg.Skills)
	}
}

type skillsView struct {
	Enabled bool                     `json:"enabled"`
	Dir     string                   `json:"dir"`
	Skills  []mcpserver.SkillSummary `json:"skills"`
	Errors  []string                 `json:"errors"`
}

// Панельный эндпоинт — read-only снимок каталога; тумблер — обычная правка
// набора телом {"skills":{"enabled":false}}.
func TestSetSkillsEndpointAndPatch(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "sk", "fake")

	skillDir := filepath.Join(e.dir, "sets", id, "skills", "alpha")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	skill := "---\nname: alpha\ndescription: \"Alpha skill.\"\n---\n# alpha\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skill), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
	status(t, w, http.StatusOK)
	got := decode[skillsView](t, w)
	if !got.Enabled || got.Dir != "skills" {
		t.Fatalf("skills view = %+v, want enabled with default dir", got)
	}
	if len(got.Errors) != 0 || len(got.Skills) != 1 || got.Skills[0].Name != "alpha" ||
		got.Skills[0].Error != "" {
		t.Fatalf("skills list = %+v / %v", got.Skills, got.Errors)
	}
	if got.Skills[0].URI != "skill://mcprig/alpha/SKILL.md" || got.Skills[0].Resources != 1 {
		t.Fatalf("skill summary = %+v", got.Skills[0])
	}

	// Тумблер: выключено — панель видит false, каталог всё ещё перечислен.
	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{
		"skills": map[string]any{"enabled": false},
	})
	status(t, w, http.StatusOK)
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Enabled || len(got.Skills) != 1 {
		t.Fatalf("после выключения = %+v", got)
	}
	// /api/state отдаёт тот же блок: панель рисует тумблер по нему.
	state := decode[struct {
		Sets []struct {
			ID     string         `json:"id"`
			Skills *config.Skills `json:"skills"`
		} `json:"sets"`
	}](t, e.do(t, http.MethodGet, "/api/state", nil))
	var found bool
	for _, set := range state.Sets {
		if set.ID != id {
			continue
		}
		found = true
		// PublicSet отдаёт блок как он сохранён: пустой Dir значит умолчание,
		// панель подставляет "skills" тем же правилом, что и набор.
		if set.Skills == nil || set.Skills.Enabled == nil || *set.Skills.Enabled {
			t.Fatalf("state.skills = %+v", set.Skills)
		}
	}
	if !found {
		t.Fatal("набора нет в /api/state")
	}

	// null снимает блок: снова включено с каталогом по умолчанию.
	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"skills": nil})
	status(t, w, http.StatusOK)
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if !got.Enabled || got.Dir != "skills" {
		t.Fatalf("после снятия блока = %+v", got)
	}

	// Неизвестный набор — 404, а не пустой список.
	status(t, e.do(t, http.MethodGet, "/api/sets/nope/skills", nil), http.StatusNotFound)
}
