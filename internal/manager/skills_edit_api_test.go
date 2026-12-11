package manager

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/toollock"
)

type skillWriteResp struct {
	Skill       string `json:"skill"`
	Saved       bool   `json:"saved"`
	Deleted     bool   `json:"deleted"`
	Reloaded    bool   `json:"reloaded"`
	ReloadError string `json:"reloadError"`
}

type skillDocResp struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Resources   []struct {
		Path          string `json:"path"`
		ContentBase64 string `json:"contentBase64"`
	} `json:"resources"`
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// Создание, чтение для формы, правка с заменой ресурсов и удаление операторского
// скилла. Вшитые и нижестоящие в этих маршрутах не участвуют.
func TestSkillsCreateEditDelete(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "edit")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "draft", "description": "Draft skill.", "body": "# Draft\n",
		"resources": []map[string]any{
			{"path": "notes/todo.txt", "contentBase64": b64("one")},
			{"path": "gone.txt", "contentBase64": b64("bye")},
		},
	})
	status(t, w, http.StatusCreated)
	if got := decode[skillWriteResp](t, w); !got.Saved || got.Reloaded || got.Skill != "draft" {
		t.Fatalf("ответ на создание: %+v", got)
	}
	dir := filepath.Join(e.dir, "sets", id, "skills", "draft")
	doc, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("SKILL.md: %v", err)
	}
	if !strings.Contains(string(doc), `description: "Draft skill."`) || !strings.HasSuffix(string(doc), "# Draft\n") {
		t.Fatalf("SKILL.md собран неверно: %q", doc)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "notes/todo.txt")); err != nil || string(data) != "one" {
		t.Fatalf("ресурс созданного скилла: %q, %v", data, err)
	}

	// Инвентарь показывает операторский скилл как доверенный и редактируемый.
	list := decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if row := skillRowNamed(list.Skills, "draft"); row == nil || row.Origin != skillOriginSet || !row.Editable {
		t.Fatalf("строка операторского скилла: %+v", row)
	}
	if list.Counts.Dir != 1 {
		t.Fatalf("dir = %d, want 1", list.Counts.Dir)
	}

	// Форма правки получает тело и ресурсы целиком.
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusOK)
	got := decode[skillDocResp](t, w)
	if got.Name != "draft" || got.Description != "Draft skill." || got.Body != "# Draft\n" || len(got.Resources) != 2 {
		t.Fatalf("GET скилла: %+v", got)
	}

	// Правка заменяет набор ресурсов: notes/ и gone.txt исчезают.
	w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/draft", map[string]any{
		"description": "Draft skill v2.", "body": "# Draft v2\n",
		"resources": []map[string]any{{"path": "extra.md", "contentBase64": b64("x")}},
	})
	status(t, w, http.StatusOK)
	if got := decode[skillWriteResp](t, w); !got.Saved || got.Skill != "draft" {
		t.Fatalf("ответ на правку: %+v", got)
	}
	for _, gone := range []string{"notes/todo.txt", "gone.txt", "notes"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("старый ресурс %s не удалён: %v", gone, err)
		}
	}
	got = decode[skillDocResp](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil))
	if got.Description != "Draft skill v2." || got.Body != "# Draft v2\n" ||
		len(got.Resources) != 1 || got.Resources[0].Path != "extra.md" ||
		got.Resources[0].ContentBase64 != b64("x") {
		t.Fatalf("после правки: %+v", got)
	}

	w = e.do(t, http.MethodDelete, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusOK)
	if got := decode[skillWriteResp](t, w); !got.Saved || !got.Deleted {
		t.Fatalf("ответ на удаление: %+v", got)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("каталог скилла не удалён: %v", err)
	}
	status(t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil), http.StatusNotFound)
	list = decode[skillsView](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil))
	if list.Counts.Dir != 0 {
		t.Fatalf("dir после удаления = %d", list.Counts.Dir)
	}
}

