# mcp-proxy Specification

## Purpose

Defines the client-facing contract of an mcprig set: the ten meta-tools and
their input shapes, the error result shape, nested-set recognition and path
addressing, lazy connections and retry safety, argument preflight,
per-downstream concurrency, catalog detail levels and caps, truncation markers,
resources and prompts exposure, secret masking, the policy gate, and descriptor
quarantine.

## Requirements

### Requirement: Ten meta-tools, downstream tools hidden

The set SHALL expose exactly ten MCP tools: six server tools (`list_servers`,
`search_tools`, `list_commands`, `describe_commands`, `invoke_command`,
`invoke_many`) and four resource/prompt tools (`list_resources`,
`read_resource`, `list_prompts`, `get_prompt`). Downstream tools MUST NOT be
listed to the client; they are reached only through `invoke_command` and
`invoke_many`.

#### Scenario: Client lists tools

- **WHEN** a client calls `tools/list` on a set
- **THEN** the catalog contains exactly the ten meta-tools and no downstream tool names

#### Scenario: Downstream tool call

- **WHEN** a client calls `invoke_command` with `server`, `command_name` and `parameters`
- **THEN** the named downstream tool is called and its `content`, `structuredContent` and `isError` are returned as-is

### Requirement: Errors are tool results

Every tool error SHALL be returned as a normal tool result with `isError: true`
and one text item carrying the error text itself, with no `Error: ` prefix. The
MCP call itself MUST NOT fail.

#### Scenario: Unknown server

- **WHEN** a call names a server the set does not have
- **THEN** the result is `isError: true` with one text item naming the alternatives, and the MCP connection stays up

### Requirement: Nested-set recognition and path addressing

A downstream SHALL be treated as a nested set only when its
`InitializeResult.ServerInfo.Name` is `mcprig` AND its catalog contains
`list_servers` and `invoke_command`; when the catalog is not yet known, the name
alone is trusted (`internal/mcpserver/nested.go:139-148`). Addresses in the
`server` field SHALL be at most four `/`-separated segments; an exact server name
MUST win over a path, and an unknown root or child MUST return an error listing
the alternatives.

#### Scenario: Name alone is not a set

- **WHEN** a downstream names itself `mcprig` but its known catalog lacks `list_servers` or `invoke_command`
- **THEN** it stays a leaf server and is not expanded as a nested set

#### Scenario: Path resolution

- **WHEN** the `server` field holds a path of at most four segments whose root is a nested set
- **THEN** the call is routed to that child; an exact server name in `servers.json` shadows the same-spelled path, and a path with an unknown root or child returns an `isError: true` result naming the set's actual servers

#### Scenario: Nested expansion errors are reported

- **WHEN** a nested set's `chain`, a `depth: 2` reading or a child catalog for `list_commands` cannot be read
- **THEN** the error is placed in `_meta.chainError` keyed by the server name (`<set>` or `<set>/<child>`) and scrubbed of secrets, the rest of the answer is returned, and the partial tree or catalog is not returned silently

### Requirement: Health probe outcome

`list_servers` SHALL report health with a nullable `healthy` and an explicit `state`; `healthy` MUST be present on every row and MUST be JSON `null` exactly when `unknown: true`. `state` MUST always be one of `ready`, `error`, `unknown`, `unloaded`. First matching rule wins:

- a rejected config (`ConfigError`) yields `healthy: false`, `unknown: false`, `state: "error"` and the scrubbed config error in `error`, with no probe and no nested-tree discovery — it wins over `disabled` and `probe: false`;
- a valid disabled server yields `healthy: true`, `state: "ready"` without a probe;
- `probe: false` yields `healthy: null`, `unknown: true`, `state: "unknown"` with no probe (and wins over an idle-unloaded server);
- a server unloaded by the idle sweep yields `healthy: null`, `unknown: true`, `state: "unloaded"` and is not dialed by `list_servers`;
- otherwise the probe result: fresh success or cached success yields `healthy: true`, `state: "ready"` with no `error`; a probe failure yields `healthy: false`, `state: "error"` with the scrubbed reason in `error`; a skipped probe (no free probe slot) or a probe cancelled by the caller (`context canceled`) is NOT cached and yields `healthy: null`, `unknown: true`, `state: "unknown"` with no `error`.

Other probe outcomes (ok, failure) MUST be cached for the 15 s TTL; probes run at most 8 at a time with a 15 s timeout. `error` is the current config/probe error only; `unknown` and `unloaded` rows carry no `error` key even when an earlier `last_error` remains. A successful probe or call clears `error` but MUST NOT clear `last_error`.

The response SHALL carry top-level `approval_mode` (`quarantine` when the set keeps a lock record; absent otherwise); rows carry no `approval` field. Every row MUST carry `tools` (an integer, `0` when the catalog is empty or unknown) and `description` (the config description, else the server hint, else `""`). `last_error` and `last_error_at` MUST be emitted as a pair: `last_error` is the latest recorded call/init/dial/probe failure, one line of at most 500 runes (rune-aware, never splitting a `***` mask), scrubbed with the whole set's secrets at write and at read; `last_error_at` is RFC3339 UTC; both keys are absent until a non-empty failure is recorded. `url` SHALL mask the userinfo password (a password shorter than 4 characters masks the whole URL and userinfo; percent-encoded and decoded forms included) while host, port and path stay visible; a public URL without credentials is unchanged. A set row (`kind: "set"`) SHALL carry its included enabled child servers in the row's `chain` field, not in `_meta.chain`; nested expansion failures MUST go to `_meta.chainError` keyed by `<set>` or `<set>/<child>`. All string row fields and nested chain errors SHALL be scrubbed with the whole set's secrets. A `healthy: null` row MUST be neutral in the panel and health checks: it stays `nil`, is not reported as unhealthy/recovered and produces no `server.unhealthy` log or event. Nested rows use the same matrix; an old nested row with `healthy: true, unknown: true` and no `state` is normalized to `healthy: null, unknown: true, state: "unknown"`, while `state: "unloaded"` stays `unloaded`.

#### Scenario: A cancelled probe is not a sick server

- **WHEN** a client cancels `list_servers` mid-probe
- **THEN** the cancellation is not cached, the row is `healthy: null, unknown: true, state: "unknown"`, and the next call probes again

#### Scenario: Unloaded or unprobed server has healthy null

- **WHEN** `probe: false` is passed, or a server was unloaded by the idle sweep
- **THEN** the row carries `healthy: null` with `unknown: true` and `state: "unknown"` (for `probe: false`) or `state: "unloaded"` (for an unloaded server), and no `error` key

#### Scenario: Config error wins over disabled and probe false

- **WHEN** a server has a rejected config (`ConfigError`) and is also disabled or called with `probe: false`
- **THEN** the row is `healthy: false, unknown: false, state: "error"` with the scrubbed config error in `error`, and no probe runs

#### Scenario: Last error survives a later success

- **WHEN** a call or probe fails and a later probe or call succeeds
- **THEN** `error` is cleared, while `last_error` and `last_error_at` still carry the last failure pair, masked with the whole set's secrets

### Requirement: Lazy connections

Nothing SHALL connect at startup. The first call that needs a server opens its
session and later calls reuse it. Concurrent first calls MUST share one
in-flight connect (single-flight per server), and a failed attempt MUST be
retried on the next call, never cached as a permanent failure.

#### Scenario: Concurrent first calls

- **WHEN** two calls reach a never-connected server at the same time
- **THEN** one connect is performed and both calls share its session

#### Scenario: Failed connect

- **WHEN** a connect attempt fails
- **THEN** the next call dials again instead of reusing a cached failure

### Requirement: Retry only before the request is sent

`invoke_command` SHALL repeat a call only when the request provably never
reached the downstream — a failed dial or a short transport write: the proxy
drops the session, waits 250 ms and repeats once on a fresh session. A break
after the request was sent MUST return the failure and drop the transport
without repeating.

#### Scenario: Dial or write failure

- **WHEN** the dial or the transport write fails before the request reaches the server
- **THEN** the proxy drops the session, waits 250 ms and repeats the call once on a fresh session

#### Scenario: Break after send

- **WHEN** the connection breaks after the request was sent (`ErrConnectionClosed`, `io.EOF`, a reset on read)
- **THEN** the failure is returned, the broken transport is dropped so the next call reconnects, and the call is not repeated; net timeouts and downstream `isError` results are likewise not retried; `list_commands`/`describe_commands` are not repeated by the 250 ms invoke rule, but `withSession` reconnects and repeats the call once on `ErrConnectionClosed` (`internal/mcpserver/entry.go:1116-1145`)

### Requirement: Preflight of required arguments

Preflight refuses an obviously unusable call before it reaches the downstream, using only the cached `inputSchema` and without invoking the tool. A missing required top-level field is read from a plain top-level `required` list: when the schema itself carries top-level `anyOf`, `oneOf` or `allOf`, top-level `required` MUST NOT be read; an unknown tool or an empty cache skips preflight. The refusal SHALL name every missing field at once and print the finished call (`Вызов:`) with `<field>` placeholders for missing or wrongly typed values.

A JSON `null` in a required property counts as missing unless that property schema accepts JSON `null`: explicit `const: null`, OpenAPI `nullable: true`, `type: "null"`, `"null"` in an array `type`, a JSON `null` element in `enum` (the string `"null"` does NOT allow JSON `null`), or an accepting branch in `anyOf`/`oneOf` (recursively). A required `const: null` property with `{"field": null}` is present; another value for it is refused with `параметр "<name>" ожидался null (const:null), получен <kind>`. A `null` value in an optional field is not a type error.

For top-level type checks, each non-`null` argument whose property declares one plain string `type` of `string`, `boolean`, `array`, `object`, `number` or `integer` is checked against its JSON kind (`integer` rejects a fraction as `число с дробной частью`; `number` accepts any number); properties carrying `anyOf`, `oneOf`, `allOf`, `enum`, `const` or `$ref`, a type list (`"type": [...]`) or no known type are skipped, and nested fields are not checked. The type error text is `неверный тип параметров: у <server>/<command> параметр "<name>" ожидался <type>, получен <kind>` (for a `string` given an array/object it adds the `JSON.stringify(...)` hint). Simple top-level string enums are checked as well: a string value outside a property's plain string `enum` (string entries, optionally JSON `null`) is refused locally as `недопустимые значения параметров: у <server>/<command> значение параметра "<name>" не входит в допустимые: <values>` listing the allowed values without echoing the input; non-string values, mixed/complex enums, `$ref`, alternatives and `const` are skipped, and `null` follows the null semantics. Missing fields, type and enum errors share one refusal joined with `; ` before `. Вызов:`.

