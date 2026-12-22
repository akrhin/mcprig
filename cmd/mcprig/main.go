// Command mcprig serves one set of MCP servers behind a single lazy proxy.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/httplisten"
	"github.com/akrhin/mcprig/internal/manager"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

// version is set by the release build.
var version = "dev"

// net/http/pprof регистрирует обработчики в http.DefaultServeMux своим init.
// Приложение слушает собственный mux, поэтому глобальный дефолтный mux
// очищаем: отладочные /debug/pprof/* не должны висеть на DefaultServeMux.
func init() {
	http.DefaultServeMux = http.NewServeMux()
}

// startPprof слушает MCPRIG_PPROF (например 127.0.0.1:6060), когда он задан:
// профиль нужен на живой нагрузке, а не только в бенчмарках.
func startPprof() {
	addr := strings.TrimSpace(os.Getenv("MCPRIG_PPROF"))
	if addr == "" {
		return
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !loopbackHost(host) {
		fmt.Fprintln(os.Stderr, "mcprig: pprof: MCPRIG_PPROF должен быть loopback-адресом (например 127.0.0.1:6060), получен", addr, "— профиль не запущен")
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	// Свои таймауты: у pprof-сервера нет ни WriteTimeout (профиль снимается
	// десятками секунд), ни бюджета заголовков по умолчанию.
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil {
			fmt.Fprintln(os.Stderr, "mcprig: pprof:", err)
		}
	}()
	fmt.Fprintln(os.Stderr, "mcprig: pprof на", addr)
}

func loopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func main() {
	// Скрытый режим: набор запускает сервер сторожем, который переживает
	// SIGKILL набора и гасит свою группу (см. downstream.GuardMain). Разбор
	// флагов сюда не доходит: у режима собственная argv.
	downstream.RunChildGuardMode(os.Args)
	startPprof()
	if err := run(); err != nil {
		// -h: flag уже напечатал usage, это не ошибка.
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		// doctor напечатал отчёт сам; лишняя строка об ошибке только шумит.
		if errors.Is(err, errDoctorProblems) || errors.Is(err, errWarmProblems) {
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "mcprig:", err)
		os.Exit(exitCode(err))
	}
}

// exitCode: 0 — help, 2 — ошибка командной строки, 1 — всё прочее.
func exitCode(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var ue *usageError
	if errors.As(err, &ue) {
		return 2
	}
	return 1
}

// usageError — ошибка командной строки: код возврата 2, как у пакета flag.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// newServeFlags описывает флаги serve один раз: их разбирает и parseArgs, и run.
func newServeFlags() (fs *flag.FlagSet, cfgPath *string, showVersion *bool, addr *string) {
	return newServeFlagsNamed("serve")
}

// newServeFlagsNamed — те же флаги под другим именем для help без подкоманды.
func newServeFlagsNamed(name string) (fs *flag.FlagSet, cfgPath *string, showVersion *bool, addr *string) {
	fs = flag.NewFlagSet(name, flag.ContinueOnError)
	cfgPath = fs.String("config", defaultConfigPath(), "путь к файлу servers.json")
	showVersion = fs.Bool("version", false, "показать версию и выйти")
	addr = fs.String("addr", "", "адрес прослушивания, по умолчанию берётся из поля transport конфигурации")
	return fs, cfgPath, showVersion, addr
}

// newPanelFlags: у panel нет флагов — он настраивается переменными окружения,
// поэтому -h печатает их список. FlagSet нужен ради этого списка и ради
// отказа на любой другой аргумент.
func newPanelFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("panel", flag.ContinueOnError)
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: mcprig panel")
		fmt.Fprintln(out, "панель настраивается переменными окружения:")
		for _, e := range panelEnv {
			fmt.Fprintf(out, "  %-24s %s\n", e[0], e[1])
		}
	}
	return fs
}

