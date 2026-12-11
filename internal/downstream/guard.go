package downstream

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
)

// GuardMain — скрытый режим child-guard: запускает сервер набора своим
// ребёнком и гасит его группу, когда набор умирает.
//
// Прямого ребёнка набора (этого сторожа) родитель создаёт с Pdeathsig SIGTERM:
// ядро присылает его, когда процесс набора убит, в том числе SIGKILL. У
// убитого процесса обработчика быть не может, а сторож переживает его и
// добивает внуков вида sh -c "npx … & wait".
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

	pgid, err := syscall.Getpgid(0)
	if err != nil {
		fmt.Fprintln(stderr, "child-guard: группа процессов:", err)
		return 1
	}
	// Родитель умер до старта: Pdeathsig уже некому послать. Сверяемся с
	// названным pid, а не с единицей: в контейнере родитель сам PID 1.
	if wantPPID > 0 {
		if os.Getppid() != wantPPID {
			killGuardGroup(pgid, nil)
			return 1
		}
	} else if os.Getppid() == 1 {
		killGuardGroup(pgid, nil)
		return 1
	}

	// Отмены нет: сторож живёт ровно столько, сколько его ребёнок.
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...) //nolint:gosec // G702: argv — команда сервера из конфига набора
	// Наследование, а не проксирование: stdin/stdout — канал протокола.
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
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
	case <-done:
		// Гонка с веткой sigs: ребёнка уже убило сигналом (набор при закрытии
		// гасит группу).
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			if ws.Signal() == syscall.SIGTERM || ws.Signal() == syscall.SIGKILL {
				// Teardown набора: повторяем ветку sigs. Лидер группы умирает
				// от kill(-pgid) — SIGKILL, closeErr снимет -1; не-лидера и
				// внуков добьёт killGroup в groupConn.Close.
				// Самим себе SIGTERM не вернуть: он в Notify, канал здесь не
				// читается, и сторож вышел бы кодом 143, а не смертью по
				// сигналу.
				killGuardGroup(pgid, cmd.Process)
				return 143
			}
			// Крах сервера не маскируем: код 128+sig (139 для SIGSEGV) closeErr
			// не глотает, а группу добьёт killGroup в groupConn.Close.
			return 128 + int(ws.Signal())
		}
		// Нормальный выход ребёнка: тот же код наружу.
		return cmd.ProcessState.ExitCode()
	}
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
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return
	}
	if child != nil {
		_ = child.Kill()
	}
}
