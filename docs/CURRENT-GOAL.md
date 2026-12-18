# Текущий этап

**Статус:** фаза 7 плана исправления аудита 2026-12-15 влита в `dev`
восемью PR:

- PR [#112](https://github.com/akrhin/mcprig/pull/112)
  (`openchamber/phase-7-acceptance` → `dev`, **MERGED**
  2026-12-17T01:17:10Z): merge-коммит
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` — 16/16 проверок
  `pass`; на merge-коммите CI не запускался, потому что `ci.yml` тогда не
  триггерился на push в `dev` (исправлено F-1 в `5d0a482`).
- PR [#113](https://github.com/akrhin/mcprig/pull/113)
  (`openchamber/phase-7-hermes-fixes` → `dev`, **MERGED**
  2026-12-17T23:46:54Z): merge-коммит
  `a9935f311434366543dab016de2b80df503b6c50` (`a9935f3`), head
  `0a911170fdf4b1e9b7834bbc306b9096451c5a2f` (`0a91117`, docs-only),
  код-коммит `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` (`5d0a482`).
  CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`,
  12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review`
  `50183552526`); push-прогон `ci.yml` на `dev` `a9935f3` — `50186291774`
  success, 12/12 jobs. Ранее на `5d0a482` run `50166597591`: attempt 1 —
  11/12 jobs, `macos` отменён без раннера (steps 0), rerun attempt 2 —
  `conclusion=success`, все 12 jobs success.
- PR [#114](https://github.com/akrhin/mcprig/pull/114)
  (`openchamber/phase-7-final-docs` → `dev`, **MERGED**
  2026-12-18T00:42:23Z): merge-коммит
  `532319bbfc901b4f0158393304f5545665c061f3` (`532319b`), head
  `95bc22f1fa6bbe99fd937370c1dd83feeabb3978` (`95bc22f`) — docs-only
  синхронизация HDAE и промта Гермеса; CI PR #114 — 16/16 checks `pass`;
  push-прогон `ci.yml` на `dev` `532319b` — `50194751888`,
  `conclusion=success`.
- PR [#115](https://github.com/akrhin/mcprig/pull/115)
  (`openchamber/phase-7-stability` → `dev`, **MERGED**
  2026-12-18T02:08:37Z): merge-коммит
  `089e9e8c641bdb0dfbbd1e06fd715c5af2ac315a` (`089e9e8`), head
  `a4365277fec2d89c81ecb977b2a502f9ec1f7918` (`a436527`,
  `fix(gates): стабилизировать таймауты и e2e lifecycle под нагрузкой`).
  CI PR #115 — 16/16 checks `pass` (`ci.yml` run `50205439354`, CodeQL
  run `50205439378`, `dependency-review` run `50205439407`); push-прогон
  `ci.yml` на `dev` `089e9e8` — `50206962051`, `conclusion=success`,
  12/12 jobs. `make ci` на слитом `dev` `089e9e8` — PASS (exit 0,
  5:09–5:15; `golangci-lint` 0 issues, `gitleaks` 1032 commits no leaks,
  `go test -race -p 1` все пакеты ok, docs-check/version-pins/
  release-docs-check/release-digests/gate-timeout PASS, `GATE OK` /
  `CI LOCAL OK`). Ревью PR #115: arbiter APPROVE, proctor SUFFICIENT,
  validator PASS.
- PR [#116](https://github.com/akrhin/mcprig/pull/116)
  (`openchamber/phase-7-final-sync` → `dev`, **MERGED**
  2026-12-18T02:38:50Z): merge-коммит
  `90593a9a984b05a27e89519e33d36f033ad94659` (`90593a9`), head
  `8884fa2b9cf863c5d59712b7c8624808d80d43da` (`8884fa2`, «docs(phase-7):
  финальная синхронизация HDAE и ниты стабилизации»). CI PR #116 на
  `8884fa2` — 16/16 checks `pass` (`ci.yml` run `50209703965`, 12/12 jobs;
  CodeQL run `50209703922`; `dependency-review` run `50209704012`); push-прогон
  `ci.yml` на `dev` `90593a9` — `50211028254`, `conclusion=success`,
  12/12 jobs. PR #116 меняет документацию/HDAE, CHANGELOG, шаблоны PR,
  `install.md`/`versioning.md`, `gate-timeout-test.sh` и codemap; на
  committed `dev` `90593a9` продуктовый код не менялся с `5d0a482`.
- PR [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z): merge-коммит
  `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7` (`fba3f4c`), head
  `c97cf95830422834054603181da5cddd6eecce54` (`c97cf95`, base `90593a9`,
  «fix(phase-7): закрыть находки Kimi — soak, login, OpenBao echo,
  skip-link, 40px, docs/codemap»). CI PR #117 на `c97cf95` — 16/16 checks
  `pass` (`ci.yml` run `50279495260`; `macos` прошёл после двух
  инфраструктурных отмен раннера по capacity; CodeQL и остальные jobs,
  включая `docker`, `acceptance`, `contract-e2e`, `sandbox-e2e`, success).
  Push-прогон `ci.yml` на `dev` `fba3f4c` — `50285418582`,
  `conclusion=success`, 12/12 jobs. `make ci` на слитом `dev` `fba3f4c` —
  PASS (все пакеты ok, docs-check/version-pins/release-docs/release-digests/
  gate-timeout/soak-test PASS, `GATE OK` / `CI LOCAL OK`; lead, 14:26–14:33).
- PR [#118](https://github.com/akrhin/mcprig/pull/118)
  (`openchamber/phase-7-kimi-docs-sync` → `dev`, **MERGED**
  2026-12-18T12:00:42Z): merge-коммит
  `f63002236f4631cd957a52115ee82e54a00b9608` (`f630022`), head
  `97bba1e507c871d5cd28144c0d02ebec492ce115` (`97bba1e`), base `fba3f4c`;
  docs-only синхронизация HDAE и промта Гермеса. CI PR #118 на `97bba1e` —
  16/16 checks `pass` (`ci.yml` run `50288971241`; CodeQL run
  `50288971237`; `dependency-review` run `50288971145`); push-прогон
  `ci.yml` на `dev` `f630022` — `50290882368`, `conclusion=success`,
  12/12 jobs.
- PR [#119](https://github.com/akrhin/mcprig/pull/119)
  (`openchamber/phase-7-kimi-fixes-2` → `dev`, **MERGED**
  2026-12-18T17:53:26Z): merge-коммит
  `76331187ae3748b148f51d44171c463b967b9808` (`7633118`), head
  `242de2855c2ecdbdffcd336be2da878eb2b0bda5` (`242de28`), base `f630022`,
  «fix(phase-7): итоги повторной приёмки — env generic, Skills origin,
  Win98, release links». CI PR #119 на `242de28` — 16/16 checks `SUCCESS`
  (`verify`, `macos`, `windows`, `lint`, `vuln`, `secrets`, `docs`, `web`,
  `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `analyze (go)`,
  `analyze (javascript-typescript)`, `CodeQL`, `review`; `ci.yml` run
  `50352287474`, CodeQL run `50352287242`; workflow-прогон
  `dependency-review` — `50352287271` success). Push-прогон
  `ci.yml` на `dev` `7633118` — `50354346965`, `conclusion=success`.
  Коммит `242de28` — test-only: Windows `rename` при каталоге на месте
  `env.json` даёт `Access is denied.` вместо `file exists`, env
  long-тесты сделаны кроссплатформенными (`hasRenameCause`), прод-код не
  менялся; focused 21 PASS. `make ci` на слитом `dev` `7633118` — rc0
  (496 с).

