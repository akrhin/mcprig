package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// TestMcprigUsageSkill covers the content of the embedded mcprig-usage skill
// and how clients actually read it: skills/list, skills/get, resources/read
// and the read_resource meta-tool. The body must arrive byte-for-byte, with
// the practical guidance intact and no secret scrubber mangling it.
func TestMcprigUsageSkill(t *testing.T) {
	const uri = "skill://mcprig/mcprig-usage/SKILL.md"
	var found *skillEntry
	for _, entry := range embeddedSkills() {
		if entry.Frontmatter.Name() == "mcprig-usage" {
			e := entry
			found = &e
			break
		}
	}
	if found == nil {
		t.Fatal("mcprig-usage is not among embedded skills")
	}
	if err := validateSkillEntry(*found, "mcprig-usage"); err != nil {
		t.Fatalf("embedded mcprig-usage invalid: %v", err)
	}
	if found.URI != uri {
		t.Fatalf("uri = %q, want %q", found.URI, uri)
	}
	body := found.files[skillFileName]
	// The 14000-byte ceiling leaves room for CRLF line endings in a Windows
	// checkout: the file is ~12 KB with LF, and git adds one byte per line.
	if len(body) < 3500 || len(body) > 14000 {
		t.Fatalf("SKILL.md is %d bytes, want 3500..14000", len(body))
	}
	text := string(body)
	for _, want := range []string{
		"## Model and meta-tools",
		"## Response and error contract",
		"## Truncation and full answers",
		"## Code Mode in OpenCode / OpenChamber",
		"## Safety, trust and retries",
		"list_servers", "search_tools", "list_commands", "describe_commands",
		"invoke_command", "invoke_many", "list_resources", "read_resource",
		"list_prompts", "get_prompt",
		"structuredContent", "isError", "envelope", "_mcprig_truncated",
		"[обрезано: ", "local_path", "Authorization: Bearer",
		"try/catch", "read_only", "readOnlyHint", "destructiveHint",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("SKILL.md does not mention %q", want)
		}
	}
	if strings.Contains(text, "***") {
		t.Error("SKILL.md contains ***; a secret scrub would alter it")
	}

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := skillsClient(t, m.Server())

	// skills/list shows the embedded skill with its manifest.
	var listed *skillEntry
	list := listSkills(t, cs)
	for i := range list {
		if list[i].URI == uri {
			listed = &list[i]
			break
		}
	}
	if listed == nil {
		t.Fatalf("skills/list lacks %q", uri)
	}
	if listed.Frontmatter.Name() != "mcprig-usage" || strings.TrimSpace(listed.Frontmatter.Description()) == "" {
		t.Fatalf("skills/list entry = %+v", listed)
	}

	// skills/get returns the same entry with the body's digest and size.
	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if got.Skill.URI != uri || got.Skill.Frontmatter.Name() != "mcprig-usage" {
		t.Fatalf("skills/get = %+v", got.Skill)
	}
	resources, _ := got.Skill.Resources.List()
	if len(resources) != 1 || resources[0].URI != uri ||
		resources[0].Digest != skillDigest(body) || int(resources[0].Size) != len(body) {
		t.Fatalf("skills/get resources = %+v", resources)
	}

	// MCP resources/read delivers the exact bytes.
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("resources/read: %v", err)
	}
	if len(rr.Contents) != 1 || rr.Contents[0].URI != uri || rr.Contents[0].Text != text {
		t.Fatalf("resources/read = %+v", rr.Contents)
	}
	if strings.Contains(rr.Contents[0].Text, "***") {
		t.Fatal("resources/read scrubbed the embedded skill")
	}

	// The read_resource meta-tool returns the same text as JSON contents.
	res := call(t, cs, "read_resource", map[string]any{"uri": uri})
	if res.IsError {
		t.Fatalf("read_resource failed: %s", resultText(t, res))
	}
	var contents []*mcp.ResourceContents
	if err := json.Unmarshal([]byte(resultText(t, res)), &contents); err != nil {
		t.Fatalf("read_resource is not JSON: %v", err)
	}
	if len(contents) != 1 || contents[0].URI != uri || contents[0].MIMEType != "text/markdown" || contents[0].Text != text {
		t.Fatalf("read_resource contents = %+v", contents)
	}
	if strings.Contains(contents[0].Text, "***") {
		t.Fatal("read_resource scrubbed the embedded skill")
	}
}
