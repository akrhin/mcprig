package mcpserver

import (
	"context"
	"fmt"
	"sort"

	"github.com/akrhin/mcprig/internal/config"
)

// LoadServerSkillsDir reads one server's skillsDir for the panel with the same
// reader the set process uses: both layouts (a parent of skill directories or a
// single SKILL.md in the directory) and the same validity rules. The panel needs
// this because the set's own inventory only lists what the set reads at start,
// and a server's directory may be relative to the set or live outside it.
// Tags and digests are not part of SkillSummary: the panel shows name,
// description, resources and size only.
func LoadServerSkillsDir(ctx context.Context, srv *config.Server) ([]SkillSummary, []error) {
	if srv == nil || srv.SkillsDir == "" {
		return nil, nil
	}
	// Панель и процесс набора — разные процессы, поэтому кэш берётся свой,
	// сырой: отпечаток каждого скилла проверяется на каждом чтении, TTL нет,
	// а неизменённые скиллы переиспользуются между запросами панели.
	prev, _ := cachedDirSkills(srv.Name, srv.SkillsDir)
	loads, capped, err := loadDirSkillsWith(ctx, srv.SkillsDir, srv.SetDir, prev)
	var errs []error
	if err != nil {
		errs = append(errs, err)
	} else {
		// Отменённое чтение — не наблюдение: половину каталога в кэш не кладём.
		if ctx.Err() == nil {
			storeDirSkills(srv.Name, srv.SkillsDir, dirSkillsSnapshot{loads: loads, capped: capped})
		}
		if capped {
			errs = append(errs, fmt.Errorf("skillsDir: больше %d скиллов, остальные не показаны", skillMaxServerSkills))
		}
	}
	out := make([]SkillSummary, 0, len(loads))
	for _, item := range loads {
		if item.err != nil {
			out = append(out, SkillSummary{Name: item.name, Error: item.err.Error()})
			continue
		}
		name := item.man.Frontmatter.Name()
		var size int64
		for _, r := range item.man.Resources {
			size += int64(r.Size)
		}
		out = append(out, SkillSummary{
			Name:        name,
			Description: item.man.Frontmatter.Description(),
			URI:         skillURIPrefix + srv.Name + "/" + name + "/" + skillFileName,
			Resources:   len(item.man.Resources),
			Size:        size,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, errs
}
