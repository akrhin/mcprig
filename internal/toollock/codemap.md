# internal/toollock/

## Responsibility

The per-set quarantine records of approved tool descriptors and skill
manifests — `tools.lock.json` and `skills.lock.json`; this package is the only
one that knows the format (`toollock.go:1-5`). Files, not memory: approval
survives a set restart, and two processes write them — the set proxy (spots a
change) and the panel (approves).

## Design

- **Format.** `File{Tools map[string]Entry}`, key `server + "/" + tool` (`Key`,
  `:77`; `Split`, `:80-93` — names contain no `/`); `SkillFile{Version int,
  Skills map[string]Entry}` (`:59-64`) uses the same key shape `server/skill`.
  `Version` is the file format (`SkillLockVersion` 2, `:50-53`); it is written
  on every write and read for information only — entries carry the canon that
  hashed them. `Entry` (`:37-45`): `{hash, seen,omitempty, approvedAt,
  approvedBy, hashVersion,omitempty}` — `Hash` approved, `Seen` current when it
  differs, `HashVersion` the canon of `Hash` (0/1 legacy, 2 whole frontmatter;
  tools stay 0). Only the set process fills `Seen`: it alone sees descriptors
  and manifests, so the hash is not computed in two places. `Path` (`:65-70`) is
  `<dataDir>/sets/<setID>/tools.lock.json`, `SkillsPath` (`:71-76`)
  `<dataDir>/sets/<setID>/skills.lock.json` beside it.
- **Tool hash** (`:264-285`): sha256 over a canonical struct `{name, description,
  inputSchema, outputSchema, annotations}` via `json.Marshal` — key order from the
  struct, not upstream bytes (an upstream may reorder schema keys freely).
  `canonicalSchema` (`:291-303`) decodes a `json.RawMessage` back into the same
  map before marshalling: the exact bytes served for masking hash like the old
  map, so existing `tools.lock.json` records and the panel's hash stay valid.
- **Skill hash** (`SkillHash`, `:346-374`): sha256 over `Skill` (`:314-324`) —
  `uri`, the whole `Frontmatter` map and `Resources` (`SkillResource` `:304-313`:
  uri, digest, size) sorted by URI, then digest and size. Every frontmatter field
  is hashed, not only name/description: map keys are sorted by `json.Marshal` and
  numbers are normalized through a JSON round-trip, so key order and Go numeric
  types do not split the hash; a server may still reorder the same files without
  tripping the record. `SkillHashV1` (`:379-398`) is the old canon (`uri`, `name`,
  `description`, resources) kept for migrating an entry that has no
  `hashVersion`; new records must not use it. `Skill` keeps `Name`/`Description`
  beside the map only for that canonical v1 hash.
- **States.** `hash` set, `seen` empty → approved. `seen` ≠ `hash` → changed, the
  call or the skill is refused until approved. First sighting is written
  approved with the current canon (`approvedBy: "auto"`, tools
  `internal/mcpserver/quarantine.go:26`, skills
  `internal/mcpserver/skills_quarantine.go:91`), so a new server needs no human.
  An entry whose saved `Hash` equals the manifest's `SkillHashV1` is approval of
  the same content whatever its `hashVersion`; the next sighting rewrites
  `Hash`/`hashVersion` and keeps `approvedAt`/`approvedBy` — the upgrade raises
  no pending for unchanged skills, heals a v1 `Seen` approved by the panel after
  the upgrade, and an entry not seen since the upgrade stays v1 until it
  appears.
- **Read.** `ReadFile`/`ReadSkillsFile` (`:105-113`, `:127-135`) return the error
  (`tools.lock.json не разобран`, `readDoc` `:139-150`); `Read`/`ReadSkills`
  (`:94-100`, `:117-123`) swallow it after `slog.Warn` so a broken file cannot
  lock the set out of listing; shortcut at `:92-93` — a corrupt file loses prior
  approvals.
- **Write.** `UpdateContext`/`UpdateSkillsContext` (`:187,203`) share `updateDoc`
  (`:176-190`) and take the caller's context: `lock(ctx, path)` polls
  `platform.LockFile` every 5 ms and selects on `ctx.Done()`, closing the fd and
  returning `context deadline exceeded`/`context canceled` without proceeding
  without the lock. Legacy `Update`/`UpdateSkills` (`:160-181,197-199`) wrap the
  Context variants with `defaultLockWait = 10 * time.Second` (`:239`).
  The lock is exclusive on `<path>.lock`, then read, `fn`, write only if changed. The lock
  file is separate because the JSON is replaced by rename, so its inode means
  nothing (`lock`, `:210`); dir `0700`, file `0600`. Without it a late write
  erased another's approval. `Write`/`WriteSkills` (`:213-229`) emit indented
  JSON + newline via `atomicfile.Write` (`writeDoc`, `:231-247`, with a
  `writeAtomic` test seam); an `atomicfile.Committed` durability error after
  rename is logged with `Warn` and counted as success (the file is already
  replaced), while a pre-rename failure is returned. `WriteSkills`
  stamps `Version: SkillLockVersion` on every write. A file that
  does not parse is an error here, not an empty list — otherwise every record
  would re-approve itself (`:176-190`).
