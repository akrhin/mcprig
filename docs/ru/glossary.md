[← Docs index](index.md)
[EN](../en/glossary.md) · RU

# Словарь

Слова, которые эта документация употребляет узко, и откуда они взялись. Где
термин — ключ конфигурации, ключ пишется как в файле.

**набор (set)** — именованная группа MCP-серверов, выставленная на одной точке,
со своим портом и своим ключом. Набор описывается одним `servers.json` и живёт
отдельным процессом (`mcprig serve --config …`) под супервизией панели. Все десять
мета-инструментов принадлежат набору, а один и тот же сервер может стоять в двух
наборах двумя независимыми процессами. См.
[configuration.md](configuration.md#верхний-уровень) и
[architecture.md](architecture.md#один-процесс-на-набор).

**мета-тул (meta-tool)** — одна из десяти записей `tools/list`, которые видит
клиент набора: `list_servers`, `search_tools`, `list_commands`, `describe_commands`,
`invoke_command`, `invoke_many`, плюс `list_resources`, `read_resource`,
`list_prompts`, `get_prompt` — для серверов, которые выставляют ресурсы или
промты. Инструменты серверов за набором клиенту не показываются никогда; до них
доходят через `invoke_command`. См.
[meta-tools.md](meta-tools.md).

**downstream** — настоящий MCP-сервер за прокси: stdio-процесс, который mcprig
спавнит сам, или удалённая HTTP-точка. Go-пакет — `internal/downstream`. Тот же
сервер называют **upstream**, когда важно направление одного вызова (сервер
стоит выше по ходу запроса); здесь это одно и то же.

**tool-out** — `${MCPRIG_DATA_DIR:-$TMPDIR}/tool-out/`, куда целиком пишется
ответ, усечённый `maxBytes`, а путь берётся из маркера обрезки. Файлы живут 24
часа; каталог ограничен 256 МиБ, первыми уходят старые. У каждого набора свой
`sets/<id>/tool-out/`. См. [cli.md#срок-жизни-tool-out](cli.md#срок-жизни-tool-out).

**скилл (skill)** — каталог файлов, который набор отдаёт клиенту через
расширение MCP `io.modelcontextprotocol/skills`: `SKILL.md` и каждый файл в этом
каталоге, байт в байт. Вшитое дерево (`skilldata/<name>/`) едет с бинарником;
набор может держать скиллы и в своём каталоге данных, он перечитывается при
перезагрузке. Редактора в панели нет: вшитое дерево меняется новым бинарником, а
скилл из каталога данных — правкой файла и перезагрузкой. См.
[skills.md](skills.md).

**skills** — блок `skills` в `servers.json` набора: `enabled` (нет поля или
`true` — читается каталог данных набора, `false` — только вшитое дерево) и `dir`
(относительный подкаталог, по умолчанию `skills`). Каталог —
`<dataDir>/sets/<id>/<dir>`, читается при старте и при перезагрузке. См.
[skills.md](skills.md#каталог-данных).

**агрегация скиллов (skill aggregation)** — перечисление скиллов нижестоящих
серверов в `skills/list` набора и отдача их файлов через `resources/read`.
Сервер обязан быть допущен полем `expose: ["skills"]` и объявить расширение
`io.modelcontextprotocol/skills`; его скиллы видны как
`skill://mcprig/<server>/<name>/...`, а свои скиллы набора сохраняют
`skill://mcprig/<name>/...`. Манифесты проверяются при перечислении, байты
сверяются с манифестом при каждом чтении; изменившийся манифест нижестоящего
держится до одобрения человеком (`skills.lock.json`, вкладка **Скиллы** в панели
или `mcprig approve --skill`), поэтому включайте это только для серверов, чьим
инструкциям готовы доверять. См.
[skills.md#нижестоящие-серверы](skills.md#нижестоящие-серверы).

**expose** — массив в записи сервера с поверхностями нижестоящего, до которых
дотягивается клиент: `resources`, `prompts`, `skills`. Отдаются только
перечисленные поверхности, неизвестное значение — ошибка конфигурации. Ресурсы
и промпты питают мета-инструменты; `skills` питает расширение скиллов и по
умолчанию выключен. См. [configuration.md#expose](configuration.md#expose).

**песочница (sandbox)** — блок `sandbox` в записи сервера: `bwrap` (bubblewrap)
плюс `prlimit`, что даёт stdio-серверу своё дерево монтирования, корень только
для чтения, без `/home` и без сети хоста. По умолчанию `mode: bwrap`,
`mode: none` выключает; `onUnavailable` решает, что делать, когда bubblewrap
запуститься не может — `deny` (fail-closed, умолчание), `warn` или `allow`.
Сервер с тегом `untrusted` принимает только `deny`. См.
[configuration.md#песочница](configuration.md#песочница).

**хук (hook)** — клиентский плагин, который меняет то, что сказано агенту, а не
то, что делает прокси. В этом проекте слово означает хук маршрута: плагин
opencode (`mcprig-route.ts`), который кладёт в контекст агента строку «MCP живёт
за mcprig», чтобы тот перестал искать отдельные серверы. Замысел и выбранный
вариант — в архиве, [history/proposals/0001-route-hook.md](../history/proposals/0001-route-hook.md).

**warm (прогрев)** — заранее загрузить кэш инструментов набора, до того как
спросит клиент: `mcprig warm` зовёт `list_servers`, затем один `list_commands`
*без* `refresh` (этот флаг кэш, наоборот, чистит). Следующий вызов укладывается в
миллисекунды, не дожидаясь распаковки всех нижестоящих.
`deploy/mcprig-warm.timer` повторяет это каждые десять минут. См.
[cli.md#warm](cli.md#warm).

**ключ (key)** — bearer-токен, который требует закрытый набор; фрагмент клиента с
ним печатает `mcprig init`. Метка в счётчиках — заметка ключа, если владелец её
задал, иначе `key:<6 hex>/<User-Agent>`: короткий отпечаток ключа плюс
User-Agent. См. [meta-tools.md#счётчики](meta-tools.md#счётчики).

**открытый набор (open set)** — набор с `transport.allowAnonymous: true`:
заголовок `Authorization` не нужен. Он же *отвергает* любой присланный заголовок,
потому что сравнивать его не с чем.

**servers** — верхнеуровневый массив записей нижестоящих серверов в
`servers.json`; пустой список — законный набор без серверов. Каждая запись —
одна stdio-команда или HTTP-точка. См.
[configuration.md#серверы](configuration.md#серверы).

**transport** — верхнеуровневый блок слушателя, который выставляет набор:
`host`, `port`, `path`, `authTokens`/`authToken`, `allowAnonymous`,
`allowedHosts`, `clientNames`. `serve` требует его; слушатель всегда HTTP.
У записи сервера свой `transport` (`stdio` / `http`), выводится из `url` или
`command`. См. [configuration.md#transport](configuration.md#transport).

**oauth** — клиентский поток authorization-code, стартует только когда сервер
отвечает 401 или 403. Блок набора задаёт умолчания, блок сервера их
переопределяет: `disabled`, `callbackPort`, `redirectUrl`, `clientId`,
`clientSecret`, `scopes`. Токены лежат в `sets/<id>/oauth.json` (или
`<data dir>/oauth.json` у отдельного процесса `serve`/`stdio`). См.
[configuration.md#oauth](configuration.md#oauth).

**мягкий отказ (soft fail)** — как обрабатывается одна битая запись сервера:
сервер сохраняет `_configError`, показывается как `healthy: false`, а остальной
набор стартует. Это намеренно — см.
[configuration.md#мягкий-отказ](configuration.md#мягкий-отказ).

**healthMonitor** — блок `{interval, timeout}` в миллисекундах, принимается для
совместимости с lazy-mcp; сам mcprig его не читает, здоровье даёт кэш на 15 с.
Панель пишет блок, чтобы файл оставался побайтово совместимым с lazy-mcp. См.
[configuration.md#верхний-уровень](configuration.md#верхний-уровень).

**requestTimeout** — бюджет по умолчанию на один `invoke_command` в
миллисекундах; `0` или отсутствие ключа — без ограничения. Свой `timeoutMs`
вызова (1000..600000) главнее. Панель пишет `120000`. См.
[configuration.md#верхний-уровень](configuration.md#верхний-уровень).

**permissions** — глобальный блок allow/deny: `default` и `rules` с глобами по
серверу и команде. Проверка идёт до подключения нижестоящего сервера, побеждает
последнее подходящее правило. См.
[configuration.md#permissions](configuration.md#permissions).

**rateLimit** — лимит на клиента: `perMinute` и `burst` на пару
`server/tool`, переопределения в `perTool`; нет блока или нули — лимита нет.
Клиент опознаётся по отпечатку своего ключа. См.
[configuration.md#ratelimit](configuration.md#ratelimit).

**profiles** — именованные суженные виды инструментов набора для одного ключа:
глобы `deny` и `allow`, применяются после `permissions` и только сужают. Профиль
берётся при выдаче ключа. См.
[configuration.md#profiles](configuration.md#profiles).

**каталог состояния (state directory)** — `MCPRIG_DATA_DIR`, по умолчанию
`~/.local/state/mcprig`, создаётся `0700`: `registry.json`, `env.json`,
`manager.pid` и на каждый набор
`sets/<id>/{servers.json,mcprig.log,oauth.json,stats,tool-out}`. См.
[install.md#состояние-на-диске](install.md#состояние-на-диске).

**алиас (alias)** — необязательный список `aliases` в записи сервера: слова,
которыми агент зовёт этот сервер; `search_tools` оценивает их вместе с именем
сервера. Пустой список выключает встроенные алиасы. См.
[configuration.md#aliases-и-hint](configuration.md#aliases-и-hint).

**BM25F** — лексическая оценка внутри `search_tools`: свой BM25 на каждое поле,
веса имя ×3, сервер ×2, описание ×1, при `k1 = 1.2`, `b = 0.75` и IDF по всему
каталогу набора. Попадание в имя весит больше слова, которое просто встретилось
рядом.

**плотный слой (dense)** — необязательный список кандидатов из
OpenAI-совместимого endpoint эмбеддингов: косинус по векторам каталога,
кандидат ниже `0.2` отбрасывается, а `vector_cache` держит векторы на диске.
См. [configuration.md#search](configuration.md#search).

**уровень детализации (detail level)** — `detail` у `list_commands`: `names`,
`brief`, `signatures` или `full`; `MCPRIG_LIST_DETAIL_MAX` задаёт потолок того,
что отдаёт набор, а `namesOnly` — старое написание `detail: "names"`. См.
[meta-tools.md#уровни-detail](meta-tools.md#уровни-detail).

**idle_timeout** — поле набора: сколько нижестоящий сервер может простоять без
вызовов до закрытия, длительность Go, по умолчанию `10m`; `"0"` выключает
выгрузку. См. [configuration.md#прогрев-и-простой](configuration.md#прогрев-и-простой).

**прогрев (prewarm)** — поле набора, включено по умолчанию: после первого
контакта клиента набор догревает остаток каталога в фоне, поэтому
`list_commands` не ждёт каждый `npx`/`uvx`. См.
[configuration.md#прогрев-и-простой](configuration.md#прогрев-и-простой).

**журнал запросов (query journal)** — `stats/queries-YYYY-MM-DD.jsonl`: каждый
вызов `search_tools` с текстом запроса, сужением и выбранными инструментами, но
без аргументов, которые передал вызывающий. См.
[configuration.md#журнал-запросов](configuration.md#журнал-запросов).

**реранк (rerank)** — необязательная решающая модель поверх слитого пула: она
выбирает одного кандидата и поднимает его в начало. Описания приходят к ней в
кавычках как недоверенные данные, поэтому описание инструмента не может
дописать инструкцию; отказ оставляет порядок прежним. См.
[configuration.md#search](configuration.md#search).

**RRF (reciprocal rank fusion)** — как сливаются списки dense и BM25F: каждый
оставляет top-30, а ранг кандидата в каждом списке даёт `1 / (60 + rank)`.

**search** — необязательный блок набора, включающий слои dense и реранк у
`search_tools`: `embeddings_endpoint`, `embeddings_model`, `rerank_endpoint`,
`rerank_model`, `rerank_key`, `vector_cache`. Без него поиск остаётся
лексическим и не открывает соединений. См.
[configuration.md#search](configuration.md#search).

**search_tools** — десятый мета-инструмент: задача словами на входе, готовый
вызов `{server, command_name, parameters}` на выходе, с заглушкой на каждый
обязательный аргумент. `server` сужает поиск; `limit` по умолчанию 5 и не
больше 25. См. [meta-tools.md#search_tools](meta-tools.md#search_tools).

## См. также

- [architecture.md](architecture.md) — как эти части работают процессами.
- [configuration.md](configuration.md) — поля, названные выше, целиком.
- [meta-tools.md](meta-tools.md) — десять инструментов с точными формами ответов.
