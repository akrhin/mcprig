package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// A multiline secret (PEM, pretty JSON in Env/Headers) must be masked on the
// raw text, before newlines are folded into spaces.
func TestFormatLastErrorMultilineSecret(t *testing.T) {
	secLF := "line1-secret-xyz" + "\n" + "line2-secret-abc"
	secCRLF := "line1-secret-crlf-xyz" + "\r\n" + "line2-secret-crlf-abc"
	cases := []struct {
		name   string
		secret string
		parts  []string
	}{
		{"lf", secLF, []string{"line1-secret-xyz", "line2-secret-abc"}},
		{"crlf", secCRLF, []string{"line1-secret-crlf-xyz", "line2-secret-crlf-abc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatLastError("boom "+tc.secret+" end", []string{tc.secret})
			if strings.ContainsAny(got, "\r\n") {
				t.Fatalf("last_error не в одну строку: %q", got)
			}
			for _, part := range tc.parts {
				if strings.Contains(got, part) {
					t.Fatalf("часть многострочного секрета утекла (%q): %q", part, got)
				}
			}
			if strings.Contains(got, tc.secret) {
				t.Fatalf("многострочный секрет утёк: %q", got)
			}
			if !strings.Contains(got, "***") {
				t.Fatalf("нет маски ***: %q", got)
			}
		})
	}
}

// The cap counts runes and keeps UTF-8 valid; a long run of "*" never turns
// into an empty last_error.
func TestFormatLastErrorBoundaries(t *testing.T) {
	exact := strings.Repeat("a", maxLastErrorLen-1) + "я"
	if got := formatLastError(exact, nil); got != exact {
		t.Fatalf("ровно %d рун изменены: %q", maxLastErrorLen, got)
	}
	over := strings.Repeat("a", maxLastErrorLen-2) + "яяя"
	got := formatLastError(over, nil)
	if !utf8.ValidString(got) {
		t.Fatalf("срез разрезал UTF-8: %q", got)
	}
	if n := len([]rune(got)); n != maxLastErrorLen {
		t.Fatalf("длина %d, ждём %d", n, maxLastErrorLen)
	}
	if want := strings.Repeat("a", maxLastErrorLen-2) + "яя"; got != want {
		t.Fatalf("срез не по рунам: %q", got)
	}
	for _, text := range []string{
		strings.Repeat("***", 200),
		strings.Repeat("*** ", 200),
	} {
		got := formatLastError(text, nil)
		if got == "" {
			t.Fatalf("formatLastError(%d рун маски) вернул пустую строку", len(text))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("невалидный UTF-8: %q", got)
		}
		if n := len([]rune(got)); n > maxLastErrorLen {
			t.Fatalf("длина %d больше %d", n, maxLastErrorLen)
		}
		if !strings.Contains(got, "***") {
			t.Fatalf("маска потеряна: %q", got)
		}
	}
}

// A real multiline secret from Env/Headers, recorded through the probe/note
// path, must not leak into list_servers (probe:false) last_error.
func TestListServersScrubsMultilineSecretInLastError(t *testing.T) {
	secEnv := "line1-secret-env-xyz" + "\n" + "line2-secret-env-abc"
	secHdr := "line1-secret-hdr-xyz" + "\r\n" + "line2-secret-hdr-abc"
	holder := stdio("holder")
	holder.Env = map[string]string{"API_TOKEN": secEnv}
	holder.Headers = map[string]string{"Authorization": "Bearer " + secHdr}
	broken := stdio("broken")
	m := New(&config.Config{Servers: []*config.Server{holder, broken}}, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if srv.Name == "broken" {
			return nil, fmt.Errorf("dial boom: %s | %s", secEnv, secHdr)
		}
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	first := call(t, cs, "list_servers", nil)
	if first.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, first))
	}
	res := call(t, cs, "list_servers", map[string]any{"probe": false})
	if res.IsError {
		t.Fatalf("list_servers probe:false isError: %s", resultText(t, res))
	}
	parts := []string{"line1-secret-env-xyz", "line2-secret-env-abc", "line1-secret-hdr-xyz", "line2-secret-hdr-abc"}
	for i, text := range []string{resultText(t, first), resultText(t, res)} {
		for _, part := range parts {
			if strings.Contains(text, part) {
				t.Fatalf("ответ %d: часть многострочного секрета утекла: %s", i, text)
			}
		}
	}
	var raw struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &raw); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, resultText(t, res))
	}
	var row map[string]any
	for _, r := range raw.Servers {
		if r["name"] == "broken" {
			row = r
		}
	}
	if row == nil {
		t.Fatalf("нет строки broken: %v", raw.Servers)
	}
	lastErr, _ := row["last_error"].(string)
	if lastErr == "" || !strings.Contains(lastErr, "***") {
		t.Fatalf("last_error пуст или без маски: %v", row)
	}
	if strings.ContainsAny(lastErr, "\r\n") {
		t.Fatalf("last_error не в одну строку: %q", lastErr)
	}
	at, _ := row["last_error_at"].(string)
	if at == "" {
		t.Fatalf("нет last_error_at при непустом last_error: %v", row)
	}
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Fatalf("last_error_at не RFC3339: %q: %v", at, err)
	}
}

