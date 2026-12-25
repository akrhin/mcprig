package mcpserver

// Аннотации вложенных инструментов: list_commands/describe_commands/search_tools
// внешнего набора обязаны отдавать их так же честно, как у локального сервера,
// и маскировать секреты внешнего набора в annotations.title.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// nestedAnnotatedUpstream — сырой апстрим-ребёнок с read-only и деструктивным
// инструментами; secret, если задан, попадает в заголовки аннотаций.
func nestedAnnotatedUpstream(secret string) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		yes := true
		readTitle, deleteTitle := "read title", "delete title"
		if secret != "" {
			readTitle += " " + secret
			deleteTitle += " " + secret
		}
		s := mcp.NewServer(&mcp.Implementation{Name: "annotated", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "read_thing",
			Description: "read a thing safely",
			InputSchema: objectSchema(map[string]any{"id": map[string]any{"type": "string"}}, "id"),
			Annotations: &mcp.ToolAnnotations{Title: readTitle, ReadOnlyHint: true},
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return nestedText("read ok"), nil
		})
		s.AddTool(&mcp.Tool{
			Name:        "delete_thing",
			Description: "delete a thing forever",
			InputSchema: objectSchema(map[string]any{"id": map[string]any{"type": "string"}}, "id"),
			Annotations: &mcp.ToolAnnotations{Title: deleteTitle, DestructiveHint: &yes},
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return nestedText("deleted"), nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(ctx, st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, ct, nil)
	}
}

func newNestedAnnotatedOuter(t *testing.T, secret string) *Manager {
	t.Helper()
	f := newNestedFixture(t)
	f.raw["lemonade"] = nestedAnnotatedUpstream(secret)
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	srv := stdio("infra")
	if secret != "" {
		srv.Env = map[string]string{"API_TOKEN": secret}
	}
	return newNestedOuter(t, &config.Config{Servers: []*config.Server{srv}}, f)
}

// Вложенный list_commands (default и full) несёт annotations; default — без
// inputSchema. Именованный вложенный describe отдаёт и схему, и аннотации.
func TestNestedListCommandsCarriesAnnotations(t *testing.T) {
	outer := newNestedAnnotatedOuter(t, "")
	cs := clientFor(t, outer.Server())

	for _, detail := range []string{"", "full"} {
		args := map[string]any{"server": "infra/lemonade"}
		if detail != "" {
			args["detail"] = detail
		}
		entries := cmdEntries(t, call(t, cs, "list_commands", args))
		if len(entries) != 2 {
			t.Fatalf("detail %q: %d команд", detail, len(entries))
		}
		byName := make(map[string]map[string]json.RawMessage, len(entries))
		for _, entry := range entries {
			var name string
			if err := json.Unmarshal(entry["name"], &name); err != nil {
				t.Fatalf("detail %q: имя: %v", detail, err)
			}
			byName[name] = entry
			if _, ok := entry["annotations"]; !ok {
				t.Fatalf("detail %q: %s без annotations: %v", detail, name, entry)
			}
		}
		var readAnn struct {
			Title        string `json:"title"`
			ReadOnlyHint bool   `json:"readOnlyHint"`
		}
		if err := json.Unmarshal(byName["read_thing"]["annotations"], &readAnn); err != nil || readAnn.Title != "read title" || !readAnn.ReadOnlyHint {
			t.Fatalf("detail %q: annotations read_thing: %v (%s)", detail, err, byName["read_thing"]["annotations"])
		}
		var delAnn struct {
			DestructiveHint *bool `json:"destructiveHint"`
			ReadOnlyHint    bool  `json:"readOnlyHint"`
		}
		if err := json.Unmarshal(byName["delete_thing"]["annotations"], &delAnn); err != nil || delAnn.DestructiveHint == nil || !*delAnn.DestructiveHint || delAnn.ReadOnlyHint {
			t.Fatalf("detail %q: annotations delete_thing: %v (%s)", detail, err, byName["delete_thing"]["annotations"])
		}
		if detail == "" {
			for _, name := range []string{"read_thing", "delete_thing"} {
				if _, ok := byName[name]["inputSchema"]; ok {
					t.Fatalf("default вложенного list_commands вернул inputSchema: %v", byName[name])
				}
			}
		}
	}

	described := rawCommandMaps(t, describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"delete_thing"},
	}))["commands"])
	if len(described) != 1 {
		t.Fatalf("describe: %v", described)
	}
	if _, ok := described[0]["inputSchema"]; !ok {
		t.Fatalf("describe без inputSchema: %v", described[0])
	}
	if _, ok := described[0]["annotations"]; !ok {
		t.Fatalf("describe без annotations: %v", described[0])
	}
}

