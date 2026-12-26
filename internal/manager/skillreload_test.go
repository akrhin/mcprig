package manager

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/toollock"
)

// Серия одобрений подряд даёт один reload на набор; разные наборы не склеиваются.
func TestReloadDebouncerCoalesces(t *testing.T) {
	var mu sync.Mutex
	var runs []string
	d := newReloadDebouncer(30*time.Millisecond, func(id string) {
		mu.Lock()
		runs = append(runs, id)
		mu.Unlock()
	})
	t.Cleanup(d.close)

	snapshot := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), runs...)
	}

	for range 3 {
		d.trigger("a")
	}
	d.trigger("b")

	deadline := time.Now().Add(3 * time.Second)
	for len(snapshot()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got := snapshot()
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("runs = %v, want [a b]", got)
	}

	// После close таймер не стреляет, trigger игнорируется.
	d.close()
	d.trigger("c")
	time.Sleep(80 * time.Millisecond)
	if slices.Contains(snapshot(), "c") {
		t.Fatal("reload сработал после close")
	}
}

// Одобрение скилла на остановленном наборе не шлёт reload и не планирует
// отложенную перезагрузку: применять некуда, набор прочитает каталог при
// следующем старте. Повторное одобрение того же (409) ничего не пишет.
func TestSkillsApproveStoppedSetDoesNotReload(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "quar", "alpha")

	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v1", Frontmatter: map[string]any{"name": "sk", "description": "v1"}})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v2", Frontmatter: map[string]any{"name": "sk", "description": "v2"}})
	if err := toollock.WriteSkills(toollock.SkillsPath(e.dir, id), toollock.SkillFile{Skills: map[string]toollock.Entry{
		"alpha/sk": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}

	runs := make(chan string, 4)
	e.m.skillReloader.run = func(id string) { runs <- id }

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve",
		map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	resp := decode[struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}](t, w)
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", resp.Approved)
	}
	if resp.ReloadError != "" {
		t.Fatalf("остановленный набор получил reloadError: %q", resp.ReloadError)
	}
	select {
	case got := <-runs:
		t.Fatalf("approve остановленного набора запланировал перезагрузку %q", got)
	case <-time.After(2 * skillReloadDelay):
	}

	// Повторное одобрение того же — 409, и второго reload быть не должно.
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve",
		map[string]any{"server": "alpha", "skill": "sk"}), http.StatusConflict)
	select {
	case got := <-runs:
		t.Fatalf("повторное одобрение запланировало reload %q", got)
	case <-time.After(2 * skillReloadDelay):
	}
}
