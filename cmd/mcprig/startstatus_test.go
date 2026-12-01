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
	if os.Geteuid() == 0 {
		t.Skip("root игнорирует права каталога")
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "servers.json")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	// Чистка t.TempDir идёт последней: каталог должен снова стать записываемым.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if path, err := statusFileFor(cfgPath); err == nil || path != "" {
		t.Fatalf("в read-only каталоге statusFileFor вернул %q, %v", path, err)
	}

	mgr := mcpserver.New(&config.Config{}, "test", nil)
	defer func() { _ = mgr.Close() }()
	startStatus(mgr, cfgPath, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if mgr.StatusFile != "" {
		t.Fatalf("StatusFile в read-only каталоге: %q", mgr.StatusFile)
	}
	if !mgr.PrewarmOnContact {
		t.Fatal("прогрев по контакту не включён")
	}
}

// Записываемый каталог: статус рядом с конфигом, прогрев включён.
func TestStartStatusWritableDir(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "servers.json")

	mgr := mcpserver.New(&config.Config{}, "test", nil)
	defer func() { _ = mgr.Close() }()
	startStatus(mgr, cfgPath, slog.New(slog.NewTextHandler(io.Discard, nil)))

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
