# Проверка утверждений Hermes о mcprig 0.8.0

Архив. Read-only проверка 2026-12-02, оригинал `/tmp/opencode/hermes-verify/report.md`.
Живой лог и скрипт воспроизведения — рядом:
[`.evidence.txt`](hermes-mcprig-verify-2026-12-02.evidence.txt),
[`.evidence.sh`](hermes-mcprig-verify-2026-12-02.evidence.sh).
Пути `/tmp/opencode/...` в тексте относятся к машине проверки и после уборки не существуют.

---

# Проверка утверждений Hermes о mcprig 0.8.0

Дата: 2026-12-02. Метод: read-only. Живые вызовы + код репозитория `/home/sintez/git/mcprig-agent-adoption`
(branch `feat/agent-adoption`), бинарь `~/.local/bin/mcprig` 0.8.0 (panel 9088, набор `main`:9101 — 15 серверов,
`ha`:9102 — 8 серверов). Конфиг/registry/одобрения НЕ трогались.

Воспроизводимый лог: `/tmp/opencode/hermes-verify/evidence.txt` (`bash evidence.sh`, exit 0; живой прогон по
набору `ha` дописан туда же отдельной секцией C3b).

Оговорка о коде: checkout — branch `feat/agent-adoption` (`e19cba9`), master `16a58ad`; от master рабочий
branch отличается только комментарием в `search.go` и версиями двух зависимостей, поэтому якоря общие.
**Но живой бинарь новее master**: `go version -m ~/.local/bin/mcprig` → `go-sdk v1.9.0`, и он умеет
skills (`resources/list` отдаёт `skill://…`), кода которых в master `16a58ad` нет (`grep skill://` по `.go`
пуст; skills живут в отдельном worktree). Всё, что ниже проверено live, относится к установленному
бинарю; кодовые якоря — к master. Расхождение само по себе дефект: установленный 0.8.0 нельзя
воспроизвести из master.

## Сводка

| # | Утверждение | Вердикт | Где правда |
|---|---|---|---|
| 1 | `context7/resolve-library-id` в карантине из-за смены схемы, вызов блокируется до `mcprig approve`; это задумка (tool-substitution detection) | **частично** — так было, сейчас не воспроизводится | Смена схемы и карантин — настоящие; инструмент **уже одобрен** панелью 2026-12-01T23:02:27Z (хэш `f5598f00…`), живой вызов проходит |
| 2 | `list_servers` показывает `approval:"quarantine"` у всех серверов → поле вводит в заблуждение | **верно по факту, неверно по интерпретации** | Это режим набора (TOFU-пиннинг дескрипторов), проставляется одной константой в каждую строку; сервер не «заблокирован». `unhealthy 0` в обоих наборах, при этом часть строк `state:"unloaded"` = проба не шла |
| 3 | Кириллица в `search_tools` плавает: русские запросы дают мусор/пусто, английские работают; BM25 без русского стеммера | **верно**, пример воспроизведён 1:1 | Причина точнее: нет русского стеммера + нет русских стоп-слов (предлог «на» даёт единственный мусорный хит) + англоязычный каталог. Dense/rerank выключены |
| 4 | `list_resources` через обёртку отдаёт `{}`, сырой JSON-RPC видит ресурс | **частично/локализовано** | `{}` — это ответ **мета-тула** `list_resources`, когда ни один сервер не экспортирует ресурсы (в конфиге нет `expose:["resources"]`). Протокольный `resources/list` у mcprig работает и отдаёт ресурсы. Баг не в обёртке и не в потере поля |
| 5 | `rerank:"off" dense:"off"` — только BM25; нужны ключи включения | **верно про «off», неверно про «только BM25 по замыслу»** | Оба слоя реализованы и рабочие, выключены отсутствием блока `search` у набора. Ключи: `embeddings_endpoint/model`, `rerank_endpoint/model/key`, `vector_cache` |

