package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toolout"
)

// agentUXManager поднимает менеджер с перечисленными серверами-фикстурами.
func agentUXManager(t *testing.T, f *nestedFixture, names ...string) (*Manager, *mcp.ClientSession) {
	t.Helper()
	servers := make([]*config.Server, len(names))
	for i, name := range names {
		servers[i] = stdio(name)
	}
	m := newNestedOuter(t, &config.Config{Servers: servers}, f)
	return m, clientFor(t, m.Server())
}

// agentUXNested поднимает внутренний набор с детьми и внешний набор,
// видящий его как сервер "infra".
func agentUXNested(t *testing.T, f *nestedFixture, children ...string) (*Manager, *Manager, *mcp.ClientSession) {
	t.Helper()
	srvs := make([]*config.Server, len(children))
	for i, name := range children {
		srvs[i] = stdio(name)
	}
	inner := newNestedInner(t, srvs, f)
	f.sets["infra"] = inner
	outer, cs := agentUXManager(t, f, "infra")
	return inner, outer, cs
}

func agentUXDumpResult(t *testing.T, markerText string) *mcp.CallToolResult {
	t.Helper()
	raw, err := os.ReadFile(dumpPath(t, markerText))
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("dump is not raw CallToolResult: %v (%.160s)", err, raw)
	}
	return &dumped
}

func agentUXImageBlock(t *testing.T, res *mcp.CallToolResult) *mcp.ImageContent {
	t.Helper()
	for _, item := range res.Content {
		if im, ok := item.(*mcp.ImageContent); ok {
			return im
		}
	}
	return nil
}

// M-01: a maxBytes cut of a raw result carrying non-text blocks keeps the
// blocks that fit, builds the text preview from the original text (never from
// serialized CallToolResult JSON) and spills the rest into the dump.
func TestAgentUXP0M01RawCutPreservesBlocks(t *testing.T) {
	ctx := context.Background()

	t.Run("text+image over limit keeps attachment and text preview", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		text := strings.Repeat("line ", 1000)
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: text},
			p6R7Image("pngdata-small"),
		}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("raw cut fabricated structuredContent: %#v", out.StructuredContent)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content blocks = %d, want text + image", len(out.Content))
		}
		preview, ok := out.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("content[0] = %T, want TextContent", out.Content[0])
		}
		if !strings.HasPrefix(preview.Text, "line line ") {
			t.Fatalf("preview is not original text head: %.120q", preview.Text)
		}
		if !strings.Contains(preview.Text, "\n[обрезано: ") {
			t.Fatalf("preview has no cut marker: %.160q", preview.Text)
		}
		if strings.HasPrefix(preview.Text, `{"content"`) || strings.Contains(preview.Text, `"type":"image"`) ||
			strings.Contains(preview.Text, "cG5nZGF0YS1zbWFsbA==") {
			t.Fatalf("preview leaks serialized envelope/base64: %.160q", preview.Text)
		}
		img, ok := out.Content[1].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/png" || string(img.Data) != "pngdata-small" {
			t.Fatalf("attachment changed: %#v", out.Content[1])
		}
		if wire := len(preview.Text) + nonTextBytes([]mcp.Content{img}); wire > 1500 {
			t.Fatalf("wire bytes %d > maxBytes 1500", wire)
		}
		dumped := agentUXDumpResult(t, preview.Text)
		if got := resultText(t, dumped); got != text {
			t.Fatalf("dump text = %d bytes, want %d", len(got), len(text))
		}
		if got := p6R7ImageBytes(t, dumped); got != "pngdata-small" {
			t.Fatalf("dump attachment = %q", got)
		}
		// Code-Mode-ish unwrapped form keeps the block, not a JSON prefix string.
		val, err := (&Manager{}).truncateValue(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateValue: %v", err)
		}
		unwrapped, ok := val.(*mcp.CallToolResult)
		if !ok {
			t.Fatalf("truncateValue = %T, want *mcp.CallToolResult with blocks", val)
		}
		if p6R7ImageBytes(t, unwrapped) != "pngdata-small" {
			t.Fatalf("unwrapped value lost attachment: %#v", unwrapped.Content)
		}
		if _, err := json.Marshal(val); err != nil {
			t.Fatalf("unwrapped value not serializable: %v", err)
		}
	})

	t.Run("text+image with oversized image keeps text preview and spills image", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		text := strings.Repeat("line ", 1000)
		bigImage := strings.Repeat("q", 50000)
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: text},
			p6R7Image(bigImage),
		}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil || len(out.Content) != 1 {
			t.Fatalf("kept blocks despite budget: %+v", out.Content)
		}
		preview := out.Content[0].(*mcp.TextContent).Text
		if !strings.HasPrefix(preview, "line ") || len(preview) > 1500 || !strings.Contains(preview, "\n[обрезано: ") {
			t.Fatalf("preview shape: len=%d %.120q", len(preview), preview)
		}
		if strings.Contains(preview, `"type":"image"`) || strings.Contains(preview, "cXFx") {
			t.Fatalf("preview leaks base64: %.120q", preview)
		}
		dumped := agentUXDumpResult(t, preview)
		if got := p6R7ImageBytes(t, dumped); got != bigImage {
			t.Fatalf("dump lost oversized attachment: %d bytes", len(got))
		}
		val, err := (&Manager{}).truncateValue(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateValue: %v", err)
		}
		s, ok := val.(string)
		if !ok || len(s) > 1500 || !strings.Contains(s, "[обрезано: ") {
			t.Fatalf("truncateValue = %T, want marker string", val)
		}
	})

	t.Run("image-only over limit is a valid marker result", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		bigImage := strings.Repeat("q", 50000)
		orig := &mcp.CallToolResult{Content: []mcp.Content{p6R7Image(bigImage)}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil || len(out.Content) != 1 {
			t.Fatalf("image-only cut: %#v", out)
		}
		text := out.Content[0].(*mcp.TextContent).Text
		if len(text) > 1000 || !utf8.ValidString(text) || !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("marker text: len=%d %q", len(text), text)
		}
		if strings.Contains(text, "cXFx") || strings.Contains(text, `"type":"image"`) {
			t.Fatalf("marker leaked base64: %.120q", text)
		}
		if got := p6R7ImageBytes(t, agentUXDumpResult(t, text)); got != bigImage {
			t.Fatalf("dump lost image: %d bytes", len(got))
		}
	})

	t.Run("text+image under limit untouched", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: strings.Repeat("short ", 20)},
			p6R7Image("pngdata-small"),
		}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 100000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out != orig {
			t.Fatalf("under limit result changed: %#v", out)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("under limit created dumps: %v %v", entries, err)
		}
	})

	t.Run("maxBytes below marker still returns valid shape", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: strings.Repeat("line ", 1000)},
			p6R7Image("pngdata-small"),
		}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 40)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out == nil || len(out.Content) == 0 {
			t.Fatalf("tiny maxBytes returned empty result: %#v", out)
		}
		text := ""
		for _, item := range out.Content {
			if tc, ok := item.(*mcp.TextContent); ok {
				text = tc.Text
			}
		}
		if text == "" || !utf8.ValidString(text) || !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("tiny maxBytes text shape: %q", text)
		}
		if _, err := json.Marshal(out); err != nil {
			t.Fatalf("tiny maxBytes result not valid JSON: %v", err)
		}
		agentUXDumpResult(t, text)
		val, err := (&Manager{}).truncateValue(ctx, orig, 40)
		if err != nil {
			t.Fatalf("truncateValue: %v", err)
		}
		switch v := val.(type) {
		case string:
			if v == "" {
				t.Fatal("tiny maxBytes unwrapped value empty")
			}
		case *mcp.CallToolResult:
			if len(v.Content) == 0 {
				t.Fatal("tiny maxBytes unwrapped result has no content")
			}
		default:
			t.Fatalf("tiny maxBytes unwrapped = %T", val)
		}
	})

	t.Run("resource link fits and survives", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		text := strings.Repeat("line ", 1000)
		link := &mcp.ResourceLink{URI: "https://example.test/x", Name: "x"}
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: text},
			link,
		}}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content = %d, want text + resource link", len(out.Content))
		}
		got, ok := out.Content[1].(*mcp.ResourceLink)
		if !ok || got.URI != "https://example.test/x" {
			t.Fatalf("resource link lost: %#v", out.Content[1])
		}
		preview := resultText(t, out)
		if !strings.HasPrefix(preview, "line ") || strings.Contains(preview, "example.test") {
			t.Fatalf("preview wrong: %.120q", preview)
		}
	})

	t.Run("structured small + text + image raw cut previews text and keeps image", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		text := strings.Repeat("log ", 200)
		orig := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: text},
				p6R7Image("pngdata-small"),
			},
			StructuredContent: map[string]any{"ok": true},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, 600)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("raw cut fabricated structuredContent: %#v", out.StructuredContent)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content = %d, want text + image", len(out.Content))
		}
		preview := out.Content[0].(*mcp.TextContent).Text
		if !strings.HasPrefix(preview, "log log ") || strings.Contains(preview, `"structuredContent"`) ||
			strings.Contains(preview, "cG5nZGF0YS1zbWFsbA==") {
			t.Fatalf("preview not original text: %.120q", preview)
		}
		if p6R7ImageBytes(t, out) != "pngdata-small" {
			t.Fatalf("image lost: %#v", out.Content)
		}
		dumped := agentUXDumpResult(t, preview)
		if root, ok := dumped.StructuredContent.(map[string]any); !ok || root["ok"] != true {
			t.Fatalf("dump lost structuredContent: %#v", dumped.StructuredContent)
		}
	})

	t.Run("structured mixed fit keeps structural cut with attachment", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		items := make([]any, 200)
		for i := range items {
			items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
		}
		orig := &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image("pngdata")},
			StructuredContent: map[string]any{"items": items},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1200)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structured cut lost shape: %T", out.StructuredContent)
		}
		if _, ok := root["_mcprig_truncated"].(map[string]any); !ok {
			t.Fatalf("no cut marker: %#v", root)
		}
		if len(out.Content) != 2 || p6R7ImageBytes(t, out) != "pngdata" {
			t.Fatalf("attachment lost: %#v", out.Content)
		}
		text := resultText(t, out)
		if !json.Valid([]byte(text)) || len(text) > 1200 {
			t.Fatalf("cut content invalid or over cap: %d bytes", len(text))
		}
		if wire := len(text) + nonTextBytes([]mcp.Content{out.Content[1]}); wire > 1200 {
			t.Fatalf("wire %d > 1200", wire)
		}
	})
}

