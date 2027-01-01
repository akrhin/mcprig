# panel-api Specification

## Purpose

Defines the HTTP contract of the panel: which status code means what, which
fields a set view may carry, and how set, key, `open` and `token` operations
behave. Key labeling, logs and the remaining routes are contracted in
`panel-control-plane`; the auth gate is `panel-auth`. It is the contract the
panel UI and external scripts rely on.

## Requirements

### Requirement: Status codes carry fixed meaning

The panel API MUST answer `400` for a request that cannot be used as sent, `409`
when a valid request is refused by state (port taken, set not up, no active key,
unresolved `${VAR}`, all 8 browse sessions busy), and `500` for an unclassified
failure whose body carries a generic line and never the cause, which goes to the
panel log with known secrets masked. A partial outcome — a set whose directory could not be removed after
deletion, a secret removed from one store only, a write committed but not
durable — MUST answer `500` with `partial: true` and the cause scrubbed of the
data-directory prefix and secrets in `error` (plus `cleanupError`,
`durabilityError` or `removed`/`source` where applicable), while the panel log
keeps the full context (paths and cause) with known secrets masked. Every
client-visible error field in panel API answers
(`error`, `reason`, `reloadError`, `durabilityError`, `cleanupError`, `failed`
maps, `remoteError`) MUST strip the absolute data-directory prefix and mask the
set's secrets; relative paths and file names MUST remain; the panel log MUST
keep the full context (paths and cause) with known secrets masked. On the env
paths (`PUT`/`DELETE /api/env/<NAME>` and OpenBao-only `DELETE` pre-read error
detail), explicitly known env values shorter than 8 bytes (after trim and
`Bearer ` normalization) MUST NOT be returned in any form, including in-token
and escaped forms: the error detail in the response, panel log, stored
`remoteError` and `GET /api/env` `remoteError` MUST be replaced by a generic
redacted message while structured fields (`name`, `set`, `removed`, `source`,
`partial`, `durabilityError`, `error`) stay and log fields `msg`, `name`,
`source`, `status` and `err` remain; env values of 8 bytes or more and the broad
secret inventory keep whole-text `***` masking. Other channels — agent prompt
schemas, notes and descriptions, browse, tool results and structured content,
skill resources, search/key errors and the OAuth flow — keep their existing `***`
and inventory masking and MUST NOT replace the whole text or schema merely
because a short explicit value is being scrubbed.

#### Scenario: Refused by state is 409
- **WHEN** a client asks to start a set whose port was taken by another process
- **THEN** the answer is `409` with the reason in `error`

#### Scenario: Internal cause is not leaked
- **WHEN** an unexpected failure occurs
- **THEN** the answer is `500` with a generic `error` and the cause appears only in the panel log

#### Scenario: A partial outcome names its scrubbed cause
- **WHEN** a set is deleted but its directory cannot be removed
- **THEN** the answer is `500` with `ok: false`, `partial: true`, `error` and `cleanupError`, the set is gone from the registry, and data-directory paths and secrets are masked

#### Scenario: Recorded approval with a failed reload stays 200
- **WHEN** `POST /api/sets/<id>/skills/approve` records the approval but the running set refuses or fails to confirm the reload
- **THEN** the answer is still `200` with the recorded `approved` list and a scrubbed `reloadError`, not `409` or `500`

### Requirement: State snapshot for first paint

`GET /api/state` MUST return the registry's `servers`, the `sets` views, the
`firstPort` of the allocation range, the running binary's `version` and
`authMode` (`none`, `proxy`, `password` or `proxy+password`). Every
entry of `servers` MUST keep its `env` and `headers` keys and map shape. A value
MUST be replaced with `***` when its key name is sensitive (`authorization`,
`token`, `key`, `secret`, `password` and compound or plural forms) or when the
value carries an explicit secret shape: a known token prefix (`sk-`, `ghp_`,
`ghs_`, `glpat-`, `arc_`, `xoxb-`, `AKIA`, `eyJ`), credentials in an address
(`scheme://user:pass@host` or a DSN `user:pass@host`) or a long high-entropy
token. A URL without credentials, an
absolute path, `host:port`, a hostname, an IP address, a number or a plain word
MUST stay literal. `oauth.clientSecret` MUST be
masked whenever it is set. A `***` sent back on update MUST keep the stored
value; on create there is no stored value, so the mask MUST be discarded — an
`env`/`headers` entry carrying it is dropped and `oauth.clientSecret` is not
set — and a stored value MUST NOT be overwritten by the mask; the export routes
MUST stay literal as the operator's backup.

