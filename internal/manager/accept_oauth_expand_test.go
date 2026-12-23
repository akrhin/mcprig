package manager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func captureAuthorizeConnect(t *testing.T) func() *config.Server {
	t.Helper()
	prev := authorizeConnect
	var got *config.Server
	authorizeConnect = func(_ context.Context, _ *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
		cp := *srv
		got = &cp
		return nil, errors.New("stop")
	}
	t.Cleanup(func() { authorizeConnect = prev })
	return func() *config.Server { return got }
}

func TestAuthorizeExpandsSecretRefsBeforeConnect(t *testing.T) {
	const keyName = "ACCEPT_OAUTH_API_KEY"
	const keyValue = "expanded-oauth-secret-value"
	t.Setenv(keyName, keyValue)
	secretFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(secretFile, []byte("file-oauth-secret-value\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}

	e := newEnv(t, AuthOptions{Off: true})
	got := captureAuthorizeConnect(t)
	srv := &config.Server{
		Name:      "remote",
		Transport: config.TransportHTTP,
		URL:       "http://127.0.0.1:1/mcp",
		Headers: map[string]string{
			"Authorization": "Bearer ${" + keyName + "}",
			"X-File-Token":  "{file:" + secretFile + "}",
		},
	}
	e.m.authorize("s1", srv, "http://127.0.0.1:1234/oauth/callback")

	captured := got()
	if captured == nil {
		t.Fatal("authorize не дошёл до authorizeConnect")
	}
	if want := "Bearer " + keyValue; captured.Headers["Authorization"] != want {
		t.Fatalf("Authorization = %q, ожидалось %q", captured.Headers["Authorization"], want)
	}
	if captured.Headers["X-File-Token"] != "file-oauth-secret-value" {
		t.Fatalf("X-File-Token = %q, ожидалось значение из файла", captured.Headers["X-File-Token"])
	}
	if srv.Headers["Authorization"] != "Bearer ${"+keyName+"}" {
		t.Fatal("исходный конфиг сервера изменён")
	}
}

func TestAuthorizeRefusesUnresolvedAndReservedRefs(t *testing.T) {
	missing := "ACCEPT_OAUTH_MISSING_REF"
	t.Setenv(missing, "")
	if err := os.Unsetenv(missing); err != nil {
		t.Fatalf("unset %s: %v", missing, err)
	}
	for _, tc := range []struct {
		name  string
		value string
		want  string
	}{
		{"unresolved", "Bearer ${" + missing + "}", "не задана"},
		{"reserved", "Bearer ${MCPRIG_PASSWORD}", "резервный префикс"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Off: true})
			got := captureAuthorizeConnect(t)
			srv := &config.Server{
				Name:      "remote",
				Transport: config.TransportHTTP,
				URL:       "http://127.0.0.1:1/mcp",
				Headers:   map[string]string{"Authorization": tc.value},
			}
			key := authKey("s1", "remote")
			e.m.setFlow(key, authFlow{State: "pending"})
			e.m.authorize("s1", srv, "http://127.0.0.1:1234/oauth/callback")
			if got() != nil {
				t.Fatalf("authorizeConnect вызван при %s", tc.name)
			}
			view := e.m.flowView(key)
			if view.State != "error" || !strings.Contains(view.Message, tc.want) {
				t.Fatalf("flow = %+v, ожидалась ошибка с %q", view, tc.want)
			}
		})
	}
}
