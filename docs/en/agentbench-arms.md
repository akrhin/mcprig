[← Docs index](index.md)
EN · [RU](../ru/agentbench-arms.md)

# Benchmark arms

The benchmark asks one question: with many tools behind one endpoint, does an
agent find and call the right one? The workload — tasks, fleet or world, agent,
model and harness — is fixed. An **arm** is the candidate build of mcprig that
the same workload is run against. A difference between two arms is therefore a
difference between builds, or between one build's configurations, not between
prompts or task sets.

The sandbox itself is described in [agentbench-sandbox.md](agentbench-sandbox.md).
This page describes the arms and the code path that separates them.

## The unit of measurement

The harness plans a cell as (park, profile, model). Arms of one cell run
sequentially, each with its own port, `MCPRIG_DATA_DIR`, `XDG_CONFIG_HOME` and
record directory; cells run in parallel (`tools/agentbench/bench.py:10-15`,
`cell_key_of` `bench.py:1376-1378`). The report's "cell" row additionally names
the arm, so the measured grid is (park, profile, model, arm).

One rule keeps the comparison readable: an arm carries the `search` block in
every cell or in none, and the harness refuses a mixed arm by name
(`check_search_consistency` `bench.py:615-624`). Otherwise a gain cannot be
separated from `search_tools` itself.

| arm | binary | `search` block | what it is |
| --- | --- | --- | --- |
| `baseline` | `v0.6.7` | absent | the release tag before the branch |
| `improved` | `v0.6.8-0.20261122135522-4317867b2dfa` | absent | a clean build of the branch |
| `conveyor` | the same build | present | the same binary with the search layer switched on |

Three more arms exist for one experiment: `names`, `brief` and `full` are the
same `improved` binary, but the set process receives `MCPRIG_LIST_DETAIL_MAX`
with the arm's name, capping the weight of every `list_commands` answer
(`DETAIL_ARMS` `bench.py:78-84`, `arm_env` `bench.py:602-608`). They measure
catalog volume, not the search layer.

## `baseline`

The baseline is the `v0.6.7` tag at revision `57a705f`, `vcs.modified=false`,
sha256 `c2b6c598bd94fcb9a1ce7499f2994e84053bdb11f84da73b4852627ef7cf949a`.
Provenance is recorded in the report's `go version -m` block
(`docs/history/report-2026-11-21-agentbench-s6.md:559-568`) and in every run's
`summary.hashes.binary_sha256` (`docs/history/agentbench-runs/2026-11-23/conf-480b/summary.json`).

What it has is the older meta-tool surface: `list_servers`, `list_commands`,
`describe_commands`, `invoke_command`, `invoke_many`, `list_resources`,
`read_resource`, `list_prompts`, `get_prompt` — nine names, registered in
`internal/mcpserver/manager.go` and `internal/mcpserver/resources.go` at the tag.
Its `permissions` rules already exist and are enforced.

What it does not have:

- **`search_tools`**. `internal/mcpserver/search.go` does not exist at `v0.6.7`:
  `git show v0.6.7:internal/mcpserver/search.go` fails, and the tool list has no
  such name. The tool arrives with `24d62f8`.
- **Detail levels and the ceiling**. `list_commands` accepts `namesOnly` but no
  `detail`; the schema at the tag lists `server`, `servers`, `prefix`,
  `namesOnly`, `refresh`, `maxBytes`. Levels arrive in `b22c21e`, the
  `MCPRIG_LIST_DETAIL_MAX` ceiling in `fae077b`.
- **Prewarm and idle unload**. Neither `prewarm` nor `idle_timeout` exists in
  `internal/config/config.go` at the tag. Both arrive in `1a31077`.
- **A search block**. There is no `Search` struct in the config, so
  `embeddings_endpoint`, `rerank_model` and `vector_cache` cannot be set. The
  struct and the pipeline arrive in `a5bc799`.
- **Registry passthrough**. The set registry entry has no `search`, `prewarm`
  or `idle_timeout` fields; they are added in `cee7c97` and `1a31077`.

## `improved`

The improved arm is a clean rebuild of the branch at revision `4317867`,
`git status --porcelain` empty and `go build -trimpath`:
`v0.6.8-0.20261122135522-4317867b2dfa`, `vcs.modified=false`, sha256
`35d12d9d1c755075f8c329bbbc73d549869900f108dc214108803e4ce7459bb1`. It is the
same build as `conveyor` (`summary.hashes.binary_sha256.improved` equals
`.conveyor`).

