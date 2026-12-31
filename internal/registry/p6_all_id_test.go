package registry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// all: новый набор с id all зарезервирован — иначе он неотличим от общего
// среза статистики set=all.
func TestP6AllSetIDReservedForNewSets(t *testing.T) {
	store := openStore(t, t.TempDir())
	for _, body := range []string{
		`{"name":"all","servers":[]}`,
		`{"id":"all","name":"other","servers":[]}`,
		`{"name":"ALL","servers":[]}`,
	} {
		if _, err := store.AddSet(json.RawMessage(body)); err == nil || !errors.Is(err, ErrInvalid) {
			t.Fatalf("AddSet(%s): err = %v, ожидалась ErrInvalid", body, err)
		} else if !strings.Contains(err.Error(), "all") {
			t.Fatalf("AddSet(%s): сообщение без причины: %v", body, err)
		}
	}
	if got := store.Sets(); len(got) != 0 {
		t.Fatalf("наборы после отказов: %+v", got)
	}
}

// all: существующая запись набора all загружается и обновляется — запрет
// касается только создания новых записей.
func TestP6LegacyAllSetStillLoadsAndUpdates(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[],"sets":[{"id":"all","name":"all","servers":[],"port":9100,"open":true}]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if len(store.Dropped()) != 0 {
		t.Fatalf("существующая запись all отброшена: %v", store.Dropped())
	}
	if store.Set("all") == nil {
		t.Fatal("набор all не найден после загрузки")
	}
	set, err := store.UpdateSet("all", json.RawMessage(`{"description":"legacy"}`))
	if err != nil {
		t.Fatalf("UpdateSet(all): %v", err)
	}
	if set.ID != "all" || set.Description != "legacy" {
		t.Fatalf("обновлённый набор: %+v", set)
	}
}
