# internal/httplisten/

## Responsibility

Builds the whole HTTP surface of one set as an `http.Handler`: bearer auth,
Host/Origin policy, request-body cap, the stateless Streamable HTTP MCP
endpoint, `GET /healthz`, `GET /stats`, `GET /tool-out/{name}`,
`GET /tool-out/{set}/{name}` and the access log (`httplisten.go:1-4`).

It **does not listen**. There is no `net.Listen`, no unix socket, no systemd
socket activation and no TLS in this package: `serve` binds with
`net.Listen` and serves with `srv.Serve(ln)` (`cmd/mcprig/main.go:408-449`),
and the only TLS in the project is the panel's optional certificate
(`internal/manager/api.go:156-166`). So the directory exists to keep the policy
(identity, host, body, routes) separate from process startup and reload, not to
wrap a socket. The listener is bound before the handler is built, so the guard
receives the port actually served (`NewListening`, `cmd/mcprig/main.go:424`).

## Design

**Server and live policy.** `Server` embeds `http.Handler` plus `auth *authSet`
(`httplisten.go:42-46`). `SetAuth` swaps accepted tokens, openness, key names and
the service token as one immutable `authPolicy` snapshot behind an
`atomic.Pointer` (`authSet.policy`), so each request reads the state current at
its start and never sees half a policy (`httplisten.go:47-101`); `SetAuth` takes
effect without restarting the set: issuing a key over
`POST /api/sets/<id>/keys` delivers the new list with a reload
(`internal/manager/api.go:2011-2046`), and a SIGHUP applies it at
`cmd/mcprig/main.go:462-487`. Tokens are stored as `sha256` digests and compared
with `subtle.ConstantTimeCompare` against every entry, so token length does not
leak and a mismatch reveals nothing (`httplisten.go:109-130,90-96`). The
service token is a digest too, and an unset one matches nothing
(`httplisten.go:94-100`). An empty token set accepts nothing.

**Construction (`New`/`NewListening`, `httplisten.go:137-274`).** `New` keeps
`transport.port` for a set started by hand; `NewListening` takes the port the
listener actually bound, because `-addr` may override `transport.port`.

- missing `transport` or server → startup error; tokens come from
  `transport.authTokens`, falling back to a single `authToken`
  (`internal/httplisten/httplisten.go:161-163`);
- no token and `allowAnonymous` false → startup error, an unintended open set
  cannot start (`httplisten.go:160-165`);
- default path `/mcp`, must start with `/` (`httplisten.go:179-184`);
- empty `allowedHosts` warns and means loopback only; `"*"` warns that DNS
  rebinding protection is off for any Host (`httplisten.go:170-178`);
- tool-out lifetime from `toolout.FromEnv`, overridden by `transport.toolOutTtl`
  (`httplisten.go:187-203`);
- MCP handler: `mcp.NewStreamableHTTPHandler`, `Stateless: true`
  (2026-07-28/SEP-2567, one temporary session per POST while older protocol
  versions are synthesized by the SDK), `MaxRequestBodyBytes = 4 MiB`,
  `DisableLocalhostProtection: true` because `AllowedHosts` is the one Host
  policy, and `PropagateRequestCancellation: true` so a client disconnect cancels
  pre-start work (permissions/slot/dial) while a started call is detached in
  `callTool` and finishes to its deadline — only for >=2026-07-28 POSTs
  (`httplisten.go:204-227,33`).

**Routes** (`httplisten.go:234-258`):

| route | guard | notes |
| --- | --- | --- |
| `GET /healthz` | none | plain `ok` |
| `transport.path` | `openRoute=true` | anonymous only for an open set |
| `GET /tool-out/{name}` | `openRoute=false` | legacy/compat path; never anonymous, even on an open set |
| `GET /tool-out/{set}/{name}` | `openRoute=false` | panel sets: the marker carries the set id so a proxy on one origin routes by path (`setScopedToolOut` `httplisten.go:281`); another set's id, or any id when this process has none, is 404 |
| `GET /stats` | `openRoute=true` | registered only when a `*stats.Recorder` is passed; the full snapshot needs the claim `X-MCPRig-Caller: panel` plus `X-MCPRig-Service-Token`, compared in constant time with `transport.serviceToken`. Any other caller — a valid key, an open set, a missing token or a bad proof — gets `SnapshotRedacted`; the caller's `/mcp` tool calls are recorded as usual, while the `/stats` GET itself is not a stats entry (`httplisten.go:242-252,425-431`) |

**guard** (`httplisten.go:403-497`) is the per-request policy: methods
`GET/HEAD/POST/DELETE` else 405 with `Allow`; `HostAllowed(r.Host)`; `Origin`,
when present, must parse and pass `HostAllowed(u.Host)`; one `auth.policy.Load()`
snapshot per request drives the bearer/openness check and context enrichment;
an absent
`Authorization` passes only for `openRoute && anonymous`, a presented one is
always verified (so a client that always sends a header never gets into an open
set for free); then context enrichment — key fingerprint
(`stats.WithClientKey`), panel service call only when both the claim header and
the proof header match the configured service token (`authPolicy.serviceOK`,
`httplisten.go:457-460`), caller host without port, client label, request Host
(`stats.WithRequestHost` — the address a wildcard-bind `/tool-out` marker
names) — and `http.MaxBytesReader` at 4 MiB. The Host passed to the marker keeps
its host name but takes the port the listener actually bound (`listenPort` from
`NewListening`; `transport.port` only when built without one)
(`httplisten.go:472-489`), so `Host: 127.0.0.1:6633` for a set on 9611 names
`127.0.0.1:9611`: `/tool-out` is served by the set, not by whatever proxy or
client wrote the header.