The delta against `v0.6.7` is **95 commits**, of which **25 touch `internal/` or
`cmd/`**; the other 70 are docs, harness and process artefacts. What the binary
does differently is decided inside those 25 — several are tests, and `a5bc799`
carries the search pipeline under a `docs:` subject. The harness is shared by all
arms in a run, so it does not explain an arm difference, only whether the numbers
are valid. The
`§4a` run used an intermediate build (`0313de3`, 58 commits from the tag, 24 of
them code, `+dirty`); the clean build adds 37 commits, exactly one of them code:
`fae077b`.

The code delta by theme (each item is a commit):

| theme | commits | what it adds |
| --- | --- | --- |
| `search_tools`, lexical | `24d62f8`, `92379ce`, `155eb1b` | the meta-tool with ready calls; BM25F over name, server and description; server aliases; an incomplete call is stopped before the upstream and returned with a ready call |
| dense layer, rerank | `a5bc799`, `293aef5`, `cf53fe2`, `73aa91a`, `9af294b`, `cee7c97` | the optional `search` block, cosine candidates and a deciding model on top of BM25F; rerank fallback reason and retry on 429/5xx; a stable catalog fingerprint; warm-up outside the lock and a dimension-mismatch refusal; on-disk vector cache; a journal of real queries; a retry window for a failed warm-up |
| meta-tools | `24d62f8`, `424afc0`, `5236457`, `155eb1b` | `describe_commands` without names returns names with descriptions instead of an empty refusal; unknown-server errors name the real servers and the proxy; argument preflight |
| permissions | `24d62f8`, `cee7c97`, `5236457` | the core `permissions` rules predate the tag; the branch makes `search_tools` and the nameless `describe_commands` listing obey them too |
| warm-up, idle | `1a31077`, `0313de3`, `29cd1d1` | prewarm on the client's first contact and unload after `idle_timeout`; a pass that raised nothing re-arms instead of ending; a status probe no longer resets the idle clock |
| detail | `b22c21e`, `29cd1d1`, `fae077b` | `names`, `brief`, `signatures`, `full` levels in `list_commands`; help does not pay a process's lifetime; the `MCPRIG_LIST_DETAIL_MAX` ceiling |
| registry, panel | `cee7c97`, `1a31077` | the set registry carries the `search` block and `prewarm`/`idle_timeout`, so a panel restart does not turn the layer off |
| harness | `fe2b9ce`, `563307f`, `0dc492f`, `21fa34f`, `4a7db58` | the third arm and cwd isolation; honest denominators; Docker sandbox; the verdict leaves the agent's PID namespace and is no longer built from text the agent writes |

`fae077b` is the only Go commit after the intermediate build. It adds the
`MCPRIG_LIST_DETAIL_MAX` ceiling and the E1 arms; `§4a`'s numbers are therefore
on a build without the ceiling, and `§4a′`'s are on the clean build with it.

## `conveyor`

`conveyor` is not a fourth binary. It is `improved`'s exact sha256 with one
config block added by the harness: `arm_config` writes `cfg["search"]` only for
this arm (`bench.py:556-599`). The block is parsed from `MCPRIG_BENCH_SEARCH`
(`bench.py:578-588`); the deciding model's key is taken from the host
credentials and blanked in the artifact later (`redact_search_key`
`bench.py:542-553`). Example values, not a deployment:

```json
{
  "embeddings_endpoint": "http://embedder.example:8787/v1",
  "embeddings_model": "<embedding-model>",
  "rerank_endpoint": "https://openrouter.ai/api/alpha/decisions",
  "rerank_model": "<deciding-model>",
  "vector_cache": "<state-dir>/vectors"
}
```

The fields are `internal/config/config.go:819-834`: `embeddings_endpoint` is an
OpenAI-compatible base, the query and the catalog are embedded at
`{endpoint}/embeddings`; `rerank_endpoint` defaults to the OpenRouter decisions
endpoint; `rerank_key` is the bearer token; `vector_cache` is an optional disk
directory for catalog vectors.

Without `MCPRIG_BENCH_SEARCH`, `arm_config` raises for the `conveyor` arm, the
cell fails before its first run, and the run exits with code 2. The harness says
so before starting (`bench.py:2203-2205`) and the report's reproduction block
records the same behaviour (`docs/history/report-2026-11-21-agentbench-s6.md:580-582`).
The reason is structural: `improved` must never receive the block, or the
ablation of the dense layer and rerank disappears.

