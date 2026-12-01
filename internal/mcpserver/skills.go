package mcpserver

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Skills are static: the embed tree is read once, at the first Server(), and
// served through the io.modelcontextprotocol/skills extension. Every skill is
// a directory under skilldata with a SKILL.md; all files of that directory are
// resources, byte-for-byte.
const (
	skillsExtension   = "io.modelcontextprotocol/skills"
	skillServerID     = "mcprig"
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

var (
	skillNameRE   = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	skillDigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

type skillFrontmatter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type skillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type skillEntry struct {
	URI         string           `json:"uri"`
	Frontmatter skillFrontmatter `json:"frontmatter"`
	Resources   []skillResource  `json:"resources"`

	// files holds each resource by its path relative to the skill directory,
	// so read can answer with the exact embedded bytes.
	files map[string][]byte
}

type skillsListParams struct{ mcp.ParamsBase }

type skillsGetParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

type skillsListResult struct {
	mcp.ResultBase
	ResultType string       `json:"resultType"`
	Skills     []skillEntry `json:"skills"`
	TTLMs      int          `json:"ttlMs"`
	CacheScope string       `json:"cacheScope"`
}

type skillsGetResult struct {
	mcp.ResultBase
	ResultType string     `json:"resultType"`
	Skill      skillEntry `json:"skill"`
	TTLMs      int        `json:"ttlMs"`
	CacheScope string     `json:"cacheScope"`
}

func skillsCapabilities() *mcp.ServerCapabilities {
	caps := &mcp.ServerCapabilities{
		// The SDK only adds these itself when Capabilities is nil.
		Logging:   &mcp.LoggingCapabilities{},
		Resources: &mcp.ResourceCapabilities{},
	}
	caps.AddExtension(skillsExtension, map[string]any{"directoryRead": false})
	return caps
}

// loadSkills walks the direct subdirectories of root and returns every valid
// skill, sorted by name. Invalid skills are left out and reported in errs; the
// valid ones are still served.
func loadSkills(fsys fs.FS, root string) ([]skillEntry, []error) {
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
		return nil, []error{err}
	}
	sort.Strings(dirs)

	var (
		entries []skillEntry
		errs    []error
		seen    = map[string]bool{}
	)
	for _, dir := range dirs {
		name := path.Base(dir)
		if seen[name] {
			errs = append(errs, fmt.Errorf("skill %q: duplicate directory name %s", name, dir))
			continue
		}
		entry, err := readSkill(fsys, dir)
		if err != nil {
			errs = append(errs, fmt.Errorf("skill %q: %w", name, err))
			continue
		}
		if err := validateSkillEntry(entry, name); err != nil {
			errs = append(errs, fmt.Errorf("skill %q: %w", name, err))
			continue
		}
		seen[name] = true
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Frontmatter.Name < entries[j].Frontmatter.Name
	})
	return entries, errs
}

