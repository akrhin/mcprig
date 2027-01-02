package mcpserver

// Вложенный набор: настоящий Manager mcprig как апстрим внешнего набора.
// Соединение идёт через mcp.NewInMemoryTransports, поэтому портов и процессов
// здесь нет: проверяется адресация <набор>/<сервер>[/<сервер>], права,
// карантин, поиск и отсутствие ретрая на путевом вызове.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	Healthy *bool    `json:"healthy"`
	Unknown bool     `json:"unknown"`
	State   string   `json:"state"`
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
	if on == nil || on.Healthy == nil || !*on.Healthy || on.Unknown || on.State != "ready" {
		t.Fatalf("живой ребёнок не здоров: %+v", rows)
	}
	broken := nestedRowNamed(rows, "infra/bad")
	if broken == nil || broken.Healthy == nil || *broken.Healthy || broken.State != "error" || !strings.Contains(broken.Error, "битый конфиг") {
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

	// Следующий путевой вызов набирает сессию заново: обрыв не залипает.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"},
	})
	if res.IsError {
		t.Fatalf("после обрыва путевой вызов не восстановился: %s", resultText(t, res))
	}
	if n := f.count("infra"); n != 2 {
		t.Fatalf("восстановление сделало %d диалов (ждали 2)", n)
	}

	// Локальный вызов обрыв после отправки тоже не повторяет: ретрай — только
	// на недоставленном запросе (dial или запись), а не на любом обрыве.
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
	if !res.IsError {
		t.Fatalf("локальный вызов после обрыва повторён: %s", resultText(t, res))
	}
	if n := f.count("local"); n != 1 {
		t.Fatalf("локальный вызов после обрыва сделал %d диалов (ждали 1)", n)
	}
	// Следующий вызов набирает сессию заново.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "local", "command_name": "echo", "parameters": map[string]any{"text": "y"},
	})
	if res.IsError {
		t.Fatalf("после обрыва локальный вызов не восстановился: %s", resultText(t, res))
	}
	if n := f.count("local"); n != 2 {
		t.Fatalf("восстановление сделало %d диалов (ждали 2)", n)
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

// breakInstalledSession closes the cached session without removing it: ровно так
// выглядит смерть процесса набора — conn всё ещё держит мёртвую сессию.
func breakInstalledSession(t *testing.T, m *Manager, name string) *mcp.ClientSession {
	t.Helper()
	e := m.find(name)
	if e == nil {
		t.Fatalf("нет сервера %q", name)
	}
	e.conn.mu.Lock()
	sess := e.conn.sess
	e.conn.mu.Unlock()
	if sess == nil {
		t.Fatalf("у %q нет установленной сессии", name)
	}
	_ = sess.Close()
	return sess
}

// Мёртвая сессия набора не остаётся healthy: проба видит закрытый транспорт,
// выбрасывает сессию и кэширует отказ с причиной.
func TestNestedDeadSetUnhealthy(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())
	ctx := context.Background()

	if _, err := outer.serverTools(ctx, "infra"); err != nil {
		t.Fatalf("прогрев infra: %v", err)
	}
	breakInstalledSession(t, outer, "infra")
	e := outer.find("infra")
	deadline := time.Now().Add(5 * time.Second)
	for !e.conn.cachedDead() {
		if time.Now().After(deadline) {
			t.Fatal("закрытая сессия не отмечена мёртвой")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// TTL пробы — 15 с: без сброса панель показала бы старый healthy.
	e.healthMu.Lock()
	e.health = healthState{}
	e.healthMu.Unlock()

	rows := nestedRowsOf(t, call(t, cs, "list_servers", nil))
	found := false
	for _, r := range rows {
		if r.Name != "infra" {
			continue
		}
		found = true
		if r.Healthy == nil || *r.Healthy || r.State != "error" || r.Error == "" {
			t.Fatalf("мёртвый набор не назван больным: %+v", r)
		}
	}
	if !found {
		t.Fatalf("в list_servers нет infra: %+v", rows)
	}
	if e.conn.live() {
		t.Fatal("мёртвая сессия осталась в conn после пробы")
	}
}

// Read-only обход набора восстанавливается одним пользовательским вызовом:
// первый list_servers падает на мёртвой сессии, nestedRead повторяет его на
// свежем диале.
func TestNestedReadRecovery(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())
	ctx := context.Background()

	if _, err := outer.serverTools(ctx, "infra"); err != nil {
		t.Fatalf("прогрев infra: %v", err)
	}
	if n := f.count("infra"); n != 1 {
		t.Fatalf("прогрев infra сделал %d диалов", n)
	}
	breakInstalledSession(t, outer, "infra")
	if res := call(t, cs, "list_servers", map[string]any{"server": "infra"}); res.IsError {
		t.Fatalf("read-вызов не восстановился после обрыва: %s", resultText(t, res))
	}
	if n := f.count("infra"); n != 2 {
		t.Fatalf("восстановление сделало %d диалов (ждали 2)", n)
	}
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

// ─── 11. контракт depth: плоский и именованный ───────────────────────────────

// nestedDepthTree строит топологию outer→infra→nested2→leaf.
func nestedDepthTree(t *testing.T) (*nestedFixture, *Manager) {
	t.Helper()
	f := newNestedFixture(t)
	f.tools["leaf"] = []nestedToolSpec{{name: "deep", desc: "Deep leaf operation.", required: []string{"text"}}}
	inner2 := newNestedInner(t, []*config.Server{stdio("leaf")}, f)
	f.sets["nested2"] = inner2
	inner1 := newNestedInner(t, []*config.Server{stdio("nested2")}, f)
	f.sets["infra"] = inner1
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	return f, outer
}

func TestNestedDepthTreeContract(t *testing.T) {
	_, outer := nestedDepthTree(t)
	cs := clientFor(t, outer.Server())

	// Плоский depth:2 — прямые дети верхних наборов, без внуков.
	rows := nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 2}))
	child := nestedRowNamed(rows, "infra/nested2")
	if child == nil || child.Parent != "infra" || child.Depth != 2 || child.Kind != "set" {
		t.Fatalf("плоский depth:2: нет прямого ребёнка-набора: %+v", rows)
	}
	if row := nestedRowNamed(rows, "infra/nested2/leaf"); row != nil {
		t.Fatalf("плоский depth:2 отдал внука: %+v", *row)
	}
	for _, row := range rows {
		if row.Depth > 2 {
			t.Fatalf("плоский depth:2 отдал строку глубже двух: %+v", rows)
		}
	}

	// Именованный depth:2 — дети Depth:1, внуки Depth:2.
	rows = nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"server": "infra", "depth": 2}))
	child = nestedRowNamed(rows, "infra/nested2")
	if child == nil || child.Parent != "infra" || child.Depth != 1 {
		t.Fatalf("именованный depth:2: ребёнок не Depth:1: %+v", rows)
	}
	grand := nestedRowNamed(rows, "infra/nested2/leaf")
	if grand == nil || grand.Parent != "infra/nested2" || grand.Depth != 2 {
		t.Fatalf("именованный depth:2: внук не Depth:2: %+v", rows)
	}

	// Без depth children в верхнем списке нет вовсе.
	rows = nestedRowsOf(t, call(t, cs, "list_servers", nil))
	for _, row := range rows {
		if row.Parent != "" || row.Depth != 0 {
			t.Fatalf("list_servers без depth отдал дочернюю строку: %+v", rows)
		}
	}
}

