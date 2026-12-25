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
		want  []string
	}{
		{"API_KEY", "apikey-value-42", []string{"apikey-value-42"}},
		{"TAVILY_API_KEY", "tavily-value-42", []string{"tavily-value-42"}},
		{"AUTH_TOKEN", "auth-token-42", []string{"auth-token-42"}},
		{"AUTH_SECRET", "auth-secret-42", []string{"auth-secret-42"}},
		{"MY_SECRET", "my-secret-42", []string{"my-secret-42"}},
		{"DB_PASSWORD", "root", []string{"root"}},
		{"DB_PASS", "pass", []string{"pass"}},
		{"X-API-Key", "x-api-key-value", []string{"x-api-key-value"}},
		{"Authorization", "Bearer auth-bearer-value", []string{"auth-bearer-value"}},
		{"authorization", "bearer lower-bearer-value", []string{"lower-bearer-value"}},
		{"Proxy-Authorization", "Bearer proxy-token-value", []string{"proxy-token-value"}},
		{"Cookie", "session=cookie-value-123", []string{"session=cookie-value-123", "cookie-value-123"}},
		{"Cookie", "session=abc; csrf=def", []string{"session=abc; csrf=def", "session=abc", "csrf=def"}},
		{"Set-Cookie", "session=setcookie-123", []string{"session=setcookie-123", "setcookie-123"}},
		{"HTTP_COOKIE", "session=cookie-http-123", []string{"session=cookie-http-123", "cookie-http-123"}},
		{"apiKey", "camel-case-key", []string{"camel-case-key"}},
		{"clientSecret", "camel-case-secret", []string{"camel-case-secret"}},
		{"PGPASSWORD", "pg-password-value", []string{"pg-password-value"}},
		{"HTTPS_COOKIE", "cookie-value-xyz", []string{"cookie-value-xyz"}},
		{"AUTH", "auth-value-42", []string{"auth-value-42"}},
		{"COOKIE", "cookie-standalone-42", []string{"cookie-standalone-42"}},
		{"SIG", "sig-value-42", []string{"sig-value-42"}},
		{"SIGNATURE", "signature-value-42", []string{"signature-value-42"}},
		{"DB_PASSWORD", "correct horse battery", []string{"correct horse battery"}},
		{"DB_PASSWORD", "production", []string{"production"}},
		{"API_TOKEN", "550e8400-e29b-41d4-a716-446655440000", []string{"550e8400-e29b-41d4-a716-446655440000"}},
		{"TOKEN", "my-service-2.api.internal.example.com", []string{"my-service-2.api.internal.example.com"}},
		{"BACKUP_BLOB", "0123456789abcdef0123456789abcdef", []string{"0123456789abcdef0123456789abcdef"}},
		{"BACKUP_BLOB3", "xyz789xyz789xyz789xyz789xyz789xy", []string{"xyz789xyz789xyz789xyz789xyz789xy"}},
		{"GITHUB_PAT", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			[]string{"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},
		{"BACKUP_BLOB2", "Zx9Qm2Lp7Rt4Vw8Kb3Nc6Df5Gh1", []string{"Zx9Qm2Lp7Rt4Vw8Kb3Nc6Df5Gh1"}},
		{"BACKUP_BLOB", strings.Repeat("abcdef", 6), []string{strings.Repeat("abcdef", 6)}},
	}
	for _, tc := range selected {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{Env: map[string]string{tc.name: tc.value}}
			got := srv.Secrets()
			if len(got) == 0 {
				t.Fatalf("Secrets() пуст для секрета %q", tc.value)
			}
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Errorf("Secrets() = %q, нет %q", got, want)
				}
			}
			text := "value " + tc.value + " end"
			masked := ScrubSecrets(text, got)
			if !strings.Contains(masked, "***") {
				t.Fatalf("scrub(%q) = %q, нет маски", text, masked)
			}
			for _, want := range tc.want {
				if strings.Contains(masked, want) {
					t.Errorf("scrub(%q) = %q, секрет %q остался", text, masked, want)
				}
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
		{"QDRANT_COLLECTION", "codebase_c5dd46ace7c7"},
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
		{"AUTH_MODE", "external"},
		{"AUTH_TYPE", "basic"},
		{"COOKIE_PATH", "/tmp"},
		{"COOKIE_DOMAIN", "example.com"},
		{"COOKIE_NAME", "sid"},
		{"COOKIE_MAX_AGE", "3600"},
		{"COOKIE_SAMESITE", "lax"},
		{"UUID", "550e8400-e29b-41d4-a716-446655440000"},
		{"SERVICE_HOST", "my-service-2.api.internal.example.com"},
		{"SERVICE_ADDR", "db.internal:6333"},
		{"USER_ONLY_URL", "https://user@example.com/path"},
		{"LONG_USER_URL", "https://averylongusername@example.com/path"},
		{"BENIGN_QUERY_URL", "https://example.com/path?q=ok&page=2"},
		{"CLEAN_COLLECTION_URL", "http://192.168.1.50:6333/collections/codebase_c5dd46ace7c7"},
		{"CLEAN_API_URL", "https://example.com/api/v1/host/list"},
		{"CLEAN_SLACK_URL", "https://hooks.slack.com/services/T00/B00"},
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

// Живые false-positive настройки не должны менять текст вывода. Один реальный
// секрет в env держит инвентарь непустым, чтобы scrub действительно шёл по
// значениям, а не выходил ранним return.
func TestSecretsFalsePositivesStayVisible(t *testing.T) {
	const realSecret = "scrub-" + "fixture-42"
	srv := &Server{
		Env: map[string]string{
			"MODE":                     "external",
			"QDRANT_URL":               "http://192.168.1.50:6333",
			"QDRANT_COLLECTION_PREFIX": "codebase_c5d",
			"QDRANT_COLLECTION":        "codebase_c5dd46ace7c7",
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
			"UUID":                     "550e8400-e29b-41d4-a716-446655440000",
			"SERVICE_HOST":             "my-service-2.api.internal.example.com",
			"AUTH_MODE":                "external",
			"COOKIE_PATH":              "/tmp",
			"API_KEY":                  realSecret,
		},
	}
	secrets := srv.Secrets()
	if len(secrets) == 0 {
		t.Fatal("Secrets() пуст: защита scrub не проверена")
	}
	if !slices.Contains(secrets, realSecret) {
		t.Fatalf("реальный секрет не попал в Secrets(): %q", secrets)
	}
	for _, benign := range []string{
		"external", "codebase_c5dd46ace7c7", "production", "application/json",
		"banana_split", "550e8400-e29b-41d4-a716-446655440000",
		"my-service-2.api.internal.example.com", "/tmp",
	} {
		if slices.Contains(secrets, benign) {
			t.Errorf("безобидное %q попало в Secrets(): %q", benign, secrets)
		}
	}
	text := strings.Join([]string{
		"Qdrant mode: external",
		"Qdrant endpoint: http://192.168.1.50:6333",
		"Collection: codebase_c5dd46ace7c7",
		"the node at http://192.168.1.92:9200 is UP",
		"data /var/lib/mcprig/data proxy localhost,127.0.0.1,example.com",
		"model BAAI/bge-m3 path /home/sintez/git/pob config /home/sintez/.config/synology.json",
		`tools ["codebase","search","tools"] accept application/json env production monkey banana_split`,
		"uuid 550e8400-e29b-41d4-a716-446655440000 host my-service-2.api.internal.example.com cookie /tmp",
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

// URL с коротким паролем (<4) не оставляет user:abc/abc@example в эхе: в
// инвентарь идут полный URL и userinfo-строка.
func TestSecretsURLShortPassword(t *testing.T) {
	const url = "https://user:abc@example.com/path"
	srv := &Server{Env: map[string]string{"DB_ENDPOINT": url}}
	secrets := srv.Secrets()
	if !slices.Contains(secrets, url) {
		t.Fatalf("Secrets() = %q, нет полного URL %q", secrets, url)
	}
	for _, text := range []string{
		`dial "` + url + `": refused`,
		"user:abc@example.com/path",
	} {
		out := ScrubSecrets(text, secrets)
		if strings.Contains(out, "user:abc") || strings.Contains(out, "abc@example") {
			t.Fatalf("короткий пароль остался в %q", out)
		}
		if !strings.Contains(out, "***") {
			t.Fatalf("в %q нет маски", out)
		}
	}
}

// Username-токен и токен в сегменте пути (Slack, Telegram) маскируются, а хост
// и обычный путь остаются видимыми.
func TestSecretsURLUsernameAndPathTokens(t *testing.T) {
	ghUser := "ghp_" + strings.Repeat("a", 20)
	slackTail := "Ab3dEf7" + "hJk9mNp2qRsTw"
	tgTail := "Qw7Er9" + "Ty2Ui4Op6As"
	tgToken := "123456789:" + tgTail
	srv := &Server{
		Env: map[string]string{
			"REPO_URL":          "https://" + ghUser + "@github.com/org/repo",
			"SLACK_WEBHOOK_URL": "https://hooks.slack.com/services/T00/B00/" + slackTail,
			"TELEGRAM_API_URL":  "https://api.telegram.org/bot" + tgToken + "/sendMessage",
		},
	}
	secrets := srv.Secrets()
	for _, want := range []string{ghUser, slackTail, tgToken} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() потерял %q: %q", want, secrets)
		}
	}
	for _, secret := range secrets {
		for _, host := range []string{"github.com", "hooks.slack.com", "api.telegram.org"} {
			if strings.Contains(secret, host) {
				t.Errorf("в Secrets() попал URL с хостом %q: %q", host, secrets)
			}
		}
	}

	out := ScrubSecrets("fetch https://"+ghUser+"@github.com/org/repo: denied", secrets)
	if strings.Contains(out, ghUser) || !strings.Contains(out, "github.com/org/repo") || !strings.Contains(out, "***") {
		t.Errorf("username-токен: %q", out)
	}
	out = ScrubSecrets("post https://hooks.slack.com/services/T00/B00/"+slackTail+" failed", secrets)
	if strings.Contains(out, slackTail) || !strings.Contains(out, "hooks.slack.com") ||
		!strings.Contains(out, "/services/T00/B00") || !strings.Contains(out, "***") {
		t.Errorf("Slack path: %q", out)
	}
	out = ScrubSecrets("GET https://api.telegram.org/bot"+tgToken+"/sendMessage", secrets)
	if strings.Contains(out, tgToken) || strings.Contains(out, tgTail) ||
		!strings.Contains(out, "api.telegram.org") || !strings.Contains(out, "sendMessage") ||
		!strings.Contains(out, "bot***") || !strings.Contains(out, "***") {
		t.Errorf("Telegram path: %q", out)
	}
}

// url.Parse может споткнуться о кривой escape или пробел в userinfo: raw-пароль
// и raw query всё равно должны попасть в инвентарь и замаскироваться.
func TestSecretsURLParseErrorFallback(t *testing.T) {
	srv := &Server{
		Env: map[string]string{
			"BAD_USERINFO_URL": "https://user:p%zz@host/db",
			"SPACED_URL":       "https://user:pa ss@host/db",
			"SPACED_PATH_URL":  "https://host/db path?api_key=space-secret-42",
			"BAD_QUERY_URL":    "https://host/db?api_key=q%zz&sig=ok%zz",
		},
	}
	secrets := srv.Secrets()
	for _, want := range []string{"p%zz", "pa ss", "space-secret-42", "q%zz", "ok%zz"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() потерял %q: %q", want, secrets)
		}
	}
	if slices.Contains(secrets, "https://user:p%zz@host/db") {
		t.Errorf("в Secrets() попал URL целиком: %q", secrets)
	}

	out := ScrubSecrets(`Post "https://user:p%zz@host/db": denied`, secrets)
	if strings.Contains(out, "p%zz") || !strings.Contains(out, "host") || !strings.Contains(out, "***") {
		t.Errorf("raw userinfo: %q", out)
	}
	out = ScrubSecrets("dial https://user:pa ss@host/db", secrets)
	if strings.Contains(out, "pa ss") || !strings.Contains(out, "host") || !strings.Contains(out, "***") {
		t.Errorf("пробел в пароле: %q", out)
	}
	out = ScrubSecrets("GET https://host/db path?api_key=space-secret-42", secrets)
	if strings.Contains(out, "space-secret-42") || !strings.Contains(out, "host/db") || !strings.Contains(out, "***") {
		t.Errorf("пробел в URL: %q", out)
	}
	out = ScrubSecrets("ERR https://host/db?api_key=q%zz&sig=ok%zz", secrets)
	if strings.Contains(out, "q%zz") || strings.Contains(out, "ok%zz") || !strings.Contains(out, "host") || !strings.Contains(out, "***") {
		t.Errorf("raw query: %q", out)
	}
}

// Секретный query-параметр в percent-encoding маскируется и в raw, и в
// декодированной форме.
func TestSecretsURLPercentEncodedQuery(t *testing.T) {
	srv := &Server{Env: map[string]string{
		"QUERY_URL": "https://example.com/?api_key=secret%2Fvalue",
	}}
	secrets := srv.Secrets()
	for _, want := range []string{"secret%2Fvalue", "secret/value"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() потерял %q: %q", want, secrets)
		}
	}
	out := ScrubSecrets("raw secret%2Fvalue decoded secret/value", secrets)
	if strings.Contains(out, "secret%2Fvalue") || strings.Contains(out, "secret/value") || !strings.Contains(out, "***") {
		t.Fatalf("percent-encoded query: %q", out)
	}
}

// Scheme-less DSN с учётными данными маскирует пароль (raw и decoded), а
// хост/порт/база остаются видимыми.
func TestSecretsDSNWithoutScheme(t *testing.T) {
	const pass = "SuperSecret"
	srv := &Server{
		Env: map[string]string{
			"MYSQL_DSN":    "root:" + pass + "@tcp(db:3306)/app",
			"APP_DSN":      "app:s3cret@tcp(db:3306)/prod",
			"ENC_DSN":      "app:s%40cret@tcp(db:3306)/prod",
			"MULTI_AT_DSN": "user:p@ssword@tcp(db:3306)/app",
		},
	}
	secrets := srv.Secrets()
	for _, want := range []string{pass, "s3cret", "s%40cret", "s@cret", "p@ssword"} {
		if !slices.Contains(secrets, want) {
			t.Errorf("Secrets() потерял %q: %q", want, secrets)
		}
	}
	for _, bad := range []string{"db:3306", "tcp(db:3306)", "tcp(db:3306)/app"} {
		if slices.Contains(secrets, bad) {
			t.Errorf("в Secrets() попал хост/база %q: %q", bad, secrets)
		}
	}

	out := ScrubSecrets("dial root:"+pass+"@tcp(db:3306)/app: timeout", secrets)
	if strings.Contains(out, pass) || !strings.Contains(out, "tcp(db:3306)/app") || !strings.Contains(out, "***") {
		t.Errorf("DSN: %q", out)
	}
	out = ScrubSecrets("app:s3cret@tcp(db:3306)/prod", secrets)
	if strings.Contains(out, "s3cret") || !strings.Contains(out, "db:3306") {
		t.Errorf("короткий пароль DSN: %q", out)
	}
	out = ScrubSecrets("raw s%40cret decoded s@cret", secrets)
	if strings.Contains(out, "s%40cret") || strings.Contains(out, "s@cret") {
		t.Errorf("percent-encoded пароль DSN: %q", out)
	}
	out = ScrubSecrets("user:p@ssword@tcp(db:3306)/app", secrets)
	if strings.Contains(out, "p@ssword") || !strings.Contains(out, "tcp(db:3306)/app") {
		t.Errorf("пароль с @: %q", out)
	}
}

// Строки подключения key=value: пароль из секретного ключа маскируется, а
// benign-пары Server=db / User Id=sa / host=db остаются читаемыми.
func TestSecretsKeyValueConnectionStrings(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    []string
		visible []string
	}{
		{
			"CONNECTION_STRING",
			"Server=db;User Id=sa;Password=SuperSecret;",
			[]string{"SuperSecret"},
			[]string{"Server=db", "User Id=sa"},
		},
		{
			"PG_DSN",
			"host=db user=app password=s3cret dbname=prod",
			[]string{"s3cret"},
			[]string{"host=db", "user=app", "dbname=prod"},
		},
		{
			"QUOTED_DSN",
			`host=db password="s3cret more" dbname=prod`,
			[]string{"s3cret more"},
			[]string{"host=db", "dbname=prod"},
		},
		{
			"SQUOTED_DSN",
			"host=db password='s3cret more' dbname=prod",
			[]string{"s3cret more"},
			[]string{"host=db", "dbname=prod"},
		},
		{
			"ENC_KV",
			"host=db password=s%40cret dbname=prod",
			[]string{"s%40cret", "s@cret"},
			[]string{"host=db", "dbname=prod"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{Env: map[string]string{tc.name: tc.value}}
			secrets := srv.Secrets()
			for _, want := range tc.want {
				if !slices.Contains(secrets, want) {
					t.Errorf("Secrets() потерял %q: %q", want, secrets)
				}
			}
			for _, benign := range []string{"sa", "db", "app", "prod"} {
				if slices.Contains(secrets, benign) {
					t.Errorf("benign %q попал в Secrets(): %q", benign, secrets)
				}
			}
			out := ScrubSecrets("log "+tc.value, secrets)
			for _, leak := range tc.want {
				if strings.Contains(out, leak) {
					t.Errorf("секрет %q остался в %q", leak, out)
				}
			}
			for _, keep := range tc.visible {
				if !strings.Contains(out, keep) {
					t.Errorf("потеряно %q в %q", keep, out)
				}
			}
			if !strings.Contains(out, "***") {
				t.Errorf("нет маски в %q", out)
			}
		})
	}
}

