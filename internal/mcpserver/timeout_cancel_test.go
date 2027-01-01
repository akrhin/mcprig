package mcpserver

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// runHungChild — сервер-фикстура с общим замком (как project lock serena):
// slow_op держит его 20 с и не слушает отмену, fast_op ждёт тот же замок.
func runHungChild() {
	var mu sync.Mutex
	srv := mcp.NewServer(&mcp.Implementation{Name: "hungmcp", Version: "0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "slow_op", Description: "Holds the project lock for 20s."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ slowIn) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			defer mu.Unlock()
			time.Sleep(20 * time.Second)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow done"}}}, nil, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "fast_op", Description: "Takes the project lock and answers."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ slowIn) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			defer mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fast"}}}, nil, nil
		})
	if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Таймаут вызова обязан сбросить сессию с зависшей задачей: иначе следующий
// лёгкий вызов уходит в тот же процесс и ждёт чужой замок.
func TestCallTimeoutDropsHungSession(t *testing.T) {
	if os.Getenv("HUNG_CHILD_TEST") == "1" {
		runHungChild()
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Servers: []*config.Server{{
		Name:      "hung",
		Enabled:   true,
		Transport: config.TransportStdio,
		Command:   []string{exe, "-test.run=TestCallTimeoutDropsHungSession$"},
		Env:       map[string]string{"HUNG_CHILD_TEST": "1"},
	}}}
	conn := &downstream.Connector{Version: "test", Env: downstream.EnvFor}
	m := New(cfg, "test", conn)
	defer m.Close()

	cs := clientFor(t, m.Server())

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "hung", "command_name": "slow_op", "timeoutMs": 1000,
	})
	elapsed := time.Since(start)
	if !res.IsError {
		t.Fatalf("slow_op прошёл успешно: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "таймаут вызова 1000 мс") {
		t.Fatalf("ошибка не про таймаут вызова: %q", text)
	}
	t.Logf("slow_op elapsed %s (limit 5s)", elapsed)
	if elapsed > 5*time.Second {
		t.Fatalf("slow_op держался %s", elapsed)
	}

	// Старый код оставлял зависший slow_op в сессии: fast_op ждал бы замок
	// до конца его 20-секундного сна и упёрся в свой timeoutMs.
	start = time.Now()
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "hung", "command_name": "fast_op", "timeoutMs": 5000,
	})
	elapsed = time.Since(start)
	if res.IsError {
		t.Fatalf("fast_op после таймаута не ответил: %s (elapsed %s)", resultText(t, res), elapsed)
	}
	if got := resultText(t, res); got != "fast" {
		t.Fatalf("fast_op = %q", got)
	}
	t.Logf("fast_op elapsed %s (limit 3s)", elapsed)
	if elapsed >= 3*time.Second {
		t.Fatalf("fast_op ждал зависшую сессию %s", elapsed)
	}
}
