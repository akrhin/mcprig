package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Блок skills живёт в записи набора тремя состояниями, как notify: правка без
// поля его сохраняет, null снимает, объект заменяет. Dir — только относительный
// подкаталог набора.
func TestSkillsSetUpdate(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["/bin/true"]}`)
	addSet(t, store, `{"name":"sk","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	set, err := store.UpdateSet("sk", json.RawMessage(`{"skills":{"enabled":false,"dir":"own/skills"}}`))
	if err != nil {
		t.Fatalf("UpdateSet(skills): %v", err)
	}
	if set.Skills == nil || set.Skills.Enabled == nil || *set.Skills.Enabled || set.Skills.Dir != "own/skills" {
		t.Fatalf("skills не сохранён: %+v", set.Skills)
	}

	// Правка без поля блок не трогает.
	set, err = store.UpdateSet("sk", json.RawMessage(`{"description":"d"}`))
	if err != nil {
		t.Fatalf("UpdateSet(description): %v", err)
	}
	if set.Skills == nil || set.Skills.Dir != "own/skills" {
		t.Fatalf("правка без поля снесла skills: %+v", set.Skills)
	}

	// Публичный вид отдаёт панели enabled/dir.
	pub := PublicSet(set)
	if pub.Skills == nil || pub.Skills.Enabled == nil || *pub.Skills.Enabled || pub.Skills.Dir != "own/skills" {
		t.Fatalf("PublicSet.Skills = %+v", pub.Skills)
	}

	// null снимает блок: отсутствие значит «включено, каталог по умолчанию».
	set, err = store.UpdateSet("sk", json.RawMessage(`{"skills":null}`))
	if err != nil {
		t.Fatalf("UpdateSet(null): %v", err)
	}
	if set.Skills != nil {
		t.Fatalf("skills после null = %+v", set.Skills)
	}
	if pub := PublicSet(set); pub.Skills != nil {
		t.Fatalf("PublicSet.Skills после null = %+v", pub.Skills)
	}

	// Объект заменяет: enabled:true без dir — снова умолчание.
	set, err = store.UpdateSet("sk", json.RawMessage(`{"skills":{"enabled":true}}`))
	if err != nil {
		t.Fatalf("UpdateSet(enabled): %v", err)
	}
	if set.Skills == nil || set.Skills.Enabled == nil || !*set.Skills.Enabled || set.Skills.Dir != "" {
		t.Fatalf("skills после замены = %+v", set.Skills)
	}
}

// skillsDirError не держит собственных правил: он обязан совпадать с
// каноническим config.SetSkillsDirProblem, включая абсолютный путь, «.»,
// NUL, длину и запрещённое поддерево.
func TestSkillsDirErrorUsesCanonicalSetRules(t *testing.T) {
	cases := []string{
		"", "own/skills",
		"/abs", "/abs/x", ".", "a\x00b", strings.Repeat("a", 4097),
		`a\b`, "..", "a/../b", "skills-downstream", "skills-downstream/x",
		"skills.lock.json", "./skills", "skills/",
	}
	for _, dir := range cases {
		want := config.SetSkillsDirProblem(dir)
		if got := skillsDirError(dir); got != want {
			t.Errorf("skillsDirError(%q) = %q, config.SetSkillsDirProblem = %q", dir, got, want)
		}
	}
	if skillsDirError("/abs") == "" {
		t.Error("абсолютный set-dir принят")
	}
	if skillsDirError("own/skills") != "" {
		t.Error("own/skills отвергнут")
	}
}

func TestSkillsDirRejected(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["/bin/true"]}`)
	addSet(t, store, `{"name":"sk","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	bad := []string{
		`/abs`, `/../abs`, `..`, `.`, `../up`, `a/../b`, `a//b`, `a/`, `a\b`, `./a`,
		"a\x00b", strings.Repeat("a", 4097),
		"skills-downstream/x", "skills-downstream",
		"skills.lock.json", "skills.lock.json/x",
	}
	for _, dir := range bad {
		body := `{"skills":{"dir":` + string(mustJSON(t, dir)) + `}}`
		if _, err := store.UpdateSet("sk", json.RawMessage(body)); err == nil {
			t.Errorf("dir %q принят, а должен быть отвергнут", dir)
		} else if !strings.Contains(err.Error(), "skills.dir") {
			t.Errorf("dir %q: ошибка без skills.dir: %v", dir, err)
		}
	}
	for _, dir := range []string{"", "own", "own/skills", "a-b_c.1"} {
		body := `{"skills":{"dir":` + string(mustJSON(t, dir)) + `}}`
		if _, err := store.UpdateSet("sk", json.RawMessage(body)); err != nil {
			t.Errorf("dir %q отвергнут: %v", dir, err)
		}
	}
}

