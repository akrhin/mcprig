package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// resourceUpstream is a downstream server carrying both surfaces the proxy can
// expose: two resources and one prompt. No network, no child process.
func resourceUpstream(ctx context.Context) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	bodies := map[string]string{
		"test://open/one":   "открытый ресурс",
		"test://secret/one": "секретные данные",
		"test://big":        strings.Repeat("я", 100_000),
	}
	for uri, body := range bodies {
		uri, body := uri, body
		s.AddResource(&mcp.Resource{URI: uri, Name: uri, MIMEType: "text/plain"}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: req.Params.URI, MIMEType: "text/plain", Text: body},
			}}, nil
		})
	}
	s.AddPrompt(&mcp.Prompt{
		Name:        "greet",
		Description: "приветствие",
		Arguments:   []*mcp.PromptArgument{{Name: "who", Required: true}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{
			Role:    "user",
			Content: &mcp.TextContent{Text: "hello " + req.Params.Arguments["who"]},
		}}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
}

func resourceManager(t *testing.T, cfg *config.Config) *Manager {
	t.Helper()
	m := New(cfg, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return resourceUpstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// TestResourceReadRequiresExpose: without expose the client sees no resource and
// a direct call is refused; with expose the same call returns the content.
func TestResourceReadRequiresExpose(t *testing.T) {
	closed := stdio("alpha")
	shut := resourceManager(t, &config.Config{Servers: []*config.Server{closed}})
	cs := clientFor(t, shut.Server())
	res := call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://open/one"})
	if !res.IsError || !strings.Contains(resultText(t, res), "не отдаёт ресурсы") {
		t.Fatalf("без expose ожидался отказ, got %q", resultText(t, res))
	}

	open := stdio("alpha")
	open.Expose = []string{config.ExposeResources}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{open}})
	res = call(t, clientFor(t, m.Server()), "read_resource", map[string]any{"server": "alpha", "uri": "test://open/one"})
	if res.IsError || !strings.Contains(resultText(t, res), "открытый ресурс") {
		t.Fatalf("с expose ожидалось содержимое, got %q", resultText(t, res))
	}
}

// TestPermissionsApplyToResources: a rule addresses a resource as resource:<uri>,
// so the ordinary vocabulary works and a neighbour URI still passes.
// TestNotExposedNamesTheServersThatHaveIt: a server without resources must send
// the agent to the ones that have them, not to the config file.
func TestNotExposedNamesTheServersThatHaveIt(t *testing.T) {
	shut := stdio("alpha")
	open := stdio("beta")
	open.Expose = []string{config.ExposeResources}
	prompt := stdio("gamma")
	prompt.Expose = []string{config.ExposePrompts}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{shut, open, prompt}})
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "list_resources", map[string]any{"server": "alpha"}))
	if !strings.Contains(text, "есть у: beta") || strings.Contains(text, "gamma") {
		t.Fatalf("ресурсы: ожидался beta без gamma, got %q", text)
	}
	text = resultText(t, call(t, cs, "list_prompts", map[string]any{"server": "beta"}))
	if !strings.Contains(text, "есть у: gamma") {
		t.Fatalf("промпты: ожидался gamma, got %q", text)
	}
}

func TestPermissionsApplyToResources(t *testing.T) {
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposeResources}
	cfg := &config.Config{
		Servers: []*config.Server{srv},
		Permissions: &config.Permissions{Rules: []config.Rule{
			{Pattern: "resource:test://secret/*", Action: config.PermissionDeny, Message: "секрет закрыт"},
		}},
	}
	m := resourceManager(t, cfg)
	cs := clientFor(t, m.Server())

	res := call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://secret/one"})
	if !res.IsError || !strings.Contains(resultText(t, res), "🚫 Blocked by mcprig policy: секрет закрыт") {
		t.Fatalf("deny: got %q", resultText(t, res))
	}
	res = call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://open/one"})
	if res.IsError || !strings.Contains(resultText(t, res), "открытый ресурс") {
		t.Fatalf("соседний uri должен проходить, got %q", resultText(t, res))
	}
}

