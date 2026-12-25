package config

import (
	"slices"
	"strings"
	"testing"
)

// Токен под «не секретным» именем тоже маскируется: имя решает, если оно
// секретно, а значение — если оно выдаёт себя формой случайного токена;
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

// Короткий секрет (<8 байт) маскируется только целым токеном с
// небуквенно-цифровыми границами: `root` не портит `rootfs`, а generic-подмена
// всего текста — только у env-ошибок менеджера, не здесь. Длинные значения
// идут первыми, чтобы короткий префикс не открыл хвост длинного.
func TestScrubSecretsShortMasksOnlyValue(t *testing.T) {
	if got := ScrubSecrets("echo 1234567 pre1234567post", []string{"1234567"}); got != "echo *** pre1234567post" {
		t.Fatalf("короткий секрет: %q, ждали только токен-маску", got)
	}
	if got := ScrubSecrets("echo 1234567 и 1234567", []string{"1234567"}); strings.Contains(got, "детали ошибки") || !strings.Contains(got, "***") {
		t.Fatalf("в non-env канале появился generic: %q", got)
	}
	const long = "long-secret-value"
	if got := ScrubSecrets("echo "+long+" и x", []string{long, "x"}); got != "echo *** и ***" {
		t.Fatalf("смешанный long+short = %q, ждали *** для обоих", got)
	}
	if got := ScrubSecrets("echo "+long, []string{"long", long}); got != "echo ***" {
		t.Fatalf("длинный не заменился первым: %q", got)
	}
}

// ExplicitSecrets — предикат допуска скиллов: отказ только значению под
// «секретным» именем, а безобидные Accept/NODE_ENV не попадают ни в него, ни
// в широкий список Secrets.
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
	if !slices.Contains(all, "token-value-123") {
		t.Errorf("широкий Secrets() потерял явный секрет: %v", all)
	}
	// Новый фильтр Secrets() выбирает по секретному имени/форме значения:
	// NODE_ENV=production и Accept: application/json — обычные настройки, в
	// маске они больше не нужны и не должны портить вывод инструмента.
	for _, v := range []string{"production", "application/json"} {
		if slices.Contains(all, v) {
			t.Errorf("безобидное %q попало в широкий Secrets(): %v", v, all)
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

// JDBC-адрес с паролем под обычным env-именем: реальная строка ошибки
// соединения не должна выпускать пароль, хост и база остаются читаемыми.
func TestSecretsJDBCScrubsErrorOutput(t *testing.T) {
	pass := "Jd" + "bcRealPass42"
	jdbc := "jdbc:postgresql://app:" + pass + "@db:5432/prod"
	srv := &Server{Env: map[string]string{"JDBC_URL": jdbc}}
	secrets := srv.Secrets()
	if !slices.Contains(secrets, pass) {
		t.Fatalf("Secrets() = %q, нет пароля JDBC", secrets)
	}
	text := "ERROR: could not connect to " + jdbc + ": connection refused"
	out := ScrubSecrets(text, secrets)
	if strings.Contains(out, pass) || !strings.Contains(out, "***") {
		t.Fatalf("пароль JDBC утёк в вывод ошибки: %q", out)
	}
	for _, keep := range []string{"ERROR: could not connect to jdbc:postgresql://app:***@db:5432/prod", "connection refused"} {
		if !strings.Contains(out, keep) {
			t.Errorf("в выводе потеряно %q: %q", keep, out)
		}
	}
}
