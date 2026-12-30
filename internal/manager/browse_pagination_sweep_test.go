package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
)

type cursorLog struct {
	mu  sync.Mutex
	got map[string][]string
}

func (c *cursorLog) add(method, cursor string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.got == nil {
		c.got = map[string][]string{}
	}
	c.got[method] = append(c.got[method], cursor)
}

func (c *cursorLog) list(method string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.got[method]...)
}

// paginationSessionWith поднимает in-memory MCP-сервер, у которого листинг
// tools/resources/prompts целиком отдан функции list; setup регистрирует
// обработчики инструментов до подключения.
func paginationSessionWith(t *testing.T, list func(method, cursor string) (mcp.Result, error), setup func(*mcp.Server)) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "paged", Version: "0"}, nil)
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch params := req.GetParams().(type) {
			case *mcp.ListToolsParams:
				return list(method, params.Cursor)
			case *mcp.ListResourcesParams:
				return list(method, params.Cursor)
			case *mcp.ListPromptsParams:
				return list(method, params.Cursor)
			}
			return next(ctx, method, req)
		}
	})
	if setup != nil {
		setup(srv)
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

func paginationSession(t *testing.T, list func(method, cursor string) (mcp.Result, error)) *mcp.ClientSession {
	t.Helper()
	return paginationSessionWith(t, list, nil)
}

// twoPageCatalogSession отдаёт tool_b только на второй странице; вызов tool_b
// считает исполнения на настоящем обработчике апстрима.
func twoPageCatalogSession(t *testing.T, log *cursorLog) (*mcp.ClientSession, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	sess := paginationSessionWith(t, func(method, cursor string) (mcp.Result, error) {
		log.add(method, cursor)
		if cursor == "" {
			switch method {
			case "tools/list":
				return &mcp.ListToolsResult{
					Tools:      []*mcp.Tool{{Name: "tool_a", InputSchema: map[string]any{"type": "object"}}},
					NextCursor: "p2",
				}, nil
			case "resources/list":
				return &mcp.ListResourcesResult{
					Resources:  []*mcp.Resource{{URI: "res://a", Name: "res_a"}},
					NextCursor: "p2",
				}, nil
			case "prompts/list":
				return &mcp.ListPromptsResult{
					Prompts:    []*mcp.Prompt{{Name: "prompt_a"}},
					NextCursor: "p2",
				}, nil
			}
		}
		if cursor == "p2" {
			switch method {
			case "tools/list":
				return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_b", InputSchema: map[string]any{"type": "object"}}}}, nil
			case "resources/list":
				return &mcp.ListResourcesResult{Resources: []*mcp.Resource{{URI: "res://b", Name: "res_b"}}}, nil
			case "prompts/list":
				return &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{Name: "prompt_b"}}}, nil
			}
		}
		return nil, fmt.Errorf("неожиданный курсор %q для %s", cursor, method)
	}, func(srv *mcp.Server) {
		srv.AddTool(&mcp.Tool{Name: "tool_b", InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				calls.Add(1)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok-b"}}}, nil
			})
	})
	return sess, &calls
}

