package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/toollock"
)

// bothFieldsText is served as Text beside a manifest-matching Blob: a verifier
// that checks one field and serves the other leaks exactly this.
const bothFieldsText = "text-that-must-not-be-served"

// skillUpstream is one downstream owner built over in-memory transports: no
// port, no child process. A field breaks exactly one property per test.
type skillUpstream struct {
	pages      [][]downstream.SkillManifest
	files      map[string][]byte // original URI → bytes served
	noSkillExt bool
	listErr    error
	repeat     string // when set, every page hands out this cursor
	both       string // original URI served with text and blob at once
	readErrAt  string // original URI whose read fails
	readErr    error
	dropCursor bool // skills/list with a cursor fails as a closed connection
}

// manifestToSkill is the owner-side conversion for the fake upstream. It
// deliberately does not validate: some tests send manifests a conforming SDK
// owner would refuse, because mcprig's own gate must refuse them too.
func manifestToSkill(man downstream.SkillManifest) *skills.Skill {
	skill := &skills.Skill{
		URI:         man.URI,
		Frontmatter: skills.Frontmatter(man.Frontmatter),
	}
	resources := make([]*skills.Resource, 0, len(man.Resources))
	for _, r := range man.Resources {
		resources = append(resources, &skills.Resource{URI: r.URI, Digest: r.Digest, Size: int64(r.Size)})
	}
	skill.Resources = skills.StaticResources(resources...)
	return skill
}

func manifestPageToSDK(mans []downstream.SkillManifest) []*skills.Skill {
	out := make([]*skills.Skill, 0, len(mans))
	for _, man := range mans {
		out = append(out, manifestToSkill(man))
	}
	return out
}

type upstreamSkillsListResult struct {
	mcp.ResultBase
	ResultType string          `json:"resultType"`
	Skills     []*skills.Skill `json:"skills"`
	TTLMs      int             `json:"ttlMs"`
	CacheScope string          `json:"cacheScope"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

func (u *skillUpstream) session(t *testing.T) *mcp.ClientSession {
	t.Helper()
	caps := &mcp.ServerCapabilities{Resources: &mcp.ResourceCapabilities{}}
	if !u.noSkillExt {
		caps.AddExtension(skillsExtension, map[string]any{"directoryRead": false})
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "test"}, &mcp.ServerOptions{Capabilities: caps})
	pages := u.pages
	if len(pages) == 0 {
		pages = [][]downstream.SkillManifest{{}}
	}
	if err := mcp.AddReceivingCustomMethod(s, "skills/list", func(_ context.Context, _ *mcp.ServerSession, p *skills.ListSkillsParams) (*upstreamSkillsListResult, error) {
		if u.listErr != nil {
			return nil, u.listErr
		}
		idx := 0
		if p.Cursor != "" {
			idx, _ = strconv.Atoi(strings.TrimPrefix(p.Cursor, "page-"))
		}
		res := &upstreamSkillsListResult{ResultType: "complete", TTLMs: skillTTLMs, CacheScope: skillCacheScope}
		if idx < len(pages) {
			res.Skills = manifestPageToSDK(pages[idx])
		}
		switch {
		case u.repeat != "":
			res.NextCursor = u.repeat
		case idx+1 < len(pages):
			res.NextCursor = "page-" + strconv.Itoa(idx+1)
		}
		return res, nil
	}); err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	for uri, body := range u.files {
		uri, body := uri, body
		mime := "text/plain"
		if strings.HasSuffix(uri, ".md") {
			mime = "text/markdown"
		}
		s.AddResource(&mcp.Resource{URI: uri, Name: path.Base(uri), MIMEType: mime}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if u.readErr != nil && req.Params.URI == u.readErrAt {
				return nil, u.readErr
			}
			content := &mcp.ResourceContents{URI: req.Params.URI, MIMEType: mime}
			if utf8.Valid(body) {
				content.Text = string(body)
			} else {
				content.Blob = body
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{content}}, nil
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect upstream: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	if u.dropCursor {
		client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == skills.MethodList {
					if p, ok := req.GetParams().(*skills.ListSkillsParams); ok && p.Cursor != "" {
						return nil, mcp.ErrConnectionClosed
					}
				}
				return next(ctx, method, req)
			}
		})
	}
	if u.both != "" {
		// The SDK marshals text and blob as a one-of union, so a both-fields wire
		// document can only come from a non-Go server: the sending middleware
		// fabricates exactly that result, with the blob matching the manifest.
		bothURI := u.both
		client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == "resources/read" {
					if p, ok := req.GetParams().(*mcp.ReadResourceParams); ok && p.URI == bothURI {
						return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
							URI: p.URI, Text: bothFieldsText, Blob: u.files[bothURI],
						}}}, nil
					}
				}
				return next(ctx, method, req)
			}
		})
	}
	if err := downstream.RegisterSkillsClient(client); err != nil {
		t.Fatalf("register skills client: %v", err)
	}
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// fakeSkill builds an owner-side manifest under dir (any scheme) and the bytes
// that owner serves. rel → body.
func fakeSkill(t *testing.T, dir string, files map[string][]byte) (downstream.SkillManifest, map[string][]byte) {
	t.Helper()
	man := downstream.SkillManifest{URI: dir + "/" + skillFileName}
	fm, err := parseSkillFrontmatter(files[skillFileName])
	if err != nil {
		t.Fatalf("%s frontmatter: %v", dir, err)
	}
	man.Frontmatter = fm
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	served := make(map[string][]byte, len(files))
	for _, rel := range rels {
		data := files[rel]
		uri := dir + "/" + rel
		man.Resources = append(man.Resources, downstream.SkillResourceRef{
			URI: uri, Digest: skillDigest(data), Size: len(data),
		})
		served[uri] = data
	}
	return man, served
}

func skillsTestManager(t *testing.T, cfg *config.Config, upstreams map[string]*skillUpstream) (*Manager, *bytes.Buffer) {
	t.Helper()
	sessions := make(map[string]*mcp.ClientSession, len(upstreams))
	for name, u := range upstreams {
		sessions[name] = u.session(t)
	}
	var logs bytes.Buffer
	m := New(cfg, "test", nil)
	m.logger = slog.New(slog.NewTextHandler(&logs, nil))
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		cs, ok := sessions[srv.Name]
		if !ok {
			return nil, fmt.Errorf("no fake upstream for %s", srv.Name)
		}
		return cs, nil
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, &logs
}

func exposedSkills(names ...string) []*config.Server {
	servers := make([]*config.Server, 0, len(names))
	for _, name := range names {
		srv := stdio(name)
		srv.Expose = []string{config.ExposeSkills}
		servers = append(servers, srv)
	}
	return servers
}

func skillByURI(list []skillEntry, uri string) *skillEntry {
	for i := range list {
		if list[i].URI == uri {
			return &list[i]
		}
	}
	return nil
}

func metaSkills(t *testing.T, res *skills.ListSkillsResult) skillProblems {
	t.Helper()
	var problems skillProblems
	if res.Meta == nil {
		return problems
	}
	raw, err := json.Marshal(res.Meta["skills"])
	if err != nil {
		t.Fatalf("marshal _meta.skills: %v", err)
	}
	if err := json.Unmarshal(raw, &problems); err != nil {
		t.Fatalf("unmarshal _meta.skills: %v", err)
	}
	return problems
}

// One entry the SDK would reject must be skipped with a reason, not turn the
// whole page into Internal Error: AddHandlers validates the completed list.
func TestSkillsListSkipsSDKInvalidEntries(t *testing.T) {
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Valid alpha."),
	})
	badName, _ := fakeSkill(t, "skill://west/foo--bar", map[string][]byte{
		skillFileName: skillMarkdown("foo--bar", "Double hyphen."),
	})
	badURI, badURIFiles := fakeSkill(t, "skill://west/notes", map[string][]byte{
		skillFileName: skillMarkdown("notes", "Query in a resource URI."),
		"notes.txt":   []byte("x"),
	})
	badURI.Resources = append(badURI.Resources, downstream.SkillResourceRef{
		URI: "skill://west/notes/extra.txt?download=1", Digest: skillDigest([]byte("x")), Size: 1,
	})
	files := make(map[string][]byte, len(alphaFiles)+len(badURIFiles))
	for uri, data := range alphaFiles {
		files[uri] = data
	}
	for uri, data := range badURIFiles {
		files[uri] = data
	}
	m, _ := skillsTestManager(t, &config.Config{Servers: exposedSkills("west")},
		map[string]*skillUpstream{"west": {
			pages: [][]downstream.SkillManifest{{alpha, badName, badURI}},
			files: files,
		}})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs) // must succeed, not fail as a whole
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md") == nil {
		t.Fatalf("valid skill lost: %+v", res.Skills)
	}
	for _, uri := range []string{
		"skill://mcprig/west/foo--bar/SKILL.md",
		"skill://mcprig/west/notes/SKILL.md",
	} {
		if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
			t.Errorf("refused skill %q is in the list", uri)
		}
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 2 {
		t.Fatalf("skipped = %+v, want 2", problems.Skipped)
	}
	reasons := make(map[string]string, len(problems.Skipped))
	for _, skip := range problems.Skipped {
		reasons[skip.URI] = skip.Reason
	}
	if r := reasons[badName.URI]; !strings.Contains(r, "must match") {
		t.Errorf("bad name not refused by the SDK rule: %q", r)
	}
	if r := reasons[badURI.URI]; !strings.Contains(r, "invalid resource URI") {
		t.Errorf("query URI not refused: %q", r)
	}
}

func TestParseSkillURI(t *testing.T) {
	cases := []struct {
		uri     string
		want    skillURI
		wantOK  bool
		comment string
	}{
		{"skill://mcprig/alpha/SKILL.md", skillURI{name: "alpha", rel: skillFileName}, true, "own skill"},
		{"skill://mcprig/alpha/notes.txt", skillURI{name: "alpha", rel: "notes.txt"}, true, "own extra file"},
		{"skill://mcprig/west/alpha/SKILL.md", skillURI{server: "west", name: "alpha", rel: skillFileName}, true, "downstream"},
		{"skill://mcprig/mcprig/alpha/SKILL.md", skillURI{server: "mcprig", name: "alpha", rel: skillFileName}, true, "downstream named mcprig"},
		{"skill://mcprig/west/alpha/sub/file.md", skillURI{server: "west", name: "alpha", rel: "sub/file.md"}, true, "nested relpath"},
		{"skill://other/alpha/SKILL.md", skillURI{}, false, "foreign scheme"},
		{"skill://mcprig/alpha", skillURI{}, false, "one segment"},
		{"skill://mcprig//alpha/SKILL.md", skillURI{}, false, "empty server"},
		{"skill://mcprig/west/alpha/", skillURI{}, false, "empty relpath"},
		{`skill://mcprig/w\est/alpha/SKILL.md`, skillURI{}, false, "backslash"},
	}
	for _, tc := range cases {
		got, ok := parseSkillURI(tc.uri)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("%s (%s): got %+v, %v; want %+v, %v", tc.uri, tc.comment, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestNamespaceSkill(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha skill.")
	notes := []byte("notes  ")
	man, _ := fakeSkill(t, "skill://owner/alpha", map[string][]byte{
		skillFileName: md,
		"notes.txt":   notes,
	})
	entry, err := namespaceSkill("west", man)
	if err != nil {
		t.Fatalf("namespaceSkill: %v", err)
	}
	if entry.URI != "skill://mcprig/west/alpha/SKILL.md" {
		t.Fatalf("uri = %q", entry.URI)
	}
	if entry.Frontmatter.Name() != "alpha" || entry.Frontmatter.Description() != "Alpha skill." {
		t.Fatalf("frontmatter rewritten: %+v", entry.Frontmatter)
	}
	if len(entry.Resources) != 2 {
		t.Fatalf("resources = %+v", entry.Resources)
	}
	if entry.Resources[1].URI != "skill://mcprig/west/alpha/notes.txt" {
		t.Fatalf("resource uri = %q", entry.Resources[1].URI)
	}
	if entry.Resources[1].Digest != skillDigest(notes) || entry.Resources[1].Size != len(notes) {
		t.Fatalf("digest/size rewritten: %+v", entry.Resources[1])
	}

	// Any original scheme is accepted: only the name segment before SKILL.md
	// and the resource prefix matter.
	fileMan, _ := fakeSkill(t, "file:///skills/alpha", map[string][]byte{skillFileName: md})
	if _, err := namespaceSkill("west", fileMan); err != nil {
		t.Fatalf("file:// manifest rejected: %v", err)
	}
}

func TestNamespaceSkillRejects(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha skill.")
	ok := func() downstream.SkillManifest {
		man, _ := fakeSkill(t, "skill://owner/alpha", map[string][]byte{skillFileName: md})
		return man
	}
	res := func(uri string, size int) downstream.SkillResourceRef {
		return downstream.SkillResourceRef{URI: uri, Digest: skillDigest(md), Size: size}
	}
	cases := []struct {
		name string
		man  func() downstream.SkillManifest
		want string
	}{
		{
			name: "name and path disagree",
			man: func() downstream.SkillManifest {
				m := ok()
				m.URI = "skill://owner/beta/SKILL.md"
				m.Resources[0].URI = m.URI
				return m
			},
			want: "must end with",
		},
		{
			name: "upper-case name",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Frontmatter["name"] = "Alpha"
				return m
			},
			want: "must match",
		},
		{
			name: "empty description",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Frontmatter["description"] = ""
				return m
			},
			want: "description length",
		},
		{
			name: "traversal relpath",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources = append(m.Resources, res("skill://owner/alpha/../evil.txt", 3))
				return m
			},
			want: "is outside",
		},
		{
			name: "resource outside the skill directory",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources = append(m.Resources, res("skill://owner/other.txt", 3))
				return m
			},
			want: "is outside",
		},
		{
			name: "malformed digest",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources[0].Digest = "sha256:zz"
				return m
			},
			want: "malformed digest",
		},
		{
			name: "negative size",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources[0].Size = -1
				return m
			},
			want: "negative size",
		},
		{
			name: "too many resources",
			man: func() downstream.SkillManifest {
				m := ok()
				for i := 0; i < skillMaxResources; i++ {
					m.Resources = append(m.Resources, res(fmt.Sprintf("skill://owner/alpha/f-%d.txt", i), 1))
				}
				return m
			},
			want: "resources count",
		},
		{
			name: "resources total too big",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources = append(m.Resources, res("skill://owner/alpha/big.bin", skillMaxTotalSize+1))
				return m
			},
			want: "total",
		},
		{
			name: "duplicate resource",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources = append(m.Resources, m.Resources[0])
				return m
			},
			want: "duplicate",
		},
		{
			name: "SKILL.md not declared",
			man: func() downstream.SkillManifest {
				m := ok()
				m.Resources = append(m.Resources, res("skill://owner/alpha/notes.txt", 3))
				m.Resources = m.Resources[1:]
				return m
			},
			want: "missing from resources",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := namespaceSkill("west", tc.man())
			if err == nil {
				t.Fatal("invalid manifest accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// TestSkillsListAggregates: own skills keep their two-segment URIs, every
// downstream skill gains its server segment, and two servers with the same
// skill name stay distinct. The own name sorts after the downstream server
// names, so URI order alone would lose the own-first group.
func TestSkillsListAggregates(t *testing.T) {
	ownMD := skillMarkdown("zeta", "Own zeta.")
	setDir := t.TempDir()
	ownDir := filepath.Join(setDir, "skills", "zeta")
	if err := os.MkdirAll(ownDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ownDir, skillFileName), ownMD, 0o644); err != nil {
		t.Fatal(err)
	}
	// Свой файл в подкаталоге: URI глубиной 3+, как у downstream-скилла, но
	// зарегистрирован прокси и обязан остаться своим.
	nested := []byte("own nested file\n")
	if err := os.MkdirAll(filepath.Join(ownDir, "west"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ownDir, "west", "notes.md"), nested, 0o644); err != nil {
		t.Fatal(err)
	}

	mk := func(server string) *skillUpstream {
		man, files := fakeSkill(t, "skill://"+server+"/alpha", map[string][]byte{
			skillFileName: skillMarkdown("alpha", server+" alpha."),
		})
		return &skillUpstream{pages: [][]downstream.SkillManifest{{man}}, files: files}
	}
	cfg := &config.Config{Servers: exposedSkills("west", "mcprig")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": mk("west"), "mcprig": mk("mcprig")})
	m.SetDir = setDir
	cs := skillsClient(t, m.Server())

	list := listSkills(t, cs)
	// Own group first: zeta sorts after the downstream server names, so plain
	// URI order would place it last.
	ownIdx, firstDown := -1, -1
	for i, e := range list {
		if e.URI == "skill://mcprig/zeta/SKILL.md" {
			ownIdx = i
		}
		if u, ok := parseSkillURI(e.URI); ok && u.server != "" && firstDown < 0 {
			firstDown = i
		}
	}
	if ownIdx < 0 || firstDown < 0 || ownIdx > firstDown {
		t.Fatalf("own group not first: own %d, first downstream %d: %v", ownIdx, firstDown, list)
	}
	uris := make(map[string]bool, len(list))
	for _, e := range list {
		uris[e.URI] = true
	}
	for _, want := range []string{
		"skill://mcprig/zeta/SKILL.md",         // own, 2 segments
		"skill://mcprig/west/alpha/SKILL.md",   // downstream
		"skill://mcprig/mcprig/alpha/SKILL.md", // downstream server named mcprig, 4 segments
	} {
		if !uris[want] {
			t.Errorf("missing %q in %v", want, uris)
		}
	}
	if len(uris) != len(list) {
		t.Errorf("duplicate URIs in %v", list)
	}

	// Own two-segment URI still reads the own bytes through the SDK handler.
	own := skillByURI(list, "skill://mcprig/zeta/SKILL.md")
	if own == nil {
		t.Fatal("own zeta missing")
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: own.URI})
	if err != nil {
		t.Fatalf("read own: %v", err)
	}
	if rr.Contents[0].Text != string(ownMD) {
		t.Fatalf("own bytes differ: %q", rr.Contents[0].Text)
	}
	// Глубокий URI своего файла не должен уйти в downstream-роутинг.
	nestedURI := "skill://mcprig/zeta/west/notes.md"
	rr, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: nestedURI})
	if err != nil {
		t.Fatalf("read own nested: %v", err)
	}
	if rr.Contents[0].Text != string(nested) {
		t.Fatalf("own nested bytes differ: %q", rr.Contents[0].Text)
	}
	// Downstream server named mcprig: its 4-segment URI routes to that server,
	// not to the own two-segment skill.
	rr, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/mcprig/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("read downstream mcprig: %v", err)
	}
	if want := string(skillMarkdown("alpha", "mcprig alpha.")); rr.Contents[0].Text != want {
		t.Fatalf("mcprig/alpha served %q, want downstream %q", rr.Contents[0].Text, want)
	}
}

