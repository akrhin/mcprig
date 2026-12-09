package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/registry"
)

// numericSchemaUpstream — настоящий MCP-сервер с числами-литералами в
// inputSchema: схема приходит в набор через tools/list, как у любого апстрима.
func numericSchemaUpstream(t *testing.T) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{
		Name: "run",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"huge":{"type":"number","default":12345678901234567890},` +
			`"over53":{"type":"number","default":9007199254740993},` +
			`"small":{"type":"number","default":12345678},` +
			`"safe":{"type":"integer","default":42}}}`),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts.URL
}

// numericSchemaSet — настоящий наборный сервер (тот же mcpserver, что живёт в
// процессе набора под панелью) поверх фиктивного апстрима: числа в inputSchema
// идут весь путь tools/list → describe_commands → панель, а не подставляются
// текстом ответа.
func numericSchemaSet(t *testing.T) (host string, port int) {
	t.Helper()
	cfg := &config.Config{Servers: []*config.Server{{
		Name: "a", Transport: config.TransportHTTP, URL: numericSchemaUpstream(t), Enabled: true,
	}}}
	m := mcpserver.New(cfg, "test", &downstream.Connector{Version: "test"})
	t.Cleanup(func() { _ = m.Close() })
	srv := m.Server()
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	host, port, err := splitAddr(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	return host, port
}

// Числовой секрет больше 2^53 обязан маскироваться в промте, а не уезжать
// округлённым: fetchSchemas разбирает describe_commands с UseNumber, иначе
// литерал становится float64 ещё до маскировки (12345678901234567000). Каждое
// значение проверяется отдельным набором: маска ищет подстроку, а 12345678 —
// префикс 12345678901234567890, поэтому один общий список секретов дал бы
// результат, зависящий от порядка обхода map.
func TestSetPromptScrubsNumericSchemaSecretBeyondFloat64(t *testing.T) {
	host, port := numericSchemaSet(t)
	cases := []struct {
		name    string
		secret  string
		absent  []string
		present []string
	}{
		{
			name:   "bigger than 2^53",
			secret: "12345678901234567890",
			// Округление float64 — тоже утечка.
			absent:  []string{"12345678901234567890", "12345678901234567000"},
			present: []string{"9007199254740993", "12345678"},
		},
		{
			name:    "2^53 plus one",
			secret:  "9007199254740993",
			absent:  []string{"9007199254740993", "9007199254740992"},
			present: []string{"12345678901234567890", "12345678"},
		},
		{
			name:   "control",
			secret: "12345678",
			// 12345678901234567890 содержит секрет подстрокой: scrubSecrets
			// маскирует и его, поэтому здесь проверяется только чужое число.
			present: []string{"9007199254740993"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Off: true})
			e.addServerWithEnv(t, "a", map[string]string{"SECRET": tc.secret})
			id := e.addSet(t, "p", "a")
			e.m.running = func(*registry.Set) bool { return true }
			e.m.catalog = func(ctx context.Context, _ *registry.Set, names []string) promptCatalog {
				return fetchSetCatalog(ctx, host, port, "set-token", "service-token", false, names, "test")
			}

			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/prompt", map[string]any{"task": "задача"})
			status(t, w, http.StatusOK)
			got := decode[struct {
				Prompt string `json:"prompt"`
			}](t, w)
			prompt := got.Prompt

			for _, leak := range tc.absent {
				if strings.Contains(prompt, leak) {
					t.Fatalf("числовой секрет утёк (%q):\n%s", leak, prompt)
				}
			}
			for _, want := range tc.present {
				if !strings.Contains(prompt, want) {
					t.Fatalf("несекретное число %q изменилось:\n%s", want, prompt)
				}
			}

			var schema string
			for _, line := range strings.Split(prompt, "\n") {
				if line = strings.TrimSpace(line); strings.HasPrefix(line, "{") && strings.Contains(line, `"properties"`) {
					schema = line
					break
				}
			}
			if schema == "" {
				t.Fatalf("в промте нет схемы:\n%s", prompt)
			}
			dec := json.NewDecoder(strings.NewReader(schema))
			dec.UseNumber()
			var parsed struct {
				Properties map[string]struct {
					Default any `json:"default"`
				} `json:"properties"`
			}
			if err := dec.Decode(&parsed); err != nil {
				t.Fatalf("схема перестала быть JSON после маски: %v\n%s", err, schema)
			}
			field := "small"
			switch tc.secret {
			case "12345678901234567890":
				field = "huge"
			case "9007199254740993":
				field = "over53"
			}
			if v := parsed.Properties[field].Default; v != "***" {
				t.Fatalf("%s.default = %#v, ожидалось \"***\"", field, v)
			}
			if safe, ok := parsed.Properties["safe"].Default.(json.Number); !ok || safe.String() != "42" {
				t.Fatalf("безопасное число изменилось: %#v", parsed.Properties["safe"].Default)
			}
		})
	}
}
