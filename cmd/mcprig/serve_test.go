package main

import (
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// N3: маркер /tool-out называет порт, который реально занят. Конфиг говорит
// 9661, а слушатель получил другой порт: побеждает слушатель, иначе маркер вёл
// бы на чужой порт. transport.port при этом остаётся прежним — по нему
// SIGHUP-перезагрузка сравнивает транспорт и не должна видеть ложную правку.
func TestServeTransportNamesBoundPort(t *testing.T) {
	cfg := &config.Config{Transport: &config.HTTPTransport{Host: "127.0.0.1", Port: 9661}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	bound := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if bound == 9661 {
		t.Skip("ядро выдало configured port — сценарий не воспроизводится")
	}

	base := serveTransport(cfg, "", bound)
	if want := "http://127.0.0.1:" + strconv.Itoa(bound); base != want {
		t.Fatalf("маркер назвал %q, ожидалось %q (configured 9661)", base, want)
	}
	if strings.Contains(base, ":9661") {
		t.Fatalf("маркер назвал configured порт: %q", base)
	}
	if cfg.Transport.Port != 9661 {
		t.Fatalf("Transport.Port изменён на %d: перезагрузка увидит ложную правку транспорта", cfg.Transport.Port)
	}
}

// Публичный адрес панели старше: база остаётся его, связанный порт в неё не
// подмешивается.
func TestServeTransportKeepsPublicBase(t *testing.T) {
	cfg := &config.Config{Transport: &config.HTTPTransport{
		Host:        "127.0.0.1",
		Port:        9661,
		ToolOutBase: "https://mcp.example.com",
	}}
	if got := serveTransport(cfg, "127.0.0.2:9661", 9662); got != "https://mcp.example.com" {
		t.Fatalf("публичная база подменена: %q", got)
	}
}

// -addr старше transport.host так же, как старше transport.port: маркер
// обязан назвать хост, который реально занят, — иначе клиент пойдёт на чужой.
func TestServeTransportAddrHostWins(t *testing.T) {
	cfg := &config.Config{Transport: &config.HTTPTransport{Host: "127.0.0.1", Port: 9661}}

	base := serveTransport(cfg, "127.0.0.2:9661", 9662)
	if want := "http://127.0.0.2:9662"; base != want {
		t.Fatalf("маркер назвал %q, ожидалось %q", base, want)
	}
	// Скобки IPv6 снимает SplitHostPort и возвращает JoinHostPort.
	if got, want := serveTransport(cfg, "[::1]:9661", 9662), "http://[::1]:9662"; got != want {
		t.Fatalf("маркер назвал %q, ожидалось %q", got, want)
	}
}

// -addr без хоста (":8080") — wildcard: клиенту не обещан никакой хост, база
// пуста, маркер берёт Host запроса.
func TestServeTransportAddrWithoutHostLeavesBaseEmpty(t *testing.T) {
	cfg := &config.Config{Transport: &config.HTTPTransport{Host: "127.0.0.1", Port: 9661}}
	for _, addr := range []string{":8080", "0.0.0.0:8080", "[::]:8080"} {
		if got := serveTransport(cfg, addr, 9662); got != "" {
			t.Fatalf("addr %q дал базу %q, ожидалась пустая", addr, got)
		}
	}
}

// Wildcard или пустой configured host клиенту ничего не обещает: база пуста,
// маркер возьмёт Host запроса — с тем же фактическим портом из guard.
func TestServeTransportWildcardHostLeavesBaseEmpty(t *testing.T) {
	for _, host := range []string{"", "0.0.0.0", "::", "::0", "[::]"} {
		cfg := &config.Config{Transport: &config.HTTPTransport{Host: host, Port: 9661}}
		if got := serveTransport(cfg, "", 9662); got != "" {
			t.Fatalf("host %q дал базу %q, ожидалась пустая", host, got)
		}
	}
}
