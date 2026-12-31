package manager

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// loginScript переносит фрагмент #/route с /login в скрытое поле next:
// браузер не отправляет fragment на сервер, без скрипта прямая ссылка после
// парольного входа теряется. Скрипт статический, его хэш разрешён в CSP.
const loginScript = `(function(){var f=document.getElementById("login-form");if(!f)return;var n=f.elements.next;if(!n)return;var h=location.hash;if(!h)return;f.addEventListener("submit",function(){if(!n.value)n.value="/";if(n.value.indexOf("#")<0)n.value+=h;});})();`

var loginScriptHash = func() string {
	sum := sha256.Sum256([]byte(loginScript))
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}()

var contentSecurityPolicy = "default-src 'none'; script-src '" + loginScriptHash + "'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// safeNext пропускает только локальный абсолютный путь (с query и fragment):
// внешние и протокол-относительные адреса превращаются в "/" — открытый
// редирект после входа недопустим.
func safeNext(raw string) string {
	const fallback = "/"
	if raw == "" || len(raw) > 2048 {
		return fallback
	}
	for _, c := range raw {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return fallback
		}
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
		return fallback
	}
	return raw
}

// loginNext читает next из скрытого поля формы (его заполняет шаблон и
// скрипт фрагмента) или query страницы входа и валидирует.
func loginNext(r *http.Request, fromForm bool) string {
	if r == nil {
		return "/"
	}
	raw := ""
	if fromForm {
		raw = r.PostFormValue("next")
	}
	if raw == "" {
		raw = r.URL.Query().Get("next")
	}
	return safeNext(raw)
}

func setHTMLHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
}

func writeHTML(w http.ResponseWriter, status int, tmpl *template.Template, data any) {
	setHTMLHeaders(w)
	w.WriteHeader(status)
	_ = tmpl.Execute(w, data)
}

type loginData struct {
	Lang, Theme string
	Next        string
	Error       string
	LangEN      string
	LangRU      string
	ThemeDark   string
	ThemeLight  string
	T           loginText
}

type loginText struct {
	Title, Skip, Login, Password, Submit                    string
	ErrMissing, ErrTooMany, ErrBad, ErrBadForm, ErrTooLarge string
	Prefs, LangEN, LangRU, ThemeDark, ThemeLight            string
	LangENLabel, LangRULabel, ThemeLabel                    string
}

var loginTexts = map[string]loginText{
	"en": {
		Title:       "mcprig — sign in",
		Skip:        "Skip to content",
		Login:       "Login",
		Password:    "Password",
		Submit:      "Sign in",
		ErrMissing:  "enter login and password",
		ErrTooMany:  "too many sign-in attempts — try again later",
		ErrBad:      "wrong login or password — check the keyboard layout and Caps Lock",
		ErrBadForm:  "the sign-in form is malformed — reload the page",
		ErrTooLarge: "the request body is larger than 1 MB",
		Prefs:       "Language and theme",
		LangEN:      "EN",
		LangRU:      "RU",
		ThemeDark:   "Dark",
		ThemeLight:  "Light",
		LangENLabel: "EN — English",
		LangRULabel: "RU — Russian",
		ThemeLabel:  "Theme",
	},
	"ru": { //nolint:gosec // G101: localized sign-in UI labels, not credentials
		Title:       "mcprig — вход",
		Skip:        "Перейти к содержимому",
		Login:       "Логин",
		Password:    "Пароль",
		Submit:      "Войти",
		ErrMissing:  "укажите логин и пароль",
		ErrTooMany:  "слишком много попыток входа — повторите позже",
		ErrBad:      "неверный логин или пароль — проверьте раскладку и Caps Lock",
		ErrBadForm:  "форма входа повреждена — обновите страницу",
		ErrTooLarge: "тело запроса больше 1 МБ",
		Prefs:       "Язык и тема",
		LangEN:      "EN",
		LangRU:      "RU",
		ThemeDark:   "Тёмная",
		ThemeLight:  "Светлая",
		LangENLabel: "EN — Английский",
		LangRULabel: "RU — Русский",
		ThemeLabel:  "Тема",
	},
}

