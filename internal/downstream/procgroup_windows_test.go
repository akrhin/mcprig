//go:build windows

package downstream

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/akrhin/mcprig/internal/platform"
)

// helperConn — минимальная mcp.Connection вокруг запущенного вручную
// helper-сервера: Close закрывает stdin и ждёт процесс, как pipeRWC
// mcp.CommandTransport. Сервер не читает stdin и висит, пока его не погасят.
type helperConn struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

func (c *helperConn) Read(context.Context) (jsonrpc.Message, error) { return nil, io.EOF }
func (c *helperConn) Write(context.Context, jsonrpc.Message) error  { return nil }
func (c *helperConn) SessionID() string                             { return "" }
func (c *helperConn) Close() error {
	_ = c.stdin.Close()
	return c.cmd.Wait()
}

// TestWindowsGroupConnCloseKillsTreeAndClosesJob: groupConn.Close (не только
// cleanup) обязан погасить дерево helper-сервера, который висит после
// закрытия stdin, вернуть nil (TerminateProcess с кодом 1 — штатное закрытие
// по нашей инициативе) и закрыть Job Object.
func TestWindowsGroupConnCloseKillsTreeAndClosesJob(t *testing.T) {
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

	tr := &groupTransport{}
	tr.settled.Store(true)
	gc := &groupConn{
		Connection: &helperConn{cmd: cmd, stdin: stdin},
		ctx:        context.Background(),
		tr:         tr,
		pgid:       cmd.Process.Pid,
	}
	if err := gc.adopt(); err != nil {
		t.Fatalf("Job Object: %v", err)
	}
	job := gc.job
	t.Cleanup(func() {
		if gc.job != nil {
			_ = gc.job.Close()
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

	origGrace := closeGrace
	closeGrace = 100 * time.Millisecond
	t.Cleanup(func() { closeGrace = origGrace })

	start := time.Now()
	if err := gc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Close занял %s", elapsed)
	}
	waitProcessGone(t, cmd.Process.Pid)
	waitProcessGone(t, childPID)
	if gc.job != nil {
		t.Fatal("Job Object не закрыт после Close")
	}
	if err := job.Terminate(); !errors.Is(err, platform.ErrJobClosed) {
		t.Fatalf("Terminate на закрытом Job = %v, ждали ErrJobClosed", err)
	}
}

// closeErr на Windows считает смерть TerminateProcess с кодом 1 штатной,
// когда сигнал послал сам Close, и не глотает её при внешней смерти.
func TestCloseErrWindowsInitiatedExitCodeOne(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), testHelperEnv+"=sleep")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := platform.TerminateProcess(cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("TerminateProcess: %v", err)
	}
	err = cmd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("ждали exit code 1, получили %v", err)
	}
	if got := closeErr(err, true); got != nil {
		t.Errorf("closeErr(initiated=true) = %v, ждали nil", got)
	}
	if got := closeErr(err, false); got == nil {
		t.Error("closeErr(initiated=false) = nil: внешняя смерть проглочена")
	}
}

// closeErr на Windows не глотает ненулевой код, отличный от кода 1
// TerminateProcess: иначе смерть сервера с кодом 3 после Close выглядела бы
// штатной.
func TestCloseErrWindowsInitiatedNonOneExitCode(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), testHelperEnv+"=exit3")
	err = cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("ждали exit code 3, получили %v", err)
	}
	if got := closeErr(err, true); got == nil {
		t.Error("closeErr(initiated=true, код 3) = nil: ненулевой код проглочен")
	}
	if got := closeErr(err, false); got == nil {
		t.Error("closeErr(initiated=false, код 3) = nil: ошибка проглочена")
	}
}
