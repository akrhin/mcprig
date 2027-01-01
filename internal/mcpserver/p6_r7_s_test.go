package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func p6R7Image(data string) *mcp.ImageContent {
	return &mcp.ImageContent{MIMEType: "image/png", Data: []byte(data)}
}

func p6R7ImageBytes(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	for _, item := range res.Content {
		if im, ok := item.(*mcp.ImageContent); ok && im.MIMEType == "image/png" {
			return string(im.Data)
		}
	}
	return ""
}

func p6R7WireBytes(t *testing.T, res *mcp.CallToolResult) int {
	t.Helper()
	total := 0
	for i, item := range res.Content {
		if i == 0 {
			if txt, ok := item.(*mcp.TextContent); ok {
				total += len(txt.Text)
				continue
			}
		}
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatalf("marshal content %d: %v", i, err)
		}
		total += len(raw)
	}
	return total
}

func p6R7BigItems() []any {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
	}
	return items
}

// R7 item 2(a): a small attachment shares maxBytes with content[0], both for
// plain structural cuts and FastMCP wrappers; total wire bytes <= maxBytes and
// the attachment stays on the wire.
func TestP6R7MixedSharedBudgetSmallAttachment(t *testing.T) {
	const maxBytes = 1200
	cases := []struct {
		name       string
		structured any
		fastmcp    bool
	}{
		{"structured", map[string]any{"items": p6R7BigItems()}, false},
		{"fastmcp", map[string]any{"result": compactJSON(t, map[string]any{"items": p6R7BigItems()})}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			orig := &mcp.CallToolResult{
				Content:           []mcp.Content{p6R7Image("pngdata")},
				StructuredContent: tc.structured,
			}
			origCompact := compactJSON(t, tc.structured)
			out, err := (&Manager{}).truncateResult(context.Background(), orig, maxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			if len(out.Content) != 2 {
				t.Fatalf("content = %d items, want text + attachment", len(out.Content))
			}
			if got := p6R7ImageBytes(t, out); got != "pngdata" {
				t.Fatalf("attachment = %q", got)
			}
			if wire := p6R7WireBytes(t, out); wire > maxBytes {
				t.Fatalf("wire bytes %d > maxBytes %d (content[0]+attachment share one budget)", wire, maxBytes)
			}
			text := resultText(t, out)
			if !json.Valid([]byte(text)) || len(text) > maxBytes {
				t.Fatalf("content[0] text invalid or over budget: %d bytes", len(text))
			}
			root, ok := out.StructuredContent.(map[string]any)
			if !ok {
				t.Fatalf("structuredContent = %T", out.StructuredContent)
			}
			meta, ok := root["_mcprig_truncated"].(map[string]any)
			if !ok {
				t.Fatalf("marker missing: %#v", root)
			}
			if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
				t.Fatalf("original_bytes = %d, want %d", got, len(origCompact))
			}
			if tc.fastmcp {
				if _, ok := root["result"].(string); !ok {
					t.Fatalf("FastMCP result string lost: %#v", root)
				}
			}
			// Dump keeps the full raw response (attachment + structure).
			local, _ := meta["local_path"].(string)
			raw, err := os.ReadFile(local)
			if err != nil {
				t.Fatalf("read dump: %v", err)
			}
			var dumped mcp.CallToolResult
			if err := json.Unmarshal(raw, &dumped); err != nil {
				t.Fatalf("dump not raw CallToolResult: %v", err)
			}
			if got := p6R7ImageBytes(t, &dumped); got != "pngdata" {
				t.Fatalf("dump attachment = %q", got)
			}
		})
	}
}

