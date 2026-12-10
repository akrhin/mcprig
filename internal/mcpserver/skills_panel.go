package mcpserver

import (
	"context"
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
	loads, _, err := loadDirSkillsWith(ctx, srv.SkillsDir, srv.SetDir, dirSkillsSnapshot{})
	if err != nil {
		return nil, []error{err}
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
	return out, nil
}
