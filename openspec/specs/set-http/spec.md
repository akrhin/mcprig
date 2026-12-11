# set-http Specification

## Purpose

Defines the HTTP surface a set exposes to MCP clients and to the panel: the
single stateless MCP endpoint, its protocol versions and methods, the request
body limit, the Host/Origin policy, bearer keys, the public health probe, the
statistics endpoint and its panel-only full view, the tool-out dump endpoint,
and what the access log may carry. It is the boundary every client, proxy and
health check crosses.

## Requirements

### Requirement: Streamable HTTP endpoint

The set SHALL serve MCP over Streamable HTTP at `transport.path` (default
`/mcp`). The same endpoint MUST answer the current protocol version `2026-07-28`
and older protocol versions; there is no separate legacy listener.

#### Scenario: Current and older clients share the endpoint
- **WHEN** one client negotiates `2026-07-28` and another negotiates an older protocol version
- **THEN** both receive normal answers from the same endpoint

#### Scenario: Default path
- **WHEN** `transport.path` is absent
- **THEN** the endpoint is served at `/mcp`

### Requirement: Stateless POST, no GET stream

Every MCP message SHALL be a `POST`; the set MUST keep no session state between
requests and MUST NOT require a session id. Server-to-client notifications
SHALL travel over a long-lived `POST` `subscriptions/listen` stream, not over a
`GET` SSE stream. `GET` and `DELETE` on the endpoint MUST answer `405`, and any
other unsupported method MUST answer `405` with an `Allow` header.

#### Scenario: No session is required between requests
- **WHEN** a client POSTs a complete JSON-RPC message without any session id
- **THEN** the answer arrives in that HTTP response and the set keeps no state for the next request

#### Scenario: GET and DELETE are refused
- **WHEN** a client sends `GET` or `DELETE` to the MCP endpoint
- **THEN** the answer is `405` and no event stream is opened

#### Scenario: Notification stream is a POST
- **WHEN** the set sends `notifications/resources/list_changed` to a connected client
- **THEN** the notification arrives over the client's long-lived `POST` `subscriptions/listen` stream

### Requirement: Request body cap

One proxied MCP request body MUST be limited to 4 MiB (4,194,304 bytes). A
larger body MUST be refused with `413 Request Entity Too Large` and MUST NOT be
processed as an MCP message.

#### Scenario: Oversized body
- **WHEN** a client POSTs a 5 MiB body to the MCP endpoint
- **THEN** the answer is `413` and the message is not processed

### Requirement: Host and Origin allowlist

Every request except `/healthz` MUST pass a Host check against
`transport.allowedHosts`. An empty list MUST mean loopback only (`127.0.0.1`,
`localhost`, `::1`), `*` MUST disable the check, and ports MUST be ignored in
the comparison. A present `Origin` header MUST pass the same list. A mismatch
MUST answer `403`.

#### Scenario: Foreign Host is refused
- **WHEN** a request arrives with a `Host` that is not in `allowedHosts`
- **THEN** the answer is `403 forbidden host` and the MCP handler is not called

#### Scenario: Foreign Origin is refused
- **WHEN** a request carries `Origin: http://evil.example` and that host is not allowed
- **THEN** the answer is `403 forbidden origin`

#### Scenario: Empty list means loopback
- **WHEN** `allowedHosts` is empty and a request names `localhost` or `127.0.0.1`
- **THEN** it is admitted, while a public host name is refused with `403`

### Requirement: Bearer keys

The set SHALL accept any of its active keys as `Authorization: Bearer <token>`,
comparing the sha256 of the presented token against the stored hashes in
constant time per element. A presented token MUST match an active key.
A reload MUST swap the accepted key list live, so issuance and revocation need
no restart. A set with neither `authTokens` nor `authToken` and not open MUST
refuse to start.

#### Scenario: Any active key is accepted
- **WHEN** the set holds several active keys and a request presents one of them
- **THEN** the call is admitted and is attributed to the key that matched

#### Scenario: Key rotation needs no restart
- **WHEN** a key is issued or revoked and the set reloads
- **THEN** the new key is accepted and the revoked key is refused without a process restart

#### Scenario: Keyless set refuses to start
- **WHEN** a set has no keys and `allowAnonymous` is false
- **THEN** the set does not start and reports that a key is required

### Requirement: Unauthorized responses and the open set

A missing or wrong bearer token MUST answer `401` with
`WWW-Authenticate: Bearer`. A request without `Authorization` MUST be admitted
only when the set is open (`transport.allowAnonymous`) and the route is not
`/tool-out`. An open set admits the absence of a header only: any presented
`Authorization` MUST still match an active key, because openness never makes a
wrong token acceptable.

#### Scenario: Closed set without a token
- **WHEN** a client calls the MCP endpoint with no `Authorization` header on a closed set
- **THEN** the answer is `401` with `WWW-Authenticate: Bearer`

#### Scenario: Open set still refuses a wrong token
- **WHEN** the set is open and the request carries an `Authorization` value that is not an active key
- **THEN** the answer is `401`, because an open set admits only the absence of a header

### Requirement: Public health probe