**Host policy** (`httplisten.go:550-572`). Port is dropped on both sides; an
empty list means `127.0.0.1, localhost, ::1`; `"*"` admits everything. The same
`HostAllowed`/`HostOnly` serve the panel, so "not configured" never degrades into
"any host" (`internal/manager/auth.go:297-344`).

**Client label** (`httplisten.go:502-523`): owner's key name from
`transport.clientNames` wins; otherwise `stats.Label(fingerprint, userAgent)`
where the fingerprint comes only from a genuinely presented bearer value.

**tool-out** (`httplisten.go:291-369`; `setScopedToolOut` `:281-289`): name must be `^[0-9a-f]{16}$` and a
`<name>.owner` file must hold the reader's fingerprint plus the dump's own token,
both compared in constant time (`parseOwner`/`sameSecret`, `:383,393`); another
key, a missing or wrong `?t=`, an old sidecar without a token, a missing owner or
a missing file is 404 (never 403: a wrong name must not confirm a dump exists).
The root directory is checked by `toolout.TrustedDir(dir)` (`:309`, untrusted
root → 404) and opened through `os.OpenRoot` (`:314`); `<name>.owner` and
`<name>.txt` are `Lstat`ed as regular files before reading/opening (`:322,337`)
and the opened file is `f.Stat`ed again (`:352`), so a planted symlink is
refused with 404 instead of followed (`accept_toolout_symlink_test.go`); older
than the TTL is 410 on both checks (`:342,357`); the body is served by
`http.ServeContent`, so `HEAD` and `Range` work; headers `nosniff`, `no-store`,
`no-referrer`. R10: a regular `<name>.raw` sidecar holding exact
`call_tool_result_v1` adds `X-Mcprig-Dump-Kind: call_tool_result_v1`
(`httplisten.go:361-367`); absent/wrong sidecar serves no kind header and nested
restore keeps the answer text. The request log line keeps `path` without the query, so the token
is never logged.

**Access log** (`httplisten.go:573-614`): `statusWriter` records the status and
keeps `Unwrap` so SSE flushing via `http.ResponseController` still works;
`logRequests` logs method, path, status, duration, remote — never headers, body
or the `Authorization` value.

**Timeouts are body-local.** The server belongs to the caller: `ReadHeaderTimeout: 10s`,
`IdleTimeout: 60s`, and deliberately no `ReadTimeout`, because an SSE stream must
not be cut (`cmd/mcprig/main.go:427`). `guard` sets a read deadline
(`bodyReadTimeout = 10s`, `httplisten.go:37`) only when the request may carry a
body (`hasRequestBody` `:494`: non-zero ContentLength or a Body other than
`http.NoBody`, called before wrapping at `:479-487`) before `next.ServeHTTP`; a bodyless GET/HEAD leaves
the connection deadline alone, and a started call/SSE response is unaffected
(`accept_body_timeout_test.go`).

## Flow

Inward, one HTTP request:

1. `logRequests` wraps the mux (`httplisten.go:596`), timing the request.
2. the mux picks the route and hands it to `guard` with the route's
   openness (`httplisten.go:226-250`).
3. `guard` checks method, Host, Origin, bearer, then writes the identity into
   the request context and caps the body.
4. `next.ServeHTTP` — the SDK's stateless handler resolves tools on the one
   `*mcp.Server` the set already built, or `toolOutHandler` serves a dump.

Outward, identity for the rest of the process: `stats.Recorder` receives the
client label and key fingerprint from the context; `toolout` owns the dump
directory under `toolout.Base()`/`tool-out`.

## Integration

- `cmd/mcprig/main.go:424` builds the handler after the recorder, bind and history,
  passes it to `http.Server`, and on SIGHUP applies a new key list through
  `handler.SetAuth` inside `reloadOnce` (`main.go:679`).
- `internal/manager/auth.go:297-344` reuses `HostAllowed`/`HostOnly` for the
  panel: one Host/rebinding policy, one loopback default.
- Depends on `internal/config` (`HTTPTransport`), `internal/stats` (labels,
  fingerprint, snapshots), `internal/toolout` (dump dir, `TrustedDir`, owner, TTL) and
  `github.com/modelcontextprotocol/go-sdk/mcp`.
- Files on disk: `<toolout.Base()>/tool-out/<16 hex>.txt` plus `<name>.owner` and, for full raw `CallToolResult` dumps, `<name>.raw` (text spills have no `.raw`).
- Tests: `httplisten_test.go`, `clientkey_test.go`, `toolout_test.go`,
  `accept_toolout_symlink_test.go`, `accept_body_timeout_test.go`.
