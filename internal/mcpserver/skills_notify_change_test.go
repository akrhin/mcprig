package mcpserver

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

func waitSkillNotify(t *testing.T, changed <-chan struct{}) {
	t.Helper()
	select {
	case <-changed:
	case <-time.After(3 * time.Second):
		t.Fatal("клиент не получил notifications/resources/list_changed за 3 с")
	}
}

func expectNoSkillNotify(t *testing.T, changed <-chan struct{}, d time.Duration) {
	t.Helper()
	select {
	case <-changed:
		t.Fatal("лишнее notifications/resources/list_changed")
	case <-time.After(d):
	}
}

func drainSkillNotify(changed <-chan struct{}) {
	for {
		select {
		case <-changed:
		default:
			return
		}
	}
}

// A reload with an unchanged visible snapshot must stay silent; the first
// real own change also proves the client subscription works.
func TestSkillsReloadUnchangedDoesNotNotify(t *testing.T) {
	setDir := t.TempDir()
	skills := filepath.Join(setDir, "skills")
	writeSkill(t, skills, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	_, changed := skillsClientNotify(t, m.Server())

	deadline := time.Now().Add(3 * time.Second)
	subscribed := false
	for i := 0; time.Now().Before(deadline) && !subscribed; i++ {
		writeSkill(t, skills, "alpha", skillMarkdownString("alpha", fmt.Sprintf("Alpha %d.", i)), nil)
		if res := m.Reload(&config.Config{}); res.Err != "" {
			t.Fatalf("Reload: %+v", res)
		}
		select {
		case <-changed:
			subscribed = true
		case <-time.After(30 * time.Millisecond):
		}
	}
	if !subscribed {
		t.Fatal("клиент не получил list_changed на реальное изменение за 3 с")
	}
	time.Sleep(50 * time.Millisecond)
	drainSkillNotify(changed)

	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload unchanged: %+v", res)
	}
	expectNoSkillNotify(t, changed, 150*time.Millisecond)
}

