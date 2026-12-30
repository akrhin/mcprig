package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// metaToolsF5 — the ten meta-tools and the exact top-level properties their
// flat input schemas must expose.
var metaToolsF5Props = map[string][]string{
	"list_servers":      {"filter", "server", "probe", "depth"},
	"list_commands":     {"server", "servers", "prefix", "namesOnly", "detail", "refresh", "maxBytes", "depth"},
	"search_tools":      {"query", "server", "limit", "read_only"},
	"describe_commands": {"server", "command_names", "refresh", "maxBytes"},
	"invoke_command":    {"server", "command_name", "command", "parameters", "maxBytes", "timeoutMs", "envelope"},
	"invoke_many":       {"calls", "maxBytes"},
	"list_resources":    {"server", "maxBytes"},
	"read_resource":     {"server", "uri", "maxBytes"},
	"list_prompts":      {"server", "maxBytes"},
	"get_prompt":        {"server", "name", "arguments", "maxBytes"},
}

var metaToolsF5Required = map[string][]string{
	"invoke_command":    {"server"},
	"invoke_many":       {"calls"},
	"search_tools":      {"query"},
	"describe_commands": {"server"},
	"read_resource":     {"uri"},
	"get_prompt":        {"server", "name"},
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func schemaRequiredFields(t *testing.T, tool string, schema map[string]any) []string {
	t.Helper()
	switch req := schema["required"].(type) {
	case nil:
		return nil
	case []any:
		out := make([]string, 0, len(req))
		for _, v := range req {
			s, ok := v.(string)
			if !ok {
				t.Fatalf("%s: required has non-string %T", tool, v)
			}
			out = append(out, s)
		}
		return out
	case []string:
		return req
	default:
		t.Fatalf("%s: unexpected required type %T", tool, schema["required"])
		return nil
	}
}

func assertNoCombinatorKeys(t *testing.T, path string, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for _, banned := range []string{"anyOf", "oneOf", "allOf", "not"} {
			if _, ok := x[banned]; ok {
				t.Errorf("%s: schema carries %q; schemas must be flat", path, banned)
			}
		}
		for k, child := range x {
			assertNoCombinatorKeys(t, path+"."+k, child)
		}
	case []any:
		for i, child := range x {
			assertNoCombinatorKeys(t, fmt.Sprintf("%s[%d]", path, i), child)
		}
	}
}

// TestMetaSchemasF5Flat checks tools/list through a real MCP client: every
// meta-tool schema is a flat object with the exact properties and required
// list, no anyOf/oneOf/allOf/not anywhere, and invoke_many's item schema is a
// plain object with only the five per-call fields.
func TestMetaSchemasF5Flat(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}
	for name, wantProps := range metaToolsF5Props {
		tool := tools[name]
		if tool == nil {
			t.Errorf("meta-tool %q missing", name)
			continue
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Errorf("%s: InputSchema is %T, want object", name, tool.InputSchema)
			continue
		}
		if schema["type"] != "object" {
			t.Errorf("%s: type = %v, want object", name, schema["type"])
		}
		assertNoCombinatorKeys(t, name, schema)

		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s: properties missing or wrong type %T", name, schema["properties"])
			continue
		}
		want := slices.Clone(wantProps)
		slices.Sort(want)
		if got := sortedKeys(props); !slices.Equal(got, want) {
			t.Errorf("%s: properties = %v, want %v", name, got, want)
		}
		gotReq := schemaRequiredFields(t, name, schema)
		wantReq := slices.Clone(metaToolsF5Required[name])
		if !slices.Equal(gotReq, wantReq) {
			t.Errorf("%s: required = %v, want %v", name, gotReq, wantReq)
		}
		if name == "invoke_command" {
			env, _ := props["envelope"].(map[string]any)
			if env == nil || env["type"] != "boolean" {
				t.Errorf("invoke_command: envelope property missing boolean type: %v", props["envelope"])
			}
			params, _ := props["parameters"].(map[string]any)
			if params == nil || params["type"] != "object" {
				t.Errorf("invoke_command: parameters must be object: %v", props["parameters"])
			}
		}
	}

	im, ok := tools["invoke_many"].InputSchema.(map[string]any)
	if !ok {
		t.Fatal("invoke_many schema missing")
	}
	imProps := im["properties"].(map[string]any)
	calls, _ := imProps["calls"].(map[string]any)
	items, _ := calls["items"].(map[string]any)
	if items == nil {
		t.Fatal("invoke_many.calls.items missing")
	}
	if items["type"] != "object" {
		t.Errorf("invoke_many items.type = %v, want object", items["type"])
	}
	assertNoCombinatorKeys(t, "invoke_many.calls.items", items)
	itemProps, _ := items["properties"].(map[string]any)
	wantItemProps := []string{"command", "command_name", "parameters", "server", "timeoutMs"}
	if got := sortedKeys(itemProps); !slices.Equal(got, wantItemProps) {
		t.Errorf("invoke_many items.properties = %v, want %v", got, wantItemProps)
	}
	if got := schemaRequiredFields(t, "invoke_many.calls.items", items); !slices.Equal(got, []string{"server"}) {
		t.Errorf("invoke_many items.required = %v, want [server]", got)
	}
	itemParams, _ := itemProps["parameters"].(map[string]any)
	if itemParams == nil || itemParams["type"] != "object" {
		t.Errorf("invoke_many items.parameters must be object: %v", itemProps["parameters"])
	}
}

