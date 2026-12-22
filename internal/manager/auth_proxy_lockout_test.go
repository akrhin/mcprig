package manager

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PANEL-05: чужие неверные попытки с общим адресом сокета прокси не должны
// запирать валидный секрет на 429; неверный секрет при этом остаётся под
// лимитом, а X-Forwarded-For не обходит и не расширяет окно.
func TestValidProxySecretNotLockedByOthersWrongAttempts(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	proxyReq := func(xff, gotSecret, user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		r.RemoteAddr = "10.0.0.1:5000" // адрес сокета доверенного прокси
		r.Header.Set("X-MCP-Proxy-Secret", gotSecret)
		if user != "" {
			r.Header.Set("Remote-User", user)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w
	}

	// Клиент за прокси забивает окно неверными секретами, подделывая XFF.
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxyReq(fmt.Sprintf("203.0.113.%d", i+1), "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	// Валидный секрет другого клиента через тот же сокет прокси не получает 429.
	if w := proxyReq("203.0.113.50", secret, "alice"); w.Code != http.StatusOK {
		t.Fatalf("валидный секрет заблокирован чужими ошибками: код %d, тело %s", w.Code, w.Body.String())
	}
	// Валидный секрет без пользователя — 401 (а не 429).
	if w := proxyReq("203.0.113.51", secret, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("валидный секрет без Remote-User: код %d, ждали 401", w.Code)
	}
	// Неверный секрет по-прежнему упирается в лимит, даже с новым XFF.
	w := proxyReq("203.0.113.52", "wrong-guess", "mallory")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("брутфорс секрета не ограничен: код %d, ждали 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("на 429 ожидался Retry-After")
	}
}

// Лимит пароля входа не должен отключаться вместе с правкой лимита секрета:
// за доверенным прокси пять неверных паролей по-прежнему дают 429.
func TestPasswordLoginStillLimitedWithProxySecret(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "right", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	for i := 0; i < loginMaxFails; i++ {
		if code := loginAs(e, "wrong", "10.0.0.1:5000", "203.0.113.10"); code != http.StatusUnauthorized {
			t.Fatalf("попытка %d: код %d", i+1, code)
		}
	}
	if code := loginAs(e, "wrong", "10.0.0.1:5000", "203.0.113.10"); code != http.StatusTooManyRequests {
		t.Fatalf("лимит входа не сработал: код %d", code)
	}
	if code := loginAs(e, "right", "10.0.0.1:5000", "203.0.113.10"); code != http.StatusTooManyRequests {
		t.Fatalf("после лимита верный пароль не заблокирован: код %d", code)
	}
}
