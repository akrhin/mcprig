# statistics-history Specification

## Purpose

Defines what a set counts and keeps about its calls: the identity and label of
a client, per-`(client, server, tool)` counters with p50/p95, the in-memory ring
of recent calls, the on-disk journal and its day/month aggregates with their
retention, the non-blocking write queue, the `search_tools` query journal, and
the period and cursor views the panel builds on top of them. The `/stats`
endpoint, its redaction and the panel service proof are defined in the
`set-http` spec; the panel routes that expose this data are listed in
`panel-control-plane`, and this spec fixes the data guarantees behind them.

## Requirements

### Requirement: Client label

Every recorded call SHALL be attributed to one client. In stdio mode the label
MUST be `stdio`, because the transport is the only client the process has. In
HTTP mode the label MUST come from the matched access key: the key's
owner-given label when it has one, otherwise `key:<mark>` — six hex digits of
the token's sha256 — followed by the User-Agent product token. An open set has
no key, so its label MUST be the User-Agent product token.

#### Scenario: stdio has one client

- **WHEN** a tool is called over stdio
- **THEN** every counter and tail row carries the label `stdio`

#### Scenario: A named key keeps its name

- **WHEN** a key issued with the label `hermes` calls over HTTP without `_meta` `clientInfo`
- **THEN** the call is counted under `hermes`

#### Scenario: Two harnesses on one key stay apart

- **WHEN** two HTTP callers present the same key without a key label and send different User-Agent product tokens
- **THEN** they appear as different client labels that share the same key mark

#### Scenario: An open set is labelled by the caller

- **WHEN** an open set receives a request with `User-Agent: opencode/1.2`
- **THEN** the call is labelled `opencode`

### Requirement: Announced client name

A `_meta` `clientInfo` sent by the caller MUST name the client in place of the
transport label. On a `key:<mark>/<user-agent>` label it MUST replace only the
User-Agent part and keep the key mark; on an owner-given key label it MUST
replace the label whole. An empty label MUST fall back to `unknown`.

#### Scenario: A stateless caller announces itself

- **WHEN** a keyed caller without a key note sends `_meta` `clientInfo` with a name
- **THEN** its label names that client and still carries the key mark

#### Scenario: An announced name replaces a key note

- **WHEN** a keyed caller whose key has the label `hermes` sends `_meta` `clientInfo` with a name
- **THEN** the announced name replaces `hermes` in the label

#### Scenario: No label at all

- **WHEN** neither a key label nor a User-Agent product token is available
- **THEN** the call is counted under `unknown`

### Requirement: Label and text caps

A client label, a server label and a tool name MUST be capped at 64 bytes and
MUST have control characters removed; a cut MUST fall on a rune boundary. The
error text kept in the tail ring MUST be capped at 512 bytes, cut on a rune
boundary and marked with an ellipsis; the on-disk `raw.err` is capped at 300
bytes with the same rule.

#### Scenario: Long label is cut, not rejected

- **WHEN** a User-Agent product token is 300 bytes long
- **THEN** the stored label is the first 64 bytes on a rune boundary and the call is counted

#### Scenario: Long error text is cut

- **WHEN** an upstream error is 4 KiB of text
- **THEN** the tail row carries at most 512 bytes plus an ellipsis

### Requirement: Counters and percentiles

Counters SHALL be keyed by `(client, server, tool)` and MUST carry calls,
failures, total milliseconds and p50/p95 milliseconds. Percentiles MUST come
from a reservoir of at most 256 latency samples per counter, overwritten
round-robin. The number of counters MUST be capped at 4096; a new triple beyond
the cap MUST collapse into the single counter `(прочее)`. A snapshot MUST order
counters by client, server and tool.

#### Scenario: Reservoir keeps recent samples

- **WHEN** one counter has seen more than 256 calls
- **THEN** its p50/p95 describe the latest samples, not the first 256

#### Scenario: Counter cap folds into one row

- **WHEN** a caller creates more distinct triples than the 4096-counter cap
- **THEN** the overflow appears in the `(прочее)` counter and the real triples stay addressable