// panelEnv — переменные, которые режим panel действительно читает: строки
// manager.FromEnv, затем OpenBao из manager.NewSecrets, затем tool-out и pprof,
// которые живут в run этого режима. Порядок сгруппирован: пути, сеть, вход,
// TLS, прокси, OpenBao, прочее. Число строк и набор имён — контракт: их
// повторяют docs/*/cli.md и тест TestPanelHelpListsEnv.
var panelEnv = [][2]string{
	{"MCPRIG_DATA_DIR", "весь каталог состояния: реестр, ключи, OAuth-токены, журналы, stats; в образах /data (по умолчанию $XDG_STATE_HOME/mcprig)"},
	{"XDG_STATE_HOME", "база каталога состояния, если MCPRIG_DATA_DIR пуст (по умолчанию ~/.local/state)"},
	{"MCPRIG_CLI", "бинарник набора (по умолчанию текущий исполняемый файл)"},
	{"MCPRIG_SEED_FILE", "JSON servers[]/sets[] для пустого реестра (пусто — реестр остаётся пустым)"},
	{"MCPRIG_HOST", "адрес прослушивания панели (127.0.0.1)"},
	{"MCPRIG_PORT", "порт панели (9091)"},
	{"MCPRIG_PUBLIC_URL", "публичный адрес панели: redirect OAuth и Secure-cookie (пусто — из HOST и PORT)"},
	{"MCPRIG_BIND_IP", "transport.host в servers.json каждого набора (0.0.0.0)"},
	{"MCPRIG_PASSWORD", "пароль входа в панель (пусто — нужен прокси-секрет или MCPRIG_AUTH=off)"},
	{"MCPRIG_PASSWORD_HASH", "scrypt-хеш пароля; задан — пароль из MCPRIG_PASSWORD не читается"},
	{"MCPRIG_USER", "имя входа (admin)"},
	{"MCPRIG_AUTH", "off — без входа в панель (по умолчанию вход обязателен)"},
	{"MCPRIG_TLS_CERT", "сертификат панели, только вместе с MCPRIG_TLS_KEY (пусто — http)"},
	{"MCPRIG_TLS_KEY", "ключ панели, только вместе с MCPRIG_TLS_CERT"},
	{"MCPRIG_PROXY_SECRET", "общий секрет с доверенным прокси, короче 32 символов — предупреждение"},
	{"MCPRIG_TRUSTED_PROXIES", "IP/CIDR через запятую, чьи X-Forwarded-* верят (loopback)"},
	{"MCPRIG_USER_HEADER", "заголовок с именем пользователя от прокси (Remote-User)"},
	{"MCPRIG_ALLOWED_HOSTS", "Host через запятую (только loopback-хосты)"},
	{"BAO_ADDR", "адрес OpenBao KV для секретов наборов (пусто — только локальный env-файл)"},
	{"OPENBAO_ADDR", "то же, что BAO_ADDR, если тот пуст"},
	{"BAO_TOKEN", "токен OpenBao; без него и BAO_ADDR секреты только локальные"},
	{"OPENBAO_TOKEN", "то же, что BAO_TOKEN, если тот пуст"},
	{"BAO_MOUNT", "KV v2 mount в OpenBao (secret)"},
	{"BAO_PREFIX", "префикс путей внутри mount (mcp)"},
	{"MCPRIG_TOOLOUT_TTL", "срок жизни обрезанных ответов в tool-out (24h)"},
	{"MCPRIG_TOOLOUT_MAX", "объём tool-out, K/M/G (256MiB)"},
	{"MCPRIG_PPROF", "адрес pprof-сервера, например 127.0.0.1:6060 (пусто — выключен)"},
}

func newStdioFlags() (fs *flag.FlagSet, cfgPath *string) {
	fs = flag.NewFlagSet("stdio", flag.ContinueOnError)
	cfgPath = fs.String("config", defaultConfigPath(), "путь к файлу servers.json")
	return fs, cfgPath
}

// parseFlags разбирает флаги подкоманды. -h/-help — ErrHelp как есть:
// usage уже напечатан flag, main выйдет с кодом 0.
func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return flag.ErrHelp
		}
		return &usageError{err.Error()}
	}
	if fs.NArg() > 0 {
		return &usageError{fmt.Sprintf("лишние аргументы: %s; команда принимает: serve|stdio|auth|approve|panel|init|doctor|warm|status|logs", strings.Join(fs.Args(), ", "))}
	}
	return nil
}

// cliCommand — разобранная команда: один разбор флагов на запуск. rest хранит
// аргументы после подкоманды для тестов parseArgs, run выполняет команду с уже
// разобранными значениями (run*Config), не разбирая флаги повторно.
type cliCommand struct {
	mode string
	rest []string
	run  func() error
}

