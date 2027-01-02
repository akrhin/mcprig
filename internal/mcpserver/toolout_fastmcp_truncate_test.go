package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

const (
	fmcpArrayLen     = 300
	fmcpNestedLen    = 300
	fmcpGiantElement = 40000
	fmcpTextCutMeta  = "mcprig/tool-out"
)

func fmcpUUID(i int) string {
	return fmt.Sprintf("%08x-%04x-4abc-9def-%012x", i+1, i, i+1000)
}

func fmcpArrayItems(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{
			"id":        fmcpUUID(i),
			"name_path": fmt.Sprintf("pkg/symbol-%03d", i),
			"path":      fmt.Sprintf("/var/lib/example/src/file-%03d.go", i),
			"text":      strings.Repeat("q", 110) + fmt.Sprintf("%03d", i),
		}
	}
	return items
}

func fmcpNestedItems(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{
			"id":    fmcpUUID(i),
			"index": i,
			"pad":   strings.Repeat("n", 120),
		}
	}
	return items
}

func fmcpNestedObject(n int) map[string]any {
	return map[string]any{"nested": fmcpNestedItems(n), "keep": "value"}
}

func fmcpWrapCompact(t *testing.T, inner any) (string, []byte) {
	t.Helper()
	raw, err := json.Marshal(inner)
	if err != nil {
		t.Fatalf("marshal inner: %v", err)
	}
	compact, err := json.Marshal(map[string]any{"result": string(raw)})
	if err != nil {
		t.Fatalf("marshal wrapper: %v", err)
	}
	return string(raw), compact
}

func fmcpUpstream() func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		withN := map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer"}}}
		parseN := func(req *mcp.CallToolRequest) int {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return in.N
		}
		add := func(name string, schema any, fn func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)) {
			s.AddTool(&mcp.Tool{Name: name, InputSchema: schema}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return fn(req)
			})
		}
		add("fastmcp-array", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw, err := json.Marshal(fmcpArrayItems(parseN(req)))
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": string(raw)},
			}, nil
		})
		add("fastmcp-nonjson", withN, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": strings.Repeat("plain log line ", 3000)},
			}, nil
		})
		add("fastmcp-nested", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw, err := json.Marshal(fmcpNestedObject(parseN(req)))
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": string(raw)},
			}, nil
		})
		add("fastmcp-giant", withN, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw, err := json.Marshal([]any{strings.Repeat("z", fmcpGiantElement)})
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": string(raw)},
			}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(ctx, st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(ctx, ct, nil)
	}
}

func fmcpClient(t *testing.T) *mcp.ClientSession {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("s")}}, "test", nil)
	up := fmcpUpstream()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	return clientFor(t, m.Server())
}

func fmcpMarker(t *testing.T, sc map[string]any) map[string]any {
	t.Helper()
	meta, ok := sc[truncatedMarker].(map[string]any)
	if !ok {
		t.Fatalf("нет %s в %#v", truncatedMarker, sc)
	}
	return meta
}

func fmcpDecodeInto(t *testing.T, raw string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		t.Fatalf("result не JSON: %v (%q)", err, raw)
	}
}

func fmcpCheckResultJSON(t *testing.T, sc map[string]any, text string, limit int) {
	t.Helper()
	if len(text) > limit {
		t.Fatalf("content[0].text %d байт при maxBytes %d", len(text), limit)
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("content[0].text не JSON: %q", text)
	}
	want, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("marshal StructuredContent: %v", err)
	}
	if string(want) != text {
		t.Fatalf("content[0].text != json.Marshal(StructuredContent):\n text=%s\n marshal=%s", text, want)
	}
}

// F-02: FastMCP {"result":"<json array>"} over maxBytes shrinks the inner array
// to a prefix of untouched elements, keeps the outer wrapper shape, puts one
// marker on the outer root and spills the full original compact wrapper.
func TestFastMCPTruncateArray(t *testing.T) {
	_, origCompact := fmcpWrapCompact(t, fmcpArrayItems(fmcpArrayLen))
	var want []any
	fmcpDecodeInto(t, string(mustResultField(t, origCompact)), &want)

	for _, maxBytes := range []int{0, defaultMaxBytes, 8000} {
		limit := maxBytes
		if limit == 0 {
			limit = defaultMaxBytes
		}
		t.Run(fmt.Sprintf("max=%d", maxBytes), func(t *testing.T) {
			t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
			cs := fmcpClient(t)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "fastmcp-array",
				"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": maxBytes,
			})
			if res.IsError {
				t.Fatalf("invoke_command: %s", resultText(t, res))
			}
			sc, ok := res.StructuredContent.(map[string]any)
			if !ok {
				t.Fatalf("StructuredContent не map: %T %#v", res.StructuredContent, res.StructuredContent)
			}
			if len(sc) != 2 {
				t.Fatalf("StructuredContent ключей %d, ждали result и %s: %#v", len(sc), truncatedMarker, sc)
			}
			resultStr, ok := sc["result"].(string)
			if !ok {
				t.Fatalf("result не строка: %T", sc["result"])
			}
			if strings.Contains(resultStr, truncatedMarker) {
				t.Fatalf("внутри result есть внутренний %s: %.200s", truncatedMarker, resultStr)
			}
			var keptItems []any
			fmcpDecodeInto(t, resultStr, &keptItems)
			if len(keptItems) == 0 || len(keptItems) >= fmcpArrayLen {
				t.Fatalf("result элементов %d, ждали 0 < k < %d", len(keptItems), fmcpArrayLen)
			}
			if !reflect.DeepEqual(keptItems, want[:len(keptItems)]) {
				t.Fatalf("элементы result не совпали с исходным префиксом")
			}
			for i, elem := range keptItems {
				id, _ := elem.(map[string]any)["id"].(string)
				if len(id) != 36 {
					t.Fatalf("элемент %d: UUID длины %d: %q", i, len(id), id)
				}
			}

			meta := fmcpMarker(t, sc)
			wantKeys := map[string]bool{"original_bytes": true, "returned_items": true, "total_items": true, "ref": true, "local_path": true}
			if len(meta) != len(wantKeys) {
				t.Fatalf("поля метаданных: %#v", meta)
			}
			for k := range meta {
				if !wantKeys[k] {
					t.Fatalf("лишнее поле метаданных %q", k)
				}
			}
			if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
				t.Fatalf("original_bytes = %d, ждали %d", got, len(origCompact))
			}
			if got := asInt(t, meta["total_items"]); got != fmcpArrayLen {
				t.Fatalf("total_items = %d, ждали %d", got, fmcpArrayLen)
			}
			if got := asInt(t, meta["returned_items"]); got != len(keptItems) {
				t.Fatalf("returned_items = %d, ждали %d", got, len(keptItems))
			}
			localPath, _ := meta["local_path"].(string)
			if localPath == "" {
				t.Fatalf("local_path пуст: %#v", meta)
			}
			_, token := ownerParts(t, localPath)
			if ref, _ := meta["ref"].(string); ref != localPath+"?t="+token {
				t.Fatalf("ref = %q, ждали %q", meta["ref"], localPath+"?t="+token)
			}
			spill, err := os.ReadFile(localPath)
			if err != nil {
				t.Fatalf("local_path не читается: %v", err)
			}
			if string(spill) != string(origCompact) {
				t.Fatalf("спил %d байт не равен полному исходному compact %d", len(spill), len(origCompact))
			}
			var spillWrap map[string]any
			if err := json.Unmarshal(spill, &spillWrap); err != nil {
				t.Fatalf("спил не JSON-объект: %v", err)
			}
			spillResult, _ := spillWrap["result"].(string)
			var spillItems []any
			fmcpDecodeInto(t, spillResult, &spillItems)
			if len(spillItems) != fmcpArrayLen || !reflect.DeepEqual(spillItems, want) {
				t.Fatalf("в спиле не все исходные элементы: len=%d", len(spillItems))
			}

			text := resultText(t, res)
			fmcpCheckResultJSON(t, sc, text, limit)

			// Максимальность: ещё один элемент уже не влезает.
			next := map[string]any{}
			for k, v := range sc {
				next[k] = v
			}
			nextMeta := map[string]any{}
			for k, v := range meta {
				nextMeta[k] = v
			}
			nextMeta["returned_items"] = len(keptItems) + 1
			next[truncatedMarker] = nextMeta
			nextRaw, err := json.Marshal(want[:len(keptItems)+1])
			if err != nil {
				t.Fatal(err)
			}
			next["result"] = string(nextRaw)
			bigger, err := json.Marshal(next)
			if err != nil {
				t.Fatal(err)
			}
			if len(bigger) <= limit {
				t.Fatalf("префикс не максимален: с %d элементами %d байт ≤ %d", len(keptItems)+1, len(bigger), limit)
			}
		})
	}
}

