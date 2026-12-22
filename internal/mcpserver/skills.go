package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.yaml.in/yaml/v3"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/toollock"
)

// Skills come from two places: the embed tree (read once at the first
// Server()) and, when the set enables them, a data directory read again on
// Reload. Every skill is a directory with a SKILL.md; all files of that
// directory are resources, byte-for-byte.
const (
	skillsExtension   = "io.modelcontextprotocol/skills"
	skillServerID     = "mcprig"
	skillURIPrefix    = "skill://" + skillServerID + "/"
	skillRootDir      = "skilldata"
	skillFileName     = "SKILL.md"
	skillTTLMs        = 60000
	skillCacheScope   = "public"
	skillMaxResources = 512
	skillMaxTotalSize = 16 << 20
	skillMaxDescLen   = 1024
)

//go:embed all:skilldata
var skillFS embed.FS

var skillDigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidateSkillName applies the Skills extension name rule. The SDK server
// validates every entry of a page with this same rule in AddHandlers, so the
// admission gate must be at least as strict: a name mcprig admitted but the SDK
// rejects would turn the whole skills/list into Internal Error instead of
// skipping that entry.
func ValidateSkillName(name string) error {
	invalid := fmt.Errorf("name %q must match: 1..64 lowercase Unicode letters, numbers or non-consecutive hyphens, no leading or trailing hyphen", name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return invalid
	}
	if name != strings.ToLower(name) || strings.HasPrefix(name, "-") ||
		strings.HasSuffix(name, "-") || strings.Contains(name, "--") {
		return invalid
	}
	for _, r := range name {
		if r != '-' && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return invalid
		}
	}
	return nil
}

// validateSkillURI mirrors the SDK's URI gate. Admission has to reject these
// per entry for the same reason as ValidateSkillName: AddHandlers validates the
// whole page, and one query, fragment, bad escape or dot segment would fail the
// entire skills/list.
func validateSkillURI(raw string) error {
	invalid := fmt.Errorf("invalid resource URI %q", raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || strings.Contains(raw, "#") {
		return invalid
	}
	if u.Scheme == "skill" && (u.Host == "" || u.User != nil || u.Port() != "") {
		return invalid
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return invalid
		}
	}
	return nil
}

