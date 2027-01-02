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
		{"boolean false", map[string]any{"flag": false}, true, "", ""},
		{"boolean строкой", map[string]any{"flag": "true"}, false, "flag", "boolean"},
		{"boolean строкой false", map[string]any{"flag": "false"}, false, "flag", "boolean"},
		{"array срезом", map[string]any{"tags": []any{"a", "b"}}, true, "", ""},
		{"array пустой", map[string]any{"tags": []any{}}, true, "", ""},
		{"array строкой", map[string]any{"tags": "x"}, false, "tags", "array"},
		{"array объектом", map[string]any{"tags": map[string]any{"a": 1}}, false, "tags", "array"},
		{"object объектом", map[string]any{"meta": map[string]any{"k": 1}}, true, "", ""},
		{"object массивом", map[string]any{"meta": []any{1}}, false, "meta", "object"},
		{"object строкой", map[string]any{"meta": "x"}, false, "meta", "object"},
		{"number 1.5", map[string]any{"ratio": 1.5}, true, "", ""},
		{"number 2", map[string]any{"ratio": 2}, true, "", ""},
		{"number строкой", map[string]any{"ratio": "1.5"}, false, "ratio", "number"},
		{"string числом", map[string]any{"breakpoints": 5}, false, "breakpoints", "string"},
		{"string булевым", map[string]any{"breakpoints": true}, false, "breakpoints", "string"},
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
		"ref":  map[string]any{"$ref": "#/$defs/x", "type": "string"},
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
			"ref": 5, "May": 5, "free": 5, "nil": nil,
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
// the additionalProperties verdict and known keys in the text.
func TestPreflightExampleFiltersUnknownKeys(t *testing.T) {
	const unknownLine = "неизвестные для этой схемы ключи (не в properties): filePath, name_path, symbol, task"
	const knownLine = "Известные ключи: libraryName, query"
	cases := []struct {
		name       string
		additional any
		want       []string
		notWant    []string
	}{
		{"additionalProperties false", false,
			[]string{unknownLine, "additionalProperties: false", knownLine, "Вызов отклонён локально"},
			[]string{"уйдут", "в апстрим", "не объявляет"}},
		{"additionalProperties true", true,
			[]string{unknownLine, "additionalProperties: true", knownLine, "Вызов отклонён локально"},
			[]string{"уйдут", "в апстрим"}},
		{"additionalProperties не задано", nil,
			[]string{unknownLine, "additionalProperties не задан", knownLine, "Вызов отклонён локально"},
			[]string{"уйдут", "в апстрим"}},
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

// A schema without properties keeps sent values of required keys and
// placeholders for the missing ones; only keys outside required are unknown.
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
	if len(params) != 2 || params["needed"] != "x" || params["other"] != "<other>" {
		t.Fatalf("в примере значения required и заглушки отсутствующих, got %v", params)
	}
	if _, ok := params["junk"]; ok {
		t.Fatal("посторонний ключ попал в пример без properties")
	}
	const unknownLine = "неизвестные для этой схемы ключи (не в properties): junk"
	if !strings.Contains(text, unknownLine) {
		t.Errorf("в неизвестные должен попасть только junk: %q", text)
	}
	if strings.Contains(text, "needed, junk") || strings.Contains(text, "junk, needed") {
		t.Errorf("required-ключ не должен считаться неизвестным: %q", text)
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
	for _, want := range []string{"неверный тип параметров", `"allow"`, "boolean", "extra", "Известные ключи: allow", "Вызов отклонён локально"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("отказ не содержит %q: %q", want, err.Error())
		}
	}
	for _, bad := range []string{"уйдут", "в апстрим"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("локальный отказ не должен содержать %q: %q", bad, err.Error())
		}
	}
	if strings.Contains(err.Error(), "параметры неполные") {
		t.Errorf("типовая ошибка не должна говорить о неполных параметрах: %q", err.Error())
	}
	params := exampleCall(t, err.Error())
	if _, ok := params["extra"]; ok {
		t.Errorf("посторонний ключ попал в пример: %v", params)
	}
	if params["allow"] != "<allow>" {
		t.Errorf("ошибочное значение должно замениться заглушкой: %v", params)
	}
	if len(params) != 1 {
		t.Errorf("в примере должна остаться только заглушка allow: %v", params)
	}
}

