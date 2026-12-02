package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// slowCloseTransport задерживает Close клиентской сессии: по этой задержке
// видно, закрывает Manager.Close сессии набора параллельно или по очереди.
type slowCloseTransport struct {
	inner mcp.Transport
	delay time.Duration
}

func (t *slowCloseTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &slowCloseConn{Connection: conn, delay: t.delay}, nil
}

type slowCloseConn struct {
	mcp.Connection
	delay time.Duration
}

func (c *slowCloseConn) Close() error {
	time.Sleep(c.delay)
	return c.Connection.Close()
}

// slowSession отвечает живой in-memory сессией, закрытие которой занимает delay.
func slowSession(delay time.Duration) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	return client.Connect(context.Background(), &slowCloseTransport{inner: ct, delay: delay}, nil)
}

// TestCloseSessionsInParallel: каждая живая сессия ждёт closeGrace, поэтому
// последовательное закрытие растянуло бы Manager.Close набора до N×3 с и
// панель убила бы набор посреди shutdown. Общее время обязано быть около
// одной задержки, а не двух.
func TestCloseSessionsInParallel(t *testing.T) {
	const delay = 400 * time.Millisecond
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha"), stdio("beta")}}, "test", nil)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return slowSession(delay)
	}
	for _, e := range m.entries {
		if _, err := e.conn.session(context.Background(), m.dialFor(e.server()), connectDeadline(e.server())); err != nil {
			t.Fatalf("connect %s: %v", e.server().Name, err)
		}
	}

	start := time.Now()
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < delay {
		t.Fatalf("Close вернулся за %s: сессии даже не закрывались", elapsed)
	}
	if elapsed >= 2*delay {
		t.Fatalf("Close закрывал две сессии %s: последовательно, ждали около %s", elapsed, delay)
	}
}