### Requirement: Panel calls are not counted

A call the panel makes to its own set MUST be counted nowhere — no counter, no
tail row, no disk line — when it carries both the panel claim header and the
service token that matches the set's configured token. A claim alone MUST NOT
hide a call: a missing or wrong token, or a set with no configured service
token, is an ordinary counted call.

#### Scenario: A proven service call leaves no trace

- **WHEN** the panel's health probe carries `X-MCPRig-Caller: panel` and the matching `X-MCPRig-Service-Token`
- **THEN** no counter and no tail row changes

#### Scenario: A forged claim is counted

- **WHEN** a key holder sends `X-MCPRig-Caller: panel` without the service token
- **THEN** the call is recorded as any other call

### Requirement: Rate-limit refusals are separate

A call refused by the set's rate limit MUST be counted as `throttled`, in total
and per `server/tool`, and MUST NOT appear as a counter or a tail row, because no
downstream server saw it. The snapshot and the panel history MUST carry the
`throttled` counters next to ordinary calls.

#### Scenario: A refused call is throttled, not a call

- **WHEN** a call is refused by `rateLimit`
- **THEN** `throttled` grows for its `server/tool` and no `(client, server, tool)` counter changes

### Requirement: Recent-call ring

Each recorder SHALL keep the last 4096 finished calls in memory, newest first in
a snapshot. A row MUST carry time, a process-local monotonic sequence number,
client, server, tool, duration, a failed flag and the error text. The sequence
number MUST be stable for the lifetime of the process and MUST serve as the
tie-breaker when two calls share one timestamp.

#### Scenario: Newest first

- **WHEN** more than one call has been recorded
- **THEN** the snapshot's tail lists the most recent call first

#### Scenario: Ties have an order

- **WHEN** two calls finish in the same instant
- **THEN** their sequence numbers differ and order them deterministically

### Requirement: On-disk call journal

Every finished call SHALL also be appended to
`<setDir>/stats/raw-YYYY-MM-DD.jsonl`, one JSON line per call with time, client,
server, tool, duration, failed and an optional single-line error of at most 300
bytes. A day SHALL continue in numbered segments
`raw-YYYY-MM-DD.N.jsonl` (`N = 1, 2, …`) once the current segment reaches 32 MiB
(`rawSegmentMax`), each segment at most 32 MiB; segments of one day MUST be read
in numeric order and line numbers continue across them. The day's total across
all segments MUST be bounded by 256 MiB (`rawDailyMax`): once the budget is
spent, new lines MUST be dropped, counted in `dropped` (`stats.dropped`) and
warned once per day; the used size MUST be computed from the files on disk so a
restart does not reset the budget. The current day plus the previous seven MUST
be kept; all segments of a raw day older than seven days MUST be deleted. A day
whose raw journal could not be read or whose day file could not be written MUST
keep its raw segments for a later rotation, and the rotation error MUST be
returned. Files MUST be `0600` in a `0700` directory. A day file MUST be validated by one shared path (rotation, month rollup and period queries): syntax, required `day`/`month`/`days`/`triples` fields, `triples != nil` (empty `[]` is valid, missing/`null` is not), day matching its filename and month membership. A corrupt, invalid or foreign-day file with raw segments MUST be rebuilt from raw with a warning; raw segments MUST stay byte-identical until the day write succeeds; when the rebuild fails, raw segments MUST be kept and the error returned.

#### Scenario: A call survives a process restart

- **WHEN** a set is restarted on the same day
- **THEN** its earlier calls are still readable from the raw journal

#### Scenario: A day is split into segments

- **WHEN** the current raw segment reaches the 32 MiB limit
- **THEN** the next line goes to `raw-YYYY-MM-DD.1.jsonl` and readers follow all segments in numeric order

#### Scenario: The daily budget drops and counts

- **WHEN** the sum of a day's raw segments reaches the 256 MiB budget
- **THEN** new lines are dropped, `stats.dropped` grows and one warning is logged for that day; after a restart the budget is still counted from disk

