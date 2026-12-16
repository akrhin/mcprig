//go:build unix

package downstream

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/platform"
)

// TestCloseKillsProcessTreeAfterTimeout: транспорт гасит только прямого
// ребёнка, поэтому внук sh -c "… & wait" переживал пробу и оставался в системе,
// переподвешенный к init. Проверяем по pid из дерева, а не по имени: чужой
// sleep дал бы ложный результат.
func TestCloseKillsProcessTreeAfterTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, pid, tree := startTree(t, ctx)

	cancel() // бюджет подключения истёк, как у пробы, не дождавшейся initialize
	start := time.Now()
	if err := conn.Close(); err != nil {
		t.Fatalf("закрытие зависшего сервера: %v", err)
	}
	elapsed := time.Since(start)
	assertTreeGone(t, pid, tree)
	if elapsed > 2*time.Second {
		t.Errorf("закрытие заняло %s: зависший сервер не должен держать дольше своего бюджета", elapsed)
	}
}

// TestCloseKillsProcessTreeOnHang: тот же сервер, но бюджет ещё жив — он не
// читает stdin и выходит только по сигналу. Закрытие обязано уложиться в
// stopGrace менеджера (5 с), иначе перезапуск набора сносит группу набора
// раньше, чем сервер погасил своих внуков.
func TestCloseKillsProcessTreeOnHang(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, pid, tree := startTree(t, ctx)

	start := time.Now()
	if err := conn.Close(); err != nil {
		t.Fatalf("закрытие зависшего сервера: %v", err)
	}
	elapsed := time.Since(start)
	assertTreeGone(t, pid, tree)
	if elapsed > 5*time.Second {
		t.Errorf("закрытие заняло %s: дольше stopGrace менеджера", elapsed)
	}
}

// TestCloseErrIgnoresSignalDeath: при намеренном закрытии набор сам гасит
// группу, поэтому смерть по сигналу и уже завершившийся процесс — не ошибка.
// Внешняя смерть по сигналу (SIGKILL/OOM) — ошибка с сигналом; ненулевой код
// выхода и посторонние ошибки тоже остаются.
func TestCloseErrIgnoresSignalDeath(t *testing.T) {
	err := exec.Command("/bin/sh", "-c", "kill -KILL $$").Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != -1 {
		t.Fatalf("подготовка: ждали смерть по сигналу, получили %v", err)
	}
	if got := closeErr(err, true); got != nil {
		t.Errorf("closeErr(наша смерть по сигналу) = %v, ждали nil", got)
	}
	external := closeErr(err, false)
	if external == nil {
		t.Fatal("closeErr(внешняя смерть по сигналу) = nil: SIGKILL проглочен")
	}
	if !strings.Contains(external.Error(), "killed") || !strings.Contains(external.Error(), "9") {
		t.Errorf("ошибка без сигнала: %v", external)
	}
	if got := closeErr(os.ErrProcessDone, false); got != nil {
		t.Errorf("closeErr(ErrProcessDone) = %v, ждали nil", got)
	}
	if got := closeErr(fmt.Errorf("closing stdin: %w", os.ErrProcessDone), false); got != nil {
		t.Errorf("closeErr(обёрнутый ErrProcessDone) = %v, ждали nil", got)
	}
	if got := closeErr(errors.New("x"), false); got == nil {
		t.Error("closeErr(посторонняя ошибка) = nil: настоящий сбой проглочен")
	}
	if got := closeErr(exec.Command("/bin/sh", "-c", "exit 3").Run(), false); got == nil {
		t.Error("closeErr(код выхода 3) = nil: ненулевой код во время закрытия проглочен")
	}
	if got := closeErr(exec.Command("/bin/sh", "-c", "exit 139").Run(), false); got == nil {
		t.Error("closeErr(128+SIGSEGV) = nil: крах сервера замаскирован")
	}
}

// windowsTerminateExit: Windows-ветка closeErr проверяется здесь, потому что
// на Unix через closeErr её не достичь; код 1 — TerminateProcess, прочие — ошибка.
func TestWindowsTerminateExitOnlyCodeOne(t *testing.T) {
	if !windowsTerminateExit("windows", 1) {
		t.Error("код 1 TerminateProcess обязан считаться штатным")
	}
	if windowsTerminateExit("windows", 3) {
		t.Error("код 3 не штатный: ошибка обязана вернуться")
	}
	if windowsTerminateExit("linux", 1) {
		t.Error("на не-Windows ветка TerminateProcess не применяется")
	}
}

// TestCloseReportsExternalSignalDeath: сервер (sh под сторожем) убит снаружи
// SIGKILL во время работы (OOM/чужой kill), а не нашим Close. Сторож видит
// смерть ребёнка по сигналу, гасит группу, а Close возвращает ошибку с
// сигналом. На Linux и macOS.
func TestCloseReportsExternalSignalDeath(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, pid, tree := startTree(t, ctx)
	server := tree[1] // прямой ребёнок сторожа — sh -c "sleep & wait"
	if err := platform.TerminateProcess(server); err != nil {
		t.Fatalf("внешний SIGKILL сервера: %v", err)
	}
	start := time.Now()
	err := conn.Close()
	if err == nil {
		t.Fatal("Close проглотил внешний SIGKILL сервера")
	}
	if !strings.Contains(err.Error(), "killed") {
		t.Errorf("ошибка закрытия без сигнала: %v", err)
	}
	assertTreeGone(t, pid, tree)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("закрытие заняло %s", elapsed)
	}
}

// startTree поднимает сервер sh -c "sleep & wait" и отдаёт его дерево: сам pid
// и всех потомков.
func startTree(t *testing.T, ctx context.Context) (conn mcp.Connection, pid int, tree []int) {
	t.Helper()
	c := &Connector{Version: "test"}
	tr, _, err := c.transport(ctx, &config.Server{
		Name:      "tree",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "sleep 31111 & wait"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cn, err := tr.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pid = tr.(*groupTransport).Command.Process.Pid
	return cn, pid, waitTree(t, pid, 2) // оболочка и её внук
}

// assertTreeGone: после закрытия ни одного живого процесса дерева, а внуки
// обязаны быть в группе сервера — без своей группы их не достать.
func assertTreeGone(t *testing.T, pid int, tree []int) {
	t.Helper()
	for _, p := range tree[1:] {
		if pg, err := platform.Getpgid(p); err == nil && pg != pid {
			t.Errorf("процесс %d не в группе %d: сервер обязан жить в своей группе", p, pid)
		}
	}
	for _, p := range tree {
		if !gone(p, 2*time.Second) {
			t.Errorf("процесс %d жив после Close", p)
		}
	}
}

// waitTree ждёт, пока под pid появится не меньше n процессов, и отдаёт дерево:
// сам pid и всех его потомков.
func waitTree(t *testing.T, pid, n int) []int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		tree := descendants(pid)
		if len(tree) >= n {
			return tree
		}
		if time.Now().After(deadline) {
			t.Fatalf("под %d нашлось %d процессов, ждали %d", pid, len(tree), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// gone ждёт смерти процесса не дольше wait. Зомби мёртв: пожинает его чужой
// PID 1, а в контейнере он этого не делает — kill(0) такого процесса отвечает
// «жив» вечно.
func gone(pid int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if !processAlive(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
