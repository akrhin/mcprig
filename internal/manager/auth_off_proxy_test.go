package manager

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// panel-auth/spec.md: MCPRIG_AUTH=off выбирает режим none, даже когда рядом
// заданы MCPRIG_PASSWORD / MCPRIG_PASSWORD_HASH / MCPRIG_PROXY_SECRET.
func TestAuthOffWithCredentialsUsesModeNone(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AuthOptions
	}{
		{"password", AuthOptions{Off: true, Password: "pw"}},
		{"hash", AuthOptions{Off: true, PasswordHash: pwHash}},
		{"proxy", AuthOptions{Off: true, ProxySecret: "s"}},
		{"all", AuthOptions{Off: true, Password: "pw", PasswordHash: pwHash, ProxySecret: "s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := newAuth(tc.opts)
			if err != nil {
				t.Fatalf("newAuth: %v", err)
			}
			if a.mode != modeNone || a.loginEnabled() {
				t.Fatalf("режим %q, loginEnabled=%v — ожидался none", a.mode, a.loginEnabled())
			}
			if tc.opts.ProxySecret != "" {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				r.RemoteAddr = "127.0.0.1:1234"
				r.Header.Set("X-MCP-Proxy-Secret", tc.opts.ProxySecret)
				if !a.trustsProxy(r) {
					t.Fatal("при Off доверие прокси с верным секретом потеряно")
				}
			}
		})
	}

	e := newEnv(t, AuthOptions{Off: true, Password: "pw", ProxySecret: "secret"})
	status(t, e.do(t, http.MethodGet, "/api/state", nil), http.StatusOK)
	w := e.do(t, http.MethodGet, "/login", nil)
	status(t, w, http.StatusNotFound)
	body := w.Body.String()
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("объяснение /login Content-Type = %q", ct)
	}
	if !strings.Contains(body, "Password sign-in is disabled") || strings.Contains(body, "<form") {
		t.Fatalf("proxy-only /login без страницы-объяснения: %q", body)
	}
	wru := httptest.NewRequest(http.MethodGet, "/login?lang=ru", nil)
	wru.Header.Set("Accept-Language", "en-US,en;q=0.9")
	rec := httptest.NewRecorder()
	e.m.ServeHTTP(rec, wru)
	status(t, rec, http.StatusNotFound)
	if !strings.Contains(rec.Body.String(), "Вход по паролю отключён") {
		t.Fatalf("русское объяснение /login потеряно: %q", rec.Body.String())
	}
}

// proxy-only /login отдаёт lang и тему из query как обычная страница входа:
// они попадают в <html> и CSS, а 404/CSP/405 остаются прежними.
func TestLoginOffPageLangAndTheme(t *testing.T) {
	e := newEnv(t, AuthOptions{ProxySecret: "secret"})
	for _, tc := range []struct {
		name, path, accept, wantHTML, wantText string
	}{
		{"ru-dark", "/login?lang=ru&theme=dark", "en-US,en;q=0.9", `<html lang="ru" data-theme="dark">`, "Вход по паролю отключён"},
		{"en-light", "/login?lang=en&theme=light", "ru-RU,ru;q=0.9", `<html lang="en" data-theme="light">`, "Password sign-in is disabled"},
		{"accept-ru", "/login", "ru-RU,ru;q=0.9", `<html lang="ru">`, "Вход по паролю отключён"},
		{"bad-theme", "/login?lang=en&theme=neon", "", `<html lang="en">`, "Password sign-in is disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := loginPageGet(e, tc.path, tc.accept)
			status(t, w, http.StatusNotFound)
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type = %q", ct)
			}
			if got := w.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
				t.Fatalf("CSP = %q", got)
			}
			body := w.Body.String()
			if !strings.Contains(body, tc.wantHTML) {
				t.Fatalf("нет %q в %.300q", tc.wantHTML, body)
			}
			if strings.Contains(body, `data-theme="neon"`) {
				t.Fatalf("неизвестная тема попала в разметку: %q", body)
			}
			if !strings.Contains(body, tc.wantText) || strings.Contains(body, "<form") {
				t.Fatalf("proxy-only объяснение: %.300q", body)
			}
			for _, css := range []string{`:root:not([data-theme="dark"])`, `:root[data-theme="light"]`} {
				if !strings.Contains(body, css) {
					t.Fatalf("нет CSS %q", css)
				}
			}
		})
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		status(t, e.do(t, method, "/login", nil), http.StatusMethodNotAllowed)
	}
}

