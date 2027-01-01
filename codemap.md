# mcprig — repository map

## Responsibility

One static Go binary that puts many MCP servers behind one MCP endpoint. A set is
a named group of servers with its own port and its own key; a client that would
otherwise pay for a dozen tool lists sees ten meta-tools instead
(`README.md:10-24`). The binary also serves the operator panel that manages the
registry, keys and live calls.

Two processes come out of one `main`:

- **set process** — `mcprig serve --config <set>/servers.json`: an HTTP endpoint
  with bearer auth that speaks MCP to clients and proxies calls to that set's
  downstream servers.
- **panel** — `mcprig panel`: the registry, keys, secrets and one supervised set
  process per set (`internal/manager/codemap.md`).

## Design

- Registry of downstream servers and sets, one `registry.json` with atomic
  writes (`internal/registry/codemap.md`).
- Policy split between the two sides: `internal/config` parses a set's
  `servers.json` and holds permissions/profiles/rate limits/masking; the set
  process enforces them (`internal/mcpserver/codemap.md`).
- Secret masking of MCP content and metadata is one package, `internal/redact`,
  shared by the set proxy and the panel: two copies would let a secret escape
  through the weaker path (`internal/redact/codemap.md`).
- Lazy downstream connections: nothing is spawned until a call needs it
  (`internal/downstream/codemap.md`).
- Nested sets: a downstream that is itself a set is detected at initialize
  (`ServerInfo.Name == "mcprig"` plus `list_servers`/`invoke_command` in its
  catalog) and addressed as `<set>/<server>`; the outer level keeps policy,
  lock, slot and truncation (`internal/mcpserver/codemap.md`).
- Fail-closed where a mistake is silent: unkeyed set refuses to start, unapproved
  tool descriptor is denied, sandbox failure denies, unreadable lock file denies
  (`internal/toollock/codemap.md`, `internal/sandbox/codemap.md`).
- Panel and set never share memory — reload is a file plus a nonce plus a signal
  (`internal/manager/runtime.go:861`, with a refcounted per-set lock and process
generation so delete/recreate of one id cannot race); on Windows SIGHUP is unavailable and
  reload is reported as `restartNeeded:["process"]` (config applies at next start).
- OS primitives — exclusive file locks (`LockFileEx` on Windows), file identity
  (ctime/inode/volume), protected permissions (Unix chmod / Windows DACL), default
  directories, directory sync, child attributes and the process-tree `Job` — live
  in `internal/platform` (`internal/platform/codemap.md`); a Unix parent-death pipe
  and a Windows Job Object replace the Linux-only `Pdeathsig` guarantee.
- No build step for the UI: the panel is hand-written JS/CSS embedded with
  `go:embed` (`web/codemap.md`).

## Repository Directory Map

