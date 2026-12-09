package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestResumePersists: resume пишется узким методом и переживает Open. buildSet
// правки набора поле не читает — иначе менеджеру не нужен был бы SetResume.
func TestResumePersists(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["/bin/true"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	if set.Resume {
		t.Fatal("resume у нового набора")
	}
	if _, err := store.UpdateSet(set.ID, json.RawMessage(`{"resume":true}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if got := store.Set(set.ID); got == nil || got.Resume {
		t.Fatalf("buildSet принял resume из тела: %+v", got)
	}
	if err := store.SetResume(set.ID, true); err != nil {
		t.Fatalf("SetResume: %v", err)
	}
	reopened := openStore(t, dir)
	if got := reopened.Set(set.ID); got == nil || !got.Resume {
		t.Fatalf("resume не пережил Open: %+v", got)
	}
}

// TestLegacyRegistryWithoutNewFields: файл 0.9.3 без resume и lastState читается
// с нулями, autostart не меняется, а нулевые поля не пишутся в файл.
func TestLegacyRegistryWithoutNewFields(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"servers":[],"sets":[{"id":"old","name":"old","servers":[],"port":` +
		strconv.Itoa(freePort(t)) + `,"keys":[],"token":"","autostart":true}],"nextPort":9100}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	set := store.Set("old")
	if set == nil {
		t.Fatal("старый набор не загрузился")
	}
	if set.Resume || set.LastState != "" {
		t.Fatalf("новые поля не нулевые: resume=%v lastState=%q", set.Resume, set.LastState)
	}
	if !set.Autostart {
		t.Fatal("autostart потерян")
	}
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "lastState") || strings.Contains(string(raw), `"resume"`) {
		t.Fatalf("нулевые поля записаны в файл: %s", raw)
	}
}

// TestUpdateSetKeepsManagerFields: lastState и resume из тела не принимаются, а
// правка набора служебный lastState не сбрасывает.
func TestUpdateSetKeepsManagerFields(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["/bin/true"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	if _, err := store.UpdateSet(set.ID, json.RawMessage(`{"lastState":"running"}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if got := store.Set(set.ID); got == nil || got.LastState != "" {
		t.Fatalf("lastState из тела применён: %+v", got)
	}
	if err := store.SetLastState(set.ID, "stopped"); err != nil {
		t.Fatalf("SetLastState: %v", err)
	}
	got, err := store.UpdateSet(set.ID, json.RawMessage(`{"description":"d"}`))
	if err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if got.LastState != "stopped" {
		t.Fatalf("правка набора сбросила lastState: %q", got.LastState)
	}
}

// TestLastStateWritesWithoutRebuild: узкая запись не пересобирает набор, поэтому
// порт вне действующего диапазона (старый registry.json) ей не мешает, а поле
// переживает Open.
func TestLastStateWritesWithoutRebuild(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"servers":[],"sets":[{"id":"old","name":"old","servers":[],"port":65000,"keys":[],"token":""}],"nextPort":9100}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if err := store.SetLastState("old", "running"); err != nil {
		t.Fatalf("SetLastState: %v", err)
	}
	reopened := openStore(t, dir)
	if got := reopened.Set("old"); got == nil || got.LastState != "running" {
		t.Fatalf("lastState не пережил Open: %+v", got)
	}
}

// TestPublicSetCarriesResumeAndHidesLastState: клиентский вид несёт resume и не
// несёт lastState.
func TestPublicSetCarriesResumeAndHidesLastState(t *testing.T) {
	set := &Set{ID: "s", Name: "s", Resume: true, LastState: "running"}
	body, err := json.Marshal(PublicSet(set))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"resume":true`) {
		t.Fatalf("в клиентском виде нет resume: %s", body)
	}
	if strings.Contains(string(body), "lastState") {
		t.Fatalf("клиентский вид отдал lastState: %s", body)
	}
}

// TestSeedCarriesResume: экспорт реестра (seed) переносит resume.
func TestSeedCarriesResume(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(t.TempDir(), "seed.json")
	seed := `{"version":1,"servers":[],"sets":[{"id":"demo","name":"demo","servers":[],"port":` +
		strconv.Itoa(freePort(t)) + `,"resume":true}]}`
	if err := os.WriteFile(seedPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_SEED_FILE", seedPath)

	store := openStore(t, dir)
	if got := store.Set("demo"); got == nil || !got.Resume {
		t.Fatalf("resume потерян при сиде: %+v", got)
	}
}
