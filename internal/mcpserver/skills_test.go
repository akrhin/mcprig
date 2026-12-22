package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

func skillMarkdown(name, desc string) []byte {
	return []byte("---\nname: " + name + "\ndescription: \"" + desc + "\"\n---\n# " + name + "\n")
}

// newSkillEntry builds a consistent manifest from in-memory files, so a test
// can break exactly one field and keep the rest valid.
func newSkillEntry(t *testing.T, name string, files map[string][]byte) skillEntry {
	t.Helper()
	prefix := "skill://" + skillServerID + "/" + name + "/"
	entry := skillEntry{URI: prefix + skillFileName, files: files}
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		data := files[rel]
		entry.Resources = append(entry.Resources, downstream.SkillResourceRef{
			URI:    prefix + rel,
			Digest: skillDigest(data),
			Size:   len(data),
		})
	}
	fm, err := parseSkillFrontmatter(files[skillFileName])
	if err != nil {
		t.Fatalf("parse %s frontmatter: %v", name, err)
	}
	entry.Frontmatter = fm
	return entry
}

// addSkillsToServer serves a fixed set of entries: the test entry point for
// callers that need no reload.
func addSkillsToServer(s *mcp.Server, entries []skillEntry) {
	registerSkills(s, func() []skillEntry { return entries }, nil)
	syncSkillResources(s, nil, entries)
}

