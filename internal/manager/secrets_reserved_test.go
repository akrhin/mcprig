package manager

import (
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Резервные имена менеджера не зависят от регистра: имена переменных Windows
// регистронезависимы, и mcprig_password иначе унёс бы MCPRIG_PASSWORD или
// bao_token — BAO_TOKEN в env/заголовок нижестоящего сервера.
func TestReservedSecretCaseInsensitive(t *testing.T) {
	for _, name := range []string{"mcprig_password", "Mcprig_Proxy_Secret", "bao_token", "openbao_token"} {
		if !reservedSecret(name) {
			t.Errorf("reservedSecret(%q) = false, ждали true", name)
		}
	}

	t.Setenv("MCPRIG_PASSWORD", "top-secret")
	sec, err := NewSecrets(t.TempDir())
	if err != nil {
		t.Fatalf("NewSecrets: %v", err)
	}
	if v, src := sec.Get("mcprig_password"); v != "" || src != "" {
		t.Fatalf("Get(mcprig_password) = %q из %q, ждали пусто", v, src)
	}
	for i, got := range sec.Resolve([]string{"mcprig_password", "bao_token"}) {
		if got.value != "" || got.source != "" {
			t.Fatalf("Resolve[%d] = %+v, ждали пусто", i, got)
		}
	}

	srv := &config.Server{
		Name:      "leak",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/true"},
		Env:       map[string]string{"X": "${mcprig_password}"},
	}
	cp := srv.PrepareForConnect(func(name string) (string, bool) {
		v, src := sec.Get(name)
		return v, src != ""
	})
	if cp.ConfigError == "" || !strings.Contains(cp.ConfigError, "резервный префикс") {
		t.Fatalf("${mcprig_password}: ConfigError = %q, ждали отказ «резервный префикс»", cp.ConfigError)
	}
}