// Тело и имя проверяются по правилам загрузчика: невалидное — 400 с причиной,
// обход каталога не проходит ни в имени, ни в пути ресурса.
func TestSkillsValidation(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "bad")
	path := "/api/sets/" + id + "/skills"

	create := func(body map[string]any) {
		t.Helper()
		w := e.do(t, http.MethodPost, path, body)
		status(t, w, http.StatusBadRequest)
		if !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("400 без причины: %s", w.Body.String())
		}
	}
	base := func() map[string]any {
		return map[string]any{"name": "ok", "description": "Fine.", "body": "body"}
	}

	bad := base()
	bad["name"] = "Bad_Name"
	create(bad)
	bad = base()
	bad["name"] = "../evil"
	create(bad)
	bad = base()
	bad["name"] = strings.Repeat("a", 65)
	create(bad)
	bad = base()
	bad["name"] = "foo--bar"
	create(bad)
	bad = base()
	bad["name"] = "-draft"
	create(bad)
	bad = base()
	bad["name"] = "approve"
	create(bad)
	bad = base()
	bad["description"] = ""
	create(bad)
	bad = base()
	bad["description"] = strings.Repeat("я", 1025)
	create(bad)
	for _, rel := range []string{"../x", "/etc/passwd", `a\b`, "SKILL.md", "./x", "a/../b", "", "a\x00b", "a\nb", "a?b", "a#b"} {
		bad = base()
		bad["resources"] = []map[string]any{{"path": rel, "contentBase64": b64("x")}}
		create(bad)
	}
	bad = base()
	bad["resources"] = []map[string]any{
		{"path": "a.txt", "contentBase64": b64("1")},
		{"path": "a.txt", "contentBase64": b64("2")},
	}
	create(bad)
	bad = base()
	bad["resources"] = []map[string]any{{"path": "a.txt", "contentBase64": "%%%"}}
	create(bad)
	bad = base()
	res := make([]map[string]any, 0, 512)
	for i := 0; i < 512; i++ {
		res = append(res, map[string]any{"path": "r" + strconv.Itoa(i), "contentBase64": ""})
	}
	bad["resources"] = res
	create(bad)

	// Обход в имени по пути: маршрут ловит его и отвечает 400, а не пишет файл.
	status(t, e.do(t, http.MethodPut, path+"/..%2Fevil", map[string]any{
		"description": "Fine.", "body": "",
	}), http.StatusBadRequest)
	status(t, e.do(t, http.MethodPut, path+"/Bad", map[string]any{
		"description": "Fine.", "body": "",
	}), http.StatusBadRequest)

	// Вшитый скилл и запись карантина не редактируются: каталога в namespace нет.
	status(t, e.do(t, http.MethodPut, path+"/mcprig-usage", map[string]any{
		"description": "Fine.", "body": "",
	}), http.StatusNotFound)
	if err := os.MkdirAll(filepath.Join(e.dir, "sets", id, "skills-downstream", "alpha", "sk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := toollock.WriteSkills(toollock.SkillsPath(e.dir, id), toollock.SkillFile{
		Skills: map[string]toollock.Entry{"alpha/sk": {Hash: "sha256:" + strings.Repeat("0", 64), ApprovedBy: "auto"}},
	}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	status(t, e.do(t, http.MethodDelete, path+"/sk", nil), http.StatusNotFound)
}

// Лимит размера считается по всем файлам вместе с SKILL.md.
func TestSkillsBuildSizeLimit(t *testing.T) {
	big := strings.Repeat("x", skillMaxTotalSize)
	if _, err := buildSkillFiles("big", "Big.", "", []skillFileIn{{Path: "a.bin", ContentBase64: b64(big)}}); err == nil ||
		!strings.Contains(err.Error(), "превышает") {
		t.Fatalf("16 МиБ в одном ресурсе: %v", err)
	}
	if _, err := buildSkillFiles("ok", "Fine.", "", nil); err != nil {
		t.Fatalf("скилл без ресурсов отвергнут: %v", err)
	}
}

