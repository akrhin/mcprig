package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// M9 (CLI): HTTP 200 с unreachable/errors — не пустой журнал. Существующая
// ошибка получения usage должна попасть в человеческий и JSON-вывод, а не
// выглядеть как честный ноль инструментов.
func TestP6StatusUsageUnreachableAndErrors(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"unreachable", `{"set":"main","calls":[],"counters":[],"unreachable":["main"],"schema":{"tools":2}}`},
		{"errors", `{"set":"main","calls":[],"counters":[],"errors":["main: raw-2026-12-30.jsonl: boom"],"schema":{"tools":2}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/healthz":
					_, _ = w.Write([]byte(`{"status":"ok"}`))
				case "/api/state":
					_, _ = w.Write([]byte(`{"sets":[{"id":"main","port":9101,"keys":[{"id":"k"}],"runtime":{"running":true,"port":9101}}]}`))
				case "/api/calls":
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
			if !strings.Contains(out, "ошибка: /api/calls") {
				t.Fatalf("недоступность истории не отражена в таблице:\n%s", out)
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
			if rep.Sets[0].Tools != 0 {
				t.Fatalf("недоступный набор показал число инструментов: %+v", rep.Sets[0])
			}
		})
	}
}

// M9 (CLI): честный пустой журнал (без unreachable/errors) остаётся пустым,
// но не помечается ошибкой.
func TestP6StatusEmptyJournalIsNotError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/state":
			_, _ = w.Write([]byte(`{"sets":[{"id":"main","port":9101,"keys":[{"id":"k"}],"runtime":{"running":true,"port":9101}}]}`))
		case "/api/calls":
			_, _ = w.Write([]byte(`{"set":"main","calls":[],"counters":[],"schema":{"tools":2}}`))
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
	if strings.Contains(out, "ошибка:") {
		t.Fatalf("пустой журнал показан ошибкой:\n%s", out)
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
	if len(rep.Sets) != 1 || rep.Sets[0].UsageError != "" || rep.Sets[0].Tools != 2 {
		t.Fatalf("пустой журнал искажён: %+v", rep.Sets)
	}
}