func loginLangValue(v string) string {
	if v == "en" || v == "ru" {
		return v
	}
	return ""
}

// acceptLanguage выбирает ru, если он предпочтительнее (с учётом q), иначе en.
func acceptLanguage(header string) string {
	best, bestQ := "", 0.0
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag := part
		q := 1.0
		if i := strings.IndexByte(part, ';'); i >= 0 {
			tag = strings.TrimSpace(part[:i])
			for _, p := range strings.Split(part[i+1:], ";") {
				p = strings.TrimSpace(p)
				if strings.HasPrefix(p, "q=") {
					if v, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64); err == nil {
						q = v
					}
				}
			}
		}
		if q <= 0 {
			continue
		}
		tag = strings.ToLower(tag)
		if i := strings.IndexByte(tag, '-'); i >= 0 {
			tag = tag[:i]
		}
		lang := ""
		switch tag {
		case "ru":
			lang = "ru"
		case "en":
			lang = "en"
		default:
			continue
		}
		if q > bestQ || (q == bestQ && lang == "ru") {
			best, bestQ = lang, q
		}
	}
	if best == "ru" {
		return "ru"
	}
	return "en"
}

// loginLang: ?lang=en|ru главнее Accept-Language; у POST формы ещё и скрытое
// поле lang, чтобы ошибка осталась на языке формы.
func loginLang(r *http.Request, fromForm bool) string {
	if fromForm {
		if l := loginLangValue(r.PostFormValue("lang")); l != "" {
			return l
		}
	}
	if l := loginLangValue(r.URL.Query().Get("lang")); l != "" {
		return l
	}
	return acceptLanguage(r.Header.Get("Accept-Language"))
}

func loginThemeValue(v string) string {
	if v == "dark" || v == "light" {
		return v
	}
	return ""
}

// loginTheme: ?theme=dark|light главнее системы; у POST формы ещё и скрытое
// поле theme, чтобы ошибка не сбрасывала выбранную тему.
func loginTheme(r *http.Request, fromForm bool) string {
	if fromForm {
		if th := loginThemeValue(r.PostFormValue("theme")); th != "" {
			return th
		}
	}
	return loginThemeValue(r.URL.Query().Get("theme"))
}

// loginQueryLink меняет один параметр, сохраняя остальные параметры адреса.
func loginQueryLink(r *http.Request, key, value string) string {
	q := url.Values{}
	if r != nil {
		for k, vs := range r.URL.Query() {
			q[k] = append([]string(nil), vs...)
		}
	}
	if value == "" {
		q.Del(key)
	} else {
		q.Set(key, value)
	}
	if enc := q.Encode(); enc != "" {
		return "/login?" + enc
	}
	return "/login"
}

func loginView(r *http.Request, lang, theme, errKey string, fromForm bool) loginData {
	if lang != "ru" {
		lang = "en"
	}
	t := loginTexts[lang]
	d := loginData{
		Lang: lang, Theme: theme, Next: loginNext(r, fromForm), T: t,
		LangEN: loginQueryLink(r, "lang", "en"), LangRU: loginQueryLink(r, "lang", "ru"),
		ThemeDark: loginQueryLink(r, "theme", "dark"), ThemeLight: loginQueryLink(r, "theme", "light"),
	}
	switch errKey {
	case "missing":
		d.Error = t.ErrMissing
	case "tooMany":
		d.Error = t.ErrTooMany
	case "bad":
		d.Error = t.ErrBad
	case "badForm":
		d.Error = t.ErrBadForm
	case "tooLarge":
		d.Error = t.ErrTooLarge
	}
	return d
}

func loginPageData(lang, errKey string) loginData {
	return loginView(nil, lang, "", errKey, false)
}

func loginPageDataFor(r *http.Request, fromForm bool, errKey string) loginData {
	return loginView(r, loginLang(r, fromForm), loginTheme(r, fromForm), errKey, fromForm)
}

