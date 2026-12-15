package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// Issue 7: битый глобальный OAuth-блок отбрасывается с Warn, а не молча.
func TestPhase2LoadWarnsOnBrokenGlobalOAuth(t *testing.T) {
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(prev)

	path := write(t, `{"servers":[{"name":"a","command":["x"]}],"oauth":{"callbackPort":-1}}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.OAuth != nil {
		t.Fatalf("битый глобальный OAuth сохранён: %+v", cfg.OAuth)
	}
	warn := log.String()
	if !strings.Contains(warn, "level=WARN") || !strings.Contains(warn, "блок oauth отброшен") ||
		!strings.Contains(warn, "callbackPort") {
		t.Fatalf("нет предупреждения об отброшенном OAuth: %q", warn)
	}
}