// Правка запущенного набора доезжает до процесса без рестарта: фейковый набор
// подтверждает новое поколение после SIGHUP. Остановленный — только пишется.
func TestSkillsEditReloadsRunningSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "live", "a")
	start := decode[RuntimeStatus](t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil))
	if !start.Running {
		t.Fatal("набор не запустился")
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "hot", "description": "Hot skill.", "body": "body",
	})
	status(t, w, http.StatusCreated)
	if got := decode[skillWriteResp](t, w); !got.Saved || !got.Reloaded || got.ReloadError != "" {
		t.Fatalf("запущенный набор не перечитал скилл: %+v", got)
	}
	if applied := getApplied(t, start.Port); applied.Generation < 1 {
		t.Fatalf("reload не дошёл до набора: generation = %d", applied.Generation)
	}

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil), http.StatusOK)
	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "cold", "description": "Cold skill.", "body": "",
	})
	status(t, w, http.StatusCreated)
	if got := decode[skillWriteResp](t, w); !got.Saved || got.Reloaded || got.ReloadError != "" {
		t.Fatalf("остановленному набору reload не нужен: %+v", got)
	}
}

// setSkillsDir — каталог набора на диске, как его видит редактор.
func setSkillsDir(t *testing.T, e *env, id string) string {
	t.Helper()
	return filepath.Join(e.dir, "sets", id, "skills")
}

// Симлинк <set>/skills наружу: ни create, ни update не пишут за пределы набора,
// Root отказывает 409 с причиной, а внешний каталог остаётся пустым.
func TestSkillsSymlinkSkillsDirRefused(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "symdir")
	outside := t.TempDir()
	// Рабочий скилл для update — до подмены каталога ссылкой.
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "beta", "description": "Beta.", "body": "",
	}), http.StatusCreated)
	skillsDir := setSkillsDir(t, e, id)
	if err := os.RemoveAll(skillsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, skillsDir); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "alpha", "description": "Alpha.", "body": "",
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("create через симлинк: %d %s", w.Code, w.Body.String())
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("create записал наружу: %v, %v", entries, err)
	}

	w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/beta", map[string]any{
		"description": "Beta 2.", "body": "x",
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("update через симлинк: %d %s", w.Code, w.Body.String())
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("update записал наружу: %v, %v", entries, err)
	}
}

// Симлинк ресурсного подкаталога наружу: PUT не пишет за предел, GET не читает
// внешний файл; симлинк-файл при сохранении заменяется, а не перезаписывается.
func TestSkillsSymlinkResourceRefused(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "symres")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "alpha", "description": "Alpha.", "body": "",
	}), http.StatusCreated)
	dir := filepath.Join(setSkillsDir(t, e, id), "alpha")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "leak.txt")); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/alpha", map[string]any{
		"description": "Alpha.", "body": "",
		"resources": []map[string]any{{"path": "sub/evil.txt", "contentBase64": b64("evil")}},
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("put через симлинк-каталог: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("PUT записал наружу: %v", err)
	}

	// GET обходит только обычные файлы: внешний secret.txt не попадает в ответ.
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/alpha", nil)
	status(t, w, http.StatusOK)
	doc := decode[skillDocResp](t, w)
	for _, r := range doc.Resources {
		if r.Path == "leak.txt" || strings.Contains(r.ContentBase64, b64("outside")) {
			t.Fatalf("GET прочитал симлинк наружу: %+v", r)
		}
	}

	// Сохранение поверх симлинк-файла заменяет ссылку, внешний файл цел.
	w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/alpha", map[string]any{
		"description": "Alpha.", "body": "",
		"resources": []map[string]any{
			{"path": "leak.txt", "contentBase64": b64("inside")},
		},
	})
	status(t, w, http.StatusOK)
	if data, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(data) != "outside" {
		t.Fatalf("внешний файл изменён: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "leak.txt")); err != nil || string(data) != "inside" {
		t.Fatalf("симлинк не заменён файлом: %q, %v", data, err)
	}
}

