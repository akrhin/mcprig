package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// p6SingleToolManager serves one in-memory tool named big on server "alpha".
func p6SingleToolManager(t *testing.T, schema any, fn func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "big", Description: "big numbers", InputSchema: schema}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return fn(req)
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func p6ParseUseNumber(t *testing.T, raw string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return out
}

func p6NumberAt(t *testing.T, obj map[string]any, key, want string) {
	t.Helper()
	got, ok := obj[key].(json.Number)
	if !ok || string(got) != want {
		t.Fatalf("%s = %T %#v, want json.Number %s", key, obj[key], obj[key], want)
	}
}

var p6LargeNumbers = []string{
	"9007199254740991",  // 2^53-1
	"9007199254740992",  // 2^53
	"9007199254740993",  // 2^53+1 — rounds to 2^53 in float64
	"-9007199254740993", // large negative past 2^53
	"18446744073709551615",
	"18446744073709551616",
}

// H4: envelope.data comes from JSON text and must keep every integer literal
// exact (UseNumber), both on the wire and in the parsed value.
func TestP6EnvelopeKeepsLargeNumbersFromTextJSON(t *testing.T) {
	for _, lit := range p6LargeNumbers {
		t.Run(lit, func(t *testing.T) {
			text := `{"id":` + lit + `,"nested":{"n":` + lit + `},"list":[` + lit + `]}`
			m := p6SingleToolManager(t, objectSchema(map[string]any{}), func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
			})
			cs := clientFor(t, m.Server())
			res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
			if res.IsError {
				t.Fatalf("invoke_command: %s", resultText(t, res))
			}
			raw := resultText(t, res)
			if !strings.Contains(raw, `"id":`+lit) {
				t.Fatalf("envelope wire lost %s: %s", lit, raw)
			}
			env := p6ParseUseNumber(t, raw)
			if env["ok"] != true {
				t.Fatalf("envelope ok=%v", env["ok"])
			}
			data, _ := env["data"].(map[string]any)
			p6NumberAt(t, data, "id", lit)
			nested, _ := data["nested"].(map[string]any)
			p6NumberAt(t, nested, "n", lit)
			list, _ := data["list"].([]any)
			if len(list) != 1 {
				t.Fatalf("list = %#v", data["list"])
			}
			if got, ok := list[0].(json.Number); !ok || string(got) != lit {
				t.Fatalf("list[0] = %T %#v, want json.Number %s", list[0], list[0], lit)
			}
		})
	}
}

// H4: FastMCP's {"result":"<json>"} wrapper unwraps with UseNumber, including
// the truncated shape where the marker sits beside result.
func TestP6FastMCPWrapperKeepsLargeNumbers(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	for _, lit := range p6LargeNumbers {
		t.Run(lit, func(t *testing.T) {
			res := &mcp.CallToolResult{
				StructuredContent: map[string]any{"result": `{"id":` + lit + `}`},
			}
			out := m.envelopeResult("alpha", "wrap", time.Now(), res, nil)
			env, _ := out.StructuredContent.(map[string]any)
			data, _ := env["data"].(map[string]any)
			p6NumberAt(t, data, "id", lit)
			if raw := resultText(t, out); !strings.Contains(raw, `"id":`+lit) {
				t.Fatalf("wire lost %s: %s", lit, raw)
			}

			res.StructuredContent = map[string]any{
				"result":        `{"id":` + lit + `,"items":[1]}`,
				truncatedMarker: map[string]any{"field": "result"},
			}
			out = m.envelopeResult("alpha", "wrap", time.Now(), res, nil)
			env, _ = out.StructuredContent.(map[string]any)
			if env["truncated"] != true {
				t.Fatalf("truncated wrapper lost marker: %#v", env)
			}
			data, _ = env["data"].(map[string]any)
			p6NumberAt(t, data, "id", lit)
			if _, ok := data[truncatedMarker]; !ok {
				t.Fatalf("marker not copied into data: %#v", data)
			}
			if raw := resultText(t, out); !strings.Contains(raw, `"id":`+lit) {
				t.Fatalf("truncated wire lost %s: %s", lit, raw)
			}
		})
	}
}

// H4: structuredContent is passed through with exact numbers; truncated marker
// on a structured answer does not stringify or round numbers.
func TestP6EnvelopeKeepsLargeNumbersInStructuredContent(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	for _, lit := range p6LargeNumbers {
		t.Run(lit, func(t *testing.T) {
			res := &mcp.CallToolResult{
				StructuredContent: map[string]any{
					"id":            json.Number(lit),
					truncatedMarker: map[string]any{"field": "items"},
				},
			}
			out := m.envelopeResult("alpha", "big", time.Now(), res, nil)
			env, _ := out.StructuredContent.(map[string]any)
			if env["truncated"] != true {
				t.Fatalf("marker not seen: %#v", env)
			}
			data, _ := env["data"].(map[string]any)
			p6NumberAt(t, data, "id", lit)
			if raw := resultText(t, out); !strings.Contains(raw, `"id":`+lit) {
				t.Fatalf("wire lost %s: %s", lit, raw)
			}
		})
	}
}

