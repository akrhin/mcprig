# skills-extension Specification

## Purpose

Defines the skills a set serves to a client through the MCP extension
`io.modelcontextprotocol/skills`: the capability and methods, the URI space of
own and downstream skills, the manifest and per-skill limits, the four sources
and the priority between them, `skillsDir` and its two layouts, the downstream
quarantine and its approved copies in `skills.lock.json`, permissions, secret
scanning, pagination and the aggregate caps. The `servers.json` fields that
select a source (`skills`, `expose`, `skillsDir`, `skillsPriority`) are defined
in `config-format`; the panel's inventory, editor and approve routes are listed
in `panel-control-plane`.

## Requirements

### Requirement: Extension capability

A set SHALL declare the MCP extension `io.modelcontextprotocol/skills` in its
`server/discover` result with `directoryRead: false`, telling the client not to
seek a directory listing. The extension MUST add `skills/list` and `skills/get`;
skill files MUST be read through the standard `resources/read`.

#### Scenario: A capable client discovers the extension

- **WHEN** a client sends `server/discover`
- **THEN** the answer carries `extensions["io.modelcontextprotocol/skills"]` with `directoryRead: false`

### Requirement: Extension cache hints

On protocol `2026-07-28` and later, `skills/list` and `skills/get` MUST answer
with `resultType: "complete"` and the cache hints `ttlMs: 60000`,
`cacheScope: "public"`. Earlier protocol versions MUST omit the result type and
the cache hints.

#### Scenario: Older protocols get no cache hints

- **WHEN** a client on a protocol older than `2026-07-28` calls `skills/list`
- **THEN** the answer has no `resultType`, `ttlMs` or `cacheScope`

### Requirement: URI space

An own skill SHALL be addressed as `skill://mcprig/<name>/SKILL.md`; its files
as `skill://mcprig/<name>/<path relative to the skill directory>`. A downstream
skill MUST carry one extra segment: `skill://mcprig/<server>/<name>/SKILL.md`,
and the extra segment MUST remain even when the downstream server itself is
named `mcprig`, so it cannot shadow an own skill.

#### Scenario: Own and downstream names never collide

- **WHEN** a downstream server named `mcprig` exposes a skill `usage`
- **THEN** its address is `skill://mcprig/mcprig/usage/SKILL.md` and the own `skill://mcprig/usage/SKILL.md` stays separate

#### Scenario: Two servers may share a name

- **WHEN** two servers each expose a skill called `shared`
- **THEN** each is addressed through its own server segment

### Requirement: URI collisions and unknown URIs

When an own file and a downstream address have the same shape, the registered
own file MUST win. An unknown own-skill URI MUST answer the protocol's
invalid-params error `unknown skill: <uri>`. A downstream URI whose last segment
is not `SKILL.md` MUST fail with `unknown skill "<uri>"`. `<server>` MUST not
contain `/` or `\`; `<name>` MUST be the path segment before `SKILL.md`.

#### Scenario: An unknown own skill is invalid params

- **WHEN** a client asks `skills/get` for `skill://mcprig/nope/SKILL.md`
- **THEN** the answer is an invalid-params error reading `unknown skill: skill://mcprig/nope/SKILL.md`

#### Scenario: A downstream file URI outside SKILL.md is quoted

- **WHEN** a client asks `skills/get` for `skill://mcprig/serena/nope/notes.txt`
- **THEN** the error reads `unknown skill "skill://mcprig/serena/nope/notes.txt"`

### Requirement: Unknown downstream skill name

A downstream skill name the live server does not list MUST fail with
`скилл "<name>" не найден у сервера <server>: скилл не объявлен у сервера`, and
MUST NOT fall back to an approved copy.

#### Scenario: A missing name is not found upstream

- **WHEN** a client asks for a skill name a live, admitted server does not list
- **THEN** the error names the skill and the server and no copy is served

### Requirement: Manifest shape

