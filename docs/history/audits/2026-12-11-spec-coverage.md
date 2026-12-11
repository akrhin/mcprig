# Покрытие спеками: чего не описано (mcprig, 2026-12-11)

Аудит read-only. Ветка `post-095/spec-coverage`, база `gh/dev` = `50e2a4a`.
Вопрос владельца: четыре main-спеки — это мало для проекта; какие поведения
фактически не описаны.

Метод: прочитаны четыре спеки целиком, карта кода (`codemap.md` и
`internal/*/codemap.md`), публичные доки (`docs/en/*.md`) и точки входа кода.
Ничего не менялось, кроме этого отчёта. Ссылки `file:line` — на коммит
`50e2a4a`; строки в codemap ручные и при правке файлов сдвигаются.

## 1. Что уже гарантируют четыре спеки

| спека | требований | что именно гарантирует |
| --- | ---: | --- |
| `manager-lifecycle` | 8 | Два независимых флага `autostart`/`resume` и правило загрузки; переходы `lastState`; `lastState` не выходит к клиенту; совместимость старого реестра; старт (атомарный `servers.json` 0600, свободный порт, ожидание 15 с); рестарт (код 0 — финал, ненулевой — `1s<<n` до 30 с, максимум 5); стоп (SIGTERM → SIGKILL через 5 с); отказ старта без активного ключа; `/healthz` панели только по `autostart` |
| `mcp-proxy` | 9 | Ровно десять мета-тулов и скрытые инструменты нижестоящих серверов; ошибки как tool result `isError` + `Error: `; распознавание вложенного набора и адреса до 4 сегментов; ленивые соединения и single-flight; повтор только до отправки запроса; preflight обязательных аргументов; 4 конкурентных вызова на сервер; policy gate до connect; карантин дескрипторов по sha256 |
| `panel-api` | 10 | Коды 400/409/500 и неразглашение причины; `GET /api/state` (`servers`, `sets`, `firstPort`, `version`); создание набора (201, токен один раз, busy port без записи, failed autostart); id `^[a-z0-9][a-z0-9_-]{0,63}$`; start/stop/restart и атомарность с delete; выдача ключей (8 активных, reload вместо restart); отзыв последнего ключа останавливает набор; reload-контракт; список серверов (`[]` очищает, отсутствие поля не трогает, дубль — 400); неаутентифицированный доступ |
| `registry-ports` | 9 | Диапазон 9100–9199 и выделение с переносом; тестовый сдвиг `MCPRIG_TEST_PORT_BASE`; один набор = порт + до 8 ключей + лог; атомарная запись `registry.json` 0600 + `.bak` + карантин `.corrupt-<unix>`; один писатель на data dir через flock `manager.pid`; path-safe id; расположение и режим data dir (0700); реестр хранит `lastState`, клиент его не видит; seed только в пустой реестр |

Это четыре независимых среза: супервизор набора, клиентский MCP-фасад,
HTTP-контракт панели (частично) и реестр/порты. Всё остальное — ниже.

## 2. Таблица покрытия по темам

`✅` — тема закрыта спекой; `◐` — закрыта частично; `—` — не описана.

