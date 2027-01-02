package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/healthconst"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/stats"
)

const (
	// maxPages stops a server that keeps handing out cursors.
	maxPages = 20
	// maxProbes caps concurrent status probes in one list_servers call.
	maxProbes = 8
	// invokeRetryDelay is the pause before repeating an invoke whose request
	// provably never reached the upstream (dial or transport write failed).
	invokeRetryDelay = 250 * time.Millisecond
	// maxRefusalServerBytes и maxRefusalToolBytes ограничивают поля server и
	// tool локального отказа до скраба секретов и записи в статистику.
	maxRefusalServerBytes = 256
	maxRefusalToolBytes   = 512
)

// Variables, not constants: a test of the hung-connect paths cannot spend 30
// seconds per case. Nothing writes them outside tests.
var (
	// connectTimeout bounds one connect+initialize: без дедлайна зависший
	// апстрим навсегда занимал бы c.try, и сервер считался бы живым.
	connectTimeout = 30 * time.Second
	// closeWait bounds how long Close waits for an in-flight connect.
	closeWait = 5 * time.Second
	// oauthConnectTimeout is the budget for a server whose first connect may
	// wait for a human: the SDK blocks the same dial while the browser hands
	// over the authorization code (up to 5 minutes).
	oauthConnectTimeout = 6 * time.Minute
	// slotWaitTimeout bounds the wait for a downstream slot when neither
	// timeoutMs nor requestTimeout bounds the call. Once started, a call
	// without a limit still runs to its own completion.
	slotWaitTimeout = 30 * time.Second
)

// probeSlots bounds how many servers one list_servers probes at once.
var probeSlots = make(chan struct{}, maxProbes)

// dialer opens one downstream session. Tests point it at in-memory transports.
type dialer func(context.Context, *config.Server) (*mcp.ClientSession, error)

type entry struct {
	// srv меняется на перезагрузке конфига: указатель подменяется целиком,
	// поэтому читатель под замком не бывает и видит либо старый сервер, либо
	// новый, но не половину правки. Конфиг сервера неизменяем после Load.
	srv atomic.Pointer[config.Server]

	conn conn

	// secrets — неизменяемый снимок статических секретов и привязки к OAuth:
	// Reload публикует его целиком, а secretList читает без блокировки.
	secrets atomic.Pointer[entrySecrets]
	// tokenMu/tokenHistory держат последние поколения OAuth-токенов: вызов,
	// начатый до refresh, может вернуть старый токен уже после его ротации.
	// clientSecrets — история OAuth clientSecret для окна reload коннектора.
	tokenMu       sync.Mutex
	tokenKey      string
	tokenHistory  []oauthTokenPair
	clientSecrets []string

	healthMu sync.Mutex
	health   healthState

	// lastErr — последняя ошибка вызова/инициализации/пробы. Успешный вызов
	// её не очищает: list_servers показывает причину последнего падения.
	// Запись неизменяема и читается под atomic.Pointer без гонок.
	lastErr atomic.Pointer[serverLastError]

	// sandboxNote — причина, по которой запрошенная изоляция не применилась.
	sandboxMu   sync.Mutex
	sandboxNote string

	// tools кэширует tools/list до переподключения: без него каждый
	// list_commands заново обходил все апстримы (порт 205 мс у одного portainer).
	toolsMu sync.Mutex
	tools   []*mcp.Tool

	// initResult — initialize апстрима: по нему видно, что он сам набор.
	initMu     sync.Mutex
	initResult *mcp.InitializeResult

	// nested* — кэш инвентаря вложенного набора: серверы меняются редко, а
	// list_servers не должен спрашивать их на каждый вызов.
	nestedMu    sync.Mutex
	nestedAt    time.Time
	nested      []nestedServer
	nestedErr   string
	nestedErrAt time.Time

	// idleMu закрывает гонку между вызовом и выгрузкой простоя: begin держит
	// его, пока inflight++ не станет виден реперу, а репер под ним же решает,
	// что сервер свободен, и гасит сессию.
	idleMu   sync.Mutex
	inflight int
	// probes — пробы статуса в полёте. Они держат сервер от выгрузки, но не
	// двигают простой: справка не должна оплачивать жизнь процесса.
	probes   int
	lastUsed time.Time
	// unloaded — сессию закрыл репер простоя. Статус и проба читают его, чтобы
	// не поднимать сервер ради справки и не звать его больным.
	unloaded bool
	// retireDone — запись отброшена перезагрузкой: новые вызовы получают
	// errRetired, а сессию закрывают после последнего начатого вызова.
	// Ставит retireSession, забирает последний end.
	retireDone func()
}

// begin отмечает вызов в полёте: такой сервер репер не гасит.
func (e *entry) begin() {
	e.idleMu.Lock()
	e.inflight++
	e.lastUsed = time.Now()
	e.idleMu.Unlock()
}

// end закрывает вызов и сдвигает простой: он считается от последнего ответа,
// а не от начала вызова. Последний вызов отброшенной записи запускает её
// закрытие: посреди начатого вызова сессию не гасят.
func (e *entry) end() {
	e.idleMu.Lock()
	e.inflight--
	e.lastUsed = time.Now()
	done := e.retireDone
	if done != nil && e.inflight == 0 {
		e.retireDone = nil
	} else {
		done = nil
	}
	e.idleMu.Unlock()
	if done != nil {
		done()
	}
}

// beginProbe держит сервер от выгрузки на время пробы, но не сдвигает
// lastUsed: list_servers не должен продлевать жизнь процесса.
func (e *entry) beginProbe() {
	e.idleMu.Lock()
	e.probes++
	e.idleMu.Unlock()
}

func (e *entry) endProbe() {
	e.idleMu.Lock()
	e.probes--
	e.idleMu.Unlock()
}

// unloadIfIdle гасит сессию сервера, который простого́ дольше timeout, и
// возвращает его простой. Занятый сервер и сервер без сессии не трогает.
// Сессию вынимает под idleMu (это не блокирует), а закрывает уже без него:
// Close ждёт ответа апстрима, и держать на нём begin/end соседнего вызова
// нельзя.
func (e *entry) unloadIfIdle(now time.Time, timeout time.Duration) (time.Duration, bool) {
	e.idleMu.Lock()
	idle := now.Sub(e.lastUsed)
	if e.inflight > 0 || e.probes > 0 || idle < timeout || !e.conn.live() {
		e.idleMu.Unlock()
		return 0, false
	}
	e.unloaded = true
	// Кэш инструментов чистим под тем же локом, что и вынимание сессии: иначе
	// соседний вызов успевает поднять сессию и заполнить кэш, а мы его обнулим.
	e.toolsMu.Lock()
	e.tools = nil
	e.toolsMu.Unlock()
	sess := e.conn.take()
	e.idleMu.Unlock()

	if sess != nil {
		e.conn.closeSession("выгрузка по простою", sess)
	}
	return idle, true
}

// markLoaded снимает отметку выгрузки: сессию подняли заново.
func (e *entry) markLoaded() {
	e.idleMu.Lock()
	e.unloaded = false
	e.idleMu.Unlock()
}

// wasUnloaded сообщает, что сервер стоит погашенным после простоя: его статус
// — «выгружен», и проба не должна поднимать его ради справки.
func (e *entry) wasUnloaded() bool {
	e.idleMu.Lock()
	defer e.idleMu.Unlock()
	return e.unloaded
}

// status — строка файла статуса: жив ли сервер и сколько он простоял.
func (e *entry) status(now time.Time) ServerStatus {
	e.idleMu.Lock()
	idle := now.Sub(e.lastUsed)
	e.idleMu.Unlock()
	if idle < 0 {
		idle = 0
	}
	return ServerStatus{Name: e.server().Name, Running: e.conn.live(), IdleMs: idle.Milliseconds()}
}

func (e *entry) cachedTools() []*mcp.Tool {
	e.toolsMu.Lock()
	defer e.toolsMu.Unlock()
	return e.tools
}

// noteInitialize запоминает initialize апстрима при каждом подключении: имя
// сервера отличает вложенный набор от чужого сервера с тем же именем.
func (e *entry) noteInitialize(res *mcp.InitializeResult) {
	if res == nil {
		return
	}
	e.initMu.Lock()
	e.initResult = res
	e.initMu.Unlock()
}

func (e *entry) initializeResult() *mcp.InitializeResult {
	e.initMu.Lock()
	defer e.initMu.Unlock()
	return e.initResult
}

// server is the entry's current server config. Atomic, not locked: the hot path
// calls it per request, and Reload swaps the pointer whole.
func (e *entry) server() *config.Server { return e.srv.Load() }

// newEntry builds an entry with its static secrets taken from the same config.
func newEntry(srv *config.Server) *entry {
	e := &entry{lastUsed: time.Now()}
	e.srv.Store(srv)
	e.setSecrets(nil, nil)
	return e
}

func (m *Manager) newEntry(srv *config.Server, cfg *config.Config) *entry {
	e := newEntry(srv)
	e.setSecrets(m.oauthStore, cfg.OAuthFor(srv))
	e.conn.warn = func(op string, err error) {
		m.log().Warn("закрытие сессии сервера "+e.server().Name+" не удалось: "+op, "err", err)
	}
	return e
}

// setSecrets publishes a fresh immutable secret snapshot built from the
// current server config and the passed (next reload) OAuth block, so a
// metadata reload neither races readers nor accumulates duplicate secrets.
func (e *entry) setSecrets(store *oauth.Store, block *config.OAuth) {
	srv := e.server()
	base := serverSecrets(srv)
	if block != nil && block.ClientSecret != "" {
		base = append(base, block.ClientSecret)
		e.tokenMu.Lock()
		e.rememberClientSecretLocked(block.ClientSecret)
		e.tokenMu.Unlock()
	}
	snap := &entrySecrets{base: base}
	if store != nil && block != nil && !block.Disabled {
		snap.store = store
		snap.key = oauth.Key(srv.Name, srv.URL)
	}
	e.secrets.Store(snap)
}

