package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

const maxBody = 1 << 20

// loginBodyTimeout — дедлайн чтения тела запроса панели (JSON-маршруты и
// /api/login): у сервера нет общего ReadTimeout (SSE-стримы живут дольше),
// поэтому медленное тело ограничено на чтении. var — тест ставит миллисекунды.
var loginBodyTimeout = 5 * time.Second

// restartTimeout — сколько правка секрета ждёт перезапуск всех наборов, чьи
// серверы ссылаются на переменную. Два больных набора укладываются в него с
// запасом.
const restartTimeout = 60 * time.Second

// Options — всё, что нужно менеджеру. FromEnv читает MCPRIG_*.
type Options struct {
	DataDir string
	Host    string
	Port    int
	// PublicURL — адрес, по которому панель видит внешний мир (за TLS-прокси
	// или с собственным сертификатом). Задан — единственный источник redirect
	// OAuth и ссылок; пуст — прежняя сборка из Host и Port.
	PublicURL string
	// TLSCert/TLSKey включают https на листенере панели; задавать только парой.
	TLSCert  string
	TLSKey   string
	CLIPath  string // бинарник, который запускается как набор: `serve --config …`
	BindIP   string // transport.host в servers.json набора
	SeedFile string
	Version  string
	Auth     AuthOptions
	Log      *slog.Logger

	// healthEvery и probe — дырки для тестов фонового опроса здоровья:
	// в бою период 30 с и настоящая проба набора.
	healthEvery time.Duration
	probe       func(context.Context, *registry.Set) setHealth
	// portWarn — предупреждение о MCPRIG_PORT из FromEnv; New выводит его в лог.
	portWarn string
	// shutdownBudget переопределяет DefaultShutdownBudget в тестах.
	shutdownBudget time.Duration
}

func FromEnv(version string) Options {
	port, portWarn := parsePort(os.Getenv("MCPRIG_PORT"))
	return Options{
		DataDir:   envOr(os.Getenv("MCPRIG_DATA_DIR"), defaultDataDir()),
		Host:      envOr(os.Getenv("MCPRIG_HOST"), "127.0.0.1"),
		Port:      port,
		PublicURL: strings.TrimSpace(os.Getenv("MCPRIG_PUBLIC_URL")),
		TLSCert:   os.Getenv("MCPRIG_TLS_CERT"),
		TLSKey:    os.Getenv("MCPRIG_TLS_KEY"),
		CLIPath:   os.Getenv("MCPRIG_CLI"),
		BindIP:    envOr(os.Getenv("MCPRIG_BIND_IP"), "0.0.0.0"),
		SeedFile:  os.Getenv("MCPRIG_SEED_FILE"),
		Version:   version,
		portWarn:  portWarn,
		Auth: AuthOptions{
			Password:       os.Getenv("MCPRIG_PASSWORD"),
			PasswordHash:   os.Getenv("MCPRIG_PASSWORD_HASH"),
			ProxySecret:    os.Getenv("MCPRIG_PROXY_SECRET"),
			TrustedProxies: os.Getenv("MCPRIG_TRUSTED_PROXIES"),
			User:           os.Getenv("MCPRIG_USER"),
			UserHeader:     os.Getenv("MCPRIG_USER_HEADER"),
			AllowedHosts:   splitList(os.Getenv("MCPRIG_ALLOWED_HOSTS")),
			Off:            os.Getenv("MCPRIG_AUTH") == "off",
		},
	}
}

// parsePort разбирает MCPRIG_PORT: опечатка не должна молча оставлять панель
// на 9091. Не число или значение вне диапазона дают предупреждение.
func parsePort(v string) (int, string) {
	const def = 9091
	if v == "" {
		return def, ""
	}
	p, err := strconv.Atoi(v)
	if err != nil {
		return def, fmt.Sprintf("менеджер: MCPRIG_PORT=%q не число — порт панели %d", v, def)
	}
	if p < 1 || p > 65535 {
		return def, fmt.Sprintf("менеджер: MCPRIG_PORT=%d вне диапазона 1..65535 — порт панели %d", p, def)
	}
	return p, ""
}

func defaultDataDir() string { return platform.DefaultDataDir() }

// Manager — HTTP API и супервизия наборов.
type Manager struct {
	opts    Options
	store   *registry.Store
	rt      *Runtime
	sec     *Secrets
	auth    *auth
	log     *slog.Logger
	version string
	health  *healthCache
	browse  *browser
	routes  []route
	tls     *tls.Config
	unlock  func() // manager.pid: отпускается после дренажа HTTP или в Close

	healthStop  chan struct{}
	healthDone  chan struct{}
	healthOnce  sync.Once
	healthEvery time.Duration
	probe       func(context.Context, *registry.Set) setHealth
	// closeOnce не даёт повторному Close ждать или дублировать фазы, а
	// finishOnce — повторно отменять контекст и отпускать лок data-dir.
	closeOnce      sync.Once
	finishOnce     sync.Once
	shutdownBudget time.Duration
	// connect — соединение probe; дырка для тестов, как probe у здоровья.
	connect probeSession
	// catalog — живой каталог набора для промта агента; running — запущен ли
	// он. Оба поля — дырки для тестов, как probe у здоровья.
	catalog func(context.Context, *registry.Set, []string) promptCatalog
	running func(*registry.Set) bool

	// вход по OAuth: состояние по серверу набора и ожидающие приёмники по state
	authMu    sync.Mutex
	authFlows map[string]*authFlow
	authWait  map[string]chan authOutcome

	// ctx живёт до Close: фоновые работы (рестарт наборов) умирают вместе с панелью.
	ctx    context.Context
	cancel context.CancelFunc
}

func New(opts Options) (*Manager, error) {
	if opts.DataDir == "" {
		return nil, errors.New("менеджер: не задан каталог данных")
	}
	// Публичный адрес — контракт наружу: битое значение валит старт, иначе
	// redirect уводил бы провайдера в пустоту.
	if opts.PublicURL != "" {
		if err := config.ValidatePublicURL(opts.PublicURL); err != nil {
			return nil, err
		}
	}
	var tlsConf *tls.Config
	if opts.TLSCert != "" || opts.TLSKey != "" {
		if opts.TLSCert == "" || opts.TLSKey == "" {
			return nil, errors.New("менеджер: TLS панели требует и cert, и key — задайте оба или ни одного")
		}
		pair, err := tls.LoadX509KeyPair(opts.TLSCert, opts.TLSKey)
		if err != nil {
			return nil, fmt.Errorf("менеджер: TLS панели: %w", err)
		}
		tlsConf = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	}
	// Cookie сессии — Secure по публичной схеме, а не по r.TLS: за TLS-прокси
	// до Go доходит http, и cookie осталась бы незащищённой.
	opts.Auth.Secure = opts.Auth.Secure || tlsConf != nil || strings.HasPrefix(strings.ToLower(opts.PublicURL), "https://")
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, err
	}
	if err := platform.ProtectDir(opts.DataDir, 0o700); err != nil {
		return nil, err
	}
	// Лок каталога берём до registry.Open: иначе второй старт успевает
	// перезаписать registry.json первого ещё до отказа (issue #97).
	unlock, err := lockDataDir(opts.DataDir)
	if err != nil {
		return nil, err
	}
	lockedOk := false
	defer func() {
		if !lockedOk {
			unlock()
		}
	}()
	if opts.SeedFile != "" {
		// registry.Open берёт сид из окружения — другого входа у чужого пакета нет.
		_ = os.Setenv("MANAGER_SEED_FILE", opts.SeedFile)
	}
	store, err := registry.Open(opts.DataDir)
	if err != nil {
		return nil, err
	}
	sec, err := NewSecrets(opts.DataDir)
	if err != nil {
		return nil, err
	}
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	// Error, не Warn: отброшенная при загрузке запись — это пропавший набор или
	// сервер, и владелец должен узнать причину из журнала, а не искать файл-сироту.
	for _, entry := range store.Dropped() {
		log.Error("реестр: запись отброшена при загрузке", "причина", entry)
	}
	// Свёртка при старте панели: набор мог быть остановлен навсегда, и тогда
	// никто не переведёт его day-файлы в месячные.
	for _, set := range store.Sets() {
		dir := filepath.Join(opts.DataDir, "sets", set.ID, "stats")
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		if err := stats.Rotate(dir, time.Now(), log); err != nil {
			log.Warn("stats: ротация при старте", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
		}
	}
	a, err := newAuth(opts.Auth)
	if err != nil {
		return nil, err
	}
	// Опечатка в MCPRIG_PORT молча оставила бы панель на 9091: FromEnv кладёт
	// предупреждение сюда, лог уже есть.
	if opts.portWarn != "" {
		log.Warn(opts.portWarn)
	}
	// Открытая панель — осознанный выбор MCPRIG_AUTH=off, но молчать о нём
	// нельзя: порт может оказаться доступен всей сети.
	if a.mode == modeNone {
		log.Warn("панель без пароля (MCPRIG_AUTH=off): доступна всем, кто дотянется до порта; задайте MCPRIG_PASSWORD")
	}
	if len(a.allowedHosts) == 0 {
		log.Warn("менеджер: MCPRIG_ALLOWED_HOSTS пуст — принимаются только loopback-хосты")
	}
	for _, host := range a.allowedHosts {
		if host == "*" {
			log.Warn("менеджер: MCPRIG_ALLOWED_HOSTS содержит \"*\" — защита от DNS rebinding отключена")
		}
	}
	if secret := opts.Auth.ProxySecret; secret != "" && len(secret) < 32 {
		log.Warn("менеджер: MCPRIG_PROXY_SECRET короче 32 символов")
	}
	cli := opts.CLIPath
	if cli == "" {
		if cli, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	version := envOr(opts.Version, "dev")
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		opts:    opts,
		store:   store,
		sec:     sec,
		auth:    a,
		log:     log,
		version: version,
		tls:     tlsConf,
		unlock:  unlock,
		health:  newHealthCache(log),
		browse:  newBrowser(sec, version, opts.DataDir, store),
		ctx:     ctx,
		cancel:  cancel,
	}
	m.health.base = ctx
	m.shutdownBudget = opts.shutdownBudget
	if m.shutdownBudget <= 0 {
		m.shutdownBudget = DefaultShutdownBudget
	}
	m.rt = NewRuntime(opts.DataDir, cli, opts.BindIP, sec, log)
	m.rt.shutdownBudget = m.shutdownBudget
	m.rt.allowedHosts = opts.Auth.AllowedHosts
	m.rt.publicURL = opts.PublicURL
	m.rt.reloadContext = func(ctx context.Context, id string) (*registry.Set, []registry.Server, error) {
		return m.store.SnapshotContext(ctx, id)
	}
	m.routes = m.buildRoutes()
	m.healthEvery = opts.healthEvery
	if m.healthEvery <= 0 {
		m.healthEvery = 30 * time.Second
	}
	m.probe = opts.probe
	if m.probe == nil {
		m.probe = func(ctx context.Context, set *registry.Set) setHealth {
			return fetchSetHealth(ctx, m.rt.probeAddr, set.Port, set.Token, set.ServiceToken, set.Open, set.Servers, m.version)
		}
	}
	// Поле, а не прямой вызов: тест подставляет каталог без запуска набора.
	m.catalog = func(ctx context.Context, set *registry.Set, names []string) promptCatalog {
		return fetchSetCatalog(ctx, m.rt.probeAddr, set.Port, set.Token, set.ServiceToken, set.Open, names, m.version)
	}
	m.running = func(set *registry.Set) bool { return m.rt.status(set).Running }
	m.startHealthLoop()
	lockedOk = true
	return m, nil
}

func (m *Manager) Handler() http.Handler { return m }

func (m *Manager) effectiveShutdownBudget() time.Duration {
	if m.shutdownBudget > 0 {
		return m.shutdownBudget
	}
	return DefaultShutdownBudget
}

// Close останавливает менеджер в бюджете по умолчанию; CloseUntil получает
// общий дедлайн остановки (сигнал → HTTP shutdown → health/browse/runtime/notify).
func (m *Manager) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), m.effectiveShutdownBudget())
	defer cancel()
	m.CloseUntil(ctx)
}

// CloseUntil останавливает фоновые части и отпускает лок data-dir в общем
// бюджете. Run с сервером панели зовёт shutdownWith: там лок и контекст
// менеджера живут до дренажа HTTP-хендлеров, а не до конца фоновых фаз.
func (m *Manager) CloseUntil(ctx context.Context) {
	m.closeUntilDrained(ctx)
	m.finishClose()
}

// closeUntilDrained выполняет фазы остановки в общем дедлайне, не отменяя
// m.ctx и не отпуская лок data-dir: пока HTTP-хендлеры дописывают состояние,
// второй менеджер не должен получить каталог.
func (m *Manager) closeUntilDrained(ctx context.Context) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.effectiveShutdownBudget())
		defer cancel()
	}
	m.closeOnce.Do(func() {
		m.stopHealthLoop(ctx)
		browseCtx, browseCancel := context.WithTimeout(ctx, scalePhase(browseStopGrace, m.effectiveShutdownBudget(), 12))
		browseOK := m.browse.closeAll(browseCtx)
		browseCancel()
		if !browseOK {
			m.log.Warn("сессии browse не закрылись за отведённое время остановки")
		}
		m.rt.CloseUntil(ctx)
	})
}

// finishClose отменяет фоновый контекст менеджера и отпускает лок data-dir.
// Идемпотентен; вызывается только после дренажа HTTP или дедлайна остановки.
func (m *Manager) finishClose() {
	m.finishOnce.Do(func() {
		m.cancel()
		if m.unlock != nil {
			m.unlock()
		}
	})
}

// Autostart поднимает наборы с autostart: true и resume-наборы, которые
// работали при остановке сервиса. Autostart главнее: он стартует всегда.
// Ошибки только в лог.
func (m *Manager) Autostart() {
	for _, set := range m.store.Sets() {
		if !set.Autostart && (!set.Resume || set.LastState != "running") {
			continue
		}
		set := set
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), operationTimeout())
			defer cancel()
			if _, err := m.startSet(ctx, set); err != nil {
				m.log.Warn("автостарт набора не удался", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
			}
		}()
	}
}

// recordLastState пишет служебное состояние набора. Ошибка записи не отменяет
// уже случившийся старт или остановку: она только в лог.
func (m *Manager) recordLastState(id, state string) {
	if err := m.store.SetLastState(id, state); err != nil {
		m.log.Warn("не удалось записать lastState набора", "set", safelog.Value(id), "state", state, "err", safelog.Value(err.Error()))
	}
}

// Run поднимает HTTP API и живёт до сигнала.
func Run(opts Options) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, opts)
}