func TestNestedDepthColdProbeFalse(t *testing.T) {
	// Отдельная фикстура: холодный путь проверяется на чистом кэше.
	f, _ := nestedDepthTree(t)
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	// Холодно: probe:false не пробует ни детей, ни листьев.
	rows := nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 2, "probe": false}))
	row := nestedRowNamed(rows, "infra")
	if row == nil || row.Healthy != nil || !row.Unknown || row.State != "unknown" {
		t.Fatalf("холодный probe:false: верхняя строка не healthy:null/unknown: %+v", rows)
	}
	if n := f.count("leaf"); n != 0 {
		t.Fatalf("холодный probe:false поднял лист: %d диалов", n)
	}

	// Прогрев дерева, потом то же плоское дерево без probe: строки детей
	// берутся из снимка, листья по-прежнему не поднимаются.
	if res := call(t, cs, "list_servers", nil); res.IsError {
		t.Fatalf("прогрев: %s", resultText(t, res))
	}
	rows = nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 2, "probe": false}))
	child := nestedRowNamed(rows, "infra/nested2")
	if child == nil || child.Healthy != nil || !child.Unknown || child.State != "unknown" {
		t.Fatalf("прогретый probe:false: ребёнок не healthy:null/unknown: %+v", rows)
	}
	if nestedRowNamed(rows, "infra/nested2/leaf") != nil {
		t.Fatalf("прогретый probe:false отдал внука: %+v", rows)
	}
	if n := f.count("leaf"); n != 0 {
		t.Fatalf("прогретый probe:false поднял лист: %d диалов", n)
	}
}

// ─── 12. точное имя с "/" выигрывает у пути во всех инструментах ─────────────

