package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// PANEL-02/L5: normalize отбрасывает невалидный skills.dir из registry.json и
// сообщает причину в Dropped; валидный dir сохраняется.
func TestNormalizeDropsInvalidSkillsDir(t *testing.T) {
	dir := t.TempDir()
	first, _ := PortRange()
	raw := fmt.Sprintf(`{"version":1,"servers":[],"sets":[
		{"id":"bad","name":"bad","servers":[],"port":%d,"keys":[{"id":"k","token":"t","createdAt":"2026-01-01T00:00:00Z"}],"skills":{"dir":"../../outside"}},
		{"id":"abs","name":"abs","servers":[],"port":%d,"keys":[{"id":"k","token":"t","createdAt":"2026-01-01T00:00:00Z"}],"skills":{"dir":"/etc"}},
		{"id":"good","name":"good","servers":[],"port":%d,"keys":[{"id":"k","token":"t","createdAt":"2026-01-01T00:00:00Z"}],"skills":{"dir":"own/skills"}}
	],"nextPort":%d}`, first, first+1, first+2, first+3)
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if set := store.Set("bad"); set == nil || set.Skills != nil {
		t.Fatalf("bad.Skills = %+v, ждали nil после normalize", set)
	}
	if set := store.Set("abs"); set == nil || set.Skills != nil {
		t.Fatalf("abs.Skills = %+v, ждали nil после normalize", set)
	}
	if set := store.Set("good"); set == nil || set.Skills == nil || set.Skills.Dir != "own/skills" {
		t.Fatalf("good.Skills = %+v, валидный dir потерян", set)
	}
	dropped := strings.Join(store.Dropped(), "\n")
	if !strings.Contains(dropped, "skills.dir") || !strings.Contains(dropped, `"bad"`) || !strings.Contains(dropped, `"abs"`) {
		t.Fatalf("Dropped = %q, ждали причины skills.dir для bad и abs", dropped)
	}
}

// L5: запись невалидного skills.dir через API отклоняется (валидация validate.go).
func TestUpdateSetRejectsInvalidSkillsDir(t *testing.T) {
	store := openStore(t, t.TempDir())
	port := freePort(t)
	addSet(t, store, `{"name":"sk","port":`+strconv.Itoa(port)+`}`)
	for _, dir := range []string{"../../outside", "/etc", "..", "a/../b", "skills-downstream"} {
		body := fmt.Sprintf(`{"skills":{"dir":%q}}`, dir)
		if _, err := store.UpdateSet("sk", json.RawMessage(body)); err == nil {
			t.Fatalf("UpdateSet(%s) принят, ждали ошибку", body)
		}
	}
}

// PANEL-02 (minor): невалидный skills.dir не должен терять enabled:false:
// normalize очищает только dir и сообщает причину, набор остаётся выключенным.
func TestNormalizeInvalidSkillsDirKeepsDisabled(t *testing.T) {
	dir := t.TempDir()
	first, _ := PortRange()
	raw := fmt.Sprintf(`{"version":1,"servers":[],"sets":[
		{"id":"sk","name":"sk","servers":[],"port":%d,"keys":[{"id":"k","token":"t","createdAt":"2026-01-01T00:00:00Z"}],"skills":{"enabled":false,"dir":"../../x"}}
	],"nextPort":%d}`, first, first+1)
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	set := store.Set("sk")
	if set == nil || set.Skills == nil {
		t.Fatalf("sk.Skills потерян после normalize: %+v", set)
	}
	if set.Skills.Enabled == nil || *set.Skills.Enabled {
		t.Fatalf("enabled:false потерян после normalize: %+v", set.Skills)
	}
	if set.Skills.Dir != "" {
		t.Fatalf("невалидный dir не очищен: %q", set.Skills.Dir)
	}
	dropped := strings.Join(store.Dropped(), "\n")
	if !strings.Contains(dropped, "skills.dir") || !strings.Contains(dropped, `"sk"`) {
		t.Fatalf("Dropped = %q, ждали причину skills.dir для sk", dropped)
	}
}
