package mcpserver

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// describeRaw отдаёт сырой JSON-объект ответа describe_commands, чтобы
// проверять и наличие ключей, и форму пустых массивов.
func describeRaw(t *testing.T, res *mcp.CallToolResult) map[string]json.RawMessage {
	t.Helper()
	if res.IsError {
		t.Fatalf("describe_commands вернул ошибку: %s", resultText(t, res))
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("describe_commands не JSON: %v (%s)", err, resultText(t, res))
	}
	return out
}

func rawNames(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		t.Fatalf("не массив имён: %v (%s)", err, raw)
	}
	return names
}

func rawCommands(t *testing.T, raw json.RawMessage) []commandSchema {
	t.Helper()
	var cmds []commandSchema
	if err := json.Unmarshal(raw, &cmds); err != nil {
		t.Fatalf("не массив команд: %v (%s)", err, raw)
	}
	return cmds
}

// rawCommandMaps отдаёт записи каталога как карты ключей, чтобы проверять
// само наличие inputSchema/annotations в JSON, а не значения Go-структуры.
func rawCommandMaps(t *testing.T, raw json.RawMessage) []map[string]json.RawMessage {
	t.Helper()
	var out []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("не массив записей каталога: %v (%s)", err, raw)
	}
	return out
}

// TestDescribeCommandsOverviewOmitsInputSchema: обзор без command_names — это
// листинг без схем: inputSchema отсутствует в JSON, annotations остаются; с
// именами приходят и схема, и аннотации.
func TestDescribeCommandsOverviewOmitsInputSchema(t *testing.T) {
	m := richManager(t, "")
	cs := clientFor(t, m.Server())

	overview := describeRaw(t, call(t, cs, "describe_commands", map[string]any{"server": "rich"}))
	entries := rawCommandMaps(t, overview["commands"])
	if len(entries) != 1 {
		t.Fatalf("обзор: %d команд", len(entries))
	}
	if _, ok := entries[0]["inputSchema"]; ok {
		t.Fatalf("обзор вернул inputSchema: %v", entries[0])
	}
	var ann struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(entries[0]["annotations"], &ann); err != nil || ann.Title != "Lookup tool" {
		t.Fatalf("обзор потерял annotations: %v (%s)", err, entries[0]["annotations"])
	}

	named := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server": "rich", "command_names": []string{"lookup"},
	}))
	cmds := rawCommandMaps(t, named["commands"])
	if len(cmds) != 1 {
		t.Fatalf("именованный: %d команд", len(cmds))
	}
	if _, ok := cmds[0]["inputSchema"]; !ok {
		t.Fatalf("именованный без inputSchema: %v", cmds[0])
	}
	if _, ok := cmds[0]["annotations"]; !ok {
		t.Fatalf("именованный без annotations: %v", cmds[0])
	}
}

// TestDescribeNestedOverviewOmitsInputSchema: вложенный обзор тоже без схем,
// а именованный вложенный путь схему отдаёт.
func TestDescribeNestedOverviewOmitsInputSchema(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	overview := describeRaw(t, call(t, cs, "describe_commands", map[string]any{"server": "infra/lemonade"}))
	entries := rawCommandMaps(t, overview["commands"])
	if len(entries) == 0 {
		t.Fatalf("вложенный обзор пуст: %v", overview)
	}
	for _, entry := range entries {
		if _, ok := entry["inputSchema"]; ok {
			t.Fatalf("вложенный обзор вернул inputSchema: %v", entry)
		}
		if _, ok := entry["annotations"]; !ok {
			t.Fatalf("вложенный обзор потерял ключ annotations: %v", entry)
		}
	}

	named := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"echo"},
	}))
	cmds := rawCommandMaps(t, named["commands"])
	if len(cmds) != 1 {
		t.Fatalf("вложенный именованный: %v", cmds)
	}
	if _, ok := cmds[0]["inputSchema"]; !ok {
		t.Fatalf("вложенный именованный без inputSchema: %v", cmds[0])
	}
}

// TestDescribeCommandsMissingMixed: найденное уходит в commands, остальное —
// в missing, в порядке запроса; ошибки нет.
func TestDescribeCommandsMissingMixed(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	out := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "alpha",
		"command_names": []string{"echo", "totally_fake_tool_xyz", "danger-zone"},
	}))
	cmds := rawCommands(t, out["commands"])
	if len(cmds) != 2 || cmds[0].Name != "echo" || cmds[1].Name != "danger-zone" {
		t.Fatalf("commands: %+v", cmds)
	}
	missing, ok := out["missing"]
	if !ok {
		t.Fatalf("нет ключа missing: %v", out)
	}
	if got := rawNames(t, missing); len(got) != 1 || got[0] != "totally_fake_tool_xyz" {
		t.Fatalf("missing = %v", got)
	}
}

