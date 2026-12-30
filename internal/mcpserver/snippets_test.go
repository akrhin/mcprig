package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// extractJSBlock returns the first ```js fenced block normalized for line
// endings and trailing horizontal whitespace; the code itself is not altered.
func extractJSBlock(t *testing.T, doc string) string {
	t.Helper()
	doc = strings.ReplaceAll(doc, "\r\n", "\n")
	const open = "```js\n"
	i := strings.Index(doc, open)
	if i < 0 {
		t.Fatal("no ```js block found")
	}
	rest := doc[i+len(open):]
	j := strings.Index(rest, "\n```")
	if j < 0 {
		t.Fatal("unterminated ```js block")
	}
	lines := strings.Split(rest[:j], "\n")
	for k := range lines {
		lines[k] = strings.TrimRight(lines[k], " \t\r")
	}
	return strings.Join(lines, "\n")
}

// TestSnippetParityAndNodeHarness: the JS helpers in invoke_command's
// description and in the embedded mcprig-usage skill must stay the same text,
// and (when node is available) their behavior is exercised on the exact
// catch/unwrap shapes seen in Code Mode.
func TestSnippetParityAndNodeHarness(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var invokeDesc string
	for _, tool := range res.Tools {
		if tool.Name == "invoke_command" {
			invokeDesc = tool.Description
		}
	}
	if invokeDesc == "" {
		t.Fatal("invoke_command tool missing")
	}
	managerBlock := extractJSBlock(t, invokeDesc)

	var skillBody string
	for _, entry := range embeddedSkills() {
		if entry.Frontmatter.Name() == "mcprig-usage" {
			skillBody = string(entry.files[skillFileName])
			break
		}
	}
	if skillBody == "" {
		t.Fatal("embedded mcprig-usage skill missing")
	}
	skillBlock := extractJSBlock(t, skillBody)
	for _, fn := range []string{"function parseMcpCatch", "function unwrapMcpOk"} {
		if !strings.Contains(managerBlock, fn) {
			t.Errorf("invoke_command JS block missing %q", fn)
		}
		if !strings.Contains(skillBlock, fn) {
			t.Errorf("SKILL.md JS block missing %q", fn)
		}
	}
	if managerBlock != skillBlock {
		t.Fatalf("JS snippet mismatch between invoke_command and SKILL.md:\n--- invoke_command ---\n%s\n--- SKILL.md ---\n%s",
			managerBlock, skillBlock)
	}

	t.Run("node harness", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node not in PATH; canonical snippet parity is checked above")
		}
		script := managerBlock + `
const results = {};
function rec(name, fn) {
  try { results[name] = fn(); } catch (e) { results[name] = {thrown: String((e && e.message) || e)}; }
}
const envErr = JSON.stringify({ok:false,server:"srv",command:"cmd",ms:5,text:"",data:null,error:"preflight denied",truncated:false});
rec("catch_envelope_error", () => parseMcpCatch(new Error(envErr)));
rec("catch_error_prefix", () => parseMcpCatch(new Error("Error: " + envErr)));
rec("catch_plain_text", () => parseMcpCatch(new Error("лишние ключи: bogus")));
const batchErr = JSON.stringify([
  {ok:false,server:"srv",command_name:"a",result:null,error:"bad args",ms:1},
  {ok:true,server:"srv",command_name:"b",result:{x:1},ms:2}
]);
rec("catch_batch", () => parseMcpCatch(new Error(batchErr)));
rec("unwrap_envelope_failure", () => unwrapMcpOk({ok:false,server:"srv",command:"cmd",ms:5,text:"",data:null,error:"preflight denied",truncated:false}));
rec("unwrap_fastmcp_single", () => unwrapMcpOk({result:"[{\"a\":1}]"}));
rec("unwrap_json_string", () => unwrapMcpOk("[{\"a\":1}]"));
rec("unwrap_fastmcp_multi", () => unwrapMcpOk({result:"[1,2]",other:true}));
rec("unwrap_envelope_truncated", () => unwrapMcpOk({ok:true,server:"srv",command:"cmd",ms:5,text:"cut",data:[{a:1}],truncated:true}));
rec("unwrap_truncated_map", () => unwrapMcpOk({items:[1],_mcprig_truncated:{original_bytes:50,returned_items:1,total_items:2}}));
rec("unwrap_text_cut", () => unwrapMcpOk("[обрезано: 5 из 10 байт, ...]"));
rec("unwrap_plain_object", () => unwrapMcpOk({items:[1]}));
console.log(JSON.stringify(results));
`
		cmd := exec.Command(node)
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				t.Fatalf("node harness failed: %v: %s", err, ee.Stderr)
			}
			t.Fatalf("node harness failed: %v", err)
		}
		var results map[string]any
		if err := json.Unmarshal(out, &results); err != nil {
			t.Fatalf("node harness produced invalid JSON: %v\n%s", err, out)
		}
		get := func(name string) map[string]any {
			t.Helper()
			v, ok := results[name].(map[string]any)
			if !ok {
				t.Fatalf("%s missing or not an object: %#v (all: %s)", name, results[name], out)
			}
			return v
		}
		wantBool := func(name, key string, want bool) {
			t.Helper()
			got, ok := get(name)[key].(bool)
			if !ok || got != want {
				t.Errorf("%s.%s = %#v, want %v", name, key, get(name)[key], want)
			}
		}
		wantString := func(name, key, want string) {
			t.Helper()
			got, ok := get(name)[key].(string)
			if !ok || got != want {
				t.Errorf("%s.%s = %#v, want %q", name, key, get(name)[key], want)
			}
		}

		for _, name := range []string{"catch_envelope_error", "catch_error_prefix"} {
			wantBool(name, "ok", false)
			wantString(name, "form", "envelope")
			wantString(name, "error", "preflight denied")
		}
		wantBool("catch_plain_text", "ok", false)
		wantString("catch_plain_text", "form", "text")
		if got, _ := get("catch_plain_text")["error"].(string); !strings.Contains(got, "лишние ключи") {
			t.Errorf("catch_plain_text.error = %q", got)
		}
		wantBool("catch_batch", "ok", false)
		wantString("catch_batch", "form", "batch")
		if items, ok := get("catch_batch")["items"].([]any); !ok || len(items) != 2 {
			t.Errorf("catch_batch.items = %#v, want array of 2", get("catch_batch")["items"])
		} else if first, ok := items[0].(map[string]any); !ok || first["ok"] != false {
			t.Errorf("catch_batch first item = %#v, want ok:false", items[0])
		}

		wantBool("unwrap_envelope_failure", "ok", false)
		wantString("unwrap_envelope_failure", "error", "preflight denied")

		for _, name := range []string{"unwrap_fastmcp_single", "unwrap_json_string"} {
			wantBool(name, "ok", true)
			wantBool(name, "truncated", false)
			arr, ok := get(name)["data"].([]any)
			if !ok || len(arr) != 1 {
				t.Fatalf("%s.data = %#v, want [{\"a\":1}]", name, get(name)["data"])
			}
			item, ok := arr[0].(map[string]any)
			if !ok || item["a"] != float64(1) {
				t.Errorf("%s.data[0] = %#v", name, arr[0])
			}
		}
		wantString("unwrap_fastmcp_single", "text", `[{"a":1}]`)

		wantBool("unwrap_fastmcp_multi", "ok", true)
		wantBool("unwrap_fastmcp_multi", "truncated", false)
		if data, ok := get("unwrap_fastmcp_multi")["data"].(map[string]any); !ok ||
			data["result"] != "[1,2]" || data["other"] != true {
			t.Errorf("unwrap_fastmcp_multi.data = %#v, want raw multi-key object", get("unwrap_fastmcp_multi")["data"])
		}

		wantBool("unwrap_envelope_truncated", "ok", true)
		wantBool("unwrap_envelope_truncated", "truncated", true)
		if arr, ok := get("unwrap_envelope_truncated")["data"].([]any); !ok || len(arr) != 1 {
			t.Errorf("unwrap_envelope_truncated.data = %#v, want array", get("unwrap_envelope_truncated")["data"])
		}

		wantBool("unwrap_truncated_map", "ok", true)
		wantBool("unwrap_truncated_map", "truncated", true)
		if data, ok := get("unwrap_truncated_map")["data"].(map[string]any); !ok {
			t.Errorf("unwrap_truncated_map.data = %#v, want map", get("unwrap_truncated_map")["data"])
		} else if _, has := data["_mcprig_truncated"]; !has {
			t.Errorf("unwrap_truncated_map.data lost marker: %#v", data)
		}

		wantBool("unwrap_text_cut", "ok", true)
		wantBool("unwrap_text_cut", "truncated", true)
		if got, _ := get("unwrap_text_cut")["text"].(string); !strings.Contains(got, "обрезано:") {
			t.Errorf("unwrap_text_cut.text = %q", got)
		}

		wantBool("unwrap_plain_object", "ok", true)
		wantBool("unwrap_plain_object", "truncated", false)
		if data, ok := get("unwrap_plain_object")["data"].(map[string]any); !ok || data["items"] == nil {
			t.Errorf("unwrap_plain_object.data = %#v, want map with items", get("unwrap_plain_object")["data"])
		}
	})
}