**На committed `dev` `7633118` (PR #119; diff `f630022..7633118` —
env-scoped generic, Skills origin, Win98 mobile, релизные ссылки и
документация/тесты/codemap) продуктовый код = `5d0a482` + исправления
Kimi PR #117 + правки PR #119:** `internal/manager/{api,secrets,ui}.go`
(pre-delete scrub OpenBao-only echo `DELETE /api/env`, proxy-only `/login`
lang/theme), `web/{app.js,app.css,win98.css}` (skip-link, 40 px) из PR #117;
`internal/config/secrets.go`, `internal/manager/{api,secrets}.go`
(env-scoped generic для короткого явно известного значения, long-first
`***`, `GET /api/env`) и `internal/mcpserver/skills_downstream.go`
(`_meta.origin=live` для живых скиллов `skillsDir`) из PR #119. Тесты
PR #119: `TestScrubSecretsShortMasksOnlyValue`,
`TestSetPromptShortEnvRefMasksOnlySchemaValues`,
`TestScrubCallToolResultShortSecretKeepsStructure`,
`TestSkillsDirOriginListGet`, paladin P3 OpenBao DELETE (24/7/escaped/
in-token/collision); скрипты `scripts/release.sh`,
`scripts/lib/release-changelog.sh`, `scripts/tests/release-changelog-links-test.sh`
(в `scripts/gate.sh`/CI), `scripts/skills-protocol-test.py` (28 PASS),
`scripts/acceptance/gui-phase4.cjs`, `web/codemap.md`; OpenSpec `secrets`,
`mcp-proxy`, `panel-api`, `panel-control-plane`; EN/RU `panel.md`,
`dev/{release,development}.md`, CHANGELOG EN/RU; HDAE
[0013](decisions/0013-phase-7-kimi-fixes-2.md),
[C13](checkpoints/C13-phase-7-kimi-fixes-2.md).

