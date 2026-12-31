# cli-contract Specification

## Purpose

Defines the command-line surface of `mcprig`: the ten subcommands, what runs
when none is named, which exit code means what, the flags of `serve` and
`stdio`, and the observable contract of `init`, `doctor`, `warm`, `approve`,
`status` and `logs`. The OAuth flow behind `mcprig auth` is owned by
`downstream-oauth`; the panel routes the commands call are `panel-api` and
`panel-control-plane`, panel access is `panel-auth`, the HTTP transport of
`serve` is `set-http`, the call history of `stdio` is `statistics-history`, and
the file `-config` points at is `config-format`.

## Requirements

### Requirement: Command set and default serve

`mcprig` MUST have exactly ten subcommands: `serve`, `stdio`, `auth`, `panel`,
`init`, `doctor`, `warm`, `approve`, `status` and `logs`. No argument, or flags
only, MUST mean `serve`. An unknown subcommand MUST be a command-line error that
names the ten commands and MUST NOT fall back to `serve`. `panel` takes no flags
and is configured by `MCPRIG_*` environment variables; `-h` for a subcommand
MUST print its usage.

#### Scenario: Flags only are serve

- **WHEN** `mcprig` is run with `-config` and no subcommand
- **THEN** it enters the `serve` mode with that configuration

#### Scenario: An unknown subcommand does not proxy

- **WHEN** `mcprig nope` is run
- **THEN** it fails as a command-line error naming the ten subcommands, and no proxy starts

### Requirement: Exit code contract

Exit code `0` MUST mean success or help, including `-h` and `-help`. Exit code
`2` MUST mean command-line misuse: an unknown subcommand, unknown flag or extra
positional argument; an unknown `init` client; incompatible `init` or `approve`
flags; a missing required `init` argument. Exit code `1` MUST mean a runtime
failure — missing config, busy port, refused start, unreachable or refusing
panel — and a `doctor` or `warm` report that contains at least one problem.

#### Scenario: Misuse is 2

- **WHEN** `mcprig serve extra` or `mcprig approve` without a target is run
- **THEN** the command exits `2`

#### Scenario: Help is 0

- **WHEN** any subcommand is run with `-h`
- **THEN** its usage is printed and the command exits `0`

#### Scenario: A report problem is 1

- **WHEN** `mcprig doctor` finds one problem
- **THEN** it prints the report and exits `1`

### Requirement: serve flags and version

`serve` MUST accept `-config` (default
`os.UserConfigDir()/mcprig/servers.json`, reaching `~/.config/mcprig`,
`~/Library/Application Support/mcprig` and `%AppData%\mcprig` per OS), `-addr`
and `--version`. `-addr` MUST override only the listen address, while
`transport.path`, `authToken`, `allowAnonymous` and `allowedHosts` MUST still
come from the file. `--version`
MUST print the build version and exit `0`: a release build without the leading
`v`, and a plain source build `dev`. A keyless set MUST refuse to start as
`set-http` defines it; from the command line that refusal MUST exit `1`.

#### Scenario: Address override is narrow

- **WHEN** a set with `transport.path: /custom` is started with `-addr 127.0.0.1:9200`
- **THEN** it listens on `127.0.0.1:9200` and still serves `/custom` with the file's auth settings

#### Scenario: Version exits zero

- **WHEN** `mcprig --version` is run
- **THEN** the build version is printed and the command exits `0`

#### Scenario: A keyless start exits 1

- **WHEN** a set has no active key and `allowAnonymous` is false
- **THEN** `serve` reports the `set-http` refusal and exits `1`

### Requirement: Platform paths and environment for CLI processes

Default config and state paths MUST follow the platform: config is
`os.UserConfigDir()/mcprig` (Linux `~/.config/mcprig`, macOS `~/Library/Application Support/mcprig`, Windows `%AppData%\mcprig`), state is the XDG rule on Unix and `%LocalAppData%\mcprig` on Windows. Downstream stdio processes MUST receive only the documented environment whitelist plus `envAllow`, with Windows variables added on Windows, names matched case-insensitively there, reserved prefixes (`MCPRIG_`, `BAO_`, `OPENBAO_`) matched case-insensitively, and proxy `user:pass@` stripped unless explicitly allowed.

