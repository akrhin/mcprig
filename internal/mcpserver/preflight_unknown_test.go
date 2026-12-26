package mcpserver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		const unknownLine = "неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties: false — апстрим их отклонит"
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

	t.Run("open true and absent pass through", func(t *testing.T) {
		for _, additional := range []any{true, nil} {
			s := unknownTestSchema(additional, props, "file")
			preflightUnknownPass(t, s, `{"file":"a.go","bogusParam":1,"configPath":"/x"}`)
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

	t.Run("open extra keys pass through", func(t *testing.T) {
		s := unknownTestSchema(nil, props)
		preflightUnknownPass(t, s, `{"config":"a","configPath":"b"}`)
		preflightUnknownPass(t, s, `{"file":"a","filePath":"b"}`)
		preflightUnknownPass(t, s, `{"projectPath":"/p","bogusParam":1}`)
		preflightUnknownPass(t, s, `{"name_path":"n"}`)
		preflightUnknownPass(t, unknownTestSchema(true, props), `{"projectPath":"/p","bogusParam":1}`)
	})

	t.Run("ambiguous normalized matches are not refused", func(t *testing.T) {
		amb := map[string]any{
			"config_path": map[string]any{"type": "string"},
			"configPath":  map[string]any{"type": "string"},
		}
		s := unknownTestSchema(nil, amb)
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

func TestInvokeCommandPreflightUnknownLocalRefusal(t *testing.T) {
	strict := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"file": map[string]any{"type": "string"}},
		"required":             []string{"file"},
		"additionalProperties": false,
	}
	openTypo := map[string]any{
		"type": "object",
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
		if elapsed >= 100*time.Millisecond {
			t.Errorf("локальный отказ занял %v, want <100ms", elapsed)
		}
		text := resultText(t, res)
		for _, want := range []string{
			"неизвестные параметры (схема запрещает additionalProperties)",
			"неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties: false — апстрим их отклонит",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("отказ не содержит %q: %q", want, text)
			}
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
		if elapsed >= 100*time.Millisecond {
			t.Errorf("локальный отказ занял %v, want <100ms", elapsed)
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
	if elapsed >= 100*time.Millisecond {
		t.Errorf("invoke_many с локальным отказом занял %v, want <100ms", elapsed)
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
	if elapsed >= 100*time.Millisecond {
		t.Errorf("локальный отказ вложенного вызова занял %v, want <100ms", elapsed)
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
