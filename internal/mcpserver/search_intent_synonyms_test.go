package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

type intentCatalogRow struct {
	Server      string `json:"server"`
	Command     string `json:"command"`
	Description string `json:"description"`
}

func intentLoadCatalog(t *testing.T) []intentCatalogRow {
	t.Helper()
	raw, err := os.ReadFile("testdata/search_catalog.json")
	if err != nil {
		t.Fatalf("read search_catalog.json: %v", err)
	}
	var rows []intentCatalogRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("parse search_catalog.json: %v", err)
	}
	return rows
}

func intentRow(t *testing.T, rows []intentCatalogRow, server, command string) intentCatalogRow {
	t.Helper()
	for _, row := range rows {
		if row.Server == server && row.Command == command {
			return row
		}
	}
	t.Fatalf("testdata has no %s/%s", server, command)
	return intentCatalogRow{}
}

// intentFixtureTools builds a realistic catalog: real serena descriptions come
// from testdata/search_catalog.json; trilium is not present in the snapshot, so
// its descriptions are approximations of the live server; images_prune is a
// real testdata description for the dead/unused-code query (no serena or
// trilium tool describes unused code).
func intentFixtureTools(t *testing.T) map[string][]*mcp.Tool {
	t.Helper()
	rows := intentLoadCatalog(t)
	tools := map[string][]*mcp.Tool{
		"serena": {
			catTool("find_symbol", intentRow(t, rows, "serena", "find_symbol").Description, nil),
			catTool("find_referencing_symbols", intentRow(t, rows, "serena", "find_referencing_symbols").Description, nil),
			catTool("find_declaration", intentRow(t, rows, "serena", "find_declaration").Description, nil),
		},
		"trilium": {
			catTool("get_note", "Get a note's metadata and content by noteId. Returns the note title, type, attributes and body.", nil),
			catTool("move_note", "Move a note to a different parent note or branch.", nil),
			catTool("clone_note", "Clone a note into another parent branch, creating a copy of the note there.", nil),
			catTool("create_note", "Create a new note with a title, body and parent note.", nil),
			catTool("load_skill", "Load a skill with instructions and helper notes for a note-related task.", nil),
		},
		"arcane-mcp": {
			catTool("images_prune", intentRow(t, rows, "arcane-mcp", "images_prune").Description, nil),
		},
	}
	return tools
}

func intentNewManager(t *testing.T, tools map[string][]*mcp.Tool) *Manager {
	t.Helper()
	servers := make([]*config.Server, 0, len(tools))
	for _, name := range []string{"serena", "trilium", "arcane-mcp"} {
		if _, ok := tools[name]; ok {
			servers = append(servers, stdio(name))
		}
	}
	var dials atomic.Int32
	m := New(&config.Config{Servers: servers}, "test", nil)
	m.dial = catFixtureDial(&dials, tools)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func intentDocs(t *testing.T, m *Manager) []catalogDoc {
	t.Helper()
	cfg := m.config()
	docs := make([]catalogDoc, 0)
	for _, srv := range cfg.Servers {
		e := m.find(srv.Name)
		if e == nil {
			continue
		}
		parts := make([]string, 0, 4+len(srv.Tags)+len(srv.Aliases))
		parts = append(parts, srv.Description, srv.Hint)
		parts = append(parts, srv.Tags...)
		parts = append(parts, serverAliases(srv)...)
		alias := strings.Join(parts, " ")
		for _, tool := range e.cachedTools() {
			docs = append(docs, catalogDoc{
				server:       srv.Name,
				tool:         tool,
				nameTokens:   nameTokens(tool.Name),
				descTokens:   queryTokens(tool.Description),
				serverTokens: queryTokens(srv.Name + " " + alias),
			})
		}
	}
	sortCatalogDocs(docs)
	return docs
}

func intentExpectedScores(docs []catalogDoc, tokens, syn []string, phrase string, limit int) []catHitScore {
	fresh := newBM25Corpus(docs)
	hits := make([]searchHit, 0, len(docs))
	for _, doc := range docs {
		raw := fresh.score(tokens, phrase, doc)
		if len(syn) > 0 {
			raw += fresh.score(syn, "", doc) * synonymBoost
		}
		if raw <= 0 {
			continue
		}
		hits = append(hits, hitOf(doc, raw, "bm25"))
	}
	sortSearchHits(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]catHitScore, 0, len(hits))
	for _, h := range hits {
		out = append(out, catHitScore{Server: h.Server, Command: h.CommandName, Kind: h.ScoreKind, Score: h.Score, ScoreRaw: h.ScoreRaw})
	}
	return out
}

