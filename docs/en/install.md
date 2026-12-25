[← Docs index](index.md)
EN · [RU](../ru/install.md)

This file covers release archives, systemd units, Docker and the on-disk state.

# Install

## Release archives

`.goreleaser.yaml` builds one static binary per platform:

| property | value |
| --- | --- |
| OS / arch | linux, darwin × amd64, arm64 |
| archive | `mcprig_<version>_<os>_<arch>.tar.gz` |
| contents | `mcprig`, `README.md`, `README.ru.md`, `LICENSE`, `deploy/mcprig.service`, `deploy/mcprig-set@.service`, `deploy/mcprig-warm.service`, `deploy/mcprig-warm.timer` |
| checksum | `checksums.txt` |
| release | the GitHub workflow runs `goreleaser` with `--skip=publish`: it builds the archives and `checksums.txt` and publishes nothing by itself; `gh release` creates the GitHub release page, `docker build` pushes the `slim`/`full` images and the flat `<version>` tag to GHCR, the same workflow mirrors the tags to Docker Hub when `DOCKERHUB_TOKEN` is set and publishes `server.json` to the MCP Registry, and the host registry is fed by the Gitea workflow `images` on the same tag; notes are the tag's `CHANGELOG.md` section (`scripts/release-notes.sh`) |
| build | `CGO_ENABLED=0`, `-trimpath`, `-s -w -X main.version=<version>` |

Releases are cut on a `v*` tag by GitHub (`.github/workflows/release.yml`). `ci`
does not run on tags, so the release workflow repeats the checks itself after
`go build ./...`: `go vet ./...` and `go test ./... -race -count=1 -p 1 -timeout 20m`. Then
`goreleaser release --clean --skip=publish` builds the four archives and
`checksums.txt`, `gh release` publishes the page at
<https://github.com/akrhin/mcprig/releases> (uploading into it when the tag was
moved), and `docker build`/`docker push` sends `<version>-slim`,
`<version>-full`, `latest`, `latest-full` and the flat `<version>` (tagged from
`slim`) to `ghcr.io/akrhin/mcprig`. The same workflow mirrors those tags to
Docker Hub when `DOCKERHUB_TOKEN` is set and publishes `server.json` to the MCP
Registry after the GHCR push. Nothing is published by hand; the manual
`mcp-publisher` commands below are a fallback.

Supported platforms: Linux and macOS ship release archives and systemd units
(Linux); Windows is a supported build and test target — build from source
(`go build ./cmd/mcprig`) or use the CI-provided platform layer and
`windows-latest` job — but this phase ships no Windows archive or installer.
The `bwrap` sandbox is Linux-only; on Windows and macOS it is unavailable and
the server follows its `onUnavailable` policy (fail-closed `deny` by default).

```bash
# build from source on any supported platform (Go 1.27.5)
CGO_ENABLED=0 go build -trimpath -o mcprig ./cmd/mcprig
```

The same tag also triggers `.gitea/workflows/images.yml` on Gitea, which builds
both targets again and pushes them to the host registry — a GitHub runner cannot
log in there. It is a separate push: the GitHub release neither waits for it nor
reports its result. A tag can also be released by hand:
`gh workflow run release.yml -f tag=vX.Y.Z`.

