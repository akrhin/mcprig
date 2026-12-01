package mcpserver

import (
	"encoding/gob"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// vectorCacheVersion меняется, когда меняется смысл файла: старые файлы тогда
// не читаются, а не переиспользуются молча.
const vectorCacheVersion = 1

// vectorCacheFile — то, что лежит на диске: отпечаток и векторы каталога.
// Векторы — чистая функция от модели и текстов, поэтому файл переживает
// рестарт, а ключ обязан включать и формат, и модель, и тексты: иначе векторы
// чужой модели той же размерности становятся шумом без единой ошибки в логе.
type vectorCacheFile struct {
	Version     int
	Fingerprint string
	Wanted      int
	Docs        map[string][]float32
}

// vectorCachePath returns the file for a fingerprint, or "" when the disk cache
// is off. A fingerprint shorter than the name prefix is not a key: cutting it
// would both panic and collide, so the cache stays off.
func vectorCachePath(cacheDir, fingerprint string) string {
	if cacheDir == "" || len(fingerprint) < 16 {
		return ""
	}
	return filepath.Join(cacheDir, "vectors-"+fingerprint[:16]+".gob")
}

// loadVectors reads a cached catalog. A missing, short or corrupt file is not
// an error worth reporting: the caller simply warms the cache again.
func loadVectors(cacheDir, fingerprint string, want int) (map[string][]float32, bool) {
	path := vectorCachePath(cacheDir, fingerprint)
	if path == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var file vectorCacheFile
	if err := gob.NewDecoder(f).Decode(&file); err != nil {
		return nil, false
	}
	if file.Version != vectorCacheVersion || file.Fingerprint != fingerprint || file.Wanted != want || len(file.Docs) != want {
		return nil, false
	}
	return file.Docs, true
}

// saveVectors writes the catalog next to the history. Write-to-temp plus rename
// means an interrupted process leaves no half file to trust. A cache that is
// off is not a failure; every other error is the caller's to report.
func saveVectors(cacheDir, fingerprint string, docs map[string][]float32) error {
	path := vectorCachePath(cacheDir, fingerprint)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(cacheDir, ".vectors-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	enc := gob.NewEncoder(tmp)
	err = enc.Encode(vectorCacheFile{Version: vectorCacheVersion, Fingerprint: fingerprint, Wanted: len(docs), Docs: docs})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("кэш векторов: %w", err)
	}
	return nil
}

// pruneVectorCache drops files older than a month: the fingerprint changes with
// the catalog, so old files are only ever dead weight. One unreadable entry does
// not stop the rest of the sweep; the first failure is returned.
func pruneVectorCache(cacheDir string) error {
	if cacheDir == "" {
		return nil
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		if len(name) < 8 || name[:8] != "vectors-" || filepath.Ext(name) != ".gob" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(cacheDir, name)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
