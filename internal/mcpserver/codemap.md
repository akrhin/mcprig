# internal/mcpserver/

## Responsibility

The MCP server the proxy exposes to its own client: one `mcp.Server` named `mcprig` (`manager.go:645`) fronting every
downstream server of one set ("набор"). Downstream connections are lazy — nothing connects until a call needs it
(`manager.go:2`). The package owns everything between a client request and the upstream wire; how a downstream is
launched belongs to `internal/downstream`. The same server also serves the set's own skills — embedded in the
binary and, when enabled, from the set's data directory — and aggregates the skills of admitted downstream
servers through the `io.modelcontextprotocol/skills` extension.

Duties: six catalog/call meta-tools plus four resource/prompt meta-tools, argument validation, permission and profile
gating, per-caller rate limits, descriptor and skill-manifest quarantine, secret scrubbing of results and metadata, capping oversized answers into files, OTel
tracing, live config reload.

Layout: `manager.go` — `Manager`, `New`/`Server`/`Close`, meta-tool registration, reload; `entry.go` — `entry`/`conn`,
connect and session cache, close/reset, drain and invocation; `schema.go` — meta-tool input schemas, argument
normalization/validation, `describe_commands`; `result.go` — result formatting/truncation, error wrappers (bare error
text with `IsError: true`, no `Error: ` prefix), secret-scrubbed `unknownServerError` with suggestions and
scrubbed partial-error maps, and `_meta.chainError` aggregation for nested child catalogs; `search_safety.go` —
`read_only` filtering, safe-intent ranking, `no_match`
hint and upstream tool hints; `search_corpus_cache.go` — the 15-minute raw catalog cache
`searchCat` (`searchCatEntry`, `storeSearchCatalog` (prunes expired snapshots under `searchCatMu` before writing)/`cachedSearchCatalogFor`/`invalidateSearchCatalog`/`searchCatalogFor`; its 15-minute TTL applies to persisted snapshots while a loaded server's catalog is invalidated live),
the immutable BM25 corpus snapshot (`searchCorpusEntry`, `searchBM25Corpus`, `searchCorpusFingerprint`,
`sortCatalogDocs`), `searchCorpusBuilds`, `nestedToolsFromCommands`/`nestedDocsFromTools`,
`searchCatalogCacheTTL` = 15 min and read-only `markSearchChanged`; `suggest.go` — close-name suggestions for unknown servers and tools;
`redact.go` — entry secret inventory and OAuth token history; `scrubSecrets`/`ScrubCallToolResult` delegate to
`internal/redact` (`scrubErrorText` `redact.go:171` uses JSON-aware `redact.Text`); `metadata_scrub.go` — masking of list/describe/search metadata, annotations and schemas (server,
command, resource, prompt and nested fields; `json.Number`-safe schema values);
`vectorcache.go` — the optional on-disk catalog-vector cache (gob, fingerprint key, month-old prune;
written via `atomicfile.WriteNoSync`: 0600 file / 0700 dir, no fsync);
`server_health.go` — `list_servers` health matrix (`healthReady`/`healthError`/`healthUnknown`/`healthUnloaded`),
`serverLastError`, `entry.noteError`/`lastError`, `formatLastError` (one line, `ScrubSecrets`, ≤500 runes without
cutting a `***` mask); `invoke_result.go` — `unpackResult` (`invoke_result.go:18`, shared by `invoke_command`/`invoke_many`),
`wantEnvelope` (`:24`, strict bool), `invokeStages` (`:46`: `upstreamStart`/`upstreamDur`),
`envelopeResult`/`envelopeResultOriginal`/`envelopeResultStages` (`:56,64,72`) and
`envelopeData`/`hasTruncatedMarker` (`:195,247`): stable envelope
`ok/server/command/ms/prepare_ms/upstream_ms/text/data/truncated` (9 base keys) + `error` on failure,
optional `tool_out` copying `res.Meta[toolOutMetaKey]` (`:122-124`) and `non_text_blocks`; `ms` is total
wall time, `prepare_ms` time before the downstream call (or until an early refusal), `upstream_ms` the
downstream call (0 when not reached); preserves `IsError`/`Meta`, FastMCP `{"result":"<json>"}`
unwrapped in `data` — a parsed array stays clean with `truncated: true`, a parsed map gets the root marker
copied in — `truncated` from `_mcprig_truncated` or `[обрезано: `; with `envelope: true`, `maxBytes` caps the
inner result before wrapping, the envelope itself is not cut. `toolout.go` also has FastMCP structural cut
(`truncateFastMCPTree`, wrapper `{"result":"<shrunk JSON>","_mcprig_truncated":…}`), the shared spill pointer
`toolOutPointer` (`toolout.go:164-180`: `original_bytes`, `kept_bytes`; `local_path` only for local clients;
`ref` when reachable; HTTP adds `url` and `auth` = `toolOutAuthHint`; text markers use `toolOutAuthMarker`
`URL: Authorization: Bearer <ключ набора> + ?t=<токен t>`, the key itself is never embedded),
`addToolOutMeta` (`:184-190`), `removeToolOutDump` (`:194-201`) and `withoutToolOutMeta` (`:118`, strips an
inner set's key on the boundary). The pointer now rides on every spill cut: text via `cutTextWithSpill`
(`:567`), raw fallback via `truncateRawResult` (`:632`) and mixed-result text fallback via `textFallbackCut`
(`:322`); structured cuts carry the `_mcprig_truncated` header instead. **R6/R7/R8 text/block scrubbing, shared-budget mixed cuts and nested restore (2026-12-31).** `envelopeResultStages`
(`invoke_result.go:72`) scrubs `text`/`error` through `redact.Text` and
non-text blocks through `redact.ContentList(nonText, secrets)` (`:89`);
`entry.go` `callWithRetry` uses the whole-set inventory (`e.secretList()+m.allSecrets()`,
`:1290`) and `scrubErrorText`; `invokemany.go` error fields use
`scrubErrorText` (`:231-236`). `truncateStructuredResult` (`toolout.go:213`) detects a
mixed result (`nonTextContent`), spills the full raw `mcp.CallToolResult` JSON
via `spillFullResult` (`:512`, `nonTextBytes` `:388`), and computes one shared
`maxBytes` budget: `reserveBlocks` (`toolout.go:260-281`) reserves the text marker
and, when possible, the minimal structural skeleton first, fits non-text blocks into the remaining budget
(`fitNonTextBlocksSized` `:421`), and gives the rest to `content[0]`; `cutStructural` (`:294`) and
`textFallbackCut` (`:311`) drive the attempt, and when the JSON-object root
skeleton fits full `maxBytes` but not the reserved budget (`rootIsObject`
`:325`), R8 retries `cutStructural(maxBytes, true)` (`:354`), preserving
`StructuredContent` and keeping attachments that still fit beside it; text fallback
is used only when structure cannot fit full budget or root is not an object.
R10: dump type is service metadata separate from the body; both full raw dump
paths — mixed spill `spillFullResult` (`:512`) and raw fallback
`truncateRawResult` (`:595`) — pass `kind: toolout.RawDumpKind` to the spill
writer (`spillWriter.kind` `:912`, `createToolOut` `:988`), writing a
`<name>.raw` sidecar containing `call_tool_result_v1` before `.owner`; text
spills get no `.raw`, dump JSON is a plain `CallToolResult` with no marker
field. Cleanup/abort removes `.raw` with `.txt`/`.owner`. Nested restore gets
kind from the `.raw` sidecar (`readLocalNestedDumpKind` `:1080`) or HTTP
`X-Mcprig-Dump-Kind` (`fetchNestedDumpKind` `:1193`, header `:1240`), never from
user JSON; ordinary JSON with any old marker stays text. `restoreNestedAnswer`
(`nested.go:795`) scans `TextContent` for `nestedCutRef` regardless of extra
blocks, preserves `nonTextContent(res.Content)` on annotation and replacement
paths (`:839,850,993,1448,1469`), and `nestedRawTextDump` (`nested.go:859`)
requires the metadata kind `call_tool_result_v1` (sidecar/header, trailing-token
EOF check, non-empty `Content` with a typed `StructuredContent` or a non-text block; plain text stays text) so a dump whose
attachment existed only in the inner dump (including the
small-`structuredContent` raw fallback path) restores typed and ordinary JSON
text without that metadata stays text; `replaceStructuredResult`, `annotateStructuredCut` and
`replaceResultText` keep delivered non-text blocks beside the text marker while
`scrubNestedRef` hides inner `ref`, local-path clauses and `?t=` tokens (linear scan). Expected warm outcome
protection is read inside `c.mu` via `protectedWarmWantLocked`
(`search.go:1149-1155`, test seam `warmWantReadHook` `:1147`) called by
`publishVectors` (`:1140`) and `warmFailed` (`:1180`; lock order
`c.mu -> warmMu`), so eviction and the protection snapshot are atomic.
`preflight.go` covers `q-f04` A
(`additionalProperties: false` refuses unknown keys alone unless the key matches a top-level
`patternProperties` pattern — only the key name is matched, pattern schemas/required/nested objects are not
checked, and a malformed pattern disables the unknown-key refusal; open-schema case/`_`/`-` typos refuse with
a hint, top-level `anyOf`/`oneOf`/`allOf` skip required/unknown/typo checks but keep type checks;
`paramsObject`/schema parsing use `json.Number` and reject trailing JSON, so the suggested call keeps integers
above 2^53 exact); `entry.go` has the
single `callCtx` budget (preparation — `resolveServer`, catalog/quarantine reads — + slot + call, `budgetExpired`,
`remainingTimeoutMs`, `trimPartialSecretSuffix` for 4–7-byte secrets, `recordLocalRefusal` with 12 reasons);
`schema.go` adds `changed` to `commandSchema` (`describe_commands` with `command_names`); `quarantine.go`/
`skills_quarantine.go` use MCP texts without `mcprig approve` (`q-quar-text`); `nested.go` drops internal
`local_path`/`ref` from `_mcprig_truncated` when an inner restore fails;
`skills_pagination.go` — the SDK skills cursor copied one-to-one (`paginate`, `paginateSkillEntries`);
`skills_panel.go` — `LoadServerSkillsDir`, the panel's read of one server's `skillsDir`.
`FileIdentity` for fingerprints comes from `internal/platform` (`fileid_*.go`).

## Design

- `Manager` (`manager.go:40`) — one set. `mu sync.RWMutex` guards `cfg`, `entries`, `limits`; no network call runs under
  it (`manager.go:43`). `generation` counts reload attempts including rejected ones (`manager.go:44-46`).
  `slots *serverSlots` (`manager.go:79`) bounds parallel calls per downstream; `limits *rateLimits`
  (`manager.go:82`); `Stats *stats.Recorder` (`manager.go:86`) is optional. `LockPath` (`manager.go:107`) empty
  disables quarantine of tools and skills alike; `lockMu` (`manager.go:123`) and `lockErr` (`manager.go:127`) guard the
  record, and a failed write poisons it until a later write succeeds. `lockCache` (`manager.go:129`) keys the last read by
  mtime/size: `lockFile` (`quarantine.go:172`) opens the file on every call (an unreadable one is a refusal even with an
  unchanged key), re-parses only on a change, and drops the cached copy on any failed open or read.
  `ToolOutURL` (`manager.go:144`) switches the truncation marker to a `/tool-out/` URL carrying the dump's token for keyed HTTP clients;
  `ToolOutBase` (`manager.go:149`) makes that URL absolute (`scheme://host:port`) because a relative one would resolve against
  the panel origin; `SetID` (`manager.go:154`) puts the set id into the path (`/tool-out/<set>/<dump>`), so a proxy on one
  origin can route each set by path — an empty or malformed id keeps the legacy `/tool-out/<dump>`.
  Without `ToolOutURL` (stdio or an open HTTP set) the marker stays the local file path and still
  appends `?t=<token>`, so a nested outer set can prove ownership of the dump.
- `entry` (`entry.go:66`) — `srv atomic.Pointer[config.Server]` swapped whole on reload, `conn conn`,
  `secrets atomic.Pointer[entrySecrets]` (immutable static secrets + OAuth store key; `setSecrets` `entry.go:273-288`,
  adding any non-empty OAuth `clientSecret` regardless of length at `entry.go:276-280`),
  `tokenMu`/`tokenHistory`/`clientSecrets` for up to `maxTokenGenerations = 4` generations of OAuth tokens and
  client secrets (`redact.go:25-161`), cached health, `lastErr atomic.Pointer[serverLastError]` (`entry.go:91`) —
  the latest call/init/probe failure recorded by `noteError` in `callTool`/`dialSession`/`status`; a later success
  does not clear it (served as `last_error`/`last_error_at`), `sandboxNote`, and the `tools` catalog cache. `conn`
  (`entry.go:1781`) is the cached session with retired/closed marks; `dropSessionIf(e, sess)` (`entry.go:317-322`)
  drops only the session still cached via `conn.resetIf(sess)`, so a late failure of an old
  session leaves a fresh one and its tool cache alone. `entry.setSecrets` is republished on reload
  (`manager.go:388,395,417`), and `Connector.SetOAuth(next.OAuth)` (`manager.go:420`) updates new dials while
  open sessions keep their handler until reconnect. `func (c *conn) closeSession(op string, sess *mcp.ClientSession)`
  returns nothing: it logs a failed background session close internally through `conn.warn` (set in
  `newEntry`); deferred/reset/idle closes use it instead of `_ =`.
  `listAllTools` returns `каталог сервера: больше 20 страниц tools/list — каталог неполон` when
  `maxPages = 20` is exhausted with a remaining cursor (no partial cache). `status` does not cache a
  probe cancelled by the caller (`ctx.Err()`/`context.Canceled` → `unknown=true`). Nested expansion errors
  (`listServers` depth 2, `nestedRows`, `commandsFor` child catalogs) are collected into
  `_meta.chainError` keyed by server/path and scrubbed, not skipped.
- Warm-up and idle (`warm.go`) — nothing connects at start. `contactMiddleware` (`manager.go:608`), installed by
  `Server()` (`manager.go:645`) ahead of `traceCalls`, calls `noteContact` (`warm.go:93`) on the first
  catalog request, and only when `Manager.PrewarmOnContact` (`manager.go:162`) is set — main sets it, tests call
  `noteContact` by hand, so a test's in-memory client does not dial the fleet. What counts is `catalogRequest`
  (`warm.go:73`): `tools/list`, plus a `tools/call` of `list_commands`/`search_tools`/`describe_commands` once the
  middleware passes the tool name; `list_servers` and
  `invoke_command` never arm the pass.
  `noteContact` starts `prewarm` (`warm.go:138`) once per process: `prewarmWorkers = 3` connects at a time under
  one 60 s budget, `tools/list` per server through `withSession`+`toolsOf` (`entry.go:1695`,
  `warmOne` `warm.go:178`), then
  `prewarmVectors` (`warm.go:231`) over `prewarmCatalog` (`warm.go:282`). One failed server is a `Warn` line with its
  name and milliseconds plus `PrewarmStatus.Failed`, never a broken set; `config.prewarm: false` turns it all off.
  A reload warms what it added: `Reload` (`manager.go:334`) collects the names it reports as `added:`/`reset:`
  and, with `PrewarmOnContact` and `config.prewarm` both on (the gate `noteContact` uses), runs `warmReload`
  (`warm.go:210`) in the background — `withSession`+`toolsOf` per name, so `publishSchema` sees their catalogs and
  the panel's TOOLS counter stops lagging until someone lists commands. `warmReload` leaves `PrewarmStatus` alone
  (no `warmAt`/`Done`/`Failed` write), and removal stays synchronous: `retireSession` → `storeTools(nil)` →
  `publishSchema`.
  `entry.idleMu/inflight/lastUsed` (`entry.go:117-122`) feed `reapIdle` (`warm.go:357`), the once-a-minute sweep
  behind `entry.unloadIfIdle` (`entry.go:178`): a session idle longer than `config.idle_timeout` (Go duration,
  `10m` by default, `"0"` off) is closed with its tool cache and the next call dials again, while a call in flight is
  never cut (`begin`/`end` `entry.go:133,143`). The session is taken under `idleMu` and `conn.mu` (`conn.take`
  `entry.go:2012`) but closed outside both, so a slow `Close` cannot block a neighbouring call. A server the set
  edit disabled is closed by the same sweep even with a live session. `warmRun` is cleared once no live session is
  left — `liveSessions` (`warm.go:401`) counts sessions, not config entries, so a server that never came up does not
  hold the arming — and `prewarm` (`warm.go:138`) clears it at the end when the pass raised nothing at all; a partial
  sweep leaves it done, or a client with one busy server would raise the fleet on every `idle_timeout`.
  `entry.unloaded` (`entry.go:125`) marks a server the sweep closed: `list_servers` reports `state: "unloaded"`
  (`entry.go:482`) instead of dialling it, and `dialSession` (`entry.go:1440`) clears the mark plus writes the
  status, so `running` flips on the call itself. Both `serve` and `stdio` set this up through `startStatus`
  (`cmd/mcprig/main.go:847`): `statusFileFor` (`cmd/mcprig/main.go:833`) probes the directory, so a read-only one
  means no status file while the sweep still runs.
- Status (`warm.go:31-62`) — `RuntimeStatus{Prewarm, Search, Servers}` is written atomically by `writeStatus`
  (`warm.go:412`, via `atomicfile.WriteNoSync`) to `Manager.StatusFile` (`manager.go:158`), and
  `internal/manager` relays it as raw JSON into `/api/state` and `mcprig status`. `Search.Vectors` is
  `off|warming|ready`: `refreshVectors` (`warm.go:324`) reads the cache `warmCatalogVectors` (`search.go:984`) wrote,
  because that goroutine knows nothing about the status. Disk vector-cache
  write/prune failures are raised to `Warn` once per changed error
  (`warnVectorCache`, `warnErrs`, `search.go`) rather than staying at `Debug`.
- `rateLimits` (`ratelimit.go:141`) — token buckets keyed by `sha256(identity \0 server/tool)` truncated to 8
  bytes (`ratelimit.go:131`); `bucketIdle = 10m` (`ratelimit.go:23`), `maxBuckets = 4096` (`ratelimit.go:33`).
  `newRateLimits` returns nil for an empty block (`ratelimit.go:148`), so a set without `rateLimit` keeps no state.
  At the cap a new pair is served uncounted instead of evicting (`ratelimit.go:177-183`): evicting a neighbour takes its
  quota, evicting the caller's own bucket hands its throttled pair a fresh burst, and neither is allowed.
- `refreshAt` (`manager.go:135`, guarded by `refreshMu` `manager.go:134`) — one timestamp per identity and
  server, read and written by `mayRefresh` (`ratelimit.go:67`) only, so a `refresh: true` catalog reset happens at most
  once per `catalogRefreshEvery = 5s` (`ratelimit.go:39`). A mark older than that suppresses nothing and is dropped by
  `sweepRefresh` (`ratelimit.go:91`), inline under the same mutex every `refreshSweepEvery = 1024` calls or once the map
  reaches `maxRefreshMarks = 4096` — otherwise the table, whose key is made by the client, would grow for the whole
  process lifetime.
- `serverSlots` (`invokemany.go:911`) — one bounded channel per server name, `maxPerServer = 4`
  (`invokemany.go:22`); `maxFanOut = 8` per `invoke_many` (`invokemany.go:19`).
  The slot wait is bounded by the call's deadline (`timeoutMs`/`requestTimeout`) or, when neither is set, by
  `slotWaitTimeout = 30s` (`entry.go:54-57`), applied only to the queue wait via `slotWaitCtx`
  (`entry.go:1348-1353`), so the call itself stays unbounded once started; in `invoke_many` `callCtxFor` and
  `slotWaitCtx` run before the slot select (`invokemany.go:122,186`).
- `spillWriter` (`toolout.go:908`) — keeps up to `headLimit` bytes in memory and streams the rest to a `0600` file
  created on first overflow (`maxBytes + utf8.UTFMax` for streaming text/raw, the exact compact payload for a structured
  cut); `createToolOut` (`toolout.go:988`) prepares the directory through `toolout.EnsureDir` (0700, refuses a
  symlink or a directory owned by another user) before opening its own files with `O_CREATE|O_EXCL`; test seams
  `spillWrite`/`spillClose` (`toolout.go:921-922`)
  let `TestTruncateResultLeavesNoFileOnWriteError` and
  `TestTruncateResultLeavesNoFileOnCloseError` check that a failed write/close
  leaves no `.txt`/`.owner`, next to `TestTruncateResultRepairsDumpDirPermissions`.
  `abort()` (`toolout.go:976`) closes `w.file` directly rather than through the
  `spillClose` seam, so a failed or substituted close cannot leave the handle
  open on Windows and block deleting the `.txt`/`.owner`.
- FastMCP wrapper cut and tool-out `_meta` (`toolout.go`): a `{"result":"<json>"}` wrapper over `maxBytes` is cut
  structurally first (`parseFastMCPWrap`/`truncateFastMCPTree`) into `{"result":"<shrunk valid JSON>","_mcprig_truncated":{…}}`
  (longest prefix of whole elements; inner object arrays shrink, scalar keys stay; one giant element gives `"[]"`/
  `returned_items: 0`; a tiny cap or non-JSON keeps the text branch), the spill keeps the full wrapper; a text cut
  through `cutTextWithSpill` (`toolout.go:557-569`) adds MCP `_meta["mcprig/tool-out"]` via `addToolOutMeta`
  (`:184-190`) from `toolOutPointer` (`:164-180`: `original_bytes`, `kept_bytes`, `local_path` only for local clients,
  `ref` when reachable, HTTP `url` + `auth` hint; text auth marker `toolOutAuthMarker` at `:156`), which
  `copyMeta`/`envelopeResult` keep and expose as envelope `tool_out` (`invoke_result.go:122-124`); the raw fallback
  (`truncateRawResult` `:632`) and mixed text fallback (`textFallbackCut` `:322`) now set the same pointer while
  structured cuts carry the `_mcprig_truncated` header; `invoke_many` entries carry only the text marker.
- Structured cut (`toolout.go:213` `truncateStructuredResult`, `toolout_truncate.go:44` `truncateStructuredTree`) — a
  compact `structuredContent` that fits `maxBytes` leaves `StructuredContent` untouched when only a text-only
  `Content` is too large (only the text is cut; the full original text is the dump) and sends non-text `Content` to
  `truncateRawResult` (`toolout.go:595`), which keeps blocks that fit beside the text preview and sets the
  `_meta["mcprig/tool-out"]` pointer. Over the cap the full compact JSON is spilled first; if the root is a map and its
  all-empty-array skeleton with `_mcprig_truncated` fits, `truncateStructuredTree` decodes a copy with
  `json.Decoder.UseNumber` in `newStructuredCut` (`:375-377`), so values (numbers above 2^53, UUIDs, paths, strings) are never rewritten;
  it collects every array in deterministic DFS order (sorted map keys, index order, `collectArrays` `:513`), then
  `fitIncremental` (`:426`) binary-searches each array's longest fitting prefix using per-element lengths and metadata
  deltas instead of a full marshal per candidate; `truncateStructuredTreeExact` (`:72`) is the slow exact safety net.
  The root `_mcprig_truncated` header (`original_bytes`, `returned_items`, `total_items`, `ref`, local-only
  `local_path`) is reserved: an original root value under that key is overwritten, while nested user keys still count
  in `total_items` (`countItems` `:554`; `countReturnedItems` `:574` skips only the root header). A non-object root or
  a skeleton that does not fit returns `ok=false`; the caller answers text-only (`StructuredContent` nil, compact JSON
  head plus a marker, full compact JSON already in the dump) and never invents a wrapper object.
- `serverHints` (`hints.go:14`) — one line per known server ("when this one is the right one, where to start"), because
  serena, socraticode and xerj all look like "search". `serverAliases` (`hints.go:55`) returns the server's own
  aliases when the field is present — an empty array turns the built-ins off — and the built-in words otherwise.
  `serverHint` (`hints.go:64`) lets a set's own `Server.Hint` win
  and returns an empty string for an unknown server, so the field is omitted rather than misleading; `listServers`
  copies it into `serverInfo.Hint` (`entry.go:523`).
- Skills (`skills.go`, `skills_downstream.go`, `skills_copy.go`) — two sources
  (the wire extension and a server's `skillsDir` on disk), one snapshot, plus
  aggregation and approved copies. The embedded tree: `//go:embed all:skilldata`
  (`skills.go:58`) over `skilldata/<name>/SKILL.md`, loaded once by
  `embeddedSkills` (`skills.go:728`, `skillsOnce` `skills.go:728`); a broken
  entry is logged and skipped. The set's data directory: `mergeSkills`
  (`skills.go:1069`) adds `<SetDir>/<skills.dir>` (default `skills`) when enabled
  — absent or `true` — and `mergeSkillEntries` (`skills.go:1080`) lets a
  same-name data-dir skill replace the embedded one, logged through `skillsLogf`
  (`skills.go:1116`); the snapshot is sorted by name. `SetDir`, `skillsMu`,
  `skillEntries` and `skillServer` (`manager.go:110,114-116`) hold it; `Reload`
  rebuilds the snapshot via `reloadSkills` (`skills.go:758`, called
  `manager.go:433`), `resetDirSkillsCache` (`skills_downstream.go:447`) drops
  the raw disk loads, and `syncSkillResources` (`skills.go:1214`) re-registers
  changed resources and removes gone ones on the same server, so a SIGHUP
  applies a file edit without a restart. Downstream skills are not resources,
  and an approve may change only a quarantine verdict, so `notifySkillsChanged`
  (`skills.go:1043`) sends `resources/list_changed` to subscribed modern sessions
  (protocol 2026-07-28, SEP-2575) only when the visible snapshot changed: own
  resource changes (`syncSkillResources` returns changed) are notified once by
  the SDK, unchanged reload is silent, downstream/verdict/config/permission/
  profile/key-profile/secret changes send the manual notification; `skills/list`
  refreshes the downstream signature from the observation it already collected
  (`downstreamObservation`, `skillsListObserved`, `dirStateSig`) without a
  second tree walk, and a per-observation sequence under `skillsMu` prevents
  spurious notifications; `skillsCapabilities`
  (`skills.go:178-188`) declares `Resources.ListChanged` plus
  `extensions["io.modelcontextprotocol/skills"]={"directoryRead":false}` and the
  logging/resources capabilities the SDK would drop once `Capabilities` is
  non-nil. `skillDirPath` (`skills.go:378`) delegates the set-level rules to
  `config.SetSkillsDirProblem`. The panel view (`GET /api/sets/<id>/skills`) reads
  a directory through an already open `*os.Root` (the panel's validated root,
  slash path relative to it) without reopening the path between the containment
  check and the read: `LoadSkillsRoot` (`skills.go:310`) shares
  `loadSkillsThrough` (`skills.go:321`) and the missing-dir/invalid-row/error
  shape; a missing root is empty, not an error, and
  `TestSkillsDirSymlinkEscapeRejected` pins the refusal.
  `LoadServerSkillsDir` (`skills_panel.go:18`) does the same for one server's
  `skillsDir` under the panel's own raw cache (fingerprint checked on every
  read, no TTL, capped at `skillMaxServerSkills`).
  `addSkills` (`skills.go:739`) feeds the snapshot into `registerSkills`
  (`skills.go:1136`), which installs `skills/list`/`skills/get` through
  `skills.AddHandlers` from the SDK's `extensions/skills` package; every handler
  reads the live snapshot per call and paginates own-group-first pages with
  `paginateSkillEntries` (`skills_pagination.go:68`, SDK semantics:
  `mcp.DefaultPageSize`, base64 RawURL cursor, duplicate key refused; the
  cursor key is the group prefix plus URI, own `0`, downstream `1`),
  `skillToSDK` (`skills.go:154`) puts a downstream entry's origin into
  `_meta.origin`; `skillEntry` (`skills.go:135`) stores
  `downstream.SkillFrontmatter` and `downstream.SkillResourceRef` directly
  (no local aliases), so `Clone()` comes from `internal/downstream`.
  `Manager.Server()` calls `addSkills` at `manager.go:865`
  and installs `skillReadMiddleware` at `manager.go:658`.
  `readSkill` (`skills.go:397`) builds the manifest (`skillDigest`
  `skills.go:477`, `parseSkillFrontmatter` `skills.go:471`), and
  `validateSkillEntry` (`skills.go:685`) is the gate: `validateSkillMeta`
  (`skills.go:581`) checks the shared name rule (1..64 lowercase Unicode letters, numbers or
  non-consecutive hyphens, no leading/trailing hyphen) equal to the directory,
  description 1..1024 runes, 1..512 resources, at most 16 MiB in total, digest
  `^sha256:[0-9a-f]{64}$`, and every resource URI inside the skill directory;
  `validateSkillEntry` adds `SKILL.md` present, valid UTF-8 and matching its own
  bytes and frontmatter. `skillMIME` (`skills.go:1244`) sends `.md` as
  `text/markdown`, other known extensions by `mime.TypeByExtension`, unknown
  ones by content detection or `text/plain`; a resource that is not valid UTF-8
  goes out as base64 `Blob`, text as `Text` (`skillContent` `skills.go:1199`, the
  shape both `syncSkillResources` and `read_resource` use).
- Downstream skills (`skills_downstream.go`) — aggregation under
  `skill://mcprig/<server>/<name>/…`. `skillsSource` (`:231`) picks exactly one
  source per server: with both `skillsDir` and `expose:["skills"]` configured
  `SkillsPriority` decides — `"dir"` wins, the empty/default value means the
  extension — and the losing source is neither read nor dialled (one
  `source ignored by priority` skip per server, not a ConfigError, so tools
  survive). `parseSkillURI` (`:91`) splits the depth: two segments are own,
  three or more are a downstream server, name and file.
  The `skillsDir` path reads disk itself — no session, process or network.
  `loadDirSkillsWith` (`:550`) accepts both layouts: the parent of skills
  (direct subdirectories carrying a `SKILL.md`, name = directory) and a single
  skill (`SKILL.md` directly in the configured directory, name from the
  frontmatter; `readDirSkill` `:652`, `renameSkillEntry` `:883`). The configured
  directory is resolved and re-checked against `config.ForbiddenSkillsDir` on
  every read (`checkForbiddenDir` `:514`), so a symlink retargeted into the
  set's own copies after Load cannot become a trusted skill; every skill is read
  through an `os.Root` confined to its own directory (`readSkillRoot` `:743`), so
  a symlink cannot reach a neighbour or a parent. The raw load is cached
  process-wide in `dirSkillsCache` (`:418`, key server + resolved dir); each
  `dirSkillLoad` (`:394`) carries the lstat fingerprint of its directory
  (`skillFingerprint` `:706`: sha256 over sorted `(path,size,mtime,ctime,ino,volume,mode)`
  records, where ctime/inode/volume come from `platform.FileIdentity`
  (`skillFingerprintIdentity`); other OSes return zero identity — a
  same-size edit with a restored mtime stays invisible there), so an unchanged
  directory reuses its manifest without reading a byte, `refreshDirSkill` (`:476`) re-reads only the asked skill, and
  `resetDirSkillsCache` (`:447`) drops everything on reload. Reads are bounded
  before bytes pile up: `readSkillFile` (`:808`) checks the open file's size
  against the remaining 16 MiB total and then reads through `io.LimitReader`,
  and `readBoundedFile` (`:832`) refuses a file that grew beyond the manifest's
  size (fstat first, limit+1 read) — a stale manifest can never pull a whole
  growing file into memory. `skillsFromDir` (`:914`) repeats admission on every
  request over the raw snapshot (namespace, first-name-wins duplicate,
  frontmatter secret, permission `skill:<name>`, server rate limit), then runs
  quarantine; an allowed manifest is materialized and a pending change is served
  from the last approved copy.
  The extension path: `skillsList` (`:201`) answers own skills first, then
  downstream ones by URI, as an SDK `skills.ListSkillsResult`;
  `collectDownstreamSkills` (`:255`) runs `skillsOf` (`:1039`) for every usable
  server, 8 at a time, paginating up to
  `maxPages` (20) with a repeated-cursor guard; when 20 pages are exhausted with a cursor still
  present `skillsOf` marks the result page-limited and appends the skip `more than 20 pages
  skills/list: rest not listed` to `_meta.skills.skipped` (the rest of the catalog still lists);
  each `withSession` retry resets the accumulated list, counters and `seen` map
  (`skills_downstream.go:1059-1066`), so a reconnect adds no duplicate entries;
  a missing extension marks the server `undeclared`, one server's error never hides the rest,
  and when the upstream is down the approved copies (`copyEntries`) take its place.
  `namespaceSkill` (`:117`) adds the server segment and runs
  `validateSkillMeta`; a bad name, a resource outside the skill directory, a
  duplicate name, a secret in the description or a permission denial skips the
  skill. The aggregate is bounded (`skillMaxServerSkills` 1024,
  `skillMaxTotalSkills` 8192, at most 64 reported skips) and every cut leaves a
  marker; the whole answer is one page ordered own group first, then
  downstream by URI, with the SDK cursor (`paginateSkillEntries`; key = group
  prefix + URI), so a client walks pages, not a silent prefix.
  `skills/get` resolving a downstream manifest walks the owner's `skills/list` up to 20 pages;
  past that limit it returns the error `скиллы %s: больше %d страниц skills/list — манифест %q не
  найден, список неполон` (`downstreamManifest` `:1317`, message `:1355`) instead of a partial
  answer. `skillsList` is `:201`, `skillsListObserved` `:208`; later handlers:
  `downstreamSkillGet` `:1180`, `liveSkillGet` `:1277`, `ownResource` `:1361`,
  `skillReadMiddleware` `:1374`, `readSkillResource` `:1396`, `diskSkillRead` `:1461`,
  `liveSkillRead` `:1549`, `skillCapable` `:1633`, `secretInText` `:1646`.
  Refusals ride in `_meta.skills` (`skillProblems` `:156`) with
  `scrubReason`/`scrubURI` masking server secrets, and in `skillsLogf` through
  `safelog.Value`; the `skills` array shape does not change. `downstreamSkillGet`
  (`:1168`) resolves a namespaced `skills/get` through the dir snapshot
  (`refreshDirSkill` + `diskSkillByName` `:858`) or `liveSkillGet` (`:1265`),
  the owner's list through `downstreamManifest` (`:1305`, first valid namesake,
  cursor guard); both apply quarantine before serving and materialize the
  approved copy. `skillReadMiddleware` (`:1359`, installed in `Manager.Server()`
  at `manager.go:658` before `traceCalls`) intercepts `resources/read`: own
  resources (`ownResource` `:1346`) and foreign URIs go to the SDK, a namespaced
  one goes to `readSkillResource` (`:1381`), which dispatches to
  `diskSkillRead` (`:1446`) or `liveSkillRead` (`:1534`); both apply
  `exposedEntry` (find/usable/expose/throttle/permission `skill:<name>`),
  require `skillCapable` (`:1618`), check the manifest digest and size, and
  quarantine first — a changed manifest serves the approved copy instead of the
  live bytes. Bytes are served unchanged (no scrub of a binary, text masked)
  under the namespaced URI with `ttlMs`/`cacheScope`; `secretInText`
  (`:1631`) is the detector half of `ScrubSecrets` — a match refuses, never
  masks.
- Approved copies (`skills_copy.go`) — `<SetDir>/skills-downstream/<server>/<name>/`
  with `<server>/<name>.mcprig.json` as the marker. Two writers: `materializeSkill`
  (`:318`) fetches an extension manifest's bytes from its owner;
  `materializeSkillFromDir` (`:536`) reads the dir skill through `os.Root` and
  checks every digest/size against the manifest before writing anything. Both
  write `SKILL.md` first and the marker last, so a torn write is never served;
  all file writes go through `skillCopyWrite` (`:52`, `atomicfile.Write`, a test
  hook) via `writeSkillCopyFile`: an `atomicfile.Committed` error after rename
  counts the file as written (no rollback) and records a durability warning
  (`skillCopyDurabilityError`), while a pre-rename failure still fails/rolls back.
  `materializeSkill` logs the durability warning after commit;
  `materializeSkillFromDir` returns `*skillCopyDurabilityError` (`Committed() ==
  true`, text «копия записана, но durability не подтверждена»);
  `rollbackSkillCopy` logs a warning for a committed restore and keeps the
  restored file instead of reporting rollback failure. `logSkillCopyUpdateError`
  keeps those two cases apart for dir-copy callers and reloads: a committed
  durability error warns «копия записана, но durability не подтверждена», an
  ordinary failure warns «копия не обновлена». The marker's `Hash` is `toollock.SkillHash(lockSkill(man))` over
  URI/whole frontmatter/resources (canon v2); `FullHash` (`:98`) is the sha256
  of the canonical JSON frontmatter (map keys sorted, numbers normalized through
  a JSON round-trip, `skillFrontmatterHash` `:107`) and stays for markers whose
  `Hash` was produced by the old name/description canon. `loadCopy` (`:179`)
  requires the manifest name to equal the key, the v2 hash of the marker
  manifest to equal the approved one, and — for a legacy marker — `FullHash`
  present and the `SkillHashV1` of the same manifest equal to the marker hash;
  an entry not yet migrated (`hashVersion` < 2) may still match the marker's v1
  hash, so an offline server keeps its copies until it next appears. Digests and
  sizes of every file are checked too. A broken lock fails closed
  (`skillCopyLock` `:146`), a copy never grants approval, and marker tampering
  (a resource size, any frontmatter field, bytes that changed under a whole
  marker) is refused. The copy budget is `skillCopyMaxTotalBytes` 64 MiB
  (`:447`): `skillCopyUsedBytes` (`:453`) excludes the copy being replaced,
  `skillCopyFit` (`:472`) decides before any write. Two concurrent lists cannot
  mix two manifests: `skillCopyMu` (`:48`). On a mid-write error both writers
  restore the previous copy and delete files this attempt created that the
  snapshot does not have: `snapshotCopyFiles` (`:480`) reads the old approved
  bytes, `rollbackSkillCopy` (`:508`) rewrites them and removes the orphans (a
  missing file is fine, any other error is logged), and `removeStaleCopyFiles`
  (`:664`) drops the previous version's extra files only after the marker
  commit; `pruneSkillCopies` (`:774`) removes namespaces of servers no longer in
  the set. `readSkillCopy` (`:698`) serves a resource of the approved copy with
  the same digest/size and secret rules as the live path.
- Skill quarantine (`skills_quarantine.go`) — a changed downstream manifest
  waits for a person, whichever source it came from. `skillsLockPath` (`:22`)
  puts `skills.lock.json` beside `tools.lock.json`; an empty `Manager.LockPath`
  (hand-run `serve`) returns no path and every manifest is allowed (`:59-64`).
  `lockSkill` (`:38`) reduces a `downstream.SkillManifest` to the hashed part —
  URI, name/description for the v1 canon and the whole `Frontmatter` map — and
  `skillQuarantine` (`:54-147`) makes one `toollock.UpdateSkills` pass per (now bounded internally by `defaultLockWait` 10 s; `m.lockMu` is still held)
  server. First sighting is approved (`approvedBy: "auto"`, `HashVersion: 2`,
  `:91-94`). MCP refusals use `skillQuarantineMessage` (`:37`, no shell command, ask an operator/owner);
  `toollock.SkillMessage` stays for the panel and CLI. A saved hash equal to the manifest's `SkillHashV1` is approval of
  the same content whatever its `HashVersion`: the entry is rewritten to the v2
  hash, `Seen` is cleared and `approvedAt`/`approvedBy` are kept — this also
  heals a v1 `Seen` that the panel approved after the upgrade (`ApproveSkill`
  stamped `HashVersion: 2`, the hash stayed v1) and raises no `pending`. A new
  hash goes to `Seen`, a return to the approved hash clears `Seen`
  (`:107-119`), and a mismatch only records `Seen` and stays changed; entries
  absent from the live list are left alone. The verdict is read from the final
  state and also accepts the checked v1 equality (`:126-131`). One verdict serves
  `skills/list` (`skillsOf` `skills_downstream.go:1039` and `skillsFromDir`
  `:914` put a refused skill and the 20-page cut into `skipped`), `skills/get`
  (`skills_downstream.go:1180`), `resources/read` (`:1381`) and the panel's
  approve path (which approves through `toollock.ApproveSkill`); MCP answers use
  `skillQuarantineMessage` (operator/owner, no shell command) while panel/CLI keep
  `toollock.SkillMessage`. A read or write error refuses every manifest with
  `Карантин неизвестен` (`:140-144`) and leaves the file as it is
  (`toollock.updateDoc` returns before `write`); a missing file is a normal
  start. Own skills never reach this code.

The meta-tools' advertised `InputSchema`s are flat — no top-level `anyOf`/`oneOf`/`allOf`: `list_commands` has no
`required`, `invoke_command` requires only `server`, `invoke_many.calls.items` is a flat object requiring only
`server` (no `envelope`/`maxBytes`); `server`/`servers` exclusivity is checked at runtime, while `command` is an
alias of `command_name` — either alone is accepted, both only when equal, and differing values error
`command и command_name должны совпадать` (`entry.go:919-921`, `invokemany.go:648-650`); `withAnyOf` no longer
exists in `schema.go`.

Meta-tools, registered in `Manager.Server()` and wrapped by `recordMeta` (`manager.go:873`), which counts them on the
pseudo-server `mcprig` unless the call came from the panel's service context (`stats.ServiceCall(ctx)`); a meta error
names no single server, so the recorded text is masked with `allSecrets()` (`redact.go:17`, `manager.go:874,878`) by the
same rule the proxied path follows. Proxy-built error texts are scrubbed with `allSecrets()` too, since
`recordMeta` only walks `IsError` results: `unknownServerError` (`result.go:294`), per-server `{"error": …}` maps
of `list_commands` (`result.go:121-131`) and `collect`/`_errors` (`resources.go:565-570,580`), and the
quarantine/lock-failure texts (`quarantine.go:228-243,354-364`), whose server/tool names escape `\r`/`\n` via
`nameEscaper` (`quarantine.go:353`):

- `list_servers` (`manager.go:660`) → `listServers` (`entry.go:419`); health cached `healthconst.TTL = 15s`
  (`internal/healthconst`), probes bounded by `maxProbes = 8` (`entry.go:32`, `probeSlots` `entry.go:61`), `maxPages = 20`;
  each entry carries `hint` (`serverHint` `hints.go:64`). Health matrix (`server_health.go`): `serverInfo.Healthy *bool`
  (`entry.go:381`) is `null` exactly when `unknown` is true, `state` is always `ready|error|unknown|unloaded`
  (disabled server and valid config without error are `ready`, a rejected config wins over `disabled`/`probe:false`
  as `error`; `probe:false`, no slot, cancelled probe are
  `unknown`; idle sweep is `unloaded`), `description` is always present (empty falls back to `hint`), `tools`
  is always present (0 when cache empty), `approval` is not in the JSON — the mode rides top-level `approval_mode`
  (`approvalMode` `entry.go:641`) in the direct answer and in `serversView` (`nested.go:109`), and `last_error`/
  `last_error_at` come from `entry.lastError()` rendered by `formatLastError` (one line, scrubbed with the set's
  secrets at write by `noteEntryError` and again on read, ≤500 runes without cutting `***`; `last_error_at` is
  emitted only when the final text is non-empty). Row error/description/hint and `_meta.chainError` are masked by
  `m.allSecrets()`, not the per-entry `e.secretList()`. `server` expands a nested address (`expandServers`
  `entry.go:600`) with `depth` 1..2 (`nestedDepth` `nested.go:116`); nested rows go through `nestedHealth`
  (`nested.go:89`), turning unknown/old `unknown:true` rows into `healthy:null` and carrying `state` and a
  `description` falling back to `hint` (`nestedRows` `nested.go:447`); a set row carries `kind`, `chain`, and the
  reason in `_meta.chainError` when its inventory failed (`nestedInfo` `nested.go:525`).
  Every descriptor view is masked through `metadata_scrub.go`: `listServers` uses `scrubServerInfo`
  (`:175`), nested inventories use `scrubNestedServers`/`scrubServerInfo` (`:164,175`) and `scrubCommandInfo`
  (`:46`); `commandList` (`quarantine.go:308`) and `commandsOf` (`result.go:155`) mask rows, annotations and
  schemas (`scrubSchema` `:61`, `scrubAnnotations` `:92`, `json.Number` preserved, unparsable schema falls back
  to literal text scrubbing); `resourcesOf`/`promptsOf` (`resources.go:463,501`) use
  `scrubResourceInfo`/`scrubPromptInfo` (`:118,128`); `describeCommands`/`describeNested`
  (`schema.go:165,275`) use `scrubCommandSchema` (`:105`). Caches and quarantine hashes stay raw; only rendered
  views are masked (`metadata_redact_test.go`).
- `search_tools` (`manager.go:721`) → `searchTools` (`search.go:187`): `strictArgs` accepts `query`, `server`,
  `limit` and `read_only` (`search.go:152`), then before reading catalogs it calls
  `throttle(ctx, "mcprig", "search_tools")` (`search.go:171`), so the set's `rateLimit` covers the meta-call
  under the pair `mcprig/search_tools` and a refusal counts as `throttled` (`TestRateLimitCoversSearchTools`);
  `query` in words (trimmed; over 4096 bytes,
  `searchMaxQueryBytes` `search.go:31-33`, is refused before search and journal with `query: допустимо до 4096 байт`),
  optional `server` and `limit`
  (schema `minimum: 0`, `maximum: 25`; `0` or omitted uses the default 5, `1..25` accepted, negative or above 25
  is an error naming `0..25`); `read_only: true` keeps only tools whose upstream `readOnlyHint` is explicitly
  `true` (`filterReadOnlyHits` `search_safety.go:56`), filtered before the `searchPoolTop` slice of both
  lexical (`search.go:261-269`) and dense (`denseHits(..., readOnly bool)` `search.go:889`, filter at
  `:833-841`) candidates and before rerank, so a read-only hit at rank 31+ is still found and rerank gets at
  most 30 read-only candidates (`search.go:284-298`); a final filter after merge/rerank before safe-intent
  ordering and `limit` (`search.go:324-329`) is a safety net, while the dense cache and catalog fingerprint
  stay over the whole catalog. After restoring vectors from the disk cache, `denseHits` snapshots `docs`
  under `m.searchVecs.mu` before launching warm, so a restart does not skip dense on stale local data. Reads each server's catalog
  through `serverTools` (`search.go:1680`,
  the same cached `toolsOf` path `commandsOf` uses), filters by `visibleNames` (`search.go:1703` — profile plus
  `permissions`, the `list_commands` pair), masks a copy of the catalog with `scrubCatalogDocs` (`search.go:239`,
  `metadata_scrub.go:191`) before scoring/embedding/snippets so a secret in a description never matches or shows
  (cache and quarantine hash stay raw), scores with BM25F `(*bm25Corpus).score` (`search.go:1956`: name field weight 3, server 2,
  tool description 1, whole phrase in the name 8), and answers ready calls from `readyCall` (`search.go:1747`) with `<placeholder>` for every
  top-level `required` (`toolHints` `search_safety.go:68` fills `readOnlyHint`/`destructiveHint`: explicit
  value, or `null` when the upstream sent no annotations object — unverifiable hints, not a safety guarantee;
  an annotations object without `readOnlyHint` yields `false`). A server whose catalog fails lands in
  `unavailable` with its reason, never a silent gap, and both that reason and the server name are masked with
  the set's secrets (`config.ScrubSecrets`). Final hits are masked with `scrubSearchHits` (`search.go:345`,
  `metadata_scrub.go:212`) after nested placeholders are filled.
  Above the lexical score sits the optional `search` pipeline (`search.go:261-366`) under a 10 s budget
  (`searchBudget`, `search.go:88`) created after catalog collection (`pipeCtx`, `search.go:400`) and an 8 s cap
  on every network request (`searchNetTimeout`, `search.go:46`, the `searchHTTP` client timeout): air cold
  catalog keeps its own `searchCatalogBudget` 4 s (`collectCtx`) and nested `root/child` path resolution runs
  under that budget; nested `describe_commands` enrichment runs under the remaining `pipeCtx` and expiry keeps
  ready hits with pending entries (`readyCall`); a body read timeout from `bodyBytes` (`search.go:1281`) is
  propagated and classified by `layerErrKind` as a timeout (no rerank/warm pause), and a timed-out catalog
  warm-up clears `warming` (`warmFailed`) without opening a pause. A caller cancellation is not cached as a
  nested-set failure (`callerAborted` `nested.go:382-391`: caller cancel or past caller deadline is uncached, while the set's own 3 s `nestedInventoryTimeout` `nested.go:50` is a cached set fault), and a running fingerprint's background warm is not
  launched twice (`!c.warming[fingerprint]`): `denseHits` (`search.go:889`, `readOnly` filters before its top slice)
  embeds the query within
  `search.query_embed_timeout` (4 s default, `QueryEmbedTimeoutDuration`; a layer timeout — its own deadline or
  the network client's `net.Error.Timeout`, classified by `layerTimeoutError`/`layerErrKind` `search.go:727,601`
  — keeps the lexical result and reports `dense: unavailable` with `dense_error` and opens no pause; a cold
  cache warming in the background reports `warming` without blocking, and a warm-up timeout also opens no
  pause: `warmFailed` `search.go:1069`) and the catalog (vectors cached in
  `Manager.searchVecs` by a catalog fingerprint); with no dense list the pool keeps the BM25 scale
  (`score_kind: "bm25"`, `score == score_raw`), while `mergePool` (`search.go:572`) fuses dense and BM25F top-30
  by RRF (`score_kind: "rrf"`, scores ~0.016–0.033, `score_raw` from the first track) and under `read_only`
  the fused pool is cut to `searchPoolTop` before rerank (`search.go:291-296`); `rerankPool`
  (`search.go:989`, at most one retry on 429/5xx, call bounded by `search.rerank_timeout`, 4 s default, in
  `rerankCall` `search.go:1195`, a timeout classified by `layerErrKind`) only reorders and never changes
  `score`, `score_raw` or `score_kind`; the timeout text shows `effectiveLayerTimeout` (`search.go:1175`:
  min of budget, `searchNetTimeout` and parent deadline left); a
  network/non-200/unreadable-JSON failure keeps the computed order and opens the rerank pause, while a
  timeout keeps it with `rerank: unavailable`, `rerank_error`, no retry and no pause (the next search calls
  again); `rerank` states are `off|applied|skipped|unavailable`. A failed vector computation is retried
  after a doubling pause (`embCache.retryDelay`, 30 s to 5 min): inside the window `denseHits` repeats the
  saved reason, after it it warms again — one broken endpoint no longer turns the layer off for the life of
  the process. `embedTexts` (`search.go:759`) repeats a 429/5xx answer once, like `rerankCall`, and
  `embedCall` (`search.go:775`) reports a timeout through `layerTimeoutError` without a retry. A safe
  intent in the query (`safeIntent` `search_safety.go:24`) stably moves hits with `destructiveHint: true`
  last (`preferSafeHits` `:36`, `search.go:336-337`) without changing scores, including nested hits; an
  empty result pair sets `no_match: true` with the ordinary `hint` (`searchNoMatchHint` `search_safety.go:10`)
  or, for `read_only: true`, `searchNoMatchReadOnlyHint` (`:14`) pointing back at a search without
  `read_only` or `list_commands`; `dense` becomes `skipped` when vectors were applied (or are `warming`
  under `read_only`) and the final pool is empty (`search.go:330-335`), leaving the background cache
  warm-up untouched. `search_corpus_cache.go` adds the 15-minute raw catalog cache `searchCat` (bound to
  `*entry`/`*config.Server`, dropped on `tools/list_changed`, explicit `refresh`, entry/config change; idle
  unload still answers from a valid snapshot without dialing), the cached BM25 corpus fingerprint (stable
  `(server, command_name, description)` order) with `searchCorpusBuilds`, the cold collection budget
  `searchCatalogBudget` = 4 s with `index_complete: false`/sorted `pending_servers` (explicit errors including a
  server's own `requestTimeout` stay in `unavailable`; the budget wraps nested path resolution too),
  expired `searchCat` snapshots are pruned on every store, the fixed Russian word-form table with `synonymBoost` 0.4
  (`score_kind` stays `bm25`, `score == score_raw`), and read-only `changed: true` (`markSearchChanged`, raw
  descriptor before scrubbing, nested unmarked with a healthy lock, unreadable lock marks every final hit).
  A nested path is indexed through the set's children (`indexNestedSet` `search.go:1370`, `indexNestedPath`
  `search.go:1292`) and, when a child is itself a set, its children too (`indexNestedChildren` `search.go:1473`), two
  levels at most; the nested set's own meta-tools are skipped (`metaToolNames` `nested.go:54`), nested
  entries keep upstream annotations (scrubbed, `title` included) so `read_only` and safe-intent ordering work
  on nested hits, and final hits get
  their placeholders from `completeNestedCalls` (`search.go:1763`).
  With `search.vector_cache` set, vectors also survive a restart: `saveVectors`
  (`vectorcache.go:64`) writes `vectorCacheFile{Version, Fingerprint, Wanted, Docs}` through a temp file and
  rename, `loadVectors` (`:41`) accepts only an exact version/fingerprint/size match, and `pruneVectorCache`
  (`:82`) drops files older than 30 days; a missing or corrupt file just warms again.
  Before answering, `logQuery` (`search.go:496`) puts one line in the
  query journal from the set's `Recorder` — query text (defensively cut to 4096 bytes on a rune boundary,
  `search.go:384`), first three `(server, command)` picks and both
  pipeline states, never tool parameters; without a `Recorder` there is no journal.