// last_error is scrubbed when written, so it stays masked after a reload drops
// the server whose secret it echoed.
func TestLastErrorScrubbedAtWriteSurvivesReloadDroppingSecretServer(t *testing.T) {
	secA := "alpha-token-" + "a1b2c3d4e5f6g7h8"
	alpha := stdio("alpha")
	alpha.Env = map[string]string{"API_TOKEN": secA}
	beta := stdio("beta")
	m := New(&config.Config{Servers: []*config.Server{alpha, beta}}, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if srv.Name == "beta" {
			return nil, fmt.Errorf("dial boom: ключ %s отклонён", secA)
		}
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	if res := call(t, cs, "list_servers", nil); res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	if res := m.Reload(reloadCfg(stdio("beta"))); res.Err != "" {
		t.Fatalf("reload: %s", res.Err)
	}
	if e := m.find("alpha"); e != nil {
		t.Fatal("alpha остался после reload")
	}
	e := m.find("beta")
	if e == nil {
		t.Fatal("beta пропал после reload")
	}
	raw, _ := e.lastError()
	if strings.Contains(raw, secA) {
		t.Fatalf("last_error записан сырым секретом: %q", raw)
	}
	if !strings.Contains(raw, "***") {
		t.Fatalf("в записанном last_error нет маски: %q", raw)
	}

	listRes := call(t, cs, "list_servers", map[string]any{"probe": false})
	if listRes.IsError {
		t.Fatalf("list_servers после reload isError: %s", resultText(t, listRes))
	}
	text := resultText(t, listRes)
	if strings.Contains(text, secA) {
		t.Fatalf("секрет удалённого сервера alpha утёк в list_servers: %s", text)
	}
	var out struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("list_servers не JSON: %v (%s)", err, text)
	}
	if len(out.Servers) != 1 || out.Servers[0]["name"] != "beta" {
		t.Fatalf("строки после reload: %v", out.Servers)
	}
	row := out.Servers[0]
	lastErr, _ := row["last_error"].(string)
	if lastErr == "" || !strings.Contains(lastErr, "***") || strings.Contains(lastErr, secA) {
		t.Fatalf("last_error после reload не замаскирован: %v", row)
	}
	at, _ := row["last_error_at"].(string)
	if at == "" {
		t.Fatalf("нет last_error_at при непустом last_error: %v", row)
	}
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Fatalf("last_error_at не RFC3339: %q: %v", at, err)
	}
}

