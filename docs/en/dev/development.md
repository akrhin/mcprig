[← Docs index](../index.md)
EN · [RU](../../ru/dev/development.md)

This file covers building, the test gate, the contract suite, and the live
stand against real MCP servers.

# Development

## Requirements

- Go 1.27.5 (`go.mod` asks for it exactly — the release closes GO-2026-6859 in
  `net/http`; with `GOTOOLCHAIN=auto` a matching toolchain is downloaded if the
  installed one is older).
- `bash` and `curl` for the scripts (Unix); the Go build and tests also run on
  macOS and Windows (`windows-latest` job), where POSIX-only tests skip with an
  explicit reason.
- Optional for the live stand: serena on `127.0.0.1:8899`, `npx`, and
  `xerj` in `~/.local/bin`.

## Build and test

The local gate runs the build, vet, race suite and documentation checks in one
command:

```bash
bash scripts/gate.sh        # gofmt, build, vet, race suite, docs-check
bash scripts/gate.sh --full # + bwrap sandbox, panel/GUI acceptance, contract-e2e, deploy matrix
```

`--full` needs Playwright: it builds the panel and `cmd/testmcp`, raises a
passwordless panel on a free port of 9130–9189 for `panel.cjs` and
`gui-phase4.cjs`, then a second isolated panel with a generated password on
another free port of the same range for `contract-e2e` (`E2E_AUTH=1`), runs the
deploy matrix and stops both panels on exit.

The build and test steps on their own:

```bash
go build ./...
go vet ./...
go test ./... -race -count=1 -p 1
```

The race-enabled suite is the stage gate. It covers config loading, both
transports, the ten meta-tools, permissions, OAuth against a fake authorization
server, HTTP transport rules, the manager API, supervision and statistics.

Platform jobs in `.github/workflows/ci.yml`: `verify` cross-builds and
cross-vets for `darwin/amd64`, `darwin/arm64` and `windows/amd64`; `macos`
runs `go build ./...`, `go vet ./...` and `go test ./... -race -count=1 -p 1
-timeout 20m` on `macos-latest`; `windows` runs build, vet and
`go test ./... -count=1 -p 1 -timeout 20m` on `windows-latest` without `-race`
in the first iteration. POSIX-only tests skip with an explicit reason
(`requirePOSIX`, `requireFilePerm`, `symlinkOrSkip`), `e2e` skips on Windows,
and the Windows platform tests (`*_windows_test.go`, Job Object, DACL, lock
messages) run for real. The `acceptance` job runs `panel.cjs` (28 steps without
`ACC_DAP`) and `gui-phase4.cjs` (17); `sandbox-e2e` installs bubblewrap on
`ubuntu-latest` and runs `scripts/sandbox-e2e.sh`, which fails on `SKIP`;
`contract-e2e` builds `mcprig`, raises a password-protected panel on 9150 and
runs `scripts/contract-e2e.sh` with `E2E_AUTH=1 E2E_PASSWORD`.

`-p 1` is required: `internal/manager` and `e2e` start real sets on the shared
test range 9200–9299 (`MCPRIG_TEST_PORT_BASE`, default 9200) and take each
other's ports when packages run in parallel. The published 9100–9199 range stays
for live sets.

## Local CI

`make ci` repeats the required CI checks in one command: `golangci-lint` and
`gitleaks` at the versions pinned in `.github/workflows/ci.yml`, then
`scripts/gate.sh`. Tools are built into `.tmp/ci-tools` (the first run needs the
module proxy). gitleaks scans the whole history, so run `git fetch --unshallow`
in a shallow clone. Images are a separate target because they need Docker:
`make ci-image` builds `slim` and `full` and runs the Trivy gate.

## Images

Both container targets build from the same `Dockerfile`; the last stage is
`slim`:

```bash
docker build --target slim -t mcprig:local-slim .
docker build --target full -t mcprig:local-full .
```

`slim` is `alpine:3.24`; `full` adds node/npm, Python and uv/uvx on
`node:24-alpine`. Both runtime layers start with `apk upgrade`, so a fresh build
already carries the branch's fixes. The same Trivy gate as CI and release runs
locally:

