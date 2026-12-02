# Async tasks over MCP — research

Date: 2026-12-02. Scope: should mcprig expose long-running calls as MCP tasks, and how.
Status: research only — no decision, no code. Repository line references were verified
against this worktree on 2026-12-02; external pages were fetched the same day.

## 1. The spec: experimental core feature → official extension

### 2025-11-25 (experimental, in core)

Source: <https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks>
(the page itself marks tasks **experimental**; original design: SEP-1686, Final,
<https://modelcontextprotocol.io/seps/1686-tasks>).

- Both directions: a *requestor* (client or server) augments a request with a `task`
  field; the *receiver* executes and returns `CreateTaskResult` (`taskId`, status,
  `ttl`, `pollInterval`). Client-hosted tasks for `sampling/createMessage` and
  `elicitation/create` were allowed.
- Capability negotiated at `initialize`: `capabilities.tasks` with `list`, `cancel`,
  `requests.tools.call` (server) plus `requests.sampling.createMessage` /
  `requests.elicitation.create` (client). Per-tool fine print: `execution.taskSupport`
  = `forbidden` (default) / `optional` / `required`.
- Methods: `tasks/get` (status metadata only), `tasks/result` (**blocks** until a
  terminal status), `tasks/list` (paginated), `tasks/cancel`.
- TTL: the requestor asks for `ttl` in the `task` field; the receiver MAY override it,
  MUST report the actual `ttl` (or `null` = unlimited), and MAY delete the task after
  it elapses. `pollInterval` is suggested by the receiver.
- Statuses: `working`, `input_required`, `completed`, `failed`, `cancelled`.

### 2026-07-28 (extension `io.modelcontextprotocol/tasks`)

Sources: SEP-2663 **Final**, Extensions Track, created 2026-04-27
(<https://modelcontextprotocol.io/seps/2663-tasks-extension>); overview
(<https://modelcontextprotocol.io/extensions/tasks/overview>); normative schema
<https://github.com/modelcontextprotocol/ext-tasks/blob/main/schema/2026-07-28/schema.ts>
(marked **Stable** in the repo README). Tasks were **removed from the core protocol**;
the core schema keeps only the `resultType` discriminator
(<https://github.com/modelcontextprotocol/specification/blob/main/schema/2026-07-28/schema.ts>).

- **Creation is server-directed and has no RPC of its own.** The only augmentable
  method is `tools/call`. The server may answer with `CreateTaskResult`
  (`resultType: "task"`, flat `Result & Task`) instead of the normal result. No
  per-request `task` flag, no `tools/list` warmup (SEP-2663, Motivation).
- **Methods:** `tasks/get`, `tasks/update`, `tasks/cancel`. `tasks/result` was dropped
  (a blocking trap that forced long-lived SSE streams) and `tasks/list` was dropped
  (no safe authorization scope once sessions were removed by SEP-2567) — SEP-2663,
  Motivation. `tasks/get` now returns the full `DetailedTask`: `result` on `completed`,
  `error` on `failed`, `inputRequests` on `input_required` (schema, `GetTaskResult`).
  `tasks/update` delivers `inputResponses`; `tasks/cancel` is cooperative (the task may
  still finish non-cancelled).
- **Lifecycle:** `working` ⇄ `input_required` → `completed` / `failed` / `cancelled`;
  the last three are terminal (overview, lifecycle table).
- **TTL and poll interval are server-owned:** `ttlMs` (null = unlimited, MAY change;
  server MAY discard or fail the task after it elapses) and `pollIntervalMs` (client
  SHOULD honor it; server MAY rate-limit faster polling) — SEP-2663, Task shape and
  polling rules. The client no longer requests a TTL.
- **Capability:** client declares the extension **per request**, in
  `params._meta["io.modelcontextprotocol/clientCapabilities"].extensions`; server
  advertises it in `server/discover` capabilities. The capability value is an empty
  object (schema, `TasksExtensionCapability`). A server MUST NOT return a task to a
  client that did not declare support (overview, server guide).
- **Durability is normative:** "A server MUST NOT return `CreateTaskResult` until the
  task is durably created — that is, until a `tasks/get` for the returned `taskId`
  would resolve" (SEP-2663, task creation).
- **Notifications:** optional `notifications/tasks` carrying the full `DetailedTask`,
  subscribed via `subscriptions/listen` with `taskIds` (schema; overview).
- **Status:** the SEP is Final and the 2026-07-28 schema is Stable, but tasks are an
  incubating extension, not core; promotion into the core protocol is intended only
  after stabilization and broad adoption (SEP-2663, Abstract).

## 2. mark3labs/mcp-go — a negative example

All references pinned to commit `a462f35b64423aff3e0a952f6c21d46cc4f6bd80`
(2026-12-01, `v1.7.0-7-ga462f35`), paths relative to that repo. Verified by reading
the sources, not the docs.

- **Implements the old shape only.** Wire fields are `ttl`/`pollInterval`
  (`mcp/types.go:1777-1793`), the notification is `notifications/tasks/status`
  (`mcp/types.go:148`); there is no `tasks/update` and no
  `io.modelcontextprotocol/tasks` extension declaration anywhere.
- **Capability flags are advertising, not enforcement.**
  `WithTaskCapabilities(list, cancel, toolCallTasks)` always creates a non-nil
  capability object (`server/server.go:678-688`); the flags only shape what
  `initialize` advertises (`server/server.go:1350-1373`), while every `tasks/*`
  handler gates on `s.capabilities.tasks == nil` alone
  (`server/request_handler.go:606,632,664,696`).
- **A tool runs as a task even with no capability at all:** the decision is
  `params.task != nil` + `execution.taskSupport` optional/required, with no capability
  check (`server/server.go:2332-2335`).
- **Half-migrated to modern.** For protocol ≥ 2026-07-28 (`mcp/version.go:58-73`)
  `tasks/list` and `tasks/result` return METHOD_NOT_FOUND "removed in protocol
  version" (`server/request_handler.go:632-641,664-675`), but `tasks/get` still
  returns bare metadata — `NewGetTaskResult(task)` (`server/server.go:2773-2789`,
  `mcp/tasks.go:90-94`), and `Task` has no `result`/`error` fields
  (`mcp/types.go:1777-1793`). On modern, a completed task's result is unreachable.
- **Panic asymmetry.** Both execution paths run in goroutines
  (`server/server.go:2521,2524`); the dedicated task-tool path recovers panics
  (`server/server.go:2550-2554`) but `executeRegularToolAsTask`
  (`server/server.go:2642-2714`) has no recover — a panicking regular tool executed
  as a task crashes the whole server process.
- **Unbounded memory without a client TTL.** Cleanup is scheduled only if the client
  sent `ttl > 0` (`server/server.go:3075-3077`); `scheduleTaskCleanup`
  (`server/server.go:3293-3320`) is the only path that deletes from `s.tasks`
  (`server/server.go:3306`). No TTL → entries live forever, one sleeping goroutine
  per task. `pollInterval` is never set by the server (`server/server.go:2501`).
- **The public client cannot complete the flow.** `CallTool` → `callToolOnce` →
  `ParseCallToolResult` (`client/client.go:765-777`, `client/mrtr.go:222-236`)
  rejects a `CreateTaskResult` as `"content is missing"` (`mcp/utils.go:885-887`);
  there is no `ResultTypeTask` constant (`mcp/result.go:12-18`). Polling helpers
  exist (`GetTask`, `TaskResult`, `WaitForTask` — `client/client.go:1105-1183`,
  `client/task_wait.go:23`) but no public API yields a task handle, even though the
  wire struct allows `params.task` (`mcp/tools.go:72`).

Lesson: capability advertising without enforcement, and a partial protocol migration
that removes the retrieval path before adding its replacement, produce tasks that
look supported and are not. Any mcprig implementation must gate on negotiated
capability and keep creation and retrieval in the same protocol generation.

## 3. go-sdk state: no tasks, no date

- Dependency: `github.com/modelcontextprotocol/go-sdk v1.9.0` (`go.mod:6`).
- v1.9.0 has no tasks methods or types (no `tasks/` anywhere in `mcp/*.go`) and no
  `extensions/` directory. Its `ROADMAP.md:28` lists "**SEP-1686 (experimental):
  Implement Tasks**" under *Experimental features*, linking issue
  [#626](https://github.com/modelcontextprotocol/go-sdk/issues/626) — **open**, created
  2025-11-07, last updated 2026-11-17, **no milestone** (GitHub API, fetched 2026-12-02).
- `main` is the same: `ROADMAP.md:28` unchanged, no task-named files in the tree, no
  `tasks/` methods in `mcp/protocol.go`; `extensions/` contains only `skills`.
- **No committed support date exists.** Anything mcprig ships before then is
  hand-rolled. The plumbing for that is already in v1.9.0 and already used here:
  `ServerCapabilities.AddExtension` (`mcp/protocol.go:2387`),
  `ClientCapabilities.AddExtension` (`mcp/protocol.go:594`), and
  `mcp.AddReceivingCustomMethod` (`mcp/server.go:2601`). The skills extension is the
  working precedent: capability via `AddExtension` (`internal/mcpserver/skills.go:34,101-109`),
  methods `skills/list` / `skills/get` via `AddReceivingCustomMethod`
  (`internal/mcpserver/skills.go:660,677`).

## 4. mcprig constraints (verified)

- **One process per set** (`codemap.md:13-17`; the panel spawns `mcprig serve --config`
  at `internal/manager/runtime.go:268`). Job state would live in that process.
- **Stateless inbound 2026-07-28**: one temporary session per POST
  (`internal/httplisten/httplisten.go:162-176`). Per-request extension capabilities fit
  this model; nothing may assume a long-lived client session.
- **Downstream stdio is pinned to 2025-11-25** (`internal/downstream/connect.go:104-115`),
  so downstream servers cannot speak the tasks extension. Async execution must be owned
  by the set process, wrapping a synchronous downstream call.
- **Call timeout ceiling 600 s**: `timeoutMs` is validated to 1000..600000
  (`internal/mcpserver/manager.go:1636-1637,1641-1650`); without it the set's
  `requestTimeout` applies (`internal/config/config.go:857`). Work longer than 10 min
  is impossible today — the core motivation for async.
- **Request body cap 4 MiB** (`internal/httplisten/httplisten.go:31`); oversized answers
  spill to the `tool-out` directory and are referenced by path/URL (`codemap.md:53-55`).
- **Rate limit per (client identity, server/tool)** (`internal/mcpserver/ratelimit.go:125-129`);
  buckets are in-memory, capped at 4096 with 10-minute idle eviction
  (`internal/mcpserver/ratelimit.go:17-30`). Polling would need its own accounting.
- **Stats are bounded and in-memory**: recent-call ring 512 (`internal/stats/stats.go:121-124`),
  latency reservoir 256 per (client, tool) (`internal/stats/stats.go:19-22`), counters
  capped at 4096 (`internal/stats/stats.go:29-32`). No persistence path exists in
  `internal/stats`.
- **A set restart loses all in-memory state** — ring, buckets, downstream sessions —
  while `tool-out` files survive on disk. A durable task store (spec MUST, §1) would
  be new machinery; an in-memory job map repeats the restart gap knowingly.
- **Untrusted stdio servers run under bwrap** (`internal/sandbox/sandbox.go:75-99`);
  a long job keeps its sandboxed child alive for the job's whole duration.

## 5. Three options

Code sizes are **rough estimates**, not measurements. Client-compatibility claims are
labelled *verified* (checked against a source) or *assumption* (not checked against a
running client).

### A. Do nothing

- Client sees: synchronous `invoke_command`, hard ceiling 600 s
  (`internal/mcpserver/manager.go:1637`). Longer work stays impossible.
- Code: 0. State/limits/stats/restart: unchanged.
- Compatibility: unchanged for every client (verified: no protocol surface changes).

### B. Own job meta-tools (`invoke_async`, `job_status`, `job_result`)

- Client sees: three more meta-tools; `invoke_async` returns a job id immediately,
  `job_status` polls, `job_result` fetches (spilling large results to `tool-out`).
  Plain core `tools/call` — no extension, no negotiation.
- Code: ~400–700 lines + tests (estimate; anchor: `invokemany.go` is 293 lines for one
  wrapper tool with per-call timeouts).
- State: in-memory job map in the set process, keyed by unguessable id; results can
  reuse `tool-out`. **Restart loses running jobs and handles** — must be documented,
  and is acceptable only because this is a private contract, not the spec's durable
  tasks.
- Limits/stats: per-client job cap and reuse of the existing rate-limit buckets
  (`internal/mcpserver/ratelimit.go:125-129`); each meta-tool call counted in the ring
  like any call. Poll storms are bounded by the same per-(client, tool) limiter.
- Compatibility: requires only core tool calling. *Assumption*: opencode, Claude and
  Cursor drive mcprig through `invoke_command` today and would see three more tools;
  not verified against running clients. No interop with future spec-tasks clients,
  but a bridge (tasks facade over the job map) can be added later.

### C. Full `io.modelcontextprotocol/tasks` extension

- Client sees: `tools/call` answered with `CreateTaskResult`, then `tasks/get` /
  `tasks/update` / `tasks/cancel` per §1; capability advertised in `server/discover`.
- Code: ~1000+ lines + tests + conformance checks (estimate). Plumbing is proven by
  the skills precedent (§3), but the spec adds what skills did not need: a **durable**
  store to satisfy the creation MUST, terminal result/error payloads inside
  `tasks/get`, TTL/pollInterval ownership, and per-request capability gating.
- State: disk-backed job store under the set's data directory (new), plus in-memory
  execution handles. Restart must keep handles resolvable — the hard part.
- Limits/stats: server-set `pollIntervalMs` and MAY-rate-limit on faster polling
  (SEP-2663); job caps and stats as in B. Downstream calls still run under the set's
  timeout and sandbox rules (§4).
- Compatibility: **verified** against the official community client matrix
  (<https://modelcontextprotocol.io/extensions/client-matrix>, fetched 2026-12-02):
  the Tasks column is empty for every listed client, including Claude (web/Desktop/Code),
  Cursor and OpenCode. *Assumption*: absence in a community matrix is not proof of
  absence in a product; no running client was tested. Today, a spec-tasks client
  cannot be assumed to exist.

## 6. Decision criterion — when to revisit

Return to this question when any of these becomes true:

1. Real calls need **more than 600 s** (the `timeoutMs` ceiling,
   `internal/mcpserver/manager.go:1637`) — then B is the pragmatic move, with the
   restart gap documented.
2. A target client **actually polls tasks** (matrix entry or a tested build) — then C
   becomes worth its durable-store cost.
3. The extension **leaves incubation**: promoted into the core protocol, or go-sdk
   ships tasks (issue [#626](https://github.com/modelcontextprotocol/go-sdk/issues/626)
   closed with a release) — then C rides the SDK instead of hand-rolled wire code.

Until then: **A**. The spec is Final but the ecosystem is not there (§5C), the SDK has
no date (§3), and mcp-go shows what half-support costs (§2).
