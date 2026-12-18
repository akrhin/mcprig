# C11 — Фаза 7: стабилизация ворот и тестов (PR #115) и финальная синхронизация (PR #116)

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
> [C13](C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Этап:** фаза 7 — стабилизация ворот/тестов после мержа PR #113;
  финальная docs-синхронизация после PR #114/#115.
- **Ветка:** `openchamber/phase-7-stability` от `dev` влита PR
  [#115](https://github.com/akrhin/mcprig/pull/115) (`MERGED`
  2026-12-18T02:08:37Z: merge-коммит
  `089e9e8c641bdb0dfbbd1e06fd715c5af2ac315a`, head
  `a4365277fec2d89c81ecb977b2a502f9ec1f7918`). Финальная синхронизация
  влита PR [#116](https://github.com/akrhin/mcprig/pull/116) (`MERGED`
  2026-12-18T02:38:50Z: merge-коммит
  `90593a9a984b05a27e89519e33d36f033ad94659`, head
  `8884fa2b9cf863c5d59712b7c8624808d80d43da`). Предыдущие звенья:
  PR #113 merged `a9935f3` (код `5d0a482`, head `0a91117`), PR #114 merged
  `532319b` (docs-only, head `95bc22f`). Решение —
  [0011](../decisions/0011-phase-7-stability.md); предыдущие —
  [0009](../decisions/0009-phase-7-acceptance.md),
  [0010](../decisions/0010-phase-7-hermes-fixes.md); чекпоинты —
  [C9](C9-phase-7-acceptance.md), [C10](C10-phase-7-hermes-fixes.md).
- **Статус:** PR #115 и PR #116 влиты в `dev`; продуктовый код в них не
  менялся с `5d0a482` (изменения после него — тесты/скрипты/workflow/шаблоны/
  `AGENTS.md`/доки/CHANGELOG/codemap-доки). Затем PR #117 (`fba3f4c`, head
  `c97cf95`, base `90593a9`) влил находки Kimi: `internal/manager/{api,secrets,ui}.go`
  и `web/{app.js,app.css,win98.css}` плюс тесты/скрипты/доки/OpenSpec/CHANGELOG/
  codemap; CI PR #117 — 16/16 checks `pass`, push-прогон `50285418582`
  success, `make ci` на `fba3f4c` PASS (см.
  [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C12](C12-phase-7-kimi-fixes.md)). Установленный кандидат —
  `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  бэкапы `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` и
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`);
  повторная приёмка Kimi/Гермесом ожидается по обновлённому
  [промту](C9-hermes-acceptance-prompt.md); релиз/тег/публикация и `master`
  не трогались; CodeQL alert #173 остаётся open на `master@1c12531` до PR
  `dev` → `master`.
- **Провенанс:** стабилизация и docs-ниты — `agent-proposed`; факты — вывод
  команд и `fixed-by-test`; SEC-04 — `human-set` (2026-12-16, без изменений).

## Что исправлено

1. **`-timeout 20m` в воротах и релизе.** `scripts/gate.sh` (оба вызова
   `go test`: с покрытием и без) и `.github/workflows/release.yml` приведены
   к `ci.yml` — `go test ... -timeout 20m`.
2. **`scripts/tests/gate-timeout-test.sh`.** Регрессия сверяет `-timeout` в
   каждой строке `go test` трёх файлов (`ci.yml`, `gate.sh`, `release.yml`) и
   входит в `scripts/gate.sh`. В финальной синхронизации парсер исправлен:
   строки комментариев (`# run: go test`, `# && go test`, `| go test`)
   отбрасываются до поиска, а команда с комментарием в конце строки остаётся
   видимой; кейсы закреплены в самом тесте.
3. **E2e lifecycle.** `e2e/lifecycle_test.go`: явная проба
   `GET /api/sets/<id>/servers` вместо ожидания 30-секундного тикера здоровья,
   дедлайны циклов 15 с с per-request 5 с и диагностикой, ограничение
   `go build` 5 мин и HTTP-запросов контекстом, `close` с запасом сверх
   `DefaultShutdownBudget` и добиранием процесса, закрытие fd `panel.log`,
   строгие проверки сохранения вывода после stop и одной метки/строки после
   перезапуска.
4. **Документация и ниты.** `AGENTS.md`, `docs/en|ru/dev/development.md`,
   `docs/en|ru/dev/release.md` — `-timeout 20m` и `gate-timeout-test`;
   `.github/PULL_REQUEST_TEMPLATE.md`, `.gitea/PULL_REQUEST_TEMPLATE.md`,
   `docs/en|ru/install.md`, `docs/en|ru/versioning.md` — команда с
   `-timeout 20m`; `codemap.md` — `scripts/tests/gate-timeout-test.sh`;
   `CHANGELOG.md`/`CHANGELOG.ru.md` и HDAE обновлены под
   PR #113/#114/#115/#116; PR #116 (merge `90593a9`, head `8884fa2`)
   дополнительно синхронизировал HDAE и промт, `install.md`/`versioning.md`,
   шаблоны PR и codemap.

## Доказательства

### CI и ворота PR #115

