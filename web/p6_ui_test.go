package web

import (
	"regexp"
	"strings"
	"testing"
)

func p6UiDictValue(t *testing.T, body, key string) string {
	t.Helper()
	re := regexp.MustCompile(`'` + regexp.QuoteMeta(key) + `':\s*(?:'([^']*)'|"([^"]*)")`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("DICT: нет ключа %q", key)
	}
	if m[1] != "" {
		return m[1]
	}
	return m[2]
}

func p6UiCyrillic(s string) bool {
	return strings.ContainsAny(s, "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдеёжзийклмнопрстуфхцчшщъыьэюя")
}

func p6UiNeed(t *testing.T, name, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s: нет %q", name, w)
		}
	}
}

// H1 (UI): смена языка сохраняет выбранный профиль ключа; исчезнувший профиль
// остаётся видимым предупреждением и ключ нельзя выпустить без нового выбора.
func TestP6UIKeyProfilePreservedAcrossLanguage(t *testing.T) {
	html, script := p6Read(t, "index.html"), p6Read(t, "app.js")
	en, ru := p6Dict(t, script)

	fill := p6Fn(script, "fillKeyProfiles")
	if fill == "" {
		t.Fatal("app.js: нет fillKeyProfiles")
	}
	p6UiNeed(t, "fillKeyProfiles", fill,
		"if (reset) { st.keyProfile = ''; }",
		"var want = st.keyProfile || '';",
		"if (want && names.indexOf(want) < 0)",
		"t('keys.profileGone', { name: want })",
		"gone.disabled = true;",
		"sel.value = want;",
		"sel.value = names.indexOf(want) >= 0 ? want : '';",
	)
	if strings.Contains(fill, "sel.value = '';\n    show($('key-profile-field'), true);") {
		t.Error("fillKeyProfiles всё ещё сбрасывает выбор профиля на каждом рендере")
	}
	open := p6Fn(script, "openKeys")
	p6UiNeed(t, "openKeys", open, "fillKeyProfiles(set, true);")
	relang := bAuditVarFn(script, "relang")
	if relang == "" {
		t.Fatal("app.js: нет relang")
	}
	p6UiNeed(t, "relang", relang, "fillKeyProfiles(current());")
	if strings.Contains(relang, "fillKeyProfiles(current(), true)") {
		t.Error("relang сбрасывает выбранный профиль ключа")
	}
	p6UiNeed(t, "app.js", script,
		"st.keyProfile = this.value;",
		"var names = set.profiles || [];",
		"if (st.keyProfile && names.indexOf(st.keyProfile) < 0)",
		"warnBox.textContent = t('keys.profileGone', { name: st.keyProfile });",
	)
	for _, k := range []string{"keys.profileGone"} {
		if v := p6UiDictValue(t, en, k); !strings.Contains(v, "{name}") {
			t.Errorf("DICT.en %s: нет {name}: %q", k, v)
		}
		rv := p6UiDictValue(t, ru, k)
		if !strings.Contains(rv, "{name}") || !p6UiCyrillic(rv) {
			t.Errorf("DICT.ru %s: ожидался русский текст с {name}: %q", k, rv)
		}
	}
	if !strings.Contains(html, `id="key-profile"`) {
		t.Error("index.html: нет селектора профиля")
	}
}