| тема | manager-lifecycle | mcp-proxy | panel-api | registry-ports | итог |
| --- | --- | --- | --- | --- | --- |
| Старт/стоп/рестарт набора, флаги, `lastState` | ✅ | — | ◐ (только маршруты и delete) | — | покрыто |
| Health набора и панели | ✅ (только правило 503) | — | — | — | ◐: `/healthz` набора `ok`, `/stats` — нет |
| Реестр, порты, id, data dir, flock, seed | — | — | ◐ (id, `firstPort`) | ✅ | покрыто |
| HTTP-транспорт набора: auth, Host/Origin, cap, методы, `/healthz`, `/stats` | — | — | — | — | **нет** |
| Мета-тулы: каталог, ошибки, вложенность, lazy, retry, preflight, слоты, policy, карантин | — | ✅ (высокоуровнево) | — | — | ◐: детальные I/O не описаны |
| `search_tools` (BM25F, dense, RRF, rerank, states, бюджет) | — | — | — | — | **нет** |
| rateLimit и profiles | — | ◐ (только permissions) | — | — | **нет** |
| Панельный API: наборы, ключи, state, reload, 401 | — | — | ✅ | — | покрыто частично |
| Панельная аутентификация, сессия, CSRF, прокси | — | — | ◐ (только ответ 401) | — | **нет** |
| Серверы, env, import/export, calls/stats, browse, logs, tools, skills, prompt, OAuth authorize | — | — | — | — | **нет** |
| `servers.json`: схема, умолчания, валидация, soft fail | — | — | — | — | **нет** |
| Секреты: `${VAR}`, `{file:}`, OpenBao → env.json → env | — | — | ◐ (упомянут `${VAR}` → 409) | — | **нет** |
| OAuth нижестоящего сервера | — | — | — | — | **нет** |
| Skills (расширение, `skillsDir`, карантин, копии) | — | — | — | — | **нет** |
| Статистика и история вызовов | — | — | — | — | **нет** |
| `tool-out`: усечение, выдача, TTL, владелец | — | — | — | — | **нет** |
| Sandbox (bwrap) | — | — | — | — | **нет** |
| Прогрев и выгрузка по простою | — | — | — | — | **нет** |
| Трассировка | — | — | — | — | **нет** |
| Webhooks (notify) | — | — | — | — | **нет** |
| CLI: команды, коды выхода, `init` | — | — | — | ◐ (упомянут тестовый env) | **нет** |
| Import/export, установка, обновление, каналы | — | — | ◐ (два маршрута) | ◐ (seed) | **нет** |

Вывод: четыре спеки описывают примерно четверть публичных поверхностей.
Наиболее плотно закрыты супервизор, реестр и «верхушка» прокси; панель
описана только в части наборов и ключей.

## 3. Ledger непокрытого (20 пунктов)

Размер: `S` — 1–3 требования, `M` — 4–7, `L` — 8+ или несколько поверхностей.
Риск: насколько дорого ошибка в этом контракте (клиент, безопасность, данные).

