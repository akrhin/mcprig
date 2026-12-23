Internal stand notes, RU only — not a product page.

# Стенд на настоящих MCP-серверах

Фикстура `cmd/testmcp` проверяет протокол, но не поведение: холодный `npx`,
LSP серены, индексация socraticode и поисковые индексы xerj ведут себя иначе.
Стенд поднимает панель и открытый набор с этими тремя серверами.

```bash
bash scripts/dev-real-set.sh          # панель и открытый набор на первых свободных портах 9300–9339 / 9340–9379
bash scripts/dev-real-set.sh stop
```

Данные стенд кладёт во временный каталог `mktemp -d` (`mcprig-dev-real.XXXXXX`,
`0700`), а путь к нему — в `$XDG_STATE_HOME/mcprig/dev-real-set.path`; прод-порты
`9088`/`9101`/`9102` запрещены. `stop` проверяет, что PID из `panel.pid` — это
бинарник стенда (`/proc/<pid>/exe` или `ps`), и только тогда гасит процесс.
Регрессия скрипта — `scripts/tests/dev-real-set-test.sh` (в `gate.sh` пока не
включён).

Серверы в наборе:

| имя | тип | что проверяет |
| --- | --- | --- |
| `serena` | HTTP, `http://127.0.0.1:8899/mcp` | настоящий LSP: `activate_project`, `find_symbol`, символы в реальном репозитории |
| `socraticode` | stdio, `npx -y socraticode@1.16.1` | холодный старт npx, долгая индексация, продолжение работы после таймаута вызова |
| `xerj` | stdio, `~/.local/bin/xerj mcp` | локальный бинарь, 22 инструмента, поиск по индексам |

Вызовы идут через прокси, а не напрямую (подставьте порт набора, который
напечатал скрипт; ниже для примера 9340):

```bash
curl -s -XPOST http://127.0.0.1:${SET_PORT:-9340}/mcp \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"invoke_command","arguments":{"server":"serena","command_name":"find_symbol","parameters":{"name_path_pattern":"Connect","relative_path":"internal/downstream/connect.go"}}}}'
```

## Что стенд уже показал

- **Health-проба в 5 с врёт.** `serena`, `socraticode` и `xerj` при первом опросе
  получили `context deadline exceeded`, хотя все три работают: `serena`
  активировала проект с Go-LSP, `xerj` отдал 22 инструмента.
- **Долгий вызов обрывается, работа продолжается.** `socraticode.codebase_index`
  вернул `Error: таймаут вызова 120000 мс`, а через четыре минуты
  `codebase_status` показал `Full index in progress … Downloading Ollama Docker
  image`. Клиент видит ошибку и не знает, что ждать результат.
- **Первый вызов платит за холодный старт.** `npx -y socraticode@1.16.1`
  поднимается десятки секунд внутри запроса вызывающего.

## Стенды скиллов

Скиллы (`experimental.mcp_skills`) проверяются отдельно от набора: протокол —
сырым JSON-RPC по stdio, живая загрузка — через изолированный `opencode serve`.

| скрипт | что проверяет |
| --- | --- |
| `scripts/skills-protocol-test.py` | discover → list → get → read, размер и sha256 каждого файла против манифеста; набор не нужен (`{"servers":[]}`) |
| `scripts/skills-live-test.py` | opencode с `experimental.mcp_skills` видит и читает `mcprig-usage` через набор |
| `scripts/skills-aggregator-live-test.py` | два даунстрима с одинаковым именем скилла дают в opencode уникальные `mcprig:sk-a.shared` и `mcprig:sk-b.shared` |

```bash
python3 scripts/skills-protocol-test.py --binary ./mcprig --config /tmp/empty.json
python3 scripts/skills-live-test.py --base http://127.0.0.1:4099 --dir /tmp/work
python3 scripts/skills-aggregator-live-test.py --base http://127.0.0.1:4099 --dir /tmp/work \
    --skills sk-a=/tmp/live-a --skills sk-b=/tmp/live-b
```

## Ограничения стенда

- Набор открытый (без ключа) — так проще дергать руками; `GET /stats`
  у открытого набора отдаётся анонимно в редакции: без меток клиентов и текстов
  ошибок, но со счётчиками и латентностями, поэтому они видны в панели.
- `serena` держит один активный проект на процесс: параллельная работа другого
  агента перебьёт `activate_project`.
- Индексация socraticode тянет Docker-образ Ollama при первом запуске; без сети
  она не завершится.
