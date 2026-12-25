package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// rawListServers calls list_servers directly and decodes the raw JSON objects,
// so field presence (null vs absent, always-present keys) is checked.
func rawListServers(t *testing.T, m *Manager, ctx context.Context, args map[string]any) (rows []map[string]any, top map[string]any) {
	t.Helper()
	body := "{}"
	if len(args) > 0 {
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("args: %v", err)
		}
		body = string(raw)
	}
	res, err := m.listServers(ctx, &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_servers", Arguments: []byte(body)},
	})
	if err != nil {
		t.Fatalf("list_servers: %v", err)
	}
	if res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if err := json.Unmarshal([]byte(text), &top); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	list, ok := top["servers"].([]any)
	if !ok {
		t.Fatalf("нет массива servers: %s", text)
	}
	for _, item := range list {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("строка сервера не объект: %v", item)
		}
		rows = append(rows, row)
	}
	return rows, top
}

// TestListServersHealthMatrix pins the public health matrix: healthy is null
// exactly when unknown is true, and state names why.
func TestListServersHealthMatrix(t *testing.T) {
	tests := []struct {
		name        string
		build       func(t *testing.T) (m *Manager, args map[string]any, timeout time.Duration, cleanup func())
		wantHealthy *bool
		wantState   string
		wantUnknown bool
	}{
		{
			name: "probe false",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				var dials int32
				m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
				return m, map[string]any{"probe": false}, 0, func() {
					if n := atomic.LoadInt32(&dials); n != 0 {
						t.Errorf("probe:false поднял сервер: %d диалов", n)
					}
				}
			},
			wantHealthy: nil,
			wantState:   "unknown",
			wantUnknown: true,
		},
		{
			name: "unloaded by idle",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{stdio("alpha")}}
				var dials int32
				m := testManager(cfg, &dials, 0)
				statusFile(t, m)
				if res, err := m.listCommands(context.Background(), toolReq("list_commands", `{"server":"alpha"}`)); err != nil || res.IsError {
					t.Fatalf("прогрев list_commands: %v %v", err, res)
				}
				time.Sleep(5 * time.Millisecond)
				if n := m.reapIdle(); n != 1 {
					t.Fatalf("выгружено %d, ожидался 1", n)
				}
				return m, nil, 0, func() {
					if n := atomic.LoadInt32(&dials); n != 1 {
						t.Errorf("справка подняла выгруженный сервер: диалов %d", n)
					}
				}
			},
			wantHealthy: nil,
			wantState:   "unloaded",
			wantUnknown: true,
		},
		{
			name: "skipped probe",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				for i := 0; i < maxProbes; i++ {
					probeSlots <- struct{}{}
				}
				cleanup := func() {
					for {
						select {
						case <-probeSlots:
						default:
							return
						}
					}
				}
				var dials int32
				m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
				return m, nil, 50 * time.Millisecond, cleanup
			},
			wantHealthy: nil,
			wantState:   "unknown",
			wantUnknown: true,
		},
		{
			name: "healthy checked",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				var dials int32
				m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
				return m, nil, 0, nil
			},
			wantHealthy: boolPtr(true),
			wantState:   "ready",
			wantUnknown: false,
		},
		{
			name: "unhealthy dial",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				var dials int32
				m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
				m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
					atomic.AddInt32(&dials, 1)
					return nil, errors.New("нет связи")
				}
				return m, nil, 0, nil
			},
			wantHealthy: boolPtr(false),
			wantState:   "error",
			wantUnknown: false,
		},
		{
			name: "config error",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				broken := stdio("alpha")
				broken.ConfigError = "битый конфиг"
				var dials int32
				m := testManager(&config.Config{Servers: []*config.Server{broken}}, &dials, 0)
				return m, nil, 0, func() {
					if n := atomic.LoadInt32(&dials); n != 0 {
						t.Errorf("сломанный конфиг поднял сервер: %d диалов", n)
					}
				}
			},
			wantHealthy: boolPtr(false),
			wantState:   "error",
			wantUnknown: false,
		},
		{
			name: "disabled",
			build: func(t *testing.T) (*Manager, map[string]any, time.Duration, func()) {
				off := stdio("alpha")
				off.Enabled = false
				var dials int32
				m := testManager(&config.Config{Servers: []*config.Server{off}}, &dials, 0)
				return m, nil, 0, func() {
					if n := atomic.LoadInt32(&dials); n != 0 {
						t.Errorf("выключенный сервер опрошен: %d диалов", n)
					}
				}
			},
			wantHealthy: boolPtr(true),
			wantState:   "ready",
			wantUnknown: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, args, timeout, cleanup := tt.build(t)
			if cleanup != nil {
				defer cleanup()
			}
			defer func() { _ = m.Close() }()
			ctx := context.Background()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			rows, _ := rawListServers(t, m, ctx, args)
			if len(rows) != 1 {
				t.Fatalf("строк серверов %d, ожидалась 1: %v", len(rows), rows)
			}
			row := rows[0]
			healthy, present := row["healthy"]
			if !present {
				t.Fatalf("в строке нет ключа healthy: %v", row)
			}
			switch tt.wantHealthy {
			case nil:
				if healthy != nil {
					t.Fatalf("healthy=%v, ждём null", healthy)
				}
			default:
				got, ok := healthy.(bool)
				if !ok || got != *tt.wantHealthy {
					t.Fatalf("healthy=%v, ждём %v", healthy, *tt.wantHealthy)
				}
			}
			if row["state"] != tt.wantState {
				t.Fatalf("state=%v, ждём %q (%v)", row["state"], tt.wantState, row)
			}
			unknown, _ := row["unknown"].(bool)
			if unknown != tt.wantUnknown {
				t.Fatalf("unknown=%v, ждём %v (%v)", unknown, tt.wantUnknown, row)
			}
			if (healthy == nil) != unknown {
				t.Fatalf("инвариант нарушен: healthy=%v unknown=%v", healthy, unknown)
			}
		})
	}
}

