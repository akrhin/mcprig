[← Docs index](index.md)
EN · [RU](../ru/troubleshooting.md)

# Troubleshooting

Ten failures that really happened, in the shape symptom → cause → what to do.
Nothing here is hypothetical; each entry ends in the page that has the details.

## 1. The set does not start: the port is taken

**Symptom.** The panel shows the set as stopped, or `POST …/start` answers
`порт 9100 занят другим процессом` / `порт 9100 занят набором other`.

**Cause.** Ports 9100–9199 are shared by sets and other services on the host;
the test suites take 9200–9299 by default (`MCPRIG_TEST_PORT_BASE`) and do not
compete with live sets. The busy check listens on `0.0.0.0`, the address a set binds, so a
listener on any single host address counts too. The allocator skips ports a
foreign listener already holds, but an explicit `port` in the config is checked
and refused.

**What to do.** Let the allocator pick a port, or take a free one.
`mcprig doctor` lists foreign listeners in that range — they are skipped on
purpose. Tests and sets must never run in parallel in one range: `go test …
-p 1`. A listener left by a set of a panel that died is stopped by hand: the
panel does not kill a foreign process.

## 2. One server is dead, the rest of the set works

**Symptom.** `list_servers` returns `healthy: false` with an error text, and
`serve` starts with `servers=N` one lower.

**Cause.** A broken entry is soft-failed on purpose so one typo never bricks the
set. Typical texts: `не удалось определить тип: ни url, ни command`,
`stdio не может иметь url`, `cwd допустим только для stdio`,
`неизвестные поля: …`.

**What to do.** Fix that one entry — the text names the field. A missing server
`name` or invalid JSON is the exception: it fails the whole load.

## 3. `context deadline exceeded` on a server built with the Python SDK

**Symptom.** A stdio server times out during `initialize` while the same command
answers by hand in under a second.

**Cause.** go-sdk opens a session with `server/discover` (SEP-2575); a server on
Python `mcp` 1.9.0 has no such method, rejects the request and dies without
answering — the proxy only sees its own 15-second deadline. Fixed in v0.3.2:
stdio sessions go through `initialize` with revision `2025-11-25`, HTTP still
uses `server/discover`.

**What to do.** Upgrade. On an older build there is no setting that helps.

## 4. The client connects but sees no tools

**Symptom.** The client's tool list is empty, or every request comes back `401`.

**Cause.** A set is closed by default: it wants a bearer key, and
`allowAnonymous: false` is the default. The reverse mistake also bites: an
*open* set still rejects any `Authorization` header it is given, because it has
no token to compare against.

**What to do.** Take the fragment `mcprig init --client … --set <id>` prints and
the key that sits next to it; for an open set, remove the header rather than
invent one.

## 5. `invoke_command` answers «лишние ключи»

**Symptom.** A call fails with an unknown-tool or extra-keys error although the
tool exists.

**Cause.** The tool name goes into `command_name` (or its alias `command`). The
arguments of the downstream tool go inside `parameters`; putting them at the top
level is exactly what the extra-keys error reports. `command`/`args` as fields
of a server entry belong to `servers.json`, not to the call.

**What to do.** `{"server": "…", "command_name": "…", "parameters": {…}}`.
`describe_commands` shows the parameter schema.

## 6. OAuth: the callback port is busy

**Symptom.** `oauth: занять порт 127.0.0.1:8947 для приёма кода: … (занят?
смените callbackPort в настройках)`.

**Cause.** The loopback receiver takes 8947 by default, and two sets
authenticating at the same moment, or anything else on that port, collide.

**What to do.** Give the set its own `oauth.callbackPort`. Tokens are stored
under the set's data directory and survive a restart, so the browser is needed
once, not on every start.

**Symptom, second half.** A server that wants OAuth stays `healthy: false`, the
log carries `требуется авторизация MCP-сервера` with the authorization URL's
scheme, host and path (query and `state` are not logged; the link is shown in
the panel dialog or printed by `mcprig auth`), or the upstream answers `401`.