// H4: the trailing-token check keeps malformed trailing garbage out of data,
// exactly as strict JSON parsing did before UseNumber.
func TestP6EnvelopeRejectsTrailingJSON(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	for _, bad := range []string{`{"a":1} extra`, `{"a":1}{"b":2}`, `[1] [2]`} {
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: bad}}}
		out := m.envelopeResult("alpha", "bad", time.Now(), res, nil)
		env, _ := out.StructuredContent.(map[string]any)
		if env["data"] != nil {
			t.Fatalf("data = %#v for trailing JSON %q, want nil", env["data"], bad)
		}
	}
}

// H4 (preflight): the "Вызов:" suggestion carries parameters as sent, so a
// literal past 2^53 must not round; paramsObject itself keeps json.Number.
func TestP6PreflightSuggestionKeepsLargeNumbers(t *testing.T) {
	schema := objectSchema(map[string]any{
		"id":  map[string]any{"type": "integer"},
		"tag": map[string]any{"type": "string"},
	}, "id", "tag")
	for _, lit := range p6LargeNumbers {
		t.Run(lit, func(t *testing.T) {
			got := paramsObject(json.RawMessage(`{"id":` + lit + `}`))
			if n, ok := got["id"].(json.Number); !ok || string(n) != lit {
				t.Fatalf("paramsObject id = %T %#v, want json.Number %s", got["id"], got["id"], lit)
			}

			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": json.RawMessage(`{"id":` + lit + `}`),
			})
			if !res.IsError {
				t.Fatal("missing required tag must be refused")
			}
			text := resultText(t, res)
			if !strings.Contains(text, `"id":`+lit) {
				t.Fatalf("suggestion rounded %s: %s", lit, text)
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("refusal reached upstream %d times", n)
			}
		})
	}
}

// H4 (preflight): paramsObject keeps null/malformed/trailing input an empty
// non-nil map.
func TestP6ParamsObjectEdgeCases(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", `{"a":1} {"b":2}`, `{broken`, `[]`} {
		got := paramsObject(json.RawMessage(raw))
		if got == nil {
			t.Fatalf("paramsObject(%q) returned nil map", raw)
		}
		got["write"] = 1 // must not panic
	}
	trailing := paramsObject(json.RawMessage(`{"a":1} {"b":2}`))
	if len(trailing) != 0 {
		t.Fatalf("trailing JSON must decode to empty map, got %#v", trailing)
	}
}

// 4.4: patternProperties declares keys too; with additionalProperties:false a
// matching key is valid and must pass preflight, while a truly unknown key is
// still refused. Patterns the proxy cannot interpret relax the unknown check.
func TestP6PreflightPatternProperties(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"mode": map[string]any{"type": "string"}},
		"patternProperties":    map[string]any{"^x-": map[string]any{"type": "string"}},
		"additionalProperties": false,
		"required":             []string{"mode"},
	}
	if err := preflightError("alpha", "typed", schema, json.RawMessage(`{"mode":"fast","x-trace":"abc","x-n":12}`)); err != nil {
		t.Fatalf("patternProperties keys refused: %v", err)
	}
	err := preflightError("alpha", "typed", schema, json.RawMessage(`{"mode":"fast","bogus":1}`))
	if err == nil {
		t.Fatal("truly unknown key must still be refused")
	}
	if strings.Contains(err.Error(), "x-trace") || strings.Contains(err.Error(), "x-n") {
		t.Fatalf("pattern key reported unknown: %v", err)
	}
	if !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("refusal does not name bogus: %v", err)
	}
	// Pattern key close to a property name must not trigger a typo hint.
	err = preflightError("alpha", "typed", schema, json.RawMessage(`{"mode":"fast","mde-x":1}`))
	if err == nil || strings.Contains(err.Error(), "похоже") {
		t.Fatalf("pattern/unknown handling produced typo hint: %v", err)
	}

	// Uninterpretable patternProperties: wrong shape or invalid regexp — a
	// wrong refusal costs more than a downstream error, so no key is unknown.
	for name, patterns := range map[string]any{
		"invalid regexp": map[string]any{"(": map[string]any{}},
		"wrong shape":    "^x-",
		"null":           nil,
	} {
		t.Run(name, func(t *testing.T) {
			bad := map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"mode": map[string]any{"type": "string"}},
				"patternProperties":    patterns,
				"additionalProperties": false,
			}
			if err := preflightError("alpha", "typed", bad, json.RawMessage(`{"mode":"fast","anything":1}`)); err != nil {
				t.Fatalf("uninterpretable patternProperties refused valid params: %v", err)
			}
		})
	}

	// With a matching pattern, a missing required field is still reported but
	// the example keeps the pattern key.
	schemaReq := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{},
		"patternProperties":    map[string]any{"^env_": map[string]any{"type": "string"}},
		"additionalProperties": false,
		"required":             []string{"env_home"},
	}
	err = preflightError("alpha", "typed", schemaReq, json.RawMessage(`{"other":1}`))
	if err == nil || !strings.Contains(err.Error(), "env_home") {
		t.Fatalf("required inside patternProperties not reported: %v", err)
	}
}
