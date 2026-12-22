package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/oauth"
)

// authFakeAS — минимальный authorization server и защищённый MCP-эндпоинт на
// loopback httptest-сервере: discovery, DCR, PKCE, обмен кода, bearer-проверка.
type authFakeAS struct {
	t          *testing.T
	srv        *httptest.Server
	base       string
	mcpURL     string
	mcpHandler http.Handler

	mu          sync.Mutex
	code        string
	challenge   string
	redirectURI string
	access      string
	n           int
}

func newAuthFakeAS(t *testing.T) *authFakeAS {
	t.Helper()
	f := &authFakeAS{t: t}
	f.mcpHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0.1"}, nil)
	}, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource", f.handlePRM)
	mux.HandleFunc("/.well-known/oauth-authorization-server", f.handleASMeta)
	mux.HandleFunc("/register", f.handleRegister)
	mux.HandleFunc("/authorize", f.handleAuthorize)
	mux.HandleFunc("/token", f.handleToken)
	mux.HandleFunc("/mcp", f.handleMCP)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.base = f.srv.URL
	f.mcpURL = f.srv.URL + "/mcp"
	return f
}

func (f *authFakeAS) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		f.t.Errorf("ответ сервера авторизации: %v", err)
	}
}

func (f *authFakeAS) handlePRM(w http.ResponseWriter, _ *http.Request) {
	f.writeJSON(w, http.StatusOK, map[string]any{
		"resource":              f.mcpURL,
		"authorization_servers": []string{f.base},
		"scopes_supported":      []string{"mcp"},
	})
}

func (f *authFakeAS) handleASMeta(w http.ResponseWriter, _ *http.Request) {
	f.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                           f.base,
		"authorization_endpoint":           f.base + "/authorize",
		"token_endpoint":                   f.base + "/token",
		"registration_endpoint":            f.base + "/register",
		"scopes_supported":                 []string{"mcp"},
		"code_challenge_methods_supported": []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
		"token_endpoint_auth_methods_supported":          []string{"none"},
	})
}

func (f *authFakeAS) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var meta struct {
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(r.Body).Decode(&meta); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	if len(meta.RedirectURIs) > 0 {
		f.redirectURI = meta.RedirectURIs[0]
	}
	redirects := append([]string(nil), meta.RedirectURIs...)
	f.mu.Unlock()
	f.writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  "test-client",
		"redirect_uris":              redirects,
		"token_endpoint_auth_method": "none",
	})
}

func (f *authFakeAS) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	registered := f.redirectURI
	f.mu.Unlock()
	redirect := q.Get("redirect_uri")
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" ||
		q.Get("state") == "" || redirect == "" || (registered != "" && redirect != registered) {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.n++
	f.code = fmt.Sprintf("code-%d", f.n)
	f.challenge = q.Get("code_challenge")
	code := f.code
	f.mu.Unlock()
	target, err := url.Parse(redirect)
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	vals := target.Query()
	vals.Set("code", code)
	vals.Set("state", q.Get("state"))
	vals.Set("iss", f.base)
	target.RawQuery = vals.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (f *authFakeAS) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		f.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	f.mu.Lock()
	code, challenge := f.code, f.challenge
	f.code, f.challenge = "", ""
	f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	verifier := r.PostForm.Get("code_verifier")
	if code == "" || r.PostForm.Get("code") != code || verifier == "" ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
		f.writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":             "invalid_grant",
			"error_description": "code или code_verifier не совпали",
		})
		return
	}
	f.mu.Lock()
	f.access = "access-token"
	access := f.access
	f.mu.Unlock()
	f.writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"refresh_token": "refresh-token",
		"token_type":    "Bearer",
		"expires_in":    3600,
	})
}

func (f *authFakeAS) handleMCP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	valid := f.access != "" && strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") == f.access
	f.mu.Unlock()
	if !valid {
		w.Header().Set("WWW-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata=%q`, f.base+"/.well-known/oauth-protected-resource"))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mcpHandler.ServeHTTP(w, r)
}

func authFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func authWithShowURL(t *testing.T, fn func(string) error) {
	t.Helper()
	old := authShowURL
	authShowURL = fn
	t.Cleanup(func() { authShowURL = old })
}

func authSetConfig(t *testing.T, data, setID, serverURL string) {
	t.Helper()
	port := authFreePort(t)
	body := fmt.Sprintf(`{"oauth":{"callbackPort":%d},"servers":[{"name":"fake","transport":"http","url":%q}]}`,
		port, serverURL)
	writeSet(t, data, setID, body)
}

func TestHumanWait(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0 с"},
		{45 * time.Second, "45 с"},
		{90 * time.Second, "1 мин"},
		{6 * time.Minute, "6 мин"},
	}
	for _, c := range cases {
		if got := humanWait(c.d); got != c.want {
			t.Errorf("humanWait(%v) = %q, хотим %q", c.d, got, c.want)
		}
	}
}

