package oauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"github.com/akrhin/mcprig/internal/safelog"
)

// Handler — OAuth-обработчик MCP-транспорта: SDK-обработчик, методы продвинуты
// встраиванием.
type Handler struct {
	*auth.AuthorizationCodeHandler
	// тестовый шов: тесты гоняют поток входа без браузера и приёмника; тот же
	// fetch SDK получает в AuthorizationCodeFetcher, других читателей нет.
	fetch func(context.Context, *auth.AuthorizationArgs) (*auth.AuthorizationResult, error)
}

// Options — параметры фабрики обработчика.
type Options struct {
	ServerName   string
	ServerURL    string
	RedirectURL  string // обязателен, http://127.0.0.1:<port>/callback — порт задаёт приёмник
	ClientID     string // если пуст — динамическая регистрация клиента
	ClientSecret string
	Scopes       []string
	Browser      func(url string) error // nil — openBrowser
	// Authorize забирает URL авторизации и возвращает код: так вход уводится
	// из процесса, который не может принять редирект сам (панель отдаёт ссылку
	// в браузер пользователя). nil — браузер и loopback-приёмник.
	Authorize func(context.Context, string) (*Result, error)
	Store     *Store // nil — токены не сохраняются
	// SingleAttempt отклоняет повторный поток: один человек у браузера, и
	// вторая ссылка молча отменяет первую, которую он уже открыл.
	SingleAttempt bool
	Log           *slog.Logger
}

// callbackAddr — адрес приёмника из redirect_uri: браузер вернётся ровно на
// указанный там порт, поэтому слушать другой — гарантированный пятиминутный
// таймаут. Без порта (или с ":0") возвращаться некуда — это ошибка конфигурации,
// а не повод слушать эфемерный порт.
func callbackAddr(redirectURL string) (string, error) {
	u, err := url.Parse(redirectURL)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" || !isLoopbackHost(u.Hostname()) {
		return "", fmt.Errorf("oauth: неверный RedirectURL %q: нужен http:// на loopback-адресе", redirectURL)
	}
	host, port := u.Hostname(), u.Port()
	if port == "" || port == "0" {
		return "", errors.New("oauth: redirectUrl без порта — браузеру некуда вернуться, укажите http://127.0.0.1:<port>/callback")
	}
	return net.JoinHostPort(host, port), nil
}

