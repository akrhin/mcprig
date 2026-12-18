package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// waitFor polls cond: учёт и чистка идут в фоне процесса, срок — не точность.
func waitFor(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s: не дождались за %v", what, limit)
}

// TestStdioModeIsClientOwned is the install-mode gate: the client spawns
// `mcprig stdio`, speaks MCP over stdin/stdout, and needs no port or key.
func TestStdioModeIsClientOwned(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	dir := t.TempDir()
	fixture := filepath.Join(dir, "testmcp")
	bin := filepath.Join(dir, "mcprig")
	for src, out := range map[string]string{"../cmd/testmcp": fixture, "../cmd/mcprig": bin} {
		cmd := exec.Command("go", "build", "-o", out, src)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", src, err, b)
		}
	}

	cfg := filepath.Join(dir, "servers.json")
	body := fmt.Sprintf(`{"servers":[{"name":"fx","command":[%q]}]}`, fixture)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// Файл с истёкшим TTL: stdio обязан убрать его тем же свипом, что serve.
	state := filepath.Join(dir, "state")
	stale := filepath.Join(state, "tool-out", "stale.txt")
	if err := os.MkdirAll(filepath.Dir(stale), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "stdio", "--config", cfg)
	cmd.Env = append(os.Environ(), "MCPRIG_DATA_DIR="+filepath.Join(dir, "state"))
	cmd.Stderr = os.Stderr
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
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	write := func(v string) {
		if _, err := stdin.Write([]byte(v + "\n")); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	read := func(wantID float64) map[string]any {
		for sc.Scan() {
			var msg map[string]any
			if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
				continue
			}
			if id, ok := msg["id"].(float64); ok && id == wantID {
				return msg
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatalf("read: %v", err)
		}
		t.Fatalf("stdout closed before a reply to id %v", wantID)
		return nil
	}

	write(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`)
	if init := read(1); init["result"] == nil {
		t.Fatalf("initialize: %v", init)
	}
	write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	write(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)

	msg := read(2)
	result, _ := msg["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	if len(tools) != 10 {
		t.Fatalf("ожидалось 10 мета-тулов, получено %d: %v", len(tools), result)
	}

	// stdio ведёт историю вызовов, как и набор под serve: разрез по периодам
	// должен читаться с диска и у процесса, которого клиент запустил сам.
	write(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"invoke_command","arguments":{"server":"fx","command_name":"echo","parameters":{"text":"привет"}}}}`)
	call := read(3)
	if call["error"] != nil {
		t.Fatalf("invoke_command: %v", call["error"])
	}

	raw := filepath.Join(state, "stdio", "stats", "raw-"+time.Now().Format("2006-01-02")+".jsonl")
	waitFor(t, 5*time.Second, "история stdio", func() bool {
		b, err := os.ReadFile(raw)
		return err == nil && bytes.Contains(b, []byte(`"client":"stdio"`))
	})
	if b, _ := os.ReadFile(raw); !bytes.Contains(b, []byte(`"tool":"echo"`)) {
		t.Fatalf("в истории нет вызова echo: %s", b)
	}

	// tool-out чистится и в stdio-режиме.
	waitFor(t, 5*time.Second, "чистка tool-out", func() bool {
		_, err := os.Stat(stale)
		return errors.Is(err, fs.ErrNotExist)
	})
}