#### Scenario: State answers all five keys
- **WHEN** an authenticated client calls `GET /api/state`
- **THEN** the body carries `servers`, `sets`, `firstPort`, `version` and `authMode`

#### Scenario: Server env and header values are masked
- **WHEN** a server's `env` or `headers` carries a value under a sensitive name or in an explicit token shape (known prefix, URL with credentials, long high-entropy string)
- **THEN** `GET /api/state` answers its key with the value `***` and the body carries no literal value

#### Scenario: Innocuous connection value stays literal
- **WHEN** a server's `env` carries a URL without credentials, an absolute path, `host:port`, a hostname, an IP address, a number or a plain word under an innocuous name
- **THEN** `GET /api/state` answers it literally while sensitive names and explicit token shapes are `***`

### Requirement: Set creation semantics

`POST /api/sets` MUST answer `201` and return a closed set's token exactly once.
A refusal that happens before the record exists (the named port is busy) MUST
carry `error` alone. A failed `autostart` MUST answer with the set view, its
`token` and an `error`, and the set MUST stay registered and stopped.

#### Scenario: Token is returned once
- **WHEN** a closed set is created
- **THEN** the `201` body carries the token and no later read of the set does

#### Scenario: Busy port leaves no record
- **WHEN** create names a port already taken by a process
- **THEN** the answer carries only `error` and no set is registered

#### Scenario: Failed autostart keeps the set
- **WHEN** create requests `autostart` and the start fails
- **THEN** the body carries the set view, its token and an `error`, and the set stays stopped

### Requirement: Set create fields

`POST /api/sets` MUST refuse a client-supplied `id` with `400`: the id comes
from `name`, and the backend never renames it silently. A client-supplied
`token` MUST still be dropped: a closed set's token is issued by the manager.
`open: true` MUST be accepted and MUST NOT issue a key or return a token.

#### Scenario: Create refuses a supplied id

- **WHEN** a create body carries `id: "Bad_Name!"` and `name: "ident-test"`
- **THEN** the answer is `400` naming `id`, and no set is registered

#### Scenario: Create ignores a supplied token

- **WHEN** a create body carries `token: "mine"`
- **THEN** the set gets a manager-issued key and only that token is returned once, and `"mine"` is not stored

#### Scenario: Open create has no token

- **WHEN** a set is created with `open: true`
- **THEN** no key is issued and the `201` body carries no `token`

### Requirement: Set update token and open

`PUT /api/sets/<id>` MUST accept `token`, assigning it to the set's primary
active key or creating a key when the set has none, without touching the other
keys; a non-string, non-null `token` MUST be `400`, and `null` MUST leave the
keys unchanged. `open` MUST be accepted and MUST reach a running listener by
reload, not restart. A change of `port`, or a new or changed `${VAR}` in any
server field (including `env`, HTTP `headers` and `skillsDir`), MUST restart
the set.

#### Scenario: PUT token replaces the primary key

- **WHEN** a running closed set is updated with `token: "new-value"`
- **THEN** the primary key carries `new-value`, the other keys still work, and the set took the change by reloading without a restart

### Requirement: Set identifier rules

A set id MUST match `^[a-z0-9][a-z0-9_-]{0,63}$`. The id is normalized to
lowercase and trimmed before the check (`internal/registry/validate.go:433`); a
value that still does not match MUST be refused with `400` and that rule in the
message.

