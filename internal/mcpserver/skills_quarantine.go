package mcpserver

// Карантин манифестов downstream-скиллов. Первое появление скилла прокси
// доверяет сам, а смена манифеста у уже одобренного — стоп до одобрения
// человеком: подменённый SKILL.md — это подменённая инструкция агенту. Один
// вердикт обслуживает skills/list, skills/get и resources/read, иначе список
// показывал бы то, чего чтение не отдаст.

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

// skillsLockPath — <каталог набора>/skills.lock.json, рядом с tools.lock.json.
// Пустой LockPath — карантина нет: у ручного serve/stdio негде хранить одобрения.
func (m *Manager) skillsLockPath() string {
	if m.LockPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(m.LockPath), "skills.lock.json")
}

// skillVerdict — решение по одному скиллу; reason заполняется только у отказа.
type skillVerdict struct {
	allowed bool
	reason  string
}

// lockSkill переводит манифест в каноническую запись хэша.
func lockSkill(man downstream.SkillManifest) toollock.Skill {
	s := toollock.Skill{
		URI:         man.URI,
		Name:        man.Frontmatter.Name(),
		Description: man.Frontmatter.Description(),
	}
	for _, r := range man.Resources {
		s.Resources = append(s.Resources, toollock.SkillResource{URI: r.URI, Digest: r.Digest, Size: r.Size})
	}
	return s
}

// skillQuarantine сверяет манифесты сервера с одобренными за один проход:
// UpdateSkills пишет файл раз на сервер, а не на скилл. Первое появление
// одобряется само, смена — стоп, вернувшийся к одобренному хэш снимает пометку.
func (m *Manager) skillQuarantine(server string, mans []downstream.SkillManifest) map[string]skillVerdict {
	out := make(map[string]skillVerdict, len(mans))
	if len(mans) == 0 {
		return out
	}
	path := m.skillsLockPath()
	if path == "" {
		for _, man := range mans {
			out[toollock.Key(server, man.Frontmatter.Name())] = skillVerdict{allowed: true}
		}
		return out
	}
	now := time.Now().UTC().Format(time.RFC3339)
	setID := os.Getenv("MCPRIG_SET")
	type check struct {
		key  string
		name string
		hash string
	}
	checks := make([]check, 0, len(mans))
	for _, man := range mans {
		checks = append(checks, check{
			key:  toollock.Key(server, man.Frontmatter.Name()),
			name: man.Frontmatter.Name(),
			hash: toollock.SkillHash(lockSkill(man)),
		})
	}
	m.lockMu.Lock()
	err := toollock.UpdateSkills(path, func(f *toollock.SkillFile) bool {
		dirty := false
		for _, c := range checks {
			cur, seen := f.Skills[c.key]
			switch {
			case !seen:
				f.Skills[c.key] = toollock.Entry{Hash: c.hash, ApprovedAt: now, ApprovedBy: "auto"}
				dirty = true
			case cur.Hash == c.hash && cur.Seen != "":
				// Манифест вернулся к одобренному (человек откатил версию
				// сервера): пометка о смене снимается.
				cur.Seen = ""
				f.Skills[c.key] = cur
				dirty = true
			case cur.Hash != c.hash && cur.Seen != c.hash:
				cur.Seen = c.hash
				f.Skills[c.key] = cur
				dirty = true
			}
		}
		// Вердикт — по итоговому состоянию: одобрен ровно тот хэш, что сейчас.
		for _, c := range checks {
			cur := f.Skills[c.key]
			if cur.Hash == c.hash {
				out[c.key] = skillVerdict{allowed: true}
				continue
			}
			out[c.key] = skillVerdict{reason: toollock.SkillMessage(server, c.name, cur.Hash, c.hash, setID)}
		}
		return dirty
	})
	m.lockMu.Unlock()
	if err != nil {
		// Битый или не записавшийся файл значит «одобрений нет»: решение брать
		// неоткуда, и каждый манифест отклоняется. Лог один на вызов, а не на
		// скилл.
		slog.Error("карантин: skills.lock.json не обновлён — скиллы отклоняются", "path", path, "server", server, "err", err)
		for _, man := range mans {
			out[toollock.Key(server, man.Frontmatter.Name())] = skillVerdict{reason: fmt.Sprintf(
				"🚫 Карантин неизвестен: skills.lock.json (%v) — скилл %s/%s отклонён", err, server, man.Frontmatter.Name())}
		}
	}
	return out
}