// TestResourceTruncatedAndSpilled: a big resource is cut at the default cap and
// the whole one lands in a dump file named by the marker.
func TestResourceTruncatedAndSpilled(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposeResources}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{srv}})

	res := call(t, clientFor(t, m.Server()), "read_resource", map[string]any{"server": "alpha", "uri": "test://big"})
	// Text-only ответ режется как текст: голова плюс маркер, полный — в файле.
	text := resultText(t, res)
	if len(text) > defaultMaxBytes {
		t.Fatalf("ответ %d байт больше лимита %d", len(text), defaultMaxBytes)
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 || !strings.Contains(text[i:], "полный ответ — ") || !strings.HasSuffix(text, "]") {
		t.Fatalf("нет признака усечения: %q", text[:min(len(text), 200)])
	}
	path := dumpPath(t, text)
	if !strings.HasPrefix(path, dir) {
		t.Fatalf("дамп не в тестовом каталоге: %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("файл полного ответа: %v", err)
	}
	if info.Size() < 150_000 {
		t.Errorf("полный ответ короче ожидаемого: %d байт", info.Size())
	}
}

// TestPromptsListAndGet: the list names the prompt and its argument, and an
// argument reaches the upstream.
// Отказ читателя не повторяет имя сервера: префикс уже ставит withSession.
func TestResourceErrorsNameServerOnce(t *testing.T) {
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposeResources, config.ExposePrompts}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{srv}})
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://nope"}))
	if strings.Contains(text, "alpha: alpha:") {
		t.Fatalf("двойной префикс сервера: %q", text)
	}
	if got := strings.Count(text, "alpha:"); got != 1 {
		t.Fatalf("имя сервера встречается %d раз, want 1: %q", got, text)
	}

	text = resultText(t, call(t, cs, "get_prompt", map[string]any{"server": "alpha", "name": "nope"}))
	if strings.Contains(text, "alpha: alpha:") {
		t.Fatalf("двойной префикс сервера: %q", text)
	}
	if got := strings.Count(text, "alpha:"); got != 1 {
		t.Fatalf("имя сервера встречается %d раз, want 1: %q", got, text)
	}
}

func TestPromptsListAndGet(t *testing.T) {
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposePrompts}
	m := resourceManager(t, &config.Config{Servers: []*config.Server{srv}})
	cs := clientFor(t, m.Server())

	var listed []promptInfo
	if err := json.Unmarshal([]byte(resultText(t, call(t, cs, "list_prompts", map[string]any{"server": "alpha"}))), &listed); err != nil {
		t.Fatalf("list_prompts: %v", err)
	}
	if len(listed) != 1 || listed[0].Name != "greet" || len(listed[0].Arguments) != 1 || !listed[0].Arguments[0].Required {
		t.Fatalf("list_prompts: %+v", listed)
	}

	out := resultText(t, call(t, cs, "get_prompt", map[string]any{
		"server": "alpha", "name": "greet", "arguments": map[string]any{"who": "мир"},
	}))
	if !strings.Contains(out, "hello мир") {
		t.Fatalf("аргумент не дошёл до upstream: %q", out)
	}

	// A prompt is refused when the server exposes resources only.
	only := stdio("alpha")
	only.Expose = []string{config.ExposeResources}
	other := resourceManager(t, &config.Config{Servers: []*config.Server{only}})
	res := call(t, clientFor(t, other.Server()), "get_prompt", map[string]any{"server": "alpha", "name": "greet"})
	if !res.IsError || !strings.Contains(resultText(t, res), "не отдаёт промпты") {
		t.Fatalf("промпты без expose: %q", resultText(t, res))
	}
}

// TestResourceCallsAreRateLimited: the limit counts the meta-tool, so a burst of
// distinct URIs cannot slip past it one bucket each.
func TestResourceCallsAreRateLimited(t *testing.T) {
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposeResources}
	cfg := &config.Config{
		Servers:   []*config.Server{srv},
		RateLimit: &config.RateLimit{PerMinute: 1, Burst: 1},
	}
	m := resourceManager(t, cfg)
	cs := clientFor(t, m.Server())

	if res := call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://open/one"}); res.IsError {
		t.Fatalf("первый вызов: %q", resultText(t, res))
	}
	res := call(t, cs, "read_resource", map[string]any{"server": "alpha", "uri": "test://big"})
	if !res.IsError || !strings.Contains(resultText(t, res), "лимит") {
		t.Fatalf("второй вызов по другому uri должен быть отбит лимитом, got %q", resultText(t, res))
	}
}