The suggested call SHALL contain only keys declared in the schema's `properties`, `required` or top-level `patternProperties`, keeping their sent values, replacing a wrongly typed value with `"<name>"` and adding `"<name>"` for each missing required field. Sent keys outside those declarations MUST be omitted from the call and listed on a separate line `неизвестные для этой схемы ключи (не в properties): <names>`; when `additionalProperties` is `false` the line ends with `. additionalProperties: false — апстрим их отклонит`, when `true` with `. схема их не объявляет, но в апстрим они уйдут как есть (additionalProperties: true)`, and when absent with `. схема их не объявляет, но в апстрим они уйдут как есть`. Unknown keys alone MUST fail preflight on a flat schema that declares `properties` and does not accept extra keys: `additionalProperties: false`, or `additionalProperties` absent on a schema without unresolvable constructs (`if`/`then`/`else`, `dependentSchemas`, `dependencies`, `$defs`/`definitions`/`$ref`/`$dynamicRef`, `not`, `unevaluatedProperties`/`unevaluatedItems` in the schema or its subschemas); the refusal is `неизвестные параметры (схема запрещает additionalProperties)` for explicit `false` and `неизвестные параметры: схема перечисляет только properties` when absent, before `. Вызов:`, with the unknown key kept out of the example and `{}` passing when `required` is empty. A schema with no `properties`, a boolean `additionalProperties: true` or non-boolean `additionalProperties`, or one of those unresolvable constructs is open: unrelated extra keys pass through. In open schemas an exact case/`_`/`-` typo of one declared property MUST be refused with `неизвестный параметр "<u>": возможно, имелся в виду "<p>" (отличается только регистром или знаками _/-)` and a `<p>` placeholder; ambiguous normalized names and schemas without `properties` are not refused. Names are checked against `properties`, `required` and top-level `patternProperties`: a key matching a top-level pattern is declared and stays in the suggested call (not listed as unknown) even under `additionalProperties: false`, only the key name is matched (values, required keys inside patterns and nested objects are not checked), and a malformed `patternProperties` disables the unknown-key refusal. Parameters are decoded with `json.Number` (trailing JSON rejected), so the suggested call keeps integers above 2^53 exact.

Preflight runs in `invoke_command`, in nested `invoke_command` when a descriptor is available (`LockPath` non-empty and the nested descriptor was read), and in `invoke_many` entries (both local and nested). A refused call MUST NOT invoke the upstream tool or send its arguments to the upstream; reading an uncached or quarantined tool catalog first may open a downstream session. Refusal text is scrubbed with the server's secrets (the whole set's secrets for `invoke_many` entries and nested-path errors). In `invoke_many` a preflight refusal becomes that entry's `ok: false` and masked `error` while the other entries still run; the batch is `isError: true` only when every entry failed.

#### Scenario: Missing required fields

- **WHEN** a cached tool declares `required: ["query", "libraryName"]` and the call omits both
- **THEN** the result is an `isError: true` refusal naming both fields at once and printing `Вызов:` with `<query>` and `<libraryName>` placeholders, and no downstream session is opened for the call

#### Scenario: Composite schema

- **WHEN** the tool's input schema has `anyOf`, `oneOf` or `allOf` on top, or the tool is unknown to the cache
- **THEN** preflight does not read top-level `required`, skips the unknown-key and typo checks (including `additionalProperties: false`), and does not refuse the call for missing fields, while a wrong-typed top-level `properties` value is still checked; otherwise it goes through and the downstream decides

#### Scenario: Unknown key under additionalProperties false

- **WHEN** the schema sets `additionalProperties: false` and the call sends a key outside `properties`/`required` with no missing or wrong-typed field
- **THEN** the call is refused before dialing with `неизвестные параметры (схема запрещает additionalProperties)` before `. Вызов:`, the unknown key stays out of the example, and an empty parameter object passes when `required` is empty

#### Scenario: Typo of a declared property in an open schema

- **WHEN** an open schema declares `projectPath` and the call sends `project_path`, while `configPath` beside `config` is also sent
- **THEN** `project_path` is refused with the typo hint and the `<projectPath>` placeholder, while `configPath` passes through to the upstream unchanged

#### Scenario: const null accepts only null

- **WHEN** a required property declares `const: null` and receives `null` or another value
- **THEN** `null` is accepted as present and passed to the upstream, while another value is refused before dialing with `параметр "<name>" ожидался null (const:null), получен <kind>`

#### Scenario: Nullable null is not missing

- **WHEN** a required property declares `type: ["string", "null"]` or an `enum` containing JSON `null` and receives `null`, or a required property declares `enum: ["null"]` (a string) and receives JSON `null`
- **THEN** in the first case the value is accepted and passed to the upstream; in the second case JSON `null` is refused as missing because the string `"null"` does not allow JSON null

#### Scenario: Wrong top-level type uses placeholder

- **WHEN** a cached schema declares `breakpoints` with `type: "string"` and the call sends `breakpoints` as an array with another valid argument, and also sends an undeclared key
- **THEN** the call is refused before dialing with `неверный тип параметров` and the `JSON.stringify(...)` hint; in `Вызов:` `breakpoints` is `"<breakpoints>"`, the valid argument is kept unchanged, and the undeclared key is omitted and listed with the `additionalProperties` verdict

#### Scenario: Preflight in invoke_many

- **WHEN** one element of an `invoke_many` batch fails preflight and another is valid
- **THEN** the failed element gets `ok: false` with a masked `error` and no upstream call, the valid element still runs, and the batch itself stays `isError: false`

### Requirement: Four concurrent calls per downstream

A downstream SHALL take at most four concurrent calls, shared between
`invoke_command` and `invoke_many`. A fifth call's wait for a free slot MUST
count against the call's own limit (`timeoutMs` or the set's `requestTimeout`);
when neither is set, the wait MUST still be bounded by a finite default of 30 s
while the call itself stays unlimited once started. When the limit runs out
while queued, the call MUST NOT be sent and the error names the queue.

#### Scenario: Slot exhaustion

- **WHEN** four calls to one server are in flight and a fifth call's own deadline expires while it waits for a slot
- **THEN** the result is `isError: true` with `нет свободного слота для <server>/<tool>: …`, the call was never sent, and the in-flight calls are unaffected

#### Scenario: Unbounded call still has a bounded slot wait

- **WHEN** `requestTimeout` is `0`, the call carries no `timeoutMs`, and four slots are busy
- **THEN** the call waits at most the default 30 s for a slot, then fails naming the queue with `context deadline exceeded`; once it gets a slot it runs without a call limit

### Requirement: Policy gate before connect

Permissions SHALL be checked before the downstream is connected. A denial MUST
be a tool result with `isError: true`, text
`🚫 Blocked by mcprig policy: <message>` and `_meta.lazyMcpPolicy: "blocked"`.
Resolution order SHALL be server rules, global rules, server default, global
default, implicit allow — the first non-empty level wins, and within a level
the last matching rule wins.

#### Scenario: Deny rule

- **WHEN** a matching `deny` rule refuses a call
- **THEN** the result carries `isError: true`, the `🚫 Blocked by mcprig policy: ` text with the rule's message and `_meta.lazyMcpPolicy: "blocked"`, no downstream connection is opened, and the denied name is hidden from `list_commands`, `describe_commands` (moved to `missing`) and `search_tools`

#### Scenario: Last match wins

- **WHEN** two rules at the same level match a command, an earlier `deny` and a later `allow`
- **THEN** the later rule decides and the call proceeds

### Requirement: Descriptor quarantine

The proxy SHALL hash a tool descriptor — exactly `name`, `description`,
`inputSchema`, `outputSchema`, `annotations` — as sha256 over the canonical
`json.Marshal` record, auto-approve the first sighting in
`<dataDir>/sets/<id>/tools.lock.json`, and refuse a changed descriptor before
the downstream with `_meta.lazyMcpPolicy: "quarantine"`. The record SHALL hold
one entry per server × tool pair, and a listing of a server's catalog MUST mark
the entries of tools that catalog no longer lists `stale`, keeping their
approval and any pending change (nested `<set>/<child>/<tool>` keys stay with
the inner level); the panel MUST hide stale records, so the record, the panel's
count and `list_servers` describe the same live catalog, and a returning tool is
live again with its quarantine intact. An unparsable
lock MUST refuse every call and MUST make `list_commands` and `describe_commands` (and
`search_tools` final hits) mark every tool of the server `changed`; a missing file is a normal start that auto-approves first
sightings and logs a warning that the record is gone. Quarantine marking is
consistent across `list_commands`, `search_tools` and `describe_commands`:
raw descriptor before scrubbing, nested paths carry no `changed` with a healthy
lock, and an unreadable lock marks every final hit (nested included in search). A quarantine write that
was renamed into place but failed its directory fsync MUST log a warning and
count as written, not refuse the call. Every wait on the inter-process
`tools.lock.json`/`skills.lock.json` lock MUST be bounded by the smaller of the
call/request deadline and 10 s; an expired wait MUST refuse the call or approval
instead of proceeding without the lock, the skills-lock wait MUST NOT hold the
in-process lock mutex, and an aborted quarantine check MUST NOT return a silent
success.

#### Scenario: Changed descriptor

- **WHEN** a tool's descriptor differs from the approved hash
- **THEN** the call is refused with `isError: true` and `_meta.lazyMcpPolicy: "quarantine"`, naming the approved and current short hashes and asking for an operator in the panel or the host owner with no shell command (`q-quar-text`; the panel and CLI keep the `mcprig approve` command), while neighbouring tools on the same server keep working; a first sighting is instead approved with `approvedBy: "auto"` and the call goes through

#### Scenario: Unparsable lock

- **WHEN** `tools.lock.json` does not parse
- **THEN** the file is left untouched, every call is refused, and `list_commands` marks every tool of the server `changed` until it is repaired or removed

#### Scenario: A tool leaves the catalog

- **WHEN** a server's live catalog no longer lists a tool that has a record
- **THEN** the record is marked stale and hidden from the panel while its approval and pending change stay, nested-path records and records of other servers are untouched, and a tool that returns with a changed descriptor is quarantined, not auto-approved

### Requirement: Catalog requests and detail levels