func TestRunAuthSuccessWritesToken(t *testing.T) {
	data := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", data)
	f := newAuthFakeAS(t)
	authSetConfig(t, data, "main", f.mcpURL)

	var browsed atomic.Bool
	authWithShowURL(t, func(raw string) error {
		browsed.Store(true)
		resp, err := http.Get(raw)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("приёмник: %s", resp.Status)
		}
		return nil
	})

	if err := runAuth([]string{"-set", "main", "-timeout", "10s", "fake"}); err != nil {
		t.Fatalf("runAuth: %v", err)
	}
	if !browsed.Load() {
		t.Fatal("ссылка входа не показана")
	}
	dir := filepath.Join(data, "sets", "main")
	if _, err := os.Stat(filepath.Join(dir, "oauth.json")); err != nil {
		t.Fatalf("oauth.json не записан: %v", err)
	}
	store, err := oauth.OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if _, ok := store.Load(oauth.Key("fake", f.mcpURL)); !ok {
		t.Fatal("токен не сохранён в oauth.json")
	}
}

func TestRunAuthTimeoutReportsUnusedLink(t *testing.T) {
	data := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", data)
	f := newAuthFakeAS(t)
	authSetConfig(t, data, "main", f.mcpURL)

	var hooked atomic.Bool
	authWithShowURL(t, func(string) error {
		hooked.Store(true)
		return nil
	})

	err := runAuth([]string{"-set", "main", "-timeout", "400ms", "fake"})
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута ожидания входа")
	}
	if !hooked.Load() {
		t.Fatalf("до ожидания ссылки не дошло: %v", err)
	}
	if !strings.Contains(err.Error(), "ссылка не использована") || !strings.Contains(err.Error(), "токен не сохранён") {
		t.Fatalf("другой текст отказа: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(data, "sets", "main", "oauth.json")); !os.IsNotExist(statErr) {
		t.Fatalf("oauth.json не должен появиться после таймаута: %v", statErr)
	}
}

func TestRunAuthCancelStopsWaiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Interrupt не поддержан на платформе")
	}
	data := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", data)
	f := newAuthFakeAS(t)
	authSetConfig(t, data, "main", f.mcpURL)

	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Skipf("os.Interrupt не поддержан на платформе: %v", err)
	}
	var sigErr error
	authWithShowURL(t, func(string) error {
		sigErr = proc.Signal(os.Interrupt)
		return sigErr
	})

	start := time.Now()
	err = runAuth([]string{"-set", "main", "-timeout", "10s", "fake"})
	if sigErr != nil {
		t.Skipf("os.Interrupt не поддержан на платформе: %v", sigErr)
	}
	if err == nil {
		t.Fatal("ожидалась ошибка отмены ожидания входа")
	}
	if !strings.Contains(err.Error(), "ссылка не использована") {
		t.Fatalf("другой текст отказа: %v", err)
	}
	// Отмена сигналом срабатывает сразу, а не по 10-секундному таймауту.
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("отмена не прервала ожидание: %v", elapsed)
	}
}

func TestRunAuthErrors(t *testing.T) {
	data := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", data)
	authSetConfig(t, data, "main", "http://127.0.0.1:1/mcp")

	if err := runAuth([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: err = %v, хотим flag.ErrHelp", err)
	}
	if err := runAuth([]string{"-nope"}); err == nil {
		t.Error("неизвестный флаг принят")
	}
	if err := runAuth([]string{"-set", "main"}); err == nil || !strings.Contains(err.Error(), "нужно имя сервера") {
		t.Errorf("без имени сервера: %v", err)
	}
	if err := runAuth([]string{"-set", "main", "-timeout", "2s", "missing"}); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Errorf("неизвестный сервер: %v", err)
	}
}

func TestRunAuthConnectErrorIsWrapped(t *testing.T) {
	data := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", data)
	port := authFreePort(t)
	authSetConfig(t, data, "dead", fmt.Sprintf("http://127.0.0.1:%d/mcp", port))

	err := runAuth([]string{"-set", "dead", "-timeout", "2s", "fake"})
	if err == nil {
		t.Fatal("ожидалась ошибка подключения к закрытому порту")
	}
	if !strings.Contains(err.Error(), "авторизация fake") {
		t.Fatalf("ошибка не обёрнута именем сервера: %v", err)
	}
	if strings.Contains(err.Error(), "ссылка не использована") {
		t.Fatalf("ошибка подключения выдана за таймаут ожидания ссылки: %v", err)
	}
}
