# sandbox Specification

## Purpose

Defines the launch and runtime contract of a stdio server that carries a
`sandbox` block: the bubblewrap mount tree, the network choice, the resource
limits applied inside the namespace, the policy for an unavailable bubblewrap,
the one-per-process probe and the loader/prlimit paths. The block's file shape,
defaults and validation are owned by the `config-format` spec; this spec covers
what happens when the block is launched. The rules for an `untrusted` server are
likewise owned by `config-format`.

## Requirements

### Requirement: bwrap by default

A stdio server carrying a `sandbox` block SHALL run under bubblewrap with every
default; `"sandbox": {}` is enough and means `mode: bwrap` with the defaults
owned by `config-format`. A server without the block MUST NOT be isolated.
`mode: none` MUST turn isolation off and leave the block's limits and mounts
unapplied, and MUST cost the `sandbox.mode=none: лимиты и монтирования из блока не применяются` warning — defaults count as limits, so every `mode: none` block warns.

#### Scenario: Empty block

- **WHEN** a stdio entry carries `"sandbox": {}`
- **THEN** the server starts under bubblewrap with every default, `list_servers` reports its isolation as `bwrap`, and the child's stdin/stdout still carry the stdio transport

#### Scenario: No block

- **WHEN** a stdio entry has no `sandbox` block
- **THEN** the command runs as written, with no mount tree, limits or namespace, and no isolation marker

#### Scenario: Isolation off

- **WHEN** the block sets `mode: none`, with or without other fields (a bare `{"mode": "none"}` included)
- **THEN** the server starts unconfined, no limit or mount is applied, and `mcprig doctor` reports `sandbox.mode=none: лимиты и монтирования из блока не применяются`

### Requirement: Mount tree

The server SHALL get its own mount tree with a read-only root (`--remount-ro /`),
and private `/tmp`, `/proc` and `/dev`. `ro` paths MUST be mounted read-only and
`rw` read-write, with `rw` winning on the same path. Mounts MUST be ordered
parent before child, so `rw` under an `ro` root works and the reverse stays
read-only. A missing default is skipped while a named path must exist at start.
A path MUST be absolute and clean, and one that climbs out with `..` MUST be
refused.

#### Scenario: rw under ro

- **WHEN** `ro` names `/data` and `rw` names `/data/cache`
- **THEN** `/data` is read-only except `/data/cache`, which the server can write; the reverse (rw root, ro child) leaves the child read-only

#### Scenario: Missing path

- **WHEN** `rw` names a path that does not exist
- **THEN** the server fails at start with `sandbox: путь "<path>" не существует`, while a missing default such as `/lib64` is skipped

#### Scenario: Climbing path

- **WHEN** a configured path still carries `..` after cleaning
- **THEN** the launch is refused with `sandbox: путь "<path>" должен быть абсолютным и без «..»`

#### Scenario: Explicit ro replaces the defaults

- **WHEN** `ro` lists only `/data`
- **THEN** `/data` and the loader paths are mounted and a default path such as `/etc/passwd` is absent

#### Scenario: Only mounted paths exist

- **WHEN** the sandbox is entered
- **THEN** `/home` is absent unless the `cwd` (mounted read-only) or an `ro`/`rw` path lies there, and `/proc/1/root` is the sandbox's own root, not the host's

### Requirement: Network

`network: none` (the default) MUST unshare the network namespace, so the server
has no host network. `network: allow` MUST keep the host network namespace.
There MUST be no per-host allowlist: egress is either all or nothing.

#### Scenario: Network none

- **WHEN** `network` is `none`
- **THEN** the process cannot reach the host's interfaces or its loopback services

#### Scenario: Network allow

- **WHEN** `network` is `allow`
- **THEN** the host network namespace is kept and the server reaches the same addresses as the set

#### Scenario: No partial egress

- **WHEN** an operator wants exactly one host reachable
- **THEN** no configuration permits that; only `allow` opens all egress

### Requirement: Resource limits

Limits SHALL be applied inside the namespace through `prlimit`: `memoryMb`
MUST become `RLIMIT_AS`, `pids` MUST become `RLIMIT_NPROC`, and `tmpMb` MUST
size the `/tmp` tmpfs and become `RLIMIT_FSIZE`. `timeoutSec` MUST be the
deadline of one tool call under `mode: bwrap`, even when isolation was not
applied. Zero MUST mean the default, so a limit cannot be turned off; a
negative value is a config error. CPU, whole-subtree memory and network egress
MUST NOT be limited.

#### Scenario: Virtual memory and pids

- **WHEN** the limits are on
- **THEN** the child sees `RLIMIT_AS` of `memoryMb` MiB and `RLIMIT_NPROC` of `pids`, set by `prlimit` inside the namespace

#### Scenario: File size

- **WHEN** `tmpMb` is 128 and the server writes a larger file into an `rw` directory
- **THEN** the write fails with `EFBIG`, and `/tmp` is a 128 MiB tmpfs

#### Scenario: Timeout without isolation

