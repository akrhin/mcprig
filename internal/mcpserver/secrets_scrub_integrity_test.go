package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Сквозной путь invoke_command: секреты из секретных имён, URL-пароля и
// короткого пароля маскируются, а обычные настройки того же сервера (режим,
// URL без учётных данных, префикс коллекции, monkey) остаются в ответе.
func TestSecretsScrubIntegrityThroughInvokeCommand(t *testing.T) {
	const (
		apiKey          = "apikey" + "-integrity-7f3a9c"
		dbPassword      = "root"
		servicePassword = "Sup3rSecretPass"
		qdrantURL       = "http://192.168.1.50:6333"
		nodeURL         = "http://192.168.1.92:9200"
		collection      = "codebase_c5dd46ace7c7"
	)
	upstream := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "report", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				text := strings.Join([]string{
					"Qdrant mode: external",
					"Qdrant endpoint: " + qdrantURL,
					"Collection: " + collection,
					"the node at " + nodeURL + " is UP",
					"log https://user:" + servicePassword + "@db.example:6333/path",
					"key=" + apiKey,
					"password=" + dbPassword + " rootfs untouched",
					"monkey=banana_split",
				}, "\n")
				return &mcp.CallToolResult{
					Meta: mcp.Meta{
						"api_key": apiKey,
						"note":    "value " + apiKey,
						"mode":    "external",
						"keep":    "ok",
					},
					Content: []mcp.Content{&mcp.TextContent{
						Text: text,
						Meta: mcp.Meta{
							"api_key": apiKey,
							"note":    "value " + apiKey,
							"keep":    "ok",
						},
					}},
					StructuredContent: map[string]any{
						"raw":        apiKey,
						"endpoint":   qdrantURL,
						"collection": collection,
						"mode":       "external",
					},
				}, nil
			})
		s.AddTool(&mcp.Tool{Name: "fail", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: "upstream rejected key=" + apiKey +
						" password=" + dbPassword + " rootfs log https://user:" + servicePassword +
						"@db.example:6333/path mode=external qdrant=" + qdrantURL}},
				}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.Env = map[string]string{
		"MODE":                     "external",
		"QDRANT_URL":               qdrantURL,
		"QDRANT_COLLECTION_PREFIX": "codebase_c5d",
		"NODE_URL":                 nodeURL,
		"API_KEY":                  apiKey,
		"DB_PASSWORD":              dbPassword,
		"SERVICE_URL":              "https://user:" + servicePassword + "@db.example:6333/path",
		"MONKEY":                   "banana_split",
	}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())

	report := call(t, cs, "invoke_command", map[string]any{"server": "leaky", "command_name": "report"})
	if report.IsError {
		t.Fatalf("report вернул ошибку: %s", resultText(t, report))
	}
	text := resultText(t, report)
	for _, secret := range []string{apiKey, servicePassword} {
		if strings.Contains(text, secret) {
			t.Fatalf("секрет %q утёк в текст ответа: %q", secret, text)
		}
	}
	for _, want := range []string{
		"Qdrant mode: external",
		"Qdrant endpoint: " + qdrantURL,
		"Collection: " + collection,
		"the node at " + nodeURL + " is UP",
		"https://user:***@db.example:6333/path",
		"db.example:6333/path",
		"key=***",
		"password=*** rootfs untouched",
		"monkey=banana_split",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("в ответе потеряно %q: %q", want, text)
		}
	}
	if strings.Contains(text, "password="+dbPassword) {
		t.Errorf("короткий пароль не замаскирован: %q", text)
	}

	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, secret := range []string{apiKey, servicePassword, "password=" + dbPassword} {
		if strings.Contains(body, secret) {
			t.Fatalf("секрет %q утёк в структурированный ответ: %s", secret, body)
		}
	}
	for _, want := range []string{
		`"api_key":"***"`,
		`"keep":"ok"`,
		`"endpoint":"` + qdrantURL + `"`,
		`"collection":"` + collection + `"`,
		`"mode":"external"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("в ответе потеряно %q: %s", want, body)
		}
	}
	if strings.Contains(body, "value "+apiKey) {
		t.Errorf("_meta.note не замаскирован: %s", body)
	}
	if report.Meta["api_key"] != "***" || report.Meta["note"] != "value ***" ||
		report.Meta["mode"] != "external" || report.Meta["keep"] != "ok" {
		t.Errorf("result-level _meta: %#v", report.Meta)
	}

	fail := call(t, cs, "invoke_command", map[string]any{"server": "leaky", "command_name": "fail"})
	if !fail.IsError {
		t.Fatalf("fail обязан вернуть isError: %s", resultText(t, fail))
	}
	failText := resultText(t, fail)
	for _, secret := range []string{apiKey, servicePassword} {
		if strings.Contains(failText, secret) {
			t.Fatalf("секрет %q утёк в isError-ответ: %q", secret, failText)
		}
	}
	for _, want := range []string{
		"key=***",
		"password=*** rootfs",
		"https://user:***@db.example:6333/path",
		"mode=external",
		"qdrant=" + qdrantURL,
	} {
		if !strings.Contains(failText, want) {
			t.Errorf("в isError-ответе потеряно %q: %q", want, failText)
		}
	}
	if strings.Contains(failText, "password="+dbPassword) {
		t.Errorf("короткий пароль не замаскирован в isError-ответе: %q", failText)
	}
}
