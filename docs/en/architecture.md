[← Docs index](index.md)
EN · [RU](../ru/architecture.md)

This file explains how the processes fit together, why each set is its own
process, and where health, statistics and OAuth live.

# Architecture

## Layers

```text
MCP client ──HTTP/stdio──▶ set process (mcprig serve) ──stdio/HTTP──▶ downstream MCP servers
                                  ▲
                                  │ spawn, config, /stats
                            mcprig panel
```

| layer | responsibility |
| --- | --- |
| panel | registry, key issuing, supervision, secrets, HTTP API and UI |
| set process | the ten meta-tools, downstream sessions, health, counters, OAuth |
| downstream | a stdio child process (optionally wrapped in `bwrap` by `internal/sandbox`), or an HTTP MCP endpoint |

The panel is a control plane: it never proxies MCP traffic. Clients talk to
the set process directly, at `http://<host>:<port>/mcp` with the set's bearer
token (or over stdio when the client spawns `mcprig stdio`).

## One process per set

`mcprig panel` starts a set by spawning
`<cli> serve --config <dataDir>/sets/<id>/servers.json` with its own process
group, `MCPRIG_DATA_DIR` and `MCPRIG_SET=<id>`. Consequences:

- a crash or restart of one set does not affect another;
- each set has its own port (9100–9199), bearer key and log file;
- a set can be run alone under systemd, without the panel;
- a downstream stdio process is a grandchild of the panel and lives in its own
  process group: the set closes its sessions on shutdown, and every session
  signals its group — `SIGTERM`, a short wait, then `SIGKILL` — so a server that
  wraps its work (`sh -c "npx … & wait"`) takes its children with it.

The panel materializes `servers.json` atomically (`0600`) before every start,
so the file on disk is always what the running set was given. Start checks
that the port is free, spawns the process, then waits up to 15 s for the port
to accept a TCP connection.

Restart policy:

| event | behaviour |
| --- | --- |
| exit code 0 | treated as a normal exit, no restart |
| exit code ≠ 0 | restart after `1s << n`, capped at 30 s, at most 5 times |
| port never opens | process killed, `набор … не поднялся: порт … не слушает` |
| stop | `SIGTERM` to the process group, then `SIGKILL` after 5 s (on Windows the Job Object is terminated instead; there are no Unix signals) |
| signal death | recorded as `убит сигналом SIGKILL` / `SIGTERM` in the log (`reason`), set error and `set.crashed`/`set.restart_failed` webhook; `exitCode` stays `-1` |

Startup policy is two set flags. `autostart` starts the set on every service
start, even after a manual stop. `resume` starts it only when the registry's
`lastState` is `running`: a manual stop records `stopped`, while a clean
shutdown writes nothing, so a set that was running comes back. Both off is the
default and the reading of a registry written before 0.9.4 — the 0.9.3
behaviour. With both on, `autostart` wins. The registry keeps `autostart`,
`resume` and the manager-written `lastState`; clients get the first two only.

Logs are appended to `sets/<id>/mcprig.log` and rotate to `.log.1` at 5 MiB;
`GET /api/sets/<id>/logs` reads the file and keeps no in-memory copy, so a panel
restart loses nothing. A failed rotation stops the old file at the 5 MiB ceiling
instead of letting it grow: output beyond the ceiling is dropped, the cause is
reported in the set status, and opening a fresh file is retried after another
5 MiB of output.

## Reload without a restart

`SIGHUP` to a set's `serve` process makes it reread `servers.json` and answer in
`reload.status` beside the file:
`{"nonce":"…","generation":N,"at":"RFC3339","applied":[…],"restartNeeded":[…],"error":"…"}`,
written atomically (`0600`), the generation growing on every attempt — that file
is the only acknowledgement, there is no HTTP route on the process. The signal
goes to the `serve` process alone, not to its process group: stdio children have
no `SIGHUP` handler and must survive an edit of their neighbour. On Windows
there is no signal: `Reload` writes `servers.json` and answers with
`restartNeeded: ["process"]` and an error, and `POST /api/sets/<id>/reload`
answers `reloaded: false` with the cause in `reason` (details below). The supervisor
puts a random `nonce` into `reload.request` before the signal and accepts only an
ack carrying it, so a late answer to an earlier attempt is never taken for this
one; a restart removes both files, so the new process starts counting from 1.

