# C9 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

- **Дата:** 2026-12-17
- **Этап:** фаза 7 плана исправления аудита 2026-12-15 — приёмка кандидата,
  закрытие всех долгов 0.9.5, Docker-проверка, fuzz/soak, C5/C6 и SEC-04
- **Ветка:** `openchamber/phase-7-acceptance`, база `dev` `b4a85c2` (merge PR
  [#111](https://github.com/akrhin/mcprig/pull/111) из фазы 6; PR #111 влит,
  пункт «мерж PR #111» закрыт). Код-коммит фазы 7 — `8ff17db`
  (`fix(phase-7): закрыть все долги, Docker-сборку и приёмку`); финальные
  docs-правки — отдельный docs-only коммит поверх него. PR в `dev` откроется
  после финальных ворот/CI; номер и URL вписываются после открытия.
  `master`, тег и релиз не трогались; релиз не выпускался.
- **Статус:** правки фазы 7 и код-коммит `8ff17db` в ветке; документация,
  HDAE-записи и промт Гермесу обновлены. Ревью: arbiter — PASS (0 блокеров),
  paladin — PASS статически (LOW закрыты), documenter-live — находки F1–F8
  исправлены. Финальные ворота, CI, установка кандидата на хост и приёмка
  Гермесом — **заполняется после финальных прогонов** (раздел ниже —
  заглушка).
  Предыдущая фаза — [C8](C8-phase-6-docs-lean.md); решение —
  [0009](../decisions/0009-phase-7-acceptance.md).
- **Провенанс:** план фазы 7 и решение SEC-04 (2026-12-16) — `human-set`;
  формулировки, тесты, документация, промт Гермесу — `agent-proposed`;
  факты поведения — `fixed-by-test` / по коду и тестам.
- **Приёмка Гермесом:** владелец передаёт промт Гермесу после готовности
  кандидата; приёмка Гермесом независимая и обязательна до релиза. Промт —
  [C9-hermes-acceptance-prompt.md](C9-hermes-acceptance-prompt.md); релиз и
  тег не выпускались и до вердикта Гермеса не выпускаются.

## Что сделано

Правки фазы 7 внесены в ветку `openchamber/phase-7-acceptance` (код-коммит
`8ff17db` и docs-only коммит поверх него) по областям (подробности и
провенанс — в
[0009](../decisions/0009-phase-7-acceptance.md)):

### Docker и релизная гигиена

- `scripts/image-smoke.sh` — сборка `slim`/`full` без публикации и smoke:
  `serve --version`, панель `/healthz` в контейнере без публикации портов,
  команда `HEALTHCHECK` образа, `npx -y cowsay hi` для `full`; `--scan`
  добавляет `scripts/image-scan.sh`; без `docker` — FAIL. Встроен в
  `scripts/gate.sh --full`, CI job `docker` (всегда на PR/push, path-фильтр
  убран), `scripts/ci-local.sh ci-image`. `Dockerfile`: база `slim` —
  `alpine:3.25`; `docs/en|ru/dev/development.md`, `dev/release.md`,
  `upgrading.md` обновлены.
- Шапка `CHANGELOG.md`/`CHANGELOG.ru.md` — `Keep a Changelog 1.1.0, SemVer`;
  `scripts/release-docs-check.sh` проверяет шапку и пины `deploy/README.md`;
  `scripts/lib/version-pins.sh` и `scripts/release.sh` поднимают
  `deploy/README.md` (девять файлов), печатают дайджесты пяти тегов GHCR,
  включая плоский `X.Y.Z`; `.github/workflows/release.yml` пишет
  `dist/digests.txt`, добавляет раздел «Container image digests» в заметки
  релиза и загружает ассет; `scripts/tests/release-docs-check-test.sh`
  подключён в `scripts/gate.sh`. `deploy/README.md` пин `0.9.5` и `@sha256`
  override; `docs/en|ru/install.md`, `versioning.md`, `dev/release.md`
  обновлены (EN+RU); `AGENTS.md` — `gate.sh --full` с образами.

### C5/C6: панель, API, скиллы, CLI

- `internal/registry/store.go`: `AddServer` отбрасывает маску `***` в
  `oauth`/`env`/`headers` нового сервера; тесты
  `TestAddServerDropsMaskedValues`, `TestPhase7ServerPostDropsMaskedSecrets`.
- `internal/manager/ui.go`, `api.go`: `/login` с переключателями `EN`/`RU` и
  темы (`?theme=dark|light`, ссылки сохраняют параметры, скрытые поля
  `lang`/`theme` переживают ошибку формы); при выключенном парольном входе
  `404` отдаёт локализованную HTML-страницу-объяснение вместо голого Not
  Found; `loginPageDataFor`.
- `web/app.js`: `startAuth` ловит ошибку `POST …/authorize`, показывает её в
  диалоге и `#errbar`, повторяет через 3 с; `scripts/acceptance/gui-phase4.cjs`
  — сценарий O3 и ожидания с дедлайном (`waitFor`/`waitQuiet`/`withDeadline`).
- `internal/manager/skills.go`/`api.go`: `item.Error` в `/api/sets/<id>/skills`
  очищается scrub'ом; отказ прав при правке скилла даёт `409` с `нет доступа`
  (`skillFsError`); тесты `TestSetSkillsScrubsItemError`,
  `TestSkillFsPermissionMapsToConflict`.
- `internal/manager/browse.go`: `busyLocked` — `409` до `browseConnect` при
  всех восьми занятых сессиях; `internal/manager/api.go`: `Cache-Control:
  no-store` для `/api/*`, `safelog.Value` для ошибок в `fail()`, env-логах,
  вебхуке (`notify.go`) и логах скиллов (`skills.go`,
  `skillreload.go`); страница успешного OAuth-callback (`oauth.go`) ставит
  заголовки через `setHTMLHeaders` (CSP, `oauth_test.go`).
- `cmd/mcprig`: один разбор флагов (`parseCommand` + `run*Config`),
  `startStatus` выставляет `PrewarmOnContact` после `StartStatus`;
  `TestParseCommandFlagsOnce`.
- Root-skip тесты заменены структурными сбоями без `t.Skip`
  (`quarantine_test.go`, `skills_dir_test.go`); `reload_test.go` допускает
  только ожидаемый отказ после смены `command`; `TestSandboxCallTimeout`
  ждёт 5 с.
- `scripts/sandbox-e2e.sh`: `require_go_test` требует `--- PASS`, добавлена
  проверка `timeoutSec` песочницы (15 проверок); `scripts/contract-e2e.sh`
  падает без строки `--- PASS: TestContract`.
- `openspec/specs/panel-auth/spec.md`, `docs/en|ru/panel.md` обновлены.

### SEC-04 и настройки

- SEC-04 закрыт решением владельца 2026-12-16 (`human-set`): предупреждение
  при `MCPRIG_PROXY_SECRET` <32 символов + лимитер 10/мин из фазы 1, старт не
  запрещать, код не менялся; warn-тест
  `TestPhase7ShortProxySecretWarnsAndStarts`; `docs/en|ru/panel.md` —
  предупреждение и правило прокси перезаписывать/срезать
  `x-mcp-proxy-secret`. Помечено «закрыто решением владельца 2026-12-16» в
  `docs/decisions/0002-phase-1-security.md`, `0008-phase-6-docs-lean.md`,
  `C8-phase-6-docs-lean.md`, `docs/CURRENT-GOAL.md`.
- `internal/mcpserver/search.go`: `search_tools` под `rateLimit` на пару
  `mcprig/search_tools` (`TestRateLimitCoversSearchTools`).
- `internal/stats/queries.go`/`history.go`: суточный бюджет
  `queries-YYYY-MM-DD.jsonl` 64 MiB (`queryDailyMax`, шов
  `queryMaxDailyBytes`), отбрасывание с `stats.dropped` и Warn раз в день,
  подсчёт байтов с файла на диске после рестарта; тест
  `TestQueriesLogRespectsDailyBudget`.
- `docs/en|ru/configuration.md`: описаны `search_tools` под `rateLimit` и
  бюджет 64 MiB журнала запросов.

### Fuzz, soak, lean

- Fuzz-цели `FuzzConfigLoad` (`internal/config`), `FuzzSearchQuery`
  (`internal/mcpserver`), `FuzzOAuthStoreLoad` и `FuzzCallbackQuery`
  (`internal/oauth`) + сиды в `testdata/fuzz/`.
- `scripts/soak.sh`, `make soak` — soak-нагрузка изолированного набора на
  портах 21900–21999, метрики RSS/fd/threads/goroutines/файлов, пороги
  `SOAK_MAX_*`, JSON в `SOAK_OUT`, ненулевой код при провале; в обычный CI не
  входит; описан в `docs/en|ru/dev/development.md` (секция «Fuzz and
  soak»/«Фаззинг и soak»).
- Модель скиллов: алиасы `skillFrontmatter`/`skillResource` удалены,
  `skillEntry` использует `downstream.SkillFrontmatter`/
  `downstream.SkillResourceRef` напрямую; сигнатуры
  `namespaceSkill`/`diskManifest` сохранены, байты провода/`toollock` не
  менялись.

### Документация и HDAE

- `CHANGELOG.md`/`CHANGELOG.ru.md` — записи фазы 7 под `## [Unreleased]`
  (EN/RU зеркально); `docs/en|ru/configuration.md`, `panel.md`,
  `dev/development.md`, `dev/release.md`, `install.md`, `upgrading.md`,
  `versioning.md`, `deploy/README.md`, `AGENTS.md`.
- Созданы `docs/decisions/0009-phase-7-acceptance.md` и этот checkpoint;
  обновлён `docs/CURRENT-GOAL.md` (этап — фаза 7, PR #111 влит в `dev`
  `b4a85c2`, пункт «мерж PR #111» закрыт); создан
  [промт Гермесу](C9-hermes-acceptance-prompt.md).

## Дефекты, найденные и исправленные в ходе финальных ворот

- `internal/manager/durability_phase2_test.go`: гонка данных и невыход после
  SIGHUP под унаследованным `SIG_IGN` — исправлен тест (ready-handshake
  helper'а, единственный `cmd.Wait()`, SIGHUP через `signal.Notify`,
  `sleepHupExitCode`); поведение кода не менялось.
- lint: неиспользуемые CLI-обёртки `runLogs` (`cmd/mcprig/logs.go`) и
  `runStdio` (`cmd/mcprig/main.go`) удалены после перехода на один разбор
  флагов (`run*Config`); поведение CLI не менялось.
- находки documenter-live F1–F8 исправлены в документации, картах и
  комментарии `.github/workflows/ci.yml`.

## Доказательства

**Раздел-заглушка: заполняется после финальных ворот/ревью/CI.** Сюда
вносятся фактические команды, коды возврата, фрагменты вывода и вердикты
ревью; на момент записи ни один результат не заявляется заранее.

| Команда / проверка | rc | Итог |
|---|---|---|
| `bash scripts/docs-check.sh` | — | заполняется после финального прогона |
| `bash scripts/release-docs-check.sh v0.9.5` | — | заполняется |
| `bash scripts/tests/version-pins-test.sh` | — | заполняется |
| `bash scripts/tests/release-docs-check-test.sh` | — | заполняется |
| `openspec validate --all` | — | заполняется |
| `node scripts/codemap.mjs changes --root ./` | — | заполняется |
| `git diff --check` | — | заполняется |
| `make ci` | — | заполняется |
| `bash scripts/gate.sh --full` (3×, Y4 40/40) | — | заполняется |
| `scripts/contract-e2e.sh` (`E2E_AUTH=1`) | — | заполняется |
| `scripts/sandbox-e2e.sh` (15 PASS) | — | заполняется |
| deploy-matrix | — | заполняется |
| fuzz / soak smoke | — | заполняется |
| установка кандидата на хост (`--version`/`doctor`/`/healthz`/порты) | — | заполняется |
| GitHub checks (16 checks, `macos`/`windows`/CodeQL) | — | заполняется |
| ревью (arbiter/proctor/paladin/documenter) | — | заполняется |
| приёмка Гермесом | — | заполняется (промт: `C9-hermes-acceptance-prompt.md`) |

## Риски и открытые

- Коммит и PR `openchamber/phase-7-acceptance` → `dev` — за lead; финальные
  ворота, ревью и CI запускаются на закоммиченном кандидате и вносятся в
  раздел «Доказательства» после прогонов.
- Приёмка установленной сборки на хосте (бэкап, атомарная установка,
  `systemctl --user restart mcprig.service`, пользовательский сценарий,
  панель EN/RU 1280/390, ключи/наборы/тулы, OAuth/TLS/refresh на живом
  стенде, Docker smoke) — за приёмкой Гермеса/lead; недоступное на хосте
  честно помечается в отчёте.
- SEC-04: короткий `MCPRIG_PROXY_SECRET` теперь только предупреждает, защита
  от перебора — лимитер 10/мин; это решение владельца 2026-12-16, не дефект.
  Прокси обязан перезаписывать/срезать клиентский `x-mcp-proxy-secret` (иначе
  чужие попытки попадают в общую корзину адреса прокси) — отмечено в
  `docs/en|ru/panel.md`.
- Отчёты аудита 2026-12-15 остаются во внешнем каталоге фазы; в репозиторий
  они не копируются.
- `master`, тег `v0.9.5` и релиз не затрагивались; релиз не выпускался и до
  вердикта Гермеса не выпускается.
