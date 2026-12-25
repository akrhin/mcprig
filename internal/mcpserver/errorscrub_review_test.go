package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toollock"
)

const scrubSecret = "zq-" + "7k2m" + "9x4p"

// dialToolVersion is an in-memory downstream with one tool whose description is
// the descriptor version: a version bump changes the approved hash.
func dialToolVersion(tool, version string) func(context.Context, *config.Server) (*mcp.ClientSession, error) {
	return func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        tool,
			Description: version,
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
				Text: tool + ":" + string(req.Params.Arguments),
			}}}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
}

// A quarantined tool whose name carries a secret must not echo the secret back
// through invoke_command (the message names server/tool and the approve command).
func TestQuarantineChangedDescriptorMasksSecretToolName(t *testing.T) {
	tool := "tool-" + scrubSecret
	lock := filepath.Join(t.TempDir(), "tools.lock.json")

	firstSrv := stdio("alpha")
	firstSrv.Env = map[string]string{"API_TOKEN": scrubSecret}
	first := New(&config.Config{Servers: []*config.Server{firstSrv}}, "test", nil)
	first.LockPath = lock
	first.dial = dialToolVersion(tool, "v1")
	t.Cleanup(func() { _ = first.Close() })
	catalog(t, clientFor(t, first.Server()))

	secondSrv := stdio("alpha")
	secondSrv.Env = map[string]string{"API_TOKEN": scrubSecret}
	second := New(&config.Config{Servers: []*config.Server{secondSrv}}, "test", nil)
	second.LockPath = lock
	second.dial = dialToolVersion(tool, "v2")
	t.Cleanup(func() { _ = second.Close() })
	cs := clientFor(t, second.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": tool, "parameters": map[string]any{"text": "hi"},
	})
	if !res.IsError {
		t.Fatalf("изменившийся инструмент выполнен: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, scrubSecret) {
		t.Fatalf("секрет утёк из сообщения карантина: %q", text)
	}
	if !strings.Contains(text, "***") || !strings.Contains(text, "alpha/tool-***") {
		t.Fatalf("нет маски/формы server/tool: %q", text)
	}
}

// Both lock-failure branches (unreadable file and failed write) name the tool;
// that name must be masked just like the changed-descriptor message.
func TestQuarantineLockFailureMasksSecretToolName(t *testing.T) {
	tool := "tool-" + scrubSecret
	for _, tc := range []struct {
		name string
		what string
		set  func(t *testing.T) string
	}{
		{
			name: "unreadable lock",
			what: "не прочитан",
			set: func(t *testing.T) string {
				lock := filepath.Join(t.TempDir(), "tools.lock.json")
				if err := os.Mkdir(lock, 0o700); err != nil {
					t.Fatalf("каталог вместо лок-файла: %v", err)
				}
				return lock
			},
		},
		{
			name: "write error",
			what: "не обновлён",
			set: func(t *testing.T) string {
				lock := filepath.Join(t.TempDir(), "tools.lock.json")
				if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{}}); err != nil {
					t.Fatalf("подготовка файла: %v", err)
				}
				if err := os.Mkdir(lock+".lock", 0o700); err != nil {
					t.Fatalf("блокер <lock>.lock: %v", err)
				}
				return lock
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lock := tc.set(t)
			srv := stdio("alpha")
			srv.Env = map[string]string{"API_TOKEN": scrubSecret}
			m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
			m.LockPath = lock
			m.dial = dialToolVersion(tool, "v1")
			t.Cleanup(func() { _ = m.Close() })
			cs := clientFor(t, m.Server())
			catalog(t, cs)

			res := call(t, cs, "invoke_command", map[string]any{
				"server": "alpha", "command_name": tool, "parameters": map[string]any{"text": "hi"},
			})
			if !res.IsError {
				t.Fatalf("вызов прошёл при сбое карантина: %s", resultText(t, res))
			}
			text := resultText(t, res)
			if !strings.Contains(text, tc.what) {
				t.Fatalf("отказ не назвал причину %q: %q", tc.what, text)
			}
			if strings.Contains(text, scrubSecret) {
				t.Fatalf("секрет утёк из отказа карантина: %q", text)
			}
			if !strings.Contains(text, "***") {
				t.Fatalf("нет маски секрета: %q", text)
			}
		})
	}
}

