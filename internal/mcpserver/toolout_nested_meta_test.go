package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

const (
	nestedSpillInnerLocalPath = "/home/inner/.local/state/mcprig/sets/inner/tool-out/abcdef.txt"
	nestedSpillInnerToken     = "qx7" + "v9n2m4p8s"
	nestedSpillInnerRef       = "http://127.0.0.1:19999/tool-out/inner/abcdef.txt?t=" + nestedSpillInnerToken
)

func nestedSpillBigItems(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{
			"id":   fmt.Sprintf("%08x-4abc-9def-89ab-%012x", i+1, i+7),
			"name": fmt.Sprintf("item-%04d", i),
			"text": strings.Repeat("z", 200),
		}
	}
	return items
}

func nestedSpillInnerMeta(origBytes int) mcp.Meta {
	return mcp.Meta{
		toolOutMetaKey: map[string]any{
			"original_bytes": origBytes,
			"kept_bytes":     123,
			"local_path":     nestedSpillInnerLocalPath,
			"ref":            nestedSpillInnerRef,
		},
	}
}

// nestedSpillSetupInnerResult writes an inner set's spill and a truncated inner
// result carrying its _meta["mcprig/tool-out"], then restores it through the
// real restoreNestedAnswer: full Content/StructuredContent restored, inner
// Meta kept, which is the state entering the outer truncateResult.
func nestedSpillSetupInnerResult(t *testing.T, fullText string, structured any) *mcp.CallToolResult {
	t.Helper()
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "abcdef0123456789"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(fullText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+nestedSpillInnerToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := fmt.Sprintf("голова\n[обрезано: %d из %d байт, локальный файл — %s, полный ответ — %s?t=%s]",
		100, len(fullText), path, path, nestedSpillInnerToken)
	inner := &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: marker}},
		StructuredContent: structured,
		Meta:              nestedSpillInnerMeta(len(fullText)),
	}
	restored := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), inner)
	if restored == nil {
		t.Fatal("restoreNestedAnswer returned nil")
	}
	if got := resultText(t, restored); got != fullText {
		t.Fatalf("restoreNestedAnswer did not restore full text: got %d bytes, want %d", len(got), len(fullText))
	}
	if _, ok := restored.Meta[toolOutMetaKey]; !ok {
		t.Fatalf("fixture sanity: inner Meta lost by restoreNestedAnswer: %#v", restored.Meta)
	}
	return restored
}

func nestedSpillRemoteCtx() context.Context {
	return stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")
}

func nestedSpillLocalCtx() context.Context {
	return stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "127.0.0.1")
}

func nestedSpillMetaRaw(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	raw, err := json.Marshal(res.Meta)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	return string(raw)
}

func nestedSpillAssertNoInnerLeak(t *testing.T, res *mcp.CallToolResult, branch string, allowOwnPointer bool) {
	t.Helper()
	meta := nestedSpillMetaRaw(t, res)
	if strings.Contains(meta, nestedSpillInnerToken) {
		t.Errorf("%s: inner ref token leaked in _meta: %s", branch, meta)
	}
	if strings.Contains(meta, "inner/tool-out") || strings.Contains(meta, nestedSpillInnerLocalPath) {
		t.Errorf("%s: inner spill path/ref leaked in _meta: %s", branch, meta)
	}
	rawInfo, exists := res.Meta[toolOutMetaKey]
	if !exists {
		return
	}
	if !allowOwnPointer {
		t.Errorf("%s: inner %q survived in _meta of outer result: %s", branch, toolOutMetaKey, meta)
		return
	}
	info, ok := rawInfo.(map[string]any)
	if !ok {
		t.Errorf("%s: %s is not object: %T", branch, toolOutMetaKey, rawInfo)
		return
	}
	if _, hasLocal := info["local_path"]; hasLocal {
		t.Errorf("%s: remote client got local_path in outer pointer: %#v", branch, info)
	}
	if ref, _ := info["ref"].(string); strings.Contains(ref, nestedSpillInnerToken) || strings.Contains(ref, "/tool-out/inner/") {
		t.Errorf("%s: outer pointer ref points at inner dump: %q", branch, ref)
	}
}

