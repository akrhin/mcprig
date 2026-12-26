# secrets Specification

## Purpose

Defines how a set's text references secrets and how the manager resolves them:
the `${VAR}` and `{file:…}` forms, the fields that are expanded, the reserved
names no configuration may reach, the OpenBao → `env.json` → process
environment chain with its cache, the on-disk store and its panel API, the
refusal to start on a missing variable, the restart a secret write causes, and
the same rules in probe and browse. The `servers.json` form itself, including
the `env` field, is defined in the `config-format` spec.

## Requirements

### Requirement: Two reference forms

A string SHALL recognise exactly two reference forms: `${VAR}`, whose name MUST
match `[A-Za-z_][A-Za-z0-9_]*`, and `{file:<path>}`. Both MUST be matched
anywhere in the string, not only at its start. No other spelling is a
reference: `${NAME:-default}` and `{env:NAME}` MUST NOT be resolved, and the
text MUST reach the set or the downstream server as written.

#### Scenario: A reference inside surrounding text
- **WHEN** an `env` value is `prefix-${TOKEN}-suffix`
- **THEN** `${TOKEN}` is replaced in place and the surrounding text stays

#### Scenario: A shell default is not a form
- **WHEN** a value carries `${TOKEN:-fallback}`
- **THEN** no lookup happens and the literal reaches the consumer unchanged

#### Scenario: `{env:…}` is literal
- **WHEN** a value carries `{env:TOKEN}`
- **THEN** nothing is resolved and the text is used as written

### Requirement: File reference rules

A `{file:<path>}` reference SHALL become the file's contents. The path
MUST be absolute after surrounding spaces are trimmed; a relative path MUST be
a config error. One trailing line ending MUST be stripped — a final `\n`, then
a final `\r`; no other byte is removed. A read failure MUST become the server's
config error as `{file:<path>}: <error>`. File references MUST be resolved
before `${VAR}`, over the result, so a variable inside a file's contents is
expanded
too; the first error wins.

#### Scenario: Relative path is refused
- **WHEN** an `env` value is `{file:run/secrets/db}`
- **THEN** that server is unhealthy with `{file:run/secrets/db}: нужен абсолютный путь`

#### Scenario: One trailing newline is stripped
- **WHEN** the file holds a value followed by two newlines
- **THEN** the resolved value keeps exactly one of them, because only one trailing newline is removed

#### Scenario: A missing file is a config error
- **WHEN** the referenced file cannot be read
- **THEN** the server is unhealthy with `{file:<path>}: <the read error>`

### Requirement: Expansion scope

At load only the values of `env` and `headers` MUST be expanded. `skillsDir`
MUST expand `${VAR}` and MUST reject any `{file:…}`, even an absolute one.
`command`, `url` and `cwd` MUST NOT be expanded: a reference there reaches the
downstream server as written. `transport.authToken` MUST be expanded by the set
at load; `transport.authTokens` MUST NOT be expanded. An `env` or `headers`
key is not expanded, only its value.

#### Scenario: A command keeps its reference
- **WHEN** a server's `command` is `["sh", "-c", "echo ${TOKEN}"]`
- **THEN** the set passes the literal text and no lookup happens

#### Scenario: skillsDir rejects a file reference
- **WHEN** `skillsDir` carries `{file:/run/secret}`
- **THEN** the server is unhealthy with `skillsDir: {file:…} недопустим: это путь, а не секрет`

#### Scenario: authToken is expanded
- **WHEN** `transport.authToken` is `${SET_TOKEN}` and the set process carries it
- **THEN** the listener uses the resolved value as the bearer token

### Requirement: Reserved prefixes refused in references

A `${VAR}` naming a variable under `MCPRIG_`, `BAO_` or `OPENBAO_` MUST NOT be
expanded: in an `env` or `headers` value or `skillsDir` it MUST make the server
unhealthy; in `transport.authToken` or `transport.authTokens` it MUST fail the
whole load. A literal reserved name in `env` or `envAllow` is the
`config-format` rule. The panel MUST reject a reserved `${VAR}` or a
`{file:…}` in `env`, `headers` or `skillsDir` before writing; imports MUST be
rejected too.

