package config

import (
	"encoding/json"
	"testing"
	"time"
)

// Бюджеты query_embed_timeout и rerank_timeout: пусто, битое или
// неположительное значение даёт умолчание 4s, валидное — себя.
func TestSearchTimeoutDurations(t *testing.T) {
	if DefaultQueryEmbedTimeout != 4*time.Second || DefaultRerankTimeout != 4*time.Second {
		t.Fatalf("умолчания должны быть 4s, получили %v / %v", DefaultQueryEmbedTimeout, DefaultRerankTimeout)
	}
	for _, tc := range []struct {
		name       string
		raw        string
		wantQuery  time.Duration
		wantRerank time.Duration
	}{
		{"unset", `{}`, 4 * time.Second, 4 * time.Second},
		{"bad", `{"query_embed_timeout":"nope","rerank_timeout":"??"}`, 4 * time.Second, 4 * time.Second},
		{"non-positive", `{"query_embed_timeout":"0s","rerank_timeout":"-1s"}`, 4 * time.Second, 4 * time.Second},
		{"zero", `{"query_embed_timeout":"0s","rerank_timeout":"0s"}`, 4 * time.Second, 4 * time.Second},
		{"set", `{"query_embed_timeout":"150ms","rerank_timeout":"2s"}`, 150 * time.Millisecond, 2 * time.Second},
		{"explicit", `{"query_embed_timeout":"15s","rerank_timeout":"1m"}`, 15 * time.Second, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sc Search
			if err := json.Unmarshal([]byte(tc.raw), &sc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := sc.QueryEmbedTimeoutDuration(); got != tc.wantQuery {
				t.Fatalf("query_embed_timeout = %v, want %v", got, tc.wantQuery)
			}
			if got := sc.RerankTimeoutDuration(); got != tc.wantRerank {
				t.Fatalf("rerank_timeout = %v, want %v", got, tc.wantRerank)
			}
		})
	}
	var nilSearch *Search
	if nilSearch.QueryEmbedTimeoutDuration() != DefaultQueryEmbedTimeout ||
		nilSearch.RerankTimeoutDuration() != DefaultRerankTimeout {
		t.Fatal("nil Search must give the defaults")
	}
}