// Cookie-поля разбираются на пары name=value: маскируется и пара, и значение,
// и вся строка целиком.
func TestSecretsCookieParsing(t *testing.T) {
	const value = "session=abc12345; csrf=def67890"
	for _, field := range []string{"Cookie", "Set-Cookie", "HTTP_COOKIE"} {
		t.Run(field, func(t *testing.T) {
			srv := &Server{Headers: map[string]string{field: value}}
			secrets := srv.Secrets()
			for _, want := range []string{
				value, "session=abc12345", "csrf=def67890", "abc12345", "def67890",
			} {
				if !slices.Contains(secrets, want) {
					t.Errorf("Secrets() потерял %q: %q", want, secrets)
				}
			}
			for _, text := range []string{
				field + ": " + value,
				"session=abc12345 and csrf=def67890",
				"left abc12345 right def67890 end",
			} {
				out := ScrubSecrets(text, secrets)
				for _, leak := range []string{"abc12345", "def67890"} {
					if strings.Contains(out, leak) {
						t.Errorf("секрет %q остался в %q", leak, out)
					}
				}
				if !strings.Contains(out, "***") {
					t.Errorf("нет маски в %q", out)
				}
			}
		})
	}
}

// Authorization: Bearer маскирует только токен (прежняя форма), Basic/Token/
// Digest — и остаток, и строку целиком.
func TestSecretsAuthorizationSchemes(t *testing.T) {
	bearer := (&Server{Headers: map[string]string{"Authorization": "Bearer tok-bearer-42"}}).Secrets()
	if !slices.Contains(bearer, "tok-bearer-42") {
		t.Fatalf("Bearer потерял токен: %q", bearer)
	}
	if slices.Contains(bearer, "Bearer tok-bearer-42") {
		t.Fatalf("Bearer добавил исходную строку: %q", bearer)
	}

	for _, tc := range []struct{ scheme, cred string }{
		{"Basic", "dXNlcjpwYXNz"},
		{"Token", "tok-scheme-42"},
		{"Digest", "digest-scheme-42"},
	} {
		t.Run(tc.scheme, func(t *testing.T) {
			full := tc.scheme + " " + tc.cred
			srv := &Server{Headers: map[string]string{"Authorization": full}}
			secrets := srv.Secrets()
			for _, want := range []string{tc.cred, full} {
				if !slices.Contains(secrets, want) {
					t.Errorf("Secrets() потерял %q: %q", want, secrets)
				}
			}
			out := ScrubSecrets("Authorization: "+full+" and "+tc.cred, secrets)
			if strings.Contains(out, full) || strings.Contains(out, tc.cred) || !strings.Contains(out, "***") {
				t.Fatalf("схема %s не замаскирована: %q", tc.scheme, out)
			}
		})
	}
}

