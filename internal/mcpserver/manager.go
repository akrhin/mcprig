// Package mcpserver aggregates a set's downstream servers into one MCP server
// exposing lazy-mcp's meta-tools. Sessions are opened on first use and
// shared by every later call.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/stats"
)

var (
	errClosed    = errors.New("менеджер остановлен — перезапустите mcprig")
	errRetired   = errors.New("сервер изменён перезагрузкой конфига — вызов не выполнен, повторите")
	errNoTargets = errors.New("нужен параметр server или servers")
	// errProbeSkipped — проба вообще не началась (не дождалась слота): исход
	// неизвестен, это не отказ сервера.
	errProbeSkipped = errors.New("проверка не началась: не дождалась свободного слота")
)

// Manager owns the downstream sessions of one set.
type Manager struct {
	// mu guards cfg, entries and limits: Reload swaps them whole and every
	// reader takes a snapshot. Ни один сетевой вызов под этим замком не идёт.
	mu sync.RWMutex
	// generation растёт на каждой попытке перечитать конфиг, включая
	// отвергнутую: прежний конфиг остаётся, но попытка видна супервизору.
	generation int

	cfg     *config.Config
	version string
	dial    dialer
	// inputSchemas отдаёт схемы инструментов сервера байт в байт из
	// tools/list: SDK декодирует их в map[string]any и теряет цифры числа
	// больше 2^53, а панель маскирует секреты по литералу.
	inputSchemas func(string) map[string]json.RawMessage
	entries      []*entry
	// oauthStore — общее с коннектором хранилище OAuth-токенов: записи читают
	// его при каждом скрабе, поэтому refresh токена маскируется сразу.
	oauthStore *oauth.Store
	// connector — коннектор набора: Reload обновляет его OAuth-блок, чтобы
	// новые подключения шли по next-конфигу, а не по прежнему.
	connector *downstream.Connector

	ctx    context.Context
	cancel context.CancelFunc

	// closed marks a stopped manager: a reload that lands after Close is
	// refused whole, so it neither swaps entries under Close nor retires them
	// twice.
	closed bool
	// closing tracks the deferred closes of dropped entries: Reload adds under
	// mu before publishing the new entries, so Close's Wait cannot race Add.
	closing sync.WaitGroup
	// retired lists dropped entries whose calls still run: Close closes their
	// sessions instead of waiting for the calls to end on their own.
	retired []*entry

	// slots bounds simultaneous calls to one downstream inside invoke_many: a
	// per-request limiter let two parallel fan-outs send twice the limit.
	slots *serverSlots

	// limits is the set's call rate limiter; nil when the set has no rateLimit.
	limits *rateLimits

	// Stats, when set, counts every downstream invocation per client and
	// tool. The panel reads the recorder; the proxy works without it.
	Stats *stats.Recorder

	// searchVecs caches the catalog's document embeddings between searches;
	// search.go owns it.
	searchVecs embCache
	// rerankGate — пауза решающей модели после отказа, как у плотного слоя;
	// search.go owns it. Без неё мёртвый эндпоинт стоит 8–16 с на каждый поиск.
	rerankMu   sync.Mutex
	rerankGate retryGate

	// LockPath names the set's approved-descriptor record. Empty disables the
	// quarantine: a manager without a data dir has nowhere to keep approvals.
	LockPath string
	// SetDir — каталог набора (<dataDir>/sets/<id>): под ним живёт data-dir
	// скиллов. Пусто — только встроенные.
	SetDir string
	// skillsMu закрывает снимок скиллов и сервер, на котором живут их
	// ресурсы: Reload подменяет снимок и синхронизирует регистрации, а
	// обработчики читают снимок под RLock.
	skillsMu     sync.RWMutex
	skillEntries []skillEntry
	skillServer  *mcp.Server
	// skillDownstreamSig — отпечаток видимого downstream-каталога на момент
	// последнего addSkills/reloadSkills: ручное list_changed уходит только при
	// его смене. Под skillsMu.
	skillDownstreamSig string
	// lockMu сериализует чтение-правку-запись записи карантина: два
	// одновременных list_commands иначе теряли бы запись друг друга.
	lockMu sync.Mutex
	// lockErr — ошибка последней записи tools.lock.json. Пока она есть,
	// карантин не может ручаться за одобрения, и вызовы отклоняются; успешный
	// обход каталога её снимает.
	lockErr error
	// lockCache — последнее чтение tools.lock.json (quarantine.go), под lockMu.
	lockCache lockCache

	// refreshMu и refreshAt — тормоз refresh:true. Ключ — (клиент, сервер):
	// частый сброс кэша гонял бы апстрим без пользы, а сосед не должен
	// платить за чужой refresh.
	refreshMu sync.Mutex
	refreshAt map[string]time.Time
	// refreshSweeps считает записи refreshAt: уборка идёт каждые
	// refreshSweepEvery, чтобы карта не росла всю жизнь процесса.
	refreshSweeps int

	// ToolOutURL, when set, names a truncated answer by its /tool-out URL
	// instead of a path: the caller reached this process over HTTP with a key
	// and fetches the file under the same guard as /mcp. stdio leaves it false.
	// Пишут перезагрузка (main) и тесты, читают обработчики вызовов — атомарно.
	ToolOutURL atomic.Bool
	// ToolOutBase — внешний адрес этого набора (scheme://host[:port]) для маркера
	// усечённого ответа: клиент не знает порт набора из панели, и
	// относительный /tool-out/ он разрешил бы от своего origin. Пусто — маркер
	// остаётся относительным (прежние конфиги и stdio).
	ToolOutBase string
	// SetID — id набора в пути маркера /tool-out/<set>/<dump>: прокси на общем
	// origin (MCPRIG_PUBLIC_URL без порта) разводит наборы по пути, а не по
	// хосту. Пусто или не по шаблону — прежний путь /tool-out/<dump>: ручному
	// serve нечего называть.
	SetID string

	// StatusFile — куда писать свой статус (прогрев, векторы, простой).
	// Пусто — некуда: набор без каталога данных работает как раньше.
	StatusFile string
	// PrewarmOnContact включает прогрев по первому запросу клиента. Ставит
	// main у набора, который действительно кого-то обслуживает: вызов
	// noteContact в обход флага остаётся делом тестов.
	PrewarmOnContact bool

	// logger — журнал набора; пусто — slog.Default(). Задаётся из conn.Log.
	logger *slog.Logger

	// warmMu закрывает отчёт о прогреве и состояние плотного слоя: их пишут
	// несколько горутин, читают файл статуса и репер (warm.go).
	warmMu   sync.Mutex
	warm     PrewarmStatus
	warmAt   time.Time
	warmRun  bool
	warmWant string
	vectors  string
	// statusMu сериализует запись файла статуса: прогревающие горутины пишут
	// его разом, а tmp-файл у них один.
	statusMu sync.Mutex
}