| # | область | поведение (что гарантируется) | почему это контракт | ссылки | риск | размер |
| --- | --- | --- | --- | --- | --- | --- |
| L01 | HTTP-эндпоинт набора | Stateless `POST /mcp` по `2026-07-28` с ответом старым протоколам; `GET`/`DELETE` → 405; тело ≤ 4 MiB; `Host` и `Origin` по `allowedHosts` (пусто = loopback); bearer сверяется с sha256 любого активного ключа постоянным временем; нет/чужой токен → 401 + `WWW-Authenticate`; открытый набор пускает только без заголовка; `/healthz` — plain `ok`; `/stats` редактирован, полный снимок только по доказательству панели; `/tool-out` не отдаётся анонимно; auth и query не попадают в лог | Это точка, в которую ходит каждый MCP-клиент и прокси; одновременно граница безопасности | `internal/httplisten/httplisten.go:31-32,94-123,160-178,211-227,224-262,370-449,478-525`; `docs/en/architecture.md:266-292` | высокий | L |
| L02 | Доступ к панели | Четыре режима (`none`, `password`, `proxy`, `both`) из `MCPRIG_PASSWORD`/`MCPRIG_PROXY_SECRET`/`MCPRIG_AUTH=off`; без креденшелов старт падает; сессия `mcp_session` — HMAC-SHA256, 12 ч, `HttpOnly`, `SameSite=Lax`, `Secure` при HTTPS/public URL, только в памяти; вход: 5 отказов/мин на IP, 2 scrypt одновременно, 8 ожидающих, дальше 429; запись отклоняется при `Sec-Fetch-Site: cross-site`, несовпадении полного `Origin`, не-JSON теле, отсутствии `Origin` у cookie-запроса; `X-Forwarded-*` доверяются только с секретом прокси и loopback/`MCPRIG_TRUSTED_PROXIES`; неаутентифицированный `GET /` → `/login`, API → 401 `login:true` | Панель управляет ключами и процессами; ошибка здесь отдаёт управление наружу | `internal/manager/auth.go:23-30,88-136,180-195,222-278,500-520`; `internal/manager/api.go:764-891`; `docs/en/panel.md:753-823` | высокий | L |
| L03 | Остальной API панели | CRUD серверов + `probe`; `GET/PUT/DELETE /api/env` (значения не отдаются; запись ждёт рестарта затронутых наборов ≤ 60 с, `skipped`); import/export реестра и набора; `GET /api/calls` (50/500, курсор `before/after` + `seq`); `GET /api/stats` (`today`, `7d`, `30d`, `archive`, `bySet`); browse-сессии (8 живых, 15 мин, 60 с вызов); логи набора и сервера с маскировкой секретов; `tools`/`tools/approve`; `skills` CRUD/approve; `prompt`; OAuth `authorize`/`status`; `PATCH` метки ключа | Панель и внешние скрипты работают через эти маршруты; спецификация описывает меньше половины таблицы | `internal/manager/api.go:628-674,1008-1240,1358-1477,1893-1975`; `calls.go:21-22,77`; `stats.go:27`; `browse.go:25-32`; `skills.go:202-330`; `tools.go:25-80`; `prompt.go:71`; `oauth.go:39`; `docs/en/panel.md:500-537` | высокий | L |
| L04 | Формат `servers.json` | Верхний уровень: `servers`, `transport`, `requestTimeout`, `permissions`, `oauth`, `rateLimit`, `profiles`, `search`, `skills`, `prewarm` (по умолчанию `true`), `idle_timeout` (`10m`); поля сервера: `command` в двух формах, `args`, абсолютный `cwd`, `env`/`envAllow`, `url`/`headers`, `tags`, `enabled`, `expose`, `skillsDir`/`skillsPriority`, `hint`/`aliases`, `sandbox`/`oauth`/`permissions`; битый `permissions` валит загрузку, битые `rateLimit`/`profiles`/`oauth` отбрасываются с предупреждением, битый сервер остаётся `healthy:false` с `_configError`; дубль имени делает второй сервер нездоровым; остальные серверы работают | Формат — контракт и с панелью, и с рукописными наборами; заявлена байтовая совместимость с lazy-mcp | `internal/config/config.go:31-70,82-186,263-377,379-541,941-1012,1073-1122,1169-1228`; `docs/en/configuration.md:39-164,376-437` | высокий | L |
| L05 | Секреты | `${VAR}` (только имя; `${NAME:-x}` и `{env:}` не раскрываются), `{file:/abs}` (срезается один `\n`/`\r\n`); раскрытие в `env`, `headers`, `transport.authToken`, но не в `command`/`url`/`cwd`; префиксы `MCPRIG_`, `BAO_`, `OPENBAO_` запрещены; цепочка OpenBao KV v2 → `env.json` 0600 → окружение процесса; кэш 30 с, ошибки не кэшируются; неразрешённая переменная — отказ старта 409 с именем; панель готовит probe/browse теми же правилами; запись env перезапускает затронутые наборы и называет пропущенные | Доверительная граница и самая частая причина «набор не стартует»; часть поведения уже видна клиенту | `internal/config/config.go:567-720`; `internal/manager/secrets.go:24-124,236,310-390`; `internal/manager/api.go:1091-1168,2249`; `docs/en/configuration.md:325-374` | высокий | M |
| L06 | OAuth нижестоящего сервера | Поток стартует только на 401/403; authorization code + PKCE, динамическая регистрация, обмен и refresh — SDK; loopback-приёмник открывается только на время входа, по умолчанию `127.0.0.1:8947`, redirect ровно из конфига; `state` обязателен и проверяется раньше `?error`; один вход за раз, потолок 5 мин; ключ токена — первые 32 hex `sha256(name\0url)`; токены в `oauth.json` 0600, регистрации в `oauth-clients.json`; панель: `authorize` → 202, `/oauth/callback`, потолок 10 мин, затем рестарт набора; CLI `auth` | Без этого защищённые серверы недоступны; хранение токенов и redirect — security-контракт | `internal/oauth/handler.go:53-113`; `callback.go:28-172`; `store.go:24-180`; `internal/manager/oauth.go:20-210`; `cmd/mcprig/auth.go:93-126`; `docs/en/architecture.md:294-315` | высокий | M/L |
| L07 | Skills | Пространство `skill://mcprig/<server>/<name>/…`; имя 1..64 lowercase Unicode, описание 1..1024, файлов 1..512, всего ≤ 16 MiB, digest `sha256:`+64 hex; 1024 скилла на сервер, 8192 на набор, 64 отказа в `_meta`; источники: встроенные, каталог набора, `expose:["skills"]`, `skillsDir` (две раскладки); первый показ авто-одобряется, изменение уходит в `pending`, старая копия продолжает отдаваться; `skills.lock.json` fail-closed; приоритет источников; копии ≤ 64 MiB; право `skill:<name>`; скан секретов; пагинация; инвентарь/редактор/approve в панели | Новая клиентская MCP-поверхность со своими правилами доверия; в спеках её нет вовсе | `internal/mcpserver/skills.go:37-50,196,756`; `skills_downstream.go`; `skills_copy.go:37-66`; `internal/manager/skills.go:202-330`; `docs/en/skills.md:402-576` | высокий | L |
| L08 | Статистика и история | Счётчики по `(клиент, сервер, инструмент)`, p50/p95, 4096 счётчиков, 256 замеров, метки 64 байта, текст ошибки 512 байт, хвост 4096; клиент — метка stdio / метка ключа / fingerprint ключа + User-Agent / адрес; вызовы панели не считаются по доказательству; на диске raw 7 дней, day 30 дней, month вечно, очередь 1024 (переполнение считается в `dropped`); журнал `search_tools`; `/stats` редактирован, полный — только панели; `/api/calls` 50/500 с курсором; `/api/stats` периоды и `bySet` | Страницы Calls/Stats и оценка поиска опираются на точные формы и сроки; сегодня не описаны | `internal/stats/stats.go:27-37`; `internal/stats/history.go:31-75`; `internal/stats/history_query.go:15-30`; `internal/manager/calls.go:21-22,77`; `internal/manager/stats.go:27`; `docs/en/architecture.md:236-265`; `docs/en/panel.md:530-531` | средне-высокий | L |
| L09 | `tool-out` | `invoke_command` по умолчанию режет на 32768, потолок 1048576; каталог режет только при явном `maxBytes`; полный ответ — файл из 16 hex + sidecar `.owner` (`fp token`); выдача требует и fingerprint ключа, и токен выгрузки; чужое — 404, просроченное — 410; Range и HEAD; открытый набор тоже не отдаёт анонимно; TTL 24 ч, потолок 256 MiB, чистка 10 мин, файл моложе 5 мин не вытесняется; правила абсолютного/относительного маркера и public base | Усечение — штатный путь для больших ответов; URL и владение выгрузкой видит клиент | `internal/mcpserver/toolout.go:39-52`; `internal/toolout/toolout.go:20-55,165-279`; `internal/httplisten/httplisten.go:228-336`; `docs/en/meta-tools.md:736-810` | средне-высокий | M/L |
| L10 | Детальные I/O мета-тулов | `list_commands`: `server` или `servers`, `prefix`, `detail` (`names`/`brief`/`signatures`/`full`), `refresh` не чаще 5 с, `maxBytes` без умолчания, пагинация до 20 страниц, ошибка одного сервера не скрывает остальные; `describe_commands`: `missing`, первые 50 без `command_names`, схемы, вложенный путь; `invoke_command`: алиас `command`, `parameters`, `timeoutMs` 1000..600000, `maxBytes`, строгие ключи, остаток таймаута внутрь; `invoke_many`: 1..8, 4 на сервер, порядок ответа, `ok/error`, `timeout_ms`; resources/prompts: `expose` и права `resource:`/`prompt:` | Это фактический API, под который пишет агент; спека говорит только «десять тулов» | `internal/mcpserver/manager.go:585-745`; `entry.go:625-787`; `invokemany.go:20-23,60-180`; `resources.go:98-155`; `docs/en/meta-tools.md:306-450,812-884` | высокий | L |
| L11 | `search_tools` | BM25F по имени ×3, серверу ×2, описанию ×1 (`k1=1.2`, `b=0.75`), IDF по каталогу; dense cosine с порогом 0.2; RRF top-30, `k=60`; необязательный rerank; состояния `off/applied/warming/skipped/unavailable`; бюджет 10 с; `limit` 5 по умолчанию, максимум 25; пауза слоя 30 с → 5 мин; готовый вызов с плейсхолдерами; журнал запроса | Главная функция обнаружения; порядок, деградация и состояния видны клиенту | `internal/mcpserver/search.go:29-64,135-330,635-720`; `docs/en/architecture.md:344-374`; `docs/en/configuration.md:653-748` | средний | M |
| L12 | `rateLimit` и profiles | `perMinute`/`burst`/`perTool` (0 снимает), на пару (клиент, `server/tool`); клиент — fingerprint ключа, адрес открытого набора или stdio; 4096 корзин, простой 10 мин, полная карта пропускает новые пары; отказ до connect и учитывается как `throttled`; профиль `deny`/`allow`, применяется после `permissions`, только сужает; профиль выдаётся с ключом; удалённый профиль запрещает всё; каталог фильтруется | Квоты и сужение прав ключа — контроль злоупотреблений с клиентским текстом отказа | `internal/config/ratelimit.go:14-80`; `internal/config/profiles.go:1-80`; `internal/mcpserver/ratelimit.go:124-210`; `internal/mcpserver/permissions.go:32-86`; `docs/en/configuration.md:566-651` | средне-высокий | M |
| L13 | Модель сервера | `transport` выводится из `url`/`command`; `command` строкой + `args` или массивом; `cwd` абсолютный; базовый whitelist env + `envAllow`; `headers`; `tags`; `enabled`; значения `expose` валидируются; `untrusted` требует `sandbox`; дубль имени делает второй сервер нездоровым; `hint`/`aliases` с встроенными умолчаниями; изменение полей — reload или restart; soft fail на уровне сервера | Совместимость с lazy-mcp и рукописными наборами; тихая ошибка разбора — частый отказ | `internal/config/config.go:31-70,187-260,379-541,723-940,1319`; `docs/en/configuration.md:126-162` | средний | M |
| L14 | Sandbox | stdio-сервер с блоком по умолчанию идёт через bwrap; `onUnavailable` `deny`/`warn`/`allow`; `ro`/`rw`, `network none/allow`, память 2048, pids 256, timeout 30, tmp 128 MiB + `RLIMIT_FSIZE`; базовые ro-пути; тег `untrusted` без блока не стартует; провал песочницы при `deny` — отказ; проба bwrap один раз на процесс, 10 с | Граница безопасности для недоверенных серверов; неверное умолчание запускает код без изоляции | `internal/config/config.go:82-186`; `internal/sandbox/sandbox.go:21-299`; `docs/en/configuration.md:230-287`; `docs/en/troubleshooting.md:105-120` | высокий | M |
| L15 | Прогрев и простой | `prewarm: true`: первый запрос каталога прогревает остальные серверы, 3 одновременно, бюджет 60 с, только `tools/list`; `list_servers`/`invoke_command` не запускают; ошибки — строка в лог, сервер остаётся холодным; `idle_timeout` 10 мин, свип раз в минуту, занятый сервер не трогается, после закрытия всех прогрев взводится снова; stateful-сервер теряет состояние; статус `prewarm`/`search.vectors`/`servers` в `/api/state` и `status` | Меняет задержку первого вызова и состояние апстримов; оператор это настраивает | `internal/config/config.go:1097-1122`; `internal/mcpserver/warm.go:14-60`; `internal/mcpserver/entry.go:157-193`; `docs/en/configuration.md:64-124` | средний | M |
| L16 | Трассировка | `traceparent` из `_meta` принимается только валидным (version `00`, 32 hex trace-id, 16 hex parent-id, 2 hex flags (не `ff`), ненулевые id), битый молча отбрасывается; спан `mcp.tool.call` с именем тула/сервера/команды, исходом `ok/error/blocked` и источником `client`/`proxy`; `mcp.server.connect`, `mcp.reload`; id уходят вниз в `invoke_command`/`read_resource`/`get_prompt`; ключи и токены в спаны не попадают; OTLP только при `OTEL_EXPORTER_OTLP_ENDPOINT` | Наблюдаемость и приватность: какие поля уходят, а какие нет | `internal/mcpserver/trace.go:28-230`; `docs/en/architecture.md:317-342`; `docs/en/configuration.md:780-793` | низко-средний | S |
| L17 | Webhooks | События `set.crashed`, `set.restart_failed`, переход сервера в unhealthy; дедупликация по `набор/сервер` в памяти; 3 попытки, таймаут 5 с, паузы 100/300 мс; тело не содержит токена, env и команды; URL редактируется в ошибке | Операционная интеграция; потеря события и утечка секрета — реальные отказы | `internal/manager/notify.go:21-170`; `docs/en/configuration.md:529-565` | средний | S/M |
| L18 | CLI | Десять подкоманд, без подкоманды — `serve`; коды выхода `0` (help), `2` (ошибка командной строки), `1` (runtime и проблемный `doctor`/`warm`); флаги `serve`, `-addr`, `--version`; `stdio` и его stats; `auth`; `init` для `opencode`/`claude`/`codex`, stdio/remote, источники ключа; `doctor`; `warm` (ключи, `-all`, `-json`, exit 1 при сбое); `approve`; `status`/`logs` | Скрипты и пользовательские сценарии зависят от кодов и формата вывода | `cmd/mcprig/main.go:75-90,93-180`; `cmd/mcprig/init.go`; `docs/en/cli.md:8-28,493-607` | средний | M |
| L19 | Import/export | `POST /api/import` принимает `mcpServers`, возвращает `added` и `skipped` (в том числе `{file:…}`); `GET /api/export/registry` и `GET /api/export?set=`; seed только в пустой реестр (уже покрыт `registry-ports`); закрытый набор из seed получает ключ | Путь миграции из других MCP-клиентов; молча потерянная запись дорого стоит | `internal/registry/importexport.go:21-108`; `internal/manager/api.go:1008-1090`; `docs/en/panel.md:533-534` | средний | S/M |
| L20 | Установка/обновление/версии | Один бинарь с 0.8.0; каталоги состояния; systemd-юниты набора; каналы и теги образов; spec-слой версионируется с репозиторием, а не отдельно; миграции при обновлении; публикация в MCP Registry | Контракт развёртывания; ошибка здесь ломает установку, а не вызов | `docs/en/install.md:46-52,206-256`; `docs/en/upgrading.md:4-215`; `docs/en/versioning.md:39-126` | средний | M |

