# 0013 — Фаза 7: итоги повторной приёмки Kimi и подготовка релиза 0.9.6

> **Далее:** релиз 0.9.6 выпущен 2026-12-18 — ветка `release/0.9.6`,
> коммит `4c6831aa…`, тег `v0.9.6`, PR
> [#123](https://github.com/akrhin/mcprig/pull/123) влит в `master`
> `f6fb846128807f0d5aa2759615fdeac4bdff6819`, GitHub release, образы
> GHCR/Gitea, релиз установлен на хост; CodeQL alert #173 закрыт. См.
> [0014](0014-release-0.9.6.md),
> [C14](../checkpoints/C14-release-0.9.6.md).

- **Дата:** 2026-12-18
- **Статус:** исправления влиты в `dev` мержем PR
  [#119](https://github.com/akrhin/mcprig/pull/119)
  (`openchamber/phase-7-kimi-fixes-2` → `dev`, **MERGED**
  2026-12-18T17:53:26Z: merge-коммит
  `76331187ae3748b148f51d44171c463b967b9808` (`7633118`), head
  `242de2855c2ecdbdffcd336be2da878eb2b0bda5` (`242de28`), base
  `f63002236f4631cd957a52115ee82e54a00b9608` (`f630022`),
  «fix(phase-7): итоги повторной приёмки — env generic, Skills origin,
  Win98, release links»). CI PR #119 на `242de28` — 16/16 checks `pass`
  (`verify`, `macos`, `windows`, `lint`, `vuln`, `secrets`, `docs`, `web`,
  `acceptance`, `sandbox-e2e`, `contract-e2e`, `docker`, `analyze (go)`,
  `analyze (javascript-typescript)`, `CodeQL`, `review`; `ci.yml` run
  `50352287474`, CodeQL run `50352287242`; workflow-прогон
  `dependency-review` — `50352287271` success). Push-прогон
  `ci.yml` на `dev` `7633118` — run `50354346965`, `conclusion=success`.
  `make ci` на слитом `dev` `7633118` — PASS (rc0, 496 с). Установленный
  кандидат — `0.9.6-pre.7633118`; на момент PR #119 релиз 0.9.6 ещё не
  был выпущен, затем выпущен 2026-12-18 (см. [0014](0014-release-0.9.6.md),
  [C14](../checkpoints/C14-release-0.9.6.md)).
- **Провенанс:** исправления находок повторной приёмки этапа 1 — вывод
  команд и `fixed-by-test` / `agent-proposed`; решение не запускать Kimi в
  этом цикле и готовить релиз 0.9.6 — `human-set` (владелец, 2026-12-18
  19:36); SEC-04 остаётся `human-set` (2026-12-16, код не менялся).
- **Ветка:** `openchamber/phase-7-kimi-fixes-2` от `dev f630022` влита PR
  #119 (merge `7633118`, head `242de28`, base `f630022`). Коммит
  `6d5b7f0` — исправления и документация, `242de28` — test-only правка
  Windows `rename`-причины в env long-тестах (`hasRenameCause`,
  `TestPhase2EnvStorageErrorsLongValueKeepsContext`/
  `TestPhase2EnvDeletePartialFailure`, focused 21 PASS; прод-поведение не
  менялось). Продуктовый код относительно `fba3f4c` — `internal/config/secrets.go`,
  `internal/manager/{api,secrets}.go` и `internal/mcpserver/skills_downstream.go`;
  остальные изменения — тесты, скрипты, `web/codemap.md`, OpenSpec,
  документация EN/RU, CHANGELOG, HDAE и codemap. Актуальный HEAD `dev`
  проверяй через `git rev-parse HEAD` и
  `gh api repos/akrhin/mcprig/git/ref/heads/dev`.
- **План:** закрыть находки повторной приёмки Kimi этапа 1 (H-1..H-4 и
  paladin P3), синхронизировать релизные ссылки CHANGELOG и документацию,
  провести финальное не-Kimi ревью/аудит и проверить кандидата на хосте;
  подготовить релиз 0.9.6 без тега и публикации.
- **Приёмка:** CI PR #119 — 16/16 checks `pass`; push-прогон `ci.yml` на
  `dev` `7633118` — `50354346965` success; локально на `6d5b7f0` (до
  test-only `242de28`) `make ci` rc0 (439 с) и `bash scripts/gate.sh --full`
  rc0 (613 с: `panel.cjs` 40/0, `gui-phase4.cjs` 21/0, `contract-e2e`
  `E2E_AUTH=1`, `sandbox-e2e` 15/15, deploy-matrix 23/0, Docker `slim`/`full`
  `IMAGE SMOKE OK`, soak PASS); на слитом `dev` `7633118` `make ci` rc0
  (496 с), отдельные docs-ворота rc0 (`docs-check.sh`,
  `release-docs-check.sh v0.9.5`, `version-pins-test.sh`,
  `release-docs-check-test.sh`, `release-changelog-links-test.sh`,
  `openspec validate --all` — 20 passed/0 failed, `codemap.mjs changes` —
  `No changes detected.`). Финальные не-Kimi ревью на `6d5b7f0`:
  **arbiter PASS**, **paladin PASS** (остаточные ранее известные P3 —
  GET/Resolve-эхо короткого env через OpenBao, URL userinfo в
  `maskServer`, короткие серверные env/headers вне env API, refresh
  redirect; не блокируют), **janitor** — мёртвого кода и хвостов нет,
  P3 docs/codemap исправлены, дубль нормализации `secretValue`/
  `scrubValueForm` оставлен. Kimi в этом цикле не запускался (окно лимитов
  израсходовано, решение владельца 2026-12-18 19:36: «Делайте финальное
  ревью, аудит и проверку на мёртвый код без Кими. Если все ок - готовь
  релиз»); повторная приёмка Kimi этап 2 не проводилась по решению
  владельца. Кандидат `0.9.6-pre.7633118` установлен и проверен.

## Контекст

После PR #117 (`fba3f4c`) и docs-синхронизации PR #118 (`f630022`)
повторная приёмка Kimi этапа 1 выявила находки: H-1 (устаревшие факты
`CURRENT-GOAL` без отметки о merge PR #118), H-2 (мобильный Win98 в Z3b не
покрыт), H-3 (ссылки `codemap`), H-4 (история промта/C11), а paladin —
P3 по удалению короткого значения env через OpenBao pre-read. В PR #119
также уточнено env-scoped generic-редактирование коротких явно известных
значений, `_meta.origin=live` для живых скиллов `skillsDir` и обновление
блоков ссылок CHANGELOG при выпуске. Владелец решил не запускать Kimi в
этом цикле и готовить релиз 0.9.6 после финального не-Kimi ревью и аудита.

## Решение

1. **Env-scoped generic-редактирование.** В env-маршрутах (PUT/DELETE env,
   OpenBao pre-read) явно известное значение короче 8 байт заменяет деталь
   ошибки в ответе, журнале, `remoteError` и `GET /api/env` на общую причину
   `*** детали ошибки скрыты (короткий секрет)` без исходной детали,
   экранированной и внутри-токенной формы; структурированные поля env-ответа
   (`name`, `set`, `removed`, `source`, `partial`, `durabilityError`,
   `error`) и поля журнала (`msg`, `name`, `source`, `status`, `err`)
   сохраняются. `config.ScrubSecrets` снова маскирует long-first `***`
   (`ReplaceAll`); значения от 8 байт сохраняют `***` с путями и причиной;
   широкий инвентарь `env`/`headers` остаётся с порогом 8 байт; prompt,
   browse, tools, skills, search и OAuth сохраняют `***` на месте.
   Регрессии: `TestScrubSecretsShortMasksOnlyValue`,
   `TestSetPromptShortEnvRefMasksOnlySchemaValues`,
   `TestScrubCallToolResultShortSecretKeepsStructure`; paladin P3
   OpenBao-only `DELETE /api/env` для короткого pre-read значения закрыт
   тестами 24/7/escaped/in-token/collision.
2. **GUI и Win98 mobile.** `scripts/acceptance/gui-phase4.cjs` и
   `web/codemap.md` синхронизированы: Z3b проверяет цели 40 px в default и
   мобильном Win98, `panel.cjs` — 40/0/0, `gui-phase4.cjs` — 21/21.
3. **Skills.** Живой скилл из `skillsDir` отдаёт `_meta.origin=live` в
   `skills/list` и `skills/get` (одобренная копия — `copy`),
   `TestSkillsDirOriginListGet` в `internal/mcpserver/skills_dir_quarantine_test.go`;
   `scripts/skills-protocol-test.py` проверяет отсутствие
   `capabilities.logging` (28 PASS).
4. **Релизные ссылки CHANGELOG.** `scripts/release.sh` и
   `scripts/lib/release-changelog.sh` обновляют секцию и блок ссылок
   CHANGELOG (`[Unreleased]`/`[X.Y.Z]`); `scripts/tests/release-changelog-links-test.sh`
   входит в `scripts/gate.sh`/CI. Обновлены OpenSpec (`secrets`,
   `mcp-proxy`, `panel-api`, `panel-control-plane`), `docs/en|ru/panel.md`,
   `docs/en|ru/dev/{release,development}.md`, `CHANGELOG.md`/`CHANGELOG.ru.md`.
5. **Закрытие находок повторной приёмки этапа 1.** H-1 — `CURRENT-GOAL`
   отражает merge PR #118 (`f630022`); H-2 — Win98 mobile в Z3b/panel;
   H-3 — ссылки `codemap`; H-4 — история промта и C11; paladin P3 — scrub
   короткого OpenBao DELETE pre-read. Test-only `242de28` делает env
   long-тесты кроссплатформенными (`hasRenameCause`: на Windows `rename`
   при занятом каталоге `env.json` даёт `Access is denied.` вместо
   `file exists`), прод-код не меняется.
6. **Финальные не-Kimi ревью, решение владельца и кандидат.** На `6d5b7f0`
   (до test-only `242de28`): arbiter PASS, paladin PASS (остаточные
   pre-existing P3 перечислены выше, не блокируют), janitor — мёртвого
   кода/хвостов нет, дубль нормализации `secretValue`/`scrubValueForm`
   оставлен. Kimi не запускался (окно лимитов израсходовано; владелец
   2026-12-18 19:36 разрешил финальное ревью/аудит без Kimi и подготовку
   релиза); повторная приёмка Kimi этап 2 не проводилась. Кандидат
   `0.9.6-pre.7633118` собран из `7633118` командой
   `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.9.6-pre.7633118"`
   (sha256 `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`,
   21 627 040 байт, go1.27.5, `vcs.revision=7633118…`, `vcs.modified=false`),
   установлен с бэкапами; сервис active (panel PID 2966817, main 2966850
   :9101, ha 2966854 :9102), порты 9088/9101/9102 слушают, `/healthz` 9088
   — `{"sets":2,"status":"ok"}`, 9101/9102 ok, `mcprig doctor` — `0 проблем`,
   журнал с 20:55:09 ERROR=0/WARN=0, registry/env/seed/юниты совпадают с
   бэкапом. Smoke установленной сборки (изолированный `:9130`):
   23 PASS/0 FAIL — MCP legacy/`2026-07-28` initialize/`tools/list` (10)/
   `invoke_command echo`, `skills/list`/`skills/get` для `skillsDir` с
   `_meta.origin=live`, env short PUT/DELETE — `500` generic без утечек,
   `panel.cjs` 40/0/0, `gui-phase4.cjs` 21/0; временные процессы/порты
   убраны. Бэкап бинарника
   `~/.local/bin/mcprig.bak-dev-pre-7633118-20261218` (`0.9.6-pre.fba3f4c`,
   sha256 `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`),
   бэкап данных/юнита
   `~/.local/state/mcprig/backups/20261218-205449-accept-0.9.6-pre.7633118/`
   (`registry.json`, `env.json`, `seed.json`, `config-env`, `systemd-user/…`,
   `mcprig`). Откат: `cp -p
   ~/.local/bin/mcprig.bak-dev-pre-7633118-20261218 ~/.local/bin/mcprig &&
   systemctl --user restart mcprig.service` (данные/юнит — из бэкапа).

## Альтернативы и границы

- Generic-подмена ограничена env-маршрутами PUT/DELETE и OpenBao pre-read:
  остальные каналы сохраняют `***` на месте, широкий инвентарь остаётся с
  порогом 8 байт; контракт API/конфига не менялся.
- Повторная приёмка Kimi этап 2 не имитировалась: владелец 2026-12-18 19:36
  явно решил провести финальное ревью и аудит без Kimi (окно лимитов
  израсходовано) и готовить релиз; это зафиксировано, а не выдано за
  вердикт Kimi.
- Релиз 0.9.6 выпущен 2026-12-18: `bash scripts/release.sh 0.9.6
  --no-push` — rc0 (390 с), ветка `release/0.9.6` (коммит
  `4c6831aadb2fa5e5ae9ebf2bc4b52a32693afea3`, `release: 0.9.6`) и
  annotated tag `v0.9.6` (объект
  `d84db1e118080765ddf2202ed25c1b00ed1abc91`); `GATE OK`,
  `release-docs-check v0.9.6` passed. PR
  [#123](https://github.com/akrhin/mcprig/pull/123) (`release/0.9.6` →
  `master`, 16/16 checks PASS) влит в `master`
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`; GitHub release
  https://github.com/akrhin/mcprig/releases/tag/v0.9.6 опубликован
  2026-12-18T19:45:03Z (не draft/prerelease), образы GHCR `0.9.6`/`0.9.6-slim`/
  `latest` и `0.9.6-full`/`latest-full` и Gitea images run `1937`
  успешны, релиз установлен на хост (sha256
  `850009c712728181c4d698e62b933219449bf4e5981de95a089c55b07be62295`,
  `mcprig doctor` — `итог: 0 проблем`). CodeQL alert #173 закрыт после
  обновления `master`. Подробности — [0014](0014-release-0.9.6.md),
  [C14](../checkpoints/C14-release-0.9.6.md).
- Остаточные pre-existing P3 paladin (GET/Resolve-эхо короткого env через
  OpenBao, URL userinfo в `maskServer`, короткие серверные env/headers вне
  env API, refresh redirect) не блокируют релиз и перечислены честно.

## Ворота и доказательства

Подробная таблица команд, rc, CI-фактов, установки, бэкапов и smoke — в
[C13](../checkpoints/C13-phase-7-kimi-fixes-2.md); факты выпуска 0.9.6,
образов и установки — в [0014](0014-release-0.9.6.md),
[C14](../checkpoints/C14-release-0.9.6.md).
