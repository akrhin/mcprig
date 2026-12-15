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
externally supplied labels, computes `ms`, fills a `Call` (`stats.go:151-211`) with
a monotonic `seq` (`stats.go:68-72,166`) — the tie-breaker of the panel's
`(time, seq)` call cursor — and
a fixed label from `SetClientLabel` overrides the caller's own (`stats.go:143,167-170`,
used by stdio). Limits, all on external input:

| limit | value | effect |
| --- | --- | --- |
| `MaxLabelBytes` | 64 | client and tool labels, trailing rune repaired (`stats.go:27,61-62`) |
| `MaxCounters` | 4096 | real triples ≤ 4095, overflow collapses into `(прочее)` (`stats.go:32,169,178`) |
| `MaxLatencySamples` | 256 | per-counter reservoir, overwritten round-robin → percentiles describe recent traffic (`stats.go:22,191-196`) |
| `MaxMessageBytes` | 512 | error text kept in the tail ring (`stats.go:37,42`) |
| tail ring | 4096 (`TailCap`) | `NewRecorder(set, 0)` means `TailCap`; 4096 rows cover a day of a busy set, not the former 512 (`stats.go:34-37,135-143`) |

`P50`/`P95` are computed only while building a `Snapshot`, not per call
(`stats.go:322-323,345-346`); `Snapshot` sorts counters by client, server, tool and
returns the tail newest-first (`stats.go:305-342`). `SnapshotRedacted` replaces
client labels with `(аноним)` and drops error texts (`stats.go:324-326,335-338`).
`RecordThrottled` counts calls the rate limiter refused
(never seen by an upstream) per `server/tool` (`stats.go:214-226`); `SetSchema`
carries the `list_commands` weight in bytes and tokens at 4 bytes per token
(`stats.go:266-272`).

**Client identity (client.go).** Context carriers only: label, key fingerprint,
address, service-call mark, request Host. `Fingerprint` is 6 hex of `sha256(token)`, so the token
never reaches stats or a set config; it stays separate from the display label
because the rate limiter buckets by it — a caller cannot mint quotas by renaming
itself (`client.go:34-47`). `ServiceCallHeader` is `X-MCPRig-Caller: panel`, but
the claim alone hides nothing: the guard also requires `ServiceTokenHeader`
(`X-MCPRig-Service-Token`), compared in constant time with the set's
`transport.serviceToken`, so a key holder cannot suppress its own calls by
sending the claim (`client.go:80-107`, `httplisten.go:82-90,375-378`). The
request Host (`WithRequestHost`/`RequestHost`, `client.go:109-143`) is the
authority the client itself used: it makes the `/tool-out` marker absolute on a
wildcard bind, and an empty or malformed value is dropped.

**Disk format (history.go).** One writer goroutine is fed by a bounded channel
`queueSize = 1024`; a full channel drops the line and bumps `dropped` (surfaced as
`stats.dropped`), so a tool call never waits for disk
(`history.go:42,172-184,196-229`).

`cutRune` (`history.go:114`) is the one byte-limit helper: it cuts on a rune
boundary, and `cleanErrText` (`history.go:125`), `stats.cleanMessage` and
`stats.CleanLabel` call it instead of repeating the loop (`stats.go:41,54`).

| file | contents | retention |
| --- | --- | --- |
| `raw-YYYY-MM-DD.jsonl` | one `rawLine` per call: `{time, client, server, tool, ms, failed, err}`; `err` single-line, ≤ 300 bytes (`history.go:96-128`) | today + 7 previous days |
| `queries-YYYY-MM-DD.jsonl` | one `QueryLine` per `search_tools` call: `{time, client, query, server, limit, hits, top, dense, dense_error, rerank, rerank_error, ms}` — query text only (trimmed, capped at 4096 bytes), never tool parameters (`queries.go:18-31`) | 30 days (`QueryDays = 30`, `history.go:40-41`): rotation keeps today through today-29 and skips malformed names |
| `day-YYYY-MM-DD.json` | `dayFile{day, triples}`; `Triple` = `{client, server, tool, calls, failures, totalMs, hist, lastMs}` (`history.go:82-91,130-135`) | 30 days, then folded into the month |
| `month-YYYY-MM.json` | `monthFile{month, days map[date][]Triple}` — per-day triples, so a repeated fold overwrites instead of doubling (`history.go:137-142`) | forever |