// Секретное имя важнее пробелов и стоп-слов; сквозной путь через Server.Secrets.
func TestSecretsPriorityOverSpacesAndStopWords(t *testing.T) {
	srv := &Server{Env: map[string]string{"DB_PASSWORD": "production"}}
	secrets := srv.Secrets()
	if len(secrets) == 0 || !slices.Contains(secrets, "production") {
		t.Fatalf("Secrets() = %q, нет production", secrets)
	}
	out := ScrubSecrets("echo production", secrets)
	if strings.Contains(out, "production") || !strings.Contains(out, "***") {
		t.Fatalf("production не замаскирован: %q", out)
	}

	phrase := &Server{Env: map[string]string{"DB_PASSWORD": "correct horse battery"}}
	out = ScrubSecrets("echo correct horse battery", phrase.Secrets())
	if strings.Contains(out, "correct horse battery") || !strings.Contains(out, "***") {
		t.Fatalf("фраза-пароль не замаскирована: %q", out)
	}
}

// Инвариант ExplicitSecrets ⊆ Secrets на смешанном наборе env/headers, а
// benign-значения (включая MONKEY=banana_split) не попадают ни в один.
func TestSecretsExplicitSubset(t *testing.T) {
	srv := &Server{
		Env: map[string]string{
			"NODE_ENV":          "production",
			"MONKEY":            "banana_split",
			"API_TOKEN":         "token-value-123",
			"SSH_PASSPHRASE":    "super-passphrase-42",
			"AUTH_MODE":         "external",
			"UUID":              "550e8400-e29b-41d4-a716-446655440000",
			"QDRANT_COLLECTION": "codebase_c5dd46ace7c7",
		},
		Headers: map[string]string{
			"Accept":        "application/json",
			"Authorization": "Basic dXNlcjpwYXNz",
			"Cookie":        "session=abc12345; csrf=def67890",
			"AUTH_TYPE":     "basic",
		},
	}
	explicit := srv.ExplicitSecrets()
	secrets := srv.Secrets()
	if len(explicit) == 0 {
		t.Fatal("ExplicitSecrets() пуст")
	}
	for _, e := range explicit {
		if !slices.Contains(secrets, e) {
			t.Errorf("ExplicitSecrets %q отсутствует в Secrets(): %q", e, secrets)
		}
	}
	for _, benign := range []string{
		"production", "application/json", "banana_split", "external", "basic",
		"550e8400-e29b-41d4-a716-446655440000", "codebase_c5dd46ace7c7",
	} {
		if slices.Contains(explicit, benign) {
			t.Errorf("benign %q попал в ExplicitSecrets(): %q", benign, explicit)
		}
		if slices.Contains(secrets, benign) {
			t.Errorf("benign %q попал в Secrets(): %q", benign, secrets)
		}
	}
}

// isRandomToken пропускает допустимые в сегменте пути _/-, но по-прежнему
// отбрасывает стоп-слова, пробелы, UUID, хосты/адреса и низкую энтропию.
func TestIsRandomTokenPathAndBenign(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"Ab3dEf7" + "_hJk9m-Np2qRsTw", true},
		{strings.Repeat("abcdef", 6), true},
		{"codebase_c5dd46ace7c7", false},
		{"550e8400-e29b-41d4-a716-446655440000", false},
		{"my-service-2.api.internal.example.com", false},
		{"192.168.1.156", false},
		{"db.internal:6333", false},
		{"production", false},
		{"with space 12345678", false},
	}
	for _, tc := range cases {
		if got := isRandomToken(tc.value); got != tc.want {
			t.Errorf("isRandomToken(%q) = %v, want %v", tc.value, got, tc.want)
		}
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
		{`{"password":"root"}`, "root", `{"password":"***"}`},
	}
	for _, tc := range cases {
		if got := ScrubSecrets(tc.text, []string{tc.secret}); got != tc.want {
			t.Errorf("ScrubSecrets(%q, %q) = %q, want %q", tc.text, tc.secret, got, tc.want)
		}
	}
}
