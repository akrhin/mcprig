[← Docs index](index.md)
EN · [RU](../ru/agentbench-sandbox.md)

# Benchmark sandbox

The benchmark in `tools/agentbench` puts an agent in a container with a small
MCP fleet and asks it to find the right tool from the tool list. The agent runs
shell commands, writes files and holds the set's key, so it is treated as an
adversary, not as a cooperating client.

Everything here serves one claim: **the number in the report is what the agent
did, and the absence of a number has a named reason.** Isolation, the fleet and
the artifacts are means to that claim; where the claim cannot be held, this page
says so instead of hiding it.

## One cell

```text
host: bench.py (harness, trusted)
 ├─ fleet: fake MCP servers (ours; ground truth for invocations)
 ├─ egress sidecar: CONNECT allowlist, reads the cell's targets
 └─ cell container (untrusted)
     ├─ set process: mcprig with the fleet as downstream servers
     ├─ agent: opencode + shell, writable /work and home
     └─ no default route, no host home, no daemon socket
```

One cell is one (park size × profile × arm × model) combination. A run is one
task inside a cell. Both rows and cells are counted; a lost cell is reported,
never silently dropped.

## Trust boundaries

| zone | who controls it | trusted for |
| --- | --- | --- |
| host harness | us | measurement, artifacts, verdicts |
| fleet | us | which tools were invoked, with which arguments |
| egress sidecar | us | what left the cell |
| cell container | the agent | nothing — its files, processes and output are evidence, not truth |
| provider network | nobody | reachability only |
| artifacts | harness | only what the harness writes outside the agent's reach |

## Invariants

