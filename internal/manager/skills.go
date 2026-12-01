package manager

import (
	"net/http"
	"path/filepath"
	"sort"
	"time"

	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/toollock"
)

// skillView — запись карантина скиллов набора. Hash — одобренный манифест,
// ApprovedHash — что прокси видел в последний раз: у changed они расходятся,
// и одобрение снимает расхождение.
type skillView struct {
	Server       string `json:"server"`
	Skill        string `json:"skill"`
	Hash         string `json:"hash"`
	ApprovedHash string `json:"approvedHash"`
	State        string `json:"state"`
}

func skillLockViews(lock toollock.SkillFile) []skillView {
	out := make([]skillView, 0, len(lock.Skills))
	for key, entry := range lock.Skills {
		server, skill := toollock.Split(key)
		view := skillView{Server: server, Skill: skill, Hash: entry.Hash, ApprovedHash: entry.Hash, State: "ok"}
		if entry.Seen != "" && entry.Seen != entry.Hash {
			view.Hash = entry.Seen
			view.State = "changed"
		}
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].Skill < out[j].Skill
	})
	return out
}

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
		Lock    []skillView              `json:"lock"`
	}{enabled, dir, summaries, errList, skillLockViews(toollock.ReadSkills(toollock.SkillsPath(m.rt.dataDir, id)))})
	return nil
}

// apiSetSkillsApprove одобряет текущий манифест: {server, skill} для одного
// скилла или {all: true} для всех изменившихся набора.
func (m *Manager) apiSetSkillsApprove(req *request) error {
	id := req.args[0]
	if m.store.Set(id) == nil {
		return notFound("набор " + id + " не найден")
	}
	var in struct {
		Server string `json:"server"`
		Skill  string `json:"skill"`
		All    bool   `json:"all"`
	}
	if err := decodeJSON(req.r, &in); err != nil {
		return badRequest("тело запроса: " + err.Error())
	}
	if !in.All && (in.Server == "" || in.Skill == "") {
		return badRequest("нужны server и skill или all: true")
	}

	path := toollock.SkillsPath(m.rt.dataDir, id)
	now := time.Now().UTC().Format(time.RFC3339)
	approved := make([]string, 0, 8)
	// Автор записи — всегда панель: CLI одобряет тем же маршрутом, и поле by
	// в теле не принимается, иначе одобрение выдаёт себя за чужое.
	err := toollock.UpdateSkills(path, func(lock *toollock.SkillFile) bool {
		dirty := false
		for key, entry := range lock.Skills {
			server, skill := toollock.Split(key)
			if !in.All && (server != in.Server || skill != in.Skill) {
				continue
			}
			approvedEntry, ok := toollock.Approve(entry, "panel", now)
			if !ok {
				continue
			}
			lock.Skills[key] = approvedEntry
			approved = append(approved, key)
			dirty = true
		}
		return dirty
	})
	if err != nil {
		return serverError("запись " + path + ": " + err.Error())
	}
	if !in.All && len(approved) == 0 {
		return conflict("нечего одобрять: " + in.Server + "/" + in.Skill + " не менялся или неизвестен")
	}
	sort.Strings(approved)
	// Ответ — фактическое состояние файла после записи: процесс набора мог
	// успеть заметить новое изменение, и тогда «одобрено» было бы неправдой.
	if len(approved) > 0 {
		final := toollock.ReadSkills(path).Skills
		kept := approved[:0]
		for _, key := range approved {
			if cur, ok := final[key]; ok && cur.Seen == "" {
				kept = append(kept, key)
			}
		}
		approved = kept
	}
	writeJSON(req.w, http.StatusOK, map[string]any{"approved": approved})
	return nil
}
