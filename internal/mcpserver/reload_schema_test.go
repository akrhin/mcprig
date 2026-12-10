package mcpserver

import (
	"slices"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// Added server joins lazily with an empty tool cache, so the schema counter
// skips it until someone reads its catalog. The reload must warm that catalog
// itself; otherwise the panel's TOOLS count stays stale after adding a server.
func TestReloadWarmsAdded(t *testing.T) {
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, new(int32), 0)
	m.PrewarmOnContact = true
	rec := stats.NewRecorder("test", 0)
	m.Stats = rec
	defer m.Close()

	cs := clientFor(t, m.Server())
	call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	if got := rec.Snapshot().Schema; got == nil || got.Tools != 3 {
		t.Fatalf("schema after alpha = %+v, want tools 3", got)
	}

	res := m.Reload(&config.Config{Servers: []*config.Server{stdio("alpha"), stdio("beta")}})
	if !slices.Contains(res.Applied, "added:beta") {
		t.Fatalf("Applied = %v, want added:beta", res.Applied)
	}
	waitTools(t, rec, 6, res.Applied)

	res = m.Reload(&config.Config{Servers: []*config.Server{stdio("alpha")}})
	if !slices.Contains(res.Applied, "removed:beta") {
		t.Fatalf("Applied = %v, want removed:beta", res.Applied)
	}
	if got := rec.Snapshot().Schema; got == nil || got.Tools != 3 {
		t.Fatalf("schema after beta removed = %+v, want tools 3", got)
	}
}

func waitTools(t *testing.T, rec *stats.Recorder, want int, applied []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := rec.Snapshot().Schema
		if got != nil && got.Tools == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tools = %+v, want %d (Applied %v)", got, want, applied)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
