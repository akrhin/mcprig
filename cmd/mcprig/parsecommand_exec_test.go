package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// isolateParseCommandEnv уводит конфиг/состояние/секреты от пользовательского
// хоста: исполняющие кейсы не должны ни читать ~/.config, ни поднимать порты
// из пользовательского окружения.
func isolateParseCommandEnv(t *testing.T) {
	t.Helper()
	isolateConfigDir(t)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "MCPRIG_") || strings.HasPrefix(name, "BAO_") ||
			strings.HasPrefix(name, "OPENBAO_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

// Каждая ветка parseCommand исполняет свою closure, а не только возвращает
// ненулевой run: ошибки/вывод приходят из run*Config, без сетевых стендов,
// кроме двух локальных httptest-панелей.
func TestParseCommandClosuresExecute(t *testing.T) {
	isolateParseCommandEnv(t)
	t.Setenv("MCPRIG_TOKEN", "")

	statusSrv := httptest.NewServer(fakeStatusPanel(t))
	defer statusSrv.Close()
	logsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"logs": []string{"old-1", "old-2"}})
	}))
	defer logsSrv.Close()

	missing := filepath.Join(t.TempDir(), "missing-servers.json")
	t.Setenv("MCPRIG_TLS_CERT", filepath.Join(t.TempDir(), "cert.pem"))

	cases := []struct {
		name       string
		args       []string
		wantUsage  bool
		wantWarm   bool
		wantErrSub string
		wantOut    []string
		checkOut   func(*testing.T, string)
	}{
		{name: "bare serve missing config", args: nil, wantErrSub: "servers.json"},
		{name: "flag-only version", args: []string{"-version"}, wantOut: []string{version}},
		{name: "serve version", args: []string{"serve", "--version"}, wantOut: []string{version}},
		{name: "stdio missing config", args: []string{"stdio", "--config", missing}, wantErrSub: "missing-servers.json"},
		{name: "auth no server", args: []string{"auth"}, wantUsage: true},
		{name: "approve no target", args: []string{"approve"}, wantUsage: true},
		{
			name: "init codex config", args: []string{"init", "--client", "codex", "--config", "/tmp/servers.json"},
			wantOut: []string{"[mcp_servers.mcprig-demo]"},
		},
		{
			name: "doctor json missing config", args: []string{"doctor", "--config", missing, "--json"},
			checkOut: func(t *testing.T, out string) {
				var rep doctorReport
				if err := json.Unmarshal([]byte(out), &rep); err != nil {
					t.Fatalf("doctor: не JSON: %v (%q)", err, out)
				}
			},
		},
		{
			name: "warm no token", args: []string{"warm", "--url", "http://127.0.0.1:1/mcp", "--set", "nosuch"},
			wantWarm: true, wantOut: []string{"нет токена набора"},
		},
		{
			name: "status json", args: []string{"status", "--panel", statusSrv.URL, "--json"},
			checkOut: func(t *testing.T, out string) {
				var rep statusReport
				if err := json.Unmarshal([]byte(out), &rep); err != nil {
					t.Fatalf("status: не JSON: %v (%q)", err, out)
				}
				if rep.Health != "ok" || len(rep.Sets) != 2 {
					t.Fatalf("status report: %+v", rep)
				}
			},
		},
		{
			name: "logs tail", args: []string{"logs", "--panel", logsSrv.URL, "--set", "main"},
			wantOut: []string{"old-1\nold-2\n"},
		},
		{
			name: "panel tls validation", args: []string{"panel"},
			wantErrSub: "TLS панели требует и cert, и key",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd, err := parseCommand(c.args)
			if err != nil {
				t.Fatalf("parseCommand: %v", err)
			}
			var runErr error
			out := captureStdout(t, func() { runErr = cmd.run() })

			if c.wantUsage {
				var ue *usageError
				if !errors.As(runErr, &ue) {
					t.Fatalf("err = %v, ждали usageError", runErr)
				}
				return
			}
			switch {
			case c.wantWarm:
				if !errors.Is(runErr, errWarmProblems) {
					t.Fatalf("err = %v, ждали errWarmProblems (out=%q)", runErr, out)
				}
			case c.wantErrSub != "":
				if runErr == nil || !strings.Contains(runErr.Error(), c.wantErrSub) {
					t.Fatalf("err = %v, ждали содержащий %q", runErr, c.wantErrSub)
				}
			case errors.Is(runErr, errDoctorProblems):
				// doctor печатает отчёт и возвращает проблемный код — это
				// тоже исполнение closure; JSON-проверка ниже убедится в отчёте.
			case runErr != nil:
				t.Fatalf("run: %v (out=%q)", runErr, out)
			}
			if len(c.wantOut) > 0 && c.name != "logs tail" {
				for _, want := range c.wantOut {
					if !strings.Contains(out, want) {
						t.Fatalf("вывод не содержит %q: %q", want, out)
					}
				}
			}
			if c.name == "logs tail" && out != "old-1\nold-2\n" {
				t.Fatalf("вывод logs: %q", out)
			}
			if c.checkOut != nil {
				c.checkOut(t, out)
			}
		})
	}
}

