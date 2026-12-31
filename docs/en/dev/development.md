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

The local gate runs the build, vet, race suite, documentation checks and the
version-pins / release-changelog-links / release-docs-check / release-digests /
gate-timeout / soak-test tests in one command:

```bash
bash scripts/gate.sh        # gofmt, build, vet, race suite, docs-check, release-changelog-links, release-docs-check, release-digests, gate-timeout, soak-test tests
bash scripts/gate.sh --full # + bwrap sandbox, panel/GUI acceptance, contract-e2e, deploy matrix, image build + smoke
```

`--full` needs `playwright@1.65.0`, `axe-core@4.14.1` (installed globally or
reachable via `NODE_PATH`) and Docker: it builds the panel and
`cmd/testmcp`, raises a passwordless panel on a free port of 9130–9189 for
`panel.cjs` and `gui-phase4.cjs`, then a second isolated panel with a generated
password on another free port of the same range for `gui-phase4.cjs` `/login`
(`ACC_LOGIN_BASE`) and `contract-e2e` (`E2E_AUTH=1`), runs the deploy matrix,
builds the `slim` and `full` images and runs their smoke via
`scripts/image-smoke.sh`, and stops both panels on exit.

The build and test steps on their own:

```bash
go build ./...
go vet ./...
go test ./... -race -count=1 -p 1 -timeout 20m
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
messages) run for real. The `acceptance` job installs pinned
`playwright@1.65.0` and `axe-core@4.14.1`, runs `panel.cjs` (33 steps without
`ACC_DAP`) and `gui-phase4.cjs` (27 checks, `ACC_LOGIN_PASSWORD` set) against a
passwordless panel plus a second password-protected panel for `/login`; `sandbox-e2e` installs bubblewrap
on `ubuntu-latest` and runs `scripts/sandbox-e2e.sh`, which fails on `SKIP`;
`contract-e2e` builds `mcprig`, raises a password-protected panel on 9150 and
runs `scripts/contract-e2e.sh` with `E2E_AUTH=1 E2E_PASSWORD`.

`-p 1` is required: `internal/manager` and `e2e` start real sets on the shared
test range 9200–9299 (`MCPRIG_TEST_PORT_BASE`, default 9200) and take each
other's ports when packages run in parallel. The published 9100–9199 range stays
for live sets. The gate passes `-timeout 20m` to the race suite, same as CI.

## Local CI

`make ci` repeats the required CI checks in one command: `golangci-lint` and
`gitleaks` at the versions pinned in `.github/workflows/ci.yml`, then
`scripts/gate.sh`. Tools are built into `.tmp/ci-tools` (the first run needs the
module proxy). gitleaks scans the whole history, so run `git fetch --unshallow`
in a shallow clone. Images are a separate target because they need Docker:
`make ci-image` runs `scripts/image-smoke.sh --scan`, which builds and smokes
`slim` and `full` and then runs the Trivy gate.

## Images

Both container targets build from the same `Dockerfile`; the last stage is
`slim`. `scripts/image-smoke.sh` builds both without publishing and smokes
them; it fails, not skips, when `docker` is missing:

```bash
bash scripts/image-smoke.sh         # build slim/full + smoke
bash scripts/image-smoke.sh --scan  # + Trivy gate
```

For each image it checks `serve --version`, starts `panel` in a detached
container with `MCPRIG_DATA_DIR=/data`, `MCPRIG_AUTH=off`, `MCPRIG_PORT=9091`
and no published host ports, waits up to 60 s for `/healthz` inside the
container and runs the image `HEALTHCHECK` command (`wget -qO-` on
`9100/healthz` or `9091/healthz`). The `full` image also runs
`npx -y cowsay hi`, the way `npx`-based servers use it. Containers are removed
on exit; images `mcprig:ci-slim` and `mcprig:ci-full` stay for the scan.
`--scan` runs `scripts/image-scan.sh` on both images — the same
`aquasec/trivy:0.69.3` scanner and `.trivyignore` as CI and release; a HIGH or
CRITICAL finding with an installable fix exits `1`, and `SBOM_DIR=dist` adds a
CycloneDX SBOM per image.

`slim` is `alpine:3.25`; `full` adds node/npm, Python and uv/uvx on
`node:24-alpine`. Both runtime layers start with `apk upgrade`, so a fresh
build already carries the branch's fixes. The release section of
[release.md](release.md) covers what the gate does on a finding.

## Documentation

```bash
bash scripts/docs-check.sh
```

The documentation gate fails on a broken relative link, a path from
`docs/forbidden.txt`, a page no other page links to, `docs/en` and `docs/ru`
listing different files, a heading structure that differs between `docs/en`
and `docs/ru` (levels, order or count), a pair's volume off by more than 5%
by `wc -m`, a value in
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
checks 45 scenarios a person would do by hand — the rail, themes, navigation,
sets, servers, keys, tools, statistics, the log, variables, import, plus the
P6R4 key-profile, Calls/stats, Search and Export flows and the P6R5 Stats/KPI
partial/unavailable/empty states. 12 scenarios attach a stdio MCP server and
therefore need `ACC_DAP`; without it those steps are skipped with a line each
and the remaining 33 steps still run. It needs Playwright, and the
panel must be empty and passwordless:

```bash
MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
ACC_BASE=http://127.0.0.1:9131 ACC_DAP=/path/to/stdio-mcp \
  node scripts/acceptance/panel.cjs