## 1. Карантин context7 — исторически верно, сейчас снят

**Живое состояние (evidence C1a):**
```
{"hash": "f5598f00319cd5b883dfecbecc2a20149629513f00e51d7e98377368c04487af",
 "approvedAt": "2026-12-01T23:02:27Z", "approvedBy": "panel"}
NO_SEEN            ← observe() не записал расхождения
```
**Живой вызов проходит (C1b):** `invoke_command context7/resolve-library-id` → `RESULT=OK`,
вернулся реальный ответ Context7 (`serverInfo 4.9.2`, список библиотек React). Не `isError`.

**Причина смены схемы — настоящая:** сейчас у инструмента обязательны **два** параметра
(`required: ["query","libraryName"]`, props `query`,`libraryName`; проверено на живом апстриме
`https://mcp.context7.com/mcp`). Старый одобренный дескриптор Hermes (`36c96aa4…`) — это, по всей
видимости, версия без `query`: при вызове без него mcprig сам отвечает
`параметры неполные: у context7/resolve-library-id нет обязательных query`.

**Задумка, да.** `docs/en/meta-tools.md:404-425` «Descriptor quarantine»: хэш sha256 по
`name/description/inputSchema/outputSchema/annotations`, первое появление одобряется само
(`approvedBy:"auto"`), смена дескриптора отклоняется до `mcprig approve --set main server/tool`.
Код: `internal/mcpserver/quarantine.go:21-70` (`observe`), `:78-106` (`quarantine`),
`internal/toollock/toollock.go:161-182` (`Hash`). Это ровно tool-substitution detection, не баг.
Форма команды из сообщения об отказе существует: `mcprig approve -set main <server/tool>`
(`-set`, `-all`, `-panel`, `-password`; проверено `mcprig approve --help`, exit 0).

**Хронология:** набор main перезапущен 02:01:53 (journal), одобрение панелью — 23:02:27Z = 02:02:27
локально, т.е. через ~35 с после рестарта. Вывод: Hermes видел реальный карантин, но его сняли
до нашей проверки. Повторяемость: context7 — remote с частыми релизами, после каждого изменения
дескриптора `resolve-library-id`/`query-docs` будут падать до одобрения.

Оговорка о методе: независимый пересчёт хэша из живого дескриптора Context7 (Python-реплика
`json.Marshal`-канонизации) не сошёлся ни с одним из хэшей (`f5598f…`, `0a3198e5…`) — канонизация
в проде, видимо, отличается снимком дескриптора. Вывод «одобрено и работает» опирается не на этот
пересчёт, а на отсутствие `seen` + успешный вызов + `changed:false` в `list_commands`.

## 2. `approval:"quarantine"` у всех — это режим набора, поле читается как статус

**Факт (C2):** `servers 15 approval_values ['quarantine'] unhealthy []`; ha: `8 ['quarantine']`, все
8 строк `unknown:true state:"unloaded"` — проба не запускалась, `healthy:true` здесь значит «не больной»
(`manager.go:931-932`).[^c2b] В main на момент проверки 3 из 15 тоже были `unloaded` (socraticode, tavily-mcp,
raven); «healthy» не равно «проверен». Ни один сервер не заблокирован: context7 вызывается,
`list_commands gitea` → 48 инструментов, serena `initial_instructions` отвечает.

[^c2b]: Сверка с логом (`.evidence.txt`, секция C2b): в наборе `ha` все 8 строк — `healthy=True unknown=True state=unloaded`; это не противоречит `unhealthy []` из сводки, но и не означает, что серверы проверены — расхождение только в чтении поля «healthy».

**Код:** поле — константа режима, а не состояние сервера.
- `internal/mcpserver/manager.go:947-948` — `Approval string \`json:"approval,omitempty"\``, комментарий
  «набор сверяет дескрипторы с одобренными»;
