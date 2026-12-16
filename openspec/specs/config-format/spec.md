# config-format Specification

## Purpose

Defines the `servers.json` format a set reads: the top-level blocks and their
defaults, the fields of one downstream server, both command forms, transport
inference, the downstream environment whitelist, expose and sandbox rules, how a
broken entry is soft-failed instead of failing the set, and which edits a reload
applies without a restart.

## Requirements

### Requirement: Top-level blocks

A set file MUST accept these top-level blocks: `servers`, `transport`,
`healthMonitor`, `requestTimeout`, `permissions`, `oauth`, `rateLimit`,
`profiles`, `search`, `skills`, `prewarm` and `idle_timeout`. Unknown top-level
fields MUST be ignored, not rejected. An empty `servers` list is a legal set
that serves no tools.

#### Scenario: Unknown top-level field
- **WHEN** the file carries a block the format does not know
- **THEN** the set loads and the unknown block is ignored

#### Scenario: Empty servers list
- **WHEN** the file has `"servers": []`
- **THEN** the set loads, starts and serves no tools

### Requirement: Defaults and idle timeout

`requestTimeout` MUST default to `0` (no limit), `prewarm` to `true`, and
`idle_timeout` to `10m`. `healthMonitor` MUST be accepted for lazy-mcp
compatibility but is not read by the proxy. A malformed `idle_timeout` MUST fall
back to `10m` with a warning, never to a disabled sweep and never to a failed
load.

#### Scenario: Minimal file
- **WHEN** a file has only a `servers` list
- **THEN** the set loads with no request timeout, warm-up enabled and a `10m` idle timeout

#### Scenario: Malformed idle_timeout
- **WHEN** `idle_timeout` is not a valid Go duration
- **THEN** the set loads with `10m` and logs a warning

### Requirement: Server entry fields

Each entry in `servers` MUST carry a non-empty `name` and MAY carry
`description`, `transport`, `command`, `args`, `cwd`, `env`, `envAllow`, `url`,
`headers`, `tags`, `enabled`, `expose`, `skillsDir`, `skillsPriority`, `hint`,
`aliases`, `permissions`, `oauth` and `sandbox`. Unknown fields of an entry MUST
be ignored; unknown keys inside `sandbox` are the exception and mark the server
unhealthy.

#### Scenario: Unknown server field
- **WHEN** an entry carries a field the format does not know
- **THEN** the server still loads and the unknown field is ignored

### Requirement: Enabled, aliases and hint

`enabled` MUST default to `true`; a disabled server is still listed but is
never connected or probed. `aliases: []` MUST survive as "built-in aliases
off", and a non-empty `hint` MUST replace the built-in line for that server.
Absent or empty `expose` means no downstream resources, prompts or skills.

#### Scenario: Enabled defaults to true
- **WHEN** an entry omits `enabled`
- **THEN** the server is enabled and may be connected

#### Scenario: Disabled server stays visible
- **WHEN** an entry sets `enabled: false`
- **THEN** `list_servers` still lists it, but it is never connected

#### Scenario: Empty aliases turn the built-ins off
- **WHEN** a server sets `"aliases": []`
- **THEN** the empty list is preserved and no built-in aliases are used for it

### Requirement: Two command forms

`command` MUST accept an array of strings, or a string plus `args`. The string
form MUST append `args` verbatim; a string command MUST NOT be split on spaces.
Both forms MUST produce the same argv.

#### Scenario: Array form
- **WHEN** an entry carries `"command": ["npx", "-y", "pkg@1.2.3"]`
- **THEN** the process is started with exactly that argv

#### Scenario: String plus args
- **WHEN** an entry carries `"command": "npx"` and an `args` array
- **THEN** `args` is appended as separate arguments and the command string itself is not split

### Requirement: Transport inference and consistency

When `transport` is absent, a non-empty `url` MUST infer `http` and a non-empty
`command` MUST infer `stdio`. An explicit `stdio` requires `command` and forbids
`url`; `http` requires `url` and forbids `command`. `cwd` is allowed only for
`stdio`, and MUST be absolute when the server is sandboxed. An unknown
`transport` MUST be a config error.

