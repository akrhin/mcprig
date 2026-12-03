package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func readPanel(t *testing.T) (string, string) {
	t.Helper()
	js, err := fs.ReadFile(FS(), "app.js")
	if err != nil {
		t.Fatal(err)
	}
	html, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(js), string(html)
}

// TestAPIErrText: известные ошибки демона переводятся только при en, и все
// ответы API идут через один переводчик — иначе английская панель снова
// показывала бы русский текст.
func TestAPIErrText(t *testing.T) {
	script, _ := readPanel(t)

	if !strings.Contains(script, "function apiErrText(msg)") {
		t.Fatal("app.js: нет функции apiErrText")
	}
	if !strings.Contains(script, "if (lang === 'ru' || !msg) { return msg; }") {
		t.Error("app.js: apiErrText не возвращает строку как есть при ru или пустой")
	}
	if !strings.Contains(script, "throw new Error(apiErrText(data.error || ('HTTP ' + r.status)))") {
		t.Error("app.js: send() не переводит ошибку API через apiErrText")
	}
	for _, want := range []string{
		"k + ': ' + apiErrText(m[k])",
		"errBox.textContent = apiErrText(r.reloadError);",
		"apiErrText(r.restartError)",
		"apiErrText(names.length",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет перевода поля успеха %q", want)
		}
	}

	// Таблица: непустая, переводы без кириллицы (по содержанию таблицу не
	// сверяем — она растёт вместе с текстами демона).
	start := strings.Index(script, "var API_ERR_EN = {")
	if start < 0 {
		t.Fatal("app.js: нет API_ERR_EN")
	}
	rest := script[start:]
	end := strings.Index(rest, "\n  };")
	if end < 0 {
		t.Fatal("app.js: API_ERR_EN не закрыт")
	}
	cyr := regexp.MustCompile(`\p{Cyrillic}`)
	pairs := regexp.MustCompile(`'((?:\\'|[^'])*)': '([^']*)'`).FindAllStringSubmatch(rest[:end], -1)
	if len(pairs) < 20 {
		t.Fatalf("app.js: в API_ERR_EN %d точных строк, ожидалось не меньше 20", len(pairs))
	}
	for _, p := range pairs {
		if cyr.MatchString(p[2]) {
			t.Errorf("app.js: перевод ошибки %q содержит кириллицу: %q", p[1], p[2])
		}
	}

	rulesAt := strings.Index(script, "var API_ERR_RULES = [")
	if rulesAt < 0 {
		t.Fatal("app.js: нет API_ERR_RULES")
	}
	rules := script[rulesAt:]
	if end := strings.Index(rules, "\n  ];"); end >= 0 {
		rules = rules[:end]
	} else {
		t.Fatal("app.js: API_ERR_RULES не закрыт")
	}
	rs := regexp.MustCompile(`\[/([^/]+)/, '([^']*)'\]`).FindAllStringSubmatch(rules, -1)
	if len(rs) < 20 {
		t.Fatalf("app.js: в API_ERR_RULES %d правил, ожидалось не меньше 20", len(rs))
	}
	for _, p := range rs {
		if cyr.MatchString(p[2]) {
			t.Errorf("app.js: перевод по правилу %q содержит кириллицу: %q", p[1], p[2])
		}
	}
}

// TestDeleteTextStopsRunningSets: confirm удаления сервера называет наборы,
// которые сейчас остановятся, и текст есть в обоих словарях.
func TestDeleteTextStopsRunningSets(t *testing.T) {
	script, _ := readPanel(t)

	fn := regexp.MustCompile(`(?s)function deleteText\(name\) \{.*?\n  \}`).FindString(script)
	if fn == "" {
		t.Fatal("app.js: нет функции deleteText")
	}
	for _, want := range []string{
		"runtime && s.runtime.running",
		"t('form.deleteStops', { sets: stops.join(', ') })",
	} {
		if !strings.Contains(fn, want) {
			t.Errorf("deleteText: нет %q", want)
		}
	}

	dictAt := strings.Index(script, "var DICT = {")
	if dictAt < 0 {
		t.Fatal("app.js: нет DICT")
	}
	dict := script[dictAt:]
	ruAt := strings.Index(dict, "\n    ru: {")
	if ruAt < 0 {
		t.Fatal("app.js: в DICT нет блока ru")
	}
	en, ru := dict[:ruAt], dict[ruAt:]
	if end := strings.Index(ru, "\n  }"); end >= 0 {
		ru = ru[:end]
	}
	for _, d := range []struct{ name, body string }{{"en", en}, {"ru", ru}} {
		if n := strings.Count(d.body, "'form.deleteStops':"); n != 1 {
			t.Errorf("app.js: ключ form.deleteStops в DICT.%s встречается %d раз, нужно 1", d.name, n)
		}
	}
}

// TestIssuedKeyBanner: плашка «ключ показывается один раз» запоминает id ключа
// и гаснет только при его собственном отзыве.
func TestIssuedKeyBanner(t *testing.T) {
	script, _ := readPanel(t)

	for _, want := range []string{
		"issuedKey: '',",
		"st.issuedKey = (r && r.key && r.key.id) || '';",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки issuedKey: %q", want)
		}
	}

	at := strings.Index(script, "var revoke = e.target.closest('[data-revoke]');")
	if at < 0 {
		t.Fatal("app.js: нет обработчика отзыва ключа")
	}
	body := script[at:]
	if end := strings.Index(body, "$('key-list').addEventListener('keydown'"); end >= 0 {
		body = body[:end]
	}
	check := "if (revoke.dataset.revoke === st.issuedKey) {"
	ifAt := strings.Index(body, check)
	if ifAt < 0 {
		t.Fatal("app.js: отзыв не сравнивает revoke.dataset.revoke с st.issuedKey")
	}
	open := ifAt + len(check)
	close := strings.Index(body[open:], "\n        }")
	if close < 0 {
		t.Fatal("app.js: не найден конец блока сравнения с issuedKey")
	}
	inner := body[open : open+close]
	for _, want := range []string{
		"st.issuedKey = '';",
		"$('new-key').textContent = '';",
		"show($('new-key-box'), false);",
	} {
		if !strings.Contains(inner, want) {
			t.Errorf("app.js: отзыв своего ключа не гасит плашку в теле if: нет %q", want)
		}
	}
	if !strings.Contains(script, "rev.dataset.revoke = k.id") {
		t.Error("app.js: кнопка отзыва не несёт id ключа (rev.dataset.revoke = k.id)")
	}
}
