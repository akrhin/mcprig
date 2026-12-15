package manager

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeSelfSignedCert(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "mcprig-test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	dir := t.TempDir()
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("cert: %v", err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("key: %v", err)
	}
	return certFile, keyFile
}

func newTLSManager(t *testing.T, publicURL string) *Manager {
	t.Helper()
	certFile, keyFile := writeSelfSignedCert(t)
	m, err := New(Options{
		DataDir:   t.TempDir(),
		Host:      "192.168.1.92",
		Port:      9088,
		PublicURL: publicURL,
		TLSCert:   certFile,
		TLSKey:    keyFile,
		CLIPath:   fakeBin,
		Auth:      AuthOptions{Off: true, AllowedHosts: []string{"192.168.1.92"}},
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	return m
}

func TestCallbackURLTLSPanelWithoutPublicURL(t *testing.T) {
	m := newTLSManager(t, "")
	if m.tls == nil {
		t.Fatal("ожидался загруженный TLS")
	}
	got, err := m.callbackURL()
	if err != nil {
		t.Fatalf("callbackURL: %v", err)
	}
	if want := "https://192.168.1.92:9088/oauth/callback"; got != want {
		t.Fatalf("получено %q, ожидалось %q", got, want)
	}

	// Полный путь authorize: redirect_uri уходит провайдеру со схемой https.
	var as *httptest.Server
	as = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+as.URL+`/.well-known/oauth-protected-resource"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              as.URL + "/mcp",
				"authorization_servers": []string{as.URL},
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           as.URL,
				"authorization_endpoint":           as.URL + "/authorize",
				"token_endpoint":                   as.URL + "/token",
				"registration_endpoint":            as.URL + "/register",
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/register":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"client_id":"c1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer as.Close()

	if _, err := m.store.AddServer(json.RawMessage(`{"name":"remote","transport":"http","url":"` + as.URL + `/mcp","enabled":true}`)); err != nil {
		t.Fatalf("AddServer: %v", err)
	}
	if _, err := m.store.AddSet(json.RawMessage(`{"id":"s1","name":"s1","servers":["remote"]}`)); err != nil {
		t.Fatalf("AddSet: %v", err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/sets/s1/servers/remote/authorize", nil)
	req.Host = "192.168.1.92:9088"
	m.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("authorize: код %d, ожидался 202: %s", w.Code, w.Body.String())
	}

	// waitAuthorization не имеет тестового хука (oauth.go вне scope для правок
	// под тест), поэтому ждём тикером с запасом по времени и отменой теста.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		if u := m.flowView(authKey("s1", "remote")).URL; u != "" {
			parsed, err := url.Parse(u)
			if err != nil {
				t.Fatalf("auth URL: %v", err)
			}
			if got := parsed.Query().Get("redirect_uri"); got != "https://192.168.1.92:9088/oauth/callback" {
				t.Fatalf("redirect_uri = %q, ожидался https://192.168.1.92:9088/oauth/callback", got)
			}
			return
		}
		select {
		case <-ticker.C:
		case <-timeout.C:
			t.Fatalf("ссылка входа не появилась: %+v", m.flowView(authKey("s1", "remote")))
		case <-t.Context().Done():
			t.Fatalf("тест отменён: %v", t.Context().Err())
		}
	}
}

func TestCallbackURLForTLSFlag(t *testing.T) {
	got, err := CallbackURLFor("", "192.168.1.92", 9088, true)
	if err != nil {
		t.Fatalf("CallbackURLFor: %v", err)
	}
	if want := "https://192.168.1.92:9088/oauth/callback"; got != want {
		t.Fatalf("получено %q, ожидалось %q", got, want)
	}
}

func TestCallbackURLTLSPanelPublicURLWins(t *testing.T) {
	m := newTLSManager(t, "https://panel.example/mcprig")
	got, err := m.callbackURL()
	if err != nil {
		t.Fatalf("callbackURL: %v", err)
	}
	if want := "https://panel.example/mcprig/oauth/callback"; got != want {
		t.Fatalf("PUBLIC_URL должен остаться источником: получено %q, ожидалось %q", got, want)
	}
}

func TestCallbackURLPlainPanelWithoutPublicURL(t *testing.T) {
	m, err := New(Options{
		DataDir: t.TempDir(),
		Host:    "192.168.1.92",
		Port:    9088,
		Auth:    AuthOptions{Off: true},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	got, err := m.callbackURL()
	if err != nil {
		t.Fatalf("callbackURL: %v", err)
	}
	if want := "http://192.168.1.92:9088/oauth/callback"; got != want {
		t.Fatalf("без TLS схема должна остаться http: получено %q, ожидалось %q", got, want)
	}
}
