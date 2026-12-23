package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Тесты поведения панели по аудиту UI (fixer B): статические проверки
// app.js/index.html, как в остальных web/*_test.go. JS-рантайма у ворот нет,
// поэтому проверяются конкретные ветки и проводка, которых без фикса нет.

func bAuditRead(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(FS(), name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func bAuditPanel(t *testing.T) (string, string) {
	t.Helper()
	return phase4NormalizeEOL(bAuditRead(t, "app.js")), phase4NormalizeEOL(bAuditRead(t, "index.html"))
}

func bAuditFn(script, name string) string {
	re := regexp.MustCompile(`(?s)function ` + regexp.QuoteMeta(name) + `\([^)]*\) \{.*?\n  \}`)
	return re.FindString(script)
}

func bAuditVarFn(script, name string) string {
	re := regexp.MustCompile(`(?s)var ` + regexp.QuoteMeta(name) + ` = function \([^)]*\) \{.*?\n  \};`)
	return re.FindString(script)
}

// bAuditSlice вырезает фрагмент от start до end (или до конца строки).
func bAuditSlice(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	rest := s[i:]
	if end == "" {
		return rest
	}
	j := strings.Index(rest, end)
	if j < 0 {
		return rest
	}
	return rest[:j]
}

func bAuditDict(t *testing.T, script string) (string, string) {
	t.Helper()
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
	if end := strings.Index(ru, "\n  };"); end >= 0 {
		ru = ru[:end]
	}
	return en, ru
}

func bAuditDictValue(body, key string) string {
	marker := "'" + key + "':"
	i := strings.Index(body, marker)
	if i < 0 {
		return ""
	}
	rest := strings.TrimSpace(body[i+len(marker):])
	if !strings.HasPrefix(rest, "'") {
		return ""
	}
	for j := 1; j < len(rest); j++ {
		if rest[j] == '\'' && rest[j-1] != '\\' {
			return rest[1:j]
		}
	}
	return ""
}

func bAuditDictCount(body, key string) int {
	return strings.Count(body, "'"+key+"':")
}

func bAuditNeedFn(t *testing.T, script, name string) string {
	t.Helper()
	fn := bAuditFn(script, name)
	if fn == "" {
		t.Fatalf("app.js: нет функции %s", name)
	}
	return fn
}

// TestAuditThemeSingleSourceJS (M4): схема, первая палитра и подписи живут
// только в theme.js; меню строится из window.MCPRIG_THEMES и сохраняет a11y.
func TestAuditThemeSingleSourceJS(t *testing.T) {
	script, html := bAuditPanel(t)
	if !strings.Contains(script, "window.MCPRIG_THEMES") {
		t.Error("app.js: не читает window.MCPRIG_THEMES")
	}
	for _, dead := range []string{"var SCHEMES = {", "var FIRST = {", "function schemeKey("} {
		if strings.Contains(script, dead) {
			t.Errorf("app.js: остался локальный дубль таблиц темы %q", dead)
		}
	}
	if !strings.Contains(script, "THEMES.schemeKey") || !strings.Contains(script, "THEMES.schemes") {
		t.Error("app.js: меню темы не использует schemes/schemeKey из window.MCPRIG_THEMES")
	}
	if !strings.Contains(script, "var THEMES = window.MCPRIG_THEMES || {};") {
		t.Error("app.js: нет безопасного чтения window.MCPRIG_THEMES с fallback")
	}
	if regexp.MustCompile(`\bdata-(?:theme|palette)-opt=|data-family=`).MatchString(html) {
		t.Error("index.html: статический список кнопок тем/палитр вернулся")
	}

	item := bAuditNeedFn(t, script, "themeMenuItem")
	for _, want := range []string{
		"b.setAttribute('role', 'menuitemradio')",
		"b.setAttribute(attr, id)",
		"b.setAttribute('aria-checked', 'false')",
		"var sw = el('span', 'sw')",
		"sw.setAttribute('aria-hidden', 'true')",
		"sw.appendChild(el('i'))",
		"var txt = el('span', 'menu-txt', t(labelKey))",
		"txt.dataset.i18n = labelKey",
		"var check = el('span', 'menu-check')",
		"check.setAttribute('aria-hidden', 'true')",
	} {
		if !strings.Contains(item, want) {
			t.Errorf("themeMenuItem: нет %q", want)
		}
	}
	build := bAuditNeedFn(t, script, "buildThemeMenu")
	for _, want := range []string{
		"var schemes = themeSchemes();",
		"var themes = Object.keys(schemes || {});",
		"var labels = THEMES.labels || {};",
		"g.setAttribute('role', 'group');",
		"g.dataset.family = family;",
		"g.dataset.i18nAria = roleLabel;",
		"label.dataset.i18n = roleLabel;",
		"themeMenuItem('data-theme-opt', name, themeLabels[name] || ('theme.' + name))",
		"themeMenuItem('data-palette-opt', pal, paletteLabels[pal] || ('pal.' + pal.replace(/-/g, '')))",
		"menu.replaceChildren(frag);",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("buildThemeMenu: нет %q", want)
		}
	}

	// старт: меню строится до translate/applyThemeMenu; i18n-ключи есть в en и ru
	if bi, ai := strings.Index(script, "buildThemeMenu();"), strings.LastIndex(script, "applyThemeMenu();"); bi < 0 || ai < 0 || bi > ai {
		t.Error("boot: buildThemeMenu должен идти до applyThemeMenu")
	}
	themeJS := bAuditRead(t, "theme.js")
	themeLabels, groupLabels, paletteLabels := themeLabelMaps(t, themeJS)
	en, ru := bAuditDict(t, script)
	checkKey := func(k string) {
		if bAuditDictCount(en, k) != 1 || bAuditDictCount(ru, k) != 1 {
			t.Errorf("DICT: подписи меню %q нет ровно раз в en и ru", k)
		}
		if bAuditDictValue(en, k) == "" || bAuditDictValue(ru, k) == "" {
			t.Errorf("DICT: пустая подпись меню %q", k)
		}
	}
	for _, m := range []map[string]string{themeLabels, groupLabels, paletteLabels} {
		for _, k := range m {
			checkKey(k)
		}
	}

	// начальное состояние и клавиатура/фокус меню
	apply := bAuditNeedFn(t, script, "applyThemeMenu")
	for _, want := range []string{
		"b.setAttribute('aria-checked', String(b.dataset.themeOpt === theme));",
		"b.setAttribute('aria-checked', String(b.dataset.paletteOpt === palette));",
		"g.hidden = g.dataset.family !== theme;",
	} {
		if !strings.Contains(apply, want) {
			t.Errorf("applyThemeMenu: нет %q", want)
		}
	}
	closeFn := bAuditNeedFn(t, script, "closeThemeMenu")
	for _, want := range []string{
		"$('theme-menu').hidden = true;",
		"$('theme-btn').setAttribute('aria-expanded', 'false');",
		"if (back) { $('theme-btn').focus(); }",
	} {
		if !strings.Contains(closeFn, want) {
			t.Errorf("closeThemeMenu: нет %q", want)
		}
	}
	open := bAuditSlice(script, "$('theme-btn').addEventListener('click'", "$('theme-menu').addEventListener('click'")
	for _, want := range []string{
		"this.setAttribute('aria-expanded', String(open));",
		`var cur = document.querySelector('[data-theme-opt][aria-checked="true"]');`,
		"if (cur) { cur.focus(); }",
	} {
		if !strings.Contains(open, want) {
			t.Errorf("theme-btn click: нет %q", want)
		}
	}
}

// TestAuditCopyButton (F1 + M11): у #copy нет конфликтующего aria-label,
// кнопка выключена без URL, обработчик не копирует «—».
func TestAuditCopyButton(t *testing.T) {
	script, _ := bAuditPanel(t)
	rc := bAuditNeedFn(t, script, "renderChrome")
	if strings.Contains(rc, "$('copy').setAttribute('aria-label'") {
		t.Error("renderChrome: #copy снова получает aria-label, расходящийся с видимым текстом")
	}
	if !regexp.MustCompile(`copyBtn\.disabled = [^\n]*url === '—'`).MatchString(rc) {
		t.Errorf("renderChrome: #copy не выключается без url: %s", rc)
	}
	handler := bAuditSlice(script, "$('copy').addEventListener('click'", "$('key-copy').addEventListener")
	if handler == "" {
		t.Fatal("app.js: нет обработчика #copy")
	}
	if !strings.Contains(handler, "url === '—'") || !strings.Contains(handler, "{ return; }") {
		t.Errorf("#copy click: нет guard от «—»/пустого url: %s", handler)
	}
	if !strings.Contains(handler, "copyText(url") {
		t.Error("#copy click: не передаёт url в copyText")
	}
}

// TestAuditCopyHelperAndAuthCopy (M3 + M4): таймер и исходник на кнопке,
// auth-copy идёт через copyText с проверкой Clipboard API; при её отсутствии
// или отказе работает настоящий legacy-fallback через execCommand('copy').
func TestAuditCopyHelperAndAuthCopy(t *testing.T) {
	script, _ := bAuditPanel(t)
	if strings.Contains(script, "var copyTimer = 0;") {
		t.Error("app.js: общий copyTimer всё ещё один на все кнопки")
	}
	ct := bAuditNeedFn(t, script, "copyText")
	for _, want := range []string{"btn._copyBack", "btn._copyTimer", "clearTimeout(btn._copyTimer)"} {
		if !strings.Contains(ct, want) {
			t.Errorf("copyText: нет %q", want)
		}
	}
	if n := strings.Count(script, "navigator.clipboard.writeText("); n != 1 {
		t.Errorf("app.js: вызов navigator.clipboard.writeText встречается %d раз, должен только в copyText", n)
	}
	authCopy := bAuditSlice(script, "$('auth-copy').addEventListener('click'", "$('auth-close')")
	if authCopy == "" {
		authCopy = bAuditSlice(script, "$('auth-copy').addEventListener('click'", "/* ---------- новый набор")
	}
	if !strings.Contains(authCopy, "copyText(url, this)") {
		t.Errorf("#auth-copy не использует copyText: %s", authCopy)
	}
	if strings.Contains(authCopy, "navigator.clipboard") {
		t.Error("#auth-copy всё ещё сырой navigator.clipboard")
	}
	if strings.Contains(ct, "done(false);") {
		t.Error("copyText: снова сообщает об ошибке без попытки fallback")
	}
	for _, want := range []string{
		"function () { done(legacyCopy(text)); }",
		"then(function () { done(true); }, fallback)",
		"} else {\n      fallback();",
	} {
		if !strings.Contains(ct, want) {
			t.Errorf("copyText: нет %q", want)
		}
	}
	legacy := bAuditNeedFn(t, script, "legacyCopy")
	for _, want := range []string{
		"document.createElement('textarea')",
		"ta.className = 'copy-sink';",
		"ta.value = text;",
		"ta.setAttribute('readonly', '')",
		"document.execCommand('copy')",
		"cloneRange()",
		"removeChild(ta)",
		"active.focus(",
		"return !!ok;",
	} {
		if !strings.Contains(legacy, want) {
			t.Errorf("legacyCopy: нет %q", want)
		}
	}
	css := uiAuditFile(t, "app.css")
	sink := cssRule(css, ".copy-sink")
	if sink == "" {
		t.Error("app.css: нет класса .copy-sink для временного поля копирования")
	}
	if strings.Contains(sink, "display: none") || strings.Contains(sink, "visibility: hidden") {
		t.Errorf(".copy-sink прячет поле способом, ломающим выделение: %q", strings.TrimSpace(sink))
	}
}

// TestAuditCallsStatePreserved (M5 + L6): таблица вызовов переживает такт 5 с,
// ключи строк уникальны, мёртвый тернарник убран.
func TestAuditCallsStatePreserved(t *testing.T) {
	script, _ := bAuditPanel(t)
	rc := bAuditNeedFn(t, script, "renderCalls")
	for _, want := range []string{
		"querySelector('.call-err.is-open')",
		"tr.dataset.key = x.key;",
		"aria-expanded",
		"focusKey",
		"openKeys[x.key]",
	} {
		if !strings.Contains(rc, want) {
			t.Errorf("renderCalls: не сохраняет раскрытие/фокус/ключ %q", want)
		}
	}
	if strings.Contains(rc, "'dot' + (c.failed ? '' : '')") {
		t.Error("renderCalls: мёртвый тернарник 'dot' + (c.failed ? '' : '') остался")
	}
	if !strings.Contains(rc, "el('span', 'dot')") {
		t.Error("renderCalls: точка статуса собирается не одной строкой el('span', 'dot')")
	}
	if !strings.Contains(rc, "c.seq != null") {
		t.Error("renderCalls: ключ строки не учитывает c.seq")
	}
}

// TestAuditHostCallsUniqueKey (M5): ключ host-calls не схлопывает разные вызовы.
func TestAuditHostCallsUniqueKey(t *testing.T) {
	script, _ := bAuditPanel(t)
	hc := bAuditNeedFn(t, script, "renderHostCalls")
	keyStart := strings.Index(hc, "sync($('host-calls-body')")
	if keyStart < 0 {
		t.Fatal("renderHostCalls: нет sync")
	}
	tail := hc[keyStart:]
	if !strings.Contains(hc, "var seen = {};") || !strings.Contains(tail, "function (c) {") {
		t.Error("host-calls ключ (M5): нет счётчика повторов seen или сигнатуры без индекса")
	}
	for _, want := range []string{
		"var base = c.time",
		"if (c.seq != null) { return 's' + c.seq + '|' + base; }",
		"var n = seen[base] = (seen[base] || 0) + 1;",
		"return 'n' + base + '#' + n;",
	} {
		if !strings.Contains(tail, want) {
			t.Errorf("host-calls ключ (M5): нет %q", want)
		}
	}
	if strings.Contains(tail, "function (c, i)") || strings.Contains(tail, "+ i") {
		t.Error("host-calls ключ зависит от индекса массива — новый вызов в начале сдвинет все ключи и sync пересоздаст DOM/потеряет фокус")
	}
	if strings.Contains(hc, "return c.time + c.set + c.server + c.tool;") {
		t.Error("host-calls: старый коллизионный ключ time+set+server+tool остался")
	}
}

// TestAuditRelangDynamicBlocks (M6): relang перерисовывает Tools/Search/логи.
func TestAuditRelangDynamicBlocks(t *testing.T) {
	script, _ := bAuditPanel(t)
	relang := bAuditVarFn(script, "relang")
	if relang == "" {
		t.Fatal("app.js: нет relang")
	}
	for _, want := range []string{
		"renderTools();",
		"fillToolsServers(st.tools || []);",
		"renderSearch();",
		"$('srvlog-dlg').open",
		"renderSrvLog(srvLog.lines)",
		"paintSrvLogErr();",
		"renderLog(st.logLines)",
	} {
		if !strings.Contains(relang, want) {
			t.Errorf("relang: нет %q", want)
		}
	}
	load := bAuditNeedFn(t, script, "loadSrvLog")
	for _, want := range []string{"srvLog.lines =", "srvLog.err =", "paintSrvLogErr();"} {
		if !strings.Contains(load, want) {
			t.Errorf("loadSrvLog: не сохраняет данные для relang %q", want)
		}
	}
}

// TestAuditFocusAfterRemovalAndToken (M7): фокус не теряется, токен не висит в DOM.
func TestAuditFocusAfterRemovalAndToken(t *testing.T) {
	script, _ := bAuditPanel(t)
	if bAuditFn(script, "focusRowAfter") == "" {
		t.Fatal("app.js: нет focusRowAfter")
	}
	ok := bAuditNeedFn(t, script, "openKeys")
	for _, want := range []string{"$('new-key').textContent = '';", "st.issuedKey = '';"} {
		if !strings.Contains(ok, want) {
			t.Errorf("openKeys: при скрытии плашки не чистит %q", want)
		}
	}
	if !strings.Contains(bAuditNeedFn(t, script, "delServerRow"), "focusRowAfter(") {
		t.Error("delServerRow: фокус не переводится после удаления")
	}
	if !strings.Contains(bAuditNeedFn(t, script, "deleteSkill"), "focusRowAfter(") {
		t.Error("deleteSkill: фокус не переводится после удаления")
	}
	revoke := bAuditSlice(script, "var revoke = e.target.closest('[data-revoke]');", "$('key-list').addEventListener('keydown'")
	if !strings.Contains(revoke, "focusRowAfter(list") {
		t.Error("revoke: фокус не переводится со скрытой кнопки отзыва")
	}
}

// TestAuditAddFormState (M9): aria-expanded #add-toggle синхронизируется.
func TestAuditAddFormState(t *testing.T) {
	script, _ := bAuditPanel(t)
	set := bAuditNeedFn(t, script, "setAddOpen")
	for _, want := range []string{
		"form.hidden = !open;",
		"$('add-toggle').setAttribute('aria-expanded', String(!!open));",
	} {
		if !strings.Contains(set, want) {
			t.Errorf("setAddOpen: нет %q", want)
		}
	}
	block := bAuditSlice(script, "var form = $('addform');", "/* ---------- ключи ---------- */")
	for _, want := range []string{
		"setAddOpen(open);",
		"setAddOpen(true);",
		"setAddOpen(false);",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("форма набора: нет синхронизации %q", want)
		}
	}
	if n := strings.Count(block, "setAddOpen(false);"); n < 2 {
		t.Errorf("форма набора: setAddOpen(false) встречается %d раз, ждём cancel+submit", n)
	}
}