- `list_commands` (`manager.go:677`) → `listCommands` (`result.go:34`): `server`|`servers`, `prefix`,
  `detail` (`names`|`brief`|`signatures`|`full`, resolved by `detailLevel` `schema.go:103`,
  capped by `MCPRIG_LIST_DETAIL_MAX` in `listDetailMax` `schema.go:88`), deprecated
  `namesOnly`, `refresh`, `maxBytes` (negative, below-minimum or over-limit value is an argument error from
  `resolveMaxBytes` `schema.go:357`). `commandInfo` (`result.go:17`) carries upstream `Annotations`
  (`json:"annotations"` — always present as the scrubbed object, `title` included, or `null`; `scrubCommandInfo`
  `metadata_scrub.go:46`) and a real `InputSchema` (`json:"inputSchema,omitempty"`); `keepSchema` (`result.go:58`)
  is true only when `detail: "full"` was requested explicitly and survives the ceiling, so the default/omitted
  `detail`, `brief` and any lowered level give compact entries without `inputSchema` (annotations stay;
  `brief` returns entry rows with the first description line cut at 80 characters and `annotations`, while
  `names`/`signatures` return string arrays), and `filterCatalog` (`result.go:324`) drops the schema otherwise.
  Filtered by `profileCommands` (`toolout.go:1074`) and shaped by `filterCommands`
  (`toolout.go:1116`), whose `signatures` level reads `commandInfo.Params`, filled by
  `requiredNames` (`preflight.go:58`) where a `*mcp.Tool` is at hand (`commandList` `quarantine.go:308`,
  `publishSchema` `schema.go:23`, `profileTools`, `visibleNames`). `commandInfo` also carries `changed`
  (`commandSchema.Changed` too) for a raw descriptor differing from `tools.lock.json` (unreadable lock marks all,
  nested paths never set it); `brief` cuts the first line to ≤80 runes at a word boundary without ellipsis and
  `signatures` lists required parameters only. A path `server` returns
  `nestedCommands` (`nested.go:559`) with rows carrying the full path, scrubbed `annotations` and never
  `inputSchema` (the nested catalog parser drops schemas, even for explicit `full`; `nestedDetail` `result.go:339`); a top-level set
  with `depth:2` inlines child catalogs (`commandsForDetail` `result.go:178`), and a single-set answer carries
  `_meta.chain`. A child catalog that fails to read is reported in `_meta.chainError` keyed by
  `<set>/<child>` (scrubbed) while the rest of the answer is returned. A failed server's partial entry
  `{"error": …}` and the all-failed `firstErr` are scrubbed with `allSecrets()` (`result.go:121-131`), because
  the answer is returned with `isError: false` and `recordMeta` would not walk it. An unknown server uses
  `unknownServerError` (`result.go:294`, scrubbed with `allSecrets()`): the set's servers honestly (≤20 all,
  above that first 20 and `… (показаны первые 20 из N)`), up to three suggestions from `suggestLine`
  (`suggest.go:89`, Levenshtein in `suggestNames` `:46`) and an example `list_commands {"server": "…"}`.
