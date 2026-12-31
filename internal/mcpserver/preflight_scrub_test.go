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

// Путь с пустым сегментом (sec+"/") resolveServer отвергает напрямую, минуя
// unknownServerError: скраб на invoke_command всё равно прячет секрет.
func TestResolveServerPathErrorScrubsSecret(t *testing.T) {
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
		"server": sec + "/", "command_name": "typed", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("пустой сегмент пути обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет-имя сервера утекло в ошибку пути: %q", text)
	}
	for _, want := range []string{"***", "пустой сегмент пути", "сервер"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в тексте нет %q: %q", want, text)
		}
	}
}

// list_servers с server=секрет+"/" идёт через expandServers: ошибка
// resolveServer скрабится, как и в invoke_command.
func TestListServersErrorScrubsSecret(t *testing.T) {
	const sec = "Zx9" + "K7m2Qp8vN4bR6tY1"
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": sec}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	if !slices.Contains(m.allSecrets(), sec) {
		t.Fatalf("тестовый секрет не попал в m.allSecrets(): %v", m.allSecrets())
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", map[string]any{"server": sec + "/"})
	if !res.IsError {
		t.Fatalf("пустой сегмент пути обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет-имя сервера утекло в ошибку list_servers: %q", text)
	}
	for _, want := range []string{"***", "пустой сегмент пути", "сервер"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в тексте нет %q: %q", want, text)
		}
	}
	// Прямой вызов expandServers (мимо recordMeta) доказывает, что скраб
	// стоит в самой expandServers, а не только в обёртке.
	direct, err := m.expandServers(context.Background(), listServersInput{Server: sec + "/"}, 1)
	if err != nil {
		t.Fatalf("expandServers: %v", err)
	}
	if !direct.IsError {
		t.Fatalf("expandServers с пустым сегментом обязан вернуть isError: %s", resultText(t, direct))
	}
	directText := resultText(t, direct)
	if strings.Contains(directText, sec) {
		t.Fatalf("секрет-имя сервера утекло в прямой ответ expandServers: %q", directText)
	}
	for _, want := range []string{"***", "пустой сегмент пути"} {
		if !strings.Contains(directText, want) {
			t.Fatalf("в прямом ответе expandServers нет %q: %q", want, directText)
		}
	}
}

// Ошибка toolForCall (неизвестный инструмент) скрабится по всему инвентарю
// набора: секрет чужого сервера beta не должен утекать в отказ по alpha.
func TestToolForCallErrorScrubsForeignSecret(t *testing.T) {
	secB := "F0r3" + "ignSec88Zx71"
	var dials int32
	srvA := stdio("alpha")
	srvB := stdio("beta")
	srvB.Env = map[string]string{"API_TOKEN": secB}
	m := testManager(&config.Config{Servers: []*config.Server{srvA, srvB}}, &dials, 0)
	defer m.Close()
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	if err := m.storeTools(context.Background(), m.find("alpha"), []*mcp.Tool{{Name: "echo"}}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	if !slices.Contains(m.allSecrets(), secB) {
		t.Fatalf("тестовый секрет не попал в m.allSecrets(): %v", m.allSecrets())
	}
	if slices.Contains(m.find("alpha").secretList(), secB) {
		t.Fatalf("секрет beta не должен принадлежать alpha: %v", m.find("alpha").secretList())
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": secB, "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("неизвестный инструмент обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, secB) {
		t.Fatalf("секрет beta утёк в ошибку toolForCall: %q", text)
	}
	for _, want := range []string{"***", "неизвестный инструмент", "alpha"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в тексте нет %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("ошибка toolForCall дошла до апстрима: %d соединений", n)
	}
}

// Ошибка вложенного вызова (неизвестный инструмент infra/lemonade) скрабится
// по инвентарю набора: имя-секрет не утекает в текст отказа.
func TestNestedToolErrorScrubsSecret(t *testing.T) {
	sec := "Zx9" + "K7m2Qp8vN4bR6tY1"
	var calls int32
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{
		name: "echo",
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
		"server": "infra/lemonade", "command_name": sec, "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("неизвестный вложенный инструмент обязан вернуть isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, sec) {
		t.Fatalf("секрет утёк в ошибку вложенного инструмента: %q", text)
	}
	for _, want := range []string{"***", "infra", "lemonade", "неизвестный инструмент"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в тексте нет %q: %q", want, text)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("отказ дошёл до обработчика %d раз", n)
	}
}
