package mcpserver

// Вложенный набор: настоящий Manager mcprig как апстрим внешнего набора.
// Соединение идёт через mcp.NewInMemoryTransports, поэтому портов и процессов
// здесь нет: проверяется адресация <набор>/<сервер>[/<сервер>], права,
// карантин, поиск и отсутствие ретрая на путевом вызове.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toollock"
)

// nestedToolSpec — инструмент in-memory апстрима. handler, если задан, сам
// решает, что вернуть; иначе текст spec.text, а без него имя с аргументами.
type nestedToolSpec struct {
	name     string
	desc     string
	required []string
	text     string
	isError  bool
	handler  func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

func nestedText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func nestedError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// nestedSession собирает один in-memory сервер и отдаёт клиентскую сессию.
func nestedSession(impl string, specs []nestedToolSpec) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: impl, Version: "test"}, nil)
	for i := range specs {
		spec := specs[i]
		props := make(map[string]any, len(spec.required))
		for _, name := range spec.required {
			props[name] = map[string]any{"type": "string"}
		}
		s.AddTool(&mcp.Tool{
			Name:        spec.name,
			Description: spec.desc,
			InputSchema: objectSchema(props, spec.required...),
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if spec.handler != nil {
				return spec.handler(req)
			}
			if spec.isError {
				return nestedError(spec.text), nil
			}
			text := spec.text
			if text == "" {
				text = spec.name + ":" + string(req.Params.Arguments)
			}
			return nestedText(text), nil
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
		Connect(context.Background(), ct, nil)
}

// nestedFixture — диалект менеджера-апстрима: по имени сервера отдаёт либо
// фикстуру инструментов, либо другой настоящий Manager, либо готовую сессию.
// Счётчики диалов нужны проверкам «права отбили до вызова» и «ретрая нет».
type nestedFixture struct {
	t     *testing.T
	tools map[string][]nestedToolSpec
	sets  map[string]*Manager
	raw   map[string]func(context.Context) (*mcp.ClientSession, error)
	impls map[string]string

	mu    sync.Mutex
	dials map[string]*int32
}

func newNestedFixture(t *testing.T) *nestedFixture {
	t.Helper()
	return &nestedFixture{
		t:     t,
		tools: map[string][]nestedToolSpec{},
		sets:  map[string]*Manager{},
		raw:   map[string]func(context.Context) (*mcp.ClientSession, error){},
		impls: map[string]string{},
		dials: map[string]*int32{},
	}
}

func (f *nestedFixture) count(name string) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.dials[name]; p != nil {
		return atomic.LoadInt32(p)
	}
	return 0
}

func (f *nestedFixture) dial(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
	f.mu.Lock()
	c := f.dials[srv.Name]
	if c == nil {
		c = new(int32)
		f.dials[srv.Name] = c
	}
	f.mu.Unlock()
	atomic.AddInt32(c, 1)

	if raw := f.raw[srv.Name]; raw != nil {
		return raw(ctx)
	}
	if m := f.sets[srv.Name]; m != nil {
		st, ct := mcp.NewInMemoryTransports()
		if _, err := m.Server().Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	impl := f.impls[srv.Name]
	if impl == "" {
		impl = "downstream"
	}
	return nestedSession(impl, f.tools[srv.Name])
}

// newNestedInner поднимает настоящий набор mcprig с детьми.
func newNestedInner(t *testing.T, children []*config.Server, f *nestedFixture) *Manager {
	t.Helper()
	inner := New(&config.Config{Servers: children}, "test", nil)
	inner.dial = f.dial
	t.Cleanup(func() { _ = inner.Close() })
	return inner
}

// newNestedOuter поднимает внешний набор; dial отдаёт фикстуры и вложенные
// наборы. Регистрируется после inner, поэтому Close идёт раньше него.
func newNestedOuter(t *testing.T, cfg *config.Config, f *nestedFixture) *Manager {
	t.Helper()
	m := New(cfg, "test", nil)
	m.dial = f.dial
	t.Cleanup(func() { _ = m.Close() })
	return m
}

type nestedRow struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Chain   []string `json:"chain"`
	Hint    string   `json:"hint"`
	Parent  string   `json:"parent"`
	Depth   int      `json:"depth"`
	Enabled bool     `json:"enabled"`
	Healthy bool     `json:"healthy"`
	Unknown bool     `json:"unknown"`
	Error   string   `json:"error"`
}

type nestedCmdRow struct {
	Server      string `json:"server"`
	Name        string `json:"name"`
	Command     string `json:"command"`
	Description string `json:"description"`
	Changed     bool   `json:"changed"`
}

type nestedManyAnswer struct {
	OK          bool   `json:"ok"`
	Server      string `json:"server"`
	CommandName string `json:"command_name"`
	Result      any    `json:"result"`
	Error       string `json:"error"`
}

func nestedRowsOf(t *testing.T, res *mcp.CallToolResult) []nestedRow {
	t.Helper()
	if res.IsError {
		t.Fatalf("list_servers вернул ошибку: %s", resultText(t, res))
	}
	var out struct {
		Servers []nestedRow `json:"servers"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, resultText(t, res))
	}
	return out.Servers
}

func nestedRowNamed(rows []nestedRow, name string) *nestedRow {
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i]
		}
	}
	return nil
}

func nestedCmdsOf(t *testing.T, res *mcp.CallToolResult) []nestedCmdRow {
	t.Helper()
	if res.IsError {
		t.Fatalf("list_commands вернул ошибку: %s", resultText(t, res))
	}
	var rows []nestedCmdRow
	if err := json.Unmarshal([]byte(resultText(t, res)), &rows); err != nil {
		t.Fatalf("каталог не JSON: %v (%s)", err, resultText(t, res))
	}
	return rows
}

func nestedNamesOf(t *testing.T, res *mcp.CallToolResult) []string {
	t.Helper()
	if res.IsError {
		t.Fatalf("list_commands вернул ошибку: %s", resultText(t, res))
	}
	var names []string
	if err := json.Unmarshal([]byte(resultText(t, res)), &names); err != nil {
		t.Fatalf("имена не JSON-массив: %v (%s)", err, resultText(t, res))
	}
	return names
}

const nestedFP = "cccccc"

func nestedKeyCtx() context.Context {
	return stats.WithClientKey(context.Background(), nestedFP)
}

func nestedPerms(rules ...config.Rule) *config.Permissions {
	return &config.Permissions{Rules: rules}
}

// ─── 1. детект ────────────────────────────────────────────────────────────────

func TestNestedDetectSet(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)

	rows := nestedRowsOf(t, call(t, clientFor(t, outer.Server()), "list_servers", nil))
	row := nestedRowNamed(rows, "infra")
	if row == nil {
		t.Fatalf("нет строки infra: %+v", rows)
	}
	if row.Kind != "set" {
		t.Fatalf("настоящий набор не опознан: %+v", *row)
	}
	if len(row.Chain) != 1 || row.Chain[0] != "lemonade" {
		t.Fatalf("chain не назвал включённых детей: %+v", row.Chain)
	}
	if !strings.Contains(row.Hint, "infra/") {
		t.Fatalf("у набора нет подсказки адресации: %q", row.Hint)
	}

	// Чужой сервер с именем mcprig, но без meta-tools — не набор.
	f2 := newNestedFixture(t)
	f2.impls["fake"] = "mcprig"
	f2.tools["fake"] = []nestedToolSpec{{name: "echo"}}
	outer2 := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("fake")}}, f2)
	res := call(t, clientFor(t, outer2.Server()), "list_servers", nil)
	rows = nestedRowsOf(t, res)
	if row := nestedRowNamed(rows, "fake"); row == nil || row.Kind != "" {
		t.Fatalf("чужой mcprig без meta-tools принят за набор: %+v", rows)
	}
}

// ─── 2. инвентарь, chain, probe, depth ────────────────────────────────────────

func TestNestedListServersChain(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["on"] = []nestedToolSpec{{name: "echo"}}
	off := stdio("off")
	off.Enabled = false
	bad := stdio("bad")
	bad.ConfigError = "битый конфиг"
	inner := newNestedInner(t, []*config.Server{stdio("on"), off, bad}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	rows := nestedRowsOf(t, call(t, cs, "list_servers", nil))
	row := nestedRowNamed(rows, "infra")
	if row == nil || row.Kind != "set" {
		t.Fatalf("нет kind:set: %+v", rows)
	}
	if strings.Join(row.Chain, ",") != "on,bad" {
		t.Fatalf("chain должен брать probe:false и enabled, получено %v", row.Chain)
	}
	// chain не проверяет здоровье детей: их фикстуры не поднимались.
	if n := f.count("on"); n != 0 {
		t.Fatalf("chain поднял ребёнка: %d диалов", n)
	}

	// probe:true в развёрнутом дереве спрашивает здоровье детей.
	rows = nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"server": "infra", "probe": true}))
	on := nestedRowNamed(rows, "infra/on")
	if on == nil || !on.Healthy || on.Unknown {
		t.Fatalf("живой ребёнок не здоров: %+v", rows)
	}
	broken := nestedRowNamed(rows, "infra/bad")
	if broken == nil || broken.Healthy || !strings.Contains(broken.Error, "битый конфиг") {
		t.Fatalf("сломанный ребёнок не назван: %+v", rows)
	}
	if n := f.count("on"); n == 0 {
		t.Fatal("probe:true не поднял ребёнка для проверки")
	}

	// depth:2 добавляет детей строками с parent/depth.
	rows = nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 2}))
	child := nestedRowNamed(rows, "infra/on")
	if child == nil || child.Parent != "infra" || child.Depth != 2 {
		t.Fatalf("inline-ребёнок без parent/depth: %+v", rows)
	}

	// Старый набор без probe: kind есть, chain нет, причина в _meta.chainError.
	f2 := newNestedFixture(t)
	f2.impls["old"] = "mcprig"
	f2.raw["old"] = func(context.Context) (*mcp.ClientSession, error) {
		return nestedSession("mcprig", []nestedToolSpec{{name: "list_servers"}, {name: "invoke_command"}})
	}
	outer2 := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("old")}}, f2)
	res := call(t, clientFor(t, outer2.Server()), "list_servers", nil)
	rows = nestedRowsOf(t, res)
	row = nestedRowNamed(rows, "old")
	if row == nil || row.Kind != "set" {
		t.Fatalf("старый набор не показан как set: %+v", rows)
	}
	if len(row.Chain) != 0 {
		t.Fatalf("старый набор отдал chain: %+v", row.Chain)
	}
	raw := resultText(t, res)
	if strings.Contains(raw, `"chain":`) {
		t.Fatalf("пустой chain должен быть omitempty: %s", raw)
	}
	errs, _ := json.Marshal(res.Meta)
	if !strings.Contains(string(errs), "old") || !strings.Contains(string(errs), "старой версии") {
		t.Fatalf("нет _meta.chainError: %s", errs)
	}

	// list_commands({server: set, depth:2}) — настоящие инструменты детей с путём.
	cmds := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 2}))
	seenMeta, seenChild := false, false
	for _, cmd := range cmds {
		if cmd.Server == "infra" {
			seenMeta = true
		}
		if cmd.Server == "infra/on" && cmd.Name == "echo" {
			seenChild = true
		}
	}
	if !seenMeta || !seenChild {
		t.Fatalf("depth:2 не дал meta-tools и/или каталог ребёнка: %+v", cmds)
	}
}

// ─── 3. разбор пути ───────────────────────────────────────────────────────────

func TestNestedPathResolution(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	f.tools["infra/lemonade"] = []nestedToolSpec{{name: "literal"}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("infra/lemonade")}}, f)
	cs := clientFor(t, outer.Server())

	// Точное имя сервера с "/" выигрывает у пути.
	names := nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade", "detail": "names"}))
	if len(names) != 1 || names[0] != "literal" {
		t.Fatalf("путь перекрыл точное имя сервера: %v", names)
	}

	// Путь глубже четырёх сегментов отвергается.
	res := call(t, cs, "list_commands", map[string]any{"server": "infra/a/b/c/d"})
	if !res.IsError || !strings.Contains(resultText(t, res), "длиннее 4 сегментов") {
		t.Fatalf("глубокий путь не отвергнут: %s", resultText(t, res))
	}

	// Неизвестный ребёнок называет доступных.
	res = call(t, cs, "invoke_command", map[string]any{"server": "infra/nope", "command_name": "echo"})
	text := resultText(t, res)
	if !res.IsError || !strings.Contains(text, "nope") || !strings.Contains(text, "lemonade") {
		t.Fatalf("неизвестный ребёнок не перечислил детей: %s", text)
	}
}

// ─── 4. каталог и схемы по пути ───────────────────────────────────────────────

func TestNestedCommandsByPath(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{
		{name: "echo", desc: "Echo the given text back.\nSecond line that must be cut.", required: []string{"text"}},
		{name: "fail", desc: "Always fails.", isError: true, text: "boom"},
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	names := nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{
		"server": "infra/lemonade", "detail": "names",
	}))
	if strings.Join(names, ",") != "echo,fail" {
		t.Fatalf("names: %v", names)
	}

	brief := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{
		"server": "infra/lemonade", "detail": "brief",
	}))
	for _, cmd := range brief {
		if cmd.Name == "echo" {
			if strings.Contains(cmd.Description, "\n") || len([]rune(cmd.Description)) > 80 {
				t.Fatalf("brief не обрезан: %q", cmd.Description)
			}
		}
	}

	sigs := nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{
		"server": "infra/lemonade", "detail": "signatures",
	}))
	if !strings.Contains(strings.Join(sigs, ","), "echo(text)") {
		t.Fatalf("signatures потеряли обязательный параметр: %v", sigs)
	}

	full := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade"}))
	for _, cmd := range full {
		if cmd.Server != "infra/lemonade" {
			t.Fatalf("server не переписан на путь: %+v", cmd)
		}
		if cmd.Name == "echo" && cmd.Command != "echo" {
			t.Fatalf("инструмент переименован: %+v", cmd)
		}
	}

	// prefix сужает каталог на внешнем уровне.
	names = nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{
		"server": "infra/lemonade", "detail": "names", "prefix": "ec",
	}))
	if len(names) != 1 || names[0] != "echo" {
		t.Fatalf("prefix: %v", names)
	}

	// describe_commands по пути: схема с путевым server и missing.
	res := call(t, cs, "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"echo", "nope"},
	})
	if res.IsError {
		t.Fatalf("describe: %s", resultText(t, res))
	}
	var described struct {
		Commands []struct {
			Server      string `json:"server"`
			Name        string `json:"name"`
			InputSchema any    `json:"inputSchema"`
		} `json:"commands"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &described); err != nil {
		t.Fatalf("describe не JSON: %v", err)
	}
	if len(described.Commands) != 1 || described.Commands[0].Name != "echo" || described.Commands[0].Server != "infra/lemonade" {
		t.Fatalf("схема не та: %+v", described.Commands)
	}
	if len(described.Missing) != 1 || described.Missing[0] != "nope" {
		t.Fatalf("missing: %v", described.Missing)
	}
	schema, _ := described.Commands[0].InputSchema.(map[string]any)
	if req, _ := schema["required"].([]any); len(req) != 1 || req[0] != "text" {
		t.Fatalf("схема потеряла required: %+v", schema)
	}
}

// ─── 5. вызов на глубину 1 и 2, invoke_many, слот ─────────────────────────────

func TestNestedInvokeDepth(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	f.tools["leaf"] = []nestedToolSpec{{name: "deep", text: "deep-result"}}
	inner2 := newNestedInner(t, []*config.Server{stdio("leaf")}, f)
	f.sets["nested2"] = inner2
	inner1 := newNestedInner(t, []*config.Server{stdio("lemonade"), stdio("nested2")}, f)
	f.sets["infra"] = inner1
	f.tools["local"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("local")}}, f)
	cs := clientFor(t, outer.Server())

	// Глубина 1: infra/lemonade/echo.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	})
	if res.IsError || !strings.Contains(resultText(t, res), `"hi"`) {
		t.Fatalf("глубина 1: %s", resultText(t, res))
	}

	// Глубина 2: infra/nested2/leaf/deep.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "infra/nested2/leaf", "command_name": "deep",
	})
	if res.IsError || !strings.Contains(resultText(t, res), "deep-result") {
		t.Fatalf("глубина 2: %s", resultText(t, res))
	}

	// invoke_many: локальный и путевой вызовы в одной пачке.
	res = call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
		{"server": "local", "command_name": "echo", "parameters": map[string]any{"text": "L"}},
		{"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "N"}},
	}})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	var answers []nestedManyAnswer
	if err := json.Unmarshal([]byte(resultText(t, res)), &answers); err != nil {
		t.Fatalf("invoke_many не JSON: %v", err)
	}
	if len(answers) != 2 || !answers[0].OK || !answers[1].OK {
		t.Fatalf("смешанная пачка не прошла: %+v", answers)
	}
	if answers[0].Server != "local" || answers[1].Server != "infra/lemonade" {
		t.Fatalf("серверные имена пачки: %+v", answers)
	}
}