#### Scenario: Inferred transport
- **WHEN** an entry has only `url`
- **THEN** its transport becomes `http`; an entry with only `command` becomes `stdio`

#### Scenario: Contradictory transport
- **WHEN** an entry declares `stdio` and also carries `url`
- **THEN** that server is unhealthy with a config error

#### Scenario: cwd on an HTTP server
- **WHEN** an entry has `url` and `cwd`
- **THEN** that server is unhealthy with a config error

### Requirement: Downstream environment whitelist

A stdio server's host environment MUST be reduced to `PATH`, `HOME`, `LANG`,
`TZ`, `TMPDIR`, `NODE_EXTRA_CA_CERTS`, prefixes `LC_`, `XDG_`, `SSL_`,
`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` in both cases,
`NODE_USE_ENV_PROXY`, and on Windows `SYSTEMROOT`, `COMSPEC`, `PATHEXT`,
`USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP`, `SYSTEMDRIVE`, `WINDIR`,
`ProgramFiles`, `ProgramFiles(x86)`, `ProgramData`, `NUMBER_OF_PROCESSORS`,
`PROCESSOR_ARCHITECTURE`, plus names explicitly listed in `envAllow`. Names MUST
be matched case-insensitively on Windows. Proxy `user:pass@` credentials MUST be
stripped unless the variable name is explicitly listed in `envAllow`, and an
unparsable proxy value with `@` MUST NOT pass. No other host variable may reach
the process. `env` MUST add literal values.

#### Scenario: Unlisted host secret does not pass
- **WHEN** the host has `AWS_SECRET_ACCESS_KEY` and the entry does not name it in `envAllow`
- **THEN** the stdio process does not receive it

#### Scenario: envAllow passes a variable
- **WHEN** the entry lists `GIT_TOKEN` in `envAllow` and the host defines it
- **THEN** the stdio process receives `GIT_TOKEN`

#### Scenario: Proxy credentials are stripped
- **WHEN** the host sets `HTTPS_PROXY=http://user:pass@proxy:3128` and `envAllow` does not name it
- **THEN** the child receives the proxy URL without `user:pass@`

### Requirement: Reserved environment prefixes

A name under `MCPRIG_`, `BAO_` or `OPENBAO_` MUST be refused in both `env` and
`envAllow`, and no host value under those prefixes may pass. Prefix matching
MUST be case-insensitive so a Windows name such as `mcprig_password` or
`bao_token` cannot bypass the rule.

#### Scenario: Reserved prefix is refused
- **WHEN** an entry puts `MCPRIG_DATA_DIR` in `env` or `envAllow`
- **THEN** that server is unhealthy with a config error

#### Scenario: Lowercase reserved prefix is refused
- **WHEN** an entry puts `mcprig_password` or `bao_token` in `env`
- **THEN** that server is unhealthy with a config error

### Requirement: Expose whitelist

`expose` MUST list only `resources`, `prompts` and `skills`; absent or empty
means none. An unknown value MUST mark the server unhealthy with a config
error, because a typo would otherwise look like a deliberate refusal.
`skillsDir` and `expose: ["skills"]` MAY coexist; `skillsPriority` (`extension`
by default, or `dir`) picks the served source, and an unknown value MUST be a
config error.

#### Scenario: Typo in expose
- **WHEN** an entry carries `"expose": ["ressources"]`
- **THEN** the server is unhealthy with a config error and is never connected

#### Scenario: Both skill sources
- **WHEN** an entry has both `skillsDir` and `expose: ["skills"]` with `skillsPriority: "dir"`
- **THEN** the directory source is served and the extension source is neither read nor listed

### Requirement: untrusted requires a sandbox

A server carrying the tag `untrusted` (case-insensitive) MUST have a `sandbox`
block that is not `mode: none`, and its `onUnavailable` MUST be `deny`.
Otherwise the server MUST be unhealthy and MUST NOT start. A `sandbox` block on
an `http` server MUST be a config error.

#### Scenario: untrusted without a sandbox
- **WHEN** an entry has `tags: ["untrusted"]` and no `sandbox`
- **THEN** the server is unhealthy with `тег untrusted требует sandbox: сервер без изоляции не стартует`