// log — журнал набора: свой или общий. Нет отдельного — slog.Default(), как у
// остальных пакетов.
func (m *Manager) log() *slog.Logger {
	if m.logger != nil {
		return m.logger
	}
	return slog.Default()
}

// New builds a manager. Nothing is connected until a tool needs a server.
// A connector carries the version and, when present, OAuth settings.
func New(cfg *config.Config, version string, conn *downstream.Connector) *Manager {
	if conn == nil {
		// Env: без whitelist ребёнок получил бы всё окружение вызывающего,
		// включая секреты хоста.
		conn = &downstream.Connector{Version: version, Env: downstream.EnvFor}
	}
	if conn.Version == "" {
		conn.Version = version
	}
	m := &Manager{
		cfg:        cfg,
		version:    version,
		slots:      newServerSlots(maxPerServer),
		limits:     newRateLimits(cfg.RateLimit),
		logger:     conn.Log,
		vectors:    "off",
		oauthStore: conn.Store,
		connector:  conn,
		dial: func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
			return conn.Connect(ctx, srv)
		},
		inputSchemas: conn.InputSchemas,
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	for _, srv := range cfg.Servers {
		m.entries = append(m.entries, m.newEntry(srv, cfg))
	}
	// A downstream that gains or drops tools at runtime says so with
	// notifications/tools/list_changed. Dropping the cached list here makes the
	// next list_commands see the change without refresh: true. A caller-supplied
	// hook wins.
	if conn.OnSandboxApplied == nil {
		conn.OnSandboxApplied = func(srv *config.Server) {
			if e := m.find(srv.Name); e != nil {
				e.sandboxMu.Lock()
				e.sandboxNote = ""
				e.sandboxMu.Unlock()
			}
		}
	}
	if conn.OnSandboxFallback == nil {
		conn.OnSandboxFallback = func(srv *config.Server, reason string) {
			if e := m.find(srv.Name); e != nil {
				e.sandboxMu.Lock()
				e.sandboxNote = reason
				e.sandboxMu.Unlock()
			}
		}
	}
	if conn.OnToolsChanged == nil {
		conn.OnToolsChanged = func(srv *config.Server) {
			if e := m.find(srv.Name); e != nil {
				m.storeTools(e, nil)
			}
		}
	}
	// На старте ничего не греется: сервер поднимается на первом вызове, а
	// остальные — по первому контакту клиента (noteContact).
	return m
}

