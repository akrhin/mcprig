package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/stats"
)

func compactJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}

func decodeNumberJSON(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode JSON: %v (%s)", err, raw)
	}
	return v
}

func sameJSON(t *testing.T, a, b any) bool {
	t.Helper()
	return compactJSON(t, a) == compactJSON(t, b)
}

func asInt(t *testing.T, v any) int {
	t.Helper()
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			t.Fatalf("не число: %v", v)
		}
		return int(i)
	}
	t.Fatalf("не целое: %T %v", v, v)
	return 0
}

func metaOf(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent не map: %T", res.StructuredContent)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет _mcprig_truncated: %s", compactJSON(t, root))
	}
	return meta
}

// normalizeTree strips the random dump ref/local_path before comparing
// truncated trees from separate calls.
func normalizeTree(t *testing.T, v any) string {
	t.Helper()
	decoded := decodeNumberJSON(t, []byte(compactJSON(t, v)))
	if m, ok := decoded.(map[string]any); ok {
		if meta, ok := m["_mcprig_truncated"].(map[string]any); ok {
			delete(meta, "ref")
			delete(meta, "local_path")
		}
	}
	raw, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("marshal normalized: %v", err)
	}
	return string(raw)
}

func normalizeTextJSON(t *testing.T, text string) string {
	t.Helper()
	v := decodeNumberJSON(t, []byte(text))
	if m, ok := v.(map[string]any); ok {
		if meta, ok := m["_mcprig_truncated"].(map[string]any); ok {
			delete(meta, "ref")
			delete(meta, "local_path")
		}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal normalized text: %v", err)
	}
	return string(raw)
}

func samwafHost(i int) map[string]any {
	const L = 42
	h := map[string]any{
		"code":    fmt.Sprintf("%08x-1234-4abc-9def-%012x", i+1, i+1000),
		"message": "获取成功",
	}
	for j := range 68 {
		k := fmt.Sprintf("f%02d", j)
		switch j % 5 {
		case 0:
			h[k] = fmt.Sprintf("https://waf.example.invalid/api/v1/sites/host-%02d/rules/%s", i, strings.Repeat("r", L))
		case 1:
			h[k] = fmt.Sprintf("/var/lib/samwaf/data/sites/%02d/%s.json", i, strings.Repeat("p", L))
		case 2:
			h[k] = strings.Repeat("a1b2c3d4", L/8)
		case 3:
			h[k] = "значение-поля-" + strings.Repeat("н", L)
		default:
			h[k] = map[string]any{
				"name":    "rule-" + strings.Repeat("x", L/2),
				"id":      i*100 + j,
				"enabled": true,
				"path":    "/etc/waf/" + strings.Repeat("s", L/2),
			}
		}
	}
	return h
}

// 1. Живой кейс samwaf_host_list: 20 хостов по ~70 полей, pretty JSON в
// content и structuredContent. Целые элементы и значения сохраняются, влезает
// максимальный префикс списка, дамп содержит полный компактный оригинал.
func TestStructuredTruncationSamwafHostList(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	hosts := make([]any, 20)
	for i := range hosts {
		hosts[i] = samwafHost(i)
	}
	structured := map[string]any{
		"data":    map[string]any{"list": hosts, "total": 29},
		"message": "获取成功",
	}
	origCompact := compactJSON(t, structured)
	prettyRaw, err := json.MarshalIndent(structured, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	pretty := string(prettyRaw)
	res := &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: pretty}},
		StructuredContent: structured,
	}
	envelope, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if len(pretty) < 140_000 {
		t.Fatalf("pretty JSON %d байт, ждали ≈140 КБ", len(pretty))
	}
	if len(envelope) < 290_000 {
		t.Fatalf("envelope %d байт, ждали ≥290 КБ", len(envelope))
	}
	if len(origCompact) <= defaultMaxBytes {
		t.Fatalf("компактный structuredContent %d байт не больше 32768", len(origCompact))
	}
	origTree := decodeNumberJSON(t, []byte(origCompact))
	origList := origTree.(map[string]any)["data"].(map[string]any)["list"].([]any)

	out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	// Оригинальный res не мутирован.
	if compactJSON(t, res.StructuredContent) != origCompact || resultText(t, res) != pretty {
		t.Fatal("исходный результат изменён усечением")
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent: %T", out.StructuredContent)
	}
	if _, ok := root["data"]; !ok {
		t.Fatal("потерян ключ data")
	}
	if root["message"] != "获取成功" {
		t.Fatalf("message = %v", root["message"])
	}
	data, ok := root["data"].(map[string]any)
	if !ok {
		t.Fatal("data не map")
	}
	list, ok := data["list"].([]any)
	if !ok || len(list) == 0 {
		t.Fatalf("data.list пуст или не массив: %T %v", data["list"], data["list"])
	}
	k := len(list)
	if k >= len(origList) {
		t.Fatalf("data.list не усечён: %d из %d", k, len(origList))
	}
	if k < 2 {
		t.Fatalf("влезло меньше двух хостов: %d", k)
	}
	// Максимальность: следующий элемент уже не помещается в maxBytes.
	bigger := decodeNumberJSON(t, []byte(compactJSON(t, root))).(map[string]any)
	biggerData := bigger["data"].(map[string]any)
	biggerData["list"] = append(biggerData["list"].([]any), origList[k])
	bigger["_mcprig_truncated"].(map[string]any)["returned_items"] = k + 1
	if len(compactJSON(t, bigger)) <= defaultMaxBytes {
		t.Fatalf("префикс не максимален: с %d элементами %d байт ≤ %d", k+1, len(compactJSON(t, bigger)), defaultMaxBytes)
	}
	for i, elem := range list {
		if !sameJSON(t, elem, origList[i]) {
			t.Fatalf("элемент %d изменён: %s != %s", i, compactJSON(t, elem), compactJSON(t, origList[i]))
		}
		code := elem.(map[string]any)["code"].(string)
		if len(code) != 36 {
			t.Fatalf("code элемента %d длины %d: %q", i, len(code), code)
		}
		if orig := origList[i].(map[string]any)["code"]; code != orig {
			t.Fatalf("code не равен оригиналу: %q != %v", code, orig)
		}
	}
	meta := metaOf(t, out)
	wantKeys := map[string]bool{"original_bytes": true, "returned_items": true, "total_items": true, "ref": true, "local_path": true}
	if len(meta) != len(wantKeys) {
		t.Fatalf("поля метаданных: %v", meta)
	}
	for key := range meta {
		if !wantKeys[key] {
			t.Fatalf("лишнее поле метаданных %q", key)
		}
	}
	if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
		t.Fatalf("original_bytes = %d, ждали %d", got, len(origCompact))
	}
	if got := asInt(t, meta["total_items"]); got != 20 {
		t.Fatalf("total_items = %d, ждали 20", got)
	}
	if got := asInt(t, meta["returned_items"]); got != k {
		t.Fatalf("returned_items = %d, ждали %d", got, k)
	}
	local, _ := meta["local_path"].(string)
	if local == "" {
		t.Fatalf("local_path пуст для stdio: %v", meta)
	}
	info, err := os.Stat(local)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("local_path %q не файл: %v", local, err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("файл дампа %o, ждали 0600", info.Mode().Perm())
		}
	}
	dump, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("дамп: %v", err)
	}
	if string(dump) != origCompact {
		t.Fatalf("дамп %d байт не равен компактному оригиналу %d", len(dump), len(origCompact))
	}
	_, token := ownerParts(t, local)
	if meta["ref"] != local+"?t="+token {
		t.Fatalf("ref = %v, ждали %q", meta["ref"], local+"?t="+token)
	}

	if len(out.Content) != 1 {
		t.Fatalf("Content элементов %d, ждали 1", len(out.Content))
	}
	tc, ok := out.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T", out.Content[0])
	}
	text := tc.Text
	if len(text) > defaultMaxBytes {
		t.Fatalf("Content %d байт при maxBytes %d", len(text), defaultMaxBytes)
	}
	var parsed any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("Content[0].Text не JSON: %v", err)
	}
	if got, want := decodeNumberJSON(t, []byte(text)), decodeNumberJSON(t, []byte(compactJSON(t, out.StructuredContent))); !reflect.DeepEqual(got, want) {
		t.Fatalf("Content[0].Text != StructuredContent")
	}

	// Детерминизм состава: 20 прогонов, различаться могут только случайные
	// ref/local_path (имя и токен новой выгрузки).
	first := normalizeTree(t, out.StructuredContent)
	firstText := normalizeTextJSON(t, text)
	for i := range 20 {
		again, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil {
			t.Fatalf("прогон %d: %v", i, err)
		}
		if got := normalizeTree(t, again.StructuredContent); got != first {
			t.Fatalf("прогон %d: дерево другое:\n%s\n%s", i, got, first)
		}
		if got := normalizeTextJSON(t, again.Content[0].(*mcp.TextContent).Text); got != firstText {
			t.Fatalf("прогон %d: Content[0].Text другой:\n%s\n%s", i, got, firstText)
		}
	}
}