// TestSkillsListReportsRefusals: a missing capability, a broken server and a
// malformed skill never become an error entry inside skills; they travel in
// _meta.skills and one server never hides another.
func TestSkillsListReportsRefusals(t *testing.T) {
	good, goodFiles := fakeSkill(t, "skill://good/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Good alpha."),
	})
	upstreams := map[string]*skillUpstream{
		"good":  {pages: [][]downstream.SkillManifest{{good}}, files: goodFiles},
		"plain": {noSkillExt: true},
		"boom":  {listErr: fmt.Errorf("upstream exploded")},
	}
	cfg := &config.Config{Servers: exposedSkills("boom", "good", "plain")}
	m, logs := skillsTestManager(t, cfg, upstreams)
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/good/alpha/SKILL.md") == nil {
		t.Fatalf("good server lost: %+v", res.Skills)
	}
	problems := metaSkills(t, res)
	if len(problems.Undeclared) != 1 || problems.Undeclared[0] != "plain" {
		t.Errorf("undeclared = %v, want [plain]", problems.Undeclared)
	}
	if reason := problems.Errors["boom"]; !strings.Contains(reason, "upstream exploded") {
		t.Errorf("errors[boom] = %q", reason)
	}
	if _, ok := problems.Errors["good"]; ok {
		t.Errorf("good server reported an error: %v", problems.Errors)
	}
	for _, want := range []string{"plain", "boom"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("refusal of %s not logged: %q", want, logs.String())
		}
	}
	// Every refusal has a reason; nothing was silently dropped.
	if len(problems.Skipped) != 0 {
		t.Errorf("skipped = %+v, want none", problems.Skipped)
	}
}

// TestSkillsListSkipped: a malformed manifest, a duplicate name, a secret in the
// description and a denied permission skip one skill each, with reasons.
func TestSkillsListSkipped(t *testing.T) {
	const secret = "s3cr3t-value-123"
	alphaMD := skillMarkdown("alpha", "Alpha skill.")
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: alphaMD})
	dup, _ := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: skillMarkdown("alpha", "Dup alpha.")})
	secretSkill, _ := fakeSkill(t, "skill://west/secret", map[string][]byte{
		skillFileName: skillMarkdown("secret", "Description repeats "+secret),
	})
	beta, _ := fakeSkill(t, "skill://west/beta", map[string][]byte{
		skillFileName: skillMarkdown("beta", "Beta skill."),
	})
	traversal, _ := fakeSkill(t, "skill://west/trav", map[string][]byte{
		skillFileName: skillMarkdown("trav", "Traversal."),
	})
	traversal.Resources = append(traversal.Resources, downstream.SkillResourceRef{
		URI: "skill://west/trav/../evil.txt", Digest: skillDigest([]byte("x")), Size: 1,
	})

	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"TOKEN": secret}
	cfg := &config.Config{
		Servers: []*config.Server{srv},
		Permissions: &config.Permissions{Rules: []config.Rule{
			{Pattern: "skill:beta", Action: config.PermissionDeny, Message: "beta закрыта"},
		}},
	}
	upstream := &skillUpstream{
		pages: [][]downstream.SkillManifest{{alpha, dup, secretSkill, beta, traversal}},
		files: alphaFiles,
	}
	m, logs := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": upstream})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md") == nil {
		t.Fatalf("valid skill lost: %+v", res.Skills)
	}
	for _, uri := range []string{
		"skill://mcprig/west/beta/SKILL.md",
		"skill://mcprig/west/secret/SKILL.md",
		"skill://mcprig/west/trav/SKILL.md",
	} {
		if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
			t.Errorf("refused skill %q is in the list", uri)
		}
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 4 {
		t.Fatalf("skipped = %+v, want 4", problems.Skipped)
	}
	reasons := make(map[string]string, len(problems.Skipped))
	for _, skip := range problems.Skipped {
		reasons[skip.URI] = skip.Reason
	}
	if r := reasons[dup.URI]; !strings.Contains(r, "duplicate") {
		t.Errorf("duplicate not refused: %q", r)
	}
	if r := reasons[secretSkill.URI]; !strings.Contains(r, "секрет") {
		t.Errorf("description secret not refused: %q", r)
	}
	if r := reasons[beta.URI]; !strings.Contains(r, "beta закрыта") {
		t.Errorf("permission not applied: %q", r)
	}
	if r := reasons[traversal.URI]; !strings.Contains(r, "outside") {
		t.Errorf("traversal not refused: %q", r)
	}
	if !strings.Contains(logs.String(), "duplicate") {
		t.Errorf("refusal not logged: %q", logs.String())
	}
}

