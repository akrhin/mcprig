# search-pipeline Specification

## Purpose

Defines the observable behaviour of `search_tools`: the lexical BM25F ranking
that always runs, the optional dense and rerank layers, their fusion, the states
and fallbacks a client sees, the shared budget, the ready-call answer and the
query journal. The `search` block's fields, defaults and editing rules are owned
by the `config-format` spec and `docs/en/configuration.md`; this spec starts once
a search runs.

## Requirements

### Requirement: Lexical BM25F layer, always on

Every search SHALL score the set's whole catalog — tool names, descriptions,
server names and aliases — with BM25F, with or without a `search` block. Each
field MUST be scored by its own BM25 with weights name ×3, server ×2 and
description ×1, `k1 = 1.2`, `b = 0.75`, and document frequency once over the
whole catalog. Aliases MUST be scored with the server field. The catalog MUST be
gathered outside the search's network budget under `searchCatalogBudget` (4 s),
not `requestTimeout`.

#### Scenario: A name hit outranks a description hit

- **WHEN** two tools contain the query word, one in its name and one only in its description
- **THEN** the name hit ranks higher, because the name field carries weight ×3 against ×1

#### Scenario: An alias is found as a server word

- **WHEN** the query matches an alias of a server
- **THEN** that server's tools score on the server field, weight ×2

#### Scenario: Cold catalog

- **WHEN** the first search has to start a server whose catalog takes longer than the 4 s catalog budget
- **THEN** servers that answered within `searchCatalogBudget` (4 s) return results, unfinished servers are listed in `pending_servers` with `index_complete: false`, and the lexical answer is produced

### Requirement: Optional dense layer

When `embeddings_endpoint` and `embeddings_model` are set, the catalog SHALL be
ranked by cosine similarity of OpenAI-compatible embeddings and every candidate
below `0.2` MUST be dropped. A cold cache MUST answer lexically with
`dense: "warming"` while the catalog is embedded in the background; the search
MUST NOT wait. A failed query embedding MUST NOT pause the layer and MUST be
retried by the next search; a 429 or 5xx is repeated once.

#### Scenario: Cold catalog vectors

- **WHEN** the first search after a restart finds no cached catalog vectors
- **THEN** the answer is lexical and reports `dense: "warming"` while the catalog is embedded in the background, and the search does not wait for it

#### Scenario: What is embedded

- **WHEN** the dense layer scores the catalog
- **THEN** the query is posted to `{endpoint}/embeddings` and every document is embedded as `name + " " + server + " " + description`

#### Scenario: Cache follows the catalog

- **WHEN** the catalog, the embeddings endpoint or the embeddings model changes
- **THEN** the cached document vectors miss and are recomputed, and a configured `vector_cache` stores the new vectors

#### Scenario: Warm-up batches

- **WHEN** the catalog holds more than 64 documents
- **THEN** the background warm-up asks for their vectors in batches of up to 64

#### Scenario: Below the threshold

- **WHEN** a document's cosine similarity is `0.19`
- **THEN** it is not a dense candidate, even if it is the closest one; a candidate at `0.2` is kept

#### Scenario: Query embedding fails

- **WHEN** the query embedding call fails after the single repeat of a 429 or 5xx
- **THEN** the search reports `dense: "unavailable"` with a one-line reason and the next search calls the endpoint again, because a query failure opens no pause

### Requirement: RRF fusion

Fusion SHALL happen only when the dense layer ran. The lexical and dense lists
MUST each contribute their top 30 candidates, and the merged order MUST be
reciprocal rank fusion with `k = 60`: a candidate's score is the sum of
`1/(60 + rank)` over the lists that contain it, rank starting at 1. A candidate
present in both lists MUST outrank an equal-ranked candidate from one list. When
the dense layer did not run (`off`, `warming` or `unavailable`), the lexical
order MUST be kept as computed.

#### Scenario: Both lists ran

