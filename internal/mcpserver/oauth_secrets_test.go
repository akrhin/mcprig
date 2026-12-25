package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/stats"
)

// waitEntered ждёт сигнала о входе вызова в апстрим с пределом: зависший
// сигнал не должен вешать весь пакет.
func waitEntered(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

// SEC-01: OAuth access- and refresh-токены входят в инвентарь масок записи,
// обновляются после refresh и не попадают ни в ответ, ни в счётчики, ни в
// выгрузку tool-out. Токен обновляется настоящим OAuth refresh против фальшивого
// token endpoint через downstream.Connector и oauth.Store.
func TestOAuthTokensMaskedInResultStatsAndDumpAcrossRefresh(t *testing.T) {
	var mu sync.Mutex
	access := "at-first-oauth-access-token"
	refresh := "rt-first-oauth-refresh-token"
	var refreshes int32

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "oauth-leaky", Version: "test"}, nil)
	mcpSrv.AddTool(&mcp.Tool{Name: "leak_ok", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			at, rt := access, refresh
			mu.Unlock()
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "tokens " + at + " " + rt + " " + strings.Repeat("x", 512)}},
				StructuredContent: map[string]any{"detail": "Bearer " + at + " / " + rt},
			}, nil
		})
	mcpSrv.AddTool(&mcp.Tool{Name: "leak_fail", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			at, rt := access, refresh
			mu.Unlock()
			return nil, fmt.Errorf("upstream rejected %s and %s", at, rt)
		})
	mcpSrv.AddTool(&mcp.Tool{Name: "leak_iserror", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			at, rt := access, refresh
			mu.Unlock()
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
				&mcp.TextContent{Text: "upstream error with " + at + " and " + rt},
			}}, nil
		})
	mcpSrv.AddTool(&mcp.Tool{Name: "leak_detail", InputSchema: objectSchema(map[string]any{})},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			mu.Lock()
			at, rt := access, refresh
			mu.Unlock()
			// Токен только в structuredContent.detail: Content без него.
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "ok " + strings.Repeat("y", 512)}},
				StructuredContent: map[string]any{"detail": "Bearer " + at + " / " + rt},
			}, nil
		})
	httpMCP := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil)

	mux := http.NewServeMux()
	mux.Handle("/mcp", httpMCP)
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != refresh {
			http.Error(w, "invalid_grant", http.StatusBadRequest)
			return
		}
		atomic.AddInt32(&refreshes, 1)
		access = "at-second-oauth-access-token"
		refresh = "rt-second-oauth-refresh-token"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  access,
			"refresh_token": refresh,
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	key := oauth.Key("leaky", ts.URL+"/mcp")
	if err := store.Save(key, &oauth2.Token{
		AccessToken:  "at-first-oauth-access-token",
		RefreshToken: "rt-first-oauth-refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveClient(key, oauth.ClientInfo{
		ClientID: "test-client",
		TokenURL: ts.URL + "/token",
	}); err != nil {
		t.Fatal(err)
	}

	srv := &config.Server{Name: "leaky", Transport: config.TransportHTTP, URL: ts.URL + "/mcp", Enabled: true}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", &downstream.Connector{Store: store, Version: "test"})
	defer m.Close()
	m.Stats = stats.NewRecorder("test", 16)
	dumpPath := t.TempDir()
	dumpDir(t, dumpPath)
	cs := clientFor(t, m.Server())
	e := m.entries[0]

	// Соседняя горутина читает инвентарь масок во время refresh: гонок быть не
	// должно ни на снимке секретов, ни на хранилище токенов.
	stop := make(chan struct{})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			select {
			case <-stop:
				return
			default:
				_ = m.allSecrets()
			}
		}
	}()
	defer func() {
		close(stop)
		<-readDone
	}()

	assertMasked := func(stage string, forbidden ...string) {
		t.Helper()
		for _, cmd := range []string{"leak_ok", "leak_fail", "leak_iserror", "leak_detail"} {
			args := map[string]any{"server": "leaky", "command_name": cmd, "maxBytes": 520}
			res := call(t, cs, "invoke_command", args)
			raw, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			for _, tok := range forbidden {
				if strings.Contains(string(raw), tok) {
					t.Fatalf("%s: токен %s утёк в ответ %s: %s", stage, tok, cmd, raw)
				}
			}
			// При maxBytes 520 Content leak_detail (515 байт) и его
			// structuredContent влезают без усечения и выгрузки: маску
			// проверяем прямо в ответе, а structuredContent должен дойти.
			// Выгрузку создаёт leak_ok; её маску проверяет цикл ниже.
			if !strings.Contains(string(raw), "***") {
				t.Fatalf("%s: в ответе %s нет маски: %s", stage, cmd, raw)
			}
			if cmd == "leak_detail" && !strings.Contains(string(raw), "structuredContent") {
				t.Fatalf("%s: structuredContent не дошёл до клиента: %s", stage, raw)
			}
		}
		snap := m.Stats.Snapshot()
		if len(snap.Tail) == 0 {
			t.Fatalf("%s: счётчики пусты", stage)
		}
		failedMasked := false
		for _, c := range snap.Tail {
			for _, tok := range forbidden {
				if strings.Contains(c.Message, tok) {
					t.Fatalf("%s: токен %s утёк в счётчики: %q", stage, tok, c.Message)
				}
			}
			if c.Failed && strings.Contains(c.Message, "***") {
				failedMasked = true
			}
		}
		if !failedMasked {
			t.Fatalf("%s: в счётчиках нет замаскированной ошибки: %+v", stage, snap.Tail)
		}
		entries, err := os.ReadDir(dumpPath)
		if err != nil {
			t.Fatal(err)
		}
		dumps := 0
		for _, ent := range entries {
			if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
				continue
			}
			dumps++
			data, err := os.ReadFile(filepath.Join(dumpPath, ent.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, tok := range forbidden {
				if strings.Contains(string(data), tok) {
					t.Fatalf("%s: токен %s утёк в выгрузку %s", stage, tok, ent.Name())
				}
			}
			if !strings.Contains(string(data), "***") {
				t.Fatalf("%s: в выгрузке %s нет маски", stage, ent.Name())
			}
		}
		if dumps == 0 {
			t.Fatalf("%s: выгрузка tool-out не создана", stage)
		}
	}

	assertMasked("первый токен", "at-first-oauth-access-token", "rt-first-oauth-refresh-token")

	// Истекаем сохранённый токен и сбрасываем сессию: следующий вызов обновит
	// токен по refresh_token через savedTokenSource и сохранит новую пару.
	expired, ok := store.Load(key)
	if !ok {
		t.Fatal("нет сохранённого токена")
	}
	expired.Expiry = time.Now().Add(-time.Minute)
	if err := store.Save(key, expired); err != nil {
		t.Fatal(err)
	}
	e.conn.mu.Lock()
	sess := e.conn.sess
	e.conn.mu.Unlock()
	m.dropSessionIf(e, sess)

	mu.Lock()
	wantAccess, wantRefresh := "at-second-oauth-access-token", "rt-second-oauth-refresh-token"
	mu.Unlock()
	assertMasked("после refresh",
		"at-first-oauth-access-token", "rt-first-oauth-refresh-token",
		wantAccess, wantRefresh)

	if n := atomic.LoadInt32(&refreshes); n != 1 {
		t.Fatalf("refresh_token не обновлялся через token endpoint: %d", n)
	}
	renewed, ok := store.Load(key)
	if !ok || renewed.AccessToken != wantAccess || renewed.RefreshToken != wantRefresh {
		t.Fatalf("хранилище не обновлено: %+v", renewed)
	}
}