// TestAuditAddFormDoubleSubmit (F3): двойной клик не шлёт два POST.
func TestAuditAddFormDoubleSubmit(t *testing.T) {
	script, _ := bAuditPanel(t)
	block := bAuditSlice(script, "var form = $('addform');", "/* ---------- ключи ---------- */")
	for _, want := range []string{
		"if (st.busy) { return; }",
		`var addBtn = form.querySelector('button[type="submit"]');`,
		"st.busy = true;",
		"if (addBtn) { addBtn.disabled = true; }",
		"st.busy = false;",
		"if (addBtn) { addBtn.disabled = false; }",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("addform submit: нет защиты от двойного клика %q", want)
		}
	}
}

// TestAuditRailOffCanvas (H2): закрытый off-canvas рейл inert/aria-hidden,
// открытый — focus trap, десктоп не прячется.
func TestAuditRailOffCanvas(t *testing.T) {
	script, _ := bAuditPanel(t)
	if !strings.Contains(script, "var RAIL_MQ = '(max-width: 859px)';") {
		t.Error("app.js: breakpoint off-canvas рейла не совпадает с CSS 859px")
	}
	for _, fnName := range []string{"railOffCanvas", "syncRailInert"} {
		if bAuditFn(script, fnName) == "" {
			t.Errorf("app.js: нет функции %s", fnName)
		}
	}
	sync := bAuditNeedFn(t, script, "syncRailInert")
	for _, want := range []string{
		"rail.setAttribute('inert', '')",
		"rail.setAttribute('aria-hidden', 'true')",
		"rail.removeAttribute('inert')",
		"rail.removeAttribute('aria-hidden')",
		"railOffCanvas() && !document.body.classList.contains('rail-open')",
	} {
		if !strings.Contains(sync, want) {
			t.Errorf("syncRailInert: нет %q", want)
		}
	}
	for _, fnName := range []string{"openRail", "closeRail", "applyRail"} {
		if !strings.Contains(bAuditNeedFn(t, script, fnName), "syncRailInert();") {
			t.Errorf("%s: не синхронизирует inert рейла", fnName)
		}
	}
	if !strings.Contains(script, "document.body.classList.contains('rail-open') ? $('rail') : null") {
		t.Error("keydown: focus trap не включает открытый рейл")
	}
	or := bAuditNeedFn(t, script, "openRail")
	if !strings.Contains(or, "$('rail').querySelector('.set-item, .rail-add, button:not([hidden])') || $('add-toggle')") {
		t.Error("openRail: фокус не переводится в видимый элемент рейла (fallback не на скрытый #rail-toggle)")
	}
	if strings.Contains(or, "$('rail-toggle')") {
		t.Error("openRail: fallback на #rail-toggle (скрыт на мобильном) остался")
	}
}

