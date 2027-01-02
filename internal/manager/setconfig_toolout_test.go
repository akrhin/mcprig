package manager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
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

	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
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

// toolOutBase: маркер /tool-out должен быть абсолютным и вести туда, где
// клиент реально достанет выгрузку. Публичный адрес — ровно тот, каким набор
// виден снаружи: схема сохраняется, явный порт публичного URL остаётся,
// путь и query отбрасываются. Без публичного адреса панель базу не пишет:
// фактический порт знает только процесс набора, и служебный -addr может не
// совпасть с transport.port (serveTransport в cmd/mcprig/main.go берёт
// конкретный configured host и порт связанного слушателя). Wildcard-адрес
// клиенту ничего не обещает — и в публичном URL, и в базе процесса набора.
func TestBuildSetConfigCarriesToolOutBase(t *testing.T) {
	cases := []struct {
		name      string
		publicURL string
		bindIP    string
		want      string
	}{
		{"public url keeps its scheme and drops path", "https://panel.example/prefix", "0.0.0.0", "https://panel.example"},
		{"public url keeps its own port", "https://panel.example:8443", "0.0.0.0", "https://panel.example:8443"},
		{"plain http public url keeps port", "http://192.0.2.5:9088", "0.0.0.0", "http://192.0.2.5:9088"},
		{"public url query dropped", "https://panel.example?x=1", "0.0.0.0", "https://panel.example"},
		{"public url userinfo rejected", "https://user:pass@panel.example", "0.0.0.0", ""},
		{"public url fragment dropped", "https://panel.example/#frag", "0.0.0.0", "https://panel.example"},
		{"unparseable public url rejected", "http://[::1?token=secret", "0.0.0.0", ""},
		{"unspecified public host promises nothing", "http://0.0.0.0:9088", "127.0.0.1", ""},
		{"ipv6 zero public host promises nothing", "http://[::]:9088", "127.0.0.1", ""},
		{"bind ip is not a panel-written base", "", "127.0.0.1", ""},
		{"ipv6 bind ip is not a panel-written base", "", "::1", ""},
		{"wildcard bind promises nothing", "", "0.0.0.0", ""},
		{"ipv6 zero bind promises nothing", "", "::0", ""},
		{"empty bind promises nothing", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := &registry.Set{ID: "main", Port: 9221, Token: "tok-active"}
			body, err := BuildSetConfig(set, nil, c.bindIP, nil, c.publicURL)
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Transport struct {
					ToolOutBase string `json:"toolOutBase"`
				} `json:"transport"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatal(err)
			}
			if out.Transport.ToolOutBase != c.want {
				t.Fatalf("toolOutBase = %q, ожидалось %q", out.Transport.ToolOutBase, c.want)
			}
			for _, secret := range []string{"pass@", "token=secret", "#frag"} {
				if strings.Contains(string(body), secret) {
					t.Fatalf("set config leaked unsafe public URL part %q", secret)
				}
			}
		})
	}
}

// Второй конец проводки: servers.json, собранный панелью, читает процесс
// набора — то же поле Transport.ToolOutBase, которое serve кладёт в
// mgr.ToolOutBase (cmd/mcprig/main.go). Без этой проверки стык «панель
// пишет» / «набор читает» держится только на совпадении тегов JSON.
func TestBuildSetConfigToolOutBaseRoundTrip(t *testing.T) {
	set := &registry.Set{ID: "main", Port: 9101, Token: "tok-active"}
	body, err := BuildSetConfig(set, nil, "0.0.0.0", nil, "https://mcp.example.com")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "servers.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://mcp.example.com"; cfg.Transport.ToolOutBase != want {
		t.Fatalf("Transport.ToolOutBase = %q, ожидалось %q", cfg.Transport.ToolOutBase, want)
	}
	if want := "main"; cfg.Transport.SetID != want {
		t.Fatalf("Transport.SetID = %q, ожидалось %q", cfg.Transport.SetID, want)
	}
	if cfg.Transport.Port != 9101 {
		t.Fatalf("Transport.Port = %d, ожидалось 9101", cfg.Transport.Port)
	}
}
