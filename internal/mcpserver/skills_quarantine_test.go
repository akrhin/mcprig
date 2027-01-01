package mcpserver

// Карантин манифестов downstream-скиллов: первая явка одобряется сама, смена
// манифеста у одобренного — стоп до одобрения человеком. Тесты без сети:
// менеджеру нужен только путь к skills.lock.json.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

// skillsQuarantineManager — менеджер с карантином и без апстримов: решение
// принимается по файлу, сеть не нужна.
func skillsQuarantineManager(t *testing.T) *Manager {
	t.Helper()
	return &Manager{LockPath: filepath.Join(t.TempDir(), "tools.lock.json")}
}

// skillManifest — манифест скилла name: description и digest SKILL.md вместе
// задают версию.
func skillManifest(name, desc string) downstream.SkillManifest {
	uri := "skill://downstream/" + name + "/" + skillFileName
	return downstream.SkillManifest{
		URI:         uri,
		Frontmatter: downstream.SkillFrontmatter{"name": name, "description": desc},
		Resources: []downstream.SkillResourceRef{
			{URI: uri, Digest: skillDigest([]byte(desc)), Size: len(desc)},
		},
	}
}

func skillVerdictFor(m *Manager, server string, man downstream.SkillManifest) skillVerdict {
	return m.skillQuarantine(context.Background(), server, []downstream.SkillManifest{man})[toollock.Key(server, man.Frontmatter.Name())]
}

func skillsEntry(t *testing.T, m *Manager, server, name string) toollock.Entry {
	t.Helper()
	return toollock.ReadSkills(m.skillsLockPath()).Skills[toollock.Key(server, name)]
}

// (a) Первая явка — первое доверие: скилл отдан, запись auto в файле рядом с
// tools.lock.json.
func TestSkillsQuarantineFirstSightAutoApproved(t *testing.T) {
	m := skillsQuarantineManager(t)
	man := skillManifest("alpha", "v1")
	if v := skillVerdictFor(m, "srv", man); !v.allowed || v.reason != "" {
		t.Fatalf("первая явка отбита: %+v", v)
	}
	want := filepath.Join(filepath.Dir(m.LockPath), "skills.lock.json")
	if got := m.skillsLockPath(); got != want {
		t.Fatalf("skillsLockPath: %q, ждали %q", got, want)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.ApprovedBy != "auto" || entry.Hash != toollock.SkillHash(lockSkill(man)) || entry.Seen != "" {
		t.Fatalf("автоодобрение не записано: %+v", entry)
	}
}

// (b) Смена описания или digest у одобренного скилла — отказ, и повторный
// вызов тоже отказ: Seen не становится одобренным.
func TestSkillsQuarantineChangedManifestRefused(t *testing.T) {
	t.Setenv("MCPRIG_SET", "main")
	cases := map[string]func(*downstream.SkillManifest){
		"description": func(man *downstream.SkillManifest) { man.Frontmatter["description"] = "v2" },
		"digest":      func(man *downstream.SkillManifest) { man.Resources[0].Digest = "other" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := skillsQuarantineManager(t)
			first := skillManifest("alpha", "v1")
			if v := skillVerdictFor(m, "srv", first); !v.allowed {
				t.Fatalf("первая явка отбита: %+v", v)
			}
			second := skillManifest("alpha", "v1")
			mutate(&second)
			v := skillVerdictFor(m, "srv", second)
			if v.allowed {
				t.Fatal("изменившийся скилл одобрен")
			}
			for _, want := range []string{
				"🚫 Скилл изменился и заблокирован карантином: srv/alpha",
				"одобрен ",
				"сейчас ",
				"Требуется одобрение оператором",
			} {
				if !strings.Contains(v.reason, want) {
					t.Fatalf("в отказе нет %q: %s", want, v.reason)
				}
			}
			if strings.Contains(v.reason, "mcprig approve") {
				t.Fatalf("в отказе осталась команда mcprig approve: %s", v.reason)
			}
			entry := skillsEntry(t, m, "srv", "alpha")
			if entry.Hash != toollock.SkillHash(lockSkill(first)) {
				t.Fatalf("одобренный хэш не сохранён: %+v", entry)
			}
			if entry.Seen != toollock.SkillHash(lockSkill(second)) {
				t.Fatalf("Seen не записан: %+v", entry)
			}
			if v := skillVerdictFor(m, "srv", second); v.allowed {
				t.Fatal("повторно одобрен без человека")
			}
		})
	}
}