// TestAuditMobileRailToggle (M10): на мобильном #rail-toggle скрыт и ничего не делает.
func TestAuditMobileRailToggle(t *testing.T) {
	script, _ := bAuditPanel(t)
	ar := bAuditNeedFn(t, script, "applyRail")
	for _, want := range []string{"var on = w >= 860;", "btn.hidden = !on;", "btn.setAttribute('aria-pressed', 'false');"} {
		if !strings.Contains(ar, want) {
			t.Errorf("applyRail: нет %q", want)
		}
	}
	click := bAuditSlice(script, "$('rail-toggle').addEventListener('click'", "$('scrim').addEventListener")
	if !strings.Contains(click, "if (railOffCanvas()) { return; }") {
		t.Errorf("#rail-toggle: нет guard на off-canvas: %s", click)
	}
}

// TestAuditRevokeConfirm (M12): отзыв ключа спрашивает подтверждение, ключ в en/ru.
func TestAuditRevokeConfirm(t *testing.T) {
	script, _ := bAuditPanel(t)
	revoke := bAuditSlice(script, "var revoke = e.target.closest('[data-revoke]');", "$('key-list').addEventListener('keydown'")
	if !strings.Contains(revoke, "if (!window.confirm(t('keys.revokeConfirm', { id: revoke.dataset.revoke }))) { return; }") {
		t.Errorf("revoke: нет подтверждения до запроса: %s", revoke)
	}
	en, ru := bAuditDict(t, script)
	if bAuditDictCount(en, "keys.revokeConfirm") != 1 || bAuditDictCount(ru, "keys.revokeConfirm") != 1 {
		t.Fatalf("DICT: keys.revokeConfirm должен быть ровно раз в en и ru")
	}
	env := bAuditDictValue(en, "keys.revokeConfirm")
	if regexp.MustCompile(`\p{Cyrillic}`).MatchString(env) {
		t.Errorf("DICT.en keys.revokeConfirm содержит кириллицу: %q", env)
	}
	if !strings.Contains(env, "{id}") || !strings.Contains(bAuditDictValue(ru, "keys.revokeConfirm"), "{id}") {
		t.Error("keys.revokeConfirm: нет подстановки {id}")
	}
}