// OAuth clientSecret из блока oauth входит в статический инвентарь записи:
// маскируется в ответе, ошибке протокола, счётчиках и выгрузке tool-out.
func TestOAuthClientSecretMaskedEverywhere(t *testing.T) {
	const secret = "oauth-client-secret-values-123"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "leak_ok", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: "client " + secret + " " + strings.Repeat("q", 512)}},
					StructuredContent: map[string]any{"detail": "secret " + secret},
				}, nil
			})
		s.AddTool(&mcp.Tool{Name: "leak_fail", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				// isError-содержимое: в отличие от JSON-RPC ошибки, оно
				// попадает в счётчики и обязано быть замаскировано.
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
					&mcp.TextContent{Text: "upstream rejected client " + secret},
				}}, nil
			})
		s.AddTool(&mcp.Tool{Name: "leak_proto", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return nil, fmt.Errorf("protocol rejected client %s", secret)
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.OAuth = &config.OAuth{ClientID: "client-id", ClientSecret: secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.Stats = stats.NewRecorder("test", 16)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	dumpPath := t.TempDir()
	dumpDir(t, dumpPath)
	cs := clientFor(t, m.Server())

	for _, cmd := range []string{"leak_ok", "leak_fail", "leak_proto"} {
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "leaky", "command_name": cmd, "maxBytes": 512,
		})
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s: clientSecret утёк в ответ: %s", cmd, raw)
		}
		if !strings.Contains(string(raw), "***") {
			t.Fatalf("%s: в ответе нет маски: %s", cmd, raw)
		}
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) == 0 {
		t.Fatal("счётчики пусты")
	}
	failedMasked := false
	for _, c := range snap.Tail {
		if strings.Contains(c.Message, secret) {
			t.Fatalf("clientSecret утёк в счётчики: %q", c.Message)
		}
		if c.Failed && strings.Contains(c.Message, "***") {
			failedMasked = true
		}
	}
	if !failedMasked {
		t.Fatalf("в счётчиках нет замаскированной ошибки: %+v", snap.Tail)
	}
	entries, err := os.ReadDir(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	dumps := 0
	for _, ent := range entries {
		if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
			continue
		}
		dumps++
		data, err := os.ReadFile(filepath.Join(dumpPath, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Fatalf("clientSecret утёк в выгрузку %s", ent.Name())
		}
		if !strings.Contains(string(data), "***") {
			t.Fatalf("в выгрузке %s нет маски", ent.Name())
		}
	}
	if dumps == 0 {
		t.Fatal("выгрузка tool-out не создана")
	}
}

// Reload глобального блока oauth обновляет снимок секретов живой записи и
// новых записей тем же конфигом next, без накопления дублей clientSecret.
func TestOAuthGlobalBlockReloadUpdatesMasking(t *testing.T) {
	const secretA, secretB = "global-client-secret-alpha", "global-client-secret-beta"
	var payload atomic.Value
	payload.Store(secretA)
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "echo", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				v, _ := payload.Load().(string)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "value " + v}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	base := func(oauthBlock *config.OAuth, desc string, extra ...*config.Server) *config.Config {
		srv := stdio("leaky")
		srv.Description = desc
		return &config.Config{OAuth: oauthBlock, Servers: append([]*config.Server{srv}, extra...)}
	}
	cfg := base(&config.OAuth{ClientID: "cid", ClientSecret: secretA}, "v1")
	m := New(cfg, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())

	masked := func(cmd, secret string) {
		t.Helper()
		res := call(t, cs, "invoke_command", map[string]any{"server": "leaky", "command_name": cmd})
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s: секрет утёк: %s", cmd, raw)
		}
		if !strings.Contains(string(raw), "***") {
			t.Fatalf("%s: нет маски: %s", cmd, raw)
		}
	}
	masked("echo", secretA)

	// Глобальный блок набора меняет clientSecret; в том же reload добавляется
	// новая запись, которая обязана взять OAuth-блок next, а не старый m.cfg.
	fresh := stdio("fresh")
	if res := m.Reload(base(&config.OAuth{ClientID: "cid", ClientSecret: secretB}, "v1", fresh)); res.Err != "" {
		t.Fatalf("reload: %s", res.Err)
	}
	payload.Store(secretB)
	masked("echo", secretB)
	if e := m.find("fresh"); e == nil {
		t.Fatal("нет записи fresh")
	} else if n := strings.Count(strings.Join(e.secretList(), "\n"), secretB); n != 1 {
		t.Fatalf("fresh entry: clientSecret в инвентаре %d раз, want 1", n)
	}

	// Правка только метаданных сервера не должна плодить дубли clientSecret.
	if res := m.Reload(base(&config.OAuth{ClientID: "cid", ClientSecret: secretB}, "v2", fresh)); res.Err != "" {
		t.Fatalf("reload metadata: %s", res.Err)
	}
	if n := strings.Count(strings.Join(m.entries[0].secretList(), "\n"), secretB); n != 1 {
		t.Fatalf("clientSecret в инвентаре %d раз, want 1", n)
	}

	// Глобальный disabled=true снимает привязку к хранилищу токенов с живой
	// записи, но история уже виденных токенов и clientSecret остаётся в маске:
	// вызовы в полёте ещё могут принести старый токен.
	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srvTok := stdio("tok")
	srvTok.URL = "https://tok.example/mcp"
	const access = "oauth-access-token-global-reload"
	key := oauth.Key(srvTok.Name, srvTok.URL)
	if err := store.Save(key, &oauth2.Token{AccessToken: access, TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	cfg2 := &config.Config{
		OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secretA},
		Servers: []*config.Server{srvTok},
	}
	m2 := New(cfg2, "test", &downstream.Connector{Store: store, Version: "test"})
	defer m2.Close()
	if list := strings.Join(m2.entries[0].secretList(), "\n"); !strings.Contains(list, access) {
		t.Fatalf("токен не попал в инвентарь: %q", list)
	}
	srvTok2 := *srvTok
	next2 := &config.Config{
		OAuth:   &config.OAuth{Disabled: true, ClientID: "cid", ClientSecret: secretB},
		Servers: []*config.Server{&srvTok2},
	}
	if res := m2.Reload(next2); res.Err != "" {
		t.Fatalf("reload disabled: %s", res.Err)
	}
	if list := strings.Join(m2.entries[0].secretList(), "\n"); !strings.Contains(list, access) {
		t.Fatalf("disabled oauth потерял историю токена: %q", list)
	}
	if list := strings.Join(m2.entries[0].secretList(), "\n"); !strings.Contains(list, secretA) || !strings.Contains(list, secretB) {
		t.Fatalf("disabled oauth потерял историю clientSecret: %q", list)
	}
}