| Directory | Responsibility | Map |
| --- | --- | --- |
| `cmd/` | Process entry points: the shipped binary and test fixture servers | [View Map](cmd/codemap.md) |
| `internal/` | All library code: panel, MCP facade, HTTP surface, downstream, config, registry, OAuth, stats, sandbox, quarantine, shared secret masking (`internal/redact/`), path and log hygiene, OS platform layer (`internal/platform/`), cleanup helpers | [View Map](internal/codemap.md) |
| `web/` | Panel front end (SPA, no framework) plus `embed.go` that carries it in the binary | [View Map](web/codemap.md) |
| `e2e/` | End-to-end suites: lifecycle (panel + set + stdio downstream), contract against a live BASE, proxy, keys, stdio; `fixtures/leakmcp` is the stdio fixture that returns its secret in text and nested `structuredContent` for the scrub test (`redact_nested_test.go`) | — |
| `deploy/` | systemd units (`mcprig.service`, `mcprig-set@.service`, `mcprig-warm.{service,timer}`), `docker-compose.yml`, example sets | — |
| `scripts/` | Gates and stands: `gate.sh`, `ci-local.sh`, `release.sh` (the whole release: preflight to the Gitea mirror plus the GitHub release gate — protected `release` environment with a required reviewer and branch/tag policies for `master` and `v*`, active `v*` tag ruleset; signed artifacts: OIDC provenance for release assets and keyless cosign for GHCR digest) with `release-scope-check.sh` (target CHANGELOG section: categories, size, EN/RU parity, PATCH/MINOR/MAJOR match against the previous tag) and `release-docs-check.sh` (version-pin/CHANGELOG-header check), `lib/version-pins.sh`, `lib/release-digests.sh` (GHCR digest helpers shared with `release.yml`), `lib/release-changelog.sh` (CHANGELOG section and link update), `contract-e2e.sh`, `sandbox-e2e.sh` (15 checks), `image-smoke.sh` (Docker `slim`/`full` build + smoke, `--scan` for Trivy), `soak.sh` (manual load soak with `search_tools`, `queries-*.jsonl` growth and settle, `make soak`), `dev-real-set.sh`, `docs-check.sh`, `release-notes.sh`; `tests/version-pins-test.sh`, `tests/release-changelog-links-test.sh`, `tests/release-docs-check-test.sh`, `tests/release-scope-check-test.sh`, `tests/release-digests-test.sh` (stub Docker), `tests/attestations-test.sh` (release.yml provenance/cosign with SHA-pinned actions), `tests/release-preflight-test.sh` (release.sh environment/ruleset preflight with a `gh` stub), `tests/gate-timeout-test.sh` (checks `-timeout 20m` in `go test` across CI, gate and release; ignores comments) and `tests/soak-test.sh` (normal/no-search/no-growth soak regression in the gate); `acceptance/panel.cjs` is the 40-step Playwright walk of the panel, `acceptance/gui-phase4.cjs` the 21-check GUI/accessibility walk (including M2 skip-link, Z3b 40 px targets and Z4 768 px RU dark/light), and `acceptance/deploy-matrix.sh` checks the `/tool-out` marker under five deployment models (`scripts/acceptance/README.md`, `ACC_DAP` points at any stdio MCP server) | — |
| `docs/` | Documentation: `docs/en/` (canon), `docs/ru/` (mirror), `docs/history/` (plans, audits, reference contract), `docs/diagrams/` | — |
| `design/` | Logos, tokens, UI screenshots; not part of the build | — |
| `tools/` | Out-of-build evaluation tooling: the AgentBench v2 stand (`agentbench/`, contract `docs/history/proposals/0004-agentbench-v2.md`) and the frozen holdout decider (`holdout/`) | — |
| `site/` | The static landing page, published to GitHub Pages by `.github/workflows/pages.yml`; images are copied from `design/` and `docs/diagrams/` at deploy, not duplicated | — |

- **P6 Round 4 (172b569).** The panel and set processes now also enforce the
  R4 contracts recorded in `docs/decisions/0020-p6-r4-rework.md`: in-memory
  set instance generations and cleanup-before-publish, bounded inter-process
  lock waits, post-commit reload outcomes, per-fingerprint warm outcomes,
  `set=all` compatibility selectors, numeric secret masking, `envelope`
  non-text blocks, TLS ServerName checks, and relative codemap roots
  (`scripts/codemap.mjs` stores `root: "."`, pinned by
  `scripts/tests/codemap-test.mjs`). P6 R5/R6 (`3e06974`, `d7ce147`), R7
  (`16f0463`), R8 (`28e638c`, `39e74fc`), R9 (`0d21f76`), R10 (`87c38d7`),
  R11 (`e1093e5`) and P7 (branch `fix/p6-residual-hardening`) keep the same
  contract set: revoke/START serialization, one
  total `reloadBudget` covering bounded set+servers snapshots (including runtime
  reread, no registry reread on timeout, cached/local-only secret scrubbing
  with no OpenBao on success/deadlines), validate-before-cleanup CREATE cleaned
  outside the global registry lock, whole-set numeric/text plus decoded-URI
  literal/numeric scrubbing (linear spans, userinfo, both query `+` semantics)
  without power blowup, pinned warm outcomes read under `c.mu`, shared
  `maxBytes` budget for mixed-result attachments with raw dump type in `.raw`
  sidecar/`X-Mcprig-Dump-Kind` (never user JSON) and scrubbed envelope blocks,
  nested mixed restore preserving attachments from the dump, revoke durability
  warnings, OAuth login bound to `Set.Instance` with atomic pending publish and
  `OpenStore` critical section, and dual-identity `doctor` TLS checks. P7 adds
  snapshot/scrub reload/restart paths `PUT /api/servers/<name>`,
  `PUT`/`DELETE /api/env/<name>` (source pre-check includes OpenBao through the
  full `unresolvedEnvRefs`), malformed `%` URI handling (including the scheme
  prefix) and a stable h5 reload test.

