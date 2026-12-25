package mcpserver

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Required-field names come from the upstream schema unscrubbed, so a name that
// matches a server secret must not leak through the preflight refusal.
func TestPreflightErrorScrubsSecretRequiredName(t *testing.T) {
	const sec = "Zx9" + "K7m2Qp8vN4bR6tY1"
	var calls int32
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": sec}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	if !slices.Contains(m.allSecrets(), sec) {
		t.Fatalf("тестовый секрет не попал в m.allSecrets(): %v", m.allSecrets())
	}
	upstream := typedUpstream(&calls, objectSchema(map[string]any{
		sec: map[string]any{"type": "string"},
	}, sec))
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return upstream(ctx) }
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "typed", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("пропущенный required обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет-имя required утекло в текст ошибки: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("в тексте ошибки нет маски: %q", text)
	}
	for _, want := range []string{"параметры неполные", "нет обязательных"} {
		if !strings.Contains(text, want) {
			t.Fatalf("скраб не должен стирать суть ошибки, нет %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до апстрима %d раз", n)
	}
}

// The nested incompleteArgsErr branch reads the descriptor schema too: the
// missing required name must be scrubbed before reaching the client.
func TestNestedRequiredErrorScrubsSecretRequiredName(t *testing.T) {
	const sec = "Zx9" + "K7m2Qp8vN4bR6tY1"
	var calls int32
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{
		name:     "echo",
		required: []string{sec},
		handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			atomic.AddInt32(&calls, 1)
			return nestedText("ok"), nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	infra := stdio("infra")
	infra.Env = map[string]string{"API_TOKEN": sec}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{infra}}, f)
	outer.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	if !slices.Contains(outer.allSecrets(), sec) {
		t.Fatalf("тестовый секрет не попал в allSecrets(): %v", outer.allSecrets())
	}
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/lemonade", "command_name": "echo", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("пропущенный required во вложенном наборе обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет-имя required утекло в текст ошибки nested: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("в тексте ошибки нестед-набора нет маски: %q", text)
	}
	for _, want := range []string{"параметры неполные", "нет обязательных"} {
		if !strings.Contains(text, want) {
			t.Fatalf("скраб не должен стирать суть ошибки, нет %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до обработчика %d раз", n)
	}
}

// A server name equal to a server secret is scrubbed in the unknown-server
// refusal, while the real server names of the set stay readable.
func TestResolveServerErrorScrubsSecretServerName(t *testing.T) {
	const sec = "Zx9" + "K7m2Qp8vN4bR6tY1"
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": sec}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	if !slices.Contains(m.allSecrets(), sec) {
		t.Fatalf("тестовый секрет не попал в m.allSecrets(): %v", m.allSecrets())
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": sec, "command_name": "typed", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("неизвестный сервер обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет-имя сервера утекло в текст ошибки: %q", text)
	}
	for _, want := range []string{"***", "сервер", "alpha"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в тексте нет %q: %q", want, text)
		}
	}
}
