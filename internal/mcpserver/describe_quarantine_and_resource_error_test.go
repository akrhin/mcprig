package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// TestDescribeQuarantineChangedFlag: describe_commands with command_names must
// carry changed:true on a drifted local tool, omit the key on a clean one, and
// not dial again (lock check is local); the preview branch agrees, and nested
// paths never mark changed.
func TestDescribeQuarantineChangedFlag(t *testing.T) {
	lock := lockPath(t)
	first := descriptorManager(t, "v1", lock)
	cs := clientFor(t, first.Server())
	catalog(t, cs)
	if res := invoke(t, cs, "echo"); res.IsError {
		t.Fatalf("v1 отбит: %s", resultText(t, res))
	}

	var dials int32
	second := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	second.LockPath = lock
	second.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return descriptorUpstream(ctx, "v2")
	}
	t.Cleanup(func() { _ = second.Close() })
	cs2 := clientFor(t, second.Server())

	parse := func(res *mcp.CallToolResult) map[string]map[string]json.RawMessage {
		t.Helper()
		if res.IsError {
			t.Fatalf("describe_commands: %s", resultText(t, res))
		}
		var out struct {
			Commands []map[string]json.RawMessage `json:"commands"`
		}
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("describe_commands JSON: %v", err)
		}
		byName := map[string]map[string]json.RawMessage{}
		for _, cmd := range out.Commands {
			var name string
			_ = json.Unmarshal(cmd["name"], &name)
			byName[name] = cmd
		}
		return byName
	}

	named := call(t, cs2, "describe_commands", map[string]any{
		"server": "alpha", "command_names": []string{"echo", "ping"},
	})
	byName := parse(named)
	if got := string(byName["echo"]["changed"]); got != "true" {
		t.Fatalf("echo changed = %s, want true (entry: %v)", got, byName["echo"])
	}
	if _, has := byName["ping"]["changed"]; has {
		t.Fatalf("ping must omit changed (omitempty): %v", byName["ping"])
	}
	before := atomic.LoadInt32(&dials)
	if before == 0 {
		t.Fatal("test sanity: first describe should have loaded catalog")
	}
	namedAgain := parse(call(t, cs2, "describe_commands", map[string]any{
		"server": "alpha", "command_names": []string{"echo", "ping"},
	}))
	if string(namedAgain["echo"]["changed"]) != "true" {
		t.Fatalf("second describe lost changed: %v", namedAgain["echo"])
	}
	if got := atomic.LoadInt32(&dials); got != before {
		t.Fatalf("describe_commands with command_names dials grew: %d -> %d", before, got)
	}

	preview := parse(call(t, cs2, "describe_commands", map[string]any{"server": "alpha"}))
	if string(preview["echo"]["changed"]) != "true" {
		t.Fatalf("preview echo changed = %s, want true", preview["echo"]["changed"])
	}
	if _, has := preview["ping"]["changed"]; has {
		t.Fatalf("preview ping must omit changed: %v", preview["ping"])
	}
	if got := atomic.LoadInt32(&dials); got != before {
		t.Fatalf("describe_commands preview dials grew: %d -> %d", before, got)
	}

	// Nested path: changed is never set.
	outer := newNestedAnnotatedOuter(t, "")
	nested := parse(call(t, clientFor(t, outer.Server()), "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"read_thing"},
	}))
	if _, has := nested["read_thing"]["changed"]; has {
		t.Fatalf("nested describe set changed: %v", nested["read_thing"])
	}
}

// TestReadResourceServerWithSkillURIRejected: a skill:// URI needs only uri;
// passing server is refused with that advice, never the downstream expose hint.
func TestReadResourceServerWithSkillURIRejected(t *testing.T) {
	noExpose := &config.Server{Name: "serena", Transport: config.TransportHTTP, URL: "http://127.0.0.1:1/mcp", Enabled: true}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{noExpose}})
	cs := clientFor(t, m.Server())

	res := call(t, cs, "read_resource", map[string]any{
		"server": "serena", "uri": "skill://mcprig/some/SKILL.md",
	})
	if !res.IsError {
		t.Fatalf("skill URI with server accepted: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "параметр server не нужен") || !strings.Contains(text, "только с uri") {
		t.Fatalf("wrong error for server+skill URI: %q", text)
	}
	if strings.Contains(text, `добавьте "resources" в expose`) {
		t.Fatalf("skill+server error leaks expose hint: %q", text)
	}

	// Empty uri with a server still gets the clean required-uri error.
	res = call(t, cs, "read_resource", map[string]any{"server": "serena", "uri": ""})
	if !res.IsError || !strings.Contains(resultText(t, res), "uri обязателен") {
		t.Fatalf("empty uri error = %q", resultText(t, res))
	}
}

// TestReadResourceSkillWithoutServerOK: embedded skill reads by uri alone.
func TestReadResourceSkillWithoutServerOK(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res := call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/mcprig-usage/SKILL.md"})
	if res.IsError {
		t.Fatalf("skill without server: %s", resultText(t, res))
	}
	var contents []*mcp.ResourceContents
	if err := json.Unmarshal([]byte(resultText(t, res)), &contents); err != nil {
		t.Fatalf("read_resource JSON: %v", err)
	}
	if len(contents) != 1 || contents[0].URI != "skill://mcprig/mcprig-usage/SKILL.md" || contents[0].Text == "" {
		t.Fatalf("contents = %+v", contents)
	}
}

// TestReadResourceDownstreamStillNeedsExpose: a non-skill URI with server keeps
// the old expose refusal.
func TestReadResourceDownstreamStillNeedsExpose(t *testing.T) {
	noExpose := &config.Server{Name: "serena", Transport: config.TransportHTTP, URL: "http://127.0.0.1:1/mcp", Enabled: true}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{noExpose}})
	cs := clientFor(t, m.Server())
	res := call(t, cs, "read_resource", map[string]any{"server": "serena", "uri": "file:///tmp/x"})
	if !res.IsError {
		t.Fatalf("downstream resource without expose allowed: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "expose") || !strings.Contains(text, "resources") {
		t.Fatalf("old expose refusal lost: %q", text)
	}
}
