package mcpserver

// Сквозные MCP-тесты усечения tool-out через реальную сессию Manager.Server():
// вызовы идут через invoke_command/invoke_many (entry.go), апстрим — in-memory
// MCP-сервер из m.dial. Прямых вызовов truncateResult здесь нет: проверяются
// resolveMaxBytes, scrubSecrets до усечения, dual-emit Content/StructuredContent,
// per-entry maxBytes и общий потолок maxAllowedBytes веера, runManyNested.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// liveUpstream отдаёт m.dial in-memory MCP-сервер, tools наполняет add.
func liveUpstream(name string, add func(*mcp.Server)) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: name, Version: "test"}, nil)
		add(s)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

func liveTestManager(t *testing.T, add func(*mcp.Server)) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("srv")}}, "test", nil)
	m.dial = liveUpstream("srv", add)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// liveDocsPayload — structured-ответ с массивом items: при усечении меняется
// только длина массива, ключи и элементы остаются целыми.
func liveDocsPayload(n int) map[string]any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{
			"ok":   true,
			"uuid": fmt.Sprintf("%08x-4abc-4def-89ab-%012x", i+1, i+0x100),
			"name": fmt.Sprintf("item-%02d", i),
			"note": strings.Repeat("z", 96),
		}
	}
	return map[string]any{
		"ok":      true,
		"uuid":    "11111111-2222-4333-8444-555555555555",
		"message": "获取成功",
		"items":   items,
		"total":   n,
	}
}

func liveAddDocsTools(s *mcp.Server) {
	intArgs := objectSchema(map[string]any{"n": map[string]any{"type": "integer"}})
	s.AddTool(&mcp.Tool{Name: "docs", InputSchema: intArgs},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return &mcp.CallToolResult{StructuredContent: liveDocsPayload(in.N)}, nil
		})
	s.AddTool(&mcp.Tool{Name: "blob", InputSchema: intArgs},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return &mcp.CallToolResult{StructuredContent: map[string]any{
				"blob": strings.Repeat("z", in.N),
			}}, nil
		})
	s.AddTool(&mcp.Tool{Name: "big", InputSchema: intArgs},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: strings.Repeat("x", in.N)},
			}}, nil
		})
}

