package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func p6Read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func p6Fn(script, name string) string {
	re := regexp.MustCompile(`(?s)function ` + regexp.QuoteMeta(name) + `\([^)]*\) \{.*?\n  \}`)
	return re.FindString(script)
}

func p6Dict(t *testing.T, script string) (string, string) {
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

// M9 (панель): HTTP 200 с unreachable/errors различается с пустым журналом и
// с неполной историей — предупреждение видно, доступные строки не теряются.
func TestP6PanelCallsHonestStates(t *testing.T) {
	script := p6Read(t, "app.js")

	alert := p6Fn(script, "callsAlert")
	for _, want := range []string{
		"el('p', 'form-alert form-alert-warn')",
		"node.id = 'calls-alert';",
		"node.setAttribute('role', 'status');",
	} {
		if !strings.Contains(alert, want) {
			t.Errorf("callsAlert: нет %q", want)
		}
	}

	rc := p6Fn(script, "renderCalls")
	for _, want := range []string{
		"var unreach = data.unreachable || [];",
		"var errs = data.errors || [];",
		"var bad = unreach.length > 0 || errs.length > 0;",
		"note.querySelector('.empty-title').textContent = t('calls.unreachTitle');",
		"note.querySelector('.empty-text').textContent = t('calls.unreachText', { why: why });",
		"show(alert, bad);",
		"if (bad) { alert.textContent = t('calls.partial', { why: why }); }",
	} {
		if !strings.Contains(rc, want) {
			t.Errorf("renderCalls: нет %q", want)
		}
	}
	// Непустые строки и предупреждение о частичной истории показываются вместе.
	if strings.Index(rc, "show(alert, bad);") > strings.Index(rc, "show(note, rows.length === 0);") {
		t.Error("renderCalls: предупреждение о частичной истории скрывается вместе с таблицей")
	}

	// Статистика: errors показываются, доступные итоги при этом остаются.
	rs := p6Fn(script, "renderStats")
	for _, want := range []string{
		"var errs = (d && d.errors) || [];",
		"alerts.push(t('stats.historyErr', { list: errs.join('; ') }));",
		"show($('stats-unreach'), alerts.length > 0);",
		"$('stats-unreach').textContent = alerts.join(' · ');",
	} {
		if !strings.Contains(rs, want) {
			t.Errorf("renderStats: нет %q", want)
		}
	}
	if ai, ei := strings.Index(rs, "stats.historyErr"), strings.Index(rs, "if (empty) {"); ai < 0 || ei < 0 || ai > ei {
		t.Error("renderStats: предупреждение об ошибках истории должно показываться и при пустом totals")
	}
}

// M9: ключи предупреждений есть в обеих локалях ровно по разу и с плейсхолдерами.
func TestP6PanelHistoryDictKeys(t *testing.T) {
	script := p6Read(t, "app.js")
	en, ru := p6Dict(t, script)
	cyr := regexp.MustCompile(`\p{Cyrillic}`)
	for _, k := range []struct {
		key, wantEn, wantRu string
	}{
		{"calls.unreachTitle", "", ""},
		{"calls.unreachText", "{why}", "{why}"},
		{"calls.partial", "{why}", "{why}"},
		{"stats.historyErr", "{list}", "{list}"},
	} {
		for _, d := range []struct {
			name, body string
		}{{"en", en}, {"ru", ru}} {
			if n := strings.Count(d.body, "'"+k.key+"':"); n != 1 {
				t.Errorf("DICT.%s: ключ %q встречается %d раз, нужно 1", d.name, k.key, n)
			}
		}
		enVal := bAuditDictValue(en, k.key)
		ruVal := bAuditDictValue(ru, k.key)
		if enVal == "" || ruVal == "" {
			t.Errorf("DICT: пустой перевод %q", k.key)
			continue
		}
		if cyr.MatchString(enVal) {
			t.Errorf("DICT.en %q содержит кириллицу: %q", k.key, enVal)
		}
		if !cyr.MatchString(ruVal) {
			t.Errorf("DICT.ru %q без русского текста: %q", k.key, ruVal)
		}
		if k.wantEn != "" && !strings.Contains(enVal, k.wantEn) {
			t.Errorf("DICT.en %q без плейсхолдера %s: %q", k.key, k.wantEn, enVal)
		}
		if k.wantRu != "" && !strings.Contains(ruVal, k.wantRu) {
			t.Errorf("DICT.ru %q без плейсхолдера %s: %q", k.key, k.wantRu, ruVal)
		}
	}
}

// all: канонический селектор API — "*" для всех наборов, "id:all" для явного
// старого набора all; в адресе s-set=all (все наборы) и s-set=id:all (набор all).
func TestP6PanelAllSelector(t *testing.T) {
	script := p6Read(t, "app.js")
	sel := p6Fn(script, "statsSetParam")
	p6UiNeed(t, "statsSetParam", sel,
		"if (!id || id === '*') { return '*'; }",
		"if (id === 'all') { return 'id:all'; }",
		"return id;",
	)
	sp := p6Fn(script, "statsPath")
	if !strings.Contains(sp, "encodeURIComponent(statsSetParam(st.st.set))") {
		t.Error("statsPath: должен использовать канонический селектор statsSetParam")
	}
	if strings.Contains(sp, "st.st.set || 'all'") || strings.Contains(sp, "st.st.set || '*'") {
		t.Error("statsPath: остался прямой селектор вместо канонического")
	}
	if !strings.Contains(script, "var key = st.st.period + '|' + statsSetParam(st.st.set);") {
		t.Error("срез статистики: ключ кэша facet должен строиться из канонического селектора (колизия all)")
	}
	if strings.Contains(script, "st.st.set || 'all'") {
		t.Error("срез статистики: остался ключ кэша со старым конфликтом (st.st.set || 'all')")
	}
	if kpi := p6Fn(script, "loadKpi"); !strings.Contains(kpi, "encodeURIComponent(statsSetParam(id))") {
		t.Error("loadKpi: явный набор all должен запрашиваться как id:all")
	}
	if !strings.Contains(script, "get('/api/stats?set=*&period=7d&bucket=day')") {
		t.Error("обзор хоста: общий срез должен запрашиваться с set=*")
	}
	if strings.Contains(script, "get('/api/stats?set=all&period=7d&bucket=day')") {
		t.Error("обзор хоста: остался set=all, конфликтующий с набором all")
	}
	mock := p6Fn(script, "mockStats")
	p6UiNeed(t, "mockStats", mock,
		"var sel = q.set || '';",
		"var explicit = sel !== '' && sel !== '*' && sel !== 'all';",
		"var setId = sel.indexOf('id:') === 0 ? sel.slice(3) : sel;",
		"if (explicit && r.set !== setId) { return; }",
	)

	from := p6Fn(script, "statsSetFromUrl")
	for _, want := range []string{
		"if (v.indexOf('id:') === 0) { return v.slice(3); }",
		"return v === 'all' ? '' : v;",
	} {
		if !strings.Contains(from, want) {
			t.Errorf("statsSetFromUrl: нет %q", want)
		}
	}
	to := p6Fn(script, "statsToUrl")
	for _, want := range []string{
		"var set = st.st.set || (st.st.setFixed ? 'all' : '');",
		"if (st.st.set === 'all') { set = 'id:all'; }",
		"u.searchParams.set('s-set', set)",
	} {
		if !strings.Contains(to, want) {
			t.Errorf("statsToUrl: нет %q", want)
		}
	}
	sync := p6Fn(script, "syncStatsFromUrl")
	if !strings.Contains(sync, "set: setParam === '' ? (st.sel || '') : statsSetFromUrl(),") {
		t.Error("syncStatsFromUrl: id:all из адреса не разбирается как набор all")
	}
}
