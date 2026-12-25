[← Docs index](index.md)
EN · [RU](../ru/configuration.md)

This file documents `servers.json`: every field the proxy reads, both command
forms, secret references, and what happens when an entry is broken.

# Configuration

A set is configured by one `servers.json`. The format is shared with lazy-mcp
and read as-is: no migration, no wrapper.

```json
{
  "servers": [
    {
      "name": "fs",
      "command": ["npx", "-y", "@modelcontextprotocol/server-filesystem", "/srv/docs"],
      "env": {"LOG_LEVEL": "warn"},
      "tags": ["files"]
    },
    {
      "name": "serena",
      "url": "http://127.0.0.1:8899/mcp",
      "headers": {"Authorization": "Bearer ${SERENA_TOKEN}"}
    }
  ],
  "transport": {
    "type": "http",
    "host": "127.0.0.1",
    "port": 9100,
    "path": "/mcp",
    "authToken": "{file:/home/me/.config/mcprig/demo.token}",
    "allowedHosts": ["127.0.0.1", "localhost"]
  },
  "requestTimeout": 120000
}
```

## Top level

| field | type | default | meaning |
| --- | --- | --- | --- |
| `servers` | array | `[]` | downstream servers, see below; an empty list is a legal set with no servers |
| `transport` | object | required by `serve` | the listener this set exposes |
| `healthMonitor` | `{interval, timeout}` in ms | | accepted for lazy-mcp compatibility; the Go proxy does not read it |
| `requestTimeout` | int, ms | `0` (no limit) | default budget for one `invoke_command`; on expiry the call returns `таймаут вызова <N> мс`. A call may set its own `timeoutMs` (1000..600000) and that value wins — [meta-tools.md](meta-tools.md#invoke_command) |
| `permissions` | object | allow everything | global allow/deny block |
| `oauth` | object | | set-wide OAuth defaults, overridden per server |
| `rateLimit` | object | | per-caller call limit for one `server/tool` pair — [rateLimit](#ratelimit) |
| `profiles` | object | | named, narrower view of the set's tools for one key — [profiles](#profiles) |
| `search` | object | | optional dense and deciding-model layer on top of lexical `search_tools` — [search](#search) |
| `prewarm` | bool | `true` | on the first request that needs the catalog, connect the set's other servers in the background — [Warm-up and idle](#warm-up-and-idle) |
| `idle_timeout` | Go duration | `10m` | close a downstream server that has had no call for this long; `"0"` keeps every process until the set stops |
| `skills` | object | on, `dir` `skills` | the set's own skill directory on disk: `enabled` and `dir` — [skills](#skills) |

`healthMonitor` is written by the panel (`interval: 60000`, `timeout: 120000`)
so the file stays byte-compatible with lazy-mcp, but health in mcprig is
governed by the 15 s cache described in
[architecture.md](architecture.md#health). The proxy never reads the block; a
change to it is not listed in `applied` and not in `restartNeeded`. The panel
also writes `requestTimeout: 120000`; a `logging` block it used to add is no
longer written and is ignored if present.

A hand-written file without `requestTimeout` means no limit; a set materialized
by the panel always gets `120000`, so deleting the key by hand is the only way to
get zero. The limit also bounds the wait for a per-server call slot; without
`requestTimeout` and without a call's own `timeoutMs`, the call itself stays
unlimited but a busy downstream is waited on for at most 30 s
(see [meta-tools.md](meta-tools.md#invoke_command)).

### Warm-up and idle

| field | default | what it does | when to change it | what it costs |
| --- | --- | --- | --- | --- |
| `prewarm` | `true` | on the first catalog request, connect the set's other servers in the background | set `false` for a large fleet of heavy servers, or when the host must stay quiet | `true` spends background connects and processes before anyone calls those servers; `false` makes the first `list_commands` wait for each server it needs |
| `idle_timeout` | `10m` | close a downstream server that has had no call for this long; `"0"` disables the sweep | give it a larger value, or `"0"`, for a stateful upstream (serena, playwright) whose state must survive a pause | a longer timeout keeps processes and memory; a short one loses upstream state and pays a cold start on the next call |

Nothing is started at boot: each downstream comes up on the call that needs it.
The first request that asks the set for its catalog — `tools/list`, or a call to
`list_commands`, `search_tools` or `describe_commands` — also starts
a background pass over the set's enabled servers: three connects at a time, one
60 s budget for the whole pass, and only `tools/list` is asked for, so no tool is
run. `list_servers` and `invoke_command` do not start it: the first is a
reference and the second needs one server, not the fleet. A server that does not
come up is a log line with its name and milliseconds and stays out of the pass;
the set keeps answering throughout. `prewarm: false` keeps the old lazy
behaviour — a server is dialled only by the call that needs it.

An idle server is closed with its session and its cached tool list once
`idle_timeout` passes without a call, so a set of fifteen servers does not hold
fifteen processes for the one key that was used; the next call dials it again.
The sweep runs once a minute and skips a server with a call in flight, so a slow
tool is never cut in half. Once a sweep has left no live session in the set — the
whole set went quiet — the warm-up is armed again, so the next catalog request
re-dials the fleet; a sweep that closed only some of them leaves it alone,
because a client working with one server must not keep raising the other
fourteen. A server that never came up does not hold the arming: it has no session
to close, so a stale "already warmed" cannot keep the set cold after a transient
failure. `idle_timeout` takes a Go duration (`90s`, `10m`, `1h`); `"0"` disables
the sweep. The panel does not execute either field: both live in the set's
registry record and travel into its `servers.json`, where the set's own process
acts on them. Both also apply to `mcprig stdio`, which writes the same status
file next to the config it was started with; in a read-only directory the status
file is missing and everything else, the sweep included, still works.

One consequence deserves a warning: the sweep closes the downstream **session**,
and a stateful upstream loses its state with it — serena comes back without an
activated project (`activate_project` must be called again), a playwright server
with a closed browser. The symptom: after a pause the first call is slow and the
upstream's state is gone. If a set carries such a server, give it a larger
`idle_timeout` or `"0"`.

The pass shows up in the status the set already serves (`/api/state` →
`sets[].runtime`, and `mcprig status`):

```json
"prewarm": {"running": false, "done": 15, "failed": ["broken"], "ms": 4210},
"search":  {"vectors": "ready"},
"servers": [{"name": "serena", "running": false, "idle_ms": 612340}]
```

`search.vectors` describes the start-up warm-up only: `off` when there is
nothing to warm (no `search` block, `prewarm: false`, or a failed computation —
the reason is in the log), `warming` while the catalog vectors are being
computed, and `ready` once the set holds them. The search layer has its own
path: the first `search_tools` computes the vectors when they are missing, so a
search can warm them even with `prewarm: false`, and until then it answers
`dense: "warming"`. With `search.vector_cache` the vectors are computed right
after the warm-up pass instead of on the first search, so the first search
already answers dense; without the cache they live in memory only and every
restart pays for them again.

## Servers

| field | type | default | meaning |
| --- | --- | --- | --- |
| `name` | string | required | server name used by the meta-tools; a repeated name leaves the later entry unhealthy (`имя уже занято другим сервером`) |
| `description` | string | empty | shown by `list_servers` and searched by `filter` |
| `hint` | string | empty | one line `list_servers` shows for this server: when it is the right one and where to start. Known servers get a built-in line; this field overrides it, and a server without either has no `hint` key |
| `aliases` | array of strings | empty | the words an agent uses for this server without knowing its name (`docker` for portainer-mcp, `git` for gitea): `search_tools` scores them with the server name. Known servers get built-in aliases; the field replaces them, and an empty array (`"aliases": []`) turns the built-ins off |
| `transport` | `stdio` / `http` | inferred | inferred from `url` or `command` when absent |
| `command` | array or string | | stdio command; see both forms below |
| `args` | array | empty | arguments appended to a string-form `command` (legacy) |
| `cwd` | string | empty | working directory; stdio only, must be absolute; mounted read-only inside the sandbox |
| `env` | object of strings | empty | extra environment for a stdio process |
| `envAllow` | array of strings | empty | host variables passed through to a stdio process besides the fixed base (`PATH`, `HOME`, `LANG`, `TZ`, `TMPDIR`, `LC_*`, `XDG_*`, `SSL_*`, `NODE_EXTRA_CA_CERTS`, the proxy addresses `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` in both cases plus `NODE_USE_ENV_PROXY`, and on Windows `SYSTEMROOT`, `COMSPEC`, `PATHEXT`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP`, `SYSTEMDRIVE`, `WINDIR`, `ProgramFiles`, `ProgramFiles(x86)`, `ProgramData`, `NUMBER_OF_PROCESSORS`, `PROCESSOR_ARCHITECTURE`); nothing else from the host environment reaches it, proxy `user:pass@` credentials are stripped unless the variable name is listed in `envAllow`, names are matched case-insensitively on Windows, and proxy values are never logged |
| `url` | string | | HTTP endpoint; http only |
| `headers` | object of strings | empty | extra headers for the server's HTTP requests (downstream connection and nested `/tool-out` fetch): sent on the original request only and not replayed on redirect hops. Redirects are followed only to the same host and port, at most 10 hops; a downgrade from `https` to `http` is refused, while `http` to `https` is allowed |
| `tags` | array of strings | empty | labels for `list_servers` and `filter` |
| `sandbox` | object | absent — no isolation | bubblewrap block for a stdio server, see below. A server tagged `untrusted` must have it: without one the loader keeps it in the list as unhealthy and the panel API rejects such a record with 400 |
| `enabled` | bool | `true` | disabled servers are listed but never connected |
| `expose` | array of `resources` / `prompts` / `skills` | empty — none | downstream surfaces the MCP client may reach: `resources`/`prompts` through the meta-tools, `skills` through the skills extension (aggregated under `skill://mcprig/<server>/...`); an unknown value is a config error and the server does not start; a reload applies the change without a restart |
| `skillsDir` | string | empty | path to this server's own skill directory, read from disk by the proxy with no session to the server: absolute, or clean relative to the set data directory. Both layouts, quarantine, copies and limits are in [skills.md](skills.md#server-skills-from-a-directory-skillsdir). `${VAR}` is expanded; `{file:…}`, `..` in a relative path, a NUL byte, a backslash, a path over 4096 bytes, and a first component `skills-downstream` or `skills.lock.json` are refused. A literal absolute path must exist, be a directory and be readable when the server is saved (400 before write for POST/PUT of the server; an import records such an entry in `skipped` with the reason and answers 200); a relative path and `${VAR}` are checked when the set loads |
| `skillsPriority` | `extension` / `dir` | `extension` | which source is served when both `skillsDir` and `expose: ["skills"]` are set; the other is neither read nor listed and `_meta.skills.skipped` says `source ignored by priority` ([skills.md](skills.md#priority-between-sources)) |
| `permissions` | object | | per-server allow/deny block |
| `oauth` | object | | per-server OAuth settings |

`skillsDir` is a path the proxy reads itself, not something the server process
sees, so url and stdio servers both accept it. It must stay outside the set's own
directory, any ancestor of it, `skills-downstream/` and `skills.lock.json`;
symlinks are resolved and the check repeats on every read. A server may carry
both `skillsDir` and `expose: ["skills"]`: `skillsPriority` picks the one served
(`extension` when empty) and the other source is neither read nor listed. Full
rules are in [skills.md](skills.md#server-skills-from-a-directory-skillsdir).

A defect never becomes a field of the file: the loader keeps the error in
memory and `list_servers` reports that server as `healthy: false` with the
text. Hand-editing the file cannot pin a server to a broken state.

### aliases and hint

`aliases` widens discovery: an agent that says `docker` or `git` without knowing
the server name reaches portainer-mcp or gitea. Set it when the domain word
differs from the server name; `"aliases": []` turns the built-in aliases off for
a server whose name should not attract searches. `hint` replaces the built-in
line `list_servers` shows; set it when the built-in first step is wrong or
missing. An empty `hint` keeps the built-in. Neither field changes what the
server can do — both only steer which server an agent picks.

### Nested sets

A server entry can point at another mcprig set. Nothing in the file marks it:
the same `url` or `command` works as for any other server, and no field is
required beyond the usual ones. The outer set detects the kind at initialize
(handshake name `mcprig` plus `list_servers` and `invoke_command` in the
catalog) and shows it in `list_servers` as `kind: "set"` with its `chain`.

HTTP:

```json
{"name": "rig-b", "url": "https://rig.example/mcp",
 "headers": {"Authorization": "Bearer ${RIG_B_TOKEN}"}}
```

stdio:

```json
{"name": "rig-b", "command": ["mcprig", "stdio", "--config", "/srv/rig-b/servers.json"]}
```

The nested servers are then addressed as `rig-b/<server>` in `list_commands`,
`describe_commands`, `invoke_command`, `invoke_many` and `search_tools`.
`depth` is a per-call input (`list_servers`, `list_commands`), not a config
field: there is nothing to add, and a set without nested servers answers as
before — the new fields are simply absent.

Limits worth knowing before importing a set over stdio:

- the child environment is the usual whitelist; `MCPRIG_*`, `BAO_*` and
  `OPENBAO_*` are reserved (compared case-insensitively, because Windows looks
  up environment names without case — `mcprig_password` or `bao_token` is refused
  too). `env` with such a name is a config error, and `envAllow` cannot let it
  through. A nested stdio set therefore runs without `MCPRIG_DATA_DIR`: it keeps
  no descriptor quarantine of its own, and the outer set's `tools.lock.json` is
  the only record that catches a changed nested tool. Its `tool-out` falls back
  to the state directory (`~/.local/state/mcprig` by default), not `$TMPDIR`,
  and the outer set restores its dumps from either its own tool-out or that
  global state tool-out (trusted directories only); with other mismatched data
  directories the answer degrades to the note.
- a root `mcprig stdio` started by hand without `MCPRIG_DATA_DIR` also keeps no
  quarantine: the lock path is empty, so there is nothing to approve against.
  The panel and `serve` pass the variable, so a managed set keeps its record.
- a nested HTTP set on its own host keeps its own data directory and lock; the
  outer check still runs first.
- names stay the outer config's names. A server literally named `rig-b/serena`
  in the file wins over the same string read as a path and shadows that child.

### expose

`"expose": ["resources", "prompts"]` names the surfaces of a downstream server
that the MCP client may reach through `list_resources`, `read_resource`,
`list_prompts` and `get_prompt` ([meta-tools.md](meta-tools.md#resources-and-prompts)).
Absent or empty means none: the client sees the server's tools only. A
`"skills"` entry admits the server's skills into the set's `skills/list` and
the `resources/read` pass-through, without adding a meta-tool
([skills.md](skills.md#downstream-servers)). The value list is a whitelist — an
unknown entry (`"ressources"`) is a config error, the server stays in the list
as unhealthy and is never connected. A reload applies a change to the field in
place, without dropping the session. The panel edits it with three checkboxes
in the server form ([panel.md](panel.md#server-editor)).

### Sandbox

A `sandbox` block runs a stdio server under `bwrap`: its own mount tree,
read-only root (`--remount-ro /`), no `/home`, no host network, no
`/proc/1/root`, and `prlimit` limits applied inside the namespace.

To turn it on, add the block — `"sandbox": {}` is enough, it means
`mode: bwrap` with every default. A server without the block has no isolation at
all. A server tagged `untrusted` must have the block **and** keep
`onUnavailable: deny`: `{"sandbox": {"mode": "none"}}` on an untrusted server is
rejected with `тег untrusted требует sandbox: сервер без изоляции не стартует`.

| field | type | default | meaning |
| --- | --- | --- | --- |
| `mode` | `bwrap` / `none` | `bwrap` | `none` turns isolation off for this server; the block then only costs a warning |
| `onUnavailable` | `deny` / `warn` / `allow` | `deny` | what happens when bubblewrap cannot start: refuse the server (fail-closed), run it confined by nothing and log a warning into the set log, or run it silently. An `untrusted` server accepts only `deny` |
| `ro` | array of absolute paths | `/usr /bin /lib /lib64 /etc/ssl /etc/resolv.conf /etc/passwd /etc/group` | mounted read-only. An explicit list replaces the defaults, and any absolute path is allowed — including one under `/home` — but the path is cleaned first and one that still climbs out (`..`) is refused. Only a missing *default* path is skipped; a path you named must exist, and that is checked when the server starts, not when the config loads. Mounts are ordered parent before child, so `rw` on a subdirectory of an `ro` root works and the reverse silently stays read-only |
| `rw` | array of absolute paths | empty | mounted read-write; wins over `ro` on the same path |
| `network` | `none` / `allow` | `none` | `allow` keeps the host network namespace; there is no per-host allowlist |
| `memoryMb` | int | `2048` | `RLIMIT_AS` — virtual memory, not RSS. Go and node need at least 2048; under 512 neither starts |
| `pids` | int | `256` | `RLIMIT_NPROC`, the fork-bomb stop |
| `tmpMb` | int | `128` | size of the `/tmp` tmpfs **and** `RLIMIT_FSIZE`: the largest file the server may write anywhere, including in an `rw` directory. A cache or sqlite database larger than this fails with `EFBIG` |
| `timeoutSec` | int | `30` | deadline for one tool call while `mode: bwrap` and the value is positive. It applies even when isolation was *not* applied (`warn`/`allow`): the call is cut with `таймаут 30s (sandbox)` and the session is reset |

A zero value means the default: `memoryMb: 0`, `pids: 0`, `tmpMb: 0` and
`timeoutSec: 0` are replaced by 2048 / 256 / 128 / 30, so a limit cannot be
turned off; a negative value is a config error. Unknown keys inside the block
are rejected and the whole block is dropped — the server stays in the list with
`sandbox: неизвестные поля: …` and never starts. `sandbox` on an `http` server
is `sandbox допустим только для stdio`.

```json
{"name": "unknown", "command": ["npx", "-y", "some-mcp@1.2.3"], "tags": ["untrusted"],
 "sandbox": {"network": "none", "memoryMb": 2048}}
```

An explicit `ro` replaces the defaults, but `/lib`, `/lib64`, `/usr/lib` and
`/usr/lib64` are still mounted for the loader whenever limits are on.
`prlimit` is mounted by the absolute path found in `PATH`, so the binary must
exist on the host — on alpine from the `util-linux` package (both images ship
it); when it is missing the server fails with `prlimit не найден в PATH`. What
actually disappears is `/usr` itself (the binary), and `/etc/ssl` and
`/etc/resolv.conf` (TLS and DNS). A runtime outside `/usr`, node from a user
prefix for instance, must be listed in `ro` together with the defaults it needs;
`npx` and `uv` write their caches under `$HOME`, so they need `rw` on `~/.npm`
or `~/.cache/uv` as well.

What the sandbox does **not** limit: CPU, the memory of the whole subtree
(`RLIMIT_AS` counts one process, and node spawns children), and network egress —
`allow` is all or nothing. The kernel is shared, so this is isolation from the
filesystem and the host network namespace, not a virtual machine.

Messages you may meet, and what they mean:
`sandbox unavailable: <причина>` (bubblewrap is missing or userns is denied and
`deny` is set), `sandbox: путь "…" не существует`, `sandbox: путь "…" должен
быть абсолютным и без «..»`, `sandbox: cwd "…" должен
быть абсолютным`, `sandbox: неизвестные поля: …`.

### Both command forms

```json
{"name": "a", "command": ["npx", "-y", "some-mcp@1.2.3"]}
```

```json
{"name": "b", "command": "npx", "args": ["-y", "some-mcp@1.2.3"]}
```

Both produce the same argv. A string `command` is **not** split on spaces;
arguments come only from `args`.

### Transport inference and mistakes

| input | result |
| --- | --- |
| `url` only | `http` |
| `command` only | `stdio` |
| neither | `_configError: не удалось определить тип: ни url, ни command` |
| `stdio` with `url` | `_configError: stdio не может иметь url` |
| `http` with `command` | `_configError: http не может иметь command` |
| `cwd` on an http server | `_configError: cwd допустим только для stdio` |
| unknown `transport` | `_configError: неизвестный transport "…"` |

A server whose `name` is empty fails the whole load
(`сервер #N без имени`); a file that is not valid JSON fails too. A single
server entry that does not decode (a typo in `args`, say) is soft-failed like
any other defect, so one bad entry never bricks the set.

### Soft fail

A broken server keeps its `_configError`, is reported by `list_servers` as
`healthy: false` with the error text, and is excluded from `serve`'s
`servers=N` count. The rest of the set works. This is deliberate: one typo in
one entry must not stop every other server.

## Secrets

Two reference forms are expanded at load time, in `env` values, `headers`
values and `transport.authToken`:

| form | source | rules |
| --- | --- | --- |
| `${VAR}` | process environment | name must match `[A-Za-z_][A-Za-z0-9_]*`; an unset variable is an error |
| `{file:/absolute/path}` | file contents | path must be absolute; one trailing `\n` or `\r\n` is stripped |

Both forms are matched anywhere in a value, not only at its start; the set
importer therefore refuses a value that carries a `{file:…}` reference at all.
A `${…}` naming a reserved prefix (`MCPRIG_`, `BAO_`, `OPENBAO_`, matched
case-insensitively) is refused in `transport.authToken` too, as it already was
in `env` and `headers`.

```json
{
  "env": {"DB_PASSWORD": "{file:/run/secrets/db_password}"},
  "headers": {"Authorization": "Bearer ${SERENA_TOKEN}"}
}
```

A failed reference becomes that server's `_configError`
(`env.DB_PASSWORD: {file:relative}: нужен абсолютный путь`,
`headers.Authorization: переменная SERENA_TOKEN не задана`). References in
`command`, `url` and `cwd` are not expanded.

The panel masks `env`, `headers` and `oauth.clientSecret` values on its read
routes, but not blanket: a value is replaced with `***` when its key name is
sensitive (`authorization`, `token`, `key`, `secret`, `password` and compound or
plural forms, including glued names such as `PGPASSWORD`) or when the value
carries an explicit secret shape: a known token prefix (`sk-`, `ghp_`, `ghs_`,
`glpat-`, `arc_`, `xoxb-`, `AKIA`, `eyJ`), credentials in an address
(`scheme://user:pass@host` or a DSN `user:pass@host`), a leading `Bearer `, or a
long high-entropy token. URLs without credentials, absolute paths, `host:port`,
hostnames, IP addresses, numbers and plain words stay literal, and keys and map
shape are preserved. `oauth.clientSecret` is always masked, and so are the OAuth access and refresh
tokens stored for the server (every non-empty value, regardless of length,
including recent generations kept while an in-flight call may still return
them); masking in probe, browse and logs uses the same inventory. A `***` sent
back on a server update keeps the stored value; on create there is no stored
value, so the mask is discarded — an `env` or `headers` entry carrying it is
dropped and `oauth.clientSecret` stays empty — and a stored value is never
overwritten. `GET /api/export` is the operator's backup and stays literal.

The panel prepares a server for **Check**, probe and browse with the same rules
the set process applies: `env`/`header` values come from the secret chain,
reserved prefixes are rejected, sandbox defaults are filled in, and OAuth reads
the set's `<data dir>/sets/<id>/oauth.json`. Probe and browse therefore agree
with the set: a server that connects under the set connects there too, and one
the set rejects is rejected before a connection is tried. One boundary: a
set-wide `oauth` block is not applied there — probe and browse use the server's
own `oauth` settings and the token saved for the set.

When the panel materializes a set, `${VAR}` stays in the file; the set process
expands it from its own environment, which includes the manager's secret
chain (OpenBao → `env.json` → process environment; a stored empty value is a
value and stops the chain, while only a missing key or an OpenBao `404` falls
through; a non-string value in `env.json` is skipped with a warning in the log;
a 404 for one variable does not erase an OpenBao failure recorded for another,
while a successful value clears it; `MCPRIG_*`, `BAO_*` and
`OPENBAO_*` are reserved (matched case-insensitively, since Windows treats
environment names without case) and never handed to a downstream). The OpenBao
client follows redirects only to the same host and port (at most 10 hops) and
refuses an `https` → `http` downgrade.

A set does not start on a half-empty environment: when a server references a
variable that no source has, `POST /api/sets/<id>/start` answers `409` and names
it (`переменная VAR: источник не найден (OpenBao, env.json, окружение); набор S
не запущен`). Only `${NAME}` is a reference — `${NAME:-default}` is not a default
form and `{env:NAME}` is not a reference form at all; nothing matches either, and
the text reaches the server as written. An edit that brings a new `${VAR}` through
a new server restarts the set, because the environment is fixed at start; an
ordinary composition edit is applied by reload
(see [panel.md](panel.md#set-composition)).

## transport

| field | default | meaning |
| --- | --- | --- |
| `type` | | accepted for compatibility; the listener is always HTTP |
| `host` | `127.0.0.1` in `serve` | bind address |
| `port` | `9100` in `serve` | bind port; the manager allocates 9100–9199 |
| `path` | `/mcp` | endpoint path; must start with `/` |
| `authTokens` | | every active key of the set: any of them is accepted. The panel writes it, and it takes priority over `authToken` |
| `authToken` | | single-key compatibility: one bearer token, used only when `authTokens` is empty |
| `allowAnonymous` | `false` | open set: no `Authorization` header is allowed |
| `allowedHosts` | loopback | `Host` and `Origin` allowlist |
| `clientNames` | | key fingerprint (6 hex) → key note: the client's label in the statistics |
| `serviceToken` | | proof the panel presents in `X-MCPRig-Service-Token`; the full `/stats` snapshot needs it. Generated by the manager per set |
| `toolOutTtl` | `24h` | retention of one truncated answer in `tool-out/`, read once at start; `MCPRIG_TOOLOUT_TTL` sets the process default, while a non-empty value here wins; a changed value is reported in `restartNeeded` as `toolOutTtl`, not applied |
| `toolOutMax` | `256MiB` | size cap of a `tool-out/` directory, read once at start; `MCPRIG_TOOLOUT_MAX` sets the process default, while a non-empty value here wins; a changed value is reported in `restartNeeded` as `toolOutMax`, not applied |

`clientNames` is filled by the manager from the keys' notes
(`PATCH /api/sets/<id>/keys/<keyID>`); a hand-written file may carry it too. A
key with a note is counted under that note instead of
`key:<fingerprint>/<User-Agent>`. Only the fingerprint reaches the file, never
the token.

`serviceToken` is the second half of the service-call proof: the panel sends
`X-MCPRig-Caller: panel` and `X-MCPRig-Service-Token` with this value, and the
set compares the token in constant time. Without it — a missing or wrong header,
or a set where the field is empty — `/stats` answers the redacted snapshot, the
caller's `/mcp` tool calls are recorded as usual, and the `/stats` request itself
is not a stats entry. The manager generates the token per set and
never hands it out with the keys; a hand-written file may set it too.

`allowAnonymous` does not make a wrong token acceptable: a request that
presents `Authorization` must still match one of `authTokens`, and an open set
has no token, so any presented token gets 401. Clients of an open set must omit
the header.

A set with neither `authTokens` nor `authToken` refuses to start unless
`allowAnonymous` is set.

An empty `allowedHosts` means `127.0.0.1`, `localhost`, `::1`. `"*"` disables
the check and logs a warning. The same list checks `Origin` when the header is
present.

`transport.toolOutBase` is the external address of the set used in the
truncation marker. A panel set carries its id in the marker path
(`/tool-out/<set>/<name>`); a manual serve without a set id keeps
`/tool-out/<name>`. The panel writes the base only from `MCPRIG_PUBLIC_URL`:
the scheme and an explicitly named port (path and query are dropped), so
`https://mcp.example.com` yields `https://mcp.example.com/tool-out/<set>/...`,
and the proxy at that address must route `/tool-out/<set>/...` to the set; the
panel does not serve that route. When the public URL names no port, the set's
own port is not appended: the address is the proxy origin, not the set's
listener. When the outside reaches the set on a port other than the listener's
(port forwarding, an HTTP proxy on another port), `MCPRIG_PUBLIC_URL` must name
that port; without it the marker names the listener's port, which the client
cannot use. An unspecified public host (`0.0.0.0`, `::`, `::0`) is discarded.
Without a usable public URL the set process itself derives
`http://<bound host>:<bound port>` when the bound host is concrete: `-addr`
names the listen address, so its host wins over `transport.host` and its port
over `transport.port`, while without `-addr` the configured host stands. An
`-addr` without a host (`:8080`) or a wildcard bind and no public URL leave the
base empty, and the marker is built from the `Host` of the request that produced
the answer, with that same actually bound listener port; only stdio and an empty
or invalid `Host` keep the relative `/tool-out/...` form.

## permissions

```json
{
  "permissions": {
    "default": "allow",
    "rules": [
      {"server": "db", "pattern": "drop_*", "action": "deny", "message": "no destructive SQL"}
    ]
  }
}
```

| field | meaning |
| --- | --- |
| `default` | `allow` or `deny`; an invalid value marks the server unhealthy via `_configError` and fails the load in the global block |
| `rules[].pattern` | command name glob; `*` is any run, `?` one character, matching is case-insensitive |
| `rules[].server` | server-name glob; allowed only in the global block, default `*` |
| `rules[].action` | `allow` or `deny`; `ask` is not implemented |
| `rules[].message` | text shown when the rule denies |

Resolution order, first non-empty wins, and within a level the **last**
matching rule wins:

1. server rules;
2. global rules;
3. server `default`;
4. global `default`;
5. implicit allow.

A denial is a tool result with `isError: true`, text
`🚫 Blocked by mcprig policy: <message>` and
`_meta.lazyMcpPolicy: "blocked"`. The check runs before the downstream is
connected. An invalid or unknown global block fails the config load with an
error naming the field; an invalid per-server block becomes that server's
`_configError`.

### Rules and nested paths

A call inside a nested set passes two layers: the outer server's own
`permissions` block matches the command as `<child>/<tool>` (for
`rig-b/lemonade/echo` that is `lemonade/echo`), while global rules and the
caller's profile see the full path: server `rig-b/lemonade`, command `echo`
(a profile lists `rig-b/lemonade/echo`). A global rule spelling only the set —
`"server": "rig-b"` — matches the set's own meta-tools, not a call behind it:
name the full path (`"server": "rig-b/lemonade"`) or a glob
(`"server": "rig-b/*"`). `list_commands`, `describe_commands` and
`search_tools` apply the same rule, so a denied child tool disappears from the
catalog and search exactly as `invoke_command` refuses it.

```json
{
  "permissions": {
    "rules": [
      {"server": "rig-b/lemonade", "pattern": "echo", "action": "deny"}
    ]
  },
  "servers": [
    {"name": "rig-b", "url": "https://rig.example/mcp",
     "permissions": {"rules": [{"pattern": "lemonade/*", "action": "deny"}]}}
  ]
}
```

## oauth

The client-side authorization-code flow starts only when a server answers 401
or 403. An empty block is fine.

| field | default | meaning |
| --- | --- | --- |
| `disabled` | `false` | turn the flow off for this server |
| `callbackPort` | `8947` | loopback port for the redirect listener; when `redirectUrl` sets a port, that one wins — the browser returns exactly there |
| `redirectUrl` | `http://127.0.0.1:<callbackPort>/callback` | registered redirect URI for the local receiver: `http://` on a loopback host (`127.0.0.1`, `localhost` or `::1`) only, and its port is where the listener binds. Any other scheme or host, or a URL without a port (or with `:0`), is rejected at startup — the receiver listens on loopback, and a wrong port would hang the wait for five minutes. The panel does not use this field for its own flow: it substitutes its callback address (which may be `https`, see below) and accepts the code itself |
| `clientId` | | pre-registered client |
| `clientSecret` | | with `clientId` only; a secret without an id is an error |
| `scopes` | | requested scopes |

A server block is merged over the set-wide block; unset fields fall back to
the set-wide value, then to the default. A broken global `oauth` block is
dropped (a typo must not brick the set) with a warning in the log naming the
error, so the set does not silently lose its OAuth handler. Dynamic client registration, PKCE,
code exchange and refresh are done by the MCP SDK. The token-refresh HTTP
client follows redirects only to the same host and port (at most 10 hops) and
refuses an `https` → `http` downgrade, so refresh tokens and client credentials
cannot leave the token endpoint's host. Tokens are stored in
`<data dir>/sets/<id>/oauth.json` for a set the panel runs and in
`<data dir>/oauth.json` for a standalone `serve`/`stdio` process; a `null`
entry in `oauth.json` counts as no token, and a corrupt or unreadable
`oauth.json`/`oauth-clients.json` is logged with Warn and treated as no saved
token.

The panel has its own OAuth redirect, which is not a `servers.json` field: it is
pinned by `MCPRIG_PUBLIC_URL` (see [cli.md](cli.md#panel)), so that a panel
behind a proxy registers the address the provider actually sees. Without it the
panel builds the address from its listen host and port; when the panel serves
https itself (both `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` set) the scheme is
`https`, otherwise `http`, and `MCPRIG_PUBLIC_URL` still wins. `mcprig doctor`
prints the result and flags one that cannot receive the code.

The authorization-code flow always requests a refresh token: when the
authorization server metadata lists `offline_access`, the MCP SDK adds
`offline_access` to the requested scopes even if `scopes` does not name it. A
provider such as Keycloak requires the user to have the `offline_access`
role/scope; without it the code exchange fails with `Offline tokens not allowed
for the user or client` and no refresh token is issued. Assign the
`offline_access` role/scope to the user before signing in.

## notify

A set field in `registry.json` — where to report that the set broke:

```json
{
  "notify": {"webhook": "https://example.com/mcprig"}
}
```

| field | meaning |
| --- | --- |
| `webhook` | `http://` or `https://` address with a non-empty host and no `user:pass@`; any other scheme is rejected on write (400), and the same check runs again right before sending, so a registry edited by hand cannot turn notifications into a request somewhere else. `null`, an empty string or no block means no notifications |

An event is a `POST` with `Content-Type: application/json` and five fields:

| event | when | `server` | `code` |
| --- | --- | --- | --- |
| `set.crashed` | the set process exited with a non-zero code | empty | exit code |
| `set.restart_failed` | all five restart attempts are spent, or a restart after a crash failed (port busy, key revoked) | empty | code of the last exit |
| `server.unhealthy` | a server of the set stopped answering | server name | none |

```json
{"event": "set.crashed", "set": "main", "code": 1, "at": "2026-11-15T13:40:00Z"}
```

One event per transition: while the set is down, further crashes stay silent; a
successful start and a recovered server open the next transition. A crash and a
failed restart are two events of one incident: the second arrives when the set
never came back. Transitions are tracked in process memory, so a panel restart
sends the event once more. There are three attempts, 100 and 300 ms apart, 5 s
timeout each; after the third one the journal gets a `вебхук набора не
отправлен` line with the set id, and the webhook address never appears there.
Delivery runs in its own goroutine: a crash and a restart never wait for it. The
body carries identifiers and the exit code only — no token, no `env`, no command;
the webhook is an external host and must not be trusted.

## rateLimit

A set field in `registry.json`, copied into the set's own `servers.json` — how
often one caller may call the set's tools:

```json
{
  "rateLimit": {
    "perMinute": 120,
    "burst": 20,
    "perTool": {"serena/find_symbol": {"perMinute": 10, "burst": 2}}
  }
}
```

| field | meaning |
| --- | --- |
| `perMinute` | the set-wide limit: calls per minute for one caller and one `server/tool` pair |
| `burst` | how many calls pass at once; `perMinute` when absent, so a bare `perMinute` lets a whole minute's quota through at once |
| `perTool` | overrides the limit for one `server/tool` pair; `perMinute: 0` lifts the set-wide limit for that tool |

No block, or a block of zeros, means no limit — the behaviour without the field.
Editing follows `notify`: an absent field keeps the stored block, `null` removes
it, an object replaces it whole; a bad value is rejected on write (400) with the
field name. The panel has no field for it.

The caller is identified by the fingerprint of its access key, so one key's
quota never mixes with another key's. The key's note and the `_meta` clientInfo
do not touch the bucket: the note only renames the caller in `/stats`, and
clientInfo is what the caller says about itself — a change there mints no quota.
A set without keys is open, and there a bucket belongs to the caller's address
(port stripped), since it presents no key and the label it sends itself is no
identity. Behind a proxy that address is the proxy's, so the address is a coarse
divider, not a defence. stdio has no address: one bucket per process.

Every call is counted, including each inner call of `invoke_many`.
`search_tools` is checked against the same limit under the pair
`mcprig/search_tools`: `perTool` can override or lift it, and a refusal is
counted as `throttled` like any other. The check runs
before the set opens a downstream session, so a refused call never reaches a
server; [meta-tools.md](meta-tools.md#rate-limit) shows the refusal text.
`/stats` reports refusals as `throttled`, and `/api/calls` sums them into its
answer. Buckets are capped at 4096 and dropped after 10 minutes idle. A pair
that finds the map full is served without counting until the idle sweep frees a
slot: evicting a neighbour would take its quota away, and evicting the caller's
own bucket would hand the overflowing pair a fresh burst. So a full map lets new
pairs through, and the limit brakes a runaway fan-out rather than stopping
abuse.

## profiles

A set field in `registry.json`, copied into the set's own `servers.json` — a
named, narrower view of the set's tools for one key:

```json
{
  "profiles": {
    "reader": {"deny": ["*/*_write"], "allow": ["*"]}
  }
}
```

| field | meaning |
| --- | --- |
| `deny` | command globs the profile refuses; a pattern containing `/` matches `server/command`, one without it the command name; `*` is any run, `?` one character, matching is case-insensitive |
| `allow` | command globs the profile permits; empty means every command `deny` did not refuse |

A key takes a profile when it is issued — `profile` in
`POST /api/sets/<id>/keys`, see [panel.md](panel.md#routes); an unknown name is
`400` listing the set's profiles. A key without a profile keeps every tool the
set allows, so a set without a `profiles` block behaves exactly as before.

The profile applies **after** `permissions` and can only narrow: a command
denied there stays denied and reports the rule's message, never the profile's.
`allow` cannot lift a rule's denial.

`list_commands` returns only what the profile allows (an empty catalog under
`deny: ["*"]`), and `invoke_command` / `invoke_many` refuse the rest as a tool
result, `isError: true`, text
`🚫 Blocked by mcprig policy: профиль <name> не разрешает <server>/<tool>`;
[meta-tools.md](meta-tools.md#profiles) has the shape. A key is matched by the
fingerprint of its token, not by its note. A key whose profile was deleted from
the set sees nothing and every call is refused: removing a block never widens a
key that still refers to it.

Editing follows `notify` and `rateLimit`: an absent field keeps the stored
profiles, `null` removes them, an object replaces them whole; a bad value is
rejected on write (400) with the field name. The panel has no editor for the
block yet; a key's profile is chosen when the key is issued.

## search

An optional layer on top of the lexical ranking of `search_tools`: dense
candidates from an embedding endpoint and a deciding model that picks one. Every
field is optional; without the block a search stays lexical and opens no
connection.

| field | default | what it does | set it when | what it costs |
| --- | --- | --- | --- | --- |
| `embeddings_endpoint` | none | OpenAI-compatible base, e.g. `http://127.0.0.1:8787/v1`; queried at `{endpoint}/embeddings`. Ignored without `embeddings_model` | task wordings do not repeat the words of tool descriptions, so BM25F misses | the catalog text leaves the host; one network call per search and the endpoint's price |
| `embeddings_model` | none | model name sent in the request body; without it the endpoint is not used | whenever `embeddings_endpoint` is set | part of the dense call |
| `rerank_endpoint` | `https://openrouter.ai/api/alpha/decisions` | where the deciding call goes | your deciding model is not served by the default endpoint | one network call and its delay |
| `rerank_model` | none | model name of the deciding call; without it no rerank is made | tasks are ambiguous and the fused order is close | its price and delay; up to 30 descriptions leave the host (always at most 30 with `read_only`), up to 60 with dense on |
| `rerank_key` | none | `Authorization: Bearer` token for that call; kept in the registry record and masked (`***`) in the panel view | the endpoint needs a key | a secret to rotate |
| `vector_cache` | none | directory for catalog vectors; empty keeps them in memory only | the set restarts often and the first search must already be dense | disk; a filled directory makes the first search after a restart dense, an empty one makes every restart pay the full computation |
| `query_embed_timeout` | `4s` | Go duration string (`4s`, `1500ms`) bounding the synchronous query embedding call; absent, empty or `0s` uses `4s`, while a malformed or negative value is refused on save naming the field. The effective wait is also capped by the 8 s network client timeout and the 10 s search budget, so `15s` does not wait 15 s | the dense query must not wait longer than the 10 s pipeline budget allows | part of the shared 10 s budget; with the default `rerank_timeout` both are 8 s |
| `rerank_timeout` | `4s` | Go duration string bounding one rerank attempt; absent, empty or `0s` uses `4s`, while a malformed or negative value is refused on save naming the field; the 8 s network client timeout and 10 s search budget cap it too. A timeout returns `rerank: "unavailable"` without a retry and opens no pause, so the next search tries again; the timeout error names the effective limit applied — the smallest of `rerank_timeout`, the 8 s network cap and the remaining search budget — e.g. `rerank: таймаут 8s` with `rerank_timeout: "15s"` | the deciding model is slow or must not stall the answer | part of the shared 10 s budget; catalog warm-up keeps its own 8 s per batch |

The block lives in the set's registry entry and reaches `servers.json` on every
start and reload, so a panel restart does not turn the layer off. A reload
applies a changed block to the running set in place, without a restart. Editing
follows `notify`: an absent field keeps the stored block, `null` removes it, an
object replaces it whole, and an object with no field at all is stored as
absent. The set view the panel reads masks `rerank_key` (`***`), like a key's
token. `***` is reserved: on edit it means "keep the stored key", so a real key
equal to `***` cannot be set.

The panel edits the same block on a set's **Search** tab: a checkbox for each
layer, the endpoint and model fields, the vector cache directory, `prewarm` and
`idle_timeout`. Saving writes the registry record; a running set applies it
without a restart, and a stopped set picks it up on its next start. The form
refuses to turn a layer on without its model name and keeps the stored
`rerank_key` when the field is left empty.

The pipeline is fixed: BM25F scores the whole catalog, the dense
layer scores it by cosine, both keep their top 30 (with `read_only: true` the
filter selects read-only candidates before that slice in both lists, the merged
pool is cut to 30 before rerank, and a final filter after merge and rerank is a
safety net, so a read-only tool ranked below 30 destructive hits is still
found), and the two lists are fused by
reciprocal rank fusion (k = 60); the deciding model then lifts its pick to the
front. With `read_only: true`, rerank gets at most 30 read-only candidates (up
to 60 fused without it). Document vectors are cached by a fingerprint of the catalog —
server/command plus the text that is embedded, name, server and the full
description — and embedded in batches of 64; the warm-up gets an 8 s window per
batch, capped at 5 min. A 429 or 5xx answer is repeated once before falling back,
and a rerank only reorders the pool without changing `score`, `score_raw` or
`score_kind`. A failed catalog warm-up is paused — 30 s, doubling per failure
up to 5 min — and the deciding model has its own pause with the same ladder; a
failed query embedding is not paused and is retried by the next search. While a
layer's pause runs, its endpoint is not called. The dense query and the deciding
call share a 10 s budget with an 8 s cap on any one network request:
`query_embed_timeout` and `rerank_timeout` only tighten it (4 s each by
default), so a larger value does not wait longer. A timeout — the layer's own
deadline or the network client's timeout — is not repeated and opens no pause,
so the next search calls the endpoint again. Any network failure — a timeout, a
non-200 answer, unparseable JSON — falls back to the order already computed;
`dense` and `rerank` in the answer say `off`, `applied`, `warming` (dense only),
`skipped` (dense when it was expected — vectors scored, or `read_only` while
the vectors are still `warming` — but the final answer pool is empty; rerank
when the pool is empty) or `unavailable` with a one-line reason.

### Combinations

| configured | what a search does | network calls |
| --- | --- | --- |
| `embeddings_*` only | lexical and cosine lists, fused by rank | one embedding call |
| `rerank_model` only | lexical order, then the deciding model reorders the top 30 | one deciding call |
| both | lexical and cosine fused, then the deciding model lifts its pick | two |
| neither | pure lexical, fixed order, nothing leaves the host | none |

A `rerank_model` without embeddings is a complete setup: the deciding model
reranks the lexical top 30 on its own.

### Query journal

Every `search_tools` call is also appended to a journal of real requests, so a
ranking evaluation can be built from real requests instead of from synthetic
queries. The file is `queries-YYYY-MM-DD.jsonl` in the set's `stats/` directory —
the same one as the call history: for `serve` that is `$MCPRIG_DATA_DIR/stats/`
when `MCPRIG_DATA_DIR` is set (container, systemd set), otherwise next to
`servers.json`; for `mcprig stdio` it is `$MCPRIG_DATA_DIR/stdio/stats/`. A line
goes to the file of its own day, so a set that runs past midnight writes two
files.

| field | meaning |
| --- | --- |
| `time` | call time |
| `client` | caller label, the same one the call counters use |
| `query` | the request text after trimming surrounding spaces, at most 4096 bytes (longer requests are refused before the search and never reach the journal) |
| `server` | the `server` argument; empty when the search was not narrowed |
| `limit` | the effective limit |
| `hits` | how many results came back |
| `top` | up to three `[server, command]` picks in answer order |
| `dense`, `dense_error` | dense-layer state (`off`, `warming`, `applied`, `skipped`, `unavailable`) and its one-line reason |
| `rerank`, `rerank_error` | deciding-model state (`off`, `applied`, `skipped`, `unavailable`) and its one-line reason |
| `ms` | duration of the call |

Tool parameters never reach the file: the line carries the query text and what
came out of it, nothing a caller passed as an argument.

The journal follows the call history and has no switch of its own: it is written
only while the history is open. History, in turn, is opened at start without a
config key, so in practice the journal is always on; if the `stats/` directory
cannot be opened, a warning goes to the log and the set runs with neither
history nor journal. The journal has the same 30-day lifetime as day files:
rotation at start and every 24 hours deletes `queries-YYYY-MM-DD.jsonl` older
than the window (today and the previous 29 days stay), and skips files whose
name does not parse as a date. Each day file has a 64 MiB budget: once the
next line would exceed it, new lines are dropped and counted in
`stats.dropped`, a warning is logged once per day, and the search is not
delayed; after a restart the used bytes are read from the day file on disk. A
full write queue (1024 lines) drops the line and counts it in `stats.dropped`
the same way, and a write that fails is logged once per process and never
fails the call.

## skills

The set's own skills: the tree embedded in the binary is always served, and this
block controls the optional directory on disk. What a skill is and how a client
reads it — [skills.md](skills.md#data-directory).

```json
"skills": {"enabled": true, "dir": "skills"}
```

| field | default | meaning |
| --- | --- | --- |
| `enabled` | `true` | `false` serves only the embedded skills; the directory stays on disk, out of the list |
| `dir` | `skills` | a subdirectory of the set directory: relative and clean — not `.` or `..`, no `../`, no `\`; an absolute path is rejected on write (400) |

The directory is `<dataDir>/sets/<id>/<dir>`, next to the set's `servers.json`.
It is read at start and again on every reload, so an added or edited skill
appears without a restart of the set process; a data-dir skill that reuses an
embedded name replaces it. A missing directory means no data-dir skills, not an
error. The checks every skill must pass are in
[skills.md](skills.md#validation-and-limits).

The block lives in the set's registry entry and reaches `servers.json` on every
start and reload, so a panel restart does not turn the directory off. Editing
follows `search`: an absent field keeps the stored block, `null` removes it, an
object replaces it whole. The panel edits it on the set's **Skills** tab — the
inventory with an editor for data-dir skills and the **serve data-dir skills**
toggle; embedded skills stay read-only, and the files can still be changed on
disk.

## Tracing

Off by default: without the endpoint the process records nothing and opens no
connection, while still forwarding the client's `traceparent`.

| variable | meaning |
| --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP/HTTP endpoint, e.g. `http://127.0.0.1:4318`; its presence turns tracing on |
| `OTEL_SERVICE_NAME` | `service.name` of the resource, `mcprig` by default |
| `OTEL_RESOURCE_ATTRIBUTES` | standard `key=value,key=value` pairs; if the value does not parse, the default resource is used |
| `OTEL_EXPORTER_OTLP_HEADERS` | standard OTLP headers, e.g. a collector's authorization token |

The variables are read once at start; a change needs a restart. What is traced
and which attributes a span carries — [architecture.md](architecture.md#tracing).

## See also

- [install.md](install.md) — where the config and the state directory live.
- [architecture.md](architecture.md) — what a set does with this config at runtime.
- [meta-tools.md](meta-tools.md) — what the client sees once the set is up.
- [troubleshooting.md](troubleshooting.md) — a server that stays `healthy: false`.
