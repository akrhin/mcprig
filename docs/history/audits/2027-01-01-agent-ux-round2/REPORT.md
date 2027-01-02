# mcprig глазами агента — раунд 2: расширенные тесты с зеркалом и записью

> Поправки к этому отчёту и объединённый план проблем: [PLAN.md](../2027-01-01-agent-ux-unified/PLAN.md) (§4.2) и [GPT-SOL-REVIEW.md](../2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md).

## Эратта к раунду 2

Поправки к утверждениям этого отчёта — по [PLAN.md](../2027-01-01-agent-ux-unified/PLAN.md) §4.2 и [GPT-SOL-REVIEW.md](../2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md); снятые ошибочные утверждения:

1. **Строковая коэрция `maxBytes`/`timeoutMs`/`envelope` — клиентская, не серверная.** Raw MCP отклоняет строки (`ожидался тип «целое число», получен тип «строка»` / `«логическое»`), в Code Mode строки проходят через клиентскую прослойку, а не через `strictArgs`.
2. **Равные `command` и `command_name` принимаются** (`entry.go:915–917`); сообщение «укажите command_name (или command)» вводит в заблуждение только при разных значениях.
3. **`invoke_many` сохраняет подсказку-опечатку** в `error` элемента (живой вызов с `relativePath` вернул и `неизвестный параметр ... relative_path`, и `Вызов:`).
4. **`_meta.timeoutMs` — выходная мета.** Вход — `arguments.timeoutMs` (1000..600000); у элементов батча — `timeout_ms`.
5. **Скиллы:** `skills/get` по спеке возвращает манифест `{uri,frontmatter,resources}`, байты — через `resources/read`; `list_resources` (downstream `expose resources`), `resources/list` (свои `skill://`) и `skills/list` (свои и downstream) — три поверхности, не split-brain одного каталога. Отсутствие `resultType`/`ttlMs` ожидаемо на согласованном протоколе `2025-11-25`. Реальная дыра обнаружения из мета-тулов — M-06.
6. **`maxBytes:0`:** для `invoke_command`/`read_resource`/`get_prompt` — дефолт 32 КиБ, для каталогов (`list_commands`/`describe_commands`/`list_resources`/`list_prompts`) — без лимита.
7. **URL tool-out с `Authorization: Bearer` ключа набора и `t` — намеренная защита** (ADR 0017), не security-баг; проблема только в непонятном агенту маршруте (M-05).
8. **Скриншот:** плохой raw fallback подтверждён, но нельзя утверждать, что любой `envelope` теряет вложения — без среза вложение сохраняется и считается в `non_text_blocks`, теряется при срезе (M-01).
9. **Старый `initialize` с запросом `2026-07-28` отвечает `2025-11-25`** — обратная совместимость, не баг; современные возможности `2026-07-28` проверять через stateless-путь/`server/discover`.
10. **Атрибуция:** 207,6 МБ `.code-review-graph/graph.db` — файл CRG-каталога, не SocratiCode; `codebase_impact` на `manager.go` требует фикстуры «пакет vs файл»; «XERJ игнорирует `query`» требует повторного теста (схема требует `query`).

**Дата:** 2027-01-01 · **Ветка/коммит:** `master` @ `68ed4fc` · **Живой набор:** `main` (:9101, mcprig 0.11.0) + `ha` (:9102) · **Протокол:** запрошен MCP `2026-07-28`, согласован `2025-11-25`.

## 0. Как проверял

- Зеркало репозитория в `/tmp/opencode/mcprig-mirror` (413 МБ, `.git` + все файлы): на нём прошли **все write/refactor-пути** Serena, полный `codebase_index`/`watch`/`graph`/`context` SocratiCode, `code-review-graph build`, XERJ `autoindex`/remove, DAP-отладка Go-программ.
- ~400 живых вызовов в раунде 2 (плюс ~80 в раунде 1): мета-тулы и граничные случаи, протокол raw JSON-RPC через `probe.py`, все серверы обоих наборов. Записи/удаления — только в изолированных целях: зеркало, временные заметки Trilium, временный проект Open-Design, временный проект/задача TickTick, тестовый autoindex XERJ, локальный стенд Playwright (`127.0.0.1:18765`). Всё убрано после тестов, зеркало и индексы удалены.
- **Не проверялось:** `go test`/`go build`/`gates` проекта, запись в боевые Gitea/SamWAF/Arr/Arcane/TickTick-проекты пользователя (кроме обратимых тестовых сущностей), платная Niblet-каталог Designer, RAVEN_ALLOWED_DIRS без правки конфига.

