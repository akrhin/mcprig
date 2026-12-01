package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// idle_timeout: пусто и битое — умолчание, явный ноль — выгрузка выключена.
// Битое значение не должно тихо оставлять процессы жить вечно.
func TestIdleTimeoutDuration(t *testing.T) {
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"", DefaultIdleTimeout},
		{"10m", 10 * time.Minute},
		{"2s", 2 * time.Second},
		{"0", 0},
		{"0s", 0},
		{"10 минут", DefaultIdleTimeout},
		{"-5m", DefaultIdleTimeout},
	}
	for _, c := range cases {
		cfg := &Config{IdleTimeout: c.raw}
		if got := cfg.IdleTimeoutDuration(); got != c.want {
			t.Fatalf("idle_timeout %q: %s, ожидалось %s", c.raw, got, c.want)
		}
	}
	var nilCfg *Config
	if got := nilCfg.IdleTimeoutDuration(); got != DefaultIdleTimeout {
		t.Fatalf("без конфига: %s", got)
	}
}

// Битый idle_timeout из файла не валит набор, но и не сохраняется: поле
// сбрасывается в пустое (умолчание), а в лог уходит причина. Годное значение
// и prewarm:false при этом выживают.
func TestLoadDropsMalformedIdleTimeout(t *testing.T) {
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(prev)

	path := write(t, `{"servers":[{"name":"a","command":["x"]}],"idle_timeout":"10 минут","prewarm":false}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.IdleTimeout != "" {
		t.Fatalf("битый idle_timeout сохранён: %q", cfg.IdleTimeout)
	}
	if got := cfg.IdleTimeoutDuration(); got != DefaultIdleTimeout {
		t.Fatalf("битый idle_timeout дал %s, ожидалось умолчание %s", got, DefaultIdleTimeout)
	}
	if cfg.WantsPrewarm() {
		t.Fatal("prewarm:false потерян рядом с битым idle_timeout")
	}
	warn := log.String()
	if !strings.Contains(warn, "idle_timeout") || !strings.Contains(warn, "10 минут") {
		t.Fatalf("в логе нет предупреждения с причиной: %q", warn)
	}

	// Годное значение доезжает без предупреждения.
	log.Reset()
	path = write(t, `{"servers":[{"name":"a","command":["x"]}],"idle_timeout":"2m","prewarm":false}`)
	if cfg, err = Load(path); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.IdleTimeout != "2m" || cfg.IdleTimeoutDuration() != 2*time.Minute {
		t.Fatalf("годный idle_timeout = %q / %s", cfg.IdleTimeout, cfg.IdleTimeoutDuration())
	}
	if cfg.WantsPrewarm() {
		t.Fatal("prewarm:false потерян")
	}
	if log.Len() != 0 {
		t.Fatalf("годный idle_timeout дал предупреждение: %q", log.String())
	}
}