`GET /healthz` MUST be public: it MUST NOT require a bearer token and MUST NOT
apply the Host/Origin policy. It MUST answer `200` with the plain text body
`ok`.

#### Scenario: Probe without credentials
- **WHEN** any client calls `GET /healthz` without a token
- **THEN** the answer is `200` and the body is exactly `ok`

### Requirement: Statistics endpoint and redaction

`GET /stats` MUST require the same bearer policy as the MCP endpoint; an open
set admits a request without a header. Without the panel proof it MUST answer
the redacted snapshot: counters and latencies stay, client labels become
`(аноним)` and upstream error texts are dropped.

#### Scenario: Key holder sees the redacted view
- **WHEN** a client with a valid key calls `GET /stats` without the service token
- **THEN** counters and latencies are returned, client labels are `(аноним)` and error texts are absent

#### Scenario: Claim alone proves nothing
- **WHEN** a caller sends `X-MCPRig-Caller: panel` with no token or a wrong one
- **THEN** the answer is the redacted snapshot and the caller's own calls are recorded as usual

### Requirement: Panel proof for the full snapshot

The full `/stats` snapshot MUST be returned only when the request carries both
`X-MCPRig-Caller: panel` and `X-MCPRig-Service-Token` equal to
`transport.serviceToken`, compared in constant time. An empty service token MUST
always answer redacted. A proven service call MUST NOT be counted; a claim with
a missing or wrong token is an ordinary counted call.

#### Scenario: Panel proof opens the full view
- **WHEN** the request carries both panel headers and the token matches `transport.serviceToken`
- **THEN** the full snapshot with real client labels and error texts is returned and the request is not counted

#### Scenario: No service token means no full view
- **WHEN** `transport.serviceToken` is empty
- **THEN** every `/stats` request, including one carrying both headers, gets the redacted snapshot

### Requirement: Tool-out requires a key

`GET /tool-out/{name}` and `GET /tool-out/{set}/{name}` MUST always require a
valid active key, even when the set is open: a request without `Authorization`,
or with a wrong token, MUST answer `401` and MUST NOT serve the file.

#### Scenario: Open set does not open its dumps
- **WHEN** a client calls `/tool-out/<name>` on an open set without a key
- **THEN** the answer is `401` and the file is not served

### Requirement: Tool-out ownership and lifetime

A dump MUST belong both to the key fingerprint that produced it and to its own
per-dump token (`?t=`). A malformed name, a foreign set id, a wrong or missing
owner, a foreign key, or a wrong or absent token MUST answer `404`, so a probe
cannot confirm that a dump exists. A dump past its TTL MUST answer `410`.

#### Scenario: Key alone is not enough
- **WHEN** the owner key is presented but the per-dump token is missing or belongs to another dump
- **THEN** the answer is `404`

#### Scenario: Foreign set id
- **WHEN** the path names a set id other than this listener's
- **THEN** the answer is `404`

#### Scenario: Expired dump
- **WHEN** the dump is older than the set's tool-out TTL
- **THEN** the answer is `410` with a message that the full answer is no longer stored

### Requirement: Serving a dump

A served dump MUST be `text/plain; charset=utf-8`, MUST support `HEAD` and
`Range`, and MUST carry `Cache-Control: no-store`, `X-Content-Type-Options:
nosniff` and `Referrer-Policy: no-referrer`.

#### Scenario: Range and HEAD
- **WHEN** a client sends `HEAD` or a `Range` request for a live dump
- **THEN** the length or the requested byte range is served without downloading the whole file

### Requirement: Access log carries no secrets

The HTTP access log MUST record method, path, status, duration and remote
address. It MUST NOT record the `Authorization` header, any other header, the
request body, or the query string, because the tool-out token travels in the
query.

#### Scenario: Token never reaches the log
- **WHEN** a client calls `/tool-out/<name>?t=<token>` with a bearer header
- **THEN** the log line names the method, path, status, duration and remote address only, with no token and no query

## Sources

- `internal/httplisten/httplisten.go:31-32` — 4 MiB cap
- `internal/httplisten/httplisten.go:52-123` — key hashes, open set, service token, constant-time compare
- `internal/httplisten/httplisten.go:130-265` — handler, stateless options, routes, `/healthz`, `/stats`
- `internal/httplisten/httplisten.go:271-336` — set-scoped and owner/token tool-out serving, 404/410, Range
- `internal/httplisten/httplisten.go:364-450` — method, Host, Origin, bearer, open set, body cap
- `internal/httplisten/httplisten.go:478-525` — bearer parsing, loopback default, host comparison
- `internal/httplisten/httplisten.go:550-568` — access log fields and omissions
- `docs/en/architecture.md:236-293` — statistics labels, panel proof, HTTP transport
- `docs/en/configuration.md:376-437` — transport fields, open set, allowed hosts, service token
- `internal/httplisten/httplisten_test.go:162-256` — Host, Origin, 413, public `/healthz`, 405
- `internal/httplisten/toolout_test.go:318-375` — tool-out needs a key, closed in an open set, 410
- `internal/mcpserver/skills_http_test.go:15-40` — `GET /mcp` is 405, notifications over POST
