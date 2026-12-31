[← Docs index](index.md)
EN · [RU](../ru/cli.md)

This file lists every subcommand and flag with real examples and their output.

# CLI

`mcprig` has ten subcommands. Running it with no subcommand is the same as
`mcprig serve`; running it with flags only (`mcprig -config …`) is also
`serve`.

| command | purpose |
| --- | --- |
| `serve` | one set as an HTTP MCP endpoint |
| `stdio` | one set over stdin/stdout, spawned by the client |
| `auth` | authorize a server that asks for OAuth; prints the link, saves the token |
| `panel` | manager and web panel (registry, sets, keys, call tail) |
| `init` | print a client configuration fragment; writes nothing |
| `doctor` | one-pass health report: config, sets, keys, secrets, services, sandbox |
| `warm` | load a set's tool cache so the first client call is fast |
| `approve` | approve a tool descriptor or a downstream skill manifest that changed under quarantine |
| `status` | panel health and set state in the terminal |
| `logs` | tail of a set's or a server's log, with `-f` |

Exit codes: `0` after help, `2` for a command-line error (unknown subcommand,
extra positional argument, unknown client), `1` for a runtime error (config
missing, port busy, refused to start without auth) and for a `doctor` or
`warm` report with at least one problem.

## serve

```bash
mcprig serve --config ~/.config/mcprig/sets/demo/servers.json
```

| flag | default | meaning |
| --- | --- | --- |
| `-config` | `os.UserConfigDir()/mcprig/servers.json` (Linux `~/.config/mcprig/servers.json`, macOS `~/Library/Application Support/mcprig/servers.json`, Windows `%AppData%\mcprig\servers.json`) | set configuration |
| `-addr` | from `transport.host` and `transport.port`, else `127.0.0.1:9100` | listen address; overrides the config |
| `--version` | | print the build version and exit: a release build prints the release version without the leading `v` (`0.8.0`), the 0.7.0 builds carried a build suffix (`0.7.0-improved`), and a plain source build prints `dev` |