// readSkill reads one skill directory into a manifest plus the bytes behind it.
func readSkill(fsys fs.FS, dir string) (skillEntry, error) {
	name := path.Base(dir)
	prefix := "skill://" + skillServerID + "/" + name + "/"
	entry := skillEntry{
		URI:   prefix + skillFileName,
		files: map[string][]byte{},
	}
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
		rel := strings.TrimPrefix(p, dir+"/")
		if rel == p || rel == "" {
			return fmt.Errorf("resource %q is outside skill directory %s", p, dir)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		entry.files[rel] = data
		entry.Resources = append(entry.Resources, skillResource{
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

// parseSkillFrontmatter reads the minimal `key: value` mapping of SKILL.md. A
// value containing ": " must be quoted, otherwise it is taken for a nested
// mapping; quoted values are decoded with strconv.Unquote.
func parseSkillFrontmatter(data []byte) (skillFrontmatter, error) {
	var fm skillFrontmatter
	s := string(data)
	const open = "---\n"
	if !strings.HasPrefix(s, open) {
		return fm, fmt.Errorf("%s must start with %q", skillFileName, strings.TrimSuffix(open, "\n"))
	}
	rest := s[len(open):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return fm, fmt.Errorf("%s frontmatter has no closing ---", skillFileName)
	}
	if after := rest[end+len("\n---"):]; after != "" && !strings.HasPrefix(after, "\n") {
		return fm, fmt.Errorf("%s closing --- is not on its own line", skillFileName)
	}
	for _, line := range strings.Split(rest[:end], "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return fm, fmt.Errorf("%s frontmatter line %q is not key: value", skillFileName, line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			unquoted, err := strconv.Unquote(value)
			if err != nil {
				return fm, fmt.Errorf("%s frontmatter %s: %w", skillFileName, key, err)
			}
			value = unquoted
		} else if strings.Contains(value, ": ") {
			return fm, fmt.Errorf("%s frontmatter %s: a value with ': ' must be quoted", skillFileName, key)
		}
		switch key {
		case "name":
			fm.Name = value
		case "description":
			fm.Description = value
		}
	}
	return fm, nil
}

// validateSkillEntry is the single gate between a directory and the wire: the
// manifest must match its own SKILL.md and every declared byte count.
func validateSkillEntry(entry skillEntry, dir string) error {
	fm := entry.Frontmatter
	if !skillNameRE.MatchString(fm.Name) {
		return fmt.Errorf("name %q must match %s", fm.Name, skillNameRE)
	}
	if fm.Name != dir {
		return fmt.Errorf("name %q does not match directory %q", fm.Name, dir)
	}
	if n := utf8.RuneCountInString(fm.Description); n < 1 || n > skillMaxDescLen {
		return fmt.Errorf("description length %d is outside 1..%d", n, skillMaxDescLen)
	}
	wantURI := "skill://" + skillServerID + "/" + fm.Name + "/" + skillFileName
	if entry.URI != wantURI {
		return fmt.Errorf("uri %q must be %q", entry.URI, wantURI)
	}
	if n := len(entry.Resources); n < 1 || n > skillMaxResources {
		return fmt.Errorf("resources count %d is outside 1..%d", n, skillMaxResources)
	}
	prefix := "skill://" + skillServerID + "/" + fm.Name + "/"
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
		if !ok || rel == "" || path.IsAbs(rel) || rel != path.Clean(rel) ||
			strings.HasPrefix(rel, "../") || strings.Contains(rel, `\`) {
			return fmt.Errorf("resource uri %q is outside %s", r.URI, prefix)
		}
		if seen[r.URI] {
			return fmt.Errorf("duplicate resource uri %q", r.URI)
		}
		seen[r.URI] = true
	}
	if total > skillMaxTotalSize {
		return fmt.Errorf("resources total %d bytes exceeds %d", total, skillMaxTotalSize)
	}
	data, ok := entry.files[skillFileName]
	if !ok {
		return fmt.Errorf("%s is missing from resources", skillFileName)
	}
	var skillRes *skillResource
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
	if parsed != fm {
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
	addSkillsToServer(s, embeddedSkills())
}

// addSkillsToServer serves the manifests as custom methods and every resource
// through resources/read.
func addSkillsToServer(s *mcp.Server, entries []skillEntry) {
	list := make([]skillEntry, len(entries))
	copy(list, entries)
	byURI := make(map[string]skillEntry, len(entries))
	for _, entry := range entries {
		byURI[entry.URI] = entry
	}

	if err := mcp.AddReceivingCustomMethod(s, "skills/list", func(context.Context, *mcp.ServerSession, *skillsListParams) (*skillsListResult, error) {
		return &skillsListResult{
			ResultType: "complete",
			Skills:     list,
			TTLMs:      skillTTLMs,
			CacheScope: skillCacheScope,
		}, nil
	}); err != nil {
		panic(err)
	}
	if err := mcp.AddReceivingCustomMethod(s, "skills/get", func(_ context.Context, _ *mcp.ServerSession, p *skillsGetParams) (*skillsGetResult, error) {
		entry, ok := byURI[p.URI]
		if !ok {
			return nil, fmt.Errorf("unknown skill %q", p.URI)
		}
		return &skillsGetResult{
			ResultType: "complete",
			Skill:      entry,
			TTLMs:      skillTTLMs,
			CacheScope: skillCacheScope,
		}, nil
	}); err != nil {
		panic(err)
	}

	for _, entry := range entries {
		prefix := "skill://" + skillServerID + "/" + entry.Frontmatter.Name + "/"
		for _, res := range entry.Resources {
			rel := strings.TrimPrefix(res.URI, prefix)
			data := entry.files[rel]
			mime := skillMIME(rel)
			s.AddResource(&mcp.Resource{
				URI:      res.URI,
				Name:     path.Base(rel),
				MIMEType: mime,
				Size:     int64(len(data)),
			}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
					URI:      req.Params.URI,
					MIMEType: mime,
					Text:     string(data),
				}}}, nil
			})
		}
	}
}

func skillMIME(rel string) string {
	if strings.HasSuffix(rel, ".md") {
		return "text/markdown"
	}
	return "text/plain"
}
