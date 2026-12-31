# panel-control-plane Specification

## Purpose

Defines the panel's remaining HTTP API for an authenticated operator and for
scripts: downstream server records with their probe and OAuth entry, the
environment variable store, registry import and export, the call history and
statistics views, live browse sessions, set and server logs, the tool and skill
catalogs with their approval and editing, the agent prompt, and the key label.
Set and key lifecycle (creation, start/stop/restart, issuance and revocation)
belongs to `panel-api`; access control belongs to `panel-auth`.

## Requirements

### Requirement: Server records

`GET /api/servers` MUST return the registry's servers, `[]` when empty. `POST`
MUST add one and answer `201`, `409` for an existing name.
`PUT /api/servers/<name>` MUST update and answer `200` with its fields and the
affected sets' reload result; `DELETE` MUST remove it, stop every running set
that used it and answer `{"ok":true,"stopped":[…]}`. An unknown name MUST answer
`404`. A body with `set` or `sets` MUST answer `400`; other unknown fields MUST
be ignored. Every answer that carries a server MUST mask `env`, `headers` and
`oauth.clientSecret` under the conditional rule stated in **Environment
variables** below, and the export routes MUST stay literal as the operator's
backup. On `PUT`, `***` MUST keep the stored value and a masked key with no
stored value MUST be dropped.

#### Scenario: A masked value keeps the stored secret
- **WHEN** a `PUT` body repeats an `env` or `headers` value as `***`
- **THEN** the stored value stays and the answer still carries `***`

#### Scenario: Duplicate server is refused
- **WHEN** `POST /api/servers` names a server that already exists
- **THEN** the answer is `409` and the record is unchanged

#### Scenario: Set membership is refused in a server body
- **WHEN** a server body carries `set` or `sets`
- **THEN** the answer is `400` and names the create-then-`PUT /api/sets` flow

#### Scenario: Deleting a server stops the sets that use it
- **WHEN** a running set uses the server being deleted
- **THEN** the set is stopped and its id appears in `stopped`, and a set left with no servers stays registered

#### Scenario: An update reports how the sets took it
- **WHEN** a server is updated
- **THEN** the answer carries `reloaded` (also as `restarted`) and `reloadErrors` for sets that did not apply it, while an `env`/`envAllow` change restarts them instead

### Requirement: Server probe

`POST /api/servers/<name>/probe` MUST run `initialize` and `tools/list` within
60 s and answer `200` with `{"ok":…,"tools":[…],"error":…,"ms":…}`. A failure
MUST appear in `error` and MUST NOT change the status code. The probe MUST
prepare the server as a set would — resolved `env` and header references,
sandbox defaults and the owning set's OAuth token. `tools/list` MUST follow
`nextCursor` for up to 20 pages and fail closed on a repeat, excess page or
`Method not found` after page 1.

#### Scenario: Probe reports the tool names
- **WHEN** a reachable server is probed
- **THEN** the answer carries `ok:true` and its tool names

#### Scenario: Probe failure is in the body
- **WHEN** the server cannot be started or lists nothing
- **THEN** the answer is still `200` with `ok:false` and the reason in `error`

#### Scenario: Unknown server is not probed
- **WHEN** the name is not in the registry
- **THEN** the answer is `404`

#### Scenario: Probe follows bounded pagination
- **WHEN** a probed server pages `tools/list` with `nextCursor`
- **THEN** up to 20 pages are followed; a cursor longer than 4096 bytes is refused at once without sending it, a repeated cursor is echoed shortened to 64 runes plus `…` after secret scrubbing, and a repeat or excess page answers `200` with `ok: false`, `tools: []` and a scrubbed `error` truncated to 800 chars; `Method not found` after page 1 fails closed

### Requirement: Server OAuth entry

