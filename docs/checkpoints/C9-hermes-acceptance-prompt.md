# Промт Гермесу/Kimi: повторная независимая приёмка фазы 7 и аудит кандидата перед релизом

> **Статус (2026-12-18, после PR #119):** промт сохраняется как история
> повторной приёмки и шаблон; в цикле PR #119 Kimi/Гермес **не запускались**
> (окно лимитов израсходовано; решение владельца 2026-12-18 19:36:
> «Делайте финальное ревью, аудит и проверку на мёртвый код без Кими. Если
> все ок - готовь релиз»). Повторная приёмка Kimi этап 2 не проводилась.
> Фактический HEAD `dev` — `7633118` (PR
> [#119](https://github.com/akrhin/mcprig/pull/119) merged
> 2026-12-18T17:53:26Z), кандидат на хосте — `0.9.6-pre.7633118`;
> продуктовый код = `5d0a482` + правки PR #117 + правки PR #119
> (`internal/config/secrets.go`, `internal/manager/{api,secrets}.go`,
> `internal/mcpserver/skills_downstream.go`), **не** `fba3f4c`. Финальные
> не-Kimi ревью/аудит на `6d5b7f0`: arbiter PASS, paladin PASS (остаточные
> pre-existing P3 не блокируют), janitor — мёртвого кода/хвостов нет.
> Владелец разрешил готовить релиз 0.9.6; тег/публикация не выполнялись.
> См. [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
> [C13](C13-phase-7-kimi-fixes-2.md).

> Этот файл — полный самодостаточный промт. Его передают аудитору
> (Гермес/Kimi) целиком, ничего не добавляя и не сокращая. Ссылка на запись
> этапа: [C9](C9-phase-7-acceptance.md),
> [C10](C10-phase-7-hermes-fixes.md), [C11](C11-phase-7-stability.md),
> [C12](C12-phase-7-kimi-fixes.md) и [C13](C13-phase-7-kimi-fixes-2.md);
> решения: [0009](../decisions/0009-phase-7-acceptance.md),
> [0010](../decisions/0010-phase-7-hermes-fixes.md),
> [0011](../decisions/0011-phase-7-stability.md),
> [0012](../decisions/0012-phase-7-kimi-fixes.md) и
> [0013](../decisions/0013-phase-7-kimi-fixes-2.md).

## 1. Роль, репозиторий и кандидат

Ты — независимый приёмочный аудитор (Гермес/Kimi) проекта **mcprig**. Твоя
задача — провести **повторную приёмку всего кандидата фазы 7** после первой
приёмки FAIL 2026-12-17, ревью Kimi и исправлений PR #113–#119 и вынести до
релиза вердикт **PASS** или **FAIL** с доказательствами. Ты не автор этой
фазы: ничего в кандидате не правишь и не «доводишь»; находишь и фиксируешь.
(Статус на 2026-12-18: повторная приёмка Kimi этап 2 не проводилась, решение
владельца — финальное не-Kimi ревью/аудит; см. блок статуса выше.)

- **Репозиторий:** `github.com/akrhin/mcprig` (локальный клон — каталог, из
  которого запущен агент; зафиксируй `git remote -v`, `git rev-parse HEAD`,
  `git status --porcelain`).
- **База:** `dev`. PR
  [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` **MERGED**
  2026-12-17T01:17:10Z: merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`,
  head `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` все 16 проверок
  `pass` (12 jobs `ci.yml` + 2 CodeQL + aggregate + dependency-review); на
  merge-коммите `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не
  триггерился на push в `dev`. Исправлено в `5d0a482`:
  `.github/workflows/ci.yml` теперь `on.push.branches: [master, dev]` (F-1),
  поэтому merge-коммиты `dev` проверяются.
  PR [#113](https://github.com/akrhin/mcprig/pull/113)
  `openchamber/phase-7-hermes-fixes` → `dev` **MERGED**
  2026-12-17T23:46:54Z: merge-коммит
  `a9935f311434366543dab016de2b80df503b6c50` (`a9935f3`), head
  `0a911170fdf4b1e9b7834bbc306b9096451c5a2f` (`0a91117`, docs-only),
  код-коммит `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` (`5d0a482`,
  `fix(phase-7): закрыть находки приёмки Гермеса F-1..F-5 и долги §7`).
  Все правки PR #113 уже в `dev`. После него в `dev` влиты PR
  [#114](https://github.com/akrhin/mcprig/pull/114)
  (`openchamber/phase-7-final-docs` → `dev`, **MERGED**
  2026-12-18T00:42:23Z: merge `532319bbfc901b4f0158393304f5545665c061f3`,
  head `95bc22f1fa6bbe99fd937370c1dd83feeabb3978`, docs-only; CI PR #114 —
  16/16 checks `pass`, push-прогон `ci.yml` на `dev` `532319b` — `50194751888`
  success), PR [#115](https://github.com/akrhin/mcprig/pull/115)
  (`openchamber/phase-7-stability` → `dev`, **MERGED**
  2026-12-18T02:08:37Z: merge `089e9e8c641bdb0dfbbd1e06fd715c5af2ac315a`,
  head `a4365277fec2d89c81ecb977b2a502f9ec1f7918`, стабилизация ворот/тестов;
  см. §2.9), PR [#116](https://github.com/akrhin/mcprig/pull/116)
  (`openchamber/phase-7-final-sync` → `dev`, **MERGED**
  2026-12-18T02:38:50Z: merge `90593a9a984b05a27e89519e33d36f033ad94659`,
  head `8884fa2b9cf863c5d59712b7c8624808d80d43da`, финальная синхронизация
  HDAE и ниты стабилизации; CI PR #116 — 16/16, push-прогон `50211028254`
  success, 12/12 jobs) и PR
  [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z: merge `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`
  (`fba3f4c`), head `c97cf95830422834054603181da5cddd6eecce54` (`c97cf95`),
  base `90593a9`, «fix(phase-7): закрыть находки Kimi — soak, login, OpenBao
  echo, skip-link, 40px, docs/codemap»; CI PR #117 — 16/16 checks `pass`,
  `ci.yml` run `50279495260`, `macos` прошёл после двух инфраструктурных
  отмен раннера по capacity, CodeQL и остальные jobs success; push-прогон
  `ci.yml` на `dev` `fba3f4c` — `50285418582` success, 12/12 jobs), PR
  [#118](https://github.com/akrhin/mcprig/pull/118)
  (`openchamber/phase-7-kimi-docs-sync` → `dev`, **MERGED**
  2026-12-18T12:00:42Z: merge `f63002236f4631cd957a52115ee82e54a00b9608`,
  head `97bba1e507c871d5cd28144c0d02ebec492ce115`, base `fba3f4c`, docs-only;
  CI PR #118 на `97bba1e` — 16/16 checks `pass`, `ci.yml` run `50288971241`,
  push-прогон `50290882368` success, 12/12 jobs) и PR
  [#119](https://github.com/akrhin/mcprig/pull/119)
  (`openchamber/phase-7-kimi-fixes-2` → `dev`, **MERGED**
  2026-12-18T17:53:26Z: merge `76331187ae3748b148f51d44171c463b967b9808`,
  head `242de2855c2ecdbdffcd336be2da878eb2b0bda5`, base `f630022`, «fix(phase-7):
  итоги повторной приёмки — env generic, Skills origin, Win98, release
  links»; CI PR #119 на `242de28` — 16/16 checks `SUCCESS`, `ci.yml` run
  `50352287474`, CodeQL `50352287242` (workflow-прогон `dependency-review`
  `50352287271` success); push-прогон `ci.yml` на `dev` `7633118` — `50354346965` success; коммит
  `242de28` test-only — Windows `rename`-причина в env long-тестах,
  `hasRenameCause`, focused 21 PASS, прод-код не менялся).
- **Кандидат:** фактический HEAD `dev` на момент приёмки. Зафиксируй
  `git rev-parse HEAD`, `git status --porcelain`, `git log --oneline
  1b129ef..HEAD`, `git diff --stat 5d0a482..HEAD`, `git diff --stat
  fba3f4c..HEAD` и **проверяй именно этот HEAD**. Разрешённый diff
  продуктового кода относительно `fba3f4c` — ровно до `7633118`:
  `internal/config/secrets.go` (long-first `***`, `ScrubSecrets` с
  `ReplaceAll` и порог 8 байт), `internal/manager/{api,secrets}.go`
  (env-scoped generic для короткого явно известного значения <8 байт в
  PUT/DELETE env и OpenBao pre-read: ответ/журнал/`remoteError`/`GET /api/env`,
  структурированные поля сохраняются) и `internal/mcpserver/skills_downstream.go`
  (`_meta.origin=live` для живых скиллов `skillsDir`, копия — `copy`); при
  этом сохранены правки PR #117 — `internal/manager/{api,secrets,ui}.go`
  (pre-delete scrub OpenBao-only `DELETE /api/env`, proxy-only `/login`
  lang/theme) и `web/{app.js,app.css,win98.css}` (skip-link не меняет
  SPA-маршрут и фокусирует `main#content`, цели 40 px включая мобильный
  Win98). Test-only `242de28` меняет только `internal/manager/api_phase2_test.go`
  (`hasRenameCause` для Windows `rename`: `Access is denied.` вместо
  `file exists`; прод-поведение не менялось, focused 21 PASS). Плюс
  не-продуктовые изменения PR #113–#119: тесты
  (`auth_off_proxy_test.go`, `secrets_delete_echo_test.go`,
  `fuzz_test.go`, `internal/config/secrets_test.go`,
  `internal/manager/{prompt_test,api_phase2_test,phase7_acceptance_test}.go`,
  `internal/mcpserver/{redact_test,skills_dir_quarantine_test}.go` и др.),
  скрипты (`scripts/gate.sh`, `scripts/release.sh`,
  `scripts/lib/release-changelog.sh`, `scripts/soak.sh`,
  `scripts/skills-protocol-test.py`, `scripts/tests/{soak-test,gate-timeout-test,release-changelog-links-test}.sh`,
  `scripts/acceptance/{gui-phase4,panel}.cjs`), `.github/workflows/ci.yml`,
  шаблоны PR, `AGENTS.md`, документация EN/RU (включая `panel.md`,
  `dev/{release,development}.md`), HDAE, `CHANGELOG.md`/`CHANGELOG.ru.md`,
  OpenSpec (`secrets`, `mcp-proxy`, `panel-api`, `panel-control-plane`),
  `.slim/codemap.json`, codemap-доки (включая `internal/manager/codemap.md`,
  `internal/config/codemap.md`, `internal/mcpserver/codemap.md`,
  `web/codemap.md`). PR #115 добавил `-timeout 20m`,
  `gate-timeout-test.sh` и e2e lifecycle; PR #116 — правки
  документации/HDAE/шаблонов, `install.md`/`versioning.md`, codemap и
  регрессию комментариев; PR #117 — находки Kimi и 21 проверку GUI (M2
  skip-link, Z3b 40 px, Z4); PR #118 — docs-only синхронизация; PR #119 —
  env generic, Skills origin, Win98 mobile, релизные ссылки CHANGELOG и
  документация/OpenSpec/codemap. Проверь `git diff --name-only 5d0a482..HEAD`:
  среди файлов допустимы только перечисленные правки; иной продуктовый
  код/конфиг вне списка — находка и основание не давать PASS. Актуальный
  HEAD `dev` всегда проверяй через `git rev-parse HEAD` и
  `gh api repos/akrhin/mcprig/git/ref/heads/dev`, а не по зашитому SHA. Если
  рабочее дерево грязное или фактический HEAD расходится с `dev` — это
  находка. Код и тесты воспроизводи из проверяемого HEAD (сборка и тесты на
  нём). На `7633118` продуктовый код — `5d0a482` + правки PR #117 + правки
  PR #119; это **не** `fba3f4c`. Кандидат на хосте: `0.9.6-pre.7633118`,
  собран из HEAD `7633118` командой
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.7633118"`,
  sha256 `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`,
  21 627 040 байт, `go version -m`: go1.27.5,
  `vcs.revision=76331187ae3748b148f51d44171c463b967b9808`,
  `vcs.modified=false`. Установленный бинарник проверен изолированно
  (`:9130`): 23 PASS/0 FAIL — MCP legacy/`2026-07-28`
  `initialize`/`tools/list` (10)/`invoke_command echo`, `skills/list`/
  `skills/get` для `skillsDir` с `_meta.origin=live`, env short PUT/DELETE —
  `500` generic без утечек, `panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0.
  Сервис active (panel PID 2966817, main 2966850 :9101, ha 2966854 :9102),
  `/healthz` 9088 — `{"sets":2,"status":"ok"}`, 9101/9102 ok, порты
  9088/9101/9102 слушают, `mcprig doctor` — `0 проблем`, журнал с 20:55:09
  ERROR=0/WARN=0; `registry.json`, `env.json`, `seed.json`, systemd-юниты
  совпадают с бэкапом. Бэкап бинарника:
  `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` (`0.9.6-pre.fba3f4c`,
  sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`),
  бэкап данных/юнита:
  `~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`
  (`registry.json`, `env.json`, `seed.json`, `config-env`, `systemd-user/…`,
  `mcprig`); откат — `cp -p
  ~/.local/bin/mcprig.bak-dev-pre-7633118-20261218 ~/.local/bin/mcprig &&
  systemctl --user restart mcprig.service` (данные/юнит — из бэкапа). Проверь
  фактически установленный бинарник, ворота на проверяемом HEAD и `make ci`
  сам.
- **PR и CI:** CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run
  `50183552455`, 12/12 jobs включая `macos`; CodeQL `50183552440`;
  `dependency-review` `50183552526`); на кодовом `5d0a482` (run
  `50166597591`): attempt 1 — 11 из 12 jobs `ci.yml` success, `macos`
  (job `154703334903`) отменён 2026-12-17T22:08:17Z после 15 мин без
  раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
  `dependency-review` (`50166597539`) success; rerun attempt 2 —
  `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs success; push-прогон на `dev` `a9935f3` — `50186291774`
  success, 12/12 jobs. PR #114 — 16/16, push-прогон `50194751888` success.
  PR #115 — 16/16 (`ci.yml` `50205439354`, CodeQL `50205439378`,
  `dependency-review` `50205439407`), push-прогон на `089e9e8` —
  `50206962051` success, 12/12 jobs, `make ci` на `089e9e8` — PASS.
  PR #116 — 16/16 (`ci.yml` `50209703965`, CodeQL `50209703922`,
  `dependency-review` `50209704012`), push-прогон на `90593a9` —
  `50211028254` success, 12/12 jobs. PR #117 — 16/16 (`ci.yml` run
  `50279495260`, head `c97cf95`, event `pull_request`; `macos` после двух
  инфраструктурных отмен раннера по capacity), push-прогон `ci.yml` на
  `dev` `fba3f4c` — `50285418582` success, 12/12 jobs (`docs`, `secrets`,
  `macos`, `acceptance`, `verify`, `windows`, `docker`, `web`, `vuln`,
  `lint`, `sandbox-e2e`, `contract-e2e`), `make ci` на слитом `dev`
  `fba3f4c` — PASS (lead, 14:26–14:33; все пакеты ok, docs-check/
  version-pins/release-docs/release-digests/gate-timeout/soak-test PASS,
  `GATE OK` / `CI LOCAL OK`). Kimi validator на дереве `c97cf95`: `make ci`
  rc0 (501 с), `bash scripts/gate.sh --full` rc0 (614 с), `panel.cjs` 40/40,
  `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px, Z4), `sandbox-e2e` 15/15,
  `contract-e2e` `E2E_AUTH=1`, deploy 23/0, Docker `slim`/`full`
  `IMAGE SMOKE OK`, focused `go test -race` rc0,
  `bash scripts/tests/soak-test.sh` rc0, мутация `FuzzCallbackQuery` no-op —
  FAIL; arbiter re-review — код/тесты закрыты, замечания по документации
  исправлены; все находки Kimi закрыты. PR #118 — docs-only синхронизация:
  16/16 (`ci.yml` `50288971241`, CodeQL `50288971237`, `dependency-review`
  `50288971145`), push-прогон `ci.yml` на `dev` `f630022` — `50290882368`
  success, 12/12 jobs. PR #119 — 16/16 checks `SUCCESS` (head `242de28`,
  `ci.yml` run `50352287474`, CodeQL `50352287242`; workflow-прогон
  `dependency-review` `50352287271` success), push-прогон
  `ci.yml` на `dev` `7633118` — `50354346965` success. Локально на `6d5b7f0`
  (до test-only `242de28`): `make ci` rc0 (439 с),
  `bash scripts/gate.sh --full` rc0 (613 с: `panel.cjs` 40/0,
  `gui-phase4.cjs` 21/0, `contract-e2e` `E2E_AUTH=1`, `sandbox-e2e` 15/15,
  deploy-matrix 23/0, Docker `slim`/`full` `IMAGE SMOKE OK`, soak PASS);
  `make ci` на слитом `dev` `7633118` rc0 (496 с), docs-check/
  release-docs-check v0.9.5/version-pins-test/release-docs-check-test/
  release-changelog-links-test/openspec validate (20 passed/0 failed)/
  codemap changes (`No changes detected.`) — rc0. Финальные не-Kimi ревью и
  аудит на `6d5b7f0`: arbiter PASS, paladin PASS (остаточные pre-existing
  P3: GET/Resolve-эхо короткого env через OpenBao, URL userinfo в
  `maskServer`, короткие серверные env/headers вне env API, refresh
  redirect; не блокируют), janitor — мёртвого кода/хвостов нет, P3
  docs/codemap исправлены, дубль нормализации `secretValue`/`scrubValueForm`
  оставлен. Kimi/Гермес в цикле PR #119 не запускались (окно лимитов
  израсходовано; решение владельца 2026-12-18 19:36); повторная приёмка
  Kimi этап 2 не проводилась.
  **Обязательно проверь сам:** `gh pr view 113`, `gh pr checks 113`,
  `gh run view 50186291774 --json status,conclusion,jobs`, `gh pr view 114`,
  `gh pr checks 114`, `gh pr view 115`, `gh pr checks 115`,
  `gh run view 50206962051 --json status,conclusion,jobs`, `gh pr view 116`,
  `gh pr checks 116`, `gh run view 50211028254 --json status,conclusion,jobs`,
  `gh pr view 117`, `gh pr checks 117`, `gh run view 50279495260 --json
  status,conclusion,jobs`, `gh run view 50285418582 --json
  status,conclusion,jobs`, `gh pr view 118`, `gh pr checks 118`,
  `gh pr view 119`, `gh pr checks 119`, `gh run view 50352287474 --json
  status,conclusion,jobs`, `gh run view 50354346965 --json
  status,conclusion,jobs` и CI на фактическом HEAD `dev`
  (`gh run list --branch dev --limit 1` и `gh run list --commit <HEAD>`);
  убедись, что все jobs, включая `secrets`, `macos`, `windows`, CodeQL,
  `docker`, `acceptance`, `sandbox-e2e`, `contract-e2e`, success на
  проверяемом HEAD либо что фактический HEAD отличается от `7633118` только
  не-продуктовыми изменениями (тесты/скрипты/документация/шаблоны) при
  зелёном прогоне на `7633118`. Красные или незавершённые checks на
  фактическом HEAD — FAIL по §4.1/§4.9: запиши, каких проверок не хватает,
  и верни FAIL/неполный вердикт. CI на промежуточном `3f43632` падал на
  `secrets` (gitleaks: 2 тестовых литерала); причина устранена в `5d0a482`,
  локально `gitleaks dir` rc0 и `bash scripts/ci-local.sh secrets` по истории
  (1029 commits) rc0, no leaks.
