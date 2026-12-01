package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// TestSearchTab: вкладка Search собрана целиком — разметка, проводка в app.js
// и паритет переводов. Раньше пропавший контрол или ключ только в одном словаре
// всплывал живым кликом; здесь ловится тестом.
func TestSearchTab(t *testing.T) {
	html, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := fs.ReadFile(FS(), "app.js")
	if err != nil {
		t.Fatal(err)
	}
	page, script := string(html), string(js)

	// 1. Разметка: вкладка, её контролы, связка кнопки и секции.
	for _, id := range []string{
		"tabbtn-search",
		"tab-search",
		"search-dense",
		"search-emb-endpoint",
		"search-emb-model",
		"search-vector-cache",
		"search-rerank",
		"search-rerank-endpoint",
		"search-rerank-model",
		"search-rerank-key",
		"search-prewarm",
		"search-idle",
		"search-save",
		"search-err",
		"search-msg",
	} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html: нет id=%q", id)
		}
	}
	tabBtn := regexp.MustCompile(`<button[^>]*data-tab="search"[^>]*>`).FindString(page)
	if tabBtn == "" {
		t.Fatal(`index.html: нет кнопки вкладки data-tab="search"`)
	}
	if !strings.Contains(tabBtn, `id="tabbtn-search"`) {
		t.Errorf("index.html: кнопка вкладки без id=\"tabbtn-search\": %s", tabBtn)
	}
	if !strings.Contains(tabBtn, `aria-controls="tab-search"`) {
		t.Errorf("index.html: кнопка вкладки не ссылается на секцию: %s", tabBtn)
	}
	section := regexp.MustCompile(`<section[^>]*id="tab-search"[^>]*>`).FindString(page)
	if section == "" {
		t.Fatal(`index.html: нет секции id="tab-search"`)
	}
	if !strings.Contains(section, `aria-labelledby="tabbtn-search"`) {
		t.Errorf("index.html: секция не ссылается на кнопку вкладки: %s", section)
	}

	// 2. app.js: вкладка в списке, свои функции, сохранение через PUT /api/sets/,
	// загрузка данных из afterTab.
	if !regexp.MustCompile(`var TABS = \[[^\]]*'search'`).MatchString(script) {
		t.Error("app.js: в TABS нет 'search'")
	}
	for _, fn := range []string{"renderSearch", "saveSearch", "searchWhen"} {
		if !strings.Contains(script, "function "+fn+"(") {
			t.Errorf("app.js: нет функции %s", fn)
		}
	}
	if !strings.Contains(script, `if (name === 'search') { renderSearch(); }`) {
		t.Error("app.js: afterTab не вызывает renderSearch() для name==='search'")
	}
	if !strings.Contains(script, `send('PUT', '/api/sets/' + encodeURIComponent(set.id), body)`) {
		t.Error("app.js: saveSearch не шлёт PUT /api/sets/")
	}

	// 3. Паритет i18n: каждый ключ из index.html есть ровно раз в DICT.en и в DICT.ru.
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
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`data-i18n(?:-ph|-title|-aria)?="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		key := m[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, d := range []struct {
			name, body string
		}{{"en", en}, {"ru", ru}} {
			if n := strings.Count(d.body, "'"+key+"':"); n != 1 {
				t.Errorf("app.js: ключ %q в DICT.%s встречается %d раз, нужно 1", key, d.name, n)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("index.html: не найдено ни одного ключа data-i18n*")
	}
	// Ключи, которые живут только в app.js: t() зовётся по ним из saveSearch,
	// и пропавший перевод молча отдаёт английский текст.
	for _, key := range []string{
		"search.saved", "search.savedStopped", "search.badIdle",
		"search.denseNeedsModel", "search.rerankNeedsModel",
	} {
		for _, d := range []struct {
			name, body string
		}{{"en", en}, {"ru", ru}} {
			if n := strings.Count(d.body, "'"+key+"':"); n != 1 {
				t.Errorf("app.js: ключ %q в DICT.%s встречается %d раз, нужно 1", key, d.name, n)
			}
		}
	}
}