`list_commands` SHALL take exactly one of `server` or `servers`; both or
neither MUST be refused, and it alone accepts `prefix` and `detail`. `prefix`
SHALL keep only names starting with it, case-insensitively, from the cached
catalog. `detail` SHALL be one of `names`, `brief`, `signatures` or `full`;
`namesOnly` is its deprecated alias and loses to `detail`. Its advertised
`InputSchema` SHALL be flat (no top-level `anyOf`/`oneOf`/`allOf` and no
`required`), with `server`/`servers` validated at runtime. Entry-shaped
answers (omitted/default, `brief`, `full`) SHALL always carry an `annotations`
key holding the upstream `ToolAnnotations` object (scrubbed, `title` included)
or `null` when the upstream sent none; `names` and `signatures` return string
arrays, and `brief` returns entries with the first description line cut at 80
characters and `annotations`. Only an explicit `detail:"full"` (and not lowered
by `MCPRIG_LIST_DETAIL_MAX`) SHALL add `inputSchema`; omitted/default returns
compact entries without it, and a nested path never carries `inputSchema`.
Nested annotations travel through nested catalogs and are scrubbed. `refresh`,
accepted by both catalog tools, drops the cache at most once every five seconds
per caller and server. `list_commands` with a top-level set in `server`, `depth`
below 2 and no chain errors SHALL add `_meta.chain` `{"servers": [...],
"address": "<set>/<server>"}` naming the set's enabled children; `servers`,
`depth: 2` and chain errors MUST NOT add `_meta.chain` (chain errors go to
`_meta.chainError`).

#### Scenario: Server and servers together

- **WHEN** `list_commands` carries both `server` and `servers`
- **THEN** the result is `isError: true` with `укажите server или servers, но не оба`

#### Scenario: Names detail

- **WHEN** `list_commands` is called with `{"server":"echo","detail":"names"}`
- **THEN** the answer is an array of tool-name strings with no descriptions

#### Scenario: Annotations and schema detail

- **WHEN** `list_commands` is called without `detail`, with `detail: "brief"`, and with explicit `detail: "full"` against a server declaring annotations
- **THEN** all three carry `annotations` (an object or `null` when none was sent), `brief` returns entries with the first description line and `annotations`, and only explicit `full` (not lowered by `MCPRIG_LIST_DETAIL_MAX`) includes `inputSchema`; a nested path never includes `inputSchema`

#### Scenario: Refresh inside the window

- **WHEN** the same caller asks `refresh: true` twice within five seconds for one server
- **THEN** the second answer comes from the cache, is not an error, and carries `_meta.refreshDeferred` naming that server

#### Scenario: Catalog refresh resets the search cache

- **WHEN** `refresh: true` is passed to `list_commands` for any address or to `describe_commands` for a non-nested server or set, versus `describe_commands` on a nested path
- **THEN** `list_commands` resets the `search_tools` catalog cache for any address, `describe_commands` resets it only for a non-nested server or set, and a nested `describe_commands` does not reset it

### Requirement: Catalog caps and partial failure

Catalog answers (`list_commands`, `describe_commands`, `list_resources`,
`list_prompts`) MUST have no default byte cap: without `maxBytes` or with `0`
the whole catalog is returned. An explicit `maxBytes` up to 1048576 MUST cut
the answer and name the full one in the dump marker. `list_commands` with
`servers` MUST turn one failed server into `{"error": …}` without hiding the
others; the call itself fails only when every requested server failed.

#### Scenario: No cap by default

- **WHEN** a catalog of 200 KB is requested without `maxBytes`
- **THEN** the whole catalog is returned and no dump is written

#### Scenario: One failed server keeps the rest

- **WHEN** `servers` names a live server and an unknown one
- **THEN** the live server's catalog is returned and the unknown entry is `{"error": …}` without `isError`

#### Scenario: Explicit cap writes a dump

- **WHEN** a catalog larger than `maxBytes` is requested with `maxBytes: 4096`
- **THEN** the answer is cut at the cap and the marker names the full answer

### Requirement: Catalog pagination

A catalog read MUST follow `nextCursor` until the server stops returning one.
A server that still returns a cursor after 20 pages MUST be an error —
`каталог сервера: больше 20 страниц tools/list — каталог неполон` — and the
partial list MUST NOT be returned or cached as complete. It MUST NOT loop on a
server that keeps handing out cursors.

#### Scenario: A looping cursor is an error

- **WHEN** a server returns a non-empty cursor on every page
- **THEN** the proxy stops after 20 pages and returns the incomplete-catalog error instead of a partial success

#### Scenario: Catalog detail and explicit cap shape

- **WHEN** `list_commands` returns `brief` or `signatures` entries, or is cut by an explicit `maxBytes`
- **THEN** `brief` cuts the first description line to at most 80 runes at a word boundary with no ellipsis, `signatures` lists required parameters only (optional ones are omitted; read them with `describe_commands`), and an explicit `maxBytes` cut is plain text with the `[обрезано: …]` marker (a string, not valid JSON)

### Requirement: describe_commands forms

`server` SHALL be required, and top-level keys other than `server`,
`command_names`, `refresh` and `maxBytes` MUST be refused before any dial. With
`command_names`, `describe_commands` MUST return each named tool's full
`inputSchema` (and `outputSchema` when declared, `annotations` when declared,
secret-scrubbed) and MUST always include `missing`, listing every requested
name absent from the visible catalog (unknown, or hidden by policy or profile)
without failing the call; an existing tool without a schema is NOT missing and
stays in `commands` with `inputSchema` omitted. `missing` keeps request order,
duplicates and empty names, and a nested path also adds names the inner set
could not describe; when all names are missing the answer is `commands: []`
with `missing`; named entries also carry `changed: true` for a local raw
descriptor hash differing from `tools.lock.json` (or an unreadable lock; omitted
when unchanged, nested paths never set it). Without names it MUST return the
listing form with `server`, `name`, `command`, `description`, `changed` when
the approved descriptor moved, with `annotations` always present as an object or
`null`, and a `note`; schemas are not read in this form, so no `inputSchema` is
returned. A server with more
than 50 tools MUST get the first 50 with a note pointing at `search_tools` or
`command_names`.

#### Scenario: Unknown name is listed as missing

- **WHEN** `command_names` names one real tool with a schema, one existing tool without a schema and one unknown tool
- **THEN** both existing tools are returned (the schema-less one without `inputSchema`), `missing` holds only the unknown name, and the call is not an error

#### Scenario: Overview omits schemas

- **WHEN** `describe_commands` is called without `command_names`
- **THEN** each entry carries `annotations` (object or `null`) and no `inputSchema`, and schemas are not read

#### Scenario: A large catalog is cut at fifty

- **WHEN** a server exposes 51 tools and `describe_commands` is called without names
- **THEN** the listing carries the first 50 and a `note` that points at `search_tools` or `command_names`

### Requirement: invoke_command input contract

`invoke_command` SHALL accept top-level keys `server`, `command_name` (alias `command`), `parameters`, `maxBytes`, `timeoutMs` and `envelope`; any other top-level key MUST be refused before execution with the allowed list and the hint that downstream arguments belong in `parameters`. The advertised `InputSchema` MUST be a flat object (`type: "object"`, all seven properties, `required: ["server"]`, no top-level `anyOf`/`oneOf`/`allOf`); `command_name` and `command` are optional in the schema and the runtime MUST require one of them (or both equal), refusing a missing pair or differing values with `укажите command_name (или command)` before any upstream call. `list_commands` has no `required` and no combinator either, and `invoke_many.calls.items` is a flat object with `required: ["server"]` and no `envelope`/`maxBytes`.

`parameters` is an optional plain JSON object; absent, `null` and `""` mean `{}`, and any other non-object value (including a JSON-encoded string of an object on raw MCP) is refused as `invalid_args` with `parameters: ожидался объект`. `maxBytes` defaults to 32768 (`0` means the default), accepts 256 to 1048576, and refuses negative, positive below 256 (`maxBytes: минимум 256 байт; 0 = по умолчанию (каталоги — без лимита)`) or larger (`maxBytes: допустимо не больше 1048576 байт`) values; it bounds the compact JSON of `structuredContent` when present (or the returned text including the marker for a text-only result), while catalog tools have no default cap. With a positive `maxBytes` and an HTTP set (`ToolOutURL`) or a local client (stdio/loopback, whose marker carries the absolute dump path), when the worst-case text spill marker (full cut counts, auth hint/`?t=` token and ref, or the local path plus token) cannot fit `maxBytes`, `invoke_command` MUST refuse locally before any upstream call with `maxBytes: URL выгрузки не помещается в лимит <N> байт (нужно минимум <M>); увеличьте maxBytes; вызов не отправлен` (or `путь выгрузки` for a local path) (`isError: true` / `ok: false` with envelope), no upstream call and no dump; `invoke_many` MUST conservatively refuse every element the same way before any upstream call, since the URL/path and limit are shared and result sizes are unknown before the calls. `timeoutMs` is 1000 to 600000; `0` or absent uses the set's `requestTimeout`, and an out-of-range value MUST be refused before anything runs with `timeoutMs: допустимо от 1000 до 600000 мс`.

`timeoutMs`, `requestTimeout` and a sandbox's shorter `timeoutSec` become the call context deadline passed to the downstream; the same budget bounds the whole call, preparation included: `resolveServer` (including the root's catalog or `list_servers` for `<set>/<server>` paths), catalog/quarantine reads, nested `describe_commands`, preflight, rate limit and slot wait, not only `tools/call`; early validation (`strictArgs`, input length limits, `maxBytes`/`timeoutMs`) runs before the budget starts. Exhausting the budget during preparation returns the timeout text (an ordinary `ok: false` envelope with `envelope: true`) and sends no target `tools/call`; only the call's own deadline decides a timeout (a foreign `DeadlineExceeded` keeps its original text), and a client `context.Canceled` before the call starts is not recorded or retried. On expiry the SDK sends `notifications/cancelled` and stops waiting. Once a call has started, a client disconnect or cancellation of the HTTP request MUST NOT abort it (the call context is detached from the client context while keeping its own deadline). When the call's own deadline expires, the transport drops, or the sandbox limit expires, the proxy MUST drop the cached session (`dropSessionIf`, only if it is still the same session), which interrupts parallel calls sharing that server's one session; for stdio the old process group is closed (about 3 s grace, then `SIGTERM` up to 1 s, then `SIGKILL` in the background) and the next call starts a fresh process. Timeout text names the limit, server and tool (`таймаут вызова <N> мс: <server>/<command> не ответил: <cause>`); a sandbox timeout returns `<server>: таймаут <duration> (песочница)`. A nested path receives the remaining outer time as its `timeoutMs` (rounded up plus at most 100 ms slack, capped at 600000 ms) and the smaller limit wins; the answer's `_meta.timeoutMs` is the outer limit. A real timeout and a pre-call `timeout` or `slot_timeout` refusal (when a limit applies) carry `_meta.timeoutMs`; other pre-call refusals carry no `_meta`. Validation, preflight and policy refusals do not start a call and do not drop the session; a call already sent to the upstream that ends on its deadline drops the shared session even when preparation consumed most of the budget.