// R7 item 2(b): an attachment that does not fit the shared budget (either
// larger than maxBytes or larger than the remainder left by content[0]) is
// absent from the wire, intact in the dump, and original_bytes stays the
// original compact structure size. FastMCP included.
func TestP6R7MixedSharedBudgetAttachmentDropped(t *testing.T) {
	const maxBytes = 1200
	// Large attachment > maxBytes.
	bigData := strings.Repeat("z", 2000)
	// Smaller attachment < maxBytes but leaving a remainder too small for the
	// structural skeleton/marker (~1040 encoded bytes vs 1200 cap).
	edgeData := strings.Repeat("a", 790)
	cases := []struct {
		name       string
		structured any
		fastmcp    bool
		data       string
	}{
		{"structured over limit", map[string]any{"items": p6R7BigItems()}, false, bigData},
		{"fastmcp over limit", map[string]any{"result": compactJSON(t, map[string]any{"items": p6R7BigItems()})}, true, bigData},
		{"structured over remainder", map[string]any{"items": p6R7BigItems()}, false, edgeData},
		{"fastmcp over remainder", map[string]any{"result": compactJSON(t, map[string]any{"items": p6R7BigItems()})}, true, edgeData},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			orig := &mcp.CallToolResult{
				Content:           []mcp.Content{p6R7Image(tc.data)},
				StructuredContent: tc.structured,
			}
			origCompact := compactJSON(t, tc.structured)
			blockSize := nonTextBytes(orig.Content)
			if tc.name == "structured over remainder" || tc.name == "fastmcp over remainder" {
				if blockSize >= maxBytes || maxBytes-blockSize > 200 {
					t.Fatalf("edge fixture block %d must be < maxBytes %d with a tiny remainder", blockSize, maxBytes)
				}
			}
			out, err := (&Manager{}).truncateResult(context.Background(), orig, maxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			if got := p6R7ImageBytes(t, out); got != "" {
				t.Fatalf("attachment must be absent from wire, got %d bytes", len(got))
			}
			if len(out.Content) != 1 {
				t.Fatalf("wire content = %d items, want only content[0]", len(out.Content))
			}
			if wire := p6R7WireBytes(t, out); wire > maxBytes {
				t.Fatalf("wire bytes %d > maxBytes %d", wire, maxBytes)
			}
			root, ok := out.StructuredContent.(map[string]any)
			if !ok {
				t.Fatalf("structuredContent = %T, want structural cut", out.StructuredContent)
			}
			meta, ok := root["_mcprig_truncated"].(map[string]any)
			if !ok {
				t.Fatalf("marker missing: %#v", root)
			}
			if got := asInt(t, meta["original_bytes"]); got != len(origCompact) {
				t.Fatalf("original_bytes = %d, want original compact structure %d", got, len(origCompact))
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
			if got := p6R7ImageBytes(t, &dumped); got != tc.data {
				t.Fatalf("dump attachment lost/changed: %d bytes, want %d", len(got), len(tc.data))
			}
		})
	}
}

// R7 item 3 (unit): annotateNestedCut must keep already-delivered attachment
// blocks when the inner dump is unavailable, both structured and text cuts.
func TestP6R7AnnotateMixedCutPreservesAttachment(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	token := "3c7e9a1b" + "5d2f4e6a" + "8c0b1d3f" + "5a7e9c2d"
	missing := filepath.Join(dir, "0123456789abcdef.txt")
	t.Run("structured unavailable", func(t *testing.T) {
		root := map[string]any{
			"items": []any{"a", "b"},
			"_mcprig_truncated": map[string]any{
				"original_bytes": 50, "returned_items": 2, "total_items": 4,
				"ref": missing + "?t=" + token, "local_path": missing,
			},
		}
		text := compactJSON(t, root)
		res := &mcp.CallToolResult{
			IsError:           true,
			StructuredContent: root,
			Content:           []mcp.Content{&mcp.TextContent{Text: text}, p6R7Image("keep-png")},
		}
		out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
		if got := p6R7ImageBytes(t, out); got != "keep-png" {
			t.Fatalf("attachment lost on annotation: %q", got)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content = %d items, want text + attachment", len(out.Content))
		}
		outRoot, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("StructuredContent = %T", out.StructuredContent)
		}
		meta, _ := outRoot["_mcprig_truncated"].(map[string]any)
		if _, has := meta["ref"]; has {
			t.Fatalf("inner ref kept: %v", meta)
		}
		if _, has := meta["local_path"]; has {
			t.Fatalf("inner local_path kept: %v", meta)
		}
		if note, _ := meta["note"].(string); !strings.Contains(note, "полный ответ внутреннего набора недоступен") {
			t.Fatalf("note = %q", note)
		}
		gotText := resultText(t, out)
		if !json.Valid([]byte(gotText)) || strings.Contains(gotText, token) || strings.Contains(gotText, "?t=") {
			t.Fatalf("annotated text invalid or leaks inner token: %q", gotText)
		}
	})
	t.Run("text unavailable", func(t *testing.T) {
		mark := "голова\n[обрезано: 6 из 1200000 байт, полный ответ — " + missing + "?t=" + token + "]"
		res := &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: mark}, p6R7Image("keep-png")},
		}
		out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
		if got := p6R7ImageBytes(t, out); got != "keep-png" {
			t.Fatalf("attachment lost on text annotation: %q", got)
		}
		if len(out.Content) != 2 {
			t.Fatalf("content = %d items, want text + attachment", len(out.Content))
		}
		gotText := resultText(t, out)
		if strings.Contains(gotText, token) || strings.Contains(gotText, "?t=") {
			t.Fatalf("inner token kept in text annotation: %q", gotText)
		}
		if !strings.Contains(gotText, "полный ответ внутреннего набора недоступен") {
			t.Fatalf("annotation missing: %q", gotText)
		}
	})
}