// NewHandler собирает auth.AuthorizationCodeHandler: обнаружение метаданных,
// DCR, PKCE, обмен кода и refresh делаются go-sdk, здесь — только регистрация
// клиента, хранение токенов и приём редиректа.
func NewHandler(_ context.Context, o Options) (*Handler, error) {
	if o.RedirectURL == "" {
		return nil, errors.New("oauth: RedirectURL обязателен")
	}
	if o.ServerName == "" {
		return nil, errors.New("oauth: не указано имя сервера")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	browser := o.Browser
	if browser == nil {
		browser = BrowserOpen
	}
	// Локальный приёмник кода создаёт только режим без внешнего Authorize;
	// в нём RedirectURL обязан быть http на loopback. Когда callback принимает
	// панель/внешний обработчик, адрес приёма задаёт он (включая https).
	var addr string
	if o.Authorize == nil {
		var err error
		addr, err = callbackAddr(o.RedirectURL)
		if err != nil {
			return nil, err
		}
	}
	key := Key(o.ServerName, o.ServerURL)

	var started atomic.Bool
	fetch := func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		if o.SingleAttempt && !started.CompareAndSwap(false, true) {
			return nil, fmt.Errorf("oauth %s: повторная авторизация не начинается — вход уже запрошен", o.ServerName)
		}
		log.Info("требуется авторизация MCP-сервера: откройте URL в браузере",
			"server", safelog.Value(o.ServerName), "url", safelog.Value(authLogURL(args.URL)))
		if o.Authorize != nil {
			res, err := o.Authorize(ctx, args.URL)
			if err != nil {
				return nil, fmt.Errorf("oauth %s: %w", o.ServerName, err)
			}
			return &auth.AuthorizationResult{Code: res.Code, State: res.State, Iss: res.Iss}, nil
		}
		cb, err := NewCallback(addr, stateFromURL(args.URL))
		if err != nil {
			return nil, fmt.Errorf("oauth %s: %w", o.ServerName, err)
		}
		defer cb.Close()
		if err := browser(args.URL); err != nil {
			log.Warn("не удалось открыть браузер, откройте URL авторизации вручную",
				"server", safelog.Value(o.ServerName), "err", safelog.Value(err.Error()))
		}
		res, err := cb.Wait(ctx)
		if err != nil {
			return nil, fmt.Errorf("oauth %s: %w", o.ServerName, err)
		}
		return &auth.AuthorizationResult{Code: res.Code, State: res.State, Iss: res.Iss}, nil
	}

	cfg := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:              o.RedirectURL,
		RequestRefreshToken:      true,
		AuthorizationCodeFetcher: fetch,
		// Тот же ограниченный клиент, что у обновления сохранённого токена:
		// SDK идёт им за метаданными, обменивает код и обновляет токен по
		// refresh_token. RestrictRedirects скопирует клиент и добавит проверку
		// редиректа, а таймаут останется наш — иначе молчащий token endpoint
		// держал бы интерактивный вход вечно.
		Client: refreshClient,
	}

	if o.ClientID != "" {
		creds := &oauthex.ClientCredentials{ClientID: o.ClientID}
		if o.ClientSecret != "" {
			creds.ClientSecretAuth = &oauthex.ClientSecretAuth{ClientSecret: o.ClientSecret}
		}
		cfg.PreregisteredClient = creds
	} else {
		cfg.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName:              "mcprig",
				RedirectURIs:            []string{o.RedirectURL},
				GrantTypes:              []string{"authorization_code", "refresh_token"},
				ResponseTypes:           []string{"code"},
				TokenEndpointAuthMethod: "none",
			},
		}
	}

	if len(o.Scopes) > 0 {
		cfg.ScopeFilter = func([]string) []string { return o.Scopes }
	}

	if o.Store != nil {
		if tok, ok := o.Store.Load(key); ok {
			log.Info("используется сохранённый OAuth-токен",
				"server", safelog.Value(o.ServerName), "expiry", tok.Expiry)
			cfg.InitialTokenSource = savedTokenSource(o.Store, key, tok, log, o.ServerName)
		}
	}

	cfg.NewTokenSource = func(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
		src := oc.TokenSource(ctx, tok)
		if o.Store == nil {
			return src, nil
		}
		if err := o.Store.Save(key, tok); err != nil {
			log.Warn("не удалось сохранить OAuth-токен", "server", safelog.Value(o.ServerName), "err", safelog.Value(err.Error()))
		}
		err := o.Store.SaveClient(key, ClientInfo{
			ClientID:     oc.ClientID,
			ClientSecret: oc.ClientSecret,
			TokenURL:     oc.Endpoint.TokenURL,
			AuthStyle:    oc.Endpoint.AuthStyle,
		})
		if err != nil {
			log.Warn("не удалось сохранить регистрацию OAuth-клиента", "server", safelog.Value(o.ServerName), "err", safelog.Value(err.Error()))
		}
		return &persistingSource{base: src, store: o.Store, key: key, last: tok.AccessToken, log: log, server: o.ServerName}, nil
	}

	h, err := auth.NewAuthorizationCodeHandler(cfg)
	if err != nil {
		return nil, fmt.Errorf("oauth %s: %w", o.ServerName, err)
	}
	return &Handler{AuthorizationCodeHandler: h, fetch: fetch}, nil
}

// refreshClient — HTTP-клиент обновления сохранённого токена. Таймаут —
// предел ожидания token endpoint: обновление идёт из фонового контекста,
// который не отменяется, и http.DefaultClient без таймаута висел бы на
// молчащем endpoint вечно. Переменная — шов для тестов: боевой предел 30 с.
var refreshClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: sameHostRedirect}