// A failure returned by fn inside withSession (first attempt and the retry
// after reconnect) lands in last_error, scrubbed with the set's secrets.
func TestWithSessionErrorRecordsScrubbedLastError(t *testing.T) {
	secret := "other-server-secret-" + "9a8b7c6d5e4f"
	other := stdio("other")
	other.Env = map[string]string{"API_TOKEN": secret}
	alpha := stdio("alpha")
	m := New(&config.Config{Servers: []*config.Server{alpha, other}}, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	e := m.find("alpha")
	if e == nil {
		t.Fatal("alpha не найден")
	}

	err := m.withSession(context.Background(), e, func(*mcp.ClientSession) error {
		return fmt.Errorf("tools/list failed: token %s", secret)
	})
	if err == nil {
		t.Fatal("withSession вернул nil на ошибке fn")
	}
	if want := "alpha: tools/list failed: token " + secret; err.Error() != want {
		t.Fatalf("текст ошибки %q, ждём %q", err.Error(), want)
	}
	raw, at := e.lastError()
	if raw == "" || at.IsZero() {
		t.Fatalf("ошибка fn не записана в last_error: %q at=%v", raw, at)
	}
	if strings.Contains(raw, secret) {
		t.Fatalf("секрет утёк в last_error: %q", raw)
	}
	if !strings.Contains(raw, "***") {
		t.Fatalf("в last_error нет маски: %q", raw)
	}
	if !strings.HasPrefix(raw, "alpha: ") {
		t.Fatalf("last_error не назвал сервер: %q", raw)
	}

	rows, _ := rawListServers(t, m, context.Background(), map[string]any{"probe": false})
	var alphaRow map[string]any
	for _, row := range rows {
		if row["name"] == "alpha" {
			alphaRow = row
		}
	}
	if alphaRow == nil {
		t.Fatalf("нет строки alpha: %v", rows)
	}
	listed, _ := alphaRow["last_error"].(string)
	if listed == "" || strings.Contains(listed, secret) || !strings.Contains(listed, "***") {
		t.Fatalf("list_servers.last_error не замаскирован: %v", alphaRow)
	}

	calls := 0
	err = m.withSession(context.Background(), e, func(*mcp.ClientSession) error {
		calls++
		if calls == 1 {
			return mcp.ErrConnectionClosed
		}
		return fmt.Errorf("после реконнекта: %s", secret)
	})
	if err == nil {
		t.Fatal("withSession после переподключения вернул nil")
	}
	if calls != 2 {
		t.Fatalf("fn вызвана %d раз, ждём 2", calls)
	}
	raw, _ = e.lastError()
	if strings.Contains(raw, secret) || !strings.Contains(raw, "***") {
		t.Fatalf("last_error после переподключения не заскраблен: %q", raw)
	}
	if !strings.Contains(raw, "после переподключения") {
		t.Fatalf("last_error не назвал ветку переподключения: %q", raw)
	}
}

// ConfigError wins over disabled and probe:false; unknown rows carry no
// "error" key, and an earlier failure lives in last_error, not error.
func TestListServersConfigErrorPrecedenceAndRawKeys(t *testing.T) {
	t.Run("disabled+config error", func(t *testing.T) {
		broken := stdio("broken-off")
		broken.Enabled = false
		broken.ConfigError = "битый конфиг"
		var dials int32
		m := testManager(&config.Config{Servers: []*config.Server{broken}}, &dials, 0)
		t.Cleanup(func() { _ = m.Close() })
		rows, _ := rawListServers(t, m, context.Background(), map[string]any{"probe": false})
		if len(rows) != 1 {
			t.Fatalf("строк %d: %v", len(rows), rows)
		}
		row := rows[0]
		unknown, _ := row["unknown"].(bool)
		if row["state"] != "error" || row["healthy"] != false || unknown {
			t.Fatalf("disabled+ConfigError: %v", row)
		}
		if got, _ := row["error"].(string); got != "битый конфиг" {
			t.Fatalf("error=%v, ждём ConfigError", row["error"])
		}
		if n := atomic.LoadInt32(&dials); n != 0 {
			t.Fatalf("сломанный выключенный сервер поднял %d диалов", n)
		}
	})

	t.Run("probe false+config error", func(t *testing.T) {
		broken := stdio("broken")
		broken.ConfigError = "битый конфиг"
		var dials int32
		m := testManager(&config.Config{Servers: []*config.Server{broken}}, &dials, 0)
		t.Cleanup(func() { _ = m.Close() })
		rows, _ := rawListServers(t, m, context.Background(), map[string]any{"probe": false})
		if len(rows) != 1 {
			t.Fatalf("строк %d: %v", len(rows), rows)
		}
		row := rows[0]
		unknown, _ := row["unknown"].(bool)
		if row["state"] != "error" || row["healthy"] != false || unknown {
			t.Fatalf("probe:false+ConfigError: %v", row)
		}
		if got, _ := row["error"].(string); got != "битый конфиг" {
			t.Fatalf("error=%v, ждём ConfigError", row["error"])
		}
		if n := atomic.LoadInt32(&dials); n != 0 {
			t.Fatalf("probe:false+ConfigError поднял %d диалов", n)
		}
	})

	t.Run("unknown row has no error key", func(t *testing.T) {
		alpha := stdio("alpha")
		var dials int32
		m := testManager(&config.Config{Servers: []*config.Server{alpha}}, &dials, 0)
		t.Cleanup(func() { _ = m.Close() })
		rows, _ := rawListServers(t, m, context.Background(), map[string]any{"probe": false})
		if len(rows) != 1 || rows[0]["state"] != "unknown" {
			t.Fatalf("probe:false: %v", rows)
		}
		if _, ok := rows[0]["error"]; ok {
			t.Fatalf("у unknown есть ключ error: %v", rows[0])
		}
		if _, ok := rows[0]["last_error"]; ok {
			t.Fatalf("у unknown без сбоя есть last_error: %v", rows[0])
		}
		if _, ok := rows[0]["last_error_at"]; ok {
			t.Fatalf("у unknown без сбоя есть last_error_at: %v", rows[0])
		}
	})

	t.Run("old failure lives in last_error for unknown row", func(t *testing.T) {
		m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
		m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
			return nil, fmt.Errorf("нет связи")
		}
		t.Cleanup(func() { _ = m.Close() })
		first, _ := rawListServers(t, m, context.Background(), nil)
		if len(first) != 1 || first[0]["state"] != "error" {
			t.Fatalf("первая проба: %v", first)
		}
		rows, _ := rawListServers(t, m, context.Background(), map[string]any{"probe": false})
		if len(rows) != 1 || rows[0]["state"] != "unknown" || rows[0]["healthy"] != nil {
			t.Fatalf("probe:false после сбоя: %v", rows)
		}
		if _, ok := rows[0]["error"]; ok {
			t.Fatalf("у unknown остался ключ error: %v", rows[0])
		}
		lastErr, _ := rows[0]["last_error"].(string)
		if lastErr == "" {
			t.Fatalf("старая ошибка не в last_error: %v", rows[0])
		}
		if _, ok := rows[0]["last_error_at"]; !ok {
			t.Fatalf("нет last_error_at при непустом last_error: %v", rows[0])
		}
	})
}