// fillView, toolForCall и probe видят все страницы каталога и запрашивают
// курсоры подряд: "" затем "p2", всего две страницы на каждый список.
func TestBrowseCatalogFollowsPagination(t *testing.T) {
	ctx := context.Background()
	log := &cursorLog{}
	sess, _ := twoPageCatalogSession(t, log)
	b := newBrowser(nil, "test", t.TempDir(), nil)
	view := &browseView{Server: "alpha", Tools: []browseTool{}, Resources: []browseResource{}, Prompts: []browsePrompt{}}
	byName, err := b.fillView(ctx, view, sess, nil)
	if err != nil {
		t.Fatalf("fillView: %v", err)
	}
	if len(view.Tools) != 2 || view.Tools[0].Name != "tool_a" || view.Tools[1].Name != "tool_b" {
		t.Fatalf("инструменты = %+v", view.Tools)
	}
	if len(view.Resources) != 2 || view.Resources[0].URI != "res://a" || view.Resources[1].URI != "res://b" {
		t.Fatalf("ресурсы = %+v", view.Resources)
	}
	if len(view.Prompts) != 2 || view.Prompts[0].Name != "prompt_a" || view.Prompts[1].Name != "prompt_b" {
		t.Fatalf("промпты = %+v", view.Prompts)
	}
	for _, name := range []string{"tool_a", "tool_b"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("byName без %s: %v", name, byName)
		}
	}
	for _, method := range []string{"tools/list", "resources/list", "prompts/list"} {
		if got := log.list(method); !slices.Equal(got, []string{"", "p2"}) {
			t.Fatalf("%s курсоры = %v, ожидалось [\"\" \"p2\"]", method, got)
		}
	}

	// Промах кэша карантина перечитывает весь каталог и находит инструмент
	// второй страницы.
	s := &browseSession{server: "alpha", sess: sess, tools: map[string]*mcp.Tool{}}
	tool, err := b.toolForCall(ctx, s, "tool_b")
	if err != nil {
		t.Fatalf("toolForCall второй страницы: %v", err)
	}
	if tool == nil || tool.Name != "tool_b" {
		t.Fatalf("toolForCall вернул %+v", tool)
	}
	if got := log.list("tools/list"); !slices.Equal(got, []string{"", "p2", "", "p2"}) {
		t.Fatalf("tools/list курсоры = %v", got)
	}

	probeLog := &cursorLog{}
	probeSess, _ := twoPageCatalogSession(t, probeLog)
	m := &Manager{sec: &Secrets{}, version: "test", connect: func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return probeSess, nil
	}}
	res := m.probeServer(ctx, &config.Server{Name: "alpha", Transport: config.TransportStdio, Command: []string{"/bin/true"}})
	if !res.OK {
		t.Fatalf("probe не ок: %+v", res)
	}
	if !slices.Equal(res.Tools, []string{"tool_a", "tool_b"}) {
		t.Fatalf("probe tools = %v", res.Tools)
	}
	if got := probeLog.list("tools/list"); !slices.Equal(got, []string{"", "p2"}) {
		t.Fatalf("probe курсоры = %v", got)
	}
}

func loopCursorSession(t *testing.T, mode string, log *cursorLog) *mcp.ClientSession {
	return paginationSession(t, func(method, cursor string) (mcp.Result, error) {
		log.add(method, cursor)
		var next string
		switch mode {
		case "repeat":
			next = "p1"
		case "cycle":
			if cursor == "" || cursor == "p2" {
				next = "p1"
			} else {
				next = "p2"
			}
		case "unique":
			n := 1
			if cursor != "" {
				if _, err := fmt.Sscanf(cursor, "p%d", &n); err != nil {
					return nil, fmt.Errorf("курсор %q: %w", cursor, err)
				}
				n++
			}
			next = fmt.Sprintf("p%d", n)
		}
		switch method {
		case "tools/list":
			return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "t_" + cursor}}, NextCursor: next}, nil
		case "resources/list":
			return &mcp.ListResourcesResult{Resources: []*mcp.Resource{{URI: "res://" + cursor}}, NextCursor: next}, nil
		case "prompts/list":
			return &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{Name: "p_" + cursor}}, NextCursor: next}, nil
		}
		return nil, fmt.Errorf("неожиданный метод %s", method)
	})
}

var browseListMethods = []string{"tools/list", "resources/list", "prompts/list"}

// browseListCount вызывает хелпер листинга и сообщает, вернул ли он какой-либо
// результат: при ошибке частичный каталог недопустим.
func browseListCount(ctx context.Context, sess *mcp.ClientSession, method string) (items int, hasResult bool, err error) {
	switch method {
	case "tools/list":
		out, err := listAllBrowseTools(ctx, sess, nil)
		return len(out), out != nil, err
	case "resources/list":
		out, err := listAllBrowseResources(ctx, sess, nil)
		return len(out), out != nil, err
	default:
		out, err := listAllBrowsePrompts(ctx, sess, nil)
		return len(out), out != nil, err
	}
}

