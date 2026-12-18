# 0008 — Фаза 6: документация, lean и LOW-долги

- **Дата:** 2026-12-16
- **Статус:** правки внесены в рабочее дерево ветки
  `openchamber/phase-6-docs-lean` (база `dev` `c12bb8e`): документация
  EN+RU, lean/LOW-правки fixer'а (включая LOW #8 `code.md` — nil-check
  `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke` с регрессионным тестом — и
  перенумерацию комментариев шагов `scripts/release-docs-check.sh`),
  HDAE-записи. Локальные финальные ворота оркестратора зелёные:
  `docs-check.sh` — exit 0 (`6 ok`, anchors 35), `release-docs-check.sh
  v0.9.5` — exit 0, `version-pins-test.sh` — PASS, `make ci` — exit 0
  (`golangci-lint v2.15.0 0 issues.`, `gitleaks v8.30.1 1022 commits
  scanned`, `no leaks found`, `GATE OK` / `CI LOCAL OK`), `bash
  scripts/gate.sh --full` — exit 0, `GATE OK (full)` (sandbox-e2e 14/14,
  `panel.cjs` 40/0 failed, `gui-phase4.cjs` 17/0 failed, contract-e2e
  `E2E_AUTH=1` PASS, deploy-matrix 23/0). Ревью proctor — PASS; замечания
  раунда-1 arbiter и documenter-live исправлены. Финальное повторное ревью
  на итоговом дереве: arbiter — PASS (4 major прошлого раунда закрыты;
  minor дрейф file:line `codemap.md` исправлен fixer'ом в прекоммитном
  дереве), proctor — PASS (F2/F3/LOW #8 достаточны, `-race -count=10`
  зелёные), documenter-live — PASS (docs-check/release-docs-check/
  version-pins/codemap зелёные, паритет 20 пар 1:1 ±5%). Коммит `5248e6c`
  (`fix(phase-6): lean, LOW-долги и документация EN+RU`) в ветке
  `openchamber/phase-6-docs-lean` (от `dev` `c12bb8e`) запушен в GitHub
  `gh` (https://github.com/akrhin/mcprig.git), открыт PR
  [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` (EN+RU
  описание), не смержен; PR OPEN/MERGEABLE; GitHub checks на `5248e6c` — все
  16 checks pass (workflow run 49884226989: 13 jobs pass, `macos` 9m18s
  сначала pending, затем успешен; CodeQL pass, run 49884227025: `analyze
  (go)` 2m37s, `analyze (javascript-typescript)` 1m11s, check run
  153728462757; `gh pr checks 111 --watch` exit 0). CI-прогон относится к
  `5248e6c`; финальный docs-only коммит с фактами CI запускает отдельный
  прогон в PR #111, его результат не заявляется заранее, итог фиксируется в
  PR #111. 0.9.5 выпущен 2026-12-12 (тег `v0.9.5` на
  `db4f74e`, `master` `1c12531`); фазы 0–5 (PR #104–#109) и фикс CodeQL
  alert #173 (PR #110) влиты в `dev` `c12bb8e`.
- **Провенанс:** план фазы 6 и решения владельца — `human-set`; конкретные
  формулировки, ссылки, lean-техника и выбор минимальной правки —
  `agent-proposed`; факты поведения (коды `400`/`404`, OAuth `offline_access`,
  байты/хеши, режимы файлов) — `fixed-by-test` / проверены по коду, тестам и
  живому OAuth-прогону 2026-12-15; proctor — PASS по тестам (мутации M1–M3
  убиты, LOW F2/F3 закрыты тестами `TestReloadBudgetDefault` и усиленным
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns`); замечания раунда-1
  arbiter (docs↔scripts, CHANGELOG, HDAE, LOW #8 `apiKeyIssue`/`apiKeyNote`)
  и независимого documenter-live (версии/релиз-скрипты, CHANGELOG, HDAE,
  формулировка `configuration`) исправлены; финальное повторное ревью на
  итоговом дереве — PASS (arbiter/proctor/documenter-live)
- **Ветка:** `openchamber/phase-6-docs-lean` (база `dev` `c12bb8e`); коммит
  `5248e6c` (`fix(phase-6): lean, LOW-долги и документация EN+RU`) запушен в
  GitHub `gh` (https://github.com/akrhin/mcprig.git), открыт PR
  [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` (EN+RU описание),
  не смержен; PR OPEN/MERGEABLE; GitHub checks на `5248e6c` — все 16 checks
  pass (workflow run 49884226989, CodeQL run 49884227025); docs-only
  финальный коммит: отдельный CI-прогон в PR #111
- **План:** план исправления аудита 2026-12-15, фаза 6 (строки 101–108,
  OAuth 125–136); отчёты аудита 2026-12-15 `docs.md`, `lean.md`, `code.md` и
  `errors.md`

## Контекст

Фазы 0–5 закрыли ворота и процесс, безопасность, целостность, платформы,
GUI/UX и тесты ([0001](0001-phase-0-gates.md),
[0002](0002-phase-1-security.md), [0003](0003-phase-2-integrity.md),
[0004](0004-phase-3-platforms.md), [0005](0005-phase-4-gui.md),
[0006](0006-phase-5-tests.md)), затем в `dev` влит отдельный фикс CodeQL
alert #173 ([0007](0007-codeql-173.md)). Осталась фаза 6 — документация,
lean и LOW-долги по аудиту 2026-12-15:

- `docs/en/panel.md:669-670` и `docs/ru/panel.md:681` утверждали, что `id` и
  `token` в теле создания набора игнорируются; в коде
  `internal/manager/api.go:1759-1762` клиентский `id` — `400`
  (`id задаёт менеджер из поля name — уберите id из тела`), а игнорируется
  только `token` (`delete(obj, "token")`); строка таблицы маршрутов уже
  говорила, что `id` — `400`;
- `CHANGELOG.md`/`CHANGELOG.ru.md` после 0.9.5 не имели определения
  `[0.9.5]`, а `[Unreleased]` вёл на `v0.9.4...HEAD`;
  `docs/en|ru/versioning.md:188` называл это состояние «compare links current
  (`Unreleased` → `v0.9.4...HEAD`, 0.9.2–0.9.4 defined)», а строка 196 «Land
  by 0.9.5» перечисляла так и не сделанные долги как план к вышедшему
  релизу;
- `docs/history/index.md` не содержал строки существующего аудита
  `audits/2026-12-11-spec-coverage.md`, а пустая строка перед
  `2026-11-18-full-repo-audit.md` разрывала таблицу аудитов на две. Отчёты
  аудита 2026-12-15 лежат вне репозитория (внешний каталог фазы), файлов
  под них в `docs/history/` нет — выдумывать строки нельзя;
- таблица Top level в `docs/en|ru/configuration.md:41-51` не перечисляла
  `rateLimit`, `profiles` и `search`, хотя поля есть в
  `internal/config/config.go:1117-1122` (`Config.RateLimit`, `Profiles`,
  `Search`) и описаны отдельными разделами ниже;
- OAuth-документация не упоминала `offline_access`. Живой OAuth-прогон
  2026-12-15 (Keycloak 26.1.5) подтвердил: `internal/oauth/handler.go:126`
  всегда включает `RequestRefreshToken: true`, go-sdk добавляет
  `offline_access` в scope, если провайдер его объявляет, а Keycloak без
  realm-роли/scope `offline_access` у пользователя падает на обмене кода
  `CODE_TO_TOKEN_ERROR ... error="not_allowed", reason="Offline tokens not
  allowed for the user or client"` и не выдаёт refresh-токен;
- `docs/en|ru/agentbench-testing.md` §3.1 ссылались на
  `internal/mcpserver/search_holdout_test.go:56` и
  `search_eval_test.go:155` как на существующие проверки; в текущем дереве
  таких файлов и тестов нет (`git ls-tree` / grep), а замороженный файл
  `internal/mcpserver/testdata/search_holdout.json:2` содержит canonical-хеш
  `7df680a6…` (сырой хеш файла — `2a64655f…`);
- счётчики приёмки панели «39/27» из письма `docs.md` в текущем `dev` уже
  исправлены фазой 5: `docs/anchors.txt` закрепляет 40, остальные значения
  (28 без stdio, 12 с `ACC_DAP`) — в `docs/en|ru/dev/development.md` и
  `scripts/acceptance/panel.cjs`; grep по docs не находит
  «39 things/27 steps/39 вещей/27 шагов»;
- LOW живого OAuth-теста «GUI-форма сервера не содержит полей OAuth» уже
  закрыт фазой 4: `web/index.html` содержит `#sf-oauth`
  (`disabled`, `callbackPort`, `redirectUrl`, `clientId`, `clientSecret`,
  `scopes`), `gui-phase4.cjs` проверяет поля, `docs/en|ru/panel.md` (Server
  editor) и `CHANGELOG` это описывают — ограничение устарело, отдельная
  оговорка не нужна;
- lean-аудит (`lean.md`) подтверждённого мёртвого прод-кода не нашёл,
  только дубли/остатки: модель скиллов и конвертеры,
  `v0.7.0-baseline`/`v0.7.0-improved` в релизных скриптах и тестах,
  `saveVectors` мимо `atomicfile.WriteNoSync`, `containsName`/`exposes`/
  `_ = envLine`; отдельно LOW #8 `code.md` — паника
  `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke` при конкурентном удалении набора
  между записью и повторным чтением.

## Решение

Границы и реализация фазы 6 (ветка `openchamber/phase-6-docs-lean`, база
`dev` `c12bb8e`):

1. **`panel.md`/`panel.md` (RU): `id` — `400`, `token` игнорируется.**
   Строка prose приведена к коду и таблице маршрутов:
   «`token` in a create body is ignored; a client-supplied `id` is `400`» /
   «`token` в теле создания игнорируется; присланный клиентом `id` — `400`».
   **Провенанс:** `agent-proposed` (формулировка), `fixed-by-test` (факт
   `api.go:1759-1762`).
2. **OAuth `offline_access` в docs EN+RU.** В `configuration.md` (`## oauth`)
   и `panel.md` (`## OAuth`), а также коротко в `cli.md` (`## auth`)
   добавлено: поток всегда запрашивает refresh-токен; если метаданные
   провайдера перечисляют `offline_access`, MCP SDK добавляет его в scopes
   даже при своём `scopes`; Keycloak требует у пользователя роль/scope
   `offline_access`, иначе обмен кода падает с `Offline tokens not allowed
   for the user or client` и refresh-токен не выдаётся, поэтому роль выдают
   до входа. Утверждение сужено до проверенного: «сохранённый ранее
   access-токен невозможно обновить» не заявляется (живой прогон проверял
   обмен кода до/после назначения роли). **Провенанс:** `agent-proposed`
   (текст), `fixed-by-test` (`handler.go:126` `RequestRefreshToken: true`,
   поведение go-sdk, живой Keycloak-прогон 2026-12-15).
3. **CHANGELOG, versioning и dev/release.** В `CHANGELOG.md` и
   `CHANGELOG.ru.md` добавлено определение
   `[0.9.5]: .../compare/v0.9.4...v0.9.5`, `[Unreleased]` переведён на
   `v0.9.5...HEAD`; под `[Unreleased]` добавлен раздел `Docs`/`Документация`
   и записи о lean/LOW-правках фазы (Fixed/Changed, EN/RU 1:1). В
   `docs/en|ru/versioning.md` факт compare-ссылок обновлён на `v0.9.5...HEAD`
   и `0.9.0–0.9.5 defined`; пункт «Land by 0.9.5» переименован в «Open since
   0.9.5 (planned by 0.9.5, not done)» — декларации Keep a Changelog/SemVer
   в шапке `CHANGELOG.md` нет, `@sha256`/дайджестов в `deploy/README.md` и
   релизном отчёте нет, `release-docs-check.sh` пины `deploy/README.md` не
   проверяет. По замечанию ревью (MAJOR): история `0.7.0-baseline`/
   `0.7.0-improved` переписана как теги в истории git, которые текущие
   скрипты не обрабатывают — `release-notes.sh` ищет точный `## [tag]`,
   `release-docs-check.sh` принимает только `X.Y.Z` (строка предрелизов и
   `docs/en|ru/dev/release.md:78-80,119-122` приведены к этому же виду, пункт
   «обе сборки» убран). **Провенанс:** `agent-proposed`, факт — по
   `scripts/release-notes.sh`, `scripts/release-docs-check.sh` и файлам.
4. **`configuration.md` Top level.** В таблицу добавлены строки `rateLimit`,
   `profiles`, `search` со ссылками `#ratelimit`, `#profiles`, `#search` на
   существующие разделы; поля совпадают с `internal/config/config.go`
   (`Config.RateLimit`, `Profiles`, `Search`). **Провенанс:**
   `agent-proposed`.
5. **`docs/history/index.md`.** Добавлена строка
   `audits/2026-12-11-spec-coverage.md` (аудит read-only на базе `50e2a4a`:
   4 main-спеки покрывают часть тем, 20 непокрытых тем в ledger, все 16
   новых спек заведены в `openspec/specs`, всего 20) и убрана пустая строка
   перед `2026-11-18-full-repo-audit.md`, таблица снова непрерывна. Отчёты
   2026-12-15 в репозиторий не копируются и в индекс не вносятся — файлов
   под них нет. **Провенанс:** `human-set` (правило архива), факт — по
   `docs/history/audits/` и `openspec/specs/`.
6. **`agentbench-testing.md` EN+RU.** Ссылки на несуществующие
   `search_holdout_test.go:56` и `search_eval_test.go:155` убраны;
   формулировка говорит, что отчёт исторический, а тестовых файлов времени
   отчёта в текущем дереве нет; факт двух хешей привязан к замороженному
   файлу `internal/mcpserver/testdata/search_holdout.json:2` (canonical
   `7df680a6…`, сырой файл `2a64655f…`). Исторические числа и
   `docs/history/report-2026-11-21-agentbench-s6.md` не переписываются.
   **Провенанс:** `agent-proposed`, факт — по дереву и `sha256sum`.
7. **Счётчики 40/28/12 и GUI-форма OAuth.** В текущем `dev` счётчики уже
   верны: `docs/anchors.txt` закрепляет 40, 28 без stdio и 12 с `ACC_DAP` —
   в `docs/en|ru/dev/development.md` и `scripts/acceptance/panel.cjs`; форма
   сервера содержит OAuth-поля (фаза 4). Правок не потребовалось, устаревшие
   пункты отчётов закрыты как уже решённые.
8. **HDAE-записи.** Обновлены `docs/CURRENT-GOAL.md`, заведены
   [0008](0008-phase-6-docs-lean.md) и
   [C8](../checkpoints/C8-phase-6-docs-lean.md); финальные факты ворот,
   focused/mutation-свидетельства, CI и PR — за оркестратором.
9. **Lean и LOW (fixer).** В рабочем дереве:
   - модель скиллов/конвертеры: `skillFrontmatter`/`skillResource` —
     алиасы `downstream.SkillFrontmatter`/`SkillResourceRef`
     (`internal/mcpserver/skills.go:130,132`), `Clone` в
     `internal/downstream/skills.go:28` вместо `cloneFrontmatter`,
     использование в `skills_downstream.go`; сигнатуры
     `namespaceSkill`/`diskManifest` сохранены, байты `toollock.SkillHash`/
     `SkillHashV1` и маркеров `.mcprig.json` не менялись;
   - релизные скрипты: `scripts/release-notes.sh` больше не срезает
     `-baseline`/`-improved`, `scripts/release-docs-check.sh` принимает
     только `X.Y.Z`, ветка проверки двух сборок удалена, комментарии шагов
     перенумерованы (`#2`–`#5`); `internal/mcpserver/docs_coverage_test.go`
     `normalizeVersion` оставляет только `v`-префикс и тесты обновлены;
   - `scripts/gate.sh:18-21` сбрасывает унаследованные `MCPRIG_*`;
   - `saveVectors` (`internal/mcpserver/vectorcache.go:64-75`) пишет через
     `atomicfile.WriteNoSync` (временный файл+rename, 0600/0700, без fsync) и
     оборачивает ошибки как `кэш векторов: %w`; API кэша прежний, но
     реализация и часть путей ошибок/текста лога теперь следуют
     `atomicfile`; тест `TestVectorCacheFileModes`
     (`vectorcache_test.go:32`);
   - `containsName` заменён `slices.Contains` в `api.go`/`oauth.go`/
     `probe.go`, `exposes` — в `resources.go:20`, удалено `_ = envLine` в
     `cmd/mcprig/doctor.go`;
   - `scrubDataDir` срезает хвостовой `/`/`\` у `dataDir`
     (`internal/manager/skills.go:202`), тест
     `TestScrubDataDirCutsNativeAndSlashPrefix`;
   - **LOW #8 `code.md`:** в `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke`
     проверка `nil` после повторного `m.store.Set(id)` при конкурентном
     удалении набора (`internal/manager/api.go:2343-2346,2460-2463,2502-2505`)
     отвечает `404` (`набор … не найден`) вместо разыменования; шов
     `keyWriteHook` (`internal/manager/api.go:2316-2318`), регрессия
     `TestKeyWriteRaceWithSetDeleteReturnsNotFound`
     (`internal/manager/key_race_test.go:12`) покрывает все три обработчика
     (`issue`/`note`/`revoke`);
   - **committed-ошибка dir-копии скилла:** `logSkillCopyUpdateError`
     (`internal/mcpserver/skills_copy.go:81`) пишет саму ошибку
     (`копия записана, но durability не подтверждена: …`) вместо `копия не
     обновлена`, откат с committed-восстановлением пишет `прежняя копия
     восстановлена, но durability не подтверждена`; тесты
     `TestPhase2SkillCopyDirCallerLogsDurability` и
     `TestPhase2SkillCopyRollbackCommittedRestoreWarns`
     (`internal/mcpserver/skills_copy_phase2_test.go:164,200`);
   - тестовые швы/тесты: `reloadBudget` var
     (`internal/manager/runtime.go:63`) + `shortenReloadBudget`, `fixNow`
     (`internal/stats/history_test.go:44`) против полуночного флейка,
     `TestSessionStoreGet` (`panel_audit_test.go:318`), тесты режимов
     векторов и копий скиллов.
   **Провенанс:** `agent-proposed` (техника), `fixed-by-test` (тесты;
   точные числа focused/mutation и свидетельства fixer'а дописывает
   оркестратор после прогонов).
10. **Осознанно оставлено/исключено.** Двойной разбор флагов CLI
    (`parseArgs` + `run*`) — изменение меняет видимое поведение
    `parseArgs`/`-h` и тесты при малой ценности; сигнатуры
    `namespaceSkill`/`diskManifest` не трогались (только типы и `Clone`);
    политика слабого `proxy-secret` (SEC-04) — needs-decision на момент
    фазы 6, закрыто решением владельца 2026-12-16 (`human-set`): предупреждение
    при `MCPRIG_PROXY_SECRET` короче 32 символов + лимитер 10/мин из фазы 1,
    старт не запрещать, код не менялся; GUI LOW и остатки C5/C6 — вне scope/требуют
    дизайн-решений/инфраструктуры; LOW 17–22 из `errors.md` закрыты ранее.

## Альтернативы и границы

- Скопировать отчёты аудита 2026-12-15 в `docs/history/audits/` и завести
  строки индекса — отвергнуто: отчёты живут во внешнем каталоге фазы,
  правило архива требует реального файла в репозитории; в индекс добавлен
  только существующий `2026-12-11-spec-coverage.md`.
- Переписать `docs/history/report-2026-11-21-agentbench-s6.md` и убрать из
  него имена тестов — отвергнуто: архив не обновляется; исправлена только
  продуктовая страница `agentbench-testing.md`, где исторические цифры
  отделены от текущего дерева.
- Вносить в `versioning.md` новые обещания вместо честной пометки долгов —
  отвергнуто: фаза 6 документационная, долги помечены «Open since 0.9.5» и
  остаются открытыми.
- Сохранять обработку суффиксов `-baseline`/`-improved` в скриптах — не
  нужно после lean-правки: теги `v0.7.0-*` остаются только в истории git,
  текущие релизы `X.Y.Z`.
- Отдельная оговорка «pre-registered OAuth задаётся только seed/импортом» —
  не нужна: фаза 4 добавила OAuth-поля в форму сервера, ограничение
  устарело.
- Границы: контракт API, HTTP-статусы, команды и конфиг не меняются;
  наблюдаемые в рамках фазы изменения — тексты части логов
  (`saveVectors`, committed-ошибки копий скиллов), поведение релизных
  скриптов (`X.Y.Z` без суффикса, сброс `MCPRIG_*` в `gate.sh`) и ответ
  `404` при гонке удаления набора с выдачей/подписью ключа; `master`, тег и
  релиз не трогаются.

## Финальные локальные ворота и ревью (2026-12-16)

- **`make ci`:** exit 0; golangci-lint v2.15.0 `0 issues.`; gitleaks v8.30.1
  `1022 commits scanned`, `no leaks found`; внутри `gate.sh` —
  gofmt/build/vet, `go test ./... -race -count=1 -p 1` все пакеты `ok`,
  docs-check 6 ok anchors 35, version-pins PASS, `GATE OK` / `CI LOCAL OK`.
- **`bash scripts/gate.sh --full`:** exit 0, `GATE OK (full)`: полный
  `go test -race` (все пакеты `ok`), docs-check 6 ok anchors 35, version-pins
  PASS; sandbox-e2e 14/14 PASS (`ИТОГ: все проверки прошли`); `panel.cjs` —
  `total 40, skipped 0, failed 0`; `gui-phase4.cjs` — `total 17, failed 0`;
  contract-e2e (`E2E_AUTH=1`) — `TestContract*` PASS, `ok
  github.com/akrhin/mcprig/e2e 0.273s`; deploy-matrix — `23 проверок
  прошло, 0 провалено`, `DEPLOY MATRIX OK`.
- **Прочие ворота:** `bash scripts/docs-check.sh` — exit 0 (6 ok, anchors 35);
  `bash scripts/release-docs-check.sh v0.9.5` — exit 0 (`release docs check:
  tag=v0.9.5 version=0.9.5`, `ok pin README.md`, `ok pin README.ru.md`,
  `ok pin docs/en/install.md`, `ok pin docs/ru/install.md`, `ok pin
  server.json`, `ok SECURITY supported version 0.9.x`, `ok archive name:
  mcprig_0.9.5_linux_amd64.tar.gz`, `ok archive tokens in docs match
  mcprig_0.9.5_`, `release docs check passed`); `bash
  scripts/tests/version-pins-test.sh` — exit 0, `version-pins test: PASS`;
  `openspec validate --all` — `20 passed, 0 failed` (только предупреждения);
  `node scripts/codemap.mjs changes --root ./` — `No changes detected`,
  exit 0; `git diff --check` — exit 0. Паритет EN/RU — в пределах ±5%
  (максимум −3,10%, `dev/release.md`), заголовки 1:1.
- **Ревью:** proctor — PASS по тестам (полный `go test ./... -race -count=1
  -p 1` exit 0, повторы на флейки зелёные, мутации M1–M3 убиты; LOW F2/F3
  закрыты fixer'ом после замечаний: `TestReloadBudgetDefault` + усиленный
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns` с mutation evidence).
  arbiter раунд-1 — CHANGES REQUIRED (docs↔scripts, CHANGELOG, HDAE,
  пропущенный LOW #8 `apiKeyIssue`/`apiKeyNote`) → исправлено (включая
  `apiKeyRevoke` и `key_race_test.go` с `issue`/`note`/`revoke` + mutation
  evidence; docs/CHANGELOG/HDAE обновлены; нумерация комментариев
  `release-docs-check.sh`). documenter-live раунд-1 (независимый) — CHANGES
  REQUIRED (версии/релиз-скрипты, CHANGELOG, HDAE, формулировка
  `configuration`) → исправлено.
- **Финальное повторное ревью на итоговом дереве:** arbiter — **PASS** (все
  4 major прошлого раунда закрыты; единственный minor — дрейф file:line в
  `codemap.md` — исправлен fixer'ом в прекоммитном дереве); proctor —
  **PASS** (F2/F3/LOW #8 достаточны, `-race -count=10` зелёные);
  documenter-live — **PASS** (docs-check/release-docs-check/version-pins/
  codemap зелёные, паритет 20 пар 1:1 ±5%).
- **Коммит и PR:** `5248e6c` (`fix(phase-6): lean, LOW-долги и документация
  EN+RU`) в ветке `openchamber/phase-6-docs-lean` (от `dev` `c12bb8e`),
  запушен в GitHub `gh` (https://github.com/akrhin/mcprig.git); PR
  [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` открыт (EN+RU
  описание), OPEN/MERGEABLE, не смержен; `master` и тег не трогались.
  GitHub checks на `5248e6c` — все 16 checks pass: workflow run 49884226989
  (`verify` 8m15s, `macos` 9m18s — сначала pending, затем успешен, `windows`
  5m15s, `lint` 1m0s, `secrets` 1m12s, `vuln` 36s, `docs` 51s, `web` 6s,
  `docker` 5s, `acceptance` 2m32s, `sandbox-e2e` 1m2s, `contract-e2e` 39s,
  `review` 7s pass); CodeQL pass — run 49884227025 (`analyze (go)` 2m37s,
  `analyze (javascript-typescript)` 1m11s), check run 153728462757;
  `gh pr checks 111 --watch` exit 0. Оговорка: CI-прогон относится к коммиту
  `5248e6c`; финальный docs-only коммит с фактами CI запускает отдельный
  прогон в PR #111 — его результат не заявляется заранее, итог фиксируется в
  PR #111.
- Полный `bash scripts/gate.sh --full` прогнан до правки только
  комментариев/ссылок в `codemap.md` (docs/precommit): код и тесты после
  него не менялись, `docs-check` прогнан после правки.

## Следствия и риски

- Мерж PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` — за
  lead; docs-only финальный коммит с фактами CI: отдельный CI-прогон в PR
  #111, итог фиксируется в PR #111.
- Lean/LOW-правки затрагивают релизные скрипты, `gate.sh`, лог копий скиллов
  и кэш векторов; локальные ворота (`make ci`, `gate.sh --full`) зелёные.
- Долги из `versioning.md` («Open since 0.9.5») остаются открытыми; отчёты
  аудита 2026-12-15 в репозитории не появляются.
- После финального коммита возможен новый docs-only или fixer-коммит: его
  CI идёт отдельно и заранее не заявляется.
