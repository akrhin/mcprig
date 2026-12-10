# internal/httplisten/

## Responsibility

Builds the whole HTTP surface of one set as an `http.Handler`: bearer auth,
Host/Origin policy, request-body cap, the stateless Streamable HTTP MCP
endpoint, `GET /healthz`, `GET /stats`, `GET /tool-out/{name}`,
`GET /tool-out/{set}/{name}` and the access log (`httplisten.go:1-4`).

It **does not listen**. There is no `net.Listen`, no unix socket, no systemd
socket activation and no TLS in this package: `serve` binds with
`net.Listen` and serves with `srv.Serve(ln)` (`cmd/mcprig/main.go:382-423`),
and the only TLS in the project is the panel's optional certificate
(`internal/manager/api.go:156-166`). So the directory exists to keep the policy
(identity, host, body, routes) separate from process startup and reload, not to
wrap a socket. The listener is bound before the handler is built, so the guard
receives the port actually served (`NewListening`, `cmd/mcprig/main.go:399`).

## Design

**Server and live policy.** `Server` embeds `http.Handler` plus `auth *authSet`
(`httplisten.go:36-38`). `SetAuth` swaps accepted tokens, openness, key names and
the service token in one step, so `POST /api/sets/<id>/keys` and a SIGHUP reload
take effect without restarting the set (`httplisten.go:40-80`): issuing a key over
`POST /api/sets/<id>/keys` delivers the new list with a reload
(`internal/manager/api.go:1914-1947`), and a SIGHUP applies it at
`cmd/mcprig/main.go:437-461`. Tokens are stored as `sha256` digests and compared
with `subtle.ConstantTimeCompare` against every entry, so token length does not
leak and a mismatch reveals nothing (`httplisten.go:96-122,82-90`). The
service token is a digest too, and an unset one matches nothing
(`httplisten.go:82-90`). An empty token set accepts nothing.

**Construction (`New`/`NewListening`, `httplisten.go:125-264`).** `New` keeps
`transport.port` for a set started by hand; `NewListening` takes the port the
listener actually bound, because `-addr` may override `transport.port`.

- missing `transport` or server → startup error; tokens come from
  `transport.authTokens`, falling back to a single `authToken`
  (`internal/httplisten/httplisten.go:149-151`);
- no token and `allowAnonymous` false → startup error, an unintended open set
  cannot start (`httplisten.go:148-153`);
- default path `/mcp`, must start with `/` (`httplisten.go:168-173`);
- empty `allowedHosts` warns and means loopback only; `"*"` warns that DNS
  rebinding protection is off for any Host (`httplisten.go:158-166`);
- tool-out lifetime from `toolout.FromEnv`, overridden by `transport.toolOutTtl`
  (`httplisten.go:175-191`);
- MCP handler: `mcp.NewStreamableHTTPHandler`, `Stateless: true`
  (2026-07-28/SEP-2567, one temporary session per POST while older protocol
  versions are synthesized by the SDK), `MaxRequestBodyBytes = 4 MiB`,
  `DisableLocalhostProtection: true` because `AllowedHosts` is the one Host
  policy, and `PropagateRequestCancellation: true` so a client disconnect cancels
  pre-start work (permissions/slot/dial) while a started call is detached in
  `callTool` and finishes to its deadline — only for >=2026-07-28 POSTs
  (`httplisten.go:192-215,31`).

**Routes** (`httplisten.go:222-246`):

| route | guard | notes |
| --- | --- | --- |
| `GET /healthz` | none | plain `ok` |
| `transport.path` | `openRoute=true` | anonymous only for an open set |
| `GET /tool-out/{name}` | `openRoute=false` | legacy/compat path; never anonymous, even on an open set |
| `GET /tool-out/{set}/{name}` | `openRoute=false` | panel sets: the marker carries the set id so a proxy on one origin routes by path (`setScopedToolOut` `httplisten.go:274`); another set's id, or any id when this process has none, is 404 |
| `GET /stats` | `openRoute=true` | registered only when a `*stats.Recorder` is passed; the full snapshot needs the claim `X-MCPRig-Caller: panel` plus `X-MCPRig-Service-Token`, compared in constant time with `transport.serviceToken`. Any other caller — a valid key, an open set, a missing token or a bad proof — gets `SnapshotRedacted`; the caller's `/mcp` tool calls are recorded as usual, while the `/stats` GET itself is not a stats entry (`httplisten.go:230-240,410-413`) |

