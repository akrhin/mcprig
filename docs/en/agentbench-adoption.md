[← Docs index](index.md)
EN · [RU](../ru/agentbench-adoption.md)

# The adoption branch: baseline vs improved

Two builds of mcprig are documented side by side: the tagged release and the
pre-release head of the `feat/agent-adoption` branch. This page says what each
build is for, what the branch adds, and what the preregistered paired A/B on 60
real tasks (2026-11-27) measured. The result in one sentence: **the branch build
is non-inferior to the release at the preregistered −5 pp margin, and the run
found no statistically significant difference between the two builds.**
Superiority is not claimed.

The instrument is described in [agentbench-sandbox.md](agentbench-sandbox.md);
the earlier synthetic programme (480 runs) is in
[agentbench-testing.md](agentbench-testing.md); the arm construct and the
`search_tools` pipeline are in [agentbench-arms.md](agentbench-arms.md).

## Two published builds

| build | what it is | version | revision | sha256 of the measured binary |
| --- | --- | --- | --- | --- |
| `baseline` | the last tagged release; what the install docs and the release archives ship | `v0.6.7` | `57a705f` | `ab380a2f…` |
| `improved` | the head of `feat/agent-adoption` at the time of the measurement; not a release, no archives | `v0.6.8-0.20261126194537-eb7e119394f4` | `eb7e119` | `37d15a28…` |

Both binaries were built from clean trees (`vcs.modified=false`, recorded via
`go version -m`), and both are published in the sense that their full provenance
is fixed: binary hashes, revisions, per-arm config hashes, task and verifier
hashes are all in the run's `summary.json`. The sha256 pins the exact binary of
this run, not just the source: the `v0.6.7` binary measured in the 480-grid
campaign was built with `-trimpath` and has different bytes (`c2b6c598…`) from
this run's `ab380a2f…`, same tag and clean tree notwithstanding.

The two builds answer different needs. The baseline is what an installer gets
today. The improved build is the branch that is being evaluated for the next
release, and this page is the evidence record for that evaluation — not a claim
that it is better.

### Measured build vs branch head

Every number on this page belongs to `eb7e119` (binary `37d15a28…`) — the build
that ran the 60 pairs. After the run, three commits landed on the branch:
`1a8f457`, a security fix that masks the deciding model's key in the rerank
failure path (a 4xx/5xx body from the rerank endpoint echoes the
`Authorization` header, and the key could surface in `rerank_error`, the
`queries-*.jsonl` journal and the recorded pause reason); `0f7c2c2`, which only
adds tests; and `5c73e9c`, which fixes the registry `aliases` round-trip, the
`invoke_many` key quota on calls refused before the upstream, the reporting of
an applied `search` block on reload, and a hardcoded path in the benchmark
harness. The branch head for the release/PR is `90d3f54` — the
documentation-only commit on `5c73e9c`. None of the three code commits changes
the frozen tasks, the verifier or the arm configurations of the measured run:
the rerank path the security fix guards runs only with a configured `search`
block, and neither A/B arm had one.

The post-fix check on the head was a five-task smoke (the recipe of
[smoke-final](../history/agentbench-runs/2026-11-26/smoke-final/README.md)),
run on 2026-11-27 as `20261127-130631`: **10/10** `answer_correct` — both arms
on all five tasks, `rh09` true in both, zero unverified, zero timeouts, empty
`failed_cells` and `scrub_errors`, 218 calls; the Go suite on the head passes
(`go test ./... -race -count=1 -p 1`, 17/17 packages, 0 FAIL). The improved
binary was built from `90d3f54` (`bd7b85c0…`, clean tree); the baseline was a
fresh clean rebuild of `v0.6.7` (`898ca727…`, same `57a705f` source — Go
binaries embed build paths, so it is not byte-identical to the 60-pair
baseline `ab380a2f…`). This smoke is a post-fix check of the head, not a
re-measure of the 60 pairs: every comparison number on this page belongs to
`eb7e119` against `ab380a2f…`.

## What improved adds over v0.6.7