// The inner set's spill pointer must not reach the outer set's client: every
// output branch of truncateResult drops the inherited _meta["mcprig/tool-out"]
// entries left by restoreNestedAnswer.
func TestNestedSpillMetaDoesNotLeakToRemote(t *testing.T) {
	bigList := nestedSpillBigItems(200)
	fullText := strings.Repeat("y", 70*1024)
	m := toolOutManager("http://127.0.0.1:9220", "main")
	remoteCtx := nestedSpillRemoteCtx()

	t.Run("B structural cut", func(t *testing.T) {
		structured := map[string]any{"items": bigList, "message": "ok"}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(remoteCtx, res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		sc, ok := out.StructuredContent.(map[string]any)
		if !ok || sc == nil {
			t.Fatalf("branch B: expected structural cut, got %T %#v", out.StructuredContent, out.StructuredContent)
		}
		rawSC, err := json.Marshal(sc)
		if err != nil || !json.Valid(rawSC) {
			t.Fatalf("branch B: StructuredContent is not valid JSON: err=%v", err)
		}
		marker, ok := sc[truncatedMarker].(map[string]any)
		if !ok {
			t.Fatalf("branch B: no %s marker: %#v", truncatedMarker, sc)
		}
		if _, hasLocal := marker["local_path"]; hasLocal {
			t.Errorf("branch B: remote marker carries local_path: %#v", marker)
		}
		if ref, _ := marker["ref"].(string); !strings.HasPrefix(ref, "http://127.0.0.1:9220/") {
			t.Errorf("branch B: marker ref does not name the outer set: %q", ref)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Errorf("branch B structural cut: inner %q still present: %#v", toolOutMetaKey, out.Meta[toolOutMetaKey])
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, "/inner/", "local_path"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("branch B: _meta contains %q: %s", forbidden, meta)
			}
		}
		nestedSpillAssertNoInnerLeak(t, out, "B_structural_cut", false)
	})

	t.Run("B2 fastmcp structural cut", func(t *testing.T) {
		rawItems, err := json.Marshal(bigList)
		if err != nil {
			t.Fatal(err)
		}
		structured := map[string]any{"result": string(rawItems)}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(remoteCtx, res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		sc, ok := out.StructuredContent.(map[string]any)
		if !ok || sc == nil {
			t.Fatalf("branch B2: expected FastMCP structural cut, got %T %#v", out.StructuredContent, out.StructuredContent)
		}
		if _, ok := sc["result"].(string); !ok {
			t.Fatalf("branch B2: wrapper lost result key: %#v", sc)
		}
		marker, ok := sc[truncatedMarker].(map[string]any)
		if !ok {
			t.Fatalf("branch B2: no %s marker: %#v", truncatedMarker, sc)
		}
		if _, hasLocal := marker["local_path"]; hasLocal {
			t.Errorf("branch B2: remote marker carries local_path: %#v", marker)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Errorf("branch B2 FastMCP cut: inner %q still present: %#v", toolOutMetaKey, out.Meta[toolOutMetaKey])
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, "/inner/", "local_path"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("branch B2: _meta contains %q: %s", forbidden, meta)
			}
		}
		nestedSpillAssertNoInnerLeak(t, out, "B2_fastmcp_structural_cut", false)
	})

	t.Run("C outer text cut overwrites pointer", func(t *testing.T) {
		structured := map[string]any{"ok": true}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(remoteCtx, res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent == nil {
			t.Fatalf("branch C: expected structuredContent preserved")
		}
		info, ok := out.Meta[toolOutMetaKey].(map[string]any)
		if !ok {
			t.Fatalf("branch C: expected outer pointer in _meta, got %#v", out.Meta)
		}
		if _, hasLocal := info["local_path"]; hasLocal {
			t.Errorf("branch C: remote client got local_path in outer pointer: %#v", info)
		}
		ref, _ := info["ref"].(string)
		if !strings.HasPrefix(ref, "http://127.0.0.1:9220/tool-out/main/") || strings.Contains(ref, nestedSpillInnerToken) {
			t.Errorf("branch C: outer pointer does not name outer dump: %q", ref)
		}
		nestedSpillAssertNoInnerLeak(t, out, "C_outer_text_cut", true)
	})
}

func TestNestedSpillMetaRawAndUncut(t *testing.T) {
	bigList := nestedSpillBigItems(200)
	fullText := strings.Repeat("y", 70*1024)
	m := toolOutManager("http://127.0.0.1:9220", "main")
	remoteCtx := nestedSpillRemoteCtx()

	t.Run("raw fallback non-text content", func(t *testing.T) {
		res := &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("q", 70000))}},
			Meta:    nestedSpillInnerMeta(70000),
		}
		out, err := m.truncateResult(remoteCtx, res, 1000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if out.StructuredContent != nil {
			t.Fatalf("raw fallback: StructuredContent must be nil")
		}
		text := resultText(t, out)
		if !strings.Contains(text, "[обрезано: ") {
			t.Fatalf("raw fallback: expected text cut marker, got %.120q", text)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Errorf("raw fallback: inner %q survived: %#v", toolOutMetaKey, out.Meta[toolOutMetaKey])
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, "/inner/", "local_path"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("raw fallback: _meta contains %q: %s", forbidden, meta)
			}
		}
		nestedSpillAssertNoInnerLeak(t, out, "raw_fallback", false)
	})

	t.Run("uncut restored text fits", func(t *testing.T) {
		structured := map[string]any{"items": bigList, "message": "ok"}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(remoteCtx, res, 200000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Errorf("uncut: inner %q still present: %#v", toolOutMetaKey, out.Meta[toolOutMetaKey])
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, "/inner/", "local_path"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("uncut: _meta contains %q: %s", forbidden, meta)
			}
		}
		if got := joinText(out.Content); len(got) != 70*1024 || got != fullText {
			t.Fatalf("uncut: restored text lost: got %d bytes, want %d", len(got), len(fullText))
		}
		nestedSpillAssertNoInnerLeak(t, out, "A_uncut", false)
	})
}

