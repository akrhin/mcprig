package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// fixUpstream is an in-memory downstream carrying the answer shapes the
// envelope, refusal and parity tests classify. boom overrides the upstream
// error text of the "boom" tool.
func fixUpstream(calls *int32, boom string) func(context.Context) (*mcp.ClientSession, error) {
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
		textResult := func(text string) *mcp.CallToolResult {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
		}
		add("echo", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return textResult("echo:ok"), nil
		})
		add("fastmcp-array", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw, err := json.Marshal([]map[string]any{{
				"name_path": "wafEngine/decompressRequestContent",
				"kind":      12,
			}})
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "лог fastmcp"}},
				StructuredContent: map[string]any{"result": string(raw)},
			}, nil
		})
		add("array-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return textResult("[1, 2, 3]"), nil
		})
		add("code-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return textResult("> 137: foo()"), nil
		})
		add("small-structured-big-text", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text := strings.Repeat("log line ", parseN(req)) + "TAIL_C_F1"
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: text}},
				StructuredContent: map[string]any{"ok": true, "value": "small"},
			}, nil
		})
		add("multi-text", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: "первый"},
				&mcp.TextContent{Text: "второй"},
			}}, nil
		})
		add("strict", objectSchema(map[string]any{
			"query":       map[string]any{"type": "string"},
			"libraryName": map[string]any{"type": "string"},
		}, "query", "libraryName"), func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return textResult("strict ok"), nil
		})
		add("boom", empty, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: boom}}}, nil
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
			return textResult(strings.Repeat("x", parseN(req))), nil
		})
		add("image", withN, func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("q", parseN(req)))},
			}}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

func fixManager(t *testing.T, cfg *config.Config, calls *int32, boom string) *Manager {
	t.Helper()
	if boom == "" {
		boom = "апстрим упал"
	}
	m := New(cfg, "test", nil)
	up := fixUpstream(calls, boom)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func fixAlphaCS(t *testing.T, cfg *config.Config, boom string) *mcp.ClientSession {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{Servers: []*config.Server{stdio("alpha")}}
	}
	return clientFor(t, fixManager(t, cfg, nil, boom).Server())
}

// 2.1: branch C F1 — small structuredContent survives, big text Content is cut
// with the text marker, so the envelope must still report truncated=true.
func TestEnvelopeTruncatedBranchCSmallStructuredBigText(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("s")}}, nil, "")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "small-structured-big-text",
		"parameters": map[string]any{"n": 5000}, "maxBytes": 1000, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("envelope до truncate вернул ошибку: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["ok"] != true || env["truncated"] != true {
		t.Fatalf("ветка C F1: ok=%v truncated=%v, want true/true: %v", env["ok"], env["truncated"], env)
	}
	text, _ := env["text"].(string)
	if !strings.Contains(text, "[обрезано: ") {
		t.Fatalf("text без маркера усечения: %q", text)
	}
	if strings.Contains(text, "TAIL_C_F1") {
		t.Fatalf("text сохранил хвост лога: %q", text)
	}
	wantData := map[string]any{"ok": true, "value": "small"}
	if !sameJSON(t, env["data"], wantData) {
		t.Fatalf("data = %#v, want исходный маленький structuredContent %#v", env["data"], wantData)
	}
	data, _ := env["data"].(map[string]any)
	if _, exists := data["_mcprig_truncated"]; exists {
		t.Fatalf("в data появился _mcprig_truncated: %v", data)
	}
}

