package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/registry"
)

// Issue 8: повреждённый oauth.json набора логируется с ID набора и путём,
// а не молча пропускается как «токена нет».
func TestPhase2OAuthStoreForServerLogsCorruptFile(t *testing.T) {
	requirePOSIX(t, "перевод строки в имени каталога запрещён Windows")
	dir := filepath.Join(t.TempDir(), "data\nFAKE")
	setDir := filepath.Join(dir, "sets", "a")
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(setDir, "oauth.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatalf("write oauth.json: %v", err)
	}
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(prev)

	srv := &config.Server{Name: "remote", Transport: config.TransportHTTP, URL: "https://mcp.example/mcp"}
	sets := []*registry.Set{{ID: "a", Servers: []string{"remote"}}}
	if store := oauthStoreForServer(dir, sets, srv); store != nil {
		t.Fatalf("повреждённое хранилище не должно давать токен: %+v", store)
	}
	got := log.String()
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "set=a") ||
		!strings.Contains(got, filepath.Join("sets", "a")) || !strings.Contains(got, "хранилище OAuth набора отклонено") {
		t.Fatalf("в логе нет причины отказа oauth.json: %q", got)
	}
	if !strings.Contains(got, "dataFAKE") || strings.Contains(got, `data\nFAKE`) {
		t.Fatalf("в логе сырой перевод строки в пути/ошибке: %q", got)
	}
}

// Раунд 6 CodeQL: oauthStoreForServer отвергает ID набора вне шаблона
// (safepath.Join), не создаёт каталог вне sets и пишет Warn с safelog.Value.
func TestPhase2OAuthStoreForServerRejectsBadSetID(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(prev)

	srv := &config.Server{Name: "remote", Transport: config.TransportHTTP, URL: "https://mcp.example/mcp"}
	if store := oauthStoreForServer(dir, []*registry.Set{{ID: "../escape", Servers: []string{"remote"}}}, srv); store != nil {
		t.Fatalf("набор с обходом пути не должен открывать хранилище: %+v", store)
	}
	if _, err := os.Stat(filepath.Join(dir, "escape")); !os.IsNotExist(err) {
		t.Fatalf("каталог вне sets создан: %v", err)
	}
	if !strings.Contains(log.String(), "путь вне шаблона") {
		t.Fatalf("нет Warn об отклонённом пути: %q", log.String())
	}

	log.Reset()
	if store := oauthStoreForServer(t.TempDir(), []*registry.Set{{ID: "bad\nFAKE", Servers: []string{"remote"}}}, srv); store != nil {
		t.Fatalf("набор с управляющим символом не должен открывать хранилище: %+v", store)
	}
	got := log.String()
	if !strings.Contains(got, "badFAKE") || strings.Contains(got, `bad\nFAKE`) {
		t.Fatalf("в логе сырой перевод строки в ID набора: %q", got)
	}
}

// Раунд 6 CodeQL: authorize отвергает ID набора вне шаблона до oauth.OpenStore
// и не создаёт каталог вне sets; панель получает ошибку в состоянии входа.
func TestPhase2AuthorizeRejectsBadSetID(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	prev := authorizeConnect
	authorizeConnect = func(context.Context, *downstream.Connector, *config.Server) (*mcp.ClientSession, error) {
		return nil, errors.New("connect seam reached")
	}
	defer func() { authorizeConnect = prev }()
	srv := &config.Server{Name: "remote", Transport: config.TransportHTTP, URL: "https://mcp.example/mcp", Enabled: true}
	key := authKey("../escape", srv.Name)
	e.m.setFlow(key, authFlow{State: "pending"})
	e.m.authorize("../escape", srv, "http://127.0.0.1:1234/oauth/callback")
	view := e.m.flowView(key)
	if view.State != "error" || !strings.Contains(view.Message, "вне шаблона") {
		t.Fatalf("authorize с обходом пути: %+v, ждали error с причиной safepath", view)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "escape")); !os.IsNotExist(err) {
		t.Fatalf("каталог вне sets создан: %v", err)
	}
}