// skillsDir сервера принадлежит прокси, а не процессу сервера: путь переживает
// добавление, правку другого поля и запись реестра.
func TestServerSkillsDirRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	skills := filepath.ToSlash(filepath.Join(t.TempDir(), "tool", "skills"))
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"name":"tool","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, skills))
	srv := addServer(t, store, body)
	if srv.SkillsDir != skills {
		t.Fatalf("SkillsDir = %q, want %q", srv.SkillsDir, skills)
	}

	// Правка без поля путь не сносит: mergeServer отдаёт его обратно из JSON.
	if _, err := store.UpdateServer("tool", json.RawMessage(`{"hint":"h"}`)); err != nil {
		t.Fatalf("UpdateServer: %v", err)
	}
	if got := store.Server("tool"); got == nil || got.SkillsDir != skills {
		t.Fatalf("после правки SkillsDir = %+v", got)
	}

	// Реестр на диске хранит поле вместе с сервером.
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	if !strings.Contains(string(raw), `"skillsDir"`) {
		t.Fatalf("skillsDir не записан в registry.json: %s", raw)
	}
}

// Те же правила пути, что у config.Load: длина, NUL, «..», очистка, слэш.
// Абсолютный путь и очищенный относительный допустимы; конфликт с expose не
// отбивается — инструменты сервера обязаны остаться.
func TestServerSkillsDirValidation(t *testing.T) {
	store := openStore(t, t.TempDir())
	bad := []string{
		"../up", "a/../b", "./a", "a//b", `a\b`, "a\x00b",
		strings.Repeat("a", 4097),
		// Относительное поддерево набора отбивается уже Check, без ожидания
		// Load: иначе API ответил бы 200, а сервер набора остался бы без
		// инструментов (ConfigError в процессе набора).
		"skills-downstream/tool", "skills.lock.json",
	}
	for i, dir := range bad {
		body := fmt.Sprintf(`{"name":"bad%d","command":["/bin/true"],"skillsDir":%s}`, i, mustJSON(t, dir))
		if _, err := store.AddServer(json.RawMessage(body)); err == nil {
			t.Errorf("skillsDir %q принят, а должен быть отвергнут", dir)
		} else if !strings.Contains(err.Error(), "skillsDir") {
			t.Errorf("skillsDir %q: ошибка без skillsDir: %v", dir, err)
		}
	}
	good := []string{"", "vendor/skills", filepath.ToSlash(filepath.Join(t.TempDir(), "abs"))}
	if err := os.MkdirAll(good[2], 0o755); err != nil {
		t.Fatal(err)
	}
	for i, dir := range good {
		body := fmt.Sprintf(`{"name":"good%d","command":["/bin/true"],"skillsDir":%s,"expose":["skills"]}`, i, mustJSON(t, dir))
		srv, err := store.AddServer(json.RawMessage(body))
		if err != nil {
			t.Errorf("skillsDir %q отвергнут: %v", dir, err)
			continue
		}
		if srv.SkillsDir != dir {
			t.Errorf("skillsDir %q сохранён как %q", dir, srv.SkillsDir)
		}
	}
}