`skills/list` SHALL answer manifests with the `SKILL.md` URI, the frontmatter
`name` and a one-line `description`, and one resource per file of the skill
directory. A resource MUST carry its namespaced URI, a digest of the form
`sha256:` plus 64 lowercase hex digits, and its size in bytes. The digest and
size MUST describe the owner's raw bytes, not a masked answer.

#### Scenario: Every file is a resource

- **WHEN** a skill directory holds `SKILL.md` and `notes.txt`
- **THEN** the manifest lists both with their digests and sizes

### Requirement: Per-skill limits

A skill name MUST be 1..64 lowercase Unicode letters, numbers or non-consecutive
hyphens, with no leading or trailing hyphen. A description MUST be 1..1024
runes. A skill MUST have 1..512 files including `SKILL.md` and MUST total at most
16 MiB. Every resource path MUST be relative and clean: no empty, absolute, `.`,
`..`, backslash, query or fragment segment. An entry that fails a limit MUST be
skipped with a reason, and its neighbours MUST still be served.

#### Scenario: A bad name is skipped, not fatal

- **WHEN** a manifest names a skill `Bad_Name`
- **THEN** that skill is skipped with a reason and the rest of the list is served

#### Scenario: Too large is refused

- **WHEN** a skill totals more than 16 MiB
- **THEN** it is refused with the resource-total reason

#### Scenario: A climbing path is refused

- **WHEN** a resource URI carries `../outside`
- **THEN** the skill is refused

#### Scenario: An oversized document is refused before resources

- **WHEN** a skill editor save has a `SKILL.md` over 16 MiB with no resources
- **THEN** the save is refused before decoding any resource

#### Scenario: A file-directory conflict is refused before writing

- **WHEN** a save replaces resource `a` with `a/b` under an existing file, or a directory with a file
- **THEN** the save answers `409` before any write and the existing files stay intact

### Requirement: Sources

A set SHALL take skills from four sources: the embedded tree compiled into the
binary, the set's data directory, a downstream server admitted with
`expose: ["skills"]` that declares the extension, and a downstream server's
`skillsDir`. A data-dir skill with an embedded name MUST replace it; other names
are added. `skillsDir` needs no `expose` entry: the directory itself is the
admission.

#### Scenario: Directory replaces embedded

- **WHEN** the data directory contains `SKILL.md` for a name the embedded tree already serves
- **THEN** the data-dir skill is served and the embedded one is shadowed

### Requirement: Source priority

When a server configures both `skillsDir` and `expose: ["skills"]`,
`skillsPriority` MUST pick exactly one source — `extension` by default, or
`dir`. The losing source MUST NOT be read, dialed or listed, and the list MUST
carry exactly one server-level skip entry with the reason
`source ignored by priority`. A changed `skillsPriority` that yields a different
manifest MUST go through quarantine like any other change.

#### Scenario: Priority picks one source

- **WHEN** a server has both sources and `skillsPriority: "dir"`
- **THEN** only the files in `skillsDir` are served and the extension is not dialed

#### Scenario: The losing source is one skip

- **WHEN** the priority ignores a source
- **THEN** `_meta.skills.skipped` carries one server-level entry, not one per skill

### Requirement: skillsDir forms

`skillsDir` SHALL be an absolute path or a clean relative path resolved against
the set's data directory. `${VAR}` MUST be expanded by the same resolver as
`env`; a `{file:…}` reference MUST be refused because this is a path. A literal
absolute path MUST exist, be a directory and be readable when the server is
saved; a relative path and `${VAR}` are checked at set load.

#### Scenario: A file reference is not a path

- **WHEN** `skillsDir` is `{file:/run/secret}`
- **THEN** the server is unhealthy with a config error

### Requirement: skillsDir forbidden paths

