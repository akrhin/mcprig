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

// authFlow — состояние входа одного сервера одного набора.
type authFlow struct {
	State   string `json:"state"` // idle | pending | ok | error
	URL     string `json:"url,omitempty"`
	Message string `json:"message,omitempty"`
}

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
	srv, err := m.authorizeTarget(setID, name)
	if err != nil {
		return err
	}
	if cur := m.flowView(authKey(setID, name)); cur.State == "pending" {
		writeJSON(req.w, http.StatusAccepted, cur)
		return nil
	}
	redirect, err := m.callbackURL()
	if err != nil {
		return err
	}
	key := authKey(setID, name)
	m.setFlow(key, authFlow{State: "pending"})
	// Ответ фиксирован до запуска горутины: иначе мгновенная ошибка подключения
	// кладёт в тело 202 состояние error, и ответ зависит от гонки с ней.
	writeJSON(req.w, http.StatusAccepted, authFlow{State: "pending"})
	go m.authorize(setID, srv, redirect)
	return nil
}

// apiAuthorizeStatus отдаёт состояние входа для опроса из панели: GET менять
// состояние не может, поэтому запуск и чтение разведены по разным маршрутам.
// Условия те же, что у запуска: без них статус «idle» обещает живой вход в
// набор, которого нет, и диалог панели крутится вечно.
func (m *Manager) apiAuthorizeStatus(req *request) error {
	setID, name := req.args[0], req.args[1]
	if _, err := m.authorizeTarget(setID, name); err != nil {
		return err
	}
	writeJSON(req.w, http.StatusOK, m.flowView(authKey(setID, name)))
	return nil
}

// authorizeTarget — общие условия входа: набор и сервер существуют, сервер
// входит в набор и он удалённый.
func (m *Manager) authorizeTarget(setID, name string) (*config.Server, error) {
	set := m.store.Set(setID)
	if set == nil {
		return nil, notFound("набор " + setID + " не найден")
	}
	srv := m.store.Server(name)
	if srv == nil {
		return nil, notFound("сервер " + name + " не найден")
	}
	if !slices.Contains(set.Servers, name) {
		return nil, badRequest("сервер " + name + " не входит в набор " + setID)
	}
	if srv.URL == "" {
		return nil, badRequest("OAuth поддерживается только у удалённого сервера (transport: http)")
	}
	return srv, nil
}

// authorizeConnect — соединение OAuth-проверки; дырка для тестов, в бою
// вызывает Connector.Connect как есть.
var authorizeConnect = func(ctx context.Context, conn *downstream.Connector, srv *config.Server) (*mcp.ClientSession, error) {
	return conn.Connect(ctx, srv)
}

// authorize повторяет подключение сервера тем же соединителем, что и набор:
// без токена он упрётся в 401 и попросит ссылку, ссылку получит панель.
func (m *Manager) authorize(setID string, srv *config.Server, redirect string) {
	key := authKey(setID, srv.Name)
	expanded := expandServer(srv, m.sec)
	if expanded.ConfigError != "" {
		m.finishFlow(key, errors.New(expanded.ConfigError))
		return
	}
	srv = expanded
	ctx, cancel := context.WithTimeout(m.ctx, authFlowTimeout)
	defer cancel()

	dir, jerr := safepath.Join(m.opts.DataDir, "sets", setID)
	if jerr != nil {
		m.finishFlow(key, jerr)
		return
	}
	store, err := oauth.OpenStore(dir)
	if err != nil {
		m.finishFlow(key, err)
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
			return m.waitAuthorization(ctx, key, authURL)
		},
	}
	session, err := authorizeConnect(ctx, conn, &target)
	if err == nil {
		if cerr := session.Close(); cerr != nil {
			m.log.Warn("закрытие сессии OAuth-проверки не удалось", "server", safelog.Value(srv.Name), "err", safelog.Value(cerr.Error()))
		}
	}
	if err != nil {
		m.finishFlow(key, err)
		return
	}

	msg := "сервер подключился без OAuth — токен не понадобился"
	if _, ok := store.Load(oauth.Key(srv.Name, srv.URL)); ok {
		msg = "токен сохранён"
	}
	// Набор читает токен при старте: без перезапуска сервер останется 401.
	if set := m.store.Set(setID); set != nil {
		if _, rerr := m.RestartSet(context.Background(), set); rerr != nil {
			msg += "; перезапуск набора не удался: " + rerr.Error()
		}
	}
	m.finishFlowMessage(key, msg)
}

// waitAuthorization отдаёт URL панели и ждёт код из её HTTP-приёмника.
func (m *Manager) waitAuthorization(ctx context.Context, key, authURL string) (*oauth.Result, error) {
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
		f.URL = authURL
	} else {
		m.authFlows[key] = &authFlow{State: "pending", URL: authURL}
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

// CallbackURL — адрес приёма кода без учёта собственного TLS панели (doctor
// знает только PUBLIC_URL). Заданный publicUrl — единственный источник (префикс
// пути сохраняется: https://host/prefix → https://host/prefix/oauth/callback).
// Без него берётся хост и порт панели, по которым её и открыли.
func CallbackURL(publicURL, host string, port int) (string, error) {
	return CallbackURLFor(publicURL, host, port, false)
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

func (m *Manager) setFlow(key string, f authFlow) {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if m.authFlows == nil {
		m.authFlows = map[string]*authFlow{}
	}
	m.authFlows[key] = &f
}

func (m *Manager) finishFlow(key string, err error) {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if f, ok := m.authFlows[key]; ok {
		f.State = "error"
		f.URL = ""
		f.Message = err.Error()
	}
}

func (m *Manager) finishFlowMessage(key, msg string) {
	m.authMu.Lock()
	defer m.authMu.Unlock()
	if f, ok := m.authFlows[key]; ok {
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