| Проверка | rc/статус | Evidence |
|---|---|---|
| PR #115 checks | 16/16 `pass` | `gh pr checks 115`: Passed 16, Failed 0; head `a436527` |
| `ci.yml` PR #115 | success | run `50205439354`, head `a436527`, updated 02:04:57Z |
| CodeQL PR #115 | success | run `50205439378`, head `a436527`, updated 02:06:37Z |
| dependency-review PR #115 | success | run `50205439407`, head `a436527`, updated 01:57:57Z |
| push-dev `ci.yml` `089e9e8` | success | run `50206962051`, head `089e9e8`, 12/12 jobs, updated 2026-12-18T02:16:29Z |
| `make ci` на слитом `dev` `089e9e8` (lead) | exit 0 | 5:09–5:15; `golangci-lint` 0 issues; `gitleaks` 1032 commits no leaks; `go test -race -p 1` все пакеты ok; docs-check/version-pins/release-docs-check/release-digests/gate-timeout PASS; `GATE OK` / `CI LOCAL OK` |
| PR #116 checks | 16/16 `pass` | `gh pr checks 116`: 16 SUCCESS; head `8884fa2` |
| `ci.yml` PR #116 | success | run `50209703965`, head `8884fa2`, 12 jobs |
| CodeQL PR #116 | success | run `50209703922`, head `8884fa2` |
| dependency-review PR #116 | success | run `50209704012`, head `8884fa2` |
| push-dev `ci.yml` `90593a9` | success | run `50211028254`, head `90593a9`, 12/12 jobs |

### Регрессия и mutation evidence (финальная синхронизация)

| Команда/мутация | rc | Фрагмент |
|---|---|---|
| `bash -n scripts/tests/gate-timeout-test.sh` | 0 | синтаксис ok |
| `bash scripts/tests/gate-timeout-test.sh` | 0 | `gate-timeout test: PASS` |
| откат парсера к старому (`grep -E "$line_re"` без снятия комментариев), временная копия | 1 | `FAIL комментарий принят за go test: # run: go test ./... -race -count=1 -p 1 -timeout 20m ...` |
| удаление ` -timeout 20m` из `scripts/gate.sh`, временная копия | 1 | `FAIL scripts/gate.sh: go test без -timeout:   go test ./... -race -count=1 -p 1 -covermode=atomic ...` |

Временные копии для мутаций лежали во временном каталоге вне репозитория и
удалены; рабочие файлы восстановлены/не затронуты.

### Ревью

- **Arbiter:** APPROVE (PR #115).
- **Proctor:** SUFFICIENT (PR #115).
- **Validator:** PASS (PR #115).
- Ранее PR #113: arbiter PASS, paladin PASS (повторная проверка), proctor
  PASS, validator PASS, documenter-live PASS (первое ревью FAIL — история).

### Кандидат и установка

- Кандидат `0.9.6-pre.5d0a482`, sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`; собран из чистого `5d0a482`.
- На хосте: сервис active, `mcprig --version` = `0.9.6-pre.5d0a482`,
  `mcprig doctor` — `0 проблем`; бэкапы
  `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
  (промежуточный `3f43632`, sha256 `af9a87c9…d6dc`) и
  `20261218-001500-accept-0.9.6-pre.3f43632/` (0.9.6-pre.879e4e2, sha256
  `cd30b5da…cc049c`) сохранены.
- Продуктовый код `internal/`, `cmd/`, `web/` в PR #115/#116 не менялся с
  `5d0a482`; изменения после него — тесты, скрипты, workflow, шаблоны,
  `AGENTS.md`, документация, CHANGELOG и codemap-доки (`internal/manager/codemap.md`,
  `web/codemap.md`). В PR #117 добавлены разрешённые Kimi-правки
  `internal/manager/{api,secrets,ui}.go` и `web/{app.js,app.css,win98.css}`;
  история установки `0.9.6-pre.5d0a482` сохранена в [C12](C12-phase-7-kimi-fixes.md).

## Остаточное

- Повторная приёмка Kimi/Гермесом по
  [C9-hermes-acceptance-prompt.md](C9-hermes-acceptance-prompt.md) ещё не
  завершена; до вердикта PASS — стоп, релиз не выпускается.
- PR #117 (`fba3f4c`, head `c97cf95`) влит после PR #115/#116; CI PR #117 —
  16/16, push-прогон `50285418582` success (12/12 jobs), `make ci` на
  `fba3f4c` PASS; установлен `0.9.6-pre.fba3f4c` (см. [C12](C12-phase-7-kimi-fixes.md)).
- Внешние проверки (реальный OAuth/Keycloak, реальный release/тег/публикация,
  ручной GUI-обход, рыночный soak 60 с) не выполнялись.
- Полные `gate.sh --full` ×3 на PR #115 не перезапускались: CI PR #115
  зелёный (16/16), `make ci` на `089e9e8` PASS; `gate.sh --full` на
  `5d0a482` — PASS (C10). PR #116 (merge `90593a9`) не менял продуктовый
  код: CI PR #116 — 16/16, push-прогон `50211028254` — 12/12 jobs.