// TestReadResourceServesProxySkillWithoutServer: skill:// resources belong to
// the proxy itself (skills extension), so their bytes need uri alone; a
// non-skill uri without server still names the working option.
func TestReadResourceServesProxySkillWithoutServer(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/mcprig-usage/SKILL.md"})
	if res.IsError {
		t.Fatalf("skill без server: %q", resultText(t, res))
	}
	var contents []*mcp.ResourceContents
	if err := json.Unmarshal([]byte(resultText(t, res)), &contents); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(contents) != 1 || contents[0].URI != "skill://mcprig/mcprig-usage/SKILL.md" || contents[0].Text == "" {
		t.Fatalf("contents = %+v", contents)
	}

	res = call(t, cs, "read_resource", map[string]any{"uri": "notes://welcome"})
	if !res.IsError || !strings.Contains(resultText(t, res), "skill://mcprig/") {
		t.Fatalf("сообщение не называет рабочий вариант: %q", resultText(t, res))
	}
}

// TestReadResourceSchemaRequiresOnlyURI: server is required for a downstream
// resource only, so the schema must not force it on proxy-owned skill:// URIs.
func TestReadResourceSchemaRequiresOnlyURI(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var schema map[string]any
	for _, tool := range res.Tools {
		if tool.Name == "read_resource" {
			schema, _ = tool.InputSchema.(map[string]any)
		}
	}
	if schema == nil {
		t.Fatal("нет схемы read_resource")
	}
	if required, _ := schema["required"].([]any); len(required) != 1 || required[0] != "uri" {
		t.Fatalf("required = %v, want только uri", required)
	}
	props, _ := schema["properties"].(map[string]any)
	server, _ := props["server"].(map[string]any)
	desc, _ := server["description"].(string)
	if !strings.Contains(desc, "skill://mcprig/") {
		t.Fatalf("описание server не называет исключение: %q", desc)
	}
}

// TestListResourcesAllServers: no server lists every exposing server, keyed by
// name; a server without expose is absent rather than empty.
func TestListResourcesAllServers(t *testing.T) {
	with := stdio("alpha")
	with.Expose = []string{config.ExposeResources}
	without := stdio("beta")
	m := resourceManager(t, &config.Config{Servers: []*config.Server{with, without}})

	var out map[string][]resourceInfo
	if err := json.Unmarshal([]byte(resultText(t, call(t, clientFor(t, m.Server()), "list_resources", nil))), &out); err != nil {
		t.Fatalf("list_resources: %v", err)
	}
	if len(out["alpha"]) != 3 || len(out["beta"]) != 0 {
		t.Fatalf("list_resources: %+v", out)
	}
}

// D14: скилл downstream-сервера (агрегированного/вложенного набора) читается
// по одному uri, без server: байты приходят от владельца, а не пустой ответ.
// То же через MCP resources/read — байты совпадают с исходными.
func TestReadResourceServesDownstreamSkillWithoutServer(t *testing.T) {
	md := skillMarkdown("alpha", "alpha из вложенного набора.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
	})
	m, _ := skillsTestManager(t, &config.Config{Servers: exposedSkills("west")},
		map[string]*skillUpstream{"west": {pages: [][]downstream.SkillManifest{{man}}, files: files}})
	cs := clientFor(t, m.Server())

	const uri = "skill://mcprig/west/alpha/SKILL.md"
	res := call(t, cs, "read_resource", map[string]any{"uri": uri})
	if res.IsError {
		t.Fatalf("read_resource без server: %s", resultText(t, res))
	}
	var contents []*mcp.ResourceContents
	if err := json.Unmarshal([]byte(resultText(t, res)), &contents); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(contents) != 1 || contents[0].URI != uri || contents[0].Text != string(md) {
		t.Fatalf("contents = %+v", contents)
	}

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("resources/read: %v", err)
	}
	if len(rr.Contents) != 1 || rr.Contents[0].Text != string(md) {
		t.Fatalf("resources/read contents = %+v", rr.Contents)
	}
}