func TestNestedSpillMetaLocalControl(t *testing.T) {
	bigList := nestedSpillBigItems(200)
	fullText := strings.Repeat("y", 70*1024)
	m := toolOutManager("http://127.0.0.1:9220", "main")
	localCtx := nestedSpillLocalCtx()

	t.Run("structural cut drops inner pointer", func(t *testing.T) {
		structured := map[string]any{"items": bigList, "message": "ok"}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(localCtx, res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		sc, ok := out.StructuredContent.(map[string]any)
		if !ok || sc == nil {
			t.Fatalf("expected structural cut, got %T %#v", out.StructuredContent, out.StructuredContent)
		}
		if _, ok := sc[truncatedMarker].(map[string]any); !ok {
			t.Fatalf("no %s marker: %#v", truncatedMarker, sc)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Errorf("local structural cut: inner %q still present: %#v", toolOutMetaKey, out.Meta[toolOutMetaKey])
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, nestedSpillInnerLocalPath, "inner/tool-out", "local_path"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("local structural cut: _meta contains %q: %s", forbidden, meta)
			}
		}
		if marker, ok := sc[truncatedMarker].(map[string]any); ok {
			if local, _ := marker["local_path"].(string); strings.Contains(local, "inner/tool-out") || local == nestedSpillInnerLocalPath {
				t.Errorf("local structural cut: marker points at inner spill: %#v", marker)
			}
		}
		nestedSpillAssertNoInnerLeak(t, out, "local_structural_cut", false)
	})

	t.Run("outer text cut local writes own spill", func(t *testing.T) {
		structured := map[string]any{"ok": true}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		out, err := m.truncateResult(localCtx, res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		info, ok := out.Meta[toolOutMetaKey].(map[string]any)
		if !ok {
			t.Fatalf("local text cut: no outer pointer in _meta: %#v", out.Meta)
		}
		local, _ := info["local_path"].(string)
		if local == "" {
			t.Fatalf("local text cut: outer pointer has no local_path: %#v", info)
		}
		if local == nestedSpillInnerLocalPath {
			t.Fatalf("local text cut: pointer kept inner local_path: %#v", info)
		}
		spill, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("local text cut: local_path is not readable: %v", err)
		}
		if string(spill) != fullText {
			t.Fatalf("local text cut: spill %d bytes != full text %d", len(spill), len(fullText))
		}
		meta := nestedSpillMetaRaw(t, out)
		for _, forbidden := range []string{nestedSpillInnerToken, nestedSpillInnerLocalPath, "inner/tool-out"} {
			if strings.Contains(meta, forbidden) {
				t.Errorf("local text cut: _meta contains %q: %s", forbidden, meta)
			}
		}
		if ref, _ := info["ref"].(string); strings.Contains(ref, nestedSpillInnerToken) || strings.Contains(ref, "/tool-out/inner/") {
			t.Errorf("local text cut: outer pointer ref points at inner dump: %q", ref)
		}
	})
}

