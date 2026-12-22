package oauth

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"golang.org/x/oauth2"
)

const (
	testServer   = "fs"
	testServerUL = "https://example.com/mcp"
	testRedirect = "http://127.0.0.1:8947/callback"
)

func TestNewHandlerWithoutSavedToken(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(context.Background(), Options{
		ServerName:  testServer,
		ServerURL:   testServerUL,
		RedirectURL: testRedirect,
		Store:       store,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts, err := h.TokenSource(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ts != nil {
		t.Fatal("без сохранённого токена TokenSource должен быть nil")
	}
}

func TestNewHandlerWithSavedToken(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved := &oauth2.Token{AccessToken: "saved-access", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}
	if err := store.Save(Key(testServer, testServerUL), saved); err != nil {
		t.Fatal(err)
	}

	h, err := NewHandler(context.Background(), Options{
		ServerName:  testServer,
		ServerURL:   testServerUL,
		RedirectURL: testRedirect,
		Store:       store,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts, err := h.TokenSource(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ts == nil {
		t.Fatal("с сохранённым токеном TokenSource не должен быть nil")
	}
	tok, err := ts.Token()
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok.AccessToken != saved.AccessToken {
		t.Fatalf("AccessToken = %q, want %q", tok.AccessToken, saved.AccessToken)
	}
}

func TestNewHandlerPreregisteredClient(t *testing.T) {
	if _, err := NewHandler(context.Background(), Options{
		ServerName:   testServer,
		ServerURL:    testServerUL,
		RedirectURL:  testRedirect,
		ClientID:     "client-id",
		ClientSecret: "client-secret",
	}); err != nil {
		t.Fatalf("NewHandler с предрегистрацией: %v", err)
	}
}

func TestNewHandlerRequiresRedirectURL(t *testing.T) {
	_, err := NewHandler(context.Background(), Options{ServerName: testServer, ServerURL: testServerUL})
	if err == nil || !strings.Contains(err.Error(), "RedirectURL") {
		t.Fatalf("err = %v", err)
	}
}

// Занятый порт из redirect_uri обязан сорвать приём кода сразу — иначе вход
// висит пять минут. Здесь же ловится мутация «вернуть DefaultCallbackAddr»:
// тогда приёмник ушёл бы на свободный 8947 и ждал до таймаута.
func TestNewHandlerBindsRedirectPort(t *testing.T) {
	saved := BrowserOpen
	BrowserOpen = func(string) error { return nil }
	t.Cleanup(func() { BrowserOpen = saved })

	// P занят: приём кода обязан упасть на нём, а не молча слушать 8947.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, port, err := net.SplitHostPort(busy.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	h, err := NewHandler(context.Background(), Options{
		ServerName:  testServer,
		ServerURL:   testServerUL,
		RedirectURL: "http://127.0.0.1:" + port + "/callback",
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = h.fetch(ctx, &auth.AuthorizationArgs{URL: "https://as.example/authorize?state=st-1"})
	if err == nil || !strings.Contains(err.Error(), "занять порт") {
		t.Fatalf("занятый порт: err = %v", err)
	}
}

// Адрес приёмника берётся из redirect_uri: другой порт означал бы, что браузер
// стучится мимо, и вход висел бы до пятиминутного таймаута. Без порта
// возвращаться некуда — ошибка конфигурации, а не эфемерный порт.
func TestCallbackAddrFollowsRedirectURL(t *testing.T) {
	got, err := callbackAddr("http://127.0.0.1:9107/callback")
	if err != nil || got != "127.0.0.1:9107" {
		t.Fatalf("callbackAddr = %q, %v", got, err)
	}
	for _, u := range []string{"http://127.0.0.1/callback", "http://127.0.0.1:0/callback"} {
		if got, err := callbackAddr(u); err == nil || !strings.Contains(err.Error(), "без порта") {
			t.Fatalf("callbackAddr(%s) = %q, %v; ждали ошибку про порт", u, got, err)
		}
	}
	if _, err := callbackAddr("://bad"); err == nil {
		t.Fatal("неверный RedirectURL принят")
	}
}

// Без порта в redirect_uri приём кода некуда вернуть: NewHandler обязан
// отказать сразу, а не ждать пять минут на молчащем эфемерном порту.
func TestNewHandlerRejectsRedirectURLWithoutPort(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1/callback", "http://127.0.0.1:0/callback"} {
		_, err := NewHandler(context.Background(), Options{
			ServerName:  testServer,
			ServerURL:   testServerUL,
			RedirectURL: u,
		})
		if err == nil || !strings.Contains(err.Error(), "redirectUrl без порта") {
			t.Fatalf("NewHandler(%s): err = %v, want «redirectUrl без порта»", u, err)
		}
	}
}

// TestSingleAttemptRejectsSecondFlow: одна ссылка на человека. Вторая попытка
// SDK молча выдала бы новый URL и отменила уже открытую в браузере.
func TestSingleAttemptRejectsSecondFlow(t *testing.T) {
	h, err := NewHandler(context.Background(), Options{
		ServerName:    testServer,
		ServerURL:     testServerUL,
		RedirectURL:   testRedirect,
		SingleAttempt: true,
		Browser:       func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := h.fetch(ctx, &auth.AuthorizationArgs{URL: "https://as.test/authorize?state=st-1"}); err == nil {
		t.Fatal("первый поток должен сняться по ctx")
	}

	start := time.Now()
	_, err = h.fetch(context.Background(), &auth.AuthorizationArgs{URL: "https://as.test/authorize?state=st-2"})
	if err == nil || !strings.Contains(err.Error(), "повторная авторизация") {
		t.Fatalf("второй поток: err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("второй поток заблокировался вместо отказа")
	}
}

func TestBrowserCommandPerOS(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want string
		args []string
	}{
		{"linux", "xdg-open", []string{"https://example.com/a?b=1"}},
		{"darwin", "open", []string{"https://example.com/a?b=1"}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", "https://example.com/a?b=1"}},
	} {
		name, args, err := browserCommand(tc.goos, "https://example.com/a?b=1")
		if err != nil || name != tc.want || len(args) != len(tc.args) {
			t.Fatalf("%s: name=%q args=%q err=%v, want %q %q", tc.goos, name, args, err, tc.want, tc.args)
		}
		for i := range args {
			if args[i] != tc.args[i] {
				t.Fatalf("%s: args=%q, want %q", tc.goos, args, tc.args)
			}
		}
	}
	if _, _, err := browserCommand("plan9", "https://example.com"); err == nil {
		t.Fatal("неизвестная ОС должна вернуть ошибку")
	}
}

// MCP-03: callbackAddr принимает только http на loopback; https и чужой хост
// (в т.ч. "127.attacker.example") — ошибка конфигурации.
func TestCallbackAddrRejectsBadRedirects(t *testing.T) {
	for _, u := range []string{
		"https://127.0.0.1:9107/callback",
		"http://127.attacker.example:9107/callback",
		"http://0.0.0.0:9107/callback",
		"http://10.0.0.1:9107/callback",
		"http://localhost.evil:9107/callback",
		"/callback",
	} {
		if got, err := callbackAddr(u); err == nil {
			t.Errorf("callbackAddr(%q) = %q, ошибки нет", u, got)
		}
	}
	for u, want := range map[string]string{
		"http://localhost:9107/callback": "localhost:9107",
		"http://[::1]:9107/callback":     "[::1]:9107",
		"http://127.0.0.1:9107/callback": "127.0.0.1:9107",
	} {
		if got, err := callbackAddr(u); err != nil || got != want {
			t.Errorf("callbackAddr(%q) = %q, %v; ждали %q", u, got, err, want)
		}
	}
	_, err := NewHandler(context.Background(), Options{
		ServerName:  testServer,
		ServerURL:   testServerUL,
		RedirectURL: "http://127.attacker.example:9107/callback",
	})
	if err == nil {
		t.Fatal("NewHandler принял не-loopback RedirectURL")
	}
}

// MCP-03 follow-up: при внешнем Authorize (панель сама принимает callback)
// RedirectURL может быть https на адрес панели — локальный loopback-приёмник
// не создаётся. Строгая проверка loopback остаётся только для локального
// потока (Authorize == nil).
func TestNewHandlerAuthorizeSkipsLoopbackRedirectCheck(t *testing.T) {
	if _, err := NewHandler(context.Background(), Options{
		ServerName:  "panel-srv",
		ServerURL:   "https://panel.example/mcp",
		RedirectURL: "https://panel.example/oauth/callback",
		Authorize: func(context.Context, string) (*Result, error) {
			return &Result{Code: "code", State: "state"}, nil
		},
	}); err != nil {
		t.Fatalf("NewHandler с Authorize отверг https RedirectURL: %v", err)
	}
	if _, err := NewHandler(context.Background(), Options{
		ServerName:  "local-srv",
		ServerURL:   "https://panel.example/mcp",
		RedirectURL: "https://panel.example/oauth/callback",
	}); err == nil {
		t.Fatal("локальный режим принял https RedirectURL")
	}
}
