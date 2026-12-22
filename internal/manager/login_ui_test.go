package manager

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func loginPageGet(e *env, path, acceptLanguage string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if acceptLanguage != "" {
		req.Header.Set("Accept-Language", acceptLanguage)
	}
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, req)
	return w
}

func loginPagePost(e *env, body, acceptLanguage string) *httptest.ResponseRecorder {
	return loginPagePostPath(e, "/api/login", body, acceptLanguage)
}

func loginPagePostPath(e *env, path, body, acceptLanguage string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if acceptLanguage != "" {
		req.Header.Set("Accept-Language", acceptLanguage)
	}
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, req)
	return w
}

func TestLoginPageLocalizationThemeAndA11y(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	w := loginPageGet(e, "/login", "")
	if w.Code != http.StatusOK {
		t.Fatalf("/login = %d", w.Code)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
		t.Fatalf("CSP = %q", got)
	}
	body := w.Body.String()
	for _, want := range []string{
		`<html lang="en">`,
		`<meta name="color-scheme" content="dark light">`,
		`prefers-color-scheme: light`,
		`color-scheme: dark;`,
		`--bg: #0c0f13`,
		`--bg: #f7f8fa`,
		`<a class="skip" href="#content">Skip to content</a>`,
		`<main id="content" tabindex="-1">`,
		`<title>mcprig — sign in</title>`,
		`<label for="user">Login</label>`,
		`<label for="password">Password</label>`,
		`<button type="submit">Sign in</button>`,
		`<input type="hidden" name="lang" value="en">`,
		`<input type="hidden" name="theme" value="">`,
		`href="/login?lang=ru"`,
		`href="/login?theme=dark"`,
		`:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }`,
		`min-height: 44px;`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /login (en): нет %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(strings.ToLower(body), "onclick=") {
		t.Error("GET /login: CSP запрещает скрипты, страница не должна их содержать")
	}
	if regexp.MustCompile(`\p{Cyrillic}`).MatchString(body) {
		t.Error("GET /login (en): в английской странице остался русский текст")
	}

	cases := []struct {
		name, path, accept, lang, word string
	}{
		{"query ru overrides en header", "/login?lang=ru", "en-US,en;q=0.9", "ru", "Войти"},
		{"query en overrides ru header", "/login?lang=en", "ru-RU,ru;q=0.9,en;q=0.8", "en", "Sign in"},
		{"invalid query falls back to ru header", "/login?lang=fr", "ru-RU,ru;q=0.9,en;q=0.8", "ru", "Войти"},
		{"invalid query falls back to en header", "/login?lang=xx", "en-US,en;q=0.9", "en", "Sign in"},
		{"unsupported header falls back to en", "/login", "fr-FR,fr;q=0.9", "en", "Sign in"},
		{"ru q preferred", "/login", "ru;q=0.9,en;q=0.5", "ru", "Войти"},
		{"en q preferred", "/login", "en;q=0.9,ru;q=0.5", "en", "Sign in"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := loginPageGet(e, tc.path, tc.accept)
			if w.Code != http.StatusOK {
				t.Fatalf("код %d", w.Code)
			}
			b := w.Body.String()
			if !strings.Contains(b, `<html lang="`+tc.lang+`">`) {
				t.Errorf("нет html lang=%s", tc.lang)
			}
			if !strings.Contains(b, tc.word) {
				t.Errorf("нет надписи %q", tc.word)
			}
			if !strings.Contains(b, `<input type="hidden" name="lang" value="`+tc.lang+`">`) {
				t.Errorf("скрытое поле lang не %s", tc.lang)
			}
		})
	}
}

