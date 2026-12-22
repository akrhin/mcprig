# cmd/

## Responsibility

Process entry points of the module: `cmd/mcprig` is the only shipped binary
(serve, stdio, panel, and the operator CLI), `cmd/testmcp` and `cmd/testskills`
are test fixtures.

## Design

| Directory | Responsibility | Map |
| --- | --- | --- |
| `cmd/mcprig/` | The binary: stdlib-`flag` subcommand dispatch, set process supervision, panel, CLI helpers (`doctor`, `init`, `auth`, `approve`, `status`, `logs`, `warm`) | [View Map](mcprig/codemap.md) |
| `cmd/testmcp/` | Fixture stdio MCP server with an `echo` tool and a deliberately failing `fail` tool, used by lifecycle tests | [View Map](testmcp/codemap.md) |
| `cmd/testskills/` | Fixture stdio MCP server that serves skills from `TESTSKILLS_DIR` through the `io.modelcontextprotocol/skills` extension; `TESTSKILLS_CORRUPT` breaks the manifest digest and `TESTSKILLS_PAGE` paginates `skills/list`, used by the aggregation e2e | — |

There is no shared code between them: a fixture must stay trivial, so nothing
is factored out of `cmd/mcprig` for it.

## Flow

`main` → `parseCommand` (`cmd/mcprig/main.go:218`) → one `run*Config` function per
subcommand (flags parsed once per run; `parseArgs` at `main.go:324` stays the
test-facing split).
Everything below the command layer lives in `internal/`.

## Integration

`cmd/mcprig` wires the internal packages together and owns the process lifecycle;
`.goreleaser.yaml` and `Dockerfile` build only its binary. `cmd/testmcp` and
`cmd/testskills` are referenced from tests in `e2e/` and the internal packages,
never from release packaging.
