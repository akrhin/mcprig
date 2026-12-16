# Текущий этап

**Статус:** этап «Фаза 6 — документация, lean, LOW-долги» плана исправления
аудита 2026-12-15; ветка `openchamber/phase-6-docs-lean` от `dev` `c12bb8e`.
0.9.5 выпущен 2026-12-12 (тег `v0.9.5` на `db4f74e`, `master` `1c12531`);
фазы 0–5 (PR #104–#109) и фикс CodeQL alert #173 (PR #110) влиты в `dev`
`c12bb8e`. В рабочем дереве внесены документационные правки EN+RU, правки
lean/LOW (fixer, включая LOW #8 `code.md` — nil-check `apiKeyIssue`/
`apiKeyNote`/`apiKeyRevoke` и регрессионный тест, и перенумерацию комментариев
шагов
`scripts/release-docs-check.sh`) и обновлены
[D8](decisions/0008-phase-6-docs-lean.md) и
[C8](checkpoints/C8-phase-6-docs-lean.md). Локальные финальные ворота
оркестратора зелёные: `make ci` — exit 0 (`golangci-lint v2.15.0 0 issues.`,
`gitleaks v8.30.1 1022 commits scanned`, `no leaks found`, `GATE OK` /
`CI LOCAL OK`) и `bash scripts/gate.sh --full` — exit 0, `GATE OK (full)`
(sandbox-e2e 14/14, `panel.cjs` 40/0 failed, `gui-phase4.cjs` 17/0 failed,
contract-e2e `E2E_AUTH=1` PASS, deploy-matrix 23/0); финальное повторное
ревью на итоговом дереве: arbiter/proctor/documenter-live — **PASS**
(подробности ниже). Коммит `5248e6c` (`fix(phase-6): lean, LOW-долги и
документация EN+RU`) в ветке `openchamber/phase-6-docs-lean` (от `dev`
`c12bb8e`) запушен в GitHub `gh` (https://github.com/akrhin/mcprig.git),
открыт PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` (EN+RU
описание), не смержен; PR state OPEN, mergeable MERGEABLE. GitHub checks на
`5248e6c`: все 16 checks pass — workflow run 49884226989 (`verify` 8m15s,
`macos` 9m18s — сначала pending, затем успешен, `windows` 5m15s, `lint`
1m0s, `secrets` 1m12s, `vuln` 36s, `docs` 51s, `web` 6s, `docker` 5s,
`acceptance` 2m32s, `sandbox-e2e` 1m2s, `contract-e2e` 39s, `review` 7s
pass); CodeQL pass (run 49884227025: `analyze (go)` 2m37s, `analyze
(javascript-typescript)` 1m11s; check run 153728462757); `gh pr checks 111
--watch` exit 0. Оговорка: CI-прогон относится к коммиту `5248e6c`; этот
финальный docs-only коммит с фактами CI запускает отдельный прогон в PR
#111 — его результат не заявляется заранее, итог фиксируется в PR #111.
Тег `v0.9.5`, `master` и релиз не трогаются. Предыдущий этап — CodeQL alert #173
([C7](checkpoints/C7-codeql-173.md), [0007](decisions/0007-codeql-173.md)),
влит PR #110 в `dev` `c12bb8e`.

**Дата:** 2026-12-16

## Цель этапа

Закрыть фазу 6 плана исправления аудита 2026-12-15, не меняя контракт API,
команд и конфига:

- документация EN+RU по находкам `docs.md` и `lean.md`:
  - `docs/en|ru/panel.md`: тело создания набора — присланный `id` даёт `400`,
    игнорируется только `token` (`internal/manager/api.go:1759-1762`);
  - `docs/en|ru/configuration.md`: таблица Top level перечисляет
    `rateLimit`, `profiles`, `search` со ссылками на разделы;
  - OAuth-страницы (`configuration.md`, `panel.md`, `cli.md`): поток всегда
    запрашивает refresh-токен (`internal/oauth/handler.go:126`
    `RequestRefreshToken: true`), SDK добавляет `offline_access`, когда
    провайдер его объявляет; Keycloak требует у пользователя роль/scope
    `offline_access`, иначе обмен кода падает с `Offline tokens not allowed for
    the user or client` и refresh-токен не выдаётся;
  - `CHANGELOG.md`/`CHANGELOG.ru.md`: определения `[0.9.5]`, `[Unreleased]` →
    `v0.9.5...HEAD`, раздел `Docs`/`Документация` и записи о lean/LOW-правках
    фазы; `docs/en|ru/versioning.md` и `docs/en|ru/dev/release.md`: суффиксы
    `v0.7.0-baseline`/`-improved` — история git, текущие `release-notes.sh` и
    `release-docs-check.sh` принимают только `X.Y.Z`/точный `## [tag]`;
    пункт «Land by 0.9.5» честно помечен незакрытым;
  - `docs/history/index.md`: строка существующего аудита
    `2026-12-11-spec-coverage.md` и целая таблица без пустой строки; отчёты
    аудита 2026-12-15 в репозиторий не входят (внешний каталог фазы), строки
    для них не выдумываются;
  - `docs/en|ru/agentbench-testing.md`: убраны ссылки на тестовые файлы
    времени отчёта, которых нет в дереве, факт привязан к замороженному
    `internal/mcpserver/testdata/search_holdout.json:2`;
  - счётчики панели 40/28/12: `docs/anchors.txt` закрепляет 40, остальные
    значения — в `docs/en|ru/dev/development.md` и `scripts/acceptance/panel.cjs`;
- lean/LOW-правки fixer в рабочем дереве:
  - модель скиллов: `skillFrontmatter`/`skillResource` — алиасы
    `downstream.SkillFrontmatter`/`SkillResourceRef`, `Clone` в
    `internal/downstream/skills.go:28`, использование в `skills.go` и
    `skills_downstream.go` без изменения байтов `toollock.SkillHash`/
    `SkillHashV1` и маркеров `.mcprig.json`; сигнатуры `namespaceSkill`/
    `diskManifest` сохранены;
  - релизные скрипты: `scripts/release-notes.sh` больше не срезает суффикс
    `-baseline`/`-improved` (ищет точный `## [tag]`),
    `scripts/release-docs-check.sh` принимает только `X.Y.Z`, ветка проверки
    двух сборок удалена, комментарии шагов перенумерованы;
    `internal/mcpserver/docs_coverage_test.go` `normalizeVersion` оставляет
    только `v`-префикс;
  - `scripts/gate.sh:18-21` сбрасывает унаследованные `MCPRIG_*` перед
    запуском (как в чистом CI);
  - `saveVectors` (`internal/mcpserver/vectorcache.go:64-75`) пишет через
    `atomicfile.WriteNoSync` (0600/0700, без fsync) и оборачивает ошибки как
    `кэш векторов: %w`;
  - `containsName` заменён `slices.Contains` в `internal/manager/api.go`,
    `oauth.go`, `probe.go`; `exposes` — в `internal/mcpserver/resources.go:20`;
    удалено `_ = envLine` в `cmd/mcprig/doctor.go`;
  - `scrubDataDir` срезает хвостовой `/`/`\` у `dataDir`
    (`internal/manager/skills.go:202`);
  - LOW #8 `code.md`: `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke` проверяют
    `nil` после `m.store.Set` при конкурентном удалении набора
    (`internal/manager/api.go:2343-2346,2460-2463,2502-2505`) и отвечают `404`
    вместо паники; шов `keyWriteHook` (`internal/manager/api.go:2316-2318`) и
    `internal/manager/key_race_test.go:12` (подтесты `issue`/`note`/`revoke`);
  - `logSkillCopyUpdateError` (`internal/mcpserver/skills_copy.go:81`):
    committed-ошибка dir-копии скилла логируется как `копия записана, но
    durability не подтверждена: …` вместо `копия не обновлена`; тесты
    `skills_copy_phase2_test.go:164,200`;
  - тестовые швы/тесты: `reloadBudget` var
    (`internal/manager/runtime.go:63`) и `shortenReloadBudget`,
    `TestSessionStoreGet` (`panel_audit_test.go:318`), `fixNow`
    (`internal/stats/history_test.go:44`), `TestVectorCacheFileModes`
    (`vectorcache_test.go:32`), `TestKeyWriteRaceWithSetDeleteReturnsNotFound`
    (`internal/manager/key_race_test.go:12`, `issue`/`note`/`revoke`), тесты
    `scrubDataDir` с хвостовым разделителем;
- `docs/CURRENT-GOAL.md`, `docs/decisions/0008-phase-6-docs-lean.md`,
  `docs/checkpoints/C8-phase-6-docs-lean.md`.

Осознанно оставлено/исключено: двойной разбор флагов CLI (меняет видимое
поведение `parseArgs`/`-h` и тесты, ценность мала); сигнатуры
`namespaceSkill`/`diskManifest`; политика слабого `proxy-secret` (SEC-04 —
needs-decision, лимитер уже в фазе 1); GUI LOW и остатки C5/C6 — вне scope,
требуют дизайн-решений/инфраструктуры; LOW 17–22 из `errors.md` закрыты
ранее; GUI-форма сервера уже имеет поля OAuth (фаза 4) — устаревшее
наблюдение закрыто.

## Ворота

```bash
bash scripts/docs-check.sh                    # ссылки, пути, сироты, паритет, anchors, TestDocs
bash scripts/release-docs-check.sh v0.9.5     # пины, архивы, server.json, SECURITY
bash scripts/tests/version-pins-test.sh       # регрессия bump_version_pins
bash scripts/gate.sh --full                   # gofmt/build/vet/тесты + sandbox/panel/gui/contract/deploy
make ci                                       # golangci-lint + gitleaks + gate
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
git status --porcelain
```

Внешние ворота: PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev`
из `openchamber/phase-6-docs-lean` (EN+RU описание, OPEN/MERGEABLE, не
смержен); GitHub checks на `5248e6c` — все 16 checks pass (workflow run
49884226989, CodeQL run 49884227025); docs-only финальный коммит: отдельный
CI-прогон в PR #111, итог фиксируется в PR #111.

## Факты на текущий момент

Проверено 2026-12-16 в рабочем дереве ветки `openchamber/phase-6-docs-lean`
(коммиты и финальные прогоны — за оркестратором):

- **Документация/паритет:** изменены пары `docs/en|ru/panel.md`,
  `configuration.md`, `cli.md`, `versioning.md`, `agentbench-testing.md`,
  `dev/release.md`; заголовки в каждой паре совпадают по числу и уровням,
  объём в пределах ±5% по `wc -m` (максимум отклонения —
  `dev/release.md` −3,10%; `agentbench-testing.md` −2,46%; `panel.md`
  −1,25%; `cli.md` −0,79%; `versioning.md` +0,36%; `configuration.md`
  −0,33%). `CHANGELOG.md`/`CHANGELOG.ru.md` — `[Unreleased]` →
  `v0.9.5...HEAD`, определение `[0.9.5]`, раздел `Docs`/`Документация` и
  записи о lean/LOW. `docs/history/index.md` — строка
  `2026-12-11-spec-coverage` и убрана пустая строка перед `2026-11-18`.
- **`bash scripts/docs-check.sh`:** exit 0; `ok links resolve`, `ok no
  personal paths`, `ok no orphans`, `ok language parity`, `ok anchors (35)`,
  `ok doc freshness (code-derived facts)`.
- **`bash scripts/release-docs-check.sh v0.9.5`:** exit 0; вывод:
  `release docs check: tag=v0.9.5 version=0.9.5`, `ok pin README.md`,
  `ok pin README.ru.md`, `ok pin docs/en/install.md`, `ok pin docs/ru/install.md`,
  `ok pin server.json`, `ok SECURITY supported version 0.9.x`,
  `ok archive name: mcprig_0.9.5_linux_amd64.tar.gz`,
  `ok archive tokens in docs match mcprig_0.9.5_`, `release docs check passed`.
- **`bash scripts/tests/version-pins-test.sh`:** exit 0; `version-pins test:
  PASS`.
- **`make ci`:** exit 0; golangci-lint v2.15.0 `0 issues.`; gitleaks v8.30.1
  `1022 commits scanned`, `no leaks found`; внутри `gate.sh` — gofmt/build/vet,
  `go test ./... -race -count=1 -p 1` все пакеты `ok`, docs-check 6 ok
  anchors 35, version-pins PASS, `GATE OK` / `CI LOCAL OK`.
- **`bash scripts/gate.sh --full`:** exit 0, `GATE OK (full)`: полный
  `go test -race` (все пакеты `ok`), docs-check 6 ok anchors 35, version-pins
  PASS; sandbox-e2e 14/14 PASS (`ИТОГ: все проверки прошли`); `panel.cjs` —
  `total 40, skipped 0, failed 0`; `gui-phase4.cjs` — `total 17, failed 0`
  (`ok S1..S4/A1/A2/G1/T1/M1/K1/K2/Z1..Z3/O1/O2/W1`); contract-e2e
  (`E2E_AUTH=1`) — `TestContract*` PASS, `ok github.com/akrhin/mcprig/e2e
  0.273s`; deploy-matrix — `23 проверок прошло, 0 провалено`,
  `DEPLOY MATRIX OK`.
- **Прочие ворота:** `openspec validate --all` — `20 passed, 0 failed`
  (только предупреждения); `node scripts/codemap.mjs changes --root ./` —
  `No changes detected`, exit 0; `git diff --check` — exit 0.
- **Уточнение про `codemap.md`:** полный `bash scripts/gate.sh --full`
  прогнан до правки только комментариев/ссылок в `codemap.md`
  (docs/precommit) — код и тесты после него не менялись; `docs-check`
  прогнан после правки `codemap.md`.
- **Ревью:** proctor — **PASS** по тестам (полный
  `go test ./... -race -count=1 -p 1` exit 0, повторы на флейки зелёные,
  мутации M1–M3 убиты; LOW F2/F3 закрыты fixer'ом после замечаний:
  `TestReloadBudgetDefault` + усиленный
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns` с mutation evidence).
  arbiter раунд-1 — **CHANGES REQUIRED** (docs↔scripts, CHANGELOG, HDAE,
  пропущенный LOW #8 `apiKeyIssue`/`apiKeyNote`) → исправлено (включая
  `apiKeyRevoke` и `key_race_test.go` с `issue`/`note`/`revoke` + mutation
  evidence; docs/CHANGELOG/HDAE обновлены; нумерация комментариев
  `release-docs-check.sh`). documenter-live раунд-1 (независимый) —
  **CHANGES REQUIRED** (версии/релиз-скрипты, CHANGELOG, HDAE, формулировка
  `configuration`) → исправлено. Финальное повторное ревью на итоговом
  дереве: arbiter — **PASS** (все 4 major прошлого раунда закрыты;
  единственный minor — дрейф file:line в `codemap.md` — исправлен fixer'ом
  в прекоммитном дереве); proctor — **PASS** (F2/F3/LOW #8 достаточны,
  `-race -count=10` зелёные); documenter-live — **PASS**
  (docs-check/release-docs-check/version-pins/codemap зелёные, паритет
  20 пар 1:1 ±5%). Коммит `5248e6c` (`fix(phase-6): lean, LOW-долги и
  документация EN+RU`) в ветке `openchamber/phase-6-docs-lean` (от `dev`
  `c12bb8e`) запушен в GitHub `gh` (https://github.com/akrhin/mcprig.git),
  открыт PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev`
  (EN+RU описание), не смержен; PR OPEN/MERGEABLE; GitHub checks на
  `5248e6c` — все 16 checks pass (workflow run 49884226989, CodeQL run
  49884227025, check run 153728462757; `gh pr checks 111 --watch` exit 0).
  CI-прогон относится к `5248e6c`; этот финальный docs-only коммит с фактами
  CI запускает отдельный прогон в PR #111 — его результат не заявляется
  заранее, итог фиксируется в PR #111.
- **Lean/LOW (fixer):** изменения отражены в рабочем дереве (список — в
  «Цель этапа»); финальные локальные ворота выше — зелёные.

## Не-цели

- Изменение контракта API, HTTP-статусов, команд и конфига; lean/LOW-правки
  фазы 6 меняют реализацию, тексты части логов и поведение релизных скриптов
  (`X.Y.Z` без суффикса) в рамках плана, а не публичный контракт.
- Правка `master`, тег/релиз/публикация, перенос отчётов аудита 2026-12-15
  (внешний каталог фазы) в репозиторий или переписывание `docs/history/`.
- Выдумывание строк истории или индекса аудитов без существующего артефакта.

## Приёмка

Документационные правки и lean/LOW внесены в рабочее дерево с паритетом
EN+RU (заголовки 1:1, объём ±5%); локальные финальные ворота оркестратора
зелёные: `docs-check.sh` — exit 0 (6 ok, anchors 35),
`release-docs-check.sh v0.9.5` — exit 0, `version-pins-test.sh` — PASS,
`make ci` — exit 0 (`GATE OK` / `CI LOCAL OK`), `bash scripts/gate.sh
--full` — exit 0 (`GATE OK (full)`: sandbox-e2e 14/14, panel.cjs 40/0,
gui-phase4.cjs 17/0, contract-e2e `E2E_AUTH=1` PASS, deploy-matrix 23/0);
`openspec validate --all` — `20 passed, 0 failed`, codemap — `No changes
detected`, `git diff --check` — exit 0; финальное повторное ревью на итоговом
дереве: arbiter — **PASS** (4 major прошлого раунда закрыты; minor дрейф
file:line `codemap.md` исправлен fixer'ом в прекоммитном дереве), proctor —
**PASS** (F2/F3/LOW #8 достаточны, `-race -count=10` зелёные),
documenter-live — **PASS** (docs-check/release-docs-check/version-pins/
codemap зелёные, паритет 20 пар 1:1 ±5%). Коммит `5248e6c`
(`fix(phase-6): lean, LOW-долги и документация EN+RU`) запушен в GitHub
`gh` (https://github.com/akrhin/mcprig.git), открыт PR
[#111](https://github.com/akrhin/mcprig/pull/111) в `dev` (EN+RU описание),
не смержен; `master`, тег и релиз не затрагиваются. Полный `gate.sh --full`
прогнан до правки только комментариев/ссылок в `codemap.md` (код/тесты не
менялись), `docs-check` — после неё. PR
[#111](https://github.com/akrhin/mcprig/pull/111) — OPEN/MERGEABLE, checks
на `5248e6c` все 16 pass (workflow run 49884226989; CodeQL run 49884227025:
`analyze (go)` 2m37s, `analyze (javascript-typescript)` 1m11s); docs-only
финальный коммит: отдельный CI-прогон в PR #111, итог фиксируется в PR #111.

## Открытые

- Мерж PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` — за
  lead; docs-only финальный коммит: отдельный CI-прогон в PR #111.
- Отчёты аудита 2026-12-15 лежат во внешнем каталоге фазы (вне репозитория);
  в `docs/history/index.md` они не вносились, потому что артефактов в
  репозитории нет.
- Долги из `docs/en|ru/versioning.md` («Open since 0.9.5»: строка Keep a
  Changelog + SemVer, пины `deploy/README.md` в релизной проверке, `@sha256`
  и дайджесты образов) остаются открытыми — этап их только честно помечает.