What one reload applies:

| change | what happens |
| --- | --- |
| server added | record added, nothing connects until its first call |
| server removed | session closed, tool cache dropped |
| `command`, `args`, `cwd`, `url`, `headers`, `env`, `envAllow`, `oauth`, `sandbox` | that server's session is closed and reopens with the new fields on the next call; a call in flight to it fails instead of being drained |
| `permissions`, `enabled`, `description`, `tags` | updated in place, session and tool cache kept |
| untouched server | same record, same session, same cache |
| set `rateLimit`, `profiles` | applied in place; `requestTimeout` and `healthMonitor` are constants the manager writes and never change (`healthMonitor` is compatibility-only: the proxy never reads it, so it is neither in `applied` nor in `restartNeeded`) |
| `authToken`, `authTokens`, `allowAnonymous`, `clientNames`, `keyProfiles` | applied live: on reload the panel hands the new token list and the set's openness to the listener (`SetAuth`), and a key's profile is resolved per request — a key rotation or a switch to an open set needs no restart. The same reload also switches the `/tool-out` truncation marker to the new auth mode: a keyed set gets the absolute URL, an open set the file path with `?t=<token>`. When the same reload lists a transport field in `restartNeeded`, the listener keeps its previous tokens: profiles and tokens are one generation, so a new key never arrives without its profile and starts being accepted only after the set restarts |
| `host`, `port`, `path`, `type`, `allowedHosts`, `toolOutBase`, `setId`, `toolOutTtl`, `toolOutMax`, a `transport` block that appears or disappears | listed in `restartNeeded`, the old values stay in force (`toolOutTtl` and `toolOutMax` are read once at start) |

On Windows `SIGHUP` cannot be delivered: `Reload` writes `servers.json` for the
next start and answers honestly with `restartNeeded: ["process"]` and the error
`перезагрузка без перезапуска не поддерживается на Windows — перезапустите
набор`; `POST /api/sets/<id>/reload` answers `reloaded: false` with the cause in
`reason`, and the new `servers.json` applies on the next start (a restart-needed
change). On Unix the signal goes to the `serve` process alone, not to its
process group: stdio children have no `SIGHUP` handler and must survive an edit
of their neighbour.

A started tool call is never interrupted by a reload or a client disconnect:
once it has reached the downstream it runs to its own deadline, and its outcome
(ok or error, message within limits) reaches the journal. Only work that has not
started — queued calls, permission checks, the dial — is cancelled. A reload
retires a dropped entry at once: new calls to it get «сервер изменён
перезагрузкой конфига — вызов не выполнен, повторите», an in-flight connect is
cancelled, and the session closes after its last started call ends. There is no
fixed close window and no SIGKILL mid-call; a graceful close after the call is
fine. `Manager.Close` still closes deferred entries and waits for their closers.

`keyProfiles` is applied live: the manager reads it per request, unlike the
listener fields above. A file that does not load at all leaves the process on
the previous config with the cause in `error` and nothing in `applied`. Every
attempt writes one log line: `reload: применено N, изменено M, удалено K,
generation G`. An unreadable `reload.request` or a failed `reload.status` write
is logged and appended to the answer's `error` on the process side; when the
panel's wait times out, its `error` carries the cause if `reload.status` could
not be read or parsed and appends an error from an answer without the expected
nonce (`ответ без метки: …`). A `servers.json` or `reload.request` write that
committed on disk but failed its directory fsync does not stop the reload: the
signal is sent, the ack wait continues, and `ReloadOutcome.DurabilityError`
carries the scrubbed cause to the API. A committed `servers.json` write on
start logs `Warn` and the set still spawns; a registry write committed on disk
updates the in-memory state and returns an explicit durability error. On
`registry.Open`, normalization/seeding writes (`saveOpen`) log `Warn` and
continue on a committed write, while an explicit `Save` returns the explicit
durability error. Client-visible error texts in set views, reload answers and
history errors are scrubbed of the data-directory prefix and known secrets
(relative paths/file names stay, logs keep the full context (paths and cause) with known secrets masked); before writing
`reload.status`, `cmd/mcprig` strips the data directory from its own error text
with `reloadErrWithoutPath`.