// 2.2: envelope.data parses JSON arrays both in FastMCP's {"result":"..."}
// wrapper and in text-only answers; non-JSON text stays nil data.
func TestEnvelopeDataParsesJSONArrays(t *testing.T) {
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("s")}}, nil, "")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", envelopeArgs("s", "fastmcp-array"))
	env := envelopeOf(t, res)
	if res.IsError || env["ok"] != true {
		t.Fatalf("fastmcp-array envelope: %s", resultText(t, res))
	}
	arr, ok := env["data"].([]any)
	if !ok || len(arr) != 1 {
		t.Fatalf("fastmcp-array data не массив из 1 элемента: %T %#v", env["data"], env["data"])
	}
	item, ok := arr[0].(map[string]any)
	if !ok || item["name_path"] != "wafEngine/decompressRequestContent" || asInt(t, item["kind"]) != 12 {
		t.Fatalf("fastmcp-array data = %#v", env["data"])
	}

	res = call(t, cs, "invoke_command", envelopeArgs("s", "array-text"))
	env = envelopeOf(t, res)
	if res.IsError || env["text"] != "[1, 2, 3]" {
		t.Fatalf("array-text envelope: %s", resultText(t, res))
	}
	arr, ok = env["data"].([]any)
	if !ok || len(arr) != 3 {
		t.Fatalf("array-text data не массив из 3 элементов: %T %#v", env["data"], env["data"])
	}
	for i, want := range []int{1, 2, 3} {
		if got := asInt(t, arr[i]); got != want {
			t.Fatalf("array-text data[%d] = %T %v, want %d", i, arr[i], arr[i], want)
		}
	}

	// Directly через envelopeResult числа разобранного массива — json.Number:
	// UseNumber сохраняет точные литералы (MCP-клиент на проводе тоже видит
	// json.Number).
	direct := m.envelopeResult("s", "array-text", time.Now(), &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "[1, 2, 3]"}},
	}, nil)
	denv, ok := direct.StructuredContent.(map[string]any)
	if !ok || denv["text"] != "[1, 2, 3]" {
		t.Fatalf("direct envelope = %#v", direct.StructuredContent)
	}
	darr, ok := denv["data"].([]any)
	if !ok || len(darr) != 3 {
		t.Fatalf("direct data не массив из 3 элементов: %T %#v", denv["data"], denv["data"])
	}
	for i, want := range []string{"1", "2", "3"} {
		got, ok := darr[i].(json.Number)
		if !ok || string(got) != want {
			t.Fatalf("direct data[%d] = %T %v, want json.Number %v", i, darr[i], darr[i], want)
		}
	}

	res = call(t, cs, "invoke_command", envelopeArgs("s", "code-text"))
	env = envelopeOf(t, res)
	if res.IsError || env["text"] != "> 137: foo()" || env["data"] != nil || env["truncated"] != false {
		t.Fatalf("code-text envelope = %v", env)
	}
}

