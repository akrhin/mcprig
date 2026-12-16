# install-upgrade Specification

## Purpose

Defines the deployment contract of a release: what one build ships, where state
lives on disk and with which modes, the systemd units, the image channels and
tags, the version model and its bump rules, how upgrades and rollbacks treat
existing state, and how the server is published to the MCP Registry. The
registry format, atomic writes, port allocation and single-writer rule are
owned by `registry-ports` — here only the deployment-facing layout and modes;
the `--version` output and subcommands are `cli-contract`; the
`autostart`/`resume` boot rule is `manager-lifecycle`; the skills-lock migration
rules are `skills-extension`. Operator-facing procedures live in
`docs/en/install.md`, `docs/en/upgrading.md` and `docs/en/versioning.md`.

## Requirements

### Requirement: Single-build release artifact

Since 0.8.0 a release MUST be one static binary per platform (linux, darwin ×
amd64, arm64), built with `CGO_ENABLED=0` and `-trimpath`, shipped as
`mcprig_<version>_<os>_<arch>.tar.gz` containing `mcprig`, `README.md`,
`README.ru.md`, `LICENSE` and the four `deploy/` units, with a `checksums.txt`
beside the archives. 0.7.0 was the only two-build exception (`baseline` and
`improved`). Windows is a supported build and test target (source build from
`cmd/mcprig`, CI `windows-latest` job, platform layer) but MUST NOT be shipped
as a release archive in this phase; the release archive matrix remains
linux/darwin × amd64/arm64.

#### Scenario: Archive contents

- **WHEN** a release archive is unpacked
- **THEN** it holds the binary, both READMEs, `LICENSE` and the four deploy units, and `checksums.txt` covers the archives

#### Scenario: The 0.7.0 exception

- **WHEN** the 0.7.0 release is examined
- **THEN** it ships two builds, `0.7.0-baseline` and `0.7.0-improved`, sharing one version and one config format

### Requirement: State directory layout and modes

State files other than the registry MUST be written `0600`: `env.json`,
`manager.pid`, and the per-set `sets/<id>/` files (`servers.json`, log, stats,
tool-out, OAuth). On Windows the same protection MUST be a protected DACL for
the current user, `SYSTEM` and `Administrators`, with inheritance on directories
and none on files (`platform.ProtectFile` / `platform.ProtectDir`). A
panel-started set MUST get `MCPRIG_DATA_DIR=<data>/sets/<id>`. The directory
default, its `0700` creation, the `MCPRIG_DATA_DIR` override and
`registry.json`'s atomic write are owned by `registry-ports`. On Windows the
directory fsync after a rename is a no-op (`platform.SyncDir`): directory
durability at the filesystem level is not guaranteed.

#### Scenario: Non-registry state is private

- **WHEN** the panel writes `env.json`, `manager.pid` or a set's files
- **THEN** those files are `0600`

#### Scenario: A panel set gets its own directory

- **WHEN** the panel starts a set
- **THEN** the set process runs with `MCPRIG_DATA_DIR=<data>/sets/<id>`, where its config, log, stats and OAuth files live

#### Scenario: A standalone serve keeps its state

- **WHEN** a standalone `serve` runs with a data directory
- **THEN** its call history (`stats/`), `runtime.status` and `serverlogs/` are written there, files `0600`

### Requirement: systemd units

`deploy/` MUST ship `mcprig.service` (the panel, reading
`~/.config/mcprig/panel.env`, with `MCPRIG_HOST=127.0.0.1` and
`MCPRIG_PORT=9091`), `mcprig-set@.service` (one set as its own service, an
alternative to the panel), and `mcprig-warm.service` + `mcprig-warm.timer`,
installed as `@` templates with one timer per autostart set running
`mcprig warm --set %i` every 10 minutes. The timer MUST NOT start a
hand-stopped set and is unrelated to `resume`.

#### Scenario: A set runs without the panel

- **WHEN** `mcprig-set@<name>` is enabled
- **THEN** the set runs under systemd from `~/.config/mcprig/sets/<name>/servers.json`; sets started from the panel are child processes, not units

#### Scenario: One warm timer per autostart set

- **WHEN** the warm units are installed as `mcprig-warm@.service` and `mcprig-warm@.timer` and a timer is enabled for an autostart set
- **THEN** `mcprig warm --set <name>` runs 1 minute after boot and every 10 minutes after that

