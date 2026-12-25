package config

import (
	"slices"
	"strings"
	"testing"
)

// Новый фильтр Secrets(): секретные по имени значения попадают в инвентарь и
// маскируются, а обычные настройки (режимы, URL без учётных данных, префиксы,
// пути, JSON) — нет.
func TestSecretsSelectsBySecretNameAndShape(t *testing.T) {
	selected := []struct {
		name  string
		value string
		want  string
	}{
		{"API_KEY", "apikey-value-42", "apikey-value-42"},
		{"TAVILY_API_KEY", "tavily-value-42", "tavily-value-42"},
		{"AUTH_TOKEN", "auth-token-42", "auth-token-42"},
		{"MY_SECRET", "my-secret-42", "my-secret-42"},
		{"DB_PASSWORD", "root", "root"},
		{"DB_PASS", "pass", "pass"},
		{"X-API-Key", "x-api-key-value", "x-api-key-value"},
		{"Authorization", "Bearer auth-bearer-value", "auth-bearer-value"},
		{"authorization", "bearer lower-bearer-value", "lower-bearer-value"},
		{"Proxy-Authorization", "Bearer proxy-token-value", "proxy-token-value"},
		{"Cookie", "session=cookie-value-123", "session=cookie-value-123"},
		{"Set-Cookie", "session=setcookie-123", "session=setcookie-123"},
		{"apiKey", "camel-case-key", "camel-case-key"},
		{"clientSecret", "camel-case-secret", "camel-case-secret"},
		{"PGPASSWORD", "pg-password-value", "pg-password-value"},
		{"HTTPS_COOKIE", "cookie-value-xyz", "cookie-value-xyz"},
		{"BACKUP_BLOB", "0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdef"},
		{"BACKUP_BLOB3", "xyz789xyz789xyz789xyz789xyz789xy", "xyz789xyz789xyz789xyz789xyz789xy"},
		{"GITHUB_PAT", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{"BACKUP_BLOB2", "Zx9Qm2Lp7Rt4Vw8Kb3Nc6Df5Gh1", "Zx9Qm2Lp7Rt4Vw8Kb3Nc6Df5Gh1"},
	}
	for _, tc := range selected {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{Env: map[string]string{tc.name: tc.value}}
			got := srv.Secrets()
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("Secrets() = %q, want [%q]", got, tc.want)
			}
			text := "value " + tc.value + " end"
			masked := ScrubSecrets(text, got)
			if strings.Contains(masked, tc.want) || !strings.Contains(masked, "***") {
				t.Fatalf("scrub(%q) = %q", text, masked)
			}
		})
	}

	notSelected := []struct {
		name  string
		value string
	}{
		{"MODE", "external"},
		{"QDRANT_URL", "http://192.168.1.50:6333"},
		{"QDRANT_COLLECTION_PREFIX", "codebase_c5d"},
		{"COLLECTION_NAME", "codebase"},
		{"NODE_URL", "http://192.168.1.92:9200"},
		{"OD_DATA_DIR", "/var/lib/mcprig/data"},
		{"NO_PROXY", "localhost,127.0.0.1,example.com"},
		{"EMBEDDING_MODEL", "BAAI/bge-m3"},
		{"POB_PATH", "/home/sintez/git/pob"},
		{"SYNOLOGY_MCP_CONFIG", "/home/sintez/.config/synology.json"},
		{"CRG_TOOLS", `["codebase","search","tools"]`},
		{"CRG_TOOLS_LIST", "codebase_search,socraticode"},
		{"CRG_TOOLS_ID", "codebase_search_socraticode_xerj"},
		{"ACCEPT", "application/json"},
		{"NODE_ENV", "production"},
		{"MONKEY", "banana_split"},
		{"SOME_WORD", "internationalization"},
		{"SOME_NUMBER", "1234567890123456"},
		{"DB_PASSWORD", "abc"},
		{"PASS", "abc"},
		{"AUTH", "abc"},
		{"COOKIE", "abc"},
		{"DB_ENDPOINT", "https://user:abc@example.com/path"},
		{"USER_ONLY_URL", "https://user@example.com/path"},
		{"BENIGN_QUERY_URL", "https://example.com/path?q=ok&page=2"},
	}
	for _, tc := range notSelected {
		t.Run(tc.name+"="+tc.value, func(t *testing.T) {
			srv := &Server{Env: map[string]string{tc.name: tc.value}}
			if got := srv.Secrets(); len(got) != 0 {
				t.Fatalf("Secrets() = %q, want empty", got)
			}
			text := "text " + tc.value + " end"
			if got := ScrubSecrets(text, srv.Secrets()); got != text {
				t.Fatalf("ScrubSecrets изменил %q в %q", text, got)
			}
		})
	}
}

