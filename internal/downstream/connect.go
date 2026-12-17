package downstream

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/sandbox"
)

// Connector opens sessions to downstream servers. OAuth is optional: without a
// token store the connector behaves as before and never touches the browser.
type Connector struct {
	Version string
	OAuth   *config.OAuth // set-wide defaults, nil when the set has none
	Store   *oauth.Store  // nil when tokens cannot be persisted
	Log     *slog.Logger

	// Env задаёт окружение stdio-процесса. nil — всё окружение вызывающего:
	// так идёт вход по OAuth из CLI и панели. Наборы передают downstream.EnvFor —
	// whitelist плюс envAllow сервера, чтобы чужие процессы не увидели секреты.
	Env func(*config.Server) []string

	// OnSandboxFallback — песочница запрошена, но не применена: набор
	// помечает сервер в list_servers, иначе деградация невидима.
	OnSandboxFallback func(*config.Server, string)

	// OnSandboxApplied — изоляция применилась: прошлая пометка «без изоляции»
	// снимается, иначе после восстановления bwrap сервер остаётся помеченным.
	OnSandboxApplied func(*config.Server)

	// Browser показывает URL авторизации. nil — открыть браузер по умолчанию;
	// консольная команда подставляет печать ссылки, чтобы не звать xdg-open.
	Browser func(string) error

	// Authorize уводит вход из процесса: панель отдаёт ссылку в свой браузер
	// и принимает код своим HTTP-сервером. nil — Browser плюс loopback.
	Authorize func(context.Context, string) (*oauth.Result, error)

	// SingleAuthorization — один поток входа на сервер за жизнь Connector.
	SingleAuthorization bool

	// OnToolsChanged вызывается, когда сервер прислал
	// notifications/tools/list_changed. Набор по ней сбрасывает кэш
	// tools/list, и новый инструмент виден без refresh: true. SDK подписывается
	// на уведомление только если сервер объявил tools.listChanged —
	// в InitializeResult на старом протоколе, в DiscoverResult на 2026-07-28
	// (go-sdk v1.9.0, client.go:336-358).
	OnToolsChanged func(*config.Server)

	// ServerLogs принимает stderr процессов серверов и переживает старт: без
	// него вывод ребёнка жил только в хвосте ошибки подключения, и панель
	// показывала для сервера пустой лог. nil — не писать.
	ServerLogs *ServerLogs

	// raw — последний tools/list каждого сервера без потери точности: SDK
	// декодирует inputSchema в map[string]any, и число больше 2^53 теряет
	// цифры (см. rawToolSchemas).
	raw rawToolSchemas

	// oauth — снимок set-wide OAuth-блока, обновляемый Reload'ом без гонки с
	// dial: новый dial берёт актуальный конфиг, уже открытые сессии живут со
	// своим.
	oauth atomic.Pointer[oauthOverride]
}

type oauthOverride struct{ cfg *config.OAuth }

// SetOAuth replaces the set-wide OAuth defaults for subsequent dials. Safe for
// concurrent use with Connect/oauthBlock.
func (c *Connector) SetOAuth(cfg *config.OAuth) { c.oauth.Store(&oauthOverride{cfg: cfg}) }

func (c *Connector) Connect(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
	base, tail, err := c.transport(ctx, srv)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", srv.Name, err)
	}
	version := c.Version
	if version == "" {
		version = "dev"
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: version}, ClientOptions(srv, c.OnToolsChanged))
	// Без регистрации CallCustomMethod отвергает skills/list и skills/get, и
	// скиллы сервера становятся недоступны — регистрируем до подключения.
	if err := RegisterSkillsClient(client); err != nil {
		return nil, fmt.Errorf("%s: %w", srv.Name, err)
	}
	// stdio: единственный транспорт, где можно обернуть соединение и увидеть
	// tools/list байт в байт. HTTP ловит их round-tripper'ом (ниже): обёртка
	// соединения спрятала бы от SDK его собственный интерфейс и остановила
	// legacy SSE-поток уведомлений.
	tr := base
	if srv.Transport == config.TransportStdio {
		tr = &rawToolTransport{Transport: base, server: srv.Name, raw: &c.raw}
	}
	session, err := client.Connect(ctx, tr, connectOptions(srv))
	if err != nil {
		// Без хвоста stderr причина отказа теряется: Go отправляет stderr
		// ребёнка в /dev/null, и «bwrap: execvp …: No such file» приходит как EOF.
		// Секреты из env/headers маскируются: сервер может напечатать ключ.
		if tail != nil {
			if msg := config.ScrubSecrets(tail.String(), srv.Secrets()); msg != "" {
				return nil, fmt.Errorf("%s: %w (stderr: %s)", srv.Name, err, msg)
			}
		}
		return nil, fmt.Errorf("%s: %w", srv.Name, err)
	}
	// Рукопожатие прошло — это живая сессия. Отметка нужна потому, что контекст
	// подключения к моменту закрытия уже мёртв: менеджер отменяет его сразу
	// после dial, а дедлайн 30 с истекает у любой долгой сессии.
	if gt, ok := base.(*groupTransport); ok {
		gt.settle()
	}
	return session, nil
}

