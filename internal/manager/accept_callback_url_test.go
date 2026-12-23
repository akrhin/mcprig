package manager

import (
	"net"
	"strconv"
	"testing"
)

func TestCallbackURLFormatsHostsAndPreservesLoopback(t *testing.T) {
	lan := lanIPv4()
	cases := []struct {
		name      string
		publicURL string
		host      string
		port      int
		useTLS    bool
		want      string
		wantErr   bool
	}{
		{"ipv4 loopback", "", "127.0.0.1", 9091, false, "http://127.0.0.1:9091/oauth/callback", false},
		{"ipv6 loopback", "", "::1", 9091, false, "http://[::1]:9091/oauth/callback", false},
		{"ipv6 loopback bracketed", "", "[::1]", 9091, false, "http://[::1]:9091/oauth/callback", false},
		{"ipv6 loopback tls", "", "::1", 9091, true, "https://[::1]:9091/oauth/callback", false},
		{"localhost", "", "localhost", 9091, false, "http://localhost:9091/oauth/callback", false},
		{"public url", "https://panel.example/mcprig", "127.0.0.1", 9091, true, "https://panel.example/mcprig/oauth/callback", false},
		{"wildcard ipv4", "", "0.0.0.0", 9091, false, "", lan == ""},
		{"wildcard ipv6", "", "::", 9091, false, "", lan == ""},
	}
	if lan != "" {
		want := "http://" + net.JoinHostPort(lan, strconv.Itoa(9091)) + "/oauth/callback"
		cases[6].want = want
		cases[7].want = want
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CallbackURLFor(tc.publicURL, tc.host, tc.port, tc.useTLS)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ожидалась ошибка без LAN-адреса, получено %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CallbackURLFor: %v", err)
			}
			if got != tc.want {
				t.Fatalf("CallbackURL = %q, ожидалось %q", got, tc.want)
			}
		})
	}
}