## Lazy connections

Nothing is connected at startup. The first tool call that needs a server opens
its session; later calls reuse it. A concurrent first call shares the in-flight
connect (single-flight per server), and a failed attempt is retried on the next
call, not cached forever.

A dropped transport resets the session, so the next call dials a fresh one.
`invoke_command` repeats a call only when the request provably never reached the
downstream — the dial or the transport write failed — and never when the break
came after the request was sent: the tool may already have run, so the failure is
returned and the side effect is not performed twice. A broken transport is
dropped, so the next call reconnects.

An HTTP downstream answer that the SDK buffers — a JSON response, or an error
body even when it is SSE — is capped at 16 MiB (`MaxHTTPBodyBytes`,
`internal/downstream/limit.go`).
A larger body fails the call with `ответ слишком велик: <addr> прислал больше
<N> байт — предел тела HTTP-ответа даунстрима`, so a server cannot make the set
buffer a multi-gigabyte answer and run it out of memory. A 2xx
`text/event-stream` is read incrementally and is not bounded by that ceiling: the
SDK caps one event at 16 MiB and leaves the stream itself open for the session.

## Nested sets

A server of a set may itself be a set: another `mcprig serve` or `mcprig stdio`,
reached over HTTP or spawned as a stdio command. The config does not name the
kind; the outer process learns it from the handshake and the catalog —
`InitializeResult.ServerInfo.Name` is `mcprig` **and** `tools/list` contains
`list_servers` and `invoke_command`. A server that merely shares the name stays
a leaf, and an older set that does not know `probe` still counts as a set but is
not expanded.

```text
client ──▶ outer set ──▶ nested set ──▶ its servers
                            │
                            └── another nested set (at most two levels)
```

The servers below a nested set are addressed by path in the `server` field:
`<set>/<server>`, at most four `/`-separated segments, an exact server name
first. The outer set calls the inner `invoke_command` as a normal downstream
tool; no meta-tool of the inner set reaches the client.

| level | owns |
| --- | --- |
| outer set | address resolution, its own permission layers and the caller's profile, the descriptor lock (`<set>/<child>/<tool>`), the physical slot of the root server, its rate bucket, the timeout budget, `maxBytes` truncation (an answer the inner set truncated is restored from its dump first) and the dump file, counters |
| inner set | its own config and sessions, its own permissions and profile (checked again), rate limit, quarantine when it has a data directory, its own retry of a request that provably never left, its own counters |

The outer level never retries a path call once the request left: the inner tool
may already have run. A transport failure is reported with the full path; an
`isError` answer from the inner set is passed through as the inner set wrote it.
The outer limit bounds the whole path and the remaining time is passed inward
as `timeoutMs`, so the smaller of the two limits wins; the answer's
`_meta.timeoutMs` is the outer one.

Discovery cost is bounded:

- inventory is read with the inner `list_servers` and `probe: false`; a snapshot
  lives 60 s, an error 15 s, and one read times out after 3 s;
- the search index descends into a nested set and, when a child is itself a
  set, into its children — at most two nested levels, 8 enabled servers per
  level and 2000 documents per set; the nested set's own meta-tools are never
  indexed;
- `list_servers` with `server` expands one or two levels; `list_commands` with
  `depth: 2` inlines one level of child catalogs. `depth` is per call and has no
  config field.

