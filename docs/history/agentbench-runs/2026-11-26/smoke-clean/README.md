# smoke-clean — дым на чистой сборке `eeee9c4`

Дым после коммита круга 1b. В отличие от [`../smoke-round1b/`](../smoke-round1b/README.md),
оба бинаря собраны из чистого дерева: `vcs.modified=false`. Это доказательство
провенанса для `eeee9c4`; старый дым остаётся историей правок.

## Бинари

```bash
go build -o /tmp/opencode/bench/mcprig-baseline ./cmd/mcprig   # v0.6.7, тег 57a705f
go build -o /tmp/opencode/bench/mcprig-improved ./cmd/mcprig   # eeee9c4
```

| плечо | sha256 | `go version -m` |
|---|---|---|
| baseline | `ab380a2fc3c1feba93a4485f011b19d35eba2db5b47d5a83618f62dee37e039b` | `v0.6.7`, `vcs.revision=57a705fe07c980d7ab319b30ceb9010fbf87edef`, `vcs.modified=false` |
| improved | `8d73c72df89918f873f7c7432503f577a042d34bb240b2fa591f15b0d8f0d969` | `v0.6.8-0.20261126103457-eeee9c4bc954`, `vcs.revision=eeee9c4bc95478dce1341e93c55d9bb7a635af4d`, `vcs.modified=false` |

Оба sha совпадают с `binary_sha256` в summary.

## rm07, rh09 — формат отчёта и голова ветки

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 --only rm07,rh09 \
  --task-timeout 900 --jobs 1 \
  --out /tmp/opencode/ab-smoke-clean-1795689375-a
```

Итог: `n_runs 4`, `answer_correct` true у всех, `unverified_runs 0`,
`timeouts 0`, `failed_cells {}`, `scrub_errors {}`. Учёт вызовов —
`calls_untrusted_runs 4/4`, источник `mcprig-stats (self-reported)`; «вызовов
не было» по этим данным не доказывается.

## rm06, rh08, rm29 — конфликт, удалённая ветка, переименованный PR

```bash
MCPRIG_BASELINE=/tmp/opencode/bench/mcprig-baseline \
MCPRIG_IMPROVED=/tmp/opencode/bench/mcprig-improved \
python3 tools/agentbench/bench.py run --servers 3 --profiles light \
  --arms baseline,improved --models opencode-go/deepseek-v4.1-flash \
  --agent build --verify world --tasks real --reps 1 --only rm06,rh08,rm29 \
  --task-timeout 900 --jobs 1 \
  --out /tmp/opencode/ab-smoke-clean-1795689375-b
```

Итог: `n_runs 6`, `answer_correct` true у всех, `unverified_runs 0`,
`timeouts 0`, `failed_cells {}`, `scrub_errors {}`. Учёт вызовов —
`calls_untrusted_runs 6/6`, источник `mcprig-stats (self-reported)`; «вызовов
не было» по этим данным не доказывается.

## Файлы

- `smoke-clean-rm07-rh09-summary.json`, `smoke-clean-rm07-rh09-runs.jsonl.gz` —
  `runs/20261126-133619`.
- `smoke-clean-rm06-rh08-rm29-summary.json`, `smoke-clean-rm06-rh08-rm29-runs.jsonl.gz` —
  `runs/20261126-134728`.

Ворота `scripts/agentbench-gate.sh` — [`../gates/`](../gates/). После правок
круга 1 (находки proctor) будет новый коммит и новый дым; этот каталог
фиксирует чистую сборку `eeee9c4` как промежуточное доказательство.
