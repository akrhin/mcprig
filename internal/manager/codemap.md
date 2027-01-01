# internal/manager/

## Responsibility

The panel: one HTTP API/UI process that owns the server registry, the secrets
chain and one supervised child per set (`mcprig serve --config`). It alone
decides whether a running set is reloaded, restarted or left alone.

## Design

- **Files.** `api.go` (panel HTTP API and routes), `runtime.go` (set supervisor, reload/signal/status), `skills.go`
  (skills inventory, editor, synchronous approval), `browse.go`/`catalog_pages.go`/`probe.go` (browse sessions,
  bounded catalog pagination, probe), `health.go` (health cache and background poll/sweep), `setconfig.go`
  (`servers.json` generation), `oauth.go` (panel OAuth flow and `CallbackURLFor`), `prompt.go`, `tools.go`,
  `secrets.go`, `stats.go`/`calls.go`, `notify.go`.
- **Single aggregate root over `Options`.** `Manager` (`api.go:125`) holds `store`,
  `rt *Runtime`, `sec *Secrets`, `auth`, `health *healthCache`, `browse`,
  `routes []route`, `tls *tls.Config` and the OAuth maps `authFlows`/`authWait`
  (`api.go:126-168`); `New(Options)` (`api.go:50`) wires it and `Handler()` returns
  the `Manager` itself (`api.go:125`) — the type *is* the `http.Handler`
  (`ServeHTTP`, `api.go:561`). `Options` (`api.go:50`) comes from `FromEnv`
  (`api.go:78`: port 9091, data dir, host, bind IP, public URL, TLS cert/key pair,
  seed file, allowed hosts, proxy secret, trusted proxies, `AUTH=off`); test seams
  are `healthEvery`, `probe`, `catalog`, `running` (`api.go:126-152`).
- **Routing is an ordered table, errors are typed.** `buildRoutes` (`api.go:810`)
  returns anchored `route{re *regexp.Regexp, methods map[string]handlerFunc}`;
  `handlerFunc` is `func(*request) error` (`api.go:800`), `serveRoute` scans linearly
  (`api.go:881`), ids match `setPattern = ([a-z0-9][a-z0-9_-]{0,63})` (`api.go:808`).
  `ServeHTTP` (`api.go:561`) also sets `Cache-Control: no-store` for every `/api/*`
  path (`api.go:570-572`, `TestPhase7APIResponsesNoStore`). Handlers return
  `*httpError` (`api.go:907`) or `*conflictErr` (`runtime.go:219`);
  `fail` (`api.go:921`) maps them to 400/404/409, unknowns to a generic 500, and
  logs `err` through `safelog.Value` so CR/LF cannot forge a log line
  (`TestPhase7FailAndEnvLogsSanitizeError`).