func TestNestedExactNameCollisionAcrossTools(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	f.tools["infra/lemonade"] = []nestedToolSpec{{name: "literal", desc: "Literal exact-name tool.", text: "literal-result"}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("infra/lemonade")}}, f)
	cs := clientFor(t, outer.Server())

	search := func(args map[string]any) searchOut {
		t.Helper()
		res := call(t, cs, "search_tools", args)
		if res.IsError {
			t.Fatalf("search_tools %v: %s", args, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		return out
	}
	assertLiteral := func(out searchOut, scope string) {
		t.Helper()
		if len(out.Results) == 0 {
			t.Fatalf("%s: пустая выдача, unavailable: %+v", scope, out.Unavailable)
		}
		for _, r := range out.Results {
			if r.Server == "infra/lemonade" && r.CommandName == "literal" {
				return
			}
		}
		t.Fatalf("%s: точный сервер не найден: %+v (unavailable: %+v)", scope, out.Results, out.Unavailable)
	}

	// Скоупленный поиск точного сервера: literal, без unavailable.
	scoped := search(map[string]any{"query": "literal", "server": "infra/lemonade"})
	assertLiteral(scoped, "server:infra/lemonade")
	if len(scoped.Unavailable) != 0 {
		t.Fatalf("точный сервер ушёл в unavailable: %+v", scoped.Unavailable)
	}

	// Общий поиск видит точный сервер, а не только набор по пути.
	assertLiteral(search(map[string]any{"query": "literal"}), "общий поиск")

	// invoke_command по точному имени идёт в literal, а не в echo пути.
	res := call(t, cs, "invoke_command", map[string]any{"server": "infra/lemonade", "command_name": "literal"})
	if res.IsError || !strings.Contains(resultText(t, res), "literal-result") {
		t.Fatalf("invoke по точному имени: %s", resultText(t, res))
	}

	// describe_commands по точному имени отдаёт схему literal.
	res = call(t, cs, "describe_commands", map[string]any{"server": "infra/lemonade", "command_names": []string{"literal"}})
	if res.IsError {
		t.Fatalf("describe по точному имени: %s", resultText(t, res))
	}
	var described struct {
		Commands []struct {
			Server string `json:"server"`
			Name   string `json:"name"`
		} `json:"commands"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &described); err != nil {
		t.Fatalf("describe не JSON: %v", err)
	}
	if len(described.Commands) != 1 || described.Commands[0].Name != "literal" || len(described.Missing) != 0 {
		t.Fatalf("describe точного имени: %+v", described)
	}
}

// ─── 13. поиск на глубину два ────────────────────────────────────────────────

func TestNestedSearchDepth2(t *testing.T) {
	_, outer := nestedDepthTree(t)
	cs := clientFor(t, outer.Server())

	search := func(args map[string]any) searchOut {
		t.Helper()
		res := call(t, cs, "search_tools", args)
		if res.IsError {
			t.Fatalf("search_tools %v: %s", args, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		return out
	}
	findDeep := func(out searchOut, scope string) {
		t.Helper()
		if len(out.Results) == 0 {
			t.Fatalf("%s: пустая выдача, unavailable: %+v", scope, out.Unavailable)
		}
		for i := range out.Results {
			r := &out.Results[i]
			if metaToolNames[r.CommandName] {
				t.Fatalf("%s: meta-tool в выдаче: %+v", scope, *r)
			}
			if r.Server != "infra/nested2/leaf" || r.CommandName != "deep" {
				continue
			}
			params, _ := r.Call["parameters"].(map[string]any)
			if params["text"] != "<text>" {
				t.Fatalf("%s: обязательное поле без заглушки: %+v", scope, r.Call)
			}
			if r.Call["server"] != "infra/nested2/leaf" || r.Call["command_name"] != "deep" {
				t.Fatalf("%s: готовый вызов не путевой: %+v", scope, r.Call)
			}
			return
		}
		t.Fatalf("%s: инструмент внука не найден: %+v", scope, out.Results)
	}

	findDeep(search(map[string]any{"query": "deep"}), "общий поиск")
	findDeep(search(map[string]any{"query": "deep", "server": "infra/nested2"}), "server:infra/nested2")
}

// ─── 14. права по пути в каталоге, describe и поиске ────────────────────────

func TestNestedPathPermissionsCatalog(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{
		{name: "echo", desc: "Echo the given text back.", required: []string{"text"}},
		{name: "docs", desc: "Library documentation lookup."},
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{
		Servers:     []*config.Server{stdio("infra")},
		Permissions: nestedPerms(config.Rule{Server: "infra/lemonade", Pattern: "echo", Action: config.PermissionDeny}),
	}, f)
	cs := clientFor(t, outer.Server())

	hasCmd := func(cmds []nestedCmdRow, server, name string) bool {
		for _, cmd := range cmds {
			if cmd.Server == server && cmd.Name == name {
				return true
			}
		}
		return false
	}

	// Дерево набора: echo скрыт правилом, соседний docs остаётся.
	cmds := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 2}))
	if hasCmd(cmds, "infra/lemonade", "echo") {
		t.Fatalf("каталог дерева отдал запрещённый echo: %+v", cmds)
	}
	if !hasCmd(cmds, "infra/lemonade", "docs") {
		t.Fatalf("каталог дерева потерял соседний docs: %+v", cmds)
	}

	// Каталог самого ребёнка: echo нет, docs есть.
	names := nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade", "detail": "names"}))
	for _, name := range names {
		if name == "echo" {
			t.Fatalf("каталог ребёнка отдал запрещённый echo: %v", names)
		}
	}
	if strings.Join(names, ",") != "docs" {
		t.Fatalf("каталог ребёнка потерял docs: %v", names)
	}

	// describe: запрещённый — missing, соседний отдаёт схему.
	res := call(t, cs, "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"echo", "docs"},
	})
	if res.IsError {
		t.Fatalf("describe по пути: %s", resultText(t, res))
	}
	var described struct {
		Commands []struct {
			Server string `json:"server"`
			Name   string `json:"name"`
		} `json:"commands"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &described); err != nil {
		t.Fatalf("describe не JSON: %v", err)
	}
	if len(described.Commands) != 1 || described.Commands[0].Name != "docs" || len(described.Missing) != 1 || described.Missing[0] != "echo" {
		t.Fatalf("describe не применил правило: %+v", described)
	}

	search := func(query string) searchOut {
		t.Helper()
		res := call(t, cs, "search_tools", map[string]any{"query": query, "server": "infra"})
		if res.IsError {
			t.Fatalf("search_tools %s: %s", query, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		return out
	}
	for _, hit := range search("echo").Results {
		if hit.Server == "infra/lemonade" && hit.CommandName == "echo" {
			t.Fatalf("поиск отдал запрещённый echo: %+v", hit)
		}
	}
	found := false
	for _, hit := range search("docs").Results {
		if hit.Server == "infra/lemonade" && hit.CommandName == "docs" {
			found = true
		}
	}
	if !found {
		t.Fatal("поиск потерял соседний docs")
	}
}

// ─── 15. invoke_many по пути: права, карантин, отсутствие ретрая ─────────────

func TestNestedInvokeManyPathDeny(t *testing.T) {
	f := newNestedFixture(t)
	var executions int32
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}, handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		atomic.AddInt32(&executions, 1)
		return nestedText("path-result"), nil
	}}}
	f.tools["local"] = []nestedToolSpec{{name: "echo", text: "local-result"}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{
		Servers:     []*config.Server{stdio("infra"), stdio("local")},
		Permissions: nestedPerms(config.Rule{Server: "infra/lemonade", Pattern: "echo", Action: config.PermissionDeny}),
	}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
		{"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"}},
		{"server": "local", "command_name": "echo"},
	}})
	var answers []nestedManyAnswer
	if err := json.Unmarshal([]byte(resultText(t, res)), &answers); err != nil {
		t.Fatalf("invoke_many не JSON: %v", err)
	}
	if len(answers) != 2 || answers[0].OK || !strings.Contains(answers[0].Error, "Blocked by mcprig policy") {
		t.Fatalf("запрещённый элемент пачки не отбит: %+v", answers)
	}
	if !answers[1].OK || !strings.Contains(fmt.Sprint(answers[1].Result), "local-result") {
		t.Fatalf("соседний локальный вызов не прошёл: %+v", answers[1])
	}
	if n := f.count("lemonade"); n != 0 || atomic.LoadInt32(&executions) != 0 {
		t.Fatalf("запрещённый путевой вызов дошёл до downstream: dials=%d executions=%d", n, executions)
	}
}

