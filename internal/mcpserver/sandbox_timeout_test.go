package mcpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/sandbox"
	"github.com/akrhin/mcprig/internal/stats"
)

type slowIn struct {
	Text string `json:"text,omitempty"`
}

// runSlowChild — сервер-фикстура: один инструмент спит дольше timeoutSec.
func runSlowChild() {
	srv := mcp.NewServer(&mcp.Implementation{Name: "slowmcp", Version: "0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "sleep", Description: "Sleeps for 12s."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ slowIn) (*mcp.CallToolResult, any, error) {
			select {
			case <-time.After(12 * time.Second):
			case <-ctx.Done():
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "проснулся"}}}, nil, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "echo", Description: "Echo."},
		func(_ context.Context, _ *mcp.CallToolRequest, in slowIn) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Text}}}, nil, nil
		})
	if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// timeoutSec обязан обрывать вызов, отличать свой дедлайн от родительского и
// сбрасывать сессию: иначе первый же зависший вызов залипает навсегда.
func TestSandboxCallTimeout(t *testing.T) {
	if os.Getenv("SLOW_CHILD_TEST") == "1" {
		runSlowChild()
	}
	if err := sandbox.Probe(); err != nil {
		t.Skipf("песочница недоступна: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Servers: []*config.Server{{
		Name:      "slow",
		Enabled:   true,
		Transport: config.TransportStdio,
		Command:   []string{exe, "-test.run=TestSandboxCallTimeout$"},
		Env:       map[string]string{"SLOW_CHILD_TEST": "1"},
		// Тестовый бинарь лежит в /tmp/go-buildNNN: без привязки его каталога
		// bwrap не найдёт exec (это же подтверждает, что изоляция применилась).
		Sandbox: &config.Sandbox{Mode: config.SandboxModeBwrap, MemoryMb: 4096, TimeoutSec: 1,
			RO: append(append([]string{}, config.DefaultSandboxRO...), filepath.Dir(exe))},
	}}}
	conn := &downstream.Connector{Version: "test", Env: downstream.EnvFor}
	m := New(cfg, "test", conn)
	defer m.Close()

	e := m.find("slow")
	if e == nil {
		t.Fatal("нет записи сервера")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	_, err = m.callTool(ctx, e, &mcp.CallToolParams{Name: "sleep"})
	if err == nil {
		t.Fatal("вызов не оборван по timeoutSec")
	}
	if !strings.Contains(err.Error(), "таймаут 1s (песочница)") {
		t.Fatalf("ошибка не про свой таймаут: %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%%w потерян: %v", err)
	}
	// Порог с запасом на spawn bwrap под -race и нагрузкой; фикстура спит
	// 12 с, поэтому пропуск таймаута ловит и err выше, и этот порог.
	elapsed := time.Since(start)
	t.Logf("sleep call elapsed %s (limit %s)", elapsed, 8*time.Second)
	if elapsed > 8*time.Second {
		t.Fatalf("вызов держался %s", elapsed)
	}

	// Сессия сброшена: следующий вызов поднимает новый процесс и отвечает.
	res, err := m.callTool(ctx, e, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "жив"}})
	if err != nil {
		t.Fatalf("после таймаута сессия не переехала: %v", err)
	}
	if res == nil || len(res.Content) == 0 {
		t.Fatalf("пустой ответ: %+v", res)
	}

	// Тот же предел через invoke_command: вызывающий обязан отдать точный текст
	// песочницы, а не назвать общий предел запроса, и записать исход в журнал.
	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 0)
	rec.SetHistory(hist)
	m.Stats = rec

	cs := clientFor(t, m.Server())
	res = call(t, cs, "invoke_command", map[string]any{"server": "slow", "command_name": "sleep"})
	if !res.IsError {
		t.Fatalf("вызов через invoke_command прошёл успешно: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "песочница") || !strings.Contains(text, "1s") {
		t.Fatalf("invoke_command потерял предел песочницы: %q", text)
	}
	if strings.Contains(text, "таймаут вызова") {
		t.Fatalf("invoke_command назвал предел запроса вместо песочницы: %q", text)
	}

	if err := hist.Close(); err != nil {
		t.Fatalf("Close history: %v", err)
	}
	lines := rawHistory(t, dir)
	if len(lines) != 1 || !lines[0].Failed || !strings.Contains(lines[0].Err, "песочница") {
		t.Fatalf("журнал = %+v", lines)
	}
}
