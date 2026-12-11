//go:build linux

package manager

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// pdeathsigHelper — тестовый режим TestMain: запускает внука с тем же
// SysProcAttr и блокируется, пока тест не убьёт родителя.
func pdeathsigHelper() {
	cmd := exec.Command("/bin/sleep", "60")
	cmd.SysProcAttr = childSysProcAttr()
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "pdeathsig helper:", err)
		os.Exit(2)
	}
	fmt.Println(cmd.Process.Pid)
	for {
		time.Sleep(time.Minute)
	}
}

// Панель убита SIGKILL — процесс набора не должен остаться сиротой и держать
// порт: ядро шлёт SIGTERM самому процессу набора через Pdeathsig, а тот
// завершается и гасит свои сессии.
func TestChildDiesWithParent(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("свой бинарник: %v", err)
	}
	helper := exec.Command(exe)
	helper.Env = append(os.Environ(), pdeathsigHelperEnv+"=1")
	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout helper: %v", err)
	}
	if err := helper.Start(); err != nil {
		t.Fatalf("старт helper: %v", err)
	}
	var pid int
	t.Cleanup(func() {
		// На пути падения внук мог не получить Pdeathsig: гасим его сами.
		if pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		_ = helper.Process.Kill()
		_, _ = helper.Process.Wait()
	})

	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("pid внука не прочитан: %v", err)
	}
	pid, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 1 {
		t.Fatalf("pid внука %q: %v", line, err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("внук %d не запустился: %v", pid, err)
	}
	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("helper не убит: %v", err)
	}
	_ = helper.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("внук %d пережил панель: %v", pid, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
