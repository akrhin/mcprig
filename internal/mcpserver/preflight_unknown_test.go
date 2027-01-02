package mcpserver

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func preflightUnknownRefuse(t *testing.T, schema any, params string) string {
	t.Helper()
	err := preflightError("alpha", "typed", schema, json.RawMessage(params))
	if err == nil {
		t.Fatalf("preflightError должен был отклонить параметры %s", params)
	}
	return err.Error()
}

func preflightUnknownPass(t *testing.T, schema any, params string) {
	t.Helper()
	if err := preflightError("alpha", "typed", schema, json.RawMessage(params)); err != nil {
		t.Fatalf("preflightError не должен был отклонять параметры %s: %v", params, err)
	}
}

func unknownTestSchema(additional any, props map[string]any, required ...string) map[string]any {
	s := objectSchema(props, required...)
	if additional != nil {
		s["additionalProperties"] = additional
	}
	return s
}

// F-04: unknown keys alone are refused when additionalProperties:false, even
// with empty or absent properties; open schemas keep their pass-through.
func TestPreflightUnknownAdditionalPropertiesFalse(t *testing.T) {
	props := map[string]any{"file": map[string]any{"type": "string"}}

	t.Run("unknown-only false", func(t *testing.T) {
		s := unknownTestSchema(false, props, "file")
		text := preflightUnknownRefuse(t, s, `{"file":"a.go","bogus":1}`)
		if strings.HasPrefix(text, ".") {
			t.Fatalf("отказ не должен начинаться с ведущей точки: %q", text)
		}
		const reason = "неизвестные параметры (схема запрещает additionalProperties)"
		if !strings.Contains(text, reason) {
			t.Errorf("в отказе нет содержательной причины %q: %q", reason, text)
		}
		if i, j := strings.Index(text, reason), strings.Index(text, "Вызов: "); i < 0 || j < 0 || i >= j {
			t.Errorf("причина должна идти до примера Вызов: %q", text)
		}
		const unknownLine = "неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties: false. Известные ключи: file. Вызов отклонён локально. Подсказка: проверьте имя параметра по списку известных ключей"
		if !strings.HasSuffix(text, unknownLine) {
			t.Errorf("отказ не оканчивается строкой неизвестных ключей %q: %q", unknownLine, text)
		}
		ex := exampleCall(t, text)
		if len(ex) != 1 || ex["file"] != "a.go" {
			t.Fatalf("пример должен содержать только file с переданным значением: %v", ex)
		}
		if _, ok := ex["bogus"]; ok {
			t.Fatalf("неизвестный ключ попал в пример: %v", ex)
		}
	})

	t.Run("true passes unknown and absent with properties refuses", func(t *testing.T) {
		open := unknownTestSchema(true, props, "file")
		preflightUnknownPass(t, open, `{"file":"a.go","bogusParam":1,"configPath":"/x"}`)
		absent := unknownTestSchema(nil, props, "file")
		text := preflightUnknownRefuse(t, absent, `{"file":"a.go","bogusParam":1,"configPath":"/x"}`)
		for _, want := range []string{
			"неизвестные параметры: схема перечисляет только properties",
			"неизвестные для этой схемы ключи (не в properties): bogusParam, configPath",
			"Известные ключи: file",
			"Вызов отклонён локально",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ открытой схемы с properties не содержит %q: %q", want, text)
			}
		}
	})

	t.Run("empty properties false refuses any key", func(t *testing.T) {
		s := map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
		text := preflightUnknownRefuse(t, s, `{"anything":1}`)
		for _, want := range []string{
			"неизвестные параметры (схема запрещает additionalProperties)",
			"неизвестные для этой схемы ключи (не в properties): anything. additionalProperties: false",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if ex := exampleCall(t, text); len(ex) != 0 {
			t.Errorf("в примере пустой схемы не должно быть параметров: %v", ex)
		}
	})

	t.Run("absent properties false refuses unknown", func(t *testing.T) {
		s := map[string]any{"type": "object", "additionalProperties": false}
		text := preflightUnknownRefuse(t, s, `{"junk":1}`)
		if !strings.Contains(text, "неизвестные для этой схемы ключи (не в properties): junk") {
			t.Errorf("неизвестный ключ не назван: %q", text)
		}
		if ex := exampleCall(t, text); len(ex) != 0 {
			t.Errorf("в примере без properties не должно быть параметров: %v", ex)
		}
	})

	t.Run("absent properties false empty params pass", func(t *testing.T) {
		s := map[string]any{"type": "object", "additionalProperties": false}
		preflightUnknownPass(t, s, `{}`)
	})

	t.Run("absent and empty properties open pass", func(t *testing.T) {
		preflightUnknownPass(t, map[string]any{"type": "object"}, `{"junk":1}`)
		preflightUnknownPass(t, map[string]any{"type": "object", "properties": map[string]any{}}, `{"junk":1}`)
	})

	t.Run("nullable required does not count as missing", func(t *testing.T) {
		s := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"x": map[string]any{"type": []any{"string", "null"}},
			},
			"required":             []string{"x"},
			"additionalProperties": false,
		}
		text := preflightUnknownRefuse(t, s, `{"x":null,"junk":1}`)
		if strings.Contains(text, "параметры неполные") {
			t.Errorf("nullable required не должен считаться отсутствующим: %q", text)
		}
		const unknownLine = "неизвестные для этой схемы ключи (не в properties): junk"
		if !strings.Contains(text, unknownLine) {
			t.Errorf("в неизвестные должен попасть только junk: %q", text)
		}
		if strings.Contains(text, "x, junk") || strings.Contains(text, "junk, x") {
			t.Errorf("required-ключ x не должен считаться неизвестным: %q", text)
		}
	})

	t.Run("raw JSON schema false refuses unknown-only", func(t *testing.T) {
		raw := json.RawMessage(`{"type":"object","properties":{"file":{"type":"string"}},"required":["file"],"additionalProperties":false}`)
		text := preflightUnknownRefuse(t, raw, `{"file":"a","bogus":1}`)
		if !strings.Contains(text, "additionalProperties: false") || !strings.Contains(text, "bogus") {
			t.Errorf("отказ по сырой JSON-схеме не содержит сути: %q", text)
		}
	})

	for _, tc := range []struct {
		name       string
		additional any
	}{
		{"false", false},
		{"true", true},
		{"absent", nil},
	} {
		t.Run("missing and unknown together "+tc.name, func(t *testing.T) {
			s := unknownTestSchema(tc.additional, props, "file")
			text := preflightUnknownRefuse(t, s, `{"bogus":1}`)
			for _, want := range []string{
				"параметры неполные",
				"неизвестные для этой схемы ключи (не в properties): bogus",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("отказ не содержит %q: %q", want, text)
				}
			}
			ex := exampleCall(t, text)
			if ex["file"] != "<file>" {
				t.Errorf("в примере должен быть плейсхолдер обязательного file: %v", ex)
			}
			if _, ok := ex["bogus"]; ok {
				t.Errorf("неизвестный ключ попал в пример: %v", ex)
			}
		})
	}

	t.Run("type issue and unknown together", func(t *testing.T) {
		s := unknownTestSchema(false, props)
		text := preflightUnknownRefuse(t, s, `{"file":[1],"bogus":true}`)
		for _, want := range []string{
			"неверный тип параметров",
			"неизвестные для этой схемы ключи (не в properties): bogus",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if strings.Contains(text, "параметры неполные") {
			t.Errorf("без required не должно быть неполных параметров: %q", text)
		}
	})

	t.Run("missing type and unknown together", func(t *testing.T) {
		s := unknownTestSchema(false, map[string]any{
			"file": map[string]any{"type": "string"},
			"req2": map[string]any{"type": "string"},
		}, "file", "req2")
		text := preflightUnknownRefuse(t, s, `{"file":[1],"bogus":1}`)
		for _, want := range []string{
			"параметры неполные",
			"нет обязательных req2",
			"неверный тип параметров",
			`параметр "file"`,
			"неизвестные для этой схемы ключи (не в properties): bogus",
			". Вызов: ",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if strings.HasPrefix(text, ".") || strings.Contains(text, ". . Вызов") || strings.Contains(text, ": . Вызов") {
			t.Errorf("перед «. Вызов:» не должно быть ведущей или двойной точки: %q", text)
		}
		ex := exampleCall(t, text)
		if ex["file"] != "<file>" {
			t.Errorf("в примере file должен быть плейсхолдером <file>: %v", ex)
		}
		if _, ok := ex["req2"]; !ok {
			t.Errorf("в примере должен быть плейсхолдер обязательного req2: %v", ex)
		}
		if _, ok := ex["bogus"]; ok {
			t.Errorf("неизвестный ключ попал в пример: %v", ex)
		}
	})
}

// hasTopLevelAlternatives: a branch of anyOf/oneOf/allOf may declare a sent
// key, so unknown-key and typo checks are skipped like the flat required list.
func TestPreflightTopLevelAlternativesSkipUnknownAndTypos(t *testing.T) {
	need := func(key string) map[string]any {
		return map[string]any{
			"properties": map[string]any{key: map[string]any{"type": "string"}},
			"required":   []string{key},
		}
	}
	// One alternative keyword at a time: dropping any of the three from
	// hasTopLevelAlternatives must fail its own subtest.
	for _, alt := range []string{"anyOf", "oneOf", "allOf"} {
		t.Run(alt, func(t *testing.T) {
			schema := map[string]any{
				"type":                 "object",
				alt:                    []any{need("a")},
				"additionalProperties": false,
			}
			preflightUnknownPass(t, schema, `{"a":"x"}`)
			var calls int32
			cs := preflightManager(t, &calls, schema)
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": "typed",
				"parameters": map[string]any{"a": "x"},
			})
			if res.IsError {
				t.Fatalf("%s с additionalProperties:false не должен отклонять ключ ветки: %s", alt, resultText(t, res))
			}
			if n := atomic.LoadInt32(&calls); n != 1 {
				t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
			}
		})
	}

	t.Run("partial properties with anyOf branch key", func(t *testing.T) {
		schema := map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"a": map[string]any{"type": "string"}},
			"anyOf":                []any{need("b")},
			"additionalProperties": false,
		}
		preflightUnknownPass(t, schema, `{"a":"ok","b":"from-branch","b_extra":"x"}`)
		var calls int32
		cs := preflightEchoManager(t, &calls, schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"a": "ok", "b": "from-branch", "b_extra": "x"},
		})
		if res.IsError {
			t.Fatalf("ключ anyOf-ветки при верхнеуровневых properties не должен отклоняться: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(resultText(t, res)), &got); err != nil {
			t.Fatalf("апстрим не вернул параметры (%q): %v", resultText(t, res), err)
		}
		want := map[string]any{"a": "ok", "b": "from-branch", "b_extra": "x"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("апстрим получил %v, want %v", got, want)
		}
	})

	t.Run("typo of top-level property skipped under anyOf", func(t *testing.T) {
		schema := map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"config": map[string]any{"type": "string"}},
			"anyOf":                []any{need("a")},
			"additionalProperties": false,
		}
		preflightUnknownPass(t, schema, `{"config":"c","a":"x","Config":"typo"}`)
		var calls int32
		cs := preflightManager(t, &calls, schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"config": "c", "a": "x", "Config": "typo"},
		})
		if res.IsError {
			t.Fatalf("опечатка регистра при anyOf не должна отклоняться: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("type check stays and unknown line is suppressed", func(t *testing.T) {
		schema := map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"a": map[string]any{"type": "string"}},
			"anyOf":                []any{need("b")},
			"additionalProperties": false,
		}
		text := preflightUnknownRefuse(t, schema, `{"a":[1],"b":"x","bogus":1}`)
		if !strings.Contains(text, "неверный тип параметров") {
			t.Errorf("проверка типа верхнеуровневого свойства должна остаться: %q", text)
		}
		if strings.Contains(text, "неизвестные для этой схемы ключи") {
			t.Errorf("строка неизвестных ключей не должна печататься при anyOf: %q", text)
		}
		ex := exampleCall(t, text)
		if len(ex) != 1 || ex["a"] != "<a>" {
			t.Errorf("в примере должен быть только плейсхолдер a: %v", ex)
		}
		if _, ok := ex["bogus"]; ok {
			t.Errorf("неизвестный ключ попал в пример: %v", ex)
		}
	})

	t.Run("non-ascii key is not a case typo", func(t *testing.T) {
		schema := unknownTestSchema(true, map[string]any{"k": map[string]any{"type": "string"}})
		kelvin := string(rune(0x212A))
		preflightUnknownPass(t, schema, `{"`+kelvin+`":"x"}`)
		var calls int32
		cs := preflightManager(t, &calls, schema)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{kelvin: "x"},
		})
		if res.IsError {
			t.Fatalf("не-ASCII ключ не должен считаться опечаткой регистра: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})
}

// preflightEchoManager answers with the arguments it received, so a test can
// check that pass-through leaves the sent values unchanged.
func preflightEchoManager(t *testing.T, calls *int32, schema any) *mcp.ClientSession {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = liveUpstream("downstream", func(s *mcp.Server) {
		s.AddTool(&mcp.Tool{Name: "typed", InputSchema: schema},
			func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				atomic.AddInt32(calls, 1)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(req.Params.Arguments)}}}, nil
			})
	})
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	return cs
}

