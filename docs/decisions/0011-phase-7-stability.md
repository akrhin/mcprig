# 0011 — Фаза 7: стабилизация ворот и тестов под нагрузкой

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](0013-phase-7-kimi-fixes-2.md),
> [C13](../checkpoints/C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Статус:** влито в `dev` мержем PR
  [#115](https://github.com/akrhin/mcprig/pull/115)
  (`openchamber/phase-7-stability` → `dev`, **MERGED**
  2026-12-18T02:08:37Z: merge-коммит
  `089e9e8c641bdb0dfbbd1e06fd715c5af2ac315a` (`089e9e8`), head
  `a4365277fec2d89c81ecb977b2a502f9ec1f7918` (`a436527`,
  `fix(gates): стабилизировать таймауты и e2e lifecycle под нагрузкой`)).
  Финальная синхронизация влита PR
  [#116](https://github.com/akrhin/mcprig/pull/116)
  (`openchamber/phase-7-final-sync` → `dev`, **MERGED**
  2026-12-18T02:38:50Z: merge-коммит
  `90593a9a984b05a27e89519e33d36f033ad94659` (`90593a9`), head
  `8884fa2b9cf863c5d59712b7c8624808d80d43da` (`8884fa2`, «docs(phase-7):
  финальная синхронизация HDAE и ниты стабилизации»)); CI PR #116 — 16/16
  checks `pass` (`ci.yml` run `50209703965`, CodeQL `50209703922`,
  `dependency-review` `50209704012`), push-прогон `ci.yml` на `dev`
  `90593a9` — `50211028254` success, 12/12 jobs.
  Продуктовый код (`internal/`, `cmd/`, `web/` — кроме `codemap.md`) не
  менялся с `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` в PR #115/#116:
  изменения после него касаются тестов, скриптов, workflow, шаблонов,
  `AGENTS.md`, документации, CHANGELOG и codemap-доков. Затем PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge `fba3f4c`, head `c97cf95`, base `90593a9`)
  добавил исправления находок Kimi в `internal/manager/{api,secrets,ui}.go`
  и `web/{app.js,app.css,win98.css}` (остальное — тесты, скрипты, доки,
  OpenSpec, CHANGELOG, codemap, `ci.yml`); CI PR #117 — 16/16 checks `pass`,
  push-прогон `ci.yml` на `dev` `fba3f4c` — `50285418582` success (12/12
  jobs), `make ci` на `fba3f4c` — PASS; см.
  [0012](0012-phase-7-kimi-fixes.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md). Установленный кандидат —
  `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  revision `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, `vcs.modified=false`),
  сервис активен (`MainPID 1692095`, `/healthz` `{"sets":2,"status":"ok"}`),
  `mcprig doctor` — `0 проблем`; бэкап бинарника
  `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` (0.9.6-pre.5d0a482) и
  бэкап данных/юнита
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`
  созданы; прежние бэкапы сохранены.
- **Провенанс:** стабилизация ворот/тестов и финальная docs-синхронизация —
  `agent-proposed`; факты поведения и ворот — `fixed-by-test` / вывод команд;
  SEC-04 остаётся `human-set` (2026-12-16, код не менялся).
- **Ветка:** `openchamber/phase-7-stability` от `dev` влита PR #115; `dev`
  также содержит PR
  [#113](https://github.com/akrhin/mcprig/pull/113) (`a9935f3`, код
  `5d0a482`) и PR
  [#114](https://github.com/akrhin/mcprig/pull/114) (`532319b`, docs-only,
  head `95bc22f`). Финальная docs-синхронизация выполнена в ветке
  `openchamber/phase-7-final-sync` и влита PR #116 (`90593a9`, head
  `8884fa2`); актуальный HEAD `dev` проверяй через `git rev-parse HEAD` и
  `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
- **План:** убрать флейки ворот под нагрузкой без изменения продукта:
  согласовать `-timeout 20m` у `go test`, закрепить это регрессией, сделать
  e2e lifecycle устойчивым к занятости портов и медленному старту, обновить
  документацию; после мержа закрыть мелкие ниты (шаблоны PR, install/
  versioning, codemap, комментарии в gate-timeout-test) и зафиксировать HDAE.
- **Приёмка:** CI PR #115 — 16/16 checks `pass`; push-прогон `ci.yml` на
  `dev` `089e9e8` — run `50206962051`,
  `status=completed`, `conclusion=success`, 12/12 jobs; `make ci` на слитом
  `dev` `089e9e8` — PASS (exit 0, 5:09–5:15; `golangci-lint` 0 issues,
  `gitleaks` 1032 commits no leaks, `go test -race -p 1` все пакеты ok,
  docs-check/version-pins/release-docs-check/release-digests/gate-timeout
  PASS, `GATE OK` / `CI LOCAL OK`). Ревью PR #115: arbiter APPROVE, proctor
  SUFFICIENT, validator PASS. CI PR #116 — 16/16 checks `pass` (`ci.yml`
  run `50209703965`, CodeQL `50209703922`, `dependency-review`
  `50209704012`), push-прогон `ci.yml` на `dev` `90593a9` — `50211028254`,
  `conclusion=success`, 12/12 jobs. PR #117 (`fba3f4c`, head `c97cf95`)
  влит — CI PR #117 16/16 checks `pass`, push-прогон `50285418582` success,
  `make ci` на `fba3f4c` PASS; см. [0012](0012-phase-7-kimi-fixes.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md). Повторная приёмка
  Kimi/Гермесом ещё не получена — промт
  [C9-hermes-acceptance-prompt.md](../checkpoints/C9-hermes-acceptance-prompt.md)
  обновлён под факты PR #113–#117; до вердикта PASS — стоп,
  релиз/тег/публикация и `master` не трогаются; CodeQL alert #173 остаётся
  open на `master@1c12531` до PR `dev` → `master`.