// parseCommand отделяет подкоманду от её флагов и отбивает лишние позиционные
// аргументы. Неизвестная подкоманда — ошибка, а не молчаливый serve: иначе
// опечатка поднимает прокси с конфигом по умолчанию.
func parseCommand(args []string) (*cliCommand, error) {
	if len(args) == 0 {
		fs, cfgPath, showVersion, addr := newServeFlags()
		if err := parseFlags(fs, nil); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "serve",
			run:  func() error { return runServeConfig(cfgPath, showVersion, addr) },
		}, nil
	}
	// Флаги без подкоманды — это serve: так исторически запускают прокси.
	if strings.HasPrefix(args[0], "-") {
		// Подкоманды нет — help печатает имя программы, а не "serve".
		fs, cfgPath, showVersion, addr := newServeFlagsNamed("mcprig")
		if err := parseFlags(fs, args); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "serve", rest: args,
			run: func() error { return runServeConfig(cfgPath, showVersion, addr) },
		}, nil
	}
	switch args[0] {
	case "serve":
		fs, cfgPath, showVersion, addr := newServeFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "serve", rest: args[1:],
			run: func() error { return runServeConfig(cfgPath, showVersion, addr) },
		}, nil
	case "stdio":
		fs, cfgPath := newStdioFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "stdio", rest: args[1:],
			run: func() error { return runStdioConfig(cfgPath) },
		}, nil
	case "auth":
		// Позиционный аргумент — имя сервера, поэтому разбор внутри runAuth.
		rest := args[1:]
		return &cliCommand{mode: "auth", rest: rest, run: func() error { return runAuth(rest) }}, nil
	case "approve":
		// Позиционные server/tool, поэтому разбор внутри runApprove.
		rest := args[1:]
		return &cliCommand{mode: "approve", rest: rest, run: func() error { return runApprove(rest) }}, nil
	case "init":
		rest := []string(nil)
		if len(args) > 1 {
			rest = args[1:]
		}
		return &cliCommand{mode: "init", rest: rest, run: func() error { return runInit(rest) }}, nil
	case "doctor":
		fs, cfgPath, asJSON := newDoctorFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "doctor", rest: args[1:],
			run: func() error { return runDoctorConfig(cfgPath, asJSON) },
		}, nil
	case "warm":
		fs, o := newWarmFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "warm", rest: args[1:],
			run: func() error { return runWarmConfig(o) },
		}, nil
	case "status":
		fs, o := newStatusFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "status", rest: args[1:],
			run: func() error { return runStatusConfig(o) },
		}, nil
	case "logs":
		fs, o := newLogsFlags()
		if err := parseFlags(fs, args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "logs", rest: args[1:],
			run: func() error { return runLogsConfig(o) },
		}, nil
	case "panel":
		if err := parseFlags(newPanelFlags(), args[1:]); err != nil {
			return nil, err
		}
		return &cliCommand{
			mode: "panel",
			run:  func() error { return manager.Run(manager.FromEnv(version)) },
		}, nil
	}
	return nil, &usageError{fmt.Sprintf("неизвестная подкоманда %q; доступны: serve, stdio, auth, approve, panel, init, doctor, warm, status, logs", args[0])}
}

// parseArgs — разбор для тестов: та же команда, что выполняет run, но без
// запуска. Флаги разбираются один раз внутри parseCommand.
func parseArgs(args []string) (mode string, rest []string, err error) {
	cmd, err := parseCommand(args)
	if err != nil {
		return "", nil, err
	}
	return cmd.mode, cmd.rest, nil
}

// tooloutInterval is a variable only so a test can shorten the sweep; serve and
// stdio both use it.
var tooloutInterval = toolout.Interval

// startToolout sweeps the tool-out directory now and then periodically until ctx
// is done. serve and stdio share one base directory — the same one the proxy
// writes truncated answers into — so stdio's files are cleaned too.
//
// A set started by the panel (MCPRIG_SET) does not sweep: the panel owns every
// tool-out directory below its data dir, and two owners of one directory only
// made the loser log ENOENT warnings every interval. The returned channel is
// nil when no sweeper was started.
func startToolout(ctx context.Context, log *slog.Logger, tr *config.HTTPTransport) <-chan struct{} {
	if os.Getenv("MCPRIG_SET") != "" {
		return nil
	}
	cfg, warns := toolout.FromEnv()
	if tr != nil {
		var tw []string
		cfg, tw = toolout.ApplyTransport(cfg, tr.ToolOutTTL, tr.ToolOutMax)
		warns = append(warns, tw...)
	}
	for _, w := range warns {
		log.Warn("tool-out: " + w)
	}
	return toolout.Run(ctx, toolout.Base(), cfg, tooloutInterval, log)
}

func run() error {
	cmd, err := parseCommand(os.Args[1:])
	if err != nil {
		return err
	}
	return cmd.run()
}