// ValidateSkillRelPath reports whether rel can be a resource path inside a
// skill directory: clean relative segments only, no query, fragment, backslash
// or invalid escape. The panel uses it so a saved skill is loadable and the SDK
// accepts its URIs.
func ValidateSkillRelPath(rel string) error {
	bad := fmt.Errorf("path %q cannot be a skill resource URI", rel)
	if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.Contains(rel, `\`) ||
		strings.ContainsAny(rel, "?#") {
		return bad
	}
	for _, segment := range strings.Split(rel, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return bad
		}
	}
	if _, err := url.Parse("skill://probe/" + rel); err != nil {
		return bad
	}
	return nil
}

// skillEntry is the domain skill of the proxy: Frontmatter and Resources use
// the canonical downstream types, because the client compares the frontmatter
// served by skills/list and skills/get with the YAML in SKILL.md key-for-key
// (frontmatterDifferences), so every field survives unchanged. The SDK types
// are converted back in skillToSDK, so the domain types have no second copy
// here. It keeps the JSON shape of the manifest unchanged.

type skillEntry struct {
	URI         string                        `json:"uri"`
	Frontmatter downstream.SkillFrontmatter   `json:"frontmatter"`
	Resources   []downstream.SkillResourceRef `json:"resources"`
	// Origin говорит, откуда взялся downstream-скилл: живая сессия или
	// одобренная копия на диске. У своих скиллов поля нет. На проводе живёт в
	// _meta.origin: SDK-тип скилла не даёт места для чужого поля верхнего уровня.
	Origin string `json:"origin,omitempty"`

	// files holds each resource by its path relative to the skill directory,
	// so read can answer with the exact embedded bytes.
	files map[string][]byte
}

// skillMetaOrigin is the per-skill _meta key that carries Origin on the wire.
const skillMetaOrigin = "origin"

// skillToSDK converts the domain entry to the SDK type the extension serves.
// The SDK validates the result and stamps resultType/cache hints itself.
func skillToSDK(entry skillEntry) *skills.Skill {
	skill := &skills.Skill{
		URI:         entry.URI,
		Frontmatter: skills.Frontmatter(entry.Frontmatter.Clone()),
	}
	resources := make([]*skills.Resource, 0, len(entry.Resources))
	for _, r := range entry.Resources {
		resources = append(resources, &skills.Resource{URI: r.URI, Digest: r.Digest, Size: int64(r.Size)})
	}
	skill.Resources = skills.StaticResources(resources...)
	if entry.Origin != "" {
		skill.Meta = mcp.Meta{skillMetaOrigin: entry.Origin}
	}
	return skill
}

func skillsToSDK(entries []skillEntry) []*skills.Skill {
	out := make([]*skills.Skill, 0, len(entries))
	for _, entry := range entries {
		out = append(out, skillToSDK(entry))
	}
	return out
}

func skillsCapabilities() *mcp.ServerCapabilities {
	caps := &mcp.ServerCapabilities{
		// The SDK only adds these itself when Capabilities is nil.
		// ListChanged makes AddResource/RemoveResources notify sessions when
		// reloadSkills changes a skill's bytes; the extension has no channel of
		// its own.
		Resources: &mcp.ResourceCapabilities{ListChanged: true},
	}
	caps.AddExtension(skillsExtension, map[string]any{"directoryRead": false})
	return caps
}

// skillDirs lists the direct subdirectories of root that carry a SKILL.md.
func skillDirs(fsys fs.FS, root string) ([]string, error) {
	var dirs []string
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p == root {
			return nil
		}
		// Скрытые каталоги — служебные (временная запись, .deleted-* после
		// удаления): скиллом они не считаются, иначе остаток уборки висел бы
		// битой строкой в панели.
		if strings.HasPrefix(path.Base(p), ".") {
			return fs.SkipDir
		}
		if path.Dir(p) != root {
			return fs.SkipDir
		}
		if _, err := fs.Stat(fsys, path.Join(p, skillFileName)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		dirs = append(dirs, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(dirs)
	return dirs, nil
}

// loadedSkill is one candidate directory: exactly one of entry and err is set.
type loadedSkill struct {
	name  string
	entry skillEntry
	err   error
}

// loadSkillTree reads every direct skill directory under root. A broken skill
// becomes its own error entry and never hides the others.
func loadSkillTree(fsys fs.FS, root string) ([]loadedSkill, error) {
	dirs, err := skillDirs(fsys, root)
	if err != nil {
		return nil, err
	}
	out := make([]loadedSkill, 0, len(dirs))
	for _, dir := range dirs {
		name := path.Base(dir)
		entry, err := readSkill(fsys, dir)
		if err == nil {
			err = validateSkillEntry(entry, name)
		}
		if err != nil {
			out = append(out, loadedSkill{name: name, err: fmt.Errorf("skill %q: %w", name, err)})
			continue
		}
		out = append(out, loadedSkill{name: name, entry: entry})
	}
	return out, nil
}

// loadSkills walks the direct subdirectories of root and returns every valid
// skill, sorted by name. Invalid skills are left out and reported in errs; the
// valid ones are still served.
func loadSkills(fsys fs.FS, root string) ([]skillEntry, []error) {
	items, err := loadSkillTree(fsys, root)
	if err != nil {
		return nil, []error{err}
	}
	var (
		entries []skillEntry
		errs    []error
	)
	for _, item := range items {
		if item.err != nil {
			errs = append(errs, item.err)
			continue
		}
		entries = append(entries, item.entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Frontmatter.Name() < entries[j].Frontmatter.Name()
	})
	return entries, errs
}

// loadSkillsPath is loadSkills over the real filesystem, for a set's data dir.
// os.Root не даёт каталогу скиллов быть симлинком за пределы каталога набора.
func loadSkillsPath(dir string) ([]skillEntry, []error) {
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return nil, []error{err}
	}
	defer root.Close()
	return loadSkills(root.FS(), filepath.Base(dir))
}

// SkillSummary is one skill as the panel sees it: valid when Error is empty.
type SkillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URI         string `json:"uri"`
	Error       string `json:"error"`
	Resources   int    `json:"resources"`
	Size        int64  `json:"size"`
}

// LoadSkillsDir reads a skill directory from disk (a set's data dir). A missing
// directory means no data-dir skills — the same as an empty one; the runtime
// already treats it so. Real failures (permission, a broken path) stay errors.
// An invalid skill stays in the list with Error set, so a typo is visible.
func LoadSkillsDir(dir string) ([]SkillSummary, []error) {
	if dir == "" {
		return nil, []error{errors.New("каталог скиллов не задан")}
	}
	root, openErr := os.OpenRoot(filepath.Dir(dir))
	if openErr != nil {
		if errors.Is(openErr, fs.ErrNotExist) {
			return []SkillSummary{}, nil
		}
		return nil, []error{fmt.Errorf("каталог скиллов %s: %w", dir, openErr)}
	}
	defer root.Close()
	return loadSkillsThrough(root.FS(), filepath.Base(dir), dir)
}

// LoadSkillsRoot reads a skill directory through an already open root; dir is
// the slash path relative to that root. The caller keeps the same os.Root that
// checked containment, so the path is not reopened between the check and the
// read (a renamed/symlinked intermediate directory cannot escape the root).
// Missing directory, invalid-skill rows and error shape match LoadSkillsDir.
func LoadSkillsRoot(root *os.Root, dir string) ([]SkillSummary, []error) {
	if root == nil || dir == "" || dir == "." {
		return nil, []error{errors.New("каталог скиллов не задан")}
	}
	clean := path.Clean(dir)
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, []error{fmt.Errorf("каталог скиллов %s выходит за каталог набора", dir)}
	}
	return loadSkillsThrough(root.FS(), clean, clean)
}

func loadSkillsThrough(fsys fs.FS, dir, label string) ([]SkillSummary, []error) {
	items, err := loadSkillTree(fsys, dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []SkillSummary{}, nil
		}
		return nil, []error{fmt.Errorf("каталог скиллов %s: %w", label, err)}
	}
	out := make([]SkillSummary, 0, len(items))
	for _, item := range items {
		if item.err != nil {
			out = append(out, SkillSummary{Name: item.name, Error: item.err.Error()})
			continue
		}
		entry := item.entry
		var size int64
		for _, r := range entry.Resources {
			size += int64(r.Size)
		}
		out = append(out, SkillSummary{
			Name:        entry.Frontmatter.Name(),
			Description: entry.Frontmatter.Description(),
			URI:         entry.URI,
			Resources:   len(entry.Resources),
			Size:        size,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// EmbeddedSkills returns the built-in skills as panel summaries: metadata and
// sizes only, never file bytes. The panel shows them read-only beside a set's
// own directory.
func EmbeddedSkills() []SkillSummary {
	entries := embeddedSkills()
	out := make([]SkillSummary, 0, len(entries))
	for _, entry := range entries {
		var size int64
		for _, r := range entry.Resources {
			size += int64(r.Size)
		}
		out = append(out, SkillSummary{
			Name:        entry.Frontmatter.Name(),
			Description: entry.Frontmatter.Description(),
			URI:         entry.URI,
			Resources:   len(entry.Resources),
			Size:        size,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// skillDirPath resolves a set's skills subdirectory and refuses anything that
// would leave the set directory. All set-level rules live in
// config.SetSkillsDirProblem; an empty dir is the default "skills".
func skillDirPath(setDir, dir string) (string, error) {
	if setDir == "" {
		return "", errors.New("каталог набора неизвестен")
	}
	if dir == "" {
		dir = "skills"
	}
	if msg := config.SetSkillsDirProblem(dir); msg != "" {
		return "", fmt.Errorf("skills.dir %q: %s", dir, msg)
	}
	full := filepath.Join(setDir, filepath.FromSlash(dir))
	rel, err := filepath.Rel(setDir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("skills.dir %q выходит за каталог набора", dir)
	}
	return full, nil
}

// readSkill reads one skill directory into a manifest plus the bytes behind it.
func readSkill(fsys fs.FS, dir string) (skillEntry, error) {
	name := path.Base(dir)
	prefix := "skill://" + skillServerID + "/" + name + "/"
	entry := skillEntry{
		URI:   prefix + skillFileName,
		files: map[string][]byte{},
	}
	// Лимиты проверяются до чтения файла: иначе гигантский каталог успел бы
	// целиком лечь в память до единственного отказа валидатора.
	total := int64(0)
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if len(entry.Resources) >= skillMaxResources {
			return fmt.Errorf("resources count %d is outside 1..%d", len(entry.Resources)+1, skillMaxResources)
		}
		if total+info.Size() > skillMaxTotalSize {
			return fmt.Errorf("resources total %d bytes exceeds %d", total+info.Size(), skillMaxTotalSize)
		}
		rel := strings.TrimPrefix(p, dir+"/")
		if rel == p || rel == "" {
			return fmt.Errorf("resource %q is outside skill directory %s", p, dir)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		total += int64(len(data))
		entry.files[rel] = data
		entry.Resources = append(entry.Resources, downstream.SkillResourceRef{
			URI:    prefix + rel,
			Digest: skillDigest(data),
			Size:   len(data),
		})
		return nil
	})
	if err != nil {
		return entry, err
	}
	data, ok := entry.files[skillFileName]
	if !ok {
		return entry, fmt.Errorf("%s is missing", skillFileName)
	}
	fm, err := parseSkillFrontmatter(data)
	if err != nil {
		return entry, err
	}
	entry.Frontmatter = fm
	return entry, nil
}

func skillDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// parseSkillFrontmatter parses the YAML frontmatter of SKILL.md. It repeats
// the SDK's extensions/skills parseFrontmatter: CRLF normalization, the
// delimiters, a yaml.Node to keep date-only values as strings, and the mapping
// normalization. The opencode client checks the frontmatter skills/list and
// skills/get serve with the YAML in SKILL.md key-for-key (frontmatterDifferences),
// so mcprig has to parse exactly like the client — a hand-rolled subset drifts
// and the skill fails verification.
func parseSkillFrontmatter(data []byte) (downstream.SkillFrontmatter, error) {
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(normalized, []byte("---\n")) {
		return nil, fmt.Errorf("%s must begin with YAML frontmatter", skillFileName)
	}
	end := bytes.Index(normalized[4:], []byte("\n---\n"))
	if end < 0 && bytes.HasSuffix(normalized, []byte("\n---")) {
		end = len(normalized) - 8
	}
	if end < 0 {
		return nil, fmt.Errorf("%s frontmatter has no closing delimiter", skillFileName)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(normalized[4:4+end], &doc); err != nil {
		return nil, err
	}
	preserveTimestampStrings(&doc)
	var fields map[string]any
	if err := doc.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("%s frontmatter is empty", skillFileName)
	}
	fm := downstream.SkillFrontmatter(fields)
	for key, value := range fm {
		norm, err := normalizeYAML(value)
		if err != nil {
			return nil, fmt.Errorf("%s frontmatter field %q: %w", skillFileName, key, err)
		}
		fm[key] = norm
	}
	return fm, nil
}

// preserveTimestampStrings keeps the original YAML spelling of date-only values
// (and any timestamp), because JSON has no timestamp type: the SDK does the
// same before decoding.
func preserveTimestampStrings(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!timestamp" {
		node.Tag = "!!str"
	}
	for _, child := range node.Content {
		preserveTimestampStrings(child)
	}
}

// normalizeYAML rewrites the decoder's map[any]any into map[string]any, exactly
// as the SDK does: only string keys and JSON-shaped values can go on the wire.
func normalizeYAML(value any) (any, error) {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			norm, err := normalizeYAML(item)
			if err != nil {
				return nil, err
			}
			value[key] = norm
		}
		return value, nil
	case map[any]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("mapping key must be a string")
			}
			norm, err := normalizeYAML(item)
			if err != nil {
				return nil, err
			}
			result[name] = norm
		}
		return result, nil
	case []any:
		for i, item := range value {
			norm, err := normalizeYAML(item)
			if err != nil {
				return nil, err
			}
			value[i] = norm
		}
		return value, nil
	default:
		return value, nil
	}
}

// validateSkillMeta is the gate a manifest must pass before it is served or
// listed: a well-formed name, a description, and resources that are digest-shaped
// and stay inside the skill directory. Own skills and namespaced downstream ones
// share it; only own entries get the byte checks on top.
func validateSkillMeta(entry skillEntry, name string) error {
	fm := entry.Frontmatter
	if _, ok := fm["name"].(string); !ok {
		return fmt.Errorf("frontmatter name must be a string")
	}
	if _, ok := fm["description"].(string); !ok {
		return fmt.Errorf("frontmatter description must be a string")
	}
	if err := ValidateSkillName(fm.Name()); err != nil {
		return err
	}
	if fm.Name() != name {
		return fmt.Errorf("name %q does not match directory %q", fm.Name(), name)
	}
	if n := utf8.RuneCountInString(fm.Description()); n < 1 || n > skillMaxDescLen {
		return fmt.Errorf("description length %d is outside 1..%d", n, skillMaxDescLen)
	}
	// SDK валидирует скилл через json.Marshal(frontmatter): .inf/.nan проходят
	// YAML, но роняют весь ответ skills/list у клиента. Отказываем один скилл,
	// а не всю страницу.
	if _, err := json.Marshal(map[string]any(fm)); err != nil {
		return fmt.Errorf("frontmatter is not JSON-compatible")
	}
	if err := validateSkillFrontmatterFields(fm); err != nil {
		return err
	}
	prefix, err := skillDirPrefix(entry.URI, fm.Name())
	if err != nil {
		return err
	}
	if err := validateSkillURI(entry.URI); err != nil {
		return err
	}
	if n := len(entry.Resources); n < 1 || n > skillMaxResources {
		return fmt.Errorf("resources count %d is outside 1..%d", n, skillMaxResources)
	}
	seen := make(map[string]bool, len(entry.Resources))
	var total int64
	for _, r := range entry.Resources {
		if r.Size < 0 {
			return fmt.Errorf("resource %q has negative size %d", r.URI, r.Size)
		}
		total += int64(r.Size)
		if !skillDigestRE.MatchString(r.Digest) {
			return fmt.Errorf("resource %q has malformed digest %q", r.URI, r.Digest)
		}
		rel, ok := strings.CutPrefix(r.URI, prefix)
		if !ok || rel == "" || rel == "." || rel == ".." || path.IsAbs(rel) ||
			rel != path.Clean(rel) || strings.HasPrefix(rel, "../") ||
			strings.Contains(rel, `\`) {
			return fmt.Errorf("resource uri %q is outside %s", r.URI, prefix)
		}
		if seen[r.URI] {
			return fmt.Errorf("duplicate resource uri %q", r.URI)
		}
		if err := validateSkillURI(r.URI); err != nil {
			return err
		}
		seen[r.URI] = true
	}
	if total > skillMaxTotalSize {
		return fmt.Errorf("resources total %d bytes exceeds %d", total, skillMaxTotalSize)
	}
	return nil
}

// validateSkillFrontmatterFields repeats the SDK's type rules for the optional
// frontmatter fields. A frontmatter mcprig admits but the SDK rejects with
// validateSkill would turn the whole skills/list into an error instead of
// skipping that one entry, so admission has to be at least as strict.
func validateSkillFrontmatterFields(fm downstream.SkillFrontmatter) error {
	if license, ok := fm["license"]; ok {
		if _, ok := license.(string); !ok {
			return fmt.Errorf("frontmatter license must be a string")
		}
	}
	if compatibility, ok := fm["compatibility"]; ok {
		s, ok := compatibility.(string)
		if n := utf8.RuneCountInString(s); !ok || n < 1 || n > 500 {
			return fmt.Errorf("frontmatter compatibility must contain 1 to 500 characters")
		}
	}
	if metadata, ok := fm["metadata"]; ok {
		fields, ok := metadata.(map[string]any)
		if !ok {
			return fmt.Errorf("frontmatter metadata must be an object")
		}
		for key, value := range fields {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("frontmatter metadata value %q must be a string", key)
			}
		}
	}
	if allowed, ok := fm["allowed-tools"]; ok {
		if _, ok := allowed.(string); !ok {
			return fmt.Errorf("frontmatter allowed-tools must be a string")
		}
	}
	return nil
}

// skillDirPrefix returns the directory prefix of a skill URI: everything up to
// and including "/<name>/". Own skills sit directly under the proxy name (two
// path segments); an aggregator entry carries exactly one server segment, so a
// downstream server named mcprig still lands on a different depth.
func skillDirPrefix(uri, name string) (string, error) {
	tail := name + "/" + skillFileName
	if !strings.HasPrefix(uri, skillURIPrefix) || !strings.HasSuffix(uri, "/"+tail) {
		return "", fmt.Errorf("uri %q must be %s<name>/%s", uri, skillURIPrefix, skillFileName)
	}
	prefix := strings.TrimSuffix(uri, tail)
	if rest := strings.TrimPrefix(prefix, skillURIPrefix); rest != "" {
		server := strings.TrimSuffix(rest, "/")
		if server == rest || server == "" || strings.Contains(server, "/") {
			return "", fmt.Errorf("uri %q must be %s<name>/%s", uri, skillURIPrefix, skillFileName)
		}
	}
	return prefix, nil
}

// validateSkillEntry is the single gate between a directory and the wire: the
// manifest must match its own SKILL.md and every declared byte count.
func validateSkillEntry(entry skillEntry, dir string) error {
	if err := validateSkillMeta(entry, dir); err != nil {
		return err
	}
	data, ok := entry.files[skillFileName]
	if !ok {
		return fmt.Errorf("%s is missing from resources", skillFileName)
	}
	// Клиент (opencode) разбирает SKILL.md как текст: байт не в UTF-8 ломает
	// frontmatter и тело у него, поэтому skill не отдаём вовсе.
	if !utf8.Valid(data) {
		return fmt.Errorf("%s must be valid UTF-8", skillFileName)
	}
	var skillRes *downstream.SkillResourceRef
	for i := range entry.Resources {
		if entry.Resources[i].URI == entry.URI {
			skillRes = &entry.Resources[i]
			break
		}
	}
	if skillRes == nil {
		return fmt.Errorf("%s is missing from resources", skillFileName)
	}
	if skillRes.Digest != skillDigest(data) || skillRes.Size != len(data) {
		return fmt.Errorf("%s digest or size does not match its bytes", skillFileName)
	}
	parsed, err := parseSkillFrontmatter(data)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(parsed, entry.Frontmatter) {
		return fmt.Errorf("frontmatter does not match %s", skillFileName)
	}
	return nil
}

var (
	skillsOnce   sync.Once
	skillsLoaded []skillEntry
)

// embeddedSkills loads the embed tree once; a broken skill is logged and left
// out, never dropped silently.
func embeddedSkills() []skillEntry {
	skillsOnce.Do(func() {
		entries, errs := loadSkills(skillFS, skillRootDir)
		for _, err := range errs {
			log.Printf("mcprig: skill not served: %v", err)
		}
		skillsLoaded = entries
	})
	return skillsLoaded
}

func (m *Manager) addSkills(s *mcp.Server) {
	entries := m.mergeSkills(m.cfgSkills())
	seq := nextSkillObsSeq()
	sig := m.downstreamSkillsSig()
	m.skillsMu.Lock()
	registerSkills(s, m.skillSnapshot, m)
	m.skillEntries = entries
	m.skillServer = s
	m.skillDownstreamSig = encodeSkillSigState(seq, sig)
	// s — новый сервер: старых регистраций у него нет, и «unchanged» здесь
	// означало бы «не зарегистрирован вовсе».
	syncSkillResources(s, nil, entries)
	m.skillsMu.Unlock()
	m.pruneSkillCopies()
}

// reloadSkills rebuilds the merged snapshot after a config swap and makes the
// resource registrations match it. A manager whose Server() has not run yet
// only stores the snapshot: Server() registers from it.
func (m *Manager) reloadSkills(sk *config.Skills) {
	// Сброс до сборки: неудачная перезагрузка не должна оставить старый
	// снимок каталогов, а сборка читает диск заново.
	resetDirSkillsCache()
	entries := m.mergeSkills(sk)
	seq := nextSkillObsSeq()
	sig := m.downstreamSkillsSig()
	m.skillsMu.Lock()
	old := m.skillEntries
	m.skillEntries = entries
	ownChanged := syncSkillResources(m.skillServer, old, entries)
	storedSeq, storedSig := decodeSkillSigState(m.skillDownstreamSig)
	downstreamChanged := false
	if seq > storedSeq {
		downstreamChanged = sig != storedSig
		m.skillDownstreamSig = encodeSkillSigState(seq, sig)
	}
	srv := m.skillServer
	m.skillsMu.Unlock()
	// AddResource/RemoveResources уже ставит SDK-уведомление (одно, с
	// дебаунсом 10 мс) — оно сообщает и о смене downstream, поэтому при
	// ownChanged ручное уведомление не дублируем. Downstream-скиллы и вердикты
	// карантина ресурсами не регистрируются, так что при их смене без правки
	// own-ресурсов шлём list_changed сами. Неизменный снимок молчит.
	if srv != nil && !ownChanged && downstreamChanged {
		m.notifySkillsChanged()
	}
	// Копии сервера, ушедшего из набора, не должны пережить его.
	m.pruneSkillCopies()
}

// skillObsSeq orders snapshot observations. A reload and a list refresh publish
// the baseline under skillsMu; the newer observation (by start time) wins, so a
// stale observer cannot overwrite a newer baseline and cause a duplicate or
// spurious list_changed.
var skillObsSeq atomic.Uint64

func nextSkillObsSeq() uint64 { return skillObsSeq.Add(1) }

// encodeSkillSigState packs the observation sequence into the existing string
// field; the signature itself stays opaque hex. decode distinguishes the old
// bare form (no colon) as sequence zero.
func encodeSkillSigState(seq uint64, sig string) string {
	return strconv.FormatUint(seq, 10) + ":" + sig
}

func decodeSkillSigState(state string) (uint64, string) {
	seqText, sig, ok := strings.Cut(state, ":")
	if !ok {
		return 0, state
	}
	seq, err := strconv.ParseUint(seqText, 10, 64)
	if err != nil {
		return 0, state
	}
	return seq, sig
}

// dirStateSig is the change signature of one downstream skillsDir derived from
// the loads snapshot listDirSkillsWith already produced. Both the list refresh
// and the reload compute it from the same loads, so a skills/list never walks
// a tree a second time for the signature.
func dirStateSig(loads []dirSkillLoad, capped bool, err error) string {
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "missing"
		}
		return "error:" + err.Error()
	}
	h := sha256.New()
	for _, item := range loads {
		fmt.Fprintf(h, "%s\x00%s\x00%t\x00%t\n", item.name, item.fp, item.single, item.err == nil)
	}
	fmt.Fprintf(h, "capped:%t", capped)
	return hex.EncodeToString(h.Sum(nil))
}

// dirTreeStateSig is dirStateSig for a server whose dir the caller did not
// observe (reload and add): the fresh disk snapshot is walked once.
func dirTreeStateSig(srv *config.Server) string {
	loads, capped, err := loadDirSkillsWith(context.Background(), srv.SkillsDir, srv.SetDir, dirSkillsSnapshot{})
	return dirStateSig(loads, capped, err)
}

// downstreamSkillsSig fingerprints the downstream skills a client can see
// without dialing an upstream: skill sources and their config gates, on-disk
// skillsDir trees, the copy markers named by the quarantine record, and the
// record itself. A reload compares it so a downstream or verdict change still
// notifies clients, while an unchanged set stays silent.
func (m *Manager) downstreamSkillsSig() string {
	cfg := m.config()
	entries := m.allEntries()
	dirSigs := make(map[string]string)
	for _, e := range entries {
		srv := e.server()
		if useDir, _ := skillsSource(srv); useDir && usable(srv) {
			dirSigs[srv.Name] = dirTreeStateSig(srv)
		}
	}
	return m.composeDownstreamSkillsSig(cfg, entries, dirSigs)
}

// composeDownstreamSkillsSig builds the signature from a config snapshot, its
// entries and already known dir signatures. The lock record is read here and
// the copy state comes from the markers it names: neither the copy tree nor
// the skillsDir trees are walked on a list.
func (m *Manager) composeDownstreamSkillsSig(cfg *config.Config, entries []*entry, dirSigs map[string]string) string {
	type serverSig struct {
		Name        string
		Source      string
		Usable      bool
		SkillsDir   string
		Permissions string
		Secrets     []string
		Tree        string
	}
	servers := make([]serverSig, 0, len(entries))
	for _, e := range entries {
		srv := e.server()
		useDir, useExt := skillsSource(srv)
		if !useDir && !useExt {
			continue
		}
		source := "extension"
		if useDir {
			source = "dir"
		}
		perms, _ := json.Marshal(srv.Permissions)
		secrets := srv.ExplicitSecrets()
		sort.Strings(secrets)
		sig := serverSig{
			Name: srv.Name, Source: source, Usable: usable(srv),
			SkillsDir: srv.SkillsDir, Permissions: string(perms), Secrets: secrets,
		}
		if useDir && usable(srv) {
			sig.Tree = dirSigs[srv.Name]
		}
		servers = append(servers, sig)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })

	lockSig, copiesSig := m.skillLockAndCopiesSig()
	var globalPerms, globalProfiles, keyProfiles []byte
	if cfg != nil {
		globalPerms, _ = json.Marshal(cfg.Permissions)
		globalProfiles, _ = json.Marshal(cfg.Profiles)
		if cfg.Transport != nil {
			keyProfiles, _ = json.Marshal(cfg.Transport.KeyProfiles)
		}
	}
	raw, _ := json.Marshal(struct {
		Servers     []serverSig
		Permissions string
		Profiles    string
		KeyProfiles string
		Lock        string
		Copies      string
	}{
		Servers: servers, Permissions: string(globalPerms), Profiles: string(globalProfiles),
		KeyProfiles: string(keyProfiles), Lock: lockSig, Copies: copiesSig,
	})
	return skillDigest(raw)
}

// skillLockAndCopiesSig fingerprints the quarantine record and the markers of
// the copies named by it. Markers are read by lock key instead of walking the
// copies tree, so a skills/list has no second tree walk; copy bytes are still
// validated by loadCopy when the copy is served.
func (m *Manager) skillLockAndCopiesSig() (string, string) {
	lockSig := "absent"
	copiesSig := ""
	lockPath := m.skillsLockPath()
	if lockPath == "" {
		return lockSig, copiesSig
	}
	var lock toollock.SkillFile
	haveLock := false
	data, err := os.ReadFile(lockPath)
	switch {
	case err == nil:
		lockSig = skillDigest(data)
		if m.SetDir != "" {
			if jerr := json.Unmarshal(data, &lock); jerr == nil {
				haveLock = true
			}
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		lockSig = "error:" + err.Error()
	}
	if m.SetDir == "" {
		return lockSig, copiesSig
	}
	if !haveLock {
		if lockSig == "absent" {
			return lockSig, ""
		}
		return lockSig, "unreadable"
	}
	return lockSig, m.skillCopyMarkersSig(&lock)
}

func (m *Manager) skillCopyMarkersSig(lock *toollock.SkillFile) string {
	keys := make([]string, 0, len(lock.Skills))
	for key := range lock.Skills {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, key := range keys {
		server, name := toollock.Split(key)
		_, markerPath, ok := m.skillCopyPath(server, name)
		if !ok {
			fmt.Fprintf(h, "%s\x00invalid\n", key)
			continue
		}
		data, err := os.ReadFile(markerPath)
		switch {
		case err == nil:
			fmt.Fprintf(h, "%s\x00%s\n", key, skillDigest(data))
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(h, "%s\x00-\n", key)
		default:
			fmt.Fprintf(h, "%s\x00error\n", key)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// refreshSkillDownstreamSig records the visible snapshot observed by a
// skills/list answer using the dir signatures the list already computed: the
// lock and copies the list itself created must not look like a change on the
// next reload, and no tree is walked again. complete is false when a dir
// source was not observed (throttled or canceled): then the baseline is left
// to the next reload. The sequence keeps an older observation from
// overwriting a newer reload baseline.
func (m *Manager) refreshSkillDownstreamSig(seq uint64, obs downstreamObservation) {
	if !obs.complete {
		return
	}
	cfg := m.config()
	entries := m.allEntries()
	for _, e := range entries {
		srv := e.server()
		if useDir, _ := skillsSource(srv); useDir && usable(srv) {
			if _, ok := obs.dirSigs[srv.Name]; !ok {
				return
			}
		}
	}
	sig := m.composeDownstreamSkillsSig(cfg, entries, obs.dirSigs)
	m.skillsMu.Lock()
	if storedSeq, _ := decodeSkillSigState(m.skillDownstreamSig); seq > storedSeq {
		m.skillDownstreamSig = encodeSkillSigState(seq, sig)
	}
	m.skillsMu.Unlock()
}

// notifySkillsChanged шлёт resources/list_changed подписанным современным
// сессиям (protocol 2026-07-28, SEP-2575): NotifyResourceListChanged
// доставляет уведомление по активным subscriptions/listen. Легаси-сессия без
// подписки ручное уведомление не получает — ей смену собственных ресурсов
// доставляет обычный путь SDK. opencode 2.5.0 — современный клиент.
// Бюджет меньше reloadBudget (3 с): процесс набора подтверждает SIGHUP только
// после Reload, и уведомление не должно сорвать это подтверждение. Ошибки
// игнорируются — одна мёртвая сессия не мешает остальным. Уведомление
// губернится объявленным ListChanged.
func (m *Manager) notifySkillsChanged() {
	m.skillsMu.RLock()
	srv := m.skillServer
	m.skillsMu.RUnlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for ss := range srv.Sessions() {
		_ = ss.NotifyResourceListChanged(ctx, nil)
	}
}

func (m *Manager) cfgSkills() *config.Skills {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cfg == nil {
		return nil
	}
	return m.cfg.Skills
}

// mergeSkills is embeddedSkills plus the set's data-dir tree: a data-dir skill
// with the same name replaces the embedded one, new names are added. A missing
// directory means "no data-dir skills", not an error.
func (m *Manager) mergeSkills(sk *config.Skills) []skillEntry {
	entries := append([]skillEntry(nil), embeddedSkills()...)
	if sk == nil || sk.Enabled == nil || *sk.Enabled {
		dir := ""
		if sk != nil {
			dir = sk.Dir
		}
		if full, err := skillDirPath(m.SetDir, dir); err != nil {
			// SetDir пуст у standalone-процесса без каталога данных: это не
			// ошибка — встроенные скиллы отдаются всегда.
			if m.SetDir != "" {
				m.skillsLogf("skills: каталог отброшен: %v", err)
			}
		} else if _, err := os.Stat(full); err == nil {
			loaded, errs := loadSkillsPath(full)
			for _, err := range errs {
				m.skillsLogf("skill not served: %v", err)
			}
			entries = m.mergeSkillEntries(entries, loaded)
		} else if !os.IsNotExist(err) {
			m.skillsLogf("skills: каталог %s недоступен: %v", full, err)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Frontmatter.Name() < entries[j].Frontmatter.Name()
	})
	return entries
}

func (m *Manager) mergeSkillEntries(base, added []skillEntry) []skillEntry {
	index := make(map[string]int, len(base))
	for i := range base {
		index[base[i].Frontmatter.Name()] = i
	}
	for _, entry := range added {
		name := entry.Frontmatter.Name()
		if i, ok := index[name]; ok {
			m.skillsLogf("skill %q из каталога набора заменяет встроенный", name)
			base[i] = entry
			continue
		}
		index[name] = len(base)
		base = append(base, entry)
	}
	return base
}

func (m *Manager) skillsLogf(format string, args ...any) {
	msg := safelog.Value(fmt.Sprintf(format, args...))
	if m.logger != nil {
		m.logger.Info(msg)
		return
	}
	log.Print("mcprig: " + msg)
}

func (m *Manager) skillSnapshot() []skillEntry {
	m.skillsMu.RLock()
	defer m.skillsMu.RUnlock()
	return m.skillEntries
}

// registerSkills installs the custom methods; they read the live snapshot on
// every call, so Reload changes the answer without re-registering. A manager
// adds downstream skills on top of the snapshot; a nil manager serves own
// skills alone. skills.AddHandlers validates every entry and stamps resultType
// and cache hints for the request's protocol version.
func registerSkills(s *mcp.Server, snapshot func() []skillEntry, mgr *Manager) {
	if err := skills.AddHandlers(s, &skills.Handlers{
		List: func(ctx context.Context, req *skills.ListSkillsRequest) (*skills.ListSkillsResult, error) {
			list := snapshot()
			if list == nil {
				list = []skillEntry{}
			}
			if mgr != nil {
				seq := nextSkillObsSeq()
				res, obs, err := mgr.skillsListObserved(ctx, list, req.Params.Cursor)
				if err == nil {
					mgr.refreshSkillDownstreamSig(seq, obs)
				}
				return res, err
			}
			page, next, err := paginateSkillEntries(list, req.Params.Cursor, 0)
			if err != nil {
				return nil, err
			}
			return &skills.ListSkillsResult{
				Cacheable:  mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
				Skills:     skillsToSDK(page),
				NextCursor: next,
			}, nil
		},
		Get: func(ctx context.Context, req *skills.GetSkillRequest) (*skills.GetSkillResult, error) {
			uri := req.Params.URI
			if ref, ok := parseSkillURI(uri); ok && ref.server != "" && mgr != nil && !mgr.ownResource(uri) {
				return mgr.downstreamSkillGet(ctx, ref, uri)
			}
			for _, entry := range snapshot() {
				if entry.URI == uri {
					return &skills.GetSkillResult{
						Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
						Skill:     skillToSDK(entry),
					}, nil
				}
			}
			// nil means "unknown skill": AddHandlers turns it into Invalid Params.
			return nil, nil
		},
	}, nil); err != nil {
		panic(err)
	}
}

// skillResourceRef is one resource ready for the wire: the bytes are read once
// and captured by the read handler.
type skillResourceRef struct {
	digest string
	size   int64
	data   []byte
	name   string
	mime   string
}

func skillResources(entries []skillEntry) map[string]skillResourceRef {
	out := make(map[string]skillResourceRef)
	for _, entry := range entries {
		// Префикс — из собственного URI записи, а не из имени скилла: у
		// downstream-записи между skill://mcprig/ и именем стоит сегмент
		// сервера, и rel иначе не совпадёт с ключами files.
		prefix := strings.TrimSuffix(entry.URI, skillFileName)
		for _, res := range entry.Resources {
			rel := strings.TrimPrefix(res.URI, prefix)
			data := entry.files[rel]
			out[res.URI] = skillResourceRef{
				digest: res.Digest,
				size:   int64(len(data)),
				data:   data,
				name:   path.Base(rel),
				mime:   skillMIME(rel, data),
			}
		}
	}
	return out
}

// skillContent builds the wire shape of one own skill resource: text when the
// bytes are valid UTF-8, blob otherwise (the SDK base64-encodes blob). The
// read handler and read_resource share it so both answer the same way.
func skillContent(uri string, ref skillResourceRef) *mcp.ResourceContents {
	content := &mcp.ResourceContents{URI: uri, MIMEType: ref.mime}
	if utf8.Valid(ref.data) {
		content.Text = string(ref.data)
	} else {
		content.Blob = ref.data
	}
	return content
}

// syncSkillResources makes the server's registrations match next: dropped URIs
// are removed, new or changed ones are (re)added. It reports whether anything
// changed; the SDK already schedules the list_changed notification for
// AddResource/RemoveResources. A nil server means Server() has not run yet;
// there is nothing to register on.
func syncSkillResources(s *mcp.Server, old, next []skillEntry) bool {
	if s == nil {
		return false
	}
	changed := false
	oldRes := skillResources(old)
	nextRes := skillResources(next)
	for uri := range oldRes {
		if _, ok := nextRes[uri]; !ok {
			s.RemoveResources(uri)
			changed = true
		}
	}
	for uri, ref := range nextRes {
		if prev, ok := oldRes[uri]; ok && prev.digest == ref.digest && prev.size == ref.size {
			continue
		}
		s.AddResource(&mcp.Resource{
			URI:      uri,
			Name:     ref.name,
			MIMEType: ref.mime,
			Size:     ref.size,
		}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{skillContent(req.Params.URI, ref)}}, nil
		})
		changed = true
	}
	return changed
}

func skillMIME(rel string, data []byte) string {
	if strings.HasSuffix(rel, ".md") {
		return "text/markdown"
	}
	// Расширение знает формат точнее содержимого (png, pdf): клиент смотрит
	// на mimeType, а не угадывает по байтам.
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(rel))); t != "" {
		return t
	}
	if !utf8.Valid(data) {
		return http.DetectContentType(data)
	}
	return "text/plain"
}
