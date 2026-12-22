# internal/downstream/

## Responsibility

Opens MCP client sessions to downstream servers — local stdio processes and
remote HTTP endpoints — and owns what must survive that process: env allowlist,
sandbox argv, child-guard supervisor, group teardown, stderr, OAuth wiring.

- `connect.go:27` `Connector` is the entry point; `Connect` (`connect.go:87`)
  returns an `*mcp.ClientSession`; `SetOAuth` (`connect.go:85`) replaces the
  set-wide OAuth block atomically for subsequent dials.
- `rawtools.go:22-95` keeps each server's last `tools/list` as exact bytes:
  `rawToolSchemas` holds `map[tool]json.RawMessage`, `remember` (`:27`)/
  `rememberResponse` (`:57`) parse the answer, `of` (`:77`) serves it.
  `Connector.InputSchemas` (`:93`) hands it to the set, whose SDK-decoded
  `inputSchema` has already lost every digit above 2^53.
- `skills.go:18-46` holds the shared skills domain types (`SkillManifest`,
  `SkillFrontmatter` with `Clone()`, `SkillResourceRef`) and `:53-98` the
  adapters to the SDK's `extensions/skills` wire types (`ManifestFromSkill`,
  `ListSkillsPage`); `RegisterSkillsClient` (`skills.go:99`) adds the
  `skills/list` and `skills/get` sending methods through `skills.AddMethods`.
  `internal/mcpserver` reuses `SkillFrontmatter` and `SkillResourceRef` through
  type aliases.
- `guard.go:24` `GuardMain` is the `mcprig child-guard [--ppid N] --` supervisor mode.
- `serverlog.go:20` `ServerLogs` keeps the on-disk tail of each server process's
  stderr: one file per server under `serverlogs/`, opened lazily by `Writer`.

## Design

