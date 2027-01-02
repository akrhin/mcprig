package mcpserver

// M-06: мета-клиент должен узнавать о скиллах из подсказки пустого
// list_resources и из ошибки notExposed, причём навыки из skillsDir (без
// expose) считаются доступными, а совет для skill:// ведёт по URI, а не в
// запрещённый параметр server.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

func TestAgentUXM06EmptyListResourcesHint(t *testing.T) {
	t.Run("empty hint", func(t *testing.T) {
		dir := t.TempDir()
		writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha body marker M06-NO-BODY."), nil)
		cfg := &config.Config{Servers: []*config.Server{stdio("plain"), diskServer("socrat", dir)}}
		m := New(cfg, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			t.Fatal("list_resources без expose ресурсов поднял сервер")
			return nil, nil
		}
		t.Cleanup(func() { _ = m.Close() })
		res := call(t, clientFor(t, m.Server()), "list_resources", nil)
		if res.IsError {
			t.Fatalf("list_resources: %s", resultText(t, res))
		}
		text := resultText(t, res)
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			t.Fatalf("не JSON: %v (%s)", err, text)
		}
		var arr []json.RawMessage
		if err := json.Unmarshal(obj["resources"], &arr); err != nil || arr == nil || len(arr) != 0 {
			t.Fatalf("resources = %s (err %v), want []", obj["resources"], err)
		}
		if strings.Contains(text, "M06-NO-BODY") {
			t.Fatalf("тело скилла утекло в list_resources: %s", text)
		}
		var hint string
		if err := json.Unmarshal(obj["hint"], &hint); err != nil {
			t.Fatalf("нет строкового hint: %s", text)
		}
		for _, want := range []string{"skills/list", "resources/list", "read_resource({uri:", "skill://"} {
			if !strings.Contains(hint, want) {
				t.Fatalf("hint %q без %q", hint, want)
			}
		}
	})

	t.Run("non-empty unchanged", func(t *testing.T) {
		open := stdio("alpha")
		open.Expose = []string{config.ExposeResources}
		m := resourceManager(t, &config.Config{Servers: []*config.Server{open}})
		res := call(t, clientFor(t, m.Server()), "list_resources", nil)
		if res.IsError {
			t.Fatalf("list_resources: %s", resultText(t, res))
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(resultText(t, res)), &obj); err != nil {
			t.Fatal(err)
		}
		if _, ok := obj["alpha"]; !ok {
			t.Fatalf("нет ключа alpha: %v", obj)
		}
		if _, ok := obj["hint"]; ok {
			t.Fatalf("непустой ответ получил hint: %v", obj)
		}
	})
}

