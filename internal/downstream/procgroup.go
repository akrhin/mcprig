package downstream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/platform"
)

// groupTransport — mcp.CommandTransport, который на закрытии гасит всю группу
// процесса, а не только прямого ребёнка. Сервер вида
// sh -c "npx … & wait" оставлял в системе внуков: проба возвращала таймаут, а
// sleep оставался жить, переподвешенный к init.
type groupTransport struct {
	mcp.CommandTransport
	// settled — рукопожатие состоялось. Контекст подключения к этому времени
	// может быть уже отменён или просрочен (менеджер отменяет его сразу после
	// dial, а дедлайн 30 с истекает у любой живой сессии), поэтому только эта
	// отметка говорит, что закрытие нормальное.
	settled atomic.Bool
	// watchdogR и watchdogW — концы пайпа жизни родителя (Unix, только со
	// сторожем). Read-end уходит сторожу через ExtraFiles, write-end остаётся у
	// набора до закрытия соединения.
	watchdogR *os.File
	watchdogW *os.File
}

func (t *groupTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.CommandTransport.Connect(ctx)
	// Read-end уже продублирован ребёнку (ExtraFiles): после Start в родителе
	// он не нужен, иначе дескриптор течёт до конца жизни набора.
	if t.watchdogR != nil {
		_ = t.watchdogR.Close()
		t.watchdogR = nil
	}
	if err != nil {
		if t.watchdogW != nil {
			_ = t.watchdogW.Close()
			t.watchdogW = nil
		}
		return nil, err
	}
	gc := &groupConn{
		Connection: conn,
		ctx:        ctx,
		tr:         t,
		pgid:       t.Command.Process.Pid,
		watchdog:   t.watchdogW,
	}
	t.watchdogW = nil
	if err := gc.adopt(); err != nil {
		gc.cleanup()
		_ = conn.Close()
		return nil, err
	}
	return gc, nil
}

// settle отмечает состоявшееся рукопожатие: дальше закрытие ждёт сервер.
func (t *groupTransport) settle() { t.settled.Store(true) }

// groupConn закрывает соединение вместе с группой: сигнал транспорта достаётся
// только прямому ребёнку, внуки переживают его.
type groupConn struct {
	mcp.Connection
	ctx  context.Context // контекст подключения: истёк во время dial — подключение брошено
	tr   *groupTransport
	pgid int
	// watchdog — write-end пайпа сторожа: его закрытие (смерть набора)
	// запускает сторожа; nil без сторожа и на Windows.
	watchdog *os.File
	// job — Job Object Windows с KILL_ON_JOB_CLOSE; nil на Unix.
	job *platform.Job
	// signaled — Close сам послал сигнал группе: смерть по сигналу тогда
	// штатна; без отметки она означает внешний SIGKILL/OOM сервера.
	signaled atomic.Bool
}

func (c *groupConn) Close() error {
	done := make(chan error, 1)
	go func() { done <- c.Connection.Close() }()
	grace := closeGrace
	if !c.tr.settled.Load() && c.ctx.Err() != nil {
		// Подключение брошено (бюджет истёк, менеджер закрыт): живой сессии
		// нет, ждать нормального выхода нечего, сигнал группе уходит сразу.
		grace = 0
	}
	select {
	case err := <-done:
		c.cleanup()
		return closeErr(err, c.signaled.Load())
	case <-time.After(grace):
	}
	// Сервер не вышел после закрытия stdin: сигнал всей группе, иначе внуки
	// доживают до SIGKILL набора и остаются сиротами.
	c.signaled.Store(true)
	_ = c.signalGroup(syscall.SIGTERM)
	select {
	case err := <-done:
		c.cleanup()
		return closeErr(err, c.signaled.Load())
	case <-time.After(groupGrace):
		_ = c.signalGroup(syscall.SIGKILL)
		c.cleanup()
		return nil // транспорт ещё ждёт своего ребёнка, но группа уже погашена
	}
}

// cleanup закрывает пайп сторожа и добивает оставшихся: на Windows — Job
// Object (Terminate + Close), на Unix — группа процессов.
func (c *groupConn) cleanup() {
	if c.watchdog != nil {
		_ = c.watchdog.Close()
		c.watchdog = nil
	}
	if c.job != nil {
		_ = c.job.Terminate()
		_ = c.job.Close()
		c.job = nil
		return
	}
	killGroup(c.pgid)
}

// signalGroup шлёт сигнал группе (Windows: завершает дерево Job Object).
func (c *groupConn) signalGroup(sig syscall.Signal) error {
	if c.job != nil {
		return c.job.Terminate()
	}
	return platform.KillGroup(c.pgid, sig)
}

// closeErr различает намеренное гашение группы и внешнюю смерть сервера по
// сигналу. Если сигнал послал сам Close (initiated), *exec.ExitError со
// смертью по сигналу — штатное закрытие: иначе внешний SIGKILL/OOM вернётся
// ошибкой с сигналом и не будет проглочен. Ненулевой код выхода, closing
// stdin, unresponsive subprocess идут наружу как есть.
func closeErr(err error, initiated bool) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ProcessState != nil {
		if sig, ok := platform.SignalOf(ee.ProcessState); ok {
			if initiated {
				return nil
			}
			return fmt.Errorf("сервер завершился по сигналу %s (%d): %w", sig, int(sig), err)
		}
		// TerminateProcess на Windows не оставляет сигнала, а отдаёт код 1;
		// только такой выход после нашего Terminate — штатное закрытие, любой
		// другой ненулевой код остаётся ошибкой.
		if initiated && windowsTerminateExit(runtime.GOOS, ee.ExitCode()) {
			return nil
		}
	}
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// windowsTerminateExit — TerminateProcess на Windows отдаёт код 1; смерть
// с этим кодом после нашего Terminate штатная, прочие коды — ошибка.
func windowsTerminateExit(goos string, code int) bool {
	return goos == "windows" && code == 1
}

// closeGrace — сколько сервер выходит сам после закрытия stdin, прежде чем
// сигнал уйдёт группе. Ниже stopGrace менеджера (5 с): иначе перезапуск набора
// успевает снести его раньше, чем сервер закрылся. Переменная, а не константа:
// тесту закрытия нужен короткий бюджет.
var closeGrace = 3 * time.Second

// groupGrace — сколько группа живёт после сигнала, прежде чем получит следующий.
const groupGrace = time.Second

// killGroup гасит группу процесса: SIGTERM, короткое ожидание, SIGKILL.
// Прямого ребёнка к этому моменту уже погасил транспорт, здесь добиваются внуки.
func killGroup(pgid int) {
	if pgid <= 1 || groupGone(pgid, 0) {
		return
	}
	_ = platform.KillGroup(pgid, syscall.SIGTERM)
	if groupGone(pgid, groupGrace) {
		return
	}
	_ = platform.KillGroup(pgid, syscall.SIGKILL)
	groupGone(pgid, groupGrace)
}

// groupGone ждёт исчезновения группы не дольше d и отвечает, исчезла ли она.
func groupGone(pgid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !groupAlive(pgid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
