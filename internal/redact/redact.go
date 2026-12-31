// Package redact masks upstream secrets in MCP content and metadata. One
// implementation serves both the proxy and the panel: two divergent copies let
// a secret through the weaker path.
package redact

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// String replaces secrets in a free text; changed reports whether it changed.
func String(s string, secrets []string) (string, bool) {
	masked := config.ScrubSecrets(s, secrets)
	return masked, masked != s
}

// Meta masks string values of a metadata map recursively by inventory and by
// secret key name; non-string types stay unchanged unless a numeric literal
// matches a secret (then it becomes the string "***").
func Meta(meta mcp.Meta, secrets []string) (mcp.Meta, bool) {
	if len(meta) == 0 {
		return meta, false
	}
	masked, changed := Structured(map[string]any(meta), secrets)
	if !changed {
		return meta, false
	}
	m, ok := masked.(map[string]any)
	if !ok {
		return meta, false
	}
	return mcp.Meta(m), true
}

// ContentList masks every MCP Content item at any depth.
func ContentList(list []mcp.Content, secrets []string) ([]mcp.Content, bool) {
	if len(list) == 0 {
		return list, false
	}
	var out []mcp.Content
	for i, item := range list {
		masked, changed := Content(item, secrets)
		if !changed {
			continue
		}
		if out == nil {
			out = append([]mcp.Content(nil), list...)
		}
		out[i] = masked
	}
	if out == nil {
		return list, false
	}
	return out, true
}