// A failed call leaves last_error/last_error_at in list_servers while the
// answer itself stays IsError=false; a later successful list_servers keeps it.
func TestListServersShowsLastError(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	if out := listServersOut(t, cs); out.Servers[0].LastError != "" || out.Servers[0].LastErrorAt != "" {
		t.Fatalf("до сбоя уже есть last_error: %+v", out.Servers[0])
	}
	if _, err := m.serverTools(context.Background(), "alpha"); err != nil {
		t.Fatalf("прогрев каталога: %v", err)
	}
	breakCachedSession(t, m, "alpha")
	failed := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "x"},
	})
	if !failed.IsError {
		t.Fatalf("вызов на оборванной сессии прошёл: %s", resultText(t, failed))
	}

	listRes := call(t, cs, "list_servers", nil)
	if listRes.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, listRes))
	}
	text := resultText(t, listRes)
	var out serversOut
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("list_servers output: %v", err)
	}
	if len(out.Servers) != 1 {
		t.Fatalf("серверов %d", len(out.Servers))
	}
	row := out.Servers[0]
	if row.LastError == "" {
		t.Fatalf("last_error пуст после обрыва: %s", text)
	}
	if strings.ContainsAny(row.LastError, "\r\n") {
		t.Fatalf("last_error не в одну строку: %q", row.LastError)
	}
	if !strings.Contains(row.LastError, "alpha") {
		t.Fatalf("last_error не назвал сервер: %q", row.LastError)
	}
	at, err := time.Parse(time.RFC3339, row.LastErrorAt)
	if err != nil {
		t.Fatalf("last_error_at не RFC3339: %q: %v", row.LastErrorAt, err)
	}
	if _, off := at.Zone(); off != 0 {
		t.Fatalf("last_error_at не UTC: %q", row.LastErrorAt)
	}
	if got := at.UTC().Format(time.RFC3339); got != row.LastErrorAt {
		t.Fatalf("last_error_at %q, ждём %q", row.LastErrorAt, got)
	}
	// Успешный ответ после сбоя не стирает последнюю ошибку.
	out2 := listServersOut(t, cs)
	if out2.Servers[0].LastError == "" || out2.Servers[0].LastErrorAt == "" {
		t.Fatalf("успешный list_servers стёр last_error: %+v", out2.Servers[0])
	}
}

// A secret of server A echoed by server B's dial error must be masked in
// list_servers (IsError=false, so the general result scrub does not run).
func TestListServersLastErrorScrubsCrossServerSecret(t *testing.T) {
	const secret = "cross-server-secret-token-9f3a2b"
	src := stdio("source")
	src.Env = map[string]string{"API_TOKEN": secret}
	victim := stdio("victim")
	m := New(&config.Config{Servers: []*config.Server{src, victim}}, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if srv.Name == "victim" {
			return nil, fmt.Errorf("dial boom: key %s rejected", secret)
		}
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", nil)
	if res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("секрет другого сервера утёк в list_servers: %s", text)
	}
	var raw struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	var victimRow map[string]any
	for _, row := range raw.Servers {
		if row["name"] == "victim" {
			victimRow = row
		}
	}
	if victimRow == nil {
		t.Fatalf("нет строки victim: %v", raw.Servers)
	}
	lastErr, _ := victimRow["last_error"].(string)
	if lastErr == "" {
		t.Fatalf("last_error пуст после ошибки диала: %v", victimRow)
	}
	if strings.Contains(lastErr, secret) {
		t.Fatalf("секрет утёк в last_error: %q", lastErr)
	}
	if !strings.Contains(lastErr, "***") {
		t.Fatalf("в last_error нет маски: %q", lastErr)
	}
	lastAt, _ := victimRow["last_error_at"].(string)
	at, err := time.Parse(time.RFC3339, lastAt)
	if err != nil {
		t.Fatalf("last_error_at не RFC3339: %q: %v", lastAt, err)
	}
	if _, off := at.Zone(); off != 0 {
		t.Fatalf("last_error_at не UTC: %q", lastAt)
	}
}