// 2. Ключи map не удаляются; плоский объект и словарь без массивов уходят
// в честный text-only срез; корневой массив не подменяется map: под лимитом
// pass-through, над лимитом text-only с полным массивом в дампе.
func TestStructuredTruncationPreservesMapKeysAndTextFallback(t *testing.T) {
	t.Run("map keys stay", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := map[string]any{}
		for i := range 20 {
			m[fmt.Sprintf("k%02d", i)] = i
		}
		items := make([]any, 600)
		for i := range items {
			items[i] = map[string]any{"id": i, "pad": strings.Repeat("z", 100)}
		}
		m["items"] = items
		res := &mcp.CallToolResult{StructuredContent: m}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 2000)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		for i := range 20 {
			key := fmt.Sprintf("k%02d", i)
			v, ok := root[key]
			if !ok {
				t.Fatalf("ключ %s удалён", key)
			}
			if got := asInt(t, v); got != i {
				t.Fatalf("%s = %d, ждали %d", key, got, i)
			}
		}
		gotItems := root["items"].([]any)
		if len(gotItems) == 0 || len(gotItems) >= 600 {
			t.Fatalf("items длина %d", len(gotItems))
		}
		for i, v := range gotItems {
			if !sameJSON(t, v, items[i]) {
				t.Fatalf("элемент %d изменён", i)
			}
		}
	})

	t.Run("flat object text fallback", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		flat := map[string]any{}
		for i := range 20 {
			flat[fmt.Sprintf("field%02d", i)] = strings.Repeat("v", 3000)
		}
		origCompact := compactJSON(t, flat)
		res := &mcp.CallToolResult{StructuredContent: flat}
		out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("плоский объект не ушёл в text fallback: %T", out.StructuredContent)
		}
		text := resultText(t, out)
		if len(text) > defaultMaxBytes || !utf8.ValidString(text) {
			t.Fatalf("text fallback %d байт при maxBytes %d", len(text), defaultMaxBytes)
		}
		i := strings.Index(text, "\n[обрезано: ")
		if i <= 0 || !strings.HasPrefix(origCompact, text[:i]) {
			t.Fatalf("срез не голова компактного объекта: %q", text)
		}
		dump, err := os.ReadFile(dumpPath(t, text))
		if err != nil || string(dump) != origCompact {
			t.Fatalf("дамп не равен полному компактному объекту: err=%v len=%d", err, len(dump))
		}
		if compactJSON(t, res.StructuredContent) != origCompact {
			t.Fatal("исходный res изменён")
		}
	})

	t.Run("dictionary 500 keys text fallback", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		hosts := map[string]any{}
		for i := range 500 {
			hosts[fmt.Sprintf("host-%03d", i)] = map[string]any{
				"ip":  fmt.Sprintf("10.0.%d.%d", i/256, i%256),
				"pad": strings.Repeat("v", 480),
			}
		}
		dict := map[string]any{"data": hosts}
		origCompact := compactJSON(t, dict)
		if len(origCompact) < 200_000 {
			t.Fatalf("словарь %d байт, ждали ~250 КБ", len(origCompact))
		}
		out, err := (&Manager{}).truncateResult(context.Background(), &mcp.CallToolResult{StructuredContent: dict}, defaultMaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("словарь без массивов не ушёл в text fallback: %T", out.StructuredContent)
		}
		text := resultText(t, out)
		if len(text) > defaultMaxBytes {
			t.Fatalf("ответ %d байт при maxBytes %d", len(text), defaultMaxBytes)
		}
		i := strings.Index(text, "\n[обрезано: ")
		if i <= 0 || !strings.HasPrefix(origCompact, text[:i]) {
			t.Fatalf("срез не голова компактного словаря: %q", text)
		}
		dump, err := os.ReadFile(dumpPath(t, text))
		if err != nil {
			t.Fatalf("дамп словаря: %v", err)
		}
		if string(dump) != origCompact {
			t.Fatalf("дамп словаря не равен полному компактному оригиналу: %d != %d", len(dump), len(origCompact))
		}
		var decoded map[string]any
		if err := json.Unmarshal(dump, &decoded); err != nil {
			t.Fatalf("дамп словаря не JSON: %v", err)
		}
		gotHosts, ok := decoded["data"].(map[string]any)
		if !ok || len(gotHosts) != 500 {
			t.Fatalf("в дампе %d ключей, ждали 500", len(gotHosts))
		}
		if _, ok := gotHosts["host-499"]; !ok {
			t.Fatal("в дампе потерян host-499")
		}
	})

	t.Run("top-level array under limit pass-through", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		arr := []any{"a", "b", "c"}
		res := &mcp.CallToolResult{StructuredContent: arr}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 1000)
		if err != nil || out != res {
			t.Fatalf("массив под лимитом изменён: out=%+v err=%v", out, err)
		}
		if got, ok := out.StructuredContent.([]any); !ok || len(got) != 3 {
			t.Fatalf("тип массива подменён: %T", out.StructuredContent)
		}
	})

	t.Run("top-level array over limit text fallback", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		arr := make([]any, 300)
		for i := range arr {
			arr[i] = map[string]any{"id": i, "pad": strings.Repeat("z", 200)}
		}
		origCompact := compactJSON(t, arr)
		res := &mcp.CallToolResult{StructuredContent: arr}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("корневой массив обёрнут/подменён: %T", out.StructuredContent)
		}
		text := resultText(t, out)
		if len(text) > 2000 || !utf8.ValidString(text) {
			t.Fatalf("text fallback %d байт", len(text))
		}
		i := strings.Index(text, "\n[обрезано: ")
		if i <= 0 || !strings.HasPrefix(origCompact, text[:i]) {
			t.Fatalf("срез не голова компактного массива: %q", text)
		}
		dump, err := os.ReadFile(dumpPath(t, text))
		if err != nil || string(dump) != origCompact {
			t.Fatalf("дамп массива: err=%v len=%d", err, len(dump))
		}
	})
}

// 3. Строки (UUID, URL, пути, хеши до 500 символов) не режутся и не меняются.
func TestStructuredTruncationKeepsStringsIntact(t *testing.T) {
	dumpDir(t, t.TempDir())
	const longStr = "x"
	uuid := fmt.Sprintf("%08x-1234-4abc-9def-%012x", 7, 99)
	url := "https://example.invalid/" + strings.Repeat("u", 450)
	path := "/very/long/" + strings.Repeat("p", 450)
	hash := strings.Repeat("deadbeef", 60)
	message := strings.Repeat("m", 500)
	items := make([]any, 30)
	for i := range items {
		items[i] = map[string]any{
			"id":     i,
			"code":   fmt.Sprintf("%08x-1234-4abc-9def-%012x", i+1, i+100),
			"url":    url,
			"path":   path,
			"hash":   hash,
			"note":   strings.Repeat(longStr, 400),
			"nested": map[string]any{"uuid": uuid, "message": message},
		}
	}
	structured := map[string]any{
		"uuid":    uuid,
		"url":     url,
		"path":    path,
		"hash":    hash,
		"message": message,
		"data":    map[string]any{"list": items},
	}
	res := &mcp.CallToolResult{StructuredContent: structured}
	out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	root := out.StructuredContent.(map[string]any)
	for _, k := range []string{"uuid", "url", "path", "hash", "message"} {
		if root[k] != structured[k] {
			t.Fatalf("значение %s изменено: %d символов", k, len(root[k].(string)))
		}
	}
	list := root["data"].(map[string]any)["list"].([]any)
	if len(list) == 0 || len(list) >= len(items) {
		t.Fatalf("list длина %d", len(list))
	}
	for i, elem := range list {
		if !sameJSON(t, elem, items[i]) {
			t.Fatalf("элемент %d изменён (строки порезаны?)", i)
		}
		if code := elem.(map[string]any)["code"].(string); len(code) != 36 {
			t.Fatalf("code длины %d", len(code))
		}
		if got := elem.(map[string]any)["note"].(string); len(got) != 400 {
			t.Fatalf("note длины %d", len(got))
		}
	}
	if list := root["data"].(map[string]any)["list"].([]any); len(list) == 0 {
		t.Fatal("список пуст")
	}
}

// 4. Вложенные и пустые массивы: порядок, префиксы, счётчики всех массивов.
func TestStructuredTruncationNestedAndEmptyArrays(t *testing.T) {
	dumpDir(t, t.TempDir())
	makeItems := func(prefix string) []any {
		items := make([]any, 10)
		for i := range items {
			items[i] = fmt.Sprintf("%s-%02d-%s", prefix, i, strings.Repeat("z", 100))
		}
		return items
	}
	structured := map[string]any{
		"data": map[string]any{
			"groups": []any{
				map[string]any{"name": "g1", "items": makeItems("a")},
				map[string]any{"name": "g2", "items": makeItems("b")},
			},
			"tags": []any{},
		},
		"message": "ok",
	}
	res := &mcp.CallToolResult{StructuredContent: structured}
	const maxBytes = 1200
	out, err := (&Manager{}).truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(t, out)
	if len(text) > maxBytes {
		t.Fatalf("ответ %d байт при maxBytes %d", len(text), maxBytes)
	}
	root := out.StructuredContent.(map[string]any)
	if root["message"] != "ok" {
		t.Fatalf("message = %v", root["message"])
	}
	data := root["data"].(map[string]any)
	tags, ok := data["tags"].([]any)
	if !ok || len(tags) != 0 {
		t.Fatalf("tags = %#v, ждали []", data["tags"])
	}
	groups, ok := data["groups"].([]any)
	if !ok || len(groups) == 0 || len(groups) > 2 {
		t.Fatalf("groups = %#v", data["groups"])
	}
	origGroups := structured["data"].(map[string]any)["groups"].([]any)
	keptItems := 0
	for gi, g := range groups {
		gm := g.(map[string]any)
		om := origGroups[gi].(map[string]any)
		if gm["name"] != om["name"] {
			t.Fatalf("порядок групп нарушен: %v != %v", gm["name"], om["name"])
		}
		items := gm["items"].([]any)
		origItems := om["items"].([]any)
		if len(items) > len(origItems) {
			t.Fatalf("группа %d: items %d > %d", gi, len(items), len(origItems))
		}
		keptItems += len(items)
		for i, it := range items {
			if it != origItems[i] {
				t.Fatalf("группа %d items[%d] изменён", gi, i)
			}
		}
	}
	meta := metaOf(t, out)
	if got, want := asInt(t, meta["total_items"]), len(origGroups)+20; got != want {
		t.Fatalf("total_items = %d, ждали %d", got, want)
	}
	if got, want := asInt(t, meta["returned_items"]), len(groups)+keptItems; got != want {
		t.Fatalf("returned_items = %d, ждали %d", got, want)
	}
	if got := decodeNumberJSON(t, []byte(text)); !reflect.DeepEqual(got, decodeNumberJSON(t, []byte(compactJSON(t, out.StructuredContent)))) {
		t.Fatal("Content не равен StructuredContent")
	}
	// Детерминизм (без случайных ref/local_path).
	again, err := (&Manager{}).truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if normalizeTree(t, again.StructuredContent) != normalizeTree(t, out.StructuredContent) {
		t.Fatal("вложенное усечение недетерминировано")
	}
}

