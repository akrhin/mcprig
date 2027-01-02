# Changelog

Notable changes to mcprig, newest first. A release is cut from a git tag;
GitHub (`akrhin/mcprig`) is the public reference and carries the same archives
as the repository the project is built in.

Format: Keep a Changelog 1.1.0, SemVer — https://keepachangelog.com/en/1.1.0/
and https://semver.org/.

## [Unreleased]

### Added

- `search` gains `query_embed_timeout` and `rerank_timeout` (Go durations, default `4s` each; absent, empty or `0s` use `4s`, malformed or
  negative values refuse the save naming the field; every request is capped at 8 s inside the 10 s budget). A layer timeout returns the
  computed order with that layer `unavailable` (`dense_error`/`rerank_error`), without retry or pause; `dense` also reports `skipped` when
  it was expected (`applied`, or `warming` with `read_only: true`) and the final pool is empty.

- `search_tools` gains `read_only` (only tools whose upstream explicitly sent `readOnlyHint: true`, default-deny): filtering runs before
  the top-30 slice in both lists, the merged pool is cut to 30 before rerank, and a final filter runs before safe-intent ordering and
  `limit` while the dense cache and fingerprint stay over the full catalog; an empty read-only result gets its own `hint`. Results carry
  unverified `readOnlyHint`/`destructiveHint` (`null` without `annotations`, `false` when `readOnlyHint` is absent), nested annotations
  included and scrubbed.

- `list_commands` entry-shaped answers (default, `brief`, `full`) always carry `annotations` (secret-scrubbed object or `null`);
  `names`/`signatures` stay string arrays; `brief` keeps the first line cut to ≤80 runes at a word boundary with no ellipsis, `signatures`
  lists required parameters only, and only explicit `detail: "full"` (not lowered by `MCPRIG_LIST_DETAIL_MAX`) adds `inputSchema`; nested
  paths never carry schemas.

- `invoke_command` accepts `envelope: true` and returns a stable flat envelope — `ok`, `server`, `command`, `ms`, `prepare_ms`,
  `upstream_ms`, `text`, `data`, `truncated`, plus masked `error` on failure and optional `tool_out` — as `structuredContent` and the same
  valid compact JSON in `content[0].text`; `ms` is the total wall time, `prepare_ms` the time before the downstream attempt (or to an early
  refusal), `upstream_ms` the downstream attempt itself (`callWithRetry` — dial, retry, call, masking and stats inside it — or
  `nestedInvoke` for a nested path; `0` when no attempt started), so truncation and later processing leave `ms` ≥ `prepare_ms + upstream_ms`
  (all rounded to whole ms, never negative). `text`/`error` are masked with the whole set's secrets, `data` unwraps one FastMCP
  `{"result": "<json>"}` or parses JSON text and is masked structurally, `truncated` covers every cut branch, and `isError` is preserved
  (in Code Mode failures still throw with the envelope in `e.message`). `content[0]` is the JSON envelope and non-text MCP blocks
  (images, audio, embedded resources) are preserved after it in `content`, counted by the optional `non_text_blocks` field (present only
  when such blocks exist; nine base keys, ten with `error`, plus optional `non_text_blocks`/`tool_out`); a JSON number matching the
  secret inventory becomes the string `"***"` while other numbers stay exact via `json.Number`. Text, mixed and raw spills share one
  machine-readable pointer `_meta["mcprig/tool-out"]` (`original_bytes`, `kept_bytes`, `local_path` for local clients only, `ref` when
  reachable, and for an HTTP URL `url` equal to `ref` plus `auth` `Authorization: Bearer <ключ набора> + ?t=<токен выгрузки>`; the real
  set key never appears), copied into the envelope as `tool_out` when present (text, mixed-fallback and raw-fallback spills; a
  structured cut keeps its pointer only in `_mcprig_truncated`); the marker `[обрезано: …]` carries the same Bearer instruction
  (`URL: Authorization: Bearer <ключ набора> + ?t=<токен t>`) for clients that read no `_meta`. `maxBytes` bounds the inner result before
  the envelope is built, so `content[0]` may exceed it by wrapper fields (it is not a total wire limit with the envelope on). A dump write
  failure after a completed upstream call keeps the upstream outcome with a bounded preview and `[обрезано: полный ответ не сохранён —
  ошибка выгрузки; вызов выполнен, не повторяйте]`, `truncated: true`, no `tool_out` and no dump.

- `/api/state` adds `authMode` (`none`, `proxy`, `password`, `proxy+password`); the panel shows and handles **Logout** only for password modes via `POST /api/logout`; password login keeps a safe local `next` deep link (query and `#fragment`) through one static script allowed by CSP hash. An empty `list_resources` aggregate (no `server`, no server exposes resources) carries a string `hint` pointing to `skills/list` and `read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`; `list_prompts`, non-empty answers and the `resources` array contract are unchanged, and skill bodies are never embedded there.

### Changed

- Meta-tool descriptions and `inputSchema` for all ten tools are rewritten to TDQS v1.3: exact return shapes in Code Mode (`execute`)
  versus raw MCP (`content[0].text` JSON; the eight JSON tools set no `structuredContent`; protocol `_meta` is visible only on raw
  `result._meta`), `parameters` as an object (a JSON string is rejected on raw MCP), polymorphic `maxBytes` text cuts (`maxBytes` is
  256 to 1048576; `0` stays the default 32768 for `invoke_command`/`invoke_many`/`read_resource`/`get_prompt` and "no cap" for catalog
  tools, while a positive value below 256 is refused as `maxBytes: минимум 256 байт; 0 = по умолчанию (каталоги — без лимита)`, a
  negative one as `maxBytes: не может быть отрицательным` and one above 1048576 as `maxBytes: допустимо не больше 1048576 байт`; when
  even the compact worst-case `/tool-out` URL marker cannot fit `maxBytes` on HTTP, the call is refused locally BEFORE the upstream
  (`maxBytes: URL выгрузки не помещается … вызов не отправлен`; no call, no dump), the same precheck applies to a local client's dump
  path and `invoke_many` conservatively refuses every element before any call; an unexpected post-call overflow keeps the dump and
  pointer and honestly says the pointer does not fit, without advising a repeat; a manual `transport.toolOutBase` must be absolute
  http/https with a host and no userinfo/query/fragment, and an invalid value is rejected or dropped rather than placed in a marker),
  FastMCP/envelope
  details, and checkable JS `parseMcpCatch`/`unwrapMcpOk` snippets replace the misleading boilerplate; input schemas stay flat (no top-level
  `anyOf`), and the built-in `mcprig-usage` skill is updated to the same contract.

- Meta-tool error texts no longer start with `Error: ` (the MCP result keeps `isError: true`); unknown servers list all up to 20 or the
  first 20 plus `… (показаны первые 20 из N)` with up to three unquoted close-name hints, unknown local tool names suggest up to three
  cached-catalog names (no dial, `strconv.Quote`-quoted and scrubbed), nested/`resolveServer` errors offer no hints. MCP quarantine refusals
  of tools and skills ask for an operator in the panel or the host owner instead of naming `mcprig approve`; the panel and CLI keep the
  command. Differing `command`/`command_name` are refused as `command и command_name должны совпадать` (in `invoke_many` entries with the
  `calls[i]: ` prefix); equal values and either key alone still work, and a call with neither keeps `укажите command_name (или command)`.

- `describe_commands` overview (without `command_names`) reads no schemas and carries `annotations` (object or `null`), while
  `command_names` entries add `changed: true` for a raw descriptor hash differing from `tools.lock.json` (absent on success, nested paths
  never marked; an unreadable lock marks all); `missing` lists names absent or hidden by policy/profile, not schema-less tools; `server` is
  required and extra keys are rejected. Quarantine drift marking is the same in `list_commands`, `search_tools` and `describe_commands`: raw
  descriptor before scrubbing, nested hits unmarked with a healthy lock, an unreadable lock marks every final hit, tools stay visible with
  unchanged scores.

- `list_servers` reports an explicit health matrix: `healthy` is nullable (`null` when `unknown: true`), `state` is always `ready`,
  `error`, `unknown` or `unloaded`, `probe: false` is not healthy, `probe: true` only initializes and reads `tools/list` (never calls
  tools), `approval_mode` is top-level, and `last_error`/`last_error_at` are paired (≤500 runes, masked at write and read; sticky after
  later successes or idle unload, so they do not mean a current failure); a `url` userinfo password is masked, a rejected config wins over
  `disabled`/`probe: false`, and `tools`/`description` are always present.

- `invoke_many` entries return `result` in the same unpacked form as `invoke_command`/Code Mode: the whole `CallToolResult` whenever
  `structuredContent` comes with a surviving non-text block (cut or uncut; policy/quarantine refusals and zero/multiple content items
  included), otherwise `structuredContent` directly (or the shortened object with `_mcprig_truncated`), a string for a single text item;
  a downstream `isError: true` result with a non-text block keeps a bounded `result` in that shape beside `ok: false` and `error` (plain
  text-only errors keep `result: null`; a failed cut/spill leaves `[обрезано: результат ошибки не удалось сохранить — вложение
  недоступно]`), and a spill-write failure after an entry's upstream answered keeps that entry's upstream status with a bounded preview
  and `[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]`, no `error` and no dump; a batch defensive
  fallback embeds the real spill pointer from `_meta` into the string element. An over-cap batch (1048576 bytes) is still a valid JSON
  array of `manyAnswer` entries with no `structuredContent`: `ok`, `server`, `command_name`, `ms`, `timeout_ms` and `error` stay on every
  entry, only `result` (then `error`) values are shortened — dumped to `tool-out/` and replaced by a marker with up to 512 bytes of
  original text before it (structured/non-text values get the marker alone), degrading to a short origin plus canonical `/tool-out` path
  and dump token when the full marker does not fit, then to the honest no-pointer notice
  `[обрезано: результат выгружен; указатель опущен из-за лимита ответа]`; a failed dump write never fails the batch and leaves
  `[обрезано: результат выгружен не полностью — выгрузка недоступна]`, status fields are the floor, downstream calls are not repeated
  and `isError: true` of a fully failed batch survives; `envelope` stays `invoke_command`-only and inside `calls` rejects the whole batch
  before execution.

- The search pipeline's shared 10 s budget starts after catalog collection (the cold catalog keeps its own 4 s budget, now also covering nested `root/child` path resolution); nested `describe_commands` enrichment is bounded by the remaining pipeline budget and expiry keeps ready hits with pending entries; `searchCat`'s 15-minute TTL applies to persisted snapshots while a loaded server's catalog is invalidated live; parallel catalog warm-ups keep an outcome per fingerprint (up to 8), so a timeout of one ends `warming` without a pause while another's success neither hides it nor leaves it `warming`.
- `_meta.timeoutMs` is returned on real call timeouts and on pre-call `timeout`/`slot_timeout` refusals (ordinary non-timeout refusals carry no `_meta`); envelope, FastMCP and preflight JSON decode numbers with `json.Number` (trailing JSON is rejected), so integers above 2^53 stay exact; preflight accepts top-level `patternProperties` matches under `additionalProperties: false`, checking only top-level key names (values, required keys inside patterns and nested objects are not checked; a malformed pattern disables the unknown-key refusal and matched keys stay in the suggested call); a required `const: null` accepts `null` (another value is refused as `const:null`); dead test-only wrappers and an unused permission-helper argument were removed without rule changes.
- Set id `all` is reserved for new sets (`400` with the reason); `/api/stats` keeps `set=all`, `set=*` and empty `set` as the all-sets aggregate with `bySet`, a single set is `set=id:<id>` including `set=id:all` for a legacy `all` set (panel `s-set=id:all`), and a bare other id still selects that set for compatibility; the panel facet cache uses the canonical API selector.

### Fixed

- Structured cuts keep every map key and value: only array lengths shrink to whole-element prefixes, `structuredContent` keeps its keys
  plus `_mcprig_truncated` (`original_bytes`, `returned_items`, `total_items`, `ref` — a `/tool-out` URL with `?t=` for any client when a URL exists — and `local_path` for local clients only) and `content[0].text`
  is the same valid compact JSON; an unfitting skeleton or non-object root falls back to honest text with `StructuredContent` nil and the
  full compact JSON spilled; local clients get the real file path, remote HTTP clients only the Bearer-protected `/tool-out/` URL (401
  without key, 404 wrong name/token/owner, 410 past TTL, 0600 files); a large text `Content` beside a fitting `structuredContent` is cut in
  the spill file while the object stays without the marker. A mixed result to be cut (non-text MCP blocks beside the structure) spills the
  full raw `mcp.CallToolResult` JSON (`content` and `structuredContent`, attachments included) as a plain result with no
  marker field; dump type is a `.raw` sidecar (`call_tool_result_v1`) written by both full raw dump paths (mixed spill and raw
  fallback for a small or unsupported `structuredContent` beside non-text `Content` over the limit; text spills have no
  `.raw`), served over HTTP as `X-Mcprig-Dump-Kind` and never read from user JSON (ordinary JSON carrying any old marker stays
  text; text, mixed and raw spills all set `_meta["mcprig/tool-out"]` with `url`/`auth` only for an HTTP URL and `local_path` for local clients), while `original_bytes` stays the compact `structuredContent` size, shares one
  `maxBytes` budget between `content[0]` and encoded non-text blocks (the longest marker and the minimal structural skeleton are
  reserved first, then blocks are selected smaller-first into the remaining budget with their original order kept, `content[0]` is cut
  to what is left, and the total stays within `maxBytes`; an envelope counts the original pre-trim blocks in `non_text_blocks` but
  carries beside it only the blocks kept in the cut result — a dropped block stays in the dump/pointer, not on the wire); a JSON tree
  deeper than 128 levels or over 262144 total path slots skips the structural walk into the text/raw fallback; a block that does not fit is skipped
  without dropping others and stays intact in the dump; a raw fallback previews the original text content (never serialized
  `CallToolResult` JSON or base64) and keeps fitting blocks; retries a structural cut at full `maxBytes` keeping any attachment that
  still fits when the JSON-object skeleton fits the full cap but not the reserved budget (preserving `StructuredContent`; text
  fallback only when the structure cannot fit the full cap or the root is not an object); and nested restore recognises the raw dump
  by that kind metadata independent of wire blocks, accepts a raw dump without `structuredContent` when its `content` carries a
  non-text block (plain text-only JSON stays text; origin checks unchanged), restores mixed structural/text-fallback dumps with their
  attachments (including an attachment that existed only in the inner dump), keeps delivered non-text blocks when the inner dump
  is unreachable (only the text marker and inner `ref`/`?t=` are replaced), and reports an unreadable inner dump with a neutral note
  that exposes no absolute path. A FastMCP `{"result":"<json>"}` wrapper over `maxBytes` is cut structurally
  instead: `{"result":"<shrunk JSON>","_mcprig_truncated":{…}}` with valid compact JSON in `result` (longest prefix of untouched elements;
  inner arrays shrink, scalar keys stay; one giant element gives `"[]"` and `returned_items: 0`; tiny cap or non-JSON keeps the text
  branch); `envelope.data` unwraps it to a clean array or a map with the marker; `invoke_many` and nested paths share the shape, restore old
  `_truncated` and `_mcprig_truncated` answers, degrade an unreachable inner dump to a `note` and drop its internal `local_path`/`ref`, with
  `local_path` never read for restore.

- `list_resources` and `list_prompts` return `[]` for an empty server with `server` and `{"resources": []}` / `{"prompts": []}` (valid
  JSON) instead of `{}` when no server exposes the surface; `read_resource` answers a `skill://` URI with an extra `server` parameter with a
  clear error asking for `uri` alone before checking the server's `expose`, while downstream resources still require `server` and `expose`; a nil resource, prompt or prompt argument from an upstream becomes a local server error (`ресурсы: элемент N пуст`, `промпты: …`) instead of a panic, and that server's `{"error": …}` in an aggregate answer. The `read_resource`/`skills/get` refusal for `skills` counts a server with `skillsDir` (not only `expose: skills`) as a skill carrier and names such servers, pointing at `read_resource` by `skill://` URI instead of the `server` parameter; with no skill server it suggests adding `"skills"` to `expose` or setting `skillsDir`.

- Proxy-generated error text is secret-scrubbed: quarantine and lock-failure messages, per-server `{"error": …}` values of partial
  listings, `read_resource` errors, unknown-server and nested-path errors and `serverProblem`/`ConfigError` in
  `invoke_command`/`invokeNested`; tool names escape `\r` and `\n`, and a quarantine catalog-read error keeps its cause; `Server.Secrets()`
  includes `OAuth.RedirectURL` userinfo and secret query values, and an invalid `oauth.redirectUrl` is masked before entering `ConfigError`.

- Preflight checks are shared by `invoke_command`, nested paths and `invoke_many`: required fields, top-level simple types (with
  `JSON.stringify` hint; `nullable`/`anyOf`/`oneOf`/`enum` null rules; composite top-level schemas skip `required` but keep type checks),
  simple string enums refused locally with the allowed values listed in Russian and the sent value not echoed (non-simple/`const`/non-string
  values stay upstream), the suggested call with `<field>` placeholders, strict unknown-key refusal (`additionalProperties: false` always;
  absent only on flat schemas with `properties`; `additionalProperties: true`, schema-map, no-properties and conditional/reference/dependent/
  `unevaluated*` schemas stay open) with known keys listed, a local-rejection notice and a hint, exact case/`_`/`-` typos of one declared
  property refused with a hint, and no refusal promising unknown-key forwarding (nested, `invoke_command` and
  `invoke_many` alike); names are checked against `properties`/`required`/`patternProperties`; refusals are scrubbed, `invoke_many` entries
  fail alone with `ok: false`, all-failed batches are `isError: true`.

- Secret scrubbing selects actual secrets instead of every 8-character `env`/`headers` value: secret-named keys from 4 characters
  (attribute names like `AUTH_MODE`/`COOKIE_PATH` stay visible), `Authorization` forms, cookies, URL/JDBC/DSN/connection-string credentials,
  JWTs and high-entropy tokens, with 4–7-character secrets masked only as whole tokens; `_meta` is scrubbed, `ExplicitSecrets ⊆ Secrets`,
  and a skill frontmatter with an explicit secret is refused. Refusal message/label tails trim a partial secret prefix at the 8192-byte scan
  bound for secrets of 4+ bytes; prefixes of longer secrets cut before scanning remain a known limit. JSON numbers whose literal matches the inventory (including equivalent notation like `1e21`/`1e+21`) become the string `"***"` in `structuredContent`, JSON text and FastMCP wrappers while other large numbers stay exact (`json.Number`, no float64 rounding). Ordinary answers (bare `TextContent`, FastMCP `result` strings, `invoke_many` entries and proxy error texts) and envelope non-text block metadata/URI text are scrubbed with the whole set's inventory (binary data unchanged), `ResourceLink` and embedded resource URIs masking literal and numeric secrets at URI token boundaries and in decoded userinfo/path/query/fragment components with the `ScrubSecrets` rules (longest-first, 8+ anywhere, 4–7 whole-token; both form `+`-as-space and literal `+` query decoding for partially percent-encoded secrets; `%2B`/`%40`/`%2F`/`%3D`, `1e+21`/`1e%2B21`; linear span collection, overlapping spans unioned, only matched raw spans replaced, non-secret URLs byte-for-byte, binary blobs untouched) and their name/title/description/MIME fields using the JSON-aware text mask; JSON objects/arrays are parsed with `json.Number` and structurally masked before deciding nothing changed, plain text also masks numeric tokens matching the inventory, and numeric normalization compares mantissa and exponent with bounded literal length/exponent (no power blowup on `1e100000000`).

- A call timeout (`timeoutMs`, `requestTimeout` or sandbox `timeoutSec`) cancels the hung downstream call, detaches the hung server
  session from the cache at once and closes it in the background, so the next call opens a fresh session (a fresh process for stdio)
  while a parallel call already in flight on the old session finishes normally (the SDK's graceful close waits for its in-flight
  requests); it bounds the whole `invoke_command` call, preparation included (`resolveServer`, catalog/quarantine reads, nested
  `describe_commands`, preflight, rate limit, slot wait), and `invoke_many` entry budgets include `resolveServer`; early validation runs
  before the budget, exhausting it during preparation returns the timeout text (ordinary `ok: false` envelope) and sends no `tools/call`,
  only the call's own deadline decides a timeout, and a client `context.Canceled` before start is not recorded.

- Local refusals of `invoke_command` and `invoke_many` entries are recorded in statistics and `raw-YYYY-MM-DD.jsonl` as `failed: true`
  with `<reason>: <scrubbed cause>`: twelve reasons (`strict_args`, `invalid_args`, `unknown_server`, `server_unavailable`, `policy_denied`,
  `quarantine`, `unknown_tool`, `tool_catalog`, `preflight`, `rate_limit`, `slot_timeout`, `timeout`), one record per refusal, `ServiceCall`
  excluded, `strict_args`/early `invalid_args` under `mcprig`/`invoke_command` (batch-wide `mcprig`/`invoke_many`), `invoke_many` entries
  under their server/tool; `msg`/`server`/`tool`/`client` are masked with the whole set's secrets and bounded (`CleanLabel` on `server` too,
  64 bytes), input `server`/`command_name` over 256/512 bytes are refused as `invalid_args`, `raw.ms` runs from handler entry (entry start
  for `invoke_many`) and `latencies` include refusal waits.

- `search_tools` is coherent and honest: `searchCat` is its own raw catalog cache bound to `*entry`/`*config.Server` with a 15-minute TTL,
  dropped on `tools/list_changed`, explicit `refresh` (`list_commands` for any address, `describe_commands` for a non-nested server/set) and
  entry/config changes; idle-unloaded servers answer from a valid snapshot without dialing while per-caller policies/`read_only` apply over
  it; the BM25 corpus is cached per catalog/aliases fingerprint in stable `(server, command_name, description)` order (ties by shorter
  `command_name`, then `server`), `score_kind` is `bm25` (`score == score_raw`) or `rrf`, and a static Russian word-form table of 66 forms
  adds English terms with `synonymBoost` 0.4 on a second pass (search/log/deploy/declaration groups included; `символ` only `symbol`,
  `определение` `definition`/`declaration`/`symbol`; English queries unchanged; words outside it are not translated, including `найди`):
  `поиск символа в коде` ranks `serena/find_symbol` first globally and with `read_only`, while with `server` narrowed the top three hold no
  edit tools and `find_symbol` is fifth (known limitation); BM25/DF, `filterReadOnlyHits` and the `read_only` default-deny are unchanged; cold collection is capped
  at `searchCatalogBudget` 4 s, unfinished servers go to sorted `pending_servers` with `index_complete: false` and explicit errors
  (including `requestTimeout` with `context deadline exceeded`) stay in `unavailable`; `changed: true` compares raw descriptors before
  scrubbing, empty/missing lock adds nothing and an unreadable lock marks every final hit (nested included).

- Panel browse and probe follow `nextCursor` up to 20 pages: a cursor longer than 4096 bytes is refused without sending it, a repeated
  cursor is echoed shortened to 64 runes plus `…` after secret scrubbing, and a repeat or excess page is `502` in browse / `ok: false` in
  probe instead of a truncated catalog; `Method not found` after page 1 fails closed; browse catalog re-reads mask secrets and keep the
  quarantine refusal; idle sessions past 15 minutes are swept by the 30 s health tick.

- Skill approval applies the reload synchronously: `POST /api/sets/<id>/skills/approve` waits within a 10 s budget (`approveReloadBudget`
  = 3 s `reloadBudget` + 7 s for the set lock and configuration writes; a cancelled wait starts no new reload, a reload already holding the
  set lock and past its context check may finish; a ready result is drained, never dropped, and budget errors avoid a raw `context deadline
  exceeded`), keeps the record in `skills.lock.json` and adds a scrubbed `reloadError` with a reload hint to the `200` answer on failure
  (omitted on success; a stopped set answers without it); the panel shows it, `mcprig approve --skill` exits `1`, repeated approval is
  `409`, and `all: true` approves every changed skill. Starting a set resets a stale reload nonce and logs reload-file removal failures;
  tool-out sweep and `Usage` report an unreadable `sets/` directory instead of a silent clean pass.

