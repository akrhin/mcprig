# 0009 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](0013-phase-7-kimi-fixes-2.md),
> [C13](../checkpoints/C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-17
- **Статус:** код фазы 7 закоммичен в ветку `openchamber/phase-7-acceptance`
  (`8ff17db`, база `dev` `b4a85c2` — merge PR
  [#111](https://github.com/akrhin/mcprig/pull/111), фаза 6 влита); финальный
  коммит `879e4e2` — docs EN+RU/HDAE, фикс durability-теста (ready-handshake,
  единственный `Wait`, SIGHUP через `signal.Notify`), удаление неиспользуемых
  CLI-обёрток `runLogs`/`runStdio`, codemap, комментарий CI; документы —
  `d4ceb07` и `3be0349` (docs-only). PR
  [#112](https://github.com/akrhin/mcprig/pull/112) ветки
  `openchamber/phase-7-acceptance` → `dev` MERGED 2026-12-17T01:17:10Z:
  merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e` (HEAD базы), head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` все 16 проверок
  `pass` (12 jobs `ci.yml`, CodeQL `analyze (go)` +
  `analyze (javascript-typescript)` + aggregate, `review` /
  `dependency-review`). На merge-коммите `1b129ef` прогонов CI не было,
  потому что `ci.yml` тогда не триггерился на push в `dev`; это исправлено
  в `5d0a482` (F-1: `on.push.branches: [master, dev]`). Локальные ворота на
  `879e4e2` зелёные (`gate.sh --full` ×3 rc0, `make ci` rc0, docs-ворота,
  fuzz/soak smoke, Docker smoke); установленная сборка
  `0.9.6-pre.879e4e2` собрана из `879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575976cc049c`,
  docs-only коммиты бинарь не меняют), поставлена на хост с бэкапом и прошла
  пользовательский сценарий; ревью: arbiter — PASS (0 блокеров), paladin —
  PASS статически (LOW закрыты), proctor — PASS, documenter-live — находки
  F1–F8 и R1–R3 закрыты, validator — PASS. Приёмка Гермеса 2026-12-17
  вернула FAIL (F-1..F-5, пробелы §7); исправления — код-коммит `5d0a482`
  (промежуточный `3f43632` заменён после gitleaks-фикса); PR
  [#113](https://github.com/akrhin/mcprig/pull/113) `openchamber/phase-7-hermes-fixes`
  → `dev` **MERGED** 2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`,
  docs-only), см. [0010](0010-phase-7-hermes-fixes.md) и
  [C10](../checkpoints/C10-phase-7-hermes-fixes.md). Ворота на committed
  `5d0a482` (`validator-5d0a482-logs/`) и установка `0.9.6-pre.5d0a482` на
  хост (`validator-5d0a482-install/`) выполнены (PASS); CI run
  `50166597591` на `5d0a482`: attempt 1 — 11/12 jobs `ci.yml` success,
  `macos` отменён без раннера (steps 0), CodeQL/`dependency-review`
  success; rerun attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. CI PR #113 на `0a91117` — 16/16 checks
  `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). После мержа
  push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs (подробности ниже). После PR #113 в `dev`
  влиты PR #114 (`532319b`, docs-only), PR #115 (`089e9e8`, стабилизация
  ворот/тестов) и PR #116 (`openchamber/phase-7-final-sync` → `dev`, MERGED
  2026-12-18T02:38:50Z, merge `90593a9`, head `8884fa2`, финальная
  синхронизация HDAE и ниты; CI PR #116 — 16/16 checks `pass`, `ci.yml` run
  `50209703965`, CodeQL `50209703922`, `dependency-review` `50209704012`,
  push-прогон `ci.yml` на `dev` `90593a9` — `50211028254` success, 12/12
  jobs); продуктовый код не менялся с `5d0a482` (см.
  [0011](0011-phase-7-stability.md),
  [C11](../checkpoints/C11-phase-7-stability.md)); установленный кандидат —
  `0.9.6-pre.5d0a482`. После этого PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge `fba3f4c`, head `c97cf95`, base `90593a9`)
  закрыл находки Kimi; CI PR #117 — 16/16 checks `pass`, push-прогон
  `ci.yml` на `dev` `fba3f4c` — `50285418582` success (12/12 jobs), `make ci`
  на `fba3f4c` — PASS; продуктовый код теперь `5d0a482` + исправления Kimi
  в `internal/manager/{api,secrets,ui}.go` и `web/{app.js,app.css,win98.css}`
  (см. [0012](0012-phase-7-kimi-fixes.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md)); установленный кандидат —
  `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  revision `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, `vcs.modified=false`).
  **Ожидает:** повторная приёмка Kimi/Гермесом (обновлённый промт; после
  передачи — стоп до вердикта; вердикт после повтора ещё не получен; PASS
  обязателен до релиза). Релиз не выпускался: тег, публикация и `master` не
  трогаются; CodeQL alert #173 остаётся open на `master@1c12531` до PR
  `dev` → `master`.
