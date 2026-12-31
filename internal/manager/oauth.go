package manager

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
)

// authFlowTimeout — сколько панель ждёт, пока человек пройдёт вход по ссылке.
// Пятнадцать секунд health-пробы тут не годятся: браузер у него, а не у нас.
const authFlowTimeout = 10 * time.Minute

// authorizeDefaultRedirect — адрес приёма кода для прямого вызова authorize в
// тестах; боевой путь apiServerAuthorize берёт callbackURL().
const authorizeDefaultRedirect = "http://127.0.0.1:1234/oauth/callback"

// authFlow — состояние входа одного сервера одного набора.
type authFlow struct {
	State    string `json:"state"` // idle | pending | ok | error
	URL      string `json:"url,omitempty"`
	Message  string `json:"message,omitempty"`
	instance uint64 `json:"-"`
}

// errOAuthStaleInstance отличает запоздалый вход старого экземпляра набора
// от ошибки подключения: он не должен писать токены и перезапускать новый.
var errOAuthStaleInstance = errors.New("набор пересоздан или удалён — вход не применён к новому экземпляру")

// authorizeDoneHook — шов теста: вызывается при завершении фонового входа.
var authorizeDoneHook func(setID string, instance uint64)

// authorizeBeforeOpenHook — шов теста: задерживает вход до проверки Instance
// и открытия oauth.Store, чтобы проверить отсутствие MkdirAll для старого набора.
var authorizeBeforeOpenHook func(setID string, instance uint64)

// authorizeBeforePublishHook — шов теста: задерживает POST между чтением
// Instance и публикацией pending под per-set замком.
var authorizeBeforePublishHook func(setID string, instance uint64)

// openOAuthStore — шов теста: позволяет задержать открытие oauth.Store внутри
// per-set замка и проверить, что DELETE того же набора его ждёт.
var openOAuthStore = oauth.OpenStore

type authOutcome struct {
	res *oauth.Result
	err error
}

func authKey(setID, server string) string { return setID + "\x00" + server }

// apiServerAuthorize заводит вход по OAuth для сервера набора. Только POST:
// вход перезапускает набор, а GET не должен менять состояние. Панель опрашивает
// состояние отдельным GET .../authorize/status.
func (m *Manager) apiServerAuthorize(req *request) error {
	setID, name := req.args[0], req.args[1]
	instance, srv, err := m.authorizeTargetInstance(setID, name)
	if err != nil {
		return err
	}
	key := authKey(setID, name)
	redirect, err := m.callbackURL()
	if err != nil {
		return err
	}
	if hook := authorizeBeforePublishHook; hook != nil {
		hook(setID, instance)
	}
	// Проверка актуального экземпляра и публикация pending — под тем же
	// per-set замком, что DELETE/CREATE: запоздалый POST старого набора не
	// затрёт pending нового. Сеть и callbackURL под замком не выполняются.
	l := m.rt.SetLock(setID)
	l.Lock()
	cur := m.store.Set(setID)
	if cur == nil || cur.Instance != instance {
		l.Unlock()
		return notFound("набор " + setID + " не найден")
	}
	if pending := m.flowViewFor(key, instance); pending.State == "pending" {
		l.Unlock()
		pending.instance = 0
		writeJSON(req.w, http.StatusAccepted, pending)
		return nil
	}
	m.setFlowFor(key, instance, authFlow{State: "pending"})
	l.Unlock()
	// Ответ фиксирован до запуска горутины: иначе мгновенная ошибка подключения
	// кладёт в тело 202 состояние error, и ответ зависит от гонки с ней.
	writeJSON(req.w, http.StatusAccepted, authFlow{State: "pending"})
	go m.authorizeForInstance(setID, instance, srv, redirect)
	return nil
}

// apiAuthorizeStatus отдаёт состояние входа для опроса из панели: GET менять
// состояние не может, поэтому запуск и чтение разведены по разным маршрутам.
// Условия те же, что у запуска: без них статус «idle» обещает живой вход в
// набор, которого нет, и диалог панели крутится вечно.
func (m *Manager) apiAuthorizeStatus(req *request) error {
	setID, name := req.args[0], req.args[1]
	instance, _, err := m.authorizeTargetInstance(setID, name)
	if err != nil {
		return err
	}
	writeJSON(req.w, http.StatusOK, m.flowViewFor(authKey(setID, name), instance))
	return nil
}