func TestNestedInvokeManyPathQuarantine(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	f := newNestedFixture(t)
	var executions int32
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}, handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		atomic.AddInt32(&executions, 1)
		return nestedText("path-result"), nil
	}}}
	f.tools["local"] = []nestedToolSpec{{name: "echo", text: "local-result"}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("local")}}, f)
	outer.LockPath = lock
	cs := clientFor(t, outer.Server())

	batch := []map[string]any{
		{"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"text": "x"}},
		{"server": "local", "command_name": "echo"},
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": batch})
	var answers []nestedManyAnswer
	if err := json.Unmarshal([]byte(resultText(t, res)), &answers); err != nil {
		t.Fatalf("invoke_many не JSON: %v", err)
	}
	if len(answers) != 2 || !answers[0].OK || !answers[1].OK {
		t.Fatalf("первая пачка не прошла: %+v", answers)
	}
	raw, _ := json.Marshal(answers[0].Result)
	if !strings.Contains(string(raw), "path-result") {
		t.Fatalf("ответ вложенного инструмента потерян: %s", raw)
	}
	if atomic.LoadInt32(&executions) != 1 {
		t.Fatalf("первый путевой вызов выполнен %d раз", executions)
	}

	// Подмена одобренного хэша: элемент отбит с путём, сосед проходит,
	// downstream больше не выполнялся.
	state := toollock.Read(lock)
	entry := state.Tools["infra/lemonade/echo"]
	entry.Hash = strings.Repeat("0", 64)
	state.Tools["infra/lemonade/echo"] = entry
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись подмены: %v", err)
	}
	res = call(t, cs, "invoke_many", map[string]any{"calls": batch})
	answers = nil
	if err := json.Unmarshal([]byte(resultText(t, res)), &answers); err != nil {
		t.Fatalf("invoke_many не JSON: %v", err)
	}
	if len(answers) != 2 || answers[0].OK || !strings.Contains(answers[0].Error, "infra/lemonade/echo") {
		t.Fatalf("подмена не отбита путевым именем: %+v", answers)
	}
	if !answers[1].OK || !strings.Contains(fmt.Sprint(answers[1].Result), "local-result") {
		t.Fatalf("соседний локальный вызов не прошёл после отказа: %+v", answers[1])
	}
	if got := atomic.LoadInt32(&executions); got != 1 {
		t.Fatalf("заблокированный вызов выполнился: executions=%d (ждали 1)", got)
	}
}

func TestNestedInvokeManyPathNoRetry(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", text: "path-result"}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	batch := func() []nestedManyAnswer {
		t.Helper()
		res := call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
			{"server": "infra/lemonade", "command_name": "echo"},
		}})
		var answers []nestedManyAnswer
		if err := json.Unmarshal([]byte(resultText(t, res)), &answers); err != nil {
			t.Fatalf("invoke_many не JSON: %v", err)
		}
		return answers
	}

	answers := batch()
	if len(answers) != 1 || !answers[0].OK {
		t.Fatalf("первый путевой вызов пачки: %+v", answers)
	}
	if n := f.count("infra"); n != 1 {
		t.Fatalf("первый вызов сделал %d диалов (ждали 1)", n)
	}
	breakCachedSession(t, outer, "infra")
	answers = batch()
	if len(answers) != 1 || answers[0].OK || !strings.Contains(answers[0].Error, "infra/lemonade") {
		t.Fatalf("обрыв не назван путём: %+v", answers)
	}
	if n := f.count("infra"); n != 1 {
		t.Fatalf("invoke_many повторил путевой вызов: %d диалов (ждали 1)", n)
	}
}

// ─── 16. границы depth и длины пути ─────────────────────────────────────────