func TestLoginFormErrorsStayLocalized(t *testing.T) {
	for _, tc := range []struct {
		name, body, accept, lang, errText string
		status                            int
	}{
		{
			name: "ru form with en header", body: "user=admin&password=bad&lang=ru",
			accept: "en-US,en;q=0.9", lang: "ru",
			errText: "неверный логин или пароль — проверьте раскладку и Caps Lock",
			status:  http.StatusUnauthorized,
		},
		{
			name: "en form with ru header", body: "user=admin&password=bad&lang=en",
			accept: "ru-RU,ru;q=0.9,en;q=0.8", lang: "en",
			errText: "wrong login or password — check the keyboard layout and Caps Lock",
			status:  http.StatusUnauthorized,
		},
		{
			name: "empty ru form", body: "user=&password=&lang=ru",
			accept: "en-US,en;q=0.9", lang: "ru",
			errText: "укажите логин и пароль",
			status:  http.StatusBadRequest,
		},
		{
			name: "empty en form", body: "user=&password=&lang=en",
			accept: "ru-RU,ru;q=0.9", lang: "en",
			errText: "enter login and password",
			status:  http.StatusBadRequest,
		},
		{
			name: "empty form lang falls back to header", body: "user=&password=",
			accept: "ru-RU,ru;q=0.9", lang: "ru",
			errText: "укажите логин и пароль",
			status:  http.StatusBadRequest,
		},
		{
			name: "invalid hidden lang falls back to en", body: "user=&password=&lang=fr",
			accept: "en-US,en;q=0.9", lang: "en",
			errText: "enter login and password",
			status:  http.StatusBadRequest,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Password: "pw"})
			w := loginPagePost(e, tc.body, tc.accept)
			if w.Code != tc.status {
				t.Fatalf("код %d, ожидался %d: %s", w.Code, tc.status, w.Body.String())
			}
			b := w.Body.String()
			if !strings.Contains(b, `<html lang="`+tc.lang+`">`) {
				t.Errorf("нет html lang=%s", tc.lang)
			}
			if !strings.Contains(b, `<p class="err" role="alert">`+tc.errText+`</p>`) {
				t.Errorf("нет локализованной ошибки с role=alert: %q", tc.errText)
			}
			if !strings.Contains(b, `<input type="hidden" name="lang" value="`+tc.lang+`">`) {
				t.Errorf("скрытое поле lang не сохранило язык %s", tc.lang)
			}
		})
	}

	// Остальные HTML-ошибки (очередь scrypt занята) есть в обоих языках.
	for _, tc := range []struct{ lang, want string }{
		{"en", "too many sign-in attempts — try again later"},
		{"ru", "слишком много попыток входа — повторите позже"},
	} {
		if got := loginPageData(tc.lang, "tooMany").Error; got != tc.want {
			t.Errorf("tooMany (%s) = %q", tc.lang, got)
		}
		for _, txt := range loginTexts {
			if txt.Title == "" || txt.Skip == "" || txt.Login == "" || txt.Password == "" || txt.Submit == "" ||
				txt.ErrMissing == "" || txt.ErrTooMany == "" || txt.ErrBad == "" || txt.ErrBadForm == "" || txt.ErrTooLarge == "" ||
				txt.Prefs == "" || txt.LangEN == "" || txt.LangRU == "" || txt.ThemeDark == "" || txt.ThemeLight == "" ||
				txt.LangENLabel == "" || txt.LangRULabel == "" || txt.ThemeLabel == "" {
				t.Errorf("loginTexts: пустое поле перевода: %+v", txt)
			}
		}
	}

	// JSON API сохраняет прежний контракт: русский текст ошибки и статус.
	e := newEnv(t, AuthOptions{Password: "pw"})
	jsonW := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "bad"})
	status(t, jsonW, http.StatusUnauthorized)
	if ct := jsonW.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("JSON /api/login Content-Type = %q", ct)
	}
	if !strings.Contains(jsonW.Body.String(), "неверный логин или пароль") {
		t.Errorf("JSON /api/login потерял текст ошибки: %s", jsonW.Body.String())
	}
}

