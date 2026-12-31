package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// TDQS: the search_tools description must not contradict H6/OpenSpec — a
// rerank timeout opens no pause; only a real endpoint failure opens one.
func TestP6SearchToolsDescriptionRerankTimeoutNoPause(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "search_tools" {
			desc = tool.Description
		}
	}
	if desc == "" {
		t.Fatal("search_tools description not found")
	}
	for _, want := range []string{
		"rerank timeout => rerank:unavailable + rerank_error, no retry, no pause",
		"real rerank failure (network error, non-200, unreadable JSON) opens rerank pause",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("search_tools description missing %q", want)
		}
	}
	if strings.Contains(desc, "no retry, opens rerank pause") {
		t.Errorf("search_tools description still says timeout opens rerank pause: %q", desc)
	}
}

// p6FastMCPWrapCandidate rebuilds the exact truncated FastMCP wrapper the fit
// loop produces for inner with totalItems items and returned_items metadata.
func p6FastMCPWrapCandidate(t *testing.T, originalBytes int, inner any, total, returned int) []byte {
	t.Helper()
	raw, err := json.Marshal(inner)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(map[string]any{
		"result": string(raw),
		truncatedMarker: map[string]any{
			"original_bytes": originalBytes,
			"returned_items": returned,
			"total_items":    total,
			"ref":            "ref",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// FastMCP truncation intermediate size regression: sizeAt already includes
// metaLen(returned+lo), so adding lo to returned before computing the current
// size inflates the next array's base by a metadata digit when lo pushes
// returned*2 across 10/100. The second array then keeps one element too few.
func TestP6FastMCPTruncateCrossesDigitBoundary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lenA  int
		lenB  int
		keepB int
	}{
		{"crosses 10", 5, 20, 17},
		{"crosses 100", 50, 30, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := make([]any, tc.lenA)
			for i := range a {
				a[i] = strings.Repeat("a", 9)
			}
			b := make([]any, tc.lenB)
			for i := range b {
				b[i] = strings.Repeat("b", 20)
			}
			total := tc.lenA + tc.lenB
			full := map[string]any{"a": a, "b": b}
			raw, err := json.Marshal(full)
			if err != nil {
				t.Fatal(err)
			}
			compact, err := json.Marshal(map[string]any{"result": string(raw)})
			if err != nil {
				t.Fatal(err)
			}
			optimal := map[string]any{"a": a, "b": b[:tc.keepB]}
			maxBytes := len(p6FastMCPWrapCandidate(t, len(compact), optimal, total, tc.lenA+tc.keepB))
			// One more element must not fit, otherwise keepB is not the max.
			more := map[string]any{"a": a, "b": b[:tc.keepB+1]}
			if len(p6FastMCPWrapCandidate(t, len(compact), more, total, tc.lenA+tc.keepB+1)) <= maxBytes {
				t.Fatal("test fixture: keepB+1 still fits")
			}

			root, out, ok, err := fitFastMCPWrap(context.Background(), compact, maxBytes, "ref", "", nil)
			if err != nil || !ok {
				t.Fatalf("fitFastMCPWrap ok=%v err=%v", ok, err)
			}
			if len(out) > maxBytes {
				t.Fatalf("output %d bytes exceeds maxBytes %d", len(out), maxBytes)
			}
			innerStr, ok := root["result"].(string)
			if !ok {
				t.Fatalf("root.result is %T", root["result"])
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(innerStr), &got); err != nil {
				t.Fatalf("inner result not JSON: %v", err)
			}
			gotA, _ := got["a"].([]any)
			gotB, _ := got["b"].([]any)
			if len(gotA) != tc.lenA {
				t.Fatalf("first array = %d elements, want all %d", len(gotA), tc.lenA)
			}
			if len(gotB) != tc.keepB {
				t.Fatalf("second array = %d elements, want maximum %d (maxBytes=%d)", len(gotB), tc.keepB, maxBytes)
			}
		})
	}
}