func TestNestedSpillMetaNoMutateInput(t *testing.T) {
	m := toolOutManager("http://127.0.0.1:9220", "main")

	t.Run("structural cut keeps original meta intact", func(t *testing.T) {
		fullText := strings.Repeat("y", 70*1024)
		structured := map[string]any{"items": nestedSpillBigItems(200), "message": "ok"}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		res.Meta["trace"] = "abc"
		origMeta := res.Meta
		out, err := m.truncateResult(nestedSpillRemoteCtx(), res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if _, ok := origMeta[toolOutMetaKey]; !ok {
			t.Fatalf("original _meta lost %s: %#v", toolOutMetaKey, origMeta)
		}
		if origMeta["trace"] != "abc" {
			t.Fatalf("original _meta changed trace: %#v", origMeta)
		}
		if out.Meta["trace"] != "abc" {
			t.Fatalf("output _meta lost trace: %#v", out.Meta)
		}
		if _, ok := out.Meta[toolOutMetaKey]; ok {
			t.Fatalf("structural cut kept inner %s in output: %#v", toolOutMetaKey, out.Meta)
		}
		inner, ok := origMeta[toolOutMetaKey].(map[string]any)
		if !ok || inner["local_path"] != nestedSpillInnerLocalPath {
			t.Fatalf("original inner pointer mutated: %#v", origMeta[toolOutMetaKey])
		}
	})

	t.Run("local text cut replaces pointer without mutating original", func(t *testing.T) {
		fullText := strings.Repeat("y", 70*1024)
		structured := map[string]any{"ok": true}
		res := nestedSpillSetupInnerResult(t, fullText, structured)
		res.Meta["trace"] = "abc"
		origMeta := res.Meta
		origPtr := origMeta[toolOutMetaKey]
		out, err := m.truncateResult(nestedSpillLocalCtx(), res, 8000)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		if _, ok := origMeta[toolOutMetaKey]; !ok {
			t.Fatalf("original _meta lost %s: %#v", toolOutMetaKey, origMeta)
		}
		if origMeta["trace"] != "abc" {
			t.Fatalf("original _meta changed trace: %#v", origMeta)
		}
		if inner, ok := origMeta[toolOutMetaKey].(map[string]any); !ok || inner["local_path"] != nestedSpillInnerLocalPath {
			t.Fatalf("original inner pointer mutated: %#v", origMeta[toolOutMetaKey])
		}
		if out.Meta["trace"] != "abc" {
			t.Fatalf("output _meta lost trace: %#v", out.Meta)
		}
		newPtr, ok := out.Meta[toolOutMetaKey].(map[string]any)
		if !ok {
			t.Fatalf("local text cut: no outer pointer in output _meta: %#v", out.Meta)
		}
		if reflect.DeepEqual(newPtr, origPtr) {
			t.Fatalf("local text cut reused inner pointer: %#v", newPtr)
		}
		if local, _ := newPtr["local_path"].(string); local == "" || local == nestedSpillInnerLocalPath {
			t.Fatalf("local text cut: unexpected outer local_path: %#v", newPtr)
		}
	})
}

func TestNestedSpillMetaEnvelope(t *testing.T) {
	fullText := strings.Repeat("y", 70*1024)
	structured := map[string]any{"items": nestedSpillBigItems(200), "message": "ok"}
	m := toolOutManager("http://127.0.0.1:9220", "main")
	res := nestedSpillSetupInnerResult(t, fullText, structured)
	out, err := m.truncateResult(nestedSpillRemoteCtx(), res, 8000)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	env := m.envelopeResult("inner", "cmd", time.Now(), out, nil)
	if env == nil {
		t.Fatal("envelopeResult returned nil")
	}
	if _, ok := env.Meta[toolOutMetaKey]; ok {
		t.Errorf("envelope _meta kept %s: %#v", toolOutMetaKey, env.Meta)
	}
	envRaw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	envText := resultText(t, env)
	for _, body := range []string{string(envRaw), envText} {
		for _, forbidden := range []string{nestedSpillInnerToken, nestedSpillInnerLocalPath, "inner/tool-out"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("envelope body contains %q: %.300s", forbidden, body)
			}
		}
	}
	if _, ok := env.StructuredContent.(map[string]any); !ok {
		t.Fatalf("envelope StructuredContent is not a map: %T", env.StructuredContent)
	}
}

func fmcpMapProbeSpecialInner() map[string]any {
	return map[string]any{
		"lt<key":      []any{"a<b", "c>d", "e&f", "plain"},
		"quote\"key":  []any{strings.Repeat("q\"", 5), "x\"y", "z"},
		"slash\\key":  []any{strings.Repeat("s\\", 5), "a\\b", "c"},
		"nl\nkey":     []any{"line1\nline2", "tab\there", "ctrl\x01x"},
		"emoji😀":      []any{"😀" + strings.Repeat("🚀", 20), "漢字テスト", "mix<&>\"\\\n😀"},
		"u2028\u2029": []any{"a\u2028b\u2029c", "plain"},
		"nested": []any{
			map[string]any{
				"inner": []any{"x<y", "z&w", map[string]any{"deep": []any{"d1\"", "d2\\", "d3😀"}}},
				"pad":   strings.Repeat("p", 30),
			},
			map[string]any{"inner": []any{"e1", "e2"}, "pad": "q"},
		},
		"plain":  []any{"plain one", "plain two", "plain three", "plain four"},
		"empty":  []any{},
		"one":    []any{"only"},
		"scalar": "value<&>\"\\\n😀",
	}
}