// M2 (аудит samwaf): pretty JSON в Content (~140 КБ) и structuredContent
// (~150 КБ, конверт ~298 КБ), вызов без maxBytes — дефолт 32768 через
// resolveMaxBytes в entry.go. Срез сохраняет ключи и целые элементы list,
// Content[0].Text — тот же объект компактным JSON (dual-emit), а дамп по
// local_path несёт полный исходный StructuredContent.
func TestLiveInvokeCommandSamwafStructuredTruncation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)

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
	if len(pretty) < 140_000 {
		t.Fatalf("pretty JSON %d байт, ждали ≈140 КБ", len(pretty))
	}
	envelope, err := json.Marshal(&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: pretty}},
		StructuredContent: structured,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope) < 290_000 {
		t.Fatalf("конверт %d байт, ждали ≈298 КБ", len(envelope))
	}
	if len(origCompact) <= defaultMaxBytes {
		t.Fatalf("structuredContent %d байт не больше дефолта %d", len(origCompact), defaultMaxBytes)
	}
	origTree := decodeNumberJSON(t, []byte(origCompact))
	origList := origTree.(map[string]any)["data"].(map[string]any)["list"].([]any)

	m := liveTestManager(t, func(s *mcp.Server) {
		s.AddTool(&mcp.Tool{Name: "samwaf_host_list", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: pretty}},
					StructuredContent: structured,
				}, nil
			})
	})
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "srv", "command_name": "samwaf_host_list",
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if res.StructuredContent == nil {
		t.Fatalf("StructuredContent потерян, Content=%d байт", len(resultText(t, res)))
	}
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent не map: %T", res.StructuredContent)
	}
	if root["message"] != "获取成功" {
		t.Fatalf("message = %v", root["message"])
	}
	data, ok := root["data"].(map[string]any)
	if !ok {
		t.Fatalf("data не map: %T", root["data"])
	}
	if got := asInt(t, data["total"]); got != 29 {
		t.Fatalf("data.total = %d, ждали 29", got)
	}
	list, ok := data["list"].([]any)
	if !ok {
		t.Fatalf("data.list не массив: %T", data["list"])
	}
	k := len(list)
	if k <= 0 || k >= 20 {
		t.Fatalf("data.list = %d, ждали 0<k<20", k)
	}
	for i, elem := range list {
		if !sameJSON(t, elem, origList[i]) {
			t.Fatalf("элемент %d изменён: %s != %s", i, compactJSON(t, elem), compactJSON(t, origList[i]))
		}
		code, _ := elem.(map[string]any)["code"].(string)
		if len(code) != 36 {
			t.Fatalf("UUID элемента %d длины %d: %q", i, len(code), code)
		}
	}

	meta := metaOf(t, res)
	local, _ := meta["local_path"].(string)
	ref, _ := meta["ref"].(string)
	if local == "" || ref == "" {
		t.Fatalf("в _mcprig_truncated нет local_path/ref: %v", meta)
	}
	if !filepath.IsAbs(local) {
		t.Fatalf("local_path не абсолютный: %q", local)
	}
	if got := asInt(t, meta["returned_items"]); got != k {
		t.Fatalf("returned_items = %d, ждали %d", got, k)
	}
	if got := asInt(t, meta["total_items"]); got != 20 {
		t.Fatalf("total_items = %d, ждали 20", got)
	}

	// Dual-emit: Hermes схлопывает один text-блок, равный structuredContent,
	// в одну JSON-копию; поэтому Content[0].Text обязан нести то же дерево,
	// иначе клиент увидит расхождение text и structured.
	if len(res.Content) != 1 {
		t.Fatalf("Content элементов %d, ждали один text-блок", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T", res.Content[0])
	}
	text := tc.Text
	if len(text) > defaultMaxBytes {
		t.Fatalf("Content[0].Text %d байт при дефолте %d", len(text), defaultMaxBytes)
	}
	if got := len(compactJSON(t, root)); got > defaultMaxBytes {
		t.Fatalf("StructuredContent компактно %d байт при дефолте %d", got, defaultMaxBytes)
	}
	var fromText map[string]any
	if err := json.Unmarshal([]byte(text), &fromText); err != nil {
		t.Fatalf("Content[0].Text не JSON: %v", err)
	}
	if !sameJSON(t, fromText, root) {
		t.Fatalf("Content[0].Text != StructuredContent")
	}
	if a, b := decodeNumberJSON(t, []byte(text)), decodeNumberJSON(t, []byte(compactJSON(t, root))); !reflect.DeepEqual(a, b) {
		t.Fatalf("Content[0].Text и StructuredContent различаются как JSON-деревья")
	}

	// Файл по local_path — полный исходный StructuredContent.
	info, err := os.Stat(local)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("local_path %q не файл: %v", local, err)
	}
	dataBytes, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("полный ответ не выгружен: %v", err)
	}
	fileTree := decodeNumberJSON(t, dataBytes)
	if !reflect.DeepEqual(fileTree, origTree) {
		t.Fatalf("дамп %d байт не равен исходному StructuredContent", len(dataBytes))
	}
	fileMap, ok := fileTree.(map[string]any)
	if !ok {
		t.Fatalf("дамп не JSON-объект: %T", fileTree)
	}
	fileList, ok := fileMap["data"].(map[string]any)["list"].([]any)
	if !ok || len(fileList) != 20 {
		t.Fatalf("в дампе list = %d, ждали 20", len(fileList))
	}
	for i, elem := range fileList {
		code, _ := elem.(map[string]any)["code"].(string)
		if len(code) != 36 {
			t.Fatalf("UUID в дампе элемента %d длины %d: %q", i, len(code), code)
		}
		if !sameJSON(t, elem, origList[i]) {
			t.Fatalf("элемент дампа %d не равен исходному", i)
		}
	}
	if token := ownerPartsFile(t, local); ref != local+"?t="+token {
		t.Fatalf("ref = %q, ждали %q", ref, local+"?t="+token)
	}
}