// 5. Лимит меньше одного элемента, мизерный лимит и огромный не-массивный
// элемент: скелет с ключами сохраняется, если влезает; иначе — text-only.
func TestStructuredTruncationTinyLimits(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	items := make([]any, 20)
	for i := range items {
		items[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 600))
	}
	structured := map[string]any{
		"data":    map[string]any{"list": items, "total": 29},
		"message": "获取成功",
	}
	origCompact := compactJSON(t, structured)
	res := &mcp.CallToolResult{StructuredContent: structured}
	remote := stats.WithClientAddr(context.Background(), "203.0.113.5")

	// Удалённый клиент без URL: метаданные фиксированной формы без пути, можно
	// точно посчитать длину скелета.
	skeleton := map[string]any{
		"data":    map[string]any{"list": []any{}, "total": 29},
		"message": "获取成功",
		"_mcprig_truncated": map[string]any{
			"original_bytes": len(origCompact),
			"returned_items": 0,
			"total_items":    20,
			"ref":            "",
		},
	}
	limit := len(compactJSON(t, skeleton)) + 200 // скелет влезает, один элемент (~610) нет
	out, err := (&Manager{}).truncateResult(remote, res, limit)
	if err != nil {
		t.Fatal(err)
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("скелет потерян: %T", out.StructuredContent)
	}
	data, ok := root["data"].(map[string]any)
	if !ok {
		t.Fatalf("скелет потерял data: %s", compactJSON(t, root))
	}
	if root["message"] != "获取成功" {
		t.Fatalf("message = %v", root["message"])
	}
	list, ok := data["list"].([]any)
	if !ok || len(list) != 0 {
		t.Fatalf("data.list = %#v, ждали []", data["list"])
	}
	meta := metaOf(t, out)
	if asInt(t, meta["returned_items"]) != 0 || asInt(t, meta["total_items"]) != 20 {
		t.Fatalf("счётчики: %v", meta)
	}
	if _, exists := meta["local_path"]; exists {
		t.Fatalf("удалённый клиент получил local_path: %v", meta)
	}
	text := resultText(t, out)
	if len(text) > limit {
		t.Fatalf("ответ %d байт при maxBytes %d", len(text), limit)
	}
	if !json.Valid([]byte(text)) || !sameJSON(t, decodeNumberJSON(t, []byte(text)), out.StructuredContent) {
		t.Fatal("ответ не валидный JSON / не равен StructuredContent")
	}
	datafile := findDumpFile(t, dir)
	dump, err := os.ReadFile(datafile)
	if err != nil || string(dump) != origCompact {
		t.Fatalf("дамп не полный: err=%v len=%d", err, len(dump))
	}

	// Мизерный лимит: маркер(0), StructuredContent nil, валидный UTF-8; может
	// превышать cap; полный дамп на месте, оригинал не испорчен.
	out, err = (&Manager{}).truncateResult(remote, res, 32)
	if err != nil {
		t.Fatal(err)
	}
	if out.StructuredContent != nil {
		t.Fatalf("мизерный лимит дал структуру: %T", out.StructuredContent)
	}
	text = resultText(t, out)
	if !utf8.ValidString(text) || !strings.HasPrefix(text, "\n[обрезано: 0 из ") || !strings.HasSuffix(text, "]") {
		t.Fatalf("мизерный лимит: %q", text)
	}
	if compactJSON(t, res.StructuredContent) != origCompact {
		t.Fatal("исходный structuredContent испорчен")
	}

	// Огромный элемент в массиве: скелет с data/list/meta влезает — ключ list
	// остаётся пустым массивом, а не исчезает.
	t.Run("huge element keeps keys with empty array", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		huge := map[string]any{"data": map[string]any{"list": []any{strings.Repeat("z", 40000)}}}
		hugeCompact := compactJSON(t, huge)
		out, err := (&Manager{}).truncateResult(context.Background(), &mcp.CallToolResult{StructuredContent: huge}, defaultMaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("огромный элемент не дал структуру: %T", out.StructuredContent)
		}
		data, ok := root["data"].(map[string]any)
		if !ok {
			t.Fatalf("потерян data: %s", compactJSON(t, root))
		}
		list, exists := data["list"]
		if !exists {
			t.Fatalf("ключ list исчез: %s", compactJSON(t, root))
		}
		arr, ok := list.([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("data.list = %#v, ждали []", list)
		}
		meta := metaOf(t, out)
		if asInt(t, meta["returned_items"]) != 0 || asInt(t, meta["total_items"]) != 1 {
			t.Fatalf("счётчики: %v", meta)
		}
		text := resultText(t, out)
		if len(text) > defaultMaxBytes || !json.Valid([]byte(text)) {
			t.Fatalf("ответ %d байт, валидный JSON=%v", len(text), json.Valid([]byte(text)))
		}
		if !sameJSON(t, decodeNumberJSON(t, []byte(text)), out.StructuredContent) {
			t.Fatal("Content не равен StructuredContent")
		}
		dump, err := os.ReadFile(meta["local_path"].(string))
		if err != nil || string(dump) != hugeCompact {
			t.Fatalf("дамп не полный: err=%v len=%d", err, len(dump))
		}
	})
}

func findDumpFile(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".txt") {
			return filepath.Join(dir, e.Name())
		}
	}
	t.Fatalf("в %s нет .txt выгрузки", dir)
	return ""
}

// 6. Text-only: UTF-8 руны, граница слова, маркер в пределах лимита.
func TestTextOnlyTruncationUTF8AndMarker(t *testing.T) {
	full := strings.Repeat("获取成功 😀 ", 200)
	markerRe := regexp.MustCompile(`(?s)^(.*?)\n\[обрезано: (\d+) из (\d+) байт, полный ответ — (.+)\]$`)
	limits := []int{1000, 999, 998, 997, 500, 64, 16}
	for _, maxBytes := range limits {
		t.Run(fmt.Sprintf("max=%d", maxBytes), func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			res := &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: full}},
			}
			out, err := (&Manager{}).truncateResult(context.Background(), res, maxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			if out.StructuredContent != nil {
				t.Fatal("text-only получил StructuredContent")
			}
			if !out.IsError {
				t.Fatal("потерян IsError")
			}
			if len(out.Content) != 1 {
				t.Fatalf("Content элементов %d", len(out.Content))
			}
			text := out.Content[0].(*mcp.TextContent).Text
			if !utf8.ValidString(text) {
				t.Fatalf("невалидный UTF-8: %q", text)
			}
			m := markerRe.FindStringSubmatch(text)
			if m == nil {
				t.Fatalf("маркер не найден: %q", text)
			}
			head, markerRef := m[1], m[4]
			cut, total := asInt(t, json.Number(m[2])), asInt(t, json.Number(m[3]))
			if cut != len(head) {
				t.Fatalf("X=%d, голова %d байт", cut, len(head))
			}
			if total != len(full) {
				t.Fatalf("Y=%d, полный %d байт", total, len(full))
			}
			if !strings.HasPrefix(full, head) {
				t.Fatalf("голова не начало полного ответа")
			}
			if len(text) > maxBytes && cut != 0 {
				t.Fatalf("ответ %d байт при maxBytes %d (X=%d)", len(text), maxBytes, cut)
			}
			if maxBytes >= 500 && cut == 0 {
				t.Fatalf("X=0 при обычном лимите %d: маркер %d байт", maxBytes, len(text))
			}
			if maxBytes <= 64 && cut != 0 {
				t.Fatalf("X=%d при микро-лимите %d", cut, maxBytes)
			}
			if !strings.HasPrefix(markerRef, dir) || !strings.Contains(markerRef, "?t=") {
				t.Fatalf("локальный ref без пути/токена: %q", markerRef)
			}
			path := dumpPath(t, text)
			data, err := os.ReadFile(path)
			if err != nil || string(data) != full {
				t.Fatalf("полный ответ в дампе: err=%v len=%d", err, len(data))
			}
		})
	}

	t.Run("marker alone may exceed tiny cap", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 16)
		if err != nil {
			t.Fatal(err)
		}
		text := out.Content[0].(*mcp.TextContent).Text
		if !strings.HasPrefix(text, "\n[обрезано: 0 из ") {
			t.Fatalf("ждали только маркер с X=0: %q", text)
		}
		if !utf8.ValidString(text) {
			t.Fatal("маркер не UTF-8")
		}
	})

	t.Run("head fills budget lower bound", func(t *testing.T) {
		fullLong := strings.Repeat("获取成功 😀 ", 500)
		for _, maxBytes := range []int{500, 1024, 4096} {
			dir := t.TempDir()
			dumpDir(t, dir)
			res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fullLong}}}
			out, err := (&Manager{}).truncateResult(context.Background(), res, maxBytes)
			if err != nil {
				t.Fatalf("max=%d: %v", maxBytes, err)
			}
			text := out.Content[0].(*mcp.TextContent).Text
			if len(text) > maxBytes || !utf8.ValidString(text) {
				t.Fatalf("max=%d: len=%d invalid", maxBytes, len(text))
			}
			i := strings.Index(text, "\n[обрезано: ")
			if i <= 0 || !strings.HasSuffix(text, "]") {
				t.Fatalf("max=%d: маркер: %q", maxBytes, text)
			}
			head, marker := text[:i], text[i:]
			lower := maxBytes - len(marker) - 32*utf8.UTFMax
			check := func(h string) bool { return len(h) >= lower }
			if !check(head) {
				t.Fatalf("max=%d: голова %d байт, ждали >= %d (marker %d)", maxBytes, len(head), lower, len(marker))
			}
			if check(head[:min(1, len(head))]) {
				t.Fatalf("max=%d: мутация head[:1] не нарушает нижнюю границу %d", maxBytes, lower)
			}
			if maxBytes == 4096 && len(head) < maxBytes*3/4 {
				t.Fatalf("голова %d байт меньше 75%% от 4096", len(head))
			}
			if dump, err := os.ReadFile(findDumpFile(t, dir)); err != nil || string(dump) != fullLong {
				t.Fatalf("max=%d: дамп не полный: err=%v", maxBytes, err)
			}
		}
	})

	t.Run("word boundary", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		words := strings.Repeat("alpha beta gamma delta ", 100)
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: words}}}
		const maxBytes = 1000
		out, err := (&Manager{}).truncateResult(context.Background(), res, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		text := out.Content[0].(*mcp.TextContent).Text
		i := strings.Index(text, "\n[обрезано: ")
		if i <= 0 || len(text) > maxBytes {
			t.Fatalf("маркер/лимит: i=%d len=%d", i, len(text))
		}
		head := text[:i]
		if !strings.HasPrefix(words, head) {
			t.Fatal("голова не префикс")
		}
		last, _ := utf8.DecodeLastRuneInString(head)
		if !unicode.IsSpace(last) {
			t.Fatalf("срез посреди слова: %q", head[len(head)-20:])
		}
	})

	t.Run("under limit untouched", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "короткий ответ: 42"}}}
		out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		if out != res {
			t.Fatal("ответ под лимитом не вернулся как есть")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("под лимитом созданы файлы: %v %v", entries, err)
		}
	})

	t.Run("empty result", func(t *testing.T) {
		res := &mcp.CallToolResult{}
		out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil || out != res {
			t.Fatalf("пустой результат: out=%+v err=%v", out, err)
		}
	})

	t.Run("multiple text items under limit untouched", func(t *testing.T) {
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "aaa"},
			&mcp.TextContent{Text: "bbb"},
		}}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 7)
		if err != nil || out != res {
			t.Fatalf("мультитекст под лимитом: out=%+v err=%v", out, err)
		}
	})
}