// pageTwoErrorSession: первая страница failMethod отдаёт nextCursor "p2",
// вторая отвечает fail; остальные методы пусты.
func pageTwoErrorSession(t *testing.T, log *cursorLog, failMethod string, fail error) *mcp.ClientSession {
	t.Helper()
	return paginationSession(t, func(method, cursor string) (mcp.Result, error) {
		log.add(method, cursor)
		if cursor == "" {
			switch method {
			case "tools/list":
				if method == failMethod {
					return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: "p2"}, nil
				}
				return &mcp.ListToolsResult{}, nil
			case "resources/list":
				if method == failMethod {
					return &mcp.ListResourcesResult{Resources: []*mcp.Resource{{URI: "res://a", Name: "res_a"}}, NextCursor: "p2"}, nil
				}
				return &mcp.ListResourcesResult{}, nil
			case "prompts/list":
				if method == failMethod {
					return &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{Name: "prompt_a"}}, NextCursor: "p2"}, nil
				}
				return &mcp.ListPromptsResult{}, nil
			}
		}
		if cursor == "p2" && method == failMethod {
			return nil, fail
		}
		return nil, fmt.Errorf("неожиданный курсор %q для %s", cursor, method)
	})
}

// Зациклившийся курсор — ошибка за конечное число запросов, а не полноценный
// каталог и не бесконечный цикл. Предел maxPages тоже даёт ошибку.
func TestBrowseCatalogPaginationLoopFails(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		mode    string
		wantReq int
	}{
		{"repeat", 2},
		{"cycle", 3},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			for _, method := range browseListMethods {
				log := &cursorLog{}
				sess := loopCursorSession(t, tc.mode, log)
				items, hasResult, err := browseListCount(ctx, sess, method)
				if err == nil || items != 0 || hasResult {
					t.Fatalf("%s: повтор курсора проглочен: items=%d has=%v err=%v", method, items, hasResult, err)
				}
				if !strings.Contains(err.Error(), "курсор") {
					t.Fatalf("%s: нет причины повтора курсора: %v", method, err)
				}
				if got := len(log.list(method)); got != tc.wantReq || got > maxPages {
					t.Fatalf("%s: запросов %d, ожидалось %d (<= %d)", method, got, tc.wantReq, maxPages)
				}
			}
		})
	}

	t.Run("fillView", func(t *testing.T) {
		log := &cursorLog{}
		sess := loopCursorSession(t, "repeat", log)
		b := newBrowser(nil, "test", "", nil)
		view := &browseView{Server: "alpha", Tools: []browseTool{}, Resources: []browseResource{}, Prompts: []browsePrompt{}}
		byName, err := b.fillView(ctx, view, sess, func() []string { return []string{"secret"} })
		if err == nil || byName != nil {
			t.Fatalf("fillView проглотил повтор курсора: byName=%v err=%v", byName, err)
		}
		if !strings.Contains(err.Error(), "курсор") {
			t.Fatalf("fillView без причины: %v", err)
		}
		for _, method := range browseListMethods {
			if got := len(log.list(method)); got != 2 || got > maxPages {
				t.Fatalf("%s: запросов %d", method, got)
			}
		}
	})

	t.Run("probe", func(t *testing.T) {
		log := &cursorLog{}
		sess := loopCursorSession(t, "repeat", log)
		m := &Manager{sec: &Secrets{}, version: "test", connect: func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return sess, nil
		}}
		res := m.probeServer(ctx, &config.Server{Name: "alpha", Transport: config.TransportStdio, Command: []string{"/bin/true"}})
		if res.OK || res.Error == "" {
			t.Fatalf("probe проглотил повтор курсора: %+v", res)
		}
		if !strings.Contains(res.Error, "курсор") {
			t.Fatalf("probe без причины: %q", res.Error)
		}
		if res.Tools == nil || len(res.Tools) != 0 {
			t.Fatalf("probe отдал частичный каталог: %+v", res.Tools)
		}
		if got := len(log.list("tools/list")); got != 2 || got > maxPages {
			t.Fatalf("tools/list запросов %d", got)
		}
	})

	t.Run("unique cap", func(t *testing.T) {
		for _, method := range browseListMethods {
			t.Run(method, func(t *testing.T) {
				log := &cursorLog{}
				sess := loopCursorSession(t, "unique", log)
				items, hasResult, err := browseListCount(ctx, sess, method)
				if err == nil || items != 0 || hasResult {
					t.Fatalf("%s: каталог длиннее maxPages не отвергнут: items=%d has=%v err=%v", method, items, hasResult, err)
				}
				if !strings.Contains(err.Error(), "больше") || !strings.Contains(err.Error(), fmt.Sprint(maxPages)) || !strings.Contains(err.Error(), "страниц") {
					t.Fatalf("%s: ошибка о пределе невнятна: %v", method, err)
				}
				if got := len(log.list(method)); got != maxPages {
					t.Fatalf("%s: запросов %d, ожидалось ровно %d", method, got, maxPages)
				}
			})
		}
	})

	t.Run("method not found on later page", func(t *testing.T) {
		for _, method := range browseListMethods {
			t.Run(method, func(t *testing.T) {
				log := &cursorLog{}
				fail := &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not implemented"}
				sess := pageTwoErrorSession(t, log, method, fail)
				items, hasResult, err := browseListCount(ctx, sess, method)
				if err == nil || items != 0 || hasResult {
					t.Fatalf("%s: method not found на второй странице принят за пустой каталог: items=%d has=%v err=%v", method, items, hasResult, err)
				}
				if got := log.list(method); !slices.Equal(got, []string{"", "p2"}) {
					t.Fatalf("%s: курсоры %v, ждали [\"\" \"p2\"]", method, got)
				}
				b := newBrowser(nil, "test", "", nil)
				view := &browseView{Server: "alpha", Tools: []browseTool{}, Resources: []browseResource{}, Prompts: []browsePrompt{}}
				if byName, ferr := b.fillView(ctx, view, sess, nil); ferr == nil || byName != nil {
					t.Fatalf("%s: fillView принял method not found на второй странице за пустой каталог: byName=%v err=%v", method, byName, ferr)
				}
			})
		}
	})

	t.Run("upstream error on later page", func(t *testing.T) {
		for _, method := range browseListMethods {
			t.Run(method, func(t *testing.T) {
				log := &cursorLog{}
				fail := errors.New("upstream page 2 failed")
				sess := pageTwoErrorSession(t, log, method, fail)
				items, hasResult, err := browseListCount(ctx, sess, method)
				if err == nil || items != 0 || hasResult {
					t.Fatalf("%s: ошибка второй страницы проглочена: items=%d has=%v err=%v", method, items, hasResult, err)
				}
				if !strings.Contains(err.Error(), "страница 2") || !strings.Contains(err.Error(), fail.Error()) {
					t.Fatalf("%s: ошибка страницы 2 невнятна: %v", method, err)
				}
				if got := log.list(method); !slices.Equal(got, []string{"", "p2"}) {
					t.Fatalf("%s: курсоры %v, ждали [\"\" \"p2\"]", method, got)
				}
			})
		}
	})
}

