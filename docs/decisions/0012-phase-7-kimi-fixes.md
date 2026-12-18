# 0012 — Фаза 7: исправление находок приёмки Kimi

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) закрыл находки повторной приёмки Kimi этапа 1 и влит в `dev`;
> кандидат на хосте — `0.9.6-pre.7633118`; финальные не-Kimi ревью PASS,
> повторная приёмка Kimi этап 2 не проводилась по решению владельца; релиз
> 0.9.6 готовится, тег/публикация не выполнялись. См.
> [0013](0013-phase-7-kimi-fixes-2.md),
> [C13](../checkpoints/C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Статус:** исправления влиты в `dev` мержем PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge-коммит
  `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7` (`fba3f4c`), head
  `c97cf95830422834054603181da5cddd6eecce54` (`c97cf95`, base `90593a9`,
  «fix(phase-7): закрыть находки Kimi — soak, login, OpenBao echo,
  skip-link, 40px, docs/codemap»)).
  CI PR #117 на `c97cf95` — 16/16 checks `pass` (`ci.yml` run `50279495260`;
  `macos` прошёл после двух инфраструктурных отмен раннера по capacity;
  CodeQL и остальные jobs, включая `docker`, `acceptance`, `contract-e2e`,
  `sandbox-e2e`, success). Push-прогон `ci.yml` на `dev` `fba3f4c` — run
  `50285418582`, `conclusion=success`, 12/12 jobs. `make ci` на слитом `dev`
  `fba3f4c` — PASS (все пакеты ok, docs-check/version-pins/release-docs/
  release-digests/gate-timeout/soak-test PASS, `GATE OK` / `CI LOCAL OK`).
  Установленный кандидат — `0.9.6-pre.fba3f4c`; релиз/тег/публикация не
  выпускались.
- **Провенанс:** исправления находок Kimi — `agent-proposed`; факты поведения
  и ворот — `fixed-by-test` / вывод команд; SEC-04 остаётся `human-set`
  (2026-12-16, код не менялся).
- **Ветка:** `openchamber/phase-7-kimi-fixes` от `dev 90593a9` влита PR #117
  (merge `fba3f4c`, head `c97cf95`). Продуктовый код — `5d0a482` плюс
  разрешённые исправления Kimi в `internal/manager/{api,secrets,ui}.go` и
  `web/{app.js,app.css,win98.css}`; остальные изменения — тесты, скрипты,
  `web`, `openspec`, документация EN/RU, HDAE, CHANGELOG, codemap,
  `.github/workflows/ci.yml`. Актуальный HEAD `dev` проверяй через
  `git rev-parse HEAD` и `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
- **План:** закрыть находки ревью Kimi (arbiter/paladin/proctor и live
  validator), не меняя контракт API/конфига сверх наблюдаемых правок фазы 7,
  пересобрать/установить кандидата из `fba3f4c` и передать на повторную
  приёмку без выпуска релиза.
- **Приёмка:** CI PR #117 — 16/16 checks `pass`; push-прогон `ci.yml` на
  `dev` `fba3f4c` — `50285418582` success, 12/12 jobs; `make ci` на слитом
  `dev` `fba3f4c` — PASS (lead, 14:26–14:33); Kimi validator на дереве
  `c97cf95`: `make ci` rc0 (501 с), `bash scripts/gate.sh --full` rc0 (614 с),
  `panel.cjs` 40/40, `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px, Z4),
  `sandbox-e2e` 15/15, `contract-e2e` `E2E_AUTH=1`, deploy-matrix 23/0, Docker
  `slim`/`full` `IMAGE SMOKE OK`, focused `go test -race` rc0,
  `bash scripts/tests/soak-test.sh` rc0, мутация `FuzzCallbackQuery` no-op —
  FAIL; Kimi arbiter re-review — код/тесты закрыты, замечания по
  документации исправлены; все находки закрыты. Установленный кандидат
  проверен изолированно (`panel.cjs` 40/40, `gui-phase4.cjs` 21/21, MCP
  `initialize`/`tools/list`/`invoke_command echo` ok). Повторная приёмка
  Kimi/Гермеса — по слову владельца; до вердикта PASS — стоп, релиз/тег/
  публикация и `master` не трогаются.

## Контекст

После PR #113–#116 на `dev` `90593a9` код кандидата `0.9.6-pre.5d0a482`
прошёл ревью Kimi (arbiter, paladin, proctor) и live validator на дереве
ветки `openchamber/phase-7-kimi-fixes`: продуктовый код и тесты закрыты, но
остались находки по soak/fuzz, proxy-only `/login` lang/theme, эху значения
OpenBao-only секрета при `DELETE /api/env`, доступности GUI (skip-link,
40 px) и расхождениям документации/OpenSpec/codemap. PR #117 закрывает их
одним коммитом `c97cf95`.

