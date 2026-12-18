# C13 — Фаза 7: итоги повторной приёмки Kimi и подготовка релиза 0.9.6 (PR #119)

> **Далее:** релиз 0.9.6 выпущен 2026-12-18 (`master` `f6fb846`, тег
> `v0.9.6`, GitHub release, GHCR/Gitea, установка на хост) — см. раздел
> «Выпуск 0.9.6» ниже, [0014](../decisions/0014-release-0.9.6.md),
> [C14](C14-release-0.9.6.md).

- **Дата:** 2026-12-18
- **Этап:** фаза 7 — закрытие находок повторной приёмки Kimi этапа 1,
  финальное не-Kimi ревью/аудит, установка кандидата `0.9.6-pre.7633118` и
  подготовка релиза 0.9.6.
- **Ветка:** `openchamber/phase-7-kimi-fixes-2` от `dev` `f630022`, влита в
  `dev` мержем PR [#119](https://github.com/akrhin/mcprig/pull/119)
  (**MERGED** 2026-12-18T17:53:26Z: merge-коммит
  `76331187ae3748b148f51d44171c463b967b9808` (`7633118`), head
  `242de2855c2ecdbdffcd336be2da878eb2b0bda5` (`242de28`), base
  `f63002236f4631cd957a52115ee82e54a00b9608` (`f630022`),
  «fix(phase-7): итоги повторной приёмки — env generic, Skills origin,
  Win98, release links»). Ветка содержит коммиты `6d5b7f0` (исправления и
  документация) и `242de28` (test-only: Windows `rename`-причина в env
  long-тестах). Предыдущие звенья: PR #112 merged `1b129ef` (head
  `3be0349`), PR #113 merged `a9935f3` (код `5d0a482`, head `0a91117`),
  PR #114 merged `532319b`, PR #115 merged `089e9e8`, PR #116 merged
  `90593a9`, PR #117 merged `fba3f4c` (head `c97cf95`), PR #118 merged
  `f630022` (head `97bba1e`, docs-only). Решение —
  [0013](../decisions/0013-phase-7-kimi-fixes-2.md); предыдущие —
  [0012](../decisions/0012-phase-7-kimi-fixes.md),
  [0011](../decisions/0011-phase-7-stability.md),
  [0010](../decisions/0010-phase-7-hermes-fixes.md),
  [0009](../decisions/0009-phase-7-acceptance.md); чекпоинты —
  [C9](C9-phase-7-acceptance.md), [C10](C10-phase-7-hermes-fixes.md),
  [C11](C11-phase-7-stability.md), [C12](C12-phase-7-kimi-fixes.md).
- **Статус:** находки повторной приёмки Kimi этапа 1 закрыты в PR #119
  (`7633118`); продуктовый код относительно `fba3f4c` —
  `internal/config/secrets.go`, `internal/manager/{api,secrets}.go`,
  `internal/mcpserver/skills_downstream.go`; test-only `242de28` прод-код
  не меняет. Финальные не-Kimi ревью на `6d5b7f0` — arbiter PASS, paladin
  PASS, janitor — мёртвого кода/хвостов нет; Kimi в этом цикле не
  запускался (окно лимитов израсходовано, решение владельца 2026-12-18
  19:36), повторная приёмка Kimi этап 2 не проводилась. Владелец разрешил
  готовить релиз 0.9.6; на момент PR #119 тег/публикация ещё не
  выполнялись, `master` оставался `1c12531` (релиз выпущен 2026-12-18 —
  см. «Выпуск 0.9.6»).
- **Провенанс:** исправления находок — `agent-proposed` / `fixed-by-test` и
  вывод команд; решение без Kimi и разрешение готовить релиз — `human-set`
  (2026-12-18 19:36); SEC-04 — `human-set` (2026-12-16, без изменений).

## Находки и исправления

1. **Env-scoped generic (повторная приёмка этапа 1, paladin P3).** Короткое явно известное
   значение (<8 байт) в env PUT/DELETE и OpenBao pre-read заменяет деталь
   ошибки в ответе, журнале, `remoteError` и `GET /api/env` общей причиной
   `*** детали ошибки скрыты (короткий секрет)` без исходной,
   экранированной и внутри-токенной формы; структурированные поля env-
   ответа (`name`, `set`, `removed`, `source`, `partial`, `durabilityError`,
   `error`) и журнала (`msg`, `name`, `source`, `status`, `err`)
   сохраняются. `config.ScrubSecrets` снова long-first `***` (`ReplaceAll`);
   широкий инвентарь `env`/`headers` — порог 8 байт; prompt, browse, tools,
   skills, search, OAuth — `***` на месте. Регрессии
   `TestScrubSecretsShortMasksOnlyValue`,
   `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
   `TestScrubCallToolResultShortSecretKeepsStructure`; paladin P3
   OpenBao-only `DELETE /api/env` для короткого pre-read — тесты
   24/7/escaped/in-token/collision.
2. **Win98 mobile (H-2).** `scripts/acceptance/gui-phase4.cjs` проверяет
   цели 40 px в default и мобильном Win98 (Z3b), `web/codemap.md`
   обновлён; `panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0.