**История docs-синхронизаций:** PR #118 (`f630022`, head `97bba1e`,
base `fba3f4c`) docs-only синхронизировал `CURRENT-GOAL.md`, чекпоинты
[C9](checkpoints/C9-phase-7-acceptance.md)–[C12](checkpoints/C12-phase-7-kimi-fixes.md),
[промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md), обновил
решения [0009](decisions/0009-phase-7-acceptance.md)–[0011](decisions/0011-phase-7-stability.md)
и добавил [0012](decisions/0012-phase-7-kimi-fixes.md)/[C12](checkpoints/C12-phase-7-kimi-fixes.md).
PR #119 добавил [0013](decisions/0013-phase-7-kimi-fixes-2.md)/[C13](checkpoints/C13-phase-7-kimi-fixes-2.md),
обновил HDAE/промт и CHANGELOG; исторические записи 0009–0012/C9–C12
помечены «Далее: PR #119, кандидат `0.9.6-pre.7633118`». Актуальный HEAD
`dev` всегда проверяй через `git rev-parse HEAD` и
`gh api repos/akrhin/mcprig/git/ref/heads/dev`.

## Цель этапа

Закрыть фазу 7 плана исправления аудита 2026-12-15 и все долги 0.9.5,
исправить находки приёмки Гермеса F-1..F-5 и долги §7, стабилизировать
ворота/тесты под нагрузкой, закрыть находки Kimi и итоги повторной
приёмки этапа 1 (PR #119), провести финальные не-Kimi ревью/аудит и
подготовить релиз 0.9.6:

- релизная гигиена: `Keep a Changelog 1.1.0, SemVer` в шапке
  `CHANGELOG.md`/`CHANGELOG.ru.md`; `scripts/release-docs-check.sh` проверяет
  шапку и пины; `scripts/lib/version-pins.sh` и `scripts/release.sh`
  поднимают `deploy/README.md` (девять файлов) и печатают дайджесты пяти
  тегов GHCR, включая плоский `X.Y.Z`; `release.yml` пишет `dist/digests.txt`
  и раздел дайджестов в заметках; `@sha256` override через
  `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` описан в `deploy/README.md` и
  `docs/en|ru/install.md`; `release-docs-check-test.sh`,
  `release-digests-test.sh` (офлайн stub `docker`) и `gate-timeout-test.sh`
  входят в `scripts/gate.sh`; `docs/en|ru/versioning.md` версионно-нейтральны
  (F-4); PR #119 добавил `scripts/lib/release-changelog.sh` (секция и блок
  ссылок CHANGELOG `[Unreleased]`/`[X.Y.Z]`) и
  `scripts/tests/release-changelog-links-test.sh` в `scripts/gate.sh`;
- Docker-проверка: `scripts/image-smoke.sh` собирает `slim`/`full` без
  публикации, проверяет `serve --version`, панель `/healthz`, `HEALTHCHECK`
  образа и `npx -y cowsay hi` для `full`; `--scan` добавляет Trivy; без
  `docker` — FAIL; встроен в `gate.sh --full`, CI job `docker` всегда на
  PR/push в `master`/`dev`; база `slim` — `alpine:3.25`;