#### Scenario: Old raw journals are removed

- **WHEN** rotation runs with a raw journal older than seven days
- **THEN** all its segments are deleted

#### Scenario: A failed fold keeps the raw journal

- **WHEN** a day's raw journal cannot be read or its day file cannot be written during rotation
- **THEN** the day's raw segments are kept, the error is returned, and other days are still processed

### Requirement: Day aggregates

Rotation SHALL turn each completed day's raw segments into
`day-YYYY-MM-DD.json`, holding per-triple calls, failures, total milliseconds,
a latency histogram and the last duration. Day files MUST be kept for 30 days.
Rotation MUST run at start and every 24 hours. Failure to remove an expired
file MUST be logged and returned, not ignored.

#### Scenario: A completed day becomes a day file

- **WHEN** rotation runs after midnight
- **THEN** the finished day gets its `day-YYYY-MM-DD.json` and the raw file stays for the raw window

#### Scenario: A broken day file older than the cutoff is skipped

- **WHEN** a `day-*.json` older than the 30-day cutoff cannot be parsed while folding
- **THEN** it is skipped with a warning and the remaining days are processed

#### Scenario: A corrupt day file is rebuilt from raw

- **WHEN** rotation finds a corrupt or foreign-day `day-*.json` and raw segments for that day exist
- **THEN** the day file is rebuilt from raw with a warning; if reading raw or writing the day file fails, the raw segments stay on disk and the error is returned

#### Scenario: Valid JSON with missing or null triples is not a fold

- **WHEN** a day file decodes as JSON with the right date but missing or `null` `triples`, or with a wrong date and different totals
- **THEN** rotation and queries reject it, rebuild/fallback to raw, and raw segments stay until a valid day file is confirmed

#### Scenario: Empty triples is valid

- **WHEN** a day file carries `"triples": []`
- **THEN** it is a valid empty fold and is not rebuilt from raw

#### Scenario: Raw is byte-identical after a day write failure

- **WHEN** writing the rebuilt day file fails during rotation
- **THEN** `Rotate` returns the error and every original raw segment of that day is preserved byte for byte

#### Scenario: An invalid month file is refused

- **WHEN** a month file has a missing/invalid `days` or does not match its month
- **THEN** month rollup and archive queries reject it with an error instead of counting it

### Requirement: Month aggregates and retention

A day file outside the 30-day window MUST be folded into
`month-YYYY-MM.json` and removed;
month files MUST be kept forever. A month file MUST record each day's
contribution, so folding the same day twice overwrites it instead of doubling
the counts. Rotation MUST be idempotent.

#### Scenario: A month is kept forever

- **WHEN** history is older than 30 days
- **THEN** it is answered from the month file

#### Scenario: Re-folding does not double

- **WHEN** rotation folds a day that is already present in its month file
- **THEN** the day's contribution replaces the previous one and the totals are unchanged

### Requirement: Non-blocking write queue

History writes SHALL go through a bounded queue of 1024 entries. A full queue
MUST drop the line and increment a `dropped` counter; a tool call MUST never wait
for the disk. `dropped` MUST be reported in the set's snapshot as
`stats.dropped` and MUST also count lines dropped by the daily raw budget.
Shutdown MUST drain lines already accepted by the queue; write errors during the
drain (and on journal close) MUST be logged and returned by `Close`, not
discarded silently.

#### Scenario: A full queue drops and counts

- **WHEN** the writer cannot keep up and the queue is full
- **THEN** the extra lines are lost, `stats.dropped` grows by their number, and the call still returns

#### Scenario: Shutdown drains accepted lines

- **WHEN** the set stops with lines still queued
- **THEN** those lines are written before the writer exits, and a failed write is logged and returned by `Close`

### Requirement: Search query journal

Every `search_tools` call SHALL be appended to
`queries-YYYY-MM-DD.jsonl` when a history is attached, with time, client, query
text (trimmed of surrounding spaces, at most 4096 bytes; a longer query is
refused before the search and the journal, and the writer defensively cuts to
4096 bytes on a rune boundary), optional server filter, limit, hit count, the
first three `(server, command)` picks, the dense and rerank states with their
errors, and the duration. The line MUST carry the query text only, never tool
parameters.