// findTool returns the named tool, or nil when the list does not have it.
func findTool(tools []*mcp.Tool, name string) *mcp.Tool {
	for _, t := range tools {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// storeTools publishes the tool list only after observe finished the required
// lock update: if the caller's ctx ended while waiting for the file lock, the
// error goes up and the cache stays empty so the next call retries observe.
func (m *Manager) storeTools(ctx context.Context, e *entry, tools []*mcp.Tool) error {
	if err := m.observe(ctx, e, tools); err != nil {
		return err
	}
	e.toolsMu.Lock()
	e.tools = tools
	e.toolsMu.Unlock()
	m.publishSchema()
	return nil
}

// dropSessionIf closes sess when it is still the cached session, together with
// the tool list that came with it. A late failure of a replaced session leaves
// the fresh session alone.
func (m *Manager) dropSessionIf(e *entry, sess *mcp.ClientSession) {
	if !e.conn.resetIf(sess) {
		return
	}
	_ = m.storeTools(context.Background(), e, nil)
}

// retireSession retires an entry a reload dropped. markRetired comes first: a
// call that already holds the stale entry must not dial it again with the old
// config, and retryableCall must not treat the refusal as a dropped connection.
// A started call is not interrupted: the session closes after the last one
// ends, so the tool runs to its own deadline and its outcome reaches the
// journal. With no calls in flight (a cancelled connect included) close now.
func (m *Manager) retireSession(e *entry) {
	e.conn.markRetired()
	_ = m.storeTools(context.Background(), e, nil)
	e.idleMu.Lock()
	pending := e.inflight > 0
	if pending {
		e.retireDone = func() { m.closeRetired(e) }
	}
	e.idleMu.Unlock()
	if !pending {
		m.closeRetired(e)
	}
}

// closeRetired closes a dropped entry's session in the background: a graceful
// close waits closeGrace, and neither the reload answer nor the last call's
// return should pay for it. Manager.Close waits for these closers (m.closing),
// so a test process does not end with one still running.
func (m *Manager) closeRetired(e *entry) {
	go func() {
		defer m.closing.Done()
		if err := e.conn.close(); err != nil && e.conn.warn != nil {
			e.conn.warn("отложенное закрытие", err)
		}
		m.mu.Lock()
		for i, x := range m.retired {
			if x == e {
				m.retired = append(m.retired[:i], m.retired[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	}()
}

// healthState is one cached probe result.
type healthState struct {
	at      time.Time
	ok      bool
	errText string
}

type serverInfo struct {
	Name string `json:"name"`
	// Description присутствует всегда: пустое описание заменяется на hint,
	// а если пуст и hint — остаётся пустой строкой.
	Description string `json:"description"`
	Type        string `json:"type"`
	Enabled     bool   `json:"enabled"`
	// Healthy — null, когда исход неизвестен (unknown=true); true/false после
	// проверки. Матрица состояний — в server_health.go.
	Healthy *bool `json:"healthy"`
	// Unknown — true ровно когда Healthy == nil.
	Unknown bool `json:"unknown,omitempty"`
	// State — "ready" | "error" | "unknown" | "unloaded", всегда присутствует.
	State string   `json:"state"`
	Error string   `json:"error,omitempty"`
	Tags  []string `json:"tags,omitempty"`
	// Isolation — "bwrap", когда песочница применена, и "без изоляции: …",
	// когда она запрошена, но недоступна. Пусто — сервер без песочницы.
	Isolation string `json:"isolation,omitempty"`
	// URL — адрес remote-сервера, Command — первое слово команды stdio:
	// без них в списке не видно, куда сервер ходит. Секреты маскируются.
	URL     string `json:"url,omitempty"`
	Command string `json:"command,omitempty"`
	// Tools — объявленный каталог (0, если кэш пуст), Visible — что из него
	// видит этот ключ; Visible выводится только когда профиль или правила
	// его урезали.
	Tools   int `json:"tools"`
	Visible int `json:"visible,omitempty"`
	// Approval — "quarantine": набор сверяет дескрипторы с одобренными.
	// В JSON строки не выводится: режим карантина несёт approval_mode ответа.
	Approval string `json:"-"`
	// Hint — для чего сервер и с чего начать: своя строка из конфига набора
	// или встроенная по имени; пусто — сервер незнаком.
	Hint string `json:"hint,omitempty"`
	// Kind — "set": апстрим сам набор mcprig. Chain — его включённые серверы:
	// число tools у такой строки — только свои meta-инструменты, дерево даёт chain.
	Kind  string   `json:"kind,omitempty"`
	Chain []string `json:"chain,omitempty"`
	// Parent и Depth — только в развёрнутом дереве list_servers({"server": …}).
	Parent string `json:"parent,omitempty"`
	Depth  int    `json:"depth,omitempty"`
	// LastError — последняя ошибка вызова/инициализации/пробы, одна строка
	// не длиннее ~500 символов и с маской секретов всего набора.
	LastError   string `json:"last_error,omitempty"`
	LastErrorAt string `json:"last_error_at,omitempty"`
}

func (m *Manager) listServers(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in listServersInput
	if err := strictArgs(req, &in, "", "filter", "server", "probe", "depth"); err != nil {
		return errResult(err)
	}
	depth, err := nestedDepth(in.Depth)
	if err != nil {
		return errResult(err)
	}
	if in.Server != "" {
		if in.Filter != "" {
			return errResult(errors.New("укажите filter или server, но не оба"))
		}
		return m.expandServers(ctx, in, depth)
	}
	// probe:false — не проверять здоровье детей: list_servers вложенного
	// набора зовут за деревом, а не за чужими пробами.
	probe := true
	if in.Probe != nil {
		probe = *in.Probe
	}
	// Filtering happens before any probe: a narrow filter must not dial the set.
	targets := m.allEntries()
	if filter := strings.ToLower(in.Filter); filter != "" {
		kept := make([]*entry, 0, len(targets))
		for _, e := range targets {
			if matches(e.server(), filter) {
				kept = append(kept, e)
			}
		}
		targets = kept
	}
	out := struct {
		Servers      []serverInfo `json:"servers"`
		Version      string       `json:"version"`
		ApprovalMode string       `json:"approval_mode,omitempty"`
	}{Servers: make([]serverInfo, len(targets)), Version: m.version, ApprovalMode: approvalMode(m.LockPath)}
	profileName, profile := callerProfile(ctx, m.config())
	chainErrors := map[string]string{}
	var chainMu sync.Mutex

	var wg sync.WaitGroup
	for i, e := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			srv := e.server()
			healthy, errText, unknown := true, "", false
			var state string
			switch {
			case srv.ConfigError != "":
				// Сломанный конфиг виден и у погашенного сервера: иначе
				// list_servers вечно показывал бы зелёный статус.
				healthy, errText, state = false, srv.ConfigError, healthError
			case !srv.Enabled:
				// Выключенный сервер не опрашивается, но конфиг валиден.
				state = healthReady
			case !probe:
				// Здоровье не проверяли: исход неизвестен, healthy:null.
				state, unknown = healthUnknown, true
			case e.wasUnloaded():
				// Выгруженный по простою сервер не диалуем ради справки:
				// справка не стоит поднятого процесса. Живость неизвестна.
				state, unknown = healthUnloaded, true
			default:
				ok, text, unk := m.status(ctx, e)
				errText = text
				switch {
				case unk:
					state, unknown = healthUnknown, true
				case ok:
					state = healthReady
				default:
					state, healthy = healthError, false
				}
			}
			var healthyPtr *bool
			if !unknown {
				healthyPtr = &healthy
			}
			// Маска по секретам всего набора: ошибка одного сервера может
			// повторить ключ другого, а list_servers не проходит общий скраб.
			secrets := m.allSecrets()
			desc := config.ScrubSecrets(srv.Description, secrets)
			hint := config.ScrubSecrets(serverHint(srv), secrets)
			if desc == "" {
				desc = hint
			}
			row := serverInfo{
				Name:        config.ScrubSecrets(srv.Name, secrets),
				Description: desc,
				Type:        transportType(srv),
				Enabled:     srv.Enabled,
				Healthy:     healthyPtr,
				Unknown:     unknown,
				State:       state,
				// Текст пробы, имя и описание повторяют ключ апстрима так же
				// охотно, как ответ вызова: наружу — только маска.
				Error:     config.ScrubSecrets(errText, secrets),
				Tags:      scrubStringSlice(srv.Tags, secrets),
				Isolation: config.ScrubSecrets(e.isolationNote(), secrets),
				URL:       config.ScrubSecrets(srv.URL, secrets),
				Command:   config.ScrubSecrets(commandWord(srv), secrets),
				Approval:  approvalMode(m.LockPath),
				Hint:      hint,
			}
			if lastText, lastAt := e.lastError(); lastText != "" {
				row.LastError = formatLastError(lastText, secrets)
				if row.LastError != "" {
					row.LastErrorAt = lastAt.UTC().Format(time.RFC3339)
				}
			}
			out.Servers[i] = row
			// Счётчики — только по уже прочитанному каталогу: list_servers не
			// поднимает апстрим ради цифры.
			if cached := e.cachedTools(); cached != nil {
				out.Servers[i].Tools = len(cached)
				if visible := m.visibleTools(srv.Name, profileName, profile, cached); visible != len(cached) {
					out.Servers[i].Visible = visible
				}
			}
			if srv.ConfigError != "" || !srv.Enabled {
				return
			}
			// Вложенный набор виден и без диала, если сервер уже отвечал:
			// дерево — best-effort, его провал не портит строку.
			kind, chain, chainErr := m.nestedInfo(ctx, e)
			if kind == "" {
				return
			}
			out.Servers[i].Kind = kind
			out.Servers[i].Chain = scrubStringSlice(chain, secrets)
			if out.Servers[i].Hint == "" {
				out.Servers[i].Hint = config.ScrubSecrets(nestedHint(srv.Name), secrets)
			}
			if out.Servers[i].Description == "" {
				out.Servers[i].Description = out.Servers[i].Hint
			}
			if chainErr != "" {
				// Текст ошибки набора повторяет ключ его апстрима: наружу — маска
				// по свежему снимку (nestedInfo мог обновить OAuth-токен).
				chainMu.Lock()
				chainErrors[srv.Name] = config.ScrubSecrets(chainErr, m.allSecrets())
				chainMu.Unlock()
			}
		}()
	}
	wg.Wait()
	if depth >= 2 {
		// Дети вложенных наборов идут следом за верхними строками: верхний
		// ответ остаётся прежним, дерево — добавкой. Плоский depth — число
		// уровней ниже списка, а не число хопов: depth:2 — прямые дети
		// верхних наборов, без внуков.
		hops := depth - 1
		for i, e := range targets {
			if out.Servers[i].Kind != "set" {
				continue
			}
			// Дерево глубже первого уровня требует живых детей: по одному
			// list_servers их набор не отличит от обычного сервера.
			rows, err := m.nestedRows(ctx, e, "", probe, hops, 2)
			out.Servers = append(out.Servers, rows...)
			if err != nil {
				chainMu.Lock()
				chainErrors[e.server().Name] = config.ScrubSecrets(err.Error(), m.allSecrets())
				chainMu.Unlock()
			}
		}
	}
	res, err := jsonResult(out)
	if err != nil {
		return res, err
	}
	if len(chainErrors) > 0 {
		res.Meta = mcp.Meta{"chainError": chainErrors}
	}
	return res, nil
}

// expandServers разворачивает один вложенный набор (или путь внутри него) в
// дерево: строки детей с путевыми именами, parent и depth.
func (m *Manager) expandServers(ctx context.Context, in listServersInput, depth int) (*mcp.CallToolResult, error) {
	e, rest, err := m.resolveServer(ctx, in.Server)
	if err != nil {
		return errResult(errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
	}
	if rest == "" && !e.isSet() {
		// Точное имя резолвится без диала: набор мог ещё ни разу не ответить.
		// Читаем каталог — он и отличает набор от чужого сервера с тем же именем.
		if _, err := m.serverTools(ctx, e.server().Name); err != nil {
			return errResult(errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
		}
	}
	if rest == "" && !e.isSet() {
		return errResult(fmt.Errorf("сервер %q не вложенный набор: своих серверов у него нет; его инструменты — list_commands {\"server\": %q}", in.Server, in.Server))
	}
	probe := true
	if in.Probe != nil {
		probe = *in.Probe
	}
	rows, err := m.nestedRows(ctx, e, rest, probe, depth, 1)
	if err != nil && rows == nil {
		return errResult(err)
	}
	res, jerr := jsonResult(serversView{Servers: rows, Version: m.version, ApprovalMode: approvalMode(m.LockPath)})
	if jerr != nil || err == nil {
		return res, jerr
	}
	res.Meta = mcp.Meta{"chainError": map[string]string{e.server().Name: config.ScrubSecrets(err.Error(), m.allSecrets())}}
	return res, nil
}

// commandWord — первое слово команды stdio: полный argv повторяет флаги и
// пути, а для списка хватает исполнителя.
func commandWord(srv *config.Server) string {
	if len(srv.Command) == 0 {
		return ""
	}
	return config.ScrubSecrets(srv.Command[0], srv.Secrets())
}

// approvalMode names whether the set demands approved descriptors.
func approvalMode(lockPath string) string {
	if lockPath == "" {
		return ""
	}
	return "quarantine"
}

// visibleTools counts the catalog this key actually sees: the same profile and
// permissions list_commands applies.
func (m *Manager) visibleTools(name, profileName string, profile *config.Profile, tools []*mcp.Tool) int {
	cmds := make([]commandInfo, 0, len(tools))
	for _, tool := range tools {
		cmds = append(cmds, commandInfo{Server: name, Name: tool.Name})
	}
	return len(m.catalogPermissionsPath(profileCommands(profileName, profile, cmds)))
}

// matches reports whether name, description or a tag carries the filter.
func matches(srv *config.Server, lowerFilter string) bool {
	haystack := srv.Name + " " + srv.Description + " " + strings.Join(srv.Tags, " ")
	return strings.Contains(strings.ToLower(haystack), lowerFilter)
}

// status reports health from the TTL cache or one bounded probe. A server
// switched off on purpose is not unhealthy: nothing is dialed for it. Третий
// результат — unknown: проба не началась, исхода нет ни в кэше, ни из сокета.
func (m *Manager) status(ctx context.Context, e *entry) (bool, string, bool) {
	srv := e.server()
	if srv.ConfigError != "" {
		return false, srv.ConfigError, false
	}
	if !srv.Enabled {
		return true, "", false
	}
	e.healthMu.Lock()
	h := e.health
	e.healthMu.Unlock()
	if !h.at.IsZero() && time.Since(h.at) < healthconst.TTL {
		return h.ok, h.errText, false
	}

	var ok bool
	var errText string
	err := m.probe(ctx, e)
	if errors.Is(err, errProbeSkipped) {
		// Исход неизвестен (проба не началась) — не кэшируем и не считаем больным.
		return true, "", true
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		// Отмена клиентом — не исход пробы: ушедший запрос не должен
		// оставлять сервер «больным» на весь healthTTL.
		return true, "", true
	}
	if err != nil {
		errText = err.Error()
		m.noteEntryError(e, errText)
	} else {
		ok = true
	}
	e.healthMu.Lock()
	e.health = healthState{at: time.Now(), ok: ok, errText: errText}
	e.healthMu.Unlock()
	return ok, errText, false
}

// probe connects within healthconst.Timeout so one hung server cannot stall a list.
// begin/end держат сервер занятым на время пробы: репер простоя не должен
// выдернуть сессию из-под проверки.
func (m *Manager) probe(ctx context.Context, e *entry) error {
	probeCtx, cancel := context.WithTimeout(ctx, healthconst.Timeout)
	defer cancel()
	select {
	case probeSlots <- struct{}{}:
		defer func() { <-probeSlots }()
	case <-probeCtx.Done():
		return fmt.Errorf("%w: %w", errProbeSkipped, probeCtx.Err())
	}
	e.beginProbe()
	defer e.endProbe()
	if e.wasUnloaded() {
		// Репер погасил сервер, пока проба ждала слот: справка не поднимает
		// его заново, исход остаётся неизвестным.
		return fmt.Errorf("%w: сервер выгружен по простою", errProbeSkipped)
	}
	e.recordTokens()
	sess, err := e.conn.session(probeCtx, m.dialFor(e.server()), connectDeadline(e.server()))
	if err != nil {
		return err
	}
	if e.conn.cachedDead() {
		// Сессия закрыта, а conn всё ещё отдаёт её как живую: без выброса
		// проба показывала бы зелёный статус вечно. Следующий вызов наберёт
		// новую.
		m.dropSessionIf(e, sess)
		return fmt.Errorf("%s: сессия закрыта", e.server().Name)
	}
	// Проба идёт мимо dialSession: без этой записи list_servers не узнал бы
	// вложенный набор, пока до него не дотронется инструментальный вызов.
	e.noteInitialize(sess.InitializeResult())
	e.markLoaded()
	return nil
}

// refusalTarget names the call a local refusal belongs to: the parsed fields
// when they are there, otherwise the meta-tool the client was calling.
func refusalTarget(in invokeCommandInput) (string, string) {
	server, tool := in.Server, in.CommandName
	if server == "" {
		server = "mcprig"
	}
	if tool == "" {
		tool = "invoke_command"
	}
	return server, tool
}

// maxRefusalScanBytes — потолок безопасного префикса label/msg до скана
// секретов: гигантские строки клиента не должны сканироваться целиком.
const maxRefusalScanBytes = 8192

// minPartialSecretPrefix — минимальная длина хвостового префикса секрета,
// который нельзя оставить после разреза. ScrubSecrets матчит секреты от 4 байт,
// поэтому 5–7-байтный секрет уже маскируется целиком, а его префикс — нет.
const minPartialSecretPrefix = 4

// cutRefusalPrefix keeps the first limit bytes of s on a rune boundary.
// Управляющие символы не удаляются: CleanLabel идёт только после скраба.
func cutRefusalPrefix(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	return cutRunes(s, limit)
}

// trimPartialSecretSuffix отрезает с конца s хвостовой префикс секрета
// (от minPartialSecretPrefix байт, строго короче самого секрета), чтобы разрез
// перед скрабом не оставил половинку секрета, которую ScrubSecrets уже не
// найдёт. Полные секреты остаются на месте — их замаскирует ScrubSecrets.
func trimPartialSecretSuffix(s string, secrets []string) string {
	for {
		best := 0
		for _, secret := range secrets {
			if len(secret) <= minPartialSecretPrefix {
				continue
			}
			maxK := len(secret) - 1
			if maxK > len(s) {
				maxK = len(s)
			}
			for k := maxK; k >= minPartialSecretPrefix; k-- {
				if k > best && strings.HasSuffix(s, secret[:k]) {
					best = k
					break
				}
			}
		}
		if best == 0 {
			return s
		}
		s = cutRunes(s, len(s)-best)
	}
}

// boundRefusalPrefix режет s до limit байт до скана секретов; короткая строка
// возвращается как есть, без trim.
func boundRefusalPrefix(s string, limit int, secrets []string) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	return trimPartialSecretSuffix(cutRefusalPrefix(s, limit), secrets)
}

// boundRefusalMsg режет текст отказа до limit байт до скана секретов: по
// границе рун, с многоточием и trim хвостовой половинки секрета перед ним.
func boundRefusalMsg(msg string, limit int, secrets []string) string {
	if limit <= 0 || len(msg) <= limit {
		return msg
	}
	const ellipsis = "…"
	if limit <= len(ellipsis) {
		return cutRunes(msg, limit)
	}
	head := cutRefusalPrefix(msg, limit-len(ellipsis))
	head = trimPartialSecretSuffix(head, secrets)
	return head + ellipsis
}

// recordLocalRefusal writes one refusal that stopped before the upstream call.
// The reason is a stable prefix; the cause and the names are masked, because a
// tool name can carry a secret too.
func (m *Manager) recordLocalRefusal(ctx context.Context, label, server, tool string, start time.Time, reason string, cause error) {
	if m.Stats == nil || stats.ServiceCall(ctx) {
		return
	}
	// Гигантские строки клиента отсекаются до скана секретов: секреты не
	// должны сканировать многомиллионные label/msg/server/tool. label/msg
	// режутся безопасным префиксом (не CleanLabel) — контролы убираются уже
	// после маскирования, а trim не даёт разрезу оставить половинку секрета.
	if len(server) > maxRefusalServerBytes {
		server = "<слишком длинный>"
	}
	if len(tool) > maxRefusalToolBytes {
		tool = "<слишком длинный>"
	}
	secrets := m.allSecrets()
	label = boundRefusalPrefix(label, maxRefusalScanBytes, secrets)
	msg := reason
	if cause != nil {
		msg = cause.Error()
	}
	msg = boundRefusalMsg(msg, maxRefusalScanBytes, secrets)
	msg = config.ScrubSecrets(msg, secrets)
	server = config.ScrubSecrets(server, secrets)
	tool = config.ScrubSecrets(tool, secrets)
	label = config.ScrubSecrets(label, secrets)
	server = stats.CleanLabel(server)
	tool = stats.CleanLabel(tool)
	label = stats.CleanLabel(label)
	m.Stats.Record(label, server, tool, time.Since(start), errors.New(reason+": "+msg))
}

func (m *Manager) invokeCommand(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, err error) {
	start := time.Now()
	label := labelOf(ctx, req)
	var in invokeCommandInput
	refuse := func(reason string, cause error) (*mcp.CallToolResult, error) {
		srvName, toolName := refusalTarget(in)
		m.recordLocalRefusal(ctx, label, srvName, toolName, start, reason, cause)
		if reason == "timeout" || reason == "slot_timeout" {
			return m.timeoutErrorResult(cause, in.TimeoutMs), nil
		}
		return errResult(cause)
	}
	// Разбор и ранняя валидация аргументов могли успеть частично заполнить
	// in: метки записи — сам meta-tool, независимо от распарсенных полей.
	earlyRefuse := func(reason string, cause error) (*mcp.CallToolResult, error) {
		m.recordLocalRefusal(ctx, label, "mcprig", "invoke_command", start, reason, cause)
		return errResult(cause)
	}
	if err := strictArgs(req, &in, "аргументы инструмента кладутся в parameters", "server", "command_name", "command", "parameters", "maxBytes", "timeoutMs", "envelope"); err != nil {
		return earlyRefuse("strict_args", err)
	}
	if in.CommandName == "" {
		in.CommandName = in.Command
	}
	// Длина входа проверяется до envelope-defer, ранних отказов и скраба
	// секретов: длинная строка клиента не должна ни сканироваться секретами,
	// ни эхом попадать в envelope/статистику. Оба поля — независимо.
	tooLongServer := len(in.Server) > maxRefusalServerBytes
	tooLongTool := len(in.CommandName) > maxRefusalToolBytes
	if tooLongServer {
		in.Server = "<слишком длинный>"
	}
	if tooLongTool {
		in.CommandName = "<слишком длинный>"
	}
	wantEnv, err := wantEnvelope(req.Params.Arguments)
	if err != nil {
		return earlyRefuse("strict_args", err)
	}
	// original держит ответ до усечения: конверт считает вложения и
	// non_text_blocks по исходному результату, а не по обрезанному проводу.
	var original *mcp.CallToolResult
	var stages invokeStages
	if wantEnv {
		defer func() {
			secrets := m.allSecrets()
			srv := config.ScrubSecrets(in.Server, secrets)
			cmd := config.ScrubSecrets(in.CommandName, secrets)
			res = m.envelopeResultStages(srv, cmd, start, stages, res, original, err)
		}()
	}
	if tooLongServer {
		return earlyRefuse("invalid_args", errors.New("server слишком длинный (максимум 256 байт)"))
	}
	if tooLongTool {
		return earlyRefuse("invalid_args", errors.New("command_name слишком длинный (максимум 512 байт)"))
	}
	if in.Command != "" && in.Command != in.CommandName {
		return earlyRefuse("invalid_args", errors.New("command и command_name должны совпадать"))
	}
	if in.Server == "" {
		return earlyRefuse("invalid_args", errors.New("server обязателен"))
	}
	if in.CommandName == "" {
		return earlyRefuse("invalid_args", errors.New("укажите command_name (или command)"))
	}
	maxBytes, err := resolveMaxBytes(in.MaxBytes)
	if err != nil {
		return earlyRefuse("invalid_args", err)
	}
	if err := checkTimeoutMs(in.TimeoutMs); err != nil {
		return earlyRefuse("invalid_args", err)
	}
	// Спан — до разрешения пути: имя в нём ровно то, что запросил агент.
	if span := spanOf(ctx); span != nil {
		span.SetAttributes(
			attribute.String("mcp.server.name", in.Server),
			attribute.String("mcp.command.name", in.CommandName),
		)
	}
	// Бюджет вызова действует на всю его подготовку, а не только на сам
	// апстрим: разрешение пути (чтение каталога корня набора), чтение
	// каталога и ожидание слота тоже его тратят.
	callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs)
	defer cancel()
	e, rest, err := m.resolveServer(callCtx, in.Server)
	if err != nil {
		if budgetExpired(callCtx, err) {
			return refuse("timeout", m.callTimeoutError(callCtx, in.TimeoutMs, in.Server, in.CommandName))
		}
		if errors.Is(err, context.Canceled) || callCtx.Err() == context.Canceled {
			// Клиент оборвал запрос сам: это не отказ каталога/сервера.
			return errResult(errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
		}
		reason := "unknown_server"
		var rk *resolveKindError
		if errors.As(err, &rk) {
			reason = rk.reason
		}
		return refuse(reason, errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
	}
	if rest != "" {
		return m.invokeNestedAt(ctx, callCtx, req, e, rest, in, maxBytes, start, &original, &stages)
	}
	// Снимок конфига сервера на весь вызов: если перезагрузка подменит его
	// посередине, вызов дорабатывает по снимку, а не смешивает два конфига.
	srv := e.server()
	if !usable(srv) {
		secrets := append(append([]string{}, e.secretList()...), m.allSecrets()...)
		return refuse("server_unavailable", errors.New(config.ScrubSecrets(serverProblem(srv).Error(), secrets)))
	}
	if message, denied := m.gate(callCtx, srv.Name, in.CommandName, srv.Permissions); denied {
		m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, "policy_denied", errors.New(message))
		return blockedResult(srv.Name, in.CommandName, message), nil
	}
	// Каталог нужен до вызова: по нему сверяется карантин и отбивается
	// неизвестное имя. Пустой кэш его не отменяет — см. toolForCall.
	tool, err := m.toolForCall(callCtx, e, srv, in.CommandName)
	if err != nil {
		if budgetExpired(callCtx, err) {
			timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, srv.Name, in.CommandName)
			m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, "timeout", timeoutErr)
			return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
		}
		if errors.Is(err, context.Canceled) || callCtx.Err() == context.Canceled {
			// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
			return errResult(errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
		}
		reason := "tool_catalog"
		if strings.HasPrefix(err.Error(), "неизвестный инструмент ") {
			reason = "unknown_tool"
		}
		scrubbed := errors.New(config.ScrubSecrets(err.Error(), m.allSecrets()))
		m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, reason, scrubbed)
		return errResult(scrubbed)
	}
	// Карантин — после политики и профиля, но до вызова вниз: изменившийся
	// дескриптор не должен дойти до апстрима без одобрения человека.
	if tool != nil {
		if message, changed := m.quarantine(srv.Name, tool); changed {
			m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, "quarantine", errors.New(message))
			return quarantineResult(message), nil
		}
	}

	args, err := parametersOf(in.Parameters)
	if err != nil {
		return refuse("invalid_args", err)
	}
	// Готовность до апстрима: недостающий обязательный параметр — самый
	// частый отказ, и он чинится одним повтором, если ответ называет поле и
	// несёт готовый вызов. Схема есть только у известного каталога — без него
	// проверять не по чему.
	if err := preflightError(srv.Name, in.CommandName, inputSchemaOf(tool), in.Parameters); err != nil {
		return refuse("preflight", errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
	}
	if err := m.checkToolOutMarkerBudget(callCtx, maxBytes); err != nil {
		return refuse("invalid_args", err)
	}
	// Лимит — после локальных проверок: отказ по аргументам или политике не
	// должен съедать бюджет ключа, а до апстрима он всё равно не доходит.
	if err := m.throttle(callCtx, srv.Name, in.CommandName); err != nil {
		return refuse("rate_limit", err)
	}
	// Тот же слот, что у invoke_many: без него один клиент держит у апстрима
	// столько одновременных вызовов, сколько пришлёт, и топит его вместе с
	// соседями. Ожидание уважает ctx и ограничено сверху при requestTimeout 0.
	slot := m.slots.get(srv.Name)
	waitCtx, waitCancel := slotWaitCtx(callCtx)
	select {
	case slot <- struct{}{}:
		waitCancel()
		defer func() { <-slot }()
		if callCtx.Err() == context.DeadlineExceeded {
			// Слот достался одновременно с истечением бюджета: вызов не
			// отправляем, слот освобождает defer выше.
			timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, srv.Name, in.CommandName)
			m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, "timeout", timeoutErr)
			return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
		}
	case <-waitCtx.Done():
		werr := waitCtx.Err()
		waitCancel()
		if errors.Is(werr, context.Canceled) {
			// Клиент отменил ожидание слота: это не slot_timeout и не пишется.
			return errResult(werr)
		}
		return refuse("slot_timeout", fmt.Errorf("нет свободного слота для %s/%s: %w", srv.Name, in.CommandName, werr))
	}
	upstreamStart := time.Now()
	res, err = m.callWithRetry(callCtx, label, e, in.CommandName, args)
	stages = invokeStages{upstreamStart: upstreamStart, upstreamDur: time.Since(upstreamStart)}
	if err != nil {
		if budgetExpired(callCtx, err) {
			// Начатый вызов уже записан (startedError); несостоявшийся dial
			// callWithRetry не писал — бюджетный таймаут пишем один раз.
			if !recordsOutcome(res, err) {
				timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, srv.Name, in.CommandName)
				m.recordLocalRefusal(ctx, label, srv.Name, in.CommandName, start, "timeout", timeoutErr)
				return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
			}
			return m.callTimeoutResult(callCtx, in.TimeoutMs, srv.Name, in.CommandName), nil
		}
		if startedTimeout(err) {
			return m.callTimeoutResult(callCtx, in.TimeoutMs, srv.Name, in.CommandName), nil
		}
		return errResult(err)
	}
	if res == nil {
		return res, nil
	}
	original = res
	res, err = m.truncateResult(callCtx, res, maxBytes)
	if err != nil {
		return res, err
	}
	// Фактический предел — в _meta: с ним агент сравнивает время ответа, а
	// при своём timeoutMs таймаут набора был бы неверной догадкой.
	return withTimeoutMeta(res, m.callTimeoutMs(in.TimeoutMs)), nil
}