// Живые false-positive настройки не должны менять текст вывода.
func TestSecretsFalsePositivesStayVisible(t *testing.T) {
	srv := &Server{
		Env: map[string]string{
			"MODE":                     "external",
			"QDRANT_URL":               "http://192.168.1.50:6333",
			"QDRANT_COLLECTION_PREFIX": "codebase_c5d",
			"COLLECTION_NAME":          "codebase",
			"NODE_URL":                 "http://192.168.1.92:9200",
			"OD_DATA_DIR":              "/var/lib/mcprig/data",
			"NO_PROXY":                 "localhost,127.0.0.1,example.com",
			"EMBEDDING_MODEL":          "BAAI/bge-m3",
			"POB_PATH":                 "/home/sintez/git/pob",
			"SYNOLOGY_MCP_CONFIG":      "/home/sintez/.config/synology.json",
			"CRG_TOOLS":                `["codebase","search","tools"]`,
			"ACCEPT":                   "application/json",
			"NODE_ENV":                 "production",
			"MONKEY":                   "banana_split",
		},
	}
	secrets := srv.Secrets()
	if len(secrets) != 0 {
		t.Fatalf("безобидные значения попали в Secrets(): %q", secrets)
	}
	text := strings.Join([]string{
		"Qdrant mode: external",
		"Qdrant endpoint: http://192.168.1.50:6333",
		"Collection: codebase_c5dd46ace7c7",
		"the node at http://192.168.1.92:9200 is UP",
		"data /var/lib/mcprig/data proxy localhost,127.0.0.1,example.com",
		"model BAAI/bge-m3 path /home/sintez/git/pob config /home/sintez/.config/synology.json",
		`tools ["codebase","search","tools"] accept application/json env production monkey banana_split`,
	}, "\n")
	if got := ScrubSecrets(text, secrets); got != text {
		t.Fatalf("безобидный текст изменён:\n%q\nwant\n%q", got, text)
	}
}

// URL маскирует только пароль из userinfo и значения секретных query-параметров;
// хост, порт и путь остаются читаемыми.
func TestSecretsURLPasswordAndQuery(t *testing.T) {
	const pass = "MyS3cr3tP4ssw0rd"
	srv := &Server{
		Env: map[string]string{
			"SERVICE_URL": "https://user:" + pass + "@example.com/path",
			"ENCODED_URL": "https://user:p%40ssw0rd@example.com/path",
			"QUERY_URL":   "https://example.com/search?api_key=secret123&q=ok",
			"SIGNED_URL":  "https://example.com/file?id=7&sig=sigvalue123&signature=sigvalue456",
			"BENIGN_URL":  "https://example.com/path?q=ok&page=2",
			"USER_ONLY":   "https://user@example.com/path",
		},
	}
	got := srv.Secrets()
	for _, want := range []string{pass, "p@ssw0rd", "p%40ssw0rd", "secret123", "sigvalue123", "sigvalue456"} {
		if !slices.Contains(got, want) {
			t.Errorf("Secrets() потерял %q: %q", want, got)
		}
	}
	for _, secret := range got {
		if strings.Contains(secret, "example.com") || secret == "ok" || secret == "2" {
			t.Errorf("в Secrets() попал не-секрет %q: %q", secret, got)
		}
	}

	text := "log https://user:" + pass + "@example.com/path search ?api_key=secret123&q=ok"
	out := ScrubSecrets(text, got)
	if strings.Contains(out, pass) || strings.Contains(out, "secret123") {
		t.Fatalf("секрет остался в тексте: %q", out)
	}
	for _, want := range []string{"example.com/path", "q=ok", "***"} {
		if !strings.Contains(out, want) {
			t.Errorf("в тексте потеряно %q: %q", want, out)
		}
	}

	rawOut := ScrubSecrets("raw p%40ssw0rd decoded p@ssw0rd", got)
	if strings.Contains(rawOut, "p%40ssw0rd") || strings.Contains(rawOut, "p@ssw0rd") {
		t.Fatalf("percent-encoded формы пароля не замаскированы: %q", rawOut)
	}
}

// Короткие секреты маскируются только целым токеном: буквы/цифры по краям
// делают вхождение частью другого слова.
func TestScrubSecretsShortTokenBoundaries(t *testing.T) {
	cases := []struct {
		text, secret, want string
	}{
		{"root rootfs (root) root=1", "root", "*** rootfs (***) ***=1"},
		{"path/to/rootfs", "root", "path/to/rootfs"},
		{"root_x", "root", "***_x"},
		{"пароль root и rootfs", "root", "пароль *** и rootfs"},
		{"abc", "", "abc"},
		{"zq7x", "zq7x", "***"},
		{"prezq7xpost zq7x", "zq7x", "prezq7xpost ***"},
	}
	for _, tc := range cases {
		if got := ScrubSecrets(tc.text, []string{tc.secret}); got != tc.want {
			t.Errorf("ScrubSecrets(%q, %q) = %q, want %q", tc.text, tc.secret, got, tc.want)
		}
	}
}