// Close cancels in-flight connects and shuts every open downstream session.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	retired := m.retired
	m.retired = nil
	m.mu.Unlock()
	entries := m.allEntries()
	// Отброшенные записи с начатыми вызовами закрываются здесь же: остановка
	// набора гасит и их сессии, иначе Close ждал бы чужой вызов до его
	// собственного дедлайна.
	all := make([]*entry, 0, len(entries)+len(retired))
	all = append(all, entries...)
	all = append(all, retired...)
	// Mark the conns closed before cancelling the context: a caller released by
	// the cancel must hear "менеджер закрыт", not "context canceled".
	for _, e := range all {
		e.conn.markClosed()
	}
	m.cancel()
	// Параллельно: живая сессия ждёт closeGrace, и последовательный обход
	// растянул бы shutdown набора до N×3 с — дольше SIGKILL-бюджета панели
	// (3 с на Close, 5 с на Stop/Restart). Так же гасит наборы rt.Close.
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, e := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.conn.close(); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// Отложенное закрытие отброшенной записи запускает последний вызов
	// (entry.end). Без ожидания тест кончается раньше, чем сессия закрылась,
	// и горутина утекает.
	m.closing.Wait()
	// Хвосты серверов — открытые файлы вывода: на Windows незакрытый хэндл
	// мешает удалить каталог набора, поэтому закрываем их вместе с сессиями.
	if m.connector != nil && m.connector.ServerLogs != nil {
		errs = append(errs, m.connector.ServerLogs.Close())
	}
	return errors.Join(errs...)
}

// ReloadResult reports what one attempt to re-read the config applied, and what
// it could not. It is the whole answer the supervisor gets: the set's process
// writes it to reload.status, there is no HTTP route for it.
type ReloadResult struct {
	// Generation counts attempts, starting at 1, including a rejected config:
	// the supervisor sees that its SIGHUP landed even when nothing was applied.
	Generation int
	// Applied names what the live process now uses: "added:<server>" (lazy — no
	// connection until a call, unless the set warms catalogs on contact),
	// "removed:<server>", "reset:<server>" (session
	// closed: a field that decides the process or address changed),
	// "updated:<server>" (applied in place, session kept), and the set-wide
	// "rateLimit", "permissions", "profiles", "requestTimeout".
	Applied []string
	// RestartNeeded names the transport fields this process cannot adopt: the
	// listener was built at startup, so only a restart applies them. Besides
	// the listener fields ("host", "port", "path", "type", "allowedHosts",
	// "toolOutBase", "setId") it names the tool-out limits ("toolOutTtl",
	// "toolOutMax") that toolout reads once at startup.
	RestartNeeded []string
	// Err is the load error. Applied stays empty and the previous config is
	// still in force: fail-closed, the process keeps serving.
	Err string
}

