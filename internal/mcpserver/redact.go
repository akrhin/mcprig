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
// ответ маскируется на верхнем уровне: ключ в плоском объекте не уходит, а
// вложенные структуры не трогаем, чтобы не менять форму результата.
func scrubSecrets(res *mcp.CallToolResult, secrets []string) *mcp.CallToolResult {
	if res == nil || len(secrets) == 0 {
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

// scrubStructured маскирует строки верхнего уровня структурированного ответа
// (map[string]any или []any): глубже не ходим, чтобы не ломать форму, которую
// клиент разбирает по схеме.
func scrubStructured(v any, secrets []string) (any, bool) {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		changed := false
		for key, item := range value {
			if text, ok := item.(string); ok {
				if masked := config.ScrubSecrets(text, secrets); masked != text {
					out[key] = masked
					changed = true
					continue
				}
			}
			out[key] = item
		}
		if !changed {
			return v, false
		}
		return out, true
	case []any:
		out := make([]any, len(value))
		changed := false
		for i, item := range value {
			if text, ok := item.(string); ok {
				if masked := config.ScrubSecrets(text, secrets); masked != text {
					out[i] = masked
					changed = true
					continue
				}
			}
			out[i] = item
		}
		if !changed {
			return v, false
		}
		return out, true
	}
	return v, false
}