`goreleaser` is not installed on the development host, so archives are built by
CI, not here. To build the same binary by hand:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags)" -o mcprig ./cmd/mcprig
```

A plain `go build -o mcprig ./cmd/mcprig` prints `dev` for `mcprig --version`.

## One build from 0.8.0

Since 0.8.0 the release is one build: the archive is
`mcprig_0.10.0_<os>_<arch>.tar.gz`. Version 0.7.0 shipped as two builds
(`baseline` and `improved`); how they differed and how to choose is described in
[release-0.7.0.md](release-0.7.0.md).

## systemd (user units)

The units are Unix-only (Linux). On Windows the panel and `serve` are started as
ordinary processes; they use the platform process layer (Job Object) instead of
systemd.

Three units and a timer are in `deploy/`:

| unit | what it runs | config |
| --- | --- | --- |
| `mcprig.service` | `mcprig panel` — registry, supervision, panel | `~/.config/mcprig/panel.env` |
| `mcprig-set@.service` | `mcprig serve --config …` — one set as its own service | `~/.config/mcprig/sets/<set>/servers.json` and `env` |
| `mcprig-warm.service` + `mcprig-warm.timer` | `mcprig warm --set %i` — keeps an autostart set warm every 10 minutes | `~/.config/mcprig/panel.env` and `env` |

`mcprig-warm.*` are shipped as templates: install them as
`mcprig-warm@.service` and `mcprig-warm@.timer` — the `@` carries the set name —
and enable one timer per autostart set. The timer is a keep-warm job and has
nothing to do with the `resume` flag: it does not start a set that was stopped
by hand, and a `resume` set without `autostart` needs no timer.

`mcprig-set@` is an alternative to the panel: a set can run under systemd
without the manager. Sets started from the panel are child processes of the
panel, not systemd units.

The panel unit sets `MCPRIG_HOST=127.0.0.1`, `MCPRIG_PORT=9091` and
`MCPRIG_DATA_DIR=%h/.local/state/mcprig`, then reads `panel.env` for the
password or proxy secret. A `MCPRIG_PORT` that is not a number or is outside
1..65535 logs a warning and falls back to 9091. The set unit reads
`~/.config/mcprig/sets/%i/env` (keep it `0600`: it holds
`transport.authToken` and `${VAR}` values) and runs
`mcprig serve --config %h/.config/mcprig/sets/%i/servers.json`.

Install:

```bash
install -Dm755 mcprig ~/.local/bin/mcprig
install -Dm644 deploy/mcprig.service deploy/mcprig-set@.service ~/.config/systemd/user/
install -d -m700 ~/.config/mcprig ~/.local/state/mcprig
printf 'MCPRIG_PASSWORD=%s\n' 'change-me' > ~/.config/mcprig/panel.env
chmod 600 ~/.config/mcprig/panel.env
systemctl --user daemon-reload
systemctl --user enable --now mcprig.service
```

The panel and set units use `Restart=on-failure`, `NoNewPrivileges=yes` and
`PrivateTmp=yes`; the warm unit is `oneshot` and has no `Restart`.
The panel stops with `TimeoutStopSec=15`, a set with `TimeoutStopSec=10`; their
shutdown budgets are `12s` for the panel (`DefaultShutdownBudget`) and `8s` for
`serve` (`serveShutdownBudget`, a 2 s margin — the set's `serve`/`stdio` cleanup
runs bounded through `cleanupPhases`/`runCleanup`), see
[architecture.md](architecture.md#shutdown-budget). `systemd-analyze verify`
reports no errors except the not-yet-installed binary path.

## Docker

The `Dockerfile` has two targets:

| target | contents | downstreams |
| --- | --- | --- |
| `slim` (default) | binary, CA roots, non-root user `10001`, `bwrap` and `prlimit` | stdio servers with a single static binary, or HTTP |
| `full` | `slim` plus node/npm, python/pip and uv | stdio servers launched with `npx` / `uvx` |

Both are published to GitHub Container Registry, so no login is needed:

```bash
docker pull ghcr.io/akrhin/mcprig:latest        # slim
docker pull ghcr.io/akrhin/mcprig:latest-full   # full
docker pull ghcr.io/akrhin/mcprig:0.10.0-slim    # pinned release
docker pull ghcr.io/akrhin/mcprig:0.10.0-full
```

`latest` and `latest-full` follow the newest release; the version tags pin one
pair (`0.10.0-slim`, `0.10.0-full` are the pair of the current release), and
`deploy/docker-compose.yml` defaults to `ghcr.io/akrhin/mcprig:0.10.0` and
`ghcr.io/akrhin/mcprig:0.10.0-full`.

A digest (`@sha256:…`) is immutable: unlike a tag, it always names the same
bytes. The release report and the `digests.txt` release asset list the digest of
each published GHCR tag; `deploy/docker-compose.yml` defaults to the pinned
release pair and accepts `MCPRIG_IMAGE` / `MCPRIG_IMAGE_FULL`. To pin the exact
image, use the digest directly or pass it to compose:

```bash
docker pull ghcr.io/akrhin/mcprig@sha256:<digest>
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig@sha256:<digest> \
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig@sha256:<digest> docker compose up -d
```

The same tags — plus the flat `<version>` tag (tagged from `slim`) — are
mirrored to Docker Hub as `akrhin/mcprig`, where `docker pull` finds the image
that GitHub Container Registry does not surface: `docker pull akrhin/mcprig:latest`,
`akrhin/mcprig:latest-full` and `akrhin/mcprig:<version>`.

Or build them yourself:

```bash
docker build --build-arg VERSION=0.10.0 -t mcprig:slim .
docker build --build-arg VERSION=0.10.0 --target full -t mcprig:full .
docker run --rm --init -p 127.0.0.1:9100:9100 \
  -v "$PWD/servers.json:/config/servers.json:ro" \
  mcprig:slim
