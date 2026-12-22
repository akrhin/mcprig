package mcpserver

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// skillsRetryManager dials the failing owner first and the healthy one after
// withSession drops the broken session mid-pagination.
func skillsRetryManager(t *testing.T, failing, working *skillUpstream) *Manager {
	t.Helper()
	failSess := failing.session(t)
	workSess := working.session(t)
	m := New(&config.Config{Servers: exposedSkills("west")}, "test", nil)
	var (
		mu    sync.Mutex
		dials int
	)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		mu.Lock()
		defer mu.Unlock()
		dials++
		if dials == 1 {
			return failSess, nil
		}
		return workSess, nil
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// TestSkillsListRetryRebuildsState: after a dropped session mid-pagination the
// repeated attempt must not see the first attempt's entries, seen set or kept
// manifests: no duplicate skips, no mixed lists, exactly the owner's skills.
func TestSkillsListRetryRebuildsState(t *testing.T) {
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	beta, betaFiles := fakeSkill(t, "skill://west/beta", map[string][]byte{
		skillFileName: skillMarkdown("beta", "Beta."),
	})
	files := map[string][]byte{}
	for k, v := range alphaFiles {
		files[k] = v
	}
	for k, v := range betaFiles {
		files[k] = v
	}
	pages := [][]downstream.SkillManifest{{alpha}, {beta}}
	m := skillsRetryManager(t,
		&skillUpstream{pages: pages, files: files, dropCursor: true},
		&skillUpstream{pages: pages, files: files})

	res := listResult(t, skillsClient(t, m.Server()))
	var got []string
	for _, e := range entriesFromSDK(res.Skills) {
		if strings.HasPrefix(e.URI, "skill://mcprig/west/") {
			got = append(got, e.URI)
		}
	}
	sort.Strings(got)
	want := []string{
		"skill://mcprig/west/alpha/SKILL.md",
		"skill://mcprig/west/beta/SKILL.md",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("после реконнекта skills/list = %v, хотим %v", got, want)
	}
	if problems := metaSkills(t, res); len(problems.Skipped) != 0 || len(problems.Errors) != 0 {
		t.Fatalf("после реконнекта накопились skipped/errors: %+v", problems)
	}
}
