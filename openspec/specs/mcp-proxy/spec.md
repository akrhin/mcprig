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
alone is trusted (`internal/mcpserver/nested.go:117-121`). Addresses in the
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

A health probe cancelled by the caller (`context canceled`) MUST NOT be cached
as a failure: the row reports `unknown: true` and the next request probes again.
Other probe outcomes (ok, failure) MUST be cached for the 15 s TTL; a skipped
probe (no free slot or unloaded server) MUST NOT be cached.

#### Scenario: A cancelled probe is not a sick server

- **WHEN** a client cancels `list_servers` mid-probe
- **THEN** the cancellation is not cached, the row is `unknown: true`, and the next call probes again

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
- **THEN** the failure is returned, the broken transport is dropped so the next call reconnects, and the call is not repeated; net timeouts and downstream `isError` results are likewise not retried; `list_commands`/`describe_commands` are not repeated by the 250 ms invoke rule, but `withSession` reconnects and repeats the call once on `ErrConnectionClosed` (`internal/mcpserver/entry.go:974-999`)

### Requirement: Preflight of required arguments

A call missing required arguments from a cached tool's plain top-level
`required` list SHALL be refused before the downstream sees it, naming every
missing field and printing the finished call with `<field>` placeholders; a
`null` argument counts as missing. Composite schemas (`anyOf`/`oneOf`/`allOf`
on top) and tools unknown to the cache MUST NOT be preflight-checked.

#### Scenario: Missing required fields

- **WHEN** a cached tool declares `required: ["query", "libraryName"]` and the call omits both
- **THEN** the result is an `isError: true` refusal naming both fields at once and printing the finished call with `<query>` and `<libraryName>` placeholders, and no downstream session is opened for the call

#### Scenario: Composite schema

- **WHEN** the tool's input schema has `anyOf`, `oneOf` or `allOf` on top, or the tool is unknown to the cache
- **THEN** preflight does not refuse the call; it goes through and the downstream decides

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
lock MUST refuse every call and MUST make `list_commands` mark every tool of the
server `changed`; a missing file is a normal start that auto-approves first
sightings and logs a warning that the record is gone. A quarantine write that
was renamed into place but failed its directory fsync MUST log a warning and
count as written, not refuse the call.

#### Scenario: Changed descriptor

- **WHEN** a tool's descriptor differs from the approved hash
- **THEN** the call is refused with `isError: true` and `_meta.lazyMcpPolicy: "quarantine"`, naming the approved and current hashes and the `mcprig approve` command, while neighbouring tools on the same server keep working; a first sighting is instead approved with `approvedBy: "auto"` and the call goes through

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
`namesOnly` is its deprecated alias and loses to `detail`. Entry-shaped
answers (omitted/default, `brief`, `full`) SHALL always carry an `annotations`
key holding the upstream `ToolAnnotations` object (scrubbed, `title` included)
or `null` when the upstream sent none; `names` and `signatures` return string
arrays, and `brief` returns entries with the first description line cut at 80
characters and `annotations`. Only an explicit `detail:"full"` (and not lowered
by `MCPRIG_LIST_DETAIL_MAX`) SHALL add `inputSchema`; omitted/default returns
compact entries without it, and a nested path never carries `inputSchema`.
Nested annotations travel through nested catalogs and are scrubbed. `refresh`,
accepted by both catalog tools, drops the cache at most once every five seconds
per caller and server.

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
with `missing`. Without names it MUST return the listing form with `server`,
`name`, `command`, `description`, `changed` when the approved descriptor moved,
with `annotations` always present as an object or `null`, and a `note`; schemas
are not read in this form, so no `inputSchema` is returned. A server with more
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

`invoke_command` SHALL accept `server`, `command_name` (alias `command`),
`parameters`, `timeoutMs` from 1000 to 600000 and `maxBytes` from the default
32768 up to 1048576. Any other top-level key MUST be refused with the allowed
list, because downstream arguments belong inside `parameters`. A `timeoutMs`
outside the range MUST be refused before anything runs. A nested path MUST
receive the remaining outer time as its `timeoutMs`, and the smaller limit wins.

#### Scenario: Extra top-level key

- **WHEN** a call carries `path` beside `server` and `command_name`
- **THEN** the result is `isError: true` with `лишние ключи: path — допустимые: …` and the downstream is not called

#### Scenario: Timeout out of range

- **WHEN** `timeoutMs` is `999` or `600001`
- **THEN** the result is `isError: true` with `timeoutMs: допустимо от 1000 до 600000 мс` and nothing runs

#### Scenario: Nested path keeps the remainder

- **WHEN** an outer call with `timeoutMs: 5000` reaches a nested set after four seconds
- **THEN** the inner set receives only the remaining time as its `timeoutMs`, and the answer's `_meta.timeoutMs` is the outer limit

### Requirement: invoke_many batch