func mustResultField(t *testing.T, compact []byte) []byte {
	t.Helper()
	var wrap map[string]string
	if err := json.Unmarshal(compact, &wrap); err != nil {
		t.Fatalf("wrapper не объект строк: %v", err)
	}
	return []byte(wrap["result"])
}

// F-02 envelope:true: data unwraps to a clean array (not the wrapper map), the
// marker moves out of data but truncated stays true, and the envelope keeps its
// 7 keys.
func TestFastMCPTruncateEnvelopeArray(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	const maxBytes = 8000
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-array",
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": maxBytes, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["ok"] != true || env["truncated"] != true {
		t.Fatalf("ok=%v truncated=%v, ждали true/true: %v", env["ok"], env["truncated"], env)
	}
	if len(env) != 9 {
		t.Fatalf("успешный конверт должен иметь 9 ключей: %v", env)
	}
	data, ok := env["data"].([]any)
	if !ok {
		t.Fatalf("envelope.data не массив: %T %#v", env["data"], env["data"])
	}
	var want []any
	fmcpDecodeInto(t, string(mustResultField(t, mustCompact(t, fmcpArrayItems(fmcpArrayLen)))), &want)
	if len(data) == 0 || len(data) >= fmcpArrayLen || !reflect.DeepEqual(data, want[:len(data)]) {
		t.Fatalf("envelope.data не равен исходному префиксу: len=%d (%T %#v)", len(data), data, data)
	}
	envText, _ := env["text"].(string)
	if len(envText) > maxBytes || !json.Valid([]byte(envText)) {
		t.Fatalf("envelope.text не компактный JSON в пределах maxBytes: len=%d", len(envText))
	}
	var truncatedWrap map[string]any
	if err := json.Unmarshal([]byte(envText), &truncatedWrap); err != nil {
		t.Fatalf("envelope.text не JSON: %v", err)
	}
	if _, ok := truncatedWrap[truncatedMarker]; !ok {
		t.Fatalf("envelope.text без корневого маркера: %.200s", envText)
	}
	var shipped []any
	fmcpDecodeInto(t, truncatedWrap["result"].(string), &shipped)
	if len(shipped) != len(data) {
		t.Fatalf("envelope.text result %d элементов, data %d", len(shipped), len(data))
	}
}

func mustCompact(t *testing.T, inner any) []byte {
	t.Helper()
	_, compact := fmcpWrapCompact(t, inner)
	return compact
}