### Что в ledger не попало намеренно

- Внутренние константы супервизора (размер кольца логов, 5 MiB ротации,
  `Pdeathsig`, бюджет shutdown) — это деталь реализации, пока она не становится
  наблюдаемой гарантией. В `manager-lifecycle` уже есть наблюдаемое: старт,
  рестарт, стоп, health. Если добавлять — отдельным требованием «хвосты логов и
  события падения», а не описанием кишок.
- Внешний вид панели (`web/app.js`, темы, win98) — не main-спека; это приёмка
  панели (`scripts/acceptance/panel.cjs`), а не контракт поведения.
- AgentBench и `tools/` — исследовательский стенд, не продукт.

## 4. Предлагаемые main-спеки

Порядок — по риску и зависимостям. Новые спеки не должны повторять уже
покрытое: `registry-ports` (порты, реестр, seed, data dir, id), `panel-api`
(наборы, ключи, reload, 401), `manager-lifecycle` (флаги, старт/стоп/рестарт,
health), `mcp-proxy` (десять тулов, lazy, retry, слоты, policy, карантин).

### Волна 1 — клиент и безопасность (P1)

1. **`set-http`** — L. HTTP-эндпоинт набора.
   - методы и протокол (`2026-07-28`, старые версии, 405 на GET/DELETE);
   - `Host`/`Origin` и `allowedHosts`, loopback по умолчанию;
   - bearer: все активные ключи, sha256, постоянное время, 401, открытый набор;
   - тело ≤ 4 MiB; access log без auth/query;
   - `/healthz` plain `ok`; `/stats` и доказательство панели (редакция);
   - `/tool-out`: владелец, токен, 404/410, Range/HEAD, TTL;
   - маркер усечения и public base.