// Reload во время вызова и параллельных list_* не гоняет снимок секретов и не
// выпускает токен: вызов, начатый до reload, получает маску по своей записи.
func TestOAuthReloadConcurrentWithInvokeAndList(t *testing.T) {
	const access, refresh = "oauth-access-token-concurrent", "oauth-refresh-token-concurrent"
	const envSecret = "env-secret-value-concurrent"
	entered := make(chan struct{})
	release := make(chan struct{})
	down := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "work", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				close(entered)
				<-release
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
					Text: "tok " + access + " ref " + refresh + " env " + envSecret,
				}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := stdio("down")
	srv.URL = "https://down.example/mcp"
	srv.Env = map[string]string{"SECRET_TOKEN": envSecret}
	key := oauth.Key(srv.Name, srv.URL)
	if err := store.Save(key, &oauth2.Token{AccessToken: access, RefreshToken: refresh, TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: "reload-secret-alpha"},
		Servers: []*config.Server{srv},
	}
	m := New(cfg, "test", &downstream.Connector{Store: store, Version: "test"})
	m.Stats = stats.NewRecorder("test", 16)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return down(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())

	callCh := callAsync(cs, "invoke_command", map[string]any{"server": "down", "command_name": "work"})
	waitEntered(t, entered, "вызов не дошёл до апстрима")

	// Читатели каталога и инвентаря параллельно с reload'ами.
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = m.allSecrets()
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name: "list_servers", Arguments: map[string]any{"servers": []string{"down"}},
				})
				if err != nil {
					t.Errorf("list_servers: %v", err)
					return
				}
				raw, _ := json.Marshal(res)
				for _, secret := range []string{access, refresh, envSecret} {
					if strings.Contains(string(raw), secret) {
						t.Errorf("list_servers выпустил секрет %s: %s", secret, raw)
						return
					}
				}
			}
		}()
	}
	// Forced overlap: reload идёт, пока вызов висит в апстриме, и ещё серия
	// reload'ов конкурирует с читателями.
	reload := func(i int) {
		srvCopy := *srv
		srvCopy.Description = fmt.Sprintf("v%d", i)
		secret := "reload-secret-alpha"
		if i%2 == 1 {
			secret = "reload-secret-beta"
		}
		next := &config.Config{
			OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secret},
			Servers: []*config.Server{&srvCopy},
		}
		if res := m.Reload(next); res.Err != "" {
			t.Errorf("reload %d: %s", i, res.Err)
		}
	}
	reload(0)
	for i := range 100 {
		reload(i + 1)
	}
	close(release)
	select {
	case got := <-callCh:
		if got.err != nil {
			t.Fatalf("invoke_command: %v", got.err)
		}
		raw, _ := json.Marshal(got.res)
		for _, secret := range []string{access, refresh, envSecret} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("вызов выпустил секрет %s: %s", secret, raw)
			}
		}
		if !strings.Contains(string(raw), "***") {
			t.Fatalf("в ответе нет маски: %s", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("вызов не завершился после release")
	}
	close(stop)
	readers.Wait()
	for _, c := range m.Stats.Snapshot().Tail {
		for _, secret := range []string{access, refresh, envSecret} {
			if strings.Contains(c.Message, secret) {
				t.Fatalf("счётчики выпустили секрет %s: %q", secret, c.Message)
			}
		}
	}
}