// TestAuditChartDescription (L1): SVG-график описывает данные через скрытую сводку.
func TestAuditChartDescription(t *testing.T) {
	script, _ := bAuditPanel(t)
	rs := bAuditNeedFn(t, script, "renderSeries")
	for _, want := range []string{"chartDescNode()", "stats.chartDesc", "aria-describedby", "'chart-desc'"} {
		if !strings.Contains(rs, want) {
			t.Errorf("renderSeries: нет доступного описания данных %q", want)
		}
	}
	if strings.Contains(rs, "svg.setAttribute('aria-label'") {
		t.Error("renderSeries: aria-label перетирает aria-labelledby")
	}
	desc := bAuditNeedFn(t, script, "chartDescNode")
	if !strings.Contains(desc, "el('p', 'sr')") {
		t.Error("chartDescNode: сводка не скрыта визуально")
	}
	en, ru := bAuditDict(t, script)
	if bAuditDictCount(en, "stats.chartDesc") != 1 || bAuditDictCount(ru, "stats.chartDesc") != 1 {
		t.Fatal("DICT: stats.chartDesc должен быть ровно раз в en и ru")
	}
	env := bAuditDictValue(en, "stats.chartDesc")
	if regexp.MustCompile(`\p{Cyrillic}`).MatchString(env) {
		t.Errorf("DICT.en stats.chartDesc содержит кириллицу: %q", env)
	}
	for _, ph := range []string{"{range}", "{calls}", "{ok}", "{err}", "{peak}", "{peakAt}"} {
		if !strings.Contains(env, ph) {
			t.Errorf("stats.chartDesc.en: нет подстановки %q", ph)
		}
	}
}

