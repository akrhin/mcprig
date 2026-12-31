# internal/config/

## Responsibility
- Reads one set's config file — the lazy-mcp `servers.json` format, kept
  byte-compatible because it is the contract with the processes this binary spawns
  (`config.go:1-4`).
- Holds the policy primitives both sides must agree on: the permissions gate
  (`permissions.go:1-2`), key profiles (`profiles.go`), the rate-limit block
  (`ratelimit.go:10-13`) and secret masking (`secrets.go:15-155`,
  `secrets_filter.go:22-57`) — the panel's browse path
  and the proxy's `invoke_command` call the same functions.
- Validates each server without failing the load: an unusable entry keeps a
  `ConfigError` and shows up unhealthy (`config.go:30-31,937-952`).

## Design
- **Sources: the file is the only content source.** The path comes from the `--config`
  flag, default `$XDG_CONFIG_HOME/mcprig/servers.json` (`cmd/mcprig/main.go:120,599-604`);
  no flag-over-env-over-file layering exists in this package. Environment enters per value
  only: `${VAR}` from `os.LookupEnv`, `{file:/abs/path}` from disk
  (`config.go:642-682`), and an unset variable or relative path is an error
  (`config.go:655-656,659-660`). One grammar serves everyone: `EnvRefs`
  (`config.go:583`) lists the names `${VAR}` in order without repeats; the set
  config and `doctor` use it instead of their own regexps. References expand in
  `env`/`headers`
  (`config.go:695-715`) and `transport.authToken` (`config.go:1207-1216`);
  `transport.authTokens` from the registry is not expanded, but reserved names are
  rejected there too (`config.go:1217-1225`). `PrepareForConnect`
  (`config.go:975`) is the one definition of "ready as the set sees it": it
  resolves `env`/`header` values through a caller-supplied lookup (`nil` means
  the process environment), applies `validate` to a deep copy and returns it.
  `Load` uses it, and so do the panel's probe and browse.
- **Reserved names never travel down.** `MCPRIG_`, `BAO_`, `OPENBAO_` (`config.go:605`) are
  refused as `env` keys, in `envAllow`, and as `${VAR}` in `env`/`headers`/`authToken`, so
  a downstream server cannot receive the panel password or the secret-store token
  (`config.go:607-636,679-699,1191-1193`). Prefix matching is case-insensitive
  (`ReservedEnvName`, `strings.EqualFold`) so Windows names like
  `mcprig_password`/`bao_token` cannot bypass it.
- **Soft-fail per block, hard-fail per name.** A broken global `rateLimit`, `oauth`
  or `profiles` block is dropped with a `slog` warning and the set keeps running
  (broken `oauth` logs `блок oauth отброшен` with the validation message,
  `config.go:1270-1275`); the global `permissions` block is strict — a defect fails
  `Load` (`decodeGlobalPermissions`, `config.go:1399`), while a per-server
  permissions defect soft-fails into `ConfigError`; a server that fails to decode is
  kept with `ConfigError` (`config.go:1277-1289`), while a server without a name fails
  the load (`config.go:1292`) and duplicate names mark the later entry
  (`config.go:1294-1297`).
- **`Server`** (`config.go:32-79`): `Name`, `Transport` (`stdio`/`http`,
  `config.go:25-28`), `Command []string`, `Cwd`, `Env`, `EnvAllow`, `URL`, `Headers`,
  `Tags`, `Enabled`, `Expose`, `SkillsDir`, `SkillsPriority`, `Hint`,
  `Permissions`, `OAuth`, `Sandbox`, plus `ConfigError` marked `json:"-"`.
  `UnmarshalJSON` accepts the argv array and the legacy
  `"command": "npx"` + `"args"` (`config.go:395-456`); `env`/`headers` decode as
  `map[string]any` through `stringMap`, which records a defect instead of stringifying an
  object (`config.go:403-405,426-428,542-558`).