`invoke_many` SHALL accept 1 to 8 calls whose keys are exactly `server`,
`command_name` (alias `command`), `parameters` and `timeoutMs`; a per-call
`maxBytes` or any other key MUST refuse the whole batch. The answer MUST be an
array in `calls` order, one entry per call with `ok`, `server`, `command_name`,
`result` (always present: `null` when the call produced no answer), `error` on
failure and `ms`, plus `timeout_ms` when a limit applies. A batch
shares the per-server four-slot limit; a call's own `timeoutMs` MUST bound both
its wait for a slot and the call itself, and without `requestTimeout` and
`timeoutMs` the slot wait MUST still be bounded by a finite 30 s default; a call
that never got a slot MUST be refused with the queue named.

#### Scenario: Nine calls are refused

- **WHEN** `calls` holds nine entries
- **THEN** the whole request is `isError: true`, none of the nine runs, and the error names the maximum

#### Scenario: Order is preserved

- **WHEN** a later call completes before an earlier one
- **THEN** the answer still has one entry per call in `calls` order

#### Scenario: No free slot in the batch

- **WHEN** a batched call waits out its limit behind four in-flight calls to the same server
- **THEN** its entry is `ok: false` with the queue named and the other entries are unaffected

#### Scenario: An empty answer is not a missing one

- **WHEN** a successful call's tool answers with an empty string
- **THEN** its entry carries `"result": ""`, while a call that produced no answer carries `"result": null`

### Requirement: Resources and prompts exposure

`list_resources`, `read_resource`, `list_prompts` and `get_prompt` SHALL reach a
downstream's resources and prompts only when that server's `expose` names
`resources` or `prompts`; a server without the entry MUST be absent from a
listing, and a read or prompt against a missing surface MUST be refused with an
`isError: true` result naming the `expose` entry. Access SHALL be checked as
`resource:<uri>` and `prompt:<name>` under the usual glob rules and the key's
profile.

#### Scenario: Server without expose is absent

- **WHEN** `list_resources` is called without `server` and one server has no `resources` entry
- **THEN** that server does not appear in the keyed answer

#### Scenario: Missing surface names expose

- **WHEN** `read_resource` targets a server that did not expose resources
- **THEN** the result is `isError: true` with `<server>: набор не отдаёт ресурсы — добавьте "resources" в expose этого сервера`

#### Scenario: Permission denial

- **WHEN** a `deny` rule matches `resource:notes://secret/*`
- **THEN** the read is refused before the downstream and the denial is a tool result with `_meta.lazyMcpPolicy: "blocked"`

### Requirement: Downstream secrets are masked

Every `invoke_command`, `invoke_many`, `read_resource` and `get_prompt` answer
and error SHALL have the resolved `env` and `headers` values of the server of at
least eight characters replaced with `***`, including a value the tool echoed. A
value shorter than eight characters is not matched against the wide inventory;
masking by a sensitive key name (`authorization`, `token`, `key`, `secret`,
`password`) is independent of length. The OAuth `clientSecret` of the server and
the stored access and refresh tokens SHALL be masked as well — every non-empty
value — together with up to four recent token generations and previous client
secrets after a change, so a call started before a token refresh or an OAuth
reload cannot leak an old value; panel probe, browse, prompt, log and pre-check
paths mask every non-empty OAuth value too. `ScrubSecrets` replaces every
non-empty passed value with `***` (longest first), so a short explicitly passed
value or short OAuth value is masked in place as well; no generic whole-text
replacement is used on this proxy path. A leading `Bearer ` MUST be stripped
before matching. The mask MUST cover text content, `structuredContent` strings
and error text.

#### Scenario: Echoed secret is masked

- **WHEN** a downstream tool echoes an env value of nine or more characters
- **THEN** the client receives `***` in its place

#### Scenario: Short value is left alone

- **WHEN** a configured wide-inventory value is seven characters long and appears as free text
- **THEN** it is not replaced in the answer

#### Scenario: Short OAuth value is masked in place

- **WHEN** a server has a non-empty OAuth `clientSecret` or stored access/refresh token shorter than eight bytes and an answer or error carries it
- **THEN** the client receives `***` in its place, with no generic whole-text replacement

#### Scenario: Bearer scheme stays readable

- **WHEN** a header value is `Bearer abcdefgh`
- **THEN** `abcdefgh` is replaced and the answer reads `Bearer ***`

#### Scenario: Nested structure is masked

- **WHEN** a downstream answer carries an env value inside a nested object or array, or a non-empty string under `authorization`, `token`, `key`, `secret` or `password`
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

`invoke_command`, `invoke_many`, `read_resource` and `get_prompt` SHALL cut an
answer over `maxBytes`, 32768 by default and at most 1048576, and MUST leave an
answer within the cap untouched, with no file and no marker. An answer with a
non-empty `structuredContent` object MUST be cut structurally: keys and whole
items stay, only arrays are shortened, `_mcprig_truncated` is added to
`structuredContent`, and `content[0].text` receives the same compact JSON, which
MUST stay valid JSON. A plain-text answer — including the JSON text of
`list_commands`, `describe_commands`, `list_resources`, `read_resource`,
`list_prompts`, `get_prompt` and the assembled `invoke_many` array — MUST be cut
as text at a UTF-8/word boundary and end with
`[обрезано: N из M байт, полный ответ — …]`; the cut is not valid JSON and the
dump address sits in that marker. The full answer MUST be written as a `0600`
file whose name is sixteen hex characters.

