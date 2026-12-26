package config

import (
	"slices"
	"strings"
	"testing"
)

// Секрет собирается конкатенацией, чтобы gitleaks не принял литерал за ключ.
const oauthRedirectSecret = "rdonly7" + "x2test9"

// Невалидный oauth.redirectUrl вне loopback попадает в ConfigError: пароль
// из userinfo обязан быть замаскирован, а сам блок — отвергнут.
func TestOAuthRedirectURLSecretInConfigError(t *testing.T) {
	cfg := loadSet(t, `{"servers": [
	  {"name": "broken", "transport": "http", "url": "https://mcp.example.test/sse",
	   "oauth": {"redirectUrl": "https://alice:`+oauthRedirectSecret+`@mcp.example.test/cb"},
	   "enabled": true}
	]}`)
	if len(cfg.Servers) != 1 {
		t.Fatalf("servers: %d", len(cfg.Servers))
	}
	srv := cfg.Servers[0]
	if srv.OAuth != nil {
		t.Fatalf("OAuth не должен быть принят: %+v", srv.OAuth)
	}
	if srv.ConfigError == "" {
		t.Fatal("ожидалась ошибка валидации redirectUrl")
	}
	if strings.Contains(srv.ConfigError, oauthRedirectSecret) {
		t.Fatalf("секрет утёк в ConfigError: %q", srv.ConfigError)
	}
	if !strings.Contains(srv.ConfigError, "***") || !strings.Contains(srv.ConfigError, "oauth.redirectUrl") {
		t.Fatalf("ConfigError потерял маску или причину: %q", srv.ConfigError)
	}
}

// Валидный loopback redirectUrl с секретом в query или userinfo: секрет
// входит в Secrets() и маскируется ScrubSecrets.
func TestOAuthRedirectURLSecretInSecrets(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:8080/cb?token=" + oauthRedirectSecret,
		"http://alice:" + oauthRedirectSecret + "@127.0.0.1:8080/cb",
	} {
		cfg := loadSet(t, `{"servers": [
		  {"name": "srv", "transport": "http", "url": "https://mcp.example.test/sse",
		   "oauth": {"redirectUrl": "`+raw+`"}, "enabled": true}
		]}`)
		srv := cfg.Servers[0]
		if srv.ConfigError != "" {
			t.Fatalf("%s: ConfigError = %q", raw, srv.ConfigError)
		}
		if srv.OAuth == nil || srv.OAuth.RedirectURL != raw {
			t.Fatalf("%s: OAuth не сохранён: %+v", raw, srv.OAuth)
		}
		secrets := srv.Secrets()
		if !slices.Contains(secrets, oauthRedirectSecret) {
			t.Fatalf("%s: секрета нет в Secrets(): %q", raw, secrets)
		}
		out := ScrubSecrets("err "+srv.OAuth.RedirectURL, secrets)
		if strings.Contains(out, oauthRedirectSecret) || !strings.Contains(out, "***") {
			t.Fatalf("%s: ScrubSecrets = %q", raw, out)
		}
	}
}

// Публичный loopback redirectUrl без секретов не добавляет их в Secrets()
// и не маскируется.
func TestOAuthRedirectURLPublicLoopbackNotMasked(t *testing.T) {
	const raw = "http://127.0.0.1:8080/callback"
	srv := &Server{
		URL:   "https://mcp.example.test/sse",
		OAuth: &OAuth{RedirectURL: raw},
	}
	secrets := srv.Secrets()
	if len(secrets) != 0 {
		t.Fatalf("Secrets() = %q для публичного loopback", secrets)
	}
	if out := ScrubSecrets(raw, secrets); out != raw {
		t.Fatalf("ScrubSecrets(%q) = %q, want unchanged", raw, out)
	}
}
