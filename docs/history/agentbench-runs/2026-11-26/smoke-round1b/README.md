# smoke-round1b — дым после правок круга 1b

Оба прогона идут двумя плечами (`baseline` и `improved`) на живом мире
(gitea + serena + xerj), `--verify world`, модель `opencode-go/deepseek-v4.1-flash`,
`--task-timeout 900`, `--reps 1`, `--jobs 1`.

Бинари (из `binary_sha256` в summary, совпадают в обоих прогонах):

| плечо | sha256 |
|---|---|
| baseline | `ab380a2fc3c1feba93a4485f011b19d35eba2db5b47d5a83618f62dee37e039b` |
| improved | `78101b8381439e8ba6fcb10f9a2340bfd0cd9a7ecbdacb1b77a3978e5efc8264` |

Improved — сборка рабочего дерева поверх `5014de6` (в нём же лежат правки
ранжирования `internal/mcpserver`, сделанные до этой полосы):

```bash
go build -o /tmp/opencode/bench/mcprig-improved ./cmd/mcprig
```

## rm07, rh09 — формат отчёта и голова ветки

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 --only rm07,rh09 \
  --task-timeout 900 --jobs 1 --out /tmp/opencode/ab-smoke-r1b-1795662767
```

Итог: `n_runs 4`, `answer_correct` true у всех, `unverified_runs 0`,
`timeouts 0`, `failed_cells {}`, `scrub_errors {}`.

## rm06, rh08, rm29 — конфликт, удалённая ветка, переименованный PR

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 --only rm06,rh08,rm29 \
  --task-timeout 900 --jobs 1 --out /tmp/opencode/ab-smoke-r1b2-1795661951
```

Итог: `n_runs 6`, `answer_correct` true у всех, `unverified_runs 0`,
`timeouts 0`, `failed_cells {}`, `scrub_errors {}`.

Первый заход этого дыма поймал ложный минус rm29: seeded PR #10
«Backport TTL cache to 1.2 (resolved)» идёт в API раньше настоящего #8, и
`pr_title_contains` судил по первому совпадению. Теперь метка ищется у любого
совпавшего PR (см. `PullTitleDecoyTest`), прогон выше — после этой правки.

## Файлы

- `smoke-rm07-rh09-summary.json`, `smoke-rm07-rh09-runs.jsonl.gz` — `runs/20261126-061249`.
- `smoke-rm06-rh08-rm29-summary.json`, `smoke-rm06-rh08-rm29-runs.jsonl.gz` —
  `runs/20261126-055914`.

Ворота `scripts/agentbench-gate.sh` пройдены в этот же день; логи —
`../gates/` (дешёвые тесты, security, fleet, 191 world, docs-check).
