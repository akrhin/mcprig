package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/manager"
)

// waitShutdown не ждёт зависшую фазу cleanup дольше дедлайна остановки, а
// завершённую фазу пропускает сразу.
func TestWaitShutdownHonorsDeadline(t *testing.T) {
	hung := make(chan struct{})
	const budget = 80 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	start := time.Now()
	if waitShutdown(ctx, hung) {
		t.Fatal("waitShutdown вернул true для зависшей фазы")
	}
	elapsed := time.Since(start)
	if elapsed < budget/2 {
		t.Fatalf("waitShutdown вернулся за %s, не дождавшись дедлайна %s", elapsed, budget)
	}
	if elapsed > budget+400*time.Millisecond {
		t.Fatalf("waitShutdown ждал зависшую фазу %s, дедлайн %s", elapsed, budget)
	}

	done := make(chan struct{})
	close(done)
	if !waitShutdown(context.Background(), done) {
		t.Fatal("waitShutdown вернул false для завершённой фазы")
	}
}

// systemdTimeoutStopSec читает TimeoutStopSec из unit-файла deploy/: тест
// обязан сверяться с настоящим unit, а не с копией числа в тесте.
func systemdTimeoutStopSec(t *testing.T, path string) time.Duration {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("unit-файл %s: %v", path, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.TrimSpace(key) != "TimeoutStopSec" {
			continue
		}
		val = strings.TrimSpace(val)
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
		if secs, err := strconv.Atoi(val); err == nil {
			return time.Duration(secs) * time.Second
		}
		t.Fatalf("%s: TimeoutStopSec %q не разобран", path, val)
	}
	t.Fatalf("%s: нет TimeoutStopSec", path)
	return 0
}

// Бюджет остановки serve обязан быть меньше systemd TimeoutStopSec у
// set-unit с запасом 2 с, а панель — меньше своего TimeoutStopSec 15 с:
// иначе зависшая фаза встретит внешний SIGKILL.
func TestServeShutdownBudgetFitsSystemdStop(t *testing.T) {
	const margin = 2 * time.Second
	setStop := systemdTimeoutStopSec(t, filepath.Join("..", "..", "deploy", "mcprig-set@.service"))
	if serveShutdownBudget <= 0 {
		t.Fatalf("serveShutdownBudget = %s", serveShutdownBudget)
	}
	if serveShutdownBudget != setStop-margin {
		t.Fatalf("serveShutdownBudget = %s, ждали %s = TimeoutStopSec(%s) - %s",
			serveShutdownBudget, setStop-margin, setStop, margin)
	}
	panelStop := systemdTimeoutStopSec(t, filepath.Join("..", "..", "deploy", "mcprig.service"))
	if manager.DefaultShutdownBudget <= 0 || panelStop-manager.DefaultShutdownBudget < margin {
		t.Fatalf("DefaultShutdownBudget = %s, TimeoutStopSec панели %s, запас меньше %s",
			manager.DefaultShutdownBudget, panelStop, margin)
	}
}