// A required field sent as JSON null is present when its property schema
// accepts null; without that it still counts as missing.
func TestPreflightRequiredNullableNull(t *testing.T) {
	for _, tc := range []struct {
		name string
		prop map[string]any
	}{
		{"type string|null", map[string]any{"type": []any{"string", "null"}}},
		{"nullable true", map[string]any{"nullable": true}},
		{"anyOf string|null", map[string]any{"anyOf": []any{
			map[string]any{"type": "string"},
			map[string]any{"type": "null"},
		}}},
		{"enum с JSON null", map[string]any{"enum": []any{"a", nil}}},
		{"type null", map[string]any{"type": "null"}},
		{"oneOf null", map[string]any{"oneOf": []any{map[string]any{"type": "null"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, objectSchema(map[string]any{"x": tc.prop}, "x"))
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": map[string]any{"x": nil},
			})
			if res.IsError {
				t.Fatalf("nullable required null не должен отклоняться: %s", resultText(t, res))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
	}

	for _, tc := range []struct {
		name string
		prop map[string]any
	}{
		{"type string", map[string]any{"type": "string"}},
		{"enum без null", map[string]any{"enum": []any{"a"}}},
		{"enum со строкой null", map[string]any{"enum": []any{"a", "null"}}},
	} {
		t.Run("отказ: "+tc.name, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, objectSchema(map[string]any{"x": tc.prop}, "x"))
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": map[string]any{"x": nil},
			})
			if !res.IsError {
				t.Fatal("null в обязательном не-nullable поле обязан быть отказом")
			}
			text := resultText(t, res)
			if !strings.Contains(text, "параметры неполные") || !strings.Contains(text, "x") {
				t.Fatalf("отказ должен назвать неполные параметры: %q", text)
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ дошёл до апстрима %d раз", n)
			}
		})
	}

	raw := json.RawMessage(`{"type":"object","properties":{"x":{"enum":["a",null]}},"required":["x"]}`)
	if err := preflightError("alpha", "typed", raw, json.RawMessage(`{"x":null}`)); err != nil {
		t.Fatalf("сырая JSON-схема с enum и JSON null: %v", err)
	}
}

// Values that failed the type check become placeholders in the example; valid
// values and the hint about the wrong type stay.
func TestPreflightTypeErrorExampleUsesPlaceholder(t *testing.T) {
	schema := objectSchema(map[string]any{
		"query":       map[string]any{"type": "string"},
		"breakpoints": map[string]any{"type": "string"},
		"count":       map[string]any{"type": "integer"},
	}, "query")
	var calls int32
	cs := preflightManager(t, &calls, schema)
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{
			"query": "mcp", "breakpoints": []any{"a"}, "count": 1.5,
		},
	})
	if !res.IsError {
		t.Fatal("неверные типы обязаны вернуть isError")
	}
	text := resultText(t, res)
	for _, want := range []string{
		"неверный тип параметров", `"breakpoints"`, `"count"`, "integer", "JSON.stringify",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("отказ не содержит %q: %q", want, text)
		}
	}
	if strings.Contains(text, "параметры неполные") {
		t.Errorf("типовая ошибка не должна говорить о неполных параметрах: %q", text)
	}
	params := exampleCall(t, text)
	if params["query"] != "mcp" {
		t.Errorf("валидное значение должно остаться в примере: %v", params)
	}
	if params["breakpoints"] != "<breakpoints>" || params["count"] != "<count>" {
		t.Errorf("ошибочные значения должны стать заглушками: %v", params)
	}
	if len(params) != 3 {
		t.Errorf("в примере только properties, got %v", params)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до апстрима %d раз", n)
	}
}

// An extra key alone passes with additionalProperties:true; with declared
// properties and no additionalProperties it is refused locally before the
// upstream.
func TestPreflightExtraKeyAlonePasses(t *testing.T) {
	t.Run("additionalProperties true", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, typedSchema(true))
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"breakpoints": "[]", "extra": 1},
		})
		if res.IsError {
			t.Fatalf("лишний ключ при additionalProperties:true не должен отклоняться: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("additionalProperties не задано", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, typedSchema(nil))
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"breakpoints": "[]", "extra": 1},
		})
		if !res.IsError {
			t.Fatalf("лишний ключ в схеме с properties обязан отклоняться локально: %s", resultText(t, res))
		}
		text := resultText(t, res)
		for _, want := range []string{
			"неизвестные для этой схемы ключи (не в properties): extra",
			"Известные ключи: breakpoints, count, flag, meta, ratio, tags",
			"Вызов отклонён локально",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if n := atomic.LoadInt32(&calls); n != 0 {
			t.Fatalf("отказ дошёл до апстрима %d раз", n)
		}
	})
}

// The unknown-keys line carries the additionalProperties verdict, the known
// keys and the local-refusal outcome.
func TestPreflightAdditionalPropertiesVerdicts(t *testing.T) {
	const unknownLine = "неизвестные для этой схемы ключи (не в properties): extra"
	const knownLine = "Известные ключи: breakpoints, count, flag, meta, ratio, tags"
	const suffix = knownLine + ". Вызов отклонён локально. Подсказка: проверьте имя параметра по списку известных ключей"
	for _, tc := range []struct {
		name       string
		additional any
		wantSuffix string
		notWant    []string
	}{
		{"false", false,
			unknownLine + ". additionalProperties: false. " + suffix,
			[]string{"не объявляет", "additionalProperties: true", "уйдут", "в апстрим"}},
		{"true", true,
			unknownLine + ". additionalProperties: true. " + suffix,
			[]string{"additionalProperties: false", "уйдут", "в апстрим"}},
		{"не задано", nil,
			unknownLine + ". additionalProperties не задан. " + suffix,
			[]string{"additionalProperties: true", "additionalProperties: false", "уйдут", "в апстрим"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, typedSchema(tc.additional))
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": map[string]any{"extra": 1},
			})
			if !res.IsError {
				t.Fatal("пропущенный обязательный параметр обязан вернуть isError")
			}
			text := resultText(t, res)
			if !strings.HasSuffix(text, tc.wantSuffix) {
				t.Errorf("строка неизвестных ключей неверна: %q, want суффикс %q", text, tc.wantSuffix)
			}
			if tc.additional == true && strings.Count(text, "Вызов отклонён локально") != 1 {
				t.Errorf("строка локального отказа напечатана лишний раз: %q", text)
			}
			for _, bad := range tc.notWant {
				if strings.Contains(text, bad) {
					t.Errorf("отказ не должен содержать %q: %q", bad, text)
				}
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ дошёл до апстрима %d раз", n)
			}
		})
	}
}

