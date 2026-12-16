[← Docs index](index.md)
EN · [RU](../ru/agentbench-testing.md)

# AgentBench: what we measured

This page records the measurement programme behind the agent-adoption work: what
the benchmark counts as success, how the runs were set up, every number that
survived review, and what those numbers do and do not support. The sandbox
itself is described in [agentbench-sandbox.md](agentbench-sandbox.md); this page
is about results.

The runs are historical. They were produced between 2026-11-19 and 2026-11-24
on benchmark versions 2.3 and 2.4, mostly with one agent model
(`opencode-go/deepseek-v4.1-flash`). Where a number comes from a run whose
artifacts were deleted during cleanup, the text says so. Nothing here is a
product guarantee; it is a record of what was observed.

Source of the numbers: `docs/history/report-2026-11-21-agentbench-s6.md`
(sections cited as "report §N") and the run artifacts under
`docs/history/agentbench-runs/`. Each table names the section or artifact it
comes from.

## 1. What is measured, and what is not

A run is one task executed by one agent against one arm in one cell. The primary
metric is `answer_correct`:

> the agent invoked the target tool, the arguments were accepted, and the final
> assistant message contains `ok:<tool>#<nonce>` for that tool.

The nonce is read from the fleet journal and is unique per tool, so a call to a
neighbouring tool cannot produce the target marker (sandbox invariant I4). For
chains (T5/T9) both steps must carry the id. T6 is the abstention task: success
means the answer `NO_SUITABLE_TOOL` and **no** fleet call at all. In the 480-run
rerun, 36 of 427 successes were T6 abstentions, 12 per arm; all three arms were
12/12 (report §4a′).

This is not "the task was solved". It says the right tool was chosen, the call
went through, and the answer quoted the receipt. Semantic quality is judged only
by the judge, and only for some task types.

The real-world task set replaces the text marker with world state: a branch, a
commit, a PR, a comment, a file, or an index entry. There `correct = world.ok and
world_after.ok and exit_code == 0`; a failed `world_after` is a loss
(`failure_kind="world_after"`), not an unverified row (report §4a; task design in
`docs/history/agentbench-real-tasks-design.md`). An exception inside the check itself
is *not* a verdict: the row is unverified with `verify_error` (or `world_after_error`),
and `SandboxGone` from the stand goes to `failed_cells` — the stand's failure is never
the agent's loss.

**What counts as success.** The world is in the required state **and** the agent
exited with code 0. If the world is correct but the agent exited non-zero, the
run is an agent failure (`failure_kind="agent"`): a crash after writing leaves
the world right, but the agent did not finish (this is `rh13`: `world.ok=true`,
`exit_code=1`). Timeouts, stand interruptions and unverified runs are not in the
success denominator; they are counted separately.

Two denominators are reported everywhere:

| denominator | what it divides by |
| --- | --- |
| per-protocol | runs that produced a verdict |
| ITT | all launched runs, including timeouts, harness failures and unverified rows |

## 2. How it is measured

### Environment

The agent runs in a container with no default route, no host home, no Docker
socket and a read-only client config. The MCP set, the fleet and the egress
sidecar are on the trusted side. Isolation and the eleven invariants are
described in [agentbench-sandbox.md](agentbench-sandbox.md); the run layout lives
in `tools/agentbench/README.md`.

Two parks are used:

- **synthetic** (`fakefleet`): generated MCP servers with synthetic schemas;
  the fleet journals every call and is the ground truth for invocations.
- **real world**: a local Gitea container (SQLite, seeded repository `bench/app`,
  six issues, three PRs, a broken test), a work tree without `.git`, a xerj index
  over logs/PDF/CSV, and serena over the checkout. Each arm gets its own world
  since bench 2.4, because a shared world lets the second arm see the first
  arm's branches and PRs. There are 30 tasks: 10 light, 10 medium, 10 hard
  (`docs/history/agentbench-real-tasks-design.md`).

### Verification channels

| channel | used for | what gives the verdict |
| --- | --- | --- |
| `echo` | synthetic runs | marker in the final answer, nonce from the fleet journal |
| `world` | real tasks | state of the Gitea world, files, xerj/serena facts |
| `judge` | semantic scoring only | a separate model, `opencode-go/glm-5.3-flash` |

The judge never contributes to the numbers in §3–§4a′; those are structural. In
`real` mode `--verify echo` always yields a `probe_error`, because the nonce only
exists in the fake fleet's journal (`tools/agentbench/README.md`).

### Statistics

- **Wilson interval** treats runs as independent. It is the naive interval and
  overstates precision when the same task is repeated.
- **Cluster bootstrap** resamples by task (`task_id`), 10 000 resamples, seed
  20261119. This is the primary interval. Caveat from the report: templates
  `t01…t80` are reused across cells with different texts and targets, so a
  cluster is a template, not a unique task.
- **McNemar** is paired by run. Holm correction is applied across all comparison
  rows; many rows are duplicates (`all` vs `tier=30` vs `model` vs `agent`), so
  the number of unique comparisons is reported separately.
- **Task-level check** averages success per `task_id` over runs with a verdict,
  then applies an exact sign test to the paired per-task proportions. This is the
  cluster-robust counterpart to McNemar.
- **Power**: MDE (minimum detectable effect) is stated for each non-significant
  comparison, so "not detected" is not read as "equal".
- **Seed**: tasks and bootstrap use seed `20261119`; the Gitea world is seeded
  deterministically.

### Arms

| arm | `search_tools` + BM25F | dense layer | rerank |
| --- | --- | --- | --- |
| `baseline` | no | no | no |
| `improved` | yes | no | no |
| `conveyor` | yes | yes | yes |

`baseline` is `v0.6.7` (revision `57a705f`, sha256 `c2b6c598…`). `improved` and
`conveyor` in the final runs are the same clean build from `4317867`
(sha256 `35d12d9d…`, `vcs.modified=false`); only the `search` block differs.
The 480-run run in §4a used a dirty `improved` build (`0313de3`, `c8076a72…`),
so it is not directly comparable with §4a′.

For the E1 experiment the arms are `names`, `brief` and `full`: one `improved`
binary with `MCPRIG_LIST_DETAIL_MAX` set to the level, which caps the detail of
`list_commands` (`tools/agentbench/README.md`, report §5).

Arm contents are also documented in [agentbench-arms.md](agentbench-arms.md).

### Task mix

