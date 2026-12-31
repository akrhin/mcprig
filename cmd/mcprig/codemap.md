# cmd/mcprig/

## Responsibility

`package main` of the single `mcprig` binary: process entry and the CLI surface;
every subcommand delegates to an `internal/` package or talks HTTP to a panel.
The nine non-test files:

- `main.go` — entry, dispatch, `serve`, `stdio`, SIGHUP reload, state/lock paths.
- `panel.go` — shared panel HTTP client (login, proxy headers, CSRF `Origin`) and
  credential flags: `-password`/`-secret` (legacy, warned on stderr because argv
  is visible in `ps`), `-password-file`/`-secret-file` (file or `-` stdin, edges
  trimmed), mutual exclusion and env fallback resolved by `resolvePanelCreds`
  (`panel.go:49-80`).
- `status.go` — one-shot panel snapshot, human table and `-json` (`usageError`
  and `—`/`ошибка: …` when `/api/calls` fails or answers `unreachable`/`errors`;
  an empty journal is not an error; `setUsage` `status.go:190`).
- `logs.go` — tail/follow of a set's or server's log via the panel; returns an
  error (nonzero exit) when writing to stdout fails.
- `warm.go` — pre-fill a set's tool cache over HTTP or in-process; a direct
  `-url` without a token tries anonymous access (`warmEndpoint` `warm.go:150`),
  an explicit unreadable `-token-file` fails before connecting, and HTTP 401
  returns the key hint (`warmConnectError` `warm.go:178`).
- `approve.go` — approve a changed tool descriptor, or with `-skill` a changed
  downstream skill manifest, through the panel API. `--skill` treats a non-empty
  `reloadError` from `/api/sets/<id>/skills/approve` as an error (exit `1`, the
  approval stays written in `skills.lock.json`; message `одобрение записано, но
  набор не применил перезагрузку: …`), uses a 30 s HTTP client timeout
  (`approveSkillClientTimeout`; tool approval keeps the default 10 s), exits `1`
  on a repeated-approval `409`, and exits `0` on `all:true` with empty `approved`.
- `auth.go` — interactive OAuth login outside any client request.
- `init.go` — print a client config fragment; writes nothing.
- `doctor.go` — read-only health report over files, registry, ports, `bwrap`:
  enabled/unusable server counts (`пригодных N`, `serverConfigProblems`
  `doctor.go:287`), `oauth.ValidateStore` per set, sandbox over config-or-registry
  servers (`effectiveServers` `doctor.go:482`), legacy token-only keys via
  `registry.CanonicalKeys`, TLS pair loading and HTTPS panel probe trusting the
  configured certificate (`panelTLSConfig` `doctor.go:658`), and the
  `MCPRIG_AUTH=off` warning driven by `AuthOff` even when a password is set.

Top-level subcommands (dispatch: `parseCommand`, `main.go:218-320`):

| command | flags (definition site) |
| --- | --- |
| `serve` (default) | `-config` main.go:128, `-version` main.go:36, `-addr` main.go:36 |
| `stdio` | `-config` main.go:187 |
| `auth` | `-set` auth.go:80, `-config` auth.go:81, `-timeout` (6m) auth.go:82; positional server name auth.go:89 |
| `approve` | `-set` approve.go:33, `-all` approve.go:34, `-skill` approve.go:35, panel flags from `panelFlags` (panel.go:36-43: `-panel`, `-user`, `-password`, `-password-file`, `-secret`, `-secret-file`); positional `server/tool` or `server/skill` approve.go:51 |
| `panel` | `-h`/`--help` prints the environment table (`newPanelFlags` main.go:137-149, `panelEnv` main.go:155-183); any other argument is a `usageError` |
| `init` | `-client` init.go:27, `-set` init.go:28, `-remote` init.go:29, `-key` init.go:30, `-key-file` init.go:31, `-binary` init.go:32, `-config` init.go:33 |
| `doctor` | `-config` doctor.go:73, `-json` doctor.go:74 |
| `warm` | `-url` warm.go:61, `-set` warm.go:62, `-all` warm.go:63, `-timeout` (2m) warm.go:64, `-token` warm.go:65, `-token-file` warm.go:66, `-config` warm.go:67, `-json` warm.go:68, panel flags warm.go:69 |
| `status` | `-set` status.go:81, `-json` status.go:82, `-timeout` (10s) status.go:83, panel flags status.go:84 |
| `logs` | `-set` logs.go:47, `-server` logs.go:48, `-n` (200) logs.go:49, `-f` logs.go:50, `-json` logs.go:51, panel flags logs.go:52 |