// 2.3: every post-strictArgs local refusal reaches the caller inside the
// envelope with ok:false and a non-empty error; IsError stays true.
func TestEnvelopeRefusalsAfterStrictArgs(t *testing.T) {
	type refusalCase struct {
		name        string
		setup       func(t *testing.T) (*mcp.ClientSession, map[string]any)
		server      string
		command     string
		errContains []string
		check       func(t *testing.T, res *mcp.CallToolResult, env map[string]any)
	}

	const boomSecret = "Qp2v" + "N4bR6tY1Zx9K"
	quarantineSetup := func(t *testing.T) (*mcp.ClientSession, map[string]any) {
		lock := lockPath(t)
		first := descriptorManager(t, "v1", lock)
		cs1 := clientFor(t, first.Server())
		catalog(t, cs1)
		if res := invoke(t, cs1, "echo"); res.IsError {
			t.Fatalf("v1 не одобрен: %s", resultText(t, res))
		}
		second := descriptorManager(t, "v2", lock)
		cs2 := clientFor(t, second.Server())
		catalog(t, cs2)
		return cs2, map[string]any{
			"server": "alpha", "command_name": "echo",
			"parameters": map[string]any{"text": "hi"}, "envelope": true,
		}
	}
	nestedSetup := func(t *testing.T) (*mcp.ClientSession, map[string]any) {
		f := newNestedFixture(t)
		f.tools["lemonade"] = []nestedToolSpec{{name: "echo"}}
		inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
		f.sets["infra"] = inner
		outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
		return clientFor(t, outer.Server()), map[string]any{
			"server": "infra/nosuch", "command_name": "echo",
			"parameters": map[string]any{}, "envelope": true,
		}
	}

	cases := []refusalCase{
		{
			name: "timeoutMs 999",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "alpha", "command_name": "echo",
					"parameters": map[string]any{}, "timeoutMs": 999, "envelope": true,
				}
			},
			server: "alpha", command: "echo",
			errContains: []string{"timeoutMs", "1000", "600000"},
		},
		{
			name: "timeoutMs 600001",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "alpha", "command_name": "echo",
					"parameters": map[string]any{}, "timeoutMs": 600001, "envelope": true,
				}
			},
			server: "alpha", command: "echo",
			errContains: []string{"timeoutMs", "1000", "600000"},
		},
		{
			name: "no command_name nor command",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "alpha", "parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "alpha", command: "",
			errContains: []string{"укажите command_name (или command)"},
		},
		{
			name: "command_name differs from command",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "alpha", "command_name": "echo", "command": "boom",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "alpha", command: "echo",
			errContains: []string{"command и command_name должны совпадать"},
		},
		{
			name: "empty server",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "", "command_name": "echo",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "", command: "echo",
			errContains: []string{"server обязателен"},
		},
		{
			name: "unknown server",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				return fixAlphaCS(t, nil, ""), map[string]any{
					"server": "no-such-server-f4", "command_name": "echo",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "no-such-server-f4", command: "echo",
			errContains: []string{"неизвестный сервер", "no-such-server-f4"},
		},
		{
			name: "preflight refusal",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				cs := fixAlphaCS(t, nil, "")
				cat := call(t, cs, "list_commands", map[string]any{"server": "alpha"})
				if cat.IsError {
					t.Fatalf("list_commands: %s", resultText(t, cat))
				}
				return cs, map[string]any{
					"server": "alpha", "command_name": "strict",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "alpha", command: "strict",
			errContains: []string{"параметры неполные"},
		},
		{
			name: "policy block",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				srv := stdio("alpha")
				srv.Permissions = &config.Permissions{Rules: []config.Rule{{
					Pattern: "blocked-*", Action: config.PermissionDeny, Message: "только чтение",
				}}}
				cs := fixAlphaCS(t, &config.Config{Servers: []*config.Server{srv}}, "")
				return cs, map[string]any{
					"server": "alpha", "command_name": "blocked-tool",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "alpha", command: "blocked-tool",
			errContains: []string{"Blocked by mcprig policy", "только чтение"},
			check: func(t *testing.T, res *mcp.CallToolResult, _ map[string]any) {
				if got := res.Meta["lazyMcpPolicy"]; got != "blocked" {
					t.Fatalf("Meta.lazyMcpPolicy = %v, want blocked", got)
				}
			},
		},
		{
			name:   "quarantine block",
			setup:  quarantineSetup,
			server: "alpha", command: "echo",
			errContains: []string{"Инструмент изменился и заблокирован карантином: alpha/echo"},
			check: func(t *testing.T, res *mcp.CallToolResult, _ map[string]any) {
				if got := res.Meta["lazyMcpPolicy"]; got != "quarantine" {
					t.Fatalf("Meta.lazyMcpPolicy = %v, want quarantine", got)
				}
			},
		},
		{
			name: "upstream isError scrubbed",
			setup: func(t *testing.T) (*mcp.ClientSession, map[string]any) {
				srv := stdio("alpha")
				srv.Env = map[string]string{"API_TOKEN": boomSecret}
				cs := fixAlphaCS(t, &config.Config{Servers: []*config.Server{srv}}, "апстрим упал "+boomSecret)
				return cs, map[string]any{
					"server": "alpha", "command_name": "boom",
					"parameters": map[string]any{}, "envelope": true,
				}
			},
			server: "alpha", command: "boom",
			errContains: []string{"апстрим упал", "***"},
			check: func(t *testing.T, _ *mcp.CallToolResult, env map[string]any) {
				for _, key := range []string{"error", "text"} {
					if got, _ := env[key].(string); strings.Contains(got, boomSecret) {
						t.Fatalf("env[%q] утёк секретом: %q", key, got)
					}
				}
			},
		},
		{
			name:   "nested unknown child",
			setup:  nestedSetup,
			server: "infra/nosuch", command: "echo",
			errContains: []string{"неизвестный сервер", "infra/nosuch", "нет сервера"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs, args := tc.setup(t)
			res := call(t, cs, "invoke_command", args)
			if res == nil {
				t.Fatal("CallTool вернул nil")
			}
			if !res.IsError {
				t.Fatalf("ожидался IsError=true: %s", resultText(t, res))
			}
			env := envelopeOf(t, res)
			if len(env) != 10 {
				t.Fatalf("error envelope должен иметь 10 ключей: %v", env)
			}
			if env["ok"] != false {
				t.Fatalf("ok = %v, want false: %v", env["ok"], env)
			}
			if env["server"] != tc.server || env["command"] != tc.command {
				t.Fatalf("server/command = %v/%v, want %q/%q", env["server"], env["command"], tc.server, tc.command)
			}
			if text, _ := env["text"].(string); text == "" {
				t.Fatalf("env.text пуст: %v", env)
			} else {
				errText, _ := env["error"].(string)
				if errText == "" {
					t.Fatalf("env.error пуст: %v", env)
				}
				for _, want := range tc.errContains {
					if !strings.Contains(errText, want) {
						t.Fatalf("env.error не содержит %q: %q", want, errText)
					}
					if !strings.Contains(text, want) {
						t.Fatalf("env.text не содержит %q: %q", want, text)
					}
				}
			}
			if tc.check != nil {
				tc.check(t, res, env)
			}
		})
	}
}

// 2.3 pin: strictArgs errors and a non-boolean envelope stay plain isError
// without the envelope, exactly as the docs promise.
func TestInvokeCommandEnvelopePreDeferErrorsStayPlain(t *testing.T) {
	var calls int32
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("alpha")}}, &calls, "")
	cs := clientFor(t, m.Server())

	cases := []struct {
		name string
		args map[string]any
		want []string
	}{
		{
			name: "extra top-level key",
			args: map[string]any{
				"server": "alpha", "command_name": "echo",
				"parameters": map[string]any{}, "envelope": true, "bogus": 1,
			},
			want: []string{"лишние ключи: bogus", "допустимые:", "envelope"},
		},
		{
			name: "non-boolean envelope",
			args: map[string]any{
				"server": "alpha", "command_name": "echo",
				"parameters": map[string]any{}, "envelope": "yes",
			},
			want: []string{"envelope", "ожидался тип", "логическое"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := call(t, cs, "invoke_command", tc.args)
			if !res.IsError {
				t.Fatalf("ожидался isError=true: %s", resultText(t, res))
			}
			if res.StructuredContent != nil {
				t.Fatalf("до-defer ошибка получила structuredContent (не голый isError): %#v", res.StructuredContent)
			}
			text := resultText(t, res)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Fatalf("текст не содержит %q: %q", want, text)
				}
			}
			if strings.HasPrefix(strings.TrimSpace(text), "{") {
				t.Fatalf("до-defer ошибка похожа на envelope JSON: %q", text)
			}
		})
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("до-defer ошибки дошли до апстрима %d раз", n)
	}
}

