//go:build unix

package downstream

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// argSep разделяет argv сторожа в env: env не умеет NUL.
const argSep = "\x1f"

// guardCmd собирает запуск сторожа так, как это делает набор (без watchdog:
// тестам нормального выхода и сигналов пайп не нужен).
func guardCmd(t *testing.T, argv ...string) *exec.Cmd {
	t.Helper()
	line := append([]string{os.Args[0], "child-guard", "--ppid", strconv.Itoa(os.Getpid()), "--"}, argv...)
	cmd := exec.Command(line[0], line[1:]...)
	cmd.Env = append(envWithout(os.Environ(), watchdogEnv), "GUARD_ARGV="+strings.Join(argv, argSep))
	return cmd
}

// TestGuardKillsTreeWhenParentDies: набор убит SIGKILL, обработчика у него нет.
// Сторож видит EOF на пайпе watchdog (write-end держит родитель) и гасит
// группу: и sh, и его sleep исчезают. Сторож запускается без Pdeathsig, чтобы
// проверялся именно пайп, переносимый на macOS.
func TestGuardKillsTreeWhenParentDies(t *testing.T) {
	parent := exec.Command(os.Args[0], "-test.run=TestGuardParentProcess")
	parent.Env = append(envWithout(os.Environ(), "GO_WANT_GUARD_NO_WATCHDOG"),
		"GO_WANT_GUARD_PARENT=1",
		"GUARD_ARGV="+strings.Join([]string{"/bin/sh", "-c", "sleep 300 & wait"}, argSep))
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	ppid := parent.Process.Pid
	// Родитель сторожа (этот процесс) жив: write-end пайпа у него, а SIGKILL
	// ниже закроет его ядром, и группа погаснет каскадом.
	t.Cleanup(func() { _ = parent.Process.Kill() })

	tree := waitTree(t, ppid, 4) // родитель, сторож, sh, sleep
	t.Cleanup(func() {
		for _, p := range tree {
			if processAlive(p) {
				_ = platform.TerminateProcess(p)
			}
		}
	})
	if err := parent.Process.Kill(); err != nil {
		t.Fatalf("SIGKILL родителя: %v", err)
	}
	_ = parent.Wait()
	for _, p := range tree[1:] {
		if !gone(p, 2*time.Second) {
			t.Errorf("процесс %d жив после SIGKILL родителя", p)
		}
	}
}

// TestGuardParentProcess — не тест: родитель сторожа в том виде, как его
// создаёт набор (своя группа, pipe-watchdog). Запускается из
// TestGuardKillsTreeWhenParentDies и гибнет там от внешнего SIGKILL.
func TestGuardParentProcess(t *testing.T) {
	if os.Getenv("GO_WANT_GUARD_PARENT") != "1" {
		t.Skip("служебный процесс: запускается из TestGuardKillsTreeWhenParentDies")
	}
	line := append([]string{os.Args[0], "child-guard", "--ppid", strconv.Itoa(os.Getpid()), "--"}, strings.Split(os.Getenv("GUARD_ARGV"), argSep)...)
	cmd := exec.Command(line[0], line[1:]...)
	var r, w *os.File
	if os.Getenv("GO_WANT_GUARD_NO_WATCHDOG") == "1" {
		// Только для Linux-теста бэкстопа Pdeathsig.
		cmd.SysProcAttr = childAttr()
	} else {
		cmd.SysProcAttr = guardAttrPipeOnly()
		var err error
		r, w, err = newWatchdogPipe()
		if err != nil {
			os.Exit(9)
		}
		cmd.ExtraFiles = []*os.File{r}
		cmd.Env = append(os.Environ(), watchdogEnv+"=3")
	}
	if err := cmd.Start(); err != nil {
		os.Exit(9)
	}
	if r != nil {
		_ = r.Close()
	}
	if w != nil {
		defer func() { _ = w.Close() }()
	}
	_ = cmd.Wait() // ждём сторожа, пока тест не убьёт нас SIGKILL
}