- `describe_commands` (`manager.go:753`) → `describeCommands` (`schema.go:165`), filtered by `profileTools`
  (`toolout.go:1092`) so a schema the catalog hides stays hidden. `server` is required (empty fails with
  `server обязателен` before dialing), and `strictArgs` rejects extra top-level keys. Without `command_names`
  (or with `[]`) it returns the same filtered list `list_commands` does (first 50 noted;
  `profileCommands` + `catalogPermissionsPath`), but schemas are not read in this overview: entries carry
  `annotations` (always an object or `null`) and no `inputSchema`. With `command_names`, `missing[]` always
  lists every requested name absent from the visible catalog or hidden by policy/profile (and for a nested
  path also names the inner set could not describe) in request order, keeping duplicates and empty names;
  an existing schema-less tool is not missing and stays in `commands` with `inputSchema` omitted; if all are
  missing the answer is `commands: []` with `missing: [...]`. The schema is served from the bytes the server sent: `keepExactSchemas`
  (`entry.go:1713`) replaces the SDK decode with `Manager.inputSchemas`, and `nestedDescribe`
  (`nested.go:659`) passes a nested schema on as `json.RawMessage`, so a number above 2^53 reaches masking
  with its digits; `annotations` is scrubbed by `scrubCommandSchema` (`metadata_scrub.go:105`). Honours
  `maxBytes` (a negative value is rejected the same way `list_commands` rejects it) and `refresh`, and
  reports a deferred catalog refresh in `_meta`. A path resolves to `describeNested`
  (`schema.go:275`), carries the full `server` path, and appends the inner `missing` names without
  duplicating them; `describe_commands` sets `changed` on local `command_names` entries from
  `m.changedTools` (raw descriptor before scrubbing; unreadable lock marks all, nested never marked) and its
  nested path forwards `refresh: true` to the inner set (refreshing its own catalog) without resetting the
  outer `searchCat`; a non-nested server/set resets it (`list_commands` resets it for any address). Meta errors go through `errResult` (`result.go:375`):
  `IsError: true` with the bare error text, no `Error: ` prefix.