- **Провенанс:** план фазы 7 и решение по SEC-04 (2026-12-16) — `human-set`;
  решения владельца: короткий `MCPRIG_PROXY_SECRET` (<32 символов) пишет
  предупреждение, но не запрещает старт — остаются предупреждение и лимитер
  10 неудачных попыток в минуту из фазы 1, код не менялся; формулировки,
  тесты, документация, промт Гермесу и выбор минимальных правок —
  `agent-proposed`; факты поведения (коды ответов, лимиты, байты) —
  `fixed-by-test` / проверены по коду и тестам.
- **Ветка:** `openchamber/phase-7-acceptance` от `dev` `b4a85c2` (merge PR
  #111). Код-коммит фазы 7 — `8ff17db`
  (`fix(phase-7): закрыть все долги, Docker-сборку и приёмку`); финальный
  коммит — `879e4e2` (docs EN+RU/HDAE, фикс durability-теста: ready-handshake,
  единственный `Wait`, SIGHUP через `signal.Notify`; удаление неиспользуемых
  CLI-обёрток `runLogs`/`runStdio`; codemap; комментарий CI). PR
  [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance`
  → `dev` MERGED 2026-12-17T01:17:10Z (merge
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`); на `3be0349` все 16 проверок
  `pass`, на merge-коммите `1b129ef` прогонов CI не было — `ci.yml` тогда не
  триггерился на push в `dev`, исправлено F-1 в `5d0a482`. После приёмки
  Гермеса FAIL 2026-12-17 ветка `openchamber/phase-7-hermes-fixes` несла
  исправления `5d0a482` (промежуточный `3f43632` заменён после gitleaks-фикса);
  PR [#113](https://github.com/akrhin/mcprig/pull/113) → `dev` **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only; см.
  [0010](0010-phase-7-hermes-fixes.md)). После PR #113 в `dev` влиты PR #114
  (`532319b`, docs-only), PR #115 (`089e9e8`, стабилизация ворот/тестов) и
  PR #116 (`90593a9`, head `8884fa2`, финальная синхронизация HDAE и ниты;
  CI PR #116 — 16/16 checks `pass`, push-прогон `50211028254` success, 12/12
  jobs); продуктовый код не менялся с `5d0a482` (см.
  [0011](0011-phase-7-stability.md)). Актуальный HEAD `dev` проверяй через
  `git rev-parse HEAD` и `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
- **План:** фаза 7 плана исправления аудита 2026-12-15 (приёмка и закрытие
  всех долгов 0.9.5, включая Docker-проверку, fuzz/soak, C5/C6 и SEC-04);
  долги `docs/en|ru/versioning.md` «Open since 0.9.5» закрываются этой фазой
  (после F-4 `versioning.md` версионно-нейтрален).
- **Приёмка Гермесом:** первая приёмка 2026-12-17 — FAIL (F-1..F-5, пробелы
  §7), исправления — `5d0a482` (промежуточный `3f43632` заменён после
  gitleaks-фикса), [0010](0010-phase-7-hermes-fixes.md) и
  [C10](../checkpoints/C10-phase-7-hermes-fixes.md). Повторная независимая
  приёмка Гермесом обязательна до релиза; Гермес обязан прогнать субагентов
  (explorer/validator/paladin/arbiter/proctor/documenter-live;
  fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence), при недоступности
  провайдера (429) — явно сообщить, PASS без §3 не выдавать; после передачи
  промта — стоп до вердикта; отчёт Гермеса и замечания P1/P2/P3 — после его
  приёмки. Промт —
  [`docs/checkpoints/C9-hermes-acceptance-prompt.md`](../checkpoints/C9-hermes-acceptance-prompt.md).
  Релиз и тег не выпускались; релиз (тег, публикация, `master`) до вердикта
  PASS Гермеса не выпускается.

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
   override через `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL`; долги «Open since
   0.9.5» в `versioning.md` закрыты. После F-4 (`5d0a482`) `versioning.md`
   сделан версионно-нейтральным (без `v0.9.5`, см. 0010).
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
     `TestSandboxCallTimeout` ждёт 5 с (после F-3 в `5d0a482` — фикстура
     12 с/порог 8 с, см. 0010); `reload_test.go` допускает только ожидаемый
     отказ после смены `command`.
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

## Остаточные не-блокирующие наблюдения proctor

Пробелы, записанные в первой приёмке 2026-12-17, закрыты в `5d0a482`
(промежуточный `3f43632` заменён после gitleaks-фикса; долги §7, см.
[0010](0010-phase-7-hermes-fixes.md) и
[C10](../checkpoints/C10-phase-7-hermes-fixes.md)):

- исполняющие кейсы замыканий `parseCommand` и субпроцессы — `cmd/mcprig/parsecommand_exec_test.go`
  (`TestParseCommandClosuresExecute`, `TestParseCommandSubprocessServeStdioPanel`);
- смена дня суточного бюджета `queries-*.jsonl` — `internal/stats/queries_day_test.go`;
- парсинг digest и fallback «digest unavailable» —
  `scripts/lib/release-digests.sh`, `scripts/tests/release-digests-test.sh`
  (офлайн stub `docker`), inline-fallback `.github/workflows/release.yml`
  для старых тегов;
- soak baseline: `scripts/soak.sh` содержит `search_tools`, проверку роста
  `queries-*.jsonl` и settle (15 с: `search_tools` count=930, queries
  35 729→156 633, failures=0, errors `[]`, leaks `[]`);
- `safelog`-права/тесты расширены: manager api env/CSRF/panic/OpenBao,
  oauth, downstream, httplisten, skills, cmd logs, LOW-1/LOW-2.

Остаточные риски (не блокеры) после PR #117 (`fba3f4c`): inline fallback
workflow для старых тегов не тестирован напрямую; несколько `safelog`-веток
без прямых тестов. Ручной негативный рост `queries` и OpenBao-only
`DELETE /api/env` при патологическом эхе значения в ошибке OpenBao (LOW
Paladin/Proctor) закрыты в PR #117 (`c97cf95`/`fba3f4c`, 2026-12-18):
`scripts/tests/soak-test.sh` (normal/no-search/no-growth в воротах) и
pre-delete scrub с `internal/manager/secrets_delete_echo_test.go` (см.
[0012](0012-phase-7-kimi-fixes.md), [C12](../checkpoints/C12-phase-7-kimi-fixes.md)).

## Финальные локальные ворота и ревью

Прогоны 2026-12-17 на `879e4e2342fee7919d1ed0c15c26c53e6ed3dad0`, PR/CI —
на `d4ceb07` (логи — во внешнем каталоге фазы (вне репозитория); полная
таблица — в [C9](../checkpoints/C9-phase-7-acceptance.md)):

- **Документационные ворота:** `bash scripts/docs-check.sh` rc0 (anchors 35);
  `bash scripts/release-docs-check.sh v0.9.5` rc0;
  `bash scripts/tests/version-pins-test.sh` rc0 (`PASS`);
  `bash scripts/tests/release-docs-check-test.sh` rc0 (`PASS`);
  `openspec validate --all` rc0 (`20 passed, 0 failed`);
  `node scripts/codemap.mjs changes --root ./` — `No changes detected.`;
  `git diff --check` rc0.
- **`make ci`:** rc0 — `golangci-lint v2.15.0` `0 issues.`,
  `gitleaks v8.30.1` (1026 commits) `no leaks found`, `GATE OK`,
  `CI LOCAL OK`.
- **`bash scripts/gate.sh --full` ×3:** все три rc0 (`GATE OK (full)`,
  01:47:10–02:17:08 MSK): `go test` 18 пакетов ok (`-race -count=1 -p 1`),
  `sandbox-e2e` 15/15 PASS, `panel.cjs` 40/40 (skipped 0, failed 0, Y4),
  `gui-phase4.cjs` 18/18 (failed 0, O3), `contract-e2e` с `E2E_AUTH=1` —
  15 PASS, deploy-matrix 23/23 (`DEPLOY MATRIX OK`), Docker
  `mcprig:ci-slim`/`mcprig:ci-full` + `IMAGE SMOKE OK`; образы после
  прогона удалены. Отдельный `contract-e2e-standalone-879.log` — 15 PASS
  rc0.
- **Fuzz/soak:** fuzz 4 цели PASS (`FuzzConfigLoad` 7/7 сидов, 807 execs;
  `FuzzSearchQuery` 10/10, 7298; `FuzzOAuthStoreLoad` 8/8, 755;
  `FuzzCallbackQuery` 5/5, 8899), мутации fuzz-целей FAIL. Soak smoke:
  `SOAK OK: duration=12.53s workers=4 requests=10335 rps=824.8 failures=0
  error_rate=0.0` (p50=4.91, p95=21.09, p99=34.43, max=119.98 ms; rss
  82.7→86.46 MB; fds 46→46; threads 39→40; goroutines 13→13; `verdict:
  OK`); негативный порог `SOAK_MAX_*` — rc1 (`LEAK: fd +0 > порога -1`).
- **Установка на хост и сценарий:** бинарник из `879e4e2`
  (`0.9.6-pre.879e4e2`, sha256 `cd30b5da3d6e…cc049c`, 21 614 752 байта,
  go1.27.5, `vcs.modified=false`), бэкап
  `~/.local/bin/mcprig.bak-dev-pre-phase7-20261217` (sha256 `61e69a8a…`,
  версия `dev`), атомарная установка `mcprig.new`+`mv -f`,
  `systemctl --user restart mcprig.service` rc0 (active, MainPID 3131080,
  NRestarts=0, порты 9088/9101/9102), `/healthz` 200
  `{"sets":2,"status":"ok"}`, `mcprig doctor` rc0 `итог: 0 проблем`, журнал
  без ERROR/WARN, контрольные суммы `env`/`seed.json`/`registry.json`/
  systemd-юнитов не изменились. Сценарий на изолированной панели `:9130`:
  набор `scenario`, ключи (2, id `835dbbc043c3`), start/stop/start, MCP
  без ключа 401, `initialize` version `0.9.6-pre.879e4e2` protocol
  `2025-06-18`, `tools/list` 10 мета-тулов, `list_commands`/`invoke echo`,
  reload `reloaded:true restartNeeded:[] generation:1 applied:[]`, скиллы
  create/update/delete и MCP `skills/list`, TLS-панель `:9133` (HTTP/2
  200), stub AS `:9132` — `redirect_uri=https://127.0.0.1:9133/oauth/callback`,
  DCR `authorization_code`/`refresh_token`, callback 400 на неизвестный
  state и `access_denied`; живой обмен кода/refresh через реального
  провайдера не проверялся (внешний стенд отсутствует; в исходниках
  `TestOAuthFlowAgainstFakeAS` PASS rc0). GUI на установленном бинаре:
  `panel.cjs` 40/0/0, `gui-phase4.cjs` 18/0; скриншоты EN 1280, RU 390,
  `/login` RU light 1280 — h1=1, overflow=false, ошибок нет.