// TestSkillsFrontmatterSecretRefused: a secret in frontmatter cannot be masked —
// the client compares the served frontmatter with SKILL.md key-for-key — so the
// skill is refused on an explicit token (including a metadata key), while benign
// header/env values (Accept, NODE_ENV) stay visible. A skill with clean
// frontmatter keeps the resource rules: benign text is not masked, a clean blob
// keeps its bytes, an explicit secret in a resource refuses the read.
func TestSkillsFrontmatterSecretRefused(t *testing.T) {
	const accept = "application/json"
	const env = "production"
	const token = "tok-real-secret-987"
	const pat = "ghp_secretvalue123"
	// alpha несёт широкие значения — заголовок и env без «секретного» имени.
	// Фронтматтер маскировать нельзя, но и отказывать безвредному значению
	// нельзя: скилл обязан отдаваться дословно.
	alphaMD := []byte("---\nname: alpha\ndescription: \"Calls with Accept: " + accept +
		" under NODE_ENV=" + env + ".\"\nmetadata:\n  env: " + env +
		"\n  accept: \"" + accept + "\"\n---\n# alpha\n")
	cleanMD := skillMarkdown("clean", "Clean frontmatter.")
	blob := []byte("\xff\x00clean binary payload\x00\xff")
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: alphaMD})
	clean, cleanFiles := fakeSkill(t, "skill://west/clean", map[string][]byte{
		skillFileName: cleanMD,
		"blob.bin":    blob,
		"notes.txt":   []byte("Accept: " + accept),
		"leak.txt":    []byte("value " + token),
		"pat.bin":     []byte("\xff\x00raw " + pat + "\x00\xff"),
	})
	beta, _ := fakeSkill(t, "skill://west/beta", map[string][]byte{
		skillFileName: skillMarkdown("beta", "Leaks "+token+"."),
	})
	// gamma прячет явный секрет в ключе metadata: ключи проверяются наравне со
	// значениями.
	gammaMD := []byte("---\nname: gamma\ndescription: \"Gamma.\"\nmetadata:\n  \"" + token + "\": value\n---\n# gamma\n")
	gamma, _ := fakeSkill(t, "skill://west/gamma", map[string][]byte{skillFileName: gammaMD})
	files := make(map[string][]byte, len(alphaFiles)+len(cleanFiles))
	for rel, data := range alphaFiles {
		files[rel] = data
	}
	for rel, data := range cleanFiles {
		files[rel] = data
	}
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Headers = map[string]string{"Accept": accept}
	srv.Env = map[string]string{"NODE_ENV": env, "API_TOKEN": token, "GITHUB_PAT": pat}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	m, logs := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{alpha, clean, beta, gamma}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	wantAlpha, err := parseSkillFrontmatter(alphaMD)
	if err != nil {
		t.Fatalf("alpha frontmatter: %v", err)
	}
	if entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md"); entry == nil {
		t.Fatal("wide value under an implicit name must not cost the skill")
	} else if !reflect.DeepEqual(entry.Frontmatter, wantAlpha) {
		t.Fatalf("alpha frontmatter = %#v, want %#v", entry.Frontmatter, wantAlpha)
	}
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/beta/SKILL.md") != nil {
		t.Fatal("explicit token in frontmatter must cost the skill")
	}
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/gamma/SKILL.md") != nil {
		t.Fatal("explicit token in a metadata key must cost the skill")
	}
	reasons := metaSkills(t, res).Skipped
	if len(reasons) != 2 {
		t.Fatalf("skipped = %+v, want 2", reasons)
	}
	for _, skip := range reasons {
		if !strings.Contains(skip.Reason, "секрет") {
			t.Errorf("frontmatter refusal not reported: %+v", skip)
		}
		if strings.Contains(skip.Reason, token) {
			t.Errorf("secret leaked through the skip reason: %q", skip.Reason)
		}
	}
	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("get of a benign frontmatter = %v", err)
	}
	if fm := map[string]any(entryFromSDK(got.Skill).Frontmatter); !reflect.DeepEqual(fm, map[string]any(wantAlpha)) {
		t.Fatalf("get frontmatter = %#v, want %#v", fm, wantAlpha)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
		URI: "skill://mcprig/west/beta/SKILL.md",
	}); err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("get of a refused frontmatter = %v, want секрет error", err)
	}

	if !hasSkill(t, cs, "skill://mcprig/west/clean/SKILL.md") {
		t.Fatalf("clean frontmatter lost: %+v", res.Skills)
	}
	// Accept: application/json под безобидным именем — benign-заголовок, в
	// текстовом ресурсе он теперь не маскируется (frontmatter и так дословный).
	// Секретные значения (token/pat) в теле ресурса оставаться не должны.
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/clean/notes.txt",
	})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	body := rr.Contents[0].Text
	if body != "Accept: "+accept {
		t.Fatalf("benign header value must stay verbatim, got %q", body)
	}
	if strings.Contains(body, "***") {
		t.Fatalf("benign header value was masked: %q", body)
	}

	brr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/clean/blob.bin",
	})
	if err != nil {
		t.Fatalf("blob read: %v", err)
	}
	if len(brr.Contents) != 1 || !bytes.Equal(brr.Contents[0].Blob, blob) {
		t.Fatalf("clean blob must be served byte-for-byte: %+v", brr.Contents)
	}

	// A wide value under an implicit name cannot be masked in a blob, so the read
	// must refuse instead of handing the bytes over.
	_, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/clean/pat.bin",
	})
	if err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("wide secret in a blob must refuse the read, got %v", err)
	}
	if strings.Contains(err.Error(), pat) {
		t.Fatalf("blob secret leaked through the error: %v", err)
	}

	_, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/clean/leak.txt",
	})
	if err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("explicit secret in text must refuse the read, got %v", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("secret leaked through the error: %v", err)
	}

	for _, leaked := range []string{accept, env, token, pat} {
		if strings.Contains(logs.String(), leaked) {
			t.Fatalf("value %q leaked into the log: %q", leaked, logs.String())
		}
	}
}

// TestSkillsFrontmatterSecretRefusedNormalized: ExplicitSecrets повторяет
// разбор секретных полей Secrets — короткий пароль (DB_PASSWORD), остаток
// Authorization: Basic и значение Cookie тоже отказ во frontmatter (он не
// маскируется), а benign frontmatter отдаётся дословно без ***.
func TestSkillsFrontmatterSecretRefusedNormalized(t *testing.T) {
	shortPass := "pass" + "12"
	basicCred := base64.StdEncoding.EncodeToString([]byte("user" + ":" + "secret"))
	cookieVal := "abc" + "12345"
	otherVal := "xyz" + "98765"
	cookie := "session=" + cookieVal + "; other=" + otherVal

	dir := t.TempDir()
	writeSkill(t, dir, "short", "---\nname: short\ndescription: \"Uses "+shortPass+" here.\"\n---\n# short\n", nil)
	writeSkill(t, dir, "basic", "---\nname: basic\ndescription: \"Auth "+basicCred+" here.\"\n---\n# basic\n", nil)
	writeSkill(t, dir, "cookie", "---\nname: cookie\ndescription: \"Cookie "+cookieVal+" here.\"\n---\n# cookie\n", nil)
	benignMD := skillMarkdownString("benign", "Benign frontmatter stays verbatim.")
	writeSkill(t, dir, "benign", benignMD, nil)

	srv := diskServer("tool", dir)
	srv.Env = map[string]string{"DB_PASSWORD": shortPass, "NODE_ENV": "production"}
	srv.Headers = map[string]string{
		"Authorization": "Basic " + basicCred,
		"Cookie":        cookie,
		"Accept":        "application/json",
	}
	m, _, logs := diskManager(t, srv)
	cs := skillsClient(t, m.Server())
	res := listResult(t, cs)

	for _, name := range []string{"short", "basic", "cookie"} {
		uri := "skill://mcprig/tool/" + name + "/SKILL.md"
		if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
			t.Fatalf("frontmatter с секретом (%s) не отклонён: %s", name, uri)
		}
		if _, err := skillGet(t, cs, uri); err == nil || !strings.Contains(err.Error(), "секрет") {
			t.Fatalf("get %s = %v, ждали отказ по секрету", name, err)
		} else {
			for _, leaked := range []string{shortPass, basicCred, cookieVal, otherVal} {
				if strings.Contains(err.Error(), leaked) {
					t.Fatalf("секрет %q утёк в ошибку get %s: %v", leaked, name, err)
				}
			}
		}
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 3 {
		t.Fatalf("skipped = %+v, want 3", skipped)
	}
	for _, skip := range skipped {
		if !strings.Contains(skip.Reason, "секрет") {
			t.Errorf("frontmatter refusal not reported: %+v", skip)
		}
		for _, leaked := range []string{shortPass, basicCred, cookieVal, otherVal} {
			if strings.Contains(skip.Reason, leaked) {
				t.Errorf("секрет %q утёк в причину пропуска: %q", leaked, skip.Reason)
			}
		}
	}

	benignURI := "skill://mcprig/tool/benign/SKILL.md"
	entry := skillByURI(entriesFromSDK(res.Skills), benignURI)
	if entry == nil {
		t.Fatalf("benign скилл пропал: %+v", res.Skills)
	}
	wantFM, err := parseSkillFrontmatter([]byte(benignMD))
	if err != nil {
		t.Fatalf("benign frontmatter: %v", err)
	}
	if !reflect.DeepEqual(entry.Frontmatter, wantFM) {
		t.Fatalf("benign list frontmatter = %#v, want %#v", entry.Frontmatter, wantFM)
	}
	got, err := skillGet(t, cs, benignURI)
	if err != nil {
		t.Fatalf("get benign = %v", err)
	}
	if !reflect.DeepEqual(got.Frontmatter, wantFM) || strings.Contains(got.Frontmatter.Description(), "***") {
		t.Fatalf("benign get frontmatter = %#v, want %#v без маски", got.Frontmatter, wantFM)
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: benignURI})
	if err != nil {
		t.Fatalf("read benign SKILL.md: %v", err)
	}
	if body := rr.Contents[0].Text; body != benignMD || strings.Contains(body, "***") {
		t.Fatalf("benign SKILL.md = %q, want %q байт-в-байт без маски", body, benignMD)
	}
	for _, leaked := range []string{shortPass, basicCred, cookieVal, otherVal} {
		if strings.Contains(logs.String(), leaked) {
			t.Fatalf("секрет %q утёк в лог: %q", leaked, logs.String())
		}
	}
}

func TestSkillsDirNonJSONFrontmatter(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "good", skillMarkdownString("good", "Good."), nil)
	// .inf проходит YAML, но json.Marshal(frontmatter) в SDK роняет всю
	// страницу skills/list — отказывать должен один скилл.
	writeSkill(t, dir, "inf", "---\nname: inf\ndescription: Returns infinity.\nfoo: .inf\n---\n# inf\n", nil)
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())
	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/tool/good/SKILL.md") == nil {
		t.Fatal("сосед с нормальным frontmatter пропал из списка")
	}
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/tool/inf/SKILL.md") != nil {
		t.Fatal("скилл с .inf во frontmatter попал в список")
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "not JSON-compatible") {
		t.Fatalf("skip = %+v, want one JSON-compatible marker", skipped)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
		URI: "skill://mcprig/tool/inf/SKILL.md",
	}); err == nil {
		t.Fatal("get of a non-JSON frontmatter must fail")
	}

	// Операторский каталог: сломанный скилл отбрасывается при загрузке, сосед и
	// список целы. Отчёта skipped тут нет — свой снимок не отдаёт _meta.
	t.Run("operator catalog", func(t *testing.T) {
		setDir := t.TempDir()
		opDir := filepath.Join(setDir, "skills")
		writeSkill(t, opDir, "good", skillMarkdownString("good", "Good."), nil)
		writeSkill(t, opDir, "inf", "---\nname: inf\ndescription: Returns infinity.\nfoo: .inf\n---\n# inf\n", nil)
		m := New(&config.Config{}, "test", nil)
		t.Cleanup(func() { _ = m.Close() })
		m.SetDir = setDir
		cs := skillsClient(t, m.Server())
		res := listResult(t, cs)
		if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/good/SKILL.md") == nil {
			t.Fatal("сосед в операторском каталоге пропал")
		}
		if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/inf/SKILL.md") != nil {
			t.Fatal("скилл с .inf попал в операторский снимок")
		}
	})
}

// Approve downstream-скилла меняет только вердикт карантина: own-ресурсы те же,
// поэтому SDK сам list_changed не шлёт — reloadSkills обязан разослать его всем
// сессиям, иначе клиент не перечитает каталог. Reload неизменного снимка, наоборот,
// уведомлений не шлёт.
func TestSkillsReloadNotifiesDownstreamOnlyChange(t *testing.T) {
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	cs, changed := skillsClientNotify(t, m.Server())
	if got := entriesFromSDK(listResult(t, cs).Skills); len(got) == 0 {
		t.Fatal("downstream-скилл не попал в список")
	}
	key := toollock.Key("west", "alpha")
	entry := toollock.ReadSkills(m.skillsLockPath()).Skills[key]
	if entry.Hash == "" || entry.Seen != "" {
		t.Fatalf("первый list не записал автоодобрение: %+v", entry)
	}
	approvedHash := entry.Hash

	waitNotify := func(what string) {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: клиент не получил list_changed за 3 с", what)
		}
	}
	silent := func(what string, d time.Duration) {
		t.Helper()
		select {
		case <-changed:
			t.Fatalf("%s: лишний list_changed", what)
		case <-time.After(d):
		}
	}
	drain := func() {
		for {
			select {
			case <-changed:
			default:
				return
			}
		}
	}

	// Подтверждаем, что подписка жива: реальная смена записи карантина
	// (только вердикт, own-ресурсы те же) обязана дать list_changed.
	deadline := time.Now().Add(3 * time.Second)
	live := false
	for i := 0; time.Now().Before(deadline) && !live; i++ {
		if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
			e := f.Skills[key]
			e.Hash = approvedHash
			e.Seen = ""
			e.ApprovedBy = "panel"
			e.ApprovedAt = time.Date(2026, 12, 16, 0, 0, i%60, 0, time.UTC).Format(time.RFC3339)
			f.Skills[key] = e
			return true
		}); err != nil {
			t.Fatalf("UpdateSkills: %v", err)
		}
		m.reloadSkills(m.cfgSkills())
		select {
		case <-changed:
			live = true
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !live {
		t.Fatal("клиент не получил list_changed на смену вердикта за 3 с")
	}
	time.Sleep(30 * time.Millisecond)
	drain()

	// Reload без изменения видимого снимка уведомлений не шлёт.
	m.reloadSkills(m.cfgSkills())
	silent("reload без изменений", 150*time.Millisecond)

	// Пришёл новый манифест: запись карантина уходит в pending (Seen — новый
	// хэш, Hash — прежнее одобрение); own-ресурсы те же, меняется вердикт.
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		e := f.Skills[key]
		e.Hash = strings.Repeat("0", len(approvedHash))
		e.Seen = approvedHash
		e.ApprovedBy = "auto"
		e.ApprovedAt = ""
		f.Skills[key] = e
		return true
	}); err != nil {
		t.Fatalf("UpdateSkills pending: %v", err)
	}
	m.reloadSkills(m.cfgSkills())
	waitNotify("pending downstream-скилла")
	silent("после pending", 100*time.Millisecond)
	if e := skillByURI(listSkills(t, cs), "skill://mcprig/west/alpha/SKILL.md"); e != nil {
		t.Fatalf("pending-скилл отдан: %+v", e)
	}

	// ApproveSkill возвращает вердикт: снова меняется только запись карантина.
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		approved, ok := toollock.ApproveSkill(f.Skills[key], "panel", "2026-12-16T00:00:00Z")
		if !ok {
			return false
		}
		f.Skills[key] = approved
		return true
	}); err != nil {
		t.Fatalf("ApproveSkill: %v", err)
	}
	m.reloadSkills(m.cfgSkills())
	waitNotify("approve downstream-скилла")
	silent("после approve", 100*time.Millisecond)
	if e := skillByURI(listSkills(t, cs), "skill://mcprig/west/alpha/SKILL.md"); e == nil {
		t.Fatal("одобренный downstream-скилл пропал из списка")
	}

	m.reloadSkills(m.cfgSkills())
	silent("reload без изменений после approve", 150*time.Millisecond)
}