// D15: три неполных набора аргументов дают три разных совета под случай.
func TestReadResourceMissingArgsAdvice(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	cases := []struct {
		name   string
		args   map[string]any
		want   []string
		absent []string
	}{
		{
			"uri пуст",
			map[string]any{"server": "alpha"},
			[]string{"uri обязателен", "test://open/one"},
			[]string{"server и uri обязательны", "downstream-ресурса"},
		},
		{
			"server пуст, не скилл",
			map[string]any{"uri": "notes://welcome"},
			[]string{"server обязателен для downstream-ресурса", "skill://mcprig/<server>/<имя>/SKILL.md"},
			[]string{"server и uri обязательны", "uri обязателен:"},
		},
		{
			"оба пусты",
			map[string]any{},
			[]string{"server и uri обязательны", "skill://mcprig/<server>/<имя>/SKILL.md"},
			[]string{"uri обязателен:", "downstream-ресурса"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := call(t, cs, "read_resource", c.args)
			text := resultText(t, res)
			if !res.IsError {
				t.Fatalf("ожидался отказ: %q", text)
			}
			for _, want := range c.want {
				if !strings.Contains(text, want) {
					t.Fatalf("нет совета %q: %q", want, text)
				}
			}
			for _, absent := range c.absent {
				if strings.Contains(text, absent) {
					t.Fatalf("совет повторяет чужой случай %q: %q", absent, text)
				}
			}
		})
	}
}

// emptyResourceUpstream объявляет обе поверхности, но не отдаёт ни одного
// ресурса и ни одного промпта: список обязан прийти как [].
func emptyResourceUpstream(ctx context.Context) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "empty", Version: "test"},
		&mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{
			Resources: &mcp.ResourceCapabilities{},
			Prompts:   &mcp.PromptCapabilities{},
		}})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
}

// TestListResourcesPromptsEmptyAlwaysArrays: успешный ответ всегда несёт ключ
// resources/prompts с массивом: с server пустой ответ — [], без server и без
// expose-серверов — {"resources": []} / {"prompts": []}, а не {}.
func TestListResourcesPromptsEmptyAlwaysArrays(t *testing.T) {
	t.Run("server with zero items", func(t *testing.T) {
		empty := stdio("empty")
		empty.Expose = []string{config.ExposeResources, config.ExposePrompts}
		m := New(&config.Config{Servers: []*config.Server{empty}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			return emptyResourceUpstream(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())

		for _, tool := range []string{"list_resources", "list_prompts"} {
			res := call(t, cs, tool, map[string]any{"server": "empty"})
			if res.IsError {
				t.Fatalf("%s: %s", tool, resultText(t, res))
			}
			text := strings.TrimSpace(resultText(t, res))
			var arr []json.RawMessage
			if err := json.Unmarshal([]byte(text), &arr); err != nil || arr == nil || len(arr) != 0 {
				t.Fatalf("%s с server: %q (err %v)", tool, text, err)
			}
			if text != "[]" {
				t.Fatalf("%s с server: %q, ждали []", tool, text)
			}
		}

		// Без server экспонирующий сервер с нулём ресурсов даёт "empty": [].
		for _, tc := range []struct{ tool, key string }{
			{"list_resources", "resources"}, {"list_prompts", "prompts"},
		} {
			text := resultText(t, call(t, cs, tc.tool, nil))
			var byServer map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &byServer); err != nil {
				t.Fatalf("%s без server: %v (%s)", tc.tool, err, text)
			}
			raw, ok := byServer["empty"]
			if !ok || strings.TrimSpace(string(raw)) != "[]" {
				t.Fatalf("%s без server: %s", tc.tool, text)
			}
		}
	})

	t.Run("no exposing servers", func(t *testing.T) {
		var dialed bool
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			dialed = true
			return resourceUpstream(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())

		for _, tc := range []struct {
			tool, key string
			args      map[string]any
		}{
			{"list_resources", "resources", nil},
			{"list_resources", "resources", map[string]any{}},
			{"list_prompts", "prompts", nil},
			{"list_prompts", "prompts", map[string]any{}},
		} {
			res := call(t, cs, tc.tool, tc.args)
			if res.IsError {
				t.Fatalf("%s: %s", tc.tool, resultText(t, res))
			}
			text := resultText(t, res)
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &obj); err != nil {
				t.Fatalf("%s: не JSON: %v (%s)", tc.tool, err, text)
			}
			raw, ok := obj[tc.key]
			if !ok {
				t.Fatalf("%s: нет ключа %s: %s", tc.tool, tc.key, text)
			}
			var arr []json.RawMessage
			if err := json.Unmarshal(raw, &arr); err != nil || arr == nil || len(arr) != 0 {
				t.Fatalf("%s: %s не пустой массив: %s", tc.tool, tc.key, raw)
			}
			if strings.TrimSpace(string(raw)) != "[]" {
				t.Fatalf("%s: %s = %s, ждали []", tc.tool, tc.key, raw)
			}
		}
		if dialed {
			t.Fatalf("list_resources/list_prompts без expose подняли сервер")
		}
	})
}
