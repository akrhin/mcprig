# internal/toollock/

## Responsibility

The per-set quarantine records of approved tool descriptors and skill
manifests — `tools.lock.json` and `skills.lock.json`; this package is the only
one that knows the format (`toollock.go:1-5`). Files, not memory: approval
survives a set restart, and two processes write them — the set proxy (spots a
change) and the panel (approves).

## Design

- **Format.** `File{Tools map[string]Entry}`, key `server + "/" + tool` (`Key`,
  `:61`; `Split`, `:64-69` — names contain no `/`); `SkillFile{Skills
  map[string]Entry}` (`:44`) uses the same key shape `server/skill`. `Entry`
  (`:31-36`): `{hash, seen,omitempty, approvedAt, approvedBy}` — `Hash`
  approved, `Seen` current when it differs. Only the set process fills `Seen`:
  it alone sees descriptors and manifests, so the hash is not computed in two
  places. `Path` (`:49-51`) is `<dataDir>/sets/<setID>/tools.lock.json`,
  `SkillsPath` (`:55-57`) `<dataDir>/sets/<setID>/skills.lock.json` beside it.
- **Tool hash** (`:233-254`): sha256 over a canonical struct `{name, description,
  inputSchema, outputSchema, annotations}` via `json.Marshal` — key order from the
  struct, not upstream bytes (an upstream may reorder schema keys freely).
  `canonicalSchema` (`:256-270`) decodes a `json.RawMessage` back into the same
  map before marshalling: the exact bytes served for masking hash like the old
  map, so existing `tools.lock.json` records and the panel's hash stay valid.
- **Skill hash** (`SkillHash`, `:293-321`): sha256 over `Skill` (`:281-286`) —
  `uri`, `name`, `description` and `Resources` (`SkillResource` `:273-277`: uri,
  digest, size) sorted by URI, then digest and size, so a server may reorder the
  same files without tripping the record.
- **States.** `hash` set, `seen` empty → approved. `seen` ≠ `hash` → changed, the
  call or the skill is refused until approved. First sighting is written
  approved, `approvedBy: "auto"` (`internal/mcpserver/quarantine.go:26`,
  `internal/mcpserver/skills_quarantine.go:85`), so a new server needs no human.
- **Read.** `ReadFile`/`ReadSkillsFile` (`:89-97`, `:111-119`) return the error
  (`tools.lock.json не разобран`, `readDoc` `:123-134`); `Read`/`ReadSkills`
  (`:78-84`, `:101-107`) swallow it after `slog.Warn` so a broken file cannot
  lock the set out of listing; shortcut at `:76-77` — a corrupt file loses prior
  approvals.
- **Write.** `Update`/`UpdateSkills` (`:144-152`) share `updateDoc` (`:160-174`):
  exclusive `flock` on `<path>.lock`, read, `fn`, write only if changed. The lock
  file is separate because the JSON is replaced by rename, so its inode means
  nothing (`lock`, `:178-194`); dir `0700`, file `0600`. Without it a late write
  erased another's approval. `Write`/`WriteSkills` (`:197-210`) emit indented
  JSON + newline via `atomicfile.Write` (`writeDoc`, `:212-218`). A file that
  does not parse is an error here, not an empty list — otherwise every record
  would re-approve itself (`:154-159`).
- **Approve** (`:222-228`): only when `Seen` is non-empty and ≠ `Hash`; moves
  `Seen` into `Hash`, clears `Seen`, records `by`/`at`.
- **Message/Short** (`:326-353`): one refusal text per kind, both hashes at 12
  chars, the lift command `mcprig approve [--set <id>] server/tool`
  (`Message`, `:326-333`) or `mcprig approve --skill [--set <id>]
  server/skill` (`SkillMessage`, `:337-344`).

## Flow

Observe: `Update`/`UpdateSkills`/`Read` → `{Hash, Seen, ApprovedAt, ApprovedBy}`
on disk.
Authorise: descriptor or manifest → `Hash`/`SkillHash` → compare with
`Entry.Hash` → allow or `Message`/`SkillMessage`.
Approve: `Entry` with `Seen` → `Approve` → `Update`/`UpdateSkills`.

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
  `skillQuarantine` (`:51-122`) does the same one-pass observe for one server's
  manifests and returns one verdict per `server/skill`; a read or write error
  refuses every manifest with `Карантин неизвестен` (`:111-120`).
- `internal/manager/tools.go:12`, `browse.go:19`, `prompt.go:21` (panel shows and
  approves tools), `internal/manager/skills.go:24,80` (skills lock view and
  approve), `cmd/mcprig/approve.go:18`, `internal/manager/setconfig.go:17`.
- Depends on `internal/atomicfile` and `.../go-sdk/mcp` (`mcp.Tool`,
  `mcp.ToolAnnotations`); `syscall.Flock` makes it Unix-only.