The call is repeated only when the request provably never reached the upstream (failed dial or short transport write): the proxy drops the session, waits 250 ms and repeats once on a fresh session. A break after sending (`ErrConnectionClosed`, `io.EOF`, reset on read) and a net timeout are not retried; a downstream `isError` is not retried.

#### Scenario: Extra top-level key

- **WHEN** a call carries `path` beside `server` and `command_name`
- **THEN** the result is `isError: true` with `лишние ключи: path — допустимые: server, command_name, command, parameters, maxBytes, timeoutMs, envelope; аргументы инструмента кладутся в parameters`, and the downstream is not called

#### Scenario: Command name is checked at runtime

- **WHEN** `invoke_command` is called with only `server`, or with `command_name` and `command` holding different values
- **THEN** the flat schema lets the call reach the handler, which returns `isError: true` with `укажите command_name (или command)` and no dial or upstream call occurs

#### Scenario: Timeout out of range

- **WHEN** `timeoutMs` is `999` or `600001`
- **THEN** the result is `isError: true` with `timeoutMs: допустимо от 1000 до 600000 мс` and nothing runs

#### Scenario: Nested path keeps the remainder

- **WHEN** an outer call with `timeoutMs: 5000` reaches a nested set after four seconds
- **THEN** the inner set receives only the remaining time as its `timeoutMs`, and the answer's `_meta.timeoutMs` is the outer limit

#### Scenario: Client disconnect does not cancel a started call

- **WHEN** the HTTP client disconnects after the downstream call has started
- **THEN** the call keeps running until its own deadline, and its outcome is recorded

#### Scenario: Deadline drops the shared session

- **WHEN** a call reaches its own deadline or a sandbox timeout expires
- **THEN** the server's cached session is dropped for all parallel calls on that server and the next call opens a fresh session


### Requirement: Unified invoke result and envelope

Without an envelope, `invoke_command` returns the standard MCP result (`content`, optional `structuredContent`, `isError`, `_meta`) as-is: `structuredContent` is not unwrapped (a FastMCP `{"result": "<string>"}` wrapper stays), a single text block is still `content`, and `_meta` (policy/quarantine markers, `_meta.timeoutMs`) is preserved. The unified unpacked form (`truncatedValue`) used by `invoke_many.result` is: when `StructuredContent` is non-nil AND at least one non-text `Content` block survived the cap, the whole `CallToolResult` (structuredContent, surviving content blocks, isError, `_meta`) whether or not the answer was cut; otherwise the `StructuredContent` object when non-nil (with `_mcprig_truncated` when cut); otherwise a single `TextContent` as a string (including a cut string with the `[обрезано: …]` marker, and the defensive fallback embedding the real spill pointer); otherwise the whole `CallToolResult` (policy/quarantine refusals, answers with zero or several content items, or non-text content without `structuredContent`).

With `envelope: true` (JSON boolean; absent, `null` and `false` mean off; any other type is refused), `invoke_command` MUST return a stable flat envelope as `structuredContent` and the same valid compact JSON as `content[0].text`. A successful envelope has exactly nine base keys: `ok`, `server`, `command`, `ms`, `prepare_ms`, `upstream_ms`, `text`, `data`, `truncated`, plus optional `non_text_blocks: N` and `tool_out`; a failure keeps them and adds `error` (`ok: false`, ten base keys, optional fields kept when present). `content[0]` MUST be the JSON envelope text, and non-text blocks that survived the `maxBytes` cut MUST be preserved after it in `content` in order; `non_text_blocks` counts the original pre-trim upstream blocks, while only blocks kept in the cut result go on the wire — a dropped block stays in the dump/pointer, not in `content`. Without kept non-text blocks `content` MUST remain one text block. `server` echoes the requested server string, `command` the resolved or requested command, `ms` is total elapsed milliseconds (`>= 0`), `prepare_ms` the time before the downstream attempt (or until an early refusal), and `upstream_ms` the downstream attempt itself — `callWithRetry` (dial, retry, call, masking and stats inside it) or `nestedInvoke` — with `0` when no attempt started; truncation and post-processing are outside it. Optional `tool_out` copies `_meta["mcprig/tool-out"]` when present (text, mixed-fallback and raw-fallback spill cuts); a structured cut carries its pointer only in `_mcprig_truncated.ref`/`.local_path` and sets no `tool_out`.

`text` MUST be all text blocks of `Content` joined with `\n`, present even when `structuredContent` exists, and scrubbed with the whole set's secrets. `error` is, in order, the first non-empty `TextContent` text when `res.IsError`, else `resultMessage(res)`, else the call error text, else `ошибка вызова`, and is scrubbed with the whole set's secrets. `data` is `structuredContent` as-is with one FastMCP unwrap only when the root is a single-key `{"result": "<string>"}` (or the same shape beside the root `_mcprig_truncated` after a structural cut) whose trimmed string starts with `{` or `[` and parses to an object or array; a parsed object gets the root `_mcprig_truncated` copied inside, a parsed array stays a clean array with no marker inside `data` and `truncated: true` from the root marker, and `envelope.text` carries the compact JSON of the cut wrapper; without `structuredContent`, the raw answer text (parsed before any masking) is used when it is a JSON object or array, else `null`. The parsed `data` MUST then be masked with `redact.Structured(data, m.allSecrets())`: strings by the set's secret inventory, non-empty strings under secret key names, JSON numbers whose literal matches a secret literal (same boundaries, equivalent notation such as `1e21`/`1e+21`) becoming the string `"***"` while other numbers stay exact, preserving keys, shape and booleans and keeping `_mcprig_truncated` inside `data`. JSON text and the FastMCP wrapper MUST be decoded with `json.Number` (a trailing second JSON value rejects the text as data), so integers above 2^53 stay exact. `truncated` is `true` when `text` contains `[обрезано: ` or a root object of `res.StructuredContent`/`data` carries `_mcprig_truncated` (including when only a large text `Content` was cut beside a small fitting `structuredContent` that stays in `data`). With `envelope: true`, `maxBytes` bounds the inner upstream result before the envelope is built; the envelope itself is not cut, so the final JSON in `content[0]` may exceed `maxBytes` by wrapper fields and escaping (roughly 2x at a small cap): `maxBytes` is not a limit on the whole wire response when the envelope is on. `IsError` and `Meta` (including policy/quarantine markers and `_meta.timeoutMs`) MUST be preserved; an upstream `isError: true` returns `isError: true` with `ok: false` and an envelope. If `data` cannot be marshalled, `data` falls back to `text`, and if that still fails the plain error text result is returned with preserved `IsError`/`Meta`.

Before the deferred envelope is installed (`strictArgs` failures — unknown or wrongly typed top-level keys, malformed JSON — and a non-boolean `envelope`) the refusal is a bare `isError: true` result with `StructuredContent` nil and no envelope. A spill-write failure after a completed upstream call MUST NOT turn the call into a protocol error or discard the upstream outcome: it keeps the upstream `IsError` (or `ok: true` on success) with a bounded preview and the marker `\n[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]`, `truncated: true`, no `tool_out` and no dump, and never advises repeating the call. Only an internal failure that produces no `CallToolResult` (`res == nil`) surfaces as an MCP protocol error with no envelope. Every refusal after the defer is wrapped as `ok: false` with `error` and preserved `IsError: true`: missing/conflicting command name, empty `server`, invalid `maxBytes`/`timeoutMs`, unknown/unloaded server, nested-path refusals, policy/profile/quarantine blocks, preflight, rate limit, no slot, call timeout and upstream `isError: true`.

`envelope` is a top-level `invoke_command` option only: a nested-path call through `invoke_command` is wrapped and echoes the requested address and tool, but `envelope` is never forwarded into internal calls or `invoke_many` entries; inside `invoke_many.calls[i]` it is an unknown key and rejects the whole batch before execution (0 upstream calls). Documented fail-closed boundaries of secret masking: a userinfo password shorter than 4 characters masks the whole URL, and a `?token=...` query parameter masks its value.

#### Scenario: Envelope success shape

- **WHEN** `invoke_command` is called with `envelope: true` and the tool succeeds
- **THEN** `structuredContent` is an object with exactly `ok`, `server`, `command`, `ms`, `prepare_ms`, `upstream_ms`, `text`, `data`, `truncated`, and `content[0].text` is the same compact JSON with `ok: true`

#### Scenario: Envelope failure preserves error and meta

- **WHEN** an envelope call is refused by policy/quarantine or the upstream returns `isError: true`
- **THEN** the result keeps `IsError: true` and `_meta`, and both `structuredContent` and `content[0].text` carry `ok: false` with `error`, `text` and `truncated`

#### Scenario: Envelope type error is bare

- **WHEN** `invoke_command` is called with `envelope: "yes"`
- **THEN** the refusal has `isError: true`, ordinary error text and no envelope in `structuredContent`

#### Scenario: Nil result surfaces as a protocol error

- **WHEN** an internal failure leaves `invoke_command` without a result (`res == nil, err != nil`)
- **THEN** the handler returns `(nil, err)` to the MCP server and the client receives an MCP protocol error with no `CallToolResult` and no envelope

#### Scenario: Spill write failure keeps the upstream outcome

- **WHEN** the upstream call succeeded (or returned `isError: true`) but writing the full-answer dump fails afterwards
- **THEN** `invoke_command` returns a bounded preview with `[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]`, preserves the upstream `isError`/`ok` and `truncated: true`, creates no dump and no `tool_out`, and never asks to repeat the call

#### Scenario: Data parses before masking

- **WHEN** `structuredContent` is `{"result": "{\"token\": \"<secret>\"}"}` or text contains a JSON object with a secret value
- **THEN** `data` is the parsed object after one FastMCP unwrap or JSON parse, then its string values are masked; keys, types and `_mcprig_truncated` stay intact

#### Scenario: Envelope preserves non-text blocks

- **WHEN** an upstream success returns one image block and no `structuredContent` and `envelope: true` is used
- **THEN** `content[0]` is the JSON envelope with `non_text_blocks: 1`, the image block follows it in `content`, and `ok: true` is not an empty success

#### Scenario: Envelope inside invoke_many rejects the batch

- **WHEN** an `invoke_many` entry carries `"envelope": true`
- **THEN** the whole batch is `isError: true` with `calls[i]: лишние ключи: envelope …`, 0 upstream calls run, and no envelope is returned for any entry

### Requirement: invoke_many batch