These MUST be config errors: a NUL byte, a backslash, a path longer than 4096
bytes, a relative path containing `..` or not clean, and the set's own
directory, an ancestor of it, `<setDir>/skills-downstream` or
`<setDir>/skills.lock.json`; a first component `skills-downstream` or
`skills.lock.json` MUST also be refused. The checks MUST be shared with the
set-level `skills.dir` validator (`config.SetSkillsDirProblem`; the server form
`config.SkillsDirProblem` additionally allows an absolute path) so the registry,
the set loader and the panel agree. The forbidden-tree check MUST resolve
symlinks and MUST run again on every read. The directory MUST only be read;
mcprig MUST never write into it.

#### Scenario: The set's own directory is refused

- **WHEN** `skillsDir` resolves to `<setDir>` or an ancestor
- **THEN** the server is unhealthy with a config error

#### Scenario: A retargeted symlink is re-checked

- **WHEN** a `skillsDir` symlink is later pointed at `skills-downstream`
- **THEN** the next read refuses the directory

### Requirement: Two skillsDir layouts

`skillsDir` SHALL support two layouts, chosen by what is present: a parent of
skills, where each direct subdirectory carrying `SKILL.md` is one skill named by
its directory and `frontmatter.name`; or a single skill, where `SKILL.md` sits
directly in `skillsDir` and the directory name is ignored. Served URIs MUST
carry the skill name, never the directory name.

#### Scenario: A single skill

- **WHEN** `skillsDir` is `assets/skill/` and its `SKILL.md` says `name: designer-skill`
- **THEN** one skill `designer-skill` is listed, not `skill`

### Requirement: skillsDir errors and confinement

A missing or unreadable directory MUST be reported in
`_meta.skills.errors[<server>]`, not treated as "no skills". An empty directory
contributes no skills. A broken `SKILL.md` MUST skip only that skill. A
symlinked subdirectory MUST NOT be treated as a skill, and a resource symlink
that escapes the directory MUST be left out of the manifest.

#### Scenario: A missing directory is an error

- **WHEN** `skillsDir` names a directory that does not exist
- **THEN** `_meta.skills.errors` names the server and the reason

#### Scenario: An escaping link is omitted

- **WHEN** a resource is a symlink pointing outside the skill directory
- **THEN** that resource is left out of the manifest

### Requirement: Downstream admission

A downstream server MUST be usable, within its rate limit and allowed the
addressed name `skill:<name>` by `permissions` before a skill is listed or read.
It MUST also declare `io.modelcontextprotocol/skills`; without the extension it
MUST contribute nothing and MUST be named in `_meta.skills.undeclared`.

#### Scenario: No extension means no skills

- **WHEN** an admitted server's `initialize` does not declare the extension
- **THEN** it is named in `_meta.skills.undeclared` and the rest of the set is unaffected

### Requirement: Downstream listing

`skills/list` MUST call the downstream `skills/list` on every request and follow
its `nextCursor` for up to 20 pages. A repeated cursor or a failed server MUST
end that server only, and a refusal of one server MUST NOT hide another. There
MUST be no catalog cache or routing table on disk.

#### Scenario: A broken server does not hide the others

- **WHEN** one downstream fails while another answers
- **THEN** the answer carries the healthy server's skills and the failing server in `_meta.skills.errors`

#### Scenario: Pagination is followed

- **WHEN** a downstream returns a `nextCursor`
- **THEN** the proxy requests the next page, up to 20 pages

### Requirement: Reading a skill file

`resources/read` for a downstream skill SHALL apply the same admission, find the
manifest by name through the owner's `skills/list`, and accept only a resource
URI listed under that skill's directory. It MUST verify the returned bytes
against the manifest's digest and size and refuse a mismatch, a missing item or
an outside resource before returning bytes. The answer MUST keep the MIME type
and the namespaced URI.

#### Scenario: Bytes are verified

- **WHEN** an owner returns bytes that do not match the manifest digest
- **THEN** the read fails and no bytes are returned

#### Scenario: A URI outside the skill is refused

- **WHEN** the requested URI is not listed under the skill's directory
- **THEN** the read is refused

### Requirement: Secret scanning