`POST /api/sets/<id>/servers/<name>/authorize` MUST start the OAuth entry for a
remote server of that set and answer `202` with `{"state":"pending"}`. An
unknown set or server MUST answer `404`; a server outside the set or without
`url` MUST answer `400`.
`GET /api/sets/<id>/servers/<name>/authorize/status` MUST answer `200` with
`{"state":"idle|pending|ok|error","url":…,"message":…}` and MUST NOT change the
flow. An unfinished entry MUST end as an error after 10 minutes.

#### Scenario: A remote server gets a link
- **WHEN** a remote server of the set is authorized
- **THEN** the answer is `202` and the status later carries the link or the outcome

#### Scenario: A pending entry is not started twice
- **WHEN** the same server is authorized again while the entry is pending
- **THEN** the answer is `202` with `state:"pending"` and no second entry is started

#### Scenario: A local server cannot be authorized
- **WHEN** the server has no `url`
- **THEN** the answer is `400` naming OAuth as remote-only

#### Scenario: Status only reads
- **WHEN** the panel polls the status of an idle flow
- **THEN** the answer is `{"state":"idle"}` and no entry is started

### Requirement: Registry import and export

`POST /api/import` MUST take `{"mcpServers":{…}}` and answer `200` with
`{"added","skipped":[{"name","reason"}]}`; an existing name MUST be skipped,
not overwritten, and a bad entry skipped while the rest are imported. A missing
`mcpServers`, `{file:…}` or reserved `${VAR}` MUST answer `400`.
`GET /api/export/registry` MUST answer the versioned registry with its servers
and sets; `GET /api/export?set=<id>` MUST export one set and answer `400`
without `set` and `404` for an unknown id.

#### Scenario: Import skips existing names
- **WHEN** an imported name is already registered
- **THEN** it appears in `skipped` with a reason and the existing record is untouched

#### Scenario: File reference is refused
- **WHEN** an imported server uses a `{file:…}` reference
- **THEN** the answer is `400` and nothing is imported

#### Scenario: Set export needs an id
- **WHEN** `GET /api/export` arrives without `set`
- **THEN** the answer is `400`

### Requirement: Environment variables

`GET /api/env` MUST answer `{"vars":[{"name","set","used","source"}]}` and never
return a value; an unresolved remote store adds `remoteError`. `GET /api/state`
and `GET /api/servers` MUST keep `env` and `headers` keys and map shape and MUST
replace a value with `***` when its key name is sensitive (`authorization`,
`token`, `key`, `secret`, `password` and compound or plural forms) or when the
value carries an explicit secret shape: a known token prefix (`sk-`, `ghp_`,
`ghs_`, `glpat-`, `arc_`, `xoxb-`, `AKIA`, `eyJ`), credentials in an address
(`scheme://user:pass@host` or a DSN `user:pass@host`) or a long high-entropy
token. A URL without credentials, an
absolute path, `host:port`, a hostname, an IP address, a number or a plain word
MUST stay literal. `oauth.clientSecret` MUST be
masked whenever set. A `***` on server update MUST keep the stored value; on
create there is no stored value, so the mask MUST be discarded — an
`env`/`headers` entry carrying it is dropped and `oauth.clientSecret` is not
set — and a stored value MUST NOT be overwritten by the mask; the export routes
MUST stay literal as the operator's backup.
`PUT /api/env/<NAME>` MUST take `{"value","store"}` and answer `400` for an
empty value; `DELETE` MUST remove it. `400` MUST be reserved for request
validation (empty value, bad name, unknown store, OpenBao not configured);
disk and OpenBao failures MUST answer `500` and log the cause. Both writes MUST
answer `restarted` and `skipped`, plus `reloadErrors` for a set that did not
restart, waiting up to 60 seconds for sets that use it. A set that would lack a
variable MUST keep its old environment and be named in `skipped`. A delete that
removed one store but could not update the other MUST answer `500` with
`partial: true`, `removed`, `source` and `error`. A write whose atomic rename
passed but whose directory fsync failed (`durability`) MUST answer `500` with
`partial: true` and `durabilityError`, keep the new value live in memory and on
disk, and restart the affected sets. Error text in the answer MUST have the
data-directory prefix stripped and the sets' secrets masked; relative paths and
file names stay; the panel log MUST keep the full context (paths and cause) with
known secrets masked. On the env paths (`PUT`/`DELETE /api/env/<NAME>` and
OpenBao-only `DELETE` pre-read error detail), explicitly known env values
shorter than 8 bytes (after trim and `Bearer ` normalization) MUST NOT be
returned in any form, including in-token and escaped forms: the error detail in
the response, panel log, stored `remoteError` and `GET /api/env` `remoteError`
MUST be replaced by a generic redacted message while structured fields (`name`,
`set`, `removed`, `source`, `partial`, `durabilityError`, `error`) stay and log
fields `msg`, `name`, `source`, `status` and `err` remain; env values of 8 bytes
or more and the broad secret inventory keep whole-text `***` masking. Other
channels — agent prompt schemas, notes and descriptions, browse, tool results and
structured content, skill resources, search/key errors and the OAuth flow — keep
their existing `***` and inventory masking and MUST NOT replace the whole text or
schema merely because a short explicit value is being scrubbed. The same
data-directory stripping and broad-inventory `***` masking MUST apply to
`remoteError` in `GET /api/env` and to the history `errors` reasons of
`GET /api/stats` and `GET /api/calls`.