// TestGuardRefusesForeignParent: названный родитель не совпал с фактическим —
// сторож не запускает сервер, а гасит группу. Так контейнерный PID 1
// перестал считаться мёртвым родителем.
func TestGuardRefusesForeignParent(t *testing.T) {
	if os.Getpid() == 1 {
		t.Skip("тест сам PID 1: единица — его настоящий родитель")
	}
	cmd := exec.Command(os.Args[0], "child-guard", "--ppid", "1", "--", "/bin/sh", "-c", "exit 0")
	cmd.Env = envWithout(os.Environ(), watchdogEnv)
	cmd.SysProcAttr = childAttr()
	if err := cmd.Run(); err == nil {
		t.Fatal("сторож запустил сервер, хотя родитель назван неверно")
	}
}

// TestGuardKeepsChildExitCode: нормальный выход ребёнка — тот же код наружу.
func TestGuardKeepsChildExitCode(t *testing.T) {
	err := guardCmd(t, "/bin/sh", "-c", "exit 3").Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("ждали код 3, получили %v", err)
	}
	if code := ee.ExitCode(); code != 3 {
		t.Fatalf("сторож вернул %d, ждали 3", code)
	}
}

// TestGuardDiesBySignalOnChildSignal: смерть ребёнка от teardown-сигнала
// (SIGTERM/SIGKILL) — сторож умирает по сигналу, а не os.Exit(-1) с кодом 255;
// крах сервера (SIGSEGV) не маскируется: набор видит код 128+sig.
func TestGuardDiesBySignalOnChildSignal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		signaled bool
		code     int // -1 — смерть сторожа по сигналу
	}{
		{"TERM", true, -1},
		{"KILL", true, -1},
		{"SEGV", false, 128 + int(syscall.SIGSEGV)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := guardCmd(t, "/bin/sh", "-c", "kill -"+tc.name+" $$")
			cmd.SysProcAttr = childAttr()
			err := cmd.Run()
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("ждали ошибку выхода сторожа, получили %v", err)
			}
			sig, signaled := platform.SignalOf(ee.ProcessState)
			if signaled != tc.signaled {
				t.Fatalf("Signaled()=%v, ждали %v (статус %v)", signaled, tc.signaled, ee.ProcessState)
			}
			if tc.signaled && sig != syscall.SIGKILL {
				t.Fatalf("сторож умер от %v, ждали SIGKILL (гасит группу)", sig)
			}
			if code := ee.ExitCode(); code != tc.code {
				t.Fatalf("ExitCode()=%d, ждали %d", code, tc.code)
			}
		})
	}
}

// TestGuardTermKillsGroup: SIGTERM сторожу (так его зовёт ядро по Pdeathsig и
// набор при закрытии) гасит группу целиком.
func TestGuardTermKillsGroup(t *testing.T) {
	cmd := guardCmd(t, "/bin/sh", "-c", "sleep 300 & wait")
	// Своя группа — как у сторожа набора; иначе kill(-pgid) задел бы группу
	// теста.
	cmd.SysProcAttr = childAttr()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	guardPid := cmd.Process.Pid
	t.Cleanup(func() { _ = platform.KillGroup(guardPid, syscall.SIGKILL) })

	tree := waitTree(t, guardPid, 3) // сторож, sh, sleep
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	// Сторож гасит группу SIGKILL вместе с собой: смерть по сигналу — норма.
	code := cmd.ProcessState.ExitCode()
	if sig, ok := platform.SignalOf(cmd.ProcessState); ok {
		code = 128 + int(sig)
	}
	if code != 0 && code != 143 && code != 137 {
		t.Errorf("сторож вышел с кодом %d, ждали 0/143 (группа погашена)", code)
	}
	for _, p := range tree[1:] {
		if !gone(p, 2*time.Second) {
			t.Errorf("процесс %d жив после SIGTERM сторожу", p)
		}
	}
}