## 1. Итоговая оценка

| Ось | Балл (из 5) | Коротко |
|---|---:|---|
| Контракт мета-тулов и формы ответа | 2.5 | Preflight стал заметно лучше (пример вызова, русские ошибки), но усечение ломает non-text и JSON, строки коэрцируются в числа/булевы, enum не валидируется, raw и Code Mode различаются |
| Поиск и обнаружение инструментов/скиллов | 2.4 | 10 мета-тулов скрывают 1000+ инструментов, но `search_tools` без аннотаций, `list_commands` без глобального prefix, `list_resources`/`resources/list`/`skills/list` показывают разное (0 / 10 / 14) |
| Код-инструменты | 2.6 | Serena — 4.0; Playwright — 4.0; CRG/SocratiCode/XERJ/DAP дают ложные нули, устаревший статус или гигантские ответы |
| Надёжность таймаутов и отказов | 2.5 | `timeoutMs` работает и не травит сессию; но `_meta.timeoutMs` игнорируется, DAP `continue` висит 15 с и оставляет `running` после выхода, TickTick 19–31 с, CommaFeed `get_hot` >25 с |
| Производительность и объёмы | 2.8 | Большинство серверов быстрые (Arr 5–50 мс, QB 4–150 мс, Gitea, Trilium, Open-Design), но SocratiCode-индексация зеркала — 490 с и 207 МБ graph.db, Arcane/DAP/Raven отдают 10–30 КБ на вызов |
| Наблюдаемость и ошибки | 2.7 | Многие ошибки стали понятными; теряются подсказки в `invoke_many`, неизвестные ключи молча игнорируются при `additionalProperties` не false, Fast-Websearch возвращает ok при отказе всех источников |
| Система mcprig skills | 3.3 | Дайджесты/размеры/квалификация/lock работают, downstream-ссылки читаются; но discovery split-brain, 150 КБ текста, 28.7 КБ у samwaf, `skills/get` без тела |
| **Общий ежедневный UX** | **2.8 / 5** | Пользоваться можно и нужно; главные боли — «тихо неправильные» ответы и потеря контента при усечении |

## 2. Что работает хорошо (подтверждено живыми вызовами)

- **10 мета-тулов** реально снимают главную боль: `tools/list` = 32.7 КБ вместо каталогов на 446 (arcane), 443 (arr-status), 230 (lidarr), 115 (raven), 51 (poe2), 41 (qbittorrent).
- **Preflight и подсказки:** при нехватке обязательного параметра возвращается готовый пример вызова и перечень лишних ключей; неверный тип ловится до апстрима («ожидался array, получен строка»). Это лучшее, что есть в прокси.
- **`timeoutMs` работает:** `read_page`/`web_search` с `timeoutMs:1000` отдали понятный «таймаут вызова 1000 мс», следующая serena-команда сразу ок — сессия не отравлена.
- **`invoke_many`** реально параллелит (6×wait 1.2 с уложились в 2.5 с), изолирует ошибки элементов и режет `maxBytes` по каждому элементу.
- **tool-out** сохраняет полный текст и отдаёт файл 0600; локальный `local_path` работает.
- **Serena** прошла все write-пути на зеркале (создание/правка/вставка/replace_in_files/rename/safe_delete/memory/shell), ошибки понятные.
- **Playwright** прошёл ~24 действия на локальной странице: формы, селекты, drag/drop, диалоги, вкладки, сеть, консоль, upload, evaluate, resize, emulate media; скриншот отдаётся и текстом-путём, и attachment.
- **Обратимые записи не сломали данные:** Trilium CRUD заметки с атрибутами/перемещением/клоном/удалением; Open-Design создание/файлы/поиск/бандл/удаление (confirm обязателен); SamWAF dry-run/чтения; TickTick create→update→complete→delete; XERJ autoindex remove с планом и `confirm`.
- **Skills:** 16/16 файлов на диске совпали по sha256 и size с `skills/list`; downstream-ссылки (socraticode tool-reference, synology tools) читаются через `read_resource`; в `xerj`/`synology`/`socraticode` есть предупреждения о недоверенном вводе и ложных нулях графа.