// TestMetaSchemasF5Descriptions rejects stale claims in the tool descriptions
// and checks the raw MCP / Code Mode wording on the six meta-tools defined
// in manager.go. invoke_command names the "Error: " prefix only in its JS
// catch snippet.
func TestMetaSchemasF5Descriptions(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	managerTools := map[string]bool{
		"list_servers": true, "list_commands": true, "search_tools": true,
		"describe_commands": true, "invoke_command": true, "invoke_many": true,
	}
	for _, tool := range res.Tools {
		desc := tool.Description
		if tool.Name != "invoke_command" && strings.Contains(desc, "Error: ") {
			t.Errorf("%s: stale Error: prefix claim in description", tool.Name)
		}
		withoutMarker := strings.ReplaceAll(desc, "_mcprig_truncated", "")
		if strings.Contains(withoutMarker, "_truncated") {
			t.Errorf("%s: bare _truncated name in description", tool.Name)
		}
		if strings.Contains(strings.ToLower(desc), "null counts as missing") {
			t.Errorf("%s: stale flat null rule in description", tool.Name)
		}
		if !managerTools[tool.Name] {
			continue
		}
		for _, want := range []string{"execute", "Code Mode", "isError:true", "content[0].text", "tools.mcprig."} {
			if !strings.Contains(desc, want) {
				t.Errorf("%s: description missing %q", tool.Name, want)
			}
		}
	}
}

// metaFixture builds a manager with one in-memory server "alpha" whose only
// tool "typed" counts its handler invocations; dials counts connections.
type metaFixture struct {
	cs    *mcp.ClientSession
	dials *int32
	calls *int32
}

func newMetaFixture(t *testing.T) *metaFixture {
	t.Helper()
	var dials, calls int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := typedUpstream(&calls, objectSchema(map[string]any{"text": map[string]any{"type": "string"}}))
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	return &metaFixture{cs: cs, dials: &dials, calls: &calls}
}