func TestLoginBlockedFormStaysLocalizedHTML(t *testing.T) {
	for _, tc := range []struct {
		name, lang, accept, errText string
	}{
		{"ru form", "ru", "en-US,en;q=0.9", "слишком много попыток входа — повторите позже"},
		{"en form", "en", "ru-RU,ru;q=0.9,en;q=0.8", "too many sign-in attempts — try again later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Password: "pw"})
			for i := 0; i < loginMaxFails; i++ {
				w := loginPagePost(e, "user=admin&password=bad&lang="+tc.lang, tc.accept)
				status(t, w, http.StatusUnauthorized)
			}
			w := loginPagePost(e, "user=admin&password=pw&lang="+tc.lang, tc.accept)
			status(t, w, http.StatusTooManyRequests)
			if w.Header().Get("Retry-After") == "" {
				t.Fatal("нет Retry-After")
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("форма после лимита получила Content-Type %q", ct)
			}
			b := w.Body.String()
			if !strings.HasPrefix(b, "<!doctype html>") || strings.Contains(b, `"error"`) {
				t.Fatalf("форма после лимита получила сырой JSON/не HTML: %.120q", b)
			}
			if !strings.Contains(b, `<html lang="`+tc.lang+`">`) {
				t.Errorf("нет html lang=%s", tc.lang)
			}
			if !strings.Contains(b, `<p class="err" role="alert">`+tc.errText+`</p>`) {
				t.Errorf("нет локализованной ошибки блокировки: %q", tc.errText)
			}
			if !strings.Contains(b, `<input type="hidden" name="lang" value="`+tc.lang+`">`) {
				t.Errorf("скрытое поле lang потеряно")
			}
			// JSON-клиент на том же заблокированном адресе получает прежний контракт.
			jw := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"})
			status(t, jw, http.StatusTooManyRequests)
			if ct := jw.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("JSON клиент получил Content-Type %q", ct)
			}
			if jw.Header().Get("Retry-After") == "" {
				t.Error("JSON 429 без Retry-After")
			}
			if !strings.Contains(jw.Body.String(), `"error"`) || !strings.Contains(jw.Body.String(), "слишком много попыток входа") {
				t.Errorf("JSON 429 потерял контракт ошибки: %s", jw.Body.String())
			}
		})
	}
}

func TestLoginMalformedAndOversizedFormStayLocalizedHTML(t *testing.T) {
	for _, tc := range []struct {
		name, query, accept, lang, errText string
		body                               string
		status                             int
	}{
		{
			name: "malformed ru via query", query: "?lang=ru", accept: "en-US,en;q=0.9", lang: "ru",
			body: "user=%zz&password=x&lang=en", errText: "форма входа повреждена — обновите страницу",
			status: http.StatusBadRequest,
		},
		{
			name: "malformed en via query", query: "?lang=en", accept: "ru-RU,ru;q=0.9", lang: "en",
			body: "user=%zz&password=x&lang=ru", errText: "the sign-in form is malformed — reload the page",
			status: http.StatusBadRequest,
		},
		{
			name: "oversized ru via query", query: "?lang=ru", accept: "en-US,en;q=0.9", lang: "ru",
			body: "user=admin&password=pw&pad=" + strings.Repeat("a", maxBody+1), errText: "тело запроса больше 1 МБ",
			status: http.StatusRequestEntityTooLarge,
		},
		{
			name: "oversized en via query", query: "?lang=en", accept: "ru-RU,ru;q=0.9", lang: "en",
			body: "user=admin&password=pw&pad=" + strings.Repeat("a", maxBody+1), errText: "the request body is larger than 1 MB",
			status: http.StatusRequestEntityTooLarge,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Password: "pw"})
			req := httptest.NewRequest(http.MethodPost, "/api/login"+tc.query, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept-Language", tc.accept)
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("код %d, ожидался %d: %.200s", w.Code, tc.status, w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type %q, ожидался HTML", ct)
			}
			b := w.Body.String()
			if strings.Contains(b, `"error"`) || !strings.HasPrefix(b, "<!doctype html>") {
				t.Fatalf("ошибка формы вернулась сырым JSON: %.120q", b)
			}
			if !strings.Contains(b, `<html lang="`+tc.lang+`">`) {
				t.Errorf("нет html lang=%s", tc.lang)
			}
			if !strings.Contains(b, `<p class="err" role="alert">`+tc.errText+`</p>`) {
				t.Errorf("нет локализованной ошибки формы: %q", tc.errText)
			}
		})
	}
}