- **Релиз и статус приёмки:** `v0.9.5` — текущий опубликованный релиз;
  `master` не трогался и остаётся `1c12531`, тег/публикация не выпускались,
  CodeQL alert #173 остаётся open на `master@1c12531` до PR `dev` → `master`.
  Повторная приёмка Kimi этап 2 не проводилась: владелец 2026-12-18 19:36
  решил провести финальное ревью/аудит и проверку на мёртвый код без Kimi
  (окно лимитов израсходовано) и готовить релиз 0.9.6, если всё в порядке.
  Следующий шаг релиза — PR `dev` → `master`, затем `scripts/release.sh
  0.9.6`; владелец разрешил подготовку, но тег/публикация ещё не выполнены.
  Если промт всё же передаётся новому аудитору — до вердикта PASS релиз/тег/
  публикация не выполняются.

## 2. Контекст фазы 7 и исправлений (расширенная область проверки)

Фаза 7 — приёмка кандидата и закрытие всех долгов 0.9.5. Первая приёмка
Гермеса 2026-12-17 вернула FAIL (F-1..F-5 и пробелы §7); исправления внесены
в `5d0a482` (промежуточный `3f43632` заменён после gitleaks-фикса). Кандидат
содержит:

1. **Релизная гигиена и версионирование:** шапка `CHANGELOG.md` и
   `CHANGELOG.ru.md` — `Keep a Changelog 1.1.0, SemVer`;
   `scripts/release-docs-check.sh` проверяет шапку и пины
   `README.md`/`README.ru.md`/`docs/en|ru/install.md`/`deploy/README.md`/
   `server.json`; `scripts/lib/version-pins.sh` и `scripts/release.sh`
   поднимают `deploy/README.md` (девять файлов) и печатают дайджесты всех
   пяти тегов GHCR, включая плоский `X.Y.Z`; `scripts/lib/release-digests.sh`
   (общие функции дайджестов, используются `release.sh` и fallback'ом
   `release.yml` для старых тегов) и `scripts/tests/release-digests-test.sh`
   (офлайн stub `docker`: buildx ok, fallback manifest, invalid digest,
   unavailable, no docker, `report_images`) входят в `scripts/gate.sh`;
   `release.yml` пишет `dist/digests.txt`, дописывает раздел с дайджестами в
   заметки релиза и загружает ассет; `scripts/tests/release-docs-check-test.sh`
   — регрессия FAIL-случаев; `@sha256` override через
   `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` описан в `deploy/README.md` и
   `docs/en|ru/install.md`; `docs/en|ru/versioning.md` версионно-нейтральны
   (без `v0.9.5`, паритет 18 249/18 266 символа, 10/10 заголовков — F-4);
   долги `versioning.md` «Open since 0.9.5» закрыты; устаревшее упоминание
   `v0.9.5` в CHANGELOG исправлено.
2. **Docker-проверка:** `scripts/image-smoke.sh` собирает `slim`/`full` без
   публикации, проверяет `serve --version`, панель `/healthz` в контейнере,
   команду `HEALTHCHECK` образа и `npx -y cowsay hi` для `full`; `--scan`
   добавляет `scripts/image-scan.sh`; без `docker` — FAIL, не SKIP. Встроен
   в `scripts/gate.sh --full`, CI job `docker` всегда на PR/push в
   `master`/`dev` (path-фильтр убран), `scripts/ci-local.sh ci-image` вызывает
   его. База `slim` — `alpine:3.25`.
