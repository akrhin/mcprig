package web

import (
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func uiAuditFile(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(FS(), name)
	if err != nil {
		t.Fatal(err)
	}
	return phase4NormalizeEOL(string(b))
}

func cssRule(css, selector string) string {
	re := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(selector) + `[ \t]*\{([^{}]*)\}`)
	m := re.FindStringSubmatch(css)
	if m == nil {
		return ""
	}
	return m[1]
}

func tagByID(doc, id string) string {
	re := regexp.MustCompile(`<[a-zA-Z][^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	return re.FindString(doc)
}

func minHeightPx(block string) int {
	m := regexp.MustCompile(`min-height:\s*(\d+)px`).FindStringSubmatch(block)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func parseHex(s string) (r, g, b float64) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff)
}

func luminance(hex string) float64 {
	lin := func(c float64) float64 {
		c /= 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	r, g, b := parseHex(hex)
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func paletteVars(block string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`--([a-z0-9-]+):\s*(#[0-9a-fA-F]{3,6})`).FindAllStringSubmatch(block, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// TestFocusRingContrast: фокус поля/поиска виден во всех палитрах: кольцо
// рисуется --accent (не --accent-soft), контраст к фону поля не ниже 3:1.
func TestFocusRingContrast(t *testing.T) {
	appCSS := uiAuditFile(t, "app.css")
	themesCSS := uiAuditFile(t, "themes.css")
	win98CSS := uiAuditFile(t, "win98.css")

	inputFocus := cssRule(appCSS, ".input:focus-visible")
	if !strings.Contains(inputFocus, "outline: 2px solid var(--accent)") {
		t.Errorf(".input:focus-visible не рисует кольцо акцентом: %q", strings.TrimSpace(inputFocus))
	}
	if strings.Contains(inputFocus, "accent-soft") {
		t.Errorf(".input:focus-visible всё ещё опирается на accent-soft: %q", strings.TrimSpace(inputFocus))
	}

	searchFocus := cssRule(appCSS, ".searchfield:focus-within")
	if !strings.Contains(searchFocus, "outline: 2px solid var(--accent)") {
		t.Errorf(".searchfield:focus-within без видимого кольца акцентом: %q", strings.TrimSpace(searchFocus))
	}
	w98Search := cssRule(win98CSS, `html[data-theme="win98"] .searchfield:focus-within`)
	if !strings.Contains(w98Search, "outline: 1px dotted var(--w98-dk)") {
		t.Errorf("win98 .searchfield:focus-within без пунктира: %q", strings.TrimSpace(w98Search))
	}

	palettes := []struct {
		name  string
		block string
	}{}
	if m := regexp.MustCompile(`(?s):root\s*\{(.*?)\}`).FindStringSubmatch(themesCSS); m != nil {
		palettes = append(palettes, struct {
			name  string
			block string
		}{"dark", m[1]})
	}
	for _, m := range regexp.MustCompile(`(?s)html\[data-palette="([^"]+)"\]\s*\{(.*?)\}`).FindAllStringSubmatch(themesCSS, -1) {
		palettes = append(palettes, struct {
			name  string
			block string
		}{m[1], m[2]})
	}
	if len(palettes) < 8 {
		t.Fatalf("в themes.css найдено %d палитр, ожидалось 8", len(palettes))
	}
	for _, p := range palettes {
		v := paletteVars(p.block)
		if v["accent"] == "" || v["surface"] == "" {
			t.Errorf("палитра %s: нет --accent или --surface", p.name)
			continue
		}
		if c := contrastRatio(v["accent"], v["surface"]); c < 3 {
			t.Errorf("палитра %s: контраст accent/surface = %.2f (< 3:1)", p.name, c)
		}
		if field := v["w98-field"]; field != "" {
			if c := contrastRatio(v["accent"], field); c < 3 {
				t.Errorf("палитра %s: контраст accent/w98-field = %.2f (< 3:1)", p.name, c)
			}
		}
	}
}

// TestRevokedKeyContrast: отозванный ключ отличается пунктиром и зачёркнутым
// именем, а не прозрачностью; текст в отозванной карточке (имя, подпись,
// бейдж, выключенное поле) держит контраст >= 4.5:1 во всех палитрах.
func TestRevokedKeyContrast(t *testing.T) {
	appCSS := uiAuditFile(t, "app.css")
	win98CSS := uiAuditFile(t, "win98.css")

	revoked := cssRule(appCSS, `.keyitem[data-revoked="true"]`)
	if revoked == "" {
		t.Fatal("app.css: нет правила .keyitem[data-revoked=\"true\"]")
	}
	if strings.Contains(revoked, "opacity") {
		t.Errorf("app.css: отозванная карточка снова гасится opacity: %q", strings.TrimSpace(revoked))
	}
	for _, want := range []string{"border-style: dashed", "border-color: var(--line-strong)"} {
		if !strings.Contains(revoked, want) {
			t.Errorf("app.css: revoked-карточка без %q: %q", want, strings.TrimSpace(revoked))
		}
	}
	name := cssRule(appCSS, `.keyitem[data-revoked="true"] .key-name`)
	for _, want := range []string{"color: var(--text-mute)", "text-decoration: line-through"} {
		if !strings.Contains(name, want) {
			t.Errorf("app.css: revoked .key-name без %q: %q", want, strings.TrimSpace(name))
		}
	}
	input := cssRule(appCSS, `.keyitem[data-revoked="true"] .input:disabled`)
	if !strings.Contains(input, "opacity: 1") || !strings.Contains(input, "color: var(--text-mute)") {
		t.Errorf("app.css: выключенное поле отозванного ключа всё ещё гасится: %q", strings.TrimSpace(input))
	}
	w98Revoked := cssRule(win98CSS, `html[data-theme="win98"] .keyitem[data-revoked="true"]`)
	if w98Revoked == "" {
		t.Fatal("win98.css: нет правила для отозванного ключа")
	}
	if strings.Contains(w98Revoked, "opacity") {
		t.Errorf("win98.css: отозванная карточка снова гасится opacity: %q", strings.TrimSpace(w98Revoked))
	}
	if !strings.Contains(w98Revoked, "border-style: dashed") {
		t.Errorf("win98.css: у отозванной карточки нет пунктира: %q", strings.TrimSpace(w98Revoked))
	}
	for _, file := range []struct{ name, css string }{{"app.css", appCSS}, {"win98.css", win98CSS}} {
		bad := regexp.MustCompile(`(?s)\.keyitem\[data-revoked="true"\][^{]*\{[^}]*opacity\s*:\s*\.?6`)
		if bad.MatchString(file.css) {
			t.Errorf("%s: opacity .6 вернулась к .keyitem[data-revoked]", file.name)
		}
	}

	themesCSS := uiAuditFile(t, "themes.css")
	palettes := []struct{ name, block string }{}
	if m := regexp.MustCompile(`(?s):root\s*\{(.*?)\}`).FindStringSubmatch(themesCSS); m != nil {
		palettes = append(palettes, struct{ name, block string }{"dark", m[1]})
	}
	for _, m := range regexp.MustCompile(`(?s)html\[data-palette="([^"]+)"\]\s*\{(.*?)\}`).FindAllStringSubmatch(themesCSS, -1) {
		palettes = append(palettes, struct{ name, block string }{m[1], m[2]})
	}
	if len(palettes) < 8 {
		t.Fatalf("в themes.css найдено %d палитр, ожидалось 8", len(palettes))
	}
	for _, p := range palettes {
		v := paletteVars(p.block)
		if v["text-mute"] == "" || v["bg"] == "" {
			t.Errorf("палитра %s: нет --text-mute или --bg", p.name)
			continue
		}
		// --bg — фон карточки; --surface-2 — фон бейджа профиля в default,
		// --w98-field — фон бейджа и поля ввода в win98.
		for _, bg := range []string{"bg", "surface", "surface-2", "w98-field"} {
			if v[bg] == "" {
				continue
			}
			if c := contrastRatio(v["text-mute"], v[bg]); c < 4.5 {
				t.Errorf("палитра %s: контраст text-mute/%s = %.2f (< 4.5:1)", p.name, bg, c)
			}
		}
	}
}

// TestSegmentedFocusInset: .segmented и прокручиваемые вкладки не срезают фокус.
func TestSegmentedFocusInset(t *testing.T) {
	appCSS := uiAuditFile(t, "app.css")
	if b := cssRule(appCSS, ".segbtn:focus-visible"); !strings.Contains(b, "outline-offset: -2px") {
		t.Errorf(".segbtn:focus-visible не внутри .segmented: %q", strings.TrimSpace(b))
	}
	re := regexp.MustCompile(`\.pagenav \.segbtn:focus-visible[^{]*\{([^{}]*)\}`)
	m := re.FindStringSubmatch(appCSS)
	if m == nil || !strings.Contains(m[1], "outline-offset: -3px") {
		t.Errorf("у .pagenav/.tabs фокус не внутри прокрутки: %v", m)
	}
}

// TestWin98PrimaryFocus: .btn-primary в win98 сохраняет пунктир фокуса.
func TestWin98PrimaryFocus(t *testing.T) {
	win98CSS := uiAuditFile(t, "win98.css")
	focus := cssRule(win98CSS, `html[data-theme="win98"] .btn-primary:focus-visible`)
	if !strings.Contains(focus, "outline: 1px dotted var(--w98-dk)") || !strings.Contains(focus, "outline-offset: -5px") {
		t.Errorf("win98 .btn-primary:focus-visible: %q", strings.TrimSpace(focus))
	}
	base := cssRule(win98CSS, `html[data-theme="win98"] .btn-primary:not(:focus-visible)`)
	if !strings.Contains(base, "outline: 1px solid var(--w98-dk)") {
		t.Errorf("постоянная рамка .btn-primary должна быть только без :focus-visible: %q", strings.TrimSpace(base))
	}
	if regexp.MustCompile(`\.btn-primary:active\s*\{\s*outline:\s*0`).MatchString(win98CSS) {
		t.Error("win98 .btn-primary:active { outline: 0 } убивает фокус")
	}
}

// themeLabelMaps разбирает LABELS из theme.js: id → ключ DICT.
func themeLabelMaps(t *testing.T, themeJS string) (themes, groups, palettes map[string]string) {
	t.Helper()
	at := strings.Index(themeJS, "var LABELS = {")
	if at < 0 {
		t.Fatal("theme.js: нет LABELS")
	}
	rest := themeJS[at:]
	end := strings.Index(rest, "\n  };")
	if end < 0 {
		t.Fatal("theme.js: LABELS не закрыт")
	}
	block := rest[:end]
	read := func(name string) map[string]string {
		m := regexp.MustCompile(`(?s)` + name + `:\s*\{([^}]*)\}`).FindStringSubmatch(block)
		if m == nil {
			t.Fatalf("theme.js: LABELS.%s не найден", name)
		}
		out := map[string]string{}
		pair := regexp.MustCompile(`(?:'([a-z0-9-]+)'|([a-z0-9-]+))\s*:\s*'([^']+)'`)
		for _, p := range pair.FindAllStringSubmatch(m[1], -1) {
			k := p[1]
			if k == "" {
				k = p[2]
			}
			out[k] = p[3]
		}
		return out
	}
	return read("themes"), read("groups"), read("palettes")
}

// TestThemeSingleSource: theme.js — единый источник схем и подписей; статического
// дубля кнопок в index.html нет, меню строит app.js из window.MCPRIG_THEMES.
func TestThemeSingleSource(t *testing.T) {
	themeJS := uiAuditFile(t, "theme.js")
	for _, want := range []string{
		"window.MCPRIG_THEMES = {",
		"schemes: SCHEMES", "first: FIRST", "schemeKey: schemeKey", "labels: LABELS",
		"key: KEY", "pkey: PKEY", "alias: ALIAS",
	} {
		if !strings.Contains(themeJS, want) {
			t.Errorf("theme.js: нет экспорта %q", want)
		}
	}

	start := strings.Index(themeJS, "var SCHEMES = {")
	if start < 0 {
		t.Fatal("theme.js: нет SCHEMES")
	}
	rest := themeJS[start:]
	end := strings.Index(rest, "\n  };")
	if end < 0 {
		t.Fatal("theme.js: SCHEMES не закрыт")
	}
	reEntry := regexp.MustCompile(`(?m)^\s*(?:'([a-z0-9-]+)'|([a-z0-9-]+))\s*:\s*\{([^}]*)\}`)
	rePal := regexp.MustCompile(`(?:'([a-z0-9-]+)'|([a-z0-9-]+))\s*:\s*1`)
	schemes := map[string]map[string]bool{}
	for _, m := range reEntry.FindAllStringSubmatch(rest[:end], -1) {
		key := m[1]
		if key == "" {
			key = m[2]
		}
		schemes[key] = map[string]bool{}
		for _, p := range rePal.FindAllStringSubmatch(m[3], -1) {
			pk := p[1]
			if pk == "" {
				pk = p[2]
			}
			schemes[key][pk] = true
		}
	}
	if len(schemes) != 2 || len(schemes["default"]) != 4 || len(schemes["win98"]) != 4 {
		t.Fatalf("theme.js SCHEMES разобраны неверно: %v", schemes)
	}
	themeLabels, groupLabels, paletteLabels := themeLabelMaps(t, themeJS)
	if len(themeLabels) != len(schemes) || len(groupLabels) != len(schemes) || len(paletteLabels) != 8 {
		t.Fatalf("theme.js LABELS: themes=%v groups=%v palettes=%v", themeLabels, groupLabels, paletteLabels)
	}
	for theme, pals := range schemes {
		if themeLabels[theme] == "" {
			t.Errorf("theme.js: нет подписи темы %q", theme)
		}
		if groupLabels[theme] == "" {
			t.Errorf("theme.js: нет подписи группы схем %q", theme)
		}
		for pal := range pals {
			if paletteLabels[pal] == "" {
				t.Errorf("theme.js: нет подписи палитры %q из SCHEMES[%s]", pal, theme)
			}
		}
	}

	html := uiAuditFile(t, "index.html")
	if regexp.MustCompile(`\bdata-(?:theme|palette)-opt=`).MatchString(html) {
		t.Error("index.html: остался статический список кнопок тем/палитр")
	}
	if strings.Contains(html, "data-family=") {
		t.Error("index.html: осталась статическая группа палитр data-family")
	}
	menu := regexp.MustCompile(`(?s)<div[^>]*id="theme-menu"[^>]*>(.*?)</div>`).FindStringSubmatch(html)
	if menu == nil {
		t.Fatal("index.html: нет #theme-menu")
	}
	if strings.TrimSpace(menu[1]) != "" {
		t.Errorf("index.html: #theme-menu должен быть пустым контейнером: %q", menu[1])
	}
	if tag := tagByID(html, "theme-menu"); !strings.Contains(tag, `role="menu"`) {
		t.Errorf("index.html: #theme-menu без role=menu: %s", tag)
	}
	btn := tagByID(html, "theme-btn")
	for _, want := range []string{`aria-haspopup="true"`, `aria-expanded="false"`, `aria-controls="theme-menu"`} {
		if !strings.Contains(btn, want) {
			t.Errorf("index.html: #theme-btn без %s: %s", want, btn)
		}
	}
}

// TestTouchTargets: рабочие цели не ниже 44px; win98 touch-правило с 1024px/coarse.
func TestTouchTargets(t *testing.T) {
	appCSS := uiAuditFile(t, "app.css")
	for _, sel := range []string{
		".set-item", ".check", ".btn", ".btn-sm", ".btn-xs", ".link-btn", ".tab",
		".segbtn", ".input", ".searchfield .input", ".endpoint", ".rail-add",
		".menu-item", ".langsel select", ".fsel select", ".key-note .input",
		".skip", ".rail-form .input",
	} {
		if h := minHeightPx(cssRule(appCSS, sel)); h < 44 {
			t.Errorf("%s: min-height %dpx < 44px", sel, h)
		}
	}
	for _, sel := range []string{".ghost-icon", ".icon-xs"} {
		b := cssRule(appCSS, sel)
		if !strings.Contains(b, "width: 44px") || !strings.Contains(b, "height: 44px") {
			t.Errorf("%s: цель не 44x44: %q", sel, strings.TrimSpace(b))
		}
	}
	cellLink := regexp.MustCompile(`(?m)^\.cell-name a[^{]*\{([^{}]*)\}`).FindStringSubmatch(appCSS)
	if cellLink == nil || !strings.Contains(cellLink[1], "min-height: 44px") || !strings.Contains(cellLink[1], "min-width: 44px") {
		t.Error("ссылки в ячейках таблицы не 44px")
	}

	win98CSS := uiAuditFile(t, "win98.css")
	at := strings.Index(win98CSS, "@media (max-width: 1024px), (pointer: coarse)")
	if at < 0 {
		t.Fatal("win98.css: нет touch-медиа на max-width:1024px / pointer:coarse")
	}
	rest := win98CSS[at:]
	end := strings.Index(rest, "\n}")
	if end < 0 {
		t.Fatal("win98.css: touch-медиа не закрыто")
	}
	block := rest[:end]
	for _, want := range []string{"min-height: 44px", "width: 44px", "height: 44px", "min-width: 44px"} {
		if !strings.Contains(block, want) {
			t.Errorf("win98 touch-медиа: нет %q", want)
		}
	}
	if strings.Contains(block, "40px") {
		t.Error("win98 touch-медиа всё ещё содержит 40px")
	}
}

// TestTileButtonHoverActive: плитки-кнопки реагируют на наведение и нажатие.
func TestTileButtonHoverActive(t *testing.T) {
	for _, file := range []string{"app.css", "win98.css"} {
		css := uiAuditFile(t, file)
		for _, want := range []string{"button.tile:hover", "button.tile:active"} {
			if !strings.Contains(css, want) {
				t.Errorf("%s: нет %s", file, want)
			}
		}
	}
}

// TestA11yMarkupAttrs: ARIA-атрибуты и контракт #copy/#add-toggle/#set-error и др.
func TestA11yMarkupAttrs(t *testing.T) {
	html := uiAuditFile(t, "index.html")

	checks := []struct {
		id   string
		want []string
	}{
		{"prompt-warn", []string{`role="status"`}},
		{"calls-table", []string{`aria-labelledby="tabbtn-calls"`}},
		{"set-error", []string{`role="alert"`, `aria-live="assertive"`}},
		{"add-toggle", []string{`aria-expanded="false"`, `aria-controls="addform"`}},
		{"copy", []string{`disabled`}},
		{"endpoint", []string{`translate="no"`}},
		{"key", []string{`translate="no"`}},
	}
	for _, c := range checks {
		tag := tagByID(html, c.id)
		if tag == "" {
			t.Errorf("index.html: нет элемента id=%q", c.id)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(tag, want) {
				t.Errorf("#%s: в теге нет %s: %s", c.id, want, tag)
			}
		}
	}
	if tag := tagByID(html, "copy"); strings.Contains(tag, "aria-label") || strings.Contains(tag, "data-i18n-aria") {
		t.Errorf("#copy не должен нести конфликтующий aria-label: %s", tag)
	}
	if !strings.Contains(html, `id="addform"`) || !strings.Contains(html, `id="tabbtn-calls"`) {
		t.Error("index.html: нет цели aria-controls/aria-labelledby")
	}
	if m := regexp.MustCompile(`<span class="titlebar-name"[^>]*translate="no"`).FindString(html); m == "" {
		t.Error("бренд в titlebar без translate=\"no\"")
	}
	if m := regexp.MustCompile(`<span class="crumb-root"[^>]*translate="no"`).FindString(html); m == "" {
		t.Error("бренд в крошках без translate=\"no\"")
	}
}

// TestFormControlsHaveNames: все input/select имеют name, включая 7 полей Search.
func TestFormControlsHaveNames(t *testing.T) {
	html := uiAuditFile(t, "index.html")
	for _, tag := range regexp.MustCompile(`<(?:input|select)\b[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(tag, `name="`) {
			t.Errorf("поле без name: %s", tag)
		}
	}
	for _, id := range []string{
		"search-emb-endpoint", "search-emb-model", "search-vector-cache",
		"search-rerank-endpoint", "search-rerank-model", "search-rerank-key", "search-idle",
	} {
		if tag := tagByID(html, id); !strings.Contains(tag, `name="`) {
			t.Errorf("#%s без name", id)
		}
	}
}

// TestBySetNoP50: в таблице By set нет пустой колонки p50 (SetRow без P50).
func TestBySetNoP50(t *testing.T) {
	html := uiAuditFile(t, "index.html")
	at := strings.Index(html, `aria-labelledby="s-byset-h"`)
	if at < 0 {
		t.Fatal("index.html: нет таблицы byset")
	}
	rest := html[at:]
	end := strings.Index(rest, "</table>")
	if end < 0 {
		t.Fatal("таблица byset не закрыта")
	}
	table := rest[:end]
	if strings.Contains(table, "stats.thP50") {
		t.Error("в таблице By set остался лишний <th>p50</th>")
	}
	if n := strings.Count(table, "<th "); n != 4 {
		t.Errorf("в таблице By set %d заголовков, ожидалось 4", n)
	}
}

// TestDeadCSSRemoved: мёртвые od-* классы, дубль hidden и --fs-8 удалены.
func TestDeadCSSRemoved(t *testing.T) {
	appCSS := uiAuditFile(t, "app.css")
	win98CSS := uiAuditFile(t, "win98.css")

	for _, dead := range []string{
		".od-stack", ".od-row-top", ".od-cluster", ".od-fixed", ".od-grid",
		".od-field", ".od-cell", ".od-tile", ".od-media", ".od-media-cover",
		".od-clamp-2", ".od-clamp-3", ".od-lines-2", ".od-nowrap", ".od-keep",
		".od-screen", ".od-scroll", ".od-rail", ".od-spacer", ".od-touch",
	} {
		if regexp.MustCompile(regexp.QuoteMeta(dead) + `\b`).MatchString(appCSS) {
			t.Errorf("app.css: мёртвый селектор %s не удалён", dead)
		}
	}
	for _, live := range []string{".od-row", ".od-fill", ".od-stat", ".od-icon", ".od-truncate"} {
		if !strings.Contains(appCSS, live) {
			t.Errorf("app.css: потерян используемый класс %s", live)
		}
	}
	if strings.Contains(appCSS, "--fs-8") || strings.Contains(win98CSS, "--fs-8") {
		t.Error("--fs-8 не удалён")
	}
	if strings.Contains(appCSS, ":root [hidden]:where") {
		t.Error("дублирующее правило hidden не удалено")
	}
	if !strings.Contains(appCSS, `[hidden]:not([hidden="until-found" i])`) {
		t.Error("потеряно правило hidden")
	}
}

// TestWebInterfaceGuidelines: theme-color, text-wrap, touch-action и contrast-more.
func TestWebInterfaceGuidelines(t *testing.T) {
	html := uiAuditFile(t, "index.html")
	appCSS := uiAuditFile(t, "app.css")

	if !regexp.MustCompile(`<meta name="theme-color" content="#[0-9a-fA-F]{3,6}"`).MatchString(html) {
		t.Error("index.html: нет <meta name=\"theme-color\"> с цветом")
	}
	for _, want := range []string{
		"text-wrap: balance", "text-wrap: pretty",
		"touch-action: manipulation", "-webkit-tap-highlight-color: transparent",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("app.css: нет %q", want)
		}
	}
	m := regexp.MustCompile(`(?s)@media \(prefers-contrast: more\)\s*\{(.*?)\n\}`).FindStringSubmatch(appCSS)
	if m == nil || !strings.Contains(m[1], "outline-width: 3px") || !strings.Contains(m[1], "border-width: 2px") {
		t.Errorf("app.css: prefers-contrast:more для всех тем отсутствует или неполный: %v", m)
	}
}
