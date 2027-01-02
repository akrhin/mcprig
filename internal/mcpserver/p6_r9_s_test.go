package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toolout"
)

// R9 item 1: truncateRawResult (small structuredContent + attachment larger
// than maxBytes) must write the full raw dump with the raw-result marker.
func TestP6R9TruncateRawResultDumpMarker(t *testing.T) {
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
	if out.StructuredContent != nil {
		t.Fatalf("raw fallback must not fabricate structuredContent: %#v", out.StructuredContent)
	}
	text := resultText(t, out)
	local := dumpPath(t, text)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read dump %s: %v", local, err)
	}
	if strings.Contains(string(raw), `"_mcprig_raw_result"`) {
		t.Fatalf("raw fallback dump still carries marker in JSON: %.120s", raw)
	}
	kind, err := os.ReadFile(toolout.RawPath(local))
	if err != nil || strings.TrimSpace(string(kind)) != toolout.RawDumpKind {
		t.Fatalf("raw fallback sidecar kind = %q err=%v", kind, err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("dump is not a raw CallToolResult: %v", err)
	}
	root, ok := dumped.StructuredContent.(map[string]any)
	if !ok || root["ok"] != true || root["label"] != "tiny" {
		t.Fatalf("dump structuredContent = %#v", dumped.StructuredContent)
	}
	if got := p6R7ImageBytes(t, &dumped); got != data {
		t.Fatalf("dump attachment = %d bytes, want %d", len(got), len(data))
	}
}

// R9 item 1 E2E: inner small structuredContent + attachment > inner
// maxAllowedBytes triggers truncateRawResult; the inner text cut leaves only
// the dump, and the outer set must restore typed structure + attachment and
// write its own marked raw dump.
func TestP6R9NestedSmallStructuredAttachmentTypedRestore(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	bigData := strings.Repeat("k", 800000)
	f := newNestedFixture(t)
	f.tools["small"] = []nestedToolSpec{{name: "small", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image(bigData)},
			StructuredContent: map[string]any{"ok": true, "label": "tiny"},
		}, nil
	}}}
	f.sets["infra"] = newNestedInner(t, []*config.Server{stdio("small")}, f)
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/small", "command_name": "small", "maxBytes": 65536,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if got := p6R7ImageBytes(t, res); got != "" {
		t.Fatalf("attachment unexpectedly on outer wire: %d bytes", len(got))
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
	outerPtr, ok := res.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		t.Fatalf("raw fallback outer wire lost own %s: %#v", toolOutMetaKey, res.Meta)
	}
	if lp, _ := outerPtr["local_path"].(string); lp != local {
		t.Fatalf("raw fallback outer pointer local_path = %q, want %q", lp, local)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("outer dump is not a raw CallToolResult: %v", err)
	}
	root, ok := dumped.StructuredContent.(map[string]any)
	if !ok || root["ok"] != true || root["label"] != "tiny" {
		t.Fatalf("outer dump structuredContent = %#v", dumped.StructuredContent)
	}
	if got := p6R7ImageBytes(t, &dumped); got != bigData {
		t.Fatalf("outer dump attachment = %d bytes, want %d", len(got), len(bigData))
	}
	if strings.Contains(string(raw), `"content":[{"type":"text"`) {
		t.Fatalf("outer dump content flattened to text: %.200s", raw)
	}
}

// R10 item 2: typed restore is decided only by service metadata (the spill
// sidecar/header), not by a marker or shape in the payload JSON.
func TestP6R9RawMarker(t *testing.T) {
	ordinary := `{"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true}}`
	oldMarker := strings.Replace(ordinary, `{"content"`, `{"_mcprig_raw_result":"call_tool_result_v1","content"`, 1)
	if raw, ok := nestedRawTextDump("", oldMarker); ok {
		t.Fatalf("payload marker recognized without service metadata: %+v", raw)
	}
	if raw, ok := nestedRawTextDump("other", ordinary); ok {
		t.Fatalf("unknown service kind recognized: %+v", raw)
	}
	raw, ok := nestedRawTextDump(toolout.RawDumpKind, oldMarker)
	if !ok || raw == nil {
		t.Fatal("raw kind not recognized")
	}
	root, ok := raw.StructuredContent.(map[string]any)
	if !ok || root["ok"] != true {
		t.Fatalf("raw structuredContent = %#v", raw.StructuredContent)
	}
	if got := p6R7ImageBytes(t, raw); got != "x" {
		t.Fatalf("raw attachment = %q", got)
	}
}
