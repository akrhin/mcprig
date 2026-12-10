# internal/config/

## Responsibility
- Reads one set's config file — the lazy-mcp `servers.json` format, kept
  byte-compatible because it is the contract with the processes this binary spawns
  (`config.go:1-4`).
- Holds the policy primitives both sides must agree on: the permissions gate
  (`permissions.go:1-2`), key profiles (`profiles.go`), the rate-limit block
  (`ratelimit.go:10-13`) and secret masking (`secrets.go:14-37`) — the panel's browse path
  and the proxy's `invoke_command` call the same functions.
- Validates each server without failing the load: an unusable entry keeps a
  `ConfigError` and shows up unhealthy (`config.go:28-29,948-963`).

## Design
- **Sources: the file is the only content source.** The path comes from the `--config`
  flag, default `$XDG_CONFIG_HOME/mcprig/servers.json` (`cmd/mcprig/main.go:99,615-620`);
  no flag-over-env-over-file layering exists in this package. Environment enters per value
  only: `${VAR}` from `os.LookupEnv`, `{file:/abs/path}` from disk
  (`config.go:637-677`), and an unset variable or relative path is an error
  (`config.go:650-652,670-672`). One grammar serves everyone: `EnvRefs`
  (`config.go:566`) lists the names `${VAR}` in order without repeats and
  `ExpandEnvRefs` (`config.go:580`) substitutes only what the caller's lookup
  knows, leaving an unknown name verbatim — the set config and `doctor` use them
  instead of their own regexps. References expand in `env`/`headers`
  (`config.go:691-710`) and `transport.authToken` (`config.go:1202-1211`);
  `transport.authTokens` from the registry is not expanded, but reserved names are
  rejected there too (`config.go:1212-1220`). `PrepareForConnect`
  (`config.go:970`) is the one definition of "ready as the set sees it": it
  resolves `env`/`header` values through a caller-supplied lookup (`nil` means
  the process environment), applies `validate` to a deep copy and returns it.
  `Load` uses it, and so do the panel's probe and browse.
- **Reserved names never travel down.** `MCPRIG_`, `BAO_`, `OPENBAO_` (`config.go:600`) are
  refused as `env` keys, in `envAllow`, and as `${VAR}` in `env`/`headers`/`authToken`, so
  a downstream server cannot receive the panel password or the secret-store token
  (`config.go:603-631,681-688,693-697,1203-1205`).
- **Soft-fail per block, hard-fail per name.** A broken global `rateLimit`, `oauth`,
  `profiles` or `permissions` block is dropped with a `slog` warning and the set keeps
  running (`config.go:1232-1264`); a server that fails to decode is kept with `ConfigError`
  (`config.go:1269-1281`), while a server without a name fails the load (`config.go:1283-1285`)
  and duplicate names mark the later entry (`config.go:1286-1288`).
- **`Server`** (`config.go:30-77`): `Name`, `Transport` (`stdio`/`http`,
  `config.go:21-26`), `Command []string`, `Cwd`, `Env`, `EnvAllow`, `URL`, `Headers`,
  `Tags`, `Enabled`, `Expose`, `SkillsDir`, `SkillsPriority`, `Hint`,
  `Permissions`, `OAuth`, `Sandbox`, plus `ConfigError` marked `json:"-"`.
  `UnmarshalJSON` accepts the argv array and the legacy
  `"command": "npx"` + `"args"` (`config.go:378-439`); `env`/`headers` decode as
  `map[string]any` through `stringMap`, which records a defect instead of stringifying an
  object (`config.go:386-388,425-427,541-557`).
