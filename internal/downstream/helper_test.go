package downstream

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"time"
)

const testHelperEnv = "MCPRIG_DOWNSTREAM_HELPER"

// testHelperMain — режимы тестового бинарника для проверок дерева процессов
// без shell (в частности на Windows).
func testHelperMain(mode string) int {
	switch mode {
	case "sleep":
		time.Sleep(time.Hour)
		return 0
	case "exit3":
		return 3
	case "tree":
		// Ждём строку: тест успевает включить нас в Job до рождения внука —
		// ребёнок наследует Job только созданный после Assign.
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			fmt.Fprintln(os.Stderr, "downstream helper tree:", err)
			return 2
		}
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "downstream helper tree:", err)
			return 3
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), testHelperEnv+"=sleep")
		cmd.SysProcAttr = childAttr()
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "downstream helper tree:", err)
			return 4
		}
		fmt.Println(cmd.Process.Pid)
		_ = cmd.Wait()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "downstream helper: неизвестный режим %q\n", mode)
		return 5
	}
}
