# manager-lifecycle Specification

## Purpose

Defines how the panel starts, stops and restarts a set, which sets come back
after a service restart, who owns the recorded set state, what the public
health probe reports, and which process holds the set's listening socket. It
covers the process supervisor and the two startup flags, not the HTTP surface
around them; crash and restart events are `notify`.

## Requirements

### Requirement: Two independent startup flags

A set MUST carry two independent boolean flags, `autostart` and `resume`, and the
boot rule MUST be: start when `autostart` is true, or when `resume` is true and
the registry's `lastState` is `running`. `autostart` wins when both are true.

#### Scenario: Resume set that was running comes back
- **WHEN** the service starts and a set has `resume: true`, `autostart: false` and `lastState: "running"`
- **THEN** the set is started

#### Scenario: Manual stop is not resumed
- **WHEN** the service starts and a set has `resume: true` and `lastState: "stopped"`
- **THEN** the set is left stopped

#### Scenario: Autostart overrides stopped state
- **WHEN** the service starts and a set has both flags true but `lastState: "stopped"`
- **THEN** the set is started

### Requirement: Manager-owned lastState transitions

The manager MUST write `lastState` as `running` after a successful start or
restart, and as `stopped` on a manual stop, on the stop performed when a server
is deleted, and on the stop caused by revoking the set's last active key. A
clean manager shutdown MUST write nothing, so a running set stays `running`.
A manual stop MUST hold the set lock while it stops the set and writes
`lastState`, so a concurrent start's `running` is not overwritten.

#### Scenario: Clean shutdown keeps running state
- **WHEN** the manager shuts down cleanly while a set is running
- **THEN** the set's `lastState` remains `running`

#### Scenario: A start racing a manual stop keeps running
- **WHEN** a start finishes while a manual stop for the same set is being recorded
- **THEN** the final `lastState` is `running` and the set stays running

#### Scenario: Unconfirmed key revocation stops the set
- **WHEN** revoking one of several keys cannot confirm the updated key list on the running set
- **THEN** the set is stopped and `lastState` becomes `stopped` so the revoked key no longer works

#### Scenario: Revoking the last key records stopped
- **WHEN** the last active key of a running set is revoked
- **THEN** the set is stopped and `lastState` becomes `stopped`

### Requirement: lastState stays inside the process

`lastState` MUST NOT be returned by `GET /api/sets` or `GET /api/state`, and the
manager MUST ignore it in create and update bodies, so a client cannot read or
forge it. `resume` MUST be returned and accepted from clients.

#### Scenario: Client cannot set lastState
- **WHEN** a create or update body carries `lastState`
- **THEN** the stored value is unchanged and the field is absent from the response

#### Scenario: Resume is public
- **WHEN** a client reads a set
- **THEN** the view carries `resume` and `autostart` and no `lastState`

### Requirement: Legacy registry compatibility

A registry file written before these fields existed MUST be read as
`resume: false` and `lastState: ""`, which keeps the previous behaviour, and the
registry `Version` MUST NOT be bumped for the new fields.

#### Scenario: Old registry opens unchanged
- **WHEN** the manager opens a registry that has neither `resume` nor `lastState`
- **THEN** sets load with both fields empty and only `autostart` decides a start

### Requirement: Data directory locked before the registry opens

`New` MUST acquire the data-directory lock before opening `registry.json`, so a
second manager on the same data directory fails without reading or writing the
registry. `Close` MUST release the lock on a clean shutdown. Every wait on the
inter-process tools/skills lock MUST be bounded by the smaller of the operation
deadline and a 10 s local ceiling (autostart, reload, key delivery and
`pruneLock`), and an expired wait MUST fail or stop the operation instead of
holding the set lock indefinitely.

#### Scenario: A second manager leaves the registry alone
- **WHEN** a second manager starts on a data directory already held by another
- **THEN** it fails to start before `registry.json` is opened

### Requirement: Start procedure and readiness

A start MUST materialize `sets/<id>/servers.json` atomically with mode `0600`
before spawning, MUST check that the set port is free, and MUST wait up to 15
seconds for the port to accept a TCP connection. A port that never opens MUST
kill the spawned process and fail the start with an error. A `servers.json`
write that committed on disk but failed its directory fsync MUST NOT fail the
start: the failure is logged with `Warn`, the quarantine cleanup still runs,
and the set is spawned. A registry write committed on disk MUST update the
in-memory registry state to the written data and return an explicit durability
error; a failed `.bak` refresh after its own rename MUST NOT block the main
registry write. During `registry.Open`, normalization/seeding writes on a
committed write MUST log `Warn` and let Open continue, while an explicit `Save`
MUST return the explicit durability error.