- **`skillsDir` / `skillsPriority`** (`config.go:48-56,485-490`): `skillsDir`
  is an absolute path or a cleaned relative path under the set directory; it is
  expanded by the same `${VAR}` resolver as `env`/`headers`, but `{file:…}` and
  reserved `${MCPRIG_…}` names are refused — the value is a path, not a secret
  (`Server.expandSecretsWith` `config.go:714-731`). `SkillsDirProblem`
  (`config.go:749`) holds the rules that need no set directory: no NUL, at most
  `skillsDirMaxLen` 4096 bytes (`config.go:741-743`), no backslash, an absolute
  path passes as is, a relative one must be clean (no `.`/`..`/doubled or
  trailing slash) and must not start with `skills-downstream` or
  `skills.lock.json`. `forbiddenSkillsDir` (`config.go:787`) refuses the set
  directory itself, an ancestor of it, anything inside
  `<setDir>/skills-downstream` and the lock file, resolving symlinks first
  (`resolveSkillsPath` `config.go:837`) so a link into the forbidden tree is the
  same tree; `ForbiddenSkillsDir` (`config.go:827`) re-checks the resolved
  directory on every reader call, because a symlink can be retargeted after
  Load. `Load` resolves a relative path against the set directory and adds the
  forbidden check only then (`config.go:1294-1302`). `skillsPriority` accepts
  `extension` (empty too) and `dir` only (`config.go:485-490`), validated in
  `validateSandbox` (`config.go:877-884`); with both sources configured the
  losing one is neither read nor dialled.
- **`HTTPTransport`** (`config.go:998-1049`) is the listener block `serve` reads: tokens,
  `allowAnonymous`, `allowedHosts`, client/key maps, tool-out policy (`toolOutTtl`,
  `toolOutMax`, `toolOutBase` — the public marker base) and `setId` — the set id the
  `/tool-out/<set>/<dump>` marker path carries. The panel writes it into
  `sets/<id>/servers.json`; `Load` expands only `transport.authToken`, the rest is
  trusted set config (`config.go:1202-1220`).
- **`Sandbox`** (`config.go:79-93`): empty block means bwrap, network off, deny when
  unavailable (`config.go:95-115,122-147`); defaults 2048 MB memory, 256 pids, 30 s timeout, 128 MB
  tmpfs (`config.go:109-114`); stdio only (`config.go:924-928`). A server tagged `untrusted`
  needs a sandbox with `onUnavailable=deny`, else it does not start
  (`config.go:249-258,935-943`).
- **Permissions model** (`config.go:333-347`): `Permissions{Default, Rules}`,
  `Rule{Server, Pattern, Action, Message}`; `ask` is not implemented (`config.go:325`);
  `rule.server` is legal only in the global block (`config.go:369-371`). Resolution
  (`permissions.go:35-59`): server rules → global rules (rule `server` defaults to `*`) →
  server `default` → global `default` → implicit allow, and within a level the *last*
  matching rule wins (`permissions.go:61-69`); `ParsePermissions` (`permissions.go:16-28`)
  serves both loader and registry API.
- **Matching is glob, not substring** (`permissions.go:71-114`): the pattern compiles to
  `(?is)^…$` with `*` → `.*`, `?` → `.`, everything else `regexp.QuoteMeta`'d; `.` matches
  `\n` on purpose so an upstream tool name with a line break cannot slip past a deny rule
  (`permissions.go:104`); runs of `**` collapse first against backtracking
  (`permissions.go:96-98`); compiled patterns are cached (`permissions.go:80-93`).
- **Profiles narrow, never widen** (`profiles.go:10-40`): `deny` beats `allow`; a pattern
  containing `/` matches `server/command`, otherwise the command name alone
  (`profiles.go:42-47`); empty allow list = "only deny rules apply". A missing profile denies
  everything — a key naming a deleted profile is refused, not freed
  (`internal/mcpserver/permissions.go:56-62`). Parsing is strict: unknown fields (`denny`),
  empty patterns and duplicate names after trimming are errors (`profiles.go:55-109`).
- **`RateLimit`** (`ratelimit.go:15-22`): `PerMinute` per (client, tool), `Burst`
  (defaults to `PerMinute`), `PerTool` keyed `"server/tool"`. `Decode` rejects unknown fields
  — a `perminute` typo would silently remove the limit (`ratelimit.go:27-33`) — and nested
  `perTool` (`ratelimit.go:57-59`); a zero block is stored as the field's absence
  (`ratelimit.go:66-79`). It lives in the registry entry, is copied into the set's
  `servers.json`, and the proxy enforces it where calls happen (`ratelimit.go:10-13`).
- **Secrets** (`secrets.go:14`): every `env`/`header` value of at least 8 chars, no name
  filter, plus `${VAR}` values resolved for `env`/`header` values from the manager's
  chain (`SetRefSecrets`, called from `expandServer`); a token under a "non-secret" name used
  to leak, and `${VAR}` is already expanded by the time this runs (`Server.expandSecretsWith`,
  `config.go:690`); a leading `Bearer ` is stripped; `ScrubSecrets` replaces them with
  `***` in text that leaves the process — child stderr, upstream errors, panel logs — applied
  by `internal/manager/prompt.go:112,119,122`. What a client sees carries fingerprints,
  not tokens: `clientNames` and `keyProfiles` (`internal/manager/setconfig.go:195,216`).
