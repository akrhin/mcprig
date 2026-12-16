package platform

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

const helperEnv = "MCPRIG_PLATFORM_HELPER"

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		os.Exit(helperMain(mode))
	}
	os.Exit(m.Run())
}

// helperMain — режимы тестового бинарника, чтобы тесты дерева процессов не
// зависели от shell и внешних утилит (особенно на Windows).
func helperMain(mode string) int {
	switch mode {
	case "sleep":
		time.Sleep(time.Hour)
		return 0
	case "exit0":
		return 0
	case "tree":
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			fmt.Fprintln(os.Stderr, "platform helper tree:", err)
			return 2
		}
		_ = line
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "platform helper tree:", err)
			return 3
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), helperEnv+"=sleep")
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "platform helper tree:", err)
			return 4
		}
		fmt.Println(cmd.Process.Pid)
		_ = cmd.Wait()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "platform helper: неизвестный режим %q\n", mode)
		return 5
	}
}

func helperCmd(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("свой бинарник: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), helperEnv+"="+mode)
	cmd.SysProcAttr = ChildAttr()
	return cmd
}

func startHelper(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	cmd := helperCmd(t, mode)
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт helper %s: %v", mode, err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	return cmd
}

func waitCmd(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		t.Fatal("процесс не завершился за 5с")
	}
}

// treeHelper — helper в режиме "tree": ждёт строку в stdin, запускает внука
// (сам тестовый бинарник в режиме "sleep") и печатает его pid. Ожидание
// строки даёт тесту время включить helper в Job до появления внука.
type treeHelper struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.Reader
	childPID int
}

func startTreeHelper(t *testing.T) *treeHelper {
	t.Helper()
	cmd := helperCmd(t, "tree")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin helper: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout helper: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("старт helper tree: %v", err)
	}
	h := &treeHelper{cmd: cmd, stdin: stdin, stdout: stdout}
	t.Cleanup(func() {
		_ = stdin.Close()
		if h.childPID > 1 {
			_ = TerminateProcess(h.childPID)
		}
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	return h
}

func (h *treeHelper) spawnChild(t *testing.T) int {
	t.Helper()
	if _, err := io.WriteString(h.stdin, "spawn\n"); err != nil {
		t.Fatalf("stdin helper tree: %v", err)
	}
	line, err := bufio.NewReader(h.stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("pid внука не прочитан: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 1 {
		t.Fatalf("pid внука %q: %v", line, err)
	}
	h.childPID = pid
	return pid
}