- `invoke_command` (`manager.go:779`) → `invokeCommand` (`entry.go:862`); `command` is a synonym of `command_name`
  (either alone works; an equal pair is accepted, differing values error `command и command_name должны совпадать`,
  `entry.go:919-921`), downstream input goes in `parameters` (plain JSON object, not a JSON string on raw MCP), `timeoutMs` (1000..600000,
  `checkTimeoutMs` `schema.go:383`) bounds the whole call — preparation (`resolveServer`, catalog/quarantine reads,
  nested `describe_commands`, preflight, rate limit, slot wait) plus `tools/call` — through one `callCtx`
  (`callCtxFor`, `budgetExpired`, `remainingTimeoutMs`); early validation runs before the budget, an expired
  preparation budget sends no `tools/call`, a client `context.Canceled` does not mark a refusal, local refusals go to
  Stats/raw through `recordLocalRefusal` (12 reasons, `trimPartialSecretSuffix`, `CleanLabel`) and the answer names
  the limit actually used in `_meta.timeoutMs` (`withTimeoutMeta` `result.go:385`); `timeoutErrorResult`
  (`entry.go:1430`) adds `_meta.timeoutMs` to real timeouts and to pre-call `timeout`/`slot_timeout` refusals
  when a limit applies (other pre-call refusals carry none).
  `envelope: true` returns a stable envelope: after `strictArgs` and the boolean check,
  `wantEnvelope` (`invoke_result.go:24`) emits a defer calling `envelopeResultStages` (`:72`) via the handler's
  `invokeStages` (`:46`; `entry.go:903-912`) and the pre-trim `original` result, so every exit is wrapped
  (pre-defer `strictArgs`/non-boolean `envelope` errors stay bare `isError` without `StructuredContent`; a nil
  result from an internal failure such as `truncateResult` surfaces as an MCP protocol error with `(nil, err)` and
  no envelope). The envelope has 9 base keys `ok, server, command, ms, prepare_ms, upstream_ms, text, data, truncated`
  (+ `error` on failure, optional `tool_out` copied from `res.Meta[toolOutMetaKey]` at `invoke_result.go:122-124`,
  and optional `non_text_blocks`) in `StructuredContent` and the same compact JSON in `content[0].text`, preserving
  `IsError`/`Meta`; `ms` is total wall time, `prepare_ms` the time before the downstream call (or until an early
  refusal), `upstream_ms` the downstream call itself (0 when not reached), filled locally at `entry.go:1050` and
  for nested paths at `entry.go:1193-1195`. `wantEnvelope` accepts only a JSON boolean (absent/null/false = off,
  anything else is an argument error); `data` is `StructuredContent` with FastMCP's single `{"result":"<json>"}`
  unwrapped when the string parses to an object/array, else parsed JSON text, else absent (only `envelope.data`
  unwraps FastMCP); `decodeNestedStructuredDump` (`nested.go:971`) decodes with `json.Number` and rejects a trailing
  second value, so integers above 2^53 stay exact; `truncated` mirrors `_mcprig_truncated` or the `[обрезано: `
  marker in `text` (`envelopeData` `invoke_result.go:195`, `hasTruncatedMarker` `:247`), including a cut text
  `Content` beside a fitting small `structuredContent` that stays in `data`; `text` and `error` are scrubbed with
  `allSecrets` (another server's secret included). A local call
  runs through `callWithRetry` (`entry.go:1256`): only a request that provably never left (`notDelivered` `entry.go:1653`
  — failed dial or transport write) is repeated once after 250 ms; a break after it was sent returns the failure, and
  `droppedCall` (`entry.go:1678`) still drops the dead session so the next call reconnects. A path goes through
  `invokeNested` (`entry.go:1083`, `invokeNestedAt` `:1089`): `gatePath` (`permissions.go:70`) checks two layers, `observeNested`
  (`quarantine.go:127`) keys the lock by path, the slot belongs to the root server, the remaining timeout is passed
  inward, the outer level does not retry, and `restoreNestedAnswer` (`entry.go:1197`, impl `nested.go:795`) fetches an
  answer the inner set truncated before the outer cut. Nested preflight uses `preflightError` and scrubs its refusal
  with `allSecrets` (`entry.go:1160-1161`); `recordNestedCall` (`entry.go:1232`) scrubs with `e.secretList()` plus
  `m.allSecrets()`.
- `invoke_many` (`manager.go:828`) → `invokeMany` (`invokemany.go:66`): array in `calls` order, a failure keeps its slot
  with `ok:false`, one downstream `isError` does not cancel siblings; per-call `timeoutMs`, and a fan-out budget of
  `max(requestTimeout, max(calls[i].timeoutMs))` created only when `requestTimeout > 0` (`invokemany.go:98-108`) — with 0
  the batch has no shared deadline, so a call without `timeoutMs` is not cut by a neighbour's limit; `timeout_ms` per
  entry names the limit that call actually ran under, the budget sits in `_meta`. Each element's `command_name` may
  also be passed as `command`: either alone works, an equal pair is accepted, differing values error
  `calls[i]: command и command_name должны совпадать` (`invokemany.go:648-650`). Each entry's `result` comes from
  `unpackResult` (`invoke_result.go:18`) → `truncateValue` → `truncateResult`/`truncatedValue` (`toolout.go:71,842`):
  the surviving `StructuredContent` object (or the whole cut result when non-text blocks survive beside it,
  `truncatedValue`), a single text item as a string (including a structured text-fallback marker or a cut answer
  reduced to one text item), else the whole result object (policy/quarantine refusals, uncut 0/multiple `Content`
  items or non-text content within the cap); `envelope` is not accepted inside `calls` — any extra key rejects the
  whole batch in `parseManyCalls` before execution (0 upstream calls). Each entry's `timeoutMs` bounds its whole
  entry including `resolveServer` and preparation, and local refusals are recorded in Stats/raw (`recordLocalRefusal`,
  one per failed entry). `runManyCallAt` (`invokemany.go:667`) and `runManyNested` (`invokemany.go:798`) run
  `preflightError` (scrubbed with `allSecrets` at `:733-735`/`:860-864`) and `unpackResult`; `errorResultAnswer`
  (`invokemany.go:783-794`) keeps non-text attachments of an upstream `isError` result, and after `wg.Wait()` every
  failed entry's `error` is masked with `allSecrets` (`invokemany.go:231-236`). The assembled answer is then capped
  at `maxAllowedBytes` (`invokemany.go:243`) by `capManyBatch` (`invokemany.go:335`): a fitting shallow batch keeps
  pretty JSON, an over-cap batch is measured compactly and spills largest `result`/then `error` fields to tool-out
  (text keeps a 512-byte preview before the marker, `manySpillPreview` `:266`); markers degrade from full to short
  origin+canonical-path pointer (`manyShortRef` `:544`, `maxManyShortRef` `:537`) and then to the bounded no-pointer
  notice (`manySpillNoPointerNotice` `:279`), while a failed dump write uses the neutral failure notice
  (`manySpillFailureNotice` `:282`) and never turns the batch into an error; statuses stay on the wire and the fan-out
  remains a valid JSON array, and a fully failed batch's `IsError` survives the cap. A path
  entry is `runManyNested` (`invokemany.go:798`) with the same policy and
  quarantine, its slot counted by the root set, and the same nested restore (`invokemany.go:874`).
- `list_resources` / `read_resource` / `list_prompts` / `get_prompt` (`resources.go:109-181`), served as meta-tools and
  only for a server whose config names the kind in `Expose` (`resources.go:20`); `notExposed`
  (`resources.go:26-58`) names up to 5 usable servers that do expose the kind, counts another server's `skillsDir`
  through `skillsSource` (`:34-40`) for skill requests, and for skills gives the
  `read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})` hint (or the empty-set hint to add `expose` or
  `skillsDir`, `:47-53`); `read_resource` also serves a
  `skill://mcprig/...` URI from `uri` alone (no `server`): an own skill out of the live skill snapshot
  (`readOwnSkillResource` `resources.go:312`, shape shared with the resource handler as `skillContent` `skills.go:1199`),
  a nested set's `skill://mcprig/<server>/<name>/SKILL.md` through `readSkillResource`; the three
  missing-field cases (both empty, `uri` only for a non-skill resource, `server` only) have separate messages,
  and a `skill://` URI with a non-empty `server` is refused before `exposedEntry`/the `expose` check
  (`для ресурса скилла … параметр server не нужен`). `list_resources` lists only downstream resources and never
  the proxy's own `skill://` resources (protocol `resources/list` and `skills/list` serve those). In Code Mode
  (`execute`) `read_resource` returns the bare array `[{uri, mimeType, text|blob}]` (`blob` is base64; no `_meta`);
  raw MCP carries the same JSON in `content[0].text` without `structuredContent`.
  With `server` the answer is a JSON array (`[]resourceInfo` / `[]promptInfo`, empty `[]`, never `null`);
  without `server` an object keyed by server name (`collect` `resources.go:541`; `resourcesOf` `:463`,
  `promptsOf` `:501`), each value always an array, and when no server of the set exposes the surface the
  answer for resources is `{"resources": [], "hint": "..."}` (`resources.go:223-230`; the hint points to
  `skills/list`/protocol `resources/list` and the `read_resource` skill URI because `list_resources` never carries
  proxy skills) and for prompts `{"prompts": []}` — valid JSON instead of `{}`; a per-server `{"error": …}`
  entry and the all-failed `_errors` summary are scrubbed with `allSecrets()` (`resources.go:565-570,580`),
  since partial answers return `isError: false`.
  `list_resources` and `list_prompts` follow at most 20 pages of a downstream list: when a 21st cursor is
  still present the call fails with an incompleteness error (`ресурсы: больше 20 страниц resources/list —
  список неполон`, `промпты: больше 20 страниц prompts/list — список неполон`) instead of answering a
  partial catalogue. Retries and reconnects inside a page loop (`withSession` closures in `resources.go`)
  reset the collected slice on every attempt, so a reconnect never duplicates items.

Cap: `defaultMaxBytes = 32768`, `minMaxBytes = 256`, `maxAllowedBytes = 1048576` (`toolout.go:42-44`,
`schema.go:354`), validated by `resolveMaxBytes` (`schema.go:357-371`), which rejects a negative value, a positive
value over `maxAllowedBytes`, and a positive value below `minMaxBytes` (`maxBytes: минимум 256 байт; 0 = по
умолчанию (каталоги — без лимита)`). `0` means the tool's default: `defaultMaxBytes` for `read_resource`,
`get_prompt`, `invoke_command` and `invoke_many`, while `list_commands`, `describe_commands`, `list_resources`
and `list_prompts` skip the cap for `0`/absent; `list_servers` and `search_tools` accept no `maxBytes`. The
meta-tool descriptions advertise `256..1048576` (`manager.go:686,713,758,775,784,816,833,860`;
`resources.go:115,122,131,139,148,155,164,177`).

Argument errors: `strictArgs` (`schema.go:430`) rejects unknown top-level keys and turns `json.UnmarshalTypeError`
into a hint (`typeErrorText` `schema.go:416`, `valueKind` `schema.go:486`); `extraKeys` (`schema.go:494`) does
the same per `calls[]` entry; `parametersOf` (`schema.go:395`) accepts only an object or nothing.

Reload: `Reload` (`manager.go:334`) returns `ReloadResult` — `Generation`, `Applied`, `RestartNeeded`, `Err`;
`transportRestart` (`manager.go:518-555`) names the listener fields a running process cannot adopt — `host`,
`port`, `path`, `type`, `allowedHosts`, `toolOutBase`, `toolOutTtl`, `toolOutMax` and `setId` — and `keepLiveTransport` (`manager.go:563`)
puts the live block back so the manager reports only the transport that is really in force; `ReloadFailed`
(`manager.go:471`) records a rejected attempt; `publishSchema` reports schema bytes/tokens/tool count to `Stats`.
A dropped entry is retired at once (`manager.go:448-450`): new calls get `errRetired`, an in-flight connect is
cancelled, and a started tool call is left to run to its own deadline, its outcome journaled. A session with no
started call closes at once; otherwise it closes in a background goroutine after the last started call ends, and
`Manager.Close` waits for that goroutine. A late session from a cancelled attempt is closed before `close(a.done)`
(`entry.go:1903-1909`), and `conn.close`/`Manager.Close` wait on that signal, so a shutdown never returns while the
orphan session still owns a child. There is no fixed close window; a stdio child then gets a bounded graceful
close (closeGrace + groupGrace, `downstream/procgroup.go`) before the group is killed, record after record.

### Nested sets (`nested.go`)

A downstream whose initialize names it `mcprig` and whose catalog holds `list_servers` + `invoke_command` is a set
(`isSet` `nested.go:141`; an old set without `probe` still counts but is not expanded). Its servers are addressed as
`<set>/<server>`: `resolveServer` (`nested.go:168`) splits the path, an exact `m.find` name wins, at most four
segments pass, and the child is checked against the cached inventory. `nestedCall` (`nested.go:222`) calls the inner
`invoke_command` directly, so the outer level never retries a path call; read-only parts go through `nestedRead`
(`nested.go:240`), which retries once after a dropped session. Restoring an inner-truncated answer:
`restoreNestedAnswer` (`nested.go:795`) handles both formats: new structured
adapters (`nestedStructuredRef` `nested.go:907`) read `_mcprig_truncated.ref` only from `StructuredContent` (a
text-only answer whose JSON text carries the key stays text); `structuredTruncatedRef` (`nested.go:919`) accepts only
the full marker form (non-empty string `ref` plus non-negative integer `original_bytes`/`returned_items`/`total_items`
via `isJSONNumberValue` `nested.go:943`), so a foreign JSON with an incomplete key is left untouched. On a valid JSON
dump `decodeNestedStructuredDump` (`nested.go:971`, `UseNumber`) and `replaceStructuredResult` (`nested.go:987`)
rebuild `StructuredContent` plus compact `Content`, preserving `IsError`/`Meta` and dropping the inner header;
structured without metadata returns as-is. Text-only answers stay text-only: the old format (`nestedCutRef`
`nested.go:1005`: `_truncated`, last array element, or raw suffix) restores text through `replaceResultText`
(`nested.go:1467`); a text-fallback dump whose metadata kind is `call_tool_result_v1` is
restored as a typed result by `nestedRawTextDump` (`nested.go:859`), even when the intermediate wire had no
non-text blocks (attachment only in the inner dump); ordinary JSON text without that metadata stays text (including
any old marker), and already
delivered non-text blocks are kept on every annotation/replacement path (only the text marker and inner
`ref`/`?t=` are replaced when the dump is unavailable). `local_path` is never read — only `ref` is followed. Then `readNestedDump` (`nested.go:1051`) takes
either an absolute `http(s)://…/tool-out/…` URL or the legacy relative `/tool-out/…` form, with the dump as the last
path segment — the new `/tool-out/<set>/<name>` and the old `/tool-out/<name>` both pass (`dumpFromPath` `nested.go:1079`;
the marker host is not trusted: the HTTP read still goes to the configured host), with `dumpToken` (`nested.go:1090`)
pulling `?t=`. A stdio dump goes to `readLocalNestedDumpKind` (`nested.go:1108`): only a direct regular `<16 hex>.txt` in
one of two trusted roots, the outer tool-out or `toolout.Dir(platform.DefaultStateDir())` (`nested.go:1123`), each
checked by `toolout.TrustedDir` (`nested.go:1133`; real directory, owner, no group/other permissions) and opened
through `os.OpenRoot` (no traversal, no symlink), owner must be `toolout.AnonymousOwner` (`nested.go:1154`), and the
marker's non-empty `?t=` token must match the `.owner` sidecar in constant time (missing/wrong token refused, limit
16 MiB); the stdio marker carries `?t=<token>` (path followed by `?t=`). An HTTP dump goes through `fetchNestedDump`
(`nested.go:1188` — `GET /tool-out/<name>` on the configured host with `srv.Headers` through
`firstHopHeaders`: configured headers go only to the original request and are not replayed on redirect hops,
`SameHostRedirect` rejects cross-host, other-port and `https` → `http` redirects, 16 MiB, 30 s; the set listener
accepts the legacy path), and on failure keeps the cut answer with `annotateNestedCut` (`nested.go:1286`):
`annotateStructuredCut` (`nested.go:1428`) adds `note` inside `_mcprig_truncated` only for a map `StructuredContent`
carrying that map; it clones root and metadata (the original result is not mutated), preserves the numeric
metadata fields, drops the inner `local_path`/`ref` (useless and not to leak the inner host path/`?t=` token) and
re-serialises the text `Content` to compact JSON equal to `StructuredContent`, appending preserved non-text blocks.
Text-only answers and non-map structured results are never turned into a map (delivered non-text blocks stay beside
the annotated text); for old text answers `annotateNestedCut` uses `scrubNestedRef` (`nested.go:1328`:
linear `stripNestedSpillToken` (`nested.go:1393`) removes ALL `?t=<token>` occurrences, replaces inner ref/base
with a neutral placeholder, and `scrubLocalFileClausesInMarkers` (`nested.go:1345`) drops `локальный файл — …`
only inside recognized marker sections, preserving preview decoys) and appends a text note saying the
token/pointer was removed; branch C (`restoreNestedAnswer`, `nested.go:795`) uses the same scrub. The panel
scenario works because the nested stdio process writes to the default state tool-out; with other mismatched data
directories the dump is absent from both roots and restoration degrades to the note like an OAuth-only dump. A
transport/read error is neutral (`nestedReadError`/`nestedFetchError`, cause reachable via errors.Is/As), so the
failed restore's error text never names the internal URL/path/token; the ordinary marker in the answer still carries
its own `?t=` by design. OAuth credentials are not
replayed there, so an OAuth-only `/tool-out` degrades with the note. Inventory (`list_servers` with
`probe:false`) is cached 60 s, errors 15 s, one read bounded by 3 s (`nested.go:266-373`;
`nestedInventoryTimeout` is a package-var test seam, `nested.go:50`); a read
aborted by the caller is not cached, while the set's own 3 s timeout is a set
error cached for 15 s (`callerAborted`, `nested.go:382-391`). The path surfaces:
`listServers` → `expandServers` (`entry.go:600`), `nestedRows` (`nested.go:447`), `nestedInfo`
(`nested.go:525`, `kind`/`chain` and `_meta.chainError`); `listCommands` → `commandsForDetail` (`result.go:178`,
`result.go:178`) → `nestedCommands` (`nested.go:559`) and `_meta.chain`; `describeCommands` → `describeNested`
(`schema.go:165`, `schema.go:275`; `nestedDescribe` `nested.go:659` copies each schema as
`json.RawMessage`, so the inner hop loses no digits); `invokeCommand` → `invokeNested` (`entry.go:1083`, `invokeNestedAt` `entry.go:1089`, two-layer
`gatePath` `permissions.go:70`, lazy `observeNested` `quarantine.go:127`, slot by root server, `maxAllowedBytes` in,
caller `maxBytes` out); `invokeMany` → `runManyNested` (`invokemany.go:798`). Nested rows keep the outer health
matrix: `nestedHealth` (`nested.go:89`) turns unknown/old `unknown:true` rows into `healthy:null`, preserves
`state: "unloaded"`, and `nestedRows` falls back to `hint` when the inner description is empty; `serversView`
(`nested.go:109`) carries `approval_mode`. Search:
`indexNestedSet`/`indexNestedPath`/`indexNestedChildren` (`search.go:1473/1115/1139`), `completeNestedCalls`
(`search.go:1606`). Limits: 8 servers per level, 2000 documents per set, two nested levels; `nestedDepth` (`nested.go:116`)
enforces `depth` 1..2.