#### Scenario: Reserved reference in env
- **WHEN** an `env` value is `${MCPRIG_PASSWORD}`
- **THEN** the server is unhealthy with `env.<key>: переменная ${MCPRIG_PASSWORD} — резервный префикс, передача вниз запрещена`

#### Scenario: Reserved reference in authToken fails the load
- **WHEN** `transport.authToken` is `${BAO_TOKEN}`
- **THEN** the whole set load fails naming `transport.authToken`

#### Scenario: The panel refuses before writing
- **WHEN** a create request carries a reserved `${VAR}` or a `{file:…}` in `env`, `headers` or `skillsDir`
- **THEN** the answer is `400` and nothing is saved

### Requirement: Resolution chain

A `${VAR}` lookup MUST try OpenBao when configured, then
`<dataDir>/env.json`, then the manager process environment; the first source
holding the name wins, and an empty value held by the file or the environment
is a value. An OpenBao `404` or an absent `value` field MUST fall through
silently; a stored empty string value MUST be returned as a value and MUST NOT
fall through. Any other OpenBao error MUST still fall through, keeping the
error as the remote error. A `404` or absence for one name MUST NOT clear a
real OpenBao error recorded for another, and only a successful answer with a
value (and no real error) clears the remote error. The error MUST be exposed as
`remoteError` in
`GET /api/env` and
appended to the start refusal; `remoteError` MUST have the absolute
data-directory prefix stripped and the sets' secrets masked (relative paths and
file names stay; the log keeps the full context (paths and cause) with known
secrets masked). For an env `PUT`/`DELETE` or an OpenBao pre-read error carrying
an explicitly known value shorter than 8 bytes, the stored error detail MUST be
the env-scoped generic `shortValueRedacted` message (`*** детали ошибки скрыты
(короткий секрет)`) and MUST NOT expose the original detail in escaped or
in-token form; values of 8 bytes or more keep `***` masking. The generic
replacement is not used by prompt, browse, tools, skills, search or OAuth
paths.

#### Scenario: The first source with the name wins
- **WHEN** OpenBao holds `TOKEN=A` and `env.json` holds `TOKEN=B`
- **THEN** the answer is `A` with source `openbao`; when OpenBao answers 404 the answer is `B` with source `file`

#### Scenario: An empty value is a value
- **WHEN** `env.json` stores `TOKEN` as an empty string
- **THEN** the answer is empty with source `file` and the environment is not consulted

#### Scenario: An empty OpenBao value stops the chain
- **WHEN** OpenBao stores `TOKEN` as an empty string and `env.json` holds `TOKEN=B`
- **THEN** the answer is empty with source `openbao` and the file is not consulted

#### Scenario: An OpenBao failure falls through
- **WHEN** OpenBao fails with a non-404 error and `env.json` holds the name
- **THEN** the file value wins and the error is kept as `remoteError`

#### Scenario: A 404 of one name keeps another name's error
- **WHEN** resolving `A` and `B` hits an OpenBao 500 for `A` and a 404 for `B`
- **THEN** `remoteError` still carries the failure for `A` instead of being cleared

#### Scenario: A short known env value redacts remoteError generically
- **WHEN** an OpenBao pre-read error, env `PUT` or env `DELETE` records a `remoteError` for an explicitly known value shorter than 8 bytes
- **THEN** `remoteError` in `GET /api/env` carries the env-scoped generic `shortValueRedacted` message and no original detail, escaped or in-token form of the value

### Requirement: Lookup cache

A successful lookup, including an empty one, MUST be cached for 30 s; an
OpenBao error MUST NOT be cached. A reserved name MUST be answered empty
without a lookup or cache entry. Setting or deleting a name MUST drop its cache
entry. Names MUST be resolved in parallel with at most 8 lookups in flight, and
the results MUST keep the requested order.

