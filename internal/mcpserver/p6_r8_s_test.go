package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toolout"
)

func p6R8ImageForBlockSize(t *testing.T, target int) string {
	t.Helper()
	for n := target / 2; n < target*2; n++ {
		data := strings.Repeat("a", n)
		if nonTextBytes([]mcp.Content{p6R7Image(data)}) >= target {
			return data
		}
	}
	t.Fatalf("cannot build attachment block size >= %d", target)
	return ""
}

// R8 item 3: the marker fits the reserved budget while the structural skeleton
// does not; the structural skeleton fits the full maxBytes. The wire must keep
// the structured shape without the attachment (which stays in the dump).
func TestP6R8StructuralSkeletonFitsFullBudgetNotReserve(t *testing.T) {
	const maxBytes = 3000
	dir := t.TempDir()
	dumpDir(t, dir)
	structured := map[string]any{}
	for i := 0; i < 60; i++ {
		structured["k"+string(rune('0'+i/10))+string(rune('0'+i%10))] = strings.Repeat("v", 16)
	}
	items := make([]any, 50)
	for i := range items {
		items[i] = strings.Repeat("x", 200)
	}
	structured["items"] = items
	origCompact := compactJSON(t, structured)
	data := p6R8ImageForBlockSize(t, maxBytes-900)
	blockSize := nonTextBytes([]mcp.Content{p6R7Image(data)})
	textBudget := maxBytes - blockSize
	if textBudget < 200 || textBudget > 1200 {
		t.Fatalf("fixture textBudget %d outside marker/skeleton gap", textBudget)
	}
	orig := &mcp.CallToolResult{
		Content:           []mcp.Content{p6R7Image(data)},
		StructuredContent: structured,
	}
	out, err := (&Manager{}).truncateResult(context.Background(), orig, maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	if out.StructuredContent == nil {
		t.Fatalf("structural shape lost to text fallback: %q", resultText(t, out))
	}
	if got := p6R7ImageBytes(t, out); got != "" {
		t.Fatalf("attachment must be dropped from wire, got %d bytes", len(got))
	}
	if wire := p6R7WireBytes(t, out); wire > maxBytes {
		t.Fatalf("wire bytes %d > maxBytes %d", wire, maxBytes)
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T", out.StructuredContent)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("structured marker missing: %#v", root)
	}
	if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
		t.Fatalf("original_bytes = %d, want %d", got, len(origCompact))
	}
	local, _ := meta["local_path"].(string)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	if strings.Contains(string(raw), `"_mcprig_raw_result"`) {
		t.Fatalf("raw mixed spill dump still carries marker in JSON: %.120s", raw)
	}
	kind, err := os.ReadFile(toolout.RawPath(local))
	if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
		t.Fatalf("raw mixed spill sidecar kind = %q err=%v", kind, err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("dump not raw CallToolResult: %v", err)
	}
	if got := p6R7ImageBytes(t, &dumped); got != data {
		t.Fatalf("dump attachment lost/changed: %d bytes, want %d", len(got), len(data))
	}
	dumpedRoot, _ := dumped.StructuredContent.(map[string]any)
	if got, _ := dumpedRoot["items"].([]any); len(got) != 50 {
		t.Fatalf("dump structure items = %d, want 50", len(got))
	}
}

// R8 item 2: inner text fallback drops an attachment too large for its wire
// (it stays only in the inner raw dump). The outer set must restore the typed
// result from the marked raw dump; the outer dump then holds the original
// array and the attachment as a typed Content block, not JSON inside text.
func TestP6R8NestedTextFallbackAttachmentOnlyInDump(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	array := p6R7NestedArray()
	fullCompact := compactJSON(t, array)
	if len(fullCompact) < 1<<20 {
		t.Fatalf("fixture below 1 MiB: %d", len(fullCompact))
	}
	bigData := strings.Repeat("z", 800000)
	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image(bigData)},
			StructuredContent: array,
		}, nil
	}}}
	f.sets["infra"] = newNestedInner(t, []*config.Server{stdio("big")}, f)
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/big", "command_name": "big", "maxBytes": 65536,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if got := p6R7ImageBytes(t, res); got != "" {
		t.Fatalf("fixture attachment unexpectedly on outer wire: %d bytes", len(got))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "[обрезано:") {
		t.Fatalf("outer text marker missing: %.200s", text)
	}
	local := dumpPath(t, text)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read outer dump %s: %v", local, err)
	}
	if strings.Contains(string(raw), `"_mcprig_raw_result"`) {
		t.Fatalf("outer dump still carries marker in JSON: %.120s", raw)
	}
	kind, err := os.ReadFile(toolout.RawPath(local))
	if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
		t.Fatalf("outer dump sidecar kind = %q err=%v", kind, err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("outer dump is not a raw CallToolResult: %v", err)
	}
	arr, ok := dumped.StructuredContent.([]any)
	if !ok || len(arr) != 110 {
		t.Fatalf("outer dump structure = %T len %d, want original array 110", dumped.StructuredContent, len(arr))
	}
	if got, _ := arr[0].(string); got != strings.Repeat("s", 10000) {
		t.Fatalf("outer dump array element changed: %d chars", len(got))
	}
	gotImg := p6R7ImageBytes(t, &dumped)
	if gotImg != bigData {
		t.Fatalf("outer dump attachment typed block lost: %d bytes, want %d", len(gotImg), len(bigData))
	}
	if strings.Contains(string(raw), `"content":[{"type":"text"`) {
		t.Fatalf("outer dump content was flattened to text: %.200s", raw)
	}
	files, tokens := p6R7DumpTokens(t, dir)
	if len(files) != 2 {
		t.Fatalf("dumps = %d, want inner + outer: %v", len(files), files)
	}
	for _, f := range files {
		if f == local {
			continue
		}
		if strings.Contains(text, filepath.Base(f)) || strings.Contains(text, tokens[f]) {
			t.Fatalf("inner dump %s or token leaked in outer result: %s", f, text)
		}
	}
}