```bash
bash scripts/image-scan.sh mcprig:local-slim mcprig:local-full
```

It uses the `aquasec/trivy:0.69.3` container and `.trivyignore`; a HIGH or
CRITICAL finding with an installable fix exits `1`. `SBOM_DIR=dist` adds a
CycloneDX SBOM per image. Smoke the full image on the path `npx`-based servers
use:

```bash
docker run --rm mcprig:local-full --version
docker run --rm --entrypoint npx mcprig:local-full -y cowsay hi
```

The image `HEALTHCHECK` asks the set on `9100/healthz` and the panel on
`9091/healthz`; the release section of [release.md](release.md) covers what the
gate does on a finding.

## Documentation

```bash
bash scripts/docs-check.sh
```

The documentation gate fails on a broken relative link, a path from
`docs/forbidden.txt`, a page no other page links to, `docs/en` and `docs/ru`
listing different files, a value in
`docs/anchors.txt` that no longer matches the text, and a fact the code owns —
the meta-tool count, the `config.Config` keys, the release version pinned in
the docs — that `go test ./internal/mcpserver -run TestDocs` re-derives.
`docs/history/` is exempt
from the path rule: a dated audit keeps the commands it was run with. Run it
before a pull request that touches `docs/`, `README*.md` or `CONTRIBUTING*.md`.

Useful narrower runs:

```bash
go test ./internal/config -run TestLoad -v
go test ./e2e -run TestLifecycle -v   # panel + set + stdio downstream, no setup
```

`e2e/lifecycle_test.go` builds the real binary and uses
`internal/manager/testdata/fakeset` as a downstream, so it needs no external
services. It is the fastest way to see the whole chain work.

## Contract suite

`scripts/contract-e2e.sh` runs `go test ./e2e -run TestContract` against a live
manager:

```bash
E2E_BASE=http://127.0.0.1:9091 ./scripts/contract-e2e.sh
```

| variable | default | meaning |
| --- | --- | --- |
| `E2E_BASE` | `http://127.0.0.1:9091` | panel under test |
| `E2E_STRICT` | `1` | `1` fails on known reference defects; `0` downgrades them to log lines |
| `E2E_AUTH` | unset | `1` logs in via `POST /api/login` and checks that anonymous calls get `401`; needs a password-protected panel |
| `E2E_USER` | `admin` | login name with `E2E_AUTH=1` |
| `E2E_PASSWORD` | unset | password for `E2E_AUTH=1`; missing value fails the suite |

With `E2E_AUTH=1` the suite logs in once (`POST /api/login`), keeps the
session cookie, sends `Origin` on unsafe methods and checks the anonymous `401`
with a separate client without the cookie jar.

The same suite runs against the TypeScript reference (`E2E_STRICT=0`) and
against this binary (`E2E_STRICT=1`). The checks are derived from
[the TS manager contract](../../history/reference/ts-manager-contract.md) (Russian).

An empty `E2E_BASE` skips the suite; with `E2E_STRICT=1` it exits non-zero so a
skipped run cannot read as a passed gate.

## Panel acceptance

`scripts/acceptance/panel.cjs` walks the panel from an empty data directory and
checks 40 things a person would do by hand — the rail, themes, navigation, sets,
servers, keys, tools, statistics, the log, variables, import. 12 of them attach
a stdio MCP server and therefore need `ACC_DAP`; without it those steps are
skipped with a line each and the rest still run. It needs Playwright, and the
panel must be empty and passwordless:

```bash
MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
ACC_BASE=http://127.0.0.1:9131 ACC_DAP=/path/to/stdio-mcp \
  node scripts/acceptance/panel.cjs
```

A failed step prints the browser state next to it, so a timing flake is told
apart from a defect. CI runs the 28 steps that need no stdio server: the
`acceptance` job in `.github/workflows/ci.yml` builds the binary, starts the
panel on a free port of 9100–9189 and waits for `/healthz`. Who changed the
panel's routes or forms without updating the script sees a red job rather than
a stale green one.

