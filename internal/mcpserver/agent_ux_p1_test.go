package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// p1Tool describes one fake downstream tool for the agent UX P1 tests.
type p1Tool struct {
	description string
	schema      any
	fn          func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

func p1Manager(t *testing.T, cfg *config.Config, tools map[string]p1Tool) (*Manager, *int32) {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if len(cfg.Servers) == 0 {
		cfg.Servers = []*config.Server{stdio("s")}
	}
	var calls int32
	m := New(cfg, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "p1-downstream", Version: "test"}, nil)
		for name, def := range tools {
			def := def
			schema := def.schema
			if schema == nil {
				schema = objectSchema(map[string]any{})
			}
			s.AddTool(&mcp.Tool{Name: name, Description: def.description, InputSchema: schema},
				func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					atomic.AddInt32(&calls, 1)
					return def.fn(ctx, req)
				})
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "p1-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, &calls
}

// p1ResourceManager serves resources and prompts: a big payload for
// read_resource/get_prompt and 40 long catalog entries so list_* exceeds the
// 32 KiB default when no cap is passed.
func p1ResourceManager(t *testing.T, bigRes, bigPrompt string) *Manager {
	t.Helper()
	srv := stdio("s")
	srv.Expose = []string{config.ExposeResources, config.ExposePrompts}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "p1-res", Version: "test"}, nil)
		for i := range 40 {
			uri := fmt.Sprintf("test://list/%02d", i)
			s.AddResource(&mcp.Resource{
				URI: uri, Name: fmt.Sprintf("res-%02d", i),
				Description: strings.Repeat("d", 1000), MIMEType: "text/plain",
			}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/plain", Text: bigRes}}}, nil
			})
			pname := fmt.Sprintf("prompt-%02d", i)
			s.AddPrompt(&mcp.Prompt{Name: pname, Description: strings.Repeat("p", 1000)},
				func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
					return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{
						Role: "user", Content: &mcp.TextContent{Text: bigPrompt},
					}}}, nil
				})
		}
		s.AddResource(&mcp.Resource{URI: "test://big", Name: "big", MIMEType: "text/plain"},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "test://big", MIMEType: "text/plain", Text: bigRes}}}, nil
			})
		s.AddPrompt(&mcp.Prompt{Name: "bigprompt", Description: "big"},
			func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{
					Role: "user", Content: &mcp.TextContent{Text: bigPrompt},
				}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "p1-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func p1BigTextTools() map[string]p1Tool {
	return map[string]p1Tool{
		"big-text": {
			schema: objectSchema(map[string]any{"n": map[string]any{"type": "integer"}}),
			fn: func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				var in struct {
					N int `json:"n"`
				}
				_ = json.Unmarshal(req.Params.Arguments, &in)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", in.N)}}}, nil
			},
		},
		"plain": {
			fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			},
		},
	}
}

func p1Pointer(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	raw, ok := res.Meta[toolOutMetaKey]
	if !ok {
		t.Fatalf("нет %s в _meta: %#v", toolOutMetaKey, res.Meta)
	}
	info, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("%s не объект: %T", toolOutMetaKey, raw)
	}
	return info
}

// M-04: maxBytes below 256 is refused instead of returning a marker-only
// answer; maxBytes >= 256 always leaves useful head bytes; zero semantics stay
// unchanged for invocations and catalogs.
func TestAgentUXP1M04MaxBytesMinimum(t *testing.T) {
	t.Run("below 256 rejected before upstream", func(t *testing.T) {
		m, calls := p1Manager(t, nil, p1BigTextTools())
		cs := clientFor(t, m.Server())
		for _, mb := range []int{1, 17, 255} {
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "big-text",
				"parameters": map[string]any{"n": 5000}, "maxBytes": mb,
			})
			if !res.IsError {
				t.Fatalf("maxBytes=%d не отклонён: %s", mb, resultText(t, res))
			}
			text := resultText(t, res)
			if !strings.Contains(text, "maxBytes") || !strings.Contains(text, "256") {
				t.Fatalf("maxBytes=%d: неясная ошибка: %q", mb, text)
			}
		}
		if n := atomic.LoadInt32(calls); n != 0 {
			t.Fatalf("отклонённый вызов дошёл до апстрима: calls=%d", n)
		}
	})

	t.Run("maxBytes 256 keeps useful head and compact marker", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m, _ := p1Manager(t, nil, p1BigTextTools())
		m.ToolOutURL.Store(true)
		m.ToolOutBase = "http://127.0.0.1:9220"
		m.SetID = "main"
		cs := clientFor(t, m.Server())

		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 256,
		})
		if res.IsError {
			t.Fatalf("maxBytes=256 отклонён: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if len(text) > 256 {
			t.Fatalf("maxBytes=256 дал %d байт", len(text))
		}
		i := strings.Index(text, "\n[обрезано: ")
		if i <= 0 {
			t.Fatalf("maxBytes=256 без полезной головы: %q", text)
		}
		if !strings.HasPrefix(text, strings.Repeat("x", i)) || i >= 5000 {
			t.Fatalf("голова не префикс исходного текста: i=%d", i)
		}
		marker := text[i:]
		if !strings.Contains(marker, "Authorization: Bearer") || !strings.Contains(marker, "?t=<токен t>") {
			t.Fatalf("маркер не называет Bearer и ?t=<токен t>: %q", marker)
		}
		info := p1Pointer(t, res)
		if got := asInt(t, info["kept_bytes"]); got != i {
			t.Fatalf("kept_bytes=%d, голова=%d", got, i)
		}
		if _, ok := info["url"].(string); !ok {
			t.Fatalf("в указателе нет url: %#v", info)
		}
		if auth, _ := info["auth"].(string); !strings.Contains(auth, "Authorization: Bearer") || !strings.Contains(auth, "?t=") {
			t.Fatalf("в указателе нет подсказки auth: %#v", info)
		}
		local, _ := info["local_path"].(string)
		if local == "" {
			t.Fatalf("в указателе нет local_path: %#v", info)
		}
		raw, err := os.ReadFile(local)
		if err != nil {
			t.Fatalf("dump не читается: %v", err)
		}
		if string(raw) != strings.Repeat("x", 5000) {
			t.Fatalf("dump хранит не полный ответ: %d байт", len(raw))
		}
	})

	t.Run("zero semantics stay intact", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		tools := p1BigTextTools()
		tools["huge-desc"] = p1Tool{description: strings.Repeat("d", 40000), fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		}}
		m, _ := p1Manager(t, nil, tools)
		cs := clientFor(t, m.Server())

		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 40000},
		})
		if res.IsError {
			t.Fatalf("invoke_command default: %s", resultText(t, res))
		}
		defText := resultText(t, res)
		defI := strings.Index(defText, "\n[обрезано: ")
		if len(defText) > defaultMaxBytes || defI <= 0 || !strings.HasPrefix(defText, strings.Repeat("x", defI)) {
			t.Fatalf("default maxBytes: len=%d marker=%d", len(defText), defI)
		}
		if info := p1Pointer(t, res); asInt(t, info["kept_bytes"]) != defI || asInt(t, info["original_bytes"]) != 40000 {
			t.Fatalf("default pointer: %#v", info)
		}
		res = call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 40000}, "maxBytes": 0,
		})
		if res.IsError {
			t.Fatalf("invoke_command maxBytes=0: %s", resultText(t, res))
		}
		zeroText := resultText(t, res)
		zeroI := strings.Index(zeroText, "\n[обрезано: ")
		if len(zeroText) > defaultMaxBytes || zeroI <= 0 {
			t.Fatalf("maxBytes=0 default: len=%d marker=%d", len(zeroText), zeroI)
		}
		// Absent field and explicit 0 both mean default budget: same cut head
		// and same wire length (only random dump names/tokens differ).
		if zeroI != defI || len(zeroText) != len(defText) || zeroText[:zeroI] != defText[:defI] {
			t.Fatalf("maxBytes=0 != absent: len %d/%d marker %d/%d", len(zeroText), len(defText), zeroI, defI)
		}
		if info := p1Pointer(t, res); asInt(t, info["kept_bytes"]) != zeroI || asInt(t, info["original_bytes"]) != 40000 {
			t.Fatalf("zero pointer: %#v", info)
		}

		res = call(t, cs, "list_commands", map[string]any{"server": "s", "maxBytes": 0})
		if res.IsError {
			t.Fatalf("list_commands maxBytes=0: %s", resultText(t, res))
		}
		if text := resultText(t, res); len(text) <= defaultMaxBytes || strings.Contains(text, "[обрезано: ") {
			t.Fatalf("list_commands maxBytes=0 обрезан: len=%d", len(text))
		}
		res = call(t, cs, "list_commands", map[string]any{"server": "s", "maxBytes": 255})
		if !res.IsError || !strings.Contains(resultText(t, res), "256") {
			t.Fatalf("list_commands maxBytes=255: %s", resultText(t, res))
		}
		res = call(t, cs, "invoke_many", map[string]any{
			"calls":    []any{map[string]any{"server": "s", "command_name": "plain"}},
			"maxBytes": 255,
		})
		if !res.IsError || !strings.Contains(resultText(t, res), "256") {
			t.Fatalf("invoke_many maxBytes=255: %s", resultText(t, res))
		}
	})
}

