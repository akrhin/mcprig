# downstream-oauth Specification

## Purpose

Defines the client-side authorization-code flow a downstream HTTP server may
trigger, separate from the panel's own access control. It contracts when a flow
starts, the authorization request and client registration, the loopback
redirect listener and its address, state validation, token storage and refresh,
and the two front ends: the panel entry and `mcprig auth`. The surrounding
`servers.json` shape is in the `config-format` spec; the `oauth` fields and
defaults are documented in `docs/en/configuration.md`. Panel access control is
`panel-auth`, and the surrounding server API is `panel-control-plane`.

## Requirements

### Requirement: Flow scope and trigger

The client-side flow MUST exist only for `http` downstreams; a `stdio` server
MUST get no OAuth handler. On HTTP it MUST start only when a request fails with
`401` or `403`, and a successful authorization MUST retry that request; a `403`
that is not a step-up challenge MUST be retried once and then reported as the
server's error. An absent or empty `oauth` block MUST leave the flow enabled;
`oauth.disabled` or a missing token store MUST remove the handler, keeping the
server's original error.

#### Scenario: A 401 or a 403 step-up starts the flow
- **WHEN** an enabled HTTP downstream answers `401` or a `403` step-up challenge to a request
- **THEN** the authorization flow starts and the request is retried after the code is exchanged

#### Scenario: A stdio server never asks for a token
- **WHEN** the downstream transport is `stdio`
- **THEN** no OAuth handler is attached and no listener can start

#### Scenario: Disabled or storeless means no flow
- **WHEN** `oauth.disabled` is true or the process has no token store
- **THEN** the handler is not created and the protected server keeps reporting its failure

### Requirement: Authorization request and client registration

The flow MUST use the authorization-code grant with PKCE (`S256`); discovery,
code exchange and refresh MUST be delegated to the MCP SDK. With an empty
`clientId` the flow MUST register as `mcprig` with the effective redirect URI,
grants `authorization_code` and `refresh_token`, response type `code`, and auth
method `none`. With `clientId` set it MUST use that pre-registered client,
sending `clientSecret` only when present. A `clientSecret` without an id MUST be
a configuration error.

#### Scenario: Dynamic registration for an anonymous server
- **WHEN** the server has no `clientId`
- **THEN** the flow registers `mcprig` with the effective redirect URI, both grant types and no client authentication

#### Scenario: A pre-registered client is used as configured
- **WHEN** `clientId` is set with or without `clientSecret`
- **THEN** dynamic registration is not attempted and the configured client credentials are used

#### Scenario: A secret without an id is refused
- **WHEN** `clientSecret` is set while `clientId` is empty
- **THEN** the block is a configuration error

### Requirement: Redirect URI and loopback listener

The effective `redirectUrl` MUST be sent verbatim as the redirect URI; its
default is `http://127.0.0.1:<callbackPort>/callback`. The listener MUST bind
exactly that host and port and MUST refuse a host that is not loopback
(`localhost`, `::1`, `127.*`). A `redirectUrl` without a port, or with port `0`,
MUST fail as a configuration error. The listener MUST admit one waiting flow,
exist only while it waits, and close when the wait ends.

#### Scenario: The default redirect binds the default loopback address
- **WHEN** the block leaves `redirectUrl` at its default
- **THEN** the flow sends `http://127.0.0.1:8947/callback` and the listener binds `127.0.0.1:8947`

#### Scenario: A non-loopback listener is refused
- **WHEN** `redirectUrl` names a host that is not loopback
- **THEN** the flow fails instead of opening a listener there

#### Scenario: A redirect without a port is refused
- **WHEN** `redirectUrl` carries no port or port `0`
- **THEN** the flow fails as a configuration error and nothing listens

### Requirement: State validation and wait limit

The flow MUST take `state` from the authorization URL; an empty state MUST abort
the flow. The loopback callback MUST compare `state` in constant time before any
other parameter; a mismatch MUST answer `400` and keep waiting. With a matching
state, `error` MUST answer `400` and fail the wait, a missing `code` MUST answer
`400` and fail the wait, and a present `code` MUST answer `200` with HTML and
deliver the code. A callback after the wait finished or the result was already
delivered MUST answer `409` instead of a false success page. When a successful
delivery races a timeout/cancellation in `Wait`, `Wait` MUST return the
delivered result, not the cancellation. An unexpected HTTP receiver stop MUST
fail the waiting flow rather than leave it silent. The wait MUST fall back to 5
minutes only when the caller has no deadline.

#### Scenario: State is checked before the error parameter
- **WHEN** a callback arrives with a wrong `state` and an `error` parameter
- **THEN** the answer is `400` for the state mismatch and the waiting flow keeps waiting

#### Scenario: A valid callback completes the flow
- **WHEN** the callback carries the matching `state` and a `code`
- **THEN** the answer is `200` with an HTML page and the code is delivered to the flow

#### Scenario: A second callback is a conflict
- **WHEN** a callback arrives after the flow already completed or its wait ended
- **THEN** the answer is `409` and no second result is delivered