- **`skillsDir` / `skillsPriority`** (`config.go:50-58,486-491`): `skillsDir`
  is an absolute path or a cleaned relative path under the set directory; it is
  expanded by the same `${VAR}` resolver as `env`/`headers`, but `{file:…}` and
  reserved `${MCPRIG_…}` names are refused — the value is a path, not a secret
  (`Server.expandSecretsWith` `config.go:712`). `SkillsDirProblem`
  (`config.go:754`) holds the server-level rules: no NUL, at most
  `skillsDirMaxLen` 4096 bytes, no backslash, an absolute path passes as is, a
  relative one must be clean and must not start with `skills-downstream` or
  `skills.lock.json`. `SetSkillsDirProblem` (`config.go:808`) is the canonical
  set-level validator (relative only, empty ok, not `.`/`..`, same rules);
  `registry/validate.go` and `mcpserver/skills.go` delegate to it.
  `forbiddenSkillsDir` (`config.go:830`) refuses the set
  directory itself, an ancestor of it, anything inside
  `<setDir>/skills-downstream` and the lock file, resolving symlinks first
  (`resolveSkillsPath` `config.go:880`) so a link into the forbidden tree is the
  same tree; `ForbiddenSkillsDir` (`config.go:870`) re-checks the resolved
  directory on every reader call, because a symlink can be retargeted after
  Load. `Load` resolves a relative path against the set directory and adds the
  forbidden check only then (`config.go:1298-1306`). `skillsPriority` accepts
  `extension` (empty too) and `dir` only (`config.go:502-507`), validated in
  `validateSandbox` (`config.go:898-910`); with both sources configured the
  losing one is neither read nor dialled.
- **`HTTPTransport`** (`config.go:1004-1054`) is the listener block `serve` reads: tokens,
  `allowAnonymous`, `allowedHosts`, client/key maps, tool-out policy (`toolOutTtl`,
  `toolOutMax`, `toolOutBase` — the public marker base) and `setId` — the set id the
  `/tool-out/<set>/<dump>` marker path carries. The panel writes it into
  `sets/<id>/servers.json`; `Load` expands only `transport.authToken`, the rest is
  trusted set config (`config.go:1207-1225`).
- **`Sandbox`** (`config.go:83-95`): empty block means bwrap, network off, deny when
  unavailable (`config.go:97-117,122-148`); defaults 2048 MB memory, 256 pids, 30 s timeout, 128 MB
  tmpfs (`config.go:111-116`); stdio only (`config.go:929-933`). A server tagged `untrusted`
  needs a sandbox with `onUnavailable=deny`, else it does not start
  (`config.go:251-260,924-933`).
- **Permissions model** (`config.go:350-364`): `Permissions{Default, Rules}`,
  `Rule{Server, Pattern, Action, Message}`; `ask` is not implemented (`config.go:32`);
  `rule.server` is legal only in the global block (`config.go:386-387`). Resolution
  (`permissions.go:44-67`): server rules → global rules (rule `server` defaults to `*`) →
  server `default` → global `default` → implicit allow, and within a level the *last*
  matching rule wins (`permissions.go:70-78`); `ParsePermissions` (`permissions.go:17-29`)
  serves the per-server block and the registry API only.
- **Matching is glob, not substring** (`permissions.go:96-123`): the pattern compiles to
  `(?is)^…$` with `*` → `.*`, `?` → `.`, everything else `regexp.QuoteMeta`'d; `.` matches
  `\n` on purpose so an upstream tool name with a line break cannot slip past a deny rule
  (`permissions.go:105`); runs of `**` collapse first against backtracking
  (`permissions.go:97-99`); compiled patterns are cached (`permissions.go:89-94`).
- **Profiles narrow, never widen** (`profiles.go:10-40`): `deny` beats `allow`; a pattern
  containing `/` matches `server/command`, otherwise the command name alone
  (`profiles.go:42-47`); empty allow list = "only deny rules apply". A missing profile denies
  everything — a key naming a deleted profile is refused, not freed
  (`internal/mcpserver/permissions.go:61-63`). Parsing is strict: unknown fields (`denny`),
  empty patterns and duplicate names after trimming are errors (`profiles.go:55-109`).
- **`RateLimit`** (`ratelimit.go:15-22`): `PerMinute` per (client, tool), `Burst`
  (defaults to `PerMinute`), `PerTool` keyed `"server/tool"`. `Decode` rejects unknown fields
  — a `perminute` typo would silently remove the limit (`ratelimit.go:27-33`) — and nested
  `perTool` (`ratelimit.go:57-59`); a zero block is stored as the field's absence
  (`ratelimit.go:66-79`). It lives in the registry entry, is copied into the set's
  `servers.json`, and the proxy enforces it where calls happen (`ratelimit.go:10-13`).
