package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/httplisten"
	"github.com/akrhin/mcprig/internal/stats"
)

// httpSetBody — вызов invoke_command по 2026-07-28: версия идёт в _meta и в
// заголовок Mcp-Protocol-Version, имя инструмента — в Mcp-Name (SEP-2575 в
// streamable_headers.go SDK проверяет их совпадение с телом).
const httpSetBody = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{` +
	`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
	`"io.modelcontextprotocol/clientCapabilities":{}},` +
	`"name":"invoke_command","arguments":{"server":"alpha","command_name":"slow"}}}`

const httpSetToken = "http-set-token"

// newHTTPSet поднимает настоящий stateless-HTTP набор панели вокруг m.Server():
// тот же httplisten, что слушает набор в проде.
func newHTTPSet(t *testing.T, m *Manager) *httptest.Server {
	t.Helper()
	cfg := m.config()
	h, err := httplisten.New(cfg, m.Server(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatalf("httplisten.New: %v", err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

// postCall шлёт httpSetBody в набор; заголовки — как у клиента 2026-07-28.
func postCall(ctx context.Context, t *testing.T, ts *httptest.Server) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/mcp", strings.NewReader(httpSetBody))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "invoke_command")
	req.Header.Set("Authorization", "Bearer "+httpSetToken)
	return ts.Client().Do(req)
}

// Обрыв клиента до старта обязан отменить dial: без
// PropagateRequestCancellation контекст POST не доходит до обработчика, и
// подключение продолжается до connectTimeout, а инструмент выполняется уже
// после ухода клиента (RB1, живой сценарий панели). Здесь — настоящий
// StreamableHTTP-транспорт, а не заранее отменённый ctx в callTool.
func TestHTTPAbortDuringDialCancelsBeforeStart(t *testing.T) {
	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 0)
	rec.SetHistory(hist)

	cfg := reloadCfg(stdio("alpha"))
	cfg.Transport = &config.HTTPTransport{AuthToken: httpSetToken}
	m := New(cfg, "test", nil)
	m.Stats = rec
	defer m.Close()

	dialing := make(chan struct{})
	dialCanceled := make(chan struct{})
	var once sync.Once
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		once.Do(func() { close(dialing) })
		<-ctx.Done()
		close(dialCanceled)
		return nil, ctx.Err()
	}

	ts := newHTTPSet(t, m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{}, 1)
	go func() {
		res, err := postCall(ctx, t, ts)
		if err == nil {
			res.Body.Close()
		}
		done <- struct{}{}
	}()

	select {
	case <-dialing:
	case <-time.After(3 * time.Second):
		t.Fatal("вызов не дошёл до dial")
	}
	cancel()

	select {
	case <-dialCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("обрыв клиента не отменил dial: инструмент выполнится после ухода клиента")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP-вызов не вернулся после отмены")
	}

	// Несостоявшийся dial — не начатый вызов: ни строки журнала, ни сессии.
	time.Sleep(100 * time.Millisecond)
	if lines := rawHistory(t, dir); len(lines) != 0 {
		t.Fatalf("вызов попал в журнал до старта: %+v", lines)
	}
	if sessionOf(m.find("alpha")) != nil {
		t.Fatal("до старта инструмента сессия не должна появиться")
	}
}

// Начатый вызов обрыв клиента переживает: detachCall отвязывает его от
// контекста POST, и он доходит до своего ответа и журнала. Контроль к RB1:
// PropagateRequestCancellation не должен резать уже выполнившийся инструмент.
func TestHTTPAbortAfterStartKeepsCall(t *testing.T) {
	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 0)
	rec.SetHistory(hist)

	cfg := reloadCfg(stdio("alpha"))
	cfg.Transport = &config.HTTPTransport{AuthToken: httpSetToken}
	m := New(cfg, "test", nil)
	m.Stats = rec
	defer m.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	var once sync.Once
	slow := func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			close(finished)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "готово"}}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		srv := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		srv.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})}, slow)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil).Connect(ctx, ct, nil)
	}

	ts := newHTTPSet(t, m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{}, 1)
	go func() {
		res, err := postCall(ctx, t, ts)
		if err == nil {
			res.Body.Close()
		}
		done <- struct{}{}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("инструмент не стартовал")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP-вызов не вернулся после отмены")
	}
	// Уход клиента начатый вызов не трогает: инструмент заканчивается сам.
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("инструмент оборван обрывом клиента")
	}

	lines := waitHistory(t, dir, 1)
	if len(lines) != 1 {
		t.Fatalf("в журнале %d записей, want 1: %+v", len(lines), lines)
	}
	if lines[0].Server != "alpha" || lines[0].Tool != "slow" || lines[0].Failed {
		t.Fatalf("запись журнала = %+v", lines[0])
	}
}

// waitHistory ждёт появления want строк в сыром журнале: писатель истории
// асинхронный, а недописанная строка при чтении пропускается.
func waitHistory(t *testing.T, dir string, want int) []historyLine {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var out []historyLine
		paths, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
		if err != nil {
			t.Fatalf("glob journal: %v", err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read journal: %v", err)
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var l historyLine
				if json.Unmarshal([]byte(line), &l) == nil {
					out = append(out, l)
				}
			}
		}
		if len(out) >= want || time.Now().After(deadline) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}