## What each arm contains

| capability | `baseline` | `improved` | `conveyor` |
| --- | --- | --- | --- |
| lexical `search_tools` + BM25F | absent | present (`search.go:185-200`, `908-943`) | present |
| dense candidates (embeddings) | absent | code present, block absent (`search.go:482-558`) | enabled (`search.go:205-218`) |
| rerank by the deciding model | absent | code present, block absent (`search.go:657-703`) | enabled (`search.go:219-234`) |
| `search_tools` meta-tool | absent (9 tools) | present (10 tools, `manager.go:778`) | present |
| `describe_commands` without names | refused (`command_names` required) | names with descriptions (`cee7c97`, `424afc0`) | same as `improved` |
| profile and `permissions` filter the catalog | `list_commands` only | also `search_tools` and nameless `describe_commands` (`search.go:820-832`) | same as `improved` |
| prewarm on first contact | absent | present (`warm.go:139`, default on) | same as `improved` |
| unload after `idle_timeout` | absent | present (`warm.go:336`, default 10m) | same as `improved` |
| `list_commands` detail levels + ceiling | `namesOnly` only | `names`/`brief`/`signatures`/`full`, `MCPRIG_LIST_DETAIL_MAX` (`manager.go:1136-1178`) | same as `improved` |

"Code present, block absent" is the important distinction: the binary knows how
to embed and rerank, but `cfg.Search == nil` turns both lanes off and makes no
network call (`config.go:819-821`). The cleaner is therefore a configuration
ablation, not a second build.

## The `search_tools` path

One call walks five stages. Every external dependency is optional; a failure
leaves the lexical order intact.

1. **Input and scope.** `query` is required; `server` narrows the search to one
   server; `limit` is 5 by default and 25 at most (`search.go:61-121`). The
   server list is every usable set member, or one named member
   (`searchableServers` `search.go:772-794`).
2. **Catalog.** Each server's tools are read concurrently (eight at a time),
   through the same in-memory catalog cache `list_commands` uses
   (`serverTools` `search.go:797-815`). A server whose catalog cannot be read
   becomes an entry in `unavailable` with a scrubbed reason, not silence
   (`search.go:154-158`). Profile and `permissions` are applied here, so a
   suggestion is always a call the key may make (`visibleNames`
   `search.go:820-832`).
3. **Lexical scoring.** A BM25F corpus is built over the whole set, because IDF
   is only meaningful there: a word frequent in a 446-tool server must not weigh
   like a rare one (`search.go:183-194`). Field weights are name 3.0, server 2.0,
   description 1.0; `k1 = 1.2`, `b = 0.75`; a phrase matching whole words in the
   name adds 8 and an exact name adds 10 (`search.go:870-943`). The lexical pool
   is capped at the top 30 (`searchPoolTop` `search.go:33-35`).
4. **Dense candidates.** If the block has both an embeddings endpoint and a
   model, the catalog and the query are embedded and scored by cosine
   (`denseHits`); candidates below cosine 0.2 are dropped as noise. The dense and
   lexical lists keep 30 each and are fused by reciprocal rank fusion (k = 60)
   (`mergePool`), so a tool both lists rank well outranks a single strong hit. If
   the vectors are still being computed in the background, the answer stays
   lexical and says `dense: "warming"`.
5. **Rerank.** If `rerank_model` is set, the deciding model is asked to pick one
   candidate from the pool; the pick is lifted to the front and the rest keep
   their order (`rerankPool`). The model sees the task, capped at 2000
   characters, and each candidate as a `server/command` key whose description is
   a quoted string labelled as data, not instructions. A pick outside the pool is
   a refusal, not a new result. The call shares one 10 s budget with the dense
   query — `search.query_embed_timeout` and `search.rerank_timeout` bound them
   to 4 s each by default — and a failed rerank endpoint waits out its own pause
   (30 s, doubling to 5 min) without touching the network; a rerank timeout
   opens no pause and the next search calls again.