// M-01 envelope: non_text_blocks counts the original pre-trim attachments,
// while only blocks still present in the cut result go on the wire; a block
// dropped by maxBytes stays in the dump/pointer and never beside the envelope.
func TestAgentUXP0M01EnvelopeOriginalAttachments(t *testing.T) {
	cases := []struct {
		name       string
		text       string
		image      string
		structured bool
		maxBytes   int
		keep       bool
	}{
		{"image fits", strings.Repeat("line ", 1000), "pngdata", false, 1500, true},
		{"image over budget", strings.Repeat("line ", 1000), strings.Repeat("q", 50000), false, 1500, false},
		{"image only over budget", "", strings.Repeat("q", 50000), false, 1500, false},
		{"structured + small image", strings.Repeat("line ", 1000), "pngdata", true, 1500, true},
		{"under limit", strings.Repeat("short ", 20), "pngdata", false, 100000, true},
	}
	for _, tc := range cases {
		t.Run("envelope "+tc.name, func(t *testing.T) {
			t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
			f := newNestedFixture(t)
			f.tools["alpha"] = []nestedToolSpec{{name: "shot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				res := &mcp.CallToolResult{Content: []mcp.Content{p6R7Image(tc.image)}}
				if tc.text != "" {
					res.Content = append([]mcp.Content{&mcp.TextContent{Text: tc.text}}, res.Content...)
				}
				if tc.structured {
					res.StructuredContent = map[string]any{"ok": true}
				}
				return res, nil
			}}}
			_, cs := agentUXManager(t, f, "alpha")
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "shot", "parameters": map[string]any{},
				"maxBytes": tc.maxBytes, "envelope": true,
			})
			if res.IsError {
				t.Fatalf("invoke_command: %s", resultText(t, res))
			}
			wire := resultText(t, res)
			env := p6ParseUseNumber(t, wire)
			if asInt(t, env["non_text_blocks"]) != 1 {
				t.Fatalf("non_text_blocks = %#v, want 1", env["non_text_blocks"])
			}
			wantTruncated := tc.maxBytes < 100000
			if got, _ := env["truncated"].(bool); got != wantTruncated {
				t.Fatalf("truncated = %v, want %v", env["truncated"], wantTruncated)
			}
			if strings.Contains(wire, `"type":"image"`) || strings.Contains(wire, "cXFx") ||
				strings.Contains(wire, "cG5nZGF0YS1zbWFsbA==") && tc.maxBytes < 100000 {
				t.Fatalf("envelope text leaked serialized/base64 attachment: %.160s", wire)
			}
			img := agentUXImageBlock(t, res)
			if tc.keep {
				if img == nil || string(img.Data) != tc.image {
					t.Fatalf("fitting attachment lost beside envelope: %#v", res.Content)
				}
				if len(res.Content) != 2 {
					t.Fatalf("content blocks = %d, want envelope + kept attachment", len(res.Content))
				}
			} else {
				if img != nil || len(res.Content) != 1 {
					t.Fatalf("dropped attachment leaked onto wire: content=%d img=%v", len(res.Content), img != nil)
				}
				// The dropped block stays in the dump/pointer, not on the wire.
				info, ok := env["tool_out"].(map[string]any)
				if !ok {
					t.Fatalf("dropped attachment has no tool_out pointer: %#v", env)
				}
				local, _ := info["local_path"].(string)
				if local == "" {
					t.Fatalf("local pointer lost local_path: %#v", info)
				}
				raw, err := os.ReadFile(local)
				if err != nil {
					t.Fatalf("read dump: %v", err)
				}
				var dumped mcp.CallToolResult
				if err := json.Unmarshal(raw, &dumped); err != nil {
					t.Fatalf("dump is not raw CallToolResult: %v", err)
				}
				if got := p6R7ImageBytes(t, &dumped); got != tc.image {
					t.Fatalf("dump lost dropped attachment: %d bytes", len(got))
				}
			}
			// The inner cut budget covers text preview + kept attachments;
			// the envelope JSON wrapper itself is not counted against maxBytes.
			// content[0] is that wrapper plus the inner answer, so the final
			// wire text may exceed maxBytes by the envelope keys by design.
			if txt, _ := env["text"].(string); wantTruncated {
				if wireInner := len(txt) + nonTextBytes(nonTextContent(res.Content)); wireInner > tc.maxBytes {
					t.Fatalf("inner wire %d > maxBytes %d (kept=%v)", wireInner, tc.maxBytes, tc.keep)
				}
				if wire := len(resultText(t, res)); wire <= len(txt) {
					t.Fatalf("envelope wrapper not on wire: wire=%d innerText=%d", wire, len(txt))
				}
			}
		})
	}

	t.Run("no envelope huge image spilled", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		data := strings.Repeat("q", 50000)
		f := newNestedFixture(t)
		f.tools["alpha"] = []nestedToolSpec{{name: "shot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: strings.Repeat("line ", 1000)},
				p6R7Image(data),
			}}, nil
		}}}
		_, cs := agentUXManager(t, f, "alpha")
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "shot", "parameters": map[string]any{}, "maxBytes": 1500,
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		if res.StructuredContent != nil || len(res.Content) != 1 {
			t.Fatalf("no-envelope cut shape: %#v", res.Content)
		}
		preview := resultText(t, res)
		if !strings.HasPrefix(preview, "line ") || strings.Contains(preview, "cXFx") {
			t.Fatalf("preview wrong: %.120q", preview)
		}
		if got := p6R7ImageBytes(t, agentUXDumpResult(t, preview)); got != data {
			t.Fatalf("dump lost image: %d bytes", len(got))
		}
	})
}

// M-01/M-02 nested: inner restore gives the outer set the full attachment,
// and the outer cut/envelope behaves like the direct path.
func TestAgentUXP0M01NestedCutAndEnvelope(t *testing.T) {
	bigText := strings.Repeat("line ", 240000) // 1.2 MB, forces the inner 1 MiB spill

	setup := func(t *testing.T, imgData string) (*Manager, *mcp.ClientSession) {
		t.Helper()
		f := newNestedFixture(t)
		f.tools["child"] = []nestedToolSpec{{name: "shot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: bigText},
				p6R7Image(imgData),
			}}, nil
		}}}
		_, _, cs := agentUXNested(t, f, "child")
		return nil, cs
	}

	t.Run("nested no envelope keeps text preview and image", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		_, cs := setup(t, "pngdata")
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "infra/child", "command_name": "shot", "parameters": map[string]any{}, "maxBytes": 2000,
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		if res.StructuredContent != nil {
			t.Fatalf("unexpected structuredContent: %#v", res.StructuredContent)
		}
		for _, want := range []string{"pngdata"} {
			if got := p6R7ImageBytes(t, res); got != want {
				t.Fatalf("nested wire lost image: %q", got)
			}
		}
		preview := resultText(t, res)
		if !strings.HasPrefix(preview, "line ") || !strings.Contains(preview, "\n[обрезано: ") {
			t.Fatalf("nested preview wrong: %.120q", preview)
		}
		if strings.HasPrefix(preview, `{"content"`) || strings.Contains(preview, `"type":"image"`) {
			t.Fatalf("nested wire returned JSON as text: %.120q", preview)
		}
	})

	t.Run("nested envelope counts original attachment after outer cut drops it", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		bigImage := strings.Repeat("q", 50000)
		_, cs := setup(t, bigImage)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "infra/child", "command_name": "shot", "parameters": map[string]any{},
			"maxBytes": 1500, "envelope": true,
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		env := p6ParseUseNumber(t, wire)
		if asInt(t, env["non_text_blocks"]) != 1 {
			t.Fatalf("non_text_blocks = %#v, want 1", env["non_text_blocks"])
		}
		if got, _ := env["truncated"].(bool); !got {
			t.Fatalf("truncated = %v, want true", env["truncated"])
		}
		if strings.Contains(wire, "cXFx") || strings.Contains(wire, `"type":"image"`) {
			t.Fatalf("envelope text leaked attachment: %.160s", wire)
		}
		// The oversized attachment is dropped from the wire (only the envelope
		// stays) but remains in the dump behind the pointer.
		if img := agentUXImageBlock(t, res); img != nil || len(res.Content) != 1 {
			t.Fatalf("nested envelope leaked dropped attachment: content=%d", len(res.Content))
		}
		info, ok := env["tool_out"].(map[string]any)
		if !ok {
			t.Fatalf("nested envelope lost tool_out pointer: %#v", env)
		}
		local, _ := info["local_path"].(string)
		if local == "" {
			t.Fatalf("nested tool_out lost local_path: %#v", info)
		}
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read nested dump: %v", err)
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(raw, &dumped); err != nil {
			t.Fatalf("nested dump is not raw CallToolResult: %v", err)
		}
		if got := p6R7ImageBytes(t, &dumped); got != bigImage {
			t.Fatalf("nested dump lost dropped attachment: %d bytes", len(got))
		}
	})
}