func TestNestedDepthBoundaries(t *testing.T) {
	_, outer := nestedDepthTree(t)
	cs := clientFor(t, outer.Server())

	for _, args := range []map[string]any{
		{"depth": -1},
		{"server": "infra", "depth": -1},
	} {
		res := call(t, cs, "list_servers", args)
		if !res.IsError || !strings.Contains(resultText(t, res), "минимум 1") {
			t.Fatalf("list_servers %v не отверг глубину: %s", args, resultText(t, res))
		}
	}
	// depth:0 — значение по умолчанию: только верхний список.
	rows := nestedRowsOf(t, call(t, cs, "list_servers", map[string]any{"depth": 0}))
	for _, row := range rows {
		if row.Parent != "" || row.Depth != 0 {
			t.Fatalf("depth:0 развернул дерево: %+v", rows)
		}
	}

	// Путь ровно в четыре сегмента разбирается, а не режется.
	e, rest, err := outer.resolveServer(context.Background(), "infra/nested2/leaf/x")
	if err != nil {
		t.Fatalf("четырёхсегментный путь отвергнут: %v", err)
	}
	if e.server().Name != "infra" || rest != "nested2/leaf/x" {
		t.Fatalf("разбор четырёх сегментов: root=%s rest=%s", e.server().Name, rest)
	}
	if _, _, err := outer.resolveServer(context.Background(), "infra/a/b/c/d"); err == nil || !strings.Contains(err.Error(), "длиннее 4 сегментов") {
		t.Fatalf("пятисегментный путь не отвергнут: %v", err)
	}
}

// ─── 17. B1, маска ошибок и тень пути ────────────────────────────────────────

// B1: ошибка сломанного ребёнка не теряется, когда сосед ответил каталогом.
func TestNestedSearchBrokenChildUnavailable(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["ok"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	broken := stdio("broken")
	broken.ConfigError = "битый конфиг"
	inner := newNestedInner(t, []*config.Server{stdio("ok"), broken}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "search_tools", map[string]any{"query": "echo"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("поиск не JSON: %v", err)
	}
	healthy := false
	for _, hit := range out.Results {
		if hit.Server == "infra/ok" && hit.CommandName == "echo" {
			healthy = true
		}
	}
	if !healthy {
		t.Fatalf("живой ребёнок потерян: results=%+v unavailable=%+v", out.Results, out.Unavailable)
	}
	var down *searchServerErr
	for i := range out.Unavailable {
		if out.Unavailable[i].Server == "infra/broken" {
			down = &out.Unavailable[i]
		}
	}
	if down == nil {
		t.Fatalf("ошибка сломанного ребёнка потеряна: %+v", out.Unavailable)
	}
	if !strings.Contains(down.Error, "битый конфиг") {
		t.Fatalf("причина сломанного ребёнка не названа: %q", down.Error)
	}

	// Каталог дерева по-прежнему отдаёт инструменты живого соседа.
	cmds := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 2}))
	for _, cmd := range cmds {
		if cmd.Server == "infra/ok" && cmd.Name == "echo" {
			return
		}
	}
	t.Fatalf("каталог дерева потерял echo живого ребёнка: %+v", cmds)
}

