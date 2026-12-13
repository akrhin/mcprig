package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// assetSpec — файл релиза в тестовом сервере: имя и путь, по которому он
// отдаётся (абсолютный URL собирается из хоста запроса).
type assetSpec struct {
	name string
	path string
}

// entry — запись тестового tar.gz.
type entry struct {
	name string
	typ  byte
	body []byte
}

func archiveName() string {
	return fmt.Sprintf("mcprig_0.10.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
}

func buildArchive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: typ}
		if typ != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func checksumsFor(name string, blob []byte) []byte {
	sum := sha256.Sum256(blob)
	return []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
}

// testServer отдаёт releases/latest и файлы по путям из files.
func testServer(t *testing.T, tag string, prerelease, draft bool, assets []assetSpec, files map[string][]byte) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/akrhin/mcprig/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept: want application/vnd.github+json, got %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "mcprig/0.9.5" {
			t.Errorf("User-Agent: want mcprig/0.9.5, got %q", got)
		}
		type assetJSON struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		}
		list := make([]assetJSON, 0, len(assets))
		for _, a := range assets {
			list = append(list, assetJSON{Name: a.name, URL: "http://" + r.Host + a.path})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":   tag,
			"prerelease": prerelease,
			"draft":      draft,
			"body":       "заметки к релизу",
			"assets":     list,
		})
	})
	for p, body := range files {
		body := body
		mux.HandleFunc(p, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(body)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(Client{API: srv.URL, Version: "0.9.5", HTTP: srv.Client()})
}

// applyServer — сервер с одним корректным релизом; sums подменяются снаружи.
func applyServer(t *testing.T, blob, sums []byte) *Client {
	t.Helper()
	name := archiveName()
	return testServer(t, "v0.10.0", false, false, []assetSpec{
		{name, "/dl/" + name},
		{"checksums.txt", "/dl/checksums.txt"},
	}, map[string][]byte{
		"/dl/" + name:       blob,
		"/dl/checksums.txt": sums,
	})
}

func newTarget(t *testing.T, body string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "mcprig")
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return target
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLatestParsesRelease(t *testing.T) {
	c := testServer(t, "v0.10.0", false, false, []assetSpec{
		{"mcprig_0.10.0_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz", "/dl/a"},
		{"checksums.txt", "/dl/b"},
	}, nil)
	rel, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != "v0.10.0" || rel.Version != "0.10.0" {
		t.Errorf("тег: want v0.10.0/0.10.0, got %q/%q", rel.Tag, rel.Version)
	}
	if len(rel.Assets) != 2 {
		t.Fatalf("assets: want 2, got %d", len(rel.Assets))
	}
	if rel.Assets[1].Name != "checksums.txt" || rel.Assets[1].URL == "" {
		t.Errorf("asset: got %+v", rel.Assets[1])
	}
	if rel.Notes != "заметки к релизу" {
		t.Errorf("notes: got %q", rel.Notes)
	}
}

func TestLatestRejects(t *testing.T) {
	t.Run("prerelease", func(t *testing.T) {
		c := testServer(t, "v0.10.0-rc1", true, false, nil, nil)
		if _, err := c.Latest(context.Background()); err == nil {
			t.Fatal("пре-релиз принят")
		}
	})
	t.Run("status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		defer srv.Close()
		c := New(Client{API: srv.URL, Version: "0.9.5", HTTP: srv.Client()})
		if _, err := c.Latest(context.Background()); err == nil {
			t.Fatal("ответ не 200 принят")
		}
	})
}

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
		fail bool
	}{
		{"0.9.5", "0.10.0", -1, false},
		{"v1.0.0", "1.0.0", 0, false},
		{"1.2.3", "1.2.4", -1, false},
		{"2.0.0", "1.9.9", 1, false},
		{"dev", "1.0.0", 0, true},
		{"0.9", "0.9.0", 0, true},
		{"0.9.5-baseline", "0.9.5", 0, true},
	} {
		got, err := CompareVersions(tc.a, tc.b)
		if tc.fail {
			if err == nil {
				t.Errorf("%q vs %q: want error, got %d", tc.a, tc.b, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q vs %q: %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q vs %q: want %d, got %d", tc.a, tc.b, tc.want, got)
		}
	}
}

func TestApplyReplacesTarget(t *testing.T) {
	bin := []byte("#!/bin/sh\necho new\n")
	blob := buildArchive(t,
		entry{name: "mcprig", body: bin},
		entry{name: "README.md", body: []byte("readme")},
		entry{name: "deploy/", typ: tar.TypeDir},
	)
	c := applyServer(t, blob, checksumsFor(archiveName(), blob))
	target := newTarget(t, "old")

	res, err := c.Apply(context.Background(), mustLatest(t, c), target)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "0.9.5" || res.To != "0.10.0" || res.Path != target {
		t.Errorf("результат: got %+v", res)
	}
	if got := readFile(t, target); got != string(bin) {
		t.Errorf("содержимое: got %q", got)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("права: want 0755, got %o", got)
	}
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("рядом остались лишние файлы: %v", entries)
	}
}