## 3. Находки: P0 — молча неправильно / теряет данные

### 3.1. Усечение уничтожает non-text и ломает JSON (снимок экрана)
- `browser_take_screenshot` без `maxBytes`: text 338 Б + image 20 040 Б.
- `maxBytes: 300` **без** `envelope`: image потерян, остаётся один text 257 Б с **битым JSON**:
  `{"content":[{"type":"text","text"\n[обрезано: 33 из 20478 байт, локальный файл — .../tool-out/....txt, полный ответ — http://127.0.0.1:9101/tool-out/main/<id>?t=<token>]`
  (33 Б данных из 300 бюджета, 224 Б — маркер).
- `envelope:true + maxBytes:300`: `truncated:true`, `data:null`, `non_text_blocks` исчез; в `text` — вложенная строка с сырым JSON.
- `envelope:true + maxBytes:1000/5000`: внутри текста **base64 картинки** (двойное кодирование), image-блок удалён — бюджет съедает base64.
- `read_resource maxBytes:100` и `list_commands maxBytes:200` дают **0 байт полезного текста** — маркер 223 Б не помещается.
- Отдельно: `maxBytes:0` = без лимита (ок), `-5` — ошибка, `2000000` — ошибка «не больше 1048576»; `maxBytes:"100"`, `timeoutMs:"1000"`, `envelope:"true"` **молча принимаются как строки**.

### 3.2. tool-out URL не самодостаточен
- `GET /tool-out/main/<id>?t=<token>` без заголовка → **401 unauthorized** (даже с верным `t`).
- С `Authorization: Bearer <ключ набора>` + `t` → 200; только Bearer без `t` → 404.
- Маркер обещает «полный ответ — URL», но не говорит, что нужен ещё Bearer-ключ. Для удалённого MCP-клиента с одним маркером ссылка бесполезна; `local_path` есть только у локальных клиентов и раскрывает серверный путь.

### 3.3. Неизвестные параметры иногда молча игнорируются
- `gitea/get_file_contents {filePath:"README.md"}` (правильный ключ — `path`) **не отклонён**: вернулось содержимое корня репозитория как успех. Когда у схемы нет `additionalProperties:false`, preflight не предупреждает и апстрим игнорирует ключ.
- Наоборот, там, где `additionalProperties:false` (raven/poe2/designer), предупреждение есть. Поведение непоследовательно.
- **Enum не валидируется preflight:** `raven/get_pattern {platform:"web"}`, `gitea/label_read {method:"list"}`, `designer/find_ui_materials {kind:"patterns"}` доходят до апстрима и возвращают английские zod/JSON-schema ошибки (иногда со списком допустимых значений, иногда короткое «unknown method: list»).

### 3.4. Ложные нули в графовых/символьных инструментах
- **SocratiCode (зеркало, 1033 файла):**
  - `codebase_impact {target:"internal/mcpserver/manager.go", depth:1}` → «Total impacted files: 0. No callers or references found — nothing else depends on this», хотя файл импортируется и граф содержит 673 ребра.
  - `codebase_symbol "NewManager"` и `codebase_symbols "DecompressRequests"` → «не найдено» для существующих Go-имён; `codebase_search "DecompressRequests"` вернул нерелевантные строки `web/app.js`.
  - `codebase_graph_circular` показывает **два одинаковых цикла** `bench.py → verify.py → bench.py`.
  - `codebase_graph_visualize mode:"mermaid"` даёт 32.7 КБ и узлы с голыми именами `config.go`, `access_test.go` без путей — дубликаты неразличимы.
- **code-review-graph (из раунда 1, не исправлено):** Go-методы через ресивер не находятся (`callers_of`/`references_to` = 0).
- **XERJ (из раунда 1):** `xerj_def`/`xerj_references` на уровне сервера ломаются; `xerj_semantic_search` игнорирует поле `query`; `xerj_structure` подмешивает сырой индекс после вопроса; `xerj_feedback` принимает пустой отзыв.