// T1a: причина отказа вложенного набора в _meta.chainError уходит под маску.
func TestListServersChainErrorScrubbed(t *testing.T) {
	const secret = "SUPERSECRET123"
	f := newNestedFixture(t)
	infra := stdio("infra")
	infra.Env = map[string]string{"TOKEN": secret}
	f.raw["infra"] = func(context.Context) (*mcp.ClientSession, error) {
		return nestedSession("mcprig", []nestedToolSpec{
			{name: "list_servers", required: []string{"probe"}, handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return nestedError("probe failed: " + secret), nil
			}},
			{name: "invoke_command"},
		})
	}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{infra}}, f)
	cs := clientFor(t, outer.Server())

	// probe:true делает набор живым: initialize запоминается, и list_servers
	// доходит до пробы состава, которая и падает.
	res := call(t, cs, "list_servers", map[string]any{"filter": "infra", "probe": true})
	if res.IsError {
		t.Fatalf("list_servers: %s", resultText(t, res))
	}
	raw, err := json.Marshal(res.Meta)
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	var meta struct {
		ChainError map[string]string `json:"chainError"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("meta не JSON: %v", err)
	}
	reason, ok := meta.ChainError["infra"]
	if !ok {
		t.Fatalf("нет _meta.chainError для infra: %s", raw)
	}
	if strings.Contains(reason, secret) {
		t.Fatalf("секрет утёк в chainError: %q", reason)
	}
	if !strings.Contains(reason, "***") {
		t.Fatalf("причина не замаскирована: %q", reason)
	}
}

// T1b: ошибка, собранная invoke_many уже после опроса апстримов (ConfigError),
// маскируется пост-циклом, а не callWithRetry.
func TestInvokeManyErrorScrubbed(t *testing.T) {
	const secret = "SUPERSECRET123"
	f := newNestedFixture(t)
	local := stdio("local")
	local.Env = map[string]string{"TOKEN": secret}
	// Отказ локальный: до апстрима дело не доходит, callWithRetry не участвует.
	local.ConfigError = "некорректный конфиг: " + secret
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{local}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []map[string]any{
		{"server": "local", "command_name": "echo"},
	}})
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("секрет утёк в ответ invoke_many: %s", text)
	}
	var answers []nestedManyAnswer
	if err := json.Unmarshal([]byte(text), &answers); err != nil {
		t.Fatalf("invoke_many не JSON: %v", err)
	}
	if len(answers) != 1 || answers[0].OK {
		t.Fatalf("отказ ConfigError не отмечен: %+v", answers)
	}
	if !strings.Contains(answers[0].Error, "некорректный конфиг") {
		t.Fatalf("ошибка не несёт причину ConfigError: %q", answers[0].Error)
	}
	if strings.Contains(answers[0].Error, secret) || !strings.Contains(answers[0].Error, "***") {
		t.Fatalf("ошибка не замаскирована: %q", answers[0].Error)
	}
}

// T2: точное имя сервера выигрывает у пути — вложенный документ той же
// адресации не должен попадать в готовые вызовы поиска.
func TestNestedSearchSkipsShadowedPath(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", desc: "nested echo", required: []string{"text"}}}
	f.tools["infra/lemonade"] = []nestedToolSpec{{name: "echo", desc: "exact echo", required: []string{"msg"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra"), stdio("infra/lemonade")}}, f)
	cs := clientFor(t, outer.Server())

	// "nested echo" сильнее совпадает с описанием теневого документа, поэтому
	// до сторожа именно он выигрывал слияние выдачи — с чужими параметрами.
	checkCall := func(query string) {
		t.Helper()
		res := call(t, cs, "search_tools", map[string]any{"query": query})
		if res.IsError {
			t.Fatalf("search_tools %q: %s", query, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		shadowed := 0
		for _, hit := range out.Results {
			if hit.Server != "infra/lemonade" || hit.CommandName != "echo" {
				continue
			}
			shadowed++
			// Каждый готовый вызов обязан уйти в точный сервер: его схема — msg,
			// у теневого вложенного документа был бы text.
			params, _ := hit.Call["parameters"].(map[string]any)
			args := make(map[string]any, len(params))
			for k, v := range params {
				if s, ok := v.(string); ok && strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
					args[k] = "x"
					continue
				}
				args[k] = v
			}
			inv := call(t, cs, "invoke_command", map[string]any{
				"server": hit.Call["server"], "command_name": hit.Call["command_name"], "parameters": args,
			})
			if inv.IsError {
				t.Fatalf("search %q: готовый вызов не прошёл: %s (call: %+v)", query, resultText(t, inv), hit.Call)
			}
		}
		if shadowed == 0 {
			t.Fatalf("search %q: точный сервер не найден: %+v (unavailable: %+v)", query, out.Results, out.Unavailable)
		}
		if shadowed > 1 {
			t.Fatalf("search %q: тень вложенного пути попала в поиск: %d готовых вызовов", query, shadowed)
		}
	}
	checkCall("echo")
	checkCall("nested echo")

	// Прямой вызов по точному имени идёт в точный сервер.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"msg": "x"},
	})
	if res.IsError {
		t.Fatalf("точный вызов: %s", resultText(t, res))
	}
}

// D1: правило полного пути применяется и в поиске, и на вызове — на первом и
// втором уровне вложенности. Запрещённый инструмент не попадает в готовые
// вызовы, а разрешённый сосед остаётся вызываемым.
func TestNestedSearchHidesPathDenied(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["leaf"] = []nestedToolSpec{
		{name: "big_tool", desc: "Large payload."},
		{name: "echo", desc: "Echo the given text."},
	}
	f.tools["leaf2"] = []nestedToolSpec{
		{name: "slow_tool", desc: "Sleeps before replying."},
		{name: "ping", desc: "Fixture ping."},
	}
	deep := newNestedInner(t, []*config.Server{stdio("leaf2")}, f)
	f.sets["sub"] = deep
	mid := newNestedInner(t, []*config.Server{stdio("leaf"), stdio("sub")}, f)
	f.sets["infra"] = mid
	outer := newNestedOuter(t, &config.Config{
		Servers: []*config.Server{stdio("infra")},
		Permissions: nestedPerms(
			config.Rule{Server: "infra/leaf", Pattern: "big_*", Action: config.PermissionDeny, Message: "no big"},
			config.Rule{Server: "infra/sub/leaf2", Pattern: "slow_*", Action: config.PermissionDeny, Message: "no slow"},
		),
	}, f)
	cs := clientFor(t, outer.Server())

	search := func(q string) []searchHit {
		t.Helper()
		res := call(t, cs, "search_tools", map[string]any{"query": q})
		if res.IsError {
			t.Fatalf("search %q: %s", q, resultText(t, res))
		}
		var out searchOut
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("поиск не JSON: %v", err)
		}
		return out.Results
	}

	for _, q := range []string{"big payload", "slow sleeps"} {
		for _, hit := range search(q) {
			if hit.CommandName == "big_tool" || hit.CommandName == "slow_tool" {
				t.Fatalf("search %q отдал запрещённый %s/%s", q, hit.Server, hit.CommandName)
			}
		}
	}
	for _, c := range []struct{ server, name string }{
		{"infra/leaf", "big_tool"},
		{"infra/sub/leaf2", "slow_tool"},
	} {
		res := call(t, cs, "invoke_command", map[string]any{
			"server": c.server, "command_name": c.name, "parameters": map[string]any{},
		})
		if !res.IsError || !strings.Contains(resultText(t, res), "Blocked by mcprig policy") {
			t.Fatalf("invoke %s/%s: %s", c.server, c.name, resultText(t, res))
		}
	}

	found := false
	for _, hit := range search("echo text") {
		if hit.Server != "infra/leaf" || hit.CommandName != "echo" {
			continue
		}
		found = true
		inv := call(t, cs, "invoke_command", hit.Call)
		if inv.IsError {
			t.Fatalf("готовый вызов %s/%s не прошёл: %s", hit.Server, hit.CommandName, resultText(t, inv))
		}
	}
	if !found {
		t.Fatalf("разрешённый echo пропал из поиска")
	}
}

// D1: сервер с косой чертой в имени — точное имя, а не путь. Поиск находит его
// по описанию, индексирует один раз (теневой путь не дублируется), готовый
// вызов уходит в литерал, а правило на его имя прячет инструмент.
func TestNestedSearchLiteralShadowsPath(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{
		{name: "echo", desc: "nested echo", required: []string{"text"}},
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	f.tools["infra/lemonade"] = []nestedToolSpec{
		{name: "echo", desc: "exact echo", required: []string{"msg"}},
		{name: "secret_tool", desc: "literal secret"},
	}
	exact := stdio("infra/lemonade")
	exact.Description = "literal server whose name contains a slash"
	outer := newNestedOuter(t, &config.Config{
		Servers: []*config.Server{stdio("infra"), exact},
		Permissions: nestedPerms(config.Rule{
			Server: "infra/lemonade", Pattern: "secret_*", Action: config.PermissionDeny, Message: "литерал закрыт",
		}),
	}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "search_tools", map[string]any{"query": "literal slash"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("поиск не JSON: %v", err)
	}
	if len(out.Results) != 1 || out.Results[0].Server != "infra/lemonade" || out.Results[0].CommandName != "echo" {
		t.Fatalf("литерал не найден или теневой путь задвоил выдачу: %+v", out.Results)
	}
	params, _ := out.Results[0].Call["parameters"].(map[string]any)
	if params["msg"] != "<msg>" || params["text"] != nil {
		t.Fatalf("готовый вызов не от литерала: %+v", params)
	}
	inv := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{"msg": "x"},
	})
	if inv.IsError {
		t.Fatalf("литерал не вызывается: %s", resultText(t, inv))
	}

	res = call(t, cs, "search_tools", map[string]any{"query": "literal secret"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	out = searchOut{}
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("поиск не JSON: %v", err)
	}
	for _, hit := range out.Results {
		if hit.CommandName == "secret_tool" {
			t.Fatalf("поиск отдал запрещённый литерал: %+v", hit)
		}
	}
	inv = call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "secret_tool",
	})
	if !inv.IsError || !strings.Contains(resultText(t, inv), "Blocked by mcprig policy") {
		t.Fatalf("invoke secret_tool: %s", resultText(t, inv))
	}
}

// T3: серверный слой прав видит "<ребёнок>/<инструмент>" не только на вызове,
// но и в каталоге, describe и поиске; глобальных правил нет.
func TestNestedPathPermissionsServerLayer(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{
		{name: "echo", desc: "Echo the given text back.", required: []string{"text"}},
		{name: "docs", desc: "Library documentation lookup."},
	}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	infra := stdio("infra")
	infra.Permissions = nestedPerms(config.Rule{Pattern: "lemonade/echo", Action: config.PermissionDeny})
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{infra}}, f)
	cs := clientFor(t, outer.Server())

	hasCmd := func(cmds []nestedCmdRow, server, name string) bool {
		for _, cmd := range cmds {
			if cmd.Server == server && cmd.Name == name {
				return true
			}
		}
		return false
	}

	cmds := nestedCmdsOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 2}))
	if hasCmd(cmds, "infra/lemonade", "echo") {
		t.Fatalf("каталог дерева отдал запрещённый echo: %+v", cmds)
	}
	if !hasCmd(cmds, "infra/lemonade", "docs") {
		t.Fatalf("каталог дерева потерял соседний docs: %+v", cmds)
	}

	names := nestedNamesOf(t, call(t, cs, "list_commands", map[string]any{"server": "infra/lemonade", "detail": "names"}))
	if strings.Join(names, ",") != "docs" {
		t.Fatalf("каталог ребёнка: %v", names)
	}

	res := call(t, cs, "describe_commands", map[string]any{
		"server": "infra/lemonade", "command_names": []string{"echo", "docs"},
	})
	if res.IsError {
		t.Fatalf("describe по пути: %s", resultText(t, res))
	}
	var described struct {
		Commands []struct {
			Server string `json:"server"`
			Name   string `json:"name"`
		} `json:"commands"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &described); err != nil {
		t.Fatalf("describe не JSON: %v", err)
	}
	if len(described.Commands) != 1 || described.Commands[0].Name != "docs" || len(described.Missing) != 1 || described.Missing[0] != "echo" {
		t.Fatalf("describe не применил серверное правило: %+v", described)
	}

	res = call(t, cs, "search_tools", map[string]any{"query": "echo", "server": "infra"})
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	var out searchOut
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("поиск не JSON: %v", err)
	}
	for _, hit := range out.Results {
		if hit.Server == "infra/lemonade" && hit.CommandName == "echo" {
			t.Fatalf("поиск отдал запрещённый echo: %+v", hit)
		}
	}
}