// An unchanged reload with a downstream server configured must not notify
// either: there is no visible skill change.
func TestSkillsReloadUnchangedDownstreamDoesNotNotify(t *testing.T) {
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	cfgA := &config.Config{Servers: exposedSkills("west")}
	cfgB := &config.Config{Servers: exposedSkills("west", "east")}
	m, _ := skillsTestManager(t, cfgA, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs, changed := skillsClientNotify(t, m.Server())
	if got := entriesFromSDK(listResult(t, cs).Skills); len(got) == 0 {
		t.Fatal("downstream-скилл не попал в список")
	}

	// Confirm the subscription is live with a real downstream config change
	// (toggling the set of skill-exposing servers), retrying until the listen
	// stream is open.
	deadline := time.Now().Add(3 * time.Second)
	live := false
	for i := 0; time.Now().Before(deadline) && !live; i++ {
		next := cfgB
		if i%2 == 1 {
			next = cfgA
		}
		if res := m.Reload(next); res.Err != "" {
			t.Fatalf("Reload: %+v", res)
		}
		select {
		case <-changed:
			live = true
		case <-time.After(30 * time.Millisecond):
		}
	}
	if !live {
		t.Fatal("клиент не получил list_changed на смену downstream-конфига за 3 с")
	}
	time.Sleep(50 * time.Millisecond)
	drainSkillNotify(changed)

	if res := m.Reload(m.config()); res.Err != "" {
		t.Fatalf("Reload settle: %+v", res)
	}
	time.Sleep(50 * time.Millisecond)
	drainSkillNotify(changed)
	m.reloadSkills(m.cfgSkills())
	expectNoSkillNotify(t, changed, 150*time.Millisecond)
}

// Changing own skills sends exactly one notification: the SDK's debounced
// AddResource/RemoveResources path, not a duplicate manual one.
func TestSkillsReloadOwnChangeNotifiesOnce(t *testing.T) {
	setDir := t.TempDir()
	skills := filepath.Join(setDir, "skills")
	writeSkill(t, skills, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	_, changed := skillsClientNotify(t, m.Server())

	deadline := time.Now().Add(3 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		writeSkill(t, skills, "alpha", skillMarkdownString("alpha", fmt.Sprintf("Alpha %d.", i)), nil)
		if res := m.Reload(&config.Config{}); res.Err != "" {
			t.Fatalf("Reload: %+v", res)
		}
		select {
		case <-changed:
			expectNoSkillNotify(t, changed, 150*time.Millisecond)
			return
		case <-time.After(30 * time.Millisecond):
		}
	}
	t.Fatal("клиент не получил notifications/resources/list_changed за 3 с")
}

// Downstream skills are not own resources: a changed skillsDir or a quarantine
// verdict change after approve must still notify, and an unchanged reload must
// stay silent.
func TestSkillsReloadDownstreamAndVerdictNotify(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v1."), nil)
	setDir := t.TempDir()
	cfg := &config.Config{Servers: []*config.Server{diskServer("tool", dir)}}
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	m.LockPath = filepath.Join(setDir, "tools.lock.json")
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return nil, fmt.Errorf("сервер с skillsDir не должен подниматься: %s", srv.Name)
	}
	cs, changed := skillsClientNotify(t, m.Server())
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	if e := skillByURI(listSkills(t, cs), uri); e == nil {
		t.Fatal("downstream-скилл не попал в список")
	}

	// The first list itself created the lock and the copy: an immediate reload
	// with the same state is not a visible change.
	m.reloadSkills(m.cfgSkills())
	expectNoSkillNotify(t, changed, 100*time.Millisecond)
	drainSkillNotify(changed)

	// There is no own-resource change here: only the downstream skillsDir tree
	// and later the quarantine record change.
	deadline := time.Now().Add(3 * time.Second)
	notified := false
	for i := 0; time.Now().Before(deadline) && !notified; i++ {
		writeSkill(t, dir, "alpha", skillMarkdownString("alpha", fmt.Sprintf("Alpha v2.%d.", i)), nil)
		m.reloadSkills(m.cfgSkills())
		select {
		case <-changed:
			notified = true
		case <-time.After(30 * time.Millisecond):
		}
	}
	if !notified {
		t.Fatal("клиент не получил list_changed на изменение downstream-скилла за 3 с")
	}
	expectNoSkillNotify(t, changed, 100*time.Millisecond)

	// The list records Seen for the changed manifest; approve then flips the
	// verdict in skills.lock.json — a reload must announce that too.
	if e := skillByURI(listSkills(t, cs), uri); e == nil {
		t.Fatal("downstream-скилл пропал после смены манифеста")
	}
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		key := toollock.Key("tool", "alpha")
		approved, ok := toollock.ApproveSkill(f.Skills[key], "panel", "2026-12-16T00:00:00Z")
		if !ok {
			return false
		}
		f.Skills[key] = approved
		return true
	}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	m.reloadSkills(m.cfgSkills())
	waitSkillNotify(t, changed)
	expectNoSkillNotify(t, changed, 100*time.Millisecond)

	// A repeated reload with the same state stays silent.
	m.reloadSkills(m.cfgSkills())
	expectNoSkillNotify(t, changed, 100*time.Millisecond)
}

// Concurrent skills/list and reload on a settled snapshot must not produce a
// spurious list_changed, and the race detector must see no shared-state race
// between the observed dir signatures and the reload baseline.
func TestSkillsConcurrentListReloadNoSpuriousNotify(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v1."), nil)
	setDir := t.TempDir()
	cfg := &config.Config{Servers: []*config.Server{diskServer("tool", dir)}}
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	m.LockPath = filepath.Join(setDir, "tools.lock.json")
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return nil, fmt.Errorf("сервер с skillsDir не должен подниматься: %s", srv.Name)
	}
	cs, changed := skillsClientNotify(t, m.Server())
	// The first list creates the lock and the copy; settle the baseline.
	if e := skillByURI(listSkills(t, cs), "skill://mcprig/tool/alpha/SKILL.md"); e == nil {
		t.Fatal("downstream-скилл не попал в список")
	}
	if res := m.Reload(m.config()); res.Err != "" {
		t.Fatalf("Reload settle: %+v", res)
	}
	time.Sleep(50 * time.Millisecond)
	drainSkillNotify(changed)

	const rounds = 20
	errs := make(chan error, rounds)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			seq := nextSkillObsSeq()
			_, obs, err := m.skillsListObserved(context.Background(), m.skillSnapshot(), "")
			if err != nil {
				errs <- err
				return
			}
			m.refreshSkillDownstreamSig(seq, obs)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			m.reloadSkills(m.cfgSkills())
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("skills/list: %v", err)
	}
	expectNoSkillNotify(t, changed, 200*time.Millisecond)

	// The baseline after the concurrent phase is still the settled snapshot.
	m.reloadSkills(m.cfgSkills())
	expectNoSkillNotify(t, changed, 150*time.Millisecond)
}