- **Auth is a four-state machine plus throttling.** `modeNone | modeProxy |
  modePassword | modeProxyPassword` (`auth.go:23-31`) from presence of password
  and proxy secret (`newAuth`, `auth.go:236`); explicit `MCPRIG_AUTH=off` wins
  over password/hash/proxy secret and selects `modeNone` (`auth.go:269-271`),
  while `proxySecret` still enables trusted proxy headers; no credentials fails
  the start (`auth.go:278`). Sessions are memory-only (`sessionStore`,
  `auth.go:89`): 32
  random bytes + HMAC-SHA256, 12 h TTL (`auth.go:25,103-137`), so a restart logs
  everyone out. Login takes 5 failures/minute per IP, at most 2 concurrent scrypt
  hashes, 8 pending (`auth.go:187-197`); the failure map is capped at 1024 entries —
  expired windows are dropped on every write and the earliest window is evicted
  (`loginFailedOne`, `auth.go:620`). Malformed, empty, oversized, deadline-broken
  and multipart `/api/login` posts call `loginFailed`
  (`api.go:742,747,754,775`); `handleLogin` (`api.go:681`) caps the body at
  1 MiB (`MaxBytesReader`, `413` before password check), sets a 5 s read
  deadline (`loginBodyTimeout`, `api.go:42,709`) and multipart is rejected as an
  empty login without temp files. `ServeHTTP` sets the same deadline before
  dispatch for any request that may carry a body (`hasRequestBody`,
  `api.go:583-585,1109`: non-zero ContentLength or a Body other than
  `http.NoBody`), so JSON routes are covered too; the deadline is not cleared,
  a slow body cannot pin a connection or goroutine (`accept_body_timeout_test.go`).
  Form posts get localized HTML errors in EN/RU
  (`ui.go:41` `loginTexts`, `ui.go:41` `loginLang`: hidden `lang` form field,
  then `?lang`, then `Accept-Language` with `q` weights and Russian on a tie;
  `ui.go:189` `loginView` with `?theme=dark|light` forcing the palette
  (`loginTheme` `ui.go:161`), `EN`/`RU` and theme links built by
  `loginQueryLink` (`ui.go:171`) that keep other query parameters, hidden
  `lang`/`theme` fields so a form error keeps both choices, and
  `ui.go:218` `loginPageDataFor`; `ui.go:218` `loginTemplate` with
  `prefers-color-scheme`, skip link to `<main>`, `role="alert"` and
  `:focus-visible`), while JSON clients keep the JSON bodies and statuses
  (`login_ui_test.go`). When password sign-in is off
  (`handleLoginPage` `api.go:655`) `GET /login` keeps the `404` status but
  answers the localized `loginOffTemplate` explanation (`ui.go:355`,
  `ui.go:351` template) instead of a bare Not Found (`loginOffTexts` EN/RU).
  `handleLoginPage`/`handleLogin` check the HTTP method before `loginEnabled()`
  (`api.go:661,687`): proxy-only `GET /login` gets that `404` explanation,
  `POST`/`PUT /login` get `405`. The page CSP allows one static script by
  sha256 hash (`loginScript`/`loginScriptHash`, `ui.go:16-23`) that copies the
  fragment into hidden `next`; `safeNext`/`loginNext` (`ui.go:28,50`) accept
  only a local absolute path (default `/`) and a successful form POST answers
  `303` there. `apiState` returns `authMode` (`api.go:1215`); `POST /api/logout`
  is POST-only and clears the session/cookie under the usual cookie `Origin`
  check.
  A `MCPRIG_PROXY_SECRET` shorter than 32 characters logs a warning at
  `New` (`api.go:166`) but does not refuse the start
  (`TestPhase7ShortProxySecretWarnsAndStarts`; owner decision 2026-12-16,
  SEC-04). Proxy-secret
  attempts are limited by `proxySecretOK` (`auth.go:327-362`) to
  `proxyMaxFails = 10` per `proxyFailWindow = 1m` keyed by client IP via
  `proxyLimitKey` (`auth.go:496-504`: socket address, or the first untrusted
  address from `forwardedClientIP` `auth.go:466-487` walking `X-Forwarded-For`
  right to left and skipping loopback/`trustedNets` peers (`trustedProxyAddr`
  `auth.go:435-448`, `parseForwardedAddr` `auth.go:450-459`) only when the peer
  is explicitly listed in `MCPRIG_TRUSTED_PROXIES` (`peerInTrustedNets`
  `auth.go:420-431`; loopback is not implicit there, so a local process cannot
  rotate buckets by changing `X-Forwarded-For`); the header is ignored from
  untrusted peers, an empty or all-trusted chain falls back to the socket; map
  bounded `proxyFailsMax = 1024` (`accept_xff_limit_test.go`);
  the login limiter uses `peerTrusted` (`auth.go:413-415`, loopback plus
  `trustedNets`) and the same chain (`clientIP` `auth.go:551-561`,
  `loginIPs` `auth.go:566-575`);
  `ServeHTTP` (`api.go:561`) checks a header-present request before
  `hostAllowed`. Once an IP's window is full, a header-carrying request from it
  gets `429` + `Retry-After` before comparing the secret, even a valid one, and
  a wrong one does not increment the counter; other client IPs and requests
  without the header are unaffected (`auth_proxy_lockout_test.go`,
  `auth_predicates_test.go`). `withProxyVerdict` (`auth.go:314`) caches the
  result once per request across `trustsProxy`/`proxyOK`/host checks. `scryptKey` is RFC 7914
  on the stdlib
  (`scrypt.go:15`); hash `scrypt$N$r$p$salt$hash` (`auth.go:56`), parameters read
  from the stored hash rather than fixed in code (`auth.go:56-81`).
- **Pre-dispatch gates.** `checkCSRF` (`api.go:951`) rejects `Sec-Fetch-Site:
  cross-site`, compares `Origin` in full scheme/host/port (`api.go:1037`), allows
  `Origin: null` only without a session cookie and demands JSON bodies;
  `hostAllowed` (`api.go:1078`) is `httplisten.HostAllowed` (empty = loopback).
- **Supervisor: one state machine per set.** `Runtime` (`runtime.go:104`) keeps
  `procs`, `rings`, `locks`, `nonces` and `gens` (per-id process generation); a
  per-set lock serialises start/stop/restart/reload and delete/recreate
  (`setLock` refcounted, `runtime.go:182-211`; exported `SetLock`
  `runtime.go:215`),
  each child's attributes, signals and process tree go through `internal/platform`:
  on Unix `platform.ChildAttr()` sets `Setpgid` (plus `Pdeathsig: SIGTERM` on
  Linux as a backstop) and the parent also holds a pipe watchdog passed to the
  set as fd 3 via `MCPRIG_PARENT_WATCHDOG_FD` (`watchdog_unix.go`); the set's
  `serve` reads EOF and shuts down normally if the panel dies even by SIGKILL.
  On Windows `platform.Adopt` attaches the child to a Job Object with
  `KILL_ON_JOB_CLOSE`; `killTree`/`stopTree` (`runtime_proc_*.go`) terminate the
  Job or the group/process, and `platform.SignalOf` names a signal death. Readiness 15 s
  polled every 250 ms (`runtime.go:31-32`), 5 restarts with `1s<<n` backoff capped
  at 30 s (`runtime.go:36-37,415-428`), `stopGrace` 5 s SIGTERM→SIGKILL
  (`runtime.go:38,479`), 5 MiB log rotation (`runtime.go:45`);
  a failed `rotate` (`Write`/`rotate`, `runtime.go:1718,1235`) keeps the orphaned
  descriptor but stops writing to it at the 5 MiB ceiling: output beyond it is
  dropped, and `open` is retried after another 5 MiB of output; a successful
  retry resumes the file.
  `Logs` returns `([]string, error)` (`runtime.go:1151`): an unreadable file is an
  error, a missing one is an empty tail; `ServerLogs` (`runtime.go:1238`) logs that
  error and still returns the matching set lines. `Forget(id, gen)` (`runtime.go:229`)
  drops the proc, ring, nonce and generation only when `gen` still matches the
  current generation, and never deletes the refcounted set lock, so a delete of
  an old set cannot tear down a new set with the same id; `logWriter.Close`
  (`runtime.go:1716-1727`) closes the current rotated file that `wait` holds in
  `process.writer`. Rotation failures and the stale-fd ceiling are pinned by
  `panel_audit_test.go:89,134,226`; delete-vs-start/restart by
  `set_delete_test.go:28,61,112,158`; the restart-budget reset by
  `runtime_restart_test.go:71`.
- **Reload is a file protocol with a nonce.** `Reload` (`runtime.go:861`) re-reads
  the set and servers through `rt.reload` under the set lock, so a handler
  snapshot taken before another registry commit cannot win the last write. It
  writes `servers.json` through `WriteSetConfigContext` (`setconfig.go:252`),
  stores a random nonce in `reload.request`, signals the leader
  pid only (`killPid` call `runtime.go:823`, implementation
  `runtime_proc_unix.go:28` — stdio grandchildren must survive), then
  polls `reload.status` for that nonce with a higher generation within
  `reloadBudget` 3 s (`runtime.go:63`, `var` — test seam restored by
  `shortenReloadBudget`). `ReloadOutcome` (`runtime.go:614`); a
  refusal is a value, not an error, because the edit is already committed.
  Cancellation before the `servers.json` write returns cleanly and writes
  nothing; after commit the read/ack finishes under `context.WithoutCancel` plus
  `reloadBudget` and returns a committed outcome (`restartNeeded: ["process"]`,
  error `конфигурация набора записана, но перезагрузка не применена: …`), never
  a bare cancellation, and never rolls back. A stopped-set reload re-reads the
  registry under the set lock (`apiSetReload` `api.go:2090`) and answers `404`
  when the set was deleted instead of recreating its directory. A set
  that is no longer running, or a closing manager, is a state rather than a failed
  write: the API answers it `200 {"reloaded":false}`, and 500 is left to genuine
  write failures. A timeout keeps its cause: `readReloadStatusErr` distinguishes
  a missing file from a read/parse error (logged once, appended to `error`), and
  an answer without the expected nonce that carries `error` is appended as
  `ответ без метки: …`. A committed `servers.json` or `reload.request` write
  (directory fsync failed after rename) does not stop the reload: `SIGHUP` is
  sent, the ack wait continues, and `ReloadOutcome.DurabilityError` carries the
  scrubbed cause to the API (`apiSetReload` and `reloadSetView` expose
  `durabilityError` in the set view/response, never as 500). At start
  `WriteSetConfig` returns the committed path and explicit error; `startLocked`
  logs `Warn` and still spawns. `WriteSetConfig` runs `pruneLock` on the
  committed path too; `apiSetReload` stopped-set branch also answers 200 with
  `durabilityError` (scrubbed). `scrubClientError` strips the data-dir prefix
  and masks set secrets for these answers while the log keeps the full error;
  round 4 applies it to every client-visible error field (`apiSetReload`/
  `reloadSetView` `error`/`reason`/`reloadError`/`durabilityError`, servers.json
  write errors, DeleteSet `error`, `apiEnvGet` `remoteError`, `failed` maps of
  update/restart/reload), using relative paths/file names only and logging full
  causes; `Runtime.scrubReloadClient` scrubs readErr/nonceReason/out.Error/
  killPid/timeout/DurabilityError. Only env paths narrow generic redaction:
  explicitly known PUT/DELETE env values and an OpenBao-only DELETE pre-read
  value shorter than 8 bytes (after trim/Bearer normalization) are detected by
  `hasShortExplicit` (`api.go:1318`) and replaced with `shortValueRedacted`
  (`api.go:1320`) in `logEnvError`/`scrubEnvError` (`api.go:1341,1347`) and
  `setRemoteErr` (`secrets.go:313`) for response/log/stored `remoteError`/GET
  `/api/env`, while structured fields (`name`, `set`, `removed`, `source`,
  `partial`, `durabilityError`, `error`; log `msg/name/source/status/err`) stay;
  env values >=8 bytes use `appendScrubValue` + `***`, and `envSecrets`
  (`api.go:1375`) / `apiEnvList` keep the 8-byte floor so short current values
  do not turn another error generic. Non-env channels (prompt/browse/tools/
  skills/search/OAuth) use ordinary `config.ScrubSecrets` `***`/inventory and
  never replace a whole text/schema because of a short explicit value.
- **Set config is generated.** `BuildSetConfig` (`setconfig.go:106`, now taking `publicURL`) renders
  `setFile` (`setconfig.go:77`) 0600 into `<dataDir>/sets/<id>/servers.json`
  (`WriteSetConfig` `setconfig.go:242`, a bounded wrapper around
  `WriteSetConfigContext` `setconfig.go:252`, protects the directory with
  `platform.ProtectDir` and runs `pruneLock(ctx)` `setconfig.go:287` using
  `toollock.UpdateContext`/`UpdateSkillsContext`, returning context errors
  instead of proceeding or dropping them; `writeAtomic` is a test seam for
  committed durability):
  transport `http` on `/mcp` with `authToken`+`authTokens`,
  `allowAnonymous` for an open keyless set, `clientNames`/`keyProfiles` keyed by
  `stats.Fingerprint`, `toolOutTtl`, `setId` (the id the marker path carries) and
  `toolOutBase` — only the public marker base (`setToolOutBase` `setconfig.go:174`,
  value at `:137`): `MCPRIG_PUBLIC_URL`'s scheme, host and explicit port (path/query
  dropped), no set port appended when the public URL names none, an unspecified
  public host discarded; without a usable public URL the field stays empty — the
  set process derives a concrete configured host with the port it actually bound
  (`serveTransport`, `cmd/mcprig/main.go`), and a wildcard bind falls back to the
  request `Host`; `healthMonitor` {60000,120000} and
  `requestTimeout` 120000 are constants (`setconfig.go:140-141`), and a set write
  carrying either field is refused with 400 instead of silently dropping it;
  `rateLimit`, `profiles`, `search` and `skills` ride on `registry.Set`, so a set
  start or reload does not lose them; `${VAR}` stays unresolved — the set expands it.
