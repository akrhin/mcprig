package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// phase4NormalizeEOL убирает CRLF/CR из исходников: на Windows git отдаёт
// файлы с CRLF, а проверки ниже ищут многострочные фрагменты с LF.
func phase4NormalizeEOL(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// phase4ReadFile — единственная точка чтения исходников в тестах фазы 4.
func phase4ReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return phase4NormalizeEOL(string(b))
}

func phase4ReadPanel(t *testing.T) (string, string) {
	t.Helper()
	return phase4ReadFile(t, "app.js"), phase4ReadFile(t, "index.html")
}

func TestPhase4ReadNormalizesLineEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crlf.txt")
	if err := os.WriteFile(path, []byte("a\r\nb\rc\nd\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := phase4ReadFile(t, path); got != "a\nb\nc\nd\n" {
		t.Fatalf("phase4ReadFile не нормализовал переводы строк: %q", got)
	}
}

func phase4Dict(t *testing.T, script string) (string, string) {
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
	if end := strings.Index(ru, "\n  }"); end >= 0 {
		ru = ru[:end]
	}
	return en, ru
}

func phase4CheckKeys(t *testing.T, en, ru string, keys ...string) {
	t.Helper()
	for _, key := range keys {
		for _, d := range []struct{ name, body string }{{"en", en}, {"ru", ru}} {
			if n := strings.Count(d.body, "'"+key+"':"); n != 1 {
				t.Errorf("app.js: ключ %q в DICT.%s встречается %d раз, нужно 1", key, d.name, n)
			}
		}
	}
}

func phase4Fn(script, name string) string {
	re := regexp.MustCompile(`(?s)function ` + regexp.QuoteMeta(name) + `\([^)]*\) \{.*?\n  \}`)
	return re.FindString(script)
}

func TestPhase4SessionExpiry(t *testing.T) {
	script, page := phase4ReadPanel(t)
	en, ru := phase4Dict(t, script)
	for _, want := range []string{
		"expired: false,",
		"function expireSession()",
		"box.replaceChildren(sec);",
		"link.href = '/login';",
		"function sessionErr()",
		"e.session = true;",
		"if (r.status === 401) { throw sessionErr(); }",
		"if (d && d.login === true) { throw sessionErr(); }",
		"if (r.status === 401 || (data && data.login === true)) { throw sessionErr(); }",
		"if ((err && err.session) || st.expired) { return; }",
		"if (!document.hidden && !st.expired) { fn(); }",
		"function renderExpired()",
		"clearTimeout(authPoll);",
		"closeAuth();",
		"ioData = null;",
		"st.sets = []; st.servers = []; st.sel = null;",
		"document.querySelectorAll('dialog')",
		"document.documentElement.classList.add('session-expired-shell');",
		"if (st.expired) {\n      renderExpired();\n      applyThemeMenu();\n      return;\n    }",
		"if (!flow || st.expired) { return; }",
		"if (authFlow !== flow || st.expired) { return; }",
		"if (authFlow === flow && !st.expired) { authPoll = setTimeout(pollAuth, 3000); }",
		"if (seq !== stateSeq || st.expired) { return; }",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js: нет проводки истечения сессии %q", want)
		}
	}
	if strings.Contains(script, "fetch('/login") {
		t.Error("app.js: истечение сессии не должно зависеть от запроса /login (MCPRIG_AUTH=off)")
	}
	if !strings.Contains(en, "'err.session': 'Session expired — sign in again'") {
		t.Error("DICT.en: нет err.session")
	}
	if !strings.Contains(ru, "'err.session': 'Сессия истекла — войдите снова'") {
		t.Error("DICT.ru: нет err.session")
	}
	phase4CheckKeys(t, en, ru, "err.session", "err.signIn")
	for _, fn := range []string{"route", "select", "afterTab", "renderChrome", "renderHead", "renderSetTiles"} {
		body := phase4Fn(script, fn)
		if body == "" {
			t.Errorf("app.js: нет функции %s", fn)
			continue
		}
		if !strings.Contains(body, "if (st.expired) { return; }") {
			t.Errorf("%s: нет защиты от работы после истечения сессии", fn)
		}
	}
	for _, fn := range []string{"loadState", "loadCalls", "loadHealth", "loadTools", "loadStats"} {
		body := phase4Fn(script, fn)
		if body == "" {
			t.Errorf("app.js: нет загрузчика %s", fn)
			continue
		}
		if !strings.Contains(body, "if (st.expired) { return Promise.resolve(); }") {
			t.Errorf("%s: нет защиты загрузчика от истечения сессии", fn)
		}
	}
	css := phase4ReadFile(t, "app.css")
	if !strings.Contains(css, "html.session-expired-shell .app { grid-template-columns: minmax(0, 1fr); }") {
		t.Error("app.css: оболочка после истечения сессии не перестраивается без рейла")
	}
	_ = page
}