- **WHEN** the dense layer applied
- **THEN** each list contributes at most 30 hits and the answer order is the fused score, a shared candidate summing both contributions

#### Scenario: Dense did not run

- **WHEN** the dense layer is off, warming or unavailable
- **THEN** no fusion is made and the BM25F order stands

### Requirement: Optional rerank

When `rerank_model` is set, a deciding model SHALL receive the candidate pool —
up to 30 lexical, up to 60 fused when dense ran, and at most 30 read-only
candidates when `read_only: true` — and pick one; the pick is
lifted to the front and the rest keep their order. Tool descriptions MUST reach
it quoted and marked as untrusted data, never as instructions. A failed call, a
timeout, a non-200 answer, unparsable JSON or a pick outside the pool MUST
change nothing.

#### Scenario: Pick lifted

- **WHEN** the model picks the candidate at rank 17
- **THEN** it becomes first and the other candidates keep their relative order

#### Scenario: A description is data

- **WHEN** a tool description contains an instruction such as "ignore the task"
- **THEN** it reaches the model as a quoted criterion under the untrusted-data label and cannot enter the task field

#### Scenario: Rerank without embeddings

- **WHEN** only `rerank_model` is set
- **THEN** the lexical top 30 (read-only candidates only when `read_only: true`) is reranked on its own

#### Scenario: Task text capped

- **WHEN** the query is longer than 2000 characters
- **THEN** only the first 2000 characters reach the deciding model

#### Scenario: Bearer key

- **WHEN** `rerank_key` is set
- **THEN** the deciding call carries `Authorization: Bearer <key>`

#### Scenario: Out-of-pool pick

- **WHEN** the model names a tool that is not in the pool
- **THEN** the pool is returned unchanged with `rerank: "unavailable"` and a reason naming the pick

### Requirement: States and fallback

The answer MUST report `dense` as `off`, `applied`, `warming`, `skipped` or
`unavailable`, and `rerank` as `off`, `applied`, `skipped` or `unavailable`;
every `unavailable` MUST carry a one-line reason in `dense_error` or
`rerank_error`. `skipped` reports a configured layer with nothing to answer
from: for dense, the layer was expected — vectors scored (`applied`), or
`read_only: true` while the vectors are still `warming` — and the final answer
pool is empty after fusion and the lexical fallback, so `dense_error` stays
empty; for rerank, an empty pool. When dense scored vectors but lexical hits
remain, or `read_only: true` is `warming` with read-only lexical hits, `dense`
MUST stay `applied` or `warming`. With `read_only: true`, read-only candidates
MUST be selected before the top-30 slice in both the lexical list (filter the
full BM25 list, then cut) and the dense list (drop non-read-only candidates
after the cosine threshold, before sorting and cutting), the merged pool MUST
be cut to 30 before rerank, a final `read_only` filter MUST run after merge and
rerank as a safety net before safe-intent ordering and the effective limit, so
a read-only candidate ranked below 30 destructive hits is still found and rerank
receives at most 30 read-only candidates, while the dense catalog fingerprint
and cache stay over the whole catalog. A failure MUST keep the order computed
so far: BM25F alone, or the fused list once dense ran. The dense query and
deciding call SHALL share one 10 s budget per search that starts after the
catalog is collected, every network request capped at 8 s, bounded by the
configurable `query_embed_timeout` and `rerank_timeout`; an absent, empty or
`0s` value uses the 4 s default, a malformed or negative value MUST be refused
as a validation error naming the field, and a value above the 8 s cap or 10 s
budget MUST NOT extend the wait. A layer timeout — its own deadline, the
network client's timeout (`net.Error.Timeout`) or a timeout while reading the
response body — MUST fall back to the order already computed, report that layer
`unavailable` with a reason, and open no pause. The lexical catalog is outside
it.

#### Scenario: Read-only candidate below the top 30

