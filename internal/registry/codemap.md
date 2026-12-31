# internal/registry/

## Responsibility
- Owns the manager's durable state: downstream servers, sets (one set = one instance of
  this binary started by the manager, lazy-mcp-compatible), the access keys of every set,
  and the port allocator (`types.go:1-6`). Persisted as one `registry.json`
  (`types.go:19`, `store.go:36`).
- Keeps the TS reference's format with its defects fixed: ports inside 9100–9199, tokens
  never leave through `PublicSet`, `env`/`headers` accept strings only, writes are atomic
  (`types.go:3-5`).
- Validates every write path (`AddServer`, `UpdateServer`, `AddSet`, `UpdateSet`,
  `Import`) with the rules a set applies at start, so the panel cannot store what the set
  would refuse (`validate.go:144-362,404-698`). A literal absolute `skillsDir` must also
  exist, be a directory and be readable before the write: `AddServer`/`UpdateServer`
  answer 400, `Import` records a skip with the reason (`validate.go:311-336`); a
  relative or `${VAR}` path is deferred to the set load, where the base directory and
  the value are known.

## Design
- **One store, one mutex.** `Store{mu sync.Mutex, dir, path, data Data, dropped []string}`
  (`store.go:25-31`); every exported method locks at entry (`store.go:271-274`). Readers get
  copies: `Servers()` copies the slice (`store.go:323-328`), `Sets()`/`Set()` return
  `set.snapshot()` deep-copying `Servers`, `Keys`, `Notify`, `RateLimit.PerTool`,
  `Profiles` (`store.go:443-499`); `Skills` is copied as the block pointer.
- **Write-then-publish.** `commitLocked` writes `next` and only then assigns `s.data =
  next` (`store.go:289-309`): a failure before rename leaves memory as it was, never
  ahead of disk (`TestFailedWriteKeepsMemory`, `store_test.go:1098`); an `atomicfile.Committed` error after rename
  already replaced the file, so memory follows `next` and the error reports the
  durability failure. A committed failure of the `.bak` copy is ignored if the main
  write succeeds (its directory fsync covers it). `writeAtomic` is a test seam.
  `saveLocked` returns the explicit durability error on a committed write and is
  used by `Open` normalization/seeding and manager mutations (`saveOpen` logs
  `Warn` and lets `Open` continue with the written data); callers reach writes
  through the manager's locked mutations.
- **Atomic writes, one-generation backup.** `writeLocked` copies the current file to
  `registry.json.bak`, then `atomicfile.Write` (`store.go:303-312`): temp file, fsync,
  rename, 0600 in 0700 (`internal/atomicfile/atomicfile.go:11-13,31-40`). Root is
  `Data{Version, Servers, Sets, NextPort}` (`types.go:126-131`), 2-space indented
  (`store.go:262-268`).
- **Server shape is not duplicated.** `type Server = *config.Server` (`types.go:46`): the
  registry entry *is* the object a set's `servers.json` carries, so validation reuses
  `config.Server.Check()` (`validate.go:299`).