// q-f04 option A: exact case/_/- typos of declared properties are refused in
// open schemas with the right name and a placeholder, while unrelated extra
// keys and ambiguous matches keep their pass-through.
func TestPreflightUnknownTypoNormalization(t *testing.T) {
	props := map[string]any{
		"projectPath":       map[string]any{"type": "string"},
		"name_path_pattern": map[string]any{"type": "string"},
		"config":            map[string]any{"type": "string"},
		"file":              map[string]any{"type": "string"},
	}

	for _, tc := range []struct {
		name   string
		params string
		from   string
		to     string
	}{
		{"underscore", `{"project_path":"WRONG-VALUE"}`, "project_path", "projectPath"},
		{"case", `{"ProjectPath":"WRONG-VALUE"}`, "ProjectPath", "projectPath"},
		{"dash", `{"project-path":"WRONG-VALUE"}`, "project-path", "projectPath"},
	} {
		t.Run(tc.name+" typo refused", func(t *testing.T) {
			s := unknownTestSchema(nil, props)
			text := preflightUnknownRefuse(t, s, tc.params)
			if strings.HasPrefix(text, ".") {
				t.Fatalf("отказ не должен начинаться с ведущей точки: %q", text)
			}
			wantHint := `неизвестный параметр "` + tc.from + `": возможно, имелся в виду "` +
				tc.to + `" (отличается только регистром или знаками _/-)`
			if !strings.Contains(text, wantHint) {
				t.Errorf("отказ не содержит подсказку %q: %q", wantHint, text)
			}
			if strings.Contains(text, "WRONG-VALUE") {
				t.Errorf("значение с неверного ключа не должно попадать в отказ: %q", text)
			}
			wantUnknown := "неизвестные для этой схемы ключи (не в properties): " + tc.from
			if !strings.Contains(text, wantUnknown) {
				t.Errorf("отказ не содержит строку неизвестных ключей %q: %q", wantUnknown, text)
			}
			ex := exampleCall(t, text)
			if len(ex) != 1 || ex[tc.to] != "<"+tc.to+">" {
				t.Errorf("в примере должен быть плейсхолдер <%s>, got %v", tc.to, ex)
			}
			if _, ok := ex[tc.from]; ok {
				t.Errorf("неизвестный ключ попал в пример: %v", ex)
			}
		})
	}

	t.Run("required target keeps placeholder and missing", func(t *testing.T) {
		s := unknownTestSchema(nil, props, "projectPath")
		text := preflightUnknownRefuse(t, s, `{"project_path":"WRONG-VALUE"}`)
		for _, want := range []string{
			"параметры неполные",
			`неизвестный параметр "project_path": возможно, имелся в виду "projectPath"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		ex := exampleCall(t, text)
		if len(ex) != 1 || ex["projectPath"] != "<projectPath>" {
			t.Errorf("в примере только плейсхолдер projectPath: %v", ex)
		}
		if strings.Contains(text, "WRONG-VALUE") {
			t.Errorf("значение с неверного ключа утекло в текст: %q", text)
		}
	})

	t.Run("open extra keys pass through only with additionalProperties true", func(t *testing.T) {
		s := unknownTestSchema(true, props)
		preflightUnknownPass(t, s, `{"config":"a","configPath":"b"}`)
		preflightUnknownPass(t, s, `{"file":"a","filePath":"b"}`)
		preflightUnknownPass(t, s, `{"projectPath":"/p","bogusParam":1}`)
		preflightUnknownPass(t, s, `{"name_path":"n"}`)
		absent := unknownTestSchema(nil, props)
		text := preflightUnknownRefuse(t, absent, `{"file":"a","filePath":"b"}`)
		if !strings.Contains(text, "Известные ключи: config, file, name_path_pattern, projectPath") {
			t.Errorf("отказ схемы с properties не перечисляет известные ключи: %q", text)
		}
	})

	t.Run("ambiguous normalized matches are not refused", func(t *testing.T) {
		amb := map[string]any{
			"config_path": map[string]any{"type": "string"},
			"configPath":  map[string]any{"type": "string"},
		}
		s := unknownTestSchema(true, amb)
		preflightUnknownPass(t, s, `{"config-path":"x"}`)
		preflightUnknownPass(t, s, `{"Config_Path":"x"}`)
	})

	t.Run("no properties skips normalization", func(t *testing.T) {
		s := map[string]any{"type": "object", "required": []string{"needed"}}
		preflightUnknownPass(t, s, `{"needed":"x","project_path":"y"}`)
		preflightUnknownPass(t, map[string]any{"type": "object", "properties": map[string]any{}}, `{"project_path":"y"}`)
	})

	t.Run("no properties typo target stays missing without hint", func(t *testing.T) {
		s := map[string]any{"type": "object", "required": []string{"projectPath"}}
		text := preflightUnknownRefuse(t, s, `{"project_path":"WRONG-VALUE"}`)
		if !strings.Contains(text, "параметры неполные") {
			t.Errorf("без properties неполный required не назван: %q", text)
		}
		if strings.Contains(text, "возможно, имелся в виду") {
			t.Errorf("нормализация не должна применяться без properties: %q", text)
		}
	})
}

// Distance-1 misspellings are not a typo fallback: only exact case/_/- normalization
// is hinted. additionalProperties:true keeps them as pass-through unknowns; an absent
// additionalProperties with properties refuses them as unknown without a typo hint.
func TestPreflightNoFuzzyTypoGuess(t *testing.T) {
	props := map[string]any{
		"filePath": map[string]any{"type": "string"},
		"length":   map[string]any{"type": "string"},
	}
	for _, tc := range []struct {
		name       string
		additional any
		refuse     bool
	}{
		{"open absent", nil, true},
		{"additional true", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := unknownTestSchema(tc.additional, props)
			for _, params := range []string{
				`{"filePat":"x"}`,
				"{\"leng" + "ht\":\"x\"}",
				`{"FilePat":"x"}`,
				"{\"length\":\"ok\",\"filePat\":\"x\",\"leng" + "ht\":\"y\"}",
			} {
				if !tc.refuse {
					preflightUnknownPass(t, s, params)
					continue
				}
				text := preflightUnknownRefuse(t, s, params)
				if strings.Contains(text, "возможно, имелся в виду") {
					t.Errorf("расстояние-1 не должно выдавать подсказку опечатки: %q", text)
				}
				if !strings.Contains(text, "Известные ключи: filePath, length") {
					t.Errorf("отказ должен перечислить известные ключи: %q", text)
				}
			}
		})
	}
	t.Run("normalized typos still refused", func(t *testing.T) {
		for _, additional := range []any{nil, true} {
			s := unknownTestSchema(additional, props)
			for _, tc := range []struct {
				params string
				from   string
			}{
				{`{"filepath":"x"}`, "filepath"},
				{`{"file_path":"x"}`, "file_path"},
			} {
				text := preflightUnknownRefuse(t, s, tc.params)
				if !strings.Contains(text, "filePath") {
					t.Errorf("отказ не упоминает filePath: %q", text)
				}
				if !strings.Contains(text, tc.from) {
					t.Errorf("отказ не упоминает исходный ключ %q: %q", tc.from, text)
				}
			}
		}
	})
}

// Nested anyOf inside properties must not switch off top-level unknown-key refusal.
func TestPreflightNestedAnyOfKeepsUnknownRefusal(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"p": map[string]any{"anyOf": []any{
				map[string]any{"type": "string"},
				map[string]any{"type": "number"},
			}},
		},
	}
	preflightUnknownPass(t, schema, `{"p":"x"}`)
	preflightUnknownPass(t, schema, `{"p":1.5}`)
	text := preflightUnknownRefuse(t, schema, `{"p":"x","bogus":1}`)
	for _, want := range []string{
		"неизвестные для этой схемы ключи (не в properties): bogus",
		"additionalProperties: false",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("отказ не содержит %q: %q", want, text)
		}
	}
}

func TestInvokeCommandPreflightUnknownLocalRefusal(t *testing.T) {
	strict := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"file": map[string]any{"type": "string"}},
		"required":             []string{"file"},
		"additionalProperties": false,
	}
	openTypo := map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"properties": map[string]any{
			"projectPath": map[string]any{"type": "string"},
			"file":        map[string]any{"type": "string"},
		},
	}

	t.Run("additionalProperties false refused before upstream", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, strict)
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"file": "a.go", "bogus": 1},
		})
		elapsed := time.Since(start)
		if !res.IsError {
			t.Fatal("лишний ключ при additionalProperties:false обязан вернуть isError")
		}
		if elapsed >= 2*time.Second {
			t.Errorf("локальный отказ занял %v, want <2s", elapsed)
		}
		text := resultText(t, res)
		for _, want := range []string{
			"неизвестные параметры (схема запрещает additionalProperties)",
			"неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties: false. Известные ключи: file. Вызов отклонён локально",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if strings.Contains(text, "уйдут") || strings.Contains(text, "в апстрим") {
			t.Errorf("локальный отказ не должен обещать отправку в апстрим: %q", text)
		}
		if strings.HasPrefix(text, ".") {
			t.Errorf("отказ не должен начинаться с ведущей точки: %q", text)
		}
		ex := exampleCall(t, text)
		if len(ex) != 1 || ex["file"] != "a.go" {
			t.Errorf("пример должен содержать только file: %v", ex)
		}
		if n := atomic.LoadInt32(&calls); n != 0 {
			t.Fatalf("отклонённый вызов дошёл до апстрима %d раз", n)
		}
		ok := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"file": "a.go"},
		})
		if ok.IsError {
			t.Fatalf("валидный вызов после отказа не прошёл: %s", resultText(t, ok))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("валидный вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("typo normalized in open schema refused locally", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, openTypo)
		start := time.Now()
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"project_path": "WRONG-VALUE", "file": "f"},
		})
		elapsed := time.Since(start)
		if !res.IsError {
			t.Fatal("project_path при объявленном projectPath обязан вернуть isError")
		}
		if elapsed >= 2*time.Second {
			t.Errorf("локальный отказ занял %v, want <2s", elapsed)
		}
		text := resultText(t, res)
		wantHint := `неизвестный параметр "project_path": возможно, имелся в виду "projectPath" (отличается только регистром или знаками _/-)`
		if !strings.Contains(text, wantHint) {
			t.Errorf("отказ не содержит подсказку %q: %q", wantHint, text)
		}
		if strings.Contains(text, "WRONG-VALUE") {
			t.Errorf("значение с неверного ключа попало в отказ: %q", text)
		}
		ex := exampleCall(t, text)
		if len(ex) != 2 || ex["projectPath"] != "<projectPath>" || ex["file"] != "f" {
			t.Errorf("пример должен содержать плейсхолдер projectPath и file: %v", ex)
		}
		if n := atomic.LoadInt32(&calls); n != 0 {
			t.Fatalf("отклонённый вызов дошёл до апстрима %d раз", n)
		}
		ok := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"projectPath": "/p", "file": "f"},
		})
		if ok.IsError {
			t.Fatalf("валидный вызов не прошёл: %s", resultText(t, ok))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("валидный вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("open schema pass-through reaches upstream", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, openTypo)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"projectPath": "/p", "file": "f", "bogusParam": 1},
		})
		if res.IsError {
			t.Fatalf("открытая схема должна пропускать посторонний ключ: %s", resultText(t, res))
		}
		if n := atomic.LoadInt32(&calls); n != 1 {
			t.Fatalf("вызов дошёл до апстрима %d раз, want 1", n)
		}
	})

	t.Run("missing and unknown together", func(t *testing.T) {
		var calls int32
		cs := preflightManager(t, &calls, strict)
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "typed",
			"parameters": map[string]any{"bogus": 1},
		})
		if !res.IsError {
			t.Fatal("неполный вызов с лишним ключом обязан вернуть isError")
		}
		text := resultText(t, res)
		for _, want := range []string{"параметры неполные", "неизвестные для этой схемы ключи (не в properties): bogus"} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
		}
		if n := atomic.LoadInt32(&calls); n != 0 {
			t.Fatalf("отказ дошёл до апстрима %d раз", n)
		}
	})
}

func TestInvokeManyPreflightUnknownIsolation(t *testing.T) {
	strict := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"file": map[string]any{"type": "string"}},
		"required":             []string{"file"},
		"additionalProperties": false,
	}
	var calls int32
	cs := preflightManager(t, &calls, strict)
	start := time.Now()
	res := call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
		{"server": "alpha", "command_name": "typed", "parameters": map[string]any{"file": "a", "bogusParam": 1}},
		{"server": "alpha", "command_name": "typed", "parameters": map[string]any{"file": "b"}},
	}})
	elapsed := time.Since(start)
	if elapsed >= 2*time.Second {
		t.Errorf("invoke_many с локальным отказом занял %v, want <2s", elapsed)
	}
	if res.IsError {
		t.Fatalf("частичный отказ invoke_many остаётся данными: %s", resultText(t, res))
	}
	var out []struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("ответ invoke_many не JSON: %v", err)
	}
	if len(out) != 2 || out[0].OK || !out[1].OK {
		t.Fatalf("ожидался отказ первого элемента и успех второго, got %+v", out)
	}
	for _, want := range []string{
		"неизвестные параметры (схема запрещает additionalProperties)",
		"неизвестные для этой схемы ключи (не в properties): bogusParam. additionalProperties: false",
	} {
		if !strings.Contains(out[0].Error, want) {
			t.Errorf("error[0] не содержит %q: %q", want, out[0].Error)
		}
	}
	if strings.HasPrefix(out[0].Error, ".") {
		t.Errorf("error[0] не должен начинаться с ведущей точки: %q", out[0].Error)
	}
	if out[1].Error != "" {
		t.Errorf("второй элемент не должен иметь ошибку: %q", out[1].Error)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("до апстрима дошёл %d вызов(ов), want 1", n)
	}
}

func TestNestedInvokePreflightUnknownLocalRefusal(t *testing.T) {
	strict := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"file": map[string]any{"type": "string"}},
		"required":             []string{"file"},
		"additionalProperties": false,
	}
	var calls int32
	f := newNestedFixture(t)
	f.raw["lemonade"] = typedUpstream(&calls, strict)
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	outer.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	cs := clientFor(t, outer.Server())

	// Warm the nested descriptor path once: the timed refused call must not pay
	// one-time nested catalog setup.
	warm := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "typed",
		"parameters": map[string]any{"file": "a.go", "bogus": 1},
	})
	if !warm.IsError {
		t.Fatal("вложенный вызов с лишним ключом при additionalProperties:false обязан вернуть isError")
	}

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "typed",
		"parameters": map[string]any{"file": "a.go", "bogus": 1},
	})
	elapsed := time.Since(start)
	if !res.IsError {
		t.Fatal("вложенный вызов с лишним ключом при additionalProperties:false обязан вернуть isError")
	}
	if elapsed >= 2*time.Second {
		t.Errorf("локальный отказ вложенного вызова занял %v, want <2s", elapsed)
	}
	text := resultText(t, res)
	for _, want := range []string{
		"неизвестные параметры (схема запрещает additionalProperties)",
		"неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties: false",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("вложенный отказ не содержит %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отклонённый вложенный вызов дошёл до обработчика %d раз", n)
	}
	ok := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "typed",
		"parameters": map[string]any{"file": "a.go"},
	})
	if ok.IsError {
		t.Fatalf("валидный вложенный вызов не прошёл: %s", resultText(t, ok))
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("валидный вложенный вызов дошёл до обработчика %d раз, want 1", n)
	}
}
