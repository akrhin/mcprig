# internal/toolout/

## Responsibility

Owns the `tool-out` directory: where truncated answers are saved, how long they
live, and the sweep (`toolout.go:1-2`). **It does not truncate** — the cut lives
in `internal/mcpserver/toolout.go`; this package supplies the directory, the
`.owner` and `.raw` sidecars and the retention policy.

**Why the names coincide.** `toolout` here and `toolout.go` there are both about
the same `tool-out` directory: this package ages the files out, that file writes
them. Renaming the package was rejected — 9 importing files, 24 call sites and 34
doc mentions for no behaviour change — so the split is named in both places
instead.

## Design

- **Layout.** `Base()` = `$MCPRIG_DATA_DIR`, else `platform.DefaultStateDir()`
  (`:60-67`) — never `os.TempDir()`, which every local user can write and where
  a planted symlink could redirect the sweep. `Dir(base)` = `<base>/tool-out`
  (`:70`). A set's is `<base>/sets/<id>/tool-out`; `dirs` returns both because
  the panel sweeps the sets it supervises (`:185-206`), and only includes a
  directory whose path segments are real directories owned by the current user
  with no symlink (`realSubdir` `:209-223`).
- **Defaults** (`:22-35`): `DefaultTTL = 24h`, `DefaultMax = 256<<20`
  (268435456 bytes per directory), `Interval = 10m` (measured ~2 MiB/h per chatty
  server — hourly let the cap overshoot), `minAge = 5m`.
- **Env and transport overrides** (`FromEnv` `:74-103`, `ApplyTransport`
  `:105-128`): `MCPRIG_TOOLOUT_TTL` (`time.ParseDuration`) and
  `MCPRIG_TOOLOUT_MAX` (`ParseSize`, `:138-159`: B/K/KiB/M/MiB/G/GiB, binary,
  overflow guard `(1<<62)/mult`). The environment sets the process default;
  non-empty `transport.toolOutTtl`/`transport.toolOutMax` from the set's
  `servers.json` win over it — the panel's env does not reach its child — and a
  bad value warns, keeping the previous value. A bad env value warns too; the
  default wins.
- **Ownership.** `AnonymousOwner = "anonymous"` (`:44`); `OwnerPath(dump)` =
  `<name>.owner` (`:49`), one line the writer (`internal/mcpserver`) fills with
  the caller's key fingerprint and the dump's own token. `ownedBySelf`
  (`owner_unix.go:13`) compares the uid on Unix; on non-Unix
  (`owner_other.go:8`) it trusts OS ACLs and returns true; symlinks and path
  shape are checked everywhere.
- **Directory creation.** `EnsureDir` (`:226-240`) creates `0700` with
  `MkdirAll`, then `Lstat`s the result: a symlink or non-directory and an
  unowned directory are refused, and only the owner's own directory gets
  `platform.ProtectDir`. `TrustedDir` (`:247-266`) is the read-side gate used
  by nested restore: real directory (not a symlink), owner, permissions without
  group/other (`securePerm`), returning the `EvalSymlinks` path.
- **Sweep** (`Sweep` → `sweepDir`, `:169-182`, `:265-348`): skip dirs and
  non-regular or foreign-owned files (Lstat, never follow a symlink, `:293-303`);
  `*.owner` or `*.raw` without its `.txt` is removed (`:304-316`, sidecars die
  with their dump; R10 adds orphan `.raw` sweep); files older than `TTL` go
  with their `.owner`/`.raw` (`:320-327`, `RawPath` `:54`,
  `RawDumpKind` `:57`, `DumpKindHeader` `:61`); over `Max`,
  oldest first but nothing younger than `minAge` — a client may still be about
  to read it (`:328-340`). A read failure of a supervised set's `tool-out` and a
  failed removal (through the seams `readDirHook` `:263` = `os.ReadDir` and
  `removeFileHook` `:260`, prod `removeFile` `:252`) surface from
  `sweepDir`/`Sweep` while other directories still sweep
  (`TestSweepReportsUnreadableSetDir` injects a `readdir` `fs.PathError` via
  `readDirHook` for Windows parity, `TestSweepReportsRemoveFailure`); `Usage`
  returns that read error instead of a silent clean pass, and `sweepAndLog`
  logs the `tool-out: чистка` warning.