// invoke_many live: structured под лимитом — в result объект structuredContent
// (не строка и не конверт CallToolResult); над лимитом (массив, скелет влезает)
// — объект с _mcprig_truncated; если скелет не влезает — строка с маркером.
func TestLiveInvokeManyStructuredUnderAndOverLimit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	m := liveTestManager(t, liveAddDocsTools)
	cs := clientFor(t, m.Server())

	t.Run("under limit returns structuredContent map", func(t *testing.T) {
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "srv", "command_name": "docs", "parameters": map[string]any{"n": 2}},
			map[string]any{"server": "srv", "command_name": "docs", "parameters": map[string]any{"n": 3}},
		}})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		if res.StructuredContent != nil {
			t.Fatalf("веер не должен нести StructuredContent на верхнем уровне: %T", res.StructuredContent)
		}
		raw := resultText(t, res)
		var rawEntries []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &rawEntries); err != nil {
			t.Fatalf("invoke_many не JSON-массив: %v", err)
		}
		if len(rawEntries) != 2 {
			t.Fatalf("записей %d, ждали 2", len(rawEntries))
		}
		// На проводе result — JSON-объект structuredContent, а не строка и не
		// конверт CallToolResult с content/structuredContent/isError.
		for i, entry := range rawEntries {
			field := strings.TrimSpace(string(entry["result"]))
			if !strings.HasPrefix(field, "{") {
				t.Fatalf("calls[%d].result не объект: %q", i, field[:min(len(field), 80)])
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(field), &obj); err != nil {
				t.Fatalf("calls[%d].result не JSON-объект: %v", i, err)
			}
			for _, wrapper := range []string{"content", "structuredContent", "isError"} {
				if _, exists := obj[wrapper]; exists {
					t.Fatalf("calls[%d].result несёт обёртку %q", i, wrapper)
				}
			}
			if ok, _ := obj["ok"].(bool); !ok {
				t.Fatalf("calls[%d].result.ok = %v", i, obj["ok"])
			}
			if uuid, _ := obj["uuid"].(string); len(uuid) != 36 {
				t.Fatalf("calls[%d].result.uuid = %q (длина %d)", i, uuid, len(uuid))
			}
			want := i + 2
			items, _ := obj["items"].([]any)
			if len(items) != want || asInt(t, obj["total"]) != want {
				t.Fatalf("calls[%d]: items=%d total=%v, ждали %d", i, len(items), obj["total"], want)
			}
		}
		out := manyAnswers(t, res)
		if len(out) != 2 {
			t.Fatalf("ответов %d, ждали 2", len(out))
		}
		for i := range out {
			if !out[i].OK {
				t.Fatalf("calls[%d] не ok: %+v", i, out[i])
			}
			obj, ok := out[i].Result.(map[string]any)
			if !ok {
				t.Fatalf("calls[%d].result = %T, ждали map (structuredContent)", i, out[i].Result)
			}
			if _, exists := obj["_mcprig_truncated"]; exists {
				t.Fatalf("под лимитом появился заголовок усечения: %v", obj["_mcprig_truncated"])
			}
		}
	})

	t.Run("over limit keeps items prefix", func(t *testing.T) {
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{map[string]any{
				"server": "srv", "command_name": "docs", "parameters": map[string]any{"n": 60},
			}},
			"maxBytes": 1024,
		})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || !out[0].OK {
			t.Fatalf("ответ: %+v", out)
		}
		obj, ok := out[0].Result.(map[string]any)
		if !ok {
			t.Fatalf("над лимитом result = %T, ждали объект с _mcprig_truncated", out[0].Result)
		}
		for _, key := range []string{"ok", "uuid", "message", "items", "total"} {
			if _, exists := obj[key]; !exists {
				t.Fatalf("потерян исходный ключ %q", key)
			}
		}
		meta, ok := obj["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("нет _mcprig_truncated: %T", obj["_mcprig_truncated"])
		}
		orig := liveDocsPayload(60)
		origItems := orig["items"].([]any)
		items, ok := obj["items"].([]any)
		if !ok {
			t.Fatalf("items = %T, ждали массив", obj["items"])
		}
		k := len(items)
		if k <= 0 || k >= 60 {
			t.Fatalf("items = %d, ждали 0<k<60", k)
		}
		if got := asInt(t, meta["returned_items"]); got != k {
			t.Fatalf("returned_items = %d, ждали %d", got, k)
		}
		if got := asInt(t, meta["total_items"]); got != 60 {
			t.Fatalf("total_items = %d, ждали 60", got)
		}
		if obj["message"] != "获取成功" || asInt(t, obj["total"]) != 60 {
			t.Fatalf("данные объекта изменены: message=%v total=%v", obj["message"], obj["total"])
		}
		for i, item := range items {
			if !sameJSON(t, item, origItems[i]) {
				t.Fatalf("элемент %d изменён: %s", i, compactJSON(t, item))
			}
			if uuid, _ := item.(map[string]any)["uuid"].(string); len(uuid) != 36 {
				t.Fatalf("UUID элемента %d длины %d", i, len(uuid))
			}
		}
		local, _ := meta["local_path"].(string)
		if local == "" {
			t.Fatalf("local_path пуст: %v", meta)
		}
		data, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("дамп вызова: %v", err)
		}
		var dump map[string]any
		if err := json.Unmarshal(data, &dump); err != nil {
			t.Fatalf("дамп не JSON-объект: %v", err)
		}
		if !sameJSON(t, dump, orig) {
			t.Fatalf("дамп не равен исходному structuredContent")
		}
		if got := len(dump["items"].([]any)); got != 60 {
			t.Fatalf("в дампе items = %d, ждали 60", got)
		}
	})

	t.Run("text fallback when skeleton does not fit", func(t *testing.T) {
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []any{map[string]any{
				"server": "srv", "command_name": "blob", "parameters": map[string]any{"n": 40000},
			}},
			"maxBytes": 1024,
		})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || !out[0].OK {
			t.Fatalf("ответ: %+v", out)
		}
		text, ok := out[0].Result.(string)
		if !ok {
			t.Fatalf("text-fallback result = %T, ждали строку с маркером", out[0].Result)
		}
		if len(text) > 1024 || !strings.Contains(text, "\n[обрезано: ") || !strings.HasSuffix(text, "]") {
			t.Fatalf("нет маркера text-fallback: %q", text)
		}
		data, err := os.ReadFile(dumpPath(t, text))
		if err != nil {
			t.Fatalf("дамп text-fallback: %v", err)
		}
		var dump map[string]any
		if err := json.Unmarshal(data, &dump); err != nil {
			t.Fatalf("дамп text-fallback не JSON: %v", err)
		}
		if blob, _ := dump["blob"].(string); len(blob) != 40000 {
			t.Fatalf("в дампе blob длиной %d, ждали 40000", len(blob))
		}
	})
}