var loginTemplate = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="{{.Lang}}"{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark light">
<title>{{.T.Title}}</title>
<style>
:root {
  color-scheme: dark;
  --bg: #0c0f13; --surface: #151a21; --line: #35404e;
  --text: #e7edf4; --text-dim: #9aa8b6; --accent: #6ea8fe;
  --accent-ink: #08111f; --err: #f2776e; --accent-soft: #17283e;
}
@media (prefers-color-scheme: light) {
  :root:not([data-theme="dark"]) {
    color-scheme: light;
    --bg: #f7f8fa; --surface: #ffffff; --line: #c3ccd8;
    --text: #0f151d; --text-dim: #4a5563; --accent: #1d5fd0;
    --accent-ink: #ffffff; --err: #b62d22; --accent-soft: #e7effc;
  }
}
:root[data-theme="light"] {
  color-scheme: light;
  --bg: #f7f8fa; --surface: #ffffff; --line: #c3ccd8;
  --text: #0f151d; --text-dim: #4a5563; --accent: #1d5fd0;
  --accent-ink: #ffffff; --err: #b62d22; --accent-soft: #e7effc;
}
* { box-sizing: border-box; }
html, body { margin: 0; }
body {
  min-height: 100vh; display: grid; place-items: center; padding: 1rem;
  background: var(--bg); color: var(--text); font: 15px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif;
}
.skip {
  position: absolute; left: .75rem; top: -3rem; display: inline-flex; align-items: center;
  min-height: 44px; padding: .5rem .75rem;
  background: var(--surface); color: var(--text); border: 1px solid var(--line); border-radius: 6px;
}
.skip:focus { top: .75rem; z-index: 2; }
:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
main {
  width: 100%; max-width: 22rem; padding: 1.5rem;
  background: var(--surface); border: 1px solid var(--line); border-radius: 10px;
}
main:focus { outline: none; }
h1 { margin: 0 0 1rem; font-size: 1.35rem; }
label {
  display: flex; align-items: center; min-height: 44px;
  margin: .5rem 0 0; color: var(--text-dim); font-size: .8rem;
}
input {
  width: 100%; min-height: 44px; padding: .45rem .6rem;
  color: var(--text); background: var(--bg); border: 1px solid var(--line); border-radius: 6px; font: inherit;
}
input:focus-visible { outline-offset: 1px; border-color: var(--accent); }
button {
  margin-top: 1.25rem; min-height: 44px; width: 100%; padding: .5rem 1rem;
  color: var(--accent-ink); background: var(--accent); border: 1px solid var(--accent);
  border-radius: 6px; font: inherit; font-weight: 600; cursor: pointer;
}
button:hover { filter: brightness(1.06); }
.err {
  margin: .75rem 0 0; padding: .55rem .7rem; color: var(--err);
  background: var(--accent-soft); border: 1px solid var(--err); border-radius: 6px;
}
.prefs {
  display: flex; flex-wrap: wrap; gap: .35rem; margin: 0 0 1rem;
}
.prefs a {
  display: inline-flex; align-items: center; justify-content: center; min-height: 44px; min-width: 44px; padding: 0 .6rem;
  color: var(--text); background: var(--bg); border: 1px solid var(--line);
  border-radius: 6px; font-size: .85rem; text-decoration: none;
}
.prefs a[aria-current="true"] {
  color: var(--accent-ink); background: var(--accent); border-color: var(--accent);
}
</style>
</head>
<body>
<a class="skip" href="#content">{{.T.Skip}}</a>
<main id="content" tabindex="-1">
<h1>mcprig</h1>
<nav class="prefs" aria-label="{{.T.Prefs}}">
<a href="{{.LangEN}}" lang="en" hreflang="en" aria-label="{{.T.LangENLabel}}"{{if eq .Lang "en"}} aria-current="true"{{end}}>{{.T.LangEN}}</a>
<a href="{{.LangRU}}" lang="ru" hreflang="ru" aria-label="{{.T.LangRULabel}}"{{if eq .Lang "ru"}} aria-current="true"{{end}}>{{.T.LangRU}}</a>
<a href="{{.ThemeDark}}" aria-label="{{.T.ThemeLabel}}: {{.T.ThemeDark}}"{{if eq .Theme "dark"}} aria-current="true"{{end}}>{{.T.ThemeDark}}</a>
<a href="{{.ThemeLight}}" aria-label="{{.T.ThemeLabel}}: {{.T.ThemeLight}}"{{if eq .Theme "light"}} aria-current="true"{{end}}>{{.T.ThemeLight}}</a>
</nav>
{{if .Error}}<p class="err" role="alert">{{.Error}}</p>{{end}}
<form id="login-form" method="post" action="/api/login">
<input type="hidden" name="lang" value="{{.Lang}}">
<input type="hidden" name="theme" value="{{.Theme}}">
<input type="hidden" name="next" value="{{.Next}}">
<label for="user">{{.T.Login}}</label>
<input id="user" name="user" autocomplete="username" autofocus>
<label for="password">{{.T.Password}}</label>
<input id="password" name="password" type="password" autocomplete="current-password">
<button type="submit">{{.T.Submit}}</button>
</form>
</main>
<script>` + loginScript + `</script>
</body>
</html>
`))

type loginOffData struct {
	Lang, Theme, Title, Heading, Body, Home string
}

var loginOffTexts = map[string]loginOffData{
	"en": {
		Title:   "mcprig — password sign-in disabled",
		Heading: "Password sign-in is disabled",
		Body:    "This panel accepts access through a trusted reverse proxy: it checks the MCPRIG_PROXY_SECRET header. Password sign-in is not configured (or MCPRIG_AUTH=off disables panel auth).",
		Home:    "Open the panel",
	},
	"ru": {
		Title:   "mcprig — вход по паролю отключён",
		Heading: "Вход по паролю отключён",
		Body:    "Панель работает через доверенный обратный прокси: доступ проверяется по заголовку MCPRIG_PROXY_SECRET. Вход по паролю не настроен (или MCPRIG_AUTH=off отключает проверку входа).",
		Home:    "Открыть панель",
	},
}

func loginOffPageData(lang, theme string) loginOffData {
	if lang != "ru" {
		lang = "en"
	}
	d := loginOffTexts[lang]
	d.Lang = lang
	d.Theme = loginThemeValue(theme)
	return d
}

var loginOffTemplate = template.Must(template.New("login-off").Parse(`<!doctype html>
<html lang="{{.Lang}}"{{if .Theme}} data-theme="{{.Theme}}"{{end}}>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark light">
<title>{{.Title}}</title>
<style>
:root { color-scheme: dark; --bg:#0c0f13; --surface:#151a21; --line:#35404e; --text:#e7edf4; --dim:#9aa8b6; --accent:#6ea8fe; --ink:#08111f; }
@media (prefers-color-scheme: light) { :root:not([data-theme="dark"]) { color-scheme: light; --bg:#f7f8fa; --surface:#fff; --line:#c3ccd8; --text:#0f151d; --dim:#4a5563; --accent:#1d5fd0; --ink:#fff; } }
:root[data-theme="light"] { color-scheme: light; --bg:#f7f8fa; --surface:#fff; --line:#c3ccd8; --text:#0f151d; --dim:#4a5563; --accent:#1d5fd0; --ink:#fff; }
* { box-sizing: border-box; }
html, body { margin: 0; }
body { min-height: 100vh; display: grid; place-items: center; padding: 1rem; background: var(--bg); color: var(--text); font: 15px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; }
main { width: 100%; max-width: 26rem; padding: 1.5rem; background: var(--surface); border: 1px solid var(--line); border-radius: 10px; }
:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
h1 { margin: 0 0 .75rem; font-size: 1.3rem; }
p { margin: 0 0 1rem; color: var(--dim); }
a { display: inline-flex; align-items: center; min-height: 40px; padding: 0 .9rem; color: var(--ink); background: var(--accent); border: 1px solid var(--accent); border-radius: 6px; font-weight: 600; text-decoration: none; }
</style>
</head>
<body>
<main id="content">
<h1>{{.Heading}}</h1>
<p>{{.Body}}</p>
<a href="/">{{.Home}}</a>
</main>
</body>
</html>
`))