- `manager.go:1011` — `Approval: approvalMode(m.LockPath)` внутри цикла по серверам;
- `manager.go:1037-1043` — `func approvalMode(lockPath string) string { if lockPath == "" {return ""}; return "quarantine" }`.
`LockPath` — один на набор (`manager.go:117-119`), поэтому значение **обязано** быть одинаковым у всех
строк. Это не default-deny/allowlist, а TOFU-пиннинг: первое появление одобряется, наказывается
только **изменение** дескриптора (`quarantine.go:44-47,78-106`).
Документация это и говорит (`docs/en/meta-tools.md:73`), но строковое значение `"quarantine"` в каждой
строке читается как «сервер в карантине». Панель поле не использует (`grep approval web/` — только
тексты UI, ни один JS не читает `x.approval`); Hermes-обёртка его читает — на этом и построено
заблуждение; остальные клиенты не проверялись.

**Решение (mcprig, UX, P2):** вынести режим на верхний уровень ответа
(`{"approval":"quarantine","servers":[…]}`) и убрать из строк; в строке оставить только
действие-сигнал — число/флаг изменившихся инструментов (данные уже есть: `changedTools`,
`quarantine.go:139-150`, `list_commands` метит `changed`). Ломающая цена невелика (панель не читает,
но обёртки — читают, и их надо предупредить): тест `TestListServersShowsRouteToolsApproval`
(`manager_test.go:1174-1201`) и `docs/{en,ru}/meta-tools.md:73` правятся вместе. Альтернатива без
ломки JSON — оставить `approval` и добавить `"approvalScope":"set"`; хуже, потому что проблема в самом
месте поля.

## 3. Кириллица в `search_tools` — подтверждено на живом наборе `ha` (там ticktick/commafeed)

Hermes тестировал набор `ha` (`siyuan, ticktick, qbittorrent, commafeed-mcp, arr-*`) — его примеры
воспроизводятся там буквально (числа — `score_raw`; видимый `score` нормирован RRF, напр. 0.016393):

```
задачи на сегодня  -> n=1  top=[('commafeed-mcp/tag', 6.568)]
трекер задач       -> n=0  no_match=True
my tasks today     -> n=4  top=[('ticktick/get_tasks_due_today',35.424), …]
task tracker       -> n=4  top=[('qbittorrent/torrent_trackers_edit',20.43), ('ticktick/…')]
```
На `main` (каталог почти без русского) те же запросы дают `n=0 no_match=True`; «прочитать pdf» даёт хит
только за счёт латинского токена `pdf`.

**Корень — точнее, чем «BM25-ограничение».** Токенайзер кириллицу **не выбрасывает**
(`internal/mcpserver/search.go:1203-1221`: `strings.FieldsFunc(..., unicode.IsLetter||IsDigit)`), но:
1. **Стеммер только английский** — `search.go:1230-1244`, суффиксы `ies/ing/ed/es/s`, и в комментарии
   прямо: «Только английские окончания: русский стеммер не реализован» (`search.go:1227-1229`).
   Отсюда «новости» ≠ «новостей» (проверено: `новости` → 0, `статьи` → 2, `прочитанные` → 1 —
   когда слово совпало с русской фразой в описании, поиск работает).
2. **Стоп-слова только английские** — `search.go:1193-1199`. Предлог «на» (2 руны, проходит фильтр
   длины) не отбрасывается и цепляет русские описания commafeed: запрос `на` даёт **тот же самый**
   мусорный хит `commafeed-mcp/tag 6.568`. Это и есть механика «1 нерелевантный результат».
3. **Каталог англоязычный**: у ticktick описания английские, поэтому «задачи»/«задача» не находят
   ничего; русская синонимия без dense/алиасов не работает. Транслитерации в коде нет
   (`grep translit|snowball|lemmatiz` — 0).