The user-visible delta (details on the linked pages; the full list is in
[CHANGELOG.md](../../CHANGELOG.md) under `[Unreleased]`):

- **`search_tools`, the tenth meta-tool** — a task in words in, ranked tools
  with a ready call out. BM25F over tool name, server and description across the
  whole set; an optional `search` block in `servers.json` adds dense candidates
  (embeddings, reciprocal-rank fusion, cosine floor) and a rerank by a deciding
  model, with a retry breaker and a shared 10 s budget.
  [meta-tools.md](meta-tools.md#search_tools),
  [configuration.md](configuration.md), pipeline detail in
  [agentbench-arms.md](agentbench-arms.md#the-search_tools-path).
- **Catalog volume control** — `list_commands` gains `detail` levels
  (`names`/`brief`/`signatures`/`full`) and the `MCPRIG_LIST_DETAIL_MAX` ceiling;
  `describe_commands` without names returns the server's tool list with
  descriptions instead of a refusal.
- **Prewarm and idle unload** — a set warms its catalog on the client's first
  contact (`prewarm`, on by default) and unloads after `idle_timeout` (default
  `10m`); the set process writes a runtime status file
  (`prewarm`, `search: {vectors: off|warming|ready}`, per-server liveness) that
  `mcprig status` and the panel restate; the registry carries
  `search`/`prewarm`/`idle_timeout`, so a panel restart does not turn them off.
- **Argument preflight** — an incomplete `invoke_command` is stopped before the
  upstream, and the error carries a ready call instead of a bare failure.
- **Query journal** — every `search_tools` call lands in a
  `queries-YYYY-MM-DD.jsonl` next to the set's call history.
- **Search-layer fixes** since the branch's first measured build: RRF fusion
  instead of concatenation, comparable `score` with `score_kind`/`score_raw`,
  an explicit `no_match`, BM25F document-frequency, phrase and stop-word fixes,
  a cache fingerprint equal to the embedded text, a per-batch warm-up budget,
  downstream descriptions quoted as data (prompt-injection hardening), and a
  breaker for a dead deciding model.

**In this A/B the improved arm ran with defaults: no `search` block was
configured**, so the lexical `search_tools` was live and the dense + rerank
lanes were off. The harness never gives the `improved` arm the search block —
that configuration is reserved for the `conveyor` ablation
([agentbench-arms.md](agentbench-arms.md)). The measured difference is therefore
"the whole branch update in its default configuration", and it cannot be
attributed to any single feature.

## The 60-pair A/B (2026-11-27)

### Design

Preregistered before any data was collected
([agentbench-60pair-prereg-2026-11-26.md](../history/agentbench-60pair-prereg-2026-11-26.md),
commit `a0c1539`): after the run started, the tasks, the metric and the analysis
did not change and the p-value was not recomputed.

- Paired design: the same frozen 60 real tasks (30 medium + 30 hard), one run
  per task per arm. Success is the binary `answer_correct` against the world
  verifier — Gitea state, files and tests in the task's world, not the answer's
  prose (the judge and rubric were not run).
- The world: a seeded Gitea repository (issues, PRs, branches, a vendored Go
  module with a known CVE), serena (LSP over the agent's checkout) and xerj
  (evidence search) — 3 servers behind the proxy, `light` profile.
- One cell, `s3-light-deepseek-v4.1-flash`: model `opencode-go/deepseek-v4.1-flash`
  under opencode v2.4.2, agent `build`.
- `--reps 1`, `--jobs 1`, task timeout 900 s, port base 9600, seed 20261119,
  bench version 2.4, Docker image `agentbench:1` (`sha256:838672cd733a…`).
- Isolation: a world per arm, egress only to `opencode.ai:443`, credentials
  scrubbed from the artifacts; all isolation flags true for both arms. Each
  arm's config hash is unique and stable across the run
  (`config_sha256` = `config_sha256_end`).
- Arms ran sequentially, not randomized: all 60 baseline runs first
  (2026-11-26 21:40:54 → 23:41:09 UTC), then all 60 improved runs
  (23:41:27 → 2026-11-27 02:11:44 UTC). Wall time ≈ 4 h 34 min.
- Statistics per the preregistration: the paired difference improved − baseline,
  exact McNemar two-sided; the 95 % CI from a cluster bootstrap over tasks
  (10 000 resamples, seed 20261119). The non-inferiority margin was fixed at
  −5 pp before the data.

### Result

All 60 pairs have a verdict in both arms; nothing was excluded from McNemar.

| arm | n | success | rate | 95 % CI (cluster) | 95 % CI (Wilson) |
| --- | --- | --- | --- | --- | --- |
| baseline | 60 | 48 | 80.00 % | [70.0; 90.0] | [68.2; 88.2] |
| improved | 60 | 52 | 86.67 % | [76.7; 95.0] | [75.8; 93.1] |

| paired metric | value |
| --- | --- |
| difference (improved − baseline) | **+6.67 pp** |
| 95 % CI (cluster bootstrap over tasks) | **[−3.33; +16.67] pp** |
| exact McNemar, two-sided | **p = 0.34375** (Holm 1.0 — not significant at 0.05) |
| discordant pairs | 10 of 60 (both ok: 45) |
| b (only baseline succeeded) | 3: `rh03`, `rh10`, `rm17` |
| c (only improved succeeded) | 7: `rh12`, `rh17`, `rh19`, `rh24`, `rm04`, `rm12`, `rm23` |
| non-inferiority, margin −5 pp | **met**: the CI lower bound −3.33 pp is above −5 pp |

**The reading.** The improved build is non-inferior to the baseline at the
preregistered −5 pp margin, and there is no statistically significant difference
between the builds. The +6.67 pp point estimate favours improved, but the CI
covers zero, p = 0.34375, and the run is not powered for an effect of this size —
the report makes no superiority claim, and neither does this page.

Sign convention: `stats.json` stores the difference as baseline − improved
(−6.67 pp, CI [−16.67; +3.33] pp); the report and this page use the
preregistered direction, improved − baseline. It is the same estimate with the
opposite sign, and the non-inferiority verdict does not depend on the
convention.

The hard/medium breakdown is exploratory, with no multiplicity correction and no
per-slice CIs (too few discordant pairs):

| slice | pairs | baseline | improved | b | c | exact McNemar p |
| --- | --- | --- | --- | --- | --- | --- |
| real-hard | 30 | 23 (76.67 %) | 25 (83.33 %) | 2 | 4 | 0.6875 |
| real-medium | 30 | 25 (83.33 %) | 27 (90.00 %) | 1 | 3 | 0.625 |

### Secondary metrics (descriptive)

| metric | baseline | improved |
| --- | --- | --- |
| steps, mean per run | 21.68 | 26.97 |
| `invoke_calls`, mean per run | 28.77 | 33.17 |
| p50 wall, real-hard | 95 451.0 ms | 133 721.5 ms |
| p50 wall, real-medium | 66 685.0 ms | 70 756.5 ms |

Call and step accounting is self-reported (`calls_untrusted_runs` = 120 of 120,
source `mcprig-stats (self-reported)`) and is not independently verified. These
metrics are descriptive secondary outcomes, not a comparison result, and they
cannot prove that "there were no calls".

### Run integrity

- 120 runs (60 tasks × 2 arms), 4 337 calls, 2 731 transcripts, 0 broken lines.
- 0 unverified runs, 0 timeouts, 0 interrupted runs, 0 probe errors, 0 injected
  failures; `failed_cells`, `scrub_errors` and `degraded` are empty;
  `calls_source_mismatch` 0; the verdict source is the world for all 120 runs.
- 2 runs (1.67 %) exited non-zero with `failure_kind = agent` — an agent crash,
  not a stand failure: `rh24` in baseline and `rh10` in improved. Both were
  counted as failures (`answer_correct = false`) and not excluded; both land in
  discordant pairs (`rh24` ∈ c, `rh10` ∈ b).

## What this run cannot show

- **Power.** 60 pairs reliably detect an effect of roughly 13 pp or more, or a
  large regression; for a 3.5 pp effect the power is ~2.4 % (at 14 %
  discordance). 80 % power would need ~130 discordant pairs — on the order of
  930 tasks. The actual discordance here was 10/60 ≈ 17 %.
- **One cell.** 3 servers, `light`, one model, one agent, `reps = 1`. The
  measurement does not support generalizing to other models, profiles or park
  sizes.
- **Sequential arms.** No randomization or alternation: drift of external
  conditions over the ~4.5 h (the model endpoint, the network) is mixed with the
  arm and is not controlled.
- **Self-reported counters.** The call and step accounting comes from the arm's
  own statistics.
- **Two agent crashes.** Counted as losses of the losing arm; at 10 discordant
  pairs each crash moves the point estimate by ~1.7 pp.
- **The verifier is trusted, not audited.** The world verifier is fixed by hash
  (`7c64ad7a…`); the judge and rubric were not run, so answer-text quality was
  not scored, and the transcripts were not analyzed — including the causes of
  the two crashes.
- **No repeats.** ICC is not estimated (`reps = 1`, `icc_source = assumed-0`,
  design effect 1.0); the sign stability of the effect across seeds is not
  checked.

## Positioning

This is an internal vendor non-inferiority A/B on one cell, not a benchmark
study. Its numbers are not comparable with LiveMCPBench (70 servers / 527 tools /
95 tasks), MCP-Atlas (36 servers / 220 tools) or RAG-MCP (degradation up to
11 100 servers): the metric differs (end-to-end world-verified task success
against their retrieval/pass-rate), the denominator differs (60 paired tasks,
one model, `reps = 1`), and the scale differs (3 servers / `light`). No novelty
is claimed — paired McNemar and non-inferiority are standard methods; the
contribution is a measurement on the project's own frozen set with fixed
provenance. The external-work table is in
[agentbench-testing.md](agentbench-testing.md#5-external-research).

## Relation to the earlier runs

- **The 480-run synthetic grid (2026-11-23)** — three arms on generated tasks,
  with a different success definition (tool hit plus nonce). Its baseline was
  significantly worse on that set; the tasks are assembled from the catalog's
  own fields, so the gain does not transfer to real requests as a number.
  [agentbench-testing.md](agentbench-testing.md).
- **The first 60-pair real-task A/B (2026-11-24)** — a different cell
  (5 servers / `standard`), an earlier improved build (`4317867`), and three
  baseline timeouts that left 57 paired verdicts: +3.5 pp, CI [−5.3; +14.0],
  p = 0.727 ([testing §3.10](agentbench-testing.md#310-ab-on-60-real-tasks)).
  It was not preregistered. The runs are not pooled.
- The 2026-11-27 run described here is the only preregistered real-task
  comparison, and the only one on the measured branch build (`eb7e119`) with a
  verdict in all 60 pairs. The 2026-11-24 run remains in the record as history.

## Gates and smoke on the measured build

The harness gate `scripts/agentbench-gate.sh` passed on `eb7e119` (logs:
`docs/history/agentbench-runs/2026-11-26/gates-final3/`):

| step | result |
| --- | --- |
| `py_compile` over `tools/agentbench` | ok |
| harness unit tests (`test_bench`, `test_stats`, `test_egress`) | 516 tests, OK |
| world isolation (`test_world_security`) | 12 tests, OK |
| fake fleet (`test_fleet`) | 39 tests, OK |
| Docker world against a live Gitea (`test_world`) | 206 tests, OK |
| `scripts/docs-check.sh` | 5/5 checks |
| leftover containers and networks after the gate | none |

The smoke run on the exact two binaries of the A/B
([smoke-final](../history/agentbench-runs/2026-11-26/smoke-final/README.md)):
5 real tasks × both arms, `answer_correct` **10/10**, 245 calls, zero
unverified, zero timeouts, empty `failed_cells` and `scrub_errors`. The 60-pair
run itself then produced a verdict in 120/120 runs (above).

## How to reproduce

Prerequisites: the Go toolchain (`go.mod` asks for 1.27.5; `GOTOOLCHAIN=auto`
fetches it), Docker (rootless works; the world tests want ~10 GiB free),
Python 3, and opencode 2.4.x with credentials for the model endpoint. The world
template ships vendored (`tools/agentbench/world/template/vendor/`), so the
cells build offline; the agent's container reaches only the model endpoint.

```bash
# 1. the harness gate (writes its logs under docs/history/agentbench-runs/<date>/gates/)
bash scripts/agentbench-gate.sh          # add --quick to skip the Docker world

# 2. the two binaries, each from a clean tree
git checkout v0.6.7
go build -o mcprig-baseline ./cmd/mcprig
git checkout eb7e119
go build -o mcprig-improved ./cmd/mcprig

# 3. smoke: five real tasks × both arms
OUT=<a writable directory>
MCPRIG_BASELINE=$PWD/mcprig-baseline MCPRIG_IMPROVED=$PWD/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 \
  --only rm07,rh09,rm06,rm08,rm29 \
  --task-timeout 900 --jobs 1 --out "$OUT"

# 4. the 60-pair run as measured (~4.5 h wall; the preregistered command —
#    seed 20261119 and port base 9600 are the bench defaults)
MCPRIG_BASELINE=$PWD/mcprig-baseline MCPRIG_IMPROVED=$PWD/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --real-level medium+hard \
  --reps 1 --task-timeout 900 --jobs 1 --out "$OUT"
```

Reproduction notes:

- A rebuilt binary will not carry the recorded sha256 — build paths and flags
  enter the bytes. The revisions pin the source; the hashes pin the binaries of
  the recorded run.
- The verdicts are bound to the frozen verifier
  (`verifier_sha256` `7c64ad7a…` in `summary.json`). Running from any other
  checkout measures other code, and the numbers are not the ones reported here.
- `--reps > 1` with `--tasks real` exits with code 2 (the repeats would share
  one world); `--task-timeout` below 600 with `--tasks real` also exits 2 before
  any container starts.
- Egress is limited to `opencode.ai:443` for the agent; model credentials are
  scrubbed from the artifacts after the run.
- Step 2 checks out `eb7e119`, the measured build; the branch head has since
  moved to `90d3f54` (see "Measured build vs branch head" above).

## Where the numbers live

| artifact | path |
| --- | --- |
| the run report (the source of every number above) | `docs/history/agentbench-runs/2026-11-27/ab-real60/report.md` |
| conditions, isolation, hashes, integrity counters | `docs/history/agentbench-runs/2026-11-27/ab-real60/summary.json` |
| aggregates: CIs, McNemar, times, tokens | `docs/history/agentbench-runs/2026-11-27/ab-real60/stats.json` |
| 120 run rows: verdicts, times, steps, calls, answer texts | `docs/history/agentbench-runs/2026-11-27/ab-real60/runs.csv` |
| the 60 tasks as both arms saw them | `docs/history/agentbench-runs/2026-11-27/ab-real60/tasks.json` |
| the preregistration, fixed before the data | `docs/history/agentbench-60pair-prereg-2026-11-26.md` |
| the gate logs on `eb7e119` | `docs/history/agentbench-runs/2026-11-26/gates-final3/` |
| the smoke on the same binaries | `docs/history/agentbench-runs/2026-11-26/smoke-final/` |

The raw run directory (the worlds, `runs.jsonl`, `calls.jsonl`, transcripts) was
not moved into the repository and is not kept after cleanup; the hashes of the
tasks, catalog, verifier, configs and binaries in `summary.json` are the
provenance of record.

## See also

- [agentbench-testing.md](agentbench-testing.md) — the synthetic 480-run
  programme, what it established, and the external-research table.
- [agentbench-arms.md](agentbench-arms.md) — the arm construct, the
  `search_tools` pipeline, and what each arm of the 480 grid contained.
- [agentbench-sandbox.md](agentbench-sandbox.md) — trust boundaries and the
  measurement invariants of the stand.
- [meta-tools.md](meta-tools.md#search_tools) — the `search_tools` response
  shape.
- [configuration.md](configuration.md) — the `search`, `prewarm` and
  `idle_timeout` fields of a set file.