#### Scenario: Values never leave the panel
- **WHEN** an operator lists the environment
- **THEN** each row carries the name, set flag, used flag and source, and no value or hash

#### Scenario: Innocuous server value stays literal
- **WHEN** a server's `env` carries a URL without credentials, an absolute path, `host:port`, a hostname, an IP address, a number or a plain word under an innocuous name
- **THEN** `GET /api/state` answers it literally while sensitive names and explicit token shapes are `***`

#### Scenario: A write restarts the users of the variable
- **WHEN** a variable used by a running set is written
- **THEN** the answer waits for the restart and lists the set in `restarted`

#### Scenario: A set that would lose a variable is skipped
- **WHEN** the change would leave a running set without a variable it needs
- **THEN** that set keeps its old environment and appears in `skipped` with `missing`

#### Scenario: A disk failure is a server error, not a bad request
- **WHEN** writing `env.json` or calling OpenBao fails with a storage or network error
- **THEN** the answer is `500` with the cause scrubbed of the data directory and secrets, and the panel log keeps the full context (paths and cause) with known secrets masked

#### Scenario: A delete removes one store only
- **WHEN** `DELETE` removes the OpenBao copy but the `env.json` write fails
- **THEN** the answer is `500` with `partial: true`, `removed`, `source` and `error`

#### Scenario: A committed write without durability is partial
- **WHEN** the atomic rename replaced the file but the directory fsync failed
- **THEN** the answer is `500` with `partial: true` and `durabilityError`, the new value stays live, and the affected sets restart

### Requirement: Call history and statistics

`GET /api/calls` MUST merge the running sets' tail with the stopped sets' disk
history into `{"calls","counters","unreachable"}`, adding `schema` for one
running set and `throttled` counters when rate limits refused calls. A running
set that does not answer MUST appear in `unreachable` with its error text only
in the log (never in the answer); a stopped set's existing journal read or
parse error MUST appear in `unreachable` and `errors` (`<set>: <reason>`),
while a missing history directory answers empty; a stopped set with a partly
readable journal MUST still return its readable rows and counters together with
`unreachable` and `errors`. Rows MUST be newest
first and bounded strictly by the `before`/`after` window, with `*_seq` breaking
a tie. `GET /api/stats` MUST answer the disk history with `period`, `from`,
`to`, `approximate`, `totals`, `series`, `tools`, `servers`, `clients` and, for
all sets, `bySet`; it MUST carry `errors` for history files that exist but
cannot be read or parsed (and directory stat failures) while returning the
readable data, and `unreachable` for sets without a history directory. `set=*`, `set=all` or an empty `set` MUST aggregate all sets and include
`bySet`; `set=id:<id>` MUST select one set (including `set=id:all` for a legacy
set with id `all`); a bare id other than `all`/`*` MUST still select that set for
compatibility. Rotation rebuilds a corrupt day file from raw when raw
exists; `30d` and `archive` fall back to raw with a warning, and archive reads
uncovered raw days once with month over day over raw deduplication. Those
`errors` reasons MUST have the absolute data-directory prefix stripped and the
sets' secrets masked (relative paths/file names stay; the panel log keeps the
full context (paths and cause) with known secrets masked).