// Слишком длинный nextCursor отвергается сразу: не уходит в следующий запрос
// и не попадает в текст ошибки.
func TestBrowseCatalogRejectsLongNextCursor(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("x", 5000)
	for _, method := range browseListMethods {
		t.Run(method, func(t *testing.T) {
			log := &cursorLog{}
			sess := paginationSession(t, func(m, cursor string) (mcp.Result, error) {
				log.add(m, cursor)
				switch m {
				case "tools/list":
					return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: long}, nil
				case "resources/list":
					return &mcp.ListResourcesResult{Resources: []*mcp.Resource{{URI: "res://a"}}, NextCursor: long}, nil
				case "prompts/list":
					return &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{Name: "prompt_a"}}, NextCursor: long}, nil
				}
				return nil, fmt.Errorf("неожиданный метод %s", m)
			})
			items, hasResult, err := browseListCount(ctx, sess, method)
			if err == nil || items != 0 || hasResult {
				t.Fatalf("%s: длинный курсор принят: items=%d has=%v err=%v", method, items, hasResult, err)
			}
			if !strings.Contains(err.Error(), "слишком длинный nextCursor") || !strings.Contains(err.Error(), fmt.Sprint(maxBrowseCursorLen)) {
				t.Fatalf("%s: ошибка не о длине курсора: %v", method, err)
			}
			if got := log.list(method); !slices.Equal(got, []string{""}) {
				t.Fatalf("%s: запросов %d, длинный курсор ушёл в следующий запрос", method, len(got))
			}
			if len(err.Error()) >= 400 {
				t.Fatalf("%s: текст ошибки раздут (%d байт): %v", method, len(err.Error()), err)
			}
			if strings.Contains(err.Error(), strings.Repeat("x", 100)) {
				t.Fatalf("%s: курсор попал в текст ошибки", method)
			}
		})
	}
}

