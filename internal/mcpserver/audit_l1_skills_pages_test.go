package mcpserver

import (
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

// auditPagesSkills spreads total skills one per page so the downstream list
// needs total pages to reach the last one.
func auditPagesSkills(t *testing.T, total int) ([][]downstream.SkillManifest, map[string][]byte) {
	t.Helper()
	pages := make([][]downstream.SkillManifest, total)
	files := map[string][]byte{}
	for i := 0; i < total; i++ {
		name := fmt.Sprintf("s%02d", i)
		man, served := fakeSkill(t, "skill://west/"+name, map[string][]byte{
			skillFileName: skillMarkdown(name, "Skill "+name+"."),
		})
		pages[i] = []downstream.SkillManifest{man}
		for k, v := range served {
			files[k] = v
		}
	}
	return pages, files
}

// The owner's skills/list is cut at maxPages: the partial list must say so
// instead of looking complete.
func TestSkillsListMarksPageLimitTruncation(t *testing.T) {
	pages, files := auditPagesSkills(t, maxPages+1)
	m, _ := skillsTestManager(t, &config.Config{Servers: exposedSkills("west")},
		map[string]*skillUpstream{"west": {pages: pages, files: files}})
	res := listResult(t, skillsClient(t, m.Server()))

	var reasons []string
	for _, skip := range metaSkills(t, res).Skipped {
		if skip.Server == "west" && strings.Contains(skip.Reason, "pages skills/list") {
			reasons = append(reasons, skip.Reason)
		}
	}
	if len(reasons) != 1 {
		t.Fatalf("после %d страниц нет маркера неполноты: skipped=%+v", maxPages, metaSkills(t, res).Skipped)
	}
	if !strings.Contains(reasons[0], fmt.Sprint(maxPages)) {
		t.Fatalf("маркер не называет лимит страниц: %q", reasons[0])
	}
}

// A skill past the page limit must fail with the incompleteness reason, not
// look absent: "not found" would be a lie about the owner's catalog.
func TestSkillsGetReportsPageLimitTruncation(t *testing.T) {
	pages, files := auditPagesSkills(t, maxPages+1)
	m, _ := skillsTestManager(t, &config.Config{Servers: exposedSkills("west")},
		map[string]*skillUpstream{"west": {pages: pages, files: files}})
	cs := skillsClient(t, m.Server())

	_, err := skills.Get(t.Context(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/s20/SKILL.md"})
	if err == nil {
		t.Fatal("скилл за лимитом страниц получен без ошибки")
	}
	if !strings.Contains(err.Error(), "неполон") || !strings.Contains(err.Error(), fmt.Sprint(maxPages)) {
		t.Fatalf("ожидалась причина неполноты после %d страниц: %v", maxPages, err)
	}
}
