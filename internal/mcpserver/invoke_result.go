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

// invokeStages records the upstream part of one invoke_command call: when the
// downstream attempt started and how long it took. upstreamDur covers the
// whole attempt — dial, retry, call and the masking/stats inside it
// (callWithRetry for a direct call, nestedInvoke for a nested path) — and the
// zero value means no attempt started (early refusal or refusal before slot).
type invokeStages struct {
	upstreamStart time.Time
	upstreamDur   time.Duration
}

// envelopeResult wraps the answer of invoke_command when envelope:true is
// requested: a stable object with ok, server, command, ms, prepare_ms,
// upstream_ms, text, data and truncated, plus error on failure and tool_out
// when the answer was truncated. IsError and meta of the original result are
// preserved. Nothing to wrap for a nil result.
func (m *Manager) envelopeResult(server, command string, start time.Time, res *mcp.CallToolResult, callErr error) *mcp.CallToolResult {
	return m.envelopeResultOriginal(server, command, start, res, res, callErr)
}

// envelopeResultOriginal is envelopeResult with the original pre-trim result:
// non_text_blocks counts the original attachments (so a cut does not hide how
// many the upstream returned), while only the blocks still present in res go
// beside the envelope on the wire; a dropped block stays in the dump/pointer.
// text/data/truncated describe the result that is returned.
func (m *Manager) envelopeResultOriginal(server, command string, start time.Time, res, original *mcp.CallToolResult, callErr error) *mcp.CallToolResult {
	return m.envelopeResultStages(server, command, start, invokeStages{}, res, original, callErr)
}

// envelopeResultStages is envelopeResultOriginal with the stage timings of
// the handler: ms is the total wall time, prepare_ms is the time before the
// downstream attempt (or until an early refusal), and upstream_ms is that
// downstream attempt itself — callWithRetry (dial, retry, call, masking and
// stats) for a direct call or nestedInvoke for a nested path; 0 when no
// attempt started. Truncation and post-processing stay outside upstream_ms.
func (m *Manager) envelopeResultStages(server, command string, start time.Time, stages invokeStages, res, original *mcp.CallToolResult, callErr error) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	if original == nil {
		original = res
	}
	ok := !res.IsError && callErr == nil
	secrets := m.allSecrets()
	rawText := joinText(res.Content)
	text, _ := redact.Text(rawText, secrets)
	data, truncated := envelopeData(res, rawText)
	data, _ = redact.Structured(data, secrets)
	// Non-text MCP blocks (images, audio, embedded resources) are not part of
	// the JSON envelope. The count describes the original upstream result, so
	// a cut never hides how many blocks came back; the wire keeps only blocks
	// that survived the maxBytes cut (res.Content) — dropped blocks stay in
	// the dump/pointer. Both lists are masked before they reach the client.
	origNonText := nonTextContent(original.Content)
	if masked, changed := redact.ContentList(origNonText, secrets); changed {
		origNonText = masked
	}
	keptNonText := nonTextContent(res.Content)
	if masked, changed := redact.ContentList(keptNonText, secrets); changed {
		keptNonText = masked
	}
	elapsed := time.Since(start)
	ms := elapsed.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	var prep time.Duration
	var upstreamMs int64
	if !stages.upstreamStart.IsZero() {
		prep = stages.upstreamStart.Sub(start)
		upstreamMs = stages.upstreamDur.Milliseconds()
	} else {
		prep = elapsed
	}
	if prep < 0 {
		prep = 0
	}
	if upstreamMs < 0 {
		upstreamMs = 0
	}
	env := map[string]any{
		"ok":          ok,
		"server":      server,
		"command":     command,
		"ms":          ms,
		"prepare_ms":  prep.Milliseconds(),
		"upstream_ms": upstreamMs,
		"text":        text,
		"data":        data,
		"truncated":   truncated,
	}
	if ptr, ok := res.Meta[toolOutMetaKey]; ok {
		env["tool_out"] = ptr
	}
	if len(origNonText) > 0 {
		env["non_text_blocks"] = len(origNonText)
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
				Content: append(content, keptNonText...),
				Meta:    copyMeta(res.Meta),
			}
		}
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(compact)}}
	content = append(content, keptNonText...)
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