// (c) Одобрение панелью снимает стоп: Hash становится текущим, Seen пуст.
func TestSkillsQuarantineApprovedManifestAllowed(t *testing.T) {
	m := skillsQuarantineManager(t)
	first := skillManifest("alpha", "v1")
	if v := skillVerdictFor(m, "srv", first); !v.allowed {
		t.Fatalf("первая явка отбита: %+v", v)
	}
	second := skillManifest("alpha", "v2")
	if v := skillVerdictFor(m, "srv", second); v.allowed {
		t.Fatal("изменившийся скилл одобрен")
	}
	err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		approved, ok := toollock.ApproveSkill(f.Skills[toollock.Key("srv", "alpha")], "panel", "2026-12-01T00:00:00Z")
		if !ok {
			return false
		}
		f.Skills[toollock.Key("srv", "alpha")] = approved
		return true
	})
	if err != nil {
		t.Fatalf("одобрение: %v", err)
	}
	if v := skillVerdictFor(m, "srv", second); !v.allowed {
		t.Fatalf("после одобрения скилл отбит: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.ApprovedBy != "panel" || entry.Seen != "" || entry.Hash != toollock.SkillHash(lockSkill(second)) {
		t.Fatalf("одобрение не сохранилось: %+v", entry)
	}
}

// (d) Битый skills.lock.json — отказ по всем манифестам, файл не переписан:
// неизвестный карантин не открывает скилл.
func TestSkillsQuarantineCorruptFileRefused(t *testing.T) {
	m := skillsQuarantineManager(t)
	path := m.skillsLockPath()
	const garbage = "{не json"
	if err := os.WriteFile(path, []byte(garbage), 0o600); err != nil {
		t.Fatalf("подготовка: %v", err)
	}
	man := skillManifest("alpha", "v1")
	v := skillVerdictFor(m, "srv", man)
	if v.allowed {
		t.Fatal("битый файл принят за пустой карантин")
	}
	for _, want := range []string{"🚫 Карантин неизвестен: skills.lock.json", "srv/alpha"} {
		if !strings.Contains(v.reason, want) {
			t.Fatalf("в отказе нет %q: %s", want, v.reason)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("файл: %v", err)
	}
	if string(raw) != garbage {
		t.Fatalf("битый файл перезаписан: %q", raw)
	}
}

// (e) Сервер откатил версию: хэш вернулся к одобренному — скилл снова отдан,
// пометка о смене снята, иначе --all одобрил бы хэш, которого больше нет.
func TestSkillsQuarantineRevertAllows(t *testing.T) {
	m := skillsQuarantineManager(t)
	v1 := skillManifest("alpha", "v1")
	if v := skillVerdictFor(m, "srv", v1); !v.allowed {
		t.Fatalf("первая явка отбита: %+v", v)
	}
	if v := skillVerdictFor(m, "srv", skillManifest("alpha", "v2")); v.allowed {
		t.Fatal("изменившийся скилл одобрен")
	}
	if v := skillVerdictFor(m, "srv", v1); !v.allowed {
		t.Fatalf("откат версии отбит: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Seen != "" || entry.Hash != toollock.SkillHash(lockSkill(v1)) {
		t.Fatalf("пометка о смене не снята: %+v", entry)
	}
}

// (f) Три пути видят один вердикт: смена манифеста убирает скилл из списка с
// причиной, а get и resources/read отказывают до одобрения. Файл общий для
// двух запусков — как перезапуск набора на диске.
func TestSkillsQuarantineAppliesToListGetRead(t *testing.T) {
	t.Setenv("MCPRIG_SET", "main")
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	uri := "skill://mcprig/west/alpha/" + skillFileName
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}

	first, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	first.LockPath = lock
	if got := listSkills(t, skillsClient(t, first.Server())); skillByURI(got, uri) == nil {
		t.Fatalf("первая явка не отдана: %+v", got)
	}

	changed := man
	changed.Frontmatter["description"] = "Alpha changed."
	second, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{changed}}, files: files,
	}})
	second.LockPath = lock
	cs := skillsClient(t, second.Server())

	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
		t.Fatalf("изменённый скилл попал в список: %+v", res.Skills)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || skipped[0].URI != man.URI || !strings.Contains(skipped[0].Reason, "Скилл изменился") {
		t.Fatalf("отказ не в _meta.skills: %+v", skipped)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err == nil || !strings.Contains(err.Error(), "Скилл изменился") {
		t.Fatalf("skills/get изменённого скилла не отбит: %v", err)
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil || !strings.Contains(err.Error(), "Скилл изменился") {
		t.Fatalf("чтение изменённого скилла не отбито: %v", err)
	}

	key := toollock.Key("west", "alpha")
	path := second.skillsLockPath()
	approved, ok := toollock.ApproveSkill(toollock.ReadSkills(path).Skills[key], "panel", "2026-12-01T00:00:00Z")
	if !ok {
		t.Fatalf("одобрять нечего: %+v", toollock.ReadSkills(path).Skills[key])
	}
	if err := toollock.UpdateSkills(path, func(f *toollock.SkillFile) bool {
		f.Skills[key] = approved
		return true
	}); err != nil {
		t.Fatalf("одобрение: %v", err)
	}

	if got := listSkills(t, cs); skillByURI(got, uri) == nil {
		t.Fatalf("после одобрения скилл не в списке: %+v", got)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err != nil {
		t.Fatalf("после одобрения skills/get отбит: %v", err)
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err != nil {
		t.Fatalf("после одобрения чтение отбито: %v", err)
	}
}

// (g) Смешанный список одного сервера: изменился один скилл — в списке нет
// только его, соседний одобренный отдан и читается. Обещание docs: «Only the
// changed skill is held».
func TestSkillsQuarantineMixedList(t *testing.T) {
	t.Setenv("MCPRIG_SET", "main")
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	cfg := &config.Config{Servers: exposedSkills("west")}
	stable, stableFiles := fakeSkill(t, "skill://west/stable", map[string][]byte{
		skillFileName: skillMarkdown("stable", "Stable v1."),
	})
	changing, changingFiles := fakeSkill(t, "skill://west/changing", map[string][]byte{
		skillFileName: skillMarkdown("changing", "Changing v1."),
	})
	files := make(map[string][]byte, len(stableFiles)+len(changingFiles))
	for uri, body := range stableFiles {
		files[uri] = body
	}
	for uri, body := range changingFiles {
		files[uri] = body
	}
	stableURI := "skill://mcprig/west/stable/" + skillFileName
	changingURI := "skill://mcprig/west/changing/" + skillFileName

	first, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{stable, changing}}, files: files,
	}})
	first.LockPath = lock
	got := listSkills(t, skillsClient(t, first.Server()))
	if skillByURI(got, stableURI) == nil || skillByURI(got, changingURI) == nil {
		t.Fatalf("первая явка не отдана: %+v", got)
	}

	changed := changing
	changed.Frontmatter["description"] = "Changing v2."
	second, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{stable, changed}}, files: files,
	}})
	second.LockPath = lock
	cs := skillsClient(t, second.Server())
	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), stableURI) == nil {
		t.Fatalf("одобренный сосед пропал из списка: %+v", res.Skills)
	}
	if skillByURI(entriesFromSDK(res.Skills), changingURI) != nil {
		t.Fatalf("изменённый скилл попал в список: %+v", res.Skills)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || skipped[0].URI != changing.URI || !strings.Contains(skipped[0].Reason, "Скилл изменился") {
		t.Fatalf("_meta.skills: %+v", skipped)
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: stableURI}); err != nil {
		t.Fatalf("чтение одобренного соседа отбито: %v", err)
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: changingURI}); err == nil || !strings.Contains(err.Error(), "Скилл изменился") {
		t.Fatalf("чтение изменённого скилла не отбито: %v", err)
	}
}