#### Scenario: A failed redirect ends the wait
- **WHEN** the callback carries the matching `state` with an `error` parameter or without a `code`
- **THEN** the answer is `400` and the flow fails

### Requirement: Token storage

The store MUST key a token by the first 32 hex characters of
`sha256(serverName + "\x00" + serverURL)`. A set's tokens MUST live in
`<data dir>/sets/<set>/oauth.json` and a standalone process's in
`<data dir>/oauth.json`, with client registrations in `oauth-clients.json`
beside them. The directory MUST be `0700`, the files `0600`, and every write
MUST replace the file atomically. A `null` token entry in `oauth.json` MUST
load as no token without panicking; a corrupt or unreadable
`oauth.json`/`oauth-clients.json` MUST be logged with Warn and treated as no
saved token, not silently ignored.

#### Scenario: The key is stable for one server
- **WHEN** the same server name and URL are used
- **THEN** the store uses the same 32-hex key, and a different name or URL yields another key

#### Scenario: Store files are private
- **WHEN** the first token and client registration are saved
- **THEN** both files are `0600` in a `0700` directory and each write replaces the file atomically

### Requirement: Token refresh

A saved token MUST be loaded when the handler is built. When the saved client
registration and token URL are known, an expired token MUST be refreshed with
`refresh_token` without a browser, and a refreshed token MUST be written only
when its access token changed. The token HTTP client MUST time out after 30
seconds. When the token is stale without a usable registration, or a refresh is
refused as `invalid_grant`, the server MUST answer `401`/`403` and the ordinary
flow MUST run.

#### Scenario: A saved token refreshes without a browser
- **WHEN** a saved token is stale and its client registration and token URL are known
- **THEN** the flow refreshes it and writes the new access token without starting the listener

#### Scenario: A refused refresh falls back to the flow
- **WHEN** a refresh is refused as `invalid_grant` or the token is stale without a usable registration
- **THEN** the server answers `401`/`403` and the ordinary authorization flow starts

### Requirement: Panel authorize entry

The panel MUST start a flow with
`POST /api/sets/<set>/servers/<name>/authorize`, answer `202
{"state":"pending"}`, and answer a repeated POST while pending with `202` and
the current state without starting a second flow. An unknown set or server MUST
answer `404`; a server outside the set or without `url` MUST answer `400`.
`GET …/authorize/status` MUST answer `200` with `state`, `url` and `message`
and MUST NOT change the flow. An unfinished flow MUST end after 10 minutes.

#### Scenario: A pending flow is not started twice
- **WHEN** the start route is posted again while the server's flow is pending
- **THEN** the answer is `202` with the current state and no second flow runs

#### Scenario: A foreign or local server is refused
- **WHEN** the set or server is unknown, or the server is outside the set or has no `url`
- **THEN** the answer is `404` for an unknown name and `400` for a server without a remote address

#### Scenario: An unfinished flow ends after ten minutes
- **WHEN** no callback arrives within 10 minutes
- **THEN** the flow ends as `error` saying the link was not used

#### Scenario: A stale login does not apply to a recreated set
- **WHEN** a background login started for a set finishes after that set was deleted and recreated with the same id
- **THEN** the stale login writes no `oauth.json`/`oauth-clients.json` and does not restart the new set, its status flow is hidden from the new instance, and the new set does not inherit the old OAuth account

### Requirement: Panel callback

The panel MUST use its callback address as the redirect URI and MUST NOT open a
loopback listener. `MCPRIG_PUBLIC_URL` plus `/oauth/callback` wins when set;
without it the address is `<scheme>://<panel host>:<panel port>/oauth/callback`
where the scheme is `https` when the panel serves TLS itself (both
`MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` set) and `http` otherwise.
`GET /oauth/callback` MUST be public, reject other methods with `405`, and key
the flow by `state`: an unknown state, provider `error` or missing `code` MUST
answer `400`, and a matching state MUST answer `200` with an HTML page. After
success the panel MUST restart the set to load the token. The login MUST be
bound to the set instance captured at start: under the per-set lock the current
instance MUST be checked before `oauth.OpenStore` (a stale login MUST NOT create
the set directory or run `MkdirAll`/`ProtectFile`), `oauth.OpenStore` MUST run
inside that per-set lock critical section (so DELETE/CREATE waits for it),
the check MUST be repeated after opening the store, and it MUST run before
saving tokens or client registration (`oauth.json` and `oauth-clients.json` are
both guarded) and before restarting. A login finishing after DELETE/CREATE MUST
NOT write either token file or restart the new set, and the new set MUST NOT
inherit the old OAuth account. Flow state MUST be keyed by instance: the new
set's status MUST be `idle` after DELETE/CREATE, an old flow completion MUST NOT
overwrite a new instance's pending flow, and starting a login MUST recheck the
instance and publish `pending` under the same per-set lock so a delayed stale
POST answers `404` and cannot overwrite a new pending flow.

#### Scenario: The panel does not use a loopback listener
- **WHEN** the panel starts a flow
- **THEN** the redirect URI is the panel's own callback address and no loopback listener binds