// authorizeTargetInstance — условия входа вместе с номером экземпляра
// набора: фоновый вход привязывается к нему, а не только к id.
func (m *Manager) authorizeTargetInstance(setID, name string) (uint64, *config.Server, error) {
	set := m.store.Set(setID)
	if set == nil {
		return 0, nil, notFound("набор " + setID + " не найден")
	}
	srv := m.store.Server(name)
	if srv == nil {
		return 0, nil, notFound("сервер " + name + " не найден")
	}
	if !slices.Contains(set.Servers, name) {
		return 0, nil, badRequest("сервер " + name + " не входит в набор " + setID)
	}
	if srv.URL == "" {
		return 0, nil, badRequest("OAuth поддерживается только у удалённого сервера (transport: http)")
	}
	return set.Instance, srv, nil
}

// authorizeConnect — соединение OAuth-проверки; дырка для тестов, в бою
// вызывает Connector.Connect как есть.
var authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
	return conn.Connect(ctx, srv)
}

// authorize повторяет подключение сервера тем же соединителем, что и набор:
// без токена он упрётся в 401 и попросит ссылку, ссылку получит панель.
func (m *Manager) authorize(setID string, srv *config.Server) {
	var instance uint64
	if set := m.store.Set(setID); set != nil {
		instance = set.Instance
	}
	m.authorizeForInstance(setID, instance, srv, authorizeDefaultRedirect)
}

// authorizeForInstance выполняет вход для конкретного экземпляра набора:
// запись токенов и перезапуск проверяют Instance под замком набора, поэтому
// запоздалый вход после DELETE/CREATE не переносит доступ на новый набор.
func (m *Manager) authorizeForInstance(setID string, instance uint64, srv *config.Server, redirect string) {
	if hook := authorizeDoneHook; hook != nil {
		defer hook(setID, instance)
	}
	key := authKey(setID, srv.Name)
	expanded := expandServer(srv, m.sec)
	if expanded.ConfigError != "" {
		m.finishFlowFor(key, instance, errors.New(expanded.ConfigError))
		return
	}
	srv = expanded
	ctx, cancel := context.WithTimeout(m.ctx, authFlowTimeout)
	defer cancel()

	dir, jerr := safepath.Join(m.opts.DataDir, "sets", setID)
	if jerr != nil {
		m.finishFlowFor(key, instance, jerr)
		return
	}
	if hook := authorizeBeforeOpenHook; hook != nil {
		hook(setID, instance)
	}
	var store *oauth.Store
	var err error
	if instance != 0 {
		// Проверка и OpenStore — под per-set замком: удаление старого набора не
		// может вклиниться между ними и каталог не пересоздаётся после DELETE.
		l := m.rt.SetLock(setID)
		l.Lock()
		if !m.oauthInstanceCurrent(setID, instance) {
			l.Unlock()
			m.finishFlowFor(key, instance, errOAuthStaleInstance)
			return
		}
		store, err = openOAuthStore(dir)
		if err == nil && !m.oauthInstanceCurrent(setID, instance) {
			l.Unlock()
			m.finishFlowFor(key, instance, errOAuthStaleInstance)
			return
		}
		l.Unlock()
		if err == nil {
			m.guardOAuthStore(store, setID, instance)
		}
	} else {
		store, err = openOAuthStore(dir)
	}
	if err != nil {
		m.finishFlowFor(key, instance, err)
		return
	}
	own := config.OAuth{}
	if srv.OAuth != nil {
		own = *srv.OAuth
	}
	// Адрес приёма кода задаёт панель: её сервер уже слушает тот адрес, по
	// которому человек открыл панель в браузере.
	own.RedirectURL = redirect
	own.CallbackPort = 0
	target := *srv
	target.OAuth = &own

	conn := &downstream.Connector{
		Version: m.version,
		Store:   store,
		Log:     m.log,
		Browser: func(string) error { return nil },
		Authorize: func(ctx context.Context, authURL string) (*oauth.Result, error) {
			return m.waitAuthorizationFor(ctx, key, instance, authURL)
		},
	}
	session, err := authorizeConnect(ctx, conn, &target)
	if err == nil {
		if cerr := session.Close(); cerr != nil {
			m.log.Warn("закрытие сессии OAuth-проверки не удалось", "server", safelog.Value(srv.Name), "err", safelog.Value(cerr.Error()))
		}
	}
	if err != nil {
		m.finishFlowFor(key, instance, err)
		return
	}

	msg := "сервер подключился без OAuth — токен не понадобился"
	if _, ok := store.Load(oauth.Key(srv.Name, srv.URL)); ok {
		msg = "токен сохранён"
	}
	// Набор читает токен при старте: без перезапуска сервер останется 401.
	// Перезапускаем только тот же экземпляр, иначе запоздалый вход поднял бы
	// новый набор с чужой OAuth-учёткой.
	if instance != 0 {
		if rerr := m.restartAuthorizedSet(setID, instance); rerr != nil {
			if errors.Is(rerr, errOAuthStaleInstance) {
				m.finishFlowFor(key, instance, rerr)
				return
			}
			msg += "; перезапуск набора не удался: " + rerr.Error()
		}
	} else if set := m.store.Set(setID); set != nil {
		if _, rerr := m.RestartSet(context.Background(), set); rerr != nil {
			msg += "; перезапуск набора не удался: " + rerr.Error()
		}
	}
	m.finishFlowMessageFor(key, instance, msg)
}