// Литеральный абсолютный skillsDir обязан существовать уже при сохранении:
// реестр разрешает его сам, поэтому отказ приходит 4xx до записи, а не из
// чтения скиллов. Относительный путь и ${VAR} отложены до Load набора: там
// известны каталог набора и значение переменной.
func TestServerSkillsDirAbsExistsAtAdmission(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)

	missing := filepath.ToSlash(filepath.Join(t.TempDir(), "nope"))
	body := fmt.Sprintf(`{"name":"gone","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, missing))
	if _, err := store.AddServer(json.RawMessage(body)); err == nil || !strings.Contains(err.Error(), "skillsDir") {
		t.Fatalf("несуществующий абсолютный skillsDir принят: %v", err)
	}
	if store.Server("gone") != nil {
		t.Fatal("сервер с несуществующим skillsDir всё же добавлен")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, RegistryFile)); err == nil && strings.Contains(string(raw), `"gone"`) {
		t.Fatalf("имя попало в registry.json: %s", raw)
	}

	file := filepath.ToSlash(filepath.Join(t.TempDir(), "plain"))
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(`{"name":"not-dir","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, file))
	if _, err := store.AddServer(json.RawMessage(body)); err == nil || !strings.Contains(err.Error(), "skillsDir") {
		t.Fatalf("skillsDir-файл принят: %v", err)
	}

	// Отложенные формы: реестр хранит литерал и не трогает диск. ${VAR},
	// раскрывающаяся в пустоту, — тоже литерал: пустым путём её делает набор.
	for name, literal := range map[string]string{
		"rel": "vendor/skills", "ref": "${HOME}/skills", "empty": "${EMPTY}",
	} {
		body := fmt.Sprintf(`{"name":%q,"command":["/bin/true"],"skillsDir":%s}`, name, mustJSON(t, literal))
		srv, err := store.AddServer(json.RawMessage(body))
		if err != nil {
			t.Fatalf("отложенный путь %q отвергнут: %v", literal, err)
		}
		if srv.SkillsDir != literal {
			t.Fatalf("skillsDir %q сохранён как %q", literal, srv.SkillsDir)
		}
	}

	// Симлинк на каталог проходит: контракт разрешает skillsDir быть ссылкой,
	// её цель на запрещённое дерево проверяет Load набора.
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		symlinkOrSkip(t, t.TempDir(), link)
		body := fmt.Sprintf(`{"name":"link","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, filepath.ToSlash(link)))
		if _, err := store.AddServer(json.RawMessage(body)); err != nil {
			t.Fatalf("skillsDir-симлинк отвергнут: %v", err)
		}
	})

	// «..» в абсолютном пути не ужесточаем: контракт запрещает его только в
	// относительном, а ОС резолвит путь сама.
	sub := filepath.ToSlash(filepath.Join(t.TempDir(), "sub"))
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	dotdot := sub + "/.."
	body = fmt.Sprintf(`{"name":"dotdot","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, dotdot))
	if _, err := store.AddServer(json.RawMessage(body)); err != nil {
		t.Fatalf("абсолютный путь с «..» отвергнут: %v", err)
	}

	// Чужой закрытый каталог не читается и отбивается, если тест не от root
	// (root читает всё, поэтому кейс пропускается).
	t.Run("closed dir", func(t *testing.T) {
		requirePOSIX(t, "chmod 000 не запрещает чтение каталога на Windows")
		if os.Geteuid() == 0 {
			t.Skip("root читает всё")
		}
		closed := filepath.Join(t.TempDir(), "closed")
		if err := os.Mkdir(closed, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
		body := fmt.Sprintf(`{"name":"closed","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, closed))
		if _, err := store.AddServer(json.RawMessage(body)); err == nil || !strings.Contains(err.Error(), "skillsDir") {
			t.Fatalf("нечитаемый каталог принят: %v", err)
		}
	})

	// Update проверяет так же и при отказе оставляет прежний путь.
	keep := filepath.ToSlash(filepath.Join(t.TempDir(), "keep"))
	next := filepath.ToSlash(filepath.Join(t.TempDir(), "next"))
	for _, d := range []string{keep, next} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	addServer(t, store, fmt.Sprintf(`{"name":"tool","command":["/bin/true"],"skillsDir":%s}`, mustJSON(t, keep)))
	patch := fmt.Sprintf(`{"skillsDir":%s}`, mustJSON(t, missing))
	if _, err := store.UpdateServer("tool", json.RawMessage(patch)); err == nil || !strings.Contains(err.Error(), "skillsDir") {
		t.Fatalf("UpdateServer с несуществующим путём прошёл: %v", err)
	}
	if got := store.Server("tool"); got == nil || got.SkillsDir != keep {
		t.Fatalf("старый skillsDir изменился: %+v", got)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil || !strings.Contains(string(raw), keep) {
		t.Fatalf("registry.json потерял старый путь (%v): %s", err, raw)
	}
	if _, err := store.UpdateServer("tool", json.RawMessage(fmt.Sprintf(`{"skillsDir":%s}`, mustJSON(t, next)))); err != nil {
		t.Fatalf("UpdateServer с существующим путём: %v", err)
	}
	if got := store.Server("tool"); got == nil || got.SkillsDir != next {
		t.Fatalf("новый skillsDir не сохранён: %+v", got)
	}
}

// skillsPriority переживает добавление, правку без поля, экспорт и импорт;
// неизвестное значение отбивает тот же Check, что проверяет expose.
func TestServerSkillsPriorityRoundTrip(t *testing.T) {
	store := openStore(t, t.TempDir())
	body := `{"name":"tool","command":["/bin/true"],"skillsDir":"vendor/skills","expose":["skills"],"skillsPriority":"dir"}`
	srv := addServer(t, store, body)
	if srv.SkillsPriority != "dir" {
		t.Fatalf("SkillsPriority = %q", srv.SkillsPriority)
	}
	if _, err := store.UpdateServer("tool", json.RawMessage(`{"hint":"h"}`)); err != nil {
		t.Fatalf("UpdateServer: %v", err)
	}
	if got := store.Server("tool"); got == nil || got.SkillsPriority != "dir" {
		t.Fatalf("после правки = %+v", got)
	}
	if _, err := store.AddServer(json.RawMessage(`{"name":"bad","command":["/bin/true"],"skillsPriority":"bogus"}`)); err == nil ||
		!strings.Contains(err.Error(), "skillsPriority") {
		t.Fatalf("опечатка принята: %v", err)
	}

	// Экспорт → импорт: путь и приоритет принадлежат прокси, реимпорт их
	// сохраняет, а у сервера без поля приоритет не выдумывается.
	addServer(t, store, `{"name":"bare","command":["x"]}`)
	addSet(t, store, `{"name":"demo","servers":["tool","bare"],"port":`+strconv.Itoa(freePort(t))+`}`)
	doc, err := store.ExportSet("demo")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	exported, _ := servers["tool"].(map[string]any)
	if got := exported["skillsPriority"]; got != "dir" {
		t.Fatalf("экспорт skillsPriority = %v, want dir", got)
	}
	bare, _ := servers["bare"].(map[string]any)
	if _, ok := bare["skillsPriority"]; ok {
		t.Error("экспорт выдумал skillsPriority у сервера без поля")
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &round); err != nil {
		t.Fatal(err)
	}
	fresh := openStore(t, t.TempDir())
	added, skipped := fresh.Import(round["mcpServers"])
	if len(skipped) != 0 || len(added) != 2 {
		t.Fatalf("импорт экспорта: added=%v skipped=%v", added, skipped)
	}
	if srv := fresh.Server("tool"); srv == nil || srv.SkillsPriority != "dir" {
		t.Fatalf("skillsPriority потерялся при импорте: %+v", srv)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Экспорт → импорт сохраняет skillsDir: путь принадлежит прокси, и без него
// бэкап молча терял каталог скиллов. У сервера без поля оно не выдумывается.
func TestExportKeepsSkillsDir(t *testing.T) {
	store := openStore(t, t.TempDir())
	skills := filepath.ToSlash(filepath.Join(t.TempDir(), "tool", "skills"))
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	addServer(t, store, fmt.Sprintf(`{"name":"tool","command":["x"],"skillsDir":%s}`, mustJSON(t, skills)))
	addServer(t, store, `{"name":"bare","command":["x"]}`)
	addSet(t, store, `{"name":"demo","servers":["tool","bare"],"port":`+strconv.Itoa(freePort(t))+`}`)

	doc, err := store.ExportSet("demo")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	exported, _ := servers["tool"].(map[string]any)
	if got := exported["skillsDir"]; got != skills {
		t.Fatalf("экспорт skillsDir = %v, want %q", got, skills)
	}
	bare, _ := servers["bare"].(map[string]any)
	if _, ok := bare["skillsDir"]; ok {
		t.Error("экспорт выдумал skillsDir у сервера без поля")
	}

	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]map[string]json.RawMessage
	if err := json.Unmarshal(body, &round); err != nil {
		t.Fatal(err)
	}
	fresh := openStore(t, t.TempDir())
	added, skipped := fresh.Import(round["mcpServers"])
	if len(skipped) != 0 || len(added) != 2 {
		t.Fatalf("импорт экспорта: added=%v skipped=%v", added, skipped)
	}
	if srv := fresh.Server("tool"); srv == nil || srv.SkillsDir != skills {
		t.Fatalf("skillsDir потерялся при импорте: %+v", srv)
	}
}