- **R4 redaction, envelope, preflight and warm outcomes (2026-12-31).**
  `internal/redact` masks JSON numbers whose literal matches a secret
  (`maskNumeric`/`maskNumberText`, `redact.go:362,415`) to `"***"` keeping
  JSON valid; non-secret numbers stay exact via `json.Number`. `envelopeResult`
  (`invoke_result.go:56`) keeps `content[0]` as the JSON envelope, preserves
  non-text MCP blocks after it (`nonTextContent`) and adds `non_text_blocks`
  only when present. `preflight.go` accepts required `const: null` (`propertyAllowsNull`
  checks `const` first, wrong value refused in `paramTypeIssues`) and
  `declaredParamKey` keeps `patternProperties`-matched keys in the hint.
  `resourcesOf`/`promptsOf` (`resources.go:463,501`) reject nil elements as
  local server errors. `skillQuarantine` (`skills_quarantine.go:76`) takes ctx
  and waits with `UpdateSkillsContext` without holding `m.lockMu`; `observe`/`observeNested`
  (`quarantine.go:49,144`) classify caller cancellation. Warm outcomes live per
  fingerprint in `embCache.outcomes` (cap 8, `warmOutcome`,
  `search.go:631-679`) consumed by `refreshVectors` (`warm.go:324`);
  `runManyCallAt` (`invokemany.go:667`) is the production path (test-only
  wrapper removed); `DenyReasonFor` dropped an unused argument (rules unchanged).