Skill secret handling has two inventories: `ExplicitSecrets` (values under secret-named `env`/header keys from 4 characters, `Authorization` scheme remainders/full form, and cookie pairs/values from 4 characters) and the wider `Secrets` used for masking (adds random-token forms, URL/DSN/query credentials and resolved ref values; manager `${VAR}`/ref values keep the 8-character floor). `ExplicitSecrets` is a subset of `Secrets` and repeats the same secret-field parsing from `minNamedSecretLen = 4`. A skill whose frontmatter (keys and string values, including nested maps and lists) repeats an explicit secret MUST be refused rather than masked, because the client compares the frontmatter with `SKILL.md` key-for-key: it is skipped in the list with a masked reason and rejected on get, copy and read. Benign configured values under non-secret names (for example `Accept` or `NODE_ENV`) MUST stay verbatim in frontmatter and text; masking a benign value out of a skill is wrong. In a skill text resource, an explicit secret MUST refuse the read; otherwise configured values are masked with `ScrubSecrets` (long values anywhere, 4–7-character values only as whole tokens). In a binary blob, any configured value from the wide inventory MUST refuse the read, because bytes cannot be masked; a clean blob MUST be served byte-for-byte. The digest and size MUST describe the owner's raw bytes, not the masked answer.

#### Scenario: An explicit secret refuses the skill

- **WHEN** a skill's frontmatter (a key or a value) repeats a value under a secret name from 4 characters, or a text resource contains an explicit secret
- **THEN** the skill is skipped/rejected (or the read is refused) with a masked reason instead of returning masked frontmatter or text

#### Scenario: Benign values stay verbatim

- **WHEN** frontmatter or a text resource mentions a configured non-secret header or env value such as `Accept: application/json` or `NODE_ENV=production`
- **THEN** the value stays verbatim without `***`, and the skill is listed and readable

#### Scenario: A blob is refused, not masked

- **WHEN** a binary resource contains a configured secret from the wide inventory, or a clean blob contains none
- **THEN** the read is refused for the leaking blob, and the clean blob is served byte-for-byte with its raw size and digest

### Requirement: Quarantine record and hash

A downstream skill's record SHALL live in `<setDir>/skills.lock.json`, keyed
`server/skill`, with format `version: 2` and a per-entry `hashVersion`. The hash
MUST cover the canonical manifest: its URI, the whole frontmatter with sorted
keys, and every resource's URI, digest and size, sorted by URI. Own and data-dir
skills MUST NOT be quarantined, and the record MUST belong to one set.

#### Scenario: Reordering files does not trip the check

- **WHEN** an owner returns the same resources in another order
- **THEN** the canonical hash is unchanged

### Requirement: First approval and pending

The first sighting of a skill MUST be approved automatically
(`approvedBy: "auto"`) and copied. When the manifest later differs, the new hash
MUST land in `seen`, the skill MUST read `pending`, the new content MUST NOT be
served, and the last approved copy MUST keep answering `skills/list`,
`skills/get` and `resources/read`; only the changed skill is held. A manifest
that returns to the approved hash MUST clear `seen` on its own.

#### Scenario: First sighting is auto-approved

- **WHEN** a set lists a downstream skill for the first time
- **THEN** it is served and its entry carries `approvedBy: "auto"`

#### Scenario: A change waits for a person

- **WHEN** an approved skill's manifest changes
- **THEN** the new hash is recorded in `seen`, the skill reads `pending`, and the approved copy is still served

#### Scenario: Rolling back clears pending

- **WHEN** the manifest returns to the approved hash
- **THEN** `seen` is cleared without an approval

#### Scenario: Only the changed skill is held

- **WHEN** one skill of a server changes
- **THEN** its neighbours on the same server keep being served

### Requirement: Approval by a person