func runServeConfig(cfgPath *string, showVersion *bool, addr *string) error {
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	// Перехват сигналов до Listen и любого долгого старта: SIGTERM в окне
	// запуска иначе убивал процесс по умолчанию (signal: terminated) вместо
	// штатной остановки.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	stopTracing := startTracing(log)
	tracingStopped := false
	defer func() {
		if !tracingStopped {
			stopTracing(context.Background())
		}
	}()
	store, err := oauth.OpenStore(stateDir())
	if err != nil {
		return err
	}
	// Состояние процесса — хвосты, история, статус — живёт в MCPRIG_DATA_DIR,
	// когда он задан (панель, systemd, контейнер): /config может быть read-only.
	base := stateBase(*cfgPath)
	// Env: ребёнку уходит whitelist плюс envAllow сервера, а не весь os.Environ().
	conn := &downstream.Connector{Version: version, OAuth: cfg.OAuth, Store: store, Log: log, Env: downstream.EnvFor}
	// stderr детей набора — в файл: панель читает его как «лог сервера».
	// stdout ребёнка занят протоколом.
	conn.ServerLogs = downstream.NewServerLogs(base, log)
	var hist *stats.History
	mgr := mcpserver.New(cfg, version, conn)
	cleanupNeeded := true
	// cleanup гасит менеджер и историю в общем дедлайне остановки: зависшее
	// закрытие не должно выходить за TimeoutStopSec сервиса.
	cleanup := func(ctx context.Context) {
		if !cleanupNeeded {
			return
		}
		cleanupNeeded = false
		phases := cleanupPhases{
			manager: mgr.Close,
			tracing: func() error { stopTracing(ctx); return nil },
		}
		tracingStopped = true
		// Хвосты серверов — открытые файлы: закрываем их и тогда, когда
		// mgr.Close не уложился в бюджет; на Windows открытый хэндл мешает
		// удалить каталог набора.
		if conn.ServerLogs != nil {
			phases.serverLogs = conn.ServerLogs.Close
		}
		if hist != nil {
			phases.history = hist.Close
		}
		runCleanup(ctx, log, phases)
	}
	defer func() {
		if cleanupNeeded {
			c, cancel := context.WithTimeout(context.Background(), serveShutdownBudget)
			defer cancel()
			cleanup(c)
		}
	}()
	mgr.LockPath = lockPath()
	// Каталог набора — база для data-dir скиллов (<set>/skills); Server()
	// обязан увидеть его до регистрации ресурсов.
	mgr.SetDir = filepath.Dir(*cfgPath)

	rec := stats.NewRecorder(os.Getenv("MCPRIG_SET"), 0)
	// Recorder до прогрева: прогрев наполняет кэш инструментов и публикует
	// вес схем, иначе панель видит ноль до первого list_commands.
	mgr.Stats = rec

	// История в том же каталоге состояния: без неё прокси работает дальше.
	if h, err := stats.OpenHistory(filepath.Join(base, "stats"), log); err != nil {
		log.Warn("stats: история на диске недоступна", "err", err)
	} else {
		hist = h
		rec.SetHistory(hist)
	}

	// Прогрев и выгрузка простоя: статус — в каталоге состояния, чтобы панель
	// показала его в том же /api/state. Сам прогрев запускается не здесь, а
	// первым контактом клиента (см. mcpserver.noteContact).
	startStatus(mgr, base, log)
	// Маркер усечения называет /tool-out, только когда файл можно забрать: у
	// открытого набора ключа нет, и подсказка вела бы в 401.
	mgr.ToolOutURL.Store(len(transportTokens(cfg)) > 0)

	listen := *addr
	if listen == "" {
		host := cfg.Transport.Host
		if host == "" {
			host = "127.0.0.1"
		}
		port := cfg.Transport.Port
		if port == 0 {
			port = 9100
		}
		listen = net.JoinHostPort(host, fmt.Sprint(port))
	}
	// Слушаем до сборки обработчика: и маркер /tool-out, и authority Host
	// обязаны называть порт, который реально занят, — -addr старше
	// transport.port.
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", listen)
	if err != nil {
		return err
	}
	boundPort := ln.Addr().(*net.TCPAddr).Port
	serveAfterListen()

	if cfg.Transport != nil {
		// id набора: панель пишет его в servers.json; ручной serve живёт на
		// MCPRIG_SET. Он попадает в путь маркера /tool-out/<set>/<dump>.
		cfg.Transport.SetID = setIDFor(cfg)
		mgr.SetID = cfg.Transport.SetID
		mgr.ToolOutBase = serveTransport(cfg, *addr, boundPort)
	}
	handler, err := httplisten.NewListening(cfg, mgr.Server(), log, rec, boundPort)
	if err != nil {
		_ = ln.Close()
		return err
	}

	// ReadTimeout не ставим: SSE-поток набора нельзя рвать по времени.
	srv := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}

	// Сторож родителя (панель держит write-конец pipe): EOF значит, что панель
	// погибла, в том числе от SIGKILL, — инициируем штатную остановку.
	if wd := manager.ParentWatchdog(ctx); wd != nil {
		go func() {
			select {
			case <-wd:
				log.Warn("родитель панели завершился — штатная остановка набора")
				stop()
			case <-ctx.Done():
			}
		}()
	}

	// SIGHUP перечитывает servers.json на живом процессе: супервизор правит
	// один сервер и не рвёт набор целиком.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	go reloadLoop(ctx, hup, mgr, handler, *cfgPath, log)

	// Выгрузки усечённых ответов чистятся при старте и дальше периодически —
	// если каталогом владеет не панель.
	startToolout(ctx, log, cfg.Transport)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	log.Info("прокси слушает", "addr", ln.Addr().String(), "servers", len(cfg.Usable()))

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdown, cancel := context.WithTimeout(context.Background(), serveShutdownBudget)
	defer cancel()
	shutErr := make(chan error, 1)
	go func() { shutErr <- srv.Shutdown(shutdown) }()
	cleanup(shutdown)
	if err := <-shutErr; err != nil {
		log.Warn("HTTP-сервер набора не остановился штатно", "err", err)
	}
	return nil
}

