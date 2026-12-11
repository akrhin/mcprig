# set-policy Specification

## Purpose

Defines a set's two policy layers: the `rateLimit` that bounds how often one
caller may invoke a downstream `server/tool` pair, and the named `profiles` that
narrow what one access key may see and call. It fixes caller identity, the token
buckets and their limits, the refusal that happens before any downstream
connection, how a profile composes with `permissions`, how the catalog is
filtered, and how a profile is bound to a key at issuance. The field schema,
strict decoding and the drop-on-error rule of both blocks live in
`config-format`; this spec fixes their behaviour.

## Requirements

### Requirement: Rate-limit fields

`rateLimit` SHALL limit calls per minute for one caller and one `server/tool`
pair. `perMinute` sets the set-wide rate, `burst` is how many calls pass at once
and defaults to `perMinute` when absent, and `perTool` overrides the limit for
one `server/tool` pair. A zero `perMinute` MUST lift the limit — set-wide, or
for that one tool under `perTool`. A missing block, or a block whose values are
all zero, MUST mean no limit and MUST keep no state.

#### Scenario: A bare perMinute lets a minute through at once

- **WHEN** `rateLimit` is `{"perMinute": 120}` with no `burst`
- **THEN** up to 120 calls pass at once and the next waits for the minute

#### Scenario: A per-tool override wins

- **WHEN** the set-wide limit is 120 and `perTool` sets `serena/find_symbol` to 10
- **THEN** that pair is limited to 10 while other pairs keep 120

#### Scenario: Zero lifts the limit

- **WHEN** `perTool` sets `perMinute: 0` for one pair
- **THEN** that pair is not limited even though the set-wide limit applies elsewhere

#### Scenario: An empty block is no limit

- **WHEN** `rateLimit` is absent or all zeros
- **THEN** calls are not limited and no bucket is created

### Requirement: Caller identity for limits

A bucket MUST be keyed by the caller's access-key fingerprint and the
`server/tool` pair. The key's note, the `_meta` `clientInfo` and the User-Agent
MUST NOT create or merge quotas, because all three are self-declared. An open
set presents no key, so its bucket MUST belong to the caller's address with the
port stripped. stdio has no address and MUST get one bucket per process.

#### Scenario: Renaming does not mint a quota

- **WHEN** a keyed caller changes its `_meta` `clientInfo` or User-Agent between calls
- **THEN** the calls keep drawing from the same bucket

#### Scenario: Two keys do not share a bucket

- **WHEN** two different keys call the same `server/tool`
- **THEN** each has its own quota

#### Scenario: An open set buckets by address

- **WHEN** an open set receives calls from one address with different self-declared names
- **THEN** they share one bucket

### Requirement: Bucket capacity and idle sweep

A set SHALL keep at most 4096 buckets. A bucket idle for 10 minutes MUST be
dropped by a sweep that runs inline every 1024 calls. When the map is full and a
sweep frees nothing, a new pair MUST be served without counting until space
appears; a bucket MUST NOT be evicted, because evicting a neighbour would take
its quota and evicting the caller's own would hand it a fresh burst. A refused
call MUST NOT consume a token, so the retry it asks for is really available.

#### Scenario: Idle buckets are dropped

- **WHEN** a bucket has not been used for more than 10 minutes and the sweep runs
- **THEN** the bucket is removed and its memory is available again

#### Scenario: A full map lets new pairs through

- **WHEN** the map holds 4096 live buckets and a new pair arrives
- **THEN** the new pair is not counted rather than evicting anyone

#### Scenario: A refusal does not spend the token

- **WHEN** a call is refused with a retry delay
- **THEN** the same bucket still has the token the caller was told to wait for

### Requirement: Refusal before connection

The rate check MUST run before the set opens a downstream session, so a refused
call MUST never reach a server. The refusal MUST be a tool result with
`isError: true` and the text
`Error: лимит <N> вызовов в минуту для <server>/<tool>, повторите через <M> мс`,
where the delay comes from the same token bucket. Each inner call of
`invoke_many` MUST be counted on its own and MUST carry its own refusal in its
`error` field, so one refused entry never hides the others.

#### Scenario: No connect on refusal

- **WHEN** a call is refused by the limit
- **THEN** no downstream session is opened and the error names the pair and the wait

#### Scenario: invoke_many counts each entry

- **WHEN** `invoke_many` carries three calls and one is over the limit
- **THEN** that entry carries the refusal while the other two run

### Requirement: Throttled accounting

A refusal MUST be counted as `throttled`, in total and per `server/tool`, and
MUST NOT be counted as a call: no ordinary counter and no tail row is created
for it.

#### Scenario: The refusal is not a call

- **WHEN** a call is refused
- **THEN** `throttled` grows and no ordinary call counter or tail row is created

### Requirement: Profile matching

A profile SHALL carry `deny` and `allow` glob lists. A pattern containing `/`
MUST match `server/command`; a pattern without it MUST match the command name
alone. `*` MUST match any run, `?` one character, and matching MUST be
case-insensitive. `deny` MUST win over `allow`; an empty `allow` MUST permit
every command `deny` did not refuse, while a non-empty `allow` MUST act as a
whitelist.