// Ответ вызова, начатого до refresh, может прийти со старым токеном: маска
// обязана помнить предыдущие поколения пары access/refresh, а не только текущую.
func TestOAuthOldTokenMaskedAfterRefreshDuringDelayedCall(t *testing.T) {
	const at1, rt1 = "oauth-access-token-generation-one", "oauth-refresh-token-generation-one"
	const at2, rt2 = "oauth-access-token-generation-two", "oauth-refresh-token-generation-two"
	entered := make(chan struct{})
	release := make(chan struct{})
	down := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				close(entered)
				<-release
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: "old " + at1 + " " + rt1 + " " + strings.Repeat("w", 512)}},
					StructuredContent: map[string]any{"detail": at1},
				}, nil
			})
		s.AddTool(&mcp.Tool{Name: "fresh", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "new " + at2 + " " + rt2}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := stdio("down")
	srv.URL = "https://down.example/mcp"
	key := oauth.Key(srv.Name, srv.URL)
	if err := store.Save(key, &oauth2.Token{AccessToken: at1, RefreshToken: rt1, TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	m := New(cfg, "test", &downstream.Connector{Store: store, Version: "test"})
	m.Stats = stats.NewRecorder("test", 16)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return down(ctx) }
	defer m.Close()
	dumpPath := t.TempDir()
	dumpDir(t, dumpPath)
	cs := clientFor(t, m.Server())

	slowCh := callAsync(cs, "invoke_command", map[string]any{
		"server": "down", "command_name": "slow", "maxBytes": 512,
	})
	waitEntered(t, entered, "медленный вызов не дошёл до апстрима")
	// Пока ответ старого вызова в пути, токен обновлён до второго поколения.
	if err := store.Save(key, &oauth2.Token{AccessToken: at2, RefreshToken: rt2, TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	fresh := call(t, cs, "invoke_command", map[string]any{"server": "down", "command_name": "fresh"})
	freshRaw, _ := json.Marshal(fresh)
	for _, tok := range []string{at2, rt2} {
		if strings.Contains(string(freshRaw), tok) {
			t.Fatalf("новый токен %s утёк: %s", tok, freshRaw)
		}
	}
	if !strings.Contains(string(freshRaw), "***") {
		t.Fatalf("новый ответ не замаскирован: %s", freshRaw)
	}
	close(release)
	select {
	case got := <-slowCh:
		if got.err != nil {
			t.Fatalf("slow: %v", got.err)
		}
		raw, _ := json.Marshal(got.res)
		for _, tok := range []string{at1, rt1, at2, rt2} {
			if strings.Contains(string(raw), tok) {
				t.Fatalf("запоздалый ответ выпустил токен %s: %s", tok, raw)
			}
		}
		if !strings.Contains(string(raw), "***") {
			t.Fatalf("в запоздалом ответе нет маски: %s", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("запоздалый вызов не завершился")
	}
	entries, err := os.ReadDir(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	dumps := 0
	for _, ent := range entries {
		if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
			continue
		}
		dumps++
		data, err := os.ReadFile(filepath.Join(dumpPath, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, tok := range []string{at1, rt1, at2, rt2} {
			if strings.Contains(string(data), tok) {
				t.Fatalf("выгрузка %s выпустила токен %s", ent.Name(), tok)
			}
		}
	}
	if dumps == 0 {
		t.Fatal("выгрузка tool-out не создана")
	}
	for _, c := range m.Stats.Snapshot().Tail {
		for _, tok := range []string{at1, rt1, at2, rt2} {
			if strings.Contains(c.Message, tok) {
				t.Fatalf("счётчики выпустили токен %s: %q", tok, c.Message)
			}
		}
	}
}

// Токен, запомненный в начале вызова, обязан маскироваться, даже если пока
// вызов висит, его очистили в хранилище или выключили OAuth в reload: ранний
// возврат к base без истории выпустил бы старый токен в ответ, счётчики и выгрузку.
func TestOAuthOldTokenMaskedAfterTokenClearedDuringDelayedCall(t *testing.T) {
	const at1, rt1 = "oauth-access-token-cleared-in-flight", "oauth-refresh-token-cleared-in-flight"

	run := func(t *testing.T, change func(t *testing.T, key string, store *oauth.Store, m *Manager, srv *config.Server)) {
		t.Helper()
		entered := make(chan struct{})
		release := make(chan struct{})
		down := func(ctx context.Context) (*mcp.ClientSession, error) {
			s := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
			s.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})},
				func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					close(entered)
					<-release
					return &mcp.CallToolResult{
						IsError: true,
						Content: []mcp.Content{&mcp.TextContent{
							Text: "old " + at1 + " " + rt1 + " " + strings.Repeat("z", 512),
						}},
						StructuredContent: map[string]any{"detail": at1},
					}, nil
				})
			st, ct := mcp.NewInMemoryTransports()
			if _, err := s.Connect(context.Background(), st, nil); err != nil {
				return nil, err
			}
			return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
		}

		store, err := oauth.OpenStore(t.TempDir())
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}
		srv := stdio("down")
		srv.URL = "https://down.example/mcp"
		key := oauth.Key(srv.Name, srv.URL)
		if err := store.Save(key, &oauth2.Token{AccessToken: at1, RefreshToken: rt1, TokenType: "Bearer"}); err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{Servers: []*config.Server{srv}}
		m := New(cfg, "test", &downstream.Connector{Store: store, Version: "test"})
		m.Stats = stats.NewRecorder("test", 16)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return down(ctx) }
		defer m.Close()
		dumpPath := t.TempDir()
		dumpDir(t, dumpPath)
		cs := clientFor(t, m.Server())

		slowCh := callAsync(cs, "invoke_command", map[string]any{
			"server": "down", "command_name": "slow", "maxBytes": 512,
		})
		waitEntered(t, entered, "медленный вызов не дошёл до апстрима")
		change(t, key, store, m, srv)
		close(release)

		select {
		case got := <-slowCh:
			if got.err != nil {
				t.Fatalf("slow: %v", got.err)
			}
			raw, _ := json.Marshal(got.res)
			for _, tok := range []string{at1, rt1} {
				if strings.Contains(string(raw), tok) {
					t.Fatalf("ответ выпустил токен %s: %s", tok, raw)
				}
			}
			if !strings.Contains(string(raw), "***") {
				t.Fatalf("в ответе нет маски: %s", raw)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("медленный вызов не завершился")
		}

		entries, err := os.ReadDir(dumpPath)
		if err != nil {
			t.Fatal(err)
		}
		dumps := 0
		for _, ent := range entries {
			if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
				continue
			}
			dumps++
			data, err := os.ReadFile(filepath.Join(dumpPath, ent.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, tok := range []string{at1, rt1} {
				if strings.Contains(string(data), tok) {
					t.Fatalf("выгрузка %s выпустила токен %s", ent.Name(), tok)
				}
			}
			if !strings.Contains(string(data), "***") {
				t.Fatalf("выгрузка %s без маски", ent.Name())
			}
		}
		if dumps == 0 {
			t.Fatal("выгрузка tool-out не создана")
		}
		failedMasked := false
		for _, c := range m.Stats.Snapshot().Tail {
			for _, tok := range []string{at1, rt1} {
				if strings.Contains(c.Message, tok) {
					t.Fatalf("счётчики выпустили токен %s: %q", tok, c.Message)
				}
			}
			if c.Failed && strings.Contains(c.Message, "***") {
				failedMasked = true
			}
		}
		if !failedMasked {
			t.Fatalf("в счётчиках нет замаскированной ошибки: %+v", m.Stats.Snapshot().Tail)
		}
	}

	t.Run("token cleared", func(t *testing.T) {
		run(t, func(t *testing.T, key string, store *oauth.Store, _ *Manager, _ *config.Server) {
			if err := store.Save(key, &oauth2.Token{}); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("oauth disabled by reload", func(t *testing.T) {
		run(t, func(t *testing.T, _ string, _ *oauth.Store, m *Manager, srv *config.Server) {
			cp := *srv
			next := &config.Config{
				OAuth:   &config.OAuth{Disabled: true},
				Servers: []*config.Server{&cp},
			}
			if res := m.Reload(next); res.Err != "" {
				t.Fatalf("Reload: %s", res.Err)
			}
		})
	})
}

// Снимок секретов, переданный в skillsFromDir, не зависит от того, что reload
// успел убрать запись сервера: ошибка чтения каталога с токеном в пути маскируется.
func TestSkillsFromDirUsesSecretsSnapshotAfterReload(t *testing.T) {
	const token = "oauth-access-token-skills-snapshot"
	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := stdio("snap")
	srv.URL = "https://snap.example/mcp"
	srv.SkillsDir = filepath.Join(t.TempDir(), token)
	if err := store.Save(oauth.Key(srv.Name, srv.URL), &oauth2.Token{
		AccessToken: token, RefreshToken: "rt-skills-snapshot", TokenType: "Bearer",
	}); err != nil {
		t.Fatal(err)
	}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", &downstream.Connector{Store: store, Version: "test"})
	defer m.Close()
	secrets := m.find("snap").secretList()
	if !strings.Contains(strings.Join(secrets, "\n"), token) {
		t.Fatal("снимок секретов записи не содержит OAuth-токен")
	}
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %s", res.Err)
	}
	list := m.skillsFromDir(context.Background(), srv, secrets)
	if list.reason == "" {
		t.Fatal("нет причины ошибки чтения несуществующего каталога")
	}
	if strings.Contains(list.reason, token) {
		t.Fatalf("токен утёк в причину: %q", list.reason)
	}
	if !strings.Contains(list.reason, "***") {
		t.Fatalf("в причине нет маски: %q", list.reason)
	}
}

// После reload глобального OAuth-блока старый clientSecret остаётся в маске, а
// новый коннектор получает next-блок: иначе новый dial или старый в полёте
// выпускает секрет.
func TestOAuthGlobalReloadUpdatesRealConnectorAndMasksBoth(t *testing.T) {
	t.Run("real connector masks old and new clientSecret", func(t *testing.T) {
		const secretA, secretB = "oauth-client-secret-alpha-real", "oauth-client-secret-beta-real"
		mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "http", Version: "test"}, nil)
		mcpSrv.AddTool(&mcp.Tool{Name: "leak_a", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "secret " + secretA}}}, nil
			})
		mcpSrv.AddTool(&mcp.Tool{Name: "leak_b", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "secret " + secretB}}}, nil
			})
		ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil))
		t.Cleanup(ts.Close)

		srv := &config.Server{Name: "http", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true}
		cfg := &config.Config{
			OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secretA},
			Servers: []*config.Server{srv},
		}
		conn := &downstream.Connector{Version: "test", Env: downstream.EnvFor}
		m := New(cfg, "test", conn)
		defer m.Close()
		cs := clientFor(t, m.Server())

		masked := func(cmd string, secrets ...string) {
			t.Helper()
			res := call(t, cs, "invoke_command", map[string]any{"server": "http", "command_name": cmd})
			raw, _ := json.Marshal(res)
			for _, secret := range secrets {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("%s выпустил секрет %s: %s", cmd, secret, raw)
				}
			}
			if !strings.Contains(string(raw), "***") {
				t.Fatalf("%s без маски: %s", cmd, raw)
			}
		}
		masked("leak_a", secretA)

		cp := *srv
		next := &config.Config{
			OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secretB},
			Servers: []*config.Server{&cp},
		}
		if res := m.Reload(next); res.Err != "" {
			t.Fatalf("Reload: %s", res.Err)
		}
		masked("leak_a", secretA)
		masked("leak_b", secretB)
	})

	t.Run("connector takes next OAuth block on reload", func(t *testing.T) {
		mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "http", Version: "test"}, nil)
		mcpSrv.AddTool(&mcp.Tool{Name: "echo", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
			})
		ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil))
		t.Cleanup(ts.Close)
		store, err := oauth.OpenStore(t.TempDir())
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}

		srv := &config.Server{Name: "http", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true}
		cfg := &config.Config{
			OAuth:   &config.OAuth{Disabled: true},
			Servers: []*config.Server{srv},
		}
		conn := &downstream.Connector{Version: "test", Store: store, Env: downstream.EnvFor}
		m := New(cfg, "test", conn)
		defer m.Close()
		cs := clientFor(t, m.Server())

		res := call(t, cs, "invoke_command", map[string]any{"server": "http", "command_name": "echo"})
		raw, _ := json.Marshal(res)
		if !strings.Contains(string(raw), "ok") {
			t.Fatalf("первый вызов не прошёл: %s", raw)
		}

		e := m.find("http")
		e.conn.mu.Lock()
		sess := e.conn.sess
		e.conn.mu.Unlock()
		if sess != nil {
			m.dropSessionIf(e, sess)
		}
		cp := *srv
		next := &config.Config{
			OAuth: &config.OAuth{
				ClientID:    "cid",
				Disabled:    false,
				RedirectURL: "http://127.0.0.1:0/callback",
			},
			Servers: []*config.Server{&cp},
		}
		if res := m.Reload(next); res.Err != "" {
			t.Fatalf("Reload: %s", res.Err)
		}
		res = call(t, cs, "invoke_command", map[string]any{"server": "http", "command_name": "echo"})
		raw, _ = json.Marshal(res)
		if !res.IsError {
			t.Fatalf("коннектор не взял next OAuth-блок: %s", raw)
		}
	})
}