- Set lifecycle is serialized per id: deleting and recreating the same id cannot tear down the new set (process generation, refcounted set lock held through stop and directory removal); a changed `${VAR}` in any server field including HTTP headers restarts the set; reload of a deleted stopped set answers `404` without recreating its directory; STOP/START keeps `lastState`; the log waiter closes the current rotated file; inter-process lock waits share the 10 s ceiling and the operation deadline (autostart, reload, key delivery/`pruneLock`, skills lock without holding the in-process mutex; unconfirmed key revocation stops the set; key revocation serialises with START under the set lock so a revoked key cannot remain valid and a committed durability warning still applies it with a `200` answer plus scrubbed `durabilityError` while a pre-commit registry error applies nothing); one `reloadBudget` from handler entry covers one bounded snapshot of set and servers per registry read (including the runtime reread), set-lock wait, config write/`pruneLock` and the ack (the ack gets only the remaining share; zero remainder sends no `SIGHUP` and returns an honest committed outcome; a registry lock wait past the deadline answers a bounded scrubbed `500` without rereading the registry for the error response; a stopped set writes its file from the snapshot servers; for scrubbing actual error/durability text on error/reloadError/restartNeeded/ack-timeout branches set secrets come only from the snapshot's cached/local inventory (`env.json`/process env/cache), never `Secrets.Resolve`/OpenBao or a fresh `Store`, so successful/stopped reloads and pure deadline branches resolve none, incomplete cached inventory yields the controlled hidden reason instead of raw text, the set-lock timeout stays bounded without registry or secret rereads, and an ack timeout keeps `200` `reloaded:false` with no network call under the set lock; the same cached/local snapshot rule covers scrubbing on error, durability, `reloadError`, `restartNeeded` and ack-timeout branches of PUT `/api/sets/<id>`, skills approval, key issue/revoke reload paths, `PUT /api/servers/<name>` reload/restart and `PUT`/`DELETE /api/env/<name>` restart paths and the key-revoke durability warning without `Secrets.Resolve`/OpenBao or a fresh `Store.Server` (a successful restart still resolves `${VAR}` for process start, and env `PUT`/`DELETE` pre-check source presence including OpenBao through the full `unresolvedEnvRefs`, so an OpenBao-only set restarts instead of being skipped as «нет переменной»); stopped/running reload logs on all these paths never write raw `err`/`durabilityErr` (scrubbed when complete, hidden reason when incomplete) while responses hide the data-dir path), reload cancellation before the `servers.json` write writes nothing, any post-commit failure before the signal returns `200` `reloaded:false`/`restartNeeded:["process"]` with `конфигурация набора записана, но перезагрузка не применена: …`, and an unconfirmed ack starts `применение перезагрузки не подтверждено: …`; registry sets carry an in-memory instance generation (stale reload/STOP answers `404`), and a new set is validated (unknown server, duplicate, busy port) before any cleanup and published only after leftovers of a partial delete (`oauth.json` included) are cleaned under the set lock without holding the global registry lock (validated id and port stay reserved and conflicts are re-checked before publish), so other sets' registry reads, reloads and key revocations do not wait, an invalid CREATE leaves the leftover directory untouched and a cleanup failure answers `409`.
- Skill editor: the generated `SKILL.md` size is checked against the 16 MiB total limit before resources are decoded; resource paths that cross an existing file or directory are refused before writing (`409`, self-conflicting new paths `400`) with the old files intact.
- Statistics history: rotation, month rollup and queries validate day/month files by one path (required fields, matching date/month, non-null `triples`; `[]` is valid) and rebuild corrupt, invalid or foreign-day files from raw, keeping raw byte-identical until a confirmed day write; 30d and archive fall back to raw with an explicit warning; rotation rebuilds corrupt files, keeping raw on failure; archive also reads uncovered raw days of long-stopped sets once (month over day over raw); `/api/calls`, `mcprig status` and the panel report `unreachable`/`errors` and keep readable rows and counters instead of zero or empty.
- Search runtime: dense search after a restart uses vectors loaded from the disk cache; an HTTP response body read timeout is classified as a timeout without opening a pause; edge counts in FastMCP multi-array truncation are fixed; expired `searchCat` snapshots are pruned on store; `warming` is cleared after a warm timeout and an expected warm-up outcome is pinned against outcome-map eviction until its status is read, so overflow of 8+ fingerprints no longer leaves it `warming`; a timed-out layer or catalog warm-up opens no pause, a caller cancel is not cached as a nested failure, and a duplicate background warm is not launched.
- Panel: a language switch keeps the selected key profile (a vanished profile, including `profiles: []`, stays selected as a disabled option with a warning and issuing is refused until **no profile** or another profile is chosen explicitly or the form is reset) and unsaved Search fields; KPIs, Calls and Statistics distinguish unavailable, partial and empty history, keep readable numbers with a warning and keep the error across language switches; host overview and Calls keep their errors separate from KPIs, load-more merges `errors`/`unreachable` from every page and a failed/partial page does not end history; Import reloads the registry, invalidates stale in-flight exports and disables export buttons while loading or failed; loaded-calls no-match keeps **Load older calls**; Tools empty vs filter no-match wording; key copy says **Copy key prefix**; the active tab scrolls into view on narrow screens; Logout clears DOM, state, issued-key display and sensitive export data before `location.replace('/login')`, so Back never shows cached panel data.
- CLI: `doctor` loads and validates the configured TLS pair and probes the panel over `https`, dialling the local panel and trusting only that certificate while verifying one of two configured identities (local `MCPRIG_HOST`/loopback or, when `MCPRIG_PUBLIC_URL` is `https`, its hostname; the leaf must cover one, local preferred), so both a DNS-only public SAN certificate and a local `127.0.0.1` certificate behind a TLS proxy with a separate public certificate pass while foreign or wrong-name certificates fail; enabled servers with configuration errors are reported and counted separately (`пригодных N`); `sets/*/oauth.json` is validated by startup rules and a corrupt store reports only path/kind plus `неверный формат JSON`, never raw decoder values; the bwrap check uses config-or-registry servers and fails only for enabled fail-closed servers (`onUnavailable=deny`/default), while disabled or fallback-allowed servers warn and exit `0`; legacy token-only keys show as active `legacy`; `MCPRIG_AUTH=off` warns even with a password set. `warm` tries an anonymous connection for a direct `--url`, keeps an explicit unreadable `--token-file` as an error before connecting and hints on HTTP 401.

### Security

- A panel OAuth login is bound to the set's instance (`Set.Instance`): under the per-set lock starting a login rechecks the
  instance and publishes `pending` (delayed stale POST answers `404` and cannot overwrite a new pending), the check runs
  before `oauth.OpenStore` (no directory creation or `ProtectFile` for a stale instance) and `OpenStore` itself runs inside the
  per-set lock critical section (DELETE/CREATE waits for it), again after opening, and before saving
  `oauth.json`/`oauth-clients.json` (`Save` and `SaveClient` guarded) and before restarting, so a stale login finishing
  after DELETE/CREATE writes no token files, does not restart the new set, and flow state keyed by instance leaves the new
  set's status `idle` (an old completion cannot overwrite a new pending flow); a new set never inherits the old OAuth account.

## [0.10.0] - 2026-12-23

### Added

- `warm`, `approve`, `status` and `logs` accept `-password-file` and `-secret-file` (path or
  `-` for stdin, trimmed); each is exclusive with legacy `-password`/`-secret`, both cannot
  read stdin, an explicit empty file wins instead of falling back to
  `MCPRIG_PASSWORD`/`MCPRIG_PROXY_SECRET`, and legacy flags warn on stderr because argv is
  visible in `ps`.

### Changed

- Meta-tool descriptions document argument rules, caches and return shapes: `list_servers`
  (`filter` matches name/description/tags case-insensitively before probes, not with
  `server`; `depth` counts below `server`, `depth: 2` adds direct children; 15 s health
  cache, `unknown: true` for skipped/canceled or `probe: false`, no `maxBytes`);
  `list_commands` (`server`/`servers` exclusive, `prefix` filters command names, `depth: 2`
  inlines child catalogs, top-level depth<2 adds `_meta.chain`/`_meta.chainError`,
  `detail`/`namesOnly`, `refresh` once per 5 s per caller+server with
  `_meta.refreshDeferred`, `changed: true`, per-server `{"error":"…"}`, `isError=true` only
  if all fail); `describe_commands` (`server` required, first 50 commands noted,
  unknown/denied in `missing[]`, same refresh limit, truncation path); `search_tools`
  (trimmed 1–4096-byte query, `limit` 5 default and 1–25, query and metadata logged without
  parameters, dense/rerank before limit, never truncated; `results` with
  `score_kind`/`score_raw`/`description`, `rerank`, `dense`, `no_match`, `unavailable`,
  `call` template).

- Meta-tool descriptions for execution and resources/prompts document: `invoke_command`
  (extra top-level keys fail, missing-argument preflight only from cached plain `required`,
  `command` alias for `command_name`, null/`""` `parameters` as `{}`, `timeoutMs`
  1000–600000, `_meta.timeoutMs` only with a limit, content blocks, `structuredContent`,
  `isError`, truncation path); `invoke_many` (1–8 calls, 4 concurrent per server, 1 MiB
  batch cap, ordered `[{ok, server, command_name, result, error, ms, timeout_ms?}]`,
  `_meta.timeoutMs` only with `requestTimeout`, partial failures are data, only all-failed
  sets `isError=true`, no rollback); `list_resources`/`list_prompts` (read-only, `expose:
  resources`/`prompts`, aggregate object or flat array, nested paths rejected, failed
  servers `{"error":"…"}`, all-failed `_errors` not `isError`, hooks
  `resource:<uri>`/`prompt:<name>`); `read_resource` (both `skill://mcprig/...` forms and
  policy, `contents[]` `{uri, mimeType, text|blob}`, nested skill text masked, blobs
  unchanged, `maxBytes` 32768 default / 1048576 max); `get_prompt` (`GetPromptResult`, exact
  names, flat string `arguments`, `_meta.lazyMcpPolicy=blocked`, same `maxBytes`).

- Panel OAuth callback `state` is single-use: repeated/unknown state `400`, undelivered code
  `409`, success page only after delivery.

- `skills/list` marks a downstream still holding a cursor after 20 pages in
  `_meta.skills.skipped`, and `skills/get` past page 20 returns an incompleteness error
  instead of "not found"; `list_resources`/`list_prompts` return an incompleteness error
  after 20 pages (aggregate: `{"error":"…"}`).

- Panel theme/palette menu and tables come from `window.MCPRIG_THEMES`; Calls/Tools filters
  live in the URL, Search validation focuses the field, `/api/env` is polled only on the
  variables page, and language switching rerenders Tools/Search; dead CSS selectors and
  unused dictionary keys removed.

### Fixed

- Tool-out: with `MCPRIG_DATA_DIR` empty, dumps use the state directory
  (`~/.local/state/mcprig` by default), not the shared temp directory; creation is `0700`,
  sweep and creation refuse symlinks and touch only the user's own regular files. The HTTP
  `/tool-out` reader opens dump and `.owner` only as regular files through the trusted root:
  symlinks or non-regular files answer `404`, expired dumps keep `410`.

- Secret masking covers every MCP `Content` type at any depth: `EmbeddedResource`
  text/URI/MIME type, `ResourceLink` name/title/description/URI/MIME type,
  `AudioContent`/`ImageContent` MIME type, `ToolUseContent` ID/name/input,
  `ToolResultContent` ID/content/structured content, recursive `Meta`; `tool-out` dumps are
  masked too, binary blobs untouched. Upstream metadata on `list_commands`,
  `describe_commands`, `search_tools`, `list_resources`, `list_prompts`, `list_servers`
  (including nested entries) is masked the same way: names, descriptions, URIs, MIME types,
  metadata, JSON Schema values/defaults become `***`, keys and schema shape kept. The
  panel's resource/prompt viewer uses the same scrubber for all `Content` types and
  `ResourceContents` (blobs untouched).

- Nested stdio dumps: the local marker carries `?t=<token>`; restore accepts only a direct
  regular file in the outer tool-out or the global default state tool-out (real user-owned
  directories without group/other access), owned by `anonymous` with a matching non-empty
  token in constant time; the panel works via the state directory, other mismatches degrade
  to the note.

- OAuth: `redirectUrl` is accepted only as `http://` on a loopback host (`127.0.0.1`,
  `localhost`, `::1`); the panel substitutes its own callback address (which may be `https`)
  and expands `${VAR}`/`{file:...}` in server fields before authorize. The callback brackets
  IPv6 literals, maps wildcard binds (`0.0.0.0`, `::`) to the LAN IPv4 address, keeps
  loopback, and `MCPRIG_PUBLIC_URL` wins. Refresh and OpenBao HTTP clients follow redirects
  only to the same host and port and refuse `https` → `http`.

- `MCPRIG_PPROF` listens only on a loopback address and its handlers are not registered on
  `http.DefaultServeMux`; a non-loopback or malformed value logs a warning and starts no
  profile server. Authorization links in logs omit query and `state`.

- `serve` handles `SIGTERM` like `SIGINT` (graceful stop from the start, including before
  the listener binds).

- `list_commands` and `describe_commands` reject negative `maxBytes` as an error instead of
  dropping the cap; raw truncation fallback fits `maxBytes` including its marker; reconnect
  during `list_resources`, `list_prompts` or `skills/list` restarts listing without
  duplicates.

- Panel errors for tool/skill approvals and skill reads no longer expose the absolute
  data-directory path; skill reads validate `skills.dir`, refuse paths/symlinks escaping the
  set directory and read through the same open root (invalid `skills.dir` in `registry.json`
  is cleared on load, keeping `enabled: false` when set, with a logged reason).

- A set update clears the stored description on `description: null` or `""` (an absent key
  keeps it). A health probe that ignores its context no longer holds the caller past timeout
  and its result is not cached.

- Panel accessibility: visible focus rings on search fields and buttons in every theme, the
  closed off-canvas rail leaves the tab order and traps focus when open, live status/alert
  regions, accessible names for set rows and login language links, 44 px touch targets
  (including sign-in). Revoked key rows use a dashed border and struck-through name instead
  of opacity, keeping WCAG AA contrast in every palette.

- Panel actions: key revocation asks confirmation, set-creation double-clicks send one
  request, call error and host-call rows keep state/focus on refresh without duplicates,
  copy actions use an offscreen textarea with `execCommand('copy')` when Clipboard API is
  unavailable (working on plain HTTP), and OAuth links open only http(s) URLs.

- Statistics: filters and set live in the URL query (`s-set`, `s-server`, `s-tool`,
  `s-client`; `s-set=all` for all sets), restored on reload/back/forward/reset; old
  `mcprig.stats.*` keys are removed; empty p50 column and invalid `#/stats/...` periods
  removed. The stopped-set call tail streams raw segments newest to oldest with a bounded
  heap, and the parsed-file cache is capped at 64 MiB.

### Security

- Proxy-secret attempts are limited to 10 wrong per minute per client IP. For this limiter
  only, `X-Forwarded-For` is trusted only from a socket peer explicitly listed in
  `MCPRIG_TRUSTED_PROXIES`: loopback alone is not trusted (header ignored, failures share
  the socket bucket). Behind a listed peer the header is walked right to left skipping
  trusted proxies; the first untrusted address is the client, an empty/all-trusted chain
  falls back to the socket peer, an untrusted peer's header is ignored. A full window
  answers `429` with `Retry-After` only to that client even with a valid secret; the login
  limit and client-IP rule keep loopback-or-trusted behavior. The proxy must
  overwrite/append `X-Forwarded-For` and strip client `x-mcp-proxy-secret`. Panel API bodies
  have a 5 s read deadline, set listener bodies 10 s without cutting SSE or long MCP calls.

- Release publication is signed and gated: release assets carry SLSA build provenance
  (`actions/attest-build-provenance` v4.2.2, SHA-pinned), GHCR `slim`/`full` digests are
  signed keyless by cosign v3.1.7, and the `release` job runs in the `release` environment
  with a required reviewer; preflight checks its policies and the `v*` tag ruleset before
  branch or tag. The tag stays local until the release PR merges into `master` and the
  tagged commit is confirmed there, then is pushed to GitHub (SSH remotes parse correctly),
  and the compose example defaults to the pinned release images instead of `latest`.

## [0.9.7] - 2026-12-22

### Added

- Meta-tool definitions: every tool carries a human-readable `Title` and
  `Annotations` (read-only hints for `list_*`, `search_tools`,
  `describe_commands`, `read_resource`, `get_prompt`; destructive and
  non-idempotent for `invoke_command`/`invoke_many`; open-world for downstream
  calls); `invoke_many` and its `calls` field are English-only, the
  `list_commands` schema declares the `server`/`servers` alternative via
  `anyOf`, and B-tier descriptions name nested `<set>/<server>` paths where
  supported and the next step.
- Docker images set `MCPRIG_DATA_DIR=/data` in both `slim` and `full` runtime
  stages (the whole state directory: registry, keys, OAuth tokens, logs, stats),
  so a persisted `/data` volume works without `-e`.
- Release workflow mirrors the flat `<version>` tag to Docker Hub when
  `DOCKERHUB_TOKEN` is set and publishes `server.json` to the official MCP
  Registry on `v*` tags via the pinned
  `github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21` (`publisher`
  binary) and GitHub OIDC
  (`id-token: write`) after the GHCR push; manual `mcp-publisher` stays a
  fallback. Install, release and versioning pages document both channels.

## [0.9.6] - 2026-12-18

### Added

- `internal/platform`: one OS layer for file locks (`flock` on Unix,
  `LockFileEx` with `ErrLocked` on Windows), file identity (ctime and inode;
  Windows `ChangeTime`, `FileIndex` and volume), protected permissions
  (`ProtectFile`/`ProtectDir`: Unix modes, Windows protected DACL for the
  current user, `SYSTEM` and `Administrators`), default state/config/data
  directories (`%LocalAppData%\mcprig` / `%AppData%\mcprig` on Windows),
  directory sync (`SyncDir`), child attributes and a process-tree `Job`. macOS
  and Windows become supported build and test targets (`macos-latest` with the
  race suite, `windows-latest` without `-race` in the first iteration, plus
  cross-vet for `windows/amd64`); release archives stay linux/darwin × amd64/arm64
  and no release is published in this phase.
- Unix parent-death pipe watchdog: the panel keeps the write end and `serve`
  (`MCPRIG_PARENT_WATCHDOG_FD`) or `child-guard` (`MCPRIG_WATCHDOG_FD`) reads
  the read end on fd 3, so a parent killed by `SIGKILL` makes the child stop in
  an orderly way on Linux and macOS (Linux `Pdeathsig` stays a backstop). On
  Windows the process tree is held by a Job Object with
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, and no guard is used.
- Fuzz targets for the parsers: `FuzzConfigLoad` (`internal/config`),
  `FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` and
  `FuzzCallbackQuery` (`internal/oauth`); seeds live in the package's
  `testdata/fuzz/<FuzzName>/` (`internal/config/testdata/fuzz/…`,
  `internal/mcpserver/testdata/fuzz/…`, `internal/oauth/testdata/fuzz/…`).
  Plain `go test` runs the seeds, no network or ports needed.
- Load soak: `scripts/soak.sh` (`make soak`) builds `mcprig` and the `testmcp`
  fixture, runs MCP and panel load on an isolated panel/set over free ports
  21900–21999 for `SOAK_DURATION` seconds with `SOAK_WORKERS` workers, samples
  RSS/fds/threads/goroutines and data/journal sizes, prints latency percentiles
  and a leak verdict, writes JSON to `SOAK_OUT` and exits non-zero on errors or
  growth above `SOAK_MAX_*` thresholds; not part of the default CI, it is a
  manual/acceptance run.

### Fixed

- Soak `scripts/soak.sh` guarantees a `search_tools` call at the start of every
  MCP worker and exits non-zero when `search_tools` was never called or
  `queries-*.jsonl` did not grow; `scripts/tests/soak-test.sh` runs in the gate.
  `FuzzCallbackQuery` checks an observable callback response and non-nil
  delivered errors; proxy-only `/login` fills `<html lang>` and honours
  `?theme=dark|light`; in env routes, an error carrying an explicitly known
  value shorter than 8 bytes (PUT/DELETE env, an OpenBao pre-read) replaces the
  error detail in the answer, log, `remoteError` and `GET /api/env` with the
  generic `*** детали ошибки скрыты (короткий секрет)` reason, emitting no
  original detail or escaped/in-token form while structured env fields (`name`,
  `set`, `removed`, `source`, `partial`, `durabilityError`, `error`) and log
  fields (`msg`, `name`, `source`, `status`, `err`) stay; values of 8 bytes or
  more keep `***` masking with paths and cause, the wide `env`/`headers`
  inventory stays at 8 bytes or more, and prompt, browse, tools, skills, search
  and OAuth paths keep `***` masking in place; `DELETE /api/env` masks an
  OpenBao-only value echoed by a failed delete in the answer, log and
  `remoteError`; generic, escaped, in-token, PUT 7-byte and DELETE 24/7-byte
  tests were added.
- Skills: a live `skillsDir` skill now returns `_meta.origin=live` in
  `skills/list` and `skills/get` (an approved copy returns `copy`), covered by
  `TestSkillsDirOriginListGet`; `scripts/skills-protocol-test.py` checks that
  `capabilities.logging` is not advertised instead of expecting the obsolete
  declaration.
- Panel GUI and accessibility: the skip-link keeps the SPA route instead of
  navigating away and moves focus to `main#content` (M2); interactive targets
  are at least 40 px high on desktop and on touch widths, including the Win98
  theme on narrow screens (Z3b).
- Separate shutdown budgets below each systemd unit: the panel keeps
  `DefaultShutdownBudget = 12s` against `TimeoutStopSec=15`, `serve` has
  `serveShutdownBudget = 8s` against the set unit's `TimeoutStopSec=10` (a 2 s
  margin; `TestServeShutdownBudgetFitsSystemdStop` parses both unit files). The
  manager's phases — HTTP shutdown, health stop and cancellation of a hung
  health probe (a cancelled base returns an empty view at once), `browse.closeAll`,
  `Runtime.CloseUntil` (lock wait, `SIGTERM` grace, `SIGKILL` confirmation) and
  notification/webhook drain with retries — share one deadline; the
  data-directory lock is held until HTTP handlers drain or the deadline expires.
  `serve` and `stdio` run their cleanup through `cleanupPhases`/`runCleanup` in
  the shared 8 s deadline: manager, `ServerLogs.Close`, `stats` history and
  tracing each run at most once, and a hung phase does not block the rest
  (`TestRunCleanupHangingPhaseBounded`); `ServerLogs.Close` closes open
  server-log files (needed on Windows to delete a set directory).
- Reload reports `toolOutTtl` and `toolOutMax` in `restartNeeded` instead of
  silently keeping old values; `healthMonitor` is compatibility-only and no
  longer appears in `applied` or `restartNeeded`; an uncovered transport,
  `restartNeeded` or set error yields `reloaded: false` with the cause in
  `reason`. On Windows `SIGHUP` is unavailable: reload writes `servers.json`,
  answers `restartNeeded: ["process"]` and `reloaded: false` with the reason,
  and the config applies on the next start.
- A server that exits by a signal is distinguished from a routine close:
  `closeErr` reports an external `SIGKILL`/OOM as `сервер завершился по сигналу
  …`, the guard exits `128 + signal` for other signals, and the manager records
  `убит сигналом SIGKILL`/`SIGTERM` in the log (`reason`), the set error and
  the `set.crashed` / `set.restart_failed` webhook (`exitCode` stays `-1`).