## Решение

1. **Soak и fuzz.** `scripts/soak.sh` гарантирует вызов `search_tools` в
   начале каждого MCP-воркера и выходит ненулевым кодом, если `search_tools`
   не вызывался или `queries-*.jsonl` не вырос; добавлена регрессия
   `scripts/tests/soak-test.sh` (normal rc0, мутации no-search/no-growth rc1),
   включённая в `scripts/gate.sh`. `FuzzCallbackQuery`
   (`internal/oauth/fuzz_test.go`) проверяет наблюдаемый ответ обработчика и
   непустые доставленные ошибки; no-op мутация даёт FAIL.
2. **Proxy-only `/login` lang/theme.** `internal/manager/api.go`
   (`handleLoginPage`) передаёт `loginLang` и `loginTheme` в
   `loginOffPageData`; `internal/manager/ui.go` заполняет `<html lang>` и
   `data-theme` (тёмная/светлая схема) страницы-объяснения без формы; тест
   `TestLoginOffPageLangAndTheme` в `internal/manager/auth_off_proxy_test.go`.
3. **OpenBao-only `DELETE /api/env`.** `internal/manager/secrets.go`
   (`DeleteFrom`/`deleteDefault`/`setRemoteErr`) читает прежнее значение до
   удаления и передаёт его для scrub эха в ошибке OpenBao/диска; `api.go`
   (`apiEnvDelete`, `envSecrets`/`logEnvError`) маскирует значение в ответе,
   журнале и `remoteError`; регрессия
   `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho` в
   `internal/manager/secrets_delete_echo_test.go`.
4. **GUI и доступность.** `web/app.js` перехватывает click по `.skip`,
   сохраняет SPA-маршрут и переводит фокус на `main#content` (M2); `web/app.css`
   и `web/win98.css` увеличивают интерактивные цели до 40 px на десктопе и
   сенсорной ширине, включая мобильный Win98 (Z3b);
   `scripts/acceptance/gui-phase4.cjs` — 21 проверка (M2, Z3b, O3, Z4);
   `scripts/acceptance/panel.cjs` и `scripts/acceptance/README.md`
   синхронизированы.
5. **Документация, OpenSpec, codemap.** EN/RU (`architecture.md`,
   `configuration.md`, `panel.md`, `dev/development.md`), OpenSpec
   (`panel-api`, `panel-control-plane`, `secrets`, `statistics-history`),
   CHANGELOG EN/RU, `codemap.md`, `.slim/codemap.json`,
   `.github/workflows/ci.yml` (комментарии о 21 проверке) уточняют: `***` во
   входе создания сервера отбрасывается (сохранённые значения не
   перезаписываются); журналы панели/набора хранят полный контекст, путь и
   причину с маскировкой известных секретов; описаны `soak-test.sh`,
   skip-link/40 px, `/login` lang/theme, scrub echo.
6. **Кандидат и установка.** `0.9.6-pre.fba3f4c` пересобран из HEAD `fba3f4c`
   (sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
   21 622 944 байта, `vcs.revision=fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`,
   `vcs.modified=false`, go1.27.5), установлен вместо `0.9.6-pre.5d0a482` с
   бэкапами; сервис active (`MainPID 1692095`), `/healthz`
   `{"sets":2,"status":"ok"}`, `mcprig doctor` — `0 проблем`, журнал без
   новых WARN/ERROR. Релиз/тег/публикация не выполнялись.

## Альтернативы и границы

- Не ослабляли soak и fuzz до «прошло без проверки»: наличие
  `search_tools`/роста queries и наблюдаемый ответ `FuzzCallbackQuery`
  проверяются явно, регрессия ловит no-op/no-search/no-growth.
- Не расширяли scrub за пределы известных значений секрета: pre-delete
  значение нужно только для маскировки эха OpenBao/диска и не логируется.
- Контракт API/конфига не менялся: наблюдаемые правки — текст/разметка
  proxy-only `/login` (lang/theme), маскировка эха `DELETE /api/env`,
  поведение skip-link и размеры целей.
- Релиз/тег/публикация и правка `master` вне задачи; CodeQL alert #173
  остаётся open на `master@1c12531` до PR `dev` → `master`.

## Ворота и доказательства

Подробная таблица команд, rc, CI-facts, установки и бэкапов — в
[C12](../checkpoints/C12-phase-7-kimi-fixes.md).
