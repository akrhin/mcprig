package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestP6CanonicalKeysLegacyToken(t *testing.T) {
	tok := "01234567" + "89abcdef"
	set := &Set{ID: "legacy", Token: tok}
	keys := CanonicalKeys(set)
	if len(keys) != 1 {
		t.Fatalf("ключей %d, want 1", len(keys))
	}
	if keys[0].ID != LegacyKeyID || keys[0].Token != tok || keys[0].CreatedAt == "" {
		t.Fatalf("legacy-ключ = %+v", keys[0])
	}
	if len(set.Keys) != 0 || set.Token != tok {
		t.Fatalf("CanonicalKeys изменил набор: %+v", set)
	}
	if got := ActiveTokens(keys); len(got) != 1 || got[0] != tok {
		t.Fatalf("ActiveTokens = %v", got)
	}
	if CanonicalKeys(nil) != nil {
		t.Fatal("CanonicalKeys(nil) != nil")
	}
}

func TestP6CanonicalKeysMatchesOpenNormalization(t *testing.T) {
	set := &Set{
		ID:    "case",
		Token: "legacy-token",
		Keys: []Key{
			{ID: "", Token: "noid"},
			{ID: "bad/../id", Token: "unsafe"},
			{ID: "k1", Token: "  tok1  ", Note: "old note"},
			{ID: "k1", Token: "duplicate"},
			{ID: "revoked", Token: "old", RevokedAt: "2026-01-01T00:00:00Z"},
		},
	}
	keys := CanonicalKeys(set)
	if len(keys) != 2 {
		t.Fatalf("ключей %d, want 2: %+v", len(keys), keys)
	}
	if keys[0].ID != "k1" || keys[0].Token != "tok1" || keys[0].Label != "old note" || keys[0].CreatedAt == "" {
		t.Fatalf("k1 = %+v", keys[0])
	}
	if keys[1].ID != "revoked" || keys[1].RevokedAt == "" {
		t.Fatalf("revoked = %+v", keys[1])
	}
	if got := ActiveTokens(keys); len(got) != 1 || got[0] != "tok1" {
		t.Fatalf("ActiveTokens = %v", got)
	}
	if set.Keys[2].Token != "  tok1  " || set.Keys[2].Label != "" {
		t.Fatalf("CanonicalKeys изменил исходный ключ: %+v", set.Keys[2])
	}

	// То же нормализует Open на диске — без расхождения с doctor.
	dir := t.TempDir()
	raw, err := json.Marshal(Data{Version: 1, Sets: []*Set{set}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sets := d.Sets()
	if len(sets) != 1 || len(sets[0].Keys) != len(keys) {
		t.Fatalf("Open keys = %+v, Canonical = %+v", sets, keys)
	}
	for i := range keys {
		a, b := keys[i], sets[0].Keys[i]
		if a.ID != b.ID || a.Token != b.Token || a.Label != b.Label || a.RevokedAt != b.RevokedAt || a.CreatedAt == "" || b.CreatedAt == "" {
			t.Fatalf("ключ %d: Canonical=%+v Open=%+v", i, a, b)
		}
	}
}
