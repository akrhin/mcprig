package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

// committedSkillCopyWrite — подмена skillCopyWrite, которая реально пишет
// файл, но на одном вызове возвращает CommittedError (rename прошёл, fsync
// каталога — нет): так проверяется, что уже заменённый файл не откатывают.
func committedSkillCopyWrite(t *testing.T, match string) *bool {
	t.Helper()
	old := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = old })
	hit := false
	skillCopyWrite = func(path string, data []byte) error {
		if err := old(path, data); err != nil {
			return err
		}
		if !hit && filepath.Base(path) == match {
			hit = true
			return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
		}
		return nil
	}
	return &hit
}

// Раунд 3: Committed-ошибка у dir-писателя (materializeSkillFromDir) не
// откатывает уже заменённый файл: копия v2 дописана, marker v2, loadCopy
// видит её, а возвращённая ошибка явно помечена committed/durability.
func TestPhase2SkillCopyDirCommittedErrorKeepsCopy(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	v1md := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1md, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	v1Hash := skillCopyMarkerAt(t, setDir, "tool", "alpha").Hash

	v2md := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v2md, map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approved := approveSkill(t, second, key)

	hit := committedSkillCopyWrite(t, skillFileName)
	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	loads, _, err := loadDirSkillsWith(context.Background(), dir, setDir, dirSkillsSnapshot{})
	if err != nil {
		t.Fatalf("loadDirSkillsWith: %v", err)
	}
	var load *dirSkillLoad
	for i := range loads {
		if loads[i].name == "alpha" {
			load = &loads[i]
			break
		}
	}
	if load == nil {
		t.Fatal("скилл alpha не найден в каталоге")
	}
	werr := third.materializeSkillFromDir(context.Background(), "tool", load.man, load.dir, nil)
	if !*hit {
		t.Fatal("committed-ошибка не инжектировалась на SKILL.md")
	}
	if werr == nil || !atomicfile.Committed(werr) || !strings.Contains(werr.Error(), "durability") ||
		!strings.Contains(werr.Error(), "копия записана") {
		t.Fatalf("ошибка = %v, want явную committed/durability-ошибку", werr)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v2md {
		t.Fatalf("SKILL.md = %d байт, want v2 (заменённый файл откатили)", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", "notes.txt")); got != "notes v2\n" {
		t.Fatalf("notes.txt = %q, want v2", got)
	}
	marker := skillCopyMarkerAt(t, setDir, "tool", "alpha")
	if marker.Hash == v1Hash || marker.Hash != approved.Hash {
		t.Fatalf("marker %q, want новый одобренный %q (не прежний %q)", marker.Hash, approved.Hash, v1Hash)
	}
	if _, ok := third.loadCopy("tool", "alpha", approved.Hash); !ok {
		t.Fatal("новая копия не читается после committed-ошибки")
	}
}

// Раунд 3: Committed-ошибка у extension-писателя (materializeSkill) тоже не
// откатывает файлы: копия v2 на диске, в логе явное предупреждение durability,
// а не «копия не записана».
func TestPhase2SkillCopyExtensionCommittedErrorKeepsCopy(t *testing.T) {
	v1md := skillMarkdown("alpha", "Alpha v1.")
	v1man, v1files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: v1md,
		"notes.txt":   []byte("notes v1\n"),
	})
	v2md := skillMarkdown("alpha", "Alpha v2.")
	v2man, v2files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: v2md,
		"notes.txt":   []byte("notes v2\n"),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	key := toollock.Key("west", "alpha")

	m1, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v1man}}, files: v1files,
	}})
	listSkills(t, skillsClient(t, m1.Server()))
	v1Hash := skillCopyMarkerAt(t, setDir, "west", "alpha").Hash

	m2, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	listSkills(t, skillsClient(t, m2.Server()))
	approved := approveSkill(t, m2, key)

	hit := committedSkillCopyWrite(t, skillFileName)
	m3, logs := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	listSkills(t, skillsClient(t, m3.Server()))

	if !*hit {
		t.Fatal("committed-ошибка не инжектировалась на SKILL.md")
	}
	gotLog := logs.String()
	if !strings.Contains(gotLog, "копия записана, но durability не подтверждена") ||
		!strings.Contains(gotLog, "fsync каталога: injected") {
		t.Fatalf("в логе нет явного предупреждения durability: %s", gotLog)
	}
	if strings.Contains(gotLog, "копия не записана") {
		t.Fatalf("committed-запись залогирована как отказ: %s", gotLog)
	}
	if got := skillCopyRead(t, setDir, "west", "alpha", skillFileName); !bytes.Equal(got, v2md) {
		t.Fatalf("SKILL.md = %d байт, want v2 (заменённый файл откатили)", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "west", "alpha", "notes.txt")); got != "notes v2\n" {
		t.Fatalf("notes.txt = %q, want v2", got)
	}
	marker := skillCopyMarkerAt(t, setDir, "west", "alpha")
	if marker.Hash == v1Hash || marker.Hash != approved.Hash {
		t.Fatalf("marker %q, want новый одобренный %q (не прежний %q)", marker.Hash, approved.Hash, v1Hash)
	}
	if _, ok := m3.loadCopy("west", "alpha", approved.Hash); !ok {
		t.Fatal("новая копия не читается после committed-ошибки")
	}
}

