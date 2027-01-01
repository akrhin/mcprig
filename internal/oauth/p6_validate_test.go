package oauth

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestP6ValidateStoreMissingIsNormal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	if err := ValidateStore(dir); err != nil {
		t.Fatalf("отсутствующий каталог — норма: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("ValidateStore создал каталог: %v", err)
	}
	if err := ValidateStore(""); err == nil {
		t.Fatal("пустой каталог должен быть ошибкой")
	}
}

func TestP6ValidateStoreEmptyAndValidNoWrite(t *testing.T) {
	dir := t.TempDir()
	oauthPath := filepath.Join(dir, "oauth.json")
	clientsPath := filepath.Join(dir, "oauth-clients.json")
	if err := os.WriteFile(oauthPath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clientsPath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStore(dir); err != nil {
		t.Fatalf("пустые файлы — норма: %v", err)
	}

	write := `{"k":{"access_token":"` + strings.Repeat("s", 12) + `","token_type":"Bearer"}}`
	if err := os.WriteFile(oauthPath, []byte(write), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clientsPath, []byte(`{"k":{"client_id":"id","token_url":"https://example.test/token"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(oauthPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStore(dir); err != nil {
		t.Fatalf("валидный store: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(oauthPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Fatalf("ValidateStore поменял права: %o, want 644", perm)
		}
	}
}

func TestP6ValidateStoreCorruptNoSecretLeak(t *testing.T) {
	secret := strings.Repeat("z", 16)
	cases := []struct {
		name string
		file string
		body string
	}{
		{"oauth.json", "oauth.json", `{"k":{"access_token":"` + secret + `"`},
		{"oauth-clients.json", "oauth-clients.json", `{"k":{"client_id":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			err := ValidateStore(dir)
			if err == nil {
				t.Fatalf("битый %s прошёл ValidateStore", tc.file)
			}
			if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "повреждён") {
				t.Fatalf("ошибка без пути/признака повреждения: %v", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("ошибка раскрыла значение из файла: %v", err)
			}
			if _, openErr := OpenStore(dir); openErr == nil {
				t.Fatalf("OpenStore принял битый %s", tc.file)
			}
			if body, readErr := os.ReadFile(path); readErr != nil || string(body) != tc.body {
				t.Fatalf("ValidateStore изменил файл: %q, %v", body, readErr)
			}
		})
	}
}

func TestP6ValidateStoreInvalidExpiryNoRawValue(t *testing.T) {
	const synthetic = "SYNTH_EXPIRY_VALUE_" + "7f3a"
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth.json")
	body := `{"k":{"access_token":"opaque","expiry":"` + synthetic + `"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	err := ValidateStore(dir)
	if err == nil {
		t.Fatal("невалидный expiry прошёл ValidateStore")
	}
	if strings.Contains(err.Error(), synthetic) {
		t.Fatalf("ValidateStore вывел значение expiry из файла: %v", err)
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "повреждён") || !strings.Contains(err.Error(), "неверный формат JSON") {
		t.Fatalf("ошибка без пути/безопасной категории: %v", err)
	}
	if _, openErr := OpenStore(dir); openErr == nil {
		t.Fatal("OpenStore принял невалидный expiry")
	}
}

func TestP6ValidateStoreUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: права 0000 проверяет DACL")
	}
	if os.Geteuid() == 0 {
		t.Skip("root читает файл с правами 0000")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth.json")
	if err := os.WriteFile(path, []byte(`{"k":{"access_token":"`+strings.Repeat("v", 16)+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	err := ValidateStore(dir)
	if err == nil {
		t.Fatal("нечитаемый oauth.json прошёл ValidateStore")
	}
	if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "прочитать") {
		t.Fatalf("ошибка без пути/причины чтения: %v", err)
	}
	if strings.Contains(err.Error(), strings.Repeat("v", 16)) {
		t.Fatalf("ошибка раскрыла значение: %v", err)
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if perm := info.Mode().Perm(); perm != 0o000 {
		t.Fatalf("ValidateStore поменял права нечитаемого файла: %o", perm)
	}
	if _, openErr := OpenStore(dir); openErr == nil {
		t.Fatal("OpenStore прочитал файл с правами 0000")
	}
}