func TestLoginBusyQueueFormLocalizedHTML(t *testing.T) {
	for _, tc := range []struct {
		lang, accept, errText string
	}{
		{"ru", "en-US,en;q=0.9", "слишком много попыток входа — повторите позже"},
		{"en", "ru-RU,ru;q=0.9,en;q=0.8", "too many sign-in attempts — try again later"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Password: "pw"})
			e.m.auth.loginMu.Lock()
			e.m.auth.loginPending = loginMaxPending
			e.m.auth.loginMu.Unlock()
			defer func() {
				e.m.auth.loginMu.Lock()
				e.m.auth.loginPending = 0
				e.m.auth.loginMu.Unlock()
			}()
			w := loginPagePost(e, "user=admin&password=pw&lang="+tc.lang, tc.accept)
			status(t, w, http.StatusTooManyRequests)
			if got := w.Header().Get("Retry-After"); got != "5" {
				t.Errorf("Retry-After = %q, ожидался 5", got)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type %q, ожидался HTML", ct)
			}
			b := w.Body.String()
			if strings.Contains(b, `"error"`) || !strings.Contains(b, `<html lang="`+tc.lang+`">`) {
				t.Fatalf("очередь: не локализованный HTML: %.160q", b)
			}
			if !strings.Contains(b, `<p class="err" role="alert">`+tc.errText+`</p>`) {
				t.Errorf("нет локализованной ошибки очереди: %q", tc.errText)
			}
			// JSON-клиент в занятой очереди получает 429 JSON и Retry-After.
			jw := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"})
			status(t, jw, http.StatusTooManyRequests)
			if jw.Header().Get("Retry-After") != "5" {
				t.Errorf("JSON Retry-After = %q", jw.Header().Get("Retry-After"))
			}
			if ct := jw.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("JSON Content-Type = %q", ct)
			}
			if !strings.Contains(jw.Body.String(), `"error"`) {
				t.Errorf("JSON busy потерял ошибку: %s", jw.Body.String())
			}
		})
	}
}

