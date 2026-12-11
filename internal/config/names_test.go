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
		{"keywords", false},
		{"monkey", false},
		{"hockey", false},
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

// Порог значения один с config/secrets.go: trim, снятие "Bearer " и длина
// от 8 символов.
func TestIsSecretValue(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"  Bearer tok-abcdefghij  ", true},
		{"short", false},
		{"        ", false},
	}
	for _, c := range cases {
		if got := IsSecretValue(c.value); got != c.want {
			t.Errorf("IsSecretValue(%q) = %v, want %v", c.value, got, c.want)
		}
	}
}