// R7 item 6: a finisher of another warm must not evict the expected outcome
// with a stale warmWant snapshot taken before the new fingerprint publish.
// The barrier runs at the protection read point: in the fixed code it is under
// c.mu (TryLock fails); a pre-lock snapshot either reaches the barrier outside
// c.mu or bypasses it and finishes without signalling.
func TestP6R7WarmWantProtectionUnderEvictionLock(t *testing.T) {
	m := &Manager{}
	c := &m.searchVecs
	c.warming = map[string]bool{"old": true}
	m.warmMu.Lock()
	m.warmWant = "old"
	m.warmMu.Unlock()
	c.outcomes = make(map[string]warmOutcome, warmOutcomeCap+1)
	c.outcomes["want"] = warmOutcome{ready: true}
	for i := 0; i < warmOutcomeCap-1; i++ {
		c.outcomes["fill-"+string(rune('a'+i))] = warmOutcome{ready: true}
	}
	reached := make(chan bool, 1)
	release := make(chan struct{})
	oldHook := warmWantReadHook
	warmWantReadHook = func() {
		held := !c.mu.TryLock()
		if !held {
			c.mu.Unlock()
		}
		reached <- held
		<-release
	}
	t.Cleanup(func() { warmWantReadHook = oldHook })
	done := make(chan bool, 1)
	go func() {
		done <- m.publishVectors("old", map[string][]float32{"old": {1}})
	}()
	select {
	case held := <-reached:
		if !held {
			close(release)
			t.Fatal("protection read happened outside c.mu")
		}
	case ok := <-done:
		close(release)
		t.Fatalf("publish finished without protection barrier (ok=%v)", ok)
	case <-time.After(5 * time.Second):
		t.Fatal("protection barrier not reached")
	}
	// Another warm publishes the new fingerprint while the old finisher is
	// paused at the protection read point.
	m.warmMu.Lock()
	m.warmWant = "want"
	m.warmMu.Unlock()
	close(release)
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("publish old failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish old blocked")
	}
	c.mu.Lock()
	_, kept := c.outcomes["want"]
	c.mu.Unlock()
	if !kept {
		t.Fatal("stale protection snapshot evicted expected warm outcome")
	}
}

// R7 item 6 / R8 6b: eviction invariant separately from publish ordering:
// recordOutcomeLocked never evicts the protected warmWant at capacity and
// still bounds the map when another outcome arrives.
func TestP6R7WarmOutcomeEvictionInvariant(t *testing.T) {
	c := &embCache{outcomes: make(map[string]warmOutcome, warmOutcomeCap+1)}
	c.outcomes["want"] = warmOutcome{ready: true}
	for i := 0; i < warmOutcomeCap-1; i++ {
		c.outcomes["fill-"+string(rune('a'+i))] = warmOutcome{ready: true}
	}
	c.recordOutcomeLocked("old", warmOutcome{ready: true}, "want")
	if _, kept := c.outcomes["want"]; !kept {
		t.Fatal("protected outcome evicted at capacity")
	}
	if len(c.outcomes) != warmOutcomeCap {
		t.Fatalf("outcomes = %d, want cap %d", len(c.outcomes), warmOutcomeCap)
	}
	if _, kept := c.outcomes["old"]; !kept {
		t.Fatal("new outcome not recorded")
	}
}