2. **`panel-auth`** — M. Доступ к панели.
   - четыре режима и обязательность креденшелов;
   - cookie-сессия, TTL, флаги, память;
   - лимиты входа и 429;
   - CSRF/Origin/JSON, `Origin: null`, прокси-заголовки;
   - TLS/public URL, 401 и redirect.
3. **`config-format`** — L. `servers.json` и модель сервера.
   - верхний уровень и умолчания (`prewarm`, `idle_timeout`, `requestTimeout`);
   - поля сервера, обе формы `command`, вывод `transport`, env whitelist;
   - `expose`, `skillsDir`/`skillsPriority`, `hint`/`aliases`, `enabled`;
   - soft fail, `_configError`, дубль имени; неизвестное поле: игнор на верхнем
     уровне и у сервера, ошибка в `sandbox`/`rateLimit`/`profiles`; битый
     `permissions` валит загрузку, остальные битые глобальные блоки
     отбрасываются с предупреждением;
   - валидация глобальных блоков vs серверных.
4. **`panel-control-plane`** — L. Остальной HTTP API панели.
   - серверы CRUD + probe;
   - env (без значений, рестарт затронутых, `skipped`);
   - import/export;
   - calls и stats (формы, курсоры, периоды);
   - browse (лимиты, 502, пустой каталог);
   - logs/sever logs (маскировка);
   - tools и skills approve;
   - prompt;
   - OAuth authorize/status;
   - метка ключа.
   *Если выйдет больше 10 требований — разделить на `panel-servers` и
   `panel-observability`.*

