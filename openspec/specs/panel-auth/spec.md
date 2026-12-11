# panel-auth Specification

## Purpose

Defines who may reach the panel and how: the four access modes, the login
session and its cookie, the login failure limit, the origin checks on writes,
how `X-Forwarded-*` headers are trusted, and what an anonymous client receives.
The panel's data routes are contracted in `panel-api` (sets and keys) and
`panel-control-plane` (everything else); this spec is their common gate.

## Requirements

### Requirement: Four access modes

The panel SHALL take its mode from configuration: `none` with `MCPRIG_AUTH=off`,
`password` with `MCPRIG_PASSWORD` or `MCPRIG_PASSWORD_HASH`, `proxy` with
`MCPRIG_PROXY_SECRET`, and `both` when both are set. With no credentials and no
`off` the manager MUST refuse to start. In `both` either credential MUST be
enough for one request, and a proxy request MUST carry a non-empty `Remote-User`
header as well as the secret. A malformed `MCPRIG_PASSWORD_HASH` MUST refuse the
start.

#### Scenario: No credentials refuse the start
- **WHEN** the manager starts with no password, no proxy secret and no `MCPRIG_AUTH=off`
- **THEN** the start fails with a message naming `MCPRIG_PASSWORD` or `MCPRIG_AUTH=off`

#### Scenario: Either credential passes in both mode
- **WHEN** both a password and a proxy secret are configured
- **THEN** a request with valid proxy headers is admitted without a session, and a request with only a valid session is admitted too

#### Scenario: A proxy request needs the user header
- **WHEN** a request carries the proxy secret but an empty `Remote-User`
- **THEN** it is not admitted by proxy auth

#### Scenario: Malformed password hash refuses the start
- **WHEN** `MCPRIG_PASSWORD_HASH` is not a valid scrypt hash
- **THEN** the start fails naming `MCPRIG_PASSWORD_HASH`

### Requirement: Login session and cookie

A successful login MUST create a session held only in process memory for 12
hours and MUST set the `mcp_session` cookie signed with HMAC-SHA256. The
`Secure` flag MUST be set for the panel's own TLS, a trusted
`X-Forwarded-Proto: https`, or an `https` `MCPRIG_PUBLIC_URL`. A restart MUST log
every session out. `POST /api/logout` MUST delete the session, expire the cookie
and answer `{"ok":true}`. An expired, altered or unknown cookie MUST count as no
session.

#### Scenario: Cookie flags on login
- **WHEN** login succeeds over HTTPS
- **THEN** `Set-Cookie` carries `mcp_session` with `HttpOnly`, `SameSite=Lax`, `Secure`, `Path=/` and `Max-Age=43200`

#### Scenario: Restart logs the session out
- **WHEN** the manager restarts
- **THEN** a cookie issued before the restart no longer authenticates

#### Scenario: Logout ends the session
- **WHEN** an authenticated client posts `/api/logout`
- **THEN** the answer is `{"ok":true}` and the same cookie is refused afterwards

### Requirement: Login endpoint outcomes

`POST /api/login` MUST answer `400` for an empty `user` or `password`, `401`
for wrong credentials, and `200 {"ok":true,"user":…}` for a JSON client. The
login form MUST get the same failure statuses as an HTML page, and a successful
form post MUST redirect to `/` with `303`. `GET /login` MUST serve the form when
password auth is on, redirect an authenticated client to `/`, answer `404` when
it is off, and answer `405` to other methods.

#### Scenario: Empty field is a bad request
- **WHEN** `POST /api/login` carries an empty `user` or `password`
- **THEN** the answer is `400` and the password is not checked

#### Scenario: Wrong password is unauthorized
- **WHEN** the credentials do not match
- **THEN** the answer is `401` and no session is created

#### Scenario: Login page follows the mode
- **WHEN** the panel runs in proxy-only mode and a client requests `GET /login`
- **THEN** the answer is `404`

### Requirement: Login attempt limit

The panel MUST count failed logins per client address and MUST answer `429` with
`Retry-After` once 5 failures fall inside one minute; a success MUST clear the
count. At most two scrypt checks MUST run at once, and past eight checks and
waiters the login MUST answer `429` with `Retry-After: 5`. Behind a trusted
proxy the key MUST be the last `X-Forwarded-For` address the proxy appended, not
its socket address.

#### Scenario: Sixth failure within a minute is refused
- **WHEN** one client fails five times within a minute and tries again
- **THEN** the answer is `429` with `Retry-After` and the password is not checked

#### Scenario: Success clears the count
- **WHEN** a client logs in successfully after some failures
- **THEN** the failures no longer count against it

#### Scenario: A trusted proxy keeps clients apart
- **WHEN** two clients behind the same trusted proxy share its socket address
- **THEN** five failures of one client do not block the other

