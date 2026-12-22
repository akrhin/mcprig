package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// auditSurfaceSession builds an in-memory upstream that serves resources and
// prompts one per page. failMid names a list method whose cursor page fails
// with ErrConnectionClosed, simulating a dropped session mid-pagination.
func auditSurfaceSession(t *testing.T, resources, prompts int, failMid string) *mcp.ClientSession {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, &mcp.ServerOptions{PageSize: 1})
	for i := 0; i < resources; i++ {
		uri := fmt.Sprintf("test://r/%02d", i)
		s.AddResource(&mcp.Resource{URI: uri, Name: uri, MIMEType: "text/plain"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return nil, nil
		})
	}
	for i := 0; i < prompts; i++ {
		name := fmt.Sprintf("p%02d", i)
		s.AddPrompt(&mcp.Prompt{Name: name}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return nil, nil
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatalf("upstream connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	if failMid != "" {
		client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == failMid {
					switch p := req.GetParams().(type) {
					case *mcp.ListResourcesParams:
						if p.Cursor != "" {
							return nil, mcp.ErrConnectionClosed
						}
					case *mcp.ListPromptsParams:
						if p.Cursor != "" {
							return nil, mcp.ErrConnectionClosed
						}
					}
				}
				return next(ctx, method, req)
			}
		})
	}
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Close()
	})
	return cs
}

func auditSurfaceManager(t *testing.T, resources, prompts int, failMid string) *Manager {
	t.Helper()
	srv := stdio("alpha")
	srv.Expose = []string{config.ExposeResources, config.ExposePrompts}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	var (
		mu    sync.Mutex
		dials int
	)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		mu.Lock()
		dials++
		first := dials == 1
		mu.Unlock()
		fail := ""
		if first {
			fail = failMid
		}
		return auditSurfaceSession(t, resources, prompts, fail), nil
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func auditResultText(t *testing.T, res *mcp.CallToolResult, err error) string {
	t.Helper()
	if err != nil {
		return err.Error()
	}
	return resultText(t, res)
}

func TestListResourcesRejectsTruncatedCatalog(t *testing.T) {
	m := auditSurfaceManager(t, maxPages+5, 0, "")
	res, err := m.listResources(context.Background(), toolReq("list_resources", `{"server":"alpha"}`))
	if err == nil && !res.IsError {
		t.Fatalf("list_resources: частичный каталог после %d страниц принят: %s", maxPages, resultText(t, res))
	}
	text := auditResultText(t, res, err)
	if !strings.Contains(text, "неполон") || !strings.Contains(text, fmt.Sprint(maxPages)) {
		t.Fatalf("list_resources: нет причины неполноты: %q", text)
	}
}

func TestListPromptsRejectsTruncatedCatalog(t *testing.T) {
	m := auditSurfaceManager(t, 0, maxPages+5, "")
	res, err := m.listPrompts(context.Background(), toolReq("list_prompts", `{"server":"alpha"}`))
	if err == nil && !res.IsError {
		t.Fatalf("list_prompts: частичный каталог после %d страниц принят: %s", maxPages, resultText(t, res))
	}
	text := auditResultText(t, res, err)
	if !strings.Contains(text, "неполон") || !strings.Contains(text, fmt.Sprint(maxPages)) {
		t.Fatalf("list_prompts: нет причины неполноты: %q", text)
	}
}
