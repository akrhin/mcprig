# C10 — Фаза 7: исправление находок приёмки Гермеса F-1..F-5 и долгов §7

> **Далее:** PR [#119](https://github.com/akrhin/mcprig/pull/119)
> (`openchamber/phase-7-kimi-fixes-2` → `dev`, merge `7633118`, 16/16 checks
> `pass`) влит в `dev`; кандидат на хосте — `0.9.6-pre.7633118`; финальные
> не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не проводилась по
> решению владельца; релиз 0.9.6 готовится, тег/публикация не выполнялись.
> См. [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
> [C13](C13-phase-7-kimi-fixes-2.md).

- **Дата:** 2026-12-18
- **Этап:** фаза 7 плана исправления аудита 2026-12-15 — закрытие находок
  приёмки Гермеса FAIL 2026-12-17 (F-1..F-5) и долгов §7, повторная приёмка
  перед релизом.
- **Ветка:** `openchamber/phase-7-hermes-fixes` от `dev` `1b129ef` (merge PR
  #112), влита в `dev` мержем PR
  [#113](https://github.com/akrhin/mcprig/pull/113) (**MERGED**
  2026-12-17T23:46:54Z: merge-коммит
  `a9935f311434366543dab016de2b80df503b6c50`, head
  `0a911170fdf4b1e9b7834bbc306b9096451c5a2f` — docs-only). Код-коммит —
  `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` (`5d0a482`,
  «fix(phase-7): закрыть находки приёмки Гермеса F-1..F-5 и долги §7»);
  ветка была переписана (amend + force-with-lease, feature-ветка PR #113, не
  `master`/`dev`) после gitleaks-фикса: промежуточный `3f43632` заменён,
  2 тестовых литерала заменены на `strings.Repeat("s",24)`/
  `strings.Repeat("z",24)`. Docs-only коммит `0a91117` поверх `5d0a482`
  дерево кода не меняет. Предыдущая
  фаза — [C9](C9-phase-7-acceptance.md), решение — [0009](../decisions/0009-phase-7-acceptance.md),
  текущее решение — [0010](../decisions/0010-phase-7-hermes-fixes.md).
- **Статус:** находки F-1..F-5 и долги §7 закрыты; gitleaks-проблема,
  найденная CI на промежуточном `3f43632`, исправлена в `5d0a482`.
  Промежуточный кандидат `0.9.6-pre.3f43632` был установлен на хост атомарно
  поверх `0.9.6-pre.879e4e2` с бэкапом и прошёл пользовательский сценарий.
  Новый кандидат `0.9.6-pre.5d0a482` пересобран из чистого `5d0a482`;
  полные ворота на committed `5d0a482` и установка на хост выполнены (PASS;
  логи внешних каталогов `validator-5d0a482-logs/` и
  `validator-5d0a482-install/`). Ревью:
  arbiter — PASS, paladin — PASS (повторная проверка PASS), proctor — PASS,
  validator — PASS; повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
  PR #117 (`fba3f4c`, head `c97cf95`, base `90593a9`) закрыл находки Kimi
  (продуктовый код — `5d0a482` + `internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}`); CI PR #117 — 16/16 checks `pass`,
  push-прогон `50285418582` success (12/12 jobs), `make ci` на `fba3f4c` —
  PASS; установлен `0.9.6-pre.fba3f4c` с бэкапами (см.
  [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C12](C12-phase-7-kimi-fixes.md)).
  **Ожидает:** повторная приёмка Kimi/Гермесом по
  [обновлённому промту](C9-hermes-acceptance-prompt.md) (вердикт после
  повтора ещё не получен); до PASS — стоп, релиз/тег/публикация и `master`
  не трогаются; CodeQL alert #173 остаётся open на `master@1c12531` до PR
  `dev` → `master`.
- **Провенанс:** исправления находок и долгов — `agent-proposed`; SEC-04 —
  `human-set` (2026-12-16, код не менялся); факты — `fixed-by-test` и вывод
  команд.
- **Приёмка Гермесом:** повторная независимая проверка обязательна; Гермес
  обязан прогнать своих субагентов (explorer/validator/paladin/arbiter/
  proctor/documenter-live; fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence),
  при недоступности провайдера
  (429) — явно сообщить и не
  выдавать PASS без §3. Промт —
  [C9-hermes-acceptance-prompt.md](C9-hermes-acceptance-prompt.md); релиз и
  тег не выпускались и до вердикта PASS не выпускаются.

## Что исправлено

1. **F-1 (P1).** `.github/workflows/ci.yml`: `on.push.branches` теперь
   `[master, dev]` — merge-коммиты `dev` проверяются CI. Факт по PR #112:
   `openchamber/phase-7-acceptance` → `dev` MERGED 2026-12-17T01:17:10Z,
   merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e` (HEAD базы), head
   `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
   `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`. На `3be0349` все 16 проверок
   `pass` (12 jobs `ci.yml` + 2 CodeQL + aggregate + `dependency-review`); на
   `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не триггерился на
   push в `dev`. Это и есть закрытая находка F-1.
2. **F-2 (P2).** `internal/manager/api.go:653,679`: проверка метода до
   `loginEnabled()` в `handleLoginPage`/`handleLogin`; proxy-only
   `POST`/`PUT /login` → 405, `GET /login` → 404 с локализованной HTML-
   страницей и CSP. Тесты — `internal/manager/auth_off_proxy_test.go:68`
   (`TestLoginMethodCheckedBeforeLoginEnabled`), `:107`.
3. **F-3 (P2).** `internal/mcpserver/sandbox_timeout_test.go`: фикстура 12 с
   (`:32`), порог 8 с (`:96-97`); стабильность:
   `phase7-evidence/f3-seq.log` 10/10 PASS,
   `f3-par-1..4.log` ×3 PASS (`.rc` 0), `sandbox-timeout-race10.log` 10/10
   PASS; mutation: `sandbox-timeout-mutation.log` — FAIL `вызов не оборван по
   timeoutSec`, `TestSandboxCallTimeout (14.25s)`, rc1;
   `sandbox-timeout-restored.log` — PASS `sleep call elapsed 1.119059998s
   (limit 8s)`, rc0.
4. **F-4 (P3).** `docs/en|ru/versioning.md` версионно-нейтральны (без
   `v0.9.5`, паритет 18 249/18 266 символа, 10/10 заголовков); CHANGELOG
   исправлен.
5. **F-5 (P2).** `web/index.html:599` — обёртка `.table-scroll`;
   `web/app.css:510` — `overflow-x: auto`; `scripts/acceptance/gui-phase4.cjs:735`
   — шаг Z4 для 768 RU dark/light; счётчики 19 — в
   `scripts/acceptance/README.md`, `docs/en|ru/dev/development.md`, `ci.yml`,
   `codemap.md`.
6. **Долги §7.** `scripts/lib/release-digests.sh` +
   `scripts/tests/release-digests-test.sh` (офлайн stub `docker`: buildx ok,
   fallback manifest, invalid digest, unavailable, no docker, `report_images`)
   и подключение в `scripts/gate.sh:84-85`; fallback inline в
   `.github/workflows/release.yml:149-151` для старых тегов;
   `internal/stats/queries_day_test.go:15` (смена дня бюджета);
   `scripts/soak.sh` — `search_tools`, рост `queries-*.jsonl`, settle;
   `cmd/mcprig/parsecommand_exec_test.go:43,162` (ветки замыканий +
   субпроцессы serve/stdio/panel); safelog-права/тесты
   (`internal/manager/phase7_hermes_safelog_test.go`,
   `phase7_safelog_sites_test.go`, `internal/oauth/log_phase7_test.go`,
   `internal/httplisten/log_phase7_test.go`,
   `internal/mcpserver/skills_log_phase7_test.go`,
   `cmd/mcprig/logs_phase7_test.go`, LOW-1 `envSecrets`/`body.Value`,
   LOW-2 `scrubReloadSecrets`/`scrubReloadClient`); `shutdown_test.go`
   (бюджет 2 с, предел 3 с, ретрай `EADDRINUSE`) с mutation FAIL;
   GUI O3 mutation FAIL/PASS.
7. **Gitleaks-фикс в `5d0a482`.** CI на промежуточном `3f43632` упал на job
   `secrets`: gitleaks нашёл 2 тестовых литерала в
   `internal/mcpserver/skills_log_phase7_test.go:33` и
   `internal/manager/phase7_safelog_sites_test.go:145`. В `5d0a482` они
   заменены на `strings.Repeat("s",24)`/`strings.Repeat("z",24)`; ветка
   переписана (amend + force-with-lease; PR #113 merged `a9935f3`, head
   `0a91117`, код `5d0a482`).
   Локально: `gitleaks dir` rc0 (`gitleaks-dir.log`, `gitleaks-dir.json` —
   `[]`), `bash scripts/ci-local.sh secrets` по истории rc0, 1029 commits,
   `no leaks found` (`gitleaks-history-5d0a482.log`).

## Доказательства

Прогоны на чистом committed `5d0a482` — PASS; логи во внешнем каталоге
`validator-5d0a482-logs/` (`summary.txt`). Старые прогоны внешнего каталога
валидатора `validator-final-logs/` (вне репозитория) сняты с рабочего дерева
до коммита (HEAD `1b129ef` + незакоммиченные правки; 1028 commits — gitleaks
не видел новый литерал), поэтому это не прогоны committed HEAD; они
сохранены ниже как исторические.

### Ворота на чистом committed `5d0a482` (PASS)

| Команда / проверка | rc | Итог |
|---|---|---|
| `make ci` (824 с) | 0 | `golangci-lint v2.15.0` `0 issues.`; `gitleaks v8.30.1` по истории 1029 commits, ~41610932 bytes (41.61 MB), `no leaks found`; gate все пакеты ok; docs-check/version-pins/release-docs/release-digests PASS; `GATE OK`, `CI LOCAL OK` |
| `bash scripts/gate.sh --full` ×3 (780/599/528 с) | 0 / 0 / 0 | каждый `GATE OK (full)`: `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0 включая Z4 768 RU dark/light 768/768 без overflow, `sandbox-e2e` 15 PASS «ИТОГ: все проверки прошли», `contract-e2e` `E2E_AUTH=1` PASS (`logged in (E2E_AUTH=1)`, `--- PASS: TestContract`), deploy-matrix 23/0 (`23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK`), Docker `slim`/`full` `IMAGE SMOKE OK` |
| `bash scripts/docs-check.sh` | 0 | anchors 35; ссылки, личные пути, сироты, паритет, freshness — ok |
| `bash scripts/release-docs-check.sh v0.9.5` | 0 | `release docs check passed` |
| `bash scripts/tests/version-pins-test.sh` | 0 | PASS |
| `bash scripts/tests/release-docs-check-test.sh` | 0 | PASS |
| `bash scripts/tests/release-digests-test.sh` | 0 | PASS |
| `openspec validate --all` | 0 | `20 passed, 0 failed` |
| `git diff --check` | 0 | замечаний нет |
| `scripts/sandbox-e2e.sh` | 0 | 20 с, PASS |
| standalone `scripts/contract-e2e.sh` (`E2E_AUTH=1`) | 0 | rc0 (`.rc`=0); auth line=1, PASS line=15 |
| fuzz ×4 | 0 | `FuzzConfigLoad` 19448 execs 6.027 с; `FuzzSearchQuery` 17001 6.067 с; `FuzzOAuthStoreLoad` 7770 6.040 с; `FuzzCallbackQuery` 34409 6.049 с; дифф fuzz-артефактов пуст |
| soak 15 с / 4 workers (19 с) | 0 | `SOAK OK: duration=15.71s workers=4 requests=31304 rps=1992.0 failures=0`; `verdict: OK`, errors/leaks `[]`, `search_tools` count=1480 failures=0, queries growth 199893, файлов 1 |
| final-checks | 0 | gofmt 21 go-файл пусто, `git status` clean, `bash -n` 5 скриптов, YAML ci/release, процессов нет |
| docker cleanup | 0 | образы `mcprig:ci-slim`/`mcprig:ci-full` удалены, контейнеров нет |

Уборка валидатора: temp-каталоги/процессы mcprig-gate/soak/testmcp
отсутствуют, порты 9130–9189/21900–21999 свободны, только предсуществующий
xerj на 9200–9202; тестовый worktree валидатора `mcprig-gate-5d0a482`
удаляет оркестратор. Gitleaks-логи — внешний каталог `phase7-evidence/`:
`gitleaks-dir.log`, `gitleaks-dir.json` (`[]`),
`gitleaks-history-5d0a482.log` (1029 commits, no leaks found).

**Codemap:** на кодовом head `5d0a482` `node scripts/codemap.mjs changes
--root ./` показал 12 изменённых файлов — это не дефект `5d0a482`: полный
`codemap update` не был закоммичен в кодовом head; в docs-only коммите
`0a91117` карты обновлены, на `dev` `a9935f3` `changes` — `No changes
detected.`

### Исторические прогоны до коммита (не committed HEAD)

| Команда / проверка (до коммита) | rc | Итог |
|---|---|---|
| `make ci` (рабочее дерево, 1028 commits) | 0 | 508 с; `golangci-lint` 0 issues, `gitleaks` no leaks, `GATE OK`, `CI LOCAL OK`; после коммита CI на `3f43632` упал на `secrets` (2 литерала), исправлено в `5d0a482` |
| `bash scripts/gate.sh --full` ×3 | 0 / 0 / 0 | 756/712/717 с; `GATE OK (full)`: `panel.cjs` 40/40, `gui-phase4.cjs` 19/0, `sandbox-e2e` 15/15, `contract-e2e` `E2E_AUTH=1` PASS, deploy-matrix 23/23 0 failed, Docker `slim`/`full` `IMAGE SMOKE OK` |
| `openspec validate --all` | 0 | 20 passed |
| `node scripts/codemap.mjs changes --root ./` | 0 | `No changes detected.` |
| fuzz ×4 | 0 | config 12 с, searchquery 42 с, oauthstore 9 с, callbackquery 8 с |
| soak 15 с | 0 | `verdict: OK`, `search_tools` count=930 failures=0, queries 35 729→156 633 (+120 904), requests 19 448, errors `[]`, leaks `[]` |

### Mutation evidence

- F-3 sandbox timeout (внешний каталог `phase7-evidence/`, вне репозитория):
  `sandbox-timeout-mutation.log` — FAIL `вызов не оборван по timeoutSec`,
  `TestSandboxCallTimeout (14.25s)`, rc1; `sandbox-timeout-restored.log` —
  PASS `sleep call elapsed 1.119059998s (limit 8s)`, rc0; повторы:
  `f3-seq.log` 10/10 PASS, `f3-par-1..4.log` ×3 PASS (`.rc` 0),
  `sandbox-timeout-race10.log` 10/10 PASS.
- F-2 method: `f2-method-mutation.log` — FAIL (404 vs 405);
  `f2-method-restored.log` — PASS, rc0.
- shutdown_test: `shutdown-mutation.log` — FAIL `run не вернулся за бюджет
  остановки`; `shutdown-20x.log` — 20/20 PASS; `shutdown-load1..4.log/.rc` —
  rc0.
- GUI O3: снятие обработки ошибки `POST …/authorize` → FAIL; восстановление →
  PASS.
- Fuzz-цели и soak-пороги: мутации/негативные пороги дают FAIL (см. C9 и
  логи валидатора).

### Установка кандидата и сценарий

- **Новый кандидат `0.9.6-pre.5d0a482`:** пересобран из чистого `5d0a482`;
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X
  main.version=0.9.6-pre.5d0a482"`; sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  `vcs.revision=5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`. Установка на хост выполнена (PASS; внешний каталог
  `validator-5d0a482-install/`): атомарная установка (`install -m 755 ...
  && mv -f`), рестарт 01:46:55–01:46:58; `systemctl --user is-active
  mcprig.service` — active (MainPID 3514541); установленный sha256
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
  инстансы; внешний каталог `validator-5d0a482-install/`): панель `:9390`,
  `MCPRIG_AUTH=off`, `testmcp` собран из HEAD — `panel.cjs` rc0 40/0/0 (все
  12 DAP-шагов; журнал запуск/остановка/перезапуск alpha, reload generation
  1–4); `gui-phase4.cjs` rc0 19/0, Z4 768 RU dark/light 768/768 без
  overflow; proxy-only `:9391`: `GET /login` 404, `POST /login` 405,
  `POST /api/login` 404, `GET /api/state` без заголовка 401
  `{"error":"нужна авторизация","login":true}`, с `x-mcp-proxy-secret` +
  `X-Forwarded-User` 200; изолированные процессы убиты, temp data dirs
  удалены, 9390/9391 свободны, живой сервис active/healthz ok.
- **Промежуточный `0.9.6-pre.3f43632`** (заменён после gitleaks-фикса):
  собран из `3f43632`; `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X
  main.version=0.9.6-pre.3f43632"`; `go version -m`: go1.27.5,
  `vcs.revision=3f43632999e1e4b59ca7d29aa64a9a7a6eb85c9d`,
  `vcs.modified=false`; sha256
  `af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`.
- Установлен атомарно поверх `0.9.6-pre.879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575967cc049c`).
  Бэкап: `~/.local/state/mcprig/backups/20261218-001500-accept-0.9.6-pre.3f43632/`
  (бинарник, `registry.json`, `env.json`, `config-env`, `seed.json`,
  `mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
  `systemd-user/mcprig.service.d/override.conf`,
  `systemd-user/mcprig.service.d/proxy.conf`).
- Проверки на промежуточном 3f43632: `systemctl --user is-active
  mcprig.service` — `active`; `mcprig --version` — `0.9.6-pre.3f43632`;
  `mcprig doctor` — итог 0 проблем
  (main 9101/ha 9102 слушают, healthz 200); `curl 127.0.0.1:9088/healthz` →
  `{"sets":2,"status":"ok"}`; `mcprig status` — здоровье ok, 2 набора; порты
  9088/9101/9102 слушают процессы сервиса; journal без новых WARN/ERROR.
- Сценарий на промежуточном бинаре (изолированные инстансы): `panel.cjs`
  40/40 (создание набора/ключей, stdio сервер, `tools/list`,
  Start/Перезапуск, reload/stop/start); `gui-phase4.cjs` 19/19 включая Z4 768
  RU dark/light (768/768 без overflow); proxy-only: `GET /login` 404,
  `POST /login` 405, `POST /api/login` 404, `GET /api/state` без заголовка
  401, с `x-mcp-proxy-secret` 200; изолированные процессы/порты убраны,
  живой сервис не затронут.

### Внешние ворота и PR

- PR #112 `openchamber/phase-7-acceptance` → `dev`: MERGED
  2026-12-17T01:17:10Z (merge `1b129ef`, head `3be0349`, base `b4a85c2`);
  на `3be0349` 16/16 проверок `pass`; на merge-коммите CI не запускался —
  исправлено F-1 (`on.push.branches: [master, dev]`).
- PR #113 `openchamber/phase-7-hermes-fixes` → `dev`: **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, docs-only; код
  `5d0a482`); CI run `50166597591` на `5d0a482`: attempt 1 — 11 из 12 jobs
  `ci.yml` success (`verify`, `lint`, `vuln`, `secrets`, `docs`, `web`,
  `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `windows`),
  `macos` (job `154703334903`) отменён 2026-12-17T22:08:17Z после 15 мин без
  назначенного раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
  `dependency-review` (`50166597539`) success; `gh run rerun 50166597591
  --failed` → attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. CI PR #113 на `0a91117` — 16/16 checks
  `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). После мержа
  push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs. После PR #113 в `dev` влиты PR #114
  (`532319b`, docs-only, head `95bc22f`; CI PR #114 — 16/16 checks `pass`,
  push-прогон `50194751888` success) и PR #115 (`089e9e8`, head `a436527`,
  стабилизация ворот/тестов; CI PR #115 — 16/16 checks `pass`, push-прогон
  `50206962051` success, `make ci` на `089e9e8` PASS; см.
  [0011](../decisions/0011-phase-7-stability.md) и
  [C11](C11-phase-7-stability.md)) и PR #116 (`openchamber/phase-7-final-sync`
  → `dev`, MERGED 2026-12-18T02:38:50Z, merge `90593a9`, head `8884fa2`;
  CI PR #116 — 16/16 checks `pass`: `ci.yml` run `50209703965`, CodeQL
  `50209703922`, `dependency-review` `50209704012`; push-прогон `ci.yml` на
  `dev` `90593a9` — `50211028254` success, 12/12 jobs; финальная
  синхронизация HDAE/промта, шаблоны, `install.md`/`versioning.md`,
  `gate-timeout-test.sh`, codemap). Продуктовый код не менялся с `5d0a482`
  до PR #117: после него только тесты/скрипты/workflow/шаблоны/`AGENTS.md`/
  документация/CHANGELOG/codemap-доки; кандидат был `0.9.6-pre.5d0a482`.
  PR #117 (`fba3f4c`, head `c97cf95`) влил находки Kimi — продуктовый код
  теперь `5d0a482` + `internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}`, остальное — тесты/скрипты/доки/OpenSpec/
  CHANGELOG/codemap; CI PR #117 — 16/16, push-прогон `50285418582` success
  (12/12 jobs), `make ci` на `fba3f4c` — PASS; установлен
  `0.9.6-pre.fba3f4c` (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  бэкапы `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` и
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`);
  см. [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C12](C12-phase-7-kimi-fixes.md). Актуальный HEAD `dev` проверяй через
  `git rev-parse HEAD` и `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
  Код/тесты на `5d0a482`; `0a91117` —
  docs-only коммит поверх `5d0a482`, дерево кода не меняет. CI на
  промежуточном `3f43632` падал на `secrets` (2 литерала); исправлено в
  `5d0a482` (`gitleaks dir` rc0, `bash scripts/ci-local.sh secrets` по
  истории rc0, 1029 commits, no leaks).

## Ревью и остаточные риски

- **Arbiter:** PASS (0 blocker/major; 6 minor исправлены: порог shutdown,
  OAuth Browser stub, `release.yml` fallback старых тегов, CHANGELOG/
  versioning, soak settle, изоляция окружения в `parseCommand`).
- **Paladin:** PASS (2 LOW исправлены: LOW-1 scrub нового env-секрета, LOW-2
  runtime reload/conflict; повторная проверка PASS). На момент `5d0a482`
  оставался LOW: `DELETE /api/env` для OpenBao-only секрета при патологическом
  эхе значения в ошибке OpenBao; закрыт PR #117 (`c97cf95`/`fba3f4c`:
  pre-delete scrub, `internal/manager/secrets_delete_echo_test.go`).
- **Proctor:** PASS (0 блокеров). Остаточные Low: inline fallback workflow не
  тестирован напрямую; несколько `safelog`-веток без прямых тестов. Ручной
  негативный рост `queries` закрыт PR #117 (`scripts/tests/soak-test.sh`,
  normal/no-search/no-growth в воротах); OpenBao-only `DELETE /api/env` — см.
  Paladin.
- **Validator:** PASS. **Documenter-live:** PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Релиз/тег/публикация не выполнялись.
- **Ожидает:** повторная приёмка Kimi/Гермесом (вердикт после повтора ещё не
  получен); до PASS — стоп, релиз не выпускается. CI PR #113 — 16/16 на
  `0a91117`; push-прогон `ci.yml` на `dev` `a9935f3` — `50186291774` success.
  PR #114 (`532319b`), PR #115 (`089e9e8`), PR #116 (`90593a9`) и PR #117
  (`fba3f4c`, head `c97cf95`) влиты в `dev`; CI PR #115 — 16/16, push-прогон
  на `089e9e8` — `50206962051` success, `make ci` на `089e9e8` — PASS; CI
  PR #116 — 16/16, push-прогон на `90593a9` — `50211028254` success (12/12
  jobs); CI PR #117 — 16/16, push-прогон на `fba3f4c` — `50285418582` success
  (12/12 jobs), `make ci` на `fba3f4c` — PASS; см.
  [0011](../decisions/0011-phase-7-stability.md),
  [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [C11](C11-phase-7-stability.md), [C12](C12-phase-7-kimi-fixes.md).
