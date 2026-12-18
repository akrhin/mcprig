# C9 — Фаза 7: приёмка кандидата, закрытие долгов, Docker и SEC-04

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
> [C13](C13-phase-7-kimi-fixes-2.md).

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
  `d4ceb07` и `3be0349` (docs-only). PR
  [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance`
  → `dev` MERGED 2026-12-17T01:17:10Z: merge-коммит
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e` (HEAD базы), head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` все 16 проверок
  `pass`, на merge-коммите `1b129ef` прогонов CI не было, потому что `ci.yml`
  тогда не триггерился на push в `dev` (исправлено: `on.push.branches:
  [master, dev]`, F-1). `master`, тег и релиз не трогались; релиз не
  выпускался.
- **Статус:** правки фазы 7 и коммиты `8ff17db` + `879e4e2` в ветке;
  документация, HDAE-записи и промт Гермесу обновлены. Локальные ворота на
  `879e4e2` зелёные (`gate.sh --full` ×3 rc0, `make ci` rc0, docs-ворота,
  fuzz/soak smoke, Docker smoke), кандидат `0.9.6-pre.879e4e2` собран из
  `879e4e2` и установлен на хост с бэкапом, прошёл пользовательский сценарий;
  ревью: arbiter — PASS (0 блокеров), paladin — PASS статически (LOW
  закрыты), proctor — PASS (наблюдения записаны), documenter-live — находки
  F1–F8 и R1–R3 закрыты, validator — PASS. PR
  [#112](https://github.com/akrhin/mcprig/pull/112) MERGED
  2026-12-17T01:17:10Z (merge `1b129ef`, head `3be0349`, base `b4a85c2`); на
  `3be0349` все 16 проверок `pass`, на merge-коммите `1b129ef` CI не было
  (`ci.yml` тогда не триггерился на push в `dev`, исправлено F-1:
  `on.push.branches: [master, dev]`). Приёмка Гермеса 2026-12-17 вернула
  FAIL (F-1..F-5, пробелы §7); все они закрыты код-коммитом `5d0a482`
  (`5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`) в ветке
  `openchamber/phase-7-hermes-fixes` (промежуточный `3f43632` заменён после
  gitleaks-фикса: 2 тестовых литерала заменены на `strings.Repeat("s",24)`/
  `strings.Repeat("z",24)`); PR
  [#113](https://github.com/akrhin/mcprig/pull/113) → `dev` **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only),
  подробности — [0010](../decisions/0010-phase-7-hermes-fixes.md)
  и [C10](C10-phase-7-hermes-fixes.md). После PR #113 в `dev` влиты PR #114
  (`532319b`, docs-only), PR #115 (`089e9e8`, стабилизация ворот/тестов) и
  PR #116 (`openchamber/phase-7-final-sync` → `dev`, MERGED
  2026-12-18T02:38:50Z, merge `90593a9`, head `8884fa2`, финальная
  синхронизация HDAE и ниты; CI PR #116 — 16/16 checks `pass`, `ci.yml` run
  `50209703965`, CodeQL `50209703922`, `dependency-review` `50209704012`,
  push-прогон `ci.yml` на `dev` `90593a9` — `50211028254` success, 12/12
  jobs); продуктовый код не менялся с `5d0a482` (см.
  [0011](../decisions/0011-phase-7-stability.md),
  [C11](C11-phase-7-stability.md)); установленный кандидат —
  `0.9.6-pre.5d0a482`. После этого PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge `fba3f4c`, head `c97cf95`, base `90593a9`)
  закрыл находки Kimi: продуктовый код — `5d0a482` + исправления в
  `internal/manager/{api,secrets,ui}.go` и `web/{app.js,app.css,win98.css}`;
  CI PR #117 — 16/16 checks `pass` (`ci.yml` run `50279495260`), push-прогон
  `ci.yml` на `dev` `fba3f4c` — `50285418582` success (12/12 jobs), `make ci`
  на `fba3f4c` — PASS; установленный кандидат — `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  revision `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, `vcs.modified=false`),
  бэкапы `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` и
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`
  (см. [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C12](C12-phase-7-kimi-fixes.md)). Актуальный HEAD `dev` проверяй через
  `git rev-parse HEAD` и `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
  **Ожидает:** повторная приёмка
  Kimi/Гермесом (обновлённый промт передаёт владелец; после передачи — стоп до
  вердикта; вердикт после повтора ещё не получен; PASS обязателен до релиза);
  установка кандидата `0.9.6-pre.fba3f4c` и ворота выполнены (PASS).
  Предыдущая фаза — [C8](C8-phase-6-docs-lean.md); решение —
  [0009](../decisions/0009-phase-7-acceptance.md).
- **Провенанс:** план фазы 7 и решение SEC-04 (2026-12-16) — `human-set`;
  формулировки, тесты, документация, промт Гермесу — `agent-proposed`;
  факты поведения — `fixed-by-test` / по коду и тестам.
- **Приёмка Гермесом:** первая приёмка 2026-12-17 вернула FAIL (F-1..F-5,
  пробелы §7), исправления — `5d0a482` (промежуточный `3f43632` заменён после
  gitleaks-фикса) и [0010](../decisions/0010-phase-7-hermes-fixes.md)/
  [C10](C10-phase-7-hermes-fixes.md); вторая приёмка независимая и обязательна
  до релиза. Промт —
  [C9-hermes-acceptance-prompt.md](C9-hermes-acceptance-prompt.md); релиз и
  тег не выпускались и до вердикта PASS Гермеса не выпускаются.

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
  ждёт 5 с (после F-3 в `5d0a482` — фикстура 12 с/порог 8 с, см. C10).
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
| PR и GitHub checks (16 checks, `macos`/`windows`/CodeQL) | — | PR [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance` → `dev` — MERGED 2026-12-17T01:17:10Z: merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e` (HEAD базы), head `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; описание EN+RU (закрытые долги, Docker build+smoke, ворота, установка, ревью, SEC-04 `human-set`, приёмка Гермесом до релиза). На `3be0349` все 16 проверок `pass` (`state success`): 12 jobs `ci.yml` — `verify`, `macos`, `windows`, `lint`, `vuln`, `secrets`, `docs`, `web`, `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`; CodeQL `analyze (go)` + `analyze (javascript-typescript)` + aggregate; `review` (`dependency-review`). Исторически на `d4ceb07` те же 16 проверок были `pass` (12 jobs `ci.yml`, run `49940796293`; CodeQL run `49940796332`; `dependency-review` run `49940796303`); первая попытка `macos` (job `153928001268`) была cancelled через 15m1s из-за инфраструктуры GitHub (`The job was not acquired by Runner of type hosted even after multiple attempts`), после `gh run rerun 49940796293 --failed` `macos` прошёл success за 8m46s (job `153936538802`). `dependabot-automerge` в PR-проверках отсутствует: workflow с `if: github.actor == 'dependabot[bot]' …` для обычного PR не запускается. На merge-коммите `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не триггерился на push в `dev`; это исправлено `.github/workflows/ci.yml` (`on.push.branches: [master, dev]`, F-1 в [0010](../decisions/0010-phase-7-hermes-fixes.md)). Логи: `pr-checks-112-final.log`, `ci-watch-rerun.log`, `ci-macos-112.log` во внешнем каталоге фазы |
| ревью (arbiter/proctor/paladin/documenter) | — | **PASS**: arbiter — 3 раунда, 0 блокеров (1 minor исправлен в R2; `go vet` linux/darwin/windows rc0, gofmt чисто, `git diff --check` rc0); paladin — PASS статически, 2 раунда, LOW закрыты (soak env isolation, safelog, `authDonePage` CSP, fuzz guard order); proctor — PASS, non-blocking наблюдения записаны в 0009/C9; documenter-live — F1–F8 и R1–R3 закрыты; validator — PASS. Ревью исправлений `5d0a482` (промежуточный `3f43632` заменён после gitleaks-фикса): arbiter PASS (0 blocker/major, 6 minor исправлены), paladin PASS (2 LOW исправлены, повторная проверка PASS; остаточный LOW — `DELETE /api/env` для OpenBao-only при патологическом эхе значения в ошибке OpenBao), proctor PASS (0 блокеров, остаточные Low записаны), validator PASS; повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания); первое ревью — FAIL (история) |
| приёмка Гермесом | — | **FAIL 2026-12-17** (находки F-1..F-5 и пробелы §7); исправления — код-коммит `5d0a482` в ветке `openchamber/phase-7-hermes-fixes` (промежуточный `3f43632` заменён после gitleaks-фикса); PR [#113](https://github.com/akrhin/mcprig/pull/113) → `dev` **MERGED** 2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only), [0010](../decisions/0010-phase-7-hermes-fixes.md) и [C10](C10-phase-7-hermes-fixes.md). CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review` `50183552526`); push-прогон `ci.yml` на `dev` `a9935f3` — `50186291774` success, 12/12 jobs. **Повторная приёмка Гермесом — ожидает** обновлённого промта `C9-hermes-acceptance-prompt.md`; после передачи — стоп до вердикта; PASS обязателен до релиза; отчёт/замечания P1/P2/P3 — после приёмки; релиз/тег/публикация не выпускались и до вердикта не выпускаются |

