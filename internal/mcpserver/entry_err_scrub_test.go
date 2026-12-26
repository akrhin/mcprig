package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Секрет собирается конкатенацией, чтобы gitleaks не принял литерал за ключ.
const entryErrScrubSecret = "vk-" + "8m4r" + "6t2w"

// Секрет только в oauth.redirectUrl: публичный url сервера без userinfo и
// пустые env/headers, поэтому ни URL, ни env не дают его в инвентарь.
const entryErrScrubRedirectOnlySecret = "rdonly7" + "x2test9"

// loadEntryErrBrokenConfig читает настоящий конфиг, у которого ConfigError
// несёт замаскированный redirectUrl вне loopback, а пароль URL попадает в
// srv.Secrets().
func loadEntryErrBrokenConfig(t *testing.T) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	body := fmt.Sprintf(`{"servers": [
		{"name": "broken", "transport": "http",
		 "url": "https://alice:%s@mcp.example.test/sse",
		 "oauth": {"redirectUrl": "https://alice:%s@mcp.example.test/cb"},
		 "enabled": true}
	]}`, entryErrScrubSecret, entryErrScrubSecret)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("запись конфига: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].ConfigError == "" ||
		strings.Contains(cfg.Servers[0].ConfigError, entryErrScrubSecret) ||
		!strings.Contains(cfg.Servers[0].ConfigError, "***") {
		t.Fatalf("конфиг не дал замаскированный ConfigError: %+v", cfg.Servers)
	}
	return cfg
}

// invoke_command без envelope не проходит recordMeta: текст serverProblem
// обязан быть замаскирован до errResult, иначе секрет из ConfigError уходит
// клиенту как есть.
func TestEntryErrScrubInvokeCommandServerProblem(t *testing.T) {
	cfg := loadEntryErrBrokenConfig(t)
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	if !slices.Contains(m.allSecrets(), entryErrScrubSecret) {
		t.Fatalf("секрет из URL не попал в m.allSecrets(): %v", m.allSecrets())
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "broken", "command_name": "echo",
	})
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("сломанный сервер не отвергнут: %s", text)
	}
	if strings.Contains(text, entryErrScrubSecret) {
		t.Fatalf("секрет из ConfigError утёк в ответ invoke_command: %q", text)
	}
	if !strings.Contains(text, "oauth.redirectUrl") || !strings.Contains(text, "***") {
		t.Fatalf("отказ потерял причину или маску: %q", text)
	}
}

// Тот же serverProblem в invokeNested (снимок srv на входе в путь): его
// errResult тоже не проходит recordMeta.
func TestEntryErrScrubInvokeNestedServerProblem(t *testing.T) {
	cfg := loadEntryErrBrokenConfig(t)
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	e := m.find("broken")
	if e == nil {
		t.Fatal("нет записи broken")
	}

	res, err := m.invokeNested(context.Background(), nil, e, "child", invokeCommandInput{
		Server: "broken/child", CommandName: "echo",
	}, 0)
	if err != nil {
		t.Fatalf("invokeNested вернул protocol error: %v", err)
	}
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("сломанный сервер не отвергнут: %s", text)
	}
	if strings.Contains(text, entryErrScrubSecret) {
		t.Fatalf("секрет из ConfigError утёк в ответ invokeNested: %q", text)
	}
	if !strings.Contains(text, "oauth.redirectUrl") || !strings.Contains(text, "***") {
		t.Fatalf("отказ потерял причину или маску: %q", text)
	}
}

// list_servers уже маскирует ConfigError в строке и в ошибке expandServers
// (serverTools → serverProblem → ScrubSecrets в entry.go:599).
func TestEntryErrScrubListServersConfigErrorMasked(t *testing.T) {
	cfg := loadEntryErrBrokenConfig(t)
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	rows, _ := rawListServers(t, m, context.Background(), map[string]any{"filter": "broken", "probe": false})
	if len(rows) != 1 {
		t.Fatalf("строк %d, ждём 1: %v", len(rows), rows)
	}
	rowErr, _ := rows[0]["error"].(string)
	if strings.Contains(rowErr, entryErrScrubSecret) {
		t.Fatalf("секрет утёк в строку list_servers: %q", rowErr)
	}
	if !strings.Contains(rowErr, "oauth.redirectUrl") || !strings.Contains(rowErr, "***") {
		t.Fatalf("ошибка строки потеряла причину или маску: %q", rowErr)
	}

	res := call(t, cs, "list_servers", map[string]any{"server": "broken"})
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("битый сервер в expandServers не отвергнут: %s", text)
	}
	if strings.Contains(text, entryErrScrubSecret) {
		t.Fatalf("секрет утёк в ошибку expandServers: %q", text)
	}
	if !strings.Contains(text, "oauth.redirectUrl") || !strings.Contains(text, "***") {
		t.Fatalf("ошибка expandServers потеряла причину или маску: %q", text)
	}
}