- **Secrets are a chain with a TTL cache.** `Secrets` (`secrets.go:297`): OpenBao
  KV v2 (`secrets.go:107`; `BAO_ADDR`/`OPENBAO_ADDR`, `BAO_TOKEN`, `BAO_MOUNT`
  =secret, `BAO_PREFIX`=mcp) → `env.json` (`secrets.go:35`) → process environment
  (`resolve`, `secrets.go:474`); 30 s cache (`secrets.go:474`), errors never
  cached; `Resolve` fans out 8 at a time in declared order (`secrets.go:387`);
  `config.ReservedEnvName` names are never substituted (`secrets.go:118`).
  `newBaoClient` (`secrets.go:170-193`) bounds the OpenBao HTTP client by a 30 s
  timeout and a same-host redirect guard: at most 10 hops, redirects only to
  the same host:port and never `https` → `http` (`OpenBao: редирект на другой
  хост запрещён — проверьте BAO_ADDR`, `OpenBao: слишком много редиректов —
  проверьте BAO_ADDR`, `OpenBao: редирект с https на %s запрещён — проверьте
  BAO_ADDR`; `secrets_redirect_test.go`).
  Input validation errors are typed `secretValidationError` → API `400`;
  storage/OpenBao errors → `500` + log. `noteRemoteErr` keeps a real OpenBao
  error across a `404`/absent answer and only clears it on a successful value,
  and `Resolve` keeps the first real error. Non-string `env.json` values are
  skipped with a `Warn`. `envFile.commitLocked` follows the new disk state when
  `atomicfile.Committed(err)`; the API answers `500` with `partial:true` and
  `durabilityError` for a committed write and `partial:true` (`removed`,
  `source`, `error`) for a one-store delete, with data-dir paths stripped and
  set secrets masked (full error logged).
- **Health is a 15 s single-flight cache.** `healthCache.get` (`health.go:100`)
  loads under a background context so a cancelled browser request cannot poison
  the cache; probe timeout 15 s, outer budget 30 s (`health.go:20-33`).
  `fetchSetHealth` (`health.go:198`) checks `res.IsError` and reports
  `toolErrorText(res)` as the set error instead of parsing an error string as
  JSON. It decodes `FirstText(res)` through `decodeSetHealth` (`health.go:265`)
  into a `map[string]serverHealth` (`health.go:36`: `Name`, `Healthy *bool`,
  `Unknown`, `Error` capped at 500, `Isolation`): `healthy:null` (unknown or
  unloaded server) stays `nil` rather than turning into `false`, and each known
  row is copied into `out.Servers` (fresh bool pointer, no aliasing); a server
  missing from the list keeps the `нет в ответе list_servers` error.
  `noteHealth` (`health.go:384`) skips rows with `Healthy == nil`
  (`health.go:391-393`), so an unknown/unloaded server never produces a false
  `server.unhealthy` or `recovered` transition (`health_unknown_test.go`).
  The leader's probe goes through `loadGuarded` (`health.go:159`): a panic closes
  `wait` and leaves an empty view, so the next request retries instead of hanging
  on an open channel; canceling the inherited `base` context or hitting the
  probe's own deadline (`loadCtx`, `:131-137`) also abandons a probe that ignores
  `ctx` (`TestHealthCacheBaseCancelAbandonsHangingLoad`,
  `health_deadline_test.go`) and leaves the cache empty — the timeout case logs
  `проба здоровья набора не ответила за отведённое время` and returns the
  timeout error path instead of holding the caller. The background poll (`startHealthLoop` `health.go:299`) runs
  under `m.ctx` (`pollHealth` `health.go:362`): `Close` cancels the context before
  stopping, and `stopHealthLoop` (`health.go:327`) waits for `healthDone` no longer
  than `healthStopGrace` 2 s (`health.go:32`), so a probe that ignores cancellation
  does not hold the panel open.
  `downstream.HTTPTransport` (`health.go:211`) adds the set token and
  `stats.ServiceCallHeader`, keeping panel calls out of counters; the same
  builder serves the prompt catalog (`prompt.go:326`) and `warm`
  (`warm.go:151`), and in `internal/downstream/transport.go` it also refuses
  cross-host redirects.
- **OAuth is a channel handshake.** `authFlow{State,URL,Message}` (`oauth.go:29`) per
  `set\x00server`; `POST .../authorize` answers 202 and connects via
  `downstream.Connector` with an `Authorize` callback (`oauth.go:109-173`) that
  publishes the URL and blocks on a channel keyed by OAuth `state`
  (`oauth.go:175`); before connecting, `authorize` expands `${VAR}` and secret
  refs through `expandServer` (`oauth.go:111-116`), failing the waiting flow
  with the config error instead of dialing a broken server; it then sets
  `own.RedirectURL = redirect` (panel callback URL) and `own.CallbackPort = 0`
  (`oauth.go:136-137`), so `oauth.NewHandler` skips the loopback-only local
  receiver check and an `https` panel callback is allowed
  (`accept_oauth_expand_test.go`). Public `GET /oauth/callback` (`oauth.go:215`)
  consumes `state` once: it deletes the `authWait` entry on the first callback,
  so a repeated or unknown state answers `400` (`ссылка устарела или вход уже
  завершён — начните вход заново`). `deliverAuth` (`oauth.go:267-273`) sends to
  the waiting channel non-blocking; an undelivered code answers `409` (`код
  авторизации уже обработан или вход завершён — начните вход заново`) with no
  success page, and `authDonePage` shows only after delivery (`oauth.go:369`).
  Tokens go to `sets/<id>/oauth.json` (`oauth.go:105`), the set restarts
  (`oauth.go:168`), 10 min cap (`oauth.go:22`). The success page response uses
  `setHTMLHeaders` (CSP, `oauth.go:259`; `TestAuthorizationFlowDeliversCode`,
  `oauth_callback_test.go`).
  The OAuth-check session close error is logged with `Warn`. `CallbackURLFor` (`oauth.go:278`)
  builds `https://host:port/oauth/callback` when the panel serves TLS
  (`m.tls != nil`, `callbackURL` `oauth.go:290-305`); an empty or unspecified
  host is resolved, bracketed IPv6 is unwrapped and `net.JoinHostPort` restores
  the brackets (`isUnspecifiedAddr` `setconfig.go:188`, `oauth.go:294,305`), so
  an IPv6 panel address yields a valid callback URL; `MCPRIG_PUBLIC_URL` wins
  and a plain panel keeps `http` (`accept_callback_url_test.go`).
