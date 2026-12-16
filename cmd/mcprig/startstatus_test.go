package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
)

// Каталог только для чтения: файла статуса нет, а репер простоя всё равно
// заводится — startStatus не выходит раньше StartStatus.
func TestStartStatusReadOnlyDir(t *testing.T) {
	requirePOSIX(t, "chmod 0555")
	if os.Geteuid() == 0 {
		t.Skip("root игнорирует права каталога")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	// Чистка t.TempDir идёт последней: каталог должен снова стать записываемым.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if path, err := statusFileFor(dir); err == nil || path != "" {
		t.Fatalf("в read-only каталоге statusFileFor вернул %q, %v", path, err)
	}

	mgr := mcpserver.New(&config.Config{}, "test", nil)
	defer func() { _ = mgr.Close() }()
	startStatus(mgr, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if mgr.StatusFile != "" {
		t.Fatalf("StatusFile в read-only каталоге: %q", mgr.StatusFile)
	}
	if !mgr.PrewarmOnContact {
		t.Fatal("прогрев по контакту не включён")
	}
}

// Записываемый каталог: статус в каталоге, прогрев включён.
func TestStartStatusWritableDir(t *testing.T) {
	dir := t.TempDir()

	mgr := mcpserver.New(&config.Config{}, "test", nil)
	defer func() { _ = mgr.Close() }()
	startStatus(mgr, dir, slog.New(slog.NewTextHandler(io.Discard, nil)))

	want := filepath.Join(dir, "runtime.status")
	if mgr.StatusFile != want {
		t.Fatalf("StatusFile = %q, ожидался %q", mgr.StatusFile, want)
	}
	if !mgr.PrewarmOnContact {
		t.Fatal("прогрев по контакту не включён")
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("первый снимок статуса: %v", err)
	}
}

// Каталог состояния: MCPRIG_DATA_DIR, когда задан, иначе каталог servers.json.
func TestStateBase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	cfgPath := filepath.Join(dir, "servers.json")
	cases := []struct {
		name string
		env  string
		want string
	}{
		{"без MCPRIG_DATA_DIR", "", dir},
		{"с MCPRIG_DATA_DIR", "/data", "/data"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("MCPRIG_DATA_DIR", c.env)
			if got := stateBase(cfgPath); got != c.want {
				t.Fatalf("stateBase = %q, ожидался %q", got, c.want)
			}
		})
	}
}