// Повтор длинного UTF-8 курсора обрезается по рунам: эхо в ошибке не рвёт
// символ и не раздувает текст.
func TestBrowseCatalogShortCursorEcho(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("к", 200)
	for _, method := range browseListMethods {
		t.Run(method, func(t *testing.T) {
			log := &cursorLog{}
			sess := paginationSession(t, func(m, cursor string) (mcp.Result, error) {
				log.add(m, cursor)
				switch m {
				case "tools/list":
					return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: long}, nil
				case "resources/list":
					return &mcp.ListResourcesResult{Resources: []*mcp.Resource{{URI: "res://a"}}, NextCursor: long}, nil
				case "prompts/list":
					return &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{Name: "prompt_a"}}, NextCursor: long}, nil
				}
				return nil, fmt.Errorf("неожиданный метод %s", m)
			})
			items, hasResult, err := browseListCount(ctx, sess, method)
			if err == nil || items != 0 || hasResult {
				t.Fatalf("%s: повтор длинного курсора проглочен: items=%d has=%v err=%v", method, items, hasResult, err)
			}
			text := err.Error()
			if !strings.Contains(text, "курсор") || !strings.Contains(text, "…") {
				t.Fatalf("%s: нет обрезанного курсора в ошибке: %v", method, err)
			}
			if !utf8.ValidString(text) {
				t.Fatalf("%s: эхо курсора порвало UTF-8: %q", method, text)
			}
			if strings.Contains(text, strings.Repeat("к", 65)) {
				t.Fatalf("%s: длинный курсор не обрезан: %v", method, err)
			}
			if len(text) >= 400 {
				t.Fatalf("%s: текст ошибки раздут (%d байт)", method, len(text))
			}
			if got := log.list(method); len(got) != 2 {
				t.Fatalf("%s: запросов %d, ждали 2 (\"\" и длинный курсор)", method, len(got))
			}
		})
	}
}

