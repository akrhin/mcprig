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

// toolOutBase: маркер /tool-out должен быть абсолютным — клиент забирает его
// у процесса набора на его собственном порту. Хост — из публичного адреса
// панели (порт панели не годится), иначе из конкретного bindIP; wildcard
// адрес клиенту ничего не обещает, и маркер остаётся относительным.
func TestBuildSetConfigCarriesToolOutBase(t *testing.T) {
	cases := []struct {
		name      string
		publicURL string
		bindIP    string
		want      string
	}{
		{"public url host, set port stays plain http", "https://panel.example/prefix", "0.0.0.0", "http://panel.example:9221"},
		{"public url keeps host and drops port", "http://192.0.2.5:9088", "0.0.0.0", "http://192.0.2.5:9221"},
		{"bind ip without public url", "", "127.0.0.1", "http://127.0.0.1:9221"},
		{"ipv6 bind ip", "", "::1", "http://[::1]:9221"},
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
		})
	}
}