A nested stdio set runs without `MCPRIG_DATA_DIR`: the prefix is reserved and
never reaches a child, so its own quarantine is off and the outer lock is the
only record. A nested HTTP set on its own host keeps its own lock, and the outer
check still runs first. The same applies to a root `mcprig stdio` started by
hand without `MCPRIG_DATA_DIR`: the lock path is empty, so the descriptor
quarantine is silently off; a set started by the panel or by `serve` with the
variable set keeps its `tools.lock.json`.

## Process supervision

A stdio server is not the direct child of the set process. On Unix the set starts

```text
<mcprig executable> child-guard --ppid N -- <server command> [arguments…]
```

(`guardArgv`, `internal/downstream/connect.go:434`), and the guard — the same
binary in a hidden mode (`RunChildGuardMode` `internal/downstream/guard.go:166`,
`GuardMain` `guard.go:30`) — starts the server with stdin, stdout and stderr
inherited, so the protocol channel is not proxied. On Windows there is no guard:
the server is started directly and its process tree is held by a Job Object.

OS primitives live in `internal/platform` (one file set per OS, selected by
build tags): exclusive file locks (`LockFile`/`UnlockFile`), file identity
(`FileIdentity`: ctime and inode, plus volume on Windows), file and directory
protection (`ProtectFile`/`ProtectDir`), default directories (`DefaultStateDir`,
`DefaultConfigDir`, `DefaultDataDir`), directory sync (`SyncDir`), child
attributes (`ChildAttr`) and the process tree (`Job`, `TerminateProcess`,
`KillGroup`, `KillPID`, `Getpgid`, `SignalOf`).

