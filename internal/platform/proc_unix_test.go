//go:build unix

package platform

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func pidAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err == nil {
			s := string(b)
			if i := strings.LastIndex(s, ") "); i >= 0 {
				fields := strings.Fields(s[i+2:])
				if len(fields) > 0 && fields[0] == "Z" {
					return false
				}
			}
		}
	}
	return true
}

func waitPIDGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for pidAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("процесс %d остался жив", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChildAttrUnix(t *testing.T) {
	attr := ChildAttr()
	if attr == nil || !attr.Setpgid {
		t.Fatalf("ChildAttr = %+v, ждали Setpgid", attr)
	}
}

func TestKillGroupTreeAndSignalOf(t *testing.T) {
	h := startTreeHelper(t)
	pgid, err := Getpgid(h.cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Getpgid: %v", err)
	}
	if pgid != h.cmd.Process.Pid {
		t.Fatalf("pgid = %d, pid = %d; ждали лидера группы", pgid, h.cmd.Process.Pid)
	}
	childPID := h.spawnChild(t)
	if !pidAlive(childPID) {
		t.Fatalf("внук %d не запустился", childPID)
	}
	if err := KillGroup(pgid, syscall.SIGKILL); err != nil {
		t.Fatalf("KillGroup: %v", err)
	}
	waitCmd(t, h.cmd)
	sig, ok := SignalOf(h.cmd.ProcessState)
	if !ok || sig != syscall.SIGKILL {
		t.Fatalf("SignalOf = %v, %v; ждали SIGKILL", sig, ok)
	}
	waitPIDGone(t, childPID)
}

func TestKillPID(t *testing.T) {
	cmd := startHelper(t, "sleep")
	if err := KillPID(cmd.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatalf("KillPID: %v", err)
	}
	waitCmd(t, cmd)
	sig, ok := SignalOf(cmd.ProcessState)
	if !ok || sig != syscall.SIGTERM {
		t.Fatalf("SignalOf = %v, %v; ждали SIGTERM", sig, ok)
	}
}

func TestTerminateProcessUnix(t *testing.T) {
	cmd := startHelper(t, "sleep")
	if err := TerminateProcess(cmd.Process.Pid); err != nil {
		t.Fatalf("TerminateProcess: %v", err)
	}
	waitCmd(t, cmd)
	sig, ok := SignalOf(cmd.ProcessState)
	if !ok || sig != syscall.SIGKILL {
		t.Fatalf("SignalOf = %v, %v; ждали SIGKILL", sig, ok)
	}
}

func TestSignalOfNilAndNormalExit(t *testing.T) {
	if sig, ok := SignalOf(nil); ok || sig != 0 {
		t.Fatalf("SignalOf(nil) = %v, %v; ждали 0, false", sig, ok)
	}
	cmd := startHelper(t, "exit0")
	waitCmd(t, cmd)
	if sig, ok := SignalOf(cmd.ProcessState); ok || sig != 0 {
		t.Fatalf("SignalOf(exit0) = %v, %v; ждали 0, false", sig, ok)
	}
}

func TestInvalidPIDUnix(t *testing.T) {
	checks := []struct {
		name string
		err  error
	}{
		{"KillPID(0)", KillPID(0, syscall.SIGTERM)},
		{"KillPID(-1)", KillPID(-1, syscall.SIGTERM)},
		{"KillGroup(1)", KillGroup(1, syscall.SIGTERM)},
		{"KillGroup(-2)", KillGroup(-2, syscall.SIGTERM)},
		{"TerminateProcess(1)", TerminateProcess(1)},
		{"Getpgid(-1)", func() error { _, err := Getpgid(-1); return err }()},
	}
	for _, c := range checks {
		if !errors.Is(c.err, ErrInvalidPID) {
			t.Errorf("%s: err = %v, ждали ErrInvalidPID", c.name, c.err)
		}
	}
}

func TestJobUnixTerminateTree(t *testing.T) {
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
	if !pidAlive(childPID) {
		t.Fatalf("внук %d не запустился", childPID)
	}
	if err := job.Terminate(); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	waitCmd(t, h.cmd)
	sig, ok := SignalOf(h.cmd.ProcessState)
	if !ok || sig != syscall.SIGKILL {
		t.Fatalf("SignalOf = %v, %v; ждали SIGKILL", sig, ok)
	}
	waitPIDGone(t, childPID)
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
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

func TestJobUnixAdoptAndClose(t *testing.T) {
	cmd := startHelper(t, "sleep")
	job, err := Adopt(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitCmd(t, cmd)
	sig, ok := SignalOf(cmd.ProcessState)
	if !ok || sig != syscall.SIGKILL {
		t.Fatalf("SignalOf = %v, %v; ждали SIGKILL", sig, ok)
	}
}

// KillGroup не откатывается на сигнал одиночному pid, когда группы с таким
// pgid уже нет: pid мог быть переиспользован чужим процессом не-лидером.
func TestKillGroupDoesNotSignalNonLeader(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("свой бинарник: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), helperEnv+"=sleep")
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт helper: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	pgid, err := Getpgid(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Getpgid: %v", err)
	}
	if pgid == cmd.Process.Pid {
		t.Skip("ребёнок оказался лидером группы — сценарий не воспроизводится")
	}
	err = KillGroup(cmd.Process.Pid, syscall.SIGKILL)
	if err == nil {
		t.Fatalf("KillGroup(%d) вернул nil для не-лидера группы", cmd.Process.Pid)
	}
	if !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("KillGroup: err = %v, ждали ESRCH", err)
	}
	if !pidAlive(cmd.Process.Pid) {
		t.Fatalf("KillGroup убил процесс %d с совпавшим pid, но не лидера группы", cmd.Process.Pid)
	}
}