// serveAfterListen — тестовый шов после Listen: тест доставляет SIGTERM в
// окно запуска и проверяет, что сигнал уже перехвачен. В бою nil-подобная пустышка.
var serveAfterListen = func() {}

// serveShutdownBudget — общий дедлайн штатной остановки serve-процесса набора
// (HTTP shutdown, закрытие менеджера, история stats): 8 с против systemd
// TimeoutStopSec=10 у deploy/mcprig-set@.service, запас 2 с до внешнего
// SIGKILL. Панель (deploy/mcprig.service, TimeoutStopSec=15) живёт по
// manager.DefaultShutdownBudget (12 с). Переменная — тесты сокращают.
var serveShutdownBudget = 8 * time.Second

// cleanupPhases — закрытия, которые cleanup выполняет в общем бюджете
// остановки; nil-фаза пропускается. Функции внедряются, чтобы тест мог
// проверить зависшую фазу без настоящего менеджера и истории.
type cleanupPhases struct {
	manager    func() error
	serverLogs func() error
	history    func() error
	tracing    func() error
}

// runCleanup закрывает фазы по порядку, каждую не дольше дедлайна ctx:
// зависшая фаза не выходит за TimeoutStopSec, а следующие всё равно
// запускаются (в фоне, если дедлайн уже истёк).
func runCleanup(ctx context.Context, log *slog.Logger, phases cleanupPhases) {
	run := func(errMsg, timeoutMsg string, closeFn func() error) {
		if closeFn == nil {
			return
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := closeFn(); err != nil {
				log.Warn(errMsg, "err", err)
			}
		}()
		if !waitShutdown(ctx, done) {
			log.Warn(timeoutMsg)
		}
	}
	run("закрытие менеджера", "менеджер набора не закрылся за отведённое время остановки", phases.manager)
	run("закрытие логов серверов", "логи серверов не закрылись за отведённое время остановки", phases.serverLogs)
	run("история stats: закрытие", "история stats не закрылась за отведённое время остановки", phases.history)
	run("остановка трассировки", "трассировка не остановилась за отведённое время остановки", phases.tracing)
}

// waitShutdown ждёт закрытие не дольше дедлайна ctx.
func waitShutdown(ctx context.Context, done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}

// setIDFor resolves the set id: the file's value, else MCPRIG_SET. Startup and
// reload both call it — a reload of a file without setId must not report a
// spurious setId restart against the normalized live value and skip SetAuth.
func setIDFor(cfg *config.Config) string {
	setID := strings.TrimSpace(cfg.Transport.SetID)
	if setID == "" {
		setID = strings.TrimSpace(os.Getenv("MCPRIG_SET"))
	}
	return setID
}