## Контекст

После мержа PR #113 зелёные локальные ворота на `dev` стали флейкать под
нагрузкой: `scripts/gate.sh` и `.github/workflows/release.yml` вызывали
`go test` без `-timeout 20m` (в отличие от `ci.yml`), e2e lifecycle полагался
на 30-секундный тикер здоровья и не ограничивал HTTP/build/close, а
`scripts/tests/gate-timeout-test.sh` ещё не было. PR #115 закрепил
стабильные таймауты и lifecycle-харнесс; продуктовый код не менялся.

## Решение

1. **Таймауты `go test`.** `scripts/gate.sh` и
   `.github/workflows/release.yml` передают `-timeout 20m` во всех вызовах
   `go test`, как `ci.yml`; `scripts/tests/gate-timeout-test.sh` сверяет
   каждую строку `go test` в `ci.yml`, `gate.sh` и `release.yml` с эталоном
   `-timeout 20m` и входит в `scripts/gate.sh`.
2. **E2e lifecycle под нагрузкой.** `e2e/lifecycle_test.go`: явная проба
   `GET /api/sets/<id>/servers` вместо ожидания 30-секундного тикера, дедлайны
   циклов 15 с с per-request 5 с и диагностикой, ограничение сборки
   (`go build` 5 мин) и HTTP-запросов контекстом, `close` ждёт сверх
   `DefaultShutdownBudget` и добирает процесс, fd `panel.log` закрывается,
   усилены проверки логов после stop и при перезапуске.
3. **Регрессия и ниты.** `gate-timeout-test.sh` игнорирует строки
   комментариев (`# run: go test`, `# && go test` и т.п.) и проверяет, что
   команда с комментарием в конце по-прежнему видна; откат к старому парсеру
   даёт FAIL, удаление `-timeout 20m` из `gate.sh` даёт FAIL. Шаблоны PR
   (`.github/`, `.gitea/`), `docs/en|ru/install.md` и
   `docs/en|ru/versioning.md` показывают `-timeout 20m`; `codemap.md`
   перечисляет `scripts/tests/gate-timeout-test.sh`; `CHANGELOG.md`/
   `CHANGELOG.ru.md` и HDAE фиксируют PR #113/#114/#115/#116; финальная
   синхронизация влита PR #116 (`90593a9`, head `8884fa2`), без изменений
   продуктового кода.
4. **Документация и границы.** Продуктовый код `internal/`, `cmd/`, `web/`
   не менялся; после `5d0a482` изменены только тесты/скрипты/workflow/
   шаблоны/`AGENTS.md`/документация/CHANGELOG/codemap-доки (`internal/manager/
   codemap.md`, `web/codemap.md`). `master`, теги и релиз не затрагивались.

## Альтернативы и границы

- Не увеличивали общий таймаут пакетов вместо синхронизации `-timeout 20m`:
  явный предел даёт воспроизводимый FAIL вместо зависания job.
- Не меняли продуктовый код ради e2e: харнесс и документация достаточны;
  продуктовый код после PR #115/#116 менялся только разрешёнными
  исправлениями Kimi в PR #117 (`internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}`), кандидат — `0.9.6-pre.fba3f4c`.
- Полные внешние проверки (реальный OAuth/Keycloak, реальный релиз/публикация,
  60-секундный soak) не выполнялись — они вне этой задачи.

## Ворота и доказательства

Подробная таблица команд, rc и фрагментов — в
[C11](../checkpoints/C11-phase-7-stability.md).