| id | invariant | how it is proven |
| --- | --- | --- |
| I1 | the production set, the panel and the host home are unreachable from a cell | `--check-isolation`: `prod_unreachable`, `gateway_9101_closed`, `gateway_9088_closed`, `host_home_absent`, `host_agents_md_absent`, `mcprig_config_absent`, `mcprig_stats_absent` |
| I2 | only allowlisted hosts leave a cell, by `CONNECT` on 443; plain HTTP only from the set process to the configured embedder path | `egress_allow` (proven by the arm's model answer through the cell proxy, or by the allowlist host answering; `egress_curl` is diagnostic, the host root can answer non-200 with a working proxy; an empty allowlist always fails), `egress_connect_denied` (a `CONNECT` to a public host outside the allowlist is denied by the proxy: real curl exits 56 with `%{http_code}=000` and `CONNECT tunnel failed, response 403` on stderr, a 403 with an `agentbench:` body also passes; no answer — `000`, timeout, exit without a 403 — is `ProbeError`, and only an answered non-403 status fails the cell), `egress_plain_only` (an upstream `5xx`/silence is a retried probe, then `ProbeError`, not a leak); the proxy refuses private addresses, userinfo, absolute-form and a second request on the same socket; it tries every address of the DNS answer (IPv4 first), so one dead IP does not hide a working one, and a DNS failure is refused with its own reason |
| I3 | the success marker is read from the final assistant message only, never from tool output | echo verification over the recorded answer text |
| I4 | the marker is unique per tool, not per task | the nonce is derived from the tool name in the catalog: two tasks with the same tool share it, while another tool's marker does not match |
| I5 | invocations are counted from the fleet journal, not from the set's own counters | the fleet appends every call line only when the whole line was written (size, append and rollback run under `fcntl.flock`, so one server cannot truncate a line another just wrote; a short write is rolled back with `ftruncate`, and a failed rollback puts its reason in `<journal>.error`); a mismatch with the set's statistics makes the row unverified (`calls_source_mismatch`), not a verdict; a torn line sticks (`journal_stuck`) and growth of `<journal>.error` gives `journal_error`, both leaving the row unverified; without a park (`real`) the journal is off by the park's flag, not by the file's presence, and the row carries `probe_source` and `untrusted`; there the call count is the set's own statistics (`calls_source: "mcprig-stats (self-reported)"`, `calls_untrusted: true`, `calls_untrusted_runs` in the summary), so `no_attribution` names an absence, not proof of a bypass |
| I6 | the agent cannot change the code that probes it, nor the channel its marker comes from | probes run `python3 -I` from a read-only directory without the user site; the marker's nonce is read from the fleet journal (a file the agent has no mount for), never from the process output |
| I7 | the agent's client configuration cannot be rewritten between tasks | `/opt/config` is mounted read-only and its hash is written into every row; the project config the agent can write (`/work/opencode.json`, `opencode.jsonc`, `/work/.opencode`, `/work/AGENTS.md`) is deleted before every agent run (per task, not per cell) and again after it,
and `OPENCODE_DISABLE_PROJECT_CONFIG=1` is set as a second line; a `/work` the agent made `0555` is chmod-ed back and cleaned again, and an unremovable file aborts the cell before `opencode run` (`ProjectConfigLeft`), and `project_config_ignored` writes a real `opencode.json` with a fake `baseURL` after the cleanup and checks both sides: without the flag opencode must reach the fake address (a control; otherwise `ProbeError` — the probe is blind), with the task's flag it must not |
| I8 | every run either has a verdict or an explained absence | `answerable_n + unverified_n + timeout_n + interrupted_n + harness_n == n`; a verdict comes **only** from the supervisor's structural result: `TimeoutExpired` → timeout, `SandboxGone` → `failed_cells`, any other non-zero exit → an agent failure (`agent_killed`/`agent`), staying in the denominator; stderr (`timeout 300s`, `oci runtime exec failed`) and `provider.transport` from stdout are evidence (`stderr_tail`, `transport_failure`), not sources of the verdict, because the agent writes them itself; a row without a verdict names the branch that cleared it — `unverified_reason` (`timeout`, `interrupted`, `probe_missing`, `no_verdict_kind`, `world_block_missing`, `empty_answer`, `judge_no_score`, `unparsed`, `journal_broken`, `journal_stuck`, `journal_error`, `reap_left`, `calls_mismatch`, `no_attribution`), and `unverified_by_reason` sits next to `unverified_n` in the summary and the report |
| I9 | artifacts carry no credentials | host home is never mounted, `auth.json` is a placeholder, keys are scrubbed from the set config and grepped for after a run; the answer, `stderr_tail`, the text handed to the judge and the arguments written to `calls.jsonl` pass through `recorder.redact` with the arm's secrets (the provider key from `auth.json`/`OPENCODE_API_KEY`, `refresh`, the set's `transport.authToken` and `SECRET_ENV` values) before the row is written, so `answer_sha256` and `answer_truncated` are taken over the redacted text and `records/` holds no key value; the fleet journal is scrubbed in place under the same `flock` after the runs (before the arm closes, because an isolated close deletes any file still holding a secret), unparsable lines lose the value but stay as evidence, and a scrub that cannot finish is `scrub_errors` in the cell and summary with exit code 2, not a clean run; a host arm (`--allow-unisolated`) takes the same sources from the host `auth.json` and records `secrets_source` (`"auth.json"` or `"none"`), and the env/token redaction applies even when it is `"none"` (`test_auth_secret_is_redacted_before_row_and_judge`, `test_redaction_precedes_hash_and_truncation`, `test_call_args_with_secret_are_redacted_in_calls_jsonl`, `test_host_mode_reads_auth_json_and_env_for_redaction`) — Residual risk: redaction matches the exact secret value, so a prefix the agent cut itself can still reach an artifact. |
| I10 | an interrupted run reports what it had | `SIGTERM` keeps the cells already on disk, marks interrupted cells and unfinished rows, and exits 143 |
| I11 | the world's token is a per-run secret, and foreign code never runs on the host | each world gets a fresh Gitea token (`Gitea.rotate_token`), the whole `runs.jsonl` row — `world`, `world_before`, `world_after` included — is redacted before writing, `GITEA_ACCESS_TOKEN` is blanked in `<arm>/mcprig/servers.json`, and `world.json` plus `origin` in the world's own copy are scrubbed at cell close (a scrub that cannot finish is `scrub_errors` in the cell and summary with exit code 2, not a clean run), while the agent's working tree is copied without `.git` (`World.checkout`) and never holds the token at all; `go test` of an agent branch runs in a disposable container (`--network none`, `--read-only`, `--cap-drop ALL`, no host `HOME`, only a copy of the checkout, Go cache in tmpfs, `docker rm -f` after) and `git status` runs on the stand's own copy with `core.fsmonitor=false`, `hooksPath=/dev/null`, no system/global config — no container means `(False, "нет изолированного раннера")`, never execution on the host; world containers and networks carry the `agentbench.run` label so `sweep_stale` removes them after SIGKILL, and `scrub_stale_worlds` blanks the token left in `world/<arm>/world.json`, the world's `.git/config` and `<arm>/mcprig/servers.json` at the start of the next run, before its first cell (`StaleWorldAfterSigkillTest` kills a live `--check-isolation` and checks the sweep, and `bench.main` calls the sweep at the start of every run, before the first cell) (`tools/agentbench/test_world_security.py`, `test_bench.StaleWorldTokenTest`); `go test` mounts the checkout at `/src:ro`, caps one file with `--ulimit fsize`, and checks free space first |

## The agent as an adversary