// Пустой сегмент пути отвергается, а не уводит вызов в чужое имя.
func TestNestedPathEmptySegment(t *testing.T) {
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	for _, name := range []string{"infra/lemonade/", "infra//lemonade"} {
		res := call(t, cs, "list_commands", map[string]any{"server": name})
		if !res.IsError || !strings.Contains(resultText(t, res), "пустой сегмент") {
			t.Fatalf("путь %q не отвергнут пустым сегментом: %s", name, resultText(t, res))
		}
	}
}

// D12: ошибка GET /tool-out уходит клиенту текстом и не называет токен
// выгрузки — ни целиком, ни строкой ?t=.
func TestFetchNestedDumpRedactsToken(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		// Соединение рвётся без ответа: client.Do возвращает url.Error с полным
		// адресом запроса, включая ?t=.
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer ts.Close()

	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	_, err := (&Manager{}).fetchNestedDump(context.Background(), e, name, token)
	if err == nil {
		t.Fatal("ожидалась ошибка GET /tool-out")
	}
	msg := err.Error()
	if !strings.Contains(msg, "запрос выгрузки внутреннего набора") {
		t.Fatalf("ошибка не нейтральна: %q", msg)
	}
	for _, leak := range []string{token, "?t=", ts.URL, "127.0.0.1", "/tool-out", name} {
		if strings.Contains(msg, leak) {
			t.Fatalf("ошибка раскрывает %q: %q", leak, msg)
		}
	}
}

