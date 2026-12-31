# internal/oauth/

## Responsibility

Client side of OAuth 2.0 for MCP servers that answer 401/403: a token store, a
one-shot loopback receiver for the authorization code, and a factory that builds
an `auth.AuthorizationCodeHandler` for the go-sdk transport. It supplies what the
SDK does not persist — client registration, tokens across restarts, the redirect
endpoint.

- `store.go:30` `Store` — `oauth.json` (tokens) and `oauth-clients.json` (client
  registrations) under one directory.
- `callback.go:29` `Callback` — loopback receiver, bound only during a login.
- `handler.go:26` `Handler` embeds `*auth.AuthorizationCodeHandler`; `NewHandler`
  (`handler.go:72`) wires options into the SDK config.

## Design

**The SDK does the protocol; this package does the state.** Discovery, dynamic
client registration, PKCE, code exchange and refresh belong to
`auth.AuthorizationCodeHandler` (`handler.go:192`). `NewHandler` only derives
the listener address, chooses pre-registered vs dynamic client, filters scopes,
seeds the token source from disk and installs the persistence hook. The SDK's
metadata, code-exchange and refresh HTTP client is the bounded `refreshClient`
(`handler.go:203`), so no step of the flow waits on a silent endpoint forever.

**Nothing binds until a token is needed.** The handler is built eagerly but opens
no socket; `NewCallback` runs inside the code fetcher (`handler.go:103`), only
after the server demanded authorization, so a healthy HTTP set has no open port.

**Redirect address comes from `redirectUrl`, never from a guess.** `callbackAddr`
(`handler.go:57-67`) parses the redirect URI and accepts only `http://` on a
loopback host (`127.0.0.1`, `localhost` or `::1` as a real loopback IP); a bad
scheme/host or a missing or `:0` port is refused (`oauth: неверный RedirectURL
%q: нужен http:// на loopback-адресе`), because the browser returns to exactly
that port and the receiver only listens on loopback. It runs only when no
external `Authorize` callback is installed (`handler.go:87-97`): the panel
supplies its own callback address (possibly `https` via `MCPRIG_PUBLIC_URL` or
panel TLS), so `NewHandler` skips the local receiver check. `Callback` still
refuses non-loopback listen hosts (`callback.go:65-67`, `isLoopbackHost:258-265`),
defaulting to `127.0.0.1:8947` (`callback.go:16,57-59`).

**`state` is mandatory and checked before `?error`.** `NewCallback` rejects an
empty state (`callback.go:52-54`); `handleCallback` compares state first
(`:177-181`), so a foreign redirect — including one carrying `?error=` — cannot
cancel the owner's pending login; then it reports `error`/`error_description`
(`:183-194`) or a missing `code` (`:196-204`) before serving the static success
page (`:206-213`, `successPage:267`). `Result` is `{Code, State, Iss}` (`:22`).

**One login at a time.** `Callback.Wait` rejects a second concurrent waiter
(`callback.go:106-112`); `Options.SingleAttempt` does the same process-wide via
a `CompareAndSwap` (`handler.go:98-100`), because a second link silently
invalidates the one the user already opened. `Wait` adds a 5-minute cap
(`callbackTimeout`, `callback.go:19,116-119`) only when the caller brought no
deadline. Delivery is guarded by `finished` via `deliver` (`callback.go:227`): a
callback after Wait ended or after a result was already delivered answers `409`
instead of a success page; if a successful delivery races a wait
timeout/cancel, `Wait` returns the delivered result; an unexpected `Serve` stop
fails the waiting flow, and `succeed`/`fail` close the receiver under the same
mutex.