#### Scenario: Only the query, never the arguments

- **WHEN** `search_tools` is called with a query
- **THEN** the journal line carries the query text and the picks but no tool arguments

#### Scenario: The states are recorded

- **WHEN** the dense or rerank layer is skipped or unavailable
- **THEN** the journal line carries that state and its error

### Requirement: Query journal lifetime

The query journal MUST share the writer and the shutdown drain with the call
journal and MUST have its own 1024-entry queue. It MUST be kept for 30 days
(`QueryDays = 30`): rotation at start and every 24 hours MUST delete
`queries-YYYY-MM-DD.jsonl` older than the window, keeping today through today-29,
and MUST skip files whose name does not parse as a date.

#### Scenario: The query journal follows the 30-day window

- **WHEN** rotation runs with a `queries-*.jsonl` file older than today-29
- **THEN** that file is deleted while journals from today through today-29 stay

#### Scenario: A malformed query journal name is skipped

- **WHEN** rotation sees a `queries-*.jsonl` file whose date does not parse
- **THEN** the file is left in place and other files are processed

### Requirement: Exact and approximate periods

A period query SHALL accept `today`, `7d`, `30d` and `archive`. `today` and `7d`
MUST read raw journals and report exact percentiles with `approximate: false`.
`30d` MUST read day files; `archive` MUST read month, unfolded day and uncovered
raw days (each day once); a corrupt day file with raw MUST fall back to raw with
a warning; both MUST report `approximate: true` with percentiles from histogram
bucket midpoints. An unknown period MUST be refused.

#### Scenario: 30 days are approximate

- **WHEN** `period=30d` is requested
- **THEN** `approximate` is true and percentiles come from histogram buckets

#### Scenario: Today is exact

- **WHEN** `period=today` is requested
- **THEN** `approximate` is false and percentiles come from raw values

#### Scenario: An unknown period is refused

- **WHEN** `period=1h` is requested
- **THEN** the answer is `400` naming the accepted periods

#### Scenario: A corrupt day falls back to raw

- **WHEN** a `30d` or archive query meets a corrupt day file and raw segments for that day exist
- **THEN** the day is read from raw with an explicit warning in `errors`

#### Scenario: Archive reads uncovered raw days once

- **WHEN** a long-stopped set has raw days older than the archive start with no month or usable day file
- **THEN** each such day is counted once using month over day over raw precedence

### Requirement: Series step

The series step MUST default to `hour` for `today` and `7d`, `day` for `30d`
and `month` for `archive`. An explicit `bucket=day|month` MUST override the
default; `bucket=hour` MUST NOT refine a day- or month-sourced period, which
keeps its coarser step. An unknown bucket MUST be refused.

#### Scenario: A bucket override is honoured

- **WHEN** `period=7d&bucket=day` is requested
- **THEN** the series carries one point per day

#### Scenario: Hour cannot refine a day source

- **WHEN** `period=30d&bucket=hour` is requested
- **THEN** the series keeps daily points

#### Scenario: An unknown bucket is refused

- **WHEN** `bucket=week` is requested
- **THEN** the answer is `400` naming the accepted values

### Requirement: Period result shape

A period answer SHALL carry `period`, `from`, `to`, `approximate`, `totals`
(calls, failures, p50, p95), `series`, and the `tools`, `servers` and `clients`
breakdowns, each row with calls, failures and percentiles. Filters `server`,
`tool` and `client` MUST narrow every part. A set directory that does not exist
MUST be named in `unreachable`, not fail the request. A history file that
exists but cannot be read or parsed (or a stats-directory stat error) MUST be
listed in `errors` (with the set and file when known) while the readable data is
still returned, so an unreadable journal is not presented as zero calls; a
missing file MUST NOT be an error. Client-visible `errors` reasons MUST strip
the absolute data-directory prefix and mask the sets' secrets, keeping relative
paths/file names; the log keeps the full context (paths and cause) with known secrets masked.

