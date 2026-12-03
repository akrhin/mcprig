package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// requiredParams names the top-level required arguments the call left out.
// Only a plain object schema is read: with anyOf/oneOf/allOf on top a flat
// required list means nothing, and a wrong refusal costs more than a downstream
// error. A null value counts as missing — a required field may not be empty.
func requiredParams(schema any, params json.RawMessage) []string {
	required := requiredNames(schema)
	if len(required) == 0 {
		return nil
	}
	sent := map[string]json.RawMessage{}
	if trimmed := strings.TrimSpace(string(params)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(params, &sent); err != nil {
			// parameters не объект: ни одного обязательного поля в нём нет.
			// Пропустить такой вызов значит отдать апстриму заведомо негодные
			// аргументы и получить вместо адреса ошибку чужой схемы.
			return required
		}
	}
	var missing []string
	for _, name := range required {
		raw, ok := sent[name]
		if !ok || strings.TrimSpace(string(raw)) == "null" {
			missing = append(missing, name)
		}
	}
	return missing
}

// requiredNames is the schema's top-level required list, and nothing for a
// schema that carries alternatives: anyOf/oneOf/allOf make a flat list mean
// nothing, and a wrong refusal costs more than a downstream error.
func requiredNames(schema any) []string {
	s := schemaObject(schema)
	if s == nil {
		return nil
	}
	for _, alt := range []string{"anyOf", "oneOf", "allOf"} {
		if _, ok := s[alt]; ok {
			return nil
		}
	}
	return stringList(s["required"])
}

// incompleteArgsErr answers a call that left out a required argument with the
// finished call: a missing field is the cheapest failure to fix, provided the
// answer names it and does not make the agent read the schema again.
func incompleteArgsErr(server, command string, params json.RawMessage, missing []string) error {
	args := map[string]any{}
	if len(params) > 0 {
		// json.Unmarshal("null", &args) обнуляет уже инициализированную map
		// без ошибки; запись заглушки в nil-map — паника всего набора.
		if err := json.Unmarshal(params, &args); err != nil || args == nil {
			args = map[string]any{}
		}
	}
	for _, name := range missing {
		args[name] = "<" + name + ">"
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Заглушки вида <поле> читаются и глазом, и моделью: HTML-экранирование
	// превратило бы их в \u003cполе\u003e.
	enc.SetEscapeHTML(false)
	err := enc.Encode(map[string]any{
		"server":       server,
		"command_name": command,
		"parameters":   args,
	})
	if err != nil {
		return fmt.Errorf("параметры неполные: у %s/%s нет обязательных %s",
			server, command, strings.Join(missing, ", "))
	}
	return fmt.Errorf("параметры неполные: у %s/%s нет обязательных %s. Вызов: %s",
		server, command, strings.Join(missing, ", "), bytes.TrimSpace(buf.Bytes()))
}

// inputSchemaOf is the schema of a tool that may be unknown to the cache.
func inputSchemaOf(tool *mcp.Tool) any {
	if tool == nil {
		return nil
	}
	return tool.InputSchema
}

// schemaObject reads a tool's input schema, which arrives either as a decoded
// map or as raw JSON.
func schemaObject(schema any) map[string]any {
	switch s := schema.(type) {
	case map[string]any:
		return s
	case json.RawMessage:
		out := map[string]any{}
		if err := json.Unmarshal(s, &out); err != nil {
			return nil
		}
		return out
	}
	return nil
}

// stringList reads a schema list that arrives as []string or as []any.
func stringList(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
