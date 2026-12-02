# mcprig: локальная сборка fd4df1e и приёмка skills-реализации + регрессии

Дата: 2026-12-02. Каталог: `/tmp/opencode/skills-accept` (detached worktree от `origin/master`).
Живой прокси 0.7.0 (9088/9101/9102) не трогали. `feat/agent-adoption` и теги не трогали.
Продукт не мержился и не публиковался.

## Сборка

| что | значение |
| --- | --- |
| ревизия | `fd4df1e6101bafaa82ed4c52d5819eb7fde0b658` (Merge PR #24, skills A1+A2+B1+B2) |
| команда | `go build -ldflags "-X main.version=0.8.0-accept" -o mcprig ./cmd/mcprig` — exit 0 |
| `./mcprig --version` | `0.8.0-accept` |
| sha256 бинаря | `569560ebcec923e55cefe6ed47d61e70087d51acf0ceca57f889560f50ca7aae` |
| фикстуры | `testskills` `9b241a1c…b8b3`, `testmcp` `8fb5f88f…9184` |
| tracked-изменения | нет (`git status` — только untracked артефакты приёмки) |

## Ворота

| ворота | команда | exit | результат |
| --- | --- | --- | --- |
| статика | `go vet ./...` | 0 | пусто |
| тесты | `go test ./... -race -count=1 -p 1` | 0 | 17 пакетов `ok`, 0 FAIL (`logs/lane-tests.log`) |
| контракт | `E2E_BASE=http://127.0.0.1:9260 scripts/contract-e2e.sh` | 0 | 14 PASS, 0 FAIL, 1 SKIP (`TestContractAPIRequiresAuth` — панель без пароля; `E2E_AUTH=1` не ставили) |
| песочница | `scripts/sandbox-e2e.sh` | 0 | 14 PASS, 0 FAIL, «ИТОГ: все проверки прошли» |
| приёмка панели | `ACC_DAP=./testmcp node scripts/acceptance/panel.cjs` | 0 | 39/39, failed 0 — 3 прогона после фикса D1 |

## Таблица 1. Skills-сценарии (A1/A2/B1/B2)

Пруфы: `logs/acc-skills.json` (38/38 протокольных проверок), `logs/oc-a1.out`, `logs/oc-a2.out`, `logs/oc-b1.out` (живой opencode 2.4.2), PNG панели.

| # | сценарий | итог | пруф |
| --- | --- | --- | --- |
| A1 | discover объявляет `io.modelcontextprotocol/skills` | PASS | initialize: `capabilities.extensions."io.modelcontextprotocol/skills"` (слэш — так в коде и в opencode) |
| A1 | `skills/list` содержит `skill://mcprig/mcprig-usage/SKILL.md` | PASS | `acc-skills.json` A1 |
| A1 | `resources/read` отдаёт тело встроенного SKILL.md байт-в-байт | PASS | sha256 совпал с `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` |
| A1 | ответ `resultType=complete`, `ttlMs=60000`, `cacheScope=public` | PASS | тот же прогон |
| A1 | живой opencode 2.4.2 видит скилл и грузит тело через `skill` | PASS | tool_use `skill` c `id: "mcprig:mcprig-usage"`, в output — строка «up to 8 independent calls in one request» (`logs/oc-a1.out`) |
| A2 | data-dir скилл (`SKILL.md` + `notes.txt` + бинарный `pixel.png`) появляется после reload (SIGHUP-путь, `POST /api/sets/main/reload`) | PASS | skills/list, 3 ресурса |
| A2 | `SKILL.md` и PNG читаются байт-в-байт | PASS | сравнение с файлами на диске, sha256 |
| A2 | тумблер `skills.enabled=false` → только embed; чтение data-dir отказано | PASS | `PUT /api/sets/main {"skills":{"enabled":false}}` + skills/list |
| A2 | повторное включение возвращает скилл | PASS | `PUT … {"enabled":true}` |
| A2 | панель: read-only список Skills | PASS | `logs/panel-skills-main.png`: `acc-demo … 3 … 190 B … ok`, тумблер вкл, предупреждений нет |
| A2 | живой opencode видит data-dir скилл и грузит тело | PASS | `skill` c `id: "mcprig:acc-demo"`, маркер `DATA-DIR-MARKER-4417` в output (`logs/oc-a2.out`) |
| B1 | два downstream с одинаковым именем `shared` видны оба, URI уникальны | PASS | `skill://mcprig/sk-a/shared/SKILL.md` и `skill://mcprig/sk-b/shared/SKILL.md` |
| B1 | байты каждого downstream-скилла и доп. файла совпадают | PASS | ALPHA/BRAVO тела и `notes.txt` байт-в-байт |
| B1 | digest манифеста = sha256 байтов | PASS | `sha256:…` совпал |
| B1 | сервер без `expose:["skills"]` не виден | PASS | `sk-plain` отсутствует в списке |
| B1 | `skills/get` резолвит namespaced URI | PASS | result без error |
| B1 | живой opencode 2.4.2 видит оба downstream-скилла | PASS | tool_use `skill` c `mcprig:sk-a.shared` (ALPHA) и `mcprig:sk-b.shared` (BRAVO) в одной сессии (`logs/oc-b1.out`) |
| B2 | первая явка downstream-скилла auto-approve и чтение v1 | PASS | `skills.lock.json`: `approvedBy:"auto"` |
| B2 | rug-pull: подмена SKILL.md → скилл в `_meta.skills.skipped`, чтение отказано, байты не утекли | PASS | reason «Скилл изменился: q/shared…», нового маркера в ответе нет |
| B2 | панель показывает `state=changed` с обоими хешами | PASS | `GET /api/sets/quar/skills` → `lock[0]` |
| B2 | CLI `mcprig approve --panel http://127.0.0.1:9280 --set quar --skill q/shared` | PASS | exit 0, после — чтение v2 |
| B2 | панельная кнопка approve | PASS | `logs/panel-skills-before.png` (changed + approve) → `panel-skills-after.png` (ok); клик в Playwright |
| B2 | битый `skills.lock.json` → отказ всех downstream-скиллов, байты не утекли | PASS | `{not json` → skills/list без downstream, read отказан |

Итог таблицы 1: **23/23 строк PASS** (за ними 38 протокольных проверок + 3 живые сессии opencode + 2 UI-проверки).

## Таблица 2. Регрессия существующего функционала

| # | проверка | итог | пруф |
| --- | --- | --- | --- |
| R1 | `go vet ./...` | PASS | exit 0, лог пуст |
| R2 | полный `go test ./... -race -count=1 -p 1` | PASS | exit 0, 17 `ok`, 0 FAIL (`logs/lane-tests.log`) |
| R3 | полный контракт против нашего инстанса | PASS | 14 PASS / 0 FAIL / 1 ожидаемый SKIP (`logs/lane-contract.log`) |
| R4 | bwrap-песочница | PASS | 14 PASS / 0 FAIL (`logs/lane-sandbox.log`) |
| R5 | `search_tools` BM25 находит `echo` | PASS | `score_kind:"bm25"`, `score_raw=4.044` (`logs/acc-regression.json`) |
| R6 | `invoke_command` → downstream echo | PASS | вернул `ECHO-REG-7315` |
| R7 | `list_servers` / `list_commands` / `describe_commands` | PASS | fix+rp, echo/fail, схема с `text` |
| R8 | `resources`/`prompts` expose: `read_resource`, `get_prompt`, `list_resources`, `list_prompts` | PASS | `RESOURCE-ALPHA-BODY-9142`, `PROMPT-GREET-BODY-6271` через stdio-фикстуру `acc/resprompt.py` |
| R9 | запуск/остановка набора через панель | PASS | stop → порт не отвечает; start → `running:true` |
| R10 | панель: создание набора/сервера/env/cwd, ключи, старт/стоп, Search-вкладка, темы, языки, консоль | PASS (38 шагов) | `logs/panel-acc.json`: R2–R5, R7–R10, S1–S3, T1–T4, U1–U5, V1–V3, W1–W4, X1–X3, Y1–Y4, Z1–Z3 — pass |
| R11 | ворота приёмки панели «39/39, failed:0» | PASS (после фикса D1) | 3 прогона по 39/39, failed 0, exit 0 (`logs/acc-run1..3.json`) |

Итог таблицы 2: **11/11 PASS** после фикса D1 (до фикса R11 был красным: 38/39).

## Дефекты

### D1. `scripts/acceptance/panel.cjs` не знал восьмую вкладку Skills — ИСПРАВЛЕН

- Факт: `R6 создание набора, адрес и вкладки` падал с `вкладки: ["overview","servers","keys","tools","search","skills","calls","logs"]`.
- Причина: ожидание `scripts/acceptance/panel.cjs:174` — 7 вкладок. UI skills-фичи: `web/app.js:974` — `TABS` с `skills`, кнопка `web/index.html:319`.
- Провенанс: skills-коммиты (#22 `ecf0f53`, #23 `18646a6`, #24 `1fa7900`, merge `fd4df1e`) добавили вкладку, но не обновили ожидание сценария. Ядро панели не сломано: остальные 38 шагов pass.
- Решение владельца: фикс применён. Ветка `fix/acceptance-skills-tab` от `fd4df1e`, коммит `e2986b6`, PR #25.
- Фикс: `"skills"` после `"search"` в `want` (`panel.cjs:174`); состав по-прежнему сравнивается точно.
- Ворота после фикса: `ACC_DAP=./testmcp node scripts/acceptance/panel.cjs` — 3 прогона на свежих каталогах, каждый **39/39, failed 0, exit 0**; `scripts/docs-check.sh` — exit 0 на чистом дереве.

Иных дефектов skills-реализации не найдено: расширение, байты, digest, агрегация, карантин, CLI и панельное одобрение работают как описано.

## Скриншоты

- `/tmp/opencode/skills-accept/logs/panel-skills-main.png` — Skills-вкладка набора `main`: data-dir скилл `acc-demo` (3 ресурса, 190 B, ok), тумблер включён.
- `/tmp/opencode/skills-accept/logs/panel-skills-before.png` — карантин: `q / shared / changed` + кнопка **approve**.
- `/tmp/opencode/skills-accept/logs/panel-skills-after.png` — после клика approve: `q / shared / ok`.
- `/tmp/opencode/skills-accept/logs/panel-skills.png` — Skills-вкладка пустого набора (полоса validator).

## Логи и артефакты

`/tmp/opencode/skills-accept/logs/`:
`build.log`, `lane-tests-vet.log`, `lane-tests.log`, `lane-contract.log`, `lane-sandbox.log`,
`panel-acc.log`, `panel-acc.json`, `lane-panel.log`, `oc-a1.out`, `oc-a2.out`, `oc-b1.out`,
`acc-skills.json`, `acc-regression.json`, `skills-panel.log`.

Скрипты приёмки: `acc/acc_skills.py`, `acc/reg_live.py`, `acc/resprompt.py`, `acc/run_opencode.sh`,
`acc/panel_skills.cjs`, `acc/panel_main.cjs`.

## Уборка

Панели на 9260/9270/9271/9280 и наборы 9180–9183 остановлены, порты закрыты, orphan-процессов
`mcprig/testskills/resprompt.py` из этой приёмки нет. Живой прокси 9088/9101/9102 не трогали.
Worktree `/tmp/opencode/skills-accept` оставлен как носитель пруфов и этого отчёта.