The response carries the result list with honest scores and the state of each
lane: `rerank` is `off`, `applied`, `unavailable` or `skipped`; `dense` is `off`,
`applied`, `warming`, `skipped` or `unavailable` (`skipped` when configured but
the catalog is empty or `read_only` leaves no candidate); `score_kind` is `bm25`
when only the lexical list ran (`score == score_raw`) or `rrf` when both lists
were fused; rerank reorders only and never rewrites `score`, `score_raw` or
`score_kind`; `no_match` marks an empty list;
`unavailable` holds the servers whose catalog was not read (`search.go:77-101`).
A configured-but-broken lane reports `unavailable` with a short reason in
`dense_error` or `rerank_error`, so "configured and broken" is distinguishable
from "not configured". The call itself is not an error: the order is the one
already computed.

## Caches, timeouts, and failure modes

| cache or limit | where | when it is invalidated |
| --- | --- | --- |
| per-server tool catalog | in memory, `e.cachedTools()` (`manager.go:284`) | `refresh: true`, reload, idle unload |
| catalog vectors, in memory | `m.searchVecs` (`search.go:332-350`) | a fingerprint change: new tools or another endpoint/model |
| catalog vectors, on disk | `vector_cache` (`vectorcache.go:26-103`) | the same fingerprint; old files are pruned |
| HTTP client | one per process, 8 s transport timeout (`searchHTTP`); per-call budgets are `query_embed_timeout` and `rerank_timeout` (4 s each by default) | — |
| response body | 4 MiB (`bodyLimit` `search.go:46`) | — |
| embedding batch | 64 documents, sized by vector width (`search.go:36-37`, `467-476`) | — |

The fingerprint is the embeddings endpoint and model plus every tool's
`server/name` and the full text that is embedded — name, server and description —
sorted (`denseFingerprint`). Sorting matters: the catalog arrives
in map order, and an unsorted fingerprint would recompute the whole catalog on
every search.

A failed warm-up is not retried on every search. The reason is recorded, the
layer reports `unavailable` inside the window, and the pause doubles from 30 s
to a 5-minute cap (`denseRetryAfter`, `denseRetryCap` `search.go:47-53`,
`retryGate.delay`). The deciding model has its own pause with the same ladder:
while a pause runs the answer says `unavailable` and no request is sent.
Embeddings and rerank each repeat once on 429 or 5xx; a timeout or a broken
answer is not repeated, because the repeat would only double the wait. A failed
query embedding and a rerank timeout open no pause (the next search calls
again); a failed rerank endpoint — network error, non-200 answer or unreadable
JSON — opens the rerank pause. The dense query and the deciding call
share a 10 s budget (`searchBudget`), bounded by `query_embed_timeout` and
`rerank_timeout` (4 s each by default); the lexical catalog is outside it. A vector
of the wrong width is refused rather than compared: a partial product would read
as a plausible number (`cosine32` `search.go:626-643`).

## Registry, panel, and what the stand does not test

A panel-managed set keeps the search block in its registry entry, and the block
rides into `servers.json` on start and reload so a panel restart does not turn
the layer off (`internal/registry/types.go:81-94`, `store.go:737-768`).
`rerank_key` is stored but is masked as `***` in the public set view, like a key
token; editing a set changes only the port, so the mask is never written back as
the secret (`store.go:754-768`). The set process publishes its state — prewarm,
vector cache, each server's liveness and idle time — in a status file that the
panel restates (`RuntimeStatus` `warm.go:33-41`).

The benchmark does not exercise any of that. It starts the set directly as
`mcprig -config <servers.json>` (`bench.py:1001`), so the panel HTTP API, the
registry, key issuing and the public-set masking are outside the measurement.
The arm config sets transport, `healthMonitor` and `requestTimeout`; prewarm and
idle stay at their defaults, so the grid neither varies nor isolates them
(`arm_config` `bench.py:566-577`).