3. **C5/C6 и F-2/F-3/F-5 — панель, API, скиллы, CLI, GUI:** `AddServer`
   отбрасывает маску `***` в `oauth`/`env`/`headers` нового сервера; `/login`
   получил переключатели EN/RU и темы (`?theme=dark|light`, ссылки сохраняют
   прочие параметры, скрытые поля `lang`/`theme` переживают ошибку формы);
   проверка метода идёт до `loginEnabled()` в `handleLoginPage`/`handleLogin`
   (`internal/manager/api.go:653,679`, F-2): proxy-only `GET /login` — `404`
   с локализованной HTML-страницей и CSP, `POST`/`PUT /login` — `405`
   (`TestLoginMethodCheckedBeforeLoginEnabled`, `auth_off_proxy_test.go`);
   `startAuth` в `web/app.js` ловит ошибку `POST …/authorize`, показывает её
   в диалоге и `#errbar` и повторяет через 3 с; `item.Error` битого скилла в
   `/api/sets/<id>/skills` очищается scrub; отказ прав (`EACCES`) при правке
   скилла даёт `409` с `нет доступа` вместо `500`; browse отвечает `409` до
   поднятия upstream-сессии, когда все восемь сессий заняты; ответы `/api/*`
   несут `Cache-Control: no-store`; ошибки в `fail()`, env-логах, reload/
   conflict и новых env-секретах проходят `safelog.Value` (включая LOW-1
   `envSecrets`/`body.Value` и LOW-2 `scrubReloadSecrets`/`scrubReloadClient`);
   `startStatus` выставляет `PrewarmOnContact` только после `StartStatus`; CLI
   разбирает флаги один раз (`parseCommand` + `run*Config`); root-skip
   chmod-тесты заменены структурными сбоями; `sandbox-e2e` требует `--- PASS`
   для Go-тестов и проверяет `timeoutSec` песочницы (15 проверок);
   `contract-e2e` требует строку `--- PASS: TestContract`;
   `TestSandboxCallTimeout` — фикстура 12 с/порог 8 с (F-3); `web/index.html`
   обёртка `.table-scroll` + `web/app.css` `overflow-x: auto`; в
   `scripts/acceptance/gui-phase4.cjs` 21 проверка, включая M2 skip-link
   (сохранение SPA-маршрута и фокус на `main#content`), Z3b цели 40 px
   (включая мобильный Win98) и Z4 768 RU dark/light (F-5); proxy-only
   `/login` lang/theme (`TestLoginOffPageLangAndTheme`), pre-delete scrub
   OpenBao-only `DELETE /api/env` (`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
   `internal/manager/secrets_delete_echo_test.go`); `openspec/specs/panel-auth/spec.md`
   и `docs/en|ru/panel.md` обновлены.
4. **SEC-04 — решение владельца 2026-12-16 (`human-set`):**
   `MCPRIG_PROXY_SECRET` короче 32 символов пишет предупреждение при старте
   (`менеджер: MCPRIG_PROXY_SECRET короче 32 символов`), но **не запрещает
   старт**; лимитер 10 неудачных непустых попыток `x-mcp-proxy-secret` в
   минуту на адрес сокета из фазы 1 остаётся; код не менялся. Добавлен
   warn-тест `TestPhase7ShortProxySecretWarnsAndStarts`; `docs/en|ru/panel.md`
   описывает предупреждение и правило прокси перезаписывать/срезать
   присланный клиентом `x-mcp-proxy-secret`. Это решение владельца, а не
   дефект; проверь, что документация соответствует коду и не обещает запрет
   старта.
5. **Лимиты `search_tools` и журнал запросов:** `search_tools` проверяется
   `rateLimit` набора под парой `mcprig/search_tools` (отказ считается в
   `throttled`); суточный бюджет `queries-YYYY-MM-DD.jsonl` 64 MiB
   (`queryMaxDailyBytes`, значение `64 << 20`): строки сверх бюджета
   отбрасываются, считаются в `stats.dropped`, предупреждение пишется раз в
   день, после рестарта счёт байтов идёт с файла дня на диске;
   `internal/stats/queries_day_test.go` покрывает смену дня.
   `docs/en|ru/configuration.md` описывает оба факта.
6. **Fuzz, soak, lean:** fuzz-цели `FuzzConfigLoad` (`internal/config`),
   `FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` и
   `FuzzCallbackQuery` (`internal/oauth`); сиды — в `testdata/fuzz/<FuzzName>/`
   внутри пакета (`internal/{config,mcpserver,oauth}/testdata/fuzz/…`);
   `scripts/soak.sh` и `make soak` — нагрузочный soak на портах 21900–21999
   с метриками RSS/fd/threads/goroutines/файлов, порогами `SOAK_MAX_*`, JSON
   в `SOAK_OUT`, ненулевым кодом при ошибке/утечке; в обычный CI не входит;
   каждый MCP-воркер начинает с `search_tools`, затем проверка роста
   `queries-*.jsonl` и settle (count=1480 в прогоне 15 с на committed
   `5d0a482`: requests=31304, `validator-5d0a482-logs/soak.log`/`soak.json`);
   `scripts/tests/soak-test.sh` (normal rc0, no-search и no-growth rc1) идёт в
   `scripts/gate.sh`; описан в `docs/en|ru/dev/development.md`
   (секция «Fuzz and soak»/«Фаззинг и soak»). Алиасы
   `skillFrontmatter`/`skillResource` удалены, `skillEntry` использует
   `downstream.SkillFrontmatter`/`downstream.SkillResourceRef` напрямую;
   сигнатуры `namespaceSkill`/`diskManifest` сохранены, байты
   провода/`toollock` не менялись.
7. **HDAE и документация:** `docs/decisions/0009-phase-7-acceptance.md`,
   `docs/decisions/0010-phase-7-hermes-fixes.md`,
   `docs/decisions/0011-phase-7-stability.md`,
   `docs/checkpoints/C9-phase-7-acceptance.md`,
   `docs/checkpoints/C10-phase-7-hermes-fixes.md`,
   `docs/checkpoints/C11-phase-7-stability.md`,
   `docs/decisions/0012-phase-7-kimi-fixes.md`,
   `docs/checkpoints/C12-phase-7-kimi-fixes.md`, обновлённый
   `docs/CURRENT-GOAL.md` (PR #112 merged `1b129ef`, PR #113 merged
   `a9935f3` / head `0a91117` / код `5d0a482`, PR #114 merged `532319b`,
   PR #115 merged `089e9e8`, PR #116 merged `90593a9` / head `8884fa2`,
   PR #117 merged `fba3f4c` / head `c97cf95`, PR #118 merged `f630022`,
   PR #119 merged `7633118` / head `242de28`; продуктовый код = `5d0a482` +
   Kimi-правки PR #117 + правки PR #119; кандидат `0.9.6-pre.7633118` —
   ворота/установка/smoke PASS; CI PR #113 — 16/16, CI PR #114 — 16/16,
   CI PR #115 — 16/16, CI PR #116 — 16/16, CI PR #117 — 16/16, PR #118 —
   16/16, PR #119 — 16/16, push-прогоны `dev` — `50186291774`,
   `50194751888`, `50206962051`, `50211028254`, `50285418582`, `50290882368`,
   `50354346965` success; `make ci` на `089e9e8`, `fba3f4c` и `7633118`
   PASS; финальные не-Kimi ревью PASS, повторная приёмка Kimi этап 2 не
   проводилась, релиз 0.9.6 готовится — см. [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
   [C13](C13-phase-7-kimi-fixes-2.md)),
   записи «закрыто решением владельца 2026-12-16» по SEC-04 в
   `docs/decisions/0002-phase-1-security.md`,
   `docs/decisions/0008-phase-6-docs-lean.md`,
   `docs/checkpoints/C8-phase-6-docs-lean.md`; этот промт;
   `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]`; обновлённые
   EN+RU пары (`configuration.md`, `panel.md`, `dev/development.md`,
   `dev/release.md`, `install.md`, `upgrading.md`, `versioning.md`,
   `deploy/README.md`, `AGENTS.md`); `scripts/acceptance/README.md` (21
   проверка: M2 skip-link, Z3b 40 px, Z4), `codemap.md`; финальная
   синхронизация — шаблоны PR, `install.md`/`versioning.md` с `-timeout 20m`,
   `gate-timeout-test` с игнорированием комментариев. Документация/OpenSpec
   уточняют: `***` при создании сервера отбрасывается (сохранённые значения не
   перезаписываются), журналы панели/набора хранят полный контекст, путь и
   причину с маскировкой известных секретов; CHANGELOG отражает skip-link/40
   px, `/login` lang/theme, scrub echo и `soak-test.sh`. Далее PR #118
   (`f630022`, docs-only) и PR #119 (`7633118`) добавили/обновили
   [0013](../decisions/0013-phase-7-kimi-fixes-2.md)/[C13](C13-phase-7-kimi-fixes-2.md),
   `docs/CURRENT-GOAL.md` (PR #119 merged `7633118` / head `242de28`,
   кандидат `0.9.6-pre.7633118`), `panel.md`, `dev/{release,development}.md`,
   CHANGELOG (включая релизные ссылки), OpenSpec (`secrets`, `mcp-proxy`,
   `panel-api`, `panel-control-plane`) и промт; исторические 0009–0012/C9–C12
   помечены «Далее: PR #119, кандидат `0.9.6-pre.7633118`».
8. **Приёмка Гермеса 2026-12-17 и исправления `5d0a482`:** исторический
   вердикт FAIL 2026-12-17 сохранён в HDAE; gitleaks-фикс (2 тестовых
   литерала заменены на `strings.Repeat("s",24)`/`strings.Repeat("z",24)`) —
   в `5d0a482`. Находки:
   **F-1 (P1)** — `ci.yml` теперь `on.push.branches: [master, dev]`
   (merge-коммиты `dev` проверяются; PR #112 merged в `1b129ef`, CI на нём не
   запускался, на head `3be0349` — 16/16);
   **F-2 (P2)** — проверка метода `/login` до `loginEnabled()`, proxy-only
   `POST`/`PUT` → `405`, `GET /login` → `404` localized HTML+CSP, тесты
   `auth_off_proxy_test.go`;
   **F-3 (P2)** — `sandbox_timeout_test.go` 12 с/8 с, стабильность
   (внешний каталог `phase7-evidence/`): `phase7-evidence/f3-seq.log` 10/10 PASS, `f3-par-1..4.log`
   ×3 PASS (`.rc` 0), `sandbox-timeout-race10.log` 10/10 PASS; mutation:
   `sandbox-timeout-mutation.log` — FAIL `вызов не оборван по timeoutSec`,
   `TestSandboxCallTimeout (14.25s)`, rc1; `sandbox-timeout-restored.log` —
   PASS `sleep call elapsed 1.119059998s (limit 8s)`, rc0;
   **F-4 (P3)** — `versioning.md` без `v0.9.5`;
   **F-5 (P2)** — `.table-scroll`/`overflow-x: auto`, GUI Z4 768 RU
   dark/light; позднее в PR #117 добавлены M2 skip-link и Z3b 40 px,
   счётчики 21 (F-5 дал 19).
   Долги §7: `release-digests.sh` + `release-digests-test.sh` и `gate.sh`;
   fallback `release.yml` для старых тегов; `queries_day_test.go`;
   `cmd/mcprig/parsecommand_exec_test.go` (все ветки замыканий + субпроцессы
   serve/stdio/panel); soak `search_tools` + queries growth + settle;
   safelog-права и тесты (manager api env/CSRF/panic/OpenBao, oauth,
   downstream, httplisten, skills, cmd logs, LOW-1/LOW-2);
   `shutdown_test.go` (бюджет 2 с, предел 3 с, ретрай `EADDRINUSE`) с
   mutation FAIL: `shutdown-mutation.log`, `shutdown-20x.log` 20/20 PASS,
   `shutdown-load1..4.log/.rc` rc0; F-2 mutation: `f2-method-mutation.log`
   FAIL (404 vs 405), `f2-method-restored.log` PASS; gitleaks:
   `gitleaks-dir.log/.json`, `gitleaks-history-5d0a482.log` (1029 commits, no
   leaks); GUI O3 mutation FAIL/PASS.
9. **Стабилизация PR #115 и финальная синхронизация:** PR #115 merged
   `089e9e8` (head `a436527`, 2026-12-18T02:08:37Z) добавил `-timeout 20m` в
   `scripts/gate.sh` и `.github/workflows/release.yml`, регрессию
   `scripts/tests/gate-timeout-test.sh` (комментарии не считаются вызовами;
   откат → FAIL, удаление `-timeout` → FAIL), e2e lifecycle с явной пробой
   `GET /api/sets/<id>/servers`, дедлайнами 15 с/per-request 5 с,
   ограничением сборки/HTTP, закрытием fd `panel.log` и `close` с запасом
   сверх `DefaultShutdownBudget`. CI PR #115 — 16/16 checks `pass`
   (`ci.yml` run `50205439354`, CodeQL `50205439378`, `dependency-review`
   `50205439407`); push-прогон `ci.yml` на `dev` `089e9e8` — `50206962051`
   success (12/12 jobs, updated 02:16:29Z); `make ci` на `089e9e8` — PASS
   (5:09–5:15; lint 0 issues; gitleaks 1032 commits no leaks; docs-check/
   version-pins/release-docs-check/release-digests/gate-timeout PASS;
   `GATE OK` / `CI LOCAL OK`). Ревью PR #115: arbiter APPROVE, proctor
   SUFFICIENT, validator PASS. Финальная синхронизация влита PR #116
   (`openchamber/phase-7-final-sync` → `dev`, MERGED 2026-12-18T02:38:50Z:
   merge `90593a9`, head `8884fa2`): CHANGELOG EN/RU, `0011`/`C11`,
   обновления `0009`/`C9`/`0010`/`C10`/`CURRENT-GOAL`/промта, шаблоны PR,
   `install.md`/`versioning.md` с `-timeout 20m`, `codemap.md`, регрессия
   комментариев в `gate-timeout-test.sh`. CI PR #116 — 16/16 checks `pass`
   (`ci.yml` run `50209703965`, 12 jobs; CodeQL `50209703922`;
   `dependency-review` `50209704012`); push-прогон `ci.yml` на `dev`
   `90593a9` — `50211028254` success, 12/12 jobs. На `90593a9` продуктовый
   код не менялся с `5d0a482`.
10. **Исправления находок Kimi (PR #117, `fba3f4c`):** soak
   `scripts/soak.sh` гарантирует `search_tools` в начале каждого
   MCP-воркера и ненулевой код при отсутствии вызова/роста
   `queries-*.jsonl`; `scripts/tests/soak-test.sh` (normal/no-search/
   no-growth) в `scripts/gate.sh`; `FuzzCallbackQuery` проверяет
   наблюдаемый ответ и непустые доставленные ошибки (no-op мутация — FAIL);
   proxy-only `/login` заполняет `<html lang>` и учитывает
   `?theme=dark|light` (`TestLoginOffPageLangAndTheme`,
   `internal/manager/auth_off_proxy_test.go`); pre-delete scrub значения
   OpenBao-only секрета в ответе/журнале/`remoteError`
   (`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
   `internal/manager/secrets_delete_echo_test.go`); skip-link сохраняет
   SPA-маршрут и фокусирует `main#content`, цели 40 px включая мобильный
   Win98 (`web/app.js`, `web/app.css`, `web/win98.css`,
   `scripts/acceptance/gui-phase4.cjs` — 21 проверка, `panel.cjs` 40/40);
   документация EN/RU, OpenSpec, CHANGELOG и codemap уточнены (`***` при
   создании сервера отбрасывается, журналы с полным контекстом и
   маскировкой секретов). CI PR #117 — 16/16, push-прогон `50285418582`
   success (12/12 jobs), `make ci` на `fba3f4c` — PASS.