#### Scenario: Deny wins

- **WHEN** a profile has `deny: ["*/*_write"]` and `allow: ["*"]`
- **THEN** `serena/file_write` is refused

#### Scenario: Allow is a whitelist

- **WHEN** a profile has `allow: ["find_*"]` and no matching `deny`
- **THEN** only commands whose name starts with `find_` pass

#### Scenario: Case does not matter

- **WHEN** a profile denies `Find_Symbol` and the call is `find_symbol`
- **THEN** the call is refused

### Requirement: Profile composes after permissions and only narrows

A profile MUST apply after `permissions`. A command denied by `permissions`
MUST stay denied and MUST report the permissions rule's message, never the
profile's; a profile's `allow` MUST NOT lift a permissions denial. A denial by
the profile MUST be a tool result with `isError: true`, the text
`🚫 Blocked by mcprig policy: профиль <name> не разрешает <server>/<tool>`,
and `_meta.lazyMcpPolicy: "blocked"`.

#### Scenario: Permissions message wins

- **WHEN** `permissions` denies a command and the key's profile would also deny it
- **THEN** the refusal carries the permissions rule's message

#### Scenario: A profile cannot widen

- **WHEN** `permissions` denies a command the profile's `allow` lists
- **THEN** the call is still refused

#### Scenario: Blocked shape

- **WHEN** the profile denies a command `permissions` allowed
- **THEN** the answer is `isError` with the profile text and `_meta.lazyMcpPolicy: "blocked"`

### Requirement: Profile narrows the catalog

Catalog answers SHALL contain only what the profile permits. `list_commands`
MUST omit a command the profile denies, and an empty catalog MUST be returned
under `deny: ["*"]`. `search_tools` MUST NOT return a blocked command. A denied
command MUST still be refused by `invoke_command` and `invoke_many` as a tool
result, so hiding it from the catalog is not the only guard.

#### Scenario: list_commands is filtered

- **WHEN** a key with `deny: ["serena/*_write"]` lists commands
- **THEN** the denied commands are absent and the others are listed

#### Scenario: search omits blocked commands

- **WHEN** a search matches a command the profile denies
- **THEN** that command is not returned

#### Scenario: An empty catalog is explicit

- **WHEN** the profile denies `*`
- **THEN** `list_commands` answers an empty catalog, not an error

### Requirement: Profile issuance with a key

A key MAY be issued with a profile, chosen by name in the key-issuance request.
An unknown name MUST answer `400` listing the set's profiles; a set without a
`profiles` block MUST answer `400` with a hint to add the block. A key issued
without a profile MUST keep every tool the set allows, so a set without
`profiles` behaves as before. A key is matched to its profile by the fingerprint
of its token, never by its note.

#### Scenario: A key is narrowed at issuance

- **WHEN** a key is issued with `profile: "reader"`
- **THEN** the key sees and calls only what `reader` allows

#### Scenario: An unknown profile is refused

- **WHEN** a key is issued with a profile the set does not define
- **THEN** the answer is `400` and lists the available profiles

#### Scenario: No profiles means no narrowing

- **WHEN** a key is issued for a set without a `profiles` block and the request names no profile
- **THEN** the key is unrestricted by profile

### Requirement: A deleted profile denies everything

A key whose profile was deleted from the set MUST see nothing and MUST have
every call refused. Removing the block MUST NOT widen a key that still refers to
it; the key is not silently returned to unrestricted access.

#### Scenario: A dangling profile is closed, not open

- **WHEN** the profile a key was issued with is removed from the set
- **THEN** `list_commands` is empty and every call is refused for that key

## Sources

- `internal/config/ratelimit.go:14-80` — fields, strict decode, validation, empty
- `internal/config/profiles.go:1-80` — deny/allow matching, strict parse, validation
- `internal/mcpserver/ratelimit.go:20-33` — 4096 buckets, idle time, sweep cadence
- `internal/mcpserver/ratelimit.go:129-210` — per-tool limit, full-map rule, no token on refusal, sweep
- `internal/mcpserver/result.go:233-246` — caller identity
- `internal/mcpserver/result.go:195-215` — display label versus identity
- `internal/mcpserver/manager.go:777-793` — refusal text and throttled accounting
- `internal/mcpserver/entry.go:696,770` — check before connect
- `internal/mcpserver/invokemany.go:266,328` — each inner call counted
- `internal/mcpserver/resources.go:180-196,306-322,383` — resources and prompts limited too
- `internal/mcpserver/permissions.go:52-96` — permissions first, then profile, never widening; blocked shape
- `internal/mcpserver/search.go:1348-1390` — catalog filtering by profile
- `internal/manager/api.go:2016-2098` — profile chosen at key issuance, 400 cases
- `docs/en/configuration.md:566-651` — rateLimit, identity, buckets, profiles
- `docs/en/meta-tools.md:595-615` — refusal text, throttled, blocked shape
- `openspec/specs/config-format/spec.md:195-230` — strict blocks and reload
- `openspec/specs/panel-api/spec.md:82-95` — key issuance shape
