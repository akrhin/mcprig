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
server ([Downstream servers](#downstream-servers)). The panel's **Skills** tab
creates and edits data-dir skills; the embedded tree and `skills-downstream/`
are read-only.

## What a client sees

A client that supports the extension finds it in `server/discover`:

```json
{
  "capabilities": {
    "resources": {},
    "tools": {},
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
downstream's. A downstream entry also carries `_meta.origin`: `live` for the
owner's answer, `copy` when it came from the approved copy
([Approved copies](#approved-copies)). An own skill has no `_meta.origin`.

On protocol version 2026-07-28 and later both methods answer with
`resultType: "complete"` and the same cache directives: `ttlMs: 60000`,
`cacheScope: "public"`. Earlier protocol versions have no result type and no
cache hints; mcprig does not add them there.

### Implementation

The wire types and method handlers come from the MCP Go SDK's
`extensions/skills` package: the set serves skills with `skills.AddHandlers`,
and a downstream server is read through `skills.AddMethods`, the SDK's
`skills.ListSkillsResult`/`skills.Skill` types and `skills.Get`. mcprig keeps
its own per-entry admission on top (namespace, secret, permission, digest and
size), so one bad entry is skipped with a reason instead of failing the whole
page, and the documented "first duplicate wins" stays in force.

The package is not in a tagged SDK release yet, so `go.mod` pins the
pseudo-version `v1.9.1-0.20261127104346-48c1dd0dd3b1` (commit `48c1dd0`). Moving
to the tagged release changes the pin only; the protocol shape above is the one
both speak.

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
| `skills.dir` | `skills` | a subdirectory of the set directory: relative, clean and non-empty — not `.` or `..`, not starting with `../`, no `\`, no NUL byte, at most 4096 bytes, and no first component `skills-downstream` or `skills.lock.json`; an absolute path is refused |

The directory is `<dataDir>/sets/<id>/<skills.dir>`, where `<dataDir>` holds the
set's `servers.json`; the default is `<dataDir>/sets/<id>/skills`. Every direct
subdirectory carrying a `SKILL.md` is a skill, and the checks below apply to it
unchanged. A missing directory is not an error for the set: it means no data-dir
skills and the embedded tree is served alone. The panel shows an empty table and
`dir: 0`.

The set process reads the directory at start. A reload — SIGHUP, which the panel
sends when it applies a config change — re-reads it and swaps the served set
without restarting the process: a skill added, changed or removed on disk is
served, dropped or updated on the next reload. A data-dir skill that reuses an
embedded name replaces it (the replacement is logged). The answer stays sorted
by name.

The rules above are the one set-level validator (`config.SetSkillsDirProblem`):
the registry, the set loader and the panel apply the same checks, so a
hand-written config cannot pass what the panel refuses. A data-dir skill that
fails a check is not served: the reason goes to the set's log as
`skill not served: <reason>` and the panel lists that skill with its error. The
other skills of the directory are still served. The same holds for a
`skills.dir` that would leave the set directory when it comes from a
hand-written `servers.json`: the directory is dropped, the refusal is logged,
and the set keeps serving the embedded tree. The panel refuses such a value on
write instead (400). When a `registry.json` loaded at panel start carries an
invalid `skills.dir`, `Dir` is cleared (the block is kept if `enabled` is set,
e.g. `enabled: false`; otherwise dropped) and the set falls back to the default
`skills` directory; the reason is recorded in the load's `Dropped` list and
logged at Error.

The panel shows the inventory on the set's **Skills** tab — the embedded skills,
the data directory and the skills its servers contribute together, each row with
an origin badge (`embedded`, `data dir`, or `dir: <server>` / `extension:
<server>` for a quarantine record) — plus the **serve data-dir skills** toggle
and six counters: `embedded`, `data dir`, `server`, `downstream`, `pending` and
`approved`. An embedded row is read-only; a data-dir row has **edit** and
**delete** actions, and **new skill** opens the editor. The quarantine table
below lists one row per `server/skill` with the source badge, a **Digest**
column — the short manifest hash, the full approved and seen hashes in its
tooltip — and an **approve** button on a changed row; **approve all** appears
while any row is pending.

The editor writes `<dataDir>/sets/<id>/<skills.dir>/<name>/` only: `name`,
`description`, the `SKILL.md` body and resources as path plus base64 bytes.
`SKILL.md` is built from the first three fields and every listed resource is
written as a file; a save replaces the whole resource set, so a file no longer
listed is removed. The name is the directory and cannot change after a create.
Saving passes the same checks as the loader — 1–64 lowercase Unicode letters, numbers or non-consecutive hyphens, with no leading or trailing hyphen, a description
of 1..1024 runes, at most 512 files including `SKILL.md`, at most 16 MiB in
total, and a relative clean resource path inside the skill directory. The
generated `SKILL.md` size is checked before any resource is decoded, so an
oversized document is refused even with no resources. The
request body is capped at 32 MiB because base64 inflates 16 MiB. `approve` is
reserved by the approval route and cannot be a skill name. Creating an existing
name is a conflict (409), editing or deleting an absent one is not found (404).
A mutation that loses the race with set deletion answers `404` and does not
recreate the set directory; a missing set directory and a missing skills
directory are different `404` messages (`каталог набора <id> не найден` and
`каталог скиллов <dir> не найден`).
A path that would leave the set directory through a symlink is refused (409),
and reading a skill for editing applies the same 512-file and 16 MiB limits
(409). A save whose resource paths cannot coexist with the existing skill tree
(a new `a/b` under an existing file `a`, or a file where a directory already
stands) is refused before anything is written with `409` and an explanatory
message, while the same conflict inside the new set itself is `400`; the old
files stay intact. A running set is reloaded with SIGHUP and applies the change without a
restart; a stopped set picks it up on its next start.

A save is not a cross-file transaction: files are written one at a time through
an `os.Root`-confined temporary file and rename, with `SKILL.md` last. An interrupted save therefore leaves the
previous manifest in place but can leave a mix of old and new resource files,
which the next save repairs. Embedded skills and `skills-downstream/` are never
written; creating a data-dir skill with an embedded name is a new record that
overrides the embedded one, not an edit of it.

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
consist of 1–64 lowercase Unicode letters, numbers or non-consecutive hyphens, with no leading or trailing hyphen, and be the path segment before `SKILL.md` in the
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
server only. A server that still returns a cursor after 20 pages lands in
`_meta.skills.skipped` with the reason `more than 20 pages skills/list: rest not
listed`; `skills/get` for a skill past page 20 fails with an incompleteness
error (`скиллы <server>: больше 20 страниц skills/list — манифест "<name>" не
найден, список неполон`) instead of `unknown skill`. A reconnect during the
listing starts it again from an empty list, so entries are not duplicated. On protocol 2026-07-28 and later the answer carries
`resultType: "complete"`, `skills`, `ttlMs: 60000`, `cacheScope: "public"`;
earlier versions omit the result type and cache hints. Own skills come first, then downstream
entries sorted by URI. There is no cache and no routing table on disk, so a
changed downstream manifest is seen on the next request — and the last approved
copy is served there until a person approves the new one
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
drawer shows. A manifest whose description repeats an explicit server secret is
skipped with a reason. One failing server never hides another.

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
5. scans the returned bytes: a configured secret under an explicit name — the
   header `Authorization`, or a name containing `TOKEN`, `KEY`, `SECRET` or
   `PASSWORD` — refuses the read when it appears in text. Any other configured
   value is masked out of text; a binary `blob` that contains any configured
   value is refused, because a mask cannot be applied to bytes;
6. returns the owner's bytes under `contents[].uri` as the namespaced URI and
   keeps the MIME type: text is masked, a blob is unchanged byte-for-byte. The
   `digest` and `size` in the manifest still describe the owner's raw bytes, so
   a client verifies against the owner, not against a masked answer. On
   protocol 2026-07-28 and later the response carries `ttlMs: 60000`,
   `cacheScope: "public"`.

Step 2, and the same step of `skills/get`, also applies the quarantine: a
manifest whose hash is not the approved one has no bytes requested from the
owner. The last approved copy is served instead when one exists
([Approved copies](#approved-copies)); without a copy the request fails with
the quarantine reason.

### Quarantine and approval

A downstream skill is an instruction to the agent, so a changed manifest waits
for a person. The record lives in `<dataDir>/sets/<id>/skills.lock.json`, next
to `tools.lock.json`; it is keyed `server/skill` and holds one entry per
recorded skill:

```json
{"version": 2, "skills": {
  "sk-a/find-widget": {"hash": "6f1c2b0e9a4d…", "hashVersion": 2, "approvedAt": "2026-11-30T10:15:00Z", "approvedBy": "auto"},
  "sk-a/shared": {"hash": "6f1c2b0e9a4d…", "hashVersion": 2, "seen": "9b7a10c3f25e…", "approvedAt": "2026-11-28T09:00:00Z", "approvedBy": "panel"}
}}
```

The hash is sha256 over the canonical manifest — `uri`, the whole frontmatter
(every field, keys sorted) and every resource's `uri`, `digest` and `size`, with
the resource list sorted by URI. A server may reorder its files without tripping
the check; changing a file changes its digest, and the hash with it. Any
frontmatter field is part of the instruction to the agent, so editing any of
them — not only `name` or `description` — needs a new approval.

`version` names the lock format; `hashVersion` on an entry names the canonical
hash it stores. A lock written by an older release has neither: it is read as
before, and when such a skill first appears the proxy checks the old hash
against the manifest. When the manifest's frontmatter carries nothing besides
`name` and `description`, it rewrites the entry with the current hash and
`hashVersion: 2`, and keeps the approval (`approvedAt` and `approvedBy`) — no
`pending` is raised. An entry that already records a pending change is not
migrated itself: it stays waiting for a person. The old hash covered only
`name`, `description` and the resources; another field was never stored, so a
manifest with one — `allowed-tools`, for example — goes to `pending` instead:
nobody approved that field, and 0.9.5 requires an approval for every new
frontmatter field. An old entry whose hash
does not match the manifest is held as changed, as before; entries that have not
appeared since the upgrade stay as they are until the skill appears.

The first time a set sees a skill the proxy approves that manifest itself
(`approvedBy: "auto"`), serves it, and writes a copy of it
([Approved copies](#approved-copies)). When the manifest later differs, the new
hash lands in `seen` and the new content is not served while the last approved
copy stays in the list:

- `skills/list` keeps the approved copy in `skills` and puts the reason
  (`обновление ждёт одобрения; …`) into `_meta.skills.skipped`
  ([Listing](#listing));
- `skills/get` and `resources/read` answer from the approved copy; no byte of
  the new manifest is requested from the owner.

```text
🚫 Скилл изменился и заблокирован карантином: sk-a/shared (одобрен 6f1c2b0e9a4d, сейчас 9b7a10c3f25e). Требуется одобрение оператором в панели управления или владельцем хоста — агенту не следует одобрять скилл самостоятельно через shell.
```

Only the changed skill is held: its neighbours on the same server keep working.
Without an approved copy yet, the same reason is what `skills/get` and
`resources/read` return. A manifest that returns to the approved hash clears
`seen` on its own, so rolling a server back needs no approval. The MCP refusal
names the server, the skill and both short hashes and asks for an operator or
the host owner; it carries no shell command.

The second approval is a person's, from the panel's **Skills** tab — a table of
downstream skills with an **approve** button on the changed row — or from the
CLI:

```bash
mcprig approve --set main --skill sk-a/shared   # one skill
mcprig approve --set main --skill --all         # every changed skill
```

Either way the record is written with `approvedBy: "panel"` and survives a set
restart. Approval through `POST /api/sets/<id>/skills/approve` writes the
record and reloads a running set synchronously within a 10 s budget
(`approveReloadBudget` = the 3 s `reloadBudget` + 7 s for the set lock and the
configuration writes): the answer is `200` with `{"approved":[…]}` and, when
the reload did not apply, an additional scrubbed `reloadError` with a hint to
reload the set (`POST /api/sets/<id>/reload` or **Restart**); a repeated
approval of the same hash is `409`, `{"all":true}` approves every changed
skill, and a recorded approval without a reload is applied by reloading or
restarting the set. The quarantine text in MCP answers (tool calls, `skills/get`,
`resources/read`) asks the agent to turn to an operator to approve in the panel
or by the host owner instead of naming a shell command; the panel and CLI keep
showing `mcprig approve`.

### Approved copies

An approval, the first automatic one included, materializes the manifest and its
files under `<dataDir>/sets/<id>/skills-downstream/<server>/<name>/`, with a
marker `<server>/<name>.mcprig.json` next to the directory. The marker records
the approved hash and is written last, so an interrupted write is never served.
A file that was renamed into place but failed its directory fsync counts as
written: the copy completes and logs a durability warning instead of rolling
back; a committed restore during rollback logs the warning and keeps the
restored file.
The copy is what a client keeps getting when the live version is not available:

- a changed manifest: the copy is served while the new content waits for
  approval ([Quarantine and approval](#quarantine-and-approval));
- a disabled, broken or unreachable upstream: `skills/list`, `skills/get` and
  `resources/read` answer from the copy. A skill that a live upstream no longer
  lists is not replaced by its copy — the list omits it too;
- a return to the approved hash: the live manifest is served again; the copy
  stays on disk.

A copy carries no trust of its own: it is served only while its marker matches
the hash in `skills.lock.json`, and the copy never approves anything. A
`skills.lock.json` that does not parse or cannot be written serves no copy
(fail-closed), just as it refuses live skills. A set without a copy yet — data
written before this version — behaves as before: live only, and the copy appears
on the next successful list, get or read.

Copies live under `skills-downstream/` and are never mixed with the operator's
`skills/` directory; embedded skills are never copied out. Removing a server
from the set removes its whole `skills-downstream/<server>` namespace; removing a
skill while its upstream is live keeps the copy, because the approval was a
person's. A copy is checked for secrets like a live read
([Reading a skill file](#reading-a-skill-file)).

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
skill while the record is unknown — and serves no approved copy either —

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
agent at all. The approved copy served meanwhile does not extend that trust: it
is byte-verified against the approved hash and never approves anything.
Secret scanning refuses an explicit secret rather than masking it — the header
`Authorization`, or a name containing `TOKEN`, `KEY`, `SECRET` or `PASSWORD`: a
description repeating one skips the skill, and a text file containing one
refuses that read. Any other configured value is masked out of text and
descriptions; a binary blob containing any configured value is refused, because
it cannot be masked. The transport reads one HTTP response whole, so a hostile
HTTP downstream can still exhaust the set with an oversized answer; for servers
you do not control prefer stdio, whose frames are capped.

## Server skills from a directory (`skillsDir`)

A server that ships skill files in its package but does not implement the skills
extension can still contribute them. Point the server's `skillsDir` at the
directory and mcprig reads the files from disk itself, with no session, process
or network call to that server. Its skills join `skills/list` under the usual
namespace `skill://mcprig/<server>/<name>/…`, with the same quarantine, approved
copies, permissions and limits as a skill served by the extension. A server
that only has `skillsDir` still counts as a skill carrier in the `notExposed`
refusal hint, which then points at `read_resource` by `skill://` URI.

### Configuring the directory

`skillsDir` is a server field. It takes either an absolute path or a clean
relative path resolved against the set's data directory. `${VAR}` is expanded by
the same resolver as `env` and `headers`; a `{file:…}` reference is refused,
because this is a path, not a secret. A literal absolute path is checked when
the server is saved through the API: it must exist, be a directory and be
readable, and the API answers 400 before the record is written. A relative path
and `${VAR}` wait for the set load, because only there are the base directory
and the value known (one server can join several sets): the load checks the
format, the `${VAR}` expansion and the forbidden subtrees, while whether such a
directory exists still surfaces only on read, in `_meta.skills.errors`. A saved
path is checked again on every later save of the server, so a directory that has
disappeared must be cleared (`skillsDir: null`) or repointed before any other
field is changed. These are refused as a config error:

- a NUL byte, a backslash, or a path longer than 4096 bytes;
- a relative path containing `..`, or one that is not clean (`./`, doubled or
  trailing slashes);
- the set's own directory, an ancestor of it, `<setDir>/skills-downstream`, or
  `<setDir>/skills.lock.json` — resolved through symlinks, so a link cannot
  point the reader at the set's copies or lock and let it approve itself.

The forbidden-tree check runs again on every read: a `skillsDir` that is, or
points through, a symlink is resolved and re-checked, because the link can be
retargeted after the config is loaded. The directory is only ever read; mcprig
never writes a file of the server's package.

### Two layouts

`skillsDir` may use either layout, detected by what is there:

- **a parent of skills** — `SKILL.md` in each direct subdirectory: one skill per
  subdirectory, name = directory = `frontmatter.name`;
- **a single skill** — `SKILL.md` directly in `skillsDir`: one skill, named by
  its `frontmatter.name`; the directory name is ignored.

The second layout is for packages whose directory is not named after the skill
(for example `assets/skill/` with `name: designer-skill`). The checks below are
the same for both, and every served URI carries the skill name, not the
directory name.

### Admission and isolation

A `skillsDir` needs no `expose` entry: the directory itself is the admission.
The same per-client rate limit as the extension path applies. A skill directory
is read through an `os.Root` confined to that directory, so a resource symlink
cannot reach a sibling or a parent; an escaping link is left out of the
manifest. A symlinked subdirectory is not treated as a skill — only real
subdirectories are. `skillsDir` itself may be a symlink; its target is resolved
and checked against the forbidden tree.

A missing or unreadable directory is the server's error, reported in
`_meta.skills.errors[<server>]`, not "no skills": the operator named a path and
its disappearance must be visible. An empty directory simply contributes no
skills. A broken `SKILL.md` skips only that skill, with a reason in
`_meta.skills.skipped`; its neighbours are still served.

### Quarantine and copies

A directory skill is quarantined exactly like an extension skill, under the key
`<server>/<name>` in `<dataDir>/sets/<id>/skills.lock.json`:

- the first sighting is approved automatically (`approvedBy: "auto"`) and
  copied;
- a changed manifest lands in `seen`, the skill reads `pending`, and the new
  content is not served while the last approved copy stays in `skills/list` and
  answers `skills/get` and `resources/read`;
- the same approval applies: the panel's **Skills** tab or
  `mcprig approve --set <set> --skill <server>/<name>`;
- a manifest returned to the approved hash clears `seen` on its own;
- a `skills.lock.json` that does not parse or cannot be written refuses every
  directory skill (fail-closed) and serves no copy either.

A disabled, broken or otherwise unusable server is not scanned, but its
approved copies are still served — the files came from disk, so they outlive the
server being down. A server removed from the set has its whole
`skills-downstream/<server>` namespace removed.

### Priority between sources

`skillsDir` and `expose: ["skills"]` may be set together. Which one is served is
chosen by `skillsPriority`:

| value | served |
| --- | --- |
| `extension` (default, empty) | the server's own skills over the extension |
| `dir` | the files in `skillsDir` |

The losing source is neither read nor listed — there is no merge. The list
carries exactly one server-level `_meta.skills.skipped` entry with the reason
`source ignored by priority`, not one per skill. Changing `skillsPriority`
switches the served manifest; if its hash differs, the skill goes to
`seen`/`pending` and the last approved copy keeps being served until a person
approves the other source.

### Reading and change notices

`resources/read` for `skill://mcprig/<server>/<name>/…` serves bytes read from
disk, with no downstream session. The bytes are re-read and compared with the
manifest's `digest` and `size` on every read; a mismatch is refused and the next
`skills/list` sends the changed manifest to quarantine. The `skill:<name>`
permission (per server, global, or key profile) gates a directory skill the same
way as an extension one, and secrets are scanned the same way: an explicit
secret in the frontmatter skips the skill, text is masked, and a binary blob
containing a configured value is refused.

The skills server advertises `ListChanged`. `notifications/resources/list_changed`
is sent only when the visible skills snapshot actually changed: own resource
changes are notified once by the SDK, a reload that changes nothing is silent,
and a change to downstream skills, quarantine verdicts, skill-server config,
permissions, profiles, key profiles or secrets sends the manual notification.
`skills/list` builds its fingerprints from the directory listing it already
performed and does not walk the trees a second time; list and reload
observations are ordered under `skillsMu` so a concurrent `skills/list` does not
produce a spurious notification. `skills/list` pages at the SDK default of 1000
entries and returns `nextCursor` when more follow; a page is never a partial
list presented as complete.

### Limits

A directory skill passes the same gates as an own or extension skill: a name of
1..64 lowercase Unicode letters, numbers or non-consecutive hyphens with no
leading or trailing hyphen; a description of 1..1024 runes; 1..512 files
including `SKILL.md`; at most 16 MiB in total; a `sha256:` digest of 64 lowercase
hex digits; and every resource path clean, relative and inside the skill
directory. The aggregate is bounded too: 1024 skills per server and 8192 per set,
at most 64 individual refusals named in `_meta.skills`, and one skip marker for
each cut. Approved copies share one budget of 64 MiB for the whole set, and a
copy that does not fit is not written.

### Package paths and removal

An `npx`/`uvx` cache path such as `~/.npm/_npx/<hash>/…` is unstable: updating
the package changes the hash and the directory can disappear under the set. For
a package-installed server point `skillsDir` at a stable unpacked copy or a
symlink you control, not at the cache.

Removing a server from the set removes its copies and stops it from serving
skills; the directory on disk is left untouched, because mcprig only read it.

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
| name | 1–64 lowercase Unicode letters, numbers or non-consecutive hyphens, with no leading or trailing hyphen; equals the directory name |
| description | 1..1024 runes |
| resource count | 1..512 files |
| total size | at most 16 MiB (16777216 bytes) |
| digest | `sha256:` plus 64 lowercase hex digits |
| resource URI | under the skill's `skill://mcprig/<name>/` (own) or `skill://mcprig/<server>/<name>/` (downstream) directory, a clean relative path, no `..`, no backslashes, unique |
| `SKILL.md` | present in the directory, listed in `resources`, and valid UTF-8 |
| `SKILL.md` digest and size | match the bytes actually served (embedded or on disk) |
| frontmatter | opens with `---`, closes with `---` on its own line, parses as a YAML mapping (block scalars, nesting, quotes, typed scalars), and equals the manifest; a value containing `": "` must be quoted |

## Bytes on the wire

`resources/read` returns the bytes that were read — embedded, or from the set's
data directory. For an own skill nothing is scrubbed, normalized or truncated on
the way out, and the `digest` and `size` in the manifest are computed from those
same bytes, so a client can verify them. A downstream text resource is masked
against the server's configured values (an explicit secret refuses the read); a
binary `blob` is returned unchanged, because a byte replacement would corrupt it.
The manifest's `digest` and `size` always describe the owner's raw bytes, so a
client verifies them against the owner rather than re-hashing the masked answer.
Text is sent as a text resource when the bytes are valid UTF-8; a file that is
not valid UTF-8 is sent as a base64 `blob`, so binary files survive unchanged.
`SKILL.md` itself must be valid UTF-8 — a client parses it as text — and a skill
whose `SKILL.md` is not is not served at all.

The MIME type comes from the extension: `.md` is `text/markdown`, other known
extensions get their registered type (`image/png`, `application/pdf`, …), and an
unknown extension falls back to content detection for binary files and
`text/plain` for text.

## Boundaries

- Downstream aggregation is opt-in per server (`expose: ["skills"]`) and needs
  the server to declare the extension; a changed downstream manifest is not
  served until a person approves it, while the last approved copy stays
  available — from the panel's **Skills** tab or with `mcprig approve --skill`
  ([Quarantine and approval](#quarantine-and-approval)).
- The panel and its API edit only a set's data-dir skills: create, edit and
  delete write `<dataDir>/sets/<id>/<skills.dir>/`; the embedded tree changes
  only with a new binary, and `skills-downstream/` is not editable there. A file
  edit on disk plus a reload still works.
- Skills are not meta-tools: they do not appear in `tools/list`. A client
  without the extension still sees the meta-tools unchanged, and the routing
  guide in their descriptions is unchanged.
- The only content served is the embedded tree, the set's skills directory, the
  approved copies under `skills-downstream/`, and the manifests and bytes of
  admitted downstream servers; a client cannot ask for a path outside those
  `<name>/` directories.

## See also

- [meta-tools.md](meta-tools.md) — the tools a client sees, with or without the
  extension.
- [architecture.md](architecture.md) — how the processes fit together.
