# internal/redact/

## Responsibility

Masks configured secrets in MCP content and metadata for both the set proxy and
the panel (`redact.go:1-3`). One implementation serves both: two divergent
copies let a secret escape through the weaker path. Binary payloads stay bytes;
only text is masked. Standard library, `internal/config` and MCP SDK types.

## Design

- `String` (`redact.go:15`) replaces known secrets through `config.ScrubSecrets`
  and reports whether the text changed.
- `Structured` (`:244`) walks any decoded JSON value: masks every string, turns
  non-empty string map values whose key matches `config.IsSecretName` into
  `***`, and keeps shape and non-string types; `Meta` (`:22`) applies it to
  `mcp.Meta` recursively by inventory and by secret key name, returning the
  same map when nothing changed.
- `SchemaValues` (`:297`) is the same walk for decoded schemas with
  `json.Number` preserved, so a large numeric literal stays exact.
- `ContentList` (`:38`) and `Content` (`:61`) mask every MCP Content type:
  `TextContent`; `EmbeddedResource` (`ResourceContents` `:196`: URI, MIMEType,
  Text and Meta; Blob untouched); `ResourceLink`; `ImageContent` and
  `AudioContent` MIMEType/Meta only (Data untouched); `ToolUseContent`;
  `ToolResultContent` recursively (Content, StructuredContent, Meta); unknown
  content types pass through. `ResourceContents` masks one resource pointer.
- All helpers are copy-on-write: the caller's object is never mutated and the
  original pointer is returned when nothing changed. `CallToolResult` (`:219`)
  applies the mask to every content item, `StructuredContent` and the top-level
  `Meta`; a `Meta`-only change copies the result and returns a new pointer while
  the original `Meta`, `Content` and `StructuredContent` stay untouched.

- **R4 numeric secrets (2026-12-31).** `Structured` (`redact.go:256`),
  `SchemaValues` (`:438`), `Content` (`:68`) and `maskText` (`:308`) handle JSON
  numbers: `maskNumeric` (`:362`) replaces a number matching a secret literal
  or equal numeric notation (`maskNumberText`, `:415`, via `big.Rat`) with the
  string `"***"` in a JSON-valid position; other numbers stay exact
  (`json.Number`), no float64 conversion. String/JSON paths mask nested values
  and preserve map keys and non-string scalars.

## Flow

`[secret inventory]` + text or decoded value → `String`/`Structured`/`SchemaValues`
→ `(masked, changed)` → `Content`/`ContentList`/`ResourceContents`/`CallToolResult`
rebuild only changed branches; unchanged branches and binary data keep identity.

## Integration

- `internal/mcpserver/redact.go` wraps these helpers for proxied results;
  `internal/mcpserver/metadata_scrub.go` masks list/describe/search metadata and
  schemas; `internal/manager/browse.go` and `internal/manager/prompt.go` use them
  for panel resources, prompts and schemas.
- Depends on `internal/config` (`ScrubSecrets`, `IsSecretName`) and the MCP SDK;
  tests: `internal/redact/redact_test.go` (top-level `Meta` masked by name and
  inventory, `Meta`-only change returns a copy without mutating the original,
  original pointer kept when unchanged or nil),
  `internal/mcpserver/metadata_redact_test.go`,
  `internal/manager/browse_scrub_test.go`.
