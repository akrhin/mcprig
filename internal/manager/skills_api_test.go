package manager

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

// Блок skills реестра доходит до servers.json набора: процесс читает каталог
// скиллов, а не теряет его при пересборке конфига.
func TestBuildSetConfigCarriesSkills(t *testing.T) {
	off := false
	set := &registry.Set{
		ID: "sk", Port: 9101, Token: "tok-active", Servers: []string{"a"},
		Skills: &config.Skills{Enabled: &off, Dir: "own/skills"},
	}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	path, err := WriteSetConfig(t.TempDir(), set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Skills == nil || cfg.Skills.Enabled == nil || *cfg.Skills.Enabled || cfg.Skills.Dir != "own/skills" {
		t.Fatalf("набор не прочитал блок skills: %+v", cfg.Skills)
	}
}

type skillsView struct {
	Enabled bool        `json:"enabled"`
	Dir     string      `json:"dir"`
	Skills  []skillRow  `json:"skills"`
	Counts  skillCounts `json:"counts"`
	Errors  []string    `json:"errors"`
	Lock    []skillView `json:"lock"`
}

func skillRowNamed(rows []skillRow, name string) *skillRow {
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i]
		}
	}
	return nil
}

// Панельный эндпоинт — read-only снимок каталога; тумблер — обычная правка
// набора телом {"skills":{"enabled":false}}.
// Ошибка чтения каталога скиллов не выдаёт абсолютный путь каталога данных:
// наружу уходит путь внутри набора, как у хвоста лога сервера.
func TestSetSkillsErrorsHideDataDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "sk")
	setDir := filepath.Join(e.dir, "sets", id)
	// Каталог набора — обычный файл: OpenRoot падает ENOTDIR, а не ENOENT,
	// поэтому ошибка доходит до ответа.
	if err := os.RemoveAll(setDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(setDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setDir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 {
		t.Fatalf("ожидалась одна ошибка чтения, got %+v", got.Errors)
	}
	if strings.Contains(got.Errors[0], e.dir) {
		t.Fatalf("абсолютный путь каталога данных в errors: %q", got.Errors[0])
	}
	if !strings.Contains(got.Errors[0], filepath.Join("sets", id, "skills")) {
		t.Fatalf("ошибка потеряла путь внутри набора: %q", got.Errors[0])
	}
}

func TestSetSkillsEndpointAndPatch(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "sk", "fake")

	skillDir := filepath.Join(e.dir, "sets", id, "skills", "alpha")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	skill := "---\nname: alpha\ndescription: \"Alpha skill.\"\n---\n# alpha\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skill), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
	status(t, w, http.StatusOK)
	got := decode[skillsView](t, w)
	if !got.Enabled || got.Dir != "skills" {
		t.Fatalf("skills view = %+v, want enabled with default dir", got)
	}
	if len(got.Errors) != 0 {
		t.Fatalf("errors = %v", got.Errors)
	}
	// Вшитые идут в том же списке, но с происхождением и без права правки.
	embedded := skillRowNamed(got.Skills, "mcprig-usage")
	if embedded == nil || embedded.Origin != skillOriginEmbedded || embedded.Editable {
		t.Fatalf("вшитый скилл в инвентаре: %+v", got.Skills)
	}
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Error != "" || alpha.Origin != skillOriginSet || !alpha.Editable {
		t.Fatalf("скилл каталога: %+v", alpha)
	}
	if alpha.URI != "skill://mcprig/alpha/SKILL.md" || alpha.Resources != 1 {
		t.Fatalf("skill summary = %+v", alpha)
	}
	embeddedRows := 0
	for _, row := range got.Skills {
		if row.Origin == skillOriginEmbedded {
			embeddedRows++
		}
	}
	if got.Counts.Embedded != embeddedRows || embeddedRows == 0 ||
		got.Counts.Dir != 1 || got.Counts.Downstream != 0 {
		t.Fatalf("счётчики = %+v, вшитых строк %d", got.Counts, embeddedRows)
	}

	// Тумблер: выключено — панель видит false, каталог всё ещё перечислен.
	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{
		"skills": map[string]any{"enabled": false},
	})
	status(t, w, http.StatusOK)
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Enabled || skillRowNamed(got.Skills, "alpha") == nil || got.Counts.Dir != 1 {
		t.Fatalf("после выключения = %+v", got)
	}
	// /api/state отдаёт тот же блок: панель рисует тумблер по нему.
	state := decode[struct {
		Sets []struct {
			ID     string         `json:"id"`
			Skills *config.Skills `json:"skills"`
		} `json:"sets"`
	}](t, e.do(t, http.MethodGet, "/api/state", nil))
	var found bool
	for _, set := range state.Sets {
		if set.ID != id {
			continue
		}
		found = true
		// PublicSet отдаёт блок как он сохранён: пустой Dir значит умолчание,
		// панель подставляет "skills" тем же правилом, что и набор.
		if set.Skills == nil || set.Skills.Enabled == nil || *set.Skills.Enabled {
			t.Fatalf("state.skills = %+v", set.Skills)
		}
	}
	if !found {
		t.Fatal("набора нет в /api/state")
	}

	// null снимает блок: снова включено с каталогом по умолчанию.
	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"skills": nil})
	status(t, w, http.StatusOK)
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if !got.Enabled || got.Dir != "skills" {
		t.Fatalf("после снятия блока = %+v", got)
	}

	// Неизвестный набор — 404, а не пустой список.
	status(t, e.do(t, http.MethodGet, "/api/sets/nope/skills", nil), http.StatusNotFound)
}