// Content masks one MCP Content item. Binary data (Image/Audio/EmbeddedResource
// Blob) is left untouched: a secret is text.
func Content(item mcp.Content, secrets []string) (mcp.Content, bool) {
	switch c := item.(type) {
	case *mcp.TextContent:
		text, textChanged := maskText(c.Text, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !textChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if textChanged {
			clone.Text = text
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	case *mcp.EmbeddedResource:
		outerMeta, outerMetaChanged := Meta(c.Meta, secrets)
		if c.Resource == nil {
			if !outerMetaChanged {
				return item, false
			}
			clone := *c
			clone.Meta = outerMeta
			return &clone, true
		}
		rc, rcChanged := ResourceContents(c.Resource, secrets)
		if !rcChanged && !outerMetaChanged {
			return item, false
		}
		clone := *c
		if rcChanged {
			clone.Resource = rc
		}
		if outerMetaChanged {
			clone.Meta = outerMeta
		}
		return &clone, true
	case *mcp.ResourceLink:
		clone := *c
		changed := false
		for _, field := range []*string{&clone.URI, &clone.Name, &clone.Title, &clone.Description, &clone.MIMEType} {
			if v, ok := String(*field, secrets); ok {
				*field, changed = v, true
			}
		}
		if meta, ok := Meta(clone.Meta, secrets); ok {
			clone.Meta, changed = meta, true
		}
		if !changed {
			return item, false
		}
		return &clone, true
	case *mcp.AudioContent:
		masked, changed := String(c.MIMEType, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !changed && !metaChanged {
			return item, false
		}
		clone := *c
		if changed {
			clone.MIMEType = masked
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	case *mcp.ImageContent:
		masked, changed := String(c.MIMEType, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !changed && !metaChanged {
			return item, false
		}
		clone := *c
		if changed {
			clone.MIMEType = masked
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	case *mcp.ToolUseContent: //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		id, idChanged := String(c.ID, secrets)
		name, nameChanged := String(c.Name, secrets)
		input, inputChanged := Structured(c.Input, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !idChanged && !nameChanged && !inputChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if idChanged {
			clone.ID = id
		}
		if nameChanged {
			clone.Name = name
		}
		if inputChanged {
			if m, ok := input.(map[string]any); ok {
				clone.Input = m
			}
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	case *mcp.ToolResultContent: //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		id, idChanged := String(c.ToolUseID, secrets)
		content, contentChanged := ContentList(c.Content, secrets)
		structured, structChanged := Structured(c.StructuredContent, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !idChanged && !contentChanged && !structChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if idChanged {
			clone.ToolUseID = id
		}
		if contentChanged {
			clone.Content = content
		}
		if structChanged {
			clone.StructuredContent = structured
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	}
	return item, false
}

// ResourceContents masks URI, MIME type, text and Meta of one resource; Blob
// stays bytes, a substitution would break the MIME contract.
func ResourceContents(rc *mcp.ResourceContents, secrets []string) (*mcp.ResourceContents, bool) {
	if rc == nil {
		return nil, false
	}
	cp := *rc
	changed := false
	if v, ok := maskText(cp.Text, secrets); ok {
		cp.Text, changed = v, true
	}
	for _, field := range []*string{&cp.URI, &cp.MIMEType} {
		if v, ok := String(*field, secrets); ok {
			*field, changed = v, true
		}
	}
	if meta, ok := Meta(cp.Meta, secrets); ok {
		cp.Meta, changed = meta, true
	}
	if !changed {
		return rc, false
	}
	return &cp, true
}

// CallToolResult applies the same mask to every content item, the structured
// content and the top-level metadata; the original result is untouched unless
// something changed.
func CallToolResult(res *mcp.CallToolResult, secrets []string) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	content, changed := ContentList(res.Content, secrets)
	structured, structuredChanged := Structured(res.StructuredContent, secrets)
	meta, metaChanged := Meta(res.Meta, secrets)
	if !changed && !structuredChanged && !metaChanged {
		return res
	}
	out := *res
	if changed {
		out.Content = content
	}
	if structuredChanged {
		out.StructuredContent = structured
	}
	if metaChanged {
		out.Meta = meta
	}
	return &out
}

// Structured masks a structured value at any depth: strings by secret inventory
// and by secret key name, numeric literals (json.Number, ints, uints and
// floats) matching a secret become the string "***" so every JSON branch stays
// valid; ordinary numbers stay byte-for-byte exact and are never rounded.
func Structured(v any, secrets []string) (any, bool) {
	switch value := v.(type) {
	case map[string]any:
		var out map[string]any
		for key, item := range value {
			masked, changed := Structured(item, secrets)
			// Имя ключа — самостоятельный признак: значение под ним уходит в
			// маску, даже когда в инвентаре его нет. Пустую строку не трогаем.
			if text, ok := masked.(string); ok && text != "" && config.IsSecretName(key) {
				masked, changed = "***", true
			}
			if !changed {
				continue
			}
			if out == nil {
				out = make(map[string]any, len(value))
				for k, orig := range value {
					out[k] = orig
				}
			}
			out[key] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, item := range value {
			masked, changed := Structured(item, secrets)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]any(nil), value...)
			}
			out[i] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case string:
		return maskStructuredString(value, secrets)
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return maskNumeric(value, secrets)
	}
	return v, false
}

// maskText masks a text block (or resource text): JSON text stays valid JSON
// with the numeric secret quoted as "***", ordinary text keeps the plain mask.
func maskText(s string, secrets []string) (string, bool) {
	masked, changed := maskStructuredString(s, secrets)
	if !changed {
		return s, false
	}
	text, _ := masked.(string)
	if text == "" {
		return config.ScrubSecrets(s, secrets), true
	}
	return text, true
}

// maskStructuredString masks a string value; a JSON object/array document
// found here (FastMCP's {"result":"<json>"} wrapper) is parsed with UseNumber
// so numeric secrets become valid JSON strings instead of corrupting the
// document with an unquoted *** token.
func maskStructuredString(s string, secrets []string) (any, bool) {
	masked := config.ScrubSecrets(s, secrets)
	if masked == s {
		return s, false
	}
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if parsed, err := decodeStrictJSON(trimmed); err == nil {
			if out, changed := Structured(parsed, secrets); changed {
				if raw, err := json.Marshal(out); err == nil {
					return config.ScrubSecrets(string(raw), secrets), true
				}
			}
		}
	}
	return masked, true
}

func decodeStrictJSON(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	var tail any
	if err := dec.Decode(&tail); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing JSON value")
		}
		return nil, err
	}
	return out, nil
}

// maskNumeric masks numeric values matching a secret literal. The replacement
// is a JSON string "***" (valid at any position); non-matching numbers are
// untouched and never converted through float64.
func maskNumeric(v any, secrets []string) (any, bool) {
	if len(secrets) == 0 {
		return v, false
	}
	var texts []string
	switch n := v.(type) {
	case json.Number:
		texts = []string{n.String()}
	case int:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int8:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int16:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int32:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int64:
		texts = []string{strconv.FormatInt(n, 10)}
	case uint:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint8:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint16:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint32:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint64:
		texts = []string{strconv.FormatUint(n, 10)}
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return v, false
		}
		texts = []string{strconv.FormatFloat(f, 'g', -1, 32), strconv.FormatFloat(f, 'f', -1, 32)}
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return v, false
		}
		texts = []string{strconv.FormatFloat(n, 'g', -1, 64), strconv.FormatFloat(n, 'f', -1, 64)}
	default:
		return v, false
	}
	for _, text := range texts {
		if maskNumberText(text, secrets) {
			return "***", true
		}
	}
	return v, false
}

// maskNumberText matches a numeric token against the inventory literally
// (ScrubSecrets boundaries) and by numeric value (1e21 == 1e+21) so a secret
// decoded as float64 still matches its literal spelling.
func maskNumberText(text string, secrets []string) bool {
	if text == "" || len(secrets) == 0 {
		return false
	}
	if config.ScrubSecrets(text, secrets) != text {
		return true
	}
	r, ok := new(big.Rat).SetString(text)
	if !ok {
		return false
	}
	for _, secret := range secrets {
		if sr, ok := new(big.Rat).SetString(secret); ok && sr.Cmp(r) == 0 {
			return true
		}
	}
	return false
}

// SchemaValues walks a decoded JSON schema or map: masks strings, object keys
// and numeric literals matching a secret (as "***"), other values pass
// through; non-matching numbers stay json.Number literals byte for byte.
// changed reports whether any secret matched.
func SchemaValues(v any, secrets []string) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		var out map[string]any
		for k, val := range x {
			key, keyChanged := String(k, secrets)
			masked, valChanged := SchemaValues(val, secrets)
			if !keyChanged && !valChanged {
				continue
			}
			if out == nil {
				out = make(map[string]any, len(x))
				for ok, ov := range x {
					out[ok] = ov
				}
			}
			if keyChanged {
				delete(out, k)
			}
			out[key] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, item := range x {
			masked, changed := SchemaValues(item, secrets)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]any(nil), x...)
			}
			out[i] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case string:
		scrubbed := config.ScrubSecrets(x, secrets)
		return scrubbed, scrubbed != x
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		// Числовой секрет приходит из окружения/заголовков строкой, но в схеме
		// он уже литерал: маскируется только при совпадении, иначе число
		// остаётся байт в байт прежним, без перевода в float64.
		return maskNumeric(x, secrets)
	default:
		return v, false
	}
}