A person's approval — from the panel or
`mcprig approve --set <set> --skill <server>/<name>` — MUST write
`approvedBy: "panel"` and MUST survive a restart. An approval may name one skill
or every changed skill. A running set reloads synchronously within 10 s; the
answer is `200` with `approved` and an optional scrubbed `reloadError`, the CLI
exits `1` on `reloadError`, and a repeated approval is `409`. MCP refusals name
no shell command; the panel and CLI keep `mcprig approve`.

#### Scenario: Approval is durable

- **WHEN** a changed skill is approved and the set restarts
- **THEN** the approved manifest is still in force and `approvedBy` is `panel`

#### Scenario: Approval reloads synchronously and reports refusal

- **WHEN** `POST /api/sets/<id>/skills/approve` approves a changed skill on a running set and the reload is refused or not confirmed within the 10 s `approveReloadBudget` (3 s `reloadBudget` + 7 s for the lock and configuration writes)
- **THEN** the record stays in `skills.lock.json`, the answer is `200` with the recorded `approved` list and a scrubbed `reloadError` with a reload hint (omitted when the reload applied or the set is stopped), `mcprig approve --skill` exits `1` with the message that the approval was written but not applied, and the MCP quarantine refusal asks for an operator in the panel or the host owner without naming `mcprig approve` (while `toollock.SkillMessage`, the panel and the CLI keep the command)

### Requirement: Legacy lock migration

A `skills.lock.json` written before 0.9.5 SHALL be read as before. When
such a skill first appears, the proxy MUST check the old hash against the
manifest and, only when the manifest's frontmatter carries no field beyond
`name` and `description`, rewrite the entry with the current hash and
`hashVersion: 2`, keeping `approvedAt` and `approvedBy` without raising
`pending`.

#### Scenario: A matching old entry migrates silently

- **WHEN** a lock written before 0.9.5 holds an entry whose old hash matches a manifest whose frontmatter has only `name` and `description`
- **THEN** the entry is rewritten to version 2 and no `pending` is raised

### Requirement: Legacy pending and mismatches

A manifest with any frontmatter field outside the old canon — anything but
`name` and `description` — MUST NOT be migrated silently even when the old hash
matches: the old file did not store that field, so a person never approved it,
and the entry MUST record the current hash in `seen` and wait as `pending`. An
entry that already records a pending change MUST NOT be migrated itself and MUST
keep waiting for a person. An old entry whose hash does not match MUST be held
as changed, and entries that have not appeared stay as they are until the skill
appears.

#### Scenario: An unseen field waits for a person

- **WHEN** an old entry's hash matches a manifest that carries `allowed-tools`
- **THEN** the entry stays at the old hash with `seen` set and the skill reads `pending`

#### Scenario: A pending entry keeps waiting

- **WHEN** a legacy entry already records a pending change
- **THEN** it is not migrated and still needs a person

#### Scenario: An old mismatch is changed

- **WHEN** a legacy entry's old hash does not match the manifest
- **THEN** the skill is held as changed

### Requirement: Approved copies

An approval, including the first automatic one, SHALL materialize the manifest
and its files under `<setDir>/skills-downstream/<server>/<name>/`, with a marker
`<server>/<name>.mcprig.json` written last. The copy MUST be served when the live
manifest is changed, and when the upstream is disabled, broken or unreachable;
it MUST NOT be served for a skill the live upstream no longer lists. A copy
file that was renamed into place but failed its directory fsync MUST count as
written: the materialization completes with a logged durability warning and is
not rolled back; a committed restore during rollback MUST log the warning and
keep the restored file.

#### Scenario: A changed skill still answers from its copy

- **WHEN** an approved skill changes and a client reads it before approval
- **THEN** the last approved copy's bytes are served

#### Scenario: A broken upstream falls back to the copy

- **WHEN** a downstream server is unreachable
- **THEN** `skills/list`, `skills/get` and `resources/read` answer from the copy

### Requirement: Copy trust is fail-closed

A copy MUST carry no trust of its own: it MUST be served only while its marker
matches the approved hash in `skills.lock.json`, and it MUST never approve
anything. A lock that does not parse or cannot be written MUST serve no copy and
refuse every live downstream skill.