```

The image entrypoint is `mcprig`; the default command is
`serve --config /config/servers.json`; the set listen address comes from
`transport.host` and `transport.port`, so mount a config whose transport says
`0.0.0.0` and publish the port you chose. Keep `--init`: without an init process
as PID 1, a `docker kill -9` leaves the set's stdio children orphaned, while with
`--init` the init reaps them. Carry the flag into any wrapper script or compose
file too. `VERSION` is the version **without**
the leading `v` — `0.10.0`, not `v0.10.0`; a value that starts
with `v` is rejected and the build fails. The working directory is `/data`,
owned by uid 10001; both images set `MCPRIG_DATA_DIR=/data` in the `Dockerfile`,
so mounting a volume there keeps the whole state directory — registry, keys,
OAuth tokens, logs and stats — across a restart, and `-e MCPRIG_DATA_DIR=/data`
is not needed. The call history (`stats/`), `runtime.status` and the servers'
stderr tails (`serverlogs/`) live there too, so a read-only `/config` does not
lose them.
Both images set `MCPRIG_HOST=0.0.0.0`, so the panel listens on every interface
inside the container; publish it on `MCPRIG_PORT` (the panel default is 9091,
`deploy/docker-compose.yml` runs the `ops` set on 9101). Outside Docker
`MCPRIG_HOST` stays unset and the panel keeps the `127.0.0.1` default — do not
copy the container value to a host unit.
The image healthcheck asks the set on `http://127.0.0.1:9100/healthz` and, if
that fails, the panel on `http://127.0.0.1:9091/healthz`, so the container counts
as healthy when **either** answers — the panel endpoint is the fallback for a
panel-only container. The check assumes the default ports, so with another
`transport.port` or `MCPRIG_PORT` pass `--health-cmd` or set the healthcheck in
compose.

`deploy/docker-compose.yml` runs two sets (`demo` on 9100, `ops` on 9101) from
the pinned current release images `ghcr.io/akrhin/mcprig:0.10.0` (slim) and
`ghcr.io/akrhin/mcprig:0.10.0-full`, mounts each `servers.json` read-only and
keeps state in named volumes.

Measured (rootless Docker 29.9.3): the bare `docker build .` gives
`slim` (44 MB, binary plus CA roots, `bwrap` and `prlimit`); `--target full`
adds node/npm, python/pip and uv/uvx and weighs 446 MB. Pass the release into
the build, or the binary inside the image answers `dev`:
`docker build --build-arg VERSION=$(git describe --tags --abbrev=0 | sed 's/^v//') -t mcprig:slim .`
Both were run: `slim` served a remote
`serena` over the host network and answered `find_symbol` through
`invoke_command`, and its healthcheck reports `ok`.

`"sandbox": {}` works in both images: they carry `bubblewrap` for `bwrap` and
`util-linux` for `prlimit` (the binary is run by name, so it must exist in
`PATH`). The runtime still has to allow unprivileged user namespaces; on hosts
whose default Docker seccomp profile denies them, start the container with
`--security-opt seccomp=unconfined`. A rootless daemon denies more than seccomp
does — there `bwrap` fails with `Can't mount proc on /proc: Operation not
permitted` even after that flag, and only `--privileged` was measured to work.
`slim` has no node/npm and no uv: an `npx` or `uvx` stdio server needs the
`full` image. A server tagged `untrusted` with the default fail-closed
`onUnavailable: deny` still refuses to start when `bwrap` cannot run at all;
servers without the tag are unaffected.

## MCP Registry