func skillsClient(t *testing.T, s *mcp.Server) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	if err := skills.AddMethods(client); err != nil {
		t.Fatalf("register skills methods: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// skillsClientNotify подключает клиента, который сообщает о каждом
// notifications/resources/list_changed в changed (буфер 4: факта хватает).
func skillsClientNotify(t *testing.T, s *mcp.Server) (*mcp.ClientSession, <-chan struct{}) {
	t.Helper()
	changed := make(chan struct{}, 4)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, &mcp.ClientOptions{
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})
	if err := skills.AddMethods(client); err != nil {
		t.Fatalf("register skills methods: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, changed
}

// entryFromSDK turns a wire entry back into the domain shape the tests inspect.
func entryFromSDK(s *skills.Skill) skillEntry {
	if s == nil {
		return skillEntry{}
	}
	entry := skillEntry{
		URI:         s.URI,
		Frontmatter: downstream.SkillFrontmatter(s.Frontmatter),
	}
	if resources, ok := s.Resources.List(); ok {
		for _, r := range resources {
			entry.Resources = append(entry.Resources, downstream.SkillResourceRef{URI: r.URI, Digest: r.Digest, Size: int(r.Size)})
		}
	}
	if origin, ok := s.Meta[skillMetaOrigin].(string); ok {
		entry.Origin = origin
	}
	return entry
}

func entriesFromSDK(list []*skills.Skill) []skillEntry {
	out := make([]skillEntry, 0, len(list))
	for _, s := range list {
		out = append(out, entryFromSDK(s))
	}
	return out
}

func listResult(t *testing.T, cs *mcp.ClientSession) *skills.ListSkillsResult {
	t.Helper()
	res, err := skills.ListPage(context.Background(), cs, nil, nil)
	if err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	return res
}

func listSkills(t *testing.T, cs *mcp.ClientSession) []skillEntry {
	t.Helper()
	return entriesFromSDK(listResult(t, cs).Skills)
}

// allSkills walks every page: one skills/list answer carries at most
// mcp.DefaultPageSize entries.
func allSkills(t *testing.T, cs *mcp.ClientSession) []*skills.Skill {
	t.Helper()
	var out []*skills.Skill
	for sk, err := range skills.List(context.Background(), cs, nil, nil) {
		if err != nil {
			t.Fatalf("skills/list: %v", err)
		}
		out = append(out, sk)
	}
	return out
}

func TestSkillsLoadMultiple(t *testing.T) {
	fsys := fstest.MapFS{
		"skilldata/beta/SKILL.md":  {Data: skillMarkdown("beta", "Beta skill.")},
		"skilldata/beta/notes.txt": {Data: []byte("beta notes\n")},
		"skilldata/alpha/SKILL.md": {Data: skillMarkdown("alpha", "Alpha skill.")},
	}
	entries, errs := loadSkills(fsys, skillRootDir)
	if len(errs) != 0 {
		t.Fatalf("loadSkills errors: %v", errs)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d skills, want 2", len(entries))
	}
	if entries[0].Frontmatter.Name() != "alpha" || entries[1].Frontmatter.Name() != "beta" {
		t.Fatalf("order is %q, %q; want alpha, beta",
			entries[0].Frontmatter.Name(), entries[1].Frontmatter.Name())
	}
	if got, want := entries[0].URI, "skill://mcprig/alpha/SKILL.md"; got != want {
		t.Fatalf("alpha uri = %q, want %q", got, want)
	}
	if len(entries[0].Resources) != 1 || entries[0].Resources[0].URI != entries[0].URI {
		t.Fatalf("alpha resources = %+v, want only SKILL.md", entries[0].Resources)
	}
	beta := entries[1]
	if len(beta.Resources) != 2 {
		t.Fatalf("beta resources = %+v, want 2", beta.Resources)
	}
	notes := beta.Resources[1]
	if got, want := notes.URI, "skill://mcprig/beta/notes.txt"; got != want {
		t.Fatalf("notes uri = %q, want %q", got, want)
	}
	if notes.Digest != skillDigest([]byte("beta notes\n")) || notes.Size != len("beta notes\n") {
		t.Fatalf("notes manifest = %+v, does not match bytes", notes)
	}
	if !bytes.Equal(beta.files["notes.txt"], []byte("beta notes\n")) {
		t.Fatalf("beta bytes not kept for read")
	}
}

func TestSkillsValidate(t *testing.T) {
	base := func(name string) map[string][]byte {
		return map[string][]byte{skillFileName: skillMarkdown(name, "A skill.")}
	}
	cases := []struct {
		name  string
		dir   string
		entry func(t *testing.T) skillEntry
		want  string
	}{
		{
			name: "upper-case name",
			dir:  "Alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Frontmatter["name"] = "Alpha"
				return e
			},
			want: "must match",
		},
		{
			name: "double hyphen name",
			dir:  "foo--bar",
			entry: func(t *testing.T) skillEntry {
				return newSkillEntry(t, "foo--bar", base("foo--bar"))
			},
			want: "must match",
		},
		{
			name: "leading hyphen name",
			dir:  "-draft",
			entry: func(t *testing.T) skillEntry {
				return newSkillEntry(t, "-draft", base("-draft"))
			},
			want: "must match",
		},
		{
			name: "query in resource uri",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Resources[0].URI += "?download=1"
				return e
			},
			want: "invalid resource URI",
		},
		{
			name: "name differs from directory",
			dir:  "beta",
			entry: func(t *testing.T) skillEntry {
				return newSkillEntry(t, "alpha", base("alpha"))
			},
			want: "does not match directory",
		},
		{
			name: "empty description",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Frontmatter["description"] = ""
				return e
			},
			want: "description length",
		},
		{
			name: "description too long",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Frontmatter["description"] = strings.Repeat("x", skillMaxDescLen+1)
				return e
			},
			want: "description length",
		},
		{
			name: "foreign resource uri",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Resources[0].URI = "skill://other/alpha/SKILL.md"
				return e
			},
			want: "is outside",
		},
		{
			name: "too many resources",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				for i := 0; i <= skillMaxResources; i++ {
					e.Resources = append(e.Resources, downstream.SkillResourceRef{
						URI:    fmt.Sprintf("skill://mcprig/alpha/dummy-%d.txt", i),
						Digest: "sha256:" + strings.Repeat("0", 64),
						Size:   1,
					})
				}
				return e
			},
			want: "resources count",
		},
		{
			name: "resources total too big",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Resources = append(e.Resources, downstream.SkillResourceRef{
					URI:    "skill://mcprig/alpha/big.bin",
					Digest: "sha256:" + strings.Repeat("0", 64),
					Size:   skillMaxTotalSize + 1,
				})
				return e
			},
			want: "total",
		},
		{
			name: "malformed digest",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Resources[0].Digest = "sha256:zz"
				return e
			},
			want: "malformed digest",
		},
		{
			name: "negative size",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Resources[0].Size = -1
				return e
			},
			want: "negative size",
		},
		{
			name: "description is not a string",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				files := map[string][]byte{
					skillFileName: []byte("---\nname: alpha\ndescription:\n  nested: mapping\n---\n"),
				}
				return newSkillEntry(t, "alpha", files)
			},
			want: "description must be a string",
		},
		{
			name: "metadata value is not a string",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				files := map[string][]byte{
					skillFileName: []byte("---\nname: alpha\ndescription: X.\nmetadata:\n  author: 42\n---\n"),
				}
				return newSkillEntry(t, "alpha", files)
			},
			want: "metadata value",
		},
		{
			name: "infinity is not JSON-compatible",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				files := map[string][]byte{
					skillFileName: []byte("---\nname: alpha\ndescription: X.\nfoo: .inf\n---\n"),
				}
				return newSkillEntry(t, "alpha", files)
			},
			want: "not JSON-compatible",
		},
		{
			name: "nan is not JSON-compatible",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				files := map[string][]byte{
					skillFileName: []byte("---\nname: alpha\ndescription: X.\nfoo: .nan\n---\n"),
				}
				return newSkillEntry(t, "alpha", files)
			},
			want: "not JSON-compatible",
		},
		{
			name: "frontmatter differs from manifest",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.Frontmatter["description"] = "Another description."
				return e
			},
			want: "frontmatter",
		},
		{
			name: "unquoted colon in description",
			dir:  "alpha",
			entry: func(t *testing.T) skillEntry {
				files := base("alpha")
				files[skillFileName] = []byte("---\nname: alpha\ndescription: one: two\n---\n")
				e := newSkillEntry(t, "alpha", base("alpha"))
				e.files = files
				e.Resources[0].Digest = skillDigest(files[skillFileName])
				e.Resources[0].Size = len(files[skillFileName])
				return e
			},
			want: "mapping values are not allowed in this context",
		},
	}
	if err := validateSkillEntry(newSkillEntry(t, "alpha", base("alpha")), "alpha"); err != nil {
		t.Fatalf("valid entry rejected: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSkillEntry(tc.entry(t), tc.dir)
			if err == nil {
				t.Fatal("invalid entry accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func frontmatterDoc(body string) []byte {
	return []byte("---\n" + body + "---\n")
}

func TestSkillFrontmatterBlockScalars(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "folded single line",
			body: "name: alpha\ndescription: >\n  hello\n",
			want: "hello\n",
		},
		{
			name: "folded multiple lines",
			body: "name: alpha\ndescription: >\n  first line\n  second line\n",
			want: "first line second line\n",
		},
		{
			name: "folded blank line is a paragraph break",
			body: "name: alpha\ndescription: >\n  first paragraph\n  continued\n\n  second paragraph\n",
			want: "first paragraph continued\nsecond paragraph\n",
		},
		{
			name: "folded stripped",
			body: "name: alpha\ndescription: >-\n  first line\n  second line\n",
			want: "first line second line",
		},
		{
			name: "folded block ends at the next key",
			body: "name: alpha\ndescription: >-\n  one\n  two\nother: value\n",
			want: "one two",
		},
		{
			name: "literal keeps newlines",
			body: "name: alpha\ndescription: |\n  line one\n  line two\n",
			want: "line one\nline two\n",
		},
		{
			name: "literal keeps blank line",
			body: "name: alpha\ndescription: |\n  one\n\n  two\n",
			want: "one\n\ntwo\n",
		},
		{
			name: "literal stripped",
			body: "name: alpha\ndescription: |-\n  line one\n  line two\n",
			want: "line one\nline two",
		},
		{
			name: "literal keeps extra indent",
			body: "name: alpha\ndescription: |-\n  code:\n    nested\n  done\n",
			want: "code:\n  nested\ndone",
		},
		{
			name: "unknown key block scalar is preserved as its own field",
			body: "name: alpha\ndescription: >-\n  kept\nmetadata: >-\n  some: text\n  with colon: space\nx-extra: |-\n  line\n",
			want: "kept",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fm, err := parseSkillFrontmatter(frontmatterDoc(tc.body))
			if err != nil {
				t.Fatalf("parse frontmatter: %v", err)
			}
			if fm.Name() != "alpha" {
				t.Fatalf("name = %q, want alpha", fm.Name())
			}
			// YAML clip chomping over the SDK's slice (no delimiter newline)
			// keeps no trailing line break, unlike the old hand-rolled parser.
			if fm.Description() != strings.TrimSuffix(tc.want, "\n") {
				t.Fatalf("description = %q, want %q", fm.Description(), strings.TrimSuffix(tc.want, "\n"))
			}
		})
	}
}