// F-02 nested object: {"result":"{\"nested\":[...]}"} shrinks arrays inside the
// decoded object and keeps the outer wrapper; envelope.data for a map keeps
// _mcprig_truncated inside data.
func TestFastMCPTruncateNestedObject(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	origInner, origCompact := fmcpWrapCompact(t, fmcpNestedObject(fmcpNestedLen))
	var origObj map[string]any
	fmcpDecodeInto(t, origInner, &origObj)
	origNested := origObj["nested"].([]any)

	for _, maxBytes := range []int{defaultMaxBytes, 8000} {
		t.Run(fmt.Sprintf("max=%d", maxBytes), func(t *testing.T) {
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "fastmcp-nested",
				"parameters": map[string]any{"n": fmcpNestedLen}, "maxBytes": maxBytes,
			})
			if res.IsError {
				t.Fatalf("invoke_command: %s", resultText(t, res))
			}
			sc, ok := res.StructuredContent.(map[string]any)
			if !ok || len(sc) != 2 {
				t.Fatalf("StructuredContent: %T %#v", res.StructuredContent, res.StructuredContent)
			}
			resultStr, ok := sc["result"].(string)
			if !ok {
				t.Fatalf("result не строка: %T", sc["result"])
			}
			if strings.Contains(resultStr, truncatedMarker) {
				t.Fatalf("внутри result есть внутренний %s: %.200s", truncatedMarker, resultStr)
			}
			var gotObj map[string]any
			fmcpDecodeInto(t, resultStr, &gotObj)
			if gotObj["keep"] != "value" {
				t.Fatalf("keep потерян/изменён: %#v", gotObj["keep"])
			}
			gotNested, ok := gotObj["nested"].([]any)
			if !ok || len(gotNested) == 0 || len(gotNested) >= fmcpNestedLen {
				t.Fatalf("nested не усечён: %T len=%d", gotObj["nested"], len(gotNested))
			}
			if !reflect.DeepEqual(gotNested, origNested[:len(gotNested)]) {
				t.Fatalf("элементы nested не совпали с исходным префиксом")
			}
			meta := fmcpMarker(t, sc)
			if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
				t.Fatalf("original_bytes = %d, ждали %d", got, len(origCompact))
			}
			if got := asInt(t, meta["total_items"]); got != fmcpNestedLen {
				t.Fatalf("total_items = %d, ждали %d", got, fmcpNestedLen)
			}
			if got := asInt(t, meta["returned_items"]); got != len(gotNested) {
				t.Fatalf("returned_items = %d, ждали %d", got, len(gotNested))
			}
			spill, err := os.ReadFile(meta["local_path"].(string))
			if err != nil || string(spill) != string(origCompact) {
				t.Fatalf("спил не полный: err=%v len=%d", err, len(spill))
			}
			text := resultText(t, res)
			fmcpCheckResultJSON(t, sc, text, maxBytes)
		})
	}

	t.Run("envelope map keeps marker in data", func(t *testing.T) {
		const maxBytes = 8000
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "fastmcp-nested",
			"parameters": map[string]any{"n": fmcpNestedLen}, "maxBytes": maxBytes, "envelope": true,
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		env := envelopeOf(t, res)
		if env["ok"] != true || env["truncated"] != true || len(env) != 9 {
			t.Fatalf("envelope: ok=%v truncated=%v keys=%d", env["ok"], env["truncated"], len(env))
		}
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope.data не map: %T %#v", env["data"], env["data"])
		}
		if data["keep"] != "value" {
			t.Fatalf("keep потерян: %#v", data["keep"])
		}
		meta, ok := data[truncatedMarker].(map[string]any)
		if !ok {
			t.Fatalf("в data нет %s: %#v", truncatedMarker, data)
		}
		nested, ok := data["nested"].([]any)
		if !ok || len(nested) == 0 || len(nested) >= fmcpNestedLen {
			t.Fatalf("data.nested не усечён: %T len=%d", data["nested"], len(nested))
		}
		if got := asInt(t, meta["returned_items"]); got != len(nested) {
			t.Fatalf("returned_items = %d, ждали %d", got, len(nested))
		}
		if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
			t.Fatalf("original_bytes = %d, ждали %d", got, len(origCompact))
		}
		if got := asInt(t, meta["total_items"]); got != fmcpNestedLen {
			t.Fatalf("total_items = %d, ждали %d", got, fmcpNestedLen)
		}
		envText, _ := env["text"].(string)
		if len(envText) > maxBytes || !json.Valid([]byte(envText)) {
			t.Fatalf("envelope.text не JSON в пределах maxBytes: len=%d valid=%v", len(envText), json.Valid([]byte(envText)))
		}
		if !sameJSON(t, nested, origNested[:len(nested)]) {
			t.Fatalf("элементы data.nested не совпали с исходным префиксом")
		}
	})
}

// F-02 non-JSON result string: no panic, honest 0017 text cut with nil
// StructuredContent and the full wrapper in the spill.
func TestFastMCPTruncateNonJSONResultTextBranch(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	const maxBytes = 8000
	rawText := strings.Repeat("plain log line ", 3000)
	origCompact, err := json.Marshal(map[string]any{"result": rawText})
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-nonjson",
		"parameters": map[string]any{}, "maxBytes": maxBytes,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("не-JSON result не должен давать StructuredContent: %#v", res.StructuredContent)
	}
	text := resultText(t, res)
	if len(text) > maxBytes || !utf8.ValidString(text) || !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("текстовая ветка: len=%d valid=%v %q", len(text), utf8.ValidString(text), text)
	}
	path := dumpPath(t, text)
	spill, err := os.ReadFile(path)
	if err != nil || len(spill) != len(origCompact) {
		t.Fatalf("спил не полный: err=%v len=%d, ждали %d", err, len(spill), len(origCompact))
	}
	var wrap map[string]any
	if err := json.Unmarshal(spill, &wrap); err != nil {
		t.Fatalf("спил не JSON: %v", err)
	}
	if got, _ := wrap["result"].(string); got != rawText {
		t.Fatalf("в спиле потерян полный result: len=%d", len(got))
	}
	if _, ok := res.Meta[fmcpTextCutMeta]; !ok {
		t.Fatalf("на text-cut нет %s в _meta: %#v", fmcpTextCutMeta, res.Meta)
	}
	info, ok := res.Meta[fmcpTextCutMeta].(map[string]any)
	if !ok {
		t.Fatalf("%s не объект: %T", fmcpTextCutMeta, res.Meta[fmcpTextCutMeta])
	}
	if got := asInt(t, info["original_bytes"]); got != len(origCompact) {
		t.Fatalf("_meta original_bytes = %d, ждали %d", got, len(origCompact))
	}
	local, _ := info["local_path"].(string)
	if local == "" {
		t.Fatalf("_meta без local_path: %#v", info)
	}
	spillByMeta, err := os.ReadFile(local)
	if err != nil || string(spillByMeta) != string(origCompact) {
		t.Fatalf("файл local_path не полный: err=%v len=%d ждали %d", err, len(spillByMeta), len(origCompact))
	}
	// Соседний JSON-обёрнутый ответ обязан идти структурным путём, а не
	// превращаться в текст: тогда это именно не-JSON fallback, не общий отказ.
	okRes := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-array",
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": maxBytes,
	})
	if okRes.IsError || okRes.StructuredContent == nil {
		t.Fatalf("JSON-обёртка ушла в fallback при maxBytes %d: %#v", maxBytes, okRes.StructuredContent)
	}
}

