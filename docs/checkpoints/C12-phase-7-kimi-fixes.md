# C12 — Фаза 7: исправление находок приёмки Kimi (PR #117)

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) закрыл находки повторной приёмки Kimi этапа 1 и влит в `dev`;
> кандидат на хосте — `0.9.6-pre.7633118`; финальные не-Kimi ревью PASS,
> повторная приёмка Kimi этап 2 не проводилась по решению владельца; релиз
> 0.9.6 готовится, тег/публикация не выполнялись. См.
> [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
> [C13](C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Этап:** фаза 7 — закрытие находок ревью Kimi (arbiter/paladin/proctor и
  live validator) и установка кандидата `0.9.6-pre.fba3f4c` перед повторной
  приёмкой.
- **Ветка:** `openchamber/phase-7-kimi-fixes` от `dev` `90593a9`, влита в
  `dev` мержем PR [#117](https://github.com/akrhin/mcprig/pull/117)
  (**MERGED** 2026-12-18T11:25:34Z: merge-коммит
  `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, head
  `c97cf95830422834054603181da5cddd6eecce54`, base `90593a9`). Предыдущие
  звенья: PR #113 merged `a9935f3` (код `5d0a482`, head `0a91117`), PR #114
  merged `532319b` (docs-only, head `95bc22f`), PR #115 merged `089e9e8`
  (head `a436527`), PR #116 merged `90593a9` (head `8884fa2`). Решение —
  [0012](../decisions/0012-phase-7-kimi-fixes.md); предыдущие —
  [0011](../decisions/0011-phase-7-stability.md),
  [0010](../decisions/0010-phase-7-hermes-fixes.md),
  [0009](../decisions/0009-phase-7-acceptance.md); чекпоинты —
  [C9](C9-phase-7-acceptance.md), [C10](C10-phase-7-hermes-fixes.md),
  [C11](C11-phase-7-stability.md).
- **Статус:** все находки Kimi закрыты в `c97cf95` и влиты PR #117
  (`fba3f4c`); продуктовый код = `5d0a482` + исправления Kimi в
  `internal/manager/{api,secrets,ui}.go` и `web/{app.js,app.css,win98.css}`.
  Установленный кандидат — `0.9.6-pre.fba3f4c`; релиз/тег/публикация и
  `master` не трогались. Ждём повторную приёмку Kimi/Гермеса по слову
  владельца.
- **Провенанс:** исправления находок — `agent-proposed`; факты поведения —
  `fixed-by-test` / вывод команд; SEC-04 — `human-set` (2026-12-16, без
  изменений).

## Находки Kimi и исправления

1. **Soak/fuzz (proctor, validator).** `scripts/soak.sh` не гарантировал
   `search_tools` и нулевой/ненулевой код при отсутствии роста
   `queries-*.jsonl`; `FuzzCallbackQuery` был no-op без проверки результата.
   Исправлено: soak завершает работу ошибкой без вызова `search_tools` или
   без роста queries; добавлен `scripts/tests/soak-test.sh`
   (normal/no-search/no-growth) в `scripts/gate.sh`;
   `internal/oauth/fuzz_test.go` проверяет наблюдаемый ответ и непустые
   доставленные ошибки; no-op мутация даёт FAIL.
2. **Proxy-only `/login` lang/theme (validator).** Страница-объяснение не
   заполняла `<html lang>` и не учитывала `?theme=dark|light`. Исправлено в
   `internal/manager/api.go` (`handleLoginPage`), `internal/manager/ui.go`
   (`loginOffPageData`, шаблон с `data-theme`); тест
   `TestLoginOffPageLangAndTheme` в `internal/manager/auth_off_proxy_test.go`.
3. **OpenBao-only `DELETE /api/env` echo (LOW paladin/proctor).** При
   патологическом эхе значения в ошибке OpenBao значение OpenBao-only
   секрета могло попасть в ответ/журнал/`remoteError`. Исправлено:
   `internal/manager/secrets.go` читает прежнее значение до удаления и
   передаёт в `setRemoteErr` для scrub; `api.go` (`apiEnvDelete`,
   `envSecrets`, `logEnvError`) маскирует его; тест
   `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho` в
   `internal/manager/secrets_delete_echo_test.go`.
4. **GUI M2/Z3b (arbiter, proctor).** Skip-link менял SPA-маршрут (hash
   `#content` открывал список наборов) и не переводил фокус на `main#content`;
   цели были меньше 40 px. Исправлено: `web/app.js` перехватывает click по
   `.skip` и фокусирует `content`; `web/app.css`/`web/win98.css` увеличивают
   цели до 40 px (включая мобильный Win98); `scripts/acceptance/gui-phase4.cjs`
   — 21 проверка (M2 skip-link, Z3b 40 px, O3, Z4 768 RU dark/light);
   `scripts/acceptance/panel.cjs` синхронизирован (40/40).
5. **Документация/OpenSpec/codemap (arbiter, documenter).** Уточнено:
   `***` при создании сервера отбрасывается (сохранённые значения не
   перезаписываются); журналы панели/набора хранят полный контекст, путь и
   причину с маскировкой известных секретов; CHANGELOG EN/RU, OpenSpec
   (`panel-api`, `panel-control-plane`, `secrets`, `statistics-history`),
   EN+RU `architecture.md`/`configuration.md`/`panel.md`/
   `dev/development.md`, `codemap.md`, `.slim/codemap.json`,
   `.github/workflows/ci.yml` обновлены.

## Доказательства

### CI и ворота PR #117

| Проверка | rc/статус | Evidence |
|---|---|---|
| PR #117 checks | 16/16 `pass` | head `c97cf95`; `macos` прошёл после двух инфраструктурных отмен раннера (capacity); CodeQL/analyze pass; `docker`, `acceptance`, `contract-e2e`, `sandbox-e2e` и др. pass |
| `ci.yml` PR #117 | success | run `50279495260`, head `c97cf95`, event `pull_request` |
| push-dev `ci.yml` `fba3f4c` | success | run `50285418582`, head `fba3f4c`, 12/12 jobs (`docs`, `secrets`, `macos`, `acceptance`, `verify`, `windows`, `docker`, `web`, `vuln`, `lint`, `sandbox-e2e`, `contract-e2e`) |
| `make ci` на слитом `dev` `fba3f4c` (lead) | PASS | все пакеты ok; docs-check/version-pins/release-docs/release-digests/gate-timeout/soak-test PASS; `GATE OK` / `CI LOCAL OK`; 14:26–14:33 |

### Kimi validator (дерево `c97cf95`) и ревью

| Проверка | rc/статус | Фрагмент |
|---|---|---|
| `make ci` | rc0 | 501 с |
| `bash scripts/gate.sh --full` | rc0 | 614 с; `panel.cjs` 40/40, `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px, Z4), `sandbox-e2e` 15/15, `contract-e2e` `E2E_AUTH=1`, deploy-matrix 23/0, Docker `slim`/`full` `IMAGE SMOKE OK` |
| focused `go test -race` (`TestLoginOffPageLangAndTheme`, `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`) | rc0 | PASS |
| `bash scripts/tests/soak-test.sh` | rc0 | normal/no-search/no-growth PASS |
| мутация `FuzzCallbackQuery` (no-op) | FAIL | тест ловит отсутствие проверки ответа/ошибок |
| Kimi arbiter re-review | PASS | код/тесты закрыты, замечания по документации исправлены |

### Кандидат, установка и откат

- Кандидат `0.9.6-pre.fba3f4c`, собран из HEAD `fba3f4c`: sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  размер 21 622 944 байта, `go version -m` — go1.27.5,
  `vcs.revision=fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`,
  `vcs.modified=false`.
- Бэкап бинарника:
  `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` (sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0` =
  `0.9.6-pre.5d0a482`); бэкап данных/юнита:
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`.
  Откат: скопировать бэкап бинарника в `mcprig.new`, `mv -f` на место
  `~/.local/bin/mcprig`, `systemctl --user restart mcprig.service`.
- Прод: `mcprig.service` active (`MainPID 1692095`); `/healthz` 9088 —
  `{"sets":2,"status":"ok"}`; порты 9088/9101/9102 слушают; `mcprig doctor`
  — `0 проблем`; журнал без новых WARN/ERROR; `registry.json`, `env.json`,
  `seed.json`, systemd-юниты не менялись.
- Установленный бинарник проверен изолированно: `panel.cjs` 40/40,
  `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px), MCP
  `initialize`/`tools/list`/`invoke_command echo` — ok.

## Ревью и остаточное

- **Ревью Kimi:** arbiter/paladin/proctor + live validator; все находки
  закрыты в `c97cf95`/`fba3f4c`.
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, рыночный soak 60 с.
  Релиз/тег/публикация не выполнялись; `master` не трогался; CodeQL alert
  #173 остаётся open на `master@1c12531` до PR `dev` → `master`.
- **Открытых PR и issue нет.**
- **Ожидает:** повторная приёмка Kimi/Гермеса по слову владельца; до вердикта
  PASS — стоп, релиз не выпускается.