**guard** (`httplisten.go:370-450`) is the per-request policy: methods
`GET/HEAD/POST/DELETE` else 405 with `Allow`; `HostAllowed(r.Host)`; `Origin`,
when present, must parse and pass `HostAllowed(u.Host)`; an absent
`Authorization` passes only for `openRoute && anonymous`, a presented one is
always verified (so a client that always sends a header never gets into an open
set for free); then context enrichment — key fingerprint
(`stats.WithClientKey`), panel service call only when both the claim header and
the proof header match the configured service token (`auth.serviceOK`,
`httplisten.go:424-427`), caller host without port, client label, request Host
(`stats.WithRequestHost` — the address a wildcard-bind `/tool-out` marker
names) — and `http.MaxBytesReader` at 4 MiB. The Host passed to the marker keeps
its host name but takes the port the listener actually bound (`listenPort` from
`NewListening`; `transport.port` only when built without one)
(`httplisten.go:435-445`), so `Host: 127.0.0.1:6633` for a set on 9611 names
`127.0.0.1:9611`: `/tool-out` is served by the set, not by whatever proxy or
client wrote the header.

**Host policy** (`httplisten.go:504-525`). Port is dropped on both sides; an
empty list means `127.0.0.1, localhost, ::1`; `"*"` admits everything. The same
`HostAllowed`/`HostOnly` serve the panel, so "not configured" never degrades into
"any host" (`internal/manager/auth.go:284,309,391`).

**Client label** (`httplisten.go:456-477`): owner's key name from
`transport.clientNames` wins; otherwise `stats.Label(fingerprint, userAgent)`
where the fingerprint comes only from a genuinely presented bearer value.

**tool-out** (`httplisten.go:264-336`; `setScopedToolOut` `:274-287`): name must be `^[0-9a-f]{16}$` and a
`<name>.owner` file must hold the reader's fingerprint plus the dump's own token,
both compared in constant time (`parseOwner`/`sameSecret`, `:349-361`); another
key, a missing or wrong `?t=`, an old sidecar without a token, a missing owner or
a missing file is 404 (never 403: a wrong name must not confirm a dump exists);
older than the TTL is 410; the body is served by `http.ServeContent`, so `HEAD`
and `Range` work; headers `nosniff`, `no-store`, `no-referrer`. The request log
line keeps `path` without the query, so the token is never logged (`:550-567`).

**Access log** (`httplisten.go:529-568`): `statusWriter` records the status and
keeps `Unwrap` so SSE flushing via `http.ResponseController` still works;
`logRequests` logs method, path, status, duration, remote — never headers, body
or the `Authorization` value.

**Timeouts are not here.** They belong to the caller: `ReadHeaderTimeout: 10s`,
`IdleTimeout: 60s`, and deliberately no `ReadTimeout`, because an SSE stream must
not be cut (`cmd/mcprig/main.go:402`).

## Flow

Inward, one HTTP request:

1. `logRequests` wraps the mux (`httplisten.go:264`), timing the request.
2. the mux picks the route and hands it to `guard` with the route's
   openness (`httplisten.go:222-246`).
3. `guard` checks method, Host, Origin, bearer, then writes the identity into
   the request context and caps the body.
4. `next.ServeHTTP` — the SDK's stateless handler resolves tools on the one
   `*mcp.Server` the set already built, or `toolOutHandler` serves a dump.

Outward, identity for the rest of the process: `stats.Recorder` receives the
client label and key fingerprint from the context; `toolout` owns the dump
directory under `toolout.Base()`/`tool-out`.

## Integration

- `cmd/mcprig/main.go:399` builds the handler after the recorder, bind and history,
  passes it to `http.Server`, and on SIGHUP applies a new key list through
  `handler.SetAuth` inside `reloadOnce` (`main.go:452-476`).
- `internal/manager/auth.go:292-395` reuses `HostAllowed`/`HostOnly` for the
  panel: one Host/rebinding policy, one loopback default.
- Depends on `internal/config` (`HTTPTransport`), `internal/stats` (labels,
  fingerprint, snapshots), `internal/toolout` (dump dir, owner, TTL) and
  `github.com/modelcontextprotocol/go-sdk/mcp`.
- Files on disk: `<toolout.Base()>/tool-out/<16 hex>.txt` plus `<name>.owner`.
- Tests: `httplisten_test.go`, `clientkey_test.go`, `toolout_test.go`.
