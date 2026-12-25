package mcpserver

import (
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// searchNoMatchHint объясняет пустую выдачу в стиле ошибок search_tools.
const searchNoMatchHint = "поиск идёт по английским именам и описаниям инструментов; добавьте английские ключевые слова (например, host list, dry run) или сузьте поиск параметром server"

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

// readOnlyAdvertised — только явный readOnlyHint=true от апстрима считается.
func readOnlyAdvertised(doc catalogDoc) bool {
	return doc.tool != nil && doc.tool.Annotations != nil && doc.tool.Annotations.ReadOnlyHint
}

// filterReadOnly оставляет инструменты с явным readOnlyHint=true; отсутствие
// аннотаций — default-deny.
func filterReadOnly(docs []catalogDoc) []catalogDoc {
	out := make([]catalogDoc, 0, len(docs))
	for _, doc := range docs {
		if readOnlyAdvertised(doc) {
			out = append(out, doc)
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