// M-02: a raw dump with non-text Content and no StructuredContent is a valid
// dump, while empty/text-only payloads and wrong origin stay rejected.
func TestAgentUXP0M02DecodeRawDumpWithoutStructured(t *testing.T) {
	img := `{"type":"image","mimeType":"image/png","data":"eA=="}`
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"image only", `{"content":[` + img + `]}`, true},
		{"text and image", `{"content":[{"type":"text","text":"hi"},` + img + `]}`, true},
		{"empty content", `{"content":[]}`, false},
		{"text only no structure", `{"content":[{"type":"text","text":"hi"}]}`, false},
		{"structured text only", `{"content":[{"type":"text","text":"hi"}],"structuredContent":{"ok":true}}`, true},
		{"not json", `{"content":`, false},
		{"trailing junk", `{"content":[` + img + `]} {}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := decodeNestedRawDump(tc.body)
			if ok != tc.want {
				t.Fatalf("decodeNestedRawDump ok=%v, want %v", ok, tc.want)
			}
			if ok && got == nil {
				t.Fatal("accepted dump is nil")
			}
		})
	}
	t.Run("origin checks stay", func(t *testing.T) {
		body := `{"content":[{"type":"text","text":"hi"},` + img + `]}`
		if _, ok := nestedRawTextDump("", body); ok {
			t.Fatal("payload without service metadata accepted")
		}
		if _, ok := nestedRawTextDump("other", body); ok {
			t.Fatal("unknown kind accepted")
		}
		if got, ok := nestedRawTextDump(toolout.RawDumpKind, body); !ok || len(nonTextContent(got.Content)) != 1 {
			t.Fatalf("raw kind rejected: ok=%v", ok)
		}
	})
}

// M-02 e2e: inner spill of text+image without structuredContent restores the
// MCP image block in the outer set, matching the direct call.
func TestAgentUXP0M02NestedRestoreTextImage(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	bigText := strings.Repeat("line ", 240000) // 1.2 MB -> inner raw spill at 1 MiB
	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{name: "shot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: bigText},
			p6R7Image("pngdata"),
		}}, nil
	}}}
	inner, _, cs := agentUXNested(t, f, "child")

	// Direct call: inner set cut at the client budget.
	direct := call(t, clientFor(t, inner.Server()), "invoke_command", map[string]any{
		"server": "child", "command_name": "shot", "parameters": map[string]any{}, "maxBytes": 3000,
	})
	if direct.IsError {
		t.Fatalf("direct invoke_command: %s", resultText(t, direct))
	}
	directHead, directSizes := cutHeadAndSizes(t, resultText(t, direct))
	if directHead == "" || p6R7ImageBytes(t, direct) != "pngdata" {
		t.Fatalf("direct cut wrong: head=%q image=%q", directHead[:min(len(directHead), 40)], p6R7ImageBytes(t, direct))
	}

	// Nested call: inner spills at 1 MiB, outer restores typed answer and cuts.
	nested := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/child", "command_name": "shot", "parameters": map[string]any{}, "maxBytes": 3000,
	})
	if nested.IsError {
		t.Fatalf("nested invoke_command: %s", resultText(t, nested))
	}
	if got := p6R7ImageBytes(t, nested); got != "pngdata" {
		t.Fatalf("nested restore lost image block: %q (content=%#v)", got, nested.Content)
	}
	preview := resultText(t, nested)
	if strings.HasPrefix(preview, `{"content"`) || strings.Contains(preview, `"type":"image"`) {
		t.Fatalf("nested restore returned raw JSON as TextContent: %.160q", preview)
	}
	nestedHead, nestedSizes := cutHeadAndSizes(t, preview)
	if nestedHead != directHead || nestedSizes != directSizes {
		t.Fatalf("direct/nested parity broken: direct=%q/%q nested=%q/%q",
			directHead[:min(len(directHead), 60)], directSizes,
			nestedHead[:min(len(nestedHead), 60)], nestedSizes)
	}
}

// M-03: an oversized invoke_many batch stays a valid JSON array with every
// element status on the wire; oversized element values/errors are spilled with
// a pointer and the downstream calls are not repeated.
func TestAgentUXP0M03BatchOversizeValidJSON(t *testing.T) {
	const bigN = 150000
	newFixture := func(t *testing.T, calls *atomic.Int32) *nestedFixture {
		t.Helper()
		f := newNestedFixture(t)
		f.tools["s"] = []nestedToolSpec{
			{name: "big", handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				var in struct {
					N int `json:"n"`
				}
				_ = json.Unmarshal(req.Params.Arguments, &in)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", in.N)}}}, nil
			}},
			{name: "blob", handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				var in struct {
					N int `json:"n"`
				}
				_ = json.Unmarshal(req.Params.Arguments, &in)
				return &mcp.CallToolResult{StructuredContent: map[string]any{
					"ok": true, "blob": strings.Repeat("z", in.N), "label": "blob",
				}}, nil
			}},
			{name: "boom", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
					&mcp.TextContent{Text: strings.Repeat("e", 200000)},
				}}, nil
			}},
		}
		return f
	}

	t.Run("oversized text batch stays valid array", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		var calls atomic.Int32
		f := newFixture(t, &calls)
		_, cs := agentUXManager(t, f, "s")
		reqs := make([]any, maxFanOut)
		for i := range reqs {
			reqs[i] = map[string]any{
				"server": "s", "command_name": "big",
				"parameters": map[string]any{"n": bigN}, "timeoutMs": 5000,
			}
		}
		res := call(t, cs, "invoke_many", map[string]any{"calls": reqs, "maxBytes": 200000})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		if res.StructuredContent != nil {
			t.Fatalf("batch gained StructuredContent: %T", res.StructuredContent)
		}
		text := resultText(t, res)
		if len(text) > maxAllowedBytes {
			t.Fatalf("batch %d bytes > maxAllowedBytes %d", len(text), maxAllowedBytes)
		}
		if !json.Valid([]byte(text)) {
			t.Fatalf("oversized batch is not valid JSON: %.160q", text)
		}
		var rawEntries []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &rawEntries); err != nil {
			t.Fatalf("unmarshal raw batch: %v", err)
		}
		if len(rawEntries) != maxFanOut {
			t.Fatalf("raw entries = %d, want %d", len(rawEntries), maxFanOut)
		}
		for i, raw := range rawEntries {
			if _, ok := raw["ms"]; !ok {
				t.Fatalf("entry %d lost ms key on the wire: %s", i, text[:min(len(text), 120)])
			}
			var ms int64
			if err := json.Unmarshal(raw["ms"], &ms); err != nil || ms < 0 {
				t.Fatalf("entry %d ms = %s (%v)", i, raw["ms"], err)
			}
			var timeoutMS int
			if err := json.Unmarshal(raw["timeout_ms"], &timeoutMS); err != nil || timeoutMS != 5000 {
				t.Fatalf("entry %d timeout_ms = %s (%v), want 5000", i, raw["timeout_ms"], err)
			}
		}
		var entries []manyAnswer
		if err := json.Unmarshal([]byte(text), &entries); err != nil {
			t.Fatalf("unmarshal batch: %v", err)
		}
		if len(entries) != maxFanOut {
			t.Fatalf("entries = %d, want %d", len(entries), maxFanOut)
		}
		spilled := 0
		for i, ans := range entries {
			if !ans.OK || ans.Server != "s" || ans.CommandName != "big" || ans.MS < 0 {
				t.Fatalf("entry %d lost status fields: %+v", i, ans)
			}
			s, ok := ans.Result.(string)
			if !ok {
				t.Fatalf("entry %d result = %T, want string or marker", i, ans.Result)
			}
			if strings.Contains(s, "[обрезано: ") {
				spilled++
				raw, err := os.ReadFile(dumpPath(t, s))
				if err != nil {
					t.Fatalf("entry %d dump: %v", i, err)
				}
				if len(raw) != bigN || strings.Trim(string(raw), "x") != "" {
					t.Fatalf("entry %d dump = %d bytes, want full %d-byte result", i, len(raw), bigN)
				}
				continue
			}
			if len(s) != bigN || strings.Trim(s, "x") != "" {
				t.Fatalf("entry %d kept result changed: %d bytes", i, len(s))
			}
		}
		if spilled == 0 {
			t.Fatal("oversized batch did not spill any element result")
		}
		if got := calls.Load(); got != maxFanOut {
			t.Fatalf("downstream calls = %d, want %d (no repeats)", got, maxFanOut)
		}
	})

	t.Run("oversized structured batch stays valid array", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		var calls atomic.Int32
		f := newFixture(t, &calls)
		_, cs := agentUXManager(t, f, "s")
		reqs := make([]any, maxFanOut)
		for i := range reqs {
			reqs[i] = map[string]any{"server": "s", "command_name": "blob", "parameters": map[string]any{"n": bigN}}
		}
		res := call(t, cs, "invoke_many", map[string]any{"calls": reqs, "maxBytes": 200000})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if len(text) > maxAllowedBytes || !json.Valid([]byte(text)) {
			t.Fatalf("batch invalid/oversized: %d bytes valid=%v", len(text), json.Valid([]byte(text)))
		}
		var entries []manyAnswer
		if err := json.Unmarshal([]byte(text), &entries); err != nil {
			t.Fatalf("unmarshal batch: %v", err)
		}
		if len(entries) != maxFanOut {
			t.Fatalf("entries = %d", len(entries))
		}
		spilled := 0
		for i, ans := range entries {
			if !ans.OK || ans.Server != "s" || ans.CommandName != "blob" {
				t.Fatalf("entry %d lost status: %+v", i, ans)
			}
			switch v := ans.Result.(type) {
			case map[string]any:
				blob, _ := v["blob"].(string)
				if len(blob) != bigN || v["label"] != "blob" {
					t.Fatalf("entry %d structured result changed", i)
				}
			case string:
				if !strings.Contains(v, "[обрезано: ") {
					t.Fatalf("entry %d result neither full object nor marker: %.100q", i, v)
				}
				raw, err := os.ReadFile(dumpPath(t, v))
				if err != nil {
					t.Fatalf("entry %d dump: %v", i, err)
				}
				var obj map[string]any
				if err := json.Unmarshal(raw, &obj); err != nil {
					t.Fatalf("entry %d dump not JSON object: %v", i, err)
				}
				if blob, _ := obj["blob"].(string); len(blob) != bigN || obj["label"] != "blob" {
					t.Fatalf("entry %d dump lost value", i)
				}
				spilled++
			default:
				t.Fatalf("entry %d result = %T", i, ans.Result)
			}
		}
		if spilled == 0 {
			t.Fatal("structured oversized batch spilled nothing")
		}
		if got := calls.Load(); got != maxFanOut {
			t.Fatalf("downstream calls = %d, want %d", got, maxFanOut)
		}
	})

	t.Run("oversized all-failed batch keeps isError and statuses", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		var calls atomic.Int32
		f := newFixture(t, &calls)
		_, cs := agentUXManager(t, f, "s")
		reqs := make([]any, maxFanOut)
		for i := range reqs {
			reqs[i] = map[string]any{"server": "s", "command_name": "boom", "parameters": map[string]any{}}
		}
		res := call(t, cs, "invoke_many", map[string]any{"calls": reqs})
		if !res.IsError {
			t.Fatalf("all-failed batch lost isError: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if len(text) > maxAllowedBytes || !json.Valid([]byte(text)) {
			t.Fatalf("failed batch invalid/oversized: %d bytes valid=%v", len(text), json.Valid([]byte(text)))
		}
		var entries []manyAnswer
		if err := json.Unmarshal([]byte(text), &entries); err != nil {
			t.Fatalf("unmarshal batch: %v", err)
		}
		if len(entries) != maxFanOut {
			t.Fatalf("entries = %d", len(entries))
		}
		spilled := 0
		for i, ans := range entries {
			if ans.OK || ans.Server != "s" || ans.CommandName != "boom" || ans.MS < 0 {
				t.Fatalf("entry %d lost status: %+v", i, ans)
			}
			if ans.Error == "" {
				t.Fatalf("entry %d lost error", i)
			}
			if strings.Contains(ans.Error, "[обрезано: ") {
				spilled++
				raw, err := os.ReadFile(dumpPath(t, ans.Error))
				if err != nil {
					t.Fatalf("entry %d error dump: %v", i, err)
				}
				if len(raw) != 200000 || strings.Trim(string(raw), "e") != "" {
					t.Fatalf("entry %d error dump = %d bytes, want full 200000", i, len(raw))
				}
				continue
			}
			if len(ans.Error) != 200000 || strings.Trim(ans.Error, "e") != "" {
				t.Fatalf("entry %d kept error changed: %d bytes", i, len(ans.Error))
			}
		}
		if spilled == 0 {
			t.Fatal("oversized failed batch shortened no error")
		}
		if got := calls.Load(); got != maxFanOut {
			t.Fatalf("downstream calls = %d, want %d", got, maxFanOut)
		}
	})

	t.Run("small batch unchanged", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		var calls atomic.Int32
		f := newFixture(t, &calls)
		_, cs := agentUXManager(t, f, "s")
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{"n": 10}},
			map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{"n": 12}},
		}})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, "[обрезано: ") {
			t.Fatalf("small batch cut: %.160q", text)
		}
		out := manyAnswers(t, res)
		if len(out) != 2 || out[0].Result != strings.Repeat("x", 10) || out[1].Result != strings.Repeat("x", 12) {
			t.Fatalf("small batch changed: %+v", out)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("downstream calls = %d, want 2", got)
		}
	})
}

// M-03b: an element with structuredContent AND a non-text block must not lose
// the block, in invoke_many and in unpackResult.
func TestAgentUXP0M03ElementAttachmentPreserved(t *testing.T) {
	ctx := context.Background()

	t.Run("unpackResult keeps structuredContent and image", func(t *testing.T) {
		res := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "screenshot"},
				p6R7Image("pngdata"),
			},
			StructuredContent: map[string]any{"ok": true, "id": 7},
		}
		val, err := (&Manager{}).unpackResult(ctx, res, 100000)
		if err != nil {
			t.Fatalf("unpackResult: %v", err)
		}
		got, ok := val.(*mcp.CallToolResult)
		if !ok {
			t.Fatalf("unpackResult = %T, want *mcp.CallToolResult with attachment", val)
		}
		if p6R7ImageBytes(t, got) != "pngdata" {
			t.Fatalf("unpackResult lost attachment: %#v", got.Content)
		}
		root, ok := got.StructuredContent.(map[string]any)
		if !ok || root["ok"] != true || asInt(t, root["id"]) != 7 {
			t.Fatalf("unpackResult lost structuredContent: %#v", got.StructuredContent)
		}

		// Structured-only answer keeps the bare structured value.
		plain := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: `{"ok":true}`}},
			StructuredContent: map[string]any{"ok": true},
		}
		val, err = (&Manager{}).unpackResult(ctx, plain, 100000)
		if err != nil {
			t.Fatalf("unpackResult plain: %v", err)
		}
		if obj, ok := val.(map[string]any); !ok || obj["ok"] != true {
			t.Fatalf("plain structured result changed: %T %#v", val, val)
		}
	})

	t.Run("invoke_many element keeps image beside structuredContent", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		f := newNestedFixture(t)
		f.tools["s"] = []nestedToolSpec{{name: "shot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: "screenshot"},
					p6R7Image("pngdata"),
				},
				StructuredContent: map[string]any{"ok": true, "id": 7},
			}, nil
		}}}
		_, cs := agentUXManager(t, f, "s")
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "s", "command_name": "shot", "parameters": map[string]any{}},
		}})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || !out[0].OK {
			t.Fatalf("answer: %+v", out)
		}
		obj, ok := out[0].Result.(map[string]any)
		if !ok {
			t.Fatalf("element result = %T, want CallToolResult object", out[0].Result)
		}
		content, ok := obj["content"].([]any)
		if !ok {
			t.Fatalf("element result has no content blocks: %#v", obj)
		}
		found := false
		for _, item := range content {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if block["type"] == "image" && block["mimeType"] == "image/png" && block["data"] == "cG5nZGF0YQ==" {
				found = true
			}
		}
		if !found {
			t.Fatalf("element result lost image block: %#v", content)
		}
		structured, ok := obj["structuredContent"].(map[string]any)
		if !ok || structured["ok"] != true || asInt(t, structured["id"]) != 7 {
			t.Fatalf("element result lost structuredContent: %#v", obj["structuredContent"])
		}
	})
}

func agentUXImages(t *testing.T, res *mcp.CallToolResult) []*mcp.ImageContent {
	t.Helper()
	var out []*mcp.ImageContent
	for _, item := range res.Content {
		if im, ok := item.(*mcp.ImageContent); ok {
			out = append(out, im)
		}
	}
	return out
}

// M-01 structured fallback: when structuredContent cannot be cut structurally,
// the text fallback previews the original text (never serialized JSON/base64)
// and keeps fitting attachments per block: an oversized block is skipped
// without dropping a smaller one beside it.
func TestAgentUXP0M01StructuredFallbackPerBlock(t *testing.T) {
	ctx := context.Background()

	t.Run("unsplittable structured fallback previews original text, no JSON/base64, keeps attachment", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		orig := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "hello log"},
				p6R7Image("pngdata-small"),
			},
			StructuredContent: map[string]any{"blob": strings.Repeat("Z", 6000)},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("fallback fabricated structuredContent: %#v", out.StructuredContent)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content blocks = %d, want text preview + small image", len(out.Content))
		}
		preview := resultText(t, out)
		if !strings.HasPrefix(preview, "hello log") {
			t.Fatalf("preview not original text: %.120q", preview)
		}
		if !strings.Contains(preview, "\n[обрезано: ") || !strings.HasSuffix(preview, "]") {
			t.Fatalf("fallback preview lost marker: %.160q", preview)
		}
		for _, bad := range []string{`"content"`, `"type":"image"`, "cG5nZGF0YS1zbWFsbA==", `"structuredContent"`} {
			if strings.Contains(preview, bad) {
				t.Fatalf("fallback preview leaks serialized/base64 %q: %.160q", bad, preview)
			}
		}
		if got := p6R7ImageBytes(t, out); got != "pngdata-small" {
			t.Fatalf("attachment lost: %q", got)
		}
		dumped := agentUXDumpResult(t, preview)
		if got := p6R7ImageBytes(t, dumped); got != "pngdata-small" {
			t.Fatalf("dump lost attachment: %q", got)
		}
		dumpedRoot, _ := dumped.StructuredContent.(map[string]any)
		if blob, _ := dumpedRoot["blob"].(string); len(blob) != 6000 {
			t.Fatalf("dump lost structured blob: %d bytes", len(blob))
		}
	})

	t.Run("unsplittable fallback keeps small attachment and spills big one", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		bigImage := strings.Repeat("q", 5000)
		orig := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: strings.Repeat("log ", 400)},
				p6R7Image("pngdata-small"),
				p6R7Image(bigImage),
			},
			StructuredContent: map[string]any{"blob": strings.Repeat("Z", 6000)},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1500)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content blocks = %d, want text preview + small image only", len(out.Content))
		}
		preview := resultText(t, out)
		if !strings.HasPrefix(preview, "log log ") {
			t.Fatalf("preview not original text: %.120q", preview)
		}
		if strings.Contains(preview, "cXFx") || strings.HasPrefix(preview, `{"`) {
			t.Fatalf("preview leaks JSON/base64: %.120q", preview)
		}
		if got := p6R7ImageBytes(t, out); got != "pngdata-small" {
			t.Fatalf("small attachment lost: %q", got)
		}
		dumped := agentUXDumpResult(t, preview)
		images := agentUXImages(t, dumped)
		if len(images) != 2 || string(images[1].Data) != bigImage {
			t.Fatalf("dump lost attachments: %d images", len(images))
		}
	})

	t.Run("structural cut keeps small attachment and spills big one", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		items := make([]any, 200)
		for i := range items {
			items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
		}
		bigImage := strings.Repeat("q", 5000)
		orig := &mcp.CallToolResult{
			Content: []mcp.Content{
				p6R7Image("pngdata-small"),
				p6R7Image(bigImage),
			},
			StructuredContent: map[string]any{"items": items},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, 1200)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structural cut lost shape: %T", out.StructuredContent)
		}
		if _, ok := root["_mcprig_truncated"].(map[string]any); !ok {
			t.Fatalf("structural cut marker missing: %#v", root)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content blocks = %d, want text + small image only", len(out.Content))
		}
		if got := p6R7ImageBytes(t, out); got != "pngdata-small" {
			t.Fatalf("small attachment lost beside big one: %q", got)
		}
		text := resultText(t, out)
		if wire := len(text) + nonTextBytes(nonTextContent(out.Content)); wire > 1200 {
			t.Fatalf("wire bytes %d > maxBytes 1200", wire)
		}
		meta, _ := root["_mcprig_truncated"].(map[string]any)
		local, _ := meta["local_path"].(string)
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read dump: %v", err)
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(raw, &dumped); err != nil {
			t.Fatalf("dump not raw CallToolResult: %v", err)
		}
		images := agentUXImages(t, &dumped)
		if len(images) != 2 || string(images[1].Data) != bigImage {
			t.Fatalf("dump lost attachments: %d images", len(images))
		}
	})
}