- **Ревью и внешние ворота:** arbiter — PASS (3 раунда, 0 блокеров;
  `go vet` linux/darwin/windows rc0, gofmt чисто); paladin — PASS
  статически (2 раунда, LOW закрыты); proctor — PASS (наблюдения
  записаны); documenter-live — F1–F8 и R1–R3 закрыты; validator — PASS.
  **PR:** [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` — MERGED
  2026-12-17T01:17:10Z: merge-коммит
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e` (HEAD базы), head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; описание EN+RU (закрытые
  долги, Docker build+smoke, ворота, установка, ревью, SEC-04 `human-set`,
  приёмка Гермесом до релиза). **GitHub CI на `3be0349`:** все 16 проверок
  `pass` — 12 jobs `ci.yml` + CodeQL `analyze (go)` +
  `analyze (javascript-typescript)` + aggregate + `review`
  (`dependency-review`). Исторически на `d4ceb07` те же 16 проверок прошли
  (12 jobs `ci.yml`, run `49940796293`: `verify` 8m20s, `macos` 8m46s
  после rerun, `windows` 5m10s, `lint` 51s, `vuln` 42s, `secrets` 46s,
  `docs` 51s, `web` 6s, `acceptance` 2m32s, `sandbox-e2e` 1m0s,
  `contract-e2e` 1m43s, `docker` 1m9s; CodeQL run `49940796332`;
  `dependency-review` run `49940796303`). `dependabot-automerge` в
  PR-проверках отсутствует: workflow с `if: github.actor ==
  'dependabot[bot]' …` для обычного PR не запускается. Первая попытка
  `macos` (job `153928001268`) была cancelled через 15m1s из-за
  инфраструктуры GitHub (annotation `The job was not acquired by Runner of
  type hosted even after multiple attempts`, notice о capacity constraints
  macOS arm64), не из-за кода; после `gh run rerun 49940796293 --failed`
  `macos` прошёл success за 8m46s (job `153936538802`). На merge-коммите
  `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не триггерился
  на push в `dev`; это исправлено `.github/workflows/ci.yml`
  (`on.push.branches: [master, dev]`, F-1).
  **Приёмка Гермеса 2026-12-17:** FAIL (F-1..F-5, пробелы §7);
  исправления — код-коммит `5d0a482` (промежуточный `3f43632` заменён после
  gitleaks-фикса); PR [#113](https://github.com/akrhin/mcprig/pull/113)
  `openchamber/phase-7-hermes-fixes` → `dev` **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only). CI на
  `5d0a482` (run `50166597591`): attempt 1 — 11 из 12 jobs `ci.yml` success
  (`verify`, `lint`, `vuln`, `secrets`, `docs`, `web`, `acceptance`,
  `sandbox-e2e`, `contract-e2e`, `docker`, `windows`), `macos` (job
  `154703334903`) отменён 2026-12-17T22:08:17Z после 15 мин без назначенного
  раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
  `dependency-review` (`50166597539`) success; `gh run rerun 50166597591
  --failed` → attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. CI PR #113 на `0a91117` — 16/16 checks
  `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). После мержа
  push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs. Код/тесты на `5d0a482`; `0a91117` —
  docs-only коммит поверх `5d0a482`, дерево кода не меняет. Промежуточный кандидат
  `0.9.6-pre.3f43632` установлен с бэкапом и прошёл сценарий; новый кандидат
  `0.9.6-pre.5d0a482` (sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`) пересобран из чистого `5d0a482`. Ворота на
  committed `5d0a482` (`validator-5d0a482-logs/`, `summary.txt`) и установка
  на хост (`validator-5d0a482-install/`) выполнены (PASS): `make ci` rc0
  (824 с; `golangci-lint v2.15.0` `0 issues.`, `gitleaks v8.30.1` по
  истории 1029 commits ~41.61 MB `no leaks found`, `GATE OK`, `CI LOCAL
  OK`); `gate.sh --full` ×3 rc0 (780/599/528 с; `GATE OK (full)`,
  `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0 включая Z4 768 RU dark/light
  768/768, `sandbox-e2e` 15 PASS, `contract-e2e` `E2E_AUTH=1` PASS,
  deploy-matrix 23/0 `DEPLOY MATRIX OK`, Docker `slim`/`full` `IMAGE SMOKE
  OK`); отдельные ворота rc0 (docs-check anchors 35, release-docs-check
  v0.9.5, version-pins, release-docs-check-test, release-digests, openspec
  `20 passed, 0 failed`, git diff --check, sandbox-e2e 20 с, standalone
  contract-e2e, fuzz ×4: `FuzzConfigLoad` 19448 execs 6.027 с,
  `FuzzSearchQuery` 17001 6.067 с, `FuzzOAuthStoreLoad` 7770 6.040 с,
  `FuzzCallbackQuery` 34409 6.049 с, дифф артефактов пуст, soak 15 с/4
  workers `SOAK OK: duration=15.71s workers=4 requests=31304 rps=1992.0
  failures=0`, `search_tools` 1480/0, queries growth 199893, errors/leaks
  `[]`), final-checks rc0 (gofmt 21 go-файл пусто, git status clean,
  `bash -n` 5 скриптов, YAML ci/release, процессов нет), docker cleanup
  rc0 (образы удалены, контейнеров нет); уборка валидатора: temp каталоги/
  процессы отсутствуют, порты 9130–9189/21900–21999 свободны (только
  предсуществующий xerj на 9200–9202). Установка атомарная (`install -m
  755 ... && mv -f`), рестарт 01:46:55–01:46:58, active (MainPID 3514541),
  `mcprig --version` = `0.9.6-pre.5d0a482`, doctor rc0 `0 проблем` (main
  9101/ha 9102, healthz 200), `/healthz` `{"sets":2,"status":"ok"}`, status
  rc0 ok 2 набора, 9101/9102 → 200, ss 9088/9101/9102 pid
  3514541/3514555/3514556, journal с 01:46:55 без WARN/ERROR/panic/fatal;
  новый бэкап текущего `3f43632`:
  `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
  (`mcprig` sha256 `af9a87c9…d6dc`, `registry.json`, `env.json`,
  `config-env`, `seed.json`, `mcprig.service.cat.txt`,
  `systemd-user/mcprig.service`,
  `systemd-user/mcprig.service.d/override.conf`/`proxy.conf`); старый бэкап
  `20261218-001500-accept-0.9.6-pre.3f43632/` (879e4e2, sha256
  `cd30b5da…cc049c`) не тронут. Сценарий на установленном бинаре: `panel.cjs`
  rc0 40/0/0 (12 DAP-шагов; журнал запуск/остановка/перезапуск alpha, reload
  generation 1–4); `gui-phase4.cjs` rc0 19/0, Z4 768 RU dark/light 768/768;
  proxy-only `:9391`: GET /login 404, POST /login 405, POST /api/login 404,
  GET /api/state без заголовка 401 `{"error":"нужна авторизация","login":true}`,
  с `x-mcp-proxy-secret` + `X-Forwarded-User` 200; изолированные процессы
  убиты, temp data dirs удалены, 9390/9391 свободны, живой сервис
  active/healthz ok. Codemap: на кодовом head `5d0a482` `node
  scripts/codemap.mjs changes --root ./` показал 12 изменённых файлов — это
  не дефект `5d0a482`: полный `codemap update` не был закоммичен в кодовом
  head; в docs-only коммите `0a91117` карты обновлены, на `dev` `a9935f3`
  `changes` чист (`No changes detected.`). Gitleaks: CI на промежуточном `3f43632` падал на `secrets`
  (2 тестовых литерала); в `5d0a482` `gitleaks dir` rc0 и `bash
  scripts/ci-local.sh secrets` по истории (1029 commits) rc0, no leaks.
  Подробности, ворота и ревью исправлений — в
  [0010](0010-phase-7-hermes-fixes.md) и
  [C10](../checkpoints/C10-phase-7-hermes-fixes.md):
  arbiter PASS (0 blocker/major, 6 minor исправлены), paladin PASS (2 LOW
  исправлены, повторная проверка PASS; остаточный LOW — `DELETE /api/env`
  для OpenBao-only при патологическом эхе), proctor PASS (0 блокеров,
  остаточные Low записаны), validator PASS; повторное ревью documenter-live —
  PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания); первое ревью — FAIL (история).
  PR #117 (`fba3f4c`, head `c97cf95`, base `90593a9`) влит
  2026-12-18T11:25:34Z: CI PR #117 — 16/16 checks `pass` (`ci.yml` run
  `50279495260`), push-прогон `ci.yml` на `dev` `fba3f4c` — `50285418582`
  success (12/12 jobs), `make ci` на `fba3f4c` — PASS; Kimi validator на
  дереве `c97cf95`: `make ci` rc0 (501 с), `gate.sh --full` rc0 (614 с;
  `panel.cjs` 40/40, `gui-phase4.cjs` 21/21, `sandbox-e2e` 15/15,
  `contract-e2e` `E2E_AUTH=1`, deploy 23/0, Docker `IMAGE SMOKE OK`), focused
  `-race` rc0, `soak-test.sh` rc0, мутация `FuzzCallbackQuery` no-op — FAIL,
  arbiter re-review — код/тесты закрыты, замечания по документации
  исправлены; все находки Kimi закрыты. Установлен `0.9.6-pre.fba3f4c` с
  бэкапами (см. [0012](0012-phase-7-kimi-fixes.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md)).
  **Ожидает:** повторная приёмка Kimi/Гермесом по
  [C9-hermes-acceptance-prompt.md](../checkpoints/C9-hermes-acceptance-prompt.md)
  — промт передаёт владелец; после передачи — стоп до вердикта; вердикт
  после повтора ещё не получен; PASS обязателен до релиза; отчёт/замечания
  P1/P2/P3 — после приёмки. Релиз/тег/публикация не выпускались и до
  вердикта PASS не выпускаются; CodeQL alert #173 остаётся open на
  `master@1c12531` до PR `dev` → `master`.
