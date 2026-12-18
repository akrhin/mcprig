# internal/safepath/

## Responsibility

Two shape checks for values that come from the request or the config and end up
in a filesystem path: `Name` — one path segment, `Path` — a path to read.

## Design

- `Name(s)` (`safepath.go:21`) is exactly the registry's rule,
  `^[a-z0-9][a-z0-9_-]{0,63}$` (`safepath.go:17`): the same text that gates set
  names and ids. Set names, server names and directory names all pass it or are
  refused.
- `Join(root, segments ...string)` (`safepath.go:26`) cleans the root, requires
  every segment to pass `Name`, joins them with `filepath.Join` and re-checks
  that the result stays under the root by a separator-terminated prefix
  (`safepath.go:39-50`). A root that already ends in a separator (Unix `/`,
  Windows `C:\`) does not get a second one: `C:\\` would reject every path
  inside the drive.
- `Path(p)` (`safepath.go:56`) demands absolute, no `..` element, no control
  characters. It is meant to run **before** `filepath.Join`: after the join,
  `Clean` has already folded `..` away and there is nothing left to check.
  (For a path built by `filepath.Join` the fold happens at build time — join with
  string concatenation or check the raw value.) On Windows both `\` and `/`
  split the path into elements, so `C:/a/../b` is rejected as well
  (`safepath.go:62-65`).
- **Why its own package.** The rule is needed by `internal/registry` (names and
  ids), `internal/manager` (stats directory per set) and `internal/stats` (paths
  built from a set directory). None of them may import another, so the check
  lives below all three and imports nothing but the standard library — no cycle
  in any order.

## Flow

Pure functions: value in, verdict out. Callers decide what a refusal means —
empty string and a log line (`manager.statsDir`), or "file absent"
(`stats.cached`, `sandbox.bind` errors).

## Integration

- `internal/registry/validate.go:144,434`, `internal/registry/store.go:135` —
  server names and set ids.
- `internal/manager/oauth.go:111`, `internal/manager/runtime.go:609,622,631`,
  `internal/manager/setconfig.go:236`, `internal/manager/probe.go:122` —
  `Join` builds paths under `sets/<id>`.
- `internal/manager/stats.go:110` — `statsDir` returns `""` and logs a warning.
- `internal/stats/history_query.go:457` — `cached` treats a bad path as a missing
  file.
- `internal/sandbox/sandbox.go:173` — mount path after `filepath.Clean`.