#### Scenario: A filter narrows the whole answer

- **WHEN** `server=serena` is requested
- **THEN** totals, series and every breakdown cover only that server

#### Scenario: An absent directory is unreachable

- **WHEN** a registered set has no statistics directory
- **THEN** the answer names it in `unreachable` and still returns the other sets

#### Scenario: An unreadable history file is reported

- **WHEN** a history file exists but is unreadable or corrupt
- **THEN** the answer carries `errors` naming it, still returns the readable data, and does not count the failure as an empty period

### Requirement: By-set breakdown

An answer for all sets MUST add `bySet` rows with per-set calls, failures and
total milliseconds. A set that had no calls in the period MUST be omitted
instead of zeroed.

#### Scenario: By-set omits idle sets

- **WHEN** statistics are requested for all sets and one set had no calls
- **THEN** `bySet` has no row for that set

### Requirement: Panel call history merge

`GET /api/calls` SHALL merge the running sets' `/stats` tails with the stopped
sets' raw journals into one newest-first list. It MUST answer at most 50 rows
when `limit` is absent and never more than 500. A request for one running set
MUST add its `schema` weight.

#### Scenario: Default and ceiling

- **WHEN** `limit` is absent
- **THEN** at most 50 rows are returned
- **WHEN** `limit=1000` is requested
- **THEN** at most 500 rows are returned

#### Scenario: A stopped set is read from disk

- **WHEN** `/api/calls` covers a stopped set with a raw journal
- **THEN** its last rows are merged with the running sets' tails

#### Scenario: A partly readable journal still returns its rows

- **WHEN** a stopped set's journal is only partly readable
- **THEN** its readable rows and counters are returned together with `unreachable` and `errors`

### Requirement: Call history cursor

`before`/`after` MUST bound a row's time strictly — older than `before`, newer
than `after`, one at a time. `before_seq`/`after_seq` MUST break a tie at that
same time. A `*_seq` without its time, or without `set`, MUST be `400`, because
the sequence is unique only inside one set.

#### Scenario: A cursor never repeats or skips a tied row

- **WHEN** two calls share one time and a page ends at that time
- **THEN** `before` with `before_seq` returns only rows strictly older than the pair

#### Scenario: Sequence needs its set

- **WHEN** `before_seq` arrives without `set`
- **THEN** the answer is `400`

### Requirement: Unreachable sets and throttled totals

A running set that does not answer MUST be named in `unreachable` without
leaking its error text, and the reason MUST be logged at Warn. A stopped set
whose existing raw journal cannot be read or parsed MUST be named in
`unreachable` and its local read reason in `errors` (`<set>: <reason>`), and its
readable rows and counters MUST still be returned, with
the absolute data-directory prefix stripped and secrets masked (relative paths
stay; the log keeps the full context (paths and cause) with known secrets masked); a
missing history directory MUST NOT land in `unreachable`. The report MUST carry
`throttled` and `throttledTools` summed over the sets.

#### Scenario: One failing set does not hide the rest

- **WHEN** one running set does not answer `/stats` within the timeout
- **THEN** it is named in `unreachable` and the other sets' rows are returned

#### Scenario: A stopped journal read failure is named with its reason

- **WHEN** a stopped set has a raw journal file that cannot be read
- **THEN** the set appears in `unreachable` and `errors` carries `<set>: <reason>`, while a missing directory answers empty

#### Scenario: Throttled totals are summed

- **WHEN** two sets report refused calls
- **THEN** the answer's `throttled` is their sum

### Requirement: Local refusals in statistics

Local refusals of `invoke_command` and `invoke_many` entries before the upstream call MUST be recorded in `Stats.Record` and `raw` as `failed: true`, at most one record per refusal and never duplicated by an upstream call. `err`/`Tail.Message` SHALL be `<reason>: <scrubbed cause>` from a closed list of twelve reasons, and `ServiceCall` MUST be excluded. A client `context.Canceled` and a dial off the budget MUST NOT be recorded.

