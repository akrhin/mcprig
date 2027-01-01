package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func p6WarmMCPHandler() http.Handler {
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	srv.AddTool(
		&mcp.Tool{Name: "list_servers", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"servers":[{"name":"a"}]}`}}}, nil
		},
	)
	srv.AddTool(
		&mcp.Tool{Name: "list_commands", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"a":[{"name":"run"}]}`}}}, nil
		},
	)
	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
}

// p6WarmJSONError разбирает -json вывод warm и возвращает error строку:
// пути Windows в сыром JSON экранированы обратными слэшами.
func p6WarmJSONError(t *testing.T, out string) string {
	t.Helper()
	var results []struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatalf("JSON warm: %v\n%s", err, out)
	}
	if len(results) != 1 {
		t.Fatalf("результатов %d, want 1:\n%s", len(results), out)
	}
	return results[0].Error
}

// Прямой --url без ключа пробует анонимное соединение открытого набора.
func TestP6WarmDirectURLOpenAnonymous(t *testing.T) {
	isolateConfigDir(t)
	t.Setenv("MCPRIG_TOKEN", "")
	var mu sync.Mutex
	var auths []string
	handler := p6WarmMCPHandler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	var runErr error
	out := captureStdout(t, func() {
		runErr = runWarm([]string{"--url", ts.URL + "/mcp", "--set", "outer", "--timeout", "5s", "--json"})
	})
	if runErr != nil {
		t.Fatalf("открытый набор по --url без ключа: %v\n%s", runErr, out)
	}
	var results []warmResult
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatalf("JSON warm: %v\n%s", err, out)
	}
	if len(results) != 1 || results[0].Error != "" || results[0].Tools != 1 {
		t.Fatalf("результат прогрева: %+v", results)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auths) == 0 {
		t.Fatal("анонимный запрос не дошёл до сервера")
	}
	for i, auth := range auths {
		if auth != "" {
			t.Fatalf("запрос %d послал Authorization=%q без ключа", i, auth)
		}
	}
}

// Закрытый набор без ключа (имя резолвит панель, o.URL пуст) всё ещё требует
// ключ и не ходит на сервер.
func TestP6WarmResolvedClosedSetNeedsToken(t *testing.T) {
	isolateConfigDir(t)
	t.Setenv("MCPRIG_TOKEN", "")
	hits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()

	o := &warmConfig{Timeout: 5 * time.Second}
	res := warmEndpoint(context.Background(), o, "closed", ts.URL+"/mcp")
	if !strings.Contains(res.Error, "нет токена набора") || !strings.Contains(res.Error, "mcprig init") {
		t.Fatalf("ошибка без подсказки ключа: %q", res.Error)
	}
	if hits != 0 {
		t.Fatalf("закрытый набор без ключа сделал %d запросов", hits)
	}
}

// Явный нечитаемый --token-file — ошибка до соединения, даже если набор открыт.
func TestP6WarmExplicitTokenFileUnreadable(t *testing.T) {
	isolateConfigDir(t)
	t.Setenv("MCPRIG_TOKEN", "")
	hits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	missing := filepath.Join(t.TempDir(), "missing.token")

	var runErr error
	out := captureStdout(t, func() {
		runErr = runWarm([]string{"--url", ts.URL + "/mcp", "--set", "outer", "--token-file", missing, "--timeout", "5s", "--json"})
	})
	if !errors.Is(runErr, errWarmProblems) {
		t.Fatalf("err = %v, want errWarmProblems\n%s", runErr, out)
	}
	errMsg := p6WarmJSONError(t, out)
	if !strings.Contains(errMsg, "токен:") || !strings.Contains(errMsg, filepath.Base(missing)) {
		t.Fatalf("ошибка не про нечитаемый --token-file: %q\n%s", errMsg, out)
	}
	if hits != 0 {
		t.Fatalf("с нечитаемым --token-file было %d запросов", hits)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		denied := filepath.Join(t.TempDir(), "denied.token")
		secret := strings.Repeat("k", 16)
		if err := os.WriteFile(denied, []byte(secret), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(denied, 0o600) })
		out = captureStdout(t, func() {
			runErr = runWarm([]string{"--url", ts.URL + "/mcp", "--set", "outer", "--token-file", denied, "--timeout", "5s", "--json"})
		})
		if !errors.Is(runErr, errWarmProblems) {
			t.Fatalf("нечитаемый --token-file 0000: err=%v\n%s", runErr, out)
		}
		errMsg = p6WarmJSONError(t, out)
		if !strings.Contains(errMsg, "токен:") || !strings.Contains(errMsg, filepath.Base(denied)) {
			t.Fatalf("ошибка не про --token-file 0000: %q\n%s", errMsg, out)
		}
		if strings.Contains(errMsg, secret) || strings.Contains(out, secret) {
			t.Fatalf("ошибка раскрыла содержимое --token-file:\n%s", out)
		}
		if hits != 0 {
			t.Fatalf("с --token-file 0000 было %d запросов", hits)
		}
	}
}

// 401 прямого --url даёт подсказку, где взять ключ.
func TestP6WarmDirectURL401Hint(t *testing.T) {
	isolateConfigDir(t)
	t.Setenv("MCPRIG_TOKEN", "")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer ts.Close()

	var runErr error
	out := captureStdout(t, func() {
		runErr = runWarm([]string{"--url", ts.URL + "/mcp", "--set", "outer", "--timeout", "5s", "--json"})
	})
	if !errors.Is(runErr, errWarmProblems) {
		t.Fatalf("err = %v, want errWarmProblems\n%s", runErr, out)
	}
	for _, want := range []string{"сервер требует ключ набора", "HTTP 401", "mcprig init"} {
		if !strings.Contains(out, want) {
			t.Fatalf("в выводе нет %q:\n%s", want, out)
		}
	}
}