// 2.4: envelopeResult scrubs the error and the text/JSON copy with all set
// secrets, including a secret owned only by another server B.
func TestEnvelopeErrorScrubsOtherServerSecret(t *testing.T) {
	const secretB = "Pq7K" + "3m9Qp2vN4bR6tY1"
	srvA := stdio("alpha")
	srvB := stdio("beta")
	srvB.Env = map[string]string{"OTHER_TOKEN": secretB}
	m := New(&config.Config{Servers: []*config.Server{srvA, srvB}}, "test", nil)
	defer m.Close()

	e := m.find("alpha")
	if e == nil {
		t.Fatal("нет записи alpha")
	}
	if slices.Contains(e.secretList(), secretB) {
		t.Fatalf("секрет beta не должен принадлежать alpha: %v", e.secretList())
	}
	if !slices.Contains(m.allSecrets(), secretB) {
		t.Fatalf("секрет beta не попал в allSecrets(): %v", m.allSecrets())
	}

	res := &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: "boom " + secretB + " end"}},
	}
	out := m.envelopeResult("alpha", "echo", time.Now(), res, nil)
	if out == nil || !out.IsError {
		t.Fatalf("envelopeResult потерял IsError: %#v", out)
	}
	env, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("нет envelope в structuredContent: %T", out.StructuredContent)
	}
	errText, _ := env["error"].(string)
	if errText == "" || strings.Contains(errText, secretB) || !strings.Contains(errText, "***") {
		t.Fatalf("env.error не заскраблен секретом B: %q", errText)
	}
	textField, _ := env["text"].(string)
	if strings.Contains(textField, secretB) || !strings.Contains(textField, "***") {
		t.Fatalf("env.text не заскраблен секретом B: %q", textField)
	}
	contentText := out.Content[0].(*mcp.TextContent).Text
	if strings.Contains(contentText, secretB) || !strings.Contains(contentText, "***") {
		t.Fatalf("content[0].text содержит секрет B: %q", contentText)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(contentText), &parsed); err != nil {
		t.Fatalf("content[0].text не JSON: %v (%q)", err, contentText)
	}
	if !sameJSON(t, parsed, env) {
		t.Fatalf("content[0].text != structuredContent:\ntext=%s\nenv=%#v", contentText, env)
	}
}