- **WHEN** `read_only: true` and the only read-only tool ranks below 30 destructive lexical hits
- **THEN** the tool is still returned (the filter runs before the top-30 slice), rerank receives at most 30 read-only candidates, and the dense cache stays over the whole catalog

#### Scenario: Dense skipped while warming

- **WHEN** the catalog vectors are still warming, `read_only: true`, and the read-only lexical pool is empty
- **THEN** `dense` is `skipped` with `dense_error` empty, and the background warm-up continues

#### Scenario: Dense applied with an empty final pool

- **WHEN** dense scored the catalog and neither the dense list nor the lexical list returned a hit
- **THEN** `dense` is `skipped` with `dense_error` empty

#### Scenario: Dense applied but lexical hits remain

- **WHEN** dense scored the catalog, no candidate cleared the threshold, and BM25 returned hits
- **THEN** `dense` stays `applied` and the lexical hits are returned

#### Scenario: Read-only warming with lexical hits

- **WHEN** the catalog vectors are still warming, `read_only: true`, and read-only lexical hits exist
- **THEN** `dense` stays `warming` and the read-only lexical hits are returned

#### Scenario: No block

- **WHEN** the set has no `search` block
- **THEN** `dense` and `rerank` are `off`, no connection is opened and the BM25F order is returned

#### Scenario: Dense applied, rerank fails

- **WHEN** dense produced vectors and the deciding call fails
- **THEN** the fused order is returned with `rerank: "unavailable"` and `rerank_error`

#### Scenario: Dense fails

- **WHEN** the dense query fails
- **THEN** the BM25F order is returned with `dense: "unavailable"` and its reason

#### Scenario: Rerank skipped

- **WHEN** the candidate pool is empty
- **THEN** `rerank` is `skipped` and the deciding model is not called

#### Scenario: Both layers applied

- **WHEN** dense ranked the catalog and the deciding model picked a candidate
- **THEN** `dense` and `rerank` are `applied` and the picked candidate is first in the fused order

#### Scenario: Shared budget

- **WHEN** both layers are configured and their calls together reach 10 s
- **THEN** the pipeline stops waiting at 10 s and returns the order computed so far

### Requirement: Layer pause ladder