// invokeNested runs invoke_command along a path inside a nested set. The outer
// level owns policy, quarantine, the rate bucket and the physical slot; the
// inner set re-checks its own rules and is called without a retry.
func (m *Manager) invokeNested(ctx context.Context, req *mcp.CallToolRequest, e *entry, rest string, in invokeCommandInput, maxBytes int) (*mcp.CallToolResult, error) {
	callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs)
	defer cancel()
	return m.invokeNestedAt(ctx, callCtx, req, e, rest, in, maxBytes, time.Now(), nil, nil)
}

func (m *Manager) invokeNestedAt(ctx, callCtx context.Context, req *mcp.CallToolRequest, e *entry, rest string, in invokeCommandInput, maxBytes int, start time.Time, original **mcp.CallToolResult, stages *invokeStages) (*mcp.CallToolResult, error) {
	label := labelOf(ctx, req)
	full := e.server().Name + "/" + rest
	tool := in.CommandName
	srv := e.server()
	refuse := func(reason string, cause error) (*mcp.CallToolResult, error) {
		m.recordLocalRefusal(ctx, label, full, tool, start, reason, cause)
		if reason == "timeout" || reason == "slot_timeout" {
			return m.timeoutErrorResult(cause, in.TimeoutMs), nil
		}
		return errResult(cause)
	}
	if !usable(srv) {
		secrets := append(append([]string{}, e.secretList()...), m.allSecrets()...)
		return refuse("server_unavailable", errors.New(config.ScrubSecrets(serverProblem(srv).Error(), secrets)))
	}
	// Два слоя прав до соединения с вложенным набором: серверные правила
	// корня видят "<rest>/<tool>", глобальные и профиль — полный путь.
	if message, denied := m.gatePath(callCtx, e, rest, tool, srv.Permissions); denied {
		m.recordLocalRefusal(ctx, label, full, tool, start, "policy_denied", errors.New(message))
		return blockedResult(full, tool, message), nil
	}
	// Дескриптор тянется только при включённом карантине: он и есть его
	// предмет. Первое появление одобряется записью в замок, изменение —
	// отказ с путевым именем.
	var descriptor *mcp.Tool
	var err error
	if m.LockPath != "" {
		descriptor, err = m.nestedTool(callCtx, e, rest, tool)
		if err != nil {
			if budgetExpired(callCtx, err) {
				timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, full, tool)
				m.recordLocalRefusal(ctx, label, full, tool, start, "timeout", timeoutErr)
				return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
			}
			wrapped := errors.New(config.ScrubSecrets(fmt.Sprintf("%s/%s: %v", full, tool, err), m.allSecrets()))
			if errors.Is(err, context.Canceled) || callCtx.Err() == context.Canceled {
				// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
				return errResult(wrapped)
			}
			reason := "tool_catalog"
			if strings.HasPrefix(err.Error(), "неизвестный инструмент ") {
				reason = "unknown_tool"
			}
			m.recordLocalRefusal(ctx, label, full, tool, start, reason, wrapped)
			return errResult(wrapped)
		}
		qualified, err := m.observeNested(callCtx, e, rest, descriptor)
		if err != nil {
			if budgetExpired(callCtx, err) {
				timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, full, tool)
				m.recordLocalRefusal(ctx, label, full, tool, start, "timeout", timeoutErr)
				return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
			}
			wrapped := errors.New(config.ScrubSecrets(fmt.Sprintf("%s/%s: %v", full, tool, err), m.allSecrets()))
			if errors.Is(err, context.Canceled) || callCtx.Err() == context.Canceled {
				// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
				return errResult(wrapped)
			}
			m.recordLocalRefusal(ctx, label, full, tool, start, "quarantine", wrapped)
			return errResult(wrapped)
		}
		if message, changed := m.quarantine(srv.Name, qualified); changed {
			m.recordLocalRefusal(ctx, label, full, tool, start, "quarantine", errors.New(message))
			return quarantineResult(message), nil
		}
	}
	if _, err := parametersOf(in.Parameters); err != nil {
		return refuse("invalid_args", err)
	}
	if descriptor != nil {
		if err := preflightError(full, tool, inputSchemaOf(descriptor), in.Parameters); err != nil {
			return refuse("preflight", errors.New(config.ScrubSecrets(err.Error(), m.allSecrets())))
		}
	}
	if err := m.checkToolOutMarkerBudget(callCtx, maxBytes); err != nil {
		return refuse("invalid_args", err)
	}
	// Бакет — по полному пути: root/"<rest>/<tool>" даёт ключ root/child/tool.
	if err := m.throttle(callCtx, srv.Name, rest+"/"+tool); err != nil {
		return refuse("rate_limit", err)
	}
	// Слот физического канала корня, не пути: четыре виртуальных ребёнка не
	// должны перегрузить один процесс.
	slot := m.slots.get(srv.Name)
	waitCtx, waitCancel := slotWaitCtx(callCtx)
	select {
	case slot <- struct{}{}:
		waitCancel()
		defer func() { <-slot }()
		if callCtx.Err() == context.DeadlineExceeded {
			timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, full, tool)
			m.recordLocalRefusal(ctx, label, full, tool, start, "timeout", timeoutErr)
			return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
		}
	case <-waitCtx.Done():
		werr := waitCtx.Err()
		waitCancel()
		if errors.Is(werr, context.Canceled) {
			// Клиент отменил ожидание слота: это не slot_timeout и не пишется.
			return errResult(werr)
		}
		return refuse("slot_timeout", fmt.Errorf("нет свободного слота для %s/%s: %w", full, tool, werr))
	}
	innerMs := remainingTimeoutMs(callCtx)
	callStart := time.Now()
	res, err := m.nestedInvoke(callCtx, e, rest, tool, in.Parameters, maxAllowedBytes, innerMs)
	if stages != nil {
		*stages = invokeStages{upstreamStart: callStart, upstreamDur: time.Since(callStart)}
	}
	// До recordNestedCall: восстановленный хвост тоже проходит через scrubSecrets.
	res = m.restoreNestedAnswer(callCtx, e, res)
	res, err = m.recordNestedCall(callCtx, label, e, full, tool, callStart, res, err)
	if err != nil {
		if budgetExpired(callCtx, err) {
			if !recordsOutcome(res, err) {
				timeoutErr := m.callTimeoutError(callCtx, in.TimeoutMs, full, tool)
				m.recordLocalRefusal(ctx, label, full, tool, start, "timeout", timeoutErr)
				return m.timeoutErrorResult(timeoutErr, in.TimeoutMs), nil
			}
			return m.callTimeoutResult(callCtx, in.TimeoutMs, full, tool), nil
		}
		if startedTimeout(err) {
			return m.callTimeoutResult(callCtx, in.TimeoutMs, full, tool), nil
		}
		scrubbed := errors.New(config.ScrubSecrets(fmt.Errorf("%s/%s: %w", full, tool, err).Error(), m.allSecrets()))
		return errResult(scrubbed)
	}
	if res == nil {
		return res, nil
	}
	if original != nil {
		*original = res
	}
	res, err = m.truncateResult(callCtx, res, maxBytes)
	if err != nil {
		return res, err
	}
	// Фактический внешний предел — тот же, что у обычного вызова; внутренний
	// мог сработать раньше, тогда его ошибка несёт полный путь.
	return withTimeoutMeta(res, m.callTimeoutMs(in.TimeoutMs)), nil
}

