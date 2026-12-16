package mcpserver

import (
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// Close менеджера закрывает и хвосты серверов через коннектор: иначе открытый
// хэндл переживает остановку набора (на Windows мешает удалению каталога).
func TestManagerCloseClosesServerLogs(t *testing.T) {
	dir := t.TempDir()
	logs := downstream.NewServerLogs(dir, nil)
	w := logs.Writer(&config.Server{Name: "srv"})
	if w == nil {
		t.Fatal("Writer вернул nil")
	}
	if _, err := w.Write([]byte("строка вывода\n")); err != nil {
		t.Fatalf("запись до Close: %v", err)
	}
	m := New(&config.Config{}, "test", &downstream.Connector{Version: "test", ServerLogs: logs})
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := w.Write([]byte("после Close\n")); err == nil {
		t.Fatal("писатель лога продолжает писать после Close менеджера")
	}
}