func TestNestedInvokeManyAndSlot(t *testing.T) {
	f := newNestedFixture(t)
	var inflight, peak int32
	track := func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		n := atomic.AddInt32(&inflight, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if n <= old || atomic.CompareAndSwapInt32(&peak, old, n) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		atomic.AddInt32(&inflight, -1)
		return nestedText("ok"), nil
	}
	f.tools["one"] = []nestedToolSpec{{name: "work", handler: track}}
	f.tools["two"] = []nestedToolSpec{{name: "work", handler: track}}
	inner := newNestedInner(t, []*config.Server{stdio("one"), stdio("two")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	// Один слот на корень: два вызова на разных детей одного набора не идут
	// одновременно, хотя это разные физические процессы внутри набора.
	setSlotLimit(outer, 1)
	var wg sync.WaitGroup
	errs := make(chan string, 2)
	for _, child := range []string{"one", "two"} {
		wg.Add(1)
		go func(child string) {
			defer wg.Done()
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "invoke_command",
				Arguments: map[string]any{
					"server": "infra/" + child, "command_name": "work",
				},
			})
			if err != nil {
				errs <- err.Error()
				return
			}
			if res.IsError {
				// Не t.Fatalf: он допустим только в горутине теста.
				errs <- nestedResultText(res)
			}
		}(child)
	}
	wg.Wait()
	close(errs)
	for text := range errs {
		t.Fatalf("вызов не прошёл: %s", text)
	}
	if got := atomic.LoadInt32(&peak); got != 1 {
		t.Fatalf("разных детей одного корня вели параллельно: peak=%d, слот не по корню", got)
	}
	if outer.slots.byKey["infra/one"] != nil || outer.slots.byKey["infra/two"] != nil {
		t.Fatalf("слот заведён на путь, а не на корень: %v", outer.slots.byKey)
	}
}