#### Scenario: Windows default config path
- **WHEN** `serve` starts on Windows without `-config`
- **THEN** the default is `%AppData%\mcprig\servers.json`

#### Scenario: Windows environment names are case-insensitive
- **WHEN** a child environment or reserved name differs only in case on Windows
- **THEN** the whitelist and the reserved-prefix refusal still apply

### Requirement: stdio mode

`stdio` MUST accept `-config` only and MUST serve the set over stdin/stdout,
with no listener and no key; `transport` in the file MUST be ignored and logs
MUST go to stderr. Calls MUST be counted into `<data dir>/stdio/stats`; the
file formats and the `stdio` client label are owned by `statistics-history`.
When that directory cannot be opened, a warning MUST be logged and the proxy
MUST keep serving.

#### Scenario: stdio history location

- **WHEN** a client calls a tool over `mcprig stdio`
- **THEN** the call is written under `<data dir>/stdio/stats`

#### Scenario: Unwritable history is not fatal

- **WHEN** the stdio stats directory cannot be opened
- **THEN** a warning is logged and MCP requests are still answered

### Requirement: init prints a fragment and writes nothing

`init` MUST print a fragment for the client's own configuration file and MUST
NOT write any file. It MUST accept `-client` (`opencode` by default, `claude`,
`codex`), `-set` (default `demo`), `-remote`, `-key`, `-key-file`, `-binary`
(default `mcprig`) and `-config`, and MUST name the entry `mcprig-<set>`. The
fragment MUST use the client's shape: `mcp.servers` with `type: local` for
`opencode`, `mcpServers` for `claude`, and a `[mcp_servers.<name>]` TOML table
for `codex`.

#### Scenario: opencode stdio fragment

- **WHEN** `mcprig init --client opencode --set demo --config /tmp/demo/servers.json` is run
- **THEN** it prints `mcp.servers.mcprig-demo` with `type: local` and `command: ["mcprig","stdio","--config","/tmp/demo/servers.json"]`

#### Scenario: claude stdio fragment

- **WHEN** `mcprig init --client claude --set demo --config /tmp/demo/servers.json` is run
- **THEN** it prints `mcpServers.mcprig-demo` with `command: "mcprig"` and the stdio arguments

#### Scenario: codex stdio fragment

- **WHEN** `mcprig init --client codex --set demo --config /tmp/demo/servers.json` is run
- **THEN** it prints a `[mcp_servers.mcprig-demo]` table with `command` and `args`

### Requirement: init modes and key precedence

`init` MUST choose stdio when `-remote` is empty: `-config` is then required and
`-key` or `-key-file` MUST be rejected. With `-remote` a key MUST be present,
the fragment MUST carry `Authorization: Bearer <token>`, and key precedence MUST
be `-key-file`, then `-key` (`-` reads stdin), then `MCPRIG_KEY`; giving
`-key-file` and `-key` together MUST be rejected. An unknown client or other
misuse MUST exit `2`; an unreadable key file MUST exit `1`.

#### Scenario: Remote without a key is refused

- **WHEN** `mcprig init --client claude --remote http://127.0.0.1:9100/mcp` is run
- **THEN** it exits `2` and names the ways to supply a key

#### Scenario: Key file wins over environment

- **WHEN** `-remote` is set and both `-key-file` and `MCPRIG_KEY` are present
- **THEN** the token from the file is put in the fragment

#### Scenario: Key without remote is refused

- **WHEN** `init --key k --config servers.json` is run
- **THEN** it exits `2` because stdio needs no key

#### Scenario: A missing key file is a runtime error

- **WHEN** `-remote` is set and `-key-file` points at a missing file
- **THEN** it exits `1`

### Requirement: doctor report and exit code

