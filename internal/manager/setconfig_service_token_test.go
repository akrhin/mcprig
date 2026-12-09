package manager

import (
	"encoding/json"
	"testing"

	"github.com/akrhin/mcprig/internal/registry"
)

// Служебный токен набора едет в servers.json: набору он нужен, чтобы отличить
// вызов панели от держателя ключа, пославшего ту же заявку.
func TestBuildSetConfigCarriesServiceToken(t *testing.T) {
	set := &registry.Set{
		ID: "main", Port: 9101, Token: "tok-active", ServiceToken: "svc-secret",
		Servers: []string{"a"},
		Keys:    []registry.Key{{ID: "k1", Token: "tok-active"}},
	}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}

	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Transport struct {
			ServiceToken string `json:"serviceToken"`
		} `json:"transport"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Transport.ServiceToken != "svc-secret" {
		t.Fatalf("serviceToken = %q, ожидался %q", out.Transport.ServiceToken, "svc-secret")
	}

	// Пустой токен не оставляет поля: набор без него всегда отдаёт редакцию.
	set.ServiceToken = ""
	body, err = BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Transport map[string]json.RawMessage `json:"transport"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Transport["serviceToken"]; ok {
		t.Fatalf("serviceToken должен отсутствовать: %s", body)
	}
}