func setSlotLimit(m *Manager, n int) {
	m.slots.mu.Lock()
	m.slots.limit = n
	m.slots.mu.Unlock()
}

// nestedResultText — текст ответа без t: вызывается и из горутин.
func nestedResultText(res *mcp.CallToolResult) string {
	if res == nil || len(res.Content) == 0 {
		return "пустой ответ"
	}
	if text, ok := res.Content[0].(*mcp.TextContent); ok {
		return text.Text
	}
	return "ответ без текста"
}

// ─── 6. права ─────────────────────────────────────────────────────────────────

func TestNestedPermissions(t *testing.T) {
	rig := func(t *testing.T, outerCfg *config.Config) (*Manager, *nestedFixture) {
		t.Helper()
		f := newNestedFixture(t)
		f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
		inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
		f.sets["infra"] = inner
		return newNestedOuter(t, outerCfg, f), f
	}
	invoke := func(t *testing.T, m *Manager, ctx context.Context) *mcp.CallToolResult {
		t.Helper()
		res, err := m.invokeCommand(ctx, toolReq("invoke_command",
			`{"server":"infra/lemonade","command_name":"echo","parameters":{"text":"x"}}`))
		if err != nil {
			t.Fatalf("invokeCommand: %v", err)
		}
		return res
	}

	t.Run("server rule sees child/tool", func(t *testing.T) {
		srv := stdio("infra")
		srv.Permissions = nestedPerms(config.Rule{Pattern: "lemonade/*", Action: config.PermissionDeny})
		m, f := rig(t, &config.Config{Servers: []*config.Server{srv}})
		res := invoke(t, m, context.Background())
		if !res.IsError || !strings.Contains(resultText(t, res), "Blocked by mcprig policy") {
			t.Fatalf("серверное правило не отбило: %s", resultText(t, res))
		}
		if n := f.count("lemonade"); n != 0 {
			t.Fatalf("запрещённый вызов дошёл до фикстуры: %d", n)
		}
	})

	t.Run("global rule sees full path", func(t *testing.T) {
		m, f := rig(t, &config.Config{
			Servers: []*config.Server{stdio("infra")},
			Permissions: nestedPerms(config.Rule{
				Server: "infra/lemonade", Pattern: "*", Action: config.PermissionDeny,
			}),
		})
		res := invoke(t, m, context.Background())
		if !res.IsError {
			t.Fatalf("глобальное правило не отбило: %s", resultText(t, res))
		}
		if n := f.count("lemonade"); n != 0 {
			t.Fatalf("глобальный deny дошёл до фикстуры: %d", n)
		}
	})

	t.Run("profile sees full path", func(t *testing.T) {
		m, f := rig(t, &config.Config{
			Servers:   []*config.Server{stdio("infra")},
			Profiles:  map[string]*config.Profile{"reader": {Deny: []string{"infra/lemonade/echo"}}},
			Transport: &config.HTTPTransport{KeyProfiles: map[string]string{nestedFP: "reader"}},
		})
		res := invoke(t, m, nestedKeyCtx())
		if !res.IsError || !strings.Contains(resultText(t, res), "профиль reader") {
			t.Fatalf("профиль не отбил: %s", resultText(t, res))
		}
		if n := f.count("lemonade"); n != 0 {
			t.Fatalf("профиль пропустил вызов к фикстуре: %d", n)
		}
		// Тот же набор без ключа профиль не применяет.
		if res := invoke(t, m, context.Background()); res.IsError {
			t.Fatalf("без ключа вызов отбит: %s", resultText(t, res))
		}
	})

	t.Run("inner deny arrives as isError", func(t *testing.T) {
		f := newNestedFixture(t)
		f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
		child := stdio("lemonade")
		child.Permissions = nestedPerms(config.Rule{Pattern: "*", Action: config.PermissionDeny})
		inner := newNestedInner(t, []*config.Server{child}, f)
		f.sets["infra"] = inner
		m := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
		res := invoke(t, m, context.Background())
		if !res.IsError || !strings.Contains(resultText(t, res), "Blocked by mcprig policy") {
			t.Fatalf("внутренний deny не дошёл: %s", resultText(t, res))
		}
		if n := f.count("lemonade"); n != 0 {
			t.Fatalf("внутренний deny не отбил вызов фикстуры: %d", n)
		}
	})
}