### 3.5. Discovery скиллов split-brain
- `list_resources {}` → `{"resources":[]}` (пусто, без подсказки про скиллы).
- `list_resources {server:"samwaf"}` → ошибка «сервер не отдаёт ресурсы… добавьте "resources" в expose», хотя SamWAF **отдаёт скилл** (`expose:["skills"]`).
- Protocol `resources/list` → **10** своих скиллов; `skills/list` → **14** (+ 4 downstream: samwaf, 2 socraticode, synology).
- Ошибка в `read_resource` для `skill://mcprig/xerj/../...` говорит «xerj: сервер не отдаёт скиллы; скиллы есть у: samwaf, synology» — **socraticode пропущен**.
- `skills/get` возвращает только метаданные `{uri,frontmatter,resources}` (нет тела), хотя имя ожидает `get`.
- Свои скиллы без `_meta`, downstream — с `_meta: {"origin":"live"}`; в raw `skills/list` нет `resultType/ttlMs`; `instructions` у initialize пуст — про скиллы агент узнаёт только по каталогу OpenCode/MCP-клиента.

## 4. P1 — неудобства и нестабильность

### 4.1. DAP-mcp (13 инструментов, Go + Python)
- Запуск `debug_launch {program:"/abs/main.go", language:"go"}` → «no initialized event within 10s… Hint: Check that the program path is correct…» — подсказка **ложная**: файл существует. Работает либо предсобранный бинарник, либо `program:"main.go"` + `workspace:<dir>`.
- `debug_continue` на программе без остановки ждёт **15 000 мс** и возвращает `{status:"running", timedOut:true}`; ещё через 15 с программа уже вышла, но `debug_pause` говорит «Process … has exited with status 0», а `debug_snapshot` всё ещё `status:"running"`. Нет параметра таймаута, нет события terminated в статусе сессии.
- `debug_snapshot` отдаёт всех горутин Go (threads/stackKeys 1,2,3,4,17,18, scopes/variables по 12 ключей), даже с `maxStackDepth:2`; структура `{threads, stacks, scopes, variables}` не задокументирована: `stacks` по thread id, `scopes`/`variables` — по числовым id фреймов/ссылок, значения — массивы. Без `expandVariables` переменных нет; с ним ответ разрастается.
- `debug_evaluate` работает только при явной передаче `frameId` из snapshot; без него — «could not find symbol value for a». В `main.add` на `return sum` evaluate не нашёл `a,b,sum` даже с `frameId:1000`, хотя в `loop.go` на строке цикла всё нашлось.
- `debug_run_to_line` работает и возвращает компактный `{stack, locals, stoppedAt}` — форма **другая**, чем у `debug_snapshot`.
- `debug_set_variable` честно заблокирован конфигом (`allowModify:false`) — «variable modification is not allowed».
- Breakpoint на собранном бинарнике `main.go:7` → «could not find statement» (Go inlining), на source-запуске — `verified:true`; ожидаемо, но стоит пояснять в ошибке.

### 4.2. TickTick (ha, 24 инструмента) — всё текстом и очень медленно
- **Ни один** инструмент не отдаёт JSON: create/update/get/delete возвращают русский/английский текст, ID приходится вырезать регуляркой (`ID: ...`).
- Задержки: create_task 8.7 с, update_task 7.9 с, delete 6.5 с, get_project 3.1 с; агрегатные чтения ещё хуже: `get_all_tasks` 29.4 с, `get_overdue_tasks` 31.1 с, `get_tasks_due_tomorrow` 27.3 с, `search_tasks` 24.4 с, `get_next_tasks` 19.2 с, `get_tasks_by_priority` 16.5 с.
- `get_tasks_due_tomorrow` печатает «With 0 tasks that are to be 'due today'» — неверная подпись.
- `search_tasks`/`get_all_tasks` вываливают все 4 реальных проекта пользователя; контекст раздувается.
- Логика CRUD при этом верная; `complete_task` исключает задачу из `get_project_tasks`; тестовый проект/задача удалены.