func p6R7NestedStructure() map[string]any {
	items := make([]any, 110)
	for i := range items {
		items[i] = strings.Repeat("s", 10000)
	}
	return map[string]any{"items": items, "message": "ok"}
}

func p6R7NestedArray() []any {
	items := make([]any, 110)
	for i := range items {
		items[i] = strings.Repeat("s", 10000)
	}
	return items
}

func p6R7DumpTokens(t *testing.T, dir string) (paths []string, tokens map[string]string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		t.Fatalf("glob dumps: %v", err)
	}
	tokens = map[string]string{}
	for _, f := range files {
		owner, err := os.ReadFile(strings.TrimSuffix(f, ".txt") + ".owner")
		if err != nil {
			t.Fatalf("read owner %s: %v", f, err)
		}
		fields := strings.Fields(string(owner))
		if len(fields) >= 2 {
			tokens[f] = fields[1]
		}
	}
	return files, tokens
}

// R7 item 3 (real path, accessible inner dump): mixed structural cut is
// restored by the outer set, re-cut into a client-accessible outer dump with
// attachment preserved and full original structure available.
func TestP6R7NestedMixedStructuralAccessible(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	structured := p6R7NestedStructure()
	fullCompact := compactJSON(t, structured)
	if len(fullCompact) < 1<<20 {
		t.Fatalf("fixture below 1 MiB: %d", len(fullCompact))
	}
	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image("nested-png")},
			StructuredContent: structured,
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
	if got := p6R7ImageBytes(t, res); got != "nested-png" {
		t.Fatalf("attachment lost: %q", got)
	}
	if wire := p6R7WireBytes(t, res); wire > 65536 {
		t.Fatalf("wire bytes %d > outer maxBytes", wire)
	}
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T", res.StructuredContent)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("outer marker missing: %#v", root)
	}
	if got := asInt(t, meta["original_bytes"]); got != len(fullCompact) {
		t.Fatalf("outer original_bytes = %d, want full compact %d", got, len(fullCompact))
	}
	local, _ := meta["local_path"].(string)
	if local == "" || !filepath.IsAbs(local) {
		t.Fatalf("outer local_path = %q", local)
	}
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read outer dump: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("outer dump not raw CallToolResult: %v", err)
	}
	if got := p6R7ImageBytes(t, &dumped); got != "nested-png" {
		t.Fatalf("outer dump lost attachment: %q", got)
	}
	dumpedStruct, _ := dumped.StructuredContent.(map[string]any)
	items, _ := dumpedStruct["items"].([]any)
	if len(items) != 110 || dumpedStruct["message"] != "ok" {
		t.Fatalf("outer dump lost full structure: %d items, message=%v", len(items), dumpedStruct["message"])
	}
	files, tokens := p6R7DumpTokens(t, dir)
	if len(files) != 2 {
		t.Fatalf("dumps = %d, want inner + outer: %v", len(files), files)
	}
	text := resultText(t, res)
	for _, f := range files {
		if f == local {
			continue
		}
		if strings.Contains(text, filepath.Base(f)) || strings.Contains(text, tokens[f]) {
			t.Fatalf("inner dump %s or token leaked to outer client: %s", f, text)
		}
	}
	ref, _ := meta["ref"].(string)
	if !strings.HasPrefix(ref, local+"?t=") {
		t.Fatalf("outer ref = %q, want outer dump %q", ref, local)
	}
}