#### Scenario: The timer does not start a stopped set

- **WHEN** the warm timer fires for a set stopped by hand
- **THEN** the set is not started; a `resume` set without `autostart` needs no timer

### Requirement: Channels and image tags

Two channels MUST ship: `slim` (the default) and `full`. GHCR MUST carry
`X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full` and a flat `X.Y.Z` tagged
from slim. Docker Hub MUST mirror only when `DOCKERHUB_TOKEN` is set, and a
mirror failure MUST NOT fail the release. The host registry carries the numeric
and latest tags but no flat `X.Y.Z` — the current state of the Gitea `images`
workflow, not a design choice. `latest` and `latest-full` MUST
point at the newest release, never a branch; there is no floating `X.Y` tag.

#### Scenario: latest is the newest slim

- **WHEN** `ghcr.io/akrhin/mcprig:latest` is pulled after a release
- **THEN** it is the newest release's slim image, and `latest-full` is its full pair

#### Scenario: The flat tag serves the registry

- **WHEN** the MCP Registry checks the package identifier
- **THEN** `ghcr.io/akrhin/mcprig:X.Y.Z` exists, tagged from slim

#### Scenario: A mirror failure is not fatal

- **WHEN** `DOCKERHUB_TOKEN` is unset or the Docker Hub push fails
- **THEN** the GHCR release still succeeds

#### Scenario: The host registry has no flat tag

- **WHEN** the Gitea `images` workflow fills the host registry for a tag
- **THEN** it carries `X.Y.Z-slim`, `X.Y.Z-full`, `latest` and `latest-full`, but no flat `X.Y.Z`

### Requirement: Version source and stamping

The SemVer git tag `vX.Y.Z` MUST be the only version source; the tree MUST NOT
carry a version constant. The release build MUST stamp it through
`-X main.version`; a plain source build MUST print `dev`. `mcprig --version`
prints the bare version without the leading `v` (`cli-contract`). The image
build MUST reject a `VERSION` build arg that starts with `v`.

#### Scenario: A source build prints dev

- **WHEN** a plain `go build -o mcprig ./cmd/mcprig` is run and `mcprig --version` asked
- **THEN** it prints `dev`

#### Scenario: The release stamps the tag

- **WHEN** goreleaser builds from the tag `v0.9.4`
- **THEN** the binary reports `0.9.4` and the archives are named `mcprig_0.9.4_<os>_<arch>.tar.gz`

#### Scenario: A leading v is rejected

- **WHEN** `docker build --build-arg VERSION=v0.9.4` is run
- **THEN** the build fails before compiling

### Requirement: Pre-1.0 bump rules and immutable tags

Pre-1.0 a fix that keeps every contract MUST be PATCH; a new meta-tool, config
key, flag, panel surface or operator-noticeable behaviour change MUST be
MINOR. A breaking change MUST ride a MINOR while pre-1.0 (MAJOR only after
1.0), say so in its changelog section and carry a migration note in
`docs/en/upgrading.md`. A published tag MUST never be moved or deleted; a
broken release gets a new PATCH.

#### Scenario: A breaking change pre-1.0

- **WHEN** a release before 1.0 drops a config key
- **THEN** it is a MINOR whose changelog section says so and whose migration note is in `docs/en/upgrading.md`

#### Scenario: A broken release is not retagged

- **WHEN** a published release is found broken
- **THEN** a new PATCH is cut; the published tag is neither moved nor deleted

### Requirement: Spec layer versioning

Capability specs in `openspec/specs/` MUST be versioned with the repository
and `CHANGELOG.md`; there MUST NOT be a separate spec version.

#### Scenario: A spec change rides the repository

- **WHEN** a capability spec changes
- **THEN** the change ships with the repository's release and changelog, not under a spec version of its own

### Requirement: Additive state format and rollback

The on-disk format MUST be additive: an older `servers.json` and registry MUST
load as-is in a newer binary, and an older binary MUST ignore unknown fields,
so a rollback with the same state is safe — but the older binary may not act
like the newer one. Each release's migration notes MUST live in
`docs/en/upgrading.md`.

#### Scenario: A pre-0.9.4 registry loads unchanged

