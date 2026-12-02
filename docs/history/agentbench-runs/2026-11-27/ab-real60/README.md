# ab-real60 — описательный прогон 60 пар (2026-11-27)

Парный A/B по предрегистрации
[agentbench-60pair-prereg-2026-11-26.md](../../../agentbench-60pair-prereg-2026-11-26.md)
(коммит `a0c1539`): baseline `v0.6.7` против improved `eb7e119`
(`feat/agent-adoption`), 60 замороженных реальных задач (30 hard + 30 medium),
3 сервера / light / `opencode-go/deepseek-v4.1-flash` / `--verify world` /
reps = 1, обе сборки чистые (`vcs.modified=false`).

Отчёт: [report.md](report.md). Коротко: baseline 48/60 (80.00 %), improved
52/60 (86.67 %), разница improved − baseline +6.67 п.п., 95 % ДИ
[−3.33; +16.67] п.п., exact McNemar p = 0.34375 (b = 3, c = 7);
non-inferiority с маржой −5 п.п. выполнена; итог описательный, superiority не
заявляется.

## Файлы

| файл | содержимое |
|---|---|
| [report.md](report.md) | отчёт: первичный и вторичные исходы, знак разницы, целостность, мощность, провенанс, позиционирование |
| [summary.json](summary.json) | условия прогона, изоляция плеч, все sha256 (задачи, каталог, бинари, конфиг, верификатор), счётчики целостности |
| [stats.json](stats.json) | агрегаты: доли с ДИ (Уилсон, кластерный бутстрап), McNemar по срезам, время, ICC, ошибки вызовов, токены |
| [runs.csv](runs.csv) | 120 строк по прогонам: вердикт, время, шаги, вызовы, токены, текст ответа, хеши |
| [tasks.json](tasks.json) | 60 задач в том виде, в каком их видели оба плеча |

## Провенанс

- Каталог прогона: `/tmp/opencode/ab-real60-new/runs/20261127-003827`
  (полностью: `runs.jsonl`, `calls.jsonl`, `transcript.jsonl`, `catalog.json`,
  сырые миры `cells/` — в репозиторий не переносились). Журнал:
  `/tmp/opencode/ab-real60-new.log`.
- Бинари и `vcs.revision`/`vcs.modified` обоих плеч:
  [smoke-final](../../2026-11-26/smoke-final/README.md) — sha256 бинарей этого
  прогона совпадают с ним.
- Предыдущий 60-парный прогон (другая ячейка, 5 / standard):
  [2026-11-24/ab-real60](../../2026-11-24/ab-real60/report.md).
- Внешний контекст и границы сопоставимости:
  [research/2026-11-19-tool-selection-prior-art.md](../../../research/2026-11-19-tool-selection-prior-art.md).