`hist` has 14 fixed buckets, bounds `1,2,5,10,20,50,100,200,500,1000,2000,5000,10000,∞`
(`history.go:52-55`), and a percentile taken from it is the bucket midpoint
(`history.go:69-79`). `Rotate` is idempotent: completed days get a day file
(skipped when one exists), days older than `DayDays-1` fold into their month and
are removed, raw journals older than `today-7` are deleted, and query journals
older than `QueryDays` are deleted (`history.go:318-379`, cutoff `today-29` at
`history.go:373-379`).
It runs at start and every `rotateEvery = 24h` (`history.go:47,209-229`), and per
set directory when the panel starts (`internal/manager/api.go:195-204`).
`TailFromDir` reads raw today..today-6 for a stopped set: tail plus
exact-percentile counters (`history.go:442-494`); a stopped journal has no
recorder seq, so `TailFromDir` numbers rows with `seqOf` — the day file's
ordinal in the high 32 bits and the line number in the low 32 (`history.go:549-553`)
— so a number survives a restart and midnight; `timeNow` (`history.go:556`) is
the clock the tests move across midnight.

**Period queries (history_query.go).** `Query{Period, Bucket, Server, Tool,
Client}`; periods `today`, `7d`, `30d`, `archive` (`history_query.go:15-30`).
One `bundle` accumulates totals, tools, servers, clients, series and by-set rows
in one pass over the files (`history_query.go:202-291`). `today` and `7d` read raw
journals and give exact percentiles from a value→count map (`approx=false`); `30d`
reads day files (raw for unfolded days) and `archive` reads month files plus
unfolded day files, both reporting bucket midpoints (`approx=true`)
(`history_query.go:372-411,159-199,510-568`). Series step is `hour` by default
for today/7d, `day` for 30d, `month` for archive; `bucket=hour|day|month`
overrides it (`history_query.go:417-425`). `bySet` rows exist only through
`QuerySets` (each directory carries its set name), and a set with no calls is
omitted, not zeroed (`history_query.go:237-242,341-347`). Parsed files are cached
by `mtime`+`size` under a global mutex; at `cacheMax = 4096` the oldest quarter
by the files' own `mtime` is evicted before the new entry goes in, so fresh
entries survive the overflow instead of the whole map being dropped
(`history_query.go:419-480`); files carry no set name — `rawLine`/`Triple` have no
such field, the set comes from the `Source` (`history_query.go:239-242`).

## Flow

1. `internal/mcpserver/entry.go:826` records a real tool call as
   `m.Stats.Record(label, server, tool, duration, err)`; `manager.go:762` records
   the proxy's meta-tools on the pseudo-server `"mcprig"`. Both first check
   `stats.ServiceCall(ctx)`; identity (key fingerprint, service-call mark, caller
   address, request Host, client label) is in the request context from `httplisten.go:374-397`.
2. `Recorder.Record` updates counters, reservoir and tail ring, then hands the
   line to `History.Record` (non-blocking enqueue) and returns; the history
   goroutine appends it to the file of the call's own day, switching at midnight
   (`history.go:232-248`).
3. `Recorder.RecordQuery` queues a `search_tools` line into the same goroutine
   (`history.go:204-217`, `stats.go:222-229`): the query journal shares the
   writer, the queue limit and the shutdown drain with the call history, and a
   write failure is logged once per process (`history.go:227-235`). No history
   attached — no journal.

Outward:

- `GET /stats` on the set → `SnapshotRedacted` for every caller; the full
  `Snapshot` only when the request carries `X-MCPRig-Caller: panel` and
  `X-MCPRig-Service-Token` matching `transport.serviceToken` in constant time.
  A missing token or a bad proof gets the redacted snapshot; the caller's `/mcp`
  tool calls are recorded as usual, while the `/stats` GET itself is not a stats
  entry; JSON (`httplisten.go:209-229`).
- Panel `GET /api/calls` polls running sets' `/stats` in parallel with a 2 s
  timeout, stopped sets through `TailFromDir`, redacting an open set's disk tail
  (`internal/manager/calls.go:66-129`); `GET /api/stats` answers `QuerySets` over
  `sets/<id>/stats` with `bySet` and `unreachable`
  (`internal/manager/stats.go:25-80`).

## Integration

Consumers: `internal/mcpserver` (Recorder owner, `Record`, `SetSchema`,
`RecordThrottled`), `internal/httplisten` (`/stats`), `internal/manager` (`stats`,
`calls`, `api`, `health`, `setconfig`) and `cmd/mcprig`.

Directories on disk: a managed set writes `<data-dir>/sets/<id>/stats/`
(`internal/manager/stats.go:78`); a standalone `serve` writes `<dir of
servers.json>/stats` (`cmd/mcprig/main.go:277-284`); stdio writes
`<data-dir>/stdio/stats` with the fixed client label `stdio`
(`cmd/mcprig/main.go:496,533`). Files are `0600`, the directory `0700`; beyond the
standard library the only dependency is `internal/atomicfile` for day/month writes
(`history.go:31,442-448`), tests sitting beside the sources.