#### Scenario: An OpenBao error is not cached
- **WHEN** OpenBao answers 500 and no source holds the name
- **THEN** the answer is empty with the error recorded as `remoteError`, and the next lookup asks OpenBao again

#### Scenario: A write drops the cached answer
- **WHEN** a name is written or deleted through the panel API
- **THEN** its cache entry is dropped and the next lookup asks the sources again

### Requirement: OpenBao client behaviour

The client MUST exist only when both an address (`BAO_ADDR` else
`OPENBAO_ADDR`) and a token (`BAO_TOKEN` else `OPENBAO_TOKEN`) are set;
`BAO_MOUNT` defaults to `secret` and `BAO_PREFIX` to `mcp`. Requests MUST time
out after 5 s, and a redirect to another host MUST be refused. A 404 and an
absent `value` field MUST mean "not found"; an empty string `value` MUST be
returned as the stored value. Any status `>= 300` MUST become
`OpenBao: <status>: <body>`, the body cut to 300 bytes.

#### Scenario: No address or token means no OpenBao
- **WHEN** neither an address nor a token is set
- **THEN** the client is absent, the chain starts at `env.json` and no remote error appears

#### Scenario: Redirect to another host is refused
- **WHEN** OpenBao answers with a redirect to another host
- **THEN** the lookup fails with `OpenBao: редирект на другой хост запрещён — проверьте BAO_ADDR`

#### Scenario: An entry without a value is not found
- **WHEN** the KV entry has no `value` field
- **THEN** the lookup counts as not found and the chain continues to the file and the environment

### Requirement: On-disk secret store

`<dataDir>/env.json` MUST be a flat JSON object of strings, mode 0600 and
atomic; a non-string value MUST be skipped at load with a Warn log naming the
key. `PUT /api/env/<NAME>` MUST
check the `${VAR}` name grammar, answer `400` only for request validation (bad
name, empty value, unknown store, OpenBao not configured), and write to
OpenBao or the file (OpenBao by default when configured; `store: local` is the
file); disk or OpenBao failures MUST answer `500` and be logged. A file write
MUST persist the new object atomically before it replaces
the in-memory copy; a failed write before the rename MUST return the error and
leave the previous in-memory state untouched, so a later start never loads a
value the disk does not hold. A failure after the rename (the directory fsync,
durability) MUST be marked as committed: the new value stays live in memory and
on disk, while the answer is `500` with `partial: true` and
`durabilityError`. `DELETE /api/env/<NAME>` MUST remove from the named store, or
both without one, and report `removed` and the source; a delete that removed one
store but could not update the other MUST answer `500` with `partial: true`,
`removed`, `source` and `error`.

#### Scenario: An empty secret is refused
- **WHEN** `PUT /api/env/TOKEN` carries an empty `value`
- **THEN** the answer is `400` and nothing is written

#### Scenario: Default delete removes both copies
- **WHEN** the name exists in OpenBao and in `env.json` and the delete names no store
- **THEN** both copies are removed, `removed` is true and the source is `openbao`

#### Scenario: A failed file write changes nothing
- **WHEN** the atomic write of `env.json` fails before the rename
- **THEN** the answer is `500` with the scrubbed error and the in-memory values are unchanged

#### Scenario: A committed write reports a durability failure
- **WHEN** the rename succeeded but the directory fsync failed
- **THEN** the answer is `500` with `partial: true` and `durabilityError`, and the new value stays live in memory and on disk

#### Scenario: A partial delete names what remains
- **WHEN** delete removed the OpenBao copy but updating `env.json` failed
- **THEN** the answer is `500` with `partial: true`, `removed`, `source` and `error`

#### Scenario: A short env value gets the generic error
- **WHEN** `PUT` or `DELETE /api/env/<NAME>` fails with an explicitly known value shorter than 8 bytes
- **THEN** the answer and log carry the env-scoped generic `shortValueRedacted` message (in `error` and, when present, `durabilityError`) with no original detail or escaped/in-token form of the value, while `name`, `set`/`removed`, `source`, `partial` and other structured fields stay