**Tokens are keyed by server identity, not index.** `Key` (`store.go:25`) is the
first 32 hex chars of `sha256(name + "\x00" + url)`, so renaming a set keeps its
tokens. `Save`/`SaveClient` write the whole map atomically (`WriteNoSync`,
`store.go:171`) and roll back in-memory state on error (`:122-129`, `:151-158`).
`Store.SetWriteGuard` (`store.go:38-55`) wraps `Save`/`SaveClient` mutations
under `Store.mu`; the panel installs a guard (`manager/oauth.go:252-262`) that
holds the per-set lock and checks `Set.Instance` before writing, so a stale
login after DELETE/CREATE returns no write (R8–R10; R9 adds the manager
pre-`OpenStore` instance check and exercises the `SaveClient` guard from
manager tests; R10 adds the manager atomic pending publish and keeps
`OpenStore` in the manager per-set lock critical section; no production changes
in this package in R9/R10).
No fsync on purpose: the cache is recoverable by re-authorizing, and fsync on a
loaded disk blows the Connect deadline around `NewTokenSource` (`:162-165`).
`Load` treats a `null` token entry in `oauth.json` as no token (`store.go:109`),
and an unreadable/corrupt `oauth.json` or `oauth-clients.json` makes `OpenStore`
fail (the panel probe logs it with Warn) instead of silently ignoring it.

**Refresh without a browser needs the registration.** `savedTokenSource`
(`handler.go:228`) rebuilds an `oauth2.Config` from `ClientInfo{ClientID,
ClientSecret, TokenURL, AuthStyle}` (`store.go:41`) and uses `refreshClient`;
without it the token is served statically and an expired token just yields the
normal 401 flow. `refreshClient` (`handler.go:203`) has a 30 s timeout and
`sameHostRedirect` (`handler.go:208-222`): at most 10 hops, redirects only to
the same host:port (cross-host refused with `редирект на другой хост отклонён`),
and an `https` → `http` downgrade refused (`редирект с https на %s отклонён`),
so the Authorization header/refresh token never leaves the token endpoint's
host. Both paths wrap the source in `persistingSource` (`handler.go:253`),
which writes to disk only on a changed access token (`:263-280`) under a
background context.

**Token never reaches the caller.** This package sets no `Authorization` header;
the SDK's auth handler goes to the transport as `OAuthHandler`
(`internal/downstream/connect.go:275-279`) and attaches the bearer token above
the `SameHostRedirect` guard. The upstream client sees tools and results only;
error text is scrubbed by `config.ScrubSecrets` (`connect.go:114`).

**Browser is injectable two ways.** `Options.Browser` replaces `BrowserOpen`
(`handler.go:305`, `openBrowser:308` — `browserCommand` at `:318`:
`xdg-open` on Linux, `open` on macOS, `rundll32 url.dll,FileProtocolHandler` on
Windows, `Start` without waiting); its failure is a warning, not an error, and
the warning no longer repeats the URL. The log line before it
(`handler.go:105-106`) uses `authLogURL` (`:284-290`): scheme, host and path
only, with query (`state`, `code_challenge`) stripped, and a malformed URL is
logged as `[некорректный URL авторизации]`. `Options.Authorize` instead
receives the full URL and returns a `Result` — how the panel accepts the
redirect on its own public address.

**Read-only validation.** `ValidateStore` (`store.go:107`) checks
`oauth.json` and `oauth-clients.json` with the same `readJSON`/`decodeJSON`
(`store.go:131`) readability and format rules as `OpenStore` (a missing file is
normal; corrupt JSON or an unreadable file is an error), without creating or
chmodding files and without printing values; `doctor` calls it per set.
**Store protection uses the platform layer.** `OpenStore` calls
`platform.ProtectDir(dir, 0700)` and `readJSON` re-applies `platform.ProtectFile`
(DACL on Windows) on every load, so `oauth.json` and `oauth-clients.json` stay
readable only by the owner.

- **R4 safe validation error (2026-12-31).** `ValidateStore`/`validateStoreFile`
  (`store.go:107,117`) validate with `json.Unmarshal` and return only
  `oauth: повреждён файл <what> <path>: неверный формат JSON` on corruption,
  never a raw decoder message or file value; `OpenStore`/`decodeJSON`
  (`store.go:131`) keep the prior decoding behavior.