- `skills.dir` validation is one canonical rule set (`config.SetSkillsDirProblem`:
  relative, clean, not `.`/`..`, no NUL, no `\`, at most 4096 bytes, first
  component not `skills-downstream`/`skills.lock.json`), used by the registry,
  the set loader and the panel; server-level `config.SkillsDirProblem` additionally
  allows an absolute path.
- `notifications/resources/list_changed` is sent only when the visible skills
  snapshot actually changed: own resource changes are notified once by the SDK,
  an unchanged reload is silent, downstream/verdict/config/permission/profile/
  key-profile/secret changes send the manual notification, and `skills/list`
  reuses the listing fingerprints instead of walking trees twice.
- Windows hardening: reserved environment names (`MCPRIG_`, `BAO_`, `OPENBAO_`)
  are compared case-insensitively in config and env filtering, the downstream
  whitelist includes Windows variables (`SYSTEMROOT`, `COMSPEC`, `PATHEXT`,
  `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP`, `SYSTEMDRIVE`,
  `WINDIR`, `ProgramFiles`, `ProgramFiles(x86)`, `ProgramData`,
  `NUMBER_OF_PROCESSORS`, `PROCESSOR_ARCHITECTURE`), proxy `user:pass@` is
  stripped unless the name is listed in `envAllow`, OAuth opens the browser via
  `rundll32 url.dll,FileProtocolHandler`, and the data-dir lock reads the pid
  best-effort when a mandatory lock prevents reading it.
- Directory fsync after an atomic rename uses `platform.SyncDir` (a no-op on
  Windows, where directory durability at the filesystem level is not
  guaranteed); `FileIdentity` replaces the `fingerprint_*` and test-only ctime
  shims, so macOS and Windows build without `/proc` shims.
- Fixes found by the first `macos-latest`/`windows-latest` CI run: the port
  probe (`portBusy`/`portInUse`) checks every local address and confirms with a
  TCP dial (wildcard versus a specific address on macOS/Windows); test helpers
  and fixtures use `.exe` and Windows file locks (`fakeset`, `mcprig`,
  `lockedPID`, `connect_test`); server logs open without `O_APPEND` and seek,
  and `resetFile` truncates and seeks (Windows); `ProtectDir` uses fileAllAccess
  instead of `GENERIC_ALL` (three ACEs, no splitting); a `toolout` abort closes
  the file before removal; `safepath` joins and compares paths the Windows way.

- A reload rereads the set and server list from the registry under the set lock,
  so a concurrent edit and key revocation can no longer write a stale
  `servers.json`: a revoked key stops working, and an issued key works, even
  when both land at once (#96).
- The manager commits `env.json` writes to disk before memory, exports the
  `oauth` block, refreshes the `/tool-out` marker on reload, validates
  `init --set`, takes the data-directory lock before opening the registry,
  treats an empty OpenBao value as a value and warns on an invalid
  `MCPRIG_PORT` (#97).
- The panel's OAuth callback uses `https` when the panel serves TLS itself
  (both `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` set) and `MCPRIG_PUBLIC_URL` is
  unset; `mcprig doctor` reads the TLS pair, prints the `https` redirect when
  both are set, and reports a half-configured pair as a problem.
- Every non-empty OAuth access/refresh token and `clientSecret` is masked in
  answers, counters, `tool-out` dumps and panel probe/browse/logs/prompt/pre-check
  paths (no length floor); up to four recent token generations and previous client secrets stay
  masked across refresh, reload, token clear and OAuth disable, and an OAuth
  reload reaches new dials while existing sessions keep their handler.
- `/api/login` caps bodies at 1 MiB (`413` before the password check), bounds
  the body read with a 5 s deadline, and counts malformed, empty, oversized
  and multipart logins as failed attempts; multipart leaves no temporary
  files.
- Proxy-secret guessing is limited to 10 failed non-empty
  `x-mcp-proxy-secret` attempts per minute per socket address; while blocked,
  header-carrying requests get `429` with `Retry-After` before comparison even
  with the right secret, while requests without the header are unaffected.
- `search_tools` refuses queries over 4096 bytes (after trimming) before
  searching or journaling, and `queries-*.jsonl` older than 30 days is removed
  during rotation.
- Server HTTP redirects reject `https` → `http` downgrades, and configured
  server headers are sent only on the original request, not replayed on redirect
  hops — for downstream connections and nested `/tool-out` fetches alike.
- A failed session is dropped by identity (`conn.resetIf`), so the tool cache
  of a concurrently reconnected session survives, and a set's auth policy
  reload swaps tokens, openness, labels and service proof as one atomic
  snapshot.
- A call with neither `timeoutMs` nor `requestTimeout` waits at most 30 s for
  a free downstream slot while the call itself stays unlimited; `timeoutMs`
  now bounds both the slot wait and the call in `invoke_many`,
  `invoke_command` and nested paths.
- Deleting a set whose directory cannot be removed answers `500` with
  `ok:false`, `partial:true`, `error` and `cleanupError` (data-dir paths
  stripped, set secrets masked; full error logged) instead of `{"ok":true}`.
  Browse answers `409` when all 8 sessions are busy, and a failed `crypto/rand`
  aborts the open instead of reusing a constant id.
- `GET /api/calls` reports stopped sets' journal read errors in `errors` (and
  `unreachable`), while a running set's `/stats` error stays in `unreachable`
  and the log only; `GET /api/stats` adds `errors` for unreadable or corrupt
  history files and returns partial data, distinguishing a missing file from a
  read/parse error.
- `PUT`/`DELETE /api/env` answer `400` only for validation and `500` with a
  scrubbed, logged cause for disk/OpenBao failures; a partial delete and a
  committed write without durability (`durabilityError`) answer `500` with
  `partial:true` and keep the new state live. Non-string `env.json` values are
  skipped with a Warn, a 404 no longer erases a recorded OpenBao error, and
  set secrets are masked in error text.
- Raw call journals split into `raw-YYYY-MM-DD.N.jsonl` segments of 32 MiB
  with a 256 MiB daily budget (lines past it drop into `stats.dropped` with one
  Warn per day, counted from disk across restarts); a failed day fold keeps its
  raw segments and rotation returns errors; shutdown drain errors are logged
  and returned by `Close`; retention removes all segments of an expired day.
  The `search_tools` query journal also returns the close error when rolling
  over to a new day.
- `tools/list` over 20 pages with a remaining cursor is an error
  (`каталог сервера: больше 20 страниц tools/list — каталог неполон`) instead
  of a silently truncated cache; nested expansion failures go to
  `_meta.chainError` instead of being skipped; panel and prompt MCP clients
  check `isError`; a health probe cancelled by the caller is not cached as a
  failure.
- The OAuth store tolerates a `null` token entry; a corrupt token store or a
  broken global `oauth` block is logged with Warn; the callback answers `409`
  for a post-completion redirect, keeps a delivery that raced a wait cancel,
  and fails the wait when its HTTP server stops unexpectedly.
- Skill mutations re-check the set under its lock, answer `404` after deletion
  without recreating the directory, and distinguish a missing set directory
  from a missing skills directory; `pruneLock`, vector-cache write failures,
  server-log write failures and `ExportSet` missing servers are reported
  instead of dropped.
- Auto-restart failure records the cause in the set status and webhook; a
  reload timeout keeps its cause (unreadable `reload.status`/`reload.request`
  or an answer without the nonce) in the response and log; server logs include
  an unreadable set-log error; `mcprig status` exposes `usageError` and prints
  `—`/`ошибка: …` instead of `0`; `mcprig logs` exits `1` on a failed stdout
  write.
- Atomic writes expose committed-after-rename errors (`Committed` /
  `CommittedError`) so a durability failure is reported as partial without
  rolling back the new content: the registry and `env.json` update memory to
  follow disk, skill copies keep the written file with a durability warning,
  and quarantine writes log the warning and succeed.
- Round-3 durability follow-up: the registry returns an explicit durability
  error after updating memory (a committed `.bak` failure does not block the
  main write); a committed `servers.json`/`reload.request` write still runs
  `pruneLock`, sends `SIGHUP` and waits for the ack, and the set view/reload
  response carries `durabilityError` (scrubbed) instead of `500`; a committed
  config write on start logs `Warn` and starts; skill-copy durability warnings
  cover `materializeSkillFromDir` and committed rollback restores.
- Round-4 client-error scrubbing: panel API and set-view error fields (`error`,
  `reason`, `reloadError`, `durabilityError`, `cleanupError`, `failed` maps,
  `remoteError`) and history `errors`/`unreachable` reasons strip the absolute
  data-directory prefix and mask secrets (relative paths/file names stay, full
  causes logged); `reload.status` error text is scrubbed before writing;
  `registry.Open` normalization/seeding logs `Warn` and continues on a
  committed write while explicit `Save` returns an explicit durability error.
- Panel session expiry: a `401` from `get()`/`send()` or a response body with
  `"login":true` stops state/health/polling timers, closes open dialogs and
  clears their inputs, drops the old sets, servers, keys and rail, and replaces
  the content with a localized `Session expired — sign in again` /
  `Сессия истекла — войдите снова` message and a **Sign in** link to `/login`;
  late responses and clicks are ignored and the raw `HTTP 401` error bar is
  suppressed.
- `/login` is a server-rendered, no-JavaScript page that follows
  `prefers-color-scheme`, localizes EN/RU from `?lang=en|ru`, the hidden
  `lang` field on a form POST or `Accept-Language` (q-aware, Russian on a tie),
  and has a skip link, `<main>`, `role="alert"`, `:focus-visible` outlines and
  40 px controls. Every form failure (missing field `400`, malformed form `400`,
  oversized body `413`, bad credentials `401`, busy scrypt queue and per-IP
  limit `429`) is localized HTML; JSON `/api/login` keeps its statuses and
  bodies.
- The server form exposes the existing OAuth block for `http` servers
  (`disabled`, `callbackPort`, `redirectUrl`, `clientId`, `clientSecret`,
  comma-separated `scopes`): on edit `clientSecret` is masked as `***` and an
  empty field or `***` keeps the stored secret, while clearing the whole block
  sends `oauth: null` to remove it; mock mode checks the same shape and mask.
  The API contract is unchanged.
- Skills tab: fixed table columns keep the row actions inside the panel when an
  error or description is long; the embedded `mcprig-usage` row shows a
  localized description in the Russian panel without changing `SKILL.md` or
  MCP; demo mode `approve` and `approve all` update the in-memory lock. The
  Tools tab gained a name search combined with the server filter and reset by
  the row's **Tools** button.
- Accessibility and narrow screens: one visible `h1` per page, `#errbar` is
  `role="alert"`, the appearance menu walks visible items with
  `ArrowUp`/`ArrowDown` and `Escape` returns focus, the status bar is static in
  the content flow, 390 px tabs/page pills show a thin visible scrollbar, the
  KPI summary is a non-wrapping 2-column grid, and statistics tool names wrap
  instead of clipping.
- Acceptance: `scripts/acceptance/gui-phase4.cjs` adds 17 Playwright checks for
  the phase-4 GUI and accessibility work and runs after `panel.cjs` in
  `bash scripts/gate.sh --full`; `panel.cjs` is documented as 40 steps (28
  without `ACC_DAP`).
- The prompt for a stopped set (`POST /api/sets/<id>/prompt`, from
  `tools.lock.json`) skips entries marked `stale`, matching the panel tools
  list: tools the server no longer lists do not reach the prompt, while their
  records and approvals stay for their return.
- Skills panel answers scrub the absolute data-directory prefix in both native
  and slash form, so a Windows `skillsDir` error (reported with `/`) no longer
  exposes the data directory in `errors`.
- Both autostart failure warnings (`автостарт набора не удался`) pass the error
  text through `safelog.Value` (`internal/manager/api.go:399,1800`, boot
  `Autostart` and `POST /api/sets`): CR/LF from a start error cannot forge an
  extra journal line; the HTTP answer, the one-time set token and the error
  passed to `failSetAdd` are unchanged. Regression test
  `TestAutostartLogSanitizesStartError` covers both sites (CodeQL alert #173,
  `go/log-injection`).
- Directory skill copies that hit a committed error report it through
  `logSkillCopyUpdateError`: the log carries `копия записана, но durability не
  подтверждена: …` instead of `копия не обновлена`, while a rollback whose
  restore is committed warns `прежняя копия восстановлена, но durability не
  подтверждена`; `TestPhase2SkillCopyDirCallerLogsDurability` and
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns` cover both.
- `POST /api/sets/<id>/keys`, `PATCH /api/sets/<id>/keys/<keyID>` and
  `DELETE /api/sets/<id>/keys/<keyID>` check the set again after writing the
  key (`IssueKey`/`SetKeyNote`/`RevokeKey`) and answer `404` (`набор … не
  найден`) when a concurrent delete removed it, instead of dereferencing a nil
  set; `TestKeyWriteRaceWithSetDeleteReturnsNotFound` covers all three handlers
  (`issue`/`note`/`revoke`, LOW #8 `code.md`).
- Data-directory scrubbing strips a trailing `/` or `\` from `dataDir`, so an
  error that names the directory with a trailing separator is scrubbed as well
  (`TestScrubDataDirCutsNativeAndSlashPrefix`).
- Creating a server with the mask `***` no longer stores the literal mask:
  `AddServer` drops masked `oauth`/`env`/`headers` values of a new server
  (there is nothing saved to keep), so `registry.json` has no `***`
  (`TestAddServerDropsMaskedValues`, `TestPhase7ServerPostDropsMaskedSecrets`).
- Panel sign-in page and OAuth start: `GET /login` serves `EN`/`RU` and theme
  switches (`?theme=dark|light` forces the palette, links keep other query
  parameters, hidden `lang` and `theme` fields keep both choices across form
  errors), and when password sign-in is off (`MCPRIG_AUTH=off` or proxy only)
  `404` renders a localized explanation page instead of a bare Not Found. The
  panel's `startAuth` catches a failed `POST …/authorize`, shows the error in
  the dialog and `#errbar`, and retries after 3 s.
- `search_tools` is now checked against the set's `rateLimit` under the pair
  `mcprig/search_tools` (refusals counted as `throttled`), closing the bypass
  where a client skipped the limit via the fan-out search and query journal
  (`TestRateLimitCoversSearchTools`).
- The search query journal `queries-*.jsonl` has a 64 MiB per-day budget:
  lines past it are dropped, counted in `stats.dropped`, a warning is logged
  once per day, and the search is not delayed; after a restart the byte count
  starts from the existing day file (`TestQueriesLogRespectsDailyBudget`).
- C5/C6 fixes: skill filesystem `EACCES` maps to `409` with `нет доступа`
  instead of `500` (`skillFsError`); a broken skill's `item.Error` from
  `/api/sets/<id>/skills` is scrubbed for the data directory and secrets; browse
  returns `409` before starting an upstream session when all eight sessions are
  busy (`busyLocked`); `/api/*` responses carry `Cache-Control: no-store`;
  `fail()`, env, webhook and skill log errors pass through `safelog.Value` so
  CR/LF cannot forge log lines, and the OAuth callback success page uses
  `setHTMLHeaders` (CSP); `startStatus` sets `PrewarmOnContact` only after
  `StartStatus`; root-skip chmod tests are replaced by structural failures
  (`TestSkillFsPermissionMapsToConflict`, `TestSetSkillsScrubsItemError`,
  `TestPhase7APIResponsesNoStore`, `TestPhase7FailAndEnvLogsSanitizeError`).
- `/login` checks the HTTP method before `loginEnabled()`: in proxy-only mode
  `GET /login` still answers `404` with the localized HTML page and CSP, while
  `POST`/`PUT /login` answer `405` instead of the disabled-login path
  (`internal/manager/api.go:653,679`, F-2;
  `TestLoginMethodCheckedBeforeLoginEnabled` in `auth_off_proxy_test.go`).
- The sandbox timeout test is stable under load: `TestSandboxCallTimeout` in
  `internal/mcpserver/sandbox_timeout_test.go` waits 12 s and asserts the call
  ends within 8 s (F-3); mutation without the timeout fails
  (`вызов не оборван по timeoutSec`, 14.25 s), with the fix it passes
  (`sleep call elapsed 1.119059998s (limit 8s)`), repeats 10/10 and 4×3 pass.
- The calls table stays inside the panel on narrow screens:
  `web/index.html:599` wraps it in `.table-scroll` and `web/app.css:510` sets
  `overflow-x: auto`; `scripts/acceptance/gui-phase4.cjs:735` adds scenario Z4
  (768 px, RU, dark/light, no horizontal page overflow); the GUI walk now has
  21 checks (F-5 Z4, M2 skip-link, Z3b 40 px targets).
- `safelog` hardening for phase-7 review LOW-1/LOW-2: `envSecrets` and
  `body.Value` scrub the new env secret from `/api/env` errors
  (`internal/manager/api.go:1296,1313,1365,1389,1427`), and reload/conflict
  errors are scrubbed by `scrubReloadSecrets`/`scrubReloadClient`
  (`internal/manager/runtime.go:741-913`); the new log tests cover manager
  api env/CSRF/panic/OpenBao, oauth, downstream, httplisten, skills and cmd
  logs.

- Gate and test stabilization under load (PR #115): `scripts/gate.sh` and
  `.github/workflows/release.yml` pass `-timeout 20m` to `go test` like CI;
  `scripts/tests/gate-timeout-test.sh` keeps the three files in sync and now
  ignores comment lines when scanning for `go test`; `e2e/lifecycle_test.go`
  probes the set explicitly and uses bounded build/HTTP/close waits that
  outlast `DefaultShutdownBudget`, closing the panel log descriptor and
  reaping the child, with stricter restart/log assertions.

### Changed

- Gates and CI: `scripts/docs-check.sh` ignores `.review/`, including in the
  orphan check; CI cross-builds and cross-vets tests for `darwin/amd64`,
  `darwin/arm64` and `windows/amd64`, and runs real `go test ./...` jobs on
  `macos-latest` (with `-race`) and `windows-latest` (without `-race` in the
  first iteration; POSIX-only tests and `e2e` skip with an explicit reason).
  The release archives remain linux/darwin on amd64 and arm64; Windows is a
  supported build/test target with no release archive in this phase.
- Panel acceptance Y4 waits for the UI operation (`st.busy` / `#run`) to finish
  before `#search-save`, removing the race in the scenario.
- `MCPRIG_AUTH=off` now wins over `MCPRIG_PASSWORD`, `MCPRIG_PASSWORD_HASH` and
  `MCPRIG_PROXY_SECRET` (mode `none`), while a configured proxy secret still
  enables trusted `X-Forwarded-*` handling.
- The agentbench recorder reads raw journal segments in numeric order
  (`raw-YYYY-MM-DD.N.jsonl`).
- Gates and CI: `scripts/gate.sh --full` also runs `contract-e2e` with
  `E2E_AUTH=1` against a second isolated password-protected panel (free port
  of 9130–9189, generated password passed only through the environment); CI
  gained `sandbox-e2e` (bubblewrap) and `contract-e2e` jobs, and the
  `acceptance` job now runs `gui-phase4.cjs` after `panel.cjs`.
- Contract suite: with `E2E_AUTH=1` it logs in via `POST /api/login`
  (`E2E_USER`, default `admin`; `E2E_PASSWORD` required), keeps the cookie,
  sends `Origin` on unsafe methods, and checks the anonymous `401` with a
  separate client without a cookie jar.
- Regression tests: `oauth.Store` `Save`/`SaveClient` roll back memory on a
  write failure, `New` releases the data-directory lock on an auth, registry or
  `env.json` error, root-skip chmod tests are replaced by structural failures
  with no `t.Skip`, the race tests assert results, and
  `TestSandboxCallTimeout` uses a 3.5 s elapsed threshold.
- Release scripts: `scripts/release-notes.sh` and `scripts/release-docs-check.sh`
  accept only `X.Y.Z` tags — the shared `-baseline`/`-improved` suffix mapping
  was removed, `release-notes.sh` looks for the exact `## [tag]` section, and
  `release-docs-check.sh` no longer checks two-build suffixes; `normalizeVersion`
  keeps only the `v` prefix. The legacy `v0.7.0-baseline`/`v0.7.0-improved`
  tags remain in git history.
- Gates: `scripts/gate.sh` unsets inherited `MCPRIG_*` environment variables
  before running, so a shell `MCPRIG_PORT`, password or TLS setting cannot shift
  the test port range or change gate behavior.
- Vector cache: `saveVectors` writes through `atomicfile.WriteNoSync` (temporary
  file plus rename, 0600 file and 0700 directory, no fsync) and wraps its errors
  as `кэш векторов: %w`; the cache API is unchanged, while the implementation
  and some error paths/log text now follow `atomicfile`.
- Lean cleanup: `containsName` and `exposes` are replaced by `slices.Contains`,
  the dead `_ = envLine` assignment is removed, and the
  `skillFrontmatter`/`skillResource` aliases are gone: `skillEntry` uses
  `downstream.SkillFrontmatter`/`downstream.SkillResourceRef` directly while the
  `namespaceSkill`/`diskManifest` signatures stay, without changing wire bytes
  or `toollock` hashes. Test seams and regression tests were added for reload
  budget, stats clock, session store, vector-cache file modes and skill-copy
  durability.
- Release hygiene (phase 7, no open 0.9.5 debts): both changelogs declare
  `Keep a Changelog 1.1.0, SemVer` and `scripts/release-docs-check.sh` enforces
  that header plus the `deploy/README.md` pins; `bump_version_pins` and
  `release.sh` bump `deploy/README.md` with the other pins (nine files) and the
  new `scripts/tests/release-docs-check-test.sh` covers the FAIL cases. The
  deploy README and both install pages document the immutable `@sha256` override
  through `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` (`latest` stays the compose
  default). `release.sh` prints the digest of all five GHCR tags, including the
  flat `X.Y.Z`, and `release.yml` writes `digests.txt` and appends the digests
  section to the release notes; `versioning.md` and `dev/release.md` (EN+RU)
  match the fact. `release.sh` also updates the CHANGELOG section and link
  block (`[Unreleased]` → `compare/vX.Y.Z...HEAD`, adding
  `[X.Y.Z]` → `compare/vPREV...vX.Y.Z`) through
  `scripts/lib/release-changelog.sh`; `scripts/tests/release-changelog-links-test.sh`
  runs in the gate.
- Docker check: `scripts/image-smoke.sh` builds `slim` and `full`, checks
  `serve --version`, panel `/healthz` and the full `npx` smoke; `--scan` adds
  the Trivy gate. It runs locally in `scripts/gate.sh --full`, in the CI
  `docker` job on every pull request/push, and backs `make ci-image`.
- CLI, tests and gates: CLI flags are parsed once per run (`parseCommand`
  returns a `run*Config` closure; `parseArgs` stays as a test-facing split),
  `TestParseCommandFlagsOnce` covers help/extra-argument errors for every
  subcommand; `scripts/gate.sh` runs `scripts/tests/release-docs-check-test.sh`;
  `scripts/sandbox-e2e.sh` requires `--- PASS` per Go test and checks the
  sandbox `timeoutSec` call (15 checks); `scripts/contract-e2e.sh` fails
  unless `--- PASS: TestContract` is present; `TestSandboxCallTimeout` sleeps
  5 s; the reload race test allows only the expected refusal after a command
  change and fails on unexpected tool errors. `scripts/acceptance/gui-phase4.cjs`
  now has 18 checks (new scenario O3: a failed `POST …/authorize` shows the
  error in the dialog and `#errbar` and retries). The reload durability test
  (`internal/manager/durability_phase2_test.go`) now uses a ready handshake,
  a single `cmd.Wait()` and a `signal.Notify` SIGHUP handler, so it is free of
  the data race and does not hang under an inherited `SIG_IGN`; unused CLI
  wrappers `runLogs` (`cmd/mcprig/logs.go`) and `runStdio`
  (`cmd/mcprig/main.go`) were removed after the single flag parse (CLI
  behaviour unchanged).
- Phase-7 acceptance fixes and §7 debts: `.github/workflows/ci.yml` now
  triggers on push to `dev` as well as `master`, so merge commits in `dev` are
  checked (F-1); `scripts/lib/release-digests.sh` and the offline
  `scripts/tests/release-digests-test.sh` (stub Docker: buildx ok, fallback
  manifest, invalid digest, unavailable, no docker, `report_images`) are wired
  into `scripts/gate.sh`, and `release.yml` keeps an inline fallback for old
  tags; `scripts/soak.sh` calls `search_tools`, verifies `queries-*.jsonl`
  growth and settles before the final sample; `internal/stats/queries_day_test.go`
  covers the day rollover; `cmd/mcprig/parsecommand_exec_test.go` executes all
  `parseCommand` closure branches and `serve`/`stdio`/`panel` subprocesses;
  `internal/manager/shutdown_test.go` uses a 2 s budget, 3 s limit and
  `EADDRINUSE` retry; GUI O3 has mutation evidence (FAIL without the fix, PASS
  with it).

### Docs

- Panel, configuration and CLI: a client-supplied set `id` in `POST /api/sets`
  is `400` while `token` is ignored; the top-level table lists `rateLimit`,
  `profiles` and `search`; the OAuth sections state that the flow always
  requests a refresh token and adds `offline_access` when the provider
  advertises it (Keycloak needs the user's `offline_access` role/scope).
- `agentbench-testing.md` points to the frozen holdout file's canonical hash
  instead of report-time test files that are not in the tree; `CHANGELOG`
  compare links account for 0.9.5; `history/index.md` lists the
  `2026-12-11-spec-coverage` audit and keeps its table intact.
- `versioning.md`, `dev/release.md`, `install.md` and `deploy/README.md`
  (EN+RU): the release surface tables, the flat GHCR tag, the digest report,
  the `@sha256` override and the contract-e2e/image smoke checks now match the
  repository; `versioning.md` is version-neutral (no `v0.9.5` literal, F-4),
  and `dev/development.md`/`scripts/acceptance/README.md` document 21
  `gui-phase4.cjs` checks (M2 skip-link, Z3b 40 px targets, Z4 768 RU
  dark/light), `release-digests-test` and the soak `search_tools` growth check;
  `AGENTS.md` lists the image build and smoke in `gate.sh --full`.
- Panel auth and configuration (EN+RU): `panel.md` documents `?theme=dark|light`,
  preference links and hidden fields on `/login`, the localized `404`
  explanation when password sign-in is off, the warning (not refusal to start)
  for `MCPRIG_PROXY_SECRET` shorter than 32 characters and the proxy rule to
  overwrite or strip a client-supplied `x-mcp-proxy-secret`;
  `configuration.md` documents `search_tools` under `rateLimit`
  (`mcprig/search_tools`) and the 64 MiB daily budget of `queries-*.jsonl`;
  `openspec/specs/panel-auth/spec.md` covers the login switches, hidden fields
  and the 404 explanation.

- Gate and test documentation (PR #115 and the final sync): the PR templates,
  `install.md` and `versioning.md` (EN+RU) show `-timeout 20m`; `codemap.md`
  lists `scripts/tests/gate-timeout-test.sh`; HDAE records `0011`/`C11` and
  the merged PR #113/#114/#115 chain, and the Hermes prompt reflects the
  updated candidate facts.
- Documentation and OpenSpec: `***` in the server-create input is discarded
  instead of stored (saved values are not overwritten); panel and set logs keep
  the full context, path and cause with known secrets masked.

## [0.9.5] - 2026-12-12

### Fixed

- `invoke_many` entries always carry `result`: `""` is an empty answer and
  `null` is no answer, so a client can tell them apart.
- `POST /api/sets` refuses a client-supplied `id` with `400` instead of silently
  renaming the set.
- Deleting a skill renames its directory aside first, so a read-only skills
  directory answers `409` and keeps `SKILL.md`; a successful delete removes the
  whole directory.
- Descriptor records of tools a server no longer lists are marked stale and
  hidden, so the panel's Tools count, `GET /api/sets/<id>/tools` and
  `list_servers` agree, while approvals and pending waits survive a tool's
  disappearance.
- A skill manifest with frontmatter beyond `name` and `description` is no longer
  silently approved by the v1→v2 lock migration; a person approves it.
- A missing `tools.lock.json` logs a warning, and an unparsable one makes
  `list_commands` mark every tool of the server `changed` (fail-closed).
- Secret masking sorts values longest-first, so an overlapping short secret no
  longer leaves the tail of a longer one in the output (#92).
- The panel mask in `GET /api/state`, `GET`/`POST /api/servers` and the server
  editor is narrowed to sensitive key names and explicit secret shapes: known
  token prefixes, URLs with credentials and long high-entropy strings stay
  `***`, while URLs, hosts, paths, IPs, numbers and plain words are visible
  again. The proxy's log and tool-output redaction is unchanged.

### Changed

- Docs: existing main specs `mcp-proxy`, `manager-lifecycle` and `panel-api`
  gain the detailed meta-tool I/O, catalog caps and truncation markers, the
  listening-socket ownership and bounded-shutdown guarantees, and the
  `open`/`token` set semantics; the auth requirement duplicated in `panel-api`
  is left to `panel-auth`; behaviour is unchanged.
- Docs: three main specs join the OpenSpec layer — `notify` (webhook events,
  transition dedup, retries and a token-free body), `tracing` (traceparent
  validation, spans, downstream forwarding, secret exclusion and OTLP gating)
  and `install-upgrade` (one build, on-disk layout, systemd units, channels,
  versioning, migrations and MCP Registry); behaviour is unchanged.
- Docs: two main specs join the OpenSpec layer — `warm-idle` (background
  warm-up, idle eviction, re-arming and the runtime report) and `cli-contract`
  (the ten subcommands, exit codes, `init`, `doctor`, `warm`, `approve`,
  `status`, `logs`); behaviour is unchanged.
- Docs: two main specs join the OpenSpec layer — `search-pipeline` (BM25F,
  dense, RRF, rerank, degradation states, budgets, query journal) and `sandbox`
  (bubblewrap mounts, network, limits, `onUnavailable`, probe); behaviour is
  unchanged.
- Docs: three main specs join the OpenSpec layer — `statistics-history`
  (client labels, counters and percentiles, on-disk retention and the search
  query journal), `skills-extension` (the skills surface, sources, quarantine
  and copies) and `set-policy` (`rateLimit` and key profiles); behaviour is
  unchanged.
- Docs: two main specs join the OpenSpec layer — `secrets` (the `${VAR}` and
  `{file:}` reference forms, their resolution chain and the start-time `409`)
  and `downstream-oauth` (the client-side OAuth flow, token storage and the
  panel's authorize routes); behaviour is unchanged.
- Docs: the `panel-auth` and `panel-control-plane` main specs contract the
  panel's access model and its remaining HTTP API; behaviour is unchanged.
- Docs: a spec-coverage audit records what the four main specs cover, the 20
  behaviours they leave uncontracted with code references, and the proposed
  specs and priority order
  (`docs/history/audits/2026-12-11-spec-coverage.md`); behaviour is unchanged.
- Docs: two main specs join the OpenSpec layer — `set-http` (the set's HTTP
  transport, bearer keys, `/healthz`, redacted `/stats`, `/tool-out`) and
  `config-format` (`servers.json`, soft fail, reload versus restart); behaviour
  is unchanged.
- Docs: the alternatives table's last-activity dates are re-checked against the
  GitHub API on 2026-12-11; the site and both READMEs carry the same state date.
  The demo walkthrough GIF is re-recorded from the current panel, and
  `design/ui/capture-demo.cjs` reproduces it.
- Docs: the OpenSpec spec layer is initialized with four main specs
  (manager-lifecycle, mcp-proxy, panel-api, registry-ports); the working spec
  for external skill sources moved to `docs/history`, and its main spec is
  postponed until D1–D5 are closed. Behaviour is unchanged.
- Docs: the `registry/ports` capability spec is renamed to `registry-ports` so
  the OpenChamber OpenSpec board accepts the id; behaviour is unchanged.
- Internal cleanup: dead code and duplicate tests left after audit 2 are gone; behaviour is unchanged.
- Release process: the procedure gains a pre-release acceptance step — a
  candidate from `dev`, installed over the current release with a backup
  (`$MCPRIG_DATA_DIR/backups/<time>-accept-<version>/`), then the CLI, live-set
  and panel walk before the Hermes prompt and the tag. The rules are in
  `docs/en/dev/release.md`.

### Fixed

- Proxy: `structuredContent` is now masked at any depth — objects and arrays —
  by the secret inventory and by sensitive key names (`authorization`, `token`,
  `key`, `secret`, `password`), with shape and non-string types preserved; the
  `tool-out` dump passes through the same scrub. This closes the case where an
  upstream echoes a key in nested error details.
- Panel: `GET /api/state` and the `/api/servers` read APIs no longer return
  literal `env` or `headers` values — a sensitive key or a value of 8+
  characters after `Bearer ` is answered as `***`, and a `***` sent back on an
  update keeps the stored secret instead of overwriting it or storing the mask.
  `GET /api/export` stays literal: it is the operator's backup. `oauth.clientSecret`
  is masked on read too, and a server's `oauth` block is persisted and validated
  on create/update instead of being silently dropped; an invalid block answers
  `400`.
- Builds move to Go 1.27.5 and `golang.org/x/net` v0.64.0: govulncheck no
  longer reports the standard-library issues GO-2026-7037/7038/7039/7049 and
  GO-2026-7051 in IDNA; CI, CodeQL and release workflows pin the same
  toolchain.
- Skills: the approval hash now covers the whole frontmatter, and
  `skills.lock.json` carries `version: 2`; a new or migrated entry records
  `hashVersion: 2`. A lock written by an older release is read as-is and
  migrated on the skill's next appearance without raising `pending`; an entry
  that already records a pending change keeps waiting for a person. An edit
  to any frontmatter field needs a new approval. Own skills come first in
  `skills/list`.
- Registry: a literal absolute `skillsDir` must exist, be a directory and read
  as one when the server is saved — the API answers `400` instead of `201`; the
  check opens the path through `os.Root`, the same call the reader uses, and a
  symlinked directory stays allowed.
- Config: a global `permissions` block with an unknown key or a bad `default`
  fails the load with the field name instead of being dropped, which used to
  turn `default: deny` into allow-all.
- Panel: the `TOOLS` counter in the set head no longer freezes after a server is
  added to a running set; a 5 s tick refreshes it while the calls history is paged.
- Panel: a set that does not take its stop within the shutdown budget no longer
  holds the service until `TimeoutStopSec`, and on Linux a set process dies with
  the panel (`Pdeathsig`) instead of being orphaned.
- Browse: a failed catalogue listing fails `POST /api/browse` with the upstream
  error instead of returning an empty catalogue.
- Reload: `transport.toolOutBase` and `transport.setId` now appear in
  `restartNeeded` — both are fixed at startup, and a reload changing either used
  to report success while the old marker base and the old `/tool-out/<set>/`
  route kept serving.
- Serve: the `/tool-out` marker now takes its host from `-addr` as well as its
  port, so `serve -addr 192.168.1.5:8080` no longer advertises
  `transport.host`. An `-addr` without a host (`:8080`) keeps the request-Host
  fallback.

## [0.9.4] - 2026-12-10

### Added

- Local CI: `make ci` runs the required checks from
  `.github/workflows/ci.yml` in one command — `golangci-lint` and `gitleaks` at
  the pinned versions over the whole history, then `scripts/gate.sh`.
  `make ci-image` builds both image targets and runs the Trivy scan where
  Docker is available.
- Acceptance: `scripts/acceptance/deploy-matrix.sh` checks the address the
  `/tool-out` truncation marker promises under five deployment models — a
  public address with and without an explicit port, an unspecified `0.0.0.0`
  host (the marker falls back to the request `Host`), a manual `serve -addr`
  that differs from `transport.port`, and the legacy path without a set id
  (foreign set id, missing token, missing key). The `acceptance` CI job and
  `bash scripts/gate.sh --full` run it.
- Skills: a server can now serve skills from a directory — `skillsDir` on a
  server entry (absolute, or relative to the set data directory) is read by the
  proxy itself, with no downstream session. Both layouts are supported: a parent
  of skill directories with `SKILL.md` in each, or a single `SKILL.md` directly
  in the directory (named by `frontmatter.name`, directory name ignored). These
  skills get the same namespace (`skill://mcprig/<server>/<name>/…`), quarantine
  (`skills.lock.json`, automatic first approval, `changed`/`pending` on a new
  hash), approved copies (shared 64 MiB set budget), permissions, secret scanning
  and limits as extension skills: 1024 per server, 8192 per set, 512 files and
  16 MiB per skill, description 1..1024 runes. A server may carry both
  `skillsDir` and `expose: ["skills"]`: `skillsPriority` (`extension` by default,
  or `dir`) picks the one served, the losing source is neither read nor listed,
  and `_meta.skills.skipped` reports it as `source ignored by priority`.
  `skills/list` paginates and `resources/list_changed` is sent to subscribed
  sessions after a reload and after an approval.
- Sets: two independent startup flags, `autostart` and `resume`. `autostart`
  starts the set with the service every time (as before); `resume` starts it
  after a service restart only when it was running at shutdown, so a set
  stopped by hand stays down. Both are off by default and both appear as
  checkboxes in the panel — in the creation form and on the set's Search tab.
  `resume` travels in `GET`/`POST`/`PUT /api/sets`; the manager-written
  `lastState` stays internal
  ([#51](https://github.com/akrhin/mcprig/issues/51)).

### Changed

- Panel, Skills tab: the server form carries `skillsDir` and a `skillsPriority`
  select (shown only when the path is set), and the tab shows the skills a
  server contributes next to the set's own inventory — a `dir: <server>` badge,
  an `ignored by priority` mark on the losing source, a `server` counter, six
  counters in total (`embedded`, `data dir`, `server`, `downstream`, `pending`,
  `approved`) and i18n for every label. A server-directory error lands on the
  warning line above the table instead of a row, `${VAR}` in the path is
  expanded as the set process does, and a per-skill error is masked like any
  other. The quarantine table gains a **Digest** column (short hash, full
  approved/seen hashes in the tooltip), a `dir:`/`extension:` source badge, and
  **approve all** for every changed row; `GET /api/sets/<id>/skills` exposes
  `skills[].server`/`active`, `counts.server` and `lock[].source`.
- Sets: without the new flags the behaviour is that of 0.9.3 — a
  `registry.json` written earlier reads as `resume: false` and
  `lastState: ""`, and only `autostart` brings a set back with the service.
- Release: `scripts/release.sh` runs the whole procedure — preflight, branch,
  version bump, `release-docs-check`, the annotated tag before the gate, the
  gate, the pull request into protected `master`, the merge and the Gitea
  sync — with a read-only `--dry-run` plan and a `--no-push` stop after the
  gate. The checklist and the install-after-release steps are in
  [docs/en/dev/release.md](docs/en/dev/release.md).

### Fixed

- Skills from a directory: a changed manifest is held by the quarantine on
  `skills/get` and `resources/read`, not only in the list, and an unreadable
  `skills.lock.json` refuses every directory skill and serves no copy
  (fail-closed). A cancelled read no longer poisons the directory cache with a
  half-loaded snapshot, and an interrupted copy write restores the previous
  approved copy instead of leaving a mixed marker and bytes.

## [0.9.3] - 2026-12-09

### Changed

- Skills: the protocol layer now uses the MCP Go SDK's `extensions/skills`
  package — `skills.AddHandlers` on the server, `skills.AddMethods` with the SDK
  wire types and `skills.Get` on the downstream client — instead of hand-written
  handlers and JSON types. Behavior is unchanged, including per-entry skip
  reasons and the first-duplicate-wins rule. A downstream entry's `origin` now
  travels in `_meta.origin` (the SDK skill type has no top-level room for it);
  a client that read the old top-level `origin` must read `_meta.origin`. Skill
  names and resource URIs are now admitted with the SDK's own rules (lowercase
  Unicode letters/numbers, no `--` or edge hyphen; no query, fragment or dot
  segment), so an entry the SDK would reject is skipped with its reason instead
  of failing the whole page. The package has no tagged SDK release yet, so
  `go.mod` pins the pseudo-version `v1.9.1-0.20261127104346-48c1dd0dd3b1`.

### Added

- CI: Dependabot updates of the `actions` group are auto-merged once the
  required checks pass; Docker and Go bumps stay manual.

### Docs

- Reload: `architecture.md` states the rule that a started call runs to its own
  deadline and its outcome is journaled, while only work that has not started is
  cancelled.
- Panel and meta-tools: `POST /api/sets` refused before the record exists (a busy
  port) answers `error` alone, while a failed `autostart` answers with the set
  view and its token; a nested set's skill is visible in `skills/list` and
  readable through `read_resource` only when that server names `skills` in
  `expose`.

### Fixed

- Tool-out: a set under the panel now carries its id in the marker path —
  `/tool-out/<set>/<name>?t=…` — so a proxy on one HTTPS origin can route each
  set by path; a manual serve without a set id keeps `/tool-out/<name>`. The set
  listener serves both paths, answers `404` for another set's id, and a nested
  set's restore accepts both forms while still fetching the configured address.
- Tool-out: the marker and the request-Host authority now name the port the
  listener actually bound: `serve` binds before building the handler, so `-addr`
  wins over `transport.port`. The panel writes only a public `toolOutBase`; the
  set process derives `<configured host>:<bound port>` without one, and a
  wildcard bind keeps the request-Host fallback with the actual listener port.
- Tool-out: on a wildcard bind (`transport.toolOutBase` empty) the truncation
  marker is now built from the `Host` of the request that produced the answer,
  so the default deployment returns an absolute `http://<Host>/tool-out/...`
  address instead of a relative one a client would resolve against the panel
  origin. Stdio and an empty or invalid `Host` keep the relative form;
  `MCPRIG_PUBLIC_URL` (via `toolOutBase`) still wins.
- `read_resource` now serves a proxy-owned `skill://mcprig/...` resource from
  the live skill snapshot when `server` is omitted, instead of refusing the
  call; a non-skill URI without `server` still errors, but the message names the
  working option.
- Downstream log: a single stderr `Write` larger than the 256 KiB cap now
  returns `io.ErrShortWrite`, and a tail whose truncation failed returns
  `io.ErrClosedPipe`, instead of a nil error with fewer bytes accepted than
  offered — a dropped head is reported as the `io.Writer` contract requires. A
  tail re-marked after truncation is now cut to the 256 KiB ceiling exactly, so
  the start mark no longer pushes the file over the cap by its own length.
- tool-out: the truncation marker of an HTTP set now carries an absolute
  `http://host:port/tool-out/<name>?t=<token>` URL instead of the relative
  `/tool-out/…`, which a client resolved against the panel origin and got
  `401`/`404` from — as if the answer had been lost. The scheme and an
  explicitly named port come from `MCPRIG_PUBLIC_URL`; an `https` public
  address points the marker at the panel's proxy, which must route `/tool-out`
  to the set. The panel writes that address as `transport.toolOutBase` (path
  and query dropped); without a usable public address it uses a non-wildcard
  bind address and the set's own port, and with neither the marker is built
  from the request `Host` (absolute), staying relative only for stdio and an
  empty or invalid `Host`. A nested set's restore accepts both forms, and never
  trusts the marker's host: the fetch goes to the configured address.
- Transport: a client that disconnects during a tool call now cancels work that
  has not started — queued slots, permission checks and the dial — instead of
  letting it continue and run the tool after the client left. The stateless
  handler propagates the POST context for `2026-07-28` requests; a call already
  started is detached in `callTool` and still runs to its own deadline and
  journal row.
- Panel: the prompt builder decodes `describe_commands` with `json.Number`, so a
  numeric secret above 2^53 is masked exactly instead of leaking rounded
  (`12345678901234567000`); the other numeric literals in the schema stay
  byte-for-byte.
- Set: `describe_commands` serves `inputSchema` from the upstream's `tools/list`
  bytes — HTTP through a round-tripper, stdio through a connection wrapper —
  instead of the SDK-decoded `map[string]any`, where a number above 2^53 is
  already rounded. An SSE event is captured as soon as its blank line arrives,
  not when the stream closes. The quarantine hash normalizes those bytes back to
  the decoded map (sorted keys, `float64`), so existing `tools.lock.json`
  approvals and the panel's own hash stay valid. The prompt builder also masks
  the `encoding/json` rendering of a numeric secret's `float64`, so a schema
  that arrives rounded anyway (an unrecognized transport, a split SSE frame)
  still cannot leak.
- Panel: a failed log rotation no longer lets the old file grow past 5 MiB. The
  file stays at the ceiling, further lines are kept only in the 2000-line
  in-memory tail, and opening a fresh file is retried after another 5 MiB of
  skipped output; a successful retry writes the new lines to the new `.log`
  again.
- Panel: `/api/calls` pages by a `(time, seq)` cursor. Rows carry `seq`,
  `before_seq`/`after_seq` break a tie between equal timestamps (a seq without
  its time or without `set` is `400`), and the merged answer without `set`
  stays time-only.
- Quarantine: `tools.lock.json` is parsed again only when its mtime or size
  changes; the file is still opened on every call, so an unreadable record is a
  refusal, and a failed read or a write through `observe` drops the cached copy.
- Rate limit: at the 4096-bucket cap a new pair is served uncounted instead of
  evicting a bucket, so neither a neighbour's quota nor the caller's own burst
  is reset; idle buckets still age out after 10 minutes.
- tool-out: each saved answer now gets a random per-dump token, written beside
  the key fingerprint in the `.owner` sidecar and named in the marker as
  `/tool-out/<name>?t=<token>` over HTTP. Reading checks both with a
  constant-time compare: another key, a missing or wrong token, or an owner
  file from before the token answer `404`, so knowing the name — even with the
  same key — no longer reads another call's answer. The token never reaches the
  log; over stdio the marker keeps the path and no token is printed.
- Downstream HTTP: a response body the SDK buffers — a JSON answer or an error
  body — is capped at 16 MiB; a larger one fails the call with
  `ответ слишком велик: …` instead of buffering without bound. A 2xx
  `text/event-stream` is still read incrementally, so a long stream is not cut.
- Retry: `invoke_command` repeats a call only when the request provably never
  left the set (a failed dial or transport write). A connection that broke after
  the request was sent is not repeated, so a side effect cannot be performed
  twice; the failed call returns and the next call dials a fresh session.
- Nested sets: an answer truncated by the inner set is restored from its dump — a
  local file for a stdio set, `GET /tool-out` with the server's headers for an
  HTTP set — and cut once by the outer set with a marker the client can fetch.
  When the dump is unreachable, the cut answer names the reason; an OAuth-only
  `/tool-out` cannot be fetched, because only configured headers are sent.
- `invoke_many`: the whole fan-out answer is capped at 1 MiB and cut
  structurally, with the full answer in `tool-out/`; per-call `maxBytes` is
  unchanged, and a fully failed fan-out keeps `isError: true`.
- Truncation: a JSON answer without long strings no longer falls back to a raw
  cut. An array loses whole tail elements and an object its largest entries, so
  the values that remain are intact and the answer stays valid JSON.
- Panel: the agent prompt masks a secret inside tool input schemas even when the
  secret contains JSON special characters (`"`, `\`). The schema is scrubbed by
  its parsed values, so the escaped form (`\"`, `\\`) no longer leaks past the
  mask; a schema that is not valid JSON falls back to the literal replacement.
- Panel: the agent prompt also masks a numeric secret in tool input schemas. A
  downstream that embedded an env or header secret as a JSON number no longer
  leaks it through `GET /api/sets/<id>/prompt`; every other number stays
  byte-exact.
- Downstream HTTP: the transport the manager uses for health probes, the prompt
  catalog and warm-up now applies the same 16 MiB body ceiling as the call
  transport, so a hostile or broken set cannot make it buffer a multi-gigabyte
  answer.
- Nested sets: an error answer truncated by the inner set is restored like a
  success, so its tail is no longer lost and `isError` stays set. A local dump
  marker is read only for a stdio inner set and its `?t=` token must match the
  `.owner` sidecar, so a semi-trusted HTTP set cannot name an arbitrary local
  dump. The error text of a failed `/tool-out` restore no longer carries the
  `?t=` token: the transport error's URL is replaced with the tokenless form.
- Reload and disconnect: a tool call that has reached the downstream is never
  interrupted — it runs to its own deadline and its outcome, including a
  transport failure without a result, is written to the journal. Only work that
  has not started (queue, permissions, dial) is cancelled. A dropped entry is
  retired at once (new calls get the reload refusal, an in-flight connect is
  cancelled) and closes after its last started call ends, with no fixed close
  window and no SIGKILL mid-call.
- Panel: the call journal is deeper — the recorder ring and the stopped-set tail
  are 4096 calls, and the manager reads up to 8 MiB of a set's `/stats` — so the
  panel pages further back; the page cap, response shape and cursor are
  unchanged. A stopped set's `seq` comes from the raw file's day ordinal and the
  row's line number, so it survives a set restart and a midnight window shift.
- `search_tools`: `limit` now has one contract in the schema and the handler —
  `0` or an omitted value means the 5-result default, `1..25` are accepted, and
  a negative or larger value is refused with an error, not silently clamped.
  Previously `0` silently meant 5 while the schema declared `minimum: 1`, so a
  schema-validating client could reject a value the server treats as the default.
- `search_tools`: the `limit` schema now declares `minimum: 0`, matching the
  handler (`0` or omitted = 5, `1..25` accepted) and its `0..25` error text. The
  earlier `minimum: 1` had let a schema-validating client reject the documented
  default.
- tool-out: the marker base now keeps the scheme of `MCPRIG_PUBLIC_URL` and an
  explicitly named port, so an `https` public address yields
  `https://host[:port]/tool-out/…`; when the public address names no port, the
  set's own port is not appended — the address is the proxy origin, and that
  proxy must route `/tool-out` to the set. An unspecified public host
  (`0.0.0.0`, `::`, `::0`) is discarded and the base falls back to a concrete
  bind address.
- tool-out: the marker's authority keeps only the host name of the request
  `Host`; when the listener port is known, the marker carries that port, so
  `Host: 127.0.0.1:6633` for a set listening on 9611 yields
  `http://127.0.0.1:9611/tool-out/…` instead of a port the client or a proxy
  made up.
- Panel: `POST` and `PUT /api/sets/<id>/skills` now refuse an unknown field
  (`400`, `json: unknown field …`) instead of dropping it silently — a typo such
  as `files` for `resources` no longer creates an empty skill.
- Panel: `autostart` on set creation runs on a context detached from the
  request, so a client disconnect no longer cancels or kills the fresh set. The
  answer follows the actual start: `201` on success, and on failure a non-201
  status naming the reason while still carrying the set's one-time token, so the
  operator does not lose the key.
- `read_resource` without `server` now also reads a skill of a nested set
  (`skill://mcprig/<server>/<name>/SKILL.md` and its files) from that set's
  owner, not only the proxy's own snapshot; the three failure cases — both
  fields empty, `uri` alone for a non-skill resource, `server` alone — get
  separate messages, each naming what to pass.
- Set: `Manager.Close` no longer returns before a late-connect orphan session
  has finished closing, so a shutdown or test cannot end while that session
  still owns a child process.

## [0.9.2] - 2026-12-08

### Added

- Nested sets: a server of a set may itself be an mcprig set, reached over
  HTTP or spawned as a stdio command. The outer set recognises it at initialize
  (`InitializeResult` names `mcprig` and the catalog carries `list_servers` and
  `invoke_command`), reports it as `kind: "set"` with a best-effort `chain`, and
  addresses its servers by path in `server` — `<set>/<child>`, up to four
  segments. `list_servers` and `list_commands` take `depth` 1–2 and inline the
  descendants; `search_tools` descends into the nested catalogs on its own up to
  two levels, so child tools are found without a manual "dig deeper". A path
  call passes two permission layers — the outer server's block matches
  `<child>/<tool>` while global rules and the caller's profile see the full
  path — and a lazy quarantine keyed `root/child/tool` catches a changed nested
  descriptor. Issue #44.

### Fixed

- Search: `search_tools` refuses a `limit` above 25 with an error instead of
  silently cutting the answer to 25, indexes a server's description, hint and
  tags (a server literally named `set/child` is found by its own words, the way
  nested children already were), and offers only calls the same path rules and
  exact-name priority let through — a denied tool never comes back as an
  uninvokable ready call. Found by independent acceptance.
- Docs: the container command's `--init` is called out as required (without it
  `docker kill -9` orphans the set's stdio children), and a root `mcprig stdio`
  started by hand without `MCPRIG_DATA_DIR` is now documented as keeping no
  descriptor quarantine. Found by independent acceptance. `invoke_many` now
  states why a permissions refusal keeps the whole result object while
  `invoke_command` shows only its text.
- Container: a stdio downstream (`npx`, `uvx`, any local process) died at once
  when mcprig itself was PID 1 — `docker run` without `--init`, Kubernetes and
  similar — with `connection closed: calling "initialize": EOF`. The
  child-guard treated `ppid == 1` as "the parent is gone" and killed its group,
  although in a container the live parent *is* PID 1. The guard now gets the
  parent pid in its argv (`child-guard --ppid N --`) and compares against it;
  `deploy/docker-compose.yml` also starts both services with `init: true`.
- Panel: the server form shows `env` only for stdio and explains both fields —
  `headers` is HTTP auth (`Authorization: Bearer ${VAR}`), and a static token
  does not turn OAuth off; the flow starts on a 401; `env` is the stdio process
  environment (`${VAR}`). `{file:/abs/path}` is accepted only from
  `servers.json` on disk, not from the form.
- Container: a stale `manager.pid` whose number belongs to a live process —
  PID 1 (or the init process) after a container restart — no longer keeps the
  panel from starting. The lock is an exclusive `flock` on the file, so a reused
  number cannot block a start; the file stays in place after exit and a second
  panel is still refused.
- Panel: a clean stop empties `manager.pid` instead of leaving the panel's dead
  pid in place. After `SIGKILL` the pid can still be stale; `install.md` now says
  the pid is current only while the panel holds the lock, and that the `flock`,
  not the pid, decides who owns the data directory. Found by independent review.
- Container: a set started from a read-only or ephemeral `/config` keeps its
  call history (`stats/`), `runtime.status` and the servers' stderr tails
  (`serverlogs/`) under `MCPRIG_DATA_DIR` when it is set, instead of losing them
  beside `servers.json`.
- Nested sets: a child whose catalog failed now appears in `search_tools`
  `unavailable` with its path and the reason even when other children answered;
  previously the error was dropped once any child returned tools.
- Nested sets: a nested path shadowed by an exact server name of the same
  string (`infra/lemonade`) is no longer indexed, so `search_tools` cannot
  return a ready call that `invoke_command` routes to the exact server instead.
- Nested sets: a path with an empty segment (`a/b/`, `a//b`) is refused with a
  clear error; the `server` field of `search_tools`, `describe_commands`,
  `invoke_command` and `invoke_many` now names the `<set>/<server>` path form.
- Nested sets: a nested session whose transport died is dropped after the first
  failed call, so the next path call reconnects instead of failing with
  `connection closed` forever; read-only navigation (`list_servers`,
  `list_commands`, `describe_commands`, search indexing) recovers within one
  call. A killed set is now reported `healthy:false` with an error after the
  health TTL instead of staying `healthy:true`.

## [0.9.1] - 2026-12-03

### Added

- Demo: `design/ui/demo.gif` — a recording of the panel from sign-in to a call
  in the live tail; it replaces the static screenshot in both READMEs and on
  the landing page.
- Images: both runtime layers move to the supported distro branch — slim to
  `alpine:3.24`, full to `node:24-alpine` — and start with `apk upgrade`, so a
  fresh build already carries the branch's fixes: the slim image reports no
  HIGH/CRITICAL, the full image keeps only the 19 HIGH in the npm-bundled
  `tar`. `scripts/image-scan.sh` (Trivy 0.69.3) gates both images in `ci`, in
  `release` before `docker login` and in Gitea `images`; the weekly
  `image-scan` workflow rebuilds from `master` and runs the same gate.
  `.trivyignore` carries only those `tar` CVEs, each with a review date; the
  release attaches a CycloneDX SBOM per image.
- Gate: `scripts/gate.sh` runs the local gate in one command — gofmt, build,
  vet, the race suite and `scripts/docs-check.sh`; `--full` adds the bwrap
  sandbox stand and the panel acceptance on a temporary stand.

### Changed

- Demo: the embedded panel demo no longer carries host paths or private
  infrastructure — `/home/demo` instead of a developer's home, addresses from
  `192.0.2.0/24` and `*.example.com`, and a generic `demo-client`.
- Repository map: the generator is vendored as `scripts/codemap.mjs` (MIT, see
  `scripts/codemap.LICENSE`), so `node scripts/codemap.mjs update` runs without
  an external checkout; `AGENTS.md` points at it.

### Docs

- Development facts: the panel acceptance has 39 steps, 12 need `ACC_DAP` and
  27 run in CI; the race suite uses ports 9200–9299; checks and release run on
  GitHub, Gitea runs only `images`; GitHub `master` requires passing checks,
  `acceptance` among them, while `dependency-review` is not required; GitHub
  releases are immutable, and a re-run of `release` leaves their assets
  untouched. `upgrading.md` gains 0.9.0 and 0.9.1 notes.

### Fixed

- MCP server, release blocker: `invoke_command` and `invoke_many` with
  `"parameters": null` no longer panic the set (`assignment to entry in nil
  map` in the missing-argument preflight); the call is refused with the missing
  fields and the finished call, and the session stays alive.
- Resources and prompts: a downstream error no longer repeats the server name
  (`fx: fx: ресурс …`); `withSession` already prefixes it.
- Panel: `GET /api/sets/<id>/skills` no longer exposes the absolute data-dir
  path in `errors[]`; the path is cut at the set directory as in the server log
  tail.
- `list_commands`: `detail: "signatures"` now returns `name(required, args)`
  strings as documented instead of entries with a parenthesised description;
  `parameters: ""` is accepted as `{}` in `invoke_command` and `invoke_many`;
  the two `list_commands` error texts in `meta-tools.md` match the code.
- Tests: `TestSandboxIsolatesStdioServer` proves isolation with a canary file
  under the real `$HOME` instead of `os.Stat($HOME)`, so a build tree under
  `$HOME/tmp` (`GOTMPDIR`) no longer fails the test falsely.
- Sets API (audit A10): `DELETE /api/sets/<id>` now removes the registry row
  under the set's lock before stopping the process, and
  `POST /api/sets/<id>/start` re-reads the registry under the same lock, as does
  the restart path. A start or restart racing a delete either runs and is stopped
  by it or answers `404`; a deleted set leaves no orphan process or occupied
  port.
- Log rotation (audit A11): a failed rotation keeps the old descriptor and loses
  no output, the size counter is reset on failure so the next attempt comes only
  after another 5 MiB instead of on every write, and a rename `ENOENT` is treated
  as an already-moved file and retried; the set status shows the real cause.
- Calls API (audit A12): `GET /api/calls` returns the same full rows for a
  stopped set as the proven live snapshot — client labels and error texts
  included; the manager-side redaction of an open set is gone, and redaction
  stays only in the set's own `/stats` for unproven callers.
- Servers API (audit A8): `POST /api/servers` and `PUT /api/servers/<name>`
  reject the unsupported `set`/`sets` keys with `400` instead of silently
  dropping the composition; the message names the flow — create or update the
  server, then `PUT /api/sets/<id>` with `{"servers":[…]}`; other unknown
  fields are still ignored.
- Sets API (audit A9): `POST /api/sets` and `PUT /api/sets/<id>` reject
  `requestTimeout` and `healthMonitor` with `400`: they are manager constants
  written into `servers.json`, not set fields (see `docs/en/architecture.md`);
  the values are no longer ignored.
- Sets API (audit A13): a `search` block holding only `vector_cache` is stored
  and preserved by a partial update; previously the whole block was dropped and
  the on-disk vector cache silently never reached the set's `servers.json`.
- Reload (audit A14): a set that stopped between the running check and the
  reload, or a manager that is closing, answers
  `200 {"reloaded":false,"reason":"…"}`; `500` stays for a genuine write
  failure.
- Stats (security, audit A5): the full `/stats` snapshot no longer trusts the
  `X-MCPRig-Caller: panel` claim alone. A request must also carry
  `X-MCPRig-Service-Token` with the set's service token, compared in constant
  time; no configured token, a missing header or a wrong one gets the redacted
  snapshot, and the caller's tool calls are recorded as usual. The panel's
  registry generates the token per set and writes it into the set's
  `servers.json` as `transport.serviceToken` (`0600`); key holders never
  receive it. After
  upgrading the panel, restart running sets — an old running set keeps the old
  trust check until restarted.
- Panel: known backend error strings are translated in the English interface;
  unknown messages and arbitrary runtime errors pass through unchanged.
- Panel: the server-delete confirm names the running sets that stop because of
  the deletion.
- Panel: revoking the key shown in the "shown once" banner clears it; revoking
  another key leaves the banner in place.
- Export: a set's JSON now carries each server's `permissions` and `expose`,
  so a backup restores the policy instead of silently dropping deny rules and
  the disabled surfaces on reimport.
- Secrets: the panel masks a set's secrets in `/api/sets/<id>/logs`,
  `/api/sets/<id>/servers/<name>/logs`, in `probe` and `browse` errors and in
  browse results (tool content, top-level `structuredContent`, resources and
  prompts). Only values of `env` and `headers` are expanded and masked, exactly
  as the set process does; `${VAR}` in `url`, `command` and `cwd` stays literal.
- Probe and browse: a server is prepared with the set's rules before it is
  connected — `${VAR}` resolved in `env`/`header` values only, reserved
  prefixes rejected, sandbox defaults filled, and OAuth tokens read from the
  set's `sets/<id>/oauth.json` (a set whose token is still valid wins over an
  expired one). Probe and browse now connect a server the way
  the set does; an OAuth server authorized in the panel no longer answers 401 in
  **Check**/browse. The probe child environment carries only `env`/`header`
  references — never values from `url`, `command` or `cwd`.
- Images: the slim image carries the `io.modelcontextprotocol.server.name`
  label too, so the unqualified `X.Y.Z` tag that `server.json` names passes the
  registry ownership check.
- Release: GHCR also publishes the unqualified `X.Y.Z` image tag that
  `server.json` names, so the MCP Registry resolves
  `ghcr.io/akrhin/mcprig:X.Y.Z`.
- OAuth: a saved token whose refresh request runs into a token endpoint that
  accepts the connection and never answers no longer hangs the refresh forever.
  The refresh client carries a 30-second timeout (the SDK's `oauth2.HTTPClient`
  context pattern; `oauth2.Config` has no client field), so a dead endpoint
  ends with an error and the usual authorization flow.
- Sets: a failed log write no longer kills the set process. `io.Copy` used to
  stop on the returned error and close the child's pipe, so the child got
  EPIPE/SIGPIPE and the set entered the restart loop to `maxRestarts`. The line
  now stays in the ring, `Write` reports success, and the status and panel
  journal show the failure once per error.
- Sets: a start no longer reports a foreign listener as a running set. After
  the port answers, the listener is matched to the set process by socket inode
  on Linux; elsewhere a bounded 300 ms wait plus the process-exit check stands
  in. The local `portFree` check and the confirmation cover the window between
  them.
- Panel browse: the tool quarantine now fails closed. A tool missing from the
  cached catalog is refetched once and refused if still absent; an unreadable
  approvals file, or a sets directory that is not readable, refuses the call
  and logs the reason. A missing file still means "no approvals yet".

## [0.9.0] - 2026-12-02

### Added

- Docker Hub mirror: the release workflow pushes the same tags to
  `akrhin/mcprig`, where `docker pull` finds the image that GitHub Container
  Registry does not surface.
- `site/`: a landing page, deployed to GitHub Pages by
  `.github/workflows/pages.yml` from `site/` plus the images already in
  `design/` and `docs/diagrams/` (copied into the artifact, not duplicated in
  the repository).
- `server.json` for the official MCP Registry, and the
  `io.modelcontextprotocol.server.name` label on both images: the registry reads
  the label to prove ownership of the OCI package. Publishing is manual and
  happens after a release that carries the label; the steps are in
  [docs/en/install.md#mcp-registry](docs/en/install.md#mcp-registry).
- Skills inventory and approved copies: `GET /api/sets/<id>/skills` now
  returns `counts` (`embedded`, `dir`, `downstream`) and, per row, `origin` and
  `editable` for own skills or `origin` and `pending` for quarantine records, so
  the **Skills** tab shows embedded and data-dir skills together with three
  counters and origin badges. An approved downstream manifest is materialized
  under `<dataDir>/sets/<id>/skills-downstream/<server>/<name>/`; a changed
  manifest serves the last approved copy until a person approves the new one, an
  unavailable upstream is served from that copy, and a broken `skills.lock.json`
  serves no copy (fail-closed).
- Skills editor: the panel's **Skills** tab creates, edits and deletes the set's
  data-dir skills through `POST /api/sets/<id>/skills` and
  `GET|PUT|DELETE /api/sets/<id>/skills/<name>`, with name, description,
  `SKILL.md` body and base64 resources. Embedded and `skills-downstream/` skills
  stay untouched, a running set reloads without a restart, and a save replaces
  the whole resource set — not a cross-file transaction: files are written one
  by one with `SKILL.md` last, so a failed save can leave resources mixed.

### Changed

- Health probe, prompt catalog and `warm` now build their set client through
  one `downstream.HTTPTransport`: bearer token, request timeout and
  `DisableStandaloneSSE` stay as before, while redirects are now followed only
  within the same host (the token would otherwise travel to another host).
  An empty token no longer sends an empty `Authorization: Bearer ` header.
- README: a comparison table with Docker MCP Gateway, MetaMCP, 1mcp and
  sparfenyuk/mcp-proxy, built from the same sources as
  [docs/en/alternatives.md](docs/en/alternatives.md).
- GitHub lists the project as Go: `tools/agentbench` and `tools/holdout` are
  marked `linguist-detectable=false` in `.gitattributes`, because their Python
  outweighed the Go binary in the language breakdown.

### Docs

- MCP skills client setup: opencode needs `experimental.mcp_skills: true` and a
  non-pooled entry (`pool: false`), or location-bound registration does not
  happen. See
  [docs/en/skills.md#client-configuration](docs/en/skills.md#client-configuration).
- Async MCP tasks: a research note on SEP-2663 and the options for
  long-running calls ([docs/history/tasks-async-research.md](docs/history/tasks-async-research.md)).

### Fixed

- Tests: the race suite now allocates set ports from its own 9200–9299 range
  (`MCPRIG_TEST_PORT_BASE`, default 9200), so it no longer races live sets on
  the published 9100–9199 range.
- Legacy stdio downstream sessions (protocol 2025-11-25) keep themselves alive
  with a 30 s ping and are closed after two missed replies; HTTP sessions on
  2026-07-28, where ping was removed, never start it.
- Downstream shutdown is graceful again: a live session waits `closeGrace` for
  the child to leave on stdin EOF, while a connection that timed out during the
  handshake is still closed immediately. `Manager.Close` closes sessions in
  parallel, so a set with several lingering servers no longer pays the grace
  period once per server.
- Search: an embeddings response whose `index` values are duplicated or fall
  outside `0..n-1` is rejected instead of silently shifting vectors and texts.
- CI: the `lint` and `secrets` jobs pass again. The fixture skill loader reads
  through an `fs.FS` instead of environment-derived file paths (gosec G703,
  G122); the MCP `logging` capability stays advertised on purpose until the
  SEP-2577 deprecation window ends, recorded per line instead of silently
  ignored (staticcheck SA1019); the fake rerank key used by the search tests is
  allowlisted in `.gitleaks.toml` (gitleaks `generic-api-key`).
- Server capabilities are honest: `logging` is no longer advertised in the
  `initialize` and `server/discover` payload (no logging handler is registered,
  so `logging/setLevel` was already unavailable), and `tools` is advertised
  without `listChanged` because the tool set is static.
- Downstream and panel MCP clients no longer claim client roots capability:
  with nil `ClientOptions.Capabilities` the SDK advertises `roots.listChanged:true`,
  which the proxy never serves. All five client call sites now go through
  `downstream.ClientOptions`, which always sets an empty `Capabilities` and keeps
  the tool-list-changed handler when one is wired.
- A missing skills directory means no data-dir skills (`dir: 0`), not a panel
  read error above an empty table.
- Secret scan refuses only an explicit secret (`Authorization`, or a name
  containing `TOKEN`, `KEY`, `SECRET` or `PASSWORD`) in text and any configured
  value in a binary blob; other configured values are masked out of text and
  descriptions instead of costing the server its skills.
- Tool-out: under the panel only the panel sweeps the directory, the
  operator's `MCPRIG_TOOLOUT_MAX` reaches the set, a missing file no longer
  logs a warning, and orphan `.owner` sidecars are swept.
- OAuth: the callback compares `state` in constant time
  (`subtle.ConstantTimeCompare`).

## [0.8.0] - 2026-12-02

### Added

- Skills quarantine: a downstream skill whose manifest changes after it was
  approved is refused until a person approves the new one. Approvals live in
  `<dataDir>/sets/<id>/skills.lock.json`, keyed `server/skill`; the hash is
  sha256 over the canonical manifest (`uri`, frontmatter `name` and
  `description`, every resource's `uri`, `digest` and `size`, with resources
  sorted by URI, so a reorder does not trip it). The first sighting is approved
  automatically (`approvedBy: "auto"`). A changed skill leaves `skills/list`
  with the reason in `_meta.skills.skipped` and is refused by `skills/get` and
  `resources/read` until approved from the panel's **Skills** tab or with
  `mcprig approve --skill [--set <id>] server/skill` (`--skill --all` for every
  changed one); a return to the approved hash clears the mark itself. A
  `skills.lock.json` that does not parse or cannot be written fails closed —
  every downstream skill is refused with `Карантин неизвестен` and the file is
  left as it is — while a missing one is a normal start. Own skills are not
  quarantined. See
  [docs/en/skills.md#quarantine-and-approval](docs/en/skills.md#quarantine-and-approval).
- Built-in skills: the binary serves its own skill directories
  (`skilldata/<name>/SKILL.md`, embedded at build time) through the MCP
  `io.modelcontextprotocol/skills` extension — `skills/list`, `skills/get` and
  byte-exact `resources/read`, with the manifest validated against the files
  (`sha256`, size, name, description, limits) and a broken skill logged and
  skipped. Clients with the extension enabled, such as opencode with
  `experimental.mcp_skills: true`, see `mcprig:mcprig-usage`. See
  [docs/en/skills.md](docs/en/skills.md).
- Data-directory skills: a set reads skills from `<dataDir>/sets/<id>/skills`
  (the `skills` block: `enabled` and `dir`), next to the embedded tree. A
  data-dir skill of the same name replaces the embedded one, a broken one is
  logged as `skill not served: <reason>` and left out. The set reads the
  directory at start and re-reads it on SIGHUP, so an edit applies without a
  restart. The panel gains a read-only **Skills** tab — the list with status and
  size plus the **serve data-dir skills** toggle, no editor or upload. Binary
  resources that are not valid UTF-8 are sent as base64 `blob`, with the MIME
  type taken from the file extension. See
  [docs/en/skills.md](docs/en/skills.md#data-directory).
- Skills aggregation: a server with `expose: ["skills"]` contributes the skills
  it declares through the `io.modelcontextprotocol/skills` extension. They
  appear in the set's `skills/list` under
  `skill://mcprig/<server>/<name>/SKILL.md` (own skills keep their two-segment
  URIs), and `resources/read` passes each file through byte-for-byte after
  checking `sha256` and size against the downstream manifest. A mismatch, a
  resource outside the skill directory, or a configured secret in the
  description or bytes refuses the skill — bytes are never masked or
  truncated. Admission is the per-server `expose` list plus permissions
  (`skill:<name>`) and rate limits; a skill carries 1..512 files and at most
  16 MiB. Refusals go to `_meta.skills` (`errors`, `skipped`, `undeclared`) and
  the set log, never into the `skills` array. The panel form gains the
  **expose skills** checkbox. A changed downstream manifest is quarantined until
  a person approves it (see the skills quarantine entry above). Expose only
  servers the operator trusts to send instructions at all.
  See [docs/en/skills.md#downstream-servers](docs/en/skills.md#downstream-servers).
- `scripts/docs-check.sh` now re-derives from the code the facts the docs
  repeat: the meta-tool count (including `docs/diagrams/*.json`), every
  `config.Config` key, and the release version pinned in README, install and
  `SECURITY.md`. A new meta-tool or config field without a section in
  `docs/en` and an entry in the glossary fails the gate
  (`go test ./internal/mcpserver -run TestDocs`); the docs CI job fetches tags
  and provisions Go, so the version pins are checked there too.
- `scripts/release-docs-check.sh` is the pre-tag checklist: version pins,
  the two builds described in `install.md`, archive names against the
  `.goreleaser.yaml` template, and the supported version in `SECURITY.md`.

### Changed

- MCP Go SDK `github.com/modelcontextprotocol/go-sdk` v1.8.0 → v1.9.0. No
  product code changed: the public `mcp` API is strictly additive in this
  release (nothing exported was removed or had its signature changed, checked
  against the module sources), and the negotiated protocol revision stays
  `2026-07-28`. Behaviour the SDK now enforces on its own: `CallToolResult`
  numbers decode as `json.Number` instead of `float64` (revertible with
  `MCPGODEBUG=structuredcontentfloat64=1`, as is the new refusal of
  cross-origin HTTP redirects, `followallredirects=1`; both flags are removed in
  v1.11.0), the stdio frame cap holds across read boundaries, and a cancelled
  `2026-07-28` request gets no response. Those last two are permanent hardening
  with no debug flag, and the older `blockingcancelnotify` flag guards a
  different behaviour and goes away in v1.10.0.

### Fixed

- `GET /api/sets` returned `servers:null` and `keys:null` for a set whose last
  server had been deleted and for an open set with no keys; the token-free view
  now emits empty arrays, as the contract's `SetEntry` promises.
- `GET /api/sets/:id/logs` returned `{"logs":null}` for a set that had not
  written a log file yet; the handler now answers with an empty array, as the
  contract's `{logs[]}` promises.
- acceptance: W3 and W4 connect a client to the set before reading the tools table — the catalog is warmed on first contact, so a panel-only run saw an empty table; the step issues a key, sends one `tools/list` to the set endpoint and waits for a non-empty `/api/sets/<id>/tools`, failing if it stays empty.
- acceptance: Y4 stops the set before saving search settings — the step expects the stopped-set message, but after X1 two keys exist and X3 revokes only one, so a full run with `ACC_DAP` left the set running (CI without it never starts the set); the step now stops a running set and fails if it does not stop.

## [0.7.0]

Version 0.7.0 ships as two builds from the same version number: `baseline` keeps
the product code of 0.6.7 unchanged, `improved` adds everything
below. What each build contains and how to choose:
[docs/en/release-0.7.0.md](docs/en/release-0.7.0.md).

### Added

- `search_tools`: a tenth meta-tool that finds a tool by a task in words. BM25F
  scores tool names, descriptions, server names and aliases over the set's
  catalog and the answer is a ready `invoke_command` call with a placeholder for
  every required argument; `server` narrows the search, `limit` is 5 by default
  and at most 25, and `no_match` is explicit.
- Optional dense+rerank layer on top of the lexical ranking, configured by the
  `search` block: embeddings produce dense candidates, a deciding model picks
  one, both lists are fused by reciprocal rank fusion, and any network failure
  falls back to the order already computed with `dense`/`rerank` saying
  `unavailable` and why. `vector_cache` keeps catalog vectors on disk.
- Panel **Search** tab: dense, rerank, prewarm and `idle_timeout` for a set,
  saved through `PUT /api/sets/{id}` and applied without a restart. A returned
  `rerank_key` mask of `***` keeps the stored secret.
- Warm-up on the first client contact: the set dials the rest of its servers then,
  so the first `list_commands` does not wait for every child process. A status
  file next to `servers.json` reports the state to the panel.
- `idle_timeout` (default `10m`, `"0"` disables): a downstream with no call for
  that long is closed. Stateful upstreams lose the session they held; give them a
  larger timeout when that matters.
- `prewarm` config key to turn the first-contact warm-up off.
- Server `aliases` and `hint`: words an agent uses for a server, read by
  `search_tools`, and one line of guidance shown by `list_servers`.
- `list_commands` detail levels: `names`, `brief`, `signatures`, `full`, plus the
  `MCPRIG_LIST_DETAIL_MAX` ceiling; `namesOnly` is deprecated in favour of
  `detail: "names"`.
- Argument preflight for `invoke_command`: a call that leaves out a required
  argument is refused before the upstream is dialed, with the missing fields and
  a finished call carrying `<field>` placeholders.
- Query journal: every `search_tools` call is appended to
  `stats/queries-YYYY-MM-DD.jsonl` with the query text, the narrowing and the
  picks, never the caller's arguments.

### Changed

- A meta-tool refusal for a server that is not in the set names it
  (`неизвестный сервер "<name>"`) instead of reporting a generic failure, and a
  multi-server answer carries each failed server's own error.

## [0.6.7]

### Fixed

- The **Tools** column of a set's servers and of the all-servers page takes the
  count from the catalog of a running set (`GET /api/sets/<id>/tools`) instead
  of waiting for **Check** on every row; a probe still replaces it with a live
  count, and a stopped set keeps `—`.

## [0.6.6]

### Fixed

- Reload applies profiles and keys as one generation: the listener receives the
  new token list only when the reload needs no restart, so a key that arrived
  together with a transport change is refused until the set restarts instead of
  being accepted without its profile (D10).
- Upstream error text is masked like the payload: a server repeating its own
  secret inside an error no longer leaks it into the tool answer, the counters
  or `raw-*.jsonl`, meta-tools included (D12).
- Secrets are masked by value rather than by field name: every `env` or header
  value of 8 bytes or more becomes `***` — `GITHUB_PAT` and `CF_ACCESS`
  included — so a tool catalog may show `***` where a harmless path used to be
  (D4).
- A panic inside the health probe no longer hangs every later request to that
  set: the single-flight is released, the probe is retried and one `Warn` is
  logged (D2).
- Deleting a set forgets its webhook transitions, so a new set created under the
  same id warns again (D3).
- Failed logins: expired windows are dropped on every recorded failure and the
  map is capped at 1024 entries, instead of being cleaned only when it had
  already overflowed (D5).
- The tool-catalog throttle map sweeps marks older than its 5 s window instead
  of growing for the lifetime of the process (D1).
- The statistics cache evicts the oldest quarter of its files by `mtime` instead
  of dropping the whole map at 4096 entries (D7).
- CI: the `acceptance` job runs the 26-step panel acceptance on a freshly built
  binary; `ACC_DAP` became optional and its 11 stdio steps are skipped with a
  line in the output (D6).
- `GET /stats` of a set no longer hands the full snapshot to whoever holds the
  set's key: a key now gets counters and latencies with client labels replaced
  by `(аноним)` and upstream error texts emptied. The full snapshot goes to the
  panel's own poll only (`X-MCPRig-Caller: panel`), so `/api/calls` keeps
  showing labels and errors as before.
- Release pipeline: the tag name was expanded into the text of `run:` blocks in
  jobs that hold a write token and the registry password, so a tag containing
  shell metacharacters became code. The tag now arrives through `env:` and is
  read as `"$TAG"`; the release checkout keeps no credentials in `.git/config`
  (`persist-credentials: false`). The Gitea image workflow takes `gitea.ref_name`
  the same way. Who may push `v*` tags is a hosting-side protection rule that
  this repository cannot confirm.
- Server log: the **Log** dialog of a server showed only the access lines of the
  set and was empty in practice. The child's stderr now goes to
  `sets/<id>/serverlogs/<name>.log`, capped at 256 KiB, kept after a stop so the
  trace stays readable and cleared on the next start; an automatic restart
  appends under a new marker instead of wiping the reason the server died. The
  dialog appends that tail to the set lines.
- Server log: each run of the process opens with a `— запуск <date time> —`
  marker, so a restart after a crash is told apart from the first start; a tail
  that exists but cannot be read now comes with `error` in the answer and the
  dialog prints it instead of showing "empty" as if the server were silent.
- Sets: `POST /api/sets` refused to say anything when the name was outside the
  id pattern — it renamed the set silently. The id is now taken as typed and a
  bad one is `400` with the rule in the message; the panel reduces the name to
  that form in the form and shows the rule instead of sending something else.
- Panel: one refusal of the first `/api/state` stopped every timer for good —
  the panel then sat frozen until a reload; the failure is reported and the
  timers start anyway.
- Panel: a click that landed while the periodic sync held the panel showed
  nothing; it now says an operation is in progress.
- Panel: the statistics page loaded its data only on the second tick when opened
  by address; it now asks as soon as the sets are known.
- Server log: the mode of an existing tail file is brought back to `0600` when it
  is opened, and a read failure answers with the file name inside the set rather
  than the absolute data path.
- Test: `scripts/acceptance/panel.cjs` — the 37-step panel walk — now lives in
  the repository instead of a scratch directory, and `web/ids_test.go` fails
  when `app.js` asks for an id `index.html` does not have.
- Panel: the copy button of the endpoint moved the address out of the DOM for the
  second it showed "copied" — switching the language in that window threw
  `Cannot set properties of null`; the feedback now goes to the button label.
- Panel: deleting the open set returns to the list of sets; before, the next set
  in the rail was opened, which read as "wrong set".
- Panel: on a narrow screen the copy feedback shrank the address button from 74 to
  45 px; it now shows a mark there and keeps its width.
- Panel: statistics opened by address stayed blank for up to 15 s — the load ran
  before `/api/state` knew the sets and returned early; it now starts as soon as
  the set is known.
- Panel: the statistics filters (server, tool, client) survive a reload.
- Panel: building a prompt with an empty task showed nothing and left the button
  enabled; the "set has no servers" hint sat inside the field that is hidden in
  exactly that case and was unreachable. Both are shown now.
- Panel: revoking the active key stops the set and takes a few seconds; the keys
  tab now says so while it waits instead of going quiet.
- Panel: buttons and the key-note field were 27–31 px tall; the tap target
  minimum is 32 px, and the Calls checkbox is pressed through its label.
- Panel: choosing a set in the rail opens that set from any page — from the host
  overview, statistics, all servers; before, the click only changed the window
  title, and on a fresh install the tabs of a set could not be reached at all.
- Panel: the state badge of a set (sets list, host overview, servers table) took
  its colour from a class that does not exist and showed as a black dot —
  `paintBadge` now accepts both spellings the callers use.
- Panel: a direct link to `#/set/<id>/<tab>` and a reload on it left the page
  half-filled (health, calls and the tool catalogue arrived only with the 5 s
  tick, the key profiles never); the first state now loads the set the address
  names.
- Panel: the saved key label was silently dropped while the overview tick held
  the busy flag, and a refused refresh after a revoke said nothing.
- Panel: the reason of a failed call and of a stopped set was cut to 80/60
  characters in the markup itself, so pressing it on a touch screen could not
  reveal the rest; the DOM carries the whole text and only the line clamps it.
- Panel: deleting the open set jumped to the neighbour in the address bar before
  returning to the list, leaving a foreign set in the history.
- CLI: `mcprig logs` printed the child's stderr as is, so escape sequences from a
  server could rewrite the operator's terminal; control characters are stripped.
- Server log: a failed write, truncate or cleanup of the tail is now reported in
  the set log instead of leaving "log is empty" for weeks, and one oversized
  write can no longer push the file over its cap.
- Auth: `X-Forwarded-*` was trusted from any loopback peer once
  `MCPRIG_PROXY_SECRET` was set, which let that peer skip the login limit by
  naming a fresh client address; the request must now carry
  `x-mcp-proxy-secret` as well.
- Panel: a deleted set left its rings, locks and nonces in memory, so a new set
  with the same id appeared stopped, and a pending operation of a removed set
  was never finished.
- Panel: a count the panel does not know yet (`tools to approve`, servers with an
  error) printed `0`; it shows a dash instead of a wrong number.
- CLI: `mcprig logs --server` printed "log is empty" when the tail could not be
  read; the answer carries `error` and the command prints the reason.
- Panel: the **Logs** tab of a set reported "log is empty" when `mcprig.log` existed
  but could not be read; it now names the reason above the box.
- Panel: the **Log** dialog subtitle described the format wrongly (it said "set
  log only"); it now says the set lines come first and the process tail after them,
  and the same sentence is used by the tab.

## [0.6.5] - 2026-11-17

### Added

- Panel: an overview page at `#/` — sets running and stopped, servers by health,
  tools waiting for approval, calls and errors over 7 days, and the newest calls;
  the list of sets moved to `#/sets`.
- Panel: every tab of a set has its own address (`#/set/<id>/servers`, `…/keys`,
  `…/tools`, `…/calls`, `…/logs`); back and forward walk through tabs, an unknown
  tab opens the overview. Statistics became a page of its own (`#/stats/<period>`).

### Changed

- Panel: the set log is a **Logs** tab, keys and tool approvals are tabs of their
  own, and the details drawer is gone.
- CodeQL analyses the code only: the generated diagram pages under
  `docs/diagrams/` and the design mockups under `design/ui/` are excluded
  (`.github/codeql/codeql-config.yml`), which is where most of the 112 open
  alerts came from.

### Fixed

- A path segment taken from a request — a set name in the statistics directory, a
  history file — is checked against the registry's name rule before it is joined
  into a path (`internal/safepath`). A bad segment reads as "nothing to read"
  instead of reaching outside the data directory.
- A mount path of the sandbox is cleaned and rejected when it contains `..`,
  instead of relying on `filepath.Join` to collapse it later.
- A notification webhook is parsed before the request is built: only `http` and
  `https`, a non-empty host, no `user:pass@` in the address.
- Values that reach a log from a request or from configuration no longer carry
  control characters, so a name cannot forge an extra log line
  (`internal/safelog`).

## [0.6.4] - 2026-11-17

### Fixed

- `mcprig panel -h` / `--help` lists all twenty-seven environment variables the
  panel reads — grouped as paths, network, auth, TLS, proxy and OpenBao — and
  exits `0`; any other argument is a usage error with exit code 2. `XDG_STATE_HOME`,
  `BAO_ADDR`/`OPENBAO_ADDR`, `BAO_TOKEN`/`OPENBAO_TOKEN`, `BAO_MOUNT` and
  `BAO_PREFIX` were missing although the panel already read them, and the count
  in `docs/{en,ru}/cli.md` matches again (`cmd/mcprig/main.go`,
  `cmd/mcprig/main_test.go`).
- The panel's **Keys** dialog says `label`, as its API always did: issuing a key
  is one `POST /api/sets/<id>/keys` with `{"label":…,"profile":…}`, and editing a
  label sends `{"label":…}`; `note` survives only as the old name the daemon
  still accepts (`web/app.js`, `internal/manager/api.go`,
  `internal/registry/types.go`).
- A corrupt `registry.json` no longer disappears silently: it still moves to
  `registry.json.corrupt-<unix>`, but startup logs an ERROR naming the backup,
  the byte size and the number of set directories left on disk, and the same
  line is available through `Dropped()`. Before, the panel came up with an empty
  registry and the log said nothing (`internal/registry/store.go`,
  `internal/manager/api.go`).
- `PUT /api/servers/<name>` with a changed `env`/`envAllow` now names the set
  whose restart failed in `reloadErrors`, like the sibling branch that reloads
  keys, instead of leaving the failure in the log behind a 200.
- Changing or deleting an `env` value waits for the restart in the response
  (bounded by the existing 60 s `restartTimeout`) and puts a set that did not
  come back into `reloadErrors`; `restarted` now lists sets that actually
  restarted. A failed background restart used to leave a set serving with a
  revoked secret while the answer promised `restarted`.
- `PUT /api/sets/<id>` answers 200 with `failed[setID]` when the edit is already
  in the registry but the restart or reload could not apply it: a 500 made the
  panel treat a committed edit as lost.
- The panel shows both of those: a set named under the variables form with the
  reason from `reloadErrors`, and the same line under the set composition when
  `failed` or `reloadError` comes back with the edit. A secret rotation that did
  not restart the set used to look applied (`web/app.js`).
- `GET /api/sets/<id>/servers/<name>/authorize/status` checks the same
  conditions as the launch — the server exists, belongs to the set and is
  remote — and answers 400 otherwise. A server removed from the set used to
  report `200 idle`, and the panel dialog spun forever.
- The tool-out sweep counts files it could not delete, logs them and returns
  the aggregated error (`не удалось удалить N файлов`), while still cleaning the
  other directories. Retention that failed silently let `tool-out` grow
  unbounded (`internal/toolout/toolout.go`).
- `POST /api/sets/<id>/reload` on a stopped set answers
  `200 {"reloaded":false,"reason":…}` instead of 500 when the set has no active
  key: nothing runs, so there is nothing to refuse. `servers.json` is not
  written, and the reason names the missing key. A 500 is now only a real
  failure to build or write the config (`internal/manager/api.go`,
  `internal/manager/setconfig.go`).
- A stdio server now receives `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, the
  lowercase forms and `NODE_USE_ENV_PROXY` from the proxy's environment: behind
  a proxy it used to see "no network" and report a fake authentication failure.
  The rest of the environment stays whitelisted (`internal/downstream/env.go`).
- A truncated answer stays valid JSON: long string values are shortened and the
  fact is recorded inside the document (`_truncated`), the marker no longer
  promises a `/tool-out/<name>` URL for an open set, and a non-JSON answer says
  plainly that it was cut and where the full one lives
  (`internal/mcpserver/toolout.go`).
- Timeouts name the server and the command and wrap the cause, so
  `errors.Is(err, context.DeadlineExceeded)` answers; waiting for a slot is
  reported as a queue refusal with its limit and wait time instead of a call
  timeout that never happened (`internal/mcpserver/manager.go`,
  `internal/mcpserver/invokemany.go`).
- `list_commands` and `describe_commands` apply `permissions.deny`: a command
  the key may not call no longer appears in the catalog or its schemas, while
  `invoke_command` keeps answering with the policy refusal.
- `refresh:true` drops the catalog cache at most once per 5 s per caller and
  server — the caller is the key's fingerprint, or the client address on an open
  set, so one client no longer pays for another's refresh; a throttled refresh
  returns the cached catalog with a `refreshDeferred` marker instead of an error.
- A fan-out budget exists only when the set carries a `requestTimeout`: a call
  of `invoke_many` that brought no `timeoutMs` of its own is no longer cut short
  by a neighbour's limit, and the answer names the limit the call actually ran
  under instead of `0 ms` (`internal/mcpserver/invokemany.go`).
- Issuing a key writes both `label` and the old `note` field, so a daemon from
  an earlier release still shows the label after a downgrade
  (`internal/registry/store.go`).
- A corrupt `tools.lock.json` is a refusal, not an empty file: descriptors are
  no longer auto-approved behind the quarantine, the corruption is logged and
  `list_servers` shows `approval: "quarantine"` for the set.
- The port probe binds the wildcard address a set listens on, not
  `127.0.0.1`: a port taken on the host's own address no longer looks free
  (`internal/registry/store.go`).
- `invoke_many` answers `isError` when every call failed, like `invoke_command`,
  and a set can no longer list the same server twice.
- `list_servers` names each server's URL or command, the declared tool count
  against what the key actually sees, and whether approvals are enforced.

### Changed

- A tag no longer publishes unchecked code: `.github/workflows/release.yml`
  runs `go vet ./...` and `go test ./... -race -count=1 -p 1` before building the
  archives, because `ci.yml` does not trigger on tags and the Gitea workflow
  that used to gate releases is gone.
- `.gitea/workflows/images.yml` builds on a `v*` tag only: the manual dispatch
  used to publish `latest` from an arbitrary branch to the host registry.
- `.golangci.yml` stops excluding `gosec` `G301`/`G302`/`G306` globally; every
  write in the tree already uses `0600`/`0700`, and the exclusion hid the next
  permissive one.
- `invoke_command` and every call of `invoke_many` take their own `timeoutMs`
  (1000..600000 ms): the call is bounded by it instead of the set's
  `requestTimeout`, the answer names the limit actually used in
  `_meta.timeoutMs` (`timeout_ms` per batch entry, the batch's budget in its
  `_meta`), and an out-of-range value is refused before anything runs
  (`internal/mcpserver/manager.go`).

### Added

- `list_servers` carries a `hint` per server — one line on what it solves and
  where to start — from a built-in table of the servers this box knows
  (`internal/mcpserver/hints.go`); a set's own `hint` field overrides it, and an
  unknown server has no field at all (`internal/config/config.go`,
  `internal/registry/validate.go`).
- Appearance splits into two axes switched from one menu in the header: the
  theme (`default` or `win98`) and the colour scheme of that theme. The new
  `win98` theme is the Windows 98 look — a navy title bar with the pixel logo
  and the three window buttons (decoration; every action stays in the toolbar),
  square corners, two-tone bevels, MS Sans Serif, dotted focus inset 3 px,
  sunken fields and selects, folder tabs, segmented status bar, grey scrollbars
  — in `web/win98.css`, with four schemes (Classic, Slate, Wheat and High
  Contrast: black body and fields, white text and outlines, yellow accent) that
  differ in shades only, and 3 px bevels under `prefers-contrast: more`. Theme
  and scheme are stored in `mcprig.theme` and `mcprig.palette`, the Win98 scheme
  in `mcprig.palette.win98`; names written by earlier versions open as the
  `default` theme with the same colours, without a reload
  (`web/theme.js`, `web/index.html:20-29`, `web/app.js:3779-3855`).

## [0.6.3] - 2026-11-16

### Changed

- The image build in `ci.yml` runs on a pull request only, and only when the
  `Dockerfile`, `.dockerignore`, `go.mod`/`go.sum` or `docker/` changed: a push
  to `master` no longer rebuilds an image the tag will build anyway.

### Fixed

- `GET …/authorize/status` answers `404` for a set or server that does not
  exist, like the launch route, instead of `200 idle`.
- `mcprig --help` prints `Usage of mcprig:` — it used to say `Usage of serve:`
  even when no subcommand was given.

## [0.6.2] - 2026-11-16

### Changed

- Checks and releases run in one place: GitHub. `.github/workflows/ci.yml` runs
  on every push and pull request (`gofmt`, `go mod tidy -diff`, `go vet`,
  `go build`, cross-build for `darwin/arm64`, `darwin/amd64` and `linux/arm64`,
  tests with `-race`, `golangci-lint` from `.golangci.yml`, `govulncheck`,
  `gitleaks` over the whole history, `docs-check`, `node --check` and a
  `docker build` of both image targets), `codeql.yml` scans Go and the panel's
  JavaScript, `dependency-review.yml` fails a pull request that adds a
  dependency with a high-severity advisory, and Dependabot proposes updates
  weekly. Gitea keeps the code mirror and one workflow, `images`, which builds
  `slim`/`full` on a tag and pushes them to the host registry — GitHub cannot
  log in there (`403`). Its `ci.yml` and `release.yml` are gone, so tests and
  release archives are built once, on GitHub, and the release publishes them
  together with the GHCR images.
- The pipeline is hardened: actions are pinned to commit SHAs, permissions
  default to `contents: read`, checkout leaves no token behind
  (`persist-credentials: false`), pull requests receive no repository secrets,
  and the scanners install their own tools instead of pulling third-party
  actions.

### Docs

- `docs/en/dev/release.md` and `docs/ru/dev/release.md` describe the single
  builder, the list of checks and what keeps the pipeline itself safe;
  `docs/en|ru/dev/development.md` points at the same file instead of repeating
  the job list.

## [0.6.1] - 2026-11-16

### Fixed

- A request with `Origin: null` and no session cookie — a sandboxed frame, a
  `file://` page, a client that is not a browser — is served again: the check
  refused it before it could be told apart from a cookie-carrying one, which
  also broke `POST /api/login` from such a page. The refusal stays for the case
  it exists for: `Origin: null` with a session cookie.

### Docs

- [docs/en/upgrading.md](docs/en/upgrading.md) and its Russian mirror collect
  what answers differently after 0.6.0, with the fix for each symptom, and how
  to roll back; the README now carries all three diagrams under spoilers.

## [0.6.0] - 2026-11-16

### Added

- The panel has pages of its own instead of one long **Overview**: `#/sets`,
  `#/servers` and `#/vars` are pills in the content head, `#/stats` and
  `#/set/<id>` keep working as before, and every page has an address that
  survives a reload and can be sent to someone else.
- **All servers** is a page of the whole host registry: name with the reason of
  a failure, transport, a health badge in colour (`healthy` green, `failed` red,
  `not checked` neutral — the same badge the set table uses), the tools a check
  found, the sets the server belongs to, and per-row **check**, **log**,
  **edit** and **×** that deletes it from the registry after naming the sets it
  leaves. The details drawer no longer carries the registry: it keeps the log
  tail of the set, so a set's own composition and a host-wide list stop sharing
  one screen.
- **Variables** is a page: the names your servers reference as `${NAME}`, each
  with whether it is set and where it comes from (`openbao`, `file`, `env`), a
  form that writes a value — name, value, store `automatic`/`OpenBao`/`file` —
  and **×** that forgets it everywhere. The panel says plainly that it never
  reads a value back and that a name no server mentions stays out of the list.
- The panel composes a set in place: the servers table of the **Overview** tab
  gains a registry picker with **add to set** and a **×** that detaches a server.
  Both send `PUT /api/sets/<id>` with the whole `servers` list and redraw from
  `GET /api/state`; a refusal shows under the block, an empty set says it will
  serve no tools, and the hint states that a running set takes the change by
  reload, not by restart.
- **Import / Export** is a dialog of its own, opened from the head of a set and
  from the empty state: the whole registry or one set as JSON with **Download
  JSON** and **Copy**, and an import from a JSON file or a pasted `mcpServers`
  object behind a preview that names the servers to be added — sets found in the
  file are skipped with a note, because sets are made in the panel.
- The head of a set carries a red **Delete set** button: the confirmation names
  the endpoint and the directory that go away, and the panel returns to the
  empty state afterwards.
- **Prompt** in the head of the set opens a dialog over the endpoint below: the
  task is required, the introduction and the server subset are optional, and the
  built text comes back monospaced with **copy** and **download .md**; `notes`
  are shown above it, and a stopped set warns beforehand that schemas will be
  missing.
- The keys block of a set shows the `keyMark` of `GET /api/state` next to the
  prefix — the very label the statistics print for that key: its label when it
  has one, otherwise `key:<mark>`; hidden for an open set.
- `POST /api/sets/<id>/prompt` builds one text for an agent out of three
  parts: `{"task":"…","intro":"…","servers":["…"]}` and the answer
  `{"prompt":"…","notes":["…"]}`. The tool list comes from the live catalog of
  the set — names, descriptions and one-line input schemas — and a stopped set
  falls back to the `tools.lock.json` names with a note that schemas are
  missing. One schema is capped at 4000 characters, the whole prompt at 64 KiB,
  both cuts reported in `notes`; set tokens and variable values never reach the
  text.
- `GET /api/state` gives every set a `keyMark`: the label its primary key carries
  in the statistics — the key's label when it has one, otherwise the `key:<6 hex>`
  fingerprint — so a row in the statistics can be matched to the key in the
  panel. Empty for an open set; `keyPrefix` stays as it was.
- A set may be created and started with no servers. An empty `servers` list is
  now a legal state: `POST /api/sets` and `PUT /api/sets/<id>` accept it, in an
  update a missing `servers` key leaves the list untouched, and a set without
  servers starts and answers the meta-tools (`list_servers` is empty). Deleting
  the last server of a set no longer answers `400` — the set keeps its key and
  port with an empty list.
- A saved variable that no server of the install references is visible in the
  panel and in `GET /api/env` with `"used": false`: the **Variables** page lists
  every stored name, marks the ones nothing references as *not used by any
  server* and lets them be forgotten, instead of hiding a value that stays on
  disk. Unreferenced names come last; `used` is new in the answer.

### Docs

- Two new diagrams next to the architecture one: **the same servers, one
  endpoint** — what a client pays without a proxy and with one, plus what the
  endpoint costs — and **what one binary does**, a capability map
  (`docs/diagrams/`, spec `.json` and PNG per language).
- `docs/en/alternatives.md` (and the Russian mirror) compares mcprig with
  mcp-proxy, mcp-hub, mcpo, Docker MCP Gateway, MetaMCP, 1mcp, the Lasso gateway
  and supergateway, says where each fact came from, and lists where mcprig is
  weaker: one operator, no roles, a spoofable `X-MCPRig-Caller`, a sandbox that
  leaves CPU and egress alone.
- The README carries a fresh panel screenshot and the corrected count of meta
  tools: nine, of which five work with servers.

### Changed

- A panel started without a password (`MCPRIG_AUTH=off`) now says so at
  startup: `WARN панель без пароля (MCPRIG_AUTH=off): доступна всем, кто
  дотянется до порта; задайте MCPRIG_PASSWORD`. `mcprig doctor` prints the same
  as `предупреждение:` under services when no `MCPRIG_PASSWORD` or
  `MCPRIG_PASSWORD_HASH` is set — a warning, not a problem, so the exit code
  stays `0`.
- `list_servers` no longer answers with `pid`: the proxy's process id is of no
  use to a client. `version` stays.
- `GET /api/calls` answers for a stopped set as well: its tail and counters come
  from the raw journal on disk (`sets/<id>/stats/raw-*.jsonl`) over the same
  7-day window as `period=7d`, up to the 512 newest rows, and a missing
  directory answers empty instead of landing in `unreachable`. `schema`,
  `throttled` and `unreachable` stay properties of a running set; a set without
  a token is anonymized on read.
- Signing a key (`PATCH /api/sets/<id>/keys/<keyID>`) reaches the set by reload
  instead of a restart: the label travels to the statistics client names and the
  set's pid stays put.
- Stopping the panel closes every set in parallel under one shared budget (15 s
  for readiness and 5 s for termination in total) instead of one budget per set,
  so a dozen sets no longer hold the exit for a minute.
- A refused start or update now answers by the kind of refusal instead of its
  wording: a busy port, a set that did not come up and a set without an active
  key answer `409`, and anything unclassified answers `500` with a line in the
  log and a generic message in the body. A set with an unfilled `${VAR}` in its
  environment is refused at start with `409` and the name of the variable
  instead of starting without it.
- `mcprig doctor` reads an empty install as healthy: a missing config and a
  missing registry together mean the setup has not been made yet, so it prints
  one line, exits `0` and no longer reports "3 problems" on a fresh directory.
- `describe_commands` answers within the caller's profile: the same allow and
  deny rules that hide a tool from `list_commands` now hide it here as well.
- `invoke_command` takes the server's slot: a slow upstream no longer lets an
  authenticated client stack calls past the per-server concurrency limit.
- A registry validation error answers `400` with the reason instead of `500`
  with "see the log": `internal/registry` now returns a typed `ErrInvalid`
  carrying the text of the first broken field (`port 9200`, `env.A`), and the
  panel shows it as it is.
- A dump at `/tool-out/<name>` belongs to the key that caused it: the file gets
  a `<name>.owner` fingerprint next to it and another key gets `404`. The
  lifetime of a dump follows the set policy now (`transport.toolOutTtl`) instead
  of only the panel-wide `MCPRIG_TOOLOUT_TTL`.
- `GET /api/servers/<id>/authorize` no longer starts the OAuth flow: the flow is
  `POST`, and `GET …/authorize/status` reads it. A `GET` on the starting route
  answers `405` with `Allow: POST`; the panel polls the status route.
- `X-Forwarded-Host`, `X-Forwarded-Proto` and `X-Forwarded-For` are trusted only
  from a loopback peer or from an address in `MCPRIG_TRUSTED_PROXIES` (IP or
  CIDR, comma-separated), and not because `MCPRIG_PROXY_SECRET` is set. A peer
  outside the list loses the header silently: the panel answers with its own
  origin and the login limit counts the peer's address. A value that parses as
  neither an IP nor a CIDR refuses the start with the offending entry.
- Behind a trusted proxy the login limit counts the client, not the proxy: five
  failed attempts from one `X-Forwarded-For` address no longer lock out every
  other client of the same proxy.
- A release is published by CI itself: `.goreleaser.yaml` carries
  `release.draft: false`, so a `v*` tag produces a public release with no human
  step. Every push and pull request runs `.gitea/workflows/ci.yml` — `gofmt`,
  `go vet`, `go build`, the race suite, `scripts/docs-check.sh`,
  `node --check web/app.js` and `govulncheck` — where before only docs were
  checked.

### Fixed

- `PUT` and `DELETE /api/env/<NAME>` no longer stop a running set that would
  lack a variable afterwards: the set keeps working on its previous environment
  and the answer names it in `skipped` (`{set, reason, missing}`) next to `restarted`.
  Before, the set was restarted into a refused start and the answer still said
  it had been restarted.
- Adding a server that brings a `${VAR}` the set did not use before restarts the
  set: the process environment is fixed at start, so a reload would have left
  the variable empty while answering `200`. `needsRestart` compares the variable
  references of both compositions, not only the port.
- `POST /api/sets/<id>/prompt` masks tool descriptions and schemas like the
  notes, and the mask now includes a server's literal `env` and `headers`
  secrets on par with `${VAR}` values and the set token.
- A busy set port is recognised by the typed `registry.ErrPortBusy` through
  `errors.Is`, not by the word «занят» in the error text: rewording the message
  can no longer turn a `409` into a `500`.
- `POST /api/browse` rejects a server entry carrying a reserved `${VAR}` or a
  `{file:…}` reference, like every other route that takes a server from the
  request body: the entry bypassed the registry, so the browse button could
  start a server the set would have refused.
- A stdio server now runs in its own process group and its whole group is shut
  down when the session closes: SIGTERM, a short wait, then SIGKILL. A server
  that wraps its work (`sh -c "npx … & wait"`) left its children behind — the
  process was re-parented to init and survived a probe or a set restart, where
  only the direct child was signalled. A probe that timed out on `initialize`
  no longer waits out the transport's five-second exit window either: the group
  gets the signal at once, so the answer stays inside the probe budget.
- A deny rule matches a tool name that spans a newline: the rule pattern is
  compiled with `.` covering every character, so `rm*` refuses `rm\n-rf`
  instead of letting it through.
- The quarantined-tool file is read and written with its errors reported: a
  lock file that cannot be read or written refuses `invoke_command` and
  `invoke_many` and logs the reason, instead of quietly turning the quarantine
  off.
- A probe error printed by `list_servers` has secrets scrubbed like every other
  place that shows upstream text.
- A webhook event that could not be delivered is no longer marked as sent: the
  next event of the same transition is sent again instead of being suppressed.
- `GET /api/sets/<id>/servers` no longer answers `200` with `servers: null` when
  the probe gave no answer: every server of the set stays in the list with the
  probe error, so the panel does not read an expired probe as an empty set. A
  client that cancels the request gets no answer; a start or reload cancelled by
  the client stops the spawned set process instead of leaving it holding the
  port.
- A `SIGKILL` on a set no longer leaves its servers running: every stdio server
  starts through a hidden `mcprig child-guard --` wrapper that is the leader of
  the server's process group, and the kernel hands it `SIGTERM` when the set
  dies, so it kills the whole group before it exits. A server that wraps its
  work (`sh -c "npx … & wait"`) was previously re-parented to init and kept the
  upstream connection and the disk lock of a set that no longer existed. If the
  binary was replaced under a running set, the wrapper cannot be started and the
  server runs without it, with a warning in the set log.
- A dump created before 0.6.0 has no owner fingerprint, so `/tool-out/<name>`
  answers `404` for it after the upgrade instead of serving the file.
- Closing a set no longer waits for another init to reap its killed processes:
  a zombie holds no port and no memory, and in a container it stays around, so
  the old check spent the whole grace budget on it.
- The panel refuses a browser request that carries neither `Origin` nor
  `Sec-Fetch-Site` and a `Origin: null` or `Sec-Fetch-Site: cross-site` outright:
  before, a request without those headers skipped the origin check, so a
  cross-site page could reach an unsafe method over a session cookie. `curl`
  without a cookie keeps working, and `/api/login` stays outside the check.
- A first OAuth connect no longer fails with `<server>: context deadline
  exceeded` on a loaded machine: the token cache is written atomically without
  `fsync`. Two `fsync`s of 300-byte files took up to seconds on a busy disk
  (measured 5.3 s and 7.6 s here), and the SDK makes that write inside the
  connect whose deadline then expired — the `TestOAuthFlowAgainstFakeAS` flake
  reproduced as 1 failure in 40 runs before the change and 0 in 90 after.
  A machine crash may now lose the last token written; the next call
  authorizes again.

## [0.5.1] - 2026-11-15

### Fixed

- `TestEnvPutRestartsOnlySetsUsingVar` stops the restarted set and waits for it
  to exit before the temp directory is removed; the race used to fail the
  verify job on CI.
- Builds move to Go 1.27.4 and `golang.org/x/net` v0.62.0: govulncheck reports
  no reachable vulnerabilities (GO-2026-6859 and the x/net advisories).

## [0.5.0] - 2026-11-15

### Added

- Downstream resources and prompts reach the MCP client: a server whose config
  names them in `expose` (`["resources"]`, `["prompts"]`, or both) contributes
  them through the new `list_resources`, `read_resource`, `list_prompts` and
  `get_prompt` tools. Without `expose` the client still sees tools alone, and an
  unknown value is a config error — the server does not start. Permissions
  address them as `resource:<uri>` and `prompt:<name>`, so the existing rules
  and profiles apply unchanged; answers are cut at `maxBytes` (32768 by default
  for a read) and the full one lands in `tool-out`. The listings honour the same
  rules: a `default: deny` keeps a resource out of `list_resources` until a rule
  allows it.
- `expose` is editable from the panel: the server form carries two checkboxes
  (resources, prompts), the registry reads and validates the field on `POST
  /api/servers` and `PUT /api/servers/<name>`, and an unknown value is a `400`
  that names what is allowed. Unchecking both removes the field.
- An edit no longer restarts a whole set: `PUT /api/sets/<id>`, `PUT
  /api/servers/<name>` and the new `POST /api/sets/<id>/reload` write
  `servers.json` and send `SIGHUP` to the set process alone — its stdio children
  have no handler and keep running. The process rereads the file and answers in
  `reload.status` next to it (`nonce`, `generation`, `applied`, `restartNeeded`,
  `error`); the nonce the panel puts into `reload.request` before the signal
  keeps a late answer to an earlier attempt from being taken for this one. Calls
  in flight to the other servers keep their sessions, and the set's pid and
  restart counter stay put. A transport change (`port`, `open`, `path`,
  `host`, `allowedHosts`) is still applied by a restart and lands in
  `restartNeeded`; keys are the exception and travel by reload (below); `path`, `host` and `allowedHosts` in a hand-edited
  `servers.json` land there too and the set is restarted by hand. A server's
  `env` and `envAllow` are not reloadable either, so an edit of them restarts
  the sets using that server. A broken config leaves the process on the previous one and
  reports the cause. A failed reload does not lose the edit: `PUT /api/sets/<id>`
  answers 200 with `reloadError`, and `PUT /api/servers/<name>` lists the sets it
  could not apply in `reloadErrors`. That answer now names the sets `reloaded`
  instead of `restarted`; `restarted` still carries the same list for one
  release.

- A set serves several keys at once. Every key carries `id`, its token,
  `createdAt`, `revokedAt`, `profile` and `label`; the token never leaves the
  server and the hash lives only in the listener's memory. Issuing a key no
  longer revokes the previous one, and revoking one key no longer stops the
  set — only the last active key does. A set keeps up to 8 active keys and the
  ninth answers `409`. The routes are `GET /api/sets/<id>/keys` (ids, labels,
  profiles and dates, never a token), `POST /api/sets/<id>/keys` with an optional
  `{"label":…,"profile":…}` (the token is in that answer only) and `DELETE
  /api/sets/<id>/keys/<keyID>`; `PUT /api/sets/<id>` with `token` still replaces
  the primary key, and creates one when the set has no active key. A new key
  reaches a running set by reload, not by restart: the transport takes the whole
  `authTokens` list, compares the presented token with every active key's
  sha256 in constant time per element, and takes the caller's fingerprint — and
  so its profile and rate limit — from the token that matched. Keys issued
  before this release read as a one-element list, and a `note` becomes the key's
  `label`.
- The panel states where it is reachable: `MCPRIG_PUBLIC_URL` sets the public
  address (`http(s)://host[:port][/prefix]`), and it becomes the only source of
  the OAuth redirect (`<publicUrl>/oauth/callback`, path prefix kept) and of the
  decision that the session cookie is `Secure`. A bad value — no scheme, no
  host, credentials, query, fragment or a
  trailing `/` — stops the panel at startup instead of falling back silently.
  Without it the redirect is built from `MCPRIG_HOST` and `MCPRIG_PORT` as
  before. `mcprig doctor` prints the effective redirect and flags one that
  cannot receive the code (no host, port `0`, loopback behind `https`).
- The panel can serve TLS itself: `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` make it
  listen over https. Both are required together, and an unreadable file fails
  startup loudly instead of quietly dropping to http.
- A set can cap how often a caller calls its tools: `rateLimit:
  {"perMinute": 120, "burst": 20, "perTool": {"serena/find_symbol":
  {"perMinute": 10, "burst": 2}}}` in the set's record. Each inner call of
  `invoke_many` counts on its own, a caller is identified by the fingerprint of
  its key (in an open set, by its address), and a refused call is an ordinary tool error that never reaches a
  server — `/stats` reports it as `throttled`. No block, or zeros, means no
  limit. The field is edited in `registry.json` or over the API, as `notify`.
- A truncated tool answer can be fetched over HTTP: `GET /tool-out/<name>`
  serves the saved file behind the same guard as `/mcp` — bearer key,
  `allowedHosts`, Origin — and the truncation marker names that URL when the set
  runs over HTTP with a key. The file is never served anonymously, even in an
  open set, and a name past `MCPRIG_TOOLOUT_TTL` (24h by default) answers `410`.
- `mcprig status` shows panel health and, per set, its state, port, tool count,
  key and last call; `mcprig logs` prints a set's or a server's log tail with
  `-f` and `--json`. Both take `--panel` (default `MCPRIG_PANEL_URL`, else
  `MCPRIG_PORT`) and log in with `MCPRIG_PASSWORD` or the reverse-proxy secret.
- A set can report failures on its own: `notify: {"webhook": "https://…"}` in the
  set's record sends `set.crashed`, `set.restart_failed` and
  `server.unhealthy` as one JSON POST per transition — 5 s timeout, three
  attempts, and never a token, `env` or command in the body. The address itself
  never reaches the log, even when it carries a query token.
- The panel has a **Log** drawer per server and **Show more** under the call
  history: the drawer reads the set's log filtered by server name, and the
  button pages `/api/calls` by `before` until a page comes back short. Paging
  pauses the 5 s refresh and shows **resume** next to it, which returns to the
  first page.
- A key can be narrowed to a profile of its set: `profiles: {"reader":
  {"deny": ["*/*_write"], "allow": ["*"]}}` in the set's record, and a key
  issued with `{"profile": "reader"}` (a `400` lists the set's profiles, or
  says the set has none). The profile applies after `permissions` and only
  narrows — a rule's denial keeps its own message. `list_commands` hides what
  the profile refuses, `invoke_command` and `invoke_many` refuse it as a tool
  error naming the profile, and a key without a profile behaves as before.
  The field is edited in `registry.json` or over the API, as `notify`.
- Tracing crosses the proxy: a client's W3C `traceparent` in `_meta` (SEP-414)
  is validated (version `00`, non-zero ids, no `ff`), becomes the parent of the
  call's span and goes down to the upstream in the `_meta` of `invoke_command`,
  `read_resource` and `get_prompt`; nothing else from the client's `_meta` is
  forwarded. Spans — `mcp.tool.call`, `mcp.server.connect`, `mcp.reload`, with
  names and outcome only, never a key or its fingerprint — are exported over
  OTLP/HTTP when `OTEL_EXPORTER_OTLP_ENDPOINT` is set, and cost nothing (no
  recording, no network) when it is not.

- A changed tool descriptor is quarantined: the set remembers `name`,
  `description`, `inputSchema`, `outputSchema` and `annotations` hashed into
  `sets/<id>/tools.lock.json`, approves a tool the first time it appears
  (`approvedBy: "auto"`) and refuses `invoke_command` and `invoke_many` for that
  tool once the descriptor differs — `isError`, `_meta.lazyMcpPolicy:
  "quarantine"` and a message with the old and new hash and the command that
  lifts the block. Neighbours on the same server and other calls of the same
  batch run as usual; `list_commands` marks the tool `changed: true`.
  A person approves the new descriptor from the **Tools** drawer of the panel
  (`GET /api/sets/<id>/tools`, `POST /api/sets/<id>/tools/approve`, `{"all":
  true}` included) or with the new `mcprig approve --set <id> <server/tool>…`/`--all`,
  which talks to the same routes. The check does not depend on a warm
  catalogue: a cold cache is filled first, and a catalogue that cannot be read
  refuses the call (`list_commands {refresh:true}` no longer empties the
  neighbours' caches either). The panel's **browse** session applies the same
  record — a changed tool is marked in its listing and refused with `403`
  before the downstream sees the call. The record survives a set restart, and
  entries of a server removed from a set are pruned when the set config is
  rebuilt. Without a set data directory (`MCPRIG_DATA_DIR`) there is no record
  and no quarantine.

### Changed

- `X-Forwarded-Proto` and `X-Forwarded-Host` are trusted only when
  `MCPRIG_PROXY_SECRET` is set. Without it both are ignored for the Host and
  Origin checks and for the `https` mark, so a client can no longer claim
  `https` or a different public host by sending a header; the OAuth redirect
  never depends on them. The session cookie is `Secure`
  whenever the public address is `https` or the panel has its own certificate,
  no longer only when the request itself arrived over TLS.
- Login failures are counted by the socket address *and* by the address from
  `X-Forwarded-For`: rotating the header behind a trusted proxy no longer
  bypasses the five-per-minute limit, and a request is refused when either
  counter is over it.
- Browse sessions in the panel now apply the server's `permissions` to tool
  calls, the same gate `invoke_command` uses: a denied call answers `403`
  instead of reaching the server. Resources and prompts are not covered yet.
- A server's `permissions` block now survives the panel and the registry:
  `POST /api/servers`, `PATCH /api/servers/<name>` and import keep it in
  `registry.json`, so browse and `invoke_command` enforce the same rules. A
  broken block is refused with `400` instead of being dropped.
- `_configError` no longer appears in a config file: a validation defect stays
  in memory (`list_servers` still reports it as `healthy: false`), and a file
  that already carries the key stops marking that server broken on the next
  load.
- Russian user-facing text is proofread with `ru-text`: panel strings, CLI
  output and server error messages use sentence case, the «вы» form, one term
  per concept and the "what — why — what to do" shape of an error. Counts agree
  with their numeral, percentages print as `4,8%`, `mcprig auth` names the
  deadline as a clock time, and the schema line shows the tool count it already
  passed in. The Russian documentation follows the same rules.
- The panel's **Overview** tab now leads with the set's servers: the seven-day
  summary (calls, error rate, p50, p95) moved below the servers table and reads
  as a one-line caption, the set rail ends with `N sets · K running`, and the
  action column has an `Actions` header. **Copy key** is disabled while the set
  is open and has no key prefix, it copies the bare prefix rather than the
  `prefix…` shown in the panel, and the unused **Reveal key** button is gone.
- Documentation is restructured: `docs/en/index.md` and `docs/ru/index.md` are
  the entry points, every product page carries a language switch and a "See
  also" block, and plans, decisions, audits, proposals and the TS contract moved
  to `docs/history/`. `bash scripts/docs-check.sh` (also a CI step) fails on a
  broken link, a personal path, an orphan page, language drift and a stale fact
  in `docs/anchors.txt`.

### Added

- The **authorize** button in a server row of the panel runs the OAuth flow from
  the browser: the link is drawn in a dialog, the code comes back to
  `http://<panel host>:<panel port>/oauth/callback`, and the set restarts itself
  once the token is saved. A provider that refuses plain `http` for a
  non-loopback address (dynamic registration answers `invalid_redirect_uri`)
  still needs TLS in front of the panel.
- `mcprig auth --set <set> <server>` authorizes a server that asks for OAuth:
  the command prints the authorization link and waits for the redirect instead
  of starting a browser, so it works over SSH and on a host without a graphical
  session. The token goes to the set's `oauth.json` and is picked up on the next
  set start. The interactive step deliberately lives outside a client request:
  a set's health probe allows 15 s and a person at a browser needs minutes.
- The **Calls** tab lists the meta-tools `list_servers`, `list_commands` and
  `describe_commands` (server `mcprig`) and the reason a call failed: the text
  is shortened in the row and shown in full in a tooltip. Previously only calls
  of child tools reached the history and the counters.
- The raw history journal (`raw-YYYY-MM-DD.jsonl`) carries an `err` field: the
  failure reason as one line of at most 300 bytes with newlines replaced by
  spaces. Old rows without the field are read as before.

## [0.4.0] - 2026-11-11

### Added

- The panel speaks English and Russian: English by default, an `EN`/`RU` switch
  in the header, the choice kept in `localStorage['mcprig.lang']`, `<html lang>`
  following it, numbers and dates going through `Intl`. Every user-facing string
  lives in one `DICT` in `web/app.js`.
- A set client is named by its key note in statistics: `PATCH
  /api/sets/<id>/keys/<keyID>` with `{"note":"hermes"}` writes the note, the set
  gets it in `transport.clientNames` under the key fingerprint (6 hex of sha256,
  no token) and counts the client as `hermes` instead of
  `key:ce80c4/python-httpx/0.28.1`. An empty string clears the note and restarts
  a running set; the set documentation gained `clientNames`, and `/api/sets`
  gained the key `note`, which the record already had.

### Changed

- The panel no longer waits for sets to restart after `PUT`/`DELETE
  /api/env/<NAME>`: the answer comes at once, sets using that variable restart
  in the background with a 60 s budget, errors go to the log, and `restarted`
  still lists the ids.
- `/api/stats` caches parsed history files: a file is re-read only when its
  `mtime` or size changes, so a repeated period request does not touch the disk.
- `PUT /api/sets/<id>` checks the active key and a free port **before** writing
  to the registry: a rejected edit no longer leaves a running set stopped.
- `DELETE /api/sets/<id>/keys/<keyID>` reports the stop of an active key with
  `stopped: true` and one log line.
- Images are served from GitHub Container Registry — `ghcr.io/akrhin/mcprig`
  (no login needed); the Gitea registry is closed and is not a public channel.
  The release GitHub workflow builds and pushes the tags itself.
- The panel moved to a redesign: the set rail shows only a set's identity and
  state, the header dropped its counters, the KPI strip counts the last 7 days
  of history, statistics gained a filter bar with labels above the selects, and
  the right column became a details drawer with the registry, the variables and
  the log. Tabs are **Overview**, **Calls**, **Statistics**.
- Four themes instead of six: dark (default), light, Nord and Gruvbox on one set
  of CSS variables. Old names in `localStorage['mcprig.theme']` keep working and
  are rewritten (`mcprig`,`tokyo` → dark, `solarized` → light).
- The **Stop** button is back in the set header, separate from **Restart**.
- The **Statistics** tab shows the set selected in the rail and follows its
  switches; its own set list no longer drifts from the rail.
- The set page shows the set's own server table (name, type, health, tools, last
  call) instead of the table of all sets; the second line of a server row
  carries the daemon error, the isolation or the description.

### Fixed

- An OAuth receiver started with a `redirectUrl` that has no port (or has
  `:0`) is rejected: the browser has nowhere to return, and the old ephemeral
  port meant five minutes of silent waiting.
- The `bwrap` probe is capped at 10 seconds and shared between parallel starts:
  a hung `bwrap` no longer blocks sandbox servers forever, and a failure is not
  cached — the next start tries again.
- A background set restart after a variable or server change is cancelled with
  the panel: the goroutine used to outlive `Close` and leave a child process
  alive on the set port.
- Server import and add reject `{file:…}` anywhere in a value, not only at the
  start: `p{file:/…}` no longer smuggles a file into the set environment.
- Deleting a set's last server answers `400` "server X is the last in set Y",
  and sets are not stopped: the registry is written first, the stop follows a
  success.
- A race in `startLocked`: the process fields (`exited`, `stopping`,
  `restarts`) are read under a single `rt.mu` lock, matching how `wait` and
  `kill` write them.
- Server browsing no longer fails with "session closed" on a long call:
  `lookup` holds the session by refcount, `close`/`sweep` close it after
  `release`.
- Expired panel sessions are removed by the health ticker, not only by `get`.
- A failed log rotation loses no output: the old file stays and
  the error is visible in the set status `error` field.
- The log tail is read from the last kilobytes through `Seek` instead of the
  whole 5 MiB file on every panel poll.
- A set's `servers.json` is written through `internal/atomicfile` — with a
  directory fsync and `0600` permissions.
- A set's `/stats` request passes its Host guard: the panel sets `Host` from
  the first `AllowedHosts` entry.
- A policy refusal inside `invoke_many` carries the same marker in `result` —
  `🚫 Blocked by mcprig policy: …` and `_meta.lazyMcpPolicy: "blocked"` — as
  `invoke_command`: a hook client sees the refusal in a fan-out, not just an
  `error` string.
- Cutting an answer with `structuredContent` adds the line
  `[structuredContent does not fit maxBytes: full answer in the file]` to the
  marker — it is visible that the structure was dropped and lies in the dumped
  file.
- With both names empty, `invoke_command` and `invoke_many` say
  `specify command_name or command` instead of `command_name is required`.
- `list_servers`: a probe that did not get a free slot no longer marks the
  server `healthy: false` for 15 seconds — the outcome is unknown, and the
  answer is `healthy: true, unknown: true` with no `error` and no cache write.
  The panel shows "not checked" for such a server instead of "health ok".
- The panel got `IdleTimeout` 60 s; `WriteTimeout` is not set — long response
  streams must not be cut.
- In the panel: statistics tables no longer give ragged heights in two columns,
  the "Requests" label no longer runs into the filters, a long key in the header
  is truncated, and the theme menu on a phone became a bottom sheet that does
  not cover the header buttons; Y-axis labels at small numbers show fractions
  (0.25) instead of three identical "1"s.
- The details drawer on a phone no longer stretches registry rows wider than the
  screen.
- The key note is edited in the **Keys** dialog: a row has a note field and a
  **Save** button that appears only when the value differs from the saved one; a
  set's `restartError` is shown as a separate warning.
- The `slim`/`full` images are built and published on the tag by the workflow
  itself: `X.Y.Z-slim|full` and `latest`/`latest-full`; without the `REGISTRY*`
  secrets the step is skipped. The registry used to be filled by hand while the
  docs promised automation.
- `Dockerfile`: `VERSION` must have no leading `v` (the `vX.Y.Z` form is
  rejected by the build), `org.opencontainers.image.*` labels appeared, `uv` is
  pinned, and `HEALTHCHECK` probes both 9100 and 9091 — the panel container no
  longer hangs `unhealthy`.
- `MCPRIG_*`, `BAO_*` and `OPENBAO_*` in `envAllow`/`env` and in `${…}` inside
  `headers` are rejected at set load: the promise that reserved names do not go
  down became a check rather than advice.
- `{file:…}` is caught anywhere in a string (`config.HasFileRef` on the same
  template as the expander): `p{file:/…/env.json}` no longer drags a file into
  a child's environment.
- `transport.authToken` goes through the reserved-name check like `env` and
  `headers`: `${MCPRIG_…}` in the token is no longer expanded.
- A broken server does not sink the whole set: the `json.Unmarshal` error stays
  in that record's `_configError` and the other servers of the set still load.
- `DELETE /api/servers/<name>` refuses when the server is the last in the set:
  an empty set is no longer created. The answer is `400` with
  `server X is the last in set Y`.
- `doctor` reads the panel password from `panel.env`, then from the legacy
  `env`; quotes are stripped in pairs, `export` and comments are understood.
- A server connection is limited to 30 seconds, and `Close` reports that the
  connection did not finish instead of staying silent: a hung `initialize` no
  longer holds a call until the client times out.
- A retry over the network does not fire on a timeout: a `net.Error` whose
  `Timeout()` is true is no longer a reason to repeat, so there is no double
  side effect.
- The per-server concurrency limit is shared by all requests instead of being
  computed afresh inside every `invoke_many`; the limit key is the server
  record, so invented names do not multiply slots.
- `list_commands` and `describe_commands` accept `maxBytes` (up to 1 MiB);
  without the field the catalog comes whole, as before. The dumped file holds
  the whole answer (the old 4 MiB ceiling is gone), and the text marker names
  the path.
- A key note is not overwritten by the client label: `key:<fp>/<clientInfo>`
  shows as the note when one is set.
- The `bwrap` probe caches only success: a single failure at host load no longer
  forbids the sandbox until the process restarts.
- OAuth checks `state` before handling `?error=`: a foreign callback does not
  clear the pending wait, and the receiver address comes from `redirect_uri`
  rather than a separate `callbackPort` — the silent five-minute timeout is
  gone.
- `Bearer` with extra spaces yields both a label and access, not a label without
  access.
- The panel polls `/api/stats` only on the **Statistics** tab; after revoking a
  key that stopped a set, a warning is shown.
- The `mcprig-set@` unit: `EnvironmentFile` is optional — a set without `env`
  starts instead of looping on restarts.

### Internal

- The `init --client opencode` samples gained the `"servers"` level, as the
  binary prints it; `deploy/mcprig-warm.service` calls `9091` (the panel
  default, not one host's port); `tool-out` cleanup runs every ten minutes
  instead of hourly; `doctor` has five sections; the README says two scrypt at
  once and five meta-tools; `docs/history/decisions/0003-naming-and-repo.md` is marked superseded; the
  Russian install caught up with the English one on `MCPRIG_HOST` and rootless
  Docker.

## [0.3.8] - 2026-11-10

### Added

- `invoke_command` and `invoke_many` accept `command` as a synonym of
  `command_name` — that is how `list_commands` names the field; both keys with
  different values are rejected.
- `CONTRIBUTING.md` and `CONTRIBUTING.ru.md`: where an issue and a pull request
  go, the commit form, the gate before pushing, and the rule that a behaviour
  change updates both doc trees and the changelog.
- `.gitea` issue forms for a bug and a proposal, plus a pull-request template
  that asks what changed, the gate result and the docs touched.
- Versioning rules in both contributing files: SemVer pre-1.0, the tag is the
  only version source, what a `PATCH` and a `MINOR` may carry, and how a release
  commit and a published tag are treated.

### Fixed

- Tool schemas no longer declare `command_name` required: it and `command` are
  equal names (JSON Schema `anyOf`), so a client that checks `required` accepts
  `command`.
- `invoke_many` moved to the common error style: a value type error reads
  `key command: expected type "string", got type "number"` with the call index,
  an extra key lists the allowed ones, and the hint mentions the synonym.
- Top-level arguments that are not an object become
  `arguments: expected type "object", got type "string"`, with no Go type name.
- The extra-keys error lists the allowed keys, and the type error names the key
  and the kind of value (`key server: expected type "string", got type
  "number"`) instead of a Go struct name.
- An isolation reason no longer doubles the prefix: `no isolation: bwrap not
  found in PATH` instead of `no isolation: sandbox unavailable: …`.
- `doctor` checks `prlimit` and prints warnings as `warning:`, not `ok:`.
- Documentation: `command` in the `invoke_command` table (en/ru), image build
  with `--build-arg VERSION=` (otherwise the binary answers `dev`).
- Images carry `bubblewrap` and `prlimit` (`util-linux`): `"sandbox": {}` no
  longer fails with `bwrap not found in PATH`, and the sandbox no longer rejects
  `prlimit` as a relative path.
- The `full` image carries uv/uvx in `/usr/bin`: stdio servers through `uvx`
  start.
- Both images set `MCPRIG_HOST=0.0.0.0`: a panel in a container answers on the
  published port, not only on loopback inside.
- A server error no longer promises `bwrap` to a server that did not get the
  sandbox: `list_servers` shows the real isolation.

## [0.3.7] - 2026-11-10

### Added

- Panel shows each server's isolation: a muted `bwrap` badge when the sandbox
  applied, a warning `no isolation` badge when bubblewrap did not start, and
  `config rejected` for a record with `_configError`.

## [0.3.6] - 2026-11-10

### Added

- The panel edits the host server registry: `GET/POST /api/servers`,
  `PUT/DELETE /api/servers/<name>` and a form in the drawer with transport
  fields, `env`/`envAllow`, tags and the `sandbox` block (`mode`, `onUnavailable`,
  `ro`, `rw`, `network`, `memoryMb`, `pids`, `tmpMb`, `timeoutSec`). A backend
  refusal is shown in the form and the record stays unchanged.
- The panel mock computes statistics by filters and fills the counters of all
  sets from `bySet`.
- `mcprig stdio` keeps a call history: `$MCPRIG_DATA_DIR/stdio/stats/` holds the
  same `raw-*.jsonl`, `day-*.json` and `month-*.json` as a set directory, and
  period slices are read from disk. The client in the row is `stdio`: the
  transport is the only client of the process. An unreachable directory is a
  warning on stderr and the proxy keeps serving.
- `GET /api/stats?set=all` (and an empty `set`) returns `bySet`:
  `{set, calls, failures, totalMs}` per set with calls in the period — the set
  table shows counters without opening a set. A set with no calls in the period
  is not in the slice and answers no zeros; a single set has no `bySet`.

### Changed

- `period=7d` keeps a latency distribution in memory (ms value → call count)
  instead of the list of all calls: memory depends on the number of distinct
  latency values, not on the number of journal rows. Percentiles stay exact
  (`approximate:false`).
- Set browsing shows `logging` by the presence of the `logging/setLevel` tool in
  `tools/list` rather than `ServerCapabilities.Logging` (deprecated since
  protocol revision 2026-07-28, SEP-2577). Where the tool exists, the look and
  behaviour are unchanged.

### Fixed

- `prlimit` with a dynamic loader is mounted into the sandbox by itself (like
  `/lib`, `/lib64`, `/usr/lib`, `/usr/lib64` when present), so an explicit `ro`
  without `/usr` no longer breaks the start of a server with limits.
- `mcprig stdio` cleans `tool-out` (`MCPRIG_TOOLOUT_TTL`/`MCPRIG_TOOLOUT_MAX`)
  with the same sweep at start and hourly as `serve` and `panel`, in the same
  base directory: stdio process dumps no longer stay forever.

## [0.3.5] - 2026-11-10

### Added

- On-disk call history per set (`sets/<id>/stats`, and next to the config for a
  standalone `serve`): `raw-YYYY-MM-DD.jsonl` one line per call,
  `day-YYYY-MM-DD.json` with daily aggregation and a fixed histogram
  (1…10000 ms, +∞), `month-YYYY-MM.json` for months older than 30 days.
  Retention: raw — today + 7 days, day — up to 30, after that only the month;
  rotation and cleanup at set start and once a day. Writes go through a bounded
  channel and one goroutine: a tool call does not wait for the disk, a full
  channel drops the row and counts it in the set snapshot's `stats.dropped`.
  Files `0600`, directory `0700`.
- `GET /api/stats?set=<id|all>&period=today|7d|30d|archive&server=&tool=&client=&bucket=hour|day|month`:
  totals, a series over time and breakdowns by tool, server and client. For ≤7
  days percentiles are computed from the raw journal exactly
  (`approximate:false`), for 30 days and the archive from the histogram
  (`approximate:true`, bucket midpoint). `set=all` sums all sets; a set without
  a history directory lands in `unreachable`. An unknown `bucket` is `400`.

### Changed

- The set log is now `sets/<id>/mcprig.log` (was `lazy-mcp.log`). On a set's
  first start the inherited `lazy-mcp.log` is renamed and the tail is not lost;
  the `servers.json` format is unchanged.
- The panel writes set start and stop and a server going unhealthy to its own
  stdout (systemd collects it): `set <id>: started|stopped`,
  `set <id>: server <name> unhealthy` with `reason`. Unhealthy is logged only on
  a state change, not on every health poll; the state is polled in the
  background every 30 s, so the lines appear without an open panel.
- At start the panel folds `day-*.json` into monthly files for all sets: a set
  stopped for good no longer loses its days from the archive. The archive also
  reads unfolded `day-*.json` older than 30 days.
- The `stopped` line is written by the common `Stop`/`Restart` path: a restart
  no longer skips it, and `Stop` after a process crash no longer invents it.

### Fixed

- A request with a session cookie but no `Origin` no longer passes: with cookie
  auth `POST`/`PUT`/`DELETE` require `Origin` to match the request in full —
  scheme, host and port (`403` "Origin header required").
  `MCPRIG_ALLOWED_HOSTS` is no longer an Origin source: a panel on another port
  of the same host cannot stop a set. Behind a TLS proxy the original scheme and
  host come from `X-Forwarded-Proto`/`X-Forwarded-Host`, and
  `MCPRIG_PROXY_SECRET` is trusted as a proxy even without them (`403` "origin
  does not match host" stays for a foreign origin). `POST /api/login` is
  unaffected.
- An unknown `command_name` is now rejected from the server's tool cache before
  calling upstream, with one text — `unknown tool "x" on server "y"`; the
  previous three variants (`unknown tool %q`, `rejected by transport`, an
  upstream answer) no longer diverge. An empty cache — the call goes as before.
- A server rejected at load no longer promises `isolation: bwrap` in
  `list_servers` and health: the field answers `no: config rejected`.
- `prlimit`, through which the sandbox sets limits, is mounted together with its
  loader and libc: an explicit `ro` without `/usr` no longer gives
  `bwrap: execvp /usr/bin/prlimit: No such file or directory`.
- A broken `day-*.json` no longer blocks the month fold and raw cleanup: the
  file is skipped with a warning in the set log. A rename failure
  `lazy-mcp.log` → `mcprig.log` is also logged as a warning instead of
  swallowed.
- The sandbox probe went through `/bin/true` (a symlink): with `/bin` ahead in
  `PATH` the probe run failed "exec inside the sandbox failed", and with
  `onUnavailable: deny` no isolated server started. The path is now resolved
  through the symlink and `/bin` is bound in the probe.
- `prlimit` was run by name from the child's PATH: without `/usr` in `ro` it
  failed `bwrap: execvp prlimit: No such file or directory` with no hint. Now an
  absolute path, and `doctor` warns about `sandbox.ro` without `/usr`.
- The `sandbox.memoryMb` default is raised from 512 to 2048: under 512 not only
  node failed to start but any Go server (`failed to reserve page summary
  memory`).
- A typo in a `sandbox` field name (`memoryMB`, `cwd` inside the block) is no
  longer silent: `config.Load` and the panel answer `sandbox: unknown fields:
  …`.
- `sandbox.mode=none` with limits in the block now warns — the block used to
  look configured while the limits did not apply.

## [0.3.4] - 2026-11-10

### Added

- Sandbox for untrusted stdio servers: `sandbox` block on a server
  (`mode: bwrap`, `onUnavailable: deny` by default), running the child under
  bubblewrap — own mount tree, read-only root, no `/home`, no network, no
  `/proc/1/root` — with `prlimit` limits inside the namespace for address space
  and process count. Fail-closed: if bubblewrap cannot start, the server does
  not start either. `scripts/sandbox-e2e.sh` checks all of it against the host.
- Servers tagged `untrusted` require a sandbox; without one the config is
  rejected and the server never runs.
- `envAllow` per server, and a warning in `mcprig doctor` for `npx -y` / `uvx`
  without a pinned version, for an `envAllow` name the environment does not
  have, and for `memoryMb` below 2048 on a node command.
- `sandbox.tmpMb` (default 128): the `/tmp` tmpfs is size-limited and carries
  `RLIMIT_FSIZE`, so a child cannot fill the host disk. `mcprig doctor` probes
  bubblewrap itself.
- `list_commands` takes `namesOnly`: an array of tool names instead of the full
  catalog (arr-status: 89 KB and 443 tools), plus the document-everywhere
  `refresh` in its schema. A multi-part text answer is now joined with newlines
  instead of being wrapped in JSON, so the cut marker points at readable text.
- tool-out is swept every 10 minutes instead of hourly: a chatty server writes
  about 2 MiB an hour, and the old cadence let the 256 MiB cap overshoot.
- `list_servers` and the panel health answer carry `isolation`: `bwrap` when
  the sandbox is applied, `no isolation: <reason>` when it was requested but
  unavailable. The note clears once the sandbox works again.

### Fixed

- A stdio server started by `mcprig serve` or `mcprig stdio` received the whole
  environment of the host process, including every API key in it. Now it gets a
  fixed base (`PATH`, `HOME`, `LANG`, `TMPDIR`, `LC_*`, `XDG_*`, `SSL_*`,
  `TZ`, `NODE_EXTRA_CA_CERTS`) plus what `env` and `envAllow` name explicitly.
- Editing a server in the panel dropped `sandbox` and `envAllow`: the registry
  parser did not read them, so the API answered `200` and the isolation
  disappeared on the next save. Both round-trip through add, update, import and
  export now.
- `untrusted` accepted `onUnavailable: warn|allow`, which is the same
  unprotected start only quieter; only `deny` passes.
- The `probe` and `browse` buttons, and `mcprig warm`, started a server without
  the validation `config.Load` applies, and `warm` still handed the child the
  whole host environment.
- A sandbox that failed to apply was visible only in the package log; `warn`
  and `allow` made the server run unprotected while health said it was fine.
- When a child died before `initialize`, the reason in its stderr was lost:
  Go sends stderr to `/dev/null`, so `bwrap: execvp …: No such file` arrived as
  a bare `EOF`. The last 4 KB of stderr now accompanies the error, with the
  server's own secrets masked.
- A `timeoutSec` that fired left the session alive, so the next call could read
  the previous answer; the session is dropped and the error unwraps to
  `context.DeadlineExceeded`.
- `probe` hard-coded `/usr/bin/true` and ran on every connect; it now resolves
  `true` through `PATH` and caches a success.
- A missing `rw`/`cwd` path was silently skipped, leaving the server without the
  directory it was meant to have; only missing default `ro` paths are skipped.
- `Check` filled defaults in the shared registry object, racing with set
  building; it now validates a copy.

## [0.3.3] - 2026-11-10

### Added

- Panel: six colour schemes — mcprig dark (default), light, Nord, Gruvbox,
  Solarized, Tokyo Night. Chosen in the header, remembered in `localStorage`,
  the first visit follows `prefers-color-scheme`. Themes are plain classes and
  a separate `themes.css`, so the panel CSP is unchanged (no inline styles).
- `POST /api/sets` returns the issued set token once in the `201` body; lists
  and the registry view still never repeat it.

### Fixed

- Tool answers are scrubbed of server secrets before counters and `tool-out`:
  values of `env`/`headers` with key/token/secret/pass/auth/credential in the
  name are replaced with `***`, so upstream error texts no longer leak API keys.
- Panel health beats the set's own `healthTimeout`: the load budget is 30 s
  against 15 s per server, so a restarted set no longer shows
  `context deadline exceeded` for the whole set.
- `POST /api/login` answers `400` for empty fields instead of a misleading `401`.

## [0.3.2] - 2026-11-09

### Changed

- Releases are mirrored to GitHub: `.github/workflows/release.yml` builds the
  same archives (goreleaser `--skip=publish`) and uploads them with `gh`.
- The goreleaser install step in both workflows fails loudly when `checksums.txt`
  or the archive could not be downloaded, instead of dying inside `sha256sum`.

### Fixed

- The stdio handshake now uses `initialize` (protocol `2025-11-25`), not
  `server/discover`: Python MCP SDK ≤ 1.9 fails to parse the new method, stops
  reading, and the client waited out its 15 s budget — qbittorrent in the `ha`
  set showed `context deadline exceeded`. HTTP sets keep the modern handshake.

## [0.3.1] - 2026-11-09

### Added

- Docker images in the Gitea registry: `0.3.1-slim`, `0.3.1-full`, and
  `latest`/`latest-full` following the release. `--build-arg VERSION` bakes the
  version into the binary, so `/healthz` reports the release, not `dev`.

### Fixed

- `tool-out` dumps are cleaned by TTL (24 h) and a 256 MiB cap.
- `mcprig doctor` reads the panel's environment before reporting, so its port
  and secrets are seen from the panel side.

## [0.3.0] - 2026-11-09

### Added

- `invoke_many`: up to 8 independent calls in one request.
- `list_commands` can be filtered by prefix; `invoke_command` caps large answers
  (`maxBytes`) and writes the full text to `tool-out`.
- Live tool-list refresh and one safe retry per call.
- `mcprig doctor` (health report) and `mcprig warm` (cache warm-up) with a
  systemd timer.
- Panel: client label from request `_meta`, schema weight counted in tokens.

### Fixed

- `${VAR}` resolution is parallel (up to 8 at once); logins queue one scrypt at a
  time; a busy explicit port is rejected on set creation; `goreleaser check`
  runs before the release job publishes.

## [0.2.0] - 2026-11-09

### Added

- Secrets from an OpenBao-backed store with a 30 s cache; `DELETE /api/env`
  reports where the value came from.
- Hardening from the paladin/arbiter review: cross-host redirects with
  `Authorization` are refused, the login limiter counts the client address
  rather than a proxy-appended one, logs are capped at 5000 lines, `{file:…}`
  is rejected in env and headers, `store=local` accepted as an alias, a string
  `command` rejected on import, sets polled in parallel in `/api/calls`.

## [0.1.0] - 2026-11-09

### Added

- First release: one binary that puts a whole MCP set behind 5 meta-tools
  (`list_servers`, `list_commands`, `describe_commands`, `invoke_command`,
  `invoke_many`) instead of hundreds of tools in the prompt.
- Registry and web panel over the same sets: add servers, groups, keys, call
  tail, per-set logs, env and secrets.
- HTTP and stdio transports; `init` prints client configs.
- Docker images (slim and full), Gitea Actions release with goreleaser and
  govulncheck, Go 1.27.3.

[Unreleased]: https://github.com/akrhin/mcprig/compare/v0.10.0...HEAD
[0.10.0]: https://github.com/akrhin/mcprig/compare/v0.9.7...v0.10.0
[0.9.7]: https://github.com/akrhin/mcprig/compare/v0.9.6...v0.9.7
[0.9.6]: https://github.com/akrhin/mcprig/compare/v0.9.5...v0.9.6
[0.9.5]: https://github.com/akrhin/mcprig/compare/v0.9.4...v0.9.5
[0.9.4]: https://github.com/akrhin/mcprig/compare/v0.9.3...v0.9.4
[0.9.3]: https://github.com/akrhin/mcprig/compare/v0.9.2...v0.9.3
[0.9.2]: https://github.com/akrhin/mcprig/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/akrhin/mcprig/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/akrhin/mcprig/compare/v0.8.0...v0.9.0
[0.6.7]: https://github.com/akrhin/mcprig/compare/v0.6.6...v0.6.7
[0.6.3]: https://github.com/akrhin/mcprig/compare/v0.6.2...v0.6.3
[0.6.2]: https://github.com/akrhin/mcprig/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/akrhin/mcprig/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/akrhin/mcprig/compare/v0.5.1...v0.6.0
[0.4.0]: https://github.com/akrhin/mcprig/compare/v0.3.8...v0.4.0
[0.3.8]: https://github.com/akrhin/mcprig/compare/v0.3.7...v0.3.8
[0.3.7]: https://github.com/akrhin/mcprig/compare/v0.3.6...v0.3.7
[0.3.6]: https://github.com/akrhin/mcprig/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/akrhin/mcprig/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/akrhin/mcprig/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/akrhin/mcprig/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/akrhin/mcprig/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/akrhin/mcprig/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/akrhin/mcprig/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/akrhin/mcprig/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/akrhin/mcprig/releases/tag/v0.1.0
