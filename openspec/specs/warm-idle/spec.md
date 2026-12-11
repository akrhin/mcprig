# warm-idle Specification

## Purpose

Defines how a set dials the rest of its fleet and how it puts an idle server
back to sleep: which client request arms the background warm-up, the pass's
concurrency and budget, the one-minute sweep that evicts a server idle past
`idle_timeout`, the arming that returns once the whole set has gone quiet, the
upstream state an eviction destroys, and the report the set publishes about all
of it. The `prewarm` and `idle_timeout` fields, their defaults and their
validation are owned by `config-format`; the operator-facing description is
`docs/en/configuration.md`. The search layers and their client-visible states
are `search-pipeline`; this spec owns only the status the warm-up leaves for the
dense layer.

## Requirements

### Requirement: Warm-up trigger

For a set whose effective `prewarm` is true, the first request that needs the
set's catalog MUST arm one background warm-up pass. Only `tools/list` and a
`tools/call` of `list_commands`, `search_tools` or `describe_commands` count;
`initialize`, `list_servers`, `invoke_command`, `resources/*` and `prompts/*` do
not. The request that armed the pass MUST NOT wait for it, and later catalog
requests MUST NOT start another one.

#### Scenario: First catalog call arms the fleet

- **WHEN** a client sends the set's first `list_commands`
- **THEN** the other usable servers are dialled in the background while that request returns after its own server

#### Scenario: Reference calls stay cold

- **WHEN** the first request of a set is `list_servers` or `invoke_command`
- **THEN** no background pass starts

#### Scenario: Prewarm disabled keeps lazy dialling

- **WHEN** a set has `prewarm: false`
- **THEN** a server is dialled only by the call that needs it

### Requirement: Pass shape and budget

The pass MUST visit every usable server — enabled and without a configuration
error — with at most three connections in flight and one 60-second budget for
the whole pass, and MUST ask each server only for `tools/list`, running no tool.
A server that does not come up MUST be recorded as failed, MUST be logged with
its name and milliseconds, and MUST stay cold until a call needs it. A failed
server MUST NOT stop the pass or make the set stop answering.

#### Scenario: Three at a time

- **WHEN** the pass visits a set of fifteen cold servers
- **THEN** no more than three downstream connections are opened at once

#### Scenario: The budget expires

- **WHEN** a server has not come up when the 60-second pass budget expires
- **THEN** it is left cold and reported as failed, and the set keeps answering

#### Scenario: No tool is run

- **WHEN** the pass warms a server
- **THEN** only its tool list is requested, and none of its tools is called

### Requirement: Idle eviction and sweep

When the effective `idle_timeout` is positive, a sweep MUST run once a minute
and MUST close a downstream that has had no call for longer than the timeout,
dropping its session and its cached tool list; the next call dials it again.
A server with a call or a probe in flight MUST NOT be closed. `idle_timeout:
"0"` MUST disable idle eviction. A server disabled by a reload MUST be closed
by the sweep regardless of the timeout. Eviction MUST NOT fail the set or
change its own running state.

#### Scenario: Past the timeout the session closes

- **WHEN** a downstream has had no call for longer than `idle_timeout` at a sweep
- **THEN** its session and cached tool list are dropped and the next call starts it again

#### Scenario: A busy server is left alone

- **WHEN** a slow tool call is in flight at a sweep and its server is past `idle_timeout`
- **THEN** the server is not closed and the call completes

#### Scenario: Zero disables idle eviction

- **WHEN** a set has `idle_timeout: "0"`
- **THEN** no server is evicted for idleness, however long it has been idle

#### Scenario: A disabled server is closed anyway

- **WHEN** a reload disables a server that still has a session
- **THEN** the next sweep closes its session even with `idle_timeout: "0"`

### Requirement: Re-arming after the whole set goes quiet

The warm-up MUST be armed again when a sweep has closed the last live session of
the set, so the next catalog request dials the fleet again. A sweep that leaves
at least one live session MUST NOT re-arm it, and a pass that ends with no live
session MUST clear the armed flag the same way. A server that never came up MUST
NOT count as a live session, so a transient failure cannot keep the set cold.

#### Scenario: Whole set quiet re-arms

- **WHEN** a sweep closes the last live session of the set and a catalog request arrives later
- **THEN** the fleet is dialled again in the background

#### Scenario: One survivor does not re-arm

- **WHEN** a sweep closes some servers but another server keeps its session
- **THEN** the next catalog request does not re-dial the closed ones

#### Scenario: A failed server holds no arming

- **WHEN** a pass fails to raise any server
- **THEN** the next catalog request runs the pass again instead of treating the set as already warm

### Requirement: Eviction destroys upstream session state

Eviction MUST close the downstream MCP session itself, not merely an idle
transport, so an upstream that keeps state in that session MUST come back
without it: the next call is a cold start and the state is gone. A set that must
keep such state across a pause MUST use `idle_timeout: "0"` or a value longer
than the pause.