func TestSkillFrontmatterLegacyForms(t *testing.T) {
	cases := []struct {
		name string
		body string
		want downstream.SkillFrontmatter
	}{
		{
			name: "plain values",
			body: "name: alpha\ndescription: Simple description.\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "Simple description."},
		},
		{
			name: "quoted colon",
			body: "name: alpha\ndescription: \"a: b\"\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "a: b"},
		},
		{
			name: "blank lines between keys",
			body: "name: alpha\n\ndescription: Spaced.\n\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "Spaced."},
		},
		{
			name: "unknown keys preserved",
			body: "name: alpha\nlicense: MIT\ndescription: Kept.\nmetadata: value\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "license": "MIT", "description": "Kept.", "metadata": "value"},
		},
		{
			name: "scalar types preserved",
			body: "name: alpha\ndescription: Kept.\ncount: 42\nratio: 0.5\nenabled: true\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "Kept.", "count": 42, "ratio": 0.5, "enabled": true},
		},
		{
			name: "date-only stays a string",
			body: "name: alpha\ndescription: Kept.\nreleased: 2026-12-04\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "Kept.", "released": "2026-12-04"},
		},
		{
			name: "nested metadata and sequence",
			body: "name: alpha\ndescription: Kept.\nmetadata:\n  author: example-org\n  tags:\n    - one\n    - two\n",
			want: downstream.SkillFrontmatter{"name": "alpha", "description": "Kept.",
				"metadata": map[string]any{"author": "example-org", "tags": []any{"one", "two"}}},
		},
		{
			name: "rich frontmatter",
			body: "name: alpha\ndescription: Kept.\nlicense: MIT\n" +
				"compatibility: Requires git and node 22+\n" +
				"metadata: {author: example-org, version: \"1.0\"}\n" +
				"allowed-tools: Bash(git:*) Read\n",
			want: downstream.SkillFrontmatter{
				"name": "alpha", "description": "Kept.", "license": "MIT",
				"compatibility": "Requires git and node 22+",
				"metadata":      map[string]any{"author": "example-org", "version": "1.0"},
				"allowed-tools": "Bash(git:*) Read",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fm, err := parseSkillFrontmatter(frontmatterDoc(tc.body))
			if err != nil {
				t.Fatalf("parse frontmatter: %v", err)
			}
			if !reflect.DeepEqual(fm, tc.want) {
				t.Fatalf("frontmatter = %+v, want %+v", fm, tc.want)
			}
		})
	}
}