// 7. truncateValue согласован с truncateResult: структура с _mcprig_truncated,
// текст с маркером, под лимитом — как есть.
func TestTruncateValueMatchesResultShape(t *testing.T) {
	dumpDir(t, t.TempDir())
	items := make([]any, 30)
	for i := range items {
		items[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 200))
	}
	structured := map[string]any{"data": map[string]any{"list": items}, "message": "ok"}
	m := &Manager{}
	ctx := context.Background()

	over, err := m.truncateValue(ctx, &mcp.CallToolResult{StructuredContent: structured}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	overMap, ok := over.(map[string]any)
	if !ok {
		t.Fatalf("structured over limit: %T", over)
	}
	cut, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if normalizeTree(t, overMap) != normalizeTree(t, cut.StructuredContent) {
		t.Fatal("truncateValue != truncateResult.StructuredContent")
	}
	if _, ok := overMap["_mcprig_truncated"]; !ok {
		t.Fatal("нет _mcprig_truncated в truncateValue")
	}

	small := map[string]any{"data": map[string]any{"ok": true}}
	under, err := m.truncateValue(ctx, &mcp.CallToolResult{StructuredContent: small}, 100000)
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSON(t, under, small) {
		t.Fatalf("structured под лимитом изменён: %s", compactJSON(t, under))
	}

	textOver, err := m.truncateValue(ctx, &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 5000)}},
	}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := textOver.(string)
	if !ok || len(s) > 1000 || !strings.Contains(s, "[обрезано: ") || !strings.HasSuffix(s, "]") {
		t.Fatalf("text over limit: %T %d", textOver, len(s))
	}
	if _, err := os.ReadFile(dumpPath(t, s)); err != nil {
		t.Fatalf("дамп text-only: %v", err)
	}

	textUnder, err := m.truncateValue(ctx, &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "малый ответ"}},
	}, 1000)
	if err != nil || textUnder != "малый ответ" {
		t.Fatalf("text under limit: %#v err=%v", textUnder, err)
	}

	// Structured text-fallback (B3): cut.StructuredContent == nil и один
	// TextContent — truncateValue отдаёт строку с маркером, как и на проводе.
	fallbackStructured := map[string]any{"items": strings.Repeat("z", 40000)}
	fallbackCut, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: fallbackStructured}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if fallbackCut.StructuredContent != nil {
		t.Fatalf("ждали text fallback, StructuredContent=%T", fallbackCut.StructuredContent)
	}
	fallbackVal, err := m.truncateValue(ctx, &mcp.CallToolResult{StructuredContent: fallbackStructured}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	fs, ok := fallbackVal.(string)
	if !ok || !strings.Contains(fs, "[обрезано: ") || !strings.HasSuffix(fs, "]") {
		t.Fatalf("structured text-fallback в truncateValue: %T %v", fallbackVal, fallbackVal)
	}
	if data, err := os.ReadFile(dumpPath(t, fs)); err != nil || string(data) != compactJSON(t, fallbackStructured) {
		t.Fatalf("дамп structured text-fallback: err=%v", err)
	}

	// Ошибка записи спила после успешного апстрима: truncateValue возвращает
	// доступное превью с маркером (не ошибку), дамп не остаётся.
	dir := t.TempDir()
	dumpDir(t, dir)
	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	writes := 0
	spillWrite = func(f *os.File, p []byte) (int, error) {
		writes++
		if writes > 1 {
			return 0, fmt.Errorf("write boom")
		}
		return orig(f, p)
	}
	src := textResult(defaultMaxBytes + 100)
	before := resultText(t, src)
	val, err := m.truncateValue(ctx, src, defaultMaxBytes)
	if err != nil {
		t.Fatalf("ошибка записи стала ошибкой вызова: %v", err)
	}
	preview, ok := val.(string)
	if !ok || len(preview) > defaultMaxBytes || !strings.Contains(preview, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
		t.Fatalf("ошибка записи: val=%#v, ждали превью с маркером", val)
	}
	if resultText(t, src) != before {
		t.Fatal("исходный текст изменён при ошибке записи")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("после ошибки записи остались файлы: %v %v", entries, err)
	}
}

// 8. Локальный vs удалённый клиент (P2-10): путь спила только локальным, URL
// последним перед скобкой для deploy-matrix.
func TestToolOutMarkerLocalVsRemote(t *testing.T) {
	const base = "http://127.0.0.1:9220"
	items := make([]any, 20)
	for i := range items {
		items[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 120))
	}
	structured := map[string]any{"data": map[string]any{"list": items}, "message": "ok"}
	full := strings.Repeat("x", 5000)
	urlRe := regexp.MustCompile(`полный ответ — (http\S+)\]$`)
	localMarkerRe := regexp.MustCompile(`(?s)локальный файл — (.+?), полный ответ — (http\S+)\]$`)

	for _, addr := range []string{"127.0.0.1", "::1"} {
		t.Run("local loopback "+addr, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			m := toolOutManager(base, "main")
			ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), addr)

			out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
			if err != nil {
				t.Fatal(err)
			}
			meta := metaOf(t, out)
			local, _ := meta["local_path"].(string)
			if local == "" {
				t.Fatalf("локальный клиент без local_path: %v", meta)
			}
			if _, err := os.Stat(local); err != nil {
				t.Fatalf("local_path не существует: %v", err)
			}
			rel, err := filepath.Rel(dir, local)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
				t.Fatalf("local_path %q вне каталога %q", local, dir)
			}
			ref, _ := meta["ref"].(string)
			if !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(ref) {
				t.Fatalf("ref = %q", ref)
			}

			out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
			if err != nil {
				t.Fatal(err)
			}
			text := resultText(t, out)
			if len(text) > 1000 || !utf8.ValidString(text) {
				t.Fatalf("text len=%d", len(text))
			}
			mm := localMarkerRe.FindStringSubmatch(text)
			if mm == nil {
				t.Fatalf("локальный маркер без пути/URL: %q", text)
			}
			if _, err := os.Stat(mm[1]); err != nil {
				t.Fatalf("локальный файл из маркера не существует: %q (%v)", mm[1], err)
			}
			if !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(mm[2]) {
				t.Fatalf("URL маркера = %q", mm[2])
			}
		})
	}

	t.Run("remote with URL", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := toolOutManager(base, "main")
		ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		if _, exists := meta["local_path"]; exists {
			t.Fatalf("удалённый клиент получил local_path: %v", meta)
		}
		ref, _ := meta["ref"].(string)
		if !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(ref) {
			t.Fatalf("ref = %q", ref)
		}
		sText := resultText(t, out)
		if strings.Contains(sText, dir) || strings.Contains(sText, "/home/") || strings.Contains(sText, "/tmp/") {
			t.Fatalf("в JSON удалённого клиента путь на диске: %s", sText)
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if len(text) > 1000 {
			t.Fatalf("ответ %d байт", len(text))
		}
		if strings.Contains(text, dir) || strings.Contains(text, "/home/") || strings.Contains(text, "/tmp/") ||
			strings.Contains(text, "локальный файл — ") {
			t.Fatalf("в маркере удалённого клиента путь: %q", text)
		}
		match := urlRe.FindStringSubmatch(text)
		if match == nil || !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(match[1]) {
			t.Fatalf("маркер удалённого клиента: %q", text)
		}
	})

	t.Run("stdio default", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := &Manager{}
		ctx := stats.WithRequestHost(context.Background(), "192.0.2.10:9220")

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		local, _ := meta["local_path"].(string)
		if local == "" {
			t.Fatal("stdio без local_path")
		}
		if _, err := os.Stat(local); err != nil {
			t.Fatalf("local_path: %v", err)
		}
		_, token := ownerParts(t, local)
		if meta["ref"] != local+"?t="+token {
			t.Fatalf("stdio ref = %v, ждали %q", meta["ref"], local+"?t="+token)
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if len(text) > 1000 || strings.Contains(text, "/tool-out/") {
			t.Fatalf("stdio маркер: %q", text)
		}
		ref := dumpPath(t, text)
		if !strings.HasPrefix(ref, dir) {
			t.Fatalf("stdio путь %q вне %q", ref, dir)
		}
		token2 := ownerPartsFile(t, ref)
		if !strings.Contains(text, "полный ответ — "+ref+"?t="+token2+"]") {
			t.Fatalf("stdio маркер без path?t=token: %q", text)
		}
	})

	t.Run("local HTTP without ToolOutURL", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := &Manager{}
		ctx := stats.WithClientAddr(context.Background(), "127.0.0.1")

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		local, _ := meta["local_path"].(string)
		if local == "" {
			t.Fatal("локальный HTTP без local_path")
		}
		if !strings.HasPrefix(meta["ref"].(string), local+"?t=") {
			t.Fatalf("ref без ToolOutURL = %v", meta["ref"])
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if !strings.Contains(text, "полный ответ — ") || strings.Contains(text, "локальный файл — ") {
			t.Fatalf("локальный не-URL маркер: %q", text)
		}
		if _, err := os.ReadFile(dumpPath(t, text)); err != nil {
			t.Fatalf("дамп: %v", err)
		}
	})

	t.Run("remote without ToolOutURL", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := &Manager{}
		// Host 127.0.0.1 не делает удалённого клиента локальным.
		ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		if _, exists := meta["local_path"]; exists {
			t.Fatalf("local_path удалённому: %v", meta)
		}
		if ref, ok := meta["ref"].(string); !ok || ref != "" {
			t.Fatalf("ref удалённого без URL = %v, ждали пустую строку", meta["ref"])
		}
		sText := resultText(t, out)
		if strings.Contains(sText, dir) || strings.Contains(sText, "/tmp/") || strings.Contains(sText, "/home/") {
			t.Fatalf("путь в JSON удалённого: %s", sText)
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if len(text) > 1000 {
			t.Fatalf("ответ %d байт", len(text))
		}
		if !strings.Contains(text, "полный ответ недоступен удалённому клиенту]") {
			t.Fatalf("маркер удалённого без URL: %q", text)
		}
		if strings.Contains(text, dir) || strings.Contains(text, "/tmp/") || strings.Contains(text, "/home/") ||
			strings.Contains(text, "полный ответ — ") {
			t.Fatalf("удалённый без URL раскрыл путь: %q", text)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) == 0 {
			t.Fatalf("выгрузка не создана: %v (%d)", err, len(entries))
		}
	})
}