### Волна 2 — доверие и данные (P2)

5. **`secrets`** — M. Ссылки, цепочка, отказ старта, env API и перезапуск.
6. **`downstream-oauth`** — M/L. Поток, callback, хранение, refresh, панель,
   CLI.
7. **`statistics-history`** — L. Идентичность и метки, счётчики, файлы и
   сроки, очередь, журнал, `/stats`, `/api/calls`, `/api/stats`.
8. **`skills-extension`** — L. Wire-контракт, лимиты, источники и приоритет,
   `skillsDir`, карантин/копии, права, пагинация, панель.
9. **`set-policy`** — M. `rateLimit` и `profiles`: идентичность, корзины,
   отказ, сужение каталога, выдача профиля с ключом.

### Волна 3 — функции и эксплуатация (P3)

10. **`search-pipeline`** — M. Слои, веса, RRF, состояния, бюджеты, лимит,
    журнал, кэш векторов.
11. **`sandbox`** — M. Умолчания bwrap, монтирования и лимиты,
    `onUnavailable`, `untrusted`, проба.
12. **`warm-idle`** — S/M. Прогрев, вытеснение по простою, статус, `warm`.
13. **`cli-contract`** — M. Подкоманды, коды выхода, `init`, `doctor`, `warm`,
    `approve`, `status`, `logs`.

