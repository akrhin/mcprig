package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/redact"
)

// unpackResult применяет maxBytes и возвращает значение в той же форме,
// что видит клиент invoke_command (structuredContent / текст / целое).
func (m *Manager) unpackResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (any, error) {
	return m.truncateValue(ctx, res, maxBytes)
}

// wantEnvelope reports whether the caller asked for the stable envelope.
// Absent, null and false mean no; any non-boolean value is an error.
func wantEnvelope(args json.RawMessage) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	var in struct {
		Envelope *bool `json:"envelope"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		if text, ok := typeErrorText(err, ""); ok {
			return false, errors.New(text)
		}
		return false, fmt.Errorf("аргументы: %w", err)
	}
	if in.Envelope == nil {
		return false, nil
	}
	return *in.Envelope, nil
}

// envelopeResult wraps the answer of invoke_command when envelope:true is
// requested: a stable object with ok, server, command, ms, text, data and
// truncated, plus error on failure. IsError and meta of the original result
// are preserved. Nothing to wrap for a nil result.
func (m *Manager) envelopeResult(server, command string, start time.Time, res *mcp.CallToolResult, callErr error) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	ok := !res.IsError && callErr == nil
	secrets := m.allSecrets()
	rawText := joinText(res.Content)
	text, _ := redact.Text(rawText, secrets)
	data, truncated := envelopeData(res, rawText)
	data, _ = redact.Structured(data, secrets)
	// Non-text MCP blocks (images, audio, embedded resources) are not part of
	// the JSON envelope, but they must survive beside it and be counted: a
	// lone ImageContent result must not look like an empty success.
	nonText := nonTextContent(res.Content)
	if masked, changed := redact.ContentList(nonText, secrets); changed {
		nonText = masked
	}
	ms := time.Since(start).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	env := map[string]any{
		"ok":        ok,
		"server":    server,
		"command":   command,
		"ms":        ms,
		"text":      text,
		"data":      data,
		"truncated": truncated,
	}
	if len(nonText) > 0 {
		env["non_text_blocks"] = len(nonText)
	}
	if !ok {
		errText := ""
		if res.IsError {
			for _, item := range res.Content {
				if t, ok := item.(*mcp.TextContent); ok && t.Text != "" {
					errText = t.Text
					break
				}
			}
			if errText == "" {
				errText = resultMessage(res)
			}
		}
		if errText == "" && callErr != nil {
			errText = callErr.Error()
		}
		if errText == "" {
			errText = "ошибка вызова"
		}
		text, _ := redact.Text(errText, secrets)
		env["error"] = text
	}
	compact, err := json.Marshal(env)
	if err != nil {
		// Несериализуемое значение в data: отдаём текст вместо него.
		env["data"] = text
		compact, err = json.Marshal(env)
		if err != nil {
			content := []mcp.Content{&mcp.TextContent{Text: err.Error()}}
			return &mcp.CallToolResult{
				IsError: res.IsError,
				Content: append(content, nonText...),
				Meta:    copyMeta(res.Meta),
			}
		}
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(compact)}}
	content = append(content, nonText...)
	return &mcp.CallToolResult{
		Content:           content,
		StructuredContent: env,
		IsError:           res.IsError,
		Meta:              copyMeta(res.Meta),
	}
}

// nonTextContent returns the non-text blocks of a result in order; text JSON
// stays in the envelope text/data fields and is not duplicated here.
func nonTextContent(content []mcp.Content) []mcp.Content {
	var out []mcp.Content
	for _, item := range content {
		if _, ok := item.(*mcp.TextContent); ok || item == nil {
			continue
		}
		out = append(out, item)
	}
	return out
}

const truncatedMarker = "_mcprig_truncated"

// envelopeData picks the data field for the envelope: the upstream
// structuredContent (with FastMCP's single {"result":"<json>"} wrapper
// unwrapped when its string holds a JSON object or array), or the parsed text
// when the text itself is a JSON object/array. truncated mirrors the
// _mcprig_truncated marker and the text cut marker; the marker stays inside
// data on purpose.
func envelopeData(res *mcp.CallToolResult, text string) (any, bool) {
	if res.StructuredContent != nil {
		data := res.StructuredContent
		if obj, ok := data.(map[string]any); ok && fastMCPWrapper(obj) {
			if raw, ok := obj["result"].(string); ok {
				if s := strings.TrimSpace(raw); strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
					// UseNumber: literals past 2^53 must reach data unchanged.
					if parsed, err := decodeNestedStructuredDump(raw); err == nil {
						if m, isMap := parsed.(map[string]any); isMap {
							if marker, ok := obj[truncatedMarker]; ok {
								m[truncatedMarker] = marker
							}
						}
						data = parsed
					}
				}
			}
		}
		truncated := strings.Contains(text, "[обрезано: ") || hasTruncatedMarker(res.StructuredContent) || hasTruncatedMarker(data)
		return data, truncated
	}
	var data any
	if s := strings.TrimSpace(text); strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		// UseNumber+trailing check: numbers past 2^53 stay exact and trailing
		// garbage keeps data nil as before.
		if parsed, err := decodeNestedStructuredDump(text); err == nil {
			data = parsed
		}
	}
	truncated := strings.Contains(text, "[обрезано: ") || hasTruncatedMarker(data)
	return data, truncated
}

// fastMCPWrapper reports whether obj is FastMCP's {"result":"<json>"} wrapper,
// either alone or beside our root _mcprig_truncated header after a structural
// cut. A multi-key object without that exact pair is left untouched.
func fastMCPWrapper(obj map[string]any) bool {
	if _, ok := obj["result"]; !ok {
		return false
	}
	switch len(obj) {
	case 1:
		return true
	case 2:
		_, marked := obj[truncatedMarker]
		return marked
	}
	return false
}

// hasTruncatedMarker reports whether a root JSON object carries the
// structural cut marker.
func hasTruncatedMarker(v any) bool {
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, ok = obj[truncatedMarker]
	return ok
}