### Requirement: Env listing

`GET /api/env` MUST list every referenced name and every stored name with
`set`, `used` and `source`, and MUST never include a value.

#### Scenario: The list never carries a value
- **WHEN** a client calls `GET /api/env`
- **THEN** each entry has a name, `set`, `used` and `source`, and no value field appears

### Requirement: Start refusal on a missing variable

Before starting or restarting a set, every `${VAR}` in the server reference
inventory (the `env` and `headers` keys and values, `url`, `cwd`, `command` and
`skillsDir`) MUST have a source, or the start MUST answer HTTP `409` with
`переменная <names>: источник не найден (OpenBao, env.json, окружение)`, then
` — <remote error>` when recorded, then `; набор <id> не запущен`. A name
present with an empty value MUST count as present, and the set MUST stay
stopped.

#### Scenario: A missing variable refuses the start
- **WHEN** a set references `TOKEN` and no source holds it
- **THEN** the start answers `409` with the message naming `TOKEN` and ending in `; набор <id> не запущен`

#### Scenario: An empty value does not refuse the start
- **WHEN** the referenced name exists with an empty value in `env.json`
- **THEN** the set starts, because the source is known

#### Scenario: The remote error joins the message
- **WHEN** OpenBao is configured and unreachable and no source holds the name
- **THEN** the `409` message carries the OpenBao error after ` — `

### Requirement: Secret writes restart affected sets

A successful `PUT` or `DELETE` on `/api/env/<NAME>` MUST restart every running
set whose servers reference the name. Before restarting, the manager MUST
re-check the set: a set that would no longer have a source for one of its
references MUST be skipped, left running on its old environment, and named in
the answer with `reason` `нет переменной <names>` and `missing`. The
answer MUST carry `restarted` and `skipped`, plus `reloadErrors` when a
restart fails. The whole wait MUST fit a 60 s budget.

#### Scenario: A secret edit restarts the referencing set
- **WHEN** `TOKEN` is written and a running set references it
- **THEN** the set restarts and its id is listed in `restarted`

#### Scenario: A set that would lose the variable is skipped
- **WHEN** the delete removes the only source of a referenced name
- **THEN** the set stays running on its old environment and is listed in `skipped` with `reason` `нет переменной TOKEN`

#### Scenario: A failed restart is reported
- **WHEN** the restart of an affected set fails
- **THEN** its id appears in `reloadErrors` and not in `restarted`

### Requirement: Probe and browse parity

Probe and browse MUST prepare a server as the set does: expand `env` and
`headers` values and `skillsDir` through the manager's secret chain, refuse
reserved references, and report the same config error instead of connecting.
Their child environment MUST carry the host whitelist, `envAllow` and `env`
literals, plus refs from `env`, `headers` and `skillsDir` only, never from
`url`, `command` or `cwd`. Errors, results and logs MUST mask the server's
secret inventory as `***` using `ScrubSecrets`: the wide `Server.Secrets()`
(secret-named `env`/headers values and cookie pairs/values from
`minNamedSecretLen = 4`, `Authorization` forms, URL/JDBC/DSN/`key=value`
credentials, secret-named query parameters, random-token forms, and
userinfo/query secrets from `OAuth.RedirectURL` when `s.OAuth` is non-nil),
plus the OAuth `clientSecret` and stored access and refresh tokens of the
server (every non-empty OAuth value, including short values and previous
generations held by the dynamic panel inventory). An invalid `oauth.redirectUrl`
rejected by `OAuth.validate` MUST be scrubbed with
`ScrubSecrets(o.RedirectURL, appendURLSecrets(nil, o.RedirectURL))` before
interpolation into the validation message written to `ConfigError`, so its
userinfo password and credential query values never appear in `ConfigError`
even though the rejected OAuth block is nil (and thus absent from
`Server.Secrets()`); the host and path stay readable. Manager-resolved `${VAR}`/ref values enter through
`SetRefSecrets` and keep the 8-byte floor (after stripping a leading `Bearer `).
`ScrubSecrets` replaces values of 8 bytes or more anywhere in the text and
values of 4–7 bytes (and shorter values passed explicitly, such as OAuth) only
as whole tokens with non-ASCII-alphanumeric boundaries, longest first; it uses
no generic whole-text replacement. `ExplicitSecrets` is a subset of `Secrets`
used as a refusal predicate (for example by skills) and repeats the
secret-field, `Authorization` and cookie parsing from 4 characters. Env
`PUT`/`DELETE` and OpenBao pre-read errors are the only paths that use the
env-scoped generic `shortValueRedacted` message for explicitly known values
shorter than 8 bytes (see the resolution chain and on-disk store
requirements). A set-wide `oauth` block MUST NOT be applied.