// ownerPartsFile читает токен из .owner по пути дампа.
func ownerPartsFile(t *testing.T, path string) string {
	t.Helper()
	_, token := ownerParts(t, path)
	return token
}

// 9. IsError/Meta переносятся, копия Meta не мутирует оригинал, ошибка записи
// не портит строки, raw fallback для не-текстового Content, неподдерживаемый
// structuredContent не паникует.
func TestTruncationMetadataErrorsAndRawFallback(t *testing.T) {
	t.Run("structured IsError and Meta", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		items := make([]any, 20)
		for i := range items {
			items[i] = strings.Repeat("z", 200)
		}
		res := &mcp.CallToolResult{
			IsError:           true,
			Meta:              mcp.Meta{"trace": "abc"},
			StructuredContent: map[string]any{"items": items},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if !out.IsError || out.Meta["trace"] != "abc" {
			t.Fatalf("IsError/Meta: %+v", out)
		}
		if len(out.Content) != 1 {
			t.Fatalf("Content len=%d", len(out.Content))
		}
		out.Meta["trace"] = "changed"
		if res.Meta["trace"] != "abc" {
			t.Fatal("Meta оригинала мутирована")
		}
	})

	t.Run("text IsError and Meta", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		res := &mcp.CallToolResult{
			IsError: true,
			Meta:    mcp.Meta{"trace": "xyz"},
			Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 5000)}},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if !out.IsError || out.Meta["trace"] != "xyz" || len(out.Content) != 1 {
			t.Fatalf("IsError/Meta text: %+v", out)
		}
	})

	t.Run("write error leaves input text intact", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		orig := spillWrite
		t.Cleanup(func() { spillWrite = orig })
		writes := 0
		spillWrite = func(f *os.File, p []byte) (int, error) {
			writes++
			if writes > 1 {
				return 0, fmt.Errorf("write boom")
			}
			return orig(f, p)
		}
		res := textResult(defaultMaxBytes + 100)
		before := resultText(t, res)
		out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil {
			t.Fatalf("ошибка записи проглочена в err: %v", err)
		}
		if out == nil || !strings.Contains(resultText(t, out), "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
			t.Fatalf("ошибка записи не дала graceful-маркер: %#v", out)
		}
		if resultText(t, res) != before {
			t.Fatal("текст исходного результата изменён при ошибке записи")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("после ошибки записи остались файлы: %v %v", entries, err)
		}
	})

	t.Run("raw non-text content fallback", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{MIMEType: "image/png", Data: bytes.Repeat([]byte("q"), 50000)},
		}}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out.StructuredContent != nil || len(out.Content) != 1 {
			t.Fatalf("raw fallback: %+v", out)
		}
		text := out.Content[0].(*mcp.TextContent).Text
		if !utf8.ValidString(text) || len(text) > 1000 || !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("raw fallback text: len=%d %q", len(text), text)
		}
		data, err := os.ReadFile(dumpPath(t, text))
		if err != nil || len(data) <= 50000 {
			t.Fatalf("raw dump: err=%v len=%d", err, len(data))
		}
	})

	t.Run("unsupported structured content errors cleanly", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		res := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: "x"}},
			StructuredContent: map[string]any{"bad": make(chan int)},
		}
		if _, err := (&Manager{}).truncateResult(context.Background(), res, 10); err == nil {
			t.Fatal("несериализуемый structuredContent проглочен")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("после ошибки остались файлы: %v %v", entries, err)
		}
	})
}

// 1b. Метрика maxBytes учитывает и компактный structuredContent, и исходный
// Content. Если компактный structuredContent влезает, но текст Content — нет,
// режется ТОЛЬКО текст: StructuredContent остаётся исходным, без заголовка.
func TestStructuredContentMetricIncludesContent(t *testing.T) {
	cases := []struct {
		name       string
		structured map[string]any
		text       string
		maxBytes   int
		wantCut    bool
	}{
		{"huge content tiny structure", map[string]any{"ok": true}, strings.Repeat("x", 50000), 1024, true},
		{"structure arrays kept when fit with metadata", map[string]any{"items": []any{1, 2, 3}}, strings.Repeat("x", 5000), 1024, true},
		{"both fit pass-through", map[string]any{"ok": true}, "short", 1024, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			res := &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: tc.text}},
				StructuredContent: tc.structured,
			}
			origCompact := compactJSON(t, tc.structured)
			out, err := (&Manager{}).truncateResult(context.Background(), res, tc.maxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			if !tc.wantCut {
				if out != res {
					t.Fatal("pass-through обязан вернуть тот же результат")
				}
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Fatalf("pass-through создал файлы: %v %v", entries, err)
				}
				return
			}
			if out == res {
				t.Fatal("ответ обязан быть усечён")
			}
			root, ok := out.StructuredContent.(map[string]any)
			if !ok {
				t.Fatalf("StructuredContent: %T", out.StructuredContent)
			}
			if _, exists := root["_mcprig_truncated"]; exists {
				t.Fatalf("чистый structuredContent получил заголовок: %s", compactJSON(t, root))
			}
			if compactJSON(t, out.StructuredContent) != origCompact {
				t.Fatalf("StructuredContent изменён: %s != %s", compactJSON(t, out.StructuredContent), origCompact)
			}
			if len(out.Content) != 1 {
				t.Fatalf("Content элементов %d", len(out.Content))
			}
			text := resultText(t, out)
			if len(text) > tc.maxBytes || !utf8.ValidString(text) {
				t.Fatalf("Content %d байт при maxBytes %d", len(text), tc.maxBytes)
			}
			i := strings.Index(text, "\n[обрезано: ")
			if i <= 0 || !strings.HasPrefix(tc.text, text[:i]) {
				t.Fatalf("текст не голова исходного лога: %q", text[:min(len(text), 200)])
			}
			if text[:i] == compactJSON(t, tc.structured) {
				t.Fatal("Content подменён JSON структуры вместо текста лога")
			}
			if compactJSON(t, res.StructuredContent) != origCompact || resultText(t, res) != tc.text {
				t.Fatal("исходный res мутирован")
			}
			dump, err := os.ReadFile(dumpPath(t, text))
			if err != nil || string(dump) != tc.text {
				t.Fatalf("дамп не равен полному тексту лога: err=%v len=%d", err, len(dump))
			}
		})
	}

	t.Run("multi-block separator at maxBytes boundary", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		blocks := []string{strings.Repeat("x", 150), strings.Repeat("y", 149)}
		full := blocks[0] + "\n" + blocks[1] // 300 байт с разделителем
		res := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: blocks[0]}, &mcp.TextContent{Text: blocks[1]}},
			StructuredContent: map[string]any{"ok": true},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), res, len(full))
		if err != nil || out != res {
			t.Fatalf("ровно на границе (сумма + разделитель) не pass-through: out=%+v err=%v", out, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("на границе создались файлы: %v %v", entries, err)
		}
		out, err = (&Manager{}).truncateResult(context.Background(), res, len(full)-1)
		if err != nil {
			t.Fatal(err)
		}
		if out == res || out.StructuredContent == nil || compactJSON(t, out.StructuredContent) != `{"ok":true}` {
			t.Fatalf("на 1 байт меньше: out=%+v", out)
		}
		text := resultText(t, out)
		if len(text) > len(full)-1 || !strings.HasSuffix(text, "]") {
			t.Fatalf("text %d байт при maxBytes %d: %q", len(text), len(full)-1, text)
		}
		if _, exists := out.StructuredContent.(map[string]any)["_mcprig_truncated"]; exists {
			t.Fatal("обрезка текста добавила заголовок в StructuredContent")
		}
		dump, err := os.ReadFile(dumpPath(t, text))
		if err != nil || string(dump) != full {
			t.Fatalf("дамп мультиблока: err=%v len=%d", err, len(dump))
		}
	})

	t.Run("non-text Content counts too", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		res := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: bytes.Repeat([]byte("q"), 50000)},
			},
			StructuredContent: map[string]any{"ok": true},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 1024)
		if err != nil {
			t.Fatal(err)
		}
		if out == res {
			t.Fatal("огромный ImageContent рядом с крошечной структурой прошёл pass-through")
		}
		if out.StructuredContent != nil {
			t.Fatalf("raw fallback получил StructuredContent: %T", out.StructuredContent)
		}
		text := resultText(t, out)
		if len(text) > 1024 || !strings.Contains(text, "[обрезано: ") || !strings.HasSuffix(text, "]") {
			t.Fatalf("raw fallback text: %d байт %q", len(text), text)
		}
		dump, err := os.ReadFile(dumpPath(t, text))
		if err != nil {
			t.Fatalf("дамп raw fallback: %v", err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(dump, &envelope); err != nil {
			t.Fatalf("дамп raw fallback не JSON-конверт: %v", err)
		}
		if sc, ok := envelope["structuredContent"].(map[string]any); !ok || sc["ok"] != true {
			t.Fatalf("в конверте нет исходного structuredContent: %v", envelope["structuredContent"])
		}
		content, ok := envelope["content"].([]any)
		if !ok || len(content) != 1 {
			t.Fatalf("в конверте нет Content: %v", envelope["content"])
		}
		item, ok := content[0].(map[string]any)
		if !ok || item["type"] != "image" || item["mimeType"] != "image/png" || item["data"] == nil {
			t.Fatalf("ImageContent потерян в конверте: %v", content[0])
		}
		val, err := (&Manager{}).truncateValue(context.Background(), res, 1024)
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := val.(string); !ok || !strings.Contains(s, "[обрезано: ") {
			t.Fatalf("truncateValue raw fallback = %T %v", val, val)
		}

		// Не-текстовый Content в пределах лимита проходит как есть, без спила.
		fitDir := t.TempDir()
		dumpDir(t, fitDir)
		small := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.ImageContent{MIMEType: "image/png", Data: []byte("q")}},
			StructuredContent: map[string]any{"ok": true},
		}
		out, err = (&Manager{}).truncateResult(context.Background(), small, 1024)
		if err != nil || out != small {
			t.Fatalf("маленький ImageContent не pass-through: out=%+v err=%v", out, err)
		}
		if entries, err := os.ReadDir(fitDir); err != nil || len(entries) != 0 {
			t.Fatalf("pass-through ImageContent создал файлы: %v %v", entries, err)
		}
	})
}