// Reload applies a freshly loaded config to the running process: new servers
// join lazily, removed ones lose their session and tool cache, a server whose
// process or address changed gets a new session on its next call. The previous
// config stays in force only when the caller could not load one at all.
func (m *Manager) Reload(next *config.Config) ReloadResult {
	_, span := otel.Tracer(tracerName).Start(m.ctx, reloadSpan)
	defer span.End()
	res := ReloadResult{Applied: []string{}, RestartNeeded: []string{}}
	var drop []*entry
	var warmNames []string

	m.mu.Lock()
	if m.closed {
		// Перезагрузка после Close ничего не применяет: иначе она подменила бы
		// entries у уже снятого снимка, и отброшенные записи не закрылись бы.
		generation := m.generation
		m.mu.Unlock()
		res.Generation = generation
		res.Err = errClosed.Error()
		return res
	}
	m.generation++
	res.Generation = m.generation
	old := m.cfg
	// Лимит меняется только правкой rateLimit: иначе перезагрузка обнуляла бы
	// счётчики, и клиент обходил бы лимит, дёргая reload.
	limits := m.limits
	if !reflect.DeepEqual(old.RateLimit, next.RateLimit) {
		limits = newRateLimits(next.RateLimit)
	}
	fresh := make([]*entry, 0, len(next.Servers))
	// Removals first, in the old order: a deterministic status file matters more
	// than saving a map.
	for _, e := range m.entries {
		if name := e.server().Name; !hasServer(next.Servers, name) {
			drop = append(drop, e)
			res.Applied = append(res.Applied, "removed:"+name)
		}
	}
	for _, srv := range next.Servers {
		name := srv.Name
		e := findEntry(m.entries, name)
		switch {
		case e == nil:
			fresh = append(fresh, m.newEntry(srv, next))
			res.Applied = append(res.Applied, "added:"+name)
			warmNames = append(warmNames, name)
		case launchChanged(e.server(), srv):
			// Правка сервера закрывает сессию для новых вызовов; вызовы в
			// полёте не дренируются. Повтор покрывает только dial/write
			// (post-G2): обрыв в середине вызова доходит до клиента ошибкой,
			// а не повторяется на новой сессии.
			drop = append(drop, e)
			fresh = append(fresh, m.newEntry(srv, next))
			res.Applied = append(res.Applied, "reset:"+name)
			warmNames = append(warmNames, name)
		case !reflect.DeepEqual(e.server(), srv):
			e.srv.Store(srv)
			e.setSecrets(m.oauthStore, next.OAuthFor(srv))
			fresh = append(fresh, e)
			res.Applied = append(res.Applied, "updated:"+name)
		default:
			// Общий oauth-блок набора мог измениться без правки самого сервера:
			// пересобираем снимок, чтобы привязка и clientSecret не устарели.
			if !reflect.DeepEqual(old.OAuthFor(e.server()), next.OAuthFor(srv)) {
				e.setSecrets(m.oauthStore, next.OAuthFor(srv))
			}
			fresh = append(fresh, e)
		}
	}
	m.entries = fresh
	m.limits = limits
	res.RestartNeeded = transportRestart(old, next)
	changes := setChanges(old, next)
	if len(res.RestartNeeded) > 0 {
		// Отвергнутые транспортом поля остаются прежними: иначе менеджер
		// докладывал бы конфиг, которого на проводе нет. Профили откатываются
		// вместе с ним, поэтому и в Applied их нет.
		next = keepLiveTransport(old, next)
		changes = slices.DeleteFunc(changes, func(name string) bool { return name == "profiles" })
	}
	res.Applied = append(res.Applied, changes...)
	m.cfg = next
	// Отброшенные записи ещё могут вести вызовы в полёте (и переподключиться
	// после обрыва уже с новым блоком коннектора): их история clientSecret
	// должна знать следующий общий OAuth до того, как коннектор его получит.
	for _, e := range drop {
		e.setSecrets(m.oauthStore, next.OAuthFor(e.server()))
	}
	if m.connector != nil {
		m.connector.SetOAuth(next.OAuth)
	}
	if len(drop) > 0 {
		// Отложенное закрытие учитывается под mu: Close не должен увидеть
		// WaitGroup после того, как начал ждать.
		m.retired = append(m.retired, drop...)
		m.closing.Add(len(drop))
	}
	m.mu.Unlock()

	// Снимок скиллов и синхронизация ресурсов — вне m.mu: чтение каталога
	// набора не должно задерживать запросы. Порядок снимков держит
	// skillsMu, а reload-ы приходят по одному от супервизора.
	m.reloadSkills(next.Skills)

	// Сессия отброшенной записи закрывается после её последнего начатого
	// вызова, а не на окне closeWait: начатый инструмент не обрывают — он идёт
	// до собственного дедлайна, и его исход пишется в журнал (entry.go,
	// detachCall). Пометка retired ставится первой: новые вызовы получают
	// errRetired, а подключение в полёте отменяется — инструмент ещё не
	// стартовал, отменять можно только это. Записи без вызовов в полёте
	// закрываются сразу. Закрытие отложенных идёт горутиной, которую ждёт
	// Manager.Close (m.closing), поэтому окна 5 с на пути reload нет.
	//
	// Триггер пересмотра: если начатый вызов без собственного дедлайна
	// (requestTimeout/timeoutSec не заданы) держит слот до конца инструмента,
	// а панель считает набор зависшим — тогда нужен предел на сам вызов, а не
	// обрыв сессии.
	for _, e := range drop {
		m.retireSession(e)
	}
	m.publishSchema()
	// A server added or reset by this reload has no cached catalog, so the
	// schema counter skips it until someone lists commands. Warm it in the
	// background: Reload runs on the supervisor/SIGHUP path and must not wait.
	// Same gate as the contact path (contactMiddleware + noteContact).
	if len(warmNames) > 0 && m.PrewarmOnContact && m.config().WantsPrewarm() {
		go m.warmReload(warmNames)
	}
	if span.IsRecording() {
		span.SetAttributes(
			attribute.Int("mcprig.reload.generation", res.Generation),
			attribute.StringSlice("mcprig.reload.applied", res.Applied),
		)
	}
	return res
}

// ReloadFailed records an attempt whose file did not even load. The running
// config is untouched; the generation still grows so the supervisor's answer
// names the try that failed.
func (m *Manager) ReloadFailed(err error) ReloadResult {
	m.mu.Lock()
	m.generation++
	generation := m.generation
	m.mu.Unlock()
	return ReloadResult{Generation: generation, Applied: []string{}, RestartNeeded: []string{}, Err: err.Error()}
}

func hasServer(servers []*config.Server, name string) bool {
	for _, srv := range servers {
		if srv.Name == name {
			return true
		}
	}
	return false
}