func fmcpMapProbeWrap(t *testing.T, inner any) (string, []byte) {
	t.Helper()
	raw, err := json.Marshal(inner)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := json.Marshal(map[string]any{"result": string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), compact
}

func fmcpMapProbeRoundTrip(t *testing.T, b []byte) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return v
}

func fmcpMapProbeNorm(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

func fmcpMapProbeNodeAt(root any, path []any) (any, bool) {
	node := root
	for _, step := range path {
		switch s := step.(type) {
		case string:
			m, ok := node.(map[string]any)
			if !ok {
				return nil, false
			}
			node, ok = m[s]
			if !ok {
				return nil, false
			}
		case int:
			arr, ok := node.([]any)
			if !ok || s < 0 || s >= len(arr) {
				return nil, false
			}
			node = arr[s]
		default:
			return nil, false
		}
	}
	return node, true
}

func fmcpMapProbeReplaceAt(node any, path []any, repl any) (any, bool) {
	if len(path) == 0 {
		return repl, true
	}
	switch step := path[0].(type) {
	case string:
		m, ok := node.(map[string]any)
		if !ok {
			return node, false
		}
		old, exists := m[step]
		if !exists {
			return node, false
		}
		nv, ok := fmcpMapProbeReplaceAt(old, path[1:], repl)
		if !ok {
			return node, false
		}
		m[step] = nv
		return m, true
	case int:
		arr, ok := node.([]any)
		if !ok || step < 0 || step >= len(arr) {
			return node, false
		}
		nv, ok := fmcpMapProbeReplaceAt(arr[step], path[1:], repl)
		if !ok {
			return node, false
		}
		arr[step] = nv
		return arr, true
	}
	return node, false
}

func fmcpMapProbeCollectPaths(v any, path []any, out *[][](any)) {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		for i := 0; i < len(keys); i++ {
			for j := i + 1; j < len(keys); j++ {
				if keys[j] < keys[i] {
					keys[i], keys[j] = keys[j], keys[i]
				}
			}
		}
		for _, k := range keys {
			if k == truncatedMarker {
				continue
			}
			fmcpMapProbeCollectPaths(t[k], append(append([]any{}, path...), k), out)
		}
	case []any:
		*out = append(*out, path)
		for i, item := range t {
			fmcpMapProbeCollectPaths(item, append(append([]any{}, path...), i), out)
		}
	}
}

