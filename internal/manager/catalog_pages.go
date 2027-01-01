package manager

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// maxPages — тот же предел обхода страниц каталога, что у прокси
// (internal/mcpserver/entry.go): зациклившийся сервер не должен вешать
// открытие просмотра и probe.
const maxPages = 20

// maxBrowseCursorLen — предел длины nextCursor: огромный курсор не должен
// уходить в следующий запрос и раздувать текст ошибки.
const maxBrowseCursorLen = 4096

// shortCursor укорачивает курсор для эха в ошибке: длинный nextCursor может
// нести токен, а его полный повтор раздувает текст ошибки. Вызывающий обязан
// скрабить курсор ДО обрезки: иначе первые 64 руны длинного секрета уйдут в
// ошибку нетронутыми.
func shortCursor(s string) string {
	if len([]rune(s)) <= 64 {
		return s
	}
	return string([]rune(s)[:64]) + "…"
}

// echoCursor — курсор для эха в ошибке: сначала маска секретов, потом обрезка.
func echoCursor(next string, secrets []string) string {
	return shortCursor(config.ScrubSecrets(next, secrets))
}

// pageListError оборачивает ошибку листинга: на первой странице method not
// found — легальный отказ (ошибка остаётся разворачиваемой), а на следующих
// нет — иначе fillView и probe приняли бы битый сервер за пустой каталог.
func pageListError(method string, page int, err error) error {
	if page == 0 {
		return fmt.Errorf("%s: %w", method, err)
	}
	if methodNotFound(err) {
		return errors.New(method + ": страница " + strconv.Itoa(page+1) + ": " + err.Error())
	}
	return fmt.Errorf("%s: страница %d: %w", method, page+1, err)
}

// listAllBrowseTools читает все страницы tools/list. Повтор курсора и
// превышение maxPages — ошибка: частичный каталог нельзя выдавать за полный.
func listAllBrowseTools(ctx context.Context, sess *mcp.ClientSession, secrets []string) ([]*mcp.Tool, error) {
	var tools []*mcp.Tool
	cursor := ""
	visited := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		res, err := sess.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, pageListError("tools/list", page, err)
		}
		tools = append(tools, res.Tools...)
		next := res.NextCursor
		if next == "" {
			return tools, nil
		}
		if len(next) > maxBrowseCursorLen {
			return nil, fmt.Errorf("tools/list: страница %d: слишком длинный nextCursor (> %d байт) — каталог неполон", page+1, maxBrowseCursorLen)
		}
		if next == cursor || visited[next] {
			return nil, fmt.Errorf("tools/list: курсор %q повторился — каталог неполон", echoCursor(next, secrets))
		}
		visited[next] = true
		cursor = next
	}
	return nil, fmt.Errorf("tools/list: больше %d страниц — каталог неполон", maxPages)
}

// listAllBrowseResources читает все страницы resources/list с теми же
// правилами остановки, что listAllBrowseTools.
func listAllBrowseResources(ctx context.Context, sess *mcp.ClientSession, secrets []string) ([]*mcp.Resource, error) {
	var out []*mcp.Resource
	cursor := ""
	visited := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		res, err := sess.ListResources(ctx, &mcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return nil, pageListError("resources/list", page, err)
		}
		out = append(out, res.Resources...)
		next := res.NextCursor
		if next == "" {
			return out, nil
		}
		if len(next) > maxBrowseCursorLen {
			return nil, fmt.Errorf("resources/list: страница %d: слишком длинный nextCursor (> %d байт) — каталог неполон", page+1, maxBrowseCursorLen)
		}
		if next == cursor || visited[next] {
			return nil, fmt.Errorf("resources/list: курсор %q повторился — каталог неполон", echoCursor(next, secrets))
		}
		visited[next] = true
		cursor = next
	}
	return nil, fmt.Errorf("resources/list: больше %d страниц — каталог неполон", maxPages)
}

// listAllBrowsePrompts читает все страницы prompts/list с теми же правилами
// остановки, что listAllBrowseTools.
func listAllBrowsePrompts(ctx context.Context, sess *mcp.ClientSession, secrets []string) ([]*mcp.Prompt, error) {
	var out []*mcp.Prompt
	cursor := ""
	visited := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		res, err := sess.ListPrompts(ctx, &mcp.ListPromptsParams{Cursor: cursor})
		if err != nil {
			return nil, pageListError("prompts/list", page, err)
		}
		out = append(out, res.Prompts...)
		next := res.NextCursor
		if next == "" {
			return out, nil
		}
		if len(next) > maxBrowseCursorLen {
			return nil, fmt.Errorf("prompts/list: страница %d: слишком длинный nextCursor (> %d байт) — каталог неполон", page+1, maxBrowseCursorLen)
		}
		if next == cursor || visited[next] {
			return nil, fmt.Errorf("prompts/list: курсор %q повторился — каталог неполон", echoCursor(next, secrets))
		}
		visited[next] = true
		cursor = next
	}
	return nil, fmt.Errorf("prompts/list: больше %d страниц — каталог неполон", maxPages)
}
