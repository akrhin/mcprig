package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toolout"
)

func p6R10Marker(path, token string) string {
	return "голова\n[обрезано: 6 из 12 байт, полный ответ — " + path + "?t=" + token + "]"
}

func p6R10RestoreLocal(t *testing.T, path, token string) *mcp.CallToolResult {
	t.Helper()
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: p6R10Marker(path, token)}}}
	return (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
}

// R10 item 2: the raw dump kind lives in the .raw sidecar, not inside the
// payload JSON; text spills never get one.
func TestP6R10DumpKindSidecarSeparateFromBody(t *testing.T) {
	t.Run("mixed_spill", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		items := make([]any, 50)
		for i := range items {
			items[i] = strings.Repeat("x", 200)
		}
		data := strings.Repeat("a", 4000)
		orig := &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image(data)},
			StructuredContent: map[string]any{"items": items},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), orig, 2000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structured cut lost shape: %#v", out.StructuredContent)
		}
		meta, _ := root["_mcprig_truncated"].(map[string]any)
		local, _ := meta["local_path"].(string)
		if local == "" {
			t.Fatalf("structured cut meta has no local_path: %#v", meta)
		}
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read dump %s: %v", local, err)
		}
		if strings.Contains(string(raw), `"_mcprig_raw_result"`) {
			t.Fatalf("mixed spill dump carries marker in JSON: %.120s", raw)
		}
		kind, err := os.ReadFile(toolout.RawPath(local))
		if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
			t.Fatalf("mixed spill sidecar kind = %q err=%v", kind, err)
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(raw, &dumped); err != nil {
			t.Fatalf("dump not raw CallToolResult: %v", err)
		}
		if got := p6R7ImageBytes(t, &dumped); got != data {
			t.Fatalf("dump attachment = %d bytes, want %d", len(got), len(data))
		}
		if root, ok := dumped.StructuredContent.(map[string]any); !ok || len(root["items"].([]any)) != 50 {
			t.Fatalf("dump structure lost: %#v", dumped.StructuredContent)
		}
	})

	t.Run("raw_fallback", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		data := strings.Repeat("r", 4000)
		orig := &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image(data)},
			StructuredContent: map[string]any{"ok": true, "label": "tiny"},
		}
		out, err := (&Manager{}).truncateResult(context.Background(), orig, 512)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		local := dumpPath(t, resultText(t, out))
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read dump %s: %v", local, err)
		}
		if strings.Contains(string(raw), `"_mcprig_raw_result"`) {
			t.Fatalf("raw fallback dump carries marker in JSON: %.120s", raw)
		}
		kind, err := os.ReadFile(toolout.RawPath(local))
		if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
			t.Fatalf("raw fallback sidecar kind = %q err=%v", kind, err)
		}
		_, token := ownerParts(t, local)
		restored := p6R10RestoreLocal(t, local, token)
		root, ok := restored.StructuredContent.(map[string]any)
		if !ok || root["ok"] != true || root["label"] != "tiny" {
			t.Fatalf("local restore structure = %#v", restored.StructuredContent)
		}
		if got := p6R7ImageBytes(t, restored); got != data {
			t.Fatalf("local restore attachment = %d bytes, want %d", len(got), len(data))
		}
		full, gotKind, err := readLocalNestedDumpKind(local, token)
		if err != nil || gotKind != toolout.RawDumpKind || full != string(raw) {
			t.Fatalf("readLocalNestedDumpKind: kind=%q err=%v body=%d", gotKind, err, len(full))
		}
	})

	t.Run("text_spill_has_no_sidecar", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		body := `{"_mcprig_raw_result":"call_tool_result_v1","content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true},"pad":"` +
			strings.Repeat("t", 2000) + `"}`
		orig := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: body}}}
		out, err := (&Manager{}).truncateResult(context.Background(), orig, 512)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		local := dumpPath(t, resultText(t, out))
		if _, err := os.Stat(toolout.RawPath(local)); !os.IsNotExist(err) {
			t.Fatalf("text spill got a .raw sidecar: err=%v", err)
		}
		_, token := ownerParts(t, local)
		if _, kind, err := readLocalNestedDumpKind(local, token); err != nil || kind != "" {
			t.Fatalf("text spill kind = %q err=%v", kind, err)
		}
		restored := p6R10RestoreLocal(t, local, token)
		if restored.StructuredContent != nil || restored.IsError {
			t.Fatalf("text spill restored as typed result: %+v", restored)
		}
		if got := resultText(t, restored); got != body {
			t.Fatalf("text spill restore changed bytes: %d vs %d", len(got), len(body))
		}
	})
}

