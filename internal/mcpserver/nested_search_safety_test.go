package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Вложенный каталог несёт аннотации апстрима: nestedDocsFromPaths сохраняет
// их в mcp.Tool, а hitOf/toolHints отдают честные указатели.
func TestNestedDocsFromPathsCarriesAnnotations(t *testing.T) {
	byServer := map[string]json.RawMessage{
		"root/child": json.RawMessage(`[
			{"name":"owasp_dry_run","description":"Dry run","annotations":{"title":"Dry run title","readOnlyHint":true,"destructiveHint":false}},
			{"command":"owasp_rule_toggle","description":"Toggle","annotations":{"title":"Toggle title","readOnlyHint":false,"destructiveHint":true}},
			{"name":"plain","description":"Plain"}
		]`),
	}
	docs, errs := nestedDocsFromPaths([]string{"root/child"}, byServer)
	if len(errs) != 0 || len(docs) != 3 {
		t.Fatalf("docs=%d errs=%v, want 3 docs without errors", len(docs), errs)
	}
	dry, toggle, plain := docs[0], docs[1], docs[2]
	if dry.Child != "root/child" || dry.Tool.Name != "owasp_dry_run" {
		t.Fatalf("dry doc = %+v", dry)
	}
	if a := dry.Tool.Annotations; a == nil || a.Title != "Dry run title" || !a.ReadOnlyHint ||
		a.DestructiveHint == nil || *a.DestructiveHint {
		t.Fatalf("dry annotations lost: %+v", dry.Tool.Annotations)
	}
	if ro, dest := toolHints(dry.Tool); ro == nil || !*ro || dest == nil || *dest {
		t.Fatalf("dry toolHints = %v / %v, want true / false", ro, dest)
	}
	if toggle.Tool.Name != "owasp_rule_toggle" || toggle.Tool.Annotations == nil ||
		toggle.Tool.Annotations.Title != "Toggle title" || toggle.Tool.Annotations.ReadOnlyHint ||
		toggle.Tool.Annotations.DestructiveHint == nil || !*toggle.Tool.Annotations.DestructiveHint {
		t.Fatalf("toggle annotations lost: %+v / %+v", toggle.Tool, toggle.Tool.Annotations)
	}
	if ro, dest := toolHints(toggle.Tool); ro == nil || *ro || dest == nil || !*dest {
		t.Fatalf("toggle toolHints = %v / %v, want false / true", ro, dest)
	}
	if plain.Tool.Annotations != nil {
		t.Fatalf("plain tool without annotations must stay nil: %+v", plain.Tool.Annotations)
	}
	if ro, dest := toolHints(plain.Tool); ro != nil || dest != nil {
		t.Fatalf("plain toolHints = %v / %v, want nil / nil", ro, dest)
	}

	catalog := []catalogDoc{
		nestedCatalogDoc(dry.Child, dry.Tool, "root/child server"),
		nestedCatalogDoc(toggle.Child, toggle.Tool, "root/child server"),
		nestedCatalogDoc(plain.Child, plain.Tool, "root/child server"),
	}
	hits := []searchHit{
		hitOf(catalog[1], 9, "bm25"),
		hitOf(catalog[0], 5, "bm25"),
		hitOf(catalog[2], 4, "bm25"),
	}
	if hits[0].ReadOnlyHint == nil || *hits[0].ReadOnlyHint ||
		hits[0].DestructiveHint == nil || !*hits[0].DestructiveHint {
		t.Fatalf("toggle hit lost hints: %+v", hits[0])
	}
	if hits[1].ReadOnlyHint == nil || !*hits[1].ReadOnlyHint ||
		hits[1].DestructiveHint == nil || *hits[1].DestructiveHint {
		t.Fatalf("dry hit lost hints: %+v", hits[1])
	}
	if hits[2].ReadOnlyHint != nil || hits[2].DestructiveHint != nil {
		t.Fatalf("plain hit must have null hints: %+v", hits[2])
	}
	filtered := filterReadOnlyHits(hits)
	if len(filtered) != 1 || filtered[0].CommandName != "owasp_dry_run" {
		t.Fatalf("read_only filter on nested hits = %+v, want only owasp_dry_run", filtered)
	}
	raw, err := json.Marshal(hits[1])
	if err != nil {
		t.Fatalf("marshal hit: %v", err)
	}
	if !strings.Contains(string(raw), `"readOnlyHint":true`) || !strings.Contains(string(raw), `"destructiveHint":false`) {
		t.Fatalf("nested hit JSON lost hints: %s", raw)
	}
	preferSafeHits(hits)
	if hits[len(hits)-1].CommandName != "owasp_rule_toggle" {
		t.Fatalf("safe intent must move destructive nested hit last: %+v", hits)
	}
}