#### Scenario: Case and edge whitespace are normalized
- **WHEN** a create body names the set `My-Lab`
- **THEN** the set is created with the id `my-lab`

#### Scenario: Invalid id is refused
- **WHEN** a create body names the set `My Set`
- **THEN** the answer is `400` naming the allowed characters and no set is created

#### Scenario: The id all is reserved for new sets
- **WHEN** a create body names the set `all` (or `ALL`)
- **THEN** the answer is `400` naming the reservation because `all` means all sets in statistics, and an existing registry record with id `all` still loads and updates

### Requirement: Lifecycle routes and delete atomicity

`POST /api/sets/<id>/start`, `/stop` and `/restart` MUST exist and MUST answer
`404` when the set was deleted under the operation. Deletion MUST be atomic with
start, restart and a recreate of the same id: the start either runs and is
stopped by the delete, or answers `404`, leaving no orphan process or occupied
port. Deletion MUST hold the set lock through stop, directory removal and
forgetting only the process generation it started with, so a delete never
removes a new set with the same id. Each registry set MUST carry an in-memory
instance generation (not serialized): a reload or STOP from an old snapshot
MUST answer `404`. A new set MUST be published only after any directory left by
a partial delete of the same id is removed under the set lock; that cleanup
MUST NOT hold the global registry lock (registry reads, reloads and key
revocations of other sets MUST NOT wait for it), and the validated id and port
MUST stay reserved with conflicts re-checked before publication; a cleanup
failure MUST answer `409` and MUST NOT reuse the old directory or `oauth.json`.
If the set directory cannot
be removed, deletion MUST still remove the set from the registry and stop it,
and MUST answer `500` with `ok: false`, `partial: true`, `error` and
`cleanupError`, naming the remaining `sets/<id>` directory and bearer key, with
data-directory paths stripped and the set's secrets masked.

#### Scenario: Start racing a delete
- **WHEN** a delete removes the set while a start waits for the set lock
- **THEN** the start answers `404` and no process keeps the port

#### Scenario: A leftover set directory is a partial delete
- **WHEN** removing the set directory fails during a delete
- **THEN** the answer is `500` with `ok: false`, `partial: true`, `error` and `cleanupError`, and the set is stopped and gone from the registry

#### Scenario: Old instance reload or STOP after recreate
- **WHEN** a reload or STOP with an old registry snapshot reaches a set id that was deleted and recreated with a new instance
- **THEN** it answers `404` and does not touch the new set or its directory

#### Scenario: Partial delete leftovers are not inherited
- **WHEN** a create reuses an id whose directory remained after a partial delete, with `oauth.json` in it
- **THEN** the leftover directory is removed under the set lock before the record is published; if cleanup fails the answer is `409` and the old OAuth store is not inherited

#### Scenario: Cleanup of one set does not block other sets
- **WHEN** leftover cleanup for set A is in progress
- **THEN** reading the registry, reloading or revoking keys of another set B completes without waiting, and a concurrent create sees A's id and port as reserved

### Requirement: Key issuance preserves earlier keys

`POST /api/sets/<id>/keys` MUST return the only copy of the new token, MUST keep
earlier keys active, MUST serve at most 8 active keys and MUST answer `409` for
the ninth. A running set MUST take the new key by reloading, not restarting.

#### Scenario: Ninth key is refused
- **WHEN** a set already has 8 active keys and another is issued
- **THEN** the answer is `409` and no key is added

#### Scenario: Running set reloads
- **WHEN** a key is issued for a running set
- **THEN** the set is reloaded and keeps running

### Requirement: Revoking the last key stops the set

`DELETE /api/sets/<id>/keys/<keyID>` MUST revoke one key and leave the rest
working. Revoking the last active key MUST stop the set and answer with
`stopped: true` and `activeKeys: 0`. If the updated key list cannot be delivered
or confirmed for a remaining key, the set MUST be stopped and report `stopped:
true` with a scrubbed `reloadError`, so a revoked key never stays usable. A committed durability failure MUST still apply it, answering `200` with a scrubbed `durabilityError`.

