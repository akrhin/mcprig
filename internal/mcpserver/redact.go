package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// serverSecrets — секреты сервера: env и заголовки с «секретным» именем.
func serverSecrets(srv *config.Server) []string { return srv.Secrets() }

// allSecrets — объединение секретов всех серверов набора: мета-вызов не
// привязан к одной записи, а его ошибка (сессия апстрима) может нести чужой
// ключ.
func (m *Manager) allSecrets() []string {
	var out []string
	for _, e := range m.allEntries() {
		out = append(out, e.secrets...)
	}
	return out
}

// scrub заменяет секреты сервера в тексте ответа: апстрим охотно повторяет
// ключ в теле ошибки (tavily присылает его в validation details), а прокси не
// должен передавать это в контекст модели и в счётчики. Структурированный
// ответ обходится на любой глубине: значение маскируется и по инвентарю, и по
// секретному имени ключа, а форма и типы нестроковых значений сохраняются.
func scrubSecrets(res *mcp.CallToolResult, secrets []string) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	content := res.Content
	changed := false
	if len(res.Content) > 0 {
		content = make([]mcp.Content, len(res.Content))
		for i, item := range res.Content {
			text, ok := item.(*mcp.TextContent)
			if !ok {
				content[i] = item
				continue
			}
			masked := config.ScrubSecrets(text.Text, secrets)
			if masked == text.Text {
				content[i] = item
				continue
			}
			clone := *text
			clone.Text = masked
			content[i] = &clone
			changed = true
		}
	}
	structured, structuredChanged := scrubStructured(res.StructuredContent, secrets)
	if !changed && !structuredChanged {
		return res
	}
	out := *res
	if changed {
		out.Content = content
	}
	if structuredChanged {
		out.StructuredContent = structured
	}
	return &out
}

// ScrubCallToolResult применяет ту же маску к ответу инструмента вне прокси:
// панель browse отдаёт результат оператору, и инвариант у них один.
func ScrubCallToolResult(res *mcp.CallToolResult, secrets []string) *mcp.CallToolResult {
	return scrubSecrets(res, secrets)
}

// scrubStructured маскирует структурированный ответ на любой глубине:
// строки — по инвентарю секретов и по секретному имени ключа; копия
// аллоцируется только при изменении, форма и типы прочих значений прежние.
func scrubStructured(v any, secrets []string) (any, bool) {
	switch value := v.(type) {
	case map[string]any:
		var out map[string]any
		for key, item := range value {
			masked, changed := scrubStructured(item, secrets)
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
			masked, changed := scrubStructured(item, secrets)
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
		if masked := config.ScrubSecrets(value, secrets); masked != value {
			return masked, true
		}
	}
	return v, false
}