- **Run** (`:350-369`) sweeps immediately then on a ticker (`Interval` when
  `<= 0`), logs removals, closes the channel on exit. **Usage** (`:383-406`) sums
  size/count across `dirs(base)` and returns the oldest mtime; `fs.ErrNotExist`
  when there is no `tool-out`; `.raw` sidecars are ignored in the count/size.
- **The cut itself** (`internal/mcpserver/toolout.go`): `defaultMaxBytes = 32768` (`:41`),
  `maxAllowedBytes = 1048576` (`:43`). `truncateResult` (`:70-81`) dispatches structuredContent / text-only / raw.
  With `structuredContent`, the cap bounds the compact JSON of the returned `structuredContent`: if it fits and
  text `Content` is larger, only the text is cut (`truncateTextAnswer` `:215`) with the original `StructuredContent`
  kept and the full original text in the dump; non-text `Content` goes to the raw envelope fallback. If the compact
  structuredContent exceeds the cap, the full compact JSON streams to a dump (`spillWriter` `:461`,
  `<16 hex>.txt`, `0600`, `O_EXCL`, `.owner` fingerprint plus per-dump token and for full raw `CallToolResult`
  dumps a `.raw` sidecar `call_tool_result_v1` written before `.owner` (`.owner` is the publication point);
  text spills get no `.raw`; `createToolOut` `:539`, `filepath.Abs` for local paths) and `truncateStructuredTree` (`toolout_truncate.go:44`) either shrinks array
  lengths incrementally (`fitIncremental` `:169`, exact fallback `:69`) with the `_mcprig_truncated` header
  (`original_bytes`, `returned_items`, `total_items`, `ref`, local `local_path`) or returns `ok=false` for a non-map
  root / non-fitting skeleton, in which case the caller answers text-only (`StructuredContent` nil) from the compact
  JSON. Text-only (`truncateTextResult` `:207`) keeps a UTF-8/word-boundary head plus marker
  `\n[обрезано: %d из %d байт, ...]`; raw fallback (`truncateRawResult` `:226`) streams the JSON envelope.
  Marker and locality come from `locateToolOut` (`:316`), `toolOutTarget.marker` (`:334`) and `toolOutURL` (`:375`);
  `toolOutRef` (`:366`) is kept for tests, not production. Local clients (stdio/no addr, loopback, `localhost`, or a
  same-host peer matching the accepted socket's local address via `isLocalClient` `:273`) get the absolute path /
  `local_path`; remote clients get only the `/tool-out/...?...` URL or the "недоступен" text.

## Flow

`FromEnv` → `ApplyTransport` → `Run`; `Sweep(base, cfg, now) → (Report{Removed,
Freed}, error)`; `Run(ctx, base, cfg, interval, log) → <-chan struct{}`;
`Usage(base) → (size, count, oldest, fs.ErrNotExist)`.

## Integration

- `cmd/mcprig/main.go:254-275` (`startToolout`) sweeps in stdio mode;
  `internal/manager/api.go:387-393` sweeps for the panel and its sets;
  `cmd/mcprig/doctor.go:602-613` prints the `tool-out:` line.
- `internal/mcpserver/toolout.go` writes dumps into `toolout.Dir` + `.owner`/`.raw`
  after `toolout.EnsureDir`; `internal/httplisten/httplisten.go` reads them
  back (serving `X-Mcprig-Dump-Kind` from `.raw`); `internal/manager/setconfig.go:51-57,128-129` ties export lifetime to the
  same TTL.
- External: filesystem only (`os.ReadDir`, `os.Lstat`, `os.Remove`, `os.MkdirAll`).