#### Scenario: untrusted with isolation off
- **WHEN** an entry is tagged `untrusted` and sets `sandbox.mode` to `none`
- **THEN** the server is unhealthy and never starts

#### Scenario: untrusted must fail closed
- **WHEN** an entry is tagged `untrusted` and sets `sandbox.onUnavailable` to `warn` or `allow`
- **THEN** the server is unhealthy, because an unavailable sandbox must deny the start

### Requirement: Soft fail per server

One unusable entry MUST NOT fail the load: it stays in the list, is reported by
`list_servers` as `healthy: false` with its config error, is excluded from
serving, and every other server keeps working. The error MUST stay in memory and
MUST NOT be written back to the file.

#### Scenario: One broken entry
- **WHEN** one entry has a defect and the rest are valid
- **THEN** the set loads, the broken server is listed as `healthy: false` with the error, and the others serve normally

### Requirement: Fatal load errors and duplicate names

A missing `name` in an entry that otherwise decodes, or invalid JSON for the
whole file, MUST fail the whole load. A repeated name MUST leave the first entry
working and mark the later entry unhealthy with
`имя уже занято другим сервером`.

#### Scenario: Duplicate name
- **WHEN** two entries carry the same `name`
- **THEN** the first works and the later is unhealthy with `имя уже занято другим сервером`

#### Scenario: Missing name
- **WHEN** an entry decodes but has no `name`
- **THEN** the whole load fails with `сервер #N без имени`

### Requirement: Global blocks: fatal versus dropped

A malformed global `permissions` block MUST fail the load, because dropping it
would turn a typo in `deny` into allow-all. A malformed global `rateLimit` or
`profiles` block MUST be dropped with a warning, and a malformed global `oauth`
block MUST be dropped without failing the load.

#### Scenario: Global permissions typo is fatal
- **WHEN** the top-level `permissions` block has an invalid `default` or an unknown field
- **THEN** the load fails and no set is served

#### Scenario: Broken rateLimit is dropped
- **WHEN** the top-level `rateLimit` has an unknown key or a negative value
- **THEN** the set loads without a rate limit and logs a warning

### Requirement: Per-server blocks and strict schemas

`rateLimit` and `profiles` accept only known fields; a block with an unknown key
is malformed and dropped. A malformed per-server `permissions`, `oauth`,
`sandbox` or `expose` MUST mark only that server unhealthy. An unknown key
inside `sandbox` MUST mark that server unhealthy, so a typo cannot silently
become a default.

#### Scenario: Broken per-server block is local
- **WHEN** one server's `sandbox` has an unknown key
- **THEN** only that server is unhealthy, and the rest of the set loads

### Requirement: Set-level skills directory

The set's `skills.dir` MUST follow one canonical rule set: empty means the
default `skills`; otherwise it MUST be relative, clean, not `.` or `..`, free of
`../`, backslashes and NUL bytes, at most 4096 bytes, and its first component
MUST NOT be `skills-downstream` or `skills.lock.json`. An absolute path MUST be
refused for `skills.dir`. The same rules are shared by `config.SetSkillsDirProblem`
for the set level and `config.SkillsDirProblem` for server `skillsDir` (which
additionally allows an absolute path), and the registry, set loader and panel
MUST apply them identically.

#### Scenario: Absolute set skills dir is refused
- **WHEN** `skills.dir` is `/srv/skills` or `../outside`
- **THEN** the value is refused and the set keeps its default skills directory

#### Scenario: Reserved first component is refused
- **WHEN** `skills.dir` is `skills-downstream` or `skills.lock.json`
- **THEN** the value is refused with a config error

### Requirement: Reload in place

A running set MUST apply a reload in place, without dropping sessions, for
set-wide `permissions`, `rateLimit`, `profiles`, `search` and `skills`, and for
a server's `enabled`, `description`, `tags`, `expose`, `hint`, `aliases`,
`skillsDir` and `skillsPriority`. Adding a server MUST join it lazily; removing
one MUST close its session and drop its tool cache. `healthMonitor` is
compatibility-only: the proxy MUST NOT read it and a change MUST NOT be listed
in `applied` or `restartNeeded`.

#### Scenario: Added server joins without restart
- **WHEN** a server is added by a reload
- **THEN** it joins the set and connects on its first call, or earlier in the background when prewarm is enabled, while existing sessions stay open

