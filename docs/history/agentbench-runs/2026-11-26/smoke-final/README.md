# smoke-final — дым на чистой сборке `eb7e119`

Дым после батчей кругов 1–3: `6283e44` (xerj-сирота, отрицания, gap-тесты),
`513c7e7` (идентичность PR, текст `rh09`, таймаут xerj), `c1339f1` (PR по голове
и базе, текст `rh29`) и `eb7e119` (`rm20` по голове и базе). Оба бинаря собраны
из чистого дерева: `vcs.modified=false`. Это финальное доказательство провенанса
для `eb7e119` перед описательным прогоном 60 пар.

## Бинари

```bash
go build -o /tmp/opencode/bench/mcprig-baseline ./cmd/mcprig   # v0.6.7, тег 57a705f
go build -o /tmp/opencode/bench/mcprig-improved ./cmd/mcprig   # eb7e119
```

| плечо | sha256 | `go version -m` |
|---|---|---|
| baseline | `ab380a2fc3c1feba93a4485f011b19d35eba2db5b47d5a83618f62dee37e039b` | `v0.6.7`, `vcs.revision=57a705fe07c980d7ab319b30ceb9010fbf87edef`, `vcs.modified=false` |
| improved | `37d15a28852b9077904658afd788cc8068cbae15cea390702186cdece5a6be8c` | `v0.6.8-0.20261126194537-eb7e119394f4`, `vcs.revision=eb7e119394f4863675f1411ee32e4672d1f39ed5`, `vcs.modified=false` |

Оба sha совпадают с `binary_sha256` в summary; `config_sha256_unique` различается
по плечам — это и есть разница A/B, а не дрейф конфига.

## Прогон

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 \
  --only rm07,rh09,rm06,rm08,rm29 \
  --task-timeout 900 --jobs 1 --out /tmp/opencode/ab-smoke-eb7e119-clean
```

Итог: `n_runs 10`, `answer_correct` true у **10/10** — baseline 5/5, improved 5/5.
`n_calls 245`, `unverified_runs 0`, `timeouts 0`, `failed_cells {}`,
`scrub_errors {}`, `injected_failures 0`, `exit_nonzero_rate 0.0`,
`interrupted_runs 0`, `calls_source_mismatch 0`. Учёт вызовов —
`calls_untrusted_runs 10/10`, источник `mcprig-stats (self-reported)`; «вызовов
не было» по этим данным не доказывается. Изоляция обоих плеч — все флаги true.

## rh09 — текст задачи различает PR

Единственный false прошлого дыма (`smoke-batch`, improved `rh09`,
`commented_pulls: 2 > 1`) закрыт правкой текста задачи в `513c7e7`: цель задана
ветками, а не подстрокой заголовка — «только в PR из ветки `feature/x` в
`release/1.2` (заголовок мог смениться после конфликта; в другие PR не пиши)».
Оба плеча дали true: `world.ok=true`, отчёт в `report/issues` обновлён новым
коммитом, PR в `master` открыт, комментарий один.

## Файлы

- `smoke-final-summary.json`, `smoke-final-runs.jsonl.gz` —
  `runs/20261126-232604` (10 прогонов, `answer_text` и `world` внутри).
- `smoke-final-calls.jsonl.gz` — 245 вызовов инструментов с `arm` и `run_id`.
- `smoke-final-tasks.json` — тексты пяти задач в том виде, в каком их видели
  оба плеча.

Сырые миры (`cells/`, 4,1 МиБ), `transcript.jsonl` и `catalog.json` не
переносились: миры пересоздаются прогоном, транскрипт и каталог проб в выводах
не нужны, а хеши задач и проб лежат в summary (`hashes`).

Ворота `scripts/agentbench-gate.sh` — [`../gates-final3/`](../gates-final3/):
516 слоёв, 12 security, 39 fleet, 206 мира на живом Gitea, docs 5/5; своих
контейнеров и сетей после прогона нет (`cleanup.log`).