#### Scenario: A committed config write still starts the set
- **WHEN** `sets/<id>/servers.json` was replaced but its directory fsync failed
- **THEN** the start logs a warning, runs quarantine cleanup and still spawns the set

#### Scenario: Registry memory follows a committed write
- **WHEN** the registry write replaced `registry.json` but its directory fsync failed
- **THEN** the in-memory registry matches the written data and the operation returns an explicit durability error

#### Scenario: Open continues after a committed normalization write
- **WHEN** `registry.Open` normalizes or seeds the file and the directory fsync after rename fails
- **THEN** the warning is logged and Open continues with the written data; an explicit `Save` in the same situation returns the explicit durability error

#### Scenario: Port never opens
- **WHEN** the spawned set process does not accept on its port within 15 seconds
- **THEN** the process is killed and the start returns an error naming the set and port

#### Scenario: Config on disk matches what was started
- **WHEN** a set starts
- **THEN** `sets/<id>/servers.json` is written atomically with mode `0600` before the process is spawned

### Requirement: The listening socket belongs to the set

After the set's port accepts a connection, a start MUST confirm that the
listening socket belongs to the spawned set process. A socket held by another
process MUST kill the spawned process and fail the start with a state conflict
naming the set and the port, leaving no orphan process and no occupied port.
Where the platform does not expose socket ownership, a short grace after the
child's exit decides instead.

#### Scenario: A foreign listener blocks the start

- **WHEN** another process takes the set's port between the free check and the spawn
- **THEN** the start answers `409` naming the set and port, the spawned process is killed, and the set is not reported as running

### Requirement: Restart and stop policy

A set exit with code 0 MUST NOT be restarted. A non-zero exit MUST be restarted
after `1s << n` capped at 30 seconds, at most 5 times. A stop MUST send
`SIGTERM` to the set's process group and `SIGKILL` after 5 seconds; on Windows
the process tree is terminated through the platform Job Object instead of Unix
signals.

#### Scenario: Clean exit is final
- **WHEN** a set's process exits with code 0
- **THEN** no restart is attempted

#### Scenario: Crash budget is finite
- **WHEN** a set's process exits non-zero for the sixth time
- **THEN** no further restart is attempted and the failure is recorded

#### Scenario: Stop escalates
- **WHEN** a set is stopped and its process does not end after SIGTERM
- **THEN** the process group receives SIGKILL after 5 seconds

### Requirement: Bounded manager shutdown

