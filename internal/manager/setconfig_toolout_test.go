package manager

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toolout"
)

// toolOutTtl/toolOutMax в servers.json: набор под панелью не наследует
// окружение панели, поэтому политика tool-out доезжает только конфигом.
func TestBuildSetConfigCarriesToolOutTTL(t *testing.T) {
	t.Setenv("MCPRIG_TOOLOUT_TTL", "3h")
	t.Setenv("MCPRIG_TOOLOUT_MAX", "1MiB")
	set := &registry.Set{ID: "main", Port: 9101, Token: "tok-active", Servers: []string{"a"}}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}

	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Transport struct {
			ToolOutTTL string `json:"toolOutTtl"`
			ToolOutMax string `json:"toolOutMax"`
		} `json:"transport"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	ttl, err := time.ParseDuration(out.Transport.ToolOutTTL)
	if err != nil || ttl != 3*time.Hour {
		t.Fatalf("toolOutTtl = %q, ожидалось 3h", out.Transport.ToolOutTTL)
	}
	max, err := toolout.ParseSize(out.Transport.ToolOutMax)
	if err != nil || max != 1<<20 {
		t.Fatalf("toolOutMax = %q, ожидалось 1MiB", out.Transport.ToolOutMax)
	}
}