## Flow

Client → `httplisten` → `m.Server()` → receiving middleware `traceCalls` (`trace.go:95`) → meta handler → downstream
and back.

1. Trace: only `tools/call` (`trace.go:97`). `traceparent` from `_meta` (`trace.go:28`) becomes the parent span
   (`spanContextOf` `trace.go:46`); version must be `00`, flags must not be `ff` (`trace.go:46`). Without an exporter a
   child span id is still minted so the client trace does not break at the proxy (`trace.go:115`, `childOf`
   `trace.go:151`). `recordOutcome` (`trace.go:170`) puts only the error type into the span — upstream error text may
   repeat secrets.
2. Validation: `strictArgs` (`schema.go:430`) → `resolveMaxBytes` (`schema.go:357`) → `m.find(server)`
   (`manager.go:915`) → `srv := e.server()` as the call's snapshot (`entry.go:251`); `usable`
   (`entry.go:1752`) rejects a disabled or broken server and `serverProblem` (`entry.go:1754`) names it.
3. Quota before any session exists: `throttle` (`manager.go:900`) → `rateLimits.allow`
   (`ratelimit.go:163`). Identity is the key fingerprint, else peer address, else `"stdin"` (`identityOf`
   `result.go:280`); a refused call cancels its reservation so it costs no token (`ratelimit.go:190-193`) and
   records `Stats.RecordThrottled` (`manager.go:910`).
