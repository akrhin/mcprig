package mcpserver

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
)

// numberSchemaUpstream — настоящий MCP-сервер с числовыми литералами в
// inputSchema. Схема проходит путь client → tools/list → describe_commands,
// где SDK по умолчанию превращает числа в float64.
func numberSchemaUpstream(t *testing.T) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{
		Name: "run",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"huge":{"type":"number","default":12345678901234567890},` +
			`"over53":{"type":"number","default":9007199254740993},` +
			`"safe":{"type":"integer","default":42}}}`),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts.URL
}

// Числа в inputSchema доходят до describe_commands без потери точности: SDK
// декодирует схему в map[string]any, где литерал больше 2^53 становится
// float64, и панель получает округлённое 12345678901234567000 уже до маски.
func TestDescribeCommandsKeepsSchemaNumbersExact(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{{
		Name: "alpha", Transport: config.TransportHTTP, URL: numberSchemaUpstream(t), Enabled: true,
	}}}
	// Настоящий Connector: схема приходит из tools/list так же, как у набора.
	m := New(cfg, "test", &downstream.Connector{Version: "test"})
	defer m.Close()

	cs := clientFor(t, m.Server())
	text := resultText(t, call(t, cs, "describe_commands", map[string]any{
		"server": "alpha", "command_names": []string{"run"},
	}))
	if strings.Contains(text, "12345678901234567000") {
		t.Fatalf("число потеряло цифры: %s", text)
	}
	for _, lit := range []string{"12345678901234567890", "9007199254740993", "42"} {
		if !strings.Contains(text, lit) {
			t.Fatalf("в схеме нет литерала %s: %s", lit, text)
		}
	}
}