// TestAuditSearchValidationFocus (L5): ошибки валидации Search фокусируют поле.
func TestAuditSearchValidationFocus(t *testing.T) {
	script, _ := bAuditPanel(t)
	se := bAuditNeedFn(t, script, "searchErr")
	for _, want := range []string{"field.setAttribute('aria-invalid', 'true');", "field.focus();"} {
		if !strings.Contains(se, want) {
			t.Errorf("searchErr: нет %q", want)
		}
	}
	ss := bAuditNeedFn(t, script, "saveSearch")
	for _, want := range []string{
		"clearSearchInvalid();",
		"searchErr($('search-emb-model'), t('search.denseNeedsModel'))",
		"searchErr($('search-rerank-model'), t('search.rerankNeedsModel'))",
		"searchErr($('search-idle'), t('search.badIdle'))",
	} {
		if !strings.Contains(ss, want) {
			t.Errorf("saveSearch: нет %q", want)
		}
	}
	if bAuditFn(script, "clearSearchInvalid") == "" {
		t.Error("app.js: нет clearSearchInvalid")
	}
}

// TestAuditDeadJSAndDict (L6): мёртвый тернарник и неиспользуемые ключи DICT удалены.
func TestAuditDeadJSAndDict(t *testing.T) {
	script, _ := bAuditPanel(t)
	if strings.Contains(script, "'dot' + (c.failed ? '' : '')") {
		t.Error("app.js: мёртвый тернарник остался")
	}
	en, ru := bAuditDict(t, script)
	for _, key := range []string{"head.copyTip", "head.copyAria", "head.keys", "setSrv.remove", "set.delFail", "rail.item"} {
		if strings.Contains(script, "'"+key+"':") {
			t.Errorf("DICT: мёртвый ключ %q остался", key)
		}
	}
	keys := func(body string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^\s*'([^']+)':`).FindAllStringSubmatch(body, -1) {
			out[m[1]] = true
		}
		return out
	}
	ek, rk := keys(en), keys(ru)
	for k := range ek {
		if !rk[k] {
			t.Errorf("DICT: ключ %q есть в en, но нет в ru", k)
		}
	}
	for k := range rk {
		if !ek[k] {
			t.Errorf("DICT: ключ %q есть в ru, но нет в en", k)
		}
	}
}

