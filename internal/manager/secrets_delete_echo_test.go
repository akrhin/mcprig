package manager

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Paladin LOW: DELETE /api/env для OpenBao-only секрета получает значение до
// удаления, поэтому эхо значения в ошибке OpenBao не попадает ни в ответ,
// ни в журнал, ни в сохранённый remoteError (и его отдачу GET /api/env).
// Длинное значение маскируется `***` с сохранением контекста; 7 байт дают
// generic-причину без исходных деталей/путей.
func TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho(t *testing.T) {
	for _, val := range []struct {
		name   string
		secret string
		short  bool
	}{
		// Повторяющаяся буква: gitleaks не должен принять тестовое значение за секрет.
		{"24 bytes", strings.Repeat("q", 24), false},
		{"7 bytes", strings.Repeat("w", 7), true},
	} {
		for _, tc := range []struct {
			name, path string
		}{
			{"store=openbao", "/api/env/ONLY_BAO?store=openbao"},
			{"empty store", "/api/env/ONLY_BAO"},
		} {
			t.Run(val.name+"/"+tc.name, func(t *testing.T) {
				secret := val.secret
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

				buf, log := phase2BufferLog(t)
				e := newEnvLog(t, AuthOptions{Off: true}, log)

				w := e.do(t, http.MethodDelete, tc.path, nil)
				status(t, w, http.StatusInternalServerError)
				body := w.Body.String()
				out := buf.String()
				assertLogClean(t, out)
				if !strings.Contains(out, "секрет не удалён") || !strings.Contains(out, "name=ONLY_BAO") {
					t.Fatalf("нет записи об ошибке удаления: %q", out)
				}
				remoteErr := e.m.sec.RemoteError()
				if remoteErr == "" {
					t.Fatal("RemoteError пуст после сбоя OpenBao")
				}

				// GET /api/env отдаёт сохранённый remoteError; значение не всплывает.
				w = e.do(t, http.MethodGet, "/api/env", nil)
				status(t, w, http.StatusOK)
				got := w.Body.String()
				if !strings.Contains(got, "remoteError") {
					t.Fatalf("GET /api/env без remoteError: %s", got)
				}

				for _, form := range scrubForms(secret) {
					if strings.Contains(body, form) || strings.Contains(out, form) ||
						strings.Contains(remoteErr, form) || strings.Contains(got, form) {
						t.Fatalf("секрет %q утёк: body=%q log=%q remoteError=%q get=%q",
							form, body, out, remoteErr, got)
					}
				}
				channels := []struct {
					name, text string
				}{
					{"body", body}, {"log", out}, {"remoteError", remoteErr}, {"get", got},
				}
				if val.short {
					if remoteErr != shortValueRedacted {
						t.Fatalf("RemoteError = %q, ждали generic %q", remoteErr, shortValueRedacted)
					}
					if !strings.Contains(body, "не удалось удалить секрет ONLY_BAO: "+shortValueRedacted) {
						t.Fatalf("ответ без generic-причины: %q", body)
					}
					for _, ch := range channels {
						if !strings.Contains(ch.text, shortValueRedacted) {
							t.Fatalf("%s без generic-причины: %q", ch.name, ch.text)
						}
						for _, leak := range []string{"WARN forged", "echo", "OpenBao", "Internal Server Error", e.dir} {
							if strings.Contains(ch.text, leak) {
								t.Fatalf("%s содержит сырые детали %q: %q", ch.name, leak, ch.text)
							}
						}
					}
				} else {
					for _, ch := range channels {
						if !strings.Contains(ch.text, "***") || !strings.Contains(ch.text, "WARN forged") ||
							!strings.Contains(ch.text, "OpenBao: 500 Internal Server Error: echo ***") {
							t.Fatalf("%s потерял контекст/маску длинного значения: %q", ch.name, ch.text)
						}
					}
				}
			})
		}
	}
}