// M-04 follow-up: a long ToolOutBase cannot fit the URL into maxBytes=256,
// so the refusal happens locally BEFORE the upstream call: no side effects,
// no dump, no hidden pointer, in raw and envelope modes alike.
func TestAgentUXP1M04LongToolOutBaseAt256(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	m, calls := p1Manager(t, nil, p1BigTextTools())
	m.ToolOutURL.Store(true)
	m.ToolOutBase = "http://" + strings.Repeat("b", 300) + ".invalid"
	m.SetID = "main"
	cs := clientFor(t, m.Server())

	for _, wantEnv := range []bool{false, true} {
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 256, "envelope": wantEnv,
		})
		if !res.IsError {
			t.Fatalf("envelope=%v: длинный ToolOutBase при 256 не отклонён: %s", wantEnv, resultText(t, res))
		}
		if _, has := res.Meta[toolOutMetaKey]; has {
			t.Fatalf("envelope=%v: ошибка оставила скрытый указатель: %#v", wantEnv, res.Meta)
		}
		var errText string
		if wantEnv {
			env := envelopeOf(t, res)
			if env["ok"] != false {
				t.Fatalf("envelope=%v: ok=%v", wantEnv, env["ok"])
			}
			if _, has := env["tool_out"]; has {
				t.Fatalf("envelope=%v: ошибка получила tool_out: %#v", wantEnv, env)
			}
			errText, _ = env["error"].(string)
		} else {
			errText = resultText(t, res)
		}
		for _, want := range []string{"maxBytes", "URL", "256", "вызов не отправлен"} {
			if !strings.Contains(errText, want) {
				t.Fatalf("envelope=%v ошибка без %q: %q", wantEnv, want, errText)
			}
		}
		if strings.Contains(errText, "см. _meta") {
			t.Fatalf("envelope=%v ошибка указывает на скрытый _meta: %q", wantEnv, errText)
		}
	}
	if got := atomic.LoadInt32(calls); got != 0 {
		t.Fatalf("отказ до апстрима дошёл до него: calls=%d", got)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("отказ до апстрима оставил дампы: %v", entries)
	}

	// The refusal is specific to an unfittable URL: an ordinary base at the
	// same 256-byte cap still cuts, spills and points at the full dump.
	t.Run("normal base spills at 256", func(t *testing.T) {
		dir := t.TempDir()
		dumpDir(t, dir)
		m, calls := p1Manager(t, nil, p1BigTextTools())
		m.ToolOutURL.Store(true)
		m.ToolOutBase = "http://127.0.0.1:9220"
		m.SetID = "main"
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 256,
		})
		if res.IsError {
			t.Fatalf("обычная база при 256 отклонена: %s", resultText(t, res))
		}
		if got := atomic.LoadInt32(calls); got != 1 {
			t.Fatalf("calls=%d, want 1", got)
		}
		text := resultText(t, res)
		if len(text) > 256 || !strings.HasPrefix(text, "xxx") {
			t.Fatalf("len=%d prefix=%.20q", len(text), text)
		}
		info := p1Pointer(t, res)
		local, _ := info["local_path"].(string)
		if local == "" {
			t.Fatalf("нет local_path: %#v", info)
		}
		raw, err := os.ReadFile(local)
		if err != nil || string(raw) != strings.Repeat("x", 5000) {
			t.Fatalf("дамп неполный: err=%v len=%d", err, len(raw))
		}
	})
}

// M-04 local path: an unfittable stdio/local dump path is refused before the
// upstream call too, and the exact need-1/need boundary behaves accordingly.
func TestAgentUXP1M04LocalLongPathRefusedAndBoundary(t *testing.T) {
	longDir := filepath.Join(t.TempDir(), strings.Repeat("L", 220))
	if err := os.MkdirAll(longDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dumpDir(t, longDir)
	m, calls := p1Manager(t, nil, p1BigTextTools())
	m.ToolOutURL.Store(false)
	m.ToolOutBase = ""
	need := m.toolOutMarkerNeed(context.Background())
	if need <= 256 {
		t.Fatalf("fixture local path must need > 256, got %d", need)
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "big-text",
		"parameters": map[string]any{"n": 5000}, "maxBytes": 256,
	})
	if !res.IsError {
		t.Fatalf("long local path at 256 not refused: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{"maxBytes", "путь", "256", "вызов не отправлен"} {
		if !strings.Contains(text, want) {
			t.Fatalf("local refusal without %q: %q", want, text)
		}
	}
	if _, has := res.Meta[toolOutMetaKey]; has {
		t.Fatalf("local refusal left hidden pointer: %#v", res.Meta)
	}
	if got := atomic.LoadInt32(calls); got != 0 {
		t.Fatalf("local refusal reached upstream: calls=%d", got)
	}

	entries := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "plain", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "big-text", "parameters": map[string]any{"n": 5000}},
	}, "maxBytes": 256})
	if !entries.IsError {
		t.Fatalf("local invoke_many refusal not IsError: %s", resultText(t, entries))
	}
	answers := manyAnswers(t, entries)
	if len(answers) != 2 {
		t.Fatalf("answers=%d, want 2", len(answers))
	}
	for i, ans := range answers {
		if ans.OK || ans.Error == "" {
			t.Fatalf("answer %d not refused: %+v", i, ans)
		}
		for _, want := range []string{"maxBytes", "путь", "256", "вызов не отправлен"} {
			if !strings.Contains(ans.Error, want) {
				t.Fatalf("answer %d error without %q: %q", i, want, ans.Error)
			}
		}
	}
	if got := atomic.LoadInt32(calls); got != 0 {
		t.Fatalf("local invoke_many refusal reached upstream: calls=%d", got)
	}
	if entries, err := os.ReadDir(longDir); err == nil && len(entries) != 0 {
		t.Fatalf("local refusal left dumps: %v", entries)
	}

	// Exact boundary: need-1 refused before the call, need succeeds with a
	// useful head, pointer and full dump.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "big-text",
		"parameters": map[string]any{"n": 5000}, "maxBytes": need - 1,
	})
	if !res.IsError || !strings.Contains(resultText(t, res), fmt.Sprintf("нужно минимум %d", need)) {
		t.Fatalf("need-1 (%d) not refused as expected: %s", need-1, resultText(t, res))
	}
	if got := atomic.LoadInt32(calls); got != 0 {
		t.Fatalf("need-1 reached upstream: calls=%d", got)
	}
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "big-text",
		"parameters": map[string]any{"n": 5000}, "maxBytes": need,
	})
	if res.IsError {
		t.Fatalf("maxBytes=need (%d) refused: %s", need, resultText(t, res))
	}
	text = resultText(t, res)
	if len(text) > need || !strings.HasPrefix(text, "x") || !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("need success shape: len=%d %.100q", len(text), text)
	}
	info := p1Pointer(t, res)
	local, _ := info["local_path"].(string)
	if local == "" {
		t.Fatalf("need success lacks local_path: %#v", info)
	}
	if raw, err := os.ReadFile(local); err != nil || string(raw) != strings.Repeat("x", 5000) {
		t.Fatalf("need success dump: err=%v len=%d", err, len(raw))
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("need success calls=%d, want 1", got)
	}
}

