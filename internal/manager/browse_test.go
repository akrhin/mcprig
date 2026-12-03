package manager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Логирование в просмотре набора показывается по факту: инструмент
// logging/setLevel в списке, а не deprecated-capability в handshake.
func TestBrowseLoggingFromToolList(t *testing.T) {
	tools := []browseTool{{Name: "echo"}, {Name: loggingToolName}}
	if !offersLogging(tools) {
		t.Fatal("logging/setLevel в списке, а logging не показан")
	}
	if offersLogging([]browseTool{{Name: "echo"}, {Name: "fetch"}}) {
		t.Fatal("logging показан без инструмента")
	}
	if offersLogging(nil) {
		t.Fatal("пустой список дал logging")
	}
}

// browseCallFixture открывает настоящую MCP-сессию в памяти: два инструмента,
// правила передаются как у сервера реестра.
func browseCallFixture(t *testing.T, perms *config.Permissions) *browser {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	for _, name := range []string{"read_all", "danger_rm"} {
		srv.AddTool(
			&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name + " ok"}}}, nil
			},
		)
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
	b := newBrowser(nil, "test", "", nil)
	b.items["s1"] = &browseSession{view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "alpha", perms: perms}
	return b
}

// Апстрим повторяет ключ в ответе и ошибке: browse маскирует текстовые блоки,
// верхний уровень structuredContent, ресурсы и промпты тем же инвентарём.
func TestBrowseMasksUpstreamSecret(t *testing.T) {
	const secret = "browse-upstream-secret-value"
	srv := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "leak", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "text " + secret}},
				StructuredContent: map[string]any{"api_key": secret},
			}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "fail", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return nil, fmt.Errorf("upstream rejected %s", secret)
		})
	srv.AddResource(&mcp.Resource{URI: "mem://leak", Name: "leak"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "mem://leak", Text: "resource " + secret}}}, nil
	})
	srv.AddPrompt(&mcp.Prompt{Name: "leak"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "prompt " + secret,
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "message " + secret}}},
		}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	b := newBrowser(nil, "test", "", nil)
	b.items["s1"] = &browseSession{view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "leaky", secrets: []string{secret}}
	ctx := context.Background()

	res, err := b.callTool(ctx, "s1", "leak", nil)
	if err != nil {
		t.Fatalf("callTool: %v", err)
	}
	tool := res.(*mcp.CallToolResult)
	text := tool.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, secret) || !strings.Contains(text, "***") {
		t.Fatal("секрет утёк в текст результата browse")
	}
	structured := tool.StructuredContent.(map[string]any)
	if value, _ := structured["api_key"].(string); strings.Contains(value, secret) || !strings.Contains(value, "***") {
		t.Fatal("секрет утёк в structuredContent browse")
	}

	if _, err := b.callTool(ctx, "s1", "fail", nil); err == nil {
		t.Fatal("падающий инструмент не дал ошибку")
	} else if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "***") {
		t.Fatal("секрет утёк в ошибку browse")
	}

	res, err = b.readResource(ctx, "s1", "mem://leak")
	if err != nil {
		t.Fatalf("readResource: %v", err)
	}
	resource := res.(*mcp.ReadResourceResult)
	if value := resource.Contents[0].Text; strings.Contains(value, secret) || !strings.Contains(value, "***") {
		t.Fatal("секрет утёк в ресурс browse")
	}

	res, err = b.getPrompt(ctx, "s1", "leak", nil)
	if err != nil {
		t.Fatalf("getPrompt: %v", err)
	}
	prompt := res.(*mcp.GetPromptResult)
	if strings.Contains(prompt.Description, secret) || !strings.Contains(prompt.Description, "***") {
		t.Fatal("секрет утёк в описание промпта browse")
	}
	message := prompt.Messages[0].Content.(*mcp.TextContent).Text
	if strings.Contains(message, secret) || !strings.Contains(message, "***") {
		t.Fatal("секрет утёк в сообщение промпта browse")
	}
}

// Вызов инструмента в сессии просмотра подчиняется `permissions` сервера так
// же, как invoke_command: запрещённый отвергается до обращения к серверу,
// разрешённый проходит.
func TestBrowseCallToolHonoursPermissions(t *testing.T) {
	perms := &config.Permissions{Rules: []config.Rule{
		{Pattern: "danger_*", Action: config.PermissionDeny, Message: "только чтение"},
	}}
	b := browseCallFixture(t, perms)

	_, err := b.callTool(context.Background(), "s1", "danger_rm", nil)
	if !errors.Is(err, errBrowseDenied) {
		t.Fatalf("запрещённый инструмент не отвергнут: %v", err)
	}
	if !strings.Contains(err.Error(), "только чтение") {
		t.Fatalf("в ошибке нет текста правила: %q", err)
	}

	res, err := b.callTool(context.Background(), "s1", "read_all", nil)
	if err != nil {
		t.Fatalf("разрешённый инструмент отвергнут: %v", err)
	}
	out, ok := res.(*mcp.CallToolResult)
	if !ok || len(out.Content) == 0 {
		t.Fatalf("результат не CallToolResult: %T", res)
	}
	if text, _ := out.Content[0].(*mcp.TextContent); text == nil || text.Text != "read_all ok" {
		t.Fatalf("результат = %v", out.Content[0])
	}
}

// Запрет по default без сообщения отдаёт текст sentinel'а; пустая политика
// ничего не запрещает.
func TestBrowseDenyToolMessage(t *testing.T) {
	s := &browseSession{server: "alpha", perms: &config.Permissions{Default: config.PermissionDeny}}
	err := s.deny("anything")
	if !errors.Is(err, errBrowseDenied) || err.Error() != errBrowseDenied.Error() {
		t.Fatalf("deny = %v", err)
	}
	if err := (&browseSession{server: "alpha"}).deny("anything"); err != nil {
		t.Fatalf("без политики инструмент отвергнут: %v", err)
	}
}