// Отсутствующий каталог скиллов — не ошибка и не скилл: dir=0, вшитые
// остаются в инвентаре, и доверие к ним не смешивается с карантином.
func TestSetSkillsMissingDirCounts(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "nodir", "fake")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Counts.Embedded == 0 || got.Counts.Embedded != len(got.Skills) ||
		got.Counts.Dir != 0 || got.Counts.Downstream != 0 {
		t.Fatalf("счётчики без каталога = %+v, строк %d", got.Counts, len(got.Skills))
	}
	if len(got.Errors) != 0 {
		t.Fatalf("отсутствующий каталог дал ошибки: %v", got.Errors)
	}
	for _, row := range got.Skills {
		if row.Origin != skillOriginEmbedded || row.Editable {
			t.Fatalf("без каталога в списке не только вшитые: %+v", row)
		}
	}
}

func writeSkillFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Каталог с именем вшитого скилла заменяет его в инвентаре: строка остаётся
// одна, origin=set, а счётчик вшитых уменьшается ровно на единицу.
func TestSetSkillsDirOverridesEmbedded(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "override", "fake")

	base := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if base.Counts.Embedded == 0 {
		t.Fatal("во вшитом наборе нет скиллов: проверять нечего")
	}
	writeSkillFile(t, filepath.Join(e.dir, "sets", id, "skills", "mcprig-usage"),
		"---\nname: mcprig-usage\ndescription: \"Local override.\"\n---\n# local\n")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Counts.Embedded != base.Counts.Embedded-1 || got.Counts.Dir != 1 {
		t.Fatalf("счётчики перекрытия = %+v, было %+v", got.Counts, base.Counts)
	}
	rows := 0
	for _, row := range got.Skills {
		if row.Name != "mcprig-usage" {
			continue
		}
		rows++
		if row.Origin != skillOriginSet || !row.Editable || row.Error != "" {
			t.Fatalf("строка перекрытия = %+v", row)
		}
	}
	if rows != 1 {
		t.Fatalf("строк mcprig-usage = %d, want 1: %+v", rows, got.Skills)
	}
}

// Невалидная запись каталога не считается скиллом и не заменяет вшитый:
// вшитая строка остаётся, ошибка видна, dir не растёт. Имя каталога при этом
// может совпадать с вшитым — перекрывает только валидный манифест.
func TestSetSkillsInvalidDirEntries(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "broken", "fake")

	base := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if base.Counts.Embedded == 0 {
		t.Fatal("во вшитом наборе нет скиллов: проверять нечего")
	}
	bad := "---\nname: not-the-directory\ndescription: \"broken.\"\n---\n# broken\n"
	writeSkillFile(t, filepath.Join(e.dir, "sets", id, "skills", "broken"), bad)
	writeSkillFile(t, filepath.Join(e.dir, "sets", id, "skills", "mcprig-usage"), bad)

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Counts.Embedded != base.Counts.Embedded || got.Counts.Dir != 0 {
		t.Fatalf("невалидный каталог попал в счётчики: %+v, было %+v", got.Counts, base.Counts)
	}
	if len(got.Errors) != 0 {
		t.Fatalf("ошибки уровня каталога = %v", got.Errors)
	}
	var embeddedOK, invalidNamed, brokenErr int
	for _, row := range got.Skills {
		switch {
		case row.Name == "mcprig-usage" && row.Origin == skillOriginEmbedded && row.Error == "":
			embeddedOK++
		case row.Name == "mcprig-usage" && row.Origin == skillOriginSet && row.Error != "":
			invalidNamed++
		case row.Name == "broken" && row.Error != "":
			brokenErr++
		}
	}
	if embeddedOK != 1 || invalidNamed != 1 || brokenErr != 1 {
		t.Fatalf("вшитая строка=%d, битая mcprig-usage=%d, битая broken=%d: %+v",
			embeddedOK, invalidNamed, brokenErr, got.Skills)
	}
}