// Вызов инструмента, который есть только на второй странице каталога: browse
// перечитывает страницы, находит дескриптор и правда исполняет tool_b.
func TestBrowseCallToolFindsToolOnSecondPage(t *testing.T) {
	ctx := context.Background()
	log := &cursorLog{}
	sess, calls := twoPageCatalogSession(t, log)
	b := newBrowser(nil, "test", t.TempDir(), nil)
	b.items["s1"] = &browseSession{
		view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "alpha",
		tools: map[string]*mcp.Tool{},
	}
	res, err := b.callTool(ctx, "s1", "tool_b", nil)
	if errors.Is(err, errBrowseNoDescriptor) {
		t.Fatalf("tool_b со второй страницы отвергнут: %v", err)
	}
	if err != nil {
		t.Fatalf("callTool tool_b: %v", err)
	}
	out, ok := res.(*mcp.CallToolResult)
	if !ok || len(out.Content) == 0 {
		t.Fatalf("результат не CallToolResult: %T", res)
	}
	if text, _ := out.Content[0].(*mcp.TextContent); text == nil || !strings.Contains(text.Text, "ok-b") {
		t.Fatalf("результат tool_b = %v", out.Content[0])
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("tool_b исполнен %d раз, ждали 1", got)
	}
	if got := log.list("tools/list"); !slices.Equal(got, []string{"", "p2"}) {
		t.Fatalf("tools/list курсоры = %v, ожидалось [\"\" \"p2\"]", got)
	}
}

// Ошибка перечитывания каталога в toolForCall маскирует секреты сервера:
// апстрим может повторить токен в тексте ошибки или в курсоре.
func TestBrowseCallToolScrubsCatalogError(t *testing.T) {
	ctx := context.Background()
	secret := strings.Join([]string{"pr161", "scrub", "catalog", "9f4c"}, "-")
	expanded := &config.Server{Name: "alpha", Env: map[string]string{"API_TOKEN": secret}}
	inv := newPanelSecretInventory(expanded, "", nil)
	if !slices.Contains(inv.secrets(), secret) {
		t.Fatalf("секрет не попал в инвентарь маски: %v", inv.secrets())
	}
	for _, tc := range []struct {
		name string
		list func(method, cursor string) (mcp.Result, error)
	}{
		{
			name: "upstream error on page 2",
			list: func(method, cursor string) (mcp.Result, error) {
				if cursor == "" {
					return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: "p2"}, nil
				}
				return nil, fmt.Errorf("upstream rejected token %s", secret)
			},
		},
		{
			name: "repeated cursor contains secret",
			list: func(method, cursor string) (mcp.Result, error) {
				return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: "cursor-" + secret}, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess := paginationSession(t, tc.list)
			b := newBrowser(nil, "test", t.TempDir(), nil)
			b.items["s1"] = &browseSession{
				view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "alpha",
				tools: map[string]*mcp.Tool{}, inv: inv,
			}
			_, err := b.callTool(ctx, "s1", "tool_a", nil)
			if !errors.Is(err, errBrowseQuarantineUnknown) {
				t.Fatalf("ошибка каталога не обёрнута sentinel'ом: %v", err)
			}
			if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "***") {
				t.Fatalf("секрет утёк в ошибку перечитывания каталога: %v", err)
			}
		})
	}
}