- **Panel reads mask secrets conditionally.** `maskServer` and
  `maskServerSecrets` (`api.go:2904`) back `GET /api/state`, `GET/POST /api/servers`
  and the update answer; `maskSecretMap` (`api.go:2866`) replaces a value with `***`
  when `config.IsSecretName` matches or `config.IsSecretValue` reports an
  explicit shape (token prefix, credentials in a URL or DSN, long high-entropy
  token), so URLs, hosts, paths and plain words stay literal and keys/map
  shape are preserved. `OAuth` is deep-copied and a non-empty `clientSecret` masked;
  the live registry entry is never mutated. A `***` sent back on update is restored
  by `registry.keepMaskedValues`/`keepMaskedOAuth` (`validate.go:772,763`), a masked
  key with no stored value is dropped, a `***` on `POST /api/servers` is dropped
  by `registry.AddServer` (`internal/registry/store.go:391`), and `/api/export`
  stays literal as the operator's backup.
- **Browse and quarantine are bounded pools.** At most 8 live MCP sessions, 15
  min TTL, 60 s call budget (`browse.go:27-34`), refcounted so close/sweep never
  cuts a call in flight (`browse.go:103,393,695`); `open` (`browse.go:178`)
  calls `busyLocked` (`browse.go:678`) before `browseConnect`, so when all 8 are
  busy the ninth open answers `409` (`errBrowseLimit`) without starting an
  upstream session or closing a new one (`TestPhase2BrowseOpen*`); a failed
  `crypto/rand` aborts the open instead of reusing a
  constant id; session-close errors are logged via `closeBrowseSession`; an
  error listing tools, resources or prompts fails the open with 502, while a
  jsonrpc -32601 refusal or a successful empty list is a legally empty catalog
  (`fillView`, `browse.go:311`); `catalog_pages.go` follows `nextCursor` up to
  `maxPages = 20` (`listAllBrowseTools`/`listAllBrowseResources`/`listAllBrowsePrompts`),
  refuses a `nextCursor` longer than `maxBrowseCursorLen` 4096 bytes without sending it,
  echoes a repeated cursor via `echoCursor` (secret scrub, then `shortCursor` = 64 runes
  plus `…`), and treats `Method not found` after page 1 as a listing failure; the same
  helper backs probe pagination, and the 30 s background health tick calls
  `m.browse.sweep()` so idle sessions past the 15-minute TTL are swept without a new open;
  errors and results carry the
  expanded server's secrets masked by the dynamic `panelSecretInventory`
  (`secret_inventory.go:19-98`): env/headers/refs plus every non-empty OAuth
  `clientSecret` and stored access/refresh token, remembering previous
  generations while a session is open; the same inventory serves probe, prompt,
  logs (`setSecrets` `setconfig.go:513`) and pre-check; `item.Error` in
  `/api/sets/<id>/skills` is scrubbed the same way (`skills.go:315-316`,
  `TestSetSkillsScrubsItemError`); resource and prompt results delegate to
  shared `internal/redact`: `scrubResourceResult` (`browse.go:615`) masks URI,
  MIMEType, Text and Meta with Blob untouched; `scrubPromptResult`
  (`browse.go:637`) masks description, Meta and every MCP Content type
  (`redact.Content`, not only TextContent; `browse_scrub_test.go`); prompt
  schema values (`scrubSchemaValues` `prompt.go:476`) use `redact.SchemaValues`
  and keep `json.Number`; descriptors are
  compared against `tools.lock.json`, divergence shows as `changed` and blocks the call
  (`browse.go:376`, `tools.go:35`); approval rewrites the lock with
  `approvedBy: "panel"` (`tools.go:83`).
- **Probe and browse follow the set's rules.** `POST /api/servers/<name>/probe` and
  `POST /api/browse` use `catalog_pages.go` (≤20 pages, `maxBrowseCursorLen` 4096,
  `shortCursor` 64 runes + `…` after scrubbing; repeat/excess page → `ok:false` in probe,
  `502` in browse; `Method not found` after page 1 fails closed). Both prepare the server through
  `expandServer` (`setconfig.go:489`) → `config.PrepareForConnect`: `${VAR}` resolved
  in `env`/header values only, reserved prefixes rejected, sandbox defaults filled.
  `connectorForServer` (`probe.go:94`) builds the one connector they share and attaches
  the OAuth store of the set that contains the server (`oauthStoreForServer`,
  `probe.go:103`, token in `sets/<id>/oauth.json`, a valid token wins over an expired
  one); its `Authorize` fails fast, so a
  probe never opens a browser. The child environment is `managerEnv`
  (`runtime.go:1026`): `childEnv` with `envValueRefs`, so `${VAR}` from `url`/`command`/
  `cwd` does not reach the probe child — the set gives those only through `envAllow`.
  `probeServer` reports `ConfigError` of the prepared copy
  (`probe.go:31`), which is why **Check**, probe and the set agree;
  probe draws its secret inventory from `newPanelSecretInventory`
  (`probe.go:37-49`, `secret_inventory.go:19-98`) so refreshed OAuth tokens
  and reloaded `clientSecret` stay masked in error text. A set whose
  `oauth.json`/`oauth-clients.json` is rejected by `oauth.OpenStore` is logged
  with `Warn` (set and path, no secrets) and treated as no saved token instead
  of silently skipped. Prompt catalog calls check `isError`
  (`list_commands: …` note; `fetchSchemas` returns an error rendered as
  `<server>: схемы недоступны: …`), so a tool-error text is never decoded as
  data.
- **Server log tails belong to the run that wrote them.** `clearServerLogs`
  (`setconfig.go:297`) runs only when `startLocked` starts a set with
  `restarts == 0` (`runtime.go:288`) — a manual stop keeps the lines, and an
  auto-restart after a crash appends to the same file under a new launch marker;
  a fresh start truncates the previous run's tails.

- **R4 lifecycle, locks, selectors and panel state (2026-12-31).**
  `registry.Set.Instance` (in-memory, `json:"-"`, `nextInstance`
  `internal/registry/store.go:33,160-161,265-266,583-584`) is checked under
  the set lock by `apiSetReload` (`api.go:2148`), `startSet`/`RestartSet`/
  `stopSet` (`api.go:2313,2334,2363`) and `Runtime.Reload` (`runtime.go:896`):
  an old snapshot answers `404`. `apiSetAdd` (`api.go:1859`) serializes
  creation with delete under `SetLock(candidate)` and cleans leftover
  `sets/<id>` (including `oauth.json`) before publishing, answering `409` if
  cleanup fails. Lock waits use `defaultLockWaitCeiling` 10 s and
  `operationTimeout()` (`setconfig.go`); `pruneLock` gets one bounded context,
  `Autostart` and key delivery are bounded, and `apiKeyRevoke` (`api.go:2699`)
  stops the set when deliverKeys (`api.go:2578`) cannot confirm the new key
  list. `Runtime.Reload` returns committed outcomes for any pre-signal failure
  after `servers.json` commits and prefixes unconfirmed acks with
  `применение перезагрузки не подтверждено: …`. `manager/stats.go:61-83`
  treats empty/`*`/`all` as the aggregate with `bySet` and `id:<id>` as one
  set (legacy `all` via `id:all`; bare other ids kept for compatibility).
  API `POST /api/sets/<id>/reload`/`/keys/<id>` map these outcomes; panel
  `web/app.js` uses canonical selectors and keeps Calls errors separate from
  KPI errors.