func TestAgentUXM06NotExposedSkillAdvice(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha body."), nil)
	cfg := &config.Config{Servers: []*config.Server{
		stdio("xerj"),
		diskServer("socrat", dir),
		exposedSkills("west")[0],
	}}
	m, _ := dirQuarantineManager(t, cfg, t.TempDir())
	cs := clientFor(t, m.Server())

	t.Run("names dir-only server and advises uri", func(t *testing.T) {
		res := call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/xerj/alpha/SKILL.md"})
		if !res.IsError {
			t.Fatalf("read_resource xerj: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if !strings.Contains(text, "не отдаёт скиллы") || !strings.Contains(text, "есть у:") {
			t.Fatalf("сообщение без списка серверов: %q", text)
		}
		if !strings.Contains(text, "socrat") {
			t.Fatalf("skillsDir-сервер socrat пропущен: %q", text)
		}
		if !strings.Contains(text, "read_resource({uri:") || !strings.Contains(text, "skill://") {
			t.Fatalf("нет URI-маршрута: %q", text)
		}
		for _, bad := range []string{"в server", "передайте одно из этих имён", `добавьте "skills" в expose`} {
			if strings.Contains(text, bad) {
				t.Fatalf("skill:// совет содержит %q: %q", bad, text)
			}
		}
	})

	t.Run("skills/get same route", func(t *testing.T) {
		scs := skillsClient(t, m.Server())
		_, err := skills.Get(context.Background(), scs, &skills.GetSkillParams{URI: "skill://mcprig/xerj/alpha/SKILL.md"})
		if err == nil || !strings.Contains(err.Error(), "socrat") || !strings.Contains(err.Error(), "read_resource({uri:") {
			t.Fatalf("skills/get ошибка = %v", err)
		}
		if strings.Contains(err.Error(), "в server") || strings.Contains(err.Error(), "передайте одно из этих имён") {
			t.Fatalf("skills/get совет про server: %v", err)
		}
	})

	t.Run("no skill servers suggest expose or skillsDir", func(t *testing.T) {
		solo, _ := dirQuarantineManager(t, &config.Config{Servers: []*config.Server{stdio("xerj")}}, t.TempDir())
		res := call(t, clientFor(t, solo.Server()), "read_resource", map[string]any{"uri": "skill://mcprig/xerj/alpha/SKILL.md"})
		if !res.IsError {
			t.Fatalf("ожидался отказ: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, "есть у:") {
			t.Fatalf("без серверов со скиллами список не нужен: %q", text)
		}
		for _, want := range []string{"не отдаёт скиллы", "expose", "skillsDir"} {
			if !strings.Contains(text, want) {
				t.Fatalf("сообщение %q без %q", text, want)
			}
		}
		if strings.Contains(text, "в server") || strings.Contains(text, "передайте одно из этих имён") {
			t.Fatalf("совет про server: %q", text)
		}
	})

	t.Run("dir-only skill read succeeds", func(t *testing.T) {
		resetDirSkillsCache()
		t.Cleanup(resetDirSkillsCache)
		body := skillMarkdownString("alpha", "Alpha dir only.")
		d := t.TempDir()
		writeSkill(t, d, "alpha", body, nil)
		dm, _ := dirQuarantineManager(t, &config.Config{Servers: []*config.Server{diskServer("socrat", d)}}, t.TempDir())
		res := call(t, clientFor(t, dm.Server()), "read_resource", map[string]any{"uri": "skill://mcprig/socrat/alpha/SKILL.md"})
		if res.IsError {
			t.Fatalf("dir-only read_resource: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if !strings.Contains(text, "Alpha dir only.") {
			t.Fatalf("тело dir-only скилла не отдано: %s", text)
		}
	})
}

func TestAgentUXM06SkillPathsPreserved(t *testing.T) {
	t.Run("own", func(t *testing.T) {
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		cs := skillsClient(t, m.Server())
		uri := "skill://mcprig/mcprig-usage/SKILL.md"
		if skillByURI(listSkills(t, cs), uri) == nil {
			t.Fatal("own skill missing from skills/list")
		}
		if got := readText(t, cs, uri); got == "" {
			t.Fatal("own skill body empty")
		}
		res := call(t, clientFor(t, m.Server()), "read_resource", map[string]any{"uri": uri})
		if res.IsError {
			t.Fatalf("meta read_resource own: %s", resultText(t, res))
		}
	})

	t.Run("dir", func(t *testing.T) {
		resetDirSkillsCache()
		t.Cleanup(resetDirSkillsCache)
		dir := t.TempDir()
		body := skillMarkdownString("alpha", "Alpha dir.")
		writeSkill(t, dir, "alpha", body, nil)
		m, _ := dirQuarantineManager(t, dirConfig(dir), t.TempDir())
		cs := skillsClient(t, m.Server())
		uri := "skill://mcprig/tool/alpha/SKILL.md"
		entry := skillByURI(listSkills(t, cs), uri)
		if entry == nil || entry.Origin != skillOriginLive {
			t.Fatalf("dir list entry = %+v", entry)
		}
		if got := readText(t, cs, uri); got != body {
			t.Fatalf("dir read = %q, want %q", got, body)
		}
	})

	t.Run("live", func(t *testing.T) {
		body := skillMarkdown("alpha", "Alpha live.")
		man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: body})
		m, _ := skillsTestManager(t, &config.Config{Servers: exposedSkills("west")}, map[string]*skillUpstream{
			"west": {pages: [][]downstream.SkillManifest{{man}}, files: files},
		})
		cs := skillsClient(t, m.Server())
		uri := "skill://mcprig/west/alpha/SKILL.md"
		entry := skillByURI(listSkills(t, cs), uri)
		if entry == nil || entry.Origin != skillOriginLive {
			t.Fatalf("live list entry = %+v", entry)
		}
		if got := readText(t, cs, uri); got != string(body) {
			t.Fatalf("live read = %q", got)
		}
	})

	t.Run("approved copy when upstream down", func(t *testing.T) {
		body := skillMarkdown("alpha", "Alpha copy.")
		man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: body})
		cfg := &config.Config{Servers: exposedSkills("west")}
		setDir := t.TempDir()
		up, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{
			"west": {pages: [][]downstream.SkillManifest{{man}}, files: files},
		})
		listSkills(t, skillsClient(t, up.Server()))
		down := skillCopyDownManager(t, cfg, setDir)
		cs := skillsClient(t, down.Server())
		uri := "skill://mcprig/west/alpha/SKILL.md"
		entry := skillByURI(listSkills(t, cs), uri)
		if entry == nil || entry.Origin != skillOriginCopy {
			t.Fatalf("copy list entry = %+v", entry)
		}
		if got := readText(t, cs, uri); got != string(body) {
			t.Fatalf("copy read = %q, want %q", got, body)
		}
	})

	t.Run("quarantine blocks live bytes", func(t *testing.T) {
		resetDirSkillsCache()
		t.Cleanup(resetDirSkillsCache)
		dir := t.TempDir()
		v1 := skillMarkdownString("alpha", "Alpha v1.")
		v2 := skillMarkdownString("alpha", "Alpha v2.")
		writeSkill(t, dir, "alpha", v1, nil)
		setDir := t.TempDir()
		uri := "skill://mcprig/tool/alpha/SKILL.md"
		key := toollock.Key("tool", "alpha")

		first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
		if e := skillByURI(listSkills(t, skillsClient(t, first.Server())), uri); e == nil {
			t.Fatal("first sight not live")
		}
		writeSkill(t, dir, "alpha", v2, nil)
		second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
		cs := skillsClient(t, second.Server())
		entry := skillByURI(listSkills(t, cs), uri)
		if entry == nil || entry.Origin != skillOriginCopy || entry.Frontmatter.Description() != "Alpha v1." {
			t.Fatalf("pending list served %+v, want v1 copy", entry)
		}
		res := call(t, clientFor(t, second.Server()), "read_resource", map[string]any{"uri": uri})
		if res.IsError || !strings.Contains(resultText(t, res), "Alpha v1.") || strings.Contains(resultText(t, res), "Alpha v2.") {
			t.Fatalf("pending read_resource served %q", resultText(t, res))
		}

		removeSkillCopy(t, setDir, "tool")
		third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
		cs = skillsClient(t, third.Server())
		if e := skillByURI(listSkills(t, cs), uri); e != nil {
			t.Fatalf("quarantined skill without copy listed as %+v", e)
		}
		res = call(t, clientFor(t, third.Server()), "read_resource", map[string]any{"uri": uri})
		if !res.IsError || strings.Contains(resultText(t, res), "Alpha v2.") {
			t.Fatalf("quarantined read_resource = isError:%v %q", res.IsError, resultText(t, res))
		}
		if !strings.Contains(resultText(t, res), "Скилл изменился") {
			t.Fatalf("quarantine reason missing: %q", resultText(t, res))
		}

		approveSkill(t, third, key)
		fourth, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
		cs = skillsClient(t, fourth.Server())
		entry = skillByURI(listSkills(t, cs), uri)
		if entry == nil || entry.Frontmatter.Description() != "Alpha v2." {
			t.Fatalf("after approve list = %+v", entry)
		}
		if got := readText(t, cs, uri); got != v2 {
			t.Fatalf("after approve read = %q, want v2", got)
		}
	})
}