#### Scenario: A TLS panel builds an https callback
- **WHEN** the panel serves TLS with `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` and `MCPRIG_PUBLIC_URL` is unset
- **THEN** the callback address is `https://<panel host>:<panel port>/oauth/callback`, while a plain panel keeps `http`

#### Scenario: PUBLIC_URL wins over the built scheme
- **WHEN** `MCPRIG_PUBLIC_URL` is set on a TLS panel
- **THEN** the redirect URI is `<publicUrl>/oauth/callback` with its path prefix kept

#### Scenario: The panel callback is public and keyed by state
- **WHEN** the browser returns to `GET /oauth/callback`
- **THEN** a matching state is accepted without a panel session with `200` HTML, an unknown state gets `400`, and another method gets `405`

#### Scenario: A successful flow restarts the set
- **WHEN** the panel's flow saves a token
- **THEN** the set is restarted so the server reads the token, and the status reports `ok` with a message

#### Scenario: A committed login does not cross set instances
- **WHEN** the panel's login succeeds after the set was deleted and recreated with the same id
- **THEN** the token and client writes are refused under the per-set lock, the new set is not restarted, and the old login reports an error

#### Scenario: A stale login does not recreate the set directory
- **WHEN** a stale login reaches the pre-open check after DELETE/CREATE
- **THEN** `oauth.OpenStore` is not called for the old instance and no set directory is recreated

#### Scenario: Flow state is isolated across instances
- **WHEN** a set is deleted and recreated while an old login flow exists, then a new login flow starts and the old one completes
- **THEN** the new set's status starts `idle` and stays the new flow's own state, never overwritten by the old flow's completion

#### Scenario: Delayed stale POST cannot overwrite a new pending flow
- **WHEN** an old instance's authorize POST is delayed until after DELETE/CREATE and a new instance has published its own pending flow
- **THEN** the stale POST answers `404` without publishing or overwriting the new pending flow

#### Scenario: OpenStore waits inside the per-set lock
- **WHEN** DELETE/CREATE of the same set races `oauth.OpenStore`
- **THEN** DELETE waits on the per-set lock until OpenStore releases, the stale login creates no `oauth.json`/`oauth-clients.json`, and the set directory stays absent

### Requirement: CLI auth

`mcprig auth` MUST take `-set <set>` or `-config <servers.json>` plus one
server name and reject both or neither. It MUST print the link, keep the
loopback receiver, allow one attempt per connector, and use the set's token
store with `-set` or the process data directory with `-config`. A server that
needs no token MUST exit 0 and say so; a saved token MUST be reported with the
instruction to restart the set. An unused link MUST fail after `-timeout`
(default `6m`) saying no token was saved.

#### Scenario: The link is printed for a browser elsewhere
- **WHEN** auth resolves a server to authorize
- **THEN** the authorization URL is printed and the receiver listens on loopback only

#### Scenario: A server without OAuth exits zero
- **WHEN** the target connects without needing a token during the wait
- **THEN** the command prints that no token was needed and exits 0

#### Scenario: An unused link fails
- **WHEN** no redirect arrives within `-timeout`
- **THEN** the command fails saying the token was not saved and to repeat `mcprig auth`

## Sources

- `go.mod:6` (MCP SDK dependency: PKCE, discovery, code exchange, refresh)
- `internal/config/config.go:261-289` (`oauth` block, validation, secret without id)
- `internal/config/config.go:291-324` (merge and default redirect URI)
- `internal/downstream/connect.go:240-264` (handler on the HTTP transport only)
- `internal/downstream/connect.go:304-328` (disabled block or missing store removes the handler)
- `internal/oauth/handler.go:53-67` (listener address from `redirectUrl`, port required)
- `internal/oauth/handler.go:72-152` (one attempt, DCR, pre-registered client, SDK config)
- `internal/oauth/handler.go:158-254` (saved token, refresh without browser, 30-second client, write on change)
- `internal/oauth/callback.go:15-19,42-112` (loopback listener, one waiter, 5-minute fallback)
- `internal/oauth/callback.go:131-185` (constant-time state first, error and code outcomes, loopback hosts)
- `internal/oauth/store.go:22-27,48-64,166-174` (token key, files, 0700/0600, atomic writes)
- `internal/atomicfile/atomicfile.go:24-53` (atomic replacement with mode `0600`)
- `internal/manager/api.go:472-475,657-662` (public callback route, authorize routes)
- `internal/manager/oauth.go:18-20,36-93` (flow states, POST start, status, target checks)
- `internal/manager/oauth.go:97-147` (panel redirect override, set restart after success)
- `internal/manager/oauth.go:150-186` (state-keyed wait, 10-minute flow)
- `internal/manager/oauth.go:188-246` (GET-only callback, outcomes, panel callback address)
- `cmd/mcprig/auth.go:32-59,69-133` (CLI selectors, printed link, 6-minute timeout, unsaved-token failure)
- `docs/en/architecture.md:294-315` (flow trigger, token storage, panel redirect)
- `docs/en/configuration.md:503-527` (the `oauth` fields and defaults)
- `docs/en/cli.md:106-139` (`mcprig auth` behavior)