func TestFastMCPMapPrefixSumSpecialChars(t *testing.T) {
	inner := fmcpMapProbeSpecialInner()
	innerRaw, compact := fmcpMapProbeWrap(t, inner)
	orig := fmcpMapProbeRoundTrip(t, []byte(innerRaw)).(map[string]any)
	total := countItems(orig)
	limits := []int{64, 96, 128, 160, 200, 260, 320, 400, 500, 650, 800, 1000, 1300, 1700, 2300, 3000, 4000, 5000, 8000, 12000, 20000, 100000}
	okCount, failCount := 0, 0
	for _, maxBytes := range limits {
		root, out, ok, err := fitFastMCPWrap(context.Background(), compact, maxBytes, "ref-x", "/tmp/local.txt", nil)
		if err != nil {
			t.Fatalf("max=%d err=%v", maxBytes, err)
		}
		if !ok {
			failCount++
			if maxBytes >= 5000 {
				t.Fatalf("max=%d unexpectedly not ok", maxBytes)
			}
			continue
		}
		okCount++
		if !json.Valid(out) {
			t.Fatalf("max=%d out invalid JSON: %.300s", maxBytes, out)
		}
		if len(out) > maxBytes {
			t.Fatalf("max=%d len(out)=%d > maxBytes", maxBytes, len(out))
		}
		remarshaled, err := json.Marshal(root)
		if err != nil || string(remarshaled) != string(out) {
			t.Fatalf("max=%d remarshal mismatch err=%v", maxBytes, err)
		}
		meta, ok := root[truncatedMarker].(map[string]any)
		if !ok {
			t.Fatalf("max=%d no marker", maxBytes)
		}
		if asInt(t, meta["original_bytes"]) != len(compact) {
			t.Fatalf("max=%d original_bytes=%v want %d", maxBytes, meta["original_bytes"], len(compact))
		}
		if asInt(t, meta["total_items"]) != total {
			t.Fatalf("max=%d total_items=%v want %d", maxBytes, meta["total_items"], total)
		}
		resultStr, ok := root["result"].(string)
		if !ok {
			t.Fatalf("max=%d result not string", maxBytes)
		}
		if !json.Valid([]byte(resultStr)) {
			t.Fatalf("max=%d result not valid JSON", maxBytes)
		}
		got := fmcpMapProbeRoundTrip(t, []byte(resultStr)).(map[string]any)
		if asInt(t, meta["returned_items"]) != countItems(got) {
			t.Fatalf("max=%d returned_items=%v want %d", maxBytes, meta["returned_items"], countItems(got))
		}
		if got["scalar"] != orig["scalar"] {
			t.Fatalf("max=%d scalar changed: %#v", maxBytes, got["scalar"])
		}
		var gotPaths [][](any)
		fmcpMapProbeCollectPaths(got, nil, &gotPaths)
		for _, p := range gotPaths {
			gNode, _ := fmcpMapProbeNodeAt(got, p)
			oNode, ok := fmcpMapProbeNodeAt(orig, p)
			if !ok {
				t.Fatalf("max=%d array path %v vanished from original", maxBytes, p)
			}
			gArr := gNode.([]any)
			oArr := oNode.([]any)
			if len(gArr) > len(oArr) {
				t.Fatalf("max=%d path %v grew %d > %d", maxBytes, p, len(gArr), len(oArr))
			}
			for i := range gArr {
				if !reflect.DeepEqual(fmcpMapProbeNorm(gArr[i]), fmcpMapProbeNorm(oArr[i])) {
					if !fmcpMapProbeLeafPrefixEqual(gArr[i], oArr[i], p) {
						t.Fatalf("max=%d path %v elem %d changed:\n got=%#v\nwant=%#v", maxBytes, p, i, gArr[i], oArr[i])
					}
				}
			}
		}
		// Maximality: adding one element to any truncated array must exceed maxBytes.
		for _, p := range gotPaths {
			gNode, exists := fmcpMapProbeNodeAt(got, p)
			if !exists {
				continue
			}
			gArr, isArr := gNode.([]any)
			oNode, _ := fmcpMapProbeNodeAt(orig, p)
			oArr := oNode.([]any)
			if !isArr || len(gArr) >= len(oArr) {
				continue
			}
			cloneRaw, _ := json.Marshal(got)
			clone := fmcpMapProbeRoundTrip(t, cloneRaw).(map[string]any)
			nNode, _ := fmcpMapProbeNodeAt(clone, p)
			nArr := nNode.([]any)
			nextElem := fmcpMapProbeNorm(oArr[len(gArr)])
			nextRaw, _ := json.Marshal(nextElem)
			var nextDecoded any
			_ = json.Unmarshal(nextRaw, &nextDecoded)
			nArr = append(nArr, nextDecoded)
			if _, ok := fmcpMapProbeReplaceAt(clone, p, nArr); !ok {
				t.Fatalf("max=%d replace path %v failed", maxBytes, p)
			}
			cloneRaw2, _ := json.Marshal(clone)
			raw2, _ := json.Marshal(cloneRaw2)
			newResult := string(raw2)
			cloneMeta := map[string]any{}
			for k, v := range meta {
				cloneMeta[k] = v
			}
			cloneMeta["returned_items"] = countItems(clone)
			candRoot := map[string]any{"result": newResult, truncatedMarker: cloneMeta}
			cand, err := json.Marshal(candRoot)
			if err != nil {
				t.Fatal(err)
			}
			if len(cand) <= maxBytes {
				t.Fatalf("max=%d not maximal at path %v: len %d -> %d <= %d", maxBytes, p, len(out), len(cand), maxBytes)
			}
		}
	}
	t.Logf("special-char probe: ok=%d not-ok=%d total_items=%d compact=%d", okCount, failCount, total, len(compact))
	if okCount < 8 {
		t.Fatalf("too few ok cases: %d", okCount)
	}
}