// F-02 giant single element: element is never cut; result is [] with
// returned_items:0 and the full element lives in the spill.
func TestFastMCPTruncateGiantElement(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	const maxBytes = 8000
	_, origCompact := fmcpWrapCompact(t, []any{strings.Repeat("z", fmcpGiantElement)})
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-giant",
		"parameters": map[string]any{}, "maxBytes": maxBytes,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	sc, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent не map: %T %#v", res.StructuredContent, res.StructuredContent)
	}
	if sc["result"] != "[]" {
		t.Fatalf("result = %q, ждали []", sc["result"])
	}
	meta := fmcpMarker(t, sc)
	if asInt(t, meta["returned_items"]) != 0 || asInt(t, meta["total_items"]) != 1 {
		t.Fatalf("счётчики: %#v", meta)
	}
	if asInt(t, meta["original_bytes"]) != len(origCompact) {
		t.Fatalf("original_bytes = %v, ждали %d", meta["original_bytes"], len(origCompact))
	}
	spill, err := os.ReadFile(meta["local_path"].(string))
	if err != nil || string(spill) != string(origCompact) {
		t.Fatalf("спил не полный: err=%v len=%d", err, len(spill))
	}
	var wrap map[string]any
	if err := json.Unmarshal(spill, &wrap); err != nil {
		t.Fatalf("спил не JSON: %v", err)
	}
	var full []any
	fmcpDecodeInto(t, wrap["result"].(string), &full)
	if len(full) != 1 || full[0] != strings.Repeat("z", fmcpGiantElement) {
		t.Fatalf("гигантский элемент в спиле повреждён: len=%d", len(full))
	}
	fmcpCheckResultJSON(t, sc, resultText(t, res), maxBytes)
}

// F-02 tiny maxBytes below the skeleton size: fall back to the 0017 text cut.
func TestFastMCPTruncateTinyLimitTextFallback(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	_, origCompact := fmcpWrapCompact(t, fmcpArrayItems(fmcpArrayLen))
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-array",
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": 256,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("крошечный лимит дал StructuredContent: %#v", res.StructuredContent)
	}
	text := resultText(t, res)
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 || !strings.HasSuffix(text, "]") {
		t.Fatalf("ждали голову и честный маркер: %q", text)
	}
	if len(text) > 256 || !strings.HasPrefix(string(origCompact), text[:i]) {
		t.Fatalf("голова %d байт не префикс спилла при maxBytes 256: %.120q", i, text[:i])
	}
	spill, err := os.ReadFile(dumpPath(t, text))
	if err != nil || len(spill) != len(origCompact) {
		t.Fatalf("спил не полный: err=%v len=%d, ждали %d", err, len(spill), len(origCompact))
	}
	info, ok := res.Meta[fmcpTextCutMeta].(map[string]any)
	if !ok {
		t.Fatalf("нет %s в _meta: %#v", fmcpTextCutMeta, res.Meta)
	}
	if got := asInt(t, info["original_bytes"]); got != len(origCompact) {
		t.Fatalf("_meta original_bytes = %d, ждали %d", got, len(origCompact))
	}
	if got := asInt(t, info["kept_bytes"]); got != i {
		t.Fatalf("_meta kept_bytes = %d, ждали %d (голова до маркера)", got, i)
	}
	local, _ := info["local_path"].(string)
	if local == "" {
		t.Fatalf("_meta без local_path: %#v", info)
	}
	spillByMeta, err := os.ReadFile(local)
	if err != nil || string(spillByMeta) != string(origCompact) {
		t.Fatalf("файл local_path не полный: err=%v len=%d ждали %d", err, len(spillByMeta), len(origCompact))
	}
	// С нормальным лимитом тот же ответ обязан дать структурный срез.
	okRes := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-array",
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": 8000,
	})
	if okRes.IsError || okRes.StructuredContent == nil {
		t.Fatalf("при maxBytes 8000 ожидался структурный срез: %#v", okRes.StructuredContent)
	}
}