// DELETE симлинка наружу не удаляет его цель: Root отказывает, внешний каталог цел.
func TestSkillsSymlinkDeleteRefused(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "symdel")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsDir := setSkillsDir(t, e, id)
	if err := os.MkdirAll(skillsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(skillsDir, "evil")); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodDelete, "/api/sets/"+id+"/skills/evil", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("delete симлинка: %d %s", w.Code, w.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("DELETE удалил внешний каталог: %q, %v", data, err)
	}
}

// GET detail: обычный файл вместо каталога — 404; лимиты загрузчика дают 409
// до чтения байтов, а не безграничное чтение.
func TestSkillsGetDetailLimits(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "limits")
	root := setSkillsDir(t, e, id)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	status(t, e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/note", nil), http.StatusNotFound)

	many := filepath.Join(root, "many")
	if err := os.MkdirAll(many, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(many, "SKILL.md"), []byte("---\nname: many\ndescription: \"Many.\"\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 512; i++ {
		if err := os.WriteFile(filepath.Join(many, "r"+strconv.Itoa(i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/many", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "вне лимитов") {
		t.Fatalf("GET 513 файлов: %d %s", w.Code, w.Body.String())
	}

	huge := filepath.Join(root, "huge")
	if err := os.MkdirAll(huge, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(huge, "SKILL.md"), []byte("---\nname: huge\ndescription: \"Huge.\"\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	big, err := os.OpenFile(filepath.Join(huge, "big.bin"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(skillMaxTotalSize + 1); err != nil {
		big.Close()
		t.Fatal(err)
	}
	if err := big.Close(); err != nil {
		t.Fatal(err)
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/huge", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "вне лимитов") {
		t.Fatalf("GET больше 16 МиБ: %d %s", w.Code, w.Body.String())
	}
}

// Симлинк на СОСЕДНИЙ набор внутри <dataDir>/sets: Root на каталоге набора
// (как у загрузчика) не пускает наружу, и чужой набор не меняется ни create,
// ни update, ни delete.
func TestSkillsSymlinkNeighborSetRefused(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	own := e.addSet(t, "owner")
	neighbor := e.addSet(t, "neighbor")
	other := filepath.Join(e.dir, "sets", neighbor, "skills", "x")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "---\nname: x\ndescription: \"Neighbor.\"\n---\noriginal"
	if err := os.WriteFile(filepath.Join(other, "SKILL.md"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsDir := setSkillsDir(t, e, own)
	if err := os.MkdirAll(skillsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Из <own>/skills/evil два уровня вверх — <sets>, дальше сосед.
	if err := os.Symlink("../../"+neighbor+"/skills/x", filepath.Join(skillsDir, "evil")); err != nil {
		t.Fatal(err)
	}

	checkNeighbor := func(stage string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(other, "SKILL.md"))
		if err != nil || string(got) != doc {
			t.Fatalf("%s: чужой SKILL.md изменён: %q, %v", stage, got, err)
		}
		if data, err := os.ReadFile(filepath.Join(other, "keep.txt")); err != nil || string(data) != "keep" {
			t.Fatalf("%s: чужой ресурс изменён: %q, %v", stage, data, err)
		}
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+own+"/skills", map[string]any{
		"name": "evil", "description": "Evil.", "body": "",
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("create в соседний набор: %d %s", w.Code, w.Body.String())
	}
	checkNeighbor("create")

	w = e.do(t, http.MethodPut, "/api/sets/"+own+"/skills/evil", map[string]any{
		"description": "Evil.", "body": "hijack",
	})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("update в соседний набор: %d %s", w.Code, w.Body.String())
	}
	checkNeighbor("update")

	w = e.do(t, http.MethodDelete, "/api/sets/"+own+"/skills/evil", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "симлинк") {
		t.Fatalf("delete соседнего набора: %d %s", w.Code, w.Body.String())
	}
	checkNeighbor("delete")
}

// Тело с неизвестным полем — 400 с его именем, а не пустой скилл: опечатка
// files вместо resources иначе молча создавала (или переписывала) запись.
// Строгость общая для create и update; тексты для пустого и битого тела прежние.
func TestSkillsUnknownFieldRejected(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "strict")
	path := "/api/sets/" + id + "/skills"

	w := e.do(t, http.MethodPost, path, map[string]any{
		"name": "draft", "description": "Draft.", "body": "# x",
		"files": []map[string]any{{"path": "a.txt"}},
	})
	status(t, w, http.StatusBadRequest)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, `json: unknown field "files"`) {
		t.Fatalf("ошибка = %q", msg)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "skills", "draft")); !os.IsNotExist(err) {
		t.Fatalf("скилл создан при неизвестном поле: %v", err)
	}

	status(t, e.do(t, http.MethodPost, path, map[string]any{
		"name": "draft", "description": "Draft.", "body": "body",
	}), http.StatusCreated)
	w = e.do(t, http.MethodPut, path+"/draft", map[string]any{
		"description": "Draft 2.", "body": "body2", "files": []map[string]any{},
	})
	status(t, w, http.StatusBadRequest)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, `json: unknown field "files"`) {
		t.Fatalf("ошибка update = %q", msg)
	}
	if doc, err := os.ReadFile(filepath.Join(e.dir, "sets", id, "skills", "draft", "SKILL.md")); err != nil ||
		!strings.Contains(string(doc), `description: "Draft."`) {
		t.Fatalf("скилл переписан при неизвестном поле: %q, %v", doc, err)
	}

	for _, body := range []string{"", "не json"} {
		w = e.do(t, http.MethodPost, path, body)
		status(t, w, http.StatusBadRequest)
		if msg := decode[map[string]string](t, w)["error"]; msg != "тело запроса должно быть JSON" {
			t.Fatalf("тело %q: ошибка = %q", body, msg)
		}
	}

	status(t, e.do(t, http.MethodPost, path, map[string]any{
		"name": "ok", "description": "Fine.", "body": "body",
	}), http.StatusCreated)
	status(t, e.do(t, http.MethodPut, path+"/ok", map[string]any{
		"description": "Fine 2.", "body": "body2",
	}), http.StatusOK)
}

// Удаление скилла при нечитаемом каталоге скиллов отказывает до потери данных:
// rename не проходит, SKILL.md цел. Прежний RemoveAll сносил SKILL.md и только
// потом падал на родителе, отвечая 409 после удаления.
func TestSkillDeleteReadOnlyParentKeepsData(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "rot")
	base := "/api/sets/" + id + "/skills"
	status(t, e.do(t, http.MethodPost, base, map[string]any{
		"name": "keep", "description": "Keep.", "body": "# Keep\n",
	}), http.StatusCreated)

	dir := filepath.Join(e.dir, "sets", id, "skills")
	doc := filepath.Join(dir, "keep", "SKILL.md")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	// root игнорирует права: сценарий не смоделировать.
	if probe, err := os.CreateTemp(dir, "probe"); err == nil {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
		t.Skip("каталог пишется даже без права записи (тесты под root)")
	}

	w := e.do(t, http.MethodDelete, base+"/keep", nil)
	status(t, w, http.StatusConflict)
	if _, err := os.Stat(doc); err != nil {
		t.Fatalf("SKILL.md исчез при отказе: %v", err)
	}

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("возврат записи: %v", err)
	}
	w = e.do(t, http.MethodDelete, base+"/keep", nil)
	status(t, w, http.StatusOK)
	if got := decode[skillWriteResp](t, w); !got.Deleted {
		t.Fatalf("ответ на удаление: %+v", got)
	}
	if _, err := os.Stat(filepath.Dir(doc)); !os.IsNotExist(err) {
		t.Fatalf("каталог скилла остался: %v", err)
	}
}
