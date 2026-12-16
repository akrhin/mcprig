//go:build windows

package downstream

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	ev, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return false
	}
	return ev == uint32(windows.WAIT_TIMEOUT)
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("процесс %d остался жив", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWindowsGroupConnJobKillsTree: на Windows сервер запускается напрямую,
// groupConn.adopt включает его в Job Object с KILL_ON_JOB_CLOSE; cleanup
// (Terminate + Close) обязан погасить всё дерево, включая внука. Без shell.
func TestWindowsGroupConnJobKillsTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), testHelperEnv+"=tree")
	cmd.SysProcAttr = childAttr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	g := &groupConn{pgid: cmd.Process.Pid}
	if err := g.adopt(); err != nil {
		t.Fatalf("Job Object: %v", err)
	}
	t.Cleanup(func() {
		if g.job != nil {
			_ = g.job.Close()
		}
	})
	if _, err := stdin.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("pid внука: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("pid внука %q: %v", line, err)
	}
	if !processAlive(childPID) {
		t.Fatalf("внук %d не запустился", childPID)
	}
	g.cleanup()
	waitProcessGone(t, childPID)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("процесс сервера не завершился после cleanup")
	}
}