// M-04 HTTP boundary: need-1 refuses before the call, need succeeds; exact
// values cover loopback/main and a 64-byte set id over https.
func TestAgentUXP1M04HTTPMarkerBudgetBoundary(t *testing.T) {
	cases := []struct {
		name     string
		base     string
		setID    string
		wantNeed int
	}{
		{"loopback main", "http://127.0.0.1:9220", "main", 243},
		{"https 64-byte set", "https://" + strings.Repeat("s", 64) + ".invalid", strings.Repeat("s", 64), 362},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dumpDir(t, t.TempDir())
			m, calls := p1Manager(t, nil, p1BigTextTools())
			m.ToolOutURL.Store(true)
			m.ToolOutBase = tc.base
			m.SetID = tc.setID
			ctx := context.Background()
			need := m.toolOutMarkerNeed(ctx)
			if need != tc.wantNeed {
				t.Fatalf("need=%d, want %d", need, tc.wantNeed)
			}
			// Exact helper boundary regardless of the schema's 256 floor.
			if err := m.checkToolOutMarkerBudget(ctx, need-1); err == nil || !strings.Contains(err.Error(), "URL") || !strings.Contains(err.Error(), fmt.Sprintf("нужно минимум %d", need)) {
				t.Fatalf("need-1 helper = %v", err)
			}
			if err := m.checkToolOutMarkerBudget(ctx, need); err != nil {
				t.Fatalf("need helper = %v", err)
			}
			cs := clientFor(t, m.Server())

			if need > 256 {
				res := call(t, cs, "invoke_command", map[string]any{
					"server": "s", "command_name": "big-text",
					"parameters": map[string]any{"n": 5000}, "maxBytes": need - 1,
				})
				if !res.IsError {
					t.Fatalf("need-1 not refused: %s", resultText(t, res))
				}
				text := resultText(t, res)
				for _, want := range []string{"maxBytes:", "URL", fmt.Sprint(need - 1), fmt.Sprintf("нужно минимум %d", need), "вызов не отправлен"} {
					if !strings.Contains(text, want) {
						t.Fatalf("need-1 refusal without %q: %q", want, text)
					}
				}
				if got := atomic.LoadInt32(calls); got != 0 {
					t.Fatalf("need-1 reached upstream: calls=%d", got)
				}
			}

			capBytes := need
			if capBytes < 256 {
				capBytes = 256
			}
			res := call(t, cs, "invoke_command", map[string]any{
				"server": "s", "command_name": "big-text",
				"parameters": map[string]any{"n": 5000}, "maxBytes": capBytes,
			})
			if res.IsError {
				t.Fatalf("need (%d) not accepted: %s", need, resultText(t, res))
			}
			text := resultText(t, res)
			if len(text) > capBytes || !strings.HasPrefix(text, "x") || !strings.Contains(text, "Authorization: Bearer") {
				t.Fatalf("need response shape: len=%d %.120q", len(text), text)
			}
			info := p1Pointer(t, res)
			local, _ := info["local_path"].(string)
			if local == "" {
				t.Fatalf("need response lacks local_path: %#v", info)
			}
			if raw, err := os.ReadFile(local); err != nil || string(raw) != strings.Repeat("x", 5000) {
				t.Fatalf("need dump: err=%v len=%d", err, len(raw))
			}
			if got := atomic.LoadInt32(calls); got != 1 {
				t.Fatalf("need calls=%d, want 1", got)
			}
		})
	}
}

// M-04 nested: invoke_command and invoke_many over a nested path run the
// outer budget precheck before the nested call; the inner tool stays at 0.
func TestAgentUXP1M04NestedPrecheckRefusesBeforeCall(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	var calls atomic.Int32
	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", 5000)}}}, nil
	}}}
	_, outer, cs := agentUXNested(t, f, "child")
	outer.ToolOutURL.Store(true)
	outer.ToolOutBase = "http://" + strings.Repeat("n", 300) + ".invalid"
	outer.SetID = "main"

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/child", "command_name": "big", "parameters": map[string]any{}, "maxBytes": 256,
	})
	if !res.IsError {
		t.Fatalf("nested invoke_command not refused: %s", resultText(t, res))
	}
	for _, want := range []string{"maxBytes", "URL", "256", "вызов не отправлен"} {
		if !strings.Contains(resultText(t, res), want) {
			t.Fatalf("nested invoke_command refusal without %q: %q", want, resultText(t, res))
		}
	}
	batch := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "infra/child", "command_name": "big", "parameters": map[string]any{}},
	}, "maxBytes": 256})
	if !batch.IsError {
		t.Fatalf("nested invoke_many not refused: %s", resultText(t, batch))
	}
	answers := manyAnswers(t, batch)
	if len(answers) != 1 || answers[0].OK || !strings.Contains(answers[0].Error, "вызов не отправлен") {
		t.Fatalf("nested invoke_many answers: %+v", answers)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("nested refusal reached inner tool: calls=%d", got)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("nested refusal left dumps: %v", entries)
	}
}

// M-04/defensive fallback: when the post-call marker cannot fit the pointer,
// truncateResult keeps the dump and points in _meta; invoke_many's
// truncatedValue embeds the real pointer into the string element so it stays
// readable without _meta.
func TestAgentUXP1M04EmbeddedPointerFallbackInBatch(t *testing.T) {
	longDir := filepath.Join(t.TempDir(), strings.Repeat("P", 220))
	if err := os.MkdirAll(longDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dumpDir(t, longDir)
	m := &Manager{}
	cut, err := m.truncateResult(context.Background(), textResult(5000), 256)
	if err != nil {
		t.Fatalf("truncateResult fallback error: %v", err)
	}
	text := resultText(t, cut)
	if !strings.Contains(text, "полный ответ выгружен; указатель не помещается в лимит 256") {
		t.Fatalf("fallback marker missing: %q", text)
	}
	if strings.Contains(text, "см. _meta") {
		t.Fatalf("batch fallback points to hidden _meta: %q", text)
	}
	if _, has := cut.Meta[toolOutMetaKey]; !has {
		t.Fatalf("fallback lost _meta pointer: %#v", cut.Meta)
	}
	val := truncatedValue(cut)
	elem, ok := val.(string)
	if !ok {
		t.Fatalf("truncatedValue = %T, want string", val)
	}
	if strings.Contains(elem, "см. _meta") || !strings.Contains(elem, "полный ответ — ") {
		t.Fatalf("embedded pointer missing: %q", elem)
	}
	path := dumpPath(t, elem)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("embedded pointer dump not readable: %v", err)
	}
	if string(raw) != strings.Repeat("x", 5000) {
		t.Fatalf("embedded pointer dump length=%d", len(raw))
	}
}