`invoke_many` SHALL accept top-level `calls` (required, 1 to 8 entries) and `maxBytes` (optional, same default 32768 and limits as `invoke_command`), refusing an empty or larger batch with `calls: нужен хотя бы один вызов` / `calls: допустимо не больше 8 вызовов`. Each call object MUST carry exactly `server`, `command_name` (alias `command`), `parameters` and `timeoutMs`, with `server` required and one of `command_name`/`command` required (both only if equal). Every entry MUST be validated before any goroutine or upstream call starts: an object with any extra key (including `envelope` or `maxBytes`) rejects the whole batch before execution with 0 upstream calls (`calls[i]: лишние ключи: <keys>. Допустимые: server, command_name, command, parameters, timeoutMs. Аргументы кладутся в parameters`); a missing `server` gives `calls[i]: укажите server`, a missing/conflicting command name gives `calls[i]: укажите command_name (или command)`, and type, `parameters` or `timeoutMs` errors are prefixed `calls[i]: `. No partial batch may start on a validation failure.

The answer MUST be an array in `calls` order with one entry per call: `{ok, server, command_name, result, error?, ms, timeout_ms?}`. `result` is always present (`null` when the call produced no answer; `""` for an empty answer) and uses the unified unpacked form: the whole `CallToolResult` when `structuredContent` is present with at least one surviving non-text `Content` block (cut or uncut); otherwise the `StructuredContent` object as-is (or the shortened object with `_mcprig_truncated`), a single text item as a string (including the marker-bearing cut string with an embedded real pointer on defensive fallback), or the whole `CallToolResult` for policy/quarantine refusals, zero/multiple content items or non-text content without `structuredContent`; a FastMCP `{"result": "<json>"}` wrapper is not unwrapped here. Policy and quarantine refusals keep their result object plus `error` (their message). Preflight, validation, unknown server/tool, server problem, rate limit, timeout, slot-queue failure, and upstream `isError: true` set that entry `ok: false` with a masked `error`, `result: null` and no upstream call for locally refused entries. A spill-write failure after an entry's upstream answered keeps that entry's upstream status (e.g. `ok: true` on success), a bounded preview with `[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]` as `result`, no `error`, and no dump; an entry's `maxBytes` precheck refusal before its call stays `ok: false` with the `maxBytes`/URL-or-path/`вызов не отправлен` text. After all entries finish, every failed entry's `error` MUST be masked again with the whole set's secrets. Each entry runs preflight as in `invoke_command`; a preflight refusal becomes that entry's `ok: false` while the other entries continue.

A batch shares the per-server four-slot limit and one cached session per server (at most 8 calls run in total). A call's own `timeoutMs` MUST bound its whole entry — path resolution (`resolveServer`, including the root's catalog/`list_servers`), preparation and `resolveServer` included — as well as its wait for a slot and the call itself; when the limit runs out while queued, the entry is refused with `нет свободного слота у сервера <server> (лимит <N>): ждали <duration>, вызов не отправлен: <cause>` and is never sent. Without `timeoutMs` and `requestTimeout`, a call has no limit once started but its slot wait is still bounded by the default 30 s. The batch budget is the set `requestTimeout`, raised to the largest call `timeoutMs`; when `requestTimeout` is `0`, there is no shared batch deadline so a neighbor's limit cannot cut a call with no `timeoutMs`. The batch `_meta.timeoutMs` is emitted only when `requestTimeout > 0`; an entry's `timeout_ms` is emitted only when a limit applies to it. Because a server has one shared session, a too-small `timeoutMs` on one parallel call can expire and drop the session for sibling calls to the same server; on deadline expiry, transport drop or sandbox timeout the shared session is dropped as in `invoke_command`.

When every entry failed (and there is at least one), the batch result MUST carry `isError: true`; a partial failure with at least one success is ordinary data (`isError: false`) with `ok: false` on the failed entries. `maxBytes` caps each returned answer, not their sum; the whole batch output is additionally capped at 1048576 bytes (1 MiB). An over-cap fan-out MUST stay a valid JSON array in `content[0].text` with every element's `ok`, `server`, `command_name`, `ms` and `error` status preserved: the largest element `result` (then `error`) is dumped to tool-out per element and replaced on the wire with a bounded marker (a full marker with spill link, degrading to a short pointer plus `?t=` token, then to an honest no-pointer notice when even that cannot fit; a failed dump write never turns the batch into a tool error), and downstream calls are never repeated. A cut error value keeps `ok: false` and the error text — no `ok: true` element may carry error text under its `result`.

#### Scenario: Nine calls are refused

- **WHEN** `calls` holds nine entries, or no entries
- **THEN** the whole request is `isError: true` with `calls: допустимо не больше 8 вызовов` (or `calls: нужен хотя бы один вызов`), and none of them runs

#### Scenario: Order is preserved

- **WHEN** a later call completes before an earlier one
- **THEN** the answer still has one entry per call in `calls` order

#### Scenario: No free slot in the batch

- **WHEN** a batched call waits out its limit behind four in-flight calls to the same server
- **THEN** its entry is `ok: false` with `result: null` and the queue named (`нет свободного слота у сервера …`), and the other entries are unaffected

#### Scenario: An empty answer is not a missing one

- **WHEN** a successful call's tool answers with an empty string
- **THEN** its entry carries `"result": ""`, while a call that produced no answer carries `"result": null`

#### Scenario: Preflight failure is entry-local

- **WHEN** one entry omits a required argument of a cached tool and another entry is valid
- **THEN** the first is `ok: false` with a masked `error` and no upstream call, the second still runs, and the batch is `isError: false`

#### Scenario: All failed is an error, partial failure is data

- **WHEN** every entry fails (for reasons other than policy/quarantine result objects)
- **THEN** the batch result has `isError: true`; when at least one entry succeeds, the batch result has `isError: false` with `ok: false` on the failed entries

#### Scenario: Validation rejects the whole batch before start

- **WHEN** any entry carries `envelope`, `maxBytes`, a missing body or a conflicting `command_name`/`command`
- **THEN** the whole request is `isError: true` with `calls[i]: …`, and 0 upstream calls are made

#### Scenario: Entry result matches invoke_command

- **WHEN** a structured answer is cut at `maxBytes` in `invoke_many` and in `invoke_command`
- **THEN** `result` and `invoke_command`'s unpacked value agree (the shortened `StructuredContent` object with `_mcprig_truncated`, or one marker-bearing text string)

### Requirement: Resources and prompts exposure

`list_resources`, `read_resource`, `list_prompts` and `get_prompt` SHALL reach a downstream's resources and prompts only when that server's `expose` names `resources` or `prompts`; a server without the entry MUST be absent from a listing, and a read or prompt against a missing surface MUST be refused with an `isError: true` result. `list_resources`/`list_prompts` take optional `server` and `maxBytes` (no default cap, `0` or absent means no cap, 256..1048576) and return only resources of downstream servers that expose `resources`; the proxy's own `skill://` resources (served by protocol `resources/list` and the `skills/list` extension) are never included. Without `server` they aggregate an object keyed by server over usable servers that expose that surface, each working server's value is an array (`[]` when empty), a failed server's value is `{"error": "…"}` (masked), all-failed adds top-level `_errors` without setting `isError`, and when no server exposes the surface the answer is `{"resources": []}` / `{"prompts": []}` (valid JSON, not `{}`); the empty `list_resources` aggregate also carries a `hint` string naming `skills/list`, protocol `resources/list` and `read_resource` with a `skill://` URI (non-empty answers carry no `hint`), and a server whose skills come only from `skillsDir` counts as skill-available in skill-read error hints. With `server` (an exact name, no nested paths) the answer is a flat array (`[]` when empty); unknown/disabled/non-exposing/failing servers are `isError: true`.

A server that does not expose the requested surface MUST be refused with `<server>: сервер не отдаёт <ресурсы|промпты>`; when other usable servers expose that surface (up to five names) the message continues `; <ресурсы|промпты> есть у: a, b — передайте одно из этих имён в server`, otherwise `, и больше в наборе их нет — добавьте "<resources|prompts>" в expose этого сервера`. Access SHALL be checked as `resource:<uri>` and `prompt:<name>` under the usual glob rules and the key's profile; the policy gate runs before the downstream is connected and denials return the blocked result with `_meta.lazyMcpPolicy: "blocked"`.

`read_resource` accepts `server`, `uri` and `maxBytes`; the input schema requires only `uri`, and an own proxy skill URI `skill://mcprig/<name>/SKILL.md` (and its sibling files) is read by `uri` alone without server, `expose` or policy. A nested set's skill `skill://mcprig/<server>/<name>/SKILL.md` is also read by `uri` alone when that server names `skills` in `expose` (or serves `skillsDir`). Missing fields get the distinct texts: both empty — `server и uri обязательны: скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, скилл вложенного набора — skill://mcprig/<server>/<имя>/SKILL.md, downstream-ресурс — по server и uri из list_resources`; `uri` empty — `uri обязателен: передайте uri ресурса, например test://open/one`; `server` empty for a non-skill URI — `server обязателен для downstream-ресурса: передайте server и uri из list_resources; скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, вложенный — skill://mcprig/<server>/<имя>/SKILL.md`. A `skill://` URI with a non-empty `server` MUST be refused before the `expose` check with `для ресурса скилла <uri> параметр server не нужен: вызовите read_resource только с uri (пример: read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})) — серверы апстрима и expose ресурсов здесь не используются`. A downstream/nested read returns `contents[]` (`uri`, `mimeType`, `text` or `blob`) with downstream/nested secrets scrubbed and own skills as stored, capped by `maxBytes` (default 32768, `0` also uses the default, 256..1048576). Listings follow `nextCursor` for at most 20 pages; a repeated cursor or a cursor after 20 pages is an error — `ресурсы: больше 20 страниц resources/list — список неполон` or `промпты: больше 20 страниц prompts/list — список неполон` — instead of a partial catalog. A nil resource, prompt or prompt argument from an upstream MUST become a local server error (`ресурсы: элемент N пуст`, `промпты: элемент N пуст`, `промпты: у <name> аргумент N пуст`) and MUST NOT panic; in an aggregate answer it is that server's `{"error": …}`.

`get_prompt` requires `server` and `name` (exact names, no nested paths; the server must expose prompts), takes an optional flat string-to-string `arguments` map and `maxBytes` (default 32768, `0` also uses the default, 256..1048576), and returns the upstream `GetPromptResult` as JSON `{"description": "…", "messages": [{"role": "…", "content": …}]}` in the result text, scrubbed of the server's secrets. A policy `prompt:<name>` denial is `isError: true` with `_meta.lazyMcpPolicy: "blocked"`.

#### Scenario: Server without expose is absent

- **WHEN** `list_resources` is called without `server` and one server has no `resources` entry
- **THEN** that server does not appear in the keyed answer, and a server with no resources contributes `[]`

#### Scenario: Missing surface names expose