// 2b. Много вложенных/соседних массивов: инкрементальный поиск укладывается в
// разумное время, сохраняет ключи, порядок, счётчики и детерминизм.
func TestStructuredTruncationManyArrays(t *testing.T) {
	dumpDir(t, t.TempDir())
	structured := map[string]any{}
	total := 0
	for i := range 120 {
		items := make([]any, 30)
		for j := range items {
			items[j] = map[string]any{"id": fmt.Sprintf("a%03d-%02d", i, j), "pad": strings.Repeat("z", 25)}
		}
		structured[fmt.Sprintf("arr%03d", i)] = items
		total += len(items)
	}
	for i := range 40 {
		items := make([]any, 20)
		for j := range items {
			items[j] = map[string]any{"id": fmt.Sprintf("g%02d-%02d", i, j), "pad": strings.Repeat("y", 25)}
		}
		structured[fmt.Sprintf("group%02d", i)] = map[string]any{"name": fmt.Sprintf("g%02d", i), "items": items}
		total += len(items)
	}
	if len(compactJSON(t, structured)) <= defaultMaxBytes {
		t.Fatalf("фикстура не больше maxBytes")
	}
	res := &mcp.CallToolResult{StructuredContent: structured}
	start := time.Now()
	out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("усечение 160 массивов заняло %v", elapsed)
	}
	t.Logf("160 массивов усечены за %v", elapsed)
	text := resultText(t, out)
	if len(text) > defaultMaxBytes || !json.Valid([]byte(text)) {
		t.Fatalf("ответ %d байт, валидный JSON: %v", len(text), json.Valid([]byte(text)))
	}
	root := out.StructuredContent.(map[string]any)
	if len(root) != 120+40+1 {
		t.Fatalf("ключей %d, ждали 161", len(root))
	}
	returned := 0
	for i := range 120 {
		key := fmt.Sprintf("arr%03d", i)
		arr, ok := root[key].([]any)
		if !ok {
			t.Fatalf("ключ %s потерян или не массив: %T", key, root[key])
		}
		orig := structured[key].([]any)
		if len(arr) > len(orig) {
			t.Fatalf("%s: %d > %d", key, len(arr), len(orig))
		}
		for j := range arr {
			if !sameJSON(t, arr[j], orig[j]) {
				t.Fatalf("%s[%d] изменён", key, j)
			}
		}
		returned += len(arr)
	}
	for i := range 40 {
		key := fmt.Sprintf("group%02d", i)
		group, ok := root[key].(map[string]any)
		if !ok {
			t.Fatalf("ключ %s потерян или не map: %T", key, root[key])
		}
		if group["name"] != fmt.Sprintf("g%02d", i) {
			t.Fatalf("%s.name = %v", key, group["name"])
		}
		arr, ok := group["items"].([]any)
		if !ok {
			t.Fatalf("%s.items не массив: %T", key, group["items"])
		}
		orig := structured[key].(map[string]any)["items"].([]any)
		if len(arr) > len(orig) {
			t.Fatalf("%s.items: %d > %d", key, len(arr), len(orig))
		}
		for j := range arr {
			if !sameJSON(t, arr[j], orig[j]) {
				t.Fatalf("%s.items[%d] изменён", key, j)
			}
		}
		returned += len(arr)
	}
	meta := metaOf(t, out)
	if asInt(t, meta["total_items"]) != total {
		t.Fatalf("total_items = %v, ждали %d", meta["total_items"], total)
	}
	if asInt(t, meta["returned_items"]) != returned {
		t.Fatalf("returned_items = %v, ждали %d", meta["returned_items"], returned)
	}
	if returned == 0 || returned >= total {
		t.Fatalf("returned_items = %d при total %d", returned, total)
	}
	if !reflect.DeepEqual(decodeNumberJSON(t, []byte(text)), decodeNumberJSON(t, []byte(compactJSON(t, out.StructuredContent)))) {
		t.Fatal("Content не равен StructuredContent")
	}
	again, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if normalizeTree(t, again.StructuredContent) != normalizeTree(t, out.StructuredContent) ||
		normalizeTextJSON(t, resultText(t, again)) != normalizeTextJSON(t, text) {
		t.Fatal("усечение многих массивов недетерминировано")
	}
}

// 3b. Вложенный пользовательский ключ _mcprig_truncated считается в
// total_items; корневой ключ зарезервирован и перезаписывается нашим заголовком.
func TestStructuredTruncationReservedKeyCollision(t *testing.T) {
	dumpDir(t, t.TempDir())
	data := make([]any, 30)
	for i := range data {
		data[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 100))
	}
	structured := map[string]any{
		"a_nested": map[string]any{
			"_mcprig_truncated": map[string]any{"items": []any{1, 2, 3}},
		},
		"keep":   "value",
		"z_data": data,
	}
	// _mcprig_truncated в корне зарезервирован под наш заголовок; его данные
	// теряются, но считаются в total_items, потому что total_items снимается с
	// оригинального дерева до добавления метаданных.
	structured["_mcprig_truncated"] = map[string]any{"user": []any{"r1", "r2"}}
	res := &mcp.CallToolResult{StructuredContent: structured}
	out, err := (&Manager{}).truncateResult(context.Background(), res, 1200)
	if err != nil {
		t.Fatal(err)
	}
	root := out.StructuredContent.(map[string]any)
	if root["keep"] != "value" {
		t.Fatalf("keep = %v", root["keep"])
	}
	nested := root["a_nested"].(map[string]any)["_mcprig_truncated"].(map[string]any)["items"].([]any)
	if !sameJSON(t, nested, []any{1, 2, 3}) {
		t.Fatalf("вложенный _mcprig_truncated.items изменён: %s", compactJSON(t, nested))
	}
	zd, ok := root["z_data"].([]any)
	if !ok || len(zd) == 0 || len(zd) >= len(data) {
		t.Fatalf("z_data не усечён: %#v", root["z_data"])
	}
	for i := range zd {
		if zd[i] != data[i] {
			t.Fatalf("z_data[%d] изменён", i)
		}
	}
	meta := metaOf(t, out)
	if got, want := asInt(t, meta["total_items"]), 3+len(data)+2; got != want {
		t.Fatalf("total_items = %d, ждали %d (вложенный + z_data + корневой пользовательский)", got, want)
	}
	if got, want := asInt(t, meta["returned_items"]), 3+len(zd); got != want {
		t.Fatalf("returned_items = %d, ждали %d", got, want)
	}
	if _, stale := root["_mcprig_truncated"].(map[string]any)["user"]; stale {
		t.Fatal("корневой пользовательский _mcprig_truncated не перезаписан")
	}
	text := resultText(t, out)
	if len(text) > 1200 || !json.Valid([]byte(text)) {
		t.Fatalf("ответ %d байт, валидный JSON: %v", len(text), json.Valid([]byte(text)))
	}
}

