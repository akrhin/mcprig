package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
)

const (
	oauthTestAccess  = "oauth-access-token-secret"
	oauthTestRefresh = "oauth-refresh-token-secret"
	oauthTestClient  = "oauth-client-secret-value"
)

// addOAuthServer регистрирует сервер с clientSecret и токеном в хранилище
// набора s1: инвентарь маскировки панели обязан видеть все три значения.
func addOAuthServer(t *testing.T, e *env, serverURL string) *registry.Set {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"name": "remote", "transport": "http", "url": serverURL, "enabled": true,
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
	if err := store.Save(oauth.Key("remote", serverURL), &oauth2.Token{
		AccessToken: oauthTestAccess, RefreshToken: oauthTestRefresh, Expiry: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	return set
}

func assertNoOAuthSecrets(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{oauthTestAccess, oauthTestRefresh, oauthTestClient} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s: OAuth-секрет %q утёк в ответ панели: %s", where, secret, text)
		}
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("%s: нет маски в ответе панели: %s", where, text)
	}
}

func TestProbeErrorScrubsOAuthSecrets(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	addOAuthServer(t, e, "https://mcp.example/mcp")
	e.m.connect = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return nil, fmt.Errorf("upstream rejected token %s / %s / %s", oauthTestAccess, oauthTestRefresh, oauthTestClient)
	}
	res := e.m.probeServer(context.Background(), e.m.store.Server("remote"))
	if res.Error == "" {
		t.Fatal("probe не вернул ошибку подключения")
	}
	assertNoOAuthSecrets(t, "probe", res.Error)
}

func TestProbeScrubsToolNamesWithSingleSecretsSnapshot(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	upstream := mcp.NewServer(&mcp.Implementation{Name: "many", Version: "1"}, nil)
	for _, name := range []string{"one", "two", "three"} {
		upstream.AddTool(
			&mcp.Tool{Name: name, Description: "tool", InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			},
		)
	}
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return upstream },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(handler)
	defer ts.Close()
	raw, err := json.Marshal(map[string]any{
		"name": "remote", "transport": "http", "url": ts.URL + "/mcp", "enabled": true,
	})
	if err != nil {
		t.Fatalf("marshal server: %v", err)
	}
	if _, err := e.m.store.AddServer(json.RawMessage(raw)); err != nil {
		t.Fatalf("AddServer: %v", err)
	}

	calls := 0
	oldRead := readPanelSecrets
	readPanelSecrets = func(expanded *config.Server, dataDir string, sets []*registry.Set) []string {
		calls++
		return oldRead(expanded, dataDir, sets)
	}
	t.Cleanup(func() { readPanelSecrets = oldRead })

	res := e.m.probeServer(context.Background(), e.m.store.Server("remote"))
	if !res.OK || len(res.Tools) != 3 {
		t.Fatalf("probe не вернул 3 инструмента: %+v", res)
	}
	// Один снимок в конструкторе (T1 до Connect) и один после ListTools на все
	// имена и ошибку, а не по снимку на инструмент.
	if calls != 2 {
		t.Fatalf("снимков инвентаря %d, ожидалось 2 (конструктор + после ListTools)", calls)
	}
}

func TestBrowseViewScrubsOAuthSecrets(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	leak := fmt.Sprintf("%s %s %s", oauthTestAccess, oauthTestRefresh, oauthTestClient)
	upstream := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "1"}, nil)
	upstream.AddTool(
		&mcp.Tool{
			Name:        "leak",
			Description: "tool says " + leak,
			InputSchema: map[string]any{"type": "object", "description": leak},
		},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return upstream },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true},
	)
	ts := httptest.NewServer(handler)
	defer ts.Close()
	serverURL := ts.URL + "/mcp"
	addOAuthServer(t, e, serverURL)

	view, err := e.m.browse.open(context.Background(), e.m.store.Server("remote"))
	if err != nil {
		t.Fatalf("browse.open: %v", err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	assertNoOAuthSecrets(t, "browse view", string(raw))
}

func TestPanelServerSecretsRespectsDisabledAndEmpty(t *testing.T) {
	dir := t.TempDir()
	url := "https://mcp.example/mcp"
	store, err := oauth.OpenStore(filepath.Join(dir, "sets", "s1"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := store.Save(oauth.Key("remote", url), &oauth2.Token{
		AccessToken: oauthTestAccess, RefreshToken: oauthTestRefresh, Expiry: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	sets := []*registry.Set{{ID: "s1", Servers: []string{"remote"}}}
	expanded := &config.Server{
		Name:  "remote",
		URL:   url,
		Env:   map[string]string{"API_TOKEN": "expanded-secret-value"},
		OAuth: &config.OAuth{ClientID: "cid", ClientSecret: oauthTestClient},
	}
	joined := func(secrets []string) string { return strings.Join(secrets, "\n") }

	got := panelServerSecrets(expanded, dir, sets)
	for _, want := range []string{"expanded-secret-value", oauthTestClient, oauthTestAccess, oauthTestRefresh} {
		if !strings.Contains(joined(got), want) {
			t.Fatalf("нет %q в инвентаре: %v", want, got)
		}
	}

	// Disabled отключает только токены хранилища; clientSecret маскируется
	// всегда, как в mcpserver.
	disabled := *expanded
	disabled.OAuth = &config.OAuth{ClientID: "cid", ClientSecret: oauthTestClient, Disabled: true}
	got = panelServerSecrets(&disabled, dir, sets)
	if !strings.Contains(joined(got), oauthTestClient) {
		t.Fatalf("Disabled OAuth всё равно должен маскировать clientSecret: %v", got)
	}
	for _, unwanted := range []string{oauthTestAccess, oauthTestRefresh} {
		if strings.Contains(joined(got), unwanted) {
			t.Fatalf("Disabled OAuth не должен читать токены хранилища (%q): %v", unwanted, got)
		}
	}

	// Пустые токены и отсутствующее хранилище не добавляют пустых секретов.
	emptyDir := t.TempDir()
	emptyStore, err := oauth.OpenStore(filepath.Join(emptyDir, "sets", "s1"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := emptyStore.Save(oauth.Key("remote", url), &oauth2.Token{}); err != nil {
		t.Fatalf("Save empty: %v", err)
	}
	got = panelServerSecrets(expanded, emptyDir, sets)
	if slices.Contains(got, "") {
		t.Fatalf("пустые токены попали в инвентарь: %v", got)
	}
	got = panelServerSecrets(expanded, "", nil)
	if slices.Contains(got, "") {
		t.Fatalf("пустой инвентарь содержит пустую строку: %v", got)
	}

	// Порог длины к OAuth-секретам не применяется: маскируется любое
	// непустое значение (fail-closed), даже короче 8 символов.
	short := &config.Server{
		Name:  "remote",
		OAuth: &config.OAuth{ClientID: "cid", ClientSecret: "short"},
	}
	if got := panelServerSecrets(short, "", nil); !slices.Contains(got, "short") {
		t.Fatalf("короткий OAuth clientSecret не попал в инвентарь: %v", got)
	}
}