// Карантин скиллов на панели: lock показывает расхождение, approve одобряет
// текущий манифест одного скилла или все изменившиеся.
func TestSetSkillsLockAndApprove(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "quar", "alpha")

	// Записей нет — lock: [], а не null: панель различает «пусто» и «не пришло».
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
	status(t, w, http.StatusOK)
	if body := w.Body.String(); !strings.Contains(body, `"lock":[]`) {
		t.Fatalf("пустой lock не []: %s", body)
	}
	empty := decode[skillsView](t, w)
	// Каталога скиллов нет: вшитые считаются, dir — ноль, ошибок нет.
	if empty.Counts.Embedded == 0 || empty.Counts.Embedded != len(empty.Skills) ||
		empty.Counts.Dir != 0 || empty.Counts.Downstream != 0 {
		t.Fatalf("счётчики пустого набора = %+v, строк %d", empty.Counts, len(empty.Skills))
	}
	if len(empty.Errors) != 0 {
		t.Fatalf("пустой набор дал ошибки каталога: %v", empty.Errors)
	}

	path := toollock.SkillsPath(e.dir, id)
	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v1", Frontmatter: map[string]any{"name": "sk", "description": "v1"}})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v2", Frontmatter: map[string]any{"name": "sk", "description": "v2"}})
	stable := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/ok/SKILL.md", Name: "ok", Description: "same", Frontmatter: map[string]any{"name": "ok", "description": "same"}})
	// Одобренный манифест alpha/sk материализован: marker с hash v1 и именем
	// манифеста рядом с каталогом копии. У beta/ok копии нет — она ещё живая.
	copyDir := filepath.Join(e.dir, "sets", id, "skills-downstream", "alpha")
	if err := os.MkdirAll(filepath.Join(copyDir, "sk"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker := func(hash, name string) {
		t.Helper()
		body := `{"hash":"` + hash + `","manifest":{"frontmatter":{"name":"` + name + `"}}}`
		if err := os.WriteFile(filepath.Join(copyDir, "sk.mcprig.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marker(v1, "sk")
	write := func(skills map[string]toollock.Entry) {
		t.Helper()
		if err := toollock.WriteSkills(path, toollock.SkillFile{Skills: skills}); err != nil {
			t.Fatalf("запись карантина: %v", err)
		}
	}
	write(map[string]toollock.Entry{
		"beta/ok":  {Hash: stable, ApprovedBy: "auto"},
		"alpha/sk": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	})

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
	status(t, w, http.StatusOK)
	list := decode[skillsView](t, w)
	if len(list.Lock) != 2 || list.Lock[0].Server != "alpha" || list.Lock[0].Skill != "sk" {
		t.Fatalf("lock не отсортирован: %+v", list.Lock)
	}
	if got := list.Lock[0]; got.State != "changed" || got.Hash != v2 || got.ApprovedHash != v1 ||
		got.Origin != skillOriginCopy || !got.Pending {
		t.Fatalf("изменившийся скилл с копией: %+v", got)
	}
	if got := list.Lock[1]; got.State != "ok" || got.Hash != stable || got.ApprovedHash != stable ||
		got.Origin != skillOriginLive || got.Pending {
		t.Fatalf("неизменившийся скилл без копии: %+v", got)
	}
	if list.Counts.Downstream != 2 {
		t.Fatalf("downstream = %d, want 2", list.Counts.Downstream)
	}
	// Счётчики карантина: один скилл ждёт одобрения, второй одобрен.
	if list.Counts.Pending != 1 || list.Counts.Approved != 1 {
		t.Fatalf("pending/approved = %d/%d, want 1/1", list.Counts.Pending, list.Counts.Approved)
	}

	// Подменённый marker — не копия: имя манифеста или hash не сходятся.
	marker(v1, "evil")
	list = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got := list.Lock[0]; got.Origin != skillOriginLive || !got.Pending {
		t.Fatalf("marker с чужим именем = %+v", got)
	}
	marker("deadbeef", "sk")
	list = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got := list.Lock[0]; got.Origin != skillOriginLive || !got.Pending {
		t.Fatalf("marker с чужим hash = %+v", got)
	}

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	approved := decode[struct {
		Approved []string `json:"approved"`
	}](t, w)
	if len(approved.Approved) != 1 || approved.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", approved.Approved)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Hash != v2 || got.Seen != "" || got.ApprovedBy != "panel" ||
		got.HashVersion != toollock.SkillLockVersion {
		t.Fatalf("одобрение не записано: %+v", got)
	}

	// Повторное одобрение того же — 409: «одобрено» без записи обмануло бы.
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve",
		map[string]any{"server": "alpha", "skill": "sk"}), http.StatusConflict)

	// all одобряет всё изменившееся и отвечает ключами по порядку.
	write(map[string]toollock.Entry{
		"beta/ok":  {Hash: stable, Seen: v2, ApprovedBy: "auto"},
		"alpha/sk": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	})
	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"all": true})
	status(t, w, http.StatusOK)
	approved = decode[struct {
		Approved []string `json:"approved"`
	}](t, w)
	if len(approved.Approved) != 2 || approved.Approved[0] != "alpha/sk" || approved.Approved[1] != "beta/ok" {
		t.Fatalf("all одобрил не то: %+v", approved.Approved)
	}
	if got := toollock.ReadSkills(path).Skills["beta/ok"]; got.Hash != v2 || got.Seen != "" {
		t.Fatalf("all не записал beta/ok: %+v", got)
	}

	// Тело без пары и без all — 400; неизвестный набор — 404.
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{}), http.StatusBadRequest)
	status(t, e.do(t, http.MethodPost, "/api/sets/nope/skills/approve",
		map[string]any{"server": "alpha", "skill": "sk"}), http.StatusNotFound)
}