// R10 item 2 spoof: a text answer whose payload is JSON with the old public
// marker, content, structuredContent and isError stays text end to end.
func TestP6R10TextSpillOldMarkerStaysText(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	body := `{"_mcprig_raw_result":"call_tool_result_v1","isError":true,"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true},"pad":"` +
		strings.Repeat("q", 3000) + `"}`
	out, err := (&Manager{}).truncateResult(context.Background(), &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: body}},
	}, 512)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	local := dumpPath(t, resultText(t, out))
	if _, err := os.Stat(toolout.RawPath(local)); !os.IsNotExist(err) {
		t.Fatalf("text spill got a .raw sidecar: err=%v", err)
	}
	_, token := ownerParts(t, local)
	restored := p6R10RestoreLocal(t, local, token)
	if restored.IsError {
		t.Fatalf("user JSON spoofed IsError through restore: %+v", restored)
	}
	if restored.StructuredContent != nil {
		t.Fatalf("user JSON spoofed StructuredContent: %#v", restored.StructuredContent)
	}
	if got := resultText(t, restored); got != body {
		t.Fatalf("restored text = %d bytes, want original %d", len(got), len(body))
	}
}

// R10 item 2 HTTP path: /tool-out kind travels in the response header, never
// read from the body.
func TestP6R10HTTPDumpKindHeader(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b" + "5d2f4e6a" + "8c0b1d3f" + "5a7e9c2d"
	rawBody := `{"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true}}`
	oldMarker := `{"_mcprig_raw_result":"call_tool_result_v1","isError":true,"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true}}`
	serve := func(t *testing.T, body, kind string) *httptest.Server {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/tool-out/"+name || r.URL.Query().Get("t") != token {
				http.NotFound(w, r)
				return
			}
			if kind != "" {
				w.Header().Set(toolout.DumpKindHeader, kind)
			}
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(ts.Close)
		return ts
	}
	restore := func(t *testing.T, ts *httptest.Server) *mcp.CallToolResult {
		t.Helper()
		e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
		ref := "/tool-out/" + name
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: p6R10Marker(ref, token)}}}
		return (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	}
	t.Run("raw kind header restores typed", func(t *testing.T) {
		out := restore(t, serve(t, rawBody, toolout.RawDumpKind))
		root, ok := out.StructuredContent.(map[string]any)
		if !ok || root["ok"] != true {
			t.Fatalf("typed structuredContent = %#v", out.StructuredContent)
		}
		if got := p6R7ImageBytes(t, out); got != "x" {
			t.Fatalf("typed attachment = %q", got)
		}
	})
	t.Run("no header keeps text", func(t *testing.T) {
		out := restore(t, serve(t, oldMarker, ""))
		if out.StructuredContent != nil || out.IsError {
			t.Fatalf("body without service header restored typed: %+v", out)
		}
		if got := resultText(t, out); got != oldMarker {
			t.Fatalf("text restore changed bytes: %q", got)
		}
	})
	t.Run("wrong header stays text", func(t *testing.T) {
		out := restore(t, serve(t, oldMarker, "other"))
		if out.StructuredContent != nil || out.IsError {
			t.Fatalf("wrong header restored typed: %+v", out)
		}
	})
}

