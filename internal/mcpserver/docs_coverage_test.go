package mcpserver

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// These tests derive the facts the documentation repeats from the code, so the
// same gate passes on a branch that adds a meta-tool or bumps the release: no
// expected number is written down here. They are the doc-freshness step of
// scripts/docs-check.sh (go test ./internal/mcpserver -run 'TestDocs').

// docsRepoRoot is the checkout root: this package sits at internal/mcpserver.
func docsRepoRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %s: %v", root, err)
	}
	return root
}

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestDocsCoverage checks that every meta-tool the set lists and every field of
// config.Config is named where a reader looks for it, and that every stated
// meta-tool count matches the code.
func TestDocsCoverage(t *testing.T) {
	root := docsRepoRoot(t)

	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("the set lists no meta-tools")
	}

	metaTools := readDoc(t, filepath.Join(root, "docs", "en", "meta-tools.md"))
	glossary := readDoc(t, filepath.Join(root, "docs", "en", "glossary.md"))
	for _, name := range names {
		// list_resources and list_prompts share one heading; the name search
		// covers both.
		heading := regexp.MustCompile(`(?m)^#{2,4}\s+.*\b` + regexp.QuoteMeta(name) + `\b`)
		if !heading.MatchString(metaTools) {
			t.Errorf("docs/en/meta-tools.md: no heading names meta-tool %q", name)
		}
		if !strings.Contains(glossary, name) {
			t.Errorf("docs/en/glossary.md: meta-tool %q is not named", name)
		}
	}

	configDoc := readDoc(t, filepath.Join(root, "docs", "en", "configuration.md"))
	cfg := reflect.TypeOf(config.Config{})
	for i := 0; i < cfg.NumField(); i++ {
		key, _, _ := strings.Cut(cfg.Field(i).Tag.Get("json"), ",")
		if key == "" || key == "-" {
			continue
		}
		if !strings.Contains(configDoc, key) {
			t.Errorf("docs/en/configuration.md: config key %q is not documented", key)
		}
		entry := regexp.MustCompile(`(?m)^\*\*` + regexp.QuoteMeta(key) + `\*\*`)
		if !entry.MatchString(glossary) {
			t.Errorf("docs/en/glossary.md: config key %q has no **%s** entry", key, key)
		}
	}

	checkMetaToolCounts(t, root, len(names))
}

var metaToolCountWords = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6,
	"seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12,
	"один": 1, "одна": 1, "одного": 1, "два": 2, "две": 2, "двух": 2,
	"три": 3, "трёх": 3, "четыре": 4, "четырёх": 4, "пять": 5, "пяти": 5,
	"шесть": 6, "шести": 6, "семь": 7, "семи": 7, "восемь": 8, "восьми": 8,
	"девять": 9, "девяти": 9, "десять": 10, "десяти": 10,
	"одиннадцать": 11, "двенадцать": 12,
}