// invoke_many with an unfittable long HTTP base refuses each element before
// any upstream runs, instead of producing ok:true entries carrying errors.
func TestAgentUXP1M04ManyLongToolOutBaseRefused(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	var calls atomic.Int32
	tools := p1BigTextTools()
	tools["small"] = p1Tool{fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	}}
	big := tools["big-text"]
	big.fn = func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return p1BigTextTools()["big-text"].fn(ctx, req)
	}
	tools["big-text"] = big
	m, _ := p1Manager(t, nil, tools)
	m.ToolOutURL.Store(true)
	m.ToolOutBase = "http://" + strings.Repeat("c", 400) + ".invalid"
	m.SetID = "main"
	cs := clientFor(t, m.Server())

	// Single big call: no upstream, no false ok:true, no dump.
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "big-text", "parameters": map[string]any{"n": 5000}},
	}, "maxBytes": 256})
	if !res.IsError {
		t.Fatalf("одиночный отказ не IsError: %s", resultText(t, res))
	}
	entries := manyAnswers(t, res)
	if len(entries) != 1 || entries[0].OK {
		t.Fatalf("entries=%+v", entries)
	}
	for _, want := range []string{"maxBytes", "URL", "256", "вызов не отправлен"} {
		if !strings.Contains(entries[0].Error, want) {
			t.Fatalf("error без %q: %q", want, entries[0].Error)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("big refused still called upstream: calls=%d", got)
	}

	// Mixed small+big with the same unfittable cap: the URL/limit is common
	// to the whole batch and result sizes are unknown before the calls, so
	// every element is conservatively refused before dialing either handler.
	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "small", "parameters": map[string]any{}},
		map[string]any{"server": "s", "command_name": "big-text", "parameters": map[string]any{"n": 5000}},
	}, "maxBytes": 256})
	if !res.IsError {
		t.Fatalf("смешанный отказ не IsError: %s", resultText(t, res))
	}
	entries = manyAnswers(t, res)
	if len(entries) != 2 || entries[0].OK || entries[1].OK {
		t.Fatalf("entries=%+v", entries)
	}
	for i, ans := range entries {
		for _, want := range []string{"maxBytes", "URL", "256", "вызов не отправлен"} {
			if !strings.Contains(ans.Error, want) {
				t.Fatalf("entry %d error без %q: %q", i, want, ans.Error)
			}
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("смешанный отказ дошёл до апстрима: calls=%d", got)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Fatalf("отказ оставил дампы: %v", entries)
	}
}

// A spill failure after a successful upstream call keeps the upstream outcome:
// invoke_command returns a bounded preview (not a protocol/isError failure for
// a successful upstream), envelope stays ok:true without tool_out, invoke_many
// stays ok:true; the filesystem PathError and absolute path never reach the
// wire, and the caller is never told to retry the completed operation.
func TestAgentUXP1SpillFailureIsGracefulAndNeutral(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	leak := filepath.Join(dir, "0123456789abcdef.txt")
	check := func(where string, res *mcp.CallToolResult, wantIsError bool) string {
		t.Helper()
		if res == nil {
			t.Fatalf("%s: nil result", where)
		}
		if res.IsError != wantIsError {
			t.Fatalf("%s: IsError=%v want %v: %s", where, res.IsError, wantIsError, resultText(t, res))
		}
		text := resultText(t, res)
		if !strings.Contains(text, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
			t.Fatalf("%s: нет graceful-маркера: %.300q", where, text)
		}
		for _, bad := range []string{dir, leak, "0123456789abcdef", "disk full", "write ", "усечение: не удалось", "повторите попытку", "повторите вызов"} {
			if strings.Contains(text, bad) {
				t.Fatalf("%s: ответ светит %q: %.300q", where, bad, text)
			}
		}
		if res.Meta != nil {
			if _, has := res.Meta[toolOutMetaKey]; has {
				t.Fatalf("%s: tool_out pointer without dump: %#v", where, res.Meta)
			}
		}
		return text
	}
	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	spillWrite = func(*os.File, []byte) (int, error) {
		return 0, &fs.PathError{Op: "write", Path: leak, Err: errors.New("disk full")}
	}
	tools := p1BigTextTools()
	tools["fail-big"] = p1Tool{fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
			&mcp.TextContent{Text: "upstream failure " + strings.Repeat("z", 5000)},
		}}, nil
	}}
	m, calls := p1Manager(t, nil, tools)
	maxBytes := 512
	if need := m.toolOutMarkerNeed(context.Background()); need > maxBytes {
		maxBytes = need
	}
	cs := clientFor(t, m.Server())

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "invoke_command",
		Arguments: map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": maxBytes,
		},
	})
	if err != nil {
		t.Fatalf("invoke_command returned protocol error: %v", err)
	}
	check("invoke_command", res, false)
	if len(resultText(t, res)) > maxBytes || !strings.HasPrefix(resultText(t, res), "xxx") {
		t.Fatalf("invoke_command preview shape: len=%d %.40q", len(resultText(t, res)), resultText(t, res))
	}
	if atomic.LoadInt32(calls) != 1 {
		t.Fatalf("invoke_command calls=%d, want 1", atomic.LoadInt32(calls))
	}

	envRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "invoke_command",
		Arguments: map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": maxBytes, "envelope": true,
		},
	})
	if err != nil {
		t.Fatalf("envelope call returned protocol error: %v", err)
	}
	check("envelope", envRes, false)
	env := envelopeOf(t, envRes)
	if env["ok"] != true || env["truncated"] != true {
		t.Fatalf("envelope after successful upstream spill failure: %#v", env)
	}
	if _, has := env["tool_out"]; has {
		t.Fatalf("envelope points to missing dump: %#v", env["tool_out"])
	}
	if e, has := env["error"]; has && e != "" {
		t.Fatalf("envelope error set on graceful spill failure: %#v", e)
	}
	if atomic.LoadInt32(calls) != 2 {
		t.Fatalf("envelope calls=%d, want 2", atomic.LoadInt32(calls))
	}

	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "big-text", "parameters": map[string]any{"n": 5000}},
	}, "maxBytes": maxBytes})
	if res.IsError {
		t.Fatalf("invoke_many spill failure turned batch into tool error: %s", resultText(t, res))
	}
	check("invoke_many", res, false)
	entries := manyAnswers(t, res)
	if len(entries) != 1 || !entries[0].OK || entries[0].Error != "" {
		t.Fatalf("invoke_many status after graceful spill failure: %+v", entries)
	}
	if s, ok := entries[0].Result.(string); !ok || !strings.Contains(s, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
		t.Fatalf("invoke_many result not graceful preview: %T %v", entries[0].Result, entries[0].Result)
	}
	if atomic.LoadInt32(calls) != 3 {
		t.Fatalf("invoke_many calls=%d, want 3", atomic.LoadInt32(calls))
	}

	// The upstream's own isError is preserved on both direct and batch calls.
	failRes := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "fail-big", "parameters": map[string]any{}, "maxBytes": maxBytes,
	})
	check("invoke_command isError", failRes, true)
	if !strings.Contains(resultText(t, failRes), "upstream failure") {
		t.Fatalf("upstream failure text lost: %.120q", resultText(t, failRes))
	}
	if atomic.LoadInt32(calls) != 4 {
		t.Fatalf("isError calls=%d, want 4", atomic.LoadInt32(calls))
	}
	failBatch := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "fail-big", "parameters": map[string]any{}},
	}, "maxBytes": maxBytes})
	if !failBatch.IsError {
		t.Fatalf("all-failed isError batch lost IsError: %s", resultText(t, failBatch))
	}
	failEntries := manyAnswers(t, failBatch)
	if len(failEntries) != 1 || failEntries[0].OK || !strings.Contains(failEntries[0].Error, "upstream failure") {
		t.Fatalf("isError batch entry: %+v", failEntries)
	}
	// Plain text-only isError elements keep the existing result:null contract;
	// attachment-bearing errors keep a graceful preview (covered in P0 M-03).
	if s, ok := failEntries[0].Result.(string); ok && !strings.Contains(s, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
		t.Fatalf("isError batch preview without marker: %q", s)
	}
	if atomic.LoadInt32(calls) != 5 {
		t.Fatalf("isError batch calls=%d, want 5", atomic.LoadInt32(calls))
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("spill failure left dump files: %v %v", entries, err)
	}
}