// 4b. Относительный каталог выгрузки даёт абсолютные local_path и путь в маркере.
func TestLocalPathAbsoluteWithRelativeToolOutDir(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	orig := toolOutDir
	toolOutDir = func() string { return "relative-dumps" }
	t.Cleanup(func() { toolOutDir = orig })
	absDir, err := filepath.Abs("relative-dumps")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{}

	out, err := m.truncateResult(context.Background(), textResult(defaultMaxBytes+100), defaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	textPath := dumpPath(t, resultText(t, out))
	if !filepath.IsAbs(textPath) || !strings.HasPrefix(textPath, absDir+string(os.PathSeparator)) {
		t.Fatalf("путь в text-маркере не абсолютный/вне каталога: %q (ждали под %q)", textPath, absDir)
	}
	if _, err := os.Stat(textPath); err != nil {
		t.Fatalf("файл из text-маркера: %v", err)
	}

	items := make([]any, 30)
	for i := range items {
		items[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 100))
	}
	out, err = m.truncateResult(context.Background(), &mcp.CallToolResult{
		StructuredContent: map[string]any{"data": map[string]any{"list": items}},
	}, 2000)
	if err != nil {
		t.Fatal(err)
	}
	meta := metaOf(t, out)
	local, _ := meta["local_path"].(string)
	if !filepath.IsAbs(local) || !strings.HasPrefix(local, absDir+string(os.PathSeparator)) {
		t.Fatalf("local_path не абсолютный/вне каталога: %q (ждали под %q)", local, absDir)
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("файл local_path: %v", err)
	}
	ref, _ := meta["ref"].(string)
	if !strings.HasPrefix(ref, local+"?t=") {
		t.Fatalf("ref = %q, ждали %q", ref, local+"?t=...")
	}
}

// 5b. Числа больше 2^53 сохраняют точность в усечённом structured-ответе.
func TestStructuredTruncationKeepsLargeNumbers(t *testing.T) {
	dumpDir(t, t.TempDir())
	items := make([]any, 20)
	for i := range items {
		items[i] = strings.Repeat("z", 100)
	}
	structured := map[string]any{
		"id":    int64(9007199254740993),
		"big":   json.Number("18446744073709551615"),
		"items": items,
	}
	res := &mcp.CallToolResult{StructuredContent: structured}
	out, err := (&Manager{}).truncateResult(context.Background(), res, 800)
	if err != nil {
		t.Fatal(err)
	}
	root := out.StructuredContent.(map[string]any)
	if got := fmt.Sprint(root["id"]); got != "9007199254740993" {
		t.Fatalf("id = %s", got)
	}
	if got := fmt.Sprint(root["big"]); got != "18446744073709551615" {
		t.Fatalf("big = %s", got)
	}
	text := resultText(t, out)
	if !strings.Contains(text, `"id":9007199254740993`) || !strings.Contains(text, `"big":18446744073709551615`) {
		t.Fatalf("числа потеряли точность в Content: %s", text)
	}
	decoded := decodeNumberJSON(t, []byte(text)).(map[string]any)
	if decoded["id"] != json.Number("9007199254740993") || decoded["big"] != json.Number("18446744073709551615") {
		t.Fatalf("декодированные числа: %v / %v", decoded["id"], decoded["big"])
	}
	dump, err := os.ReadFile(metaOf(t, out)["local_path"].(string))
	if err != nil || !bytes.Contains(dump, []byte(`"id":9007199254740993`)) || !bytes.Contains(dump, []byte(`"big":18446744073709551615`)) {
		t.Fatalf("дамп потерял точность: %v", err)
	}
	if res.StructuredContent.(map[string]any)["id"] != int64(9007199254740993) {
		t.Fatal("исходное число изменено")
	}
}

// 5c. Удалённый raw fallback: в маркере только URL, без пути spill-каталога.
func TestRemoteRawFallbackHasOnlyURL(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const base = "http://127.0.0.1:9220"
	m := toolOutManager(base, "main")
	ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")
	res := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{MIMEType: "image/png", Data: bytes.Repeat([]byte("q"), 50000)},
		&mcp.TextContent{Text: strings.Repeat("t", 5000)},
	}}
	out, err := m.truncateResult(ctx, res, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if out.StructuredContent != nil || len(out.Content) != 1 {
		t.Fatalf("raw fallback: %+v", out)
	}
	text := out.Content[0].(*mcp.TextContent).Text
	if !utf8.ValidString(text) || len(text) > 1000 || !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("raw-маркер: len=%d %q", len(text), text)
	}
	match := regexp.MustCompile(`полный ответ — (http\S+)\]$`).FindStringSubmatch(text)
	if match == nil || !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(match[1]) {
		t.Fatalf("raw-маркер удалённого без URL: %q", text)
	}
	if strings.Contains(text, "локальный файл — ") || strings.Contains(text, dir) ||
		strings.Contains(text, "/tmp/") || strings.Contains(text, "/home/") {
		t.Fatalf("raw-маркер удалённого раскрыл путь: %q", text)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) == 0 {
		t.Fatalf("выгрузка raw не создана: %v (%d)", err, len(entries))
	}
}

// 5d. truncateValue на raw fallback: над лимитом возвращает строку среза,
// под лимитом — исходный CallToolResult без паники.
func TestTruncateValueRawFallback(t *testing.T) {
	dumpDir(t, t.TempDir())
	m := &Manager{}
	big := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{MIMEType: "image/png", Data: bytes.Repeat([]byte("q"), 50000)},
	}}
	val, err := m.truncateValue(context.Background(), big, 1000)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := val.(string)
	if !ok || len(s) > 1000 || !strings.Contains(s, "[обрезано: ") {
		t.Fatalf("raw over limit: %T %d", val, len(s))
	}
	if _, err := os.ReadFile(dumpPath(t, s)); err != nil {
		t.Fatalf("дамп raw: %v", err)
	}

	small := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{MIMEType: "image/png", Data: []byte("qq")},
	}}
	val, err = m.truncateValue(context.Background(), small, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := val.(*mcp.CallToolResult); !ok || got != small {
		t.Fatalf("raw under limit: %T, ждали исходный CallToolResult", val)
	}
	// На проводе CallToolResult маршалится объектом с content/meta/isError.
	small.IsError = true
	small.Meta = mcp.Meta{"trace": "raw"}
	val, err = m.truncateValue(context.Background(), small, 1000)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(val)
	if err != nil {
		t.Fatalf("raw wire marshal: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(wire, &obj); err != nil {
		t.Fatalf("raw wire не JSON-объект: %v (%s)", err, wire)
	}
	if obj["content"] == nil || obj["isError"] != true || obj["_meta"] == nil || obj["_meta"].(map[string]any)["trace"] != "raw" {
		t.Fatalf("raw wire без content/meta/isError: %s", wire)
	}
}

// 5e. Regex из scripts/acceptance/deploy-matrix.sh на локальном loopback
// text-маркере даёт ровно URL без локального пути.
func TestLocalMarkerDeployMatrixURLRegex(t *testing.T) {
	dumpDir(t, t.TempDir())
	const base = "http://127.0.0.1:9220"
	m := toolOutManager(base, "main")
	ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "127.0.0.1")
	out, err := m.truncateResult(ctx, &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 5000)}},
	}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(t, out)
	if !strings.Contains(text, "локальный файл — ") {
		t.Fatalf("ждали локальный маркер: %q", text)
	}
	// Эквивалент grep -o 'полный ответ — [^]"]*' из deploy-matrix.sh.
	match := regexp.MustCompile(`полный ответ — ([^\]"]*)`).FindStringSubmatch(text)
	if match == nil {
		t.Fatalf("deploy-matrix regex не нашёл URL: %q", text)
	}
	got := match[1]
	if !regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(got) {
		t.Fatalf("извлечённый URL = %q", got)
	}
	if strings.Contains(got, " ") || strings.Contains(got, "локальный файл") {
		t.Fatalf("regex захватил лишнее: %q", got)
	}
}