// F-02 Windows path with backslashes in ref/local_path: JSON stays valid and
// the escaped backslashes are counted in maxBytes.
func TestFastMCPTruncateWindowsPathStaysValid(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	base := `C:\Users\runneradmin\AppData\Local\Temp\` + strings.Repeat("p", 80)
	m := toolOutManager(base, "")
	items := fmcpArrayItems(60)
	rawInner, _ := json.Marshal(items)
	var want []any
	fmcpDecodeInto(t, string(rawInner), &want)
	res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": string(rawInner)}}
	const maxBytes = 1500
	out, err := m.truncateStructuredResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatalf("truncateStructuredResult: %v", err)
	}
	text := out.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes || !json.Valid([]byte(text)) {
		t.Fatalf("структурный срез %d байт при maxBytes %d: %q", len(text), maxBytes, text)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("срез не JSON: %v (%q)", err, text)
	}
	if _, ok := parsed["result"].(string); !ok {
		t.Fatalf("потерян result: %.200s", text)
	}
	meta := fmcpMarker(t, parsed)
	ref, _ := meta["ref"].(string)
	wantBase := base + "/tool-out/"
	if !strings.HasPrefix(ref, wantBase) {
		t.Fatalf("ref не содержит Windows-базу %q: %q", wantBase, ref)
	}
	local, _ := meta["local_path"].(string)
	if local == "" {
		t.Fatalf("нет local_path: %#v", meta)
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("local_path не существует: %v", err)
	}
	var got []any
	fmcpDecodeInto(t, parsed["result"].(string), &got)
	if len(got) == 0 || len(got) >= len(want) || !reflect.DeepEqual(got, want[:len(got)]) {
		t.Fatalf("result не исходный префикс: len=%d", len(got))
	}
	fmcpCheckResultJSON(t, parsed, text, maxBytes)
}

// F-02 parity: invoke_command and a single-element invoke_many batch expose the
// same wrapper shape and the same inner valid JSON for the FastMCP answer.
func TestFastMCPTruncateInvokeManyParity(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	cs := fmcpClient(t)
	const maxBytes = 8000
	cmdRes := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fastmcp-array",
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": maxBytes,
	})
	if cmdRes.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, cmdRes))
	}
	manyRes := call(t, cs, "invoke_many", map[string]any{
		"maxBytes": maxBytes,
		"calls": []any{map[string]any{
			"server": "s", "command_name": "fastmcp-array",
			"parameters": map[string]any{"n": fmcpArrayLen},
		}},
	})
	if manyRes.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, manyRes))
	}
	many := manyAnswers(t, manyRes)
	if len(many) != 1 || !many[0].OK {
		t.Fatalf("invoke_many ответ: %+v", many)
	}
	cmdSC, ok := cmdRes.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("invoke_command StructuredContent: %T", cmdRes.StructuredContent)
	}
	manySC, ok := many[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("invoke_many result не map: %T %#v", many[0].Result, many[0].Result)
	}
	cmdResult, _ := cmdSC["result"].(string)
	manyResultStr, _ := manySC["result"].(string)
	if cmdResult == "" || cmdResult != manyResultStr {
		t.Fatalf("result расходятся:\ncmd=%q\nmany=%q", cmdResult, manyResultStr)
	}
	var arr []any
	fmcpDecodeInto(t, cmdResult, &arr)
	if len(arr) == 0 || len(arr) >= fmcpArrayLen {
		t.Fatalf("result элементов %d", len(arr))
	}
	normalize := func(sc map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range sc {
			if k == truncatedMarker {
				meta := map[string]any{}
				for mk, mv := range v.(map[string]any) {
					if mk == "ref" || mk == "local_path" {
						continue
					}
					meta[mk] = mv
				}
				out[k] = meta
				continue
			}
			out[k] = v
		}
		return out
	}
	if !sameJSON(t, normalize(cmdSC), normalize(manySC)) {
		t.Fatalf("форма result расходится:\ncmd=%#v\nmany=%#v", cmdSC, manySC)
	}
}

// F-10: a text cut carries a machine-readable spill pointer in _meta
// ("mcprig/tool-out"), preserved by envelopeResult without adding envelope keys.
func TestTextCutMetaExposesSpillPointer(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	m := New(&config.Config{}, "test", nil)
	defer func() { _ = m.Close() }()
	const total = 5000
	const maxBytes = 1000
	res := textResult(total)
	out, err := m.truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := out.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes {
		t.Fatalf("text-cut %d байт при maxBytes %d", len(text), maxBytes)
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i < 0 {
		t.Fatalf("нет маркера: %q", text)
	}
	kept := len(text[:i])
	if !strings.Contains(text, fmt.Sprintf("[обрезано: %d из %d байт, ", kept, total)) {
		t.Fatalf("размеры маркера не совпали с kept=%d total=%d: %q", kept, total, text)
	}
	raw, ok := out.Meta[fmcpTextCutMeta]
	if !ok {
		t.Fatalf("нет %s в _meta: %#v", fmcpTextCutMeta, out.Meta)
	}
	info, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("%s не объект: %T", fmcpTextCutMeta, raw)
	}
	if asInt(t, info["original_bytes"]) != total {
		t.Fatalf("original_bytes = %v, ждали %d", info["original_bytes"], total)
	}
	if asInt(t, info["kept_bytes"]) != kept {
		t.Fatalf("kept_bytes = %v, ждали %d", info["kept_bytes"], kept)
	}
	localPath, _ := info["local_path"].(string)
	if localPath == "" {
		t.Fatalf("нет local_path: %#v", info)
	}
	_, token := ownerParts(t, localPath)
	if ref, _ := info["ref"].(string); ref != localPath+"?t="+token {
		t.Fatalf("ref = %q, ждали %q", info["ref"], localPath+"?t="+token)
	}
	spill, err := os.ReadFile(localPath)
	if err != nil || len(spill) != total {
		t.Fatalf("спил: err=%v len=%d, ждали %d", err, len(spill), total)
	}
	if res.Meta != nil {
		t.Fatalf("Meta оригинала мутирована: %#v", res.Meta)
	}

	envRes := m.envelopeResult("s", "big-text", time.Now(), out, nil)
	if envRes == nil {
		t.Fatal("envelopeResult вернул nil")
	}
	envMeta, ok := envRes.Meta[fmcpTextCutMeta]
	if !ok {
		t.Fatalf("envelope потерял %s: %#v", fmcpTextCutMeta, envRes.Meta)
	}
	if !reflect.DeepEqual(envMeta, info) {
		t.Fatalf("envelope._meta.%s изменён: %#v != %#v", fmcpTextCutMeta, envMeta, info)
	}
	envSC, ok := envRes.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("envelope StructuredContent: %T", envRes.StructuredContent)
	}
	if len(envSC) != 10 {
		t.Fatalf("envelope должен иметь 10 ключей: %v", envSC)
	}
	if !reflect.DeepEqual(envSC["tool_out"], info) {
		t.Fatalf("envelope.tool_out != _meta pointer: %#v != %#v", envSC["tool_out"], info)
	}
}

func fmcpToolOutInfo(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	info, ok := res.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		t.Fatalf("нет %s в _meta: %#v", toolOutMetaKey, res.Meta)
	}
	return info
}

// F-02 (T1): 1000 arrays x 5 elements in a FastMCP object wrapper must be cut
// with O(1) full serializations (skeleton + final + at most two trims), not
// one build per binary-search step; content, counts and spill stay exact.
func TestFastMCPTruncateMapLinearBuilds(t *testing.T) {
	const arrays = 1000
	const perArray = 5
	const maxBytes = 24000
	inner := make(map[string]any, arrays+2)
	inner["keep"] = "scalar-value"
	inner["count"] = arrays
	for i := 0; i < arrays; i++ {
		items := make([]any, perArray)
		for j := range items {
			items[j] = map[string]any{
				"path": fmt.Sprintf("file_%04d", i),
				"line": j,
				"text": strings.Repeat("x", 40),
			}
		}
		inner[fmt.Sprintf("file_%04d", i)] = items
	}
	innerRaw, compact := fmcpWrapCompact(t, inner)
	if len(compact) <= maxBytes {
		t.Fatalf("исходник %d байт, ждали больше maxBytes %d", len(compact), maxBytes)
	}

	builds := 0
	root, out, ok, err := fitFastMCPWrap(context.Background(), compact, maxBytes, "", "", func() { builds++ })
	if err != nil || !ok {
		t.Fatalf("fitFastMCPWrap: ok=%v err=%v", ok, err)
	}
	// Measure counts full builds only: 1 skeleton + 1 final + ≤2 boundary
	// trims = max 4 (normally 2). The old map path built once per array per
	// binary-search step (~3000 builds at A=1000).
	if builds < 2 || builds > 4 {
		t.Fatalf("полных build %d, ждали 2..4 (не O(A*log L)); A=%d", builds, arrays)
	}
	if !json.Valid(out) || len(out) > maxBytes {
		t.Fatalf("out: valid=%v len=%d > %d", json.Valid(out), len(out), maxBytes)
	}
	marshaled, err := json.Marshal(root)
	if err != nil || string(marshaled) != string(out) {
		t.Fatalf("json.Marshal(StructuredContent) != out: err=%v", err)
	}
	resultStr, ok := root["result"].(string)
	if !ok || !json.Valid([]byte(resultStr)) {
		t.Fatalf("result не строка JSON: %T", root["result"])
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(resultStr), &got); err != nil {
		t.Fatalf("result не JSON-объект: %v", err)
	}
	if len(got) != arrays+2 {
		t.Fatalf("ключей в result %d, ждали %d", len(got), arrays+2)
	}
	if got["keep"] != "scalar-value" || asInt(t, got["count"]) != arrays {
		t.Fatalf("скаляры повреждены: keep=%v count=%v", got["keep"], got["count"])
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(innerRaw), &want); err != nil {
		t.Fatal(err)
	}
	returned := 0
	nonEmpty := 0
	for i := 0; i < arrays; i++ {
		key := fmt.Sprintf("file_%04d", i)
		arr, ok := got[key].([]any)
		if !ok {
			t.Fatalf("%s не массив: %T", key, got[key])
		}
		if len(arr) > perArray {
			t.Fatalf("%s длиннее исходного: %d", key, len(arr))
		}
		wantArr, ok := want[key].([]any)
		if !ok {
			t.Fatalf("в исходнике %s не массив", key)
		}
		if !reflect.DeepEqual(arr, wantArr[:len(arr)]) {
			t.Fatalf("%s не исходный префикс (элементы урезаны или изменены)", key)
		}
		returned += len(arr)
		if len(arr) > 0 {
			nonEmpty++
		}
	}
	if nonEmpty == 0 || nonEmpty == arrays {
		t.Fatalf("ждали смесь непустых и пустых массивов, непустых %d из %d", nonEmpty, arrays)
	}
	meta, ok := root[truncatedMarker].(map[string]any)
	if !ok {
		t.Fatalf("нет маркера %s: %#v", truncatedMarker, root[truncatedMarker])
	}
	if asInt(t, meta["original_bytes"]) != len(compact) ||
		asInt(t, meta["total_items"]) != arrays*perArray ||
		asInt(t, meta["returned_items"]) != returned {
		t.Fatalf("метаданные %#v, ждали original=%d total=%d returned=%d",
			meta, len(compact), arrays*perArray, returned)
	}

	// Production path: same wrapper through truncateResult spills the full
	// original wrapper and returns the same valid capped JSON.
	dumpDir(t, t.TempDir())
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": innerRaw}}
	cut, err := m.truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	sc, ok := cut.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent не map: %T", cut.StructuredContent)
	}
	cutText := resultText(t, cut)
	if len(cutText) > maxBytes || !json.Valid([]byte(cutText)) {
		t.Fatalf("content text: len=%d valid=%v", len(cutText), json.Valid([]byte(cutText)))
	}
	runtimeMeta := fmcpMarker(t, sc)
	if asInt(t, runtimeMeta["original_bytes"]) != len(compact) ||
		asInt(t, runtimeMeta["total_items"]) != arrays*perArray {
		t.Fatalf("runtime метаданные: %#v", runtimeMeta)
	}
	local, _ := runtimeMeta["local_path"].(string)
	if local == "" {
		t.Fatalf("нет local_path в %#v", runtimeMeta)
	}
	spill, err := os.ReadFile(local)
	if err != nil || string(spill) != string(compact) {
		t.Fatalf("спил: err=%v len=%d ждали %d", err, len(spill), len(compact))
	}
	var spillWrap map[string]any
	if err := json.Unmarshal(spill, &spillWrap); err != nil {
		t.Fatalf("спил не JSON: %v", err)
	}
	if _, ok := spillWrap["result"].(string); !ok || len(spillWrap) != 1 {
		t.Fatalf("спил не полная обёртка: %#v", spillWrap)
	}
}

// F-02 (T1): an already canceled context stops the FastMCP search at once and
// falls back to the honest text cut with the full wrapper spilled.
func TestFastMCPTruncateCanceledContext(t *testing.T) {
	inner := make(map[string]any, 40)
	for i := 0; i < 40; i++ {
		items := make([]any, 5)
		for j := range items {
			items[j] = map[string]any{"path": fmt.Sprintf("file_%04d", i), "line": j}
		}
		inner[fmt.Sprintf("file_%04d", i)] = items
	}
	innerRaw, compact := fmcpWrapCompact(t, inner)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	builds := 0
	root, out, ok, err := fitFastMCPWrap(ctx, compact, 1000, "", "", func() { builds++ })
	if err != nil || ok || root != nil || out != nil {
		t.Fatalf("отменённый ctx: root=%v out=%v ok=%v err=%v", root, out, ok, err)
	}
	if builds != 0 {
		t.Fatalf("на отменённом ctx сделано %d build", builds)
	}

	dumpDir(t, t.TempDir())
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": innerRaw}}
	cut, err := m.truncateResult(ctx, res, 1000)
	if err != nil || cut == nil {
		t.Fatalf("truncateResult: cut=%v err=%v", cut, err)
	}
	if cut.StructuredContent != nil {
		t.Fatalf("отменённый ctx дал структурный срез: %#v", cut.StructuredContent)
	}
	text := resultText(t, cut)
	if !utf8.ValidString(text) || len(text) > 1000 || !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("text fallback: len=%d valid=%v %q", len(text), utf8.ValidString(text), text)
	}
	info := fmcpToolOutInfo(t, cut)
	local, _ := info["local_path"].(string)
	spill, err := os.ReadFile(local)
	if err != nil || string(spill) != string(compact) {
		t.Fatalf("спил: err=%v len=%d ждали %d", err, len(spill), len(compact))
	}
}

// F-10 (T2): copyMeta never aliases a non-nil empty map, so addToolOutMeta
// cannot mutate the original result's _meta; existing keys are preserved.
func TestTruncateCopyMetaNoAlias(t *testing.T) {
	t.Run("empty meta text cut", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		res := textResult(5000)
		res.Meta = mcp.Meta{}
		out, err := m.truncateResult(context.Background(), res, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Meta) != 0 {
			t.Fatalf("исходная _meta мутирована: %#v", res.Meta)
		}
		if _, exists := res.Meta[toolOutMetaKey]; exists {
			t.Fatalf("в исходной _meta появился %s: %#v", toolOutMetaKey, res.Meta)
		}
		if _, exists := out.Meta[toolOutMetaKey]; !exists {
			t.Fatalf("в новой _meta нет %s: %#v", toolOutMetaKey, out.Meta)
		}
	})
	t.Run("empty meta fastmcp cut", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		raw, err := json.Marshal(fmcpArrayItems(fmcpArrayLen))
		if err != nil {
			t.Fatal(err)
		}
		res := &mcp.CallToolResult{
			StructuredContent: map[string]any{"result": string(raw)},
			Meta:              mcp.Meta{},
		}
		out, err := m.truncateStructuredResult(context.Background(), res, 8000)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Meta) != 0 {
			t.Fatalf("исходная _meta мутирована: %#v", res.Meta)
		}
		sc, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("StructuredContent не map: %T", out.StructuredContent)
		}
		if _, exists := sc[truncatedMarker]; !exists {
			t.Fatalf("в новом результате нет %s: %#v", truncatedMarker, sc)
		}
		if out.Meta == nil {
			t.Fatalf("Meta нового результата nil, ждали копию")
		}
		out.Meta["probe"] = true
		if len(res.Meta) != 0 {
			t.Fatalf("Meta нового результата — алиас исходной: %#v", res.Meta)
		}
	})
	t.Run("empty meta fastmcp text fallback", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		raw, err := json.Marshal(fmcpArrayItems(20))
		if err != nil {
			t.Fatal(err)
		}
		res := &mcp.CallToolResult{
			StructuredContent: map[string]any{"result": string(raw)},
			Meta:              mcp.Meta{},
		}
		out, err := m.truncateStructuredResult(context.Background(), res, 64)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Meta) != 0 {
			t.Fatalf("исходная _meta мутирована: %#v", res.Meta)
		}
		if _, exists := res.Meta[toolOutMetaKey]; exists {
			t.Fatalf("в исходной _meta появился %s: %#v", toolOutMetaKey, res.Meta)
		}
		if _, exists := out.Meta[toolOutMetaKey]; !exists {
			t.Fatalf("в новой _meta нет %s: %#v", toolOutMetaKey, out.Meta)
		}
	})
	t.Run("existing meta text cut", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		res := textResult(5000)
		res.Meta = mcp.Meta{"trace": "abc"}
		out, err := m.truncateResult(context.Background(), res, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out.Meta["trace"] != "abc" {
			t.Fatalf("trace потерян: %#v", out.Meta)
		}
		if _, exists := out.Meta[toolOutMetaKey]; !exists {
			t.Fatalf("нет %s в новой _meta: %#v", toolOutMetaKey, out.Meta)
		}
		if len(res.Meta) != 1 || res.Meta["trace"] != "abc" {
			t.Fatalf("исходная _meta изменена: %#v", res.Meta)
		}
		if _, exists := res.Meta[toolOutMetaKey]; exists {
			t.Fatalf("исходная _meta получила %s: %#v", toolOutMetaKey, res.Meta)
		}
	})
}

// F-10 (T3/M17): _meta["mcprig/tool-out"] names no local_path for a remote
// client (only ref when a URL exists) and always names local_path for a local
// one; adding local_path always would leak the spill directory.
func TestTextCutMetaRemoteLocalPaths(t *testing.T) {
	const total = 5000
	const maxBytes = 1000
	const base = "http://127.0.0.1:9220"
	urlRe := regexp.MustCompile(`^http://127\.0\.0\.1:9220/tool-out/main/[0-9a-f]{16}\?t=[0-9a-f]{32}$`)
	remoteCtx := func() context.Context {
		return stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")
	}
	t.Run("remote with ToolOutURL", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := toolOutManager(base, "main")
		out, err := m.truncateResult(remoteCtx(), textResult(total), maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		info := fmcpToolOutInfo(t, out)
		if asInt(t, info["original_bytes"]) != total {
			t.Fatalf("original_bytes = %v, ждали %d", info["original_bytes"], total)
		}
		kept := asInt(t, info["kept_bytes"])
		if kept <= 0 || kept >= total {
			t.Fatalf("kept_bytes = %d, ждали 0 < kept < %d", kept, total)
		}
		if _, exists := info["local_path"]; exists {
			t.Fatalf("удалённый клиент получил local_path: %v", info)
		}
		ref, ok := info["ref"].(string)
		if !ok || !urlRe.MatchString(ref) {
			t.Fatalf("ref = %v, ждали /tool-out URL", info["ref"])
		}
		metaRaw, err := json.Marshal(out.Meta)
		if err != nil {
			t.Fatal(err)
		}
		text := resultText(t, out)
		if strings.Contains(string(metaRaw), dir) || strings.Contains(text, dir) {
			t.Fatalf("путь тестового каталога %q утёк: meta=%s text=%q", dir, metaRaw, text)
		}
	})
	t.Run("remote without ToolOutURL", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m := &Manager{}
		out, err := m.truncateResult(remoteCtx(), textResult(total), maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		info := fmcpToolOutInfo(t, out)
		if asInt(t, info["original_bytes"]) != total {
			t.Fatalf("original_bytes = %v, ждали %d", info["original_bytes"], total)
		}
		kept := asInt(t, info["kept_bytes"])
		if kept <= 0 || kept >= total {
			t.Fatalf("kept_bytes = %d, ждали 0 < kept < %d", kept, total)
		}
		if _, exists := info["local_path"]; exists {
			t.Fatalf("local_path удалённому без URL: %v", info)
		}
		if _, exists := info["ref"]; exists {
			t.Fatalf("ref удалённому без URL: %v", info)
		}
		if len(info) != 2 {
			t.Fatalf("поля _meta удалённого без URL: %v, ждали только original_bytes/kept_bytes", info)
		}
		text := resultText(t, out)
		if !strings.Contains(text, "полный ответ недоступен удалённому клиенту]") {
			t.Fatalf("маркер удалённого без URL: %q", text)
		}
		if strings.Contains(text, dir) {
			t.Fatalf("путь %q утёк в текст: %q", dir, text)
		}
	})
	t.Run("local control", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := toolOutManager(base, "main")
		full := strings.Repeat("x", total)
		ctx := stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "127.0.0.1")
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: full}}}
		out, err := m.truncateResult(ctx, res, maxBytes)
		if err != nil {
			t.Fatal(err)
		}
		info := fmcpToolOutInfo(t, out)
		local, _ := info["local_path"].(string)
		if local == "" {
			t.Fatalf("локальный клиент без local_path: %v", info)
		}
		if _, err := os.Stat(local); err != nil {
			t.Fatalf("local_path не существует: %v", err)
		}
		spill, err := os.ReadFile(local)
		if err != nil || string(spill) != full {
			t.Fatalf("спил локального: err=%v len=%d ждали %d", err, len(spill), total)
		}
		if ref, _ := info["ref"].(string); !urlRe.MatchString(ref) {
			t.Fatalf("ref локального = %q", ref)
		}
	})
}