- **Secrets** (`secrets.go:15-155`, `secrets_filter.go:1-581`): `Server.Secrets`
  (`secrets.go:15-33`) selects each `env`/`header` value through
  `appendSecretValues(name, value)` (`secrets_filter.go:22-57`): a secret field name
  (`isSecretFieldName` `secrets_filter.go:165-197` — `IsSecretName` tokens plus
  AUTH/COOKIE/COOKIES/SIG/SIGNATURE and API+KEY/KEYS/APIKEY/APIKEYS; the
  attribute segments `AUTH_MODE/TYPE/METHOD` and
  `COOKIE_PATH/DOMAIN/NAME/MAX/AGE/EXPIRES/SAMESITE` skip the AUTH/COOKIE
  segment, `secretFieldAttribute` `:198-216`), ≥4 chars (`minNamedSecretLen`
  `:11`). Authorization schemes are cut case-insensitively (`secretFieldValues`
  `:58-92`, `splitAuthScheme` `:93-108`): `Bearer` keeps only the token (a
  remainder under 4 chars keeps the full `Bearer <token>` line instead of a bare
  token), `Basic`/`Token`/`Digest` contribute the remainder and the original line,
  and a bare scheme word (`token`/`basic`/`digest`/`bearer`) is the value itself;
  cookie fields (`isCookieFieldName` `:109-120`, `appendCookieSecrets`
  `:121-152`) add the whole line, each `name=value` pair and each value;
  standard cookie attributes (`Path`, `Domain`, `Expires`, `Max-Age`, `SameSite`,
  `Secure`, `HttpOnly`, `Priority`, `Partitioned`) are skipped by
  `isCookieAttribute` `:153-164`. A
  secret name beats whitespace and stop-words, so any secret-named value ≥4 is
  masked whole. `Secrets()` also adds the credentials of `OAuth.RedirectURL`
  through `appendURLSecrets` (`secrets.go:29-31`), so a valid loopback redirect
  URL with userinfo or `?token=` is masked. Otherwise a URL (`://`) contributes credentials only
  (`appendURLSecrets` `:217-220` → `appendURLSecretsDepth` `:221-274`): an
  opaque outer address such as JDBC (`jdbc:postgresql://user:pass@host/db`)
  recurses into `u.Opaque` while it contains `://`, at most
  `maxURLOpaqueDepth` 3 levels (`:14`), then falls back to raw parsing; userinfo
  password raw and decoded (a
  password <4 masks the full URL and userinfo), token-like username
  (`secretURLUsername` `:318-334`, UUID or random token or known prefix),
  token path segments (`pathSegmentSecrets`
  `:335-353`: Slack tail, Telegram `bot<token>`; a UUID in the path stays
  visible) and secret-named query values
  raw and decoded; malformed URLs fall back to raw parsing
  (`appendRawURLSecrets` `:275-288`); host, port and clean paths stay visible.
  A scheme-less DSN `user:pass@tcp(host)/db` contributes the userinfo password
  raw and decoded (`appendDSNSecrets` `:380-391`, `rawDSNUserinfo` `:392-406`,
  `rawDSNPassword` `:407-417`; a password under 4 chars contributes the
  contextual `user:pass` pair instead of the bare password),
  `appendDecodedSecret` `:418-433`; `key=value`/quoted connection strings
  separated by `;` or whitespace contribute values under secret names
  (`appendKeyValueSecrets` `:434-482`). Otherwise a random token
  (`isRandomToken` `:529-581`: ≥16, no whitespace, not a URL/path/JSON value,
  stop-word `secretStopWords` `:498-528`, JWT shape `isJWT` `names.go:203-219`
  wins before hostname, IP/hostname/host:port/`isUUID`
  `names.go:240`; digit or mixed case, 32+ hex including letters only, or
  digit+letter at 32+, or entropy above `minRandomTokenEntropy` 3.5 `:13`;
  `_`/`-` allowed). Benign modes, URLs without credentials, paths, hosts,
  UUIDs and JSON strings stay visible. Deduped throughout (`appendUnique`
  `:487-497`). `${VAR}` values resolved for `env`/`header` values from the
  manager's chain are always appended (`SetRefSecrets`, `secrets.go:37-44`,
  normalized through `secretValue` `secrets.go:49-55`: trim, strip `Bearer `,
  drop <8, called from `expandServer`); `${VAR}` is already expanded by the
  time this runs (`Server.expandSecretsWith`, `config.go:712`).
  `ExplicitSecrets` (`secrets.go:69-95`) uses the same segment predicate
  (`explicitSecretName` `secrets.go:61-63` → `isSecretFieldName`) and parses
  the selected values exactly like the secret-named fields of `Secrets`
  (`secretFieldValues` schemes, Cookie pairs via `appendCookieSecrets`, same
  `minNamedSecretLen` 4), and is folded into `Secrets` (`secrets.go:15`), so
  `ExplicitSecrets ⊆ Secrets`; benign `production`, `application/json`,
  `MONKEY=banana_split` stay visible.
  `ScrubSecrets` (`secrets.go:103-123`) replaces passed values in text that leaves
  the process — child stderr, upstream errors, panel logs — applied by
  `internal/manager/prompt.go:112,119,122`: longest first (`:110-111`), 8+ bytes
  anywhere via `ReplaceAll`, shorter values only as a whole token with
  non-ASCII-alnum boundaries (`replaceSecretToken` `secrets.go:127-143`,
  `tokenBoundary` `:145-151`, `isASCIIAlnum` `:153-155`), so `root` leaves
  `rootfs` alone. An explicitly passed short value (OAuth clientSecret,
  resolved `${VAR}` in prompt, or env paths in the manager) is masked by the
  same rule, not by a generic whole-text replacement. What a client sees
  carries fingerprints, not tokens: `clientNames` and `keyProfiles`
  (`internal/manager/setconfig.go:195,216`).