func TestSynonymTokensRUAndEN(t *testing.T) {
	english := []string{
		"find symbol",
		"find all callers of a function",
		"dead unused code",
		"read file",
		"create issue",
		"search web",
		"list servers",
		"move note",
		"get note metadata",
		"deploy project",
		"browser evaluate",
		"open pdf",
		"take screenshot",
		"docker container list",
		"query library docs",
		"find references to function",
		"rename symbol",
		"delete file",
		"run command",
		"list resources",
		"read prompt",
		"search logs",
		"clone note",
		"create note",
		"load skill",
		"unused dead functions",
	}
	for _, q := range english {
		tokens := queryTokens(q)
		if syn := synonymTokens(tokens); len(syn) != 0 {
			t.Errorf("English query %q got synonym tokens %v", q, syn)
		}
	}
	if got := synonymTokens(nil); len(got) != 0 {
		t.Errorf("synonymTokens(nil) = %v, want empty", got)
	}

	wantRU := []struct {
		query string
		want  []string
	}{
		{"поиск символа в коде", []string{"definition", "symbol"}},
		{"кто вызывает эту функцию", []string{"caller", "referenc"}},
		{"мёртвый неиспользуемый код", []string{"dead", "unreferenc", "unus"}},
		{"где объявлен символ", []string{"definition", "symbol"}},
	}
	for _, tc := range wantRU {
		tokens := queryTokens(tc.query)
		got := append([]string(nil), synonymTokens(tokens)...)
		sort.Strings(got)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: synonymTokens = %v, want %v", tc.query, got, tc.want)
		}
		for _, tok := range got {
			if _, stop := queryStopWords[tok]; stop {
				t.Errorf("%q: synonym token %q is a stop word", tc.query, tok)
			}
		}
		seen := make(map[string]bool, len(got))
		for _, tok := range got {
			if seen[tok] {
				t.Errorf("%q: duplicate synonym token %q", tc.query, tok)
			}
			seen[tok] = true
		}
	}

	if got := synonymTokens(queryTokens("найди файл в проекте")); len(got) != 0 {
		t.Errorf("words outside the table were translated: %v", got)
	}
	if got := synonymTokens(queryTokens("dead code")); len(got) != 0 {
		t.Errorf("English dead code must not get synonym tokens: %v", got)
	}
}

func TestSynonymScoreContractAndEnglishUnchanged(t *testing.T) {
	tools := intentFixtureTools(t)
	m := intentNewManager(t, tools)
	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "symbol", "limit": 25}); len(catResults(t, out)) == 0 {
		t.Fatalf("warm search found nothing: %v", out)
	}
	docs := intentDocs(t, m)

	english := []string{
		"find symbol",
		"find all callers of a function",
		"dead unused code",
		"read file",
		"create issue",
		"search web",
		"list servers",
		"move note",
		"get note metadata",
		"deploy project",
		"browser evaluate",
		"open pdf",
		"take screenshot",
		"docker container list",
		"query library docs",
		"find references to function",
		"rename symbol",
		"delete file",
		"run command",
		"list resources",
		"read prompt",
		"search logs",
		"clone note",
		"create note",
		"load skill",
		"unused dead functions",
		"get note",
		"move note to parent",
		"prune images",
		"find declaration symbol",
	}
	for _, q := range english {
		tokens := queryTokens(q)
		syn := synonymTokens(tokens)
		if len(syn) != 0 {
			t.Fatalf("English query %q got synonym tokens %v", q, syn)
		}
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
		actual := catScores(t, out)
		expected := intentExpectedScores(docs, tokens, nil, strings.ToLower(q), 25)
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("English query %q changed by synonym layer:\n got=%+v\nwant=%+v", q, actual, expected)
		}
		for _, hit := range actual {
			if hit.Kind != "bm25" || hit.Score != hit.ScoreRaw {
				t.Errorf("English query %q hit has kind=%q score=%v raw=%v", q, hit.Kind, hit.Score, hit.ScoreRaw)
			}
		}
	}

	// RU query with table words: BM25 scale kept, score == score_raw, synonym
	// contribution is positive and visible in JSON, no changed key without lock.
	q := "поиск символа в коде"
	tokens := queryTokens(q)
	syn := synonymTokens(tokens)
	if len(syn) == 0 {
		t.Fatal("RU query produced no synonym tokens")
	}
	out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
	hits := catResults(t, out)
	if len(hits) == 0 {
		t.Fatalf("RU query found nothing")
	}
	var targetDoc *catalogDoc
	var targetHit map[string]any
	for _, hit := range hits {
		if hit["server"] == "serena" && hit["command_name"] == "find_symbol" {
			targetHit = hit
			break
		}
	}
	if targetHit == nil {
		t.Fatalf("RU query top does not include serena/find_symbol: %v", catNames(t, out))
	}
	for i := range docs {
		if docs[i].server == "serena" && docs[i].tool.Name == "find_symbol" {
			targetDoc = &docs[i]
			break
		}
	}
	if targetDoc == nil {
		t.Fatal("find_symbol missing from fixture docs")
	}
	if _, present := targetHit["changed"]; present {
		t.Fatalf("RU search without LockPath must not emit changed: %v", targetHit)
	}
	kind, _ := targetHit["score_kind"].(string)
	rawScore, _ := targetHit["score"].(float64)
	rawRaw, _ := targetHit["score_raw"].(float64)
	if kind != "bm25" || rawScore != rawRaw {
		t.Fatalf("RU hit scale changed: kind=%q score=%v score_raw=%v", kind, rawScore, rawRaw)
	}
	fresh := newBM25Corpus(docs)
	base := fresh.score(tokens, strings.ToLower(q), *targetDoc)
	synScore := fresh.score(syn, "", *targetDoc)
	if synScore <= 0 {
		t.Fatalf("expected positive synonym contribution for find_symbol, got %v", synScore)
	}
	wantHit := hitOf(*targetDoc, base+synScore*synonymBoost, "bm25")
	if rawScore != wantHit.Score || rawRaw != wantHit.ScoreRaw {
		t.Fatalf("RU score = %v/%v, want %v/%v (base=%v syn=%v)", rawScore, rawRaw, wantHit.Score, wantHit.ScoreRaw, base, synScore)
	}
	baseHit := hitOf(*targetDoc, base, "bm25")
	if rawScore <= baseHit.Score {
		t.Fatalf("synonym contribution not visible: score=%v base=%v", rawScore, baseHit.Score)
	}

	// Non-table RU query stays identical to plain BM25.
	q2 := "открой заметку в проекте"
	t2 := queryTokens(q2)
	if len(synonymTokens(t2)) != 0 {
		t.Fatalf("unexpected synonyms for %q: %v", q2, synonymTokens(t2))
	}
	out2, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": q2, "limit": 25})
	if got, want := catScores(t, out2), intentExpectedScores(docs, t2, nil, strings.ToLower(q2), 25); !reflect.DeepEqual(got, want) {
		t.Fatalf("RU query outside table changed:\n got=%+v\nwant=%+v", got, want)
	}
}