### 4.3. Socraticode: индексация и противоречивый статус
- Первый `codebase_index` зеркала вернул «started», но через несколько минут `codebase_status` показал «INDEX IS INCOMPLETE — previous run was interrupted: 650 of 1033 files, 8493 chunks». Потребовался повторный запуск.
- Полная индексация: **489.9 с** (~8 мин), 1033 файла, 9410 чанков, 8 батчей эмбеддингов; граф 697 файлов/673 ребра; `.code-review-graph/graph.db` в зеркале — **207.6 МБ**.
- В статусе одновременно «Indexed chunks: 17903» и «Last operation: Files:1033, Chunks:9410» — две метрики чанков расходятся.
- `codebase_update` во время авто-постройки графа корректно отказывает понятным текстом.
- Контекстные артефакты (`.socraticodecontextartifacts.json`): index 2 артефакта (7+6 чанков), `codebase_context` и `context_search` (AGENTS.md, score 0.70) работают хорошо; 556 Б/4106 Б ответы.
- `codebase_watch start/stop/status`, `graph_remove`, `context_remove`, `codebase_remove` отработали чисто.

### 4.4. Остальные серверы (живые результаты)

| Сервер | Результат |
|---|---|
| **Fast-Websearch (9/9)** | `web_search` 9.5 с (brave timeout 9 с, fallback searxng); `docs_search` 19.3 с; `read_page` читает даже локальный `127.0.0.1`; `wiki`/`news`/`arxiv`/`wayback` ок; `hf_search` — 3 подагента timeout 6 с, частичный ответ; **`telegram_search` — все источники упали (lyzem error, tgramsearch 503), но `isError` нет: пустой `results:[]` и ok**; `wayback` ок |
| **SamWAF (13)** | host/rule/log/fetch, OWASP dry-run и hit-stats, API-каталог (search/describe/call read-only) работают; сообщения и поля каталога на китайском; `confirm` обязателен для toggle/status (preflight); `api_call` read-only эндпоинт выполнился без confirm (по каталогу read_only=true); неверный endpoint — понятная ошибка |
| **Trilium (25)** | полный CRUD, атрибуты, move/clone/delete, search_icons, load_skill, ошибки attachment — ок. Трения: `create_note type:"text"` создаёт rich-text HTML, поэтому `edit_note_content` отказывает («does not support rich-text notes»); `search_notes` с wildcard сразу после создания вернул 0; `set_attribute` изменил `mcprig-test` → `mcprig_test`; `get_subtree depth:1` вернул только саму заметку |
| **Open-Design (22)** | create_project → create_artifact → write_file → list/get/search_files → get_artifact → delete_file → delete_project (confirm обязателен, false отклонён) — всё работает; localPath раскрывает `/home/sintez/.open-design/...`; удаление несуществующего файла отдаёт daemon 404 с «raw/...»; `list_plugins` большой |
| **Designer-skill (18)** | `get_preflight_brief`, `get_command`, `dispatch_intent`, `check_contrast`, `convert_design_tokens`, `load_project_context`, `detect_antipatterns`/`review_and_gate` (на реальном `site/`) работают; `verify_rendered` → NOT_RUN (нет playwright в проекте); `get_ui_component`/`find_ui_references`/`find_ui_materials` мертвы без платного NIBLET_TOKEN; enum-ошибки апстрима со списками |
| **Raven (115, проверено ~30)** | audit_page (69/C), score_page (79/C), audit_typography/tap_targets/layout (нашёл 20px кнопку), review_diff/polish_diff/evaluate_design, search_knowledge, get_design_system stripe, get_pattern pricing — ок; `read_design_md`/`init_design_md` блокируются «outside the project folder… RAVEN_ALLOWED_DIRS» (сервер стартует из `/`); `get_page_template`/`list_templates` → «No active grab session»; `audit_content` требует `items[].type`; `audit_contract` — object; `audit_responsive_visibility` — url; много ошибок моих неверных enum — от апстрима, не preflight |
| **Poe2-mcp (51)** | списки/инспекторы/формулы/конфиг/свежесть данных работают; `get_pob_code` с пустыми параметрами ловит preflight; `get_game_config`/`get_live_game_state` честно говорят, что Windows-путей нет; `validate_support_combination` с неверным ключом `supports` вернул ошибку апстрима, а не preflight (нет additionalProperties:false); `check_for_updates`: «working tree dirty — git pull manually» |
| **Gitea (48)** | get_me/search_repos/repo_read/get_file_contents (base64!)/tree/get_repository_tree/branches/tags/releases/commits/labels/actions workflows/search — ок; методы строго перечислены в schema enum, но не валидируются preflight: `label_read {method:"list"}` → короткое «unknown method: list»; `actions_run_read {method:"list"}` так же; wiki 404 с подробным объяснением; `issue_read`/`pull_request_read` требуют `issue_number`/`pull_number` |
| **Context7 (2) + DeepWiki (3)** | query-docs и deepwiki read_wiki_contents/structure/ask_wiki_question работают, ответы по делу; у deepwiki инструмент называется `ask_wiki_question` (не ask_question) |
| **Arcane (446) + ha arr-status (443)** | **Документация/правила говорят `environment`, а реальные схемы требуют `id` (+`instance`), `additionalProperties:false` отклоняет `environment`** — все мои первые вызовы упали; с `id` hermes: environments_list(search/limit), environment_version, docker_info, containers_list, status_count, projects/images/volumes/networks, container_inspect (404 понятный), event_stats {}, container_registries_list {} — работают. Ответы огромные: docker_info 10.3 КБ, containers_list 11.1 КБ (сервер сам режет 5→3 с hint), version 6.7 КБ, environments_list 5.5 КБ без search/limit; `event_stats`/`container_registries_list` вообще без свойств схемы (нельзя передать env) |
| **HA: QBittorrent (41)** | app_info/preferences/transfer_info/torrents_list/log_get/app_directories работают, 4–150 мс; `app_preferences {set:{alt_dl_limit:10240}, dry_run:true}` → `changes:[{before,after,key:"***"}]` — **имя изменённого ключа замаскировано `***`**, dry-run слепой; реальное значение не менялось |
| **HA: CommaFeed (8)** | get_feeds_list/get_news/search_news быстрые (0.3–1 с), но ответы — русский markdown, не JSON; `get_hot` **снова timeout >25 с**; `read_article` требует `entry_id` (preflight с примером) |
| **HA: Arr (arr-status 443, lidarr 230, prowlarr 84, slskd 70)** | stack_status, system_status, health, indexerstatus/indexerstats/history, calendar (2.8 с), slskd version/application/metrics, wiki_list — быстро и содержательно; prowlarr health показывает 2 битых индексера; slskd pendingRestart:true |
| **HA: list_servers** | 8 серверов; ticktick в ready, но висит старый `last_error` 30 с; qb/commafeed/arr — unloaded/unknown/healthy:null/tools:0 (первый вызов грузит лениво) |
| **Playwright (26)** | почти всё ок; мелочи: `browser_take_screenshot` требует `scale`; `browser_network_request index` глобален, а не по отфильтрованному списку; после выбора вкладки `navigate_back` может увести в `about:blank`; первый скриншот на about:blank ждал шрифты 5 с; ошибки без modal state понятные |
| **Synology** | читает только конфиг; все вызовы «Synology host is not configured»; скилл живой (2 файла), но без хоста сервер бесполезен |
| **Keenable** | карантин одного tool-манифеста блокирует весь сервер; жив только `get_billing` |
| **Tavily** | 3 инструмента, только extract; поиск выведен из контура по правилам |