`doctor` MUST need no running panel and MUST accept `-config` and `-json`. It
MUST report five sections — configuration, sets, keys, secrets and services —
showing secret names and sources but never values, and the active key's
8-character prefix. Exit MUST be `0` when every line is `ok` and `1` when any
problem exists. A machine with neither config nor registry MUST print the
empty-install line followed by `итог: 0 проблем` and exit `0`; under `-json`
empty sections MUST be `[]`, not `null`. `doctor` MUST read `MCPRIG_TLS_CERT`
and `MCPRIG_TLS_KEY`: with both set (and `MCPRIG_PUBLIC_URL` unset) the
effective OAuth redirect uses `https`; with the pair it MUST load and validate
the pair and probe the panel over `https` trusting that certificate with
verification enabled: it dials loopback but verifies the certificate against the
HTTPS hostname of `MCPRIG_PUBLIC_URL` when that URL is `https`, otherwise a
non-wildcard `MCPRIG_HOST`, so a DNS-only SAN certificate for that name passes
without disabling verification; a missing, mismatched, invalid or untrusted
certificate is a problem and set listeners stay HTTP. Enabled servers with a configuration error MUST be
reported as problems and counted separately (`пригодных N`); `sets/*/oauth.json`
MUST be validated by the startup readability/format rules without writing or
chmodding files or printing values, and a corrupt file MUST report only path/kind
and a safe JSON-format category, never a raw decoder message or file value; the
sandbox check MUST use the effective servers of the selected source (config,
otherwise registry) and MUST fail only when an enabled server requires
fail-closed bwrap (`onUnavailable=deny`/default), while disabled or
fallback-allowed servers (`warn`/`allow`) produce a warning and exit `0`; a legacy record
carrying only `token` MUST show as the active `legacy` key without rewriting the
registry. The `MCPRIG_AUTH=off` warning MUST appear even when a password is
configured, because `AUTH=off` wins.

#### Scenario: Empty install is not a fault

- **WHEN** neither the client config nor the registry exists
- **THEN** doctor prints one empty-install line and exits `0`

#### Scenario: A broken registry is a problem

- **WHEN** the registry file exists but does not parse
- **THEN** doctor reports the problem and exits `1`

#### Scenario: A passwordless panel is a warning

- **WHEN** `MCPRIG_AUTH=off` is set, with or without a configured panel password
- **THEN** doctor prints a warning line and still exits `0`

#### Scenario: A TLS panel is probed over HTTPS

- **WHEN** the configured TLS pair is valid and the panel serves it
- **THEN** doctor verifies the panel's certificate against that pair and reports `/healthz 200`; an untrusted certificate or invalid pair is a problem

#### Scenario: DNS-only SAN passes with the configured HTTPS host
- **WHEN** the panel binds a wildcard address, `MCPRIG_PUBLIC_URL` is `https://panel.example.test`, and the certificate has only a DNS SAN for `panel.example.test`
- **THEN** doctor dials loopback, verifies the name `panel.example.test` and passes; a foreign certificate still fails

#### Scenario: Fallback bwrap is only a warning
- **WHEN** bwrap is missing and the only bwrap servers are disabled or use `onUnavailable=warn`/`allow`
- **THEN** doctor prints a sandbox warning and exits `0`; an enabled `onUnavailable=deny` server remains a problem and exits `1`

#### Scenario: Corrupt OAuth store hides decoder values
- **WHEN** `oauth.json` contains an invalid value that a JSON decoder would echo
- **THEN** doctor reports only the file/kind and `неверный формат JSON`, and the value does not appear in the report

#### Scenario: A TLS panel reports an https redirect

- **WHEN** both `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` are set and `MCPRIG_PUBLIC_URL` is unset
- **THEN** doctor prints `redirect OAuth: https://<panel host>:<port>/oauth/callback`

#### Scenario: Half a TLS pair is a problem

- **WHEN** only `MCPRIG_TLS_CERT` or only `MCPRIG_TLS_KEY` is set
- **THEN** doctor reports a problem naming the missing variable and exits `1`