// M-04 coverage: the resource/prompt tools share the 256-byte lower bound;
// zero/absent stays "no cap" for catalogs and "default 32768" for payloads.
func TestAgentUXP1M04ResourcePromptMaxBytes(t *testing.T) {
	bigRes := strings.Repeat("R", 80000)
	bigPrompt := strings.Repeat("P", 80000)
	m := p1ResourceManager(t, bigRes, bigPrompt)
	cs := clientFor(t, m.Server())

	for _, mb := range []int{1, 17, 255} {
		cases := []struct {
			name string
			args map[string]any
		}{
			{"list_resources", map[string]any{"maxBytes": mb}},
			{"read_resource", map[string]any{"server": "s", "uri": "test://big", "maxBytes": mb}},
			{"list_prompts", map[string]any{"maxBytes": mb}},
			{"get_prompt", map[string]any{"server": "s", "name": "bigprompt", "maxBytes": mb}},
		}
		for _, tc := range cases {
			res := call(t, cs, tc.name, tc.args)
			if !res.IsError || !strings.Contains(resultText(t, res), "maxBytes") || !strings.Contains(resultText(t, res), "256") {
				t.Fatalf("%s maxBytes=%d: %s", tc.name, mb, resultText(t, res))
			}
		}
	}

	for _, name := range []string{"list_resources", "list_prompts"} {
		absent := call(t, cs, name, map[string]any{})
		zero := call(t, cs, name, map[string]any{"maxBytes": 0})
		for label, res := range map[string]*mcp.CallToolResult{"absent": absent, "zero": zero} {
			text := resultText(t, res)
			if res.IsError || len(text) <= defaultMaxBytes || strings.Contains(text, "[обрезано: ") {
				t.Fatalf("%s %s: len=%d isError=%v text=%.200q", name, label, len(text), res.IsError, text)
			}
		}
	}

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"read_resource", map[string]any{"server": "s", "uri": "test://big"}},
		{"get_prompt", map[string]any{"server": "s", "name": "bigprompt"}},
	} {
		absent := call(t, cs, tc.name, tc.args)
		withZero := map[string]any{"maxBytes": 0}
		for k, v := range tc.args {
			withZero[k] = v
		}
		zero := call(t, cs, tc.name, withZero)
		for label, res := range map[string]*mcp.CallToolResult{"absent": absent, "zero": zero} {
			text := resultText(t, res)
			if res.IsError || len(text) > defaultMaxBytes || !strings.Contains(text, "[обрезано: ") {
				t.Fatalf("%s %s: len=%d isError=%v text=%.200q", tc.name, label, len(text), res.IsError, text)
			}
		}
	}
}

// M-05: one machine-readable pointer shape across _meta, raw fallback and the
// envelope; URL auth hint is explicit; local_path stays local; no secret leaks.
func TestAgentUXP1M05PointerUnified(t *testing.T) {
	const secret = "p1-bearer-secret-must-not-leak"
	const base = "http://127.0.0.1:9220"
	remoteCtx := func() context.Context {
		return stats.WithClientAddr(stats.WithRequestHost(context.Background(), "127.0.0.1:9220"), "203.0.113.5")
	}

	t.Run("text cut raw and envelope share one pointer", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		cfg := &config.Config{
			Servers:   []*config.Server{stdio("s")},
			Transport: &config.HTTPTransport{AuthToken: secret, AuthTokens: []string{secret}},
		}
		m, _ := p1Manager(t, cfg, p1BigTextTools())
		m.ToolOutURL.Store(true)
		m.ToolOutBase = base
		m.SetID = "main"
		cs := clientFor(t, m.Server())

		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 1000, "envelope": true,
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		env := envelopeOf(t, res)
		metaPtr := p1Pointer(t, res)
		envRaw, ok := env["tool_out"]
		if !ok {
			t.Fatalf("в envelope нет tool_out: %#v", env)
		}
		envPtr, ok := envRaw.(map[string]any)
		if !ok {
			t.Fatalf("envelope.tool_out = %T", envRaw)
		}
		if !sameJSON(t, metaPtr, envPtr) {
			t.Fatalf("указатель _meta != envelope.tool_out:\nmeta=%#v\nenv=%#v", metaPtr, envPtr)
		}
		for _, ptr := range []map[string]any{metaPtr, envPtr} {
			if got := asInt(t, ptr["original_bytes"]); got != 5000 {
				t.Fatalf("original_bytes=%d", got)
			}
			if got := asInt(t, ptr["kept_bytes"]); got <= 0 {
				t.Fatalf("kept_bytes=%d", got)
			}
			ref, _ := ptr["ref"].(string)
			url, _ := ptr["url"].(string)
			if url != ref || !strings.HasPrefix(url, base+"/tool-out/main/") || !strings.Contains(url, "?t=") {
				t.Fatalf("ref/url: %q / %q", ref, url)
			}
			if _, ok := ptr["local_path"].(string); !ok {
				t.Fatalf("локальный клиент без local_path: %#v", ptr)
			}
			auth, _ := ptr["auth"].(string)
			if !strings.Contains(auth, "Authorization: Bearer") || !strings.Contains(auth, "?t=") {
				t.Fatalf("auth hint: %q", auth)
			}
		}
		envText, _ := env["text"].(string)
		if !strings.Contains(envText, "Authorization: Bearer") || !strings.Contains(envText, "?t=") {
			t.Fatalf("marker в envelope.text без Bearer/?t=: %q", envText)
		}
		wire, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), secret) {
			t.Fatalf("bearer key утёк в ответ: %s", wire)
		}

		small := call(t, cs, "invoke_command", envelopeArgs("s", "plain"))
		smallEnv := envelopeOf(t, small)
		if _, has := smallEnv["tool_out"]; has {
			t.Fatalf("нетронутый envelope получил tool_out: %#v", smallEnv)
		}
	})

	t.Run("remote pointer has no local_path and keeps url+auth", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := toolOutManager(base, "main")
		out, err := m.truncateResult(remoteCtx(), textResult(5000), 1000)
		if err != nil {
			t.Fatal(err)
		}
		info := p1Pointer(t, out)
		if _, has := info["local_path"]; has {
			t.Fatalf("remote pointer has local_path: %#v", info)
		}
		ref, _ := info["ref"].(string)
		url, _ := info["url"].(string)
		if url == "" || url != ref || !strings.Contains(url, "/tool-out/main/") {
			t.Fatalf("remote ref/url: %#v", info)
		}
		if auth, _ := info["auth"].(string); !strings.Contains(auth, "Authorization: Bearer") || !strings.Contains(auth, "?t=") {
			t.Fatalf("remote auth hint: %#v", info)
		}
		text := resultText(t, out)
		if !strings.Contains(text, "Authorization: Bearer") || !strings.Contains(text, "?t=") {
			t.Fatalf("remote marker: %q", text)
		}
	})

	t.Run("raw fallback carries the same pointer and envelope exposes it", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		tools := p1BigTextTools()
		tools["image"] = p1Tool{fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("q", 5000))},
			}}, nil
		}}
		m, _ := p1Manager(t, nil, tools)
		m.ToolOutURL.Store(true)
		m.ToolOutBase = base
		m.SetID = "main"
		cs := clientFor(t, m.Server())

		raw := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "image", "maxBytes": 1000,
		})
		if raw.IsError {
			t.Fatalf("raw fallback: %s", resultText(t, raw))
		}
		if raw.StructuredContent != nil {
			t.Fatalf("raw fallback получил StructuredContent: %#v", raw.StructuredContent)
		}
		rawPtr := p1Pointer(t, raw)
		if _, has := rawPtr["local_path"]; !has {
			t.Fatalf("локальный raw fallback без local_path: %#v", rawPtr)
		}
		if rawPtr["url"] != rawPtr["ref"] || rawPtr["auth"] == nil {
			t.Fatalf("raw pointer: %#v", rawPtr)
		}
		dumpPath := rawPtr["local_path"].(string)
		dump, err := os.ReadFile(dumpPath)
		if err != nil {
			t.Fatalf("read dump: %v", err)
		}
		if got := asInt(t, rawPtr["original_bytes"]); got != len(dump) {
			t.Fatalf("original_bytes=%d, dump=%d", got, len(dump))
		}
		if got := asInt(t, rawPtr["kept_bytes"]); got != 0 {
			t.Fatalf("raw image-only kept_bytes=%d, want 0", got)
		}
		rawText := resultText(t, raw)
		if !strings.Contains(rawText, "Authorization: Bearer") || !strings.Contains(rawText, "?t=") {
			t.Fatalf("raw fallback marker: %q", rawText)
		}

		envRes := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "image", "maxBytes": 1000, "envelope": true,
		})
		if envRes.IsError {
			t.Fatalf("raw fallback envelope: %s", resultText(t, envRes))
		}
		env := envelopeOf(t, envRes)
		envPtr, ok := env["tool_out"].(map[string]any)
		if !ok {
			t.Fatalf("raw fallback envelope без tool_out: %#v", env)
		}
		if env["truncated"] != true {
			t.Fatalf("raw fallback envelope truncated=%v", env["truncated"])
		}
		metaPtr := p1Pointer(t, envRes)
		if !sameJSON(t, metaPtr, envPtr) {
			t.Fatalf("raw fallback _meta != tool_out:\nmeta=%#v\nenv=%#v", metaPtr, envPtr)
		}

		remoteOut, err := m.truncateResult(remoteCtx(), &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("z", 5000))},
		}}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		remotePtr := p1Pointer(t, remoteOut)
		if _, has := remotePtr["local_path"]; has {
			t.Fatalf("remote raw fallback got local_path: %#v", remotePtr)
		}
		if remotePtr["url"] == nil || remotePtr["auth"] == nil {
			t.Fatalf("remote raw fallback pointer: %#v", remotePtr)
		}
	})

	t.Run("stdio local pointer has ref and local_path without url/auth", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m, _ := p1Manager(t, nil, p1BigTextTools())
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 1000,
		})
		if res.IsError {
			t.Fatalf("stdio invoke_command: %s", resultText(t, res))
		}
		ptr := p1Pointer(t, res)
		local, ok := ptr["local_path"].(string)
		if !ok || local == "" {
			t.Fatalf("stdio pointer без local_path: %#v", ptr)
		}
		ref, ok := ptr["ref"].(string)
		if !ok || !strings.HasPrefix(ref, local+"?t=") || len(ref) <= len(local)+3 {
			t.Fatalf("stdio pointer ref=%q local=%q", ref, local)
		}
		if _, has := ptr["url"]; has {
			t.Fatalf("stdio pointer has url: %#v", ptr)
		}
		if _, has := ptr["auth"]; has {
			t.Fatalf("stdio pointer has auth: %#v", ptr)
		}
		if text := resultText(t, res); strings.Contains(text, "Authorization: Bearer") {
			t.Fatalf("stdio marker mentions Bearer: %q", text)
		}
	})

	t.Run("remote non-HTTP pointer has no local_path ref url auth", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		m := toolOutManager("", "main")
		m.ToolOutURL.Store(false)
		out, err := m.truncateResult(remoteCtx(), textResult(5000), 1000)
		if err != nil {
			t.Fatal(err)
		}
		ptr := p1Pointer(t, out)
		for _, k := range []string{"local_path", "ref", "url", "auth"} {
			if _, has := ptr[k]; has {
				t.Fatalf("remote non-HTTP pointer has %s: %#v", k, ptr)
			}
		}
		if asInt(t, ptr["original_bytes"]) != 5000 || asInt(t, ptr["kept_bytes"]) <= 0 {
			t.Fatalf("remote non-HTTP bytes: %#v", ptr)
		}
	})
}