### Волна 4 — релиз и интеграции (P4)

14. **`notify`** — S. События, дедупликация, повторы, тело без секретов.
15. **`tracing`** — S. Валидация `traceparent`, спаны, атрибуты, OTLP,
    запрет секретов.
16. **`install-upgrade`** — M. Состав поставки, каталоги, юниты, каналы,
    миграции, spec-версия.

### Расширения существующих спек (не новые файлы)

- **`mcp-proxy`** — добавить: детальные I/O каталога (`detail`, `prefix`,
  `maxBytes`, `refresh`), `invoke_command` (`command`, `parameters`,
  `timeoutMs`, `maxBytes`, строгие ключи, остаток вложенному набору),
  `invoke_many` (1..8, 4 на сервер, порядок, `_meta.timeoutMs`),
  resources/prompts (`expose`, `resource:`/`prompt:`), маскировку секретов
  (`env`/`headers` ≥ 8 символов → `***`, ведущий `Bearer `).
- **`manager-lifecycle`** — при желании добавить наблюдаемое: проверка, что
  слушающий сокет принадлежит ребёнку; хвосты логов и маркер запуска; события
  `set.crashed`/`set.restart_failed`; бюджет остановки. Это S.
- **`panel-api`** — добавить `PATCH` метки ключа, профиль при выдаче, семантику
  `open`/токена в `PUT`, но основная масса маршрутов уходит в
  `panel-control-plane`, чтобы файл не разросся.

