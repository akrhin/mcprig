package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// resultUpstream is an in-memory downstream with one tool per answer shape
// the envelope has to classify.
func resultUpstream(calls *int32) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		add := func(name string, schema any, fn func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)) {
			s.AddTool(&mcp.Tool{Name: name, InputSchema: schema}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if calls != nil {
					atomic.AddInt32(calls, 1)
				}
				return fn(req)
			})
		}
		empty := objectSchema(map[string]any{})
		withN := objectSchema(map[string]any{"n": map[string]any{"type": "integer"}})
		parseN := func(req *mcp.CallToolRequest) int {
			var in struct {
				N int `json:"n"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			return in.N
		}
		add("structured", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "лог вызова"}},
				StructuredContent: map[string]any{
					"data":    map[string]any{"items": []any{float64(1), float64(2)}},
					"message": "ok",
				},
			}, nil
		})
		add("fastmcp-json", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": `{"items":[1]}`},
			}, nil
		})
		add("fastmcp-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				StructuredContent: map[string]any{"result": "обычный текст"},
			}, nil
		})
		add("json-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: `{"a":1}`}},
			}, nil
		})
		add("plain-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "просто текст"}},
			}, nil
		})
		add("boom", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: "апстрим упал"}},
			}, nil
		})
		add("big-structured", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			items := make([]any, parseN(req))
			for i := range items {
				items[i] = strings.Repeat("z", 100)
			}
			return &mcp.CallToolResult{
				StructuredContent: map[string]any{"data": map[string]any{"list": items}},
			}, nil
		})
		add("big-text", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", parseN(req))}},
			}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

func resultManager(t *testing.T, calls *int32) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("s")}}, "test", nil)
	up := resultUpstream(calls)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func envelopeArgs(server, command string) map[string]any {
	return map[string]any{
		"server": server, "command_name": command,
		"parameters": map[string]any{}, "envelope": true,
	}
}

func envelopeOf(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	env, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("нет envelope в structuredContent: %T %#v", res.StructuredContent, res.StructuredContent)
	}
	text := resultText(t, res)
	parsed, ok := decodeNumberJSON(t, []byte(text)).(map[string]any)
	if !ok {
		t.Fatalf("content[0].text не JSON-объект: %q", text)
	}
	if !reflect.DeepEqual(parsed, env) {
		t.Fatalf("content[0].text != structuredContent:\ntext=%s\nenv=%#v", text, env)
	}
	return env
}

func TestWantEnvelope(t *testing.T) {
	cases := []struct {
		name string
		args json.RawMessage
		want bool
	}{
		{"absent nil", nil, false},
		{"absent object", json.RawMessage(`{}`), false},
		{"null", json.RawMessage(`{"envelope":null}`), false},
		{"false", json.RawMessage(`{"envelope":false}`), false},
		{"true", json.RawMessage(`{"envelope":true}`), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := wantEnvelope(c.args)
			if err != nil {
				t.Fatalf("wantEnvelope(%s): %v", c.args, err)
			}
			if got != c.want {
				t.Fatalf("wantEnvelope(%s) = %v, want %v", c.args, got, c.want)
			}
		})
	}
	for _, args := range []json.RawMessage{
		json.RawMessage(`{"envelope":"yes"}`),
		json.RawMessage(`{"envelope":1}`),
		json.RawMessage(`{"envelope":{}}`),
		json.RawMessage(`{"envelope":[]}`),
		json.RawMessage(`{"envelope":`),
	} {
		t.Run("bad "+string(args), func(t *testing.T) {
			got, err := wantEnvelope(args)
			if err == nil {
				t.Fatalf("wantEnvelope(%s) = %v, nil; want error", args, got)
			}
			if got {
				t.Fatalf("wantEnvelope(%s) = true on error", args)
			}
		})
	}
	_, err := wantEnvelope(json.RawMessage(`{"envelope":"yes"}`))
	if err == nil || !strings.Contains(err.Error(), "envelope") || !strings.Contains(err.Error(), "ожидался тип") {
		t.Fatalf("ошибка типа envelope невнятная: %v", err)
	}
}

func TestInvokeCommandWithoutEnvelopeShapes(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "s")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "structured", "parameters": map[string]any{"n": 2},
	})
	if res.IsError {
		t.Fatalf("structured без envelope: %s", resultText(t, res))
	}
	if res.StructuredContent == nil {
		t.Fatalf("structuredContent пропал без envelope: %#v", res)
	}
	obj := res.StructuredContent.(map[string]any)
	if _, exists := obj["_mcprig_truncated"]; exists {
		t.Fatalf("под лимитом появился _mcprig_truncated: %v", obj)
	}
	if list := obj["data"].(map[string]any)["list"].([]any); len(list) != 2 {
		t.Fatalf("structuredContent изменён: %v", obj)
	}

	res = call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if res.IsError || resultText(t, res) != "s:hi" || res.StructuredContent != nil {
		t.Fatalf("text-only без envelope изменился: %#v (%q)", res, resultText(t, res))
	}
}

func TestInvokeCommandAndInvokeManyShareResultForm(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "s")
	cs := clientFor(t, m.Server())

	cmdStructured := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "structured", "parameters": map[string]any{"n": 2},
	})
	if cmdStructured.IsError {
		t.Fatalf("invoke_command structured: %s", resultText(t, cmdStructured))
	}
	manyStructured := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "s", "command_name": "structured", "parameters": map[string]any{"n": 2}},
	}})
	if manyStructured.IsError {
		t.Fatalf("invoke_many structured: %s", resultText(t, manyStructured))
	}
	ans := manyAnswers(t, manyStructured)
	if len(ans) != 1 || !ans[0].OK {
		t.Fatalf("invoke_many structured ответ: %+v", ans)
	}
	if !reflect.DeepEqual(cmdStructured.StructuredContent, ans[0].Result) {
		t.Fatalf("structured form differs:\ncmd=%#v\nmany=%#v", cmdStructured.StructuredContent, ans[0].Result)
	}

	cmdText := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if cmdText.IsError {
		t.Fatalf("invoke_command text: %s", resultText(t, cmdText))
	}
	manyText := call(t, cs, "invoke_many", map[string]any{"calls": []any{echoCall("s", "hi", 0)}})
	if manyText.IsError {
		t.Fatalf("invoke_many text: %s", resultText(t, manyText))
	}
	ans = manyAnswers(t, manyText)
	if len(ans) != 1 || !ans[0].OK {
		t.Fatalf("invoke_many text ответ: %+v", ans)
	}
	if got := resultText(t, cmdText); !reflect.DeepEqual(got, ans[0].Result) {
		t.Fatalf("text form differs: cmd=%#v many=%#v", got, ans[0].Result)
	}
}

func TestInvokeCommandEnvelopeShapes(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	m := resultManager(t, nil)
	cs := clientFor(t, m.Server())

	// structuredContent object + non-empty text.
	res := call(t, cs, "invoke_command", envelopeArgs("s", "structured"))
	if res.IsError {
		t.Fatalf("envelope structured: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if len(env) != 9 {
		t.Fatalf("ok envelope должен иметь ровно 9 ключей: %v", env)
	}
	for _, k := range []string{"ok", "server", "command", "ms", "text", "data", "truncated"} {
		if _, ok := env[k]; !ok {
			t.Fatalf("в ok envelope нет ключа %q: %v", k, env)
		}
	}
	if env["ok"] != true || env["server"] != "s" || env["command"] != "structured" ||
		env["text"] != "лог вызова" || env["truncated"] != false {
		t.Fatalf("поля envelope structured: %v", env)
	}
	if asInt(t, env["ms"]) < 0 {
		t.Fatalf("ms отрицательное: %v", env["ms"])
	}
	wantData := map[string]any{
		"data":    map[string]any{"items": []any{float64(1), float64(2)}},
		"message": "ok",
	}
	if !sameJSON(t, env["data"], wantData) {
		t.Fatalf("data structured = %#v, want %#v", env["data"], wantData)
	}

	// FastMCP wrapper with JSON string inside result.
	res = call(t, cs, "invoke_command", envelopeArgs("s", "fastmcp-json"))
	env = envelopeOf(t, res)
	if res.IsError || env["ok"] != true || env["text"] != "лог fastmcp" {
		t.Fatalf("fastmcp-json envelope: %s", resultText(t, res))
	}
	if !sameJSON(t, env["data"], map[string]any{"items": []any{float64(1)}}) {
		t.Fatalf("fastmcp-json data = %#v", env["data"])
	}

	// FastMCP wrapper with plain text: keep the original object.
	res = call(t, cs, "invoke_command", envelopeArgs("s", "fastmcp-text"))
	env = envelopeOf(t, res)
	if res.IsError || env["ok"] != true {
		t.Fatalf("fastmcp-text envelope: %s", resultText(t, res))
	}
	if !reflect.DeepEqual(env["data"], map[string]any{"result": "обычный текст"}) {
		t.Fatalf("fastmcp-text data = %#v", env["data"])
	}

	// Text-only valid JSON.
	res = call(t, cs, "invoke_command", envelopeArgs("s", "json-text"))
	env = envelopeOf(t, res)
	if res.IsError || env["text"] != `{"a":1}` || env["truncated"] != false {
		t.Fatalf("json-text envelope: %s", resultText(t, res))
	}
	if !sameJSON(t, env["data"], map[string]any{"a": float64(1)}) {
		t.Fatalf("json-text data = %#v", env["data"])
	}

	// Text-only plain text.
	res = call(t, cs, "invoke_command", envelopeArgs("s", "plain-text"))
	env = envelopeOf(t, res)
	if res.IsError || env["text"] != "просто текст" || env["data"] != nil || env["truncated"] != false {
		t.Fatalf("plain-text envelope: %v", env)
	}

	// Upstream isError=true.
	res = call(t, cs, "invoke_command", envelopeArgs("s", "boom"))
	if !res.IsError {
		t.Fatalf("upstream IsError потерян: %s", resultText(t, res))
	}
	env = envelopeOf(t, res)
	if env["ok"] != false || env["text"] != "апстрим упал" || env["error"] == nil || env["error"] == "" {
		t.Fatalf("boom envelope: %v", env)
	}
	if len(env) != 10 {
		t.Fatalf("error envelope должен иметь 10 ключей: %v", env)
	}

	// Structured answer over maxBytes: truncated=true, marker stays in data.
	bigArgs := envelopeArgs("s", "big-structured")
	bigArgs["parameters"] = map[string]any{"n": 30}
	bigArgs["maxBytes"] = 1000
	res = call(t, cs, "invoke_command", bigArgs)
	env = envelopeOf(t, res)
	if res.IsError || env["ok"] != true || env["truncated"] != true {
		t.Fatalf("big-structured envelope: %s", resultText(t, res))
	}
	bigData, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("big-structured data: %T", env["data"])
	}
	if _, ok := bigData["_mcprig_truncated"]; !ok {
		t.Fatalf("в data нет _mcprig_truncated: %v", bigData)
	}
	if s, _ := env["text"].(string); !strings.Contains(s, "_mcprig_truncated") {
		t.Fatalf("text не сохранил маркер усечения: %q", s)
	}

	// Text-only answer over maxBytes: truncated=true, data=null, marker in text.
	textArgs := envelopeArgs("s", "big-text")
	textArgs["parameters"] = map[string]any{"n": 5000}
	textArgs["maxBytes"] = 1000
	res = call(t, cs, "invoke_command", textArgs)
	env = envelopeOf(t, res)
	if res.IsError || env["ok"] != true || env["truncated"] != true || env["data"] != nil {
		t.Fatalf("big-text envelope: %v", env)
	}
	if s, _ := env["text"].(string); !strings.Contains(s, "[обрезано: ") {
		t.Fatalf("text без маркера усечения: %q", s)
	}

	// timeoutMs meta survives the envelope wrapping.
	timeoutArgs := envelopeArgs("s", "structured")
	timeoutArgs["timeoutMs"] = 5000
	res = call(t, cs, "invoke_command", timeoutArgs)
	if res.IsError {
		t.Fatalf("envelope с timeoutMs: %s", resultText(t, res))
	}
	if got := asInt(t, res.Meta["timeoutMs"]); got != 5000 {
		t.Fatalf("Meta.timeoutMs потерян в envelope: %v", res.Meta)
	}
}

func TestInvokeCommandEnvelopeValidationAndStrictArgs(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{}, "envelope": "yes",
	})
	if !res.IsError {
		t.Fatalf("envelope строкой принят: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{"envelope", "ожидался тип", "логическое", "строка"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ошибка envelope: нет %q в %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("неверный envelope поднял апстрим: %d соединений", n)
	}

	res = call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{}, "bogus": 1,
	})
	if !res.IsError {
		t.Fatalf("посторонний ключ принят: %s", resultText(t, res))
	}
	text = resultText(t, res)
	if !strings.Contains(text, "лишние ключи: bogus") || !strings.Contains(text, "допустимые:") ||
		!strings.Contains(text, "envelope") {
		t.Fatalf("strictArgs не перечисляет envelope: %q", text)
	}

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var invoke *mcp.Tool
	for _, tool := range tools.Tools {
		if tool.Name == "invoke_command" {
			invoke = tool
		}
	}
	if invoke == nil {
		t.Fatal("нет инструмента invoke_command")
	}
	schema := invoke.InputSchema.(map[string]any)
	props := schema["properties"].(map[string]any)
	envProp, ok := props["envelope"].(map[string]any)
	if !ok || envProp["type"] != "boolean" {
		t.Fatalf("в схеме нет boolean envelope: %v", props["envelope"])
	}
	if !strings.Contains(invoke.Description, "envelope") {
		t.Fatalf("в описании invoke_command нет envelope: %q", invoke.Description)
	}
	if _, ok := schema["anyOf"]; ok {
		t.Fatalf("anyOf invoke_command должен быть снят: %v", schema["anyOf"])
	}
	if req, ok := schema["required"].([]any); !ok || len(req) != 1 || req[0] != "server" {
		t.Fatalf("required invoke_command = %v, want [server]", schema["required"])
	}
}

func TestInvokeManyPreflightPerItemAndScrub(t *testing.T) {
	const secret = "Pq7" + "K3m9Qp2vN4bR6tY1"
	var calls int32
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	upstream := typedUpstream(&calls, objectSchema(map[string]any{
		"items": map[string]any{"type": "array"},
	}, "items"))
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	if !slices.Contains(m.allSecrets(), secret) {
		t.Fatalf("тестовый секрет не попал в allSecrets(): %v", m.allSecrets())
	}

	bad := map[string]any{"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"items": "not-array", secret: "x"}}
	good := map[string]any{"server": "alpha", "command_name": "typed",
		"parameters": map[string]any{"items": []any{"ok"}}}
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{bad, good}})
	if res.IsError {
		t.Fatalf("частичный отказ уронил веер: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 2 {
		t.Fatalf("ответов %d, want 2", len(out))
	}
	if out[0].OK {
		t.Fatalf("calls[0] должен быть отказом: %+v", out[0])
	}
	if !strings.Contains(out[0].Error, "неверный тип параметров") ||
		!strings.Contains(out[0].Error, "items") {
		t.Fatalf("calls[0] не назвал тип: %q", out[0].Error)
	}
	if strings.Contains(out[0].Error, secret) {
		t.Fatalf("секрет утёк в ошибку preflight веера: %q", out[0].Error)
	}
	if !strings.Contains(out[0].Error, "***") {
		t.Fatalf("в ошибке preflight веера нет маски: %q", out[0].Error)
	}
	if !out[1].OK || out[1].Result != "ok" {
		t.Fatalf("calls[1] должен пройти: %+v", out[1])
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("валидный вызов дошёл %d раз, ожидали 1", n)
	}

	// Все вызовы невалидны: IsError=true, ошибки на месте.
	allBad := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "alpha", "command_name": "typed", "parameters": map[string]any{"items": "nope"}},
		map[string]any{"server": "alpha", "command_name": "typed", "parameters": map[string]any{"items": 5}},
	}})
	if !allBad.IsError {
		t.Fatalf("полностью плохой веер не IsError: %s", resultText(t, allBad))
	}
	out = manyAnswers(t, allBad)
	if len(out) != 2 || out[0].OK || out[1].OK {
		t.Fatalf("ответы полностью плохого веера: %+v", out)
	}
	for i, ans := range out {
		if !strings.Contains(ans.Error, "неверный тип параметров") {
			t.Fatalf("calls[%d] без preflightError: %q", i, ans.Error)
		}
	}
}

// The per-item runManyCallAt refusal scrubs secrets on its own (without
// relying on invokeMany's post-scrub): pins the branch directly.
func TestRunManyCallPreflightScrubsSecret(t *testing.T) {
	const secret = "N4bR6tY1" + "Zx9K7m2Q"
	var calls int32
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	upstream := typedUpstream(&calls, objectSchema(map[string]any{
		"items": map[string]any{"type": "array"},
	}, "items"))
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})

	params, err := json.Marshal(map[string]any{"items": "not-array", secret: "x"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var ans manyAnswer
	ctx := context.Background()
	err = m.runManyCallAt(ctx, ctx, "label", m.find("alpha"), "",
		manyCall{Server: "alpha", CommandName: "typed", Parameters: params},
		0, defaultMaxBytes, &ans, time.Now())
	if err == nil {
		t.Fatal("runManyCallAt должен вернуть preflight-ошибку")
	}
	text := err.Error()
	if strings.Contains(text, secret) {
		t.Fatalf("runManyCallAt не скрабит секрет: %q", text)
	}
	if !strings.Contains(text, "***") || !strings.Contains(text, "неверный тип параметров") {
		t.Fatalf("runManyCallAt preflight потерял суть: %q", text)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("preflight дошёл до апстрима: %d", n)
	}
}

func TestNestedPreflightTypeScrubsSecret(t *testing.T) {
	const secret = "N3stS3" + "cretQp2vN4bR"
	var calls int32
	f := newNestedFixture(t)
	f.raw["lemonade"] = typedUpstream(&calls, objectSchema(map[string]any{
		"items": map[string]any{"type": "array"},
		secret:  map[string]any{"type": "string"},
	}, "items"))
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	infra := stdio("infra")
	infra.Env = map[string]string{"API_TOKEN": secret}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{infra}}, f)
	outer.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	if !slices.Contains(outer.allSecrets(), secret) {
		t.Fatalf("тестовый секрет не попал в allSecrets(): %v", outer.allSecrets())
	}
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "typed",
		"parameters": map[string]any{"items": "not-array", secret: 42},
	})
	if !res.IsError {
		t.Fatalf("вложенный неверный тип принят: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("секрет утёк в ошибку вложенного preflight: %q", text)
	}
	for _, want := range []string{"неверный тип параметров", "items", "***", "infra/lemonade/typed"} {
		if !strings.Contains(text, want) {
			t.Fatalf("вложенный preflight: нет %q в %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("вложенный preflight дошёл до апстрима: %d", n)
	}

	// Валидный вложенный вызов с envelope=true: обёртка применяется и на
	// путевом пути invoke_command.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "typed",
		"parameters": map[string]any{"items": []any{}}, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("вложенный envelope: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["ok"] != true || env["server"] != "infra/lemonade" || env["command"] != "typed" ||
		env["text"] != "ok" {
		t.Fatalf("поля вложенного envelope: %v", env)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("валидный вложенный вызов дошёл %d раз, ожидали 1", n)
	}

	// invoke_many runManyNested: тот же preflightError, отказ в слоте пачки.
	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "infra/lemonade", "command_name": "typed",
			"parameters": map[string]any{"items": "not-array", secret: 42}},
	}})
	if !res.IsError {
		t.Fatalf("вложенный invoke_many с неверным типом не IsError: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || out[0].OK {
		t.Fatalf("вложенный invoke_many ответ: %+v", out)
	}
	if strings.Contains(out[0].Error, secret) ||
		!strings.Contains(out[0].Error, "***") ||
		!strings.Contains(out[0].Error, "неверный тип параметров") {
		t.Fatalf("вложенный invoke_many preflight: %q", out[0].Error)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("отказ вложенного runManyNested дошёл до апстрима: %d", n)
	}
}

func TestRecordNestedCallScrubsUnionSecrets(t *testing.T) {
	const secret = "Un10n" + "Sec7Zx71Qp"
	srvA := stdio("alpha")
	srvB := stdio("beta")
	srvB.Env = map[string]string{"OTHER_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srvA, srvB}}, "test", nil)
	defer m.Close()
	e := m.find("alpha")
	if e == nil {
		t.Fatal("нет записи alpha")
	}
	if slices.Contains(e.secretList(), secret) {
		t.Fatalf("секрет beta не должен принадлежать alpha: %v", e.secretList())
	}

	_, err := m.recordNestedCall(context.Background(), "label", e, "alpha/rest", "tool", time.Now(), nil,
		errors.New("ошибка с "+secret))
	if err == nil {
		t.Fatal("recordNestedCall потерял ошибку")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("recordNestedCall не скрабит секрет чужой записи в ошибке: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("в ошибке recordNestedCall нет маски: %q", err.Error())
	}

	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ответ с " + secret}}}
	out, err := m.recordNestedCall(context.Background(), "label", e, "alpha/rest", "tool", time.Now(), res, nil)
	if err != nil {
		t.Fatalf("recordNestedCall на результате вернул ошибку: %v", err)
	}
	text := joinText(out.Content)
	if strings.Contains(text, secret) {
		t.Fatalf("recordNestedCall не скрабит секрет чужой записи в результате: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("в результате recordNestedCall нет маски: %q", text)
	}
}

func TestUnknownToolSuggestionInInvokeCommandAndMany(t *testing.T) {
	const secret = "Fzzy" + "S3cr3tZx9K7"
	var dials int32
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": secret}
	m := testManager(&config.Config{Servers: []*config.Server{srv}}, &dials, 0)
	defer m.Close()
	if err := m.storeTools(context.Background(), m.find("alpha"), []*mcp.Tool{{Name: "echo"}}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "ecoh", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("опечатка в invoke_command прошла: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "возможно, вы имели в виду") || !strings.Contains(text, `"echo"`) {
		t.Fatalf("invoke_command: нет подсказки echo: %q", text)
	}
	if strings.Contains(text, secret) {
		t.Fatalf("секрет утёк в подсказку invoke_command: %q", text)
	}

	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "alpha", "command_name": "ecoh", "parameters": map[string]any{}},
	}})
	if !res.IsError {
		t.Fatalf("опечатка в invoke_many прошла: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || out[0].OK {
		t.Fatalf("invoke_many ответ: %+v", out)
	}
	if !strings.Contains(out[0].Error, "возможно, вы имели в виду") ||
		!strings.Contains(out[0].Error, `"echo"`) {
		t.Fatalf("invoke_many: нет подсказки echo: %q", out[0].Error)
	}
	if strings.Contains(out[0].Error, secret) {
		t.Fatalf("секрет утёк в подсказку invoke_many: %q", out[0].Error)
	}
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("подсказка подняла апстрим: %d соединений", n)
	}
}