Dense/rerank живые ответы помечают `rerank:"off" dense:"off"` (C3), блок `search` в `servers.json`
`null` (C5). Ограничение уже зафиксировано в проекте с измерениями: `docs/ru/agentbench-arms.md:316-320`
— «русский запрос даёт 0 % Hit@1 и на eval, и на holdout… русского стеммера `112d8d0` не добавил».
Там же ссылки `search.go:983-1020` устарели (код сдвинулся) — это отдельный дрейф документации.

## 4. `list_resources` → `{}` — это мета-тул без `expose`, а не потеря поля

Локализация по live (C4):
```
resources/list (протокол)        -> {"ttlMs":0,"resources":[{"uri":"skill://mcprig/mcprig-usage/SKILL.md", …}]}
tools/call list_resources {}     -> "{}"
tools/call list_resources serena -> isError, "serena: сервер не отдаёт ресурсы, … добавьте \"resources\" в expose"
servers.json: with_expose []
```
- Протокольного `resources/list` mcprig **не теряет**: отдаёт `resources` (свои skill-ресурсы), capability
  `resources:{}` объявлена в `initialize`. Тип SDK `ListResourcesResult.Resources` — `json:"resources"` без
  `omitempty`. Оговорка: этот skill-ресурс есть только в установленном бинаре (go-sdk v1.9.0 + skills
  worktree), в master `16a58ad` кода skills нет; протокольная часть опирается на live-лог, не на checkout.
- `list_resources` — **мета-тул** (`internal/mcpserver/resources.go:99-110`), агрегирует ресурсы
  нижестоящих серверов, и только тех, у кого в конфиге есть `expose:["resources"]`
  (`resources.go:18-46,178-200`; `docs/en/configuration.md:139`). В живом `servers.json` `expose` нет
  ни у одного из 15 → карта пустая → `jsonResult` печатает `{}`.
- Поэтому «сырой JSON-RPC видит ресурс» и «обёртка видит `{}`» — про **разные** вещи: протокол отдаёт
  skill-ресурс mcprig, мета-тул отдаёт ресурсы апстримов, которых никто не экспортировал. Обёртка
  Hermes ничего не теряет.

**Решение:** (а) Hermes-обёртке — читать `resources/list` (протокол) или передавать `server` и показывать
ошибку как есть; (б) mcprig (P3, UX) — при пустом наборе возвращать не голый `{}`, а `{"note":"ни один
сервер не экспортирует ресурсы; добавьте \"resources\" в expose"}` по образцу уже существующего текста
ошибки; (в) если ресурсы апстримов действительно нужны — owner-action: добавить `expose:["resources"]`
в конфиг нужного сервера (только по слову владельца).

## 5. Dense/rerank — реализованы, выключены отсутствием `search`

`internal/config/config.go:819-834`:
```go
type Search struct {
    EmbeddingsEndpoint string `json:"embeddings_endpoint,omitempty"`
    EmbeddingsModel    string `json:"embeddings_model,omitempty"`
    RerankEndpoint     string `json:"rerank_endpoint,omitempty"`
    RerankModel        string `json:"rerank_model,omitempty"`
    RerankKey          string `json:"rerank_key,omitempty"`
    VectorCache        string `json:"vector_cache,omitempty"`
}
```
Один блок на набор, без «глобального search»: registry → `BuildSetConfig` (`internal/manager/setconfig.go:63-65,112`)
→ `servers.json` → `config.Load`. Живой `servers.json` main: `search=null` (C5) → `dense:off`, `rerank:off`.

Что включает (`docs/en/configuration.md:510-535`; код `internal/mcpserver/search.go`):
- **dense**: `embeddings_endpoint` (OpenAI-совместимый base, запрос `POST {endpoint}/embeddings`,
  тело `{"model","input":[…]}`) + `embeddings_model`. Без обоих — off (`search.go:246`).
  Cosine≥0.2, топ-30, слияние с BM25 через RRF k=60 (`search.go:245-258,368-409`), прогрев батчами по 64
  с окном 8 с/батч (≤5 мин), повтор на 429/5xx, пауза 30 с→5 мин при отказе.