var (
	enMetaToolCount = regexp.MustCompile(`(?i)\b(one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve)\s+(?:MCP\s+)?(?:meta[-\s]?tools?|tools)\b`)
	// Go's \b is ASCII-only, so a Cyrillic word needs an explicit non-letter
	// prefix to stand in for it.
	ruMetaToolCount = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(один|одна|одного|два|две|двух|три|трёх|четыре|четырёх|пять|пяти|шесть|шести|семь|семи|восемь|восьми|девять|девяти|десять|десяти|одиннадцать|двенадцать)\s+мета[-\s]?(?:тул|инструмент)`)
	// Digits are checked too: a diagram label may say "9 meta tools" where the
	// prose says "nine". A bare "tools" is left out on purpose — "40 tools" on
	// a downstream page is not a meta-tool count; "MCP tools" still is.
	enMetaToolDigits = regexp.MustCompile(`(?i)\b(\d{1,3})\s+(?:MCP\s+(?:meta[-\s]?)?tools?|meta[-\s]?tools?)\b`)
	ruMetaToolDigits = regexp.MustCompile(`(\d{1,3})\s+мета[-\s]?(?:тул|инструмент)`)
)

// checkMetaToolCounts reads every page that states how many meta-tools there
// are and fails on a number other than want. \s+ spans newlines: the phrase may
// be wrapped.
func checkMetaToolCounts(t *testing.T, root string, want int) {
	t.Helper()
	stated := false
	patterns := []struct {
		re    *regexp.Regexp
		digit bool
	}{
		{enMetaToolCount, false}, {ruMetaToolCount, false},
		{enMetaToolDigits, true}, {ruMetaToolDigits, true},
	}
	for _, path := range docCountFiles(t, root) {
		content := readDoc(t, path)
		for _, p := range patterns {
			for _, loc := range p.re.FindAllStringSubmatchIndex(content, -1) {
				match := content[loc[2]:loc[3]]
				var got int
				if p.digit {
					n, err := strconv.Atoi(match)
					if err != nil {
						continue
					}
					got = n
				} else {
					var ok bool
					got, ok = metaToolCountWords[strings.ToLower(match)]
					if !ok {
						continue
					}
				}
				if got != want {
					line := strings.Count(content[:loc[0]], "\n") + 1
					t.Errorf("%s:%d: says %q, code lists %d meta-tools",
						path, line, docFragment(content[loc[0]:loc[1]]), want)
					continue
				}
				if strings.HasSuffix(path, filepath.Join("docs", "en", "meta-tools.md")) {
					stated = true
				}
			}
		}
	}
	if !stated {
		t.Errorf("docs/en/meta-tools.md: no meta-tool count matching the %d the code lists (words one..twelve or digits)", want)
	}
}

// docCountFiles is the set of pages that may state the meta-tool count:
// READMEs, both language trees (history is not under them) and the diagram
// specs, whose labels repeat the number.
func docCountFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	for _, lang := range []string{"en", "ru"} {
		dir := filepath.Join(root, "docs", lang)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".md") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	diagrams, err := filepath.Glob(filepath.Join(root, "docs", "diagrams", "*.json"))
	if err != nil {
		t.Fatalf("diagram specs: %v", err)
	}
	files = append(files, filepath.Join(root, "README.md"), filepath.Join(root, "README.ru.md"))
	files = append(files, diagrams...)
	sort.Strings(files)
	return files
}

func docFragment(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}

// normalizeVersion splits a release tag into the version the release artifacts
// carry and the base version the supported-version line names. The suffix stays
// on the tag version: release.yml and goreleaser use the tag verbatim, so
// v0.7.0-improved ships mcprig:0.7.0-improved-slim and
// mcprig_0.7.0-improved_linux_amd64.tar.gz, while SECURITY talks about 0.7.x.
func normalizeVersion(raw string) (tag, base string) {
	tag = strings.TrimPrefix(strings.TrimSpace(raw), "v")
	base = strings.TrimSuffix(strings.TrimSuffix(tag, "-baseline"), "-improved")
	return tag, base
}

// docsTagVersion is the newest tag as the release artifacts spell it.
func docsTagVersion(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "-C", filepath.Join("..", ".."), "describe", "--tags", "--abbrev=0").Output()
	if err != nil {
		t.Skipf("git describe: %v", err)
	}
	tag, _ := normalizeVersion(string(out))
	if tag == "" {
		t.Skip("no release tag")
	}
	return tag
}

func TestDocsVersionNormalize(t *testing.T) {
	for _, tc := range []struct{ raw, tag, base string }{
		{"v0.6.7", "0.6.7", "0.6.7"},
		{"v0.7.0-improved", "0.7.0-improved", "0.7.0"},
		{"v0.7.0-baseline", "0.7.0-baseline", "0.7.0"},
	} {
		tag, base := normalizeVersion(tc.raw)
		if tag != tc.tag || base != tc.base {
			t.Errorf("normalizeVersion(%q) = %q, %q; want %q, %q", tc.raw, tag, base, tc.tag, tc.base)
		}
	}
}

// TestDocsVersionPins checks that the release the tag names is the one every
// page installs, and that no other version is pinned next to it.
func TestDocsVersionPins(t *testing.T) {
	root := docsRepoRoot(t)
	tag := docsTagVersion(t)
	_, base := normalizeVersion(tag)
	parts := strings.Split(base, ".")
	if len(parts) < 3 {
		t.Skipf("release tag %q is not X.Y.Z", tag)
	}
	majorMinor := parts[0] + "." + parts[1]

	for _, path := range []string{filepath.Join(root, "README.md"), filepath.Join(root, "README.ru.md")} {
		content := readDoc(t, path)
		archive := "releases/download/v" + tag + "/mcprig_" + tag + "_"
		if !strings.Contains(content, archive) {
			t.Errorf("%s: no release archive %q", path, archive)
		}
		for _, m := range regexp.MustCompile(`releases/download/v(\d+\.\d+\.\d+(?:-(?:baseline|improved))?)`).FindAllStringSubmatch(content, -1) {
			if m[1] != tag {
				t.Errorf("%s: release link pins v%s, want v%s", path, m[1], tag)
			}
		}
	}

	for _, path := range []string{filepath.Join(root, "docs", "en", "install.md"), filepath.Join(root, "docs", "ru", "install.md")} {
		content := readDoc(t, path)
		for _, want := range []string{"mcprig:" + tag + "-slim", "mcprig:" + tag + "-full", "VERSION=" + tag} {
			if !strings.Contains(content, want) {
				t.Errorf("%s: no %q", path, want)
			}
		}
		for _, m := range regexp.MustCompile(`mcprig:(\d+\.\d+\.\d+(?:-(?:baseline|improved))?)-`).FindAllStringSubmatch(content, -1) {
			if m[1] != tag {
				t.Errorf("%s: image tag pins %s, want %s", path, m[1], tag)
			}
		}
	}

	securityPath := filepath.Join(root, "SECURITY.md")
	security := readDoc(t, securityPath)
	wantSupported := majorMinor + ".x"
	if !strings.Contains(security, wantSupported) {
		t.Errorf("%s: supported version %q is not stated", securityPath, wantSupported)
	}
	for _, m := range regexp.MustCompile(`(\d+\.\d+)\.x`).FindAllStringSubmatch(security, -1) {
		if m[1] != majorMinor {
			t.Errorf("%s: supported version %s.x, want %s", securityPath, m[1], wantSupported)
		}
	}
}
