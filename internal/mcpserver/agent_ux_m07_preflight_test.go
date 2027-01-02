package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// m07Upstream registers one tool with the given input schema and counts calls
// that actually reach it.
func m07Upstream(calls *int32, tool string, schema any) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: tool, InputSchema: schema},
			func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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

func m07Manager(t *testing.T, calls *int32, server, tool string, schema any) *mcp.ClientSession {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio(server)}}, "test", nil)
	upstream := m07Upstream(calls, tool, schema)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": server})
	return cs
}

func m07EnumSchema(prop string, allowed ...string) map[string]any {
	values := make([]any, len(allowed))
	for i, v := range allowed {
		values[i] = v
	}
	return objectSchema(map[string]any{
		prop: map[string]any{"type": "string", "enum": values},
	}, prop)
}

// M-07.1: a value outside a simple string enum is refused locally with a
// Russian list of allowed values; a valid value reaches the upstream once.
// The gitea/raven/designer schemas are synthetic fixtures mirroring the live
// examples in PLAN.md/GPT-SOL-REVIEW: the gitea enum matches the audit
// (`list_repo_labels|get_repo_label|list_org_labels`), while the raven and
// designer allowed lists are fixtures (their exact live schemas were not
// captured; `web` and `patterns` are the live invalid values from the audit).
func TestAgentUXM07EnumRefusedLocallyWithAllowedValues(t *testing.T) {
	fixtures := []struct {
		name    string
		server  string
		tool    string
		prop    string
		allowed []string
		bad     string
		good    string
	}{
		{"gitea label_read", "gitea", "label_read", "method",
			[]string{"list_repo_labels", "get_repo_label", "list_org_labels"}, "list", "list_repo_labels"},
		{"raven get_pattern", "raven", "get_pattern", "platform",
			[]string{"stripe", "linear", "github"}, "web", "stripe"},
		{"designer find_ui_materials", "designer", "find_ui_materials", "kind",
			[]string{"component", "layout", "typography"}, "patterns", "typography"},
	}
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			schema := m07EnumSchema(tc.prop, tc.allowed...)
			cs := m07Manager(t, &calls, tc.server, tc.tool, schema)

			bad := call(t, cs, "invoke_command", map[string]any{
				"server": tc.server, "command_name": tc.tool,
				"parameters": map[string]any{tc.prop: tc.bad},
			})
			if !bad.IsError {
				t.Fatalf("недопустимый enum обязан дать локальный отказ: %s", resultText(t, bad))
			}
			text := resultText(t, bad)
			want := fmt.Sprintf("значение параметра %q не входит в допустимые: %s",
				tc.prop, strings.Join(tc.allowed, ", "))
			if !strings.Contains(text, want) {
				t.Errorf("в отказе нет сообщения %q: %q", want, text)
			}
			if strings.Contains(text, "уйдут") || strings.Contains(text, "в апстрим") {
				t.Errorf("локальный отказ enum не должен обещать отправку в апстрим: %q", text)
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отказ enum дошёл до апстрима %d раз, want 0", n)
			}

			good := call(t, cs, "invoke_command", map[string]any{
				"server": tc.server, "command_name": tc.tool,
				"parameters": map[string]any{tc.prop: tc.good},
			})
			if good.IsError {
				t.Fatalf("допустимое значение %q не прошло: %s", tc.good, resultText(t, good))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("валидный вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
	}

	t.Run("sent enum value is omitted from refusal", func(t *testing.T) {
		schema := m07EnumSchema("method", "list_repo_labels", "get_repo_label", "list_org_labels")
		const secretLike = "s3cr3t-value"
		err := preflightError("gitea", "label_read", schema, []byte(`{"method":"`+secretLike+`"}`))
		if err == nil {
			t.Fatal("недопустимый enum обязан отклоняться")
		}
		text := err.Error()
		if strings.Contains(text, secretLike) {
			t.Errorf("отказ enum не должен отражать переданное значение: %q", text)
		}
		for _, want := range []string{
			`значение параметра "method" не входит в допустимые: list_repo_labels, get_repo_label, list_org_labels`,
			`"method":"<method>"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ enum не содержит %q: %q", want, text)
			}
		}
	})
}

// M-07.1: enum null semantics stay intact: enum with JSON null accepts null
// and still refuses a string outside the list.
func TestAgentUXM07EnumKeepsNullSemantics(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"x": map[string]any{"enum": []any{"a", nil}},
		},
		"required": []string{"x"},
	}
	if err := preflightError("alpha", "typed", schema, []byte(`{"x":null}`)); err != nil {
		t.Fatalf("enum с JSON null обязан принимать null: %v", err)
	}
	if err := preflightError("alpha", "typed", schema, []byte(`{"x":"a"}`)); err != nil {
		t.Fatalf("известное значение enum обязано проходить: %v", err)
	}
	err := preflightError("alpha", "typed", schema, []byte(`{"x":"b"}`))
	if err == nil {
		t.Fatal("значение вне enum обязано отклоняться")
	}
	for _, want := range []string{`значение параметра "x" не входит в допустимые: a`, "null"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("отказ enum не содержит %q: %q", want, err.Error())
		}
	}
	if strings.Contains(err.Error(), `"b"`) {
		t.Errorf("отказ enum не должен отражать переданное значение: %q", err.Error())
	}
}

// M-07.1/C: a property carrying const keeps its enum diagnostic off; const
// and null semantics stay with the existing checks and the upstream.
func TestAgentUXM07EnumSkipsConstProperty(t *testing.T) {
	stale := objectSchema(map[string]any{
		"kind": map[string]any{"type": "string", "const": "fixed", "enum": []any{"other"}},
	}, "kind")
	if err := preflightError("alpha", "typed", stale, []byte(`{"kind":"fixed"}`)); err != nil {
		t.Fatalf("enum-диагностика при const не должна применяться: %v", err)
	}
	both := objectSchema(map[string]any{
		"kind": map[string]any{"type": "string", "const": "fixed", "enum": []any{"fixed", "other"}},
	}, "kind")
	if err := preflightError("alpha", "typed", both, []byte(`{"kind":"other"}`)); err != nil {
		t.Fatalf("const+enum не должен отклоняться enum-проверкой: %v", err)
	}
	nullSchema := objectSchema(map[string]any{
		"x": map[string]any{"const": nil, "enum": []any{"a", nil}},
	}, "x")
	if err := preflightError("alpha", "typed", nullSchema, []byte(`{"x":null}`)); err != nil {
		t.Fatalf("const:null + enum с null обязан принимать null: %v", err)
	}
}

// M-07.2/A: schemas with declared properties and no additionalProperties
// ignore nothing silently anymore: an unknown key is refused locally with the
// known keys listed and a hint; additionalProperties:true and schema maps stay
// open. Conditional/reference schemas keep the old pass-through because the
// flat check cannot see keys declared by if/then/else, $defs/$ref and peers.
func TestAgentUXM07UnknownKeysInSchemaWithProperties(t *testing.T) {
	baseProps := map[string]any{
		"owner": map[string]any{"type": "string"},
		"repo":  map[string]any{"type": "string"},
		"path":  map[string]any{"type": "string"},
		"ref":   map[string]any{"type": "string"},
	}

	// Synthetic fixture mirroring the audit example gitea/get_file_contents
	// with an unknown filePath while path is declared (live schema not captured).
	t.Run("gitea get_file_contents filePath refused", func(t *testing.T) {
		var calls int32
		schema := objectSchema(baseProps)
		cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)

		bad := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"filePath": "README.md"},
		})
		if !bad.IsError {
			t.Fatalf("filePath при объявленных properties обязан вернуть isError: %s", resultText(t, bad))
		}
		text := resultText(t, bad)
		for _, want := range []string{
			"неизвестные для этой схемы ключи (не в properties): filePath",
			"additionalProperties не задан",
			"Известные ключи: owner, path, ref, repo",
			"Подсказка:",
			"отклонён локально",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if strings.Contains(text, "уйдут") || strings.Contains(text, "в апстрим") {
			t.Errorf("локальный отказ не должен обещать отправку в апстрим: %q", text)
		}
		ex := exampleCall(t, text)
		if _, ok := ex["filePath"]; ok {
			t.Errorf("неизвестный ключ попал в пример: %v", ex)
		}
		if n := atomic.LoadInt32(&calls); n != 0 {
			t.Fatalf("отказ с неизвестным ключом дошёл до апстрима %d раз, want 0", n)
		}

		ok := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"path": "README.md"},
		})
		if ok.IsError {
			t.Fatalf("валидный вызов с path не прошёл: %s", resultText(t, ok))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("валидный вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("additionalProperties true stays open", func(t *testing.T) {
		var calls int32
		schema := objectSchema(baseProps)
		schema["additionalProperties"] = true
		cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"path": "README.md", "filePath": "README.md"},
		})
		if res.IsError {
			t.Fatalf("additionalProperties:true обязан пропускать ключ: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("additionalProperties schema map stays open", func(t *testing.T) {
		var calls int32
		schema := objectSchema(baseProps)
		schema["additionalProperties"] = map[string]any{"type": "string"}
		cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"path": "README.md", "extra": "x"},
		})
		if res.IsError {
			t.Fatalf("additionalProperties-схема обязана пропускать ключ: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("patternProperties key stays declared", func(t *testing.T) {
		var calls int32
		schema := objectSchema(map[string]any{
			"path": map[string]any{"type": "string"},
		})
		schema["patternProperties"] = map[string]any{`^x-`: map[string]any{"type": "string"}}
		cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"path": "README.md", "x-trace": "1"},
		})
		if res.IsError {
			t.Fatalf("ключ по patternProperties не должен считаться неизвестным: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("case and separator typo still hinted", func(t *testing.T) {
		schema := objectSchema(map[string]any{"filePath": map[string]any{"type": "string"}})
		err := preflightError("gitea", "get_file_contents", schema, []byte(`{"file_path":"README.md"}`))
		if err == nil {
			t.Fatal("опечатка file_path при filePath обязана отклоняться")
		}
		for _, want := range []string{
			`неизвестный параметр "file_path": возможно, имелся в виду "filePath"`,
			"Известные ключи: filePath",
			"Подсказка:",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("отказ опечатки не содержит %q: %q", want, err.Error())
			}
		}
	})

	t.Run("absent properties without properties stays open", func(t *testing.T) {
		if err := preflightError("alpha", "typed", map[string]any{"type": "object"}, []byte(`{"junk":1}`)); err != nil {
			t.Fatalf("схема без properties не должна отклонять ключ: %v", err)
		}
	})

	t.Run("flat schema still refuses unknown key", func(t *testing.T) {
		schema := objectSchema(map[string]any{"mode": map[string]any{"type": "string"}})
		if err := preflightError("alpha", "typed", schema, []byte(`{"mode":"file","path":"x"}`)); err == nil {
			t.Fatal("плоская схема обязана отклонять неизвестный ключ")
		}
	})
}

// M-07.1/A: conditional and $ref schemas declare keys the flat preflight
// cannot resolve, so absent additionalProperties must not trigger the strict
// unknown-key refusal there.
func TestAgentUXM07ConditionalAndRefSchemasStayOpen(t *testing.T) {
	t.Run("if then branch key reaches upstream", func(t *testing.T) {
		var calls int32
		schema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mode": map[string]any{"type": "string"},
			},
			"if": map[string]any{
				"properties": map[string]any{"mode": map[string]any{"const": "file"}},
			},
			"then": map[string]any{
				"properties": map[string]any{"path": map[string]any{"type": "string"}},
			},
		}
		cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "gitea", "command_name": "get_file_contents",
			"parameters": map[string]any{"mode": "file", "path": "x"},
		})
		if res.IsError {
			t.Fatalf("ключ из then-ветки не должен отклоняться: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("defs ref schema stays open", func(t *testing.T) {
		schema := map[string]any{
			"type":       "object",
			"$defs":      map[string]any{"file": map[string]any{"type": "object"}},
			"$ref":       "#/$defs/file",
			"properties": map[string]any{"mode": map[string]any{"type": "string"}},
		}
		if err := preflightError("gitea", "get_file_contents", schema, []byte(`{"mode":"file","path":"x"}`)); err != nil {
			t.Fatalf("схема с $defs/$ref не должна отклонять ключ: %v", err)
		}
	})

	t.Run("nested property construct keeps unknown open", func(t *testing.T) {
		schema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mode": map[string]any{
					"type": "string",
					"if":   map[string]any{"const": "file"},
					"then": map[string]any{"const": "file"},
				},
			},
		}
		if err := preflightError("gitea", "get_file_contents", schema, []byte(`{"mode":"file","path":"x"}`)); err != nil {
			t.Fatalf("вложенная конструкция в properties не должна включать строгий отказ: %v", err)
		}
	})
}

// M-07 public descriptions must match the new preflight: simple string enums
// are validated locally (allowed values listed, sent value never echoed),
// unknown keys are refused for additionalProperties false/absent on flat
// schemas (with conditional/$ref/dependent exceptions), and no text promises
// that unknown keys are forwarded upstream as is.
func TestAgentUXM07InvokeDescriptionsReflectPreflight(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	descs := map[string]string{}
	for _, tool := range res.Tools {
		descs[tool.Name] = tool.Description
	}
	invoke := descs["invoke_command"]
	if invoke == "" {
		t.Fatal("invoke_command description missing")
	}
	for _, bad := range []string{
		"уйдут как есть", "уйдут в апстрим", "in upstream as is",
		"forwards as is", "true/absent forwards", "forwards",
		"property-level anyOf/oneOf/allOf/enum/const/$ref skip type check",
	} {
		if strings.Contains(invoke, bad) {
			t.Errorf("invoke_command description still carries stale claim %q", bad)
		}
	}
	for _, want := range []string{
		"simple string enums", "allowed values", "without echoing input",
		"refused locally", "additionalProperties:false always", "absent only on flat schemas",
		"if/then/else", "$defs/definitions/$ref", "dependentSchemas/dependencies",
		"unevaluated*", "additionalProperties:true", "patternProperties",
		"known keys", "rejected locally", "hint",
	} {
		if !strings.Contains(invoke, want) {
			t.Errorf("invoke_command description missing %q", want)
		}
	}
	many := descs["invoke_many"]
	if many == "" {
		t.Fatal("invoke_many description missing")
	}
	for _, want := range []string{"preflight", "enum", "unknown params"} {
		if !strings.Contains(many, want) {
			t.Errorf("invoke_many description missing %q", want)
		}
	}
	for _, bad := range []string{"уйдут как есть", "уйдут в апстрим", "in upstream as is", "forwards as is"} {
		if strings.Contains(many, bad) {
			t.Errorf("invoke_many description still carries stale claim %q", bad)
		}
	}
}

// M-07.3/D: a local refusal in invoke_many caused by missing required, a typo
// and an extra key must not claim the keys will reach the upstream; it lists
// known keys, rejects locally and never calls the upstream. The same holds
// with additionalProperties:true, where the refusal is due to missing/typo,
// not to the unknown-key policy.
func TestAgentUXM07InvokeManyRefusalDoesNotPromiseUpstream(t *testing.T) {
	for _, tc := range []struct {
		name       string
		additional any
	}{
		{"absent additionalProperties", nil},
		{"additionalProperties true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			schema := objectSchema(map[string]any{
				"filePath": map[string]any{"type": "string"},
				"query":    map[string]any{"type": "string"},
			}, "filePath")
			if tc.additional != nil {
				schema["additionalProperties"] = tc.additional
			}
			cs := m07Manager(t, &calls, "gitea", "get_file_contents", schema)

			res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
				map[string]any{
					"server": "gitea", "command_name": "get_file_contents",
					"parameters": map[string]any{"file_path": "README.md", "bogus": 1},
				},
			}})
			if !res.IsError {
				t.Fatalf("полностью отклонённый invoke_many обязан быть ошибкой: %s", resultText(t, res))
			}
			out := manyAnswers(t, res)
			if len(out) != 1 || out[0].OK {
				t.Fatalf("ожидался один отказ элемента, got %+v", out)
			}
			text := out[0].Error
			want := []string{
				"параметры неполные",
				"filePath",
				"неизвестные для этой схемы ключи (не в properties): bogus, file_path",
				`неизвестный параметр "file_path": возможно, имелся в виду "filePath"`,
				"Известные ключи: filePath, query",
				"отклонён локально",
			}
			if tc.additional == true {
				want = append(want, "additionalProperties: true")
			} else {
				want = append(want, "additionalProperties не задан")
			}
			for _, w := range want {
				if !strings.Contains(text, w) {
					t.Errorf("ошибка элемента не содержит %q: %q", w, text)
				}
			}
			for _, bad := range []string{"уйдут как есть", "уйдут в апстрим", "уйдут", "в апстрим"} {
				if strings.Contains(text, bad) {
					t.Errorf("ошибка локального отказа не должна содержать %q: %q", bad, text)
				}
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("отклонённый вызов дошёл до апстрима %d раз, want 0", n)
			}
		})
	}
}

// M-07/search sync: the public search_tools description must list the actual
// fixed RU wordform categories from ruQuerySynonyms, name the missing
// imperative, and not promise translation or keep the old short intent list.
func TestAgentUXM07SearchToolsDescriptionWordformTable(t *testing.T) {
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
		t.Fatal("search_tools description missing")
	}
	for _, want := range []string{
		"Fixed RU word-form table",
		"find/search", "log/logs", "deploy", "symbol",
		"definition/declaration", "callers/references", "unused/dead/unreferenced",
		`imperative "find" absent`, "0.4", "no translation",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("search_tools description missing %q", want)
		}
	}
	for _, bad := range []string{
		"intent concepts:", "intent concepts: symbol/definition/callers/references/unused",
		"translator", "universal translator",
	} {
		if strings.Contains(desc, bad) {
			t.Errorf("search_tools description still carries stale %q", bad)
		}
	}
}
