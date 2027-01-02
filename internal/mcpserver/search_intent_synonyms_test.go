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
		{"поиск символа в коде", []string{"find", "search", "symbol"}},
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

	// trilium descriptions are approximate and absent from this RU hit set;
	// the guard checks serena/arcane-mcp target ranking and synonymBoost's
	// non-zero effect (synonymBoost = 0 leaves no RU hits and fails top-1).
	cases := []struct {
		query string
		top   string
	}{
		{"поиск символа в коде", "serena/find_symbol"},
		{"кто вызывает эту функцию", "serena/find_referencing_symbols"},
		{"мёртвый неиспользуемый код", "arcane-mcp/images_prune"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": tc.query, "limit": 10})
			t.Logf("RU ranking %q: %v", tc.query, catScoredNames(t, out))
			names := catNames(t, out)
			if len(names) == 0 {
				t.Fatalf("%q found nothing", tc.query)
			}
			if names[0] != tc.top {
				t.Fatalf("%q top-1 = %q, want %q (all=%v)", tc.query, names[0], tc.top, names)
			}
		})
	}
}

// TestSynonymQueryContractSanity checks the synonym layer contract over mixed
// RU/EN queries: BM25 scale preserved, score == score_raw in JSON and struct,
// no duplicate hits, no changed key without a lock, RU table words add a
// positive synonymBoost contribution and non-table/EN queries stay plain BM25.
// No absolute score constants are pinned; expectations are recomputed from the
// fresh BM25 corpus.
func TestSynonymQueryContractSanity(t *testing.T) {
	tools := intentFixtureTools(t)
	m := intentNewManager(t, tools)
	if out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "symbol", "limit": 25}); len(catResults(t, out)) == 0 {
		t.Fatalf("warm search found nothing: %v", out)
	}
	if m.LockPath != "" {
		t.Fatalf("fixture must not have LockPath, got %q", m.LockPath)
	}
	docs := intentDocs(t, m)
	fresh := newBM25Corpus(docs)

	queries := []string{
		"поиск символа в коде",
		"кто вызывает эту функцию",
		"мёртвый неиспользуемый код",
		"ссылки на символ",
		"определение символа",
		"найди определение символа",
		"переименуй символ",
		"сайты список",
		"список сайтов",
		"сайты список WAF host list",
		"открой заметку в проекте",
		"find symbol",
		"dead unused code",
		"find all callers of a function",
		"get note metadata",
		"prune images",
	}
	for _, q := range queries {
		tokens := queryTokens(q)
		syn := synonymTokens(tokens)
		out, raw := catSearchMap(t, m, context.Background(), map[string]any{"query": q, "limit": 25})
		hits := catResults(t, out)
		t.Logf("query %q tokens=%v syn=%v hits=%d", q, tokens, syn, len(hits))
		for i, h := range hits {
			if i >= 3 {
				break
			}
			t.Logf("  #%d %v/%v score=%v raw=%v kind=%v", i+1, h["server"], h["command_name"], h["score"], h["score_raw"], h["score_kind"])
		}

		var parsed searchOut
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("query %q: JSON answer: %v", q, err)
		}
		if len(parsed.Results) != len(hits) {
			t.Fatalf("query %q: JSON hits=%d map hits=%d", q, len(parsed.Results), len(hits))
		}
		seen := make(map[string]bool, len(hits))
		for i, hit := range hits {
			server, _ := hit["server"].(string)
			command, _ := hit["command_name"].(string)
			key := server + "/" + command
			if server == "" || command == "" {
				t.Fatalf("query %q: hit #%d lacks server/command_name: %v", q, i+1, hit)
			}
			if seen[key] {
				t.Errorf("query %q: duplicate hit %s", q, key)
			}
			seen[key] = true
			if _, present := hit["changed"]; present {
				t.Errorf("query %q: hit %s has changed without LockPath", q, key)
			}
			kind, _ := hit["score_kind"].(string)
			score, hasScore := hit["score"].(float64)
			scoreRaw, hasRaw := hit["score_raw"].(float64)
			if kind != "bm25" || !hasScore || !hasRaw || score != scoreRaw {
				t.Errorf("query %q: hit %s score_kind=%q score=%v(%v) score_raw=%v(%v)", q, key, kind, score, hasScore, scoreRaw, hasRaw)
			}
			if i < len(parsed.Results) {
				ph := parsed.Results[i]
				if ph.ScoreKind != "bm25" || ph.Score != ph.ScoreRaw {
					t.Errorf("query %q: hit %s struct score_kind=%q score=%v score_raw=%v", q, key, ph.ScoreKind, ph.Score, ph.ScoreRaw)
				}
			}
		}

		expected := intentExpectedScores(docs, tokens, syn, strings.ToLower(q), 25)
		actual := catScores(t, out)
		if !reflect.DeepEqual(actual, expected) {
			t.Errorf("query %q: scores diverge from formula (syn=%v):\n got=%+v\nwant=%+v", q, syn, actual, expected)
		}

		if len(syn) == 0 {
			// Non-table RU and EN queries: plain BM25, no synonym pass.
			if len(actual) != len(expected) {
				t.Errorf("query %q: result count %d, want %d", q, len(actual), len(expected))
			}
			continue
		}
		if len(hits) == 0 {
			t.Errorf("query %q: RU table query found nothing (syn=%v)", q, syn)
			continue
		}
		visible := false
		for _, hit := range hits {
			server := hit["server"].(string)
			command := hit["command_name"].(string)
			var doc *catalogDoc
			for j := range docs {
				if docs[j].server == server && docs[j].tool.Name == command {
					doc = &docs[j]
					break
				}
			}
			if doc == nil {
				t.Fatalf("query %q: hit %s/%s missing from fixture docs", q, server, command)
			}
			base := fresh.score(tokens, strings.ToLower(q), *doc)
			synScore := fresh.score(syn, "", *doc)
			if synScore <= 0 {
				continue
			}
			baseHit := hitOf(*doc, base, "bm25")
			score := numberOrZero(hit, "score")
			if score <= baseHit.Score {
				t.Errorf("query %q: hit %s/%s synonymBoost not visible: score=%v base=%v syn=%v", q, server, command, score, baseHit.Score, synScore)
				continue
			}
			visible = true
		}
		if !visible {
			t.Errorf("query %q: no hit received positive synonymBoost contribution (syn=%v)", q, syn)
		}
	}
}