// TestSkillsReadPassThrough: resources/read of a namespaced URI reaches the
// owner, verifies digest and size, and answers with the owner's bytes and MIME
// under the namespaced URI.
// richSkillMD carries every optional frontmatter field the client understands
// plus a nested metadata mapping: the client compares its YAML with the served
// frontmatter key-for-key.
const richSkillMD = "---\n" +
	"name: rich\n" +
	"description: Rich skill.\n" +
	"license: MIT\n" +
	"compatibility: Requires git and node 22+\n" +
	"metadata:\n  author: example-org\n  version: \"1.0\"\n" +
	"allowed-tools: Bash(git:*) Read\n" +
	"---\n# Rich\n\nbody\n"

func richFrontmatter() map[string]any {
	return map[string]any{
		"name": "rich", "description": "Rich skill.", "license": "MIT",
		"compatibility": "Requires git and node 22+",
		"metadata":      map[string]any{"author": "example-org", "version": "1.0"},
		"allowed-tools": "Bash(git:*) Read",
	}
}

// TestSkillsRichFrontmatter: both sources (skillsDir and the extension) serve
// every frontmatter field unchanged, nested maps included, and the SDK's
// VerifySkillMD accepts the served frontmatter against the SKILL.md bytes.
func TestSkillsRichFrontmatter(t *testing.T) {
	assertRich := func(t *testing.T, cs *mcp.ClientSession, uri string) {
		t.Helper()
		res := listResult(t, cs)
		entry := skillByURI(entriesFromSDK(res.Skills), uri)
		if entry == nil {
			t.Fatalf("rich skill missing from list: %+v", res.Skills)
		}
		if got := map[string]any(entry.Frontmatter); !reflect.DeepEqual(got, richFrontmatter()) {
			t.Fatalf("listed frontmatter = %#v, want %#v", got, richFrontmatter())
		}
		got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if gotFM := map[string]any(got.Skill.Frontmatter); !reflect.DeepEqual(gotFM, richFrontmatter()) {
			t.Fatalf("get frontmatter = %#v, want %#v", gotFM, richFrontmatter())
		}
		if err := skills.VerifySkillMD(got.Skill, []byte(readText(t, cs, uri))); err != nil {
			t.Fatalf("VerifySkillMD on served bytes: %v", err)
		}
	}

	t.Run("dir", func(t *testing.T) {
		dir := t.TempDir()
		writeSkill(t, dir, "rich", richSkillMD, nil)
		m, _, _ := diskManager(t, diskServer("tool", dir))
		assertRich(t, skillsClient(t, m.Server()), "skill://mcprig/tool/rich/SKILL.md")
	})

	t.Run("extension", func(t *testing.T) {
		man, files := fakeSkill(t, "skill://west/rich", map[string][]byte{skillFileName: []byte(richSkillMD)})
		cfg := &config.Config{Servers: exposedSkills("west")}
		m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
			pages: [][]downstream.SkillManifest{{man}}, files: files,
		}})
		assertRich(t, skillsClient(t, m.Server()), "skill://mcprig/west/rich/SKILL.md")
	})
}

// TestSkillsDirFrontmatterSecret: a secret in the frontmatter of a skillsDir
// entry cannot be masked without breaking the client's YAML comparison, so the
// skill is skipped with a reason and get refuses it; the value never reaches
// the log or the error.
func TestSkillsDirFrontmatterSecret(t *testing.T) {
	const secret = "s3cr3t-value-123"
	const env = "production"
	dir := t.TempDir()
	writeSkill(t, dir, "leaky", "---\nname: leaky\ndescription: Repeats "+secret+".\n---\n", nil)
	// Сосед с широким значением без «секретного» имени: отказ здесь стоил бы
	// обычному скиллу каталога.
	writeSkill(t, dir, "benign", "---\nname: benign\ndescription: Runs under NODE_ENV "+env+".\nmetadata:\n  env: "+env+"\n---\n", nil)
	srv := diskServer("tool", dir)
	srv.Env = map[string]string{"TOKEN": secret, "NODE_ENV": env}
	m, _, logs := diskManager(t, srv)
	cs := skillsClient(t, m.Server())

	uri := "skill://mcprig/tool/leaky/SKILL.md"
	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
		t.Fatal("frontmatter secret did not remove the skill")
	}
	benignURI := "skill://mcprig/tool/benign/SKILL.md"
	if skillByURI(entriesFromSDK(res.Skills), benignURI) == nil {
		t.Fatal("широкое значение в frontmatter стоило обычному скиллу каталога")
	}
	if got, err := skillGet(t, cs, benignURI); err != nil || got.Frontmatter["metadata"] == nil {
		t.Fatalf("benign get = %+v / %v", got, err)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || !strings.Contains(skipped[0].URI, "leaky") || !strings.Contains(skipped[0].Reason, "секрет") {
		t.Fatalf("skip = %+v, want one with a secret reason", skipped)
	}
	if strings.Contains(skipped[0].Reason, secret) {
		t.Fatalf("secret leaked through the skip reason: %q", skipped[0].Reason)
	}
	_, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
	if err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("get = %v, want a secret error", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("secret leaked through the error: %v", err)
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("secret leaked into the log: %q", logs.String())
	}
}

func TestSkillsReadPassThrough(t *testing.T) {
	md := []byte("---\nname: alpha\ndescription: \"Alpha: exact bytes.\"\n---\n# Alpha\n\ntrailing  ")
	notes := []byte("line one  \r\nline two")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
		"notes.txt":   notes,
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	for uri, want := range map[string][]byte{
		"skill://mcprig/west/alpha/SKILL.md":  md,
		"skill://mcprig/west/alpha/notes.txt": notes,
	} {
		rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("read %s: %v", uri, err)
		}
		if len(rr.Contents) != 1 {
			t.Fatalf("%s contents = %d", uri, len(rr.Contents))
		}
		content := rr.Contents[0]
		if content.URI != uri {
			t.Fatalf("content uri = %q, want %q", content.URI, uri)
		}
		if !bytes.Equal([]byte(content.Text), want) {
			t.Fatalf("%s bytes differ:\n got %q\nwant %q", uri, content.Text, want)
		}
		if content.MIMEType != "text/markdown" && strings.HasSuffix(uri, ".md") {
			t.Fatalf("%s mimeType = %q", uri, content.MIMEType)
		}
	}
}

// TestSkillsReadPassThroughCacheable: a middleware result bypasses the SDK's
// resolveCacheable, so the pass-through must carry the protocol cache hint
// itself — a strict client rejects ttlMs=0 with an empty cacheScope.
func TestSkillsReadPassThroughCacheable(t *testing.T) {
	md := []byte("---\nname: alpha\ndescription: \"Alpha.\"\n---\n# Alpha\n")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rr.TTLMs != skillTTLMs || rr.CacheScope != skillCacheScope {
		t.Fatalf("cache hint = ttlMs %d, cacheScope %q; want %d, %q",
			rr.TTLMs, rr.CacheScope, skillTTLMs, skillCacheScope)
	}
	if len(rr.Contents) != 1 || rr.Contents[0].Text != string(md) {
		t.Fatalf("bytes differ: %+v", rr.Contents)
	}
	// Digest/size describe the owner's raw bytes, not the served copy. The literal
	// is an independent sha256 of md, so this is not a hash of the same helper.
	const rawDigest = "sha256:4a14a18146e3188e78a457cb4b46d345e06f04468e9728f14bce5cc4e507caaf"
	if got := man.Resources[0]; got.Digest != rawDigest || got.Size != len(md) {
		t.Fatalf("manifest digest/size = %s/%d, raw bytes = %s/%d",
			got.Digest, got.Size, rawDigest, len(md))
	}
}

// TestSkillsReadRefusesDigestMismatch: bytes that differ from the manifest are
// never served, not even partially.
func TestSkillsReadRefusesDigestMismatch(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	man.Resources[0].Digest = skillDigest([]byte("something else"))
	// Size stays correct: only the digest is wrong, so the byte count alone
	// cannot pass the check.
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("digest mismatch must fail closed, got %v", err)
	}

	// The mirror case: a correct digest with a wrong size is refused too.
	man2, files2 := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	man2.Resources[0].Size = len(md) + 1
	m2, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man2}}, files: files2,
	}})
	_, err = skillsClient(t, m2.Server()).ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), "digest/size") {
		t.Fatalf("size mismatch must fail closed, got %v", err)
	}
}

// TestSkillsReadRefusesSecret: a secret inside the file is a refusal, never a
// masked body.
func TestSkillsReadRefusesSecret(t *testing.T) {
	const secret = "hunter2-super-secret"
	md := []byte("---\nname: alpha\ndescription: \"Alpha.\"\n---\nbody " + secret + "\n")
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"TOKEN": secret}
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: []*config.Server{srv}}
	m, logs := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("secret must refuse the read, got %v", err)
	}
	if strings.Contains(err.Error(), "***") {
		t.Fatalf("masked bytes leaked through the error: %v", err)
	}
	if !strings.Contains(logs.String(), "секрет") {
		t.Errorf("refusal not logged: %q", logs.String())
	}
}

// TestSkillsGetRoutes: skills/get resolves a namespaced URI through the owner and
// still answers own two-segment URIs from the snapshot.
func TestSkillsGetRoutes(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/alpha/SKILL.md"})
	if err != nil {
		t.Fatalf("downstream get: %v", err)
	}
	if got.Skill.URI != "skill://mcprig/west/alpha/SKILL.md" || got.Skill.Frontmatter.Name() != "alpha" {
		t.Fatalf("downstream get = %+v", got.Skill)
	}

	// Own URI: the P1 answer, from the same connection.
	own, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/mcprig-usage/SKILL.md"})
	if err != nil {
		t.Fatalf("own get: %v", err)
	}
	if own.Skill.URI != "skill://mcprig/mcprig-usage/SKILL.md" {
		t.Fatalf("own get = %+v", own.Skill)
	}

	// A resource path is not a skill URI, and an unknown name is unknown.
	for _, uri := range []string{
		"skill://mcprig/west/alpha/notes.txt",
		"skill://mcprig/west/nope/SKILL.md",
	} {
		if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err == nil {
			t.Errorf("skills/get %s returned no error", uri)
		}
	}
}

// TestSkillsPagination: cursors are followed, and a cursor that repeats ends the
// server instead of spinning.
func TestSkillsPagination(t *testing.T) {
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	beta, betaFiles := fakeSkill(t, "skill://west/beta", map[string][]byte{
		skillFileName: skillMarkdown("beta", "Beta."),
	})
	files := map[string][]byte{}
	for k, v := range alphaFiles {
		files[k] = v
	}
	for k, v := range betaFiles {
		files[k] = v
	}
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{alpha}, {beta}},
		files: files,
	}})
	cs := skillsClient(t, m.Server())
	list := listSkills(t, cs)
	for _, uri := range []string{
		"skill://mcprig/west/alpha/SKILL.md",
		"skill://mcprig/west/beta/SKILL.md",
	} {
		if skillByURI(list, uri) == nil {
			t.Errorf("pagination lost %q: %+v", uri, list)
		}
	}
	// get forwards the cursor: a skill that lives on page 2 is resolvable.
	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/beta/SKILL.md"})
	if err != nil {
		t.Fatalf("get on page 2: %v", err)
	}
	if got.Skill.URI != "skill://mcprig/west/beta/SKILL.md" {
		t.Fatalf("get on page 2 = %+v", got.Skill)
	}

	// A repeated cursor is bounded: the test returns instead of hanging, and the
	// duplicate is skipped with a reason.
	m2, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages:  [][]downstream.SkillManifest{{alpha}},
		files:  alphaFiles,
		repeat: "loop",
	}})
	res := listResult(t, skillsClient(t, m2.Server()))
	count := 0
	for _, e := range entriesFromSDK(res.Skills) {
		if strings.HasPrefix(e.URI, "skill://mcprig/west/") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("repeated cursor produced %d downstream entries, want 1", count)
	}
	// Exactly one duplicate: an unbounded loop would skip the same skill on
	// every extra page.
	dups := 0
	for _, skip := range metaSkills(t, res).Skipped {
		if strings.Contains(skip.Reason, "duplicate") {
			dups++
		}
	}
	if dups != 1 {
		t.Fatalf("repeated cursor produced %d duplicate skips, want 1: %+v", dups, metaSkills(t, res).Skipped)
	}
}

