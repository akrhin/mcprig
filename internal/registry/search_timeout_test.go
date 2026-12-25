package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Блок search только с query_embed_timeout/rerank_timeout — не пустой: поля
// сохраняются в registry.json, а не отбрасываются как «настройки нет».
func TestSetSearchTimeoutsAloneKeepBlock(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	for _, tc := range []struct {
		name string
		body string
	}{
		{"query_embed_timeout", `{"name":"qe","servers":["fs"],"search":{"query_embed_timeout":"150ms"}}`},
		{"rerank_timeout", `{"name":"rr","servers":["fs"],"search":{"rerank_timeout":"2s"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, err := store.AddSet(json.RawMessage(tc.body))
			if err != nil {
				t.Fatalf("AddSet: %v", err)
			}
			if set.Search == nil {
				t.Fatalf("блок с одним %s отброшен как пустой", tc.name)
			}
		})
	}

	raw, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"query_embed_timeout": "150ms"`, `"rerank_timeout": "2s"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("registry.json без %s: %s", want, raw)
		}
	}
}