// recordNestedCall scrubs one nested answer or error and counts it as the
// logical call it is: server is the full path, tool is the tool name, not the
// meta-tool invoke_command. Mirrors callWithRetry's counter.
func (m *Manager) recordNestedCall(ctx context.Context, label string, e *entry, full, tool string, start time.Time, res *mcp.CallToolResult, err error) (*mcp.CallToolResult, error) {
	// Начатый вызов пишется и без результата: клиент мог уйти, а исход обязан
	// остаться в журнале. Тип ошибки ниже меняется на текст — решаем здесь.
	record := recordsOutcome(res, err)
	secrets := append(append([]string{}, e.secretList()...), m.allSecrets()...)
	if err != nil {
		err = scrubErr{text: scrubErrorText(err.Error(), secrets), err: err}
	} else {
		res = scrubSecrets(res, secrets)
	}
	if m.Stats != nil && !stats.ServiceCall(ctx) && record {
		recErr := err
		if recErr == nil && res != nil && res.IsError {
			recErr = errors.New(resultMessage(res))
		}
		m.Stats.Record(label, full, tool, time.Since(start), recErr)
	}
	return res, err
}

// callWithRetry runs one downstream call under invoke_command's retry rule and
// counts the outcome. Only a request that provably never reached the upstream
// (the dial or the transport write failed) is repeated: a break after the bytes
// were sent may have run the tool already, so its side effect is never repeated.
func (m *Manager) callWithRetry(ctx context.Context, label string, e *entry, name string, args any) (*mcp.CallToolResult, error) {
	e.recordTokens()
	// Трасса родителя уходит вниз только как traceparent: прочие ключи _meta
	// принадлежат клиенту, а не апстриму.
	params := &mcp.CallToolParams{Name: name, Arguments: args, Meta: traceMeta(ctx)}
	start := time.Now()
	res, err := m.callTool(ctx, e, params)
	if retryableCall(res, err) {
		// The request never left this process whole: nothing reached the tool,
		// so there is no side effect to repeat. Try once more on a fresh
		// session, after a short pause, and let the second failure speak.
		// callTool already dropped the broken session by identity; resetting
		// again here could kill a session a concurrent caller just dialed.
		select {
		case <-time.After(invokeRetryDelay):
			if ctx.Err() == nil {
				res, err = m.callTool(ctx, e, params)
			}
		case <-ctx.Done():
		}
	}
	// Счётчик пишется только по разрешённому имени: апстрим ответил (res != nil),
	// либо ошибки не было вовсе. Неизвестный инструмент и несостоявшееся
	// соединение дают res == nil — такие имена не должны заводить счётчики,
	// иначе память растёт от любого выдуманного command_name.
	// Инструмент может вернуть ошибку содержимым (isError) вместо ошибки
	// протокола — для счётчика это провал, иначе «ошибки» в панели всегда 0.
	// Секреты маскируются до счётчика: ошибка апстрима повторяет ключ в теле
	// так же охотно, как ответ, а она идёт и в контекст модели (errResult),
	// и в счётчики, и в выгрузку tool-out — чистим до всех трёх сразу.
	// Тип ошибки меняется до счётчика: ниже по течению важен только текст.
	// Решение о записи принимается до замены ошибки: startedError теряется
	// вместе с типом, а начатый вызов обязан попасть в журнал.
	record := recordsOutcome(res, err)
	secrets := append(append([]string{}, e.secretList()...), m.allSecrets()...)
	if err != nil {
		err = scrubErr{text: scrubErrorText(err.Error(), secrets), err: err}
	}
	res = scrubSecrets(res, secrets)
	recErr := err
	if recErr == nil && res != nil && res.IsError {
		recErr = errors.New(resultMessage(res))
	}
	if m.Stats != nil && !stats.ServiceCall(ctx) && record {
		m.Stats.Record(label, e.server().Name, name, time.Since(start), recErr)
	}
	return res, err
}

