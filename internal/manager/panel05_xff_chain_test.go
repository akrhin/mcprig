package manager

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// PANEL-05: ключ лимита proxy-secret — клиент из X-Forwarded-For, разобранной
// справа налево: адреса доверенных прокси (loopback и MCPRIG_TRUSTED_PROXIES)
// пропускаются, первый недоверенный — клиент; подделанные элементы левее него
// не учитываются. Если вся цепочка доверенная или XFF нет — сокетный пир.
func proxySecretReq(t *testing.T, e *env, remote, xff, gotSecret, user string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.RemoteAddr = remote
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

func TestProxySecretLimitChainTrustedProxies(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	// Цепочка: клиент 203.0.113.10 → прокси 10.0.0.1 → прокси 10.0.0.2 (пир).
	// Слева клиент подставляет произвольный IP, прокси дописывают свои адреса.
	for i := 0; i < proxyMaxFails; i++ {
		xff := "198.51.100." + strconv.Itoa(i+1) + ", 203.0.113.10, 10.0.0.1"
		status(t, proxySecretReq(t, e, "10.0.0.2:5000", xff, "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	// Подмена левого элемента не сбрасывает окно клиента 203.0.113.10.
	status(t, proxySecretReq(t, e, "10.0.0.2:5000",
		"198.51.100.200, 203.0.113.10, 10.0.0.1", secret, "mallory"), http.StatusTooManyRequests)

	// Другой клиент за теми же прокси не заблокирован (раньше ключом был
	// последний элемент — адрес ближайшего прокси 10.0.0.1 — один на всех).
	status(t, proxySecretReq(t, e, "10.0.0.2:5000",
		"198.51.100.201, 203.0.113.11, 10.0.0.1", secret, "alice"), http.StatusOK)
	// Подделанный слева чужой адрес не делает клиента B виновным IP A.
	status(t, proxySecretReq(t, e, "10.0.0.2:5000",
		"203.0.113.10, 203.0.113.11, 10.0.0.1", secret, "alice"), http.StatusOK)
	// Неверный секрет B — свой счётчик, 401.
	status(t, proxySecretReq(t, e, "10.0.0.2:5000",
		"198.51.100.202, 203.0.113.11, 10.0.0.1", "wrong-guess", "alice"), http.StatusUnauthorized)
}

func TestProxySecretLimitAllTrustedFallsBackToPeer(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxySecretReq(t, e, "10.0.0.5:5000",
			"10.0.0.1, 10.0.0.2", "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	// Все элементы XFF — доверенные прокси: ключ обязан быть сокетным пиром
	// 10.0.0.5, смена правого доверенного адреса не выдаёт новую корзину.
	status(t, proxySecretReq(t, e, "10.0.0.5:5000",
		"10.0.0.1, 10.0.0.9", secret, "alice"), http.StatusTooManyRequests)
}

func TestProxySecretLimitSingleTrustedProxy(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxySecretReq(t, e, "10.0.0.7:5000",
			"203.0.113.20", "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	status(t, proxySecretReq(t, e, "10.0.0.7:5000",
		"203.0.113.20", secret, "mallory"), http.StatusTooManyRequests)
	status(t, proxySecretReq(t, e, "10.0.0.7:5000",
		"203.0.113.21", secret, "alice"), http.StatusOK)
}

func TestProxySecretLimitDirectPeerIgnoresXFF(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	// Недоверенный пир: XFF игнорируется, ключ — сокет 203.0.113.7.
	for i := 0; i < proxyMaxFails; i++ {
		xff := "198.51.100." + strconv.Itoa(i+1)
		status(t, proxySecretReq(t, e, "203.0.113.7:4000", xff, "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	status(t, proxySecretReq(t, e, "203.0.113.7:4000",
		"198.51.100.99", secret, "mallory"), http.StatusTooManyRequests)
	// Другой недоверенный пир с тем же XFF не затронут.
	status(t, proxySecretReq(t, e, "203.0.113.8:4000",
		"198.51.100.99", secret, "alice"), http.StatusOK)
}

func TestProxySecretLimitMissingXFFUsesPeer(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	for i := 0; i < proxyMaxFails; i++ {
		status(t, proxySecretReq(t, e, "10.0.0.6:5000", "", "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	status(t, proxySecretReq(t, e, "10.0.0.6:5000", "", secret, "mallory"), http.StatusTooManyRequests)
	status(t, proxySecretReq(t, e, "198.51.100.77:5000", "203.0.113.99", secret, "alice"), http.StatusOK)
}

// Та же цепочка доверенных прокси для лимита входа: клиент определяется
// первым недоверенным адресом справа, а не ближайшим прокси.
func TestLoginLimitChainTrustedProxies(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "right", ProxySecret: secret, TrustedProxies: "10.0.0.0/8"})
	for i := 0; i < loginMaxFails; i++ {
		if code := loginAs(e, "wrong", "10.0.0.2:5000", "198.51.100.1, 203.0.113.30, 10.0.0.1"); code != http.StatusUnauthorized {
			t.Fatalf("попытка %d: код %d", i+1, code)
		}
	}
	if code := loginAs(e, "wrong", "10.0.0.2:5000", "198.51.100.1, 203.0.113.30, 10.0.0.1"); code != http.StatusTooManyRequests {
		t.Fatalf("клиент A после лимита: код %d, ждали 429", code)
	}
	// Другой клиент за теми же прокси получает 401, а не чужой 429.
	if code := loginAs(e, "wrong", "10.0.0.2:5000", "198.51.100.2, 203.0.113.31, 10.0.0.1"); code != http.StatusUnauthorized {
		t.Fatalf("клиент B заблокирован чужим лимитом: код %d, ждали 401", code)
	}
}