func catScoredNames(t *testing.T, out map[string]any) []string {
	t.Helper()
	scores := catScores(t, out)
	lines := make([]string, 0, len(scores))
	for _, s := range scores {
		lines = append(lines, s.Server+"/"+s.Command+"="+strconv.FormatFloat(s.Score, 'f', 3, 64))
	}
	return lines
}

func TestSynonymGoldenRankings(t *testing.T) {
	tools := intentFixtureTools(t)
	m := intentNewManager(t, tools)

	triliumRank := func(t *testing.T, out map[string]any) int {
		t.Helper()
		names := catNames(t, out)
		for i, name := range names {
			if strings.HasPrefix(name, "trilium/") {
				return i
			}
		}
		return len(names)
	}
	rankOf := func(t *testing.T, out map[string]any, want string) int {
		t.Helper()
		for i, name := range catNames(t, out) {
			if name == want {
				return i
			}
		}
		return -1
	}

	t.Run("поиск символа в коде", func(t *testing.T) {
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "поиск символа в коде", "limit": 10})
		t.Logf("RU ranking %q: %v", "поиск символа в коде", catScoredNames(t, out))
		rank := rankOf(t, out, "serena/find_symbol")
		if rank < 0 {
			t.Fatalf("find_symbol not found: %v", catNames(t, out))
		}
		if rank >= triliumRank(t, out) {
			t.Fatalf("find_symbol (rank %d) must outrank trilium notes: %v", rank, catNames(t, out))
		}
		if rank != 0 {
			t.Errorf("find_symbol is not top: %v", catNames(t, out))
		}
	})

	t.Run("кто вызывает эту функцию", func(t *testing.T) {
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "кто вызывает эту функцию", "limit": 10})
		t.Logf("RU ranking %q: %v", "кто вызывает эту функцию", catScoredNames(t, out))
		rank := rankOf(t, out, "serena/find_referencing_symbols")
		if rank < 0 {
			t.Fatalf("find_referencing_symbols not found: %v", catNames(t, out))
		}
		if rank >= triliumRank(t, out) {
			t.Fatalf("find_referencing_symbols must outrank trilium notes: %v", catNames(t, out))
		}
		if rank != 0 {
			t.Errorf("find_referencing_symbols is not top: %v", catNames(t, out))
		}
	})

	t.Run("мёртвый неиспользуемый код", func(t *testing.T) {
		out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "мёртвый неиспользуемый код", "limit": 10})
		t.Logf("RU ranking %q: %v", "мёртвый неиспользуемый код", catScoredNames(t, out))
		names := catNames(t, out)
		if len(names) == 0 {
			t.Fatalf("dead-code query found nothing")
		}
		rank := rankOf(t, out, "arcane-mcp/images_prune")
		if rank < 0 {
			t.Fatalf("unused-tool description not found: %v", names)
		}
		if rank >= triliumRank(t, out) {
			t.Fatalf("unused-tool hit must outrank trilium notes: %v", names)
		}
	})
}