- **R6 serialization, reload budget and validate-before-cleanup
  (2026-12-31).** `apiKeyRevoke` (`api.go:2736`) takes the per-set lock before
  reading the set, revoking and deciding `running`, so revocation serializes
  with START: either it sees the published process and delivers/stops, or the
  later START reads the new key list (`stopSetLocked` `api.go:2393`; test seam
  `startBeforePublishHook` `runtime.go:323`). `reloadBudget` is one deadline
  from handler entry: `apiSetReload` (`api.go:2153`) starts
  `opDeadline := time.Now().Add(reloadBudget)`, passes it via
  `withReloadOpDeadline`/`reloadOpDeadline` (`runtime.go:902-918`) and uses
  `LockContext` for the set-lock wait and the remaining deadline for the
  stopped-set write; `Runtime.Reload` (`runtime.go:922-1084`) uses the same
  deadline for config write/`pruneLock`, `reload.request`, SIGHUP and ack,
  returning the honest committed outcome without SIGHUP when no budget remains.
  `apiSetAdd` (`api.go:1858`) uses `Store.AddSetAfter` (`store.go:569`):
  validation and port-conflict checks run before `removeSetDir` inside the
  callback (outside the global registry lock since R7), cleanup failure maps to
  `setDirCleanupError` (`api.go:2294`) and `409`, and an invalid CREATE leaves
  the leftover directory untouched. P7 adds `reloadFinishDeadlineHook`
  (`runtime.go:921-923`; nil in prod → `opDeadline`) and creates `finishCtx` in
  `Runtime.Reload` after `killPid`/`reloadPhaseAfterSignal` from
  `finishDeadline` (`runtime.go:1148-1153`; deadline semantics unchanged), so
  `p6_h5_reload_test.go` is deterministic (10 s budget before the signal,
  150 ms ack wait after it) and asserts the finish hook ran and the reload
  stayed well under the pre-signal budget.
- **R7 durability warning, bounded lookup and cleanup hook (2026-12-31).**
  `apiKeyRevoke` (`api.go:2764`) uses `Store.RevokeKeyWithWarning`
  (`api.go:2805`): a post-commit durability failure becomes scrubbed
  `durabilityMsg`, logs WARN (`api.go:2816-2820`), and the revocation still
  runs the fresh-state/instance-guarded path (last key stops via
  `stopSetLocked`, a remaining key delivers via `deliverKeys`; Windows
  reload-unsupported still stops with `reloadError`), answering `200` with the
  usual fields plus `durabilityError` (`api.go:2874-2876`); a pre-commit error
  returns before any apply. `apiSetAdd`
  (`api.go:1862`) keeps cleanup under the per-set lock with the
  `setDirCleanupHook` test seam (`api.go:1860,1912-1914`), outside the global
  registry lock via `AddSetAfter` reservations; the reload-budget test checks
  the `servers.json` actually written.
- **R8 bounded reload reads and OAuth instance binding (2026-12-31).**
  `Manager.New` sets `rt.reloadContext = m.store.SnapshotContext` (`api.go:297-299`);
  `Runtime.reloadContext` (`runtime.go:144-146`) and `reloadSnapshot`
  (`runtime.go:149-158`) give the deferred restart and `Runtime.Reload`
  (`runtime.go:963-975`) a deadline-aware reread of set+servers (legacy
  `rt.reload` kept for tests). `apiSetReload` (`api.go:2160`) uses
  `SnapshotContext` with `opDeadline` for the pre-lock snapshot (`api.go:2167`),
  the fresh snapshot under the set lock (`api.go:2201`) and passes snapshot
  servers to `Runtime.Reload`; the stopped branch builds `servers.json` from
  snapshot servers, and timeout/error responses scrub via
  `setSecretsFromServers` (`setconfig.go:598-613`) without another `Store.mu`
  read. `setReloadAfterFreshHook` (`api.go:2154-2156,2216-2218`) is the test
  barrier. OAuth: `authorizeTargetInstance` (`oauth.go:99`) captures
  `Set.Instance`; `authorizeForInstance` (`oauth.go:136`) passes it through
  `waitAuthorizationFor`/`setFlowFor`/`finishFlowFor`/`finishFlowMessageFor`
  (`oauth.go:251,420-465`), `flowViewFor` (`oauth.go:420`) hides another
  instance's flow; `guardOAuthStore` (`oauth.go:219-232`) installs
  `oauth.Store.SetWriteGuard` so the per-set lock holds the `Set` instance check
  across `Save`/`SaveClient`; `restartAuthorizedSet` (`oauth.go:234-245`) checks
  the instance under the per-set lock before `restartSetLocked`
  (`api.go:2410-2418`). Stale login returns `errOAuthStaleInstance` (`oauth.go:42`)
  and writes no tokens/restart. Tests: `p6_r8_lanea_test.go`,
  `p6_r8_s_test.go`, `p6_r8_r_test.go`, `p6_r8_test.go`.
- **R9 lazy reload secrets and OAuth pre-OpenStore guard (2026-12-31).**
  `apiSetReload` computes `secretsForScrub` (`api.go:2225-2231`) lazily only on
  error/durability/reason scrubbing paths from the already obtained `set,
  servers` snapshot; successful reload and pure deadline branches (initial
  `lookupErr`, `!locked` lockErr, `freshErr`) scrub with `nil` and never call
  `Secrets.Resolve`; `secretsResolveHook` (`secrets.go:382-394`) is the test
  seam. `authorizeForInstance` (`oauth.go:138`) checks `oauthInstanceCurrent`
  (`oauth.go:245-249`) under the per-set lock before `oauth.OpenStore`
  (`oauth.go:167`), repeats the check after open (`oauth.go:173`), installs
  `guardOAuthStore` after release (`oauth.go:180`, `Save` and `SaveClient`
  guarded), and checks again in `restartAuthorizedSet` (`oauth.go:266`);
  `authorizeBeforeOpenHook` (`oauth.go:47-49`) delays before the pre-open
  check. Flow state is keyed by instance (`flowViewFor`/`setFlowFor`/
  `finishFlowFor`/`finishFlowMessageFor`), so a new set starts `idle` and an old
  completion cannot overwrite a new pending flow. Tests:
  `p6_r9_lanea_test.go`, extended `p6_r8_lanea_test.go`.