```

A failed step prints the browser state next to it, so a timing flake is told
apart from a defect. CI runs the 33 steps that need no stdio server: the
`acceptance` job in `.github/workflows/ci.yml` builds the binary, starts the
panel on a free port of 9100–9189 and a password-protected panel on a second
free port for `/login`, and waits for `/healthz`. Who changed the
panel's routes or forms without updating the script sees a red job rather than
a stale green one.

`scripts/acceptance/gui-phase4.cjs` adds 27 browser checks (26 when the password panel is not configured) for the phase-4 GUI
and accessibility behaviour: session expiry (a `401` or `login:true` answer),
`h1` and `role=alert`, the tools search field, the static status bar, keyboard
navigation of the appearance menu, the skip-link keeping the SPA route and
moving focus to `main#content` (M2), the skills table with a long error and
mock approve, the 390 px layout and 44 px touch targets in default and Win98
(mobile) (Z3b), the 768 px RU calls layout in dark/light (Z4, no page
overflow), the OAuth fields of the server form including mock parity, copy
without `navigator.clipboard` via legacy `textarea` + `execCommand` using a
copy event and the `#endpoint` value (C1), and an axe-core 4.14.1
contrast/overflow matrix, all with zero violations: X1 = 13 routes × 4
theme/language/width combinations (1280 dark EN, 1280 light RU, 375 dark RU,
768 Win98 RU) = 52 pages; X2 = `#/set/demo/keys` in all 8 palettes × EN/RU ×
1280/375 = 32 pages; X3 = `/login` EN/RU × dark/light × 1280/375 = 8
combinations plus ≥44 px targets.
It needs Playwright, exactly `axe-core@4.14.1`, a fresh passwordless panel
(`ACC_BASE`) and a password-protected panel with `/login` (`ACC_LOGIN_BASE`,
GET `/login` must return the form), both mandatory (the script does not guess
ports); `ACC_DAP` is unused.
`bash scripts/gate.sh --full` runs it after `panel.cjs` with both panels, passing
`ACC_LOGIN_PASSWORD` so the password login/logout/BFCache checks run; the CI
`acceptance` job does the same and runs both `panel.cjs` (33 steps without
`ACC_DAP`) and `gui-phase4.cjs` (27 checks with the password panel).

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

## Fuzz and soak

Fuzz targets cover the parsers: `FuzzConfigLoad` (`internal/config`),
`FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` and
`FuzzCallbackQuery` (`internal/oauth`). Seeds live in the package's
`testdata/fuzz/<FuzzName>/` (`internal/config/testdata/fuzz/…`,
`internal/mcpserver/testdata/fuzz/…`, `internal/oauth/testdata/fuzz/…`) and run
with a plain `go test`; the targets need no network or ports. A short local fuzz
run:

```bash
go test ./internal/config -run '^$' -fuzz '^FuzzConfigLoad$' -fuzztime=5s
bash scripts/soak.sh
```

`scripts/soak.sh` (`make soak`) builds `mcprig` and the `testmcp` fixture,
starts an isolated auth-off panel and open set on free ports 21900–21999
(`MCPRIG_TEST_PORT_BASE=21900`, outside the CI 9100–9299 ranges), sends MCP and
panel load for `SOAK_DURATION` seconds with `SOAK_WORKERS` MCP workers
(defaults 60 s and 10; also `SOAK_PANEL_WORKERS`, `SOAK_INTERVAL`). Each MCP
worker starts with a deterministic `search_tools` call before random load, so
every run has calls; zero `search_tools` calls or no growth of `queries-*.jsonl`
between baseline and final samples (after a settle wait) exits non-zero. Every
interval samples tree RSS, open fds, threads, pprof goroutines
and sizes of the
data dir, stats journals, set log, server log and panel log. It prints requests,
rps, error rate, p50/p95/p99/max latency, start→end metrics, growth of files and
a leak verdict, writes JSON with `SOAK_OUT`, stops the set and panel and removes
the temporary directory. Thresholds: `SOAK_MAX_ERROR_RATE` (0),
`SOAK_MAX_RSS_GROWTH_MB` (64), `SOAK_MAX_FD_GROWTH` (32),
`SOAK_MAX_GOROUTINE_GROWTH` (32), `SOAK_MAX_THREAD_GROWTH` (64); exceeding them
or a failed request exits non-zero. Soak itself is not part of the default CI
run: it is a manual and acceptance check; the short regression
`scripts/tests/soak-test.sh` runs in the gate.

## Live stand

`scripts/dev-real-set.sh` builds the binary, starts a panel with auth off, adds
three real servers, creates an open set and starts it:

```bash
bash scripts/dev-real-set.sh
# panel:  http://127.0.0.1:<free 9300–9339>      (auth off, data .../mcprig-dev-real.XXXXXX)
# set:    http://127.0.0.1:<free 9340–9379>/mcp  (open, no key)
# log:    <data>/sets/real/mcprig.log
bash scripts/dev-real-set.sh stop
```

| variable | default | meaning |
| --- | --- | --- |
| `PANEL_PORT` | first free in `9300–9339` | panel port |
| `SET_PORT` | first free in `9340–9379` | set port |
| `DATA` | fresh `mktemp -d` `mcprig-dev-real.XXXXXX` (`0700`) | state directory, pid file and binary; its path is kept in `$XDG_STATE_HOME/mcprig/dev-real-set.path` |

The script refuses production stand ports `9088`/`9101`/`9102`; `stop` reads the
recorded path, verifies that the PID belongs to the stand's own binary via
`/proc/<pid>/exe` (or `ps` where unavailable), and only then stops it. Its
regression is `scripts/tests/dev-real-set-test.sh`, run by `gate.sh`.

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
development host. Every push to `master` or `dev` and every pull request runs `.github/workflows/ci.yml` —
the same checks as the tag pipeline minus `goreleaser`, plus a cross-build for
`darwin` and `linux/arm64` and `windows/amd64`, plus a CI step that runs `go vet`
for `darwin/amd64`, `darwin/arm64` and `windows/amd64`: tests use OS-specific
fields too, and `go build` does not compile tests. The `macos` and `windows`
jobs run the suite on real runners (Windows without `-race` in the first
iteration, POSIX-only tests skipped with a reason). The `docker` job builds
`slim` and `full`, runs their smoke and the Trivy scan on every pull request
and push to `master` or `dev`. Gitea carries the mirror and builds the images only;
the full list of checks is in [release.md](release.md).

## See also

- [release.md](release.md) — tag → CI → archives → mirror, as a checklist.
- [maintenance.md](maintenance.md) — support, dependencies, incidents and docs upkeep.
- [install.md](../install.md) — what the release archives contain and how they land.
- [architecture.md](../architecture.md) — what the processes do at runtime.