- C5/C6 и F-2/F-3/F-5: `AddServer` отбрасывает маску `***`; `/login` —
  переключатели EN/RU и темы, проверка метода до `loginEnabled()`, proxy-only
  `GET /login` — `404` с локализованной HTML-страницей и CSP, `POST`/`PUT` —
  `405`; `startAuth` ловит ошибку `POST …/authorize` и повторяет; `safelog`
  в `fail()`, env-логах, reload/conflict и новых env-секретах (LOW-1/LOW-2);
  CLI разбирает флаги один раз; `sandbox-e2e` требует `--- PASS` (15
  проверок), `contract-e2e` — `--- PASS: TestContract`; `TestSandboxCallTimeout`
  — фикстура 12 с/порог 8 с; `.table-scroll`/`overflow-x: auto`; GUI
  `gui-phase4.cjs` — 21 проверка, включая M2 skip-link (сохранение SPA-маршрута
  и фокус на `main#content`), Z3b цели 40 px (включая мобильный Win98) и Z4
  768 RU dark/light;
- SEC-04 — решение владельца 2026-12-16 (`human-set`): предупреждение при
  `MCPRIG_PROXY_SECRET` короче 32 символов, старт не запрещается; лимитер
  10/мин остаётся; warn-тест `TestPhase7ShortProxySecretWarnsAndStarts`;
  документация панели описывает предупреждение и правило прокси
  перезаписывать/срезать клиентский `x-mcp-proxy-secret`;
- лимиты и наблюдаемость: `search_tools` под `rateLimit`
  (`mcprig/search_tools`); суточный бюджет `queries-*.jsonl` 64 MiB
  (`queryMaxDailyBytes`, dropped + Warn раз в день, счёт с файла на диске
  после рестарта; смена дня покрыта `queries_day_test.go`);
- fuzz/soak: `FuzzConfigLoad`, `FuzzSearchQuery`, `FuzzOAuthStoreLoad`,
  `FuzzCallbackQuery` + сиды; `scripts/soak.sh`/`make soak` (порты
  21900–21999, метрики, пороги `SOAK_MAX_*`, JSON в `SOAK_OUT`, ненулевой
  код при провале; в обычный CI не входит; в нагрузке `search_tools` и
  проверка роста `queries-*.jsonl` с settle);
- стабилизация PR #115: `-timeout 20m` в `scripts/gate.sh` и
  `release.yml` синхронно с `ci.yml`; `scripts/tests/gate-timeout-test.sh`;
  e2e lifecycle с явной пробой, дедлайнами 15 с/per-request 5 с, закрытием
  fd и добором процесса; `close` ждёт сверх `DefaultShutdownBudget`;