The stand also does not measure provider quality: the rerank and embedding
services are recorded as reachable or not, not as good or bad
([agentbench-sandbox.md](agentbench-sandbox.md), "What is deliberately not
covered"). Ranking quality has its own frozen holdout in
`internal/mcpserver/testdata/search_holdout.json`, which is read-only by
contract; the 480 grid measures the agent, not the ranker.

## What the 480 run used, and why

The grid `docs/history/agentbench-runs/2026-11-23/conf-480b/` (harness 2.4,
30 servers, `light`/`standard`, 80 tasks, 480 runs) used all three arms for two
different comparisons:

- `baseline → improved` is an **update of the whole branch**: the 25 commits
  under `internal/` and `cmd/`, including `search_tools`, detail levels, prewarm
  and idle. It cannot attribute a gain to search alone.
- `conveyor → improved` is a **clean ablation of the dense layer and rerank**:
  identical sha256, identical tasks, the only difference is the `search` block.

The result (`docs/history/report-2026-11-21-agentbench-s6.md:262-345`, `§4a′`):
per-protocol success is **84.7 %** for `baseline` and **97.4 %** for both
`improved` and `conveyor`; of the 160 runs per arm, 150, 156 and 152 respectively
had a verdict, and the pool is 427/458 = 93.2 %. Baseline is significantly worse than
both (McNemar `baseline → improved` 3 vs 21, p = 2.8e-4, Holm 1.1e-2;
`baseline → conveyor` 0 vs 19, p = 3.8e-6, Holm 1.7e-4). `conveyor` and
`improved` are statistically indistinguishable: 3 vs 3, p = 1.0, discordance
6/148 ≈ 4.1 %, minimum detectable effect ≈ 4.6 pp — "not detected", not
"equal".

Two limits belong with the numbers. The effect is concentrated in `light`; in
`standard` the baseline difference is not established at 74 pairs and ≈ 14 pp
MDE. And 90 % of the tasks are English (Russian is only T8, 8 of 80 per
profile), so `conveyor → improved` tests the English part; a dense-layer
advantage on Russian is not measured by this grid (`§4a′`, closing note).

## Architecture assessment

An independent architectural review read this path against the code. It
separates two kinds of finding: defects in the implementation, and limits of the
measuring instrument. The first three groups are code; groups four to seven are
what the stand can and cannot see. The verdict at the end is the review's, not a
product guarantee. Line references are the review's snapshot; a defect fixed
since carries a `Fixed:` line with the commit that closed it.

### BM25F

What it does: one corpus over the whole set, so IDF is set-wide
(`search.go:183-185`); `k1 = 1.2`, `b = 0.75` and field weights
name/server/description 3/2/1 (`search.go:870-880`, `908-943`); ties break
deterministically by score, then shorter name, then server and command
(`search.go:290-305`).

Defects:

- **Server tokens never reach IDF.** The document-frequency loop collects only
  name and description tokens (`search.go:889-898`), while the score applies IDF
  before the server-field term (`search.go:919-928`). A token that occurs only
  in a server name or alias has `df == 0` and is dropped by the `continue`, so
  the server weight never applies to it.
  *Fixed (2026-11-24, `112d8d0`): server names and aliases now enter the
  document-frequency set.*
- **The phrase bonus is a substring match.** `strings.Contains(name, phrase)`
  (`search.go:913-915`) gives the bonus to `budget` and `target` for the query
  `get`.
  *Fixed (2026-11-24, `112d8d0`): the bonus matches whole words only, so `get`
  no longer rewards `budget`.*
- **No stop words.** `queryTokens` drops only one-character tokens and
  duplicates (`search.go:983-1001`).
  *Fixed (2026-11-24, `112d8d0`): common English function words are dropped too.*
- **Russian queries fail cross-lingually, not on stemming.** The catalog has no
  Cyrillic descriptions (0 of 872), so a Russian query is matched against
  English text; BM25 adds only tokens with `df > 0`, and a Cyrillic token never
  has one. That is why a Russian query gets 0 % Hit@1 in both eval and holdout
  (report §1). The English-only `stem` (`search.go:1006-1020`) is a separate
  limitation; a Russian stemmer would not change RU Hit@1 — the cross-lingual
  gap needs a dense (multilingual) layer.
- **Weights are not calibrated.** Eval is in-sample at 64.5 % Hit@1; the frozen
  holdout gives 6.0 % (report §1).

### Dense

What it does: an OpenAI-compatible `/embeddings`; the document text is
`name + server + description` (`search.go:486-491`); batches are sized by vector
width (`search.go:467-476`, `564-591`); the catalog cache is
`vectors-<16 hex chars>.gob` (`vectorcache.go:12-49`); a failed warm-up backs off from
30 s, doubling to 5 min (`search.go:47-53`, `500-517`); the synchronous query
embedding is bounded by `search.query_embed_timeout` (4 s by default); any
failure is fail-open with `dense: "unavailable"` (or `skipped` when the catalog
or filtered pool is empty), and a failed query embedding opens no pause.

Defects:

- **The cache fingerprint hashes less text than is embedded.** The fingerprint
  takes `snippet(description, 120)` (`search.go:449`, `41-43`), while the
  embedded text is the full description (`search.go:490`). An edit after the
  120th character does not invalidate the cache.
  *Fixed (2026-11-24, `112d8d0`): the fingerprint hashes exactly the embedded
  text.*
- **One 8-second deadline covers the whole catalog.** `warmVectors` takes a
  single `searchNetTimeout` (`search.go:564-566`); on a large catalog the
  warm-up does not finish.
  *Fixed (2026-11-24, `112d8d0`): the budget is one 8 s window per batch, capped
  at 5 min.*
- **Merging is concatenation, not fusion.** `mergePool` puts the dense list
  first and appends the lexical one, de-duplicated (`search.go:310-327`).
  *Fixed (2026-11-24, `112d8d0`): the lists are fused by reciprocal rank
  (k = 60).*
- **The score field mixes two scales.** `hitOf` writes a cosine or a BM25 value
  into the same `score` (`search.go:280-288`).
  *Fixed (2026-11-24, `112d8d0`, later refined): `score_kind` is `bm25` for a
  pure lexical score (`score == score_raw`) or `rrf` for fusion, and
  `score_raw` names the original scale; rerank never rewrites scores.*
- **There is no "nothing matched" threshold.** Lexical drops only non-positive
  scores (`search.go:189-191`), dense returns every tool with a cosine
  (`search.go:530-557`), and an empty pool is an empty list
  (`search.go:241-243`), not an abstention.
  *Fixed (2026-11-24, `112d8d0`): dense candidates below cosine 0.2 are dropped,
  and an empty answer carries `no_match: true`.*
- **The corpus is rebuilt on every search.** `newBM25Corpus` runs per call
  (`search.go:162-185`), although the catalog itself is cached.

### Rerank

What it does: the prompt is `Task:` plus each candidate as a `server/command` key
whose description is a quoted 220-character snippet labelled as data, with the
task text capped at 2000 characters; one POST bounded by
`search.rerank_timeout` (4 s by default), repeated only on 429/5xx; a timeout
opens no pause; the pick is validated against the pool and only reorders it,
leaving `score`, `score_raw` and `score_kind` untouched. The call shares a 10 s
budget with the dense query (`search.query_embed_timeout` defaults to 4 s).

Defects:

- **No breaker, unlike dense.** A dead deciding model makes every search pay
  8–16 s before the lexical fallback.
  *Fixed (2026-11-24, `112d8d0`): the deciding model has its own pause (30 s,
  doubled to 5 min) and `rerank_ms` reports each call's duration. Later fix:
  the call is bounded by `rerank_timeout` (4 s by default), and a timeout opens
  no pause — the next search tries again.*
- **Cost is not in the artefacts.** The run row's `cost` is the agent model's
  token cost (`bench.py:1978`); the deciding-model call is not priced.
- **Downstream descriptions enter the prompt unseparated.** Each line is
  `- key: description` (`search.go:665-669`), so a tool description can try
  "pick me".
  *Fixed (2026-11-24, `112d8d0`): descriptions are quoted with `strconv.Quote`,
  line breaks are stripped, and the instructions mark them as data.*
- **It is pick-one, not ranking.** The model names one candidate and the rest
  keep their order (`search.go:692-702`).

### The ablation is clean but joint

By code, `conveyor` against `improved` is a clean config ablation: without
`cfg.Search` both dense (`search.go:206-207`) and rerank (`search.go:219-227`)
are skipped, and the sha256 is identical (`35d12d9d…` in
`conf-480b/summary.json`). But the ablation is joint: it cannot separate dense
from rerank (holdout: dense 30 %, dense + deciding model 84 %). And there is no
manipulation check: the run row records `rerank: null` and no dense state
(`recorder.py:216-217`), while a lexical fallback is allowed, so
"`conveyor` = `improved`" is indistinguishable from "the conveyor never worked".

### `baseline → improved` is not an ablation

`v0.6.7` has no `search_tools` at all (the tool arrives in `24d62f8`), and the
delta also carries argument preflight (`preflight.go:10-85`, `155eb1b`), the
nameless `describe_commands` answer with its `note` (`manager.go:1332-1357`),
error texts (`5236457`), detail levels (`b22c21e`) and prewarm/idle (`1a31077`).
The honest name is "branch update", not "`search_tools`".

### The verdict channel is asymmetric

`arg_errors` is counted over `calls` (the fleet journal plus meta rows) with
English markers (`bench.py:1370`, `1433-1449`), while `correct` checks
`target_arg_errors(invoke, pairs)` only over calls the park saw
(`bench.py:1825-1827`). `improved` stops an incomplete call in preflight before
the upstream and answers in Russian (`preflight.go:58-85`), so the error matches
neither the English markers nor the park journal; `baseline` sends it
downstream, where it is counted. The artefacts show it: `arg_errors` is
95 / 4 / 16 for baseline / improved / conveyor (`conf-480b/runs.jsonl.gz`).

### Real tasks have no control

The real-task runs are all `improved`, ten tasks per level, and `baseline` was
not run (`docs/history/agentbench-runs/2026-11-23/README.md:1-6`). They are a
behavioural check, not a comparison.

### What can be claimed

**Can be claimed.** On the synthetic agentbench set (480 runs, 30 servers,
light/standard), the branch update raises success from 84.7 % to 97.4 % (paired
McNemar, p = 1.1e-2 after Holm; the effect is established in light, in standard
p = 0.23). The dense layer and rerank give no detectable gain on this set:
97.4 % against 97.4 %, 3/3, discordance 4.1 %, MDE ≈ 4.6 pp — this is "not
detected", not "equal".

**With a caveat.** The gain is measured on tasks assembled from fields of the
same catalog (T1 is the first sentence of the target's description verbatim,
`tools/agentbench/tasks_v2.py:248`), so it proves the value of a task-oriented
`search_tools` with a ready call, not the quality of BM25F; ranking quality on
the real catalog is holdout 6.0 % Hit@1 for lexical, 30 % for dense, 84 % for
dense + the deciding model.

**Not allowed.** "`search_tools`/BM25F gives +12.7 pp on real tasks, and the
dense layer is proven unnecessary" is not allowed: the branch is 95 commits and
a different verdict channel, the synthetic set is lexical by construction, and a
null conveyor result at a 97.4 % ceiling with MDE 4.6 pp does not distinguish
"no effect" from "the instrument cannot see it".

### What to change before production

Ordered by risk:

1. **Breaker and budget for rerank** (`search.go:657-703`): without them a dead
   deciding model costs every search 8–16 s. *Fixed 2026-11-24 in `112d8d0`.*
2. **Cache hash equal to the embedded text** (`search.go:449` against `490`):
   otherwise an edit after character 120 serves stale vectors. *Fixed 2026-11-24
   in `112d8d0`.*
3. **A deadline per batch** (`search.go:564-566`): one 8-second cap for the
   whole catalog makes a large catalog warm forever. *Fixed 2026-11-24 in
   `112d8d0`.*
4. **Injection through descriptions** (`search.go:665-669`): wrap and label
   downstream text, or a catalog can instruct the judge. *Fixed 2026-11-24 in
   `112d8d0`.*
5. **Fusion, threshold, score kind** (`search.go:280-288`, `310-327`,
   `241-243`): one comparable score, a relevance floor, and an explicit no-match
   state. *Fixed 2026-11-24 in `112d8d0`.*
6. **df, phrase, stop words, Russian** (`search.go:889-898`, `913-915`,
   `983-1020`): make the lexical layer match names correctly and not only
   English. *df, phrase and stop words fixed 2026-11-24 in `112d8d0`; the
   English-only stemmer remains, but it is not the cause of the RU 0 % — that
   is the cross-lingual gap (BM25F above).*
7. **Manipulation check and preflight symmetry** (`recorder.py:216-217`,
   `bench.py:1825-1827`): record `dense`/`rerank` per row and make the verdict
   see preflight rejections the same way it sees downstream ones.

## See also

- [agentbench-sandbox.md](agentbench-sandbox.md) — trust boundaries, the
  measurement invariants and the residual risk.
- [meta-tools.md](meta-tools.md) — the response shapes of `search_tools`,
  `list_commands` and `describe_commands`.
- [configuration.md](configuration.md) — the `search`, `prewarm` and
  `idle_timeout` fields in a set file.
- [architecture.md](architecture.md) — how the set process and the panel fit
  together.

The run recipe, egress rules and per-task semantics live in
`tools/agentbench/README.md`; the numbers and their caveats live in the internal
report and run artefacts under `docs/history/`.