## Design

Argument parsing is stdlib `flag` only: one `flag.FlagSet` per subcommand with
`flag.ContinueOnError`, built by a `new*Flags` constructor returning the set and a
config struct (main.go:121-191). No third-party CLI library. `warm`, `approve`,
`status` and `logs` call `resolvePanelCreds` (`panel.go:49-80`) before the first
request: `-password` with `-password-file` (or `-secret` with `-secret-file`) is
`usageError` (`выберите что-то одно: …`), both files cannot be `-` (`--password-file
и --secret-file не могут оба читать stdin`), a legacy flag prints a warning to
stderr, and `readSecretSource` (`panel.go:82-97`) reads the file or stdin and
trims whitespace. `newPanelClient`/`panelHeaders` (`panel.go:121-240`) use the
environment only when no explicit flag (including an empty file) was given.
`parseCommand` (main.go:218-320) parses flags **once** per run and returns a
`cliCommand{mode, rest, run}` whose closure calls the matching `run*Config`
(`runServeConfig` main.go:368, `runStdioConfig` main.go:865,
`runDoctorConfig` doctor.go:86, `runLogsConfig` logs.go:56,
`runStatusConfig` status.go:96, `runWarmConfig` warm.go:81), so `-h`, bad
values and extra arguments behave the same in dispatch and execution;
`TestParseCommandFlagsOnce` covers every subcommand. The old
`runLogs`/`runStdio` wrappers were removed after the single flag parse; only
the `run*Config` entry points remain. `parseArgs` (`main.go:324`)
remains the test-facing `(mode, rest)` split. Empty argv or an argv starting
with `-` is `serve`, and that form prints the program name in help instead of
`serve`. An unknown subcommand is a `usageError`, never a silent `serve`.
`parseFlags` rejects leftover positionals (main.go:193-204), which is why
`auth` and `approve` parse inside their own `run*` — they take positional
arguments. Exit codes (`exitCode`, main.go:104-113): `0` for `flag.ErrHelp`, `2`
for `usageError`, `1` otherwise; `doctor` and `warm` problems exit `1` without
an extra line because their report is already printed.

Mode dispatch (`run`, main.go:360-366) runs the closure built by
`parseCommand`; `panel` is one call, `manager.Run(manager.FromEnv(version))`:
the panel is `internal/manager`, configured by environment rather than flags.
Layering: `cmd/mcprig` carries no protocol logic. `serve` assembles
`internal/mcpserver` (proxy) over `internal/downstream` (child processes, OAuth)
and wraps it with `internal/httplisten` (`runServeConfig` main.go:368); `status`, `logs`,
`warm`, `approve` are HTTP clients of the panel API; `doctor` reads
`registry.json`, the config and probes sockets (`auth` is
`internal/downstream` with a print-only browser, auth.go:106-113).

- **R4/R6 `doctor` (2026-12-31).** `panelTLSIdentities` (`doctor.go:672`)
  returns the configured identities: the local dial identity (`MCPRIG_HOST`
  when not wildcard/empty, else loopback) and, for an `https`
  `MCPRIG_PUBLIC_URL`, its hostname; `panelTLSServerName` (`doctor.go:692`)
  picks the first identity covered by a SAN in the leaf from
  `MCPRIG_TLS_CERT` (local preferred), falling back to the local identity so a
  mismatched certificate still fails verification. `panelTLSConfig`
  (`doctor.go:710`) pins `RootCAs` to that pair, keeps TLS >= 1.2, chain and
  hostname verification on, and never sets `InsecureSkipVerify`, so both a
  DNS-only public SAN and a local `127.0.0.1` SAN behind a TLS proxy with a
  separate public certificate pass while foreign or wrong-name certificates
  fail. `checkSandbox` (`doctor.go:459`) reports a
  problem only for enabled fail-closed bwrap (`onUnavailable=deny`/default)
  and a warning with exit 0 for disabled or `warn`/`allow` servers.
  `internal/oauth/store.go:117` reports a corrupt `oauth.json` as a safe
  format category without echoing decoder values.