// TestAuditStatsPeriodNormalize (L7): период нормализуется до загрузки и в адресе.
func TestAuditStatsPeriodNormalize(t *testing.T) {
	script, _ := bAuditPanel(t)
	if strings.Index(script, "var PERIODS =") > strings.Index(script, "function routeOf(") {
		t.Error("PERIODS объявлен после routeOf — routeOf не может нормализовать период")
	}
	of := bAuditNeedFn(t, script, "routeOf")
	if !strings.Contains(of, "PERIODS.indexOf(s[1]) >= 0 ? s[1] : 'today'") {
		t.Error("routeOf: неизвестный период не сводится к today")
	}
	sp := bAuditNeedFn(t, script, "setPeriod")
	for _, want := range []string{
		"if (!same || !st.st.data || fromUrl) { loadStats(); }",
		"location.hash !== canon",
		"history.replaceState(null, '', canon)",
	} {
		if !strings.Contains(sp, want) {
			t.Errorf("setPeriod: нет нормализации/одной загрузки %q", want)
		}
	}
	route := bAuditNeedFn(t, script, "route")
	si := strings.Index(route, "setPeriod(r.period, true);")
	ai := strings.Index(route, "applyPage(r.page);")
	if si < 0 || ai < 0 || si > ai {
		t.Error("route: setPeriod должен идти до applyPage (иначе двойная загрузка)")
	}
	if strings.Contains(bAuditNeedFn(t, script, "applyPage"), "if (name === 'stats') { fillFilters(); loadStats(); }") {
		t.Error("applyPage: статистика всё ещё грузится повторно рядом с setPeriod")
	}
	startup := bAuditSlice(script, "if (st.page === 'stats') { setPeriod(st.st.period, true); }", "loadState()")
	if startup == "" || !strings.Contains(startup, "applyPage(st.page);") {
		t.Error("старт: setPeriod должен идти до applyPage и при загрузке из адреса")
	}
}

// TestAuditEncodeSetID (L8): id набора в путях API кодируется.
func TestAuditEncodeSetID(t *testing.T) {
	script, _ := bAuditPanel(t)
	if !strings.Contains(bAuditNeedFn(t, script, "loadHealth"), "'/api/sets/' + encodeURIComponent(id) + '/servers'") {
		t.Error("loadHealth: id не кодируется encodeURIComponent")
	}
	if !strings.Contains(bAuditNeedFn(t, script, "loadLog"), "'/api/sets/' + encodeURIComponent(id) + '/logs?lines=200'") {
		t.Error("loadLog: id не кодируется encodeURIComponent")
	}
}

// TestAuditEnvPollGuard (L9): /api/env опрашивается только на странице переменных.
func TestAuditEnvPollGuard(t *testing.T) {
	script, _ := bAuditPanel(t)
	if strings.Contains(script, "every(30000, loadEnv);") {
		t.Error("app.js: фоновый опрос /api/env без проверки страницы остался")
	}
	if !strings.Contains(script, "every(30000, function () { if (st.page === 'vars') { loadEnv(); } });") {
		t.Error("app.js: нет guard st.page === 'vars' для опроса /api/env")
	}
}

// TestAuditFilterURLSync (L10): отбор Calls/Tools в query URL и восстановление.
func TestAuditFilterURLSync(t *testing.T) {
	script, _ := bAuditPanel(t)
	qs := bAuditNeedFn(t, script, "querySet")
	for _, want := range []string{"u.searchParams.set(key, val)", "u.searchParams.delete(key)", "history.replaceState(null, '', next)"} {
		if !strings.Contains(qs, want) {
			t.Errorf("querySet: нет %q", want)
		}
	}
	if bAuditFn(script, "queryGet") == "" {
		t.Error("app.js: нет queryGet")
	}
	for _, want := range []string{
		"querySet('q', this.value);",
		"querySet('err', this.checked ? '1' : '');",
		"querySet('tool', this.value);",
		"querySet('tq', this.value);",
		"querySet('tool', st.toolsFilter);",
		"$('q').value = queryGet('q');",
		"$('only-err').checked = queryGet('err') === '1';",
		"st.toolsFilter = queryGet('tool');",
		"st.toolsQuery = queryGet('tq');",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("фильтры в URL: нет %q", want)
		}
	}
	if !strings.Contains(bAuditNeedFn(t, script, "openTools"), "querySet('tool', st.toolsFilter);") {
		t.Error("openTools: фильтр сервера не пишется в адрес")
	}
}

