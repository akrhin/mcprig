package manager

import (
	"net/http"
	"os"
	"path/filepath"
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
	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v1"})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/sk/SKILL.md", Name: "sk", Description: "v2"})
	stable := toollock.SkillHash(toollock.Skill{URI: "skill://mcprig/ok/SKILL.md", Name: "ok", Description: "same"})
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
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Hash != v2 || got.Seen != "" || got.ApprovedBy != "panel" {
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
	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://x/a/SKILL.md", Name: "a", Description: "v1"})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://x/a/SKILL.md", Name: "a", Description: "v2"})
	b2 := toollock.SkillHash(toollock.Skill{URI: "skill://x/b/SKILL.md", Name: "b", Description: "v2"})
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