// Короткий секрет PUT /api/env (OpenBao) — эхо 7-байтного значения не
// попадает ни в ответ, ни в журнал, ни в remoteError/GET /api/env: вместо
// деталей возвращается generic-причина.
func TestPhase7EnvPutOpenBaoShortSecretScrubsEcho(t *testing.T) {
	secret := strings.Repeat("w", 7)
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/data/mcp/SHORT_PUT") {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "echo "+secret+"\nWARN forged")
			return
		}
		http.NotFound(w, r)
	}))
	defer bao.Close()
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "bao-token-test")

	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)

	w := e.do(t, http.MethodPut, "/api/env/SHORT_PUT", map[string]any{"value": secret, "store": "openbao"})
	status(t, w, http.StatusInternalServerError)
	body := w.Body.String()
	out := buf.String()
	assertLogClean(t, out)
	if !strings.Contains(out, "секрет не сохранён") || !strings.Contains(out, "name=SHORT_PUT") ||
		!strings.Contains(out, "status=500") {
		t.Fatalf("нет записи об ошибке сохранения: %q", out)
	}
	remoteErr := e.m.sec.RemoteError()
	if remoteErr != shortValueRedacted {
		t.Fatalf("RemoteError = %q, ждали generic %q", remoteErr, shortValueRedacted)
	}
	if !strings.Contains(body, "не удалось сохранить секрет SHORT_PUT: "+shortValueRedacted) {
		t.Fatalf("ответ без generic-причины: %q", body)
	}
	w = e.do(t, http.MethodGet, "/api/env", nil)
	status(t, w, http.StatusOK)
	got := w.Body.String()
	var list struct {
		RemoteError string `json:"remoteError"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("разбор GET /api/env: %v", err)
	}
	if list.RemoteError != shortValueRedacted {
		t.Fatalf("GET /api/env remoteError = %q, ждали generic", list.RemoteError)
	}
	channels := []struct {
		name, text string
	}{
		{"body", body}, {"log", out}, {"remoteError", remoteErr}, {"get", got},
	}
	for _, ch := range channels {
		if !strings.Contains(ch.text, shortValueRedacted) {
			t.Fatalf("%s без generic-причины: %q", ch.name, ch.text)
		}
		for _, leak := range append(scrubForms(secret), "WARN forged", "echo", "OpenBao", "Internal Server Error", e.dir) {
			if strings.Contains(ch.text, leak) {
				t.Fatalf("%s содержит сырые детали %q: %q", ch.name, leak, ch.text)
			}
		}
	}
}

// Короткий секрет в любом виде — в токене, JSON/URL-escaped, коллизия «x» —
// даёт только generic-причину: исходные слова и пути не фигурируют и не
// искажаются, а structured name/source/status/err остаются в журнале.
func TestPhase7EnvShortSecretReturnsGeneric(t *testing.T) {
	for _, tc := range []struct {
		name, secret, envName, cause string
		leaks                        []string
	}{
		{
			name:    "embedded 7 bytes",
			secret:  "1234567",
			envName: "EMBED",
			cause:   `echo pre1234567post and 1234567 and post1234567pre`,
			leaks:   []string{"1234567", "pre1234567post", "post1234567pre"},
		},
		{
			name:    "quoted escaped",
			secret:  `a"b`,
			envName: "ESCAPED",
			cause:   `echo a"b and a\"b and a%22b`,
			leaks:   []string{`a"b`, `a\"b`, "a%22b"},
		},
		{
			name:    "collision x",
			secret:  "x",
			envName: "COLLIDE",
			cause:   `echo "x" in kimi-fix2 exists x value=x /tmp/x-path/file`,
			leaks:   []string{"x", "kimi-fix2", "exists", "/tmp/x-path/file", "value=x", "e***ists", "ki***"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/data/mcp/"+tc.envName) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, tc.cause)
					return
				}
				http.NotFound(w, r)
			}))
			defer bao.Close()
			t.Setenv("BAO_ADDR", bao.URL)
			t.Setenv("BAO_TOKEN", "bao-token-test")

			buf, log := phase2BufferLog(t)
			e := newEnvLog(t, AuthOptions{Off: true}, log)

			w := e.do(t, http.MethodPut, "/api/env/"+tc.envName, map[string]any{"value": tc.secret, "store": "openbao"})
			status(t, w, http.StatusInternalServerError)
			body := w.Body.String()
			out := buf.String()
			assertLogClean(t, out)
			if !strings.Contains(out, "секрет не сохранён") || !strings.Contains(out, "name="+tc.envName) ||
				!strings.Contains(out, "status=500") {
				t.Fatalf("нет записи об ошибке сохранения: %q", out)
			}
			remoteErr := e.m.sec.RemoteError()
			if remoteErr != shortValueRedacted {
				t.Fatalf("RemoteError = %q, ждали generic %q", remoteErr, shortValueRedacted)
			}
			if !strings.Contains(body, "не удалось сохранить секрет "+tc.envName+": "+shortValueRedacted) {
				t.Fatalf("ответ без generic-причины: %q", body)
			}
			w = e.do(t, http.MethodGet, "/api/env", nil)
			status(t, w, http.StatusOK)
			got := w.Body.String()
			var list struct {
				RemoteError string `json:"remoteError"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
				t.Fatalf("разбор GET /api/env: %v", err)
			}
			if list.RemoteError != shortValueRedacted {
				t.Fatalf("GET /api/env remoteError = %q, ждали generic", list.RemoteError)
			}

			leaks := append(append([]string(nil), tc.leaks...), scrubForms(tc.secret)...)
			leaks = append(leaks, "echo", "WARN forged", "OpenBao", "Internal Server Error", e.dir)
			for _, ch := range []struct {
				name, text string
			}{
				{"body", body}, {"log", out}, {"remoteError", remoteErr}, {"get", got},
			} {
				if !strings.Contains(ch.text, shortValueRedacted) {
					t.Fatalf("%s без generic-причины: %q", ch.name, ch.text)
				}
				for _, leak := range leaks {
					if strings.Contains(ch.text, leak) {
						t.Fatalf("%s содержит сырые детали %q: %q", ch.name, leak, ch.text)
					}
				}
			}
		})
	}
}

// scrubForms — сырое значение и его URL/JSON-экранированные формы, если они
// отличаются: ответ API и журнал могут экранировать символы значения.
func scrubForms(secret string) []string {
	forms := []string{secret}
	if q := url.QueryEscape(secret); q != secret {
		forms = append(forms, q)
	}
	if b, err := json.Marshal(secret); err == nil {
		if s := strings.Trim(string(b), `"`); s != secret {
			forms = append(forms, s)
		}
	}
	return forms
}