// run — Run с переданным контекстом жизни (тесты не шлют себе SIGTERM).
// Остановка идёт в одном бюджете: HTTP shutdown и менеджер (health, browse,
// runtime, notify) стартуют параллельно с одним дедлайном, поэтому зависший
// обработчик не съедает время, нужное на гашение наборов.
func run(ctx context.Context, opts Options) error {
	m, err := New(opts)
	if err != nil {
		return err
	}
	defer m.Close()

	srv := &http.Server{
		Addr:              net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port)),
		Handler:           m.Handler(),
		TLSConfig:         m.tls,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       60 * time.Second, // WriteTimeout не ставим: SSE-стримы панели живут дольше любого таймаута записи
	}
	errc := make(chan error, 1)
	go func() {
		if m.tls != nil {
			errc <- srv.ListenAndServeTLS("", "")
			return
		}
		errc <- srv.ListenAndServe()
	}()
	scheme := "http"
	if m.tls != nil {
		scheme = "https"
	}
	m.log.Info("менеджер запущен", "addr", safelog.Value(srv.Addr), "scheme", scheme, "publicUrl", safelog.Value(opts.PublicURL), "data", safelog.Value(opts.DataDir), "auth", m.auth.mode)
	m.Autostart()

	// Панель чистит и свой tool-out, и tool-out наборов: их процессы живут
	// в тех же каталогах данных.
	toolCfg, warns := toolout.FromEnv()
	for _, w := range warns {
		m.log.Warn("tool-out: " + safelog.Value(w))
	}
	toolout.Run(ctx, opts.DataDir, toolCfg, toolout.Interval, m.log)

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), m.effectiveShutdownBudget())
	defer cancel()
	m.shutdownWith(shutdownCtx, srv)
	m.log.Info("менеджер остановлен")
	return nil
}

// shutdownWith останавливает HTTP-сервер и менеджер в одном дедлайне
// параллельно, но контекст менеджера и лок data-dir держит до завершения
// Shutdown (дренажа хендлеров) или исчерпания дедлайна: иначе второй
// менеджер взял бы лок и писал в каталог, пока старые хендлеры ещё работают.
func (m *Manager) shutdownWith(ctx context.Context, srv *http.Server) {
	shutErr := make(chan error, 1)
	go func() { shutErr <- srv.Shutdown(ctx) }()
	m.closeUntilDrained(ctx)
	if err := <-shutErr; err != nil {
		m.log.Warn("HTTP-сервер панели не остановился штатно", "err", safelog.Value(err.Error()))
	}
	m.finishClose()
}

// healthz публичный (нужен docker/systemd healthcheck), поэтому имён наборов
// в ответе нет: только статус и счётчик. Мёртвый autostart — 503.
func (m *Manager) healthz(w http.ResponseWriter) {
	sets := m.store.Sets()
	status, code := "ok", http.StatusOK
	for _, set := range sets {
		if set.Autostart && !m.rt.status(set).Running {
			status, code = "degraded", http.StatusServiceUnavailable
			break
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "sets": len(sets)})
}

// lockDataDir не даёт двум менеджерам делить один реестр.
// Держим flock, а не kill(pid, 0): PID переиспользуется, а в контейнере панель — PID 1 (или 2 при --init).
// Файл не удаляем: unlink превратил бы лок в лок на unlinked inode, и следующий менеджер взял бы новый.
func lockDataDir(dir string) (func(), error) {
	path := filepath.Join(dir, "manager.pid")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := platform.LockFile(f); err != nil {
		if !errors.Is(err, platform.ErrLocked) {
			_ = f.Close()
			return nil, err
		}
		// На Windows блокировка обязательная: чтение чужого pid из
		// заблокированного файла может отказать. pid — только диагностика,
		// поэтому чтение best-effort, а без него сообщение остаётся внятным.
		pid := readLockedPID(f)
		_ = f.Close()
		if pid > 0 {
			return nil, fmt.Errorf("менеджер уже работает (pid %d, %s)", pid, path)
		}
		return nil, fmt.Errorf("менеджер уже работает (%s)", path)
	}
	err = f.Truncate(0)
	if err == nil {
		_, err = fmt.Fprintf(f, "%d\n", os.Getpid())
	}
	if err != nil {
		_ = platform.UnlockFile(f)
		_ = f.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// pid — диагностика, не признак живого владельца: штатная остановка
			// оставляет файл пустым, чтобы мёртвый pid не выглядел актуальным.
			// Truncate до LOCK_UN: писать в файл после снятия лока нельзя.
			_ = f.Truncate(0)
			_ = platform.UnlockFile(f)
			_ = f.Close()
		})
	}, nil
}

// readLockedPID читает pid владельца лока best-effort: на Unix advisory-лок
// чтение не мешает, на Windows mandatory-лок может отдать ошибку — тогда 0.
func readLockedPID(f *os.File) int {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0
	}
	body, err := io.ReadAll(io.LimitReader(f, 32))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	defer func() {
		if rec := recover(); rec != nil {
			m.log.Error("паника в обработчике", "path", safelog.Value(r.URL.Path), "panic", safelog.Value(fmt.Sprint(rec)))
			m.fail(w, r, &httpError{http.StatusInternalServerError, "внутренняя ошибка — повторите; если повторяется, смотрите лог панели"})
		}
	}()
	// Тело любого запроса с телом читается под дедлайном: общего ReadTimeout
	// нет (SSE-стримы живут дольше), а медленное тело JSON-маршрутов иначе
	// держит соединение и горутину. Дедлайн не снимаем: после обработчика
	// сервер дочитывает остаток; следующий запрос на keep-alive ставит свой.
	if hasRequestBody(r) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(loginBodyTimeout))
	}

	// Секрет прокси проверяется один раз на запрос и до hostAllowed: после
	// лимита попыток с IP клиента запрос упирается в 429 ещё до сравнения
	// секрета (включая валидный — окно истечёт), а ошибки другого IP клиента
	// его не блокируют. Запросы без заголовка x-mcp-proxy-secret не запираются:
	// сессии и обычные маршруты продолжают работать во время чужого перебора.
	r = m.auth.withProxyVerdict(r)
	if r.Header.Get("x-mcp-proxy-secret") != "" {
		if _, wait := m.auth.proxySecretOK(r); wait > 0 {
			w.Header().Set("Retry-After", retryAfterSeconds(wait))
			m.fail(w, r, &httpError{http.StatusTooManyRequests, "слишком много попыток входа — повторите позже"})
			return
		}
	}

	if !m.hostAllowed(r) {
		m.fail(w, r, &httpError{http.StatusForbidden, fmt.Sprintf("хост %s не разрешён — добавьте его в MCPRIG_ALLOWED_HOSTS", r.Host)})
		return
	}

	if r.URL.Path == "/healthz" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			m.methodNotAllowed(w, []string{http.MethodGet})
			return
		}
		m.healthz(w)
		return
	}
	if err := m.checkCSRF(r); err != nil {
		m.fail(w, r, err)
		return
	}

	switch r.URL.Path {
	case "/login":
		m.handleLoginPage(w, r)
		return
	case "/api/login":
		m.handleLogin(w, r)
		return
	case "/api/logout":
		m.handleLogout(w, r)
		return
	case "/oauth/callback":
		// Публичный маршрут: браузер человека приходит сюда без сессии панели.
		m.handleAuthCallback(w, r)
		return
	}

	if !m.auth.check(r) {
		m.unauthorized(w, r)
		return
	}
	if m.servePanel(w, r) {
		return
	}
	if r.Method == http.MethodGet && (r.URL.Path == "/ui" || r.URL.Path == "/ui/") {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if err := m.serveRoute(w, r); err != nil {
		m.fail(w, r, err)
	}
}

// ─── auth-страницы ───────────────────────────────────────────────────────────

func (m *Manager) unauthorized(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/ui" || r.URL.Path == "/ui/") {
		// original query (and the browser-preserved #fragment) переживают
		// редирект на страницу входа; /ui ведёт на корень, как и раньше.
		next := "/"
		if r.URL.Path == "/" {
			next = safeNext(r.URL.RequestURI())
		}
		target := "/login"
		if next != "/" {
			target += "?next=" + url.QueryEscape(next)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "нужна авторизация", "login": true})
}

func (m *Manager) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		m.methodNotAllowed(w, []string{http.MethodGet})
		return
	}
	if !m.auth.loginEnabled() {
		// Статус остаётся 404 по контракту, но вместо голого текста — объяснение:
		// парольного входа нет, панель работает через прокси-секрет.
		writeHTML(w, http.StatusNotFound, loginOffTemplate, loginOffPageData(loginLang(r, false), loginTheme(r, false)))
		return
	}
	if m.auth.check(r) {
		http.Redirect(w, r, loginNext(r, false), http.StatusFound)
		return
	}
	writeHTML(w, http.StatusOK, loginTemplate, loginPageDataFor(r, false, ""))
}

func retryAfterSeconds(wait time.Duration) string {
	secs := int((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return strconv.Itoa(secs)
}

func (m *Manager) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		m.methodNotAllowed(w, []string{http.MethodPost})
		return
	}
	if !m.auth.loginEnabled() {
		http.NotFound(w, r)
		return
	}
	ips := m.auth.loginIPs(r)
	isForm := false
	if ct := r.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data") {
		isForm = true
	}
	// Форма читается ParseForm мимо readBody: без общего лимита она принимает
	// до 10 МБ, а без дедлайна клиент держит соединение медленным телом.
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
	// Дедлайн не снимаем на выходе: при оборванном теле http.Server после
	// обработчика дочитывает остаток, и снятый дедлайн снова дал бы slowloris
	// держать соединение. Следующий запрос на keep-alive сам ставит свой дедлайн.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(loginBodyTimeout))

	if wait, blocked := m.auth.loginBlocked(ips); blocked {
		w.Header().Set("Retry-After", retryAfterSeconds(wait))
		if isForm {
			// Форма браузера должна получить оформленную страницу на своём языке,
			// а не сырой JSON: разбираем скрытое поле lang в пределах лимита.
			_ = r.ParseForm()
			writeHTML(w, http.StatusTooManyRequests, loginTemplate, loginPageDataFor(r, true, "tooMany"))
			return
		}
		m.fail(w, r, &httpError{http.StatusTooManyRequests, "слишком много попыток входа — повторите позже"})
		return
	}

	user, password := "", ""
	if isForm {
		if err := r.ParseForm(); err != nil {
			m.auth.loginFailed(ips)
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeHTML(w, http.StatusRequestEntityTooLarge, loginTemplate, loginPageDataFor(r, false, "tooLarge"))
				return
			}
			writeHTML(w, http.StatusBadRequest, loginTemplate, loginPageDataFor(r, false, "badForm"))
			return
		}
		user, password = r.PostFormValue("user"), r.PostFormValue("password")
	} else {
		var body struct {
			User     string `json:"user"`
			Password string `json:"password"`
		}
		if err := decodeJSON(r, &body); err != nil {
			m.auth.loginFailed(ips)
			m.fail(w, r, err)
			return
		}
		user, password = body.User, body.Password
	}
	if user == "" || password == "" {
		m.auth.loginFailed(ips)
		// Пустое поле — ошибка запроса, а не неверный пароль: иначе клиент
		// правит пароль, когда забыл поле.
		if isForm {
			writeHTML(w, http.StatusBadRequest, loginTemplate, loginPageDataFor(r, true, "missing"))
			return
		}
		m.fail(w, r, &httpError{http.StatusBadRequest, "укажите логин и пароль"})
		return
	}
	ok, busy := m.auth.loginCheck(user, password)
	if busy {
		// Очередь на scrypt заполнена: пароль даже не проверялся.
		w.Header().Set("Retry-After", "5")
		if isForm {
			writeHTML(w, http.StatusTooManyRequests, loginTemplate, loginPageDataFor(r, true, "tooMany"))
			return
		}
		m.fail(w, r, &httpError{http.StatusTooManyRequests, "слишком много попыток входа — повторите позже"})
		return
	}
	if !ok {
		m.auth.loginFailed(ips)
		if isForm {
			writeHTML(w, http.StatusUnauthorized, loginTemplate, loginPageDataFor(r, true, "bad"))
			return
		}
		m.fail(w, r, &httpError{http.StatusUnauthorized, "неверный логин или пароль — проверьте раскладку и Caps Lock"})
		return
	}
	m.auth.loginOK(ips)
	name := m.auth.startSession(w, r)
	if isForm {
		http.Redirect(w, r, loginNext(r, true), http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": name})
}

func (m *Manager) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		m.methodNotAllowed(w, []string{http.MethodPost})
		return
	}
	m.auth.clearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ─── роутер ──────────────────────────────────────────────────────────────────

type request struct {
	w    http.ResponseWriter
	r    *http.Request
	args []string
}

type handlerFunc func(*request) error

type route struct {
	re      *regexp.Regexp
	methods map[string]handlerFunc
}

// setPattern — NAME_PATTERN из контракта.
const setPattern = `([a-z0-9][a-z0-9_-]{0,63})`