11. **Итоги повторной приёмки Kimi этапа 1 (PR #119, `7633118`):**
   env-scoped generic для короткого явно известного значения (<8 байт) в
   PUT/DELETE env и OpenBao pre-read: ответ, журнал, `remoteError` и
   `GET /api/env` получают общую причину
   `*** детали ошибки скрыты (короткий секрет)` без исходной/экранированной/
   внутри-токенной формы; структурированные поля env-ответа (`name`, `set`,
   `removed`, `source`, `partial`, `durabilityError`, `error`) и журнала
   (`msg`, `name`, `source`, `status`, `err`) сохраняются;
   `config.ScrubSecrets` снова long-first `***` (`ReplaceAll`), широкий
   инвентарь `env`/`headers` — порог 8 байт, prompt/browse/tools/skills/
   search/OAuth маскируют `***` на месте. Регрессии
   `TestScrubSecretsShortMasksOnlyValue`,
   `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
   `TestScrubCallToolResultShortSecretKeepsStructure`; paladin P3
   OpenBao-only `DELETE /api/env` для короткого pre-read закрыт тестами
   24/7/escaped/in-token/collision. Скиллы: живой скилл `skillsDir` отдаёт
   `_meta.origin=live` в `skills/list` и `skills/get` (копия — `copy`),
   `TestSkillsDirOriginListGet`; `scripts/skills-protocol-test.py` проверяет
   отсутствие `capabilities.logging` (28 PASS). GUI: Win98 mobile в Z3b/
   panel (`panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0), `web/codemap.md`.
   Релиз: `scripts/release.sh` + `scripts/lib/release-changelog.sh`
   обновляют секцию и блок ссылок CHANGELOG `[Unreleased]`/`[X.Y.Z]`,
   `scripts/tests/release-changelog-links-test.sh` в `scripts/gate.sh`/CI;
   обновлены OpenSpec, `panel.md`, `dev/{release,development}.md`,
   CHANGELOG EN/RU. Закрыты H-1 (`CURRENT-GOAL` #118 merged), H-2 (Win98
   mobile), H-3 (ссылки codemap), H-4 (история промта/C11); test-only
   `242de28` (`hasRenameCause`) прод-код не меняет. CI PR #119 — 16/16
   checks `SUCCESS`, push-прогон `50354346965` success, `make ci` на слитом
   `dev` `7633118` rc0 (496 с); финальные не-Kimi ревью на `6d5b7f0`:
   arbiter PASS, paladin PASS, janitor — мёртвого кода/хвостов нет; Kimi/
   Гермес не запускались (окно лимитов израсходовано, решение владельца
   2026-12-18 19:36), повторная приёмка Kimi этап 2 не проводилась; кандидат
   `0.9.6-pre.7633118` установлен и проверен (см. §1/§4.7). Релиз 0.9.6
   готовится; тег/публикация не выполнялись.

## 3. Обязательные субагенты

Приёмка **обязана** быть выполнена с привлечением субагентов; один агент не
может дать PASS. Запусти и собери результаты как минимум:

- **explorer** — структура diff кандидата против `1b129ef` (и история
  `b4a85c2..1b129ef` для PR #112), включая PR #117–#119 (`fba3f4c`,
  `f630022`, `7633118`) и test-only `242de28`, затронутые файлы/контракты,
  поиск расхождений «код ↔ документация ↔ тесты».
- **validator** — независимый прогон всех команд §4 (ворота, тесты, fuzz,
  soak smoke, Docker, docs-check, OpenSpec, codemap, release-digests-test,
  release-changelog-links-test), фиксирует точный SHA дерева, команды, rc,
  фрагменты логов.