func TestMetaSchemasF5RuntimeValidation(t *testing.T) {
	t.Run("invoke_command no command_name", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_command", map[string]any{"server": "alpha"})
		if !res.IsError {
			t.Fatal("invoke_command without command_name/command must be an error")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "command_name") {
			t.Fatalf("want a clear command_name error, got %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("rejected call reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})

	t.Run("invoke_command differing names", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed", "command": "other",
		})
		if !res.IsError {
			t.Fatal("differing command_name/command must be an error")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "command_name") {
			t.Fatalf("want a clear command_name error, got %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("rejected call reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})

	t.Run("invoke_command extra key", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed", "foo": 1,
		})
		if !res.IsError {
			t.Fatal("extra top-level key must be an error")
		}
		text := resultText(t, res)
		for _, want := range []string{"лишние ключи: foo", "допустимые:", "envelope"} {
			if !strings.Contains(text, want) {
				t.Fatalf("extra-key error missing %q: %q", want, text)
			}
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("rejected call reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})

	t.Run("invoke_command non-bool envelope", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed", "envelope": "yes",
		})
		if !res.IsError {
			t.Fatal("non-boolean envelope must be an error")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "envelope") || !strings.Contains(text, "логическое") {
			t.Fatalf("want a clear envelope type error, got %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("rejected call reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})

	t.Run("invoke_command valid and envelope", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed", "parameters": map[string]any{"text": "hi"},
		})
		if res.IsError {
			t.Fatalf("valid invoke_command rejected: %s", resultText(t, res))
		}
		if got := resultText(t, res); got != "ok" {
			t.Fatalf("result = %q, want ok", got)
		}
		if n := atomic.LoadInt32(f.calls); n != 1 {
			t.Fatalf("upstream calls = %d, want 1", n)
		}

		res = call(t, f.cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed", "envelope": true,
		})
		if res.IsError {
			t.Fatalf("envelope invoke_command rejected: %s", resultText(t, res))
		}
		env, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("envelope structuredContent is %T, want object", res.StructuredContent)
		}
		if env["ok"] != true || env["server"] != "alpha" || env["command"] != "typed" || env["text"] != "ok" || env["truncated"] != false {
			t.Fatalf("unexpected envelope: %v", env)
		}
		if _, hasErr := env["error"]; hasErr || len(env) != 7 {
			t.Fatalf("success envelope must carry 7 keys without error, got %v", env)
		}
		var wire map[string]any
		if err := json.Unmarshal([]byte(resultText(t, res)), &wire); err != nil {
			t.Fatalf("envelope text is not JSON: %v", err)
		}
		if wire["ok"] != true || wire["server"] != "alpha" || wire["command"] != "typed" {
			t.Fatalf("unexpected envelope text: %v", wire)
		}
		if n := atomic.LoadInt32(f.calls); n != 2 {
			t.Fatalf("upstream calls = %d, want 2", n)
		}
	})

	t.Run("list_commands args reach handler", func(t *testing.T) {
		f := newMetaFixture(t)

		res := call(t, f.cs, "list_commands", map[string]any{})
		if !res.IsError {
			t.Fatal("empty list_commands must be an error from the handler")
		}
		if text := resultText(t, res); !strings.Contains(text, "нужен параметр server или servers") {
			t.Fatalf("empty list_commands error = %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 {
			t.Fatalf("empty list_commands dialed upstream: %d", *f.dials)
		}

		res = call(t, f.cs, "list_commands", map[string]any{"server": "alpha"})
		if res.IsError {
			t.Fatalf("list_commands with server rejected: %s", resultText(t, res))
		}
		var cmds []map[string]any
		if err := json.Unmarshal([]byte(resultText(t, res)), &cmds); err != nil {
			t.Fatalf("list_commands server output: %v", err)
		}
		if len(cmds) != 1 || cmds[0]["name"] != "typed" {
			t.Fatalf("unexpected list_commands output: %v", cmds)
		}

		res = call(t, f.cs, "list_commands", map[string]any{"servers": []string{"alpha"}})
		if res.IsError {
			t.Fatalf("list_commands with servers rejected: %s", resultText(t, res))
		}
		var byServer map[string]any
		if err := json.Unmarshal([]byte(resultText(t, res)), &byServer); err != nil {
			t.Fatalf("list_commands servers output: %v", err)
		}
		if _, ok := byServer["alpha"]; !ok {
			t.Fatalf("list_commands servers output lacks alpha: %v", byServer)
		}

		dials := atomic.LoadInt32(f.dials)
		res = call(t, f.cs, "list_commands", map[string]any{"server": "alpha", "servers": []string{"alpha"}})
		if !res.IsError {
			t.Fatal("list_commands with both server and servers must be an error")
		}
		if atomic.LoadInt32(f.dials) != dials {
			t.Fatal("both server and servers should fail before dialing")
		}
	})

	t.Run("invoke_many rejects bad batch before running", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "alpha", "command_name": "typed"},
			map[string]any{"server": "alpha"},
		}})
		if !res.IsError {
			t.Fatal("invoke_many with missing command name must fail")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "calls[1]") || !strings.Contains(text, "command_name") {
			t.Fatalf("want calls[1] command_name error, got %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("invalid batch reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})

	t.Run("invoke_many rejects envelope in an element", func(t *testing.T) {
		f := newMetaFixture(t)
		res := call(t, f.cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "alpha", "command_name": "typed", "envelope": true},
		}})
		if !res.IsError {
			t.Fatal("invoke_many with envelope in a call must fail")
		}
		text := resultText(t, res)
		if !strings.Contains(text, "calls[0]: лишние ключи: envelope") {
			t.Fatalf("want calls[0] extra-key error, got %q", text)
		}
		if atomic.LoadInt32(f.dials) != 0 || atomic.LoadInt32(f.calls) != 0 {
			t.Fatalf("invalid batch reached upstream: dials=%d calls=%d", *f.dials, *f.calls)
		}
	})
}
