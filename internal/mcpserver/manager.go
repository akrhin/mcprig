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
				_ = m.storeTools(context.Background(), e, nil)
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
		Description: "Read-only server inventory: names, tags, health, version, children. Use to discover servers; NOT for tools (list_commands), task search (search_tools), calls (invoke_command/invoke_many).\n" +
			"Inputs: filter (case-insensitive on name/description/tags before probes; not with server); server (set name or <set>/<server>); depth 1..2 (default 1; without server depth 2 adds direct children of top-level sets); probe (default true, with or without server): true only initializes enabled servers and reads tools/list (never tools/call; changes no data, may start unloaded processes; 8 concurrent, 15s cache); false skips dials.\n" +
			"Health: ConfigError => healthy:false, state:error, error (beats disabled/probe:false); valid disabled => healthy:true, state:ready (never probed); enabled probe=false => healthy:null, unknown:true, state:unknown; enabled probe=true idle-unloaded => healthy:null, unknown:true, state:unloaded; success => healthy:true, state:ready; failure => healthy:false, state:error, error; skipped/cancelled => healthy:null, unknown:true, state:unknown. state: ready|error|unknown|unloaded; healthy always a key, null iff unknown:true; unknown/unloaded rows carry no error key. url masks userinfo password (<4 chars: whole URL) and ?token=; strings scrubbed with set secrets.\n" +
			"last_error/last_error_at: last recorded call/init/probe error (RFC3339 UTC, one line <=500 runes, scrubbed at write/read); per ADR 0017 stay after later successes or unload (state:unloaded, healthy:null) - not proof of current failure, judge state/healthy; error is only current probe error. Nested: _meta.chainError (raw only); included children in a set row's chain (kind:\"set\").\n" +
			"Returns: version, top-level approval_mode (if lock record exists; rows none), servers[] rows: name, description (always; hint or empty), type, enabled, healthy, unknown?, state, error?, tags?, isolation?, url?, command? (first word), tools (always, 0 if cache empty), visible?, hint?, kind?, chain?, parent?, depth?, last_error?, last_error_at?.\n" +
			"Raw MCP: JSON object in content[0].text, no structuredContent; _meta only on result._meta. Code Mode (execute, tools.mcprig.list_servers): r = parsed object (no _meta). Errors: isError:true plain text, in execute thrown as JS Error e.message = text. No maxBytes.",
		InputSchema: objectSchema(map[string]any{
			"filter": map[string]any{"type": "string", "description": "Optional: case-insensitive substring on name/description/tags before probes; not with server"},
			"server": map[string]any{"type": "string", "description": "Optional: set name or <set>/<server> path to expand; not with filter"},
			"probe":  map[string]any{"type": "boolean", "description": "Optional: default true; with or without server: true initializes enabled servers for health (no tools/call), false skips dials"},
			"depth":  map[string]any{"type": "integer", "description": "Optional: 1..2 (default 1); without server depth 2 adds direct children of top-level sets"},
		}),
	}, m.recordMeta("list_servers", m.listServers))
	s.AddTool(&mcp.Tool{
		Name:        "list_commands",
		Title:       "List commands",
		Annotations: toolAnnotations("List commands", true),
		Description: "Read-only command catalog of one server or several (exactly one of server/servers; both/neither => isError:true plain text). Use when server known; NOT: search_tools (task), describe_commands (schemas), invoke_command/invoke_many (run).\n" +
			"Inputs: server (name or <set>/<server>; bare array) or servers[] (map by server; failed server: error object; all failed: isError:true); prefix filters names case-insensitively (not paths); depth 1..2 (2 inlines nested children; top-level set as server at depth<2 adds _meta.chain {servers, address} unless servers/depth>=2/chain error; child errors in _meta.chainError); refresh clears cache <=1/5s per caller+server (held back: _meta.refreshDeferred); policy/profile hide commands.\n" +
			"detail: names -> string array (lightest for big servers); brief -> objects {server, name, command, description, annotations} with description = first line trimmed to <=80 runes at a word boundary when possible, no ellipsis; signatures -> strings name(requiredParams) with required parameter names only (optional omitted; full args via describe_commands command_names); full -> objects with description, annotations, inputSchema. Omitted/default = compact objects {server, name, command, description, annotations} without inputSchema; explicit detail:\"full\" adds inputSchema unless MCPRIG_LIST_DETAIL_MAX lowers it. Nested paths never carry schemas or changed. namesOnly is deprecated (explicit detail wins).\n" +
			"changed:true (marked local entries only): raw descriptor differs from tools.lock.json approved hash (unreadable lock marks all) => invoke blocked by quarantine until an operator approves. annotations is always a key (scrubbed object or null, not a safety guarantee).\n" +
			"Raw MCP: JSON in content[0].text, no structuredContent; _meta only on result._meta. Code Mode (execute, tools.mcprig.list_commands): r = parsed value (bare array for server, map for servers, string array for names; no _meta).\n" +
			"maxBytes: 0/absent = no cap (max 1048576); text cut is not valid JSON (cut marker with kept/full sizes + spill path or /tool-out URL); in execute r becomes a string. Errors: unknown server/invalid args/all-failed isError:true plain text, in execute thrown as JS Error e.message = text.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Server name or <set>/<server>; pass one of server or servers; bare array"},
			"servers": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string", "description": "Server name or <set>/<server>"},
				"description": "Server names or <set>/<server>; map keyed by server; pass one of server or servers",
			},
			"prefix": map[string]any{
				"type":        "string",
				"description": "Optional: case-insensitive prefix on command names (not paths)",
			},
			"namesOnly": map[string]any{
				"type":        "boolean",
				"description": "Deprecated alias for detail:\"names\"; explicit detail wins",
			},
			"detail": map[string]any{
				"type":        "string",
				"enum":        []string{"names", "brief", "signatures", "full"},
				"description": "names -> string array (lightest for big servers); brief -> objects {server, name, command, description, annotations} with description = first line trimmed to <=80 runes at a word boundary when possible, no ellipsis; signatures -> strings name(requiredParams) with required parameter names only (optional omitted; full args via describe_commands command_names); full -> objects with description, annotations, inputSchema. Omitted/default = compact objects {server, name, command, description, annotations} without inputSchema; explicit detail:\"full\" adds inputSchema unless MCPRIG_LIST_DETAIL_MAX lowers it. Nested paths never carry schemas or changed. namesOnly is deprecated (explicit detail wins).",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: re-read tools/list; at most once per 5s per caller+server (held back: _meta.refreshDeferred)",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap (max 1048576); 0/absent = no cap; cut names spill path or /tool-out URL",
			},
			"depth": map[string]any{
				"type":        "integer",
				"description": "Optional: 1..2 (default 1); 2 inlines nested child catalogs",
			},
		}),
	}, m.recordMeta("list_commands", m.listCommands))
	s.AddTool(&mcp.Tool{
		Name:        "search_tools",
		Title:       "Search tools",
		Annotations: toolAnnotations("Search tools", true),
		Description: "Read-only task search across enabled servers/nested sets (names, descriptions, tags, aliases). Use when task known but not server/command; NOT: list_commands (known server), describe_commands (schemas), invoke_command/invoke_many, list_resources/list_prompts.\n" +
			"Inputs: query (task words; trimmed, 1..4096 bytes); server (optional name or <set>/<server> subtree; omitted = all enabled; unknown/disabled errors); limit (default 5; 0/omitted = default; 1..25); read_only:true keeps only tools whose upstream explicitly advertises readOnlyHint=true (missing/false excluded, default-deny), filtered before the top-30 slice and rerank; nested annotations travel too.\n" +
			"Matching: English keywords work best. A fixed RU word-form table (intent concepts: symbol/definition/callers/references/unused) adds a 0.4 weighted synonym pass; not a universal translator - words outside the table do not translate: add English keywords or server:. EN queries unchanged. Safe-intent queries (dry run, dry-run, without affecting/changing/modifying, read only, safe, simulate, sandbox) rank destructiveHint=true last; never truncated (maxBytes not accepted).\n" +
			"Cache/budget: per-server raw catalog cached 15 min, survives idle unload without dialing; resets on tools/list_changed, refresh:true on list_commands (any address) or non-nested describe_commands, or set reload; read_only/changed reflect it. Cold collection budget 4s: missed servers in pending_servers (sorted; narrowed path may appear with its set prefix); index_complete exactly false when incomplete (key absent when complete): repeat or narrow server:. Explicit server errors (including server's own requestTimeout <4s with context deadline exceeded) go to unavailable, never pending_servers. Failed catalog warm-up opens dense pause; dense/rerank time out at 4s inside the 10s budget; query embedding timeout => dense:unavailable + dense_error, BM25 fallback, no pause; rerank timeout => rerank:unavailable + rerank_error, no retry, no pause (next search calls the model again); a real rerank failure (network error, non-200, unreadable JSON) opens rerank pause (30s doubling to 5m); 429/5xx repeated once.\n" +
			"Returns (raw MCP): JSON object in content[0].text {results:[{server, command_name, score, score_kind, score_raw?, description?, readOnlyHint, destructiveHint, call, changed?}], rerank, rerank_error?, rerank_ms?, dense, dense_error?, no_match?, hint?, unavailable?, index_complete?, pending_servers?}; no structuredContent. Code Mode (execute, tools.mcprig.search_tools): r = parsed bare object (no _meta). call is template {server, command_name, parameters} with <placeholder>.\n" +
			"Flags/scores: readOnlyHint/destructiveHint are unverifiable upstream hints (null = no annotations; annotations without readOnlyHint => false; missing destructiveHint stays null); verify via describe_commands. changed:true on local results = drift vs tools.lock.json (a healthy lock leaves nested hits unmarked; an unreadable/unparsable lock marks every final hit, nested included) - do not call until an operator approves. no_match:true = empty + hint (English keywords or server:; read_only gets own hint). score_kind=\"bm25\" => score == score_raw (BM25F; RU synonym hits: both = rounded BM25F + 0.4 weighted synonym contribution); score_kind=\"rrf\" => score = RRF (~0.016-0.033, do not filter score>1), score_raw = first track's BM25 or cosine; rerank reorders only. rerank: off|applied|skipped|unavailable; dense: off|applied|warming|skipped|unavailable (skipped = configured, no candidates).\n" +
			"Errors: empty/>4096 query, bad limit, unknown server, rate limits => isError:true plain text, in execute thrown as JS Error e.message = text.",
		InputSchema: objectSchema(map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Task in words (trimmed, 1..4096 bytes); English keywords work best",
			},
			"server": map[string]any{
				"type":        "string",
				"description": "Optional: server name or <set>/<server> subtree; omitted = all enabled",
			},
			"limit": map[string]any{
				"type":        "integer",
				"minimum":     0,
				"maximum":     searchMaxHits,
				"description": "Optional: results after rerank (default 5; 0/omitted = default; 1..25)",
			},
			"read_only": map[string]any{
				"type":        "boolean",
				"description": "Optional: only tools whose upstream explicitly advertises readOnlyHint=true (default-deny)",
			},
		}, "query"),
	}, m.recordMeta("search_tools", m.searchTools))
	s.AddTool(&mcp.Tool{
		Name:        "describe_commands",
		Title:       "Describe commands",
		Annotations: toolAnnotations("Describe commands", true),
		Description: "Read-only full definitions (inputSchema/outputSchema/annotations) for named commands, or a cheap preview without command_names. Use right before invoke_command; NOT: search_tools (task), list_commands detail:\"names\"; without command_names previews <=50 commands without schemas.\n" +
			"Inputs: server (required; name or <set>/<server>; unknown errors; extra top-level keys rejected); command_names (optional; duplicates/empty kept; unknown or policy/profile-hidden names in missing[], do not call blindly; nested path missing also lists inner names it could not describe); refresh (cache clear <=1/5s per caller+server, held back: _meta.refreshDeferred; nested path refresh is forwarded to the inner set and refreshes its own catalog; the outer search_tools cache is not reset); maxBytes (0/absent = no cap, max 1048576; text cut not valid JSON).\n" +
			"With command_names: raw JSON {commands:[{name, description, inputSchema, outputSchema?, annotations?, changed?}], missing:[...]} in content[0].text (no structuredContent); visible tool without schema has inputSchema omitted; all missing => commands:[], missing:[...]. Local entries carry changed:true when raw descriptor differs from tools.lock.json (unreadable lock marks all) - invoke blocked by quarantine until an operator approves; nested paths never set changed; schemas/annotations scrubbed.\n" +
			"Without command_names: raw JSON {server, commands:[up to 50], note} with compact entries {server, name, command, description, changed?, annotations}, no schemas; policy/profile filter commands.\n" +
			"Code Mode (execute, tools.mcprig.describe_commands): r = parsed {commands, missing} (or {server, commands, note}); schemas at r.commands[i].inputSchema; no _meta (chain, chainError, refreshDeferred on raw result._meta only); text cut turns r into a cut-marker string. Errors: unknown server, invalid args, unreachable catalog => isError:true plain text, in execute thrown as JS Error e.message = text.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Required: server name or <set>/<server>"},
			"command_names": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string", "description": "Command name"},
				"description": "Optional: names to describe; omitted returns up to 50 commands without schemas; unknown/hidden in missing[]",
			},
			"refresh": map[string]any{
				"type":        "boolean",
				"description": "Optional: re-read tools/list; at most once per 5s per caller+server (held back: _meta.refreshDeferred)",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap (max 1048576); 0/absent = no cap; cut names spill path or /tool-out URL",
			},
		}, "server"),
	}, m.recordMeta("describe_commands", m.describeCommands))
	s.AddTool(&mcp.Tool{
		Name:        "invoke_command",
		Title:       "Invoke command",
		Annotations: toolAnnotations("Invoke command", false),
		Description: "Execute one downstream MCP tool (may mutate/destroy, not idempotent). Wrapper is destructive/non-read-only (generic); check target readOnlyHint/destructiveHint via describe_commands. One call; NOT: batches (invoke_many, 2-8 calls, never unwraps FastMCP) or schemas (describe_commands).\n" +
			"Inputs: server (<set>/<server> allowed, required, <=256B); command_name (alias command; one required, both only if equal; <=512B); parameters (plain JSON object, NOT JSON string on raw MCP; absent/null/\"\"={}); maxBytes (default 32768, max 1048576, 0=default); timeoutMs (1000..600000, 0/absent=set requestTimeout); envelope (bool). Extra top-level keys rejected pre-call by strictArgs (args belong in parameters).\n" +
			"Preflight (also nested LockPath and invoke_many elements; may dial for uncached/quarantined descriptor) checks required + simple top-level types from cached plain schema: null = absent unless allowed (nullable:true, type:null/array, nullable anyOf/oneOf, JSON null in enum or const:null; string \"null\" not); property-level anyOf/oneOf/allOf/enum/const/$ref skip type check; top-level anyOf/oneOf/allOf hides top-level required and skips unknown-key and typo checks (including additionalProperties:false), while declared top-level properties still get the simple type check. Unknown keys get a separate line with additionalProperties verdict: false rejects locally (unknown-only: unknown params (schema forbids additionalProperties)); true/absent forwards; open schema single case/_/- typo refused with hint (two normalizing alike: no refusal); patternProperties-declared keys accepted and kept in retry hint; <name> placeholders.\n" +
			"timeoutMs covers preparation (resolveServer/catalog/descriptor) + slot + tools/call; expiry before tools/call sends nothing; local refusals go to stats/raw, client cancel not recorded. Deadline/break on a started call drops the server session for neighbors; retry only if never sent (dial/write); EOF after send not auto-retried (read-only may retry once); OAuth/credentials in mcprig config; policy/profile/rate-limit/slot/quarantine/closed/unknown-server refuse isError:true pre-downstream.\n" +
			"Raw MCP, no envelope: upstream CallToolResult as-is (content[], structuredContent if any, isError, _meta; no synthesis, FastMCP {result:...} kept; _meta raw-only). maxBytes cuts: structural keeps keys/shape + shortens arrays + _mcprig_truncated {original_bytes, returned_items, total_items, ref, local_path?} in structuredContent and compact JSON content[0].text (FastMCP wrapper: {\"result\":\"<shrunk valid JSON>\",\"_mcprig_truncated\":{same}}); text-only = NOT valid JSON (cut marker with kept/full sizes); raw fallback (non-text/unmarshalable) text cut, no _meta.mcprig/tool-out. Text cut sets _meta[\"mcprig/tool-out\"] {original_bytes, kept_bytes, local_path?, ref?} raw-only; local_path local clients only; full answer via local_path (read locally) or ref (/tool-out URL; HTTP Authorization: Bearer <set key>, ?t= spill token not key).\n" +
			"Raw MCP envelope:true: structuredContent + same compact JSON content[0].text: success {ok:true, server, command, ms, text, data, truncated} (7 base keys); failure adds error (ok:false, 8 base keys); non_text_blocks:N optional beside either when upstream returned non-text blocks; masked; data=structuredContent with single-key FastMCP {result:...} unwrapped else parsed JSON text else null; truncated = text cut marker or root structuredContent/data _mcprig_truncated. envelope.data: clean array (no marker, truncated:true) or map with _mcprig_truncated inside; envelope.text = compact JSON of cut wrapper. maxBytes with envelope caps inner result BEFORE wrapping (envelope not cut by maxBytes, ~2x at small caps). IsError/_meta kept; all refusals reaching envelope (preflight/validation/policy/quarantine/timeout/unknown server/upstream isError) keep isError:true ok:false; only strictArgs/extra-key and non-boolean envelope stay plain (isError:true, StructuredContent null); res==nil = protocol error; envelope in invoke_many.calls[i] rejects whole batch pre-call.\n" +
			"Code Mode (execute, tools.mcprig.invoke_command): r = unwrapped value (structuredContent/parsed JSON/string, never CallToolResult); no envelope r = upstream result (usually structuredContent, else parsed text, FastMCP {result:...} string); envelope success r={ok:true,...}; isError:true throws JS Error: envelope refusals e.message = JSON of envelope, 8 base keys plus optional non_text_blocks (JSON.parse(e.message).ok===false), strictArgs/non-boolean plain text. _meta (refreshDeferred, chain, chainError, timeoutMs, lazyMcpPolicy, mcprig/tool-out) NOT on r in execute - never read r._meta.\n" +
			"Quarantine: changed descriptor isError:true + _meta.lazyMcpPolicy=\"quarantine\" + both hashes; ask operator (panel) or host owner; do not run mcprig approve yourself. Nested: inner mcprig/tool-out _meta stripped at outer boundary (withoutToolOutMeta) - do not seek inner full answer via inner _meta.\n" +
			"Catch/unwrap in execute (parseMcpCatch normalizes thrown JS Error, unwrapMcpOk normalizes returned r; check ok first, e.message holds envelope JSON for envelope refusals):\n" +
			"```js\n" +
			"function parseMcpCatch(e){const s=String((e&&e.message)??e??\"\");let p=null;try{p=JSON.parse(s)}catch{}\n" +
			"if(p===null&&s.startsWith(\"Error: \")){const t=s.slice(7).trim();if(t.startsWith(\"{\")||t.startsWith(\"[\")){try{p=JSON.parse(t)}catch{}}}\n" +
			"if(Array.isArray(p))return{ok:false,form:\"batch\",items:p,error:s};\n" +
			"if(p&&typeof p===\"object\"&&(\"ok\" in p||\"error\" in p))return{ok:false,form:\"envelope\",error:String(p.error||p.text||s),data:p.data??null,raw:p};\n" +
			"return{ok:false,form:\"text\",error:s,data:undefined}}\n" +
			"function unwrapMcpOk(r){if(typeof r===\"string\"){try{return{ok:true,truncated:false,data:JSON.parse(r),text:r}}catch{return{ok:true,truncated:r.includes(\"\\u043e\\u0431\\u0440\\u0435\\u0437\\u0430\\u043d\\u043e: \"),data:null,text:r}}}\n" +
			"if(!r||typeof r!==\"object\"||Array.isArray(r))return{ok:true,truncated:false,data:r,raw:r};\n" +
			"if(r.ok===false)return{ok:false,error:String(r.error||r.text||\"unknown error\"),raw:r};\n" +
			"if(r.ok===true&&typeof r.truncated===\"boolean\"&&\"command\" in r)return{ok:true,truncated:r.truncated,data:r.data??null,raw:r};\n" +
			"if(\"_mcprig_truncated\" in r)return{ok:true,truncated:true,data:r,raw:r};\n" +
			"if(typeof r.result===\"string\"&&Object.keys(r).length===1){const t=r.result.trim();if(t.startsWith(\"{\")||t.startsWith(\"[\")){try{return{ok:true,truncated:false,data:JSON.parse(t),text:r.result}}catch{}}return{ok:true,truncated:false,data:null,text:r.result}}\n" +
			"return{ok:true,truncated:false,data:r,raw:r}}\n" +
			"```",
		InputSchema: objectSchema(map[string]any{
			"server":       map[string]any{"type": "string", "description": "Server name or <set>/<server>; required"},
			"command_name": map[string]any{"type": "string", "description": "Command name to execute; one of command_name/command required (both only if equal)"},
			"command":      map[string]any{"type": "string", "description": "Alias for command_name; equal value allowed with command_name"},
			"parameters": map[string]any{
				"type":        "object",
				"description": "Optional JSON object of target args; absent/null/\"\" = {}; extra top-level keys rejected",
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap (default 32768, max 1048576; 0 = default)",
			},
			"timeoutMs": map[string]any{
				"type":        "integer",
				"description": "Optional: timeout in ms (1000..600000); 0/absent = set requestTimeout",
			},
			"envelope": map[string]any{
				"type":        "boolean",
				"description": "Optional: stable envelope {ok, server, command, ms, text, data, truncated, error?} in structuredContent + content[0].text",
			},
		}, "server"),
	}, m.invokeCommand)
	s.AddTool(&mcp.Tool{
		Name:        "invoke_many",
		Title:       "Invoke commands in batch",
		Annotations: toolAnnotations("Invoke commands in batch", false),
		Description: "Execute up to 8 independent downstream calls in one batch (1..8; 0 or >8 => isError:true plain text); not read-only and no rollback (annotations conservative: destructive/non-idempotent); effects depend on each call. Use for 2..8 independent calls; NOT: one call or ordered chains -> invoke_command (batch results never unwrap FastMCP and have no envelope).\n" +
			"Inputs: calls[] of {server (required; name or <set>/<server>), command_name (or alias command), parameters (JSON object; absent/null/\"\"={}), timeoutMs (1000..600000; 0/absent = set requestTimeout; budget includes resolveServer)}; maxBytes top-level only (per-element cap; default 32768, max 1048576). Any unknown key in an element (including envelope/maxBytes) rejects the whole batch isError:true BEFORE any call; per-element preflight failures (unknown params, types, policy, quarantine(state), closed server) return ok:false + masked error while other calls still run. Fields: ok, server, command_name, result (unpacked no-envelope form: structuredContent object as-is incl _mcprig_truncated, single text item string, whole CallToolResult for policy/quarantine/0 or 2+ content items/non-text; FastMCP {result:...} NOT unwrapped), error? (upstream isError:true => ok:false + error; policy/quarantine keep result + error), ms, timeout_ms?. Up to 4 concurrent calls per server share a session (a parallel call with small timeoutMs can drop it for neighbors); a failed call does not cancel the rest.\n" +
			"Raw MCP: JSON array in content[0].text, no structuredContent; batch _meta.timeoutMs only when requestTimeout>0; whole batch cut at 1 MiB (maxAllowedBytes), text cut with marker/spill. Code Mode (execute, tools.mcprig.invoke_many): r = bare array [{ok,server,command_name,result,error?,ms,timeout_ms?}] (no _meta); partial failure isError:false (check item.ok); all failed => isError:true, thrown as JS Error with e.message = JSON array of elements (use parseMcpCatch: form batch, items).\n" +
			"Errors: invalid args/extra keys are isError:true plain text; local refusals recorded in stats/raw (client cancel not recorded).",
		InputSchema: objectSchema(map[string]any{
			"calls": map[string]any{
				"type":        "array",
				"description": "Calls to run independently (at most 8, at least 1; up to 4 per server concurrently): server, command_name or command, optional parameters/timeoutMs",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"server":       map[string]any{"type": "string", "description": "Server name or <set>/<server>; required"},
						"command_name": map[string]any{"type": "string", "description": "Command name to execute (as returned by list_commands); at least one of command_name or command required, equal values allowed together"},
						"command":      map[string]any{"type": "string", "description": "Alias for command_name; list_commands returns the name in the command field; equal to command_name allowed together, differing values error"},
						"parameters": map[string]any{
							"type":        "object",
							"description": "Optional JSON object of target args; absent/null/\"\" = {}; extra keys rejected",
						},
						"timeoutMs": map[string]any{
							"type":        "integer",
							"description": "Optional: timeout ms (1000..600000); 0/absent = set requestTimeout; budget includes resolveServer",
						},
					},
					"required": []string{"server"},
				},
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: per-element cap (default 32768, max 1048576; 0 = default); whole batch capped at 1 MiB",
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