## Flow

`serve` (`runServeConfig`, main.go:368): flags were parsed once by `parseCommand`
→ `-version` prints and exits → `internal/config.Load` → `slog` on stderr →
OTLP tracing when the env asks (`startTracing`, main.go:952) →
`oauth.OpenStore(stateDir())` → `downstream.Connector` with an env whitelist
(`downstream.EnvFor`) and, in `serve`, the on-disk server tails
(`conn.ServerLogs`) → `mcpserver.New` → `mgr.LockPath = lockPath()` →
`stats.NewRecorder(MCPRIG_SET)` assigned before warm-up so the panel sees schema
weight → state base `stateBase(config)` (`main.go:824`) = `MCPRIG_DATA_DIR`
when set, else the config directory, so history sits at `<base>/stats` with
`runtime.status` and `serverlogs/<name>.log` under the same base (warning only
on failure) → `startStatus` (`main.go:847`) — nothing warms at boot: the prewarm
pass runs on the client's first contact (`mcpserver.noteContact`), and
`startStatus` probes the state directory for the status file (`statusFileFor`,
`main.go:833`) and starts the idle sweep; `PrewarmOnContact = true` is set only
after `StartStatus` returns so an early read-only return stays visible to tests
→ `mgr.ToolOutURL` whenever the set has a transport token, and again on
every successful reload so the marker follows an open↔keys switch (without a
token the marker stays the local path, still with `?t=<token>`) → listen
address from `-addr`, else `transport.host`/`transport.port`, else
`127.0.0.1:9100` → `net.Listen` binds before the handler is built, and the
actual address feeds both `mgr.ToolOutBase = serveTransport(cfg, *addr, boundPort)`
(`serveTransport` main.go:636: public base, else the host `-addr` names — the
configured host when `-addr` is empty — with the bound port, else empty for the
request-Host fallback) and `httplisten.NewListening` → `http.Server` with
`ReadHeaderTimeout` 10s and `IdleTimeout` 60s but no `ReadTimeout`, because sets
stream SSE → the `SIGINT`/`SIGTERM` context is installed with
`signal.NotifyContext` before `config.Load` and `net.Listen`, so a signal in
the startup window is a graceful stop, not the default `signal: terminated`
(M3; `serveAfterListen` seam for tests) → `SIGHUP` loop (`reloadLoop`
main.go:661) → `startToolout` (`main.go:344`) → `srv.Serve(ln)` in a goroutine →
log line `прокси слушает` with the bound address and usable server count →
graceful shutdown on signal within `serveShutdownBudget` (8 s against the set
unit's `TimeoutStopSec=10`, 2 s margin; the panel budget is 12 s against
`TimeoutStopSec=15`): `ParentWatchdog(ctx)` watches fd 3
`MCPRIG_PARENT_WATCHDOG_FD` and cancels the context on parent EOF (panel died),
`srv.Shutdown` and `runCleanup` (`main.go:574`; with `cleanupPhases`: manager,
`ServerLogs.Close`, stats history, tracing, each at most once) share the
deadline; `http.ErrServerClosed` from Serve is not an error. Tests:
`cmd/mcprig/cleanup_test.go` (`TestRunCleanupHangingPhaseBounded`) and
`cmd/mcprig/shutdown_budget_test.go` (`TestWaitShutdownHonorsDeadline`,
`TestServeShutdownBudgetFitsSystemdStop` parses both deploy unit files).

`startPprof` (`main.go:47-72`) runs for any subcommand when `MCPRIG_PPROF` is set:
`MCPRIG_PPROF` must be `host:port` with a loopback host (`127.0.0.1`,
`localhost`, `::1`, `loopbackHost` `main.go:74-82`); any other host or an
unparseable value writes a warning to stderr and starts nothing. The profile
server uses its own `http.ServeMux` with the pprof handlers and a
`ReadHeaderTimeout` of 10 s. `init` (`main.go:41-43`) resets
`http.DefaultServeMux` after `net/http/pprof` registers on it at import, so the
debug handlers exist only on that loopback server, never on the global mux.