- **WHEN** `read_resource` targets a server that did not expose resources while another server does
- **THEN** the result is `isError: true` with `<server>: сервер не отдаёт ресурсы; ресурсы есть у: <other> — передайте одно из этих имён в server`; when none other exists the text ends `, и больше в наборе их нет — добавьте "resources" в expose этого сервера`

#### Scenario: Permission denial

- **WHEN** a `deny` rule matches `resource:notes://secret/*`
- **THEN** the read is refused before the downstream and the denial is a tool result with `_meta.lazyMcpPolicy: "blocked"`

#### Scenario: Empty listing is a stable array

- **WHEN** no server of the set exposes resources and `list_resources` is called without `server`
- **THEN** the answer is `{"resources": []}` as valid JSON; `list_prompts` answers `{"prompts": []}`

#### Scenario: All listing servers failed

- **WHEN** every server that exposes prompts fails in an aggregate `list_prompts` call
- **THEN** each keyed value is `{"error": "…"}` and `_errors` carries the first masked reason, without setting `isError`

#### Scenario: Own and nested skills are read by URI

- **WHEN** `read_resource` is called with only `skill://mcprig/mcprig-usage/SKILL.md` or a nested `skill://mcprig/<server>/<name>/SKILL.md` for a server exposing `skills`
- **THEN** the content is served without `server`, and a downstream/nested skill is subject to its own `expose`/policy rules

#### Scenario: Get prompt returns JSON

- **WHEN** `get_prompt` is called with `server`, `name` and `arguments`
- **THEN** the result carries the upstream `GetPromptResult` as JSON with `description` and `messages` in the text, scrubbed and capped by `maxBytes`

### Requirement: Downstream secrets are masked

Every `invoke_command`, `invoke_many`, `read_resource` and `get_prompt` answer and error SHALL be scrubbed of the server's secrets with `***`. The wide inventory `Server.Secrets()` selects actual secrets: values under a secret-named `env`/`header` key from 4 characters (`minNamedSecretLen = 4`, secret-name word rules with `AUTH_MODE`/`COOKIE_PATH`-style attributes excluded), `Authorization` scheme forms and scheme words, cookie pairs and values (whole line, each `name=value` pair and each value from 4 characters), credentials from URLs/JDBC/opaque addresses, scheme-less DSNs and `key=value` connection strings, JWT-shaped tokens under benign names and high-entropy random tokens; basic modes, paths, hosts, collection names, public URLs and dictionary words stay readable. Standard cookie attributes (`Path`, `Domain`, `Expires`, `Max-Age`, `SameSite`, `Secure`, `HttpOnly`, `Priority`, `Partitioned`) are NOT secrets and remain readable. URL passwords are masked raw and percent-decoded; a password shorter than 4 characters masks the whole URL and userinfo; secret-named query parameter values (raw and decoded, including `?token=...`) are masked from 4 characters; a UUID in userinfo is masked while a UUID in the path without userinfo stays visible. `secretValue` for manager-resolved `${VAR}`/ref values keeps the 8-character floor. `ExplicitSecrets` is a subset of `Secrets` and repeats the secret-field parsing from 4 characters (including short 4–7-character passwords, `Authorization` forms, cookie pairs and values); it is the admission predicate for skills: a skill whose frontmatter repeats an explicit secret MUST be refused (skipped in the list, rejected on get and copy), never masked, while benign frontmatter stays visible verbatim.

`ScrubSecrets` replaces secrets longest first: values of 8 characters or more anywhere, values of 4–7 characters only as whole tokens with non-ASCII-alphanumeric boundaries; no generic whole-text replacement is used on this proxy path. The walk covers all MCP content types, `structuredContent` at any depth, `ResourceContents` metadata and the result `_meta`: strings are masked by the inventory and non-empty strings under secret key names (`authorization`, `token`, `key`, `secret`, `password`, `passphrase`, `credential` and compounds/plurals) become `***`; map keys, shape and non-string scalar types are preserved; binary blobs are not rewritten. `ResourceLink.URI` and embedded `ResourceContents.URI` MUST be masked by literal and numeric-token boundaries and also inspect decoded URI components — userinfo, path segments, query names and values and fragment. Query decoding MUST apply both standard form semantics (`+` as space) and literal `+` semantics so partially percent-encoded secrets and literal `+` both match. Decoded component text MUST be matched against literal secrets as well as equivalent numeric tokens using the same longest-first rules as `ScrubSecrets` (8+ bytes anywhere, 4–7 bytes only at whole-token boundaries); span collection MUST be linear in the number of matches (no quadratic scan), overlapping decoded spans MUST be unioned, and only matched raw spans replaced (covering encoded literals `%2B`, `%40`, `%2F`, `%3D` in userinfo/path/query/fragment and numeric `1e+21`/`1e%2B21` for `1e21`); non-secret URLs stay byte-for-byte unchanged, while `ResourceLink` name, title, description and MIME type and `ResourceContents.MIMEType` use the JSON-aware text mask; binary blobs stay byte-identical. The server's OAuth `clientSecret` and stored access/refresh tokens MUST be masked as every non-empty value regardless of length, together with up to four recent token generations and previous client secrets after a change, so a call started before a refresh or reload cannot leak an old value; panel probe, browse, prompt, log and pre-check paths mask every non-empty OAuth value too. Proxy-generated error text is scrubbed as well: quarantine and lock-failure messages, per-server `{"error": …}` values of partial `list_commands`/`list_resources`/`list_prompts` answers, `read_resource` and unknown-server errors, nested-path errors, `serverProblem`/`ConfigError` errors in `invoke_command`/`invokeNested`, `invoke_many` entry errors and `list_servers` `error`/`last_error` (the last two with the whole set's secrets). `Server.Secrets()` includes the credentials of `OAuth.RedirectURL` (userinfo password raw and decoded, secret-named query values and the raw/token fallback via `appendURLSecrets`), so a valid loopback redirect URL carrying userinfo or `?token=` is masked too; an invalid `oauth.redirectUrl` has its secrets masked with `ScrubSecrets`/`appendURLSecrets` in the `OAuth.validate` message before it reaches `ConfigError` (host and path stay visible; a password shorter than 4 masks the whole URL). Ordinary answers (bare `TextContent`, FastMCP `result` strings, `invoke_many` entries and proxy error texts) are scrubbed with the whole set's secret inventory, not only the called server's. JSON objects and arrays are parsed with `json.Number` and structurally masked before deciding nothing changed, and plain free text also masks numeric tokens whose normalized value matches the inventory. The `envelope: true` fields `text`, `error` and `data` are masked with the whole set's secrets (`data` through `redact.Structured` after parsing; a JSON number matching the secret inventory becomes the string `"***"`, other numbers stay exact via `json.Number`); the same numeric secret masking applies to `structuredContent`, JSON text and FastMCP wrappers, and envelope non-text blocks are scrubbed with `redact.ContentList` and the whole set's inventory so their metadata/URI text is masked while binary data stays byte-identical. Numeric matching normalizes mantissa and exponent without building powers and bounds literal length and exponent (a huge literal such as `1e100000000` does not cause a power blowup), comparing equivalent notations such as `1e21`/`1e+21` exactly. A secret typed literally into `url` or `command` is not in the inventory; `${VAR}` is required. Documented fail-closed boundaries: a URL password shorter than 4 characters masks the whole URL, and a `?token=` query parameter masks its value.

#### Scenario: Echoed secret is masked

- **WHEN** a downstream tool echoes a secret-named env value of four or more characters, or a general value of nine or more characters
- **THEN** the client receives `***` in its place

#### Scenario: Short non-secret value is left alone

- **WHEN** a configured value of four to seven characters is not under a secret name and appears inside a longer text token
- **THEN** it is not replaced in the answer; under a secret name it is masked only as a whole token

#### Scenario: Cookie attributes stay readable

- **WHEN** a cookie header carries `Path=/`, `Domain=example.test`, `Max-Age=3600`, `SameSite=Lax` or `Secure` beside a cookie pair
- **THEN** the standard attributes remain readable while the cookie pair and the whole cookie line are masked

#### Scenario: Short URL password masks the whole URL

- **WHEN** a server URL contains a userinfo password shorter than 4 characters
- **THEN** the whole URL and userinfo are replaced with `***` instead of exposing any part of the address

#### Scenario: Short OAuth value is masked in place

- **WHEN** a server has a non-empty OAuth `clientSecret` or stored access/refresh token shorter than eight bytes and an answer or error carries it
- **THEN** the client receives `***` in its place, with no generic whole-text replacement

#### Scenario: Bearer scheme stays readable

- **WHEN** a header value is `Bearer abcdefgh` (or `Bearer abc`)
- **THEN** the token is replaced and the answer reads `Bearer ***`, and a short `Bearer abc` masks the full line rather than bare `abc`

#### Scenario: Nested structure is masked

- **WHEN** a downstream answer carries a secret inside a nested object or array, or a non-empty string under `authorization`, `token`, `key`, `secret` or `password`
- **THEN** the client and the `tool-out` dump hold `***` at every depth, with map keys, shape and non-string types unchanged

#### Scenario: OAuth tokens stay masked across refresh and reload

- **WHEN** a call starts before an OAuth token refresh or client-secret reload and returns an old token or secret
- **THEN** the old and the new values are masked as `***` in the answer, counters and dump, and the previous generations (up to four) remain masked after the token is cleared or OAuth is disabled

### Requirement: Server HTTP headers and redirects

For the server's HTTP requests — both the downstream connection and the nested
`/tool-out` fetch — configured `headers` (including `Authorization` and custom
headers) MUST be applied only to the original request and MUST NOT be replayed
on redirect hops. Redirects SHALL be followed only to
the same host and port, at most 10 hops; a downgrade from `https` to `http` MUST
be refused, including after an earlier `http` to `https` upgrade, while `http`
to `https` is allowed.

#### Scenario: Headers are not replayed on a same-host redirect

- **WHEN** a downstream answers `302` to another path on the same host and port
- **THEN** the follow-up request carries no server-configured `Authorization` or custom headers

#### Scenario: Nested dump fetch does not replay headers

- **WHEN** the nested `/tool-out` fetch is redirected to another path on the same host and port
- **THEN** only the original request carries the configured server headers, and the redirect hop carries none of them

#### Scenario: HTTPS downgrade is refused

- **WHEN** a downstream on `https` redirects to `http` on the same host and port
- **THEN** the redirect is refused with an error naming the scheme downgrade

#### Scenario: Same host and port only

- **WHEN** a downstream redirects to another host or another port
- **THEN** the redirect is refused

### Requirement: Answer cap and dump