## Приёмка Гермеса 2026-12-17 и исправления в `5d0a482`

Независимая приёмка Гермеса 2026-12-17 вернула FAIL и зафиксировала F-1..F-5
и пробелы §7 (исторический вердикт не переписывается). Исправления внесены в
ветку `openchamber/phase-7-hermes-fixes` от `dev` `1b129ef`; промежуточный
`3f43632` заменён после gitleaks-фикса (в `5d0a482` 2 тестовых литерала
заменены на `strings.Repeat("s",24)`/`strings.Repeat("z",24)`,
`internal/mcpserver/skills_log_phase7_test.go:33`,
`internal/manager/phase7_safelog_sites_test.go:145`):

- **F-1 (P1):** `.github/workflows/ci.yml` — `on.push.branches: [master, dev]`,
  merge-коммиты `dev` проверяются CI (PR #112 смержен в `1b129ef`, на
  `1b129ef` CI не запускался, на head `3be0349` — 16/16).
- **F-2 (P2):** `internal/manager/api.go:653,679` — проверка метода до
  `loginEnabled()`; proxy-only `GET /login` 404 с локализованной HTML-страницей
  и CSP, `POST`/`PUT /login` 405; тесты `auth_off_proxy_test.go`.
- **F-3 (P2):** `sandbox_timeout_test.go` — фикстура 12 с/порог 8 с,
  стабильность (внешний каталог `phase7-evidence/`, вне репозитория):
  `phase7-evidence/f3-seq.log` 10/10 PASS,
  `f3-par-1..4.log` ×3 PASS (`.rc` 0), `sandbox-timeout-race10.log` 10/10
  PASS; mutation FAIL `вызов не оборван по timeoutSec`
  (`sandbox-timeout-mutation.log`, `TestSandboxCallTimeout (14.25s)`, rc1) →
  PASS `sleep call elapsed 1.119059998s (limit 8s)`, rc0
  (`sandbox-timeout-restored.log`); F-2 mutation: `f2-method-mutation.log`
  FAIL (404 vs 405), `f2-method-restored.log` PASS; shutdown:
  `shutdown-mutation.log`, `shutdown-20x.log` 20/20 PASS,
  `shutdown-load1..4.log/.rc` rc0; gitleaks: `gitleaks-dir.log/.json`,
  `gitleaks-history-5d0a482.log` (1029 commits, no leaks).