// TestDescribeCommandsAllMissing: все имена фейковые — commands ровно [],
// missing перечисляет все имена в порядке запроса.
func TestDescribeCommandsAllMissing(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "describe_commands", map[string]any{
		"server":        "alpha",
		"command_names": []string{"totally_fake_tool_xyz", "also_fake"},
	})
	out := describeRaw(t, res)
	if strings.TrimSpace(string(out["commands"])) != "[]" {
		t.Fatalf("commands должен быть []: %s", out["commands"])
	}
	if got := rawNames(t, out["missing"]); len(got) != 2 || got[0] != "totally_fake_tool_xyz" || got[1] != "also_fake" {
		t.Fatalf("missing = %v", got)
	}
}

// TestDescribeCommandsMissingPreservesDuplicatesAndEmpty: дубли и пустые имена
// не теряются: дубль существующей команды даёт две схемы, дубли и пустая
// строка в missing остаются как запрошены.
func TestDescribeCommandsMissingPreservesDuplicatesAndEmpty(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	out := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "alpha",
		"command_names": []string{"echo", "echo", "nope", "nope", ""},
	}))
	cmds := rawCommands(t, out["commands"])
	if len(cmds) != 2 || cmds[0].Name != "echo" || cmds[1].Name != "echo" {
		t.Fatalf("дубль существующей команды потерян: %+v", cmds)
	}
	got := rawNames(t, out["missing"])
	want := []string{"nope", "nope", ""}
	if len(got) != len(want) {
		t.Fatalf("missing = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("missing = %q, want %q", got, want)
		}
	}
}

// TestDescribeCommandsMissingWithoutServer: без server — ошибка сразу, до
// любого dial; лишний ключ command_name отвергает strictArgs.
func TestDescribeCommandsMissingWithoutServerAndStrictKeys(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "describe_commands", map[string]any{
		"command_names": []string{"echo"},
	})
	if !res.IsError || resultText(t, res) != "server обязателен" {
		t.Fatalf("без server: isError=%v text=%q", res.IsError, resultText(t, res))
	}

	res = call(t, cs, "describe_commands", map[string]any{
		"server": "alpha", "command_name": "echo",
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "лишние ключи: command_name") {
		t.Fatalf("command_name не отвергнут: isError=%v text=%q", res.IsError, resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Fatalf("валидация без server подняла сервер: %d", got)
	}
}

// TestDescribeCommandsEmptyNamesIsOverview: command_names: [] — тот же обзор,
// что и без ключа (note, без missing); это задокументированное поведение.
func TestDescribeCommandsEmptyNamesIsOverview(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	out := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "alpha",
		"command_names": []string{},
	}))
	if _, ok := out["missing"]; ok {
		t.Fatalf("обзор не должен нести missing: %v", out)
	}
	if _, ok := out["note"]; !ok {
		t.Fatalf("обзор без note: %v", out)
	}
	if cmds := rawCommands(t, out["commands"]); len(cmds) == 0 {
		t.Fatalf("обзор без команд: %v", out)
	}
}

// TestDescribeNestedMissing: путь <set>/<server> сохраняет missing, включая
// дубли и пустые имена; все фейковые — commands [].
func TestDescribeNestedMissing(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{
		{name: "echo", required: []string{"text"}},
		{name: "fail"},
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	out := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "infra/lemonade",
		"command_names": []string{"echo", "nope", "nope", ""},
	}))
	cmds := rawCommands(t, out["commands"])
	if len(cmds) != 1 || cmds[0].Name != "echo" || cmds[0].Server != "infra/lemonade" {
		t.Fatalf("commands: %+v", cmds)
	}
	got := rawNames(t, out["missing"])
	want := []string{"nope", "nope", ""}
	if len(got) != len(want) {
		t.Fatalf("вложенный missing = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("вложенный missing = %q, want %q", got, want)
		}
	}

	all := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "infra/lemonade",
		"command_names": []string{"totally_fake_tool_xyz"},
	}))
	if strings.TrimSpace(string(all["commands"])) != "[]" {
		t.Fatalf("вложенный commands должен быть []: %s", all["commands"])
	}
	if got := rawNames(t, all["missing"]); len(got) != 1 || got[0] != "totally_fake_tool_xyz" {
		t.Fatalf("вложенный missing = %v", got)
	}

	// С maxBytes missing остаётся в валидном JSON.
	withCap := describeRaw(t, call(t, cs, "describe_commands", map[string]any{
		"server":        "infra/lemonade",
		"command_names": []string{"echo", "nope"},
		"maxBytes":      4096,
	}))
	if got := rawNames(t, withCap["missing"]); len(got) != 1 || got[0] != "nope" {
		t.Fatalf("missing при maxBytes пропал: %v", got)
	}
}
