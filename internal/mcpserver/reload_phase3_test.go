package mcpserver

import (
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// transportRestart names every listener/tool-out field that a reload cannot
// adopt, one by one, and stays empty for identical transports.
func TestTransportRestartFields(t *testing.T) {
	base := func() *config.Config {
		return &config.Config{Transport: &config.HTTPTransport{
			Type: "http", Host: "127.0.0.1", Port: 9100, Path: "/mcp",
			AllowedHosts: []string{"a.example"},
			ToolOutBase:  "https://mcp.example.com", SetID: "main",
			ToolOutTTL: "24h", ToolOutMax: "256MiB",
		}}
	}
	if got := transportRestart(base(), base()); len(got) != 0 {
		t.Fatalf("identical transports: restart = %v", got)
	}
	if got := transportRestart(&config.Config{}, &config.Config{}); len(got) != 0 {
		t.Fatalf("both transports nil: restart = %v", got)
	}
	if got := transportRestart(&config.Config{}, base()); len(got) != 1 || got[0] != "transport" {
		t.Fatalf("transport appeared: restart = %v", got)
	}
	cases := []struct {
		name   string
		want   string
		mutate func(*config.HTTPTransport)
	}{
		{"host", "host", func(tr *config.HTTPTransport) { tr.Host = "0.0.0.0" }},
		{"port", "port", func(tr *config.HTTPTransport) { tr.Port = 9200 }},
		{"path", "path", func(tr *config.HTTPTransport) { tr.Path = "/other" }},
		{"type", "type", func(tr *config.HTTPTransport) { tr.Type = "https" }},
		{"allowedHosts", "allowedHosts", func(tr *config.HTTPTransport) { tr.AllowedHosts = []string{"b.example"} }},
		{"toolOutBase", "toolOutBase", func(tr *config.HTTPTransport) { tr.ToolOutBase = "https://new.example.com" }},
		{"setId", "setId", func(tr *config.HTTPTransport) { tr.SetID = "other" }},
		{"toolOutTtl", "toolOutTtl", func(tr *config.HTTPTransport) { tr.ToolOutTTL = "12h" }},
		{"toolOutMax", "toolOutMax", func(tr *config.HTTPTransport) { tr.ToolOutMax = "128MiB" }},
	}
	for _, tc := range cases {
		old, next := base(), base()
		tc.mutate(next.Transport)
		got := transportRestart(old, next)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s change: restart = %v, want [%s]", tc.name, got, tc.want)
		}
	}
	old, next := base(), base()
	next.Transport.ToolOutTTL = "12h"
	next.Transport.ToolOutMax = "128MiB"
	if got := transportRestart(old, next); len(got) != 2 || got[0] != "toolOutTtl" || got[1] != "toolOutMax" {
		t.Fatalf("both tool-out limits: restart = %v", got)
	}
}

func TestReloadTransportToolOutNeedsRestart(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutTTL: "24h", ToolOutMax: "256MiB"},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutTTL: "12h", ToolOutMax: "128MiB"},
	})
	if len(res.RestartNeeded) != 2 || res.RestartNeeded[0] != "toolOutTtl" || res.RestartNeeded[1] != "toolOutMax" {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	for _, name := range res.Applied {
		if name == "toolOutTtl" || name == "toolOutMax" {
			t.Fatalf("Applied назвал неприменённое поле: %v", res.Applied)
		}
	}
	if got := m.config().Transport; got.ToolOutTTL != "24h" || got.ToolOutMax != "256MiB" {
		t.Fatalf("менеджер принял новые лимиты без перезапуска: %q %q", got.ToolOutTTL, got.ToolOutMax)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
}

// healthMonitor is a compatibility-only block (setconfig writes it into
// servers.json): the proxy never reads it, so a change is neither applied nor
// reported as needing a restart.
func TestReloadHealthMonitorCompatibilityOnly(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers:       []*config.Server{stdio("alpha")},
		HealthMonitor: &config.HealthMonitor{Interval: 60000, Timeout: 120000},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers:       []*config.Server{stdio("alpha")},
		HealthMonitor: &config.HealthMonitor{Interval: 5000, Timeout: 10000},
	})
	if len(res.Applied) != 0 || len(res.RestartNeeded) != 0 {
		t.Fatalf("healthMonitor: applied=%v restartNeeded=%v", res.Applied, res.RestartNeeded)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
}
