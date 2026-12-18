package config

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// FuzzConfigLoad гоняет оба входа разбора конфигурации: Server.UnmarshalJSON
// и Load. Битый файл Load отвергает ошибкой, но ни один вход не должен
// паниковать; сеть и порты не нужны — Load читает файл из f.TempDir.
func FuzzConfigLoad(f *testing.F) {
	f.Add([]byte(`{"servers":[{"name":"alpha","transport":"stdio","command":["mcp"]}]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"servers":[{"name":"bad","command":42}]}`))
	path := filepath.Join(f.TempDir(), "servers.json")
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		var srv Server
		_ = json.Unmarshal(data, &srv)
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
		defer slog.SetDefault(old)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		cfg, err := Load(path)
		if err != nil {
			return
		}
		if cfg == nil {
			t.Fatal("Load вернул nil-конфиг без ошибки")
		}
	})
}