| mechanism | what it buys |
| --- | --- |
| Unix parent-death pipe: the parent keeps the write end and the child reads the read end on fd 3 — `MCPRIG_PARENT_WATCHDOG_FD` for `serve`, `MCPRIG_WATCHDOG_FD` for the guard (`newParentWatchdog` `internal/manager/watchdog_unix.go:16`, `newWatchdogPipe` `internal/downstream/watchdog_unix.go:15`) | when the parent dies, including from SIGKILL, the kernel closes the write end; `serve` sees EOF and stops in an orderly way, the guard kills its group and exits `143`. Works on Linux and macOS |
| `Pdeathsig: SIGTERM` and `Setpgid: true` on the direct child (`platform.ChildAttr`) | on Linux the kernel signals the guard when the set thread dies, as a backstop next to the pipe |
| the guard stays in the process group the set created — `setsid` would break this | one `kill(-pgid)` reaches the guard, the server and its children |
| on SIGTERM or watchdog EOF the guard kills the whole group with SIGKILL and exits `143` (`killGuardGroup` `guard.go:175`) | grandchildren of `sh -c "npx … & wait"` do not outlive a dead set |
| a server killed by SIGTERM/SIGKILL during close — the signal the set sent to the group — makes the guard take the same path: the group is killed and the guard dies of SIGKILL (`case <-done` `guard.go:122-140`) | `groupConn.Close` marks `signaled` when it sent the signal, and `closeErr` (`internal/downstream/procgroup.go:147`) silences that death, so a routine close is not logged as a failure |
| a server killed by any other signal (SIGSEGV, SIGBUS, SIGABRT, …) makes the guard exit `128 + signal` (`139` for SIGSEGV) while `killGroup` in `groupConn.Close` reaps the group | a crash is not masked: `closeErr` passes that code through and the failure stays visible |
| an external signal death of a server that the set did not signal (a third-party SIGKILL or OOM) | `closeErr` reports `сервер завершился по сигналу …` instead of treating it as a routine close |
| a normal server exit makes the guard exit with the server's code | the transport reports the real exit status |
| Windows Job Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` (`platform.Job`, `Assign`/`Terminate`/`Close`; `ChildAttr` sets `CREATE_NEW_PROCESS_GROUP`) | closing the last handle — including when the set dies — kills the process tree; `TerminateJobObject` and `TerminateProcess` replace Unix signals |

The guard wraps the sandboxed command, so a `bwrap`-confined server sits inside
the guard too. When the binary was replaced by a rename, `/proc/self/exe` ends
with ` (deleted)` and cannot be executed: the server then starts without a guard
and the set log says `child-guard недоступен: сервер стартует без сторожа`.

Known Windows limit: the Job is assigned after `os/exec` has started the process,
so a grandchild spawned before `AssignProcessToJobObject` can escape the Job;
for downstream servers the Job is assigned after the connect handshake. The Job
path (`TerminateJobObject`, `KILL_ON_JOB_CLOSE`, Job close) is exercised on
`windows-latest`; the window before `AssignProcessToJobObject` is a documented
limitation and is not reproduced deterministically by tests. On Windows `serve`
does not arm the pipe watchdog (`ParentWatchdog` returns nil) and the guard is
not used (`guardArgv` gets an empty executable).

When a set process exits by a signal, the manager takes the cause from
`platform.SignalOf` and records it as `убит сигналом SIGKILL` or
`убит сигналом SIGTERM` in the log (`reason`), in the set error and in the
`set.crashed` / `set.restart_failed` webhook; `exitCode` stays `-1` for
compatibility.

### Shutdown budget

The panel and `serve` have separate shutdown budgets, each kept below its systemd
unit: `manager.DefaultShutdownBudget = 12s` against the panel unit's
`TimeoutStopSec=15`, and `serveShutdownBudget = 8s` against the set unit's
`TimeoutStopSec=10` (a 2 s margin; `TestServeShutdownBudgetFitsSystemdStop`
parses both unit files and checks both numbers). The manager creates its 12 s
deadline once on the signal and its phases run inside it in parallel: HTTP
`srv.Shutdown`, stopping the health loop and cancelling a hung health probe
(a cancelled base returns an empty view at once), `browse.closeAll`, and
`Runtime.CloseUntil` (waiting for the set lock, the `SIGTERM` grace period, then
`SIGKILL` confirmation in the remaining budget); pending notifications and
webhooks drain with retries bounded by the remaining budget, not a fixed 3×5 s.
The data-directory lock is held until HTTP handlers have drained or the deadline
expires (`closeUntilDrained`/`finishClose`, `internal/manager/api.go:350-385`),
so a second panel cannot take the directory while old handlers still write.
`serve` and `stdio` run their cleanup — manager, `ServerLogs.Close`, stats
history and tracing shutdown — through `cleanupPhases`/`runCleanup` in the shared
8 s deadline: each phase runs at most once and a hung phase cannot block the
rest of the stop.

## Health

`list_servers` probes servers by opening a session, with:

| parameter | value |
| --- | --- |
| cache TTL | 15 s, failures included |
| timeout per probe | 15 s |
| concurrency | at most 8 probes at once |

A disabled server is not probed and reports `healthy: true`: disabled is not
the same as broken. A server with `_configError` reports `healthy: false` and
the error text without any connection attempt.

The panel's own health view (`GET /api/sets/<id>/servers`) polls the set's
`list_servers` and caches the answer for 15 s with a single-flight guard, so
opening the dashboard does not multiply probes across browser tabs.

## Statistics

Counters live in the set process (`internal/stats`): per client, server and
tool, with call/failure counts, total milliseconds, p50/p95 from a 256-sample
reservoir, and a ring of the last 4096 calls. In stdio mode the client label is
`stdio` — the transport is the only client the process has — and in HTTP mode it
comes from the `User-Agent` product token plus a 6-character fingerprint of the
presented key. Labels and tool
names are capped at 64 bytes; the number of counters is capped at 4096, the
rest collapses into `(прочее)`; error text in the ring is capped at 512 bytes.

The panel does not keep counters: `GET /api/calls` polls `GET /stats` of every
running set with a 2 s timeout and merges the answers; a stopped set is read
from its raw journal on disk over the last 7 days instead. A running set that
does not answer is reported only by id and logged at Warn; a stopped set's
journal read error is reported in `unreachable` and `errors` (local disk, so the
reason is kept). Tokens are not counted, because MCP
responses carry no standard usage field.

The panel's own requests to a set — the health probe and the live catalog the
prompt builder reads — carry two headers: `X-MCPRig-Caller: panel` and
`X-MCPRig-Service-Token: <per-set service token>`. They are counted nowhere:
no counters, no tail, no history. The set's HTTP transport marks a call as
service only when the token matches the one in its config, compared in constant
time; the recorder then skips a marked call both for the meta-tools and for
`invoke_command`/`invoke_many`. The claim header alone proves nothing: a missing
or wrong token, or no token configured on the set, is an ordinary call — it gets
the redacted `/stats` and is recorded as usual, so a key holder cannot hide its
own calls by setting the claim. The token is generated by the panel's registry
per set, kept in `registry.json` and written into the set's `servers.json` as
`transport.serviceToken` (`0600`); key holders never receive it.

## HTTP transport

Each set serves one stateless endpoint:

- `2026-07-28` per request, with the same handler answering older protocol
  versions;
- `POST` on `transport.path` (default `/mcp`) carries every MCP message;
  `GET` and `DELETE` answer `405 Method Not Allowed` (SEP-2567);
- server-to-client notifications, such as
  `notifications/resources/list_changed`, travel over a long-lived `POST`
  `subscriptions/listen` stream (SEP-2575), not over GET-SSE;
- `Host` and `Origin` checked against `allowedHosts`;
- bearer token compared with every active key's sha256 in constant time per
  element; a set serves its whole list of active keys, and the caller's
  fingerprint — hence its profile and limits — comes from the token that
  matched;
- 4 MiB request body cap;
- no read timeout (an SSE stream must not be cut), 60 s idle timeout;
- `GET /healthz` public, `GET /stats` protected by the same bearer. The full
  snapshot — client labels, upstream error texts — goes to the panel's
  authenticated service call only: the request must carry both
  `X-MCPRig-Caller: panel` and `X-MCPRig-Service-Token` with the set's token
  (sent by the manager that polls a set), compared in constant time. A claim
  alone earns nothing: no configured token, a missing header or a wrong one
  answers the redacted snapshot — counters and latencies stay, client labels
  become `(аноним)` and error texts are dropped; the caller's tool calls are
  recorded as usual ([panel.md](panel.md#health)).

## OAuth

The client-side flow runs inside the set process and only when a downstream
answers 401 or 403. It is an authorization-code flow with PKCE; dynamic client
registration, code exchange and refresh are handled by the MCP SDK
(`golang.org/x/oauth2` underneath).

| item | value |
| --- | --- |
| redirect listener | `127.0.0.1:<callbackPort>`, default 8947 |
| redirect URI | `http://` on a loopback host (`127.0.0.1`, `localhost` or `::1`) with `<port>`, overridable within that rule; the panel substitutes its own callback address (possibly `https`) |
| default port | fixed on purpose: some authorization servers only accept a hand-registered URI |
| token storage | `<data dir>/sets/<id>/oauth.json` for a set the panel runs, `<data dir>/oauth.json` for a standalone `serve`/`stdio` (`0600`); client registrations in `oauth-clients.json` beside it |
| token key | first 32 hex of `sha256(serverName + "\x00" + serverURL)` |