- **Sets** (`types.go:87-123`): `Servers []string` (names), `Port`, `Keys`, `Token` (mirror
  of the primary active key, never sent to clients), `Autostart`, `Resume`, `Open`, `Notify`,
  `RateLimit`, `Profiles`, `Search` (the search block; `rerank_key` masked, like the token),
  `Skills` (the set's data-dir block: `enabled`/`dir`, no skill bytes), and the
  internal `LastState` (`running`/`stopped`, written by the manager only, never in
  `PublicSet`). `SetResume`/`SetLastState` (`store.go:621`) write those startup
  fields through `mutateSet` without re-validating the set.
- **Keys are plaintext here — no hash is stored.** `Key{ID, Token, CreatedAt, RevokedAt,
  Label, Note, Profile}` (`types.go:51-63`). Hashing is outside: the listener compares
  `sha256(token)` (`internal/httplisten/httplisten.go:84-101`), stats label clients by a
  6-hex fingerprint of `sha256(token)` (`internal/stats/client.go:34-39`). `newKey` =
  12-hex id + 48-hex token from `crypto/rand` (`keys.go:59-61,77-83`); at most
  `MaxActiveKeys = 8` active keys per set (`keys.go:11`, enforced `store.go:628`).
- **Revocation is history, not deletion.** `RevokeKey` only stamps `RevokedAt` and keeps
  the token, so the panel still shows which key it was (`store.go:653-689`,
  `types.go:55`). Active = empty `RevokedAt`: `activeToken` (primary, first active —
  `keys.go:16-23`), `activeTokens` (`keys.go:26-34`), `activeKeyCount` (`keys.go:39-47`).
  The only token-derived value a client sees is `keyPrefix`, the first 8 chars of the
  primary token (`keys.go:50-56`), as `PublicSetEntry.KeyPrefix` (`types.go:160`,
  `store.go:775`).
- **Legacy single token migrates in place.** `normalizeKeys` drops malformed and duplicate
  keys, back-fills `createdAt`, copies `note` to `label`, and adopts the old set-level
  `token` as key id `"legacy"` when nothing survives (`keys.go:95-119`, `types.go:24`);
  `CanonicalKeys` (`keys.go:43`) returns the same normalized view without mutating or
  writing the set, for read-only consumers such as `doctor`.
- **Strict where the TS reference was lenient.** Names go through
  `safepath.Name` (`internal/safepath`), the shared rule
  `^[a-z0-9][a-z0-9_-]{0,63}$`: server names (`validate.go:145`)
  and set ids (`store.go:133`, `validate.go:433-436`); it lives in its own package
  because the panel and the stats reader apply it too. `stringMapStrict` refuses non-string
  `env`/`headers` (`validate.go:85-106`); exactly one of `command[]`/`url`
  (`validate.go:245-250`); `cwd` only stdio (`validate.go:268-270`);
  `sandbox`/`permissions`/`expose` go through the set's own `config` parsers
  (`validate.go:196-243`). Refusals are typed — `ErrInvalid`/`ErrPortBusy` with `Is`
  wrappers (`validate.go:18-40`): the API answers 400/409 by type, not by message text.
- **Ports.** 9100–9199 (`types.go:21-22`); `allocPortLocked` walks `NextPort` forward,
  wraps to `FirstPort`, skips ports already in a set or busy in the OS
  (`store.go:754-775`); `portBusy` probes by binding every local point:
  `0.0.0.0`, `::`, `127.0.0.1`, `::1` plus the local unicast interface addresses,
  deduplicated by network+address (`portProbeAddrs`, `store.go:787-825`) — one
  wildcard bind is not enough because macOS and Windows let a listener take a
  specific address beside a foreign wildcard listener (`store.go:833-842`). The bind
  is the `listenProbe` test seam (`store.go:830`); `portBusyWith`
  (`store.go:844-861`) treats a probe as busy only on an address-in-use error and
  ignores other bind failures (no IPv6, vanished interface) — classified per OS in
  `port_inuse_other.go:11` (`EADDRINUSE`) and `port_inuse_windows.go:13`
  (`WSAEADDRINUSE`, `WSAEACCES`). An explicit port is also checked against the OS at
  create (`store.go:570`) and on change (`validate.go:516-518`): "free in the registry"
  is not "free in the system". Pinned by `store_test.go` (`TestPortBusyProbesSpecificAddresses`,
  `TestPortBusyProbeAddrsIncludeLocalAddresses`).
- **Import/export.** `Import` takes an `mcpServers` map; a value is an argv array or an
  object, a bare string is refused because a path with spaces broke silently
  (`importexport.go:60-86`); existing names are skipped, never overwritten
  (`importexport.go:35-37`); one bad entry becomes a `Skip` without stopping the rest
  (`importexport.go:39-51`). `ExportSet` renders `{"mcpServers":{…}}` with `${VAR}`
  unexpanded and keeps `permissions`/`expose` (`importexport.go:90-161`); a set
  referencing a missing server fails the export with an error naming the set and
  server instead of silently returning a partial export.
- **Load repairs instead of failing.** Missing file → empty; unparsable → renamed to
  `registry.json.corrupt-<unix>` and replaced (`store.go:41-81`). `normalize` fills
  transport defaults, drops sets whose id breaks the path pattern (`store.go:102-156`),
  clears a set's invalid `skills.dir` (`config.SetSkillsDirProblem`) with a
  `Dropped` entry `skills.dir набора %q отброшен: %s`; the block is kept when
  `Enabled` is set (e.g. `enabled: false`) and nil'd only when `Enabled == nil`,
  so the set falls back to the default directory (`store.go:142-148`), rebuilds keys and `Set.Token`
  (`store.go:148-149`). `validateProfiles` drops a broken
  `profiles` block whole, so keys naming it are refused rather than freed
  (`store.go:164-191`); drops are listed by `Dropped()` (`store.go:195-199`).
  `MANAGER_SEED_FILE` fills an empty registry once — closed sets get a fresh key, open
  sets none (`store.go:202-254`); the seed repeats the `servers.json` shape, so its
  `requestTimeout`/`healthMonitor` are dropped before `buildSet`, as the manager writes
  those constants. `CanServe` is the start gate: an active key or
  `Open`, nothing else (`types.go:135-137`).

- **R4 instance generation (2026-12-31).** `Set.Instance uint64` (`types.go`,
  `json:"-"`) is assigned monotonically from `Store.nextInstance`
  (`store.go:33,160-161,265-266,583-584`) in normalize/seed/AddSet and kept by
  snapshots and `UpdateSet`; the registry JSON schema is unchanged. `CanonicalKeys`
  (`keys.go:43`) remains the read-only normalized key view.
- **R7 durability outcome, bounded lookup and cleanup outside the lock (2026-12-31).**
  `commitLockedOutcome` (`store.go:320`) splits a pre-commit error (memory
  unchanged, returned as `err`) from a post-commit durability failure (memory
  follows disk, returned as `warning`); `commitLocked` (`:340`) keeps the old
  error semantics for other callers, and `RevokeKeyWithWarning` (`:855`)
  returns `(remaining, warning, err)` while `RevokeKey` (`:840`) wraps it.
  `SetWriteAtomicForTest` (`:354`) is the test seam for cross-package durability
  injection. `pendingIDs`/`pendingPorts` (`:34-38`, `reserveLocked` `:619`,
  `releaseLocked` `:629`) reserve a validated id and port while `AddSetAfter`
  (`:642`) runs `beforePublish` WITHOUT `Store.mu`, so recursive directory
  cleanup cannot block registry reads, reloads or key revocations of other
  sets; after the callback it re-locks, releases the reservation, re-checks
  id/port/server conflicts and `portBusy`, and only then commits. `validate.go`
  and `allocPortLocked` (`:922`) treat pending ports as occupied. `SnapshotContext`
  (`store.go:534`) reads the set snapshot and a server-list copy under one
  bounded `Store.mu` acquisition (`TryLock` + 1 ms ticker) and returns
  `ctx.Err()` at the deadline; `SetContext` (`:562`) delegates to it for
  compatibility and no API read blocks past its operation budget. Tests R8:
  `p6_r8_lanea_test.go` (CREATE reservation under concurrent port/id writers and
  release on callback error).

## Flow
- **Read.** `registry.Open(dataDir)` (`internal/manager/api.go:181`) → read file →
  `validateProfiles` → `normalize` → persist normalization once if the canonical form
  differs (`store.go:65-75`) → optional seed → `*Store`.
- **Write one server.** `AddServer` (`store.go:391`) → `decodeObject` →
  `requiredString "name"` → duplicate check → masked `oauth`/`env`/`headers`
  values are dropped (`keepMaskedValues(nil, …)`, `store.go:409-413`: a new
  server has nothing saved to keep, so `***` is never stored) → `parseServer` →
  `clone()` → `commitLocked` (`store.go:309`, `TestAddServerDropsMaskedValues`).
  `UpdateServer` (`store.go:423`) marshals the current entry, overlays the patch
  (absent = keep, explicit `null` = delete, name restored), re-parses the merge
  (`store.go:427-455`, `validate.go:340-362`). A `***` in `env`, `headers` or
  `oauth.clientSecret` means "keep the stored value"; a masked key with no
  stored value is dropped, and `parseServer` reads `oauth` through
  `config.ParseOAuth`, so a non-object or a secret without `clientId` is `400`
  (`keepMaskedValues`/`keepMaskedOAuth`, `validate.go:772,763`).
  `DeleteServer` also strips the name from every set, leaving an empty set as a
  legal state (decision 0004 — `store.go:456-482`).
- **Write one set.** `AddSet` delegates to `AddSetAfter(raw, nil)`
  (`store.go:560,642`); `AddSetAfter` validates the full request and port
  conflicts under the store lock, reserves the validated id and port, then
  runs `beforePublish` WITHOUT the store lock before keys are issued or the
  set is published; after the callback it re-locks, re-checks conflicts and
  commits atomically, returning a callback error unchanged and storing nothing
  — the manager uses it to clear leftovers of a deleted set only after
  validation. `buildSet(nil, in)`: the id comes from `id`, else
  `name`, with only case and surrounding spaces normalised — a value outside the
  path pattern is refused, never slugged into another id (`validate.go:421-437`);
  a new set with id/name `all` after lowercasing is refused `400` naming the
  statistics reservation (`validate.go:438`), while an existing `all` record stays
  loadable and updatable;
  then port allocation, `servers` must exist, notify/rateLimit/profiles/search/skills
  three-state merge, legacy `token` compatibility (`validate.go:404-704`); an
  explicit `description: null` or `""` clears the stored description while an
  absent key keeps it (`validate.go:445-459`); `skills.dir`
  is gated by `skillsDirError` (`validate.go:398`), which delegates to canonical
  `config.SetSkillsDirProblem` (relative, clean, no `\`, `.` or `..`, no NUL,
  max 4096, forbidden first components, and the joined path must stay inside
  the set directory). `requestTimeout` and
  `healthMonitor` are refused up front as manager constants (typed `ErrInvalid`, so the
  API answers 400). Then comes the port conflict check → OS port probe → first key
  unless `Open` → commit and advance `NextPort` (`store.go:519-552`).
  `UpdateSet` repeats it over `cur`, keeping id and keys from the stored set
  (`store.go:553-577`).
- **Keys.** `IssueKey(setID, profile, label)` appends a key — `Label` and the old
  `Note` name both, so a downgraded binary keeps reading the signature — rewrites
  `Set.Token = activeToken(keys)`, returns the plaintext token once (`store.go:621-652`).
  `RevokeKeyWithWarning` stamps `RevokedAt`, reports the remaining active count
  (zero meaning "stop the set") and separates a post-commit durability warning
  from a pre-commit error; `RevokeKey` wraps it with the old error semantics
  (`store.go:840-887`). `SetKeyNote` writes `Label` and `Note`
  (`store.go:690-716`).
  `PublicSet` is the client-facing projection: no tokens, no `LastState`, `Resume`
  as set by the operator, per-key `PublicKey`,
  `KeyPrefix`, sorted profile names, `Search` with `rerank_key` masked, and
  `Skills` (`enabled`/`dir` only) (`store.go:809`, `types.go:153`).
- **Import.** Names sorted, each validated via `importObject` + `parseServer`, one commit
  for all accepted entries, a failed save returned as a `Skip` with an empty name
  (`importexport.go:21-58`).

## Integration
- Consumed by `internal/manager`: `api.go:181` opens the store, `api.go:966` builds set
  views from `PublicSet`, `api.go:967` reads `ActiveTokens` to show them once,
  `runtime.go:240` and `api.go:1589,2179` gate start/restart on `CanServe`,
  `setconfig.go:129` copies `ActiveTokens` into the set's `transport.authTokens`; `probe.go`,
  `browse.go`, `notify.go` take servers and sets from it.
- Imports `internal/config` (`validate.go:14`, `store.go:19`, `types.go:14`); imported by
  `manager`, `mcpserver` tests and its own tests. `cmd/mcprig/doctor.go:204-208` reads
  `registry.json` directly, without `Open`, so the doctor never mutates or renames it.
- Disk owned here: `<dataDir>/registry.json`, `registry.json.bak`,
  `registry.json.corrupt-<unix>` (0600 in 0700). Not owned:
  `<dataDir>/sets/<id>/servers.json`, rendered by `manager/setconfig.go:105-171`, written by
  `WriteSetConfig`/`WriteSetConfigContext` (`manager/setconfig.go:242-280`).
  `MCPRIG_SEED_FILE` arrives as `MANAGER_SEED_FILE`, set by the manager
  (`internal/manager/api.go:179`) — the name this package reads (`store.go:84`).