## Flow

Authorization (first connect to a protected server):
1. `oauthHandler` (`internal/downstream/connect.go:344`) returns nil when
   `block.Disabled` or no store.
2. `NewHandler` (`handler.go:72`): validate `RedirectURL`/`ServerName`, derive
   `addr` only without external `Authorize` (`:87-97`) and `key` (`:101`), load
   a saved token and, with a known registration, install `savedTokenSource` as
   `InitialTokenSource` (`:167-172`).
3. Transport connects, gets 401/403; the SDK starts the authorization-code flow
   and calls the fetcher (`handler.go:94`) with the authorization URL.
4. `SingleAttempt` CAS (`:98`) → log the redacted URL (`:105-106`) →
   `Authorize(ctx, url)` (`:107-112`) or `NewCallback(addr, stateFromURL(url))`
   (`:114`) → `Browser` (`:119-122`) → `cb.Wait(ctx)` (`:123`), whose
   `defer cb.Close()` frees the port.
5. Browser hits `GET /callback`; state check, then success page and `Result` on
   the buffered channel (`callback.go:206-218`).
6. SDK exchanges the code (over `refreshClient`); `NewTokenSource`
   (`handler.go:172-190`) saves the token and `ClientInfo` (`:175-188`) and
   returns `persistingSource`.

Refresh (later connects): `savedTokenSource` returns `persistingSource` over an
`oauth2.Config` built from `ClientInfo` (`handler.go:228-249`) using
`refreshClient`; `Token()` saves a changed `AccessToken` and logs a failed write
as a warning (`:263-280`).

## Integration

Consumers:
- `internal/downstream/connect.go:16,322` — builds the handler per HTTP server
  with merged `config.OAuth` fields, store, logger, browser, `SingleAuthorization`.
- `internal/manager/oauth.go:97` — panel flow: `OpenStore(DataDir/sets/<id>)`;
  `waitAuthorization:150` + `handleAuthCallback:190` are the `Authorize` side
  (panel sets `RedirectURL` to its callback URL and `CallbackPort: 0`, so
  `NewHandler` skips the loopback-only local receiver check);
  `CallbackURLFor` (`manager/oauth.go:278`) pins `<publicUrl>/oauth/callback`
  and `callbackURL` (`manager/oauth.go:282`) adds `https` when the panel serves
  TLS itself (`useTLS = m.tls != nil`).
- `cmd/mcprig/auth.go:93,117` — CLI: `OpenStore(setDir)` then `Connect` with
  `SingleAuthorization: true`; success is read back via
  `store.Load(oauth.Key(name, url))` (`:126`).
- `cmd/mcprig/main.go:258,514`, `cmd/mcprig/warm.go:184` — `OpenStore(stateDir())`
  for `serve`, `run` and `warm`.

Dependencies: `github.com/modelcontextprotocol/go-sdk/auth` and `.../oauthex`,
`golang.org/x/oauth2`, `internal/atomicfile` (write + rename), `internal/config`
(`OAuth` block, `OAuthFor`, `DefaultCallbackPort = 8947`).

Disk in scope: `<dir>/oauth.json` (tokens, `map[key]*oauth2.Token`, 0600),
`<dir>/oauth-clients.json` (`map[key]ClientInfo`), directory 0700
(`store.go:51-77`); on Windows the same protection is the platform DACL. Real
`<dir>`: `stateDir()` = `$MCPRIG_DATA_DIR`, `$XDG_STATE_HOME/mcprig`,
`~/.local/state/mcprig` or Windows `%LocalAppData%\mcprig`
(`platform.DefaultStateDir`, `cmd/mcprig/main.go`); `<data dir>/sets/<id>` for a
set's panel login and for `mcprig auth -set`.
