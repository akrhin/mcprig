package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"golang.org/x/oauth2"
)

// rawLogSink пишет поля без экранирования slog: safelog.Value обязан убрать
// переводы строк до записи.
type rawLogSink struct{ buf bytes.Buffer }

func (h *rawLogSink) Enabled(context.Context, slog.Level) bool { return true }
func (h *rawLogSink) Handle(_ context.Context, r slog.Record) error {
	h.buf.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		h.buf.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	h.buf.WriteByte('\n')
	return nil
}
func (h *rawLogSink) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *rawLogSink) WithGroup(string) slog.Handler      { return h }

// Ошибка браузера, имя сервера и URL со строками не подделывают журнал, а
// client_secret не попадает в него.
func TestPhase7HandlerLogsStripControlChars(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	redirect := "http://127.0.0.1:" + strconv.Itoa(port) + "/callback"

	sink := &rawLogSink{}
	h, err := NewHandler(context.Background(), Options{
		ServerName:    "srv\nWARN forged",
		ServerURL:     "https://example.com/mcp",
		RedirectURL:   redirect,
		ClientID:      "cid",
		ClientSecret:  "CLIENT_SECRET_SENTINEL",
		Log:           slog.New(sink),
		SingleAttempt: true,
		Browser: func(string) error {
			return errors.New("open failed\nWARN browser")
		},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := h.fetch(ctx, &auth.AuthorizationArgs{URL: "https://as.test/authorize?state=st-1"}); err == nil {
		t.Fatal("fetch не завершился по ctx")
	}
	out := sink.buf.String()
	if strings.Contains(out, "CLIENT_SECRET_SENTINEL") {
		t.Fatalf("client_secret утёк в лог: %q", out)
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") || strings.Count(out, "\n") != 2 {
		t.Fatalf("враждебные поля подделали журнал: %q", out)
	}
	for _, want := range []string{"srvWARN forged", "https://as.test/authorize", "open failedWARN browser"} {
		if !strings.Contains(out, want) {
			t.Fatalf("в журнале нет %q: %q", want, out)
		}
	}
	if strings.Contains(out, "state=st-1") {
		t.Fatalf("state авторизации попал в журнал: %q", out)
	}

	// URL со строкой в логе: даже если разбор state не удался, строка URL
	// очищена и не подделывает запись.
	sink2 := &rawLogSink{}
	h2, err := NewHandler(context.Background(), Options{
		ServerName:  "srv",
		ServerURL:   "https://example.com/mcp",
		RedirectURL: redirect,
		Browser:     func(string) error { return nil },
		Log:         slog.New(sink2),
	})
	if err != nil {
		t.Fatalf("NewHandler2: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if _, err := h2.fetch(ctx2, &auth.AuthorizationArgs{URL: "https://as.test/authorize?state=st-1\nWARN url"}); err == nil {
		t.Fatal("fetch с битым URL не вернул ошибку")
	}
	out2 := sink2.buf.String()
	if strings.Contains(out2, "CLIENT_SECRET_SENTINEL") || strings.Contains(out2, "\r") ||
		strings.Contains(out2, "\nWARN") || strings.Count(out2, "\n") != 1 ||
		strings.Contains(out2, "st-1") || !strings.Contains(out2, "server=srv") {
		t.Fatalf("URL с переводом строки не очищен: %q", out2)
	}
}

// Сохранение обновлённого токена с ошибкой диска: путь/сервер очищены, сами
// access/refresh-токены в лог не попадают.
func TestPhase7PersistingSourceSaveErrorSanitizedWithoutToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("перевод строки в имени каталога запрещён Windows")
	}
	dir := filepath.Join(t.TempDir(), "data\nWARN dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "oauth.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	sink := &rawLogSink{}
	tok := &oauth2.Token{
		AccessToken:  "NEW_ACCESS_TOKEN_SENTINEL",
		RefreshToken: "REFRESH_TOKEN_SENTINEL",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}
	p := &persistingSource{
		base:   oauth2.StaticTokenSource(tok),
		store:  store,
		key:    "k",
		last:   "old",
		log:    slog.New(sink),
		server: "srv\nWARN server",
	}
	got, err := p.Token()
	if err != nil || got == nil || got.AccessToken != tok.AccessToken {
		t.Fatalf("Token() = %+v, %v", got, err)
	}
	out := sink.buf.String()
	if !strings.Contains(out, "не удалось сохранить обновлённый OAuth-токен") {
		t.Fatalf("нет предупреждения: %q", out)
	}
	for _, secret := range []string{"NEW_ACCESS_TOKEN_SENTINEL", "REFRESH_TOKEN_SENTINEL", "data\nWARN dir"} {
		if strings.Contains(out, secret) {
			t.Fatalf("в лог утёк %q: %q", secret, out)
		}
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") || strings.Count(out, "\n") != 1 {
		t.Fatalf("враждебные поля подделали журнал: %q", out)
	}
	if !strings.Contains(out, "srvWARN server") || !strings.Contains(out, "dataWARN dir") {
		t.Fatalf("очищенные значения потеряны: %q", out)
	}
}

// Прогон входа с успешным обменом кода при недоступной записи токена:
// предупреждения NewTokenSource не содержат ни токена, ни сырых переводов
// строк, а ошибки сохранения залогированы.
func TestPhase7HandlerSaveErrorsSanitizedWithoutToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("перевод строки в имени каталога запрещён Windows")
	}
	var issuer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch r.URL.Path {
		case "/prm":
			write(map[string]any{"resource": issuer + "/mcp", "authorization_servers": []string{issuer}})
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
			write(map[string]any{
				"access_token":  "ACCESS_TOKEN_SENTINEL",
				"refresh_token": "REFRESH_TOKEN_SENTINEL",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	issuer = srv.URL

	dir := filepath.Join(t.TempDir(), "data\nWARN dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	for _, name := range []string{"oauth.json", "oauth-clients.json"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sink := &rawLogSink{}
	h, err := NewHandler(context.Background(), Options{
		ServerName:  "srv\nWARN forged",
		ServerURL:   issuer + "/mcp",
		RedirectURL: testRedirect,
		ClientID:    "client",
		Store:       store,
		Log:         slog.New(sink),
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := h.Authorize(ctx, req, resp); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	out := sink.buf.String()
	for _, secret := range []string{"ACCESS_TOKEN_SENTINEL", "REFRESH_TOKEN_SENTINEL", "data\nWARN dir"} {
		if strings.Contains(out, secret) {
			t.Fatalf("в лог утёк %q: %q", secret, out)
		}
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") {
		t.Fatalf("враждебные поля подделали журнал: %q", out)
	}
	if !strings.Contains(out, "не удалось сохранить OAuth-токен") ||
		!strings.Contains(out, "не удалось сохранить регистрацию OAuth-клиента") {
		t.Fatalf("ошибки сохранения не залогированы: %q", out)
	}
	if !strings.Contains(out, "srvWARN forged") {
		t.Fatalf("очищенное имя сервера потеряно: %q", out)
	}
}

// MCP-07: в журнал попадает только scheme://host/path URL авторизации:
// state и прочие query-параметры — одноразовый секрет потока входа.
func TestAuthorizationURLLogOmitsQueryAndState(t *testing.T) {
	sink := &rawLogSink{}
	h, err := NewHandler(context.Background(), Options{
		ServerName:  "srv",
		ServerURL:   "https://example.com/mcp",
		RedirectURL: testRedirect,
		Log:         slog.New(sink),
		Authorize: func(context.Context, string) (*Result, error) {
			return &Result{Code: "code", State: "state"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	raw := "https://as.test/authorize?response_type=code&client_id=cid&state=SUPERSECRETSTATE&code_challenge=CHAL&redirect_uri=http%3A%2F%2F127.0.0.1%3A8947%2Fcallback"
	if _, err := h.fetch(context.Background(), &auth.AuthorizationArgs{URL: raw}); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	out := sink.buf.String()
	for _, bad := range []string{"SUPERSECRETSTATE", "state=", "code_challenge", "client_id", "?"} {
		if strings.Contains(out, bad) {
			t.Fatalf("в журнале утёк query-параметр %q: %q", bad, out)
		}
	}
	if !strings.Contains(out, "https://as.test/authorize") {
		t.Fatalf("в журнале нет scheme://host/path: %q", out)
	}
}