// 2.5a: envelope is not an allowed invoke_many call key; the whole batch is
// rejected before anything runs.
func TestInvokeManyRejectsEnvelopeInCall(t *testing.T) {
	var calls int32
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("alpha")}}, &calls, "")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{
			"server": "alpha", "command_name": "echo",
			"parameters": map[string]any{}, "envelope": true,
		},
		map[string]any{
			"server": "alpha", "command_name": "echo", "parameters": map[string]any{},
		},
	}})
	if !res.IsError {
		t.Fatalf("envelope внутри calls принят: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{
		"calls[0]: лишние ключи: envelope",
		"Допустимые: server, command_name, command, parameters, timeoutMs",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("текст не содержит %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отклонённый батч выполнил %d вызовов", n)
	}
}

// 2.5b: joinText separates multiple text Content blocks with "\n" in envelope.text.
func TestEnvelopeJoinsMultipleTextBlocks(t *testing.T) {
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("s")}}, nil, "")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", envelopeArgs("s", "multi-text"))
	if res.IsError {
		t.Fatalf("multi-text envelope: %s", resultText(t, res))
	}
	env := envelopeOf(t, res)
	if env["ok"] != true || env["text"] != "первый\nвторой" || env["data"] != nil {
		t.Fatalf("multi-text envelope = %v", env)
	}
}

func cutHeadAndSizes(t *testing.T, s string) (string, string) {
	t.Helper()
	const prefix = "\n[обрезано: "
	i := strings.Index(s, prefix)
	if i < 0 {
		t.Fatalf("нет маркера усечения: %.120q", s)
	}
	rest := s[i+len(prefix):]
	j := strings.Index(rest, " байт,")
	if j < 0 {
		t.Fatalf("маркер без размеров: %q", rest)
	}
	return s[:i], rest[:j]
}

func withoutCutRefs(t *testing.T, v any) map[string]any {
	t.Helper()
	root, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("structured result не объект: %T", v)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет _mcprig_truncated: %#v", root)
	}
	if ref, ok := meta["ref"].(string); !ok || ref == "" {
		t.Fatalf("в маркере нет ref: %v", meta)
	}
	delete(meta, "ref")
	if lp, ok := meta["local_path"]; ok {
		if s, ok := lp.(string); !ok || s == "" {
			t.Fatalf("в маркере пустой local_path: %v", meta)
		}
		delete(meta, "local_path")
	}
	return root
}

