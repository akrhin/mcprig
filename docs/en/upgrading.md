[← Docs index](index.md)
EN · [RU](../ru/upgrading.md)

# Upgrading

## Self-update

An installed release binary can update itself in three ways:

- **Panel:** `MCPRIG_UPDATE_MODE=notify` (the default) checks for releases and
  reports an available version; `auto` installs it after a successful check,
  without a click. `off` disables periodic checks. The check interval and
  repository are configurable; see [configuration.md](configuration.md#panel-self-update).
  To check or apply an update manually in the panel, use its **Check** and
  **Update** controls ([panel.md](panel.md#panel-update)).
- **CLI:** run `mcprig update` to check and install, or `mcprig update --check`
  to check only. Use `--force` for a local build whose version cannot be
  compared, such as `dev` or `0.9.5-baseline`; see [cli.md](cli.md#update).
- **systemd timer:** the daily `mcprig-update.timer` runs
  `mcprig update --restart`. Install the provided units using
  [deploy/README.md](../../deploy/README.md); the timer runs once a day with a
  randomized delay of up to one hour.

The updater fetches the latest published, non-draft, non-prerelease release,
checks the archive against the SHA-256 entry in `checksums.txt`, then replaces
the binary atomically. The target must be writable by the process performing the
update. The supplied timer is a user unit, so it can update a binary in that
user's writable path; a system-wide binary such as `/usr/local/bin/mcprig`
requires a system unit running with permission to replace it.

On a panel update, the old process stops its sets before it re-executes the new
binary. Existing panel connections briefly drop; after startup, the usual set
`autostart` and `resume` settings determine which sets come back. In `auto`
mode this handoff starts as soon as the periodic check finds a newer release.

Anonymous GitHub requests are limited to 60 per hour per IP; a daily check fits
within that limit, and a token raises it. Set `MCPRIG_UPDATE_TOKEN` for panel
checks or use the CLI token variables documented in [cli.md](cli.md#update).
A Gitea mirror can be used by pointing the CLI `--api` flag at its API base URL.
Docker images are not replaced by this updater; update a container with
`docker pull` instead.

## 0.9.5

0.9.5 keeps the format: a 0.9.4 `servers.json` and registry load as-is, and a
registry written by 0.9.5 reads the same way in 0.9.4. `skills.lock.json` gains
`version: 2`, and each skill entry records `hashVersion`: the approval hash now
covers the whole frontmatter, not only `name` and `description`, so editing any
field of a skill needs a new approval. Existing approvals carry over on the
skill's first appearance after the upgrade: a lock written by an older release
is still read, an entry whose old hash still matches its manifest is rewritten
with the current hash and `hashVersion: 2` without raising `pending`, and
`approvedAt`/`approvedBy` are kept. An entry whose `seen` already records a
change is the exception: it does not migrate itself and waits for a person.
Rolling back to a 0.9.4 binary with the same
state is safe but not transparent: the unknown `version` and `hashVersion`
fields are ignored, and every skill already migrated to the current hash waits
for approval again, because the old binary compares only the old hash — expected
and fail-closed: it approves nothing by itself and serves no unapproved
manifest.

## 0.9.4

0.9.4 keeps the format: a 0.9.3 `servers.json` and registry load as-is, and a
registry written before 0.9.4 carries no `resume` or `lastState` fields — they
read as `resume: false` and `lastState: ""`, which is the 0.9.3 behaviour, and
only `autostart` brings a set back with the service. Startup is now two
independent set flags: `autostart` starts a set on every service start, while
`resume` starts it only if it was running at shutdown, so a set stopped by hand
stays down. Both are off by default, and with both on `autostart` wins. `resume`
travels in `GET`, `POST` and `PUT /api/sets`; the manager-written `lastState`
stays internal ([architecture.md](architecture.md), [panel.md](panel.md)).

A server can now serve skills from a directory: `skillsDir` on a server entry is
read by the proxy itself, and `skillsPriority` chooses between that directory and
an extension when both are set. This is opt-in and needs nothing from an existing
setup ([skills.md](skills.md)).

## 0.9.3

0.9.3 keeps the format: a 0.9.2 `servers.json` and registry load as-is. The
skills protocol layer now runs on the MCP Go SDK's `extensions/skills` package
instead of hand-written handlers, with the same behaviour — per-entry skip
reasons and the first-duplicate-wins rule are unchanged. One wire detail moves:
a downstream entry's `origin` now travels in `_meta.origin`, so a client that
read the top-level field must read the new one. Skill names and resource URIs
are admitted by the SDK's own rules (lowercase Unicode letters and numbers, no
`--` or edge hyphen, no query, fragment or dot segment), so an entry the SDK
rejects is skipped with its reason instead of failing the whole page. The
package has no tagged release yet, so `go.mod` pins the pseudo-version.

## 0.9.2

0.9.2 keeps the format: a 0.9.1 `servers.json` and registry load as-is. A
nested set is an ordinary server entry, so rolling back to the 0.9.1 archive
with the same state works — an older binary sees the nested set as a plain
server and does not descend into it.

- Nested sets: a server of a set may itself be an mcprig set, reached over HTTP
  or spawned as a stdio command. Clients keep one entry point and reach the
  child's servers and tools through the outer set.
- Discovery: the outer set recognises a child at initialize and reports it as
  `kind: "set"` with a best-effort `chain` of the sets above it.
- Addressing: a server of a nested set is addressed by path in `server` —
  `<set>/<child>`, up to four segments.
- Depth: `list_servers` and `list_commands` take `depth` 1–2 and inline the
  descendants; `search_tools` descends into nested catalogs on its own up to two
  levels, so a child tool is found without a manual "dig deeper". A `limit`
  above 25 is refused with an error instead of a silently cut answer.
- Permissions: a path call passes two layers — the outer server's block matches
  `<child>/<tool>`, while global rules and the caller's profile see the full
  path. A denied tool is never offered as a call.
- Quarantine: a lazy quarantine keyed `root/child/tool` catches a changed
  nested descriptor; a root `mcprig stdio` started by hand without
  `MCPRIG_DATA_DIR` keeps no descriptor quarantine.
- Container: `--init` is required; without an init process as PID 1 a stdio
  child of a set dies at once (`connection closed: calling "initialize": EOF`).

## 0.9.1

0.9.1 keeps the format: a 0.9.0 `servers.json` and registry load as-is. The
changes are on the API edges, plus one restart step.

- Stats: a set now has a service token (`transport.serviceToken` in its
  `servers.json`, written `0600`) that the full `/stats` requires. A set that
  was already running before the upgrade keeps the old trust check; restart it
  to close the full stats to unproven callers.
- Servers API: `POST /api/servers` and `PUT /api/servers/<name>` with
  `set`/`sets` answer `400` instead of silently dropping the composition, and
  `PUT /api/sets/<id>` with `requestTimeout` or `healthMonitor` answers `400`
  too. A `servers.json` used as a seed still ignores those fields.
- Sets API: `POST /api/sets/<id>/start` and the restart path answer `404` for a
  set deleted under them; no process is started.
- Log rotation: a failed rotation resets the size counter, so it retries only
  after another 5 MiB instead of on every write, and output is not lost.
- `invoke_command`/`invoke_many`: `"parameters": null` or a `null` field value is
  refused as an `isError` result listing the missing fields; the set no longer
  panics.
- Export: a set's JSON keeps each server's `permissions` and `expose`, so a
  backup restores the policy.
- Images: slim is `alpine:3.24`, full is `node:24-alpine`; the 19 HIGH `tar`
  CVEs (7.5.22 bundled by npm 11.21.x) are suppressed in `.trivyignore` until
  npm ships 7.5.24, each with a review date.

## 0.9.0

0.9.0 keeps the format: a 0.8.0 `servers.json` and registry load as-is, and
nothing in them has to change. The new on-disk pieces belong to skills —
approved copies under `skills-downstream/` and `skills.lock.json` — and an older
binary ignores them, so rolling back to the 0.8.0 archive with the same state
works. Two handshake details change for clients: `logging` is no longer
advertised (it never had a handler) and `roots` is not claimed; tool calls
answer as before.

## 0.8.0

0.8.0 keeps the format: a 0.7.0 `servers.json` and registry load as-is. It is
one build — the improved features (`search_tools`, catalog `detail` levels,
`prewarm`, `idle_timeout`) are part of it, and there is no separate baseline any
more. The new part is skills over MCP: the binary's own embedded skills, skills
from the data directory, aggregation of downstream servers' skills, and
quarantine in `skills.lock.json` — the first sighting is approved automatically
([skills.md](skills.md)).

## 0.7.0

0.7.0 keeps the format: a 0.6.x `servers.json` and registry load in either build
as-is. The two builds are one release version, 0.7.0 — the reported version
string carries the build suffix (`0.7.0-baseline`, `0.7.0-improved`) — and read
the same config, so choose by behavior, not by format
([release-0.7.0.md](release-0.7.0.md)). The
improved build adds `search_tools` — a tenth meta-tool — catalog `detail` levels,
`prewarm`, `idle_timeout` and argument preflight.

The new layers are fields of the set: `search`, `prewarm` and `idle_timeout` in
`servers.json` and in the set's `registry.json` entry. The panel's **Search**
tab edits the same fields live — dense, rerank, prewarm and idle; removing the
`search` block, setting `"prewarm": false` or setting `"idle_timeout": "0"`
turns a layer off. The baseline build ignores the fields and keeps the previous
behavior.

## Idle unload in 0.7.0

The improved 0.7.0 build warms the catalog on the first client contact
and, by default, closes a downstream that has had no call for `idle_timeout`
(default `10m`). For a stateful upstream this closes the session it holds:
serena comes back without an activated project (`activate_project` must be
repeated), a playwright downstream comes back with a closed browser. The symptom
is a slow first call after a pause plus upstream state that is gone. If a set
carries such a server, give it a larger `idle_timeout` or `"0"` to disable the
sweep ([configuration.md](configuration.md#warm-up-and-idle)).

## 0.6.0

0.6.0 closes the review debts of 0.5.1, and a few of them change what a client
sees. Nothing here needs a config rewrite: a 0.5.x `servers.json` and registry
load as-is. The list below is what can produce a different answer after the
upgrade, with the fix for each.

## Before the upgrade

- Back up the registry and the sets: `cp -a ~/.local/state/mcprig ~/.local/state/mcprig.bak`
  and `cp -a ~/.config/mcprig ~/.config/mcprig.bak`.
- Run `mcprig doctor` on the new binary. A 0.5.x install may leave nothing to
  fix there — an empty installation answers `итог: 0 проблем` instead of an
  error since 0.6.0.

## What answers differently

| Symptom after the upgrade | Why | What to do |
|---|---|---|
| `405` on `GET /api/sets/<set>/servers/<server>/authorize` | Starting an OAuth flow is a state change, so it is POST only now | `POST` to start the flow and poll `GET …/authorize/status`; the panel already does this |
| `403 origin не совпадает с хостом` | The browser's `Origin` must match the panel's public name | Open the panel by the address you configured (`MCPRIG_ALLOWED_HOSTS`, or the public name your proxy sends in `X-Forwarded-Host`) |
| `403 Origin: null не принимается` | A request with a session cookie came from an unknown origin (sandboxed frame, `file://` page) | Open the panel in a normal tab. Scripts and clients without a session cookie pass with `Origin: null` as before |
| `403 браузерный запрос без Origin` | `Sec-Fetch-Site` without `Origin` is a browser-forged pair | Nothing to fix on the client: a browser always sends both |
| Forwarded headers ignored behind a proxy on another host | `X-Forwarded-*` is trusted only from loopback or from `MCPRIG_TRUSTED_PROXIES` | List the proxy address (`MCPRIG_TRUSTED_PROXIES=10.0.0.5`, or a CIDR), and make the proxy append `X-Forwarded-For` instead of passing the client's own |
| `404` on `/tool-out/<name>` | A dump belongs to the key that created it and to the token in its marker | Read it with the same key and the `?t=` from the marker. A marker without `?t=` (from an older proxy) or an owner file from before the token answers `404`; call the tool again |
| `404` on `/tool-out/<name>` after an hour | The set's `transport.toolOutTtl` (default 24h) expired the dump | Raise `transport.toolOutTtl` in the set, or re-run the call |
| `400` where 0.5.x answered `500` | Invalid registry input now names the cause instead of hiding it | Read the message: it names the field (`env.A`, `port`) |
| `409` for a busy port, a set that did not start, or a missing key | Conflicts have their own status now | Free the port, read the set log, issue a key |
| `list_servers` has no `pid` | The field exposed the proxy process | Use `runtime.pid` from `/api/state` |
| A variable shows `used: false` in the panel | It is stored but no server references it | Nothing is broken: the panel now shows stale variables instead of hiding them |
| `GET /api/calls` works for a stopped set | The call history is read from disk | — |

## Sets that children no longer survive

Since 0.6.0 a `SIGKILL` of a set process takes its stdio servers with it. A
server that used the set's death as a way to keep running on its own will not
survive; if you relied on that, run it outside the set.

## Key labels

A key's label is the `label` field now; `note` was the same field under its
older name. The daemon still accepts `note` from clients written before the
rename, and issuing a key writes both fields, so an older binary reading the
registry still sees the label. Nothing needs doing on an existing installation:
the panel reads and sends `label`, and a registry written by 0.5.x loads through
its `note`.

## Agent prompt and panel

- `POST /api/sets/<id>/prompt` compiles tool schemas and a task into one prompt;
  secrets are masked the same way as in notes.
- The panel has pages of its own: `#/sets`, `#/servers`, `#/vars`. Old links
  (`#/stats`, `#/set/<id>`) still work.
- An empty set is a valid set: deleting the last server leaves the set without
  servers instead of refusing the deletion.

## Rolling back

0.5.1 reads the 0.6.0 registry: nothing was removed from the format. What it
cannot do is answer like 0.6.0 — a rollback is `git checkout v0.5.1` for a
source build, or the old archive from the release page.

## See also

- [Install](install.md)
- [Release 0.7.0](release-0.7.0.md)