// H2 (UI): ошибки истории и сети видны как «данные недоступны»/«неполные
// данные» в Stats, KPI и Calls; смена языка не затирает текст ошибки.
func TestP6UIHistoryErrorStatesVisible(t *testing.T) {
	html, script := p6Read(t, "index.html"), p6Read(t, "app.js")
	en, ru := p6Dict(t, script)

	load := p6Fn(script, "loadStats")
	fail := p6Fn(script, "statsFail")
	p6UiNeed(t, "loadStats", load, "st.st.err = '';")
	p6UiNeed(t, "statsFail", fail, "st.st.err = e.message || String(e);", "renderStats(null);")
	if strings.Contains(fail, "$('stats-empty-why')") {
		t.Error("statsFail всё ещё пишет текст ошибки прямо в DOM (теряется на смене языка)")
	}
	rs := p6Fn(script, "renderStats")
	p6UiNeed(t, "renderStats", rs,
		"var err = st.st.err || '';",
		"t(err ? 'stats.unavailable' : 'stats.loading')",
		"t('stats.unavailableWhy')",
		"t('stats.partial', { list: badSets.join(', ') || '?' })",
		"problemSets(unreach, errs, st.st.set)",
		"emptyTitle.textContent = t('stats.emptyStrong');",
	)
	if strings.Contains(rs, "stats.fail") && !strings.Contains(rs, "t('stats.fail', { msg: err })") {
		t.Error("renderStats: потерян stats.fail с текстом ошибки")
	}
	if !strings.Contains(rs, "t('stats.fail', { msg: err })") {
		t.Error("renderStats: не показывает причину сетевой ошибки")
	}

	rk := p6Fn(script, "renderKpis")
	p6UiNeed(t, "renderKpis", rk,
		"var usable = !!tot && !err && !(bad && !tot.calls);",
		"var err = st.kpiErr || '';",
		"$('k-calls').textContent = usable ? fmtN(tot.calls) : '—';",
		"var warn = $('kpi-warn');",
		"t('stats.partial', { list: sets || '?' })",
		"t('stats.unavailable')",
	)
	loadKpi := p6Fn(script, "loadKpi")
	p6UiNeed(t, "loadKpi", loadKpi,
		"st.kpiErr = '';",
		"st.kpiErr = e.message || String(e);",
		"renderKpis(null);",
	)

	renderCalls := p6Fn(script, "renderCalls")
	p6UiNeed(t, "renderCalls", renderCalls,
		"st.callsErr",
		"t('calls.unreachText', { why: st.callsErr })",
	)
	loadCalls := p6Fn(script, "loadCalls")
	p6UiNeed(t, "loadCalls", loadCalls,
		"st.callsErr = '';",
		"st.callsErr = e.message || String(e);",
		"renderCalls(null);",
	)

	relang := bAuditVarFn(script, "relang")
	if relang == "" {
		t.Fatal("app.js: нет relang")
	}
	p6UiNeed(t, "relang", relang,
		"renderKpis(st.kpi);",
		"renderCalls(st.calls);",
		"renderStats(st.st.data);",
	)
	if strings.Contains(relang, "st.st.err = ''") || strings.Contains(relang, "st.kpiErr = ''") ||
		strings.Contains(relang, "st.callsErr = ''") {
		t.Error("relang очищает состояние ошибки чтения")
	}

	p6UiNeed(t, "index.html", html, `id="kpi-warn"`, `id="stats-empty-h"`, `id="stats-unreach"`)
	for _, k := range []string{"stats.unavailable", "stats.loading", "stats.unavailableWhy", "stats.partial"} {
		v := p6UiDictValue(t, en, k)
		rv := p6UiDictValue(t, ru, k)
		if v == "" || rv == "" {
			t.Errorf("DICT: пустой перевод %s", k)
		}
		if !p6UiCyrillic(rv) {
			t.Errorf("DICT.ru %s: нет кириллицы: %q", k, rv)
		}
	}
	if v := p6UiDictValue(t, en, "stats.partial"); !strings.Contains(v, "{list}") {
		t.Errorf("DICT.en stats.partial: нет {list}: %q", v)
	}
	if v := p6UiDictValue(t, ru, "stats.partial"); !strings.Contains(v, "{list}") {
		t.Errorf("DICT.ru stats.partial: нет {list}: %q", v)
	}
}

// H2/M4: ложный ноль в плитках обзора хоста при ошибках истории и отсутствие
// явной подписи недоступности.
func TestP6UIHostTilesHistoryErrors(t *testing.T) {
	script := p6Read(t, "app.js")
	rh := p6Fn(script, "renderHost")
	p6UiNeed(t, "renderHost", rh,
		"var hbad = !!(hk && ((hk.unreachable || []).length || (hk.errors || []).length));",
		"var husable = !!htot && !(hbad && !htot.calls);",
		"tile('h-calls', husable ? fmtN(htot.calls) : '—');",
		"t('stats.unavailable')",
		"t('stats.partial', { list: hsets || '?' })",
	)
}

