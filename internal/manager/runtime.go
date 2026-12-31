package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
)

const (
	readyBudget = 15 * time.Second
	readyPoll   = 250 * time.Millisecond
	// listenerGrace — окно вне Linux, где принадлежность слушателя процессу не
	// проверить: за него процесс, которому порт занят, успевает умереть.
	listenerGrace = 300 * time.Millisecond
	maxRestarts   = 5
	maxBackoff    = 30 * time.Second
	stopGrace     = 5 * time.Second
	closeGrace    = 3 * time.Second
	// closeLockBudget — сколько closeSet ждёт блокировку набора, а не полный
	// readyBudget: стартующий набор иначе задерживал бы остановку панели за
	// systemd TimeoutStopSec=15; после дедлайна closeSet ещё даёт процессу
	// closeGrace и killConfirmGrace на подтверждение SIGKILL.
	closeLockBudget  = 4 * time.Second
	killConfirmGrace = 2 * time.Second
	browseStopGrace  = time.Second
	// DefaultShutdownBudget — бюджет штатной остановки панели: systemd
	// TimeoutStopSec=15, запас на гарантированный выход. serve-процесс набора
	// берёт свой serveShutdownBudget=8s против mcprig-set@.service
	// TimeoutStopSec=10. Фазы (health, browse, lock, kill, notify) делят один
	// дедлайн, создаваемый при сигнале; тесты переопределяют его
	// Options.shutdownBudget/полем Runtime.
	DefaultShutdownBudget = 12 * time.Second
	maxLogBytes           = 5 << 20
	reloadPoll            = 50 * time.Millisecond
)

// reloadBudget — сколько супервизор ждёт ответа процесса набора на SIGHUP:
// набор перечитывает servers.json и пишет reload.status сам. Var, а не const:
// тесты укорачивают ожидание ack.
var reloadBudget = 3 * time.Second

