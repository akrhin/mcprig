package config

import (
	"slices"
	"strings"
	"testing"
)

// Токен под «не секретным» именем тоже маскируется: фильтра по имени поля нет,
// иначе GITHUB_PAT уходил бы наружу целиком.
func TestSecretsMasksEveryValue(t *testing.T) {
	const pat = "0123456789abcdef0123456789abcdef"
	srv := &Server{
		Env:     map[string]string{"GITHUB_PAT": pat, "SHORT": "1234567"},
		Headers: map[string]string{"Authorization": "Bearer abcdefgh"},
	}
	got := srv.Secrets()
	if !slices.Contains(got, pat) {
		t.Fatalf("GITHUB_PAT не попал в секреты: %v", got)
	}
	if !slices.Contains(got, "abcdefgh") {
		t.Fatalf("Bearer снят неверно: %v", got)
	}
	if slices.Contains(got, "Bearer abcdefgh") {
		t.Fatalf("префикс Bearer остался в секрете: %v", got)
	}
	if slices.Contains(got, "1234567") {
		t.Fatalf("значение из 7 байт замаскировано: %v", got)
	}

	text := ScrubSecrets("ключ "+pat+" и abcdefgh, короткое 1234567", got)
	if text != "ключ *** и ***, короткое 1234567" {
		t.Fatalf("маска: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatal("секрет остался в тексте")
	}
}

// ExplicitSecrets — предикат допуска скиллов: отказ только значению под
// «секретным» именем, а безобидные Accept/NODE_ENV остаются лишь в широком
// списке Secrets для маскировки.
func TestExplicitSecrets(t *testing.T) {
	srv := &Server{
		Env: map[string]string{
			"API_TOKEN": "token-value-123",
			"NODE_ENV":  "production",
		},
		Headers: map[string]string{
			"Authorization": "Bearer abcdefgh",
			"Accept":        "application/json",
		},
	}
	got := srv.ExplicitSecrets()
	if !slices.Contains(got, "token-value-123") {
		t.Fatalf("API_TOKEN не попал в явные секреты: %v", got)
	}
	if !slices.Contains(got, "abcdefgh") {
		t.Fatalf("Authorization Bearer снят неверно: %v", got)
	}
	if slices.Contains(got, "Bearer abcdefgh") {
		t.Fatalf("префикс Bearer остался в явном секрете: %v", got)
	}
	for _, benign := range []string{"production", "application/json"} {
		if slices.Contains(got, benign) {
			t.Errorf("безобидное %q попало в явные секреты: %v", benign, got)
		}
	}
	all := srv.Secrets()
	for _, v := range []string{"production", "application/json"} {
		if !slices.Contains(all, v) {
			t.Errorf("широкий Secrets() потерял %q: %v", v, all)
		}
	}
}

// Значения, подставленные менеджером в url/command/cwd, маскируются наравне с
// env: иначе ключ в URL уходил бы в текст ошибки probe/browse.
func TestSecretsIncludeExpandedRefs(t *testing.T) {
	const token = "url-ref-secret-value"
	srv := &Server{URL: "https://" + token + "@example.test/mcp"}
	srv.SetRefSecrets([]string{token, "short", "  Bearer bearer-ref-secret  "})
	got := srv.Secrets()
	if !slices.Contains(got, token) {
		t.Fatal("значение из URL не попало в секреты")
	}
	if !slices.Contains(got, "bearer-ref-secret") {
		t.Fatal("Bearer снят неверно")
	}
	if slices.Contains(got, "short") {
		t.Fatal("короткое значение замаскировано")
	}
	if text := ScrubSecrets("dial https://"+token+"@example.test/mcp: refused", got); strings.Contains(text, token) {
		t.Fatal("секрет из URL остался в тексте")
	}
}