func (m *Manager) buildRoutes() []route {
	mk := func(pattern string, methods map[string]handlerFunc) route {
		return route{re: regexp.MustCompile(pattern), methods: methods}
	}
	return []route{
		mk(`^/api/state$`, map[string]handlerFunc{http.MethodGet: m.apiState}),
		mk(`^/api/calls$`, map[string]handlerFunc{http.MethodGet: m.apiCalls}),
		mk(`^/api/stats$`, map[string]handlerFunc{http.MethodGet: m.apiStats}),
		mk(`^/api/import$`, map[string]handlerFunc{http.MethodPost: m.apiImport}),
		mk(`^/api/export/registry$`, map[string]handlerFunc{http.MethodGet: m.apiExportRegistry}),
		mk(`^/api/export$`, map[string]handlerFunc{http.MethodGet: m.apiExportSet}),
		mk(`^/api/env$`, map[string]handlerFunc{http.MethodGet: m.apiEnvList}),
		mk(`^/api/env/([A-Za-z_][A-Za-z0-9_]*)$`, map[string]handlerFunc{
			http.MethodPut: m.apiEnvPut, http.MethodDelete: m.apiEnvDelete,
		}),
		mk(`^/api/servers/`+setPattern+`/probe$`, map[string]handlerFunc{http.MethodPost: m.apiProbe}),
		mk(`^/api/browse$`, map[string]handlerFunc{http.MethodPost: m.apiBrowseOpen}),
		mk(`^/api/browse/([0-9a-f]{16})$`, map[string]handlerFunc{
			http.MethodGet: m.apiBrowseGet, http.MethodDelete: m.apiBrowseClose,
		}),
		mk(`^/api/browse/([0-9a-f]{16})/(tool|resource|prompt)$`, map[string]handlerFunc{http.MethodPost: m.apiBrowseCall}),
		mk(`^/api/servers$`, map[string]handlerFunc{
			http.MethodGet: m.apiServersList, http.MethodPost: m.apiServerAdd,
		}),
		mk(`^/api/servers/`+setPattern+`$`, map[string]handlerFunc{
			http.MethodPut: m.apiServerUpdate, http.MethodDelete: m.apiServerDelete,
		}),
		mk(`^/api/sets/`+setPattern+`/keys$`, map[string]handlerFunc{
			http.MethodGet: m.apiKeys, http.MethodPost: m.apiKeyIssue,
		}),
		mk(`^/api/sets/`+setPattern+`/keys/([A-Za-z0-9_-]{1,32})$`, map[string]handlerFunc{
			http.MethodPatch: m.apiKeyNote, http.MethodDelete: m.apiKeyRevoke,
		}),
		mk(`^/api/sets/`+setPattern+`/servers$`, map[string]handlerFunc{http.MethodGet: m.apiSetServers}),
		mk(`^/api/sets/`+setPattern+`/servers/`+setPattern+`/authorize$`, map[string]handlerFunc{
			http.MethodPost: m.apiServerAuthorize,
		}),
		mk(`^/api/sets/`+setPattern+`/servers/`+setPattern+`/authorize/status$`, map[string]handlerFunc{
			http.MethodGet: m.apiAuthorizeStatus,
		}),
		mk(`^/api/sets/`+setPattern+`/servers/`+setPattern+`/logs$`, map[string]handlerFunc{http.MethodGet: m.apiServerLogs}),
		mk(`^/api/sets/`+setPattern+`/tools$`, map[string]handlerFunc{http.MethodGet: m.apiSetTools}),
		mk(`^/api/sets/`+setPattern+`/skills$`, map[string]handlerFunc{
			http.MethodGet: m.apiSetSkills, http.MethodPost: m.apiSkillCreate,
		}),
		mk(`^/api/sets/`+setPattern+`/tools/approve$`, map[string]handlerFunc{http.MethodPost: m.apiSetToolsApprove}),
		mk(`^/api/sets/`+setPattern+`/skills/approve$`, map[string]handlerFunc{http.MethodPost: m.apiSetSkillsApprove}),
		// Именованный скилл — после approve: иначе «approve» перехватил бы
		// общий маршрут и POST на одобрение получал бы 405.
		mk(`^/api/sets/`+setPattern+`/skills/(.+)$`, map[string]handlerFunc{
			http.MethodGet: m.apiSkillGet, http.MethodPut: m.apiSkillUpdate, http.MethodDelete: m.apiSkillDelete,
		}),
		mk(`^/api/sets/`+setPattern+`/prompt$`, map[string]handlerFunc{http.MethodPost: m.apiSetPrompt}),
		mk(`^/api/sets/`+setPattern+`/logs$`, map[string]handlerFunc{http.MethodGet: m.apiSetLogs}),
		mk(`^/api/sets/`+setPattern+`/reload$`, map[string]handlerFunc{http.MethodPost: m.apiSetReload}),
		mk(`^/api/sets/`+setPattern+`/(start|stop|restart)$`, map[string]handlerFunc{http.MethodPost: m.apiSetAction}),
		mk(`^/api/sets$`, map[string]handlerFunc{
			http.MethodGet: m.apiSetsList, http.MethodPost: m.apiSetAdd,
		}),
		mk(`^/api/sets/`+setPattern+`$`, map[string]handlerFunc{
			http.MethodPut: m.apiSetUpdate, http.MethodDelete: m.apiSetDelete,
		}),
	}
}

func (m *Manager) serveRoute(w http.ResponseWriter, r *http.Request) error {
	for _, rt := range m.routes {
		args := rt.re.FindStringSubmatch(r.URL.Path)
		if args == nil {
			continue
		}
		h, ok := rt.methods[r.Method]
		if !ok {
			m.methodNotAllowed(w, methodNames(rt.methods))
			return nil
		}
		return h(&request{w: w, r: r, args: args[1:]})
	}
	return &httpError{http.StatusNotFound, "not found"}
}

func methodNames(methods map[string]handlerFunc) []string {
	out := make([]string, 0, len(methods))
	for name := range methods {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (m *Manager) methodNotAllowed(w http.ResponseWriter, allowed []string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "метод не разрешён"})
}

// ─── ошибки ──────────────────────────────────────────────────────────────────

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func badRequest(msg string) error { return &httpError{http.StatusBadRequest, msg} }
func notFound(msg string) error   { return &httpError{http.StatusNotFound, msg} }
func conflict(msg string) error   { return &httpError{http.StatusConflict, msg} }
func serverError(msg string) error {
	return &httpError{http.StatusInternalServerError, msg}
}

func (m *Manager) fail(w http.ResponseWriter, r *http.Request, err error) {
	// Неизвестная ошибка — не «кривой запрос»: 400 с её текстом отдавал
	// клиенту внутренности, а в лог не писал ничего.
	status, msg := http.StatusInternalServerError, "внутренняя ошибка, подробности в логе"
	var he *httpError
	var ce *conflictErr
	var pathErr *fs.PathError
	switch {
	case errors.As(err, &he):
		status, msg = he.status, he.msg
	case errors.Is(err, errBrowseGone):
		status, msg = http.StatusNotFound, errBrowseGone.Error()
	case errors.As(err, &ce):
		status, msg = http.StatusConflict, ce.msg
	case errors.Is(err, registry.ErrInvalid):
		// Кривое тело — вина клиента: причина в ответе, чтобы он её исправил.
		status, msg = http.StatusBadRequest, err.Error()
	case errors.As(err, &pathErr):
		status, msg = http.StatusInternalServerError, "внутренняя ошибка — повторите; если повторяется, смотрите лог панели"
	case errors.Is(err, context.Canceled):
		// Клиент ушёл посреди запроса: ответа ждать некому, а недоставка —
		// не ошибка сервера и в журнал не идёт.
		return
	}
	if status >= 500 {
		m.log.Error("ошибка API", "method", safelog.Value(r.Method), "path", safelog.Value(r.URL.Path), "status", status, "err", safelog.Value(err.Error()))
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func (m *Manager) checkCSRF(r *http.Request) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return nil
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "cross-site" {
		return &httpError{http.StatusForbidden, "запрос пришёл с чужого сайта — откройте панель по её адресу"}
	}
	origin := r.Header.Get("Origin")
	switch {
	case origin == "null":
		// null значит «источник неизвестен» — песочница, file:// или клиент,
		// который не браузер. Украсть можно только неявную власть, а она у
		// запроса одна — сессионная cookie; без неё запрос равен запросу без
		// Origin и проходит, с ней — отказ.
		if r.URL.Path == "/api/login" {
			break
		}
		if _, err := r.Cookie(sessionCookie); err == nil {
			m.log.Warn("csrf: Origin: null с сессионной cookie", "path", safelog.Value(r.URL.Path),
				"ua", safelog.Value(r.UserAgent()))
			return &httpError{http.StatusForbidden, "Origin: null не принимается — откройте панель по её адресу"}
		}
		// null без cookie — источник неизвестен, но власти у запроса нет:
		// в лог, чтобы такой клиент было видно, и дальше по общему пути.
		m.log.Info("csrf: Origin: null без cookie — запрос обслужен", "path", safelog.Value(r.URL.Path),
			"ua", safelog.Value(r.UserAgent()))
	case origin != "":
		u, err := url.Parse(origin)
		if err != nil || !m.originMatches(u, r) {
			// Значения в лог: без них отказ не отладить с чужой машины.
			m.log.Warn("csrf: origin не совпал", "origin", safelog.Value(origin), "host", safelog.Value(r.Host),
				"x-forwarded-host", safelog.Value(r.Header.Get("X-Forwarded-Host")), "path", safelog.Value(r.URL.Path),
				"ua", safelog.Value(r.UserAgent()))
			return &httpError{http.StatusForbidden, "origin не совпадает с хостом"}
		}
	case r.URL.Path != "/api/login":
		if _, err := r.Cookie(sessionCookie); err == nil {
			// Браузер шлёт Origin на каждый небезопасный запрос; его отсутствие при
			// сессионной cookie — подделка. Вход сюда не попадает: пароль всё равно
			// проверяется, а старая cookie не должна превращать вход в 403.
			return &httpError{http.StatusForbidden, "не хватает заголовка Origin"}
		}
		if site != "" {
			// Sec-Fetch-Site ставят только браузеры, и они же всегда шлют Origin:
			// пара «fetch-заголовок есть, Origin нет» — не браузер, а подделка.
			return &httpError{http.StatusForbidden, "браузерный запрос без Origin — отказ"}
		}
	}
	if r.ContentLength != 0 && r.URL.Path != "/api/login" && !isJSON(r.Header.Get("Content-Type")) {
		return badRequest("тело запроса должно быть JSON")
	}
	return nil
}

// originAuthority — источник так, как его видит браузер: схема, хост, порт.
// Порт схемы по умолчанию, чтобы https://example.com и https://example.com:443
// были одним источником.
type originAuthority struct{ scheme, host, port string }

func authorityOf(u *url.URL) originAuthority {
	host, port := splitAuthority(u.Host, u.Scheme)
	return originAuthority{scheme: strings.ToLower(u.Scheme), host: host, port: port}
}

func splitAuthority(hostport, scheme string) (host, port string) {
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return strings.ToLower(strings.Trim(h, "[]")), p
	}
	port = "80"
	if strings.EqualFold(scheme, "https") {
		port = "443"
	}
	return strings.ToLower(strings.Trim(hostport, "[]")), port
}

// originMatches сверяет Origin целиком — схему, хост и порт. Сравнение без
// порта пропускало подделку с http://localhost:3000 на http://localhost:9091:
// это один сайт, браузер шлёт cookie, и панель считала источник своим.
// MCPRIG_ALLOWED_HOSTS здесь не участвует: это имена самой панели, не источники.
func (m *Manager) originMatches(u *url.URL, r *http.Request) bool {
	want := authorityOf(u)
	if want.scheme != "http" && want.scheme != "https" {
		return false
	}
	for _, got := range m.requestAuthorities(r) {
		if got == want {
			return true
		}
	}
	return false
}

// requestAuthorities — origin'ы, которыми клиент видит запрос: сам Host и
// публичное имя прокси. За TLS-прокси до Go доходит http, поэтому https-схема
// считается своей при доверенном пире (см. trustsProxy) либо при собственном
// TLS панели; иначе https-Origin на http-запросе — отказ.
// X-Forwarded-* от прочих пиров игнорируются: иначе любой клиент подделал бы
// публичное имя и снял проверку Origin.
// Как только https признан своим, http-Origin отбрасывается целиком.
func (m *Manager) requestAuthorities(r *http.Request) []originAuthority {
	trustProxy := m.auth.trustsProxy(r)
	scheme := "http"
	if secureRequest(r, trustProxy) || trustProxy {
		scheme = "https"
	}
	host, port := splitAuthority(r.Host, scheme)
	out := []originAuthority{{scheme: scheme, host: host, port: port}}
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" && trustProxy {
		fwdHost, fwdPort := splitAuthority(fwd, "https")
		if p := r.Header.Get("X-Forwarded-Port"); p != "" && !hasPort(fwd) {
			fwdPort = p
		}
		out = append(out, originAuthority{scheme: "https", host: fwdHost, port: fwdPort})
	}
	return out
}

func hasPort(hostport string) bool {
	_, _, err := net.SplitHostPort(hostport)
	return err == nil
}

// hostAllowed — то же послабление для самого Host: прокси переписывает его на
// внутренний адрес, а публичное имя приходит в X-Forwarded-Host. Заголовку
// верим только от доверенного пира (trustsProxy): иначе подделанный заголовок
// снял бы защиту от rebinding.
func (m *Manager) hostAllowed(r *http.Request) bool {
	if m.auth.hostOK(r.Host) {
		return true
	}
	if !m.auth.trustsProxy(r) {
		return false
	}
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		return m.auth.hostOK(fwd)
	}
	return false
}

func isJSON(contentType string) bool {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	return contentType == "application/json" || strings.HasSuffix(contentType, "+json")
}

// ─── тело и ответы ───────────────────────────────────────────────────────────

// hasRequestBody reports whether the request may carry a body worth a read
// deadline; bodyless GET/HEAD keep the connection deadline untouched.
func hasRequestBody(r *http.Request) bool {
	return r.ContentLength != 0 || (r.Body != nil && r.Body != http.NoBody)
}

func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, &httpError{http.StatusRequestEntityTooLarge, "тело запроса больше 1 МБ"}
		}
		return nil, badRequest("не удалось прочитать тело запроса")
	}
	if len(body) > maxBody {
		return nil, badRequest("тело запроса больше 1 МБ")
	}
	return body, nil
}

func decodeJSON(r *http.Request, v any) error {
	body, err := readBody(r)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return badRequest("тело запроса должно быть JSON")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return badRequest("тело запроса должно быть JSON")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// ─── представления ──────────────────────────────────────────────────────────

type setView struct {
	registry.PublicSetEntry
	Runtime RuntimeStatus `json:"runtime"`
	// KeyMark — метка основного ключа ровно в той форме, в какой он уходит
	// в статистику: подпись ключа, иначе `key:<mark>`. Панель сопоставляет
	// строку статистики с ключом. Пусто у открытого набора: ключа нет, метки нет.
	KeyMark string `json:"keyMark"`
	// ReloadError — правка уже в реестре, но процесс набора не применил её без
	// перезапуска: ответ 200 отдаёт причину полем, а не теряет правку.
	ReloadError string `json:"reloadError,omitempty"`
	// DurabilityError — reload продолжен, но fsync каталога после записи
	// servers.json/reload.request не подтверждён.
	DurabilityError string `json:"durabilityError,omitempty"`
}

func (m *Manager) setView(set *registry.Set) setView {
	v := setView{PublicSetEntry: registry.PublicSet(set), Runtime: m.rt.status(set)}
	if tokens := registry.ActiveTokens(set.Keys); !set.Open && len(tokens) > 0 {
		fp := stats.Fingerprint(tokens[0])
		// keyMark — ровно та метка, под которой ключ виден в статистике:
		// подпись ключа (её набор ставит клиентом), иначе отпечаток.
		v.KeyMark = "key:" + fp
		if name := clientNames(set.Keys)[fp]; name != "" {
			v.KeyMark = name
		}
	}
	return v
}

func (m *Manager) setViews() []setView {
	sets := m.store.Sets()
	out := make([]setView, 0, len(sets))
	for _, set := range sets {
		out = append(out, m.setView(set))
	}
	return out
}

type envVar struct {
	Name   string `json:"name"`
	Set    bool   `json:"set"`
	Used   bool   `json:"used"`
	Source string `json:"source,omitempty"`
}

// ─── state / import / export ─────────────────────────────────────────────────

func (m *Manager) apiState(req *request) error {
	firstPort, _ := registry.PortRange()
	writeJSON(req.w, http.StatusOK, map[string]any{
		"servers":   maskServerSecrets(serversOrEmpty(m.store.Servers())),
		"sets":      m.setViews(),
		"firstPort": firstPort,
		// версия бинаря: панель печатает её в статусбаре
		"version": m.version,
		// режим входа: панель по нему решает, показывать ли «Выйти».
		"authMode": m.auth.mode,
	})
	return nil
}

func (m *Manager) apiImport(req *request) error {
	var body struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := decodeJSON(req.r, &body); err != nil {
		return err
	}
	if body.MCPServers == nil {
		return badRequest("нужен объект mcpServers")
	}
	if name, found := importRefsReserved(body.MCPServers); found {
		if strings.HasPrefix(name, "{file:") {
			return badRequest(name + ": ссылка {file:…} не поддерживается — подключите секрет через ${VAR}")
		}
		return reservedRefError(name)
	}
	added, skipped := m.store.Import(body.MCPServers)
	if added == nil {
		added = []string{}
	}
	if skipped == nil {
		skipped = []registry.Skip{}
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"added": added, "skipped": skipped})
	return nil
}

