package manager

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Paladin LOW: DELETE /api/env для OpenBao-only секрета получает значение до
// удаления, поэтому эхо значения в ошибке OpenBao не попадает ни в ответ,
// ни в журнал, ни в сохранённый remoteError (и его отдачу GET /api/env).
func TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho(t *testing.T) {
	// Повторяющаяся буква: gitleaks не должен принять тестовое значение за секрет.
	secret := strings.Repeat("q", 24)
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/data/mcp/ONLY_BAO"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"data": map[string]string{"value": secret}},
			})
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/metadata/mcp/ONLY_BAO"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "echo "+secret+"\nWARN forged")
		default:
			http.NotFound(w, r)
		}
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	for _, tc := range []struct {
		name, path string
	}{
		{"store=openbao", "/api/env/ONLY_BAO?store=openbao"},
		{"empty store", "/api/env/ONLY_BAO"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)

			w := e.do(t, http.MethodDelete, tc.path, nil)
			status(t, w, http.StatusInternalServerError)
			body := w.Body.String()
			out := buf.String()
			assertLogClean(t, out)
			if !strings.Contains(out, "секрет не удалён") {
				t.Fatalf("нет записи об ошибке удаления: %q", out)
			}
			if strings.Contains(body, secret) || strings.Contains(out, secret) {
				t.Fatalf("секрет утёк: body=%q log=%q", body, out)
			}
			remoteErr := e.m.sec.RemoteError()
			if remoteErr == "" || strings.Contains(remoteErr, secret) {
				t.Fatalf("RemoteError = %q", remoteErr)
			}

			// GET /api/env отдаёт сохранённый remoteError; значение не всплывает.
			w = e.do(t, http.MethodGet, "/api/env", nil)
			status(t, w, http.StatusOK)
			if got := w.Body.String(); !strings.Contains(got, "remoteError") || strings.Contains(got, secret) {
				t.Fatalf("GET /api/env: %s", got)
			}
		})
	}
}