- **F-4 (P3):** `docs/en|ru/versioning.md` версионно-нейтральны (без
  `v0.9.5`, паритет 18 249/18 266 символа, 10/10 заголовков).
- **F-5 (P2):** `web/index.html` `.table-scroll` + `web/app.css` `overflow-x:
  auto`; GUI Z4 768 RU dark/light; счётчики 19 в `scripts/acceptance/README.md`,
  `docs/en|ru/dev/development.md`, `ci.yml`, `codemap.md`.
- **Долги §7:** `release-digests.sh` + офлайн-тест и `gate.sh`; fallback
  `release.yml` для старых тегов; `queries_day_test.go`;
  `parsecommand_exec_test.go` (замыкания и субпроцессы serve/stdio/panel);
  soak `search_tools`/queries growth/settle; safelog-права и LOW-1/LOW-2;
  стабилизация `shutdown_test.go` (2 с/3 с, ретрай `EADDRINUSE`) с mutation
  FAIL; GUI O3 mutation FAIL/PASS.

Промежуточный кандидат `0.9.6-pre.3f43632` (sha256
`af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`, commit
`3f43632`, go1.27.5, `vcs.modified=false`) был установлен атомарно поверх
`0.9.6-pre.879e4e2` с бэкапом
`~/.local/state/mcprig/backups/20261218-001500-accept-0.9.6-pre.3f43632/` и
прошёл сценарий (`panel.cjs` 40/40, `gui-phase4.cjs` 19/19, proxy-only
`GET /login` 404, `POST /login` 405, `POST /api/login` 404, `GET /api/state`
401/200); бэкап сохраняется. Новый кандидат `0.9.6-pre.5d0a482` (sha256
`3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
`vcs.modified=false`) пересобран из чистого `5d0a482`. Полные ворота на
committed `5d0a482` и установка на хост выполнены (PASS; внешние каталоги
`validator-5d0a482-logs/` и `validator-5d0a482-install/`): `make ci` rc0
(824 с; `golangci-lint v2.15.0` `0 issues.`, `gitleaks v8.30.1` по истории
1029 commits ~41.61 MB `no leaks found`, `GATE OK`, `CI LOCAL OK`);
`gate.sh --full` ×3 rc0 (780/599/528 с; каждый `GATE OK (full)`, `panel.cjs`
40/0/0, `gui-phase4.cjs` 19/0 включая Z4 768 RU dark/light 768/768,
`sandbox-e2e` 15 PASS, `contract-e2e` `E2E_AUTH=1` PASS, deploy-matrix 23/0
`DEPLOY MATRIX OK`, Docker `slim`/`full` `IMAGE SMOKE OK`); отдельные
ворота rc0 (docs-check anchors 35, release-docs-check v0.9.5, version-pins,
release-docs-check-test, release-digests, openspec `20 passed, 0 failed`,
git diff --check, sandbox-e2e 20 с, standalone contract-e2e, fuzz ×4
`FuzzConfigLoad` 19448 execs/6.027 с, `FuzzSearchQuery` 17001/6.067 с,
`FuzzOAuthStoreLoad` 7770/6.040 с, `FuzzCallbackQuery` 34409/6.049 с, дифф
артефактов пуст, soak 15 с/4 workers `SOAK OK: duration=15.71s workers=4
requests=31304 rps=1992.0 failures=0`, `search_tools` 1480/0, queries growth
199893, errors/leaks `[]`), final-checks rc0 (gofmt 21 go-файл пусто, git
status clean, `bash -n` 5 скриптов, YAML ci/release, процессов нет), docker
cleanup rc0 (образы удалены, контейнеров нет); уборка валидатора: temp
каталоги/процессы отсутствуют, порты 9130–9189/21900–21999 свободны (только
предсуществующий xerj на 9200–9202). Установка: атомарная (`install -m 755
... && mv -f`), рестарт 01:46:55–01:46:58; active (MainPID 3514541);
`mcprig --version` = `0.9.6-pre.5d0a482`; doctor rc0 `0 проблем` (main 9101/
ha 9102, healthz 200); `/healthz` `{"sets":2,"status":"ok"}`; status rc0 ok,
2 набора; 9101/9102 → 200; ss 9088/9101/9102 pid 3514541/3514555/3514556;
journal с 01:46:55 без WARN/ERROR/panic/fatal. Новый бэкап текущего
`3f43632`: `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
(`mcprig` sha256
`af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`
= 0.9.6-pre.3f43632, `registry.json`, `env.json`, `config-env`, `seed.json`,
`mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
`systemd-user/mcprig.service.d/override.conf`,
`systemd-user/mcprig.service.d/proxy.conf`); старый бэкап
`20261218-001500-accept-0.9.6-pre.3f43632/` (879e4e2, sha256
`cd30b5da…cc049c`) не тронут. Сценарий на установленном бинаре:
`panel.cjs` rc0 40/0/0 (все 12 DAP-шагов; журнал запуск/остановка/перезапуск
alpha, reload generation 1–4); `gui-phase4.cjs` rc0 19/0, Z4 768 RU
dark/light 768/768; proxy-only `:9391`: GET /login 404, POST /login 405,
POST /api/login 404, GET /api/state без заголовка 401
`{"error":"нужна авторизация","login":true}`, с `x-mcp-proxy-secret` +
`X-Forwarded-User` 200; изолированные процессы убиты, temp data dirs
удалены, 9390/9391 свободны, живой сервис active/healthz ok. Старые логи
`validator-final-logs/` сняты с рабочего дерева до коммита
(HEAD `1b129ef` + незакоммиченные правки; `make ci` rc0 508 с, `gate.sh
--full` ×3 rc0 756/712/717 с, gui 19/0, sandbox 15/15, deploy-matrix 23/23,
Docker `IMAGE SMOKE OK`, docs-check/release-docs-check/version-pins/
release-docs-check-test/release-digests-test rc0, fuzz ×4 rc0, soak 15 с
rc0), поэтому не являются прогонами committed `5d0a482`. Gitleaks: CI на
промежуточном `3f43632` упал на `secrets` (2 литерала); в `5d0a482` `gitleaks
dir` rc0 и `bash scripts/ci-local.sh secrets` по истории (1029 commits) rc0,
no leaks. Codemap: на кодовом head `5d0a482` `node scripts/codemap.mjs
changes --root ./` показал 12 изменённых файлов — это не дефект `5d0a482`:
полный `codemap update` не был закоммичен в кодовом head; в docs-only
коммите `0a91117` карты обновлены, на `dev` `a9935f3` `changes` чист (`No
changes detected.`). Подробности и
таблица — в [C10](C10-phase-7-hermes-fixes.md) и
[0010](../decisions/0010-phase-7-hermes-fixes.md).

## Остаточные не-блокирующие наблюдения proctor

Наблюдения из первой приёмки (2026-12-17) закрыты в `5d0a482` (долги §7):
исполняющие кейсы `parseCommand` и субпроцессы покрыты
`parsecommand_exec_test.go`; смена дня бюджета — `queries_day_test.go`;
парсинг дайджестов и fallback — `release-digests-test.sh` (офлайн stub
`docker`) и inline-fallback `release.yml`; soak содержит `search_tools`,
проверку роста `queries-*.jsonl` и settle; `safelog`-права и тесты
расширены (manager api env/CSRF/panic/OpenBao, oauth, downstream, httplisten,
skills, cmd logs, LOW-1/LOW-2). Остаются явные остаточные риски (не блокеры)
после PR #117 (`fba3f4c`, 2026-12-18):

- inline fallback workflow для старых тегов не тестирован напрямую (Proctor
  Low);
- несколько `safelog`-веток без прямых тестов (Proctor Low).

Закрыто в PR #117 (`c97cf95`/`fba3f4c`): негативный рост `queries` в soak —
`scripts/tests/soak-test.sh` (normal/no-search/no-growth в воротах);
`DELETE /api/env` для OpenBao-only секрета при патологическом эхе значения в
ошибке OpenBao — pre-delete scrub и
`internal/manager/secrets_delete_echo_test.go` (LOW Paladin/Proctor);
proxy-only `/login` lang/theme (`TestLoginOffPageLangAndTheme`),
`FuzzCallbackQuery` проверяет наблюдаемый ответ/ошибки, skip-link/M2,
40 px/Z3b, GUI 21 проверка, документация/OpenSpec/codemap — см.
[0012](../decisions/0012-phase-7-kimi-fixes.md),
[C12](C12-phase-7-kimi-fixes.md).

## Риски и открытые

- PR [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` — MERGED 2026-12-17T01:17:10Z
  (merge `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`); на `3be0349` все 16 проверок
  `pass`; на merge-коммите CI не было — исправлено F-1 (`on.push.branches:
  [master, dev]`).
- PR [#113](https://github.com/akrhin/mcprig/pull/113)
  `openchamber/phase-7-hermes-fixes` → `dev` — **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only; код-коммит
  `5d0a482`). После PR #113 в `dev` влиты PR #114 (`532319b`, docs-only),
  PR #115 (`089e9e8`, стабилизация ворот/тестов) и PR #116 (`90593a9`, head
  `8884fa2`, финальная синхронизация HDAE и ниты; CI PR #116 — 16/16 checks
  `pass`, push-прогон `50211028254` success, 12/12 jobs); продуктовый код не
  менялся с `5d0a482` до PR #117; PR #117 (`fba3f4c`, head `c97cf95`) влил
  находки Kimi (`internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}` и тесты/скрипты/доки/OpenSpec/codemap) —
  CI PR #117 16/16, push-прогон `50285418582` success, `make ci` на `fba3f4c`
  PASS; установленный кандидат — `0.9.6-pre.fba3f4c`; см.
  [0011](../decisions/0011-phase-7-stability.md),
  [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C11](C11-phase-7-stability.md), [C12](C12-phase-7-kimi-fixes.md).
  CI run `50166597591` на `5d0a482`: attempt 1 — 11 из 12 jobs
  `ci.yml` success (`verify`, `lint`, `vuln`, `secrets`, `docs`, `web`,
  `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `windows`), `macos`
  (job `154703334903`) отменён 2026-12-17T22:08:17Z через 15 мин без
  назначенного раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
  `dependency-review` (`50166597539`) success; `gh run rerun 50166597591
  --failed` → attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. CI PR #113 на `0a91117` — 16/16 checks
  `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). После мержа
  push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs. Код/тесты на `5d0a482`; `0a91117` —
  docs-only коммит поверх `5d0a482`.
- Повторная приёмка Kimi/Гермесом — ожидает передачи обновлённого промта
  владельцем (после передачи — стоп до вердикта; вердикт после повтора ещё не
  получен); PASS обязателен до релиза;
  субагенты обязательны (explorer/validator/paladin/arbiter/
  proctor/documenter-live; fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence);
  при недоступности провайдера
  (429) — явно сообщить, PASS без §3 не выдавать; отчёт/замечания
  P1/P2/P3 — после приёмки.
  Установлен кандидат `0.9.6-pre.fba3f4c` (собран из HEAD `fba3f4c`; sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  revision `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, `vcs.modified=false`);
  бэкап бинарника
  `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` (0.9.6-pre.5d0a482),
  бэкап данных/юнита
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`;
  сервис active (`MainPID 1692095`), `/healthz` `{"sets":2,"status":"ok"}`,
  `mcprig doctor` — `0 проблем`; история установки `0.9.6-pre.5d0a482`
  (sha256 `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`)
  и её ворот/бэкапов сохранена в [C12](C12-phase-7-kimi-fixes.md). Живой
  обмен OAuth-кода и refresh-токена через реального провайдера не
  проверялся — внешний OAuth/Keycloak-стенд отсутствует (в исходниках
  `TestOAuthFlowAgainstFakeAS` PASS).
- SEC-04: короткий `MCPRIG_PROXY_SECRET` теперь только предупреждает, защита
  от перебора — лимитер 10/мин; это решение владельца 2026-12-16, не дефект.
  Прокси обязан перезаписывать/срезать клиентский `x-mcp-proxy-secret` (иначе
  чужие попытки попадают в общую корзину адреса прокси) — отмечено в
  `docs/en|ru/panel.md`.
- Повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- Внешнее/непроверенное: реальный OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Отчёты аудита 2026-12-15 и приёмки остаются во внешнем каталоге; в
  репозиторий они не копируются.
- `master`, тег `v0.9.5` и релиз не затрагивались; релиз не выпускался и до
  вердикта PASS не выпускается; CodeQL alert #173 остаётся open на
  `master@1c12531` до PR `dev` → `master`.