**Connector is a value, not a manager.** Policy arrives through fields, so
`serve`, the panel manager, probe, browse and `warm` each build their own
(`connect.go:27-80`): `Env` (nil = caller's environment — the
`manage`/`serve` path), `OAuth`+`Store` (nil store = flow off),
`Browser`, `Authorize` (panel login), `SingleAuthorization`,
`OnSandboxFallback`, `OnSandboxApplied`, `OnToolsChanged`, `ServerLogs`
(nil = stderr only in the start error's tail). The set-wide OAuth block is an
`atomic.Pointer[oauthOverride]` updated by `SetOAuth` (`connect.go:81-85`):
`oauthBlock` (`connect.go:179-186`) merges the current snapshot under the
server's own block, so a reload reaches new dials while existing sessions keep
their handler until reconnect.

**Two transports, one switch.** `transport` (`connect.go:188`) serves stdio and
`config.TransportHTTP`. Remote is `mcp.StreamableClientTransport` (`:244`) with
headers injected per RoundTrip (`withHeaders:390`) and a `SameHostRedirect` guard
(`:351`): Authorization would leak to another host on a cross-host redirect, and
a redirect from `https` to `http` would expose it in clear text, so both are
refused; `http` → `https` is allowed, host and port must match, at most 10 hops.
`withHeaders` applies configured headers only to the original request
(`r.Response == nil`) and clones it; redirect hops get no `Authorization` or
custom headers. `OAuthHandler` is set only when non-nil (`:278`) —
a typed-nil interface would make the SDK call `TokenSource` on nil. The response
body is capped by `MaxHTTPBodyBytes` (16 MiB, `limit.go`): the SDK reads
`application/json` and error bodies whole through `io.ReadAll`, while a 2xx
`text/event-stream` is parsed incrementally and is not cut by the cap.
`HTTPTransport` (`transport.go:17`) is the shared client to the set's own
endpoint (health probe, prompt catalog, `warm`): bearer token per RoundTrip,
the same `SameHostRedirect`, no standalone SSE; an optional service-caller
value marks panel calls. Its buffered body carries the same cap as the remote
transport — `limitHTTPBody` (`transport.go:21`, `MaxHTTPBodyBytes` 16 MiB in
`limit.go:14`) — so a set cannot make the panel read an unbounded answer into
memory.

**Schemas outlive the SDK's float64.** The SDK unmarshals `Tool.InputSchema`
into `map[string]any`, so a number above 2^53 is rounded before the set can
mask it; `rawToolSchemas` (`rawtools.go:22`) keeps the bytes instead.
`InputSchemas` (`:93`) exposes them. HTTP peeks the request body for
`tools/list` (`peekToolsList` `:124`) and tees the response through
`rawToolBody` (`:142`), parsing an SSE event at its blank line (`:190`,
`sseData` `:238`) before the SDK closes the body; capture stops at
`MaxHTTPBodyBytes`. stdio wraps the connection (`rawToolTransport` `:258`) and
records on `Read`/`Write` (`rawToolConn` `:272`); `DropResponse` is forwarded
(`:316`) so peer cancellation still works. The wrapper is stdio-only: on HTTP it
would hide the SDK's unexported `clientSessionUpdated` interface and stop the
legacy SSE notification stream.

**Protocol is pinned for stdio only.** `legacyProtocol = "2025-11-25"`
(`connect.go:120`, via `connectOptions:136`): SDK ≤ 1.9 servers lack
`server/discover` (SEP-2575) and die on it; `initialize` is universal.

**Skills methods are registered before the dial.** `Connect` (`connect.go:87`)
calls `RegisterSkillsClient` right after `mcp.NewClient` (`connect.go:96`) and
before `client.Connect` (`connect.go:110`): without it `CallCustomMethod`
refuses `skills/list` and `skills/get`, and a downstream server's skills become
unreachable. The domain manifest lives here rather than in `internal/mcpserver`
because that package imports this one and the reverse would be a cycle; the
wire types are the SDK `extensions/skills` ones, converted on the way in.
`SkillFrontmatter.Clone()` deep-copies the frontmatter map before a consumer can
alias an owner snapshot, and `internal/mcpserver` reuses the domain types by
alias instead of copying them.
`ListSkillsPage` calls the method directly instead of `skills.ListPage` so one
bad entry is skipped by mcprig's gate with a reason rather than failing or
deduplicating the whole page.

**Process shape: set → guard → server, each in its own group (Unix).** On Unix
the set's direct child is `os.Executable()` running `child-guard --ppid <set pid>
-- <argv>` (`guardArgv`, `connect.go:434`); `childAttr` (`procattr.go`) delegates
to `platform.ChildAttr()` (`Setpgid`, plus `Pdeathsig: SIGTERM` as a Linux
backstop). The parent keeps the write end of a watchdog pipe and passes the read
end as fd 3 (`MCPRIG_WATCHDOG_FD`, `watchdog_unix.go`; `connect.go:259-271`), so
a parent killed even by `SIGKILL` yields EOF in the guard (`guard.go:117-122`),
which kills the group and exits `143`; on Windows `newWatchdogPipe` returns nil
and `guardArgv` gets an empty executable, so the server starts directly and is
attached to a Job Object (`procgroup_windows.go:16`, `platform.Adopt`,
`KILL_ON_JOB_CLOSE`). Known race: the Windows Job is assigned after the connect
handshake, so a process started before assignment can escape it. The guard
compares its actual ppid with the pid the set named, not with 1: inside a
container the set itself is PID 1 and alive. A replaced binary —
`/proc/self/exe` ending in " (deleted)" — skips the guard with a warning
(`connect.go:220-230`, `fileExists:442`).

**Sandbox is an argv prefix, fail-closed.** `sandbox.Wrap` (`connect.go:180`)
returns `Result{Argv, Applied, Reason}`; a deny refusal reports the reason via
`OnSandboxFallback` then fails, so `list_servers` never claims bwrap (`:180-201`).

**Server stderr also lands in a file the panel can read.** `Writer`
(`serverlog.go:77`) returns nil for a server whose name breaks the path pattern,
creates `serverlogs/<name>.log` 0600 in a 0700 directory (`serverlog.go:87-117`),
opens it `O_CREATE|O_WRONLY` without `O_APPEND` and seeks to the end explicitly
(`serverlog.go:99-111`): on Windows Go opens `O_APPEND` without `GENERIC_WRITE`,
so truncating an open tail failed with access denied; only one `serverLog`
writes under its lock. It writes through an `io.MultiWriter` together with the
in-memory tail (`connect.go:227-231`);
the child's `cmd.Stderr` is wrapped in `stderrSink` (`connect.go:297`), which swallows write errors so a
log-disk fault cannot break the stderr drain or the child's `Wait`.
A launch marker `— запуск <time> —` is written when the file is opened and on
every reattach (`serverlog.go:125,132,139-149`); the file is capped at
`serverLogLimit` 256 KiB (`serverlog.go:42`) by `resetFile`
(`serverlog.go:188-198`) — `Truncate(0)` then `Seek(0, io.SeekStart)` (without
the seek the next write would go to the old offset) — followed by a fresh
marker (`serverlog.go:222-239`), a single `Write` longer than the cap keeps its tail
(`serverlog.go:219-221`), and the tail is then cut to the room the marker left so the file
ends exactly on the ceiling, not its own length over it (`serverlog.go:230-235`); a failed
truncation sets `broken`, which stops writing instead of growing without bound
(`serverlog.go:236-239`). `Write` reports its own loss: a dropped
head returns `io.ErrShortWrite`, a `broken` log returns `io.ErrClosedPipe`, and a
write error is logged and returned (`serverlog.go:211-255`). The warning includes the
underlying error text (`safelog.Value`), and `markStartLocked` counts the bytes
partially written before a failure instead of leaving `size` unchanged.

**Teardown kills groups, not pids.** `groupTransport.Connect` (`procgroup.go:30`)
records `pgid = Command.Process.Pid` (the child leads its own group) and adopts
the Windows Job (`adopt`) or keeps the guard watchdog write-end; `groupConn.Close`
(`:85`) waits up to `closeGrace` 3 s after stdin closes, then signals the group
(SIGTERM / `Job.Terminate`), waits `groupGrace` 1 s, then SIGKILLs, grace zeroed
when the context already expired. `Close` marks `signaled` when it sent the
signal; `closeErr` (`procgroup.go:128`) treats a signal death during its own
close as nil, but an external signal death (a third-party SIGKILL/OOM) returns
`сервер завершился по сигналу …`; other signals from the guard arrive as
`128 + sig`. `groupAlive` is per-OS (`procgroup_linux.go` reads
`/proc/<pid>/stat` and ignores zombies; `procgroup_other_unix.go` uses
`kill(-pgid, 0)`; `procgroup_windows.go` uses `OpenProcess` +
`WaitForSingleObject`). `ServerLogs.Close` (`serverlog.go`) closes open tails
and is called by `Manager.Close` on Windows/dir removal.

**Env is an allowlist, and reserved names never leave.** `baseEnvKeep`
(`env.go:14`) is `PATH HOME LANG TZ TMPDIR NODE_EXTRA_CA_CERTS` plus the proxy
address variables and, on Windows, the Windows system/profile variables
(`SYSTEMROOT`, `COMSPEC`, `PATHEXT`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`,
`TEMP`, `TMP`, `SYSTEMDRIVE`, `WINDIR`, `ProgramFiles`, `ProgramFiles(x86)`,
`ProgramData`, `NUMBER_OF_PROCESSORS`, `PROCESSOR_ARCHITECTURE`); prefixes
`LC_ XDG_ SSL_` (`env.go:24`) always pass; `EnvAllow` adds named host variables
(`envSelect:66`, names matched case-insensitively on Windows via `envKept`);
manager-owned names are filtered both ways (`withoutReserved`, `connect.go:357`;
`reservedName` → `config.ReservedEnvName`, now case-insensitive). Proxy
`http_proxy`/`https_proxy` values have `user:pass@` stripped unless the name is
listed in `envAllow` (`stripProxyUserinfo`); a malformed proxy URL containing
`@` is dropped whole (fail-closed,
`TestEnvDropsMalformedProxyWithCredentials`). Server `env` wins over the inherited
base (`connect.go:238`). Windows-teardown tests (`procgroup_windows_test.go`):
`TestWindowsGroupConnCloseKillsTreeAndClosesJob` and
`TestCloseErrWindowsInitiatedExitCodeOne`.

