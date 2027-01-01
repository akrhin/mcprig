package mcpserver

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Строка вложенного набора от старого/частично обновлённого ребёнка
// (healthy:true + unknown:true, без state) нормализуется к healthy:null,
// unknown:true, state:"unknown"; unloaded остаётся unloaded.
func TestNestedHealthNormalizesLegacyUnknownRows(t *testing.T) {
	f := newNestedFixture(t)
	f.raw["oldset"] = func(context.Context) (*mcp.ClientSession, error) {
		return nestedSession("mcprig", []nestedToolSpec{
			{name: "list_servers", required: []string{"probe"}, text: `{"servers":[` +
				`{"name":"legacy","enabled":true,"healthy":true,"unknown":true},` +
				`{"name":"unloaded","enabled":true,"healthy":null,"unknown":true,"state":"unloaded"}]}`},
			{name: "invoke_command", required: []string{"server"}},
		})
	}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("oldset")}}, f)
	outer.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")

	rows, top := rawListServers(t, outer, context.Background(), map[string]any{"server": "oldset"})
	if got, _ := top["approval_mode"].(string); got != "quarantine" {
		t.Fatalf("approval_mode=%v, ждём quarantine", top["approval_mode"])
	}
	if raw, _ := json.Marshal(top); strings.Contains(string(raw), `"approval":`) {
		t.Fatalf("approval остался в строках ответа: %s", raw)
	}
	byName := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		name, _ := row["name"].(string)
		byName[name] = row
	}
	if len(byName) != 2 {
		t.Fatalf("строк %d, ждём 2: %v", len(byName), rows)
	}

	legacy := byName["oldset/legacy"]
	if legacy == nil {
		t.Fatalf("нет старой строки в дереве: %v", rows)
	}
	if healthy, ok := legacy["healthy"]; !ok || healthy != nil {
		t.Fatalf("legacy healthy=%v (ключ есть: %v), ждём null: %v", healthy, ok, legacy)
	}
	if legacy["unknown"] != true || legacy["state"] != "unknown" {
		t.Fatalf("legacy unknown=%v state=%v, ждём true/unknown: %v", legacy["unknown"], legacy["state"], legacy)
	}

	unloaded := byName["oldset/unloaded"]
	if unloaded == nil {
		t.Fatalf("нет unloaded-строки в дереве: %v", rows)
	}
	if healthy, ok := unloaded["healthy"]; !ok || healthy != nil {
		t.Fatalf("unloaded healthy=%v (ключ есть: %v), ждём null: %v", healthy, ok, unloaded)
	}
	if unloaded["unknown"] != true || unloaded["state"] != "unloaded" {
		t.Fatalf("unloaded unknown=%v state=%v, ждём true/unloaded: %v", unloaded["unknown"], unloaded["state"], unloaded)
	}
}

// Пароль из userinfo s.URL маскируется в list_servers; хост, порт и путь
// остаются читаемыми.
func TestListServersMasksURLPassword(t *testing.T) {
	pass := "s3cr" + "etPass42"
	remote := &config.Server{
		Name:      "remote",
		Enabled:   true,
		Transport: config.TransportHTTP,
		URL:       "https://alice:" + pass + "@mcp.example.test:8443/sse",
	}
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{remote}}, &dials, 0)
	t.Cleanup(func() { _ = m.Close() })

	rows, _ := rawListServers(t, m, context.Background(), map[string]any{"filter": "remote", "probe": false})
	if len(rows) != 1 {
		t.Fatalf("строк %d, ждём 1: %v", len(rows), rows)
	}
	got, _ := rows[0]["url"].(string)
	const want = "https://alice:***@mcp.example.test:8443/sse"
	if strings.Contains(got, pass) {
		t.Fatalf("url открыл пароль: %q", got)
	}
	if got != want {
		t.Fatalf("url=%q, ждём %q", got, want)
	}
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("probe:false поднял сервер: %d диалов", n)
	}
}
