package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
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
	if len(env) != 7 {
		t.Fatalf("успешный конверт должен иметь 7 ключей: %v", env)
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
		if env["ok"] != true || env["truncated"] != true || len(env) != 7 {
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
		"parameters": map[string]any{"n": fmcpArrayLen}, "maxBytes": 64,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("крошечный лимит дал StructuredContent: %#v", res.StructuredContent)
	}
	text := resultText(t, res)
	if !strings.HasPrefix(text, "\n[обрезано: 0 из ") || !strings.HasSuffix(text, "]") {
		t.Fatalf("жддали честный маркер(0): %q", text)
	}
	spill, err := os.ReadFile(dumpPath(t, text))
	if err != nil || len(spill) != len(origCompact) {
		t.Fatalf("спил не полный: err=%v len=%d, ждали %d", err, len(spill), len(origCompact))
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
	if len(envSC) != 7 {
		t.Fatalf("envelope должен иметь 7 ключей: %v", envSC)
	}
}