#### Scenario: Last key revocation stops the set
- **WHEN** the only active key of a running set is revoked
- **THEN** the set is stopped and the body carries `stopped: true` and `activeKeys: 0`

#### Scenario: Unconfirmed key delivery stops the set
- **WHEN** revoking one of several active keys cannot deliver or confirm the new key list to the running set
- **THEN** the set is stopped so the revoked key no longer works, `stopped: true` and a scrubbed `reloadError` are returned

#### Scenario: Committed durability warning still applies revocation
- **WHEN** the registry rename succeeded but its directory fsync failed while a key is revoked
- **THEN** the revocation still applies (delivery to a running set or stopping the last-key set), the `200` answer keeps the usual fields plus a scrubbed `durabilityError`, and a WARN is logged; a registry error before the commit fails the request and applies nothing

### Requirement: Reload without a restart

`POST /api/sets/<id>/reload` MUST answer
`{"reloaded","generation","applied","restartNeeded","error","durabilityError"}`.
For a stopped set
with an active key it MUST answer `200` with `reloaded: false` and write the
file; a stopped set without an active key MUST NOT write `servers.json` and MUST
name the missing-key cause. A change the process cannot apply live MUST report
the field in `restartNeeded`. On Windows, where `SIGHUP` cannot be delivered,
a reload of a running set MUST write `servers.json`, report
`restartNeeded: ["process"]` and answer `reloaded: false` with the cause in
`reason`; the new configuration MUST apply on the next start. A set deleted
or recreated with a new instance before the reload acquires the set lock MUST
answer `404` and MUST NOT recreate the set directory. `reloadBudget` MUST cover
one bounded registry snapshot of the set and its servers (a single `Store.mu`
acquire) before the set lock, the fresh snapshot under it, the running set's
runtime reread under the same deadline, the set-lock wait, config write/`pruneLock`
and the ack wait from one total deadline
started at handler entry: the ack gets only the remaining share of that budget,
not a fresh window. If any registry read (including the runtime reread) passes
the operation deadline, the handler MUST fail within the budget as a scrubbed
`500` without rereading the registry or waiting on `Store.mu` again for the
error response. The stopped branch MUST build `servers.json` from the snapshot's
servers. Secret scrubbing of error, refusal or durability text MUST use only
the already obtained set/server snapshot and a cached/local inventory (active
cache, `env.json`, process env), never `Secrets.Resolve`/OpenBao or a fresh
`Store` read. For response and log scrubbing on the error, durability,
`reloadError`, `restartNeeded` and ack-timeout branches no
`Secrets.Resolve`/OpenBao call is made and no fresh `Store` is read. On the
reload path a successful or stopped reload and the pure deadline branches
(snapshot timeout, set-lock timeout, runtime reread timeout and ack timeout
without diagnostic text) MUST perform no secret resolution and no OpenBao call,
and the set-lock timeout branch MUST stay bounded within `reloadBudget` without
registry or secret rereads. A successful restart still resolves `${VAR}` to
start the process, and `PUT /api/env/<name>` and `DELETE /api/env/<name>` check
variable source presence (including OpenBao, through the full
`unresolvedEnvRefs`) before restarting, so a set with an OpenBao-only value
restarts instead of being skipped as «нет переменной». When the cached
inventory is incomplete for any referenced `${VAR}`, raw error/durability text
MUST be replaced by the controlled reason `детали ошибки скрыты: секреты набора
недоступны без OpenBao` (never returned or logged raw), and no network call may
run under the per-set lock. The same cached/local snapshot rule MUST apply to
every reload path — `PUT /api/sets/<id>`, `PUT /api/servers/<name>` (reload and
environment restart), `PUT /api/env/<name>` and `DELETE /api/env/<name>`
(restart), skills approval, key issue/revoke via `reloadSetView` and the
key-revoke durability warning: error, durability,
`reloadError`, `restartNeeded` and ack-timeout responses MUST NOT call
`Secrets.Resolve`/OpenBao or a fresh `Store.Server`; successful and
stopped-no-error reload paths MUST perform no scrubbing resolution, while a
successful restart resolves `${VAR}` for process start and env `PUT`/`DELETE`
checks source presence through the full `unresolvedEnvRefs` (including OpenBao)
as above. Reload error/durability logs for
stopped and running sets MUST NOT contain raw `err`/`durabilityErr`: complete
inventory logs `ScrubSecrets` text (host data-dir path may stay), incomplete
inventory logs the hidden reason; responses MUST hide the path. An ack timeout keeps its `200`
`{"reloaded":false,"error":"применение перезагрузки не подтверждено: …"}` shape. If no budget remains before the signal, no `SIGHUP` is sent
and the honest committed outcome is returned (`200`, `reloaded:false`,
`restartNeeded:["process"]`, error naming the committed config and the
exhausted budget) — the `committed_not_applied` contract is preserved; a lock
timeout before commit stays `500`.
Cancellation before the `servers.json` write MUST return the cancellation and
write nothing; once the write commits, ANY error before the signal (nonce,
`reload.request`, SIGHUP) MUST return a committed outcome (`200`,
`reloaded:false`, `restartNeeded:["process"]`, error naming the committed
config), never a bare cancellation or `500`; `500` MUST be only for a failure
before commit. An unconfirmed acknowledgement MUST start its `error` with
`применение перезагрузки не подтверждено: …`. When the 3 s wait
times out, `error` MUST keep
its cause: an unreadable or unparsable `reload.status` is named and logged, and
an error from an answer without the expected nonce is appended as
`ответ без метки: …`. A failed `reload.status` write or an unreadable
`reload.request` on the process side MUST be logged and appended to the answer's
`error`. A `servers.json` or `reload.request` write committed on disk but
failed its directory fsync MUST NOT become a `500` or stop the reload: the
signal is sent, the ack wait continues, and the answer and set views carry
`durabilityError` (scrubbed); the start and registry commit follow the already
written file in memory. Starting a set MUST remove old `reload.request` and
`reload.status` files, reset the previous process's reload nonce under the same
lock as `Reload`/`Forget` so a late ack cannot set the new process's
generation, and log a Warn if a reload file cannot be removed (a missing file
stays quiet).

