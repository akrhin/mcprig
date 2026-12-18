# 0010 — Фаза 7: исправление находок приёмки Гермеса и долгов §7

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](0013-phase-7-kimi-fixes-2.md),
> [C13](../checkpoints/C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Статус:** правки влиты в `dev` мержем PR
  [#113](https://github.com/akrhin/mcprig/pull/113)
  (`openchamber/phase-7-hermes-fixes` → `dev`, **MERGED**
  2026-12-17T23:46:54Z: merge-коммит
  `a9935f311434366543dab016de2b80df503b6c50`, head
  `0a911170fdf4b1e9b7834bbc306b9096451c5a2f` — docs-only; код-коммит
  `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, он же `5d0a482`,
  «fix(phase-7): закрыть находки приёмки Гермеса F-1..F-5 и долги §7»).
  Ветка была переписана (amend + force-with-lease, feature-ветка PR #113, не
  `master`/`dev`) после gitleaks-фикса: промежуточный `3f43632` заменён,
  2 тестовых литерала заменены на `strings.Repeat("s",24)`/
  `strings.Repeat("z",24)`. Предыдущая приёмка Гермесом 2026-12-17
  вернула FAIL с находками F-1..F-5 и пробелами §7; все они закрыты в
  `5d0a482` (промежуточный `3f43632` заменён после gitleaks-фикса).
  Промежуточный кандидат `0.9.6-pre.3f43632` (sha256
  `af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`,
  commit `3f43632`, go1.27.5, `vcs.modified=false`) был установлен на хост
  атомарно поверх `0.9.6-pre.879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575967cc049c`) с
  бэкапом
  `~/.local/state/mcprig/backups/20261218-001500-accept-0.9.6-pre.3f43632/`
  и прошёл сценарий; бэкап сохраняется. Новый кандидат `0.9.6-pre.5d0a482`
  (sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`) пересобран из чистого `5d0a482`; полные ворота на
  committed `5d0a482` и установка на хост выполнены (PASS; внешние каталоги
  `validator-5d0a482-logs/`, `validator-5d0a482-install/`). CI на кодовом
  `5d0a482` — все jobs success (attempt 2, run `50166597591`; `macos` rerun
  после отмены без раннера). CI PR #113 на `0a91117` — 16/16 checks `pass`
  (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). После мержа push-триггер
  `ci.yml` на `dev` на merge-коммите `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs (`macos`, `contract-e2e`, `acceptance`,
  `web`, `docs`, `vuln`, `windows`, `verify`, `docker`, `secrets`, `lint`,
  `sandbox-e2e`). После этого в `dev` влиты PR
  [#114](https://github.com/akrhin/mcprig/pull/114) (`532319b`, docs-only,
  head `95bc22f`; CI PR #114 — 16/16, push-прогон `50194751888` success) и PR
  [#115](https://github.com/akrhin/mcprig/pull/115) (`089e9e8`, head
  `a436527`, стабилизация ворот/тестов; CI PR #115 — 16/16, push-прогон
  `50206962051` success, `make ci` на `089e9e8` PASS; см.
  [0011](0011-phase-7-stability.md)) и PR
  [#116](https://github.com/akrhin/mcprig/pull/116) (`90593a9`, head
  `8884fa2`, финальная синхронизация HDAE и ниты; MERGED 2026-12-18T02:38:50Z;
  CI PR #116 — 16/16 checks `pass`: `ci.yml` run `50209703965`, CodeQL
  `50209703922`, `dependency-review` `50209704012`; push-прогон `ci.yml` на
  `dev` `90593a9` — `50211028254` success, 12/12 jobs). Продуктовый код не
  менялся с `5d0a482` до PR #117: после него — только тесты/скрипты/workflow/
  шаблоны/`AGENTS.md`/документация/CHANGELOG/codemap-доки; установленный
  кандидат остаётся `0.9.6-pre.5d0a482`. Затем PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge `fba3f4c`, head `c97cf95`, base `90593a9`)
  закрыл находки Kimi: продуктовый код — `5d0a482` + исправления в
  `internal/manager/{api,secrets,ui}.go` и `web/{app.js,app.css,win98.css}`;
  CI PR #117 — 16/16 checks `pass`, push-прогон `ci.yml` на `dev` `fba3f4c` —
  `50285418582` success (12/12 jobs), `make ci` на `fba3f4c` — PASS;
  установленный кандидат — `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`); см.
  [0012](0012-phase-7-kimi-fixes.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md).
  Ревью: arbiter — PASS, paladin — PASS (повторная проверка PASS), proctor —
  PASS, validator — PASS; повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
  **Ожидает:** повторная приёмка Kimi/Гермесом по обновлённому
  [промту](../checkpoints/C9-hermes-acceptance-prompt.md) (вердикт после
  повтора ещё не получен); до вердикта PASS — стоп, релиз/тег/публикация и
  `master` не трогаются; CodeQL alert #173 остаётся open на `master@1c12531`
  до PR `dev` → `master`.
- **Провенанс:** находки приёмки Гермеса 2026-12-17 и выбор исправлений —
  `agent-proposed` (реакция на отчёт приёмки, владелец не менял решения);
  SEC-04 по-прежнему `human-set` (решение владельца 2026-12-16, код не
  менялся); факты поведения и ворот — `fixed-by-test` / вывод команд.
- **Ветка:** `openchamber/phase-7-hermes-fixes` влита в `dev` PR #113
  (`a9935f3`); код-коммит — `5d0a482`; docs-only коммит `0a91117` поверх
  `5d0a482` добавляет [0010](0010-phase-7-hermes-fixes.md),
  [C10](../checkpoints/C10-phase-7-hermes-fixes.md), обновлённые HDAE-доки,
  CHANGELOG и codemap. Дерево кода `0a91117`/`a9935f3` не меняет. После
  PR #113 в `dev` влиты PR #114 (`532319b`, docs-only) и PR #115
  (`089e9e8`, стабилизация ворот/тестов, продуктовый код не менялся с
  `5d0a482`). Финальная docs-синхронизация выполнена в ветке
  `openchamber/phase-7-final-sync` и влита PR #116 (`90593a9`, head
  `8884fa2`); актуальный HEAD `dev` проверяй через `git rev-parse HEAD` и
  `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
- **План:** исправить находки независимой приёмки Гермеса FAIL 2026-12-17
  (F-1..F-5) и закрыть долги §7 протокола приёмки; подготовить кандидата к
  повторной приёмке без релиза. Решение по исходной фазе 7 —
  [0009](0009-phase-7-acceptance.md), checkpoint —
  [C9](../checkpoints/C9-phase-7-acceptance.md).
- **Приёмка Гермесом:** обязательна повторная проверка по
  [`docs/checkpoints/C9-hermes-acceptance-prompt.md`](../checkpoints/C9-hermes-acceptance-prompt.md);
  Гермес обязан прогнать своих субагентов (explorer/validator/paladin/
  arbiter/proctor/documenter-live; fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence);
  при недоступности
  провайдера (429) — явно
  сообщить и не выдавать PASS без §3. PASS обязателен до релиза; релиз/тег/
  публикация не выпускались и до PASS не выпускаются.

## Контекст

PR [#112](https://github.com/akrhin/mcprig/pull/112)
`openchamber/phase-7-acceptance` → `dev` смержен
2026-12-17T01:17:10Z: merge-коммит
`1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
`3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
`b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`. На `3be0349` все 16 проверок
`pass` (12 jobs `ci.yml`, 2 CodeQL + aggregate, `dependency-review`); на
merge-коммите `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не
триггерился на push в `dev`. Независимая приёмка Гермеса 2026-12-17 вернула
FAIL и зафиксировала F-1..F-5 и пробелы §7 (см. C10).

## Решение

1. **F-1 (P1) — merge-коммиты `dev` проверяются CI.** В
   `.github/workflows/ci.yml` триггер `on.push.branches` расширен с
   `[master]` до `[master, dev]`; комментарии job `acceptance`/`docker`
   отражают push в `master`/`dev` и 21 проверку GUI (M2 skip-link, Z3b 40 px).
   Это закрывает слепое
   пятно: merge-коммит PR в `dev` получает тот же CI, что и PR.
2. **F-2 (P2) — метод `/login` проверяется до `loginEnabled()`.** В
   `internal/manager/api.go:653` (`handleLoginPage`) и `:679`
   (`handleLogin`) проверка метода идёт раньше `loginEnabled()`: proxy-only
   `POST`/`PUT /login` отвечают `405`, `GET /login` — `404` с локализованной
   HTML-страницей и CSP, а не «успешным» 404/405 с неверной семантикой.
   Регрессии — `internal/manager/auth_off_proxy_test.go:68`
   (`TestLoginMethodCheckedBeforeLoginEnabled`) и
   `TestLoginPasswordModeRejectsNonGet`.
3. **F-3 (P2) — стабильный `sandbox_timeout_test.go`.** Фикстура спит 12 с
   (`internal/mcpserver/sandbox_timeout_test.go:32`), порог проверки — 8 с
   (`:96-97`). Стабильность (внешний каталог `phase7-evidence/`, вне
   репозитория): `f3-seq.log`
   10/10 PASS, `f3-par-1..4.log` ×3 PASS (`.rc` 0),
   `sandbox-timeout-race10.log` 10/10 PASS. Mutation evidence:
   `sandbox-timeout-mutation.log` — FAIL `вызов не оборван по timeoutSec`,
   `TestSandboxCallTimeout (14.25s)`, rc1; `sandbox-timeout-restored.log` —
   PASS `sleep call elapsed 1.119059998s (limit 8s)`, rc0. F-2 mutation:
   `f2-method-mutation.log` FAIL (404 vs 405), `f2-method-restored.log` PASS;
   shutdown: `shutdown-mutation.log`, `shutdown-20x.log` 20/20 PASS,
   `shutdown-load1..4.log/.rc` rc0.
4. **F-4 (P3) — `versioning.md` версионно-нейтрален.** `docs/en/versioning.md`
   и `docs/ru/versioning.md` не зашивают `v0.9.5`: «Latest published
   release: the newest annotated tag `vX.Y.Z`…», compare-ссылки описываются
   формулой; паритет EN/RU — 18 249/18 266 символа, 10/10 заголовков.
   Устаревшее упоминание `v0.9.5` в CHANGELOG исправлено.
5. **F-5 (P2) — переполнение таблицы на 768 px.** В `web/index.html:599`
   таблица обёрнута в `.table-scroll`; `web/app.css:510` задаёт
   `overflow-x: auto`. `scripts/acceptance/gui-phase4.cjs:735` добавляет шаг
   Z4 (768 px, RU, dark/light, без горизонтального переполнения страницы);
   счётчики 19 обновлены в `scripts/acceptance/README.md`,
   `docs/en|ru/dev/development.md`, `.github/workflows/ci.yml` и
   `codemap.md`.
6. **Долги §7.**
   - `scripts/lib/release-digests.sh` — общие функции дайджестов GHCR,
     используются `scripts/release.sh` и fallback'ом в
     `.github/workflows/release.yml` (старые теги без `release-digests.sh`
     в checkout получают inline-реализацию). Офлайн-регрессия
     `scripts/tests/release-digests-test.sh` (stub `docker`: `buildx ok`,
     fallback manifest, invalid digest, unavailable, no docker,
     `report_images`) подключена в `scripts/gate.sh:84-85`.
   - `internal/stats/queries_day_test.go:15` —
     `TestQueriesLogBudgetResetsOnNextDay`: смена дня сбрасывает суточный
     бюджет `queries-*.jsonl`.
   - `scripts/soak.sh` — в MCP-нагрузку добавлен `search_tools`, проверка
     роста `queries-*.jsonl` и settle перед финальным замером; прогон 15 с/
     4 workers на `5d0a482` подтвердил `SOAK OK: duration=15.71s workers=4
     requests=31304 rps=1992.0 failures=0`, `search_tools` count=1480
     failures=0, queries growth 199893, errors/leaks `[]`.
   - `cmd/mcprig/parsecommand_exec_test.go:43` — исполняющие кейсы замыканий
     `parseCommand` (`TestParseCommandClosuresExecute`); `:162` — субпроцессы
     `serve`/`stdio`/`panel` (`TestParseCommandSubprocessServeStdioPanel`).
   - `safelog`-права и тесты: `internal/manager/phase7_hermes_safelog_test.go`
     (`phase7_safelog_sites_test.go`), `internal/oauth/log_phase7_test.go`,
     `internal/httplisten/log_phase7_test.go`,
     `internal/mcpserver/skills_log_phase7_test.go`,
     `cmd/mcprig/logs_phase7_test.go` — покрытие manager api env/CSRF/panic/
     OpenBao, oauth, downstream, httplisten, skills, cmd logs. Исправления:
     LOW-1 — маскирование нового env-секрета в `envSecrets`/`body.Value`
     (`internal/manager/api.go:1296,1313,1365,1389,1427`); LOW-2 — scrub
     `reload`/`conflictErr` в `internal/manager/runtime.go:741-913`
     (`scrubReloadSecrets`/`scrubReloadClient`).
   - `internal/manager/shutdown_test.go` — стабилизация: бюджет 2 с, предел
     3 с, ретрай `EADDRINUSE`; mutation evidence — FAIL при снятии ожидания
     и PASS после восстановления (см. C10).
   - GUI O3 mutation evidence: FAIL при снятии обработки ошибки и PASS после
     восстановления (см. C10).
7. **Gitleaks-фикс в `5d0a482`.** CI на промежуточном `3f43632` упал на job
   `secrets`: gitleaks нашёл 2 тестовых литерала в
   `internal/mcpserver/skills_log_phase7_test.go:33` и
   `internal/manager/phase7_safelog_sites_test.go:145`; в `5d0a482` они
   заменены на `strings.Repeat("s",24)`/`strings.Repeat("z",24)`. Ветка
   переписана (amend + force-with-lease; PR #113 merged `a9935f3`, head
   `0a91117`, код `5d0a482`). Локально:
   `gitleaks dir` rc0 (`gitleaks-dir.log`, `gitleaks-dir.json` — `[]`),
   `bash scripts/ci-local.sh secrets` по истории rc0, 1029 commits,
   `no leaks found` (`gitleaks-history-5d0a482.log`).

## Ворота и доказательства

Ворота на чистом committed `5d0a482` — PASS; логи во внешнем каталоге
`validator-5d0a482-logs/` (`summary.txt`):

- `make ci` — rc0 (824 с): `golangci-lint v2.15.0` `0 issues.`;
  `gitleaks v8.30.1` по истории 1029 commits, ~41610932 bytes (41.61 MB),
  `no leaks found`; gate все пакеты ok; docs-check/version-pins/
  release-docs/release-digests PASS; `GATE OK`, `CI LOCAL OK`.
- `bash scripts/gate.sh --full` ×3 — rc0/rc0/rc0 (780/599/528 с): каждый
  `GATE OK (full)`; `panel.cjs` total 40 skipped 0 failed 0; `gui-phase4.cjs`
  total 19 failed 0 включая Z4 768 RU dark/light 768/768 без overflow;
  `sandbox-e2e` 15 PASS «ИТОГ: все проверки прошли»; `contract-e2e`
  `E2E_AUTH=1` PASS (`logged in (E2E_AUTH=1)`, `--- PASS: TestContract`);
  deploy-matrix 23/0 (`23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK`);
  Docker `slim`/`full` `IMAGE SMOKE OK`.
- Отдельные rc0: docs-check (anchors 35), `release-docs-check.sh v0.9.5`,
  `version-pins-test`, `release-docs-check-test`, `release-digests-test`,
  `openspec validate --all` (`20 passed, 0 failed`), `git diff --check`,
  `sandbox-e2e` (20 с), standalone `contract-e2e` `E2E_AUTH=1` (`.rc`=0;
  auth line=1, PASS line=15), fuzz ×4 (`FuzzConfigLoad` 19448 execs 6.027 с;
  `FuzzSearchQuery` 17001 6.067 с; `FuzzOAuthStoreLoad` 7770 6.040 с;
  `FuzzCallbackQuery` 34409 6.049 с; дифф fuzz-артефактов пуст), soak 15 с/
  4 workers (19 с): `SOAK OK: duration=15.71s workers=4 requests=31304
  rps=1992.0 failures=0`, `verdict: OK`, errors/leaks `[]`, `search_tools`
  count=1480 failures=0, queries growth 199893, файлов 1; final-checks rc0
  (gofmt 21 go-файл пусто, git status clean, `bash -n` 5 скриптов, YAML ci/
  release, процессов нет); docker cleanup rc0 (`mcprig:ci-slim`/`ci-full`
  удалены, контейнеров нет).
- Gitleaks: `gitleaks dir` rc0, `bash scripts/ci-local.sh secrets` по
  истории rc0, 1029 commits, no leaks — внешний каталог `phase7-evidence/`:
  `gitleaks-dir.log/.json` (`[]`), `gitleaks-history-5d0a482.log`.
- **Codemap:** на кодовом head `5d0a482` `node scripts/codemap.mjs changes
  --root ./` показал 12 изменённых файлов — это не дефект `5d0a482`: полный
  `codemap update` не был закоммичен в кодовом head; в docs-only коммите
  `0a91117` карты обновлены, на `dev` `a9935f3` `changes` — `No changes
  detected.`

Старые прогоны внешнего каталога валидатора `validator-final-logs/` (вне
репозитория) сняты с рабочего дерева до коммита (HEAD `1b129ef` +
незакоммиченные правки; 1028 commits — gitleaks не видел новый литерал),
поэтому это не прогоны committed HEAD; сохранены как исторические. Полная
таблица команд, rc, фрагментов и ссылки на логи — в
[C10](../checkpoints/C10-phase-7-hermes-fixes.md). Логи установки
промежуточного 3f43632 — во внешнем каталоге валидатора
(`validator-3156188/`).

## Кандидат, установка и бэкап

- **Новый кандидат `0.9.6-pre.5d0a482`:** пересобран из чистого `5d0a482`;
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X
  main.version=0.9.6-pre.5d0a482"`; sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  `vcs.revision=5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`. Установлен на хост атомарно (`install -m 755 ...
  && mv -f`) 2026-12-18, рестарт 01:46:55–01:46:58 (PASS; внешний каталог
  `validator-5d0a482-install/`): `systemctl --user is-active mcprig.service`
  — active (MainPID 3514541); установленный sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`;
  `mcprig --version` = `0.9.6-pre.5d0a482`; `mcprig doctor` rc0 `0 проблем`
  (main 9101/ha 9102, healthz 200); `GET 127.0.0.1:9088/healthz` →
  `{"sets":2,"status":"ok"}`; `mcprig status` rc0 — здоровье ok, 2 набора
  (main/ha запущены); 9101/9102 → 200; ss: 9088/9101/9102 слушают mcprig
  pid 3514541/3514555/3514556; journal с 01:46:55: WARN/ERROR/panic/fatal 0.
  Создан новый бэкап текущего `3f43632`:
  `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
  (`mcprig` sha256
  `af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`
  = 0.9.6-pre.3f43632, `registry.json`, `env.json`, `config-env`,
  `seed.json`, `mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
  `systemd-user/mcprig.service.d/override.conf`,
  `systemd-user/mcprig.service.d/proxy.conf`); старый бэкап
  `20261218-001500-accept-0.9.6-pre.3f43632/` (879e4e2, sha256
  `cd30b5da…cc049c`) не тронут.
- **Сценарий на установленном `0.9.6-pre.5d0a482`** (изолированные
  инстансы): панель `:9390`, `MCPRIG_AUTH=off`, `testmcp` собран из HEAD —
  `panel.cjs` rc0 40/0/0 (все 12 DAP-шагов; журнал запуск/остановка/
  перезапуск alpha, reload generation 1–4); `gui-phase4.cjs` rc0 19/0, Z4
  768 RU dark/light 768/768 без overflow; proxy-only `:9391`: `GET /login`
  404, `POST /login` 405, `POST /api/login` 404, `GET /api/state` без
  заголовка 401 `{"error":"нужна авторизация","login":true}`, с
  `x-mcp-proxy-secret` + `X-Forwarded-User` 200; изолированные процессы
  убиты, temp data dirs удалены, 9390/9391 свободны, живой сервис
  active/healthz ok.
- **Промежуточный `0.9.6-pre.3f43632`** (заменён после gitleaks-фикса):
  собран из `3f43632`: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X
  main.version=0.9.6-pre.3f43632"`; `go version -m`: go1.27.5,
  `vcs.revision=3f43632999e1e4b59ca7d29aa64a9a7a6eb85c9d`,
  `vcs.modified=false`.
- sha256 промежуточного: `af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`.
- Промежуточный установлен атомарно поверх `0.9.6-pre.879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575967cc049c`).
- Бэкап: `~/.local/state/mcprig/backups/20261218-001500-accept-0.9.6-pre.3f43632/`
  (бинарник, `registry.json`, `env.json`, `config-env`, `seed.json`,
  `mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
  `systemd-user/mcprig.service.d/override.conf`,
  `systemd-user/mcprig.service.d/proxy.conf`).
- Проверки установленного промежуточного: `systemctl --user is-active
  mcprig.service` — `active`; `mcprig --version` — `0.9.6-pre.3f43632`;
  `mcprig doctor` — итог
  0 проблем (main 9101/ha 9102 слушают, healthz 200);
  `curl 127.0.0.1:9088/healthz` → `{"sets":2,"status":"ok"}`;
  `mcprig status` — здоровье ok, 2 набора; порты 9088/9101/9102 слушают
  процессы сервиса; journal без новых WARN/ERROR. Сценарий на установленном
  бинаре (изолированные инстансы): `panel.cjs` 40/40 (создание набора/ключей,
  stdio-сервер, `tools/list`, Start/Перезапуск, reload/stop/start),
  `gui-phase4.cjs` 19/19 включая Z4 768 RU dark/light (768/768 без overflow),
  proxy-only: `GET /login` 404, `POST /login` 405, `POST /api/login` 404,
  `GET /api/state` без заголовка 401, с `x-mcp-proxy-secret` 200;
  изолированные процессы/порты убраны, живой сервис не затронут. Логи — во
  внешнем каталоге валидатора (`validator-3156188/`: `doctor.txt`,
  `healthz.txt`, `status.txt`, `journal.txt`, `panel-accept.txt`,
  `gui-accept.txt`, `proxy-*.body`).

## Ревью и риски

- **Arbiter:** PASS (0 blocker/major; 6 minor исправлены: порог shutdown,
  OAuth Browser stub, `release.yml` fallback старых тегов, CHANGELOG/
  versioning, soak settle, изоляция окружения в `parseCommand`).
- **Paladin:** PASS (2 LOW исправлены: LOW-1 — scrub нового env-секрета,
  LOW-2 — runtime reload/conflict; повторная проверка PASS). На момент
  `5d0a482` оставался LOW `DELETE /api/env` для OpenBao-only секрета при
  патологическом эхе значения в ошибке OpenBao; закрыт PR #117
  (`c97cf95`/`fba3f4c`: pre-delete scrub,
  `internal/manager/secrets_delete_echo_test.go`).
- **Proctor:** PASS (0 блокеров). Остаточные Low: inline fallback workflow не
  тестирован напрямую; несколько `safelog`-веток без прямых тестов. Ручной
  негативный рост `queries` закрыт PR #117 (`scripts/tests/soak-test.sh`,
  normal/no-search/no-growth в воротах); OpenBao-only `DELETE /api/env` — см.
  Paladin.
- **Validator:** PASS. **Documenter-live:** PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Релиз/тег/публикация не выполнялись; `master` не трогался.
- **Решение по рискам:** остаточные Low не блокируют повторную приёмку, но
  перечислены честно; `documenter-live` подтвердил документацию повторным
  ревью PASS. Следующий шаг — повторная приёмка Kimi/Гермеса (CI PR #113 —
  16/16 на `0a91117`, push-прогон `ci.yml` на `dev` `a9935f3` —
  `50186291774` success; CI PR #115 — 16/16 на `a436527`, push-прогон на
  `dev` `089e9e8` — `50206962051` success, `make ci` на `089e9e8` PASS;
  PR #116 (`90593a9`, head `8884fa2`) влит — CI 16/16, push-прогон
  `50211028254` success (12/12 jobs); PR #117 (`fba3f4c`, head `c97cf95`)
  влит — CI 16/16, push-прогон `50285418582` success (12/12 jobs), `make ci`
  на `fba3f4c` PASS; см. [0011](0011-phase-7-stability.md),
  [0012](0012-phase-7-kimi-fixes.md),
  [C11](../checkpoints/C11-phase-7-stability.md),
  [C12](../checkpoints/C12-phase-7-kimi-fixes.md); вердикт после повтора ещё
  не получен); до её PASS релиз не выпускается.