// C5 3.2: страница входа даёт переключатели языка и темы без скриптов,
// сохраняет выбранное в скрытых полях формы и прочие параметры адреса.
func TestLoginPageLanguageAndThemeSwitches(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	w := loginPageGet(e, "/login?lang=ru&theme=dark&next=x", "")
	if w.Code != http.StatusOK {
		t.Fatalf("/login = %d", w.Code)
	}
	body := html.UnescapeString(w.Body.String())
	if !strings.Contains(body, `<html lang="ru" data-theme="dark">`) {
		t.Fatalf("нет html lang/theme: %.300q", body)
	}
	for _, want := range []string{
		`<input type="hidden" name="lang" value="ru">`,
		`<input type="hidden" name="theme" value="dark">`,
		`href="/login?lang=en&next=x&theme=dark"`,
		`href="/login?lang=ru&next=x&theme=dark"`,
		`href="/login?lang=ru&next=x&theme=light"`,
		`:root[data-theme="light"]`,
		`@media (prefers-color-scheme: light)`,
		`Тёмная`,
		`Светлая`,
		`aria-current="true">RU</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("переключатели: нет %q", want)
		}
	}
	// Светлая тема форсирует светлые цвета независимо от системы.
	w = loginPageGet(e, "/login?lang=en&theme=light", "ru-RU,ru;q=0.9")
	b := html.UnescapeString(w.Body.String())
	if !strings.Contains(b, `<html lang="en" data-theme="light">`) {
		t.Fatalf("нет data-theme=light: %.200q", b)
	}
	if !strings.Contains(b, `href="/login?lang=en&theme=dark"`) {
		t.Errorf("ссылка тёмной темы не сохраняет язык: %.350q", b)
	}
	// Неизвестная тема игнорируется: система решает по prefers-color-scheme.
	w = loginPageGet(e, "/login?lang=en&theme=neon", "")
	b = w.Body.String()
	if !strings.Contains(b, `<html lang="en">`) || strings.Contains(b, `data-theme="neon"`) {
		t.Errorf("неизвестная тема попала в разметку: %.160q", b)
	}

	// Ошибка формы сохраняет скрытую тему.
	w = loginPagePost(e, "user=&password=&lang=ru&theme=light", "en-US,en;q=0.9")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("пустая форма = %d", w.Code)
	}
	b = html.UnescapeString(w.Body.String())
	if !strings.Contains(b, `<html lang="ru" data-theme="light">`) {
		t.Errorf("POST-ошибка потеряла тему: %.180q", b)
	}
	if !strings.Contains(b, `<input type="hidden" name="theme" value="light">`) {
		t.Errorf("POST-ошибка потеряла скрытое поле theme")
	}
	// Тема из query тоже переживает ошибку формы.
	w = loginPagePostPath(e, "/api/login?theme=dark", "user=admin&password=bad&lang=en", "ru-RU,ru;q=0.9")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("неверный пароль = %d", w.Code)
	}
	b = html.UnescapeString(w.Body.String())
	if !strings.Contains(b, `<html lang="en" data-theme="dark">`) {
		t.Errorf("query-тема потерялась в POST-ошибке: %.180q", b)
	}
}

// TestLoginLangAriaLabelContainsVisibleText: видимая подпись ссылки языка EN/RU
// обязана входить в aria-label (WCAG 2.5.3, axe label-content-name-mismatch).
func TestLoginLangAriaLabelContainsVisibleText(t *testing.T) {
	for lang, txt := range loginTexts {
		if !strings.Contains(txt.LangENLabel, txt.LangEN) {
			t.Errorf("loginTexts[%s].LangENLabel = %q, нет видимого %q", lang, txt.LangENLabel, txt.LangEN)
		}
		if !strings.Contains(txt.LangRULabel, txt.LangRU) {
			t.Errorf("loginTexts[%s].LangRULabel = %q, нет видимого %q", lang, txt.LangRULabel, txt.LangRU)
		}
	}

	re := regexp.MustCompile(`<a [^>]*aria-label="([^"]*)"[^>]*>(EN|RU)</a>`)
	e := newEnv(t, AuthOptions{Password: "pw"})
	for _, lang := range []string{"en", "ru"} {
		w := loginPageGet(e, "/login?lang="+lang, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /login?lang=%s = %d", lang, w.Code)
		}
		body := html.UnescapeString(w.Body.String())
		found := 0
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			found++
			if !strings.Contains(m[1], m[2]) {
				t.Errorf("страница %s: aria-label %q не содержит видимый текст %q", lang, m[1], m[2])
			}
		}
		if found != 2 {
			t.Errorf("страница %s: найденных ссылок языка %d, ожидалось 2", lang, found)
		}
	}
}

// TestLoginTouchTargets44px: все тач-цели /login — не меньше 44px (L2):
// поля, кнопка, ссылки .prefs, подписи label и skip-link.
func TestLoginTouchTargets44px(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	w := loginPageGet(e, "/login", "")
	if w.Code != http.StatusOK {
		t.Fatalf("/login = %d", w.Code)
	}
	body := w.Body.String()
	start := strings.Index(body, "<style>")
	end := strings.Index(body, "</style>")
	if start < 0 || end < start {
		t.Fatal("страница логина: нет <style>")
	}
	style := body[start:end]

	rule := func(sel string) string {
		re := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(sel) + `[ \t]*\{([^}]*)\}`)
		m := re.FindStringSubmatch(style)
		if m == nil {
			t.Fatalf("login CSS: нет правила %q", sel)
		}
		return m[1]
	}
	for _, sel := range []string{"label", "input", "button", ".prefs a", ".skip"} {
		b := rule(sel)
		if !strings.Contains(b, "min-height: 44px") {
			t.Errorf("login CSS: %s без min-height: 44px: %q", sel, strings.TrimSpace(b))
		}
	}
	if b := rule("label"); !strings.Contains(b, "display: flex") && !strings.Contains(b, "display: inline-flex") && !strings.Contains(b, "display: grid") {
		t.Errorf("login CSS: label не блочная цель ≥44px: %q", strings.TrimSpace(b))
	}
	if b := rule(".prefs a"); !strings.Contains(b, "min-width: 44px") {
		t.Errorf("login CSS: .prefs a уже 44px по ширине: %q", strings.TrimSpace(b))
	}
	if strings.Contains(style, "min-height: 40px") {
		t.Error("login CSS: остался min-height: 40px")
	}
}