**Failures carry the child's own words.** Go sends a child's stderr to /dev/null,
so a bwrap/npx startup failure surfaces as bare EOF; `stderrTail`
(`connect.go:272`) keeps the last 4096 bytes (`:277`) and `Connect` appends them
to the error, scrubbed by `config.ScrubSecrets` (`:104`).

## Flow

Stdio child start (`Connector.Connect` → session):
1. `transport` → `sandbox.Wrap(srv, srv.Command)` (`connect.go:180`); deny →
   `OnSandboxFallback` + error; `Reason` → warn log + `OnSandboxFallback`;
   `Applied` → `OnSandboxApplied` (`:189-201`).
2. `os.Executable()` (`:209`) → `guardArgv` prepends `<exe> child-guard
   --ppid <pid> --` (`:387`); missing exe → server without guard.
3. `exec.CommandContext(context.WithoutCancel(ctx), …)` (`:219`): context values
   kept, cancellation not — the server outlives the request; plus
   `cmd.Dir = srv.Cwd`, `cmd.SysProcAttr = childAttr()`, and
   `cmd.Stderr = io.MultiWriter(tail, ServerLogs.Writer(srv))` (`:227-231`).
4. `cmd.Env = withoutReserved(base) + flatten(srv.Env)`, base being `c.Env(srv)`
   or `os.Environ()` (`:234-238`).
5. `groupTransport{CommandTransport{Command: cmd}}` returned (`:239`); the SDK
   starts the process inside `groupConn.Connect` and yields a session.
6. Close: stdin closes → up to 3 s grace → SIGTERM group → 1 s → SIGKILL group
   (`procgroup.go:50-75`); the child's death by the signal the set sent is not
   an error (`closeErr`, `:82-91`).