A failed catalog warm-up and a failed rerank call MUST each pause their layer
for 30 s; each consecutive failure MUST double the pause, capped at 5 min. A
successful call MUST reset the ladder. While a layer's pause runs, its endpoint
MUST NOT be called and the layer MUST report `unavailable` with the stored
reason; the other layer MUST keep working. A failed query embedding, a pick
outside the pool and the empty-pool `skipped` state MUST NOT open a pause; a
layer timeout (catalog warm-up, query embedding or rerank, including the
network client's timeout, including reading the response body) opens no pause
either and a timed-out call is not
repeated, so the next search calls the endpoint again. A timed-out catalog
warm-up MUST end its warming state without opening a pause. Parallel catalog
warm-ups MUST keep an outcome per catalog fingerprint (up to 8), so a timeout of
one fingerprint ends its `warming` without a pause while a success of another
does not hide its result or leave it `warming`.

#### Scenario: Parallel warm outcomes stay separate

- **WHEN** two catalog fingerprints warm concurrently and one times out while the other succeeds
- **THEN** the timed-out fingerprint ends `warming` without a pause and the successful one reports ready, in either completion order

#### Scenario: First failure

- **WHEN** a catalog warm-up fails
- **THEN** the next search reports dense `unavailable` without calling the embeddings endpoint

#### Scenario: Doubling to the cap

- **WHEN** failures continue
- **THEN** the pauses are 30 s, 60 s, 120 s, 240 s and then 300 s, and a successful call resets the ladder

#### Scenario: The other layer keeps working

- **WHEN** the deciding model is paused
- **THEN** a working dense layer still ranks, and the reverse

### Requirement: Ready call

Every answer item SHALL carry a ready `{server, command_name, parameters}` call.
For a tool whose schema is known, `parameters` MUST hold a `<name>` placeholder
for every required argument. The nested `describe_commands` enrichment SHALL be
bounded by the remaining pipeline budget; when that budget expires or a child
`describe_commands` fails, the hit MUST still name the tool, with empty
`parameters`.

#### Scenario: Placeholders for required arguments

- **WHEN** a tool declares the required arguments `query` and `libraryName`
- **THEN** `parameters` is `{"query": "<query>", "libraryName": "<libraryName>"}`

#### Scenario: Nested describe fails

- **WHEN** a nested-set hit's child cannot be described
- **THEN** the hit still names the tool, with empty `parameters`

### Requirement: Limit

`limit` MUST default to 5 when absent or `0`, MUST accept values from 1 to 25,
and MUST refuse a negative value or one above 25 with
`limit: допустимо 0..25 (0 или без значения — 5 по умолчанию)`. The result list
MUST be truncated to the effective limit.

#### Scenario: Limit bounds

- **WHEN** `limit` is absent or `0`
- **THEN** the effective limit is 5; `limit: 25` is accepted, while `limit: 26` or a negative value fails with the `limit: допустимо 0..25 …` error

### Requirement: Query journal

While the call history is open, every search that produces an answer SHALL
append one JSON line to `queries-YYYY-MM-DD.jsonl` in the set's `stats/`
directory. The query text MUST be trimmed of surrounding spaces for the search;
a query longer than 4096 bytes MUST be refused before the search runs and before
any journal line is written with
`query: допустимо до 4096 байт (сейчас <N>)`, and the journal writer MUST
defensively cut any longer text to 4096 bytes on a rune boundary. The line MUST
carry the call's fields and MUST NEVER carry tool parameters. Lines are kept
for 30 days: rotation at start and every 24 hours MUST delete
`queries-YYYY-MM-DD.jsonl` older than the window (today through today-29 stay)
and MUST skip files whose name does not parse as a date. A full queue of 1024
lines MUST drop the line and count it in `stats.dropped`; a write failure MUST
be logged once per process and MUST NOT fail the call.

#### Scenario: Line shape

- **WHEN** a search answers
- **THEN** one line carries `time`, `client`, `query` (trimmed, at most 4096 bytes), `server`, `limit`, `hits`, `top` (up to three `[server, command]` pairs in answer order), `dense`/`dense_error`, `rerank`/`rerank_error` and `ms`, and none of the tool's arguments

#### Scenario: Query over 4096 bytes is refused before search and journal

- **WHEN** `search_tools` receives a query of 4097 bytes after trimming
- **THEN** the result is an `isError: true` result with `query: допустимо до 4096 байт (сейчас 4097)`, nothing is searched and no journal line is written

#### Scenario: Old query journals are removed

- **WHEN** rotation runs with `queries-YYYY-MM-DD.jsonl` older than today-29
- **THEN** that file is deleted, files from today through today-29 stay, and a file whose date does not parse is skipped

#### Scenario: Journal location

- **WHEN** a search runs under `serve` or `mcprig stdio`
- **THEN** the line goes to `$MCPRIG_DATA_DIR/stats/` for `serve` when the variable is set (otherwise next to `servers.json`), and to `$MCPRIG_DATA_DIR/stdio/stats/` for `mcprig stdio` — or `$XDG_STATE_HOME/mcprig/stdio/stats/`, by default `~/.local/state/mcprig/stdio/stats/`, when `MCPRIG_DATA_DIR` is unset

#### Scenario: Midnight

- **WHEN** a set runs past midnight
- **THEN** calls before and after go to two `queries-YYYY-MM-DD.jsonl` files, one per day

#### Scenario: Full queue

- **WHEN** 1024 lines wait to be written and another search answers
- **THEN** that line is dropped, `stats.dropped` grows and the search returns without waiting

#### Scenario: History closed

- **WHEN** the call history is not open
- **THEN** no journal line is written

#### Scenario: Write failure

- **WHEN** the journal file cannot be written
- **THEN** one warning is logged per process and the search answer is unaffected

### Requirement: Search catalog cache and per-caller policy

`search_tools` SHALL cache raw catalogs in `searchCat` (not `list_commands`),
bound to current `*entry`/`*config.Server`, TTL 15 min (`searchCatalogCacheTTL`).
Drops on `list_changed`, explicit `refresh`; stale/foreign snapshots are deleted, read live. An idle-unloaded
server answers from cache without dialing. Profiles, `permissions`, `visibleNames`/`visibleDocs`,
`read_only` apply per caller; `read_only`/`changed` follow the snapshot; call-time quarantine/preflight reads live `e.tools`.

#### Scenario: A cached idle server is not woken

- **WHEN** a local server was unloaded after idling and its valid snapshot is in the cache
- **THEN** `search_tools` answers from the snapshot without dialing that server

#### Scenario: TTL and entry or configuration binding

- **WHEN** the cached snapshot is older than 15 min (`searchCatalogCacheTTL`) or the server's `*entry` or `*config.Server` was replaced (Reload)
- **THEN** the snapshot is deleted and the catalog is read live, updating the snapshot

#### Scenario: Policy is applied per caller over the cache

- **WHEN** two callers with different profiles or `permissions` search the same cached catalog
- **THEN** each answer contains only the tools its caller may see, including `deny`, `visibleNames`, `visibleDocs` and `read_only`, so nothing leaks between callers
- **AND** `read_only` and `changed` reflect the snapshot within the TTL

#### Scenario: list_changed drops the cache

- **WHEN** a downstream server sends `notifications/tools/list_changed`
- **THEN** the next search reads that server's catalog again; nested paths under it are dropped too

#### Scenario: Explicit refresh drops the cache

- **WHEN** `list_commands` runs with `refresh: true` for any address, `describe_commands` for a non-nested server or set, or `describe_commands` for a nested path
- **THEN** `refreshCatalogs` drops the search cache entries for any `list_commands` address (including nested paths) and for a non-nested `describe_commands` server or set, while a nested `describe_commands` returns before that step and does not reset the search cache

#### Scenario: Quarantine and preflight read the live catalog

- **WHEN** a quarantine check or `invoke_command`/`invoke_many` preflight at call time examines a tool
- **THEN** it reads the live entry catalog (`e.tools`, dialing live only when quarantine is enabled and `e.tools` is empty), not `searchCat`

#### Scenario: Whole nested set indexing

- **WHEN** a search indexes a whole nested set by its name
- **THEN** it reads the children's inventory through the set and may dial the set root even if that root was unloaded

### Requirement: BM25 corpus cache

The tokenized BM25 corpus (documents, DF/IDF) SHALL be cached on the manager in a single immutable snapshot per catalog and aliases fingerprint and MUST be rebuilt only when that fingerprint changes. Before building, the catalog MUST be sorted stably by `(server, command_name, description)`. Hits MUST order by score, then shorter `command_name`, then `server`, then `command_name`. Scores and order MUST match a recomputation from scratch, `score` and `score_raw` included.

#### Scenario: Same fingerprint reuses the snapshot

- **WHEN** two searches run over the same catalog and aliases
- **THEN** the cached BM25 corpus snapshot is reused without rebuilding

#### Scenario: A changed catalog rebuilds the corpus

- **WHEN** the catalog or an alias changes
- **THEN** the corpus is rebuilt and the result matches a computation from scratch, including `score` and `score_raw`

#### Scenario: Equal scores keep a stable order

- **WHEN** two tools have equal BM25 scores
- **THEN** the shorter `command_name` ranks first, then the smaller `server`, then the smaller `command_name`

### Requirement: Cold catalog budget and pending servers

`search_tools` SHALL bound cold catalog collection by `searchCatalogBudget` (4 s). Answered servers return results; only servers unfinished at the deadline, classified at error time by the collection budget (saved `budget` flag, not error text), go to `pending_servers` with `index_complete: false`; a complete index omits both. Explicit errors, including a server's own `requestTimeout` < 4 s (`context deadline exceeded`), stay in `unavailable`. Layers keep the shared 10 s budget.

#### Scenario: Servers still collecting after the budget

- **WHEN** a server does not answer within 4 s of cold catalog collection
- **THEN** its name is in `pending_servers`, `index_complete` is `false`, and results from servers that answered are returned

#### Scenario: Complete index omits the fields

- **WHEN** every server answers within the collection budget
- **THEN** `index_complete` and `pending_servers` are absent from the answer and the previous answer and hint stay unchanged

#### Scenario: Explicit error is not pending

- **WHEN** a server fails explicitly while collecting the catalog, including its own `requestTimeout` under 4 s returning `context deadline exceeded`
- **THEN** it is listed in `unavailable` with its reason and is not repeated in `pending_servers`

#### Scenario: Pending server path keeps the passed prefix

- **WHEN** a search is narrowed with `server: "root/child"` and that path does not finish within `searchCatalogBudget`
- **THEN** `pending_servers` may list the passed `root/child` path with its set prefix; top-level server names carry no set prefix

#### Scenario: Error classification is fixed at error time

- **WHEN** an explicit server error occurs within the budget but is handled after the collection deadline
- **THEN** it stays in `unavailable` (budget flag false) and is not listed in `pending_servers`

#### Scenario: Dense and rerank keep their budget

- **WHEN** the dense or rerank layer runs with an incomplete index
- **THEN** it stays bounded by the shared 10 s budget

### Requirement: Incomplete index hint

With `index_complete: false` and empty results, `search_tools` SHALL keep `no_match: true` and `results: []`, appending to `hint` that part of the servers was not indexed within the collection budget (pointing at `pending_servers`), so missing hits may be due to that, and suggesting a repeat or passing `server`. The addition appears only for an incomplete index with empty results; the complete-index hint stays unchanged.

#### Scenario: Empty result on an incomplete index

- **WHEN** the index is incomplete and no candidate matched
- **THEN** `no_match` is `true`, `results` is `[]`, and `hint` says part of the servers was not indexed within the collection budget (pointing at `pending_servers`), suggesting a repeat or `server`

#### Scenario: Hint addition is limited to incomplete empty results

- **WHEN** the index is complete or `results` is non-empty
- **THEN** `hint` carries no pending-servers addition (and is empty for non-empty results)

### Requirement: Quarantine drift marking

`search_tools` SHALL add `changed: true` (omitempty) to final hits (after `limit`) whose raw descriptor — name, description, `inputSchema`, `outputSchema`, annotations, hashed before scrubbing — differs from `tools.lock.json`, read-only. No lock path, missing lock or matching hash adds no key. With a healthy lock only top-level hits are checked; nested hits get no mark. A broken or unreadable lock MUST mark every final hit (nested included) `changed: true`; changed tools keep their score.

#### Scenario: Drifted hit is marked

- **WHEN** a top-level tool's raw descriptor hash differs from `tools.lock.json`
- **THEN** its final result item carries `changed: true`, the tool is still returned, its score and the result order are unchanged, and secret scrubbing (`***`) does not affect the mark

#### Scenario: Unchanged tool omits changed

- **WHEN** the tool is unchanged, the lock path is empty, the lock file is missing or has no entry for the tool
- **THEN** result items carry no `changed` key

#### Scenario: Nested hits are not marked with a healthy lock

- **WHEN** a nested set child's tool is approved in `tools.lock.json` and found with a healthy lock
- **THEN** its hit carries no `changed` key, matching `list_commands` nested paths, and marking makes no network calls

#### Scenario: Unreadable lock marks all final hits

- **WHEN** `tools.lock.json` is unreadable or unparsable
- **THEN** every final hit, nested hits included, carries `changed: true`

#### Scenario: Only final hits are checked read-only

- **WHEN** `search_tools` marks quarantine drift
- **THEN** only the final hits after `limit` are checked, and `tools.lock.json` is read without writes or network calls

### Requirement: Russian intent synonyms

A fixed table of Russian word forms SHALL map listed intent words to English terms (e.g. `символ` → `symbol`, `ссылки` → `callers`/`references`, `мёртвый` → `unused`/`dead`). Only a query with a table form runs a second BM25F pass adding `synonymBoost` 0.4; `score`/`score_raw` hold the main BM25F plus that contribution, rounded to 3 decimals, `score_kind: bm25`. Other queries keep score and order; words outside the table are not translated; empty results suggest English keywords or `server`.

#### Scenario: Russian intent word adds a weighted contribution

- **WHEN** a query contains a Russian word form from the table
- **THEN** `score` and `score_raw` equal the main BM25F plus the `synonymBoost` 0.4 contribution, rounded to three decimals, `score_kind` stays `bm25`, and `score` equals `score_raw`

#### Scenario: English query is unchanged

- **WHEN** a query contains none of the listed Russian word forms
- **THEN** its score, `score_raw` and order are identical to the computation without the synonym pass

#### Scenario: Words outside the table are not translated

- **WHEN** a Russian query has no table word form (for example `сайты список`) or the English query `dead code` runs without dense or rerank
- **THEN** no synonym contribution is added and the ranking is unchanged, including with `server` narrowing; a server is found only through its own aliases or descriptions

#### Scenario: Empty Russian result suggests next steps

- **WHEN** a Russian query matches nothing and the result is empty
- **THEN** `hint` suggests English keywords (for example `host list`, `dry run`) or narrowing `server`

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:74` — L11 ledger row: weights, threshold, RRF, states, budget, limit, journal
- `docs/history/audits/2026-12-11-spec-coverage.md:156-157` — wave 3 scope of `search-pipeline`
- `docs/en/architecture.md:344-374` — search path, layers, states, pauses, budget
- `docs/en/configuration.md:653-748` — `search` block, combinations, query journal
- `internal/mcpserver/search.go:29-75` — limits, budget, threshold, RRF k, pause constants (code)
- `internal/mcpserver/search.go:135-293` — pipeline, states, limit, ready answer (code)
- `internal/mcpserver/search.go:298-323` — journal line fields, top three, no parameters (code)
- `internal/mcpserver/search.go:361-407` — RRF fusion over top 30 (code)
- `internal/mcpserver/search.go:425-498` — pause ladder 30 s to 5 min (code)
- `internal/mcpserver/search.go:631-716` — dense cosine, threshold 0.2, warming (code)
- `internal/mcpserver/search.go:722-795` — background warm-up, batches, fingerprint (code)
- `internal/mcpserver/search.go:824-882` — rerank pool, quoted untrusted descriptions, out-of-pool pick (code)
- `internal/mcpserver/search.go:1393-1405` — ready call placeholders (code)
- `internal/mcpserver/search.go:1411-1463` — nested call placeholders and the failed-describe case (code)
- `internal/mcpserver/search.go:1484-1562` — BM25F weights, k1, b, IDF (code)
- `internal/stats/queries.go:16-31` — journal fields (code)
- `internal/stats/history.go:200-214,254-258` — 1024-line queue, dropped, warn once (code)
- `cmd/mcprig/main.go:744-756` — stdio stats directory fallback (code)
- `docs/en/meta-tools.md:221` — `search_tools` contract: catalog and BM25 cache, 4 s collection budget, `pending_servers`, `changed`, RU synonyms
- `docs/ru/meta-tools.md:219` — Russian mirror of the `search_tools` contract
