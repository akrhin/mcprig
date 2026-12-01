[← Docs index](index.md)
EN · [RU](../ru/skills.md)

This file documents the skills a set serves, where they come from, how a client
finds them, and the limits a skill must meet.

# Skills

A *skill* is a directory of files that mcprig serves to a client through the
MCP extension `io.modelcontextprotocol/skills`. The set's own skills come from
two sources:

- the embedded tree — `internal/mcpserver/skilldata/<name>/SKILL.md` is compiled
  into the binary, so these skills are versioned with the binary they ship in;
- the set's data directory — `<dataDir>/sets/<id>/skills` by default, read from
  disk at start and again on reload.

A data-dir skill with the same name replaces the embedded one; other names are
added. Skills of downstream servers join them when the operator admits a
server ([Downstream servers](#downstream-servers)). There is no panel editor
for the files.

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
| `skills/list` | the set's own valid skills first, then aggregated downstream skills sorted by URI |
| `skills/get` with `{"uri": "skill://mcprig/<name>/SKILL.md"}` | one own skill; a three-segment `<server>/<name>/SKILL.md` URI resolves a downstream skill; any other URI fails with `unknown skill "<uri>"` |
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

A downstream skill has the same shape with `skill://mcprig/<server>/<name>/…`
in place of `skill://mcprig/<name>/…`; its `frontmatter` and bytes are the
downstream's, unchanged.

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

## Downstream servers

A set can also list the skills of its downstream servers. A server contributes
only when the operator admits it and the server declares the extension.

### Admission

A server entry opts in with `"expose": ["skills"]`; an absent or empty list
leaves that server out. The panel's server form has a third **expose skills**
checkbox next to **resources** and **prompts**. Before a skill is listed or
read, the server must also be usable (configured and enabled), within its rate
limit, and allow the addressed name `skill:<name>` through its `permissions`
rules.

The server must declare `io.modelcontextprotocol/skills` in the capabilities
of the session it returns — its `initialize` result (stdio sessions are pinned
to `initialize`). A server without the extension contributes nothing: it is
named in `_meta.skills.undeclared` and in the log, and the rest of the set is
unaffected.

### Names and URIs

| what | URI |
| --- | --- |
| own skill | `skill://mcprig/<name>/SKILL.md` (two path segments after the proxy id) |
| downstream skill | `skill://mcprig/<server>/<name>/SKILL.md` |
| downstream file | `skill://mcprig/<server>/<name>/<path relative to the skill directory>` |

`<name>` is the downstream `frontmatter.name` and is not rewritten. It must
match `^[a-z0-9-]{1,64}$` and be the path segment before `SKILL.md` in the
downstream URI, otherwise the skill is refused. `<server>` is the config
server name and cannot contain `/` or `\`. The extra segment keeps URIs
unique: two servers may expose a skill with the same name, and each keeps its
own URI. A downstream server named `mcprig` still gets its own segment —
`skill://mcprig/mcprig/<name>/SKILL.md` — so it cannot shadow the set's own
`skill://mcprig/<name>/SKILL.md`. If an own file and a downstream address end
up with the same shape, the registered own file wins. Two skills with the same
name on one server: the first is kept, the next is skipped with a reason.

### Listing

`skills/list` calls the downstream `skills/list` on every request and follows
`nextCursor` for up to 20 pages; a repeated cursor or a failed server ends that
server only. The answer shape is unchanged: `resultType: "complete"`, `skills`,
`ttlMs: 60000`, `cacheScope: "public"`. Own skills come first, then downstream
entries sorted by URI. There is no cache and no routing table on disk, so a
changed downstream manifest is seen on the next request — and held there by the
quarantine until a person approves it
([Quarantine and approval](#quarantine-and-approval)).

A refusal never becomes an `error` item inside `skills` — that would replace
the list for a client that parses it. It goes to `_meta.skills`, which is
omitted when empty:

```json
"_meta": {"skills": {
  "errors": {"<server>": "<reason>"},
  "skipped": [{"server": "<server>", "uri": "<uri>", "reason": "<reason>"}],
  "undeclared": ["<server>"]
}}
```

`errors` holds one reason per server, `skipped` one entry per refused skill,
and `undeclared` the servers without the extension. Every item is also written
to the set log with the server name and the reason, which the panel's log
drawer shows. A manifest whose description repeats a server secret is skipped
with a reason. One failing server never hides another.

### Reading a skill file

Skill files are read through the protocol method `resources/read`, not a
meta-tool. A three-segment `skill://mcprig/<server>/<name>/…` URI goes through
a pass-through; a two-segment own URI and every other resource go to the
normal handler unchanged. For a downstream address mcprig:

1. applies the same admission as a call: find, usable, `expose: ["skills"]`,
   rate limit, and the `skill:<name>` permission;
2. opens a session, requires the extension, calls the owner's `skills/list` to
   find the manifest with that name, and accepts only a resource URI listed
   under that skill's directory — anything else is refused;
3. calls the owner's `resources/read` with the original downstream URI;
4. computes `sha256` and the size of the returned bytes and compares them with
   the manifest entry; a mismatch, a missing content item, or a resource
   outside the skill directory is refused with an error (fail-closed), and no
   bytes are returned;
5. scans the bytes for the set's configured secrets; a match refuses the read
   — it is never masked;
6. returns the same bytes, byte-for-byte, under `contents[].uri` as the
   namespaced URI and keeps the MIME type. Nothing is scrubbed, normalized or
   truncated. The response carries `ttlMs: 60000`, `cacheScope: "public"`.

Step 2, and the same step of `skills/get`, also applies the quarantine: a
manifest whose hash is not the approved one is refused there, before any byte is
requested from the owner ([Quarantine and approval](#quarantine-and-approval)).

### Quarantine and approval

A downstream skill is an instruction to the agent, so a changed manifest waits
for a person. The record lives in `<dataDir>/sets/<id>/skills.lock.json`, next
to `tools.lock.json`; it is keyed `server/skill` and holds one entry per
recorded skill:

```json
{"skills": {
  "sk-a/find-widget": {"hash": "6f1c2b0e9a4d…", "approvedAt": "2026-11-30T10:15:00Z", "approvedBy": "auto"},
  "sk-a/shared": {"hash": "6f1c2b0e9a4d…", "seen": "9b7a10c3f25e…", "approvedAt": "2026-11-28T09:00:00Z", "approvedBy": "panel"}
}}
```

The hash is sha256 over the canonical manifest — `uri`, the frontmatter `name`
and `description`, and every resource's `uri`, `digest` and `size`, with the
resource list sorted by URI. A server may reorder its files without tripping the
check; changing a file changes its digest, and the hash with it.

The first time a set sees a skill the proxy approves that manifest itself
(`approvedBy: "auto"`) and the skill is served. When the manifest later
differs, the new hash lands in `seen` and the skill is refused until a person
approves it:

- `skills/list` leaves it out of `skills` and puts the reason into
  `_meta.skills.skipped` ([Listing](#listing));
- `skills/get` and `resources/read` answer with the same text as an error, and
  no bytes are read from the owner.

```text
🚫 Скилл изменился: sk-a/shared (одобрен 6f1c2b0e9a4d, сейчас 9b7a10c3f25e); одобрите: mcprig approve --skill --set main sk-a/shared
```

Only the changed skill is held: its neighbours on the same server keep working.
A manifest that returns to the approved hash clears `seen` on its own, so
rolling a server back needs no approval. The refusal names the set when the set
process knows it (`MCPRIG_SET`, which the panel always sets).

The second approval is a person's, from the panel's **Skills** tab — a table of
downstream skills with an **approve** button on the changed row — or from the
CLI:

```bash
mcprig approve --set main --skill sk-a/shared   # one skill
mcprig approve --set main --skill --all         # every changed skill
```

Either way the record is written with `approvedBy: "panel"` and survives a set
restart.

Own skills are not quarantined: the embedded tree changes with the binary and a
data-dir skill with a file edit the operator makes, so neither is a rug pull.
The record belongs to one set: two sets exposing the same server approve it
independently.

Quarantine stops an approved skill from being replaced in place; it does not
vouch for a skill seen for the first time. A new skill — added, renamed (a new
name is a new URI and a new key), or arriving with the first list — is approved
automatically. Review the list before enabling `expose: ["skills"]` on a server
you do not control, and treat an approval as a statement about a manifest hash,
not about content a person has read.

The record is a file in the set's data directory, so a downstream that can write
there can approve itself. Remote servers and stdio servers under `bwrap` (the
`untrusted` tag) cannot; an unsandboxed local stdio server runs as the same user
and may edit `skills.lock.json` directly, and then the quarantine guards against
accidental change rather than against a hostile one.

A hand-run `mcprig serve --config …` without `MCPRIG_DATA_DIR` keeps no record
— the lock path is empty — so every downstream skill is accepted as it arrives,
the same rule as for tools
([meta-tools.md](meta-tools.md#descriptor-quarantine)).

A `skills.lock.json` that does not parse, or cannot be written, is not read as
a blank slate: the set leaves the file as it is and refuses every downstream
skill while the record is unknown —

```text
🚫 Карантин неизвестен: skills.lock.json (skills.lock.json не разобран: …) — скилл sk-a/shared отклонён
```

— until the file is repaired or removed. A missing file is a normal start: the
first manifest seen is approved. A failed write refuses the same way, because
the approval just made cannot be recorded. The set log carries one line per
affected server with the underlying error.

### Limits and trust

A downstream manifest passes the same name, description, resource-count,
total-size, digest-format and path checks as an own skill: 1..512 resources, at
most 16 MiB in total, a `sha256:` digest of 64 lowercase hex digits, a
description of 1..1024 runes, and every resource URI inside the skill directory
— an empty, absolute, non-clean or `..`-climbing path is refused. These checks
run on the manifest when the skill is listed; the bytes are checked against the
manifest on every read. A duplicate skill name from one server keeps the first.
The aggregate is bounded too: one server contributes at most 1024 skills to a
list and the set at most 8192, `_meta.skills` names at most 64 individual
refusals, and every cut leaves one skip marker. Reasons that came from a server
are masked against the set's configured secrets before they reach `_meta` or
the log.

The sandbox is unchanged: a downstream still runs under the isolation its
`sandbox` block gives it, and aggregation adds no new way to reach its files.

**Trust.** A changed downstream manifest is held by the quarantine above until a
person approves it; the first sighting of a skill is still approved
automatically, so `expose: ["skills"]` decides which servers may address the
agent at all. Secret-scan refuses rather than masks: a skill whose description
or files contain a configured secret is not served at all. The transport reads
one HTTP response whole, so a hostile HTTP downstream can still exhaust the set
with an oversized answer; for servers you do not control prefer stdio, whose
frames are capped.

## Client configuration

Nothing is configured on the mcprig side: skills are served as soon as the
`io.modelcontextprotocol/skills` extension is on the wire, and connection
pooling is a client-side optimisation that does not involve the set.

### opencode

opencode hides MCP skills behind a flag: set `experimental.mcp_skills: true`
in its config. Without the flag the extension is ignored. With the MCP entry
named `mcprig`, the skill is registered as `mcprig:mcprig-usage`; opencode reads
its files through `resources/read` and strips the frontmatter before the body
reaches the model.

The MCP entry named `mcprig` must be location-bound: `"pool": false`, or the
`pool` field left out. A pooled connection is shared and carries no location
(the connection log has no `directory` or `connectionID`), and the
`opencode.mcp.skill` plugin registers MCP skills only for a location-bound
connection. With `pool: true` the server connects and answers `skills/list`,
but `mcprig:<skill>` never reaches the skill registry.

After changing these settings, reload the location or restart the client:
registration happens when the connection is established.

To check, confirm `mcprig:mcprig-usage` (or `mcprig:<name>`) is in the skill
registry and that the client's skill tool loads the skill body. If either
fails, recheck the flag and `pool`.

## Validation and limits

The embedded tree is read once, when the server is built; the set's data
directory is read at start and again on every reload. Only direct
subdirectories are skills; a directory without `SKILL.md` is skipped. A skill
that fails a check is left out of `skills/list`, and the reason goes to the log
as `skill not served: <reason>` — never dropped silently. A downstream manifest
is checked by the same name, description and resource rules when it is listed;
its bytes are verified at read time instead
([Downstream servers](#downstream-servers)).

| check | rule |
| --- | --- |
| name | matches `^[a-z0-9-]{1,64}$` and equals the directory name |
| description | 1..1024 runes |
| resource count | 1..512 files |
| total size | at most 16 MiB (16777216 bytes) |
| digest | `sha256:` plus 64 lowercase hex digits |
| resource URI | under the skill's `skill://mcprig/<name>/` (own) or `skill://mcprig/<server>/<name>/` (downstream) directory, a clean relative path, no `..`, no backslashes, unique |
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

- Downstream aggregation is opt-in per server (`expose: ["skills"]`) and needs
  the server to declare the extension; a changed downstream manifest is held
  until a person approves it — from the panel's **Skills** tab or with
  `mcprig approve --skill`
  ([Quarantine and approval](#quarantine-and-approval)).
- There is no panel page, upload or CLI command that edits a skill: a data-dir
  skill changes with a file edit plus a reload, the embedded tree only with a
  new binary.
- Skills are not meta-tools: they do not appear in `tools/list`. A client
  without the extension still sees the meta-tools unchanged, and the routing
  guide in their descriptions is unchanged.
- The only content served is the embedded tree, the set's skills directory, and
  the manifests and bytes of admitted downstream servers; a client cannot ask
  for a path outside those `<name>/` directories.

## See also

- [meta-tools.md](meta-tools.md) — the tools a client sees, with or without the
  extension.
- [architecture.md](architecture.md) — how the processes fit together.