// ─── 7. карантин ──────────────────────────────────────────────────────────────

func TestNestedQuarantine(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	outer.LockPath = lock
	cs := clientFor(t, outer.Server())

	invoke := func() *mcp.CallToolResult {
		return call(t, cs, "invoke_command", map[string]any{
			"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"},
		})
	}

	// Первый вызов пишет ключ root/child/tool в замок и проходит.
	if res := invoke(); res.IsError {
		t.Fatalf("первый вызов отбит: %s", resultText(t, res))
	}
	entry, ok := toollock.Read(lock).Tools["infra/lemonade/echo"]
	if !ok || entry.Hash == "" || entry.ApprovedBy != "auto" {
		t.Fatalf("нет записи карантина по путевому имени: %+v", toollock.Read(lock).Tools)
	}

	// Подмена одобренного хэша — отказ с полным путевым именем.
	state := toollock.Read(lock)
	entry = state.Tools["infra/lemonade/echo"]
	entry.Hash = strings.Repeat("0", 64)
	state.Tools["infra/lemonade/echo"] = entry
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись подмены: %v", err)
	}
	res := invoke()
	if !res.IsError || !strings.Contains(resultText(t, res), "infra/lemonade/echo") {
		t.Fatalf("подмена не отбита путевым именем: %s", resultText(t, res))
	}

	// Одобрение по путевому имени снимает отказ.
	state = toollock.Read(lock)
	entry = state.Tools["infra/lemonade/echo"]
	approved, ok := toollock.Approve(entry, "panel", "2026-12-07T00:00:00Z")
	if !ok {
		t.Fatalf("одобрять нечего: %+v", entry)
	}
	state.Tools["infra/lemonade/echo"] = approved
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись одобрения: %v", err)
	}
	if res := invoke(); res.IsError {
		t.Fatalf("после одобрения отбит: %s", resultText(t, res))
	}

	// Без LockPath проверка пропускается: вызов идёт, файла никто не заводит.
	noLock := filepath.Join(t.TempDir(), "absent.json")
	outer2 := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	res = call(t, clientFor(t, outer2.Server()), "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "y"},
	})
	if res.IsError {
		t.Fatalf("без замка вызов отбит: %s", resultText(t, res))
	}
	if _, err := toollock.ReadFile(noLock); err == nil {
		t.Fatalf("без LockPath создан файл %s", noLock)
	}
}

