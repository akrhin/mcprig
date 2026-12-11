# tracing Specification

## Purpose

Defines how a set traces its calls: the W3C `traceparent` a client may send in
the `_meta` of its request (SEP-414), the spans one call produces and the
attributes they carry, how the caller's trace continues into the upstream,
what never reaches a span, and when spans are exported over OTLP. The
meta-tools whose calls carry the trace are owned by `mcp-proxy`; masking of
secrets in payloads is owned by `secrets`; the set config itself is
`config-format`. The operator-facing variable table is
`docs/en/configuration.md`.

## Requirements

### Requirement: traceparent validation

A client's `_meta.traceparent` MUST be accepted only in the W3C form: version
`00`, a 32-digit lowercase-hex trace-id, a 16-digit lowercase-hex parent-id,
2 hex flags other than `ff`, and both ids non-zero. A malformed header MUST be
dropped silently: the call runs without the client's trace, because a broken
header is not a client error.

#### Scenario: Valid header continues the trace

- **WHEN** a `tools/call` carries `_meta.traceparent` `00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01`
- **THEN** it is accepted as the remote parent of the call span

#### Scenario: Broken header is not an error

- **WHEN** the header has a version other than `00`, flags `ff`, a zero id, uppercase hex or a broken shape
- **THEN** it is dropped, the call still succeeds, and the span starts as the proxy's own trace with `mcp.trace.source: proxy`

### Requirement: One span per tool call

With export on, every `tools/call` MUST produce exactly one recorded span named `mcp.tool.call` carrying
`mcp.tool.name` and `mcp.trace.source`: `client` when a valid client
traceparent was continued, `proxy` when the trace starts at the proxy. Other
methods MUST NOT produce this span; resources and prompts are traced through
their meta-tools.

#### Scenario: One call, one span

- **WHEN** a client calls `invoke_command`
- **THEN** exactly one `mcp.tool.call` span ends, with `mcp.tool.name` `invoke_command`

#### Scenario: Client trace is marked

- **WHEN** the call carried a valid client traceparent
- **THEN** `mcp.trace.source` is `client`

#### Scenario: No client trace

- **WHEN** the call carries no valid traceparent
- **THEN** `mcp.trace.source` is `proxy`

#### Scenario: A list is not a call

- **WHEN** the client sends `tools/list`
- **THEN** no `mcp.tool.call` span is produced

### Requirement: Server, command and outcome attributes

`invoke_command` MUST record `mcp.server.name` as the `server` value the client
requested, before path resolution, and `mcp.command.name`. `mcp.tool.outcome`
MUST be `ok` for a normal result, `error` for a protocol error, a missing
result or a result with `isError: true`, and `blocked` for a non-error result
marked `_meta.lazyMcpPolicy: "blocked"`.

#### Scenario: Requested names, not resolved ones

- **WHEN** `invoke_command` addresses a path inside a nested set
- **THEN** `mcp.server.name` holds the requested `server` string and `mcp.command.name` the requested command, recorded before the path is resolved

#### Scenario: Failed call

- **WHEN** the result carries `isError: true` — a downstream failure or a policy denial
- **THEN** `mcp.tool.outcome` is `error`

#### Scenario: Blocked marker without error

- **WHEN** a result carries `_meta.lazyMcpPolicy: "blocked"` and is not an error result
- **THEN** `mcp.tool.outcome` is `blocked`

### Requirement: Connect and reload spans

A downstream connection MUST produce a span `mcp.server.connect` carrying the
configured `mcp.server.name`. A config reload MUST produce a span `mcp.reload`
carrying `mcprig.reload.generation` and `mcprig.reload.applied`.

#### Scenario: First call dials

- **WHEN** a call opens a server's first session
- **THEN** one `mcp.server.connect` span ends with that server's name

#### Scenario: Reload is traced

- **WHEN** a reload applies
- **THEN** one `mcp.reload` span ends with the new generation and the list of applied changes

### Requirement: Continuation and downstream forwarding

A valid client traceparent MUST become the parent of the call span, and the
span's own traceparent — the same trace-id with the span's own id — MUST travel
in `_meta.traceparent` of every downstream `invoke_command`, `read_resource`
and `get_prompt` request. Nothing else from the client's `_meta` MUST be
forwarded.

#### Scenario: The trace continues through the proxy

- **WHEN** a call with a valid client traceparent reaches a downstream
- **THEN** the downstream's `_meta.traceparent` keeps the client's trace-id but carries the call span's id, not the client's parent-id

#### Scenario: Client meta stays private