## 5. Порядок и оценка

| очередь | спеки | почему сейчас | оценка |
| --- | --- | --- | --- |
| 1 | `config-format`, `set-http`, `panel-auth`, `panel-control-plane` | Клиентский вход и безопасность; без них спеки ниже ссылаются на неописанные поля и маршруты | 4 спеки, ~2–3 недели суммарно (L+L+L+M) |
| 2 | `secrets`, `downstream-oauth`, `statistics-history`, `skills-extension`, `set-policy` | Доверительные границы и данные, которые уже используются в проде | 5 спек, ~2 недели |
| 3 | `search-pipeline`, `sandbox`, `warm-idle`, `cli-contract` | Функции с настраиваемым поведением и скриптовым контрактом | 4 спеки, ~1 неделя |
| 4 | `notify`, `tracing`, `install-upgrade` | Узкие интеграции и релизный процесс | 3 спеки, ~3–4 дня |

Практическое правило: одна спека = одна поверхность и один потребитель
(клиент набора, оператор панели, деплой). Если спека начинает описывать и
HTTP, и конфиг, и UI — делить.

## 6. Что уже покрыто и не дублируется

- Порты, диапазон, перенос, busy port, `MCPRIG_TEST_PORT_BASE` — `registry-ports`.
- `registry.json`: атомарная запись, `.bak`, `.corrupt-<unix>`, flock,
  `manager.pid`, data dir 0700, seed только в пустой реестр — `registry-ports`.
- `autostart`/`resume`/`lastState`, ожидание порта 15 с, рестарт-бюджет 5,
  SIGTERM→SIGKILL 5 с, отказ старта без ключа, `/healthz` панели —
  `manager-lifecycle`.
- Десять мета-тулов, форма ошибок, вложенные наборы, lazy/single-flight,
  retry до отправки, preflight, 4 слота, policy gate, карантин дескрипторов —
  `mcp-proxy`.
- Создание набора, id, start/stop/restart и delete, ключи (8, reload, отзыв
  последнего), reload, список серверов, 401 — `panel-api`.

## 7. Источники

- `openspec/specs/{manager-lifecycle,mcp-proxy,panel-api,registry-ports}/spec.md`.
- `codemap.md`; `internal/{mcpserver,manager,config,registry,downstream,stats,oauth,httplisten,sandbox,toolout,toollock}/codemap.md`.
- `docs/en/{architecture,configuration,meta-tools,panel,skills,cli,install,upgrading,versioning,troubleshooting}.md`.
- Код: `internal/httplisten/httplisten.go`, `internal/manager/{api,auth,secrets,notify,calls,stats,oauth,skills,tools,prompt,browse}.go`, `internal/mcpserver/{manager,entry,invokemany,search,resources,skills,skills_copy,warm,trace}.go`, `internal/{config,registry,stats,toolout,oauth,sandbox}/*.go`, `cmd/mcprig/*.go`.
