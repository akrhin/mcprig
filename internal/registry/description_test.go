package registry

import (
	"encoding/json"
	"strconv"
	"testing"
)

// L4: описание набора очищается явными null и ""; отсутствие поля сохраняет
// прежнее значение.
func TestSetDescriptionClearedByNullAndEmpty(t *testing.T) {
	store := openStore(t, t.TempDir())
	port := freePort(t)
	addSet(t, store, `{"name":"desc","description":"старое","port":`+strconv.Itoa(port)+`}`)

	set, err := store.UpdateSet("desc", json.RawMessage(`{"description":"новое"}`))
	if err != nil {
		t.Fatalf("UpdateSet(новое): %v", err)
	}
	if set.Description != "новое" {
		t.Fatalf("description = %q, ждали «новое»", set.Description)
	}
	// Поле не передано — описание остаётся.
	if set, err = store.UpdateSet("desc", json.RawMessage(`{"name":"desc2"}`)); err != nil {
		t.Fatalf("UpdateSet(без description): %v", err)
	}
	if set.Description != "новое" {
		t.Fatalf("правка без поля стёрла описание: %q", set.Description)
	}
	// Явный null очищает.
	if set, err = store.UpdateSet("desc", json.RawMessage(`{"description":null}`)); err != nil {
		t.Fatalf("UpdateSet(null): %v", err)
	}
	if set.Description != "" {
		t.Fatalf("description после null = %q, ждали пусто", set.Description)
	}
	// Явная пустая строка тоже очищает.
	if set, err = store.UpdateSet("desc", json.RawMessage(`{"description":"снова"}`)); err != nil {
		t.Fatalf("UpdateSet(снова): %v", err)
	}
	if set.Description != "снова" {
		t.Fatalf("description = %q, ждали «снова»", set.Description)
	}
	if set, err = store.UpdateSet("desc", json.RawMessage(`{"description":""}`)); err != nil {
		t.Fatalf("UpdateSet(\"\"): %v", err)
	}
	if set.Description != "" {
		t.Fatalf("description после \"\" = %q, ждали пусто", set.Description)
	}
}