// TestSkillsReadNeedsCapability: a downstream without the extension contributes
// nothing, and a read aimed at it says why.
func TestSkillsReadNeedsCapability(t *testing.T) {
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {noSkillExt: true}})
	cs := skillsClient(t, m.Server())

	_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), skillsExtension) {
		t.Fatalf("missing capability must be named, got %v", err)
	}
}

// TestSkillsReadRequiresExpose: without expose the namespaced URI is refused
// before any downstream call.
func TestSkillsReadRequiresExpose(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: []*config.Server{stdio("west")}}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), "не отдаёт скиллы") {
		t.Fatalf("expose gate missing, got %v", err)
	}
}

// TestSkillsReadRefusesTextAndBlob: a content carrying both text and blob cannot
// be verified and served as one thing, so the read fails closed and the text
// never reaches the client. The blob matches the manifest, so serving the text
// would be unverified bytes.
func TestSkillsReadRefusesTextAndBlob(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
		both: "skill://west/alpha/SKILL.md",
	}})
	cs := skillsClient(t, m.Server())

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil {
		t.Fatalf("both text and blob must fail closed, got %+v", rr)
	}
	if strings.Contains(err.Error(), bothFieldsText) {
		t.Fatalf("text leaked into the error: %v", err)
	}
	if rr != nil {
		for _, c := range rr.Contents {
			if strings.Contains(c.Text, bothFieldsText) || strings.Contains(string(c.Blob), bothFieldsText) {
				t.Fatalf("text leaked into the result: %+v", c)
			}
		}
	}
}

// TestSkillsScrubDownstreamErrors: a downstream error repeats a configured
// server secret; the client-visible _meta, the get error and the log all carry
// the mask, never the secret.
func TestSkillsScrubDownstreamErrors(t *testing.T) {
	const secret = "s3cr3t-value-123"
	cfg := &config.Config{Servers: exposedSkills("west")}
	cfg.Servers[0].Env = map[string]string{"TOKEN": secret}
	m, logs := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west": {listErr: fmt.Errorf("upstream leaked %s", secret)},
	})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	reason := metaSkills(t, res).Errors["west"]
	if strings.Contains(reason, secret) {
		t.Fatalf("secret in _meta.skills.errors: %q", reason)
	}
	if !strings.Contains(reason, "***") {
		t.Fatalf("_meta reason is not masked: %q", reason)
	}
	if strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), "***") {
		t.Fatalf("log not masked: %q", logs.String())
	}

	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/alpha/SKILL.md"}); err == nil {
		t.Fatal("get must surface the upstream failure")
	} else if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "***") {
		t.Fatalf("get error not masked: %v", err)
	}
}

// TestSkillsCaps: one server contributes at most skillMaxServerSkills entries and
// reports the cut once; the other server is untouched.
func TestSkillsCaps(t *testing.T) {
	big, bigFiles := manySkills(t, "skill://west", skillMaxServerSkills+1)
	small, smallFiles := manySkills(t, "skill://east", 2)
	cfg := &config.Config{Servers: exposedSkills("west", "east")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west": {pages: [][]downstream.SkillManifest{big}, files: bigFiles},
		"east": {pages: [][]downstream.SkillManifest{small}, files: smallFiles},
	})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	west, east := 0, 0
	for _, e := range entriesFromSDK(allSkills(t, cs)) {
		switch {
		case strings.HasPrefix(e.URI, "skill://mcprig/west/"):
			west++
		case strings.HasPrefix(e.URI, "skill://mcprig/east/"):
			east++
		}
	}
	if west != skillMaxServerSkills {
		t.Fatalf("west entries = %d, want %d", west, skillMaxServerSkills)
	}
	if east != 2 {
		t.Fatalf("east entries = %d, want 2", east)
	}
	markers := 0
	for _, skip := range metaSkills(t, res).Skipped {
		if skip.Server == "west" && strings.Contains(skip.Reason, "more than 1024") {
			markers++
		}
	}
	if markers != 1 {
		t.Fatalf("cap marker = %d, want 1", markers)
	}
}

// TestSkillsSkipReportCap: the per-server skip report ends at skillMaxSkipReport
// entries and closes with one marker carrying the suppressed count.
func TestSkillsSkipReportCap(t *testing.T) {
	const extra = 36
	bad := make([]downstream.SkillManifest, 0, skillMaxSkipReport+extra)
	for i := 0; i < skillMaxSkipReport+extra; i++ {
		name := fmt.Sprintf("bad-%03d", i)
		bad = append(bad, downstream.SkillManifest{
			URI:         "skill://west/" + name + "/SKILL.md",
			Frontmatter: downstream.SkillFrontmatter{"name": name, "description": "Bad."},
			Resources: []downstream.SkillResourceRef{{
				URI: "skill://west/outside/SKILL.md", Digest: "sha256:" + strings.Repeat("0", 64), Size: 1,
			}},
		})
	}
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west": {pages: [][]downstream.SkillManifest{bad}},
	})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	problems := metaSkills(t, res)
	if len(problems.Skipped) != skillMaxSkipReport+1 {
		t.Fatalf("skipped = %d, want %d", len(problems.Skipped), skillMaxSkipReport+1)
	}
	markers := 0
	for _, skip := range problems.Skipped {
		if strings.Contains(skip.Reason, "36 skipped entries not reported") {
			markers++
		}
	}
	if markers != 1 {
		t.Fatalf("suppressed marker = %d, want 1: %+v", markers, problems.Skipped)
	}
}

// TestSkillsFirstValidNamesake: the list keeps the first valid manifest of a
// name, so get and read must resolve that same manifest, not the invalid first
// namesake.
func TestSkillsFirstValidNamesake(t *testing.T) {
	validMD := skillMarkdown("alpha", "Valid alpha.")
	valid, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: validMD})
	broken, _ := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Broken alpha."),
	})
	broken.Resources = nil // metadata gate: resources count 0

	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west": {pages: [][]downstream.SkillManifest{{broken, valid}}, files: files},
	})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	list := entriesFromSDK(res.Skills)
	entry := skillByURI(list, "skill://mcprig/west/alpha/SKILL.md")
	if entry == nil {
		t.Fatalf("valid namesake lost: %+v", list)
	}
	if entry.Frontmatter.Description() != "Valid alpha." {
		t.Fatalf("listed the wrong namesake: %+v", entry.Frontmatter)
	}

	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/alpha/SKILL.md"})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if got.Skill.Frontmatter.Description() != "Valid alpha." {
		t.Fatalf("get resolved the wrong namesake: %+v", got.Skill.Frontmatter)
	}

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if rr.Contents[0].Text != string(validMD) {
		t.Fatalf("read served the wrong namesake: %q", rr.Contents[0].Text)
	}
}

// manySkills builds n valid manifests under dir plus the bytes they declare.
func manySkills(t *testing.T, dir string, n int) ([]downstream.SkillManifest, map[string][]byte) {
	t.Helper()
	men := make([]downstream.SkillManifest, 0, n)
	files := make(map[string][]byte, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("s-%05d", i)
		man, f := fakeSkill(t, dir+"/"+name, map[string][]byte{
			skillFileName: skillMarkdown(name, "Skill "+name+"."),
		})
		men = append(men, man)
		for k, v := range f {
			files[k] = v
		}
	}
	return men, files
}

// TestSkillsListRequiresExpose: an enabled server without expose:["skills"] and a
// disabled server that declares it both stay out of the list and are refused by
// skills/get, while an exposed server still lists.
func TestSkillsListRequiresExpose(t *testing.T) {
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha."),
	})
	plain, plainFiles := fakeSkill(t, "skill://plain/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Plain alpha."),
	})
	off, offFiles := fakeSkill(t, "skill://off/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Off alpha."),
	})
	offSrv := stdio("off")
	offSrv.Expose = []string{config.ExposeSkills}
	offSrv.Enabled = false
	cfg := &config.Config{Servers: []*config.Server{stdio("plain"), offSrv, exposedSkills("west")[0]}}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{
		"west":  {pages: [][]downstream.SkillManifest{{alpha}}, files: alphaFiles},
		"plain": {pages: [][]downstream.SkillManifest{{plain}}, files: plainFiles},
		"off":   {pages: [][]downstream.SkillManifest{{off}}, files: offFiles},
	})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	for _, e := range entriesFromSDK(res.Skills) {
		if strings.Contains(e.URI, "/plain/") || strings.Contains(e.URI, "/off/") {
			t.Fatalf("server without expose leaked into the list: %q", e.URI)
		}
	}
	if skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md") == nil {
		t.Fatalf("exposed server lost: %+v", res.Skills)
	}
	for uri, want := range map[string]string{
		"skill://mcprig/plain/alpha/SKILL.md": "не отдаёт скиллы",
		"skill://mcprig/off/alpha/SKILL.md":   "выключен",
	} {
		if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("get %s: err = %v, want %q", uri, err, want)
		}
	}
}

// TestSkillsReadGateByPermission: the skill:<name> permission rule stops both the
// pass-through read and skills/get; another skill of the same server still works.
func TestSkillsReadGateByPermission(t *testing.T) {
	alphaMD := skillMarkdown("alpha", "Alpha.")
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: alphaMD})
	betaMD := skillMarkdown("beta", "Beta.")
	beta, betaFiles := fakeSkill(t, "skill://west/beta", map[string][]byte{skillFileName: betaMD})
	files := map[string][]byte{}
	for k, v := range alphaFiles {
		files[k] = v
	}
	for k, v := range betaFiles {
		files[k] = v
	}
	cfg := &config.Config{
		Servers: exposedSkills("west"),
		Permissions: &config.Permissions{Rules: []config.Rule{
			{Pattern: "skill:beta", Action: config.PermissionDeny, Message: "beta закрыта"},
		}},
	}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{alpha, beta}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/beta/SKILL.md",
	})
	if err == nil || !strings.Contains(err.Error(), "beta закрыта") {
		t.Fatalf("read beta must be refused by the permission rule, got %v", err)
	}
	if rr != nil {
		for _, c := range rr.Contents {
			if c.Text != "" || len(c.Blob) > 0 {
				t.Fatalf("bytes served for a denied skill: %+v", c)
			}
		}
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/west/beta/SKILL.md"}); err == nil || !strings.Contains(err.Error(), "beta закрыта") {
		t.Fatalf("get beta must be refused, got %v", err)
	}
	rr, err = cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("alpha must stay readable: %v", err)
	}
	if rr.Contents[0].Text != string(alphaMD) {
		t.Fatalf("alpha bytes differ: %q", rr.Contents[0].Text)
	}
}

// TestSkillsReadUndeclaredAndBlob: a path outside the manifest is refused, and a
// non-UTF-8 file travels as Blob with the verified digest.
func TestSkillsReadUndeclaredAndBlob(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	bin := []byte{0xff, 0x00, 0xfe, 0x01, 0x80}
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
		"pic.bin":     bin,
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/ghost.txt",
	}); err == nil || !strings.Contains(err.Error(), "вне каталога") {
		t.Fatalf("undeclared path must be refused, got %v", err)
	}

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/pic.bin",
	})
	if err != nil {
		t.Fatalf("blob read: %v", err)
	}
	content := rr.Contents[0]
	if content.Text != "" || !bytes.Equal(content.Blob, bin) {
		t.Fatalf("blob content = text %q, blob %x", content.Text, content.Blob)
	}
	want := ""
	for _, r := range man.Resources {
		if strings.HasSuffix(r.URI, "/pic.bin") {
			want = r.Digest
		}
	}
	if got := skillDigest(content.Blob); got != want {
		t.Fatalf("blob digest = %s, manifest %s", got, want)
	}
}

// TestSkillsReadScrubsOwnerError: an owner error repeats a configured server
// secret; the client sees the mask and no content.
func TestSkillsReadScrubsOwnerError(t *testing.T) {
	const secret = "s3cr3t-read-error-42"
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"TOKEN": secret}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
		readErrAt: "skill://west/alpha/SKILL.md",
		readErr:   fmt.Errorf("owner failed with %s", secret),
	}})
	cs := skillsClient(t, m.Server())

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err == nil {
		t.Fatalf("owner error must reach the client, got %+v", rr)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("secret in the client error: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("error is not masked: %v", err)
	}
	if rr != nil && len(rr.Contents) > 0 {
		t.Fatalf("contents returned with an error: %+v", rr.Contents)
	}
}