## 5. Мета-тулы и протокол — детали, которые видит агент

- `list_commands`: `prefix` без `server`/`servers` → ошибка «нужен server или servers» — **глобального поиска по prefix нет**; `servers:[]` тоже ошибка; `detail` невалидный → SDK-ошибка с `Expected input`; `server:"mcprig"` → «прокси не сервер» + список 20 серверов.
- `search_tools`: `annotations` не поддерживается (только `read_only`); `limit:0` → дефолт 10; `limit:26` → ошибка «<=25»; `query>4096 Б` → ошибка; пустые/пробельные → ошибка; результат всегда с `call`-заготовкой с пустыми `parameters`.
- `invoke_command`: `command`+`command_name` вместе (даже одинаковые) → ошибка «укажите command_name (или command)» — формулировка не про этот случай; `parameters:""`/`[]` → SDK-ошибка, но JSON-строка `'{"..."}'` **парсится и работает**; `parameters:null` ок.
- `invoke_many`: ошибка элемента не содержит подсказку-опечатку (в отличие от `invoke_command`); `envelope`/`maxBytes` внутри элемента запрещены (понятная ошибка со списком допустимых ключей); `calls:[]` — понятная; 9 вызовов — «не больше 8»; верхний `maxBytes` режет каждый элемент.
- `envelope:true`: ошибки в Code Mode бросаются как JS Error, message = JSON-конверт; успех — `{command,data,ms,non_text_blocks,ok,server,text,truncated,timeout_ms?}`; `non_text_blocks` — только число, сами блоки не вложены; `scripts` **нет** (в round1 отчёте фигурировал — в 0.11.0 его в конверте нет); `data` при усечении становится `null`.
- `_meta.timeoutMs` во внешнем raw-вызове **игнорируется** (web_search шёл 3805 мс при `_meta.timeoutMs:700`); аргумент `timeoutMs` в параметрах, наоборот, работает и ограничен 1000..600000.
- Протокол: 10 инструментов / 32.7 КБ; resources/list=10, resources/templates/list=[], prompts/list=[]; `resources/read` неизвестного URI — JSON-RPC -32602; HTTP `/mcp` без/с неверным токеном или GET → 401; согласована старая версия протокола `2025-11-25`.
- `describe_commands`: дубликаты `command_names` сохраняются; лишний ключ `bogus` → ошибка со списком допустимых; `missing[]` возвращается только в конце (при `maxBytes` может быть обрезан).

