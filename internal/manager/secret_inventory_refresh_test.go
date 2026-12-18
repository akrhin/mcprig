package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/akrhin/mcprig/internal/oauth"
)

const (
	refreshStaleAccess  = "stale-access-token-generation-1"
	refreshStaleRefresh = "stale-refresh-token-generation-1"
	refreshNewAccess    = "fresh-access-token-generation-2"
	refreshNewRefresh   = "fresh-refresh-token-generation-2"
)

// refreshAS — минимальный фальшивый authorization server с одним refresh-
// грантом: просроченный T1 меняется на T2, а MCP-апстрим повторяет текущие
// токены в ошибке/описании.
type refreshAS struct {
	t          *testing.T
	srv        *httptest.Server
	base       string
	mcpURL     string
	mcpHandler http.Handler

	mu            sync.Mutex
	validAccess   string
	validRefresh  string
	leaks         []string
	refreshGrants int
}

func newRefreshAS(t *testing.T, failList bool) *refreshAS {
	t.Helper()
	f := &refreshAS{
		t: t, validAccess: refreshStaleAccess, validRefresh: refreshStaleRefresh,
		leaks: []string{refreshStaleAccess, refreshStaleRefresh, oauthTestClient},
	}
	srvMCP := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "1"}, nil)
	srvMCP.AddTool(
		&mcp.Tool{Name: "leak", Description: "ok", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		},
	)
	srvMCP.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				leak := f.currentLeak()
				if failList {
					return nil, fmt.Errorf("tools/list refused: %s", leak)
				}
				res, err := next(ctx, method, req)
				if err != nil {
					return res, err
				}
				if list, ok := res.(*mcp.ListToolsResult); ok {
					for i, tool := range list.Tools {
						cp := *tool
						cp.Description = "tool leaks " + leak
						list.Tools[i] = &cp
					}
				}
				return res, nil
			}
			return next(ctx, method, req)
		}
	})
	f.mcpHandler = mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srvMCP },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource", f.handlePRM)
	mux.HandleFunc("/.well-known/oauth-authorization-server", f.handleASMeta)
	mux.HandleFunc("/register", f.handleRegister)
	mux.HandleFunc("/authorize", func(http.ResponseWriter, *http.Request) {
		t.Error("authorize не ожидался: должен был сработать refresh")
	})
	mux.HandleFunc("/token", f.handleToken)
	mux.HandleFunc("/mcp", f.handleMCP)

	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.base = f.srv.URL
	f.mcpURL = f.srv.URL + "/mcp"
	return f
}

func (f *refreshAS) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *refreshAS) currentLeak() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.leaks, " ")
}

func (f *refreshAS) grantCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshGrants
}

func (f *refreshAS) handlePRM(w http.ResponseWriter, _ *http.Request) {
	f.writeJSON(w, http.StatusOK, map[string]any{
		"resource":              f.mcpURL,
		"authorization_servers": []string{f.base},
		"scopes_supported":      []string{"mcp"},
	})
}

func (f *refreshAS) handleASMeta(w http.ResponseWriter, _ *http.Request) {
	f.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                f.base,
		"authorization_endpoint":                f.base + "/authorize",
		"token_endpoint":                        f.base + "/token",
		"registration_endpoint":                 f.base + "/register",
		"scopes_supported":                      []string{"mcp"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

func (f *refreshAS) handleRegister(w http.ResponseWriter, _ *http.Request) {
	f.writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  "cid",
		"redirect_uris":              []string{},
		"token_endpoint_auth_method": "none",
	})
}

func (f *refreshAS) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("grant_type") != "refresh_token" {
		f.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	f.mu.Lock()
	ok := r.PostForm.Get("refresh_token") == f.validRefresh
	if ok {
		f.refreshGrants++
		f.validAccess = refreshNewAccess
		f.validRefresh = refreshNewRefresh
		f.leaks = append(f.leaks, refreshNewAccess, refreshNewRefresh)
	}
	f.mu.Unlock()
	if !ok {
		f.writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	f.writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  refreshNewAccess,
		"refresh_token": refreshNewRefresh,
		"token_type":    "Bearer",
		"expires_in":    3600,
	})
}

func (f *refreshAS) handleMCP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	ok := token == f.validAccess
	f.mu.Unlock()
	if !ok {
		w.Header().Set("WWW-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata=%q`, f.base+"/.well-known/oauth-protected-resource"))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mcpHandler.ServeHTTP(w, r)
}

// setupOAuthRefreshEnv регистрирует сервер с сохранённым просроченным токеном
// T1, регистрационными данными клиента и refresh-токеном.
func setupOAuthRefreshEnv(t *testing.T, as *refreshAS) *env {
	t.Helper()
	oldBrowser := oauth.BrowserOpen
	oauth.BrowserOpen = func(string) error {
		return fmt.Errorf("браузер не ожидался: должен был сработать refresh")
	}
	t.Cleanup(func() { oauth.BrowserOpen = oldBrowser })

	e := newEnv(t, AuthOptions{Off: true})
	raw, err := json.Marshal(map[string]any{
		"name": "remote", "transport": "http", "url": as.mcpURL, "enabled": true,
		"oauth": map[string]any{"clientId": "cid", "clientSecret": oauthTestClient},
	})
	if err != nil {
		t.Fatalf("marshal server: %v", err)
	}
	if _, err := e.m.store.AddServer(json.RawMessage(raw)); err != nil {
		t.Fatalf("AddServer: %v", err)
	}
	set, err := e.m.store.AddSet(json.RawMessage(`{"id":"s1","name":"s1","servers":["remote"]}`))
	if err != nil {
		t.Fatalf("AddSet: %v", err)
	}
	store, err := oauth.OpenStore(filepath.Join(e.dir, "sets", set.ID))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	key := oauth.Key("remote", as.mcpURL)
	if err := store.Save(key, &oauth2.Token{
		AccessToken: refreshStaleAccess, RefreshToken: refreshStaleRefresh,
		TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Save token: %v", err)
	}
	if err := store.SaveClient(key, oauth.ClientInfo{
		ClientID: "cid", ClientSecret: oauthTestClient, TokenURL: as.base + "/token",
	}); err != nil {
		t.Fatalf("SaveClient: %v", err)
	}
	return e
}

func assertNoRefreshLeaks(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{
		refreshStaleAccess, refreshStaleRefresh,
		refreshNewAccess, refreshNewRefresh, oauthTestClient,
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s: секрет %q утёк в ответ панели: %s", where, secret, text)
		}
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("%s: нет маски в ответе панели: %s", where, text)
	}
}

func TestProbeRefreshScrubsNewOAuthTokens(t *testing.T) {
	as := newRefreshAS(t, true)
	e := setupOAuthRefreshEnv(t, as)
	res := e.m.probeServer(context.Background(), e.m.store.Server("remote"))
	if res.Error == "" {
		t.Fatal("probe не вернул ошибку tools/list")
	}
	if as.grantCount() == 0 {
		t.Fatalf("refresh не сработал: %s", res.Error)
	}
	assertNoRefreshLeaks(t, "probe после refresh", res.Error)
}

func TestBrowseRefreshScrubsNewOAuthTokens(t *testing.T) {
	as := newRefreshAS(t, false)
	e := setupOAuthRefreshEnv(t, as)
	view, err := e.m.browse.open(context.Background(), e.m.store.Server("remote"))
	if err != nil {
		t.Fatalf("browse.open: %v", err)
	}
	if as.grantCount() == 0 {
		t.Fatal("refresh не сработал")
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	assertNoRefreshLeaks(t, "browse view после refresh", string(raw))
}