**What to do.** Press **authorize** in the row of that server in the registry
list: the panel shows the link, accepts the redirect on `/oauth/callback` and
restarts the set once the token is saved. From a terminal the same flow is
`mcprig auth --set <set> <server>`. If dynamic registration answers
`invalid_redirect_uri`, the authorization server refuses the plain `http`
address of the panel and needs TLS in front of it: set `MCPRIG_TLS_CERT` and
`MCPRIG_TLS_KEY` (the callback then uses `https`, and `mcprig doctor` reports a
missing half of the pair) or put a reverse proxy in front and set
`MCPRIG_PUBLIC_URL=https://…`; the loopback variant of the CLI is the way out
until then. A `403`
before that is not OAuth but egress — the process cannot reach the server, so
give it `HTTPS_PROXY`; the link will not help until the request gets through.

## 7. The sandbox refuses to start a server

**Symptom.** `sandbox unavailable: …`, or the server fails with `sandbox: путь
"…" не существует`, and inside a container bwrap prints
`Can't mount proc on /proc: Operation not permitted`.

**Cause.** bubblewrap needs unprivileged user namespaces. Docker's default
seccomp profile denies them; a rootless daemon denies more than seccomp does.
`bwrap` exists only on Linux: on macOS and Windows the sandbox is unavailable,
so a server that asks for it follows `onUnavailable` (fail-closed `deny` is the
default).

**What to do.** Start the container with `--security-opt seccomp=unconfined`;
on a rootless daemon only `--privileged` was measured to work. For a server you
do not tag `untrusted`, `onUnavailable: warn` runs it unconfined with a warning
in the set log. On macOS and Windows the same policy applies, and a server
tagged `untrusted` cannot run there.

## 8. `npx` or `uvx` is missing in the container

**Symptom.** `npx: executable file not found in $PATH`, or a server dies right
after start; also `prlimit не найден в PATH`.

**Cause.** The `slim` image carries the binary, CA roots, `bwrap` and `prlimit`
— no node, no uv. `prlimit` must exist in `PATH` because the sandbox mounts it
by absolute path.

**What to do.** Use the `full` image for `npx`/`uvx` servers. Both images ship
`util-linux`; on a build of your own, install it.

## 9. The panel answers 403, or is unreachable from another machine

**Symptom.** Writes fail with `403 "не хватает заголовка Origin"`; after a reverse
proxy an `https` Origin is rejected; or the panel refuses connections from the
LAN.

**Cause.** Three separate rules: a cookie-authenticated write must carry
`Origin` (browsers send it, scripts often do not); `Origin` is compared in full
— scheme, host and port — so behind TLS the request looks like plain http
unless the proxy says otherwise; and `MCPRIG_HOST` unset means loopback only.

**What to do.** Send `Origin`; set `X-Forwarded-Proto: https` (and
`X-Forwarded-Host`, plus `X-Forwarded-Port` when the public port differs) in the
proxy; bind `MCPRIG_HOST` and list the host in `MCPRIG_ALLOWED_HOSTS` — the list
names the panel itself, not the sources allowed to call it. There is no
built-in TLS: keep the panel behind a proxy.

## 10. The answer came back cut

**Symptom.** The result ends with `[обрезано: 32672 из 149873 байт, ...]` — for
a local client, for example, `[обрезано: 32672 из 149873 байт, URL:
Authorization: Bearer <ключ набора> + ?t=<токен t>, локальный файл —
/home/user/.local/state/mcprig/sets/main/tool-out/1f3c9a2b7d4e5f60.txt, полный
ответ —
http://192.0.2.10:9220/tool-out/main/1f3c9a2b7d4e5f60?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d]`;
a remote HTTP client sees `…, URL: Authorization: Bearer <ключ набора> +
?t=<токен t>, полный ответ — <URL>]` (or `полный ответ недоступен удалённому
клиенту` for an open set with no URL). A structured cut carries its metadata in
`_mcprig_truncated` inside `StructuredContent` (`original_bytes`,
`returned_items`, `total_items`, `ref`, and `local_path` for a local client); a
structured answer that does not fit its skeleton falls back to text
(`StructuredContent: nil`) with the `[обрезано: …]` marker and the full compact
JSON (or full raw dump for a mixed result) in the spill file. Every spill —
text, mixed fallback and raw fallback for non-text content — also carries one
machine-readable pointer in `_meta["mcprig/tool-out"]`: `original_bytes`,
`kept_bytes`, `local_path` for local clients only, `ref` when reachable, and for
an HTTP URL `url` (equal to `ref`) plus `auth` (`Authorization: Bearer <ключ
набора> + ?t=<токен выгрузки>`); with `envelope: true` the same object is copied
into the envelope field `tool_out` (absent when nothing was cut), and the real
set key never appears in a marker or pointer.