SIGHUP reload (`reloadOnce`, main.go:679; loop `reloadLoop` main.go:661): read
the nonce from `<config dir>/reload.request` before loading; `config.Load`, then
the same set-id normalization as startup (`setIDFor`, main.go:619) so a file
without `setId` never reports a spurious restart; on failure `mgr.ReloadFailed`
and the previous config keeps serving; on success `mgr.Reload` runs first —
profiles and tokens are one generation, so a key handed to the listener while
the manager still holds the rolled-back profile table would pass unprofiled —
and the auth policy reaches the listener (`handler.SetAuth`) only when
`RestartNeeded` is empty; otherwise one warning line names the fields that wait
for a set restart. Then write `<config dir>/reload.status` atomically (temp
file, 0600, rename — `writeReloadStatus`, main.go:795) with nonce, generation,
applied, restartNeeded, error. Reload ack errors: `readReloadNonce`
(`main.go:751`) returns an error for an unreadable/corrupt `reload.request`
(logged and appended to `res.Err`), and a failed `reload.status` write is
logged and appended to `res.Err`, so neither is mistaken for a timeout;
`reloadErrWithoutPath` strips the data-directory prefix from `res.Err` text
before writing `reload.status` (relative paths stay).
`stdio` (`runStdioConfig`, main.go:865) is the same assembly minus listener and
auth policy — config, tracing, OAuth store, connector (no `ServerLogs`),
manager, lock, `startStatus` (main.go:847), so prewarm-on-contact, the idle
sweep and the status file apply to stdio too, recorder labelled `stdio`, history
at `<stateDir>/stdio/stats`, tool-out sweeper, then
`mgr.Server().Run(ctx, &mcp.StdioTransport{})`.

`panel`: `cmd` loads no config; `internal/manager` reads `registry.json`, takes
a `platform.LockFile` lock on `manager.pid` in the data dir (the file stays in
place, so presence is not the lock; a second panel is refused), uses
`platform.DefaultStateDir`/`DefaultConfigDir` for default paths,
listens on `MCPRIG_HOST:MCPRIG_PORT` (default `127.0.0.1:9091`) and spawns each
set as `<MCPRIG_CLI> serve --config <set>/servers.json` in its own process group
with `MCPRIG_SET`, `MCPRIG_DATA_DIR=<data>/sets/<id>` and the parent watchdog
pipe as fd 3 (`internal/platform.ChildAttr` plus `platform.Adopt` Job on
Windows), writing set logs to
`<data>/sets/<id>/mcprig.log` and each server's stderr to
`<data>/sets/<id>/serverlogs/<name>.log` (internal/manager/setconfig.go:242-250);
this package itself writes only `reload.status`.

`auth` resolves the target (auth.go:32-59): `-set` reads
`<stateDir>/sets/<set>/servers.json` and stores the token in that same directory;
`-config` keeps the store in the caller's data dir. It prints the link, waits up
to `-timeout`, and reports whether `oauth.json` was written.
`warm` has three paths after pre-checks (warm.go:78-89): `-config` in-process via
`internal/mcpserver` (`warmLocal`, warm.go:169), `-all` from `/api/sets`
(`warmAll`, warm.go:370), else a single set (`warmOne`, warm.go:132), with `-url`
bypassing the panel or the port resolved by name (`endpointFor`, warm.go:328).
Token precedence `--token` → `--token-file` → `MCPRIG_TOKEN`
→ `~/.config/mcprig/<set>.token` (`warmToken`, warm.go:277-297); a failed set
makes the process exit `1` via `errWarmProblems` (warm.go:31).

## Integration