// M19: parseFastMCPWrap accepts only a single result key holding a JSON
// array or object (trailing whitespace is fine).
func TestParseFastMCPWrapTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"extra key", `{"result":"[1,2]","other":1}`, false},
		{"result object", `{"result":{"x":1}}`, false},
		{"broken inner", `{"result":"{broken"}`, false},
		{"trailing inner", `{"result":"[] trailing"}`, false},
		{"inner number", `{"result":"123"}`, false},
		{"inner string", `{"result":"\"abc\""}`, false},
		{"missing result", `{"other":[1]}`, false},
		{"array trailing whitespace", `{"result":"[] \n"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := parseFastMCPWrap([]byte(tc.in))
			if ok != tc.want {
				t.Fatalf("parseFastMCPWrap(%s) = %v, ждали %v", tc.in, ok, tc.want)
			}
		})
	}
}

// M19: a multi-key object with result is not a FastMCP wrapper; over maxBytes
// the common map branch falls back to the text cut with the spill intact
// (other is never silently dropped).
func TestFastMCPTruncateMultiKeyNotWrapper(t *testing.T) {
	dumpDir(t, t.TempDir())
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	sc := map[string]any{"result": "[1,2]", "other": "keep-me"}
	compact, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	const maxBytes = 20
	if len(compact) <= maxBytes {
		t.Fatalf("компакт %d байт, ждали больше %d", len(compact), maxBytes)
	}
	res := &mcp.CallToolResult{StructuredContent: sc}
	out, err := m.truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if out.StructuredContent != nil {
		t.Fatalf("multi-key объект не должен уходить в FastMCP-срез: %#v", out.StructuredContent)
	}
	text := resultText(t, out)
	if !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("нет текстового маркера: %q", text)
	}
	info := fmcpToolOutInfo(t, out)
	local, _ := info["local_path"].(string)
	spill, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("спил не читается: %v", err)
	}
	if string(spill) != string(compact) {
		t.Fatalf("спил %d байт != исходный компакт %d", len(spill), len(compact))
	}
	var got map[string]any
	if err := json.Unmarshal(spill, &got); err != nil {
		t.Fatalf("спил не JSON: %v", err)
	}
	if got["other"] != "keep-me" || got["result"] != "[1,2]" {
		t.Fatalf("в спиле потеряны поля: %#v", got)
	}
}

// M20: fastMCPWrapper requires a 1-key result object or a 2-key result plus
// the root _mcprig_truncated marker; any other object stays untouched.
func TestFastMCPWrapperContract(t *testing.T) {
	cases := []struct {
		name string
		obj  map[string]any
		want bool
	}{
		{"single result", map[string]any{"result": "[]"}, true},
		{"result plus marker", map[string]any{"result": "[]", truncatedMarker: map[string]any{}}, true},
		{"result plus other key", map[string]any{"result": "[]", "other": 1}, false},
		{"three keys no marker", map[string]any{"result": "[]", "other": 1, "third": 2}, false},
		{"three keys with marker", map[string]any{"result": "[]", truncatedMarker: map[string]any{}, "other": 1}, false},
		{"four keys with marker", map[string]any{"result": "[]", truncatedMarker: map[string]any{}, "other": 1, "fourth": 2}, false},
		{"marker without result", map[string]any{truncatedMarker: map[string]any{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fastMCPWrapper(tc.obj); got != tc.want {
				t.Fatalf("fastMCPWrapper(%#v) = %v, ждали %v", tc.obj, got, tc.want)
			}
		})
	}
}

// M20: an object {result, other} must stay a map in envelope.data without
// truncated or a marker inside data.
func TestEnvelopeDataMultiKeyResultStaysMap(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	var sc map[string]any
	if err := json.Unmarshal([]byte(`{"result":"[1,2]","other":7}`), &sc); err != nil {
		t.Fatal(err)
	}
	res := &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: "обычный текст"}},
		StructuredContent: sc,
	}
	envRes := m.envelopeResult("s", "multi", time.Now(), res, nil)
	if envRes == nil {
		t.Fatal("envelopeResult вернул nil")
	}
	env, ok := envRes.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("envelope не map: %T", envRes.StructuredContent)
	}
	if env["truncated"] != false {
		t.Fatalf("truncated = %v, ждали false", env["truncated"])
	}
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("envelope.data не map (обёртка не должна разворачиваться): %T %#v", env["data"], env["data"])
	}
	if data["result"] != "[1,2]" || asInt(t, data["other"]) != 7 || len(data) != 2 {
		t.Fatalf("data изменены: %#v", data)
	}
	if _, exists := data[truncatedMarker]; exists {
		t.Fatalf("в data добавлен %s: %#v", truncatedMarker, data)
	}
}

// F-02: an empty inner array wrapper must not panic and stays valid JSON.
func TestFastMCPTruncateEmptyResult(t *testing.T) {
	dumpDir(t, t.TempDir())
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	sc := map[string]any{"result": "[]"}
	compact, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("fits", func(t *testing.T) {
		res := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: "лог"}},
			StructuredContent: map[string]any{"result": "[]"},
		}
		out, err := m.truncateResult(context.Background(), res, 64)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := out.StructuredContent.(map[string]any)
		if !ok || got["result"] != "[]" || !json.Valid([]byte(got["result"].(string))) {
			t.Fatalf("StructuredContent: %#v", out.StructuredContent)
		}
	})
	t.Run("cut", func(t *testing.T) {
		maxBytes := len(compact) - 1
		if maxBytes < 1 {
			maxBytes = 1
		}
		res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": "[]"}}
		out, err := m.truncateResult(context.Background(), res, maxBytes)
		if err != nil || out == nil {
			t.Fatalf("truncateResult: out=%v err=%v", out, err)
		}
		text := resultText(t, out)
		if !utf8.ValidString(text) || !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("text fallback: %q", text)
		}
		if out.StructuredContent != nil {
			t.Fatalf("пустая обёртка не должна давать структурный срез: %#v", out.StructuredContent)
		}
	})
}