// legacyProtocol — последняя ревизия до stateless server/discover (SEP-2575).
const legacyProtocol = "2025-11-25"

// KeepAliveInterval — интервал keepalive-пинга к stdio-апстриму. Ping удалён
// в 2026-07-28 (SEP-2575), поэтому опция включается только на stdio, который
// мы держим на 2025-11-25 (connectOptions). 30 с — рабочая гипотеза, поля в
// конфиге нет; var, чтобы тест мог поставить миллисекунды.
var KeepAliveInterval = 30 * time.Second

// KeepAliveFailureThreshold — сколько подряд неудачных пингов терпим до
// закрытия сессии: одна заминка не должна рвать живой stdio-сервер.
var KeepAliveFailureThreshold = 2

// connectOptions держит stdio на initialize: сервер на mcp SDK ≤ 1.9 не знает
// server/discover, не отвечает на него и падает в приёмном цикле (pydantic
// ValidationError), а initialize понимают все — потерь нет, подписка на
// tools/list_changed объявляется и в нём.
func connectOptions(srv *config.Server) *mcp.ClientSessionOptions {
	if srv.Transport != config.TransportStdio {
		return nil
	}
	return &mcp.ClientSessionOptions{ProtocolVersion: legacyProtocol}
}

// ClientOptions — опции клиента к серверу. Capabilities всегда задан пустым:
// при nil SDK подставляет клиентские roots с listChanged:true, а набор их не
// отдаёт. srv и onToolsChanged могут быть nil (health, prompt, warm): тогда
// подписка на tools/list_changed не нужна. Обработчик выполняется в цикле
// чтения SDK, поэтому должен быть дешёвым — сбросить кэш.
func ClientOptions(srv *config.Server, onToolsChanged func(*config.Server)) *mcp.ClientOptions {
	opts := &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}}
	// Keepalive только для stdio: это единственная наша legacy-сессия, где
	// ping ещё существует. HTTP-апстримы идут на 2026-07-28 — опция там
	// бессмысленна (client.go:412 всё равно стартует тикер, а Ping сразу
	// отвечает method-not-found).
	if srv != nil && srv.Transport == config.TransportStdio {
		opts.KeepAlive = KeepAliveInterval
		opts.KeepAliveFailureThreshold = KeepAliveFailureThreshold
	}
	if srv != nil && onToolsChanged != nil {
		opts.ToolListChangedHandler = func(context.Context, *mcp.ToolListChangedRequest) {
			onToolsChanged(srv)
		}
	}
	return opts
}

// oauthBlock merges the set-wide block under the server's own.
func (c *Connector) oauthBlock(srv *config.Server) *config.OAuth {
	base := c.OAuth
	if ov := c.oauth.Load(); ov != nil {
		base = ov.cfg
	}
	cfg := &config.Config{OAuth: base}
	return cfg.OAuthFor(srv)
}