A manager shutdown MUST stop every running set under one shared budget
(`DefaultShutdownBudget = 12s`, below systemd's `TimeoutStopSec=15`) for the
phases — HTTP drain, health stop and cancellation of a hung probe, browse
close, set lock wait, `SIGTERM` grace, `SIGKILL` confirmation and
notification/webhook drain — instead of one start-plus-stop budget per set. A
set that does not release its lock inside the budget MUST be killed by its
known process id, and shutdown MUST NOT leave a set process or an occupied set
port behind. The data-directory lock MUST be held until HTTP handlers have
drained or the deadline expires, then released.

#### Scenario: A stuck set does not hold the shutdown

- **WHEN** the manager shuts down while a set holds its lock past the shared budget
- **THEN** the manager exits, the set process group is killed, and the port is released

#### Scenario: The data-directory lock waits for HTTP drain

- **WHEN** the manager shuts down while an HTTP handler is still writing
- **THEN** the data-directory lock is released only after the handler finishes or the deadline expires

### Requirement: Signal death cause

When a set process exits by a signal, the manager MUST record the cause
(`убит сигналом SIGKILL` or `убит сигналом SIGTERM`) in the log (`reason`), in
the set error and in the `set.crashed` / `set.restart_failed` webhook, while
`exitCode` stays `-1` for compatibility.

#### Scenario: SIGKILL is named
- **WHEN** a set process is killed by SIGKILL
- **THEN** the log, the set error and the webhook name `убит сигналом SIGKILL`

### Requirement: Parent-death supervision across platforms

On Unix the parent MUST keep the write end of a pipe whose read end the child
(`serve` through `MCPRIG_PARENT_WATCHDOG_FD`, the guard through
`MCPRIG_WATCHDOG_FD`, fd 3) reads, so a parent killed by `SIGKILL` yields EOF
and the child stops in an orderly way; on Linux `Pdeathsig: SIGTERM` remains a
backstop. On Windows the process tree MUST be held by a Job Object with
`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, and no guard is used.

#### Scenario: SIGKILL of the parent takes the tree
- **WHEN** the set process is killed by `SIGKILL` on Linux or macOS
- **THEN** its stdio servers are stopped through the pipe watchdog and do not survive

#### Scenario: Windows tree dies with the Job
- **WHEN** a set process dies on Windows
- **THEN** closing the Job handle terminates the processes assigned to the Job (processes started before Job assignment are a documented race)

### Requirement: Reload signal support

On Unix `SIGHUP` to the set's `serve` process MUST trigger a reload whose only
acknowledgement is `reload.status`. On Windows, where `SIGHUP` cannot be
delivered, a reload MUST write `servers.json` and report
`restartNeeded: ["process"]` with an error, so the change applies on the next
start; it MUST NOT report success while the live process kept the old config.

#### Scenario: Windows reload is restart-needed
- **WHEN** a running set's config is reloaded on Windows
- **THEN** `servers.json` is written, the answer is `reloaded:false` with the reason and `restartNeeded:["process"]`, and the new config applies on the next start

#### Scenario: Post-commit reload failures are committed outcomes
- **WHEN** `servers.json` is committed and a later pre-signal step fails (nonce, `reload.request` write or `SIGHUP`)
- **THEN** the answer is `200` with `reloaded:false`, `restartNeeded:["process"]` and `конфигурация набора записана, но перезагрузка не применена: …`, not `500`

#### Scenario: Unconfirmed reload acknowledgement names itself
- **WHEN** the ack wait times out or `reload.status` cannot be read
- **THEN** the error starts with `применение перезагрузки не подтверждено: …` and keeps the cause

### Requirement: Sets without an active key do not start

A start MUST be refused when the set has no active key, because the set cannot
serve without one, and the refusal MUST be reported as a state conflict rather
than a generic failure.

#### Scenario: Keyless set refuses to start
- **WHEN** a start is requested for a set whose keys are all revoked
- **THEN** the start fails and no process is spawned

### Requirement: Health probe reflects autostart only

`GET /healthz` MUST answer `{"status":"ok","sets":N}` with `200`, and MUST answer
`503` with `status: "degraded"` only when an `autostart` set is not running. A
`resume` set that is down MUST NOT degrade the probe, and the response MUST NOT
carry set names.

#### Scenario: Dead resume set keeps health green
- **WHEN** a set with `resume: true` is stopped and no autostart set is down
- **THEN** `GET /healthz` answers `200` with `status: "ok"`

#### Scenario: Dead autostart set degrades
- **WHEN** a set with `autostart: true` is not running
- **THEN** `GET /healthz` answers `503` with `status: "degraded"`

## Sources

- `docs/history/decisions/0007-autostart-resume.md:20-66`
- `docs/en/architecture.md:34-62`
- `docs/en/panel.md:477-490`
- `docs/en/panel.md:729-737`
- `internal/registry/types.go:88-106`
- `internal/registry/store.go:570-596`
- `internal/manager/api.go:192-207` (lock taken before `registry.Open`)
- `internal/manager/api.go:318-325` (lock released in `Close`)
- `internal/manager/api.go:329-343` (Autostart)
- `internal/manager/api.go:410-421` (healthz)
- `internal/manager/api.go:1860-1898` (startSet, RestartSet)
- `internal/manager/api.go:1900-1925` (start/stop/restart action)
- `internal/manager/api.go:2196-2239` (revoking the last key stops the set)
- `internal/manager/api.go:2414-2427` (stopSets records stopped)
- `internal/manager/runtime.go:216-345`
- `internal/manager/runtime.go:395-435`
- `internal/manager/runtime.go:457-466`
- `internal/manager/setconfig.go:232-243`
- `internal/manager/api.go:1527-1532` (code-only: `id`/`token`/`lastState` dropped from create body)
- `internal/manager/api.go:1626-1630` (code-only: `lastState` dropped from update body)
- `internal/manager/runtime.go:343-392` (code: listener ownership check and its `409`)
- `internal/platform/` (OS layer: `LockFile`, `Job`, `ChildAttr`, `SyncDir`)
- `internal/manager/watchdog_unix.go`, `internal/downstream/watchdog_unix.go` (parent-death pipe)
- `internal/manager/runtime_proc_unix.go`, `internal/manager/runtime_proc_windows.go` (job/signal seams)