#### Scenario: The same refusal as the set
- **WHEN** a server's `env` value references a variable that no source holds
- **THEN** probe returns that config error and does not connect

#### Scenario: A command reference does not reach the child
- **WHEN** a server references `TOKEN` only in `command`
- **THEN** the probe child environment does not receive `TOKEN` from the secret chain

#### Scenario: Secrets are masked in the answer
- **WHEN** a connection error quotes a resolved secret of at least 8 characters
- **THEN** the probe answer shows `***` instead of the value

#### Scenario: Short secret values mask as whole tokens
- **WHEN** a probe or browse answer quotes a 4–7-byte secret-named value as a token, or inside a longer alphanumeric word
- **THEN** the whole token is replaced with `***` and the value inside the longer word is left alone; no generic whole-text replacement happens

#### Scenario: OAuth values are masked in probe, browse and logs
- **WHEN** a probe, browse, prompt or log answer quotes a server OAuth `clientSecret` or a stored access/refresh token (including a short or previous-generation value)
- **THEN** the answer shows `***` instead of the value

#### Scenario: Short OAuth value is masked in place
- **WHEN** a probe, browse, prompt or log answer quotes a non-empty OAuth `clientSecret` or stored access/refresh token shorter than 8 bytes
- **THEN** the value is masked with `***` as a token (not by replacing the whole text), and the rest of the message stays readable

#### Scenario: OAuth RedirectURL secrets are in the wide inventory
- **WHEN** a server has a valid loopback `oauth.redirectUrl` containing userinfo password or a credential query parameter (such as `token`) and another answer quotes that secret
- **THEN** `Server.Secrets()` includes that URL secret and `ScrubSecrets` replaces it with `***`, while a public loopback `redirectUrl` without secrets adds no secret to `Secrets()` and is left unchanged

#### Scenario: Invalid oauth.redirectUrl is masked in ConfigError
- **WHEN** a server config has an `oauth.redirectUrl` on a non-loopback host with a password only in its userinfo (or a credential query value) so `OAuth.validate` rejects the OAuth block and sets `s.OAuth` to nil
- **THEN** the `ConfigError` message masks the password and credential query values as `***` and still shows `oauth.redirectUrl` with the host/path, and answers from `invoke_command`, `invokeNested` and `list_servers` do not contain the raw secret

## Sources
- `internal/config/config.go:279-297` (`OAuth.validate` masks invalid `redirectUrl` with `ScrubSecrets`/`appendURLSecrets` before writing `ConfigError`)
- `internal/config/secrets.go:15-33` (`Server.Secrets` includes `OAuth.RedirectURL` via `appendURLSecrets` when `s.OAuth != nil`)