// Внутренний err из nestedRows в expandServers (entry.go:611) маскируется
// общим recordMeta(list_servers): до клиента секрет не доходит.
func TestEntryErrScrubExpandServersNestedError(t *testing.T) {
	f := newNestedFixture(t)
	f.impls["set"] = "mcprig"
	f.tools["set"] = []nestedToolSpec{
		{
			name:     "list_servers",
			required: []string{"probe"},
			isError:  true,
			text:     "вложенный отказ: " + entryErrScrubSecret,
		},
		{name: "invoke_command", required: []string{"server"}},
	}
	srv := stdio("set")
	srv.Env = map[string]string{"API_TOKEN": entryErrScrubSecret}
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{srv}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "list_servers", map[string]any{"server": "set"})
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("ошибка вложенного набора не вернулась ошибкой: %s", text)
	}
	if strings.Contains(text, entryErrScrubSecret) {
		t.Fatalf("секрет утёк через expandServers: %q", text)
	}
	if !strings.Contains(text, "вложенный отказ") || !strings.Contains(text, "***") {
		t.Fatalf("ошибка expandServers потеряла текст или маску: %q", text)
	}
}

// loadEntryErrRedirectOnlyConfig читает набор, где пароль есть ТОЛЬКО в
// невалидном oauth.redirectUrl вне loopback: url сервера публичный, env и
// headers пусты. oauth-блок отвергнут, поэтому s.OAuth == nil, и ни URL, ни
// env/headers не кладут секрет в инвентарь.
func loadEntryErrRedirectOnlyConfig(t *testing.T) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	body := fmt.Sprintf(`{"servers": [
		{"name": "broken", "transport": "http",
		 "url": "https://mcp.example.test/sse",
		 "oauth": {"redirectUrl": "https://alice:%s@mcp.example.test/cb"},
		 "enabled": true}
	]}`, entryErrScrubRedirectOnlySecret)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("запись конфига: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].ConfigError == "" || cfg.Servers[0].OAuth != nil {
		t.Fatalf("конфиг не отверг битый redirectUrl: %+v", cfg.Servers)
	}
	return cfg
}

// Секрет только в oauth.redirectUrl: ошибка валидации не должна печатать его
// сырым, а скраб ответов обязан маскировать его на всех поверхностях.
func TestEntryErrScrubRedirectURLOnlySecret(t *testing.T) {
	cfg := loadEntryErrRedirectOnlyConfig(t)
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	if slices.Contains(m.allSecrets(), entryErrScrubRedirectOnlySecret) {
		t.Fatalf("секрет не должен приходить из публичного url/env/headers: %v", m.allSecrets())
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "broken", "command_name": "echo",
	})
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("сломанный сервер не отвергнут: %s", text)
	}
	if strings.Contains(text, entryErrScrubRedirectOnlySecret) {
		t.Fatalf("секрет из oauth.redirectUrl утёк в ответ invoke_command: %q", text)
	}
	if !strings.Contains(text, "oauth.redirectUrl") || !strings.Contains(text, "***") {
		t.Fatalf("отказ потерял причину или маску: %q", text)
	}

	rows, _ := rawListServers(t, m, context.Background(), map[string]any{"filter": "broken", "probe": false})
	if len(rows) != 1 {
		t.Fatalf("строк %d, ждём 1: %v", len(rows), rows)
	}
	rowErr, _ := rows[0]["error"].(string)
	if strings.Contains(rowErr, entryErrScrubRedirectOnlySecret) {
		t.Fatalf("секрет утёк в строку list_servers: %q", rowErr)
	}
	if !strings.Contains(rowErr, "oauth.redirectUrl") || !strings.Contains(rowErr, "***") {
		t.Fatalf("ошибка строки потеряла причину или маску: %q", rowErr)
	}

	listed := call(t, cs, "list_servers", map[string]any{"filter": "broken", "probe": false})
	raw, err := json.Marshal(listed)
	if err != nil {
		t.Fatalf("marshal list_servers: %v", err)
	}
	if strings.Contains(string(raw), entryErrScrubRedirectOnlySecret) {
		t.Fatalf("секрет утёк в сериализованный ответ list_servers: %s", raw)
	}

	// Вложенный путь invokeNested берёт тот же serverProblem(srv).
	e := m.find("broken")
	if e == nil {
		t.Fatal("нет записи broken")
	}
	nestedRes, err := m.invokeNested(context.Background(), nil, e, "child", invokeCommandInput{
		Server: "broken/child", CommandName: "echo",
	}, 0)
	if err != nil {
		t.Fatalf("invokeNested вернул protocol error: %v", err)
	}
	nestedText := resultText(t, nestedRes)
	if !nestedRes.IsError {
		t.Fatalf("сломанный сервер не отвергнут: %s", nestedText)
	}
	if strings.Contains(nestedText, entryErrScrubRedirectOnlySecret) {
		t.Fatalf("секрет из oauth.redirectUrl утёк в ответ invokeNested: %q", nestedText)
	}
	if !strings.Contains(nestedText, "oauth.redirectUrl") || !strings.Contains(nestedText, "***") {
		t.Fatalf("отказ потерял причину или маску: %q", nestedText)
	}
}
