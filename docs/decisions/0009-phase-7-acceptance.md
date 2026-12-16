# 0009 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

- **Дата:** 2026-12-17
- **Статус:** код фазы 7 закоммичен в ветку `openchamber/phase-7-acceptance`
  (`8ff17db`, база `dev` `b4a85c2` — merge PR
  [#111](https://github.com/akrhin/mcprig/pull/111), фаза 6 влита); финальные
  docs-правки — отдельный docs-only коммит. Ревью: arbiter — PASS
  (0 блокеров), paladin — PASS статически (LOW закрыты), documenter-live —
  находки F1–F8 исправлены. PR в `dev`, финальные ворота, CI и приёмка
  установленной сборки — **заполняется после финальных прогонов**
  (оркестратор/lead фиксируют факты после прогонов; заранее ничего не
  заявляется). Релиз не выпускался: тег, публикация и `master` не трогаются.
- **Провенанс:** план фазы 7 и решение по SEC-04 (2026-12-16) — `human-set`;
  решения владельца: короткий `MCPRIG_PROXY_SECRET` (<32 символов) пишет
  предупреждение, но не запрещает старт — остаются предупреждение и лимитер
  10 неудачных попыток в минуту из фазы 1, код не менялся; формулировки,
  тесты, документация, промт Гермесу и выбор минимальных правок —
  `agent-proposed`; факты поведения (коды ответов, лимиты, байты) —
  `fixed-by-test` / проверены по коду и тестам.
- **Ветка:** `openchamber/phase-7-acceptance` от `dev` `b4a85c2` (merge PR
  #111). Код-коммит фазы 7 — `8ff17db`
  (`fix(phase-7): закрыть все долги, Docker-сборку и приёмку`); финальные
  docs-правки — отдельный docs-only коммит поверх него. PR в `dev` откроется
  после финальных ворот/CI; номер и URL вписываются после открытия.
- **План:** фаза 7 плана исправления аудита 2026-12-15 (приёмка и закрытие
  всех долгов 0.9.5, включая Docker-проверку, fuzz/soak, C5/C6 и SEC-04);
  долги `docs/en|ru/versioning.md` «Open since 0.9.5» закрываются этой фазой.
- **Приёмка Гермесом:** владелец передаёт самодостаточный промт Гермесу после
  готовности кандидата; независимая приёмка Гермесом обязательна до релиза.
  Промт — [`docs/checkpoints/C9-hermes-acceptance-prompt.md`](../checkpoints/C9-hermes-acceptance-prompt.md).
  Релиз и тег не выпускались; релиз (тег, публикация, `master`) до вердикта
  Гермеса не выпускается.

## Контекст

Фаза 6 (документация, lean и LOW-долги) влита в `dev` PR #111 (`b4a85c2`);
фазы 0–5 и фикс CodeQL alert #173 влиты ранее. Фаза 7 закрывает остаток
аудита 2026-12-15 и долгов 0.9.5:

- релизная гигиена: в шапке `CHANGELOG.md`/`CHANGELOG.ru.md` не было
  декларации Keep a Changelog/SemVer, `deploy/README.md` не проверялся
  релизной проверкой и не обновлялся `release.sh`, `@sha256`/дайджесты не
  публиковались, `release-docs-check-test` не было в воротах;
- Docker: сборка и smoke образов `slim`/`full` жили только в CI с
  path-фильтром и не входили в `gate.sh --full`/`make ci-image`;
- C5/C6 (аудит живого тестирования): `AddServer` сохранял маску `***` как
  значение; `/login` не имел переключателей языка/темы и на proxy-only
  отвечал голым `404`; `startAuth` не ловил ошибку `POST …/authorize`;
  root-skip тесты карантина/скиллов скипались под root; битый скилл отдавал
  неочищенный `item.Error`; отказ прав скилла давал `500` вместо `409`;
  `browse.open` поднимал сессию при всех занятых; ответы `/api/*` не имели
  `Cache-Control: no-store`; ошибки в `fail()`/env-логах могли подделать
  строку журнала; `startStatus` выставлял `PrewarmOnContact` до
  `StartStatus`; CLI разбирал флаги дважды;
- SEC-04: политика слабого `MCPRIG_PROXY_SECRET` оставалась
  needs-decision с фазы 1 — решением владельца 2026-12-16 закрыта
  предупреждением (<32 символов) и лимитером 10/мин, старт не запрещается,
  код не менялся;
- надёжность/наблюдаемость: `search_tools` обходил `rateLimit`; журнал
  `queries-*.jsonl` не был ограничен по объёму; не было fuzz-целей и
  soak-скрипта; сигнатуры/алиасы модели скиллов требовали чистки без смены
  байтов провода.

## Решение

1. **Релизная гигиена и версионирование.** Оба changelog объявляют
   `Keep a Changelog 1.1.0, SemVer`; `scripts/release-docs-check.sh`
   проверяет шапку обоих changelog, пины `README.md`/`README.ru.md`/обеих
   `install.md`/`deploy/README.md`/`server.json`, имена архивов и
   `SECURITY.md`. `scripts/lib/version-pins.sh` и `scripts/release.sh`
   поднимают `deploy/README.md` вместе с остальными пинами (девять файлов),
   печатают дайджесты всех пяти тегов GHCR, включая плоский `X.Y.Z`;
   `scripts/release.yml` пишет `dist/digests.txt`, дописывает раздел
   «Container image digests» в заметки релиза и загружает ассет. Добавлен
   `scripts/tests/release-docs-check-test.sh` (регрессия FAIL-случаев) и
   подключён в `scripts/gate.sh`. Документация EN+RU (`versioning.md`,
   `dev/release.md`, `install.md`, `deploy/README.md`) описывает `@sha256`
   override через `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` и текущее состояние
   `v0.9.5`; долги «Open since 0.9.5» в `versioning.md` закрыты.
   **Провенанс:** `agent-proposed` (текст/скрипты), факты — по скриптам и
   `.github/workflows/release.yml`.
2. **Docker-проверка.** Новый `scripts/image-smoke.sh`: собирает `slim` и
   `full` без публикации, проверяет `serve --version`, поднимает `panel` в
   контейнере (`MCPRIG_DATA_DIR=/data`, `MCPRIG_AUTH=off`, `MCPRIG_PORT=9091`,
   без публикации портов), ждёт `/healthz` до 60 с, выполняет команду
   `HEALTHCHECK` образа и `npx -y cowsay hi` для `full`; `--scan` добавляет
   `scripts/image-scan.sh`; без `docker` — FAIL, не SKIP. Встроен в
   `scripts/gate.sh --full`, CI job `docker` всегда на PR/push в `master`
   (path-фильтр убран), `scripts/ci-local.sh ci-image` вызывает его; база
   `slim` — `alpine:3.25`. Документация `dev/development.md` (EN+RU)
   обновлена.
   **Провенанс:** `agent-proposed`, факты — по `scripts/image-smoke.sh`,
   `.github/workflows/ci.yml`, `Dockerfile`.
3. **C5/C6: панель, API и скиллы.**
   - `internal/registry/store.go`: `AddServer` отбрасывает маскированные
     `***` значения `oauth`/`env`/`headers` нового сервера (сохранённого, что
     оставить, нет); регрессии `TestAddServerDropsMaskedValues`,
     `TestPhase7ServerPostDropsMaskedSecrets`.
   - `internal/manager/ui.go` и `api.go`: `/login` получил переключатели
     `EN`/`RU` и темы (`?theme=dark|light`, ссылки сохраняют прочие
     параметры, скрытые поля `lang`/`theme` переживают ошибку формы);
     proxy-only/`MCPRIG_AUTH=off` сохраняет статус `404`, но отдаёт
     локализованную HTML-страницу-объяснение вместо голого Not Found;
     `handleLogin` использует `loginPageDataFor`. `web/app.js`: `startAuth`
     ловит ошибку `POST …/authorize`, показывает её в диалоге и `#errbar`,
     повторяет через 3 с; `scripts/acceptance/gui-phase4.cjs` покрывает
     сценарий O3 и ожидания с дедлайном (`waitFor`/`waitQuiet`/`withDeadline`).
   - `internal/manager/skills.go`/`api.go`: `item.Error` битого скилла в
     `/api/sets/<id>/skills` очищается тем же scrub; отказ прав (`EACCES`)
     при правке скилла (`skillFsError`) даёт `409` с причиной `нет доступа`
     вместо `500`; `TestSetSkillsScrubsItemError`,
     `TestSkillFsPermissionMapsToConflict`.
   - `internal/manager/browse.go`: `busyLocked` отказывает `409` до
     `browseConnect`, когда все восемь сессий заняты (`TestPhase2Browse*`).
   - `internal/manager/api.go`: `Cache-Control: no-store` для всех `/api/*`;
     `fail()`, env-логи, вебхук (`notify.go`) и логи скиллов (`skills.go`,
     `skillreload.go`) передают текст ошибки через `safelog.Value`, чтобы
     CR/LF не подделывал строку журнала (`TestPhase7APIResponsesNoStore`,
     `TestPhase7FailAndEnvLogsSanitizeError`); страница успешного
     OAuth-callback (`oauth.go`) ставит заголовки через `setHTMLHeaders`
     (CSP, `oauth_test.go`).
   - `cmd/mcprig`: флаги разбираются один раз за запуск (`parseCommand`
     возвращает `cliCommand` с замыканием `run*Config`; `parseArgs` остаётся
     тестовым разбором; `runDoctorConfig`/`runLogsConfig`/`runStatusConfig`/
     `runWarmConfig`/`runStdioConfig`/`runServeConfig`), `startStatus`
     выставляет `PrewarmOnContact` только после `StartStatus`;
     `TestParseCommandFlagsOnce`.
   - Root-skip chmod-тесты заменены структурными сбоями без `t.Skip`:
     карантин (`internal/mcpserver/quarantine_test.go`, каталог вместо lock
     файла), скиллы (`skills_dir_test.go`, родитель — файл),
     `TestSandboxCallTimeout` ждёт 5 с; `reload_test.go` допускает только
     ожидаемый отказ после смены `command`.
   - `scripts/sandbox-e2e.sh`: helper `require_go_test` требует `--- PASS`
     (SKIP/`no tests to run` — FAIL) и добавляет проверку `timeoutSec`
     песочницы (15 проверок); `scripts/contract-e2e.sh` падает без строки
     `--- PASS: TestContract`.
   - `openspec/specs/panel-auth/spec.md` и `docs/en|ru/panel.md` обновлены
     под поведение входа.
   **Провенанс:** `agent-proposed` (реализация), `fixed-by-test` (тесты).
4. **SEC-04 — решение владельца 2026-12-16 (`human-set`).** Предупреждение
   при `MCPRIG_PROXY_SECRET` короче 32 символов
   (`internal/manager/api.go` `лог «менеджер: MCPRIG_PROXY_SECRET короче 32
   символов»`) остаётся; старт не запрещается; лимитер 10 неудачных попыток
   в минуту из фазы 1 остаётся; код не менялся. Добавлен warn-тест
   `TestPhase7ShortProxySecretWarnsAndStarts`; `docs/en|ru/panel.md`
   документирует предупреждение и правило прокси перезаписывать/срезать
   присланный клиентом `x-mcp-proxy-secret`. Решение закрывает пункт
   needs-decision в [0002](0002-phase-1-security.md) (п. 10),
   [0008](0008-phase-6-docs-lean.md) и
   [C8](../checkpoints/C8-phase-6-docs-lean.md).
5. **Лимиты `search_tools` и журнал запросов.** `internal/mcpserver/search.go`
   вызывает `throttle(ctx, "mcprig", "search_tools")`: лимит набора покрывает
   и `search_tools` под парой `mcprig/search_tools`, отказ считается в
   `throttled` (`TestRateLimitCoversSearchTools`). `internal/stats/queries.go`:
   суточный бюджет `queries-YYYY-MM-DD.jsonl` — `queryDailyMax = 64 << 20`
   (64 MiB, шов `queryMaxDailyBytes`); сверх бюджета строки отбрасываются,
   считаются в `stats.dropped`, предупреждение логируется один раз в день;
   после рестарта использованные байты читаются из существующего файла дня
   (`TestQueriesLogRespectsDailyBudget`). `internal/stats/history.go` передаёт
   `dropped` и `log` в `queryWriter`. `docs/en|ru/configuration.md`
   документирует обе вещи.
   **Провенанс:** `agent-proposed`, `fixed-by-test`.
6. **Надёжность и soak.** Fuzz-цели `FuzzConfigLoad` (`internal/config`),
   `FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` и
   `FuzzCallbackQuery` (`internal/oauth`) с сидами в `testdata/fuzz/`;
   `scripts/soak.sh` и `make soak` — нагрузочный soak изолированного набора
   на портах 21900–21999 с метриками RSS/fd/threads/goroutines/файлов,
   порогами `SOAK_MAX_*`, JSON в `SOAK_OUT` и ненулевым кодом при провале;
   в обычный CI не входит; описан в `docs/en|ru/dev/development.md` (секция
   «Fuzz and soak»/«Фаззинг и soak»).
   **Провенанс:** `agent-proposed`, `fixed-by-test`.
7. **Lean модели скиллов.** Удалены алиасы `skillFrontmatter`/`skillResource`;
   `skillEntry` напрямую использует `downstream.SkillFrontmatter`/
   `downstream.SkillResourceRef` (`internal/mcpserver/skills.go`,
   `skills_downstream.go`); сигнатуры `namespaceSkill`/`diskManifest`
   сохранены, байты `toollock`/JSON-манифеста не менялись.
   **Провенанс:** `agent-proposed`.
8. **HDAE-записи.** Заведены [0009](0009-phase-7-acceptance.md) и
   [C9](../checkpoints/C9-phase-7-acceptance.md); обновлён
   [CURRENT-GOAL](../CURRENT-GOAL.md); SEC-04 помечен закрытым решением
   владельца в 0002, 0008 и C8. Создан промт Гермесу
   [C9-hermes-acceptance-prompt.md](../checkpoints/C9-hermes-acceptance-prompt.md).

## Альтернативы и границы

- Запрещать старт при коротком `MCPRIG_PROXY_SECRET` — отвергнуто
  владельцем 2026-12-16: предупреждение плюс лимитер 10/мин достаточны, а
  запрет ломает существующие установки; код не менялся.
- Оставить `search_tools` вне `rateLimit` — отвергнуто: веерный поиск и
  журнал запросов обходили бы лимит набора.
- Включить soak в обычный CI — отвергнуто: длительная нагрузка остаётся
  ручным и приёмочным прогоном (`make soak` / `scripts/soak.sh`).
- Включать Docker-сборку в CI только по path-фильтру — отвергнуто: образ
  ломается и от изменений кода/зависимостей; job `docker` идёт всегда.
- Скопировать отчёты аудита 2026-12-15 в репозиторий — отвергнуто: отчёты
  живут во внешнем каталоге фазы; в репозитории их нет.
- Границы: `master`, тег, релиз и публикация не трогаются; контракт API и
  конфига сохраняется, наблюдаемые изменения фазы — предупреждение/тексты
  панели, `404` с HTML-объяснением, `409` на `EACCES` и занятые browse-сессии,
  `Cache-Control: no-store` на `/api/*`, лимит `search_tools`, бюджет
  `queries-*.jsonl`, `429`/отказы `rateLimit` для `search_tools`.

## Дефекты, найденные и исправленные в ходе финальных ворот

- `internal/manager/durability_phase2_test.go`: гонка данных и невыход после
  SIGHUP под унаследованным `SIG_IGN` — исправлен тест (ready-handshake
  помощника, единственный `cmd.Wait()`, SIGHUP через `signal.Notify`,
  `sleepHupExitCode`); поведение кода не менялось.
- lint: неиспользуемые CLI-обёртки `runLogs` (`cmd/mcprig/logs.go`) и
  `runStdio` (`cmd/mcprig/main.go`) удалены после перехода на один разбор
  флагов (`run*Config`); поведение CLI не менялось.
- находки documenter-live F1–F8 исправлены в документации, картах и
  комментарии `.github/workflows/ci.yml`.

## Финальные локальные ворота и ревью

**Раздел-заглушка: заполняется после финальных ворот/ревью/CI/приёмки.**
После прогонов сюда вносятся: `docs-check.sh`,
`release-docs-check.sh v0.9.5`, `version-pins-test.sh`,
`release-docs-check-test.sh`, `openspec validate --all`,
`node scripts/codemap.mjs changes --root ./`, `git diff --check`,
`make ci`, `bash scripts/gate.sh --full` (3 прогона), `contract-e2e`
`E2E_AUTH=1`, `sandbox-e2e` 15 PASS, `deploy-matrix`, fuzz/soak smoke,
ревью arbiter/proctor/paladin/documenter, установка кандидата на хост с
бэкапом и `systemctl --user restart mcprig.service`, GitHub checks (16
checks, включая `macos`/`windows`/CodeQL) и вердикт Гермеса. Ничего из
перечисленного в этой записи заранее не заявляется.