// dialFor merges the manager context into the dial so Close aborts a connect
// that has not finished yet.
func (m *Manager) dialFor(srv *config.Server) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		ctx, span := otel.Tracer(tracerName).Start(ctx, connectSpan)
		defer span.End()
		if span.IsRecording() {
			span.SetAttributes(attribute.String("mcp.server.name", srv.Name))
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(m.ctx, cancel)
		defer stop()
		sess, err := m.dial(ctx, srv)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		return sess, err
	}
}

// callCtx bounds one downstream operation by requestTimeout: a server that
// accepts the connection and stays silent must not hold the caller forever.
func (m *Manager) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if timeout := m.config().RequestTimeout; timeout > 0 {
		return context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	}
	return ctx, func() {}
}

// callCtxFor bounds one downstream operation: the caller's own timeoutMs when
// it is set, the set's requestTimeout otherwise.
func (m *Manager) callCtxFor(ctx context.Context, timeoutMs int) (context.Context, context.CancelFunc) {
	if timeoutMs <= 0 {
		return m.callCtx(ctx)
	}
	return context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
}

// slotWaitCtx bounds only the queue wait: an explicit timeoutMs or
// requestTimeout already bounds callCtx; otherwise a busy downstream must not
// hold the caller forever. Cancel releases the timer as soon as a slot opens.
func slotWaitCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, slotWaitTimeout)
}

