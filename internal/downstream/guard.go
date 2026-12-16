package downstream

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// watchdogEnv — имя переменной с номером read-end пайпа жизни родителя.
const watchdogEnv = "MCPRIG_WATCHDOG_FD"

// GuardMain — скрытый режим child-guard: запускает сервер набора своим
// ребёнком и гасит его группу, когда набор умирает.
//
// Родитель создаёт сторожа с pipe-watchdog: сам держит write-end, сторожу
// отдаёт read-end (fd 3). Смерть родителя, включая SIGKILL, закрывает
// write-end ядром — сторож читает EOF и добивает группу. На Linux Pdeathsig
// SIGTERM остаётся бэкстопом (platform.ChildAttr).
//
// Сторож остаётся в группе, которую создал родитель (Setpgid; setsid не
// вызывать), иначе kill(-pgid) не достанет внуков.
func GuardMain(argv []string, stderr io.Writer) int {
	// Раньше всего: SIGTERM, пришедший до установки обработчика, убил бы
	// сторожа молча и оставил группу жить.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM)
	defer signal.Stop(sigs)

	// --ppid N: родитель называет свой pid. Одного ppid==1 мало: в контейнере
	// набор сам PID 1 и жив, а на хосте умерший родитель тоже даёт 1.
	wantPPID := 0
	if len(argv) >= 2 && argv[0] == "--ppid" {
		if n, err := strconv.Atoi(argv[1]); err == nil && n > 0 {
			wantPPID = n
		}
		argv = argv[2:]
	}
	// Разделитель режима: mcprig child-guard [--ppid N] -- <команда> [аргументы...].
	if len(argv) > 0 && argv[0] == "--" {
		argv = argv[1:]
	}
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "child-guard: не указана команда")
		return 2
	}

	pgid, err := platform.Getpgid(0)
	if err != nil {
		fmt.Fprintln(stderr, "child-guard: группа процессов:", err)
		return 1
	}
	// Родитель умер до старта: Pdeathsig уже некому послать, а пайп-watchdog
	// закрыт. Сверяемся с названным pid, а не с единицей: в контейнере
	// родитель сам PID 1.
	if wantPPID > 0 {
		if os.Getppid() != wantPPID {
			killGuardGroup(pgid, nil)
			return 1
		}
	} else if os.Getppid() == 1 {
		killGuardGroup(pgid, nil)
		return 1
	}

	watchdog := openWatchdog()
	if watchdog != nil {
		defer func() { _ = watchdog.Close() }()
	}
	var watched <-chan struct{}
	if watchdog != nil {
		ch := make(chan struct{})
		watched = ch
		go func() {
			var b [256]byte
			for {
				if _, err := watchdog.Read(b[:]); err != nil {
					break
				}
			}
			close(ch)
		}()
	}

	// Отмены нет: сторож живёт ровно столько, сколько его ребёнок.
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...) //nolint:gosec // G702: argv — команда сервера из конфига набора
	// Наследование, а не проксирование: stdin/stdout — канал протокола.
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Переменная и fd пайпа — детали сторожа, серверу они не нужны.
	cmd.Env = envWithout(os.Environ(), watchdogEnv)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(stderr, "child-guard:", err)
		return 127
	}
	// Код выхода берётся из ProcessState, ошибка Wait наружу не идёт.
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	select {
	case <-sigs:
		// Набор умер или закрылся: гасим группу целиком, вместе с собой.
		killGuardGroup(pgid, cmd.Process)
		<-done
		return 143
	case <-watched:
		// Родитель умер (включая SIGKILL): write-end пайпа закрыт ядром.
		killGuardGroup(pgid, cmd.Process)
		<-done
		return 143
	case <-done:
		// Гонка с ветками sigs/watched: ребёнка уже убило сигналом (набор при
		// закрытии гасит группу).
		if cmd.ProcessState == nil {
			fmt.Fprintln(stderr, "child-guard: нет статуса процесса")
			return 1
		}
		if sig, ok := platform.SignalOf(cmd.ProcessState); ok {
			if sig == syscall.SIGTERM || sig == syscall.SIGKILL {
				// Teardown набора: повторяем ветку sigs. Лидер группы умирает
				// от kill(-pgid) — SIGKILL, closeErr снимает -1; не-лидера и
				// внуков добьёт killGroup в groupConn.Close.
				// Самим себе SIGTERM не вернуть: он в Notify, канал здесь не
				// читается, и сторож вышел бы кодом 143, а не смертью по
				// сигналу.
				killGuardGroup(pgid, cmd.Process)
				return 143
			}
			// Крах сервера не маскируем: код 128+sig (139 для SIGSEGV) closeErr
			// не глотает, а группу добьёт killGroup в groupConn.Close.
			return 128 + int(sig)
		}
		// Нормальный выход ребёнка: тот же код наружу.
		return cmd.ProcessState.ExitCode()
	}
}

// envWithout возвращает копию окружения без переменной name.
func envWithout(env []string, drop string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, ok := strings.Cut(kv, "=")
		if ok && name == drop {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// RunChildGuardMode выполняет скрытый режим child-guard, если argv его просит,
// и завершает процесс: режим владеет процессом целиком. Через него набор
// спавнит сторожем os.Executable(), поэтому его же зовут TestMain пакетов, чьи
// тесты поднимают stdio-серверы (в тестах os.Executable() — тестовый бинарник).
func RunChildGuardMode(args []string) {
	if len(args) > 1 && args[1] == "child-guard" {
		os.Exit(GuardMain(args[2:], os.Stderr))
	}
}

// killGuardGroup гасит группу сторожа. Если сторож не её лидер (родитель не
// поставил Setpgid), kill(-pgid) задел бы чужую группу — в том числе сам
// набор, — поэтому тогда добивается только прямой ребёнок.
func killGuardGroup(pgid int, child *os.Process) {
	if pgid == os.Getpid() {
		_ = platform.KillGroup(pgid, syscall.SIGKILL)
		return
	}
	if child != nil {
		_ = child.Kill()
	}
}