#### Scenario: The page size has a floor and a ceiling
- **WHEN** `limit` is omitted or exceeds 500
- **THEN** the answer carries at most 50 rows by default and never more than 500

#### Scenario: A cursor never repeats or skips a tied row
- **WHEN** two calls share one `time` and a page ends at that time
- **THEN** `before` with `before_seq` returns the rows strictly older than that pair only

#### Scenario: Seq needs its set
- **WHEN** `before_seq` or `after_seq` arrives without `set`
- **THEN** the answer is `400` because `seq` is unique inside one set

#### Scenario: Period and bucket are checked
- **WHEN** `period=1h` or `bucket=week` arrives
- **THEN** the answer is `400` and names the accepted values

#### Scenario: All sets carry the by-set split
- **WHEN** statistics are requested for all sets
- **THEN** the answer includes `bySet` rows for the sets that had calls

#### Scenario: set=all stays a backward-compatible aggregate
- **WHEN** a legacy set with id `all` exists and `/api/stats?set=all` is requested
- **THEN** the answer aggregates all sets with `bySet`, while `/api/stats?set=id:all` returns only that set

#### Scenario: Unknown set is not found
- **WHEN** `calls` or `stats` names a set that is not registered
- **THEN** the answer is `404`

#### Scenario: A broken stopped journal is not zero calls
- **WHEN** a stopped set's existing raw journal cannot be read
- **THEN** `/api/calls` lists the set in `unreachable` and `errors`, while a missing directory answers empty

#### Scenario: A running set's failure reason stays local
- **WHEN** a running set's `/stats` request fails
- **THEN** only its id appears in `unreachable` and the cause is logged, never sent to the client

#### Scenario: Unreadable history files are reported with partial data
- **WHEN** a history file exists but cannot be parsed
- **THEN** `/api/stats` carries `errors` naming it and still returns the other files' counts

### Requirement: Browse sessions

`POST /api/browse` MUST open a session to a server or an `entry`. At most 8
sessions are kept; a new one evicts the least recently used idle one (in-flight
are never evicted), and an idle session expires after 15 minutes; the 30-second
background health tick sweeps expired idle sessions, not only the next open. The
`tools`, `resources` and `prompts` listings follow `nextCursor` up to 20 pages:
a cursor longer than 4096 bytes fails at once without sending it, a repeated
cursor is echoed shortened to 64 runes plus `…` after secret scrubbing, and a
repeat or excess page is a `502` listing failure (a truncated catalog is never
returned as complete); `Method not found` after page 1 fails closed. When all 8
sessions are in flight and none can be evicted the answer MUST be `409` and the
new session closed. A connect or
catalog failure MUST answer `502`; an unsupported list method is empty. `GET`
reads, `DELETE` closes, `404` when gone. `POST …/tool|resource|prompt` calls one
item within 60 seconds; a tool runs under `permissions` and the descriptor
quarantine, `403` when denied.

#### Scenario: A failed connect is a gateway error
- **WHEN** the server cannot be started or its catalog listing fails
- **THEN** the answer is `502` with the reason

#### Scenario: All eight sessions are busy
- **WHEN** eight browse sessions are in flight and a ninth is opened
- **THEN** the answer is `409` and the new session is closed

#### Scenario: An unsupported list method is empty
- **WHEN** the server answers `Method not found` to `resources/list`
- **THEN** the browse view has an empty resources catalog