// callTimeoutMs — фактический предел вызова: свой timeoutMs важнее
// requestTimeout набора; 0 — предела нет.
func (m *Manager) callTimeoutMs(requested int) int {
	if requested > 0 {
		return requested
	}
	return m.config().RequestTimeout
}

// remainingTimeoutMs — остаток бюджета контекста в миллисекундах; 0 — предела
// нет или остаток короче минимального timeoutMs. Вложенному набору уходит
// остаток: побеждает меньший. Округление вверх и запас на планировщик
// гарантируют, что внутренний таймаут не сработает раньше родительского
// дедлайна: меньшее значение всё равно родитель. Запас не поднимает предел
// выше maxCallTimeoutMs. Слишком короткий остаток не передаётся — его отверг
// бы strictArgs вложенного набора, а внешний дедлайн и так оборвёт вызов.
func remainingTimeoutMs(ctx context.Context) int {
	const budgetSlack = 100 * time.Millisecond
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0
	}
	left := time.Until(deadline)
	if left <= 0 {
		return 0
	}
	ms := int((left + time.Millisecond - 1) / time.Millisecond)
	if ms < minCallTimeoutMs {
		return 0
	}
	ms += int(budgetSlack / time.Millisecond)
	if ms > maxCallTimeoutMs {
		return maxCallTimeoutMs
	}
	return ms
}

// budgetExpired reports whether the call budget ctx itself has expired. After
// an upstream DeadlineExceeded the wall clock is also checked: a detached or
// derived timer can fire a hair before the parent context's timer marks Err.
func budgetExpired(ctx context.Context, err error) bool {
	if ctx.Err() == context.DeadlineExceeded {
		return true
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline)
}

// callTimeout names what timed out and keeps the cause in the chain: the caller
// sees which server and command stalled, and errors.Is(err,
// context.DeadlineExceeded) still answers.
func (m *Manager) callTimeout(ctx context.Context, timeoutMs int, server, command string) error {
	cause := ctx.Err()
	if cause == nil {
		cause = context.DeadlineExceeded
	}
	return fmt.Errorf("таймаут вызова %d мс: %s/%s не ответил: %w", m.callTimeoutMs(timeoutMs), server, command, cause)
}

// callTimeoutError — текст таймаута бюджета, очищенный от секретов набора:
// server/tool пришли из запроса клиента и могли нести чужой ключ.
func (m *Manager) callTimeoutError(callCtx context.Context, timeoutMs int, server, tool string) error {
	return errors.New(config.ScrubSecrets(m.callTimeout(callCtx, timeoutMs, server, tool).Error(), m.allSecrets()))
}

// callTimeoutResult — ответ клиенту с тем же скрабленным текстом таймаута.
func (m *Manager) callTimeoutResult(callCtx context.Context, timeoutMs int, server, tool string) *mcp.CallToolResult {
	return m.timeoutErrorResult(m.callTimeoutError(callCtx, timeoutMs, server, tool), timeoutMs)
}

// timeoutErrorResult добавляет _meta.timeoutMs к ошибке таймаута сразу при её
// сборке: и до старта вызова (подготовка/ожидание слота), и после него.
func (m *Manager) timeoutErrorResult(cause error, timeoutMs int) *mcp.CallToolResult {
	res, _ := errResult(cause)
	return withTimeoutMeta(res, m.callTimeoutMs(timeoutMs))
}

// withSession runs fn on the server's session. A dead cached session
// (ErrConnectionClosed) is closed and dialed once more; a second failure is
// returned with its cause.
// dialSession поднимает сессию сервера и, если он был выгружен по простою,
// сразу пишет статус: панель видит его живым, не дожидаясь репера.
func (m *Manager) dialSession(ctx context.Context, e *entry, srv *config.Server) (*mcp.ClientSession, error) {
	cold := !e.conn.live()
	sess, err := e.conn.session(ctx, m.dialFor(srv), connectDeadline(srv))
	if err != nil {
		m.noteEntryError(e, err.Error())
		return nil, err
	}
	e.noteInitialize(sess.InitializeResult())
	e.markLoaded()
	if cold {
		m.writeStatus()
	}
	return sess, nil
}

func (m *Manager) withSession(ctx context.Context, e *entry, fn func(*mcp.ClientSession) error) error {
	e.recordTokens()
	e.begin()
	defer e.end()
	name := e.server().Name
	srv := e.server()
	sess, err := m.dialSession(ctx, e, srv)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	err = fn(sess)
	if !errors.Is(err, mcp.ErrConnectionClosed) {
		if err != nil {
			wrapped := fmt.Errorf("%s: %w", name, err)
			m.noteEntryError(e, wrapped.Error())
			return wrapped
		}
		return nil
	}
	m.dropSessionIf(e, sess)
	srv = e.server()
	sess, err = m.dialSession(ctx, e, srv)
	if err != nil {
		return fmt.Errorf("%s: переподключение после обрыва: %w", name, err)
	}
	if err := fn(sess); err != nil {
		wrapped := fmt.Errorf("%s: после переподключения: %w", name, err)
		m.noteEntryError(e, wrapped.Error())
		return wrapped
	}
	return nil
}