// M-05 follow-up: mixed structured+image fallback (textFallbackCut) spills the
// full raw result and must expose the same pointer, including envelope.tool_out.
func TestAgentUXP1M05MixedStructuredFallbackPointer(t *testing.T) {
	dumpDir(t, t.TempDir())
	tools := p1BigTextTools()
	tools["mixed"] = p1Tool{
		schema: objectSchema(map[string]any{}),
		fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: strings.Repeat("h", 400)},
					&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("q", 6000))},
				},
				StructuredContent: []any{strings.Repeat("S", 6000)},
			}, nil
		},
	}
	m, _ := p1Manager(t, nil, tools)
	m.ToolOutURL.Store(true)
	m.ToolOutBase = "http://127.0.0.1:9220"
	m.SetID = "main"
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "mixed", "maxBytes": 1000, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("mixed envelope: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["truncated"] != true {
		t.Fatalf("mixed envelope truncated=%v env=%#v", env["truncated"], env)
	}
	ptr, ok := env["tool_out"].(map[string]any)
	if !ok {
		t.Fatalf("mixed envelope без tool_out: %#v", env)
	}
	metaPtr := p1Pointer(t, res)
	if !sameJSON(t, metaPtr, ptr) {
		t.Fatalf("mixed _meta != envelope.tool_out:\nmeta=%#v\nenv=%#v", metaPtr, ptr)
	}
	local, ok := ptr["local_path"].(string)
	if !ok || local == "" {
		t.Fatalf("mixed pointer без local_path: %#v", ptr)
	}
	dump, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read mixed dump: %v", err)
	}
	if got := asInt(t, ptr["original_bytes"]); got != len(dump) {
		t.Fatalf("mixed original_bytes=%d, dump=%d", got, len(dump))
	}
	if got := asInt(t, ptr["kept_bytes"]); got <= 0 || got > 1000 {
		t.Fatalf("mixed kept_bytes=%d", got)
	}
	if text := resultText(t, res); !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("mixed envelope text без маркера: %.200q", text)
	}
}

// M-09: envelope carries prepare_ms and upstream_ms beside total ms; refusals
// keep upstream_ms 0 and no stage is negative.
func TestAgentUXP1M09EnvelopeStages(t *testing.T) {
	tools := p1BigTextTools()
	tools["slow"] = p1Tool{fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		time.Sleep(60 * time.Millisecond)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow ok"}}}, nil
	}}
	m, _ := p1Manager(t, nil, tools)
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", envelopeArgs("s", "slow"))
	if res.IsError {
		t.Fatalf("slow envelope: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	stageVal := func(key string) int {
		t.Helper()
		v, ok := env[key]
		if !ok {
			t.Fatalf("в envelope нет %s: %#v", key, env)
		}
		return asInt(t, v)
	}
	ms, prep, up := stageVal("ms"), stageVal("prepare_ms"), stageVal("upstream_ms")
	if prep < 0 || up < 0 || ms < 0 {
		t.Fatalf("отрицательные стадии: ms=%d prepare=%d upstream=%d", ms, prep, up)
	}
	if up < 40 {
		t.Fatalf("upstream_ms=%d, ожидали >=40 для slow", up)
	}
	if ms < prep+up {
		t.Fatalf("ms=%d < prepare_ms+upstream_ms=%d", ms, prep+up)
	}

	refused := call(t, cs, "invoke_command", map[string]any{
		"server": "nosuch", "command_name": "x", "parameters": map[string]any{}, "envelope": true,
	})
	if !refused.IsError {
		t.Fatalf("nosuch прошёл: %s", resultText(t, refused))
	}
	env = envelopeOf(t, refused)
	ms, prep, up = stageVal("ms"), stageVal("prepare_ms"), stageVal("upstream_ms")
	if env["ok"] != false || up != 0 || prep < 0 || ms < prep+up {
		t.Fatalf("ранний отказ: ok=%v ms=%d prepare=%d upstream=%d", env["ok"], ms, prep, up)
	}
}

