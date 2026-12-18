package manager

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/registry"
)

// /api/* ответы не должны кэшироваться: состояние и ошибки меняются между
// запросами, а промежуточный кэш вернул бы старый ответ после правки.
func TestPhase7APIResponsesNoStore(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/state", http.StatusOK},
		{http.MethodGet, "/api/no-such-route", http.StatusNotFound},
		{http.MethodPost, "/api/nope", http.StatusNotFound},
	} {
		w := e.do(t, tc.method, tc.path, nil)
		if w.Code != tc.want {
			t.Fatalf("%s %s: status %d, ждали %d", tc.method, tc.path, w.Code, tc.want)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s %s: Cache-Control = %q, ждали no-store", tc.method, tc.path, cc)
		}
	}
}

// POST /api/servers с маской "***" не сохраняет литерал: сохранённого значения
// у нового сервера нет, ключ отбрасывается — в registry.json звёзд нет.
func TestPhase7ServerPostDropsMaskedSecrets(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "mask-post", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"oauth":   map[string]any{"clientId": "cid", "clientSecret": "***"},
		"env":     map[string]string{"API_TOKEN": "***", "PLAIN": "v"},
		"headers": map[string]string{"X-Token": "***", "X-Plain": "v"},
	})
	status(t, w, http.StatusCreated)
	if body := w.Body.String(); strings.Contains(body, "***") {
		t.Fatalf("ответ POST содержит маску: %s", body)
	}
	raw, err := os.ReadFile(filepath.Join(e.dir, registry.RegistryFile))
	if err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	if strings.Contains(string(raw), "***") {
		t.Fatalf("registry.json сохранил маску: %s", raw)
	}
	srv := e.m.store.Server("mask-post")
	if srv == nil {
		t.Fatal("сервер не найден после POST")
	}
	if srv.OAuth == nil || srv.OAuth.ClientSecret != "" || srv.OAuth.ClientID != "cid" {
		t.Fatalf("oauth после POST: %+v", srv.OAuth)
	}
	if _, ok := srv.Env["API_TOKEN"]; ok {
		t.Fatalf("env сохранил маску: %v", srv.Env)
	}
	if srv.Env["PLAIN"] != "v" {
		t.Fatalf("env потерял обычное значение: %v", srv.Env)
	}
	if _, ok := srv.Headers["X-Token"]; ok {
		t.Fatalf("headers сохранили маску: %v", srv.Headers)
	}
	if srv.Headers["X-Plain"] != "v" {
		t.Fatalf("headers потеряли обычное значение: %v", srv.Headers)
	}
}

// Сырой err в fail() и env-логах проходит safelog.Value: CR/LF из текста
// ошибки не подделывают новую строку журнала.
func TestPhase7FailAndEnvLogsSanitizeError(t *testing.T) {
	const injected = "boom\nlevel=ERROR msg=\"fake\"\r"
	checkClean := func(t *testing.T, logged string) {
		t.Helper()
		if !strings.Contains(logged, "boom") {
			t.Fatalf("причина ошибки не залогирована: %q", logged)
		}
		if strings.Contains(logged, `\n`) || strings.Contains(logged, `\r`) ||
			strings.Contains(logged, "\nlevel=ERROR") {
			t.Fatalf("err с переводом строки подделал запись журнала: %q", logged)
		}
	}
	t.Run("fail", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		e := newEnvLog(t, AuthOptions{Off: true}, log)
		r := httptest.NewRequest(http.MethodPut, "/api/pets", nil)
		w := httptest.NewRecorder()
		e.m.fail(w, r, errors.New(injected))
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("fail status = %d", w.Code)
		}
		checkClean(t, buf.String())
	})
	t.Run("notify", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		n := newNotifier(log)
		if err := n.sendFailed(notifyEvent{Set: "s", Event: "e"}, errors.New(injected)); err == nil {
			t.Fatal("sendFailed не вернул ошибку")
		}
		checkClean(t, buf.String())
	})
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run("env "+method, func(t *testing.T) {
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)
			// Длинное значение: короткое (<8) дало бы generic-причину без сырого
			// err, а этот кейс проверяет очистку переводов строк в журнале.
			const value = "long-enough-secret"
			var body any
			if method == http.MethodPut {
				body = map[string]any{"value": value}
			}
			if method == http.MethodDelete {
				// Сначала секрет должен существовать: DeleteFrom без него — 200.
				status(t, e.do(t, http.MethodPut, "/api/env/DB_TOKEN", map[string]any{"value": value}), http.StatusOK)
			}
			prev := writeAtomic
			writeAtomic = func(string, []byte) error { return errors.New(injected) }
			t.Cleanup(func() { writeAtomic = prev })
			w := e.do(t, method, "/api/env/DB_TOKEN", body)
			status(t, w, http.StatusInternalServerError)
			checkClean(t, buf.String())
		})
	}
}

// SEC-04: короткий MCPRIG_PROXY_SECRET пишет предупреждение, но не запрещает
// старт; proxy-режим продолжает работать с этим секретом.
func TestPhase7ShortProxySecretWarnsAndStarts(t *testing.T) {
	buf, log := phase2BufferLog(t)
	const secret = "short-secret-123"
	e := newEnvLog(t, AuthOptions{ProxySecret: secret}, log)
	if !strings.Contains(buf.String(), "MCPRIG_PROXY_SECRET короче 32 символов") {
		t.Fatalf("нет предупреждения о коротком секрете: %q", buf.String())
	}
	if e.m.auth.mode != modeProxy {
		t.Fatalf("режим %q, ждали proxy", e.m.auth.mode)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	req.Host = "example.com"
	req.Header.Set("Remote-User", "alice")
	req.Header.Set("X-MCP-Proxy-Secret", secret)
	rec := httptest.NewRecorder()
	e.m.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("запрос с коротким proxy-секретом: HTTP %d %s", rec.Code, rec.Body.String())
	}
}
