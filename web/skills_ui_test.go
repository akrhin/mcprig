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
		"skills-lock-body",
		"skills-lock-empty",
		"skills-lock-count",
		"skills-approve-all",
		"skill-new",
		"skill-dlg",
		"skillform",
		"sk-name",
		"sk-desc",
		"sk-body",
		"sk-res",
		"skill-err",
		"skill-save",
		"skill-cancel",
		"sf-skillsdir",
		"sf-skillspriority",
		"sf-priority-wrap",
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
	for _, fn := range []string{"renderSkills", "loadSkills", "saveSkills", "approveSkill", "openSkill", "saveSkill", "deleteSkill", "parseSkillLines"} {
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
	// Карантин: строки берутся из data.lock, одобрение идёт своим маршрутом и
	// после ответа перечитывает список.
	if !strings.Contains(script, `(data && data.lock)`) {
		t.Error("app.js: renderSkills не берёт data.lock")
	}
	if !strings.Contains(script, `'/skills/approve'`) {
		t.Error("app.js: approveSkill не шлёт POST на /skills/approve")
	}
	if !strings.Contains(script, `$('skills-lock-body')`) {
		t.Error("app.js: нет обработчика кнопок в skills-lock-body")
	}
	// Проводка кнопки одобрения по частям: рендер, селектор, тело POST и
	// listener. Отдельные строки не дают одной подстроке насытить другую.
	// Клик здесь не проигрывается — JS-рантайма у ворот нет, это ручной smoke.
	for _, want := range []string{
		`btn.dataset.skillApprove = ''`,
		`[data-skill-approve]`,
		`{ server: server, skill: skill }`,
		`approveSkill(tr.dataset.server, tr.dataset.skill`,
		`$('skills-lock-body').addEventListener('click'`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки кнопки одобрения %q", want)
		}
	}

	// Одобрение всех, диджест манифеста и источник записи карантина: кнопка
	// шлёт all:true, digest — короткий хеш с полным в title, сервер подписан
	// источником dir/extension.
	for _, want := range []string{
		`function approveAllSkills(`,
		`$('skills-approve-all').addEventListener('click'`,
		`{ all: true }`,
		`t('skills.thDigest')`,
		`t('skills.digestTitle', { approved: row.approvedHash, seen: row.hash })`,
		`row.source === 'dir'`,
		`t('skills.originDir', { server: row.server })`,
		`'skills.originExtension'`,
		`row.active !== true`,
		`t('skills.sourceIgnored')`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки диджеста/источника/одобрения всех %q", want)
		}
	}

	// Пустое состояние ждёт оба источника (каталог набора и серверы), а ключ
	// строки включает сервер: dir-скиллы двух серверов иначе схлопнулись бы.
	for _, want := range []string{
		`counts.dir === 0 && counts.server === 0`,
		`(r.origin || '') + '/' + (r.server || '') + '/' + r.name`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет %q", want)
		}
	}

	// Форма сервера: skillsDir и селект приоритета, который виден только при
	// непустом пути; null снимает оба поля при PUT-слиянии, как у expose.
	for _, want := range []string{
		`v('skillsDir', srv && srv.skillsDir)`,
		`v('skillsPriority', srv && srv.skillsPriority)`,
		`out.skillsDir = skdir || null`,
		`out.skillsPriority = (skdir && val('skillsPriority')) || null`,
		`$('srvform').elements.skillsDir.addEventListener('input', srvPriorityWhen)`,
		`function srvPriorityWhen(`,
		`$('sf-priority-wrap').hidden = !on`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки skillsDir/приоритета в форме сервера %q", want)
		}
	}

	// Редактор скиллов: кнопки только у операторских строк, форма шлёт POST/PUT,
	// удаление — DELETE; вшитые в таблице без кнопок правки.
	for _, want := range []string{
		`$('skill-new').addEventListener('click'`,
		`[data-skill-edit]`,
		`[data-skill-del]`,
		`$('skillform').addEventListener('submit', saveSkill)`,
		`send(editing ? 'PUT' : 'POST', url, body, true)`,
		`(editing ? '/' + encodeURIComponent(editing) : '')`,
		`send('DELETE', '/api/sets/' + encodeURIComponent(st.sel) + '/skills/'`,
		`if (row.origin === 'set' && row.editable) {`,
		`st.skillLoaded = !name;`,
		`if (st.busy || !st.sel || !st.skillLoaded) { return; }`,
		`st.skillLoaded = true;`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки редактора скиллов %q", want)
		}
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
		"skills.lockTitle", "skills.thServer", "skills.thSkill", "skills.thDigest",
		"skills.changed", "skills.approve", "skills.approveFail", "skills.lockEmpty",
		"skills.approveAll",
		"skills.originDir", "skills.originExtension", "skills.sourceIgnored",
		"skills.countServer", "skills.countPending", "skills.countApproved",
		"skills.digestTitle",
		"skills.new", "skills.edit", "skills.delete",
		"skills.formNew", "skills.formEdit", "skills.formSub",
		"skills.fName", "skills.nameHelp", "skills.fDescription", "skills.fBody",
		"skills.fResources", "skills.resourcesHelp", "skills.resFormat",
		"skills.delConfirm", "skills.savedEdit", "skills.deleted",
	} {
		for _, d := range []struct {
			name, body string
		}{{"en", en}, {"ru", ru}} {
			if n := strings.Count(d.body, "'"+key+"':"); n != 1 {
				t.Errorf("app.js: ключ %q в DICT.%s встречается %d раз, нужно 1", key, d.name, n)
			}
		}
	}

	// Плейсхолдеры переводов: без них t() оставит буквальный {server}, а title
	// диджеста потеряет approved/seen.
	keyValue := func(body, key string) string {
		m := regexp.MustCompile(`'` + regexp.QuoteMeta(key) + `': '([^']*)'`).FindStringSubmatch(body)
		if m == nil {
			return ""
		}
		return m[1]
	}
	for _, d := range []struct {
		name, body string
	}{{"en", en}, {"ru", ru}} {
		for _, key := range []string{"skills.originDir", "skills.originExtension"} {
			if !strings.Contains(keyValue(d.body, key), "{server}") {
				t.Errorf("app.js: DICT.%s %q без {server}: %q", d.name, key, keyValue(d.body, key))
			}
		}
		for _, ph := range []string{"{approved}", "{seen}"} {
			if !strings.Contains(keyValue(d.body, "skills.digestTitle"), ph) {
				t.Errorf("app.js: DICT.%s skills.digestTitle без %s: %q", d.name, ph, keyValue(d.body, "skills.digestTitle"))
			}
		}
	}
}