// M-09 stage contract: upstream_ms measures the downstream attempt (dial/
// retry/call and accounting), so a slow failed dial with no tools/call still
// reports >0 (it started), while refusals before the attempt report 0.
func TestAgentUXP1M09SlowFailedDialCountsUpstream(t *testing.T) {
	m, _ := p1Manager(t, nil, p1BigTextTools())
	cs := clientFor(t, m.Server())
	first := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "parameters": map[string]any{},
	})
	if first.IsError {
		t.Fatalf("catalog warm-up call: %s", resultText(t, first))
	}
	e := m.find("s")
	if e == nil {
		t.Fatal("server entry missing")
	}
	if sess := e.conn.take(); sess != nil {
		_ = sess.Close()
	}
	var dials atomic.Int32
	const dialDelay = 80 * time.Millisecond
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		dials.Add(1)
		select {
		case <-time.After(dialDelay):
			return nil, errors.New("dial boom")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "parameters": map[string]any{}, "envelope": true,
	})
	wall := time.Since(start)
	env := envelopeOf(t, res)
	if env["ok"] == true {
		t.Fatalf("failed dial reported ok:true: %#v", env)
	}
	if dials.Load() == 0 {
		t.Fatal("manager dial was not attempted")
	}
	up := asInt(t, env["upstream_ms"])
	if up < int(dialDelay/time.Millisecond) {
		t.Fatalf("upstream_ms=%d, want >= %d (slow failed dial attempt); wall=%s env=%#v", up, dialDelay/time.Millisecond, wall, env)
	}
	if wall < dialDelay {
		t.Fatalf("test dial did not sleep: wall=%s", wall)
	}
}

// M-09 coverage: a nested invoke_command envelope also carries both stages.
func TestAgentUXP1M09NestedEnvelopeStages(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["child"] = []nestedToolSpec{{name: "slow", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		time.Sleep(50 * time.Millisecond)
		return nestedText("nested ok"), nil
	}}}
	_, _, cs := agentUXNested(t, f, "child")
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/child", "command_name": "slow", "parameters": map[string]any{}, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("nested envelope: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["ok"] != true {
		t.Fatalf("nested envelope ok=%v env=%#v", env["ok"], env)
	}
	for _, key := range []string{"ms", "prepare_ms", "upstream_ms"} {
		if _, has := env[key]; !has {
			t.Fatalf("nested envelope без %s: %#v", key, env)
		}
	}
	ms, prep, up := asInt(t, env["ms"]), asInt(t, env["prepare_ms"]), asInt(t, env["upstream_ms"])
	if prep < 0 || up < 0 || ms < 0 || up < 30 || ms < prep+up {
		t.Fatalf("nested стадии: ms=%d prepare=%d upstream=%d", ms, prep, up)
	}
}

