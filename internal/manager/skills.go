package manager

import (
	"net/http"
	"path/filepath"

	"github.com/akrhin/mcprig/internal/mcpserver"
)

// apiSetSkills — read-only список скиллов набора: что процесс набора прочитает
// с диска при старте и reload. Тумблер живёт в PUT /api/sets/{id} телом
// {"skills":{"enabled":false}}: панель меняет тот же блок, что лежит в реестре.
func (m *Manager) apiSetSkills(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	enabled := set.Skills == nil || set.Skills.Enabled == nil || *set.Skills.Enabled
	dir := "skills"
	if set.Skills != nil && set.Skills.Dir != "" {
		dir = set.Skills.Dir
	}
	// Каталог читается и при выключенном блоке: панели нужно показать, что
	// лежит на диске, иначе тумблер выглядит как потеря содержимого.
	summaries, errs := mcpserver.LoadSkillsDir(filepath.Join(m.rt.dataDir, "sets", id, dir))
	if summaries == nil {
		summaries = []mcpserver.SkillSummary{}
	}
	errList := make([]string, 0, len(errs))
	for _, err := range errs {
		errList = append(errList, err.Error())
	}
	writeJSON(req.w, http.StatusOK, struct {
		Enabled bool                     `json:"enabled"`
		Dir     string                   `json:"dir"`
		Skills  []mcpserver.SkillSummary `json:"skills"`
		Errors  []string                 `json:"errors"`
	}{enabled, dir, summaries, errList})
	return nil
}