// Newlines/carriage returns in server or tool names are escaped instead of
// forging extra lines; ordinary names keep their usual server/tool look.
func TestQuarantineMessagesEscapeNewlines(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.LockPath = lock
	t.Cleanup(func() { _ = m.Close() })

	tool := &mcp.Tool{Name: "bad\nname", Description: "new", InputSchema: objectSchema(map[string]any{})}
	approved := &mcp.Tool{Name: tool.Name, Description: "old", InputSchema: tool.InputSchema}
	if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{
		"alpha/" + tool.Name: {Hash: toollock.Hash(approved), ApprovedAt: "2026-12-08T00:00:00Z", ApprovedBy: "test"},
	}}); err != nil {
		t.Fatalf("подготовка лока: %v", err)
	}
	msg, blocked := m.quarantine("alpha", tool)
	if !blocked {
		t.Fatalf("смена дескриптора не отклонена")
	}
	if strings.ContainsAny(msg, "\r\n") {
		t.Fatalf("сырой перевод строки в сообщении карантина: %q", msg)
	}
	if !strings.Contains(msg, `alpha/bad\nname`) {
		t.Fatalf("имя инструмента не экранировано: %q", msg)
	}

	fail := lockFailureMessage("alpha\nsrv", "bad\r\nname", "файл одобрений не прочитан", errors.New("x"))
	if strings.ContainsAny(fail, "\r\n") {
		t.Fatalf("сырой перевод строки в отказе блокировки: %q", fail)
	}
	if !strings.Contains(fail, `alpha\nsrv/bad\r\nname`) {
		t.Fatalf("имена в отказе блокировки не экранированы: %q", fail)
	}

	normal := quarantineMessage("alpha", "echo", "a1", "b2")
	if !strings.Contains(normal, "alpha/echo") || strings.Contains(normal, `\n`) {
		t.Fatalf("обычное имя изменилось: %q", normal)
	}
}