4. Policy: `gate` (`permissions.go:52`) answers from **one** config snapshot — `config.DenyReason` for the lazy-mcp
   `permissions` block (`permissions.go:18`), then `callerProfile` (`permissions.go:32`), which finds the key by
   fingerprint in `cfg.Transport.KeyProfiles`, never by display label. A profile only narrows; a missing profile block
   denies everything (`permissions.go:61`). Denial returns `blockedResult` (`permissions.go:87`): `IsError` plus
   `Meta["lazyMcpPolicy"]="blocked"`.
5. Catalog/quarantine: `toolForCall` (`quarantine.go:252`) re-reads `tools/list` when the cache is empty and quarantine
   is on, then rejects an unknown name with an optional `; возможно, вы имели в виду: …` line from
   `suggestToolNames` (`suggest.go:99`, cached catalog only; quoted with `strconv.Quote` and scrubbed) —
   a cold cache must not open a bypass. A catalog read error is scrubbed (`config.ScrubSecrets`) and keeps its
   cause through `scrubErr` (`quarantine.go:260-261`, `errors.Unwrap`/`errors.Is`). Nested tool names, a nested
   quarantine descriptor check and unknown `resolveServer` children give no name suggestions. `quarantine`
   (`quarantine.go:215`) denies when the descriptor hash differs from the approved one, and also when
   `tools.lock.json` is unreadable or was not written — unknown state is a refusal (`quarantine.go:224-243`);
   both the changed-descriptor and lock-failure messages are scrubbed with `m.allSecrets()`, and server/tool
   names escape `\r`/`\n` through `nameEscaper` (`quarantine.go:353`, used in `quarantineMessage` `:354` and
   `lockFailureMessage` `:360`). `q-quar-text`: `quarantineMessage` (`:357`) and `skillQuarantineMessage`
  (`skills_quarantine.go:37`) name server/tool and both short hashes and ask for an operator in the panel or the
  host owner, with no shell command; `toollock.Message`/`SkillMessage` stay unchanged for the panel and CLI. The record itself comes from `lockFile`
   (`quarantine.go:172`), which opens the file every call, re-parses only when mtime/size changed, and never caches an
   error. First appearance is auto-approved by `observe` (`quarantine.go:49`); a changed hash is stored in `Seen` and
   not approved (`quarantine.go:67`). A tool the live catalog no longer lists keeps its
   record and is marked `stale` instead of deleted, so approvals and pending
   waits survive a disappearance; the panel lists live pairs only. A missing
   `tools.lock.json` logs a warning, and an unreadable one makes `changedTools`
   (`quarantine.go:286`) mark every tool changed (fail-closed). Right after it the single preflight
   `preflightError` (`preflight.go:77`) runs for `invoke_command`, nested paths (`invokeNested`, `entry.go:1083`),
   and every `invoke_many` entry (`invokemany.go:733`, `:860`): it calls `requiredParams` (`preflight.go:21`) and
   `paramTypeIssues` (`preflight.go:574`) on the cached `inputSchema` (`entry.go:1015`). A missing argument (a
   required `null` counts as missing only when `propertyAllowsNull` `preflight.go:207` is false — `nullable`, a
   `null` type/list, an `enum` with JSON `null` (the string `"null"` does not count), or a recursive
   `anyOf`/`oneOf` null branch accepts it) and a top-level value contradicting a simple property type or a simple
   string `enum` (`paramEnumIssues` `preflight.go:625`) are refused
   before a slot is taken; with no schema, no `required` list or no simple property type the check is skipped
   (never a wrong refusal). The answer names the fields and carries the finished call (`callExample`
   `preflight.go:220`, `paramsObject` `:206`) with `<placeholder>` values: only keys declared in `properties` or
   `required` are kept (`schemaProperties` `preflight.go:293`, `requiredNames` `:46`), a value that failed the
   type/enum check becomes `<name>`, and keys outside `properties ∪ required` are listed separately with the
   `additionalProperties` verdict (`unknownParamNames`/`unknownKeysLine` `preflight.go:325,476`: the line names
   `true`/`false`/absent/non-bool/schema and known keys, ending `Вызов отклонён локально...`). Unknown keys alone
   fail preflight when the schema declares `properties` and does not set `additionalProperties: true`
   (`unknownKeysStrict`/`schemaHasUnresolvable` `preflight.go:400,428`; wording `неизвестные параметры: схема
   перечисляет только properties` or `... (схема запрещает additionalProperties)`); an exact case/`_`/`-` typo
   of exactly one declared property still fails with a hint
   (`неизвестный параметр ...`) and a `<name>` placeholder; top-level
   `anyOf`/`oneOf`/`allOf` skips flat `required`, unknown-key and typo checks but keeps type checks; names are
   checked against `properties`, `required` and top-level `patternProperties` (`schemaPatterns`
   `preflight.go:345`: matching keys pass under `additionalProperties: false`, only top-level names are matched,
   malformed patterns disable the unknown-key refusal; `unknownParamNames` `preflight.go:320`). The refusal is scrubbed with `m.allSecrets()`
   before `errResult`: local `entry.go:1015-1016`, nested `entry.go:1160-1161`, `invoke_many` local/nested
   `invokemany.go:733-735`, `:860-864`; the same scrub covers the `resolveServer`/`toolForCall` errors
   (`entry.go:961,994`) and the nested `nestedTool` error (`entry.go:1124`), so a server, tool or required name
   matching a server secret is masked. `requiredNames` skips a schema with `anyOf`/`oneOf`/`allOf` on top (a
   flat `required` list means nothing there), and `paramTypeIssues` skips a property carrying alternatives,
   `enum`/`const`/`$ref`, a type list or an unknown type (`simpleSchemaType` `preflight.go:545`, `valueMatchesType`
   `:347`; a `null` optional value is not a type error).
6. Slot: `m.slots.get(srv.Name)` (`entry.go:1026`, nested `entry.go:1170`); waiting honours the call context. `callCtxFor`
   (`entry.go:1338`) uses the caller's `timeoutMs` when set and `callCtx`'s `cfg.RequestTimeout` (`entry.go:1330`)
   otherwise; `callTimeoutMs` (`entry.go:1357`) reports which limit applied — the call's own wins over the set's, `0`
   means no limit — and `withTimeoutMeta` (`result.go:385`) puts it into `_meta.timeoutMs` after truncation. A
   sandboxed server gets its own shorter `srv.CallTimeout()` inside `callTool` (`entry.go:1490`, limit at
   `entry.go:1522`); `detachCall` (`entry.go:1565`) keeps the call's own deadline, and an expiry of either
   deadline drops the shared session (`entry.go:1535-1538`, `1549-1550`) so a hung task does not pin the session or
   stdio child; parallel calls of the server (up to four) are interrupted too, and a sandbox timeout drops the same
   session.