// R8 item 2 (direct restore): a text-only inner wire cut (attachment lived only
// in the dump) still restores typed structure and the attachment block.
func TestP6R8TextOnlyWireRestoresTypedRawDump(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	array := []any{"a", "b", "c"}
	orig := &mcp.CallToolResult{
		Content:           []mcp.Content{p6R7Image("dump-only-bytes")},
		StructuredContent: array,
	}
	path, token, _, total, err := spillFullResult(context.Background(), orig, 16)
	if err != nil {
		t.Fatalf("spillFullResult: %v", err)
	}
	text := "голова\n[обрезано: 5 из " + strconv.FormatInt(total, 10) + " байт, полный ответ — " + path + "?t=" + token + "]"
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if out.StructuredContent == nil {
		t.Fatalf("text-only wire did not restore typed structure: %q", resultText(t, out))
	}
	arr, ok := out.StructuredContent.([]any)
	if !ok || len(arr) != 3 {
		t.Fatalf("StructuredContent = %T %#v", out.StructuredContent, out.StructuredContent)
	}
	if got := p6R7ImageBytes(t, out); got != "dump-only-bytes" {
		t.Fatalf("typed attachment lost: %q", got)
	}
}

// R8 item 2 / R10 item 2: ordinary JSON text carrying content/structuredContent
// keys and even the old public marker is still text; only the service-side
// dump kind restores it as a typed CallToolResult.
func TestP6R8RawTextDumpRequiresMarker(t *testing.T) {
	ordinary := `{"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":[1,2,3]}`
	oldMarker := strings.Replace(ordinary, `{"content"`, `{"_mcprig_raw_result":"call_tool_result_v1","content"`, 1)
	if raw, ok := nestedRawTextDump("", ordinary); ok {
		t.Fatalf("ordinary JSON text recognized as raw result: %+v", raw)
	}
	if raw, ok := nestedRawTextDump("", oldMarker); ok {
		t.Fatalf("old public marker recognized as raw result: %+v", raw)
	}
	if raw, ok := nestedRawTextDump(toolout.RawDumpKind, oldMarker); !ok || raw == nil {
		t.Fatalf("raw kind with valid CallToolResult JSON not recognized: %+v", raw)
	}
	raw, ok := nestedRawTextDump(toolout.RawDumpKind, ordinary)
	if !ok || raw == nil {
		t.Fatalf("raw kind result not recognized")
	}
	if arr, ok := raw.StructuredContent.([]any); !ok || len(arr) != 3 {
		t.Fatalf("raw structure = %#v", raw.StructuredContent)
	}
	if got := p6R7ImageBytes(t, raw); got != "x" {
		t.Fatalf("raw attachment = %q", got)
	}
	// End-to-end restore of an ordinary JSON dump (even with the old marker in
	// the body) stays text because the dump has no raw kind metadata.
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	token := "3c7e9a1b" + "5d2f4e6a" + "8c0b1d3f" + "5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(oldMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".owner"), []byte("anonymous "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "голова\n[обрезано: 6 из 100 байт, полный ответ — " + path + "?t=" + token + "]"
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if out.StructuredContent != nil {
		t.Fatalf("ordinary JSON text restored as structured: %#v", out.StructuredContent)
	}
	if got := resultText(t, out); got != oldMarker {
		t.Fatalf("ordinary JSON text changed: %q", got)
	}
}
