package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/sandbox"
)

// Таймаут песочницы (timeoutSec) идёт своей веткой callTool и обязан сбросить
// сессию с зависшим вызовом, игнорирующим отмену: иначе следующий лёгкий
// вызов уйдёт в тот же процесс и встанет за чужим замком.
func TestSandboxTimeoutDropsHungSession(t *testing.T) {
	if os.Getenv("SANDBOX_HUNG_CHILD") == "1" {
		runHungChild()
	}
	if err := sandbox.Probe(); err != nil {
		t.Skipf("песочница недоступна: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Servers: []*config.Server{{
		Name:      "hungbox",
		Enabled:   true,
		Transport: config.TransportStdio,
		Command:   []string{exe, "-test.run=TestSandboxTimeoutDropsHungSession$"},
		Env:       map[string]string{"SANDBOX_HUNG_CHILD": "1"},
		// Тот же путь, что у TestSandboxCallTimeout: каталог тестового бинаря
		// в /tmp/go-buildNNN должен быть видим bwrap, иначе exec не найдётся.
		Sandbox: &config.Sandbox{Mode: config.SandboxModeBwrap, MemoryMb: 4096, TimeoutSec: 1,
			RO: append(append([]string{}, config.DefaultSandboxRO...), filepath.Dir(exe))},
	}}}
	conn := &downstream.Connector{Version: "test", Env: downstream.EnvFor}
	m := New(cfg, "test", conn)
	defer m.Close()
	cs := clientFor(t, m.Server())

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{"server": "hungbox", "command_name": "slow_op"})
	elapsed := time.Since(start)
	if !res.IsError {
		t.Fatalf("slow_op прошёл успешно: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "таймаут 1s (песочница)") {
		t.Fatalf("ошибка не про таймаут песочницы: %q", text)
	}
	if strings.Contains(text, "таймаут вызова") {
		t.Fatalf("назван предел запроса вместо песочницы: %q", text)
	}
	t.Logf("slow_op elapsed %s", elapsed)
	if elapsed > 8*time.Second {
		t.Fatalf("slow_op держался %s", elapsed)
	}

	// Без dropSessionIf второй вызов ушёл бы в старый процесс и ждал бы
	// 20-секундный сон slow_op под тем же замком.
	start = time.Now()
	res = call(t, cs, "invoke_command", map[string]any{"server": "hungbox", "command_name": "fast_op"})
	elapsed = time.Since(start)
	if res.IsError {
		t.Fatalf("fast_op после таймаута песочницы не ответил: %s (elapsed %s)", resultText(t, res), elapsed)
	}
	if got := resultText(t, res); got != "fast" {
		t.Fatalf("fast_op = %q", got)
	}
	t.Logf("fast_op elapsed %s", elapsed)
	if elapsed >= 2*time.Second {
		t.Fatalf("fast_op ждал зависшую сессию %s", elapsed)
	}
}
