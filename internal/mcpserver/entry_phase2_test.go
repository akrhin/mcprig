package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuffer) waitContains(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(b.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("в логе нет %q:\n%s", want, b.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func paginatedUpstream(t *testing.T, toolCount int) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	t.Helper()
	return func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, &mcp.ServerOptions{PageSize: 1})
		for i := 0; i < toolCount; i++ {
			s.AddTool(&mcp.Tool{Name: fmt.Sprintf("tool_%02d", i), InputSchema: objectSchema(map[string]any{})},
				func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return nil, nil })
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, ct, nil)
	}
}

// Issue 1: сервер, отдающий больше maxPages страниц tools/list, не должен
// молча получить усечённый каталог как успех — ни в listAllTools, ни через
// list_commands (кэш сервера при этом не должен заполняться обрезком).
func TestPhase2ListAllToolsRejectsTruncatedCatalog(t *testing.T) {
	t.Run("exact maxPages succeeds", func(t *testing.T) {
		sess, err := paginatedUpstream(t, maxPages)(context.Background(), nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer sess.Close()
		tools, err := listAllTools(context.Background(), sess)
		if err != nil || len(tools) != maxPages {
			t.Fatalf("tools=%d err=%v, want %d tools", len(tools), err, maxPages)
		}
	})

	t.Run("maxPages plus one fails without caching", func(t *testing.T) {
		var dials int
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
			dials++
			return paginatedUpstream(t, maxPages+1)(ctx, srv)
		}
		defer m.Close()
		cs := clientFor(t, m.Server())

		res := call(t, cs, "list_commands", map[string]any{"server": "alpha"})
		if !res.IsError {
			t.Fatalf("обрезанный каталог отдан как успех: %s", resultText(t, res))
		}
		if text := resultText(t, res); !strings.Contains(text, "каталог неполон") || !strings.Contains(text, "alpha") {
			t.Fatalf("нет причины обрезки каталога: %q", text)
		}
		if cached := m.entries[0].cachedTools(); cached != nil {
			t.Fatalf("обрезанный каталог закэширован: %d инструментов", len(cached))
		}
	})
}

// MED: отмена пробы контекстом клиента не кэшируется как сбой на 15 с.
func TestPhase2StatusClientCancelNotCached(t *testing.T) {
	var dials int32
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	defer m.Close()
	e := m.entries[0]

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if ok, errText, unknown := m.status(ctx, e); !ok || errText != "" || !unknown {
		t.Fatalf("отменённая проба: got ok=%v err=%q unknown=%v, want unknown=true", ok, errText, unknown)
	}
	e.healthMu.Lock()
	h := e.health
	e.healthMu.Unlock()
	if !h.at.IsZero() {
		t.Fatalf("отмена клиентом закэширована: %+v", h)
	}

	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return upstream(ctx)
	}
	if ok, errText, unknown := m.status(context.Background(), e); !ok || errText != "" || unknown {
		t.Fatalf("после отмены сервер не восстановился: %v %q %v", ok, errText, unknown)
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("ожидалось 2 диала, got %d", n)
	}
}

// Issue 16: ошибки фонового закрытия сессий логируются, а не отбрасываются.
func TestPhase2CleanupCloseErrorLogged(t *testing.T) {
	closeErr := errors.New("close boom")
	newConn := func() (*Manager, *mcp.ClientSession) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		var logBuf lockedBuffer
		m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
			st, ct := mcp.NewInMemoryTransports()
			if _, err := s.Connect(context.Background(), st, nil); err != nil {
				return nil, err
			}
			return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).
				Connect(ctx, failingCloseTransport{Transport: ct, err: closeErr}, nil)
		}
		sess, err := m.dialSession(context.Background(), m.entries[0], m.entries[0].server())
		if err != nil {
			m.Close()
			t.Fatalf("dialSession: %v", err)
		}
		return m, sess
	}

	t.Run("resetIf logs close error", func(t *testing.T) {
		m, sess := newConn()
		defer m.Close()
		var logBuf lockedBuffer
		m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
		m.dropSessionIf(m.entries[0], sess)
		logBuf.waitContains(t, "close boom")
		if !strings.Contains(logBuf.String(), "level=WARN") {
			t.Fatalf("ожидался WARN: %s", logBuf.String())
		}
	})

	t.Run("retireSession logs close error", func(t *testing.T) {
		m, _ := newConn()
		defer m.Close()
		var logBuf lockedBuffer
		m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
		m.closing.Add(1)
		m.retireSession(m.entries[0])
		m.closing.Wait()
		logBuf.waitContains(t, "close boom")
	})

	t.Run("unloadIfIdle logs close error", func(t *testing.T) {
		m, _ := newConn()
		defer m.Close()
		var logBuf lockedBuffer
		m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
		if _, ok := m.entries[0].unloadIfIdle(time.Now().Add(time.Hour), 0); !ok {
			t.Fatal("простаивающий сервер не выгружен")
		}
		got := logBuf.String()
		if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "выгрузка по простою") || !strings.Contains(got, "close boom") {
			t.Fatalf("нет WARN об ошибке закрытия при выгрузке: %q", got)
		}
	})
}

