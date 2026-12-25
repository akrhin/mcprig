package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// strictUpstream is one in-memory downstream with a tool that requires two
// arguments, plus a counter of the calls that actually reached it.
func strictUpstream(calls *int32) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name: "strict",
			InputSchema: objectSchema(map[string]any{
				"query":       map[string]any{"type": "string"},
				"libraryName": map[string]any{"type": "string"},
			}, "query", "libraryName"),
		}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			atomic.AddInt32(calls, 1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

// A call without a required argument is refused before the upstream and the
// answer names both the field and the call to repeat.
func TestInvokeCommandMissingRequired(t *testing.T) {
	var calls int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := strictUpstream(&calls)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())
	// Каталог нужен до проверки: без него у прокси нет схемы.
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})

	bad := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "strict",
		"parameters": map[string]any{"query": "mcp"},
	})
	if !bad.IsError {
		t.Fatal("a call without a required argument must return isError")
	}
	text := resultText(t, bad)
	for _, want := range []string{"libraryName", "query", `"command_name":"strict"`} {
		if !strings.Contains(text, want) {
			t.Errorf("the refusal must carry %q, got %q", want, text)
		}
	}
	if got := strings.Count(text, "libraryName"); got < 2 {
		t.Errorf("the suggestion must prefill the missing field, got %q", text)
	}
	if strings.Contains(text, `\u003c`) {
		t.Errorf("placeholders must stay readable, got %q", text)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("a refused call must not reach the upstream, got %d call(s)", n)
	}

	ok := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "strict",
		"parameters": map[string]any{"query": "mcp", "libraryName": "mcprig"},
	})
	if ok.IsError {
		t.Fatalf("a complete call must pass: %s", resultText(t, ok))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("a complete call must reach the upstream once, got %d", n)
	}
}

// parameters:null обнулял map внутри incompleteArgsErr, и следующий
// args[name] = … ронял паникой весь набор. Отказ обязан назвать недостающие
// поля, а сессия — остаться живой.
func TestInvokeCommandNullParameters(t *testing.T) {
	var calls int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := strictUpstream(&calls)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})

	for _, tc := range []struct {
		name   string
		params any
	}{
		{"null вместо объекта", nil},
		{"поле null", map[string]any{"query": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "strict", "parameters": tc.params,
			})
			if !bad.IsError {
				t.Fatal("вызов без обязательных полей обязан вернуть isError")
			}
			text := resultText(t, bad)
			for _, want := range []string{"параметры неполные", "query", "libraryName", `"parameters"`} {
				if !strings.Contains(text, want) {
					t.Fatalf("отказ не содержит %q: %q", want, text)
				}
			}
		})
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ не должен доходить до апстрима, дошло %d", n)
	}

	// Сессия жива после отказов: обычный вызов проходит.
	ok := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "strict",
		"parameters": map[string]any{"query": "mcp", "libraryName": "mcprig"},
	})
	if ok.IsError {
		t.Fatalf("вызов после отказа: %s", resultText(t, ok))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("вызов после отказа дошёл %d раз, want 1", n)
	}
}

// Тот же null внутри invoke_many: падает только этот элемент, сосед идёт.
func TestInvokeManyNullParameters(t *testing.T) {
	var calls int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := strictUpstream(&calls)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})

	res := call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
		{"server": "alpha", "command_name": "strict", "parameters": nil},
		{"server": "alpha", "command_name": "strict", "parameters": map[string]any{"query": "mcp", "libraryName": "mcprig"}},
	}})
	if res.IsError {
		t.Fatalf("частичный отказ остаётся данными: %s", resultText(t, res))
	}
	var out []struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("ответ invoke_many: %v", err)
	}
	if len(out) != 2 || out[0].OK || out[1].OK == false {
		t.Fatalf("ожидался отказ и успех, got %+v", out)
	}
	for _, want := range []string{"параметры неполные", "libraryName"} {
		if !strings.Contains(out[0].Error, want) {
			t.Fatalf("error[0] не содержит %q: %q", want, out[0].Error)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("до апстрима дошёл %d вызов(ов), want 1", n)
	}
}

func TestRequiredParams(t *testing.T) {
	schema := objectSchema(map[string]any{
		"query":       map[string]any{"type": "string"},
		"libraryName": map[string]any{"type": "string"},
	}, "query", "libraryName")
	altSchema := func(key string, branches []any) map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "string"},
				"b": map[string]any{"type": "string"},
			},
			"required": []string{"b"},
			key:        branches,
		}
	}
	needAlt := []any{map[string]any{"required": []string{"a"}}, map[string]any{"required": []string{"b"}}}
	allAlt := []any{map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}}}

	cases := []struct {
		name   string
		schema any
		params string
		want   string
	}{
		{"оба есть", schema, `{"query":"a","libraryName":"b"}`, ""},
		{"одного нет", schema, `{"query":"a"}`, "libraryName"},
		{"пустой объект", schema, `{}`, "query libraryName"},
		{"без parameters", schema, ``, "query libraryName"},
		{"null считается отсутствием", schema, `{"query":null,"libraryName":"b"}`, "query"},
		{"схема из сырого JSON", json.RawMessage(`{"type":"object","required":["query"]}`), `{}`, "query"},
		{"anyOf наверху — не проверяем", withAnyOf(objectSchema(map[string]any{}), "a", "b"), `{}`, ""},
		{"anyOf наверху — верхний required не проверяем", altSchema("anyOf", needAlt), `{"a":"x"}`, ""},
		{"oneOf наверху — верхний required не проверяем", altSchema("oneOf", needAlt), `{"a":"x"}`, ""},
		{"allOf наверху — верхний required не проверяем", altSchema("allOf", allAlt), `{"a":"x"}`, ""},
		{"схемы нет", nil, `{}`, ""},
		{"required нет", objectSchema(map[string]any{"a": map[string]any{}}), `{}`, ""},
		{"parameters массив — ни одного поля нет", schema, `["a"]`, "query libraryName"},
		{"parameters строка — ни одного поля нет", schema, `"a"`, "query libraryName"},
		{"схема из битого JSON — не проверяем", json.RawMessage(`{"type":`), `{}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(requiredParams(tc.schema, json.RawMessage(tc.params)), " ")
			if got != tc.want {
				t.Fatalf("want %q, got %q", tc.want, got)
			}
		})
	}
}