// F-2: метод проверяется до loginEnabled — выключенный вход не превращает
// POST/PUT /login в 404, а GET/PUT /api/login в 404 вместо 405; GET /login
// остаётся локализованной HTML-страницей 404 с CSP.
func TestLoginMethodCheckedBeforeLoginEnabled(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts AuthOptions
	}{
		{"proxy-only", AuthOptions{ProxySecret: "secret"}},
		{"off-proxy", AuthOptions{Off: true, Password: "pw", ProxySecret: "secret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, tc.opts)
			for _, method := range []string{http.MethodPost, http.MethodPut} {
				status(t, e.do(t, method, "/login", nil), http.StatusMethodNotAllowed)
			}
			status(t, e.do(t, http.MethodGet, "/api/login", nil), http.StatusMethodNotAllowed)
			status(t, e.do(t, http.MethodPut, "/api/login", nil), http.StatusMethodNotAllowed)
			status(t, e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"}), http.StatusNotFound)

			w := e.do(t, http.MethodGet, "/login", nil)
			status(t, w, http.StatusNotFound)
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type = %q", ct)
			}
			if got := w.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
				t.Fatalf("CSP = %q", got)
			}
			body := w.Body.String()
			if !strings.Contains(body, "Password sign-in is disabled") || strings.Contains(body, "<form") {
				t.Fatalf("английское объяснение /login: %q", body)
			}
			wru := loginPageGet(e, "/login?lang=ru", "en-US,en;q=0.9")
			status(t, wru, http.StatusNotFound)
			if !strings.Contains(wru.Body.String(), "Вход по паролю отключён") || strings.Contains(wru.Body.String(), "<form") {
				t.Fatalf("русское объяснение /login: %q", wru.Body.String())
			}
		})
	}
}

// Регресс password-mode: POST /login (не GET) — по-прежнему 405.
func TestLoginPasswordModeRejectsNonGet(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	status(t, e.do(t, http.MethodPost, "/login", nil), http.StatusMethodNotAllowed)
	status(t, e.do(t, http.MethodPut, "/api/login", nil), http.StatusMethodNotAllowed)
}

// SEC-04: перебор proxy-секрета ограничен по адресу сокета; подделка
// X-Forwarded-For не создаёт новые корзины. После лимита блокируются и неверные,
// и верный секрет с этого адреса до конца окна.
func TestProxySecretAttemptsLimited(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{ProxySecret: secret})

	proxyReq := func(remote, xff, gotSecret string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		r.RemoteAddr = remote
		r.Header.Set("Remote-User", "alice")
		if gotSecret != "" {
			r.Header.Set("X-MCP-Proxy-Secret", gotSecret)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w
	}
	failsCount := func(ip string) (int, bool) {
		e.m.auth.proxyMu.Lock()
		defer e.m.auth.proxyMu.Unlock()
		w, ok := e.m.auth.proxyFails[ip]
		if !ok {
			return 0, false
		}
		return w.count, true
	}

	status(t, proxyReq("10.1.0.1:5000", "", secret), http.StatusOK)
	if _, ok := failsCount("10.1.0.1"); ok {
		t.Fatal("верный секрет до лимита не должен попадать в счётчик неудач")
	}
	for i := 0; i < proxyMaxFails; i++ {
		xff := fmt.Sprintf("198.51.100.%d", i+1)
		status(t, proxyReq("10.1.0.1:5000", xff, "wrong-guess"), http.StatusUnauthorized)
	}
	if got, _ := failsCount("10.1.0.1"); got != proxyMaxFails {
		t.Fatalf("счётчик неудач = %d, ожидалось %d", got, proxyMaxFails)
	}
	e.m.auth.proxyMu.Lock()
	mapLen := len(e.m.auth.proxyFails)
	e.m.auth.proxyMu.Unlock()
	if mapLen != 1 {
		t.Fatalf("X-Forwarded-For создал лишние корзины: %d", mapLen)
	}

	// Следующая неверная попытка получает 429; верный секрет с того же
	// (запертого) адреса тоже ждёт конца окна, чтобы перебор не обходился.
	w := proxyReq("10.1.0.1:5000", "198.51.100.250", "wrong-guess")
	status(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("на 429 ожидался Retry-After")
	}
	status(t, proxyReq("10.1.0.1:5000", "198.51.100.251", secret), http.StatusTooManyRequests)
	if got, _ := failsCount("10.1.0.1"); got != proxyMaxFails {
		t.Fatalf("после лимита счётчик должен стоять на %d без роста: %d", proxyMaxFails, got)
	}

	// Блокировка ограничена запросами с заголовком секрета: без него обычные
	// маршруты с того же адреса работают как раньше.
	noHeader := func(method, path, host string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = "10.1.0.1:5000"
		if host != "" {
			r.Host = host
		}
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w
	}
	status(t, noHeader(http.MethodGet, "/healthz", ""), http.StatusOK)
	status(t, noHeader(http.MethodGet, "/api/state", ""), http.StatusUnauthorized)
	status(t, noHeader(http.MethodGet, "/api/state", "evil.example"), http.StatusForbidden)
	if w := noHeader(http.MethodGet, "/oauth/callback", ""); w.Code == http.StatusTooManyRequests {
		t.Fatalf("/oauth/callback без заголовка получил 429: %s", w.Body.String())
	}

	// Другой адрес не затронут чужим лимитом.
	status(t, proxyReq("10.1.0.2:5000", "", secret), http.StatusOK)
	status(t, proxyReq("10.1.0.2:5000", "", "wrong-guess"), http.StatusUnauthorized)
	if got, _ := failsCount("10.1.0.2"); got != 1 {
		t.Fatalf("счётчик другого адреса: %d", got)
	}
	// Отсутствие заголовка — обычный анонимный запрос, а не попытка перебора.
	for i := 0; i < proxyMaxFails*2; i++ {
		status(t, proxyReq("10.1.0.3:5000", "", ""), http.StatusUnauthorized)
	}
	if _, ok := failsCount("10.1.0.3"); ok {
		t.Fatal("пустой секрет не должен накапливать блокировку")
	}

	// Истечение окна снимает блокировку.
	e.m.auth.proxyMu.Lock()
	e.m.auth.proxyFails["10.1.0.1"].reset = time.Now().Add(-time.Second)
	e.m.auth.proxyMu.Unlock()
	status(t, proxyReq("10.1.0.1:5000", "", secret), http.StatusOK)
	if _, ok := failsCount("10.1.0.1"); ok {
		t.Fatal("истёкшая запись не удалена при успешном входе")
	}
}