// pruneLock чистит и skills.lock.json: одобрение сервера, которого в наборе
// больше нет, не должно переживать пересборку конфига.
func TestWriteSetConfigPrunesSkillLock(t *testing.T) {
	dir := t.TempDir()
	path := toollock.SkillsPath(dir, "sk")
	if err := toollock.WriteSkills(path, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"a/x": {Hash: "h1", ApprovedBy: "auto"},
		"b/y": {Hash: "h2", ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	if _, err := WriteSetConfig(dir, "sk", []byte(`{"servers":[{"name":"a"}]}`)); err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	got := toollock.ReadSkills(path).Skills
	if _, ok := got["a/x"]; !ok {
		t.Fatalf("запись оставшегося сервера потеряна: %+v", got)
	}
	if _, ok := got["b/y"]; ok {
		t.Fatalf("запись ушедшего сервера не удалена: %+v", got)
	}
}

// Одобрение одной цели не задевает соседнюю changed-запись: один клик не
// снимает карантин со всего набора.
func TestSetSkillsApproveSingleLeavesOthers(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "scoped", "alpha")

	path := toollock.SkillsPath(e.dir, id)
	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://x/a/SKILL.md", Name: "a", Description: "v1", Frontmatter: map[string]any{"name": "a", "description": "v1"}})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://x/a/SKILL.md", Name: "a", Description: "v2", Frontmatter: map[string]any{"name": "a", "description": "v2"}})
	b2 := toollock.SkillHash(toollock.Skill{URI: "skill://x/b/SKILL.md", Name: "b", Description: "v2", Frontmatter: map[string]any{"name": "b", "description": "v2"}})
	if err := toollock.WriteSkills(path, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"alpha/a": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
		"alpha/b": {Hash: v1, Seen: b2, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "a"})
	status(t, w, http.StatusOK)
	approved := decode[struct {
		Approved []string `json:"approved"`
	}](t, w)
	if len(approved.Approved) != 1 || approved.Approved[0] != "alpha/a" {
		t.Fatalf("одобрено не то: %+v", approved.Approved)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/b"]; got.Hash != v1 || got.Seen != b2 {
		t.Fatalf("соседняя запись затронута одобрением: %+v", got)
	}

	list := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	found := false
	for _, row := range list.Lock {
		if row.Server == "alpha" && row.Skill == "b" {
			found = true
			if row.State != "changed" {
				t.Fatalf("alpha/b больше не changed: %+v", row)
			}
		}
	}
	if !found {
		t.Fatal("alpha/b пропал из lock")
	}

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve",
		map[string]any{"server": "alpha", "skill": "b"}), http.StatusOK)
	if got := toollock.ReadSkills(path).Skills["alpha/b"]; got.Hash != b2 || got.Seen != "" {
		t.Fatalf("alpha/b не одобрен вторым кликом: %+v", got)
	}
}

// addServerBody заводит сервер с произвольными полями: skillsDir и приоритет
// проверяются тем же маршрутом, что и из панели.
func addServerBody(t *testing.T, e *env, body map[string]any) {
	t.Helper()
	if _, ok := body["transport"]; !ok {
		body["transport"] = "stdio"
	}
	if _, ok := body["command"]; !ok {
		body["command"] = []string{"/bin/true"}
	}
	status(t, e.do(t, http.MethodPost, "/api/servers", body), http.StatusCreated)
}