The panel runs the same flow for a person at a browser: **authorize** in the
server row, the link in a dialog, and the code arrives at `GET
/oauth/callback` of the panel's own address. The panel then restarts the set,
because a running process reads its token at start. A panel login is bound to
the set's instance (`Set.Instance`): per-set lock serializes publishing `pending`
(recheck + publish; delayed stale POST answers `404`), the pre-`oauth.OpenStore`
check (stale login creates no set directory), the `OpenStore` critical section
(DELETE/CREATE waits for it), the post-open recheck, token/client writes and
restart, so a login that finishes after DELETE/CREATE cannot write
`oauth.json`/`oauth-clients.json` for or restart the new set; flow state is
keyed by instance (new set status `idle`; an old completion cannot overwrite a
new pending flow), and the new set never inherits the old OAuth account.

The listener binds nothing until a token is actually needed. Tokens survive a
restart, so a refresh does not require the browser again.

## Tracing

A client may send a W3C `traceparent` in the `_meta` of its request (SEP-414).
It is accepted only if it validates: version `00`, 32 hex trace-id, 16 hex
parent-id, 2 hex flags with no `ff`, non-zero ids. A malformed one is dropped
silently: the call runs without a trace, because a broken header is not a
client error.

One `tools/call` makes one span, `mcp.tool.call`, carrying `mcp.tool.name`,
`mcp.server.name`, `mcp.command.name`, `mcp.tool.outcome` (`ok`, `error`,
`blocked` by policy) and `mcp.trace.source` — `client` when the caller's trace
was continued, `proxy` when it starts here. A downstream connection is
`mcp.server.connect`, a config reload `mcp.reload`. Spans hold names only: a
key, its fingerprint and its token never reach a span, so a client-sent trace
is not audit evidence.

