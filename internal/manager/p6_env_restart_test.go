package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

func TestP6EnvChangedComparesServerEnvRefs(t *testing.T) {
	cases := []struct {
		name     string
		old, new *config.Server
		want     bool
	}{
		{
			name: "static-header-to-ref",
			old:  &config.Server{Headers: map[string]string{"X-Region": "static"}},
			new:  &config.Server{Headers: map[string]string{"X-Region": "${REGION}"}},
			want: true,
		},
		{
			name: "header-ref-to-other-ref",
			old:  &config.Server{Headers: map[string]string{"X-Region": "${REGION_A}"}},
			new:  &config.Server{Headers: map[string]string{"X-Region": "${REGION_B}"}},
			want: true,
		},
		{
			name: "same-header-ref",
			old:  &config.Server{Headers: map[string]string{"X-Region": "${REGION}"}},
			new:  &config.Server{Headers: map[string]string{"X-Region": "${REGION}"}},
			want: false,
		},
		{
			name: "static-skillsdir-to-ref",
			old:  &config.Server{SkillsDir: "skills"},
			new:  &config.Server{SkillsDir: "${SKILLS_DIR}"},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := envChanged(tc.old, tc.new); got != tc.want {
				t.Fatalf("envChanged = %v, ожидался %v", got, tc.want)
			}
		})
	}
}

// Смена ссылки ${VAR} в заголовке HTTP-сервера обязана перезапустить набор,
// как и смена env/envAllow: reload не раскроет новую ссылку в окружении.
func TestP6ServerHeaderEnvRefRestartsSet(t *testing.T) {
	t.Setenv("REGION", "eu-west")
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "web", "transport": "http", "url": "https://example.com/mcp",
		"headers": map[string]string{"X-Region": "static"},
	})
	status(t, w, http.StatusCreated)
	id := e.addSet(t, "live", "web")
	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	started := decode[RuntimeStatus](t, w)

	w = e.do(t, http.MethodPut, "/api/servers/web", map[string]any{
		"headers": map[string]string{"X-Region": "${REGION}"},
	})
	status(t, w, http.StatusOK)
	edited := decode[struct {
		Reloaded     []string          `json:"reloaded"`
		ReloadErrors map[string]string `json:"reloadErrors"`
	}](t, w)
	if len(edited.Reloaded) != 1 || edited.Reloaded[0] != id {
		t.Fatalf("набор не перезапущен после смены ссылки в заголовке: %s", w.Body.String())
	}
	if len(edited.ReloadErrors) != 0 {
		t.Fatalf("отказы перезапуска: %v", edited.ReloadErrors)
	}
	after := e.m.rt.status(e.m.store.Set(id))
	if after.PID == started.PID {
		t.Fatalf("pid не сменился (%d): набор перезагружен, а не перезапущен", after.PID)
	}
	if !after.Running {
		t.Fatal("набор не работает после перезапуска")
	}
	cfg, err := os.ReadFile(filepath.Join(e.dir, "sets", id, "servers.json"))
	if err != nil {
		t.Fatalf("servers.json: %v", err)
	}
	if !strings.Contains(string(cfg), "${REGION}") {
		t.Fatalf("новый servers.json не содержит ссылку на REGION: %s", cfg)
	}
}
