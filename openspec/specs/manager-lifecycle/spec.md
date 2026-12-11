# manager-lifecycle Specification

## Purpose

Defines how the panel starts, stops and restarts a set, which sets come back
after a service restart, who owns the recorded set state, what the public
health probe reports, which process holds the set's listening socket, and which
events a crash produces. It covers the process supervisor and the two startup
flags, not the HTTP surface around them.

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

#### Scenario: Clean shutdown keeps running state
- **WHEN** the manager shuts down cleanly while a set is running
- **THEN** the set's `lastState` remains `running`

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

### Requirement: Start procedure and readiness

A start MUST materialize `sets/<id>/servers.json` atomically with mode `0600`
before spawning, MUST check that the set port is free, and MUST wait up to 15
seconds for the port to accept a TCP connection. A port that never opens MUST
kill the spawned process and fail the start with an error.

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
`SIGTERM` to the set's process group and `SIGKILL` after 5 seconds.

#### Scenario: Clean exit is final
- **WHEN** a set's process exits with code 0
- **THEN** no restart is attempted

#### Scenario: Crash budget is finite
- **WHEN** a set's process exits non-zero for the sixth time
- **THEN** no further restart is attempted and the failure is recorded

#### Scenario: Stop escalates
- **WHEN** a set is stopped and its process does not end after SIGTERM
- **THEN** the process group receives SIGKILL after 5 seconds

### Requirement: Crash events

On a non-zero exit the supervisor MUST emit `set.crashed` to the set's
configured webhook; when the restart budget is exhausted or a scheduled restart
fails, it MUST emit `set.restart_failed` instead of a second crash event. An
exit with code 0 MUST emit nothing, and a successful start MUST clear the
previous transition so the next failure is a new event. A transition MUST be
emitted once until it is cleared, and the body MUST NOT carry the set token,
environment values or the command.

#### Scenario: A crash is one event

- **WHEN** a set exits non-zero and is scheduled for a restart
- **THEN** `set.crashed` is emitted once with the set id, exit code and time, and a second non-zero exit before a successful start does not emit it again

#### Scenario: A restart failure is its own event

- **WHEN** a scheduled restart fails, or the sixth non-zero exit exhausts the five-restart budget
- **THEN** `set.restart_failed` is emitted and no second `set.crashed` follows for that transition

#### Scenario: Clean exit emits nothing

- **WHEN** a set's process exits with code 0
- **THEN** no crash or restart-failure event is emitted

### Requirement: Bounded manager shutdown

A manager shutdown MUST stop every running set within one shared budget instead
of one start-plus-stop budget per set. A set that does not release its lock
inside the budget MUST be killed by its known process id, and shutdown MUST NOT
leave a set process or an occupied set port behind.

#### Scenario: A stuck set does not hold the shutdown

- **WHEN** the manager shuts down while a set holds its lock past the shared budget
- **THEN** the manager exits, the set process group is killed, and the port is released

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
- `internal/manager/api.go:291-300`
- `internal/manager/api.go:379-391`
- `internal/manager/api.go:1841-1865`
- `internal/manager/api.go:1880-1895`
- `internal/manager/api.go:2180-2200`
- `internal/manager/api.go:2378-2395`
- `internal/manager/runtime.go:216-345`
- `internal/manager/runtime.go:395-435`
- `internal/manager/runtime.go:457-466`
- `internal/manager/setconfig.go:232-243`
- `internal/manager/api.go:1496-1501` (code-only: `lastState` dropped from create body)
- `internal/manager/api.go:1591-1599` (code-only: `lastState` dropped from update body)
- `internal/manager/runtime.go:343-392` (code: listener ownership check and its `409`)
- `internal/manager/runtime.go:407-462` (code: crash and restart-failure transitions)
- `internal/manager/notify.go:31-102` (code: event body without secrets, per-set dedup)
- `internal/manager/runtime.go:892-918` (code: shared shutdown budget, parallel close)