- `internal/config/config.go:560-563` (both reference patterns)
- `internal/config/config.go:565-584` (`EnvRefs`, `HasFileRef`, matching anywhere)
- `internal/config/config.go:586-620` (reserved prefixes, `env`/`envAllow` refusal)
- `internal/config/config.go:622-666` (expansion, absolute path, one newline, order, errors)
- `internal/config/config.go:668-720` (reserved `${VAR}`, `env`/`headers`/`skillsDir` scope)
- `internal/config/config.go:850` (reserved name marks the server unhealthy)
- `internal/config/config.go:954-985` (`PrepareForConnect`)
- `internal/config/config.go:1191-1208` (`authToken` expanded, `authTokens` kept literal)
- `internal/config/config.go:1282` (load prepares with the process environment)
- `internal/config/secrets.go:15-52` (`Secrets` wide inventory from `minNamedSecretLen = 4`, `SetRefSecrets`, `secretValue` 8-byte floor)
- `internal/config/secrets.go:58-92` (`ExplicitSecrets` predicate for explicit secret names, same parsing from 4 characters)
- `internal/config/secrets_filter.go:10-209` (`minNamedSecretLen = 4`, secret-field/Authorization/cookie parsing, `isCookieAttribute`, URL/DSN/random-token inventory)
- `internal/config/secrets_filter.go:217-581` (`appendURLSecrets`/`appendDSNSecrets`/query credential rules, key-value and random-token entropy)
- `internal/config/secrets.go:94-152` (`ScrubSecrets`: ≥8 bytes anywhere, shorter as whole tokens, longest first; `replaceSecretToken`, `tokenBoundary`)
- `internal/manager/secret_inventory.go:19-98` (`panelServerSecrets`, dynamic probe/browse inventory, previous OAuth generations, OAuth non-empty values)
- `internal/manager/api.go:1293-1345,1373-1502` (`shortValueRedacted`, `hasShortExplicit`, env `PUT`/`DELETE` and `GET /api/env` error/`remoteError` generic for explicit values <8 bytes)
- `internal/manager/secrets.go:303-322` (`setRemoteErr` stores generic for a short explicit OpenBao value)
- `internal/atomicfile/atomicfile.go:9-14,36-37` (atomic replace, mode 0600)
- `internal/manager/secrets.go:35-60` (`env.json` shape, flat strings)
- `internal/manager/secrets.go:62-119` (get/set/delete, disk commit before memory)
- `internal/manager/secrets.go:122-198` (OpenBao env, 5 s timeout, redirect refusal)
- `internal/manager/secrets.go:199-224` (status handling, absent value is not found)
- `internal/manager/secrets.go:253` (30 s cache)
- `internal/manager/secrets.go:262-296` (chain object, `env.json` location)
- `internal/manager/secrets.go:314-418` (cache policy, parallel 8, order)
- `internal/manager/secrets.go:354-397` (reserved names skip, success-only cache)
- `internal/manager/secrets.go:399-420` (chain order, remote error)
- `internal/manager/secrets.go:421-530` (set, delete, default delete of both copies)
- `internal/manager/setconfig.go:333-405` (reference inventory, value refs, reserved refs)
- `internal/manager/setconfig.go:407-428` (file refs refused in entries)
- `internal/manager/setconfig.go:449-499` (probe/browse expansion through the chain)
- `internal/manager/runtime.go:243-251` (start refusal message)
- `internal/manager/runtime.go:956-994` (child environment)
- `internal/manager/runtime.go:996-1013` (missing versus empty value)
- `internal/manager/runtime.go:1015-1030` (set environment, probe/browse environment)
- `internal/manager/api.go:37-40` (60 s restart budget)
- `internal/manager/api.go:733-761` (conflict maps to 409)
- `internal/manager/api.go:1018,1204,1389,1422` (panel and import rejection)
- `internal/manager/api.go:1091-1122` (`GET /api/env`)
- `internal/manager/api.go:1124-1166` (`PUT`/`DELETE /api/env`, restart call)
- `internal/manager/api.go:1291-1356` (rejection texts, import refs)
- `internal/manager/api.go:2244-2285` (affected-set restart, skip, budget)
- `internal/manager/probe.go:33-51` (probe config error, masking)
- `internal/manager/browse.go:159-171` (browse parity)
- `docs/en/configuration.md:344-374` (reference forms, chain, 409, literal spellings)
