package config

import "testing"

// Имя поля маскируется по целому слову: KEY внутри «monkey» или «keywords» —
// не повод портить обычные данные инструмента.
func TestIsSecretName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"authorization", true},
		{"api_key", true},
		{"apikey", true},
		{"APIKey", true},
		{"API_TOKEN", true},
		{"KEYS", true},
		{"tokens", true},
		{"passwords", true},
		{"apikeys", true},
		{"client_secret", true},
		{"accessToken", true},
		{"QBITTORRENT_PASSWORD", true},
		{"X-Api-Key", true},
		{"private-key", true},
		{"publicKey", true},
		{"keyPrefix", true},
		{"PGPASSWORD", true},
		{"DB_PASS", true},
		{"SSH_PASSPHRASE", true},
		{"DB_PW", true},
		{"DBPASS", true},
		{"MYSQLPWD", true},
		{"GITHUBTOKEN", true},
		{"APISECRET", true},
		{"PASSCODE", true},
		{"CREDENTIALS", true},
		{"PWD", true},
		{"PW", true},
		{"keywords", false},
		{"monkey", false},
		{"hockey", false},
		{"COMPASS", false},
		{"BYPASS", false},
		{"SURPASS", false},
		{"PASSPORT", false},
		// Документный ключ под именем с цифрой не маскируется: слово KEY
		// должно стоять целиком, иначе «key1» и «key2» портят обычные данные.
		{"key1", false},
		{"username", false},
		{"user", false},
		{"url", false},
		{"value", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsSecretName(c.name); got != c.want {
			t.Errorf("IsSecretName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

// Значение маскируется по явной форме, а не по длине: известные префиксы
// токенов, high-entropy строка без формы URL/пути/хоста/IP и URL с учётными
// данными. Слово, число, URL, путь, хост и IP остаются видимыми.
func TestIsSecretValue(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"  Bearer tok-abcdefghij  ", true},
		{"sk-live-abcdefghijkl", true},
		{"ghp_abcdefghijklmnop", true},
		{"ghs_abcdefghijklmnop", true},
		{"glpat-abcdefghijkl", true},
		{"arc_abcdefghijkl", true},
		{"xoxb-abcdefghijkl", true},
		{"AKIA-not-a-real-key", true},
		{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2ln", true},
		{"9f86d081884c7d659a2feaa0c55ad015", true},
		{"Zx9Qm2Lp7Rt4Vw8Kb3Nc6Df5Gh1", true},
		{"postgres://user:pass@db:5432/app", true},
		{"user:pass@db:5432/app", true},
		{"https://token@host", true},
		{"user@example.com", false},
		{"https://example.com/path?q=1", false},
		{"http://192.168.1.139:8888", false},
		{"/home/sintez/.config/ticktick/.env", false},
		{"qbittorrent:8080", false},
		{"192.168.1.156", false},
		{"20261211123456", false},
		{"commafeed.example.com", false},
		{"visible_value", false},
		{"instance_2_replica_set_name", false},
		{"short", false},
		{"        ", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsSecretValue(c.value); got != c.want {
			t.Errorf("IsSecretValue(%q) = %v, want %v", c.value, got, c.want)
		}
	}
}