7. Downstream: `callWithRetry` (`entry.go:1256`) builds `mcp.CallToolParams{Name, Arguments, Meta: traceMeta(ctx)}` —
   only `traceparent` crosses down (`traceMeta` `trace.go:85`) — then `callTool` (`entry.go:1490`) → `e.conn.session` → `dialFor`
   (`entry.go:1307`) → `downstream.Connector.Connect`.
8. Retry: `retryableCall` (`entry.go:1637`) qualifies only a request that provably never left — `notDelivered`
   (`entry.go:1653`): a dial/write `*net.OpError` without a timeout, a stdio write or `fork/exec` `*fs.PathError`,
   `EPIPE`, `io.ErrClosedPipe`. Any result including `isError`, a context error, a net timeout, and a break after the
   request was sent (`ErrConnectionClosed`, EOF, read reset) are not repeated. The repeat drops the session and waits
   `invokeRetryDelay = 250ms` (`entry.go:35`, `entry.go:1270`). `callTool` still calls `droppedCall` (`entry.go:1678`)
   on a wider set of failures, and drops on `context.DeadlineExceeded` as well (`entry.go:1549`); drops go through
   `dropSessionIf(e, sess)` (`entry.go:317`, `entry.go:1550`) so only the
   failed session is closed and a concurrent reconnect keeps its cache.
9. Back: `scrubSecrets` (`redact.go:164`) masks `e.secretList()` (env/headers, OAuth `clientSecret` and current
   plus up to four historical access/refresh token generations, `redact.go:27-161`) through `internal/redact`
   (`CallToolResult` `internal/redact/redact.go:219`, `Content` `:61`, `ResourceContents` `:196`,
   `Structured` `:244`, `Meta` `:22`): every MCP `Content` type, `StructuredContent` and the result's
   top-level `Meta` at any depth
   (sensitive key names mask their value too, shape and non-string types stay; binary data/Blob untouched);
   unknown content types stay, nothing is mutated unless a value changed, and a `Meta`-only change copies the
   result and returns a new pointer. `ScrubCallToolResult` (`redact.go:170`)
   exports the same walk for the panel's browse/probe; a nested restore re-scrubs the restored text — **before**
   the counter (`entry.go:1236-1248`), so a key repeated in an upstream error reaches neither
   stats nor the tool-out dump; counting uses the real server name (`entry.go:1247`). The
   protocol `err` is scrubbed the same way before it leaves `callWithRetry` (`entry.go:1256`):
   it goes into the model's context through `errResult` (`result.go:375`) and into the
   counter as `recErr`.
10. Cap: `truncateResult` (`toolout.go:71`) dispatches a structuredContent answer to `truncateStructuredResult`
    (`toolout.go:213`), a text-only answer to `truncateTextResult` (`toolout.go:573`), and anything else to the raw
    fallback (`truncateRawResult` `toolout.go:595`); every path that overflows spills to the tool-out directory with
    an owner sidecar (key fingerprint and random per-dump token, `newDumpToken` `toolout.go:1064`). For
    `structuredContent` the cap measures the compact JSON of the returned `structuredContent`: when both that compact
    structure and text `Content` fit, the result is untouched. If the compact structure fits and only a large text
    `Content` is over, `truncateTextAnswer` (`toolout.go:581`) dumps the full original text and cuts only `Content`
    to one `TextContent` with the marker, leaving `StructuredContent` as the original object (no
    `_mcprig_truncated`); non-text `Content` over the cap or an unencodable `StructuredContent` goes to
    `truncateRawResult` (full raw envelope in the dump; text preview plus any non-text blocks that fit in the reply,
    `StructuredContent` nil, and the `_meta["mcprig/tool-out"]` pointer). When the compact `structuredContent` itself exceeds the cap, the full compact JSON is spilled first
    (`spillOverLimit` `toolout.go:639`) and `truncateStructuredTree` (`toolout_truncate.go:44`) cuts a copy: if the
    root is a map and its skeleton with `_mcprig_truncated` fits, array lengths shrink to the longest fitting
    prefixes while all map keys and values stay intact, and the reply carries the same map in `StructuredContent`
    plus one `TextContent` holding its equal compact JSON; otherwise (non-map root or skeleton too large) the reply
    is an honest text-only cut of the compact JSON (`cutTextWithSpill` `toolout.go:557`, `StructuredContent` nil,
    with the `_meta["mcprig/tool-out"]` pointer) with the full compact JSON already in the dump; mixed-result text
    fallback `textFallbackCut` (`toolout.go:322`) sets the same pointer. Text-only answers are joined (`joinText` `toolout.go:94`) and
    cut on a UTF-8 (best-effort word) boundary by `fitCut` (`toolout_truncate.go:666`), the marker counting toward
    `maxBytes`; if even the marker alone exceeds a tiny cap, the marker with X=0 is returned (valid UTF-8, possibly
    over cap). `writePayload` (`toolout.go:874`) streams joined text or the encoded result for the raw fallback;
    `structuredCutNote` (`toolout.go:54`) remains for nested restore/tests.
    The dump marker names the local absolute path only for a local client — empty `stats.ClientAddr`
    (stdio/non-HTTP), `localhost`, a loopback IP (`127.0.0.0/8`, `::1`), or a same-host HTTP peer whose IP equals the
    local address of the accepted socket via `http.LocalAddrContextKey` (`isLocalClient` `toolout.go:661`; a coarse
    divider, so a loopback reverse proxy is local); Host/X-Forwarded-For are not trusted for this. Local clients also
    get the path in `_mcprig_truncated.local_path` / the text marker (`локальный файл — <path>, полный ответ —
    <URL>`); remote clients get only the URL, or "полный ответ недоступен удалённому клиенту" on a non-URL set.
    `locateToolOut` (`toolout.go:704`) and `toolOutTarget.marker` (`toolout.go:722`) build the marker;
    `toolOutURL` (`toolout.go:830`) builds `/tool-out/<set>/<name>?t=<token>` (a manual
    serve without a set id keeps legacy `/tool-out/<name>?t=<token>`), absolute
    (`scheme://host[:port]`) when the set advertises it (`Manager.ToolOutBase`):
    the base keeps the public URL's scheme (an `https` public address stays
    `https`) and an explicit port, appends no set port when the public URL names
    none, and drops an unspecified host (`0.0.0.0`, `::`, `::0`) in favour of
    the bind address; with no base, the marker is built from the Host of the
    request that carried the call — its host name kept, its port replaced by
    the port the listener actually bound (`guard`) — so a wildcard-bind set still names the
    address the client used, on the port the set actually listens on, instead
    of a relative one resolved against the panel origin; stdio, or an empty or
    invalid Host, keeps the relative form. `toolOutRef` (`toolout.go:796`) is kept only for tests; production never
    calls it. `invoke_many` uses `unpackResult` (`invoke_result.go:18`, via `truncateResult` and `truncatedValue`
    `toolout.go:71,842`: the cut
    `StructuredContent` object, a single text item as a string, else the result object) per entry and
    `capManyBatch` over the assembled fan-out (`invokemany.go:335`) with `maxAllowedBytes`; the fan-out JSON array
    stays valid JSON (statuses kept, largest element result/error spill to tool-out), and a fully failed fan-out
    keeps `IsError`. Both the dump and its
    `.owner` sidecar are opened with `O_CREATE|O_EXCL` (`toolout.go:1012,1040`): `os.WriteFile` would follow a symlink
    planted in the dump directory and truncate someone else's file. Over stdio (and on an open HTTP set) the marker
    keeps the local path and appends `?t=<token>`: there is no `/tool-out` listener to ask, and a nested outer set
    checks that token against the `.owner` sidecar before restoring the dump.

A path (`server: "<set>/<server>"`) leaves the local `callWithRetry` out: after step 6 `invokeNested`
(`entry.go:1083`, `invokeNestedAt` `:1089`) resolves the child, checks the two-layer policy, reads the descriptor lazily for the lock, and calls
the inner `invoke_command` once (`nestedCall` `nested.go:222`); the inner set runs its own steps 1–10. The outer level
then restores an answer the inner set truncated (`restoreNestedAnswer` `entry.go:1197` → `nested.go:795`: a full `_mcprig_truncated` marker in map `StructuredContent`, raw mixed structural dump, old text marker as text, or a raw mixed text-fallback dump as a typed result; never `local_path`), keeping already delivered non-text blocks, truncates
it with its own `maxBytes` and stamps its own `_meta.timeoutMs`, having passed the remaining timeout inward. Steps
9–10 still apply at the outer level, and the counter carries the full path.

## Integration

Consumers: `cmd/mcprig/main.go:368` (HTTP `serve`), `:865` (`stdio`), `:953` (`SetupTracing`), `:661-721` (SIGHUP
reload loop and `ReloadResult` written to `reload.status`), `cmd/mcprig/warm.go:169` (`warmLocal`, the `warm` command). `internal/manager`
imports it in a test only.

Internal packages: `internal/config` (`Config`, `Server`, `Permissions`, `Profile`, `RateLimit`, `config.DenyReason`,
`srv.Secrets()`, `Server.Expose`, `Server.CallTimeout()`); `internal/downstream` (`Connector`, `EnvFor`, and the
`OnSandboxApplied`/`OnSandboxFallback`/`OnToolsChanged` hooks installed in `New` (`manager.go:191`; hook bodies at lines 222–246));
`internal/stats` (`Recorder`, `ClientKey`, `ClientAddr`, `ClientFrom`, `ServiceCall`, `Schema`, `TokensOf`,
`RecordThrottled`); `internal/toollock` (`UpdateContext`/`UpdateSkillsContext` with `defaultLockWait` 10 s wrappers for legacy `Update`/`UpdateSkills`, `Read`, `ReadFile`, `Hash`, `Key`, `Message`; `observe`/`updateDoc` take the call context and never proceed without a lock); `internal/toolout`
(`Dir`, `Base`, `AnonymousOwner`, `OwnerPath`); `internal/redact` (`CallToolResult`, `Content`, `ContentList`,
`Meta`, `ResourceContents`, `Structured`, `SchemaValues`). Tests `metadata_redact_test.go` pin metadata masking
on list/describe/search/resource/prompt surfaces; `secrets_scrub_integrity_test.go` pins the scrub through
`invoke_command` (secret names, URL password, short token boundaries, top-level `Meta`);
`preflight_test.go` pins missing required arguments and `TestRequiredParams`; `preflight_types_test.go` pins
missing/type preflight, top-level type and required-list skip with alternatives, nullable required `null`
(`nullable`, type lists, `enum` JSON `null` vs string `"null"`), `$ref` skip, nested fields untouched,
required keys and placeholders in the example, and unknown-key verdicts; `preflight_scrub_test.go` pins
secret-name scrubbing in local and nested preflight refusals and the unknown-server resolveServer error.
`server_health_test.go` pins the health matrix and `formatLastError`; `timeout_cancel_test.go` pins session
drop on a call deadline; `invoke_result_test.go` pins the `envelope` shape/scrub and `unpackResult`;
`list_servers_wire_test.go` pins the JSON field shape (`healthy:null`, always-present `state`/`tools`/
`description`, `approval_mode`, `last_error*`); `snippets_test.go` pins the JS snippets in `manager.go`
(`parseMcpCatch`/`unwrapMcpOk`) against `skilldata/mcprig-usage/SKILL.md` and runs them through a Node harness;
`nestedrestore_test.go` covers branch C/`stripNestedSpillToken` (all `?t=` occurrences, honest text note) and the
inner `local_path`/`ref` cleanup; `trim_partial_secret_test.go` pins the 4–7-byte `trimPartialSecretSuffix`.

External: `github.com/modelcontextprotocol/go-sdk/mcp` v1.9.1-0.20261127104346-48c1dd0dd3b1,
`go.opentelemetry.io/otel` with `sdk/trace` and
`otlp/otlptrace/otlptracehttp`, `golang.org/x/time/rate`.

Coupling to watch: `healthconst.TTL`/`healthconst.Timeout` (`internal/healthconst`) — единственный источник для
прокси и панели (`internal/manager/health.go` алиасит их), поэтому расходиться в том, кто здоров, им не из чего.