// R7 item 3 (real path, inaccessible inner dump): the outer set cannot read
// the inner dump, but the attachment already delivered with the inner
// structural cut survives as an MCP block; inner ref/token are removed and the
// outer re-cut points at a dump available to the outer client.
func TestP6R7NestedMixedStructuralInaccessible(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	structured := p6R7NestedStructure()
	fullCompact := compactJSON(t, structured)
	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image("nested-png")},
			StructuredContent: structured,
		}, nil
	}}}
	f.sets["infra"] = newNestedInner(t, []*config.Server{stdio("big")}, f)
	// HTTP transport wording makes a local-path inner ref unreadable for the
	// outer set; dial still goes to the in-memory inner Manager.
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{
		{Name: "infra", Transport: config.TransportHTTP, URL: "http://127.0.0.1:1/mcp", Enabled: true},
	}}, f)
	cs := clientFor(t, outer.Server())
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/big", "command_name": "big", "maxBytes": 65536,
	})
	if res.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, res))
	}
	if got := p6R7ImageBytes(t, res); got != "nested-png" {
		t.Fatalf("attachment lost when inner dump unavailable: %q", got)
	}
	if wire := p6R7WireBytes(t, res); wire > 65536 {
		t.Fatalf("wire bytes %d > outer maxBytes", wire)
	}
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T", res.StructuredContent)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("outer marker missing: %#v", root)
	}
	local, _ := meta["local_path"].(string)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("outer dump unavailable to client: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("outer dump invalid: %v", err)
	}
	if got := p6R7ImageBytes(t, &dumped); got != "nested-png" {
		t.Fatalf("outer dump lost attachment: %q", got)
	}
	dumpedStruct, _ := dumped.StructuredContent.(map[string]any)
	if note, _ := dumpedStruct["_mcprig_truncated"].(map[string]any)["note"].(string); !strings.Contains(note, "полный ответ внутреннего набора недоступен") {
		t.Fatalf("annotation note missing in outer dump: %#v", dumpedStruct["_mcprig_truncated"])
	}
	text := resultText(t, res)
	files, tokens := p6R7DumpTokens(t, dir)
	if len(files) != 2 {
		t.Fatalf("dumps = %d, want inner + outer: %v", len(files), files)
	}
	for _, f := range files {
		if f == local {
			continue
		}
		if strings.Contains(text, filepath.Base(f)) || strings.Contains(text, tokens[f]) {
			t.Fatalf("inner dump %s or token leaked on annotation: %s", f, text)
		}
		if !strings.Contains(text, filepath.Base(local)) {
			t.Fatalf("outer marker text does not name accessible outer dump %s: %s", local, text)
		}
	}
	ref, _ := meta["ref"].(string)
	if !strings.HasPrefix(ref, local+"?t=") {
		t.Fatalf("outer ref = %q, want %q", ref, local)
	}
	_ = fullCompact
}

// R7 item 3 (real path, text fallback): inner structural skeleton cannot fit
// and falls back to a text cut with the attachment; outer restores the raw
// mixed dump (not TextContent) and re-cuts into its own accessible dump.
func TestP6R7NestedMixedTextFallbackAccessible(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	array := p6R7NestedArray()
	fullCompact := compactJSON(t, array)
	if len(fullCompact) < 1<<20 {
		t.Fatalf("fixture below 1 MiB: %d", len(fullCompact))
	}
	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{p6R7Image("nested-png")},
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
	if got := p6R7ImageBytes(t, res); got != "nested-png" {
		t.Fatalf("attachment lost in text fallback path: %q", got)
	}
	// The outer result is a text cut whose marker names the outer dump; the
	// typed attachment survived and the dump holds the full raw CallToolResult.
	text := resultText(t, res)
	if !strings.Contains(text, "[обрезано:") {
		t.Fatalf("outer text cut marker missing: %.200s", text)
	}
	local := dumpPath(t, text)
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read outer dump %s: %v", local, err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("outer dump not raw CallToolResult: %v", err)
	}
	arr, _ := dumped.StructuredContent.([]any)
	if len(arr) != 110 {
		t.Fatalf("outer dump full structure items = %d, want 110", len(arr))
	}
	if got := p6R7ImageBytes(t, &dumped); got != "nested-png" {
		t.Fatalf("outer dump lost attachment: %q", got)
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
			t.Fatalf("inner dump %s or token leaked in text fallback: %s", f, text)
		}
	}
}