// Скиллы сервера из skillsDir видны панели так же, как их прочитает процесс
// набора: источник dir, обе раскладки (родитель каталогов) и счётчик серверов.
// Карантин получает источник из конфига сервера и считает pending/approved.
func TestSetSkillsServerDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(base, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from server.\"\n---\n# alpha\n")
	writeSkillFile(t, filepath.Join(base, "beta"),
		"---\nname: beta\ndescription: \"Beta from server.\"\n---\n# beta\n")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": base})
	id := e.addSet(t, "srv", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Origin != skillOriginDir || alpha.Server != "tool" || !alpha.Active {
		t.Fatalf("скилл сервера в инвентаре: %+v", got.Skills)
	}
	if alpha.Error != "" || alpha.Resources != 1 || alpha.Size == 0 ||
		alpha.URI != "skill://mcprig/tool/alpha/SKILL.md" {
		t.Fatalf("сводка скилла сервера = %+v", alpha)
	}
	if got.Counts.Server != 2 || got.Counts.Dir != 0 {
		t.Fatalf("счётчики = %+v", got.Counts)
	}
	for _, row := range got.Skills {
		if row.Origin == skillOriginDir && row.Editable {
			t.Fatalf("строка сервера редактируема панелью: %+v", row)
		}
	}

	// Карантин: одобренная запись и изменившаяся; обе пришли из dir-источника.
	lockPath := toollock.SkillsPath(e.dir, id)
	if err := toollock.WriteSkills(lockPath, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"tool/alpha": {Hash: "sha256:aa", ApprovedAt: "2026-12-10T00:00:00Z", ApprovedBy: "test"},
		"tool/beta":  {Hash: "sha256:aa", Seen: "sha256:bb", ApprovedAt: "2026-12-01T00:00:00Z", ApprovedBy: "test"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if got.Counts.Pending != 1 || got.Counts.Approved != 1 || got.Counts.Downstream != 2 {
		t.Fatalf("карантин = %+v", got.Counts)
	}
	for _, view := range got.Lock {
		if view.Source != config.SkillsPriorityDir {
			t.Fatalf("источник карантина = %+v", view)
		}
		if view.Server == "tool" && view.Skill == "beta" && !view.Pending {
			t.Fatalf("изменившийся скилл не ждёт одобрения: %+v", view)
		}
	}
}

// Оба источника заданы, приоритет у расширения: dir-строка видна панели, но
// помечена неактивной, а карантин называет источником extension.
func TestSetSkillsServerDirPriorityExtension(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(base, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from server.\"\n---\n# alpha\n")
	addServerBody(t, e, map[string]any{
		"name": "tool", "skillsDir": base,
		"expose": []string{config.ExposeSkills}, "skillsPriority": config.SkillsPriorityExtension,
	})
	id := e.addSet(t, "prio", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Origin != skillOriginDir || alpha.Active {
		t.Fatalf("проигравший источник помечен активным: %+v", alpha)
	}

	lockPath := toollock.SkillsPath(e.dir, id)
	if err := toollock.WriteSkills(lockPath, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"tool/alpha": {Hash: "sha256:aa", ApprovedBy: "test"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Lock) != 1 || got.Lock[0].Source != config.SkillsPriorityExtension {
		t.Fatalf("источник карантина = %+v", got.Lock)
	}
}

// Относительный skillsDir резолвится от каталога набора: панель и процесс
// набора читают один и тот же каталог.
func TestSetSkillsServerDirRelativeToSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": "own/skills"})
	id := e.addSet(t, "rel", "tool")
	writeSkillFile(t, filepath.Join(e.dir, "sets", id, "own", "skills", "alpha"),
		"---\nname: alpha\ndescription: \"Relative alpha.\"\n---\n# alpha\n")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Origin != skillOriginDir || alpha.Server != "tool" || !alpha.Active {
		t.Fatalf("относительный skillsDir не прочитан: %+v", got.Skills)
	}
	if got.Counts.Server != 1 || len(got.Errors) != 0 {
		t.Fatalf("счётчики/ошибки = %+v / %v", got.Counts, got.Errors)
	}
}

// Сломанный каталог сервера — запись в errors с его именем, остальные строки
// (вшитые и соседний сервер) остаются на месте. Абсолютный путь обязан
// существовать при сохранении, поэтому каталог удаляется уже после добавления —
// так же, как его теряет живой сервер.
func TestSetSkillsServerDirMissingKeepsRows(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	good := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(good, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from server.\"\n---\n# alpha\n")
	gone := filepath.ToSlash(filepath.Join(t.TempDir(), "nope"))
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	addServerBody(t, e, map[string]any{"name": "gone", "skillsDir": gone})
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": good})
	id := e.addSet(t, "mix", "gone", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "gone") {
		t.Fatalf("ошибка каталога сервера = %v", got.Errors)
	}
	if skillRowNamed(got.Skills, "alpha") == nil || got.Counts.Server != 1 {
		t.Fatalf("строки соседнего сервера потерялись: %+v / %+v", got.Skills, got.Counts)
	}
	if got.Counts.Embedded == 0 {
		t.Fatal("вшитые строки пропали при ошибке каталога сервера")
	}
}

// Выключенный сервер процесс набора не сканирует: его каталог не даёт
// dir-строк, но lock-запись (одобренные копии) остаётся со своим источником.
func TestSetSkillsServerDirDisabledSkipped(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	offDir := filepath.ToSlash(t.TempDir())
	onDir := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(offDir, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from disabled server.\"\n---\n# alpha\n")
	writeSkillFile(t, filepath.Join(onDir, "beta"),
		"---\nname: beta\ndescription: \"Beta from enabled server.\"\n---\n# beta\n")
	addServerBody(t, e, map[string]any{"name": "off", "skillsDir": offDir, "enabled": false})
	addServerBody(t, e, map[string]any{"name": "on", "skillsDir": onDir})
	id := e.addSet(t, "offskip", "off", "on")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if row := skillRowNamed(got.Skills, "alpha"); row != nil {
		t.Fatalf("каталог выключенного сервера попал в инвентарь: %+v", row)
	}
	beta := skillRowNamed(got.Skills, "beta")
	if beta == nil || beta.Origin != skillOriginDir || beta.Server != "on" || !beta.Active {
		t.Fatalf("строка включённого соседа = %+v", beta)
	}
	if got.Counts.Server != 1 {
		t.Fatalf("counts.server = %d, want 1 (только включённый сосед)", got.Counts.Server)
	}

	lockPath := toollock.SkillsPath(e.dir, id)
	if err := toollock.WriteSkills(lockPath, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"off/alpha": {Hash: "sha256:aa", ApprovedBy: "test"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Lock) != 1 || got.Lock[0].Server != "off" || got.Lock[0].Source != config.SkillsPriorityDir {
		t.Fatalf("lock выключенного сервера = %+v", got.Lock)
	}
}

// ${VAR} в skillsDir раскрывается как в процессе набора: скан литерала дал бы
// ложное «каталог не найден», хотя рантайм путь прочитает.
func TestSetSkillsServerDirEnvVarExpanded(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(base, "skills", "alpha"),
		"---\nname: alpha\ndescription: \"Expanded alpha.\"\n---\n# alpha\n")
	status(t, e.do(t, http.MethodPut, "/api/env/SKDIR", map[string]any{"value": base}), http.StatusOK)
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": "${SKDIR}/skills"})
	id := e.addSet(t, "envdir", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Origin != skillOriginDir || alpha.Server != "tool" || !alpha.Active {
		t.Fatalf("${SKDIR} не раскрыт: %+v / %v", got.Skills, got.Errors)
	}
	if len(got.Errors) != 0 || got.Counts.Server != 1 {
		t.Fatalf("ошибки/счётчик = %v / %+v", got.Errors, got.Counts)
	}
}

// Неразрешимая ${VAR} делает сервер unusable и в рантайме: панель называет
// сервер в errors, dir-строк он не даёт, а соседние строки остаются.
func TestSetSkillsServerDirMissingEnvRefKeepsRows(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	good := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(good, "beta"),
		"---\nname: beta\ndescription: \"Beta from server.\"\n---\n# beta\n")
	addServerBody(t, e, map[string]any{"name": "broken", "skillsDir": "${MISSING_SK_DIR}/skills"})
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": good})
	id := e.addSet(t, "envmiss", "broken", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "broken") ||
		!strings.Contains(got.Errors[0], "переменная MISSING_SK_DIR не задана в окружении") {
		t.Fatalf("ошибка неразрешённой ссылки = %v", got.Errors)
	}
	for _, row := range got.Skills {
		if row.Server == "broken" {
			t.Fatalf("каталог broken прочитан при неразрешённой ссылке: %+v", row)
		}
	}
	beta := skillRowNamed(got.Skills, "beta")
	if beta == nil || beta.Origin != skillOriginDir || beta.Server != "tool" || !beta.Active {
		t.Fatalf("строка соседнего сервера = %+v", beta)
	}
	if got.Counts.Server != 1 || got.Counts.Embedded == 0 {
		t.Fatalf("счётчики = %+v", got.Counts)
	}
}

// Неразрешимая ${VAR} в env делает сервер unusable и в рантайме: панель
// называет сервер в errors, а его валидный skillsDir не читает — dir-строк от
// него нет, хотя каталог на месте.
func TestSetSkillsServerDirUnresolvedEnvSkipsDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(base, "ghost"),
		"---\nname: ghost\ndescription: \"Must not be listed.\"\n---\n# ghost\n")
	addServerBody(t, e, map[string]any{
		"name": "broken", "skillsDir": base,
		"env": map[string]string{"TOKEN": "${MISSING_HOST_ENV}"},
	})
	id := e.addSet(t, "envbreak", "broken")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "broken") ||
		!strings.Contains(got.Errors[0], "переменная MISSING_HOST_ENV не задана в окружении") {
		t.Fatalf("ошибка env не попала в errors: %v", got.Errors)
	}
	if row := skillRowNamed(got.Skills, "ghost"); row != nil {
		t.Fatalf("каталог unusable-сервера прочитан: %+v", row)
	}
	if got.Counts.Server != 0 {
		t.Fatalf("counts.server = %d, want 0", got.Counts.Server)
	}
}

