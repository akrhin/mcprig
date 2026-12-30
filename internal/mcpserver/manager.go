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
	// searchCat — сырой каталог серверов между поисками: выгруженный по
	// простою сервер отвечает из снимка без диала, а права и профиль
	// применяются поверх снимка на каждый запрос (search_corpus_cache.go).
	searchCatMu sync.Mutex
	searchCat   map[string]searchCatEntry
	// searchCorpus — последний корпус BM25 под отпечаток очищенного каталога;
	// один слот под замком, читатели держат указатель без замка.
	searchCorpusMu sync.Mutex
	searchCorpus   searchCorpusEntry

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
			m.invalidateSearchCatalog(srv.Name)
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
		Description: "List MCP servers with health and metadata.\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure.\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled, and structuredContent arrives as a JS value.\n" +
			"Scope: filter matches name, description or tags case-insensitively before probes (cannot combine with server); server expands a set or <set>/<server> path; depth 1..2 (default 1) counts below server, and without server depth 2 adds direct children of top-level sets.\n" +
			"Behavior: probe=true (default) dials/initializes enabled servers to check health (slow, may start them, max 8 concurrent), caching health 15s; probe=false skips dials. Health matrix: ConfigError → healthy:false, state:error, error (wins over disabled/probe:false); valid disabled server → healthy:true, state:ready (never probed); enabled with probe=false → healthy:null, unknown:true, state:unknown; enabled probe=true idle-unloaded → healthy:null, unknown:true, state:unloaded; probe success → healthy:true, state:ready; probe failure → healthy:false, state:error, error; skipped/cancelled probe → healthy:null, unknown:true, state:unknown. state is always ready|error|unknown|unloaded; healthy is always a key and is null iff unknown:true; unknown/unloaded rows carry no error key; url masks a userinfo password (a password shorter than 4 chars masks the whole URL) and ?token= query values; last_error/last_error_at are the last recorded call/init/probe error (RFC3339 UTC, one line <=500 runes, scrubbed with the whole set's secrets at write and read; successful calls and probes do not clear it), separate from error; nested failures are in _meta.chainError (scrubbed) and included child servers are listed in a set row's chain field (with kind:\"set\"); strings are scrubbed with the whole set's secrets.\n" +
			"Returns: version, top-level approval_mode (when a lock record exists; rows carry no approval field), and servers[] rows: name, description (always; hint fallback or empty), type, enabled, healthy, unknown?, state, error?, tags?, isolation?, url?, command? (first word), tools (always, 0 if cache empty), visible?, hint?, kind?, chain?, parent?, depth?, last_error?, last_error_at?.\n" +
			"Errors: bad input or failures are isError=true; no maxBytes cap. Use list_commands, list_resources, list_prompts or search_tools instead.",
		InputSchema: objectSchema(map[string]any{
			"filter": map[string]any{"type": "string", "description": "Optional: case-insensitive substring match on name, description or tags; applied before any probe, mutually exclusive with server"},
			"server": map[string]any{"type": "string", "description": "Optional: nested set name or path <set>/<server> to expand into child rows; cannot be combined with filter"},
			"probe":  map[string]any{"type": "boolean", "description": "Optional: dial and initialize enabled servers to check health (default true); false skips dialing and reports unknown:true; applies with or without server"},
			"depth":  map[string]any{"type": "integer", "description": "Optional: nested levels to expand (1..2, default 1); with server counts below that address, without server depth 2 adds direct children of top-level sets"},
		}),
	}, m.recordMeta("list_servers", m.listServers))
	s.AddTool(&mcp.Tool{
		Name:        "list_commands",
		Title:       "List commands",
		Annotations: toolAnnotations("List commands", true),
		Description: "Read-only commands for server or servers (exactly one; both or neither is isError=true with a plain error, not a schema rejection).\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure.\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled, and structuredContent arrives as a JS value.\n" +
			"Behavior: server is a name or <set>/<server>; prefix filters command names case-insensitively (not paths); depth 1..2 (2 inlines nested children catalogs with annotations; a top-level set passed as server at depth<2 adds _meta.chain {servers, address} (not when servers is used, depth>=2 or chain errors occur), and child errors go to _meta.chainError); refresh clears cache at most once per 5s per caller+server (held-back refreshes set _meta.refreshDeferred); policy/profile hide commands; changed:true marks approval drift.\n" +
			"Returns: server -> [{server, name, command, description, changed?, annotations}]; servers -> map keyed by server with failed servers as an error object; annotations is always a key (scrubbed upstream object or null, not a security guarantee). detail: names -> string array; brief -> entries with the first line of description (<=80 chars) and annotations; signatures -> name(requiredParams) strings; full (default when omitted; detail default full) -> entries with annotations; inputSchema is added ONLY when detail:\"full\" is explicitly passed and not lowered by MCPRIG_LIST_DETAIL_MAX (omitted/default, other modes and nested paths never carry schemas). namesOnly is a deprecated boolean alias for detail:names; an explicit detail wins.\n" +
			"maxBytes 0/absent = no cap (max 1048576); plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); the marker names a file path or /tool-out URL with the full answer.\n" +
			"Errors: unknown server, invalid args or all-failed isError=true. Use describe_commands for schemas, search_tools by task, invoke_command to run.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Server name or nested path <set>/<server>; returns an array of commands. Pass either server or servers; unknown servers error"},
			"servers": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string", "description": "Server name or nested path <set>/<server>"},
				"description": "Server names or nested paths <set>/<server>; returns an object keyed by server name. Pass either server or servers",
			},
			"prefix": map[string]any{
				"type":        "string",
				"description": "Optional: case-insensitive prefix filter on command names (not server paths), applied per addressed catalog",
			},
			"namesOnly": map[string]any{
				"type":        "boolean",
				"description": "Deprecated: use detail: \"names\"; ignored when detail is set. Returns a string array for server or an object keyed by name for servers",
			},
			"detail": map[string]any{
				"type": "string",
				"enum": []string{"names", "brief", "signatures", "full"},
				"description": "Optional: names returns command name strings; brief returns entries with the first line of description (<=80 chars) and annotations; " +
					"signatures returns name(requiredParams) strings; full returns entries with annotations; omitted/default is compact entries without inputSchema; " +
					"an explicit detail:\"full\" also adds inputSchema unless MCPRIG_LIST_DETAIL_MAX lowers the level (nested paths never carry schemas)",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: drop cached catalogs and re-read tools/list from every addressed server; at most once per 5s per caller+server, held-back refreshes set _meta.refreshDeferred",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the answer (max 1048576); 0 or absent means no cap. A cut answer names a file path (or /tool-out URL over HTTP) with the full answer",
			},
			"depth": map[string]any{
				"type":        "integer",
				"description": "Optional: 1..2, default 1; 2 appends a nested set's children's catalogs inline",
			},
		}),
	}, m.recordMeta("list_commands", m.listCommands))
	s.AddTool(&mcp.Tool{
		Name:        "search_tools",
		Title:       "Search tools",
		Annotations: toolAnnotations("Search tools", true),
		Description: "Read-only task search in enabled servers/nested sets (names, descriptions, tags, aliases).\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure.\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled, and structuredContent arrives as a JS value.\n" +
			"Matching is over English tool names and descriptions: English queries are more reliable, and a Russian request needs English keywords added (e.g. \"host list\", \"dry run\"). query is trimmed and must be 1..4096 bytes (empty or over 4096 is an error).\n" +
			"Scope: optional server name or <set>/<server> subtree, omitting searches all enabled; read_only:true keeps only tools whose upstream explicitly advertises readOnlyHint=true (missing or false excluded, default-deny); filtered before the top-30 candidate slice (lexical and dense), before rerank, and before safe-intent ordering and limit, so rerank gets at most 30 read-only candidates; dense cache/fingerprint stays over the full catalog; nested annotations travel too and read_only/safe-intent cover nested hits.\n" +
			"Behavior: query text, server/limit and hit/rerank/dense state log to stats (never parameters); limit default 5 (0 or omitted = default; 1..25, outside is an error); dense/rerank run before limit and rerank reorders only without rewriting score/score_raw/score_kind; on safe-intent queries (dry run, dry-run, without affecting, without changing, without modifying, read only, read-only, safe, simulate, sandbox) hits with destructiveHint=true rank after the rest; output is never truncated (maxBytes is not accepted).\n" +
			"Budgets: search.query_embed_timeout and search.rerank_timeout default to 4s each (together 8s inside the 10s search budget); a query embedding timeout gives dense:unavailable + dense_error with BM25 fallback and no pause; a rerank timeout gives rerank:unavailable + rerank_error without retry or the 30s pause, so the next search calls again; a 429/5xx is repeated once; a failed query embedding opens no pause, a failed catalog warm-up opens the dense pause, and a failed rerank endpoint (network, non-200, bad answer) opens the rerank pause (30s doubling to 5m).\n" +
			"Returns {results:[{server, command_name, score, score_kind, score_raw?, description?, readOnlyHint, destructiveHint, call}], rerank, rerank_error?, rerank_ms?, dense, dense_error?, no_match?, hint?, unavailable?}; call is a template {server, command_name, parameters} with <placeholder> (not schema); no_match:true when the result is empty, with an English-keyword/server hint (or a read_only-specific hint without echoing the query); dense is off/applied/warming/skipped/unavailable (skipped when configured but no candidates); rerank is off/applied/skipped/unavailable; unavailable lists failed servers.\n" +
			"Scores: score_kind=bm25 -> score and score_raw are BM25 (score == score_raw); score_kind=rrf -> score is reciprocal rank fusion (~0.016-0.033, do not filter by score>1) and score_raw is the raw BM25 or cosine of the first track; rerank reorders only, so score_kind/score_raw are not rewritten.\n" +
			"readOnlyHint/destructiveHint are unverifiable upstream hints, not a safety guarantee: null means the upstream sent no annotations object; an annotations object without readOnlyHint yields false, and a missing destructiveHint stays null; verify the tool's purpose and schema with describe_commands before calling, especially on unfamiliar or untrusted servers.\n" +
			"Errors: empty/>4096 query, limit, unknown server and throttle refusals are isError=true with plain error text, no prefix added. Use list_commands if server known, describe_commands for schemas/annotations, invoke_command/invoke_many to run, list_resources/list_prompts otherwise.",
		InputSchema: objectSchema(map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": `Task in words (trimmed, 1..4096 bytes): "find a symbol in code", "search the local indexes", "deploy a docker project"`,
			},
			"server": map[string]any{
				"type":        "string",
				"description": "Optional: restrict search to this server or nested <set>/<server> subtree; omitting searches all enabled servers; unknown or disabled server errors",
			},
			"limit": map[string]any{
				"type":        "integer",
				"minimum":     0,
				"maximum":     searchMaxHits,
				"description": "Optional: how many results to return after any rerank/dense merge (default 5; 0 or omitted = default; 1..25, larger or negative is an error)",
			},
			"read_only": map[string]any{
				"type":        "boolean",
				"description": "Optional: keep only tools whose upstream explicitly advertises readOnlyHint=true; missing or false hints are excluded (default-deny)",
			},
		}, "query"),
	}, m.recordMeta("search_tools", m.searchTools))
	s.AddTool(&mcp.Tool{
		Name:        "describe_commands",
		Title:       "Describe commands",
		Annotations: toolAnnotations("Describe commands", true),
		Description: "Get full definitions for named commands, or a cheap overview without command_names. Read-only.\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure.\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled, and structuredContent arrives as a JS value.\n" +
			"Scope: server is required (name or <set>/<server>; unknown servers error) and extra top-level keys are rejected.\n" +
			"With command_names: commands[] gives {name, description, inputSchema, outputSchema?, annotations?} (schemas and annotations scrubbed); missing[] lists requested names absent from the visible catalog (unknown or policy/profile hidden) and, for a nested path, names the inner set could not describe; duplicates and empty names are kept; a visible tool without a schema stays in commands with inputSchema omitted; all missing -> commands:[] plus missing:[...].\n" +
			"Without command_names: returns {server, commands:[up to 50], note} with compact entries {server, name, command, description, changed?, annotations} (annotations object or null) without reading schemas, so no inputSchema; policy/profile filter commands; refresh clears cache at most once per 5s per caller+server (_meta.refreshDeferred when held).\n" +
			"maxBytes 0/absent = no cap (max 1048576); plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); the marker names a file path or /tool-out URL with the full answer.\n" +
			"Errors: unknown server, invalid args or unreachable catalog is isError=true with plain error text, no prefix added. Use list_commands for names, search_tools by task, invoke_command to execute.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Required: server name or nested path <set>/<server>; unknown servers error"},
			"command_names": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string", "description": "Command name to describe"},
				"description": "Optional: names to describe; omitted returns up to the first 50 commands with a note; unknown or policy-denied names go to missing[]",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: drop cached catalogs and re-read tools/list from the addressed server; at most once per 5s per caller+server, held-back refreshes set _meta.refreshDeferred",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the answer (max 1048576); 0 or absent means no cap. A cut answer names a file path (or /tool-out URL over HTTP) with the full answer",
			},
		}, "server"),
	}, m.recordMeta("describe_commands", m.describeCommands))
	s.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		Title:       "Invoke command",
		Annotations: toolAnnotations("Invoke command", false),
		Description: "Execute one downstream MCP tool; it may mutate or destroy state and is not idempotent.\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure.\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled (or use invoke_many for batches), and structuredContent arrives as a JS value directly.\n" +
			"Inputs: server (name or <set>/<server>; required, empty errors), command_name (alias command; one required, both only if equal), parameters object (absent/null/empty string = {}; target arguments go here, not alongside server or command_name; non-object errors); extra top-level keys are rejected before execution with the allowed list server, command_name, command, parameters, maxBytes, timeoutMs, envelope and the hint that tool arguments belong in parameters. maxBytes defaults 32768 (0 = default, max 1048576, negative/over errors); timeoutMs 1000..600000 (0/absent = the set's requestTimeout).\n" +
			"Preflight checks required args and simple top-level types from the cached plain schema (if a catalog/descriptor read is needed for an uncached or quarantined schema, that read may dial first): a JSON null is treated as absent unless the property schema allows null (OpenAPI nullable:true, type:null, \"null\" in a type array, a null branch in anyOf/oneOf, or JSON null in enum; the string \"null\" in enum does not allow null); properties carrying anyOf/oneOf/allOf/enum/const/$ref are not type-checked; top-level required is not read when the schema has top-level anyOf/oneOf/allOf; unknown keys are listed on a separate line with the additionalProperties verdict (false: upstream will reject; true/absent: forwarded as-is); suggested calls use <name> placeholders. Preflight applies in invoke_command, nested calls with LockPath non-empty and invoke_many elements.\n" +
			"Auto-connects and discovers; policy/profile/rate limits/slots/quarantine/closed server return isError=true before downstream; retry only if never sent (dial/write failure); an EOF break after sending is not retried automatically (a read-only client may retry once manually); timeoutMs/call deadline applies the call deadline (cancelling the HTTP client does not cancel a call already started) and on deadline or break drops the server's shared session, affecting neighbors; credentials/OAuth live in mcprig config.\n" +
			"Result without envelope: standard CallToolResult with content[] blocks and optional structuredContent returned as-is (FastMCP {\"result\":\"...\"} wrapper is NOT unwrapped), isError and _meta preserved (including policy/quarantine markers and _meta.timeoutMs when a limit applies); invoke_many.result uses the unpacked form (structuredContent object, a single text block as a string, or the whole result for policy/quarantine, 0 or multiple blocks and non-text in limit). maxBytes truncation: a structural cut keeps shape/keys/elements (UUIDs/strings intact) with shorter arrays, adds _mcprig_truncated{original_bytes, returned_items, total_items, ref, local_path?} inside structuredContent and the same compact valid JSON in content[0].text; a text-only cut is a text prefix with a raw-cut marker naming kept and full sizes; the full answer is in the local spill file named by local_path (under the tool-out directory of the set/state dir) or a /tool-out/... URL with a Bearer token.\n" +
			"Optional envelope:true (boolean) returns a stable envelope in structuredContent and the same compact JSON in content[0].text: success {ok:true, server, command, ms, text, data, truncated} (7 keys), failure adds error (ok:false, 8 keys); text is content text blocks joined with a newline (masked with the whole set's secrets); error is the first non-empty IsError text, else resultMessage/call error, else a generic fallback, masked; data is structuredContent as-is with one FastMCP {\"result\":\"<json>\"} unwrap when the string starts with { or [ and parses to an object/array, otherwise the parsed original text if object/array, else null; original text is parsed before masking; data is masked by the set's secret inventory (secret strings plus non-empty strings under secret names; keys/numbers/booleans preserved) and keeps _mcprig_truncated inside data; truncated is true when text has the cut marker or a root object of structuredContent/data has _mcprig_truncated (including beside a small structuredContent in the text-cut branch); _meta (with policy/quarantine markers, _meta.timeoutMs) and IsError (including upstream isError:true, which still throws in Code Mode) are preserved. Bare errors without an envelope: strictArgs/extra-key and non-boolean envelope refusals have StructuredContent == nil and stay ordinary isError:true; errors with res == nil (e.g. internal truncateResult failure) surface as an MCP protocol error with no result and no envelope. After the defer, validation/policy/quarantine/preflight/unknown-server/timeout/upstream-IsError responses go into the ok:false envelope. envelope inside invoke_many.calls[i] is not accepted and rejects the whole batch before running.\n" +
			"Use search_tools/list_commands to find, describe_commands for schemas, invoke_many for batches, read_resource/get_prompt otherwise.",
		InputSchema: objectSchema(map[string]any{
			"server":       map[string]any{"type": "string", "description": "Server name, or a nested path <set>/<server>; required, and unknown servers are an error"},
			"command_name": map[string]any{"type": "string", "description": "Command name to execute (as returned by list_commands); at least one of command_name or command required, equal values allowed together"},
			"command":      map[string]any{"type": "string", "description": "Alias for command_name; list_commands returns the name in the command field; equal to command_name allowed together, differing values error"},
			"parameters": map[string]any{
				"type":        "object",
				"description": "Optional downstream command input object; absent, null or \"\" means {}. Put target command inputs here, not alongside server or command_name; a non-object value is an error",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the result (default 32768, max 1048576); 0 uses default 32768, negative or over-limit errors. A cut answer names a file path (or /tool-out URL over HTTP) with the full answer",
			},
			"timeoutMs": map[string]any{
				"type":        "integer",
				"description": "Optional: timeout of this call in ms (1000..600000); 0 or absent uses the set's requestTimeout; outside the range errors. _meta.timeoutMs reports the limit used when one applies",
			},
			"envelope": map[string]any{
				"type":        "boolean",
				"description": "Optional: wrap the answer in a stable object {ok, server, command, ms, text, data, truncated} (+error on failure) in structuredContent and the same compact JSON in content[0].text",
			},
		}, "server"),
	}, m.invokeCommand)
	s.AddTool(&mcp.Tool{
		Name:        "invoke_many",
		Title:       "Invoke commands in batch",
		Annotations: toolAnnotations("Invoke commands in batch", false),
		Description: "Execute up to 8 independent downstream calls; not read-only, no rollback; effects depend on the called commands (destructive/non-idempotent).\n" +
			"MCP result: standard CallToolResult with content[] blocks, optional structuredContent and isError:true on failure (partial failures are data with isError:false; only all-failed is isError:true).\n" +
			"Code Mode clients (OpenCode/OpenChamber execute and similar): harness-specific behavior, not shared by all MCP clients — isError:true is thrown as a JS exception, so wrap calls in try/catch or Promise.allSettled, and structuredContent arrives as a JS value.\n" +
			"Inputs: calls[] (at most 8, at least 1; 0 and more than 8 are errors) with exactly server, command_name (alias command; one required, both only if equal), optional parameters and timeoutMs (1000..600000, 0/absent = set requestTimeout); server is required. Every element is validated before anything starts: an unknown key in any element — including envelope or maxBytes inside an element — rejects the whole batch with 0 upstream calls. Preflight runs on every element and a refusal becomes that element's ok:false + error (the other calls still run; errors are masked with the whole set's secrets).\n" +
			"Returns [{ok, server, command_name, result, error?, ms, timeout_ms?}] in order (result is always present, null on failure; timeout_ms only when a limit applies); result uses invoke_command's unpacked form (structuredContent as-is, a single text string, or the whole CallToolResult for policy/quarantine refusals, 0/multiple content items or non-text content; cut answers reduce to a shortened structuredContent or string); policy/quarantine refusals keep their result object plus error; upstream isError:true becomes ok:false + error.\n" +
			"Up to 4 calls per server concurrently on the shared server session (a too-small timeoutMs on one parallel call can drop the shared session for neighbors); auto-connect, policy, profile, rate limits, slots and quarantine work as in invoke_command. Batch budget is the set requestTimeout raised to the largest call timeoutMs (no overall deadline when requestTimeout=0); batch _meta.timeoutMs only when requestTimeout>0. maxBytes caps each answer (default 32768, max 1048576; no per-element maxBytes); the whole batch output is capped at 1 MiB (text cut plus dump).\n" +
			"Partial failures are data (isError:false); only when every call fails is isError:true. Use describe_commands/search_tools to prepare, invoke_command for one call or chains, split batches above 8.",
		InputSchema: objectSchema(map[string]any{
			"calls": map[string]any{
				"type":        "array",
				"description": "Calls to run independently (at most 8, at least 1; at most 4 per server run concurrently). Each: server, command_name or command, optional parameters and timeoutMs",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"server":       map[string]any{"type": "string", "description": "Server name, or a nested path <set>/<server>; required"},
						"command_name": map[string]any{"type": "string", "description": "Command name to execute (as returned by list_commands); at least one of command_name or command required, equal values allowed together"},
						"command":      map[string]any{"type": "string", "description": "Alias for command_name; list_commands returns the name in the command field; equal to command_name allowed together, differing values error"},
						"parameters": map[string]any{
							"type":        "object",
							"description": "Optional downstream command input object; absent, null or empty string means {}. Put target command inputs here, not alongside server or command_name",
						},
						"timeoutMs": map[string]any{
							"type":        "integer",
							"description": "Optional: timeout of this call in ms (1000..600000); 0 or absent uses the set's requestTimeout; outside the range errors. The answer entry carries timeout_ms only when a limit applies",
						},
					},
					"required": []string{"server"},
				},
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on each returned answer (default 32768, max 1048576; 0 uses default, negative or over-limit errors); the whole batch is always capped at 1 MiB. A cut entry names a file path or /tool-out URL with the full answer",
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