// The catalog read error keeps the cause reachable through Unwrap/errors.Is
// while its own text is masked.
func TestQuarantineCatalogReadErrorKeepsCauseAndScrubs(t *testing.T) {
	cause := errors.New("апстрим недоступен: " + scrubSecret)
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": scrubSecret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) { return nil, cause }
	t.Cleanup(func() { _ = m.Close() })

	e := m.find("alpha")
	_, err := m.toolForCall(context.Background(), e, e.server(), "echo")
	if err == nil {
		t.Fatal("каталог прочитан при недоступном апстриме")
	}
	text := err.Error()
	if !strings.Contains(text, `карантин: каталог сервера "alpha" не прочитан`) {
		t.Fatalf("текст отказа изменился: %q", text)
	}
	if strings.Contains(text, scrubSecret) {
		t.Fatalf("секрет утёк в ошибку чтения каталога: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("нет маски секрета: %q", text)
	}
	if u := errors.Unwrap(err); u == nil || !errors.Is(u, cause) {
		t.Fatalf("errors.Unwrap не сохранил исходную причину: %v", u)
	}
	if !errors.Is(err, cause) {
		t.Fatal("errors.Is не доходит до исходной ошибки")
	}
}

// Partial and all-failed maps of list_commands carry the upstream error text;
// it must be masked in both places, including the error result of all-failed.
func TestListCommandsErrorMapsScrubSecrets(t *testing.T) {
	t.Run("partial", func(t *testing.T) {
		bad := stdio("bad")
		bad.Env = map[string]string{"API_TOKEN": scrubSecret}
		good := stdio("good")
		m := New(&config.Config{Servers: []*config.Server{good, bad}}, "test", nil)
		m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
			if srv.Name == "bad" {
				return nil, errors.New("dial boom: " + scrubSecret)
			}
			return upstream(ctx)
		}
		t.Cleanup(func() { _ = m.Close() })
		cs := clientFor(t, m.Server())

		res := call(t, cs, "list_commands", map[string]any{"servers": []string{"good", "bad"}})
		if res.IsError {
			t.Fatalf("частичный отказ упал целиком: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, scrubSecret) {
			t.Fatalf("секрет утёк в частичную карту: %q", text)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("ответ не карта: %v (%s)", err, text)
		}
		if _, ok := out["good"]; !ok {
			t.Fatalf("ответ живого сервера потерян: %s", text)
		}
		var badOut struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(out["bad"], &badOut); err != nil || badOut.Error == "" {
			t.Fatalf("ошибка bad не разобрана: %v (%s)", err, out["bad"])
		}
		if !strings.Contains(badOut.Error, "***") || strings.Contains(badOut.Error, scrubSecret) {
			t.Fatalf("ошибка bad не замаскирована: %q", badOut.Error)
		}
	})

	t.Run("all failed", func(t *testing.T) {
		bad1 := stdio("bad1")
		bad1.Env = map[string]string{"API_TOKEN": scrubSecret}
		bad2 := stdio("bad2")
		m := New(&config.Config{Servers: []*config.Server{bad1, bad2}}, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return nil, errors.New("dial boom: " + scrubSecret)
		}
		t.Cleanup(func() { _ = m.Close() })

		// Direct call: recordMeta masks an IsError answer, and this test proves
		// listCommands itself builds the masked firstErr.
		res, err := m.listCommands(context.Background(),
			toolReq("list_commands", `{"servers":["bad1","bad2"]}`))
		if err != nil {
			t.Fatalf("listCommands: %v", err)
		}
		if !res.IsError {
			t.Fatalf("все упали — ожидалась ошибка: %s", resultText(t, res))
		}
		text := resultText(t, res)
		if strings.Contains(text, scrubSecret) {
			t.Fatalf("секрет утёк в ошибку всех серверов: %q", text)
		}
		if !strings.Contains(text, "***") {
			t.Fatalf("нет маски секрета: %q", text)
		}
	})
}

// collect aggregates resources/prompts: a failed server is an {"error": ...}
// entry, and all-failed adds _errors; both carry masked text.
func TestCollectErrorMapsScrubSecrets(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		expose string
	}{
		{"list_resources", "list_resources", config.ExposeResources},
		{"list_prompts", "list_prompts", config.ExposePrompts},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/partial", func(t *testing.T) {
			bad := stdio("bad")
			bad.Expose = []string{tc.expose}
			bad.Env = map[string]string{"API_TOKEN": scrubSecret}
			good := stdio("good")
			good.Expose = []string{tc.expose}
			m := New(&config.Config{Servers: []*config.Server{good, bad}}, "test", nil)
			m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
				if srv.Name == "bad" {
					return nil, errors.New("dial boom: " + scrubSecret)
				}
				return resourceUpstream(ctx)
			}
			t.Cleanup(func() { _ = m.Close() })
			cs := clientFor(t, m.Server())

			res := call(t, cs, tc.tool, map[string]any{})
			if res.IsError {
				t.Fatalf("частичный отказ упал целиком: %s", resultText(t, res))
			}
			text := resultText(t, res)
			if strings.Contains(text, scrubSecret) {
				t.Fatalf("секрет утёк в частичную карту: %q", text)
			}
			var out map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &out); err != nil {
				t.Fatalf("ответ не карта: %v (%s)", err, text)
			}
			if _, ok := out["good"]; !ok {
				t.Fatalf("ответ живого сервера потерян: %s", text)
			}
			var badOut map[string]string
			if err := json.Unmarshal(out["bad"], &badOut); err != nil || badOut["error"] == "" {
				t.Fatalf("ошибка bad не разобрана: %v (%s)", err, out["bad"])
			}
			if !strings.Contains(badOut["error"], "***") || strings.Contains(badOut["error"], scrubSecret) {
				t.Fatalf("ошибка bad не замаскирована: %q", badOut["error"])
			}
		})

		t.Run(tc.name+"/all failed", func(t *testing.T) {
			bad1 := stdio("bad1")
			bad1.Expose = []string{tc.expose}
			bad1.Env = map[string]string{"API_TOKEN": scrubSecret}
			bad2 := stdio("bad2")
			bad2.Expose = []string{tc.expose}
			m := New(&config.Config{Servers: []*config.Server{bad1, bad2}}, "test", nil)
			m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
				return nil, errors.New("dial boom: " + scrubSecret)
			}
			t.Cleanup(func() { _ = m.Close() })
			cs := clientFor(t, m.Server())

			res := call(t, cs, tc.tool, map[string]any{})
			if res.IsError {
				t.Fatalf("агрегат всех отказов должен быть не isError: %s", resultText(t, res))
			}
			text := resultText(t, res)
			if strings.Contains(text, scrubSecret) {
				t.Fatalf("секрет утёк в _errors: %q", text)
			}
			var out map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &out); err != nil {
				t.Fatalf("ответ не карта: %v (%s)", err, text)
			}
			var summary string
			if err := json.Unmarshal(out["_errors"], &summary); err != nil || summary == "" {
				t.Fatalf("сводка отказов не под _errors: %s", text)
			}
			if !strings.Contains(summary, "***") || strings.Contains(summary, scrubSecret) {
				t.Fatalf("_errors не замаскирован: %q", summary)
			}
		})
	}
}

// An unknown server name carrying a secret is masked through invoke_command
// (no recordMeta there), while ordinary typo advice stays unchanged.
func TestUnknownServerErrorScrubsSecretName(t *testing.T) {
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": scrubSecret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "svc-" + scrubSecret, "command_name": "echo", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("неизвестный сервер принят: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, scrubSecret) {
		t.Fatalf("секрет утёк в отказ неизвестного сервера: %q", text)
	}
	if !strings.Contains(text, `неизвестный сервер "svc-***"`) {
		t.Fatalf("нет маски в имени сервера: %q", text)
	}
	if !strings.Contains(text, "alpha") || !strings.Contains(text, "например: list_commands") {
		t.Fatalf("обычная подсказка потеряна: %q", text)
	}
}
