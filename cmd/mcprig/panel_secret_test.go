package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeSecretFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func useStdin(t *testing.T, content string) {
	t.Helper()
	path := writeSecretFile(t, t.TempDir(), "stdin", content)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		_ = f.Close()
	})
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	_ = w.Close()
	os.Stderr = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	return string(out)
}

type panelProbeState struct {
	mu            sync.Mutex
	loginPassword string
	headerSecret  string
}

// panelProbe — тестовый сервер панели, запоминающий вход и заголовки.
func panelProbe(t *testing.T, st *panelProbeState) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			User     string `json:"user"`
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		st.mu.Lock()
		st.loginPassword = body.Password
		st.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "oc_session", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.headerSecret = r.Header.Get("x-mcp-proxy-secret")
		st.mu.Unlock()
		_, _ = w.Write([]byte(`{"sets":[]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// PANEL-03: --password-file/--secret-file читают секреты из файлов, а не argv.
func TestPanelCredsFromFiles(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "")
	t.Setenv("MCPRIG_PROXY_SECRET", "")
	dir := t.TempDir()
	pwFile := writeSecretFile(t, dir, "pw", "pw-file\n")
	secFile := writeSecretFile(t, dir, "secret", "s3-file\n")
	var st panelProbeState
	srv := panelProbe(t, &st)
	var runErr error
	captureStdout(t, func() {
		runErr = runStatus([]string{
			"--panel", srv.URL,
			"--password-file", pwFile, "--secret-file", secFile, "--user", "alice",
		})
	})
	if runErr != nil {
		t.Fatalf("status с файлами секретов: %v", runErr)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loginPassword != "pw-file" {
		t.Fatalf("пароль из файла не дошёл до входа: %q", st.loginPassword)
	}
	if st.headerSecret != "s3-file" {
		t.Fatalf("секрет из файла не дошёл до заголовка: %q", st.headerSecret)
	}
}

// PANEL-03: значение "-" в --password-file/--secret-file читает stdin.
func TestPanelCredsFromStdin(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "")
	t.Setenv("MCPRIG_PROXY_SECRET", "")
	t.Run("password", func(t *testing.T) {
		useStdin(t, "pw-stdin\n")
		var st panelProbeState
		srv := panelProbe(t, &st)
		var runErr error
		captureStdout(t, func() {
			runErr = runStatus([]string{"--panel", srv.URL, "--password-file", "-"})
		})
		if runErr != nil {
			t.Fatalf("status с --password-file -: %v", runErr)
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.loginPassword != "pw-stdin" {
			t.Fatalf("пароль из stdin не дошёл до входа: %q", st.loginPassword)
		}
	})
	t.Run("secret", func(t *testing.T) {
		useStdin(t, "s-stdin\n")
		var st panelProbeState
		srv := panelProbe(t, &st)
		var runErr error
		captureStdout(t, func() {
			runErr = runStatus([]string{"--panel", srv.URL, "--secret-file", "-"})
		})
		if runErr != nil {
			t.Fatalf("status с --secret-file -: %v", runErr)
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.headerSecret != "s-stdin" {
			t.Fatalf("секрет из stdin не дошёл до заголовка: %q", st.headerSecret)
		}
	})
}

// PANEL-03: старые --password/--secret работают, но предупреждают в stderr.
func TestPanelOldSecretFlagsWarn(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "")
	t.Setenv("MCPRIG_PROXY_SECRET", "")
	var st panelProbeState
	srv := panelProbe(t, &st)
	var runErr error
	stderr := captureStderr(t, func() {
		captureStdout(t, func() {
			runErr = runStatus([]string{"--panel", srv.URL, "--password", "pw", "--secret", "s3"})
		})
	})
	if runErr != nil {
		t.Fatalf("старые флаги сломались: %v", runErr)
	}
	for _, want := range []string{"--password-file", "--secret-file"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("нет предупреждения про %s: %q", want, stderr)
		}
	}
}

// PANEL-03: явный пустой файл не должен молча подменяться env-секретом.
func TestPanelEmptySecretFileDoesNotFallBackToEnv(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "env-pw")
	t.Setenv("MCPRIG_PROXY_SECRET", "env-secret")
	dir := t.TempDir()
	pwFile := writeSecretFile(t, dir, "pw", "\n")
	secFile := writeSecretFile(t, dir, "secret", "")
	var st panelProbeState
	srv := panelProbe(t, &st)
	var runErr error
	captureStdout(t, func() {
		runErr = runStatus([]string{
			"--panel", srv.URL,
			"--password-file", pwFile, "--secret-file", secFile,
		})
	})
	if runErr != nil {
		t.Fatalf("status с пустыми файлами: %v", runErr)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loginPassword != "" || st.headerSecret != "" {
		t.Fatalf("пустые файлы подменились env: password=%q secret=%q", st.loginPassword, st.headerSecret)
	}
}

// PANEL-03: явный секрет в argv и файл вместе — ошибка использования.
func TestPanelCredsFlagAndFileConflict(t *testing.T) {
	path := writeSecretFile(t, t.TempDir(), "pw", "x\n")
	cases := [][]string{
		{"--panel", "http://127.0.0.1:1", "--password", "x", "--password-file", path},
		{"--panel", "http://127.0.0.1:1", "--secret", "x", "--secret-file", path},
	}
	for _, args := range cases {
		err := runStatus(args)
		var usage *usageError
		if !errors.As(err, &usage) {
			t.Fatalf("runStatus(%v) = %v, ждали usageError", args, err)
		}
	}
}