// M-09: a timeout drops its hung session without harming a concurrent client
// on the same set; the next call gets a fresh session.
func TestAgentUXP1M09TimeoutDropPreservesOtherClients(t *testing.T) {
	var dials int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	entered := make(chan struct{})
	var enteredOnce sync.Once

	m := New(&config.Config{Servers: []*config.Server{stdio("s")}}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		n := atomic.AddInt32(&dials, 1)
		s := mcp.NewServer(&mcp.Implementation{Name: "p1-slow", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if n == 1 {
					enteredOnce.Do(func() { close(entered) })
					<-release
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow"}}}, nil
			})
		s.AddTool(&mcp.Tool{Name: "fast", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fast"}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "p1-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	c1 := clientFor(t, m.Server())
	c2 := clientFor(t, m.Server())

	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	slowCh := make(chan outcome, 1)
	go func() {
		res, err := c1.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "invoke_command",
			Arguments: map[string]any{
				"server": "s", "command_name": "slow", "parameters": map[string]any{}, "timeoutMs": 1000,
			},
		})
		slowCh <- outcome{res, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow не дошёл до апстрима")
	}

	// Второй клиент в то же время получает ответ от той же живой сессии.
	fastStart := time.Now()
	fast := call(t, c2, "invoke_command", map[string]any{
		"server": "s", "command_name": "fast", "parameters": map[string]any{}, "timeoutMs": 5000,
	})
	if fast.IsError || resultText(t, fast) != "fast" {
		t.Fatalf("параллельный fast: %s", resultText(t, fast))
	}
	if d := time.Since(fastStart); d > 2*time.Second {
		t.Fatalf("параллельный fast ждал %s", d)
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("параллельный вызов поднял новую сессию: dials=%d", n)
	}

	var slow outcome
	select {
	case slow = <-slowCh:
	case <-time.After(4 * time.Second):
		t.Fatal("slow не завершился по таймауту")
	}
	if slow.err != nil {
		t.Fatalf("slow call error: %v", slow.err)
	}
	if slow.res == nil || !slow.res.IsError || !strings.Contains(resultText(t, slow.res), "таймаут вызова 1000") {
		t.Fatalf("slow не получил таймаут: %#v", slow.res)
	}

	// Следующий вызов обязан поднять свежую сессию и ответить.
	next := call(t, c2, "invoke_command", map[string]any{
		"server": "s", "command_name": "fast", "parameters": map[string]any{}, "timeoutMs": 5000,
	})
	if next.IsError || resultText(t, next) != "fast" {
		t.Fatalf("вызов после таймаута: %s", resultText(t, next))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("после таймаута dials=%d, ждали 2 (свежая сессия)", n)
	}

	// Поздний ответ старого зависшего обработчика не должен ронять свежую сессию.
	releaseOnce.Do(func() { close(release) })
	again := call(t, c2, "invoke_command", map[string]any{
		"server": "s", "command_name": "fast", "parameters": map[string]any{}, "timeoutMs": 5000,
	})
	if again.IsError || resultText(t, again) != "fast" {
		t.Fatalf("вызов после освобождения старой сессии: %s", resultText(t, again))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("поздний ответ старой сессии сбросил свежую: dials=%d", n)
	}
}

// M-09 follow-up: when another call is still in flight on the shared session
// as the first one times out, the timed-out session must be detached at once
// (next call dials fresh) without aborting the neighbor. Actual guarantee:
// dropSessionIf detaches the cache entry immediately and closes the old
// session in a goroutine; the SDK ClientSession.Close is graceful and waits
// for in-flight requests to return before terminating, so the neighbor on the
// old session finishes normally; new callers use a fresh session.
// Limitation: the old session stays open until all its in-flight calls end
// (each bounded by its own timeoutMs); a stuck neighbor delays only old
// session cleanup, not new callers.
func TestAgentUXP1M09TimeoutDropDoesNotAbortParallelCall(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	entered := make(chan struct{}, 2)
	var calls int32
	var dials int32

	m := New(&config.Config{Servers: []*config.Server{stdio("s")}}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		s := mcp.NewServer(&mcp.Implementation{Name: "p1-parallel", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "block", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				n := atomic.AddInt32(&calls, 1)
				entered <- struct{}{}
				<-release
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("done-%d", n)}}}, nil
			})
		s.AddTool(&mcp.Tool{Name: "fast", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fast"}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "p1-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	c1 := clientFor(t, m.Server())
	c2 := clientFor(t, m.Server())

	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	firstCh := make(chan outcome, 1)
	go func() {
		res, err := c1.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "invoke_command",
			Arguments: map[string]any{
				"server": "s", "command_name": "block", "parameters": map[string]any{}, "timeoutMs": 1000,
			},
		})
		firstCh <- outcome{res, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("первый block не дошёл до апстрима")
	}

	secondCh := make(chan outcome, 1)
	go func() {
		res, err := c2.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "invoke_command",
			Arguments: map[string]any{
				"server": "s", "command_name": "block", "parameters": map[string]any{}, "timeoutMs": 5000,
			},
		})
		secondCh <- outcome{res, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("второй block не дошёл до апстрима")
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("два параллельных вызова на разных сессиях: dials=%d", n)
	}

	var first outcome
	select {
	case first = <-firstCh:
	case <-time.After(4 * time.Second):
		t.Fatal("первый вызов не завершился по таймауту")
	}
	if first.err != nil || first.res == nil || !first.res.IsError || !strings.Contains(resultText(t, first.res), "таймаут вызова 1000") {
		t.Fatalf("первый вызов без ожидаемого таймаута: err=%v res=%#v", first.err, first.res)
	}

	// Второй вызов всё ещё в полёте: таймаут первого не должен его оборвать.
	select {
	case second := <-secondCh:
		t.Fatalf("второй параллельный вызов оборван таймаутом первого: err=%v res=%#v", second.err, second.res)
	case <-time.After(200 * time.Millisecond):
	}

	// Кэш уже отвязан от зависшей сессии: новый вызов идёт на свежую сессию
	// и отвечает, пока сосед ещё сидит на старой.
	fresh := call(t, c1, "invoke_command", map[string]any{
		"server": "s", "command_name": "fast", "parameters": map[string]any{}, "timeoutMs": 5000,
	})
	if fresh.IsError || resultText(t, fresh) != "fast" {
		t.Fatalf("новый вызов на свежей сессии: %s", resultText(t, fresh))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("новый вызов при живой старой сессии: dials=%d, ждали 2", n)
	}

	releaseOnce.Do(func() { close(release) })
	var second outcome
	select {
	case second = <-secondCh:
	case <-time.After(3 * time.Second):
		t.Fatal("второй вызов не завершился после release")
	}
	if second.err != nil || second.res == nil || second.res.IsError || !strings.HasPrefix(resultText(t, second.res), "done-") {
		t.Fatalf("второй параллельный вызов пострадал: err=%v res=%#v", second.err, second.res)
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("второй вызов поднимал новую сессию: dials=%d", n)
	}

	// Следующий вызов после завершения соседа переиспользует свежую сессию.
	next := call(t, c2, "invoke_command", map[string]any{
		"server": "s", "command_name": "fast", "parameters": map[string]any{}, "timeoutMs": 5000,
	})
	if next.IsError || resultText(t, next) != "fast" {
		t.Fatalf("вызов после таймаута: %s", resultText(t, next))
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("после таймаута dials=%d, ждали 2 (свежая сессия)", n)
	}
}

// M-07 п.4: differing command/command_name is a conflict, not a request to
// pick one; equal values and the single-alias form keep working; missing both
// keeps the old hint.
func TestAgentUXP1M07AliasConflict(t *testing.T) {
	m, calls := p1Manager(t, nil, p1BigTextTools())
	cs := clientFor(t, m.Server())

	conflict := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "command": "not-plain",
	})
	if !conflict.IsError {
		t.Fatalf("расхождение прошло: %s", resultText(t, conflict))
	}
	if text := resultText(t, conflict); !strings.Contains(text, "command и command_name должны совпадать") || strings.Contains(text, "укажите") {
		t.Fatalf("ошибка конфликта: %q", text)
	}
	if n := atomic.LoadInt32(calls); n != 0 {
		t.Fatalf("конфликт дошёл до апстрима: calls=%d", n)
	}

	conflictEnv := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "command": "not-plain", "envelope": true,
	})
	if !conflictEnv.IsError {
		t.Fatalf("конфликт с envelope прошёл: %s", resultText(t, conflictEnv))
	}
	env := envelopeOf(t, conflictEnv)
	if env["ok"] != false {
		t.Fatalf("envelope конфликта: %#v", env)
	}
	if errText, _ := env["error"].(string); !strings.Contains(errText, "command и command_name должны совпадать") {
		t.Fatalf("envelope.error конфликта: %q", errText)
	}

	equal := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "plain", "command": "plain",
	})
	if equal.IsError || resultText(t, equal) != "ok" {
		t.Fatalf("равные alias/name: %s", resultText(t, equal))
	}
	onlyAlias := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command": "plain",
	})
	if onlyAlias.IsError || resultText(t, onlyAlias) != "ok" {
		t.Fatalf("только command: %s", resultText(t, onlyAlias))
	}
	missing := call(t, cs, "invoke_command", map[string]any{"server": "s"})
	if !missing.IsError || !strings.Contains(resultText(t, missing), "укажите command_name (или command)") {
		t.Fatalf("пустые имена: %q", resultText(t, missing))
	}
	many := call(t, cs, "invoke_many", map[string]any{"calls": []any{map[string]any{
		"server": "s", "command_name": "plain", "command": "not-plain",
	}}})
	if !many.IsError || !strings.Contains(resultText(t, many), "command и command_name должны совпадать") {
		t.Fatalf("invoke_many конфликт: %q", resultText(t, many))
	}
}

// Nested-path spill failure: the inner answer fits the inner limit (<1 MiB),
// the outer set has a tiny maxBytes and its dump write fails after the nested
// upstream call succeeded. The outer result keeps the upstream status and a
// bounded preview, never leaks the dump path, and the upstream runs once.
func TestAgentUXP1NestedSpillFailureGraceful(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	leak := filepath.Join(dir, "0123456789abcdef.txt")
	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	spillWrite = func(*os.File, []byte) (int, error) {
		return 0, &fs.PathError{Op: "write", Path: leak, Err: errors.New("disk full")}
	}

	for _, tc := range []struct {
		name    string
		isError bool
	}{
		{"success", false},
		{"upstream isError", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			full := "nested-head-" + strings.Repeat("q", 5000)
			f := newNestedFixture(t)
			f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				res := nestedText(full)
				res.IsError = tc.isError
				return res, nil
			}}}
			inner := newNestedInner(t, []*config.Server{stdio("big")}, f)
			f.sets["infra"] = inner
			outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
			maxBytes := 512
			if need := outer.toolOutMarkerNeed(context.Background()); need > maxBytes {
				maxBytes = need
			}
			cs := clientFor(t, outer.Server())

			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "invoke_command",
				Arguments: map[string]any{
					"server": "infra/big", "command_name": "big", "maxBytes": maxBytes,
				},
			})
			if err != nil {
				t.Fatalf("invoke_command returned protocol error: %v", err)
			}
			if res.IsError != tc.isError {
				t.Fatalf("IsError=%v want %v: %.200q", res.IsError, tc.isError, resultText(t, res))
			}
			text := resultText(t, res)
			if !strings.Contains(text, "полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте") {
				t.Fatalf("no graceful spill marker: %.300q", text)
			}
			if !strings.HasPrefix(text, "nested-head-") {
				t.Fatalf("upstream preview head lost: %.120q", text)
			}
			if len(text) > maxBytes {
				t.Fatalf("preview exceeds maxBytes: len=%d", len(text))
			}
			for _, bad := range []string{dir, leak, "0123456789abcdef", "disk full", "write ", "усечение: не удалось"} {
				if strings.Contains(text, bad) {
					t.Fatalf("nested spill failure leaked %q: %.300q", bad, text)
				}
			}
			if res.Meta != nil {
				if _, has := res.Meta[toolOutMetaKey]; has {
					t.Fatalf("nested spill failure left tool_out pointer: %#v", res.Meta)
				}
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("upstream calls=%d want 1", got)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatalf("nested spill failure left dumps: %v %v", entries, err)
			}
		})
	}
}
