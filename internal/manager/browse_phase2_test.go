package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
)

// failingCloseTransport оборачивает настоящую in-memory сессию так, что её
// ClientSession.Close возвращает заданную ошибку транспорта.
type failingCloseTransport struct {
	mcp.Transport
	err    error
	closes *atomic.Int32
}

type failingCloseConn struct {
	mcp.Connection
	err    error
	closes *atomic.Int32
}

func (t failingCloseTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &failingCloseConn{Connection: conn, err: t.err, closes: t.closes}, nil
}

func (c *failingCloseConn) Close() error {
	err := c.Connection.Close()
	if c.closes != nil {
		c.closes.Add(1)
	}
	if err != nil {
		return err
	}
	return c.err
}

// browsePhase2Session поднимает MCP-сессию в памяти с управляемым исходом Close.
func browsePhase2Session(t *testing.T, closeErr error, closes *atomic.Int32) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "phase2", Version: "0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "echo", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(
		context.Background(), failingCloseTransport{Transport: ct, err: closeErr, closes: closes}, nil,
	)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// При 8 занятых сессиях (refs > 0) девятый browse.open отклоняется, новая
// сессия закрывается, а карта не перерастает browseMax. После освобождения
// одной сессии самая старая вытесняется штатно.
func TestPhase2BrowseOpenAllBusyRejected(t *testing.T) {
	var closes, connects atomic.Int32
	busySess := browsePhase2Session(t, nil, nil)
	prev := browseConnect
	browseConnect = func(context.Context, string, *Secrets, string, []*registry.Set, *config.Server) (*mcp.ClientSession, error) {
		connects.Add(1)
		return browsePhase2Session(t, nil, &closes), nil
	}
	t.Cleanup(func() { browseConnect = prev })

	b := newBrowser(nil, "test", "", nil)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < browseMax; i++ {
		id := strings.Repeat("a", 15) + string(rune('0'+i))
		b.items[id] = &browseSession{
			view:   &browseView{ID: id},
			sess:   busySess,
			used:   base.Add(time.Duration(i) * time.Minute),
			server: "alpha",
			refs:   1,
		}
	}

	_, err := b.open(context.Background(), &config.Server{Name: "alpha", Command: []string{"/bin/true"}})
	if !errors.Is(err, errBrowseLimit) {
		t.Fatalf("ожидалась errBrowseLimit, получено %v", err)
	}
	if got := len(b.items); got != browseMax {
		t.Fatalf("после отказа сессий %d, ожидалось %d", got, browseMax)
	}
	if connects.Load() != 0 || closes.Load() != 0 {
		t.Fatalf("отказ при 8 занятых поднимал сессию: connects=%d closes=%d", connects.Load(), closes.Load())
	}

	// Освобождаем самую старую сессию: open обязан вытеснить её, а не отказать.
	oldestID := strings.Repeat("a", 15) + "0"
	oldest := b.items[oldestID]
	oldest.refs = 0
	if _, err := b.open(context.Background(), &config.Server{Name: "alpha", Command: []string{"/bin/true"}}); err != nil {
		t.Fatalf("open после освобождения: %v", err)
	}
	if got := len(b.items); got != browseMax {
		t.Fatalf("после вытеснения сессий %d, ожидалось %d", got, browseMax)
	}
	if _, ok := b.items[oldestID]; ok {
		t.Fatal("освобождённая старая сессия не вытеснена")
	}
}

// Отказ crypto/rand не подменяется константным ID: open возвращает ошибку,
// закрывает поднятую сессию и не оставляет запись в карте.
func TestPhase2NewBrowseIDRandError(t *testing.T) {
	sentinel := errors.New("rand unavailable")
	prevRand := randRead
	randRead = func([]byte) (int, error) { return 0, sentinel }
	t.Cleanup(func() { randRead = prevRand })

	if id, err := newBrowseID(); err == nil || !errors.Is(err, sentinel) || id != "" {
		t.Fatalf("newBrowseID при отказе rand: id=%q err=%v", id, err)
	}

	var closes atomic.Int32
	sess := browsePhase2Session(t, nil, &closes)
	prevConnect := browseConnect
	browseConnect = func(context.Context, string, *Secrets, string, []*registry.Set, *config.Server) (*mcp.ClientSession, error) {
		return sess, nil
	}
	t.Cleanup(func() { browseConnect = prevConnect })

	b := newBrowser(nil, "test", "", nil)
	view, err := b.open(context.Background(), &config.Server{Name: "alpha", Command: []string{"/bin/true"}})
	if !errors.Is(err, sentinel) || view != nil {
		t.Fatalf("open при отказе rand: view=%v err=%v", view, err)
	}
	if len(b.items) != 0 {
		t.Fatalf("сессия с константным ID попала в карту: %v", b.items)
	}
	if closes.Load() != 1 {
		t.Fatalf("свежая сессия не закрыта при отказе rand: closes = %d", closes.Load())
	}
}

// Ошибка Session.Close при cleanup логируется, а не теряется в `_ =`.
func TestPhase2BrowseCloseErrorLogged(t *testing.T) {
	var buf bytes.Buffer
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })

	sess := browsePhase2Session(t, errors.New("transport close boom\nWARN forged"), nil)
	b := newBrowser(nil, "test", "", nil)
	id := "0123456789abcdef"
	s := &browseSession{view: &browseView{ID: id}, sess: sess, used: time.Now(), server: "alpha\nWARN forged", refs: 1}
	b.items[id] = s

	if !b.close(id) {
		t.Fatal("close не удалил сессию")
	}
	// refs == 1: фактическое закрытие происходит синхронно в release.
	b.release(s)
	out := buf.String()
	if !strings.Contains(out, "browse: ошибка закрытия сессии") ||
		!strings.Contains(out, "transport close boom") ||
		!strings.Contains(out, "session="+id) {
		t.Fatalf("ошибка Close не залогирована: %s", out)
	}
	// TextHandler экранирует \n в кавычках как две буквы `\n`; safelog.Value
	// обязан вырезать перевод строки до лога, иначе поле подделывает запись.
	if strings.Contains(out, `\n`) || strings.Contains(out, `\r`) ||
		strings.Contains(out, "\nWARN forged") || strings.Count(out, "\n") != 1 {
		t.Fatalf("нелитеральное поле подделало запись лога: %q", out)
	}

	if _, err := b.get(id); !errors.Is(err, errBrowseGone) {
		t.Fatalf("сессия после close: %v", err)
	}
}