// tools and description are always present in JSON: tools is 0 without a
// cached catalog, description falls back to hint, and both empty still keeps
// an empty description string.
func TestListServersToolsAndDescriptionAlwaysPresent(t *testing.T) {
	var dials int32
	syn := &config.Server{Name: "synology", Transport: config.TransportHTTP, URL: "https://nas.example/mcp", Description: "NAS и бэкапы", Enabled: true}
	withHint := stdio("context7")
	withHint.Description = ""
	const ownHint = "доки вендора: сначала resolve-library-id"
	withHint.Hint = ownHint
	plain := stdio("acme")
	m := testManager(&config.Config{Servers: []*config.Server{syn, withHint, plain}}, &dials, 0)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", map[string]any{"probe": false})
	if res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{`"tools": 0`, `"description": ""`} {
		if !strings.Contains(text, want) {
			t.Fatalf("в ответе нет %s: %s", want, text)
		}
	}
	var raw struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	byName := map[string]map[string]any{}
	for _, row := range raw.Servers {
		name, _ := row["name"].(string)
		byName[name] = row
	}
	for name, row := range byName {
		toolsVal, ok := row["tools"]
		if !ok {
			t.Fatalf("%s: нет ключа tools: %v", name, row)
		}
		if n, ok := toolsVal.(float64); !ok || n != 0 {
			t.Fatalf("%s: tools=%v, ждём 0", name, toolsVal)
		}
		if _, ok := row["description"]; !ok {
			t.Fatalf("%s: нет ключа description: %v", name, row)
		}
	}
	if got, _ := byName["synology"]["description"].(string); got != "NAS и бэкапы" {
		t.Fatalf("synology: description=%v", byName["synology"]["description"])
	}
	if got, _ := byName["context7"]["description"].(string); got != ownHint {
		t.Fatalf("context7: description=%q, ждём hint %q", got, ownHint)
	}
	if got, ok := byName["acme"]["description"]; !ok || got != "" {
		t.Fatalf("acme: description должен быть пустой строкой, есть %v", byName["acme"]["description"])
	}
	if _, ok := byName["acme"]["hint"]; ok {
		t.Fatalf("acme: пустой hint должен отсутствовать: %v", byName["acme"])
	}
}

// With a lock path, approval_mode is on the response top level and no servers[]
// element carries the old approval field.
func TestListServersApprovalModeTopLevelOnly(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", nil)
	if res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	var top map[string]any
	if err := json.Unmarshal([]byte(text), &top); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	if got, _ := top["approval_mode"].(string); got != "quarantine" {
		t.Fatalf("approval_mode=%v, ждём quarantine", top["approval_mode"])
	}
	list, _ := top["servers"].([]any)
	if len(list) != 1 {
		t.Fatalf("серверов %d", len(list))
	}
	row, ok := list[0].(map[string]any)
	if !ok {
		t.Fatalf("строка не объект: %v", list[0])
	}
	if _, ok := row["approval"]; ok {
		t.Fatalf("approval остался в строке сервера: %v", row)
	}
}

// formatLastError keeps a one-line scrubbed text under the cap and never cuts
// the "***" mask at the boundary.
func TestFormatLastErrorSingleLineCappedScrubbed(t *testing.T) {
	const secret = "super-secret-token-value"
	short := formatLastError("первая строка\r\nвторая\nключ "+secret, []string{secret})
	if strings.ContainsAny(short, "\r\n") {
		t.Fatalf("не одна строка: %q", short)
	}
	if strings.Contains(short, secret) || !strings.Contains(short, "***") {
		t.Fatalf("секрет не замаскирован: %q", short)
	}
	// The mask starts two runes before the cap, so cutting directly would leave
	// a partial "**": the whole mask is dropped instead.
	long := formatLastError(strings.Repeat("a", maxLastErrorLen-2)+secret, []string{secret})
	if strings.Contains(long, secret) {
		t.Fatalf("секрет в длинной строке: %q", long)
	}
	if strings.Contains(long, "*") {
		t.Fatalf("маска разрезана: %q", long)
	}
	if got := len([]rune(long)); got > maxLastErrorLen {
		t.Fatalf("длина %d больше %d", got, maxLastErrorLen)
	}
}