// Длинный секрет (>120 символов) в повторяющемся nextCursor маскируется ДО
// shortCursor: иначе первые 64 руны токена ушли бы в ошибку toolForCall/probe.
func TestBrowseCatalogScrubsLongCursorSecret(t *testing.T) {
	ctx := context.Background()
	secret := "sec-" + strings.Repeat("A9", 60)
	srv := &config.Server{
		Name: "alpha", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Env: map[string]string{"API_TOKEN": secret},
	}
	inv := newPanelSecretInventory(srv, "", nil)
	if !slices.Contains(inv.secrets(), secret) {
		t.Fatalf("секрет не попал в инвентарь маски: %v", inv.secrets())
	}
	list := func(method, cursor string) (mcp.Result, error) {
		if method == "tools/list" {
			return &mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: "tool_a"}}, NextCursor: secret}, nil
		}
		return nil, fmt.Errorf("неожиданный метод %s", method)
	}

	t.Run("toolForCall", func(t *testing.T) {
		sess := paginationSession(t, list)
		b := newBrowser(nil, "test", t.TempDir(), nil)
		b.items["s1"] = &browseSession{
			view: &browseView{ID: "s1"}, sess: sess, used: time.Now(), server: "alpha",
			tools: map[string]*mcp.Tool{}, inv: inv,
		}
		_, err := b.callTool(ctx, "s1", "tool_a", nil)
		if !errors.Is(err, errBrowseQuarantineUnknown) {
			t.Fatalf("ошибка каталога не обёрнута sentinel'ом: %v", err)
		}
		if strings.Contains(err.Error(), secret[:40]) || !strings.Contains(err.Error(), "***") {
			t.Fatalf("секрет утёк через эхо курсора: %v", err)
		}
	})

	t.Run("probe", func(t *testing.T) {
		sess := paginationSession(t, list)
		m := &Manager{sec: &Secrets{}, version: "test", connect: func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return sess, nil
		}}
		res := m.probeServer(ctx, srv)
		if res.OK || res.Error == "" {
			t.Fatalf("probe проглотил повтор курсора: %+v", res)
		}
		if strings.Contains(res.Error, secret[:40]) || !strings.Contains(res.Error, "***") {
			t.Fatalf("секрет утёк в ошибку probe: %q", res.Error)
		}
	})
}

// sweep закрывает только просроченные сессии без активных ссылок; свежие и
// занятые вызовом остаются в карте.
func TestBrowseSweepClosesOnlyExpiredIdle(t *testing.T) {
	var oldCloses, freshCloses, busyCloses atomic.Int32
	oldSess := browsePhase2Session(t, nil, &oldCloses)
	freshSess := browsePhase2Session(t, nil, &freshCloses)
	busySess := browsePhase2Session(t, nil, &busyCloses)

	b := newBrowser(nil, "test", "", nil)
	old := &browseSession{view: &browseView{ID: "old"}, sess: oldSess, used: time.Now().Add(-browseTTL - time.Minute), server: "alpha"}
	fresh := &browseSession{view: &browseView{ID: "fresh"}, sess: freshSess, used: time.Now(), server: "alpha"}
	busy := &browseSession{view: &browseView{ID: "busy"}, sess: busySess, used: time.Now().Add(-browseTTL - time.Minute), refs: 1, server: "alpha"}
	b.items["old"], b.items["fresh"], b.items["busy"] = old, fresh, busy

	b.sweep()

	deadline := time.Now().Add(2 * time.Second)
	for oldCloses.Load() == 0 {
		if !time.Now().Before(deadline) {
			t.Fatal("sweep не закрыл просроченную сессию")
		}
		time.Sleep(time.Millisecond)
	}
	if got := oldCloses.Load(); got != 1 {
		t.Fatalf("закрытий старой сессии %d, ожидалось 1", got)
	}
	if freshCloses.Load() != 0 || busyCloses.Load() != 0 {
		t.Fatalf("закрыта чужая сессия: fresh=%d busy=%d", freshCloses.Load(), busyCloses.Load())
	}

	b.mu.Lock()
	_, oldIn := b.items["old"]
	_, freshIn := b.items["fresh"]
	_, busyIn := b.items["busy"]
	oldClosing, freshClosing, busyClosing, busyRefs := old.closing, fresh.closing, busy.closing, busy.refs
	b.mu.Unlock()
	if oldIn || !oldClosing {
		t.Fatalf("старая сессия: в карте=%v closing=%v", oldIn, oldClosing)
	}
	if !freshIn || freshClosing {
		t.Fatalf("свежая сессия: в карте=%v closing=%v", freshIn, freshClosing)
	}
	if !busyIn || busyClosing || busyRefs != 1 {
		t.Fatalf("занятая сессия: в карте=%v closing=%v refs=%d", busyIn, busyClosing, busyRefs)
	}
}