`invoke_command` and `invoke_many` answers SHALL be capped at `maxBytes`, default 32768 and positive 256..1048576 (`0` means the default; negative, positive below 256 or larger errors); `invoke_many.maxBytes` caps each answer and the whole batch is additionally capped at 1 MiB (1048576 bytes). `read_resource` and `get_prompt` default to 32768; `list_commands`, `describe_commands`, `list_resources` and `list_prompts` have no default cap and apply `maxBytes` only when given (256..1048576). An answer within the cap MUST be returned untouched, with no file and no marker. A cut answer writes a `0600` dump `<16 hex>.txt` with a `0600` `.owner` sidecar holding `<caller fingerprint> <per-dump token>` in a `0700` directory; the dump keeps the full answer.

A `structuredContent` answer is cut by one of three deterministic branches: (1) both compact `structuredContent` and `Content` fit — untouched; (2) compact `structuredContent` fits but `Content` does not — only text is cut (text-only `Content` becomes head plus `[обрезано: …]`, `StructuredContent` stays the original object without `_mcprig_truncated`; non-text `Content` takes the raw fallback with `StructuredContent` nil and the full JSON envelope in the spill file); (3) compact `structuredContent` exceeds `maxBytes` — its full compact JSON is spilled first; if the root is a JSON object and the skeleton (top-level keys with arrays emptied plus metadata) fits, only array lengths shrink to whole-element prefixes while map keys, strings, UUIDs and element values stay byte-for-byte, the root gains `_mcprig_truncated` (`original_bytes`, `returned_items`, `total_items`, `ref`, optional `local_path` for a local client; `ref` is the `/tool-out/...` URL or the local path plus `?t=<token>`, empty for a remote client with no URL), `content[0]` is one `TextContent` with the same valid compact JSON, and a mixed result (see below) keeps small non-text blocks after it; otherwise (skeleton does not fit or root is not an object) the answer falls back to an honest text cut with `StructuredContent` nil and the full compact JSON in the spill file, except that a mixed result keeps the full raw `mcp.CallToolResult` JSON in the spill file and marks the cut. The root `_mcprig_truncated` key is reserved and overwritten if an upstream sent one; nested same-named keys are kept and counted. `IsError` and `_meta` of the original result are preserved and the original result is not mutated.

A mixed `structuredContent` answer that carries non-text `Content` blocks (for example an image beside a large structure) MUST preserve the attachment: the spill file holds the full raw `mcp.CallToolResult` JSON (`content` and `structuredContent`, attachments included) as a plain result with no marker field. Dump type MUST live in service metadata separate from the body: both full raw dump paths — the mixed-result spill and the raw fallback for a small or unsupported `structuredContent` beside non-text `Content` over the limit — MUST write a sidecar file `<name>.raw` (`0600`) containing `call_tool_result_v1`; a text spill MUST NOT have `.raw`. Local nested restore MUST read the kind from that sidecar under the trusted tool-out root, and HTTP `GET /tool-out/<name>` MUST serve it as `X-Mcprig-Dump-Kind: call_tool_result_v1`; restore MUST require that metadata and MUST NOT trust user JSON (ordinary JSON text carrying any marker plus `content`/`structuredContent` stays text and cannot spoof a typed result). Every spill cut — an ordinary text spill, the mixed fallback and the raw fallback — MUST set `_meta["mcprig/tool-out"]` (`original_bytes`, `kept_bytes`, `local_path` only for local clients, `ref` when reachable), and `envelope.tool_out` copies it; a structured cut carries its pointer in `_mcprig_truncated`. If the worst-case marker no longer fits after the call (a defensive fallback), the dump and `_meta["mcprig/tool-out"]` are kept and the marker reads `полный ответ выгружен; указатель не помещается в лимит <maxBytes> — увеличьте maxBytes в следующем вызове; вызов выполнен` without any advice to repeat the call; in an `invoke_many` string element the real pointer from `_meta` is embedded so it stays readable without `_meta`. A positive `maxBytes` with an HTTP URL or local dump path is checked before the upstream call (see invoke_command input contract). A JSON tree nested deeper than 128 levels, or whose structural walk would exceed 262144 path slots (the sum of array/nesting depths before any path-copying collection), MUST skip the structural walk and take the text/raw fallback with the dump written. Cleanup and sweep MUST remove `.raw` with its dump and sweep orphan `.raw` files; `Usage` ignores `.raw`. Non-text blocks share one `maxBytes` budget with `content[0]`: `content[0]` is cut to `maxBytes` minus the encoded non-text blocks, and the blocks are appended after it only when the length of `content[0]`'s JSON plus the encoded blocks is at most `maxBytes` (counted by `non_text_blocks` in an envelope). A block that does not fit, or whose reservation leaves too little budget for a structural skeleton or a minimal cut marker, MUST be absent from the wire and remain intact only in the spill; when the root is a JSON object and its structural skeleton fits the full `maxBytes` but not the attachment-reserved budget, the cut MUST be retried structurally at the full `maxBytes` without attachments, preserving the `StructuredContent` shape; text fallback is used only when the structure cannot fit the full `maxBytes` or the root is not a JSON object. `original_bytes` still reports the original compact `structuredContent` JSON size (the full wrapper size for a FastMCP cut), not the raw dump size. The shared budget applies to a plain structural cut, a FastMCP wrapper and a mixed text-fallback cut. A structural cut of a mixed result marks `_mcprig_truncated` (or the text cut marker when the skeleton does not fit), and nested restore recognises this raw dump by its metadata kind (`call_tool_result_v1`) independent of which blocks survived on the intermediate wire; ordinary JSON text with any marker MUST NOT be treated as an MCP result.

A text-only answer (or a structured answer that fell back to text) MUST stay text: the head is cut on a UTF-8 rune boundary, preferring a word boundary, and ends with `\n[обрезано: <X> из <Y> байт, …]`, where `X` is kept head bytes and `Y` the full original bytes (full compact JSON for the structured fallback); the marker counts toward `maxBytes` whenever it fits, and at a tiny cap only the marker is returned (still valid UTF-8 and possibly over the cap). Cut JSON is never passed off as valid JSON: a fitting structure keeps `structuredContent`, a fallback is plain text with the marker and `StructuredContent` nil.