// TestAuditStatsFilterURLSync (L10): фильтры статистики живут в query-адресе,
// а не в localStorage; reload, back/forward и reset восстанавливают их из URL.
func TestAuditStatsFilterURLSync(t *testing.T) {
	script, _ := bAuditPanel(t)
	dead := regexp.MustCompile(`(?:readLocal|storeLocal)\(\s*'mcprig\.stats|localStorage\.(?:getItem|setItem)\(\s*'mcprig\.stats`)
	if dead.MatchString(script) {
		t.Error("app.js: фильтры статистики всё ещё читаются/пишутся в localStorage")
	}
	cleanup := "['mcprig.stats.set', 'mcprig.stats.server', 'mcprig.stats.tool', 'mcprig.stats.client'].forEach"
	if !strings.Contains(script, cleanup) || !strings.Contains(script, "localStorage.removeItem(k)") {
		t.Error("app.js: старые ключи localStorage статистики не удаляются")
	}

	// начальное состояние (reload) читает фильтры из query; s-set=all — все наборы
	for _, want := range []string{
		"set: statsSetFromUrl(),",
		"setFixed: queryGet('s-set') !== '',",
		"server: queryGet('s-server'), tool: queryGet('s-tool'), client: queryGet('s-client'),",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("старт: фильтры статистики не читаются из адреса: нет %q", want)
		}
	}
	setFrom := bAuditNeedFn(t, script, "statsSetFromUrl")
	for _, want := range []string{"var v = queryGet('s-set');", "return v === 'all' ? '' : v;"} {
		if !strings.Contains(setFrom, want) {
			t.Errorf("statsSetFromUrl: нет %q", want)
		}
	}
	active := bAuditNeedFn(t, script, "statsUrlActive")
	for _, want := range []string{
		"st.page === 'stats'", "queryGet('s-set') !== ''", "queryGet('s-server') !== ''",
		"queryGet('s-tool') !== ''", "queryGet('s-client') !== ''",
	} {
		if !strings.Contains(active, want) {
			t.Errorf("statsUrlActive: нет %q", want)
		}
	}

	toURL := bAuditNeedFn(t, script, "statsToUrl")
	for _, want := range []string{
		"var set = st.st.set || (st.st.setFixed ? 'all' : '');",
		"u.searchParams.set('s-set', set)",
		"u.searchParams.set('s-server', st.st.server)",
		"u.searchParams.set('s-tool', st.st.tool)",
		"u.searchParams.set('s-client', st.st.client)",
		"u.searchParams.delete('s-set')",
		"history.replaceState(null, '', next)",
	} {
		if !strings.Contains(toURL, want) {
			t.Errorf("statsToUrl: нет %q", want)
		}
	}

	// back/forward: popstate и hashchange читают фильтры из URL и перезагружают срез
	sync := bAuditNeedFn(t, script, "syncStatsFromUrl")
	for _, want := range []string{
		"if (routeOf(location.hash).page !== 'stats') { return; }",
		"queryGet('s-set')", "queryGet('s-server')", "queryGet('s-tool')", "queryGet('s-client')",
		"st.st.set = next.set;", "st.st.setFixed = next.setFixed;",
		"st.st.server = next.server;", "st.st.tool = next.tool;", "st.st.client = next.client;",
		"fillFilters();",
		"if (reload !== false && st.page === 'stats') { loadStats(); }",
	} {
		if !strings.Contains(sync, want) {
			t.Errorf("syncStatsFromUrl: нет %q", want)
		}
	}
	if !strings.Contains(script, "window.addEventListener('popstate', function () { syncStatsFromUrl(true); });") {
		t.Error("app.js: нет popstate-восстановления фильтров статистики")
	}
	route := bAuditNeedFn(t, script, "route")
	si := strings.Index(route, "syncStatsFromUrl(false);")
	pi := strings.Index(route, "setPeriod(r.period, true);")
	if si < 0 || pi < 0 || si > pi {
		t.Error("route: syncStatsFromUrl должен идти до setPeriod")
	}

	// автовыбор первого набора не перебивает явный s-set из адреса
	sel := bAuditNeedFn(t, script, "select")
	for _, want := range []string{
		"if (!(st.st.setFixed && !force)) {",
		"if (statsUrlActive()) { statsToUrl(); }",
		"if (force) { st.st.setFixed = true; }",
	} {
		if !strings.Contains(sel, want) {
			t.Errorf("select: нет сохранения явного фильтра набора/URL: %q", want)
		}
	}

	// выбор фильтров и reset пишут/чистят адрес, а не localStorage
	onChange := bAuditSlice(script, "['s-set', 's-server', 's-tool', 's-client'].forEach", "function resetFilters()")
	if onChange == "" {
		t.Fatal("app.js: нет обработчика фильтров статистики")
	}
	for _, want := range []string{"st.st.setFixed = true;", "statsToUrl();", "loadStats();"} {
		if !strings.Contains(onChange, want) {
			t.Errorf("change фильтров статистики: нет %q", want)
		}
	}
	if strings.Contains(onChange, "storeLocal(") {
		t.Error("change фильтров статистики: осталась запись в localStorage")
	}
	reset := bAuditNeedFn(t, script, "resetFilters")
	for _, want := range []string{
		"st.st.set = st.sel || '';", "st.st.setFixed = true;",
		"st.st.server = '';", "st.st.tool = '';", "st.st.client = '';",
		"statsToUrl();", "fillFilters();", "loadStats();",
	} {
		if !strings.Contains(reset, want) {
			t.Errorf("resetFilters: нет %q", want)
		}
	}
	if !strings.Contains(bAuditNeedFn(t, script, "loadStats"), "statsToUrl();") {
		t.Error("loadStats: снятые невалидные фильтры не чистятся из адреса")
	}
	if !strings.Contains(bAuditNeedFn(t, script, "applyPage"), "if (name === 'stats') { fillFilters(); statsToUrl(); }") {
		t.Error("applyPage: вход на статистику не синхронизирует фильтры с адресом")
	}
}