`server.json` in the repository root is the entry for the official
[MCP Registry](https://registry.modelcontextprotocol.io): the name
`io.github.akrhin/mcprig`, an OCI package `ghcr.io/akrhin/mcprig:<version>` and
`stdio` transport with `--config /config/servers.json`, so the client mounts its
own `servers.json` at that path.

The registry proves ownership through the `io.modelcontextprotocol.server.name`
label on the image, so only an image built from a release whose `Dockerfile`
carries that label can be published. The `release` workflow publishes
`server.json` automatically on every `v*` tag, after the GHCR push: the job has
`id-token: write`, installs the pinned publisher
(`go install github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21`),
which produces the `publisher` binary in `$(go env GOPATH)/bin`, and runs
`publisher login github-oidc`, `publisher validate` and `publisher publish`.
GitHub OIDC supplies the identity; no extra secrets are
needed. `version` in `server.json` and the flat image tag in `identifier` move
together with the release.

Manual publication remains a fallback, from the repository root (the released
binary is `mcp-publisher`; `go install` produces `publisher`):

```bash
mcp-publisher login github     # device flow, once
mcp-publisher validate         # checks server.json in the working directory
mcp-publisher publish
```

## State on disk

`MCPRIG_DATA_DIR` selects the state directory. Defaults:

| process | default |
| --- | --- |
| `panel` | `$XDG_STATE_HOME/mcprig`, else `~/.local/state/mcprig`; on Windows `%LocalAppData%\mcprig` |
| `serve`, `stdio` | same rule; `~/.local/state/mcprig` (Windows `%LocalAppData%\mcprig`) |
| container images (`slim`, `full`) | `/data` — `MCPRIG_DATA_DIR=/data` is set in `Dockerfile` |

The default config directory is `os.UserConfigDir()/mcprig` — `~/.config/mcprig`
on Linux, `~/Library/Application Support/mcprig` on macOS,
`%AppData%\mcprig` on Windows.

The directory is created `0700`. On Windows the same protection is a protected
DACL: only the current user, `SYSTEM` and `Administrators`, with inheritance for
directories and no inheritance for files; `env.json`, `oauth.json`, the set
config, logs, tool-out and data directories are all fixed to it (`ProtectFile`
/`ProtectDir`). On Unix files are `0600` and directories `0700` as listed below.
What lives there:

| path | contents | mode |
| --- | --- | --- |
| `registry.json` | servers, sets, keys, port allocator; a set also carries `autostart`, `resume` and the manager-written `lastState` | `0600` |
| `registry.json.bak` | the previous `registry.json`, rewritten on every save | `0600` |
| `registry.json.corrupt-<unix>` | a registry that failed to parse, kept aside | as written |
| `env.json` | panel-managed variables (flat strings) | `0600` |
| `manager.pid` | pid of the panel holding the lock; emptied on a clean stop, may stay stale after SIGKILL — the exclusive lock, not the pid, decides; a second panel refuses to start (Unix `flock`/`LockFileEx` on Windows; on Windows a mandatory lock may make the pid unreadable, and the error then names only the data directory) | `0600` |
| `sets/<id>/servers.json` | materialized config the set process reads | `0600` |
| `sets/<id>/mcprig.log` | set log; rotates to `.log.1` at 5 MiB | `0600` |
| `sets/<id>/stats/` | call history and per-day `raw-*.jsonl` of that set | `0600` |
| `sets/<id>/tool-out/` | result bodies truncated out of responses, one file each | `0600` |
| `sets/<id>/oauth.json` | access and refresh tokens for OAuth downstreams of that set | `0600` |
| `sets/<id>/oauth-clients.json` | dynamic client registration data of that set | `0600` |
| `oauth.json` | access and refresh tokens for OAuth downstreams of a standalone `serve`/`stdio` process | `0600` |
| `oauth-clients.json` | dynamic client registration data of a standalone `serve`/`stdio` process | `0600` |

A registry written before 0.9.4 has no `resume`/`lastState` fields: they read as
`resume: false` and `lastState: ""`, which keeps the 0.9.4 behaviour — only
`autostart` decides whether a set comes back with the service. The version of
`registry.json` itself does not change.

With `MCPRIG_DATA_DIR` set, a standalone `serve` keeps the call history in
`stats/`, the warm-up and search state in `runtime.status`, and each server's
stderr in `serverlogs/<name>.log`; files are `0600`. Under the panel these sit
under `sets/<id>/`.

A set started by the panel gets `MCPRIG_DATA_DIR=<data>/sets/<id>`, so its
OAuth files live under `sets/<id>/`. The top-level `oauth*.json` files belong to
`serve`/`stdio` processes started with the root state directory.

`registry.json`, `env.json`, `sets/<id>/servers.json` and the OAuth files are
written through a temp file and a rename, so a crash never leaves a half-written
one. The set log and the call history are appended in place (`O_APPEND`, `0600`)
and may end with a partial last line. Never copy `registry.json` while the panel
is running.

On Windows the directory fsync after a rename is a no-op (`platform.SyncDir`):
directory durability is not guaranteed at the filesystem level, so a power loss
may lose the last rename even though the file itself was flushed before it.

The OAuth files are replaced without `fsync`: a machine crash may lose the last
token written, and the next call authorizes again. `fsync` on a loaded disk can
take seconds, and the write happens inside the connect it would stall.

## See also

- [configuration.md](configuration.md) — the `servers.json` a set runs from.
- [cli.md](cli.md) — `panel`, `doctor`, `warm` and the flags the units pass.
- [dev/release.md](dev/release.md) — how the archives in a release are built.
- [troubleshooting.md](troubleshooting.md) — when the unit does not come up.