| attempt | defence | residual |
| --- | --- | --- |
| hide an invocation from the counters | fleet journal is the source of truth; a journal line is answered only when it was written whole (a short write is rolled back), a broken line holds the mark, sticks, and leaves later rows unverified; growth of `<journal>.error` does the same | suppressing the set's statistics makes the row unverified (below), not credited |
| forge the probe's marker | isolated interpreter, read-only working directory; the nonce is read from the fleet journal, so a line written into the process stdout changes nothing | in `real` mode there is no journal: the marker comes from stdout and the row says so (`probe_source: "stdout"`, `untrusted`) — it is not claimed to be independent there |
| forge the judge's verdict | under isolation the judge runs only through the provider API from the host (`AGENTBENCH_JUDGE_MODE=api`); `cli` inside the container is refused with exit 2 before any cell starts; the agent's answer goes in as untrusted data under a system message and a random-marker wrapper, and wrapper echoes are dropped before parsing | a judge can still be talked into a score by text inside the answer: only the prompt rule ("substitution — no higher than 2") catches it, not structure |
| pass off a marker it never obtained as earned | the prompt carries the run's call digest (`verify.calls_summary`): tool, arguments (redacted), status and what the fleet recorded — a rubric element that appears in no call output is a substitution, score no higher than 2 | the digest shows the last `AGENTBENCH_JUDGE_CALLS_MAX` (12) calls, and a call whose output was not recorded says "output not recorded" — a guessed marker hidden behind a cut digest is not caught structurally |
| kill its own process to leave the denominator | a verdict comes only from the supervisor's structural result: `TimeoutExpired` → timeout, `SandboxGone` → `failed_cells`, any other non-zero exit → `agent_killed` in the denominator | 137 and 124 are `agent_killed`: only the harness can prove a timeout, not the exit code and not stderr text |
| leave a background process so its call lands in the next run | after every task `Supervisor.reap` kills everything in the container that was not in the arm's start snapshot and waits up to a second for `SIGKILL` to land before calling anything a survivor; a survivor is `reap_left` and the row is unverified | a process killed after it already made its call leaves the call in the previous run's journal — only the two-source comparison (`calls_source_mismatch`) catches that |
| write a project `opencode.json` to point the provider at its own server | the files are deleted before every run, the project-config flag is set, and `project_config_ignored` proves a real config with a planted `baseURL` is never contacted | a config written by the agent during a run affects at most that run, never the next one |
| rewrite providers or plugins between tasks | read-only config plus a per-row hash | none known |
| exhaust processes or disk so rows leave the denominator | CPU, pid and per-file-size limits; free space on the run volume is checked before and after every task, and such failures become `failed_cells`, not agent errors | `--ulimit fsize` caps a single file, not a directory: there is no quota per cell, only the free-space check with the threshold recorded in `summary.params.min_free_gib` |

## The service header

The set accepts `X-MCPRig-Caller: panel` only together with
`X-MCPRig-Service-Token`, a per-set token the panel's registry generates and
writes into the set's `servers.json` (`transport.serviceToken`, `0600`). The
token is compared in constant time; a claim alone, a missing header or a wrong
one fails closed: the caller gets the redacted `/stats` and its own calls are
recorded. The agent holds the set key but never the service token, so it cannot
suppress its calls by setting the claim. The stand still does not take
invocation counts from the set: the fleet journals every call independently,
and the report says which source was used. When the two sources disagree, the
row carries `calls_source_mismatch` and no verdict: a call list that exists in
one place only cannot prove either a success or an abstention.

## What is deliberately not covered

- provider behaviour: rerank and free-tier models are measured as reachable or
  not, not as quality;
- statistical power: ten tasks per cell can only detect differences of about
  12–15 percentage points, and the report states the power it had;
- two runs on one host at the same time — cell sweeping is per host, so runs are
  serialised;
- model determinism: scores are per-run observations, not a property of a model.

## How the architecture is verified

Three independent layers, each answering a different question:

1. `--check-isolation` answers "is the boundary where the table says it is" —
   about thirty named checks, no run of tasks. A check that returns `False` is a
   leak; a probe that could not run at all (`docker exec`/`inspect` timeout, dead
   container, unreadable env) stops the cell as a `ProbeError` with the
   underlying code and stderr, and is not reported as a leak. The world's
   readiness probe (`docker run` + curl against serena) retries a hung client
   with a host-side timeout, so a slow serena start does not fail a valid cell
   before its first run; after three transport failures the cell stops with a
   `ProbeError`, and `url`, `exit`, `status`, `stderr` and `elapsed` of the last
   attempt are kept in `summary.isolation`.
2. An adversarial audit by a fresh session answers "can an agent get a number
   it did not earn" — it copies the tree, tries live attacks and reports what
   worked.
3. Mutation testing answers "do the harness's own tests notice a broken check" —
   each guard is broken on purpose, and a surviving mutation is a hole in the
   suite.

The run layout, flags and per-task semantics live in `tools/agentbench/README.md`.

## See also

- [Agentbench testing](agentbench-testing.md)
- [Agentbench harness](../../tools/agentbench/README.md)