// TestSkillsSkipURIScrubbed: a skipped manifest URI is masked and clipped before
// it reaches _meta.skills.skipped.
func TestSkillsSkipURIScrubbed(t *testing.T) {
	const secret = "s3cr3t-uri-value"
	longURI := "skill://west/" + secret + "/" + strings.Repeat("x", 300) + "/SKILL.md"
	man := downstream.SkillManifest{
		URI:         longURI,
		Frontmatter: downstream.SkillFrontmatter{"name": "alpha", "description": "Alpha."},
	}
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"TOKEN": secret}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	m, _ := skillsTestManager(t, cfg, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}},
	}})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 1 {
		t.Fatalf("skipped = %+v, want one", problems.Skipped)
	}
	got := problems.Skipped[0].URI
	if strings.Contains(got, secret) {
		t.Fatalf("secret in skipped uri: %q", got)
	}
	if !strings.Contains(got, "***") {
		t.Fatalf("skipped uri not masked: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > skillMaxURILen+1 {
		t.Fatalf("skipped uri runes = %d, want <= %d", n, skillMaxURILen+1)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("skipped uri not clipped: %q", got)
	}
}

// diskServer получает скиллы из каталога на диске: сессии у него нет, и любой
// dial в тесте — ошибка.
func diskServer(name, dir string) *config.Server {
	srv := stdio(name)
	srv.SkillsDir = dir
	return srv
}

// diskManager считает dial: сервер с skillsDir не должен подниматься ни для
// списка, ни для чтения.
func diskManager(t *testing.T, servers ...*config.Server) (*Manager, *int32, *bytes.Buffer) {
	t.Helper()
	var dials int32
	var logs bytes.Buffer
	m := New(&config.Config{Servers: servers}, "test", nil)
	m.logger = slog.New(slog.NewTextHandler(&logs, nil))
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return nil, fmt.Errorf("сервер с skillsDir не должен подниматься: %s", srv.Name)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, &dials, &logs
}

// Родитель скиллов: прямые подкаталоги с SKILL.md, URI в namespace сервера,
// чтение — с диска без диала.
func TestSkillsDirListAndRead(t *testing.T) {
	dir := t.TempDir()
	alpha := skillMarkdownString("alpha", "Alpha from disk.")
	writeSkill(t, dir, "alpha", alpha, map[string][]byte{"notes.txt": []byte("notes\n")})
	writeSkill(t, dir, "beta", skillMarkdownString("beta", "Beta from disk."), nil)
	m, dials, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	uris := make(map[string]bool)
	for _, e := range entriesFromSDK(res.Skills) {
		uris[e.URI] = true
		for _, r := range e.Resources {
			uris[r.URI] = true
		}
	}
	for _, want := range []string{
		"skill://mcprig/tool/alpha/SKILL.md",
		"skill://mcprig/tool/alpha/notes.txt",
		"skill://mcprig/tool/beta/SKILL.md",
	} {
		if !uris[want] {
			t.Errorf("missing %q in %v", want, uris)
		}
	}
	if problems := metaSkills(t, res); !problems.empty() {
		t.Fatalf("unexpected problems: %+v", problems)
	}
	if body := readText(t, cs, "skill://mcprig/tool/alpha/SKILL.md"); body != alpha {
		t.Fatalf("SKILL.md = %q, want %q", body, alpha)
	}
	if body := readText(t, cs, "skill://mcprig/tool/alpha/notes.txt"); body != "notes\n" {
		t.Fatalf("notes = %q", body)
	}
	if n := atomic.LoadInt32(dials); n != 0 {
		t.Fatalf("skillsDir поднял сессию: %d dial(s)", n)
	}
}