func findEntry(entries []*entry, name string) *entry {
	for _, e := range entries {
		if e.server().Name == name {
			return e
		}
	}
	return nil
}

// launchChanged reports whether a change decides the downstream process or the
// address it is reached at: such a server needs a fresh session, and its tool
// list may differ. Permissions, enabled, tags and description do not.
func launchChanged(a, b *config.Server) bool {
	return a.Transport != b.Transport || a.URL != b.URL || a.Cwd != b.Cwd ||
		!slices.Equal(a.Command, b.Command) ||
		!maps.Equal(a.Env, b.Env) || !slices.Equal(a.EnvAllow, b.EnvAllow) ||
		!maps.Equal(a.Headers, b.Headers) ||
		!reflect.DeepEqual(a.OAuth, b.OAuth) || !reflect.DeepEqual(a.Sandbox, b.Sandbox)
}

// transportRestart names the listener fields that a running process cannot
// adopt: bind address, port, path, protocol and the Host list are fixed at
// start. The marker identity travels with them: toolOutBase is read into the
// manager at startup, and setId builds the /tool-out/<set>/ route on the
// listener the same way. toolOutTtl and toolOutMax are also read once at
// startup (toolout.ApplyTransport / the HTTP listener's retention), so a
// changed value is reported instead of being accepted silently. Tokens,
// openness, clientNames and keyProfiles are absent on purpose: reloadOnce
// hands all of them to the live listener (SetAuth), and the manager resolves
// the profile per request — so a key rotation needs no restart.
func transportRestart(old, next *config.Config) []string {
	out := []string{}
	o, n := old.Transport, next.Transport
	switch {
	case o == nil && n == nil:
		return out
	case o == nil || n == nil:
		return append(out, "transport")
	}
	if o.Host != n.Host {
		out = append(out, "host")
	}
	if o.Port != n.Port {
		out = append(out, "port")
	}
	if o.Path != n.Path {
		out = append(out, "path")
	}
	if o.Type != n.Type {
		out = append(out, "type")
	}
	if !slices.Equal(o.AllowedHosts, n.AllowedHosts) {
		out = append(out, "allowedHosts")
	}
	if o.ToolOutBase != n.ToolOutBase {
		out = append(out, "toolOutBase")
	}
	if o.SetID != n.SetID {
		out = append(out, "setId")
	}
	if o.ToolOutTTL != n.ToolOutTTL {
		out = append(out, "toolOutTtl")
	}
	if o.ToolOutMax != n.ToolOutMax {
		out = append(out, "toolOutMax")
	}
	return out
}

// keepLiveTransport puts the listener's live transport back wholesale, so the
// manager's config names what is really in force. keyProfiles goes with it: the
// profile table is derived from the same keys as the token list, and a table
// from one generation under another is a mix — a key could get its peer's
// rules. A transport block that disappears from the file keeps the live one for
// the same reason.
func keepLiveTransport(old, next *config.Config) *config.Config {
	out := *next
	out.Transport = old.Transport
	// Таблица профилей идёт вместе с транспортом: отображение ключ→профиль
	// осталось прежним, и новая таблица под ним была бы смесью поколений —
	// ключ прежнего токена получил бы чужие правила.
	out.Profiles = old.Profiles
	return &out
}

// setChanges names the set-wide blocks a reload applied in place.
func setChanges(old, next *config.Config) []string {
	var out []string
	if !reflect.DeepEqual(old.RateLimit, next.RateLimit) {
		out = append(out, "rateLimit")
	}
	if !reflect.DeepEqual(old.Permissions, next.Permissions) {
		out = append(out, "permissions")
	}
	if !reflect.DeepEqual(old.Profiles, next.Profiles) {
		out = append(out, "profiles")
	}
	if old.RequestTimeout != next.RequestTimeout {
		out = append(out, "requestTimeout")
	}
	// healthMonitor — compatibility-only блок servers.json (его пишет
	// setconfig): прокси его не читает, поэтому применять и называть в
	// Applied нечего.
	if !reflect.DeepEqual(old.Prewarm, next.Prewarm) {
		out = append(out, "prewarm")
	}
	if !reflect.DeepEqual(old.Search, next.Search) {
		out = append(out, "search")
	}
	if !reflect.DeepEqual(old.Skills, next.Skills) {
		out = append(out, "skills")
	}
	if old.IdleTimeout != next.IdleTimeout {
		out = append(out, "idle_timeout")
	}
	return out
}