// M1: после импорта экспорт реестра перечитывается, кнопки не остаются
// включёнными с пустыми данными и не молчат при ошибке.
func TestP6UIImportRefreshesExport(t *testing.T) {
	script := p6Read(t, "app.js")
	load := p6Fn(script, "loadIoRegistry")
	if load == "" {
		t.Fatal("app.js: нет loadIoRegistry")
	}
	p6UiNeed(t, "loadIoRegistry", load,
		"ioRegBusy = true;",
		"$('io-reg-dl').disabled = true;",
		"$('io-reg-copy').disabled = true;",
		"$('io-reg-dl').disabled = false;",
		"ioRegErr = err.message || String(err);",
		"ioNote();",
	)
	open := p6Fn(script, "openIo")
	if strings.Contains(open, "get('/api/export/registry')") {
		t.Error("openIo дублирует чтение реестра вместо loadIoRegistry")
	}
	p6UiNeed(t, "openIo", open, "loadIoRegistry();")
	imp := p6Fn(script, "ioImport")
	p6UiNeed(t, "ioImport", imp, "return loadState().then(function () { return loadIoRegistry(); });")
	if strings.Contains(imp, "ioData = null;") {
		t.Error("ioImport обнуляет снимок экспорта и не перечитывает его")
	}
	note := p6Fn(script, "ioNote")
	p6UiNeed(t, "ioNote", note,
		"if (ioRegBusy) { note.textContent = t('io.regLoading'); return; }",
		"if (ioRegErr) { note.textContent = t('io.regFail', { msg: ioRegErr }); return; }",
	)
	p6UiNeed(t, "app.js", script,
		"$('io-reg-dl').addEventListener('click', function () {\n    if (!ioData) { loadIoRegistry(); return; }",
		"$('io-reg-copy').addEventListener('click', function () {\n    if (!ioData) { loadIoRegistry(); return; }",
	)
	en, ru := p6Dict(t, script)
	for _, k := range []string{"io.regLoading", "io.regFail"} {
		rv := p6UiDictValue(t, ru, k)
		if !p6UiCyrillic(rv) {
			t.Errorf("DICT.ru %s: ожидался русский текст: %q", k, rv)
		}
	}
	if !strings.Contains(p6UiDictValue(t, en, "io.regFail"), "{msg}") ||
		!strings.Contains(p6UiDictValue(t, ru, "io.regFail"), "{msg}") {
		t.Error("io.regFail: нет {msg}")
	}
}

// M2: смена языка не стирает несохранённые поля Search.
func TestP6UISearchDraftSurvivesLanguage(t *testing.T) {
	script := p6Read(t, "app.js")
	capture := p6Fn(script, "captureSearchDraft")
	apply := p6Fn(script, "applySearchDraft")
	if capture == "" || apply == "" {
		t.Fatal("app.js: нет captureSearchDraft/applySearchDraft")
	}
	p6UiNeed(t, "captureSearchDraft", capture,
		"set: set.id,",
		"dense: $('search-dense').checked,",
		"rerank: $('search-rerank').checked,",
		"prewarm: $('search-prewarm').checked,",
		"autostart: $('search-autostart').checked,",
		"resume: $('search-resume').checked,",
		"values: SEARCH_FIELDS.map(function (id) { return $(id).value; })",
	)
	p6UiNeed(t, "applySearchDraft", apply,
		"$('search-dense').checked = !!d.dense;",
		"$('search-rerank').checked = !!d.rerank;",
		"$('search-prewarm').checked = !!d.prewarm;",
		"$('search-autostart').checked = !!d.autostart;",
		"$('search-resume').checked = !!d.resume;",
		"$(id).value = d.values[i] || ''",
	)
	relang := bAuditVarFn(script, "relang")
	if relang == "" {
		t.Fatal("app.js: нет relang")
	}
	if i, j := strings.Index(relang, "st.searchDraft = captureSearchDraft();"), strings.Index(relang, "renderSearch();"); i < 0 || j < 0 || i > j {
		t.Error("relang: черновик Search снимается не перед renderSearch()")
	}
	if !strings.Contains(relang, "if (st.tab === 'search') { st.searchDraft = captureSearchDraft(); }") {
		t.Error("relang: черновик Search снимается не на вкладке Search")
	}
	rs := p6Fn(script, "renderSearch")
	p6UiNeed(t, "renderSearch", rs,
		"if (st.searchDraft && st.searchDraft.set === set.id) {\n      applySearchDraft(st.searchDraft);",
		"searchWhen();",
	)
	save := p6Fn(script, "saveSearch")
	if strings.Count(save, "st.searchDraft = null;") < 2 {
		t.Error("saveSearch: черновик не очищается после сохранения (MOCK и PUT)")
	}
	if !strings.Contains(script, "searchDraft: null") {
		t.Error("app.js: в состоянии нет searchDraft")
	}
}

