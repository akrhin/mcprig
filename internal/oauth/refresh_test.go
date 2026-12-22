package oauth

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// Молчащий token endpoint не держит обновление сохранённого токена вечно:
// клиент, переданный источнику, обязан иметь таймаут. Без него refresh уходит
// в http.DefaultClient и висит до конца процесса — тест упирается в свой
// предел и падает.
func TestSavedTokenRefreshHasTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release // ответа нет, пока тест не отпустит запрос
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	old := refreshClient
	refreshClient = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() { refreshClient = old })

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const key = "refresh"
	tok := &oauth2.Token{
		AccessToken:  "old",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(-time.Minute),
	}
	if err := store.Save(key, tok); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveClient(key, ClientInfo{ClientID: "client", TokenURL: srv.URL}); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	src := savedTokenSource(store, key, tok, log, "srv")
	done := make(chan error, 1)
	go func() {
		_, err := src.Token()
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("молчащий token endpoint обновил токен без ошибки")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Token() висит: у клиента обновления нет таймаута")
	}
}

// Интерактивный вход идёт через тот же ограниченный клиент, что и обновление
// сохранённого токена: молчащий token endpoint обязан вернуть ошибку по
// таймауту, а не держать Authorize до ответа сервера.
func TestInteractiveTokenExchangeHasTimeout(t *testing.T) {
	old := refreshClient
	refreshClient = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() { refreshClient = old })

	var issuer string
	slow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch r.URL.Path {
		case "/prm":
			write(map[string]any{
				"resource":              issuer + "/mcp",
				"authorization_servers": []string{issuer},
			})
		case "/.well-known/oauth-authorization-server":
			write(map[string]any{
				"issuer":                                issuer,
				"authorization_endpoint":                issuer + "/authorize",
				"token_endpoint":                        issuer + "/token",
				"jwks_uri":                              issuer + "/jwks",
				"response_types_supported":              []string{"code"},
				"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported":      []string{"S256"},
				"token_endpoint_auth_methods_supported": []string{"client_secret_post"},
			})
		case "/token":
			<-slow // ответа нет, пока тест не отпустит запрос
			http.Error(w, "slow", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		close(slow)
		srv.Close()
	})
	issuer = srv.URL

	h, err := NewHandler(context.Background(), Options{
		ServerName:  testServer,
		ServerURL:   issuer + "/mcp",
		RedirectURL: testRedirect,
		ClientID:    "client",
		Authorize: func(_ context.Context, raw string) (*Result, error) {
			return &Result{Code: "code", State: stateFromURL(raw)}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, issuer+"/mcp", nil)
	resp := &http.Response{
		StatusCode: http.StatusUnauthorized,
		Header: http.Header{
			"Www-Authenticate": []string{`Bearer resource_metadata="` + issuer + `/prm"`},
		},
		Body: io.NopCloser(strings.NewReader("")),
	}

	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- h.Authorize(context.Background(), req, resp) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("молчащий token endpoint обменял код без ошибки")
		}
		if !strings.Contains(err.Error(), "context deadline exceeded") && !strings.Contains(err.Error(), "Client.Timeout") {
			t.Fatalf("ошибка не по таймауту клиента: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Authorize висит: у клиента интерактивного входа нет таймаута")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("обмен кода занял %v при таймауте клиента 100 ms", d)
	}
}

// MCP-04: клиент обновления токена не ходит по редиректам на чужой хост и не
// понижает https до http — иначе Authorization/refresh_token уходят чужому.
func TestRefreshClientBlocksUnsafeRedirects(t *testing.T) {
	otherHit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/token", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/token", strings.NewReader("grant_type=refresh_token"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := refreshClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("307 на другой хост выполнен")
	}
	if otherHit {
		t.Fatal("запрос с refresh-токеном ушёл чужому хосту")
	}
	if refreshClient.CheckRedirect == nil {
		t.Fatal("у refreshClient нет CheckRedirect")
	}
	dst, _ := http.NewRequest(http.MethodPost, "http://as.example/token", nil)
	via := []*http.Request{{URL: mustURL(t, "https://as.example/token")}}
	if err := refreshClient.CheckRedirect(dst, via); err == nil {
		t.Fatal("понижение https→http разрешено")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
