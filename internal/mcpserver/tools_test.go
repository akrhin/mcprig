package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// requestTimeout must bound invoke_command: a slow downstream is cut off with a
// message naming the configured limit.
func TestInvokeCommandTimeout(t *testing.T) {
	m := New(&config.Config{
		RequestTimeout: 20,
		Servers:        []*config.Server{stdio("slow")},
	}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "slow", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "wait", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				time.Sleep(2 * time.Second)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "slow", "command_name": "wait"})
	if !res.IsError {
		t.Fatal("медленный вызов должен истечь по таймауту")
	}
	text := resultText(t, res)
	if !strings.Contains(text, "таймаут вызова 20 мс") {
		t.Fatalf("want a timeout naming 20 мс, got %q", text)
	}
	// Имя сервера и команды: без них отказ не говорит, что именно встало.
	if !strings.Contains(text, "slow/wait") {
		t.Fatalf("таймаут не называет сервер и команду: %q", text)
	}
}

// callTimeout wraps the cause: errors.Is sees the deadline through it.
func TestCallTimeoutWrapsCause(t *testing.T) {
	m := New(&config.Config{RequestTimeout: 20}, "test", nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()

	err := m.callTimeout(ctx, 0, "alpha", "ping")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("причина потеряна: %v", err)
	}
	if !strings.Contains(err.Error(), "alpha/ping") {
		t.Fatalf("нет адреса вызова: %v", err)
	}
}

// silentTransport takes the connection and never answers — a hung downstream.
type silentTransport struct{}

type silentConn struct{ done chan struct{} }

func (silentTransport) Connect(context.Context) (mcp.Connection, error) {
	return &silentConn{done: make(chan struct{})}, nil
}

func (c *silentConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, io.EOF
	}
}

func (c *silentConn) Write(context.Context, jsonrpc.Message) error { return nil }

func (c *silentConn) Close() error {
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	return nil
}

func (c *silentConn) SessionID() string { return "" }

// requestTimeout must bound the overview tools too: a downstream that accepts
// the connection and stays silent makes list_commands return, not hang.
func TestListCommandsTimeout(t *testing.T) {
	m := New(&config.Config{
		RequestTimeout: 50,
		Servers:        []*config.Server{stdio("dead")},
	}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(ctx, silentTransport{}, nil)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "list_commands", Arguments: map[string]any{"server": "dead"},
	})
	if err != nil {
		t.Fatalf("list_commands: %v", err)
	}
	if !res.IsError {
		t.Fatal("молчащий downstream должен истечь по таймауту")
	}
	if d := time.Since(start); d >= 2*time.Second {
		t.Fatalf("list_commands ждал %s при requestTimeout 50 мс", d)
	}
}

// describe_commands passes the downstream input schema through untouched.
func TestDescribeCommandsKeepsSchema(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "describe_commands", map[string]any{
		"server": "alpha", "command_names": []string{"echo"},
	})
	if res.IsError {
		t.Fatalf("describe_commands: %s", resultText(t, res))
	}
	var out struct {
		Commands []struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("describe_commands output: %v", err)
	}
	if len(out.Commands) != 1 || out.Commands[0].Name != "echo" {
		t.Fatalf("want the echo schema, got %+v", out.Commands)
	}
	wantJSON, err := json.Marshal(objectSchema(map[string]any{
		"text": map[string]any{"type": "string"},
		"ms":   map[string]any{"type": "integer"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(out.Commands[0].InputSchema, &got); err != nil {
		t.Fatalf("inputSchema не JSON: %v", err)
	}
	if err := json.Unmarshal(wantJSON, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("схема искажена: got %s", out.Commands[0].InputSchema)
	}
}

// The parameter is command_names; the plural `commands` is refused instead of
// being silently ignored.
func TestDescribeCommandsParameterName(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "describe_commands", map[string]any{
		"server": "alpha", "commands": []string{"echo"},
	})
	if !res.IsError {
		t.Fatal("commands вместо command_names должен быть ошибкой")
	}
	if text := resultText(t, res); !strings.Contains(text, "commands") {
		t.Fatalf("ошибка не называет лишний ключ: %q", text)
	}
}

// An unknown server name is an error for both tools; a missing command name is
// reported in `missing` (see TestDescribeCommandsSkipsMissing).
func TestUnknownServerIsError(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	cases := []struct {
		name string
		args map[string]any
	}{
		{"list_commands", map[string]any{"server": "nope"}},
		{"describe_commands", map[string]any{"server": "nope", "command_names": []string{"echo"}}},
	}
	for _, tc := range cases {
		res := call(t, cs, tc.name, tc.args)
		if !res.IsError {
			t.Fatalf("%s: неизвестный сервер должен быть ошибкой", tc.name)
		}
		if text := resultText(t, res); !strings.Contains(text, "неизвестный сервер") {
			t.Errorf("%s: ошибка не называет причину: %q", tc.name, text)
		}
	}
}

// Схемы нужны по именам: пустой список — отказ с причиной, а не пустой ответ,
// который читается как «таких схем нет».
func TestDescribeCommandsWithoutNamesListsCommands(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "describe_commands", map[string]any{"server": "alpha"})
	if res.IsError {
		t.Fatalf("без имён нужен список инструментов, а не отказ: %s", resultText(t, res))
	}
	out := resultText(t, res)
	if !strings.Contains(out, `"echo"`) || !strings.Contains(out, "command_names") {
		t.Fatalf("ответ без имён должен нести имена и подсказку, получено %s", out)
	}
}

// maxBytes схемы относится и к ответу без имён: иначе большой каталог
// приходил бы целиком, вопреки обещанию инструмента.
func TestDescribeCommandsWithoutNamesHonoursMaxBytes(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	full := resultText(t, call(t, cs, "describe_commands", map[string]any{"server": "alpha"}))
	// Маркер несёт путь выгрузки (на Windows с обратными слэшами он длиннее),
	// поэтому оставляем запас под маркер: тест проверяет структурный JSON-срез
	// независимо от длины temp-пути на обеих платформах.
	cap := len(full) - 100
	if cap < 256 {
		t.Fatalf("полный ответ %d байт мал для проверки запаса под маркер", len(full))
	}
	res := call(t, cs, "describe_commands", map[string]any{"server": "alpha", "maxBytes": cap})
	if res.IsError {
		t.Fatalf("листинг с maxBytes: %s", resultText(t, res))
	}
	out := resultText(t, res)
	if len(out) >= len(full) {
		t.Fatalf("maxBytes не усекает: %d байт против полных %d", len(out), len(full))
	}
	if len(out) > cap {
		t.Fatalf("ответ %d байт при maxBytes %d", len(out), cap)
	}
	// Text-only ответ режется как текст: голова плюс маркер с полным дампом.
	i := strings.Index(out, "\n[обрезано: ")
	if i <= 0 || !strings.HasPrefix(full, out[:i]) {
		t.Fatalf("срез не голова полного ответа: %q", out)
	}
	mark := fmt.Sprintf("[обрезано: %d из %d байт, полный ответ — ", i, len(full))
	if !strings.Contains(out[i:], mark) || !strings.HasSuffix(out, "]") {
		t.Fatalf("маркер не назвал срез: %q", out[i:])
	}
}