func TestSkillFrontmatterErrors(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unquoted colon",
			body: "name: alpha\ndescription: one: two\n",
			want: "mapping values are not allowed in this context",
		},
		{
			name: "unquoted colon after block scalar",
			body: "name: alpha\ndescription: >-\n  fine\nlicense: one: two\n",
			want: "mapping values are not allowed in this context",
		},
		{
			name: "unindented line after block scalar",
			body: "name: alpha\ndescription: >-\n  fine\nnot key value\n",
			want: "could not find expected ':'",
		},
		{
			name: "duplicate key",
			body: "name: alpha\ndescription: X.\nfoo: 1\nfoo: 2\n",
			want: "already defined",
		},
		{
			name: "empty frontmatter",
			body: "\n",
			want: "frontmatter is empty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseSkillFrontmatter(frontmatterDoc(tc.body))
			if err == nil {
				t.Fatal("invalid frontmatter accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// TestSkillFrontmatterSocraticode pins the real SKILL.md served by
// socraticode@1.16.1: its folded description used to fail as
// "frontmatter line ... is not key: value".
func TestSkillFrontmatterSocraticode(t *testing.T) {
	const skillMD = `---
name: codebase-exploration
description: >-
  Explore and understand codebases using SocratiCode semantic search, dependency graphs,
  and context artifacts. Use when exploring code, understanding architecture, finding
  functions/types, analysing dependencies, searching database schemas or API specs,
  or when socraticode/codebase_search tools are available. Activates when the user asks
  about code structure, wants to find where a feature lives, or needs to understand
  how code is organised.
---

# SocratiCode Codebase Exploration
`
	fsys := fstest.MapFS{
		"skilldata/codebase-exploration/SKILL.md": {Data: []byte(skillMD)},
	}
	entries, errs := loadSkills(fsys, skillRootDir)
	if len(errs) != 0 {
		t.Fatalf("loadSkills errors: %v", errs)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d skills, want 1", len(entries))
	}
	fm := entries[0].Frontmatter
	if fm.Name() != "codebase-exploration" {
		t.Fatalf("name = %q, want codebase-exploration", fm.Name())
	}
	want := "Explore and understand codebases using SocratiCode semantic search, dependency graphs, " +
		"and context artifacts. Use when exploring code, understanding architecture, finding " +
		"functions/types, analysing dependencies, searching database schemas or API specs, " +
		"or when socraticode/codebase_search tools are available. Activates when the user asks " +
		"about code structure, wants to find where a feature lives, or needs to understand " +
		"how code is organised."
	if fm.Description() != want {
		t.Fatalf("description = %q, want %q", fm.Description(), want)
	}
}

func TestSkillsReadByteExact(t *testing.T) {
	skillMD := []byte("---\nname: alpha\ndescription: \"Alpha: exact bytes.\"\n---\n# Alpha\n\ntrailing spaces  ")
	notes := []byte("line one  \r\nline two\x00end")
	fsys := fstest.MapFS{
		"skilldata/alpha/SKILL.md":  {Data: skillMD},
		"skilldata/alpha/notes.txt": {Data: notes},
	}
	entries, errs := loadSkills(fsys, skillRootDir)
	if len(errs) != 0 {
		t.Fatalf("loadSkills errors: %v", errs)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, &mcp.ServerOptions{
		Capabilities: skillsCapabilities(),
	})
	addSkillsToServer(s, entries)
	cs := skillsClient(t, s)

	list := listSkills(t, cs)
	if len(list) != 1 {
		t.Fatalf("skills/list returned %d skills, want 1", len(list))
	}
	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: list[0].URI})
	if err != nil {
		t.Fatalf("skills/get known: %v", err)
	}
	if got.Skill.URI != list[0].URI || got.Skill.Frontmatter.Name() != list[0].Frontmatter.Name() ||
		got.Skill.Frontmatter.Description() != list[0].Frontmatter.Description() {
		t.Fatalf("skills/get = %+v, want %+v", got.Skill, list[0])
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: "skill://mcprig/nope/SKILL.md"}); err == nil {
		t.Fatal("skills/get unknown returned no error")
	}

	want := map[string][]byte{
		"skill://mcprig/alpha/SKILL.md":  skillMD,
		"skill://mcprig/alpha/notes.txt": notes,
	}
	resources, _ := got.Skill.Resources.List()
	for _, res := range resources {
		body, ok := want[res.URI]
		if !ok {
			t.Fatalf("unexpected resource %q", res.URI)
		}
		rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: res.URI})
		if err != nil {
			t.Fatalf("read %s: %v", res.URI, err)
		}
		if len(rr.Contents) != 1 {
			t.Fatalf("read %s returned %d contents", res.URI, len(rr.Contents))
		}
		content := rr.Contents[0]
		if content.URI != res.URI {
			t.Fatalf("content uri = %q, want %q", content.URI, res.URI)
		}
		if !bytes.Equal([]byte(content.Text), body) {
			t.Fatalf("%s bytes differ:\n got %q\nwant %q", res.URI, content.Text, body)
		}
		if res.Digest != skillDigest(body) || int(res.Size) != len(body) {
			t.Fatalf("%s manifest digest/size does not match bytes", res.URI)
		}
	}
}

