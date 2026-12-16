//go:build unix

package manager

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// watchdogHelper — тестовый режим TestMain для проверки pipe-сторожа
// родителя: parent держит write-конец и запускает child с read-концом в fd 3,
// child ждёт EOF (смерть parent) и гасит своё дерево.
func watchdogHelper() {
	switch os.Getenv(watchdogHelperEnv) {
	case "parent":
		os.Exit(watchdogParentHelper())
	case "child":
		os.Exit(watchdogChildHelper())
	default:
		fmt.Fprintln(os.Stderr, "watchdog helper: неизвестный режим")
		os.Exit(2)
	}
}

func watchdogParentHelper() int {
	read, write, err := newParentWatchdog()
	if err != nil {
		fmt.Fprintln(os.Stderr, "watchdog parent pipe:", err)
		return 2
	}
	defer write.Close() // держим write-конец открытым до смерти процесса
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), watchdogHelperEnv+"=child", parentWatchdogEnv+"=3")
	cmd.ExtraFiles = []*os.File{read}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "watchdog parent start:", err)
		return 2
	}
	_ = read.Close()
	for {
		time.Sleep(time.Minute)
	}
}

func watchdogChildHelper() int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wd := ParentWatchdog(ctx)
	if wd == nil {
		fmt.Fprintln(os.Stderr, "watchdog child: сторожа нет")
		return 2
	}
	// Внук — как stdio-сервер набора: своя группа, без сторожа.
	grand := exec.Command("sleep", "60")
	grand.SysProcAttr = platform.ChildAttr()
	if err := grand.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "watchdog child grandchild:", err)
		return 2
	}
	fmt.Println(os.Getpid())
	fmt.Println(grand.Process.Pid)
	_ = os.Stdout.Sync()
	<-wd
	// Штатная остановка: гасим дерево и выходим.
	_ = platform.KillGroup(grand.Process.Pid, syscall.SIGKILL)
	_ = grand.Wait()
	return 0
}

func readHelperPID(t *testing.T, r *bufio.Reader, what string) int {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("pid %s не прочитан: %v", what, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 1 {
		t.Fatalf("pid %s %q: %v", what, line, err)
	}
	return pid
}

// Панель убита внешним SIGKILL (без шанса на defer/Pdeathsig) — pipe-сторож
// закрывается ядром, и набор с деревом умирает штатно. Работает на Linux и
// macOS без Linux-only build tag.
func TestSetTreeDiesWithParentWatchdog(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("свой бинарник: %v", err)
	}
	parent := exec.Command(exe)
	parent.Env = append(os.Environ(), watchdogHelperEnv+"=parent")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout parent: %v", err)
	}
	if err := parent.Start(); err != nil {
		t.Fatalf("старт parent: %v", err)
	}
	var childPID, grandPID int
	t.Cleanup(func() {
		if childPID > 1 {
			_ = platform.KillPID(childPID, syscall.SIGKILL)
		}
		if grandPID > 1 {
			_ = platform.KillPID(grandPID, syscall.SIGKILL)
		}
		_ = parent.Process.Kill()
		_, _ = parent.Process.Wait()
	})
	reader := bufio.NewReader(out)
	childPID = readHelperPID(t, reader, "child")
	grandPID = readHelperPID(t, reader, "grandchild")
	if !processAlive(childPID) || !processAlive(grandPID) {
		t.Fatalf("дерево не запустилось: child=%d grand=%d", childPID, grandPID)
	}
	if err := platform.KillPID(parent.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatalf("parent не убит SIGKILL: %v", err)
	}
	_ = parent.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for processAlive(childPID) || processAlive(grandPID) {
		if time.Now().After(deadline) {
			t.Fatalf("дерево пережило панель (SIGKILL): child=%d alive=%v grand=%d alive=%v",
				childPID, processAlive(childPID), grandPID, processAlive(grandPID))
		}
		time.Sleep(50 * time.Millisecond)
	}
}