type seedSet struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Port        int      `json:"port"`
	Servers     []string `json:"servers"`
	Autostart   bool     `json:"autostart,omitempty"`
	Resume      bool     `json:"resume,omitempty"`
	Open        bool     `json:"open,omitempty"`
}

func (m *Manager) apiExportRegistry(req *request) error {
	sets := m.store.Sets()
	out := struct {
		Version int               `json:"version"`
		Servers []registry.Server `json:"servers"`
		Sets    []seedSet         `json:"sets"`
	}{
		Version: 1,
		Servers: serversOrEmpty(m.store.Servers()),
		Sets:    make([]seedSet, 0, len(sets)),
	}
	for _, set := range sets {
		out.Sets = append(out.Sets, seedSet{
			ID:          set.ID,
			Name:        set.Name,
			Description: set.Description,
			Port:        set.Port,
			Servers:     set.Servers,
			Autostart:   set.Autostart,
			Resume:      set.Resume,
			Open:        set.Open,
		})
	}
	writeJSON(req.w, http.StatusOK, out)
	return nil
}

func (m *Manager) apiExportSet(req *request) error {
	id := req.r.URL.Query().Get("set")
	if id == "" {
		return badRequest("нужен параметр set")
	}
	if m.store.Set(id) == nil {
		return notFound("набор " + id + " не найден")
	}
	body, err := m.store.ExportSet(id)
	if err != nil {
		return err
	}
	writeJSON(req.w, http.StatusOK, body)
	return nil
}

// ─── env ─────────────────────────────────────────────────────────────────────

// scrubClientError убирает из текста ошибки абсолютный путь каталога данных и
// раскрытые секреты; в журнал по-прежнему идёт полный err.
func (m *Manager) scrubClientError(err error, secrets []string) string {
	text := err.Error()
	if m.rt.dataDir != "" {
		text = strings.ReplaceAll(text, m.rt.dataDir+string(os.PathSeparator), "")
	}
	return config.ScrubSecrets(text, secrets)
}

// scrubServerError — 500-ответ для клиента без абсолютного dataDir и секретов:
// причина остаётся, а полная ошибка с путём пишется в журнал здесь же.
func (m *Manager) scrubServerError(what string, err error, secrets []string) error {
	m.log.Error("ошибка операции", "what", safelog.Value(what), "err", safelog.Value(err.Error()))
	return serverError(what + ": " + m.scrubClientError(err, secrets))
}

// shortValueRedacted — generic-причина для env-путей PUT/DELETE и OpenBao:
// явно известное значение короче 8 байт нельзя вернуть даже частью (в токене
// или escaped-форме), а остальной текст ошибки для него не сохраняется.
// Маркер `***` в начале, чтобы усечение длинного ответа/строки не срезало его.
// Имя без Secret/Key/Pass намеренно: gosec G101 не должен видеть в константе
// новый секрет.
const shortValueRedacted = "*** детали ошибки скрыты (короткий секрет)"

// hasShortExplicit проверяет явно переданные значения по правилам env-маски:
// trim и Bearer-схема, непустое значение короче 8 байт требует generic.
func hasShortExplicit(values ...string) bool {
	for _, value := range values {
		value = scrubValueForm(value)
		if value != "" && len(value) < 8 {
			return true
		}
	}
	return false
}

// logEnvError — причина для журнала: путь dataDir остаётся (для разбора на
// хосте), секреты окружения вырезаны, переводы строк убраны safelog.Value.
// Короткое явно известное значение env даёт generic-причину без путей/деталей.
func (m *Manager) logEnvError(err error, extra ...string) string {
	if hasShortExplicit(extra...) {
		return safelog.Value(shortValueRedacted)
	}
	return safelog.Value(config.ScrubSecrets(err.Error(), m.envSecrets(extra...)))
}

// scrubEnvError — очистка ошибки env-пути для клиента: короткое явно
// известное значение заменяет детали generic-причиной, длинное идёт прежним
// путём (dataDir снят, известные секреты замаскированы).
func (m *Manager) scrubEnvError(err error, value string) string {
	if hasShortExplicit(value) {
		return shortValueRedacted
	}
	return m.scrubClientError(err, m.envSecrets(value))
}

// appendScrubValue добавляет значение к списку маскировки по тем же
// правилам, что config.Server.Secrets: короткие строки не маскируются, а
// значение под Bearer-схемой сравнивается без неё.
func appendScrubValue(out []string, value string) []string {
	value = scrubValueForm(value)
	if len(value) >= 8 {
		out = append(out, value)
	}
	return out
}

func scrubValueForm(value string) string {
	value = strings.TrimSpace(value)
	if low := strings.ToLower(value); strings.HasPrefix(low, "bearer ") {
		value = strings.TrimSpace(value[len("bearer "):])
	}
	return value
}

// envSecrets — секреты всех наборов и env.json: ошибка /api/env не должна
// цитировать ни ключ из окружения серверов, ни сохранённую переменную.
func (m *Manager) envSecrets(extra ...string) []string {
	sets := m.store.Sets()
	out := make([]string, 0, len(sets)*3+len(extra))
	for _, set := range sets {
		out = append(out, m.setSecrets(set)...)
	}
	if m.sec != nil && m.sec.local != nil {
		m.sec.local.mu.Lock()
		for _, v := range m.sec.local.values {
			out = appendScrubValue(out, v)
		}
		m.sec.local.mu.Unlock()
	}
	for _, v := range extra {
		out = appendScrubValue(out, v)
	}
	return out
}