// contactMiddleware замечает первый запрос клиента, которому нужен каталог, и
// запускает прогрев: остальные middleware о запросе ничего не знают.
func (m *Manager) contactMiddleware(base func(mcp.MethodHandler) mcp.MethodHandler) func(mcp.MethodHandler) mcp.MethodHandler {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		inner := base(next)
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if m.PrewarmOnContact {
				// На сервере приходят CallToolParamsRaw, у клиента — CallToolParams:
				// имя инструмента есть в обоих.
				name := ""
				switch p := req.GetParams().(type) {
				case *mcp.CallToolParamsRaw:
					name = p.Name
				case *mcp.CallToolParams:
					name = p.Name
				}
				m.noteContact(method, name)
			}
			return inner(ctx, method, req)
		}
	}
}

// boolPtr returns a pointer for a boolean hint in mcp.ToolAnnotations.
func boolPtr(v bool) *bool { return &v }

// toolAnnotations describes a meta-tool. Read-only tools are idempotent and
// non-destructive; invoke_* may change downstream state. Every meta-tool can
// reach downstream servers, so the open-world hint is true.
func toolAnnotations(title string, readOnly bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    readOnly,
		DestructiveHint: boolPtr(!readOnly),
		IdempotentHint:  readOnly,
		OpenWorldHint:   boolPtr(true),
	}
}

