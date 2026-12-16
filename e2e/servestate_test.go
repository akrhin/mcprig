package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestServeKeepsStateInDataDir: контейнерный сценарий — каталог конфига
// только для чтения, MCPRIG_DATA_DIR записываем. Хвосты серверов, история
// stats и runtime.status обязаны лежать в data-dir: откат любого из трёх
// вызовов в runServe (conn.ServerLogs, stats.OpenHistory, startStatus) виден
// по файлам в каталоге конфига или по их отсутствию в data-dir.
func TestServeKeepsStateInDataDir(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("долгий сценарий: сборка бинарника и живой serve")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "mcprig")
	build := exec.Command("go", "build", "-o", bin, "./cmd/mcprig")
	build.Dir = ".."
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/mcprig: %v\n%s", err, b)
	}

	configDir := filepath.Join(dir, "config")
	dataDir := filepath.Join(dir, "data")
	for _, d := range []string{configDir, dataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	port := freePort(t)
	cfgPath := filepath.Join(configDir, "servers.json")
	body := fmt.Sprintf(`{"transport":{"type":"http","host":"127.0.0.1","port":%d,"path":"/mcp","authToken":"tkn"},
		"servers":[{"name":"logtest","transport":"stdio","command":["/bin/sh","-c","echo started >&2; sleep 30"],"enabled":true}]}`, port)
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// Каталог конфига только для чтения, как /config в контейнере. Под root
	// chmod запись не запрещает — откат ловится не здесь, а проверками ниже:
	// состояние обязано оказаться в data-dir, а не рядом с servers.json.
	if err := os.Chmod(configDir, 0o555); err != nil {
		t.Fatalf("chmod config: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0o755) })

	cmd := exec.Command(bin, "serve", "--config", cfgPath)
	cmd.Env = append(os.Environ(), "MCPRIG_DATA_DIR="+dataDir)
	stderr, err := os.Create(filepath.Join(dir, "serve.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		stderr.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_, _ = cmd.Process.Wait()
		stderr.Close()
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base)

	// История и статус — в data-dir. С read-only конфигом эти вызовы без
	// MCPRIG_DATA_DIR просто не смогли бы создать файлы в configDir.
	waitFor(t, 20*time.Second, "data runtime.status", func() bool {
		_, err := os.Stat(filepath.Join(dataDir, "runtime.status"))
		return err == nil
	})
	waitFor(t, 20*time.Second, "data stats", func() bool {
		_, err := os.Stat(filepath.Join(dataDir, "stats"))
		return err == nil
	})

	// tools/list взводит прогрев (internal/mcpserver/warm.go noteContact):
	// поднимается logtest, его stderr уходит в файл хвоста.
	c := &mcpClient{t: t, url: base + "/mcp", token: "tkn"}
	c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`)
	c.post(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)

	waitFor(t, 20*time.Second, "data serverlogs", func() bool {
		b, err := os.ReadFile(filepath.Join(dataDir, "serverlogs", "logtest.log"))
		return err == nil && strings.Contains(string(b), "started")
	})

	// Инвариант: в каталоге конфига ничего не появилось. Три проверки вместе
	// ловят откат каждого call site: stats/status при read-only конфиге просто
	// не создались бы, serverlogs — тоже; а под root, где chmod не мешает
	// записи, откат виден по этим файлам под configDir.
	entries, err := os.ReadDir(configDir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) != 1 || names[0] != "servers.json" {
		t.Errorf("в read-only каталоге конфига лишние файлы: %v", names)
	}
	for _, p := range []string{"stats", "runtime.status", "serverlogs"} {
		if _, err := os.Stat(filepath.Join(configDir, p)); err == nil {
			t.Errorf("состояние %q записано в каталог конфига, а не в MCPRIG_DATA_DIR", p)
		}
	}
}