// callTool runs one call on the cached session. Unlike withSession it never
// retries: invokeCommand decides from the outcome whether a repeat is safe.
func (m *Manager) callTool(ctx context.Context, e *entry, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.recordTokens()
	e.begin()
	defer e.end()
	srv := e.server()
	// До старта вызов принадлежит вызывающему: обрыв клиента отменяет dial.
	sess, err := m.dialSession(ctx, e, srv)
	if err != nil {
		wrapped := fmt.Errorf("%s: %w", srv.Name, err)
		m.noteEntryError(e, wrapped.Error())
		return nil, wrapped
	}
	// Соединение могло подняться уже после дедлайна: начатый вызов с мёртвым
	// бюджетом не отправляем. Сырой ctx.Err() — без startedError, это не исход.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Вызов начался: обрыв клиента его больше не отменяет
	// (disconnect_http_test: начатый инструмент идёт до конца, исход пишется
	// в журнал). detachCall снимает отмену родителя, но сохраняет собственный
	// дедлайн timeoutMs/requestTimeout, а песочница добавляет свой предел;
	// по дедлайну SDK шлёт вниз notifications/cancelled и перестаёт ждать.
	parent := ctx
	detached, detach := detachCall(ctx)
	defer detach()
	callCtx := detached
	// Сервер в песочнице получает свой, более короткий предел: чужая
	// песочница не должна держать вызов столько же, сколько свои серверы.
	var limit time.Duration
	if l := srv.CallTimeout(); l > 0 {
		limit = l
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(detached, l)
		defer cancel()
	}
	res, err := sess.CallTool(callCtx, params)
	if err != nil {
		// Начатый вызов мог оборваться без результата (транспорт, дедлайн):
		// его исход всё равно принадлежит журналу, а не ушедшему клиенту.
		err = startedError{err}
		// Свой дедлайн отличается от унаследованного (requestTimeout набора
		// или клиента): у родителя ошибки нет, значит истёк именно timeoutSec.
		if limit > 0 && parent.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			// Зависший вызов остаётся в конвейере сессии — сбрасываем её,
			// иначе следующий вызов получит ответ от прошлого.
			m.dropSessionIf(e, sess)
			out := sandboxTimeoutError{err: fmt.Errorf("%s: таймаут %s (песочница): %w", srv.Name, limit, err)}
			m.noteEntryError(e, out.Error())
			return res, out
		}
		// Дедлайн вызова (свой timeoutMs/requestTimeout или песочница при уже
		// истёкшем родителе): зависшая задача держит сессию/процесс, и без
		// сброса следующий лёгкий вызов ждал бы её там же. Мёртвый транспорт
		// в conn — та же ловушка: каждый следующий вызов получал бы тот же
		// обрыв. Сессию бросаем, но вызов не повторяем — повтор бокового
		// эффекта решает invokeCommand, а не callTool.
		if errors.Is(err, context.DeadlineExceeded) || droppedCall(res, err) {
			m.dropSessionIf(e, sess)
		}
		wrapped := fmt.Errorf("%s: %w", srv.Name, err)
		m.noteEntryError(e, wrapped.Error())
		return res, wrapped
	}
	return res, nil
}

// detachCall отвязывает начатый вызов от контекста клиента: отключение не
// должно прервать инструмент на середине. Значения контекста (метка клиента,
// ServiceCall) сохраняются, собственный дедлайн запроса — тоже: он остаётся
// пределом вызова и передаётся точно, без пересчёта от второго time.Now(),
// иначе отвязанный таймер сработал бы на микросекунды раньше родителя.
// Без дедлайна у вызова остаётся только его собственный.
func detachCall(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	ctx = context.WithoutCancel(ctx)
	if ok {
		return context.WithDeadline(ctx, deadline)
	}
	return context.WithCancel(ctx)
}

// startedError marks a failure of a call that had already reached the
// downstream. Its outcome belongs in the journal even without a result, while
// a failed dial (the tool never started) still does not grow counters.
type startedError struct{ err error }

func (e startedError) Error() string { return e.err.Error() }
func (e startedError) Unwrap() error { return e.err }

// scrubErr keeps the text masked but preserves the chain: the caller still
// answers errors.Is(err, context.DeadlineExceeded) after scrubbing and names
// its own timeout instead of a bare transport error.
type scrubErr struct {
	text string
	err  error
}

func (e scrubErr) Error() string { return e.text }
func (e scrubErr) Unwrap() error { return e.err }

// startedTimeout — вызов уже стартовал и упёрся в свой дедлайн: только такой
// таймаут называется пределом вызова. Провал подключения (до старта) несёт
// свою ошибку, и подменять её текстом таймаута нельзя; сработавший timeoutSec
// песочницы — тоже: у него свой точный текст.
func startedTimeout(err error) bool {
	var sandbox sandboxTimeoutError
	if errors.As(err, &sandbox) {
		return false
	}
	var started startedError
	return errors.As(err, &started) && errors.Is(err, context.DeadlineExceeded)
}

// sandboxTimeoutError — вызов оборвал timeoutSec песочницы, а не предел
// запроса. Своим типом он удерживает точный текст от подмены на «таймаут
// вызова», а startedError внутри сохраняет журнал и errors.Is(DeadlineExceeded).
type sandboxTimeoutError struct{ err error }

func (e sandboxTimeoutError) Error() string { return e.err.Error() }
func (e sandboxTimeoutError) Unwrap() error { return e.err }

// recordsOutcome решает, писать ли исход в счётчики и историю: ответ есть,
// ошибки нет, или вызов уже начался — его обрыв без результата тоже исход.
// Протокольный ответ апстрима (unknown tool, неверные аргументы) счётчик не
// заводит, как и до правила: это ответ, а не обрыв начатого вызова.
func recordsOutcome(res *mcp.CallToolResult, err error) bool {
	if err == nil || res != nil {
		return true
	}
	var started startedError
	if !errors.As(err, &started) {
		return false
	}
	var wire *jsonrpc.Error
	return !errors.As(started.err, &wire)
}

// retryableCall reports whether a failed invoke may be repeated: only when the
// request provably never reached the upstream — the dial or the transport write
// failed. A break after the request was sent (EOF, ErrConnectionClosed, a reset
// on read) is not repeated: the upstream may have run the tool and died before
// answering, and a repeat would perform the side effect twice. Any result —
// including isError — is an answer. A context error is the caller's deadline,
// not a drop, and a net timeout is the same family: the call may have run.
func retryableCall(res *mcp.CallToolResult, err error) bool {
	if err == nil || res != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return notDelivered(err)
}

// notDelivered reports a transport failure that happened before the request
// frame could reach the upstream: a failed dial (refused, DNS, unreachable) or
// a short write (stdio stdin pipe gone, TCP broken under the HTTP client).
// Neither can have run the tool, so one repeat is safe. Anything else is false:
// a reader break, a timeout, a wrapped protocol error, the downstream's
// "answer too big" plain error.
func notDelivered(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		switch opErr.Op {
		case "dial", "write":
			return !opErr.Timeout()
		}
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		switch pathErr.Op {
		case "write": // stdio: кадр целиком не дошёл до stdin ребёнка
			return !pathErr.Timeout()
		case "fork/exec": // stdio-диал: процесс не стартовал
			return true
		}
	}
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe)
}

// droppedCall reports whether the failure leaves the cached session unusable:
// the next call must dial a fresh one. It is wider than retryableCall on
// purpose — a break after the request was sent still kills the transport, and
// recovery moves to the next invoke, which is paid once instead of repeating
// this one.
func droppedCall(res *mcp.CallToolResult, err error) bool {
	if err == nil || res != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return !netErr.Timeout()
	}
	return errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || notDelivered(err)
}

// toolsOf returns the server's tools from the cache, fetching them once per
// connection. The cache is dropped when the session is reset.
func (m *Manager) toolsOf(ctx context.Context, e *entry, sess *mcp.ClientSession) ([]*mcp.Tool, error) {
	if cached := e.cachedTools(); cached != nil {
		return cached, nil
	}
	tools, err := listAllTools(ctx, sess)
	if err != nil {
		return nil, err
	}
	m.keepExactSchemas(e.server().Name, tools)
	if err := m.storeTools(ctx, e, tools); err != nil {
		return nil, err
	}
	return tools, nil
}

// keepExactSchemas заменяет декодированный SDK inputSchema байтами из
// tools/list: литерал больше 2^53 в map[string]any уже округлён, и маска
// секрета по литералу его не находит. Копия оставляет кэш SDK нетронутым.
func (m *Manager) keepExactSchemas(server string, tools []*mcp.Tool) {
	if m.inputSchemas == nil {
		return
	}
	schemas := m.inputSchemas(server)
	if len(schemas) == 0 {
		return
	}
	for i, tool := range tools {
		raw, ok := schemas[tool.Name]
		if !ok || len(raw) == 0 {
			continue
		}
		cp := *tool
		cp.InputSchema = raw
		tools[i] = &cp
	}
}

// listAllTools reads every page, capped so a looping server cannot hang us.
func listAllTools(ctx context.Context, sess *mcp.ClientSession) ([]*mcp.Tool, error) {
	var tools []*mcp.Tool
	cursor := ""
	for page := 0; page < maxPages; page++ {
		res, err := sess.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		tools = append(tools, res.Tools...)
		if res.NextCursor == "" {
			return tools, nil
		}
		cursor = res.NextCursor
	}
	// Частичный каталог нельзя отдавать как полный: он закэшируется, и
	// инструменты за пределом страниц пропадут без единого признака обрезки.
	return nil, fmt.Errorf("каталог сервера: больше %d страниц tools/list — каталог неполон", maxPages)
}

func usable(srv *config.Server) bool { return srv.ConfigError == "" && srv.Enabled }

func serverProblem(srv *config.Server) error {
	if srv.ConfigError != "" {
		return fmt.Errorf("%s: %s", srv.Name, srv.ConfigError)
	}
	return fmt.Errorf("%s: сервер выключен в конфигурации — включите enabled", srv.Name)
}