// M3: пустой экран Calls после фильтра говорит о загруженной странице и
// предлагает догрузить старые вызовы, а не «ослабить фильтр».
func TestP6UICallsLoadedNoMatch(t *testing.T) {
	html, script := p6Read(t, "index.html"), p6Read(t, "app.js")
	en, ru := p6Dict(t, script)
	noMatchEn := p6UiDictValue(t, en, "calls.noMatch")
	noMatchRu := p6UiDictValue(t, ru, "calls.noMatch")
	if !strings.Contains(strings.ToLower(noMatchEn), "loaded") || strings.Contains(strings.ToLower(noMatchEn), "loosen") {
		t.Errorf("DICT.en calls.noMatch: %q", noMatchEn)
	}
	if !strings.Contains(strings.ToLower(noMatchRu), "загружен") || strings.Contains(strings.ToLower(noMatchRu), "ослаб") {
		t.Errorf("DICT.ru calls.noMatch: %q", noMatchRu)
	}
	if enText := p6UiDictValue(t, en, "calls.noMatchText"); !strings.Contains(strings.ToLower(enText), "load more") {
		t.Errorf("DICT.en calls.noMatchText: нет предложения догрузить: %q", enText)
	}
	if ruText := p6UiDictValue(t, ru, "calls.noMatchText"); !strings.Contains(ruText, "Показать ещё") {
		t.Errorf("DICT.ru calls.noMatchText: нет предложения догрузить: %q", ruText)
	}
	p6UiNeed(t, "renderCalls", p6Fn(script, "renderCalls"),
		"var filtered = !!(term || onlyErr);",
		"note.querySelector('.empty-title').textContent = filtered ? t('calls.noMatch') : t('tail.empty');",
		"note.querySelector('.empty-text').textContent = filtered ? t('calls.noMatchText') : t('calls.emptyText');",
	)
	p6UiNeed(t, "index.html", html, `id="calls-more"`, `data-i18n="calls.more"`)
	p6UiNeed(t, "syncCallsMore", p6Fn(script, "syncCallsMore"), "show($('calls-more'), full);")
}

// M4 (UI): парольная панель получает кнопку выхода, authMode управляет её
// видимостью, POST /api/logout уводит на /login.
func TestP6UILogoutButtonAndAuthMode(t *testing.T) {
	html, script, css := p6Read(t, "index.html"), p6Read(t, "app.js"), p6Read(t, "app.css")
	en, ru := p6Dict(t, script)

	top := strings.Index(html, `class="topbar"`)
	end := strings.Index(html, `id="logout"`)
	if top < 0 || end < 0 || end < top {
		t.Fatal("index.html: кнопки #logout нет в топбаре")
	}
	btnStart := strings.LastIndex(html[:end], "<button")
	if btnStart < 0 {
		t.Fatal("index.html: #logout не кнопка")
	}
	btnEnd := strings.Index(html[end:], ">")
	if btnEnd < 0 {
		t.Fatal("index.html: незакрытая кнопка #logout")
	}
	btn := html[btnStart : end+btnEnd+1]
	for _, w := range []string{`type="button"`, `id="logout"`, `class="btn btn-ghost btn-sm who-out"`, `data-i18n="top.logout"`} {
		if !strings.Contains(btn, w) {
			t.Errorf("index.html #logout: нет %q (%s)", w, btn)
		}
	}
	if v := p6UiDictValue(t, en, "top.logout"); v != "Logout" {
		t.Errorf("DICT.en top.logout = %q", v)
	}
	if v := p6UiDictValue(t, ru, "top.logout"); v != "Выйти" {
		t.Errorf("DICT.ru top.logout = %q", v)
	}
	auth := p6Fn(script, "applyAuthMode")
	p6UiNeed(t, "applyAuthMode", auth,
		"mode === undefined ? true",
		"mode === 'password' || mode === 'proxy+password'",
		"show($('logout'), login);",
	)
	loadState := p6Fn(script, "loadState")
	p6UiNeed(t, "loadState", loadState, "st.authMode = data.authMode;")
	p6UiNeed(t, "renderChrome", p6Fn(script, "renderChrome"), "applyAuthMode(st.authMode);")
	lo := p6Fn(script, "logout")
	p6UiNeed(t, "logout", lo,
		"send('POST', '/api/logout', null, true)",
		"expireSession();",
		"location.replace('/login');",
	)
	if strings.Contains(lo, "location.assign('/login')") {
		t.Error("logout: переход должен заменять запись истории (replace), а не assign")
	}
	p6UiNeed(t, "app.js", script, "$('logout').addEventListener('click', logout);")
	if !strings.Contains(css, ".who-out { flex: none; }") {
		t.Error("app.css: нет стиля .who-out")
	}
}