// nestedCommandDocs (list_commands по одному ребёнку) переносит аннотации
// commandInfo в mcp.Tool, сохраняя fallback имени из command и пропуск
// meta-tools набора.
func TestNestedCommandDocsCarriesAnnotations(t *testing.T) {
	cmds := []commandInfo{
		{Name: "owasp_dry_run", Description: "Dry run", Annotations: &mcp.ToolAnnotations{
			Title: "Dry", ReadOnlyHint: true, DestructiveHint: boolPtr(false),
		}},
		{Command: "owasp_rule_toggle", Description: "Toggle", Annotations: &mcp.ToolAnnotations{
			Title: "Toggle", ReadOnlyHint: false, DestructiveHint: boolPtr(true),
		}},
		{Name: "list_servers", Description: "Meta tool"},
	}
	docs := nestedCommandDocs("root/child", "root/child server", cmds)
	if len(docs) != 2 {
		t.Fatalf("docs = %d, want 2 (meta-tool skipped)", len(docs))
	}
	dry, toggle := docs[0], docs[1]
	if dry.tool.Name != "owasp_dry_run" || dry.tool.Annotations == nil ||
		dry.tool.Annotations.Title != "Dry" || !dry.tool.Annotations.ReadOnlyHint ||
		dry.tool.Annotations.DestructiveHint == nil || *dry.tool.Annotations.DestructiveHint {
		t.Fatalf("dry command annotations lost: %+v", dry.tool)
	}
	if toggle.tool.Name != "owasp_rule_toggle" || toggle.tool.Annotations == nil ||
		toggle.tool.Annotations.Title != "Toggle" || toggle.tool.Annotations.ReadOnlyHint ||
		toggle.tool.Annotations.DestructiveHint == nil || !*toggle.tool.Annotations.DestructiveHint {
		t.Fatalf("toggle command annotations lost: %+v", toggle.tool)
	}
	if ro, dest := toolHints(toggle.tool); ro == nil || *ro || dest == nil || !*dest {
		t.Fatalf("toggle command toolHints = %v / %v, want false / true", ro, dest)
	}
}

// scrubCatalogDocs маскирует Title аннотаций и у вложенного документа, не
// портя исходный инструмент и сохраняя указатели hint.
func TestScrubCatalogDocsMasksNestedAnnotations(t *testing.T) {
	const secret = "nested-" + "9z7k2x"
	tool := &mcp.Tool{
		Name:        "owasp_dry_run",
		Description: "description " + secret,
		Title:       secret,
		Annotations: &mcp.ToolAnnotations{
			Title:           "title " + secret,
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
		},
	}
	docs := scrubCatalogDocs(
		[]catalogDoc{nestedCatalogDoc("root/child", tool, "root/child server")},
		[]string{secret},
	)
	got := docs[0].tool
	if got.Annotations == nil {
		t.Fatal("scrubbed nested tool lost annotations")
	}
	if strings.Contains(got.Annotations.Title, secret) || strings.Contains(got.Description, secret) || strings.Contains(got.Title, secret) {
		t.Fatalf("secret leaked from nested catalog doc: %+v / %+v", got, got.Annotations)
	}
	if !got.Annotations.ReadOnlyHint || got.Annotations.DestructiveHint == nil || *got.Annotations.DestructiveHint {
		t.Fatalf("scrub changed hints: %+v", got.Annotations)
	}
	if tool.Annotations.Title == "" || !strings.Contains(tool.Annotations.Title, secret) {
		t.Fatalf("scrub mutated the original nested tool: %+v", tool.Annotations)
	}
}