// serveTransport derives the marker base from what the bound listener decided:
// the panel-written public address wins; without it the host the listener
// actually bound yields http://<host>:<bound port>. Both host and port come
// from the listener: -addr can override transport.host as well as
// transport.port, and the guard's request-Host authority takes the same bound
// port, so the marker never names an address nothing serves. An empty addr
// keeps the configured host; an addr without a host (":8080") or a wildcard
// host promises nothing a client can dial: the base stays empty and the marker
// falls back to the request Host.
func serveTransport(cfg *config.Config, addr string, boundPort int) string {
	if base := cfg.Transport.ToolOutBase; base != "" {
		return base
	}
	host := cfg.Transport.Host
	if addr != "" {
		// net.Listen already accepted addr, so it names a host and a port.
		if h, _, err := net.SplitHostPort(addr); err == nil {
			host = h
		}
	}
	if host == "" || wildcardHost(host) {
		return ""
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(boundPort))
}

// wildcardHost reports whether host is a wildcard address rather than one a
// client can dial: 0.0.0.0, ::, ::0 and any other zero form.
func wildcardHost(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsUnspecified()
}

// reloadLoop перечитывает servers.json по SIGHUP, пока процесс жив.
func reloadLoop(ctx context.Context, hup <-chan os.Signal, mgr *mcpserver.Manager, handler *httplisten.Server, cfgPath string, log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
		}
		res := reloadOnce(mgr, handler, cfgPath, log)
		added, updated, removed, reset := countApplied(res.Applied)
		log.Info(fmt.Sprintf("reload: применено %d, изменено %d, удалено %d, generation %d",
			len(res.Applied), updated+reset, removed, res.Generation),
			"added", added, "updated", updated, "reset", reset, "removed", removed,
			"restartNeeded", res.RestartNeeded, "err", res.Err)
	}
}

// reloadOnce делает одну попытку и пишет ack супервизору. Битый конфиг не
// роняет набор: прежний конфиг продолжает работать, ошибка уходит в status.
func reloadOnce(mgr *mcpserver.Manager, handler *httplisten.Server, cfgPath string, log *slog.Logger) mcpserver.ReloadResult {
	dir := filepath.Dir(cfgPath)
	// Метку читаем до работы: пока грузится конфиг, супервизор может начать
	// следующую попытку, и её nonce не должен достаться нашему ответу.
	nonce, nonceErr := readReloadNonce(dir)
	if nonceErr != nil && !errors.Is(nonceErr, os.ErrNotExist) {
		log.Warn("reload.request не прочитан: ответ не совпадёт с меткой супервизора", "err", nonceErr)
	}
	cfg, err := config.Load(cfgPath)
	var res mcpserver.ReloadResult
	if err != nil {
		res = mgr.ReloadFailed(err)
	} else {
		// Профили и токены — одно поколение, поэтому сначала Reload, потом
		// ключи: SetAuth до Reload отдал бы слушателю ключ новой таблицы,
		// пока менеджер ещё держит старую, и такой ключ прошёл бы без
		// профиля. Транспортные поля, отвергнутые Reload, откатывают и
		// профили — тогда новые ключи не принимаются до перезапуска набора.
		if cfg.Transport != nil {
			cfg.Transport.SetID = setIDFor(cfg)
		}
		res = mgr.Reload(cfg)
		switch {
		case handler == nil || cfg.Transport == nil:
		case len(res.RestartNeeded) > 0:
			log.Warn("reload: транспортные поля не вступили в силу, новые ключи начнут приниматься после перезапуска набора",
				"restartNeeded", strings.Join(res.RestartNeeded, ", "))
		default:
			handler.SetAuth(transportTokens(cfg), cfg.Transport.AllowAnonymous, cfg.Transport.ClientNames, cfg.Transport.ServiceToken)
			// Маркер /tool-out следует за ключами: у открытого набора ключа
			// нет, и подсказка вела бы в 401.
			mgr.ToolOutURL.Store(len(transportTokens(cfg)) > 0)
		}
	}
	if nonceErr != nil && !errors.Is(nonceErr, os.ErrNotExist) {
		res.Err = strings.TrimLeft(res.Err+"; reload.request не прочитан: "+reloadErrWithoutPath(nonceErr, dir), "; ")
	}
	if werr := writeReloadStatus(filepath.Join(dir, "reload.status"), res, nonce); werr != nil {
		log.Warn("reload.status не записан", "err", werr)
		res.Err = strings.TrimLeft(res.Err+"; reload.status не записан: "+reloadErrWithoutPath(werr, dir), "; ")
	}
	return res
}

// reloadErrWithoutPath убирает каталог данных из текста ошибки ФС: причина
// уходит в reload.status и дальше в ответ панели, абсолютный путь наружу не нужен.
func reloadErrWithoutPath(err error, dir string) string {
	text := err.Error()
	if dir != "" && dir != "." {
		text = strings.ReplaceAll(text, dir+string(os.PathSeparator), "")
		text = strings.ReplaceAll(text, dir, ".")
	}
	return text
}