// ${EMPTY} раскрывается в пустую строку — каталог не задан, как в config.Load:
// сервер не даёт ни warning, ни dir-строк, счётчик серверных нулевой.
func TestSetSkillsServerDirEmptyRefIsUnset(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	// Переменная задана пустой: env.json отвергает пустое значение, поэтому
	// источник — окружение процесса (тот же resolve, что у env.json).
	t.Setenv("EMPTY", "")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": "${EMPTY}"})
	id := e.addSet(t, "emptyref", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 0 {
		t.Fatalf("пустой путь дал warning: %v", got.Errors)
	}
	for _, row := range got.Skills {
		if row.Server == "tool" {
			t.Fatalf("пустой путь дал dir-строку: %+v", row)
		}
	}
	if got.Counts.Server != 0 {
		t.Fatalf("counts.server = %d, want 0", got.Counts.Server)
	}
}

// Одиночная раскладка: SKILL.md лежит прямо в skillsDir, имя берётся из
// frontmatter, а не из имени каталога.
func TestSetSkillsServerDirSingleLayout(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, base, "---\nname: front\ndescription: \"Single layout.\"\n---\n# front\n")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": base})
	id := e.addSet(t, "single", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	front := skillRowNamed(got.Skills, "front")
	if front == nil || front.Origin != skillOriginDir || front.Server != "tool" || !front.Active {
		t.Fatalf("одиночная раскладка не прочитана: %+v / %v", got.Skills, got.Errors)
	}
	if got.Counts.Server != 1 {
		t.Fatalf("counts.server = %d, want 1", got.Counts.Server)
	}
}

// Битый SKILL.md в каталоге сервера остаётся строкой с ошибкой; счётчик server
// считает только валидные, валидный сосед цел.
func TestSetSkillsServerDirInvalidEntryKeepsNeighbour(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(base, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from server.\"\n---\n# alpha\n")
	writeSkillFile(t, filepath.Join(base, "broken"),
		"---\nname: broken\ndescription: \"\"\n---\n# broken\n")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": base})
	id := e.addSet(t, "badentry", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	broken := skillRowNamed(got.Skills, "broken")
	if broken == nil || broken.Origin != skillOriginDir || broken.Error == "" {
		t.Fatalf("битый скилл сервера = %+v", broken)
	}
	if got.Counts.Server != 1 {
		t.Fatalf("counts.server = %d, want 1 (только валидный)", got.Counts.Server)
	}
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Error != "" || alpha.Server != "tool" {
		t.Fatalf("валидный сосед = %+v", alpha)
	}
}

// Ошибка skillsDir сервера не выдаёт абсолютный путь каталога данных: она
// уходит в errors панели, как и ошибки каталога. Обычный файл на месте
// skillsDir даёт ENOTDIR с абсолютным путём — его и должен срезать scrub;
// соседний сервер со своим каталогом продолжает читаться.
func TestSetSkillsServerDirBrokenErrorScrubbed(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	// Путь внутри каталога данных: иначе scrub нечего срезать и тест
	// доказывал бы себя, а не маску.
	broken := filepath.Join(e.dir, "ext-skills-broken")
	if err := os.Mkdir(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	good := filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(good, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from server.\"\n---\n# alpha\n")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": filepath.ToSlash(broken)})
	// Сервер уже заведён с валидным путём; теперь на месте skillsDir обычный
	// файл — чтение получает ENOTDIR с абсолютным путём.
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	addServerBody(t, e, map[string]any{"name": "good", "skillsDir": good})
	id := e.addSet(t, "scrub", "tool", "good")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "tool") {
		t.Fatalf("ошибка битого skillsDir = %v", got.Errors)
	}
	brokenAPI := filepath.ToSlash(broken)
	if strings.Contains(got.Errors[0], e.dir) || strings.Contains(got.Errors[0], filepath.ToSlash(e.dir)) ||
		strings.Contains(got.Errors[0], broken) || strings.Contains(got.Errors[0], brokenAPI) {
		t.Fatalf("ошибка ряда выдаёт абсолютный путь: %q", got.Errors[0])
	}
	alpha := skillRowNamed(got.Skills, "alpha")
	if alpha == nil || alpha.Error != "" || alpha.Server != "good" {
		t.Fatalf("валидный сервер = %+v", alpha)
	}
	if got.Counts.Server != 1 {
		t.Fatalf("counts.server = %d, want 1 (только валидный сервер)", got.Counts.Server)
	}
}

// scrubDataDir срезает префикс каталога данных и в native-, и в slash-форме:
// Windows-ошибка приходит с «/», хотя dataDir нативный.
func TestScrubDataDirCutsNativeAndSlashPrefix(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	native := dataDir + string(os.PathSeparator) + "ext"
	if got := scrubDataDir(native, dataDir); got != "ext" {
		t.Fatalf("native-префикс не срезан: %q", got)
	}
	slash := filepath.ToSlash(dataDir) + "/ext"
	if got := scrubDataDir(slash, dataDir); got != "ext" {
		t.Fatalf("slash-префикс не срезан: %q", got)
	}
	const win = "C:/data/ext-skills-broken: not a directory"
	if got := scrubDataDir(win, `C:\data`); got != "ext-skills-broken: not a directory" {
		t.Fatalf("Windows slash-путь: %q", got)
	}
	if got := scrubDataDir(native, dataDir+string(os.PathSeparator)); got != "ext" {
		t.Fatalf("dataDir с хвостовым разделителем: %q", got)
	}
	if got := scrubDataDir(slash, dataDir+"/"); got != "ext" {
		t.Fatalf("dataDir со слэшем на конце: %q", got)
	}
	if got := scrubDataDir(win, `C:\data\`); got != "ext-skills-broken: not a directory" {
		t.Fatalf("Windows путь с хвостовым разделителем: %q", got)
	}
	const raw = "текст без пути"
	if got := scrubDataDir(raw, ""); got != raw {
		t.Fatalf("пустой dataDir испортил текст: %q", got)
	}
}

// Два сервера с одним именем скилла дают две dir-строки: ключ строки —
// сервер+скилл, а не имя скилла.
func TestSetSkillsServerDirSameNameKeepsBothRows(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	dirA, dirB := filepath.ToSlash(t.TempDir()), filepath.ToSlash(t.TempDir())
	writeSkillFile(t, filepath.Join(dirA, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from A.\"\n---\n# a\n")
	writeSkillFile(t, filepath.Join(dirB, "alpha"),
		"---\nname: alpha\ndescription: \"Alpha from B.\"\n---\n# b\n")
	addServerBody(t, e, map[string]any{"name": "a", "skillsDir": dirA})
	addServerBody(t, e, map[string]any{"name": "b", "skillsDir": dirB})
	id := e.addSet(t, "dup", "a", "b")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	servers := map[string]bool{}
	for _, row := range got.Skills {
		if row.Name == "alpha" && row.Origin == skillOriginDir {
			servers[row.Server] = true
		}
	}
	if len(servers) != 2 || !servers["a"] || !servers["b"] {
		t.Fatalf("одноимённые скиллы схлопнулись: %+v", got.Skills)
	}
	if got.Counts.Server != 2 {
		t.Fatalf("counts.server = %d, want 2", got.Counts.Server)
	}
}

// Кэш панели сырой и без TTL: правка SKILL.md видна следующему GET, потому что
// отпечаток каталога изменился.
func TestSetSkillsServerDirCacheRefreshesOnEdit(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	alphaDir := filepath.Join(base, "alpha")
	writeSkillFile(t, alphaDir,
		"---\nname: alpha\ndescription: \"First description.\"\n---\n# alpha\n")
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": base})
	id := e.addSet(t, "cache", "tool")

	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if alpha := skillRowNamed(got.Skills, "alpha"); alpha == nil || alpha.Description != "First description." {
		t.Fatalf("первое чтение = %+v", alpha)
	}
	writeSkillFile(t, alphaDir,
		"---\nname: alpha\ndescription: \"Second description, longer.\"\n---\n# alpha\n")
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if alpha := skillRowNamed(got.Skills, "alpha"); alpha == nil || alpha.Description != "Second description, longer." {
		t.Fatalf("кэш панели не увидел правку: %+v", alpha)
	}
}

// Предел закреплён на границе: ровно skillMaxServerSkills — не усечение, а
// следующий, 1025-й каталог даёт ошибку усечения и ровно предел строк.
func TestSetSkillsServerDirCapped(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	base := filepath.ToSlash(t.TempDir())
	const limit = 1024 // mcpserver.skillMaxServerSkills, наружу не экспортируется
	for i := 0; i < limit; i++ {
		name := fmt.Sprintf("sk%04d", i)
		writeSkillFile(t, filepath.Join(base, name),
			"---\nname: "+name+"\ndescription: \"Skill.\"\n---\n# "+name+"\n")
	}
	addServerBody(t, e, map[string]any{"name": "tool", "skillsDir": base})
	id := e.addSet(t, "capped", "tool")

	dirRows := func(got skillsView) int {
		n := 0
		for _, row := range got.Skills {
			if row.Origin == skillOriginDir {
				n++
			}
		}
		return n
	}
	got := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 0 {
		t.Fatalf("ровно предел не должен давать ошибку усечения: %v", got.Errors)
	}
	if n := dirRows(got); n != limit || got.Counts.Server != limit {
		t.Fatalf("на пределе строк сервера %d / counts.server %d, want %d", n, got.Counts.Server, limit)
	}

	name := fmt.Sprintf("sk%04d", limit)
	writeSkillFile(t, filepath.Join(base, name),
		"---\nname: "+name+"\ndescription: \"Skill.\"\n---\n# "+name+"\n")
	got = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "tool") ||
		!strings.Contains(got.Errors[0], fmt.Sprintf("%d", limit)) {
		t.Fatalf("усечение не попало в errors: %v", got.Errors)
	}
	if n := dirRows(got); n != limit || got.Counts.Server != limit {
		t.Fatalf("за пределом строк сервера %d / counts.server %d, want %d", n, got.Counts.Server, limit)
	}
}

// skillSetRoot держит канонические правила config.SetSkillsDirProblem:
// запрещённые поддеревья набора, NUL, длинный путь, абсолютный путь и «.»
// отклоняются 400 с префиксом skills.dir, а обычные каталоги открываются.
func TestSkillSetRootUsesCanonicalSkillsDirRules(t *testing.T) {
	bad := []string{
		"skills-downstream",
		"skills-downstream/copies",
		"skills.lock.json",
		"a\x00b",
		strings.Repeat("a", 4097),
		"/abs/skills",
		".",
		"..",
		"../escape",
		"own/../skills",
	}
	e := newEnv(t, AuthOptions{Off: true})
	for _, dir := range bad {
		root, _, err := e.m.skillSetRoot(&registry.Set{ID: "sk", Skills: &config.Skills{Dir: dir}}, false)
		if root != nil {
			_ = root.Close()
			t.Fatalf("skillSetRoot(%q) вернул root", dir)
		}
		var he *httpError
		if !errors.As(err, &he) || he.status != http.StatusBadRequest {
			t.Fatalf("skillSetRoot(%q) = %v, ждали 400", dir, err)
		}
		if !strings.Contains(err.Error(), "skills.dir") {
			t.Fatalf("skillSetRoot(%q) без префикса skills.dir: %v", dir, err)
		}
	}
	for _, c := range []struct{ dir, want string }{
		{"", "skills"},
		{"skills", "skills"},
		{"own/skills", "own/skills"},
	} {
		root, rel, err := e.m.skillSetRoot(&registry.Set{ID: "sk", Skills: &config.Skills{Dir: c.dir}}, true)
		if err != nil {
			t.Fatalf("skillSetRoot(%q): %v", c.dir, err)
		}
		_ = root.Close()
		if rel != c.want {
			t.Fatalf("skillSetRoot(%q) rel = %q, want %q", c.dir, rel, c.want)
		}
	}
}

// C6 3.5: отказ доступа к файловой системе при правке скилла — 409, а не 500:
// это отказ прав, который оператор может исправить, а не внутренняя ошибка.
func TestSkillFsPermissionMapsToConflict(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	cases := []error{
		fs.ErrPermission,
		&fs.PathError{Op: "rename", Path: "skills/demo", Err: fs.ErrPermission},
	}
	for _, err := range cases {
		mapped := e.m.skillFsError("удаление скилла demo", err, nil)
		var he *httpError
		if !errors.As(mapped, &he) || he.status != http.StatusConflict || !strings.Contains(he.msg, "нет доступа") {
			t.Fatalf("skillFsError(%v) = %#v", err, mapped)
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodDelete, "/api/sets/main/skills/demo", nil)
		e.m.fail(w, r, mapped)
		status(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), "нет доступа") {
			t.Fatalf("ответ без причины: %s", w.Body.String())
		}
	}
}

// C6 3.6: битый скилл с секретом/путём данных в ошибке не утекает через
// /skills: item.Error маскируется тем же scrub, что и ошибки каталогов.
func TestSetSkillsScrubsItemError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	const secret = "verysecret-token-value-42"
	dir := filepath.Join(e.dir, "ext-skills-leak")
	skill := filepath.Join(dir, "bad")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	// Невалидное имя во frontmatter попадает в item.Error целиком; в нём же
	// абсолютный путь каталога данных и секрет сервера.
	badName := filepath.Join(e.dir, "leak") + " " + secret
	body := "---\nname: " + strconv.Quote(badName) + "\ndescription: \"Bad skill.\"\n---\n# bad\n"
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	addServerBody(t, e, map[string]any{
		"name":      "leaky",
		"skillsDir": filepath.ToSlash(dir),
		"env":       map[string]string{"API_KEY": secret},
	})
	id := e.addSet(t, "scrub-item", "leaky")
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
	status(t, w, http.StatusOK)
	raw := w.Body.String()
	for _, forbidden := range []string{secret, e.dir, filepath.ToSlash(e.dir)} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("ответ /skills раскрыл %q: %s", forbidden, raw)
		}
	}
	got := decode[skillsView](t, w)
	found := false
	for _, row := range got.Skills {
		if row.Server != "leaky" || row.Error == "" {
			continue
		}
		found = true
		if !strings.Contains(row.Error, "***") {
			t.Fatalf("item.Error не замаскирован: %q", row.Error)
		}
	}
	if !found {
		t.Fatalf("строка битого скилла для leaky не найдена: %+v", got.Skills)
	}
}