#### Scenario: Answer within the cap

- **WHEN** an answer is 30 KB and no `maxBytes` is given
- **THEN** it is returned whole and no dump file is created

#### Scenario: Structured cut keeps JSON

- **WHEN** a 200 KB answer with a non-empty `structuredContent` object is cut at 32768 bytes
- **THEN** the client receives valid JSON with `_mcprig_truncated` in `structuredContent` naming the dump

#### Scenario: Raw cut marker

- **WHEN** a non-JSON or plain-text answer over the cap is cut
- **THEN** it ends with `[обрезано: <seen> из <total> байт, полный ответ — <address>]` and is not valid JSON

### Requirement: Truncation marker address

The marker SHALL name the full answer by an absolute
`scheme://host[:port]/tool-out/<set>/<name>?t=<token>` address: the configured
public base when present, otherwise the bound host and port when concrete,
otherwise the request's `Host`. A manually served set without an id keeps the
legacy `/tool-out/<name>?t=<token>` form. A stdio set names the absolute
dump-file path instead of a URL, with no scheme, host or token. A structured
cut MUST carry the same address inside `_mcprig_truncated` in
`structuredContent`.

#### Scenario: Explicit public URL wins

- **WHEN** `MCPRIG_PUBLIC_URL=https://mcp.example.com` and the answer is cut
- **THEN** the marker names `https://mcp.example.com/tool-out/<set>/<name>?t=<token>`

#### Scenario: Request Host fallback

- **WHEN** no public base is configured, the set binds a wildcard address, and the request carries a valid `Host`
- **THEN** the marker uses `http://<Host>/tool-out/<set>/<name>?t=<token>`

#### Scenario: Stdio keeps a filesystem path

- **WHEN** a stdio set cuts an answer
- **THEN** the marker carries the absolute dump-file path under `tool-out/` and no scheme, host or `?t=` token

## Sources

- `docs/en/meta-tools.md:7-105` — ten tools, error shape, nested sets, path rules
- `docs/en/meta-tools.md:533-588` — preflight, retry rule, 250 ms repeat, slots
- `docs/en/meta-tools.md:628-694` — descriptor quarantine, lock failure
- `docs/en/meta-tools.md:988-1014` — denial shape, catalog hiding
- `docs/en/configuration.md:438-485` — permissions resolution order
- `docs/en/architecture.md:112-124` — lazy connections, single-flight, retry safety
- `internal/mcpserver/entry.go:1264-1291` — single-flight conn/attempt (code)
- `internal/mcpserver/entry.go:32-34,831-843` — 250 ms retry delay, retry rule (code)
- `internal/mcpserver/entry.go:705-710` — slot wait and queue error text (code)
- `internal/mcpserver/invokemany.go:21-23` — `maxPerServer = 4` (code)
- `internal/mcpserver/nested.go:41,106-125` — four-segment cap, `isSet`, exact name wins (code)
- `internal/mcpserver/preflight.go:12-40` — plain top-level required only, null counts as missing (code)
- `internal/toollock/toollock.go:261-284` — descriptor hash over the five fields (code)
- `internal/mcpserver/quarantine.go:176-202` — lock-failure refusal, changed-descriptor refusal (code)
- `docs/en/meta-tools.md:306-393` — catalog inputs, detail levels, prefix, refresh, pagination, partial failure
- `docs/en/meta-tools.md:395-450` — describe forms, `missing`, first 50
- `docs/en/meta-tools.md:452-531` — invoke input, alias, nested remainder, strict keys, timeout range
- `docs/en/meta-tools.md:812-883` — invoke_many limits, order, entry shape, queue refusal
- `docs/en/meta-tools.md:885-971` — resources and prompts exposure, permissions
- `docs/en/meta-tools.md:730-810` — truncation, dump file, marker address forms
- `internal/mcpserver/manager.go:585-745` — tool input schemas (code)
- `internal/mcpserver/invokemany.go:20-23,60-180` — fan-out and per-server limits, ordering (code)
- `internal/mcpserver/resources.go:98-155` — resources/prompts tool schemas (code)
- `internal/mcpserver/toolout.go:39-52` — default and maximum caps (code)
- `internal/config/secrets.go:16-50,55-77` — wide and explicit inventories, `secretValue` 8-byte floor, `Bearer` prefix (code)
- `internal/config/secrets.go:84-99` — `ScrubSecrets` replaces every non-empty passed value with `***`, longest first (code)
- `internal/mcpserver/redact.go:30-110` — mask over content, structure and errors (code)