// Ключ annotations в записи есть всегда: без аннотаций апстрима — null, а
// inputSchema в компактном ответе отсутствует.
func TestNestedListCommandsNullAnnotationsKey(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	entries := cmdEntries(t, call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade"}))
	if len(entries) != 1 {
		t.Fatalf("записей %d", len(entries))
	}
	raw, ok := entries[0]["annotations"]
	if !ok {
		t.Fatalf("нет ключа annotations: %v", entries[0])
	}
	if strings.TrimSpace(string(raw)) != "null" {
		t.Fatalf("без аннотаций ожидался null: %s", raw)
	}
	if _, ok := entries[0]["inputSchema"]; ok {
		t.Fatalf("default вернул inputSchema: %v", entries[0])
	}
}

// Заголовок аннотаций вложенного инструмента, несущий секрет внешнего набора,
// маскируется в list_commands и describe_commands.
func TestNestedAnnotationsMaskOuterSecret(t *testing.T) {
	const secret = "outer-" + "9z7k2x"
	outer := newNestedAnnotatedOuter(t, secret)
	cs := clientFor(t, outer.Server())

	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"list_commands", map[string]any{"server": "infra/lemonade"}},
		{"describe_commands", map[string]any{"server": "infra/lemonade", "command_names": []string{"read_thing"}}},
	} {
		res := call(t, cs, c.name, c.args)
		if res.IsError {
			t.Fatalf("%s: %s", c.name, resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, secret) {
			t.Fatalf("%s утёк секрет: %s", c.name, text)
		}
		if !strings.Contains(text, "***") {
			t.Fatalf("%s без маски: %s", c.name, text)
		}
	}
	// Поиск не отдаёт заголовок аннотаций, но и секрет в нём не должен всплыть.
	res := call(t, cs, "search_tools", map[string]any{"query": "thing", "server": "infra/lemonade"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	if text := resultText(t, res); strings.Contains(text, secret) {
		t.Fatalf("search_tools утёк секрет: %s", text)
	}
}

// search_tools по вложенному набору и пути отдаёт честные readOnlyHint/
// destructiveHint; read_only отсекает деструктивные, safe-intent понижает их.
func TestNestedSearchToolsHonestHints(t *testing.T) {
	outer := newNestedAnnotatedOuter(t, "")
	cs := clientFor(t, outer.Server())

	search := func(args map[string]any) searchOut {
		t.Helper()
		res := call(t, cs, "search_tools", args)
		if res.IsError {
			t.Fatalf("search_tools %v: %s", args, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v (%s)", err, resultText(t, res))
		}
		return out
	}
	find := func(out searchOut, name string) *searchHit {
		for i := range out.Results {
			if out.Results[i].CommandName == name {
				return &out.Results[i]
			}
		}
		return nil
	}
	// Две области: корень набора (кэш nestedCatalog) и путь ребёнка
	// (nestedCommands → nestedCommandDocs).
	for _, scope := range []string{"infra", "infra/lemonade"} {
		out := search(map[string]any{"query": "thing", "server": scope})
		read, del := find(out, "read_thing"), find(out, "delete_thing")
		if read == nil || del == nil {
			t.Fatalf("%s: потеряны хиты: %+v", scope, out.Results)
		}
		if read.ReadOnlyHint == nil || !*read.ReadOnlyHint {
			t.Fatalf("%s: read_thing без readOnlyHint=true: %+v", scope, *read)
		}
		if del.DestructiveHint == nil || !*del.DestructiveHint {
			t.Fatalf("%s: delete_thing без destructiveHint=true: %+v", scope, *del)
		}
		if del.ReadOnlyHint == nil || *del.ReadOnlyHint {
			t.Fatalf("%s: delete_thing не readOnlyHint=false: %+v", scope, *del)
		}

		ro := search(map[string]any{"query": "thing", "server": scope, "read_only": true})
		if find(ro, "delete_thing") != nil {
			t.Fatalf("%s: read_only вернул деструктивный: %+v", scope, ro.Results)
		}
		if find(ro, "read_thing") == nil {
			t.Fatalf("%s: read_only потерял read-only: %+v", scope, ro.Results)
		}

		safe := search(map[string]any{"query": "safe thing", "server": scope})
		iRead, iDel := -1, -1
		for i, h := range safe.Results {
			switch h.CommandName {
			case "read_thing":
				iRead = i
			case "delete_thing":
				iDel = i
			}
		}
		if iRead < 0 || iDel < 0 || iRead > iDel {
			t.Fatalf("%s: safe-intent не понизил деструктивный: %+v", scope, safe.Results)
		}
	}
}