`scripts/acceptance/gui-phase4.cjs` adds 17 browser checks for the phase-4 GUI
and accessibility behaviour: session expiry (a `401` or `login:true` answer),
`h1` and `role=alert`, the tools search field, the static status bar, keyboard
navigation of the appearance menu, the skills table with a long error and mock
approve, the 390 px layout, and the OAuth fields of the server form including
mock parity. It needs Playwright and a fresh passwordless panel; `ACC_BASE` is
mandatory (the script does not guess the port) and `ACC_DAP` is unused.
`bash scripts/gate.sh --full` runs it on the same panel right after `panel.cjs`;
the CI `acceptance` job runs both `panel.cjs` (28 steps) and `gui-phase4.cjs`.

### Deployment matrix acceptance

`scripts/acceptance/deploy-matrix.sh` covers the deployment models the panel
walk does not: which address the `/tool-out` truncation marker promises. Five
scenarios run against real processes on ports 9260–9289 — a public address with
and without an explicit port, an unspecified `0.0.0.0` host (the marker falls
back to the request `Host`), a manual `serve -addr` that differs from
`transport.port`, and the legacy path without a set id plus a foreign set id, a
missing token and a missing key. It builds `mcprig` and the stdio fixture in a
temporary directory and needs `curl`, `jq` and `python3`:

```bash
bash scripts/acceptance/deploy-matrix.sh
MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh  # reuse a build
```

The `acceptance` CI job and `bash scripts/gate.sh --full` run it.

## Live stand

`scripts/dev-real-set.sh` builds the binary, starts a panel with auth off, adds
three real servers, creates an open set and starts it:

```bash
bash scripts/dev-real-set.sh
# panel:  http://127.0.0.1:9177   (auth off, data /tmp/mcprig-dev-real)
# set:    http://127.0.0.1:9101/mcp  (open, no key)
# log:    /tmp/mcprig-dev-real/sets/real/mcprig.log
bash scripts/dev-real-set.sh stop
```

| variable | default | meaning |
| --- | --- | --- |
| `PANEL_PORT` | `9177` | panel port |
| `SET_PORT` | `9101` | set port |
| `DATA` | `/tmp/mcprig-dev-real` | state directory, pid file and binary |

The script registers:

| server | how it connects |
| --- | --- |
| `serena` | `http://127.0.0.1:8899/mcp` |
| `socraticode` | `npx -y socraticode@1.16.1` |
| `xerj` | `$HOME/.local/bin/xerj mcp` |

It needs those three to be reachable; otherwise the set still starts and those
servers show as unhealthy. The printed example calls `activate_project` through
`invoke_command` and returns the repository root. `stop` kills the panel by its
pid file; the set exits with the panel.

Logs: the panel writes `$DATA/panel.log`, the set writes
`$DATA/sets/real/mcprig.log`.

## Release build

`.goreleaser.yaml` is the release definition (`goreleaser release --snapshot
--clean` to check locally). CI builds and publishes the archives on a `v*` tag;
release notes are the tag's `CHANGELOG.md` section
via `scripts/release-notes.sh`. `goreleaser` itself is not installed on the
development host. Every push and pull request runs `.github/workflows/ci.yml` —
the same checks as the tag pipeline minus `goreleaser`, plus a cross-build for
`darwin` and `linux/arm64` and `windows/amd64`, plus a CI step that runs `go vet`
for `darwin/amd64`, `darwin/arm64` and `windows/amd64`: tests use OS-specific
fields too, and `go build` does not compile tests. The `macos` and `windows`
jobs run the suite on real runners (Windows without `-race` in the first
iteration, POSIX-only tests skipped with a reason). The image build is
the one exception: it runs on a pull request that touches `Dockerfile`,
`.dockerignore`, the module files or `docker/`, and never on a push to
`master` — the tag builds the images again anyway. Gitea carries the
mirror and builds the images only; the full list of checks is in
[release.md](release.md).

## See also

- [release.md](release.md) — tag → CI → archives → mirror, as a checklist.
- [install.md](../install.md) — what the release archives contain and how they land.
- [architecture.md](../architecture.md) — what the processes do at runtime.
