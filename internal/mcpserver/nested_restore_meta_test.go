package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRestoreNestedFailureDropsInnerPointers: when the inner set's dump cannot
// be restored, the outer client must not receive the inner spill pointers
// (local_path, ref with ?t= token). Only numeric counters, the marker and the
// note survive; the input result is not mutated.
func TestRestoreNestedFailureDropsInnerPointers(t *testing.T) {
	remoteCtx := nestedSpillRemoteCtx()
	const (
		innerLocal = "/inner/abs/spill.txt"
		innerRef   = "http://127.0.0.1:19999/tool-out/x?t=tok123abc"
		token      = "tok123abc"
	)
	e := newEntry(&config.Server{
		Name: "inner", Transport: config.TransportHTTP, URL: "http://127.0.0.1:19999", Enabled: true,
	})
	if _, err := (&Manager{}).readNestedDump(remoteCtx, e, innerRef); err == nil {
		t.Fatal("readNestedDump unexpectedly succeeded against unreachable inner set")
	}

	root := map[string]any{
		"items": []any{"a", "b"},
		"_mcprig_truncated": map[string]any{
			"original_bytes": 500000,
			"returned_items": 2,
			"total_items":    50,
			"local_path":     innerLocal,
			"ref":            innerRef,
		},
	}
	content, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	res := &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(content)}},
		StructuredContent: root,
	}
	m := &Manager{}
	annotated := m.restoreNestedAnswer(remoteCtx, e, res)
	out, err := m.truncateResult(remoteCtx, annotated, 100000)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}

	structuredJSON, _ := json.Marshal(out.StructuredContent)
	resultJSON, _ := json.Marshal(out)
	for label, raw := range map[string][]byte{
		"StructuredContent": structuredJSON,
		"result":            resultJSON,
		"Content":           []byte(resultText(t, out)),
	} {
		for _, forbidden := range []string{"local_path", innerLocal, "tok123abc", "?t="} {
			if strings.Contains(string(raw), forbidden) {
				t.Errorf("%s still contains %q: %s", label, forbidden, raw)
			}
		}
	}

	meta, ok := out.StructuredContent.(map[string]any)["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("_mcprig_truncated lost: %#v", out.StructuredContent)
	}
	for _, k := range []string{"original_bytes", "returned_items", "total_items"} {
		if _, ok := meta[k]; !ok {
			t.Errorf("_mcprig_truncated lost counter %q: %#v", k, meta)
		}
	}
	note, _ := meta["note"].(string)
	if !strings.Contains(note, "указатель на выгрузку внутреннего набора убран") {
		t.Errorf("note does not explain the removed inner pointer: %q", note)
	}

	// Input map untouched: original pointers still there, no note added.
	origMeta := root["_mcprig_truncated"].(map[string]any)
	if origMeta["local_path"] != innerLocal || origMeta["ref"] != innerRef {
		t.Fatalf("input marker mutated: %#v", origMeta)
	}
	if _, has := origMeta["note"]; has {
		t.Fatalf("input marker gained note: %#v", origMeta)
	}
}

// TestRestoreNestedSuccessKeepsFullAnswer is the control: a reachable dump is
// still restored to full structured content (no marker left).
func TestRestoreNestedSuccessKeepsFullAnswer(t *testing.T) {
	const token = "tok123abc"
	const name = "0123456789abcdef"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool-out/"+name || r.URL.Query().Get("t") != token {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"items":["a","b","c"],"full":true}`)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})

	res := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: `{"items":["a"],"_mcprig_truncated":{"original_bytes":900,"returned_items":1,"total_items":3,"ref":"http://127.0.0.1:19999/tool-out/` + name + `?t=` + token + `"}}`}},
		StructuredContent: map[string]any{
			"items": []any{"a"},
			"_mcprig_truncated": map[string]any{
				"original_bytes": 900, "returned_items": 1, "total_items": 3,
				"ref": "http://127.0.0.1:19999/tool-out/" + name + "?t=" + token,
			},
		},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	got, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %#v", out.StructuredContent)
	}
	if _, has := got["_mcprig_truncated"]; has {
		t.Fatalf("successful restore kept marker: %#v", got)
	}
	if got["full"] != true {
		t.Fatalf("successful restore lost full payload: %#v", got)
	}
}