Internal packages here: `config`, `downstream`, `httplisten`, `manager`,
`mcpserver`, `oauth`, `stats`, `toolout` (main.go:24-32), plus `registry` and
`sandbox` (doctor.go:22-26) and `toollock` (approve.go:18). Panel API consumed
by the CLI: `POST /api/login` (panel.go:136), `/healthz`
(status.go:200), `/api/state` (status.go:123), `/api/calls?set=&limit=1`
(status.go:171), `/api/sets` (warm.go:387), `POST /api/sets/<set>/tools/approve`
or `/api/sets/<set>/skills/approve` (`--skill` picks the kind at
approve.go:52-55; the request is built in `panelApprove` approve.go:136), `/api/sets/<id>/logs` and
`/api/sets/<id>/servers/<name>/logs` (logs.go:118-120). `fetchLogs`
(`logs.go:117-143`) turns the panel's `error` field into a CLI error instead of
an empty tail, and `printLogs` prints a server's line through `safelog.Text`
(`logs.go:194-208`). Every write carries
`Origin` computed from the panel URL, because the panel's CSRF check rejects a
session cookie without it (panel.go:176, 145).

On-disk layout: config default `platform.DefaultConfigDir()/servers.json`
(`os.UserConfigDir()/mcprig`: Linux `~/.config`, macOS Application Support,
Windows `%AppData%`); state dir `MCPRIG_DATA_DIR`, else
`platform.DefaultStateDir()` (Unix: `$XDG_STATE_HOME/mcprig`, else
`~/.local/state/mcprig`; Windows: `%LocalAppData%\mcprig`); OAuth tokens at
`<state>/oauth.json` and per set `<state>/sets/<id>/oauth.json`;
approved-descriptor record at `<MCPRIG_DATA_DIR>/tools.lock.json` with the
skill record beside it (`skillsLockPath` derives `skills.lock.json` from the
same path, `internal/mcpserver/skills_quarantine.go:22-27`), empty path when the
variable is unset so a manual `serve` has no quarantine owner
(main.go:979-983); tool-out dumps under `<MCPRIG_DATA_DIR or state dir>/tool-out`
(internal/toolout/toolout.go:60-67: `MCPRIG_DATA_DIR`, else
`platform.DefaultStateDir()`, never `os.TempDir()`); warm token file
`~/.config/mcprig/<set>.token` (warm.go:307, 309). Environment read directly
here: `MCPRIG_PPROF` (main.go:48), `MCPRIG_SET` (main.go:345, 622),
`MCPRIG_DATA_DIR`/`XDG_STATE_HOME` (main.go:968-983); the full set `panel`
reads is the `panelEnv` table, which `panel -h` prints (main.go:155-183) —
OpenBao's `BAO_*`/`OPENBAO_*` arrive from `internal/manager/secrets.go:115-128`.
Also
`MCPRIG_PANEL_URL`/`MCPRIG_PORT` (panel.go:98-106), `MCPRIG_PASSWORD`
(panel.go:126), `MCPRIG_PROXY_SECRET`, `MCPRIG_USER_HEADER` (panel.go:229, 183),
`MCPRIG_TOKEN` (warm.go:304), `MCPRIG_KEY` (init.go:131), plus for `doctor`
`MCPRIG_BIND_IP`/`MCPRIG_HOST`/`MCPRIG_PORT`/`MCPRIG_PUBLIC_URL`/`MCPRIG_AUTH`/
`MCPRIG_PASSWORD_HASH` (doctor.go:88-98).
`deploy/` relation: `mcprig.service` runs `mcprig panel` with
`EnvironmentFile=~/.config/mcprig/panel.env`, `MCPRIG_DATA_DIR=~/.local/state/mcprig`,
`MCPRIG_HOST=127.0.0.1`, `MCPRIG_PORT=9091` (deploy/mcprig.service:8-12);
`mcprig-set@.service` runs `serve --config ~/.config/mcprig/sets/%i/servers.json`
with `MCPRIG_DATA_DIR=~/.local/state/mcprig/sets/%i`, the per-set state dir that
`lockPath` and the OAuth store key off (deploy/mcprig-set@.service:9-11);
`mcprig-warm.service` (installed as `mcprig-warm@.service`) runs `warm --set %i`
every ten minutes from `mcprig-warm.timer`, with
`MCPRIG_PANEL_URL=http://127.0.0.1:9091` (deploy/mcprig-warm.service:16-20).
The hidden guard mode is entered by `downstream.RunChildGuardMode(os.Args)`
before any flag parsing (main.go:87) and is reachable by no subcommand.
