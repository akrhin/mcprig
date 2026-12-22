package manager

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PANEL-05: чужие неверные попытки с IP A за общим сокетом прокси не
// запирают валидный секрет IP B; сам IP A остаётся под лимитом.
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

	// Клиент IP A забивает своё окно неверными секретами.
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxyReq("203.0.113.10", "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	// Валидный секрет другого клиента IP B через тот же сокет прокси не получает 429.
	if w := proxyReq("203.0.113.50", secret, "alice"); w.Code != http.StatusOK {
		t.Fatalf("валидный секрет заблокирован чужими ошибками: код %d, тело %s", w.Code, w.Body.String())
	}
	// Валидный секрет без пользователя — 401 (а не 429).
	if w := proxyReq("203.0.113.51", secret, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("валидный секрет без Remote-User: код %d, ждали 401", w.Code)
	}
	// IP A после лимита получает 429, даже предъявив верный секрет.
	w := proxyReq("203.0.113.10", secret, "mallory")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("IP A после лимита пропущен: код %d, ждали 429", w.Code)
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

// PANEL-05 (B1): лимит попыток секрета ведётся по IP клиента за доверенным
// прокси: после десяти неверных с IP A даже валидный секрет с IP A получает
// 429 до конца окна, валидный секрет с IP B проходит, неверный с IP B
// ограничивается отдельно; запросы без заголовка секрета не запираются.
func TestProxySecretLimitKeyedByClientIP(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	proxyReq := func(xff, gotSecret, user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		r.RemoteAddr = "10.0.0.1:5000" // доверенный прокси
		if gotSecret != "" {
			r.Header.Set("X-MCP-Proxy-Secret", gotSecret)
		}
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

	// IP A перебирает секрет: ровно proxyMaxFails неверных попыток.
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxyReq("203.0.113.10", "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	// Дальше IP A получает 429 до истечения окна, даже с валидным секретом:
	// сравнение секрета не выполняется, онлайн-перебор ограничен.
	w := proxyReq("203.0.113.10", secret, "alice")
	status(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("на 429 ожидался Retry-After")
	}
	status(t, proxyReq("203.0.113.10", "wrong-guess", "mallory"), http.StatusTooManyRequests)

	// Валидный секрет другого клиента IP B через тот же прокси не блокируется.
	status(t, proxyReq("203.0.113.11", secret, "bob"), http.StatusOK)
	// Неверный секрет IP B — свой счётчик: 401, затем лимит 429.
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxyReq("203.0.113.11", "wrong-guess", "bob"), http.StatusUnauthorized)
	}
	status(t, proxyReq("203.0.113.11", "wrong-guess", "bob"), http.StatusTooManyRequests)
	status(t, proxyReq("203.0.113.11", secret, "bob"), http.StatusTooManyRequests)

	// Запросы без x-mcp-proxy-secret с того же адреса прокси не запираются.
	noHeader := func(path string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "example.com"
		r.RemoteAddr = "10.0.0.1:5000"
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w.Code
	}
	if code := noHeader("/healthz"); code != http.StatusOK {
		t.Fatalf("healthz без заголовка после лимита: код %d, ждали 200", code)
	}
	if code := noHeader("/api/state"); code != http.StatusUnauthorized {
		t.Fatalf("api/state без заголовка после лимита: код %d, ждали 401", code)
	}
}