// L1: кнопка копирует префикс ключа — подпись и подсказка говорят это прямо.
func TestP6UIKeyCopyPrefixLabel(t *testing.T) {
	html, script := p6Read(t, "index.html"), p6Read(t, "app.js")
	en, ru := p6Dict(t, script)
	btn := regexp.MustCompile(`<button[^>]*id="key-copy"[^>]*>`).FindString(html)
	if btn == "" {
		t.Fatal("index.html: нет #key-copy")
	}
	for _, w := range []string{`aria-label="Copy key prefix"`, `title="Copy key prefix"`, `data-i18n-title="head.copyKey"`, `data-i18n-aria="head.copyKey"`} {
		if !strings.Contains(btn, w) {
			t.Errorf("#key-copy: нет %q: %s", w, btn)
		}
	}
	if v := p6UiDictValue(t, en, "head.copyKey"); v != "Copy key prefix" {
		t.Errorf("DICT.en head.copyKey = %q", v)
	}
	if v := p6UiDictValue(t, ru, "head.copyKey"); !strings.Contains(v, "префикс") {
		t.Errorf("DICT.ru head.copyKey = %q", v)
	}
	if v := p6UiDictValue(t, en, "keys.copy"); v != "Copy key" {
		t.Errorf("DICT.en keys.copy изменён (полный токен): %q", v)
	}
}

// L2: Tools различает пустой каталог и ноль совпадений под фильтрами.
func TestP6UIToolsEmptyVsNoMatch(t *testing.T) {
	html, script := p6Read(t, "index.html"), p6Read(t, "app.js")
	en, ru := p6Dict(t, script)
	p6UiNeed(t, "index.html", html,
		`<div class="empty" id="tools-empty" hidden>`,
		`id="tools-empty-h" data-i18n="tools.emptyTitle"`,
		`id="tools-empty-text" data-i18n="tools.empty"`,
	)
	for _, k := range []string{"tools.emptyTitle", "tools.empty", "tools.noMatchTitle", "tools.noMatchText"} {
		ev, rv := p6UiDictValue(t, en, k), p6UiDictValue(t, ru, k)
		if ev == "" || rv == "" || !p6UiCyrillic(rv) {
			t.Errorf("DICT %s: en=%q ru=%q", k, ev, rv)
		}
	}
	if p6UiDictValue(t, en, "tools.emptyTitle") == p6UiDictValue(t, en, "tools.noMatchTitle") {
		t.Error("tools.emptyTitle и tools.noMatchTitle совпадают")
	}
	rt := p6Fn(script, "renderTools")
	p6UiNeed(t, "renderTools", rt,
		"var filtered = !!(q || st.toolsFilter);",
		"$('tools-empty-h').textContent = t(filtered ? 'tools.noMatchTitle' : 'tools.emptyTitle');",
		"$('tools-empty-text').textContent = t(filtered ? 'tools.noMatchText' : 'tools.empty');",
	)
}

// L3: активная вкладка прокручивается в видимую часть полосы на прямой
// ссылке/смене маршрута, но не на каждом 5-секундном тике.
func TestP6UITabRevealOnRoute(t *testing.T) {
	script := p6Read(t, "app.js")
	reveal := p6Fn(script, "revealActiveTab")
	p6UiNeed(t, "revealActiveTab", reveal,
		"var btn = $('tabbtn-' + st.tab);",
		"btn.scrollIntoView({ block: 'nearest', inline: 'nearest' });",
	)
	at := p6Fn(script, "applyTab")
	p6UiNeed(t, "applyTab", at, "if (reveal && name) { revealActiveTab(); }")
	p6UiNeed(t, "setTab", p6Fn(script, "setTab"), "applyTab(name, true);")
	p6UiNeed(t, "select", p6Fn(script, "select"), "if (st.page === 'sets' && !st.list) { revealActiveTab(); }")
	p6UiNeed(t, "app.js", script, "applyTab(st.sel ? st.tab : null, true);")
	p6UiNeed(t, "renderChrome", p6Fn(script, "renderChrome"), "applyTab(none || st.list ? null : st.tab);")
	if strings.Contains(p6Fn(script, "renderChrome"), "applyTab(none || st.list ? null : st.tab, true)") {
		t.Error("renderChrome прокручивает вкладки на каждом тике")
	}
}

// CI overflow: на узком экране мобильный топбар отдаёт место кнопке выхода —
// breadcrumb (имя страницы дублирует h1) скрыт целиком, а не только его части.
func TestP6UIMobileTopbarHidesBreadcrumb(t *testing.T) {
	css := p6Read(t, "app.css")
	start := strings.LastIndex(css, "@media (max-width: 640px)")
	if start < 0 {
		t.Fatal("app.css: нет @media (max-width: 640px)")
	}
	if !strings.Contains(css[start:], ".crumbs { display: none; }") {
		t.Error("app.css: в мобильном топбаре .crumbs не скрыт целиком")
	}
}