// Над-лимитный веер (text-ветка jsonResult без StructuredContent): per-entry
// maxBytes 1048576 пропускает каждые ~600 КБ, но сумма двух больше потолка
// maxAllowedBytes — ответ режется текстом с маркером, дамп держит полный
// JSON-массив веера.
func TestLiveInvokeManyOversizeTextFanOutSpill(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	m := liveTestManager(t, liveAddDocsTools)
	cs := clientFor(t, m.Server())

	const n = 600_000
	res := call(t, cs, "invoke_many", map[string]any{
		"calls": []any{
			map[string]any{"server": "srv", "command_name": "big", "parameters": map[string]any{"n": n}},
			map[string]any{"server": "srv", "command_name": "big", "parameters": map[string]any{"n": n}},
		},
		"maxBytes": maxAllowedBytes,
	})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("веер text-ветки получил StructuredContent: %T", res.StructuredContent)
	}
	if len(res.Content) != 1 {
		t.Fatalf("Content элементов %d, ждали один текст", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T", res.Content[0])
	}
	text := tc.Text
	if len(text) > maxAllowedBytes {
		t.Fatalf("ответ веера %d байт больше потолка %d", len(text), maxAllowedBytes)
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 || !strings.HasSuffix(text, "]") {
		t.Fatalf("нет головы/маркера усечения веера: %q", text[:min(len(text), 160)])
	}
	if !strings.Contains(text[i:], " байт, полный ответ — ") {
		t.Fatalf("маркер не назвал полный ответ: %q", text[i:])
	}
	if json.Valid([]byte(text)) {
		t.Fatalf("усечённый текст веера оказался валидным JSON")
	}
	var parsed any
	if err := json.Unmarshal([]byte(text), &parsed); err == nil {
		t.Fatalf("усечённый текст веера разобрался как JSON: %T", parsed)
	}
	data, err := os.ReadFile(dumpPath(t, text))
	if err != nil {
		t.Fatalf("дамп веера: %v", err)
	}
	if len(data) <= maxAllowedBytes {
		t.Fatalf("дамп %d байт не больше потолка %d: усечения не было", len(data), maxAllowedBytes)
	}
	if !strings.HasPrefix(string(data), text[:i]) {
		t.Fatalf("срез не голова полного ответа веера")
	}
	var full []map[string]any
	if err := json.Unmarshal(data, &full); err != nil {
		t.Fatalf("дамп веера не JSON-массив: %v", err)
	}
	if len(full) != 2 {
		t.Fatalf("в дампе %d записей, ждали 2", len(full))
	}
	want := strings.Repeat("x", n)
	for j, entry := range full {
		if ok, _ := entry["ok"].(bool); !ok {
			t.Fatalf("full[%d].ok = %v", j, entry["ok"])
		}
		if entry["server"] != "srv" || entry["command_name"] != "big" {
			t.Fatalf("full[%d] сервер/команда: %v/%v", j, entry["server"], entry["command_name"])
		}
		got, ok := entry["result"].(string)
		if !ok || got != want {
			t.Fatalf("full[%d].result: %T длиной %d, ждали %d байт текста", j, entry["result"], len(got), n)
		}
	}
}

// Nested invoke_many: путь inner/child через runManyNested; structured-даунстрим
// под лимитом — entry.result объект structuredContent без конверта, над
// per-entry лимитом — объект с _mcprig_truncated и целыми элементами, дамп
// внешнего набора держит полный исходный объект.
func TestLiveInvokeManyNestedStructured(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)

	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{
		name: "docs",
		handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return &mcp.CallToolResult{StructuredContent: liveDocsPayload(in.N)}, nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("child")}, f)
	f.sets["inner"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("inner")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "inner/child", "command_name": "docs", "parameters": map[string]any{"n": 3}},
	}})
	if res.IsError {
		t.Fatalf("invoke_many nested: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || !out[0].OK {
		t.Fatalf("nested ответ: %+v", out)
	}
	obj, ok := out[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("nested result = %T, ждали объект structuredContent", out[0].Result)
	}
	for _, wrapper := range []string{"content", "structuredContent", "isError"} {
		if _, exists := obj[wrapper]; exists {
			t.Fatalf("nested result несёт обёртку %q", wrapper)
		}
	}
	if okv, _ := obj["ok"].(bool); !okv {
		t.Fatalf("nested result.ok = %v", obj["ok"])
	}
	if uuid, _ := obj["uuid"].(string); len(uuid) != 36 {
		t.Fatalf("nested result.uuid = %q (длина %d)", uuid, len(uuid))
	}
	items, ok := obj["items"].([]any)
	if !ok || len(items) != 3 || asInt(t, obj["total"]) != 3 {
		t.Fatalf("nested items=%v total=%v, ждали 3", obj["items"], obj["total"])
	}
	if _, exists := obj["_mcprig_truncated"]; exists {
		t.Fatalf("под лимитом nested появился _mcprig_truncated")
	}

	// Над per-entry лимитом: внешний runManyNested режет structured tree.
	res = call(t, cs, "invoke_many", map[string]any{
		"calls": []any{map[string]any{
			"server": "inner/child", "command_name": "docs", "parameters": map[string]any{"n": 60},
		}},
		"maxBytes": 1024,
	})
	if res.IsError {
		t.Fatalf("invoke_many nested over: %s", resultText(t, res))
	}
	out = manyAnswers(t, res)
	if len(out) != 1 || !out[0].OK {
		t.Fatalf("nested over ответ: %+v", out)
	}
	obj, ok = out[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("nested over result = %T, ждали объект с _mcprig_truncated", out[0].Result)
	}
	meta, ok := obj["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("nested over без _mcprig_truncated: %T", obj["_mcprig_truncated"])
	}
	orig := liveDocsPayload(60)
	origItems := orig["items"].([]any)
	items, ok = obj["items"].([]any)
	if !ok {
		t.Fatalf("nested over items = %T", obj["items"])
	}
	k := len(items)
	if k <= 0 || k >= 60 {
		t.Fatalf("nested over items = %d, ждали 0<k<60", k)
	}
	if got := asInt(t, meta["returned_items"]); got != k {
		t.Fatalf("nested returned_items = %d, ждали %d", got, k)
	}
	if got := asInt(t, meta["total_items"]); got != 60 {
		t.Fatalf("nested total_items = %d, ждали 60", got)
	}
	if obj["message"] != "获取成功" || asInt(t, obj["total"]) != 60 {
		t.Fatalf("nested данные изменены: message=%v total=%v", obj["message"], obj["total"])
	}
	for i, item := range items {
		if !sameJSON(t, item, origItems[i]) {
			t.Fatalf("nested элемент %d изменён: %s", i, compactJSON(t, item))
		}
		if uuid, _ := item.(map[string]any)["uuid"].(string); len(uuid) != 36 {
			t.Fatalf("nested UUID элемента %d длины %d", i, len(uuid))
		}
	}
	local, _ := meta["local_path"].(string)
	if local == "" {
		t.Fatalf("nested local_path пуст: %v", meta)
	}
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("nested дамп: %v", err)
	}
	var dump map[string]any
	if err := json.Unmarshal(data, &dump); err != nil {
		t.Fatalf("nested дамп не JSON-объект: %v", err)
	}
	if !sameJSON(t, dump, orig) {
		t.Fatalf("nested дамп не равен исходному structuredContent")
	}
	if got := len(dump["items"].([]any)); got != 60 {
		t.Fatalf("nested в дампе items = %d, ждали 60", got)
	}
}