func (m *Manager) Server() *mcp.Server {
	caps := skillsCapabilities()
	// The tool set is static: advertise tools without listChanged.
	caps.Tools = &mcp.ToolCapabilities{}
	// KeepAlive не задан намеренно: SDK стартует пинг на любой ServerSession
	// с KeepAlive>0 (server.go:1593), а stateless HTTP заводит временную сессию
	// на каждый POST (streamable.go:417,545) — тикер достался бы и им.
	// Переключателя по протоколу в SDK нет, а долгоживущий inbound stdio
	// (mgr.Server().Run в `mcprig stdio`) от HTTP-сессий тем же полем не
	// отделить, поэтому общий keepalive выключен.
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: m.version}, &mcp.ServerOptions{
		Capabilities: caps,
	})
	s.AddReceivingMiddleware(m.skillReadMiddleware)
	s.AddReceivingMiddleware(m.contactMiddleware(traceCalls))
	s.AddTool(&mcp.Tool{
		Name:        "list_servers",
		Title:       "List servers",
		Annotations: toolAnnotations("List servers", true),
		Description: "List the set's MCP servers with their capabilities, tags, health and hint. " +
			"Returns version and servers[] rows with name, description, type, enabled, health status (healthy, unknown, state, error), tags, hint, kind and chain, plus parent and depth in an expanded tree. " +
			"Use filter to match name, description or tags before any probe. " +
			"Pass server (a nested set or a path inside it, <set>/<server>) to expand its children into rows; probe (default true) checks each listed server's or child's health, and depth (1..2, default 1) sets how many nested levels to expand (without server, depth 2 appends the direct children of top-level sets). " +
			"Use a returned name or <set>/<server> path as the server argument of list_commands, describe_commands and invoke_command.",
		InputSchema: objectSchema(map[string]any{
			"filter": map[string]any{"type": "string", "description": "Optional: keep only servers whose name, description or tags contain this keyword (case-insensitive); applied before any health probe"},
			"server": map[string]any{"type": "string", "description": "Optional: expand this nested set, or a path inside it (<set>/<server>), into rows of its children instead of listing the top level"},
			"probe":  map[string]any{"type": "boolean", "description": "Optional: probe the health of returned servers and children (default true; false reports unknown health without dialing; applies with or without server)"},
			"depth":  map[string]any{"type": "integer", "description": "Optional: how many nested levels to expand (1..2, default 1); with server counts levels below that address, without server depth 2 adds the direct children of top-level sets"},
		}),
	}, m.recordMeta("list_servers", m.listServers))
	s.AddTool(&mcp.Tool{
		Name:        "list_commands",
		Title:       "List commands",
		Annotations: toolAnnotations("List commands", true),
		Description: "List tool commands of one server (server) or several at once (servers). " +
			"Exactly one of server or servers is required; either accepts names or nested paths <set>/<server>. " +
			"A server answer is an array of commands; a servers answer is an object keyed by server name, with an error entry for a failed server. " +
			"Use prefix to keep only names starting with it, detail for names, brief, signatures or full (default), refresh to drop cached catalogs, depth 2 with a nested set to include its children's catalogs inline, and maxBytes to cap the answer. " +
			"Follow with describe_commands for input schemas and invoke_command to call one.",
		InputSchema: withAnyOf(objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Server name or nested path <set>/<server>; returns an array of commands. Pass either server or servers"},
			"servers": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Server names or nested paths <set>/<server>; returns an object keyed by server name. Pass either server or servers",
			},
			"prefix": map[string]any{
				"type":        "string",
				"description": "Optional: keep only commands whose name starts with this prefix (case-insensitive)",
			},
			"namesOnly": map[string]any{
				"type":        "boolean",
				"description": "Deprecated: use detail: \"names\". Ignored when detail is given. An array of strings for server, arrays keyed by name for servers",
			},
			"detail": map[string]any{
				"type": "string",
				"enum": []string{"names", "brief", "signatures", "full"},
				"description": "Optional: how much of the catalog to return — names (just tool names), " +
					"brief (name plus the first 80 characters of the description), " +
					"signatures (name plus required parameters in parentheses), full (default; the whole entries)",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: drop the cached catalog and re-read tools/list from every server",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: cap on the answer in bytes (max 1048576); without it the answer is not cut. A cut answer names the file with the full one",
			},
			"depth": map[string]any{
				"type":        "integer",
				"description": "Optional: with a nested set as server, 2 adds its children's catalogs inline (1..2, default 1)",
			},
		}), "server", "servers"),
	}, m.recordMeta("list_commands", m.listCommands))
	s.AddTool(&mcp.Tool{
		Name:        "search_tools",
		Title:       "Search tools",
		Annotations: toolAnnotations("Search tools", true),
		Description: "Find the tool that solves a task, described in your own words. " +
			"Searches tool names, descriptions, server names and their aliases across the whole set and returns ready calls: " +
			"server, command_name and parameters with a <placeholder> for every required argument. " +
			"Use it before list_commands when you do not know which server or tool to reach for; then describe_commands for the schema or invoke_command to call it.",
		InputSchema: objectSchema(map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": `What you want to do, in words: "find a symbol in code", "search the local indexes", "deploy a docker project"`,
			},
			"server": map[string]any{
				"type":        "string",
				"description": "Optional: search only this server, by name or as a nested path <set>/<server>",
			},
			"limit": map[string]any{
				"type":        "integer",
				"minimum":     0,
				"maximum":     searchMaxHits,
				"description": "Optional: how many results to return (default 5; 0 or omitted = default; 1..25, larger or negative is an error)",
			},
		}, "query"),
	}, m.recordMeta("search_tools", m.searchTools))
	s.AddTool(&mcp.Tool{
		Name:        "describe_commands",
		Title:       "Describe commands",
		Annotations: toolAnnotations("Describe commands", true),
		Description: "Get detailed schemas for specific commands from a server. " +
			"server accepts a name or a nested path <set>/<server>. " +
			"With command_names it returns commands[] (name, description, inputSchema, outputSchema, annotations) and missing[] names; " +
			"without command_names it returns up to the first 50 commands with short descriptions and a note, cheaper than a full catalog. " +
			"Use refresh to re-read the cached catalog and maxBytes to cap the answer. " +
			"Follow with invoke_command and put command inputs in parameters.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Server name, or a nested path <set>/<server>"},
			"command_names": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional: command names to describe; without it the server answers with a listing (first 50 commands) and a note",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: drop the cached catalog and re-read tools/list first",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: cap on the answer in bytes (max 1048576); without it the answer is not cut. A cut answer names the file with the full one",
			},
		}, "server"),
	}, m.recordMeta("describe_commands", m.describeCommands))
	s.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		Title:       "Invoke command",
		Annotations: toolAnnotations("Invoke command", false),
		Description: "Execute one command from a specific server (auto-discovers if needed). " +
			"server accepts a name or a nested path <set>/<server>; command_name is the command to call (command is an alias returned by list_commands). " +
			"This is a wrapper tool: keep only server, command_name (or command), parameters, maxBytes and timeoutMs at the top level, " +
			"and put downstream tool inputs inside parameters. " +
			"Use search_tools or list_commands to find the command and describe_commands for its input schema.",
		InputSchema: withAnyOf(objectSchema(map[string]any{
			"server":       map[string]any{"type": "string", "description": "Server name, or a nested path <set>/<server>"},
			"command_name": map[string]any{"type": "string", "description": "Command name to execute (as returned by list_commands); pass either command_name or command"},
			"command":      map[string]any{"type": "string", "description": "Alias for command_name; list_commands returns the name in the command field"},
			"parameters": map[string]any{
				"type":        "object",
				"description": "Optional downstream command input object. Put the target command inputs here, not alongside server or command_name.",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: cap the returned answer at this many bytes (default 32768, at most 1048576). A longer answer is cut and the full one is saved to a file named in the marker.",
			},
			"timeoutMs": map[string]any{
				"type":        "integer",
				"description": "Optional: timeout of this call in ms (1000..600000); without it the set's requestTimeout applies. The answer carries _meta.timeoutMs with the limit actually used.",
			},
		}, "server"), "command_name", "command"),
	}, m.invokeCommand)
	s.AddTool(&mcp.Tool{
		Name:        "invoke_many",
		Title:       "Invoke commands in batch",
		Annotations: toolAnnotations("Invoke commands in batch", false),
		Description: "Run up to 8 independent tool calls in one request. " +
			"Each call works like invoke_command: server, command_name (alias: command) and parameters, " +
			"plus an optional timeoutMs (1000..600000 ms) for that call; server accepts a name or a nested path <set>/<server>. " +
			"The answer is an array in calls order; a failed call carries its error in that entry and does not cancel the others. " +
			"maxBytes caps each returned answer.",
		InputSchema: objectSchema(map[string]any{
			"calls": map[string]any{
				"type":        "array",
				"description": "Calls (at most 8): server, command_name (or command) and optional parameters and timeoutMs",
				"items": withAnyOf(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"server":       map[string]any{"type": "string", "description": "Server name, or a nested path <set>/<server>"},
						"command_name": map[string]any{"type": "string", "description": "Command name to execute (as returned by list_commands); pass either command_name or command"},
						"command":      map[string]any{"type": "string", "description": "Alias for command_name (synonym)"},
						"parameters": map[string]any{
							"type":        "object",
							"description": "Optional downstream command input object. Put the target command inputs here.",
						},
						"timeoutMs": map[string]any{
							"type":        "integer",
							"description": "Optional: timeout of this call in ms (1000..600000); without it the set's requestTimeout applies. The answer entry carries timeout_ms with the limit actually used.",
						},
					},
					"required": []string{"server"},
				}, "command_name", "command"),
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: cap each returned answer at this many bytes (default 32768, at most 1048576).",
			},
		}, "calls"),
	}, m.invokeMany)
	m.addResourceTools(s)
	m.addSkills(s)
	return s
}