### Requirement: Anonymous access

An unauthenticated `GET /` (also `/ui` and `/ui/`) MUST redirect to `/login`.
Every other unauthenticated request MUST answer `401` with
`{"error":"нужна авторизация","login":true}`, except login, the public
`/oauth/callback` and `POST /api/logout`. `GET /healthz` is public for
authentication only. Every request, including `/healthz`, MUST carry a `Host`
admitted by `MCPRIG_ALLOWED_HOSTS`; an empty list MUST mean loopback only, and
a foreign `Host` MUST answer `403`.

#### Scenario: API call without a session
- **WHEN** an unauthenticated client calls an API route
- **THEN** the answer is `401` with `login:true`

#### Scenario: Root redirects to the login page
- **WHEN** an unauthenticated browser requests `GET /`
- **THEN** it is redirected to `/login` with `302`

#### Scenario: Health is public
- **WHEN** an anonymous client requests `GET /healthz`
- **THEN** the probe answers without a session

#### Scenario: Foreign Host is refused
- **WHEN** a request carries a `Host` outside `MCPRIG_ALLOWED_HOSTS`
- **THEN** the answer is `403`

### Requirement: Write request origin checks

Every `POST`, `PUT`, `PATCH` and `DELETE` MUST answer `403` when `Sec-Fetch-Site`
is `cross-site` or a present `Origin` does not match the request's scheme, host
and port. A write with no `Origin` or `Origin: null` MUST be refused when it
carries a session cookie, and `Sec-Fetch-Site` without `Origin` MUST be refused.
`POST /api/login` MUST be exempt from the missing-`Origin` and `null` refusals.
A non-empty body elsewhere MUST be JSON or the answer is `400`. Safe methods
MUST skip these checks.

#### Scenario: Cross-site write is refused
- **WHEN** a write arrives with `Sec-Fetch-Site: cross-site`
- **THEN** the answer is `403` and the handler is not called

#### Scenario: Origin must match the whole authority
- **WHEN** a write carries `Origin: http://localhost:3000` for a request on port 9091
- **THEN** the answer is `403` because scheme, host and port differ

#### Scenario: Cookie write needs an Origin
- **WHEN** a write carries the session cookie but no `Origin`
- **THEN** the answer is `403` and the handler is not called

#### Scenario: Non-JSON body is refused
- **WHEN** a write with a body declares a non-JSON `Content-Type`
- **THEN** the answer is `400`

### Requirement: Trusted proxy headers

`X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Forwarded-For` MUST be trusted
only when `MCPRIG_PROXY_SECRET` is set, the request carries a matching
`x-mcp-proxy-secret` compared in constant time, and the peer is loopback or
inside `MCPRIG_TRUSTED_PROXIES`; otherwise they MUST be ignored.
`MCPRIG_TRUSTED_PROXIES` MUST take IPs and CIDRs; an unparsable entry MUST refuse
the start and name it. A trusted proxy makes an `https` `Origin` match an `http`
request and the cookie `Secure`.

#### Scenario: An untrusted peer cannot spoof the scheme
- **WHEN** on a panel without its own TLS and without an `https` public URL, a request without the proxy secret carries `X-Forwarded-Proto: https`
- **THEN** the request still counts as `http`, an `https` `Origin` does not match, and the cookie is not `Secure`

#### Scenario: A trusted proxy matches the public origin
- **WHEN** a trusted proxy forwards `X-Forwarded-Host` and the browser sends the matching `https` `Origin`
- **THEN** the write passes the origin check

#### Scenario: A bad trusted-proxy entry refuses the start
- **WHEN** `MCPRIG_TRUSTED_PROXIES` contains a value that is neither an IP nor a CIDR
- **THEN** the manager refuses to start and names the offending entry

## Sources

- `internal/manager/auth.go:22-31` (cookie name, TTL, modes)
- `internal/manager/auth.go:33-48` (options)
- `internal/manager/auth.go:197-223` (`MCPRIG_TRUSTED_PROXIES` parsing)
- `internal/manager/auth.go:225-275` (mode selection, start refusal)
- `internal/manager/auth.go:283-333` (host, proxy and session checks)
- `internal/manager/auth.go:358-401` (password check, client address)
- `internal/manager/auth.go:403-407` (secure request)
- `internal/manager/auth.go:409-507` (login window and scrypt queue)
- `internal/manager/auth.go:509-536` (cookie set and clear)
- `internal/manager/api.go:434-492` (host check, CSRF gate, auth gate)
- `internal/manager/api.go:496-608` (anonymous answer, login, logout)
- `internal/manager/api.go:764-891` (origin and JSON checks)
- `internal/manager/api.go:520-595` (login statuses and redirect)
- `docs/en/panel.md:753-823` (access, session, limits, proxies)
