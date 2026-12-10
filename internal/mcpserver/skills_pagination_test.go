package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// Страницы идут группами: свои по URI, затем чужие по URI; курсор — base64
// последнего ключа группа+URI (skillPageKey); битый курсор — invalid params,
// дубли URI — ошибка, как у SDK.
func TestPaginateSkillEntries(t *testing.T) {
	entries := []skillEntry{
		{URI: "skill://mcprig/a/SKILL.md"},
		{URI: "skill://mcprig/b/SKILL.md"},
		{URI: "skill://mcprig/c/SKILL.md"},
	}
	page, next, err := paginateSkillEntries(entries, "", 2)
	if err != nil || len(page) != 2 || page[0].URI != entries[0].URI || page[1].URI != entries[1].URI {
		t.Fatalf("page1 = %v, %q, %v", page, next, err)
	}
	last, err := base64.RawURLEncoding.DecodeString(next)
	if err != nil || string(last) != skillPageKey(entries[1]) {
		t.Fatalf("cursor = %q (%q), %v, want %q", next, last, err, skillPageKey(entries[1]))
	}
	page, next, err = paginateSkillEntries(entries, next, 2)
	if err != nil || len(page) != 1 || page[0].URI != entries[2].URI || next != "" {
		t.Fatalf("page2 = %v, %q, %v", page, next, err)
	}

	// Пустой каталог — пустая страница, а не nil.
	page, next, err = paginateSkillEntries(nil, "", 0)
	if err != nil || page == nil || len(page) != 0 || next != "" {
		t.Fatalf("empty = %v, %q, %v", page, next, err)
	}

	// Курсор вне формата — invalid params, клиент должен видеть причину.
	_, _, err = paginateSkillEntries(entries, "!!!", 2)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("bad cursor error = %v, want invalid params", err)
	}

	// Дубль ключа — ошибка каталога.
	dup := []skillEntry{{URI: "skill://mcprig/a/SKILL.md"}, {URI: "skill://mcprig/a/SKILL.md"}}
	if _, _, err := paginateSkillEntries(dup, "", 2); err == nil {
		t.Fatal("дубль URI прошёл без ошибки")
	}

	// pageSize 0 — mcp.DefaultPageSize (1000).
	many := make([]skillEntry, 0, mcp.DefaultPageSize+1)
	for i := range mcp.DefaultPageSize + 1 {
		many = append(many, skillEntry{URI: fmt.Sprintf("skill://mcprig/s-%04d/SKILL.md", i)})
	}
	page, next, err = paginateSkillEntries(many, "", 0)
	if err != nil || len(page) != mcp.DefaultPageSize || next == "" {
		t.Fatalf("default page = %d, %q, %v", len(page), next, err)
	}

	// Смешанный вход: own-URI лексикографически больше downstream, но группа
	// own идёт первой; обход по одной записи проверяет курсор на границе групп.
	t.Run("own group first", func(t *testing.T) {
		mixed := []skillEntry{
			{URI: "skill://mcprig/alpha/notes/SKILL.md"}, // downstream
			{URI: "skill://mcprig/zeta/SKILL.md"},        // own
			{URI: "skill://mcprig/mu/SKILL.md"},          // own
			{URI: "skill://mcprig/west/notes/SKILL.md"},  // downstream
		}
		want := []string{
			"skill://mcprig/mu/SKILL.md",
			"skill://mcprig/zeta/SKILL.md",
			"skill://mcprig/alpha/notes/SKILL.md",
			"skill://mcprig/west/notes/SKILL.md",
		}
		cursor := ""
		var got []string
		for pages := 0; ; pages++ {
			page, next, err := paginateSkillEntries(mixed, cursor, 1)
			if err != nil {
				t.Fatalf("page %d: %v", pages, err)
			}
			if len(page) != 1 {
				t.Fatalf("page %d = %v, want one entry", pages, page)
			}
			got = append(got, page[0].URI)
			if next == "" {
				break
			}
			cursor = next
			if pages > len(mixed) {
				t.Fatal("walk did not terminate")
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("order = %v, want %v", got, want)
		}
	})
}

// Больше 1000 скиллов в own-snapshot: обход nextCursor достигает каждого URI,
// каждая страница несёт cache hints.
func TestSkillsListPaginationOwnSnapshot(t *testing.T) {
	const total = mcp.DefaultPageSize + 5
	entries := make([]skillEntry, 0, total)
	for i := range total {
		name := fmt.Sprintf("s-%05d", i)
		entries = append(entries, newSkillEntry(t, name, map[string][]byte{
			skillFileName: skillMarkdown(name, "Skill "+name+"."),
		}))
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, &mcp.ServerOptions{
		Capabilities: skillsCapabilities(),
	})
	registerSkills(s, func() []skillEntry { return entries }, nil)
	cs := skillsClient(t, s)

	var uris []string
	cursor := ""
	pages := 0
	for {
		res, err := skills.ListPage(context.Background(), cs, &skills.ListSkillsParams{Cursor: cursor}, nil)
		if err != nil {
			t.Fatalf("skills/list page %d: %v", pages, err)
		}
		if res.TTLMs != skillTTLMs || res.CacheScope != skillCacheScope {
			t.Fatalf("страница %d без cache hints: %+v", pages, res.Cacheable)
		}
		for _, sk := range res.Skills {
			uris = append(uris, sk.URI)
		}
		pages++
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
		if pages > 3 {
			t.Fatal("обход страниц не завершился за 3 страницы")
		}
	}
	if pages != 2 || len(uris) != total {
		t.Fatalf("страниц %d, URI %d, want 2 и %d", pages, len(uris), total)
	}
	slices.Sort(uris)
	if len(slices.Compact(slices.Clone(uris))) != total {
		t.Fatal("обход вернул дубли URI")
	}
}

// Потолок на сервер оставляет маркер _meta.skipped на каждой странице, а не
// только на первой.
func TestSkillsListCapMarkerOnEveryPage(t *testing.T) {
	big, bigFiles := manySkills(t, "skill://west", skillMaxServerSkills+1)
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west": {pages: [][]downstream.SkillManifest{big}, files: bigFiles},
	})
	cs := skillsClient(t, m.Server())
	want := len(m.skillSnapshot()) + skillMaxServerSkills

	first, err := skills.ListPage(context.Background(), cs, nil, nil)
	if err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	if len(first.Skills) != mcp.DefaultPageSize || first.NextCursor == "" {
		t.Fatalf("первая страница = %d, next %q", len(first.Skills), first.NextCursor)
	}
	if !hasCapMarker(t, first) {
		t.Fatalf("на первой странице нет маркера потолка: %+v", metaSkills(t, first))
	}
	second, err := skills.ListPage(context.Background(), cs,
		&skills.ListSkillsParams{Cursor: first.NextCursor}, nil)
	if err != nil {
		t.Fatalf("skills/list page 2: %v", err)
	}
	if got := len(first.Skills) + len(second.Skills); got != want || second.NextCursor != "" {
		t.Fatalf("обход = %d скиллов, next %q, want %d", got, second.NextCursor, want)
	}
	if !hasCapMarker(t, second) {
		t.Fatalf("на второй странице нет маркера потолка: %+v", metaSkills(t, second))
	}
}

func hasCapMarker(t *testing.T, res *skills.ListSkillsResult) bool {
	t.Helper()
	for _, skip := range metaSkills(t, res).Skipped {
		if skip.Server == "west" && strings.Contains(skip.Reason, "more than 1024") {
			return true
		}
	}
	return false
}
