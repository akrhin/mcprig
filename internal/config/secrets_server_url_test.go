package config

import (
	"slices"
	"strings"
	"testing"
)

// Пароль из userinfo s.URL обязан попадать в инвентарь секретов: иначе
// list_servers отдаёт url и last_error с паролем открытым, хотя env-URL с тем
// же паролем уже маскируется (appendURLSecrets).
func TestSecretsIncludeServerURLPassword(t *testing.T) {
	pass := "s3cr" + "etPass42"
	srv := &Server{URL: "https://alice:" + pass + "@mcp.example.test:8443/sse"}
	secrets := srv.Secrets()
	if !slices.Contains(secrets, pass) {
		t.Fatalf("Secrets() = %q, нет пароля URL", secrets)
	}
	out := ScrubSecrets("x "+srv.URL+" y", secrets)
	const want = "x https://alice:***@mcp.example.test:8443/sse y"
	if out != want {
		t.Fatalf("ScrubSecrets = %q, want %q", out, want)
	}
}

// Percent-encoded пароль из s.URL маскируется и в raw, и в decoded форме,
// хост и путь остаются видимыми.
func TestSecretsIncludeServerURLEncodedPassword(t *testing.T) {
	rawPass := "p%40ss" + "w0rd42"
	decodedPass := "p@ss" + "w0rd42"
	srv := &Server{URL: "https://alice:" + rawPass + "@mcp.example.test/sse"}
	secrets := srv.Secrets()
	for _, want := range []string{rawPass, decodedPass} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() = %q, нет %q", secrets, want)
		}
	}
	out := ScrubSecrets("raw "+srv.URL+" decoded "+decodedPass, secrets)
	if strings.Contains(out, rawPass) || strings.Contains(out, decodedPass) {
		t.Fatalf("percent-encoded пароль остался в тексте: %q", out)
	}
	for _, keep := range []string{"alice:***@mcp.example.test", "/sse"} {
		if !strings.Contains(out, keep) {
			t.Errorf("потеряно %q: %q", keep, out)
		}
	}
}

// Короткий пароль (<4) в s.URL: логика F3 кладёт в инвентарь весь URL и
// userinfo, поэтому пароль не утекает (хост и путь в этом случае тоже
// маскируются).
func TestSecretsIncludeServerURLShortPassword(t *testing.T) {
	const pass = "abc"
	srv := &Server{URL: "https://alice:" + pass + "@mcp.example.test/sse"}
	secrets := srv.Secrets()
	if len(secrets) == 0 {
		t.Fatal("Secrets() пуст для URL с коротким паролем")
	}
	out := ScrubSecrets("dial "+srv.URL+": refused", secrets)
	if strings.Contains(out, pass) || strings.Contains(out, "alice:"+pass) {
		t.Fatalf("короткий пароль остался в тексте: %q", out)
	}
	if !strings.Contains(out, "***") {
		t.Fatalf("нет маски: %q", out)
	}
}

// Публичные URL без учётных данных не попадают в Secrets(): хост, порт и путь
// остаются видимыми, ScrubSecrets возвращает строку без изменений.
func TestSecretsIgnorePublicServerURL(t *testing.T) {
	for _, raw := range []string{
		"http://192.0.2.10:6333",
		"https://mcp.example.test/sse",
	} {
		srv := &Server{URL: raw}
		secrets := srv.Secrets()
		if len(secrets) != 0 {
			t.Errorf("Secrets() = %q для публичного URL %q, want empty", secrets, raw)
		}
		if out := ScrubSecrets(raw, secrets); out != raw {
			t.Errorf("ScrubSecrets(%q) = %q, want unchanged", raw, out)
		}
	}
}
