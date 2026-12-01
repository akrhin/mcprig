// testskills is a stdio MCP fixture that serves skills from a directory the
// same way mcprig's own P1 surface does: the io.modelcontextprotocol/skills
// capability extension, skills/list and skills/get custom methods, and every
// skill file as an MCP resource read byte-for-byte.
//
// Environment:
//
//	TESTSKILLS_DIR     (required) directory whose direct subdirectories are
//	                   skills; each carries SKILL.md plus optional extra files.
//	TESTSKILLS_NAME    fixture server id used in its own URIs (default
//	                   "testskills"), so a manifest reads
//	                   skill://<name>/<skill>/SKILL.md.
//	TESTSKILLS_CORRUPT when non-empty, the digest of every SKILL.md resource in
//	                   the manifest is replaced with sha256:000…0 while the
//	                   bytes stay intact. A client that verifies digests against
//	                   the manifest must refuse the read (fail-closed); the
//	                   corruption is deterministic and never touches bytes.
//	TESTSKILLS_PAGE    integer page size > 1: skills/list answers one page and
//	                   a nextCursor; any other value serves one list.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	skillsExtension = "io.modelcontextprotocol/skills"
	skillFileName   = "SKILL.md"
	skillTTLMs      = 60000
	skillCacheScope = "public"
	skillMaxDescLen = 1024
)

var skillNameRE = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

type fixtureFrontmatter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type fixtureResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type fixtureSkill struct {
	URI         string             `json:"uri"`
	Frontmatter fixtureFrontmatter `json:"frontmatter"`
	Resources   []fixtureResource  `json:"resources"`

	// files holds the bytes behind every resource, keyed by relpath.
	files map[string][]byte
}

type skillsListParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type skillsListResult struct {
	mcp.ResultBase
	ResultType string         `json:"resultType"`
	Skills     []fixtureSkill `json:"skills"`
	TTLMs      int            `json:"ttlMs"`
	CacheScope string         `json:"cacheScope"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

type skillsGetParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

type skillsGetResult struct {
	mcp.ResultBase
	ResultType string       `json:"resultType"`
	Skill      fixtureSkill `json:"skill"`
	TTLMs      int          `json:"ttlMs"`
	CacheScope string       `json:"cacheScope"`
}

func main() {
	dir := os.Getenv("TESTSKILLS_DIR")
	if dir == "" {
		log.Fatal("testskills: TESTSKILLS_DIR is required")
	}
	id := os.Getenv("TESTSKILLS_NAME")
	if id == "" {
		id = "testskills"
	}
	corrupt := os.Getenv("TESTSKILLS_CORRUPT") != ""
	pageSize := 0
	if raw := os.Getenv("TESTSKILLS_PAGE"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			log.Fatalf("testskills: TESTSKILLS_PAGE=%q is not a non-negative integer", raw) //nolint:gosec // TESTSKILLS_PAGE=%q escapes control characters; the value cannot forge a log line
		}
		if n > 1 {
			pageSize = n
		}
	}

	skills, err := loadSkills(dir, id)
	if err != nil {
		log.Fatalf("testskills: %v", err)
	}
	if corrupt {
		for i := range skills {
			for j := range skills[i].Resources {
				if skills[i].Resources[j].URI == skills[i].URI {
					skills[i].Resources[j].Digest = "sha256:" + strings.Repeat("0", 64)
				}
			}
		}
		log.Printf("testskills: corrupt mode, SKILL.md digests do not match the bytes")
	}

	caps := &mcp.ServerCapabilities{
		Logging:   &mcp.LoggingCapabilities{}, //nolint:staticcheck // SEP-2577: logging stays advertised during the 12-month deprecation window
		Resources: &mcp.ResourceCapabilities{},
	}
	caps.AddExtension(skillsExtension, map[string]any{"directoryRead": false})
	server := mcp.NewServer(&mcp.Implementation{Name: "testskills", Version: "0.0.1"},
		&mcp.ServerOptions{Capabilities: caps})

	registerList(server, skills, pageSize)
	registerGet(server, skills)
	registerResources(server, skills)

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Println("testskills:", err)
		os.Exit(1)
	}
}

func registerList(server *mcp.Server, skills []fixtureSkill, pageSize int) {
	if err := mcp.AddReceivingCustomMethod(server, "skills/list", func(_ context.Context, _ *mcp.ServerSession, p *skillsListParams) (*skillsListResult, error) {
		start := 0
		if pageSize > 0 && p.Cursor != "" {
			page, err := strconv.Atoi(p.Cursor)
			if err != nil || page < 0 {
				return nil, fmt.Errorf("testskills: bad cursor %q", p.Cursor)
			}
			start = page * pageSize
			if start > len(skills) {
				start = len(skills)
			}
		}
		end := len(skills)
		next := ""
		if pageSize > 0 && start+pageSize < len(skills) {
			end = start + pageSize
			next = strconv.Itoa(start/pageSize + 1)
		}
		page := skills[start:end]
		if page == nil {
			page = []fixtureSkill{}
		}
		return &skillsListResult{
			ResultType: "complete",
			Skills:     page,
			TTLMs:      skillTTLMs,
			CacheScope: skillCacheScope,
			NextCursor: next,
		}, nil
	}); err != nil {
		log.Fatal("testskills: skills/list: ", err)
	}
}

func registerGet(server *mcp.Server, skills []fixtureSkill) {
	if err := mcp.AddReceivingCustomMethod(server, "skills/get", func(_ context.Context, _ *mcp.ServerSession, p *skillsGetParams) (*skillsGetResult, error) {
		for _, skill := range skills {
			if skill.URI == p.URI {
				return &skillsGetResult{
					ResultType: "complete",
					Skill:      skill,
					TTLMs:      skillTTLMs,
					CacheScope: skillCacheScope,
				}, nil
			}
		}
		return nil, fmt.Errorf("unknown skill %q", p.URI)
	}); err != nil {
		log.Fatal("testskills: skills/get: ", err)
	}
}

func registerResources(server *mcp.Server, skills []fixtureSkill) {
	for _, skill := range skills {
		for _, res := range skill.Resources {
			rel := strings.TrimPrefix(res.URI, skill.URI[:len(skill.URI)-len(skillFileName)])
			data := skill.files[rel]
			mimeType := mime.TypeByExtension(strings.ToLower(path.Ext(rel)))
			if mimeType == "" {
				mimeType = http.DetectContentType(data)
			}
			server.AddResource(&mcp.Resource{
				URI:      res.URI,
				Name:     path.Base(rel),
				MIMEType: mimeType,
				Size:     int64(len(data)),
			}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				content := &mcp.ResourceContents{URI: req.Params.URI, MIMEType: mimeType}
				if utf8.Valid(data) {
					content.Text = string(data)
				} else {
					content.Blob = data
				}
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{content}}, nil
			})
		}
	}
}

// loadSkills reads every direct subdirectory of dir that carries SKILL.md.
// Name validity is checked here, like P1: an invalid directory is a startup
// error, not a silently missing skill.
func loadSkills(dir, id string) ([]fixtureSkill, error) {
	fsys := os.DirFS(dir)
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var skills []fixtureSkill
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		data, err := fs.ReadFile(fsys, path.Join(name, skillFileName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		skill, err := readSkill(fsys, name, id, data)
		if err != nil {
			return nil, fmt.Errorf("skill %q: %w", name, err)
		}
		skills = append(skills, skill)
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Frontmatter.Name < skills[j].Frontmatter.Name })
	return skills, nil
}

func readSkill(fsys fs.FS, name, id string, skillMD []byte) (fixtureSkill, error) {
	if !skillNameRE.MatchString(name) {
		return fixtureSkill{}, fmt.Errorf("name %q must match %s", name, skillNameRE)
	}
	fm, err := parseFrontmatter(skillMD)
	if err != nil {
		return fixtureSkill{}, err
	}
	if fm.Name != name {
		return fixtureSkill{}, fmt.Errorf("frontmatter name %q does not match directory %q", fm.Name, name)
	}
	prefix := "skill://" + id + "/" + name + "/"
	skill := fixtureSkill{
		URI:         prefix + skillFileName,
		Frontmatter: fm,
		files:       map[string][]byte{},
	}
	err = fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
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
		rel := strings.TrimPrefix(p, name+"/")
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		skill.files[rel] = data
		skill.Resources = append(skill.Resources, fixtureResource{
			URI:    prefix + rel,
			Digest: digest(data),
			Size:   len(data),
		})
		return nil
	})
	if err != nil {
		return fixtureSkill{}, err
	}
	return skill, nil
}

// parseFrontmatter reads the minimal `key: value` mapping of SKILL.md.
func parseFrontmatter(data []byte) (fixtureFrontmatter, error) {
	var fm fixtureFrontmatter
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
		}
		switch key {
		case "name":
			fm.Name = value
		case "description":
			fm.Description = value
		}
	}
	if n := utf8.RuneCountInString(fm.Description); n < 1 || n > skillMaxDescLen {
		return fm, fmt.Errorf("description length %d is outside 1..%d", n, skillMaxDescLen)
	}
	return fm, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