func (m *Manager) apiEnvList(req *request) error {
	names := envRefs(m.store.Servers())
	used := make(map[string]bool, len(names))
	for _, name := range names {
		used[name] = true
	}
	// Сохранённое имя без ссылок тоже в списке: иначе забыть его можно только
	// зная наизусть, а значение так и живёт в env.json.
	for _, name := range m.sec.StoredNames() {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	got := m.sec.Resolve(names)
	vars := make([]envVar, 0, len(names))
	// Используемые — сверху: остальные это хвост, который пора забыть.
	for _, wantUsed := range []bool{true, false} {
		for i, name := range names {
			if used[name] != wantUsed {
				continue
			}
			vars = append(vars, envVar{Name: name, Set: got[i].value != "", Used: used[name], Source: got[i].source})
		}
	}
	resp := map[string]any{"vars": vars}
	if remoteErr := m.sec.RemoteError(); remoteErr != "" {
		extra := make([]string, 0, len(got))
		for _, g := range got {
			extra = appendScrubValue(extra, g.value)
		}
		resp["remoteError"] = m.scrubClientError(errors.New(remoteErr), m.envSecrets(extra...))
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

func (m *Manager) apiEnvPut(req *request) error {
	name := req.args[0]
	var body struct {
		Value string `json:"value"`
		Store string `json:"store"`
	}
	if err := decodeJSON(req.r, &body); err != nil {
		return err
	}
	if body.Value == "" {
		return badRequest(fmt.Sprintf("поле %s не может быть пустым", name))
	}
	source, err := m.sec.Set(name, body.Value, body.Store)
	if err != nil {
		var ve *secretValidationError
		if errors.As(err, &ve) {
			return badRequest(err.Error())
		}
		clean := m.scrubEnvError(err, body.Value)
		if atomicfile.Committed(err) {
			m.log.Error("секрет сохранён, но durability не подтверждена", "name", safelog.Value(name), "source", source, "err", m.logEnvError(err, body.Value))
			restarted, failed, skipped := m.restartSetsUsingEnv(name)
			resp := map[string]any{
				"name": name, "set": true, "source": source, "partial": true,
				"restarted": restarted, "skipped": skipped,
				"error":           fmt.Sprintf("секрет %s записан, но запись на диск не подтверждена (durability): %s", name, clean),
				"durabilityError": clean,
			}
			if len(failed) > 0 {
				resp["reloadErrors"] = failed
			}
			writeJSON(req.w, http.StatusInternalServerError, resp)
			return nil
		}
		m.log.Error("секрет не сохранён", "name", safelog.Value(name), "err", m.logEnvError(err, body.Value))
		return serverError("не удалось сохранить секрет " + name + ": " + clean)
	}
	restarted, failed, skipped := m.restartSetsUsingEnv(name)
	resp := map[string]any{
		"name": name, "set": true, "source": source, "restarted": restarted, "skipped": skipped,
	}
	if len(failed) > 0 {
		resp["reloadErrors"] = failed
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

func (m *Manager) apiEnvDelete(req *request) error {
	name := req.args[0]
	removed, source, value, err := m.sec.DeleteFrom(name, req.r.URL.Query().Get("store"))
	if err != nil {
		var ve *secretValidationError
		if errors.As(err, &ve) {
			return badRequest(err.Error())
		}
		clean := m.scrubEnvError(err, value)
		if atomicfile.Committed(err) {
			m.log.Error("секрет удалён, но durability не подтверждена", "name", safelog.Value(name), "source", source, "err", m.logEnvError(err, value))
			restarted, failed, skipped := m.restartSetsUsingEnv(name)
			resp := map[string]any{
				"name": name, "removed": removed, "source": source, "partial": true,
				"restarted": restarted, "skipped": skipped,
				"error":           fmt.Sprintf("секрет %s удалён, но запись на диск не подтверждена (durability): %s", name, clean),
				"durabilityError": clean,
			}
			if len(failed) > 0 {
				resp["reloadErrors"] = failed
			}
			writeJSON(req.w, http.StatusInternalServerError, resp)
			return nil
		}
		if removed {
			msg := "секрет " + name + " удалён частично (из " + source + "), но копия на диске не обновлена: " + clean
			m.log.Error("секрет удалён частично", "name", safelog.Value(name), "source", source, "err", m.logEnvError(err, value))
			writeJSON(req.w, http.StatusInternalServerError, map[string]any{
				"error": msg, "partial": true, "removed": removed, "source": source,
			})
			return nil
		}
		m.log.Error("секрет не удалён", "name", safelog.Value(name), "err", m.logEnvError(err, value))
		return serverError("не удалось удалить секрет " + name + ": " + clean)
	}
	restarted, failed, skipped := m.restartSetsUsingEnv(name)
	resp := map[string]any{
		"name": name, "removed": removed, "source": source, "restarted": restarted, "skipped": skipped,
	}
	if len(failed) > 0 {
		resp["reloadErrors"] = failed
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// ─── probe / browse ──────────────────────────────────────────────────────────

func (m *Manager) apiProbe(req *request) error {
	name := req.args[0]
	srv := m.store.Server(name)
	if srv == nil {
		return notFound("сервер " + name + " не найден")
	}
	writeJSON(req.w, http.StatusOK, m.probeServer(req.r.Context(), srv))
	return nil
}

func (m *Manager) apiBrowseOpen(req *request) error {
	var body struct {
		Server string          `json:"server"`
		Entry  json.RawMessage `json:"entry"`
	}
	if err := decodeJSON(req.r, &body); err != nil {
		return err
	}
	srv := m.store.Server(body.Server)
	if body.Server == "" && len(body.Entry) > 0 {
		var entry config.Server
		if err := json.Unmarshal(body.Entry, &entry); err != nil {
			return badRequest("entry: ожидался объект сервера")
		}
		if entry.Name == "" {
			return badRequest("entry: нужно имя сервера")
		}
		srv = &entry
	}
	if srv == nil {
		return badRequest("нужен server или entry")
	}
	// entry приходит из тела, минуя реестр: без проверки кнопка browse
	// запускает сервер, который набор отверг бы.
	if err := checkReservedRefs(body.Entry); err != nil {
		return err
	}
	if msg := srv.Check(); msg != "" {
		// entry приходит из тела: текст Check повторяет значения полей, и ключ
		// из env/подстановки не должен уйти в ответ до browse.open.
		expanded := expandServer(srv, m.sec)
		return badRequest(config.ScrubSecrets(msg, panelServerSecrets(expanded, m.opts.DataDir, m.store.Sets())))
	}
	view, err := m.browse.open(req.r.Context(), srv)
	if err != nil {
		// Все 8 сессий заняты — временное состояние ёмкости (409, как занятый
		// порт), а не сбой upstream-сервера.
		if errors.Is(err, errBrowseLimit) {
			return conflict(errBrowseLimit.Error())
		}
		return &httpError{http.StatusBadGateway, truncate(err.Error(), 800)}
	}
	writeJSON(req.w, http.StatusOK, view)
	return nil
}

func (m *Manager) apiBrowseGet(req *request) error {
	view, err := m.browse.get(req.args[0])
	if err != nil {
		return err
	}
	writeJSON(req.w, http.StatusOK, view)
	return nil
}

func (m *Manager) apiBrowseClose(req *request) error {
	if !m.browse.close(req.args[0]) {
		return errBrowseGone
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"closed": true})
	return nil
}

func (m *Manager) apiBrowseCall(req *request) error {
	id, action := req.args[0], req.args[1]
	var body struct {
		Name string         `json:"name"`
		URI  string         `json:"uri"`
		Args map[string]any `json:"args"`
	}
	if err := decodeJSON(req.r, &body); err != nil {
		return err
	}
	var (
		result any
		err    error
	)
	switch action {
	case "tool":
		if body.Name == "" {
			return badRequest("нужно имя инструмента")
		}
		result, err = m.browse.callTool(req.r.Context(), id, body.Name, body.Args)
	case "resource":
		if body.URI == "" {
			return badRequest("нужен uri")
		}
		result, err = m.browse.readResource(req.r.Context(), id, body.URI)
	case "prompt":
		if body.Name == "" {
			return badRequest("нужно имя промпта")
		}
		promptArgs := make(map[string]string, len(body.Args))
		for k, v := range body.Args {
			if s, ok := v.(string); ok {
				promptArgs[k] = s
			} else {
				promptArgs[k] = fmt.Sprint(v)
			}
		}
		result, err = m.browse.getPrompt(req.r.Context(), id, body.Name, promptArgs)
	}
	if err != nil {
		if errors.Is(err, errBrowseGone) {
			return err
		}
		if errors.Is(err, errBrowseDenied) || errors.Is(err, errBrowseQuarantined) || errors.Is(err, errBrowseNoDescriptor) {
			return &httpError{http.StatusForbidden, truncate(err.Error(), 800)}
		}
		return &httpError{http.StatusBadGateway, truncate(err.Error(), 800)}
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"result": result})
	return nil
}

// ─── servers ─────────────────────────────────────────────────────────────────

// checkReservedRefs отбивает сервер, который подставляет служебную ${VAR}
// менеджера: значение ушло бы в env набора или в URL при probe/browse.
func checkReservedRefs(raw json.RawMessage) error {
	var srv config.Server
	if err := json.Unmarshal(raw, &srv); err != nil {
		return nil //nolint:nilerr // кривой JSON отклонит store
	}
	if names := reservedRefs(&srv); len(names) > 0 {
		return reservedRefError(names[0])
	}
	if key, ok := fileRefs(&srv); ok {
		return fileRefError(key)
	}
	return nil
}

func reservedRefError(name string) error {
	return badRequest(fmt.Sprintf("переменная ${%s} — служебная, её нельзя подставлять в сервер", name))
}

func fileRefError(key string) error {
	return badRequest(fmt.Sprintf("ссылка {file:…} в %s отклонена: файл читается с диска; подключите секрет через ${VAR}", key))
}

// importRefsReserved ищет служебные ${VAR} в сырых записях mcpServers.
// Значения разбираются, а не ищутся текстом: имя может прийти с \u-escape.
func importRefsReserved(entries map[string]json.RawMessage) (string, bool) {
	for _, raw := range entries {
		seen := map[string]bool{}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			continue
		}
		switch trimmed[0] {
		case '{':
			var srv config.Server
			if json.Unmarshal(trimmed, &srv) != nil {
				continue
			}
			if key, ok := fileRefs(&srv); ok {
				return "{file:…} в " + key, true
			}
			for _, name := range serverEnvRefs(&srv) {
				seen[name] = true
			}
		case '"':
			var text string
			if json.Unmarshal(trimmed, &text) == nil {
				addRefs(seen, text)
			}
		case '[':
			var argv []string
			if json.Unmarshal(trimmed, &argv) == nil {
				for _, part := range argv {
					addRefs(seen, part)
				}
			}
		}
		for name := range seen {
			if reservedSecret(name) {
				return name, true
			}
		}
	}
	return "", false
}

func (m *Manager) apiServersList(req *request) error {
	writeJSON(req.w, http.StatusOK, maskServerSecrets(serversOrEmpty(m.store.Servers())))
	return nil
}

// rejectSetFields отбивает set/sets в теле сервера: состав набора меняется не
// здесь, и молчаливое «поле пропущено» выглядело как применённая правка.
func rejectSetFields(body []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return nil //nolint:nilerr // malformed JSON is rejected by AddServer/UpdateServer
	}
	for _, key := range []string{"set", "sets"} {
		if _, ok := fields[key]; ok {
			return badRequest("поле " + key + " не поддерживается: создайте или измените сервер, затем задайте состав через PUT /api/sets/<id> {\"servers\":[...]}")
		}
	}
	return nil
}

func (m *Manager) apiServerAdd(req *request) error {
	body, err := readBody(req.r)
	if err != nil {
		return err
	}
	if len(body) == 0 || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return badRequest("тело запроса должно быть JSON")
	}
	if err := rejectSetFields(body); err != nil {
		return err
	}
	if err := checkReservedRefs(body); err != nil {
		return err
	}
	var name struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(body, &name)
	if name.Name != "" && m.store.Server(name.Name) != nil {
		return conflict("сервер " + name.Name + " уже есть в наборе")
	}
	srv, err := m.store.AddServer(json.RawMessage(body))
	if err != nil {
		if strings.Contains(err.Error(), "уже есть") {
			return conflict(err.Error())
		}
		return err
	}
	writeJSON(req.w, http.StatusCreated, maskServer(srv))
	return nil
}

func (m *Manager) apiServerUpdate(req *request) error {
	name := req.args[0]
	if m.store.Server(name) == nil {
		return notFound("сервер " + name + " не найден")
	}
	body, err := readBody(req.r)
	if err != nil {
		return err
	}
	if err := rejectSetFields(body); err != nil {
		return err
	}
	if err := checkReservedRefs(body); err != nil {
		return err
	}
	old := m.store.Server(name)
	srv, err := m.store.UpdateServer(name, json.RawMessage(body))
	if err != nil {
		return err
	}
	// Правка сервера больше не рестартит набор целиком: процесс сам пересоздаёт
	// сервер, у которого сменились command/url, и дёргает остальные на месте.
	// Окружение — исключение: процесс набора получает его при старте, поэтому
	// env/envAllow требуют перезапуска наборов с этим сервером.
	var reloaded []string
	var reloadErrors map[string]string
	if envChanged(old, srv) {
		reloaded, reloadErrors = m.restartSetsUsing(name)
	} else {
		reloaded, reloadErrors = m.reloadSetsUsing(name)
	}
	raw, err := json.Marshal(maskServer(srv))
	if err != nil {
		return err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	out["reloaded"] = reloaded
	// Алиас на один релиз: клиенты, написанные до переименования, читают
	// restarted как список наборов, которые панель обновила после правки.
	out["restarted"] = reloaded
	if len(reloadErrors) > 0 {
		out["reloadErrors"] = reloadErrors
	}
	writeJSON(req.w, http.StatusOK, out)
	return nil
}

func (m *Manager) apiServerDelete(req *request) error {
	name := req.args[0]
	if m.store.Server(name) == nil {
		return notFound("сервер " + name + " не найден")
	}
	// Набор без последнего сервера остаётся жить с пустым составом, поэтому
	// отказа здесь нет: удаление либо проходит, либо падает на записи реестра.
	sets := m.setsUsing(name)
	if err := m.store.DeleteServer(name); err != nil {
		return err
	}
	stopped := m.stopSets(sets)
	writeJSON(req.w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
	return nil
}

// ─── sets ────────────────────────────────────────────────────────────────────

func (m *Manager) apiSetsList(req *request) error {
	writeJSON(req.w, http.StatusOK, m.setViews())
	return nil
}

// setCreateBeforeLockHook — шов теста: вызывается после разбора name до
// захвата замка набора, чтобы детерминированно проверить сериализацию с DELETE.
var setCreateBeforeLockHook func(id string)

// setDirCleanupHook — шов теста: вызывается перед очисткой старого каталога
// набора (уже вне глобального замка реестра, под per-set замком).
var setDirCleanupHook func(id string)

func (m *Manager) apiSetAdd(req *request) error {
	body, err := readBody(req.r)
	if err != nil {
		return err
	}
	var obj map[string]json.RawMessage
	if len(body) == 0 || json.Unmarshal(body, &obj) != nil {
		return badRequest("тело запроса должно быть JSON")
	}
	// id выдаёт менеджер из name: присланный id молча переименовывался бы,
	// поэтому это 400, как обещает panel.md. token по-прежнему не принимается
	// при создании: ключ выдаёт менеджер.
	if _, ok := obj["id"]; ok {
		return badRequest("id задаёт менеджер из поля name — уберите id из тела")
	}
	delete(obj, "token")
	// lastState — поле менеджера: из тела не принимается.
	delete(obj, "lastState")
	// resume buildSet не читает: применяем отдельным методом после создания.
	var resume bool
	if raw, ok := obj["resume"]; ok {
		if err := json.Unmarshal(raw, &resume); err != nil {
			return badRequest("resume: ожидалось true или false")
		}
		delete(obj, "resume")
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	var name string
	if rawName, ok := obj["name"]; ok {
		_ = json.Unmarshal(rawName, &name)
	}
	candidate := strings.ToLower(strings.TrimSpace(name))
	if hook := setCreateBeforeLockHook; hook != nil {
		hook(candidate)
	}
	var set *registry.Set
	var addErr, resumeErr, cleanupErr error
	var createdToken string
	func() {
		// Создание сериализуется с DELETE того же id: запись в реестре не
		// публикуется, пока старый экземпляр не отпустил замок и не убрал каталог.
		l := m.rt.SetLock(candidate)
		l.Lock()
		defer l.Unlock()
		// Очистка каталога — только после полной проверки запроса и конфликтов
		// порта: иначе невалидный CREATE стирал бы остатки частичного DELETE.
		s, err := m.store.AddSetAfter(raw, func(s *registry.Set) error {
			if hook := setDirCleanupHook; hook != nil {
				hook(s.ID)
			}
			if err := removeSetDir(filepath.Join(m.rt.dataDir, "sets", s.ID)); err != nil {
				return &setDirCleanupError{err: err}
			}
			return nil
		})
		if err != nil {
			var cleanup *setDirCleanupError
			if errors.As(err, &cleanup) {
				cleanupErr = cleanup.err
			} else {
				addErr = err
			}
			return
		}
		createdToken = s.Token
		if resume {
			if err := m.store.SetResume(s.ID, true); err != nil {
				resumeErr = err
				set = s
				return
			}
			if fresh := m.store.Set(s.ID); fresh != nil {
				s = fresh
			}
		}
		set = s
	}()
	if cleanupErr != nil {
		clean := m.scrubClientError(cleanupErr, nil)
		m.log.Error("остатки удалённого набора не очищены перед созданием", "set", safelog.Value(candidate), "err", safelog.Value(cleanupErr.Error()))
		return conflict(fmt.Sprintf("каталог удалённого набора sets/%s не очищен: %s", candidate, clean))
	}
	if addErr != nil {
		if strings.Contains(addErr.Error(), "уже есть") || strings.Contains(addErr.Error(), "занят") {
			return conflict(addErr.Error())
		}
		return addErr
	}
	if resumeErr != nil {
		// Набор уже в реестре, и токен выдан один раз: голый 500 оставил бы
		// оператора без ключа к созданному набору.
		if set == nil {
			return notFound("набор не найден после создания")
		}
		return failSetAdd(req.w, resumeErr, m.setView(set), createdToken)
	}
	if set == nil {
		return notFound("набор не найден после создания")
	}
	// autostart поднимает набор до ответа, но не на контексте запроса: обрыв
	// клиента не должен гасить уже созданный набор. Дедлайн операции ограничен
	// локальным потолком, даже если у запроса его не было.
	if set.Autostart {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(req.r.Context()), operationTimeout())
		defer cancel()
		if _, err := m.startSet(ctx, set); err != nil {
			m.log.Warn("автостарт набора не удался", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
			return failSetAdd(req.w, err, m.setView(set), createdToken)
		}
	}
	// Токен отдаётся один раз — в ответе на создание: иначе его берут из
	// registry.json, где рядом лежит уже отозванный, и получают 401 на живом
	// наборе.
	writeJSON(req.w, http.StatusCreated, struct {
		setView
		Token string `json:"token,omitempty"`
	}{m.setView(set), set.Token})
	return nil
}

// failSetAdd отвечает на неудачный autostart статусом ошибки (конфликт
// состояния — 409, прочее — обезличенный 500, как в fail), но сохраняет в теле
// выданный один раз токен: набор уже в реестре, и оператор должен получить к
// нему ключ.
func failSetAdd(w http.ResponseWriter, err error, view setView, token string) error {
	status, msg := http.StatusInternalServerError, "внутренняя ошибка, подробности в логе"
	var he *httpError
	var ce *conflictErr
	switch {
	case errors.As(err, &he):
		status, msg = he.status, he.msg
	case errors.As(err, &ce):
		status, msg = http.StatusConflict, ce.msg
	}
	writeJSON(w, status, struct {
		setView
		Token string `json:"token"`
		Error string `json:"error"`
	}{view, token, msg})
	return nil
}

func (m *Manager) apiSetUpdate(req *request) error {
	id := req.args[0]
	old := m.store.Set(id)
	if old == nil {
		return notFound("набор " + id + " не найден")
	}
	body, err := readBody(req.r)
	if err != nil {
		return err
	}
	running := m.rt.status(old).Running
	// Проверки — до записи в реестр: иначе занятый порт или отозванный ключ
	// оставят набор остановленным, а ответ — 500.
	if running && !registry.CanServe(old) {
		return conflict("у набора " + id + " нет активного ключа — выдайте новый")
	}
	var patch struct {
		Port   *int  `json:"port"`
		Resume *bool `json:"resume"`
	}
	if len(body) > 0 {
		// lastState — поле менеджера: правка клиента его не задаёт.
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(body, &obj); err != nil {
			return badRequest("тело запроса должно быть JSON")
		}
		delete(obj, "lastState")
		// resume разбираем отдельно: иначе небулево значение валит разбор всего
		// тела, и клиент слышит общую ошибку вместо имени поля.
		if raw, ok := obj["resume"]; ok {
			if err := json.Unmarshal(raw, &patch.Resume); err != nil {
				return badRequest("resume: ожидалось true или false")
			}
		}
		if raw, ok := obj["port"]; ok {
			if err := json.Unmarshal(raw, &patch.Port); err != nil {
				return badRequest("тело запроса должно быть JSON")
			}
		}
		if body, err = json.Marshal(obj); err != nil {
			return err
		}
	}
	if running && patch.Port != nil && *patch.Port != old.Port {
		if err := portFree(listenHost(m.rt.bindIP), *patch.Port); err != nil {
			return conflict(err.Error())
		}
	}
	set, err := m.store.UpdateSet(id, json.RawMessage(body))
	if err != nil {
		if errors.Is(err, registry.ErrPortBusy) {
			return conflict(err.Error())
		}
		return err
	}
	// resume buildSet не читает и needsRestart не видит: флаг меняется живьём,
	// без перезапуска процесса набора.
	if patch.Resume != nil {
		if err := m.store.SetResume(id, *patch.Resume); err != nil {
			return err
		}
		if set = m.store.Set(id); set == nil {
			return notFound("набор " + id + " не найден")
		}
	}
	if running {
		// Порт набор читает только при старте; ключи, открытость и правила
		// применяются живьём, по SIGHUP.
		var failed map[string]string
		servers := m.store.Servers()
		if restart, why := needsRestart(old, set, servers); restart {
			m.log.Info("набор "+safelog.Value(id)+": правка транспорта — перезапуск", "причина", safelog.Value(why))
			if _, err := m.RestartSet(context.Background(), set); err != nil {
				failed = map[string]string{id: m.reloadSnapshotError(set, servers, err)}
			}
		} else if view, err := m.reloadSetView(req.r.Context(), set); err != nil {
			// reloadSetView уже вернул клиентский текст (скрабленный или
			// скрытый при неполном инвентаре): новое чтение Store и Resolve
			// здесь не нужны.
			failed = map[string]string{id: err.Error()}
		} else {
			writeJSON(req.w, http.StatusOK, view)
			return nil
		}
		if failed != nil {
			// Правка уже в реестре: отказ применения — поле failed, а не 500.
			// Иначе клиент считает правку потерянной и повторяет запрос, хотя
			// она сохранена и набор лежит ровно с ней.
			writeJSON(req.w, http.StatusOK, struct {
				setView
				Failed map[string]string `json:"failed"`
			}{m.setView(set), failed})
			return nil
		}
	}
	writeJSON(req.w, http.StatusOK, m.setView(set))
	return nil
}

// needsRestart — меняется ли в наборе то, что процесс применяет только при
// старте: порт и состав переменных `${VAR}`. Список ключей и открытость сюда
// не входят: их доставляет reload (ключи и открытость — SetAuth живого
// слушателя), поэтому выдача, отзыв ключа и переход «открытый набор ± ключ»
// набор не перезапускают. Окружение процесс набора получает при старте, и
// новая переменная без перезапуска осталась бы пустой.
func needsRestart(old, new *registry.Set, servers []registry.Server) (bool, string) {
	if old.Port != new.Port {
		return true, "порт"
	}
	had := map[string]bool{}
	for _, name := range envRefs(setServers(old, servers)) {
		had[name] = true
	}
	added := []string{}
	for _, name := range envRefs(setServers(new, servers)) {
		if !had[name] {
			added = append(added, name)
		}
	}
	if len(added) > 0 {
		return true, "новые переменные: " + strings.Join(added, ", ")
	}
	return false, ""
}

// reloadSnapshotError — клиентский текст ошибки по уже полученному снимку
// набора и серверов: только локальный/кэшированный инвентарь, без Store.Server
// и OpenBao; при неполном инвентаре сырой текст скрывается.
func (m *Manager) reloadSnapshotError(set *registry.Set, servers []registry.Server, err error) string {
	secrets, complete := m.setSecretsFromServers(set, servers)
	if !complete {
		return reloadHiddenDetails
	}
	return m.scrubClientError(err, secrets)
}

// reloadSnapshotLog — журнальный текст той же ошибки по тому же снимку: при
// полном инвентаре секреты скрыты, путь dataDir остаётся для разбора на хосте;
// при неполном — только reloadHiddenDetails.
func (m *Manager) reloadSnapshotLog(set *registry.Set, servers []registry.Server, err error) string {
	secrets, complete := m.setSecretsFromServers(set, servers)
	if !complete {
		return reloadHiddenDetails
	}
	return config.ScrubSecrets(err.Error(), secrets)
}

// reloadSetView перезагружает работающий набор и отдаёт его вид. Отказ процесса
// — поле reloadError: правка уже записана, и ответ 200 не должен её терять.
// Ошибка самой перезагрузки (не записалось, менеджер закрыт) — код 500.
func (m *Manager) reloadSetView(ctx context.Context, set *registry.Set) (setView, error) {
	servers := m.store.Servers()
	out, err := m.rt.Reload(ctx, set, servers)
	var scrubSecrets []string
	scrubComplete := true
	scrubLoaded := false
	loadScrub := func() ([]string, bool) {
		if !scrubLoaded {
			scrubSecrets, scrubComplete = m.setSecretsFromServers(set, servers)
			scrubLoaded = true
		}
		return scrubSecrets, scrubComplete
	}
	scrubClient := func(text string) string {
		secrets, complete := loadScrub()
		if !complete {
			return reloadHiddenDetails
		}
		return m.scrubClientError(errors.New(text), secrets)
	}
	scrubLog := func(text string) string {
		secrets, complete := loadScrub()
		if !complete {
			return reloadHiddenDetails
		}
		// В журнале путь остаётся для разбора на хосте, секреты скрыты.
		return config.ScrubSecrets(text, secrets)
	}
	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			return setView{}, err
		}
		logged := scrubLog(err.Error())
		m.log.Warn("reload набора не удался", "set", safelog.Value(set.ID), "err", safelog.Value(logged))
		return setView{}, serverError(scrubClient(err.Error()))
	}
	view := m.setView(set)
	if out.DurabilityError != "" {
		view.DurabilityError = scrubClient(out.DurabilityError)
	}
	switch {
	case out.Error != "":
		view.ReloadError = scrubClient(out.Error)
	case len(out.RestartNeeded) > 0:
		view.ReloadError = scrubClient("нужен перезапуск: " + strings.Join(out.RestartNeeded, ", "))
	}
	return view, nil
}

// setReloadBeforeLockHook — шов теста: вызывается после снимка набора и до
// захвата замка, чтобы тест детерминированно удалил набор в этом окне.
var setReloadBeforeLockHook func(id string)

// setReloadAfterFreshHook — шов теста: вызывается под замком набора сразу
// после свежего снимка set+servers, до ветвления stopped/running.
var setReloadAfterFreshHook func(id string)

// apiSetReload применяет правку набора без перезапуска. Набор не запущен —
// пишет servers.json всё равно: следующий старт возьмёт свежий файл.
func (m *Manager) apiSetReload(req *request) error {
	id := req.args[0]
	// Один дедлайн reloadBudget с входа в операцию: ожидание замка набора,
	// запись/pruneLock, reload.request и ack делят его остаток.
	opDeadline := time.Now().Add(reloadBudget)
	ctx := withReloadOpDeadline(req.r.Context(), opDeadline)
	lookupCtx, cancelLookup := context.WithDeadline(req.r.Context(), opDeadline)
	set, servers, lookupErr := m.store.SnapshotContext(lookupCtx, id)
	cancelLookup()
	if lookupErr != nil {
		if err := req.r.Context().Err(); err != nil {
			return err
		}
		m.log.Warn("reload набора не прочитал реестр за reloadBudget", "set", safelog.Value(id), "err", safelog.Value(lookupErr.Error()))
		return serverError(m.scrubClientError(fmt.Errorf("не удалось применить перезагрузку набора %s: %w", id, lookupErr), nil))
	}
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	if hook := setReloadBeforeLockHook; hook != nil {
		hook(id)
	}
	// Проверка «запущен» и запись файла — под замком набора: иначе старт успеет
	// вклиниться между ними и ответ соврёт про неприменённую правку.
	l := m.rt.setLock(id)
	lockCtx, cancelLock := context.WithDeadline(req.r.Context(), opDeadline)
	locked := l.LockContext(lockCtx)
	lockErr := lockCtx.Err()
	cancelLock()
	if !locked {
		if err := req.r.Context().Err(); err != nil {
			return err
		}
		m.log.Warn("reload набора не взял замок за reloadBudget", "set", safelog.Value(id), "err", safelog.Value(lockErr.Error()))
		// Текст дедлайна содержит только id и ошибку контекста: секреты тут не
		// нужны, а лишний Resolve под замком набора ждал бы больной OpenBao.
		return serverError(m.scrubClientError(fmt.Errorf("не удалось применить перезагрузку набора %s: %w", id, lockErr), nil))
	}
	// Снимок мог пережить DELETE: перечитываем набор и серверы одним чтением
	// под тем же замком, что и удаление, иначе reload остановленного набора
	// воссоздал бы его каталог. Чтение ограничено дедлайном операции.
	freshCtx, cancelFresh := context.WithDeadline(req.r.Context(), opDeadline)
	fresh, freshServers, freshErr := m.store.SnapshotContext(freshCtx, id)
	cancelFresh()
	if freshErr != nil {
		l.Unlock()
		if err := req.r.Context().Err(); err != nil {
			return err
		}
		m.log.Warn("reload набора не перечитал реестр за reloadBudget", "set", safelog.Value(id), "err", safelog.Value(freshErr.Error()))
		return serverError(m.scrubClientError(fmt.Errorf("не удалось применить перезагрузку набора %s: %w", id, freshErr), nil))
	}
	if fresh == nil || fresh.Instance != set.Instance {
		l.Unlock()
		return notFound("набор " + id + " не найден")
	}
	set, servers = fresh, freshServers
	if hook := setReloadAfterFreshHook; hook != nil {
		hook(id)
	}
	// Инвентарь секретов для маскировки диагностики — только локальные и уже
	// закэшированные значения из полученного снимка, без Store.mu и OpenBao.
	// Успешный reload и чистые дедлайны его вообще не запрашивают.
	var scrubSecrets []string
	scrubComplete := true
	scrubLoaded := false
	loadScrub := func() ([]string, bool) {
		if !scrubLoaded {
			scrubSecrets, scrubComplete = m.setSecretsFromServers(set, servers)
			scrubLoaded = true
		}
		return scrubSecrets, scrubComplete
	}
	if !m.rt.status(set).Running {
		// Остановленный набор: файл пишем под тем же замком, что startLocked,
		// иначе старт прочитает половину ответа реестра. Статус попытки не
		// создаём — подтверждать его некому. Запись и pruneLock получают
		// остаток того же дедлайна reloadBudget, а серверы берутся из снимка.
		body, err := BuildSetConfig(set, setServers(set, servers), m.rt.bindIP, m.rt.allowedHosts, m.rt.publicURL)
		var durabilityErr error
		if err == nil {
			writeCtx, cancelWrite := context.WithDeadline(req.r.Context(), opDeadline)
			_, werr := WriteSetConfigContext(writeCtx, m.rt.dataDir, id, body)
			cancelWrite()
			if werr != nil {
				if atomicfile.Committed(werr) {
					durabilityErr = werr
				} else {
					err = werr
				}
			}
		}
		l.Unlock()
		// Набор не запущен — применять правку некуда: reload был идемпотентным
		// «запиши, что просят». Отказом считается только то, что и старту
		// помешает: конфиг не собрался или не записался.
		if errors.Is(err, ErrNoKey) {
			writeJSON(req.w, http.StatusOK, map[string]any{
				"reloaded": false, "reason": "набор не запущен: нет активного ключа — конфигурация не собрана, выдайте ключ",
			})
			return nil
		}
		if err != nil {
			secrets, complete := loadScrub()
			if !complete {
				m.log.Warn("конфигурация набора не записана", "set", safelog.Value(id), "err", safelog.Value(reloadHiddenDetails))
				return serverError("не удалось записать конфигурацию набора " + id + ": " + reloadHiddenDetails)
			}
			m.log.Warn("конфигурация набора не записана", "set", safelog.Value(id), "err", safelog.Value(config.ScrubSecrets(err.Error(), secrets)))
			return serverError(m.scrubClientError(fmt.Errorf("не удалось записать конфигурацию набора %s: %w", id, err), secrets))
		}
		resp := map[string]any{"reloaded": false, "reason": "набор не запущен"}
		if durabilityErr != nil {
			secrets, complete := loadScrub()
			if !complete {
				m.log.Warn("конфигурация набора записана без подтверждения durability", "set", safelog.Value(id), "err", safelog.Value(reloadHiddenDetails))
				resp["durabilityError"] = reloadHiddenDetails
			} else {
				m.log.Warn("конфигурация набора записана без подтверждения durability", "set", safelog.Value(id), "err", safelog.Value(config.ScrubSecrets(durabilityErr.Error(), secrets)))
				resp["durabilityError"] = m.scrubClientError(durabilityErr, secrets)
			}
		}
		writeJSON(req.w, http.StatusOK, resp)
		return nil
	}
	l.Unlock()
	out, err := m.rt.Reload(ctx, set, servers)
	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			return err
		}
		// Набор остановился между проверкой и перезагрузкой, или менеджер уже
		// закрывается — применять некуда. Это состояние, а не сбой записи:
		// 500 остаётся за тем, что действительно не записалось.
		if errors.Is(err, errManagerClosed) || errors.Is(err, errSetNotRunning) {
			writeJSON(req.w, http.StatusOK, map[string]any{
				"reloaded": false, "reason": m.scrubClientError(err, nil),
			})
			return nil
		}
		// Чистая отмена/дедлайн до коммита не содержит секретов и не требует
		// инвентаря: ответ остаётся ограниченным и не ходит в OpenBao.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			m.log.Warn("reload набора не удался", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
			return serverError(fmt.Sprintf("не удалось применить перезагрузку набора %s: %v", id, err))
		}
		secrets, complete := loadScrub()
		if !complete {
			m.log.Warn("reload набора не удался", "set", safelog.Value(id), "err", safelog.Value(reloadHiddenDetails))
			return serverError("не удалось применить перезагрузку набора " + id + ": " + reloadHiddenDetails)
		}
		clean := m.scrubClientError(err, secrets)
		m.log.Warn("reload набора не удался", "set", safelog.Value(id), "err", safelog.Value(config.ScrubSecrets(err.Error(), secrets)))
		return serverError(clean)
	}
	applied := out.Applied
	if applied == nil {
		applied = []string{}
	}
	needed := out.RestartNeeded
	if needed == nil {
		needed = []string{}
	}
	// Runtime.Reload уже очистил/скрыл out.Error и out.DurabilityError по
	// локальному инвентарю: повторный Resolve здесь не нужен и запрещён.
	clientError := out.Error
	resp := map[string]any{
		"reloaded":      true,
		"generation":    out.Generation,
		"applied":       applied,
		"restartNeeded": needed,
		"error":         clientError,
	}
	if out.DurabilityError != "" {
		resp["durabilityError"] = out.DurabilityError
	}
	reasons := []string{}
	if clientError != "" {
		reasons = append(reasons, clientError)
	}
	if len(needed) > 0 {
		reasons = append(reasons, "нужен перезапуск: "+strings.Join(needed, ", "))
	}
	if len(reasons) > 0 {
		resp["reloaded"] = false
		resp["reason"] = strings.Join(reasons, "; ")
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// removeSetDir — точка подмены для теста сбоя удаления каталога набора.
var removeSetDir = os.RemoveAll

// setDirCleanupError отличает сбой очистки старого каталога от ошибки
// валидации запроса: вызывающему нужен 409 с причиной, а не 400/500.
type setDirCleanupError struct{ err error }

func (e *setDirCleanupError) Error() string { return e.err.Error() }
func (e *setDirCleanupError) Unwrap() error { return e.err }

func (m *Manager) apiSetDelete(req *request) error {
	id := req.args[0]
	// Весь жизненный цикл id — удаление строки, остановка процесса, очистка
	// каталога и Forget — под одним замком набора. Иначе новый набор с тем же
	// id успевал создать каталог и процесс, а запоздалое удаление старого
	// сносило бы их; mutex набора живёт по ссылкам и не отбирается у ждущих.
	l := m.rt.SetLock(id)
	l.Lock()
	set := m.store.Set(id)
	if set == nil {
		l.Unlock()
		return notFound("набор " + id + " не найден")
	}
	if err := m.store.DeleteSet(id); err != nil {
		l.Unlock()
		m.log.Error("набор не удалён из реестра", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		return serverError(m.scrubClientError(err, m.setSecrets(set)))
	}
	gen := m.rt.procGen(id)
	m.rt.StopLocked(set)
	m.health.clear(id)
	// Каталог набора хранит servers.json с bearer-ключом: удалённый набор не
	// должен оставлять его на диске.
	err := removeSetDir(filepath.Join(m.rt.dataDir, "sets", id))
	m.rt.Forget(id, gen)
	// Отметки переходов живут по ключу «набор/сервер»: без чистки новый набор с
	// тем же id молча не получил бы ни одного предупреждения.
	m.rt.notify.clearSet(id)
	l.Unlock()
	if err != nil {
		clean := m.scrubClientError(err, m.setSecrets(set))
		m.log.Error("каталог удалённого набора не убран", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		writeJSON(req.w, http.StatusInternalServerError, map[string]any{
			"ok":           false,
			"partial":      true,
			"error":        fmt.Sprintf("набор %s удалён из реестра и остановлен, но каталог sets/%s с bearer-ключом остался на диске: %s", id, id, clean),
			"cleanupError": clean,
		})
		return nil
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (m *Manager) startSet(ctx context.Context, set *registry.Set) (RuntimeStatus, error) {
	// Набор перечитывается под тем же замком, что держит удаление: снимок,
	// прочитанный до замка, мог пережить строку реестра.
	l := m.rt.SetLock(set.ID)
	l.Lock()
	defer l.Unlock()
	fresh := m.store.Set(set.ID)
	if fresh == nil || fresh.Instance != set.Instance {
		return RuntimeStatus{}, notFound("набор " + set.ID + " не найден")
	}
	status, err := m.rt.StartLocked(ctx, fresh, m.store.Servers())
	if err != nil {
		return status, err
	}
	m.health.clear(fresh.ID)
	// lastState переживает Close и падение набора: resume поднимет его на
	// следующем boot. Ошибка записи старт не валит.
	m.recordLastState(fresh.ID, "running")
	return status, nil
}

func (m *Manager) RestartSet(ctx context.Context, set *registry.Set) (RuntimeStatus, error) {
	// Набор перечитывается под тем же замком, что держит удаление: снимок,
	// прочитанный до замка, мог пережить строку реестра.
	l := m.rt.SetLock(set.ID)
	l.Lock()
	defer l.Unlock()
	fresh := m.store.Set(set.ID)
	if fresh == nil || fresh.Instance != set.Instance {
		return RuntimeStatus{}, notFound("набор " + set.ID + " не найден")
	}
	return m.restartSetLocked(ctx, fresh)
}

// restartSetLocked перезапускает проверенный свежий экземпляр; вызывающий
// держит замок набора.
func (m *Manager) restartSetLocked(ctx context.Context, fresh *registry.Set) (RuntimeStatus, error) {
	status, err := m.rt.RestartLocked(ctx, fresh, m.store.Servers())
	if err != nil {
		return status, err
	}
	m.health.clear(fresh.ID)
	m.recordLastState(fresh.ID, "running")
	return status, nil
}

// stopStateHook — шов теста: вызывается под замком набора перед записью
// lastState=stopped, чтобы тест детерминированно запустил START в этом окне.
var stopStateHook func(id string)

// stopBeforeLockHook — шов теста: вызывается со снимком набора до захвата
// замка, чтобы проверить STOP старого экземпляра против пересозданного id.
var stopBeforeLockHook func(id string)

// stopSetLocked гасит набор и пишет lastState=stopped; вызывающий уже держит
// замок набора и свежий набор его экземпляра.
func (m *Manager) stopSetLocked(fresh *registry.Set) (bool, RuntimeStatus) {
	wasRunning := m.rt.status(fresh).Running
	status := m.rt.StopLocked(fresh)
	m.health.clear(fresh.ID)
	// Ручная остановка не резюмируется: stopped переживает рестарт сервиса.
	if hook := stopStateHook; hook != nil {
		hook(fresh.ID)
	}
	m.recordLastState(fresh.ID, "stopped")
	return wasRunning, status
}

// stopSet гасит набор и пишет lastState=stopped под одним замком набора с
// START: иначе запоздалый STOP затрёт running, записанный уже поднятым START.
func (m *Manager) stopSet(set *registry.Set) (bool, RuntimeStatus, error) {
	if hook := stopBeforeLockHook; hook != nil {
		hook(set.ID)
	}
	l := m.rt.SetLock(set.ID)
	l.Lock()
	defer l.Unlock()
	fresh := m.store.Set(set.ID)
	if fresh == nil || fresh.Instance != set.Instance {
		return false, RuntimeStatus{}, notFound("набор " + set.ID + " не найден")
	}
	wasRunning, status := m.stopSetLocked(fresh)
	return wasRunning, status, nil
}

func (m *Manager) apiSetAction(req *request) error {
	id, action := req.args[0], req.args[1]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	switch action {
	case "start":
		status, err := m.startSet(req.r.Context(), set)
		if err != nil {
			return err
		}
		writeJSON(req.w, http.StatusOK, status)
	case "stop":
		_, status, err := m.stopSet(set)
		if err != nil {
			return err
		}
		writeJSON(req.w, http.StatusOK, status)
	case "restart":
		status, err := m.RestartSet(req.r.Context(), set)
		if err != nil {
			return err
		}
		writeJSON(req.w, http.StatusOK, status)
	}
	return nil
}

func (m *Manager) apiSetLogs(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	logs, err := m.rt.Logs(id, linesParam(req.r, 200))
	// Лог набора — тот же свободный текст, что и лог сервера: ключ из env/url
	// серверов набора попадает туда целиком.
	secrets := m.setSecrets(set)
	for i := range logs {
		logs[i] = config.ScrubSecrets(logs[i], secrets)
	}
	body := map[string]any{"logs": logs}
	if err != nil {
		body["error"] = config.ScrubSecrets(strings.ReplaceAll(err.Error(), m.rt.dataDir+string(os.PathSeparator), ""), secrets)
	}
	writeJSON(req.w, http.StatusOK, body)
	return nil
}

func (m *Manager) apiServerLogs(req *request) error {
	id, name := req.args[0], req.args[1]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	if !slices.Contains(set.Servers, name) {
		return notFound("сервер " + name + " не найден в наборе " + id)
	}
	logs, err := m.rt.ServerLogs(id, name, linesParam(req.r, 200))
	// Лог — свободный текст процесса: ключ из env/url сервера попадает туда
	// целиком, а панель отдаёт его в браузер.
	secrets := m.setSecrets(set)
	for i := range logs {
		logs[i] = config.ScrubSecrets(logs[i], secrets)
	}
	body := map[string]any{"server": name, "logs": logs}
	// пустой хвост без причины значит «сервер молчал»; причина уходит в ответ,
	// иначе отказ чтения выглядит как тишина сервера
	if err != nil {
		// абсолютный путь каталога данных наружу не нужен: оператору хватает
		// имени файла внутри набора
		body["error"] = config.ScrubSecrets(strings.ReplaceAll(err.Error(), m.rt.dataDir+string(os.PathSeparator), ""), secrets)
	}
	writeJSON(req.w, http.StatusOK, body)
	return nil
}

func (m *Manager) apiSetServers(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	names := set.Servers
	status := m.rt.status(set)
	if !status.Running {
		servers := make([]serverHealth, 0, len(names))
		for _, name := range names {
			servers = append(servers, serverHealth{Name: name, Error: "набор " + id + " не запущен — нажмите «Запустить»"})
		}
		writeJSON(req.w, http.StatusOK, setHealth{Running: false, Servers: servers})
		return nil
	}
	view := m.health.get(req.r.Context(), id, func(ctx context.Context) setHealth {
		return m.probe(ctx, set)
	})
	if view.Servers == nil {
		// Клиент ушёл — ответа ему не нужно: пустой 200 он не прочтёт, а в
		// журнал недоставка не идёт.
		if req.r.Context().Err() != nil {
			return nil //nolint:nilerr // клиент ушёл, ответ писать некуда
		}
		// Проба не дала ответа: серверы остаются в списке с ошибкой, а не
		// исчезают из ответа (200 с servers: null панель читает как «их нет»).
		view = m.unprobedHealth(set)
	}
	view.Running = status.Running
	m.noteHealth(id, view)
	writeJSON(req.w, http.StatusOK, view)
	return nil
}

// unprobedHealth — состав набора с ошибкой пробы: проба не ответила за свой
// бюджет, но панель должна видеть серверы, а не пустой список.
func (m *Manager) unprobedHealth(set *registry.Set) setHealth {
	servers := make([]serverHealth, 0, len(set.Servers))
	for _, name := range set.Servers {
		servers = append(servers, serverHealth{
			Name:  name,
			Error: "проба набора не ответила за " + humanDuration(healthLoadTimeout),
		})
	}
	return setHealth{Servers: servers}
}

// ─── keys ────────────────────────────────────────────────────────────────────

// apiKeys отдаёт список ключей набора: без токенов и хэшей, только то, по чему
// владелец узнаёт ключ.
func (m *Manager) apiKeys(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	keys := registry.PublicSet(set).Keys
	if keys == nil {
		keys = []registry.PublicKey{}
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"keys": keys})
	return nil
}

// keyWriteHook — шов теста гонки с DELETE /api/sets/{id}: вызывается после
// изменения ключей (IssueKey/SetKeyNote/RevokeKey) и до перечитывания набора.
var keyWriteHook func(id string)

// apiKeyIssue выдаёт ещё один ключ. Прежние остаются действующими, а набор
// получает новый список через reload — без перезапуска и смены pid.
func (m *Manager) apiKeyIssue(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	profile, label, err := m.keyIssueInput(set, req)
	if err != nil {
		return err
	}
	running := m.rt.status(set).Running
	token, err := m.store.IssueKey(id, profile, label)
	if err != nil {
		if strings.Contains(err.Error(), "действующих ключей") {
			return conflict(err.Error())
		}
		return err
	}
	if keyWriteHook != nil {
		keyWriteHook(id)
	}
	updated := m.store.Set(id)
	if updated == nil {
		return notFound("набор " + id + " не найден")
	}
	view, reloadErr := m.deliverKeys(req.r.Context(), updated, running)
	resp := map[string]any{
		"token": token,
		"key":   keyByToken(updated, token),
		"set":   view,
	}
	// Ключ уже выдан и показан один раз: ошибку доставки отдаём полем, а не
	// кодом. restartError — прежнее имя того же поля для панели.
	if reloadErr != "" {
		resp["reloadError"] = reloadErr
		resp["restartError"] = reloadErr
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// deliverKeys применяет список ключей на работающем наборе. Правка уже в
// реестре, поэтому отказ процесса — текст, а не ошибка запроса.
func (m *Manager) deliverKeys(ctx context.Context, set *registry.Set, running bool) (setView, string) {
	if !running {
		return m.setView(set), ""
	}
	deliveryCtx, cancel := context.WithTimeout(ctx, effectiveLockWaitCeiling()+reloadBudget)
	defer cancel()
	view, err := m.reloadSetView(deliveryCtx, set)
	if err != nil {
		m.log.Warn("набор не принял новый список ключей", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
		return m.setView(set), err.Error()
	}
	return view, view.ReloadError
}

// keyIssueInput читает необязательные поля profile и label из тела выдачи
// ключа. Неизвестное имя профиля — 400 с перечнем доступных: иначе ключ молча
// получил бы отказ на каждом вызове, а владелец искал бы причину в правилах.
func (m *Manager) keyIssueInput(set *registry.Set, req *request) (profile, label string, err error) {
	body, err := readBody(req.r)
	if err != nil {
		return "", "", err
	}
	var in struct {
		Profile string `json:"profile"`
		Label   string `json:"label"`
		// Note — только совместимость: прежнее имя label, его шлют старые
		// клиенты. Панель шлёт Label.
		Note string `json:"note"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			return "", "", badRequest("тело запроса должно быть JSON")
		}
	}
	label = strings.TrimSpace(in.Label)
	if label == "" {
		label = strings.TrimSpace(in.Note)
	}
	profile = strings.TrimSpace(in.Profile)
	if profile == "" {
		return "", label, nil
	}
	if _, ok := set.Profiles[profile]; !ok {
		names := make([]string, 0, len(set.Profiles))
		for name := range set.Profiles {
			names = append(names, name)
		}
		sort.Strings(names)
		if len(names) == 0 {
			return "", "", badRequest("у набора " + set.ID + " нет профилей — задайте profiles в записи набора")
		}
		return "", "", badRequest("неизвестный профиль " + profile + "; доступны: " + strings.Join(names, ", "))
	}
	return profile, label, nil
}

// apiKeyNote подписывает ключ человеческим именем: подпись уходит в метку
// клиента статистики через clientNames, а их доставляет reload — набор
// остаётся тем же процессом, как и при выдаче ключа.
func (m *Manager) apiKeyNote(req *request) error {
	id, keyID := req.args[0], req.args[1]
	var body struct {
		Label string `json:"label"`
		// Note — только совместимость: прежнее имя label для старых клиентов.
		Note string `json:"note"`
	}
	if err := decodeJSON(req.r, &body); err != nil {
		return err
	}
	text := body.Label
	if strings.TrimSpace(text) == "" {
		text = body.Note
	}
	// Подпись чистится как любая метка клиента: >64 байт и управляющие
	// символы в счётчик всё равно не пройдут.
	note := stats.CleanLabel(strings.TrimSpace(text))
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	known := false
	for _, key := range registry.PublicSet(set).Keys {
		if key.ID == keyID {
			known = true
			break
		}
	}
	if !known {
		return notFound("нет ключа " + keyID)
	}
	running := m.rt.status(set).Running
	if err := m.store.SetKeyNote(id, keyID, note); err != nil {
		return err
	}
	if keyWriteHook != nil {
		keyWriteHook(id)
	}
	set = m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	view, reloadErr := m.deliverKeys(req.r.Context(), set, running)
	var signed registry.PublicKey
	for _, key := range registry.PublicSet(set).Keys {
		if key.ID == keyID {
			signed = key
		}
	}
	resp := map[string]any{"key": signed, "set": view}
	// Подпись уже сохранена: ошибку доставки отдаём полем, а не кодом.
	// restartError — прежнее имя того же поля для панели.
	if reloadErr != "" {
		resp["reloadError"] = reloadErr
		resp["restartError"] = reloadErr
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// apiKeyRevoke отзывает один ключ. Остальные действующие продолжают работать
// после reload; набор останавливается, только когда действующих не осталось.
func (m *Manager) apiKeyRevoke(req *request) error {
	id, keyID := req.args[0], req.args[1]
	// Отзыв и решение «доставлять/останавливать или нет» сериализуются со
	// START под замком набора: START держит его от чтения реестра до
	// публикации процесса. Иначе отзыв видел running=false, не доставлял
	// новый список, а START публиковал процесс со старым ключом.
	l := m.rt.setLock(id)
	wait := effectiveLockWaitCeiling()
	if dl, ok := req.r.Context().Deadline(); ok {
		if left := time.Until(dl); left < wait {
			wait = left
		}
	}
	lockCtx, cancelLock := context.WithTimeout(req.r.Context(), wait)
	locked := l.LockContext(lockCtx)
	lockErr := lockCtx.Err()
	cancelLock()
	if !locked {
		if err := req.r.Context().Err(); err != nil {
			return err
		}
		return serverError(fmt.Sprintf("не удалось отозвать ключ набора %s: истекло ожидание замка набора: %v", id, lockErr))
	}
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			l.Unlock()
		}
	}
	defer unlock()

	cur := m.store.Set(id)
	if cur == nil {
		return notFound("набор " + id + " не найден")
	}
	key := keyByID(cur, keyID)
	if key.ID == "" {
		return notFound("нет ключа " + keyID)
	}
	wasActive := key.RevokedAt == ""
	servers := m.store.Servers()
	remaining, durabilityErr, err := m.store.RevokeKeyWithWarning(id, keyID)
	if err != nil {
		return err
	}
	if keyWriteHook != nil {
		keyWriteHook(id)
	}
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	var durabilityMsg string
	if durabilityErr != nil {
		durabilityMsg = m.reloadSnapshotError(set, servers, durabilityErr)
		m.log.Warn("ключ отозван, но запись реестра на диск не подтверждена (durability)",
			"set", safelog.Value(id), "key", safelog.Value(keyID), "err", safelog.Value(durabilityMsg))
	}
	stopped := false
	view := m.setView(set)
	var reloadErr string
	if !registry.CanServe(set) {
		// Последний действующий ключ отозван: гасим под тем же замком, чтобы
		// параллельный START не успел прочитать набор до записи отзыва.
		_, _ = m.stopSetLocked(set)
		stopped = true
		unlock()
		if fresh := m.store.Set(id); fresh != nil {
			set = fresh
			view = m.setView(set)
		}
		m.log.Info("набор остановлен: отозван последний действующий ключ", "set", safelog.Value(id), "key", safelog.Value(keyID))
	} else {
		running := m.rt.status(set).Running
		if !running {
			// Процесса ещё нет: START, который пойдёт после отзыва, прочитает
			// реестр под замком уже с новым списком ключей.
			unlock()
		} else {
			// Процесс опубликован до отзыва: решение о доставке принято под
			// замком; сам Reload берёт замок сам и сверяет Set.Instance.
			unlock()
			view, reloadErr = m.deliverKeys(req.r.Context(), set, true)
			if reloadErr != "" {
				// Новый список ключей не доставлен или не подтверждён: старый ключ
				// не должен остаться действующим в живом процессе — гасим набор.
				if _, _, err := m.stopSet(set); err != nil {
					return err
				}
				stopped = true
				m.log.Warn("набор остановлен: список ключей не доставлен — отозванный ключ больше не действует", "set", safelog.Value(id), "key", safelog.Value(keyID))
				if fresh := m.store.Set(id); fresh != nil {
					set = fresh
				}
				view = m.setView(set)
				view.ReloadError = reloadErr
			}
		}
	}
	resp := map[string]any{
		"ok":         true,
		"wasActive":  wasActive,
		"stopped":    stopped,
		"activeKeys": remaining,
		"key":        keyByID(set, keyID),
		"set":        view,
	}
	if reloadErr != "" {
		resp["reloadError"] = reloadErr
	}
	if durabilityMsg != "" {
		resp["durabilityError"] = durabilityMsg
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// keyByID returns the key's public view, or the zero value.
func keyByID(set *registry.Set, keyID string) registry.PublicKey {
	if set == nil {
		return registry.PublicKey{}
	}
	for _, key := range registry.PublicSet(set).Keys {
		if key.ID == keyID {
			return key
		}
	}
	return registry.PublicKey{}
}

// keyByToken returns the public view of the key with this token: the plaintext
// token exists only right after IssueKey, when the answer names it.
func keyByToken(set *registry.Set, token string) any {
	if set == nil {
		return nil
	}
	for _, key := range set.Keys {
		if key.Token == token {
			return keyByID(set, key.ID)
		}
	}
	return nil
}

// ─── вспомогательные ────────────────────────────────────────────────────────

// skippedRestart — работающий набор, оставленный на старом окружении: после
// перезапуска ему не хватило бы переменной, и он встал бы остановленным.
type skippedRestart struct {
	Set    string `json:"set"`
	Reason string `json:"reason"`
	// Missing — те же имена машинно: панель собирает фразу на языке читателя,
	// а reason остаётся готовым текстом для тех, кто зовёт API напрямую.
	Missing []string `json:"missing,omitempty"`
}

// unresolvedEnvRefsCached — как unresolvedEnvRefs, но только по локальному и
// кэшированному инвентарю: перезапуск после правки env не ждёт OpenBao.
// Неизвестная локально ссылка (значение только в OpenBao) считается
// недостающей — набор остаётся на старом окружении до полного рестарта.
func unresolvedEnvRefsCached(servers []registry.Server, sec *Secrets) []string {
	if sec == nil {
		return nil
	}
	names := envRefs(servers)
	got, _ := sec.ResolveCached(names)
	missing := []string{}
	for i, v := range got {
		if v.source == "" && !reservedSecret(names[i]) {
			missing = append(missing, names[i])
		}
	}
	return missing
}

// restartSetsUsingEnvPickedHook — шов теста: вызывается после отбора наборов и
// до вызова RestartSet, чтобы тест мог изменить инвентарь в этом окне.
var restartSetsUsingEnvPickedHook func()

// restartSetsUsingEnv перезапускает работающие наборы, чьи серверы ссылаются на
// переменную. Набор, которому после правки не хватит переменных, не трогаем:
// он продолжает работать со старым окружением, а ответ называет причину.
// Перезапуск ждётся в ответе: иначе 200 «restarted» обещает то, чего ещё нет, а
// провал уносит отозванный ключ в набор, который остался жив на старом.
func (m *Manager) restartSetsUsingEnv(name string) ([]string, map[string]string, []skippedRestart) {
	restarted := []string{}
	failed := map[string]string{}
	skipped := []skippedRestart{}
	ctx, cancel := context.WithTimeout(m.ctx, restartTimeout)
	defer cancel()
	sets := []*registry.Set{}
	servers := m.store.Servers()
	for _, set := range m.store.Sets() {
		srv := setServers(set, servers)
		if !slices.Contains(envRefs(srv), name) || !m.rt.status(set).Running {
			continue
		}
		if missing := unresolvedEnvRefsCached(srv, m.sec); len(missing) > 0 {
			skipped = append(skipped, skippedRestart{
				Set:     set.ID,
				Reason:  "нет переменной " + strings.Join(missing, ", "),
				Missing: missing,
			})
			continue
		}
		sets = append(sets, set)
	}
	if hook := restartSetsUsingEnvPickedHook; hook != nil {
		hook()
	}
	for _, set := range sets {
		if ctx.Err() != nil {
			failed[set.ID] = "перезапуск не дождался: " + ctx.Err().Error()
			continue
		}
		if _, err := m.RestartSet(ctx, set); err != nil {
			m.log.Warn("перезапуск набора после смены секрета не удался", "set", safelog.Value(set.ID), "err", safelog.Value(m.reloadSnapshotLog(set, servers, err)))
			failed[set.ID] = m.reloadSnapshotError(set, servers, err)
			continue
		}
		restarted = append(restarted, set.ID)
	}
	return restarted, failed, skipped
}

// envChanged — окружение процесса набора фиксируется при старте
// (runtime.go: cmd.Env = rt.setEnv), а ${VAR} сервера раскрывается из уже
// запущенного процесса: правка env/envAllow иначе молча не доедет.
// Порядок имён в envAllow не важен — сравниваем копии после сортировки.
func envChanged(old, new registry.Server) bool {
	if old == nil || new == nil {
		return false
	}
	if len(old.Env) != len(new.Env) {
		return true
	}
	for k, v := range old.Env {
		if nv, ok := new.Env[k]; !ok || nv != v {
			return true
		}
	}
	// Ссылки ${VAR} в заголовках, skillsDir и других полях сервера тоже
	// раскрываются из окружения процесса набора: новая ссылка без перезапуска
	// осталась бы пустой.
	if !slices.Equal(serverEnvRefs(old), serverEnvRefs(new)) {
		return true
	}
	a := append([]string(nil), old.EnvAllow...)
	b := append([]string(nil), new.EnvAllow...)
	sort.Strings(a)
	sort.Strings(b)
	return !slices.Equal(a, b)
}

// restartSetsUsing перезапускает работающие наборы с этим сервером — путь для
// того, что без рестарта не применится (окружение сервера). Отказ по каждому
// набору уходит в ответ тем же полем, что и у reload: набор, не поднявшийся с
// новым окружением, остаётся остановленным, и ответ 200 не должен это скрывать.
func (m *Manager) restartSetsUsing(server string) ([]string, map[string]string) {
	restarted := []string{}
	failed := map[string]string{}
	servers := m.store.Servers()
	for _, set := range m.setsUsing(server) {
		if !m.rt.status(set).Running {
			continue
		}
		if m.ctx.Err() != nil {
			return restarted, failed
		}
		if _, err := m.RestartSet(m.ctx, set); err != nil {
			m.log.Warn("перезапуск набора после правки окружения сервера не удался", "set", safelog.Value(set.ID), "err", safelog.Value(m.reloadSnapshotLog(set, servers, err)))
			failed[set.ID] = m.reloadSnapshotError(set, servers, err)
			continue
		}
		restarted = append(restarted, set.ID)
	}
	return restarted, failed
}

// reloadSetsUsing перезагружает работающие наборы с этим сервером вместо
// полного перезапуска: процесс набора сам пересоздаёт изменившийся сервер.
// Возвращает применённые наборы и отказ по каждому, где процесс не применил.
func (m *Manager) reloadSetsUsing(server string) ([]string, map[string]string) {
	reloaded := []string{}
	failed := map[string]string{}
	servers := m.store.Servers()
	for _, set := range m.store.Sets() {
		if !slices.Contains(set.Servers, server) || !m.rt.status(set).Running {
			continue
		}
		if m.ctx.Err() != nil {
			return reloaded, failed
		}
		out, err := m.rt.Reload(m.ctx, set, servers)
		switch {
		case err != nil:
			m.log.Warn("reload набора после правки сервера не удался", "set", safelog.Value(set.ID), "err", safelog.Value(m.reloadSnapshotLog(set, servers, err)))
			failed[set.ID] = m.reloadSnapshotError(set, servers, err)
		case out.Error != "":
			failed[set.ID] = m.reloadSnapshotError(set, servers, errors.New(out.Error))
		case len(out.RestartNeeded) > 0:
			failed[set.ID] = m.reloadSnapshotError(set, servers, errors.New("нужен перезапуск: "+strings.Join(out.RestartNeeded, ", ")))
		default:
			reloaded = append(reloaded, set.ID)
		}
	}
	return reloaded, failed
}

// setsUsing — снимок наборов, в списке серверов которых есть server.
func (m *Manager) setsUsing(server string) []*registry.Set {
	out := []*registry.Set{}
	for _, set := range m.store.Sets() {
		if slices.Contains(set.Servers, server) {
			out = append(out, set)
		}
	}
	return out
}

// stopSets останавливает наборы и возвращает id работавших. stopped пишется
// каждому: stopSets — явный демонтаж (удаление сервера), и набор, не работавший
// сейчас, тоже не должен подниматься на boot — иначе resume при удалении его
// сервера оставил бы lastState=running и поднял разобранный набор.
func (m *Manager) stopSets(sets []*registry.Set) []string {
	out := []string{}
	for _, set := range sets {
		wasRunning, _, err := m.stopSet(set)
		if err != nil {
			continue
		}
		if wasRunning {
			out = append(out, set.ID)
		}
	}
	return out
}

// linesParam — сколько строк лога отдать. Потолок нужен, потому что хвост
// читается из файла целиком: lines=100000000 — это запрос на всю память.
func linesParam(r *http.Request, def int) int {
	const maxLines = 5000
	v := r.URL.Query().Get("lines")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return def
	}
	if n > maxLines {
		return maxLines
	}
	return n
}

func serversOrEmpty(servers []registry.Server) []registry.Server {
	if servers == nil {
		return []registry.Server{}
	}
	return servers
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// maskedSecret — то, что панель видит вместо настоящего значения env/headers:
// ключ и форма карты остаются, значение не уходит.
const maskedSecret = "***"

// panelSecretValue: значение нельзя отдавать панели, если имя поля обещает
// секрет (config.IsSecretName) или значение несёт явную форму секрета —
// config.IsSecretValue (префикс токена, URL с учётными данными, long
// high-entropy строка). Широкий инвентарь прокси (config.Secrets) этим не
// затронут: логи и вывод инструментов маскируются как раньше.
func panelSecretValue(name, value string) bool {
	return config.IsSecretName(name) || config.IsSecretValue(value)
}

// maskSecretMap копирует карту, подменяя значения-секреты маской: у
// вызывающего своя карта, живая запись реестра не меняется.
func maskSecretMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for name, value := range in {
		if panelSecretValue(name, value) {
			out[name] = maskedSecret
			continue
		}
		out[name] = value
	}
	return out
}

// maskServer отдаёт копию сервера с замаскированными env/headers/oauth:
// остальные поля панель правит как раньше, а значения секретов не видит.
// OAuth копируется, а не мутируется: живая запись реестра остаётся прежней.
func maskServer(srv registry.Server) registry.Server {
	if srv == nil {
		return nil
	}
	cp := *srv
	cp.Env = maskSecretMap(srv.Env)
	cp.Headers = maskSecretMap(srv.Headers)
	if srv.OAuth != nil {
		oauth := *srv.OAuth
		if oauth.ClientSecret != "" {
			oauth.ClientSecret = maskedSecret
		}
		cp.OAuth = &oauth
	}
	return &cp
}

// maskServerSecrets — серверы для чтения панелью. Экспорт намеренно не
// маскируется: это операторская резервная копия, она обязана восстанавливать
// реестр как записан.
func maskServerSecrets(servers []registry.Server) []registry.Server {
	out := make([]registry.Server, 0, len(servers))
	for _, srv := range servers {
		out = append(out, maskServer(srv))
	}
	return out
}
