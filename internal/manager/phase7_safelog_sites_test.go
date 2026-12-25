package manager

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (b *phase2SyncBuffer) Reset() {
	b.mu.Lock()
	b.buf.Reset()
	b.mu.Unlock()
}

func assertLogClean(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "\r") || strings.Contains(out, `\r`) ||
		strings.Contains(out, "\nWARN") || strings.Contains(out, `\nWARN`) {
		t.Fatalf("в журнале сырой или экранированный перевод строки: %q", out)
	}
}

// CSRF-логи и fail(): method/path/origin/host/ua очищены, токены и cookie не
// попадают в журнал.
func TestPhase7CSRFAndFailLogsSanitizedWithoutCredentials(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)

	req := httptest.NewRequest(http.MethodPost, "http://example.com/api/servers?token=QUERY_SECRET", nil)
	req.Host = "example.com"
	req.URL.Path = "/api/servers\nWARN path"
	req.Header.Set("Origin", "http://evil.example\nWARN origin")
	req.Header.Set("X-Forwarded-Host", "evil.example\nWARN xfh")
	req.Header.Set("User-Agent", "agent\nWARN ua")
	req.Header.Set("Authorization", "Bearer HDR_SECRET")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "COOKIE_SECRET"})
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin: статус %d, ждали 403 (%s)", w.Code, w.Body.String())
	}
	out := buf.String()
	assertLogClean(t, out)
	for _, secret := range []string{"QUERY_SECRET", "HDR_SECRET", "COOKIE_SECRET", "Authorization", "Cookie"} {
		if strings.Contains(out, secret) {
			t.Fatalf("в журнал просочился %q: %q", secret, out)
		}
	}
	for _, want := range []string{"csrf: origin не совпал", "evil.exampleWARN origin", "evil.exampleWARN xfh", "agentWARN ua"} {
		if !strings.Contains(out, want) {
			t.Fatalf("в журнале нет %q: %q", want, out)
		}
	}

	// Origin: null с сессионной cookie — отказ и отдельная строка.
	buf.Reset()
	req = httptest.NewRequest(http.MethodPost, "http://example.com/api/state", nil)
	req.Host = "example.com"
	req.URL.Path = "/api/state\nWARN null"
	req.Header.Set("Origin", "null")
	req.Header.Set("User-Agent", "ua\nWARN nullua")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "COOKIE_SECRET_NULL"})
	w = httptest.NewRecorder()
	e.m.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("Origin:null+cookie: статус %d, ждали 403", w.Code)
	}
	out = buf.String()
	assertLogClean(t, out)
	if strings.Contains(out, "COOKIE_SECRET_NULL") || !strings.Contains(out, "csrf: Origin: null с сессионной cookie") ||
		!strings.Contains(out, "/api/stateWARN null") || !strings.Contains(out, "uaWARN nullua") {
		t.Fatalf("лог Origin:null+cookie: %q", out)
	}

	// Origin: null без cookie — не отказ, но строка в журнале.
	buf.Reset()
	req = httptest.NewRequest(http.MethodPost, "http://example.com/api/state", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "null")
	req.Header.Set("User-Agent", "ua\nWARN anon")
	w = httptest.NewRecorder()
	e.m.ServeHTTP(w, req)
	out = buf.String()
	assertLogClean(t, out)
	if !strings.Contains(out, "csrf: Origin: null без cookie") || !strings.Contains(out, "uaWARN anon") {
		t.Fatalf("лог Origin:null без cookie: %q", out)
	}

	// fail(): ошибка 500 с переводами строк и заголовком Authorization.
	buf.Reset()
	req = httptest.NewRequest(http.MethodPost, "http://example.com/api/state", nil)
	req.Method = "POST\nWARN method"
	req.URL.Path = "/api/path\nWARN failpath"
	req.Header.Set("Authorization", "Bearer FAIL_HDR_SECRET")
	w = httptest.NewRecorder()
	e.m.fail(w, req, errors.New("boom\nWARN err"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("fail: статус %d", w.Code)
	}
	out = buf.String()
	assertLogClean(t, out)
	if strings.Contains(out, "FAIL_HDR_SECRET") || strings.Contains(out, "Authorization") {
		t.Fatalf("fail() записал заголовок: %q", out)
	}
	for _, want := range []string{"ошибка API", "POSTWARN method", "/api/pathWARN failpath", "boomWARN err"} {
		if !strings.Contains(out, want) {
			t.Fatalf("fail(): нет %q в %q", want, out)
		}
	}
}