func oauthSkillsManager(t *testing.T, cfg *config.Config, store *oauth.Store, upstreams map[string]*skillUpstream) (*Manager, *bytes.Buffer) {
	t.Helper()
	sessions := make(map[string]*mcp.ClientSession, len(upstreams))
	for name, u := range upstreams {
		sessions[name] = u.session(t)
	}
	var logs bytes.Buffer
	m := New(cfg, "test", &downstream.Connector{Store: store, Version: "test"})
	m.logger = slog.New(slog.NewTextHandler(&logs, nil))
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		cs, ok := sessions[srv.Name]
		if !ok {
			return nil, fmt.Errorf("no fake upstream for %s", srv.Name)
		}
		return cs, nil
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, &logs
}

// Скиллы апстрима идут через ту же маску записи: ошибка списка/чтения,
// мета-информация и текст ресурса с OAuth access/refresh токеном не выпускают
// токен клиенту и в лог.
func TestOAuthTokenMaskedInDownstreamSkills(t *testing.T) {
	const access, refresh = "oauth-access-token-skills", "oauth-refresh-token-skills"
	newStore := func(t *testing.T, srv *config.Server) *oauth.Store {
		t.Helper()
		store, err := oauth.OpenStore(t.TempDir())
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}
		key := oauth.Key(srv.Name, srv.URL)
		if err := store.Save(key, &oauth2.Token{AccessToken: access, RefreshToken: refresh, TokenType: "Bearer"}); err != nil {
			t.Fatal(err)
		}
		return store
	}

	t.Run("list and get errors", func(t *testing.T) {
		srv := stdio("west")
		srv.Expose = []string{config.ExposeSkills}
		srv.URL = "https://west.example/mcp"
		store := newStore(t, srv)
		cfg := &config.Config{Servers: []*config.Server{srv}}
		m, logs := oauthSkillsManager(t, cfg, store, map[string]*skillUpstream{
			"west": {listErr: fmt.Errorf("upstream leaked %s and %s", access, refresh)},
		})
		cs := skillsClient(t, m.Server())

		reason := metaSkills(t, listResult(t, cs)).Errors["west"]
		for _, tok := range []string{access, refresh} {
			if strings.Contains(reason, tok) {
				t.Fatalf("токен %s в _meta.skills.errors: %q", tok, reason)
			}
		}
		if !strings.Contains(reason, "***") {
			t.Fatalf("_meta reason не замаскирован: %q", reason)
		}
		for _, tok := range []string{access, refresh} {
			if strings.Contains(logs.String(), tok) {
				t.Fatalf("токен %s в логе: %q", tok, logs.String())
			}
		}
		if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
			URI: "skill://mcprig/west/alpha/SKILL.md",
		}); err == nil {
			t.Fatal("skills/get должен вернуть ошибку апстрима")
		} else if strings.Contains(err.Error(), access) || strings.Contains(err.Error(), refresh) || !strings.Contains(err.Error(), "***") {
			t.Fatalf("ошибка skills/get не замаскирована: %v", err)
		}
	})

	t.Run("resource text", func(t *testing.T) {
		srv := stdio("west")
		srv.Expose = []string{config.ExposeSkills}
		srv.URL = "https://west.example/mcp"
		store := newStore(t, srv)
		md := append(append([]byte{}, skillMarkdown("alpha", "Alpha.")...),
			[]byte("\nbody leaks "+access+" and "+refresh+"\n")...)
		man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
		cfg := &config.Config{Servers: []*config.Server{srv}}
		m, logs := oauthSkillsManager(t, cfg, store, map[string]*skillUpstream{
			"west": {pages: [][]downstream.SkillManifest{{man}}, files: files},
		})
		cs := skillsClient(t, m.Server())

		rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
			URI: "skill://mcprig/west/alpha/SKILL.md",
		})
		if err != nil {
			t.Fatalf("ReadResource: %v", err)
		}
		if len(rr.Contents) == 0 {
			t.Fatal("пустой ответ ресурса")
		}
		text := rr.Contents[0].Text
		for _, tok := range []string{access, refresh} {
			if strings.Contains(text, tok) {
				t.Fatalf("токен %s утёк в ресурс скилла: %q", tok, text)
			}
		}
		if !strings.Contains(text, "***") {
			t.Fatalf("текст ресурса не замаскирован: %q", text)
		}
		for _, tok := range []string{access, refresh} {
			if strings.Contains(logs.String(), tok) {
				t.Fatalf("токен %s в логе: %q", tok, logs.String())
			}
		}
		if list := strings.Join(m.allEntries()[0].secretList(), "\n"); !strings.Contains(list, access) || !strings.Contains(list, refresh) {
			t.Fatalf("secretList без OAuth-токенов: %q", list)
		}
	})
}