#### Scenario: A broken lock is fail-closed

- **WHEN** `skills.lock.json` does not parse
- **THEN** no live or copied downstream skill is served

### Requirement: Copy budget and lifecycle

Approved copies MUST share one budget of 64 MiB per set; a copy that does not
fit MUST NOT be written. Removing a server MUST remove its whole
`skills-downstream/<server>` namespace; removing a skill while its upstream is
live MUST keep the copy. Embedded and data-dir skills MUST never be copied, and
a copy MUST be scanned for secrets like a live read.

#### Scenario: The copy budget is bounded

- **WHEN** a set's approved copies would exceed 64 MiB
- **THEN** the copy that does not fit is not written

#### Scenario: Removing a server removes its namespace

- **WHEN** a server leaves the set
- **THEN** its whole copy namespace is removed

### Requirement: Permissions and rate limit

A downstream skill SHALL be gated by the permission `skill:<name>`, resolved
through the server's, the set's global and the key's profile rules; a denied
skill MUST be skipped or refused. The same per-caller rate limit as a tool call
MUST apply to the skills operations, with the caller identity of the
`set-policy` spec; a refused operation MUST be reported and MUST NOT reach the
owner.

#### Scenario: A profile hides a skill

- **WHEN** the calling key's profile denies `skill:secret`
- **THEN** that skill is not served and the refusal is reported

#### Scenario: The limit is enforced

- **WHEN** a caller exceeds its rate limit for `skills/list`
- **THEN** the operation is refused before the owner is dialed

### Requirement: Refusal reporting

A refusal MUST NOT appear as an `error` item inside `skills`; it MUST go to
`_meta.skills`, omitted when empty, as `errors` (one reason per server),
`skipped` (one entry per refused skill with server, URI and reason) and
`undeclared` (servers without the extension). Every refusal MUST also be written
to the set log with the server name and the reason.

#### Scenario: A refusal is metadata, not an error item

- **WHEN** a skill is skipped
- **THEN** `skills` contains no error entry, `_meta.skills.skipped` names it, and the list itself stays valid

### Requirement: Reason masking and deduplication

A reason that came from a server MUST be masked against the set's configured
secrets and clipped to 512 characters on a rune boundary; a URI in a skip entry
MUST be clipped to 256 characters. A duplicate name on one server MUST keep the
first and skip the next with a reason.

#### Scenario: Reasons are masked and cut

- **WHEN** a downstream reason carries a configured secret and is longer than 512 bytes
- **THEN** the reported reason is masked and cut

#### Scenario: First duplicate wins

- **WHEN** one server lists two skills with the same name
- **THEN** the first is kept and the next is skipped with a reason

### Requirement: Pagination

`skills/list` SHALL page at the SDK default page size and MUST return
`nextCursor` when more entries follow; a page MUST never be presented as a
complete list when it is partial. The cursor MUST be opaque; a cursor that does
not decode MUST answer an invalid-params error, while a missing or duplicate
pagination key is an internal list failure. Own skills MUST come first,
then downstream entries sorted by URI, and the cursor MUST preserve the group
boundary.

#### Scenario: A partial page has a cursor

- **WHEN** more skills exist than fit one page
- **THEN** the answer carries `nextCursor` and the next call resumes after the last entry

#### Scenario: A malformed cursor is invalid params

- **WHEN** a client sends a cursor that does not decode
- **THEN** the answer is an invalid-params error

### Requirement: Change notices only on snapshot change

The skills server MUST advertise `ListChanged`, and a reload or approval MUST
send `notifications/resources/list_changed` only when the visible skills
snapshot actually changed. Own resource changes MUST be notified once by the
SDK (no duplicate manual notification); a reload with no visible change MUST be
silent; a change to downstream skills, quarantine verdicts, skill-server
configuration, permissions, profiles, key profiles or secrets MUST send the
manual notification. `skills/list` MUST derive change fingerprints from the
listing it already performed instead of walking the directory trees a second
time, and list/reload observations MUST be ordered so a concurrent `skills/list`
does not emit a spurious notification.

