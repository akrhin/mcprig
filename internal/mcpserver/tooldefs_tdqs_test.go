package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toollock"
)

// TestToolDefsTDQS pins the description fixes: no stale/false boilerplate,
// every description names both the raw MCP shape and the Code Mode execute
// shape, key tools mention their required fields, and the whole tools/list
// JSON stays compact (baseline before the fix was 33636 bytes).
func TestToolDefsTDQS(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 10 {
		t.Fatalf("tools/list returned %d tools, want 10", len(res.Tools))
	}
	raw, err := json.Marshal(res.Tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("tools/list JSON bytes = %d (baseline 33636)", len(raw))
	if len(raw) > 33000 {
		t.Fatalf("tools/list JSON = %d bytes, want <=33000 (baseline 33636)", len(raw))
	}
	stale := []string{
		"structuredContent arrives as a JS value",
		"detail default full",
		"MCP result: standard CallToolResult",
		"Code Mode clients",
	}
	descs := map[string]string{}
	for _, tool := range res.Tools {
		descs[tool.Name] = tool.Description
		for _, bad := range stale {
			if strings.Contains(tool.Description, bad) {
				t.Errorf("%s: stale phrase %q", tool.Name, bad)
			}
		}
		if !strings.Contains(tool.Description, "execute") {
			t.Errorf("%s: description does not mention Code Mode execute", tool.Name)
		}
		if !strings.Contains(tool.Description, "NOT") {
			t.Errorf("%s: description has no explicit alternative (NOT ...)", tool.Name)
		}
		schemaJSON, _ := json.Marshal(tool.InputSchema)
		for _, s := range []string{tool.Description, string(schemaJSON)} {
			for _, r := range s {
				if r > unicode.MaxASCII {
					t.Errorf("%s: non-ASCII rune %q in description/schema", tool.Name, r)
					break
				}
			}
		}
	}

	checks := map[string][]string{
		"list_servers":      {"probe", "tools/list", "tools/call", "last_error", "unloaded", "healthy"},
		"list_commands":     {"without inputSchema", "MCPRIG_LIST_DETAIL_MAX", "changed:true", "names"},
		"search_tools":      {"unavailable", "pending_servers", "index_complete", "15 min", "0.4", "4s", "read_only"},
		"describe_commands": {"command_names", "changed:true", "missing"},
		"invoke_command":    {"timeoutMs", "additionalProperties", "envelope", "parseMcpCatch", "unwrapMcpOk", "_mcprig_truncated"},
		"invoke_many":       {"1..8", "4", "FastMCP", "isError:false", "parseMcpCatch"},
		"list_resources":    {"skill://", "skills/list", "{\"resources\":[]}"},
		"read_resource":     {"array", "skill://mcprig/", "server", "maxBytes"},
		"list_prompts":      {"prompts", "execute"},
		"get_prompt":        {"messages", "maxBytes"},
	}
	for name, wants := range checks {
		desc, ok := descs[name]
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		for _, want := range wants {
			if !strings.Contains(desc, want) {
				t.Errorf("%s description missing %q", name, want)
			}
		}
	}

	// list_resources must explicitly say it does not include skill:// resources;
	// read_resource must describe its return as an array; describe_commands must
	// tie changed to the command_names branch.
	if !strings.Contains(descs["list_resources"], "NOT proxy skill://") {
		t.Errorf("list_resources must state it excludes proxy skill:// resources")
	}
	if !strings.Contains(descs["read_resource"], "JSON array") {
		t.Errorf("read_resource must state its raw JSON array return")
	}
	for _, name := range []string{"list_resources", "list_prompts"} {
		if strings.Contains(descs[name], "no pagination") || !strings.Contains(descs[name], "nextCursor") {
			t.Errorf("%s must describe nextCursor pagination, not claim no pagination", name)
		}
	}
	if !strings.Contains(descs["invoke_command"], "one of") && !strings.Contains(descs["invoke_command"], "NOT:") {
		t.Errorf("invoke_command alternatives missing")
	}

	// The shared JS snippet lives in the skill too.
	skill, err := os.ReadFile(filepath.Join("skilldata", "mcprig-usage", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"function parseMcpCatch", "function unwrapMcpOk"} {
		if !strings.Contains(string(skill), want) {
			t.Errorf("SKILL.md missing %q", want)
		}
	}
}

// TestQuarantineMessagesNoAgentCommand: agent-facing quarantine refusals ask
// the operator or host owner to approve and never print a shell command; the
// toollock helpers used by the panel/CLI keep their command.
func TestQuarantineMessagesNoAgentCommand(t *testing.T) {
	const approved, now = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	toolMsg := quarantineMessage("alpha", "echo", approved, now)
	for _, want := range []string{
		"🚫 Инструмент изменился и заблокирован карантином: alpha/echo",
		"одобрен aaaaaaaaaaaa", "сейчас bbbbbbbbbbbb",
		"Требуется одобрение оператором в панели управления или владельцем хоста",
		"агенту не следует одобрять схему самостоятельно через shell",
	} {
		if !strings.Contains(toolMsg, want) {
			t.Errorf("tool quarantine message missing %q: %s", want, toolMsg)
		}
	}
	if strings.Contains(toolMsg, "mcprig approve") {
		t.Errorf("tool quarantine message contains mcprig approve: %s", toolMsg)
	}
	if got := quarantineMessage("al\npha", "ec\nho", approved, now); !strings.Contains(got, `al\npha/ec\nho`) {
		t.Errorf("quarantineMessage lost nameEscaper: %q", got)
	}

	skillMsg := skillQuarantineMessage("srv", "alpha", approved, now)
	for _, want := range []string{
		"🚫 Скилл изменился и заблокирован карантином: srv/alpha",
		"одобрен aaaaaaaaaaaa", "сейчас bbbbbbbbbbbb",
		"Требуется одобрение оператором", "владельцем хоста",
		"агенту не следует одобрять скилл самостоятельно через shell",
	} {
		if !strings.Contains(skillMsg, want) {
			t.Errorf("skill quarantine message missing %q: %s", want, skillMsg)
		}
	}
	if strings.Contains(skillMsg, "mcprig approve") {
		t.Errorf("skill quarantine message contains mcprig approve: %s", skillMsg)
	}

	// Panel/CLI helpers stay intact.
	if got := toollock.Message("alpha", "echo", approved, now, "main"); !strings.Contains(got, "mcprig approve --set main alpha/echo") {
		t.Errorf("toollock.Message lost panel command: %s", got)
	}
	if got := toollock.SkillMessage("srv", "alpha", approved, now, "main"); !strings.Contains(got, "mcprig approve --skill --set main srv/alpha") {
		t.Errorf("toollock.SkillMessage lost panel command: %s", got)
	}
}