#### Scenario: Stateful upstream loses its state

- **WHEN** serena is evicted by the sweep and is called again
- **THEN** its project is not activated any more and the client must call `activate_project` again

#### Scenario: Browser upstream closes

- **WHEN** a playwright server is evicted by the sweep
- **THEN** its browser is closed with the session, and the next call starts a new one

### Requirement: Runtime report file

A set process with a writable data directory MUST write its runtime report
atomically as `runtime.status` in the set's directory; `mcprig stdio` MUST write
it next to its `servers.json`. `GET /api/state` MUST expose the report under
each running set's `runtime`, and `mcprig status -json` MUST pass the same
fields through. A stopped set MUST NOT show a previous run's report, and a
missing or unreadable file MUST NOT be an error.

#### Scenario: State shows the live report

- **WHEN** an authenticated client reads `GET /api/state` while a set runs
- **THEN** each set's `runtime` carries its `prewarm`, `search` and `servers` fields

#### Scenario: The report follows the pass

- **WHEN** the warm-up starts, ends, or an idle sweep runs
- **THEN** `runtime.status` is rewritten with the current values

#### Scenario: A stopped set shows no stale report

- **WHEN** a set is stopped and its previous `runtime.status` still exists
- **THEN** the set's `runtime` carries no `prewarm`, `search` or `servers` from that file

#### Scenario: No writable directory

- **WHEN** stdio runs from a read-only directory
- **THEN** no status file is written, and warm-up, the sweep and serving still work

### Requirement: Report fields and values

The report MUST carry `prewarm` as `{running, done, failed, ms}` with `failed`
holding server names, `search` as `{vectors}`, and one `{name, running,
idle_ms}` entry per configured server. `vectors` MUST be `off` when there is
nothing to warm, `warming` while the vectors are computed, and `ready` once the
set holds them. A server closed by the sweep MUST report `running: false` with
its idle time; a server that never came up is named in `failed`.

#### Scenario: Ready after the pass

- **WHEN** the pass has computed the catalog vectors
- **THEN** `search.vectors` is `ready`

#### Scenario: Nothing to warm

- **WHEN** the set has no `search` block or `prewarm: false`
- **THEN** `search.vectors` is `off`

#### Scenario: A failed computation is off

- **WHEN** the catalog vectors cannot be computed
- **THEN** `search.vectors` is `off` and the reason is logged

#### Scenario: An evicted server is visible

- **WHEN** a sweep closes a server that had a session
- **THEN** its `servers` entry reports `running: false` and its idle milliseconds

### Requirement: Vectors follow the warm-up pass

When `search` has an endpoint, a model and a vector cache, the warm-up pass MUST
continue into the catalog vectors so that the first `search_tools` does not pay
for the whole catalog. With `vector_cache` the vectors MUST be computed right
after the pass; without it they MUST live in memory and every restart MUST pay
for them again. A search MUST still be able to compute vectors that the pass did
not produce.

#### Scenario: Cached vectors are ready before the first search

- **WHEN** the pass ends and `vector_cache` is set
- **THEN** the catalog vectors are computed then, and a search that arrives after the computation answers with the dense layer

#### Scenario: Search warms a missing cache

- **WHEN** the vector cache is missing when a search needs it
- **THEN** the search computes the vectors along the `search-pipeline` path instead of failing

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:78` — L15 ledger row: trigger, 3/60 s pass, idle 10 min, 1 min sweep, re-arm, state loss, status
- `docs/history/audits/2026-12-11-spec-coverage.md:160` — wave 3 scope of `warm-idle`
- `docs/en/configuration.md:64-124` — warm-up and idle, status example, stateful-upstream warning
- `internal/config/config.go:1089-1122` — `prewarm` and `idle_timeout` fields, 10 min default, malformed falls back (code)
- `internal/mcpserver/warm.go:16-26` — three workers, 60 s budget, one-minute sweep (code)
- `internal/mcpserver/warm.go:63-113` — catalog tools and `noteContact` arming (code)
- `internal/mcpserver/warm.go:118-133,410-444` — status refresh goroutine and atomic report write (code)
- `internal/mcpserver/warm.go:135-204` — pass, per-server failure and `tools/list` only (code)
- `internal/mcpserver/warm.go:228-278` — vectors after the pass, cache reuse (code)
- `internal/mcpserver/warm.go:353-408` — sweep, in-flight skip, re-arm, live-session count (code)
- `internal/mcpserver/entry.go:152-203` — `unloadIfIdle` closes the session, status entry (code)
- `internal/manager/runtime.go:54-70,515-521,721-769` — report path, live-only read, `/api/state` fields (code)
- `internal/manager/api.go:952-965` — `runtime` inside the set view (code)
- `cmd/mcprig/main.go:697-700` — stdio writes the report next to its config (code)