// Фоновый тикер здоровья (30 с в бою) заодно убирает просроченные сессии
// browse, не дожидаясь следующего открытия.
func TestHealthLoopSweepsExpiredBrowseSessions(t *testing.T) {
	m, err := New(Options{
		DataDir:     t.TempDir(),
		Version:     "test",
		CLIPath:     fakeBin,
		Auth:        AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		healthEvery: 10 * time.Millisecond,
		probe:       func(context.Context, *registry.Set) setHealth { return setHealth{} },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	b := m.browse
	stale := &browseSession{view: &browseView{ID: "stale"}, used: time.Now().Add(-browseTTL - time.Minute), server: "alpha"}
	fresh := &browseSession{view: &browseView{ID: "fresh"}, used: time.Now(), server: "alpha"}
	b.mu.Lock()
	b.items["stale"], b.items["fresh"] = stale, fresh
	b.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for {
		b.mu.Lock()
		_, staleIn := b.items["stale"]
		_, freshIn := b.items["fresh"]
		staleClosing := stale.closing
		b.mu.Unlock()
		if !staleIn {
			if !staleClosing {
				t.Fatal("фоновая уборка не пометила сессию closing")
			}
			if !freshIn {
				t.Fatal("фоновая уборка тронула свежую сессию")
			}
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatal("фоновый цикл не убрал просроченную сессию browse за 2 с")
		}
		time.Sleep(2 * time.Millisecond)
	}

	m.Close()
	select {
	case <-m.healthDone:
	default:
		t.Fatal("фоновый цикл здоровья не остановлен")
	}
}

func browseRaceSession() (*mcp.ClientSession, error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "race", Version: "0"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), ct, nil)
}

// Открытие, lookup/release, close и sweep в параллели не рвут карту и не
// проходят по закрытым сессиям.
func TestBrowseConcurrentOpenLookupReleaseSweep(t *testing.T) {
	prev := browseConnect
	browseConnect = func(context.Context, string, *Secrets, string, []*registry.Set, *config.Server) (*mcp.ClientSession, error) {
		return browseRaceSession()
	}
	t.Cleanup(func() { browseConnect = prev })

	b := newBrowser(nil, "test", "", nil)
	var mu sync.Mutex
	var firstErr error
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				view, err := b.open(context.Background(), &config.Server{Name: "race", Command: []string{"/bin/true"}})
				if err != nil {
					if !errors.Is(err, errBrowseLimit) {
						fail(fmt.Errorf("open: %w", err))
					}
					continue
				}
				if s, lerr := b.lookup(view.ID); lerr == nil {
					b.release(s)
				}
				if _, gerr := b.get(view.ID); gerr != nil && !errors.Is(gerr, errBrowseGone) {
					fail(fmt.Errorf("get: %w", gerr))
				}
				if i%3 == 0 {
					b.close(view.ID)
				}
			}
		}()
	}
	for w := 0; w < 2; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				id := fmt.Sprintf("stale-%d-%d", w, i)
				b.mu.Lock()
				b.items[id] = &browseSession{view: &browseView{ID: id}, used: time.Now().Add(-2 * browseTTL), server: "race"}
				b.mu.Unlock()
				b.sweep()
				if s, lerr := b.lookup(id); lerr == nil {
					b.release(s)
				}
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		t.Fatal(firstErr)
	}
	var problem string
	b.mu.Lock()
	if len(b.items) > browseMax {
		problem = fmt.Sprintf("в карте %d сессий при пределе %d", len(b.items), browseMax)
	}
	for id, s := range b.items {
		if s == nil || s.view == nil || s.closing || s.refs < 0 {
			problem = fmt.Sprintf("сессия %q повреждена: %+v", id, s)
			break
		}
	}
	b.mu.Unlock()
	if problem != "" {
		t.Fatal(problem)
	}
	if !b.closeAll(context.Background()) {
		t.Fatal("closeAll не закрыл сессии за отведённое время")
	}
	b.mu.Lock()
	left := len(b.items)
	b.mu.Unlock()
	if left != 0 {
		t.Fatalf("после closeAll в карте %d сессий", left)
	}
}