// M-02/M-05 HTTP join: the machine-readable pointer from envelope.tool_out and
// _meta leads to a real HTTP listener, where Bearer set key + ?t=token
// downloads the dump byte-for-byte; wrong key and missing token are refused,
// and the set key never appears in the tool response.
func TestAgentUXM05ToolOutPointerHTTPJoin(t *testing.T) {
	const key = "http-join-key"
	body := strings.Repeat("полный ответ\nвторая строка ", 200)
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	tools := p1BigTextTools()
	tools["long"] = p1Tool{fn: func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: body}}}, nil
	}}
	cfg := &config.Config{
		Servers:   []*config.Server{stdio("s")},
		Transport: &config.HTTPTransport{AuthToken: key, SetID: "main"},
	}
	m, _ := p1Manager(t, cfg, tools)
	ts := newHTTPSet(t, m)
	m.ToolOutURL.Store(true)
	m.ToolOutBase = ts.URL
	m.SetID = "main"

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	cs, err := client.Connect(context.Background(), downstream.HTTPTransport(ts.URL+"/mcp", key, "", "", 0), nil)
	if err != nil {
		t.Fatalf("connect HTTP set: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	get := func(rawURL, bearer string, keepToken bool) (int, string) {
		t.Helper()
		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse pointer url %q: %v", rawURL, err)
		}
		if !keepToken {
			q := u.Query()
			q.Del("t")
			u.RawQuery = q.Encode()
		}
		req, err := http.NewRequest(http.MethodGet, u.String(), nil)
		if err != nil {
			t.Fatalf("get request: %v", err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET dump: %v", err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("read dump body: %v", err)
		}
		return res.StatusCode, string(raw)
	}

	// Envelope pointer.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "long", "parameters": map[string]any{},
		"maxBytes": 256, "envelope": true,
	})
	if res.IsError {
		t.Fatalf("invoke_command envelope: %s", resultText(t, res))
	}
	wire := resultText(t, res)
	if strings.Contains(wire, key) {
		t.Fatalf("envelope leaked the set key: %.200q", wire)
	}
	env := envelopeOf(t, res)
	info, ok := env["tool_out"].(map[string]any)
	if !ok {
		t.Fatalf("envelope lost tool_out pointer: %#v", env)
	}
	rawURL, _ := info["url"].(string)
	if rawURL == "" || !strings.Contains(rawURL, "/tool-out/main/") || !strings.Contains(rawURL, "?t=") {
		t.Fatalf("envelope tool_out url wrong: %#v", info)
	}
	auth, _ := info["auth"].(string)
	if !strings.Contains(auth, "Authorization: Bearer") || strings.Contains(auth, key) || strings.Contains(auth, "?t=<токен") == false {
		t.Fatalf("envelope auth hint wrong: %#v", info)
	}
	if status, got := get(rawURL, key, true); status != http.StatusOK || got != body {
		t.Fatalf("envelope pointer download: status=%d body=%q, want 200 %q", status, got, body)
	}
	if status, _ := get(rawURL, "wrong-key", true); status == http.StatusOK {
		t.Fatalf("foreign key downloaded dump: status=%d", status)
	}
	if status, _ := get(rawURL, key, false); status == http.StatusOK {
		t.Fatalf("same key without t downloaded dump: status=%d", status)
	}

	// _meta pointer from the raw (non-envelope) call.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "s", "command_name": "long", "parameters": map[string]any{}, "maxBytes": 256,
	})
	if res.IsError {
		t.Fatalf("invoke_command raw: %s", resultText(t, res))
	}
	if strings.Contains(resultText(t, res), key) {
		t.Fatalf("raw response leaked the set key: %.200q", resultText(t, res))
	}
	meta := p1Pointer(t, res)
	metaURL, _ := meta["url"].(string)
	if metaURL == "" || !strings.Contains(metaURL, "/tool-out/main/") {
		t.Fatalf("_meta pointer url wrong: %#v", meta)
	}
	if status, got := get(metaURL, key, true); status != http.StatusOK || got != body {
		t.Fatalf("_meta pointer download: status=%d body=%q, want 200 %q", status, got, body)
	}
}