Guard mode (`RunChildGuardMode`, `guard.go:116`, from `cmd/mcprig/main.go:79`):
1. SIGTERM handler installed first (`guard.go:27-29`), `--ppid` parsed and `--`
   stripped (`:31-43`).
2. `Getpgid(0)` (`:49`); a named ppid that no longer matches, or the bare
   `Getppid() == 1` case, kills the group and exits 1 (`:56-64`).
3. Child inherits stdin/stdout/stderr (`:69-71`) — the protocol pipe is not
   proxied; SIGTERM → `killGuardGroup` (`-pgid` when the guard leads the group,
   else the direct child only) → exit 143 (`:84-88`). In the `case <-done` branch
   (`:89-108`) a child killed by SIGTERM/SIGKILL — the signal the set itself sent
   during teardown — re-runs that path: `killGuardGroup`, the guard dies of its
   own SIGKILL, and `closeErr` (`procgroup.go:82-91`) silences the `-1` exit, so a
   normal close is not logged. Any other signal is a crash and is not masked: the
   guard exits `128 + signal` (`139` for SIGSEGV, `:103-105`), which `closeErr`
   passes through, while `killGroup` in `groupConn.Close` reaps the group. A
   normal exit propagates the child's code (`:108`).

Remote HTTP: `StreamableClientTransport` + header round-tripper +
`SameHostRedirect` → `oauthHandler` (`connect.go:322`) → `OAuthHandler` only when
non-nil; `ClientOptions` (`connect.go:160`) always sets an explicit empty
`Capabilities` — with nil the SDK advertises client roots with `listChanged:true`
and the set serves none — and points `ToolListChangedHandler` at
`OnToolsChanged`, which drops the set's cached `tools/list`.

## Integration

Consumers (`_test.go` excluded):
- `internal/mcpserver/manager.go:169` `New` — default connector
  `&downstream.Connector{Version: version, Env: downstream.EnvFor}` (`:173`).
- `internal/mcpserver/skills_downstream.go:1037` `skillsOf` and `:1379`
  `readSkillResource` read `ListSkillsPage` from this package and
  `sess.ReadResource`.
- `internal/manager/probe.go:86` `connectorForServer` — the one connector probe and
  browse share: `managerEnv(sec)` plus the set's OAuth store (`Store`), with an
  `Authorize` that fails fast so a probe never opens a browser. Call sites are
  `probe.go:82` and `browse.go:168`.
- `internal/manager/runtime.go:961` `childEnv(servers, sec, refs)` — merges
  `BaseEnv()` and `EnvFor(srv)`, then resolves `${VAR}` chosen by `refs`: the set
  passes `envRefs` (env, headers, url, command, cwd), probe/browse pass
  `envValueRefs` (env/header values only, matching what the set expands).
- `internal/manager/oauth.go:118` — connector whose `Authorize` delegates the
  redirect to the panel's HTTP server.
- `cmd/mcprig/main.go:79` `RunChildGuardMode(os.Args)`; `:332`, `:668` — `serve`
  and `stdio` connectors with `OAuth: cfg.OAuth, Store: store, Env: downstream.EnvFor`;
  only `serve` attaches a file tail (`conn.ServerLogs = downstream.NewServerLogs(...)`,
  `:335`), because the panel is what reads it.
- `cmd/mcprig/auth.go:106` — CLI authorization, `SingleAuthorization: true`, a
  `Browser` printing the URL; `cmd/mcprig/warm.go:178` — warm-up connector.
- Tests in `internal/sandbox`, `internal/mcpserver`, `internal/manager` and
  `cmd/mcprig` call `RunChildGuardMode` in `TestMain`.

Dependencies: `github.com/modelcontextprotocol/go-sdk/mcp` (v1.9.1-0.20261127104346-48c1dd0dd3b1),
`internal/config` (Server/OAuth/transport, `ReservedEnvName`, `ScrubSecrets`),
`internal/sandbox` (`Wrap`), `internal/oauth`, `internal/platform` (ChildAttr,
KillGroup, SignalOf, Job, FileIdentity). Footprint: no files; spawns processes,
reads `/proc/<pid>/stat` on Linux (`procgroup_linux.go:15`). Platform split:
`platform.ChildAttr` (Pdeathsig+Setpgid on Linux, Setpgid on other Unix,
CREATE_NEW_PROCESS_GROUP on Windows, `childattr_*.go`); the Unix parent-death
pipe (`watchdog_unix.go`; `procgroup_unix.go` is a no-op `adopt`) vs the Windows
Job Object (`procgroup_windows.go`, `watchdog_windows.go` returns nil; no guard,
a documented Job-assignment race), and per-OS `groupAlive`
(`procgroup_linux.go`, `procgroup_other_unix.go`, `procgroup_windows.go`).
