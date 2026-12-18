package httplisten

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// rawSink пишет атрибуты без экранирования slog: так видно, что
// safelog.Value действительно вычистил CR/LF до записи.
type rawSink struct{ buf bytes.Buffer }

func (h *rawSink) Enabled(context.Context, slog.Level) bool { return true }
func (h *rawSink) Handle(_ context.Context, r slog.Record) error {
	h.buf.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		h.buf.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	h.buf.WriteByte('\n')
	return nil
}
func (h *rawSink) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *rawSink) WithGroup(string) slog.Handler      { return h }

// logRequests не пишет заголовки/тело/query (включая token в /tool-out) и
// очищает method/path/remote от переводов строк.
func TestPhase7LogRequestsNoCredentialsOrForgedLines(t *testing.T) {
	sink := &rawSink{}
	log := slog.New(sink)
	h := logRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), log)

	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/mcp?access_token=QUERY_SECRET", nil)
	r.Method = "POST\nWARN forged"
	r.URL.Path = "/mcp\nWARN path"
	r.RemoteAddr = "127.0.0.1:1\nWARN remote"
	r.Header.Set("Authorization", "Bearer HEADER_SECRET")
	r.Header.Set("X-Api-Key", "X_API_SECRET")
	r.Header.Set("Cookie", "session=COOKIE_SECRET")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusNoContent {
		t.Fatalf("статус=%d", w.Code)
	}
	out := sink.buf.String()
	for _, secret := range []string{"QUERY_SECRET", "HEADER_SECRET", "X_API_SECRET", "COOKIE_SECRET", "Authorization", "Cookie"} {
		if strings.Contains(out, secret) {
			t.Fatalf("в access-журнал просочился %q: %q", secret, out)
		}
	}
	if strings.Count(out, "\n") != 1 || strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") {
		t.Fatalf("враждебные поля подделали строку журнала: %q", out)
	}
	for _, want := range []string{"http", "method=POSTWARN forged", "path=/mcpWARN path", "remote=127.0.0.1:1WARN remote"} {
		if !strings.Contains(out, want) {
			t.Fatalf("в журнале нет %q: %q", want, out)
		}
	}
}

// Предупреждения tool-out (env и transport.toolOutTtl) не дают подделать
// строку через значение переменной/конфига.
func TestPhase7ToolOutWarningsStripControlChars(t *testing.T) {
	t.Setenv("MCPRIG_TOOLOUT_TTL", "bad\nWARN env")
	sink := &rawSink{}
	cfg := &config.Config{Transport: &config.HTTPTransport{
		AllowAnonymous: true,
		AllowedHosts:   []string{"127.0.0.1"},
		ToolOutTTL:     "bad\nWARN cfg",
	}}
	if _, err := New(cfg, testServer(), slog.New(sink), nil); err != nil {
		t.Fatalf("New: %v", err)
	}
	out := sink.buf.String()
	if !strings.Contains(out, "tool-out") || !strings.Contains(out, "WARN env") || !strings.Contains(out, "WARN cfg") {
		t.Fatalf("нет предупреждений tool-out: %q", out)
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") {
		t.Fatalf("предупреждение tool-out содержит сырой перевод строки: %q", out)
	}
	if lines := strings.Count(out, "\n"); lines != 2 {
		t.Fatalf("ожидались 2 записи предупреждений, got %d: %q", lines, out)
	}
}
