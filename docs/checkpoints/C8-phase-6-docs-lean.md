# C8 — Фаза 6: документация, lean и LOW-долги

- **Дата:** 2026-12-16
- **Этап:** фаза 6 плана исправления аудита 2026-12-15 (документация, lean,
  LOW-долги)
- **Ветка:** `openchamber/phase-6-docs-lean`, база `dev` `c12bb8e`; коммит
  `5248e6c` (`fix(phase-6): lean, LOW-долги и документация EN+RU`) запушен
  в GitHub `gh` (https://github.com/akrhin/mcprig.git), открыт PR
  [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` (EN+RU описание),
  не смержен; `master` и тег не трогались.
  0.9.5 выпущен 2026-12-12 (тег `v0.9.5` на `db4f74e`, `master` `1c12531`);
  фазы 0–5 (PR #104–#109) и CodeQL alert #173 (PR #110) влиты в `dev`
  `c12bb8e`.
- **Статус:** документационная часть, lean/LOW-правки fixer'а (включая
  LOW #8 `code.md` — nil-check `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke` с
  регрессионным тестом — и перенумерацию комментариев шагов
  `scripts/release-docs-check.sh`)
  и HDAE-записи внесены в рабочее дерево. Локальные финальные ворота
  оркестратора зелёные: `docs-check.sh` — exit 0 (6 ok, anchors 35),
  `release-docs-check.sh v0.9.5` — exit 0, `version-pins-test.sh` — PASS,
  `make ci` — exit 0 (`0 issues.`, `1022 commits scanned`,
  `no leaks found`, `GATE OK` / `CI LOCAL OK`), `bash scripts/gate.sh
  --full` — exit 0, `GATE OK (full)` (sandbox-e2e 14/14, `panel.cjs` 40/0,
  `gui-phase4.cjs` 17/0, contract-e2e `E2E_AUTH=1` PASS, deploy-matrix
  23/0); `openspec validate --all` — `20 passed, 0 failed`, codemap — `No
  changes detected`. Ревью proctor — PASS; замечания раунда-1 arbiter и
  documenter-live исправлены. Финальное повторное ревью на итоговом дереве:
  arbiter — **PASS** (4 major прошлого раунда закрыты; minor дрейф file:line
  `codemap.md` исправлен fixer'ом в прекоммитном дереве), proctor — **PASS**
  (F2/F3/LOW #8 достаточны, `-race -count=10` зелёные), documenter-live —
  **PASS** (docs-check/release-docs-check/version-pins/codemap зелёные,
  паритет 20 пар 1:1 ±5%). PR [#111](https://github.com/akrhin/mcprig/pull/111)
  — OPEN/MERGEABLE; GitHub checks на `5248e6c` — все 16 checks pass
  (workflow run 49884226989, CodeQL run 49884227025, check run 153728462757;
  `gh pr checks 111 --watch` exit 0). CI-прогон относится к `5248e6c`;
  docs-only финальный коммит с фактами CI запускает отдельный прогон в PR
  #111 — результат не заявляется заранее, итог фиксируется в PR #111.
  Предыдущая фаза —
  [C7](C7-codeql-173.md) (CodeQL alert #173; до неё
  [C6](C6-phase-5-tests.md)).
- **Провенанс:** план фазы 6 и решения владельца — `human-set`; формулировки
  и ссылки документации, lean-техника — `agent-proposed`; факты поведения
  (коды `400`/`404`, `offline_access`, хеши, режимы файлов) —
  `fixed-by-test` / по коду, тестам и живому OAuth-прогону 2026-12-15

## Что сделано

Документационные правки внесены в рабочее дерево ветки (EN+RU, заголовки
1:1, объём в пределах ±5% по `wc -m`):

- **`docs/en/panel.md` и `docs/ru/panel.md`:**
  - строка про тело создания набора исправлена: `token` игнорируется,
    присланный клиентом `id` — `400` (код
    `internal/manager/api.go:1759-1762`; строка таблицы маршрутов уже
    говорила `id` — `400`);
  - в разделе `## OAuth` добавлен абзац: поток всегда запрашивает
    refresh-токен, MCP SDK добавляет `offline_access`, когда провайдер его
    объявляет; Keycloak требует у пользователя роль/scope `offline_access`,
    иначе обмен кода падает с `Offline tokens not allowed for the user or
    client` — роль выдают до нажатия **authorize**.
- **`docs/en/configuration.md` и `docs/ru/configuration.md`:**
  - в таблицу Top level добавлены строки `rateLimit`, `profiles`, `search`
    со ссылками `#ratelimit`, `#profiles`, `#search` (поля
    `internal/config/config.go:1117-1122`: `Config.RateLimit`, `Profiles`,
    `Search`);
  - в разделе `## oauth` добавлен абзац про `offline_access` и требование
    Keycloak (источник: `internal/oauth/handler.go:126`
    `RequestRefreshToken: true`, поведение go-sdk, живой прогон
    2026-12-15); формулировка сужена до проверенного — без роли обмен кода
    падает и refresh-токен не выдаётся, тезис о невозможности обновить
    сохранённый ранее access-токен убран.
- **`docs/en/cli.md` и `docs/ru/cli.md`:** в разделе `## auth` добавлено
  короткое пояснение о всегда запрашиваемом refresh-токене, `offline_access`
  и требовании Keycloak со ссылкой на `configuration.md#oauth`.
- **`docs/en/versioning.md` и `docs/ru/versioning.md`:** факт compare-ссылок
  обновлён (`Unreleased` → `v0.9.5...HEAD`, `0.9.0–0.9.5 defined`); пункт
  «Land by 0.9.5» переименован в «Open since 0.9.5 (planned by 0.9.5, not
  done)»; по замечанию ревью (MAJOR) история `0.7.0-baseline`/
  `0.7.0-improved` переписана как теги в истории git, которые текущие
  скрипты не обрабатывают (`release-notes.sh` ищет точный `## [tag]`,
  `release-docs-check.sh` принимает только `X.Y.Z`), строка предрелизов
  приведена к тому же.
- **`docs/en/dev/release.md` и `docs/ru/dev/release.md`:** пункт о заметках
  релиза переписан под текущее поведение (`release-notes.sh` ищет точный
  `## [tag]`, суффикс не поддерживается); из описания
  `release-docs-check.sh` убран пункт про «обе сборки»/`install.md`
  (ветка удалена lean-правкой).
- **`docs/en/agentbench-testing.md` и `docs/ru/agentbench-testing.md`:**
  убраны ссылки на несуществующие тестовые файлы времени отчёта
  (`internal/mcpserver/search_holdout_test.go:56`,
  `search_eval_test.go:155`); факт canonical-хеша привязан к замороженному
  файлу `internal/mcpserver/testdata/search_holdout.json:2` (`7df680a6…`,
  сырой хеш файла `2a64655f…`); сказано, что тестовых файлов времени отчёта
  в текущем дереве нет; исторические числа и
  `docs/history/report-2026-11-21-agentbench-s6.md` не переписывались.
- **`CHANGELOG.md` и `CHANGELOG.ru.md`:** добавлено определение
  `[0.9.5]: https://github.com/akrhin/mcprig/compare/v0.9.4...v0.9.5`,
  `[Unreleased]` переведён на `v0.9.5...HEAD`; под `[Unreleased]` добавлен
  раздел `Docs`/`Документация` и записи о lean/LOW-правках фазы в
  `Fixed`/`Changed` (EN/RU 1:1): релизные скрипты принимают только `X.Y.Z`
  и не срезают суффикс, `gate.sh` сбрасывает унаследованные `MCPRIG_*`, лог
  committed-ошибки dir-копии скилла, `saveVectors` через
  `atomicfile.WriteNoSync` с обёрткой `кэш векторов: %w`, nil-check
  `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke`, lean-чистка и тестовые
  швы/тесты.
- **`docs/history/index.md`:** добавлена строка существующего аудита
  `audits/2026-12-11-spec-coverage.md` (read-only на базе `50e2a4a`: 4
  main-спеки покрывают часть тем, 20 непокрытых тем в ledger, все 16 новых
  спек заведены в `openspec/specs`, всего 20); убрана пустая строка перед
  `2026-11-18-full-repo-audit.md`, таблица снова непрерывна. Отчёты аудита
  2026-12-15 в репозитории отсутствуют (внешний каталог фазы) — строки для
  них не выдумывались и файлы не копировались.
- **`docs/CURRENT-GOAL.md`, `docs/decisions/0008-phase-6-docs-lean.md`,
  `docs/checkpoints/C8-phase-6-docs-lean.md`:** обновлён этап, решение 0008 и
  этот checkpoint заполнены фактическими сведениями; финальные ворота/CI/PR
  и focused/mutation-числа — за оркестратором.
- **Проверено, правок не потребовалось:** счётчики приёмки панели —
  `docs/anchors.txt` закрепляет 40, 28 без stdio и 12 с `ACC_DAP` — в
  `docs/en|ru/dev/development.md` и `scripts/acceptance/panel.cjs` (grep по
  docs не находит «39 things/27 steps/39 вещей/27 шагов»); GUI-форма
  сервера уже содержит поля OAuth (`web/index.html` `#sf-oauth`,
  `gui-phase4.cjs`, `docs/en|ru/panel.md` → Server editor, фаза 4), поэтому
  LOW-наблюдение живого OAuth-теста «полей OAuth нет» устарело и отдельной
  оговорки не требует.

### Lean/LOW (fixer, в рабочем дереве)

- **Модель скиллов:** `skillFrontmatter`/`skillResource` —
  `type ... = downstream.SkillFrontmatter`/`SkillResourceRef`
  (`internal/mcpserver/skills.go:130,132`); `SkillFrontmatter.Clone`
  (`internal/downstream/skills.go:28`) заменил `cloneFrontmatter`,
  `ManifestFromSkill`, `namespaceSkill`, `diskManifest` используют `Clone`;
  сигнатуры `namespaceSkill`/`diskManifest` сохранены, байты
  `toollock.SkillHash`/`SkillHashV1` и маркеров `.mcprig.json` не менялись.
- **Релизные скрипты и тесты:** `scripts/release-notes.sh` больше не срезает
  `-baseline`/`-improved` (только `tag#v`, точный раздел `## [tag]`);
  `scripts/release-docs-check.sh` принимает только `^[0-9]+\.[0-9]+\.[0-9]+$`,
  ветка проверки двух сборок удалена, регулярки пинов без суффикса,
  комментарии шагов перенумерованы (`#0`–`#5`, пример `v0.9.5`);
  `internal/mcpserver/docs_coverage_test.go` `normalizeVersion` возвращает
  только строку без `v`, `TestDocsVersionNormalize` проверяет `v0.6.7` и
  ` v0.9.5 `, регулярки `TestDocsVersionPins` без суффиксов.
- **Ворота:** `scripts/gate.sh:18-21` перед запуском снимает все
  унаследованные переменные `MCPRIG_*` (`compgen -e MCPRIG_`), чтобы
  шелл-окружение не сдвигало порты/поведение тестов.
- **Кэш векторов:** `saveVectors` (`internal/mcpserver/vectorcache.go:64-75`)
  кодирует gob в `bytes.Buffer` и вызывает `atomicfile.WriteNoSync`
  (временный файл+rename, 0600/0700, без fsync), ошибку оборачивает как
  `кэш векторов: %w`; тест `TestVectorCacheFileModes`
  (`vectorcache_test.go:32`). API кэша прежний, но реализация и часть путей
  ошибок/текста лога теперь следуют `atomicfile`.
- **Lean-чистка:** `containsName` удалён, вызовы заменены
  `slices.Contains` в `internal/manager/api.go`, `oauth.go`, `probe.go`;
  `exposes` в `internal/mcpserver/resources.go:20` — `slices.Contains`;
  удалено `_ = envLine` в `cmd/mcprig/doctor.go`; `scrubDataDir` срезает
  хвостовой `/`/`\` у `dataDir` (`internal/manager/skills.go:202`) с
  расширением `TestScrubDataDirCutsNativeAndSlashPrefix`.
- **LOW #8 `code.md`:** `apiKeyIssue`/`apiKeyNote`/`apiKeyRevoke` проверяют
  `updated == nil`/`set == nil` после повторного `m.store.Set(id)`
  (`internal/manager/api.go:2343-2346,2460-2463,2502-2505`) и отвечают `404`
  (`набор … не найден`) при конкурентном удалении набора вместо паники;
  шов `keyWriteHook` (`internal/manager/api.go:2316-2318`), регрессия
  `TestKeyWriteRaceWithSetDeleteReturnsNotFound`
  (`internal/manager/key_race_test.go:12`) с подтестами
  `issue`/`note`/`revoke`.
- **Committed-ошибка dir-копии скилла:** `logSkillCopyUpdateError`
  (`internal/mcpserver/skills_copy.go:81`) пишет committed-ошибку как есть
  (`копия записана, но durability не подтверждена: …`) вместо `копия не
  обновлена`; вызовы в `skills_downstream.go:999,1218,1522`; откат с
  committed-восстановлением пишет `прежняя копия восстановлена, но durability
  не подтверждена` (`skills_copy.go:512`); тесты
  `TestPhase2SkillCopyDirCallerLogsDurability` и
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns`
  (`skills_copy_phase2_test.go:164,200`).
- **Тестовые швы/тесты:** `reloadBudget` стал var
  (`internal/manager/runtime.go:63`), `shortenReloadBudget` в
  `runtime_phase2_test.go` укорачивает ожидание ack в
  phase2-тестах reload; `fixNow` (`internal/stats/history_test.go:44`)
  фиксирует часы истории на полдень дня; `TestSessionStoreGet`
  (`panel_audit_test.go:318`); `TestKeyWriteRaceWithSetDeleteReturnsNotFound`
  (`internal/manager/key_race_test.go:12`, `issue`/`note`/`revoke`); тесты
  `skills_copy_phase2_test.go`, `vectorcache_test.go`, `skills_api_test.go`.
- **Осознанно оставлено/исключено:** двойной разбор флагов CLI (меняет
  видимое поведение `parseArgs`/`-h` и тесты, ценность мала); сигнатуры
  `namespaceSkill`/`diskManifest`; политика слабого `proxy-secret`
  (SEC-04 — needs-decision на момент фазы 6, закрыто решением владельца
  2026-12-16, `human-set`: предупреждение при `MCPRIG_PROXY_SECRET` короче
  32 символов + лимитер 10/мин из фазы 1, старт не запрещать, код не
  менялся); GUI LOW и остатки C5/C6 —
  вне scope/требуют дизайн-решений/инфраструктуры; LOW 17–22 из `errors.md`
  закрыты ранее.
- **Свидетельства fixer'а и ревью:** proctor — PASS по тестам (полный
  `go test ./... -race -count=1 -p 1` exit 0, повторы на флейки зелёные,
  мутации M1–M3 убиты; LOW F2/F3 закрыты fixer'ом после замечаний:
  `TestReloadBudgetDefault` + усиленный
  `TestPhase2SkillCopyRollbackCommittedRestoreWarns` с mutation evidence).
  arbiter раунд-1 — CHANGES REQUIRED (docs↔scripts, CHANGELOG, HDAE,
  пропущенный LOW #8 `apiKeyIssue`/`apiKeyNote`) → исправлено (включая
  `apiKeyRevoke`, `key_race_test.go` с `issue`/`note`/`revoke` + mutation
  evidence, docs/CHANGELOG/HDAE, нумерацию комментариев
  `release-docs-check.sh`). documenter-live раунд-1 (независимый) — CHANGES
  REQUIRED (версии/релиз-скрипты, CHANGELOG, HDAE, формулировка
  `configuration`) → исправлено.

## Доказательства

- **Документационные ворота на рабочем дереве ветки `openchamber/phase-6-docs-lean`
  (2026-12-16):**

| Команда | rc | Время | Итог |
|---|---|---|---|
| `bash scripts/docs-check.sh` | 0 | — | `ok links resolve`, `ok no personal paths`, `ok no orphans`, `ok language parity`, `ok anchors (35)`, `ok doc freshness (code-derived facts)` — 6 ok |
| `bash scripts/release-docs-check.sh v0.9.5` | 0 | — | `release docs check: tag=v0.9.5 version=0.9.5`; `ok pin README.md`, `ok pin README.ru.md`, `ok pin docs/en/install.md`, `ok pin docs/ru/install.md`, `ok pin server.json`, `ok SECURITY supported version 0.9.x`, `ok archive name: mcprig_0.9.5_linux_amd64.tar.gz`, `ok archive tokens in docs match mcprig_0.9.5_`, `release docs check passed` |
| `bash scripts/tests/version-pins-test.sh` | 0 | — | `version-pins test: PASS` |

- **Паритет EN/RU изменённых пар (заголовки — число и уровни совпадают 1:1,
  объём по `wc -m` в пределах ±5%):**

| страница | EN `wc -m` | RU `wc -m` | разница | заголовки 1:1 |
|---|---|---|---|---|
| `panel.md` | 79 444 | 78 451 | −1,25% | да (18/18) |
| `configuration.md` | 50 592 | 50 427 | −0,33% | да (25/25) |
| `cli.md` | 28 732 | 28 505 | −0,79% | да (16/16) |
| `versioning.md` | 17 380 | 17 443 | +0,36% | да (10/10) |
| `agentbench-testing.md` | 48 493 | 47 299 | −2,46% | да (29/29) |
| `dev/release.md` | 14 761 | 14 303 | −3,10% | да (10/10) |

- **Финальные локальные ворота оркестратора (2026-12-16):**

| Команда | rc | Итог |
|---|---|---|
| `make ci` | 0 | golangci-lint v2.15.0 `0 issues.`; gitleaks v8.30.1 `1022 commits scanned`, `no leaks found`; внутри `gate.sh`: gofmt/build/vet, `go test ./... -race -count=1 -p 1` все пакеты `ok`, docs-check 6 ok anchors 35, version-pins PASS; `GATE OK` / `CI LOCAL OK` (лог фазы вне репозитория) |
| `bash scripts/gate.sh --full` | 0 | `GATE OK (full)`: полный `go test -race` (все пакеты `ok`), docs-check 6 ok anchors 35, version-pins PASS; sandbox-e2e 14/14 PASS (`ИТОГ: все проверки прошли`); `panel.cjs` — `total 40, skipped 0, failed 0`; `gui-phase4.cjs` — `total 17, failed 0` (`ok S1..S4/A1/A2/G1/T1/M1/K1/K2/Z1..Z3/O1/O2/W1`); contract-e2e `E2E_AUTH=1` — `TestContract*` PASS, `ok github.com/akrhin/mcprig/e2e 0.273s`; deploy-matrix — `23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK` (лог фазы вне репозитория, rc `0`) |
| `bash scripts/docs-check.sh` | 0 | 6 ok, anchors 35 |
| `bash scripts/release-docs-check.sh v0.9.5` | 0 | фактический вывод: `release docs check: tag=v0.9.5 version=0.9.5`; `ok pin README.md`, `ok pin README.ru.md`, `ok pin docs/en/install.md`, `ok pin docs/ru/install.md`, `ok pin server.json`, `ok SECURITY supported version 0.9.x`, `ok archive name: mcprig_0.9.5_linux_amd64.tar.gz`, `ok archive tokens in docs match mcprig_0.9.5_`, `release docs check passed` |
| `bash scripts/tests/version-pins-test.sh` | 0 | `version-pins test: PASS` |
| `openspec validate --all` | 0 | `20 passed, 0 failed` (только предупреждения) |
| `node scripts/codemap.mjs changes --root ./` | 0 | `No changes detected` |
| `git diff --check` | 0 | без вывода |

- **Финальное повторное ревью на итоговом дереве:** arbiter — **PASS** (все 4
  major прошлого раунда закрыты; единственный minor — дрейф file:line в
  `codemap.md` — исправлен fixer'ом в прекоммитном дереве); proctor — **PASS**
  (F2/F3/LOW #8 достаточны, `-race -count=10` зелёные); documenter-live —
  **PASS** (docs-check/release-docs-check/version-pins/codemap зелёные,
  паритет 20 пар 1:1 ±5%).
- **Коммит и PR:** `5248e6c` (`fix(phase-6): lean, LOW-долги и документация
  EN+RU`) в ветке `openchamber/phase-6-docs-lean` (от `dev` `c12bb8e`),
  запушен в GitHub `gh`; PR
  [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` открыт (EN+RU
  описание), не смержен; `master` и тег не трогались. Полный `gate.sh
  --full` прогнан до правки только комментариев/ссылок в `codemap.md`
  (код/тесты не менялись), `docs-check` прогнан после неё.
- **GitHub checks на `5248e6c` (PR
  [#111](https://github.com/akrhin/mcprig/pull/111), state OPEN, mergeable
  MERGEABLE, base `dev`, head `openchamber/phase-6-docs-lean`):** все 16
  checks pass. Workflow run 49884226989: `verify` 8m15s, `macos` 9m18s
  (сначала pending, затем успешен), `windows` 5m15s, `lint` 1m0s, `secrets`
  1m12s, `vuln` 36s, `docs` 51s, `web` 6s, `docker` 5s, `acceptance` 2m32s,
  `sandbox-e2e` 1m2s, `contract-e2e` 39s, `review` 7s — pass. CodeQL pass:
  run 49884227025 (`analyze (go)` 2m37s, `analyze (javascript-typescript)`
  1m11s), check run 153728462757. `gh pr checks 111 --watch` — exit 0.
  Оговорка: CI-прогон относится к коммиту `5248e6c`; этот финальный
  docs-only коммит с фактами CI запускает отдельный прогон в PR #111 — его
  результат не заявляется заранее, итог фиксируется в PR #111.

## Риски и открытые

- Мерж PR [#111](https://github.com/akrhin/mcprig/pull/111) в `dev` — за
  lead; docs-only финальный коммит с фактами CI: отдельный CI-прогон в PR
  #111, итог фиксируется в PR #111.
- Lean/LOW-правки меняют тексты части логов (`saveVectors`, committed-ошибки
  копий скиллов), поведение релизных скриптов (`X.Y.Z` без суффикса),
  окружение `gate.sh` и ответ `404` при гонке удаления набора с ключом;
  контракт API/конфига прежний, но это наблюдаемые изменения в рамках плана
  фазы 6.
- Отчёты аудита 2026-12-15 остаются вне репозитория (внешний каталог фазы);
  в `docs/history/index.md` они не вносились, в индекс добавлен только
  существующий `2026-12-11-spec-coverage.md`.
- Долги `docs/en|ru/versioning.md` («Open since 0.9.5») остаются открытыми;
  этап их только честно помечает.
- `master`, тег `v0.9.5` и релиз не затрагивались; после финального коммита
  возможен отдельный docs-only/fixer-коммит, его CI идёт отдельно и заранее
  не заявляется.

## Не-цели

- Изменение контракта API, HTTP-статусов, команд и конфига ради документации
  или lean-чистки.
- Правка `master`, тег/релиз/публикация, перенос внешних отчётов аудита
  2026-12-15 в репозиторий и переписывание `docs/history/`.
- Выдумывание строк индекса аудитов или файлов истории без существующего
  артефакта.