// G1a: внутренний structured-ответ >1 МиБ (внутренний cap maxAllowedBytes)
// урезается внутренним набором, runManyNested обязан восстановить его через
// restoreNestedAnswer и внешний truncateValue режет уже полный объект.
func TestLiveInvokeManyNestedInnerStructuredRestore(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{
			"id":   i,
			"uuid": fmt.Sprintf("%08x-4abc-4def-89ab-%012x", i+1, i+0x100),
			"blob": strings.Repeat("s", 10000),
		}
	}
	structured := map[string]any{"items": items, "message": "ok"}
	fullCompact := compactJSON(t, structured)
	if len(fullCompact) <= maxAllowedBytes {
		t.Fatalf("фикстура %d байт не больше внутреннего cap %d", len(fullCompact), maxAllowedBytes)
	}

	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{
		name: "big",
		handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "inner-content"}},
				StructuredContent: structured,
			}, nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("child")}, f)
	f.sets["inner"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("inner")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_many", map[string]any{
		"calls": []any{map[string]any{
			"server": "inner/child", "command_name": "big",
		}},
		"maxBytes": 65536,
	})
	if res.IsError {
		t.Fatalf("invoke_many nested: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("верх веера получил StructuredContent: %T", res.StructuredContent)
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || !out[0].OK {
		t.Fatalf("nested ответ: %+v", out)
	}
	obj, ok := out[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("entry.result = %T, ждали объект structuredContent", out[0].Result)
	}
	if obj["message"] != "ok" {
		t.Fatalf("message = %v", obj["message"])
	}
	meta, ok := obj["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет внешнего _mcprig_truncated: %T", obj["_mcprig_truncated"])
	}
	if got := asInt(t, meta["original_bytes"]); got != len(fullCompact) {
		t.Fatalf("original_bytes = %d, ждали полный компакт %d (внутренний срез не восстановлен?)", got, len(fullCompact))
	}
	if got := asInt(t, meta["total_items"]); got != len(items) {
		t.Fatalf("total_items = %d, ждали %d", got, len(items))
	}
	arr, ok := obj["items"].([]any)
	if !ok {
		t.Fatalf("items = %T", obj["items"])
	}
	k := len(arr)
	if k <= 0 || k >= len(items) {
		t.Fatalf("items = %d, ждали 0<k<%d", k, len(items))
	}
	if got := asInt(t, meta["returned_items"]); got != k {
		t.Fatalf("returned_items = %d, ждали %d", got, k)
	}
	for i, elem := range arr {
		if !sameJSON(t, elem, items[i]) {
			t.Fatalf("элемент %d изменён после восстановления/усечения", i)
		}
		uuid, _ := elem.(map[string]any)["uuid"].(string)
		if len(uuid) != 36 {
			t.Fatalf("UUID элемента %d длины %d", i, len(uuid))
		}
	}
	local, _ := meta["local_path"].(string)
	if local == "" || !filepath.IsAbs(local) {
		t.Fatalf("внешний local_path = %q", local)
	}
	body, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("внешний дамп: %v", err)
	}
	// Тело внешнего дампа — полный исходный объект со всеми 200 элементами,
	// а не уже урезанный внутренним набором. Это ловит удаление
	// restoreNestedAnswer в invokemany.go:347: тогда original_bytes/total_items
	// и дамп были бы от inner-среза (k_inner элементов, без хвоста).
	if !sameJSON(t, decodeNumberJSON(t, body), structured) {
		t.Fatalf("внешний дамп %d байт не равен полному исходному structuredContent (%d байт)", len(body), len(fullCompact))
	}
	var dump map[string]any
	if err := json.Unmarshal(body, &dump); err != nil {
		t.Fatalf("внешний дамп не JSON: %v", err)
	}
	dumpItems, ok := dump["items"].([]any)
	if !ok || len(dumpItems) != len(items) {
		t.Fatalf("во внешнем дампе items = %d, ждали %d", len(dumpItems), len(items))
	}
	if !sameJSON(t, dumpItems[len(items)-1], items[len(items)-1]) {
		t.Fatalf("последний элемент дампа не равен исходному")
	}

	dumps, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("дампов %d, ждали внутренний + внешний: %v", len(dumps), err)
	}
	innerDump := ""
	for _, d := range dumps {
		if d != local {
			innerDump = d
		}
	}
	if innerDump == "" {
		t.Fatalf("внутренний дамп не найден среди %v", dumps)
	}
	innerBase := filepath.Base(innerDump)
	raw := resultText(t, res)
	if strings.Contains(raw, innerBase) {
		t.Fatalf("basename внутреннего дампа %s утёк в ответ invoke_many", innerBase)
	}
	entryJSON, err := json.Marshal(out[0].Result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(entryJSON), innerBase) {
		t.Fatalf("basename внутреннего дампа %s утёк в entry.result", innerBase)
	}
}