- **R10 OpenBao-free reload and atomic OAuth publish/OpenStore (2026-12-31).**
  `Secrets.ResolveCached` (`secrets.go:390-424`) returns only active cache,
  `env.json` and process env (never OpenBao) plus a completeness flag;
  `reloadHiddenDetails` / `expandServerCached` / `setSecretsFromServers`
  (`setconfig.go:586-659`) provide cached snapshot inventory and the controlled
  hidden reason when incomplete. `apiSetReload` (`api.go:2160-2349`) uses
  `loadScrub` (`api.go:2226-2233`) only on error/durability branches after
  unlocking, never resolves secrets on success/stopped/pure deadlines, trusts
  `Runtime.Reload` outcomes as already scrubbed, and returns the hidden reason
  instead of raw error text when cached inventory is incomplete; `Runtime.Reload`
  (`runtime.go:854-915,1150-1182`) uses cached-only inventory/static
  `failCommittedStatic` and no Resolve; ack timeout keeps `200` `reloaded:false`
  with no network under the set lock. OAuth: `apiServerAuthorize`
  (`oauth.go:69-106`) rechecks `Set.Instance` and publishes `pending` under the
  per-set lock (stale POST `404`, `authorizeBeforePublishHook` seam);
  `authorizeForInstance` (`oauth.go:161-212`) runs pre-check, `openOAuthStore`
  (`:51-57` seam) and post-check inside the per-set lock critical section
  (DELETE waits), then installs `guardOAuthStore`; `oauthInstanceCurrent`
  (`:266-285`). Tests: `p6_r10_lanea_test.go`.
- **R11 snapshot-only reload responses/logs and key-revoke durability (2026-12-31).**
  `reloadSnapshotError` (`api.go:2131-2136`) resolves scrub secrets only from
  `setSecretsFromServers` (cached/local snapshot) and returns
  `reloadHiddenDetails` when incomplete; `apiSetUpdate` (`api.go:2072-2085`)
  snapshots servers once before `needsRestart` and uses it for restart/reload
  errors; `reloadSetView` (`api.go:2142-2190`, used by PUT, skills approve,
  key issue/revoke via `deliverKeys`) snapshots servers once, scrubs
  `DurabilityError`/`out.Error`/`RestartNeeded` from the snapshot with
  `scrubClient` (hidden if incomplete), logs via `scrubLog` and never calls
  `m.setSecrets`/`Secrets.Resolve`/OpenBao/fresh `Store.Server` on error paths;
  success/stopped-no-error resolve nothing. `apiKeyRevoke` (`api.go:2888-2903`)
  snapshots servers before `RevokeKeyWithWarning` and scrubs the durability
  warning through `reloadSnapshotError`. Stopped `apiSetReload` (`api.go:2300-2325`)
  logs scrubbed write/durability diagnostics only when inventory is complete
  (hidden reason otherwise, never raw `err`/`durabilityErr`) and running log
  (`api.go:2355`) scrubs via `config.ScrubSecrets`; responses hide paths. Tests:
  `p6_r11_lanea_test.go`. P7 extends the same snapshot rule:
  `reloadSnapshotLog` (`api.go:2139-2148`) logs from the same snapshot
  (`ScrubSecrets` when complete, `reloadHiddenDetails` otherwise, dataDir kept
  for the host log); `reloadSetsUsing`/`restartSetsUsing`/`restartSetsUsingEnv`
  (`api.go:3027-3150`) take one `m.store.Servers()` snapshot and scrub with
  `reloadSnapshotLog`/`reloadSnapshotError` (one `setSecretsFromServers`
  inventory: complete → `ScrubSecrets`/`scrubClientError`, incomplete →
  `reloadHiddenDetails`; no `m.setSecrets`/Resolve/OpenBao or fresh
  `Store.Server`); `restartSetsUsingEnv`'s skip pre-check uses the full
  `unresolvedEnvRefs` (`runtime.go:1713-1723`: `Secrets.Resolve` including
  OpenBao source presence) before restarting, so an OpenBao-only reference is
  not skipped as missing, while error/durability logs and responses after
  selection scrub from the cached/local snapshot without Resolve/OpenBao; test
  seam `restartSetsUsingEnvPickedHook` (`api.go:3015-3017`). Tests:
  `p6_r13_reload_paths_test.go`.

## Flow

- **Boot.** `Run` (`api.go:408`) calls `New` (`api.go:166`), which takes the
  data-directory lock (`lockDataDir`, `api.go:501`) before `registry.Open`
  and logs every `store.Dropped()` entry at Error (`реестр: запись отброшена при
  загрузке`, `api.go:231`):
  a `platform.LockFile` lock on `manager.pid`, its pid written, a second manager refused before
  `registry.json` is touched; `Close` (`api.go:336`) releases it and truncates
  the file to zero, the pid is diagnostic and the flock decides → `http.Server`
  with `ReadHeaderTimeout`
  15 s, `IdleTimeout` 60 s and no `WriteTimeout` → `Autostart`
  (`api.go:391`; it starts a set when
  `set.Autostart || (set.Resume && set.LastState == "running")`, so a systemd
  restart brings back what was running while a hand-stopped set stays down) →
  `toolout` cleanup loop → signal → shared shutdown budget (`DefaultShutdownBudget` 12 s):
  `srv.Shutdown` and `Manager.CloseUntil` run concurrently under one deadline.
- **Request.** security headers → panic recovery → `hostAllowed` → `/healthz`
  short-circuit (public; 503 when an `autostart` set is down, `api.go:481-486`) →
  `checkCSRF` → public `/login`, `/api/login`, `/api/logout`, `/oauth/callback` →
  `auth.check` → `servePanel` (embedded `web.FS()`, `panel.go:28`) → `serveRoute`
  → `fail`.
- **Start.** `startSet` (`api.go:2225`) and `RestartSet` (`api.go:2246`) take
  `SetLock` and re-read the registry under it, answering 404 for a set already
  deleted; then `Runtime.Start`/`StartLocked` (`runtime.go:243,212`) →
  `startLocked` (`runtime.go:252`) or `Runtime.RestartLocked`
  (`runtime.go:490`):
  `CanServe`, unresolved `${VAR}` and `portFree` are checked before any write,
  then config build+write, log open, spawn, `waitPort`; `confirmListener`
  (`runtime.go:375`) then verifies that the listening socket belongs to the
  child — inode against `/proc/<pid>/fd` on Linux (`listener_linux.go:18`), the
  short `listenerGrace` window elsewhere (`listener_other.go:7`). Failure kills
  the group and returns 409, success clears the notifier state. `portFree`
  (`runtime.go:1409`) retries `portInUse` five times 200 ms apart: a just-stopped
  set releases its port a few milliseconds late, while a foreign listener is
  still detected within a second. `portInUse` (`runtime.go:1487`) binds once via
  `portListenable` (`runtime.go:1491`), then dials every local probe address
  (`portProbeAddrs`, `runtime.go:1518`: the host itself for a concrete bind,
  else loopback and interface addresses, filtered by the wildcard family) with a
  150 ms timeout (`portInUseWith`, `runtime.go:1500`): macOS and Windows allow a
  listener on a specific address beside a wildcard bind, and a listening socket
  accepts the TCP handshake without `Accept`.
- **Crash.** `wait` (`runtime.go:461`) closes `done`, skips restarts for a
  requested stop or exit code 0, emits `set.crashed`, backs off, re-reads set and
  servers through `rt.reload` and calls `startLocked`; exhausted budget emits
  `set.restart_failed` once. A failed restart records the scrubbed cause in
  `p.err` (`перезапуск не удался: …`) and sends it in the webhook `error` field
  (`emitError`) so status and webhook do not show the stale restart counter.
  `stopProc` (`runtime.go:590`) no longer clears server
  tails: the lines explain why a server died.