// ─── 8. поиск ─────────────────────────────────────────────────────────────────

func TestNestedSearch(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", desc: "Echo the given text back.", required: []string{"text"}}}
	f.tools["context7"] = []nestedToolSpec{{name: "docs", desc: "Library documentation lookup."}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade"), stdio("context7")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	search := func(server string) searchOut {
		t.Helper()
		args := map[string]any{"query": "echo"}
		if server != "" {
			args["server"] = server
		}
		res := call(t, cs, "search_tools", args)
		if res.IsError {
			t.Fatalf("search_tools: %s", resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		return out
	}

	out := search("")
	var hit *searchHit
	for i := range out.Results {
		if metaToolNames[out.Results[i].CommandName] {
			t.Fatalf("meta-tool вложенного набора попал в выдачу: %+v", out.Results[i])
		}
		if out.Results[i].Server == "infra/lemonade" && out.Results[i].CommandName == "echo" {
			hit = &out.Results[i]
		}
	}
	if hit == nil {
		t.Fatalf("инструмент вложенного ребёнка не найден: %+v", out.Results)
	}
	params, _ := hit.Call["parameters"].(map[string]any)
	if params["text"] != "<text>" {
		t.Fatalf("готовый вызов без заглушки обязательного поля: %+v", hit.Call)
	}
	if hit.Call["server"] != "infra/lemonade" || hit.Call["command_name"] != "echo" {
		t.Fatalf("готовый вызов не путевой: %+v", hit.Call)
	}

	// server:"infra" и "infra/lemonade" сужают выдачу.
	for _, r := range search("infra").Results {
		if !strings.HasPrefix(r.Server, "infra/") {
			t.Fatalf("server:infra отдал чужую строку: %+v", r)
		}
	}
	for _, r := range search("infra/lemonade").Results {
		if r.Server != "infra/lemonade" {
			t.Fatalf("путь не сузил поиск: %+v", r)
		}
	}

	// Кэш и refresh не ломают выдачу.
	if res := call(t, cs, "list_commands", map[string]any{"server": "infra", "refresh": true}); res.IsError {
		t.Fatalf("refresh каталога: %s", resultText(t, res))
	}
	if res := call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade", "refresh": true}); res.IsError {
		t.Fatalf("refresh пути: %s", resultText(t, res))
	}
	again := search("")
	found := false
	for _, r := range again.Results {
		if r.Server == "infra/lemonade" && r.CommandName == "echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("после refresh поиск потерял инструмент: %+v", again.Results)
	}

	// Упавший единственный ребёнок — unavailable, а не пустая выдача без причины.
	f2 := newNestedFixture(t)
	broken := stdio("broken")
	broken.ConfigError = "битый конфиг"
	inner2 := newNestedInner(t, []*config.Server{broken}, f2)
	f2.sets["infra"] = inner2
	outer2 := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f2)
	res := call(t, clientFor(t, outer2.Server()), "search_tools", map[string]any{"query": "echo"})
	var down searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &down); err != nil {
		t.Fatalf("поиск упавшего ребёнка не JSON: %v", err)
	}
	if len(down.Unavailable) == 0 || !strings.Contains(down.Unavailable[0].Error, "broken") {
		t.Fatalf("упавший ребёнок не попал в unavailable: %+v", down)
	}
}

