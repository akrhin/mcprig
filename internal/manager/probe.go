package manager

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
)

const probeTimeout = 60 * time.Second

// probeSession — соединение probe; дырка для тестов, как probe у здоровья.
type probeSession func(context.Context, *config.Server) (*mcp.ClientSession, error)

type probeResult struct {
	OK    bool     `json:"ok"`
	Tools []string `json:"tools"`
	Error string   `json:"error,omitempty"`
	MS    int64    `json:"ms"`
}

// probeServer — initialize + tools/list, бюджет 60 с. Ошибка всегда в теле, не
// в статусе: probe не валит API.
func (m *Manager) probeServer(ctx context.Context, srv registry.Server) probeResult {
	start := time.Now()
	out := probeResult{Tools: []string{}}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	expanded := expandServer(srv, m.sec)
	var sets []*registry.Set
	if m.store != nil {
		sets = m.setsUsing(srv.Name)
	}
	inventory := newPanelSecretInventory(expanded, m.opts.DataDir, sets)
	// ConfigError готовой копии — тот же отказ, с которым набор не взял бы
	// сервер: Check на сырой записи не видел ни раскрытия, ни умолчаний.
	if msg := expanded.ConfigError; msg != "" {
		out.Error = truncate(inventory.scrub(msg), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	session, err := m.probeConnect(ctx, expanded)
	if err != nil {
		out.Error = truncate(inventory.scrub(err.Error()), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	defer session.Close()

	secrets := inventory.secrets()
	tools, err := listAllBrowseTools(ctx, session, secrets)
	if err != nil {
		out.Error = truncate(config.ScrubSecrets(err.Error(), secrets), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	for _, t := range tools {
		out.Tools = append(out.Tools, config.ScrubSecrets(t.Name, secrets))
	}
	out.OK = true
	out.MS = time.Since(start).Milliseconds()
	return out
}

func (m *Manager) probeConnect(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
	if m.connect != nil {
		return m.connect(ctx, srv)
	}
	return m.connectorFor(srv).Connect(ctx, srv)
}

// connectorFor собирает тот же Connector, что probe и browse используют для
// сервера реестра: версия, суженное окружение ребёнка и токен-хранилище набора.
func (m *Manager) connectorFor(srv *config.Server) *downstream.Connector {
	var sets []*registry.Set
	if m.store != nil {
		sets = m.setsUsing(srv.Name)
	}
	return connectorForServer(m.version, m.sec, m.opts.DataDir, sets, srv)
}

// connectorForServer — единственное место сборки Connector для probe/browse.
func connectorForServer(version string, sec *Secrets, dataDir string, sets []*registry.Set, srv *config.Server) *downstream.Connector {
	return &downstream.Connector{
		Version: version,
		Env:     managerEnv(sec),
		Store:   oauthStoreForServer(dataDir, sets, srv),
		// probe и browse не водят человека в браузер: вход запускает панель
		// отдельной кнопкой, а проба лишь сообщает, что он нужен.
		Authorize: func(context.Context, string) (*oauth.Result, error) {
			return nil, errors.New("требуется вход — авторизуйте сервер в наборе на панели")
		},
	}
}

// oauthStoreForServer открывает хранилище токенов набора, в котором сервер
// авторизован. Панель пишет токен в sets/<id>/oauth.json того набора, где
// нажали «Войти»; сервер может входить в несколько наборов, поэтому сперва
// берём набор с действующим токеном, затем с истёкшим (SDK попробует refresh),
// иначе первый по ID.
func oauthStoreForServer(dataDir string, sets []*registry.Set, srv *config.Server) *oauth.Store {
	if srv == nil || srv.URL == "" || dataDir == "" {
		return nil
	}
	key := oauth.Key(srv.Name, srv.URL)
	var first, firstToken *oauth.Store
	firstID, tokenID := "", ""
	for _, set := range sets {
		if set == nil || !slices.Contains(set.Servers, srv.Name) {
			continue
		}
		dir, jerr := safepath.Join(dataDir, "sets", set.ID)
		if jerr != nil {
			slog.Default().Warn("хранилище OAuth набора отклонено: путь вне шаблона",
				"set", safelog.Value(set.ID), "err", safelog.Value(jerr.Error()))
			continue
		}
		store, err := oauth.OpenStore(dir)
		if err != nil {
			slog.Default().Warn("хранилище OAuth набора отклонено: токен недоступен",
				"set", safelog.Value(set.ID), "path", safelog.Value(dir), "err", safelog.Value(err.Error()))
			continue
		}
		if tok, ok := store.Load(key); ok {
			if tok.Valid() {
				return store
			}
			if firstToken == nil || set.ID < tokenID {
				firstToken, tokenID = store, set.ID
			}
		}
		if first == nil || set.ID < firstID {
			first, firstID = store, set.ID
		}
	}
	if firstToken != nil {
		return firstToken
	}
	return first
}
