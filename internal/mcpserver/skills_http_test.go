package mcpserver

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// TestSkillsReloadNotifiesListChangedOverHTTP проверяет настоящий stateless
// Streamable HTTP: GET на transport.path отвечает 405 (SEP-2567), а
// resources/list_changed доезжает до клиента по long-lived POST
// subscriptions/listen (SEP-2575), не по GET-SSE. In-memory-версия
// (TestSkillsReloadNotifiesDownstreamOnlyChange) этот путь транспорта не
// проверяет.
func TestSkillsReloadNotifiesListChangedOverHTTP(t *testing.T) {
	cfg := reloadCfg(stdio("alpha"))
	// Набор открыт: тест про доставку уведомления, а не про авторизацию.
	cfg.Transport = &config.HTTPTransport{AllowAnonymous: true}
	m := New(cfg, "test", nil)
	// Cleanup LIFO: клиент закроется до ts.Close, а менеджер — после.
	t.Cleanup(func() { _ = m.Close() })
	ts := newHTTPSet(t, m)

	// Stateless по SEP-2567: весь MCP идёт POST'ом, GET SSE не открывает.
	res, err := http.Get(ts.URL + "/mcp")
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp: статус %d, want 405 (stateless: GET не открывает SSE)", res.StatusCode)
	}

	changed := make(chan struct{}, 4)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, &mcp.ClientOptions{
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})
	// Клиент 2026-07-28: Connect сам подписывается на list_changed через
	// subscriptions/listen, когда сервер объявил Resources.ListChanged.
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: ts.URL + "/mcp",
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// До ts.Close, иначе httptest.Server.Close повиснет на long-lived POST.
	t.Cleanup(func() { _ = cs.Close() })

	// Первые reload могут обогнать открытие listen-стрима: повторяем, пока
	// уведомление не дойдёт.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.Reload(cfg)
		select {
		case <-changed:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("клиент не получил notifications/resources/list_changed после reload по HTTP: listen-стрим не открыт или notifySkillsChanged молчит")
}