`-addr` changes only the listener; `transport.path` (default `/mcp`),
`authToken`, `allowAnonymous` and `allowedHosts` still come from the file.
On Unix a running `serve` rereads its config on `SIGHUP`; on Windows there is no
`SIGHUP` and a changed config applies on the next start.
Unless `transport.toolOutBase` is set, the host `-addr` names and the port
actually bound are the address the `/tool-out` truncation marker uses for a
set with a transport token; an open set keeps the file path with `?t=<token>`. An empty
`authToken` is a startup error unless `allowAnonymous` is true. A set the
panel created keeps its file in the state directory —
`$MCPRIG_DATA_DIR/sets/<id>/servers.json` — while
`~/.config/mcprig/sets/<set>/` is where the `mcprig-set@` systemd unit keeps
its own ([install.md](install.md#state-on-disk)).

Output goes to stderr:

```text
time=2026-11-09T00:10:09.939+03:00 level=INFO msg="прокси слушает" addr=127.0.0.1:9184 servers=2
```

`servers` counts usable entries: enabled and with no configuration error.

The listener comes up before any downstream is touched, and every enabled
server is warmed in the background right after it: the first client call after
that warm-up returns in milliseconds instead of waiting for eleven `npx`/`uvx`
servers to unpack. Reading a set listener's request body is bounded at 10 s;
SSE responses and long MCP calls are not cut by that deadline.
`MCPRIG_PPROF=127.0.0.1:6060` exposes `net/http/pprof` on
that address for any subcommand; unset by default, so nothing is exposed. Only a
loopback address (`127.0.0.1:6060`, `localhost:6060` or `[::1]:6060`) is
accepted: another host or an unparseable value logs a warning to stderr and no
profile server is started. The debug handlers are not registered on
`http.DefaultServeMux` (`/debug/pprof/*` is served only by the loopback pprof
listener).

### tool-out retention

`GET /tool-out/<name>` reads the dump and its `.owner` only as regular files
through the trusted root: a symlink or other non-regular file answers `404`, an
expired file keeps `410`. A truncated answer is saved under `<state dir>/tool-out/` — `MCPRIG_DATA_DIR`
when it is set, otherwise the state directory (`~/.local/state/mcprig` by
default), not `$TMPDIR`. `serve`, `stdio` and `panel` sweep that one directory at
startup and then every ten minutes, until the process exits — stdio uses the
base directory, not its own. The directory is created `0700` on first use; the
sweep does not follow symlinks and removes only the current user's regular
files.

| variable | default | meaning |
| --- | --- | --- |
| `MCPRIG_TOOLOUT_TTL` | `24h` | process default: files older than this are removed; `time.ParseDuration` syntax |
| `MCPRIG_TOOLOUT_MAX` | `256MiB` | process default: size cap of a tool-out directory; oldest files go first, `B`/`K`/`KiB`/`M`/`MiB`/`G`/`GiB` accepted |

A non-empty `transport.toolOutTtl` or `transport.toolOutMax` in `servers.json`
wins over these variables and is read once at startup; the panel writes both
from its own environment when it builds a set's file. A file younger than five
minutes is never evicted by size — a client may still be reading the path from
the truncation marker. A value that does not parse logs a warning and the
default is used. `mcprig doctor` shows the file count, the size and the age of
the oldest file.

## stdio

```bash
mcprig stdio --config ~/.config/mcprig/sets/demo/servers.json
```

| flag | default | meaning |
| --- | --- | --- |
| `-config` | same default as `serve` | set configuration |

There is no listener and no key: the client owns the process, and the
transport is the boundary. The proxy writes MCP messages to stdout and logs to
stderr. `transport` in the file is ignored. Calls are counted and written to
history like a set's own: `$MCPRIG_DATA_DIR/stdio/stats/` holds the same
`raw-YYYY-MM-DD.jsonl` (and `raw-YYYY-MM-DD.N.jsonl` segments), `day-*.json`
and `month-*.json` files, plus the
`queries-*.jsonl` journal of `search_tools` requests, so the period
breakdown can be read back; the client is always labelled `stdio`, since the
transport is the only client the process has. If the directory cannot be
opened, a warning goes to stderr and the proxy keeps serving. Downstream stdio
servers are opened with the `initialize` handshake
(protocol `2025-11-25`), which every server understands; HTTP downstreams keep
the modern `server/discover` handshake.

## auth

```bash
mcprig auth --set main swaggerhub
```

Prints the authorization link and waits for the redirect; it never starts a
browser, so the command works over SSH and from a machine without a graphical
session. The token is written to the set's `oauth.json` at `<data dir>/sets/<id>/oauth.json`,
where the set process reads it on its next start — restart the set in the panel
afterwards.

The receiver listens on loopback only (`127.0.0.1:8947` by default). Over SSH
the browser redirects to its own `127.0.0.1`, not the remote host's, so forward
the port first: `ssh -L 127.0.0.1:8947:127.0.0.1:8947 <host>`. If you change
`callbackPort` or `redirectUrl`, the forward must match. `redirectUrl` must be
`http://` on a loopback host (`127.0.0.1`, `localhost` or `::1`); any other
scheme or host is rejected when the set config loads.

| flag | default | meaning |
| --- | --- | --- |
| `-set` | | set name: config and token store come from its directory |
| `-config` | | `servers.json` instead of `-set`; the token then lands in the data dir of the calling process |
| `-timeout` | `6m` | how long the link may stay unused |

The positional argument is the server name. A server that needs no OAuth
connects and exits with a line saying so.

The panel does the same from a browser: **authorize** in the server row, the
link is drawn in a dialog and the code comes back to the panel address — see
[panel.md](panel.md#oauth). The CLI keeps a loopback receiver, which is what a
provider demanding `https` for any other address still accepts.

The interactive flow does not run inside a client request on purpose: a set's
health probe allows 15 s, while a person at a browser needs minutes. Without a
token the set reports the server unhealthy; `auth` is the way past it. The flow
always requests a refresh token: when the provider metadata lists
`offline_access`, the MCP SDK adds it to the requested scopes even if `scopes`
does not name it. Keycloak requires the user to have the `offline_access`
role/scope (see [configuration.md](configuration.md#oauth)).

## panel

```bash
MCPRIG_PASSWORD='change-me' mcprig panel
```

`-h` / `--help` prints the twenty-seven environment variables the panel reads,
one per line and in the same order as below, and exits `0`; any other argument is
a usage error and exits `2`. The panel takes no flags: everything is environment —
the twenty-four rows in the table, plus `MCPRIG_TOOLOUT_TTL` and
`MCPRIG_TOOLOUT_MAX` ([tool-out retention](#tool-out-retention)) and
`MCPRIG_PPROF` ([serve](#serve)).

| variable | default | meaning |
| --- | --- | --- |
| `MCPRIG_DATA_DIR` | `$XDG_STATE_HOME/mcprig`, else `~/.local/state/mcprig`; on Windows `%LocalAppData%\mcprig`; container images `/data` (`MCPRIG_DATA_DIR=/data` in `Dockerfile`) | whole state directory: registry, keys, OAuth tokens, logs and stats |
| `XDG_STATE_HOME` | `~/.local/state` | base of the state directory; `MCPRIG_DATA_DIR` overrides it |
| `MCPRIG_CLI` | the running executable | binary spawned for each set (`serve --config …`) |
| `MCPRIG_SEED_FILE` | empty | JSON with `servers[]` and `sets[]`; used only when the registry is empty; new keys are generated for closed sets. A literal absolute `skillsDir` of a seeded server must exist, or the start is refused with a seed error |
| `MCPRIG_HOST` | `127.0.0.1` | panel listen address |
| `MCPRIG_PORT` | `9091` | panel port; a non-numeric value or one outside 1..65535 logs a warning and falls back to `9091` |
| `MCPRIG_PUBLIC_URL` | empty | public address of the panel, `http(s)://host[:port][/prefix]`; when set it is the only source of the OAuth redirect and of the `Secure` cookie decision. Validated at startup: scheme, host, no query/fragment, no trailing `/` |
| `MCPRIG_BIND_IP` | `0.0.0.0` | `transport.host` written into every set's `servers.json` |
| `MCPRIG_PASSWORD` | empty | panel password |
| `MCPRIG_PASSWORD_HASH` | empty | `scrypt$N$r$p$salt$hash`; when set, the plain password is ignored |
| `MCPRIG_USER` | `admin` | login name |
| `MCPRIG_AUTH` | empty | `off` disables panel auth |
| `MCPRIG_TLS_CERT` | empty | certificate for the panel listener; set together with `MCPRIG_TLS_KEY` — one without the other refuses to start, and an unreadable file fails startup |
| `MCPRIG_TLS_KEY` | empty | private key for the panel listener |
| `MCPRIG_PROXY_SECRET` | empty | shared secret for proxy auth; a value shorter than 32 characters logs a warning. Wrong non-empty attempts are limited to 10 per minute per client IP: for this limiter `X-Forwarded-For` is used only when the socket peer is explicitly listed in `MCPRIG_TRUSTED_PROXIES` (loopback alone is not trusted; an unlisted peer's header is ignored and its failures share the socket bucket); with a listed peer the header is walked right to left, trusted proxy addresses are skipped and the first untrusted address is the client (an empty or all-trusted chain falls back to the socket peer). Once the window is full, any request with the header from that key gets `429` with `Retry-After` until the window ends even with a valid secret, while other clients are unaffected; the login limit and client IP keep their loopback-or-trusted rule (see [panel.md](panel.md#access)) |
| `MCPRIG_TRUSTED_PROXIES` | loopback | comma-separated IPs or CIDRs whose `X-Forwarded-*` are believed; an entry that is neither stops the panel at startup |
| `MCPRIG_USER_HEADER` | `Remote-User` | header carrying the user name from a trusted proxy |
| `MCPRIG_ALLOWED_HOSTS` | loopback only | comma-separated `Host` allowlist |
| `BAO_ADDR` | empty | OpenBao address for set secrets; empty leaves secrets in the local env file only |
| `OPENBAO_ADDR` | empty | same as `BAO_ADDR`, used when that one is empty |
| `BAO_TOKEN` | empty | OpenBao token; without it and `BAO_ADDR` secrets stay local |
| `OPENBAO_TOKEN` | empty | same as `BAO_TOKEN`, used when that one is empty |
| `BAO_MOUNT` | `secret` | KV v2 mount inside OpenBao |
| `BAO_PREFIX` | `mcp` | path prefix inside that mount |

Setting `MCPRIG_PROXY_SECRET` is what makes `X-Forwarded-*` trusted, and only
from a peer the panel believes: loopback, or an address in
`MCPRIG_TRUSTED_PROXIES`. A request from any other peer is treated as if the
headers were absent — no public name, no `https`, no client address for the login
limit. For the login limit and the client address, `X-Forwarded-For` is walked
right to left skipping loopback and trusted proxy addresses: the first untrusted
entry is the client, an empty or all-trusted chain falls back to the socket
peer, and a full window for one client does not block others behind the same
proxy. The proxy-secret limiter is stricter: it trusts `X-Forwarded-For` only
when the socket peer is explicitly listed in `MCPRIG_TRUSTED_PROXIES`; a
loopback peer outside the list has its header ignored and all its failures
share the socket bucket. Trusting a proxy on another host therefore takes both
the secret and its address, and a mismatch shows up as `403` on the origin check
with the proxy serving the panel correctly. List the proxy alone (a `/32` where
you can), list every proxy hop in `MCPRIG_TRUSTED_PROXIES` (or keep the hops on
loopback for header trust; the limiter still needs the socket peer listed), and
keep the panel port unreachable for everyone else. Make the proxy append or
overwrite `X-Forwarded-For` (a pass-through value lets a client choose the
proxy-secret limiter key) and strip any client `x-mcp-proxy-secret`: anyone who
reaches the panel from a trusted address controls those headers.
With an `http` panel behind the secret, browser writes are rejected because the
request counts as `https`; set `MCPRIG_PUBLIC_URL=https://…` to match.

Auth modes are derived from what is set:

| password | proxy secret | `MCPRIG_AUTH` | mode |
| --- | --- | --- | --- |
| any | any | `off` | none |
| yes | no | | password |
| no | yes | | proxy |
| yes | yes | | proxy + password |

`MCPRIG_AUTH=off` wins over a configured password or proxy secret (mode none),
while a proxy secret still enables trusted `X-Forwarded-*` headers. With none of
them the panel refuses to start:
`API открыт: задайте MCPRIG_PASSWORD или MCPRIG_AUTH=off`.

`MCPRIG_BIND_IP=0.0.0.0` is the default for the **set** listeners, not for the
panel. Sets are protected by their bearer keys; the panel itself still binds
loopback unless `MCPRIG_HOST` says otherwise.

```text
2026/11/09 00:05:27 WARN менеджер: MCPRIG_ALLOWED_HOSTS пуст — принимаются только loopback-хосты
2026/11/09 00:05:27 WARN панель без пароля (MCPRIG_AUTH=off): доступна всем, кто дотянется до порта; задайте MCPRIG_PASSWORD
2026/11/09 00:05:27 INFO менеджер запущен addr=127.0.0.1:9080 scheme=http publicUrl= data=/var/lib/mcprig auth=none
```

`MCPRIG_PUBLIC_URL` is the address the panel is reached at from outside. It is
the only source of the OAuth redirect (`<publicUrl>/oauth/callback`, the path
prefix kept) and decides that the session cookie is `Secure`; without it the
panel builds the redirect from `MCPRIG_HOST` and `MCPRIG_PORT` — with `https`
when the panel serves TLS itself, otherwise `http` — bracketing an IPv6 literal,
replacing a wildcard host (`0.0.0.0`, `::`) with the LAN IPv4 address, and
keeping a loopback host (`127.0.0.1`, `::1`, `localhost`) on loopback. A value
that does not parse, has no host, carries a query or fragment, or ends with `/`
stops the panel at startup.

With `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` the panel serves https itself; the
session cookie is `Secure` whenever the public address is `https` or the panel
has its own certificate, even though a TLS reverse proxy hands the process plain
http, and the built OAuth redirect uses `https`. A cert without a key or a key
without a cert refuses to start. `X-Forwarded-Proto` and `X-Forwarded-Host` are trusted only when
`MCPRIG_PROXY_SECRET` is set **and** the peer is loopback or listed in
`MCPRIG_TRUSTED_PROXIES` — otherwise they are ignored: they neither mark a
request `https` nor name the panel for the Host and Origin checks, and the OAuth
redirect never depends on them.

A second panel on the same data directory refuses to start because of
`manager.pid`: the lock is taken before `registry.json` is opened, so the second
process exits without touching the registry, and a clean shutdown releases it.
The lock is an exclusive `flock` on Unix and `LockFileEx` on Windows (a
non-blocking conflict becomes `ErrLocked`); on Windows the mandatory lock may
make the recorded pid unreadable, and the refusal still names the data
directory.

## doctor

```bash
MCPRIG_DATA_DIR=~/.local/state/mcprig MCPRIG_PORT=9091 mcprig doctor
```

One pass over what otherwise means reading panel logs. No running panel is
required: file checks work on their own, and a dead listener is reported as a
problem rather than a crash. The panel password is read from
`~/.config/mcprig/panel.env` first and from the older `env` file second; quotes,
`export` and comments are understood.

| flag | default | meaning |
| --- | --- | --- |
| `-config` | `os.UserConfigDir()/mcprig/servers.json` | client configuration; when absent, servers are counted from the registry |
| `-json` | | machine-readable report with the same sections |

Five sections: configuration (path, server count, enabled, usable); sets (id, port,
autostart, listener, `/healthz` status); keys (count and the active key's
8-character `keyPrefix`); `${VAR}` secrets (names only, with the source —
OpenBao, `env.json` or the environment — never values); services (foreign
listeners in `9100–9199`, `sets/*/oauth.json` readability, format and size, `tool-out/` size, panel
`/healthz`, and the effective OAuth redirect). A legacy registry record carrying only `token` is shown as the active `legacy` key under the same normalization `registry.Open` applies, without rewriting the registry. Every `sets/*/oauth.json` is validated by the same readability and JSON-format rules as startup (`{` or an unreadable file is a problem; a missing file is normal), without creating or chmodding files and without printing values; a corrupt file reports only its path/kind and the safe category `неверный формат JSON`, never the raw decoder message or a value from the file. The version and binary path line is printed above the first
heading. The sandbox is a line inside the services section: it runs `bwrap`
with a user namespace and reports `песочница: bwrap запускается, userns
разрешён`; bwrap or userns missing is a problem (exit 1) only when an enabled
server requires fail-closed isolation (`onUnavailable=deny`, the default), while
disabled servers or enabled servers with `onUnavailable=warn`/`allow` give a
`предупреждение: песочница: …` warning and exit 0. An enabled server with a configuration error
(for example stdio without `command`) is a problem, and unusable enabled entries
are counted separately (`пригодных N`); without `-config`, enabled registry
entries are checked the same way. The sandbox check looks at the effective
servers of the selected source: config servers, otherwise registry servers.

Exit code: `0` when every line is `ok`, `1` otherwise; the last line is
`итог: N проблем`. Set listeners are dialled through `MCPRIG_BIND_IP` (a
wildcard resolves to loopback); the panel address comes from `MCPRIG_HOST` and
`MCPRIG_PORT`. The same section prints the effective OAuth redirect built from
`MCPRIG_PUBLIC_URL` (or the panel address): no host, port `0` or a loopback host
behind `https` is a problem, because an identity provider cannot send the code
there. `doctor` reads `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` and prints the
redirect with `https` when both are set (and `MCPRIG_PUBLIC_URL` is unset);
when only one is set it reports an explicit problem naming the missing variable,
because the panel refuses to start without the pair. With the pair it loads the
certificate and key, reports a missing, mismatched or invalid pair as a problem,
and probes the panel over `https` trusting that certificate with verification
enabled; it dials the local panel (`MCPRIG_HOST`, wildcard/empty -> loopback),
pins `RootCAs` to that pair, never sets `InsecureSkipVerify` (TLS >= 1.2) and
verifies one of two configured identities: the local dial identity
(`MCPRIG_HOST` when not wildcard, otherwise the loopback address) or, when
`MCPRIG_PUBLIC_URL` is `https`, its hostname. The leaf certificate in
`MCPRIG_TLS_CERT` must cover one of them, with local preferred; both a DNS-only
public SAN certificate and a local `127.0.0.1` SAN certificate behind a TLS
proxy with a separate public certificate pass, while an untrusted, foreign or
wrong-name certificate is a problem, and set listeners stay HTTP.

An install that has not been made yet is not a fault: when neither the client
config nor the registry exists, `doctor` prints one line — `установка пуста:
конфиг … и реестр … не созданы, запустите mcprig init` — then `итог: 0 проблем`
and exit code `0`. A registry that is there but does not parse is still a
problem (exit `1`). Under `-json` the empty sections are `[]`, not `null`, so a
consumer does not have to tell "nothing yet" from "not read".

With `MCPRIG_AUTH=off`, the services section adds a warning line —
`предупреждение: панель без пароля …` — even when `MCPRIG_PASSWORD` or
`MCPRIG_PASSWORD_HASH` is set, because `MCPRIG_AUTH=off` takes precedence and
the panel runs open (the hint then says to remove it); an open panel is reachable
by anyone who gets to the port, it counts as a warning, not a problem, so the
exit code stays `0`.

```text
mcprig doctor, версия dev (/usr/local/bin/mcprig)

[конфиг]
ok: конфиг /home/user/.config/mcprig/servers.json: 11 серверов, 11 включено, пригодных 11

[наборы]
ok: example: порт 9101, слушает, autostart, /healthz 200

[ключи]
ok: example: 3 ключа, активный eef8bf86

[секреты]
ok: CONTEXT7_API_KEY: окружение

[служебные]
ok: чужие порты в диапазоне 9100–9199: 9119 (выдача портов их пропускает)
ok: sets/*/oauth.json нет
ok: tool-out нет
ok: панель 127.0.0.1:9091: /healthz 200
ok: redirect OAuth: http://127.0.0.1:9091/oauth/callback

итог: 0 проблем
```

## warm

```bash
mcprig warm --set example
printf '%s' "$MCPRIG_PASSWORD" | mcprig warm --all --panel http://127.0.0.1:9091 --password-file -
mcprig warm --config ~/.config/mcprig/sets/demo/servers.json
```

`warm` loads the set's tool cache: `list_servers`, then one `list_commands`
without `refresh` (that flag would clear the cache instead). A client call right
after returns in milliseconds instead of waiting for every downstream to
unpack. The path is the client's: an HTTP MCP request to the set, or, with
`-config`, `internal/mcpserver` in-process with no network at all.

| flag | default | meaning |
| --- | --- | --- |
| `-url` | empty: the set endpoint comes from the panel `/api/sets` | direct set endpoint (`http://127.0.0.1:9101/mcp`), no panel needed |
| `-panel` | `MCPRIG_PANEL_URL`, else `http://127.0.0.1:$MCPRIG_PORT` | panel address: the set's port for `-set`, every set for `-all` |
| `-set` | `main` | set name: token file and report line |
| `-all` | | every set listed by the panel; one line per set |
| `-timeout` | `2m` | budget for one set |
| `-token` | empty | bearer key (visible in `ps`; prefer `-token-file`) |
| `-token-file` | empty | file with the bearer key |
| `-config` | empty | local `servers.json`: in-process warm, no network |
| `-json` | | the same lines as an array of `{set, tools, ms, error}` |
| `-password` | `MCPRIG_PASSWORD` | panel password for `-all` and for resolving a set's port by name (legacy: warns on stderr because it is visible in `ps`; prefer `-password-file` or the environment) |
| `-password-file` | empty | file with the panel password, or `-` for stdin; surrounding whitespace is trimmed; cannot be combined with `-password` |
| `-secret` | `MCPRIG_PROXY_SECRET` | panel proxy secret for `-all` (legacy: warns on stderr; prefer `-secret-file` or the environment) |
| `-secret-file` | empty | file with the proxy secret, or `-` for stdin; surrounding whitespace is trimmed; cannot be combined with `-secret` |
| `-user` | `admin` | panel login name |

`-password-file` and `-secret-file` are mutually exclusive with
`-password`/`-secret`, and both cannot read stdin (`-`) at once (usage error,
exit `2`). `MCPRIG_PASSWORD` and `MCPRIG_PROXY_SECRET` remain the fallback only
when neither flag is given: an explicitly given file wins even when it is empty
and does not fall back to the environment. `approve`, `status` and `logs` take
the same credential flags.

Key precedence: `-token`, `-token-file`, `MCPRIG_TOKEN`, then
`~/.config/mcprig/<set>.token`; with none of them a set resolved through the
panel (`-set`/`-all`) fails and points to `mcprig init`, while a direct `--url`
tries an anonymous connection so an open set warms without a key; a closed set
answers `HTTP 401` and the error names the flags, `MCPRIG_TOKEN`, the token-file
path and `mcprig init`. An explicitly given unreadable `-token-file` is an error
before connecting.

```text
example: 421 инструмент, 5.6 мс
итог: 1 набор, 421 инструмент, 5.6 мс
```

`-json` prints the same rows:

```json
[
  {
    "set": "example",
    "tools": 421,
    "ms": 5.6
  }
]
```

Exit code: `0` when every set warmed, `1` when any set failed (panel
unreachable, missing key, timeout); the failing line carries the reason.
`deploy/mcprig-warm.timer` repeats this every ten minutes — see
`deploy/README.md`.

## approve

```bash
mcprig approve --set main serena/find_symbol
mcprig approve --set main serena/find_symbol gitea/create_pull_request
mcprig approve --set main --all
mcprig approve --set main --skill sk-a/shared
mcprig approve --set main --skill --all
```

A tool whose descriptor changed after it was approved is quarantined: the proxy
refuses its calls until a person approves the new descriptor
([meta-tools.md](meta-tools.md#descriptor-quarantine)). The refusal names this
command. The first appearance of a tool is approved automatically, so `approve`
only ever deals with a genuine change.

With `--skill` the same command approves the changed manifest of a downstream
skill ([skills.md](skills.md#quarantine-and-approval)): each target is
`server/skill`, and `--all` takes every changed skill of the set. Without the
flag the command only ever approves tools; the two kinds share one route shape,
`/api/sets/<id>/skills/approve` in place of `/api/sets/<id>/tools/approve`.

Skill approval through `POST /api/sets/<id>/skills/approve` applies the reload
synchronously: the panel waits for the running set to confirm it within its
10 s total budget (the 3 s reload budget plus 7 s for the set lock and the
configuration writes; a cancelled wait does not start a new reload after
returning, while a reload that had already acquired the set lock and passed its
context check may finish). The response carries `"approved"` with the approved keys
and, when the set did not confirm the reload, `"reloadError"` with the cause
and a reload hint; the record stays written in `skills.lock.json`. `mcprig
approve --skill` reports that refusal as an error and exits `1` —
`панель <base>: /api/sets/<id>/skills/approve: одобрение записано, но набор не
применил перезагрузку: <reloadError>` — instead of printing a false success.
The `/skills/approve` request alone uses a 30 s HTTP client timeout (the
server may spend its reload budget and wait on the set lock; tool approval
keeps the default 10 s client), and a repeated approve of an already approved
skill gets the panel's `409` (`панель <base> не приняла
/api/sets/<id>/skills/approve: HTTP 409`, with the panel's `нечего одобрять: …`
body on stderr) and exits `1`; `--all` with nothing changed is `200` with an
empty `approved` and prints `набор <set>: одобрять нечего — все скиллы
совпадают с одобренными`, exiting `0`.

The panel owns the record: the command reads and writes it through the panel
API, the same routes the **Tools** drawer uses. `--all` takes every tool that
is currently changed; without it each argument is one `server/tool` (one
`server/skill` with `--skill`).

| flag | default | meaning |
| --- | --- | --- |
| `-set` | `main` | set name |
| `-all` | | approve every changed tool of the set; with `-skill`, every changed skill |
| `-skill` | | approve downstream skill manifests: targets are `server/skill`, the record goes to `/api/sets/<id>/skills/approve` |
| `-panel` | `MCPRIG_PANEL_URL`, else `http://127.0.0.1:$MCPRIG_PORT` | panel address |
| `-password` | `MCPRIG_PASSWORD` | panel password (legacy: warns on stderr; prefer `-password-file` or the environment) |
| `-password-file` | empty | file with the panel password, or `-` for stdin; mutually exclusive with `-password` |
| `-secret` | `MCPRIG_PROXY_SECRET` | panel proxy secret (legacy: warns on stderr; prefer `-secret-file` or the environment) |
| `-secret-file` | empty | file with the proxy secret, or `-` for stdin; mutually exclusive with `-secret` |
| `-user` | `admin` | panel login name |

`-password-file`/`-secret-file` follow the rules in [warm](#warm): file or `-`
for stdin, trimmed edges, mutually exclusive with the legacy flags, both `-`
refused, and an explicit empty file does not fall back to the environment.

```text
набор main: одобрен serena/find_symbol
```

`--all` lists what it approved:

```text
набор main: одобрено 2
  gitea/create_pull_request
  serena/replace_symbol_body
```

A tool that did not change is refused by the panel — `нечего одобрять:
serena/find_symbol не менялся или неизвестен` — and the command exits `1`.

The panel writes the record with `approvedBy: "panel"`: the drawer and this
command are one client of one API, and the CLI has no identity of its own.
Exit code: `0` when everything asked for was approved — `--all` with nothing
changed is also `0`; `1` when the panel refused a tool or skill (unchanged or
unknown) or the request failed; `2` on a command-line error (both `--all` and a
list, or neither).

## status

```bash
mcprig status
mcprig status --panel http://127.0.0.1:9091 --json
mcprig status --set example
```

One shot of what the panel shows: `/healthz` (public, so a dead panel is an
error naming the address rather than a stack trace) and `/api/state` (every set
with its port, state, key and runtime error). The tool count and the last call
time come from `/api/calls`: `—` means the set is stopped, and a failed calls
request is best-effort — it never fails the command, but it is not shown as
zero: the JSON row carries `usageError` and the table prints `—` for tools and
`ошибка: <reason>` for the last call. `/api/calls` answering HTTP `200` with
`unreachable` or `errors` is treated the same way (`/api/calls: набор <id>
недоступен` or `/api/calls: <errors>`), never zero tools; an empty journal is
not an error.

| flag | default | meaning |
| --- | --- | --- |
| `-panel` | `MCPRIG_PANEL_URL`, else `http://127.0.0.1:$MCPRIG_PORT` | panel address |
| `-set` | empty: every set | one set, by id |
| `-json` | | `{panel, health, sets: [{id, name, state, port, tools, key, lastCall, usageError, error}]}` |
| `-timeout` | `10s` | budget for the whole report |
| `-password` | `MCPRIG_PASSWORD` | panel password, kept out of the output (legacy: warns on stderr; prefer `-password-file` or the environment) |
| `-password-file` | empty | file with the panel password, or `-` for stdin; mutually exclusive with `-password` |
| `-secret` | `MCPRIG_PROXY_SECRET` | reverse-proxy secret (legacy: warns on stderr; prefer `-secret-file` or the environment) |
| `-secret-file` | empty | file with the proxy secret, or `-` for stdin; mutually exclusive with `-secret` |
| `-user` | `admin` | panel login name |

`-password-file`/`-secret-file` follow the rules in [warm](#warm): file or `-`
for stdin, trimmed edges, mutually exclusive with the legacy flags, both `-`
refused, and an explicit empty file does not fall back to the environment.

```text
mcprig status, панель http://127.0.0.1:9091
здоровье: ok

набор    состояние   порт  инструментов  ключ  последний вызов
example  запущен     9101  12            есть  2026-11-15 13:00:11
lab      остановлен  9102  —             нет   —

итог: 2 набора
```

Exit code: `0` when the panel answered; `1` otherwise (unreachable, `401` — add
`-password-file`, `-secret-file` or the environment, unknown `-set`).

## logs

```bash
mcprig logs --set example
mcprig logs --set example --server context7 -n 50
mcprig logs --set example -f --json
```

`logs` reads `/api/sets/<id>/logs`, or `/api/sets/<id>/servers/<name>/logs` with
`-server`, passing the same `lines` parameter the panel uses. With `-f` it polls
once a second and prints only lines it has not printed yet; Ctrl-C exits with
code `0`. A repeating log is the one exception: when the whole answer is a tail
of the previous one and is not identical to it, `logs` prints the answer again
instead of staying silent — the panel tail carries no cursor.
`-json` prints one object per line: `{"set","server","line","ts"}` when
the panel returns structured lines, `{"line":"…"}` while it returns plain
strings.

| flag | default | meaning |
| --- | --- | --- |
| `-panel` | `MCPRIG_PANEL_URL`, else `http://127.0.0.1:$MCPRIG_PORT` | panel address |
| `-set` | required | set whose log is read |
| `-server` | empty: the whole set | one server's log |
| `-n` | `200` | how many last lines to take |
| `-f` | | follow: poll once a second, print only new lines |
| `-json` | | one object per line |
| `-password` | `MCPRIG_PASSWORD` | panel password, kept out of the output (legacy: warns on stderr; prefer `-password-file` or the environment) |
| `-password-file` | empty | file with the panel password, or `-` for stdin; mutually exclusive with `-password` |
| `-secret` | `MCPRIG_PROXY_SECRET` | reverse-proxy secret (legacy: warns on stderr; prefer `-secret-file` or the environment) |
| `-secret-file` | empty | file with the proxy secret, or `-` for stdin; mutually exclusive with `-secret` |
| `-user` | `admin` | panel login name |

`-password-file`/`-secret-file` follow the rules in [warm](#warm): file or `-`
for stdin, trimmed edges, mutually exclusive with the legacy flags, both `-`
refused, and an explicit empty file does not fall back to the environment.

Exit code: `0` at EOF and on Ctrl-C, `1` when the panel refuses (unknown set or
server, `401`, unreachable) or writing to stdout fails (for example ENOSPC or a
closed pipe).

## init

`init` prints a fragment for the client's own configuration file. It never
edits that file.

```bash
mcprig init --client opencode --set demo --config ~/.config/mcprig/sets/demo/servers.json
```

| flag | default | meaning |
| --- | --- | --- |
| `-client` | `opencode` | one of `opencode`, `claude`, `codex` |
| `-set` | `demo` | set name used in the generated server name (`mcprig-<set>`) |
| `-remote` | empty | set URL, e.g. `http://127.0.0.1:9100/mcp`; empty means stdio |
| `-key` | empty | bearer token for `--remote`; `-` reads stdin |
| `-key-file` | empty | file holding the bearer token; preferred over `-key`, whose value is visible in `ps` and shell history |
| `-binary` | `mcprig` | binary path for stdio mode |
| `-config` | empty | `servers.json` path for stdio mode (required) |

`-set` is normalized like a set id: trimmed and lower-cased, then accepted only
as lowercase latin letters, digits, `-` and `_` starting with a letter or digit,
at most 64 characters. Any other name is a usage error, exit code `2`, and
nothing is printed.

Key precedence: `-key-file`, then `-key` (`-` means stdin), then `MCPRIG_KEY`.

### stdio output

```bash
mcprig init --client opencode --set demo --config /tmp/demo/servers.json
```

```json
{
  "mcp": {
    "servers": {
      "mcprig-demo": {
        "command": [
          "mcprig",
          "stdio",
          "--config",
          "/tmp/demo/servers.json"
        ],
        "enabled": true,
        "type": "local"
      }
    }
  }
}
```

```bash
mcprig init --client claude --set demo --config /tmp/demo/servers.json
```

```json
{
  "mcpServers": {
    "mcprig-demo": {
      "args": [
        "stdio",
        "--config",
        "/tmp/demo/servers.json"
      ],
      "command": "mcprig"
    }
  }
}
```

```bash
mcprig init --client codex --set demo --config /tmp/demo/servers.json
```

```toml
[mcp_servers.mcprig-demo]
command = "mcprig"
args = ["stdio", "--config", "/tmp/demo/servers.json"]
```

### remote output

```bash
mcprig init --client opencode --set demo --remote http://127.0.0.1:9100/mcp --key-file ./demo.key
```

```json
{
  "mcp": {
    "servers": {
      "mcprig-demo": {
        "enabled": true,
        "headers": {
          "Authorization": "Bearer <token>"
        },
        "type": "remote",
        "url": "http://127.0.0.1:9100/mcp"
      }
    }
  }
}
```

For `claude` the root object is `mcpServers` and `type` is `http`; for `codex`
the fragment is a `[mcp_servers.<name>]` table with `url` and
`http_headers = { Authorization = "…" }`.

### errors

| input | exit | message |
| --- | --- | --- |
| `--key` without `--remote` | 2 | `--key и --key-file нужны только с --remote: в stdio-режиме ключ не требуется` |
| `--remote` without a key | 2 | `для --remote нужен ключ: --key, --key-file, --key - или MCPRIG_KEY` |
| stdio without `--config` | 2 | `для stdio-режима нужен --config (путь к servers.json набора)` |
| unknown client | 2 | `неизвестный клиент "nope"; доступны: opencode, claude, codex` |
| key file missing | 1 | `ключ: open /nope: no such file or directory` |

CLI help, diagnostics and log lines are Russian in this build; the document
translates their meaning, not the strings.

## See also

- [install.md](install.md) — the systemd units that run `panel` and `serve`.
- [configuration.md](configuration.md) — the file `-config` points at.
- [panel.md](panel.md) — the UI `mcprig panel` serves, and its access modes.
- [troubleshooting.md](troubleshooting.md) — reading `mcprig doctor` output.
