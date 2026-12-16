//go:build linux

package downstream

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// TestGuardPdeathsigBackstop: без пайпа на Linux сторож всё равно получает
// SIGTERM от ядра (Pdeathsig) при внешнем SIGKILL родителя и гасит группу.
// Проверяется только Linux-бэкстоп; основной путь — pipe-watchdog.
func TestGuardPdeathsigBackstop(t *testing.T) {
	parent := exec.Command(os.Args[0], "-test.run=TestGuardParentProcess")
	parent.Env = append(envWithout(os.Environ(), watchdogEnv),
		"GO_WANT_GUARD_PARENT=1",
		"GO_WANT_GUARD_NO_WATCHDOG=1",
		"GUARD_ARGV="+strings.Join([]string{"/bin/sh", "-c", "sleep 300 & wait"}, argSep))
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	ppid := parent.Process.Pid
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
			t.Errorf("процесс %d жив после SIGKILL родителя (Pdeathsig)", p)
		}
	}
}