- **rerank**: `rerank_model` (+ `rerank_key`); endpoint по умолчанию
  `https://openrouter.ai/api/alpha/decisions` — это **не** `/v1/rerank`, а «deciding model» с телом
  `{"model","state","questions":{"pick":…}}` (`search.go:821-909`). Поднимает один выбранный хит на первое
  место, т.е. **не спасает** запрос, у которого BM25+dense дали пусто.
- `vector_cache` — каталог для `vectors-<fp16>.gob` (`internal/mcpserver/vectorcache.go:33-36`), иначе
  каждый рестарт пересчитывает всё.
Env-подстановки `${VAR}` для этих полей нет (только `transport.authToken` и поля серверов), ключ хранится
буквально и маскируется панелью как `***`.

**Конфигурация для русского качества (предложение, НЕ применять):**
```json
"search": {
  "embeddings_endpoint": "https://polza.ai/api/v1",
  "embeddings_model": "<multilingual-embed>",
  "vector_cache": "/home/sintez/.local/state/mcprig/sets/main/vectors"
}
```
- Эндпоинт уже используется socraticode (`EMBEDDING_PROVIDER=litellm`, `LITELLM_URL=https://polza.ai/api/v1`,
  `LITELLM_API_KEY` из `~/.config/mcprig/env`), так что новая инфраструктура не нужна.
- Модель — обязательно **многоязычная** (bge-m3 / multilingual-e5-large / проверить `perplexity/pplx-embed-*`
  на русском): документы эмбеддятся как `name + server + description` (`search.go:575-577`), запрос — сырой
  (`:672`); только тогда русский запрос дотягивается до английского ticktick.
- Rerank **не включать** первым: это внешний вызов, а при мёртвом эндпоинте — 8–16 с ожидания
  (`search.go:113-115`), и работает он только внутри уже найденного пула.

## Приоритеты и владельцы

| P | Что | Кто | Обоснование |
|---|---|---|---|
| P1 | Русские стоп-слова + лёгкий русский стеммер в BM25 (суффиксы, ё→е), тесты на «задачи/задача», «новости/новостей», «на» | mcprig (код, ~60 строк) | дешёво, детерминированно, без сети; убирает мусор от предлогов и несогласованные словоформы |
| P1 | Русские `aliases` в конфиге набора для ключевых серверов (ticktick «задачи/трекер», commafeed «новости/лента», xerj «документы/поиск»), поле уже есть — `config.go:50-54`, `docs/en/configuration.md:127` | owner-action (конфиг) | ноль кода, сразу маршрутизирует русские запросы на нужный сервер |
| P2 | Многоязычный dense-слой через уже существующий LiteLLM-эндпоинт + `vector_cache` | owner-action (конфиг) + mcprig не меняется | настоящая семантика для «трекер задач» → ticktick; нужен эмбеддинг-эндпоинт и модель |
| P2 | `approval` вынести на верхний уровень ответа `list_servers`, в строке — только изменившиеся инструменты | mcprig (UX, P2) | поле читается как статус; данные для сигнала уже есть |
| P3 | `list_resources` без `expose` — вернуть пояснение вместо `{}`; обёртке Hermes читать `resources/list` | mcprig + Hermes-обёртка | локализация выше: потери поля нет |
| P3 | Карантин remote-серверов с частыми релизами: баннер в панели «N изменённых инструментов», либо осознанная политика авто-одобрения `readOnlyHint` | mcprig/owner | context7 будет менять схему снова; сейчас лечение — ручной `approve` |

## Что НЕ делалось (HOLD соблюдён)
- ни одного `mcprig approve`, ни правки `~/.config/mcprig/*`, `registry.json`, `servers.json`, `tools.lock.json`;
- правки в репозитории не вносились; всё — чтение и живые read-only вызовы.