## Flow

Client → set endpoint (`internal/httplisten`: bearer, Host/Origin, 4 MiB cap) →
`internal/mcpserver` meta-tool (permissions → rate limit → quarantine → per-server
slot) → `internal/downstream` session → upstream server. Every call is counted in
`internal/stats`; an answer above the cap is spilled to the `tool-out` directory
and referenced by path or URL (`internal/toolout/codemap.md`).

A server may itself be a set: `server: "<set>/<server>"` resolves inside
`internal/mcpserver` and enters the inner set's `invoke_command` as one
downstream call, while the outer level keeps policy, lock, slot and truncation
(`internal/mcpserver/nested.go`).

Panel: browser → `internal/manager` HTTP API → `internal/registry`; starting a set
composes its `servers.json` (`internal/manager/setconfig.go`), resolves secrets,
spawns `mcprig serve`, and reloads it through `reload.request` + SIGHUP.

## Integration

- Build and gates: `go build ./...`, `go vet ./...`, `go test ./... -race -count=1
  -p 1` (`-p 1` is mandatory: `manager` and `e2e` both bind test ports 9200–9299),
  `bash scripts/docs-check.sh` and the version-pins/release-scope-check/release-docs-check/attestations/release-preflight tests;
  `bash scripts/gate.sh --full` adds `sandbox-e2e`, `panel.cjs` plus
  `gui-phase4.cjs`, `contract-e2e` with `E2E_AUTH=1` on a second
  password-protected panel, `deploy-matrix` and Docker image build/smoke
  (`scripts/image-smoke.sh`, Docker required); CI cross-builds/cross-vets
  `darwin/amd64`, `darwin/arm64` and `windows/amd64`, runs `macos-latest`
  (with `-race`) and `windows-latest` (no `-race` in the first iteration;
  POSIX-only tests skip), and has `acceptance`, `sandbox-e2e`, `contract-e2e`
  and `docker` (every PR/push, `image-smoke.sh --scan`) jobs. Fuzz targets
  (`internal/config`, `internal/mcpserver`, `internal/oauth`) and `soak.sh`
  are manual/acceptance runs, not part of the default CI.
- External dependencies that shape the code: `github.com/modelcontextprotocol/go-sdk`
  v1.9.1-0.20261127104346-48c1dd0dd3b1 (protocol default `2026-07-28`), `golang.org/x/oauth2`,
  `go.opentelemetry.io/otel`, `golang.org/x/time/rate`.
- State on disk: config `platform.DefaultConfigDir()/servers.json`
  (`$XDG_CONFIG_HOME/mcprig/servers.json`, macOS `~/Library/Application Support/mcprig`,
  Windows `%AppData%\mcprig`); data `$XDG_STATE_HOME/mcprig` (Windows
  `%LocalAppData%\mcprig`; override `MCPRIG_DATA_DIR`) — `registry.json`,
  `sets/<id>/{servers.json,oauth.json,tools.lock.json,skills/,logs,serverlogs/}`,
  `tool-out/` (`cmd/mcprig/main.go`, `internal/platform/paths*.go`,
  `internal/manager/api.go`, `internal/registry/store.go`,
  `internal/manager/setconfig.go`).
- Diagram sources live as `.json` beside generated `.html`/`.png` in
  `docs/diagrams/`; only the `.json` is edited (`AGENTS.md`).

## Keeping this map current

State for change detection is `.slim/codemap.json`. The skill ships
`scripts/codemap.mjs`:

```bash
node …/codemap.mjs changes --root ./   # what changed since the last update
node …/codemap.mjs update  --root ./   # record the new state
```

After changing code in a directory, re-read that directory's `codemap.md` before
trusting it: line references are manual and rot on edit.