func TestProxySecretConcurrentAttemptsSerialize(t *testing.T) {
	e := newEnv(t, AuthOptions{ProxySecret: "s3cr3t"})
	const workers = 40
	var wg sync.WaitGroup
	codes := make(chan int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			r.RemoteAddr = "10.1.0.1:5000"
			r.Header.Set("Remote-User", "alice")
			r.Header.Set("X-MCP-Proxy-Secret", "wrong-guess")
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != http.StatusUnauthorized && code != http.StatusTooManyRequests {
			t.Fatalf("неожиданный код при параллельном переборе: %d", code)
		}
	}
	e.m.auth.proxyMu.Lock()
	defer e.m.auth.proxyMu.Unlock()
	if got := e.m.auth.proxyFails["10.1.0.1"].count; got != proxyMaxFails {
		t.Fatalf("при параллельном переборе счётчик = %d, ожидался строго %d", got, proxyMaxFails)
	}
}

func TestProxySecretTrustPathSharesLimiterWithoutDoubleCount(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: "s3cr3t", TrustedProxies: "10.0.0.0/8"})
	trustReq := func(path, gotSecret string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "untrusted.example"
		r.RemoteAddr = "10.1.0.1:5000"
		r.Header.Set("X-Forwarded-Host", "example.com")
		r.Header.Set("X-MCP-Proxy-Secret", gotSecret)
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w
	}
	failsCount := func() int {
		e.m.auth.proxyMu.Lock()
		defer e.m.auth.proxyMu.Unlock()
		w := e.m.auth.proxyFails["10.1.0.1"]
		if w == nil {
			return 0
		}
		return w.count
	}

	// Верный секрет с доверенного пира открывает X-Forwarded-Host.
	status(t, trustReq("/healthz", "s3cr3t"), http.StatusOK)
	if got := failsCount(); got != 0 {
		t.Fatalf("верный секрет не должен считаться неудачей: %d", got)
	}

	// /healthz проходит через trustsProxy (hostAllowed) без auth.check:
	// одна неверная попытка = +1 к общему счётчику.
	status(t, trustReq("/healthz", "wrong-guess"), http.StatusForbidden)
	if got := failsCount(); got != 1 {
		t.Fatalf("/healthz с неверным секретом засчитал %d попыток вместо 1", got)
	}

	// POST /api/state вызывает trustsProxy (CSRF requestAuthorities), loginIPs и
	// check (proxyOK) — та же попытка должна дать +1, а не +3.
	r := httptest.NewRequest(http.MethodPost, "/api/state", nil)
	r.Host = "example.com"
	r.Header.Set("Origin", "http://example.com")
	r.RemoteAddr = "10.1.0.1:5000"
	r.Header.Set("X-MCP-Proxy-Secret", "wrong-guess")
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	status(t, w, http.StatusUnauthorized)
	if got := failsCount(); got != 2 {
		t.Fatalf("/api/state засчитал %d попыток вместо 1 на запрос", got)
	}

	for i := 0; i < proxyMaxFails-2; i++ {
		status(t, trustReq("/healthz", "wrong-guess"), http.StatusForbidden)
	}
	if got := failsCount(); got != proxyMaxFails {
		t.Fatalf("счётчик = %d, ожидалось %d", got, proxyMaxFails)
	}
	status(t, trustReq("/healthz", "wrong-guess"), http.StatusTooManyRequests)
	status(t, trustReq("/healthz", "s3cr3t"), http.StatusTooManyRequests)

	// Без заголовка блокировка не действует: обычный host/healthz и 403 на
	// чужой Host (а не 429).
	noHeader := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	noHeader.Host = "example.com"
	noHeader.RemoteAddr = "10.1.0.1:5000"
	w2 := httptest.NewRecorder()
	e.m.ServeHTTP(w2, noHeader)
	status(t, w2, http.StatusOK)
	noHeaderForeign := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	noHeaderForeign.Host = "untrusted.example"
	noHeaderForeign.RemoteAddr = "10.1.0.1:5000"
	noHeaderForeign.Header.Set("X-Forwarded-Host", "example.com")
	w3 := httptest.NewRecorder()
	e.m.ServeHTTP(w3, noHeaderForeign)
	status(t, w3, http.StatusForbidden)
}