// transportTokens — токены, которые принимает слушатель: список ключей, а у
// файла с одним ключом — сам authToken.
func transportTokens(cfg *config.Config) []string {
	if cfg == nil || cfg.Transport == nil {
		return nil
	}
	if len(cfg.Transport.AuthTokens) > 0 {
		return cfg.Transport.AuthTokens
	}
	if cfg.Transport.AuthToken != "" {
		return []string{cfg.Transport.AuthToken}
	}
	return nil
}

// readReloadNonce берёт метку попытки, которую супервизор положил рядом с
// конфигом до SIGHUP: ack несёт её, и ответ прошлой попытки не сойдёт за новый.
func readReloadNonce(dir string) (string, error) {
	body, err := os.ReadFile(filepath.Join(dir, "reload.request"))
	if err != nil {
		return "", err
	}
	var req struct {
		Nonce string `json:"nonce"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return "", err
	}
	return req.Nonce, nil
}

// countApplied считает записи вида "added:name".
func countApplied(applied []string) (added, updated, removed, reset int) {
	for _, item := range applied {
		switch {
		case strings.HasPrefix(item, "added:"):
			added++
		case strings.HasPrefix(item, "updated:"):
			updated++
		case strings.HasPrefix(item, "removed:"):
			removed++
		case strings.HasPrefix(item, "reset:"):
			reset++
		}
	}
	return added, updated, removed, reset
}

// reloadStatus — единственный ack для супервизора: HTTP для этого не заводим.
type reloadStatus struct {
	// Nonce повторяет reload.request: ответ относится ровно к этой попытке.
	Nonce         string   `json:"nonce,omitempty"`
	Generation    int      `json:"generation"`
	At            string   `json:"at"`
	Applied       []string `json:"applied"`
	RestartNeeded []string `json:"restartNeeded"`
	Error         string   `json:"error"`
}

// writeReloadStatus пишет status атомарно (временный файл + rename), чтобы
// супервизор не прочитал половину: старый файл остаётся до удачного rename.
func writeReloadStatus(path string, res mcpserver.ReloadResult, nonce string) error {
	st := reloadStatus{
		Nonce:         nonce,
		Generation:    res.Generation,
		At:            time.Now().Format(time.RFC3339),
		Applied:       res.Applied,
		RestartNeeded: res.RestartNeeded,
		Error:         res.Err,
	}
	if st.Applied == nil {
		st.Applied = []string{}
	}
	if st.RestartNeeded == nil {
		st.RestartNeeded = []string{}
	}
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return atomicfile.WriteNoSync(path, body)
}

func defaultConfigPath() string {
	return filepath.Join(platform.DefaultConfigDir(), "servers.json")
}

// stateBase — каталог состояния процесса: MCPRIG_DATA_DIR, когда задан
// (панель, systemd-набор, контейнер), иначе каталог servers.json. В контейнере
// /config может быть только для чтения, и история/статус/хвосты иначе теряются.
func stateBase(cfgPath string) string {
	if dir := os.Getenv("MCPRIG_DATA_DIR"); dir != "" {
		return dir
	}
	return filepath.Dir(cfgPath)
}

// statusFileFor — путь файла статуса в каталоге состояния набора. Каталог
// может быть только для чтения: тогда файла нет и путь пуст.
func statusFileFor(dir string) (string, error) {
	probe, err := os.CreateTemp(dir, ".status-probe-*")
	if err != nil {
		return "", err
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return filepath.Join(dir, manager.RuntimeStatusName), nil
}

// startStatus включает прогрев по контакту, репер простоя и файл статуса в
// каталоге состояния набора: его же читает панель. Каталог только для чтения —
// статуса нет, а репер работает: выгрузка простоя от файла не зависит.
func startStatus(mgr *mcpserver.Manager, dir string, log *slog.Logger) {
	path, err := statusFileFor(dir)
	if err != nil {
		log.Warn("файла статуса не будет: каталог состояния только для чтения, репер работает",
			"dir", dir, "err", err)
	} else {
		mgr.StatusFile = path
	}
	mgr.StartStatus()
	// Набор обслуживает клиентов — греем остальные серверы по первому запросу.
	// Признак ставится после StartStatus: ранний выход из startStatus остаётся
	// видимым тесту, а не маскируется заранее выставленным полем.
	mgr.PrewarmOnContact = true
}

// stdioClient — метка клиента в истории stdio-режима: клиент у процесса один.
const stdioClient = "stdio"

func runStdioConfig(cfgPath *string) error {
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	stopTracing := startTracing(log)
	tracingStopped := false
	defer func() {
		if !tracingStopped {
			stopTracing(context.Background())
		}
	}()
	store, err := oauth.OpenStore(stateDir())
	if err != nil {
		return err
	}
	// Env: ребёнку уходит whitelist плюс envAllow сервера, а не весь os.Environ().
	conn := &downstream.Connector{Version: version, OAuth: cfg.OAuth, Store: store, Log: log, Env: downstream.EnvFor}
	var hist *stats.History
	mgr := mcpserver.New(cfg, version, conn)
	cleanupNeeded := true
	// cleanup гасит менеджер и историю в общем дедлайне остановки: зависшее
	// закрытие не должно выходить за TimeoutStopSec сервиса.
	cleanup := func(ctx context.Context) {
		if !cleanupNeeded {
			return
		}
		cleanupNeeded = false
		phases := cleanupPhases{
			manager: mgr.Close,
			tracing: func() error { stopTracing(ctx); return nil },
		}
		tracingStopped = true
		// Хвосты серверов — открытые файлы: закрываем их и тогда, когда
		// mgr.Close не уложился в бюджет; на Windows открытый хэндл мешает
		// удалить каталог набора.
		if conn.ServerLogs != nil {
			phases.serverLogs = conn.ServerLogs.Close
		}
		if hist != nil {
			phases.history = hist.Close
		}
		runCleanup(ctx, log, phases)
	}
	defer func() {
		if cleanupNeeded {
			c, cancel := context.WithTimeout(context.Background(), serveShutdownBudget)
			defer cancel()
			cleanup(c)
		}
	}()
	mgr.LockPath = lockPath()
	// Каталог набора — база для data-dir скиллов (<set>/skills).
	mgr.SetDir = filepath.Dir(*cfgPath)

	// Прогрев по первому запросу и выгрузка простоя действуют и здесь: клиент
	// stdio платит за холодный старт так же, как HTTP-клиент. Статус stdio
	// оставлен рядом с конфигом: процесса с панелью у него нет.
	startStatus(mgr, filepath.Dir(*cfgPath), log)

	// История вызовов: у stdio нет панели над процессом, но разрез по
	// периодам читается с диска так же, как у набора. Без неё прокси работает
	// дальше — клиенту важнее ответ, чем учёт.
	rec := stats.NewRecorder(os.Getenv("MCPRIG_SET"), 0)
	rec.SetClientLabel(stdioClient)
	if h, err := stats.OpenHistory(filepath.Join(stateDir(), "stdio", "stats"), log); err != nil {
		log.Warn("stats: история на диске недоступна", "err", err)
	} else {
		hist = h
		rec.SetHistory(hist)
	}
	mgr.Stats = rec

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Выгрузки усечённых ответов копятся в том же базовом каталоге, что у
	// serve, и чистить их должен сам процесс: stdio-набор живёт без панели.
	startToolout(ctx, log, cfg.Transport)

	return mgr.Server().Run(ctx, &mcp.StdioTransport{})
}

// startTracing включает OTLP-экспорт, если он задан окружением. Возвращённая
// функция гасит экспортер и дописывает накопленный батч: иначе последние спаны
// теряются вместе с процессом.
func startTracing(log *slog.Logger) func(context.Context) {
	shutdown, err := mcpserver.SetupTracing(context.Background())
	if err != nil {
		log.Warn("трассировка: экспортер не поднялся, спаны не уходят", "err", err)
	}
	return func(base context.Context) {
		ctx, cancel := context.WithTimeout(base, 5*time.Second)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			log.Warn("трассировка: остановка экспортера", "err", err)
		}
	}
}

// stateDir holds what must survive a restart but is not configuration: OAuth
// tokens now, the manager's registry later.
func stateDir() string {
	if dir := os.Getenv("MCPRIG_DATA_DIR"); dir != "" {
		return dir
	}
	return platform.DefaultStateDir()
}

// lockPath names the approved-descriptor record. A set process gets its own
// directory in MCPRIG_DATA_DIR (internal/manager/runtime.go, setEnv), so the
// file sits right there — the same path the panel reads and approves. A manual
// serve without a set has nobody to approve, and the quarantine stays off.
func lockPath() string {
	if dir := os.Getenv("MCPRIG_DATA_DIR"); dir != "" {
		return filepath.Join(dir, "tools.lock.json")
	}
	return ""
}