// sameHostRedirect держит refresh-токен на хосте token endpoint: кросс-хостовый
// редирект унёс бы Authorization/refresh_token чужому, а https→http раскрыл бы
// их в открытом канале. Тот же инвариант, что у downstream.SameHostRedirect.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("слишком много редиректов — проверьте url сервера")
	}
	if len(via) == 0 {
		return nil
	}
	if req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("редирект на другой хост отклонён: %s", req.URL.Host)
	}
	if (via[0].URL.Scheme == "https" || via[len(via)-1].URL.Scheme == "https") && req.URL.Scheme != "https" {
		return fmt.Errorf("редирект с https на %s отклонён: понижение схемы", req.URL.Scheme)
	}
	return nil
}

// savedTokenSource отдаёт сохранённый токен и, если для него известны
// регистрация клиента и token endpoint, обновляет его по refresh_token без
// браузера. Без этих данных token endpoint неизвестен до Authorize, поэтому
// просроченный токен даст 401/403 и обычный поток авторизации.
func savedTokenSource(store *Store, key string, tok *oauth2.Token, log *slog.Logger, server string) oauth2.TokenSource {
	info, ok := store.LoadClient(key)
	if !ok || info.TokenURL == "" || info.ClientID == "" {
		return oauth2.StaticTokenSource(tok)
	}
	cfg := &oauth2.Config{
		ClientID:     info.ClientID,
		ClientSecret: info.ClientSecret,
		Endpoint:     oauth2.Endpoint{TokenURL: info.TokenURL, AuthStyle: info.AuthStyle},
	}
	// Фоновый контекст: источник живёт дольше запроса, который его создал.
	// HTTP-клиент передаётся контекстом — поля Client у oauth2.Config нет.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, refreshClient)
	return &persistingSource{
		base:   cfg.TokenSource(ctx, tok),
		store:  store,
		key:    key,
		last:   tok.AccessToken,
		log:    log,
		server: server,
	}
}

// persistingSource пишет в хранилище обновлённый токен, но только когда
// сменился access_token.
type persistingSource struct {
	mu     sync.Mutex
	base   oauth2.TokenSource
	store  *Store
	key    string
	last   string
	log    *slog.Logger
	server string
}

func (p *persistingSource) Token() (*oauth2.Token, error) {
	tok, err := p.base.Token()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	changed := tok.AccessToken != p.last
	p.last = tok.AccessToken
	p.mu.Unlock()
	if !changed {
		return tok, nil
	}
	if err := p.store.Save(p.key, tok); err != nil {
		p.log.Warn("не удалось сохранить обновлённый OAuth-токен", "server", safelog.Value(p.server), "err", safelog.Value(err.Error()))
	}
	return tok, nil
}

// authLogURL оставляет от URL авторизации только scheme://host/path: state и
// прочие query-параметры — одноразовые секреты потока входа, им не место в
// журнале. Битый URL не логируем сырьём.
func authLogURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[некорректный URL авторизации]"
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// stateFromURL достаёт state из URL авторизации, чтобы приёмник кода мог
// отклонить чужой редирект.
func stateFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("state")
}

// BrowserOpen открывает URL авторизации. Переменная, а не параметр, потому что
// Connector в internal/downstream не имеет поля для браузера: тесты подменяют
// её, чтобы не запускать настоящий.
var BrowserOpen = openBrowser

// openBrowser запускает URL в браузере по умолчанию, не дожидаясь его закрытия.
func openBrowser(raw string) error {
	name, args, err := browserCommand(runtime.GOOS, raw)
	if err != nil {
		return err
	}
	return exec.CommandContext(context.Background(), name, args...).Start()
}

// browserCommand выбирает системную команду открытия URL; вынесено ради
// теста Windows-ветки на любом раннере без запуска браузера.
func browserCommand(goos, raw string) (string, []string, error) {
	switch goos {
	case "linux":
		return "xdg-open", []string{raw}, nil
	case "darwin":
		return "open", []string{raw}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", raw}, nil
	default:
		return "", nil, fmt.Errorf("открытие браузера не поддерживается на %s", goos)
	}
}
