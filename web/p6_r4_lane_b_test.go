package web

import (
	"strings"
	"testing"
)

// A2: пропавший профиль переживает пустой список и смену языка, ключ без
// явного выбора не выдаётся; «без профиля» снимает предупреждение явно.
func TestP6R4A2KeyProfileGoneSurvivesAndBlocks(t *testing.T) {
	script := p6Read(t, "app.js")
	init := p6Fn(script, "expireSession")
	if !strings.Contains(script, "keyProfileMissing: false") {
		t.Error("state: нет keyProfileMissing")
	}
	p6UiNeed(t, "expireSession", init, "st.keyProfileMissing = false;", "st.keyProfile = '';")

	fill := p6Fn(script, "fillKeyProfiles")
	p6UiNeed(t, "fillKeyProfiles", fill,
		"var wasGone = !!st.keyProfileMissing;",
		"if (!names.length && !(want && names.indexOf(want) < 0)) {",
		"if (want && names.indexOf(want) < 0) {",
		"gone.disabled = true;",
		"st.keyProfileMissing = true;",
		"warnBox.textContent = t('keys.profileGone', { name: want });",
		"show(warnBox, true);",
		"st.keyProfileMissing = false;",
	)
	// Пустой список профилей не должен молча стирать отсутствующий выбор:
	// ранний выход разрешён только без want-профиля.
	emptyIdx := strings.Index(fill, "if (!names.length && !(want && names.indexOf(want) < 0)) {")
	goneIdx := strings.Index(fill, "if (want && names.indexOf(want) < 0) {")
	if emptyIdx < 0 || goneIdx < 0 || emptyIdx > goneIdx {
		t.Error("fillKeyProfiles: ранний выход при пустых профилях должен проверять отсутствующий выбор до ветки gone")
	}

	chg := p6FnSlice(script, "$('key-profile').addEventListener('change'", "});")
	p6UiNeed(t, "key-profile change", chg,
		"st.keyProfile = this.value;",
		"st.keyProfileMissing = false;",
		"show(warnBox, false);",
	)
	submit := p6FnSlice(script, "$('key-form').addEventListener('submit'", "\n  });")
	p6UiNeed(t, "key submit", submit,
		"if (st.keyProfile && names.indexOf(st.keyProfile) < 0) {",
		"warnBox.textContent = t('keys.profileGone', { name: st.keyProfile });",
		"return;",
	)
	// Смена языка перерисовывает профили без сброса выбора.
	if !strings.Contains(script, "fillKeyProfiles(current());") {
		t.Error("relang не перерисовывает профили после смены языка")
	}
}

