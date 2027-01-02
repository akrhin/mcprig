# mcprig глазами агента — единый план проблем и недоработок

**Дата:** 2027-01-01 · **Предмет:** `master` `68ed4fc` (mcprig 0.11.0), живой набор `main` (:9101, 10 мета-тулов) и `ha` (:9102) · **Основа:** раунд 1 (`13a0b27`, 0.10.0-dev), раунд 2 (`68ed4fc`, 0.11.0), независимое ревью GPT Sol (`openai/gpt-6.2-sol#high`), повторная живая проверка спорных мест и текущий код.

Документ объединяет три источника, исправляет ошибочные утверждения раунда 2 и отделяет проблемы ядра mcprig от проблем апстрим-серверов, инструкций и конфигурации хоста. Сопровождение: [GPT-SOL-REVIEW.md](GPT-SOL-REVIEW.md), [раунд 2](../2027-01-01-agent-ux-round2/REPORT.md), [раунд 1](../2026-12-26-agent-ux/REPORT.md), [findings.json раунда 1](../2026-12-26-agent-ux/findings.json), ADR [0017](../../../decisions/0017-agent-defects-fixes.md)–[0020](../../../decisions/0020-p6-r4-rework.md), `CHANGELOG.md` 0.11.0.

## 0. Резюме

**mcprig 0.11.0 — рабочий инструмент, его стоит развивать, а не переписывать.** Мета-слой (10 инструментов вместо 1000+) снимает главную боль: каталоги `arcane` (446), `arr-status` (443), `lidarr` (230), `raven` (115) больше не нужно грузить в контекст. Исправления 0.11.0 закрыли большую часть раунда 1: бюджет вызова, локальные отказы, карантин до вызова, кэш поиска, панель, `additionalProperties:false` и опечатки.

**Главный остаточный риск — пост-обработка успешного ответа.** Когда ответ не влезает в `maxBytes`, путь `truncateResult` может потерять вложение, вернуть обрезанный невалидный JSON/префикс вместо структуры, а в пакете — потерять статусы элементов после уже выполненных действий. Это опаснее «нет ответа»: агент видит успех или обрезанную строку и может повторить побочный эффект.

**Консенсус оценок (после исправления ошибок R2):** GPT Sol — **3,3/5**; наша скорректированная оценка — **3,0/5**; общий ежедневный UX — **~3,1/5**. Раунд 2 ставил 2,8/5, но часть негатива опиралась на ошибочные утверждения (см. §4.2), после их снятия оценка выросла.

| Ось | R2 (скорр.) | GPT Sol | Консенсус |
|---|---:|---:|---:|
| Каталог и выбор инструмента | 3,3 | 3,7 | **3,5** |
| Валидация и исправление вызовов | 3,4 | 3,7 | **3,5** |
| Ответы, вложения, восстановление | 2,2 | 2,3 | **2,3** |
| Таймауты и диагностика | 2,8 | 3,7 | **3,2** |
| Скиллы и их обнаружение | 3,2 | 3,1 | **3,2** |
| Код-инструменты (Serena/Playwright/графы/DAP) | 2,8 | — | **2,8** |
| Надёжность, объёмы, производительность | 2,9 | — | **2,9** |
| **Общий ежедневный UX** | **2,9** | **3,3** | **~3,1** |

## 1. Как собрано и что подтверждено

- **Раунд 1:** ~80 живых вызовов на `13a0b27` (0.10.0-dev), 22 карточки F-01…F-16, P-01…P-03, C-01…C-03.
- **Раунд 2:** ~400 живых вызовов на `68ed4fc` (0.11.0), зеркало репозитория в `/tmp` для write/refactor-путей Serena, CRG, SocratiCode, XERJ, DAP; Playwright на локальной странице; обратимые записи Trilium, TickTick, Open-Design, SamWAF; все временные сущности удалены.
- **Повторная проверка 2027-01-01:** raw JSON-RPC к `http://127.0.0.1:9101/mcp` (без Code Mode-прослойки) и чтение текущего кода; проверены конкретные строки `internal/mcpserver/*.go`; Serena возвращена на проект `mcp-manager` (`/home/sintez/git/mcprig`) после удаления зеркала.
- **GPT Sol:** независимое чтение обоих отчётов, ADR, кода и живые read-only вызовы; вердикт 3,3/5 с 5 IMPORTANT, 3 MINOR, 1 INFO; полный текст — в [GPT-SOL-REVIEW.md](GPT-SOL-REVIEW.md).

Уровни доказательности ниже: **[живое]** — воспроизведено в текущем стенде; **[код]** — трассировка по строкам без живого стенда (указано); **[R1/R2]** — данные прошлых раундов; **[GPT]** — независимое подтверждение/находка.

## 2. Единый реестр проблем mcprig

Приоритет — порядок работ, severity — влияние на агента. ID сквозные для плана.

### P0 — контракт выдачи: может испортить результат уже после выполнения