- **Name and value predicates are shared.** `names.go` owns the tokenizer:
  `splitFieldName` (`names.go:275`) splits camelCase and non-alphanumeric separators,
  `IsSecretName` (`names.go:65`) matches whole-word tokens (`authorization`,
  `token(s)`, `secret(s)`, `key(s)`, `password(s)`, `passwd`, `pass`,
  `passphrase(s)`, `passcode(s)`, `pwd`, `pw`, `credential(s)`, `apikey(s)`,
  `privatekey`, `bearer`, …) and glued ALL-CAPS suffixes (`*PASSWORD`,
  `*PASSPHRASE`, `*PASSCODE`, `*CREDENTIAL`, `*SECRET`, `*TOKEN`, `*PWD`,
  `*PW`, `*PASS`; exceptions `COMPASS`/`BYPASS`/`SURPASS`/`TRESPASS`/
  `WINDPASS`, `secretNameSuffixExceptions` `names.go:54`), so
  `keywords`/`monkey` stay ordinary; `secrets_filter.go` reuses it with
  `splitFieldName`, `isHex` (`names.go:225`) and `shannonEntropy` (`names.go:258`).
  `IsSecretValue` (`names.go:90`) is the panel's explicit secret shape: a known token
  prefix, credentials in a `scheme://user:pass@host` or DSN `user:pass@host` address,
  or a 24+ character high-entropy token that is not an IP/host/host:port/UUID
  (`isUUID` `names.go:240`). The wide
  inventory for tool output and logs is `Server.Secrets` (above), not
  `secretValue` (`secrets.go:49-55`, 8+ chars, kept for refs).
  `mcpserver.scrubStructured` masks a value by its
  key's name; the panel masks by name or explicit value shape (`internal/manager/api.go:2458`).
  `ParseOAuth` decodes a server's `oauth` block and applies `validate` (object,
  callback port, secret only with `clientId`, and `redirectUrl` as `http://` on
  a loopback host — `127.0.0.1`, `localhost` or `::1` via `net.ParseIP`; a
  bad scheme/host is refused with `%s.redirectUrl: нужен http:// на
  loopback-адресе, получено %q`, `config.go:289-297`), with the URL masked by
  `ScrubSecrets(o.RedirectURL, appendURLSecrets(nil, o.RedirectURL))` before the
  message enters `ConfigError` (`config.go:292-293`; host/path stay visible, a
  password shorter than 4 masks the whole URL). The registry and `Load` agree.
  The panel's own external callback is not checked here.
- **`Check()` validates a copy.** `Server.Check` runs `validateSandbox` on a shallow copy
  with a copied `Sandbox`, so `setDefaults` and `ConfigError` never mutate the shared
  registry object (`config.go:953-968`); `Config.Usable()` is the serve gate — no
  `ConfigError` and `Enabled` (`config.go:1334-1343`).