// R10 item 2 + item 5: a real nested inner->outer raw fallback restores typed
// structure/attachment (observable on direct restore of the inner cut), the
// outer raw dump has the .raw sidecar, and both raw fallback and ordinary text
// spill set their own _meta["mcprig/tool-out"] pointer (M-05) — the outer one
// must never carry the inner path/token.
func TestP6R10NestedE2EMetadataDifference(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	bigData := strings.Repeat("k", 800000)
	spoofBody := `{"_mcprig_raw_result":"call_tool_result_v1","isError":true,"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true},"pad":"` +
		strings.Repeat("y", 1100000) + `"}`
	f := newNestedFixture(t)
	f.tools["mixed"] = []nestedToolSpec{
		{name: "raw", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{p6R7Image(bigData)},
				StructuredContent: map[string]any{"ok": true, "label": "tiny"},
			}, nil
		}},
		{name: "textjson", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: spoofBody}}}, nil
		}},
	}
	inner := newNestedInner(t, []*config.Server{stdio("mixed")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	// Direct restore of the inner's own raw-fallback cut: typed branch, not a
	// text copy of the JSON.
	innerCS := clientFor(t, inner.Server())
	innerRes := call(t, innerCS, "invoke_command", map[string]any{
		"server": "mixed", "command_name": "raw", "maxBytes": 512,
	})
	if innerRes.IsError {
		t.Fatalf("inner invoke_command: %s", resultText(t, innerRes))
	}
	innerText := resultText(t, innerRes)
	if !strings.Contains(innerText, "[обрезано:") {
		t.Fatalf("inner raw fallback text marker missing: %.200s", innerText)
	}
	innerLocal := dumpPath(t, innerText)
	if _, err := os.Stat(toolout.RawPath(innerLocal)); err != nil {
		t.Fatalf("inner raw dump sidecar missing: %v", err)
	}
	innerPtr, hasMeta := innerRes.Meta[toolOutMetaKey].(map[string]any)
	if !hasMeta {
		t.Fatalf("inner raw fallback lost own %s", toolOutMetaKey)
	}
	innerPtrLocal, _ := innerPtr["local_path"].(string)
	innerRef, _ := innerPtr["ref"].(string)
	q := strings.Index(innerRef, "?t=")
	if innerPtrLocal == "" || innerPtrLocal != innerLocal || q < 0 {
		t.Fatalf("inner raw pointer without path/ref token: %#v (marker path %q)", innerPtr, innerLocal)
	}
	innerToken := innerRef[q+3:]
	if innerToken == "" {
		t.Fatalf("inner raw pointer empty token: %#v", innerPtr)
	}
	restored := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("infra")), innerRes)
	root, ok := restored.StructuredContent.(map[string]any)
	if !ok || root["ok"] != true || root["label"] != "tiny" {
		t.Fatalf("typed restore structure = %#v", restored.StructuredContent)
	}
	if got := p6R7ImageBytes(t, restored); got != bigData {
		t.Fatalf("typed restore attachment = %d bytes, want %d", len(got), len(bigData))
	}

	// Outer raw fallback: wire text, no mojibake; outer dump has .raw sidecar,
	// typed structure and attachment, and its own mcprig/tool-out pointer
	// (never the inner path/token).
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/mixed", "command_name": "raw", "maxBytes": 65536,
	})
	if res.IsError {
		t.Fatalf("outer raw invoke_command: %s", resultText(t, res))
	}
	if got := p6R7ImageBytes(t, res); got != "" {
		t.Fatalf("outer raw wire unexpectedly carries attachment: %d", len(got))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "[обрезано:") {
		t.Fatalf("outer raw text marker missing: %.200s", text)
	}
	outerLocal := dumpPath(t, text)
	outerPtr, ok := res.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		t.Fatalf("outer raw fallback lost own %s: %#v", toolOutMetaKey, res.Meta)
	}
	if lp, _ := outerPtr["local_path"].(string); lp != outerLocal || lp == innerLocal {
		t.Fatalf("outer raw pointer local_path = %q, want %q (inner %q)", lp, outerLocal, innerLocal)
	}
	outerPtrJSON, err := json.Marshal(res.Meta)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(outerPtrJSON), innerToken) || strings.Contains(text, innerToken) {
		t.Fatalf("outer raw response leaked inner token %q: meta=%s text=%.200s", innerToken, outerPtrJSON, text)
	}
	rawDump, err := os.ReadFile(outerLocal)
	if err != nil {
		t.Fatalf("read outer raw dump %s: %v", outerLocal, err)
	}
	if strings.Contains(string(rawDump), `"_mcprig_raw_result"`) {
		t.Fatalf("outer raw dump carries marker in JSON: %.120s", rawDump)
	}
	if strings.Contains(string(rawDump), innerToken) || strings.Contains(string(rawDump), innerLocal) {
		t.Fatalf("outer raw dump leaked inner token/path: %.200s", rawDump)
	}
	kind, err := os.ReadFile(toolout.RawPath(outerLocal))
	if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
		t.Fatalf("outer raw dump sidecar kind = %q err=%v", kind, err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(rawDump, &dumped); err != nil {
		t.Fatalf("outer raw dump is not CallToolResult: %v", err)
	}
	if root, ok := dumped.StructuredContent.(map[string]any); !ok || root["ok"] != true || root["label"] != "tiny" {
		t.Fatalf("outer raw dump structure = %#v", dumped.StructuredContent)
	}
	if got := p6R7ImageBytes(t, &dumped); got != bigData {
		t.Fatalf("outer raw dump attachment = %d bytes, want %d", len(got), len(bigData))
	}
	if strings.Contains(string(rawDump), `"content":[{"type":"text"`) {
		t.Fatalf("outer raw dump content flattened to text: %.200s", rawDump)
	}

	// Ordinary text spill with old-marker JSON: outer wire keeps text, sets
	// mcprig/tool-out meta, and the outer dump has no .raw sidecar.
	resText := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/mixed", "command_name": "textjson", "maxBytes": 65536,
	})
	if resText.IsError {
		t.Fatalf("outer text invoke_command: isError=true structured=%#v", resText.StructuredContent)
	}
	if resText.StructuredContent != nil {
		t.Fatalf("text spill restored typed StructuredContent: %#v", resText.StructuredContent)
	}
	meta, ok := resText.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		t.Fatalf("text spill outer meta %s missing: %#v", toolOutMetaKey, resText.Meta)
	}
	if lp, _ := meta["local_path"].(string); lp == "" {
		t.Fatalf("text spill meta local_path missing: %#v", meta)
	}
	textOut := resultText(t, resText)
	if !strings.Contains(textOut, "[обрезано:") {
		t.Fatalf("outer text marker missing: %.200s", textOut)
	}
	textLocal := dumpPath(t, textOut)
	textDump, err := os.ReadFile(textLocal)
	if err != nil {
		t.Fatalf("read outer text dump %s: %v", textLocal, err)
	}
	if string(textDump) != spoofBody {
		t.Fatalf("outer text dump = %d bytes, want original text %d", len(textDump), len(spoofBody))
	}
	if _, err := os.Stat(toolout.RawPath(textLocal)); !os.IsNotExist(err) {
		t.Fatalf("outer text dump got .raw sidecar: err=%v", err)
	}
}

