package mcpserver

import (
	"encoding/gob"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testFingerprint = "0123456789abcdef0123456789abcdef"

// Кэш переживает запись и чтение: векторы каталога не считаются заново.
func TestVectorCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	docs := map[string][]float32{"alpha/find_symbol": {1, 0}, "alpha/echo": {0, 1}}
	if err := saveVectors(dir, testFingerprint, docs); err != nil {
		t.Fatalf("saveVectors: %v", err)
	}
	got, ok := loadVectors(dir, testFingerprint, len(docs))
	if !ok {
		t.Fatal("a freshly saved catalog must load")
	}
	if len(got) != len(docs) || got["alpha/find_symbol"][0] != 1 || got["alpha/echo"][1] != 1 {
		t.Fatalf("vectors differ: %+v", got)
	}
}

// Файл кэша — 0600, каталог — 0700: кэш не должен быть доступен другим
// пользователям, даже если каталог данных задан свободно.
func TestVectorCacheFileModes(t *testing.T) {
	requirePOSIX(t, "права 0600/0700 не отражаются в Mode Windows")
	dir := filepath.Join(t.TempDir(), "cache")
	docs := map[string][]float32{"alpha/find_symbol": {1, 0}}
	if err := saveVectors(dir, testFingerprint, docs); err != nil {
		t.Fatalf("saveVectors: %v", err)
	}
	if info, err := os.Stat(dir); err != nil {
		t.Fatalf("каталог кэша: %v", err)
	} else if info.Mode().Perm() != 0o700 {
		t.Fatalf("каталог кэша: mode=%04o, want 0700", info.Mode().Perm())
	}
	path := vectorCachePath(dir, testFingerprint)
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("файл кэша: %v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("файл кэша: mode=%04o, want 0600", info.Mode().Perm())
	}
	// После замены временный файл не остаётся в каталоге.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("в каталоге кэша лишние файлы: %v", entries)
	}
}

// Чужой формат, отпечаток или неполный каталог — отказ, а не тихое
// переиспользование векторов другой модели.
func TestVectorCacheRefusesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	path := vectorCachePath(dir, testFingerprint)
	if path == "" {
		t.Fatal("a long fingerprint must give a path")
	}
	writeFile := func(file vectorCacheFile) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := gob.NewEncoder(f).Encode(file); err != nil {
			t.Fatal(err)
		}
	}
	docs := map[string][]float32{"alpha/x": {1}}

	for name, file := range map[string]vectorCacheFile{
		"version":     {Version: vectorCacheVersion + 1, Fingerprint: testFingerprint, Wanted: 1, Docs: docs},
		"fingerprint": {Version: vectorCacheVersion, Fingerprint: "fedcba9876543210fedcba9876543210", Wanted: 1, Docs: docs},
		"wanted":      {Version: vectorCacheVersion, Fingerprint: testFingerprint, Wanted: 2, Docs: docs},
	} {
		writeFile(file)
		if _, ok := loadVectors(dir, testFingerprint, 1); ok {
			t.Fatalf("%s must be refused", name)
		}
	}
}

// Битый gob и отсутствующий файл — просто промах кэша: поиск пересчитает.
func TestVectorCacheRefusesCorruptAndMissing(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadVectors(dir, testFingerprint, 1); ok {
		t.Fatal("missing file must miss")
	}
	path := vectorCachePath(dir, testFingerprint)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a gob"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadVectors(dir, testFingerprint, 1); ok {
		t.Fatal("corrupt file must miss")
	}
}

// Выключенный кэш и отпечаток короче имени файла не дают пути: резать его —
// паника, а склеивать разные каталоги в один файл — тихий шум.
func TestVectorCachePathIsEmptyWhenOff(t *testing.T) {
	if got := vectorCachePath("", testFingerprint); got != "" {
		t.Fatalf("no directory means no cache, got %q", got)
	}
	if got := vectorCachePath(t.TempDir(), "short"); got != "" {
		t.Fatalf("a short fingerprint must disable the cache, got %q", got)
	}
	if got := vectorCachePath(t.TempDir(), testFingerprint); !strings.HasSuffix(got, ".gob") {
		t.Fatalf("a valid fingerprint must name a file, got %q", got)
	}
}

// Уборка удаляет только старые файлы кэша.
func TestPruneVectorCacheDropsOldFiles(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "vectors-old.gob")
	fresh := filepath.Join(dir, "vectors-fresh.gob")
	other := filepath.Join(dir, "raw-2026-01-01.jsonl")
	for _, p := range []string{old, fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Уборка смотрит на время изменения: старый файл — 40 дней назад.
	if err := os.Chtimes(old, time.Now().AddDate(0, 0, -40), time.Now().AddDate(0, 0, -40)); err != nil {
		t.Fatal(err)
	}
	if err := pruneVectorCache(dir); err != nil {
		t.Fatalf("pruneVectorCache: %v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old cache file must be gone: %v", err)
	}
	for _, p := range []string{fresh, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s must stay: %v", filepath.Base(p), err)
		}
	}
	if err := pruneVectorCache(""); err != nil {
		t.Fatalf("a disabled cache is not an error: %v", err)
	}
}