// Subprocess-кейсы закрывают реальные режимы запуска: stdio завершается по EOF
// на пустом конфиге, serve и panel поднимаются на свободных портах, отвечают
// и штатно выходят по SIGTERM; дочерние процессы и порты не остаются.
func TestParseCommandSubprocessServeStdioPanel(t *testing.T) {
	requirePOSIX(t, "SIGTERM не доставляется на Windows")

	bin := filepath.Join(t.TempDir(), "mcprig")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}

	env := func(extra ...string) []string {
		var base []string
		for _, kv := range os.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			switch {
			case strings.HasPrefix(name, "MCPRIG_"), strings.HasPrefix(name, "XDG_"),
				strings.HasPrefix(name, "BAO_"), strings.HasPrefix(name, "OPENBAO_"),
				name == "HOME":
				continue
			}
			base = append(base, kv)
		}
		home := t.TempDir()
		base = append(base,
			"HOME="+home,
			"XDG_CONFIG_HOME="+t.TempDir(),
			"XDG_STATE_HOME="+t.TempDir(),
			"MCPRIG_DATA_DIR="+t.TempDir(),
		)
		return append(base, extra...)
	}

	freePort := func(t *testing.T) int {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		return port
	}

	start := func(t *testing.T, name string, args []string, e []string) (*exec.Cmd, *bytes.Buffer, <-chan error) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = e
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("%s: запуск: %v", name, err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			select {
			case err := <-done:
				_ = err
			default:
			}
		})
		return cmd, &stderr, done
	}
	wait := func(t *testing.T, name string, cmd *exec.Cmd, done <-chan error, stderr *bytes.Buffer) {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: выход: %v\nstderr: %s", name, err, stderr.String())
			}
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("%s: не завершился за 10s\nstderr: %s", name, stderr.String())
		}
	}
	waitTCP := func(t *testing.T, name string, port int, cmd *exec.Cmd, stderr *bytes.Buffer) {
		t.Helper()
		addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
		deadline := time.Now().Add(10 * time.Second)
		for {
			conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				return
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatalf("%s: порт %s не открылся\nstderr: %s", name, addr, stderr.String())
			}
			time.Sleep(25 * time.Millisecond)
		}
	}

	t.Run("stdio", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "servers.json")
		if err := os.WriteFile(cfg, []byte(`{"servers":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "stdio", "--config", cfg)
		cmd.Env = env()
		cmd.Stdin = strings.NewReader("")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("stdio: %v\nstderr: %s", err, stderr.String())
		}
	})

	t.Run("serve", func(t *testing.T) {
		port := freePort(t)
		cfg := filepath.Join(t.TempDir(), "servers.json")
		body := `{"servers":[],"transport":{"type":"http","port":` + fmt.Sprint(port) + `,"allowAnonymous":true}}`
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd, stderr, done := start(t, "serve", []string{"serve", "--config", cfg}, env())
		waitTCP(t, "serve", port, cmd, stderr)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("serve SIGTERM: %v", err)
		}
		wait(t, "serve", cmd, done, stderr)
		if !strings.Contains(stderr.String(), "прокси слушает") {
			t.Fatalf("serve не записал строку запуска: %s", stderr.String())
		}
	})

	t.Run("panel", func(t *testing.T) {
		port := freePort(t)
		cmd, stderr, done := start(t, "panel", []string{"panel"}, env(
			"MCPRIG_AUTH=off",
			"MCPRIG_PORT="+fmt.Sprint(port),
		))
		url := "http://127.0.0.1:" + fmt.Sprint(port) + "/healthz"
		client := &http.Client{Timeout: 500 * time.Millisecond}
		deadline := time.Now().Add(10 * time.Second)
		for {
			resp, err := client.Get(url)
			if err == nil {
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK && strings.Contains(string(body), `"status":"ok"`) {
					break
				}
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				t.Fatalf("panel: /healthz не ответил\nstderr: %s", stderr.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("panel SIGTERM: %v", err)
		}
		wait(t, "panel", cmd, done, stderr)
		if !strings.Contains(stderr.String(), "менеджер запущен") {
			t.Fatalf("panel не записал строку запуска: %s", stderr.String())
		}
	})
}
