package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// fanTracker records how many downstream calls one server handled at once.
type fanTracker struct {
	mu     sync.Mutex
	active map[string]int
	max    map[string]int
}

func newFanTracker() *fanTracker {
	return &fanTracker{active: map[string]int{}, max: map[string]int{}}
}

func (f *fanTracker) enter(name string) func() {
	f.mu.Lock()
	f.active[name]++
	if f.active[name] > f.max[name] {
		f.max[name] = f.active[name]
	}
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.active[name]--
		f.mu.Unlock()
	}
}

func (f *fanTracker) peak(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.max[name]
}

// fanDownstream is a downstream with echo (optional delay), boom and big.
func fanDownstream(name string, f *fanTracker) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: name, Version: "test"}, nil)
	s.AddTool(&mcp.Tool{Name: "echo", InputSchema: objectSchema(map[string]any{
		"text": map[string]any{"type": "string"},
		"ms":   map[string]any{"type": "integer"},
	})}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			Text string `json:"text"`
			MS   int    `json:"ms"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		done := f.enter(name)
		defer done()
		if in.MS > 0 {
			time.Sleep(time.Duration(in.MS) * time.Millisecond)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name + ":" + in.Text}}}, nil
	})
	s.AddTool(&mcp.Tool{Name: "empty", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: ""}}}, nil
		})
	s.AddTool(&mcp.Tool{Name: "boom", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "апстрим упал"}}}, nil
		})
	s.AddTool(&mcp.Tool{Name: "big", InputSchema: objectSchema(map[string]any{
		"n": map[string]any{"type": "integer"},
	})}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", in.N)}}}, nil
	})
	s.AddTool(&mcp.Tool{Name: "structured", InputSchema: objectSchema(map[string]any{
		"n": map[string]any{"type": "integer"},
	})}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		items := make([]any, in.N)
		for i := range items {
			items[i] = strings.Repeat("z", 100)
		}
		return &mcp.CallToolResult{StructuredContent: map[string]any{
			"data": map[string]any{"list": items}, "message": "ok",
		}}, nil
	})
	s.AddTool(&mcp.Tool{Name: "flat", InputSchema: objectSchema(map[string]any{
		"n": map[string]any{"type": "integer"},
	})}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		return &mcp.CallToolResult{StructuredContent: map[string]any{"blob": strings.Repeat("z", in.N)}}, nil
	})
	s.AddTool(&mcp.Tool{Name: "image", InputSchema: objectSchema(map[string]any{
		"n": map[string]any{"type": "integer"},
	})}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &in)
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{MIMEType: "image/png", Data: []byte(strings.Repeat("q", in.N))},
		}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
}

func fanManager(t *testing.T, f *fanTracker, cfg *config.Config, names ...string) *Manager {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{}
	}
	for _, name := range names {
		cfg.Servers = append(cfg.Servers, stdio(name))
	}
	m := New(cfg, "test", nil)
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return fanDownstream(srv.Name, f)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func echoCall(server, text string, ms int) map[string]any {
	return map[string]any{
		"server": server, "command_name": "echo",
		"parameters": map[string]any{"text": text, "ms": ms},
	}
}

func manyAnswers(t *testing.T, res *mcp.CallToolResult) []manyAnswer {
	t.Helper()
	var out []manyAnswer
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("invoke_many output: %v", err)
	}
	return out
}

// Answers keep the order of calls even when completion order differs.
func TestInvokeManyKeepsInputOrder(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		echoCall("a", "first", 200),
		echoCall("a", "second", 10),
		echoCall("a", "third", 100),
	}})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	want := []string{"a:first", "a:second", "a:third"}
	if len(out) != len(want) {
		t.Fatalf("ответов %d, want %d", len(out), len(want))
	}
	for i, text := range want {
		if !out[i].OK {
			t.Fatalf("calls[%d] не ok: %+v", i, out[i])
		}
		if got, _ := out[i].Result.(string); got != text {
			t.Fatalf("calls[%d] = %q, want %q", i, got, text)
		}
	}
	// All three ran at once: the per-server cap is 4, so the order above is
	// not an artifact of serialization.
	// На загруженной машине горутина с задержкой 10 мс успевает завершиться до
	// старта соседней, и пик ровно 3 недостижим; важно, что вызовы шли не по
	// очереди — два и больше одновременно.
	if peak := f.peak("a"); peak < 2 {
		t.Fatalf("параллельных вызовов %d, want ≥ 2", peak)
	}
}

// One failed call keeps its slot and does not hide the others.
func TestInvokeManyIsolatesFailure(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a", "b", "c")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		echoCall("a", "ok", 0),
		map[string]any{"server": "b", "command_name": "boom", "parameters": map[string]any{}},
		map[string]any{"server": "missing", "command_name": "echo", "parameters": map[string]any{}},
		echoCall("c", "ok", 0),
	}})
	if res.IsError {
		t.Fatalf("ошибка одного вызова уронила весь веер: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if !out[0].OK || !out[3].OK {
		t.Fatalf("успешные вызовы потерялись: %+v", out)
	}
	if out[1].OK || !strings.Contains(out[1].Error, "апстрим упал") {
		t.Fatalf("calls[1] = %+v", out[1])
	}
	if out[2].OK || !strings.Contains(out[2].Error, "неизвестный сервер") {
		t.Fatalf("calls[2] = %+v", out[2])
	}
}

func TestInvokeManyRejectsMoreThanEight(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	calls := make([]any, 9)
	for i := range calls {
		calls[i] = echoCall("a", "x", 0)
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": calls})
	if !res.IsError {
		t.Fatal("девять вызовов должны быть отвергнуты")
	}
	if text := resultText(t, res); !strings.Contains(text, "не больше 8") {
		t.Fatalf("ошибка не называет предел: %q", text)
	}
}

// The same truncateResult/maxBytes cap applies to every fan-out answer.
func TestInvokeManyTruncatesResults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	f := newFanTracker()
	m := fanManager(t, f, nil, "big")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{
		"calls": []any{map[string]any{
			"server": "big", "command_name": "big", "parameters": map[string]any{"n": 50000},
		}},
		"maxBytes": 1000,
	})
	out := manyAnswers(t, res)
	if !out[0].OK {
		t.Fatalf("вызов не ok: %+v", out[0])
	}
	text, _ := out[0].Result.(string)
	if len(text) > 1000 {
		t.Fatalf("сырой срез %d байт при maxBytes 1000", len(text))
	}
	if !strings.Contains(text, "[обрезано: ") || !strings.Contains(text, " из 50000 байт, полный ответ — ") {
		t.Fatalf("нет маркера усечения: %q", text[:120])
	}
	if !strings.HasSuffix(text, "]") {
		t.Fatalf("маркер не закрыт")
	}
}

// One downstream never sees more than four simultaneous calls in a fan-out.
func TestInvokeManyCapsCallsPerServer(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "same")
	cs := clientFor(t, m.Server())

	calls := make([]any, 6)
	for i := range calls {
		calls[i] = echoCall("same", "x", 40)
	}
	out := manyAnswers(t, call(t, cs, "invoke_many", map[string]any{"calls": calls}))
	for i, ans := range out {
		if !ans.OK {
			t.Fatalf("calls[%d] не ok: %+v", i, ans)
		}
	}
	if peak := f.peak("same"); peak != maxPerServer {
		t.Fatalf("одновременных вызовов к серверу %d, want %d", peak, maxPerServer)
	}
}

// The per-server cap is set-wide: two requests in flight at once share it,
// otherwise the downstream sees twice the limit it can take.
func TestInvokeManyCapsCallsPerServerAcrossRequests(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "same")
	cs := clientFor(t, m.Server())

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			calls := make([]any, maxPerServer)
			for i := range calls {
				calls[i] = echoCall("same", "x", 60)
			}
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "invoke_many", Arguments: map[string]any{"calls": calls},
			})
			if err != nil || res.IsError {
				t.Errorf("invoke_many: %v %v", err, res)
			}
		}()
	}
	wg.Wait()
	if peak := f.peak("same"); peak > maxPerServer {
		t.Fatalf("два запроса вместе дали %d одновременных вызовов, предел %d", peak, maxPerServer)
	}
}

// A made-up server name must not leave a slot channel behind: the map is keyed
// by the server entry, so it stays bounded by the set.
func TestInvokeManyUnknownServerKeepsSlotsBounded(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "same")
	cs := clientFor(t, m.Server())

	calls := make([]any, 5)
	for i := range calls {
		calls[i] = echoCall(fmt.Sprintf("ghost-%d", i), "x", 0)
	}
	out := manyAnswers(t, call(t, cs, "invoke_many", map[string]any{"calls": calls}))
	for i, ans := range out {
		if ans.OK || !strings.Contains(ans.Error, "неизвестный сервер") {
			t.Fatalf("calls[%d] должен быть ошибкой неизвестного сервера: %+v", i, ans)
		}
	}
	m.slots.mu.Lock()
	n := len(m.slots.byKey)
	m.slots.mu.Unlock()
	if n != 0 {
		t.Fatalf("slots завёл %d канал(ов) на выдуманные имена", n)
	}
}

// Упало всё — ответ ошибка, как у одиночного invoke_command: успех с
// ошибками внутри клиент принимает за выполненную работу.
func TestInvokeManyAllFailedIsError(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	boom := map[string]any{"server": "a", "command_name": "boom", "parameters": map[string]any{}}
	all := call(t, cs, "invoke_many", map[string]any{"calls": []any{boom, boom}})
	if !all.IsError {
		t.Fatalf("полный отказ выдан за успех: %s", resultText(t, all))
	}
	out := manyAnswers(t, all)
	if len(out) != 2 || out[0].OK || out[1].OK {
		t.Fatalf("ответы: %+v", out)
	}

	part := call(t, cs, "invoke_many", map[string]any{"calls": []any{boom, echoCall("a", "ok", 0)}})
	if part.IsError {
		t.Fatalf("частичный отказ выдан за ошибку: %s", resultText(t, part))
	}
}

// requestTimeout bounds the whole fan-out, not each call.
func TestInvokeManyTimeoutBoundsWholeBatch(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 40}, "a")
	cs := clientFor(t, m.Server())

	start := time.Now()
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		echoCall("a", "slow", 500),
		echoCall("a", "fast", 0),
	}})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("веер держался %s при requestTimeout 40 мс", elapsed)
	}
	out := manyAnswers(t, res)
	for i, ans := range out {
		if ans.OK {
			continue
		}
		if !strings.Contains(ans.Error, "таймаут вызова 40 мс") {
			t.Fatalf("calls[%d]: ошибка не называет таймаут: %q", i, ans.Error)
		}
	}
}

// requestTimeout 0 — общего дедлайна у веера нет: вызов без своего timeoutMs
// не срезается пределом соседа и работает дольше него.
func TestInvokeManyWithoutRequestTimeoutKeepsNeighbourOut(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 0}, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{
			"server": "a", "command_name": "echo", "timeoutMs": 1000,
			"parameters": map[string]any{"text": "capped", "ms": 2000},
		},
		echoCall("a", "free", 1500),
	}})
	out := manyAnswers(t, res)
	if len(out) != 2 {
		t.Fatalf("ответов %d, want 2", len(out))
	}
	if out[0].OK || !strings.Contains(out[0].Error, "таймаут вызова 1000 мс") {
		t.Fatalf("вызов со своим timeoutMs не назвал свой предел: %+v", out[0])
	}
	if out[0].TimeoutMS != 1000 {
		t.Fatalf("timeout_ms = %d, want 1000", out[0].TimeoutMS)
	}
	if !out[1].OK || out[1].MS <= 1000 {
		t.Fatalf("вызов без timeoutMs срезан пределом соседа: %+v", out[1])
	}
	if out[1].TimeoutMS != 0 {
		t.Fatalf("у вызова без предела указан timeout_ms=%d", out[1].TimeoutMS)
	}
	if res.IsError {
		t.Fatalf("частичный отказ выдан за ошибку: %s", resultText(t, res))
	}
}

// Ожидание слота — не таймаут вызова: вызов не уходил, и отказ говорит об
// очереди, её лимите и времени ожидания.
func TestInvokeManySlotWaitIsNotCallTimeout(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 40}, "a")
	// Слоты сервера заняты: вызов встанет в очередь и вниз не уйдёт.
	slot := m.slots.get("a")
	for range cap(slot) {
		slot <- struct{}{}
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{echoCall("a", "late", 0)}})
	out := manyAnswers(t, res)
	if len(out) != 1 || out[0].OK {
		t.Fatalf("вызов без слота не отбит: %+v", out)
	}
	want := fmt.Sprintf("нет свободного слота у сервера a (лимит %d)", cap(slot))
	if !strings.Contains(out[0].Error, want) || !strings.Contains(out[0].Error, "вызов не отправлен") {
		t.Fatalf("отказ не про очередь: %q", out[0].Error)
	}
	if !strings.Contains(out[0].Error, "ждали ") {
		t.Fatalf("отказ не говорит, сколько ждали: %q", out[0].Error)
	}
	if strings.Contains(out[0].Error, "таймаут вызова") {
		t.Fatalf("ожидание очереди выдано за таймаут вызова: %q", out[0].Error)
	}
	if peak := f.peak("a"); peak != 0 {
		t.Fatalf("вызов без слота дошёл до сервера: %d", peak)
	}
}

type asyncCallResult struct {
	res *mcp.CallToolResult
	err error
}

// callAsync не вызывает t.Fatal из горутины: вызывающий сам проверяет ошибку
// и ограничивает ожидание таймаутом, чтобы регрессия не вешала весь пакет.
func callAsync(cs *mcp.ClientSession, name string, args map[string]any) <-chan asyncCallResult {
	ch := make(chan asyncCallResult, 1)
	go func() {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		ch <- asyncCallResult{res: res, err: err}
	}()
	return ch
}

// fillSlots занимает все слоты сервера и освобождает их в Cleanup: упавший
// тест не оставит висящий вызов на занятом слоте до конца пакета.
func fillSlots(t *testing.T, m *Manager, name string) {
	t.Helper()
	slot := m.slots.get(name)
	for range cap(slot) {
		slot <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(slot) {
			select {
			case <-slot:
			default:
				return
			}
		}
	})
}

// timeoutMs ограничивает и ожидание слота: при requestTimeout 0 внешний ctx
// дедлайна не имеет, и очередь обязана оборваться по собственному сроку вызова.
func TestInvokeManyTimeoutBoundsSlotWait(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 0}, "a")
	cs := clientFor(t, m.Server())
	fillSlots(t, m, "a")

	c := echoCall("a", "queued", 0)
	c["timeoutMs"] = 1000
	start := time.Now()
	select {
	case got := <-callAsync(cs, "invoke_many", map[string]any{"calls": []any{c}}):
		if got.err != nil {
			t.Fatalf("invoke_many: %v", got.err)
		}
		if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
			t.Fatalf("ожидание слота заняло %s при timeoutMs 1000", elapsed)
		}
		out := manyAnswers(t, got.res)
		if len(out) != 1 || out[0].OK {
			t.Fatalf("вызов без слота не отбит: %+v", out)
		}
		if !strings.Contains(out[0].Error, "нет свободного слота у сервера a") ||
			!strings.Contains(out[0].Error, "вызов не отправлен") ||
			!strings.Contains(out[0].Error, context.DeadlineExceeded.Error()) {
			t.Fatalf("ожидание слота не оборвалось по timeoutMs: %q", out[0].Error)
		}
		if out[0].TimeoutMS != 1000 {
			t.Fatalf("timeout_ms = %d, want 1000", out[0].TimeoutMS)
		}
		if peak := f.peak("a"); peak != 0 {
			t.Fatalf("вызов без слота дошёл до сервера: %d", peak)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("вызов с timeoutMs 1000 мс ждал занятый слот дольше 3 с")
	}
}

// Без requestTimeout и timeoutMs сам вызов предела не имеет, но очередь за
// слотом всё равно конечна (slotWaitTimeout).
func TestInvokeManyUnboundedCallSlotWaitHasDefaultBound(t *testing.T) {
	orig := slotWaitTimeout
	slotWaitTimeout = 60 * time.Millisecond
	t.Cleanup(func() { slotWaitTimeout = orig })

	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 0}, "a")
	cs := clientFor(t, m.Server())
	fillSlots(t, m, "a")

	select {
	case got := <-callAsync(cs, "invoke_many", map[string]any{"calls": []any{echoCall("a", "queued", 0)}}):
		if got.err != nil {
			t.Fatalf("invoke_many: %v", got.err)
		}
		out := manyAnswers(t, got.res)
		if len(out) != 1 || out[0].OK {
			t.Fatalf("вызов без слота не отбит: %+v", out)
		}
		if !strings.Contains(out[0].Error, "нет свободного слота у сервера a") ||
			!strings.Contains(out[0].Error, "вызов не отправлен") ||
			!strings.Contains(out[0].Error, context.DeadlineExceeded.Error()) {
			t.Fatalf("ожидание слота не ограничено: %q", out[0].Error)
		}
		if out[0].TimeoutMS != 0 {
			t.Fatalf("у вызова без предела указан timeout_ms=%d", out[0].TimeoutMS)
		}
		if peak := f.peak("a"); peak != 0 {
			t.Fatalf("вызов без слота дошёл до сервера: %d", peak)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("invoke_many без пределов ждал занятый слот дольше 3 с")
	}
}

// invoke_command с requestTimeout 0 и без timeoutMs получает тот же предел
// очереди, что и invoke_many.
func TestInvokeCommandUnboundedSlotWaitHasDefaultBound(t *testing.T) {
	orig := slotWaitTimeout
	slotWaitTimeout = 60 * time.Millisecond
	t.Cleanup(func() { slotWaitTimeout = orig })

	f := newFanTracker()
	m := fanManager(t, f, &config.Config{RequestTimeout: 0}, "a")
	cs := clientFor(t, m.Server())
	fillSlots(t, m, "a")

	select {
	case got := <-callAsync(cs, "invoke_command", echoCall("a", "queued", 0)):
		if got.err != nil {
			t.Fatalf("invoke_command: %v", got.err)
		}
		if !got.res.IsError {
			t.Fatalf("вызов без слота выдан за успех: %s", resultText(t, got.res))
		}
		if text := resultText(t, got.res); !strings.Contains(text, "нет свободного слота") ||
			!strings.Contains(text, context.DeadlineExceeded.Error()) {
			t.Fatalf("очередь invoke_command не ограничена: %q", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("invoke_command без пределов ждал занятый слот дольше 3 с")
	}
}

// Неизвестное имя в пачке отвергается по кэшу, как в invoke_command: в апстрим
// уходит только известный вызов, тексты обоих вызовов свои.
func TestInvokeManyChecksCache(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	if err := m.storeTools(context.Background(), m.find("alpha"), []*mcp.Tool{{Name: "echo"}}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		echoCall("alpha", "ok", 0),
		map[string]any{"server": "alpha", "command_name": "nope", "parameters": map[string]any{}},
	}})
	if res.IsError {
		t.Fatalf("веер упал: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if !out[0].OK {
		t.Fatalf("известный вызов не ok: %+v", out[0])
	}
	if got, _ := out[0].Result.(string); !strings.Contains(got, "echo:") || !strings.Contains(got, `"ok"`) {
		t.Fatalf("ответ не от апстрима: %q", got)
	}
	if out[1].OK || out[1].Error != `неизвестный инструмент "nope" у сервера "alpha"` {
		t.Fatalf("calls[1] = %+v", out[1])
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("соединений %d, ожидалось 1", got)
	}
}

// Bad input fails the whole request; nothing runs.
func TestInvokeManyRejectsBadInput(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"empty", map[string]any{"calls": []any{}}, "хотя бы один"},
		{"extra key", map[string]any{"calls": []any{map[string]any{
			"server": "a", "command_name": "echo", "bogus": 1,
		}}}, "calls[0]: лишние ключи: bogus"},
		{"no command", map[string]any{"calls": []any{map[string]any{
			"server": "a",
		}}}, "calls[0]: укажите command_name (или command)"},
		{"command conflicts with command_name", map[string]any{"calls": []any{map[string]any{
			"server": "a", "command_name": "echo", "command": "boom",
		}}}, "calls[0]: command и command_name должны совпадать"},
		{"type error", map[string]any{"calls": []any{map[string]any{
			"server": "a", "command": 5,
		}}}, "calls[0]: ключ command: ожидался тип «строка», получен тип «число»"},
		{"bad parameters", map[string]any{"calls": []any{map[string]any{
			"server": "a", "command_name": "echo", "parameters": "abc",
		}}}, "parameters: ожидался объект"},
		{"negative maxBytes", map[string]any{
			"calls": []any{echoCall("a", "x", 0)}, "maxBytes": -5,
		}, "maxBytes: не может быть отрицательным"},
	}
	for _, tc := range cases {
		res := call(t, cs, "invoke_many", tc.args)
		if !res.IsError {
			t.Fatalf("%s: ожидалась ошибка", tc.name)
		}
		if text := resultText(t, res); !strings.Contains(text, tc.want) {
			t.Fatalf("%s: %q не содержит %q", tc.name, text, tc.want)
		}
	}
	if peak := f.peak("a"); peak != 0 {
		t.Fatalf("невалидный вход что-то выполнил: %d вызовов", peak)
	}
}

// list_commands называет поле command; invoke_many принимает его синонимом.
func TestInvokeManyCommandAlias(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "a", "command": "echo", "parameters": map[string]any{"text": "one"}},
		map[string]any{"server": "a", "command": "echo", "parameters": map[string]any{"text": "two"}},
	}})
	if res.IsError {
		t.Fatalf("command должен приниматься как синоним command_name: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "a:one") || !strings.Contains(text, "a:two") {
		t.Fatalf("ответ не тот: %q", text)
	}
	if peak := f.peak("a"); peak == 0 {
		t.Fatal("принятый вызов не дошёл до сервера")
	}
}

// parameters:"" — документированный синоним {}: не отказ, а вызов без аргументов.
func TestEmptyStringParameters(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "a"})

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "a", "command_name": "echo", "parameters": "",
	})
	if res.IsError {
		t.Fatalf("invoke_command с parameters \"\": %s", resultText(t, res))
	}

	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "a", "command_name": "echo", "parameters": ""},
	}})
	if res.IsError {
		t.Fatalf("invoke_many с parameters \"\": %s", resultText(t, res))
	}
	if out := manyAnswers(t, res); len(out) != 1 || !out[0].OK {
		t.Fatalf("invoke_many: %+v", out)
	}
}

// Отказ политики в веере несёт тот же маркер и Meta, что одиночный вызов:
// хук-клиент ищет их в result, а не в строке error.
func TestInvokeManyDenyKeepsPolicyShape(t *testing.T) {
	f := newFanTracker()
	cfg := &config.Config{Permissions: &config.Permissions{Rules: []config.Rule{
		{Pattern: "boom", Action: config.PermissionDeny, Message: "только чтение"},
	}}}
	m := fanManager(t, f, cfg, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "a", "command_name": "boom", "parameters": map[string]any{}},
		echoCall("a", "ok", 0),
	}})
	if res.IsError {
		t.Fatalf("веер упал: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if out[0].OK || !strings.Contains(out[0].Error, "🚫 Blocked by mcprig policy: только чтение") {
		t.Fatalf("calls[0] = %+v", out[0])
	}
	shape, ok := out[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("calls[0].result не объект: %#v", out[0].Result)
	}
	if meta, _ := shape["_meta"].(map[string]any); meta["lazyMcpPolicy"] != "blocked" {
		t.Fatalf("result._meta.lazyMcpPolicy: %#v", shape["_meta"])
	}
	var texts []string
	content, _ := shape["content"].([]any)
	for _, item := range content {
		if part, ok := item.(map[string]any); ok {
			if text, ok := part["text"].(string); ok {
				texts = append(texts, text)
			}
		}
	}
	if !strings.Contains(strings.Join(texts, "\n"), "🚫 Blocked by mcprig policy: только чтение") {
		t.Fatalf("в result.content нет маркера: %q", texts)
	}
	if !out[1].OK {
		t.Fatalf("соседний вызов не ok: %+v", out[1])
	}
	if peak := f.peak("a"); peak != 1 {
		t.Fatalf("отказ дошёл до сервера: %d вызовов", peak)
	}
}

// Неполный вызов падает сам и не мешает соседям: у одного ok:false с именем
// пропущенного поля, остальные доходят до апстрима.
func TestInvokeManyIsolatesIncompleteArgs(t *testing.T) {
	var calls int32
	strict := strictUpstream(&calls)
	m := fanManager(t, newFanTracker(), nil, "strict-srv", "neighbour")
	base := m.dial
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if srv.Name == "strict-srv" {
			return strict(ctx)
		}
		return base(ctx, srv)
	}
	cs := clientFor(t, m.Server())
	// Каталог нужен до проверки: без него у прокси нет схемы инструмента.
	call(t, cs, "list_commands", map[string]any{"server": "strict-srv"})

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "strict-srv", "command_name": "strict",
			"parameters": map[string]any{"query": "mcp"}},
		echoCall("neighbour", "ok", 0),
	}})
	if res.IsError {
		t.Fatalf("ошибка одного вызова уронила весь веер: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if len(out) != 2 {
		t.Fatalf("ответов %d, want 2", len(out))
	}
	if out[0].OK || !strings.Contains(out[0].Error, "libraryName") {
		t.Fatalf("calls[0] = %+v", out[0])
	}
	if !out[1].OK || out[1].Result != "neighbour:ok" {
		t.Fatalf("calls[1] = %+v", out[1])
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("неполный вызов дошёл до апстрима: %d", n)
	}

	full := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "strict-srv", "command_name": "strict",
			"parameters": map[string]any{"query": "mcp", "libraryName": "mcprig"}},
	}})
	fullOut := manyAnswers(t, full)
	if len(fullOut) != 1 || !fullOut[0].OK {
		t.Fatalf("полный вызов должен пройти: %+v", fullOut)
	}
}

// Потолок веера — maxAllowedBytes, как у одиночного вызова: восемь ответов,
// каждый под своим maxBytes, вместе не отдают больше 1 МиБ. Ответ веера
// остаётся валидным JSON-массивом: слишком длинные result элементов уходят в
// выгрузку и заменяются маркером со ссылкой на неё, статусы элементов целы.
func TestInvokeManyCapsWholeAnswer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	f := newFanTracker()
	m := fanManager(t, f, nil, "big")
	cs := clientFor(t, m.Server())

	calls := make([]any, maxFanOut)
	for i := range calls {
		calls[i] = map[string]any{
			"server": "big", "command_name": "big",
			"parameters": map[string]any{"n": 150000},
		}
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": calls, "maxBytes": 200000})
	text := resultText(t, res)
	if len(text) > maxAllowedBytes {
		t.Fatalf("ответ веера %d байт больше потолка %d", len(text), maxAllowedBytes)
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("ответ веера не валидный JSON: %.120q", text)
	}
	var out []manyAnswer
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("ответ веера не JSON-массив: %v", err)
	}
	if len(out) != maxFanOut {
		t.Fatalf("записей %d, ожидалось %d", len(out), maxFanOut)
	}
	spilled := 0
	for i, ans := range out {
		if !ans.OK || ans.Server != "big" || ans.CommandName != "big" || ans.MS < 0 {
			t.Fatalf("calls[%d] потерял статус: %+v", i, ans)
		}
		s, ok := ans.Result.(string)
		if !ok {
			t.Fatalf("calls[%d].result = %T", i, ans.Result)
		}
		if strings.Contains(s, "[обрезано: ") {
			spilled++
			data, err := os.ReadFile(dumpPath(t, s))
			if err != nil {
				t.Fatalf("дамп calls[%d]: %v", i, err)
			}
			if len(data) != 150000 || strings.Trim(string(data), "x") != "" {
				t.Fatalf("дамп calls[%d]: %d байт, ожидалось 150000", i, len(data))
			}
			continue
		}
		if len(s) != 150000 || strings.Trim(s, "x") != "" {
			t.Fatalf("calls[%d] сохранил неполный result: %d байт", i, len(s))
		}
	}
	if spilled == 0 {
		t.Fatal("над-потолочный веер не выгрузил ни одного result")
	}

	// Маленький веер не меняется: без усечения и без нового дампа.
	small := resultText(t, call(t, cs, "invoke_many", map[string]any{
		"calls": []any{echoCall("big", "a", 0), echoCall("big", "b", 0)},
	}))
	if strings.Contains(small, "[обрезано: ") || strings.Contains(small, "_mcprig_truncated") {
		t.Fatalf("маленький веер усечён: %s", small)
	}
}

// Полностью упавший веер остаётся ошибкой и после сокращения: IsError не
// теряется, ответ — валидный JSON-массив с ошибками элементов (длинные error
// уходят в выгрузку и заменяются маркером со ссылкой).
func TestInvokeManyAllFailedOversizeKeepsIsError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	cs := clientFor(t, m.Server())

	calls := make([]any, maxFanOut)
	for i := range calls {
		// Длинный лишний ключ в parameters попадает в текст preflight-ошибки и
		// раздувает веер за потолок; один лишний ключ без ошибки типа проходит
		// (см. TestPreflightExtraKeyAlonePasses), поэтому ms намеренно не число.
		// Длинный server guard длины режет сразу, без эха в ответе.
		calls[i] = map[string]any{
			"server":       "a",
			"command_name": "echo",
			"parameters": map[string]any{
				"ms":                        "not-an-integer",
				strings.Repeat("x", 200000): "y",
			},
		}
	}
	res := call(t, cs, "invoke_many", map[string]any{"calls": calls})
	if !res.IsError {
		t.Fatalf("полный отказ выдан за успех: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if len(text) > maxAllowedBytes {
		t.Fatalf("ответ %d байт больше потолка", len(text))
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("ответ веера не валидный JSON: %.120q", text)
	}
	var out []manyAnswer
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("ответ веера не JSON-массив: %v", err)
	}
	if len(out) != maxFanOut {
		t.Fatalf("записей %d, ожидалось %d", len(out), maxFanOut)
	}
	spilled := 0
	for i, ans := range out {
		if ans.OK || ans.Server != "a" || ans.CommandName != "echo" || ans.MS < 0 {
			t.Fatalf("calls[%d] потерял статус отказа: %+v", i, ans)
		}
		if ans.Error == "" {
			t.Fatalf("calls[%d] потерял error", i)
		}
		if strings.Contains(ans.Error, "[обрезано: ") {
			spilled++
			data, err := os.ReadFile(dumpPath(t, ans.Error))
			if err != nil {
				t.Fatalf("дамп ошибки calls[%d]: %v", i, err)
			}
			if len(data) <= 200000 || !strings.Contains(string(data), strings.Repeat("x", 1000)) {
				t.Fatalf("дамп ошибки calls[%d] = %d байт, не полный", i, len(data))
			}
			continue
		}
		if len(ans.Error) <= 200000 {
			t.Fatalf("calls[%d] error не полная и не сокращена: %d байт", i, len(ans.Error))
		}
	}
	if spilled == 0 {
		t.Fatal("над-потолочный отказ не сократил ни одной ошибки")
	}
}

// Пустой текстовый ответ остаётся полем result: клиент обязан отличать
// «инструмент ответил пустой строкой» от «ответа не было».
func TestInvokeManyKeepsEmptyTextResult(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "a", "command_name": "empty", "parameters": map[string]any{}},
	}})
	if res.IsError {
		t.Fatalf("invoke_many: %s", resultText(t, res))
	}
	raw := resultText(t, res)
	if !strings.Contains(raw, `"result": ""`) {
		t.Fatalf("пустой result потерян: %s", raw)
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || !out[0].OK {
		t.Fatalf("ответ: %+v", out)
	}
	if got, ok := out[0].Result.(string); !ok || got != "" {
		t.Fatalf("result = %#v, want empty string", out[0].Result)
	}
}

// Запись без результата несёт result: null, а не пропущенное поле: null
// («ответа не было») и "" («пустой ответ») — разные состояния для клиента.
func TestInvokeManyNoAnswerCarriesNullResult(t *testing.T) {
	f := newFanTracker()
	m := fanManager(t, f, nil, "a")
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		map[string]any{"server": "nope", "command_name": "x"},
	}})
	raw := resultText(t, res)
	if !strings.Contains(raw, `"result": null`) {
		t.Fatalf("отсутствие ответа не названо null: %s", raw)
	}
	out := manyAnswers(t, res)
	if len(out) != 1 || out[0].OK || out[0].Result != nil {
		t.Fatalf("ответ: %+v", out)
	}
}

// D. invoke_many/truncateValue: structured под/над лимитом, structured
// text-fallback (строка с маркером), text и raw (CallToolResult на проводе).
func TestInvokeManyTruncateValueStructuredAndRaw(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	f := newFanTracker()
	m := fanManager(t, f, nil, "s")
	cs := clientFor(t, m.Server())

	run := func(callReq map[string]any, maxBytes int) manyAnswer {
		t.Helper()
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{callReq}, "maxBytes": maxBytes})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		out := manyAnswers(t, res)
		if len(out) != 1 || !out[0].OK {
			t.Fatalf("ответ: %+v", out)
		}
		return out[0]
	}

	// structured под лимитом — исходный объект, без заголовка.
	under := run(map[string]any{"server": "s", "command_name": "structured", "parameters": map[string]any{"n": 3}}, 100000)
	underMap, ok := under.Result.(map[string]any)
	if !ok {
		t.Fatalf("structured под лимитом: %T", under.Result)
	}
	if _, exists := underMap["_mcprig_truncated"]; exists {
		t.Fatalf("structured под лимитом получил заголовок: %v", underMap)
	}
	list := underMap["data"].(map[string]any)["list"].([]any)
	if len(list) != 3 {
		t.Fatalf("list = %d, ждали 3", len(list))
	}

	// structured над лимитом (скелет влезает) — объект с _mcprig_truncated.
	over := run(map[string]any{"server": "s", "command_name": "structured", "parameters": map[string]any{"n": 30}}, 1000)
	overMap, ok := over.Result.(map[string]any)
	if !ok {
		t.Fatalf("structured над лимитом: %T", over.Result)
	}
	meta, ok := overMap["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет _mcprig_truncated: %v", overMap)
	}
	if asInt(t, meta["total_items"]) != 30 || asInt(t, meta["returned_items"]) == 0 || asInt(t, meta["returned_items"]) >= 30 {
		t.Fatalf("счётчики: %v", meta)
	}
	if got := len(overMap["data"].(map[string]any)["list"].([]any)); got != asInt(t, meta["returned_items"]) {
		t.Fatalf("list=%d, returned=%v", got, meta["returned_items"])
	}

	// structured text-fallback (B3): элемент — строка с маркером, не объект.
	fallback := run(map[string]any{"server": "s", "command_name": "flat", "parameters": map[string]any{"n": 40000}}, 1000)
	fs, ok := fallback.Result.(string)
	if !ok || !strings.Contains(fs, "[обрезано: ") || !strings.HasSuffix(fs, "]") {
		t.Fatalf("structured text-fallback: %T %v", fallback.Result, fallback.Result)
	}
	if _, err := os.Stat(dumpPath(t, fs)); err != nil {
		t.Fatalf("дамп text-fallback: %v", err)
	}

	// text под/над лимитом.
	textUnder := run(echoCall("s", "hi", 0), 1000)
	if got, ok := textUnder.Result.(string); !ok || got != "s:hi" {
		t.Fatalf("text под лимитом: %T %v", textUnder.Result, textUnder.Result)
	}
	textOver := run(map[string]any{"server": "s", "command_name": "big", "parameters": map[string]any{"n": 5000}}, 1000)
	if got, ok := textOver.Result.(string); !ok || !strings.Contains(got, "[обрезано: ") {
		t.Fatalf("text над лимитом: %T %v", textOver.Result, textOver.Result)
	}

	// raw под лимитом: CallToolResult на проводе — JSON-объект с content.
	rawUnder := run(map[string]any{"server": "s", "command_name": "image", "parameters": map[string]any{"n": 10}}, 100000)
	rawMap, ok := rawUnder.Result.(map[string]any)
	if !ok || rawMap["content"] == nil {
		t.Fatalf("raw под лимитом на проводе: %T %v", rawUnder.Result, rawUnder.Result)
	}

	// raw над лимитом: один TextContent — строка с маркером.
	rawOver := run(map[string]any{"server": "s", "command_name": "image", "parameters": map[string]any{"n": 50000}}, 1000)
	rs, ok := rawOver.Result.(string)
	if !ok || len(rs) > 1000 || !strings.Contains(rs, "[обрезано: ") {
		t.Fatalf("raw над лимитом: %T %d", rawOver.Result, len(rs))
	}
	data, err := os.ReadFile(dumpPath(t, rs))
	if err != nil {
		t.Fatalf("дамп raw: %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(data, &envelope); err != nil || envelope["content"] == nil {
		t.Fatalf("raw-дамп не JSON-конверт: err=%v", err)
	}
}