- **WHEN** bubblewrap was unavailable and `onUnavailable` let the server run unconfined, and a call runs longer than `timeoutSec`
- **THEN** the call is cut with `таймаут 30s (песочница)` and the session is reset

#### Scenario: Zero means the default

- **WHEN** `memoryMb`, `pids`, `tmpMb` and `timeoutSec` are all `0`
- **THEN** the limits are 2048 MiB `RLIMIT_AS`, 256 `RLIMIT_NPROC`, a 128 MiB `/tmp` tmpfs with `RLIMIT_FSIZE`, and a 30 s call deadline

### Requirement: Unavailable bubblewrap policy

`onUnavailable` MUST decide what happens when the probe fails: `deny` (the
default) MUST refuse the server fail-closed with `sandbox unavailable: <reason>`
and the server MUST NOT start; `warn` and `allow` MUST start it unconfined with
the original argv and MUST report the degradation — `без изоляции: <reason>` on
the server and a warning in the set log. An `untrusted` server accepts only
`deny`, enforced at load by `config-format`, so it MUST never run unconfined.

#### Scenario: deny refuses the start

- **WHEN** bubblewrap is unavailable and `onUnavailable` is `deny`
- **THEN** the connection is refused with `sandbox unavailable: <reason>` and no process is started

#### Scenario: warn or allow runs unconfined

- **WHEN** bubblewrap is unavailable and `onUnavailable` is `warn` or `allow`
- **THEN** the server runs with its original argv and `list_servers` shows `без изоляции: <reason>`

#### Scenario: untrusted cannot degrade

- **WHEN** an `untrusted` server asks for `warn` or `allow`
- **THEN** the load marks it unhealthy by the `config-format` rule and it never runs unconfined

### Requirement: Probe once per process

Bubblewrap MUST be probed once per process before the first launch, with a 10 s
timeout for the probe. A successful probe MUST be cached; a failed probe MUST
NOT be cached, so the next launch probes again — an early `/proc` race must not
disable the sandbox forever. Callers arriving while a probe runs MUST share its
result instead of starting their own.

#### Scenario: Shared probe

- **WHEN** two servers launch together with a cold probe
- **THEN** one probe runs and both launches use its result

#### Scenario: Success cached

- **WHEN** a probe succeeded
- **THEN** later launches do not run it again

#### Scenario: Failure retried

- **WHEN** a probe failed
- **THEN** the next launch probes again

### Requirement: Loader and prlimit paths

While limits are on, `/lib`, `/lib64`, `/usr/lib` and `/usr/lib64` MUST be
mounted read-only for the loader. `prlimit` MUST be mounted from the absolute
path found in `PATH`; when the binary is missing the launch MUST fail naming
`prlimit не найден в PATH` under the default `deny`. Without `ro` entries the
sandbox loses `/usr`, `/etc/ssl` and `/etc/resolv.conf`; a runtime outside
`/usr` and caches under `$HOME` MUST be named in `ro`/`rw`.

#### Scenario: Explicit ro keeps the loader

- **WHEN** `ro` lists only `/opt/tool` and limits are on
- **THEN** `/lib`, `/lib64`, `/usr/lib` and `/usr/lib64` are still mounted, and the server starts

#### Scenario: Missing prlimit

- **WHEN** `prlimit` is not in `PATH`
- **THEN** the launch under the default `deny` fails naming `prlimit не найден в PATH` and the server does not start

#### Scenario: What disappears

- **WHEN** `ro` omits `/usr` and `/etc/ssl`
- **THEN** the binary under `/usr` and the TLS/DNS files are absent; a node runtime from a user prefix needs its own `ro`, and `npx`/`uv` caches need `rw`

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:77` — L14 ledger row: defaults, mounts, limits, probe
- `docs/history/audits/2026-12-11-spec-coverage.md:158-159` — wave 3 scope of `sandbox`
- `docs/en/configuration.md:230-287` — sandbox block, defaults, messages, limits that are absent
- `docs/en/troubleshooting.md:105-120` — unavailable bubblewrap, `deny`, `warn`
- `internal/config/config.go:82-183` — block fields, defaults, validation (code)
- `internal/config/config.go:185-207` — call deadline, `mode: none` warning (code)
- `cmd/mcprig/doctor.go:235-245` — the `sandbox.mode=none` warning surface (code)
- `internal/sandbox/sandbox.go:25-118` — probe once, 10 s timeout, cache rules (code)
- `internal/sandbox/sandbox.go:120-158` — `Wrap` and the `onUnavailable` policy (code)
- `internal/sandbox/sandbox.go:160-277` — mount tree, ordering, `ro`/`rw`, prlimit, limits (code)
- `internal/sandbox/sandbox.go:280-295` — `RLIMIT_AS`, `RLIMIT_NPROC`, `RLIMIT_FSIZE` (code)
- `internal/mcpserver/entry.go:1019-1040` — `timeoutSec` deadline, error text, session reset (code)
- `internal/downstream/connect.go:178-201` — fallback marker and warning (code)