## 6. Система mcprig skills — оценка 3.3/5

**Сильное:**
- 14 скиллов: 10 своих + 4 downstream (samwaf, socraticode×2, synology); у downstream есть доп. файлы (`references/tool-reference.md`, `references/tools.md`) — читаются через `read_resource`, digest/size присутствуют.
- 16/16 файлов на диске совпали по sha256 и размеру с манифестом; в `ha` 2 скилла, `mcprig-usage` отдаётся (на диске `ha` его нет — встроенный fallback), digest совпал с `main`; `poe2-mcp` идентичен.
- Lock-файл (`version:2`, `approvedBy: panel/auto`) и `_meta.origin=live` у downstream; изменения downstream требуют одобрения (по отчёту round1/манифесту).
- `skills/list`/`skills/get` понимают downstream и отдают frontmatter+resources; ошибки неизвестного скилла — -32602 с URI.
- Тексты скиллов аккуратные: предупреждения о недоверенном `xerj autoindex --help`, о ложных нулях графа Go в socraticode, о недоверенных данных в synology; нет дублей имён.

**Слабое:**
- Split-brain discovery (см. 3.5): 0 / 10 / 14; `list_resources` пуст, per-server подсказка врёт про `expose`; hint перечисляет только samwaf/synology, забыв socraticode; `skills/get` без тела.
- **Объём:** суммарно ~150.7 КБ markdown; один `samwaf/SKILL.md` — 28.7 КБ, `serena` 13.3 КБ, `xerj` 12.4 КБ, `mcprig-usage` 12.2 КБ, `codebase-management` 7.1+14.0 КБ. Для агента это дорогие скиллы; `samwaf` можно резать (каталог API — ссылкой/навыком по запросу).
- `read_resource maxBytes:100` → 0 байт; ошибка `server` для skill-URI понятная, но громоздкая; URI-обходы отклоняются (проверено `../`, `%2f`, `/etc/passwd` — все отбиты, но сообщения сбивают: «xerj: сервер не отдаёт скиллы…»).
- Нет `instructions` в initialize и нет подсказки в `list_resources`, что скиллы — отдельный слой; агент, который смотрит только стандартные resources, их не увидит.
- `skills/get` возвращает только `{uri,frontmatter,resources}` (1109 Б у samwaf) — без содержимого; имя обманчиво.

## 7. Что чинить в первую очередь (по влиянию на UX агента)