func (c *Connector) transport(ctx context.Context, srv *config.Server) (mcp.Transport, *stderrTail, error) {
	switch srv.Transport {
	case config.TransportStdio:
		if len(srv.Command) == 0 {
			return nil, nil, fmt.Errorf("command пуст — укажите команду запуска")
		}
		// Песочница — префикс argv, транспорт не меняется. Ошибка здесь значит
		// fail-closed: сервер не стартует, а не стартует «как раньше».
		res, err := sandbox.Wrap(srv, srv.Command)
		if err != nil {
			// deny-отказ тоже должен попадать в маркер изоляции: иначе list_servers обещает bwrap неработающему серверу.
			if c.OnSandboxFallback != nil {
				// Префикс «sandbox unavailable» уже ставит менеджер («без изоляции: …»).
				c.OnSandboxFallback(srv, strings.TrimPrefix(err.Error(), "sandbox unavailable: "))
			}
			return nil, nil, err
		}
		if res.Reason != "" {
			// Песочница запрошена, но не применена (onUnavailable warn|allow):
			// об этом должен знать лог набора и health, а не только пакет.
			if c.Log != nil {
				c.Log.Warn("сервер стартует без изоляции", "server", safelog.Value(srv.Name), "причина", safelog.Value(res.Reason))
			}
			if c.OnSandboxFallback != nil {
				c.OnSandboxFallback(srv, res.Reason)
			}
		}
		if res.Applied && c.OnSandboxApplied != nil {
			c.OnSandboxApplied(srv)
		}
		// Прямой ребёнок набора — сторож (child-guard), а не сервер: убитый
		// SIGKILL набор не успевает погасить группу, обработчика у него нет.
		// Сторож переживает набор (pipe-watchdog, на Linux ещё и Pdeathsig) и
		// добивает внуков. На Windows kill(-pgid) нереализуем: сервер идёт
		// напрямую, а дерево гасит Job Object (см. procgroup_windows.go).
		//
		// Бинарник мог быть заменён переименованием при живом наборе: тогда
		// /proc/self/exe кончается на « (deleted)» и запустить сторожа нельзя.
		// Сервер важнее сторожа — стартуем без него и говорим об этом в лог.
		exe := ""
		if runtime.GOOS != "windows" {
			var err error
			exe, err = os.Executable()
			if err != nil || !fileExists(exe) {
				if c.Log != nil {
					errText := "файл не найден"
					if err != nil {
						errText = err.Error()
					}
					c.Log.Warn("child-guard недоступен: сервер стартует без сторожа",
						"server", safelog.Value(srv.Name), "путь", safelog.Value(exe), "ошибка", safelog.Value(errText))
				}
				exe = ""
			}
		}
		argv := guardArgv(res.Argv, exe)
		// Значения ctx нужны, отмена — нет: сервер живёт дольше запроса.
		cmd := exec.CommandContext(context.WithoutCancel(ctx), argv[0], argv[1:]...)
		cmd.Dir = srv.Cwd
		// Своя группа: иначе гасится только прямой ребёнок, а внуки сервера
		// остаются в системе (см. groupTransport).
		cmd.SysProcAttr = childAttr()
		tail := &stderrTail{}
		// Хвост в памяти нужен ошибке старта, файл — панели: вывод ребёнка
		// идёт в оба. stdout занят протоколом, поэтому логируется только stderr.
		var sink io.Writer = tail
		if w := c.ServerLogs.Writer(srv); w != nil {
			sink = io.MultiWriter(tail, w)
		}
		cmd.Stderr = stderrSink{sink}
		// A set runs with an env already narrowed by the manager; the server's
		// own env wins over it.
		base := os.Environ()
		if c.Env != nil {
			base = c.Env(srv)
		}
		cmd.Env = append(withoutReserved(base), flatten(srv.Env)...)
		tr := &groupTransport{CommandTransport: mcp.CommandTransport{Command: cmd}}
		if exe != "" {
			r, w, err := newWatchdogPipe()
			if err != nil {
				return nil, nil, err
			}
			// Первый ExtraFiles — fd 3; сторож читает его по MCPRIG_WATCHDOG_FD.
			cmd.ExtraFiles = []*os.File{r}
			cmd.Env = append(cmd.Env, watchdogEnv+"=3")
			tr.watchdogR, tr.watchdogW = r, w
		}
		return tr, tail, nil
	case config.TransportHTTP:
		if srv.URL == "" {
			return nil, nil, fmt.Errorf("url пуст — укажите адрес сервера")
		}
		tr := &mcp.StreamableClientTransport{
			Endpoint: srv.URL,
			HTTPClient: &http.Client{
				Transport: &rawToolRoundTripper{
					base:   limitHTTPBody(withHeaders(http.DefaultTransport, srv.Headers), MaxHTTPBodyBytes),
					server: srv.Name,
					raw:    &c.raw,
				},
				CheckRedirect: SameHostRedirect,
			},
		}
		handler, err := c.oauthHandler(ctx, srv)
		if err != nil {
			return nil, nil, err
		}
		// A typed-nil handler would put a non-nil OAuthHandler interface into the
		// transport, and the SDK would call TokenSource on a nil receiver.
		if handler != nil {
			tr.OAuthHandler = handler
		}
		return tr, nil, nil
	default:
		return nil, nil, fmt.Errorf("неизвестный transport %q: допустимо stdio или http", srv.Transport)
	}
}