// p6FnSlice возвращает фрагмент от подстроки start до первого end после неё.
func p6FnSlice(script, start, end string) string {
	i := strings.Index(script, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(script[i:], end)
	if j < 0 {
		return script[i:]
	}
	return script[i : i+j+len(end)]
}

// A8: канонический селектор statsSetParam разводит агрегат "*" и старый набор
// "all" (id:all) в запросах, KPI и ключе кэша фасетов.
func TestP6R4A8CanonicalSelectorAndCacheKey(t *testing.T) {
	script := p6Read(t, "app.js")
	p6UiNeed(t, "statsSetParam", p6Fn(script, "statsSetParam"),
		"if (!id || id === '*') { return '*'; }",
		"if (id === 'all') { return 'id:all'; }",
		"return id;",
	)
	sp := p6Fn(script, "statsPath")
	p6UiNeed(t, "statsPath", sp, "encodeURIComponent(statsSetParam(st.st.set))")
	if strings.Contains(sp, "st.st.set || 'all'") || strings.Contains(sp, "st.st.set || '*'") {
		t.Error("statsPath: остался прямой селектор")
	}
	if !strings.Contains(script, "var key = st.st.period + '|' + statsSetParam(st.st.set);") {
		t.Error("ключ facet не использует канонический селектор")
	}
	for _, bad := range []string{"st.st.period + '|' + (st.st.set || 'all')", "st.st.period + '|' + (st.st.set || '*')"} {
		if strings.Contains(script, bad) {
			t.Errorf("остался старый ключ кэша %q", bad)
		}
	}
	p6UiNeed(t, "loadKpi", p6Fn(script, "loadKpi"), "encodeURIComponent(statsSetParam(id))")
	mock := p6Fn(script, "mockStats")
	p6UiNeed(t, "mockStats", mock,
		"var sel = q.set || '';",
		"var explicit = sel !== '' && sel !== '*' && sel !== 'all';",
		"var setId = sel.indexOf('id:') === 0 ? sel.slice(3) : sel;",
		"if (explicit && r.set !== setId) { return; }",
	)
}

// A10: ошибки/partial состояния Calls хранятся отдельно от KPI/статистики,
// догрузка сохраняет флаги и не считает неполную/пустую страницу концом истории.
func TestP6R4A10CallsStateAndLoadMore(t *testing.T) {
	script := p6Read(t, "app.js")
	if !strings.Contains(script, "callsErr: '', callsUnreachable: [], callsErrors: [],") {
		t.Error("host state: нет отдельных callsUnreachable/callsErrors")
	}
	if !strings.Contains(script, "callsMore: { paged: false, busy: false, full: false, err: '' }") {
		t.Error("callsMore: нет err")
	}
	host := p6Fn(script, "renderHost")
	p6UiNeed(t, "renderHost", host,
		"var cp = hostCallsProblem();",
		"if (cp.err) {",
		"notes.push(t('calls.unavailable')",
		"if (cp.partial) {",
		"notes.push(t('calls.partial', { why: cp.why || '?' }));",
	)
	hc := p6Fn(script, "renderHostCalls")
	p6UiNeed(t, "renderHostCalls", hc,
		"var cp = hostCallsProblem();",
		"var failed = rows.length === 0 && !!(cp.err || cp.partial);",
		"t('calls.unreachTitle')",
		"t('calls.unreachText', { why: cp.why })",
		"t('host.callsEmpty')",
	)
	refresh := p6Fn(script, "refreshHost")
	p6UiNeed(t, "refreshHost", refresh,
		"st.host.kpi = statsData;",
		"st.host.kpiErr = statsData ? '' : (statsErr || t('calls.unavailable'));",
		"st.host.callsUnreachable = callsData.unreachable || [];",
		"st.host.callsErrors = callsData.errors || [];",
		"st.host.callsErr = (calls && calls.err) || t('calls.unavailable');",
	)
	more := p6Fn(script, "loadMoreCalls")
	p6UiNeed(t, "loadMoreCalls", more,
		"if (!page) {",
		"st.callsMore.err = t('calls.unavailable');",
		"data.unreachable = uniqStrings((data.unreachable || []).concat(filtered.unreachable || []));",
		"data.errors = uniqStrings((data.errors || []).concat(filtered.errors || []));",
		"var pageBad = (filtered.unreachable || []).length > 0 || (filtered.errors || []).length > 0;",
		"st.callsMore.full = rows.length >= CALLS_PAGE || pageBad;",
		"st.callsMore.err = e.message || String(e);",
	)
	rc := p6Fn(script, "renderCalls")
	p6UiNeed(t, "renderCalls", rc,
		"var why = errs.concat(unreach).filter(function (v) { return !!v; }).join('; ');",
		"var pageErr = st.callsMore && st.callsMore.err ? st.callsMore.err : '';",
		"if (pageErr) {",
		"why = why ? why + '; ' + pageErr : pageErr;",
		"t('calls.partial', { why: why })",
	)
}

// A11: выход чистит DOM/секреты до replace-перехода; гонка экспорта после
// импорта отбрасывает устаревший ответ и перечитывает реестр.
func TestP6R4A11BFCacheCleanupAndExportRace(t *testing.T) {
	script := p6Read(t, "app.js")
	lo := p6Fn(script, "logout")
	p6UiNeed(t, "logout", lo,
		"send('POST', '/api/logout', null, true)",
		"expireSession();",
		"location.replace('/login');",
	)
	if strings.Contains(lo, "location.assign('/login')") {
		t.Error("logout: assign оставлен")
	}
	exp := p6Fn(script, "expireSession")
	p6UiNeed(t, "expireSession", exp,
		"ioRegSeq++;",
		"ioData = null;",
		"st.callsErr = ''; st.kpiErr = '';",
		"st.callsMore = { paged: false, busy: false, full: false, err: '' };",
		"st.keyProfileMissing = false;",
		"var newKey = $('new-key'); if (newKey) { newKey.textContent = ''; }",
		"closeAuth();",
	)
	load := p6Fn(script, "loadIoRegistry")
	p6UiNeed(t, "loadIoRegistry", load,
		"var seq = ++ioRegSeq;",
		"ioData = null;",
		"if (seq !== ioRegSeq || st.expired) { return; }",
		"$('io-reg-dl').disabled = false;",
	)
	if strings.Count(load, "seq !== ioRegSeq") < 2 {
		t.Error("loadIoRegistry: проверка seq нужна и в then, и в catch")
	}
	inv := p6Fn(script, "invalidateIoRegistry")
	p6UiNeed(t, "invalidateIoRegistry", inv,
		"ioRegSeq++;",
		"ioData = null;",
		"ioRegBusy = false;",
		"ioRegErr = '';",
		"$('io-reg-dl').disabled = true;",
		"$('io-reg-copy').disabled = true;",
		"ioNote();",
	)
	imp := p6Fn(script, "ioImport")
	p6UiNeed(t, "ioImport", imp,
		"invalidateIoRegistry();",
		"return loadState().then(function () { return loadIoRegistry(); });",
	)
	if strings.Contains(imp, "ioData = null;") {
		t.Error("ioImport: прямое обнуление снимка запрещено (нужен invalidateIoRegistry)")
	}
}