- **`Check()` validates a copy.** `Server.Check` runs `validateSandbox` on a shallow copy
  with a copied `Sandbox`, so `setDefaults` and `ConfigError` never mutate the shared
  registry object (`config.go:948-963`); `Config.Usable()` is the serve gate — no
  `ConfigError` and `Enabled` (`config.go:1323-1332`).

## Flow
- **Read.** `Load(path)` (`config.go:1180`): read file → unmarshal the top-level shape
  with raw `permissions`/`rateLimit`/`profiles` (`config.go:1185-1201`) → expand
  `transport.authToken` or refuse a reserved `${VAR}` (`config.go:1202-1220`) → soft-parse
  the four global blocks (`config.go:1222-1264`) → per server: `json.Unmarshal` (defect →
  `ConfigError`, `config.go:1267-1282`), then `PrepareForConnect` (`config.go:970`),
  which is `expandSecretsWith` + `validate` on a copy → `*Config`.
- **Validate one server.** `validateSandbox` (`config.go:856-946`) fills `ConfigError` in
  order: missing name, reserved env name, unknown `expose` kind, transport inference and
  type rules, `cwd` outside stdio, sandbox defaults/limits and stdio-only, `untrusted`
  without sandbox, `untrusted` with `onUnavailable != deny`. Panel and browse are not
  trusted either: they call `PrepareForConnect` (`config.go:970`) and report its
  `ConfigError`, which is why `probe`/`browse` and the set accept the same entries and
  fill the same sandbox defaults (`internal/manager/probe.go:37`,
  `internal/manager/browse.go:160`).
- **Apply policy on a call.** `mcpserver.gate` (`internal/mcpserver/permissions.go:51-64`):
  `config.DenyReason(global, server, server, command)` first, then the caller's profile from
  `cfg.Transport.KeyProfiles[stats.ClientKey(ctx)]`; no entry = "key without a profile",
  unrestricted by profile (`permissions.go:31-41`).
- **Write.** This package never writes; `manager.WriteSetConfig`
  (`internal/manager/setconfig.go:232-243`) renders registry state into
  `<dataDir>/sets/<id>/servers.json` atomically, 0600, `${VAR}` unexpanded
  (`setconfig.go:27-28`); the spawned process reads it back via `Load`.
- **Secret path at start.** `Server.Secrets()` (`secrets.go:14`) collects the values and
  the process scrubs child output with them; the manager adds `${VAR}` values it resolved
  for `env`/header values via `SetRefSecrets` (`expandServer`), and no longer substitutes
  into `url`/`command`/`cwd` — parity with the set. `ReservedEnvName`
  (`config.go:603`) filters what the child may receive in `env`/`envAllow`
  (`internal/downstream/env.go`).

## Integration
- Imported by `internal/registry` (`validate.go:13`, `store.go:19`, `types.go:14` —
  `Server` is an alias of `config.Server`, `RateLimit`/`Profile` are embedded in set
  entries) and `internal/manager` (`api.go:28`, `setconfig.go:17`, `runtime.go:23`,
  `browse.go:18`, `oauth.go:13`, `prompt.go:19`).
- Imported by the proxy side — `internal/mcpserver` (`manager.go:23`, `permissions.go:12`,
  `ratelimit.go:14`, `resources.go:15`, `toolout.go:25`), `internal/downstream`
  (`connect.go:18`, `env.go:8`), `internal/sandbox` (`sandbox.go:21`).
- `cmd/mcprig`: `serve`/`stdio` load the flag-given path (`main.go:315,672`), `warm`
  loads its own (`warm.go:166`), the `access` test builds its own file
  (`access_test.go:38`), `doctor` loads the file read-only and reports per-server
  `ConfigError` (`doctor.go:235`).
- Disk in scope: the file the caller names (default
  `$XDG_CONFIG_HOME/mcprig/servers.json`) plus any absolute `{file:…}` it reads.
  `sets/<id>/servers.json` is written by `internal/manager/setconfig.go`, `registry.json`
  owned by `internal/registry`.