// G1b: text-only внутренний ответ >1 МиБ урезается внутренним набором,
// runManyNested восстанавливает полный текст, внешний truncateValue режет его
// уже целиком: внешний дамп равен полному тексту с TAIL_SENTINEL_99.
func TestLiveInvokeManyNestedInnerTextRestore(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	full := "head-" + strings.Repeat("t", 1_200_000) + "TAIL_SENTINEL_99"
	if len(full) <= maxAllowedBytes {
		t.Fatalf("фикстура %d байт не больше внутреннего cap %d", len(full), maxAllowedBytes)
	}
	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{
		name: "bigtext",
		handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}, nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("child")}, f)
	f.sets["inner"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("inner")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_many", map[string]any{
		"calls": []any{map[string]any{
			"server": "inner/child", "command_name": "bigtext",
		}},
		"maxBytes": 32768,
	})
	if res.IsError {
		t.Fatalf("invoke_many nested text: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || !out[0].OK {
		t.Fatalf("nested text ответ: %+v", out)
	}
	txt, ok := out[0].Result.(string)
	if !ok {
		t.Fatalf("entry.result = %T, ждали строку с текст-маркером", out[0].Result)
	}
	if len(txt) > 32768 {
		t.Fatalf("entry.result %d байт при maxBytes 32768", len(txt))
	}
	i := strings.Index(txt, "\n[обрезано: ")
	if i <= 0 || !strings.HasSuffix(txt, "]") {
		t.Fatalf("нет головы/маркера усечения: %q", txt[:min(len(txt), 160)])
	}
	if !strings.HasPrefix(full, txt[:i]) {
		t.Fatalf("голова не префикс полного текста")
	}
	if !strings.Contains(txt[i:], fmt.Sprintf("из %d байт", len(full))) {
		t.Fatalf("маркер не назвал полный размер %d: %q", len(full), txt[i:])
	}
	if strings.Contains(txt, "TAIL_SENTINEL_99") {
		t.Fatalf("result содержит хвост при лимите 32768")
	}
	outerPath := dumpPath(t, txt)
	body, err := os.ReadFile(outerPath)
	if err != nil {
		t.Fatalf("внешний дамп: %v", err)
	}
	if string(body) != full {
		t.Fatalf("внешний дамп %d байт != полный текст %d (восстановление не сработало?)", len(body), len(full))
	}
	if !strings.HasSuffix(string(body), "TAIL_SENTINEL_99") {
		t.Fatalf("во внешнем дампе нет TAIL_SENTINEL_99")
	}
	if strings.Contains(string(body), "[обрезано:") {
		t.Fatalf("во внешнем дампе остался маркер усечения")
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("дампов %d, ждали внутренний + внешний: %v", len(dumps), err)
	}
	for _, d := range dumps {
		if d == outerPath {
			continue
		}
		if strings.Contains(txt, filepath.Base(d)) {
			t.Fatalf("basename внутреннего дампа %s утёк в result", filepath.Base(d))
		}
	}
}