1. **Усечение (P0):** сохранять не-text блоки (или выгружать весь ответ в tool-out и оставлять валидную компактную оболочку); убрать base64 из `text`; считать маркер в бюджет так, чтобы при `maxBytes≥256` оставалось >0 Б; не превращать JSON в обрезанную строку без валидной формы; покрыть тестами screenshot+maxBytes, envelope+maxBytes, read_resource 100/300.
2. **tool-out:** либо capability-URL (токен сам по себе), либо явно писать «нужен Bearer набора»; добавить meta-инструмент чтения выгрузки по id (для агентов без ФС/HTTP); не светить `local_path` удалённым клиентам.
3. **Preflight:** валидировать `enum` до апстрима (с русским списком значений), предупреждать о неизвестных ключах **всегда**, когда схема декларирует `properties`; запретить строки для `maxBytes/timeoutMs/envelope` или явно документировать коэрцию; исправить текст ошибки про `command`+`command_name`; в `invoke_many` сохранять подсказки-опечатки.
4. **Код-инструменты:** SocratiCode — починить ложный zero у `codebase_impact` (file-level импорты/пакет) и символьный поиск Go, дедуплицировать `graph_circular`, добавить пути в mermaid-узлы, разобраться с прерванным первым индексом и расхождением 17903/9410; CRG — Go-ресиверы; XERJ — def/references/semantic query.
5. **DAP:** параметр таймаута у `debug_continue`, корректный статус terminated и очистка после выхода, компактный snapshot по умолчанию/фильтр по текущему thread, единая форма с `run_to_line`, подсказка про `workspace`+относительный `program` и Go-inlining.
6. **Скиллы:** единый discovery (`list_resources` либо явная подсказка «см. skills/list»; включить downstream в `/resources/list` или убрать расхождение; исправить hint про socraticode); `skills/get` с телом или переименовать в `skills/get_meta`; разгрузить `samwaf` SKILL.
7. **Документация серверов:** arcane — `id`/`instance` вместо `environment` (и в глобальных правилах/скилле); raven — RAVEN_ALLOWED_DIRS/GRAB-сессии; designer — Niblet/playwright; gitea — подсказка допустимых `method`; fast-websearch — помечать `isError`/warning при отказе всех источников, честно сообщать partial timeout; commafeed — чинить/объявлять `get_hot` таймаут.
8. **Шум в ответах:** arcane `environments_list` по умолчанию компактнее (или hint использовать search/limit), `containers_list`/`docker_info` — проекция полей по умолчанию; raven 115 и arcane 446 — оставить за мета-прокси, но добавить категорийные «пакеты» в `list_commands`/`search_tools`; sampler TickTick — прокси не может ускорить апстрим, но стоит предупреждать о 20–30 с и советовать `maxBytes`/лимиты.
9. **Тривиальные правки:** TickTick — «due today» в due_tomorrow; qbt dry-run — показывать имя ключа вместо `***`; Trilium — plain-text режим для `create_note`/`edit_note_content` и поиск после создания; Fast-Websearch — статус ошибок; `search_notes` — индексная задержка/синтаксис.

## 8. Приложение: проверенные write-пути и уборка

| Цель | Что делалось | Итог |
|---|---|---|
| Зеркало `/tmp/opencode/mcprig-mirror` | Serena create/replace/insert/rename/delete/memory/shell; CRG build; SocratiCode index/watch/graph/context/remove; XERJ autoindex remove; DAP Go | Всё отработало; зеркало, Qdrant-коллекция, watcher, graph.db 207 МБ, контекст-артефакты удалены |
| Trilium | create note → append/edit(отказ rich-text)/set/rename/attrs/move/clone/search/delete | Заметки и папка удалены; `get_note` после удаления — Not found |
| Open-Design | create_project → artifact/write/list/get/search/artifact/delete_files → delete_project(confirm) | Проект удалён, `get_project` → 404 PROJECT_NOT_FOUND; остатков в `~/.open-design/projects` нет |
| TickTick (ha) | create_project → create/update/complete/delete_task → delete_project | Проект удалён; `get_project` → 404; все агрегатные чтения проверены |
| SamWAF | host/rule/log reads, OWASP dry-run, API catalog read; write-инструменты без confirm отклонены preflight | Боевые правила не менялись |
| XERJ | autoindex зеркала (код/docs/design), map, remove по плану + confirm | `xerj_map "mcprig-test*"` → 0 индексов |
| Playwright / HTTP стенд | 24 действия, диалоги, upload, drag, screenshot; сервер `127.0.0.1:18765` | Браузер закрыт, сервер остановлен, стенд удалён |
| DAP | 3 Go-сессии, breakpoints/step/evaluate/run_to_line/pause/disconnect | `debug_list_sessions` → `[]`, процессы завершены |

**Итог:** окружение после тестов чистое; в репозитории добавлен только этот отчёт. Главный вывод: mcprig 0.11.0 стал удобнее в подсказках и защите, но «тихая неправильность» (усечение non-text, ложные нули код-тулов, пропуск неизвестных ключей, ok при отказе источников, split-brain скиллов) всё ещё требует системных правок, а не косметики.