- находки Kimi (PR #117): soak гарантирует `search_tools` и ненулевой код при
  отсутствии роста `queries-*.jsonl` (`scripts/tests/soak-test.sh` в воротах);
  `FuzzCallbackQuery` проверяет наблюдаемый ответ и непустые ошибки;
  proxy-only `/login` получает `lang`/`theme`; `DELETE /api/env` для
  OpenBao-only маскирует эхо значения (pre-delete scrub); skip-link не меняет
  SPA-маршрут и фокусирует `main#content`; цели 40 px включая мобильный
  Win98; GUI-обход 21 проверка; документация/OpenSpec/codemap уточнены;
- итоги повторной приёмки (PR #119): env-scoped generic для короткого явно
  известного значения (<8 байт) в PUT/DELETE env и OpenBao pre-read (ответ,
  журнал, `remoteError`, `GET /api/env`) при сохранении структурированных
  полей; `config.ScrubSecrets` снова long-first `***`; широкий инвентарь
  `env`/`headers` — порог 8 байт; `_meta.origin=live` для живых скиллов
  `skillsDir`; Win98 mobile в Z3b/panel; релизные ссылки CHANGELOG;
  закрыты H-1..H-4 и P3 paladin (OpenBao DELETE короткого pre-read);
- HDAE: [0009](decisions/0009-phase-7-acceptance.md),
  [C9](checkpoints/C9-phase-7-acceptance.md),
  [0010](decisions/0010-phase-7-hermes-fixes.md),
  [C10](checkpoints/C10-phase-7-hermes-fixes.md),
  [0011](decisions/0011-phase-7-stability.md),
  [C11](checkpoints/C11-phase-7-stability.md),
  [0012](decisions/0012-phase-7-kimi-fixes.md),
  [C12](checkpoints/C12-phase-7-kimi-fixes.md),
  [0013](decisions/0013-phase-7-kimi-fixes-2.md),
  [C13](checkpoints/C13-phase-7-kimi-fixes-2.md), обновлённый
  [промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md).

Повторная приёмка Kimi этапа 1 выявила находки; они закрыты PR #119.
Повторная приёмка Kimi этап 2 **не проводилась** по решению владельца
2026-12-18 19:36 (окно лимитов израсходовано: «Делайте финальное ревью,
аудит и проверку на мёртвый код без Кими. Если все ок - готовь релиз»).
Финальные не-Kimi ревью и аудит на `6d5b7f0` — **arbiter PASS**,
**paladin PASS** (остаточные pre-existing P3: GET/Resolve-эхо короткого env
через OpenBao, URL userinfo в `maskServer`, короткие серверные env/headers
вне env API, refresh redirect; не блокируют), **janitor** — мёртвого кода
и хвостов нет, P3 docs/codemap исправлены, дубль нормализации
`secretValue`/`scrubValueForm` оставлен. Владелец разрешил готовить релиз
0.9.6; тег/публикация ещё не выполнялись. Промт
[C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md)
обновлён под факты PR #119 и помечен как исторический/не запускавшийся в
этом цикле.

## Ворота

```bash
bash scripts/docs-check.sh                    # ссылки, пути, сироты, паритет, anchors, TestDocs
bash scripts/release-docs-check.sh v0.9.5     # пины, шапка CHANGELOG, архивы, server.json, SECURITY
bash scripts/tests/version-pins-test.sh       # регрессия bump_version_pins
bash scripts/tests/release-docs-check-test.sh # регрессия FAIL-случаев release-docs-check
bash scripts/tests/release-changelog-links-test.sh # ссылки CHANGELOG [Unreleased]/[X.Y.Z]
bash scripts/tests/release-digests-test.sh    # офлайн-регрессия дайджестов GHCR (stub docker)
bash scripts/tests/gate-timeout-test.sh       # регрессия -timeout 20m и комментариев
bash scripts/tests/soak-test.sh               # normal/no-search/no-growth регрессия soak
go test ./internal/manager -run 'TestLoginOffPageLangAndTheme|TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho|TestSetPromptShortEnvRefMasksOnlySchemaValues' -race -count=1  # Kimi-исправления и PR #119
go test ./internal/config -run 'TestScrubSecretsShortMasksOnlyValue' -race -count=1
go test ./internal/mcpserver -run 'TestScrubCallToolResultShortSecretKeepsStructure|TestSkillsDirOriginListGet' -race -count=1
bash scripts/gate.sh --full                   # gofmt/build/vet/тесты + sandbox/panel/gui/contract/deploy + docker build/smoke
make ci                                       # golangci-lint + gitleaks + gate
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
```

Внешние ворота и локальные прогоны: CI PR #119 — 16/16 checks `SUCCESS`
(head `242de28`, `ci.yml` run `50352287474`, CodeQL `50352287242`;
workflow-прогон `dependency-review` `50352287271` success), push-прогон
`ci.yml` на `dev` `7633118`
— `50354346965` success; локально на `6d5b7f0` (до test-only `242de28`)
`make ci` rc0 (439 с), `bash scripts/gate.sh --full` rc0 (613 с:
`panel.cjs` 40/0, `gui-phase4.cjs` 21/0, `contract-e2e` `E2E_AUTH=1`,
`sandbox-e2e` 15/15, deploy-matrix 23/0, Docker `slim`/`full`
`IMAGE SMOKE OK`, soak PASS); на слитом `dev` `7633118` `make ci` rc0
(496 с), отдельные `docs-check.sh`, `release-docs-check.sh v0.9.5`,
`version-pins-test.sh`, `release-docs-check-test.sh`,
`release-changelog-links-test.sh`, `openspec validate --all` (20 passed,
0 failed), `codemap.mjs changes` (`No changes detected.`) — rc0.
Ранее на `f630022` и `fba3f4c` CI/ворота были зелёными (см. историю
PR #113–#118 выше и C12). `master`, теги и релиз не затрагивались;
CodeQL alert #173 остаётся open на `master@1c12531` до PR `dev` → `master`.

## Факты на текущий момент

- **Кандидат/установка:** установлен `0.9.6-pre.7633118`, собран из HEAD
  `7633118` командой
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.7633118"`
  (sha256
  `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`,
  21 627 040 байт, `go version -m`: go1.27.5,
  `vcs.revision=7633118…`, `vcs.modified=false`). Бэкап бинарника —
  `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` (`0.9.6-pre.fba3f4c`,
  sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`);
  бэкап данных/юнита —
  `~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`
  (`registry.json`, `env.json`, `seed.json`, `config-env`, `systemd-user/…`,
  `mcprig`). Откат: `cp -p
  ~/.local/bin/mcprig.bak-dev-pre-7633118-20261218 ~/.local/bin/mcprig &&
  systemctl --user restart mcprig.service` (данные/юнит — из бэкапа).
- **Сервис:** `mcprig.service` active (panel PID 2966817, main 2966850
  :9101, ha 2966854 :9102); `/healthz` 9088 — `{"sets":2,"status":"ok"}`,
  9101/9102 ok; порты 9088/9101/9102 слушают; `mcprig doctor` — `0 проблем`;
  журнал с 20:55:09 ERROR=0/WARN=0; registry/env/seed/юниты совпадают с
  бэкапом.
- **Smoke установленной сборки (изолированный `:9130`):** 23 PASS/0 FAIL —
  MCP legacy/`2026-07-28` initialize/`tools/list` (10)/
  `invoke_command echo`, `skills/list`/`skills/get` для `skillsDir` с
  `_meta.origin=live`, env short PUT/DELETE — `500` generic без утечек,
  `panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0; временные процессы/порты
  убраны. Свидетельства — во внешнем каталоге приёмки кандидата (не
  удалять).
- **Финальные не-Kimi ревью/аудит на `6d5b7f0`:** arbiter PASS, paladin
  PASS (остаточные pre-existing P3 не блокируют: GET/Resolve-эхо короткого
  env через OpenBao, URL userinfo в `maskServer`, короткие серверные
  env/headers вне env API, refresh redirect), janitor — мёртвого кода и
  хвостов нет, P3 docs/codemap исправлены, дубль нормализации
  `secretValue`/`scrubValueForm` оставлен. Kimi в этом цикле не запускался
  (окно лимитов израсходовано, решение владельца 2026-12-18 19:36);
  повторная приёмка Kimi этап 2 не проводилась.
- **История ворот и ревью:** Kimi validator на дереве `c97cf95` — `make ci`
  rc0 (501 с), `gate.sh --full` rc0 (614 с), `panel.cjs` 40/40,
  `gui-phase4.cjs` 21/21, `sandbox-e2e` 15/15, `contract-e2e`
  `E2E_AUTH=1`, deploy 23/0, `IMAGE SMOKE OK`, soak-test rc0, мутация
  `FuzzCallbackQuery` no-op FAIL; `make ci` на `5d0a482` rc0 (824 с),
  `gate.sh --full` ×3 rc0 (780/599/528 с), soak 15 с/4 workers
  (`SOAK OK`, requests=31304, failures=0), fuzz ×4; `gate-timeout-test`
  mutation FAIL; `shutdown_test.go` mutation FAIL; `F2`/`O3` mutation
  FAIL; gitleaks history rc0 (1029→1032 commits no leaks); PR #115/116/117
  ревью — PASS (см. [C11](checkpoints/C11-phase-7-stability.md),
  [C12](checkpoints/C12-phase-7-kimi-fixes.md)).
- **Находки:** F-1..F-5 и долги §7 закрыты в `5d0a482` (см.
  [0010](decisions/0010-phase-7-hermes-fixes.md),
  [C10](checkpoints/C10-phase-7-hermes-fixes.md)); флейки ворот/тестов —
  PR #115 (см. [0011](decisions/0011-phase-7-stability.md),
  [C11](checkpoints/C11-phase-7-stability.md)); находки Kimi — PR #117
  (см. [0012](decisions/0012-phase-7-kimi-fixes.md),
  [C12](checkpoints/C12-phase-7-kimi-fixes.md)); итоги повторной приёмки
  этапа 1, H-1..H-4 и P3 paladin — PR #119 (см.
  [0013](decisions/0013-phase-7-kimi-fixes-2.md),
  [C13](checkpoints/C13-phase-7-kimi-fixes-2.md)).
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Релиз 0.9.6 не выпускался: тег/публикация не выполнялись, `master`
  не трогался (остаётся `1c12531`); CodeQL alert #173 остаётся open на
  `master@1c12531` до PR `dev` → `master`.
- **Дальше:** подготовка релиза 0.9.6 — следующий шаг PR `dev` → `master`,
  затем `scripts/release.sh 0.9.6` (владелец разрешил готовить релиз
  2026-12-18; тег/публикация ещё не выполнялись). Открытых PR и issue нет.

## Приёмка

Прогоны на чистом committed `5d0a482` (PASS; внешний каталог
`validator-5d0a482-logs/`, `summary.txt`) и установка кандидата (внешний
каталог `validator-5d0a482-install/`); полная таблица с фрагментами логов —
в [C10](checkpoints/C10-phase-7-hermes-fixes.md). Стабилизация PR #115,
регрессия `gate-timeout-test` и финальная синхронизация PR #116 — в
[C11](checkpoints/C11-phase-7-stability.md). Находки Kimi, PR #117
(`fba3f4c`), установка `0.9.6-pre.fba3f4c`, бэкапы и откат — в
[C12](checkpoints/C12-phase-7-kimi-fixes.md). Итоги повторной приёмки,
PR #119 (`7633118`), финальные не-Kimi ревью, установка
`0.9.6-pre.7633118`, бэкапы/откат, smoke и подготовка релиза 0.9.6 — в
[C13](checkpoints/C13-phase-7-kimi-fixes-2.md). Старые прогоны до коммита
(`validator-final-logs/`, рабочее дерево на `1b129ef` + незакоммиченные
правки) — не committed HEAD и сохранены как история.

## Не-цели

- Релиз 0.9.6: тег, публикация, GHCR/Docker Hub push, GitHub release,
  правка `master` — отдельным шагом после PR `dev` → `master` и
  `scripts/release.sh 0.9.6`; владелец 2026-12-18 разрешил готовить релиз,
  но тег/публикация в этой фазе не выполнялись, `master` остаётся
  `1c12531`.
- Повторная приёмка Kimi этап 2 не имитируется и не запрашивается в этом
  цикле: решение владельца 2026-12-18 19:36 — финальное не-Kimi ревью,
  аудит и проверка на мёртвый код без Kimi.
- Копирование отчётов аудита/приёмки (внешний каталог) в репозиторий или
  выдумывание строк истории без существующего артефакта.
- Изменение контракта API/конфига сверх наблюдаемых правок фазы 7
  (перечислены в 0009, 0010, 0011, 0012, 0013); `master`, `v0.9.5` и релиз
  не затрагиваются.

## Открытые

- Открытых PR и issue нет: PR #112/#113/#114/#115/#116/#117/#118/#119
  влиты в `dev` (PR #117 — merge `fba3f4c`, PR #118 — merge `f630022`,
  PR #119 — merge `7633118`; актуальный HEAD `dev` — `7633118`). CodeQL
  alert #173 остаётся open на `master@1c12531` до PR `dev` → `master`.
- Повторная приёмка Kimi этап 2 не проводилась по решению владельца
  2026-12-18 19:36; финальные не-Kimi ревью и аудит на `6d5b7f0` — PASS
  (arbiter, paladin; janitor — мёртвого кода/хвостов нет), остаточные
  pre-existing P3 перечислены в [0013](decisions/0013-phase-7-kimi-fixes-2.md)
  и не блокируют релиз. Релиз 0.9.6 готовится: тег/публикация не
  выполнялись; следующий шаг — PR `dev` → `master`, затем
  `scripts/release.sh 0.9.6`.
- Отчёты аудита 2026-12-15 и приёмки остаются во внешнем каталоге; в
  `docs/history/index.md` они не вносились.