// Arbiter minor #1 (ветка C): большой text Content (>1 МиБ) + маленький
// StructuredContent без _mcprig_truncated. Внутренний набор урезает только
// текст, сохраняя StructuredContent {"ok":true}; внешний restoreNestedAnswer
// обязан вернуть полный текст и сохранить slim-объект, затем внешний
// truncateResult режет текст по maxBytes и пишет дамп с полным текстом.
func TestLiveNestedRestoreTextWithSlimStructured(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	fullText := "начало-" + strings.Repeat("L", 1_200_000) + "TAIL_C_99"
	if len(fullText) <= maxAllowedBytes {
		t.Fatalf("фикстура %d байт не больше внутреннего cap %d", len(fullText), maxAllowedBytes)
	}
	slim := map[string]any{"ok": true}
	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{
		name: "logs",
		handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: fullText}},
				StructuredContent: slim,
			}, nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("child")}, f)
	f.sets["inner"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("inner")}}, f)
	cs := clientFor(t, outer.Server())

	const maxBytes = 65536
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "inner/child", "command_name": "logs", "maxBytes": maxBytes,
	})
	if res.IsError {
		t.Fatalf("invoke_command nested: %s", resultText(t, res))
	}
	if res.StructuredContent == nil {
		t.Fatalf("StructuredContent потерян: slim-объект должен сохраниться")
	}
	slimOut, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T", res.StructuredContent)
	}
	if len(slimOut) != 1 || slimOut["ok"] != true {
		t.Fatalf("StructuredContent изменён: %#v", slimOut)
	}
	if _, exists := slimOut["_mcprig_truncated"]; exists {
		t.Fatalf("в slim StructuredContent появился _mcprig_truncated: %v", slimOut)
	}
	if len(res.Content) != 1 {
		t.Fatalf("Content элементов %d, ждали один", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T", res.Content[0])
	}
	text := tc.Text
	if len(text) > maxBytes {
		t.Fatalf("Content[0].Text %d байт при maxBytes %d", len(text), maxBytes)
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 || !strings.HasSuffix(text, "]") {
		t.Fatalf("нет головы/маркера усечения: %q", text[:min(len(text), 160)])
	}
	if !strings.HasPrefix(fullText, text[:i]) {
		t.Fatalf("голова не префикс полного текста")
	}
	if !strings.Contains(text[i:], fmt.Sprintf("из %d байт", len(fullText))) {
		t.Fatalf("маркер не назвал полный размер %d: %q", len(fullText), text[i:])
	}
	if strings.Contains(text, "TAIL_C_99") {
		t.Fatalf("Content содержит хвост при maxBytes %d", maxBytes)
	}
	outerPath := dumpPath(t, text)
	body, err := os.ReadFile(outerPath)
	if err != nil {
		t.Fatalf("внешний дамп: %v", err)
	}
	// Равенство полному тексту ловит потерю ветки C: без restoreNestedAnswer
	// внешний дамп содержал бы уже inner-срез с внутренним маркером и без
	// TAIL_C_99 (и маркер назвал бы len(innerCut), а не len(fullText)).
	if string(body) != fullText {
		t.Fatalf("внешний дамп %d байт != полный текст %d (ветка C не восстановлена?)", len(body), len(fullText))
	}
	if !strings.HasSuffix(string(body), "TAIL_C_99") || strings.Contains(string(body), "[обрезано:") {
		t.Fatalf("во внешнем дампе не полный текст с TAIL_C_99")
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("дампов %d, ждали внутренний + внешний: %v", len(dumps), err)
	}
	for _, d := range dumps {
		if d == outerPath {
			continue
		}
		if strings.Contains(text, filepath.Base(d)) {
			t.Fatalf("basename внутреннего дампа %s утёк в ответ", filepath.Base(d))
		}
	}
}