type failingCloseTransport struct {
	mcp.Transport
	err error
}

type failingCloseConn struct {
	mcp.Connection
	err error
}

func (t failingCloseTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return failingCloseConn{Connection: c, err: t.err}, nil
}

func (c failingCloseConn) Close() error {
	_ = c.Connection.Close()
	return c.err
}

// Issue 14: ошибки разворота вложенных наборов видны в _meta.chainError,
// а не исчезают молча при depth:2.
func TestPhase2NestedErrorsSurfaced(t *testing.T) {
	t.Run("commandsFor depth 2 reports broken child", func(t *testing.T) {
		f := newNestedFixture(t)
		f.tools["ok"] = []nestedToolSpec{{name: "echo", required: []string{"text"}}}
		f.raw["broken"] = func(context.Context) (*mcp.ClientSession, error) {
			return nil, errors.New("ребёнок недоступен")
		}
		inner := newNestedInner(t, []*config.Server{stdio("ok"), stdio("broken")}, f)
		f.sets["infra"] = inner
		outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
		cs := clientFor(t, outer.Server())

		res := call(t, cs, "list_commands", map[string]any{"server": "infra", "depth": 2})
		if res.IsError {
			t.Fatalf("list_commands: %s", resultText(t, res))
		}
		cmds := nestedCmdsOf(t, res)
		foundOK := false
		for _, cmd := range cmds {
			if cmd.Server == "infra/ok" && cmd.Name == "echo" {
				foundOK = true
			}
		}
		if !foundOK {
			t.Fatalf("потерян каталог живого ребёнка: %+v", cmds)
		}
		meta, _ := json.Marshal(res.Meta)
		if !strings.Contains(string(meta), "infra/broken") || !strings.Contains(string(meta), "ребёнок недоступен") {
			t.Fatalf("ошибка ребёнка потеряна в _meta: %s", meta)
		}
	})

	t.Run("listServers depth 2 reports deep tree error", func(t *testing.T) {
		f := newNestedFixture(t)
		leaf := stdio("leaf")
		f.raw["leaf"] = func(context.Context) (*mcp.ClientSession, error) {
			return nestedSession("mcprig", []nestedToolSpec{
				{name: "list_servers", required: []string{"probe"}, handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					if strings.Contains(string(req.Params.Arguments), `"probe":true`) {
						return nestedError("deep tree boom"), nil
					}
					return nestedText(`{"servers":[]}`), nil
				}},
				{name: "invoke_command"},
			})
		}
		mid := newNestedInner(t, []*config.Server{leaf}, f)
		f.sets["mid"] = mid
		outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("mid")}}, f)
		cs := clientFor(t, outer.Server())

		res := call(t, cs, "list_servers", map[string]any{"server": "mid", "depth": 2, "probe": true})
		if res.IsError {
			t.Fatalf("list_servers: %s", resultText(t, res))
		}
		meta, _ := json.Marshal(res.Meta)
		if !strings.Contains(string(meta), "chainError") || !strings.Contains(string(meta), "deep tree boom") {
			t.Fatalf("глубокая ошибка дерева потеряна в _meta: %s", meta)
		}
		var out struct {
			Servers []nestedRow `json:"servers"`
		}
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("не JSON: %v", err)
		}
		if nestedRowNamed(out.Servers, "mid/leaf") == nil {
			t.Fatalf("потеряны строки живого уровня: %+v", out.Servers)
		}
	})
}
