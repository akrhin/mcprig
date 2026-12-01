[← Docs index](index.md)
EN · [RU](../ru/skills.md)

This file documents the skills the binary itself carries, how a client finds
them, and the limits a skill must meet.

# Skills

A *skill* is a directory of files that mcprig serves to a client through the
MCP extension `io.modelcontextprotocol/skills`. The content is embedded in the
binary: `internal/mcpserver/skilldata/<name>/SKILL.md` is compiled in, so a
skill is versioned with the binary it ships in. A set serves its own skills
only; there is no panel editor and no runtime edit path.

## What a client sees

A client that supports the extension finds it in `server/discover`:

```json
{
  "capabilities": {
    "logging": {},
    "resources": {},
    "extensions": {
      "io.modelcontextprotocol/skills": {"directoryRead": false}
    }
  }
}
```

`directoryRead: false` tells the client not to ask for a directory listing.

The extension adds two methods; files are read through the standard
`resources/read`:

| method | answer |
| --- | --- |
| `skills/list` | every valid skill, sorted by name |
| `skills/get` with `{"uri": "skill://mcprig/<name>/SKILL.md"}` | one skill; any other URI fails with `unknown skill "<uri>"` |
| `resources/read` with a resource URI | the file's bytes |

Each manifest has this shape. `uri` is always the `SKILL.md` URI; `resources`
covers every file of the skill directory:

| field | value |
| --- | --- |
| `uri` | `skill://mcprig/<name>/SKILL.md` |
| `frontmatter.name` | the skill name |
| `frontmatter.description` | one line, from `SKILL.md` |
| `resources[].uri` | `skill://mcprig/<name>/<path relative to the skill directory>` |
| `resources[].digest` | `sha256:` plus 64 lowercase hex digits |
| `resources[].size` | the file's size in bytes |

Both methods answer with `resultType: "complete"` and the same cache
directives: `ttlMs: 60000`, `cacheScope: "public"`.

The built-in skill is `mcprig-usage`, so its URI is
`skill://mcprig/mcprig-usage/SKILL.md`.

## opencode

opencode hides MCP skills behind a flag: set `experimental.mcp_skills: true`
in its config. With the MCP entry named `mcprig`, the skill is registered as
`mcprig:mcprig-usage`; opencode reads its files through `resources/read` and
strips the frontmatter before the body reaches the model. Without the flag the
extension is ignored.

## Validation and limits

The embedded tree is read once, when the server is built. Only direct
subdirectories of `skilldata` are skills; a directory without `SKILL.md` is
skipped. A skill that fails a check is left out of `skills/list`, and the
reason goes to the log as `mcprig: skill not served: <reason>` — never dropped
silently.

| check | rule |
| --- | --- |
| name | matches `^[a-z0-9-]{1,64}$` and equals the directory name |
| description | 1..1024 runes |
| resource count | 1..512 files |
| total size | at most 16 MiB (16777216 bytes) |
| digest | `sha256:` plus 64 lowercase hex digits |
| resource URI | under `skill://mcprig/<name>/`, a clean relative path, no `..`, no backslashes, unique |
| `SKILL.md` | present in the directory and listed in `resources` |
| `SKILL.md` digest and size | match the bytes actually embedded |
| frontmatter | opens with `---`, closes with `---` on its own line, parses as `key: value`, and equals the manifest; a value containing `": "` must be quoted |

## Bytes on the wire

`resources/read` returns exactly the embedded bytes. Nothing is scrubbed,
normalized or truncated on the way out, and the `digest` and `size` in the
manifest are computed from those same bytes, so a client can verify them.
`SKILL.md` and other Markdown files are served as `text/markdown`; every other
file as `text/plain`.

## Boundaries

- This is only the set's own skills. Skills that downstream servers expose are
  not aggregated: a downstream `skills/list` is not called and its skills do
  not appear here. That aggregation is a separate, not yet implemented phase.
- There is no panel page or CLI command that edits a skill; changing one means
  rebuilding the binary.
- Skills are not meta-tools: they do not appear in `tools/list`. A client
  without the extension still sees the meta-tools unchanged, and the routing
  guide in their descriptions is unchanged.
- The only content served is the curated files embedded in the binary; a client
  cannot ask for a path outside `skilldata/<name>/`.

## See also

- [meta-tools.md](meta-tools.md) — the tools a client sees, with or without the
  extension.
- [architecture.md](architecture.md) — how the processes fit together.