- **Delete.** `apiSetDelete` (`api.go:2207`) holds `SetLock` across removing the
  registry entry, `StopLocked`, `removeSetDir`, `Forget(id, gen)` (generation
  captured before stop) and clearing notifications, then removes `sets/<id>`; a `removeSetDir` failure is
  logged in full and answers `500` with `ok:false`, `partial:true`, `error` and
  `cleanupError` (data-dir path stripped, set secrets masked). `ServerLogs`
  joins an unreadable set-log error with the server tail error.
- **Edit.** `PUT /api/sets/<id>` (`api.go:1862`) validates before writing, then
  `needsRestart` (`api.go:2030` — port change or a changed `${VAR}` via `serverEnvRefs` in any server field) picks
  `RestartSet` versus `Runtime.Reload`; a refusal becomes `setView.ReloadError`
  inside a 200 body. `autostart` rides through `buildSet`; `resume` is applied by
  `store.SetResume` after the write (`api.go:1678-1688`) and `needsRestart` does
  not see it, so flipping either startup flag never restarts the set.
  `apiSetReload` (`api.go:2090`) holds the set lock across the
  running check and, for a stopped set, only rewrites the file; a stopped set or
  closing manager from `Reload` is a 200 state, not a 500. `needsRestart`
  compares `serverEnvRefs` through `envChanged` (`api.go:2765`), so a changed
  `${VAR}` in HTTP headers, `skillsDir` or any other server field restarts the
  set; `stopSet` (`api.go:2297`) writes `lastState=stopped` under `SetLock`, so
  a concurrent START's `running` is not overwritten. `apiKeyIssue`
  (`api.go:2348`) issues, `apiKeyNote` (`api.go:2515`) signs and
  `apiKeyRevoke` (`api.go:2577`) revokes; delivery goes through `deliverKeys`
  (`api.go:2391`). After each mutation the `keyWriteHook` test seam runs before
  the re-read `m.store.Set(id)`; a nil set (concurrent delete) answers 404
  `notFound` instead of panicking (`key_race_test.go`). The token appears in that
  answer only, and `apiSetAdd` refuses a client `id` with 400 and drops a client `token` (`api.go:1548-1553`);
  when the new set has `autostart`, it starts the set before answering on
  `context.WithoutCancel` of the request's context (`api.go:1588`): a client
  disconnect cannot kill the fresh set, and the answer follows the actual
  start — a failure goes through `failSetAdd` (`api.go:1911`), which keeps the
  one-time token in a 409/500 body (`error` plus the set view) instead of
  logging and answering 201. `POST` also strips `lastState` (`api.go:1552-1553`)
  and applies `resume` with `SetResume` after `AddSet` (`api.go:1566-1574`).
- **Secrets and server edits.** `PUT /api/env/<NAME>` (`api.go:1170`) writes, then
  `restartSetsUsingEnv` (`api.go:2672`) restarts affected running sets in the
  background under `restartTimeout` 60 s (`api.go:47`), skipping sets that would
  lose a variable and naming them in `skipped`. `apiServerUpdate`
  (`api.go:1431`) reloads the using sets, except when `envChanged`
  (`api.go:2312`) forces `restartSetsUsing`; `apiServerDelete` (`api.go:1817`)
  stops them.
