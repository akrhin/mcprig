package downstream

import "github.com/modelcontextprotocol/go-sdk/mcp"

// The skills extension speaks two custom methods, both sides of the proxy. The
// wire types live here because internal/mcpserver imports this package and the
// reverse would be a cycle; the JSON shape is identical to the server's
// skills.go manifests, so a downstream mcprig and any other implementor answer
// the same document.
type SkillFrontmatter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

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

type SkillsListParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type SkillsListResult struct {
	mcp.ResultBase
	ResultType string          `json:"resultType"`
	Skills     []SkillManifest `json:"skills"`
	TTLMs      int             `json:"ttlMs"`
	CacheScope string          `json:"cacheScope"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

type SkillsGetParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

type SkillsGetResult struct {
	mcp.ResultBase
	ResultType string        `json:"resultType"`
	Skill      SkillManifest `json:"skill"`
	TTLMs      int           `json:"ttlMs"`
	CacheScope string        `json:"cacheScope"`
}

// RegisterSkillsClient lets a session call the skills methods. Without it
// CallCustomMethod refuses the method and a downstream skill is unreachable.
func RegisterSkillsClient(c *mcp.Client) error {
	if err := mcp.AddSendingCustomMethod[*SkillsListParams, *SkillsListResult](c, "skills/list"); err != nil {
		return err
	}
	return mcp.AddSendingCustomMethod[*SkillsGetParams, *SkillsGetResult](c, "skills/get")
}
