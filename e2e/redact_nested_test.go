package e2e

// Secret scrubbing on the real exec path: a stdio fixture returns the secret in
// text and in structuredContent at several depths. Both the answer the client
// receives and the tool-out dump must carry `***` only.
//
//	go test ./e2e -run TestInvokeCommandMasksNestedStructuredSecret -v

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestInvokeCommandMasksNestedStructuredSecret(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	const secret = "nested-e2e-secret-value"
	dir := t.TempDir()
	fixture := filepath.Join(dir, "leakmcp")
	bin := filepath.Join(dir, "mcprig")
	for src, out := range map[string]string{"./e2e/fixtures/leakmcp": fixture, "./cmd/mcprig": bin} {
		cmd := exec.Command("go", "build", "-o", out, src)
		cmd.Dir = ".."
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", src, err, b)
		}
	}

	port := freePort(t)
	cfg := filepath.Join(dir, "servers.json")
	nestedWriteJSON(t, cfg, map[string]any{
		"transport": map[string]any{
			"type": "http", "host": "127.0.0.1", "port": port, "path": "/mcp", "authToken": "tkn",
		},
		"servers": []any{
			map[string]any{"name": "leak", "command": []string{fixture}, "env": map[string]string{"LEAK_SECRET": secret}},
		},
	})
	proxy := exec.Command(bin, "-config", cfg)
	proxy.Env = nestedEnv(map[string]string{"MCPRIG_DATA_DIR": filepath.Join(dir, "data")})
	proxy.Stderr = os.Stderr
	if err := proxy.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = proxy.Process.Signal(syscall.SIGTERM)
		_, _ = proxy.Process.Wait()
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base)
	c := &mcpClient{t: t, url: base + "/mcp", token: "tkn"}
	c.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`)

	// Без усечения structuredContent доходит до клиента целиком — проверяем
	// весь ответ, а не только текстовую часть.
	whole := c.callToolRaw("invoke_command", map[string]any{"server": "leak", "command_name": "leak"})
	assertNoSecret(t, whole, secret)

	// Маленький cap заставляет прокси записать полный ответ в tool-out.
	cut := c.callToolRaw("invoke_command", map[string]any{
		"server": "leak", "command_name": "leak", "maxBytes": 1024,
	})
	assertNoSecret(t, cut, secret)

	dumpDir := filepath.Join(dir, "data", "tool-out")
	entries, err := os.ReadDir(dumpDir)
	if err != nil {
		t.Fatalf("каталог выгрузки tool-out не читается: %v", err)
	}
	// Считаем только выгрузки .txt: .owner — служебный sidecar, каталоги пропускаем.
	dumps := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		dumps++
		data, err := os.ReadFile(filepath.Join(dumpDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		assertNoSecret(t, string(data), secret)
	}
	if dumps == 0 {
		t.Fatalf("выгрузка tool-out не создана: %d записей в %s", len(entries), dumpDir)
	}
}

// callToolRaw returns the whole tools/call answer as JSON, not only its text
// content: a nested structuredContent leak hides outside it.
func (c *mcpClient) callToolRaw(name string, args map[string]any) string {
	c.t.Helper()
	res := c.post(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":%q,"arguments":%s}}`,
		name, mustJSON(args)))
	raw, err := json.Marshal(res)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(raw)
}

func assertNoSecret(t *testing.T, payload, secret string) {
	t.Helper()
	if strings.Contains(payload, secret) {
		t.Fatalf("секрет утёк: %s", payload)
	}
	if !strings.Contains(payload, "***") {
		t.Fatalf("в ответе нет маски: %s", payload)
	}
}
