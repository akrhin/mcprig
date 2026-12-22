package main

import (
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// MCP-06: профилировщик не должен слушать не-loopback адрес из MCPRIG_PPROF.
func TestStartPprofRefusesNonLoopback(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()
	addr := "0.0.0.0:" + strconv.Itoa(port)
	t.Setenv("MCPRIG_PPROF", addr)
	startPprof()
	deadline := time.Now().Add(75 * time.Millisecond)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			t.Fatalf("pprof слушает не-loopback адрес %s", addr)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartPprofServesLoopback(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	t.Setenv("MCPRIG_PPROF", "127.0.0.1:"+strconv.Itoa(port))
	startPprof()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/debug/pprof/")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pprof не ответил на loopback %s", base)
}