#### Scenario: Unchanged reload is silent
- **WHEN** a reload runs and neither own nor downstream skills changed
- **THEN** no `notifications/resources/list_changed` is sent

#### Scenario: Downstream verdict change notifies once
- **WHEN** a quarantine verdict or downstream skill config changes on reload
- **THEN** subscribed sessions receive one `notifications/resources/list_changed`

#### Scenario: Own resource change is not duplicated
- **WHEN** an own skill is added or changed by reload
- **THEN** the SDK notification is sent once and no manual duplicate follows

#### Scenario: List does not walk trees twice
- **WHEN** `skills/list` refreshes the downstream fingerprint
- **THEN** it reuses the listing data it already read instead of re-reading the trees

### Requirement: Aggregate caps

One server MUST contribute at most 1024 skills to a list and the set at most
8192. `_meta.skills` MUST name at most 64 individual refusals, and every cut
MUST leave one skip marker instead of a silent drop.

#### Scenario: The aggregate is bounded

- **WHEN** one server offers more than 1024 skills
- **THEN** the list is cut at 1024 and a skip marker explains the cut

#### Scenario: The refusal report is bounded

- **WHEN** more than 64 skills are refused
- **THEN** `_meta.skills` carries at most 64 individual entries and one marker for the rest

## Sources

- `internal/mcpserver/skills.go:45-56` — extension name, URI prefix, limits, digest
- `internal/mcpserver/skills.go:68-148` — name, URI and relative-path rules
- `internal/mcpserver/skills.go:178-186,757-812,1136-1265` — capabilities, registration, resources
- `internal/mcpserver/skills_notify_change_test.go` — snapshot-change notifications, no double walk
- `internal/mcpserver/skills_pagination.go:19-82` — opaque cursor, group-first order
- `internal/mcpserver/skills_downstream.go:61-70` — scrubbed reasons and URIs
- `internal/mcpserver/skills_downstream.go:260-360,855-1038` — admission, dedup, gate, quarantine, pages
- `internal/mcpserver/skills_downstream.go:1401-1706` — get/read pass-through, secret gate, frontmatter refusal
- `internal/mcpserver/skills_copy.go:37-70` — copy namespace, marker, origin
- `internal/mcpserver/skills_copy.go:179-268,318-450,698-767` — copy write, secret gate, approval, read copy
- `internal/mcpserver/skills_quarantine.go:22-105` — lock path, quarantine verdicts, migration
- `internal/config/secrets.go:15-92` — `Secrets`, `SetRefSecrets`, `secretValue`, `ExplicitSecrets`
- `internal/config/secrets_filter.go:10-209` — `minNamedSecretLen = 4`, secret-field/cookie rules, `isCookieAttribute`
- `internal/toollock/toollock.go:50-60,370-390` — lock v2, legacy hash
- `internal/mcpserver/skills_dir_test.go:1-120` — layouts, missing directory, symlinks
- `internal/mcpserver/skills_dir_quarantine_test.go:1-120` — pending copy, priority skip
- `internal/mcpserver/skills_copy_test.go:120-170,312-451` — pending copy, frontmatter secret copy refusal
- `internal/mcpserver/skills_downstream_test.go:728-885` — frontmatter secret refusal, benign values, blob/text rules
- `docs/en/skills.md:90-400` — capability, data dir, downstream listing, quarantine
- `docs/en/skills.md:402-576` — limits, skillsDir, layouts, priority, copies, pagination
- `docs/en/upgrading.md:10-25` — lock migration note
- `openspec/specs/config-format/spec.md:138-160` — `expose`, `skillsDir`, `skillsPriority`
- `openspec/specs/panel-control-plane/spec.md:216-252` — panel inventory, editor, approve