#### M-01 · P0/Высокий · Усечение теряет вложения, ломает форму и счётчик `non_text_blocks`
- **Что происходит:** `invoke_command`/`invoke_many` с `maxBytes` на ответе `text + image` (например `playwright/browser_take_screenshot`): изображение исчезает, возвращается обрезанный префикс сериализованного `CallToolResult` (в тексте может быть base64), JSON невалиден; с `envelope:true` — `truncated:true`, `data:null`, ключа `non_text_blocks` нет. Без среза изображение приходит и через Code Mode attachment. [R2, живое 2027-01-01, GPT #1]
- **Доказательства:**
  - Живое R2: скриншот `scale:"css"` без лимита — text 338 Б + image 20 040 Б; `maxBytes:300` без envelope — 257 Б битого JSON, 33 Б данных + 224 Б маркер; `envelope:true, maxBytes:300/1000/5000` — base64 в `text`, image-блок удалён, `non_text_blocks` отсутствует.
  - Живое 2027-01-01: `serena/read_file README.md maxBytes:200` → маркер 225 Б, `обрезано: 0 из 8080 байт`; `list_commands maxBytes:200` → 227 Б, `0 из 629`.
  - Код: `internal/mcpserver/entry.go:1064` вызывает `truncateResult` до envelope-обёртки (`:897–907`); `internal/mcpserver/toolout.go:70–82` выбирает путь; `:420–443` `truncateRawResult` пишет дамп и возвращает `cutResult`; `:139–146` `cutResult` оставляет только один `TextContent`; `internal/mcpserver/invoke_result.go:57–79` считает `nonText` уже после среза, поэтому `non_text_blocks` теряется. Маркер `toolout.go:531–549`.
  - GPT #1 независимо указал на `toolout.go:420–442,593–606` и `invoke_result.go:53–79,116–123`.
- **Направление:** сохранять нетекстовые блоки, которые влезают в бюджет; при срезе давать компактное превью исходного текста без base64 и валидную оболочку/указатель; считать `non_text_blocks` по исходному результату; при `maxBytes` меньше длины маркера не отдавать 0 байт полезного текста (см. M-04). Ворота: регрессии direct/nested, envelope/no-envelope, text+image без/со structuredContent, до/после лимита, raw MCP + Code Mode.

#### M-02 · P0/Высокий · Вложенный набор не восстанавливает raw-ответ `text + image` без `structuredContent`
- **Что происходит:** если внутренний набор сделал raw-spill ответа без `structuredContent` (обычный `text + image`), внешний набор не может распознать дамп и возвращает его тело как `TextContent` вместо MCP-изображения. [GPT #2, код]
- **Доказательства:** `internal/mcpserver/nested.go:817–866`; `decodeNestedRawDump` на `:863` требует `dumped.StructuredContent != nil || len(dumped.Content)==0 → false`. Все тесты raw-дампа (`p6_r10_s_test.go:237–286`, `p6_r4s_test.go`, `p6_r6_test.go`) используют изображение вместе со `structuredContent`. Живой nested-стенд не запускался — уверенность высокая по трассировке, требуется тест.
- **Направление:** на подтверждённом сайдкаром/заголовком `raw`-пути принимать валидный нетекстовый `content` без структуры; не ослаблять проверку происхождения дампа (сейчас правильная граница). Тест: inner spill `text+image` без structure → outer restore image, direct/nested parity.

#### M-03 · P0/Высокий · Большой батч `invoke_many` перестаёт быть валидным массивом; вложения элемента батча теряются
- **Что происходит:**
  1. Если суммарный JSON пачки превышает 1 MiB, `truncateResult` режет весь массив текстовым префиксом: `ok/error` по элементам теряются, ответ невалидный JSON. Действия элементов при этом уже выполнены — слепой повтор опасен. [GPT #3, код]
  2. Если элемент вернул `structuredContent` + нетекстовый блок, `truncatedValue` выбирает только `structuredContent`, и вложение отбрасывается даже без среза и без дампа. [GPT #1, код: `toolout.go:597–607`; `unpackResult` → `truncateValue` в `invoke_result.go:16–20`]
- **Доказательства:** `internal/mcpserver/invokemany.go:236–264` (комментарий прямо признаёт, что урезанный вывод веера не является валидным JSON); `internal/mcpserver/toolout.go:593–607`; `invoke_many` вызывает `unpackResult` в `invokemany.go:411`. Документация в `mcprig-usage` описывает текущее поведение, но для автоматизации контракт неудобен.
- **Направление:** под общим потолком сохранять валидный массив и статусы всех элементов; сокращать/выгружать `result` элементов, но не терять `ok/error/ms`; для элемента с нетекстовым блоком либо вернуть `CallToolResult`-форму с ним, либо явно указать вложение/указатель. Ворота: пачка >1 MiB остаётся валидным JSON, все статусы на месте, побочные эффекты не повторяются; тест на `structuredContent+image` в элементе.

### P1 — восстановление, обнаружение, валидация и инструкции

#### M-04 · P1/Высокий · Крошечный `maxBytes` даёт 0 байт полезного ответа
- **Что происходит:** маркер с путём и URL занимает ~220–224 Б; при `maxBytes:100/200/300` полезного текста остаётся 0 Б или несколько байт. [R2, живое 2027-01-01, GPT — «документированный компромисс»]
- **Доказательства:** живые `list_commands maxBytes:200` → `обрезано: 0 из 629 байт` (len 221/227); `read_file maxBytes:200` → `0 из 8080`; `read_resource maxBytes:100` в R2 → 0 Б. Код: `toolout.go:531–549` (маркер), бюджет `maxBytes - len(marker)` в `cutTextWithSpill`/`fitCut`.
- **Направление:** не обещать полезные байты при любом лимите, но сделать форму указателя компактной и предсказуемой: минимальный эффективный предел (например, вернуть понятную ошибку «maxBytes слишком мал, минимум N» или короткий указатель), либо не съедать бюджет полностью. Проверить, что при `maxBytes ≥ 256` остаётся >0 Б. Не менять семантику `maxBytes:0`: для `invoke_command`/`read_resource`/`get_prompt` 0 = дефолт 32 КиБ; для каталогов 0/absent = без лимита (это верно и задокументировано).

#### M-05 · P1/Высокий · Нет единого машиночитаемого способа дочитать дамп агенту без ФС/raw MCP
- **Что происходит:** обычный текстовый срез пишет указатель в raw `_meta["mcprig/tool-out"]`, а raw fallback — только в прозу маркера; Code Mode скрывает `_meta`; агент без локальной ФС и без доступа к заголовкам MCP-подключения не может дочитать полный ответ. `local_path` помогает только локальным клиентам. Маркер не упоминает, что для URL нужен `Authorization: Bearer` ключа набора. [R2, GPT #4, живое]
- **Доказательства:** `internal/mcpserver/toolout.go:390–396,439–442,513–547`; `internal/mcpserver/mcprig-usage/SKILL.md` (строки 50) уже описывает Bearer-контракт; живое R2: `GET /tool-out/main/<id>?t=…` без заголовка → 401, с `Authorization: Bearer <ключ набора>` + `t` → 200, Bearer без `t` → 404; `local_path` в маркере только для локальных. ADR 0017 закрепляет Bearer-защиту — **это не дефект безопасности и не повод делать URL самостоятельным ключом**.
- **Направление:** единый машиночитаемый указатель в `_meta` и в Code Mode-ответе (если позволяет контракт), текст маркера с явным «нужен Bearer набора», опционально — ограниченное чтение выгрузки через MCP с теми же проверками владельца/TTL (решение владельца). Ворота: свой/чужой ключ, отсутствующий токен, истёкший дамп; локальный и удалённый клиент; raw MCP и Code Mode.

#### M-06 · P1/Высокий · Обнаружение скиллов из 10 мета-тулов неполное; подсказки про `skillsDir` неверные
- **Что происходит:** `list_resources {}` по контракту возвращает только downstream-ресурсы (`{"resources":[]}`), `resources/list` — собственные скиллы, `skills/list` — свои + downstream; агент, видящий только 10 мета-тулов, не получает полный список `skill://` URI. При ошибке `read_resource` для `skill://…xerj…` подсказка перечисляет только серверы с `expose` и предлагает `server` (который для `skill://` запрещён), пропуская серверы с `skillsDir` (например SocratiCode). [R2, GPT #5, живое GPT]
- **Доказательства:** `internal/mcpserver/resources.go:24–43` (`notExposed` смотрит только `exposes`, не `skillsDir`), `:99–102` (описание `NOT proxy skill://`), `:208–211` (пустой ответ без подсказки о скиллах), `:257–260` (запрет `server` для `skill://`); `internal/mcpserver/skills_downstream.go:223–232` (`skillsSource` учитывает `skillsDir`), `:1403` (вызов `notExposed`). Документация `docs/en/meta-tools.md:1627–1634` и `docs/en/skills.md:42–75` корректно описывает три поверхности; это **не split-brain-баг**, но реальная дыра обнаружения для мета-клиента.
- **Направление:** дать мета-клиенту список манифестов скиллов через существующую поверхность с тем же фильтром допуска/карантина (или явную подсказку `см. skills/list` в пустом `list_resources`); в `notExposed` учитывать `skillsDir` и предлагать `read_resource({uri:...})` вместо `server`; не вкладывать тело в `skills/get` и не переименовывать поверхности без ADR. Ворота: own/dir/live/approved-copy скиллы, старый и новый протокол, свой/чужой ключ.

#### M-07 · P1/Средний · Preflight не валидирует `enum`, молча пропускает неизвестные ключи в открытых схемах; текст подсказки противоречит отказу
- **Что происходит:**
  1. `enum` не проверяется: `gitea/label_read {method:"list"}` (schema enum `list_repo_labels|get_repo_label|list_org_labels`) уходит в апстрим и возвращает английское `ERR unknown method: list`; то же для `raven/get_pattern {platform:"web"}`, `designer/find_ui_materials {kind:"patterns"}`. [R2, GPT #6, живое GPT]
  2. Если у схемы нет `additionalProperties:false`, неизвестный ключ с опечаткой не ловится и апстрим его игнорирует: живой `gitea/get_file_contents {filePath:"README.md"}` вернул содержимое корня как успех; известный ключ `path` в схеме есть. [R2, GPT #6, живое 2027-01-01]
  3. При отказе из-за нехватки обязательных параметров строка про неизвестные ключи говорит «в апстрим они уйдут как есть», хотя вызов уже локально отклонён (`invoke_many` с `relativePath`). [GPT #6, живое GPT]
  4. Разные `command` и `command_name` дают сообщение «укажите command_name (или command)» — не объясняет конфликт; одинаковые значения допустимы и работают (живое 2027-01-01, raw и Code Mode). [GPT, живое]
- **Доказательства:** `internal/mcpserver/preflight.go:76–118` (refuseUnknown только при `additionalFalse`, `:116`), `:112–115` + `:389–426` (опечатки только case/_/-), `:185–187` + `:377–386` (противоречивая формулировка), `:501–507` отсутствие проверки enum; `schema.go:386–396` (`parametersOf`), `:423–447` (`strictArgs`); `internal/mcpserver/entry.go:915–917` (разные алиасы).
- **Направление:** проверять простые строковые `enum` до апстрима с русским списком допустимых значений; для схем с объявленными `properties` и без `additionalProperties:false` — как минимум предупреждать/отклонять неизвестный ключ (решение владельца: строгий режим или warning; но тихий успех с чужими данными хуже); не добавлять алиасы в прокси; исправить формулировку по фактическому исходу и сообщение для разных алиасов. Ворота: живые gitea/raven/designer enum, gitea filePath, `invoke_many` с опечаткой и лишним ключом.

#### M-08 · P1/Средний · Внешние/апстрим-проблемы, которые агент встречает как проблемы mcprig
Полный перечень — §3. Ключевые для приоритета: Serena active project после удаления зеркала остался на удалённом пути; CRG `readOnlyHint:true` пишет SQLite и советует несуществующий MCP-инструмент; SocratiCode даёт ложные нули/устаревшие статусы; DAP `debug_continue` обещает immediate, но висит 15 с и оставляет `running`; Fast-Websearch возвращает `ok` при отказе всех источников; TickTick/CommaFeed 20–31 с; Arcane требует `id`, а глобальные инструкции говорят `environment`.

### P2 — диагностика, документация, остаточные мелочи

#### M-09 · P2/Средний · `raw.ms` и `envelope.ms` измеряют разное; таймаут может сбросить общую сессию сервера
- **Что происходит:** `raw.ms` одиночного вызова начинается в `callWithRetry`, `envelope.ms` — от входа в обработчик; при задержке подготовки цифры расходятся. После дедлайна начатого вызова `dropSessionIf` сбрасывает общую сессию сервера; следующий агент платит холодным стартом. [GPT #7, R2]
- **Доказательства:** `internal/mcpserver/entry.go:1243–1287` (`callWithRetry`, `start := time.Now()`), `:1502–1537` (`callTool`, `dropSessionIf`); envelope — `entry.go:862–864` (`start := time.Now()` до всей подготовки). Живые цифры и p95 — из R1/R2; для 0.11.0 старые 1,9 ГБ и p95 недействительны (GPT).
- **Направление:** задокументировать или разделить стадии в метриках (`prepare_ms`/`upstream_ms`); проверить, что сброс сессии после таймаута не задевает параллельных/следующих клиентов; не перетолковывать существующий p95 без нового замера.

#### M-10 · P2/Низкий · Глобальный русский поиск ранжирует не идеально
- **Что происходит:** `search_tools` с `server:"serena"` ставит `find_referencing_symbols` первым; глобально с `read_only:true` первым выходит Arcane, Serena второй. Узкий поиск точен. [GPT #9, живое GPT]
- **Направление:** оценивать top-k на фиксированном RU/EN-наборе задач, не ослаблять `read_only` ради рейтинга; отдельно проверить, не теряются ли аннотации/`read_only` в выдаче Code Mode.

#### M-11 · P2/Низкий · Расхождения документации и карты кода
- **Что происходит:** `codemap.md:39` ведёт на `internal/manager/runtime.go:861`, а `Runtime.Reload` — на `:958`; глобальный `AGENTS.md` хоста (`~/.config/opencode/AGENTS.md:62`) велит передавать Arcane `environment`, реальная схема требует `id` (`instance` необязателен), `additionalProperties:false` отклоняет `environment`; скилл SocratiCode обещал молчаливый пропуск `filePath`, текущий `codebase_symbols` отклоняет его до апстрима. [GPT #8, R2, код]
- **Доказательства:** `codemap.md:34–43`; `internal/manager/runtime.go:958`; `~/.local/state/mcprig/sets/main/skills/arcane-mcp/SKILL.md` и живые схемы; `~/.config/opencode/AGENTS.md:62`.
- **Направление:** обновить `codemap.md` (и `codemap.mjs update`); исправить инструкции/скиллы по фактическим схемам (Arcane `id`/`instance`, SocratiCode, Serena active project/0-based, XERJ lexical vs call graph, CRG CLI build, tool-out Bearer); не добавлять алиасы в прокси ради старых инструкций.

#### M-12 · P2/Низкий · Скиллы: объём и удобство чтения
- **Что происходит:** 16 собственных файлов + downstream, суммарно ~150,7 КБ Markdown; `samwaf/SKILL.md` 28,7 КБ, `serena` 13,3 КБ, `xerj` 12,4 КБ, `mcprig-usage` 12,2 КБ, SocratiCode 7,1+14,0 КБ. Для агента это дорого; `skills/list`/`skills/get` и `_meta.origin=live` работают, digest/size совпали 16/16, карантин downstream работает. [R2, GPT]
- **Доказательства:** R2 §6; живые `skills/list`/`skills/get`; `internal/mcpserver/skilldata/mcprig-usage/SKILL.md`; каталог `~/.local/state/mcprig/sets/main/skills/`.
- **Направление:** не ломать контракт `skills/get` (манифест) и `resources/read` (байты); разгрузить тяжёлые SKILL (особенно samwaf — каталог API вынести в `references/`), добавить краткие маршруты в `mcprig-usage`; проверить `list_resources` пустой ответ и ошибку `notExposed` (M-06). Объём — вопрос контента, не блокер.

#### M-13 · P2/Инфо · Что было ошибочно заявлено в R2 и снято
См. §4.2; в план не включать: серверную коэрцию строк, ошибку равных `command`/`command_name`, потерю подсказки в `invoke_many`, `_meta.timeoutMs` как вход, `skills/get` без тела как баг, `resultType/ttlMs` как баг, «split-brain» как баг контракта, URL tool-out как security-баг.

## 3. Внешние и апстрим-проблемы (не чинить в ядре mcprig)

Ниже — то, что агент воспринимает как проблемы качества mcprig, но чинить это надо в конкретном сервере/конфиге/скилле, а не нормализацией ответов в прокси. Доказательства — R1/R2 и живые вызовы R2/GPT; где атрибуция спорна, это отмечено.

| Сервер | Наблюдение и доказательство | Куда чинить |
|---|---|---|
| **Serena** | Надёжный источник по коду (4/5): все write/refactor на зеркале прошли, `read_file` работает без активации. Трения: `session` обязателен, общий active project (после удаления зеркала остался на `/tmp/.../mcprig-mirror`, пришлось активировать `mcp-manager` вручную), 0-based строки, `outline`/`find_symbol` иногда не находят Go-имена, `activate_project` не принимает `project_path` (только `project`). [R1/R2, живое 2027-01-01] | Апстрим Serena (общий проект, 0-based, outline) + скилл `serena-mcp`/`mcprig-usage`: фиксить `session`, помнить про активацию и 0-based. Не оборачивать и не менять LSP-семантику в прокси. |
| **code-review-graph** | 4 инструмента, у всех `readOnlyHint:true` при `idempotentHint:false`; `get_minimal_context_tool` советует `build_or_update_graph`, которого нет в MCP-каталоге (только CLI); чтения создают `.code-review-graph/graph.db`; Go-ресиверы `callers_of/references_to` дают 0. [R1 F-11, GPT] | Апстрим CRG (убрать ложный совет, честный `readOnlyHint`, Go-ресиверы) + скилл: `code-review-graph build` только через CLI, не следовать `next_tool_suggestions` слепо. |
| **SocratiCode** | Индексация зеркала 489,9 с, 1033 файла, 8 батчей; первый запуск прервался (650/1033, 8493 чанков), статус одновременно показывает 17 903 и 9410 чанков; `codebase_search "DecompressRequests"` вернул нерелевантные строки `web/app.js`; `codebase_symbol "NewManager"` / `codebase_symbols "DecompressRequests"` не нашли Go-имена; `codebase_impact "internal/mcpserver/manager.go"` вернул 0 при существующих импортах пакета; `graph_circular` дублирует один цикл; mermaid 32,7 КБ с голыми именами файлов; `codebase_update` во время сборки графа честно отказывает; контекстные артефакты и graph-запросы работают. [R2 §3.4, §4.3; GPT] | Апстрим SocratiCode/индексатор. **Осторожно с атрибуцией:** `codebase_impact` по файлу может не понимать пакетные импорты Go — нужна точная фикстура; 207,6 МБ `.code-review-graph/graph.db` относится к CRG-каталогу, не приписывать SocratiCode; `codebase_impact` не считать доказанным дефектом до фикстуры. В скилле закрепить: точные символы/ссылки — Serena; socraticode — семантика/граф после свежего статуса, проверять `codebase_status`. |
| **XERJ** | Из R1: `xerj_references` с prefix вернул только markdown-упоминания, ни одного `.go`; `xerj_def`/`references` ломались на уровне сервера; `xerj_semantic_search` «игнорирует query» (GPT предупреждает: схема требует `query`, нужна повторная проверка на одном индексе); `xerj_structure` подмешивал сырой индекс; `xerj_feedback` принимал пустой отзыв. В R2 autoindex/map/remove работали; сервер без readOnly-аннотаций. [R1 F-14, R2, GPT] | Апстрим XERJ (annotations, def/references, semantic) + скилл: `xerj` — лексический поиск по логам/докам/свалке, не call graph; для «кто вызывает» — Serena. Не считать старые обвинения доказанными без повтора. |
| **DAP-mcp** | 13 инструментов, Go/Python отладка работает (breakpoints/step/evaluate/run_to_line/pause/disconnect). Проблемы: `debug_launch {program:"/abs/main.go", language:"go"}` даёт ложную подсказку про путь (нужен бинарник или `program:"main.go"+workspace`); `debug_continue` обещает «returns immediately», но ждёт 15 с и возвращает `{status:"running",timedOut:true}`; после выхода процесса `debug_pause` знает о выходе, а `debug_snapshot` всё ещё `running`; snapshot отдаёт все горутины даже с `maxStackDepth:2`; `debug_evaluate` требует `frameId`, Go-inlining мешает bps; `debug_set_variable` заблокирован `allowModify:false`. [R2 §4.1; GPT] | Апстрим DAP: таймаут/статус terminated/compact snapshot/единый формат; скилл/док: workspace+относительный путь, `allowModify`, frameId. |
| **TickTick (ha)** | 24 инструмента, все ответы текстом (ID вырезают регуляркой), CRUD логически верный, но create 8,7 с, update 7,9 с, delete 6,5 с, get_all_tasks 29,4 с, get_overdue 31,1 с, due_tomorrow 27,3 с, search 24,4 с; `get_tasks_due_tomorrow` пишет «due today»; агрегатные чтения вываливают все проекты; в ha висит `last_error` «подключение не уложилось в 30s», при этом ready. [R2 §4.2, §4.4; R1] | Апстрим/обёртка TickTick (JSON, лимиты, подпись, скорость); не повторять записи автоматически; скилл/подсказка о таймаутах. |
| **Fast-Websearch** | 9 инструментов: web_search 9,5 с (brave timeout → searxng), docs_search 19,3 с, read_page работает, wiki/news/arxiv/wayback ок; `telegram_search` при падении всех источников (lyzem error, tgramsearch 503) вернул `ok` и `results:[]` без `isError`; `hf_search` — 3 таймаута по 6 с, частичный ответ; read_page читает локальный 127.0.0.1 (риск/фича). [R2 §4.4] | Апстрим: различать «все источники упали» и «пусто», вернуть ошибку/частичный статус; таймауты; скилл: проверять источники/частичность. |
| **Arcane** | 446 инструментов; реальные схемы требуют `id` (не `environment`), `instance` необязателен, `event_stats`/`container_registries_list` без свойств (нельзя передать env); ответы 5,5–11,1 КБ (`environments_list`, `docker_info`, `containers_list`), сервер сам режет 5→3 элементов с подсказкой; с `id` hermes всё работает; `container_inspect` 404 с деталью. [R2 §4.4; GPT] | Исправить глобальный `AGENTS.md:62` и скилл `arcane-mcp` на `id`/`instance`; апстрим — компактные проекции/дефолтные поля; не добавлять алиас `environment` в прокси. |
| **Raven / Designer** | Raven 115 инструментов: audit/score/typography/tap_targets/layout/review_diff/polish_diff/search_knowledge/get_design_system/get_pattern работают; `read_design_md`/`init_design_md` требуют `RAVEN_ALLOWED_DIRS` (сервер стартует из `/`), `get_page_template`/`list_templates` требуют active grab session; enum-ошибки от апстрима. Designer: `verify_rendered` → NOT_RUN (нет Playwright в проекте), Niblet-инструменты мертвы без платного `NIBLET_TOKEN`, enum-ошибки апстрима. [R2 §4.4] | Хост-конфиг (RAVEN_ALLOWED_DIRS, Playwright, NIBLET_TOKEN) и/или апстрим; скиллы должны явно говорить предусловия, не считать «нет данных» нормой. |
| **Playwright** | 26 инструментов, ~24 действия на локальной странице прошли; замечания: `browser_take_screenshot` требует `scale`, хотя описание обещает default `css`; `browser_network_request index` глобален, а не по фильтру; `navigate_back` после выбора вкладки может увести в `about:blank`; первый скриншот на about:blank ждёт шрифты 5 с. [R2 §4.4; GPT] | Апстрим: `scale` default/enum, индекс сети, вкладки. В ядре mcprig — только выдача вложений (M-01). |
| **Gitea** | 48 инструментов; чтения/поиск/ветки/теги/релизы/коммиты/лейблы/actions работают; `get_file_contents` возвращает base64; `wiki` 404 с деталью; enum `method` не валидируется preflight (M-07). [R2 §4.4] | Gitea MCP — base64/удобство; mcprig — enum preflight; скилл gitea — подсказки параметров. |
| **Trilium** | 25 инструментов; полный CRUD/атрибуты/move/clone/delete/search_icons/load_skill работают; трения: `create_note type:"text"` создаёт rich-text HTML, `edit_note_content` отказывает; `search_notes` с wildcard сразу после создания дал 0; `set_attribute` нормализует `mcprig-test` → `mcprig_test`; `get_subtree depth:1` вернул только саму заметку. [R2 §4.4] | Апстрим Trilium/обёртка; скилл/вызовы — plain-text режим, задержка индекса. |
| **Open-Design / SamWAF / POE2 / Context7 / DeepWiki** | Open-Design 22 инструмента: полный цикл create→artifact→file→search→delete прошёл, confirm обязателен, localPath раскрывает серверный путь; SamWAF 13: чтения/dry-run/каталог работают, confirm обязателен, сообщения на китайском; POE2 51: списки/инспекторы/формулы работают, Windows-пути честно недоступны; Context7 2 и DeepWiki 3 работают по делу. [R2 §4.4; R1] | Подтверждённых дефектов ядра нет; мелкие улучшения — апстрим/скиллы; не нормализовать ответы в прокси. |
| **HA: QBittorrent / CommaFeed / Arr / Synology / Keenable / Tavily** | QB 41: быстрые чтения, `app_preferences dry_run:true` маскирует **имя** изменённого ключа как `***` (`changes:[{before,after,key:"***"}]`), значение не меняется — кто заменяет имя, не установлено; CommaFeed 8: ответы markdown, `get_hot` повторно timeout >25 с; Arr: 443/230/84/70 инструментов, чтения быстрые, prowlarr health 2 битых индексера, slskd pendingRestart; Synology: не настроен хост, скилл живой; Keenable: карантин одного манифеста блокирует сервер, жив только `get_billing`; Tavily: только extract. [R2 §4.4] | Апстрим/хост-конфиг; QB — сначала выяснить владельца маскирования, не ослаблять; Keenable — оператор проверяет изменившиеся дескрипторы, не одобрять весь сервер; CommaFeed — чинить/объявлять таймаут. |

## 4. Закрыто в 0.11.0 и исправления к раунду 2

### 4.1. Что из раунда 1 уже закрыто или переосмыслено

| ID R1 | Статус на 0.11.0 | Комментарий |
|---|---|---|
| F-01 | **Закрыто** | Бюджет подготовки/каталога входит в `timeoutMs`; локальные отказы и таймауты учитываются; `_meta.timeoutMs` — выходная мета. |
| F-02 | **Частично** | Структурное усечение FastMCP исправлено; raw fallback/вложения/батч — новые M-01…M-03. |
| F-03 | **Закрыто** | Локальные отказы и таймауты попадают в raw/Stats. |
| F-04 | **Закрыто в основе** | `additionalProperties:false` и однозначные опечатки (`case/_/-`) ловятся; остались enum/открытые схемы/формулировка — M-07. |
| F-05 | **Осознанное решение (вариант A)** | Разные формы ошибок остаются; описаны в `mcprig-usage`/доках, не менять все массивы на объекты без ADR. |
| F-06 | **Закрыто/принято** | TDQS-описания и скилл описывают формы; цена — ~32,7 КБ `tools/list`. |
| F-07 | **Закрыто** | Кэш каталога/BM25, холодный поиск и неполнота каталога обозначены; старые замеры 12,95 с/3,9 с не перепроверялись на 0.11.0. |
| F-08 | **Не измерение 0.11.0** | Старые 1,9 ГБ и p95 из R1 неприменимы после исправлений; расписание прогрева/idle — эксплуатационный вопрос хоста. |
| F-09 | **Смягчено** | Русские запросы и `read_only` работают; глобальное ранжирование — M-10, не отсутствие RU. |
| F-10 | **Частично** | Обычный text spill в raw MCP имеет `_meta`; в Code Mode `_meta` скрыт, raw fallback — только проза (M-05). |
| F-11 | **Апстрим, не закрыто** | CRG: ложный совет build, `readOnlyHint`, Go-ресиверы. |
| F-12 | **Апстрим + уточнение** | SocratiCode: ложные нули/статус; атрибуцию `manager.go`/207 МБ уточнить (см. §3). |
| F-13 | **Апстрим + скилл** | Serena: общий проект, 0-based, церемония; надёжна для точной работы. |
| F-14 | **Апстрим + повторная проверка** | XERJ: references/def; semantic query требует повтора. |
| F-15 | **Осознанная конфигурация** | `resources`/`prompts` downstream отключены `expose`; не расширять без решения; discovery скиллов — M-06. |
| F-16 | **Закрыто в основном** | Карантин/`changed` виден в `list_commands`; ограничение вложенных каталогов — по коду. |
| P-01…P-03 | **Закрыто** | Фоновая уборка browse, пагинация, reload/sweep ошибки. |
| C-01 | **Закрыто** | Мёртвые обёртки удалены. |
| C-02 | **Частично** | `codemap.md` отстал: `Runtime.Reload` на `runtime.go:958` (M-11). |
| C-03 | **Подтверждается** | Остаточные долги/наблюдения. |

### 4.2. Поправки к раунду 2 (не считать проблемами mcprig)

1. **Строковая коэрция `maxBytes`/`timeoutMs`/`envelope` не серверная.** Raw MCP (`http://127.0.0.1:9101/mcp`) отвечает: `ключ maxBytes: ожидался тип «целое число», получен тип «строка»`; `ключ envelope: ожидался тип «логическое», получен тип «строка»`; `ключ timeoutMs: ожидался тип «целое число», получен тип «строка»`. В Code Mode строки проходят из-за клиентской прослойки (opencode/Code Mode), не из `strictArgs` (`schema.go:423–447` → `json.Unmarshal`). [живое 2027-01-01, GPT]
2. **Равные `command` и `command_name` принимаются** (`entry.go:915–917`); сообщение «укажите command_name (или command)» вводит в заблуждение только при разных значениях.
3. **`invoke_many` сохраняет подсказку-опечатку** в `error` элемента; живой вызов с `relativePath` вернул и `неизвестный параметр ... relative_path`, и `Вызов:`. Ошибка «потеря подсказки» снята.
4. **`_meta.timeoutMs` — выходная мета**; вход — `arguments.timeoutMs` (1000..600000), `timeout_ms` есть у элементов батча.
5. **Скиллы:** `skills/get` по спеке возвращает манифест `{uri,frontmatter,resources}`, байты — через `resources/read`; `list_resources` — только downstream `expose resources`, `resources/list` — свои `skill://`, `skills/list` — свои+downstream; 0/10/14 — три поверхности, не «split-brain» одного каталога. Отсутствие `resultType/ttlMs` ожидаемо на согласованном протоколе `2025-11-25` (старый `initialize`; современный stateless `2026-07-28` — по `docs/en/architecture.md:345–347`, `docs/en/skills.md:69`). Остаётся реальная дыра обнаружения из мета-тулов (M-06).
6. **`maxBytes:0`:** для `invoke_command`/`read_resource`/`get_prompt` это дефолт 32 КиБ, для `list_commands`/`describe_commands`/`list_resources`/`list_prompts` — 0/absent = без лимита (см. `mcprig-usage`). В R2 формулировка «0 = без лимита (ок)» была неверной для invoke/read.
7. **tool-out URL:** 401 без `Authorization: Bearer` ключа набора и 200 с ним + `t` — намеренная защита (ADR 0017, `httplisten.go:236–248,321–344`), не security-баг. Проблема только в том, что маркер/указатель не объясняет агенту маршрут (M-05).
8. **Скриншоты:** плохой raw fallback подтверждён; нельзя утверждать, что любой `envelope` теряет вложения — без среза вложение сохраняется и считается `non_text_blocks`; при срезе теряется (M-01).
9. **`render`/`resultType`/протокол:** старый `initialize` с запросом `2026-07-28` отвечает `2025-11-25`; это обратная совместимость, не баг. Современные возможности `2026-07-28` проверять через stateless-путь/`server/discover`.
10. **Атрибуция:** 207,6 МБ `.code-review-graph/graph.db` — файл CRG-каталога, не SocratiCode; `codebase_impact` на `manager.go` требует фикстуры «пакет vs файл»; «XERJ игнорирует `query`» требует повторного теста (схема требует `query`). Не повторять эти утверждения как доказанные.

## 5. План работ

### Фаза 0 — фиксация правды и доков (без изменения поведения)
- Внести поправки §4.2 в отчёт/эратту и ссылку на этот план; обновить `codemap.md` (`Runtime.Reload`), `AGENTS.md` хоста/скиллы (Arcane `id`/`instance`, SocratiCode `filePath`/контракт, Serena active project/0-based, XERJ lexical, CRG CLI build, tool-out Bearer).
- Проверить, что `mcprig-usage` уже описывает `maxBytes`-семантику/`skills/get`/tool-out; дополнить только недостающее (M-04/M-05).
- Ворота: `bash scripts/docs-check.sh`.

### Фаза 1 — P0 контракт выдачи (ядро mcprig)
- **M-01, M-02, M-03:** `internal/mcpserver/toolout.go`, `invoke_result.go`, `nested.go`, `invokemany.go`.
- Тесты-регрессии: `text+image` без/со `structuredContent`; direct и nested; envelope и без; `maxBytes` до/после лимита; `maxBytes` меньше маркера; батч >1 MiB сохраняет валидный JSON и все `ok/error`; элемент батча с вложением не теряет его молча.
- Ворота: `go test ./internal/mcpserver -race -count=1 -p 1`, затем `bash scripts/gate.sh`; живой сценарий на реальном клиенте (raw MCP + Code Mode).
- Не делать: не ослаблять Bearer, не менять формат всех массивов на объекты без ADR.

### Фаза 2 — P1 восстановление и обнаружение скиллов
- **M-04, M-05, M-06:** компактный указатель/минимальный бюджет; единый машиночитаемый pointer + явная инструкция Bearer; при решении владельца — ограниченное чтение дампа через MCP; манифесты скиллов/подсказка `skills/list`; исправить `notExposed` с учётом `skillsDir` и маршрута по URI.
- Ворота: свой/чужой ключ, отсутствующий токен, истёкший дамп; own/dir/live/approved-copy; старый и новый протокол; `bash scripts/gate.sh`.
- Решение владельца: нужен ли отдельный мета-инструмент чтения дампа или достаточно pointer+URL/Bearer; менять ли `list_resources` пустой ответ.

### Фаза 3 — P1/P2 валидация и наблюдаемость
- **M-07, M-09, M-10:** enum-валидация простых строк; политика неизвестных ключей в схемах с `properties` (warning/refuse — решение владельца); исправить текст «уйдут как есть» при локальном отказе и сообщение для разных `command`/`command_name`; документировать/разделить `raw.ms` и `envelope.ms`; проверить сброс сессии; оценить RU/EN top-k.
- Ворота: живые gitea/raven/designer enum, gitea `filePath`, `invoke_many` с опечаткой; `bash scripts/gate.sh`; добавить regression-тесты preflight.

### Фаза 4 — апстримы и конфиг (вне ядра)
- Серверы §3: SocratiCode/CRG/XERJ/DAP/TickTick/Fast-Websearch/Arcane/Playwright/Raven/Designer/Gitea/Trilium/HA; для спорных (SocratiCode impact, XERJ semantic, QB mask, graph.db) сначала фикстура/владелец, потом issue upstream.
- Скиллы: разгрузить `samwaf`/тяжёлые SKILL; исправить предусловия Raven/Designer/Arcane/SocratiCode; не добавлять алиасы в прокси.
- Ворота: воспроизводимые мини-фикстуры/логи; отдельные issue; `docs-check` для правок скиллов.

### Фаза 5 — приёмка
- Повторить живой сценарий агента на установленной сборке: screenshot+`maxBytes`/`envelope`, nested `text+image` без structure, батч >1 MiB, enum/неизвестный ключ, скиллы из мета-клиента, tool-out без ФС/с Bearer.
- Ворота: `bash scripts/gate.sh --full` (включая panel/contract-e2e/sandbox по playbook) + живой сценарий; отчёт в `docs/checkpoints/` и `CHANGELOG.md` по фактической смене контракта (EN/RU).

## 6. Приоритеты одной строкой

1. **Сейчас:** M-01 → M-02 → M-03 (пост-обработка/батч/вложения) — пока не исправлено, не повторять батчи с побочными эффектами по обрезанному ответу.
2. **Затем:** M-04/M-05/M-06 (указатель, восстановление, скиллы) и M-07 (enum/неизвестные ключи).
3. **Потом:** M-09…M-12 и апстримы §3 по владельцам; M-10/M-12 — фоном.
4. **Не трогать:** защиту tool-out, `additionalProperties`-политику без решения, контракт `skills/get`, нормализацию ответов апстримов, закрытые пункты R1.

## 7. Открытые решения и пробелы

- Владелец: нужен ли MCP-инструмент чтения дампа (M-05) или только указатель+Bearer; строгий ли режим неизвестных ключей (M-07); допустимо ли менять контракт `invoke_many` (сохранять массив статусов) в MINOR/PATCH (M-03); нужен ли manifest-мета-инструмент скиллов (M-06).
- Проверить живьём: nested `text+image` без structure (M-02 — пока только трассировка); батч >1 MiB с побочными эффектами (M-03 — тест без реальных записей); SocratiCode impact на точной фикстуре; XERJ semantic `query`; QB dry-run маскирование; Fast-Websearch отказ всех источников.
- Не проверялось в этой сессии: `go test`/`gate` (план не меняет код), платный Niblet, запись в боевые сервисы; `ha`-сценарии GPT не запускал (использованы данные R2).

## 8. Источники

- Раунд 1: `docs/history/audits/2026-12-26-agent-ux/REPORT.md`, `AGENT-BRIEF.md`, `findings.json`.
- Раунд 2: `docs/history/audits/2027-01-01-agent-ux-round2/REPORT.md` (с поправками §4.2).
- GPT Sol: [GPT-SOL-REVIEW.md](GPT-SOL-REVIEW.md), сессия `ses_d2dfc97a3ffe6XNHUjKPO1CRmf` (`openai/gpt-6.2-sol#high`).
- ADR: `docs/decisions/0017-agent-defects-fixes.md`, `0018-agent-audit-2026-12-26.md`, `0019-gpt-audit-516ac733.md`, `0020-p6-r4-rework.md`.
- Код: `internal/mcpserver/entry.go`, `toolout.go`, `invoke_result.go`, `invokemany.go`, `nested.go`, `preflight.go`, `resources.go`, `skills_downstream.go`, `schema.go`; `internal/httplisten/httplisten.go`; `codemap.md`; `internal/manager/runtime.go`.
- Живые проверки 2027-01-01: raw JSON-RPC `127.0.0.1:9101/mcp` (типы, `command`/`command_name`, `invoke_many` hint, `maxBytes:200`), Code Mode (screenshot/envelope), Serena activate_project, `list_commands`/`read_resource`.