// TestAuditKeyCopyNoKeyLabel (L11): #key-copy без ключа не называется «Copy key».
func TestAuditKeyCopyNoKeyLabel(t *testing.T) {
	script, _ := bAuditPanel(t)
	rh := bAuditNeedFn(t, script, "renderHead")
	for _, want := range []string{
		"keyBtn.dataset.i18nTitle = hasKey ? 'head.copyKey' : 'head.noKey';",
		"keyBtn.dataset.i18nAria = keyBtn.dataset.i18nTitle;",
		"keyBtn.setAttribute('aria-label', t(keyBtn.dataset.i18nAria));",
	} {
		if !strings.Contains(rh, want) {
			t.Errorf("renderHead: нет %q", want)
		}
	}
}

// TestAuditMockSaveSearchRerender (L12): MOCK-ветка сохраняет через ту же перерисовку.
func TestAuditMockSaveSearchRerender(t *testing.T) {
	script, _ := bAuditPanel(t)
	ss := bAuditNeedFn(t, script, "saveSearch")
	mock := bAuditSlice(ss, "if (MOCK) {", "return;")
	if mock == "" {
		t.Fatal("saveSearch: нет MOCK-ветки")
	}
	if !strings.Contains(mock, "renderSearch();") {
		t.Errorf("saveSearch MOCK: форма не перерисовывается после сохранения: %s", mock)
	}
}

// TestAuditSetItemAriaLabel (F1): имя строки набора содержит видимый текст.
func TestAuditSetItemAriaLabel(t *testing.T) {
	script, _ := bAuditPanel(t)
	rr := bAuditNeedFn(t, script, "renderRail")
	if !strings.Contains(rr, "b.setAttribute('aria-label', name + ' :' + s.port + ' · ' + state.text);") {
		t.Errorf("renderRail: aria-label .set-item не совпадает с видимым name :port · state: %s", rr)
	}
	if strings.Contains(rr, "rail.item") {
		t.Error("renderRail: осталась подмена aria-label через rail.item")
	}
}

// TestAuditKeyBadgeNoAria (F4): aria-label на generic span.badge убран.
func TestAuditKeyBadgeNoAria(t *testing.T) {
	script, _ := bAuditPanel(t)
	if strings.Contains(script, "badge.setAttribute('aria-label'") {
		t.Error("app.js: aria-label на span.badge без роли остался")
	}
	keys := bAuditNeedFn(t, script, "renderKeys")
	if !strings.Contains(keys, "badge.title = k.profile ? t('keys.profileIs'") {
		t.Error("renderKeys: нельзя терять title бейджа профиля")
	}
}

// TestAuditAuthURLScheme (PANEL-06): открытие/копирование OAuth-ссылки только http/https.
func TestAuditAuthURLScheme(t *testing.T) {
	script, _ := bAuditPanel(t)
	safe := bAuditNeedFn(t, script, "safeHttpUrl")
	for _, want := range []string{
		"u.protocol === 'http:' || u.protocol === 'https:'",
		"catch (e) { return ''; }",
	} {
		if !strings.Contains(safe, want) {
			t.Errorf("safeHttpUrl: нет %q", want)
		}
	}
	show := bAuditNeedFn(t, script, "showAuth")
	if !strings.Contains(show, "var link = safeHttpUrl(v.url || '');") {
		t.Error("showAuth: ссылка не проверяется на схему перед подстановкой")
	}
	if strings.Contains(show, "var link = v.url || '';") {
		t.Error("showAuth: сырой v.url всё ещё попадает в #auth-link")
	}
	open := bAuditSlice(script, "$('auth-open').addEventListener('click'", "$('auth-copy').addEventListener")
	if !strings.Contains(open, "var url = safeHttpUrl($('auth-link').value);") {
		t.Errorf("auth-open: window.open без проверки схемы: %s", open)
	}
	if !strings.Contains(open, "window.open(url, '_blank', 'noopener')") {
		t.Error("auth-open: потерян noopener")
	}
}

// TestAuditSetErrorRoleMarkup (M8): баннер падения набора остаётся alert-регионом.
func TestAuditSetErrorRoleMarkup(t *testing.T) {
	script, html := bAuditPanel(t)
	tag := regexp.MustCompile(`<div[^>]*id="set-error"[^>]*>`).FindString(html)
	if tag == "" || !strings.Contains(tag, `role="alert"`) {
		t.Errorf("index.html: #set-error без role=alert: %s", tag)
	}
	if !strings.Contains(bAuditNeedFn(t, script, "renderHead"), "show($('set-error'), !!bad);") {
		t.Error("renderHead: динамика #set-error потеряна")
	}
}