// TestSynonymSamwafAliasMechanism: "сайты список" is outside the synonym
// table. A server that declares Russian domain words in its config (aliases)
// is found through aliasOf/BM25F alone; without them the same query matches
// nothing, so the table stays limited to its checked word forms.
func TestSynonymSamwafAliasMechanism(t *testing.T) {
	for _, q := range []string{"сайты список", "список сайтов"} {
		if got := synonymTokens(queryTokens(q)); len(got) != 0 {
			t.Fatalf("%q must stay outside the synonym table, got %v", q, got)
		}
	}
	hostTool := catTool("samwaf_host_list", "List websites (hosts) configured in SamWaf.", nil)

	aliased := stdio("samwaf")
	aliased.Aliases = []string{"сайты", "waf"}
	var dials atomic.Int32
	m := New(&config.Config{Servers: []*config.Server{aliased}}, "test", nil)
	m.dial = catFixtureDial(&dials, map[string][]*mcp.Tool{"samwaf": {hostTool}})
	t.Cleanup(func() { _ = m.Close() })

	out, _ := catSearchMap(t, m, context.Background(), map[string]any{"query": "сайты список", "limit": 5})
	names := catNames(t, out)
	if len(names) == 0 || names[0] != "samwaf/samwaf_host_list" {
		t.Fatalf("\"сайты список\" with Russian server alias: got %v, want samwaf/samwaf_host_list first", names)
	}

	plain := stdio("samwaf")
	var plainDials atomic.Int32
	m2 := New(&config.Config{Servers: []*config.Server{plain}}, "test", nil)
	m2.dial = catFixtureDial(&plainDials, map[string][]*mcp.Tool{"samwaf": {hostTool}})
	t.Cleanup(func() { _ = m2.Close() })
	out, _ = catSearchMap(t, m2, context.Background(), map[string]any{"query": "сайты список", "limit": 5})
	if names := catNames(t, out); len(names) != 0 {
		t.Fatalf("\"сайты список\" without Russian server words must stay empty (no table expansion), got %v", names)
	}
}
