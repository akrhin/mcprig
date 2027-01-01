package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/platform"
)

// H5: a busy tools.lock.json cannot make invoke_command hang forever. The
// caller's timeout aborts the lock wait, the call returns timeout, upstream is
// never invoked, and after the lock is released the SAME manager recovers.
func TestP6InvokeCommandBusyLockHonoursTimeout(t *testing.T) {
	var calls atomic.Int32
	m := p6SingleToolManager(t, objectSchema(map[string]any{}), func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	cs := clientFor(t, m.Server())

	fh, err := os.OpenFile(m.LockPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.LockFile(fh); err != nil {
		_ = fh.Close()
		t.Fatalf("hold lock: %v", err)
	}
	release := func() {
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
	}

	started := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{}, "timeoutMs": 1000,
	})
	elapsed := time.Since(started)
	if !res.IsError {
		t.Fatalf("busy lock must fail the call, got ok: %s", resultText(t, res))
	}
	if elapsed > 3*time.Second {
		t.Fatalf("busy lock wait took %v for timeoutMs=1000", elapsed)
	}
	if text := resultText(t, res); !strings.Contains(text, "таймаут") {
		t.Fatalf("busy lock timeout must surface as таймаут: %s", text)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("upstream called %d times without the required lock update", got)
	}

	release()
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{}, "timeoutMs": 3000,
	})
	if res.IsError {
		t.Fatalf("after lock release invoke must succeed: %s", resultText(t, res))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("upstream calls = %d, want 1", got)
	}
	if _, err := os.Stat(m.LockPath); err != nil {
		t.Fatalf("lock file not written after recovery: %v", err)
	}
}