// p.4 parity: for a truncated answer invoke_command's client-visible value and
// invoke_many[0].result have the same type and value for each truncateResult+
// truncatedValue branch (only the per-dump ref/token differs).
func TestInvokeCommandAndInvokeManyTruncatedParity(t *testing.T) {
	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("s")}}, nil, "")
	cs := clientFor(t, m.Server())

	manyOne := func(t *testing.T, params map[string]any, maxBytes int) manyAnswer {
		t.Helper()
		res := call(t, cs, "invoke_many", map[string]any{
			"maxBytes": maxBytes,
			"calls": []any{map[string]any{
				"server": "s", "command_name": params["command"], "parameters": params["parameters"],
			}},
		})
		if res.IsError {
			t.Fatalf("invoke_many %v: %s", params["command"], resultText(t, res))
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || !out[0].OK {
			t.Fatalf("invoke_many ответ: %+v", out)
		}
		return out[0]
	}
	invokeOne := func(t *testing.T, command string, parameters map[string]any, maxBytes int) *mcp.CallToolResult {
		t.Helper()
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": command,
			"parameters": parameters, "maxBytes": maxBytes,
		})
		if res.IsError {
			t.Fatalf("invoke_command %s: %s", command, resultText(t, res))
		}
		return res
	}

	// Structured over the cap: both expose the same _mcprig_truncated object.
	cmd := invokeOne(t, "big-structured", map[string]any{"n": 30}, 1000)
	many := manyOne(t, map[string]any{"command": "big-structured", "parameters": map[string]any{"n": 30}}, 1000)
	cmdObj, ok := cmd.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("invoke_command structuredContent: %T", cmd.StructuredContent)
	}
	manyObj, ok := many.Result.(map[string]any)
	if !ok {
		t.Fatalf("invoke_many result: %T", many.Result)
	}
	if !sameJSON(t, withoutCutRefs(t, cmdObj), withoutCutRefs(t, manyObj)) {
		t.Fatalf("structured parity расходятся:\ncmd=%#v\nmany=%#v", cmdObj, manyObj)
	}

	// Text over the cap: both are the same cut string (same head and sizes).
	cmd = invokeOne(t, "big-text", map[string]any{"n": 5000}, 1000)
	many = manyOne(t, map[string]any{"command": "big-text", "parameters": map[string]any{"n": 5000}}, 1000)
	cmdText := resultText(t, cmd)
	manyText, ok := many.Result.(string)
	if !ok {
		t.Fatalf("invoke_many text result: %T", many.Result)
	}
	cmdHead, cmdSizes := cutHeadAndSizes(t, cmdText)
	manyHead, manySizes := cutHeadAndSizes(t, manyText)
	if cmdHead != manyHead || cmdSizes != manySizes {
		t.Fatalf("text parity расходятся: cmd head/sizes=%q/%q, many=%q/%q", cmdHead, cmdSizes, manyHead, manySizes)
	}

	// Raw (image) over the cap: both become the same cut string.
	cmd = invokeOne(t, "image", map[string]any{"n": 50000}, 1000)
	many = manyOne(t, map[string]any{"command": "image", "parameters": map[string]any{"n": 50000}}, 1000)
	cmdText = resultText(t, cmd)
	manyText, ok = many.Result.(string)
	if !ok {
		t.Fatalf("invoke_many raw result: %T", many.Result)
	}
	cmdHead, cmdSizes = cutHeadAndSizes(t, cmdText)
	manyHead, manySizes = cutHeadAndSizes(t, manyText)
	if cmdHead != manyHead || cmdSizes != manySizes {
		t.Fatalf("raw parity расходятся: cmd head/sizes=%q/%q, many=%q/%q", cmdHead, cmdSizes, manyHead, manySizes)
	}

	// Branch C F1: the small structuredContent survives intact on both sides.
	cmd = invokeOne(t, "small-structured-big-text", map[string]any{"n": 5000}, 1000)
	many = manyOne(t, map[string]any{"command": "small-structured-big-text", "parameters": map[string]any{"n": 5000}}, 1000)
	if !sameJSON(t, cmd.StructuredContent, many.Result) {
		t.Fatalf("branch C parity расходятся:\ncmd=%#v\nmany=%#v", cmd.StructuredContent, many.Result)
	}
	if text := resultText(t, cmd); !strings.Contains(text, "[обрезано: ") || strings.Contains(text, "TAIL_C_F1") {
		t.Fatalf("invoke_command branch C text не усечён: %q", text)
	}
}