// writeLegacySkillLock пишет skills.lock.json старого формата: без version и
// hashVersion, как его оставил прежний бинарь. entries — ключ → hash.
func writeLegacySkillLock(t *testing.T, m *Manager, entries map[string]string) {
	t.Helper()
	skills := make(map[string]any, len(entries))
	for key, hash := range entries {
		skills[key] = map[string]any{
			"hash": hash, "approvedAt": "2026-11-01T09:00:00Z", "approvedBy": "auto",
		}
	}
	raw, err := json.Marshal(map[string]any{"skills": skills})
	if err != nil {
		t.Fatalf("подготовка lock: %v", err)
	}
	if err := os.WriteFile(m.skillsLockPath(), raw, 0o600); err != nil {
		t.Fatalf("запись lock: %v", err)
	}
}

// (h) Запись, одобренная прежним каноном, при первом появлении пересчитывается
// на v2 без pending: approvedAt/By сохраняются, Seen не появляется. Скилл,
// которого нет в живом списке, миграция не трогает.
func TestSkillsQuarantineMigratesV1LockWithoutPending(t *testing.T) {
	m := skillsQuarantineManager(t)
	man := skillManifest("alpha", "v1")
	other := skillManifest("other", "v1")
	writeLegacySkillLock(t, m, map[string]string{
		"srv/alpha": toollock.SkillHashV1(lockSkill(man)),
		"srv/other": toollock.SkillHashV1(lockSkill(other)),
	})

	if v := skillVerdictFor(m, "srv", man); !v.allowed || v.reason != "" {
		t.Fatalf("миграция старого одобрения подняла карантин: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Hash != toollock.SkillHash(lockSkill(man)) || entry.HashVersion != toollock.SkillLockVersion || entry.Seen != "" {
		t.Fatalf("запись не пересчитана на v2: %+v", entry)
	}
	if entry.ApprovedAt != "2026-11-01T09:00:00Z" || entry.ApprovedBy != "auto" {
		t.Fatalf("миграция потеряла прежнее одобрение: %+v", entry)
	}
	if got := skillsEntry(t, m, "srv", "other"); got.Hash != toollock.SkillHashV1(lockSkill(other)) || got.HashVersion != 0 {
		t.Fatalf("запись вне живого списка мигрирована: %+v", got)
	}
	f, err := toollock.ReadSkillsFile(m.skillsLockPath())
	if err != nil {
		t.Fatalf("файл после миграции: %v", err)
	}
	if f.Version != toollock.SkillLockVersion {
		t.Fatalf("version = %d, ждали %d", f.Version, toollock.SkillLockVersion)
	}
}

// (h2) Запись, одобренная панелью до первой явки после апгрейда, могла
// получить HashVersion=2 с Seen (и Hash) старого канона. Такой хэш совпадает
// с v1-каноном текущего манифеста: запись переписывается на v2 и отдаётся,
// а не поднимает pending заново.
func TestSkillsQuarantinePanelApprovedV1SeenMigrates(t *testing.T) {
	m := skillsQuarantineManager(t)
	man := skillManifest("alpha", "v1")
	v1 := toollock.SkillHashV1(lockSkill(man))
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		f.Skills[toollock.Key("srv", "alpha")] = toollock.Entry{
			Hash:        v1,
			HashVersion: toollock.SkillLockVersion,
			ApprovedAt:  "2026-12-01T00:00:00Z",
			ApprovedBy:  "panel",
		}
		return true
	}); err != nil {
		t.Fatalf("подготовка lock: %v", err)
	}

	if v := skillVerdictFor(m, "srv", man); !v.allowed || v.reason != "" {
		t.Fatalf("одобрение панелью старого Seen подняло карантин: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Hash != toollock.SkillHash(lockSkill(man)) || entry.HashVersion != toollock.SkillLockVersion || entry.Seen != "" {
		t.Fatalf("запись не пересчитана на v2: %+v", entry)
	}
	if entry.ApprovedBy != "panel" {
		t.Fatalf("миграция потеряла одобрение панели: %+v", entry)
	}
}

