# AgentBench: бриф для новой сессии (2026-12-01)

## Что это

Продолжение AgentBench: 600 задач и 600 пар завершены. Нужно написать отчёт 600,
пройти @academic, собрать `release/0.7.0`; PR/CI — только по слову владельца.
Этот бриф — единственный вход новой сессии; историю не перечитывать.

## Где стоим

- **60 пар**: отчёт `docs/history/agentbench-runs/2026-11-27/ab-real60/report.md`,
  baseline 48/60 (80.00 %), improved 52/60 (86.67 %), **+6.67 п.п.**,
  ДИ [−3.33; +16.67], exact McNemar p = 0.34375 (b=3, c=7); NI −5 п.п.
  выполнена, superiority не заявляется. @academic — 17/20.
  **Этот выигрыш не подтверждён 600 парами.**
- **600 задач**: 200 light + 200 medium + 200 hard; merge `3803a40`;
  предрегистрация `c63d374`; 600 пар, 1200 прогонов.
- **600 результат**: 1198/1200 с вердиктом; baseline **489/599 = 81.64 %**,
  improved **483/599 = 80.63 %**, diff improved−baseline **−1.0 п.п.**;
  overall 972/1198 = 81.1 % (cluster CI 78.2–84.0); 2 таймаута;
  4 старых failed cells (не пары) исключены.
- **Вывод**: improved **не лучше**; 60-парный +6.67 — шум. 600 — основной
  результат, отчёт обязан это сказать прямо.
- **Провенанс 600**: `320026f`; baseline `898ca7275eee5507338e0f9e9b22daa938363dba1c2bad53b901e360df865c2d`,
  improved `fa45c891280caab0c7ce046d599328814709fb457fbb4ad787d46a55065117eb`;
  `vcs.modified=true` (untracked gate logs); `gates-audit4` 612/116/238/16/39/223,
  docs 5/5.
- **После 600**: `a47c1b6` (world control), `1a62af8` (serena retry),
  `c88f8eb` (agent failure = valid false), `70f9a68` (timeout exclusion).
- **Не сделано**: отчёт 600, @academic, `release/0.7.0`, PR/CI, уборка.

## Следующие шаги

1. **Отчёт 600** — `docs/history/agentbench-runs/2026-12-01/ab-real600/report.md`:
   первичный исход (paired difference, exact McNemar, cluster CI), страты
   light/medium/hard, 2 таймаута и 4 старых cells, провенанс `320026f`,
   сравнение с 60; вывод «improved не лучше; 60-парный выигрыш — шум».
2. **Артефакты**: `stats.json`, `runs.csv`, summary, tasks — в отчётный каталог;
   raw не коммитить. `bash scripts/docs-check.sh` → 5/5; коммит.
3. **@academic** по отчёту 600; замечания закрыть в отчёте.
4. **release/0.7.0** — отдельно: worktree `/tmp/opencode/release-0.7.0` от
   `v0.6.7`; только 32 product-коммита (`internal/`, `cmd/`, `web/`, `go.mod`);
   без eval-задач, `docs/history` и agentbench; eval-ветка остаётся.
5. **PR/CI** — только по слову владельца, после отчёта 600; PR от его лица,
   EN+RU, обе версии (baseline и improved).
6. **Уборка** — контейнеры/сети agentbench, `/tmp/opencode/ab-*`, старые логи;
   карточка доски — `done`.

## Ловушки

- Не считать 60-парный +6.67 подтверждением; **600 — основной**.
- `stats.py --dir /tmp/opencode/ab-real600` включает все attempts; 4 старых
  failed cells (fleet/timeout/interrupt/429) — не пары; 2 timeouts — исключённые
  пары; не смешивать с 600 и не называть «грязным прогоном».
- `stats.py` exit 2 из-за старых failed cells; отчёт объясняет это, а не
  перезапускает 600.
- 600 binary `vcs.modified=true`; release — из чистого коммита; отчёт фиксирует.
- Не перезапускать 600; не запускать PR/CI без слова; holdout только читать.

## Маршрут новой сессии

```bash
git status
python3 tools/agentbench/stats.py --dir /tmp/opencode/ab-real600 \
  --seed 20261119 --boot 10000
# отчёт → docs/history/agentbench-runs/2026-12-01/ab-real600/report.md
bash scripts/docs-check.sh
```

Дальше: коммит отчёта → @academic → release/0.7.0 → PR/CI по слову.