### Requirement: warm loads the tool cache

`warm` MUST load the set's tool cache with `list_servers` and one
`list_commands` without `refresh`. It MUST accept `-set`, `-all`, `-url`,
`-panel`, `-config`, `-json`, `-token`, `-token-file` and `-timeout`. Key
precedence MUST be `-token`, `-token-file`, `MCPRIG_TOKEN`, then
`~/.config/mcprig/<set>.token`; an open set resolved through the panel MUST
warm without a key. Exit MUST be `0` when every set warmed and `1` when any
failed.

#### Scenario: One failed set fails the command

- **WHEN** one set of `warm --all` cannot be reached
- **THEN** its line carries the reason and the command exits `1`

#### Scenario: Local config needs no network

- **WHEN** `warm --config servers.json` is run
- **THEN** the cache is loaded in-process and no panel or set endpoint is contacted

#### Scenario: JSON rows

- **WHEN** `-json` is set
- **THEN** every set is one row of `{set, tools, ms, error}`

#### Scenario: Direct URL tries anonymous access

- **WHEN** `warm -url` is used without a token for an open set
- **THEN** it connects without an Authorization header and warms the set

#### Scenario: Explicit token file error and 401 hint

- **WHEN** an explicit `-token-file` cannot be read, or a closed set answers `401`
- **THEN** the unreadable file fails before connecting and a `401` names the token flags, `MCPRIG_TOKEN`, the token path and `mcprig init`

### Requirement: approve changed descriptors

`approve` MUST approve a changed tool descriptor or, with `-skill`, a changed
skill manifest, through the panel API, owned as `approvedBy: "panel"`. It MUST
accept one or more `server/tool` (`server/skill`) targets or `--all` with
`-set` (default `main`). Exit MUST be `0` when all targets were approved, `1`
on refusal, failure, or a non-empty `--skill` `reloadError` (approval stays
recorded; tool approval unaffected), and `2` when `--all` and a list are
combined or neither is given.

#### Scenario: A changed tool is approved

- **WHEN** a changed descriptor is named as `server/tool`
- **THEN** the panel approves it, the output names it, and the command exits `0`

#### Scenario: An unchanged tool is refused

- **WHEN** the named tool did not change or is unknown
- **THEN** the panel refuses it and the command exits `1`

#### Scenario: All and a list are incompatible

- **WHEN** `approve` is given both `--all` and a target, or neither
- **THEN** it exits `2`

#### Scenario: All with nothing changed succeeds

- **WHEN** `--all` is given and no changed tool needs approval
- **THEN** the command says there is nothing to approve and exits `0`

#### Scenario: A skill reload failure is reported, not a false success

- **WHEN** `approve --skill` gets a non-empty `reloadError` from `/api/sets/<id>/skills/approve`
- **THEN** the command prints `панель <base>: /api/sets/<id>/skills/approve: одобрение записано, но набор не применил перезагрузку: <reloadError>` and exits `1` (the record stays in `skills.lock.json`, tool approval is unaffected); the `/skills/approve` request alone uses a 30 s HTTP client timeout while tool approval keeps the default 10 s client; a repeated approval gets `409` and exits `1`, and `--all` with nothing changed is `200` with an empty `approved` and exits `0`

### Requirement: status snapshot

`status` MUST read the panel's public `/healthz` and then `/api/state`, and MUST
add the tool count and last call from `/api/calls` best-effort: a failed calls
request MUST NOT fail the command. A failed calls request MUST NOT be presented
as zero: the `-json` row MUST carry `usageError`, and the table MUST print `—`
for tools and `ошибка: <reason>` for the last call. An HTTP `200` `/api/calls`
answer carrying `unreachable` or `errors` MUST be reported the same way, while
an empty journal MUST NOT be an error. It MUST accept `-panel`,
`-set`, `-json`, `-timeout` (default `10s`) and the panel credentials. Exit MUST
be `0` when the panel answered and `1` when it did not — unreachable, `401`, or
an unknown `-set`. A running set's `-json` row MUST also carry the runtime
`prewarm`, `search` and `servers`.

