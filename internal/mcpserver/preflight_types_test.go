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

// typedUpstream is an in-memory downstream whose single tool carries the given
// input schema and counts the calls that reached it.
func typedUpstream(calls *int32, schema any) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "typed",
			InputSchema: schema,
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

func preflightManager(t *testing.T, calls *int32, schema any) *mcp.ClientSession {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	upstream := typedUpstream(calls, schema)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	return cs
}

func typedSchema(additional any) map[string]any {
	s := objectSchema(map[string]any{
		"breakpoints": map[string]any{"type": "string"},
		"count":       map[string]any{"type": "integer"},
		"ratio":       map[string]any{"type": "number"},
		"flag":        map[string]any{"type": "boolean"},
		"tags":        map[string]any{"type": "array"},
		"meta":        map[string]any{"type": "object"},
	}, "breakpoints")
	if additional != nil {
		s["additionalProperties"] = additional
	}
	return s
}

func exampleSchema(additional any) map[string]any {
	s := objectSchema(map[string]any{
		"query":       map[string]any{"type": "string"},
		"libraryName": map[string]any{"type": "string"},
	}, "query", "libraryName")
	if additional != nil {
		s["additionalProperties"] = additional
	}
	return s
}

func exampleCall(t *testing.T, text string) map[string]any {
	t.Helper()
	idx := strings.Index(text, "Вызов: ")
	if idx < 0 {
		t.Fatalf("в отказе нет примера вызова: %q", text)
	}
	rest := text[idx+len("Вызов: "):]
	line := strings.SplitN(rest, "\n", 2)[0]
	var out struct {
		Parameters map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		t.Fatalf("пример вызова не JSON (%q): %v", line, err)
	}
	if out.Parameters == nil {
		t.Fatalf("в примере нет parameters: %q", line)
	}
	return out.Parameters
}

// breakpoints as an array is a common mistake (dap-mcp): refuse before the
// upstream, name the field and the JSON-string workaround.
func TestPreflightRejectsArrayForStringParam(t *testing.T) {
	var calls int32
	cs := preflightManager(t, &calls, typedSchema(nil))
	bad := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"breakpoints": []map[string]any{{"path": "/tmp/x.go", "line": 6}}},
	})
	if !bad.IsError {
		t.Fatal("массив в строковом параметре обязан быть ошибкой")
	}
	text := resultText(t, bad)
	for _, want := range []string{"неверный тип параметров", `"breakpoints"`, "string", "массив", "JSON.stringify"} {
		if !strings.Contains(text, want) {
			t.Errorf("отказ не содержит %q: %q", want, text)
		}
	}
	if strings.Contains(text, `\u003c`) {
		t.Errorf("заглушки должны остаться читаемыми: %q", text)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ по типу не должен доходить до апстрима, дошло %d", n)
	}
}

// The same breakpoints as a JSON string pass and reach the upstream once.
func TestPreflightAllowsJSONStringForBreakpoints(t *testing.T) {
	var calls int32
	cs := preflightManager(t, &calls, typedSchema(nil))
	ok := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"breakpoints": `[{"path":"/tmp/x.go","line":6}]`},
	})
	if ok.IsError {
		t.Fatalf("строка в строковом параметре должна проходить: %s", resultText(t, ok))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("вызов должен дойти до апстрима один раз, дошло %d", n)
	}
}

// Top-level type checks: every simple JSON type accepts its own kind and
// refuses the neighbouring ones.
func TestPreflightTopLevelTypes(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		ok     bool
		param  string
		typ    string
	}{
		{"integer 2", map[string]any{"count": 2}, true, "", ""},
		{"integer 1.5", map[string]any{"count": 1.5}, false, "count", "integer"},
		{"integer строкой", map[string]any{"count": "2"}, false, "count", "integer"},
		{"boolean true", map[string]any{"flag": true}, true, "", ""},
		{"boolean строкой", map[string]any{"flag": "true"}, false, "flag", "boolean"},
		{"array срезом", map[string]any{"tags": []any{"a", "b"}}, true, "", ""},
		{"array объектом", map[string]any{"tags": map[string]any{"a": 1}}, false, "tags", "array"},
		{"object объектом", map[string]any{"meta": map[string]any{"k": 1}}, true, "", ""},
		{"object массивом", map[string]any{"meta": []any{1}}, false, "meta", "object"},
		{"number 1.5", map[string]any{"ratio": 1.5}, true, "", ""},
		{"number строкой", map[string]any{"ratio": "1.5"}, false, "ratio", "number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, typedSchema(nil))
			params := map[string]any{"breakpoints": "[]"}
			for k, v := range tc.params {
				params[k] = v
			}
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed", "parameters": params,
			})
			if tc.ok {
				if res.IsError {
					t.Fatalf("вызов должен пройти: %s", resultText(t, res))
				}
				if n := atomic.LoadInt32(&calls); n != 1 {
					t.Fatalf("вызов дошёл %d раз, want 1", n)
				}
				return
			}
			if !res.IsError {
				t.Fatal("неверный тип обязан вернуть isError")
			}
			text := resultText(t, res)
			for _, want := range []string{"неверный тип параметров", tc.param, tc.typ} {
				if !strings.Contains(text, want) {
					t.Errorf("отказ не содержит %q: %q", want, text)
				}
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ по типу дошёл до апстрима %d раз", n)
			}
		})
	}
}

