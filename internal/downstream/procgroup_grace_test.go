package downstream

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
)

// TestGracefulCloseWaitsGrace — регрессия F4: менеджер отменяет контекст
// подключения сразу после dial, из-за чего закрытие живой сессии слало SIGTERM
// немедленно и ветка ожидания closeGrace была мёртвой. Рукопожатие состоялось,
// значит закрытие обязано дать серверу весь бюджет.
func TestGracefulCloseWaitsGrace(t *testing.T) {
	orig := closeGrace
	closeGrace = 400 * time.Millisecond
	t.Cleanup(func() { closeGrace = orig })

	bin := filepath.Join(t.TempDir(), "slowserver")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/slowserver").CombinedOutput(); err != nil {
		t.Fatalf("сборка slowserver: %v\n%s", err, out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	session, err := (&Connector{Version: "test"}).Connect(ctx, &config.Server{
		Name:      "slow",
		Transport: config.TransportStdio,
		Command:   []string{bin},
	})
	if err != nil {
		cancel()
		t.Fatalf("Connect: %v", err)
	}
	cancel() // ровно так делает менеджер после успешного dial

	start := time.Now()
	if err := session.Close(); err != nil {
		t.Fatalf("закрытие живой сессии: %v", err)
	}
	if elapsed := time.Since(start); elapsed < closeGrace {
		t.Fatalf("закрытие живой сессии заняло %s, ждали не меньше closeGrace=%s", elapsed, closeGrace)
	}
}

// TestCloseAfterConnectTimeoutIsImmediate — путь «подключение не уложилось в
// timeout» по-прежнему закрывает группу сразу: рукопожатия нет, ждать выхода
// нечего, даже если closeGrace велик.
func TestCloseAfterConnectTimeoutIsImmediate(t *testing.T) {
	requireUnix(t)
	orig := closeGrace
	closeGrace = 10 * time.Second
	t.Cleanup(func() { closeGrace = orig })

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (&Connector{Version: "test"}).Connect(ctx, &config.Server{
		Name:      "silent",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "sleep 10"}, // initialize не отвечает
	})
	if err == nil {
		t.Fatal("Connect обязан вернуть ошибку по таймауту")
	}
	if elapsed := time.Since(start); elapsed >= 3*time.Second {
		t.Fatalf("брошенное подключение закрывалось %s при closeGrace=%s: сигнал обязан уйти сразу", elapsed, closeGrace)
	}
}