func agentUXDeepValue(depth int) any {
	var v any = []any{"x"}
	for i := 1; i < depth; i++ {
		v = []any{v}
	}
	return v
}

// M-03 batch cap: deeply nested values are tiny compact but huge indented; an
// oversized batch must serialize compactly without building giant indentation
// and must stay within the cap, valid JSON, fast, with every result intact.
func TestAgentUXP0M03BatchDeepCompactOversize(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	const depth = 800
	value := map[string]any{"deep": agentUXDeepValue(depth)}
	if compact := compactJSON(t, value); len(compact) > 20000 {
		t.Fatalf("fixture compact size %d > 20000", len(compact))
	}

	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "deep", handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			Depth int `json:"depth"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		return &mcp.CallToolResult{StructuredContent: map[string]any{"deep": agentUXDeepValue(in.Depth)}}, nil
	}}}
	_, cs := agentUXManager(t, f, "s")
	reqs := make([]any, maxFanOut)
	for i := range reqs {
		reqs[i] = map[string]any{"server": "s", "command_name": "deep", "parameters": map[string]any{"depth": depth}}
	}
	started := time.Now()
	res := call(t, cs, "invoke_many", map[string]any{"calls": reqs, "maxBytes": 200000})
	elapsed := time.Since(started)
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	if elapsed > 5*time.Second {
		t.Fatalf("deep compact batch took %s, want < 5s", elapsed)
	}
	text := resultText(t, res)
	if len(text) > maxAllowedBytes {
		t.Fatalf("batch %d bytes > maxAllowedBytes %d", len(text), maxAllowedBytes)
	}
	if len(text) > 100000 {
		t.Fatalf("batch %d bytes: deeply nested output appears indentation-bloated", len(text))
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("batch is not valid JSON: %.160q", text)
	}
	var entries []manyAnswer
	if err := json.Unmarshal([]byte(text), &entries); err != nil {
		t.Fatalf("unmarshal batch: %v", err)
	}
	if len(entries) != maxFanOut {
		t.Fatalf("entries = %d, want %d", len(entries), maxFanOut)
	}
	for i, ans := range entries {
		if !ans.OK || ans.Server != "s" || ans.CommandName != "deep" || ans.MS < 0 {
			t.Fatalf("entry %d lost status: %+v", i, ans)
		}
		v, ok := ans.Result.(map[string]any)
		if !ok {
			t.Fatalf("entry %d result = %T, want intact map without indentation-driven spill", i, ans.Result)
		}
		if _, ok := v["deep"]; !ok {
			t.Fatalf("entry %d kept result changed: %#v", i, v)
		}
	}
}

// Small batches keep the pretty jsonResult formatting.
func TestAgentUXP0M03SmallBatchStaysPretty(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "echo", handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	}}}
	_, cs := agentUXManager(t, f, "s")
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "echo", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "echo", "parameters": map[string]any{}},
	}})
	text := resultText(t, res)
	if !strings.HasPrefix(text, "[\n  {") || !strings.Contains(text, "\n    \"ok\": true") {
		t.Fatalf("small batch is not pretty JSON:\n%s", text)
	}
}

// M-03 spill failure: a failed dump write must not turn an already executed
// batch into a call error; the wire answer stays a valid JSON array with all
// statuses and an explicit spill-failure marker.
func TestAgentUXP0M03SpillFailurePreservesStatuses(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	var calls atomic.Int32
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 150000)}}}, nil
	}}}
	_, cs := agentUXManager(t, f, "s")

	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	spillWrite = func(*os.File, []byte) (int, error) {
		return 0, errors.New("/secret/data/disk: disk full")
	}

	reqs := make([]any, maxFanOut)
	for i := range reqs {
		reqs[i] = map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{}}
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": reqs, "maxBytes": 200000})
	if res.IsError {
		t.Fatalf("failed spill turned batch into tool error: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !json.Valid([]byte(text)) {
		t.Fatalf("batch after spill failure is not valid JSON: %.160q", text)
	}
	var entries []manyAnswer
	if err := json.Unmarshal([]byte(text), &entries); err != nil {
		t.Fatalf("unmarshal batch: %v", err)
	}
	if len(entries) != maxFanOut {
		t.Fatalf("entries = %d, want %d", len(entries), maxFanOut)
	}
	notice := 0
	for i, ans := range entries {
		if !ans.OK || ans.Server != "s" || ans.CommandName != "big" || ans.MS < 0 {
			t.Fatalf("entry %d lost status after spill failure: %+v", i, ans)
		}
		s, ok := ans.Result.(string)
		if !ok {
			t.Fatalf("entry %d result = %T", i, ans.Result)
		}
		if strings.Contains(s, "выгрузка") && strings.Contains(s, "недоступна") {
			for _, leak := range []string{"/secret", "disk full", "диск", "/"} {
				if strings.Contains(s, leak) {
					t.Fatalf("spill-failure marker leaks %q: %.200q", leak, s)
				}
			}
			if len(s) > 300 {
				t.Fatalf("spill-failure marker unbounded: %d bytes", len(s))
			}
			notice++
			continue
		}
		if len(s) != 150000 || strings.Trim(s, "x") != "" {
			t.Fatalf("entry %d kept result changed: %d bytes", i, len(s))
		}
	}
	if notice == 0 {
		t.Fatal("no explicit spill-failure marker in results")
	}
	if got := calls.Load(); got != maxFanOut {
		t.Fatalf("downstream calls = %d, want %d (no repeats)", got, maxFanOut)
	}
}

// M-03 error elements: a downstream isError result carrying structuredContent
// and an image keeps ok:false and error, and does not lose the attachment;
// plain text-only errors still carry result:null.
func TestAgentUXP0M03ErrorElementKeepsAttachment(t *testing.T) {
	fixture := func() *nestedFixture {
		f := newNestedFixture(t)
		f.tools["child"] = []nestedToolSpec{
			{name: "failshot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{
						&mcp.TextContent{Text: "сбой снимка"},
						p6R7Image("pngdata"),
					},
					StructuredContent: map[string]any{"ok": false, "code": 7},
				}, nil
			}},
			{name: "failtext", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
					&mcp.TextContent{Text: "просто ошибка"},
				}}, nil
			}},
		}
		return f
	}
	checkAnswer := func(t *testing.T, res *mcp.CallToolResult) {
		t.Helper()
		out := manyAnswers(t, res)
		if len(out) != 2 {
			t.Fatalf("answers = %d, want 2", len(out))
		}
		shot, text := out[0], out[1]
		if shot.OK || !strings.Contains(shot.Error, "сбой снимка") {
			t.Fatalf("error element lost ok:false/error: %+v", shot)
		}
		obj, ok := shot.Result.(map[string]any)
		if !ok {
			t.Fatalf("error element result = %T, want CallToolResult with attachment", shot.Result)
		}
		content, ok := obj["content"].([]any)
		if !ok {
			t.Fatalf("error element result has no content blocks: %#v", obj)
		}
		found := false
		for _, item := range content {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if block["type"] == "image" && block["mimeType"] == "image/png" && block["data"] == "cG5nZGF0YQ==" {
				found = true
			}
		}
		if !found {
			t.Fatalf("error element result lost image block: %#v", content)
		}
		structured, ok := obj["structuredContent"].(map[string]any)
		if !ok || asInt(t, structured["code"]) != 7 {
			t.Fatalf("error element result lost structuredContent: %#v", obj["structuredContent"])
		}
		if text.OK || !strings.Contains(text.Error, "просто ошибка") || text.Result != nil {
			t.Fatalf("plain text error changed shape: %+v", text)
		}
	}

	t.Run("direct", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		_, cs := agentUXManager(t, fixture(), "child")
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "child", "command_name": "failshot", "parameters": map[string]any{}},
			map[string]any{"server": "child", "command_name": "failtext", "parameters": map[string]any{}},
		}})
		if !res.IsError {
			t.Fatalf("all-failed batch lost isError: %s", resultText(t, res))
		}
		checkAnswer(t, res)
	})

	t.Run("nested", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		_, _, cs := agentUXNested(t, fixture(), "child")
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "infra/child", "command_name": "failshot", "parameters": map[string]any{}},
			map[string]any{"server": "infra/child", "command_name": "failtext", "parameters": map[string]any{}},
		}})
		if !res.IsError {
			t.Fatalf("all-failed nested batch lost isError: %s", resultText(t, res))
		}
		checkAnswer(t, res)
	})
}

func agentUXFakeDumpPath(dir string) (string, string) {
	pathLen := len(dir) + 1 + 20 // 16 hex chars + ".txt"
	return "/" + strings.Repeat("p", pathLen-1), strings.Repeat("t", 32)
}

func agentUXMarkerLen(t *testing.T, dir string, total int64) int {
	t.Helper()
	fakePath, token := agentUXFakeDumpPath(dir)
	target := (&Manager{}).locateToolOut(context.Background(), fakePath, token)
	m := target.marker(fakePath, total)
	maxLen := len(m(0))
	if total > 0 && int64(int(total)) == total {
		if l := len(m(int(total))); l > maxLen {
			maxLen = l
		}
	}
	return maxLen
}

// agentUXImageOfSize builds an image whose serialized JSON fits want bytes
// with the least leftover (base64 grows in 4-byte steps).
func agentUXImageOfSize(t *testing.T, want int) (*mcp.ImageContent, int) {
	t.Helper()
	overhead := len(compactJSON(t, p6R7Image("")))
	if want <= overhead {
		t.Fatalf("image size %d <= overhead %d", want, overhead)
	}
	n := (want - overhead) / 4 * 3
	if n < 0 {
		n = 0
	}
	for {
		size := len(compactJSON(t, p6R7Image(strings.Repeat("q", n))))
		if size > want {
			if n == 0 {
				t.Fatalf("cannot build image <= %d (overhead %d)", want, overhead)
			}
			n--
			continue
		}
		if len(compactJSON(t, p6R7Image(strings.Repeat("q", n+1)))) <= want {
			n++
			continue
		}
		return p6R7Image(strings.Repeat("q", n)), size
	}
}

// M-01 round 3: the marker/structural minimum must be reserved before fitting
// attachments, and the small attachment must survive beside a large one that
// nearly fills the budget (large is spilled).
func TestAgentUXP0M01SmallAttachmentBesideLarge(t *testing.T) {
	ctx := context.Background()
	smallSize := len(compactJSON(t, p6R7Image("small")))

	t.Run("raw keeps small when large fills budget", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		const maxBytes = 2000
		smallData := strings.Repeat("s", 400)
		smallImg := p6R7Image(smallData)
		smallSize := len(compactJSON(t, smallImg))
		markerLen := agentUXMarkerLen(t, dir, int64(maxBytes*2))
		blockBudget := maxBytes - markerLen
		if blockBudget <= smallSize*2 {
			t.Fatalf("fixture: block budget %d too small", blockBudget)
		}
		large, largeSize := agentUXImageOfSize(t, blockBudget-smallSize/2)
		if largeSize+smallSize <= blockBudget {
			t.Fatalf("fixture: large %d + small %d <= budget %d", largeSize, smallSize, blockBudget)
		}
		orig := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "raw log"},
			large,
			smallImg,
		}}
		if len(compactJSON(t, orig)) <= maxBytes {
			t.Fatalf("fixture raw payload %d <= maxBytes %d: no cut", len(compactJSON(t, orig)), maxBytes)
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, maxBytes)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if got := p6R7ImageBytes(t, out); got != smallData {
			t.Fatalf("raw cut dropped small attachment beside large: kept %d bytes", len(got))
		}
		if len(agentUXImages(t, out)) != 1 {
			t.Fatalf("raw cut kept %d images, want small only", len(agentUXImages(t, out)))
		}
		text := resultText(t, out)
		if !strings.HasPrefix(text, "raw log") || !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("raw preview changed: %.160q", text)
		}
		if wire := len(text) + nonTextBytes(nonTextContent(out.Content)); wire > maxBytes {
			t.Fatalf("raw wire %d > maxBytes %d", wire, maxBytes)
		}
		dumped := agentUXDumpResult(t, text)
		if got := len(agentUXImages(t, dumped)); got != 2 {
			t.Fatalf("raw dump lost attachments: %d images", got)
		}
	})

	t.Run("structured keeps small when large fills budget", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		const maxBytes = 2000
		large, largeSize := agentUXImageOfSize(t, maxBytes-50)
		if largeSize+smallSize <= maxBytes {
			t.Fatalf("fixture: large %d + small %d <= maxBytes %d", largeSize, smallSize, maxBytes)
		}
		items := make([]any, 200)
		for i := range items {
			items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
		}
		orig := &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "struct log"},
				large,
				p6R7Image("small"),
			},
			StructuredContent: map[string]any{"items": items},
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, maxBytes)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structured cut lost shape: %T", out.StructuredContent)
		}
		if _, ok := root["_mcprig_truncated"].(map[string]any); !ok {
			t.Fatalf("structured cut marker missing: %#v", root)
		}
		if got := p6R7ImageBytes(t, out); got != "small" {
			t.Fatalf("structured cut dropped small attachment beside large: kept %d bytes", len(got))
		}
		text := resultText(t, out)
		if wire := len(text) + nonTextBytes(nonTextContent(out.Content)); wire > maxBytes {
			t.Fatalf("structured wire %d > maxBytes %d", wire, maxBytes)
		}
		meta, _ := root["_mcprig_truncated"].(map[string]any)
		local, _ := meta["local_path"].(string)
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read dump: %v", err)
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(raw, &dumped); err != nil {
			t.Fatalf("dump not raw CallToolResult: %v", err)
		}
		if got := len(agentUXImages(t, &dumped)); got != 2 {
			t.Fatalf("structured dump lost attachments: %d images", got)
		}
	})

	t.Run("structural retry keeps fitting block", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		small := p6R7Image("small")
		medium, mediumSize := agentUXImageOfSize(t, smallSize+180)
		if mediumSize <= smallSize+100 {
			t.Fatalf("fixture: medium %d not > small %d + 100", mediumSize, smallSize)
		}
		items := make([]any, 80)
		for i := range items {
			items[i] = map[string]any{"id": i, "text": strings.Repeat("x", 20)}
		}
		structured := map[string]any{"pad": strings.Repeat("p", 1500), "items": items}
		compact := []byte(compactJSON(t, structured))
		fakePath, token := agentUXFakeDumpPath(dir)
		fakeRef := fakePath + "?t=" + token
		sc, isMap, err := newStructuredCut(compact, fakeRef, fakePath)
		if err != nil || !isMap {
			t.Fatalf("fixture skeleton: isMap=%v err=%v", isMap, err)
		}
		skeleton, err := json.Marshal(sc.root)
		if err != nil {
			t.Fatalf("marshal skeleton: %v", err)
		}
		skelSize := len(skeleton)
		maxBytes := skelSize + smallSize + 100
		if len(compact) <= maxBytes {
			t.Fatalf("fixture compact %d <= maxBytes %d", len(compact), maxBytes)
		}
		if smallSize+mediumSize > maxBytes || mediumSize > skelSize+100 {
			t.Fatalf("fixture sizes: skeleton %d small %d medium %d maxBytes %d", skelSize, smallSize, mediumSize, maxBytes)
		}
		orig := &mcp.CallToolResult{
			Content:           []mcp.Content{small, medium},
			StructuredContent: structured,
		}
		out, err := (&Manager{}).truncateResult(ctx, orig, maxBytes)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structural retry lost structured shape: %T", out.StructuredContent)
		}
		meta, _ := root["_mcprig_truncated"].(map[string]any)
		if meta == nil {
			t.Fatalf("structural retry marker missing: %#v", root)
		}
		if got := p6R7ImageBytes(t, out); got != "small" {
			t.Fatalf("structural retry dropped fitting small attachment: kept %d bytes", len(got))
		}
		text := resultText(t, out)
		if wire := len(text) + nonTextBytes(nonTextContent(out.Content)); wire > maxBytes {
			t.Fatalf("structural retry wire %d > maxBytes %d", wire, maxBytes)
		}
		local, _ := meta["local_path"].(string)
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("read dump: %v", err)
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(raw, &dumped); err != nil {
			t.Fatalf("dump not raw CallToolResult: %v", err)
		}
		if got := len(agentUXImages(t, &dumped)); got != 2 {
			t.Fatalf("structural retry dump lost attachments: %d images", got)
		}
	})
}

// M-03 cap: long ToolOutBase/Host markers cannot push the batch over cap.
// An absurd 200KB origin is uncarryable: non-degraded markers keep the full
// pointer and token, while degraded markers become the honest no-pointer
// notice (no misleading "сокращён", no local path/system error).
func TestAgentUXP0M03BatchLongMarkerCap(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 150000)}}}, nil
	}}}
	m, cs := agentUXManager(t, f, "s")
	base := "http://" + strings.Repeat("h", 200000) + ".invalid"
	m.ToolOutBase = base
	m.SetID = "main"
	m.ToolOutURL.Store(true)

	maxBytes := m.toolOutMarkerNeed(context.Background()) + 300
	if maxBytes >= maxAllowedBytes {
		t.Fatalf("fixture maxBytes %d leaves no room for batch cap %d", maxBytes, maxAllowedBytes)
	}
	reqs := make([]any, maxFanOut)
	for i := range reqs {
		reqs[i] = map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{}}
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": reqs, "maxBytes": maxBytes})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if len(text) > maxAllowedBytes {
		t.Fatalf("batch %d bytes > maxAllowedBytes %d with long markers", len(text), maxAllowedBytes)
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("batch is not valid JSON: %.160q", text)
	}
	entries := manyAnswers(t, res)
	if len(entries) != maxFanOut {
		t.Fatalf("entries = %d, want %d", len(entries), maxFanOut)
	}
	fullMarkers, noPointer := 0, 0
	for i, ans := range entries {
		if !ans.OK || ans.Server != "s" || ans.CommandName != "big" || ans.MS < 0 || ans.TimeoutMS != 0 {
			t.Fatalf("entry %d lost status fields: %+v", i, ans)
		}
		s, ok := ans.Result.(string)
		if !ok {
			t.Fatalf("entry %d result = %T", i, ans.Result)
		}
		if strings.Contains(s, "указатель сокращён") {
			t.Fatalf("entry %d uses misleading shortened-pointer notice: %.200q", i, s)
		}
		if strings.Contains(s, base) {
			if !strings.Contains(s, base+"/tool-out/main/") {
				t.Fatalf("non-degraded marker lost pointer: %.120q", s)
			}
			fullMarkers++
			j := strings.Index(s, "/tool-out/main/")
			if j < 0 {
				t.Fatalf("entry %d marker lost dump URL: %.200q", i, s)
			}
			u := s[j:]
			q := strings.Index(u, "?t=")
			if q < 0 {
				t.Fatalf("entry %d marker lost token: %.200q", i, s)
			}
			token := u[q+3:]
			if k := strings.IndexByte(token, ']'); k >= 0 {
				token = token[:k]
			}
			if len(token) != 32 || strings.Trim(token, strings.Repeat("0123456789abcdef", 2)) != "" {
				t.Fatalf("entry %d marker token broken: %q from %.200q", i, token, s)
			}
			continue
		}
		if !strings.Contains(s, "указатель опущен из-за лимита ответа") {
			t.Fatalf("entry %d degraded marker is not the honest no-pointer notice: %.200q", i, s)
		}
		if strings.Contains(s, "?t=") || strings.Contains(s, "/tool-out/") || strings.Contains(s, "локальный файл") || strings.Contains(s, "/tmp") {
			t.Fatalf("entry %d no-pointer notice leaked pointer/path: %.200q", i, s)
		}
		noPointer++
	}
	if fullMarkers == 0 {
		t.Fatal("no non-degraded marker left to verify full pointer/token")
	}
	if noPointer == 0 {
		t.Fatal("absurd-origin overflow did not degrade any marker to the no-pointer notice")
	}
}

// A base URL larger than the whole cap cannot carry an origin in any marker,
// so invoke_many refuses every element locally before any upstream runs: no
// side effects, no dumps, no false ok:true carrying an error string.
func TestAgentUXP0M03BatchOversizedBaseNoPointerNotice(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	var calls atomic.Int32
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 600000)}}}, nil
	}}}
	m, cs := agentUXManager(t, f, "s")
	base := "http://" + strings.Repeat("h", maxAllowedBytes+2000) + ".invalid"
	m.ToolOutBase = base
	m.SetID = "main"
	m.ToolOutURL.Store(true)

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{}},
	}, "maxBytes": 700000})
	if !res.IsError {
		t.Fatalf("refused batch is not an error: %s", resultText(t, res))
	}
	entries := manyAnswers(t, res)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	for i, ans := range entries {
		if ans.OK {
			t.Fatalf("entry %d is ok:true on a pre-call refusal: %+v", i, ans)
		}
		for _, want := range []string{"maxBytes", "URL", "700000", "вызов не отправлен"} {
			if !strings.Contains(ans.Error, want) {
				t.Fatalf("entry %d error lacks %q: %q", i, want, ans.Error)
			}
		}
		if strings.Contains(ans.Error, base) || strings.Contains(ans.Error, "см. _meta") {
			t.Fatalf("entry %d error leaks base/advice: %q", i, ans.Error)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("refused batch reached upstream: calls=%d", got)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("refused batch left dumps: %v", entries)
	}
}

// M-03 error elements: a failed cut/spill of an attachment-bearing isError
// result keeps ok:false and the upstream error, with an explicit safe preview
// notice instead of result:null; it never tells the caller to retry.
func TestAgentUXP0M03ErrorAttachmentSpillFailureNotice(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{{name: "failshot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{
				&mcp.TextContent{Text: "сбой снимка"},
				p6R7Image("pngdata"),
			},
			StructuredContent: map[string]any{"blob": strings.Repeat("Z", 6000)},
		}, nil
	}}}
	_, cs := agentUXManager(t, f, "s")

	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	spillWrite = func(*os.File, []byte) (int, error) {
		return 0, errors.New("/secret/data/disk: disk full")
	}

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "failshot", "parameters": map[string]any{}},
	}, "maxBytes": 1200})
	if !res.IsError {
		t.Fatalf("all-failed batch lost isError: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 1 {
		t.Fatalf("answers = %d, want 1", len(out))
	}
	ans := out[0]
	if ans.OK || !strings.Contains(ans.Error, "сбой снимка") {
		t.Fatalf("error element lost ok:false/original error: %+v", ans)
	}
	notice, ok := ans.Result.(string)
	if !ok || notice == "" {
		t.Fatalf("error attachment spill failure returned result = %T %v, want explicit notice", ans.Result, ans.Result)
	}
	if !strings.Contains(notice, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
		t.Fatalf("unexpected error attachment notice: %.200q", notice)
	}
	for _, leak := range []string{"/secret", "disk full", "диск", "/"} {
		if strings.Contains(notice, leak) {
			t.Fatalf("error notice leaks %q: %.200q", leak, notice)
		}
	}
}

// agentUXFastMCPSkeletonSize mirrors fitFastMCPWrap's skeleton: total_items is
// counted on the original inner value BEFORE clearArrays empties the arrays.
func agentUXFastMCPSkeletonSize(t *testing.T, compact []byte, ref, localPath string) int {
	t.Helper()
	inner, ok := parseFastMCPWrap(compact)
	if !ok {
		t.Fatalf("fixture is not a FastMCP wrapper")
	}
	totalItems := countItems(inner)
	rawInner := []byte("[]")
	if m, ok := inner.(map[string]any); ok {
		clearArrays(m)
		var err error
		rawInner, err = json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal cleared inner: %v", err)
		}
	}
	meta := map[string]any{
		"original_bytes": len(compact),
		"returned_items": 0,
		"total_items":    totalItems,
		"ref":            ref,
	}
	if localPath != "" {
		meta["local_path"] = localPath
	}
	root := map[string]any{"result": string(rawInner), "_mcprig_truncated": meta}
	raw, err := json.Marshal(root)
	if err != nil {
		t.Fatalf("marshal FastMCP skeleton: %v", err)
	}
	return len(raw)
}

// M-01 round 4: the FastMCP skeleton estimate must equal the real skeleton
// (total_items counted before clearArrays). At the exact budget boundary where
// the real skeleton fits with one attachment, the result keeps the structure
// and that one fitting attachment, not zero blocks.
func TestAgentUXP0M01FastMCPSkeletonBoundary(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dumpDir(t, dir)

	items := make([]any, 1200)
	for i := range items {
		items[i] = map[string]any{"id": i}
	}
	structured := map[string]any{"result": compactJSON(t, map[string]any{"items": items})}
	compact := []byte(compactJSON(t, structured))

	small := p6R7Image("a")
	second := p6R7Image("second")
	s1 := len(compactJSON(t, small))
	s2 := len(compactJSON(t, second))
	if s1 >= s2 {
		t.Fatalf("fixture sizes: small %d >= second %d", s1, s2)
	}

	fakePath, token := agentUXFakeDumpPath(dir)
	fakeRef := fakePath + "?t=" + token
	wantSkeleton := agentUXFastMCPSkeletonSize(t, compact, fakeRef, fakePath)
	if got, ok := structuredSkeletonSize(compact, fakeRef, fakePath); !ok || got != wantSkeleton {
		t.Fatalf("structuredSkeletonSize = %d ok=%v, want real FastMCP skeleton %d", got, ok, wantSkeleton)
	}

	maxBytes := wantSkeleton + s1 + s2 - 1
	if len(compact) <= maxBytes {
		t.Fatalf("fixture compact %d <= maxBytes %d", len(compact), maxBytes)
	}
	orig := &mcp.CallToolResult{
		Content:           []mcp.Content{small, second},
		StructuredContent: structured,
	}
	out, err := (&Manager{}).truncateResult(ctx, orig, maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("FastMCP cut lost structured shape: %T", out.StructuredContent)
	}
	meta, _ := root["_mcprig_truncated"].(map[string]any)
	if meta == nil {
		t.Fatalf("FastMCP cut marker missing: %#v", root)
	}
	if got := meta["total_items"]; got != 1200 {
		t.Fatalf("FastMCP total_items = %v, want 1200", got)
	}
	if got := p6R7ImageBytes(t, out); got != "a" {
		t.Fatalf("FastMCP boundary kept attachment = %q (len %d), want the fitting small attachment", got, len(got))
	}
	if images := agentUXImages(t, out); len(images) != 1 {
		t.Fatalf("FastMCP boundary kept %d attachments, want 1", len(images))
	}
	text := resultText(t, out)
	if wire := len(text) + nonTextBytes(nonTextContent(out.Content)); wire > maxBytes {
		t.Fatalf("FastMCP boundary wire %d > maxBytes %d", wire, maxBytes)
	}
	local, _ := meta["local_path"].(string)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("dump not raw CallToolResult: %v", err)
	}
	if got := len(agentUXImages(t, &dumped)); got != 2 {
		t.Fatalf("FastMCP boundary dump lost attachments: %d images", got)
	}
}

// M-03 round 5: a normal origin survives bounded degradation as an absolute
// origin+canonical-path+token pointer, including a set id literally "tool-out";
// the pointer equals toolOutURL and its token matches the dump owner.
func TestAgentUXP0M05ShortPointerOriginAndSetID(t *testing.T) {
	for _, setID := range []string{"main", "tool-out"} {
		t.Run("setid_"+setID, func(t *testing.T) {
			// A long dump directory makes the full marker exceed the 512-byte
			// preview budget (marker alone), while the origin+canonical short
			// pointer still fits it; this forces degradation with a normal origin.
			longDir := t.TempDir()
			for i := 0; i < 60; i++ {
				longDir = filepath.Join(longDir, "dddddddd")
			}
			if err := os.MkdirAll(toolout.Dir(longDir), 0o700); err != nil {
				t.Fatalf("mkdir long dump dir: %v", err)
			}
			t.Setenv("MCPRIG_DATA_DIR", longDir)
			ctx := context.Background()
			m := &Manager{SetID: setID}
			m.ToolOutBase = "http://mcp.example:8080"
			m.ToolOutURL.Store(true)

			val := strings.Repeat("x", 1024)
			probe, err := m.spillManyValue(ctx, val)
			if err != nil {
				t.Fatalf("probe spill: %v", err)
			}
			if probe.full == "" || probe.short == "" || len(probe.full) <= len(probe.short) {
				t.Fatalf("fixture short pointer not shorter: full=%d short=%d", len(probe.full), len(probe.short))
			}
			saving := len(probe.full) - len(probe.short)
			if saving < 8 {
				t.Fatalf("fixture saving too small: %d", saving)
			}

			out := make([]manyAnswer, maxFanOut)
			for i := range out {
				out[i] = manyAnswer{OK: true, Server: "s", CommandName: "big", Result: val, MS: 1}
			}
			fullOut := make([]manyAnswer, len(out))
			copy(fullOut, out)
			for i := range fullOut {
				fullOut[i].Result = probe.full
			}
			fullRaw, err := json.Marshal(fullOut)
			if err != nil {
				t.Fatalf("marshal full layout: %v", err)
			}
			const wantShort = 3
			need := wantShort*saving - saving/2
			if need <= 0 || need >= len(fullRaw) {
				t.Fatalf("fixture need=%d fullRaw=%d", need, len(fullRaw))
			}
			capBytes := len(fullRaw) - need
			res, err := m.capManyBatch(ctx, out, capBytes)
			if err != nil {
				t.Fatalf("capManyBatch: %v", err)
			}
			text := resultText(t, res)
			if len(text) > capBytes {
				t.Fatalf("batch %d bytes > cap %d", len(text), capBytes)
			}
			if !json.Valid([]byte(text)) {
				t.Fatalf("batch is not valid JSON: %.160q", text)
			}
			entries := manyAnswers(t, res)
			if len(entries) != maxFanOut {
				t.Fatalf("entries = %d, want %d", len(entries), maxFanOut)
			}
			prefix := "http://mcp.example:8080/tool-out/" + setID + "/"
			dataDir := os.Getenv("MCPRIG_DATA_DIR")
			shortCount, fullCount := 0, 0
			for i, ans := range entries {
				if !ans.OK || ans.Server != "s" || ans.CommandName != "big" || ans.MS != 1 {
					t.Fatalf("entry %d lost statuses: %+v", i, ans)
				}
				s, ok := ans.Result.(string)
				if !ok {
					t.Fatalf("entry %d result = %T", i, ans.Result)
				}
				if strings.Contains(s, "указатель опущен") || strings.Contains(s, "указатель сокращён") {
					t.Fatalf("entry %d degraded to no-pointer notice despite normal origin: %.200q", i, s)
				}
				if !strings.Contains(s, prefix) {
					t.Fatalf("entry %d pointer lacks absolute origin+canonical path %q: %.200q", i, prefix, s)
				}
				if strings.Contains(s, dataDir) {
					fullCount++
					continue
				}
				const marker = "полный ответ — "
				j := strings.Index(s, marker)
				if j < 0 {
					t.Fatalf("entry %d short marker lost pointer prose: %.200q", i, s)
				}
				rest := s[j+len(marker):]
				k := strings.IndexByte(rest, ']')
				if k < 0 {
					t.Fatalf("entry %d short marker not closed: %.200q", i, s)
				}
				ref := rest[:k]
				u, err := url.Parse(ref)
				if err != nil || u.Scheme != "http" || u.Host != "mcp.example:8080" {
					t.Fatalf("entry %d short ref not absolute origin: %q (%v)", i, ref, err)
				}
				if u.Path != "/tool-out/"+setID+"/"+filepath.Base(u.Path) {
					t.Fatalf("entry %d short ref canonical path wrong: %q", i, u.Path)
				}
				token := u.Query().Get("t")
				if len(token) != 32 || strings.Trim(token, strings.Repeat("0123456789abcdef", 2)) != "" {
					t.Fatalf("entry %d short ref token broken: %q", i, token)
				}
				name := filepath.Base(u.Path)
				dumpPath := filepath.Join(toolout.Dir(dataDir), name+".txt")
				if _, err := os.Stat(dumpPath); err != nil {
					t.Fatalf("entry %d short pointer target missing: %v", i, err)
				}
				owner, err := os.ReadFile(toolout.OwnerPath(dumpPath))
				if err != nil {
					t.Fatalf("entry %d read dump owner: %v", i, err)
				}
				if !strings.Contains(string(owner), token) {
					t.Fatalf("entry %d token %q not in dump owner %q", i, token, owner)
				}
				if want := m.toolOutURL(ctx, dumpPath, token); want != ref {
					t.Fatalf("entry %d short ref %q != toolOutURL %q", i, ref, want)
				}
				shortCount++
			}
			if shortCount != wantShort {
				t.Fatalf("short markers = %d, want %d", shortCount, wantShort)
			}
			if fullCount != maxFanOut-wantShort {
				t.Fatalf("full markers = %d, want %d", fullCount, maxFanOut-wantShort)
			}
		})
	}
}

// Mixed batch over the 1 MiB wire cap: the largest element is an isError
// result carrying structuredContent + an image. The batch cap spills its
// result to the dump, keeps ok:false and the error text, and the image bytes
// are reachable through the returned dump link; every call ran exactly once.
func TestAgentUXP0M03MixedBatchErrorAttachmentSpill(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	imageData := strings.Repeat("q", 700000)
	blob := strings.Repeat("z", 1000)
	var errCalls, big1Calls, big2Calls atomic.Int32
	f := newNestedFixture(t)
	f.tools["s"] = []nestedToolSpec{
		{name: "big1", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			big1Calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("a", 300000)}}}, nil
		}},
		{name: "big2", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			big2Calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("b", 300000)}}}, nil
		}},
		{name: "errshot", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			errCalls.Add(1)
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{
					&mcp.TextContent{Text: "сбой снимка"},
					p6R7Image(imageData),
				},
				StructuredContent: map[string]any{"ok": false, "blob": blob},
			}, nil
		}},
	}
	_, cs := agentUXManager(t, f, "s")
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "big1", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "errshot", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "big2", "parameters": map[string]any{}},
	}, "maxBytes": maxAllowedBytes})
	if res.IsError {
		t.Fatalf("mixed batch became tool error: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if len(text) > maxAllowedBytes || !json.Valid([]byte(text)) {
		t.Fatalf("batch wire %d bytes valid=%v", len(text), json.Valid([]byte(text)))
	}
	entries := manyAnswers(t, res)
	if len(entries) != 3 {
		t.Fatalf("entries=%d, want 3", len(entries))
	}
	if !entries[0].OK || entries[0].Result != strings.Repeat("a", 300000) || entries[0].CommandName != "big1" {
		t.Fatalf("entry 0 changed: ok=%v cmd=%s", entries[0].OK, entries[0].CommandName)
	}
	if !entries[2].OK || entries[2].Result != strings.Repeat("b", 300000) || entries[2].CommandName != "big2" {
		t.Fatalf("entry 2 changed: ok=%v cmd=%s", entries[2].OK, entries[2].CommandName)
	}
	errEntry := entries[1]
	if errEntry.OK || errEntry.CommandName != "errshot" || !strings.Contains(errEntry.Error, "сбой снимка") {
		t.Fatalf("error element lost ok:false/reason: %+v", errEntry)
	}
	marker, ok := errEntry.Result.(string)
	if !ok || !strings.Contains(marker, "\n[обрезано: ") || !strings.Contains(marker, "полный ответ — ") {
		t.Fatalf("error element result is not a dump marker: %T %.160q", errEntry.Result, errEntry.Result)
	}
	raw, err := os.ReadFile(dumpPath(t, marker))
	if err != nil {
		t.Fatalf("read error element dump: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("error element dump is not raw CallToolResult: %v", err)
	}
	if !dumped.IsError || p6R7ImageBytes(t, &dumped) != imageData {
		t.Fatalf("dump lost IsError/image: isErr=%v image=%d", dumped.IsError, len(p6R7ImageBytes(t, &dumped)))
	}
	root, ok := dumped.StructuredContent.(map[string]any)
	if !ok || root["blob"] != blob {
		t.Fatalf("dump lost structuredContent: %#v", dumped.StructuredContent)
	}
	if got := errCalls.Load(); got != 1 {
		t.Fatalf("errshot calls=%d, want 1", got)
	}
	if got := big1Calls.Load(); got != 1 {
		t.Fatalf("big1 calls=%d, want 1", got)
	}
	if got := big2Calls.Load(); got != 1 {
		t.Fatalf("big2 calls=%d, want 1", got)
	}
}

// Deeply nested JSON must not enter the structural cut (collectArrays copies
// the path at every node): the depth guard rejects it and the existing text
// fallback answers, keeping the dump, and the proxy stays usable.
func TestAgentUXDeepStructuredFallsBackToText(t *testing.T) {
	deep := func(depth int) any {
		var v any = map[string]any{"leaf": "x"}
		for i := 0; i < depth; i++ {
			v = map[string]any{"a": v}
		}
		return v
	}
	deepInner, err := json.Marshal(deep(200))
	if err != nil {
		t.Fatalf("marshal deep fixture: %v", err)
	}
	cases := []struct {
		name       string
		structured any
		compact    []byte
	}{
		{"deep object", deep(200), deepInner},
		{"deep FastMCP wrapper", map[string]any{"result": string(deepInner)}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compact := tc.compact
			if compact == nil {
				var err error
				compact, err = json.Marshal(tc.structured)
				if err != nil {
					t.Fatalf("marshal wrapper: %v", err)
				}
			}
			if !structuredTooDeep(compact) {
				t.Fatalf("depth guard did not reject depth 200")
			}
			if _, ok, err := newStructuredCut(compact, "ref", ""); err != nil || ok {
				t.Fatalf("newStructuredCut accepted deep tree: ok=%v err=%v", ok, err)
			}
			if _, ok := structuredSkeletonSize(compact, "ref", ""); ok {
				t.Fatalf("structuredSkeletonSize accepted deep tree")
			}

			dir := t.TempDir()
			dumpDir(t, dir)
			structured := tc.structured
			tools := map[string]p1Tool{
				"deep": {fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					return &mcp.CallToolResult{
						Content:           []mcp.Content{&mcp.TextContent{Text: "ignored"}},
						StructuredContent: structured,
					}, nil
				}},
				"plain": {fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
				}},
			}
			m, _ := p1Manager(t, nil, tools)
			maxBytes := 512
			if need := m.toolOutMarkerNeed(context.Background()); need > maxBytes {
				maxBytes = need
			}
			cs := clientFor(t, m.Server())
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "deep", "parameters": map[string]any{}, "maxBytes": maxBytes,
			})
			if res.IsError {
				t.Fatalf("deep structured answer failed: %s", resultText(t, res))
			}
			if res.StructuredContent != nil {
				t.Fatalf("fallback fabricated StructuredContent: %T", res.StructuredContent)
			}
			text := resultText(t, res)
			if len(text) > maxBytes || !strings.HasPrefix(text, "{") || !strings.Contains(text, "\n[обрезано: ") {
				t.Fatalf("text fallback wrong: len=%d %.120q", len(text), text)
			}
			info := p1Pointer(t, res)
			local, _ := info["local_path"].(string)
			if local == "" {
				t.Fatalf("fallback lost dump pointer: %#v", info)
			}
			raw, err := os.ReadFile(local)
			if err != nil {
				t.Fatalf("read dump: %v", err)
			}
			if string(raw) != string(compact) {
				t.Fatalf("dump does not hold full compact JSON: %d vs %d", len(raw), len(compact))
			}
			next := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "plain", "parameters": map[string]any{},
			})
			if next.IsError || resultText(t, next) != "ok" {
				t.Fatalf("next call after deep fallback failed: %s", resultText(t, next))
			}
		})
	}
}

// M-01/struct: a wide tree below the depth cap must also stop before the
// path-copying structural walk; it falls back to the text cut with the dump
// preserved, and the proxy keeps serving the next call.
func TestAgentUXWideStructuredFallsBackToText(t *testing.T) {
	// 3 + 7*N slots (root, items array, inner arrays and strings): 45000 gives
	// ~315k slots, comfortably above the 262144 path-slot budget.
	inner := make([]any, 45000)
	for i := range inner {
		inner[i] = []any{"x"}
	}
	wide := map[string]any{"items": inner}
	compact, err := json.Marshal(wide)
	if err != nil {
		t.Fatalf("marshal wide fixture: %v", err)
	}
	if d := jsonMaxDepth(compact); d >= structuredMaxDepth {
		t.Fatalf("fixture depth %d must stay below %d", d, structuredMaxDepth)
	}
	if !structuredPathBudgetExceeded(wide) {
		t.Fatalf("wide fixture did not exceed path-slot budget")
	}
	if structuredTooDeep(compact) {
		t.Fatalf("wide fixture must not be rejected by depth")
	}
	if _, ok, err := newStructuredCut(compact, "ref", ""); err != nil || ok {
		t.Fatalf("newStructuredCut accepted wide tree: ok=%v err=%v", ok, err)
	}
	if _, ok := structuredSkeletonSize(compact, "ref", ""); ok {
		t.Fatalf("structuredSkeletonSize accepted wide tree")
	}

	dir := t.TempDir()
	dumpDir(t, dir)
	tools := map[string]p1Tool{
		"wide": {fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "ignored"}},
				StructuredContent: wide,
			}, nil
		}},
		"plain": {fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		}},
	}
	m, _ := p1Manager(t, nil, tools)
	cs := clientFor(t, m.Server())
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "wide", "parameters": map[string]any{}, "maxBytes": 1000,
	})
	if res.IsError {
		t.Fatalf("wide structured answer failed: %s", resultText(t, res))
	}
	if res.StructuredContent != nil {
		t.Fatalf("fallback fabricated StructuredContent: %T", res.StructuredContent)
	}
	text := resultText(t, res)
	if len(text) > 1000 || !strings.HasPrefix(text, "{") || !strings.Contains(text, "\n[обрезано: ") {
		t.Fatalf("wide text fallback wrong: len=%d %.120q", len(text), text)
	}
	info := p1Pointer(t, res)
	local, _ := info["local_path"].(string)
	if local == "" {
		t.Fatalf("wide fallback lost dump pointer: %#v", info)
	}
	raw, err := os.ReadFile(local)
	if err != nil || string(raw) != string(compact) {
		t.Fatalf("wide fallback dump: err=%v len=%d want %d", err, len(raw), len(compact))
	}
	next := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "parameters": map[string]any{},
	})
	if next.IsError || resultText(t, next) != "ok" {
		t.Fatalf("next call after wide fallback failed: %s", resultText(t, next))
	}
}

// Depth boundary: exactly structuredMaxDepth stays structural, one deeper
// falls back to text (dump preserved).
func TestAgentUXDeepDepthBoundary(t *testing.T) {
	withDepth := func(want int) (map[string]any, []byte) {
		var v any = map[string]any{"items": []any{"x"}}
		for d := 2; d < want; d++ {
			v = map[string]any{"a": v}
		}
		root, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("fixture root not object")
		}
		raw, err := json.Marshal(root)
		if err != nil {
			t.Fatalf("marshal depth %d: %v", want, err)
		}
		if got := jsonMaxDepth(raw); got != want {
			t.Fatalf("fixture depth=%d, want %d", got, want)
		}
		return root, raw
	}
	okRoot, okRaw := withDepth(structuredMaxDepth)
	if structuredTooDeep(okRaw) {
		t.Fatalf("depth %d rejected by depth guard", structuredMaxDepth)
	}
	if _, ok, err := newStructuredCut(okRaw, "ref", ""); err != nil || !ok {
		t.Fatalf("depth %d newStructuredCut: ok=%v err=%v", structuredMaxDepth, ok, err)
	}
	deepRoot, deepRaw := withDepth(structuredMaxDepth + 1)
	if !structuredTooDeep(deepRaw) {
		t.Fatalf("depth %d not rejected by depth guard", structuredMaxDepth+1)
	}
	if _, ok, err := newStructuredCut(deepRaw, "ref", ""); err != nil || ok {
		t.Fatalf("depth %d newStructuredCut: ok=%v err=%v", structuredMaxDepth+1, ok, err)
	}
	_ = okRoot
	_ = deepRoot
}