**Cause.** `maxBytes` defaults to 32768 (`invoke_command`, `invoke_many`,
`read_resource` and `get_prompt`; the catalog tools `list_commands`,
`describe_commands`, `list_resources` and `list_prompts` cut nothing without
it), so a large answer is cut and the full one is written to `tool-out/`: the
original text for a text-only answer (or a large text `Content` beside a fitting
`structuredContent`), or the full compact JSON of `structuredContent` for a
structured cut. An explicit `maxBytes` must be 256 to 1048576 (`0` means the
default for payload calls and no cap for catalogs): a positive value below 256
is refused before anything runs (`maxBytes: минимум 256 байт; 0 = по умолчанию
(каталоги — без лимита)`), as are a negative value (`maxBytes: не может быть
отрицательным`) and one above 1048576 (`maxBytes: допустимо не больше 1048576
байт`). The cap counts the payload — the returned text including marker, or the
compact JSON of the returned `structuredContent` — not the whole JSON-RPC
envelope on the wire. The marker counts toward `maxBytes`, so the kept head is
shorter than `maxBytes` (32672 of 32768 with a typical local path); for a
structured cut the `_mcprig_truncated` metadata likewise counts. If a long
`toolOutBase` URL does not fit even with the compact marker at 256, the call
fails explicitly (`maxBytes: URL выгрузки не помещается в лимит …`) instead of
returning a marker-only answer.

**What to do.** Read the file named in the marker or `_mcprig_truncated`, or use
the unified pointer `_meta["mcprig/tool-out"]` (or `envelope.tool_out`): local
clients get the absolute `local_path`; remote HTTP clients fetch `ref`/`url`
with `Authorization: Bearer <set key>` plus the `?t=` dump token — the token
alone is not the set key (the dump lives 24 hours, the directory is capped at
256 MiB) — or pass a larger `maxBytes` — up to 1048576. Raw and mixed fallbacks
carry the same pointer.

## 11. The panel answers 500

**Symptom.** A button or an API call answers `500` with `внутренняя ошибка,
подробности в логе` (or the file error wording with the same advice).

**Cause and what to do.** The body never carries the cause: an unclassified
failure is written to the panel log only — `journalctl --user -u mcprig.service`
under the shipped unit, the panel's stdout when it runs in the foreground. The
line there is `ошибка API` with the method, the path and the error, which is what
names the broken thing.

## 12. Windows: reload, process tree and sandbox

**Symptom.** A config edit on Windows answers `reloaded: false` with
`перезагрузка без перезапуска не поддерживается на Windows — перезапустите
набор` in `reason`; or a grandchild keeps running after a crash.

**Cause.** Windows has no `SIGHUP` and no Unix signals: the manager writes
`servers.json` and reports `restartNeeded: ["process"]`, so the edit applies on
the next start (restart the set). Process teardown runs through a Job Object
(`KILL_ON_JOB_CLOSE`); a process tree started before the Job assignment can
escape it (the assignment happens after `os/exec` starts the process, and a
downstream server joins the Job after the connect handshake). The Job path
(`TerminateJobObject`, `KILL_ON_JOB_CLOSE`, Job close) is exercised on
`windows-latest`; the window before `AssignProcessToJobObject` is a documented
limitation and is not reproduced deterministically by tests. Files are
protected by a DACL (current user, `SYSTEM`, `Administrators`) instead of
`0600`/`0700`, and the directory fsync after an atomic rename is a no-op, so a
power loss may lose the last rename even though the file was flushed.

**What to do.** Restart the set after a reload on Windows. The sandbox (`bwrap`)
is Linux-only; on Windows and macOS a sandboxed server follows `onUnavailable`
(and `untrusted` cannot run). Tests: `e2e` and POSIX-only tests skip on Windows
with an explicit reason, while the platform tests (`*_windows_test.go`) and
`go test ./...` jobs run on `windows-latest`; `macos-latest` runs the race suite.

## See also

- [cli.md#doctor](cli.md#doctor) — one pass over config, sets, keys, secrets, ports.
- [configuration.md](configuration.md) — the field behind each message.
- [install.md](install.md) — Docker images, sandbox prerequisites, state on disk.
- [glossary.md](glossary.md) — set, meta-tool, tool-out, sandbox.