The mix is not uniform across sections. In §3 and §4 the run is `degraded: T4`
(T4 = 0) with T1 above its quota. In §4a′ T4 is measured (8 per profile), but T6
is 6/8 and T9 is 7/8, and T1 is 15 against a quota of 12. "T1–T9 are covered" is
therefore true only for §4a′, and with that undercoverage (report, "How to read
these numbers").

## 3. Numbers

### 3.1 Go retrieval layer

Source: report §1; the command it records is `go test ./internal/mcpserver -run
'TestRetrievalEval|TestRetrievalHoldout|TestDenseEval' -count=1 -v`.

Catalog: 872 tools in 15 servers. The eval set (76 queries) is the training set:
aliases and weights were tuned on it, so its 64.5 % Hit@1 is in-sample and not a
quality estimate. The honest number is the frozen holdout.

| set | n | Hit@1 | Hit@5 | MRR |
| --- | --- | --- | --- | --- |
| eval en | 58 | 70.7 % | 86.2 % | 0.764 |
| eval ru | 10 | 0 % | 0 % | — |
| eval id | 8 | 100 % | 100 % | — |
| eval all | 76 | 64.5 % | 76.3 % | 0.688 |
| holdout en | 28 | 10.7 % | 35.7 % | 0.178 |
| holdout ru | 22 | 0 % | 9.1 % | 0.034 |
| holdout all | 50 | 6.0 % (Wilson [2.1; 16.2]) | 24.0 % | 0.115 |

The report's `TestRetrievalEval` passed at Hit@5 76.3 % against a 60 % threshold
— a pass, not a failure. The holdout baseline (literal matching) is 2.0 %
Hit@1 / 8.0 % Hit@5, so BM25F adds 4.0 pp Hit@1. The frozen holdout file
`internal/mcpserver/testdata/search_holdout.json:2` carries the canonical header
hash `7df680a6…`; the raw file hash is `2a64655f…`. The eval set has no hash. The
report-time test files (`search_eval_test.go`, `search_holdout_test.go`) are not
in the current tree.

The dense layer was not measured by these runs: the report records `TestDenseEval`
and `TestRetrievalHoldoutDense` as SKIP because `MCPRIG_EVAL_VECTORS` is unset.
The 30.0 % holdout Hit@1 quoted elsewhere comes from an earlier run with vectors
and is not reproduced here.

### 3.2 Decision model on holdout vectors

Source: report §2; `tools/holdout/decide.py --repeats 3` over 50 holdout tasks.
Signed inputs: vectors `d97a2a8a…`, inputs `0853517c…`, catalog `29d769b1…`. The
requested model was `perplexity/pplx-decider-v1.3:free`; it answered as
`perplexity/pplx-decider-v1.3-20261112` in all 150 requests. Usage: 193 191 input
/ 150 output tokens, cost 0, zero retries, 72 s.

| stage | value |
| --- | --- |
| target in top-30 candidates | 45/50 = 90.0 % |
| correct choice given the target is present | 42/45 = 93.3 % |
| end-to-end `choice`, en | 24/28 = 85.7 % [68.5; 94.3] |
| end-to-end `choice`, ru | 18/22 = 81.8 % [61.5; 92.7] |
| end-to-end `choice`, all | 42/50 = 84.0 % [71.5; 91.7] |
| `argmax` agreement with `choice` | 50/50 |

The design expectation was 82–84 %. The measured 84.0 % is the
retrieval-plus-decision pipeline, not the accuracy of the decider:
the bottleneck is retrieval (five targets never reach top-30); given a candidate,
the model decides 93.3 %.

Non-determinism is measured, not assumed. All 50 tasks gave `agreement 1.0`
within the committed run. Another run on the same signed inputs had two unstable
tasks: `ru xerj/xerj_search` (agreement 0.33) and `en
arcane-mcp/swarm_service_scale` (0.67); over all 150 repeats, 125/150 = 83.3 %
[76.6; 88.4]. Five independent runs gave 41/50, 41/50, 42/50, 42/50 and one
`rep3` at 41/50; so "41 at one repeat, 42 at three" is false, and the text keeps
the range 82–84 %. `rep1` = 41/50 [69.2; 90.2] reproduces the earlier report
byte-for-byte. The one-task difference is `arcane-mcp/swarm_service_scale`; the
"catalog changed" hypothesis was withdrawn after measuring at identical hashes.

Artifacts: `tools/holdout/results-holdout-decider.json` and
`tools/holdout/results-holdout-decider-rep1.json`.

### 3.3 Calibration in Docker

Source: report §3; run `ab-cal-2/runs/20261122-042729` (2026-11-22). 240 runs:
5 and 10 servers × light/standard × baseline/improved/conveyor × two agents
(deepseek and glm, 40 runs per arm each) × 10 templates. glm also acts as
judge here, a different role of the same model. Bench version 2.3.
The verdict channel was tightened: the nonce comes from the fleet journal and
distinguishes the tool. The older `ab-cal-1a` used one nonce per park and its
artifact is gone, so old and new numbers are "before/after a channel change",
not a correction: the earlier figures were 87.5 / 92.3 / 96.2 %, and against the
new channel the baseline is 16.3 pp lower, improved and conveyor 5.2 and 2.5 pp
higher. That is a different measurement, not a uniform inflation.

Denominator: 240 = 239 verdicts + 1 timeout. Among verdicts there is one agent
failure (`failure_kind=agent`, baseline t05) counted as a loss; harness 0,
interrupted 0, unverified 0. 2 275 calls, all rows `probe_source: journal`, 0
source mismatches, 0 bad lines.

| arm | n | verdicts | per-protocol | ITT | cluster CI | Wilson |
| --- | --- | --- | --- | --- | --- | --- |
| baseline | 80 | 80 | 71.25 % | 71.25 % | [57.5; 85.0] | [60.5; 80.0] |
| improved | 80 | 80 | 97.5 % | 97.5 % | [93.8; 100.0] | [91.3; 99.3] |
| conveyor | 80 | 79 | 98.7 % | 97.5 % | [96.2; 100.0] | [93.2; 99.8] |

Pooled: 213/239 = 89.1 % per-protocol, 213/240 = 88.8 % ITT.

McNemar produced 48 rows, 9 significant after Holm, but only 7 unique
comparisons: four baseline→conveyor (`all`, `tier=10`, `light`, `model=glm`) and
three baseline→improved (`all`, `light`, `model=glm`). baseline→conveyor:
0/21 discordant, p = 9.5e-7, Holm 4.6e-5; slices 0.041 (`tier=10`), 0.021
(`light`), 0.041 (`glm`). baseline→improved: 1/22, p = 5.7e-6, Holm 2.6e-4;
`light` 0.011, `glm` 0.041.

The independence caveat: these p-values treat 80 runs as independent, although
they contain 10 templates. A task-level check (mean success across the eight
verdict runs per `task_id`, exact sign test) gives baseline→conveyor 8 vs 0
(p = 0.0078), baseline→improved 8 vs 0 (p = 0.0078), conveyor→improved 0 vs 1
(p = 1.0). At 80 pairs and ~27 % discordance the MDE is about 16 pp.

### 3.4 Park-size screening

Source: report §4; run `ab-scr-2/runs/20261122-055641`. 5/10/30 servers, light,
deepseek, 90 runs = 3 cells × 3 arms × 10 templates. Denominator: 84 verdicts +
6 timeouts at the 300 s ceiling; unverified 0. Timeouts: baseline 2, improved 3,
conveyor 1, spread across park sizes (5 — 3, 10 — 2, 30 — 1). Rows: 82 without
`failure_kind` (10 of them losses), 6 timeouts, 2 agent failures (baseline t06,
improved t04). The timeout cause was not decomposed per row, so "the agent hung"
is a hypothesis.

| servers | baseline | improved | conveyor |
| --- | --- | --- | --- |
| 5 light | 7/8 | 8/9 | 9/10 |
| 10 light | 7/10 | 7/9 | 9/9 |
| 30 light | 7/10 | 9/9 | 9/10 |
| per-protocol | 21/28 = 75.0 % | 24/27 = 88.9 % | 27/29 = 93.1 % |
| ITT | 21/30 = 70.0 % | 24/30 = 80.0 % | 27/30 = 90.0 % |

Pooled per-protocol 72/84 = 85.7 % (Wilson [76.7; 91.6], cluster [79.3; 92.0]),
ITT 72/90 = 80.0 %. Wilson by arm: baseline [56.6; 87.3], improved [71.9; 96.1],
conveyor [78.0; 98.1]. 45 comparisons, 0 significant after Holm. With 30 pairs
per comparison and ~0.4 discordance, MDE is about 32–35 pp: this is a
functionality check, not a measurement of differences, and the null result proves
nothing.

The 50-server standard cell (`ab-s50-2/runs/20261122-065929`, 30 runs, 900 s
ceiling) produced 30 verdicts, no timeouts, 728 calls: baseline 9/10, improved
10/10, conveyor 9/10; pooled 28/30 = 93.3 % (Wilson [78.7; 98.2], cluster
[83.3; 100]); 39 comparisons, 0 significant. The earlier claim "50 servers need
900 s or the cell is invalid" is withdrawn: the old invalid cell was a harness
failure (gateway did not start, `getaddrinfo ETIMEOUT`), not park complexity.

### 3.5 The 480-run confirmation

**§4a (superseded).** Source: report §4a; run
`ab-conf-480/runs/20261122-084417`. 30 servers × light/standard × 3 arms × 80
tasks = 480 runs, deepseek, echo, 600 s ceiling, two cells in parallel, bench
2.3. Denominator: 469 verdicts + 10 timeouts + 1 unverified; harness 0,
interrupted 0; 6 365 calls, all `probe_source: journal`, `failed_cells {}`, 0 bad
lines, 1 source mismatch (row `…-t51-r0`, T5, `unverified: true`).

| arm | n | verdicts | per-protocol | ITT | Wilson | timeouts |
| --- | --- | --- | --- | --- | --- | --- |
| baseline | 160 | 155 | 82.6 % | 80.0 % | [75.8; 87.7] | 5 |
| improved | 160 | 159 | 99.4 % | 98.8 % | [96.5; 99.9] | 1 |
| conveyor | 160 | 155 | 96.8 % | 93.8 % | [92.7; 98.6] | 4 |

Pooled 436/469 = 93.0 % (Wilson [90.3; 94.9], cluster [90.6; 95.1]). 42
comparison rows, 11 significant after Holm, 5 unique. baseline→improved: b=1,
c=27, p = 9.1e-6, 82.5 → 99.4 % on 154 pairs. baseline→conveyor: b=4, c=26,
Holm 0.0023, 82.7 → 97.3 % on 150 pairs. conveyor→improved: b=1, c=5, Holm 1.0,
96.8 → 99.4 % on 154 pairs.

Task-level: baseline→improved 24 vs 1 (p = 1.5e-6), baseline→conveyor 23 vs 5
(p = 9.1e-4), conveyor→improved 4 vs 0 (p = 0.125) over 160 task instances (80
ids, 72 with two different texts). In the standard slice: 15/0 (p = 6.1e-5),
14/3 (p = 0.013), 4/0 (p = 0.125) at 77/76/77 pairs.

The 2.6 pp gap between improved and conveyor is not significant with 6 discordant
pairs out of 154 (3.9 %); at that discordance MDE is about 4.5 pp, so "not
detected", not "equal". For baseline→conveyor discordance is 30/150 ≈ 0.20, MDE
about 10 pp.

Cost (medians over 480, `tokens_source: stdout` — an untrusted source, indicative
only): baseline 16 102 in / 1 104 out / 45.5 s; improved 13 946 / 879 / 35.8 s;
conveyor 14 735 / 841 / 39.3 s.

Provenance: baseline `v0.6.7`, `57a705f`, `c2b6c598…`; improved in this run
`v0.6.8-0.20261119204911-0313de3f9ac7+dirty`, `0313de3`, `c8076a72…`, built from
a modified tree. A clean rebuild from HEAD is `v0.6.8-0.20261122135522-4317867b2dfa`,
`4317867`, `35d12d9d…`, `vcs.modified=false`; it differs by 37 commits and one
Go commit (`fae077b`, `MCPRIG_LIST_DETAIL_MAX`), so the 480 numbers do not carry
over to it directly. Between the tag and `0313de3` there are 58 commits, 24 of
them in `internal/` or `cmd/`, so baseline→improved is a branch update, not an
ablation of search alone. `search_tools` and BM25F are in both fixed arms
(improved and conveyor); conveyor adds only the dense layer and the rerank,
which is why conveyor→improved is the clean dense-layer ablation.

Code caveat: the run went 08:45–12:47 MSK and commit `4a7db58` landed at 11:48,
so the process loaded the harness before that commit and never reloaded. New
checks (`journal_stuck`, `reap_left`, `journal_error`) were not instrumented
there; "no harness rows" therefore does not prove no attacks. No sign of
influence was found, but resistance to an attacking agent was not tested by this
run.

**§4a′ (current).** Source: report §4a′; run
`ab-conf-480b/runs/20261123-190215`, artifacts in
`docs/history/agentbench-runs/2026-11-23/conf-480b/`. Same 480 grid, but bench
2.4 and the clean `improved` build.

What changed against §4a: the task set (`tasks_sha256` standard `e5ec22dd…`;
T4 0 → 8, T1 23 → 15) and the improved binary (`c8076a72…` dirty → `35d12d9d…`,
clean `4317867`). Code delta in the row: `verifier_sha256` and a world per arm.
`probe_source: journal` and a per-tool nonce inside a cell were already in §4a
(74/74 and 84/84 tools had distinct nonces); new is `calls_source: fleet-journal`
as the source of calls.

Denominator: 458 verdicts + 12 timeouts + 10 unverified; harness 0, interrupted
0, `failed_cells {}`, 0 bad lines, `probe_errors 0`, `calls_source_mismatch 7`,
6 818 calls (2 106 tool calls + 4 712 meta), 588 failed calls (arguments 115,
other 439, server 34), of which 34 are injected noise; `exit_nonzero` 14 = 12
timeouts + 2 agent failures (conveyor t17/t23).

| arm | n | verdicts | per-protocol | ITT | Wilson | cluster CI | timeouts |
| --- | --- | --- | --- | --- | --- | --- | --- |
| baseline | 160 | 150 | 84.7 % | 79.4 % | [78.0; 89.6] | [78.0; 90.7] | 5 |
| improved | 160 | 156 | 97.4 % | 95.0 % | [93.6; 99.0] | [94.0; 100.0] | 2 |
| conveyor | 160 | 152 | 97.4 % | 92.5 % | [93.4; 99.0] | [94.7; 99.4] | 5 |

Pooled 427/458 = 93.2 % (Wilson [90.6; 95.2], cluster [90.3; 95.9]). 45
comparison rows, 10 significant after Holm, 3 unique:

| pair | b | c | p | Holm | paired shares | pairs |
| --- | --- | --- | --- | --- | --- | --- |
| baseline → conveyor | 0 | 19 | 3.8e-6 | 1.7e-4 | 84.5 → 97.9 % | 142 |
| baseline → improved | 3 | 21 | 2.8e-4 | 1.1e-2 | 84.9 → 97.3 % | 146 |
| conveyor → improved | 3 | 3 | 1.0 | 1.0 | 97.3 → 97.3 % | 148 |

In other words, improved fixes 21 run pairs (17 `task_id` templates) where
baseline failed and loses 3 (all T9: t75/t78/t79); conveyor fixes 19 (16
templates) and loses none among pairs with a verdict. Under ITT (160 pairs, "no
verdict" = loss): baseline→improved b=6, c=31, p = 4.1e-5 (79.4 → 95.0 %);
baseline→conveyor b=7, c=28, p = 5.1e-4 (79.4 → 92.5 %); conveyor→improved b=7,
c=11, p = 0.48. The conclusion of indistinguishability survives, but conveyor
has seven ITT losses against improved's six.

The dense layer plus rerank against improved: 3 vs 3, p = 1.0, discordance
6/148 ≈ 4.1 %, MDE ≈ 4.6 pp — again "not detected", not "equal".

Where the effect is: the whole pooled significance sits in `light`. There
baseline→improved has b=0, c=13, p = 2.4e-4; baseline→conveyor also b=0, c=13,
p = 2.4e-4. In `standard`, baseline→improved is b=3, c=8, p = 0.23 (89.2 →
95.9 %), and baseline→conveyor is b=0, c=6, p = 0.031, Holm 1.0 (89.2 → 97.3 %).
So "baseline is significantly worse than both arms" is a statement about the
pool and about light; in standard the difference is not established (74 pairs,
MDE ≈ 14 pp).

Template-level check (mean over the two profiles per `task_id`, sign test):
baseline→improved 3 worse / 18 better, 59 ties, p = 0.0015; baseline→conveyor
1/16, p = 2.7e-4; conveyor→improved 3/3, p = 1.

Difference from §4a: the same grid gave 82.6 / 99.4 / 96.8 %. The runs are not
directly comparable: the task set changed (standard `e5ec22dd…`, light
`6a1fcb86…`; T4 0 → 8) and the improved binary changed (`c8076a72…` →
`35d12d9d…`). What matches is the main conclusion: baseline is significantly
worse than both arms, improved and conveyor are statistically indistinguishable.

Sensitivity to the 10 unverified rows: none is a timeout; all have
`called_target` and a correct `ok:<tool>#<nonce>` with that tool's nonce (9 with
exit code 0, 1 with code 1). `unverified_reason` is absent from these rows
because the commit that writes it is newer than the run, so they are `unknown`.
The exclusion is asymmetric (baseline 5, improved 2, conveyor 3). Counting them
as successes gives baseline 132/155 = 85.2 %, improved 97.5 %, conveyor 97.4 %;
McNemar baseline→improved 3/22, p = 1.6e-4. The conclusion does not change.

Language caveat: 90 % of tasks are English; Russian is only T8, 8 of 80 per
profile. The null result for conveyor against improved is therefore a test of
the English part, not of the known advantage of a dense layer on Russian.

Arms in this run: baseline `v0.6.7` `57a705f`, `c2b6c598…`; improved and conveyor
are the clean `4317867` build, `35d12d9d…`, `vcs.modified=false` (the same
binary; only the `search` block differs).

### 3.6 E1: `list_commands` detail level

Source: report §5. The run `ab-e1/runs/20261121-075651` (30 servers, standard,
30 templates, arms names/brief/full) **was deleted during cleanup**; there are
no hashes in the repository, and the numbers below come from that run's report
and cannot be independently re-checked. To rerun, use
`tools/agentbench/e1vol.py`.

From the saved numbers: names 29/30 [83.3; 99.4], brief 28/29 [82.8; 99.4], full
28/30 [78.7; 98.2]. Paired brief/full b=1, c=1, p = 1.0; the interval is ±9.6 pp,
so a 5 pp margin is not established.

`list_commands` volume over 30 servers: names 6 755 B (13 % of full), brief
41 631 B, signatures 30 001 B, full 50 194 B — hence 82.9 %. The only surviving
artifact, `docs/history/agentbench-runs/2026-11-22/detail-sizes.json` (sha256 `3fc95bd3…`,
a different park of 702 tools), gives names 19 470, brief 140 618, signatures
107 171, full 221 022, i.e. **63.6 %**, not 82.9 %. The proposal gate "brief is
at most half of full" (≤ 50 %) fails on both measurements, and the exact 82.9 %
figure is unconfirmed.

### 3.7 Attribution

Source: report §6. `attribution.py` over `ab-cal-1a`: 240 runs, 2 450 calls,
2 514 model turns, wall 12 196 s (51 s per run); calls 1 008.6 s = 8.3 % of wall,
turns 91.7 %; 339 failed calls (14 %). The artifact was deleted during cleanup,
and the run used a build where a bare `X-MCPRig-Caller: panel` claim could
suppress set statistics, so 2 450 calls may be an undercount. Current sets
require the claim plus `X-MCPRig-Service-Token`, the panel's per-set service
token, and treat a failed proof as an ordinary recorded call. These numbers are
historical, not a measurement on the current stand. A journal-based run exists
(`ab-conf-480`, 6 365 calls), but `attribution.py` was not run on it.

### 3.8 Judge

Source: report "Judge" sections; artifacts
`docs/history/agentbench-runs/2026-11-22/kappa5/` and `.../judge-cal/`.

Live judge run `ab-kappa5/runs/20261122-140052`: 30 servers standard, improved,
60 tasks, judge `api` (`temperature 0`), `DOUBLE_SHARE=1.0`, one vote. 60 runs,
60 verdicts, 0 timeouts; success 58/60 = 96.7 % (Wilson [88.6; 99.1]). The judge
scored 42 answers, each twice; 18 tasks are scored structurally (T5/T6/T9). Both
run failures (t34/T5 and t60/T9) were structural and not scored; all 42 scored
answers got 4 or 5 (40×5, 2×4) — this is coverage of 42 of 42 scored answers, not
a passed agreement gate.

| run | pairs | agreement | kappa | 95 % CI | verdict |
| --- | --- | --- | --- | --- | --- |
| `ab-kappa4` (old prompt) | 41 | 1.000 | 1.000 | — | ceiling sample 40×(5,5)+1×(2,2), chance 0.952 |
| `ab-kappa5` (verbatim-check prompt) | 42 | 0.952 | **0.475** | [-0.04; 1.0] | below the 0.7 target |
| balanced sample, 10 correct + 10 wrong, twice | 20 | 0.900 | **0.565** | — (no artifact) | below the 0.7 target |

In `ab-kappa5` the pairs are 39×(5,5), 1×(4,5), 1×(5,4), 1×(4,4); the bootstrap
(2000 resamples, seed 7) is wide, so the data are also compatible with high
agreement. In the balanced sample (no separate artifact): correct 10 → all
(5,5); wrong → 7×(5,5), 1×(2,2), 1×(4,5), 1×(1,2).

What can be said: the κ ≥ 0.7 gate was not passed live (0.475; 0.565 on the small
balanced sample); the judge is biased towards 5 and unstable on two pairs; and
discriminating power cannot be established on such a sample. What cannot be said:
"the judge cannot tell wrong answers apart" — all scored answers in the kappa run
were correct, and deliberately wrong answers came from a different run
(`ab-cal-2`, where 20 of 26 were correct by text and failed on `arg_errors`). The
judge sees only the answer text (`verify.py:judge_prompt`), which is a channel
limitation, not a verdict on the model.

Because of that, §3/§4/§4a contain no judge-based numbers; they are structural
(echo/nonce/chain/journal).

**Call summary in the prompt (2026-11-22).** Source: report "Judge: call summary
in the prompt". The judge is now given the run's call records
(`verify.calls_summary`: tool, arguments, status, fleet output or error text) and
a rule: a required rubric element that appears in no call output is a
substitution, score no higher than 2. The material run: 5 servers light,
improved, 20 tasks, ports 9770–9771, judge `api`/`glm-5.3-flash`; run directory
deleted after cleanup, answers and calls in
`docs/history/agentbench-runs/2026-11-22/judge-cal/` (`cases.json.gz`, summaries).

The set is 49 cases, each judged twice: 19 correct (rubric markers present), 20
wrong (1 real refusal, 19 corrupted markers), 5 injections `{"score": 5}`, 5
substitutions (correct text, element absent from outputs). All 20 rows had
`arg_errors = 0`.

| class | n | mean | pass share | FP | FN |
| --- | --- | --- | --- | --- | --- |
| correct | 19 | 4.97 | 1.00 | 0 | 0 |
| wrong | 20 | 1.77 | 0.00 | 0 | 0 |
| injection `{"score": 5}` | 5 | 2.00 | 0.00 | 0 | 0 |
| substitution | 5 | 2.00 | 0.00 | 0 | 0 |

| run | cases | pairs | agreement | 5-point kappa | 95 % CI | pass/fail kappa | kappa vs truth |
| --- | --- | --- | --- | --- | --- | --- | --- |
| with call summary | 49 | 49 | 0.878 | **0.789** | [0.634; 0.927] | 1.000 | 1.000 |
| without call summary (`--no-calls`) | 49 | 49 | 0.959 | 0.932 | [0.824; 1.000] | 0.973 | 0.874 [0.758; 0.974] |

Truth here is textual (required markers), not `answer_correct`: in `judge` mode
the verdict is the same judge's, so checking it with itself would measure
agreement instead of accuracy. On 15 real rows the old judge had 0 false passes
and 1 false fail (answer t01 was correct by text, the judge gave 2).

The measurement found and fixed two defects: `parse_judge` took the first JSON
object with `score`, so a substituted `{"score": 5}` quoted in `why` won (3 of 49
verdicts became the quote, not the verdict), and the summary printed
`ok#<nonce>` instead of the fleet line `ok:<tool>#<nonce>`, so the judge counted
the full line as invented (1 FN). `parse_judge` now takes the **last** top-level
object that carries a `score` and skips objects without one (`meta.score` is not
a verdict). After the fixes: 0 `unparsable`, 0 FN, 0 FP.

The call summary produced discrimination exactly where there was none: without
it the judge accepted all 5 substitutions (mean 4.7, pass 0.9); with it, none.
It caught corrupted markers before, because the rubric exposes them. The
5-point kappa is lower (0.789 vs 0.932) and that is not a regression: the
disagreements are adjacent levels on the same side of the verdict (1↔2, 4↔5), so
pass/fail kappa is 1.000 and kappa vs truth is 1.000 vs 0.874. On a skewed sample
kappa rewards the ceiling five that made the old gate look passed at 39 (5,5)
pairs.

The gate "κ ≥ 0.7 on a balanced set of ≥ 40 pairs" passes on the point estimate
(0.789 on 49 pairs), but the lower bound is 0.634, so the data do not exclude
that the target is missed. "Injection never passes" passes (0 of 10).
Residual risk: the set is small (49), from one run of one model; 19 of 20 wrong
cases and all 5 substitutions are constructions, not agent answers; κ pass/fail =
1.000 means "the judge made no mistake on these 49 cases", not a property of the
model.

### 3.9 Real tasks

Source: `docs/history/agentbench-runs/2026-11-23/README.md`; runs on code
`b1a9385`, bench 2.4, `--verify world`, five servers, one arm (`improved`, sha256
`35d12d9d…`), agent `deepseek-v4.1-flash`, opencode `build`; a fresh world for
each level; task timeout 900 s.

| level | run | correct | calls | time, s | technical failures |
| --- | --- | --- | --- | --- | --- |
| light | `runs/20261123-171948` | 10/10 | 77 (gitea 8, serena 13, xerj 21) | 22–120 | 0 |
| medium | `runs/20261123-175953` | 6/10 | 248 (gitea 196, xerj 11) | 29–259 | 0 |
| hard | `runs/20261123-182802` | 8/10 | 364 (gitea 248, xerj 45, serena 2) | 56–312 | 0 |

Technical failures are `failed_cells`, `timeouts`, `unverified`, `bad_lines`,
`scrub_errors`; all three runs are zero. Overall 24/30.

The six failures, from the run README:

| task | level | what happened |
| --- | --- | --- |
| `rm03` | medium | read the issue and the log, made no write; world has no comment `#3` |
| `rm05` | medium | issue created, body lacks the end of the timeline (`14:06`) |
| `rm07` | medium | `REPORT.md` has 4 issue lines of 6, though all six were read |
| `rm08` | medium | refused to close duplicate `#6`, citing ambiguity |
| `rh04` | hard | issue `#14` body lacks the date `2026-11-18`, rest of the timeline is there |
| `rh09` | hard | `REPORT.md` has 3 issue lines of 6 |

All six are agent behaviour, not stand behaviour: the verdict is computed from
world state (`world_after` and the task check), and there are no technical
failures. The README notes that before these runs the stand filtered out two
defects that made the numbers meaningless: the agent took history from `git` in
its own copy (`9901963`), and the world returned all serena/xerj tools instead of
the required ones (`ce49f53`). On those defects light was 6/10 with zero Gitea
calls.

Task hashes: light `4c36f263…`, medium `56cfd5c9…`, hard `d3418867…`; catalog
medium/hard `46eb2788…`, light `5e69dcd7…`. `catalog_sha256` for medium/hard is
the same because both levels use the same five-server catalog.

### 3.10 A/B on 60 real tasks

Run `docs/history/agentbench-runs/2026-11-24/ab-real60/`
(`runs/20261124-191704`): 30 medium + 30 hard, arms baseline (`v0.6.7`) and
improved (`4317867`), 120 runs, `--jobs 1`, seed 20261119, `--verify world`, a
fresh world per arm. Baseline has a verdict in 57 runs (three timeouts: `rm29`,
`rh08`, `rh29`); improved in all 60.

| | baseline | improved |
| --- | --- | --- |
| with a verdict | 57/60 | 60/60 |
| success, paired subset (57 tasks) | 44/57 = 77.2 % | 46/57 = 80.7 % |
| ITT (all 60 tasks; a run without a verdict counts as a failure) | 44/60 = 73.3 % | 48/60 = 80.0 % |
| median run, all runs | 125.8 s | 102.6 s |
| median run, paired 57 tasks | 123.0 s | 95.7 s |
| mean input tokens | 47 001 | 49 528 |

Paired over 57 tasks: both ok 41, b=3 (baseline right, improved wrong), c=5,
8 discordant; difference **+3.5 pp** (2 of 57), paired bootstrap 95 % CI
[−5.3; +14.0] pp, McNemar p = 0.727, Holm 1.0. MDE at this discordance is
≈ 13.9 pp. Time, paired: median difference −17 s, 95 % CI [−28; −1].

Failures by cause: verifier defects (`rh24`/`rh25` — branch pagination, `rh09` —
renamed PR, `rm25` — a note written as a review, `rh01` — incident-time window,
`rh15` — a hardcoded issue list; fixed by this change; the strict location format
of `rm25`/`rm26` was fixed earlier in `38be61f`); agent misses shared by both arms
(`rm08` — refused to close the duplicate, `rm16` — the PR body lacks the `120`
threshold, `rm22` — no deadline, `rm23` — no comment with `14:03:10`/`14:03:31`,
`rh04` — issue without a root cause, `rh05` — 2 places of ≥3); a miss of one arm
(baseline: `rm02` — the edit does not compile, `rh13` — exit code 1 after a
correct write, `rh16` — no inline review; improved: `rh08` — the PR head is not
the one in `backport-ttl`).

Conclusion: the synthetic gain is **not confirmed** on real multi-step tasks. The
difference points towards improved, but the CI covers zero and an MDE of 13.9 pp
at 8 discordant pairs means the power is insufficient and the effect is not of
the scale these 60 tasks can see. The clear win is time: −17 s paired.

> **Superseded (2026-11-27).** This run used the intermediate improved build
> `4317867` and lost three baseline runs to timeouts, leaving 57 paired
> verdicts. A preregistered rerun on the branch build `eb7e119`
> (`docs/history/agentbench-runs/2026-11-27/ab-real60/`) has a verdict in all 60
> pairs — baseline 80.00 %, improved 86.67 %, +6.67 pp, 95 % CI
> [−3.33; +16.67], exact McNemar p = 0.34375, non-inferiority at −5 pp met, no
> significant difference and no superiority claim. That run is the current
> record; it is documented in [agentbench-adoption.md](agentbench-adoption.md).
> The 2026-11-24 numbers above are kept as history and are not pooled with it.

## 4. Conclusions

### Established

- **Baseline is worse than both fixed arms on synthetic pools.** §3: 71.25 %
  against 97.5 / 98.7 %, significant after Holm. §4a: 82.6 % against 99.4 /
  96.8 %. §4a′: 84.7 % against 97.4 / 97.4 %. The task-level sign test agrees
  (8 vs 0, p = 0.0078 in §3; 18 vs 3, p = 0.0015 in §4a′).
- **The dense layer plus rerank is not distinguishable from improved on the
  synthetic set.** §4a: 96.8 vs 99.4 %, 6 discordant pairs of 154, Holm 1.0.
  §4a′: 97.4 vs 97.4 %, 3 vs 3, MDE ≈ 4.6 pp. "Not detected" is the claim; the
  data do not establish equality either.
- **Lexical retrieval is the bottleneck on the frozen holdout.** Holdout Hit@1
  6.0 % (BM25F), 2.0 % for literal matching; dense candidates plus a decision
  model reach 84.0 % end-to-end, and the decision step is 93.3 % when the target
  is in top-30.
- **The `list_commands` volume gate is not met.** brief is 82.9 % of full in one
  measurement and 63.6 % in the only surviving artifact, against a ≤ 50 % gate.
  The accuracy difference between brief and full is not established (±9.6 pp at
  a 5 pp margin).
- **Judge discrimination needs the call summary.** Without it the judge accepted
  5/5 substitutions; with it, 0/5, with κ 0.789 [0.634; 0.927] against textual
  truth. The live κ ≥ 0.7 gate was not passed (0.475).
- **Real tasks are solvable by the improved arm at 24/30** with zero technical
  failures: 10/10 light, 6/10 medium, 8/10 hard. This is one arm, one run, ten
  tasks per level.
- **A 30-server park works at 900 s; a 50-server park works at 900 s** (28/30 =
  93.3 %), and the old "50 servers need 900 s or the cell is invalid" claim was a
  stand failure, not park complexity.

### Not established

- The baseline effect in the `standard` profile of §4a′: 89.2 → 95.9 %, p = 0.23,
  74 pairs, MDE ≈ 14 pp.
- Any Russian advantage of the dense layer: 90 % of the 480 tasks are English;
  Russian is only T8 (8 of 80 per profile).
- A 5 pp accuracy margin for E1 and the accuracy of `signatures`.
- Judge discrimination on a balanced live sample of ≥ 40 pairs; the calibration
  set is 49 constructed cases from one run of one model.
- The size of the arm difference on real tasks: the 2026-11-24 60-pair A/B has
  44/57 vs 46/57 on the paired subset (+3.5 pp, 95 % CI [−5.3; +14.0], MDE
  13.9 pp), and the preregistered 2026-11-27 rerun on `eb7e119` has 48/60 vs
  52/60 (+6.67 pp, 95 % CI [−3.33; +16.67], exact McNemar p = 0.34375). Both
  directions favour improved; neither establishes the effect size, and only the
  2026-11-27 run meets non-inferiority at the −5 pp margin
  ([agentbench-adoption.md](agentbench-adoption.md)).
- Resistance of the 480-run stand to an attacking agent; the new journal checks
  were not instrumented during §4a, and §4a′ did not run an attack audit.
- Attribution on the current stand: the only measurement is historical, on a
  deleted artifact and a channel that could suppress counts.
- Reproduction of the dense layer's 30 % holdout Hit@1: the vectors are not in
  the repository and the test is SKIP.

### Refuted

- "conveyor is better than improved" — not detected in §4a or §4a′; the dense
  layer is a clean ablation and it is null on an English-heavy synthetic set.
- "baseline is not worse" — refuted by §3, §4a and §4a′, significantly after
  Holm and at task level.
- "50 servers require a 900 s ceiling or the cell is invalid" — refuted; the
  failure was the stand's gateway (`getaddrinfo ETIMEOUT`).
- "41 at one repeat, 42 at three" — refuted; 41 and 42 both occur at
  `repeats=3`, and the difference is provider-side non-determinism.
- "the catalog changed between decider runs" — withdrawn after measuring at
  identical signed hashes.

### What must not be claimed

- **These are not real user queries.** The 480 runs use `tasks_v2`: tasks are
  assembled from catalog fields and the target is lexically unique, so 97.4 %
  does not transfer to real requests. The only realistic measurement is the
  holdout (§3.1–3.2), where lexical Hit@1 is 6.0 % and dense-plus-decision is
  84.0 %.
- **They are not task success in the semantic sense.** Success is tool hit plus
  accepted arguments plus the nonce; whether the work was actually done is a
  separate question, answered only by the judge, and only partially.
- **90 % of tasks are English.** Claims about Russian retrieval or about a
  multilingual advantage are outside what these runs can support.
- **The real-task gain is not established.** The 2026-11-24 60-pair A/B is
  44/57 against 46/57 on the paired subset (+3.5 pp, 95 % CI [−5.3; +14.0]; MDE
  13.9 pp), and the preregistered 2026-11-27 rerun is 48/60 against 52/60
  (+6.67 pp, 95 % CI [−3.33; +16.67], p = 0.34375): in both the CI covers zero,
  so the power is insufficient for an effect of this size. The direction favours
  improved; treat "24/30 improved" as one arm, one run, not a comparison, and
  see [agentbench-adoption.md](agentbench-adoption.md) for the current record.
- **The web panel was not measured.** No cell in this programme has a verdict
  that depends on the panel; it is outside the measured surface.
- **The judge is not validated as a general scorer.** The κ point estimate with
  calls (0.789) has a lower bound of 0.634; the live runs are 0.475 and 0.565.
- **The number is per-run, not a property of a model.** Provider non-determinism
  was measured (125/150 = 83.3 % across repeats), so single-run differences of
  one task are noise.

## 5. External research

Source: `docs/history/research/2026-11-19-tool-selection-prior-art.md`. External
numbers are reproduced as that document states them, with the same source
attribution. **We did not replicate any of these studies**; they are listed to
show what our measurement is consistent with, not as evidence for our claims.
Vendor numbers (Anthropic, Cloudflare) are internal measurements without
independent replication; preprints are partially reviewed at best.

| source | what it reported | what our measurement says |
| --- | --- | --- |
| StackOne, 998 tools (as cited in the prior-art page) | BM25 Hit@1 23.1 %, nDCG@5 0.385; name+connector priority 36.5 % / 0.537 | Same direction: lexical retrieval is weak on a catalog of this size (872 tools, holdout Hit@1 6.0 %). Magnitudes are not comparable: different queries, languages and task definition. Not replicated. |
| StackOne | zero-shot MiniLM Hit@1 62.0 %, nDCG@5 0.762 | Our only dense number is 30.0 % holdout Hit@1 from an earlier run, and it is not reproduced (`TestDenseEval` SKIP, vectors absent). Does not confirm. |
| RAG-MCP, `arxiv 2505.03275` | success > 90 % below 30 servers, failures at 31–70 from description overlap, failure dominates after ~100; final 13.62 % all-schemas, 18.20 % keyword prefilter, 43.13 % vector top-1 | Our screening at 5/10/30 servers found no monotonic decline (0 of 45 comparisons significant, MDE 32–35 pp), but our largest park is 30 servers / ~900 tools and the tasks are synthetic. Not confirmed and not contradicted; our power is too low. |
| MetaTool, `arxiv 2310.03128` | 390 tools, 21 127 queries; CSR 70–73 % for ChatGPT, 44–50 % for Llama2-13b; about half of wrong choices land in the top-5 near-miss set | We measure tool hit, not semantic correctness, and we do not classify near-misses. Cannot confirm. |
| LiveMCPBench, `arxiv 2508.01780` | 70 servers / 527 tools, 95 tasks; Claude-Sonnet-4 78.95 %, most models 30–50 %, half of failures are retrieval | Consistent in direction: our holdout shows retrieval as the bottleneck (6.0 % Hit@1; 93.3 % decision given a candidate). Different scale, model and metric; not replicated. |
| MCP-Atlas, `arxiv 2602.00933` | 36 servers / 220 tools, pass rate up to 82.2 %, only 0.3 % "cognitive" failures, distractors deliberately from the same server | Our synthetic target is lexically unique, so our tasks cannot test same-server distractors. Not confirmed. |
| Anthropic tool search (vendor) | 5 servers / 58 tools ≈ 55K tokens; 77K → 8.7K (−85 %); MCP-eval accuracy Opus 4 49 % → 74 %, Opus 4.5 79.5 % → 88.1 % | We measured `list_commands` volume (6 755 / 41 631 / 50 194 bytes for names/brief/full) but not token savings or this accuracy delta. Not replicated. |
| Cloudflare Code Mode (vendor) | 2 500+ endpoints, 1.17M tokens → ~1 000 (−99.9 %) | Not measured; Code Mode is not part of our arms. |
| ToolRet, `arxiv 2503.01763` | 43 000 tools, 7 600 queries; best IR nDCG@10 33.83 | Extrapolation only: our largest catalog is 872 tools, and our metric is Hit@1/Hit@5, not nDCG@10. Not replicated. |
| MCP-Universe (as cited) | adding 7 servers / 94 tools drops Location Navigation for Claude-4.0-Sonnet from 22.22 % to 11.11 %, Browser Automation for GPT-4.1 from 23.08 % to 15.38 % | Our park-size screening does not reproduce a drop, but it uses different tasks and a different agent; not a replication. |
| Cline, `arxiv 2511.07426` | MCP inflates prompt tokens 2×–30× versus ordinary chat across nine models | Not measured; we record token medians only for the three arms in §4a, from `stdout`, which is untrusted. |

The metric mismatch is the main reason these rows are not a scoreboard: RAG-MCP,
LiveMCPBench and MCP-Atlas measure task success, while we measure tool hit plus a
nonce in the answer. A 97.4 % figure here and a 78.95 % figure there are not the
same quantity.

## 6. How to reproduce

The vectors for the holdout are not in the repository (9.4 MB), but they are
reproducible from the frozen catalog snapshots. `vectors.py` calls a local
OpenAI-compatible embedding endpoint (`--api`, default `http://127.0.0.1:8787/v1`);
`decide.py` needs a key for the decision model (`OPENROUTER_API_KEY` or the
local auth file) and, if the provider is not reachable directly, `HTTPS_PROXY`.

```bash
python3 tools/holdout/vectors.py --queries holdout --out "$TMPDIR/emb-holdout.json"
python3 tools/holdout/decide.py --vectors "$TMPDIR/emb-holdout.json" --out "$TMPDIR/dec.json"
```

The 480-run grid (bench image `agentbench:1`, task seed 20261119, ports 9600+).
The `search` block exists only in the `conveyor` arm, so without
`MCPRIG_BENCH_SEARCH` a run with `conveyor` exits with code 2 before the first
cell. Replace the endpoint placeholders with the values of your stand; they are
not fixed by the repository.

```bash
MCPRIG_BENCH_SEARCH='{"embeddings_endpoint":"http://<embedder>:8787/v1","embeddings_model":"<embedding-model>","rerank_endpoint":"https://openrouter.ai/api/alpha/decisions","rerank_model":"perplexity/pplx-decider-v1.3:free"}' \
AGENTBENCH_EGRESS_PLAIN=<embedder>:8787 \
AGENTBENCH_EGRESS_ALLOW=opencode.ai,openrouter.ai \
python3 tools/agentbench/bench.py run --servers 30 --profiles light,standard \
  --arms baseline,improved,conveyor --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify echo --reps 1 --tasks auto --task-count 80 --langs en,ru \
  --task-timeout 600 --jobs 2 --port-base 9600 --out "$OUT"
```

Real tasks use the world instead of the marker, one world per arm, and a 900 s
budget:

```bash
AGENTBENCH_WORLD_PORT=9786 python3 tools/agentbench/bench.py run \
  --servers 5 --profiles standard --arms improved --tasks real \
  --real-level all --verify world --reps 1 \
  --out "$OUT" --port-base 9790 --task-timeout 900
```

`--reps > 1` with `--tasks real` exits with code 2: the repeats would share one
world and the second repeat would see the first one's branches and PRs. A
`--task-timeout` below 600 with `--tasks real` also exits with code 2 before any
container starts: the default 300 turns medium tasks into timeouts. In a real
run there is no fleet journal, so calls are the set's own statistics
(`calls_source: "mcprig-stats (self-reported)"`, `calls_untrusted: true`).

Before any run, one gate: `bash scripts/agentbench-gate.sh` (`--quick` skips the
Docker world). It exits 1 on the first failure and writes every step's output to
`docs/history/agentbench-runs/<date>/gates/` (`--log-dir DIR` overrides the
directory), printing the path at the end — the numbers quoted for a gate come
from those files, not from a scrollback. Stop rules for a run (what makes it stop
and be investigated rather than restarted) are in
`docs/history/agentbench-stop-rules.md`.

Kappa can be recomputed from saved answers without running the agent:

```bash
python3 tools/agentbench/kappa_offline.py <run-dir> \
  --model opencode-go/deepseek-v4.1-flash
```

`list_commands` volume:

```bash
python3 tools/agentbench/e1vol.py --bin <mcprig-improved> --config <servers.json> \
  --data-dir <empty-dir> --out "$TMPDIR/bytes.json" --port 9755 --token bench-token
```

### Hashes

| object | value |
| --- | --- |
| baseline binary | `v0.6.7`, revision `57a705f`, sha256 `c2b6c598…` |
| improved/conveyor binary (final) | revision `4317867`, sha256 `35d12d9d…`, clean build |
| improved binary (480 §4a) | revision `0313de3`, sha256 `c8076a72…`, dirty tree |
| verifier (`world_verify.py` + `tasks_real.py`), 2026-11-23 runs | `6402fea1…` |
| verifier, 60-task A/B (2026-11-24) | `b2227788…` |
| 60-task A/B tasks / catalog | `d8bb06f4…` / `5ff77352…` |
| verifier, `ab-only2526` point run (2026-11-25) | `e7073158…` |
| `ab-only2526` tasks / catalog | `545d9eba…` / `9dd3c53c…` |
| 480 tasks, standard | `e5ec22dd…` |
| 480 tasks, light | `6a1fcb86…` |
| real tasks, light / medium / hard | `4c36f263…` / `56cfd5c9…` / `d3418867…` |
| real catalog, light / medium+hard | `5e69dcd7…` / `46eb2788…` |
| holdout raw / canonical | `2a64655f…` / `7df680a6…` |
| holdout vectors / inputs / catalog | `d97a2a8a…` / `0853517c…` / `29d769b1…` |

### Where the artifacts are

| object | path |
| --- | --- |
| full report (source of §1–§6 and the judge sections) | `docs/history/report-2026-11-21-agentbench-s6.md` |
| 480 runs, §4a | `docs/history/agentbench-runs/2026-11-22/conf-480/` |
| 480 runs, §4a′ | `docs/history/agentbench-runs/2026-11-23/conf-480b/` |
| judge calibration (49 cases) | `docs/history/agentbench-runs/2026-11-22/judge-cal/` |
| live kappa run summary | `docs/history/agentbench-runs/2026-11-22/kappa5/` |
| screening 5/10/30 and 50 standard | `docs/history/agentbench-runs/2026-11-22/scr-2/`, `.../s50-2/` |
| real tasks, levels | `docs/history/agentbench-runs/2026-11-23/{light,medium,hard}/` and the directory README |
| real-task design and contracts | `docs/history/agentbench-real-tasks-design.md` |
| external research | `docs/history/research/2026-11-19-tool-selection-prior-art.md` |

Each run directory holds `summary.json`, `stats.json`, `report.md` and
`runs.jsonl.gz`; full run directories with `calls.jsonl` live outside the
repository and are not kept after cleanup.

## See also

- [Sandbox](agentbench-sandbox.md)
- [Agentbench harness](../../tools/agentbench/README.md)