// Committed-ошибка dir-писателя в обычном пути списка: вызывающий логирует
// «копия записана, но durability не подтверждена», а не «копия не обновлена».
func TestPhase2SkillCopyDirCallerLogsDurability(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v1."),
		map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."),
		map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approveSkill(t, second, key)

	hit := committedSkillCopyWrite(t, skillFileName)
	third, logs := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, third.Server()))
	if !*hit {
		t.Fatal("committed-ошибка не инжектировалась на SKILL.md")
	}
	gotLog := logs.String()
	if !strings.Contains(gotLog, "skill tool/alpha: копия записана, но durability не подтверждена: fsync каталога: injected") {
		t.Fatalf("в логе нет предупреждения durability от вызывающего: %s", gotLog)
	}
	if strings.Contains(gotLog, "копия не обновлена") {
		t.Fatalf("committed-запись залогирована как «копия не обновлена»: %s", gotLog)
	}
}

// Откат после настоящей ошибки записи, чьё восстановление прежнего файла само
// получило committed-ошибку: файл восстановлен на диске, в логе предупреждение
// durability, а не «не восстановлена». Настоящая запись notes.txt успела лечь
// на диск до падения marker, поэтому откат обязан убрать её (cleanup written).
func TestPhase2SkillCopyRollbackCommittedRestoreWarns(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	// У v1 только SKILL.md: откат пишет один файл, ветка committed детерминирована.
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v1 {
		t.Fatalf("SKILL.md v1 до обновления = %q", got)
	}
	writeSkill(t, dir, "alpha", v2, map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approveSkill(t, second, key)

	old := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = old })
	calls := 0
	skillCopyWrite = func(path string, data []byte) error {
		calls++
		switch calls {
		case 1, 2: // SKILL.md v2, затем notes.txt v2 реально пишутся на диск
			return old(path, data)
		case 3: // marker v2 падает до rename — запускает откат
			return errors.New("запись маркера прервана: injected")
		case 4: // восстановление SKILL.md v1: файл заменён, fsync не подтверждён
			if err := old(path, data); err != nil {
				return err
			}
			return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
		default:
			return old(path, data)
		}
	}
	third, logs := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, third.Server()))
	if calls != 4 {
		t.Fatalf("skillCopyWrite вызван %d раз, ожидалось 4 (SKILL v2, notes v2, маркер v2, откат SKILL v1)", calls)
	}
	gotLog := logs.String()
	if !strings.Contains(gotLog, "прежняя копия восстановлена, но durability не подтверждена: fsync каталога: injected") {
		t.Fatalf("в логе нет предупреждения durability при откате: %s", gotLog)
	}
	if strings.Contains(gotLog, "прежняя копия не восстановлена") {
		t.Fatalf("committed-откат залогирован как «не восстановлена»: %s", gotLog)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v1 {
		t.Fatalf("SKILL.md после отката = %q, want v1", got)
	}
	if _, err := os.Stat(filepath.Join(setDir, skillCopyDir, "tool", "alpha", "notes.txt")); !os.IsNotExist(err) {
		t.Fatalf("notes.txt оборванной копии остался: %v", err)
	}
}