#### Scenario: A ninth session evicts the least recently used
- **WHEN** a ninth browse session is opened while eight are live
- **THEN** the oldest idle session is closed and the new one is returned

#### Scenario: A call has a budget
- **WHEN** a browse call runs longer than 60 seconds
- **THEN** it fails with `502` and the call is not left running

#### Scenario: A quarantined tool call is refused
- **WHEN** the requested tool's descriptor has changed and awaits approval
- **THEN** the answer is `403` and the tool is not called

### Requirement: Set and server logs

`GET /api/sets/<id>/logs?lines=N` MUST answer the last 200 lines by default;
`GET /api/sets/<id>/servers/<name>/logs` MUST answer that server's lines oldest
first, with a `— запуск <date time> —` marker opening each run. Both MUST mask
the set's secrets as `***` — `env`, `headers`, resolved `${VAR}` values, and
every non-empty OAuth `clientSecret` and stored access/refresh token of the
servers, including recent token generations — and strip the data directory
prefix. An unreadable set log or server tail MUST add `error` (joined when both
fail); an absent `error` on an empty tail MUST mean the server wrote nothing and
the set log was readable. An unknown set or a name outside the set
MUST answer `404`.

#### Scenario: Secrets are masked
- **WHEN** a log line contains a key, secret value, OAuth client secret or stored OAuth token of the set's servers
- **THEN** the answer carries `***` in its place

#### Scenario: A foreign server name is not found
- **WHEN** the server is not part of the set
- **THEN** the answer is `404`

#### Scenario: An unreadable log says why
- **WHEN** the log tail cannot be read
- **THEN** the answer carries `error` next to the logs

### Requirement: Tool and skill catalogs, and the agent prompt

`GET /api/sets/<id>/tools` MUST list one descriptor per server × tool pair with
`hash`, `approvedHash` and `state`, following the live catalog once the set has
listed it; `POST …/tools/approve` MUST approve one or all.
`GET …/skills` MUST answer the inventory and quarantine rows;
`POST|GET|PUT|DELETE …/skills[/<name>]` MUST create, read, replace and remove a
data-directory skill and reload a running set; `POST …/skills/approve` MUST
approve one or all: it writes `skills.lock.json` first, then reloads a running
set synchronously within the 10 s `approveReloadBudget` (3 s `reloadBudget` + 7 s
for the set lock and configuration writes; a cancelled wait starts no new
reload, a reload already holding the set lock and past its context check may
finish; a ready result is drained and never dropped; budget errors avoid a raw
`context deadline exceeded`). Success and a stopped set answer `200` with
`{"approved":[…]}`, omitting `reloadError`; a refusal/failure/timeout answers
`200` with the recorded `approved` list and a scrubbed `reloadError` with a
reload hint; a repeated single approval is `409` and `{"all":true}` with nothing
changed answers `200` with an empty `approved`. A skill editor save MUST check the generated `SKILL.md` size against the
16 MiB total limit before decoding resources; resource paths crossing an
existing file or directory MUST be refused before any write with `409`
(self-conflicting new paths `400`) and the old files stay intact. A skill
mutation that loses the race with set deletion MUST
answer `404` and MUST NOT recreate the set directory; a missing set directory
and a missing skills directory MUST be distinct `404` messages
(`каталог набора <id> не найден` / `каталог скиллов <dir> не найден`).
`POST …/prompt` MUST turn a non-empty `task` into a prompt
from the live catalog, or the non-stale entries of `tools.lock.json` for a
stopped set; an entry marked `stale` MUST be skipped, as `GET …/tools` hides
it. An `isError`
answer from `list_commands`/`describe_commands` MUST put its reason into
`notes` instead of being decoded as data, and a `list_servers` health answer
with `isError: true` MUST become the error text; a probe cancelled by the client
(`context canceled`) MUST NOT be cached as a failure.

#### Scenario: A changed descriptor needs approval
- **WHEN** a tool's current hash differs from its approved hash
- **THEN** the tool list shows `state:"changed"` and approving it clears the difference

