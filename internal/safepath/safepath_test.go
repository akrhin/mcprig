package safepath

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	for _, s := range []string{"a", "set1", "my-set", "a_b", "0", strings.Repeat("a", 64)} {
		if !Name(s) {
			t.Fatalf("Name(%q) = false, ожидалось true", s)
		}
	}
	for _, s := range []string{"", "..", ".", "a/b", "../x", "/etc", "Set", "set.", "-x", "a b", "a\x00b", strings.Repeat("a", 65)} {
		if Name(s) {
			t.Fatalf("Name(%q) = true, ожидалось false", s)
		}
	}
}

func TestPath(t *testing.T) {
	good := []string{"/", "/a/b", "/a/b/raw-2026-11-17.jsonl"}
	bad := []string{"", "a/b", "../etc", "/a/../b", "/a\x00b", "a/../b"}
	if filepath.Separator == '\\' {
		// Windows: абсолютный путь — с буквой диска или UNC; "/" не абсолютен.
		good = []string{`C:\`, `C:\a\b`, `C:\a\b\raw-2026-11-17.jsonl`, `\\server\share\dir`, `C:/a/b`}
		bad = append(bad, `C:\a\..\b`, `C:/a/../b`, `C:relative`, `a\b`, `\a\b`)
	}
	for _, p := range good {
		if !Path(p) {
			t.Fatalf("Path(%q) = false, ожидалось true", p)
		}
	}
	for _, p := range bad {
		if Path(p) {
			t.Fatalf("Path(%q) = true, ожидалось false", p)
		}
	}
}

func TestJoin(t *testing.T) {
	good := []struct {
		root string
		segs []string
		want string
	}{
		{"/data", []string{"sets", "main"}, filepath.FromSlash("/data/sets/main")},
		{"/data/", []string{"sets", "main"}, filepath.FromSlash("/data/sets/main")},
		{"/", []string{"sets", "main"}, filepath.FromSlash("/sets/main")},
	}
	if filepath.Separator == '\\' {
		good = append(good, struct {
			root string
			segs []string
			want string
		}{`C:\`, []string{"sets", "main"}, `C:\sets\main`})
	}
	for _, tc := range good {
		got, err := Join(tc.root, tc.segs...)
		if err != nil || got != tc.want {
			t.Fatalf("Join(%q, %q) = %q, %v; ждали %q", tc.root, tc.segs, got, err, tc.want)
		}
		if !filepath.IsAbs(got) && filepath.IsAbs(tc.root) {
			t.Fatalf("Join(%q, %q) не абсолютный: %q", tc.root, tc.segs, got)
		}
	}
	if got, err := Join("/data"); err != nil || got != filepath.FromSlash("/data") {
		t.Fatalf("Join без сегментов = %q, %v", got, err)
	}
	for _, seg := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "a\nb", "../x"} {
		if got, err := Join("/data", "sets", seg); err == nil || got != "" {
			t.Fatalf("Join(/data, sets, %q) = %q, %v; ждали ошибку", seg, got, err)
		}
	}
	if got, err := Join("", "sets", "main"); err == nil || got != "" {
		t.Fatalf("Join с пустым root = %q, %v; ждали ошибку", got, err)
	}
}