// fmcpMapProbeLeafPrefixEqual verifies every scalar leaf is unchanged; nested
// arrays may legitimately hold shorter prefixes.
func fmcpMapProbeLeafPrefixEqual(got, orig any, path []any) bool {
	switch g := got.(type) {
	case map[string]any:
		o, ok := orig.(map[string]any)
		if !ok {
			return false
		}
		if len(g) != len(o) {
			return false
		}
		for k, gv := range g {
			ov, ok := o[k]
			if !ok {
				return false
			}
			if !fmcpMapProbeLeafPrefixEqual(gv, ov, append(path, k)) {
				return false
			}
		}
		return true
	case []any:
		o, ok := orig.([]any)
		if !ok || len(g) > len(o) {
			return false
		}
		for i := range g {
			if !fmcpMapProbeLeafPrefixEqual(g[i], o[i], append(path, i)) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(fmcpMapProbeNorm(got), fmcpMapProbeNorm(orig))
	}
}

func TestFastMCPMapPrefixSumNumbersAndNested(t *testing.T) {
	innerRaw := `{"nums":[1,2.50,1e3,12345678901234567890,1e100,-0.0,3.14159],"nested":{"arr":[{"inner":["a","b","c"]},{"inner":["d","e"]}],"k":"v"},"empty":[],"one":[42]}`
	compact, err := json.Marshal(map[string]any{"result": innerRaw})
	if err != nil {
		t.Fatal(err)
	}
	orig := fmcpMapProbeRoundTrip(t, []byte(innerRaw)).(map[string]any)
	for _, maxBytes := range []int{120, 160, 200, 260, 330, 420, 520, 650, 800, 1000} {
		root, out, ok, err := fitFastMCPWrap(context.Background(), compact, maxBytes, "", "", nil)
		if err != nil {
			t.Fatalf("max=%d err=%v", maxBytes, err)
		}
		if !ok {
			t.Logf("max=%d not ok", maxBytes)
			continue
		}
		if len(out) > maxBytes || !json.Valid(out) {
			t.Fatalf("max=%d len=%d valid=%v", maxBytes, len(out), json.Valid(out))
		}
		res := root["result"].(string)
		got := fmcpMapProbeRoundTrip(t, []byte(res)).(map[string]any)
		nums := got["nums"].([]any)
		if len(nums) > len(orig["nums"].([]any)) {
			t.Fatalf("max=%d nums grew", maxBytes)
		}
		for i := range nums {
			gn, _ := nums[i].(json.Number)
			on := orig["nums"].([]any)[i].(json.Number)
			if gn != on {
				t.Fatalf("max=%d nums[%d] literal changed %q != %q", maxBytes, i, gn, on)
			}
		}
		if ng, ok := got["nested"].(map[string]any); ok {
			if ga, ok := ng["arr"].([]any); ok {
				oa := orig["nested"].(map[string]any)["arr"].([]any)
				if len(ga) > len(oa) {
					t.Fatalf("max=%d nested arr grew", maxBytes)
				}
				for i := range ga {
					gm, ok := ga[i].(map[string]any)
					if !ok {
						t.Fatalf("max=%d nested elem %d not map", maxBytes, i)
					}
					gInner, ok := gm["inner"].([]any)
					if !ok {
						t.Fatalf("max=%d nested inner not array", maxBytes)
					}
					oInner := oa[i].(map[string]any)["inner"].([]any)
					if len(gInner) > len(oInner) {
						t.Fatalf("max=%d inner grew", maxBytes)
					}
					if !reflect.DeepEqual(gInner, oInner[:len(gInner)]) {
						t.Fatalf("max=%d inner not prefix: %v vs %v", maxBytes, gInner, oInner[:len(gInner)])
					}
				}
			}
		}
		t.Logf("max=%d ok len=%d nums=%d", maxBytes, len(out), len(nums))
	}
}

// A two-key {"result":"[...]","other":...} object is not a FastMCP wrapper.
// maxBytes is set to the exact size of the empty-array FastMCP skeleton with
// its marker and local spill pointer, so a false wrapper match would make
// truncateFastMCPTree return ok=true and a structural cut instead of the
// honest text fallback with StructuredContent nil.
func TestFastMCPTruncateMultiKeySkeletonFitsTextFallback(t *testing.T) {
	items := make([]any, 100)
	for i := range items {
		items[i] = map[string]any{"k": i}
	}
	rawItems, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	sc := map[string]any{"result": string(rawItems), "other": "keep-me"}
	compact, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dumpDir(t, dir)
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Actual spill names are 16 hex chars plus .txt; tokens are 32 hex chars.
	samplePath := filepath.Join(absDir, "0123456789abcdef.txt")
	sampleRef := samplePath + "?t=" + strings.Repeat("0", 32)
	skeleton, err := json.Marshal(map[string]any{
		"result": "[]",
		truncatedMarker: map[string]any{
			"original_bytes": len(compact),
			"returned_items": 0,
			"total_items":    countItems(items),
			"ref":            sampleRef,
			"local_path":     samplePath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	limit := len(skeleton)
	if len(compact) <= limit {
		t.Fatalf("fixture: compact %d bytes does not exceed skeleton limit %d", len(compact), limit)
	}
	t.Logf("skeleton limit=%d compact=%d", limit, len(compact))
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	res := &mcp.CallToolResult{StructuredContent: sc}
	out, err := m.truncateResult(context.Background(), res, limit)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	if out.StructuredContent != nil {
		t.Fatalf("multi-key object took the FastMCP cut (skeleton fits in %d): %#v", limit, out.StructuredContent)
	}
	text := resultText(t, out)
	if !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("expected text cut marker: %.200q", text)
	}
	info, ok := out.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		t.Fatalf("no outer pointer in _meta: %#v", out.Meta)
	}
	local, _ := info["local_path"].(string)
	if local == "" {
		t.Fatalf("no local_path in outer pointer: %#v", info)
	}
	spill, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("spill is not readable: %v", err)
	}
	if string(spill) != string(compact) {
		t.Fatalf("spill %d bytes != original compact %d", len(spill), len(compact))
	}
	var saved map[string]any
	if err := json.Unmarshal(spill, &saved); err != nil {
		t.Fatalf("spill is not JSON: %v", err)
	}
	if saved["other"] != "keep-me" {
		t.Fatalf("spill lost other: %#v", saved)
	}
	var savedItems []any
	if err := json.Unmarshal([]byte(saved["result"].(string)), &savedItems); err != nil {
		t.Fatalf("spill lost result: %v", err)
	}
	if len(savedItems) != len(items) {
		t.Fatalf("spill result has %d items, want %d", len(savedItems), len(items))
	}
}

// Remote clients never receive local_path in the FastMCP cut marker, neither
// for a result array nor for a result object with nested arrays.
func TestFastMCPRemoteTruncateNoLocalPath(t *testing.T) {
	m := toolOutManager("http://127.0.0.1:9220", "main")
	ctx := nestedSpillRemoteCtx()
	rawArray, _ := json.Marshal(fmcpArrayItems(fmcpArrayLen))
	rawObject, _ := json.Marshal(fmcpNestedObject(fmcpNestedLen))
	cases := []struct {
		name string
		raw  []byte
	}{
		{"result array", rawArray},
		{"result object with nested array", rawObject},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dumpDir(t, dir)
			if len(tc.raw) <= 32*1024 {
				t.Fatalf("fixture: inner JSON %d bytes, want > 32 KB", len(tc.raw))
			}
			res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": string(tc.raw)}}
			out, err := m.truncateResult(ctx, res, 8000)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			sc, ok := out.StructuredContent.(map[string]any)
			if !ok || sc == nil {
				t.Fatalf("expected structural cut, got %T %#v", out.StructuredContent, out.StructuredContent)
			}
			resultStr, ok := sc["result"].(string)
			if !ok || !json.Valid([]byte(resultStr)) {
				t.Fatalf("result is not a JSON string: %T", sc["result"])
			}
			marker, ok := sc[truncatedMarker].(map[string]any)
			if !ok {
				t.Fatalf("no %s marker: %#v", truncatedMarker, sc)
			}
			if _, hasLocal := marker["local_path"]; hasLocal {
				t.Errorf("remote marker carries local_path: %#v", marker)
			}
			if asInt(t, marker["returned_items"]) <= 0 {
				t.Errorf("returned_items = %v, want > 0", marker["returned_items"])
			}
			if ref, _ := marker["ref"].(string); !strings.HasPrefix(ref, "http://127.0.0.1:9220/") {
				t.Errorf("marker ref does not name the outer set: %q", ref)
			}
			text := resultText(t, out)
			parts := map[string]string{
				"StructuredContent": mustMarshal(t, out.StructuredContent),
				"content text":      text,
				"Meta":              mustMarshal(t, out.Meta),
				"result":            mustMarshal(t, out),
			}
			for label, body := range parts {
				if strings.Contains(body, `"local_path"`) {
					t.Errorf("%s contains local_path: %.200s", label, body)
				}
				if strings.Contains(body, dir) {
					t.Errorf("%s leaks dump dir %q: %.200s", label, dir, body)
				}
			}
		})
	}
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}