func TestSkillsSeveralServed(t *testing.T) {
	fsys := fstest.MapFS{
		"skilldata/beta/SKILL.md":  {Data: skillMarkdown("beta", "Beta skill.")},
		"skilldata/alpha/SKILL.md": {Data: skillMarkdown("alpha", "Alpha skill.")},
	}
	entries, errs := loadSkills(fsys, skillRootDir)
	if len(errs) != 0 {
		t.Fatalf("loadSkills errors: %v", errs)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"},
		&mcp.ServerOptions{Capabilities: skillsCapabilities()})
	addSkillsToServer(s, entries)
	list := listSkills(t, skillsClient(t, s))
	if len(list) != 2 {
		t.Fatalf("skills/list returned %d skills, want 2", len(list))
	}
	if list[0].Frontmatter.Name() != "alpha" || list[1].Frontmatter.Name() != "beta" {
		t.Fatalf("skills/list order = %q, %q; want alpha, beta",
			list[0].Frontmatter.Name(), list[1].Frontmatter.Name())
	}
}

func TestSkillsEmbedded(t *testing.T) {
	entries, errs := loadSkills(skillFS, skillRootDir)
	if len(errs) != 0 {
		t.Fatalf("embedded skills rejected: %v", errs)
	}
	var found *skillEntry
	for i := range entries {
		if entries[i].Frontmatter.Name() == "mcprig-usage" {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("mcprig-usage is not among embedded skills: %+v", entries)
	}
	if err := validateSkillEntry(*found, "mcprig-usage"); err != nil {
		t.Fatalf("embedded mcprig-usage invalid: %v", err)
	}
	if found.URI != "skill://mcprig/mcprig-usage/SKILL.md" {
		t.Fatalf("embedded uri = %q", found.URI)
	}
}

// skillToSDK is the served wire document: a golden keeps field names, the
// int64 size and _meta.origin from drifting away from the SDK type.
func TestSkillToSDKWireShape(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	entry := skillEntry{
		URI:         "skill://mcprig/alpha/SKILL.md",
		Frontmatter: downstream.SkillFrontmatter{"name": "alpha", "description": "A: b", "license": "MIT"},
		Resources:   []downstream.SkillResourceRef{{URI: "skill://mcprig/alpha/SKILL.md", Digest: digest, Size: 3}},
		Origin:      skillOriginCopy,
	}
	raw, err := json.Marshal(skillToSDK(entry))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"uri":"skill://mcprig/alpha/SKILL.md",` +
		`"frontmatter":{"description":"A: b","license":"MIT","name":"alpha"},` +
		`"resources":[{"uri":"skill://mcprig/alpha/SKILL.md","digest":"` + digest + `","size":3}],` +
		`"_meta":{"origin":"copy"}}`
	if string(raw) != want {
		t.Fatalf("served skill wire = %s\nwant %s", raw, want)
	}
}

func TestSkillsCapabilities(t *testing.T) {
	caps := skillsCapabilities()
	// Logging is deprecated (SEP-2577); inspect the wire map instead of the
	// deprecated field so SA1019 stays clean.
	raw, err := json.Marshal(caps)
	if err != nil {
		t.Fatal(err)
	}
	var capShape map[string]any
	if err := json.Unmarshal(raw, &capShape); err != nil {
		t.Fatal(err)
	}
	if logging, ok := capShape["logging"]; ok {
		t.Fatalf("logging capability is still advertised: %v", logging)
	}
	if caps.Resources == nil {
		t.Fatal("resources capability is missing")
	}
	settings, ok := caps.Extensions[skillsExtension]
	if !ok {
		t.Fatalf("extension %q is missing", skillsExtension)
	}
	opts, ok := settings.(map[string]any)
	if !ok || opts["directoryRead"] != false {
		t.Fatalf("extension settings = %#v, want directoryRead:false", settings)
	}

	// The same capabilities must reach the wire through Manager.Server.
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	wire := initializeCapabilities(t, m.Server())

	if logging, ok := wire["logging"]; ok {
		t.Fatalf("initialize advertises logging: %s", logging)
	}
	if _, ok := wire["resources"]; !ok {
		t.Fatal("initialize lost resources capability")
	}
	tools, ok := wire["tools"]
	if !ok {
		t.Fatal(`initialize lost "tools" capability`)
	}
	if string(tools) != "{}" {
		t.Fatalf(`initialize tools = %s, want {} without listChanged`, tools)
	}
	ext, ok := wire["extensions"]
	if !ok {
		t.Fatal("initialize lost extensions")
	}
	var extNames map[string]json.RawMessage
	if err := json.Unmarshal(ext, &extNames); err != nil {
		t.Fatalf("decode extensions: %v", err)
	}
	if _, ok := extNames[skillsExtension]; !ok {
		t.Fatalf("manager server lost extension %q", skillsExtension)
	}
}

// initializeCapabilities performs a raw initialize and returns the capabilities
// exactly as they went over the wire, not as a re-marshaled Go struct.
func initializeCapabilities(t *testing.T, s *mcp.Server) map[string]json.RawMessage {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	conn, err := ct.Connect(context.Background())
	if err != nil {
		t.Fatalf("connect raw client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	msg, err := jsonrpc.DecodeMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"raw-test","version":"test"}}}`))
	if err != nil {
		t.Fatalf("build initialize request: %v", err)
	}
	if err := conn.Write(context.Background(), msg); err != nil {
		t.Fatalf("write initialize: %v", err)
	}
	reply, err := conn.Read(context.Background())
	if err != nil {
		t.Fatalf("read initialize: %v", err)
	}
	resp, ok := reply.(*jsonrpc.Response)
	if !ok {
		t.Fatalf("initialize reply = %T, want *jsonrpc.Response", reply)
	}
	if resp.Error != nil {
		t.Fatalf("initialize error: %v", resp.Error)
	}
	var out struct {
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	return out.Capabilities
}

// Скрытые каталоги — служебные (временная запись, .deleted-* после удаления):
// скиллом они не считаются, иначе остаток уборки висел бы в панели битой
// строкой и шумел в логе рантайма.
func TestSkillDirsSkipsHiddenDirectories(t *testing.T) {
	fsys := fstest.MapFS{
		"skills/visible/SKILL.md":      {Data: skillMarkdown("visible", "ok")},
		"skills/.deleted-1-2/SKILL.md": {Data: skillMarkdown("gone", "ok")},
		"skills/.hidden/SKILL.md":      {Data: skillMarkdown("hidden", "ok")},
	}
	dirs, err := skillDirs(fsys, "skills")
	if err != nil {
		t.Fatalf("skillDirs: %v", err)
	}
	if !reflect.DeepEqual(dirs, []string{"skills/visible"}) {
		t.Fatalf("dirs = %v, want [skills/visible]", dirs)
	}
}