func transportType(srv *config.Server) string {
	switch srv.Transport {
	case config.TransportStdio:
		return "stdio"
	case config.TransportHTTP:
		return "remote"
	}
	if srv.URL != "" {
		return "remote"
	}
	if len(srv.Command) > 0 {
		return "stdio"
	}
	return ""
}

// ─── one session per server, single-flight ────────────────────────────────────

// conn keeps one downstream session per server. A concurrent first call shares
// the in-flight connect; a failed attempt is retried on the next call.
type conn struct {
	mu     sync.Mutex
	sess   *mcp.ClientSession
	dead   bool
	try    *attempt
	closed bool
	// retired marks a conn whose entry a reload dropped: the session it holds
	// belongs to the old config, so no new dial may use it.
	retired bool
	// warn сообщает об ошибке фонового закрытия сессии: вызывающему она уже
	// не возвращается, но и теряться молча не должна.
	warn func(op string, err error)
}

// closeSession закрывает сессию и логирует ошибку фонового закрытия.
func (c *conn) closeSession(op string, sess *mcp.ClientSession) {
	if sess == nil {
		return
	}
	if err := sess.Close(); err != nil && c.warn != nil {
		c.warn(op, err)
	}
}

type attempt struct {
	done chan struct{}
	sess *mcp.ClientSession
	err  error
	// waiters — сколько вызывающих ждут эту попытку; cancel зовёт последний
	// ушедший: пока ждёт хоть один, обрыв одного клиента подключение не рвёт.
	waiters int
	// cancelled ставится под тем же локом, что и счётчик: иначе вызывающий,
	// вошедший между снятием last и cancel, встал бы в уже отменяемую попытку
	// и получил чужой context.Canceled; увидев флаг, он заводит новую.
	cancelled bool
	cancel    context.CancelFunc
}

// connectDeadline picks the budget for one connect: a server with an oauth
// block may wait for a human, while a plain server should not hold the caller
// for minutes when its initialize hangs.
func connectDeadline(srv *config.Server) time.Duration {
	if srv.OAuth != nil {
		return oauthConnectTimeout
	}
	return connectTimeout
}

func (c *conn) session(ctx context.Context, dial func(context.Context) (*mcp.ClientSession, error), timeout time.Duration) (*mcp.ClientSession, error) {
	c.mu.Lock()
	if c.retired {
		c.mu.Unlock()
		return nil, errRetired
	}
	if c.closed {
		c.mu.Unlock()
		return nil, errClosed
	}
	if c.sess != nil {
		s := c.sess
		c.mu.Unlock()
		return s, nil
	}
	if a := c.try; a != nil && !a.cancelled {
		a.waiters++
		c.mu.Unlock()
		return c.await(ctx, a)
	}
	// Подключение принадлежит ожидающим, а не первому вызывающему: значения и
	// дедлайн — свои (иначе чужой запрос тянул бы за собой весь набор), отмену
	// решает счётчик ожидающих, а не контекст одного из них.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	a := &attempt{done: make(chan struct{}), waiters: 1, cancel: cancel}
	c.try = a
	c.mu.Unlock()

	go func() {
		sess, err := dial(dctx)
		timedOut := dctx.Err() == context.DeadlineExceeded
		cancel()
		if timedOut {
			// SDK closes the connection on a failed initialize, so no child is
			// left behind; close anyway in case dial returned a live session.
			if sess != nil {
				c.closeSession("таймаут подключения", sess)
				sess = nil
			}
			if err == nil {
				err = context.DeadlineExceeded
			}
			err = fmt.Errorf("подключение не уложилось в %s: %w", timeout, err)
		}
		c.mu.Lock()
		stop := c.stopErrLocked()
		var orphan *mcp.ClientSession
		switch {
		case a.cancelled:
			// Ожидающих нет: поздний успех никому не нужен, а публикация
			// затёрла бы сессию новой попытки и осталась бы без watch.
			a.sess, a.err = nil, context.Canceled
			orphan, sess = sess, nil
		case stop != nil:
			// Остановленной записи сессию не отдают вызывающим: она закрыта
			// здесь же, ниже. Вызов, нашедший запись до перезагрузки, получает
			// errRetired и не трогает старый процесс.
			a.sess, a.err = nil, stop
		default:
			a.sess, a.err = sess, err
			if err == nil {
				c.sess = sess
				c.dead = false
				go c.watch(sess)
			}
		}
		if c.try == a { // новую попытку мог завести вызывающий вместо отменённой
			c.try = nil
		}
		c.mu.Unlock()
		// a.done — обещание «попытка завершена, терять больше нечего»: conn.close
		// (и Manager.Close) ждёт его как границу «всё закрыто». Поэтому сигнал
		// последний: поздняя сессия отменённой попытки закрывается до него, а
		// Close ждёт её closeGrace в пределах своего closeWait.
		if orphan != nil {
			c.closeSession("сессия отменённой попытки", orphan)
		}
		if stop != nil && sess != nil {
			c.closeSession("сессия остановленной записи", sess)
		}
		close(a.done)
	}()

	return c.await(ctx, a)
}

// await ждёт общую попытку подключения. Ушедший раньше не рвёт её, пока ждёт
// кто-то ещё; последний ушедший отменяет: клиент отключился — ребёнок не
// продолжает подключение до своего дедлайна.
func (c *conn) await(ctx context.Context, a *attempt) (*mcp.ClientSession, error) {
	select {
	case <-a.done:
		c.mu.Lock()
		a.waiters--
		c.mu.Unlock()
		return a.sess, a.err
	case <-ctx.Done():
		c.mu.Lock()
		a.waiters--
		last := a.waiters == 0 && c.try == a
		if last {
			a.cancelled = true
		}
		c.mu.Unlock()
		if last {
			a.cancel()
		}
		if err := c.stopErr(); err != nil {
			return nil, err
		}
		return nil, ctx.Err()
	}
}

// stopErr names why the conn refuses work — nil while it is live, errRetired
// for an entry a reload dropped, errClosed after Close. A caller woken by the
// manager's context cancel learns the real reason through it.
func (c *conn) stopErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopErrLocked()
}

func (c *conn) stopErrLocked() error {
	switch {
	case c.retired:
		return errRetired
	case c.closed:
		return errClosed
	}
	return nil
}

// markRetired refuses new work on a dropped entry and cancels a connect that is
// still in flight: its result is of no use to anyone. A tool call that has not
// started is cancelled too, but a started one is never interrupted.
func (c *conn) markRetired() {
	c.mu.Lock()
	c.retired = true
	a := c.try
	c.mu.Unlock()
	if a != nil {
		a.cancel()
	}
}

// markClosed makes new and waiting callers see errClosed. Idempotent.
func (c *conn) markClosed() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

// live reports whether a session is already open: the set is connected to this
// server right now.
func (c *conn) live() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess != nil
}

// watch отмечает conn мёртвым, когда закрывается его сессия. Хозяйничает только
// та сессия, что ещё стоит в conn: после переподключения старая уже не у дел.
func (c *conn) watch(sess *mcp.ClientSession) {
	_ = sess.Wait()
	c.mu.Lock()
	if c.sess == sess {
		c.dead = true
	}
	c.mu.Unlock()
}

// cachedDead сообщает, что сессия в conn уже закрыта. Саму сессию отдаём как
// есть: обычный вызов обязан увидеть ровно один обрыв и выбросить её, а не
// молча повторить боковой эффект на новой.
func (c *conn) cachedDead() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess != nil && c.dead
}

// take вынимает сессию из conn, не закрывая её: закрытие — дело вызывающего,
// и делать его под чужим локом нельзя.
func (c *conn) take() *mcp.ClientSession {
	c.mu.Lock()
	s := c.sess
	c.sess = nil
	c.dead = false
	c.mu.Unlock()
	return s
}

// resetIf drops the cached session only when it is still sess; the next call
// dials again. A delayed failure of session A must not reset a freshly
// reconnected session B.
func (c *conn) resetIf(sess *mcp.ClientSession) bool {
	c.mu.Lock()
	if c.sess != sess {
		c.mu.Unlock()
		return false
	}
	c.sess = nil
	c.dead = false
	c.mu.Unlock()
	if sess != nil {
		// A call that timed out or failed must reach the caller at once. The
		// child still gets its closeGrace window, but in the background: a
		// graceful close of a hung child would otherwise add the grace period
		// to every timed-out call.
		go func() { c.closeSession("сброс сессии", sess) }()
	}
	return true
}

// close marks the conn closed, waits at most closeWait for an in-flight
// connect and closes the session.
func (c *conn) close() error {
	c.markClosed()
	c.mu.Lock()
	a := c.try
	c.mu.Unlock()
	if a != nil {
		select {
		case <-a.done:
		case <-time.After(closeWait):
			// Коннект не подтвердил завершение: молча вернуть nil значит
			// соврать вызывающему, что всё закрыто.
			return fmt.Errorf("закрытие: подключение не завершилось за %s", closeWait)
		}
	}
	c.mu.Lock()
	s := c.sess
	c.sess = nil
	c.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.Close()
}

// isolationNote описывает состояние изоляции: применённая песочница или
// причина, по которой сервер работает без неё.
func (e *entry) isolationNote() string {
	srv := e.server()
	if srv.ConfigError != "" {
		// Отвергнутый конфиг не запускается: обещать ему песочницу нельзя.
		return "нет: конфиг отвергнут"
	}
	e.sandboxMu.Lock()
	note := e.sandboxNote
	e.sandboxMu.Unlock()
	if note != "" {
		return "без изоляции: " + note
	}
	if sb := srv.Sandbox; sb != nil && sb.Mode == config.SandboxModeBwrap {
		return "bwrap"
	}
	return ""
}
