package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
)

// Фаза 2, п.4 (CLI): отсутствие reload.request — не ошибка, битый файл и сбой
// записи reload.status отражаются в результате reloadOnce.
func TestPhase2ReloadNonceAndStatusErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := readReloadNonce(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("нет reload.request: err = %v", err)
	}
	cfgPath := filepath.Join(dir, "servers.json")
	writeServers(t, cfgPath, `{"servers":[]}`)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr := mcpserver.New(cfg, "test", nil)
	defer mgr.Close()

	if err := os.WriteFile(filepath.Join(dir, "reload.request"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := reloadOnce(mgr, nil, cfgPath, quietLog())
	if !strings.Contains(res.Err, "reload.request не прочитан") {
		t.Fatalf("res.Err при битом reload.request = %q", res.Err)
	}
	ack, err := os.ReadFile(filepath.Join(dir, "reload.status"))
	if err != nil {
		t.Fatalf("reload.status: %v", err)
	}
	var written struct {
		Nonce string `json:"nonce"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(ack, &written); err != nil || written.Nonce != "" || !strings.Contains(written.Error, "reload.request не прочитан") {
		t.Fatalf("ack без метки должен нести причину: %s, %v", ack, err)
	}

	if err := os.Remove(filepath.Join(dir, "reload.status")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "reload.status"), 0o700); err != nil {
		t.Fatal(err)
	}
	res = reloadOnce(mgr, nil, cfgPath, quietLog())
	if !strings.Contains(res.Err, "reload.status не записан") {
		t.Fatalf("res.Err при незаписанном reload.status = %q", res.Err)
	}
}

// Фаза 2, п.8: сбой /api/calls (HTTP 500 или битый JSON) не печатается как
// «0 инструментов», а помечается ошибкой в человеческом и JSON-выводе.
func TestPhase2StatusUsageErrorNotShownAsZero(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"http500", http.StatusInternalServerError, `{"error":"битая статистика"}`},
		{"badjson", http.StatusOK, `{не json`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/healthz":
					_, _ = w.Write([]byte(`{"status":"ok"}`))
				case "/api/state":
					_, _ = w.Write([]byte(`{"sets":[{"id":"main","port":9101,"keys":[{"id":"k"}],"runtime":{"running":true,"port":9101}}]}`))
				case "/api/calls":
					w.WriteHeader(tc.code)
					_, _ = w.Write([]byte(tc.body))
				}
			}))
			defer srv.Close()

			var runErr error
			out := captureStdout(t, func() {
				runErr = runStatus([]string{"--panel", srv.URL})
			})
			if runErr != nil {
				t.Fatalf("status: %v", runErr)
			}
			if !strings.Contains(out, "ошибка: /api/calls") || !strings.Contains(out, "—") {
				t.Fatalf("сбой /api/calls не отражён в таблице:\n%s", out)
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "main") && strings.Contains(line, " 0 ") {
					t.Fatalf("сбой выглядит как 0 инструментов: %s", line)
				}
			}

			out = captureStdout(t, func() {
				runErr = runStatus([]string{"--panel", srv.URL, "--json"})
			})
			if runErr != nil {
				t.Fatalf("status --json: %v", runErr)
			}
			var rep statusReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("json: %v", err)
			}
			if len(rep.Sets) != 1 || !strings.Contains(rep.Sets[0].UsageError, "/api/calls") {
				t.Fatalf("usageError в JSON = %+v", rep.Sets)
			}
		})
	}
}

// Фаза 2, п.13: ошибка записи в stdout возвращается из runLogsContext, чтобы
// процесс завершился с ненулевым кодом, а не 0.
func TestPhase2LogsStdoutErrorReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"logs":["line1"]}`))
	}))
	defer srv.Close()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()

	err = runLogsContext(context.Background(), &logsConfig{Panel: srv.URL, Set: "main", Lines: 10})
	if err == nil || !strings.Contains(err.Error(), "запись вывода лога") {
		t.Fatalf("err = %v, ждали ошибку записи stdout", err)
	}
}
