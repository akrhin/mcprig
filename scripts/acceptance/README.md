# Acceptance

`panel.cjs` walks the panel from an empty data directory and checks 40 things a
person would do by hand: the rail, themes, navigation, sets, servers, keys,
tools, search, statistics, the log, variables and import. It exits non-zero
when a step fails and prints the browser state next to the failure, so a flake
is told apart from a defect.

Requirements: Playwright. A stdio MCP server to attach (`ACC_DAP`) is optional:
without it the 12 server-bound steps are skipped with a `skip … (ACC_DAP не
задан)` line and the run judges the remaining 28. CI (`.github/workflows/ci.yml`,
job `acceptance`) runs the 28-step `panel.cjs` variant and `gui-phase4.cjs` on a
freshly built panel.

```bash
MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
ACC_BASE=http://127.0.0.1:9131 ACC_DAP=/path/to/stdio-mcp node scripts/acceptance/panel.cjs
```

The panel is expected to be empty and passwordless: the script creates sets,
issues keys and deletes things.

## GUI acceptance

`gui-phase4.cjs` adds 21 browser checks for the phase-4 GUI and accessibility —
session expiry on `401`/`login:true`, `h1` and `role=alert`, tools search,
static status bar, keyboard appearance menu, skip-link keeping the SPA route,
skills table overflow and mock approve, 390 px layout and 40 px touch targets
in default and Win98 (mobile), the 768 px RU calls layout in dark/light (Z4,
no page overflow), and OAuth
server-form fields with mock parity. It needs
Playwright and a passwordless panel; `ACC_BASE` is required (the script does not
guess the port) and `ACC_DAP` is not used:

```bash
ACC_BASE=http://127.0.0.1:9131 node scripts/acceptance/gui-phase4.cjs
```

`bash scripts/gate.sh --full` runs it on the same panel right after `panel.cjs`;
the CI `acceptance` job runs both `panel.cjs` (28 steps) and `gui-phase4.cjs`.

## Deployment matrix

`deploy-matrix.sh` checks the address the truncation marker promises for
`/tool-out` in each deployment model: a public address with and without an
explicit port, an unspecified `0.0.0.0` public host (the marker falls back to
the request `Host`), a manual `serve -addr` that differs from
`transport.port`, and the legacy path without a set id (foreign set id, missing
token, missing key). It builds `mcprig` and the stdio fixture in a temporary
directory, runs on ports 9260–9289 and exits non-zero if any check fails.
Needs `curl`, `jq` and `python3`.

```bash
bash scripts/acceptance/deploy-matrix.sh
MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh  # reuse a build
```

CI runs it in the `acceptance` job, and `bash scripts/gate.sh --full` runs it
locally after the panel walk.

CI also runs `scripts/sandbox-e2e.sh` in the `sandbox-e2e` job (bubblewrap on
`ubuntu-latest`) and `scripts/contract-e2e.sh` with `E2E_AUTH=1` against a
password-protected panel in the `contract-e2e` job; `gate.sh --full` runs
`contract-e2e` on its second isolated password panel before the deploy matrix.
