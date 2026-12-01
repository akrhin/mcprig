package registry

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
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

func TestSkillsDirRejected(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["/bin/true"]}`)
	addSet(t, store, `{"name":"sk","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	bad := []string{
		`/abs`, `/../abs`, `..`, `.`, `../up`, `a/../b`, `a//b`, `a/`, `a\b`, `./a`,
	}
	for _, dir := range bad {
		body := `{"skills":{"dir":` + strconv.Quote(dir) + `}}`
		if _, err := store.UpdateSet("sk", json.RawMessage(body)); err == nil {
			t.Errorf("dir %q принят, а должен быть отвергнут", dir)
		} else if !strings.Contains(err.Error(), "skills.dir") {
			t.Errorf("dir %q: ошибка без skills.dir: %v", dir, err)
		}
	}
	for _, dir := range []string{"", "own", "own/skills", "a-b_c.1"} {
		body := `{"skills":{"dir":` + strconv.Quote(dir) + `}}`
		if _, err := store.UpdateSet("sk", json.RawMessage(body)); err != nil {
			t.Errorf("dir %q отвергнут: %v", dir, err)
		}
	}
}
