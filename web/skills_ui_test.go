package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// TestSkillsTab: вкладка Skills собрана целиком — разметка, проводка в app.js
// и паритет переводов. По образцу TestSearchTab: пропавший контрол или ключ
// только в одном словаре раньше всплывал живым кликом, здесь ловится тестом.
func TestSkillsTab(t *testing.T) {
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
		"tabbtn-skills",
		"tab-skills",
		"skills-enabled",
		"skills-count",
		"skills-body",
		"skills-empty",
		"skills-err",
		"skills-msg",
		"skills-warn",
	} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html: нет id=%q", id)
		}
	}
	tabBtn := regexp.MustCompile(`<button[^>]*data-tab="skills"[^>]*>`).FindString(page)
	if tabBtn == "" {
		t.Fatal(`index.html: нет кнопки вкладки data-tab="skills"`)
	}
	if !strings.Contains(tabBtn, `id="tabbtn-skills"`) {
		t.Errorf("index.html: кнопка вкладки без id=\"tabbtn-skills\": %s", tabBtn)
	}
	if !strings.Contains(tabBtn, `aria-controls="tab-skills"`) {
		t.Errorf("index.html: кнопка вкладки не ссылается на секцию: %s", tabBtn)
	}
	section := regexp.MustCompile(`<section[^>]*id="tab-skills"[^>]*>`).FindString(page)
	if section == "" {
		t.Fatal(`index.html: нет секции id="tab-skills"`)
	}
	if !strings.Contains(section, `aria-labelledby="tabbtn-skills"`) {
		t.Errorf("index.html: секция не ссылается на кнопку вкладки: %s", section)
	}

	// 2. app.js: вкладка в списке, свои функции, загрузка из afterTab,
	// сохранение переключателя через PUT /api/sets/.
	if !regexp.MustCompile(`var TABS = \[[^\]]*'skills'`).MatchString(script) {
		t.Error("app.js: в TABS нет 'skills'")
	}
	for _, fn := range []string{"renderSkills", "loadSkills", "saveSkills"} {
		if !strings.Contains(script, "function "+fn+"(") {
			t.Errorf("app.js: нет функции %s", fn)
		}
	}
	if !strings.Contains(script, `if (name === 'skills') { renderSkills(); loadSkills(); }`) {
		t.Error("app.js: afterTab не вызывает renderSkills(); loadSkills() для name==='skills'")
	}
	if !strings.Contains(script, `{ skills: block }`) {
		t.Error("app.js: saveSkills не шлёт PUT с телом skills")
	}
	if !strings.Contains(script, `if (dir) { block.dir = dir; }`) {
		t.Error("app.js: saveSkills не сохраняет dir из последнего GET (PUT заменяет блок целиком)")
	}

	// 3. Паритет i18n для ключей, которые живут только в app.js: t() зовётся по
	// ним из renderSkills/saveSkills, и пропавший перевод молча отдаёт английский.
	// Ключи из index.html (data-i18n) уже проверяет TestSearchTab общим обходом.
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
	for _, key := range []string{
		"skills.ok", "skills.invalid", "skills.fail",
		"skills.saved", "skills.savedStopped",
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