// ─── 9. глубина и отсутствие ретрая ──────────────────────────────────────────

func TestNestedDepthAndNoRetry(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	f.tools["local"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("local")}}, f)
	cs := clientFor(t, outer.Server())

	for _, args := range []map[string]any{
		{"depth": 3},
		{"server": "infra", "depth": 3},
	} {
		res := call(t, cs, "list_servers", args)
		if !res.IsError || !strings.Contains(resultText(t, res), "максимум 2") {
			t.Fatalf("list_servers %v не отверг глубину: %s", args, resultText(t, res))
		}
	}
	res := call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 3})
	if !res.IsError || !strings.Contains(resultText(t, res), "максимум 2") {
		t.Fatalf("list_commands не отверг глубину: %s", resultText(t, res))
	}
	// Глубина 1 по умолчанию.
	if res := call(t, cs, "list_commands", map[string]any{"server": "infra"}); res.IsError {
		t.Fatalf("глубина по умолчанию: %s", resultText(t, res))
	}

	// Внешний путевой вызов не повторяется на ErrConnectionClosed: один dial.
	ctx := context.Background()
	if _, err := outer.serverTools(ctx, "infra"); err != nil {
		t.Fatalf("прогрев infra: %v", err)
	}
	if n := f.count("infra"); n != 1 {
		t.Fatalf("прогрев infra сделал %d диалов", n)
	}
	breakCachedSession(t, outer, "infra")
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"},
	})
	if !res.IsError || !strings.Contains(resultText(t, res), "infra/lemonade") {
		t.Fatalf("обрыв не назван путём: %s", resultText(t, res))
	}
	if n := f.count("infra"); n != 1 {
		t.Fatalf("путевой вызов повторился: %d диалов (ждали 1)", n)
	}

	// Локальный вызов тот же обрыв повторяет: ретрай принадлежит invoke_command,
	// а не пути.
	if _, err := outer.serverTools(ctx, "local"); err != nil {
		t.Fatalf("прогрев local: %v", err)
	}
	if n := f.count("local"); n != 1 {
		t.Fatalf("прогрев local сделал %d диалов", n)
	}
	breakCachedSession(t, outer, "local")
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "local", "command_name": "echo", "parameters": map[string]any{"text": "y"},
	})
	if res.IsError {
		t.Fatalf("локальный вызов не повторился: %s", resultText(t, res))
	}
	if n := f.count("local"); n != 2 {
		t.Fatalf("локальный вызов не сделал повтор: %d диалов (ждали 2)", n)
	}
}

