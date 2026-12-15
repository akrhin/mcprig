package manager

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Ошибка опроса running-набора не отдаёт его текст клиенту: только id в
// unreachable и Warn в логе; локальная ошибка остановленного набора остаётся
// в errors (её покрывает TestPhase2StatsAndCallsHistoryErrorsVisible).
func TestPhase2CallsRunningErrorStaysUnreachableOnly(t *testing.T) {
	var buf bytes.Buffer
	e := newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "running-err", "servers": []string{"fs"}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	markRunning(e.m, id, serverPort(t, srv))

	w := e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
	status(t, w, http.StatusOK)
	var got callsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Unreachable) != 1 || got.Unreachable[0] != id {
		t.Fatalf("running-набор не в unreachable: %s", w.Body.String())
	}
	if len(got.Errors) != 0 {
		t.Fatalf("текст ошибки running-набора ушёл в errors: %s", w.Body.String())
	}
	if body := w.Body.String(); strings.Contains(body, "вернул 500") || strings.Contains(body, "running-err:") {
		t.Fatalf("ответ содержит причину ошибки running-набора: %s", body)
	}
	logged := buf.String()
	if !strings.Contains(logged, "calls: история набора недоступна") || !strings.Contains(logged, id) ||
		!strings.Contains(logged, "вернул 500") {
		t.Fatalf("ошибка running-набора не залогирована с причиной: %s", logged)
	}
}
