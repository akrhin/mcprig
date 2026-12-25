package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("файл дампа %o, ждали 0600", info.Mode().Perm())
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

// 2. Ключи map не удаляются; плоский объект без массивов уходит в минимальный
// конверт; массив в корне оборачивается в {"value": ...}.
func TestStructuredTruncationPreservesMapKeysAndMinimalEnvelope(t *testing.T) {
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

	t.Run("flat object minimal envelope", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		flat := map[string]any{}
		for i := range 20 {
			flat[fmt.Sprintf("field%02d", i)] = strings.Repeat("v", 3000)
		}
		res := &mcp.CallToolResult{StructuredContent: flat}
		out, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		if len(root) != 1 {
			t.Fatalf("ждали минимальный конверт, ключей %d: %s", len(root), compactJSON(t, root))
		}
		meta := metaOf(t, out)
		if asInt(t, meta["total_items"]) != 0 || asInt(t, meta["returned_items"]) != 0 {
			t.Fatalf("метаданные минимального конверта: %v", meta)
		}
		origCompact := compactJSON(t, flat)
		if asInt(t, meta["original_bytes"]) != len(origCompact) {
			t.Fatalf("original_bytes = %v, ждали %d", meta["original_bytes"], len(origCompact))
		}
		text := resultText(t, out)
		if !json.Valid([]byte(text)) {
			t.Fatalf("минимальный конверт не JSON: %q", text)
		}
		dump, err := os.ReadFile(meta["local_path"].(string))
		if err != nil || string(dump) != origCompact {
			t.Fatalf("дамп минимального конверта: err=%v len=%d", err, len(dump))
		}
	})

	t.Run("top-level array wrapped", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		arr := make([]any, 300)
		for i := range arr {
			arr[i] = map[string]any{"id": i, "pad": strings.Repeat("z", 200)}
		}
		res := &mcp.CallToolResult{StructuredContent: arr}
		out, err := (&Manager{}).truncateResult(context.Background(), res, 2000)
		if err != nil {
			t.Fatal(err)
		}
		root := out.StructuredContent.(map[string]any)
		if _, ok := root["_mcprig_truncated"]; !ok {
			t.Fatal("нет _mcprig_truncated")
		}
		value, ok := root["value"].([]any)
		if !ok || len(value) == 0 || len(value) >= len(arr) {
			t.Fatalf("value не массив-префикс: %T len=%d", root["value"], len(value))
		}
		for i, v := range value {
			if !sameJSON(t, v, arr[i]) {
				t.Fatalf("value[%d] изменён", i)
			}
		}
		meta := metaOf(t, out)
		if asInt(t, meta["total_items"]) != len(arr) || asInt(t, meta["returned_items"]) != len(value) {
			t.Fatalf("счётчики верхнего массива: %v", meta)
		}
		text := resultText(t, out)
		if !json.Valid([]byte(text)) || !sameJSON(t, decodeNumberJSON(t, []byte(text)), out.StructuredContent) {
			t.Fatal("Content не равен StructuredContent")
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

// 5. Лимит меньше одного элемента и мизерный лимит.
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

	// Узнаём длину минимального конверта: путь/токен фиксированной длины.
	tiny, err := (&Manager{}).truncateResult(context.Background(), res, 1)
	if err != nil {
		t.Fatal(err)
	}
	minLen := len(resultText(t, tiny))
	limit := minLen + 120 // скелет с data/message влезает, один элемент (~610) нет
	out, err := (&Manager{}).truncateResult(context.Background(), res, limit)
	if err != nil {
		t.Fatal(err)
	}
	root := out.StructuredContent.(map[string]any)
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
	text := resultText(t, out)
	if len(text) > limit {
		t.Fatalf("ответ %d байт при maxBytes %d", len(text), limit)
	}
	if !json.Valid([]byte(text)) || !sameJSON(t, decodeNumberJSON(t, []byte(text)), out.StructuredContent) {
		t.Fatal("ответ не валидный JSON / не равен StructuredContent")
	}
	dump, err := os.ReadFile(meta["local_path"].(string))
	if err != nil || string(dump) != origCompact {
		t.Fatalf("дамп не полный: err=%v len=%d", err, len(dump))
	}

	// Мизерный лимит: без паники, валидный JSON-объект с _mcprig_truncated
	// (может превышать лимит — задокументировано), оригинал не испорчен.
	out, err = (&Manager{}).truncateResult(context.Background(), res, 32)
	if err != nil {
		t.Fatal(err)
	}
	text = resultText(t, out)
	if !json.Valid([]byte(text)) {
		t.Fatalf("мизерный лимит дал не JSON: %q", text)
	}
	root = out.StructuredContent.(map[string]any)
	if _, ok := root["_mcprig_truncated"]; !ok || len(root) != 1 {
		t.Fatalf("ждали минимальный конверт: %s", text)
	}
	meta = metaOf(t, out)
	if asInt(t, meta["original_bytes"]) != len(origCompact) || asInt(t, meta["total_items"]) != 20 {
		t.Fatalf("метаданные мизерного лимита: %v", meta)
	}
	if compactJSON(t, res.StructuredContent) != origCompact {
		t.Fatal("исходный structuredContent испорчен")
	}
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
		if _, err := (&Manager{}).truncateResult(context.Background(), res, defaultMaxBytes); err == nil {
			t.Fatal("ошибка записи проглочена")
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
// Content: огромный текст рядом с крошечной структурой не проходит pass-through.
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
			if _, ok := root["_mcprig_truncated"]; !ok {
				t.Fatalf("нет _mcprig_truncated: %s", compactJSON(t, root))
			}
			meta := metaOf(t, out)
			if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
				t.Fatalf("original_bytes = %d, ждали %d", got, len(origCompact))
			}
			if len(out.Content) != 1 {
				t.Fatalf("Content элементов %d", len(out.Content))
			}
			text := resultText(t, out)
			if len(text) > tc.maxBytes {
				t.Fatalf("Content %d байт при maxBytes %d", len(text), tc.maxBytes)
			}
			if !json.Valid([]byte(text)) {
				t.Fatalf("Content не JSON: %q", text)
			}
			if !reflect.DeepEqual(decodeNumberJSON(t, []byte(text)), decodeNumberJSON(t, []byte(compactJSON(t, out.StructuredContent)))) {
				t.Fatal("Content не равен StructuredContent")
			}
			if compactJSON(t, res.StructuredContent) != origCompact || resultText(t, res) != tc.text {
				t.Fatal("исходный res мутирован")
			}
			local, _ := meta["local_path"].(string)
			dump, err := os.ReadFile(local)
			if err != nil || string(dump) != origCompact {
				t.Fatalf("дамп: err=%v len=%d", err, len(dump))
			}
			switch tc.name {
			case "huge content tiny structure":
				if root["ok"] != true {
					t.Fatalf("потерян ok: %s", compactJSON(t, root))
				}
				if asInt(t, meta["returned_items"]) != 0 || asInt(t, meta["total_items"]) != 0 {
					t.Fatalf("счётчики: %v", meta)
				}
			case "structure arrays kept when fit with metadata":
				items, ok := root["items"].([]any)
				if !ok || len(items) != 3 {
					t.Fatalf("items = %#v", root["items"])
				}
				if !sameJSON(t, items, []any{1, 2, 3}) {
					t.Fatalf("items изменены: %s", compactJSON(t, items))
				}
				if asInt(t, meta["returned_items"]) != 3 || asInt(t, meta["total_items"]) != 3 {
					t.Fatalf("счётчики: %v", meta)
				}
			}
		})
	}

	t.Run("non-text Content counts too", func(t *testing.T) {
		dumpDir(t, t.TempDir())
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
		root := out.StructuredContent.(map[string]any)
		if root["ok"] != true || len(resultText(t, out)) > 1024 || !json.Valid([]byte(resultText(t, out))) {
			t.Fatalf("structured с ImageContent: %s", resultText(t, out))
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
	root1, out1, err := truncateStructuredTree(compact, maxBytes, "http://example.invalid/tool-out/x?t=t", "/tmp/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	root2, out2, err := truncateStructuredTreeExact(compact, maxBytes, "http://example.invalid/tool-out/x?t=t", "/tmp/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("incremental != exact:\n%s\n%s", out1, out2)
	}
	if normalizeTree(t, root1) != normalizeTree(t, root2) {
		t.Fatal("деревья incremental/exact различаются")
	}
}
