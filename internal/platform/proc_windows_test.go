//go:build windows

package platform

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func windowsProcessAlive(pid int) bool {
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

func waitWindowsProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for windowsProcessAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("процесс %d остался жив", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChildAttrWindows(t *testing.T) {
	attr := ChildAttr()
	if attr == nil || attr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatalf("ChildAttr = %+v, ждали CREATE_NEW_PROCESS_GROUP", attr)
	}
}

func TestWindowsJobTerminateTree(t *testing.T) {
	h := startTreeHelper(t)
	job, err := NewJob()
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	t.Cleanup(func() { _ = job.Close() })
	if err := job.Assign(h.cmd.Process.Pid); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	childPID := h.spawnChild(t)
	if !windowsProcessAlive(childPID) {
		t.Fatalf("внук %d не запустился", childPID)
	}
	if err := job.Terminate(); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	waitCmd(t, h.cmd)
	waitWindowsProcessGone(t, childPID)
}

func TestWindowsJobCloseKillsTree(t *testing.T) {
	h := startTreeHelper(t)
	job, err := NewJob()
	if err != nil {
		t.Fatalf("NewJob: %v", err)
	}
	if err := job.Assign(h.cmd.Process.Pid); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	childPID := h.spawnChild(t)
	if !windowsProcessAlive(childPID) {
		t.Fatalf("внук %d не запустился", childPID)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitCmd(t, h.cmd)
	waitWindowsProcessGone(t, childPID)
	if err := job.Close(); err != nil {
		t.Fatalf("повторный Close: %v", err)
	}
	if err := job.Terminate(); !errors.Is(err, ErrJobClosed) {
		t.Fatalf("Terminate после Close: %v, ждали ErrJobClosed", err)
	}
	if err := job.Assign(os.Getpid()); !errors.Is(err, ErrJobClosed) {
		t.Fatalf("Assign после Close: %v, ждали ErrJobClosed", err)
	}
}

func TestWindowsAdoptTerminate(t *testing.T) {
	cmd := startHelper(t, "sleep")
	job, err := Adopt(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	if err := job.Terminate(); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitCmd(t, cmd)
}

func TestWindowsTerminateProcess(t *testing.T) {
	cmd := startHelper(t, "sleep")
	if err := TerminateProcess(cmd.Process.Pid); err != nil {
		t.Fatalf("TerminateProcess: %v", err)
	}
	waitCmd(t, cmd)
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("код выхода %v, ждали 1", cmd.ProcessState)
	}
	if sig, ok := SignalOf(cmd.ProcessState); ok || sig != 0 {
		t.Fatalf("SignalOf = %v, %v; ждали 0, false", sig, ok)
	}

	cmd2 := startHelper(t, "sleep")
	if err := KillPID(cmd2.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	waitCmd(t, cmd2)

	if err := TerminateProcess(0); !errors.Is(err, ErrInvalidPID) {
		t.Fatalf("TerminateProcess(0) = %v, ждали ErrInvalidPID", err)
	}
	if err := KillPID(-1, syscall.SIGKILL); !errors.Is(err, ErrInvalidPID) {
		t.Fatalf("KillPID(-1) = %v, ждали ErrInvalidPID", err)
	}
	pgid, err := Getpgid(0)
	if err != nil || pgid != os.Getpid() {
		t.Fatalf("Getpgid(0) = %d, %v; ждали %d", pgid, err, os.Getpid())
	}
	if _, err := Getpgid(-1); !errors.Is(err, ErrInvalidPID) {
		t.Fatalf("Getpgid(-1) = %v, ждали ErrInvalidPID", err)
	}
}