// A config change that moves the downstream skills snapshot — global and
// server permissions, profiles, key profiles, explicit server secrets — must
// change the signature and notify clients (arbiter #9).
func TestSkillsReloadDownstreamConfigChangesNotify(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	cases := []struct {
		name string
		mut  func(*config.Config) *config.Config
	}{
		{
			name: "global permissions",
			mut: func(c *config.Config) *config.Config {
				c.Permissions = &config.Permissions{Default: config.PermissionDeny}
				return c
			},
		},
		{
			name: "profiles",
			mut: func(c *config.Config) *config.Config {
				c.Profiles = map[string]*config.Profile{"reader": {Deny: []string{"*write"}}}
				return c
			},
		},
		{
			name: "key profiles",
			mut: func(c *config.Config) *config.Config {
				c.Transport.KeyProfiles = map[string]string{"abc123": "reader"}
				return c
			},
		},
		{
			name: "server permissions",
			mut: func(c *config.Config) *config.Config {
				c.Servers[0].Permissions = &config.Permissions{Default: config.PermissionDeny}
				return c
			},
		},
		{
			name: "server secrets",
			mut: func(c *config.Config) *config.Config {
				c.Servers[0].Env = map[string]string{"API_TOKEN": "secret-value-1234"}
				return c
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := func() *config.Config {
				return &config.Config{
					Servers:   []*config.Server{diskServer("tool", dir)},
					Transport: &config.HTTPTransport{},
				}
			}
			m := New(base(), "test", nil)
			t.Cleanup(func() { _ = m.Close() })
			m.SetDir = t.TempDir()
			m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
				return nil, fmt.Errorf("сервер с skillsDir не должен подниматься: %s", srv.Name)
			}
			cs, changed := skillsClientNotify(t, m.Server())
			if e := skillByURI(listSkills(t, cs), "skill://mcprig/tool/alpha/SKILL.md"); e == nil {
				t.Fatal("downstream-скилл не попал в список")
			}
			if res := m.Reload(base()); res.Err != "" {
				t.Fatalf("Reload settle: %+v", res)
			}
			time.Sleep(50 * time.Millisecond)
			drainSkillNotify(changed)

			deadline := time.Now().Add(3 * time.Second)
			notified := false
			for i := 0; time.Now().Before(deadline) && !notified; i++ {
				next := tc.mut(base())
				if i%2 == 1 {
					next = base()
				}
				if res := m.Reload(next); res.Err != "" {
					t.Fatalf("Reload: %+v", res)
				}
				select {
				case <-changed:
					notified = true
				case <-time.After(30 * time.Millisecond):
				}
			}
			if !notified {
				t.Fatal("клиент не получил list_changed на смену конфига скиллов за 3 с")
			}
			// Settle on the mutated config and make sure a repeated reload with
			// the same visible snapshot stays silent.
			if res := m.Reload(tc.mut(base())); res.Err != "" {
				t.Fatalf("Reload mutated: %+v", res)
			}
			time.Sleep(50 * time.Millisecond)
			drainSkillNotify(changed)
			if res := m.Reload(tc.mut(base())); res.Err != "" {
				t.Fatalf("Reload mutated again: %+v", res)
			}
			expectNoSkillNotify(t, changed, 150*time.Millisecond)
		})
	}
}
