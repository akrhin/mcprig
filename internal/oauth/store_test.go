package oauth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestKeyDeterministicAndHashed(t *testing.T) {
	k := Key("fs", "https://example.com/mcp")
	if len(k) != 32 {
		t.Fatalf("len(Key) = %d, want 32", len(k))
	}
	sum := sha256.Sum256([]byte("fs\x00https://example.com/mcp"))
	want := hex.EncodeToString(sum[:])[:32]
	if k != want {
		t.Fatalf("Key = %q, want %q", k, want)
	}
	if Key("fs", "https://example.com/mcp") != k {
		t.Fatal("Key не детерминирован")
	}
	if Key("other", "https://example.com/mcp") == k || Key("fs", "https://other/mcp") == k {
		t.Fatal("Key не зависит от имени и URL")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	tok := &oauth2.Token{
		AccessToken:  "access",
		RefreshToken: "refresh",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour).Round(time.Second),
	}
	key := Key("fs", "https://example.com/mcp")
	if err := s.Save(key, tok); err != nil {
		t.Fatal(err)
	}

	got, ok := s.Load(key)
	if !ok {
		t.Fatal("Load не нашёл сохранённый токен")
	}
	if got.AccessToken != tok.AccessToken || got.RefreshToken != tok.RefreshToken ||
		got.TokenType != tok.TokenType || !got.Expiry.Equal(tok.Expiry) {
		t.Fatalf("Load = %+v, want %+v", got, tok)
	}

	// Новый Store видит записанное.
	s2, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Load(key); !ok {
		t.Fatal("после переоткрытия токен потерян")
	}
}

func TestStoreConcurrentSave(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				key := Key("server", string(rune('a'+i))+string(rune('0'+j)))
				if err := s.Save(key, &oauth2.Token{AccessToken: key}); err != nil {
					t.Errorf("Save: %v", err)
					return
				}
			}
		}(i)
	}
	wg.Wait()

	s2, err := OpenStore(s.dir)
	if err != nil {
		t.Fatalf("файл повреждён конкурентной записью: %v", err)
	}
	data, err := os.ReadFile(s2.path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]*oauth2.Token
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("невалидный JSON после конкурентных Save: %v", err)
	}
	if len(m) != 80 {
		t.Fatalf("записано %d токенов, want 80", len(m))
	}
}

func TestOpenStoreCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := OpenStore(dir)
	if err == nil {
		t.Fatal("ожидалась ошибка на битом файле")
	}
	if !contains(err.Error(), path) {
		t.Fatalf("ошибка без пути к файлу: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Права 0600 — Unix-свойство; на Windows их держит DACL (platform.ProtectFile).
func TestStoreFileMode0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: права 0600 проверяет DACL platform.ProtectFile")
	}
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Key("fs", "https://example.com/mcp"), &oauth2.Token{AccessToken: "a"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "oauth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("права файла = %o, want 600", perm)
	}
}

// Сбой записи не оставляет новое состояние в памяти: старый токен цел, новый
// ключ не появился, временный файл убран, а после снятия блокера Save идёт.
func TestStoreSaveRollsBackOnWriteError(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := Key("fs", "https://example.com/mcp")
	old := &oauth2.Token{AccessToken: "old", RefreshToken: "r-old"}
	if err := s.Save(key, old); err != nil {
		t.Fatal(err)
	}

	// Непустой каталог на месте oauth.json: rename временного файла не пройдёт.
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.path, "child"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	newTok := &oauth2.Token{AccessToken: "new", RefreshToken: "r-new"}
	if err := s.Save(key, newTok); err == nil || !contains(err.Error(), "oauth: записать") {
		t.Fatalf("Save поверх каталога: %v", err)
	}
	if got, ok := s.Load(key); !ok || got.AccessToken != old.AccessToken || got.RefreshToken != old.RefreshToken {
		t.Fatalf("после сбоя записи Load = %+v, %v; ждали %+v", got, ok, old)
	}
	key2 := Key("fs", "https://example.com/mcp2")
	if err := s.Save(key2, &oauth2.Token{AccessToken: "two"}); err == nil {
		t.Fatal("Save нового ключа поверх каталога прошёл")
	}
	if got, ok := s.Load(key2); ok {
		t.Fatalf("после сбоя записи новый ключ остался в памяти: %+v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if contains(ent.Name(), ".oauth.json.tmp-") {
			t.Fatalf("после ошибки остался временный файл: %s", ent.Name())
		}
	}

	if err := os.RemoveAll(s.path); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(key, newTok); err != nil {
		t.Fatalf("Save после снятия блокера: %v", err)
	}
	if got, ok := s.Load(key); !ok || got.AccessToken != newTok.AccessToken {
		t.Fatalf("после восстановления Load = %+v, %v", got, ok)
	}
	s2, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore после восстановления: %v", err)
	}
	if got, ok := s2.Load(key); !ok || got.AccessToken != newTok.AccessToken {
		t.Fatalf("после переоткрытия Load = %+v, %v; ждали new", got, ok)
	}
}

// Сбой записи не оставляет новые регистрационные данные клиента в памяти:
// старые целы, новый ключ не появился, а после снятия блокера SaveClient идёт.
func TestStoreSaveClientRollsBackOnWriteError(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := Key("fs", "https://example.com/mcp")
	old := ClientInfo{ClientID: "old-client", TokenURL: "https://example.com/old-token"}
	if err := s.SaveClient(key, old); err != nil {
		t.Fatal(err)
	}

	// Непустой каталог на месте oauth-clients.json: rename не пройдёт.
	if err := os.Remove(s.clientsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.clientsPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.clientsPath, "child"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	updated := ClientInfo{ClientID: "new-client", ClientSecret: "new-secret", TokenURL: "https://example.com/new-token"}
	if err := s.SaveClient(key, updated); err == nil || !contains(err.Error(), "oauth: записать") {
		t.Fatalf("SaveClient поверх каталога: %v", err)
	}
	if got, ok := s.LoadClient(key); !ok || got != old {
		t.Fatalf("после сбоя записи LoadClient = %+v, %v; ждали %+v", got, ok, old)
	}
	key2 := Key("fs", "https://example.com/mcp2")
	if err := s.SaveClient(key2, ClientInfo{ClientID: "two", TokenURL: "https://example.com/two-token"}); err == nil {
		t.Fatal("SaveClient нового ключа поверх каталога прошёл")
	}
	if got, ok := s.LoadClient(key2); ok {
		t.Fatalf("после сбоя записи новый клиент остался в памяти: %+v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if contains(ent.Name(), ".oauth-clients.json.tmp-") {
			t.Fatalf("после ошибки остался временный файл: %s", ent.Name())
		}
	}

	if err := os.RemoveAll(s.clientsPath); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveClient(key, updated); err != nil {
		t.Fatalf("SaveClient после снятия блокера: %v", err)
	}
	if got, ok := s.LoadClient(key); !ok || got != updated {
		t.Fatalf("после восстановления LoadClient = %+v, %v", got, ok)
	}
	s2, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore после восстановления: %v", err)
	}
	if got, ok := s2.LoadClient(key); !ok || got != updated {
		t.Fatalf("после переоткрытия LoadClient = %+v, %v; ждали new", got, ok)
	}
}