- **paladin** — безопасность и угрозы: authn/authz (`/login`, proxy secret,
  OAuth, keys), маскирование секретов, `AddServer` маска `***`,
  `safelog`/log injection (включая LOW-1/LOW-2 и новый env-секрет),
  `Cache-Control: no-store`, `rateLimit` для `search_tools`, бюджет журнала,
  инъекции/обходы, отсутствие секретов в логах/выгрузках/артефактах;
  проверь, что `DELETE /api/env` для OpenBao-only после pre-delete scrub не
  светит значение в ответе/логе/`remoteError`
  (`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`, `internal/manager/secrets_delete_echo_test.go`),
  proxy-only `/login` lang/theme (`TestLoginOffPageLangAndTheme`) и
  env-scoped generic для короткого явно известного значения (<8 байт) в
  PUT/DELETE env и OpenBao pre-read (ответ/журнал/`remoteError`/`GET /api/env`
  дают общую причину `*** детали ошибки скрыты (короткий секрет)`,
  структурированные поля сохраняются; `config.ScrubSecrets` long-first `***`;
  широкий инвентарь 8 байт; тесты `TestScrubSecretsShortMasksOnlyValue`,
  `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
  `TestScrubCallToolResultShortSecretKeepsStructure` и 24/7/escaped/in-token/
  collision); учти остаточные pre-existing P3 (GET/Resolve-эхо короткого env
  через OpenBao, URL userinfo в `maskServer`, короткие серверные env/headers
  вне env API, refresh redirect) — они не блокируют.
- **arbiter** — архитектура и контракт: изменения поведения, совместимость
  API/конфига, полнота «все долги 0.9.5 закрыты», релизная гигиена и
  корректность `release.yml`/`release.sh`/`release-docs-check.sh`/
  `release-digests.sh`/`release-changelog.sh` (без запуска реального релиза),
  F-1 push `dev`, стабилизация PR #115 (`-timeout 20m`, e2e lifecycle),
  финальная синхронизация PR #116, исправления PR #117 (находки Kimi),
  PR #118 (docs-only) и PR #119 (env generic, Skills origin, Win98,
  релизные ссылки) и разрешённый diff продуктового кода относительно
  `5d0a482` ровно до `7633118`: `internal/config/secrets.go`,
  `internal/manager/{api,secrets}.go`, `internal/mcpserver/skills_downstream.go`
  плюс сохранённые правки PR #117 (`internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}`), отсутствие иного продуктового кода вне
  этого списка; test-only `242de28` меняет только
  `internal/manager/api_phase2_test.go`.
- **proctor** — тесты и регрессии: осмысленность новых/изменённых тестов,
  mutation evidence (что тест падает без исправления — проверь в отдельной
  временной копии, не в кандидате), отсутствие false-green (SKIP/no tests),
  флейки, `-race`, повторы; включая F-3, `shutdown_test.go`, O3, soak
  search_tools/queries growth + `scripts/tests/soak-test.sh`
  (normal/no-search/no-growth), M2 skip-link/Z3b 40 px и 21 GUI-проверку,
  `TestLoginOffPageLangAndTheme`, `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
  `FuzzCallbackQuery` (наблюдаемый ответ/непустые доставленные ошибки),
  `gate-timeout-test` (откат парсера комментариев/удаление `-timeout` →
  FAIL), e2e lifecycle под нагрузкой, а также PR #119:
  `TestScrubSecretsShortMasksOnlyValue`,
  `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
  `TestScrubCallToolResultShortSecretKeepsStructure`,
  `TestSkillsDirOriginListGet`, `TestPhase2EnvStorageErrorsLongValueKeepsContext`/
  `TestPhase2EnvDeletePartialFailure` (`hasRenameCause`),
  `release-changelog-links-test.sh` и его мутации.
- **documenter-live** — документация: `docs-check`, EN/RU паритет (заголовки
  1:1, `wc -m` ±5%), отсутствие неправды и выдуманных фактов в
  CHANGELOG/HDAE (`0013`/`C13`/`0012`/`C12`/`0011`/`C11`/`0010`/`C10`/`0009`/`C9`/`CURRENT-GOAL`/промт),
  `release-docs-check v0.9.5`, `version-pins-test`,
  `release-docs-check-test`, `release-changelog-links-test`,
  `release-digests-test`, `gate-timeout-test`, `openspec validate --all`,
  `codemap changes`; проверь, что `versioning.md` версионно-нейтрален,
  `configuration.md`/OpenSpec отражают отбрасывание `***` при создании сервера
  и env-scoped generic короткого значения, а `panel.md`/OpenSpec — логи с
  полным контекстом и замаскированными известными секретами; CHANGELOG
  содержит skip-link/40 px, env generic, Skills origin, релизные ссылки и
  эти уточнения; исторический FAIL documenter-live сохранён как история,
  повторное ревью — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major,
  4 minor закрыты; 2 P3-примечания); далее PR #119: 0013/C13 и HDAE-пометки
  «Далее: PR #119, кандидат `0.9.6-pre.7633118`».
- **fixer** — fixer запрещён на кандидате; допускается только во временной
  изолированной копии для воспроизведения находки и mutation evidence.
  Любая правка вердикта — за lead, не за Гермесом.

Каждый субагент обязан вернуть команду, код возврата и отрывок лога; отчёт
субагента без evidence не принимается. Ты синтезируешь результаты сам и
отвечаешь за итоговый вердикт.

**Недоступность провайдера:** если какой-либо обязательный субагент не
запускается из-за недоступности провайдера/модели (например, HTTP 429),
**явно сообщи это** в отчёте с текстом ошибки и не подменяй молча. **PASS без
выполнения §3 не выдаётся**: при отсутствии обязательного субагента верни
FAIL/неполный вердикт с причиной.

## 4. Что проверить (полный список)

### 4.1. Целостность кандидата и запрет релиза

- `git rev-parse HEAD`, `git status --porcelain`, `git branch --show-current`,
  `git log --oneline -5`, `git diff --stat 1b129ef..HEAD`; проверь, что
  изменённые файлы соответствуют §2 и нет посторонних/случайных правок.
  Код-коммит `5d0a482` (36 файлов): F-1..F-5, долги §7, gitleaks-фикс;
  `0a91117` (head PR #113) — docs-only коммит поверх `5d0a482`
  (HDAE/CHANGELOG/codemap), дерево кода на нём то же; PR #113 влит в `dev`
  merge-коммитом `a9935f3`. После него влиты PR #114 (`532319b`, docs-only,
  head `95bc22f`), PR #115 (`089e9e8`, head `a436527`: `-timeout 20m`,
  `gate-timeout-test.sh`, e2e lifecycle — 9 файлов, без продуктового кода),
  PR #116 (`90593a9`, head `8884fa2`: финальная синхронизация HDAE/промта,
  шаблоны, `install.md`/`versioning.md`, `gate-timeout-test.sh`, codemap —
  19 файлов, без продуктового кода), PR #117 (`fba3f4c`, head `c97cf95`,
  base `90593a9`: находки Kimi, 42 файла — `internal/manager/{api,secrets,ui}.go`,
  `web/{app.js,app.css,win98.css}`, тесты, `scripts/{gate,soak}.sh`,
  `scripts/tests/soak-test.sh`, `scripts/acceptance/{gui-phase4,panel}.cjs`,
  `docs/en|ru/*`, OpenSpec, CHANGELOG, codemap, `.github/workflows/ci.yml`),
  PR #118 (`f630022`, head `97bba1e`, docs-only), PR #119 (`7633118`, head
  `242de28`, base `f630022`: env generic, Skills origin, Win98 mobile,
  релизные ссылки; продуктовый код — `internal/config/secrets.go`,
  `internal/manager/{api,secrets}.go`, `internal/mcpserver/skills_downstream.go`;
  test-only `242de28` меняет `internal/manager/api_phase2_test.go`).
  Проверь `git diff --name-only 5d0a482..HEAD`: допустимы только
  тесты/скрипты/workflow/шаблоны/`AGENTS.md`/документация/CHANGELOG/OpenSpec/
  `.slim/codemap.json`/codemap-доки (`internal/config/codemap.md`,
  `internal/manager/codemap.md`, `internal/mcpserver/codemap.md`,
  `web/codemap.md`) и разрешённые Kimi-правки PR #117
  (`internal/manager/{api,secrets,ui}.go`: login-off lang/theme, pre-delete
  scrub OpenBao-only `DELETE /api/env`; `web/{app.js,app.css,win98.css}`:
  skip-link, 40 px targets) и PR #119 (`internal/config/secrets.go`,
  `internal/manager/{api,secrets}.go`: env-scoped generic, long-first `***`;
  `internal/mcpserver/skills_downstream.go`: `_meta.origin=live`), плюс их
  тесты; остальной продуктовый код (`internal/**/*.go` кроме `*_test.go` и
  перечисленных файлов, `cmd/**/*.go` кроме `*_test.go`, прочие
  `web/*.js|css|html`, `go.mod`, `go.sum`, `Dockerfile`, `.goreleaser.yaml`)
  остаётся равен `5d0a482`; разрешённый итоговый diff продуктового кода —
  ровно до `7633118` (не `fba3f4c`).
  На кодовом head `5d0a482` `node scripts/codemap.mjs changes --root ./` показывал
  12 изменённых файлов — это не дефект `5d0a482`: полный `codemap update` не
  был закоммичен в кодовом head; в docs-only коммите `0a91117` карты
  обновлены, на `7633118` `changes` чист (`No changes detected.`).
- Проверь исторические факты PR #112: merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`
  (HEAD базы), head `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` 16 проверок
  `pass`; на `1b129ef` прогонов CI не было (`ci.yml` тогда не триггерился на
  push в `dev`); в `5d0a482` `ci.yml` имеет `on.push.branches: [master, dev]`
  (F-1).
- `git tag --points-at HEAD` и `git log --oneline -3 master` — `master` и тег
  `v0.9.5` не тронуты, новых тегов нет.
- Убедись, что никто не запускал релиз/публикацию: нет новых GHCR/Docker Hub
  тегов, нет `gh release create`/загрузки ассетов, `deploy/README.md` и
  `server.json` указывают на `0.9.5`.

### 4.2. Сборка, полные ворота и CI-скрипты (локально)

Зафиксируй SHA и окружение (`go version`, `docker version`, свободные порты):

```bash
go build ./...
go vet ./...
go test ./... -race -count=1 -p 1 -timeout 20m
go test ./internal/manager -run 'TestLoginOffPageLangAndTheme|TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho|TestSetPromptShortEnvRefMasksOnlySchemaValues' -race -count=1
go test ./internal/config -run 'TestScrubSecretsShortMasksOnlyValue' -race -count=1
go test ./internal/mcpserver -run 'TestScrubCallToolResultShortSecretKeepsStructure|TestSkillsDirOriginListGet' -race -count=1
bash scripts/docs-check.sh
bash scripts/release-docs-check.sh v0.9.5
bash scripts/tests/version-pins-test.sh
bash scripts/tests/release-docs-check-test.sh
bash scripts/tests/release-changelog-links-test.sh
bash scripts/tests/release-digests-test.sh
bash scripts/tests/gate-timeout-test.sh
bash scripts/tests/soak-test.sh
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
make ci
```

`gate-timeout-test` внесён в `scripts/gate.sh` и проверяет `-timeout 20m` в
`scripts/gate.sh` и `.github/workflows/release.yml`; комментарии с
`run: go test`/`&& go test` не считаются вызовами. `soak-test.sh` проверяет
normal rc0 и мутации no-search/no-growth rc1; `release-changelog-links-test.sh`
в `scripts/gate.sh`/CI проверяет блок ссылок CHANGELOG; фокусный `go test -race`
покрывает `TestLoginOffPageLangAndTheme`,
`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
`TestSetPromptShortEnvRefMasksOnlySchemaValues`,
`TestScrubSecretsShortMasksOnlyValue`,
`TestScrubCallToolResultShortSecretKeepsStructure`,
`TestSkillsDirOriginListGet`.

Затем полные ворота **три раза подряд** (ловля флейков, Y4 40/40):

```bash
bash scripts/gate.sh --full   # прогон 1
bash scripts/gate.sh --full   # прогон 2
bash scripts/gate.sh --full   # прогон 3
```

Требования: rc=0 у всех команд; в `gate.sh --full` — `GATE OK (full)`,
`panel.cjs` — 40/40 (включая Y4), `gui-phase4.cjs` — 21/21 (M2 skip-link,
Z3b 40 px, O3 и Z4 768 RU dark/light, 768/768 без overflow), `contract-e2e` с
`E2E_AUTH=1`, `sandbox-e2e` — 15/15 PASS (без SKIP), deploy-matrix — 23/23
0 failed, `image-smoke` (Docker build + smoke) — PASS, `release-digests-test` —
PASS, `release-changelog-links-test` — PASS, `gate-timeout-test` — PASS,
`soak-test.sh` — PASS (normal rc0; no-search/no-growth rc1),
`TestLoginOffPageLangAndTheme`, `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
`TestSetPromptShortEnvRefMasksOnlySchemaValues`,
`TestScrubSecretsShortMasksOnlyValue`,
`TestScrubCallToolResultShortSecretKeepsStructure`,
`TestSkillsDirOriginListGet` — PASS.
Отдельно:

```bash
# отдельный contract-e2e требует поднятой парольной панели на E2E_BASE
# (по умолчанию http://127.0.0.1:9091), E2E_AUTH=1 и E2E_PASSWORD (E2E_USER,
# по умолчанию admin); проще взять прогон из gate.sh --full:
# E2E_BASE=http://127.0.0.1:<port> E2E_AUTH=1 E2E_PASSWORD=… bash scripts/contract-e2e.sh
bash scripts/sandbox-e2e.sh
MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh   # или из gate
bash scripts/image-smoke.sh
bash scripts/image-smoke.sh --scan  # если Trivy/сеть доступны; иначе явно пометить
```

Проверь, что `panel.cjs`/`gui-phase4.cjs`/`sandbox-e2e.sh`/`contract-e2e.sh`
не дают ложный успех на SKIP/`no tests to run` (guard'ы на месте и работают).

### 4.3. Документация, EN/RU и OpenSpec

- `bash scripts/docs-check.sh`: `links resolve`, `no personal paths`,
  `no orphans`, `language parity`, `anchors`, `doc freshness` — all ok, rc0.
- Kimi-исправления влиты PR #117 (`fba3f4c`, head `c97cf95`, base `90593a9`;
  CI PR #117 — 16/16 checks `pass`, push-прогон `50285418582` success, 12/12
  jobs, `make ci` на `fba3f4c` — PASS). Kimi validator на дереве `c97cf95`:
  `make ci` rc0 (501 с); `bash scripts/gate.sh --full` rc0 (614 с),
  `panel.cjs` 40/40, `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px, Z4),
  `sandbox-e2e` 15/15, `contract-e2e` `E2E_AUTH=1`, deploy-matrix 23/0,
  `IMAGE SMOKE OK`; focused `-race` rc0; `bash scripts/tests/soak-test.sh`
  rc0; мутация `FuzzCallbackQuery` no-op — FAIL; arbiter re-review — код/тесты
  закрыты, замечания по документации исправлены. Установлен
  `0.9.6-pre.fba3f4c` с бэкапами (см. §1, §4.7). Далее PR #118 (`f630022`,
  docs-only) и PR #119 (`7633118`, head `242de28`, base `f630022`) влиты в
  `dev`: CI PR #119 — 16/16 checks `SUCCESS` (`ci.yml` run `50352287474`,
  CodeQL `50352287242`; workflow-прогон `dependency-review` `50352287271`
  success), push-прогон
  `ci.yml` на `dev` `7633118` — `50354346965` success; локально на `6d5b7f0`
  `make ci` rc0 (439 с), `gate.sh --full` rc0 (613 с), `make ci` на слитом
  `dev` `7633118` rc0 (496 с); docs-check/release-docs-check v0.9.5/
  version-pins/release-docs-check-test/release-changelog-links-test/
  openspec validate `20 passed, 0 failed`/`codemap.mjs changes` (`No changes
  detected.`) — rc0. Установленный кандидат — `0.9.6-pre.7633118` (см. §1,
  §4.7); финальные не-Kimi ревью на `6d5b7f0`: arbiter PASS, paladin PASS
  (остаточные pre-existing P3 не блокируют), janitor — мёртвого кода/хвостов
  нет; Kimi не запускался (окно лимитов израсходовано, решение владельца
  2026-12-18 19:36), повторная приёмка Kimi этап 2 не проводилась. Прогоны
  ниже на `5d0a482` — исторические.
- Паритет EN/RU всех изменённых пар: заголовки 1:1 по числу и уровню,
  `wc -m` в пределах ±5%; проверь `configuration.md`, `panel.md`,
  `dev/development.md`, `dev/release.md`, `install.md`, `upgrading.md`,
  `versioning.md` (версионно-нейтральны: без `v0.9.5`, 18 249/18 266 символа,
  10/10 заголовков — F-4; и `CHANGELOG.md`/`CHANGELOG.ru.md` — зеркальность
  разделов и записей, без устаревшего «текущее состояние v0.9.5»).
- `docs/CURRENT-GOAL.md`, `docs/decisions/0009-phase-7-acceptance.md`,
  `docs/decisions/0010-phase-7-hermes-fixes.md`,
  `docs/decisions/0011-phase-7-stability.md`,
  `docs/decisions/0012-phase-7-kimi-fixes.md`,
  `docs/decisions/0013-phase-7-kimi-fixes-2.md`,
  `docs/checkpoints/C9-phase-7-acceptance.md`,
  `docs/checkpoints/C10-phase-7-hermes-fixes.md`,
  `docs/checkpoints/C11-phase-7-stability.md`,
  `docs/checkpoints/C12-phase-7-kimi-fixes.md`,
  `docs/checkpoints/C13-phase-7-kimi-fixes-2.md`: нет выдуманных фактов
  CI/ворот: локальные прогоны до коммита в `validator-final-logs/` — рабочее
  дерево HEAD `1b129ef` + незакоммиченные правки, не committed HEAD;
  ворота на чистом committed `5d0a482` PASS — логи во внешнем каталоге
  `validator-5d0a482-logs/` (`summary.txt`: `make ci` rc0 824 с,
  `golangci-lint v2.15.0` `0 issues.`, `gitleaks v8.30.1` 1029 commits
  ~41.61 MB `no leaks found`, `GATE OK`, `CI LOCAL OK`; `gate.sh --full` ×3
  rc0 780/599/528 с, `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0, Z4 768 RU
  dark/light 768/768, `sandbox-e2e` 15 PASS, `contract-e2e` `E2E_AUTH=1`
  PASS, deploy-matrix 23/0, Docker `IMAGE SMOKE OK`; отдельные ворота rc0:
  docs-check anchors 35, release-docs-check v0.9.5, version-pins,
  release-docs-check-test, release-digests, openspec `20 passed, 0 failed`,
  git diff --check, sandbox-e2e 20 с, standalone contract-e2e, fuzz ×4,
  soak 15 с/4 workers `SOAK OK: ... requests=31304 rps=1992.0 failures=0`,
  final-checks rc0, docker cleanup rc0); установка `0.9.6-pre.5d0a482` PASS
  (внешний каталог `validator-5d0a482-install/`; новый бэкап
  `20261218-014647-accept-0.9.6-pre.5d0a482/`, старый
  `20261218-001500-accept-0.9.6-pre.3f43632/` не тронут); gitleaks-проблема
  найдена CI на `3f43632` и исправлена в `5d0a482`: `gitleaks dir` rc0,
  history `ci-local.sh secrets` rc0, 1029 commits, no leaks; PR #112 merged
  с `1b129ef`/`3be0349`/16 проверок и 0 на merge-коммите; PR #113 merged
  `a9935f3` (head `0a91117`, код `5d0a482`): CI PR #113 на `0a91117` —
  16/16 checks `pass` (`ci.yml` run `50183552455`, 12/12 jobs включая
  `macos`; CodeQL `50183552440`; `dependency-review` `50183552526`); ранее
  на `5d0a482` run `50166597591` attempt 1 — 11/12 jobs `ci.yml` success,
  `macos` (job `154703334903`) отменён 2026-12-17T22:08:17Z без раннера
  (steps 0), CodeQL/`dependency-review` success; rerun attempt 2 —
  `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success; push-прогон `ci.yml` на `dev` `a9935f3` —
  `50186291774` success, 12/12 jobs; первая приёмка Гермеса FAIL 2026-12-17 сохранена;
  повторная приёмка этап 1 выявила находки (закрыты PR #117, затем PR #119;
  этап 2 не проводился по решению владельца 2026-12-18 19:36); повторное
  ревью documenter-live — PASS
  (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты;
  2 P3-примечания); первое ревью — FAIL (история)),
  есть ссылка на этот промт, SEC-04 — решение владельца `human-set`, релиз не
  выпускался. После PR #113 в `dev` влиты PR #114 (`532319b`, docs-only),
  PR #115 (`089e9e8`, стабилизация ворот/тестов; `make ci` на `089e9e8` —
  PASS, CI PR #115 — 16/16, push-прогон `50206962051` success) и PR #116
  (`90593a9`, head `8884fa2`, финальная синхронизация HDAE/промта и ниты;
  CI PR #116 — 16/16, push-прогон `50211028254` success, 12/12 jobs);
  на `90593a9` продуктовый код не менялся с `5d0a482`. PR #117 (`fba3f4c`,
  head `c97cf95`) влил находки Kimi: продуктовый код — `5d0a482` +
  `internal/manager/{api,secrets,ui}.go`, `web/{app.js,app.css,win98.css}`;
  CI PR #117 — 16/16, push-прогон `50285418582` success (12/12 jobs),
  `make ci` на `fba3f4c` PASS; установленный кандидат — `0.9.6-pre.fba3f4c`
  (sha256 `391005f1…f3082`, бэкапы
  `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` и
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`);
  HDAE `0012`/`C12` отражают эти факты и помечены «Далее: PR #119, кандидат
  `0.9.6-pre.7633118`». PR #119 (`7633118`, head `242de28`) влил итоги
  повторной приёмки этапа 1; установленный кандидат — `0.9.6-pre.7633118`
  (sha256 `46626ad8…c048a`, бэкапы
  `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` и
  `~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`);
  HDAE `0013`/`C13` отражают PR #119, финальные не-Kimi ревью и подготовку
  релиза 0.9.6 (тег/публикация не выполнялись).
- `docs/decisions/0002-phase-1-security.md`, `0008-...`, `C8-...`: SEC-04
  помечен «закрыто решением владельца 2026-12-16», нет старого
  `needs-decision` как открытого.
- `openspec validate --all` rc0, `docs/history/index.md` цел (если в него
  добавлялась строка) и нет битых ссылок.
- Сверь документацию с кодом по изменённой области: `configuration.md`
  (rateLimit/search_tools, 64 MiB queries, смена дня, `***` при создании
  сервера отбрасывается и не перезаписывает сохранённые значения), `panel.md`
  (`/login` switches, method-before-loginEnabled, proxy-only 404/405, <32 warn,
  proxy header strip, полный контекст/путь/причина в логах с маскировкой
  известных секретов; env-scoped generic для короткого явно известного
  значения <8 байт в PUT/DELETE env и OpenBao pre-read с сохранением
  структурированных полей; `config.ScrubSecrets` long-first `***`; широкий
  инвентарь `env`/`headers` — 8 байт), `dev/development.md` (fuzz/soak,
  image-smoke, release-digests-test, release-changelog-links-test, 21
  GUI-проверка, Win98 mobile), `dev/release.md`/`versioning.md`/`install.md`/
  `deploy/README.md` (digests, `@sha256`, 9 файлов, пины, fallback старых
  тегов, блок ссылок CHANGELOG при bump).
- `CHANGELOG.md`/`CHANGELOG.ru.md` `## [Unreleased]`: отражены все изменения
  фазы 7, исправления `5d0a482` (включая F-3), стабилизация PR #115
  (`-timeout 20m`, e2e lifecycle, `gate-timeout-test`), финальная
  синхронизация PR #116, Kimi-исправления (skip-link/M2, 40 px/Z3b,
  `/login` lang/theme, OpenBao-only DELETE echo, `soak-test.sh`), итоги PR
  #119 (env-scoped generic, long-first `***`, Skills `_meta.origin=live`,
  Win98 mobile, релизные ссылки CHANGELOG и `release-changelog-links-test`)
  и уточнения docs/OpenSpec (`***` при create отбрасывается; логи с полным
  контекстом и замаскированными секретами), без дублей и без записей о
  невыпущенном релизе; EN/RU паритет.

### 4.4. Fuzz и soak smoke

```bash
go test ./internal/config -run '^$' -fuzz '^FuzzConfigLoad$' -fuzztime=5s
go test ./internal/mcpserver -run '^$' -fuzz '^FuzzSearchQuery$' -fuzztime=5s
go test ./internal/oauth -run '^$' -fuzz '^FuzzOAuthStoreLoad$' -fuzztime=5s
go test ./internal/oauth -run '^$' -fuzz '^FuzzCallbackQuery$' -fuzztime=5s
bash scripts/tests/soak-test.sh
SOAK_DURATION=15 SOAK_WORKERS=4 SOAK_INTERVAL=1 SOAK_OUT="$PWD/.tmp/hermes-soak.json" bash scripts/soak.sh
```

(длительность smoke достаточна для проверки запуска/инструментов; полный soak
не заменяет приёмку). Зафиксируй rc, вердикт `SOAK OK/FAIL`, метрики, наличие
`search_tools` (count>0, failures=0), рост `queries-*.jsonl` (start→end) и
путь JSON; временный JSON убери после отчёта (или оставь вне репозитория и
укажи). Если `soak.sh` или fuzz не запускаются — P1/P2 с причиной; отсутствие
`search_tools`/роста queries — дефект. `scripts/tests/soak-test.sh` проверяет
normal rc0 и мутации no-search/no-growth rc1; `FuzzCallbackQuery` — наблюдаемый
ответ обработчика и непустые доставленные ошибки.

### 4.5. Безопасность и угрозы

Проверь отдельно по коду + живому стенду (paladin):

- `/login`: тема/язык сохраняются, `404` proxy-only отдаёт локализованную
  HTML-страницу без формы, `405` на `POST`/`PUT` до `loginEnabled()` (F-2);
  нет отражённого XSS в `lang`/`theme`/`next`/ошибках; CSP/заголовки на
  месте; `TestLoginOffPageLangAndTheme` покрывает lang/theme/404/405.
- `AddServer` с `***` не сохраняет маску в `registry.json`; маска в
  `POST /api/servers` не утекает в ответ; OAuth/env/headers маскируются.
- `Cache-Control: no-store` на всех `/api/*`, включая 404/500.
- `safelog.Value` на `err` в `fail()`, env-логах, reload/conflict и новых
  env-секретах (LOW-1/LOW-2): проверь CR/LF-инъекцию и отсутствие утечки
  значения (в тестах и, если возможно, на живом логе); проверь, что
  `DELETE /api/env` для OpenBao-only после pre-delete scrub не отдаёт значение
  в ответе/логе/`remoteError` (`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
  `internal/manager/secrets_delete_echo_test.go`).
- Env-scoped generic (PR #119): короткое явно известное значение (<8 байт) в
  PUT/DELETE env и OpenBao pre-read заменяет деталь ошибки в ответе, журнале,
  `remoteError` и `GET /api/env` общей причиной
  `*** детали ошибки скрыты (короткий секрет)` без исходной/экранированной/
  внутри-токенной формы; структурированные поля env-ответа (`name`, `set`,
  `removed`, `source`, `partial`, `durabilityError`, `error`) и журнала
  (`msg`, `name`, `source`, `status`, `err`) сохраняются; значения >=8 байт
  маскируются `***` (long-first, `ReplaceAll`), широкий инвентарь
  `env`/`headers` — порог 8 байт; prompt/browse/tools/skills/search/OAuth
  сохраняют `***` на месте. Регрессии
  `TestScrubSecretsShortMasksOnlyValue`,
  `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
  `TestScrubCallToolResultShortSecretKeepsStructure` и 24/7/escaped/in-token/
  collision для OpenBao DELETE. Учти остаточные pre-existing P3 (GET/Resolve-
  эхо короткого env через OpenBao, URL userinfo в `maskServer`, короткие
  серверные env/headers вне env API, refresh redirect) — не блокируют.
- `search_tools` под `rateLimit` (`mcprig/search_tools`), отказ `throttled`
  и 429/ошибка с текстом; `perTool` остаётся рабочим.
- `queries-*.jsonl` 64 MiB/сутки: лишние строки не пишутся, `stats.dropped`
  растёт, предупреждение логируется, поиск не блокируется, после рестарта
  файл не растёт сверх бюджета; права файлов 0600; смена дня — тест
  `TestQueriesLogBudgetResetsOnNextDay`.
- SEC-04: короткий `MCPRIG_PROXY_SECRET` — предупреждение, старт не
  запрещён, лимитер 10/мин работает (429 + Retry-After, общая корзина по
  адресу сокета, заголовок без секрета не затронут); документация не врёт.
- Секреты не попадают в логи/CHANGELOG/ответы/выгрузки; `make ci` gitleaks
  чистый по всей истории (на `5d0a482`: `gitleaks dir` rc0,
  `bash scripts/ci-local.sh secrets` rc0, 1029 commits, no leaks); `git grep`
  по добавленным строкам не находит токенов/ключей.
- Dockerfile/образы: нет секретов в слоях, `--scan` (если доступен) —
  HIGH/CRITICAL с исправимой версией валит.

### 4.6. Регрессии и mutation evidence

- Для ключевых исправлений проверь, что тест действительно ловит поломку
  (в отдельной временной копии репозитория: правку в кандидате не делай):
  `AddServer` маска `***` (`TestAddServerDropsMaskedValues`),
  `item.Error` scrub (`TestSetSkillsScrubsItemError`),
  `EACCES`→`409` (`TestSkillFsPermissionMapsToConflict`),
  browse precheck (`TestPhase2BrowseOpenAllBusyRejected`),
  `no-store` (`TestPhase7APIResponsesNoStore`),
  `safelog` (`TestPhase7FailAndEnvLogsSanitizeError` + новые
  `phase7_hermes_safelog_test.go`/`phase7_safelog_sites_test.go`/логи),
  `search_tools` rateLimit (`TestRateLimitCoversSearchTools`),
  queries бюджет (`TestQueriesLogRespectsDailyBudget`,
  `TestQueriesLogBudgetResetsOnNextDay`),
  login switches/proxy-only page (`TestLoginPageLanguageAndThemeSwitches`,
  `TestAuthOffWithCredentialsUsesModeNone`), F-2
  (`TestLoginMethodCheckedBeforeLoginEnabled`), `TestLoginOffPageLangAndTheme`
  (proxy-only `/login` lang/theme), `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`
  (pre-delete scrub OpenBao-only DELETE echo), F-3 timeout 12 с/8 с
  (`sandbox_timeout_test.go`, mutation/repeat-логи в
  `phase7-evidence/`), `startAuth` O3 в GUI,
  SEC-04 warn (`TestPhase7ShortProxySecretWarnsAndStarts`),
  `parseCommand` исполняющие кейсы/субпроцессы
  (`cmd/mcprig/parsecommand_exec_test.go`),
  digest/fallback (`scripts/tests/release-digests-test.sh`),
  `gate-timeout-test` (`scripts/tests/gate-timeout-test.sh`: удаление
  `-timeout 20m` и откат парсера комментариев → FAIL, мутации в отдельных
  временных копиях), `shutdown_test.go` (2 с/3 с, ретрай `EADDRINUSE`) с
  mutation FAIL, `scripts/tests/soak-test.sh` (normal/no-search/no-growth),
  GUI M2 skip-link/Z3b 40 px/O3/Z4 (21 проверка, включая Win98 mobile),
  `FuzzCallbackQuery` no-op mutation FAIL, env-scoped generic
  (`TestScrubSecretsShortMasksOnlyValue`,
  `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
  `TestScrubCallToolResultShortSecretKeepsStructure`,
  `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho` с 24/7/escaped/in-token/
  collision), Skills `_meta.origin=live` (`TestSkillsDirOriginListGet`),
  Windows `rename`-кроссплатформенность
  (`TestPhase2EnvStorageErrorsLongValueKeepsContext`/
  `TestPhase2EnvDeletePartialFailure`, `hasRenameCause`), релизные ссылки
  CHANGELOG (`scripts/tests/release-changelog-links-test.sh`).
- Проверь root-skip/структурные тесты (без `t.Skip` под root), race-тесты,
  reload race expected-refusal, timeout песочницы (12 с/8 с), `contract-e2e`
  guard, soak search_tools/queries growth, `TestLoginOffPageLangAndTheme`,
  `TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho`,
  `TestScrubSecretsShortMasksOnlyValue`,
  `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
  `TestScrubCallToolResultShortSecretKeepsStructure`,
  `TestSkillsDirOriginListGet`.
- Зафиксируй мутации/падающие тесты в ledger с evidence (команда, rc, лог).

### 4.7. Установка кандидата на хост и пользовательский сценарий

Это живая приёмка на хосте, где работает mcprig (если хост/сервисы
недоступны — явно напиши «не проверено — недоступно» и причину; PASS без
этого раздела невозможен). Кандидат на хосте (на момент передачи):
`0.9.6-pre.7633118` (sha256
`46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`,
21 627 040 байт, revision
`76331187ae3748b148f51d44171c463b967b9808`, go1.27.5,
`vcs.modified=false`), собран из HEAD `7633118` командой
`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.7633118"`;
продуктовый код — `5d0a482` + правки PR #117 + правки PR #119
(`internal/config/secrets.go`, `internal/manager/{api,secrets}.go`,
`internal/mcpserver/skills_downstream.go`); это **не** `fba3f4c`. Ворота и
установка выполнены (PASS): CI PR #119 — 16/16 checks `SUCCESS` (head
`242de28`, `ci.yml` run `50352287474`, CodeQL `50352287242`; workflow-прогон
`dependency-review` `50352287271` success), push-прогон `ci.yml` на `dev` `7633118`
— `50354346965` success; локально на `6d5b7f0` `make ci` rc0 (439 с),
`gate.sh --full` rc0 (613 с), `make ci` на слитом `dev` `7633118` rc0
(496 с); финальные не-Kimi ревью на `6d5b7f0`: arbiter PASS, paladin PASS
(остаточные pre-existing P3 не блокируют), janitor — мёртвого кода/хвостов
нет; Kimi/Гермес не запускались (окно лимитов израсходовано, решение
владельца 2026-12-18 19:36), повторная приёмка Kimi этап 2 не проводилась.
Установленный бинарник проверен изолированно (`:9130`): 23 PASS/0 FAIL —
MCP legacy/`2026-07-28` initialize/`tools/list` (10)/
`invoke_command echo`, `skills/list`/`skills/get` для `skillsDir` с
`_meta.origin=live`, env short PUT/DELETE — `500` generic без утечек,
`panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0; временные процессы/порты убраны.
Сервис active (panel PID 2966817, main 2966850 :9101, ha 2966854 :9102),
`/healthz` 9088 — `{"sets":2,"status":"ok"}`, 9101/9102 ok, порты
9088/9101/9102 слушают, `mcprig doctor` — `0 проблем`, журнал с 20:55:09
ERROR=0/WARN=0; `registry.json`, `env.json`, `seed.json`, systemd-юниты
совпадают с бэкапом. Бэкап бинарника:
`~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` (`0.9.6-pre.fba3f4c`,
sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`),
бэкап данных/юнита:
`~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`
(`registry.json`, `env.json`, `seed.json`, `config-env`, `systemd-user/…`,
`mcprig`); откат — `cp -p
~/.local/bin/mcprig.bak-dev-pre-7633118-20261218 ~/.local/bin/mcprig &&
systemctl --user restart mcprig.service` (данные/юнит — из бэкапа).
История установки `0.9.6-pre.5d0a482`, `3f43632`, `879e4e2` — в
[C10](C10-phase-7-hermes-fixes.md)/[C11](C11-phase-7-stability.md);
установка `0.9.6-pre.fba3f4c` — в [C12](C12-phase-7-kimi-fixes.md);
установка `0.9.6-pre.7633118`, бэкапы, smoke и подготовка релиза 0.9.6 — в
[C13](C13-phase-7-kimi-fixes-2.md). Но проверь фактически установленный
бинарник и ворота сам. При необходимости пересобери/переустанови из
фактического проверяемого HEAD (шаги 1–3):

1. **Сборка из проверяемого HEAD (опционально):** для установленного
   кандидата `0.9.6-pre.7633118` проверь `go version -m` (ожидается
   revision `76331187ae3748b148f51d44171c463b967b9808`, go1.27.5,
   `vcs.modified=false`; sha256 установленного —
   `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`) и
   `mcprig --version` = `0.9.6-pre.7633118`. Если пересобираешь или
   переустанавливаешь из фактического HEAD `dev` (он может отличаться от
   `7633118` docs-only коммитами), собери бинарник с
   `-X main.version=0.9.6-pre.<short фактического HEAD>` (не выдавай за
   релиз; формат — как в `docs/en/dev/release.md`); тогда `mcprig --version`
   = `0.9.6-pre.<short фактического HEAD>`, revision в `go version -m` =
   полный SHA фактического HEAD (не `7633118`), sha256 — от новой сборки.
   Сверь и зафиксируй, что продуктовый код фактического HEAD/дерева
   совпадает с `7633118` (то есть `5d0a482` + правки PR #117 + правки
   PR #119; **не** `fba3f4c`), а version/revision установленного бинарника
   соответствуют фактическому HEAD, из которого он собран.
2. **Бэкап и атомарная установка:** сохрани установленный бинарник,
   `registry.json`, `env`/`seed.json` панели и systemd-юнит в
   `$MCPRIG_DATA_DIR/backups/<timestamp>-accept-<version>/` (бэкап
   20261218-205449-accept-0.9.6-pre.7633118/ уже создан при установке
   `7633118`, бэкап бинарника
   `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` — тоже; прежние
   бэкапы сохраняются); поставь кандидата
   временным именем и атомарно `mv -f` на место (`~/.local/bin/mcprig`, если
   он там установлен — сверь `which mcprig` и юнит); `systemctl --user
   restart mcprig.service`; проверь `systemctl --user is-active
   mcprig.service` и журнал `journalctl --user -u mcprig.service -n 100
   --no-pager`.
3. **CLI и состояние:** `mcprig --version` (или `mcprig serve --version`,
   если бинарник не принимает `--version`; зафиксируй; для установленного
   кандидата `0.9.6-pre.7633118` ожидается `0.9.6-pre.7633118` с revision
   `7633118…`; если пересобирал/переустанавливал из фактического HEAD —
   `0.9.6-pre.<short фактического HEAD>` с revision = полный SHA
   фактического HEAD; сверь version/revision/sha256 установленного
   бинарника с фактическим HEAD/деревом), `mcprig doctor`
   (`итог: 0 проблем` или объясни),
   `mcprig status` (здоровье ok, 2 набора), `/healthz` панели и каждого
   набора, `ss -ltnp`/`ss -ltnup` — порты 9088/9101/9102 на месте, нет
   лишних/занятых чужих портов.
4. **Наборы и ключи:** перечисли `GET /api/state` / `mcprig status`; сделай
   stop/start каждого autostart-набора (или безопасный рабочий набор);
   проверь перезагрузку набора без перезапуска: кнопка/маршрут панели
   `POST /api/sets/<id>/reload` или SIGHUP процессу набора (отдельной
   команды `mcprig reload` в CLI нет — сверься с `docs/en|ru/cli.md`),
   подтверди в ответе/статусе `reloaded:true` (или `restartNeeded` без
   ошибки), а после reload — работающие порт, ключ и инструменты набора;
   проверь выдачу/работу ключа (без ключа — `401`, с ключом — `200`;
   создание/удаление временного ключа только если это безопасно и с
   уборкой), список переменных без значений.
5. **MCP-тулы:** по Streamable HTTP с ключом набора (`POST /mcp`) выполни
   `tools/list`, `list_servers`, `list_commands`, `search_tools`, а также
   `invoke_command` на `echo`-инструменте (из имеющегося набора или
   временного набора на свободном порту с фикстурой `testmcp`; после —
   останови и удали временный набор/сервер, порт освободи). Проверь
   `tools/call` `tools/list`/`search_tools` на ошибки формата и секреты в
   ответах.
6. **OAuth/TLS callback/redirect_uri + refresh:** на живом стенде, если он
   доступен (Keycloak/провайдер или `scripts/dev-real-set.sh`/живой набор с
   OAuth): проверь redirect_uri (`http(s)://<panel host>:<port>/oauth/callback`,
   `https` при собственном TLS панели, `MCPRIG_PUBLIC_URL` главнее), маршрут
   `/oauth/callback` (state, без сессии браузера), обмен кода и refresh
   (включая `offline_access`/роль Keycloak, если применимо), а также
   `mcprig doctor` и панель authorize-статус. На хосте фазы внешний
   OAuth/Keycloak-стенд отсутствует: известные локальные доказательства —
   TLS-панель `:9133` + stub AS `:9132` (`redirect_uri` https, DCR,
   callback 400 на неизвестный state/`access_denied`) и unit
   `go test ./internal/downstream -run TestOAuthFlowAgainstFakeAS -v -count=1`
   PASS (flow+refresh против fake AS); живой обмен кода и refresh через
   реального провайдера не проверялись. Если живого OAuth-провайдера нет —
   перечисли, что именно не проверено и почему; не выдумывай результат.
   TLS-панель (cert/key) проверь на временном инстансе, если возможно, без
   поломки рабочей.
7. **Панель и GUI EN/RU:** headless-браузер (Playwright или `panel.cjs`/
   `gui-phase4.cjs` + ручной обход) в EN и RU, темы dark/light (и w98, если
   доступно), ширины **1280**, **768** и **390** px (при возможности также
   375): страницы Overview, Sets, набор Overview/Servers/Tools/Search/
   Skills/Calls/Keys/Logs, All servers, Variables, Statistics, `/login` с
   переключателями EN/RU/темы, proxy-only страница-объяснение (GET 404,
   POST/PUT 405). Требования: нет ошибок консоли, нет 404 ассетов, нет
   горизонтального переполнения (включая Z4 768 RU dark/light), один видимый
   `h1`, skip-link сохраняет SPA-маршрут и переводит фокус на `main#content`
   (M2), `role="alert"`, видимый `:focus-visible`, клавиатурная навигация
   (Tab/Shift+Tab/Enter/Escape/стрелки в меню оформления), цели не меньше
   40 px (Z3b, по якорям проекта, включая мобильный Win98), GUI-обход
   `gui-phase4.cjs` — 21 проверка.
8. **Логи и здоровье:** в журнале панели/наборов после рестарта и сценария
   нет новых `ERROR`/`WARN`, нет `закрытие менеджера … signal: killed`,
   нет утечек секретов; `/healthz` зелёный.
9. **Уборка:** удали временные наборы/серверы/ключи/порты/контейнеры/
   каталоги, которые создал; останови временные инстансы; восстанови
   прежний бинарник из бэкапа, если lead не попросил оставить кандидата
   (зафиксируй решение и путь бэкапа). Оставь `mcprig.service` в рабочем
   состоянии (`systemctl --user is-active mcprig.service` → `active`).

### 4.8. Docker

- `bash scripts/image-smoke.sh`: сборка `slim` и `full`, `serve --version`,
  `/healthz` и `HEALTHCHECK`, `npx -y cowsay hi` — rc0, `IMAGE SMOKE OK`.
- `bash scripts/image-smoke.sh --scan` — если Trivy/сеть доступны; иначе
  явно пометь unavailable and why.
- Проверь `.github/workflows/ci.yml` job `docker`: без `if`-фильтра по
  путям, запускает `scripts/image-smoke.sh --scan`; `make ci-image` ведёт в
  тот же smoke; триггер `on.push.branches` включает `master` и `dev` (F-1).
  Образы/контейнеры после проверки убери (`docker rmi`/`rm` только созданные
  тобой `mcprig:ci-*`/`mcprig-smoke-*`).

### 4.9. CI (GitHub)

- **PR #112 (история):** `openchamber/phase-7-acceptance` → `dev` MERGED
  2026-12-17T01:17:10Z (merge
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`); на `3be0349` все 16 проверок
  `pass` (12 jobs `ci.yml` + 2 CodeQL + aggregate + `dependency-review`); на
  merge-коммите `1b129ef` прогонов CI не было, потому что `ci.yml` тогда не
  триггерился на push в `dev`; это исправлено в `5d0a482` (`on.push.branches:
  [master, dev]`).
- **PR #113–#119 (merged) и фактический HEAD `dev`:** PR #113
  `openchamber/phase-7-hermes-fixes` → `dev` **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`, код `5d0a482`). CI
  PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`,
  12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review`
  `50183552526`). После мержа push-прогон `ci.yml` на `dev` на `a9935f3` —
  `50186291774`, `conclusion=success`, 12/12 jobs (`macos`, `contract-e2e`,
  `acceptance`, `web`, `docs`, `vuln`, `windows`, `verify`, `docker`,
  `secrets`, `lint`, `sandbox-e2e`).
  PR #114 `openchamber/phase-7-final-docs` → `dev` **MERGED**
  2026-12-18T00:42:23Z (merge `532319b`, head `95bc22f`, docs-only): CI PR
  #114 — 16/16 checks `pass`, push-прогон `ci.yml` на `dev` — `50194751888`
  success. PR #115 `openchamber/phase-7-stability` → `dev` **MERGED**
  2026-12-18T02:08:37Z (merge `089e9e8`, head `a436527`): CI PR #115 — 16/16
  checks `pass` (`ci.yml` run `50205439354`, CodeQL `50205439378`,
  `dependency-review` `50205439407`); push-прогон `ci.yml` на `dev`
  `089e9e8` — `50206962051`, `conclusion=success`, 12/12 jobs, updated
  02:16:29Z; `make ci` на `089e9e8` — PASS (5:09–5:15). PR #116
  `openchamber/phase-7-final-sync` → `dev` **MERGED**
  2026-12-18T02:38:50Z (merge `90593a9`, head `8884fa2`, docs/HDAE-ниты):
  CI PR #116 — 16/16 checks `pass` (`ci.yml` run `50209703965`, 12 jobs;
  CodeQL `50209703922`; `dependency-review` `50209704012`); push-прогон
  `ci.yml` на `dev` `90593a9` — `50211028254`, `conclusion=success`, 12/12
  jobs. PR #117 `openchamber/phase-7-kimi-fixes` → `dev` **MERGED**
  2026-12-18T11:25:34Z (merge `fba3f4c`, head `c97cf95`, base `90593a9`):
  CI PR #117 на `c97cf95` — 16/16 checks `pass` (`ci.yml` run `50279495260`;
  `macos` прошёл после двух инфраструктурных отмен раннера по capacity;
  CodeQL/analyze и остальные jobs, включая `docker`, `acceptance`,
  `contract-e2e`, `sandbox-e2e`, success); push-прогон `ci.yml` на `dev`
  `fba3f4c` — `50285418582`, `conclusion=success`, 12/12 jobs (`docs`,
  `secrets`, `macos`, `acceptance`, `verify`, `windows`, `docker`, `web`,
  `vuln`, `lint`, `sandbox-e2e`, `contract-e2e`); `make ci` на слитом `dev`
  `fba3f4c` — PASS (14:26–14:33). PR #118 `openchamber/phase-7-kimi-docs-sync`
  → `dev` **MERGED** 2026-12-18T12:00:42Z (merge `f630022`, head `97bba1e`,
  base `fba3f4c`, docs-only): CI PR #118 на `97bba1e` — 16/16 checks `pass`
  (`ci.yml` run `50288971241`, CodeQL `50288971237`, `dependency-review`
  `50288971145`); push-прогон `ci.yml` на `dev` `f630022` — `50290882368`,
  `conclusion=success`, 12/12 jobs. PR #119
  `openchamber/phase-7-kimi-fixes-2` → `dev` **MERGED**
  2026-12-18T17:53:26Z (merge `7633118`, head `242de28`, base `f630022`,
  «fix(phase-7): итоги повторной приёмки — env generic, Skills origin,
  Win98, release links»): CI PR #119 на `242de28` — 16/16 checks `SUCCESS`
  (`ci.yml` run `50352287474`, CodeQL `50352287242`; workflow-прогон
  `dependency-review` `50352287271` success; `verify`, `macos`, `windows`,
  `lint`, `vuln`, `secrets`, `docs`, `web`, `acceptance`, `sandbox-e2e`,
  `contract-e2e`, `docker`, `analyze (go)`, `analyze (javascript-typescript)`,
  `CodeQL`, `review`); push-прогон
  `ci.yml` на `dev` `7633118` — `50354346965`, `conclusion=success`;
  `make ci` на слитом `dev` `7633118` — rc0 (496 с). Для фактического
  HEAD `dev` на момент приёмки проверь `gh pr view 113`, `gh pr checks 113`,
  `gh run view 50186291774 --json status,conclusion,jobs`, `gh pr view 114`,
  `gh pr checks 114`, `gh pr view 115`, `gh pr checks 115`,
  `gh run view 50206962051 --json status,conclusion,jobs`, `gh pr view 116`,
  `gh pr checks 116`, `gh run view 50211028254 --json status,conclusion,jobs`,
  `gh pr view 117`, `gh pr checks 117`, `gh run view 50279495260 --json
  status,conclusion,jobs`, `gh run view 50285418582 --json
  status,conclusion,jobs`, `gh pr view 118`, `gh pr checks 118`, `gh pr view
  119`, `gh pr checks 119`, `gh run view 50352287474 --json
  status,conclusion,jobs`, `gh run view 50354346965 --json
  status,conclusion,jobs`, `gh run list --branch dev --limit 1` и
  `gh run list --commit <HEAD>`;
  убедись, что все jobs, включая `secrets`, `macos`, `windows`, CodeQL,
  `docker`, `acceptance`, `sandbox-e2e`, `contract-e2e`, зелёные на
  проверяемом HEAD либо что фактический HEAD отличается от `7633118` только
  не-продуктовыми изменениями (тесты/скрипты/документация/шаблоны/OpenSpec)
  при зелёном прогоне на `7633118`. Точные SHA/run id/кандидат не
  выдумывать — фиксируй только фактически проверенные `gh` значения.
  Красные/незавершённые checks
  на фактическом HEAD — FAIL по §4.1/§4.9. Ранее на `5d0a482` (run
  `50166597591`): attempt 1 — 11 из 12
  jobs `ci.yml` success (`verify`, `lint`, `vuln`, `secrets`, `docs`, `web`,
  `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `windows`),
  `macos` (job `154703334903`) отменён 2026-12-17T22:08:17Z после 15 мин без
  назначенного раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
  `dependency-review` (`50166597539`) success; `gh run rerun 50166597591
  --failed` → attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. CI на промежуточном `3f43632` падал на
  `secrets`; фикс в
  `5d0a482` (`gitleaks dir` rc0, history `ci-local.sh secrets` rc0, 1029
  commits, no leaks).
  Исторически на PR #112/`d4ceb07`/`3be0349` — 16 проверок `pass` (12 jobs
  `ci.yml`: `verify`, `macos`, `windows`, `lint`, `vuln`, `secrets`, `docs`,
  `web`, `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`; CodeQL
  `analyze (go)` + `analyze (javascript-typescript)` + aggregate; `review` /
  `dependency-review`); первая попытка `macos` на `d4ceb07` была cancelled
  через 15m1s из-за инфраструктуры GitHub (job `153928001268`), после
  `gh run rerun 49940796293 --failed` `macos` прошёл success за 8m46s (job
  `153936538802`). `dependabot-automerge` для обычного PR не запускается.
  Подтверди фактические run id, длительности, статусы на проверяемом HEAD;
  `macos`, `windows`, CodeQL и `docker` обязательны.
- Если checks на фактическом HEAD не завершены/красные или расходятся с
  заявленным списком — это не PASS: запиши, каких проверок не хватает, и
  верни FAIL/неполный вердикт с точным перечнем.
- Проверь, что CI не содержит дыр (path-фильтр Docker убран, `docker` не
  пропускается на push в `master`/`dev`, `ci.yml` триггерится на push в
  `dev` — F-1, release-workflow не запускался).

## 5. Формат находок и вердикта

Каждая находка — отдельная запись:

```
ID: H-<номер>
Severity: P1 | P2 | P3
Title: <кратко>
file:line: <точный путь:строка> (или шаг воспроизведения, если не код)
Воспроизведение: <команда/шаги, окружение, SHA>
Ожидалось / Фактически: <конкретно; для чисел — значения и механизм>
Evidence: <фрагмент вывода/лога, rc, ссылка на лог вне репозитория>
Предлагаемое исправление: <кратко, без правки кандидата>
Блокер релиза: да/нет
```

- **P1** — блокер релиза: дыра безопасности/утечка секретов/потеря данных,
  красные ворота/CI, сломанный пользовательский сценарий, ложный успех
  (SKIP/`no tests to run` как PASS), расхождение документации с кодом в
  наблюдаемом поведении, невыполненное требование фазы 7, невозможность
  воспроизвести установленную сборку из HEAD.
- **P2** — серьёзный дефект, требующий исправления до релиза или явного
  решения владельца (флейк, неполное покрытие, неточность документации не в
  критичном месте, неполная уборка, отсутствие проверки живого стенда).
- **P3** — мелочь/стилистика/улучшение, не блокирует релиз.

Итог — отдельный блок в начале и конце отчёта:

- **Вердикт: PASS или FAIL** (при любой P1 — только FAIL; если что-то не
  проверено из-за недоступности — явно перечисли и реши, достаточно ли этого
  для PASS; для релиза требуется полная проверка; **PASS без выполнения §3 —
  в том числе при 429 у субагента — запрещён, это FAIL/неполный вердикт**).
- **Проверяемое дерево:** SHA, ветка, грязное/чистое, PR/URL.
- **Команды и результаты:** таблица «команда | rc | время | итог/фрагмент»
  по всем §4.
- **Findings ledger:** все P1/P2/P3 (или «не найдено» с перечнем
  проверенного).
- **Не проверено / недоступно:** список с причинами (например, живой
  OAuth-провайдер, Trivy-сеть, 429 провайдера у субагента).
- **Уборка и откат:** что удалено, какой бэкап и где лежит, состояние
  `mcprig.service` после приёмки.
- **Рекомендация по релизу:** можно ли выпускать тег/релиз после устранения
  находок; напоминание: релиз выпускает владелец/lead после PASS, не Гермес.

## 6. Запреты и правила

- **Запрещено:** выпускать релиз/тег/публикацию (`git tag`, `git push`
  тега/`master`, `gh release create`, `docker push`, GHCR/Docker Hub),
  править `master`, коммитить/пушить/править файлы кандидата, «чинить»
  находки в кандидате до вердикта, удалять чужие наборы/бэкапы/контейнеры,
  публиковать отчёт во внешние каналы, выдумывать результат непроверенного.
- **Разрешено:** читать репозиторий и логи, запускать ворота/тесты/fuzz/soak
  smoke/Docker-smoke, поднимать временные инстансы/наборы/контейнеры на
  свободных портах вне рабочих, устанавливать кандидата на хост по
  процедуре §4.7 с бэкапом и возвратом, писать временные evidence-файлы вне
  репозитория (`mktemp -d`), отвечать отчётом в чат (и, если попросят,
  положить отчёт файлом вне репозитория или по указанному пути).
- После проверки **убери за собой**: временные каталоги, наборы, ключи,
  контейнеры/образы `mcprig:ci-*`, фоновые процессы; проверь,
  `mcprig.service` активен и хост не сломан; сообщи, что убрано.
- Если субагент недоступен/упал (включая 429 провайдера) — запиши это явно в
  отчёт с ошибкой и не подменяй молча; **PASS без §3 не выдаётся**.
- В отчёте используй только проверяемые факты и точные значения; всё
  непроверенное помечай «не проверено» с причиной.
- Повторная приёмка Kimi этап 2 не проводилась (окно лимитов израсходовано;
  решение владельца 2026-12-18 19:36 — финальное не-Kimi ревью/аудит без
  Kimi, финальные ревью на `6d5b7f0`: arbiter PASS, paladin PASS, janitor —
  мёртвого кода/хвостов нет). Владелец разрешил готовить релиз 0.9.6;
  тег/публикация не выполнялись. Если промт передаётся новому аудитору — до
  вердикта PASS релиз/тег/публикация не выполняются.

**Верни: вердикт PASS/FAIL, полный отчёт по §5 и подтверждение уборки.**
(Статус 2026-12-18: промт не запускался повторно; факты PR #119 — см. блок
статуса в начале и [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
[C13](C13-phase-7-kimi-fixes-2.md).)
