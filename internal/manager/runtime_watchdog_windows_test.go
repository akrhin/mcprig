//go:build windows

package manager

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

func watchdogHelper() {
	fmt.Fprintln(os.Stderr, "watchdog helper поддерживается только на Unix")
	os.Exit(2)
}

// Job Object с KILL_ON_JOB_CLOSE: Terminate гасит процесс набора; смерть
// родителя закрывает хэндл и делает то же ядром. Здесь проверяется Terminate.
func TestJobTerminatesSetProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("свой бинарник: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), sleepHelperEnv+"=1")
	cmd.SysProcAttr = platform.ChildAttr()
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт helper: %v", err)
	}
	t.Cleanup(func() {
		_ = platform.TerminateProcess(cmd.Process.Pid)
		_, _ = cmd.Process.Wait()
	})
	job, err := platform.Adopt(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	defer job.Close()
	if err := job.Terminate(); err != nil {
		t.Fatalf("Job.Terminate: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("процесс %d не завершился после Job.Terminate", cmd.Process.Pid)
	}
	if processAlive(cmd.Process.Pid) {
		t.Fatalf("процесс %d жив после Terminate", cmd.Process.Pid)
	}
}