3. **Skills `_meta.origin=live`.** Живой скилл из `skillsDir` отдаёт
   `_meta.origin=live` в `skills/list` и `skills/get` (одобренная копия —
   `copy`), `TestSkillsDirOriginListGet` в
   `internal/mcpserver/skills_dir_quarantine_test.go`;
   `scripts/skills-protocol-test.py` проверяет отсутствие
   `capabilities.logging` (28 PASS).
4. **Релизные ссылки CHANGELOG.** `scripts/release.sh` и
   `scripts/lib/release-changelog.sh` обновляют секцию и блок ссылок
   `[Unreleased]`/`[X.Y.Z]`; `scripts/tests/release-changelog-links-test.sh`
   в `scripts/gate.sh`/CI. Обновлены OpenSpec (`secrets`, `mcp-proxy`,
   `panel-api`, `panel-control-plane`), `docs/en|ru/panel.md`,
   `docs/en|ru/dev/{release,development}.md`, `CHANGELOG.md`/`CHANGELOG.ru.md`.
5. **Документационные находки H-1/H-3/H-4.** `CURRENT-GOAL` отражает merge
   PR #118 (`f630022`), исправлены ссылки `codemap`, история промта и C11.
6. **Test-only `242de28`.** Windows `rename` при каталоге на месте
   `env.json` даёт `Access is denied.` вместо `file exists`;
   `TestPhase2EnvStorageErrorsLongValueKeepsContext` и
   `TestPhase2EnvDeletePartialFailure` сделаны кроссплатформенными
   (`hasRenameCause`), прод-поведение не менялось, focused 21 PASS.

## Доказательства

### CI и ворота PR #119

| Проверка | rc/статус | Evidence |
|---|---|---|
| PR #119 checks | 16/16 `SUCCESS` | head `242de28`; `verify`, `macos`, `windows`, `lint`, `vuln`, `secrets`, `docs`, `web`, `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `analyze (go)`, `analyze (javascript-typescript)`, `CodeQL`, `review` |
| `ci.yml` PR #119 | success | run `50352287474`, head `242de28`, event `pull_request` |
| CodeQL PR #119 | success | run `50352287242`, head `242de28` |
| workflow `dependency-review` PR #119 | success | run `50352287271`, head `242de28` |
| push-dev `ci.yml` `7633118` | success | run `50354346965`, head `7633118`, event `push` |
| `make ci` на слитом `dev` `7633118` | rc0 | 496 с; лог — во внешнем каталоге приёмки |

### Локальные ворота на `6d5b7f0` (до test-only `242de28`)

| Проверка | rc/статус | Фрагмент |
|---|---|---|
| `make ci` | rc0 | 439 с |
| `bash scripts/gate.sh --full` | rc0 | 613 с; `panel.cjs` 40/0, `gui-phase4.cjs` 21/0, `contract-e2e` `E2E_AUTH=1`, `sandbox-e2e` 15/15, deploy-matrix 23/0, Docker `slim`/`full` `IMAGE SMOKE OK`, soak PASS |
| `bash scripts/docs-check.sh` | rc0 | links/paths/orphans/parity/anchors/freshness ok |
| `bash scripts/release-docs-check.sh v0.9.5` | rc0 | шапка/пины/архивы/`server.json`/`SECURITY` ok |
| `bash scripts/tests/version-pins-test.sh` | rc0 | PASS |
| `bash scripts/tests/release-docs-check-test.sh` | rc0 | PASS |
| `bash scripts/tests/release-changelog-links-test.sh` | rc0 | PASS |
| `openspec validate --all` | rc0 | 20 passed, 0 failed |
| `node scripts/codemap.mjs changes --root ./` | rc0 | `No changes detected.` |
| `git diff --check` | rc0 | чисто |

### Финальные не-Kimi ревью и аудит (`6d5b7f0`)

| Роль | Вердикт | Остаточное |
|---|---|---|
| arbiter | PASS | — |
| paladin | PASS | pre-existing P3 не блокируют: GET/Resolve-эхо короткого env через OpenBao, URL userinfo в `maskServer`, короткие серверные env/headers вне env API, refresh redirect |
| janitor | мёртвого кода/хвостов нет | P3 docs/codemap исправлены; дубль нормализации `secretValue`/`scrubValueForm` оставлен |