#### Scenario: A dead panel is an error

- **WHEN** the panel address does not answer `/healthz`
- **THEN** the command names the address and exits `1`

#### Scenario: Calls are best-effort but not shown as zero

- **WHEN** `/api/state` answers but `/api/calls` fails
- **THEN** the report still prints, `usageError` carries the reason, tools show `—` and the last call `ошибка: …`, and the command exits `0`

#### Scenario: Unknown set

- **WHEN** `-set` names a set absent from `/api/state`
- **THEN** the command exits `1`

### Requirement: logs tail

`logs` MUST read `/api/sets/<id>/logs`, or the server variant with `-server`,
passing `-n` (default `200`). `-f` MUST poll once a second and print only lines
not printed yet; a non-identical repeated tail MUST be printed again rather than
suppressed. Ctrl-C or a normal completion MUST exit `0`; a panel refusal, an
unreadable tail or a failed write to stdout (for example ENOSPC or a closed
pipe) MUST exit `1`. `-json` MUST print one object per line: `{set,
server, line, ts}`, or `{line}` for plain strings.

#### Scenario: Follow prints only new lines

- **WHEN** `logs -f` polls and the panel returns the same tail plus one line
- **THEN** only the new line is printed

#### Scenario: A repeated tail is shown again

- **WHEN** the whole answer is a non-identical tail of the previous one
- **THEN** it is printed again instead of being mistaken for no news

#### Scenario: A refusal is an error

- **WHEN** the panel does not know the set or the server, or answers `401`
- **THEN** the command exits `1`

#### Scenario: A failed stdout write is an error

- **WHEN** writing the log output to stdout fails
- **THEN** the command returns the error and exits `1`

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:81` — L18 ledger row: ten subcommands, exit codes, `serve`, `init` clients, `doctor`, `warm`, `approve`, `status`, `logs`
- `docs/history/audits/2026-12-11-spec-coverage.md:161-162` — wave 3 scope of `cli-contract`
- `docs/en/cli.md:8-28` — command table and exit codes
- `docs/en/cli.md:30-65` — `serve` flags, `-addr`, `--version`
- `docs/en/cli.md:83-105` — `stdio` mode and stats
- `docs/en/cli.md:106-140` — `auth` (contracted by `downstream-oauth`)
- `docs/en/cli.md:235-307` — `doctor` sections, empty install, exit code
- `docs/en/cli.md:308-362` — `warm` flags, key precedence, exit code
- `docs/en/cli.md:363-421` — `approve` targets, `--skill`, exit code
- `docs/en/cli.md:422-459` — `status` sources, JSON shape, exit code
- `docs/en/cli.md:460-492` — `logs` sources, `-f`, JSON shape, exit code
- `docs/en/cli.md:493-607` — `init` clients, modes, fragments, errors
- `cmd/mcprig/main.go:55-90` — help versus usage error codes (code)
- `cmd/mcprig/main.go:93-176` — `serve` and `stdio` flags, extra-argument refusal (code)
- `cmd/mcprig/main.go:178-249` — subcommand dispatch, flags-only serve, unknown command (code)
- `cmd/mcprig/main.go:663-723` — stdio serving, client label, stats fallback (code)
- `cmd/mcprig/init.go:24-140` — clients, modes, key precedence, fragments (code)
- `cmd/mcprig/doctor.go:75-122` — report and `errDoctorProblems` (code)
- `cmd/mcprig/warm.go:72-122` — mode conflicts, rows, `errWarmProblems` (code)
- `cmd/mcprig/approve.go:43-128` — target forms, `--all`, panel route (code)
- `cmd/mcprig/status.go:86-227` — health, state, best-effort calls, runtime fields (code)
- `cmd/mcprig/logs.go:56-130` — follow loop, refusal and unreadable-tail errors (code)