// R10 item 2 (invokemany nested text fallback): invoke_many nested raw restore
// uses the same metadata path; text JSON with the old marker stays a string.
func TestP6R10InvokeManyNestedTextFallback(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	bigData := strings.Repeat("m", 800000)
	spoofBody := `{"_mcprig_raw_result":"call_tool_result_v1","isError":true,"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true},"pad":"` +
		strings.Repeat("v", 1100000) + `"}`
	f := newNestedFixture(t)
	f.tools["mixed"] = []nestedToolSpec{
		{name: "spoof", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: spoofBody}}}, nil
		}},
		{name: "raw", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{p6R7Image(bigData)},
				StructuredContent: map[string]any{"ok": true, "label": "tiny"},
			}, nil
		}},
	}
	f.sets["infra"] = newNestedInner(t, []*config.Server{stdio("mixed")}, f)
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())
	res := call(t, cs, "invoke_many", map[string]any{
		"maxBytes": 65536,
		"calls": []any{
			map[string]any{"server": "infra/mixed", "command_name": "spoof"},
			map[string]any{"server": "infra/mixed", "command_name": "raw"},
		},
	})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	ans := manyAnswers(t, res)
	if len(ans) != 2 {
		t.Fatalf("answers = %d, want 2", len(ans))
	}
	if !ans[0].OK || ans[0].Error != "" {
		t.Fatalf("spoof answer failed: %+v", ans[0])
	}
	spoofStr, ok := ans[0].Result.(string)
	if !ok {
		t.Fatalf("spoof result = %T, want text string (typed restore would be object)", ans[0].Result)
	}
	if !strings.HasPrefix(spoofStr, `{"_mcprig_raw_result":"call_tool_result_v1"`) {
		t.Fatalf("spoof result prefix changed: %.120s", spoofStr)
	}
	if !ans[1].OK || ans[1].Error != "" {
		t.Fatalf("raw answer failed: %+v", ans[1])
	}
	if _, ok := ans[1].Result.(string); !ok {
		t.Fatalf("raw answer result = %T, want text cut", ans[1].Result)
	}
	files, _ := p6R7DumpTokens(t, dir)
	if len(files) < 4 {
		t.Fatalf("dumps = %d, want inner+outer for both calls: %v", len(files), files)
	}
	rawKinds := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read dump %s: %v", f, err)
		}
		_, kindErr := os.Stat(toolout.RawPath(f))
		isRaw := kindErr == nil
		if isRaw {
			kind, err := os.ReadFile(toolout.RawPath(f))
			if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
				t.Fatalf("sidecar %s kind = %q err=%v", f, kind, err)
			}
			rawKinds++
		}
		if string(raw) == spoofBody && isRaw {
			t.Fatalf("spoof text dump unexpectedly marked raw: %s", f)
		}
		if isRaw && strings.Contains(string(raw), `"_mcprig_raw_result"`) {
			t.Fatalf("raw dump %s carries marker in JSON: %.120s", f, raw)
		}
	}
	if rawKinds != 2 {
		t.Fatalf("raw dumps = %d, want inner+outer for raw tool: %v", rawKinds, files)
	}
}
