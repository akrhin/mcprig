package manager

import (
	"crypto/sha256"
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// L4: прямая ссылка (query + #fragment) переживает парольный вход. Сервер
// пропускает только локальный абсолютный путь, внешние next отвергаются.
func TestP6LoginFormNextPreservesDeepLink(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	w := e.do(t, http.MethodGet, "/?tool=dap", nil)
	status(t, w, http.StatusFound)
	if got, want := w.Header().Get("Location"), "/login?next="+url.QueryEscape("/?tool=dap"); got != want {
		t.Fatalf("unauth /?tool=dap → %q, ожидался %q", got, want)
	}
	w = e.do(t, http.MethodGet, "/", nil)
	status(t, w, http.StatusFound)
	if got := w.Header().Get("Location"); got != "/login" {
		t.Fatalf("unauth / → %q, ожидался /login", got)
	}

	page := loginPageGet(e, "/login?next="+url.QueryEscape("/?tool=dap"), "")
	status(t, page, http.StatusOK)
	body := page.Body.String()
	if !strings.Contains(html.UnescapeString(body), `name="next" value="/?tool=dap"`) {
		t.Fatalf("скрытое поле next потеряло путь: %.400q", body)
	}
	start := strings.Index(body, "<script>")
	end := strings.Index(body, "</script>")
	if start < 0 || end < start {
		t.Fatal("на странице входа нет скрипта переноса fragment")
	}
	script := body[start+len("<script>") : end]
	if script != loginScript {
		t.Fatalf("скрипт входа изменился без правки хеша CSP: %q", script)
	}
	sum := sha256.Sum256([]byte(script))
	csp := page.Header().Get("Content-Security-Policy")
	if want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(csp, want) {
		t.Fatalf("CSP не разрешает скрипт по хешу: %q, ждали %q", csp, want)
	}

	// Внешний next в query не попадает в скрытое поле.
	page = loginPageGet(e, "/login?next="+url.QueryEscape("//evil.example/x"), "")
	status(t, page, http.StatusOK)
	if !strings.Contains(page.Body.String(), `name="next" value="/"`) {
		t.Fatalf("внешний next не заменён на /: %.300q", page.Body.String())
	}

	cases := []struct{ raw, want string }{
		{"/#/servers", "/#/servers"},
		{"/?tool=dap#/set/alpha/tools", "/?tool=dap#/set/alpha/tools"},
		{"https://evil.example/x", "/"},
		{"//evil.example/x", "/"},
		{"/\\evil.example/x", "/"},
		{"javascript:alert(1)", "/"},
		{"/\r\nLocation: https://evil.example", "/"},
	}
	var cookie *http.Cookie
	for _, tc := range cases {
		form := url.Values{"user": {"admin"}, "password": {"pw"}, "next": {tc.raw}}.Encode()
		w := loginPagePostPath(e, "/api/login", form, "")
		status(t, w, http.StatusSeeOther)
		if got := w.Header().Get("Location"); got != tc.want {
			t.Fatalf("next %q: редирект %q, ожидался %q", tc.raw, got, tc.want)
		}
		if c := w.Result().Cookies(); len(c) == 1 && c[0].Name == sessionCookie {
			cookie = c[0]
		}
	}
	if cookie == nil {
		t.Fatal("формальный вход не выдал сессионную cookie")
	}

	// Уже вошедший браузер по /login?next=... тоже возвращается на исходную.
	w = e.doWithCookie(t, http.MethodGet, "/login?next="+url.QueryEscape("/#/servers"), nil, cookie)
	status(t, w, http.StatusFound)
	if got := w.Header().Get("Location"); got != "/#/servers" {
		t.Fatalf("logged-in /login?next → %q", got)
	}
}

// M4: POST /api/logout завершает парольную сессию, очищает cookie, требует
// POST и проходит существующую CSRF-проверку; /api/state сообщает authMode.
func TestP6LogoutPasswordSessionAndAuthMode(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"})
	status(t, w, http.StatusOK)
	cookie := w.Result().Cookies()[0]

	w = e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie)
	status(t, w, http.StatusOK)
	if got := decode[map[string]any](t, w)["authMode"]; got != "password" {
		t.Fatalf("authMode = %v, ожидался password", got)
	}

	w = e.doWithCookie(t, http.MethodGet, "/api/logout", nil, cookie)
	status(t, w, http.StatusMethodNotAllowed)
	if allow := w.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow = %q, ожидался POST", allow)
	}
	status(t, e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie), http.StatusOK)

	status(t, e.doWithCookie(t, http.MethodPost, "/api/logout", nil, cookie), http.StatusForbidden)
	status(t, e.doWithCookieOrigin(t, http.MethodPost, "/api/logout", nil, cookie, "http://evil.example"), http.StatusForbidden)
	status(t, e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie), http.StatusOK)

	w = e.doWithCookieOrigin(t, http.MethodPost, "/api/logout", nil, cookie, "http://example.com")
	status(t, w, http.StatusOK)
	var cleared bool
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value == "" && c.MaxAge < 0 && c.HttpOnly {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("logout не очистил cookie %s: %v", sessionCookie, w.Result().Cookies())
	}
	status(t, e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie), http.StatusUnauthorized)

	eOff := newEnv(t, AuthOptions{Off: true})
	w = eOff.do(t, http.MethodGet, "/api/state", nil)
	status(t, w, http.StatusOK)
	if got := decode[map[string]any](t, w)["authMode"]; got != "none" {
		t.Fatalf("authMode без входа = %v, ожидался none", got)
	}
}