// RuntimeStatus — то, что отдаётся клиенту по start/stop/restart.
type RuntimeStatus struct {
	ID        string `json:"id"`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
	Port      int    `json:"port"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	Restarts  int    `json:"restarts,omitempty"`
	Error     string `json:"error,omitempty"`
	// Prewarm, Search и Servers — отчёт самого процесса набора из
	// sets/<id>/runtime.status, пересказанный как есть: панель не разбирает
	// его поля, а набор не обязан знать типы панели.
	Prewarm json.RawMessage `json:"prewarm,omitempty"`
	Search  json.RawMessage `json:"search,omitempty"`
	Servers json.RawMessage `json:"servers,omitempty"`
}

type process struct {
	cmd       *exec.Cmd
	pid       int
	port      int
	startedAt time.Time
	restarts  int
	stopping  bool
	exited    bool
	exitCode  int
	err       string
	done      chan struct{}
	// gen — поколение процесса: по нему Forget не трогает состояние нового
	// набора с тем же id.
	gen uint64
	// writer — владелец открытого лога набора; wait закрывает актуальный файл
	// после ротации, а не первоначальный fd.
	writer *logWriter
	// watchdog — write-конец pipe сторожа родителя (Unix): закрывается при
	// остановке/wait, а смерть панели закрывает его силой ядра.
	watchdog *os.File
	// job — дерево процессов набора: на Windows Job Object с
	// KILL_ON_JOB_CLOSE, на Unix— группа процессов для Terminate/Close.
	job *platform.Job
}

// Runtime — супервизия наборов: один процесс на набор, своя блокировка на
// набор, отдельная группа процессов, чтобы не оставлять внуков.
type Runtime struct {
	dataDir string
	cliPath string
	bindIP  string
	// probeAddr — адрес проб: bindIP, а для «все интерфейсы» — loopback.
	probeAddr string
	// allowedHosts попадает в конфиг каждого набора: без него набор отвечает
	// «forbidden host» на своё же имя из локальной сети, хотя панель открыта.
	allowedHosts []string
	// publicURL — публичный адрес панели: хост для внешнего адреса набора.
	publicURL string
	sec       *Secrets
	log       *slog.Logger
	notify    *notifier
	// shutdownBudget — бюджет Close/CloseUntil, если вызывающий не дал своего
	// дедлайна; по умолчанию DefaultShutdownBudget.
	shutdownBudget time.Duration

	mu    sync.Mutex
	procs map[string]*process
	rings map[string]*ring
	locks map[string]*setLock
	// nonces — метка последней попытки перезагрузки набора: по ней отличаем
	// свой ack от запоздалого ответа прежнего процесса.
	nonces map[string]string
	// gens — последнее поколение процесса на id: Forget-очистка старого
	// удаления не должна снимать состояние нового набора.
	gens    map[string]uint64
	procSeq uint64
	closed  bool

	// reload отдаёт актуальные набор и серверы для отложенного перезапуска:
	// снимок первого старта к моменту рестарта устаревает.
	reload func(id string) (*registry.Set, []registry.Server)
	// reloadContext — то же с дедлайном операции: чтение набора и серверов
	// не должно ждать чужого писателя Store.mu дольше бюджета reload.
	reloadContext func(ctx context.Context, id string) (*registry.Set, []registry.Server, error)
}

func (rt *Runtime) reloadSnapshot(ctx context.Context, id string) (*registry.Set, []registry.Server, error) {
	if rt.reloadContext != nil {
		return rt.reloadContext(ctx, id)
	}
	if rt.reload != nil {
		set, servers := rt.reload(id)
		return set, servers, nil
	}
	return nil, nil, nil
}

func NewRuntime(dataDir, cliPath, bindIP string, sec *Secrets, log *slog.Logger) *Runtime {
	if log == nil {
		log = slog.Default()
	}
	return &Runtime{
		dataDir:        dataDir,
		cliPath:        cliPath,
		bindIP:         bindIP,
		probeAddr:      LoopbackAddr(bindIP),
		sec:            sec,
		log:            log,
		notify:         newNotifier(log),
		shutdownBudget: DefaultShutdownBudget,
		procs:          map[string]*process{},
		rings:          map[string]*ring{},
		locks:          map[string]*setLock{},
		nonces:         map[string]string{},
		gens:           map[string]uint64{},
	}
}

// LoopbackAddr — адрес, по которому пробы достают набор: сам bindIP, а для
// «все интерфейсы» — соответствующий loopback.
func LoopbackAddr(bindIP string) string {
	switch bindIP {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::", "[::]":
		return "::1"
	}
	return bindIP
}

// setLock — замок набора с учётом ссылок: запись карты снимается только когда
// последний держатель или ожидающий отпустил замок. Иначе Forget отбирал бы
// mutex у ждущих горутин и один id получал бы два разных замка одновременно.
type setLock struct {
	mu   sync.Mutex
	rt   *Runtime
	id   string
	refs int
}

func (l *setLock) Lock() { l.mu.Lock() }

// LockContext берёт замок, пока контекст не отменён или не истёк. При отказе
// ссылка на замок освобождается: вызывающий не должен звать Unlock.
func (l *setLock) LockContext(ctx context.Context) bool {
	if ctx == nil {
		l.mu.Lock()
		return true
	}
	for {
		if l.mu.TryLock() {
			return true
		}
		if ctx.Err() != nil {
			l.releaseRef()
			return false
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			l.releaseRef()
			return false
		case <-timer.C:
		}
	}
}

func (l *setLock) releaseRef() {
	l.rt.mu.Lock()
	l.refs--
	if l.refs == 0 && l.rt.locks[l.id] == l {
		delete(l.rt.locks, l.id)
	}
	l.rt.mu.Unlock()
}

func (l *setLock) Unlock() {
	l.mu.Unlock()
	l.releaseRef()
}

func (rt *Runtime) setLock(id string) *setLock {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	l := rt.locks[id]
	if l == nil {
		l = &setLock{rt: rt, id: id}
		rt.locks[id] = l
	}
	l.refs++
	return l
}

// SetLock — замок набора для вызовов, которые должны проверить реестр и
// запустить набор под одним замком: StartLocked не берёт его повторно.
func (rt *Runtime) SetLock(id string) *setLock { return rt.setLock(id) }

// procGen — поколение последнего процесса id (0, если набор не стартовал).
// Вызывается под замком набора: поколение меняется только стартом.
func (rt *Runtime) procGen(id string) uint64 {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.gens[id]
}

// Forget снимает всё, что Runtime держит по id, только если это состояние
// принадлежит поколению gen: запоздалое удаление старого набора не должно
// унести процесс и кольцо нового набора с тем же id. Замок набора живёт по
// ссылкам сам и здесь не удаляется.
func (rt *Runtime) Forget(id string, gen uint64) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.gens[id] != gen {
		return
	}
	delete(rt.procs, id)
	delete(rt.rings, id)
	delete(rt.nonces, id)
	delete(rt.gens, id)
}

// removeReloadFile убирает файл контракта reload при старте нового процесса.
// Отсутствие — норма; прочий отказ виден в журнале, но старт не валит.
func (rt *Runtime) removeReloadFile(path string) {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return
	}
	rt.log.Warn("файл reload не удалён", "path", safelog.Value(path), "err", safelog.Value(rt.scrubReloadSecrets(err.Error(), nil, nil)))
}

func (rt *Runtime) ring(id string) *ring {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	r := rt.rings[id]
	if r == nil {
		r = &ring{}
		rt.rings[id] = r
	}
	return r
}

// conflictErr — отказ по состоянию набора, а не по кривому запросу: порт
// занят, набор не поднялся, нет активного ключа, не разрешилась ${VAR}.
// fail отвечает на неё 409 и прежним текстом, чтобы панель читала причину.
type conflictErr struct{ msg string }

func (e *conflictErr) Error() string { return e.msg }

func conflictf(format string, args ...any) error {
	return &conflictErr{msg: fmt.Sprintf(format, args...)}
}

// Start поднимает набор, если он ещё не работает. Явный старт начинает бюджет
// перезапусков заново.
func (rt *Runtime) Start(ctx context.Context, set *registry.Set, servers []registry.Server) (RuntimeStatus, error) {
	l := rt.setLock(set.ID)
	if !l.LockContext(ctx) {
		return RuntimeStatus{}, ctx.Err()
	}
	defer l.Unlock()
	rt.mu.Lock()
	if cur := rt.procs[set.ID]; cur != nil {
		cur.restarts = 0
	}
	rt.mu.Unlock()
	return rt.startLocked(ctx, set, servers)
}

// StartLocked — Start без собственного замка: вызывающий уже держит SetLock(id)
// и под ним же перечитал набор из реестра.
// startBeforePublishHook — шов теста: вызывается под замком набора после
// сборки и записи конфигурации, но до запуска/публикации процесса.
var startBeforePublishHook func(id string)

func (rt *Runtime) StartLocked(ctx context.Context, set *registry.Set, servers []registry.Server) (RuntimeStatus, error) {
	rt.mu.Lock()
	if cur := rt.procs[set.ID]; cur != nil {
		cur.restarts = 0
	}
	rt.mu.Unlock()
	return rt.startLocked(ctx, set, servers)
}

func (rt *Runtime) startLocked(ctx context.Context, set *registry.Set, servers []registry.Server) (RuntimeStatus, error) {
	// Все поля процесса читаются одним захватом: wait и kill пишут их под тем
	// же замком, и чтение вне его — гонка.
	rt.mu.Lock()
	cur := rt.procs[set.ID]
	closed := rt.closed
	curExited, curStopping := false, false
	restarts := 0
	if cur != nil {
		curExited, curStopping = cur.exited, cur.stopping
		restarts = cur.restarts
	}
	rt.mu.Unlock()
	if closed {
		return RuntimeStatus{}, errManagerClosed
	}
	if cur != nil && !curExited && !curStopping {
		return rt.status(set), nil
	}
	if !registry.CanServe(set) {
		return RuntimeStatus{}, conflictf("у набора %s нет активного ключа — выдайте новый", set.ID)
	}
	// Неразрешённая ${VAR} не выпадает молча: с неполным окружением набор
	// упал бы позже, в своём логе, а причина — здесь и в статусе запуска.
	if missing := unresolvedEnvRefs(setServers(set, servers), rt.sec); len(missing) > 0 {
		msg := "переменная " + strings.Join(missing, ", ") + ": источник не найден (OpenBao, env.json, окружение)"
		if rt.sec != nil {
			if re := rt.sec.RemoteError(); re != "" {
				msg += " — " + rt.scrubSetError(set, servers, re)
			}
		}
		return RuntimeStatus{}, &conflictErr{msg: msg + "; набор " + set.ID + " не запущен"}
	}
	if err := portFree(listenHost(rt.bindIP), set.Port); err != nil {
		return RuntimeStatus{}, err
	}

	body, err := BuildSetConfig(set, setServers(set, servers), rt.bindIP, rt.allowedHosts, rt.publicURL)
	if err != nil {
		return RuntimeStatus{}, err
	}
	cfgPath, err := WriteSetConfigContext(ctx, rt.dataDir, set.ID, body)
	if err != nil {
		if !atomicfile.Committed(err) {
			return RuntimeStatus{}, fmt.Errorf("не удалось собрать конфигурацию набора %s: %w", set.ID, err)
		}
		rt.log.Warn("конфигурация набора записана без подтверждения durability", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
	}
	if hook := startBeforePublishHook; hook != nil {
		hook(set.ID)
	}

	logPath := LogPath(rt.dataDir, set.ID)
	migrateLog(rt.log, rt.dataDir, set.ID)
	logFile, err := openLog(logPath)
	if err != nil {
		return RuntimeStatus{}, fmt.Errorf("не удалось открыть лог набора %s: %w", set.ID, err)
	}
	ring := rt.ring(set.ID)
	size := int64(0)
	if info, err := logFile.Stat(); err == nil {
		size = info.Size()
	}
	writer := &logWriter{file: logFile, path: logPath, size: size, ring: ring, log: rt.log}

	// Ack прошлого процесса не должен сойти за ответ нового: у каждого
	// запуска поколение начинается с 1, а старый файл мог дожить до него.
	rt.removeReloadFile(ReloadStatusPath(rt.dataDir, set.ID))
	rt.removeReloadFile(ReloadRequestPath(rt.dataDir, set.ID))
	// Запоздалый ответ прежнего процесса не должен задавать поколение новому:
	// его метка забывается вместе с его файлами (тот же замок, что у Reload).
	rt.mu.Lock()
	delete(rt.nonces, set.ID)
	rt.mu.Unlock()

	// Хвосты серверов чистятся только на первом запуске: после ручного stop
	// строки остаются читаемыми, а автоперезапуск после падения дописывает
	// вывод в тот же файл под новой меткой — иначе трейс падения исчезал бы
	// через секунду после падения, то есть в самом частом случае.
	if restarts == 0 {
		if err := clearServerLogs(rt.dataDir, set.ID); err != nil {
			rt.log.Warn("хвосты серверов не удалены", "set", safelog.Value(set.ID), "err", safelog.Value(err.Error()))
		}
	}

	wdRead, wdWrite, err := newParentWatchdog()
	if err != nil {
		writer.Close()
		return RuntimeStatus{}, fmt.Errorf("не удалось создать сторож родителя для набора %s: %w", set.ID, err)
	}
	cmd := exec.CommandContext(context.Background(), rt.cliPath, "serve", "--config", cfgPath)
	cmd.SysProcAttr = platform.ChildAttr()
	// Свой каталог состояния у каждого набора: общий oauth.json затирается
	// снимком другого процесса.
	cmd.Env = rt.setEnv(set, setServers(set, servers))
	if wdRead != nil {
		cmd.ExtraFiles = []*os.File{wdRead}
		cmd.Env = append(cmd.Env, parentWatchdogEnv+"=3")
	}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		writer.Close()
		if wdRead != nil {
			_ = wdRead.Close()
		}
		if wdWrite != nil {
			_ = wdWrite.Close()
		}
		return RuntimeStatus{}, fmt.Errorf("не удалось запустить набор %s: %w", set.ID, err)
	}
	if wdRead != nil {
		_ = wdRead.Close()
	}
	// Windows: Job Object с KILL_ON_JOB_CLOSE — смерть панели закрывает хэндл
	// и гасит всё дерево набора. Unix Job — та же группа процессов.
	job, jerr := platform.Adopt(cmd.Process.Pid)
	if jerr != nil {
		job = nil
		rt.log.Warn("набор не включён в Job — дерево процессов не будет погашено при смерти панели", "set", safelog.Value(set.ID), "err", safelog.Value(jerr.Error()))
	}

	p := &process{
		cmd:       cmd,
		pid:       cmd.Process.Pid,
		port:      set.Port,
		startedAt: time.Now(),
		restarts:  restarts,
		done:      make(chan struct{}),
		watchdog:  wdWrite,
		job:       job,
		writer:    writer,
	}
	// Close мог прийти, пока мы запускали процесс: закрытый рантайм не
	// регистрирует новый, иначе он переживёт панель и удержит порт набора.
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		writer.Close()
		killTree(p)
		if p.job != nil {
			_ = p.job.Close()
		}
		if p.watchdog != nil {
			_ = p.watchdog.Close()
		}
		_ = cmd.Wait()
		return RuntimeStatus{}, errManagerClosed
	}
	rt.procSeq++
	p.gen = rt.procSeq
	rt.gens[set.ID] = p.gen
	rt.procs[set.ID] = p
	rt.mu.Unlock()

	go rt.wait(set.ID, set, servers, p)

	if !waitPort(ctx, rt.probeAddr, set.Port, readyBudget, p.done) {
		canceled := ctx.Err() != nil
		rt.mu.Lock()
		p.stopping = true
		if !canceled {
			p.err = fmt.Sprintf("порт %d не слушает — набор не поднялся", set.Port)
		}
		rt.mu.Unlock()
		killTree(p)
		<-p.done
		if canceled {
			// Клиент ушёл — ответа ему не нужно, а процесс, которого никто не
			// ждёт, остался бы сиротой и удержал порт набора.
			return RuntimeStatus{}, ctx.Err()
		}
		return RuntimeStatus{}, conflictf("набор %s не поднялся: порт %d не слушает", set.ID, set.Port)
	}
	// Порт слушает — но это мог быть чужой процесс, занявший его после
	// portFree: готовность набора подтверждает только свой слушатель.
	if !rt.confirmListener(p, set.Port) {
		canceled := ctx.Err() != nil
		rt.mu.Lock()
		p.stopping = true
		if !canceled {
			p.err = fmt.Sprintf("порт %d слушает не процесс набора — набор не поднялся", set.Port)
		}
		rt.mu.Unlock()
		killTree(p)
		<-p.done
		if canceled {
			return RuntimeStatus{}, ctx.Err()
		}
		return RuntimeStatus{}, conflictf("набор %s не поднялся: порт %d слушает не его процесс", set.ID, set.Port)
	}
	// Набор поднялся: следующий обрыв — новый переход и новое событие.
	rt.notify.clear(set.ID, "")
	// Одна строка в stdout: журнал панели читается под логином, а падения и
	// перезапуски набора должны быть видны в journald.
	rt.log.Info("набор " + safelog.Value(set.ID) + ": запущен")
	return rt.status(set), nil
}

// confirmListener проверяет, что слушатель на порту принадлежит нашему
// ребёнку: waitPort соединяется с портом, и чужой процесс, занявший его между
// проверкой и стартом, выглядел бы поднявшимся набором. В Linux принадлежность
// видна по inode сокета; вне Linux остаётся короткое окно — процесс, которому
// порт занят, обычно умирает сразу.
func (rt *Runtime) confirmListener(p *process, port int) bool {
	if owned, known := listenerOwned(p.pid, port); known {
		return owned
	}
	select {
	case <-p.done:
		return false
	case <-time.After(listenerGrace):
		return true
	}
}

func (rt *Runtime) wait(id string, set *registry.Set, servers []registry.Server, p *process) {
	err := p.cmd.Wait()
	// Закрывается текущий файл лога: после ротации первоначальный fd уже закрыт.
	if p.writer != nil {
		p.writer.Close()
	}
	if p.watchdog != nil {
		_ = p.watchdog.Close()
	}
	if p.job != nil {
		_ = p.job.Close()
	}

	code := -1
	if p.cmd.ProcessState != nil {
		code = p.cmd.ProcessState.ExitCode()
	}
	sig, signaled := platform.SignalOf(p.cmd.ProcessState)
	sigName := ""
	if signaled {
		sigName = signalName(sig)
	}
	reason := ""
	if signaled {
		reason = "убит сигналом " + sigName
	}
	rt.mu.Lock()
	p.exited = true
	p.exitCode = code
	stopping := p.stopping
	closed := rt.closed
	restarts := p.restarts // снимок: ручной Start может сбросить поле под замком
	rt.mu.Unlock()
	close(p.done)

	if stopping || closed {
		return
	}
	if code == 0 {
		// Штатный выход — не падение: рестарта нет.
		return
	}
	if err != nil {
		attrs := []any{"set", safelog.Value(id), "code", code, "err", safelog.Value(err.Error())}
		if signaled {
			attrs = append(attrs, "reason", reason)
		}
		rt.log.Warn("набор завершился", attrs...)
	}
	webhook := webhookOf(set)
	if restarts >= maxRestarts {
		rt.mu.Lock()
		p.err = fmt.Sprintf("набор падал %d раз, последний код %d", restarts+1, code)
		if signaled {
			p.err += ", " + reason
		}
		rt.mu.Unlock()
		// Исчерпанный бюджет — отдельное событие, а не второе к падению:
		// один переход даёт одно уведомление.
		if signaled {
			rt.notify.emitError(webhook, id, "", "set.restart_failed", code, reason)
		} else {
			rt.notify.emit(webhook, id, "", "set.restart_failed", code)
		}
		return
	}
	if signaled {
		rt.notify.emitError(webhook, id, "", "set.crashed", code, reason)
	} else {
		rt.notify.emit(webhook, id, "", "set.crashed", code)
	}
	delay := time.Second << restarts
	if delay > maxBackoff {
		delay = maxBackoff
	}
	summary := fmt.Sprintf("упал (код %d)", code)
	if signaled {
		summary = fmt.Sprintf("%s (код %d)", reason, code)
	}
	rt.mu.Lock()
	p.restarts++
	p.err = fmt.Sprintf("%s, перезапуск %d/%d через %s", summary, p.restarts, maxRestarts, humanDuration(delay))
	rt.mu.Unlock()

	go func() {
		time.Sleep(delay)
		l := rt.setLock(id)
		l.Lock()
		defer l.Unlock()
		rt.mu.Lock()
		same := rt.procs[id] == p && !p.stopping && !rt.closed
		rt.mu.Unlock()
		if !same {
			return
		}
		rs, fresh := set, servers
		if rt.reload != nil || rt.reloadContext != nil {
			reloadCtx, cancelReload := context.WithTimeout(context.Background(), operationTimeout())
			freshSet, freshServers, rerr := rt.reloadSnapshot(reloadCtx, id)
			cancelReload()
			if rerr != nil || freshSet == nil {
				return // набор удалили или реестр не ответил за отведённое время
			}
			rs, fresh = freshSet, freshServers
		}
		restartCtx, cancelRestart := context.WithTimeout(context.Background(), operationTimeout())
		_, err := rt.startLocked(restartCtx, rs, fresh)
		cancelRestart()
		if err != nil {
			scrubbed := rt.scrubSetError(rs, fresh, err.Error())
			rt.mu.Lock()
			p.err = "перезапуск не удался: " + scrubbed
			rt.mu.Unlock()
			rt.log.Warn("перезапуск набора не удался", "set", safelog.Value(id), "err", safelog.Value(scrubbed))
			// Набор остался лежать: и статус, и вебхук называют причину отказа.
			restartErr := scrubbed
			if signaled {
				restartErr = reason + "; " + scrubbed
			}
			rt.notify.emitError(webhookOf(rs), id, "", "set.restart_failed", code, restartErr)
		}
	}()
}

// Stop гасит набор: SIGTERM группе, через 5 с SIGKILL.
func (rt *Runtime) Stop(set *registry.Set) RuntimeStatus {
	l := rt.setLock(set.ID)
	l.Lock()
	defer l.Unlock()
	return rt.StopLocked(set)
}

// StopLocked — Stop без собственного замка: вызывающий уже держит SetLock(id)
// и пишет lastState под тем же замком, чтобы запоздалый STOP не затёр running.
func (rt *Runtime) StopLocked(set *registry.Set) RuntimeStatus {
	if p := rt.proc(set.ID); p != nil {
		rt.stopProc(set.ID, p)
	}
	return rt.status(set)
}

// stopProc гасит процесс набора и пишет одну строку «остановлен» — общий путь
// Stop и Restart. Уже упавший процесс строки не даёт: остановки не было.
func (rt *Runtime) stopProc(id string, p *process) {
	rt.mu.Lock()
	live := !p.exited && !p.stopping
	rt.mu.Unlock()
	rt.kill(p, stopGrace)
	rt.mu.Lock()
	delete(rt.procs, id)
	rt.mu.Unlock()
	if live {
		rt.log.Info("набор " + safelog.Value(id) + ": остановлен")
	}
}

// RestartLocked — Restart без собственного замка: вызывающий уже держит
// SetLock(id) и под ним же перечитал набор из реестра.
func (rt *Runtime) RestartLocked(ctx context.Context, set *registry.Set, servers []registry.Server) (RuntimeStatus, error) {
	if p := rt.proc(set.ID); p != nil {
		rt.stopProc(set.ID, p)
	}
	return rt.startLocked(ctx, set, servers)
}

// ReloadOutcome — ответ процесса набора на SIGHUP, файл reload.status рядом с
// servers.json: что применено без перезапуска и что без него не применить.
type ReloadOutcome struct {
	// Nonce — метка попытки: процесс копирует её из reload.request, и ответ
	// прошлой попытки не сойдёт за ответ этой.
	Nonce         string   `json:"nonce,omitempty"`
	Generation    int      `json:"generation"`
	At            string   `json:"at,omitempty"`
	Applied       []string `json:"applied"`
	RestartNeeded []string `json:"restartNeeded"`
	Error         string   `json:"error,omitempty"`
	// DurabilityError — конфигурация или reload.request записаны на диск, но
	// fsync каталога не подтверждён: сценарий продолжен, причина видна снаружи.
	DurabilityError string `json:"durabilityError,omitempty"`
}

// ReloadStatusPath — <dataDir>/sets/<id>/reload.status.
func ReloadStatusPath(dataDir, id string) string {
	dir, err := safepath.Join(dataDir, "sets", id)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "reload.status")
}

// RuntimeStatusName — имя файла, куда процесс набора пишет свой отчёт о
// прогреве, плотном слое и простое серверов.
const RuntimeStatusName = "runtime.status"

// RuntimeStatusPath — <dataDir>/sets/<id>/runtime.status.
func RuntimeStatusPath(dataDir, id string) string {
	dir, err := safepath.Join(dataDir, "sets", id)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, RuntimeStatusName)
}

// ReloadRequestPath — <dataDir>/sets/<id>/reload.request: nonce текущей попытки.
func ReloadRequestPath(dataDir, id string) string {
	dir, err := safepath.Join(dataDir, "sets", id)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "reload.request")
}

// newReloadNonce — 8 случайных байт в hex.
func newReloadNonce() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// writeReloadRequest кладёт nonce попытки рядом с конфигом до сигнала: процесс
// копирует его в reload.status, и старый ack не сойдёт за новый.
func writeReloadRequest(path, nonce string) error {
	if path == "" {
		return errors.New("пустой путь reload.request")
	}
	body, err := json.Marshal(struct {
		Nonce string `json:"nonce"`
	}{nonce})
	if err != nil {
		return err
	}
	if err := writeAtomic(path, append(body, '\n')); err != nil {
		if atomicfile.Committed(err) {
			return fmt.Errorf("reload.request записан, но durability не подтверждена: %w", err)
		}
		return err
	}
	return nil
}

// readReloadStatusErr отличает отсутствие файла от ошибки чтения/разбора.
func readReloadStatusErr(path string) (ReloadOutcome, error) {
	var out ReloadOutcome
	body, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, fmt.Errorf("разбор %s: %w", filepath.Base(path), err)
	}
	return out, nil
}

// errManagerClosed и errSetNotRunning — состояния, в которых Reload применять
// нечего; API отвечает на них 200 {"reloaded":false}, а не 500.
var (
	errManagerClosed = errors.New("менеджер остановлен — перезапустите mcprig")
	errSetNotRunning = errors.New("набор не запущен")
)

// notRunningError носит id набора в тексте, оставаясь errors.Is(errSetNotRunning).
type notRunningError struct{ id string }

func (e notRunningError) Error() string {
	return fmt.Sprintf("набор %s не запущен — нажмите «Запустить»", e.id)
}

func (notRunningError) Unwrap() error { return errSetNotRunning }

// localEnvSecrets — значения env.json для маскировки: свободный текст ошибки
// может процитировать сохранённую переменную без привязки к серверу набора.
func (rt *Runtime) localEnvSecrets() []string {
	if rt.sec == nil || rt.sec.local == nil {
		return nil
	}
	rt.sec.local.mu.Lock()
	defer rt.sec.local.mu.Unlock()
	out := make([]string, 0, len(rt.sec.local.values))
	for _, v := range rt.sec.local.values {
		out = appendScrubValue(out, v)
	}
	return out
}

// reloadSecretsInventory — маска для текста reload без OpenBao: токены набора,
// env/headers серверов с раскрытыми локально/${VAR} из кэша и все значения
// env.json. complete=false означает, что в снимке есть ${VAR} без локального
// значения, поэтому любой сырой текст диагностики должен быть скрыт.
func (rt *Runtime) reloadSecretsInventory(set *registry.Set, servers []registry.Server) ([]string, bool) {
	secrets := rt.localEnvSecrets()
	complete := true
	if set != nil {
		for _, token := range []string{set.Token, set.ServiceToken} {
			secrets = appendScrubValue(secrets, token)
		}
		for _, k := range set.Keys {
			secrets = appendScrubValue(secrets, k.Token)
		}
		for _, srv := range setServers(set, servers) {
			expanded, ok := expandServerCached(srv, rt.sec)
			if !ok {
				complete = false
			}
			secrets = append(secrets, expanded.Secrets()...)
		}
	}
	for _, srv := range servers {
		if srv != nil {
			secrets = append(secrets, srv.Secrets()...)
		}
	}
	return secrets, complete
}

// scrubReloadSecrets маскирует секреты, не трогая путь: журнал хранит
// полный путь для разбора на хосте. При неполном инвентаре возвращает
// контролируемую причину без сырого текста.
func (rt *Runtime) scrubReloadSecrets(text string, set *registry.Set, servers []registry.Server) string {
	if text == "" {
		return ""
	}
	secrets, complete := rt.reloadSecretsInventory(set, servers)
	if !complete {
		return reloadHiddenDetails
	}
	return config.ScrubSecrets(text, secrets)
}

// scrubReloadClient убирает абсолютный каталог данных и известные секреты
// набора из клиентского текста ошибки; полный путь остаётся в журнале.
func (rt *Runtime) scrubReloadClient(text string, set *registry.Set, servers []registry.Server) string {
	if text == "" {
		return ""
	}
	secrets, complete := rt.reloadSecretsInventory(set, servers)
	if !complete {
		return reloadHiddenDetails
	}
	if rt.dataDir != "" {
		dir := filepath.Clean(rt.dataDir)
		text = strings.ReplaceAll(text, dir+string(os.PathSeparator), "")
		text = strings.ReplaceAll(text, dir, ".")
	}
	return config.ScrubSecrets(text, secrets)
}

// reloadUnsupportedReason — шов для теста Windows-ветки на любой ОС; в бою —
// reloadSignalUnsupported по GOOS.
var reloadUnsupportedReason = reloadSignalUnsupported

// reloadPhaseHook — шов теста: вызывается на этапах Reload после проверок
// контекста, чтобы детерминированно проверить отмену до записи, после коммита
// servers.json и после SIGHUP.
var reloadPhaseHook func(phase, id string)

// reloadFinishDeadlineHook — шов теста: задаёт дедлайн ожидания ack после
// SIGHUP; nil в проде — общий opDeadline операции.
var reloadFinishDeadlineHook func(id string, opDeadline time.Time) time.Time

// reloadWriteKey — ключ контекста для сигнала «запись servers.json началась»:
// skillReloadResult по нему отличает отмену до коммита от отмены во время
// записи/после неё и не теряет committed-исход.
type reloadWriteKey struct{}

const (
	reloadPhaseBeforeWrite = "before-write"
	reloadPhaseAfterCommit = "after-commit"
	reloadPhaseAfterSignal = "after-signal"
)

// reloadOpDeadlineKey несёт единый дедлайн операции reload, начатый во
// входной точке (HTTP-обработчик ждёт замок набора до вызова Reload).
type reloadOpDeadlineKey struct{}

// withReloadOpDeadline задаёт общий дедлайн reloadBudget для всех ожиданий
// операции: замка набора, записи/pruneLock, reload.request и ack.
func withReloadOpDeadline(ctx context.Context, deadline time.Time) context.Context {
	return context.WithValue(ctx, reloadOpDeadlineKey{}, deadline)
}

// reloadOpDeadline возвращает дедлайн операции: переданный вызывающим или
// отсчитанный от входа в Reload.
func reloadOpDeadline(ctx context.Context) time.Time {
	if deadline, ok := ctx.Value(reloadOpDeadlineKey{}).(time.Time); ok && !deadline.IsZero() {
		return deadline
	}
	return time.Now().Add(reloadBudget)
}

// Reload применяет правку без перезапуска: пишет servers.json, шлёт процессу
// набора SIGHUP и ждёт его ответа в reload.status с новым поколением.
// Умерший процесс не поднимает здесь заново — это делает wait, как при падении.
func (rt *Runtime) Reload(ctx context.Context, set *registry.Set, servers []registry.Server) (ReloadOutcome, error) {
	// Один дедлайн reloadBudget на всю операцию: ожидание замка набора,
	// запись/pruneLock, reload.request и ack. Отмена запроса до записи
	// отбивает вызов; после коммита исход остаётся committed.
	opDeadline := reloadOpDeadline(ctx)
	lockCtx, cancelLock := context.WithDeadline(ctx, opDeadline)
	l := rt.setLock(set.ID)
	locked := l.LockContext(lockCtx)
	lockErr := lockCtx.Err()
	cancelLock()
	if !locked {
		if err := ctx.Err(); err != nil {
			return ReloadOutcome{}, err
		}
		return ReloadOutcome{}, lockErr
	}
	defer l.Unlock()
	if err := ctx.Err(); err != nil {
		return ReloadOutcome{}, err
	}

	// Снимок handler-а мог устареть: чужой коммит реестра вклинился между
	// store и замком. Перечитываем набор под замком (как startSet), иначе
	// отозванный ключ вернётся в servers.json последней записью. Набор,
	// удалённый или пересозданный с тем же id, — уже другой экземпляр.
	if rt.reload != nil || rt.reloadContext != nil {
		readCtx, cancelRead := context.WithDeadline(ctx, opDeadline)
		fresh, freshServers, rerr := rt.reloadSnapshot(readCtx, set.ID)
		cancelRead()
		if rerr != nil {
			if err := ctx.Err(); err != nil {
				return ReloadOutcome{}, err
			}
			return ReloadOutcome{}, rerr
		}
		if fresh == nil || fresh.Instance != set.Instance {
			return ReloadOutcome{}, notFound("набор " + set.ID + " не найден")
		}
		set, servers = fresh, freshServers
	}

	rt.mu.Lock()
	p := rt.procs[set.ID]
	alive := p != nil && !p.exited && !p.stopping
	closed := rt.closed
	rt.mu.Unlock()
	if closed {
		return ReloadOutcome{}, errManagerClosed
	}
	if !alive {
		return ReloadOutcome{}, notRunningError{set.ID}
	}

	body, err := BuildSetConfig(set, setServers(set, servers), rt.bindIP, rt.allowedHosts, rt.publicURL)
	if err != nil {
		return ReloadOutcome{}, err
	}
	// Последняя проверка перед коммитом: отмена запроса до записи ещё
	// отбивает вызов чисто.
	if err := ctx.Err(); err != nil {
		return ReloadOutcome{}, err
	}
	if hook := reloadPhaseHook; hook != nil {
		hook(reloadPhaseBeforeWrite, set.ID)
	}
	if err := ctx.Err(); err != nil {
		return ReloadOutcome{}, err
	}
	if mark, ok := ctx.Value(reloadWriteKey{}).(func()); ok && mark != nil {
		mark()
	}

	durabilityErr := ""
	addDurability := func(err error) {
		clean := rt.scrubReloadClient(err.Error(), set, servers)
		if durabilityErr != "" {
			durabilityErr += "; "
		}
		durabilityErr += clean
	}
	// Запись и pruneLock ограничены остатком того же дедлайна. Если бюджет
	// истёк до записи, WriteSetConfigContext ничего не пишет; после rename
	// ошибка считается committed.
	writeCtx, cancelWrite := context.WithDeadline(ctx, opDeadline)
	_, werr := WriteSetConfigContext(writeCtx, rt.dataDir, set.ID, body)
	cancelWrite()
	if werr != nil {
		if !atomicfile.Committed(werr) {
			if errors.Is(werr, context.Canceled) || errors.Is(werr, context.DeadlineExceeded) {
				return ReloadOutcome{}, werr
			}
			return ReloadOutcome{}, fmt.Errorf("не удалось записать конфигурацию набора %s: %w", set.ID, werr)
		}
		addDurability(werr)
		rt.log.Warn("конфигурация набора записана без подтверждения durability", "set", safelog.Value(set.ID), "err", safelog.Value(rt.scrubReloadSecrets(werr.Error(), set, servers)))
	}

	// С этого момента servers.json уже заменён: отмена запроса не откатывает
	// коммит и не возвращает голый context.Canceled.
	if hook := reloadPhaseHook; hook != nil {
		hook(reloadPhaseAfterCommit, set.ID)
	}
	failCommittedStatic := func(reason string) (ReloadOutcome, error) {
		out := ReloadOutcome{
			RestartNeeded:   []string{"process"},
			Error:           "конфигурация набора записана, но перезагрузка не применена: " + reason,
			DurabilityError: durabilityErr,
		}
		rt.logReload(set.ID, out)
		return out, nil
	}
	failCommitted := func(reason string) (ReloadOutcome, error) {
		out := ReloadOutcome{
			RestartNeeded:   []string{"process"},
			Error:           "конфигурация набора записана, но перезагрузка не применена: " + rt.scrubReloadClient(reason, set, servers),
			DurabilityError: durabilityErr,
		}
		rt.logReload(set.ID, out)
		return out, nil
	}
	abortFinish := func() string {
		if ctx.Err() != nil {
			return "запрос отменён"
		}
		return ""
	}
	budgetLeft := func() bool { return time.Now().Before(opDeadline) }
	if reason := abortFinish(); reason != "" {
		return failCommittedStatic(reason)
	}
	if !budgetLeft() {
		return failCommittedStatic("бюджет перезагрузки исчерпан")
	}

	// Windows: SIGHUP процессу не доставить. Конфигурация уже записана для
	// следующего старта, но живому процессу она не применена — отвечаем
	// честным restart-needed, а не ждём подтверждения, которого не будет.
	if msg := reloadUnsupportedReason(); msg != "" {
		return failCommittedStatic(msg)
	}

	statusPath := ReloadStatusPath(rt.dataDir, set.ID)
	nonce, err := newReloadNonce()
	if err != nil {
		return failCommitted("не удалось собрать метку перезагрузки: " + err.Error())
	}
	// Поколение сверяем только с нашей прошлой попыткой: запоздалый ответ
	// прежнего процесса несёт чужую метку и о поколениях этого ничего не
	// говорит — иначе его большой номер навсегда отбивал бы новые.
	rt.mu.Lock()
	prevNonce := rt.nonces[set.ID]
	rt.nonces[set.ID] = nonce
	rt.mu.Unlock()
	prev := 0
	if st, err := readReloadStatusErr(statusPath); prevNonce != "" && st.Nonce == prevNonce {
		prev = st.Generation
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		rt.log.Warn("прежний reload.status не прочитан", "set", safelog.Value(set.ID), "err", safelog.Value(rt.scrubReloadSecrets(err.Error(), set, servers)))
	}
	if reason := abortFinish(); reason != "" {
		return failCommittedStatic(reason)
	}
	if !budgetLeft() {
		return failCommittedStatic("бюджет перезагрузки исчерпан")
	}
	if err := writeReloadRequest(ReloadRequestPath(rt.dataDir, set.ID), nonce); err != nil {
		if !atomicfile.Committed(err) {
			return failCommitted("не удалось записать запрос перезагрузки: " + err.Error())
		}
		addDurability(err)
		rt.log.Warn("запрос перезагрузки записан без подтверждения durability", "set", safelog.Value(set.ID), "err", safelog.Value(rt.scrubReloadSecrets(err.Error(), set, servers)))
	}
	if reason := abortFinish(); reason != "" {
		return failCommittedStatic(reason)
	}
	if !budgetLeft() {
		return failCommittedStatic("бюджет перезагрузки исчерпан до отправки SIGHUP")
	}
	// Сигнал только лидеру: stdio-дети набора наследуют группу и SIGHUP не
	// переживают, а правка одного сервера не должна рвать соседей. Группу
	// сигналят Stop и Restart — им нужен весь набор.
	if err := killPid(p.pid, syscall.SIGHUP); err != nil {
		return failCommitted("не удалось послать SIGHUP: " + err.Error())
	}
	if hook := reloadPhaseHook; hook != nil {
		hook(reloadPhaseAfterSignal, set.ID)
	}
	// Ожидание ack завершает собственный контекст с дедлайном операции: отмена
	// запроса не откатывает коммит, а дедлайн не даёт ждать подтверждения
	// дольше, чем осталось от операции.
	finishDeadline := opDeadline
	if hook := reloadFinishDeadlineHook; hook != nil {
		finishDeadline = hook(set.ID, opDeadline)
	}
	finishCtx, cancelFinish := context.WithDeadline(context.WithoutCancel(ctx), finishDeadline)
	defer cancelFinish()

	lastAckErr := ""
	// Ответ без метки (CLI не смог прочитать reload.request) не сходится за
	// ack этой попытки, но его причина должна дойти до оператора.
	nonceReason := ""
	timeoutOutcome := func() (ReloadOutcome, error) {
		msg := "применение перезагрузки не подтверждено: набор не подтвердил перезагрузку за " + humanDuration(reloadBudget)
		hasDiag := false
		if lastAckErr != "" {
			msg += ": " + lastAckErr
			hasDiag = true
		}
		if nonceReason != "" {
			msg += "; ответ без метки: " + nonceReason
			hasDiag = true
		}
		errText := msg
		if hasDiag {
			secrets, complete := rt.reloadSecretsInventory(set, servers)
			if !complete {
				errText = "применение перезагрузки не подтверждено: " + reloadHiddenDetails
			} else {
				errText = msg
				if rt.dataDir != "" {
					dir := filepath.Clean(rt.dataDir)
					errText = strings.ReplaceAll(errText, dir+string(os.PathSeparator), "")
					errText = strings.ReplaceAll(errText, dir, ".")
				}
				errText = config.ScrubSecrets(errText, secrets)
			}
		}
		out := ReloadOutcome{Error: errText, DurabilityError: durabilityErr}
		rt.logReload(set.ID, out)
		return out, nil
	}
	for {
		out, readErr := readReloadStatusErr(statusPath)
		if readErr == nil && out.Nonce == nonce && out.Generation > prev {
			out.DurabilityError = durabilityErr
			rawErr := out.Error
			out.Error = rt.scrubReloadClient(rawErr, set, servers)
			logged := out
			logged.Error = rt.scrubReloadSecrets(rawErr, set, servers)
			rt.logReload(set.ID, logged)
			return out, nil
		}
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			msg := "не удалось прочитать reload.status: " + rt.scrubReloadClient(readErr.Error(), set, servers)
			if msg != lastAckErr {
				lastAckErr = msg
				rt.log.Warn("reload.status не прочитан", "set", safelog.Value(set.ID), "err", safelog.Value(rt.scrubReloadSecrets(readErr.Error(), set, servers)))
			}
		} else {
			lastAckErr = ""
		}
		if readErr == nil && out.Nonce == "" && out.Error != "" {
			clean := rt.scrubReloadClient(out.Error, set, servers)
			if nonceReason != clean {
				nonceReason = clean
				rt.log.Warn("reload.status без метки сообщает об ошибке", "set", safelog.Value(set.ID), "err", safelog.Value(rt.scrubReloadSecrets(out.Error, set, servers)))
			}
		}
		select {
		case <-p.done:
			out := ReloadOutcome{
				RestartNeeded:   []string{"process"},
				Error:           "процесс набора завершился во время перезагрузки",
				DurabilityError: durabilityErr,
			}
			rt.logReload(set.ID, out)
			return out, nil
		case <-finishCtx.Done():
			return timeoutOutcome()
		case <-time.After(reloadPoll):
		}
	}
}

// logReload — одна строка в лог набора на попытку, без ключей и env.
// scrubSetError маскирует раскрытые значения env/headers набора в тексте ошибки
// до записи в статус и отправки во внешний вебхук.
func (rt *Runtime) scrubSetError(set *registry.Set, servers []registry.Server, text string) string {
	var secrets []string
	if rt.sec != nil && rt.sec.local != nil {
		rt.sec.local.mu.Lock()
		for _, v := range rt.sec.local.values {
			secrets = append(secrets, v)
		}
		rt.sec.local.mu.Unlock()
	}
	for _, srv := range setServers(set, servers) {
		secrets = append(secrets, expandServer(srv, rt.sec).Secrets()...)
	}
	return config.ScrubSecrets(text, secrets)
}

func (rt *Runtime) logReload(id string, out ReloadOutcome) {
	if out.Error != "" {
		msg := config.ScrubSecrets(out.Error, rt.localEnvSecrets())
		rt.log.Warn("reload: набор " + safelog.Value(id) + " отклонён: " + safelog.Value(msg))
		return
	}
	skipped := "ничего"
	if len(out.RestartNeeded) > 0 {
		skipped = strings.Join(out.RestartNeeded, ", ")
	}
	rt.log.Info(fmt.Sprintf("reload: набор %s применён, generation %d, пропущено: %s", safelog.Value(id), out.Generation, safelog.Value(skipped)))
}

func (rt *Runtime) proc(id string) *process {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.procs[id]
}

func (rt *Runtime) kill(p *process, grace time.Duration) {
	rt.killCtx(context.Background(), p, grace)
}

// killCtx гасит набор в пределах общего дедлайна ctx: мягкая остановка
// ограничена min(grace, остаток), затем SIGKILL и подтверждение не дольше
// остатка. На Windows мягкой фазы нет: Job.Terminate гасит дерево сразу.
func (rt *Runtime) killCtx(ctx context.Context, p *process, grace time.Duration) {
	rt.killCtxCaps(ctx, p, grace, killConfirmGrace)
}

// killCtxCaps — killCtx с фазовыми потолками graceCap/confirmCap: в общем
// бюджете подтверждение SIGKILL резервируется заранее, чтобы мягкая фаза не
// съела всё время и Close вернулся только после смерти процесса.
func (rt *Runtime) killCtxCaps(ctx context.Context, p *process, graceCap, confirmCap time.Duration) {
	rt.mu.Lock()
	p.stopping = true
	rt.mu.Unlock()
	select {
	case <-p.done:
		return
	default:
	}
	graceWait := remaining(ctx, graceCap)
	if left, ok := remainingDeadline(ctx); ok {
		confirmSlot := confirmCap
		if confirmSlot > left {
			confirmSlot = left
		}
		if left > 0 && confirmSlot > left/2 {
			confirmSlot = left / 2
		}
		if maxGrace := left - confirmSlot; graceWait > maxGrace {
			graceWait = maxGrace
			if graceWait < 0 {
				graceWait = 0
			}
		}
	}
	stopTree(p)
	if waitProc(ctx, p.done, graceWait) {
		return
	}
	killTree(p)
	if !waitProc(ctx, p.done, remaining(ctx, confirmCap)) {
		rt.log.Warn("набор не подтвердил завершение после SIGKILL", "pid", p.pid)
	}
}

// remainingDeadline сообщает остаток дедлайна ctx и есть ли он вообще.
func remainingDeadline(ctx context.Context) (time.Duration, bool) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, false
	}
	left := time.Until(deadline)
	if left < 0 {
		left = 0
	}
	return left, true
}

// scalePhase укорачивает фазовый потолок пропорционально общему бюджету:
// тестовый бюджет меньше штатного делит время между health, browse, lock,
// kill grace и подтверждением, не оставляя последним фазам нуля.
func scalePhase(cap, budget time.Duration, denom int64) time.Duration {
	if budget <= 0 || denom <= 0 {
		return cap
	}
	scaled := budget / time.Duration(denom)
	if scaled < cap {
		return scaled
	}
	return cap
}

// remaining ограничивает фазу остановки остатком общего бюджета ctx.
func remaining(ctx context.Context, max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline)
		if left <= 0 {
			return 0
		}
		if left < max {
			return left
		}
	}
	return max
}

// waitProc ждёт done не дольше d и не дальше дедлайна ctx.
func waitProc(ctx context.Context, done <-chan struct{}, d time.Duration) bool {
	select {
	case <-done:
		return true
	default:
	}
	if d <= 0 {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}

func (rt *Runtime) status(set *registry.Set) RuntimeStatus {
	rt.mu.Lock()
	p := rt.procs[set.ID]
	r := rt.rings[set.ID]
	rt.mu.Unlock()
	out := RuntimeStatus{ID: set.ID, Port: set.Port}
	if r != nil {
		out.Error = r.lastError()
	}
	if p == nil {
		return out
	}
	rt.mu.Lock()
	out.Running = !p.exited && !p.stopping
	out.PID = p.pid
	out.StartedAt = p.startedAt.UTC().Format(time.RFC3339)
	out.Port = p.port
	out.Restarts = p.restarts
	if p.err != "" {
		out.Error = p.err
	}
	if p.exited {
		code := p.exitCode
		out.ExitCode = &code
	}
	rt.mu.Unlock()
	// Отчёт процесса читается только у живого набора: файл прошлого запуска
	// показывал бы вчерашние цифры как сегодняшние.
	if out.Running {
		if st, ok := readRuntimeStatus(RuntimeStatusPath(rt.dataDir, set.ID)); ok {
			out.Prewarm, out.Search, out.Servers = st.Prewarm, st.Search, st.Servers
		}
	}
	return out
}

// readRuntimeStatus читает отчёт процесса набора. Нет файла или он битый — не
// ошибка: набор ещё не дошёл до первой записи либо работает без каталога данных.
func readRuntimeStatus(path string) (RuntimeStatus, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return RuntimeStatus{}, false
	}
	var out RuntimeStatus
	if err := json.Unmarshal(body, &out); err != nil {
		return RuntimeStatus{}, false
	}
	return out, true
}

// Logs — хвост файла лога набора; в памяти копии нет.
// Ошибка чтения возвращается наверх: без неё «файл не читается» и «набор
// молчит» выглядят одинаково.
func (rt *Runtime) Logs(id string, lines int) ([]string, error) {
	if lines <= 0 {
		lines = 200
	}
	out, err := tailFile(LogPath(rt.dataDir, id), lines)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return []string{}, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// tailFile — последние lines строк файла. Логи ротируются на 5 МиБ, а панель
// опрашивает хвост раз в 10 с: читаем последние байты через Seek, а предел
// растёт, только если строк не хватило.
func tailFile(path string, lines int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		// На Windows os.Open каталога успешен и даёт размер 0; без этой
		// проверки нечитаемый лог выглядел бы пустым.
		return nil, &os.PathError{Op: "read", Path: path, Err: errors.New("is a directory")}
	}
	size := info.Size()
	if size == 0 {
		return []string{}, nil
	}
	for read := int64(64 << 10); ; read *= 2 {
		if read > size {
			read = size
		}
		off := size - read
		buf := make([]byte, read)
		n, err := f.ReadAt(buf, off)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		// Файл усекли между Stat и чтением: незаполненный хвост буфера — нули,
		// а не текст, поэтому берём только прочитанное.
		if int64(n) < read {
			buf = buf[:n]
		}
		text := string(buf)
		if off > 0 {
			// Первая строка обрезана посередине: отбрасываем её.
			i := strings.IndexByte(text, '\n')
			if i < 0 {
				if read == size {
					break
				}
				continue
			}
			text = text[i+1:]
		}
		text = strings.TrimRight(text, "\n")
		var all []string
		if text != "" {
			all = strings.Split(text, "\n")
		}
		if len(all) >= lines || off == 0 {
			if len(all) > lines {
				all = all[len(all)-lines:]
			}
			if all == nil {
				all = []string{}
			}
			return all, nil
		}
	}
	return []string{}, nil
}

// ServerLogs — хвост вывода процесса сервера плюс строки лога набора, где имя
// сервера встречается отдельным словом. Вывод ребёнка пишет процесс набора в
// serverlogs/<имя>.log (stdout у stdio-сервера занят протоколом), а в лог
// набора он не попадает вовсе — без файла у сервера был пустой лог.
// Второе значение — причина, по которой хвост не прочитан; отсутствие файла
// причиной не считается: сервер мог просто ничего не писать.
func (rt *Runtime) ServerLogs(id, server string, lines int) ([]string, error) {
	if lines <= 0 {
		lines = 200
	}
	out := make([]string, 0, 64)
	logs, err := rt.Logs(id, 5000)
	var failure error
	if err != nil {
		rt.log.Warn("хвост лога набора не прочитан", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		failure = fmt.Errorf("лог набора: %w", err)
		logs = nil
	}
	for _, line := range logs {
		if mentions(line, server) {
			out = append(out, line)
		}
	}
	if safepath.Name(server) {
		tail, err := tailFile(ServerLogPath(rt.dataDir, id, server), lines)
		if err != nil {
			// «сервер ничего не писал» и «файл не читается» не должны выглядеть
			// одинаково: второе — повод смотреть диск, а не сервер
			if !errors.Is(err, os.ErrNotExist) {
				failure = errors.Join(failure, fmt.Errorf("лог сервера: %w", err))
				rt.log.Warn("хвост лога сервера не прочитан",
					"set", safelog.Value(id), "server", safelog.Value(server), "err", safelog.Value(err.Error()))
			}
		} else {
			out = append(out, tail...)
		}
	}
	if len(out) > lines {
		out = out[len(out)-lines:]
	}
	return out, failure
}

// Close — CloseUntil с бюджетом по умолчанию: отдельный вызов вне Manager.
func (rt *Runtime) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), rt.effectiveShutdownBudget())
	defer cancel()
	rt.CloseUntil(ctx)
}

// CloseUntil гасит все наборы параллельно в общем дедлайне ctx: фазы
// (блокировка, kill grace, подтверждение SIGKILL, догрузка вебхуков) делят
// остаток одного бюджета, а не складываются отдельными таймаутами.
// Последовательное ожидание давало readyBudget+stopGrace на каждый, и десяток
// наборов держал панель до минуты. Блокировку набора ждёт, а не пропускает:
// иначе стартующий набор остался бы сиротой.
func (rt *Runtime) CloseUntil(ctx context.Context) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rt.effectiveShutdownBudget())
		defer cancel()
	}
	rt.mu.Lock()
	rt.closed = true
	ids := make([]string, 0, len(rt.procs))
	for id := range rt.procs {
		ids = append(ids, id)
	}
	rt.mu.Unlock()
	sort.Strings(ids)
	budget := rt.effectiveShutdownBudget()
	lockCap := scalePhase(closeLockBudget, budget, 3)
	graceCap := scalePhase(closeGrace, budget, 4)
	confirmCap := scalePhase(killConfirmGrace, budget, 6)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			rt.closeSet(ctx, id, lockCap, graceCap, confirmCap)
		}(id)
	}
	wg.Wait()
	// События в полёте дописываются в остатке бюджета: вебхук — единственный
	// след падения, но зависший получатель не должен держать выход за
	// systemd TimeoutStopSec.
	rt.notify.drain(ctx)
}

func (rt *Runtime) effectiveShutdownBudget() time.Duration {
	if rt.shutdownBudget > 0 {
		return rt.shutdownBudget
	}
	return DefaultShutdownBudget
}

// closeSet гасит один набор: блокировка ждётся не дольше lockCap и не дальше
// общего дедлайна за вычетом резерва на kill (grace+подтверждение), чтобы
// зависший лок не оставил процесс живым после Close.
func (rt *Runtime) closeSet(ctx context.Context, id string, lockCap, graceCap, confirmCap time.Duration) {
	l := rt.setLock(id)
	acquired := make(chan struct{})
	go func() {
		l.Lock()
		close(acquired)
	}()
	lockWaitCap := lockCap
	killReserve := graceCap + confirmCap
	if left, ok := remainingDeadline(ctx); ok {
		if maxLock := left - killReserve; lockWaitCap > maxLock {
			lockWaitCap = maxLock
		}
		if lockWaitCap < 0 {
			lockWaitCap = 0
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, lockWaitCap)
	defer cancel()
	timedOut := false
	select {
	case <-acquired:
	case <-waitCtx.Done():
		timedOut = true
		rt.log.Warn("набор не отдал блокировку при остановке — гашу по известному pid", "set", safelog.Value(id))
	}
	if p := rt.proc(id); p != nil {
		rt.killCtxCaps(ctx, p, graceCap, confirmCap)
		if p.job != nil {
			_ = p.job.Close()
		}
		rt.mu.Lock()
		delete(rt.procs, id)
		rt.mu.Unlock()
	}
	if timedOut {
		// Старт ещё держит лок: отпустим его из горутины, когда закончит.
		go func() {
			<-acquired
			l.Unlock()
		}()
		return
	}
	l.Unlock()
}

// childEnv — whitelist плюс только те ${VAR}, на которые ссылается набор.
// refs выбирает набор ссылок: набору нужны все (их же отдаёт envAllow),
// probe и browse — только значения env/headers, как раскрывает набор.
// Тот же хелпер отдаёт окружение probe и browse: у них в env не должно быть
// секретов менеджера.
func childEnv(servers []registry.Server, sec *Secrets, refs func([]registry.Server) []string) []string {
	values := map[string]string{}
	for _, kv := range downstream.BaseEnv() {
		name, value, _ := strings.Cut(kv, "=")
		values[name] = value
	}
	// envAllow сервера — единственный способ получить переменную владельца.
	for _, srv := range servers {
		for _, kv := range downstream.EnvFor(srv) {
			name, value, ok := strings.Cut(kv, "=")
			if ok {
				values[name] = value
			}
		}
	}
	if sec != nil {
		names := refs(servers)
		for i, v := range sec.Resolve(names) {
			if v.source != "" {
				values[names[i]] = v.value
			}
		}
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, name+"="+values[name])
	}
	return out
}

// unresolvedEnvRefs — переменные набора, которых нет ни в одном источнике.
// Пустое значение с известным источником (env.json, окружение) законно:
// переменную объявили намеренно пустой. Отсутствие — нет: набор получил бы
// неполное окружение и упал позже, в своём логе. Синтаксиса ${VAR:-дефолт}
// раскрыватель не знает (envRefRe), поэтому дефолтов здесь тоже нет.
func unresolvedEnvRefs(servers []registry.Server, sec *Secrets) []string {
	if sec == nil {
		return nil
	}
	names := envRefs(servers)
	missing := []string{}
	for i, v := range sec.Resolve(names) {
		if v.source == "" {
			missing = append(missing, names[i])
		}
	}
	return missing
}

// setEnv — окружение процесса набора: переменные серверов, свой ID и свой
// каталог состояния (лог и servers.json уже лежат в нём).
func (rt *Runtime) setEnv(set *registry.Set, servers []registry.Server) []string {
	return append(childEnv(servers, rt.sec, envRefs), "MCPRIG_SET="+set.ID,
		"MCPRIG_DATA_DIR="+filepath.Join(rt.dataDir, "sets", set.ID))
}

// managerEnv — окружение stdio-сервера для probe и browse: whitelist плюс
// ${VAR} из значений env/headers. url/command/cwd набор не раскрывает, и
// таких переменных probe-ребёнку не нужно: иначе его stderr вынес бы значение,
// которого нет в инвентаре Secrets().
func managerEnv(sec *Secrets) func(*config.Server) []string {
	return func(srv *config.Server) []string {
		return childEnv([]registry.Server{srv}, sec, envValueRefs)
	}
}

// waitPort ждёт слушателя; done закрывается, когда процесс умер, — ждать
// оставшийся бюджет незачем.
// listenHost — адрес, на котором набор слушает: пустой bindIP значит все
// интерфейсы.
func listenHost(bindIP string) string {
	switch bindIP {
	case "":
		return "0.0.0.0"
	case "[::]":
		return "::"
	}
	return bindIP
}

// portFree проверяет, что порт свободен: готовность набора проверяется
// подсоединением, и чужой слушатель выглядел бы поднявшимся набором.
func portFree(host string, port int) error {
	// Свежеостановленный набор отпускает порт не мгновенно: его процесс уже
	// получил SIGTERM, но слушатель живёт ещё несколько миллисекунд. Пяти
	// попыток хватает, чтобы перезапуск сразу после остановки не падал
	// «порт занят»; чужой слушатель по-прежнему виден через секунду.
	for try := 0; try < 5; try++ {
		if !portInUse(host, port) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return &conflictErr{msg: fmt.Sprintf("порт %d занят другим процессом — возможно, это набор от прежней панели, оставшийся после её падения; остановите его или выберите другой порт", port)}
}

// portInUse сообщает, занят ли порт. Одной пробы биндом на wildcard мало:
// macOS и Windows разрешают занять конкретный адрес рядом с чужим wildcard-
// слушателем (и наоборот), поэтому дополнительно пробуем подсоединиться к
// локальным адресам: слушающий сокет принимает TCP-рукопожатие и без Accept.
func portInUse(host string, port int) bool {
	return portInUseWith(portListenable, host, port)
}

func portListenable(host string, port int) error {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	_ = ln.Close()
	return nil
}

func portInUseWith(listen func(host string, port int) error, host string, port int) bool {
	if listen(host, port) != nil {
		return true
	}
	dialer := &net.Dialer{Timeout: 150 * time.Millisecond}
	for _, addr := range portProbeAddrs(host) {
		conn, err := dialer.DialContext(context.Background(), "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

// portProbeAddrs — локальные адреса, на которых слушатель мешает бинду
// host:port. Для конкретного адреса это он сам, для wildcard — loopback и
// адреса интерфейсов.
func portProbeAddrs(host string) []string {
	switch host {
	case "", "0.0.0.0", "::", "[::]":
	default:
		return []string{host}
	}
	wantV6 := host == "::" || host == "[::]"
	out := make([]string, 0, 8)
	seen := map[string]bool{}
	add := func(ip net.IP) {
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
			return
		}
		if ip.To4() == nil && (!wantV6 || ip.IsLinkLocalUnicast()) {
			return
		}
		text := ip.String()
		if !seen[text] {
			seen[text] = true
			out = append(out, text)
		}
	}
	if wantV6 {
		add(net.IPv6loopback)
	}
	add(net.IPv4(127, 0, 0, 1))
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			switch v := a.(type) {
			case *net.IPNet:
				add(v.IP)
			case *net.IPAddr:
				add(v.IP)
			}
		}
	}
	return out
}

// humanDuration — длительность для человека: «6 мин», «5 с» вместо «6m0s».
func humanDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d с", int(d.Round(time.Second)/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%d мин", int(d.Round(time.Minute)/time.Minute))
	default:
		return fmt.Sprintf("%d ч", int(d.Round(time.Hour)/time.Hour))
	}
}

func waitPort(ctx context.Context, host string, port int, budget time.Duration, done <-chan struct{}) bool {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	deadline := time.Now().Add(budget)
	for {
		// Отмена проверяется до подсоединения: порт, успевший открыться,
		// не должен превращать отменённый старт в успешный.
		select {
		case <-ctx.Done():
			return false
		default:
		}
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-done:
			return false
		default:
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(readyPoll)
	}
}

// ring — состояние лога набора для статуса: последняя ошибка записи на диск.
// Сам вывод панель читает из файла (LogPath), а не из памяти: после рестарта
// панели копия в памяти была бы пустой.
type ring struct {
	mu sync.Mutex
	// err — последняя ошибка записи лога на диск. Пишется, даже когда Write
	// продолжает работать на старом файле: панель должна её видеть.
	err string
}

// setError запоминает ошибку записи лога: пустая строка — ошибка снята.
func (r *ring) setError(msg string) {
	r.mu.Lock()
	r.err = msg
	r.mu.Unlock()
}

func (r *ring) lastError() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// renameLog и openLog — точки подмены для тестов ротации: сбой открытия нового
// файла не должен превращаться в rename/ENOENT на каждой записи.
var (
	renameLog = os.Rename
	openLog   = openLogFile
	// logWrite — точка подмены для тестов сбоя записи: ошибка диска не должна
	// закрывать трубу ребёнка (io.Copy превратил бы её в EPIPE/SIGPIPE).
	logWrite = func(f *os.File, p []byte) (int, error) { return f.Write(p) }
)

// logWriter пишет лог набора в файл: два потока ребёнка зовут Write
// параллельно. Файл ротируется по размеру, иначе долгоживущий набор растёт без
// предела.
type logWriter struct {
	mu   sync.Mutex
	file *os.File
	path string
	size int64
	ring *ring
	// log — журнал панели: сбой записи лога виден там же, где падения набора.
	log *slog.Logger
	// err — последняя ошибка ротации; дублируется в ring для статуса набора.
	err string
	// stalled — ротация не удалась, а старый fd уже на потолке: в файл больше
	// не пишем. dropped — байт, не попавших в файл с прошлой попытки открытия;
	// по нему open повторяется, а не на каждой строке вывода.
	stalled bool
	dropped int64
}

func (w *logWriter) setErr(msg string) {
	w.err = msg
	w.ring.setError(msg)
}

// Close закрывает текущий файл лога: после ротации это последний открытый
// файл, а не первоначальный fd, переданный в wait.
func (w *logWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Один Write длиннее потолка оставил бы файл больше объявленного: пишем
	// хвост.
	if int64(len(p)) > maxLogBytes {
		p = p[len(p)-int(maxLogBytes):]
	}
	if w.stalled {
		// Старый fd на потолке: файл не растёт, вывод теряется до следующей
		// попытки открытия. Новый файл пробуем открыть раз в maxLogBytes
		// вывода — тот же порог, что у ротации по размеру, а не на каждой
		// строке.
		w.dropped += int64(len(p))
		if w.dropped <= maxLogBytes {
			return len(p), nil
		}
		w.dropped = 0
		w.rotate()
		if w.stalled {
			return len(p), nil
		}
	} else if w.size+int64(len(p)) > maxLogBytes {
		w.rotate()
		if w.stalled {
			// Ротация не прошла: строка сверх потолка теряется.
			return len(p), nil
		}
	}
	if w.file == nil {
		// Файла нет вовсе: писать некуда, причина — в статусе.
		return len(p), nil
	}
	if _, err := logWrite(w.file, p); err != nil {
		// Ошибку не возвращаем: io.Copy закрыл бы трубу, ребёнок получил бы
		// EPIPE/SIGPIPE и умер — сбой диска стал бы циклом рестартов.
		w.fail(err)
		return len(p), nil
	}
	w.size += int64(len(p))
	return len(p), nil
}

// fail запоминает сбой записи в статусе и журнале панели один раз: Write
// зовётся на каждой строке вывода ребёнка, и повтор на каждую — шум, а не
// диагностика.
func (w *logWriter) fail(err error) {
	if w.err != "" {
		return
	}
	w.err = "не удалось записать лог: " + err.Error()
	w.ring.setError(w.err)
	if w.log != nil {
		w.log.Warn("лог набора не пишется", "path", safelog.Value(w.path), "err", safelog.Value(err.Error()))
	}
}

// rotate заменяет .log на свежий файл, оставляя один .log.1. Сбой не даёт
// старому fd расти без предела: до потолка maxLogBytes он принадлежал .log,
// дальше Write в него не пишет — строки теряются, пока open не пройдёт снова.
// Повтор — по счётчику dropped в Write, иначе open звался бы на каждой записи.
func (w *logWriter) rotate() {
	if err := renameLog(w.path, w.path+".1"); err != nil && !os.IsNotExist(err) {
		w.stalled = true
		w.setErr("не удалось прокрутить лог: " + err.Error())
		return
	}
	// ENOENT при rename — .log уже уехал прошлой ротацией, которую не пережил
	// open: новый файл создаём с нуля.
	f, err := openLog(w.path)
	if err != nil {
		w.stalled = true
		w.setErr("не удалось открыть новый лог: " + err.Error())
		return
	}
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file = f
	w.size = 0
	w.stalled = false
	w.dropped = 0
	w.setErr("")
}

var _ io.Writer = (*logWriter)(nil)