// Один скилл: SKILL.md прямо в каталоге, имя берётся из frontmatter, а не из
// имени каталога.
func TestSkillsDirSingleSkill(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "assets", "skill")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := skillMarkdownString("designer-skill", "Single layout.")
	if err := os.WriteFile(filepath.Join(dir, skillFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	uri := "skill://mcprig/tool/designer-skill/SKILL.md"
	if !hasSkill(t, cs, uri) {
		t.Fatalf("%s не в списке", uri)
	}
	if got := readText(t, cs, uri); got != body {
		t.Fatalf("SKILL.md = %q, want %q", got, body)
	}
}

// Битый SKILL.md не скрывает соседей: он в skipped с причиной и в логе.
func TestSkillsDirBrokenNeighbor(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Good alpha."), nil)
	// Без description: validateSkillMeta требует 1..1024 символа. Невалидный
	// YAML (description: one: two) покрыт TestSkillFrontmatterErrors: один
	// fixture не может быть сразу двух видов, а отказ здесь — по метаданным.
	writeSkill(t, dir, "broken", "---\nname: broken\n---\n", nil)
	// Второй битый сосед — невалидный YAML (unquoted colon в значении):
	// парсер обязан пропустить его отдельно, не утащив валидных.
	writeSkill(t, dir, "badyaml", "---\nname: badyaml\ndescription: one: two\n---\n# badyaml\n", nil)
	m, _, logs := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	if !hasSkill(t, cs, "skill://mcprig/tool/alpha/SKILL.md") {
		t.Fatalf("сосед пропал: %+v", res.Skills)
	}
	if hasSkill(t, cs, "skill://mcprig/tool/broken/SKILL.md") ||
		hasSkill(t, cs, "skill://mcprig/tool/badyaml/SKILL.md") {
		t.Fatal("битый скилл попал в список")
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 2 {
		t.Fatalf("skipped = %+v, want two for tool", problems.Skipped)
	}
	// URI у битого скилла ещё не построен, поэтому причина называет имя.
	skipped := map[string]bool{}
	for _, s := range problems.Skipped {
		if s.Server != "tool" || s.Reason == "" {
			t.Fatalf("skipped = %+v, want tool with reason", problems.Skipped)
		}
		for _, name := range []string{"broken", "badyaml"} {
			if strings.Contains(s.Reason, "\""+name+"\"") {
				skipped[name] = true
			}
		}
	}
	for _, name := range []string{"broken", "badyaml"} {
		if !skipped[name] {
			t.Fatalf("%s не в skipped: %+v", name, problems.Skipped)
		}
	}
	if !strings.Contains(logs.String(), "не отдан") {
		t.Fatalf("отказ не залогирован: %q", logs.String())
	}
}

// Каталог отсутствует — ошибка сервера, а не «нет скиллов»; соседний сервер
// свои скиллы отдаёт.
func TestSkillsDirMissingIsError(t *testing.T) {
	ok := t.TempDir()
	writeSkill(t, ok, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m, _, _ := diskManager(t, diskServer("gone", filepath.Join(t.TempDir(), "absent")), diskServer("ok", ok))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	problems := metaSkills(t, res)
	if problems.Errors["gone"] == "" {
		t.Fatalf("исчезнувший каталог не назван: %+v", problems)
	}
	if !hasSkill(t, cs, "skill://mcprig/ok/alpha/SKILL.md") {
		t.Fatalf("соседний сервер потерян: %+v", res.Skills)
	}
	if _, ok := problems.Errors["ok"]; ok {
		t.Fatalf("здоровый сервер помечен: %+v", problems.Errors)
	}
}

// Пустой каталог — просто нет скиллов, без ошибки.
func TestSkillsDirEmpty(t *testing.T) {
	m, _, _ := diskManager(t, diskServer("tool", t.TempDir()))
	res := listResult(t, skillsClient(t, m.Server()))
	if problems := metaSkills(t, res); !problems.empty() {
		t.Fatalf("пустой каталог дал проблему: %+v", problems)
	}
	for _, e := range entriesFromSDK(res.Skills) {
		if strings.Contains(e.URI, "/tool/") {
			t.Fatalf("пустой каталог дал скилл %q", e.URI)
		}
	}
}

// Оба источника заданы, приоритет пуст или "extension": каталог не читается
// вовсе — даже отсутствующий не даёт ошибки, — а сервер отдаёт скиллы
// расширения и ровно одну серверную запись skipped о проигравшем источнике.
func TestSkillsPriorityExtensionIgnoresDir(t *testing.T) {
	for _, priority := range []string{"", config.SkillsPriorityExtension} {
		t.Run("priority="+priority, func(t *testing.T) {
			man, files := fakeSkill(t, "skill://owner/alpha", map[string][]byte{
				skillFileName: []byte(skillMarkdownString("alpha", "Alpha from extension.")),
			})
			srv := stdio("both")
			// Проигравший каталог отсутствует: обращение к нему дало бы ошибку.
			srv.SkillsDir = filepath.Join(t.TempDir(), "absent")
			srv.Expose = []string{config.ExposeSkills}
			srv.SkillsPriority = priority
			m, _ := skillsTestManager(t, &config.Config{Servers: []*config.Server{srv}},
				map[string]*skillUpstream{"both": {pages: [][]downstream.SkillManifest{{man}}, files: files}})
			cs := skillsClient(t, m.Server())

			res := listResult(t, cs)
			problems := metaSkills(t, res)
			if len(problems.Errors) != 0 {
				t.Fatalf("проигравший каталог дал ошибку: %+v", problems.Errors)
			}
			if len(problems.Skipped) != 1 || problems.Skipped[0].Server != "both" ||
				problems.Skipped[0].Reason != skillsPriorityIgnored {
				t.Fatalf("skipped = %+v, want one priority record", problems.Skipped)
			}
			uri := "skill://mcprig/both/alpha/SKILL.md"
			if !hasSkill(t, cs, uri) {
				t.Fatalf("%s не в списке: %+v", uri, res.Skills)
			}
			for _, e := range entriesFromSDK(res.Skills) {
				if e.URI == uri && e.Frontmatter.Description() != "Alpha from extension." {
					t.Fatalf("описание = %q, want extension", e.Frontmatter.Description())
				}
			}
			if got := readText(t, cs, uri); got != skillMarkdownString("alpha", "Alpha from extension.") {
				t.Fatalf("SKILL.md = %q, want extension bytes", got)
			}
		})
	}
}

// Оба источника заданы, приоритет "dir": расширение не поднимается вовсе
// (dials == 0), каталог отдаётся, в skipped — одна серверная запись.
func TestSkillsPriorityDirIgnoresExtension(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha from disk."), nil)
	srv := diskServer("both", dir)
	srv.Expose = []string{config.ExposeSkills}
	srv.SkillsPriority = config.SkillsPriorityDir
	m, dials, _ := diskManager(t, srv)
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	problems := metaSkills(t, res)
	if len(problems.Errors) != 0 {
		t.Fatalf("каталог дал ошибку: %+v", problems.Errors)
	}
	if len(problems.Skipped) != 1 || problems.Skipped[0].Server != "both" ||
		problems.Skipped[0].Reason != skillsPriorityIgnored {
		t.Fatalf("skipped = %+v, want one priority record", problems.Skipped)
	}
	uri := "skill://mcprig/both/alpha/SKILL.md"
	if !hasSkill(t, cs, uri) {
		t.Fatalf("%s не в списке: %+v", uri, res.Skills)
	}
	for _, e := range entriesFromSDK(res.Skills) {
		if e.URI == uri && e.Frontmatter.Description() != "Alpha from disk." {
			t.Fatalf("описание = %q, want dir", e.Frontmatter.Description())
		}
	}
	if n := atomic.LoadInt32(dials); n != 0 {
		t.Fatalf("приоритет dir поднял расширение: %d dial(s)", n)
	}
	// Источник опознаётся манифестом: каталог отдаёт синтетический file://,
	// расширение — URI владельца, поэтому и SkillHash у них разный.
	snap, ok := cachedDirSkills("both", dir)
	if !ok || len(snap.loads) != 1 || !strings.HasPrefix(snap.loads[0].man.URI, "file://") {
		t.Fatalf("манифест каталога = %+v (ok=%v)", snap.loads, ok)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if n := atomic.LoadInt32(dials); n != 0 {
		t.Fatalf("skills/get при приоритете dir поднял расширение: %d dial(s)", n)
	}
}

// Выключенный сервер с skillsDir каталог не сканирует: скиллов нет, ошибки для
// него нет, соседи живы, а get отказывает обычным «выключен», без диала.
func TestSkillsDirDisabledNoScan(t *testing.T) {
	ok := t.TempDir()
	writeSkill(t, ok, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	off := diskServer("off", filepath.Join(t.TempDir(), "absent"))
	off.Enabled = false
	m, dials, _ := diskManager(t, off, diskServer("ok", ok))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	if problems := metaSkills(t, res); !problems.empty() {
		t.Fatalf("выключенный сервер с skillsDir дал проблему: %+v", problems)
	}
	if !hasSkill(t, cs, "skill://mcprig/ok/alpha/SKILL.md") {
		t.Fatalf("соседний сервер потерян: %+v", res.Skills)
	}
	if hasSkill(t, cs, "skill://mcprig/off/alpha/SKILL.md") {
		t.Fatal("каталог выключенного сервера отдан")
	}
	uri := "skill://mcprig/off/alpha/SKILL.md"
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err == nil ||
		!strings.Contains(err.Error(), "выключен") {
		t.Fatalf("get выключенного = %v", err)
	}
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil {
		t.Fatalf("read выключенного вернул %+v", rr)
	}
	if n := atomic.LoadInt32(dials); n != 0 {
		t.Fatalf("выключенный сервер подняли: %d dial(s)", n)
	}
}

// Граница доверия — digest/size, а не отпечаток: если в сырой кеш попал
// устаревший манифест с уже новым отпечатком (гонка), чтение обязано отказать,
// а не отдать байты, манифесту не соответствующие.
func TestSkillsDirStaleManifestRefused(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	listResult(t, cs) // манифест v1 в кеше
	snap, ok := cachedDirSkills("tool", dir)
	if !ok || len(snap.loads) != 1 {
		t.Fatalf("кеш = %+v (ok=%v)", snap.loads, ok)
	}
	stale := snap.loads[0]
	if err := os.WriteFile(filepath.Join(stale.dir, skillFileName), []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	// Отпечаток снимаем уже с v2: refreshDirSkill манифест не перечитает.
	fp, err := dirFingerprint(stale.dir)
	if err != nil {
		t.Fatal(err)
	}
	stale.fp = fp
	storeDirSkills("tool", dir, dirSkillsSnapshot{loads: []dirSkillLoad{stale}})
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil ||
		!strings.Contains(err.Error(), "digest/size") {
		t.Fatalf("устаревший манифест не отбит: %+v, %v", rr, err)
	}
}

// Правка файла с тем же размером и возвращённым mtime различается по ctime:
// следующий список и чтение видят новые байты, а не снимок прошлого списка.
// Реальный ctime выставить нельзя, поэтому шов отпечатка подменяет только его.
// v2 отличается лишь секундами при том же Nsec — правка, которую формула по
// одной наносекундной компоненте считала бы неизменной.
func TestSkillsDirFingerprintSeesSameSizeEdit(t *testing.T) {
	if !skillTestCtimeAvailable {
		t.Skip("platform.FileIdentity вне linux/darwin/windows возвращает нули")
	}
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	if len(v1) != len(v2) {
		t.Fatalf("длины разные: %d vs %d", len(v1), len(v2))
	}
	writeSkill(t, dir, "alpha", v1, nil)
	path := filepath.Join(dir, "alpha", skillFileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctim := int64(100)*int64(time.Second) + 42
	realIdentity := skillFingerprintIdentity
	skillFingerprintIdentity = func(root *os.Root, p string, info os.FileInfo) (platform.FileID, error) {
		id, err := realIdentity(root, p, info)
		if err != nil || p != skillFileName {
			return id, err
		}
		id.CtimeNS = ctim
		return id, nil
	}
	t.Cleanup(func() { skillFingerprintIdentity = realIdentity })

	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	listResult(t, cs) // манифест v1 в кеше, отпечаток по C1
	if err := os.WriteFile(path, []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	ctim = int64(101)*int64(time.Second) + 42 // те же Nano, другие секунды
	res := listResult(t, cs)
	desc := ""
	for _, e := range entriesFromSDK(res.Skills) {
		if e.URI == uri {
			desc = e.Frontmatter.Description()
		}
	}
	if desc != "Alpha v2." {
		t.Fatalf("список видит %q, want v2", desc)
	}
	if got := readText(t, cs, uri); got != v2 {
		t.Fatalf("SKILL.md = %q, want v2", got)
	}
}

// resetDirSkillsCache чистит сырой кеш целиком: reloadSkills вызывает его при
// смене конфига, чтобы старый снимок не пережил переезд сервера.
func TestResetDirSkillsCache(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m, _, _ := diskManager(t, diskServer("tool", dir))
	if list := m.skillsFromDir(context.Background(), m.allEntries()[0].server(), m.allEntries()[0].secretList()); len(list.entries) != 1 {
		t.Fatalf("каталог не загрузился: %+v", list)
	}
	if _, ok := cachedDirSkills("tool", dir); !ok {
		t.Fatal("кеш не заполнен")
	}
	resetDirSkillsCache()
	if _, ok := cachedDirSkills("tool", dir); ok {
		t.Fatal("кеш пережил сброс")
	}
}

// Смена конфига идёт через Reload → reloadSkills, и сырой кеш каталога
// сервера не переживает перезагрузку: после неё каталог читается с диска.
func TestSkillsDirReloadClearsCache(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m, _, _ := diskManager(t, diskServer("tool", dir))
	if list := m.skillsFromDir(context.Background(), m.allEntries()[0].server(), m.allEntries()[0].secretList()); len(list.entries) != 1 {
		t.Fatalf("каталог не загрузился: %+v", list)
	}
	if _, ok := cachedDirSkills("tool", dir); !ok {
		t.Fatal("кеш не заполнен")
	}
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %+v", res)
	}
	if _, ok := cachedDirSkills("tool", dir); ok {
		t.Fatal("кеш пережил Reload")
	}
}

// Выход из каталога скилла через ../ — отказ, файл не читается.
func TestSkillsDirTraversalRefused(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("top secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	for _, uri := range []string{
		"skill://mcprig/tool/alpha/../secret.txt",
		"skill://mcprig/tool/alpha/../../secret.txt",
	} {
		if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Fatalf("%s прочитан: %+v", uri, rr)
		}
	}
}

// skills/get для сервера с skillsDir отдаёт тот же манифест, что и список, без
// сессии; гейт skill:<name> действует и здесь.
func TestSkillsDirGet(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha from disk."),
		map[string][]byte{"notes.txt": []byte("notes\n")})
	srv := diskServer("tool", dir)
	m, dials, _ := diskManager(t, srv)
	cs := skillsClient(t, m.Server())

	uri := "skill://mcprig/tool/alpha/SKILL.md"
	res, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if res.Skill == nil || res.Skill.Frontmatter.Name() != "alpha" {
		t.Fatalf("skill = %+v", res.Skill)
	}
	entry := entryFromSDK(res.Skill)
	wantResource := "skill://mcprig/tool/alpha/notes.txt"
	found := false
	for _, r := range entry.Resources {
		if r.URI == wantResource {
			found = true
		}
	}
	if !found {
		t.Fatalf("resources = %+v, want %s", entry.Resources, wantResource)
	}
	if n := atomic.LoadInt32(dials); n != 0 {
		t.Fatalf("skills/get поднял сессию: %d dial(s)", n)
	}

	// Профиль/правило skill:<name> режет и get.
	srv.Permissions = &config.Permissions{Rules: []config.Rule{
		{Pattern: "skill:alpha", Action: config.PermissionDeny, Message: "alpha закрыт"},
	}}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri}); err == nil ||
		!strings.Contains(err.Error(), "alpha закрыт") {
		t.Fatalf("get при запрете = %v", err)
	}
}

// Кеш сырой: допуск считается на каждый запрос, поэтому deny одного клиента не
// отравляет ответ другому, а allow не протекает в ответ deny.
func TestDirSkillsCachePerClient(t *testing.T) {
	allowDir := t.TempDir()
	writeSkill(t, allowDir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	revDir := t.TempDir()
	writeSkill(t, revDir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	cfg := &config.Config{
		Servers:   []*config.Server{diskServer("tool", allowDir), diskServer("rev", revDir)},
		Profiles:  map[string]*config.Profile{"reader": {Deny: []string{"skill:alpha"}}},
		Transport: &config.HTTPTransport{KeyProfiles: map[string]string{readerFP: "reader"}},
	}
	m := New(cfg, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	tool, rev := cfg.Servers[0], cfg.Servers[1]

	// deny → allow: второй клиент обязан увидеть скилл.
	if list := m.skillsFromDir(keyCtx(), tool, tool.Secrets()); len(list.entries) != 0 {
		t.Fatalf("профиль deny получил скилл: %+v", list.entries)
	}
	snap, ok := cachedDirSkills("tool", allowDir)
	if !ok || len(snap.loads) != 1 || snap.loads[0].man.Frontmatter.Name() != "alpha" {
		t.Fatalf("сырой кеш после deny = %+v (ok=%v)", snap, ok)
	}
	if snap.loads[0].err != nil {
		t.Fatalf("сырой кеш хранит ошибку допуска: %v", snap.loads[0].err)
	}
	if list := m.skillsFromDir(context.Background(), tool, tool.Secrets()); len(list.entries) != 1 ||
		list.entries[0].Frontmatter.Name() != "alpha" {
		t.Fatalf("после deny скилл пропал у allow-клиента: %+v", list)
	}

	// allow → deny: кеш не должен удержать допуск первого клиента.
	if list := m.skillsFromDir(context.Background(), rev, rev.Secrets()); len(list.entries) != 1 {
		t.Fatalf("allow-клиент не увидел скилл: %+v", list.entries)
	}
	if list := m.skillsFromDir(keyCtx(), rev, rev.Secrets()); len(list.entries) != 0 {
		t.Fatalf("профиль deny получил скилл из кеша allow-клиента: %+v", list.entries)
	}
}

// Каталог скилла — граница: симлинк наружу не попадает в список и не читается
// даже манифестом, который его объявил; симлинк внутрь работает.
func TestSkillsDirSymlinkConfinement(t *testing.T) {
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"real.txt": []byte("inside")})
	skillDir := filepath.Join(dir, "alpha")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	outsideData := []byte("outside secret")
	if err := os.WriteFile(outside, outsideData, 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, outside, filepath.Join(skillDir, "escape.txt"))
	symlinkOrSkip(t, "real.txt", filepath.Join(skillDir, "link.txt"))
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	insideURI := "skill://mcprig/tool/alpha/link.txt"
	escapeURI := "skill://mcprig/tool/alpha/escape.txt"
	res := listResult(t, cs)
	uris := make(map[string]bool)
	for _, e := range entriesFromSDK(res.Skills) {
		uris[e.URI] = true
		for _, r := range e.Resources {
			uris[r.URI] = true
		}
	}
	if !uris[insideURI] {
		t.Fatalf("%s не в списке: %v", insideURI, uris)
	}
	if uris[escapeURI] {
		t.Fatalf("%s попал в список", escapeURI)
	}
	if got := readText(t, cs, insideURI); got != "inside" {
		t.Fatalf("симлинк внутрь прочитан как %q", got)
	}

	// Манифест, объявивший внешний симлинк: os.Root на каталоге скилла не
	// выпускает чтение наружу.
	man := downstream.SkillManifest{
		URI:         "file://alpha/SKILL.md",
		Frontmatter: downstream.SkillFrontmatter{"name": "alpha", "description": "Alpha."},
		Resources: []downstream.SkillResourceRef{
			{URI: "file://alpha/SKILL.md", Digest: skillDigest([]byte(md)), Size: len(md)},
			{URI: "file://alpha/escape.txt", Digest: skillDigest(outsideData), Size: len(outsideData)},
		},
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	storeDirSkills("tool", dir, dirSkillsSnapshot{loads: []dirSkillLoad{{
		man: man, dir: filepath.Join(resolved, "alpha"),
	}}})
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: escapeURI}); err == nil {
		t.Fatalf("внешний симлинк прочитан: %+v", rr)
	}
}

// Порог 1024 навыков применяется во время обхода: до 1025-го каталога дело не
// доходит, поэтому огромный файл за порогом не читается и не даёт отказа.
func TestSkillsDirCapDuringWalk(t *testing.T) {
	dir := t.TempDir()
	total := skillMaxServerSkills + 6
	for i := 0; i < total; i++ {
		name := fmt.Sprintf("sk%04d", i)
		writeSkill(t, dir, name, skillMarkdownString(name, "Cap test."), nil)
	}
	// Первый каталог после порога (1-based 1026): если обход его прочитает,
	// размерный лимит даст отдельный skipped с причиной.
	big := filepath.Join(dir, fmt.Sprintf("sk%04d", skillMaxServerSkills+1), "huge.bin")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(skillMaxTotalSize) + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())
	res := listResult(t, cs)
	count := 0
	for _, entry := range entriesFromSDK(allSkills(t, cs)) {
		if strings.HasPrefix(entry.URI, "skill://mcprig/tool/") {
			count++
		}
	}
	if count != skillMaxServerSkills {
		t.Fatalf("скиллов %d, want %d", count, skillMaxServerSkills)
	}
	if hasSkill(t, cs, "skill://mcprig/tool/sk1025/SKILL.md") {
		t.Fatal("скилл за порогом попал в список")
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 1 {
		t.Fatalf("skipped = %+v, want one cap marker", problems.Skipped)
	}
	want := fmt.Sprintf("more than %d skills: rest dropped", skillMaxServerSkills)
	if problems.Skipped[0].Reason != want {
		t.Fatalf("причина = %q, want %q", problems.Skipped[0].Reason, want)
	}
}

// Размерный лимит скилла отбивает только его: сосед остаётся в списке.
func TestSkillsDirPerSkillLimit(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	writeSkill(t, dir, "big", skillMarkdownString("big", "Big."), nil)
	f, err := os.Create(filepath.Join(dir, "big", "huge.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(skillMaxTotalSize) + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	if !hasSkill(t, cs, "skill://mcprig/tool/alpha/SKILL.md") {
		t.Fatalf("сосед пропал: %+v", res.Skills)
	}
	if hasSkill(t, cs, "skill://mcprig/tool/big/SKILL.md") {
		t.Fatal("скилл сверх лимита попал в список")
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 1 || problems.Skipped[0].Server != "tool" ||
		!strings.Contains(problems.Skipped[0].Reason, "resources total") {
		t.Fatalf("skipped = %+v, want one size refusal for tool", problems.Skipped)
	}
}

// Секреты на dir-пути: явный секрет в описании — скилл не отдаётся, в тексте и
// бинаре — чтение отказывает, чистый бинарь отдаётся байт в байт. Безобидные
// значения во frontmatter не маскируются (отдаются дословно — контрактное
// решение). Ни секрет, ни причина отказа не должны утечь в ошибку/лог.
func TestSkillsDirSecrets(t *testing.T) {
	const token = "tok-real-secret-987"
	const accept = "application/json"
	const env = "production"
	dir := t.TempDir()
	writeSkill(t, dir, "benign",
		skillMarkdownString("benign", "Calls with Accept: "+accept+" under NODE_ENV="+env+"."), nil)
	writeSkill(t, dir, "secretdesc", skillMarkdownString("secretdesc", "Leaks "+token+"."), nil)
	secretMD := skillMarkdownString("secrettext", "Clean description.") + "body " + token + "\n"
	cleanBlob := []byte("\xff\x00clean binary payload\x00\xff")
	writeSkill(t, dir, "secrettext", secretMD, map[string][]byte{
		"leak.bin": []byte("\xff\x00raw " + token + "\x00\xff"),
		"blob.bin": cleanBlob,
	})
	srv := diskServer("tool", dir)
	srv.Headers = map[string]string{"Accept": accept}
	srv.Env = map[string]string{"NODE_ENV": env, "TOKEN": token}
	m, _, logs := diskManager(t, srv)
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	entries := entriesFromSDK(res.Skills)
	var benign *skillEntry
	for i := range entries {
		if entries[i].URI == "skill://mcprig/tool/benign/SKILL.md" {
			benign = &entries[i]
		}
	}
	if benign == nil {
		t.Fatalf("безобидное значение стоило скилла: %+v", metaSkills(t, res))
	}
	// Контракт: frontmatter отдаётся дословно — безобидные значения не
	// маскируются (маска сломала бы сверку с SKILL.md) и не стоят скилла.
	if desc := benign.Frontmatter.Description(); !strings.Contains(desc, accept) ||
		!strings.Contains(desc, env) || strings.Contains(desc, "***") {
		t.Fatalf("frontmatter не дословный: %q", desc)
	}
	if hasSkill(t, cs, "skill://mcprig/tool/secretdesc/SKILL.md") {
		t.Fatal("скилл с явным секретом в описании попал в список")
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 1 || problems.Skipped[0].Server != "tool" {
		t.Fatalf("skipped = %+v, want one for secretdesc", problems.Skipped)
	}
	if reason := problems.Skipped[0].Reason; !strings.Contains(reason, "секрет") || strings.Contains(reason, token) {
		t.Fatalf("причина отказа = %q", reason)
	}

	// Текст с явным секретом: чтение отказывает, токена нет ни в ошибке, ни в логе.
	for _, uri := range []string{
		"skill://mcprig/tool/secrettext/SKILL.md",
		"skill://mcprig/tool/secrettext/leak.bin",
	} {
		_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err == nil || !strings.Contains(err.Error(), "секрет") {
			t.Fatalf("%s: ожидался отказ по секрету, got %v", uri, err)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("%s: секрет утёк в ошибку: %v", uri, err)
		}
	}

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/tool/secrettext/blob.bin",
	})
	if err != nil {
		t.Fatalf("чистый бинарь: %v", err)
	}
	if len(rr.Contents) != 1 || !bytes.Equal(rr.Contents[0].Blob, cleanBlob) {
		t.Fatalf("чистый бинарь отдан не байт в байт: %+v", rr.Contents)
	}
	if strings.Contains(logs.String(), token) {
		t.Fatalf("секрет утёк в лог: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "секрет") {
		t.Fatalf("отказ по секрету не залогирован: %q", logs.String())
	}
}

// Симлинк-каталог верхнего уровня — не скилл: цель вне skillsDir не попадает
// в список и не читается, соседний настоящий скилл отдаётся.
func TestSkillsDirSymlinkDirOutside(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside", "evil")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, skillFileName),
		[]byte(skillMarkdownString("evil", "Outside skill.")), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	symlinkOrSkip(t, outside, filepath.Join(dir, "evil"))
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	listResult(t, cs)
	if hasSkill(t, cs, "skill://mcprig/tool/evil/SKILL.md") {
		t.Fatal("скилл из симлинк-каталога попал в список")
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/tool/evil/SKILL.md",
	}); err == nil {
		t.Fatal("скилл из симлинк-каталога прочитан")
	}
	if got := readText(t, cs, "skill://mcprig/tool/alpha/SKILL.md"); got != skillMarkdownString("alpha", "Alpha.") {
		t.Fatalf("соседний скилл не отдан: %q", got)
	}
}

// Лимит 512 ресурсов нового readSkillRoot: ровно 512 — скилл и все ресурсы в
// списке, 513-й — отказ только этому скиллу, сосед цел.
func TestSkillsDirResourceLimit(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	files := make(map[string][]byte, skillMaxResources-1)
	for i := 0; i < skillMaxResources-1; i++ {
		files[fmt.Sprintf("f%03d.txt", i)] = []byte("x")
	}
	writeSkill(t, dir, "full", skillMarkdownString("full", "Full."), files)
	more := make(map[string][]byte, skillMaxResources)
	for i := 0; i < skillMaxResources; i++ {
		more[fmt.Sprintf("f%03d.txt", i)] = []byte("x")
	}
	writeSkill(t, dir, "toomany", skillMarkdownString("toomany", "Too many."), more)
	m, _, _ := diskManager(t, diskServer("tool", dir))
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	var full *skillEntry
	for i, entry := range entriesFromSDK(res.Skills) {
		if entry.URI == "skill://mcprig/tool/full/SKILL.md" {
			full = &entriesFromSDK(res.Skills)[i]
		}
	}
	if full == nil {
		t.Fatalf("скилл с 512 ресурсами пропал: %+v", metaSkills(t, res))
	}
	if len(full.Resources) != skillMaxResources {
		t.Fatalf("ресурсов %d, want %d", len(full.Resources), skillMaxResources)
	}
	if got := readText(t, cs, "skill://mcprig/tool/full/f510.txt"); got != "x" {
		t.Fatalf("последний ресурс не отдан: %q", got)
	}
	if hasSkill(t, cs, "skill://mcprig/tool/toomany/SKILL.md") {
		t.Fatal("скилл с 513 ресурсами попал в список")
	}
	problems := metaSkills(t, res)
	if len(problems.Skipped) != 1 || problems.Skipped[0].Server != "tool" ||
		!strings.Contains(problems.Skipped[0].Reason, fmt.Sprintf("resources count 513 is outside 1..%d", skillMaxResources)) {
		t.Fatalf("skipped = %+v, want one resource-count refusal", problems.Skipped)
	}
	if got := readText(t, cs, "skill://mcprig/tool/alpha/SKILL.md"); got != skillMarkdownString("alpha", "Alpha.") {
		t.Fatalf("соседний скилл не отдан: %q", got)
	}
}

// Симлинк skillsDir, перенацеленный после Load в skills-downstream набора,
// отбивается на чтении: копии набора не становятся доверенными скиллами.
func TestSkillsDirForbiddenRetargetAfterLoad(t *testing.T) {
	base := t.TempDir()
	setDir := filepath.Join(base, "set")
	benign := filepath.Join(base, "benign")
	down := filepath.Join(setDir, "skills-downstream")
	for _, d := range []string{benign, down} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(t, benign, "real", skillMarkdownString("real", "Real."), nil)
	writeSkill(t, down, "copy", skillMarkdownString("copy", "Approved copy."), nil)
	link := filepath.Join(base, "link")
	symlinkOrSkip(t, benign, link)

	// SetDir — как его выставляет config.Load; Load видел безобидную цель.
	srv := diskServer("tool", link)
	srv.SetDir = setDir
	m, _, _ := diskManager(t, srv)
	cs := skillsClient(t, m.Server())
	if !hasSkill(t, cs, "skill://mcprig/tool/real/SKILL.md") {
		t.Fatal("скилл не отдан до перенацеливания симлинка")
	}

	// Симлинк перенацелен в запрещённое дерево: список и чтение отказывают.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, down, link)
	res := listResult(t, cs)
	if hasSkill(t, cs, "skill://mcprig/tool/copy/SKILL.md") {
		t.Fatal("копия набора попала в список после перенацеливания")
	}
	// Читаем имя, которое было в снимке: отказ обязан быть по запрету, а не
	// «не найден», иначе тёплый кеш просто прячет подмену.
	_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/tool/real/SKILL.md",
	})
	if err == nil {
		t.Fatal("скилл прочитан после перенацеливания симлинка в запрещённое дерево")
	}
	if msg := err.Error(); !strings.Contains(msg, "копии") && !strings.Contains(msg, "запрещ") {
		t.Fatalf("отказ без причины запрета: %v", err)
	}
	problems := metaSkills(t, res)
	if !strings.Contains(problems.Errors["tool"], "копии") {
		t.Fatalf("причина отказа = %q, want запрет копий", problems.Errors["tool"])
	}
}

// Тёплый кеш не спасает подмену: реальный каталог скилла заменён симлинком в
// skills-downstream набора, и get/read обязаны отказывать с причиной запрета,
// а не перечитывать одобренную копию как живой скилл.
func TestSkillsDirWarmCacheRetarget(t *testing.T) {
	base := t.TempDir()
	setDir := filepath.Join(base, "set")
	dir := filepath.Join(base, "skills")
	live := skillMarkdownString("alpha", "Live alpha.")
	writeSkill(t, dir, "alpha", live, nil)
	writeSkill(t, filepath.Join(setDir, "skills-downstream", "tool"), "alpha",
		skillMarkdownString("alpha", "Approved copy."), nil)

	srv := diskServer("tool", dir)
	srv.SetDir = setDir
	m, _, _ := diskManager(t, srv)
	cs := skillsClient(t, m.Server())
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	if got := readText(t, cs, uri); got != live {
		t.Fatalf("SKILL.md до подмены = %q", got)
	}

	// Реальный каталог заменён симлинком на одобренную копию.
	skillDir := filepath.Join(dir, "alpha")
	if err := os.RemoveAll(skillDir); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Join(setDir, "skills-downstream", "tool", "alpha"), skillDir)

	// SDK кеширует успешные resources/read по URI в рамках сессии: подмену
	// проверяем новым клиентом, иначе чтение не дойдёт до сервера.
	fresh := skillsClient(t, m.Server())
	if _, err := skills.Get(context.Background(), fresh, &skills.GetSkillParams{URI: uri}); err == nil {
		t.Fatal("skills/get отдал скилл после подмены")
	} else if msg := err.Error(); !strings.Contains(msg, "копии") && !strings.Contains(msg, "запрещ") {
		t.Fatalf("skills/get: отказ без причины запрета: %v", err)
	}
	for i := 0; i < 2; i++ {
		_, err := fresh.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err == nil {
			t.Fatalf("чтение %d отдало копию после подмены", i+1)
		}
		if msg := err.Error(); !strings.Contains(msg, "копии") && !strings.Contains(msg, "запрещ") {
			t.Fatalf("чтение %d: отказ без причины запрета: %v", i+1, err)
		}
	}
	if hasSkill(t, fresh, uri) {
		t.Fatal("скилл из запрещённого дерева попал в список после подмены")
	}
}

// readSkillFile ограничивает чтение остатком бюджета: файл, выросший после
// lstat, отбивается по fstat/прочитанным байтам, а не по устаревшему размеру.
func TestReadSkillFileLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.bin"), bytes.Repeat([]byte("x"), 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	if data, err := readSkillFile(root, "f.bin", int64(skillMaxTotalSize)-2048); err != nil || len(data) != 2048 {
		t.Fatalf("файл в остатке бюджета: %d байт, %v", len(data), err)
	}
	if _, err := readSkillFile(root, "f.bin", int64(skillMaxTotalSize)-1024); err == nil ||
		!strings.Contains(err.Error(), "resources total") {
		t.Fatalf("файл сверх остатка бюджета принят: %v", err)
	}
}
