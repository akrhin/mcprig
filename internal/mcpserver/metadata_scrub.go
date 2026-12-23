package mcpserver

import (
	"bytes"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/redact"
)

// maskString маскирует секреты в одном строковом поле; true — поле изменилось.
func maskString(field *string, secrets []string) bool {
	if field == nil || *field == "" || len(secrets) == 0 {
		return false
	}
	masked, changed := redact.String(*field, secrets)
	if changed {
		*field = masked
	}
	return changed
}

// scrubStringSlice копирует срез только при изменении.
func scrubStringSlice(list []string, secrets []string) []string {
	if len(list) == 0 || len(secrets) == 0 {
		return list
	}
	var out []string
	for i, item := range list {
		masked, changed := redact.String(item, secrets)
		if !changed {
			continue
		}
		if out == nil {
			out = append([]string(nil), list...)
		}
		out[i] = masked
	}
	if out == nil {
		return list
	}
	return out
}

func scrubCommandInfo(cmd commandInfo, secrets []string) commandInfo {
	if len(secrets) == 0 {
		return cmd
	}
	for _, field := range []*string{&cmd.Server, &cmd.Name, &cmd.Command, &cmd.Description} {
		maskString(field, secrets)
	}
	cmd.Params = scrubStringSlice(cmd.Params, secrets)
	return cmd
}

// scrubSchema маскирует строки и ключи в JSON Schema. Схема на входе может
// быть разобранным значением или json.RawMessage (вложенный набор); формат и
// типы сохраняются, числовые литералы идут через json.Number. Неразобранный
// текст маскируется дословно — ключ дороже валидности невалидной схемы.
func scrubSchema(v any, secrets []string) any {
	if v == nil || len(secrets) == 0 {
		return v
	}
	if raw, ok := v.(json.RawMessage); ok {
		if len(raw) == 0 {
			return v
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var parsed any
		if err := dec.Decode(&parsed); err != nil {
			return json.RawMessage(config.ScrubSecrets(string(raw), secrets))
		}
		masked, changed := redact.SchemaValues(parsed, secrets)
		if !changed {
			return v
		}
		out, err := json.Marshal(masked)
		if err != nil {
			return json.RawMessage(config.ScrubSecrets(string(raw), secrets))
		}
		return json.RawMessage(out)
	}
	masked, changed := redact.SchemaValues(v, secrets)
	if !changed {
		return v
	}
	return masked
}

func scrubAnnotations(a *mcp.ToolAnnotations, secrets []string) *mcp.ToolAnnotations {
	if a == nil || len(secrets) == 0 {
		return a
	}
	title, changed := redact.String(a.Title, secrets)
	if !changed {
		return a
	}
	cp := *a
	cp.Title = title
	return &cp
}

func scrubCommandSchema(c commandSchema, secrets []string) commandSchema {
	if len(secrets) == 0 {
		return c
	}
	maskString(&c.Server, secrets)
	maskString(&c.Name, secrets)
	maskString(&c.Description, secrets)
	c.InputSchema = scrubSchema(c.InputSchema, secrets)
	c.OutputSchema = scrubSchema(c.OutputSchema, secrets)
	c.Annotations = scrubAnnotations(c.Annotations, secrets)
	return c
}

func scrubResourceInfo(r resourceInfo, secrets []string) resourceInfo {
	if len(secrets) == 0 {
		return r
	}
	for _, field := range []*string{&r.Server, &r.URI, &r.Name, &r.Title, &r.Description, &r.MIMEType} {
		maskString(field, secrets)
	}
	return r
}

func scrubPromptInfo(p promptInfo, secrets []string) promptInfo {
	if len(secrets) == 0 {
		return p
	}
	for _, field := range []*string{&p.Server, &p.Name, &p.Title, &p.Description} {
		maskString(field, secrets)
	}
	var args []promptArgOut
	for i, a := range p.Arguments {
		maskString(&a.Name, secrets)
		maskString(&a.Description, secrets)
		if a != p.Arguments[i] {
			if args == nil {
				args = append([]promptArgOut(nil), p.Arguments...)
			}
			args[i] = a
		}
	}
	if args != nil {
		p.Arguments = args
	}
	return p
}

func scrubNestedServer(s nestedServer, secrets []string) nestedServer {
	if len(secrets) == 0 {
		return s
	}
	for _, field := range []*string{&s.Name, &s.Description, &s.Type, &s.Error, &s.Hint, &s.Kind, &s.Parent} {
		maskString(field, secrets)
	}
	s.Tags = scrubStringSlice(s.Tags, secrets)
	s.Chain = scrubStringSlice(s.Chain, secrets)
	return s
}

func scrubNestedServers(list []nestedServer, secrets []string) []nestedServer {
	if len(list) == 0 || len(secrets) == 0 {
		return list
	}
	out := make([]nestedServer, len(list))
	for i, s := range list {
		out[i] = scrubNestedServer(s, secrets)
	}
	return out
}

func scrubServerInfo(s serverInfo, secrets []string) serverInfo {
	if len(secrets) == 0 {
		return s
	}
	for _, field := range []*string{&s.Name, &s.Description, &s.Type, &s.State, &s.Error, &s.Isolation, &s.URL, &s.Command, &s.Hint, &s.Approval, &s.Kind, &s.Parent} {
		maskString(field, secrets)
	}
	s.Tags = scrubStringSlice(s.Tags, secrets)
	s.Chain = scrubStringSlice(s.Chain, secrets)
	return s
}

// scrubCatalogDocs маскирует копии дескрипторов каталога поиска: кэш и
// карантинный хеш остаются исходными, а поиск, эмбеддинги и подсказки вызова
// видят только маску. Описание маскируется до snippet, иначе обрезка могла бы
// разрезать секрет и выпустить его начало.
func scrubCatalogDocs(docs []catalogDoc, secrets []string) []catalogDoc {
	if len(docs) == 0 || len(secrets) == 0 {
		return docs
	}
	out := make([]catalogDoc, len(docs))
	for i, d := range docs {
		if d.tool != nil {
			t := *d.tool
			maskString(&t.Name, secrets)
			maskString(&t.Title, secrets)
			maskString(&t.Description, secrets)
			t.InputSchema = scrubSchema(t.InputSchema, secrets)
			t.OutputSchema = scrubSchema(t.OutputSchema, secrets)
			t.Annotations = scrubAnnotations(t.Annotations, secrets)
			d.tool = &t
		}
		out[i] = d
	}
	return out
}

func scrubSearchHits(hits []searchHit, secrets []string) {
	if len(secrets) == 0 {
		return
	}
	for i := range hits {
		h := &hits[i]
		maskString(&h.Server, secrets)
		maskString(&h.CommandName, secrets)
		maskString(&h.Description, secrets)
		if h.Call != nil {
			if masked, changed := redact.SchemaValues(h.Call, secrets); changed {
				if m, ok := masked.(map[string]any); ok {
					h.Call = m
				}
			}
		}
	}
}
