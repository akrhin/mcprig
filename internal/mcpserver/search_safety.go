package mcpserver

import (
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// searchNoMatchHint объясняет пустую выдачу в стиле ошибок search_tools.
const searchNoMatchHint = "поиск идёт по английским именам и описаниям инструментов; добавьте английские ключевые слова (например, host list, dry run) или сузьте поиск параметром server"

// searchNoMatchReadOnlyHint объясняет пустую выдачу с read_only:true, не
// повторяя сырой запрос: фильтр оставляет только явные readOnlyHint=true.
const searchNoMatchReadOnlyHint = "read_only:true оставляет только инструменты с явным readOnlyHint:true от апстрима; повторите запрос без read_only или проверьте сервер через list_commands"

// searchSafeMarkers — фразы запроса о безопасной проверке без побочных эффектов.
var searchSafeMarkers = []string{
	"dry run", "dry-run", "without affecting", "without changing", "without modifying",
	"read only", "read-only", "safe", "simulate", "sandbox",
}

// safeIntent сообщает, просит ли запрос безопасную проверку: такие запросы
// ставят инструменты с destructiveHint=true после остальных.
func safeIntent(query string) bool {
	q := strings.ToLower(query)
	for _, marker := range searchSafeMarkers {
		if hasWord(q, marker) {
			return true
		}
	}
	return false
}

// preferSafeHits стабильно переносит деструктивные хиты в конец, сохраняя
// взаимный порядок групп и все поля score.
func preferSafeHits(hits []searchHit) {
	if len(hits) < 2 {
		return
	}
	out := make([]searchHit, 0, len(hits))
	var destructive []searchHit
	for _, h := range hits {
		if h.DestructiveHint != nil && *h.DestructiveHint {
			destructive = append(destructive, h)
		} else {
			out = append(out, h)
		}
	}
	out = append(out, destructive...)
	copy(hits, out)
}

// filterReadOnlyHits оставляет хиты с явным readOnlyHint=true; nil и
// отсутствие аннотаций — default-deny. Применяется к пулу после BM25/dense/
// rerank и до limit, чтобы кэш векторов не зависел от фильтра.
func filterReadOnlyHits(hits []searchHit) []searchHit {
	out := make([]searchHit, 0, len(hits))
	for _, h := range hits {
		if h.ReadOnlyHint != nil && *h.ReadOnlyHint {
			out = append(out, h)
		}
	}
	return out
}

// toolHints переносит аннотации апстрима в ответ: без аннотаций оба nil
// (JSON null), readOnlyHint никогда не выдумывается.
func toolHints(tool *mcp.Tool) (readOnly, destructive *bool) {
	if tool == nil || tool.Annotations == nil {
		return nil, nil
	}
	ro := tool.Annotations.ReadOnlyHint
	return &ro, tool.Annotations.DestructiveHint
}