func TestPhase4ToolsSearch(t *testing.T) {
	script, page := phase4ReadPanel(t)
	en, ru := phase4Dict(t, script)
	for _, want := range []string{
		`id="tools-q"`,
		`type="search"`,
		`data-i18n-ph="tools.ph"`,
		`data-i18n="tools.search"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html: нет поиска по инструментам %q", want)
		}
	}
	fn := phase4Fn(script, "renderTools")
	if fn == "" {
		t.Fatal("app.js: нет renderTools")
	}
	for _, want := range []string{
		"var q = (st.toolsQuery || '').trim().toLowerCase();",
		"String(r.tool || '').toLowerCase().indexOf(q) >= 0",
		"String(r.server || '').toLowerCase().indexOf(q) >= 0",
		"st.toolsFilter && r.server !== st.toolsFilter",
	} {
		if !strings.Contains(fn, want) {
			t.Errorf("renderTools: нет фильтра %q", want)
		}
	}
	if !strings.Contains(script, `$('tools-q').addEventListener('input'`) {
		t.Error("app.js: нет обработчика ввода #tools-q")
	}
	open := phase4Fn(script, "openTools")
	if open == "" {
		t.Fatal("app.js: нет openTools")
	}
	for _, want := range []string{
		"st.toolsFilter = server || '';",
		"st.toolsQuery = '';",
		"$('tools-q').value = '';",
		"setTab('tools', true);",
	} {
		if !strings.Contains(open, want) {
			t.Errorf("openTools: потеряно поведение %q", want)
		}
	}
	phase4CheckKeys(t, en, ru, "tools.search", "tools.ph")
}

func TestPhase4SkillsLayoutAndDescription(t *testing.T) {
	script, page := phase4ReadPanel(t)
	en, ru := phase4Dict(t, script)
	for _, id := range []string{"skills-table", "skills-lock-table"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("index.html: нет id=%q", id)
		}
	}
	c := phase4ReadFile(t, "app.css")
	if !strings.Contains(c, "#skills-table, #skills-lock-table { table-layout: fixed; }") {
		t.Error("app.css: таблицы скиллов не table-layout: fixed")
	}
	if !strings.Contains(c, ".cell-reason {\n  display: flex; max-width: 100%;") {
		t.Error("app.css: .cell-reason не ограничен max-width: 100%")
	}
	if !strings.Contains(c, ".call-err.is-open, .cell-reason.is-open { display: block; white-space: normal; overflow-wrap: anywhere; }") {
		t.Error("app.css: потеряно раскрытие причины ошибки")
	}
	start := strings.Index(c, "#skills-table, #skills-lock-table { table-layout: fixed; }")
	if start < 0 {
		t.Fatal("app.css: не найден блок колонок таблиц скиллов")
	}
	end := strings.Index(c[start:], "@media (max-width: 1100px)")
	if end < 0 {
		t.Fatal("app.css: не найдена граница мобильных правил таблиц скиллов")
	}
	block := c[start : start+end]
	widths := func(table string) int {
		sum := 0
		re := regexp.MustCompile(regexp.QuoteMeta(table) + ` th:nth-child\(\d+\) \{ width: (\d+)%;`)
		for _, m := range re.FindAllStringSubmatch(block, -1) {
			n, _ := strconv.Atoi(m[1])
			sum += n
		}
		return sum
	}
	if got := widths("#skills-table"); got != 100 {
		t.Errorf("app.css: ширины колонок #skills-table дают %d%%, нужно 100%%", got)
	}
	if got := widths("#skills-lock-table"); got != 100 {
		t.Errorf("app.css: ширины колонок #skills-lock-table дают %d%%, нужно 100%%", got)
	}
	if !strings.Contains(c, "#skills-table .cell-reason { min-width: 0; }") {
		t.Error("app.css: .cell-reason внутри ячейки скилла не сжимается")
	}

	if !strings.Contains(script, "embedded && row.name === 'mcprig-usage'") ||
		!strings.Contains(script, "t('skills.mcprigUsageDesc')") {
		t.Error("renderSkills: вшитый mcprig-usage не показывает локализованное описание")
	}
	skill := phase4ReadFile(t, "../internal/mcpserver/skilldata/mcprig-usage/SKILL.md")
	m := regexp.MustCompile(`description:\s*"([^"]+)"`).FindStringSubmatch(skill)
	if len(m) != 2 {
		t.Fatal("SKILL.md: нет description")
	}
	if !strings.Contains(en, "'skills.mcprigUsageDesc': '"+m[1]+"'") {
		t.Errorf("DICT.en: skills.mcprigUsageDesc не совпадает с SKILL.md: %q", m[1])
	}
	ruM := regexp.MustCompile(`'skills\.mcprigUsageDesc': '([^']+)'`).FindStringSubmatch(ru)
	if len(ruM) != 2 || ruM[1] == "" {
		t.Error("DICT.ru: нет перевода skills.mcprigUsageDesc")
	} else {
		if !regexp.MustCompile(`\p{Cyrillic}`).MatchString(ruM[1]) {
			t.Errorf("DICT.ru: описание mcprig-usage без русского текста: %q", ruM[1])
		}
		if ruM[1] == m[1] {
			t.Error("DICT.ru: описание mcprig-usage совпадает с английским из SKILL.md")
		}
		if !strings.Contains(ruM[1], "list_servers") || !strings.Contains(ruM[1], "invoke_command") {
			t.Errorf("DICT.ru: описание mcprig-usage потеряло имена инструментов: %q", ruM[1])
		}
	}
	phase4CheckKeys(t, en, ru, "skills.mcprigUsageDesc")
}

func TestPhase4MockSkillsApprove(t *testing.T) {
	script, _ := phase4ReadPanel(t)
	start := strings.Index(script, "var ska = /^\\/api\\/sets\\/([^/]+)\\/skills\\/approve$/.exec(path);")
	if start < 0 {
		t.Fatal("app.js: mockSend не обрабатывает /skills/approve")
	}
	end := strings.Index(script[start:], "// Скиллы демо: создание")
	if end < 0 {
		t.Fatal("app.js: не найден конец ветки mock approve")
	}
	branch := script[start : start+end]
	for _, want := range []string{
		"row.pending = false;",
		"row.state = 'ok';",
		"row.approvedHash = row.hash;",
		"approved.push(row.server + '/' + row.skill);",
		"return { approved: approved };",
		"body.server && row.server === body.server && row.skill === body.skill",
		"body && body.all",
	} {
		if !strings.Contains(branch, want) {
			t.Errorf("mock approve skills: нет %q", want)
		}
	}
}

// Одобрение скилла синхронно применяет reload: оба обработчика читают ответ
// и показывают reloadError через apiErrText, не выдавая отказ за успех, но
// список всё равно перечитывают.
func TestPhase4SkillsApproveReloadError(t *testing.T) {
	script, _ := phase4ReadPanel(t)
	for _, fn := range []string{"approveSkill", "approveAllSkills"} {
		body := phase4Fn(script, fn)
		if body == "" {
			t.Fatalf("app.js: нет функции %s", fn)
		}
		for _, want := range []string{
			`.then(function (r) {`,
			`return loadSkills().then(function () {`,
			`var errBox = $('skills-err');`,
			`if (r && r.reloadError) {`,
			`errBox.textContent = apiErrText(r.reloadError);`,
			`show(errBox, true);`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: нет обработки reloadError %q", fn, want)
			}
		}
		iIf := strings.Index(body, `if (r && r.reloadError) {`)
		iText := strings.Index(body, `errBox.textContent = apiErrText(r.reloadError);`)
		iShow := strings.Index(body, `show(errBox, true);`)
		if iIf < 0 || iText < 0 || iShow < 0 {
			t.Fatalf("%s: не найдены if/текст/показ reloadError: %d %d %d", fn, iIf, iText, iShow)
		}
		if iIf >= iText || iText >= iShow {
			t.Errorf("%s: порядок ветки reloadError неверен: if=%d text=%d show=%d", fn, iIf, iText, iShow)
		}
		iLoad := strings.Index(body, `return loadSkills().then(function () {`)
		if iLoad < 0 || iLoad >= iIf {
			t.Errorf("%s: loadSkills должен идти до разбора reloadError: load=%d if=%d", fn, iLoad, iIf)
		}
		if strings.Contains(body[iText:iShow], "}") {
			t.Errorf("%s: show(errBox) вынесен за закрывающую скобку обработки reloadError", fn)
		}
		if strings.Contains(body, `.then(function () { return loadSkills(); })`) {
			t.Errorf("%s: ответ approve по-прежнему игнорируется", fn)
		}
	}
}

