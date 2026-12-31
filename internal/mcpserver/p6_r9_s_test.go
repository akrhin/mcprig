package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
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
	if !strings.Contains(string(raw), `"`+rawResultDumpMarkerKey+`":"`+rawResultDumpMarkerValue+`"`) {
		t.Fatalf("raw fallback dump lacks %s marker: %.120s", rawResultDumpMarkerKey, raw)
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
	if !strings.Contains(string(raw), `"`+rawResultDumpMarkerKey+`":"`+rawResultDumpMarkerValue+`"`) {
		t.Fatalf("outer dump lacks %s marker: %.120s", rawResultDumpMarkerKey, raw)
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

// R9 proctor #6: marker semantics are documented and intentional (not
// authenticated): exact marker + content/structuredContent is recognized;
// ordinary JSON without the exact marker is not.
func TestP6R9RawMarker(t *testing.T) {
	ordinary := `{"content":[{"type":"image","mimeType":"image/png","data":"eA=="}],"structuredContent":{"ok":true}}`
	if raw, ok := nestedRawTextDump(nil, ordinary); ok {
		t.Fatalf("ordinary JSON recognized without marker: %+v", raw)
	}
	if raw, ok := nestedRawTextDump(nil, strings.Replace(ordinary, `{"content"`, `{"_mcprig_raw_result":"wrong","content"`, 1)); ok {
		t.Fatalf("wrong marker recognized: %+v", raw)
	}
	marked := strings.Replace(ordinary, `{"content"`, `{"_mcprig_raw_result":"`+rawResultDumpMarkerValue+`","content"`, 1)
	raw, ok := nestedRawTextDump(nil, marked)
	if !ok || raw == nil {
		t.Fatal("exact marker not recognized")
	}
	root, ok := raw.StructuredContent.(map[string]any)
	if !ok || root["ok"] != true {
		t.Fatalf("marked structuredContent = %#v", raw.StructuredContent)
	}
	if got := p6R7ImageBytes(t, raw); got != "x" {
		t.Fatalf("marked attachment = %q", got)
	}
}
