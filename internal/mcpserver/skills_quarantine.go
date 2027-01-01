package mcpserver

// Карантин манифестов downstream-скиллов. Первое появление скилла прокси
// доверяет сам, а смена манифеста у уже одобренного — стоп до одобрения
// человеком: подменённый SKILL.md — это подменённая инструкция агенту. Один
// вердикт обслуживает skills/list, skills/get и resources/read, иначе список
// показывал бы то, чего чтение не отдаст.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

// skillQuarantineMessage — отказ MCP-клиенту без shell-команды для агента:
// одобрение скилла делает оператор в панели или владелец хоста (toollock.SkillMessage
// с командой остаётся для панели и CLI).
func skillQuarantineMessage(server, skill, approved, now string) string {
	return fmt.Sprintf("🚫 Скилл изменился и заблокирован карантином: %s/%s (одобрен %s, сейчас %s). Требуется одобрение оператором в панели управления или владельцем хоста — агенту не следует одобрять скилл самостоятельно через shell.",
		nameEscaper.Replace(server), nameEscaper.Replace(skill), toollock.Short(approved), toollock.Short(now))
}

// lockSkill переводит манифест в каноническую запись хэша. Frontmatter
// передаётся целиком: канон v2 хэширует все его поля, а name/description
// остаются для миграции записи, посчитанной старым каноном.
func lockSkill(man downstream.SkillManifest) toollock.Skill {
	s := toollock.Skill{
		URI:         man.URI,
		Name:        man.Frontmatter.Name(),
		Description: man.Frontmatter.Description(),
		Frontmatter: man.Frontmatter,
	}
	for _, r := range man.Resources {
		s.Resources = append(s.Resources, toollock.SkillResource{URI: r.URI, Digest: r.Digest, Size: r.Size})
	}
	return s
}

// v1FrontmatterOnly — манифест не содержит полей вне старого канона (uri,
// name, description, resources). Только тогда совпадение v1-хэша доказывает,
// что человек одобрил ровно это содержимое: остальные поля старый файл не
// хранил, и миграция не вправе их одобрить.
func v1FrontmatterOnly(fm downstream.SkillFrontmatter) bool {
	for field := range fm {
		if field != "name" && field != "description" {
			return false
		}
	}
	return true
}

// skillQuarantine сверяет манифесты сервера с одобренными за один проход:
// UpdateSkills пишет файл раз на сервер, а не на скилл. Первое появление
// одобряется само, смена — стоп, вернувшийся к одобренному хэш снимает пометку.
func (m *Manager) skillQuarantine(ctx context.Context, server string, mans []downstream.SkillManifest) map[string]skillVerdict {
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
	type check struct {
		key    string
		name   string
		hash   string // канон v2: весь frontmatter
		hash1  string // канон v1: нужен только для миграции записи
		v1Only bool   // frontmatter не выходит за поля v1-канона
	}
	checks := make([]check, 0, len(mans))
	for _, man := range mans {
		lock := lockSkill(man)
		checks = append(checks, check{
			key:    toollock.Key(server, man.Frontmatter.Name()),
			name:   man.Frontmatter.Name(),
			hash:   toollock.SkillHash(lock),
			hash1:  toollock.SkillHashV1(lock),
			v1Only: v1FrontmatterOnly(man.Frontmatter),
		})
	}
	// m.lockMu не держим: межпроцессный замок skills.lock.json ограничен
	// контекстом вызова, а общий lockMu на время ожидания замораживал бы
	// чтение карантина инструментов у всех вызовов.
	err := toollock.UpdateSkillsContext(ctx, path, func(f *toollock.SkillFile) bool {
		dirty := false
		for _, c := range checks {
			cur, seen := f.Skills[c.key]
			switch {
			case !seen:
				f.Skills[c.key] = toollock.Entry{
					Hash: c.hash, HashVersion: toollock.SkillLockVersion,
					ApprovedAt: now, ApprovedBy: "auto",
				}
				dirty = true
			case c.hash1 == cur.Hash && cur.Seen == "" && c.v1Only:
				// Сохранённый хэш совпал со старым каноном текущего
				// манифеста, и манифест не выходит за поля, которые
				// этот канон покрывал: одобрено ровно это содержимое,
				// каким бы каноном его ни посчитали. Сюда попадает и
				// Seen, посчитанный v1 и одобренный панелью уже после
				// апгрейда (ApproveSkill ставит HashVersion, но Seen
				// остался v1). Пересчитываем на v2 и снимаем Seen;
				// ApprovedAt/By сохраняются: это то же одобрение.
				// Pending Seen — не одобрение: v1-хэши сходятся и у
				// правки вне name/description, и такая запись ждёт
				// человека.
				cur.Hash, cur.HashVersion, cur.Seen = c.hash, toollock.SkillLockVersion, ""
				f.Skills[c.key] = cur
				dirty = true
			case c.hash1 == cur.Hash && cur.Seen == "":
				// v1-хэш сошёлся, но в манифесте есть поле, которого
				// старый канон не покрывал. Человек его не видел:
				// файл хранил только name/description/resources.
				// Поэтому не миграция, а pending — политика 0.9.5
				// требует одобрения любого нового поля frontmatter.
				cur.Seen = c.hash
				f.Skills[c.key] = cur
				dirty = true
			case cur.Hash == c.hash && cur.Seen != "":
				// Манифест вернулся к одобренному (человек откатил версию
				// сервера): пометка о смене снимается.
				cur.Seen = ""
				f.Skills[c.key] = cur
				dirty = true
			case cur.Hash != c.hash && cur.Seen != c.hash:
				// Hash у старой записи остаётся v1: человек одобрял именно
				// тот канон, и подменять его без сверки нельзя.
				cur.Seen = c.hash
				f.Skills[c.key] = cur
				dirty = true
			}
		}
		// Вердикт — по итоговому состоянию: одобрен ровно тот хэш, что сейчас.
		// Запись старого канона разрешена, только пока манифест сходится с её
		// v1-хэшем и pending нет: иначе HashVersion<2 пропустил бы изменённый
		// манифест или снял бы пометку о смене без человека.
		for _, c := range checks {
			cur := f.Skills[c.key]
			if cur.Hash == c.hash ||
				(cur.HashVersion < toollock.SkillLockVersion && c.hash1 == cur.Hash && cur.Seen == "" && c.v1Only) {
				out[c.key] = skillVerdict{allowed: true}
				continue
			}
			out[c.key] = skillVerdict{reason: skillQuarantineMessage(server, c.name, cur.Hash, c.hash)}
		}
		return dirty
	})
	if err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		// Отмена или дедлайн вызова — не поломка файла: не копим шум Error и
		// отдаём отказ по каждому манифесту, чтобы вызов завершился в срок.
		slog.Warn("карантин: ожидание skills.lock.json прервано", "path", path, "server", server, "err", err)
		for _, man := range mans {
			out[toollock.Key(server, man.Frontmatter.Name())] = skillVerdict{reason: fmt.Sprintf(
				"🚫 Карантин скилла не проверен вовремя: %s (%v) — скилл %s/%s отклонён", path, err, server, man.Frontmatter.Name())}
		}
		return out
	}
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