// Variants, enums, untyped and nullable properties must never be refused by
// the simple type check.
func TestPreflightSkipsVariantsAndNull(t *testing.T) {
	schema := objectSchema(map[string]any{
		"any":  map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}},
		"one":  map[string]any{"oneOf": []any{map[string]any{"type": "string"}}},
		"all":  map[string]any{"allOf": []any{map[string]any{"type": "object"}}},
		"kind": map[string]any{"type": "string", "enum": []any{"a", "b"}},
		"fix":  map[string]any{"type": "string", "const": "x"},
		"May":  map[string]any{"type": []any{"string", "null"}},
		"free": map[string]any{"description": "no type"},
		"nil":  map[string]any{"type": "string"},
	})
	var calls int32
	cs := preflightManager(t, &calls, schema)
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{
			"any": 5, "one": []any{}, "all": "x", "kind": 5, "fix": false,
			"May": 5, "free": 5, "nil": nil,
		},
	})
	if res.IsError {
		t.Fatalf("вариативные/необязательные поля не должны отклоняться: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("вызов дошёл %d раз, want 1", n)
	}
}

// Unknown keys stay out of the suggested call and are listed separately, with
// the additionalProperties verdict in the text.
func TestPreflightExampleFiltersUnknownKeys(t *testing.T) {
	const unknownLine = "неизвестные для этой схемы ключи (не в properties): filePath, name_path, symbol, task"
	cases := []struct {
		name       string
		additional any
		want       []string
		notWant    []string
	}{
		{"additionalProperties false", false,
			[]string{unknownLine, "additionalProperties: false", "апстрим"}, []string{"не объявляет"}},
		{"additionalProperties true", true,
			[]string{unknownLine, "не объявляет"}, []string{"апстрим их отклонит"}},
		{"additionalProperties не задано", nil,
			[]string{unknownLine, "не объявляет"}, []string{"апстрим их отклонит"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, exampleSchema(tc.additional))
			bad := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": map[string]any{
					"query": "mcp", "name_path": "pkg", "symbol": "X",
					"task": "t", "filePath": "f",
				},
			})
			if !bad.IsError {
				t.Fatal("пропущенный обязательный параметр обязан вернуть isError")
			}
			text := resultText(t, bad)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("отказ не содержит %q: %q", want, text)
				}
			}
			for _, want := range tc.notWant {
				if strings.Contains(text, want) {
					t.Errorf("отказ не должен содержать %q: %q", want, text)
				}
			}
			params := exampleCall(t, text)
			if params["query"] != "mcp" || params["libraryName"] != "<libraryName>" {
				t.Errorf("пример должен содержать properties и заглушку, got %v", params)
			}
			for _, key := range []string{"name_path", "symbol", "task", "filePath"} {
				if _, ok := params[key]; ok {
					t.Errorf("посторонний ключ %q попал в пример: %v", key, params)
				}
			}
			if len(params) != 2 {
				t.Errorf("в примере должны остаться только ключи из properties, got %v", params)
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ дошёл до апстрима %d раз", n)
			}
		})
	}
}

// A schema without properties keeps only required placeholders in the example.
func TestPreflightExampleWithoutProperties(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []string{"needed", "other"},
	}
	var calls int32
	cs := preflightManager(t, &calls, schema)
	bad := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"needed": "x", "junk": 1},
	})
	if !bad.IsError {
		t.Fatal("пропущенный обязательный параметр обязан вернуть isError")
	}
	text := resultText(t, bad)
	params := exampleCall(t, text)
	if len(params) != 1 || params["other"] != "<other>" {
		t.Fatalf("без properties в примере только заглушки обязательных, got %v", params)
	}
	if _, ok := params["junk"]; ok {
		t.Fatal("посторонний ключ попал в пример без properties")
	}
	if !strings.Contains(text, "junk") {
		t.Errorf("посторонний ключ должен быть перечислен в тексте: %q", text)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до апстрима %d раз", n)
	}
}

// Missing fields and wrong types are reported together in one refusal.
func TestPreflightReportsMissingAndTypesTogether(t *testing.T) {
	schema := objectSchema(map[string]any{
		"breakpoints": map[string]any{"type": "string"},
		"count":       map[string]any{"type": "integer"},
		"tags":        map[string]any{"type": "array"},
	}, "breakpoints", "tags")
	var calls int32
	cs := preflightManager(t, &calls, schema)
	bad := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"breakpoints": []any{}, "count": 1.5},
	})
	if !bad.IsError {
		t.Fatal("неполный вызов с неверным типом обязан вернуть isError")
	}
	text := resultText(t, bad)
	for _, want := range []string{
		"параметры неполные", "tags",
		"неверный тип параметров", `"breakpoints"`, `"count"`, "integer",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("отказ не содержит %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до апстрима %d раз", n)
	}
}

// A raw JSON schema (as kept for exact literals) is read the same way.
func TestPreflightRawJSONSchema(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"allow":{"type":"boolean"}},"required":["allow"],"additionalProperties":false}`)
	err := preflightError("alpha", "typed", schema, json.RawMessage(`{"allow":"yes","extra":1}`))
	if err == nil {
		t.Fatal("строка вместо boolean обязана быть отказом")
	}
	for _, want := range []string{"неверный тип параметров", `"allow"`, "boolean", "extra", "апстрим"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("отказ не содержит %q: %q", want, err.Error())
		}
	}
	params := exampleCall(t, err.Error())
	if _, ok := params["extra"]; ok {
		t.Errorf("посторонний ключ попал в пример: %v", params)
	}
	if params["allow"] != "yes" {
		t.Errorf("значение из properties должно остаться в примере: %v", params)
	}
}

func TestPreflightIntegerJSONNumber(t *testing.T) {
	if !isJSONInteger(json.Number("2")) || !isJSONInteger(json.Number("2.0")) || isJSONInteger(json.Number("1.5")) {
		t.Fatal("json.Number: целые (в том числе 2.0) — integer, 1.5 — нет")
	}
	if !isJSONNumber(json.Number("1.5")) || isJSONNumber("1.5") {
		t.Fatal("number принимает json.Number и не принимает строку")
	}
}