func breakCachedSession(t *testing.T, m *Manager, name string) {
	t.Helper()
	e := m.find(name)
	if e == nil {
		t.Fatalf("нет сервера %q", name)
	}
	sess := e.conn.take()
	if sess == nil {
		t.Fatalf("у %q нет сессии для обрыва", name)
	}
	_ = sess.Close()
	e.conn.mu.Lock()
	e.conn.sess = sess
	e.conn.mu.Unlock()
}

// ─── 10. обратная совместимость ──────────────────────────────────────────────

func TestNestedBackwardCompatible(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["local"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("local")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "list_servers", nil)
	raw := resultText(t, res)
	for _, key := range []string{`"kind"`, `"chain"`, `"parent"`, `"depth"`, `"chainError"`} {
		if strings.Contains(raw, key) {
			t.Fatalf("обычный набор получил новое поле %s: %s", key, raw)
		}
	}
	for _, want := range []string{`"name": "local"`, `"enabled": true`, `"healthy": true`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("в ответе нет %s: %s", want, raw)
		}
	}
	if res.Meta != nil {
		if meta, _ := json.Marshal(res.Meta); strings.Contains(string(meta), "chainError") {
			t.Fatalf("обычный набор получил chainError: %s", meta)
		}
	}

	// depth у обычного сервера ничего не разворачивает и не ломает ответ.
	if rows := nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 2})); len(rows) != 1 || rows[0].Name != "local" {
		t.Fatalf("depth:2 на обычном наборе: %+v", rows)
	}
	if res := call(t, cs, "invoke_command", map[string]any{
		"server": "local", "command_name": "echo", "parameters": map[string]any{"text": "ok"},
	}); res.IsError || !strings.Contains(resultText(t, res), "ok") {
		t.Fatalf("обычный вызов сломан: %s", resultText(t, res))
	}
}

// Санity: путь в счётчиках и ключах не теряет разделитель.
func TestNestedPathKeyShape(t *testing.T) {
	key := toollock.Key("infra", "lemonade/echo")
	if key != "infra/lemonade/echo" {
		t.Fatalf("ключ карантина: %s", key)
	}
	if _, tool := toollock.Split(key); tool != "lemonade/echo" {
		t.Fatalf("Split потерял путь: %s", tool)
	}
	if got := fmt.Sprint(nestedHint("infra")); !strings.Contains(got, "infra/<сервер>") {
		t.Fatalf("подсказка набора: %s", got)
	}
}
