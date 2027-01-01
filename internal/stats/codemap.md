# internal/stats/

## Responsibility

Per-client call accounting for one set process, in two tiers: **memory** —
counters per `(client, server, tool)` and a ring of the last calls, read by the
panel through the set's `GET /stats` (`stats.go:100` `Recorder`); **disk** —
every call mirrored to a JSONL journal plus day/month aggregates, so a period
breakdown survives a set restart (`history.go:3-14`).

A "client" is a stdio harness name, or for HTTP a key fingerprint plus the
`User-Agent` product token (`client.go:147`). Tokens are deliberately not counted:
MCP answers carry no standard usage field (`stats.go:8-9`). Calls the panel makes
to its own set are counted nowhere (`client.go:80-107`).

## Design

**Recorder (stats.go).** `Recorder` is mutex-guarded: `Record` cleans both
externally supplied labels, computes `ms`, fills a `Call` (`stats.go:73`) value in `Record` (`stats.go:158`) with
a monotonic `seq` (`stats.go:68-72,166`) — the tie-breaker of the panel's
`(time, seq)` call cursor — and
a fixed label from `SetClientLabel` overrides the caller's own (`stats.go:150,167-170`,
used by stdio). Limits, all on external input:

| limit | value | effect |
| --- | --- | --- |
| `MaxLabelBytes` | 64 | client and tool labels, trailing rune repaired (`stats.go:27,61-62`) |
| `MaxCounters` | 4096 | real triples ≤ 4095, overflow collapses into `(прочее)` (`stats.go:32,169,178`) |
| `MaxLatencySamples` | 256 | per-counter reservoir, overwritten round-robin → percentiles describe recent traffic (`stats.go:22,191-196`) |
| `MaxMessageBytes` | 512 | error text kept in the tail ring (`stats.go:42,42`) |
| tail ring | 4096 (`TailCap`) | `NewRecorder(set, 0)` means `TailCap`; 4096 rows cover a day of a busy set, not the former 512 (`stats.go:34-37,135-143`) |

`P50`/`P95` are computed only while building a `Snapshot`, not per call
(`stats.go:322-323,345-346`); `Snapshot` sorts counters by client, server, tool and
returns the tail newest-first (`stats.go:305-342`). `SnapshotRedacted` replaces
client labels with `(аноним)` and drops error texts (`stats.go:324-326,335-338`).
`RecordThrottled` counts calls the rate limiter refused
(never seen by an upstream) per `server/tool` (`stats.go:214-226`); `SetSchema`
carries the `list_commands` weight in bytes and tokens at 4 bytes per token
(`stats.go:266-272`). `Recorder.Record` applies `CleanLabel` to `server` as well
(`mx/mcpserver` `recordLocalRefusal` already masks `server`/`tool`/`client`/msg
with the set's secrets and OAuth); local refusals of `invoke_command` and
`invoke_many` entries record one `failed: true` row with `<reason>: <scrubbed
cause>` (12 reasons, `ServiceCall` excluded, `raw.err` 300 bytes, tail message
512 bytes, input limits 256/512, `raw.ms` from handler/entry start; `latencies`
include refusal waits).

**Client identity (client.go).** Context carriers only: label, key fingerprint,
address, service-call mark, request Host. `Fingerprint` is 6 hex of `sha256(token)`, so the token
never reaches stats or a set config; it stays separate from the display label
because the rate limiter buckets by it — a caller cannot mint quotas by renaming
itself (`client.go:34-47`). `ServiceCallHeader` is `X-MCPRig-Caller: panel`, but
the claim alone hides nothing: the guard also requires `ServiceTokenHeader`
(`X-MCPRig-Service-Token`), compared in constant time with the set's
`transport.serviceToken`, so a key holder cannot suppress its own calls by
sending the claim (`client.go:80-107`, `httplisten.go:94-100,457-460`). The
request Host (`WithRequestHost`/`RequestHost`, `client.go:109-143`) is the
authority the client itself used: it makes the `/tool-out` marker absolute on a
wildcard bind, and an empty or malformed value is dropped.

**Disk format (history.go).** One writer goroutine is fed by a bounded channel
`queueSize = 1024`; a full channel drops the line and bumps `dropped` (surfaced as
`stats.dropped`), so a tool call never waits for disk
(`history.go:43,173-185,197-230`).

`cutRune` (`history.go:130`) is the one byte-limit helper: it cuts on a rune
boundary, and `cleanErrText` (`history.go:141`), `stats.cleanMessage` and
`stats.CleanLabel` call it instead of repeating the loop (`stats.go:59,54`).

| file | contents | retention |
| --- | --- | --- |
| `raw-YYYY-MM-DD.jsonl`, `raw-YYYY-MM-DD.N.jsonl` | one `rawLine` per call: `{time, client, server, tool, ms, failed, err}`; `err` single-line, ≤ 300 bytes (`history.go:97-129`). The first segment has no suffix; at `rawSegmentMax = 32 MiB` the day continues in `.1`, `.2`, … segments of ≤ 32 MiB; the day's total across segments is capped by `rawDailyMax = 256 MiB`, after which lines drop into `stats.dropped` with one `Warn` per day — the used size is computed from disk segments so a restart does not reset it (`rawSegments`, `rawDayOf`, `rawDayBytes`, `rawWriter.drop`) | today + 7 previous days — every segment of each day |
| `queries-YYYY-MM-DD.jsonl` | one `QueryLine` per `search_tools` call: `{time, client, query, server, limit, hits, top, dense, dense_error, rerank, rerank_error, ms}` — query text only (trimmed, capped at 4096 bytes), never tool parameters (`queries.go:18-43`). Daily budget `queryDailyMax = 64<<20` (`queries.go:22`, seam `queryMaxDailyBytes` `queries.go:25`): over it lines are dropped via `queryWriter.drop` (`queries.go:96`), counted in `stats.dropped`, with one `Warn` per day; used bytes are read from the day file on disk after a restart (`queryDayBytes`, `queries.go:111`); `history.go:279` passes `dropped` and `log` to the writer | 30 days (`QueryDays = 30`): rotation keeps today through today-29 and skips malformed names |
| `day-YYYY-MM-DD.json` | `dayFile{day, triples}`; `Triple` (`history.go:101`) = `{client, server, tool, calls, failures, totalMs, hist, lastMs}` (`history.go:101-110,131-136`) | 30 days, then folded into the month |
| `month-YYYY-MM.json` | `monthFile{month, days map[date][]Triple}` — per-day triples, so a repeated fold overwrites instead of doubling (`history.go:138-143`) | forever |

`Rotate` folds a finished day from all its segments in numeric order
(`sortRawSegmentPaths`, not lexicographic); an existing `day-*.json` counts as
folded only after `readDayFile` (`history.go:848`) returns a valid file for that
day — a corrupt or foreign-day file is rebuilt from raw with a warning, and when
reading raw or writing the day file fails the day's raw segments are kept
(`keepRaw`) for a later rotation and the error is collected with
`errors.Join`, as are file-removal failures. `History`
accumulates drain/close/journal errors under `errMu` and returns them from
`Close` (logged via `recordErr`); `queryWriter.close` returns the close error,
and `queryWriter.write` returns `w.close()`'s error when the day changes (like
`rawWriter`), so a day rollover failure is not swallowed.
Queue drops and daily-budget drops both increment `dropped` (`stats.dropped`);
the query journal's own daily budget is `queryDailyMax = 64 MiB`
(`queries.go:22`, seam `queryMaxDailyBytes` `queries.go:25`), enforced in
`queryWriter.write` (`queries.go:58`) with `queryWriter.drop` (`queries.go:96`)
logging one `Warn` per day and `queryDayBytes` (`queries.go:111`) restoring the
count from disk after a restart (`TestQueriesLogRespectsDailyBudget`).