#### Scenario: Twelve reasons and label rules

- **WHEN** a local refusal is recorded
- **THEN** the `reason` is one of `strict_args`, `invalid_args`, `unknown_server`, `server_unavailable`, `policy_denied`, `quarantine`, `unknown_tool`, `tool_catalog`, `preflight`, `rate_limit`, `slot_timeout`, `timeout`; `strict_args` and early top-level `invalid_args` record as `mcprig`/`invoke_command`, a batch-wide refusal as `mcprig`/`invoke_many`, and entries under their own server/tool; an expired budget on a dial before `CallTool` is one `timeout: ` record while a dial off the budget is not recorded

#### Scenario: Input limits are fixed messages

- **WHEN** input `server` exceeds 256 bytes or `command_name` exceeds 512 bytes
- **THEN** it is refused as `invalid_args` with `server слишком длинный (максимум 256 байт)` or `command_name слишком длинный (максимум 512 байт)`, without echoing the string, also for `invoke_many` entries

#### Scenario: One refusal, one record

- **WHEN** `invoke_command` or an `invoke_many` entry is refused locally by preflight, quarantine, policy, rate limit, slot timeout or the call budget
- **THEN** the tail and raw journal get exactly one `failed: true` record with `<reason>: <scrubbed cause>` and no second record from an upstream call

#### Scenario: Service calls and cancellations are not counted

- **WHEN** a call is flagged `ServiceCall` or cancelled by the client (`context.Canceled`) before or during preparation
- **THEN** no counter, tail row or raw line is written

#### Scenario: Fields are masked and bounded

- **WHEN** a refusal message or label carries a secret of the set or over-long server/tool names
- **THEN** `msg`/`error`, `server`, `tool` and `client` are masked with the whole set's secrets and OAuth, `server`/`tool`/`client` are cleaned to at most 64 bytes, and input over 256/512 bytes answers with the fixed short message without echoing it

#### Scenario: Timing and percentiles

- **WHEN** a local refusal is recorded for `invoke_command` or an `invoke_many` entry
- **THEN** `raw.ms`/`Tail.ms` is the wait from handler entry (entry start after batch parsing for `invoke_many`), and the tool's `latencies` sample includes that refusal wait

#### Scenario: Known partial-secret limit

- **WHEN** a longer secret is cut at the 8192-byte scan bound before matching in `msg`/`label`
- **THEN** tails of secrets of 4+ bytes are trimmed (`trimPartialSecretSuffix`), while a partial prefix of a longer secret cut before scanning remains a documented limitation

## Sources

- `internal/stats/stats.go:24-43` — label, latency, counter, tail and error caps
- `internal/stats/stats.go:61-72,151-211` — label cleaning, `Record`, sequence
- `internal/stats/stats.go:230-251` — throttled counters and query mirror
- `internal/stats/stats.go:255-375` — snapshot, redaction, percentiles, sort
- `internal/stats/client.go:34-47,80-107,143-150` — fingerprint, service proof, labels
- `internal/stats/history.go:32-46` — raw/day retention and queue size
- `internal/stats/history.go:172-230` — bounded queue, dropped, close drain
- `internal/stats/history.go:315-377` — idempotent rotation, day fold, month fold, raw cutoff
- `internal/stats/queries.go:16-31` — query line shape
- `internal/stats/history_query.go:15-30,66-100,202-291,372-425` — periods, result, buckets
- `internal/stats/codemap.md:55-101` — files, retention, percentiles, query cache
- `internal/httplisten/httplisten.go:453-475` — HTTP client label
- `internal/mcpserver/result.go:199-215` — `_meta` clientInfo label
- `internal/manager/calls.go:21-30,66-250` — calls merge, 50/500, cursor, unreachable, throttled
- `internal/manager/stats.go:17-80` — periods, filters, bySet, unreachable
- `docs/en/architecture.md:236-265` — statistics identity, caps, panel merge
- `docs/en/panel.md:500-537` — `/api/calls` and `/api/stats` routes
