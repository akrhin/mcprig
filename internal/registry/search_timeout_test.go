package registry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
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

// Валидация query_embed_timeout/rerank_timeout: пусто и старые конфиги
// проходят, валидные строки сохраняются и читаются геттерами, "0s" — дефолт,
// битая строка и отрицательная длительность отвергаются с именем поля.
func TestSearchTimeoutsValidation(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	for _, tc := range []struct {
		name    string
		body    string
		wantNil bool
	}{
		{"no search", `{"name":"old","servers":["fs"]}`, true},
		{"empty search", `{"name":"empty","servers":["fs"],"search":{}}`, true},
		{"legacy search", `{"name":"legacy","servers":["fs"],"search":{"embeddings_endpoint":"http://127.0.0.1:8787/v1","embeddings_model":"m","rerank_endpoint":"http://127.0.0.1:1","rerank_model":"r","vector_cache":"/tmp/vec"}}`, false},
		{"blank values", `{"name":"blank","servers":["fs"],"search":{"query_embed_timeout":"","rerank_timeout":""}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, err := store.AddSet(json.RawMessage(tc.body))
			if err != nil {
				t.Fatalf("AddSet(%s): %v", tc.body, err)
			}
			if tc.wantNil != (set.Search == nil) {
				t.Fatalf("AddSet(%s): Search == nil is %v, want %v", tc.body, set.Search == nil, tc.wantNil)
			}
		})
	}

	valid, err := store.AddSet(json.RawMessage(`{"name":"valid","servers":["fs"],"search":{"query_embed_timeout":"15s","rerank_timeout":"1m"}}`))
	if err != nil {
		t.Fatalf("AddSet valid: %v", err)
	}
	if valid.Search == nil || valid.Search.QueryEmbedTimeoutDuration() != 15*time.Second ||
		valid.Search.RerankTimeoutDuration() != time.Minute {
		t.Fatalf("валидные таймауты не сохранены/не читаются: %+v", valid.Search)
	}
	zero, err := store.AddSet(json.RawMessage(`{"name":"zero","servers":["fs"],"search":{"query_embed_timeout":"0s","rerank_timeout":"0s"}}`))
	if err != nil {
		t.Fatalf("AddSet zero: %v", err)
	}
	if zero.Search == nil || zero.Search.QueryEmbedTimeoutDuration() != config.DefaultQueryEmbedTimeout ||
		zero.Search.RerankTimeoutDuration() != config.DefaultRerankTimeout {
		t.Fatalf("0s должен давать дефолт 4s: %+v", zero.Search)
	}

	for _, tc := range []struct {
		name  string
		body  string
		field string
	}{
		{"bad embed", `{"name":"bad1","servers":["fs"],"search":{"query_embed_timeout":"abc"}}`, "search.query_embed_timeout"},
		{"bad rerank", `{"name":"bad2","servers":["fs"],"search":{"rerank_timeout":"abc"}}`, "search.rerank_timeout"},
		{"negative embed", `{"name":"bad3","servers":["fs"],"search":{"query_embed_timeout":"-1s"}}`, "search.query_embed_timeout"},
		{"negative rerank", `{"name":"bad4","servers":["fs"],"search":{"rerank_timeout":"-1s"}}`, "search.rerank_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.AddSet(json.RawMessage(tc.body))
			if err == nil {
				t.Fatalf("AddSet(%s) принят", tc.body)
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("err = %v, want ErrInvalid с %s", err, tc.field)
			}
		})
	}

	// UpdateSet тоже идёт через buildSet: невалидный таймаут отвергается.
	if _, err := store.UpdateSet(valid.ID, json.RawMessage(`{"search":{"rerank_timeout":"-1s"}}`)); err == nil ||
		!errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "search.rerank_timeout") {
		t.Fatalf("UpdateSet negative rerank_timeout: err = %v, want ErrInvalid с search.rerank_timeout", err)
	}
}