// Паника обработчика: path и текст паники очищены до записи.
func TestPhase7PanicLogSanitized(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	prev := writeAtomic
	writeAtomic = func(string, []byte) error { panic("boom\nWARN forged") }
	t.Cleanup(func() { writeAtomic = prev })

	w := e.do(t, http.MethodPut, "/api/env/PANIC_A", map[string]any{"value": "x"})
	status(t, w, http.StatusInternalServerError)
	out := buf.String()
	assertLogClean(t, out)
	for _, want := range []string{"паника в обработчике", "boomWARN forged", "path=/api/env/PANIC_A"} {
		if !strings.Contains(out, want) {
			t.Fatalf("лог паники: нет %q в %q", want, out)
		}
	}
}

// OpenBao возвращает в теле ошибки секрет группы и перевод строки: в ответ и
// журнал секрет не уходит (scrubClientError + safelog.Value).
func TestPhase7EnvOpenBaoLogScrubsEchoedSecret(t *testing.T) {
	// Значение под нестандартным именем K проходит по форме случайного токена
	// (33 символа, регистры+цифра), а не по имени; gitleaks-безопасный повтор.
	secret := strings.Repeat("Zz9", 11)
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "echo "+secret+"\nWARN forged")
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServerWithEnv(t, "leaker", map[string]string{"K": secret})
	e.addSet(t, "main", "leaker")

	for _, tc := range []struct {
		method, path, wantLog string
	}{
		{http.MethodPut, "/api/env/LEAK", "секрет не сохранён"},
		{http.MethodDelete, "/api/env/LEAK?store=openbao", "секрет не удалён"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			buf.Reset()
			var body any
			if tc.method == http.MethodPut {
				body = map[string]any{"value": secret, "store": "openbao"}
			}
			w := e.do(t, tc.method, tc.path, body)
			status(t, w, http.StatusInternalServerError)
			out := buf.String()
			assertLogClean(t, out)
			if !strings.Contains(out, tc.wantLog) {
				t.Fatalf("нет %q в журнале: %q", tc.wantLog, out)
			}
			if strings.Contains(out, secret) || strings.Contains(w.Body.String(), secret) {
				t.Fatalf("секрет утёк: log=%q body=%q", out, w.Body.String())
			}
		})
	}
}

// Путь с переводом строки в предупреждении loadEnvFile очищен.
func TestPhase7SecretsWarnPathSanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("перевод строки в имени каталога запрещён Windows")
	}
	dir := filepath.Join(t.TempDir(), "data\nWARN dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "env.json")
	if err := os.WriteFile(path, []byte(`{"BAD":123}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	if _, err := loadEnvFile(path); err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	out := buf.String()
	assertLogClean(t, out)
	if !strings.Contains(out, "env.json: нестроковое значение пропущено") || !strings.Contains(out, "dataWARN dir") {
		t.Fatalf("лог loadEnvFile: %q", out)
	}
	if strings.Contains(out, `data\nWARN`) || strings.Contains(out, "data\nWARN") {
		t.Fatalf("путь с переводом строки не очищен: %q", out)
	}
}

// Пути каталога наборов и файла одобрений в логах карантина очищены.
func TestPhase7BrowseQuarantineLogsSanitizePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("перевод строки в имени каталога запрещён Windows")
	}
	dataDir := filepath.Join(t.TempDir(), "data\nWARN dir")
	if err := os.MkdirAll(filepath.Join(dataDir, "sets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dataDir, "sets")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "sets"), []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &captureHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	b := newBrowser(nil, "test", dataDir, nil)
	tool := &mcp.Tool{Name: "t", InputSchema: map[string]any{"type": "object"}}
	if _, denied := b.quarantine("srv", tool); !denied {
		t.Fatal("сбой чтения каталога наборов не отклонил вызов")
	}
	rec, n := h.find("карантин: каталог наборов не прочитан — вызов отклонён")
	if n != 1 {
		t.Fatalf("строк лога карантина (readdir): %d", n)
	}
	if strings.ContainsAny(rec.attrs["path"], "\r\n") || strings.Contains(rec.attrs["err"], "\r\n") ||
		!strings.Contains(rec.attrs["path"], "dataWARN dir") {
		t.Fatalf("readdir path/err не очищены: %+v", rec.attrs)
	}

	h.recs = nil
	if err := os.Remove(filepath.Join(dataDir, "sets")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "sets", "s1", "tools.lock.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, denied := b.quarantine("s1", tool); !denied {
		t.Fatal("сбой чтения файла одобрений не отклонил вызов")
	}
	rec, n = h.find("карантин: файл одобрений не прочитан — вызов отклонён")
	if n != 1 {
		t.Fatalf("строк лога карантина (lock): %d", n)
	}
	if strings.ContainsAny(rec.attrs["path"], "\r\n") || strings.ContainsAny(rec.attrs["err"], "\r\n") ||
		!strings.Contains(rec.attrs["path"], "dataWARN dir") {
		t.Fatalf("lock path/err не очищены: %+v", rec.attrs)
	}
}