// N4: маркер внутреннего набора теперь несёт id набора в пути. Внешний
// уровень обязан принимать и новый /tool-out/<set>/<dump>, и прежний
// /tool-out/<dump>, брать имя выгрузки последним сегментом и по-прежнему
// ходить по адресу из конфига, а не по хосту маркера.
func TestReadNestedDumpAcceptsSetScopedPath(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool-out/"+name {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("full answer"))
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})

	for _, ref := range []string{
		"/tool-out/" + name + "?t=" + token,
		"/tool-out/main/" + name + "?t=" + token,
		"https://198.51.100.7/tool-out/main/" + name + "?t=" + token,
	} {
		got, err := (&Manager{}).readNestedDump(context.Background(), e, ref)
		if err != nil {
			t.Fatalf("%q: %v", ref, err)
		}
		if got != "full answer" {
			t.Fatalf("%q: тело %q", ref, got)
		}
	}

	// Имя — последний сегмент и обязано быть 16 hex: мусор на месте имени не
	// уводит чтение за /tool-out.
	if _, err := (&Manager{}).readNestedDump(context.Background(), e, "/tool-out/main/not-a-dump?t="+token); err == nil {
		t.Fatal("негодное имя выгрузки принято")
	}
}

// D12 (редирект): url.Error называет адрес последнего хопа, а не target,
// поэтому токен из Location (same-host, иначе SameHostRedirect отрежет) обязан
// гаситься и в тексте финальной ошибки.
func TestFetchNestedDumpRedactsTokenOnRedirect(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tool-out/"+name {
			http.Redirect(w, r, "http://"+r.Host+"/next?t="+token, http.StatusFound)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		// Финальный хоп рвёт соединение без ответа: url.Error несёт Location.
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer ts.Close()

	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	_, err := (&Manager{}).fetchNestedDump(context.Background(), e, name, token)
	if err == nil {
		t.Fatal("ожидалась ошибка GET /tool-out")
	}
	msg := err.Error()
	if !strings.Contains(msg, "запрос выгрузки внутреннего набора") {
		t.Fatalf("ошибка не нейтральна: %q", msg)
	}
	for _, leak := range []string{token, "?t=", ts.URL, "127.0.0.1", "/tool-out", "/next", name} {
		if strings.Contains(msg, leak) {
			t.Fatalf("ошибка раскрывает %q: %q", leak, msg)
		}
	}
}

// Заголовки сервера в fetchNestedDump уходят только на исходный запрос: при
// same-host редиректе секретный заголовок не повторяется на новом пути.
func TestFetchNestedDumpDoesNotReplayHeadersOnRedirect(t *testing.T) {
	const name = "0123456789abcdef"
	const headerKey = "X-Api-Key"
	const headerVal = "nested-dump-secret-header"
	var mu sync.Mutex
	var firstHop, redirectedHop string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tool-out/"+name {
			mu.Lock()
			firstHop = r.Header.Get(headerKey)
			mu.Unlock()
			http.Redirect(w, r, "http://"+r.Host+"/next", http.StatusFound)
			return
		}
		if r.URL.Path == "/next" {
			mu.Lock()
			redirectedHop = r.Header.Get(headerKey)
			mu.Unlock()
			_, _ = w.Write([]byte("full answer"))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	e := newEntry(&config.Server{
		Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true,
		Headers: map[string]string{headerKey: headerVal},
	})
	got, err := (&Manager{}).fetchNestedDump(context.Background(), e, name, "tok")
	if err != nil {
		t.Fatalf("fetchNestedDump: %v", err)
	}
	if got != "full answer" {
		t.Fatalf("тело %q", got)
	}
	mu.Lock()
	first, second := firstHop, redirectedHop
	mu.Unlock()
	if first != headerVal {
		t.Fatalf("исходный hop без заголовка сервера: %q", first)
	}
	if second != "" {
		t.Fatalf("заголовок сервера повторён на редиректе: %q", second)
	}
}
