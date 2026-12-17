# 0009 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

- **Дата:** 2026-12-17
- **Статус:** код фазы 7 закоммичен в ветку `openchamber/phase-7-acceptance`
  (`8ff17db`, база `dev` `b4a85c2` — merge PR
  [#111](https://github.com/akrhin/mcprig/pull/111), фаза 6 влита); финальный
  коммит `879e4e2` — docs EN+RU/HDAE, фикс durability-теста (ready-handshake,
  единственный `Wait`, SIGHUP через `signal.Notify`), удаление неиспользуемых
  CLI-обёрток `runLogs`/`runStdio`, codemap, комментарий CI; документы —
  `d4ceb07` и финальный docs-only коммит поверх него. PR
  [#112](https://github.com/akrhin/mcprig/pull/112) ветки
  `openchamber/phase-7-acceptance` → `dev` открыт (OPEN,
  `mergeable=MERGEABLE`), не смержен; GitHub CI на `d4ceb07` — все 16
  PR-проверок зелёные (12 jobs `ci.yml`, CodeQL `analyze (go)` +
  `analyze (javascript-typescript)` + aggregate, `review` /
  `dependency-review`; `macos` прошёл после rerun из-за инфраструктуры
  GitHub, не из-за кода). Локальные ворота на `879e4e2` зелёные
  (`gate.sh --full` ×3 rc0, `make ci` rc0, docs-ворота, fuzz/soak smoke,
  Docker smoke); установленная сборка `0.9.6-pre.879e4e2` собрана из
  `879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575976cc049c`,
  docs-only коммиты бинарь не меняют), поставлена на хост с бэкапом и прошла
  пользовательский сценарий; ревью: arbiter — PASS (0 блокеров), paladin —
  PASS статически (LOW закрыты), proctor — PASS, documenter-live — находки
  F1–F8 и R1–R3 закрыты, validator — PASS. **Ожидает:** приёмка Гермесом
  (владелец передаёт промт после готовности кандидата; после передачи — стоп
  до вердикта, PASS обязателен до релиза). Релиз не выпускался: тег,
  публикация и `master` не трогаются.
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
  → `dev` открыт (OPEN, `mergeable=MERGEABLE`), не смержен; финальный
  docs-only коммит поверх `d4ceb07` запускает тот же CI на HEAD PR после
  push.
- **План:** фаза 7 плана исправления аудита 2026-12-15 (приёмка и закрытие
  всех долгов 0.9.5, включая Docker-проверку, fuzz/soak, C5/C6 и SEC-04);
  долги `docs/en|ru/versioning.md` «Open since 0.9.5» закрываются этой фазой.
- **Приёмка Гермесом:** владелец передаёт самодостаточный промт Гермесу после
  готовности кандидата; независимая приёмка Гермесом обязательна до релиза;
  после передачи промта — стоп до вердикта; отчёт Гермеса и замечания
  P1/P2/P3 — после его приёмки. Промт —
  [`docs/checkpoints/C9-hermes-acceptance-prompt.md`](../checkpoints/C9-hermes-acceptance-prompt.md).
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

## Остаточные не-блокирующие наблюдения proctor

Известные пробелы, не являющиеся долгами и не блокирующие приёмку:

- исполняющие кейсы замыканий `parseCommand` не проверены — тест покрывает
  только разбор и `run != nil`;
- смена дня суточного бюджета `queries-*.jsonl` не покрыта тестом;
- нет unit-теста парсинга digest и fallback «digest unavailable» в
  `release.sh`/`release.yml`;
- baseline soak на очень короткой длительности и в нагрузке отсутствует
  `search_tools`;
- остальные `safelog`-сайты покрыты выборочно.

## Финальные локальные ворота и ревью

Прогоны 2026-12-17 на `879e4e2342fee7919d1ed0c15c26c53e6ed3dad0`, PR/CI — на
`d4ceb07` (логи — во внешнем каталоге фазы (вне репозитория); полная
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
  `openchamber/phase-7-acceptance` → `dev`, OPEN, `mergeable=MERGEABLE`, не
  смержен; описание EN+RU (закрытые долги, Docker build+smoke, ворота,
  установка, ревью, SEC-04 `human-set`, приёмка Гермесом до релиза).
  **GitHub CI на `d4ceb07`:** все 16 PR-проверок зелёные — 12 jobs
  `ci.yml` (`verify` 8m20s, `macos` 8m46s после rerun, `windows` 5m10s,
  `lint` 51s, `vuln` 42s, `secrets` 46s, `docs` 51s, `web` 6s,
  `acceptance` 2m32s, `sandbox-e2e` 1m0s, `contract-e2e` 1m43s, `docker`
  1m9s; run `49940796293`); CodeQL `analyze (go)` 8m54s +
  `analyze (javascript-typescript)` 59s + aggregate (run `49940796332`);
  `review` (`dependency-review`) 8s (run `49940796303`).
  `dependabot-automerge` в PR-проверках отсутствует: workflow с
  `if: github.actor == 'dependabot[bot]' …` для обычного PR не запускается.
  Первая попытка `macos` (job `153928001268`) была cancelled через 15m1s
  из-за инфраструктуры GitHub (annotation `The job was not acquired by
  Runner of type hosted even after multiple attempts`, notice о capacity
  constraints macOS arm64), не из-за кода; после
  `gh run rerun 49940796293 --failed` `macos` прошёл success за 8m46s (job
  `153936538802`), остальные jobs — success. Финальный docs-only коммит
  поверх `d4ceb07` запускает тот же CI на HEAD PR после push (ожидается
  зелёный; проверяется оркестратором).
  **Ожидает:** приёмка Гермесом по
  [C9-hermes-acceptance-prompt.md](../checkpoints/C9-hermes-acceptance-prompt.md)
  — промт передаёт владелец; после передачи — стоп до вердикта; PASS
  обязателен до релиза; отчёт/замечания P1/P2/P3 — после приёмки.
  Релиз/тег/публикация не выпускались и до вердикта PASS не выпускаются.
