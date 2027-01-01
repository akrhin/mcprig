package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// TestMetaToolDefinitions pins the metadata a client sees for the ten
// meta-tools: titles, annotations, English-only descriptions and field
// descriptions, and the flat list_commands schema.
func TestMetaToolDefinitions(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(res.Tools) != 10 {
		t.Fatalf("want 10 meta-tools, got %d", len(res.Tools))
	}
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}

	readOnly := map[string]bool{
		"list_servers":      true,
		"list_commands":     true,
		"search_tools":      true,
		"describe_commands": true,
		"list_resources":    true,
		"read_resource":     true,
		"list_prompts":      true,
		"get_prompt":        true,
		"invoke_command":    false,
		"invoke_many":       false,
	}
	for name, wantReadOnly := range readOnly {
		tool := tools[name]
		if tool == nil {
			t.Errorf("meta-tool %q missing", name)
			continue
		}
		if strings.TrimSpace(tool.Title) == "" {
			t.Errorf("%s: empty Title", name)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("%s: empty Description", name)
		}
		assertEnglish(t, name+" description", tool.Description)
		if tool.OutputSchema != nil {
			t.Errorf("%s: outputSchema must stay unset", name)
		}
		if tool.Annotations == nil {
			t.Errorf("%s: nil Annotations", name)
		} else {
			a := tool.Annotations
			if a.Title != tool.Title {
				t.Errorf("%s: annotations.Title %q != Tool.Title %q", name, a.Title, tool.Title)
			}
			if a.ReadOnlyHint != wantReadOnly {
				t.Errorf("%s: ReadOnlyHint = %v, want %v", name, a.ReadOnlyHint, wantReadOnly)
			}
			if a.IdempotentHint != wantReadOnly {
				t.Errorf("%s: IdempotentHint = %v, want %v", name, a.IdempotentHint, wantReadOnly)
			}
			if a.DestructiveHint == nil || *a.DestructiveHint != !wantReadOnly {
				t.Errorf("%s: DestructiveHint = %v, want %v", name, a.DestructiveHint, !wantReadOnly)
			}
			// Every meta-tool can reach downstream servers.
			if a.OpenWorldHint == nil || !*a.OpenWorldHint {
				t.Errorf("%s: OpenWorldHint = %v, want true", name, a.OpenWorldHint)
			}
		}

		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Errorf("%s: InputSchema is %T, want object", name, tool.InputSchema)
			continue
		}
		raw, err := json.Marshal(schema)
		if err != nil {
			t.Fatalf("%s: marshal schema: %v", name, err)
		}
		assertEnglish(t, name+" input schema", string(raw))
		assertSchemaDescriptions(t, name, schema)
	}

	// Nested <set>/<server> paths are real for these tools; resources and
	// prompts use exact server names, so they must not promise paths.
	for _, name := range []string{
		"list_servers", "list_commands", "search_tools",
		"describe_commands", "invoke_command", "invoke_many",
	} {
		if !strings.Contains(tools[name].Description, "<set>/<server>") &&
			!schemaHasText(tools[name].InputSchema.(map[string]any), "<set>/<server>") {
			t.Errorf("%s: description or server field does not mention <set>/<server>", name)
		}
	}
	for _, name := range []string{
		"list_resources", "read_resource", "list_prompts", "get_prompt",
	} {
		schema := tools[name].InputSchema.(map[string]any)
		props := schema["properties"].(map[string]any)
		server, _ := props["server"].(map[string]any)
		if desc, _ := server["description"].(string); strings.Contains(desc, "<set>/<server>") {
			t.Errorf("%s: server description promises a nested path: %q", name, desc)
		}
	}

	// list_servers must name its parameters and what it returns.
	ls := tools["list_servers"].Description
	for _, want := range []string{"server", "probe", "depth", "filter", "health", "version", "servers[]"} {
		if !strings.Contains(ls, want) {
			t.Errorf("list_servers description does not name %q", want)
		}
	}
	lsProps := tools["list_servers"].InputSchema.(map[string]any)["properties"].(map[string]any)
	probeDesc, _ := lsProps["probe"].(map[string]any)["description"].(string)
	if strings.Contains(probeDesc, "Optional with server") || !strings.Contains(probeDesc, "without server") {
		t.Errorf("list_servers.probe must say it applies without server: %q", probeDesc)
	}
	depthDesc, _ := lsProps["depth"].(map[string]any)["description"].(string)
	if strings.Contains(depthDesc, "when server names") || !strings.Contains(depthDesc, "without server") {
		t.Errorf("list_servers.depth must say it applies without server: %q", depthDesc)
	}

	// list_commands is a flat object: server and servers are both optional in
	// the schema, and the handler rejects neither/both with a plain isError.
	lc := tools["list_commands"].InputSchema.(map[string]any)
	if got := lc["type"]; got != "object" {
		t.Errorf("list_commands: type = %v, want object", got)
	}
	if _, ok := lc["anyOf"]; ok {
		t.Errorf("list_commands: anyOf must be gone, got %v", lc["anyOf"])
	}
	lcProps, _ := lc["properties"].(map[string]any)
	for _, field := range []string{"server", "servers"} {
		if _, ok := lcProps[field].(map[string]any); !ok {
			t.Errorf("list_commands: properties.%s missing, got %v", field, lc["properties"])
		}
	}
	if req, ok := lc["required"].([]any); ok && len(req) > 0 {
		t.Errorf("list_commands: top-level required = %v, want none", req)
	}

	// invoke_many and its calls field are English-only and state the limit.
	im := tools["invoke_many"]
	if !strings.Contains(im.Description, "up to 8") {
		t.Errorf("invoke_many: description lost the eight-call limit: %q", im.Description)
	}
	imProps := im.InputSchema.(map[string]any)["properties"].(map[string]any)
	calls, _ := imProps["calls"].(map[string]any)
	if desc, _ := calls["description"].(string); !strings.Contains(desc, "at most 8") {
		t.Errorf("invoke_many: calls description missing the limit: %q", desc)
	}
}

// assertEnglish rejects Cyrillic in tool descriptions: the model reads them,
// and the tool catalog is English-only.
func assertEnglish(t *testing.T, label, text string) {
	t.Helper()
	for _, r := range text {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Errorf("%s contains Cyrillic %q: %q", label, r, text)
			return
		}
	}
	if text != strings.TrimSpace(text) {
		t.Errorf("%s has leading or trailing whitespace: %q", label, text)
	}
}

// assertSchemaDescriptions checks every property, including object items,
// carries a non-empty English description.
func assertSchemaDescriptions(t *testing.T, tool string, schema map[string]any) {
	t.Helper()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	for field, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Errorf("%s.%s: empty description", tool, field)
		} else {
			assertEnglish(t, tool+"."+field, desc)
		}
		if items, ok := prop["items"].(map[string]any); ok {
			assertSchemaDescriptions(t, tool+"."+field+"[]", items)
		}
	}
}

// schemaHasText reports whether any property description, at any item depth,
// contains needle.
func schemaHasText(schema map[string]any, needle string) bool {
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return false
	}
	for _, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if desc, _ := prop["description"].(string); strings.Contains(desc, needle) {
			return true
		}
		if items, ok := prop["items"].(map[string]any); ok && schemaHasText(items, needle) {
			return true
		}
	}
	return false
}
