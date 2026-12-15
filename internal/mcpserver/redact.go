package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/oauth"
)

// serverSecrets — секреты сервера: env и заголовки с «секретным» именем.
func serverSecrets(srv *config.Server) []string { return srv.Secrets() }

// allSecrets — объединение секретов всех серверов набора: мета-вызов не
// привязан к одной записи, а его ошибка (сессия апстрима) может нести чужой
// ключ.
func (m *Manager) allSecrets() []string {
	var out []string
	for _, e := range m.allEntries() {
		out = append(out, e.secretList()...)
	}
	return out
}

// maxTokenGenerations — сколько последних пар OAuth-токенов записи держим в
// маске: ответ вызова, ушедшего до refresh, может прийти со старым токеном.
const maxTokenGenerations = 4

// entrySecrets — неизменяемый снимок статических секретов и OAuth-привязки.
type entrySecrets struct {
	base  []string
	store *oauth.Store
	key   string
}

type oauthTokenPair struct {
	access  string
	refresh string
}

// recordTokens запоминает текущую пару OAuth-токенов до начала ожидания вниз:
// пока вызов висит, соседний refresh может подменить токен в хранилище, и
// ответ со старым токеном обязан остаться замаскированным.
func (e *entry) recordTokens() {
	snap := e.secrets.Load()
	if snap == nil || snap.store == nil || snap.key == "" {
		return
	}
	tok, ok := snap.store.Load(snap.key)
	if !ok {
		return
	}
	pair := oauthTokenPair{access: tok.AccessToken, refresh: tok.RefreshToken}
	if pair.access == "" && pair.refresh == "" {
		return
	}
	e.tokenMu.Lock()
	e.rememberTokensLocked(snap.key, pair)
	e.tokenMu.Unlock()
}

// rememberTokensLocked кладёт пару в начало ограниченной истории записи.
// Повтор той же пары не плодит дубль; смена key (привязка другой записи)
// начинает историю заново.
func (e *entry) rememberTokensLocked(key string, pair oauthTokenPair) {
	if key != "" && e.tokenKey != key {
		e.tokenKey = key
		e.tokenHistory = nil
	}
	if pair.access == "" && pair.refresh == "" {
		return
	}
	if len(e.tokenHistory) > 0 && e.tokenHistory[0] == pair {
		return
	}
	next := make([]oauthTokenPair, 0, len(e.tokenHistory)+1)
	next = append(next, pair)
	for _, p := range e.tokenHistory {
		if p != pair {
			next = append(next, p)
		}
	}
	if len(next) > maxTokenGenerations {
		next = next[:maxTokenGenerations]
	}
	e.tokenHistory = next
}

// rememberClientSecretLocked держит последние поколения OAuth clientSecret:
// после reload коннектор мог ещё использовать прежний секрет, пока снимок уже
// знает новый, и старый не должен утечь.
func (e *entry) rememberClientSecretLocked(secret string) {
	if secret == "" {
		return
	}
	next := make([]string, 0, len(e.clientSecrets)+1)
	next = append(next, secret)
	for _, s := range e.clientSecrets {
		if s != secret {
			next = append(next, s)
		}
	}
	if len(next) > maxTokenGenerations {
		next = next[:maxTokenGenerations]
	}
	e.clientSecrets = next
}

// secretList — снимок секретов сервера на момент вызова: env, заголовки,
// clientSecret (текущий и предыдущие поколения) и текущая пара OAuth-токенов
// вместе с историей. История всегда попадает в результат, даже если токен
// сейчас пуст, удалён или OAuth выключен: вызов, начатый раньше, ещё может
// принести старый токен. Токены читаются из хранилища best-effort на каждую
// маскировку, поэтому refresh учитывается сразу и без гонок.
func (e *entry) secretList() []string {
	snap := e.secrets.Load()
	if snap == nil {
		return nil
	}
	var pair oauthTokenPair
	hasPair, key := false, ""
	if snap.store != nil && snap.key != "" {
		if tok, ok := snap.store.Load(snap.key); ok {
			pair = oauthTokenPair{access: tok.AccessToken, refresh: tok.RefreshToken}
			hasPair = pair.access != "" || pair.refresh != ""
			key = snap.key
		}
	}
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	if hasPair {
		e.rememberTokensLocked(key, pair)
	}
	out := make([]string, 0, len(snap.base)+len(e.clientSecrets)+2*len(e.tokenHistory))
	seen := make(map[string]struct{}, cap(out))
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, s := range snap.base {
		add(s)
	}
	for _, s := range e.clientSecrets {
		add(s)
	}
	for _, p := range e.tokenHistory {
		add(p.access)
		add(p.refresh)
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