- **R4 permissions cleanup (2026-12-31).** `DenyReasonFor` dropped its unused
  `serverServer` argument; server rules still match `serverCommand`, global
  rules `globalServer`, and nested sets pass root rules with
  `<rest>/<tool>`. Rules are unchanged; callers were updated in
  `config/permissions.go:37` and `mcpserver/permissions.go:73,120`.

## Flow
- **Read.** `Load(path)` (`config.go:1263`): read file → unmarshal the top-level shape
  with raw `permissions`/`rateLimit`/`profiles` (`config.go:1190-1203`) → expand
  `transport.authToken` or refuse a reserved `${VAR}` (`config.go:1207-1225`) → soft-parse
  `rateLimit`/`oauth`/`profiles` (`config.go:1240-1265`) and decode `permissions` strictly
  through `decodeGlobalPermissions` (`config.go:1399`; `json.Decoder` with
  `DisallowUnknownFields` + `validate` (`config.go:382`)) — a `permissions`
  defect fails `Load` → per server: `json.Unmarshal` (defect →
  `ConfigError`, `config.go:1277-1289`), then `PrepareForConnect` (`config.go:1013`),
  which is `expandSecretsWith` + `validate` on a copy → `*Config`.
- **Validate one server.** `validateSandbox` (`config.go:861-951`) fills `ConfigError` in
  order: missing name, reserved env name, unknown `expose` kind, transport inference and
  type rules, `cwd` outside stdio, sandbox defaults/limits and stdio-only, `untrusted`
  without sandbox, `untrusted` with `onUnavailable != deny`. Panel and browse are not
  trusted either: they call `PrepareForConnect` (`config.go:1013`) and report its
  `ConfigError`, which is why `probe`/`browse` and the set accept the same entries and
  fill the same sandbox defaults (`internal/manager/probe.go:37`,
  `internal/manager/browse.go:161`).
- **Apply policy on a call.** `mcpserver.gate` (`internal/mcpserver/permissions.go:52-65`):
  `config.DenyReason(global, server, server, command)` first, then the caller's profile from
  `cfg.Transport.KeyProfiles[stats.ClientKey(ctx)]`; no entry = "key without a profile",
  unrestricted by profile (`permissions.go:32-42`).
- **Write.** This package never writes; `manager.WriteSetConfig`
  (`internal/manager/setconfig.go:232-243`) renders registry state into
  `<dataDir>/sets/<id>/servers.json` atomically, 0600, `${VAR}` unexpanded
  (`setconfig.go:27-28`); the spawned process reads it back via `Load`.
- **Secret path at start.** `Server.Secrets()` (`secrets.go:15-33`, selected values
  per the Secrets bullet) collects the values and the process scrubs child output
  with them through `ScrubSecrets` (`secrets.go:103-123`, longest first; values under
  8 bytes only as a bounded whole token); the manager adds `${VAR}` values it resolved
  for `env`/header values via `SetRefSecrets` (`secrets.go:37-44`, `expandServer`), and no longer substitutes
  into `url`/`command`/`cwd` — parity with the set. `ReservedEnvName`
  (`config.go:608`) filters what the child may receive in `env`/`envAllow`
  (`internal/downstream/env.go`).

## Integration
- Imported by `internal/registry` (`validate.go:13`, `store.go:19`, `types.go:14` —
  `Server` is an alias of `config.Server`, `RateLimit`/`Profile` are embedded in set
  entries) and `internal/manager` (`api.go:28`, `setconfig.go:17`, `runtime.go:23`,
  `browse.go:18`, `oauth.go:13`, `prompt.go:19`).
- Imported by the proxy side — `internal/mcpserver` (`manager.go:23`, `permissions.go:12`,
  `ratelimit.go:14`, `resources.go:15`, `toolout.go:25`), `internal/downstream`
  (`connect.go:18`, `env.go:8`), `internal/sandbox` (`sandbox.go:21`).
- `cmd/mcprig`: `serve`/`stdio` load the flag-given path (`main.go:316,656`), `warm`
  loads its own (`warm.go:169`), the `access` test builds its own file
  (`access_test.go:38`), `doctor` loads the file read-only and reports per-server
  `ConfigError` (`doctor.go:235`).
- Disk in scope: the file the caller names (default
  `$XDG_CONFIG_HOME/mcprig/servers.json`) plus any absolute `{file:…}` it reads.
  `sets/<id>/servers.json` is written by `internal/manager/setconfig.go`, `registry.json`
  owned by `internal/registry`.