func TestTrustsProxyUsesSharedSecretLimiter(t *testing.T) {
	a, err := newAuth(AuthOptions{Password: "pw", ProxySecret: "s3cr3t", TrustedProxies: "10.0.0.0/8"})
	if err != nil {
		t.Fatalf("newAuth: %v", err)
	}
	req := func(secret string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "10.1.0.1:5000"
		r.Header.Set("X-MCP-Proxy-Secret", secret)
		return r
	}
	// Вызов в обход ServeHTTP: trustsProxy сам ведёт счётчик через общий лимитер.
	if a.trustsProxy(req("wrong-guess")) {
		t.Fatal("неверный секрет не должен доверять прокси")
	}
	a.proxyMu.Lock()
	w := a.proxyFails["10.1.0.1"]
	a.proxyMu.Unlock()
	if w == nil || w.count != 1 {
		t.Fatalf("trustsProxy с неверным секретом не засчитал попытку: %+v", w)
	}
	for i := 1; i < proxyMaxFails; i++ {
		if a.trustsProxy(req("wrong-guess")) {
			t.Fatal("неверный секрет не должен доверять прокси")
		}
	}
	if a.trustsProxy(req("s3cr3t")) {
		t.Fatal("после лимита даже верный секрет не доверяет прокси до конца окна")
	}
	if a.trustsProxy(req("wrong-guess")) {
		t.Fatal("после лимита неверные попытки должны блокироваться")
	}
	a.proxyMu.Lock()
	w = a.proxyFails["10.1.0.1"]
	a.proxyMu.Unlock()
	if w == nil || w.count != proxyMaxFails {
		t.Fatalf("после лимита счётчик другой: %+v", w)
	}
}

func TestProxyFailsMapBounded(t *testing.T) {
	a, err := newAuth(AuthOptions{ProxySecret: "s"})
	if err != nil {
		t.Fatalf("newAuth: %v", err)
	}
	ip := func(i int) string { return fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255) }
	base := time.Now()
	// Заполняем через production-путь под тем же замком, что и trustsProxy;
	// явные окна делают вытеснение самой старой записи детерминированным.
	for i := 0; i <= proxyFailsMax; i++ {
		a.proxyMu.Lock()
		a.proxyFailedLocked(ip(i), base.Add(time.Duration(i)*time.Millisecond))
		a.proxyMu.Unlock()
	}
	if n := len(a.proxyFails); n != proxyFailsMax {
		t.Fatalf("записей в карте = %d, ожидался потолок %d", n, proxyFailsMax)
	}
	if w := a.proxyFails[ip(0)]; w != nil {
		t.Fatal("самая старая запись не вытеснена")
	}
	if w := a.proxyFails[ip(proxyFailsMax)]; w == nil || w.count != 1 {
		t.Fatalf("самая новая запись потеряна: %+v", w)
	}
}