// Медленный точный fallback даёт то же дерево, что инкрементальный путь.
func TestStructuredTruncationExactFallbackMatchesIncremental(t *testing.T) {
	makeItems := func(prefix string) []any {
		items := make([]any, 10)
		for i := range items {
			items[i] = fmt.Sprintf("%s-%02d-%s", prefix, i, strings.Repeat("z", 100))
		}
		return items
	}
	structured := map[string]any{
		"data": map[string]any{
			"groups": []any{
				map[string]any{"name": "g1", "items": makeItems("a")},
				map[string]any{"name": "g2", "items": makeItems("b")},
			},
			"tags": []any{},
		},
		"message": "ok",
	}
	compact := []byte(compactJSON(t, structured))
	const maxBytes = 1200
	root1, out1, ok1, err := truncateStructuredTree(compact, maxBytes, "http://example.invalid/tool-out/x?t=t", "/tmp/x.txt")
	if err != nil || !ok1 {
		t.Fatalf("incremental: ok=%v err=%v", ok1, err)
	}
	root2, out2, ok2, err := truncateStructuredTreeExact(compact, maxBytes, "http://example.invalid/tool-out/x?t=t", "/tmp/x.txt")
	if err != nil || !ok2 {
		t.Fatalf("exact: ok=%v err=%v", ok2, err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("incremental != exact:\n%s\n%s", out1, out2)
	}
	if normalizeTree(t, root1) != normalizeTree(t, root2) {
		t.Fatal("деревья incremental/exact различаются")
	}
}

// A. Same-host LAN IP: peer IP равен локальному адресу принятого сокета из
// http.LocalAddrContextKey, а не только loopback. Внешний peer остаётся remote.
func TestLocalClientSameHostLANAndLoopbackAliases(t *testing.T) {
	const base = "http://192.168.1.92:9220"
	items := make([]any, 20)
	for i := range items {
		items[i] = fmt.Sprintf("%02d-%s", i, strings.Repeat("z", 120))
	}
	structured := map[string]any{"data": map[string]any{"list": items}, "message": "ok"}
	full := strings.Repeat("x", 5000)
	urlRe := regexp.MustCompile(`полный ответ — (http\S+)\]$`)
	localRe := regexp.MustCompile(`(?s)локальный файл — (.+?), полный ответ — (http\S+)\]$`)
	localAddrValue := &net.TCPAddr{IP: net.ParseIP("192.168.1.92"), Port: 9101}

	t.Run("same-host LAN local", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := toolOutManager(base, "main")
		ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "192.168.1.92:9220"), "192.168.1.92")
		ctx = context.WithValue(ctx, http.LocalAddrContextKey, localAddrValue)

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		local, _ := meta["local_path"].(string)
		if local == "" {
			t.Fatalf("same-host LAN не получил local_path: %v", meta)
		}
		if data, err := os.ReadFile(local); err != nil || string(data) != compactJSON(t, structured) {
			t.Fatalf("local_path файл: err=%v", err)
		}
		ref, _ := meta["ref"].(string)
		if !regexp.MustCompile(`^http://192\.168\.1\.92:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(ref) {
			t.Fatalf("ref = %q", ref)
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		mm := localRe.FindStringSubmatch(text)
		if mm == nil {
			t.Fatalf("same-host LAN text-маркер без локального файла: %q", text)
		}
		if data, err := os.ReadFile(mm[1]); err != nil || string(data) != full {
			t.Fatalf("файл из text-маркера: err=%v", err)
		}
	})

	t.Run("external peer with same local addr is remote", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := toolOutManager(base, "main")
		ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "192.168.1.92:9220"), "203.0.113.5")
		ctx = context.WithValue(ctx, http.LocalAddrContextKey, localAddrValue)

		out, err := m.truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
		if err != nil {
			t.Fatal(err)
		}
		meta := metaOf(t, out)
		if _, exists := meta["local_path"]; exists {
			t.Fatalf("внешний peer получил local_path: %v", meta)
		}
		ref, _ := meta["ref"].(string)
		if !regexp.MustCompile(`^http://192\.168\.1\.92:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(ref) {
			t.Fatalf("ref = %q", ref)
		}
		if strings.Contains(resultText(t, out), dir) {
			t.Fatal("в JSON внешнего peer путь на диске")
		}

		out, err = m.truncateResult(ctx, &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if strings.Contains(text, "локальный файл — ") || strings.Contains(text, dir) ||
			strings.Contains(text, "/tmp/") || strings.Contains(text, "/home/") {
			t.Fatalf("text-маркер внешнего peer раскрыл путь: %q", text)
		}
		if match := urlRe.FindStringSubmatch(text); match == nil ||
			!regexp.MustCompile(`^http://192\.168\.1\.92:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(match[1]) {
			t.Fatalf("text-маркер внешнего peer без URL: %q", text)
		}
	})

	for _, addr := range []string{"127.0.0.2", "127.10.20.30", "localhost", "LOCALHOST", "::1"} {
		t.Run("loopback alias "+addr, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			ctx := stats.WithClientAddr(context.Background(), addr)
			out, err := (&Manager{}).truncateResult(ctx, &mcp.CallToolResult{StructuredContent: structured}, 900)
			if err != nil {
				t.Fatal(err)
			}
			meta := metaOf(t, out)
			local, _ := meta["local_path"].(string)
			if local == "" {
				t.Fatalf("%s не признан локальным: %v", addr, meta)
			}
			if _, err := os.Stat(local); err != nil {
				t.Fatalf("local_path %q: %v", local, err)
			}
		})
	}

	t.Run("httptest listener places LocalAddrContextKey", func(t *testing.T) {
		var got net.Addr
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, _ = r.Context().Value(http.LocalAddrContextKey).(net.Addr)
			w.WriteHeader(http.StatusOK)
		}))
		defer ts.Close()
		resp, err := http.Get(ts.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got == nil {
			t.Fatal("Go не положил http.LocalAddrContextKey в r.Context()")
		}
		tcp, ok := got.(*net.TCPAddr)
		if !ok || tcp.IP == nil {
			t.Fatalf("LocalAddrContextKey = %T %v", got, got)
		}
		if got.String() != ts.Listener.Addr().String() {
			t.Fatalf("LocalAddrContextKey = %q, listener = %q", got, ts.Listener.Addr())
		}
		// Значение из реального листенера годится для same-host проверки.
		ctx := stats.WithClientAddr(context.WithValue(context.Background(), http.LocalAddrContextKey, got), tcp.IP.String())
		if !isLocalClient(ctx) {
			t.Fatal("ctx из httptest с LocalAddrContextKey не признан локальным")
		}
	})
}

// M1. Максимальность префикса и фактическое правило бюджета: массивы
// обходятся DFS (ключи map лексикографически), каждый забирает максимальный
// префикс из остатка; при равных элементах суммарно занято максимально
// возможное число мест, остаток меньше следующего элемента.
func TestStructuredTruncationMaximumPrefixBudget(t *testing.T) {
	remote := stats.WithClientAddr(context.Background(), "203.0.113.5")
	metaFor := func(originalBytes, returned, total int) map[string]any {
		return map[string]any{
			"original_bytes": originalBytes,
			"returned_items": returned,
			"total_items":    total,
			"ref":            "",
		}
	}
	itemsOf := func(n int, ch string) []any {
		arr := make([]any, n)
		for i := range arr {
			arr[i] = strings.Repeat(ch, 100)
		}
		return arr
	}

	t.Run("flat array exactly four of ten", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		items := itemsOf(10, "q")
		structured := map[string]any{"items": items}
		origCompact := compactJSON(t, structured)
		tree := func(k int) map[string]any {
			return map[string]any{"items": items[:k], "_mcprig_truncated": metaFor(len(origCompact), k, 10)}
		}
		maxBytes := len(compactJSON(t, tree(4)))
		if len(compactJSON(t, tree(5))) <= maxBytes {
			t.Fatal("размеры 4 и 5 элементов не различаются")
		}
		out, err := (&Manager{}).truncateResult(remote, &mcp.CallToolResult{StructuredContent: structured}, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		gotItems := root["items"].([]any)
		if len(gotItems) != 4 {
			t.Fatalf("элементов %d, ждали 4", len(gotItems))
		}
		for i := range gotItems {
			if !sameJSON(t, gotItems[i], items[i]) {
				t.Fatalf("элемент %d изменён", i)
			}
		}
		meta := metaOf(t, out)
		if asInt(t, meta["returned_items"]) != 4 || asInt(t, meta["total_items"]) != 10 {
			t.Fatalf("счётчики: %v", meta)
		}
		if text := resultText(t, out); len(text) > maxBytes {
			t.Fatalf("ответ %d байт при maxBytes %d", len(text), maxBytes)
		}
		if dump, err := os.ReadFile(findDumpFile(t, dir)); err != nil || string(dump) != origCompact {
			t.Fatalf("дамп не полный: err=%v", err)
		}
	})

	t.Run("nested array data.groups[0].items exactly four", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		items := itemsOf(10, "n")
		structured := map[string]any{"data": map[string]any{"groups": []any{map[string]any{"name": "g", "items": items}}}}
		origCompact := compactJSON(t, structured)
		tree := func(k int) map[string]any {
			group := map[string]any{"name": "g", "items": items[:k]}
			return map[string]any{
				"data":              map[string]any{"groups": []any{group}},
				"_mcprig_truncated": metaFor(len(origCompact), 1+k, 11),
			}
		}
		maxBytes := len(compactJSON(t, tree(4)))
		if len(compactJSON(t, tree(5))) <= maxBytes {
			t.Fatal("размеры вложенного 4 и 5 не различаются")
		}
		out, err := (&Manager{}).truncateResult(remote, &mcp.CallToolResult{StructuredContent: structured}, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		groups := root["data"].(map[string]any)["groups"].([]any)
		if len(groups) != 1 {
			t.Fatalf("groups = %d, ждали 1", len(groups))
		}
		gotItems := groups[0].(map[string]any)["items"].([]any)
		if len(gotItems) != 4 {
			t.Fatalf("items = %d, ждали 4", len(gotItems))
		}
		for i := range gotItems {
			if !sameJSON(t, gotItems[i], items[i]) {
				t.Fatalf("items[%d] изменён", i)
			}
		}
		meta := metaOf(t, out)
		if asInt(t, meta["returned_items"]) != 5 || asInt(t, meta["total_items"]) != 11 {
			t.Fatalf("счётчики вложенного: %v", meta)
		}
		if dump, err := os.ReadFile(findDumpFile(t, dir)); err != nil || string(dump) != origCompact {
			t.Fatalf("дамп не полный: err=%v", err)
		}
	})

	t.Run("two root arrays take all budget without gap", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		a, b := itemsOf(10, "a"), itemsOf(10, "b")
		structured := map[string]any{"a": a, "b": b}
		origCompact := compactJSON(t, structured)
		tree := func(na, nb int) map[string]any {
			return map[string]any{
				"a":                 a[:na],
				"b":                 b[:nb],
				"_mcprig_truncated": metaFor(len(origCompact), na+nb, 20),
			}
		}
		maxBytes := len(compactJSON(t, tree(10, 3)))
		if len(compactJSON(t, tree(10, 4))) <= maxBytes {
			t.Fatal("размеры 13 и 14 элементов не различаются")
		}
		out, err := (&Manager{}).truncateResult(remote, &mcp.CallToolResult{StructuredContent: structured}, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		ga, gb := root["a"].([]any), root["b"].([]any)
		if len(ga) != 10 || len(gb) != 3 {
			t.Fatalf("a=%d b=%d, ждали 10 и 3 (DFS: сначала a, остаток b)", len(ga), len(gb))
		}
		meta := metaOf(t, out)
		if asInt(t, meta["returned_items"]) != 13 || asInt(t, meta["total_items"]) != 20 {
			t.Fatalf("счётчики двух массивов: %v", meta)
		}
		if text := resultText(t, out); len(text) > maxBytes {
			t.Fatalf("ответ %d байт при maxBytes %d", len(text), maxBytes)
		}
		if dump, err := os.ReadFile(findDumpFile(t, dir)); err != nil || string(dump) != origCompact {
			t.Fatalf("дамп не полный: err=%v", err)
		}
	})
}