The client's `traceparent` becomes the parent of that span, and the span's own
id goes down to the upstream in the `_meta` of every `invoke_command`,
`read_resource` and `get_prompt`: the caller's trace continues through the
proxy into the server. Nothing else from the client's `_meta` is forwarded — it
belongs to the caller, not to the upstream.

Spans are exported over OTLP/HTTP when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.
Without it no provider is installed: nothing is recorded, no connection is
made, and only the `traceparent` forwarding stays, on ids minted for it. The
environment is in [configuration.md](configuration.md#tracing).

## Search path

`search_tools` turns a task in words into one ready call. The lexical layer
always runs; the two external layers are optional.

1. **BM25F** scores the tool names, descriptions, server names and aliases of the
   set's whole catalog: one BM25 per field, weights name ×3, server ×2,
   description ×1, `k1 = 1.2`, `b = 0.75`, IDF counted per catalog.
2. **Dense (optional)** ranks the catalog by cosine from an OpenAI-compatible
   embeddings endpoint and drops every candidate below `0.2`; `vector_cache`
   keeps the catalog vectors on disk, so a restart does not pay the full
   computation.
3. **RRF** fuses the two lists when dense ran: each contributes its top 30,
   `k = 60`.
4. **Rerank (optional)** gives the pool (up to 30 lexical, up to 60 fused when
   dense ran) to a deciding model, which picks one candidate and lifts it to the
   front. Descriptions reach it quoted and
   marked as untrusted data, so a tool description cannot inject an instruction;
   a failed or out-of-pool pick changes nothing.
5. The answer is a ready `{server, command_name, parameters}` call with a
   placeholder for every required argument.

The answer reports each external layer as `off` (not configured), `applied`,
`warming` (catalog vectors are being computed in the background and the answer
is lexical), `skipped` (nothing to rank), or `unavailable` (the endpoint failed
and the order already computed stands). Every failure keeps the order computed so
far: BM25F alone, or the fused list once dense has run. After
a failed catalog warm-up or rerank call that layer waits (30 s, doubled to
5 min); the other keeps working. The pipeline of one search shares a 10 s budget, dense
calls and rerank included; the lexical catalog is outside it, because a cold
`npx` can take longer.

The picture is in
[diagrams/mcprig.search.en.html](../diagrams/mcprig.search.en.html).

## See also

- The same picture as a diagram: interactive in
  [diagrams/mcprig.architecture.en.html](../diagrams/mcprig.architecture.en.html),
  raster in
  [diagrams/mcprig.architecture.en.png](../diagrams/mcprig.architecture.en.png).
- Two more pictures: [what changes with an endpoint](../diagrams/mcprig.why.en.html)
  and [what one binary does](../diagrams/mcprig.capabilities.en.html).
- [alternatives.md](alternatives.md) — the same features next to other proxies,
  plus the limits this architecture buys.
- [configuration.md](configuration.md) — the per-set config this process reads.
- [meta-tools.md](meta-tools.md) — the surface a client actually talks to.
- [skills.md](skills.md) — the skills a set serves over the MCP extension,
  including the files a server ships in its own directory.
- [panel.md](panel.md) — the manager's HTTP API and UI.
- [dev/development.md](dev/development.md) — the gates that keep this design honest.