// oauthInstanceCurrent проверяет, что в реестре всё ещё живёт нужный
// экземпляр набора. Вызывать под per-set замком.
func (m *Manager) oauthInstanceCurrent(setID string, instance uint64) bool {
	cur := m.store.Set(setID)
	return cur != nil && cur.Instance == instance
}

// guardOAuthStore вешает проверку экземпляра под замком набора на запись
// токенов и клиента: DELETE/CREATE не вклинится между проверкой и файлом.
func (m *Manager) guardOAuthStore(store *oauth.Store, setID string, instance uint64) {
	store.SetWriteGuard(func(fn func() error) error {
		l := m.rt.SetLock(setID)
		l.Lock()
		defer l.Unlock()
		if !m.oauthInstanceCurrent(setID, instance) {
			return errOAuthStaleInstance
		}
		return fn()
	})
}

// restartAuthorizedSet перезапускает набор, только если под замком набора
// всё ещё лежит тот же экземпляр.
func (m *Manager) restartAuthorizedSet(setID string, instance uint64) error {
	l := m.rt.SetLock(setID)
	l.Lock()
	defer l.Unlock()
	fresh := m.store.Set(setID)
	if fresh == nil || fresh.Instance != instance {
		return errOAuthStaleInstance
	}
	_, err := m.restartSetLocked(context.Background(), fresh)
	return err
}

// waitAuthorization отдаёт URL панели и ждёт код из её HTTP-приёмника.
func (m *Manager) waitAuthorization(ctx context.Context, key, authURL string) (*oauth.Result, error) {
	return m.waitAuthorizationFor(ctx, key, 0, authURL)
}

func (m *Manager) waitAuthorizationFor(ctx context.Context, key string, instance uint64, authURL string) (*oauth.Result, error) {
	state := authURLState(authURL)
	if state == "" {
		return nil, errors.New("в URL авторизации нет параметра state")
	}
	ch := make(chan authOutcome, 1)
	m.authMu.Lock()
	if m.authWait == nil {
		m.authWait = map[string]chan authOutcome{}
	}
	if _, busy := m.authWait[state]; busy {
		m.authMu.Unlock()
		return nil, errors.New("этот вход уже выполняется — дождитесь ответа")
	}
	m.authWait[state] = ch
	if m.authFlows == nil {
		m.authFlows = map[string]*authFlow{}
	}
	if f, ok := m.authFlows[key]; ok {
		if instance == 0 || f.instance == 0 || f.instance == instance {
			f.URL = authURL
		}
	} else {
		m.authFlows[key] = &authFlow{State: "pending", URL: authURL, instance: instance}
	}
	m.authMu.Unlock()
	defer func() {
		m.authMu.Lock()
		delete(m.authWait, state)
		m.authMu.Unlock()
	}()

	select {
	case o := <-ch:
		return o.res, o.err
	case <-ctx.Done():
		return nil, fmt.Errorf("ссылка не использована за %s — код не получен; начните вход заново", humanDuration(authFlowTimeout))
	}
}