- **Reads.** `GET /api/sets/<id>/servers` → `healthCache.get` → `m.probe` →
  `fetchSetHealth` → MCP `list_servers`, then `noteHealth` logs only transitions
  (rows with `healthy:null` are skipped, never logged as unhealthy/recovered);
  `GET /api/calls` merges live `/stats` with on-disk history of stopped sets
  (`calls.go:77`); the live read marks itself with `stats.ServiceCallHeader`
  (`fetchSetStats`, `calls.go:242,247`), so the set returns the full snapshot;
  a stopped set returns its journal rows (`stats.TailFromDir`) with the same
  client labels and error texts, with no manager-side redaction — redaction stays
  in the set's own `/stats` for unproven callers (A12). A running set's failure
  is logged at `Warn` and lands only in `unreachable`; a stopped set's journal
  read error lands in `unreachable` and `errors` (`<set>: <reason>`) while its
  readable rows and counters are still merged, and a missing directory is empty,
  not `unreachable`; `apiSetStats`/`apiCalls` add partial data with errors instead
  of dropping rows. Pagination takes the
  `(before, before_seq)` / `(after, after_seq)` cursor: a running set numbers rows
  from its recorder (`stats/stats.go:68-72,166`), a stopped one from the file —
  `seqOf`, the day ordinal and the line number across segments — and
  either seq breaks ties of equal time; seq without `set` is rejected because
  numbering is per set (`calls.go:81-96,307`);
  `GET /api/stats` reads `sets/<id>/stats` (`stats.go:25`), distinguishes a
  missing directory (`unreachable`) from `os.Stat` errors and unreadable/corrupt
  history files (`errors`, partial data returned), and logs a directory error
  with `Warn`. Selector rules live in `stats.go:61-67`: `set=*` or an empty
  `set` is all sets, `set=all` selects an existing `all` set and is a wildcard
  only when no such set exists;
  `GET /api/sets/<id>/skills` → `apiSetSkills` (`skills.go:224`) answers
  `{enabled, dir, skills, counts, errors, lock}`: `skills` merges embedded and
  data-dir rows with `origin` (`embedded`/`set`) and `editable` through
  `skillInventory` (`skills.go:97`), then adds one row per valid skill of a
  server's `skillsDir` (`origin` `dir`, `server`, `active` only when
  `SkillsPriority` is `dir`). Before reading, `apiSetSkills` (`skills.go:224`)
  validates the path: `config.SetSkillsDirProblem` → `400` `skills.dir %q: %s`,
  a `filepath.Rel` containment check → `400` `skills.dir %q выходит за каталог
  набора`, then one `os.OpenRoot(setDir)`: `root.Stat(dir)` refuses a symlink
  escape/ENOTDIR as an `errors` entry (`каталог скиллов sets/<id>/<dir>: …`)
  without reading it, and on success `mcpserver.LoadSkillsRoot(root, dir)`
  (`internal/mcpserver/skills.go:328`) reads through the same open root, so the path is not
  reopened between the check and the read (no TOCTOU); absolute data-dir paths
  are stripped. `counts` holds
  `{embedded, dir, server, downstream, pending, approved}` — `dir` and `server`
  count valid rows only, `pending`/`approved` come from the lock views, not from
  files — and
  `lock` is `skillLockViews` (`skills.go:181`) over `toollock.ReadSkills`
  (`toollock.SkillsPath`) with `hash`/`approvedHash`/`state` plus `origin`
  (`copy`/`live`, from the marker on disk: `skillCopyOnDisk` `skills.go:123`
  repeats the set process's name+hash check) and `pending`. Directory errors
  and broken `skillsDir` rows are scrubbed by `scrubDataDir` (`skills.go:210`,
  trailing native/slash separators trimmed, then native and slash form) before
  `config.ScrubSecrets`; the `skills` block
  itself is edited through `PUT /api/sets/<id>` (`api.go:691`,
  `apiSetUpdate` `api.go:1929`) like `search`. The panel editor writes only the
  operator namespace through `os.Root`: `POST /api/sets/<id>/skills` and
  `GET|PUT|DELETE /api/sets/<id>/skills/{name}` → `apiSkillGet/Create/Update/Delete`
  (`skills.go:918/955/1009/1058`, routes `api.go:673-682`), with `skillMutation`
  (`skills.go:890`) serializing writes under `setLock`, re-reading the set under
  that lock and answering `404` after deletion without recreating the directory;
  `buildSkillFiles` (`skills.go:552`) checks the generated `SKILL.md` size
  against the 16 MiB total limit before decoding resources, and
  `skillWriteConflicts` (`skills.go:790`) refuses a file↔directory path
  conflict with an existing skill tree as `409` (`400` for a self-conflicting
  new set) before any write;
  `skillSetRoot(..., create=false)` distinguishes a missing set directory
  (`каталог набора <id> не найден`) from a missing skills directory
  (`каталог скиллов <dir> не найден`), and `create=true` (MkdirAll) is allowed
  only under the lock. `root.Close()` failures on those error paths are logged
  with `slog.Warn("skills: закрытие корня набора", ...)` instead of ignored.
  A running set is reloaded by SIGHUP. Every write body goes through `decodeSkillJSON`
  (`skills.go:470`), which re-decodes with `DisallowUnknownFields` after the
  plain decode: a typo such as `files` for `resources` answers
  `400 тело запроса: json: unknown field "files"` instead of creating an empty
  skill. `skillSetRoot` (`skills.go:606`) and `skillFsError` (`skills.go:662`)
  are `Manager` methods now: lock-file and skill filesystem errors go through
  `scrubServerError` (`api.go:1303`; client gets `what:
  scrubClientError(err)`, full error logged) so approve and skills errors no
  longer expose the absolute data-directory path (`panel01_paths_test.go`);
  `skillFsError` maps a filesystem permission refusal (`errors.Is(err,
  fs.ErrPermission)`) to `409` with `нет доступа` and a path escape to `409`
  instead of `500` (`TestSkillFsPermissionMapsToConflict`).
  `POST /api/sets/<id>/skills/approve` (`api.go:677`) →
  `apiSetSkillsApprove` (`skills.go:365`) approves one `{server, skill}` or
  `{all: true}` under the same `toollock.UpdateSkills` lock the set process
  uses, writes `approvedBy: "panel"` and answers the keys still approved after
  the write (`api.go:677`). Skills approve through `toollock.ApproveSkill`
  (`:342`), so the newly approved hash is stamped `hashVersion: 2` — a pending
  record left by an older release becomes current on approval; tools keep
  `toollock.Approve` and no hash version. Skill approval applies the reload
  synchronously: `skillReloadResult` (`skills.go:971`) waits on
  `skillReloadSelect`/`skillReloadOutcome` (`skills.go:937,937`) within
  `approveReloadBudget` = `reloadBudget` (3 s) + 7 s = 10 s (covering the set
  lock and configuration writes; a ready `done` result is drained and never
  dropped; budget errors avoid a raw `context deadline exceeded`), records the
  approval in `skills.lock.json`, answers `200` with `approved` plus a scrubbed
  `reloadError` and reload hint when the reload did not apply, `409` on a repeat
  and `200` with empty `approved` for `all:true` with nothing changed; a stopped
  set answers without `reloadError`;
  `POST /api/sets/<id>/prompt` renders a catalog, falls back to `tools.lock.json`
  names and scrubs secrets in notes, descriptions and parsed input schemas
  (`prompt.go:112-125`); `fillFromLock` (`prompt.go:220-246`) skips entries
  marked `Stale`, matching the tools list; `promptSecretValues` also adds each
  numeric secret's float64 rendering (`prompt.go:166-191`), so a schema that
  was decoded before masking still loses the rounded literal. `GET /api/sets/<id>/logs` and
  `…/servers/<n>/logs` put the read failure into the body as `error` next to an
  empty `logs` list; both tails are scrubbed with every set server's secrets
  (`expandServer(...).Secrets()`), and the path under the data dir is
  shortened before it leaves the panel.
- **Delete and shutdown.** `apiSetDelete` (`api.go:2207`) takes `SetLock` and
  deletes the registry row before stopping the process, so a START or restart
  that waited on the lock re-reads the registry and answers 404 while the process
  that did start is stopped by this call. It captures the process generation
  before `StopLocked`, drops the health cache, `RemoveAll`s the set directory
  because `servers.json` holds a live bearer token, calls `Forget(id, gen)`
  (which skips state of a newer generation) and `notifier.clearSet`:
  webhook transition marks are keyed `set/server`, and a deleted set would
  otherwise silence a new set with the same id (`notify.go:114`). `Close` cancels
  the manager context, and runs the whole stop under one shared deadline:
  `Run` creates a `DefaultShutdownBudget`-long context on the signal and passes
  it to `srv.Shutdown` and `Manager.CloseUntil(ctx)`; `CloseUntil` stops the
  health poll, closes browse sessions, calls `Runtime.CloseUntil(ctx)` and
  `notify.drain(ctx)`. Inside the runtime, phase caps are scaled from the
  remaining budget (`scalePhase`): locked sets, SIGTERM grace, SIGKILL
  confirmation, then `notify.post` retries only while the context lives; any
  phase that misses the deadline logs a warning and returns. The total stop fits
  well under systemd `TimeoutStopSec=15`; if the process is still killed, on
  Unix the parent-death watchdog pipe (fd 3) triggers shutdown and Linux
  `Pdeathsig` is the kernel backstop, while Windows Job Objects close with the
  panel handle and kill the set tree.

## Integration

- **Consumers.** `cmd/mcprig/main.go:218` (the `panel` branch of `parseCommand`)
  calls `manager.Run(manager.FromEnv(version))`, the panel entry point;
  `cmd/mcprig/doctor.go:393` uses
  `manager.NewSecrets(dataDir)`, `doctor.go:473` `manager.CallbackURLFor(...)`
  with TLS env flags; `internal/registry/sandbox_test.go:12` imports it in
  tests only.
- **Exported surface.** `Options`/`FromEnv`/`New`/`Run`; `Manager` (`Handler`,
  `Close`, `Autostart`, `RestartSet`, `ServeHTTP`); `AuthOptions`;
  `Runtime`/`NewRuntime`/`RuntimeStatus`/`ReloadOutcome` (`Logs`, `ServerLogs`,
  `Forget`); `BuildSetConfig`,
  `WriteSetConfig`, `LogPath`, `ReloadStatusPath`, `ReloadRequestPath`;
  `NewSecrets`/`Secrets`; `CallbackURLFor`.
- **Internal dependencies.** `config` (server model, permissions, profiles,
  `ValidatePublicURL`, `ScrubSecrets`, `ReservedEnvName`), `registry` (store, keys,
  `PublicSet`, `CanServe`), `downstream` (`Connector`, `BaseEnv`, `EnvFor`), `stats`
  (fingerprint, service-call header, rotation, `QuerySets`), `toolout`, `toollock`,
  `atomicfile`, `httplisten`, `oauth`, `redact` (shared MCP content/metadata/
  schema masking), `web` (embedded panel files).
- **External dependencies.** Only `github.com/modelcontextprotocol/go-sdk/mcp`
  (`mcp.NewClient`, `StreamableClientTransport`, `ClientSession`) in non-test
  code; `golang.org/x/oauth2` appears only in `runtime_statedir_test.go`; no
  OpenTelemetry import.
- **Disk it owns.** `<dataDir>/manager.pid` (the flock, not the file's presence,
  is authoritative; the file stays after exit, emptied on a clean stop), `<dataDir>/env.json`,
  `<dataDir>/registry.json` (through `registry`; a set carries `autostart`,
  `resume` and the manager-written `lastState`), and per set
  `<dataDir>/sets/<id>/{servers.json, mcprig.log, reload.request, reload.status,
  tools.lock.json, skills.lock.json, oauth.json, stats/, serverlogs/<server>.log}`; the panel also
  cleans tool-out files of panel and sets (`api.go:357-361`), and `sets/<id>` is
  removed with the set.