`hist` has 14 fixed buckets, bounds `1,2,5,10,20,50,100,200,500,1000,2000,5000,10000,∞`
(`history.go:53-56`), and a percentile taken from it is the bucket midpoint
(`history.go:70-80`). `Rotate` is idempotent: completed days get a day file
(valid existing ones skipped, corrupt/foreign ones rebuilt from raw), days older
than `DayDays-1` fold into their month and
are removed, raw journals older than `today-7` are deleted, and query journals
older than `QueryDays` are deleted (`history.go:319-380`, cutoff `today-29` at
`history.go:374-380`).
It runs at start and every `rotateEvery = 24h` (`history.go:48,210-230`), and per
set directory when the panel starts (`internal/manager/api.go:195-204`).
`TailFromDir` reads raw today..today-6 for a stopped set (all segments of each
day) in reverse, newest segment first, through `scanRaw` (`history.go:615`, one
pass per segment): it keeps at most `limit` rows in a min-heap ordered by
`tailRowBefore` (`history.go:779,779,794,808`), accumulates counters per
segment in `local` and merges groups once (`mergeGroups` `history.go:819`), so
memory is O(limit) plus one segment, not the whole week; with `limit <= 0` all
rows are kept. It returns tail plus exact-percentile counters and a joined
error for existing files that could not be read or parsed, while a missing
directory is empty without error (`history.go:683-767`); a stopped journal has
no recorder seq, so `TailFromDir` numbers rows with `seqOf` — the day file's
ordinal in the high 32 bits and the running line number across the day's
segments in the low 32 — so a number survives a restart and midnight; `timeNow`
is the clock the tests move across midnight (`history_tail_bound_test.go`).