#### Scenario: A reload timeout keeps its cause

- **WHEN** the ack wait times out because `reload.status` cannot be read or a late answer carries an error without the nonce
- **THEN** the returned `error` starts with `применение перезагрузки не подтверждено: `, names the read failure or appends `ответ без метки: …`, and the cause is logged

#### Scenario: Failure after commit is a committed outcome

- **WHEN** `servers.json` was replaced but writing `reload.request`, building the nonce or sending `SIGHUP` fails
- **THEN** the answer is `200` with `reloaded:false`, `restartNeeded:["process"]` and an error `конфигурация набора записана, но перезагрузка не применена: …`, not `500`

#### Scenario: Stopped set still writes the file
- **WHEN** reload is requested for a stopped set that has an active key
- **THEN** the answer is `200` with `reloaded: false` and the config file is written

#### Scenario: A committed durability failure does not become 500
- **WHEN** `servers.json` or `reload.request` was replaced on disk but the directory fsync failed
- **THEN** the reload still signals and waits for the ack and answers `200` with `durabilityError` (scrubbed), not `500`

#### Scenario: Stopped set without a key writes nothing
- **WHEN** reload is requested for a stopped set with no active key
- **THEN** the answer carries `reloaded: false` with the missing-key reason and `servers.json` is not written

#### Scenario: Restart needed is reported
- **WHEN** a reload changes a field the process cannot apply live
- **THEN** the answer carries `reloaded: false` with the cause in `reason` and the field in `restartNeeded`