func TestAgentUXM06Protocols(t *testing.T) {
	t.Run("in-memory 2025-11-25", func(t *testing.T) {
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := m.Server().Connect(context.Background(), st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := client.Connect(context.Background(), ct, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		res := call(t, cs, "list_resources", nil)
		if res.IsError || !strings.Contains(resultText(t, res), "skills/list") {
			t.Fatalf("old protocol hint: %s", resultText(t, res))
		}
		res = call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/mcprig-usage/SKILL.md"})
		if res.IsError {
			t.Fatalf("old protocol skill read: %s", resultText(t, res))
		}
	})

	t.Run("HTTP 2026-07-28", func(t *testing.T) {
		resetDirSkillsCache()
		t.Cleanup(resetDirSkillsCache)
		dir := t.TempDir()
		body := skillMarkdownString("alpha", "Alpha http.")
		writeSkill(t, dir, "alpha", body, nil)
		cfg := &config.Config{
			Servers:   []*config.Server{diskServer("socrat", dir)},
			Transport: &config.HTTPTransport{AllowAnonymous: true},
		}
		m := New(cfg, "test", nil)
		m.SetDir = t.TempDir()
		m.LockPath = filepath.Join(m.SetDir, "tools.lock.json")
		t.Cleanup(func() { _ = m.Close() })
		ts := newHTTPSet(t, m)

		client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
		cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp"}, nil)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		t.Cleanup(func() { _ = cs.Close() })

		res := call(t, cs, "list_resources", nil)
		if res.IsError || !strings.Contains(resultText(t, res), "skills/list") {
			t.Fatalf("HTTP hint: %s", resultText(t, res))
		}
		res = call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/socrat/alpha/SKILL.md"})
		if res.IsError || !strings.Contains(resultText(t, res), "Alpha http.") {
			t.Fatalf("HTTP dir skill read: %s", resultText(t, res))
		}
		res = call(t, cs, "read_resource", map[string]any{"uri": "skill://mcprig/mcprig-usage/SKILL.md"})
		if res.IsError {
			t.Fatalf("HTTP own skill read: %s", resultText(t, res))
		}
	})
}