- **WHEN** the client's `_meta` carries other keys beside `traceparent`
- **THEN** none of them reaches the downstream

### Requirement: No secrets in spans

A secret's key, its fingerprint and its token MUST NOT reach a span's name,
attributes or events. A tool-call span that ends in a protocol error MUST
record only the error's Go type (`%T`) as its status description, never the
upstream error message: payload masking does not run at this level, so the
message could repeat keys and paths.

#### Scenario: A configured secret stays out

- **WHEN** a server's `env` carries an API key and its calls are traced
- **THEN** no span name, attribute or event contains the secret

#### Scenario: Error type only

- **WHEN** a call ends in a protocol error
- **THEN** the span's status description is the error's Go type, not the upstream message

### Requirement: Export gating

Spans MUST be exported over OTLP/HTTP only when `OTEL_EXPORTER_OTLP_ENDPOINT`
is set. Without it no tracer provider is installed: nothing is recorded and no
connection is made, while a valid client trace is still continued downstream
on a freshly minted child span-id. The variables are read once at start; a
change needs a restart.

#### Scenario: Off by default

- **WHEN** the process starts without the endpoint and a call carries a valid client traceparent
- **THEN** nothing is recorded or sent, and the downstream request still carries a valid traceparent with the client's trace-id and a new span-id

#### Scenario: The endpoint turns export on

- **WHEN** `OTEL_EXPORTER_OTLP_ENDPOINT` is set at start
- **THEN** spans are exported to it over OTLP/HTTP

#### Scenario: Exporter fails to start

- **WHEN** the exporter cannot be created
- **THEN** the set logs a warning and keeps serving without export

#### Scenario: A change needs a restart

- **WHEN** the endpoint variable changes while the set runs
- **THEN** export stays as it was at start until the process restarts

### Requirement: Resource and service name

With export on, `service.name` MUST be `OTEL_SERVICE_NAME`, defaulting to
`mcprig`. `OTEL_RESOURCE_ATTRIBUTES` MUST be read as standard `key=value`
pairs; a value that fails to parse MUST fall back to the default resource
instead of failing the start. `OTEL_EXPORTER_OTLP_HEADERS` MUST be passed
through to the exporter.

#### Scenario: Default service name

- **WHEN** `OTEL_SERVICE_NAME` is unset
- **THEN** spans carry `service.name` `mcprig`

#### Scenario: Malformed resource attributes

- **WHEN** `OTEL_RESOURCE_ATTRIBUTES` does not parse
- **THEN** the default resource is used and spans are still exported

#### Scenario: Collector authorization

- **WHEN** `OTEL_EXPORTER_OTLP_HEADERS` carries an authorization token
- **THEN** the exporter sends it with the OTLP requests

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:79` — L16 ledger row: validation, spans, attributes, forwarding, no secrets, OTLP gating
- `docs/history/audits/2026-12-11-spec-coverage.md:167` — wave 4 scope of `tracing`
- `docs/en/architecture.md:317-342` — tracing: validation, spans, continuation, export gating
- `docs/en/configuration.md:780-793` — the four OTEL variables, off by default, read once at start
- `internal/mcpserver/trace.go:40-82` — traceparent form, version/flags/zero checks, silent drop, outgoing header (code)
- `internal/mcpserver/trace.go:84-166` — `traceMeta`, `traceCalls`, source marker, minted child id without exporter (code)
- `internal/mcpserver/trace.go:168-193` — outcome mapping, `%T` status instead of the upstream message (code)
- `internal/mcpserver/trace.go:205-235` — export gating, resource fallback, `mcprig` service name (code)
- `internal/mcpserver/entry.go:644-652,883-887` — requested server/command attributes before path resolution, connect span (code)
- `internal/mcpserver/entry.go:838` — `invoke_command` forwards `traceMeta` (code)
- `internal/mcpserver/resources.go:247,350` — `read_resource` and `get_prompt` forward `traceMeta` (code)
- `internal/mcpserver/manager.go:302` — reload span (code)
- `internal/mcpserver/manager.go:411-415` — reload generation and applied attributes (code)
- `internal/mcpserver/manager.go:587` — `traceCalls` installed as receiving middleware (code)
- `internal/mcpserver/permissions.go:87-96` — denial shape carries `isError: true` with the blocked marker (code)
- `cmd/mcprig/main.go:728-732` — setup at start, warning when the exporter fails (code)
- `internal/mcpserver/trace_test.go:90-135,252-303` — validation cases, broken header keeps the call, no secrets in spans (tests)