#### Scenario: Windows reload is restart-needed
- **WHEN** a running set is reloaded on Windows, where SIGHUP is unavailable
- **THEN** `servers.json` is written, the answer carries `reloaded: false` and `reason`, `restartNeeded` contains `process`, and the config applies on the next start

#### Scenario: Registry lookup is bounded by reload budget
- **WHEN** a registry write holds the registry lock past the reload operation deadline
- **THEN** both the initial and the fresh snapshot fail within `reloadBudget` as a scrubbed `500` instead of exceeding the budget

#### Scenario: Reload resolves secrets lazily only for scrubbing
- **WHEN** a reload succeeds, stops, or fails on a pure deadline (snapshot, set-lock, runtime reread or ack timeout)
- **THEN** no `Secrets.Resolve` or OpenBao call happens; when an error, refusal or durability text needs scrubbing, it uses the cached/local inventory from the snapshot and never a fresh registry or OpenBao read, keeping the set-lock timeout within `reloadBudget`
- **WHEN** the cached inventory is incomplete for a referenced `${VAR}` on an error/durability path
- **THEN** the raw text is replaced by the controlled reason `детали ошибки скрыты: секреты набора недоступны без OpenBao` in response and log; an ack timeout stays `200` `reloaded:false` with `применение перезагрузки не подтверждено: …`

#### Scenario: PUT, skills and key reload paths use snapshot inventory and safe logs
- **WHEN** `PUT /api/sets/<id>`, skill approval or key issue/revoke/durability hits error, durability, `reloadError`, `restartNeeded` or ack timeout with a cold OpenBao cache
- **THEN** no `Secrets.Resolve`/OpenBao call or fresh `Store.Server` happens, responses use scrubbed snapshot inventory or the hidden reason, and stopped/running reload logs never contain raw `err`/`durabilityErr` (scrubbed text for complete inventory, hidden reason for incomplete)

#### Scenario: Late registry reads do not outlive the reload budget
- **WHEN** a writer takes `Store.mu` after the first snapshot (or after the fresh snapshot) and holds it past the reload deadline
- **THEN** a running set's runtime reread fails within the budget and the handler answers a bounded scrubbed `500` before the writer releases, without another registry lookup for the error response; a stopped set writes its file from the snapshot servers without rereading them, and no config is changed or `SIGHUP` sent on the timeout path

### Requirement: Server list semantics

A set MAY have no servers. In an update, `servers: []` MUST clear the list, a
missing `servers` key MUST leave it untouched, and a name repeated in the list
MUST be `400`.

#### Scenario: Empty list is legal
- **WHEN** a set is created and started before its first server
- **THEN** the set runs and `list_servers` returns an empty list

#### Scenario: Duplicate name is refused
- **WHEN** an update lists the same server name twice
- **THEN** the answer is `400` naming the repeated server

#### Scenario: Omitted key leaves servers
- **WHEN** an update body has no `servers` key
- **THEN** the set's current server list is unchanged

## Sources

- `docs/en/panel.md:477-533`
- `docs/en/panel.md:577-620`
- `docs/en/panel.md:729-737`
- `internal/manager/api.go:622-688` (routes, `setPattern`)
- `internal/manager/api.go:736-760` (status mapping)
- `internal/manager/api.go:996-1010` (`apiState`)
- `internal/manager/api.go:1487-1600` (create/update bodies)
- `internal/manager/api.go:1712-1788` (reload)
- `internal/manager/api.go:1793-1815` (delete under the set lock)
- `internal/manager/api.go:1858-1895` (start/stop/restart)
- `internal/manager/api.go:2164-2205` (key revoke)
- `internal/registry/store.go:608-640` (key limit)
- `internal/registry/keys.go:11` (`MaxActiveKeys = 8`)
- `internal/registry/validate.go:421-436` (id/name rule)
- `internal/manager/api.go:1492-1494` (code: `id` and `token` dropped from the create body)
- `internal/registry/validate.go:519-525,661-690` (code: `open` and `token` in create/update)
- `docs/en/panel.md:500-533` (create, update, `open` and `token`)