- **Approve** (`:241-247`): only when `Seen` is non-empty and ≠ `Hash`; moves
  `Seen` into `Hash`, clears `Seen`, records `by`/`at`. `ApproveSkill`
  (`:252-259`) wraps it for skills: the approved hash came from the current
  canon, so the entry also gets `HashVersion: SkillLockVersion`; the panel's
  approve path uses it, tools keep `Approve`.
- **Message/Short** (`:401-427`): one refusal text per kind, both hashes at 12
  chars, the lift command `mcprig approve [--set <id>] server/tool`
  (`Message`, `:401-408`) or `mcprig approve --skill [--set <id>]
  server/skill` (`SkillMessage`, `:412-419`).

- **R4 bounded waits (2026-12-31).** `UpdateContext`/`UpdateSkillsContext`
  (`:187,203`) wrap the parent context with `defaultLockWait` 10 s
  (`defaultLockWait`, `:239`), so every wait is bounded by the smaller of the
  caller deadline and the 10 s ceiling; `lock(ctx, path)` returns the context
  error on expiry and never proceeds without the lock. Legacy `Update`/
  `UpdateSkills` remain bounded wrappers. Tests `p6_ceiling_test.go` pin the
  ceiling; `mcpserver` skills quarantine passes ctx without holding `m.lockMu`.

## Flow

Observe: `UpdateContext`/`UpdateSkillsContext` (or bounded `Update`/`UpdateSkills`)/`Read` → `{Hash, Seen, ApprovedAt, ApprovedBy,
HashVersion}` on disk.
Authorise: descriptor or manifest → `Hash`/`SkillHash` → compare with
`Entry.Hash`; an entry whose saved hash equals the manifest's `SkillHashV1` is
approved and migrated on that sighting → allow or
`Message`/`SkillMessage`.
Approve: `Entry` with `Seen` → `Approve` (tools) or `ApproveSkill`
(skills, stamps `HashVersion`) → `Update`/`UpdateSkills`.

## Integration

- `internal/mcpserver/quarantine.go`: `observe` (`:26`) records new descriptors
  and `Seen`, clears `Seen` when a descriptor returns to the approved hash —
  else `--all` would approve a hash that no longer exists. `quarantine` (`:78`)
  is fail-closed: an unreadable or unwritten file refuses the call (`:91-96`); a
  missing file is not an error (`fs.ErrNotExist`). `changedTools` (`:138-151`)
  marks changed tools in `list_commands` instead of hiding them; the refusal
  carries `Meta{"lazyMcpPolicy": "quarantine"}` (`:175`).
- `internal/mcpserver/skills_quarantine.go`: `skillsLockPath` (`:22-27`) derives
  the skills file from `Manager.LockPath` (empty path — no quarantine);
  `skillQuarantine` (`:54-147`) does the same one-pass observe for one server's
  manifests and returns one verdict per `server/skill`. `lockSkill` (`:38`) now
  carries the whole `Frontmatter` into `toollock.Skill`. A record whose `Hash`
  equals the manifest's `SkillHashV1` (whatever its `HashVersion`) is rewritten
  to the v2 hash and stays approved (no `pending`, `approvedAt`/`approvedBy`
  kept); a mismatch keeps the old `Hash` and only writes the new `Seen`, so it is
  held as changed; records absent from the live list are not touched. The verdict
  allows `Hash == current` or the checked legacy equality (`:126-131`). A read or
  write error refuses every manifest with `Карантин неизвестен` (`:140-144`).
- `internal/manager/tools.go:12`, `browse.go:19`, `prompt.go:21` (panel shows and
  approves tools), `internal/manager/skills.go:49,313-342` (skill lock view and
  approve through `ApproveSkill`), `cmd/mcprig/approve.go:18`,
  `internal/manager/setconfig.go:19`.
- Depends on `internal/atomicfile` and `.../go-sdk/mcp` (`mcp.Tool`,
  `mcp.ToolAnnotations`); `syscall.Flock` makes it Unix-only.
