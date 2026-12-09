package downstream

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The skills extension speaks two custom methods. The wire types are the SDK's
// (extensions/skills); this file keeps the domain manifest the proxy aggregates,
// hashes for quarantine and writes into approved copies. internal/mcpserver
// imports this package, so the conversion lives here, not there.

// SkillFrontmatter is the whole YAML frontmatter of SKILL.md, keyed by field
// name. The client compares it with the YAML in the file, so every field must
// survive: name and description are the two mcprig itself reads.
type SkillFrontmatter map[string]any

// Name returns the skill name from frontmatter.
func (f SkillFrontmatter) Name() string { name, _ := f["name"].(string); return name }

// Description returns the skill description from frontmatter.
func (f SkillFrontmatter) Description() string { desc, _ := f["description"].(string); return desc }

type SkillResourceRef struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type SkillManifest struct {
	URI         string             `json:"uri"`
	Frontmatter SkillFrontmatter   `json:"frontmatter"`
	Resources   []SkillResourceRef `json:"resources"`
}

// ManifestFromSkill converts one SDK entry to the domain manifest. The
// frontmatter carries every YAML field unchanged: the client verifies the
// served manifest against SKILL.md key-for-key. The quarantine hash still
// covers name, description and resources only (toollock stays as approved).
// A dynamic manifest has no stable digests, so no resources come across and the
// metadata gate refuses the entry.
func ManifestFromSkill(s *skills.Skill) SkillManifest {
	man := SkillManifest{
		URI:         s.URI,
		Frontmatter: cloneFrontmatter(s.Frontmatter),
	}
	resources, ok := s.Resources.List()
	if !ok {
		return man
	}
	for _, r := range resources {
		man.Resources = append(man.Resources, SkillResourceRef{
			URI:    r.URI,
			Digest: r.Digest,
			Size:   int(r.Size),
		})
	}
	return man
}

// cloneFrontmatter copies the top-level mapping: the SDK value belongs to the
// client session and must not be aliased by the manifest stored on disk.
func cloneFrontmatter(fm skills.Frontmatter) SkillFrontmatter {
	out := make(SkillFrontmatter, len(fm))
	for key, value := range fm {
		out[key] = value
	}
	return out
}

// ListSkillsPage calls the owner's skills/list once and converts the page. The
// result is read without the SDK client's page-wide validation: mcprig keeps
// its own per-entry gate (namespace, secret, permission, digest), which skips
// one bad entry with a reason instead of rejecting the whole page, and keeps
// the documented "first duplicate wins". The method is registered by
// RegisterSkillsClient.
func ListSkillsPage(ctx context.Context, sess *mcp.ClientSession, cursor string) ([]SkillManifest, string, error) {
	res, err := mcp.CallCustomMethod[*skills.ListSkillsParams, *skills.ListSkillsResult](
		ctx, sess, skills.MethodList, &skills.ListSkillsParams{Cursor: cursor})
	if err != nil {
		return nil, "", err
	}
	mans := make([]SkillManifest, 0, len(res.Skills))
	for _, s := range res.Skills {
		// An undecodable entry arrives as nil; the owner gets one error slot,
		// like a manifest that fails the metadata gate.
		if s == nil {
			mans = append(mans, SkillManifest{})
			continue
		}
		mans = append(mans, ManifestFromSkill(s))
	}
	return mans, res.NextCursor, nil
}

// GetSkill calls the owner's skills/get and converts the entry. The SDK
// validates the response; mcprig calls it through this helper where a caller
// already knows the owner's URI, and keeps its list-based lookup otherwise
// because that is where quarantine and deduplication live.
func GetSkill(ctx context.Context, sess *mcp.ClientSession, uri string) (SkillManifest, error) {
	res, err := skills.Get(ctx, sess, &skills.GetSkillParams{URI: uri})
	if err != nil {
		return SkillManifest{}, err
	}
	if res.Skill == nil {
		return SkillManifest{}, fmt.Errorf("skills/get: empty skill for %q", uri)
	}
	return ManifestFromSkill(res.Skill), nil
}

// RegisterSkillsClient lets a session call the skills methods. Without it
// CallCustomMethod refuses the method and a downstream skill is unreachable.
func RegisterSkillsClient(c *mcp.Client) error {
	return skills.AddMethods(c)
}
