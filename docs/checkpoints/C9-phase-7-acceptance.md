# C9 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

- **Дата:** 2026-12-17
- **Этап:** фаза 7 плана исправления аудита 2026-12-15 — приёмка кандидата,
  закрытие всех долгов 0.9.5, Docker-проверка, fuzz/soak, C5/C6 и SEC-04
- **Ветка:** `openchamber/phase-7-acceptance`, база `dev` `b4a85c2` (merge PR
  [#111](https://github.com/akrhin/mcprig/pull/111) из фазы 6; PR #111 влит,
  пункт «мерж PR #111» закрыт). Код-коммит фазы 7 — `8ff17db`
  (`fix(phase-7): закрыть все долги, Docker-сборку и приёмку`); финальный
  коммит — `879e4e2` (docs EN+RU/HDAE, фикс durability-теста: ready-handshake,
  единственный `Wait`, SIGHUP через `signal.Notify`; удаление неиспользуемых
  CLI-обёрток `runLogs`/`runStdio`; codemap; комментарий CI); документы —
  `d4ceb07` и финальный docs-only коммит поверх него. PR
  [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance`
  → `dev` открыт (OPEN, `mergeable=MERGEABLE`), не смержен; финальный
  docs-only коммит поверх `d4ceb07` запускает тот же CI на HEAD PR после
  push. `master`, тег и релиз не трогались; релиз не выпускался.
- **Статус:** правки фазы 7 и коммиты `8ff17db` + `879e4e2` в ветке;
  документация, HDAE-записи и промт Гермесу обновлены. Локальные ворота на
  `879e4e2` зелёные (`gate.sh --full` ×3 rc0, `make ci` rc0, docs-ворота,
  fuzz/soak smoke, Docker smoke), кандидат `0.9.6-pre.879e4e2` собран из
  `879e4e2` и установлен на хост с бэкапом, прошёл пользовательский сценарий;
  ревью: arbiter — PASS (0 блокеров), paladin — PASS статически (LOW
  закрыты), proctor — PASS (наблюдения записаны), documenter-live — находки
  F1–F8 и R1–R3 закрыты, validator — PASS. PR
  [#112](https://github.com/akrhin/mcprig/pull/112) открыт (OPEN,
  `MERGEABLE`, не смержен), GitHub CI на `d4ceb07` — 16/16 PR-проверок
  зелёные (`macos` — pass после rerun из-за инфраструктуры GitHub).
  **Ожидает:** приёмка Гермесом (промт передаёт владелец; после передачи —
  стоп до вердикта; PASS обязателен до релиза) — раздел «Доказательства».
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

Правки фазы 7 внесены в ветку `openchamber/phase-7-acceptance` (код-коммиты
`8ff17db` и `879e4e2`: docs EN+RU/HDAE, фикс durability-теста, удаление
неиспользуемых `runLogs`/`runStdio`, codemap, комментарий CI; документы —
`d4ceb07` и финальный docs-only коммит поверх него) по областям
(подробности и провенанс — в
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

Прогоны 2026-12-17 на `879e4e2342fee7919d1ed0c15c26c53e6ed3dad0`, PR/CI — на
`d4ceb07`; логи — во внешнем каталоге фазы (вне репозитория), команды
воспроизводимы.

| Команда / проверка | rc | Итог |
|---|---|---|
| `bash scripts/docs-check.sh` | 0 | `links resolve`, `no personal paths`, `no orphans`, `language parity`, `anchors (35)`, `doc freshness (code-derived facts)` — все ok |
| `bash scripts/release-docs-check.sh v0.9.5` | 0 | `release docs check passed` (шапка changelog, пины, архивы, SECURITY `0.9.x`, `mcprig_0.9.5_linux_amd64.tar.gz`) |
| `bash scripts/tests/version-pins-test.sh` | 0 | `version-pins test: PASS` |
| `bash scripts/tests/release-docs-check-test.sh` | 0 | `release-docs-check test: PASS` |
| `openspec validate --all` | 0 | `Totals: 20 passed, 0 failed (20 items)` |
| `node scripts/codemap.mjs changes --root ./` | 0 | `No changes detected.` |
| `git diff --check` | 0 | замечаний нет |
| `make ci` | 0 | `golangci-lint v2.15.0` — `0 issues.`; `gitleaks v8.30.1` (1026 commits) — `no leaks found`; `GATE OK`; `CI LOCAL OK` |
| `bash scripts/gate.sh --full` (3×, Y4 40/40) | 0 / 0 / 0 | три прогона 01:47:10–02:17:08 MSK, каждый `GATE OK (full)`: `go test` 18 пакетов ok (`-race -count=1 -p 1`), `sandbox-e2e` 15/15 PASS, `panel.cjs` `total 40, skipped 0, failed 0`, `gui-phase4.cjs` `total 18, failed 0` (включая O3), `contract-e2e` с `E2E_AUTH=1` — 15 PASS, deploy-matrix 23 ok, Docker `mcprig:ci-slim` + `mcprig:ci-full` + `IMAGE SMOKE OK`; docs-check anchors 35, version-pins/release-docs-check tests PASS; образы после прогона удалены (`Untagged: mcprig:ci-full`, `mcprig:ci-slim`) |
| `scripts/contract-e2e.sh` (`E2E_AUTH=1`) | 0 | отдельный прогон `contract-e2e-standalone-879.log`: 15 PASS, `PASS ok github.com/akrhin/mcprig/e2e 0.252s`; в воротах — строка `--- PASS: TestContract` |
| `scripts/sandbox-e2e.sh` (15 PASS) | 0 | 15 PASS без SKIP, `ИТОГ: все проверки прошли` |
| deploy-matrix | 0 | `23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK` |
| fuzz / soak smoke | 0 | fuzz 4 цели PASS: `FuzzConfigLoad` 7/7 сидов, 807 execs; `FuzzSearchQuery` 10/10, 7298; `FuzzOAuthStoreLoad` 8/8, 755; `FuzzCallbackQuery` 5/5, 8899; мутации fuzz-целей падают (`fuzz-mutation-*.log`, FAIL). Soak: `SOAK OK: duration=12.53s workers=4 requests=10335 rps=824.8 failures=0 error_rate=0.0`; latency p50=4.91, p95=21.09, p99=34.43, max=119.98 ms; rss 82.7→86.46 MB, fds 46→46, threads 39→40, goroutines 13→13, `data_bytes` 313112→1063396, `verdict: OK` (`soak-report.json`). Негативный порог `SOAK_MAX_*` даёт rc1 (`LEAK: fd +0 > порога -1`, `soak: провал (rc=1)`) |
| установка кандидата на хост (`--version`/`doctor`/`/healthz`/порты) | 0 | собран из `879e4e2`: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.879e4e2"`; sha256 `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575967cc049c`, размер 21 614 752, `go version -m`: go1.27.5, `vcs.revision=879e4e2342fee7919d1ed0c15c26c53e6ed3dad0`, `vcs.modified=false`. Бэкап `~/.local/bin/mcprig.bak-dev-pre-phase7-20261217` (sha256 `61e69a8a…`, 31 239 573, версия `dev`); установка `mcprig.new` + `mv -f` (sha совпал, `.new` не остался), `mcprig --version` → `0.9.6-pre.879e4e2`. `systemctl --user restart mcprig.service` rc0: `active (running)`, MainPID 3131080, NRestarts=0, ActiveEnter 2026-12-17 02:29:21 MSK; процессы panel 3131080, main 3131119 (:9101), ha 3131120 (:9102), порты 9088/9101/9102. `/healthz` панели 200 `{"sets":2,"status":"ok"}`, healthz наборов main/ha `ok`; `mcprig doctor` rc0 `итог: 0 проблем`; журнал после рестарта без ERROR/WARN/`signal killed`; контрольные суммы `env`/`seed.json`/`registry.json`/systemd-юнитов совпали с исходными. Откат: `cp -p ~/.local/bin/mcprig.bak-dev-pre-phase7-20261217 ~/.local/bin/mcprig.new && mv -f ~/.local/bin/mcprig.new ~/.local/bin/mcprig && systemctl --user restart mcprig.service` |
| пользовательский сценарий на установленном бинаре | 0 | изолированная панель `:9130`, чистый data dir, `MCPRIG_AUTH=off`: `/healthz` 200, `GET /` 200 (79 744 байта), `/api/state` version `0.9.6-pre.879e4e2`; `POST /api/servers` 201; `POST /api/sets` `scenario` 201; ключ создан 200 (`835dbbc043c3`, всего 2); start 200 (pid 3148230); MCP без ключа 401; `initialize` `serverInfo.version` `0.9.6-pre.879e4e2`, protocol `2025-06-18`; `tools/list` 10 мета-тулов; `list_commands` `echo`/`fail`; `invoke echo` → `phase7-installed-acceptance`; reload 200 `reloaded:true restartNeeded:[] generation:1 applied:[]` (PID/порт сохранены, ключи и `echo` работают); stop 200 (`running:false`, порт закрыт); повторный start 200 (pid 3150573, `echo after-stop-start`, 2 ключа сохранены); Skills: embedded `mcprig-usage`, POST `acceptance-skill` 201 `reloaded:true saved:true` (`embedded:1 dir:1`), MCP `skills/list` 2 URI, PUT 200 `reloaded:true saved:true`, DELETE 200 `deleted:true reloaded:true saved:true`, обратно `dir:0`. OAuth/TLS на установленном бинаре: self-signed TLS `:9133` без `MCPRIG_PUBLIC_URL` — лог `scheme=https publicUrl=""`, https `/healthz` HTTP/2 200; stub AS `:9132`: `POST authorize` 202 `pending`, `redirect_uri=https%3A%2F%2F127.0.0.1%3A9133%2Foauth%2Fcallback`, DCR `redirect_uris: ["https://127.0.0.1:9133/oauth/callback"]`, `grant_types: authorization_code/refresh_token`; `/oauth/callback` с неизвестным state 400 «ссылка устарела или вход уже завершён — начните вход заново», `error=access_denied` 400 «авторизация отклонена: access_denied». **Живьём не проверено:** обмен кода, выдача/refresh токена, успешный вход через реального провайдера (внешний OAuth/Keycloak-стенд отсутствует, stub токены не выдаёт); в исходниках `go test ./internal/downstream -run TestOAuthFlowAgainstFakeAS -v -count=1` — PASS rc0 (flow+refresh против fake AS). GUI на установленном бинаре: `panel.cjs` `total 40 skipped 0 failed 0` rc0, `gui-phase4.cjs` `total 18 failed 0` rc0; скриншоты во внешнем каталоге фазы: `panel-en-1280.png` (EN dark, h1=1, overflow=false), `panel-ru-390.png` (RU dark 390, h1=1, overflow=false), `login-ru-light-1280.png` (`/login?lang=ru&theme=light` HTTP 200, h1=1, ссылки языка/темы на месте, ошибок нет). После сценария живой `mcprig.service` active (MainPID 3131080), `/healthz` `sets=2 ok`; временные процессы и каталоги убраны |
| PR и GitHub checks (16 checks, `macos`/`windows`/CodeQL) | — | PR [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance` → `dev` — OPEN, `mergeable=MERGEABLE`, не смержен; описание EN+RU (закрытые долги, Docker build+smoke, ворота, установка, ревью, SEC-04 `human-set`, приёмка Гермесом до релиза). На `d4ceb07` все 16 PR-проверок `pass` (`state success`): 12 jobs `ci.yml` — `verify` 8m20s, `macos` 8m46s (после rerun), `windows` 5m10s, `lint` 51s, `vuln` 42s, `secrets` 46s, `docs` 51s, `web` 6s, `acceptance` 2m32s, `sandbox-e2e` 1m0s, `contract-e2e` 1m43s, `docker` 1m9s (run `49940796293`); CodeQL `analyze (go)` 8m54s + `analyze (javascript-typescript)` 59s + aggregate (run `49940796332`); `review` (`dependency-review`) 8s (run `49940796303`). `dependabot-automerge` в PR-проверках отсутствует: workflow с `if: github.actor == 'dependabot[bot]' …` для обычного PR не запускается. Первая попытка `macos` (job `153928001268`) была cancelled через 15m1s из-за инфраструктуры GitHub (`The job was not acquired by Runner of type hosted even after multiple attempts`, notice о capacity constraints macOS arm64), не из-за кода; после `gh run rerun 49940796293 --failed` `macos` прошёл success за 8m46s (job `153936538802`), остальные jobs — success. Логи: `pr-checks-112-final.log`, `ci-watch-rerun.log`, `ci-macos-112.log` во внешнем каталоге фазы. Финальный docs-only коммит поверх `d4ceb07` запускает тот же CI на HEAD PR после push (ожидается зелёный; проверяется оркестратором) |
| ревью (arbiter/proctor/paladin/documenter) | — | **PASS**: arbiter — 3 раунда, 0 блокеров (1 minor исправлен в R2; `go vet` linux/darwin/windows rc0, gofmt чисто, `git diff --check` rc0); paladin — PASS статически, 2 раунда, LOW закрыты (soak env isolation, safelog, `authDonePage` CSP, fuzz guard order); proctor — PASS, non-blocking наблюдения записаны в 0009/C9; documenter-live — F1–F8 и R1–R3 закрыты; validator — PASS |
| приёмка Гермесом | — | **ожидает**: владелец передаёт промт `C9-hermes-acceptance-prompt.md` после готовности кандидата; после передачи — стоп до вердикта; PASS обязателен до релиза; отчёт Гермеса/замечания P1/P2/P3 и исправления — после его приёмки; релиз/тег/публикация не выпускались и до вердикта не выпускаются |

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

## Риски и открытые

- PR [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` — открыт (OPEN, `MERGEABLE`), не
  смержен; GitHub CI на `d4ceb07` — 16/16 PR-проверок зелёные (`macos` —
  pass после rerun из-за инфраструктуры GitHub). После push финального
  docs-only коммита тот же CI запускается на новом HEAD PR (ожидается
  зелёный; проверяется оркестратором).
- Приёмка Гермесом — ожидает передачи промта владельцем (после передачи —
  стоп до вердикта); PASS обязателен до релиза; отчёт Гермеса/замечания
  P1/P2/P3 и исправления — после его приёмки. Установка кандидата на хост
  (`0.9.6-pre.879e4e2`, собран из `879e4e2`, бэкап
  `~/.local/bin/mcprig.bak-dev-pre-phase7-20261217`) и пользовательский
  сценарий выполнены и записаны в «Доказательствах»; живой обмен OAuth-кода
  и refresh-токена через реального провайдера не проверялись — внешний
  OAuth/Keycloak-стенд отсутствует (в исходниках `TestOAuthFlowAgainstFakeAS`
  PASS).
- SEC-04: короткий `MCPRIG_PROXY_SECRET` теперь только предупреждает, защита
  от перебора — лимитер 10/мин; это решение владельца 2026-12-16, не дефект.
  Прокси обязан перезаписывать/срезать клиентский `x-mcp-proxy-secret` (иначе
  чужие попытки попадают в общую корзину адреса прокси) — отмечено в
  `docs/en|ru/panel.md`.
- Отчёты аудита 2026-12-15 остаются во внешнем каталоге фазы; в репозиторий
  они не копируются.
- `master`, тег `v0.9.5` и релиз не затрагивались; релиз не выпускался и до
  вердикта Гермеса не выпускается.