func TestPhase4A11yMobileAndOAuth(t *testing.T) {
	script, page := phase4ReadPanel(t)
	en, ru := phase4Dict(t, script)
	css := phase4ReadFile(t, "app.css")
	w98 := phase4ReadFile(t, "win98.css")

	if !strings.Contains(page, `<div class="alertbar" id="errbar" hidden role="alert">`) {
		t.Error("index.html: #errbar не role=alert")
	}
	for _, id := range []string{"host-h", "sets-h", "stats-h", "all-srv-h", "vars-h"} {
		if !strings.Contains(page, `<h1 id="`+id+`"`) {
			t.Errorf("index.html: %s не h1", id)
		}
		if strings.Contains(page, `<h2 id="`+id+`"`) {
			t.Errorf("index.html: %s остался h2", id)
		}
	}
	if !strings.Contains(css, ".block-head h1, .block-head h2 { font-size: var(--fs-5); font-weight: 600; }") {
		t.Error("app.css: .block-head не стилизует h1")
	}
	if !strings.Contains(w98, `html[data-theme="win98"] .block-head h1, html[data-theme="win98"] .block-head h2 {`) {
		t.Error("win98.css: .block-head не стилизует h1")
	}

	statusBars := regexp.MustCompile(`(?s)\.statusbar \{([^}]*)\}`).FindAllStringSubmatch(css, -1)
	if len(statusBars) == 0 {
		t.Fatal("app.css: нет .statusbar")
	}
	for _, sb := range statusBars {
		if strings.Contains(sb[1], "sticky") || strings.Contains(sb[1], "fixed") || strings.Contains(sb[1], "position:") {
			t.Errorf("app.css: статусбар всё ещё накрывает контент: %s", sb[1])
		}
	}
	if !strings.Contains(css, "scrollbar-width: thin; scrollbar-color: var(--line-strong) transparent;") ||
		!strings.Contains(css, ".pagenav::-webkit-scrollbar, .tabs::-webkit-scrollbar { height: 5px; }") {
		t.Error("app.css: у мобильных вкладок нет видимой тонкой полосы прокрутки")
	}
	if strings.Contains(css, ".pagenav::-webkit-scrollbar { display: none; }") ||
		strings.Contains(css, ".tabs::-webkit-scrollbar { display: none; }") {
		t.Error("app.css: полоса прокрутки вкладок всё ещё скрыта")
	}
	for _, want := range []string{
		".kpis {\n    display: grid; grid-template-columns: repeat(2, minmax(0, 1fr));",
		".kpi { flex-wrap: nowrap; min-width: 0; }",
		".kpi + .kpi { padding-left: 0; border-left: 0; }",
		".kpi { display: inline-flex; align-items: baseline; gap: var(--sp-2); white-space: nowrap; }",
		".stats-grid .cell-name {\n    width: auto; white-space: normal; overflow: visible; text-overflow: clip;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css: нет мобильного правила %q", want)
		}
	}

	// Меню оформления: стрелки ходят по видимым пунктам и не скроллят страницу.
	start := strings.Index(script, "$('theme-menu').addEventListener('keydown'")
	if start < 0 {
		t.Fatal("app.js: нет arrow-навигации меню оформления")
	}
	end := strings.Index(script[start:], "document.addEventListener('click'")
	if end < 0 {
		t.Fatal("app.js: не найден конец обработчика меню")
	}
	menu := script[start : start+end]
	for _, want := range []string{
		"e.key !== 'ArrowDown' && e.key !== 'ArrowUp'",
		"b.getClientRects().length > 0",
		"e.preventDefault();",
		"(at + 1) % items.length",
		"(at - 1 + items.length) % items.length",
		"items[next].focus();",
	} {
		if !strings.Contains(menu, want) {
			t.Errorf("theme-menu keydown: нет %q", want)
		}
	}
	if !strings.Contains(script, "closeThemeMenu(true); return;") {
		t.Error("Escape не возвращает фокус на кнопку оформления")
	}

	// OAuth в форме сервера: поля, словарь, заполнение и сбор тела.
	for _, want := range []string{
		`id="sf-oauth-disabled"`, `name="oauthDisabled"`,
		`id="sf-oauth-port"`, `name="oauthCallbackPort"`,
		`id="sf-oauth-redirect"`, `name="oauthRedirectUrl"`,
		`id="sf-oauth-id"`, `name="oauthClientId"`,
		`id="sf-oauth-secret"`, `name="oauthClientSecret"`, `type="password"`,
		`id="sf-oauth-scopes"`, `name="oauthScopes"`,
		`data-i18n-ph="form.oauthSecretPh"`,
		`<fieldset class="field-group" id="sf-oauth" data-when="http">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html: нет поля OAuth %q", want)
		}
	}
	dictValue := func(key string) string {
		m := regexp.MustCompile(`(?m)^\s*'` + regexp.QuoteMeta(key) + `':\s*'((?:[^'\\]|\\.)*)',?$`).FindStringSubmatch(en)
		if len(m) != 2 {
			t.Fatalf("DICT.en: не разобрано значение %q", key)
		}
		return m[1]
	}
	for _, tc := range []struct{ attr, value string }{
		{`data-i18n="form.oauthHint">`, dictValue("form.oauthHint")},
		{`placeholder="`, dictValue("form.oauthSecretPh") + `" data-i18n-ph="form.oauthSecretPh"`},
	} {
		if !strings.Contains(page, tc.attr+tc.value) {
			t.Errorf("index.html: fallback OAuth не совпадает с DICT.en: %s%s", tc.attr, tc.value)
		}
	}
	if strings.Contains(page, "Empty fields fall back to the set-wide defaults") ||
		strings.Contains(page, `placeholder="stored — leave empty to keep" data-i18n-ph="form.oauthSecretPh"`) {
		t.Error("index.html: остался устаревший текст OAuth")
	}
	phase4CheckKeys(t, en, ru,
		"form.oauth", "form.oauthHint", "form.oauthDisabled", "form.oauthPort",
		"form.oauthRedirect", "form.oauthClientId", "form.oauthClientSecret",
		"form.oauthSecretPh", "form.oauthScopes",
		"mock.oauthObject", "mock.oauthPort", "mock.oauthSecretId", "mock.oauthHttp")
	for _, tc := range []struct {
		fn    string
		wants []string
	}{
		{"fillSrv", []string{
			"var oa = (srv && srv.oauth) || {};",
			"f.elements.oauthDisabled.checked = !!oa.disabled;",
			"v('oauthCallbackPort', oa.callbackPort == null ? '' : oa.callbackPort);",
			"v('oauthRedirectUrl', oa.redirectUrl);",
			"v('oauthClientId', oa.clientId);",
			"v('oauthClientSecret', oa.clientSecret);",
			"v('oauthScopes', oa.scopes ? oa.scopes.join(', ') : '');",
			"st.srvOauth = !!(srv && srv.oauth);",
			"st.srvSecret = !!(srv && srv.oauth && srv.oauth.clientSecret);",
		}},
		{"collectSrv", []string{
			"if (transport === 'http') {",
			"var oaActive = oaDisabled || oaPort !== '' || oaRedirect !== '' || oaId !== '' ||",
			"var oa = { disabled: oaDisabled };",
			"if (oaSecret && oaSecret !== '***') { oa.clientSecret = oaSecret; }",
			"else if (st.srvEditing && st.srvOauth && st.srvSecret) { oa.clientSecret = '***'; }",
			"if (oaScopes.length) { oa.scopes = oaScopes; }",
			"} else if (st.srvEditing && st.srvOauth) {",
			"out.oauth = null;",
		}},
		{"mockServer", []string{
			"if (body.oauth && Object.keys(body.oauth).length)",
			"if (oa.clientSecret === '***') { delete oa.clientSecret; }",
		}},
	} {
		body := phase4Fn(script, tc.fn)
		if body == "" {
			t.Errorf("app.js: нет функции %s", tc.fn)
			continue
		}
		for _, want := range tc.wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s: нет %q", tc.fn, want)
			}
		}
	}
	collect := phase4Fn(script, "collectSrv")
	httpAt := strings.Index(collect, "if (transport === 'http') {")
	nullAt := strings.Index(collect, "out.oauth = null;")
	if httpAt < 0 || nullAt < httpAt {
		t.Error("collectSrv: снятие oauth должно жить только в ветке http")
	}
	httpBlock := collect[httpAt:]
	if strings.Count(httpBlock, "out.oauth = null;") != 1 {
		t.Error("collectSrv: снятие oauth должно быть одно, внутри http")
	}
	if !strings.Contains(script, "patch.oauth = Object.assign({}, body.oauth, { clientSecret: old.oauth.clientSecret });") {
		t.Error("mockSend PUT: маска OAuth-секрета не сохраняет старый секрет")
	}
	for _, want := range []string{
		"function mockServersOut()",
		"clientSecret: '***'",
		"return { k: 'mock.oauthObject' };",
		"return { k: 'mock.oauthPort' };",
		"return { k: 'mock.oauthSecretId' };",
		"return { k: 'mock.oauthHttp' };",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("мок OAuth (паритет с демоном): нет %q", want)
		}
	}
}

func TestPhase4GateWiresGUIAcceptance(t *testing.T) {
	g := phase4ReadFile(t, "../scripts/gate.sh")
	for _, want := range []string{
		"scripts/acceptance/gui-phase4.cjs",
		"ACC_BASE=\"http://127.0.0.1:$PORT\"",
		"node scripts/acceptance/gui-phase4.cjs",
	} {
		if !strings.Contains(g, want) {
			t.Errorf("scripts/gate.sh --full не запускает GUI-приёмку: нет %q", want)
		}
	}
}
