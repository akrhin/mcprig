# mcp-proxy Specification

## Purpose

Defines the client-facing contract of an mcprig set: the ten meta-tools, the
error result shape, nested-set recognition and path addressing, lazy
connections and retry safety, argument preflight, per-downstream concurrency,
the policy gate, and descriptor quarantine.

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
and one text item whose text starts with `Error: `. The MCP call itself MUST NOT
fail.

#### Scenario: Unknown server

- **WHEN** a call names a server the set does not have
- **THEN** the result is `isError: true` with one text item starting `Error: ` that names the alternatives, and the MCP connection stays up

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
- **THEN** the call is routed to that child; an exact server name in `servers.json` shadows the same-spelled path, and a path with an unknown root or child returns an `Error: ` result naming the set's actual servers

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
- **THEN** the result is an `Error: ` refusal naming both fields at once and printing the finished call with `<query>` and `<libraryName>` placeholders, and no downstream session is opened for the call

#### Scenario: Composite schema

- **WHEN** the tool's input schema has `anyOf`, `oneOf` or `allOf` on top, or the tool is unknown to the cache
- **THEN** preflight does not refuse the call; it goes through and the downstream decides

### Requirement: Four concurrent calls per downstream

A downstream SHALL take at most four concurrent calls, shared between
`invoke_command` and `invoke_many`. A fifth call's wait for a free slot MUST
count against the call's own limit (`timeoutMs` or the set's `requestTimeout`);
when the limit runs out while queued, the call MUST NOT be sent and the error
names the queue.

#### Scenario: Slot exhaustion

- **WHEN** four calls to one server are in flight and a fifth call's own deadline expires while it waits for a slot
- **THEN** the result is `Error: нет свободного слота для <server>/<tool>: …`, the call was never sent, and the in-flight calls are unaffected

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
the downstream with `_meta.lazyMcpPolicy: "quarantine"`. An unparsable lock MUST
refuse every call; a missing file is a normal start.

#### Scenario: Changed descriptor

- **WHEN** a tool's descriptor differs from the approved hash
- **THEN** the call is refused with `isError: true` and `_meta.lazyMcpPolicy: "quarantine"`, naming the approved and current hashes and the `mcprig approve` command, while neighbouring tools on the same server keep working; a first sighting is instead approved with `approvedBy: "auto"` and the call goes through

#### Scenario: Unparsable lock

- **WHEN** `tools.lock.json` does not parse
- **THEN** the file is left untouched and every call is refused until it is repaired or removed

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
