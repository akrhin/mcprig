[← Docs index](index.md)
EN · [RU](../ru/skills.md)

This file documents the skills a set serves, where they come from, how a client
finds them, and the limits a skill must meet.

# Skills

A *skill* is a directory of files that mcprig serves to a client through the
MCP extension `io.modelcontextprotocol/skills`. Two sources feed it:

- the embedded tree — `internal/mcpserver/skilldata/<name>/SKILL.md` is compiled
  into the binary, so these skills are versioned with the binary they ship in;
- the set's data directory — `<dataDir>/sets/<id>/skills` by default, read from
  disk at start and again on reload.

A data-dir skill with the same name replaces the embedded one; other names are
added. A set serves its own skills only; there is no panel editor for the files.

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

## Data directory

The embedded tree is always served. A set may also keep skills on disk, next to
its `servers.json`:

```json
"skills": {"enabled": true, "dir": "skills"}
```

| field | default | meaning |
| --- | --- | --- |
| `skills` | absent | absent, `null` or an object without `enabled` reads the data directory; `{"enabled": false}` serves only the embedded tree |
| `skills.enabled` | `true` | `false` leaves the directory on disk but out of `skills/list` |
| `skills.dir` | `skills` | a subdirectory of the set directory: relative and clean — not `.` or `..`, no `../`, no `\` |

The directory is `<dataDir>/sets/<id>/<skills.dir>`, where `<dataDir>` holds the
set's `servers.json`; the default is `<dataDir>/sets/<id>/skills`. Every direct
subdirectory carrying a `SKILL.md` is a skill, and the checks below apply to it
unchanged. A missing directory is not an error for the set: it means no data-dir
skills and the embedded tree is served alone. The panel still reports that it
could not read the directory, above an empty table.

The set process reads the directory at start. A reload — SIGHUP, which the panel
sends when it applies a config change — re-reads it and swaps the served set
without restarting the process: a skill added, changed or removed on disk is
served, dropped or updated on the next reload. A data-dir skill that reuses an
embedded name replaces it (the replacement is logged). The answer stays sorted
by name.

A data-dir skill that fails a check is not served: the reason goes to the set's
log as `skill not served: <reason>` and the panel lists that skill with its
error. The other skills of the directory are still served. The same holds for a
`skills.dir` that would leave the set directory when it comes from a
hand-written `servers.json`: the directory is dropped, the refusal is logged,
and the set keeps serving the embedded tree. The panel refuses such a value on
write instead (400).

The panel shows the directory on the set's **Skills** tab: name, description,
resource count, size and status of each skill, plus the **serve data-dir skills**
toggle. The list is read-only — skills are edited on disk and picked up by a
reload; the panel has no editor and no upload.

## opencode

opencode hides MCP skills behind a flag: set `experimental.mcp_skills: true`
in its config. With the MCP entry named `mcprig`, the skill is registered as
`mcprig:mcprig-usage`; opencode reads its files through `resources/read` and
strips the frontmatter before the body reaches the model. Without the flag the
extension is ignored.

## Validation and limits

The embedded tree is read once, when the server is built; the set's data
directory is read at start and again on every reload. Only direct
subdirectories are skills; a directory without `SKILL.md` is skipped. A skill
that fails a check is left out of `skills/list`, and the reason goes to the log
as `skill not served: <reason>` — never dropped silently.

| check | rule |
| --- | --- |
| name | matches `^[a-z0-9-]{1,64}$` and equals the directory name |
| description | 1..1024 runes |
| resource count | 1..512 files |
| total size | at most 16 MiB (16777216 bytes) |
| digest | `sha256:` plus 64 lowercase hex digits |
| resource URI | under `skill://mcprig/<name>/`, a clean relative path, no `..`, no backslashes, unique |
| `SKILL.md` | present in the directory, listed in `resources`, and valid UTF-8 |
| `SKILL.md` digest and size | match the bytes actually served (embedded or on disk) |
| frontmatter | opens with `---`, closes with `---` on its own line, parses as `key: value`, and equals the manifest; a value containing `": "` must be quoted |

## Bytes on the wire

`resources/read` returns exactly the bytes that were read — embedded, or from
the set's data directory. Nothing is scrubbed, normalized or truncated on the
way out, and the `digest` and `size` in the manifest are computed from those
same bytes, so a client can verify them. Text is sent as a text resource when
the bytes are valid UTF-8; a file that is not valid UTF-8 is sent as a base64
`blob`, so binary files survive unchanged. `SKILL.md` itself must be valid
UTF-8 — a client parses it as text — and a skill whose `SKILL.md` is not is not
served at all.

The MIME type comes from the extension: `.md` is `text/markdown`, other known
extensions get their registered type (`image/png`, `application/pdf`, …), and an
unknown extension falls back to content detection for binary files and
`text/plain` for text.

## Boundaries

- This is only the set's own skills. Skills that downstream servers expose are
  not aggregated: a downstream `skills/list` is not called and its skills do
  not appear here. That aggregation is a separate, not yet implemented phase.
- There is no panel page, upload or CLI command that edits a skill: a data-dir
  skill changes with a file edit plus a reload, the embedded tree only with a
  new binary.
- Skills are not meta-tools: they do not appear in `tools/list`. A client
  without the extension still sees the meta-tools unchanged, and the routing
  guide in their descriptions is unchanged.
- The only content served is the embedded tree plus the set's skills directory;
  a client cannot ask for a path outside those `<name>/` directories.

## See also

- [meta-tools.md](meta-tools.md) — the tools a client sees, with or without the
  extension.
- [architecture.md](architecture.md) — how the processes fit together.
