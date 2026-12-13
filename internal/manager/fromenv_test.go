package manager

import (
	"log/slog"
	"testing"
)

// Опечатка в MCPRIG_PORT не должна молча оставлять панель на 9091: не число и
// значение вне диапазона дают предупреждение, годное значение — нет.
func TestParsePort(t *testing.T) {
	cases := []struct {
		in   string
		port int
		warn bool
	}{
		{"", 9091, false},
		{"18080", 18080, false},
		{"1", 1, false},
		{"65535", 65535, false},
		{"0", 9091, true},
		{"-5", 9091, true},
		{"65536", 9091, true},
		{"90o1", 9091, true},
	}
	for _, c := range cases {
		port, warn := parsePort(c.in)
		if port != c.port || (warn != "") != c.warn {
			t.Fatalf("parsePort(%q) = %d, %q", c.in, port, warn)
		}
	}
}

func TestFromEnvWarnsOnBadPort(t *testing.T) {
	t.Setenv("MCPRIG_PORT", "90o1")
	opts := FromEnv("test")
	if opts.Port != 9091 || opts.portWarn == "" {
		t.Fatalf("FromEnv: port=%d warn=%q", opts.Port, opts.portWarn)
	}
}

// New выводит предупреждение о битом MCPRIG_PORT в журнал панели.
func TestNewLogsBadPortWarning(t *testing.T) {
	t.Setenv("MCPRIG_PORT", "90o1")
	h := &captureHandler{}
	opts := FromEnv("test")
	opts.DataDir = t.TempDir()
	opts.CLIPath = "/bin/true"
	opts.Auth = AuthOptions{Off: true}
	opts.Log = slog.New(h)
	m, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	if _, want := parsePort("90o1"); want == "" {
		t.Fatal("parsePort не дал предупреждения")
	} else if _, n := h.find(want); n != 1 {
		t.Fatalf("в журнале %d строк %q, ждали 1", n, want)
	}
}