Kimi в этом цикле не запускался: окно лимитов израсходовано, владелец
2026-12-18 19:36 решил провести финальное ревью, аудит и проверку на
мёртвый код без Kimi и готовить релиз, если всё в порядке. Повторная
приёмка Kimi этап 2 не проводилась по этому решению владельца.

### Кандидат, установка и откат

- Кандидат `0.9.6-pre.7633118`, собран из `7633118`:
  `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.7633118"`;
  sha256 `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`,
  размер 21 627 040 байт, `go version -m` — go1.27.5,
  `vcs.revision=7633118…`, `vcs.modified=false`.
- Бэкап бинарника:
  `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` (`0.9.6-pre.fba3f4c`,
  sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`);
  бэкап данных/юнита:
  `~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`
  (`registry.json`, `env.json`, `seed.json`, `config-env`, `systemd-user/…`,
  `mcprig`).
- Откат: `cp -p
  ~/.local/bin/mcprig.bak-dev-pre-7633118-20261218 ~/.local/bin/mcprig &&
  systemctl --user restart mcprig.service` (данные/юнит — из бэкапа).
- Прод: `mcprig.service` active (panel PID 2966817, main 2966850 :9101,
  ha 2966854 :9102); порты 9088/9101/9102 слушают; `/healthz` 9088 —
  `{"sets":2,"status":"ok"}`, 9101/9102 ok; `mcprig doctor` — `0 проблем`;
  журнал с 20:55:09 ERROR=0/WARN=0; registry/env/seed/юниты совпадают с
  бэкапом.
- Smoke установленной сборки (изолированный `:9130`): 23 PASS/0 FAIL —
  MCP legacy/`2026-07-28` initialize/`tools/list` (10)/
  `invoke_command echo`, `skills/list`/`skills/get` для `skillsDir` с
  `_meta.origin=live`, env short PUT/DELETE — `500` generic без утечек,
  `panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0; временные процессы/порты
  убраны. Свидетельства — во внешнем каталоге приёмки кандидата.

## Выпуск 0.9.6 (2026-12-18)

- **Подготовка:** PR [#120](https://github.com/akrhin/mcprig/pull/120)
  (`db91971`, docs-синхронизация PR #119) и PR
  [#122](https://github.com/akrhin/mcprig/pull/122) (`4113b51`, merge
  `6b177ac`, CodeQL fix «не переполнять cap при наборе секретов») влиты
  в `dev`; PR [#121](https://github.com/akrhin/mcprig/pull/121) (`dev` →
  `master`) — merge `9713f63` (родители `1c12531` и `6b177ac`).
- **Релиз:** `bash scripts/release.sh 0.9.6 --no-push` — rc0 (390 с):
  ветка `release/0.9.6`, коммит
  `4c6831aadb2fa5e5ae9ebf2bc4b52a32693afea3` (`release: 0.9.6`),
  annotated tag `v0.9.6` (объект
  `d84db1e118080765ddf2202ed25c1b00ed1abc91`); `GATE OK`,
  `bash scripts/release-docs-check.sh v0.9.6` passed.
- **Публикация:** ветка и тег запушены в `gh`; GitHub release run
  `50372952961` — success; PR
  [#123](https://github.com/akrhin/mcprig/pull/123)
  (`release/0.9.6` → `master`) — 16/16 checks PASS, merged в `master`
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`; `master` и тег запушены в
  Gitea origin (`refs/heads/master` `f6fb846…`, `refs/tags/v0.9.6`
  `d84db1e1…`).
- **GitHub release:** https://github.com/akrhin/mcprig/releases/tag/v0.9.6
  — published 2026-12-18T19:45:03Z, не draft/prerelease; 8 ассетов:
  `checksums.txt`, `digests.txt`,
  `ghcr.io_akrhin_mcprig_0.9.6-full.cyclonedx.json`,
  `ghcr.io_akrhin_mcprig_0.9.6-slim.cyclonedx.json`,
  `mcprig_0.9.6_darwin_amd64.tar.gz`,
  `mcprig_0.9.6_darwin_arm64.tar.gz`,
  `mcprig_0.9.6_linux_amd64.tar.gz`,
  `mcprig_0.9.6_linux_arm64.tar.gz`.
- **Образы:** GHCR
  `ghcr.io/akrhin/mcprig:0.9.6-slim@sha256:f926f0a23b0bd6e21fbf2c07b0f471ba7f18d1d95f4a2306a7b83f9f7e503f27`,
  `ghcr.io/akrhin/mcprig:0.9.6-full@sha256:dee8657a11e485721ffd63c2dec94707c41e87cf13e127fcc03619756b570f9b`,
  `:0.9.6@sha256:f926f0…`, `:latest@sha256:f926f0…`,
  `:latest-full@sha256:dee8657…`; версии GHCR:
  `0.9.6`/`0.9.6-slim`/`latest` (id `1798671897`) и
  `0.9.6-full`/`latest-full` (id `1798672420`); Gitea images workflow run
  `1937` (`release: 0.9.6`, `images.yml@refs/tags/v0.9.6`) — completed,
  conclusion success, 4m, job `4466` images completed.
- **CodeQL:** alert #173 закрыт — после обновления default-ветки `master`
  API open code-scanning alerts пуст.
- **Установка на хост:** `mcprig_0.9.6_linux_amd64.tar.gz` скачан с
  GitHub release, checksum проверен по `checksums.txt` (`sha256sum -c -`)
  — ЦЕЛ; sha256 бинарника
  `850009c712728181c4d698e62b933219449bf4e5981de95a089c55b07be62295`,
  `mcprig --version` → `0.9.6`; атомарная замена кандидата
  `0.9.6-pre.7633118` (`mcprig.new` + `mv`); бэкап
  `~/.local/bin/mcprig.bak-pre-0.9.6-20261218` (sha256
  `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`);
  `systemctl --user restart mcprig.service` → active; `mcprig doctor`
  (версия 0.9.6) → `итог: 0 проблем` (main/ha слушают, ключи ок, bwrap ок,
  панель `127.0.0.1:9088` `/healthz` 200); `/healthz` панели —
  `{"sets":2,"status":"ok"}`.
- **Примечание CI:** push-прогон на `master` `9713f63` (run `50371569732`)
  упал на `docker`-шаге из-за транзиентной ошибки `proxy.golang.org`
  (`stream error: stream ID 129; INTERNAL_ERROR` при `go mod download`) —
  не код; в PR #123 все checks, включая `docker`, success; push-прогон на
  `f6fb846` на момент фиксации шёл (исход не зафиксирован).

| Проверка | rc/статус | Evidence |
|---|---|---|
| `scripts/release.sh 0.9.6 --no-push` | rc0 (390 с) | ветка `release/0.9.6`, коммит `4c6831a…`, tag `v0.9.6` (`d84db1e1…`), `GATE OK`, `release-docs-check v0.9.6` passed |
| GitHub release run | success | run `50372952961` |
| PR #123 (`release/0.9.6` → `master`) | 16/16 PASS, MERGED | merge `f6fb846128807f0d5aa2759615fdeac4bdff6819` |
| push в Gitea origin | выполнено | `refs/heads/master` `f6fb846…`, `refs/tags/v0.9.6` `d84db1e1…` |
| GitHub release `v0.9.6` | published | `2026-12-18T19:45:03Z`, не draft/prerelease, 8 ассетов |
| GHCR образы | опубликованы | `slim`/`0.9.6`/`latest` `sha256:f926f0a2…`, `full`/`latest-full` `sha256:dee8657a…`; ids `1798671897`, `1798672420` |
| Gitea images workflow | completed, success | run `1937`, `images.yml@refs/tags/v0.9.6`, 4m, job `4466` |
| CodeQL alert #173 | закрыт | open code-scanning alerts пуст после обновления `master` |
| установка релиза | rc0 | checksum OK, sha256 `850009c7…`, `mcprig --version` → `0.9.6`, `mcprig doctor` → `итог: 0 проблем`, `/healthz` → `{"sets":2,"status":"ok"}` |
| push-прогон CI `9713f63` | fail (инфра) | run `50371569732`, `docker`: `proxy.golang.org` `stream error: stream ID 129; INTERNAL_ERROR` на `go mod download`, не код |

## Ревью и остаточное

- **Повторная приёмка Kimi этап 2:** не проводилась (решение владельца
  2026-12-18 19:36, окно лимитов израсходовано); финальные не-Kimi ревью
  PASS (см. таблицу выше).
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, полный
  ручной GUI-обход, рыночный soak 60 с.
- **Релиз 0.9.6:** выпущен 2026-12-18 — `master` `f6fb846`, тег `v0.9.6`,
  GitHub release, GHCR/Gitea образы, установлен на хост; CodeQL alert
  #173 закрыт (см. «Выпуск 0.9.6»,
  [0014](../decisions/0014-release-0.9.6.md),
  [C14](C14-release-0.9.6.md)).
- **Открытых PR и issue нет.**
