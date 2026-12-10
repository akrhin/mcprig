package mcpserver

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// paginate — копия SDK-хелпера из extensions/skills/pagination.go (основной
// модуль, v1.9.1): хелпер не экспортирован, а формат курсора — часть контракта
// skills/list. Семантику SDK повторяем один в один (порядок по ключу,
// base64.RawURLEncoding, ошибки, pageSize 0), но payload ключа свой: групповой
// префикс плюс URI (см. skillPageKey), потому что свои скиллы идут перед чужими.
// Для клиента курсор непрозрачен.
func paginate[T any](items []T, cursor string, pageSize int, key func(T) string) ([]T, string, error) {
	if pageSize < 0 {
		return nil, "", fmt.Errorf("skills: invalid page size %d", pageSize)
	}
	if pageSize == 0 {
		pageSize = mcp.DefaultPageSize
	}
	cmp := func(a, b T) int { return strings.Compare(key(a), key(b)) }
	// Уже упорядоченный каталог — обычный случай: проверка без выделения памяти.
	if !slices.IsSortedFunc(items, cmp) {
		items = slices.Clone(items)
		slices.SortFunc(items, cmp)
	}
	for i, item := range items {
		uri := key(item)
		if uri == "" || i > 0 && uri == key(items[i-1]) {
			return nil, "", fmt.Errorf("skills: missing or duplicate pagination key %q", uri)
		}
	}
	start := 0
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(decoded) == 0 {
			return nil, "", skillInvalidParams("invalid cursor")
		}
		// Продолжаем с первого ключа после курсора.
		last := string(decoded)
		var found bool
		start, found = slices.BinarySearchFunc(items, last, func(item T, last string) int {
			return strings.Compare(key(item), last)
		})
		if found {
			start++
		}
	}
	end := min(start+pageSize, len(items))
	page := slices.Clone(items[start:end])
	if page == nil {
		page = []T{}
	}
	if end == len(items) {
		return page, "", nil
	}
	next := base64.RawURLEncoding.EncodeToString([]byte(key(items[end-1])))
	return page, next, nil
}

// paginateSkillEntries — одна страница каталога скиллов: свои по URI, затем
// нижестоящие по URI.
func paginateSkillEntries(items []skillEntry, cursor string, pageSize int) ([]skillEntry, string, error) {
	return paginate(items, cursor, pageSize, skillPageKey)
}

// skillPageKey — ключ пагинации: группа (0 — свои, 1 — нижестоящие), затем URI.
// Префикс группы нужен, чтобы бинарный поиск по курсору не терял границу групп.
func skillPageKey(entry skillEntry) string {
	group := "1\x00"
	if u, ok := parseSkillURI(entry.URI); ok && u.server == "" {
		group = "0\x00"
	}
	return group + entry.URI
}

// skillInvalidParams — ошибка invalid params, как у SDK: AddHandlers сохраняет
// код *jsonrpc.Error, клиент видит причину, а не internal error.
func skillInvalidParams(message string) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: message}
}