A FastMCP `{"result": "<json>"}` wrapper over `maxBytes` MUST be cut structurally instead of falling back to a broken text fragment: `StructuredContent` stays `{"result": "<shrunk JSON>", "_mcprig_truncated": {…}}` with valid compact JSON in `result` (longest prefix of untouched elements; inner object arrays shrink while scalar keys stay; one giant element gives `"[]"` and `returned_items: 0`; `original_bytes` is the full wrapper size, `returned_items`/`total_items` count inner array elements; tiny cap or non-JSON keeps the text branch); the full original wrapper is spilled; `content[0].text` is compact `json.Marshal` within `maxBytes`; `invoke_many` and `envelope.data` share the shape. A text cut through a spill MUST also carry `_meta["mcprig/tool-out"]` (`original_bytes`, `kept_bytes`, `local_path` local clients only, `ref` when reachable; the raw fallback carries the same pointer; an inner set's key is stripped on the outer boundary). A nested restore that cannot fetch the inner dump MUST add `note` inside `_mcprig_truncated`, remove the inner `local_path` and `ref`, and use a neutral client marker that never exposes an absolute inner path or token. A nested restore MUST preserve already delivered non-text blocks on every path: a mixed structural cut or mixed text-fallback answer restores both structure and attachments from a raw dump whose metadata kind is `call_tool_result_v1` (a text-fallback dump is restored as that typed `CallToolResult`, not as plain text, even when the intermediate wire had no non-text blocks and an attachment lived only in the inner dump — for example a small `structuredContent` beside an attachment over the inner limit: the inner cut is text, the outer restore returns typed `StructuredContent` plus attachment, and the outer dump has its own kind sidecar), and when the inner dump is unavailable the annotation replaces only the text marker, removing the inner `ref`/`?t=` token and keeping the attachment blocks for the outer scrub and size limit; the outer cut then writes its own dump and kind sidecar (`.raw` / `X-Mcprig-Dump-Kind`).

#### Scenario: Answer within the cap

- **WHEN** an answer is 30 KB and no `maxBytes` is given
- **THEN** it is returned whole and no dump file is created

#### Scenario: Structured cut keeps JSON and shape

- **WHEN** a 200 KB structured answer `{data: {list: [20 objects with 36-character UUIDs]}, message: "…"}` is cut at 32768 bytes
- **THEN** `structuredContent` keeps the same top-level keys `data` and `message` plus `_mcprig_truncated` with `original_bytes`, `returned_items`, `total_items` and `ref`, `data.list` is a shorter prefix of whole unchanged elements (UUIDs and strings intact), and `content[0].text` is the same valid compact JSON

#### Scenario: Skeleton too large falls back to text

- **WHEN** the structured skeleton with emptied arrays and metadata does not fit `maxBytes`, or the root is not a JSON object
- **THEN** the reply is one `TextContent` head plus `[обрезано: …]` with `StructuredContent` nil and the full compact JSON in the spill file

#### Scenario: Raw cut marker

- **WHEN** a non-JSON answer over the cap is cut
- **THEN** it ends with `[обрезано: <seen> из <total> байт, полный ответ — <address>]` (or the local/client-specific variant named in Truncation marker address)

#### Scenario: Small structured content with large text

- **WHEN** compact `structuredContent` fits the cap but a text-only `Content` is larger
- **THEN** `structuredContent` is returned untouched without `_mcprig_truncated` while the text is replaced by a head plus marker and the full text is in the spill file

#### Scenario: Dump files are private

- **WHEN** a cut writes a dump
- **THEN** the dump and `.owner` files are `0600`, the name is sixteen hex characters, and the `.owner` holds the caller fingerprint and per-dump token; a full raw `CallToolResult` dump also has a `0600` `.raw` sidecar containing `call_tool_result_v1`, while a text spill has no `.raw`

#### Scenario: Mixed result shares the maxBytes budget

- **WHEN** a structured or mixed text-fallback answer with a non-text block is cut at `maxBytes`
- **THEN** `content[0]` plus the encoded non-text blocks totals at most `maxBytes` before any JSON envelope wrapper is added (with `envelope: true` the envelope keys, `error`/`tool_out`/`non_text_blocks`, stages and pointer are added on top, so `content[0]` may exceed `maxBytes` by the envelope size); a block that does not fit is absent from the wire and intact in the full raw dump; when the structural skeleton fits the full `maxBytes` but not the reserved budget, the answer keeps `StructuredContent` via a structural cut at full `maxBytes` without attachments; `original_bytes` is the original compact `structuredContent` size (the full wrapper size for a FastMCP wrapper)

#### Scenario: Raw dump kind comes from metadata, not the body

- **WHEN** an inner set drops a large attachment from its intermediate wire (mixed spill or raw fallback for small `structuredContent` + non-text `Content` over the limit) and its full raw dump has a `.raw` sidecar `call_tool_result_v1` (or HTTP `X-Mcprig-Dump-Kind: call_tool_result_v1`)
- **THEN** the outer restore returns the typed result with structure and attachment and its outer dump has its own kind sidecar; the dump JSON is a plain `CallToolResult` with no marker field, and ordinary JSON text carrying any old marker plus `content`/`structuredContent` stays text; the raw fallback, mixed fallback and ordinary text spill all set `_meta["mcprig/tool-out"]` (with `local_path` for a local client), while a structured cut carries only `_mcprig_truncated.ref`/`.local_path`

#### Scenario: Encoded URI literal secret is masked

- **WHEN** a `ResourceLink` or embedded resource URI carries a URL-encoded literal or numeric secret in userinfo, path, query or fragment (`%2B`, `%40`, `%2F`, `%3D`, `1e%2B21`) or a literal `+`/partially encoded secret in query
- **THEN** decoded components are matched with the same literal/numeric rules as `ScrubSecrets` and both query `+` semantics, span collection is linear in matches, overlapping spans are unioned, only matched raw spans become `***`, non-secret URLs stay byte-for-byte, and binary blobs are unchanged

#### Scenario: Nested restore keeps delivered attachments

- **WHEN** a mixed structural cut or mixed text-fallback answer from an inner set is restored by the outer set, with the inner dump accessible or unavailable
- **THEN** already delivered non-text blocks survive (a marker-bearing text-fallback dump restores as a typed result with its attachment, even if the wire had none), an unavailable dump replaces only the text marker with the note and removes the inner `ref`/`?t=` token, and the outer cut's marker names the outer dump

### Requirement: Truncation marker address

A client is local when it is stdio (no peer address), an HTTP connection whose TCP peer is loopback (`127.0.0.0/8`, `::1`) or the string `localhost`, or a same-host connection whose peer IP equals the local address of the accepted socket (`http.LocalAddrContextKey`); only connection addresses count, never `Host` or `X-Forwarded-For`. A local client SHALL receive the absolute spill-file path in `_mcprig_truncated.local_path` and in the text marker, while a remote HTTP client MUST NOT receive `local_path` and gets only the URL. The address of the full answer SHALL be an absolute `scheme://host[:port]/tool-out/<set>/<name>?t=<token>` URL for a keyed HTTP set (a panel set carries its id; a manual serve without an id keeps the legacy `/tool-out/<name>?t=<token>` path): the configured public base (`MCPRIG_PUBLIC_URL` / `transport.toolOutBase`) wins, otherwise the concrete bound host and port when known, otherwise the request's `Host` with the actually bound port; with no usable host the relative `/tool-out/<name>?t=<token>` form is kept. `transport.toolOutBase` MUST be an absolute `http` or `https` URL with a host and no userinfo, query or fragment; config loading rejects an invalid manual value with a `transport.toolOutBase` error, and a panel-derived value that is unsafe or unspecified is dropped rather than placed into a marker. A set without a URL (stdio, or an open set with no HTTP URL) names the local file with `?t=<token>`: the marker ends `полный ответ — <path>?t=<token>]`, and `_mcprig_truncated.ref` is `<path>?t=<token>` with `local_path` the absolute path without the query. For an HTTP-capable local client the text marker reads `\n[обрезано: <X> из <Y> байт, локальный файл — <path>, полный ответ — <URL>]`; a remote HTTP client reads `\n[обрезано: <X> из <Y> байт, полный ответ — <URL>]`; a remote client of a set with no URL reads `полный ответ недоступен удалённому клиенту`. A structured cut MUST carry the same address in `_mcprig_truncated.ref` (and `local_path` only for a local client).

`GET /tool-out/<name>?t=<token>` and `GET /tool-out/<set>/<name>?t=<token>` SHALL be served over the same guard as `/mcp`: `Authorization: Bearer <set key>` is required even on an open set (`401` without it, `Origin`/`allowedHosts` checks apply); the `?t=` query is the per-dump token, not the set key, and the set key never appears in a marker or answer. A dump is served only to the key whose call produced it and the holder of its token: wrong set id, wrong name shape (not sixteen hex), missing or wrong `.owner`/token/fingerprint, missing file or non-regular/symlink file are `404`; a dump older than the retention TTL (default `24h`, `MCPRIG_TOOLOUT_TTL`/`transport.toolOutTtl`) is `410 Gone`. The endpoint serves `text/plain; charset=utf-8` with `no-store`, `nosniff`, `Referrer-Policy: no-referrer`, `Range` and `HEAD` support; the token query is not logged.

#### Scenario: Explicit public URL wins

- **WHEN** `MCPRIG_PUBLIC_URL=https://mcp.example.com` and an HTTP answer is cut
- **THEN** the marker and `_mcprig_truncated.ref` name `https://mcp.example.com/tool-out/<set>/<name>?t=<token>`

#### Scenario: Request Host fallback

- **WHEN** no public base is configured, the set binds a wildcard address, and the request carries a valid `Host`
- **THEN** the marker uses `http://<Host>/tool-out/<set>/<name>?t=<token>` with the actually bound port

#### Scenario: Stdio keeps a filesystem path with token

- **WHEN** a stdio set cuts an answer
- **THEN** the marker carries `полный ответ — <absolute path>?t=<token>`, `_mcprig_truncated.ref` is the path with the token, and `local_path` is the absolute path without the query

#### Scenario: Local HTTP client sees the file and URL

- **WHEN** an HTTP client connects from a loopback or same-host address and the answer is cut
- **THEN** the marker carries `локальный файл — <path>, полный ответ — <URL>`, and `_mcprig_truncated` has both `ref` and `local_path`

#### Scenario: Remote HTTP client sees only the URL

- **WHEN** an HTTP client from another host gets a cut answer
- **THEN** the marker and `_mcprig_truncated.ref` name only the `/tool-out/...` URL and the structured metadata has no `local_path` field

#### Scenario: Tool-out requires Bearer

- **WHEN** `GET /tool-out/<set>/<name>?t=<token>` is requested without `Authorization: Bearer <set key>`
- **THEN** the answer is `401`; with the wrong name, token or owner it is `404`; after the TTL it is `410 Gone`

## Sources

- `docs/en/meta-tools.md:7-110` — ten tools, error shape, nested sets, path rules
- `docs/en/meta-tools.md:111-220` — list_servers health, approval_mode, last_error, URL masking
- `docs/en/meta-tools.md:221-397` — search_tools, read_only, scores, timeouts, annotations
- `docs/en/meta-tools.md:398-511` — list_commands inputs, detail levels, annotations, refresh, pagination
- `docs/en/meta-tools.md:512-579` — describe_commands forms, missing, first 50
- `docs/en/meta-tools.md:580-830` — invoke_command input, envelope, nested paths, strict keys, preflight, timeouts
- `docs/en/meta-tools.md:869-1059` — descriptor quarantine, lock failure
- `docs/en/meta-tools.md:1060-1158` — fetching the full answer over HTTP, tool-out, Bearer guard
- `docs/en/meta-tools.md:1159-1258` — invoke_many limits, order, entry shape, result, queue refusal
- `docs/en/meta-tools.md:1259-1368` — resources and prompts exposure, URIs, permissions
- `docs/en/meta-tools.md:1369-1510` — secret scrubbing, inventories, URL/cookie rules
- `docs/en/configuration.md:438-485` — permissions resolution order
- `docs/en/architecture.md:112-124` — lazy connections, single-flight, retry safety
- `internal/mcpserver/manager.go:625-860` — tool descriptions and flat input schemas (code)
- `internal/mcpserver/schema.go:416-441` — strict top-level keys and types (code)
- `internal/mcpserver/entry.go:28-35,1288-1343` — retry delay and retry-safety rules (code)
- `internal/mcpserver/entry.go:307-319,1116-1145,1216-1228` — session drop, withSession reconnect, detachCall (code)
- `internal/mcpserver/entry.go:409-732` — list_servers, expandServers, status, probe (code)
- `internal/mcpserver/entry.go:734-937,1034-1215` — invoke_command, invokeNested, callCtxFor, slot wait, callTool (code)
- `internal/mcpserver/server_health.go:21-70` — maxLastErrorLen, noteError, formatLastError (code)
- `internal/mcpserver/invoke_result.go:19-162` — unpackResult, wantEnvelope, envelopeResult, envelopeData, truncated marker (code)
- `internal/mcpserver/invokemany.go:17-23,67-385` — limits, parseManyCalls, runManyCall/runManyNested, slots (code)
- `internal/mcpserver/preflight.go:19-173,190-330` — required/nullable/property rules, message, unknown keys, types (code)
- `internal/mcpserver/nested.go:30-43,139-148` — four-segment cap, isSet, exact name wins (code)
- `internal/mcpserver/resources.go:20-42,94-423` — notExposed text, tool schemas, resource/prompt handlers (code)
- `internal/mcpserver/toolout.go:38-425` — caps, three cut branches, markers, local/remote address, truncatedValue (code)
- `internal/mcpserver/toolout_truncate.go:41-169,408-430` — structured cut skeleton, `_mcprig_truncated`, fitting (code)
- `internal/mcpserver/redact.go:12-190` — mask over content, structure, errors and secret key names (code)
- `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` — built-in usage skill (doc)
- `internal/config/secrets.go:15-155` — wide and explicit inventories (including `OAuth.RedirectURL` via `appendURLSecrets`), `secretValue` 8-byte floor, `ScrubSecrets` (code)
- `internal/config/config.go:279-297` — `OAuth.validate`, invalid `oauth.redirectUrl` masked with `ScrubSecrets`/`appendURLSecrets` before `ConfigError` (code)
- `internal/config/secrets_filter.go:10-209,217-581` — `minNamedSecretLen = 4`, secret-field/cookie/Authorization/URL/DSN/random-token rules (code)
- `internal/manager/health.go:38-45,197-288,379-412` — `healthy: null` is neutral, no unhealthy event (code)
- `internal/manager/secret_inventory.go:19-98` — panel/probe/browse OAuth and secret inventory (code)
- `internal/httplisten/httplisten.go:234-248,274-369,397-493,526-549` — `/tool-out` routes, handler, Bearer guard, 401/404/410 (code)
- `internal/toollock/toollock.go:261-284` — descriptor hash over the five fields (code)
- `internal/mcpserver/quarantine.go:176-202` — lock-failure refusal, changed-descriptor refusal (code)
