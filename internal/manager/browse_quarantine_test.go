package manager

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/toollock"
)

// quarantineSession — настоящая MCP-сессия в памяти: один инструмент read_all,
// который считает вызовы. Сессия нужна, чтобы проверить перечитывание каталога.
func quarantineSession(t *testing.T, calls *atomic.Int32) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "read_all", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "read_all ok"}}}, nil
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
	return sess
}

// quarantineBrowser — браузер с включённым карантином (dataDir) и сессией,
// чей кэш дескрипторов задаёт тест.
func quarantineBrowser(t *testing.T, sess *mcp.ClientSession, tools map[string]*mcp.Tool) *browser {
	t.Helper()
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "sets"), 0o700); err != nil {
		t.Fatal(err)
	}
	b := newBrowser(nil, "test", dataDir, nil)
	b.items["s1"] = &browseSession{
		view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "alpha", tools: tools,
	}
	return b
}

// Промах кэша не открывает обход: каталог перечитывается один раз, найденный
// дескриптор проходит карантин, а отсутствующий в каталоге вызов отклоняется.
func TestBrowseQuarantineRefetchesMissingDescriptor(t *testing.T) {
	var calls atomic.Int32
	sess := quarantineSession(t, &calls)
	// Кэш снят до появления read_all: в снимке только чужой инструмент.
	b := quarantineBrowser(t, sess, map[string]*mcp.Tool{
		"danger_rm": {Name: "danger_rm", InputSchema: map[string]any{"type": "object"}},
	})

	res, err := b.callTool(context.Background(), "s1", "read_all", nil)
	if err != nil {
		t.Fatalf("инструмент из перечитанного каталога отвергнут: %v", err)
	}
	if out, ok := res.(*mcp.CallToolResult); !ok || len(out.Content) == 0 {
		t.Fatalf("результат не CallToolResult: %T", res)
	}
	if calls.Load() != 1 {
		t.Fatalf("вызовов read_all = %d, ждали 1", calls.Load())
	}

	_, err = b.callTool(context.Background(), "s1", "ghost", nil)
	if !errors.Is(err, errBrowseNoDescriptor) {
		t.Fatalf("неизвестный инструмент не отвергнут: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("вызов ушёл в сервер: %d", calls.Load())
	}
}

// Зависший tools/list не держит вызов дольше общего предела: перечитывание
// каталога идёт под тем же browseCallLimit, что и остальные вызовы, а не под
// контекстом запроса. По пределу возвращается ошибка, а toolsMu свободен.
func TestBrowseToolRefetchBoundedByCallLimit(t *testing.T) {
	old := browseCallLimit
	browseCallLimit = 50 * time.Millisecond
	t.Cleanup(func() { browseCallLimit = old })

	var calls atomic.Int32
	srv := mcp.NewServer(&mcp.Implementation{Name: "slow", Version: "0"}, nil)
	// tools/list отвечает заметно позже предела: без своего таймаута клиент
	// ждал бы его до конца запроса.
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				time.Sleep(500 * time.Millisecond)
			}
			return next(ctx, method, req)
		}
	})
	srv.AddTool(&mcp.Tool{Name: "read_all", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "read_all ok"}}}, nil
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
	b := quarantineBrowser(t, sess, map[string]*mcp.Tool{})

	start := time.Now()
	_, err = b.callTool(context.Background(), "s1", "read_all", nil)
	elapsed := time.Since(start)
	if !errors.Is(err, errBrowseQuarantineUnknown) {
		t.Fatalf("зависший каталог не отклонён: %v", err)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("перечитывание каталога шло %v при пределе %v", elapsed, browseCallLimit)
	}
	if calls.Load() != 0 {
		t.Fatalf("вызов ушёл в сервер без дескриптора: %d", calls.Load())
	}
	s := b.items["s1"]
	if !s.toolsMu.TryLock() {
		t.Fatal("toolsMu остался занят после возврата")
	}
	s.toolsMu.Unlock()
}

// Отсутствие инструмента в каталоге — политический отказ, а не сбой апстрима:
// 403, как у permissions и карантина, а не 502.
func TestBrowseCallMissingDescriptorIsForbidden(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	var calls atomic.Int32
	sess := quarantineSession(t, &calls)
	b := quarantineBrowser(t, sess, map[string]*mcp.Tool{})
	const id = "0123456789abcdef"
	b.items[id] = b.items["s1"]
	delete(b.items, "s1")
	e.m.browse = b

	w := e.do(t, http.MethodPost, "/api/browse/"+id+"/tool", map[string]any{"name": "ghost"})
	status(t, w, http.StatusForbidden)
	if body := w.Body.String(); !strings.Contains(body, "отсутствует в каталоге") {
		t.Fatalf("в 403 нет причины: %s", body)
	}
	if calls.Load() != 0 {
		t.Fatalf("вызов ушёл в сервер: %d", calls.Load())
	}
}

// Непрочитанный каталог наборов — отказ, а не «одобрений нет»: иначе карантин
// обходится сбоем файловой системы.
func TestBrowseQuarantineFailsClosedOnReadDirError(t *testing.T) {
	var calls atomic.Int32
	sess := quarantineSession(t, &calls)
	b := quarantineBrowser(t, sess, map[string]*mcp.Tool{
		"read_all": {Name: "read_all", InputSchema: map[string]any{"type": "object"}},
	})
	// sets — файл: os.ReadDir отдаёт ENOTDIR.
	if err := os.RemoveAll(filepath.Join(b.dataDir, "sets")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dataDir, "sets"), []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &captureHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	_, err := b.callTool(context.Background(), "s1", "read_all", nil)
	if !errors.Is(err, errBrowseQuarantined) || !strings.Contains(err.Error(), "каталог наборов не прочитан") {
		t.Fatalf("сбой ReadDir не отклонён: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("вызов ушёл в сервер при неизвестном карантине: %d", calls.Load())
	}
	if _, n := h.find("карантин: каталог наборов не прочитан — вызов отклонён"); n != 1 {
		t.Fatalf("строк журнала об отказе = %d, ждали 1", n)
	}
}

// Непрочитанный файл одобрений — тот же отказ: битый или недоступный файл не
// даёт отличить одобренный дескриптор от подменённого.
func TestBrowseQuarantineFailsClosedOnReadFileError(t *testing.T) {
	var calls atomic.Int32
	sess := quarantineSession(t, &calls)
	b := quarantineBrowser(t, sess, map[string]*mcp.Tool{
		"read_all": {Name: "read_all", InputSchema: map[string]any{"type": "object"}},
	})
	// tools.lock.json — каталог: os.ReadFile отдаёт EISDIR.
	if err := os.MkdirAll(toollock.Path(b.dataDir, "s1"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &captureHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	_, err := b.callTool(context.Background(), "s1", "read_all", nil)
	if !errors.Is(err, errBrowseQuarantined) || !strings.Contains(err.Error(), "файл одобрений не прочитан") {
		t.Fatalf("сбой ReadFile не отклонён: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("вызов ушёл в сервер при неизвестном карантине: %d", calls.Load())
	}
	if _, n := h.find("карантин: файл одобрений не прочитан — вызов отклонён"); n != 1 {
		t.Fatalf("строк журнала об отказе = %d, ждали 1", n)
	}
}