- **WHEN** a registry written before 0.9.4 is opened
- **THEN** absent `resume`/`lastState` read as `resume: false` and `lastState: ""`, only `autostart` decides a start (`manager-lifecycle`), and the registry version is not bumped

#### Scenario: Rollback sees a nested set as a plain server

- **WHEN** a 0.9.1 binary opens state written by 0.9.2 that contains a nested set
- **THEN** it loads as-is, sees the nested set as a plain server entry and does not descend into it

### Requirement: Skills lock upgrade and rollback

0.9.5 adds `version: 2` and per-entry `hashVersion` to `skills.lock.json`; the
migration rules, including an entry whose `seen` already records a change, are
`skills-extension`. Rolling back to 0.9.4 with the same state MUST be safe:
unknown fields are ignored, and every migrated skill waits for approval again
because the old binary compares only the old hash — fail-closed, approving
nothing by itself.

#### Scenario: A 0.9.4 rollback re-asks approval

- **WHEN** a 0.9.4 binary runs with state migrated by 0.9.5
- **THEN** the unknown `version`/`hashVersion` fields are ignored, every migrated skill waits for approval again, and no unapproved manifest is served

### Requirement: MCP Registry publication

Root `server.json` MUST name `io.github.akrhin/mcprig` with an OCI package
`ghcr.io/akrhin/mcprig:<version>` and stdio transport arguments `stdio` and
`--config /config/servers.json`. Ownership MUST be proven by the
`io.modelcontextprotocol.server.name` image label. Publication MUST run
`mcp-publisher validate` then `publish`; `version` and the image tag in
`identifier` MUST move together with the release.

#### Scenario: The entry shape

- **WHEN** `server.json` is read
- **THEN** the package is OCI `ghcr.io/akrhin/mcprig:<version>` with positional `stdio` and named `--config /config/servers.json`, so the client mounts its own config at that path

#### Scenario: The label gates ownership

- **WHEN** an image does not carry the `io.modelcontextprotocol.server.name` label
- **THEN** it cannot be published to the MCP Registry

#### Scenario: The pins move together

- **WHEN** a release is cut
- **THEN** `version` and the image tag in `identifier` are bumped to the same `X.Y.Z`

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:83` — L20 ledger row: single build, state dirs, units, channels, spec layer, migrations, MCP Registry
- `docs/history/audits/2026-12-11-spec-coverage.md:165-170` — wave 4 scope of `install-upgrade`
- `docs/en/install.md:6-52` — archive name and contents, checksums, build flags, one build since 0.8.0, the 0.7.0 exception
- `docs/en/install.md:53-96` — the three units and the timer, `@` templates, keep-warm versus `resume`, panel/set environment
- `docs/en/install.md:98-121` — slim/full targets, GHCR and Docker Hub tags
- `docs/en/install.md:140-147` — `VERSION` without the leading `v`, state under `MCPRIG_DATA_DIR`
- `docs/en/install.md:185-204` — MCP Registry entry, ownership label, validate then publish, pins move together
- `docs/en/install.md:206-256` — state directory defaults, modes, per-set layout, pre-0.9.4 fields
- `docs/en/upgrading.md:6-40` — 0.9.5 lock migration and rollback, 0.9.4 absent `resume`/`lastState`
- `docs/en/upgrading.md:55-60` — 0.9.2 nested set rolls back to 0.9.1 as a plain server
- `docs/en/versioning.md:11-37` — tag as the only version source, stamping, pre-1.0 bump rules, immutable tags
- `docs/en/versioning.md:105-126` — channels, GHCR/Docker Hub/host-registry tags, flat tag rationale, no floating `X.Y`, 0.7.0 history
- `docs/en/versioning.md:143-145` — spec layer versioned with the repository
- `.goreleaser.yaml:9-40` — one static build per platform, ldflags `-X main.version`, archive name and files, `checksums.txt`
- `deploy/mcprig.service:8-15` — panel unit: `panel.env`, host, port, data dir
- `deploy/mcprig-set@.service:9-14` — set unit: per-set env, config and data dir
- `deploy/mcprig-warm.service:1-3,16-20` — installed as `mcprig-warm@.service`, `warm --set %i`
- `deploy/mcprig-warm.timer:1-10` — one timer per autostart set, 1 min boot, 10 min cadence
- `server.json:3,11-29` — name, version, OCI identifier, stdio arguments