// (h3) Запись старого канона с pending-пометкой не одобряется сама: правка
// вне name/description не меняет v1-хэш, и миграция по одному v1-совпадению
// сняла бы Seen без человека.
func TestSkillsQuarantineLegacyPendingChangeNotAutoApproved(t *testing.T) {
	m := skillsQuarantineManager(t)
	current := skillManifest("alpha", "v1")
	changed := skillManifest("alpha", "v1")
	changed.Frontmatter["license"] = "MIT"
	curHash := toollock.SkillHashV1(lockSkill(current))
	seen := toollock.SkillHash(lockSkill(changed))
	writeLegacySkillLock(t, m, map[string]string{"srv/alpha": curHash})
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		e := f.Skills[toollock.Key("srv", "alpha")]
		e.Seen = seen
		f.Skills[toollock.Key("srv", "alpha")] = e
		return true
	}); err != nil {
		t.Fatalf("подготовка pending: %v", err)
	}

	if v := skillVerdictFor(m, "srv", changed); v.allowed || v.reason == "" {
		t.Fatalf("pending-пометка снята без человека: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Hash != curHash || entry.HashVersion != 0 || entry.Seen != seen {
		t.Fatalf("запись с pending изменена: %+v", entry)
	}
}

// (i) После миграции правка поля frontmatter вне name/description — новая
// версия: карантин отказывает, пока человек не одобрит; откат манифеста
// снимает пометку сам.
func TestSkillsQuarantineFrontmatterExtraFieldNeedsApproval(t *testing.T) {
	m := skillsQuarantineManager(t)
	man := skillManifest("alpha", "v1")
	writeLegacySkillLock(t, m, map[string]string{"srv/alpha": toollock.SkillHashV1(lockSkill(man))})
	if v := skillVerdictFor(m, "srv", man); !v.allowed {
		t.Fatalf("миграция старого одобрения отбита: %+v", v)
	}

	changed := skillManifest("alpha", "v1")
	changed.Frontmatter["license"] = "MIT"
	v := skillVerdictFor(m, "srv", changed)
	if v.allowed {
		t.Fatal("правка extra-поля frontmatter одобрена без человека")
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Hash != toollock.SkillHash(lockSkill(man)) ||
		entry.HashVersion != toollock.SkillLockVersion ||
		entry.Seen != toollock.SkillHash(lockSkill(changed)) {
		t.Fatalf("новая версия не записана в seen: %+v", entry)
	}
	if v := skillVerdictFor(m, "srv", changed); v.allowed {
		t.Fatal("повторное появление одобрено без человека")
	}

	if v := skillVerdictFor(m, "srv", man); !v.allowed {
		t.Fatalf("откат манифеста отбит: %+v", v)
	}
	if entry := skillsEntry(t, m, "srv", "alpha"); entry.Seen != "" {
		t.Fatalf("пометка о смене не снята откатом: %+v", entry)
	}
}

// (j) Старое одобрение, чей v1-хэш не совпадает с текущим манифестом, не
// мигрирует молча: запись остаётся прежней, карантин держится.
func TestSkillsQuarantineLegacyMismatchStaysPending(t *testing.T) {
	m := skillsQuarantineManager(t)
	current := skillManifest("alpha", "v2")
	stale := skillManifest("alpha", "v1")
	staleHash := toollock.SkillHashV1(lockSkill(stale))
	writeLegacySkillLock(t, m, map[string]string{"srv/alpha": staleHash})

	for i := 0; i < 2; i++ {
		if v := skillVerdictFor(m, "srv", current); v.allowed {
			t.Fatalf("проход %d: изменившийся скилл одобрен без человека", i+1)
		}
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.Hash != staleHash || entry.HashVersion != 0 {
		t.Fatalf("старое одобрение переписано без сверки: %+v", entry)
	}
	if entry.Seen != toollock.SkillHash(lockSkill(current)) {
		t.Fatalf("текущий манифест не записан в seen: %+v", entry)
	}
}

// (h4) Старый лок не хранил поля frontmatter вне name/description, поэтому
// совпадение v1-хэша не доказывает, что человек видел такое поле. Манифест с
// allowed-tools обязан уйти в pending, а не одобриться миграцией.
func TestSkillsQuarantineLegacyExtraFieldNotMigrated(t *testing.T) {
	m := skillsQuarantineManager(t)
	man := skillManifest("alpha", "v1")
	man.Frontmatter["allowed-tools"] = "Bash(*)"
	writeLegacySkillLock(t, m, map[string]string{"srv/alpha": toollock.SkillHashV1(lockSkill(man))})

	v := skillVerdictFor(m, "srv", man)
	if v.allowed || v.reason == "" {
		t.Fatalf("поле вне v1-канона одобрено миграцией: %+v", v)
	}
	entry := skillsEntry(t, m, "srv", "alpha")
	if entry.HashVersion != 0 || entry.Seen != toollock.SkillHash(lockSkill(man)) {
		t.Fatalf("ожидание одобрения не записано: %+v", entry)
	}
	if again := skillVerdictFor(m, "srv", man); again.allowed {
		t.Fatal("второй проход одобрил поле без человека")
	}
}
