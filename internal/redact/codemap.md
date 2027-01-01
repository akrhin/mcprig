# internal/redact/

## Responsibility

Masks configured secrets in MCP content and metadata for both the set proxy and
the panel (`redact.go:1-3`). One implementation serves both: two divergent
copies let a secret escape through the weaker path. Binary payloads stay bytes;
only text is masked. Standard library, `internal/config` and MCP SDK types.

## Design

- `String` (`redact.go:20`) replaces known secrets through `config.ScrubSecrets`
  and reports whether the text changed; `Text` (`:448`) is the JSON-aware
  text scrub used by proxy error text, envelope `text`/`error` and bare text
  answers.
- `Structured` (`:391`) walks any decoded JSON value: masks every string, turns
  non-empty string map values whose key matches `config.IsSecretName` into
  `***`, and keeps shape and non-string types; `Meta` (`:22`) applies it to
  `mcp.Meta` recursively by inventory and by secret key name, returning the
  same map when nothing changed.
- `SchemaValues` (`:672`) is the same walk for decoded schemas with
  `json.Number` preserved, so a large numeric literal stays exact.
- `ContentList` (`:44`) and `Content` (`:67`) mask every MCP Content type:
  `TextContent`; `EmbeddedResource` (`ResourceContents` `:202`: URI, MIMEType,
  Text and Meta; Blob untouched); `ResourceLink`; `ImageContent` and
  `AudioContent` MIMEType/Meta only (Data untouched); `ToolUseContent`;
  `ToolResultContent` recursively (Content, StructuredContent, Meta); unknown
  content types pass through. `ResourceContents` masks one resource pointer.
- All helpers are copy-on-write: the caller's object is never mutated and the
  original pointer is returned when nothing changed. `CallToolResult` (`:228`)
  applies the mask to every content item, `StructuredContent` and the top-level
  `Meta`; a `Meta`-only change copies the result and returns a new pointer while
  the original `Meta`, `Content` and `StructuredContent` stay untouched.

- **R4/R6 numeric secrets and JSON-aware text (2026-12-31).**
  `Structured` (`redact.go:391`), `SchemaValues` (`:672`), `Content` (`:67`)
  and `Text` (`:448`) handle JSON numbers: a number matching a secret literal
  or equal numeric notation becomes the string `"***"` in a JSON-valid
  position; other numbers stay exact (`json.Number`), no float64 conversion.
  `Text` is JSON-aware: `stringValue` (`:475`) parses JSON objects/arrays with
  `json.Number` and structurally masks them before deciding nothing changed,
  and plain text also masks decimal tokens (`maskNumericTextTokens`, `:503`)
  whose normalized value matches the inventory. Numeric matching uses
  `numInventory` (`:269`; built once by `prepareNumbers` `:273`) and
  `parseNumberLiteral` (`:302`) normalizing sign/digits/exponent (bounded
  `maxNumericLiteralLen=1024`, `maxNumericExponent=1_000_000`, `:255-256`)
  without `big.Rat` or power expansion; `numberMatches` (`:658`) is the
  per-token check. String/JSON paths mask nested values and preserve map keys
  and non-string scalars.

- **R7/R8/R9 URI-aware masking (2026-12-31).** `maskURI` (`redact.go:467`)
  masks `ResourceLink.URI` and `ResourceContents.URI` through decoded userinfo,
  path segments, query names/values and fragment (`maskURIComponents` `:474`,
  `maskURIPath` `:509`, `maskURIAuthority` `:532`, `maskURIQuery` `:575`,
  `maskQueryComponent` `:622`, `maskDecodedURIComponent` `:633`,
  `decodeURIComponent` `:663`) for any string: P7 removes the early
  `url.Parse` gate (`net/url` import gone), so malformed URIs get the same
  component pass plus `scrubPlain`, and `maskURIPath` masks the scheme prefix
  before `://` through the same decoded-component path. P7 also treats a
  malformed/truncated `%` as a literal byte and keeps scanning in
  `decodeURIComponent`, and `maskURIAuthority` decodes both userinfo and host
  (a percent-encoded secret in the reg-name masks); test
  `TestP6R13MalformedPercentURIMask` (`p6_r13_test.go`).
  Query decoding applies both form `+`-as-space and literal `+` semantics
  (`maskQueryComponent`), covering partially percent-encoded secrets. R10
  makes literal span collection linear in matches (sorted sweep
  `literalMaskSpans` `:764`, `mergeSortedSpans` `:832`, `literalSpanProbe`
  test hook `:757`) and unions literal+numeric spans linearly (`unionMaskSpans`
  `:857`); longest-first order, whole-token rule for secrets shorter than
  8 bytes and only-matched-raw-span replacement are preserved; a non-secret
  URL stays byte-for-byte. `ResourceLink` `Name`/`Title`/`Description`/`MIMEType` and
  `ResourceContents.MIMEType` use `maskText` (`:459`), binary blobs untouched
  (`redact.go:108-115,214-219`). Tests: `p6_r7_test.go`, `p6_r8_test.go`,
  `p6_r9_test.go`, `p6_r10_test.go`.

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