// Issue 13: панельные клиенты (health и prompt) проверяют IsError и показывают
// причину апстрима, а не пытаются разобрать текст ошибки как JSON или молчат.
func TestPhase2PanelClientsCheckIsError(t *testing.T) {
	var schemaFails atomic.Bool
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "list_servers boom"}}}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "list_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if schemaFails.Load() {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"a":[{"name":"echo"}]}`}}}, nil
			}
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "list_commands boom"}}}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "describe_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "describe_commands boom"}}}, nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	host, portText, err := net.SplitHostPort(ts.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	h := fetchSetHealth(context.Background(), host, port, "", "", true, []string{"a"}, "test")
	if len(h.Servers) != 1 || !strings.Contains(h.Servers[0].Error, "list_servers boom") {
		t.Fatalf("fetchSetHealth потерял IsError: %+v", h.Servers)
	}

	cat := fetchSetCatalog(context.Background(), host, port, "", "", true, []string{"a"}, "test")
	if !strings.Contains(strings.Join(cat.Notes, "\n"), "list_commands: list_commands boom") {
		t.Fatalf("fetchSetCatalog потерял IsError: %v", cat.Notes)
	}

	schemaFails.Store(true)
	cat = fetchSetCatalog(context.Background(), host, port, "", "", true, []string{"a"}, "test")
	if len(cat.Servers[0].Tools) != 1 || cat.Servers[0].Tools[0].Schema != "" {
		t.Fatalf("схемы не должны появиться при IsError: %+v", cat.Servers[0].Tools)
	}
	if !strings.Contains(strings.Join(cat.Notes, "\n"), "a: схемы недоступны: describe_commands boom") {
		t.Fatalf("fetchSchemas потерял IsError в заметках: %v", cat.Notes)
	}

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).
		Connect(context.Background(), downstreamTransport(ts.URL), nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	defer cs.Close()
	if _, err := fetchSchemas(context.Background(), cs, "a", []cmdInfo{{Name: "echo"}}); err == nil ||
		!strings.Contains(err.Error(), "describe_commands boom") {
		t.Fatalf("fetchSchemas вернул err=%v, want describe_commands boom", err)
	}
}

func downstreamTransport(url string) mcp.Transport {
	return &mcp.StreamableClientTransport{Endpoint: url}
}

// Issue 16: ошибка session.Close() в authorize (OAuth-проверка) логируется
// Warn с именем сервера и причиной, а не отбрасывается молча.
func TestPhase2AuthorizeCloseErrorLogged(t *testing.T) {
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	closeErr := errors.New("oauth close boom\nFAKE")
	prev := authorizeConnect
	authorizeConnect = func(ctx context.Context, _ *downstream.Connector, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).
			Connect(ctx, managerFailingCloseTransport{Transport: ct, err: closeErr}, nil)
	}
	defer func() { authorizeConnect = prev }()

	srv := &config.Server{Name: "remote\nFAKE", Transport: config.TransportHTTP, URL: "https://mcp.example/mcp", Enabled: true}
	e.m.authorize("s1", srv, "http://127.0.0.1:1234/oauth/callback")
	got := buf.String()
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "закрытие сессии OAuth-проверки не удалось") ||
		!strings.Contains(got, "oauth close boomFAKE") || !strings.Contains(got, "remoteFAKE") ||
		strings.Contains(got, `oauth close boom\nFAKE`) || strings.Contains(got, `remote\nFAKE`) {
		t.Fatalf("в логе нет WARN о закрытии OAuth-сессии без сырого перевода строки: %q", got)
	}
}

type managerFailingCloseTransport struct {
	mcp.Transport
	err error
}

type managerFailingCloseConn struct {
	mcp.Connection
	err error
}

func (t managerFailingCloseTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return managerFailingCloseConn{Connection: c, err: t.err}, nil
}

func (c managerFailingCloseConn) Close() error {
	_ = c.Connection.Close()
	return c.err
}