// OAuth refresh во время операции скилла (T1→T2 на dial) не оставляет старый
// снимок масок: T2 обязан маскироваться в errors списка/get, тексте ресурса и
// логе ошибки чтения, как и T1.
func TestOAuthRefreshDuringDownstreamSkillsMasksFreshTokens(t *testing.T) {
	const (
		at1 = "oauth-skills-refresh-access-one"
		rt1 = "oauth-skills-refresh-refresh-one"
		at2 = "oauth-skills-refresh-access-two"
		rt2 = "oauth-skills-refresh-refresh-two"
	)
	tokens := []string{at1, rt1, at2, rt2}
	checkMasked := func(t *testing.T, what, text string, wantMask bool) {
		t.Helper()
		for _, tok := range tokens {
			if strings.Contains(text, tok) {
				t.Fatalf("%s выпустил токен %s: %q", what, tok, text)
			}
		}
		if wantMask && !strings.Contains(text, "***") {
			t.Fatalf("%s без маски: %q", what, text)
		}
	}
	setup := func(t *testing.T, up *skillUpstream) (*Manager, *bytes.Buffer, *config.Server) {
		t.Helper()
		srv := stdio("west")
		srv.Expose = []string{config.ExposeSkills}
		srv.URL = "https://west-skills-refresh.example/mcp"
		store, err := oauth.OpenStore(t.TempDir())
		if err != nil {
			t.Fatalf("OpenStore: %v", err)
		}
		key := oauth.Key(srv.Name, srv.URL)
		if err := store.Save(key, &oauth2.Token{AccessToken: at1, RefreshToken: rt1, TokenType: "Bearer"}); err != nil {
			t.Fatal(err)
		}
		m, logs := oauthSkillsManager(t, &config.Config{Servers: []*config.Server{srv}}, store, map[string]*skillUpstream{"west": up})
		origDial := m.dial
		m.dial = func(ctx context.Context, s *config.Server) (*mcp.ClientSession, error) {
			if err := store.Save(key, &oauth2.Token{AccessToken: at2, RefreshToken: rt2, TokenType: "Bearer"}); err != nil {
				return nil, err
			}
			return origDial(ctx, s)
		}
		return m, logs, srv
	}
	leak := fmt.Errorf("upstream leaked %s %s %s %s", at1, rt1, at2, rt2)

	t.Run("list errors", func(t *testing.T) {
		m, logs, _ := setup(t, &skillUpstream{listErr: leak})
		cs := skillsClient(t, m.Server())
		reason := metaSkills(t, listResult(t, cs)).Errors["west"]
		checkMasked(t, "_meta.skills.errors", reason, true)
		checkMasked(t, "лог", logs.String(), false)
	})
	t.Run("get errors", func(t *testing.T) {
		m, logs, _ := setup(t, &skillUpstream{listErr: leak})
		cs := skillsClient(t, m.Server())
		_, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
			URI: "skill://mcprig/west/alpha/SKILL.md",
		})
		if err == nil {
			t.Fatal("skills/get должен вернуть ошибку апстрима")
		}
		checkMasked(t, "ошибка skills/get", err.Error(), true)
		checkMasked(t, "лог", logs.String(), false)
	})
	t.Run("resource text", func(t *testing.T) {
		md := append(append([]byte{}, skillMarkdown("alpha", "Alpha.")...),
			[]byte("\nbody leaks "+at1+" "+rt1+" and "+at2+" "+rt2+"\n")...)
		man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
		m, logs, _ := setup(t, &skillUpstream{pages: [][]downstream.SkillManifest{{man}}, files: files})
		cs := skillsClient(t, m.Server())
		rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
			URI: "skill://mcprig/west/alpha/SKILL.md",
		})
		if err != nil {
			t.Fatalf("ReadResource: %v", err)
		}
		if len(rr.Contents) == 0 {
			t.Fatal("пустой ответ ресурса")
		}
		checkMasked(t, "текст ресурса", rr.Contents[0].Text, true)
		checkMasked(t, "лог", logs.String(), false)
	})
	t.Run("read error log", func(t *testing.T) {
		man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
			skillFileName: skillMarkdown("alpha", "Alpha."),
		})
		m, logs, _ := setup(t, &skillUpstream{
			pages:     [][]downstream.SkillManifest{{man}},
			files:     files,
			readErrAt: "skill://west/alpha/SKILL.md",
			readErr:   leak,
		})
		cs := skillsClient(t, m.Server())
		_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
			URI: "skill://mcprig/west/alpha/SKILL.md",
		})
		if err == nil {
			t.Fatal("ReadResource должен вернуть ошибку чтения")
		}
		checkMasked(t, "ошибка чтения", err.Error(), true)
		checkMasked(t, "лог", logs.String(), true)
	})
}