// handleAuthCallback принимает редирект сервера авторизации. Публичный маршрут:
// у браузера нет ни сессии панели, ни её куки, а state уже привязан к входу.
func (m *Manager) handleAuthCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		m.methodNotAllowed(w, []string{http.MethodGet})
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	m.authMu.Lock()
	ch := m.authWait[state]
	if ch != nil {
		// state одноразовый: снимаем запись сразу, чтобы повторный callback
		// не получил страницу успеха, пока waiter ещё не удалил её сам.
		delete(m.authWait, state)
	}
	m.authMu.Unlock()
	if ch == nil {
		http.Error(w, "ссылка устарела или вход уже завершён — начните вход заново", http.StatusBadRequest)
		return
	}
	if e := q.Get("error"); e != "" {
		msg := e
		if d := q.Get("error_description"); d != "" {
			msg += ": " + d
		}
		if !deliverAuth(ch, authOutcome{err: fmt.Errorf("сервер авторизации вернул ошибку: %s", msg)}) {
			http.Error(w, authAlreadyHandled, http.StatusConflict)
			return
		}
		http.Error(w, "авторизация отклонена: "+msg, http.StatusBadRequest)
		return
	}
	code := q.Get("code")
	if code == "" {
		if !deliverAuth(ch, authOutcome{err: errors.New("в ответе сервера нет параметра code")}) {
			http.Error(w, authAlreadyHandled, http.StatusConflict)
			return
		}
		http.Error(w, "в ответе сервера нет параметра code", http.StatusBadRequest)
		return
	}
	if !deliverAuth(ch, authOutcome{res: &oauth.Result{Code: code, State: state, Iss: q.Get("iss")}}) {
		http.Error(w, authAlreadyHandled, http.StatusConflict)
		return
	}
	setHTMLHeaders(w)
	fmt.Fprint(w, authDonePage)
}

const authAlreadyHandled = "код авторизации уже обработан или вход завершён — начните вход заново"

// deliverAuth сообщает, удалось ли отдать исход ждущему входу: false значит,
// что код отброшен и показывать страницу успеха нельзя.
func deliverAuth(ch chan authOutcome, o authOutcome) bool {
	select {
	case ch <- o:
		return true
	default:
		return false
	}
}

// CallbackURLFor — адрес приёма кода с учётом собственного TLS панели
// (useTLS=true без publicURL даёт https://host:port/oauth/callback).
func CallbackURLFor(publicURL, host string, port int, useTLS bool) (string, error) {
	return callbackURL(publicURL, host, port, useTLS)
}

func callbackURL(publicURL, host string, port int, useTLS bool) (string, error) {
	if publicURL != "" {
		return publicURL + "/oauth/callback", nil
	}
	if host == "" || isUnspecifiedAddr(host) {
		host = lanIPv4()
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return "", errors.New("не удалось определить адрес панели для приёма кода: задайте host в настройках")
	}
	scheme := "http"
	if useTLS {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/oauth/callback", nil
}

func (m *Manager) callbackURL() (string, error) {
	// Без PUBLIC_URL TLS-панель слушает только https: http-redirect упирается
	// в TLS-порт (400) или отвергается провайдером.
	return CallbackURLFor(m.opts.PublicURL, m.opts.Host, m.opts.Port, m.tls != nil)
}

func lanIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if v4 := ipnet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

func authURLState(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("state")
}

func (m *Manager) flowView(key string) authFlow {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if f, ok := m.authFlows[key]; ok {
		return *f
	}
	return authFlow{State: "idle"}
}

// flowViewFor скрывает состояние входа другого экземпляра набора: новый
// набор не должен видеть pending/error от старого входа.
func (m *Manager) flowViewFor(key string, instance uint64) authFlow {
	f := m.flowView(key)
	if f.instance != 0 && f.instance != instance {
		return authFlow{State: "idle"}
	}
	return f
}

func (m *Manager) setFlow(key string, f authFlow) {
	m.setFlowFor(key, 0, f)
}

func (m *Manager) setFlowFor(key string, instance uint64, f authFlow) {
	f.instance = instance
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if m.authFlows == nil {
		m.authFlows = map[string]*authFlow{}
	}
	m.authFlows[key] = &f
}

func (m *Manager) finishFlowFor(key string, instance uint64, err error) {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if f, ok := m.authFlows[key]; ok {
		if instance != 0 && f.instance != 0 && f.instance != instance {
			return
		}
		f.State = "error"
		f.URL = ""
		f.Message = err.Error()
	}
}

func (m *Manager) finishFlowMessageFor(key string, instance uint64, msg string) {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if f, ok := m.authFlows[key]; ok {
		if instance != 0 && f.instance != 0 && f.instance != instance {
			return
		}
		f.State = "ok"
		f.URL = ""
		f.Message = msg
	}
}

const authDonePage = `<!doctype html>
<html lang="ru">
<head><meta charset="utf-8"><title>Авторизация завершена</title></head>
<body style="margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#06171C;color:#E6EFF1;font:16px/1.5 system-ui,sans-serif">
<main style="text-align:center;padding:24px">
<h1 style="font-size:20px;margin:0 0 8px">Авторизация завершена</h1>
<p style="margin:0">Вернитесь в панель — вкладку можно закрыть.</p>
</main>
</body>
</html>
`