// recordMeta учитывает и мета-вызов в счётчиках и истории: панель «Вызовы»
// показывает их на псевдосервере "mcprig", а не только дочерние инструменты.
// Метка клиента та же, что у invoke_command: labelOf берёт её из _meta и
// initialize, а не из уровня обработчика.
func (m *Manager) recordMeta(name string, fn mcp.ToolHandler) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		res, err := fn(ctx, req)
		recErr := err
		if recErr == nil && res != nil && res.IsError {
			recErr = errors.New(resultMessage(res))
		}
		// Мета-вызов не привязан к одному серверу, а его текст ошибки (ошибка
		// сессии апстрима) тоже повторяет ключ: чистим секретами всего набора.
		if recErr != nil {
			recErr = errors.New(config.ScrubSecrets(recErr.Error(), m.allSecrets()))
		}
		// Клиент видит текст отказа, а не только счётчик: маска нужна и в нём.
		if res != nil && res.IsError {
			res = scrubSecrets(res, m.allSecrets())
		}
		if m.Stats != nil && !stats.ServiceCall(ctx) {
			m.Stats.Record(labelOf(ctx, req), "mcprig", name, time.Since(start), recErr)
		}
		return res, err
	}
}

// throttle refuses a call over the set's rate limit and counts the refusal.
// Nil means the call may proceed; a set without rateLimit never gets past the
// nil limiter, so today's behaviour is unchanged.
func (m *Manager) throttle(ctx context.Context, server, tool string) error {
	limits := m.limiter()
	if limits == nil {
		return nil
	}
	ok, perMinute, retry := limits.allow(identityOf(ctx), server, tool)
	if ok {
		return nil
	}
	if m.Stats != nil {
		m.Stats.RecordThrottled(server, tool)
	}
	return fmt.Errorf("лимит %d вызовов в минуту для %s/%s, повторите через %d мс", perMinute, server, tool, retry.Milliseconds())
}

func (m *Manager) find(name string) *entry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, e := range m.entries {
		if e.server().Name == name {
			return e
		}
	}
	return nil
}

// allEntries copies the entry list: a reload may replace the slice while a
// caller walks it, and the entry pointers themselves stay valid for their
// already-started calls.
func (m *Manager) allEntries() []*entry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.entries)
}

// serverNames lists the names a caller may pass in server, in config order.
func (m *Manager) serverNames() []string {
	entries := m.allEntries()
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.server().Name)
	}
	return names
}

// isProxyName — прокси, названный как сервер: своё имя и имя набора (в реестре
// набор зовётся "main"). "set/server" больше не признак прокси: это адрес
// вложенного набора.
func isProxyName(name string) bool {
	return name == "mcprig" || (name != "" && name == os.Getenv("MCPRIG_SET"))
}

// config is the set config the hot path reads: reload swaps it whole.
func (m *Manager) config() *config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

// limiter is the set's rate limiter, nil when the set has none.
func (m *Manager) limiter() *rateLimits {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.limits
}