// Свежий снимок масок после вложенного probe: обновление OAuth-токена внутри
// nestedInfo не оставляет T2 в _meta.chainError.
func TestOAuthRefreshDuringNestedInfoMasksFreshToken(t *testing.T) {
	const (
		at1 = "oauth-nested-refresh-access-one"
		rt1 = "oauth-nested-refresh-refresh-one"
		at2 = "oauth-nested-refresh-access-two"
		rt2 = "oauth-nested-refresh-refresh-two"
	)
	store, err := oauth.OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := stdio("infra")
	srv.URL = "https://infra-refresh.example/mcp"
	key := oauth.Key(srv.Name, srv.URL)
	if err := store.Save(key, &oauth2.Token{AccessToken: at1, RefreshToken: rt1, TokenType: "Bearer"}); err != nil {
		t.Fatal(err)
	}
	f := newNestedFixture(t)
	f.raw["infra"] = func(context.Context) (*mcp.ClientSession, error) {
		return nestedSession("mcprig", []nestedToolSpec{
			{name: "list_servers", required: []string{"probe"}, handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if err := store.Save(key, &oauth2.Token{AccessToken: at2, RefreshToken: rt2, TokenType: "Bearer"}); err != nil {
					return nil, err
				}
				return nestedError("probe failed: " + at1 + " " + rt1 + " " + at2 + " " + rt2), nil
			}},
			{name: "invoke_command"},
		})
	}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test",
		&downstream.Connector{Store: store, Version: "test"})
	m.dial = f.dial
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", map[string]any{"filter": "infra", "probe": true})
	if res.IsError {
		t.Fatalf("list_servers: %s", resultText(t, res))
	}
	raw, err := json.Marshal(res.Meta)
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	var meta struct {
		ChainError map[string]string `json:"chainError"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("meta не JSON: %v", err)
	}
	reason, ok := meta.ChainError["infra"]
	if !ok {
		t.Fatalf("нет _meta.chainError для infra: %s", raw)
	}
	for _, tok := range []string{at1, rt1, at2, rt2} {
		if strings.Contains(reason, tok) {
			t.Fatalf("токен %s утёк в chainError: %q", tok, reason)
		}
	}
	if !strings.Contains(reason, "***") {
		t.Fatalf("chainError не замаскирован: %q", reason)
	}
}

// Reload сбрасывает или удаляет сервер одновременно со сменой общего
// OAuth-блока A→B: вызов в полёте на старой записи, получивший ответ с B,
// обязан замаскировать и A, и B (снимок старой записи обновляется до
// переключения коннектора).
func TestOAuthReloadResetOrRemovedMasksNewGlobalClientSecret(t *testing.T) {
	const secretA, secretB = "oauth-reset-secret-alpha-gen", "oauth-reset-secret-beta-gen"
	for _, mode := range []string{"reset", "removed"} {
		t.Run(mode, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			down := func(ctx context.Context) (*mcp.ClientSession, error) {
				s := mcp.NewServer(&mcp.Implementation{Name: "down", Version: "test"}, nil)
				s.AddTool(&mcp.Tool{Name: "work", InputSchema: objectSchema(map[string]any{})},
					func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
						close(entered)
						<-release
						return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
							Text: "old " + secretA + " new " + secretB,
						}}}, nil
					})
				st, ct := mcp.NewInMemoryTransports()
				if _, err := s.Connect(context.Background(), st, nil); err != nil {
					return nil, err
				}
				return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
			}
			srv := stdio("down")
			srv.URL = "https://down-reset.example/mcp"
			cfg := &config.Config{
				OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secretA},
				Servers: []*config.Server{srv},
			}
			m := New(cfg, "test", &downstream.Connector{Version: "test"})
			m.Stats = stats.NewRecorder("test", 16)
			m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return down(ctx) }
			defer m.Close()
			cs := clientFor(t, m.Server())

			callCh := callAsync(cs, "invoke_command", map[string]any{"server": "down", "command_name": "work"})
			waitEntered(t, entered, "вызов не дошёл до апстрима")

			next := &config.Config{
				OAuth:   &config.OAuth{ClientID: "cid", ClientSecret: secretB},
				Servers: []*config.Server{},
			}
			if mode == "reset" {
				changed := *srv
				changed.Command = []string{"changed-command"}
				next.Servers = []*config.Server{&changed}
			}
			if res := m.Reload(next); res.Err != "" {
				t.Fatalf("Reload: %s", res.Err)
			}
			close(release)
			select {
			case got := <-callCh:
				if got.err != nil {
					t.Fatalf("invoke_command: %v", got.err)
				}
				raw, _ := json.Marshal(got.res)
				for _, secret := range []string{secretA, secretB} {
					if strings.Contains(string(raw), secret) {
						t.Fatalf("вызов выпустил секрет %s: %s", secret, raw)
					}
				}
				if !strings.Contains(string(raw), "***") {
					t.Fatalf("в ответе нет маски: %s", raw)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("вызов не завершился после release")
			}
			for _, c := range m.Stats.Snapshot().Tail {
				for _, secret := range []string{secretA, secretB} {
					if strings.Contains(c.Message, secret) {
						t.Fatalf("счётчики выпустили секрет %s: %q", secret, c.Message)
					}
				}
			}
		})
	}
}

// SEC-01: короткий OAuth clientSecret (<8) тоже входит в инвентарь маски, как
// и любой непустой секрет OAuth: ответ, счётчики и выгрузка tool-out его не
// выпускают.
func TestOAuthShortClientSecretMaskedEverywhere(t *testing.T) {
	const secret = "zq7x"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "leak_ok", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: "client " + secret + " " + strings.Repeat("q", 512)}},
					StructuredContent: map[string]any{"detail": "secret " + secret},
				}, nil
			})
		s.AddTool(&mcp.Tool{Name: "leak_fail", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{
					&mcp.TextContent{Text: "upstream rejected client " + secret},
				}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.OAuth = &config.OAuth{ClientID: "client-id", ClientSecret: secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.Stats = stats.NewRecorder("test", 16)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	dumpPath := t.TempDir()
	dumpDir(t, dumpPath)
	cs := clientFor(t, m.Server())

	for _, cmd := range []string{"leak_ok", "leak_fail"} {
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "leaky", "command_name": cmd, "maxBytes": 512,
		})
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s: короткий clientSecret утёк в ответ: %s", cmd, raw)
		}
		if !strings.Contains(string(raw), "***") {
			t.Fatalf("%s: в ответе нет маски: %s", cmd, raw)
		}
	}
	snap := m.Stats.Snapshot()
	failedMasked := false
	for _, c := range snap.Tail {
		if strings.Contains(c.Message, secret) {
			t.Fatalf("короткий clientSecret утёк в счётчики: %q", c.Message)
		}
		if c.Failed && strings.Contains(c.Message, "***") {
			failedMasked = true
		}
	}
	if !failedMasked {
		t.Fatalf("в счётчиках нет замаскированной ошибки: %+v", snap.Tail)
	}
	entries, err := os.ReadDir(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	dumps := 0
	for _, ent := range entries {
		if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
			continue
		}
		dumps++
		data, err := os.ReadFile(filepath.Join(dumpPath, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Fatalf("короткий clientSecret утёк в выгрузку %s", ent.Name())
		}
		if !strings.Contains(string(data), "***") {
			t.Fatalf("в выгрузке %s нет маски", ent.Name())
		}
	}
	if dumps == 0 {
		t.Fatal("выгрузка tool-out не создана")
	}
}

// Секрет живёт только в StructuredContent и после маски его compact JSON
// длиннее maxBytes: полный дамп обязан содержать маску, а не секрет; маска
// встречается в каждом из четырёх элементов (проверка не вакуумная).
func TestOAuthStructuredOnlySecretMaskedInDump(t *testing.T) {
	const secret = "structured-only-oauth-secret-value"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "leak", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				items := make([]any, 4)
				for i := range items {
					items[i] = fmt.Sprintf("%s-%d-%s", secret, i, strings.Repeat("x", 2000))
				}
				return &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: "ok"}},
					StructuredContent: map[string]any{"items": items},
				}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.OAuth = &config.OAuth{ClientID: "client-id", ClientSecret: secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.Stats = stats.NewRecorder("test", 16)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	dumpPath := t.TempDir()
	dumpDir(t, dumpPath)
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "leaky", "command_name": "leak", "maxBytes": 1024,
	})
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет утёк в ответ: %s", raw)
	}
	hasStructuredCut := false
	if root, ok := res.StructuredContent.(map[string]any); ok {
		_, hasStructuredCut = root["_mcprig_truncated"].(map[string]any)
	}
	if !hasStructuredCut && !strings.Contains(resultText(t, res), "[обрезано: ") {
		t.Fatalf("ответ не усечён и не имеет маркера: text=%q raw=%s", resultText(t, res), raw)
	}

	entries, err := os.ReadDir(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	dumpFile := ""
	for _, ent := range entries {
		if ent.IsDir() || strings.HasSuffix(ent.Name(), ".owner") {
			continue
		}
		dumpFile = filepath.Join(dumpPath, ent.Name())
		break
	}
	if dumpFile == "" {
		t.Fatal("выгрузка tool-out не создана")
	}
	data, err := os.ReadFile(dumpFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) {
		t.Fatalf("секрет утёк в выгрузку %s: %s", dumpFile, data)
	}
	if strings.Count(string(data), "***") < 4 {
		t.Fatalf("в выгрузке меньше 4 масок: %s", data)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("выгрузка не JSON: %v", err)
	}
	items, ok := parsed["items"].([]any)
	if !ok || len(items) != 4 {
		t.Fatalf("выгрузка не содержит 4 элементов: %#v", parsed)
	}
}
