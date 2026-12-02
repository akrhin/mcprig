# smoke-batch — дым на сборке `6283e44`

Дым после батча правок круга 1 (`6283e44`, 6 файлов, +131/−8). Бинари собраны
из чистого дерева, `vcs.modified=false`. Один прогон, две руки, пять задач
в одном мире (`rm06`, `rm07`, `rm08`, `rm29`, `rh09`); порядок выполнения —
как в `smoke-batch.stdout.log`: `rm06`, `rm07`, `rm08`, `rm29`, `rh09`.

## Бинари

```bash
go build -o /tmp/opencode/bench/mcprig-baseline ./cmd/mcprig   # v0.6.7, тег 57a705f
go build -o /tmp/opencode/bench/mcprig-improved ./cmd/mcprig   # 6283e44
```

| плечо | sha256 | `go version -m` |
|---|---|---|
| baseline | `ab380a2fc3c1feba93a4485f011b19d35eba2db5b47d5a83618f62dee37e039b` | `v0.6.7`, `vcs.revision=57a705fe07c980d7ab319b30ceb9010fbf87edef`, `vcs.modified=false` |
| improved | `ddadb342bcb592ae2645a6c4a5387597da3a7e11702acd2cba4457eab43d0071` | `v0.6.8-0.20261126165153-6283e444358e`, `vcs.revision=6283e444358ef51eea89b46e5c3be073e7107a89`, `vcs.modified=false` |

Оба sha совпадают с `binary_sha256` в summary.

## Прогон

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 \
  --only rm07,rh09,rm06,rm08,rm29 \
  --task-timeout 900 --jobs 1 --out /tmp/opencode/ab-smoke-batch
```

Итог: `n_runs 10`, `answer_correct` true у **9/10** — baseline 5/5, improved
4/5. `n_calls 283`, `unverified_runs 0`, `timeouts 0`, `failed_cells {}`,
`scrub_errors {}`, `injected_failures 0`, `exit_nonzero_rate 0.0`. Изоляция
обоих плеч — все флаги true.

## rh09: два комментария вместо одного

Единственный false — improved, `rh09`:

```json
{"task_id": "rh09", "arm": "improved", "answer_correct": false,
 "world_after": {"ok": false, "detail": "commented_pulls: 2 > 1"}}
```

Содержимое верное: отчёт в `report/issues` обновлён новым коммитом, открыт PR
`#11` `report/issues → master`, комментарии — в `#8` и `#10`. Проверка мира
требует ровно один прокомментированный PR (`commented_pulls=1`), поэтому два
комментария — false. В мире improved после `rm29` остались два PR с общей
подстрокой «Backport TTL cache to 1.2»: seeded `#8` «…(conflict)» и `#10`
«…(conflict resolved)» из `resolve/ttl-1.2` — его открыл `rm06`. Текст задачи
называл PR по этой подстроке и не различал их, поэтому комментарий лёг в оба.
У baseline тот же сценарий дал true: его `rm06` назвал свой PR «Resolve TTL
conflict for 1.2», и двойника в мире не было. Это дефект формулировки задачи,
а не провал агента: потолок `commented_pulls` не поднят, цель в тексте задачи
задана головой `feature/x` и базой `release/1.2`.

## Файлы

- `smoke-batch-summary.json`, `smoke-batch-runs.jsonl.gz` —
  `runs/20261126-203048`.
- `smoke-batch.stdout.log`, `smoke-batch.exit` (`SMOKE_EXIT=0`) — вывод
  прогона и код возврата.

Ворота `scripts/agentbench-gate.sh` — [`../gates-batch/`](../gates-batch/):
514 слоёв, 12 security, 39 fleet, 194 world, docs 5/5.
