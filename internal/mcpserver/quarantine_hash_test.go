package mcpserver

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

// Карантинный хэш остаётся каноническим, когда toolsOf подменяет схему на
// json.RawMessage: лок, записанный по SDK-декоду (map, так его видит панель),
// не должен пометить дескриптор изменившимся и закрыть вызовы.
func TestObserveKeepsCanonicalHashWithRawSchema(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{{
		Name: "alpha", Transport: config.TransportHTTP, URL: numberSchemaUpstream(t), Enabled: true,
	}}}

	// Хэш ровно так, как его считает панель: по map из своего tools/list.
	mapConn := &downstream.Connector{Version: "test"}
	sess, err := mapConn.Connect(context.Background(), cfg.Servers[0])
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	_ = sess.Close()
	if len(res.Tools) != 1 {
		t.Fatalf("инструментов %d, ждали 1", len(res.Tools))
	}
	panelHash := toollock.Hash(res.Tools[0])

	path := filepath.Join(t.TempDir(), "tools.lock.json")
	if err := toollock.Write(path, toollock.File{Tools: map[string]toollock.Entry{
		toollock.Key("alpha", "run"): {Hash: panelHash, ApprovedAt: "2026-12-09T00:00:00Z", ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("подготовка лока: %v", err)
	}

	m := New(cfg, "test", &downstream.Connector{Version: "test"})
	defer m.Close()
	m.LockPath = path

	cs := clientFor(t, m.Server())
	_ = resultText(t, call(t, cs, "describe_commands", map[string]any{
		"server": "alpha", "command_names": []string{"run"},
	}))

	// Без подмены на RawMessage тест прошёл бы вхолостую: хэш и так map-based.
	var rawSeen bool
	for _, e := range m.entries {
		if e.server().Name != "alpha" {
			continue
		}
		for _, tool := range e.cachedTools() {
			if _, ok := tool.InputSchema.(json.RawMessage); ok {
				rawSeen = true
			}
		}
	}
	if !rawSeen {
		t.Fatal("keepExactSchemas не подменил схему — проверять нечего")
	}

	entry, ok := toollock.Read(path).Tools[toollock.Key("alpha", "run")]
	if !ok {
		t.Fatal("запись инструмента пропала из лока")
	}
	if entry.Hash != panelHash || entry.Seen != "" {
		t.Fatalf("observe счёл дескриптор изменённым: hash %s → %s, seen %q",
			panelHash, entry.Hash, entry.Seen)
	}
}