func TestApplyRejectsWrongChecksum(t *testing.T) {
	blob := buildArchive(t, entry{name: "mcprig", body: []byte("new")})
	sums := []byte(strings.Repeat("0", 64) + "  " + archiveName() + "\n")
	c := applyServer(t, blob, sums)
	target := newTarget(t, "old")
	if _, err := c.Apply(context.Background(), mustLatest(t, c), target); err == nil {
		t.Fatal("неверная сумма принята")
	}
	if got := readFile(t, target); got != "old" {
		t.Errorf("target изменён: %q", got)
	}
}

func TestApplyRejectsBadArchive(t *testing.T) {
	for _, tc := range []struct {
		name string
		blob []byte
	}{
		{"без mcprig", buildArchive(t, entry{name: "README.md", body: []byte("x")})},
		{"выход за корень", buildArchive(t,
			entry{name: "mcprig", body: []byte("new")},
			entry{name: "../evil", body: []byte("x")},
		)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := applyServer(t, tc.blob, checksumsFor(archiveName(), tc.blob))
			target := newTarget(t, "old")
			if _, err := c.Apply(context.Background(), mustLatest(t, c), target); err == nil {
				t.Fatal("плохой архив принят")
			}
			if got := readFile(t, target); got != "old" {
				t.Errorf("target изменён: %q", got)
			}
		})
	}
}

func TestApplyMissingAsset(t *testing.T) {
	c := testServer(t, "v0.10.0", false, false, []assetSpec{
		{"checksums.txt", "/dl/checksums.txt"},
	}, map[string][]byte{"/dl/checksums.txt": []byte("")})
	_, err := c.Apply(context.Background(), mustLatest(t, c), newTarget(t, "old"))
	if err == nil {
		t.Fatal("релиз без сборки принят")
	}
	if !strings.Contains(err.Error(), runtime.GOOS) || !strings.Contains(err.Error(), runtime.GOARCH) {
		t.Errorf("ошибка не называет платформу: %v", err)
	}
}

func TestApplyRejectsSymlink(t *testing.T) {
	bin := []byte("new")
	blob := buildArchive(t, entry{name: "mcprig", body: bin})
	c := applyServer(t, blob, checksumsFor(archiveName(), blob))
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "mcprig")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	_, err := c.Apply(context.Background(), mustLatest(t, c), link)
	if err == nil {
		t.Fatal("символическая ссылка принята")
	}
	if !strings.Contains(err.Error(), "символическая") {
		t.Errorf("ошибка не объясняет причину: %v", err)
	}
	if got := readFile(t, real); got != "old" {
		t.Errorf("файл за ссылкой изменён: %q", got)
	}
}

func mustLatest(t *testing.T, c *Client) *Release {
	t.Helper()
	rel, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rel
}
