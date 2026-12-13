# internal/selfupdate/

## Responsibility

Checks GitHub for a newer mcprig release and installs its binary over a target
path: latest-release lookup, version comparison, asset selection, sha256
verification and atomic replacement. No CLI, no panel, no scheduling — a caller
decides when to run it.

## Design

- **Version comparison** (`selfupdate.go`, `CompareVersions`/`parseVersion`):
  dotted numeric `major.minor.patch`, leading `v` allowed. Exactly three
  components: `dev`, `0.9` and suffixes such as `0.9.5-baseline` are errors, not
  a "zero patch".
- **Client** (`New`): `Repo`, `API`, `Token`, `HTTP` and `Version` all default in
  one place. `Version` feeds `User-Agent: mcprig/<version>` (empty → `mcprig/dev`)
  and is reported as `Result.From`.
- **Latest** (`Latest`): `GET {API}/repos/{Repo}/releases/latest` with
  `Accept: application/vnd.github+json`; `Authorization: Bearer` only when a
  token is set. Non-200 fails with the status in the message. `draft` and
  `prerelease` fail closed even though GitHub's "latest" should not return them.
  `Tag` keeps the tag as served, `Version` strips the leading `v`.
- **Asset choice** (`pickAssets`): the archive must be
  `mcprig_*_<GOOS>_<GOARCH>.tar.gz` and `checksums.txt` must be present; the URL
  always comes from `browser_download_url`, never rebuilt from the tag. A miss
  names `runtime.GOOS`/`runtime.GOARCH`.
- **Apply** (`Apply`), in order: `Lstat` of the target (a symlink is refused —
  the replacement would land on the link's directory, not where the user points);
  download the archive (128 MiB cap) and `checksums.txt` (1 MiB cap); require an
  exact sha256 line for the archive's own basename (both `hash  name` and
  `hash *name`); extract; `atomicfile.WriteExecutable`.
- **Extraction** (`extractBinary`): `compress/gzip` + `archive/tar` over a bytes
  reader. Every entry path is cleaned and absolute paths or `../` escape are
  refused; only the entry whose cleaned name is exactly `mcprig` is taken, and
  only when it is a regular file. Other entries (README, deploy units,
  directories) are ignored. The binary is capped at 256 MiB and must be
  non-empty.
- **Failure contract**: everything is verified before the target is touched, so
  a bad checksum, bad archive or missing asset leaves the old binary in place.
  A write failure is wrapped with the target path; the CLI adds the repair hint.

## Flow

`New(Client)` → `Latest(ctx)` → caller compares versions → `Apply(ctx, rel,
target)` → `Result{From, To, Path}`, or the first error (request, status, JSON,
asset selection, download limit, checksum, tar shape, empty binary, symlink,
write).

## Integration

- `internal/atomicfile/atomicfile.go` — `WriteExecutable` (0755, temp + rename,
  fsync of file and directory).
- Callers (separate lanes): `cmd/mcprig` for a `self-update` command and the
  panel for a check-and-install action.
- External: standard library only (`net/http`, `crypto/sha256`, `archive/tar`,
  `compress/gzip`); the network is GitHub's REST API and release asset URLs.