**Period queries (history_query.go).** `Query{Period, Bucket, Server, Tool,
Client}`; periods `today`, `7d`, `30d`, `archive` (`history_query.go:15-30`).
One `bundle` accumulates totals, tools, servers, clients, series, by-set rows
and read errors in one pass over the files (`history_query.go:202-291`).
`today` and `7d` read raw segments and give exact percentiles from a
value→count map (`approx=false`); `30d` reads day files (raw for unfolded days,
and raw fallback with an explicit warning when a day file is corrupt and raw
exists, `readLast30` `history_query.go:577`); `archive` reads month files,
unfolded day files and uncovered raw days of long-stopped sets
(`readMonths` `history_query.go:605`), each day once with month over day over
raw precedence and the same corrupt-day fallback; both report bucket midpoints
(`approx=true`). Series step is `hour` by default for today/7d, `day`
for 30d, `month` for archive; `bucket=hour|day|month` overrides it. `bySet`
rows exist only through `QuerySets` (each directory carries its set name), and
a set with no calls is omitted, not zeroed. `Result.Errors` lists history files
that exist but failed to read/parse (`<set>: <file>: <err>`) while readable data
is still returned; `cached`/`loadRaw`/`loadDay`/`loadMonth` distinguish a
missing file (`nil, nil`) from an unreadable/corrupt one (`nil, err`) and never
cache a failure. Parsed files are still cached by `mtime`+`size` under a global
mutex (`fileCache`/`cached` `history_query.go:453-502`); the cache is bounded in
count at `cacheMax = 4096` (`:446`) and in on-disk bytes at
`cacheMaxBytes = 64 << 20` (`:451`), tracking `fileCache.bytes`; a single file
larger than the byte cap is not cached, and when either cap would be exceeded
the oldest quarter by the files' own `mtime` is evicted (`evictOldest` `:508`,
returning freed bytes) before the new entry goes in; files carry no set name —
the set comes from the `Source`.

- **R4 unified validation (2026-12-31).** `readDayFile`/`readMonthFile`/
  `validateDayFile`/`validateMonthFile` (`history.go:846-937`) validate syntax,
  required fields, date/month match and non-null `triples` (`[]` valid) for
  rotation, month rollup and queries; invalid/wrong-day files rebuild/fall
  back to raw, while raw segments remain byte-identical until a day write is
  confirmed. `readLast30`/`readMonths` (`history_query.go:569,597`) use the same
  validated loaders and keep uncovered raw days in the archive.

## Flow

1. `internal/mcpserver/entry.go:826` records a real tool call as
   `m.Stats.Record(label, server, tool, duration, err)`; `manager.go:762` records
   the proxy's meta-tools on the pseudo-server `"mcprig"`. Both first check
   `stats.ServiceCall(ctx)`; identity (key fingerprint, service-call mark, caller
   address, request Host, client label) is in the request context from `httplisten.go:451-477`.
2. `Recorder.Record` updates counters, reservoir and tail ring, then hands the
   line to `History.Record` (non-blocking enqueue) and returns; the history
   goroutine appends it to the file of the call's own day, switching at midnight
   (`history.go:233-249`).
3. `Recorder.RecordQuery` queues a `search_tools` line into the same goroutine
   (`history.go:205-218`, `stats.go:222-229`): the query journal shares the
   writer, the queue limit and the shutdown drain with the call history, and a
   write failure is logged once per process (`history.go:228-236`). No history
   attached — no journal.

Outward:

- `GET /stats` on the set → `SnapshotRedacted` for every caller; the full
  `Snapshot` only when the request carries `X-MCPRig-Caller: panel` and
  `X-MCPRig-Service-Token` matching `transport.serviceToken` in constant time.
  A missing token or a bad proof gets the redacted snapshot; the caller's `/mcp`
  tool calls are recorded as usual, while the `/stats` GET itself is not a stats
  entry; JSON (`httplisten.go:213-233`).
- Panel `GET /api/calls` polls running sets' `/stats` in parallel with a 2 s
  timeout, stopped sets through `TailFromDir`, redacting an open set's disk tail
  (`internal/manager/calls.go:66-129`), adding `errors` for stopped-set journal
  read failures; `GET /api/stats` answers `QuerySets` over `sets/<id>/stats`
  with `bySet`, `unreachable` and `errors` (missing dir vs unreadable/corrupt
  file, partial data, reasons scrubbed of absolute data-dir paths and secrets
  via `scrubClientError`/`scrubErrors`) (`internal/manager/stats.go:27-105`).

## Integration

Consumers: `internal/mcpserver` (Recorder owner, `Record`, `SetSchema`,
`RecordThrottled`), `internal/httplisten` (`/stats`), `internal/manager` (`stats`,
`calls`, `api`, `health`, `setconfig`) and `cmd/mcprig`.

Directories on disk: a managed set writes `<data-dir>/sets/<id>/stats/`
(`internal/manager/stats.go:78`); a standalone `serve` writes `<dir of
servers.json>/stats` (`cmd/mcprig/main.go:297-304`); stdio writes
`<data-dir>/stdio/stats` with the fixed client label `stdio`
(`cmd/mcprig/main.go:520,533`). Files are `0600`, the directory `0700`; beyond the
standard library the only dependency is `internal/atomicfile` for day/month writes
(`history.go:35,855`), tests sitting beside the sources.