#### Scenario: Nothing to approve is a conflict
- **WHEN** a named tool or skill is unchanged or unknown
- **THEN** the answer is `409`

#### Scenario: A duplicate skill is refused
- **WHEN** a data-directory skill is created under an existing name
- **THEN** the answer is `409` and the existing skill is untouched

#### Scenario: A bad skill body is a bad request
- **WHEN** a skill body carries an unknown field or a name that fails the rules
- **THEN** the answer is `400`

#### Scenario: Skill editing follows the lifecycle statuses
- **WHEN** a data-directory skill is created, read, replaced and removed
- **THEN** the answers are `201`, `200`, `200` and `200 {"deleted":true}`, and an absent skill is `404`

#### Scenario: A read-only skills directory refuses the delete whole
- **WHEN** the skills directory cannot be written
- **THEN** the delete answers `409` and the skill directory, `SKILL.md` included, is untouched; a successful delete removes the whole directory

#### Scenario: A skill mutation racing a set delete
- **WHEN** the set is deleted between the request check and the mutation
- **THEN** the answer is `404` and the set directory is not recreated

#### Scenario: Missing set and missing skills directories differ
- **WHEN** a skill is read for a set whose directory or `skills` directory is absent
- **THEN** the answer is `404` naming `каталог набора <id> не найден` or `каталог скиллов <dir> не найден` respectively

#### Scenario: A broken skill keeps its reason
- **WHEN** a skill fails to load
- **THEN** its row carries the reason in `error`, while `errors` carries only directory refusals

#### Scenario: A stopped set still gives a prompt
- **WHEN** the prompt is requested for a stopped set
- **THEN** the body carries `prompt` and `notes`, the tool names come from the non-stale entries of `tools.lock.json`, and `notes` says schemas are unavailable

#### Scenario: A stale tool does not reach the stopped-set prompt
- **WHEN** `tools.lock.json` marks a tool `stale` for a stopped set
- **THEN** the prompt lists the live entries only and `notes` still says schemas are unavailable

### Requirement: Key label

`PATCH /api/sets/<id>/keys/<keyID>` MUST set the key's client label from
`{"label":…}` (accepting `{"note":…}` as its older name), clean it as any client
label, and let an empty string clear it. It MUST answer `200` with
`{"key":…,"set":…}`, and `404` for an unknown set or key. A running set MUST
take the label by reloading, not restarting; a reload the set did not accept
MUST be reported in `reloadError` (also as `restartError`) without changing the
saved label.

#### Scenario: A label reaches the statistics
- **WHEN** a running set's key is labelled
- **THEN** the answer carries the signed key and the set is reloaded

#### Scenario: An unknown key is not labelled
- **WHEN** the key id does not belong to the set
- **THEN** the answer is `404`

## Sources

- `internal/manager/api.go:1008-1089` (import and export)
- `internal/manager/api.go:1091-1168` (environment)
- `internal/manager/api.go:1170-1178` (probe route)
- `internal/manager/api.go:1180-1287` (browse routes)
- `internal/manager/api.go:1358-1485` (server records)
- `internal/manager/api.go:1893-1936` (logs)
- `internal/manager/api.go:2104-2152` (key label)
- `internal/manager/api.go:2249-2299` (environment restart)
- `internal/manager/calls.go:21-22,77-250` (call history)
- `internal/manager/stats.go:21-87` (statistics)
- `internal/manager/browse.go:25-32,152-215` (browse limits)
- `internal/manager/tools.go:25-112` (tool catalog and approval)
- `internal/manager/skills.go:202-365,833-1000` (skills inventory, editing, approval)
- `internal/manager/prompt.go:71-135,219-245` (agent prompt)
- `internal/manager/oauth.go:39-115` (OAuth entry and status)
- `internal/manager/probe.go:21-75` (probe)
- `internal/registry/importexport.go:12-100` (import and export shapes)
- `docs/en/panel.md:500-537` (routes and limits)