#### Scenario: Updated server keeps its session
- **WHEN** a server's `tags` or `description` changes by a reload
- **THEN** the change is applied in place and the session and tool cache stay

### Requirement: Session reset and restart-needed changes

A changed `command`, `args`, `cwd`, `url`, `headers`, `env`, `envAllow`,
`oauth` or `sandbox` MUST reset that server's session and reopen it with the new
fields on its next call. A changed `host`, `port`, `path`, `type`,
`allowedHosts`, `toolOutBase`, `setId`, `toolOutTtl`, `toolOutMax`, or an added
or removed `transport` block, MUST be reported as restart-needed with the old
listener values kept (`toolOutTtl` and `toolOutMax` are read once at start, so
the old values stay in force and the fields appear in `restartNeeded` as
`toolOutTtl` / `toolOutMax`). A new `${VAR}` that the process did not have at
start needs a restart, because the process environment is fixed at start. A
restart-needed, uncovered or set-error reload MUST answer `reloaded: false`
with the cause in `reason` rather than claiming the change was applied.

#### Scenario: Launch field resets one server
- **WHEN** a server's `command` changes by a reload
- **THEN** only that server's session is closed and reopens with the new command on its next call

#### Scenario: Listener change needs a restart
- **WHEN** `transport.port` changes in the file
- **THEN** the reload reports `port` in `restartNeeded` and the old listener keeps serving

#### Scenario: Tool-out limits need a restart
- **WHEN** `transport.toolOutTtl` or `transport.toolOutMax` changes
- **THEN** the reload reports `toolOutTtl` or `toolOutMax` in `restartNeeded` and the old values stay in force

#### Scenario: healthMonitor change is inert
- **WHEN** `healthMonitor` changes in the file
- **THEN** `applied` and `restartNeeded` do not mention it and the proxy keeps ignoring it

#### Scenario: New environment variable needs a restart
- **WHEN** an added server introduces a `${VAR}` the set did not use at start
- **THEN** the change needs a restart instead of a reload

## Sources

- `docs/en/configuration.md:39-63` — top-level fields and defaults
- `docs/en/configuration.md:126-287` — server fields, `hint`, `aliases`, `expose`, sandbox
- `docs/en/configuration.md:288-327` — command forms, transport inference, soft fail
- `docs/en/configuration.md:439-485` — permissions, fatal global block
- `docs/en/architecture.md:70-111` — reload table, launch fields, restart-needed fields
- `docs/en/panel.md:217-239` — composition, new `${VAR}` restarts the set
- `internal/config/config.go:31-78` — server fields
- `internal/config/config.go:82-183` — sandbox defaults and validation
- `internal/config/config.go:252-259` — untrusted tag
- `internal/config/config.go:334-374` — permissions validation
- `internal/config/config.go:377-439` — both command forms, per-server block soft fail
- `internal/config/config.go:442-518` — sandbox/expose decoding
- `internal/config/config.go:586-620` — reserved env names
- `internal/config/config.go:723-728,843-935` — server validation, transport inference, untrusted rules
- `internal/config/skillsdir_test.go` — `SetSkillsDirProblem`, `SkillsDirProblem`
- `internal/downstream/env_test.go` — Windows whitelist, case-insensitive reserved names, proxy userinfo
- `internal/mcpserver/reload_phase3_test.go` — `toolOutTtl`/`toolOutMax` restart-needed, `healthMonitor` inert
- `internal/config/config.go:987-1038` — transport block fields
- `internal/config/config.go:1072-1122` — top-level config and defaults
- `internal/config/config.go:1166-1316` — load, duplicate names, fatal and dropped blocks
- `internal/config/permissions.go:17-29` — per-server permissions parse
- `internal/config/ratelimit.go:27-62` — strict decode, validation
- `internal/config/profiles.go:57-91` — strict decode, validation
- `internal/downstream/env.go:11-72` — base whitelist, `envAllow`, reserved prefixes
- `internal/sandbox/sandbox.go:257-261` — sandboxed `cwd` must be absolute
- `internal/mcpserver/manager.go:280-499` — reload applied/reset/restart behavior
