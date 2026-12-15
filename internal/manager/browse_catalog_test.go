package manager

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// catalogSession поднимает настоящую MCP-сессию в памяти: инструмент echo и,
// если fail не nil, middleware, отказывающая выбранным методам листинга.
func catalogSession(t *testing.T, fail func(method string) error) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "catalog", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
	if fail != nil {
		srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if err := fail(method); err != nil {
					return nil, err
				}
				return next(ctx, method, req)
			}
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// Ошибка листинга любого из трёх каталогов останавливает открытие: панель
// должна увидеть сбой, а не пустой рабочий вид. Текст маскируется инвентарём
// сервера, как connect-ошибка в open.
func TestBrowseCatalogListingErrorFails(t *testing.T) {
	const secret = "catalog-secret-value"
	for _, failing := range []string{"tools/list", "resources/list", "prompts/list"} {
		t.Run(failing, func(t *testing.T) {
			sess := catalogSession(t, func(method string) error {
				if method == failing {
					return fmt.Errorf("%s refused: %s", method, secret)
				}
				return nil
			})
			b := newBrowser(nil, "test", "", nil)
			view := &browseView{Server: "alpha"}
			byName, err := b.fillView(context.Background(), view, sess, func() []string { return []string{secret} })
			if err == nil {
				t.Fatalf("%s: ошибка листинга проглочена, вид = %+v", failing, view)
			}
			if byName != nil {
				t.Fatalf("%s: карта инструментов при ошибке не nil", failing)
			}
			if !strings.Contains(err.Error(), failing) {
				t.Fatalf("%s: в ошибке нет имени метода: %v", failing, err)
			}
			if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "***") {
				t.Fatalf("%s: секрет утёк в ошибку: %v", failing, err)
			}
		})
	}
}

// Method not found — легальный отказ сервера: каталог пуст, ошибки нет.
func TestBrowseCatalogMethodNotFoundIsEmpty(t *testing.T) {
	sess := catalogSession(t, func(method string) error {
		switch method {
		case "tools/list", "resources/list", "prompts/list":
			return &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not implemented"}
		}
		return nil
	})
	b := newBrowser(nil, "test", "", nil)
	view := &browseView{Server: "alpha"}
	byName, err := b.fillView(context.Background(), view, sess, nil)
	if err != nil {
		t.Fatalf("method not found принят за сбой: %v", err)
	}
	if len(view.Tools) != 0 || len(view.Resources) != 0 || len(view.Prompts) != 0 || len(byName) != 0 {
		t.Fatalf("каталог не пуст: %+v, tools=%d", view, len(byName))
	}
}

// Сервер без ресурсов и промптов — не сбой: успешный пустой список остаётся
// нормой, инструменты на месте.
func TestBrowseCatalogEmptyListsAreLegal(t *testing.T) {
	sess := catalogSession(t, nil)
	b := newBrowser(nil, "test", "", nil)
	view := &browseView{Server: "alpha"}
	byName, err := b.fillView(context.Background(), view, sess, nil)
	if err != nil {
		t.Fatalf("легально пустой каталог принят за сбой: %v", err)
	}
	if len(view.Tools) != 1 || view.Tools[0].Name != "echo" {
		t.Fatalf("инструменты = %+v", view.Tools)
	}
	if len(view.Resources) != 0 || len(view.Prompts) != 0 {
		t.Fatalf("ресурсы/промпты = %+v / %+v", view.Resources, view.Prompts)
	}
	if _, ok := byName["echo"]; !ok {
		t.Fatalf("byName без echo: %v", byName)
	}
}
