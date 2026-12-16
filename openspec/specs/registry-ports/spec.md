# registry-ports Specification

## Purpose

Defines the persistent registry and the set port allocator: the published port
range, how a port is assigned, how the registry file is written and recovered,
and which single panel owns the data directory.

## Requirements

### Requirement: Published port range and allocation

The manager MUST allocate set ports from `9100`–`9199` inclusive. An omitted
`port` MUST be assigned a free port from that range, wrapping at the upper bound.
An explicit port already in use MUST be refused with `409`, and the message
depends on the path: on create `порт N занят процессом — выберите другой`
(`internal/registry/store.go:530`, `409` via `internal/manager/api.go:1512`); on
start or restart `порт N занят другим процессом…`
(`internal/manager/runtime.go:1062`).

#### Scenario: Omitted port is allocated
- **WHEN** a set is created without `port`
- **THEN** the registry assigns a free port from `9100`–`9199`

#### Scenario: Explicit busy port is refused
- **WHEN** a create body names a port another process holds
- **THEN** the answer is `409` with `порт N занят процессом — выберите другой`

#### Scenario: Allocation wraps
- **WHEN** the next port counter is at the upper bound and lower ports are free
- **THEN** allocation continues from the first port of the range

### Requirement: Test-only port shift

When `MCPRIG_TEST_PORT_BASE` is set to a usable base, the range MUST become
`base`..`base+99`; a malformed value MUST leave the published range in force.
This behaviour is code-only and is not part of the panel contract.

#### Scenario: Base shifts the range
- **WHEN** `MCPRIG_TEST_PORT_BASE=9200`
- **THEN** allocated ports fall inside `9200`–`9299`

### Requirement: One set, one port, one key, one log

Each set MUST own one port, one primary bearer key plus up to 7 further active
keys (at most 8 active keys in total; `internal/registry/keys.go:11`,
`internal/registry/store.go:622`), all of which the set serves
(`internal/registry/types.go:48-50`), and one log file at
`sets/<id>/mcprig.log`, so a set can be run alone under systemd without the
panel.

#### Scenario: Set owns its endpoint
- **WHEN** a set is created
- **THEN** it gets its own port, key and `sets/<id>/mcprig.log`

### Requirement: Durable registry writes

`registry.json` MUST be written atomically with mode `0600` via a temporary file
and rename, the previous copy MUST be kept in `registry.json.bak`, and a file
that cannot be parsed MUST be moved to `registry.json.corrupt-<unix>` before an
empty registry is started.

#### Scenario: Previous version is kept
- **WHEN** the registry is saved over an existing file
- **THEN** the previous content is in `registry.json.bak`

#### Scenario: Unparsable file is quarantined
- **WHEN** `registry.json` does not parse
- **THEN** it is renamed to `registry.json.corrupt-<unix>` and the manager starts from an empty registry

### Requirement: Single writer per data directory

The panel MUST hold an exclusive lock on `manager.pid` (`flock` on Unix,
`LockFileEx` on Windows; a non-blocking conflict MUST surface as `ErrLocked`)
through `internal/platform.LockFile` and MUST refuse to start when another panel
already holds it. The lock, not the recorded pid, MUST decide ownership, and a
clean stop MUST leave the file empty. Reading the recorded pid is best-effort:
on Windows a mandatory lock may make it unreadable, and the refusal MUST still
name the data directory.

#### Scenario: Second panel refuses
- **WHEN** a second panel starts on a data directory already locked by a running one
- **THEN** it exits with an error naming the running manager

#### Scenario: Stale pid does not block
- **WHEN** a previous panel died leaving a pid in `manager.pid`
- **THEN** a new panel starts because the exclusive lock is free

#### Scenario: Windows mandatory lock still refuses clearly
- **WHEN** a second panel on Windows cannot read the pid under the mandatory lock
- **THEN** it still refuses with an error naming the data directory

### Requirement: Set identifier is a path-safe name

A set id MUST consist of lowercase latin letters, digits, hyphen and underscore
and MUST match `^[a-z0-9][a-z0-9_-]{0,63}$`. The id is normalized to lowercase
and trimmed before the check (`internal/registry/validate.go:433`); a value that
still does not match MUST be refused with `400`.

#### Scenario: Case and edge whitespace are normalized
- **WHEN** a create body names the set `My-Lab`
- **THEN** the set is stored with the id `my-lab`

#### Scenario: Invalid id is refused
- **WHEN** a create body names the set `My Set`
- **THEN** the registry refuses it with `400` and no set is created

### Requirement: Data directory location and mode

The data directory MUST default to `$XDG_STATE_HOME/mcprig` and otherwise to
`~/.local/state/mcprig` on Unix (Windows: `%LocalAppData%\mcprig`), MUST be
created with mode `0700` (on Windows a protected DACL for the current user,
`SYSTEM` and `Administrators`), and MUST be overridable with
`MCPRIG_DATA_DIR`.

#### Scenario: Default directory is private
- **WHEN** the panel starts without `MCPRIG_DATA_DIR`
- **THEN** the state directory is created with mode `0700` under the XDG base or the home state path

### Requirement: Registry state versus client view

The registry MUST store `autostart`, `resume` and the manager-written
`lastState`, while clients MUST receive only `autostart` and `resume`.

#### Scenario: lastState stays in the file
- **WHEN** a client exports or lists sets
- **THEN** `autostart` and `resume` are present and `lastState` is not

### Requirement: Seed applies only to an empty registry

`MCPRIG_SEED_FILE` MUST be applied only when the registry holds no servers and no
sets, and a closed set created from the seed MUST get a freshly generated key.

#### Scenario: Existing registry ignores the seed
- **WHEN** `MCPRIG_SEED_FILE` is set and the registry already has a set
- **THEN** the seed is not applied

#### Scenario: Seeded closed set gets a key
- **WHEN** the seed creates a closed set
- **THEN** the set is stored with an active key and its token

## Sources

- `docs/en/architecture.md:34-36`
- `docs/en/architecture.md:61-62`
- `docs/en/install.md:206-231`
- `docs/en/cli.md:39`
- `docs/en/cli.md:157`
- `docs/en/panel.md:577-610`
- `internal/registry/types.go:21-45`
- `internal/registry/types.go:88-106`
- `internal/registry/store.go:36-60` (corrupt quarantine)
- `internal/registry/store.go:83-96` (seed only when empty)
- `internal/registry/store.go:196-250` (seed, keys for closed sets)
- `internal/registry/store.go:297-308` (atomic write, `.bak`)
- `internal/registry/store.go:726-765` (allocation, wrap, port busy)
- `internal/registry/store.go:770-790` (`nextPort`, `PublicSet`)
- `internal/registry/keys.go:11` (`MaxActiveKeys`)
- `internal/registry/validate.go:421-436` (id rule)
- `internal/atomicfile/atomicfile.go:24-56` (temp file, `0600`, rename)
- `internal/manager/api.go:174` (`MkdirAll` `0700`)
- `internal/platform/lock_unix.go`, `internal/platform/lock_windows.go` (`LockFile`/`UnlockFile`, `ErrLocked`)
- `internal/manager/lock_test.go`, `internal/manager/lock_windows_test.go` (stale pid, second holder, best-effort pid)
- `internal/manager/api.go:505-565` (`manager.pid` lock)
- `internal/registry/types.go:21-43` (code-only: `MCPRIG_TEST_PORT_BASE` shift)