// stderrTail держит последние байты stderr ребёнка: причина отказа старта
// (bwrap без бинаря, npx без пакета) приходит туда, а не в ответ протокола.
type stderrTail struct {
	mu  sync.Mutex
	buf []byte
}

const stderrLimit = 4096

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if n := len(t.buf) - stderrLimit; n > 0 {
		t.buf = append(t.buf[:0], t.buf[n:]...)
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// stderrSink глотает ошибки записи: сбой диска лога не должен рвать drain
// stderr и валить Wait ребёнка.
type stderrSink struct{ io.Writer }

func (s stderrSink) Write(p []byte) (int, error) {
	_, _ = s.Writer.Write(p)
	return len(p), nil
}

// oauthHandler builds the client-side flow for one server. It binds nothing:
// the loopback listener starts only when the server actually asks for a token.
func (c *Connector) oauthHandler(ctx context.Context, srv *config.Server) (*oauth.Handler, error) {
	block := c.oauthBlock(srv)
	if block.Disabled || c.Store == nil {
		return nil, nil
	}
	h, err := oauth.NewHandler(ctx, oauth.Options{
		ServerName:    srv.Name,
		ServerURL:     srv.URL,
		RedirectURL:   block.RedirectURL,
		ClientID:      block.ClientID,
		ClientSecret:  block.ClientSecret,
		Scopes:        block.Scopes,
		Store:         c.Store,
		Log:           c.Log,
		Browser:       c.Browser,
		Authorize:     c.Authorize,
		SingleAttempt: c.SingleAuthorization,
	})
	if err != nil {
		return nil, fmt.Errorf("oauth: %w", err)
	}
	return h, nil
}

// SameHostRedirect: заголовки сервера (в том числе Authorization) уходят на
// хост сервера, поэтому кросс-хостовый редирект унёс бы их чужому хосту, а
// редирект https→http раскрыл бы их в открытом канале. Сравнение — Host
// целиком, с портом: другой порт того же хоста тоже отклоняется, как и у
// служебного /stats.
func SameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("слишком много редиректов — проверьте url сервера")
	}
	if len(via) > 0 {
		if req.URL.Host != via[0].URL.Host {
			return fmt.Errorf("редирект на другой хост отклонён: %s", req.URL.Host)
		}
		if (via[0].URL.Scheme == "https" || via[len(via)-1].URL.Scheme == "https") && req.URL.Scheme != "https" {
			return fmt.Errorf("редирект с https на %s отклонён: понижение схемы", req.URL.Scheme)
		}
	}
	return nil
}

func flatten(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		if reservedName(k) {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

// withoutReserved убирает служебные переменные менеджера из готового env:
// c.Env может не сузить окружение, а вниз эти имена не уходят никогда.
func withoutReserved(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if name, _, ok := strings.Cut(kv, "="); ok && reservedName(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func withHeaders(base http.RoundTripper, headers map[string]string) http.RoundTripper {
	if len(headers) == 0 {
		return base
	}
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		// На редиректе (r.Response != nil) секреты не повторяем: даже на том же
		// хосте они не должны уезжать на другой путь. Исходный Header не мутируем,
		// иначе http.Client скопирует добавленное в запрос редиректа сам.
		if r.Response != nil {
			return base.RoundTrip(r)
		}
		clone := r.Clone(r.Context())
		for k, v := range headers {
			clone.Header.Set(k, v)
		}
		return base.RoundTrip(clone)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// guardArgv ставит перед сервером сторожа; без пути к бинарнику — сам сервер.
// --ppid называет родителя: в контейнере набор сам PID 1, и один ppid==1
// не отличает живого родителя от умершего.
func guardArgv(server []string, exe string) []string {
	argv := make([]string, 0, len(server)+5)
	if exe != "" {
		argv = append(argv, exe, "child-guard", "--ppid", strconv.Itoa(os.Getpid()), "--")
	}
	return append(argv, server...)
}

// fileExists — проверка, что путь ещё существует: у заменённого бинарника
// /proc/self/exe кончается на « (deleted)», и exec по нему падает.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