// Integer parameters arrive through json.Unmarshal as float64: whole values
// pass, fractional ones are refused with the documented wording.
func TestPreflightIntegerJSONInput(t *testing.T) {
	schema := objectSchema(map[string]any{"count": map[string]any{"type": "integer"}}, "count")
	for _, raw := range []string{`{"count":1.0}`, `{"count":1e3}`, `{"count":0}`, `{"count":-2}`} {
		t.Run("pass "+raw, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": json.RawMessage(raw),
			})
			if res.IsError {
				t.Fatalf("целое число должно пройти: %s", resultText(t, res))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
	}
	for _, raw := range []string{`{"count":1.5}`, `{"count":-0.25}`} {
		t.Run("fail "+raw, func(t *testing.T) {
			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": json.RawMessage(raw),
			})
			if !res.IsError {
				t.Fatal("дробное число в integer обязано вернуть isError")
			}
			text := resultText(t, res)
			for _, want := range []string{"неверный тип параметров", `"count"`, "integer", "число с дробной частью"} {
				if !strings.Contains(text, want) {
					t.Errorf("отказ не содержит %q: %q", want, text)
				}
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ дошёл до апстрима %d раз", n)
			}
		})
	}
}

// Top-level anyOf/oneOf/allOf skip the flat required list: a call matching one
// branch (or all allOf branches) passes without a false refusal.
func TestPreflightTopLevelAlternatives(t *testing.T) {
	props := map[string]any{
		"a": map[string]any{"type": "string"},
		"b": map[string]any{"type": "string"},
	}
	need := func(key string) map[string]any { return map[string]any{"required": []string{key}} }
	for _, tc := range []struct {
		name   string
		alt    string
		branch []any
		params map[string]any
	}{
		{"anyOf одна ветка", "anyOf", []any{need("a"), need("b")}, map[string]any{"a": "x"}},
		{"oneOf одна ветка", "oneOf", []any{need("a"), need("b")}, map[string]any{"b": "y"}},
		{"allOf все ветки", "allOf", []any{need("a"), need("b")}, map[string]any{"a": "x", "b": "y"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]any{"type": "object", "properties": props, tc.alt: tc.branch}
			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed", "parameters": tc.params,
			})
			if res.IsError {
				t.Fatalf("альтернативная схема не должна давать ложный отказ: %s", resultText(t, res))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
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

// Top-level required is skipped with anyOf/oneOf/allOf on the schema, one key
// at a time: a flat required list means nothing next to alternatives.
func TestPreflightTopLevelRequiredSkippedWithAlternatives(t *testing.T) {
	props := map[string]any{
		"a": map[string]any{"type": "string"},
		"b": map[string]any{"type": "string"},
	}
	need := func(key string) map[string]any { return map[string]any{"required": []string{key}} }
	for _, tc := range []struct {
		name   string
		alt    string
		branch []any
	}{
		{"anyOf", "anyOf", []any{need("a"), need("b")}},
		{"oneOf", "oneOf", []any{need("a"), need("b")}},
		{"allOf", "allOf", []any{map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]any{
				"type":       "object",
				"required":   []string{"b"},
				"properties": props,
				tc.alt:       tc.branch,
			}
			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed", "parameters": map[string]any{"a": "x"},
			})
			if res.IsError {
				t.Fatalf("верхний required при %s не должен давать отказ: %s", tc.alt, resultText(t, res))
			}
			if text := resultText(t, res); strings.Contains(text, "параметры неполные") {
				t.Fatalf("текст не должен говорить о неполных параметрах: %q", text)
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
	}
}

// Only top-level properties are type-checked: a nested value inside an object
// parameter is the upstream's business.
func TestPreflightNestedFieldsNotChecked(t *testing.T) {
	schema := objectSchema(map[string]any{
		"cfg": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"nested": map[string]any{"type": "string"},
			},
		},
	})
	var calls int32
	cs := preflightManager(t, &calls, schema)
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"cfg": map[string]any{"nested": 5}},
	})
	if res.IsError {
		t.Fatalf("вложенное поле не должно проверяться: %s", resultText(t, res))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
	}
}
