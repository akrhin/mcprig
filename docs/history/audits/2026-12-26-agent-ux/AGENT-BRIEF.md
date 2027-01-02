# Задание исправляющему агенту: аудит UX агента и кода mcprig (2026-12-26)

> **Это входной файл для агента, который будет чинить.** Здесь — порядок фаз без пересечения файлов, точные места в коде, готовые формы патчей, существующие тесты-пины, которые нельзя молча сломать, новые регрессионные тесты и ворота.
> Полный отчёт с живыми примерами и оценкой удобства — в `REPORT.md` (рядом), интерактивная версия — `report.html` (открыть в браузере), машинные карточки — `findings.json`, журнал вызовов — `agent-mcp-calls.jsonl`, сырые доказательства — `evidence/`.

---

## 0. База, рамки и обязательные правила репозитория

1. **Коммит-эталон кода:** `13a0b27b6b57ddc53e80c9063c7723b164e93f02` (`dev`, живой бинарь на хосте `0.10.0-dev.13a0b27`). Все номера строк ниже даны по этому коммиту. Локальный `master` (`7fb7b0b`, тег `v0.10.0`) старше — на нём нет части фиксов F1–F5, поэтому **работать только от актуального `dev`**.
2. **Ветка задачи:** от `dev` (`origin/dev` / `gh/dev` — проверить `git rev-parse origin/dev gh/dev` в начале), PR в `dev` (правила `AGENTS.md`: `master` — только из `dev`). Рекомендуемый способ изоляции — worktree через OpenChamber.
   - **Где лежит этот отчёт:** каталог `docs/history/audits/2026-12-26-agent-ux/` создан в основном рабочем дереве `/home/sintez/git/mcprig` и на момент передачи **не закоммичен** (по конвенции ADR 0017 внешние отчёты аудита в git ранее не входили).
   - Если исправляющий агент работает в **другом worktree**, абсолютный путь к материалам остаётся доступен: `/home/sintez/git/mcprig/docs/history/audits/2026-12-26-agent-ux/`. Читай его по абсолютному пути. Копировать эту папку в свой PR **не нужно** (процессные артефакты аудита не являются частью пользовательского релиза; решение о коммите/удалении папки принимает владелец или оркестратор после приёмки). `docs/history/*` освобождён от проверок сирот, паритета языков и личных путей в `scripts/docs-check.sh` (строки 73, 85, 90).
3. **Обязательно прочитать до кода:**
   - `AGENTS.md` репозитория (ворота, `-p 1` для тестов пакетов `manager` и `e2e`, запрет `--no-verify`, правила доков и `CHANGELOG`).
   - `docs/decisions/0017-agent-defects-fixes.md` — там закреплены контракты прошлого аудита (`fixed-by-test` / `agent-proposed`). Мы их учли ниже и пометили, где решение требует ADR, а где чинится без смены контракта.
   - `codemap.md` и `internal/mcpserver/codemap.md` — и обновить их, если сдвинулись указанные в них `file:line` (после правок выполнить `node scripts/codemap.mjs update`).
4. **Non-goals (не делать):**
   - **Не править код чужих MCP-серверов** (`serena`, `socraticode`, `xerj`, `code-review-graph`, `samwaf`) и их внешние репозитории. Находки по ним (F-11…F-15) закрываются в mcprig только скиллом/описаниями, а у владельца — внешними решениями.
   - **Не ослаблять** карантин, проверки политик (`gate`, `blockedResult`), маскировку секретов (`config.ScrubSecrets`, `redact.Structured`) и Bearer-защиту `/tool-out`. Каждый новый путь записи в лог или в ответ **обязан** прогонять текст через `config.ScrubSecrets`.
   - **Не включать `expose`** на `resources`/`prompts` — на наборе `main` он выключен осознанно владельцем (F-15 — просто факт конфигурации, не дефект кода).
   - **Не трогать `tools.lock.json` и одобрения набора из shell** при тестах. Тесты, которым нужен карантин, используют `LockPath` во временном `t.TempDir()` (как в `errorscrub_review_test.go`).
5. **Каждое изменение поведения/описания — с документами:**
   - если меняется `inputSchema`/описание мета-инструментов или поведение вызова — синхронно править `docs/en/` и `docs/ru/` (заголовки 1:1, объём в пределах ±5% по `wc -m`);
   - заметное пользователю изменение или багфикс → строка в `## [Unreleased]` `CHANGELOG.md` (и в `CHANGELOG.ru.md`, если в репо ведётся зеркало этого раздела — файл `CHANGELOG.ru.md` существует, проверить соседние записи `[Unreleased]`);
   - `bash scripts/docs-check.sh` должен быть зелёным.
6. **Ворота (команды):**
   - Точечные во время фазы: `go test ./internal/mcpserver -run '<имена тестов>' -race -count=1 -timeout 10m`
   - Пакетные (с `-p 1` из-за общих портов 9200–9299): `go test ./internal/mcpserver ./internal/manager ./internal/toolout ./internal/stats -race -count=1 -p 1 -timeout 20m`
   - Итоговая ворота репозитория перед PR: `bash scripts/gate.sh` (гоняется исправляющим агентом самим, не по отчёту субагента; в PR указать команду, код возврата и строку результата).

---

## 1. Общая сводка находок и куда что распределяется

Всего в пакете **22 карточки**: **7 высоких**, **9 средних**, **4 низких**, **2 подтверждённых плюса** (оценка UX агента — **2,7 / 5**, рубрика из 6 осей — в `REPORT.md` раздел 0 и в `findings.json`).

| ID | Уровень | Что | Фаза / кто закрывает |
|---|---|---|---|
| **F-01** | HIGH | `timeoutMs`/`requestTimeout` не действуют на чтение каталога в `toolForCall`/`nestedTool`; `raw.ms` занижен (6 101 мс по факту → 50 мс в логе) | **Фаза 1** (mcprig, `entry.go`, `nested.go`) |
| **F-03** | HIGH | Локальные отказы (strictArgs, preflight, карантин, политика, rate-limit, unknown tool/server, ожидание слота) не пишутся в `raw` и не считаются ошибками в панели | **Фаза 1** (`entry.go`, тот же пакет, чтобы не пересекаться с F-01) |
| **F-04** | HIGH | `preflight.go:80` ранний `return nil` делает мёртвой ветку `unknownParamNames`/`unknownKeysLine` (`:125–129`) — противоречит собственному doc-комментарию и `manager.go:788` | **Фаза 2** (mcprig, `preflight.go`; базовая часть без смены контракта + опция на опечатки по решению владельца) |
| **F-02** | HIGH | Дефолтное усечение `maxBytes` 32 КиБ ломает JSON Serena `{result:"<json>"}` в текстовый срез: `envelope.data=null` или битая строка | **Фаза 2** (`toolout.go`, общий путь `invoke_command`/`invoke_many`) |
| **F-05** | HIGH | 5 разных форматов ошибки в Code Mode; `strictArgs` с `envelope:true` возвращает plain text | **Фаза 5** — **вариант А** (только описание и встроенный скилл, без смены контракта ADR 0017). **Вариант Б** — только по явному решению владельца с новым ADR |
| **F-06** | MED | Разнобой форм 10 мета-инструментов, противоречие в описании `detail`, `brief` обрезает слова без многоточия, `signatures` без необязательных ключей, описания ~33,6 КБ | **Фаза 5** (текстовые части в `manager.go`/`schema.go`); изменение голого массива `list_commands` на объект — **не делать** без отдельного решения (это ломающая смена контракта) |
| **F-07** | MED | Холодный `search_tools` 12,95 с (пустой кэш после idle + синхронный `wg.Wait()`), BM25 пересчитывается на каждый запрос → при 50 потоках p95 = 3,9 с | **Фаза 3** (`search.go`, `unloadIfIdle` в `entry.go` — после мержа Фазы 1!) |
| **F-08** | MED | Война `mcprig-warm.timer` (10m) и `idle_timeout` (10m): `beginProbe` не двигает `lastUsed`, RAM cgroup растёт до 1,9 ГБ; `last_error` недельной давности рядом с `healthy:null` | **Фаза 3** (кодовые части: поле/`state` в `list_servers` по усмотрению и `unloadIfIdle`; systemd-таймер хоста и hot-список — отдельное решение владельца, не молча менять таймеры) |
| **F-09** | MED | `search_tools` на BM25 путает RU/широкие запросы; `read_only:true` прячет `socraticode` и `xerj` (по правилу 0017 «нет readOnlyHint → не read-only») | Смягчение синонимами intent-слов — **Фаза 3** (осторожно, не переучить BM25 хаками); `read_only` — **контракт 0017, менять только с решением владельца**. В скилл сейчас: советовать `server:` |
| **F-10** | LOW | Маркер усечения и ошибки на русском внутри английских API; `local_path` и URL дампа только в тексте маркера; URL берёт внешний хост | **Фаза 2** (добавить структурный ключ с путём/байтами в `_meta` — аддитивно, не удаляя старый маркер: его парсят существующие тесты) |
| **F-16** | MED | Статус карантина невидим в `search_tools`/`list_commands`/`describe_commands` (4 тула playwright заблокированы с 25.12, агент узнаёт при вызове); в ошибке агенту даётся готовая команда `mcprig approve` | **Фаза 5** (`search.go`/`schema.go`/`quarantine.go` — аддитивное поле `omitempty` только при блоке, чтобы не сдвигать обычные ответы) |
| **P-01** | MED | Панель: `b.sweep()` зовётся только из `browse.open` — старые browse-сессии живут вечно | **Фаза 4** (`internal/manager`, независимый пакет) |
| **P-02** | MED | Панель: `browse.go` и `probe.go` игнорируют `NextCursor` → ложный 403 на инструментах со 2-й страницы | **Фаза 4** (`internal/manager/browse.go`, `probe.go`) |
| **P-03** | LOW | `skillreload.go:84` теряет `ReloadOutcome`; `runtime.go` держит старый `nonce` через рестарт; `toolout/toolout.go` глотает ошибку `ReadDir` каталога `sets/` | **Фаза 4** (+ удаление `CallbackURL` из той же области — тоже Фаза 4) |
| **F-11…F-15** | Разное | Внешние серверы (CRG, socraticode, serena, xerj) и выключенный `expose` | **Не править чужие серверы.** Результат — правила во встроенном скилле `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` (**Фаза 5**) + скиллы хоста по слову владельца |
| **C-01** | LOW | 3 мёртвые обёртки `LoadSkillsDir`, `CallbackURL`, `Store.Save` (0 prod-вызовов) | `LoadSkillsDir` — **Фаза 5** (`mcpserver`); `CallbackURL` (`manager` + `registry` если нет пересечений) — вынести отдельным маленьким коммитом **после** Фазы 4 |
| **C-02** | LOW | `codemap.md:38` (`runtime.go:740` вместо фактической строки `Runtime.Reload`); `docs/CURRENT-GOAL.md` про невыпущенный `0.10.0` | **Фаза 5** (`codemap.md` — сверить номер строки уже после мержа всех фаз, т.к. `runtime.go` правится в Фазе 4!). `CURRENT-GOAL.md` — только по слову владельца (это HDAE-этап владельца) |
| **C-03** | Плюс | Сильные стороны: архитектура мета-инструментов, fail-closed карантин и канонический SHA-256 `toollock.Hash`, маскировка секретов, защита от двойного side-effect в `retryableCall`, стабильность транспорта под нагрузкой | Сохранить и не сломать при фиксах |

---

## 2. План фаз без пересечения write scope

Учитывая «Оркестрацию фаз» из `AGENTS.md`: каждая фаза — отдельная сессия-оркестратор (`session.create` с `ownWork`), которая **делегирует код субагентам (`fixer`) и проверки — `validator`/`arbiter`** (сама код не пишет), получает от них команду, код возврата и отрывок лога. Модель фазы — по роли orchestrator, не назначать вручную.

- **Можно запускать параллельно (не пересекаются по файлам):**
  - **Фаза 1** (`internal/mcpserver/entry.go`, `nested.go` — F-01 + F-03)
  - **Фаза 2** (`internal/mcpserver/preflight.go`, `toolout.go`, `toolout_truncate.go` при необходимости — F-04 + F-02 + F-10) *(единственное пересечение с Фазой 1 — тест-файлы должны быть разными новыми файлами; существующие общие `_test.go` не править параллельно без нужды)*
  - **Фаза 4** (`internal/manager/*`, `internal/toolout/toolout.go` — P-01, P-02, P-03) — вообще другие пакеты!
- **Только ПОСЛЕ мержа Фазы 1 в `dev`:**
  - **Фаза 3** (F-07, часть F-08, часть F-09 — трогает `internal/mcpserver/entry.go` в `unloadIfIdle` и `search.go`).
- **Только ПОСЛЕ мержа Фаз 1–4 в `dev`:**
  - **Фаза 5** (описания в `manager.go`, встроенный скилл, карантинные тексты/поля — F-05 вариант А, F-06 текстовые части, F-16, F-11…F-15 в скилле, `LoadSkillsDir` из C-01, `codemap.md` из C-02) — правит `manager.go` и `codemap.md`, которые задевают многие, поэтому идёт последней по чистому дереву. Отдельно мелким коммитом после неё — удаление `CallbackURL` и `Store.Save` (переписав их тесты в `manager`, `registry`, `mcpserver`).

---

## 3. Детальные спецификации исправлений (с формами патчей и тестами)

### Фаза 1 — F-01 (таймаут на каталог) + F-03 (журналирование локальных отказов)

**Файлы:** `internal/mcpserver/entry.go` (`invokeCommand` строки 734–845, `invokeNested` строки 855–920, `callWithRetry` комментарий ~994–998), `internal/mcpserver/nested.go` (`nestedDescribe` ~630–645, `nestedTool` — путь чтения дескриптора). Новые тесты — **новый файл** `internal/mcpserver/invoke_budget_stats_test.go`.

#### 1A. F-01 — что сейчас в коде (проверено)
В `invokeCommand`:
- `:793`: `tool, err := m.toolForCall(ctx, e, srv, in.CommandName)` — получает **сырой `ctx` запроса**.
- `:822`: только здесь `callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs); defer cancel()`.
- Далее `callCtx` используется для слота (`slotWaitCtx(callCtx)`) и передаётся в `m.callWithRetry(callCtx, labelOf(ctx, req), e, in.CommandName, args)` (`:837`).
- В `toolForCall` (`internal/mcpserver/quarantine.go:252–263`) при `cached == nil && m.LockPath != ""` (первый вызов после простоя/обрыва/`reload`, когда карантин включён и путь lock-файла задан — на наборе под панелью это штатный путь!) выполняется `m.withSession(ctx, ...)` → `sess.ListTools(ctx)` **без дедлайна `timeoutMs` и даже без `requestTimeout`** (сырой HTTP `ctx`). Входящий HTTP-сервер тоже без `ReadTimeout`/`WriteTimeout` (`cmd/mcprig/main.go:500`).
- Во `invokeNested`: `m.nestedTool(ctx, e, rest, tool)` на ~`:878` — тоже до `callCtxFor` (~`:900`). А `nestedDescribe` (`internal/mcpserver/nested.go:637`) зовёт `m.nestedRead(ctx, e, "describe_commands", args, m.callTimeoutMs(0))` — без учёта `in.TimeoutMs` текущего вызова (`0` → берётся только `requestTimeout` набора, при `requestTimeout:0` — вообще без предела).
- Параллельный образец, где сделано правильно: `invoke_many` (`internal/mcpserver/invokemany.go:134`) создаёт `callCtx, stop := m.callCtxFor(ctx, c.TimeoutMs)` до `runManyCall`, внутри которого уже вызываются проверки/каталог и вызов.

**Патч (минимальный, без дублирования `cancel`):**
1. В `invokeCommand` **перенести строку `callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs)` с `defer cancel()`** из позиции `:822` на место **после `checkTimeoutMs(in.TimeoutMs)`** (~`:763`) — или прямо перед `m.toolForCall`. Передать `callCtx` в `toolForCall(callCtx, ...)`. Старые строки `:822–823` удалить.
   - Смысл бюджета: `timeoutMs` становится пределом на подготовку + ожидание слота + вызов — ровно как в `invoke_many`. Это надо будет отразить в описании `timeoutMs` в Фазе 5 (`manager.go` и `docs/en`+`docs/ru`).
2. Во `invokeNested` — аналогично: создать `callCtx` до `m.nestedTool`, передать `callCtx` в `nestedTool` и удалить позднее повторное объявление `callCtx`.
3. Бюджет в `nestedDescribe`: пробросить остаток контекста вместо `m.callTimeoutMs(0)` на строке `nested.go:637` (либо параметром `timeoutMs` в цепочке вызова, либо вычислить на месте из `ctx` через существующий хелпер `remainingTimeoutMs(ctx)` — его сигнатура проверена: `entry.go:1075`, `func remainingTimeoutMs(ctx context.Context) int`; учесть семантику `remainingTimeoutMs`: при остатке меньше `minCallTimeoutMs` она возвращает `0`, при этом внешний `callCtx` сам оборвёт вызов — это описано в её комментарии, передавать `ctx` в `nestedRead` тоже проверить).
4. Проверить, что внутри `withSession` / `toolsOf` нигде не подменяется `ctx` на `context.Background()`.

**Тест `TestInvokeCommandTimeoutBoundsCatalogRead` (новый):**
- Взять готовую фикстуру поднятия набора со stdio-даунстримом, которая позволяет задать задержку ответа (посмотреть хелперы в `invokemany_test.go:372` `TestInvokeManyTimeoutBoundsWholeBatch` и `:500` `TestInvokeManyTimeoutBoundsSlotWait`, а также `errorscrub_review_test.go:45` `TestQuarantineChangedDescriptorMasksSecretToolName` — там уже поднимается карантин с временным `LockPath`).
- Обязательно задать `m.LockPath` во временном файле внутри `t.TempDir()`, иначе при `LockPath == ""` `toolForCall` при пустом кэше может не идти в `tools/list` и тест даст ложнозелёный результат.
- Даунстрим: на `initialize` отвечает сразу, на `tools/list` спит `400 мс` (или `500 мс`), на `tools/call` считает обращения (`atomic.Int32`).
- Вызов `invoke_command` с `timeoutMs: 80`, `envelope: true`. Утверждения:
  1. Стенной таймаут теста вернул управление за `< 350 мс` (не 400+ мс; на CI оставить безопасный запас, например сон 700 мс и `timeoutMs: 150`, порог 550 мс — подобрать по стабильности на `-race`).
  2. Вызов инструмента в апстриме **не выполнялся** (счётчик `0`), `res.IsError == true` (либо `ok:false` конверт в `structuredContent` — проверить, что конверт `ok:false` формируется через `envelopeResult`, когда `errResult` возвращает `IsError:true`).
  3. Аналогичный подтест с `requestTimeout` набора при `timeoutMs = 0` (не передан).
  4. Подтест вложенного вызова `server/child/tool` (если инфраструктура вложенных наборов уже есть в тестах `nested*_test.go` — переиспользовать её хелпер).

#### 1B. F-03 — что сейчас в коде (проверено и уточнено по `internal/stats/stats.go`)
- Единственные места записи в статистику для инструментов: `entry.go:1008` (внутри `callWithRetry`, через `m.Stats.Record(label, e.server().Name, name, time.Since(start), recErr)`) и `entry.go:955` (вложенный путь, `recordNestedCall`).
- При этом:
  - Все ранние `return` в `invokeCommand` до строки `:837` уходят мимо `Stats.Record`: `strictArgs` (`:737`), `wantEnvelope` (`:742`), пустые ключи (`:749` и др.), `checkTimeoutMs` (`:762`), `resolveServer` (`:774`), `serverProblem` (`:785`), политика `blockedResult` (`:788`), ошибка `toolForCall` (`:795`), карантин `quarantineResult` (`:800`), `parametersOf`, `preflightError` (`:813`), `throttle` (`:817`), таймаут ожидания слота (`:831`). Аналогично во `invokeNested` и при отказах батча в `invokeMany` (`strictArgs` батча и ошибки элементов до `runManyCall` — проверить отдельно, требуется ли учёт элементов `invoke_many` отказавших preflight; в этом аудите в `raw` нашлись только фактически ушедшие вызовы).
  - **Важное уточнение (мы перепроверили `internal/stats/stats.go`):** `m.Stats.Record` (`internal/stats/stats.go:158`) **уже защищён от роста памяти**:
    - `CleanLabel` (`stats.go:59`) удаляет управляющие символы и обрезает метку до `MaxLabelBytes`;
    - map `counters` ограничена `MaxCounters`, сверх потолка пары сливаются в ключ `OtherLabel` (`stats.go:179–188`);
    - `tail` — ограниченный кольцевой буфер;
    - запись в дисковую историю идёт через **неблокирующий** канал `hist.Record` (`stats.go:224–231`, `History.Record` в `internal/stats/history.go:204`), которая пишет `rawLine{..., Err: ...}` с JSON-ключом `err` (`history.go:115–123`).
  - Поэтому заводить отдельный «безопасный» метод статистики не нужно (комментарий в `callWithRetry` `entry.go:994–996` про выдуманные имена частично устарел/неполон — обновить его, чтобы он описывал реальную логику `recordsOutcome`).
  - Дополнительно: даже внутри `callWithRetry` пропускаются вызовы, где `recordsOutcome(res, err)` вернула `false` (`entry.go:1271–1281` — `res == nil`, `err != nil` и ошибка не `startedError` либо внутри неё `*jsonrpc.Error`). Таймауты/обрывы без ответа апстрима стоит отдельно пометить в коде, но **не ломать** существующий контракт кардинальности JSON-RPC ошибок без проверки его тестов (найти тесты на `recordsOutcome` через `git grep -n recordsOutcome -- internal/mcpserver/*_test.go`).

**Форма патча (простая, без двойного учёта):**
1. Добавить маленький приватный хелпер в `entry.go` (или рядом с `recordNestedCall`):
   ```go
   // recordLocalRefusal пишет локальный отказ (вызов в апстрим не ушёл) в ту же
   // статистику и raw-журнал, что и апстримные вызовы. Память карт защищена внутри
   // Stats.Record (CleanLabel/MaxCounters/OtherLabel).
   func (m *Manager) recordLocalRefusal(ctx context.Context, req *mcp.CallToolRequest, server, tool, reason string, cause error, start time.Time) {
       if m.Stats == nil || stats.ServiceCall(ctx) {
           return
       }
       if server == "" {
           server = "-"
       }
       if tool == "" {
           tool = "-"
       }
       msg := reason + ": " + config.ScrubSecrets(cause.Error(), m.allSecrets())
       m.Stats.Record(labelOf(ctx, req), server, tool, time.Since(start), errors.New(msg))
   }
   ```
   `labelOf(ctx, req)` — существующий хелпер, реально используемый на `entry.go:837` (проверить тип `labelOf` в том же файле). `stats` и `config` уже импортированы в `entry.go` (`stats` используется на `:1008`, `config` — на `:776`). Префикс `reason + ": "` уходит в поле `err` JSON-строки `raw` — **без миграции схемы `rawLine`** и читаемо человеком и агентом.
2. Заменить прямые ранние `return errResult(err)`, `return quarantineResult(message), nil`, `return blockedResult(...), nil` в `invokeCommand` и `invokeNested` на небольшой вспомогательный метод возврата, который **сначала** пишет отказ через `recordLocalRefusal` (для `quarantineResult`/`blockedResult` передавать `errors.New(message)`), **затем** возвращает ровно ту же форму результата, что и раньше (`errResult` / `quarantineResult` / `blockedResult` — ни один пин формы не меняется!).
   - Для ветки `in.Server == ""` до `resolveServer` передавать `server = in.Server` (хелпер подставит `"-"`).
   - Для ветки `rest != ""` (`return m.invokeNested(...)`) учёт происходит **внутри** `invokeNested` (передать туда `req` — он уже туда передаётся на `:779`: `m.invokeNested(ctx, req, e, rest, in, maxBytes)`).
   - Не оборачивать внешний `defer` поверх всех вызовов: успешный вызов и апстримная ошибка уже пишутся внутри `callWithRetry`/`recordNestedCall` — второй `defer` создал бы дубли! Точечная запись только на ранних отказах исключает дубли по построению.
3. Для F-01 также: `callWithRetry` считает `start` от своего входа — оставить как есть (чистое время шага вызова), а `envelope.ms` уже считается от входа в `invokeCommand` (`entry.go:735`); для ранних отказов в `recordLocalRefusal` использовать `start` входа в `invokeCommand`, чтобы `raw.ms` совпадал с реальным временем ожидания агента. В описании Фазы 5 упомянуть, что `raw.ms` для апстримных вызовов — время шага вызова, а `envelope.ms` — полное время хендлера (или, если решено считать `raw.ms` тоже полным — перенести `start` и проверить тесты таймаутов/перцентилей; это отдельный выбор, в отчёте предлагался полный `ms`, но менять шкалу метрик `latencies` может сместить p95 в дашборде — отметить в PR как `agent-proposed`).

**Тест `TestLocalRefusalsRecordedInRawOnce` (новый):**
- Поднять `Manager` с `Stats = stats.NewRecorder("main", 64)` и `SetHistory` на временную директорию (конструктор истории найти в `internal/stats/history.go` — `git grep -n "func New" internal/stats/history.go`, дождаться сброса буфера/канала штатным методом `Close`/`Flush` в cleanup теста).
- Прогнать через MCP-клиент набора 4 сценария отказа (при `envelope:false` и `envelope:true` подпроверки, чтобы убедиться, что учёт не зависит от конверта):
  1. лишний верхний ключ (`strictArgs`);
  2. preflight с неправильным типом (`name_path_pattern: 12345` для тестового сервера со схемой `string`);
  3. карантинный отказ (фикстура изменённого дескриптора из `errorscrub_review_test.go`, с тестовым секретом в тексте `seen`/ошибки, чтобы проверить скраб);
  4. несуществующее имя инструмента при живом кэше каталога (`unknown tool`), и повтор такого отказа 50 раз со случайными длинными именами (проверить, что `raw` строк не лишился разумно, а память счётчиков не выросла бесконечно — карта ограничена `MaxCounters`).
- Утверждения:
  - в выгруженных строках `raw` появились 4 (+50) строки с `failed:true`, поле `err` начинается с ожидаемых префиксов (`strict_args: `, `preflight: `, `quarantine: `, `unknown_tool: `), секрета в файле нет;
  - успешный вызов `echo` после этого записан в `raw` **ровно 1 раз** (не продублирован внешним defer).

---

### Фаза 2 — F-04 (`preflight` unknown keys) + F-02 (усечение FastMCP-обёртки) + F-10 (`spill` полем)

**Файлы:** `internal/mcpserver/preflight.go`, `internal/mcpserver/toolout.go`, (при необходимости `toolout_truncate.go`). Новые тесты — `internal/mcpserver/preflight_unknown_test.go` и `internal/mcpserver/toolout_fastmcp_truncate_test.go`.

#### 2A. F-04 — проверенный код и безопасный фикс

Факт на `13a0b27` (`internal/mcpserver/preflight.go:61–130`):
```go
if len(missing) == 0 && len(issues) == 0 {
    return nil
}
// ... ниже формирование args (только объявленные ключи, плейсхолдеры <name>)
msg := strings.Join(parts, "; ")
if example, err := callExample(server, command, args); err == nil {
    msg += ". Вызов: " + example
}
if s := schemaObject(schema); s != nil {
    if unknown := unknownParamNames(sent, props, required); len(unknown) > 0 {
        msg += "\n" + unknownKeysLine(unknown, s)
    }
}
return errors.New(msg)
```
Сигнатуры уже есть в файле: `sent := paramsObject(params)`, `props := schemaProperties(schema)`, `schemaObject(schema) map[string]any`, `requiredNames(schema) []string`, `unknownParamNames(...)`, `unknownKeysLine(unknown, s)`. **Прямых unit-тестов на `unknownParamNames`/`unknownKeysLine` в `*_test.go` нет** (проверено grep — 0 совпадений).

**Ловушка №1 (пустой `parts`):** если вы решите отклонять вызов по неизвестным ключам, но просто уберёте `return nil` — в случае, когда `missing == 0` и `issues == 0`, `parts` пуст, и `msg` начнётся с точки: `". Вызов: {...}"`. Обязательно добавьте отдельную ветку `if len(parts) == 0 && reasonUnknown { parts = append(parts, fmt.Sprintf("неизвестные параметры у %s/%s: %s", server, command, strings.Join(unknown, ", "))) }` (или соберите сообщение до `callExample` отдельно от старого).

**Ловушка №2 (контракт):** в схемах с `additionalProperties: true` (или без него) неизвестные ключи **разрешены** протоколом JSON Schema — отклонять их все подряд значит сломать легальные вызовы (например плагины с метаданными).

**Минимальный безопасный объём (P1 базовый, не ломает pass-through):**
1. Вычислять `required := requiredNames(schema)` и `unknown := unknownParamNames(sent, props, required)` до раннего `return nil`.
2. Отклонять локально только когда:
   - `s["additionalProperties"] == false` и `len(unknown) > 0` (апстрим по своей схеме **обязан** отвергнуть такой вызов — локальный отказ экономит 16–3000 мс и даёт человеческую подсказку с именем правильного ключа); **или**
   - `len(missing) > 0 || len(issues) > 0` — в этом случае отказ и так происходит, и строчка `unknownKeysLine` наконец начинает печататься всегда, как обещает doc-комментарий и `manager.go:788`.
3. Написать первые unit-тесты в `preflight_unknown_test.go`:
   - `additionalProperties:false`, передан только неизвестный ключ (`bogusParam: 1`) при всех заполненных required → возвращается ошибка, текст содержит `неизвестные параметры`, `additionalProperties`, список допустимых имён и валидный пример `callExample` без `bogusParam` и **без ведущей точки**;
   - смешанная ошибка (отсутствует required `file` и дан лишний `bogus`) → ошибка содержит и `неполные`, и блок неизвестных ключей;
   - открытая схема (`additionalProperties` отсутствует), все required на месте, есть лишний ключ → базовый вариант пропускает (`nil`). Закрепить как текущее поведение с комментарием о провенансе.
4. **Опция 2 (на решение владельца / отдельной строкой в ADR, `human-set` или `joint`):** отклонять также очевидные опечатки в открытых схемах. Предлагаемый детерминированный предикат (маленький, без внешних зависимостей, ≤ 35 строк со своей функцией расстояния Левенштейна на рунах — не добавлять dependency ради 20 строк!):
   - `norm(s) = strings.ToLower(s)` с удалением `_` и `-`.
   - Кандидат `p` из `props` (не в `requiredSet` — без разницы, главное объявлен): если `norm(unknown) == norm(p)` и `unknown != p` (`project_path` vs `projectPath`, `projectPATH` vs `projectPath`) — это почти 100% опечатка регистра/разделителя → отклонять с подсказкой `возможно, имелся в виду %q`.
   - Для `filePath` vs `file`: расстояние Левенштейна между `norm(unknown)` и `norm(p)` ≤ 2 (при длине `norm(p)` ≥ 3) ловит `fil`/`filee`/`patht`, но **не** ловит `filePath` (разница 4 символа `Path`). Если владелец хочет ловить `filePath`→`file`, нужен явный список частых суффиксов или отдельное правило суффикса `Path` (`norm` заканчивается на `path` и основа равна `norm(p)`) — только по решению владельца, чтобы не отклонить валидный параметр `configPath` рядом с параметром `config`! Отметить этот пример контрпримера (`config` vs `configPath` — валидные разные параметры!) в тесте-предохранителе: **правило «отрезать суффикс Path» НЕЛЬЗЯ применять слепо**, если и `configPath`, и `config` отсутствуют в схеме — нет, если в схеме есть только `config`, то `configPath` может быть как опечаткой, так и легитимным параметром. Поэтому для открытых схем без `additionalProperties:false` безопаснее всего ограничиться случаем **совпадения после нормализации регистра/разделителей** (`project_path`↔`projectPath` — для `socraticode` наш главный живой фейл был именно `project_path` вместо `projectPath`!). Это ловит `project_path` с 100% точностью и ноль ложных срабатываний на `configPath`. Рекомендовать именно это правило.

#### 2B. F-02 — усечение `{result: "<json-array>"}` без потери формы и без переполнения `maxBytes`

**Файлы:** `internal/mcpserver/toolout.go` (`truncateStructuredResult` строки 129–164) и проверка взаимодействия с `toolout_truncate.go` (`truncateStructuredTree` строка 41) и `envelopeResult`.

**Что закреплено ADR 0017 (нельзя нарушить):**
- Ключи map, UUID и значения элементов не переписываются; строки **не режутся посимвольно** внутри структурного среза.
- На корне `structuredContent` (объекта) появляется `_mcprig_truncated` (`original_bytes`, `returned_items`, `total_items`, `ref`, `local_path?`), а `content[0].text` — тот же валидный компактный JSON, что и `structuredContent`.
- `envelope.truncated` становится `true` при `_mcprig_truncated` в корне `structuredContent` или `data` (`manager.go:791`).
- `invoke_command` и `invoke_many` используют общий путь и должны оставаться в паритете — тест **`TestInvokeCommandAndInvokeManyTruncateParity`** (`invoke_result_fix_test.go:654`), а также `TestEnvelopeDataParsesJSONArrays` (`:170`), `TestEnvelopeTruncatedBranchCSmallStructuredBigText` (`:135`), `TestEnvelopeDataScrubPreservesUnchangedAndTruncationMarker` (`invoke_result_data_scrub_test.go:212`), `TestTruncateStructuredStaysValidWithWindowsPath` (`audit_ci_windows_maxbytes_test.go:85`). **Прочитать эти тесты перед правкой `toolout.go`** — они точно скажут, где должны лежать `_mcprig_truncated` и `result`, чтобы не упасть на пинах.

**Что не работает сейчас:** у Serena `structuredContent = {"result": "[{...}, {...}, …]"}`. В `compact` корень — объект с одним полем `result` (строка). `truncateStructuredTree` режет массивы в дереве, а массив запакован в строку — значит массивов в дереве `0`, скелет с `_mcprig_truncated` маленький, но `fitIncremental` не находит массивов/элементов для добавления или скелет не укладывается → `ok=false` → `cutTextWithSpill` (`toolout.go:159`) с `structured=nil`, режущий JSON посередине.

**Подход (сохраняющий внешний контракт 0017 и распаковку `envelope.data`):**
1. До вызова `truncateStructuredTree(compact, ...)` проверить FastMCP-обёртку: разобрать `compact` в `map[string]json.RawMessage`, проверить `len(m) == 1`, наличие ключа `"result"`, `json.Unmarshal` в `string`, строка после `TrimSpace` начинается с `[` или `{`, и `json.Unmarshal([]byte(s), &inner)` даёт `[]any` или `map[string]any`.
2. Если обёртка распознана — уменьшать **массив/объект `inner`**, сохраняя внешний вид `{"result": "<валидный JSON-строка уменьшенного массива>"}`:
   - Выполнить структурный срез на `innerCompact` через `truncateStructuredTree` с внутренним бюджетом `innerBudget` (стартовать с оценки `maxBytes * 4 / 5` или бинарного поиска по максимальному префиксу).
   - **Критичная ловушка — раздувание при JSON-экранировании строки:** уменьшенный JSON-массив будет записан внутрь JSON-строки `result`, и все `"` и `\` внутри него станут `\"` и `\\` — внешний JSON станет **длиннее**, чем внутренний срез! Если просто подставить строку и не проверить итоговый размер, упадут тесты `maxBytes` (особенно Windows-пути).
   - Поэтому обязателен цикл подгонки (не более 4–5 итераций, детерминированный):
     ```go
     // 1. treeInner, _, ok, err := truncateStructuredTree(innerCompact, innerBudget, ref, localPath)
     // 2. Взять только структурные элементы из treeInner: положить в innerSlim укороченный результат
     //    (treeInner без внутреннего "_mcprig_truncated" или с ним — см. тесты envelope.data ниже),
     //    сериализовать innerSlim в строку sInner: bInner, _ := json.Marshal(innerSlim); sInner := string(bInner).
     // 3. Собрать внешний root:
     //    rootOut := map[string]any{"result": sInner, "_mcprig_truncated": metaHeader}
     //    где metaHeader = treeInner["_mcprig_truncated"] (поля original_bytes/ref/local_path из общего compact!).
     //    ПРИМЕЧАНИЕ: metaHeader поля ref/local_path должны ссылаться на spill ФАЙЛ (target.ref, target.localPath),
     //    а внутренний срез над innerCompact пишет ref тот же самый — либо собрать metaHeader вручную с
     //    полями и нужными счётчиками total_items / returned_items от внутреннего массива.
     // 4. finalOut, _ := json.Marshal(rootOut). Если len(finalOut) <= maxBytes — готово: вернуть
     //    cutResult(res, string(finalOut), rootOut). Иначе уменьшить innerBudget (например бинарным
     //    поиском по innerBudget в диапазоне [minSkeleton, prevBudget]) и повторить.
     ```
   - **Почему `_mcprig_truncated` на внешнем `rootOut`:** тогда `envelopeResult` видит `truncated=true` (по корню `structuredContent`), а его `data` разворачивает строку `rootOut["result"]` через JSON.parse в **чистый массив объектов** (без вложенного внутри массива лишнего служебного элемента — проверить ожидания `TestEnvelopeDataParsesJSONArrays` и `manager.go:791`: «keeps `_mcprig_truncated` inside `data`» — если тест требует наличие `_mcprig_truncated` и внутри `data`, нужно оставить `_mcprig_truncated` и внутри `result` объекта, если `inner` был объектом; для массива проверить реализацию `envelopeResult` — прочитать код `envelopeResult` до написания патча!). Это точка, где чтение `envelopeResult` и тестов важнее догадок.
   - Полный исходный ответ уже лежит в spill-файле `path` (он записан до среза через `spillOverLimit`), и существующий тест `TestInvokeCommandAndInvokeManyTruncateParity` проверит, что `invoke_many` с общим пределом даёт ту же форму.

**Новые тесты (`toolout_fastmcp_truncate_test.go`):**
1. `structuredContent = {"result": "<JSON массива из 300 объектов по ~200 символов (~60 КБ)>"}` и `maxBytes = 32768`:
   - `res.StructuredContent != nil` (структурный срез сохранён, не `nil`!);
   - `string(content[0].text)` == `json.Marshal(res.StructuredContent)` (паритет текста и структуры);
   - `len(jsonBytes) <= maxBytes` (строгий предел соблюдён с учётом экранирования);
   - распакованная строка `root["result"]` — **валидный JSON-массив**, и в каждом оставшемся элементе поля и значения (включая UUID и длинные пути) равны исходным **байт в байт** (никаких обрезанных строк);
   - присутствует `_mcprig_truncated` с `original_bytes` исходного `compact`, `returned_items < total_items`, `local_path`/`ref` spill-файла, и сам spill-файл содержит полный исходный JSON (`json.Unmarshal` проходит).
2. `envelope: true` на том же входе: `res.IsError == false` (успех), `truncated == true`, `data` — массив (или согласно контракту `envelopeResult`), `json.Valid` для `structuredContent`.
3. Обёртка `{"result": "обычный текст ошибки без JSON"}` и `{"result": "{\"a\":1}"}` — корректно различаются (не-JSON строка не пытается парситься как массив, JSON-объект тоже проходит срез).

#### 2C. F-10 — аддитивное структурное поле `spill`
- Не удалять и не менять формат текстового маркера `[обрезано: ...]` (есть пины, и `envelope.truncated` проверяет наличие маркера).
- Добавить в `res.Meta` (`mcp.Meta`, ключ `_meta` не ломает клиентов — но проверить пины тестов на `_meta`!) либо оставить как есть в `structuredContent._mcprig_truncated` (там **уже есть** `ref` и `local_path` — см. `toolout_truncate.go:144` `metaFor`!). Если в структурном срезе `_mcprig_truncated` уже содержит `local_path`, `ref` и байты — проблема F-10 уже на 80% закрыта для структурного среза после фикса 2B; для текстового среза добавлять ключ в `_meta` только аддитивно после проверки `grep -rn "_meta" internal/mcpserver/*truncate*_test.go`. Описать в Фазе 5. Не делать лишнего.

---

### Фаза 3 — F-07 (кэш BM25 и каталога), часть F-08 и F-09 *(после мержа Фазы 1, т.к. правит `entry.go`)*

**Файлы:** `internal/mcpserver/search.go`, `internal/mcpserver/entry.go` (только `unloadIfIdle` ~178–195), новые тесты `internal/mcpserver/search_bm25_cache_test.go`.

1. **Не обнулять кэш дескрипторов при выгрузке процесса:** в `unloadIfIdle` (`entry.go:178–195`, строка ~185) сейчас ставится `e.tools = nil`.
   - Убрать обнуление `e.tools` при штатной выгрузке по простою (сессия/процесс закрывается, а снимок каталога дескрипторов — дёшевая память). Проверить все места, которые проверяют `e.cachedTools() == nil` как признак «сервер не подключён» — например `list_commands` или `serverTools`: если они интерпретируют `cachedTools != nil` как «сервер жив» и перестанут подключаться для свежих схем, надо разделить понятия «кэш схем» и «живая сессия».
   - **Обязательно прочитать `serverTools` (`search.go:1516–1534`) и `cachedTools`:** если `serverTools` используется в `callTool` для проверки существования инструмента, вернуть ли кэш после `unload` — решить осознанно: для `search_tools` нужен индекс без подъёма процесса, но `notifications/tools/list_changed` по-прежнему должен инвалидировать `e.tools` (проверить обработчик `list_changed` — он сбрасывает кэш отдельно и не должен сломаться).
   - Тест: подключить сервер, закешировать каталог, форсировать `unloadIfIdle` (вызвать напрямую метод `unloadIfIdle` на тестовом `entry` с старым `lastUsed` — не ждать 10 минут!), затем вызвать `search_tools` — утверждение: `search_tools` нашёл инструмент за локальное время **и не поднял stdio-процесс** (счётчик спавнов/подключений в фикстуре = 0). Затем проверить, что после реального `list_changed` с кэшем каталога сбрасывается и после следующего `search_tools` схема обновляется.
2. **Кэш BM25-корпуса (токены документов + IDF) по отпечатку каталога:**
   - Сейчас на каждый запрос `searchIndex` считает `nameTokens`/`descTokens` для всех >1 000 инструментов (`search.go:~1187–1234`) и строит `newBM25Corpus` (`search.go:~238`). На 50 параллельных потоках это даёт p50 1,99 с / p95 3,92 с вместо десятков миллисекунд.
   - Образец уже в коде: для dense-векторов есть кэш по отпечатку (`denseFingerprint`, `search.go:~709`). Сделать по аналогии поле в `Manager` (под `sync.Mutex`/`sync.RWMutex`): `bm25Cache map[string]*cachedCorpus` (ограничить размером, например хранить последний корпус на `entry`/набор — ключом является сам fingerprint списка инструментов и параметров индексации!). В кэше хранить предвычисленные токены документов, длины документов и таблицу IDF/DF (неизменяемую после построения — тогда чтение из кэша вообще не требует удержания mutex во время скоринга!).
   - При каждом запросе считать только токены **запроса** (1 строка) и скорить по готовому корпусу. Проверить, что выдача (порядок, `score`, `score_kind`, `hits`) **неизменна** на одном и том же корпусе до и после кэширования (property-тест: прогнать 30 разных запросов с кэшем и без — совпадение списков `server/command_name` и скоров).
   - Нагрузочный бенчмарк в тесте (не `go test -bench` как обязательный CI-тест — лучше unit-тест, проверяющий, что при 50 параллельных запросах `queryTokens` документов корпуса посчитаны ровно 1 раз на fingerprint через инкрементируемый счётчик построения корпуса). Это детерминированно и не флапает от нагрузки CI!
3. **Холодный `search_tools` — не ждать все серверы бесконечно/десятки секунд:**
   - В `searchTools` (`search.go:200–238`) `wg.Wait()` ждёт `searchIndex` по всем серверам. Минимальное изменение без новых зависимостей: ограничить время ожидания сборки холодных каталогов контекстом с разумным пределом (например `min(остаток callCtx, searchIndexColdBudget)` — величину бюджета сделать константой, обсудить с владельцем, или использовать бюджет `requestTimeout`/вызова, но отдавать частичные результаты тех серверов, что успели, **не падая всем запросом**).
   - В ответ добавить опциональные поля `omitempty`: `index_complete: false` и `pending_servers: [...]` (список серверов, чьи каталоги не попали в индекс к этому моменту). Аддитивные поля не ломают парсеры, читающие `results`.
   - В `queries` журнал (`RecordQuery`) записывать `index_complete` (если структура `QueryLine` позволяет аддитивное поле — проверить тесты панели/журнала запросов).
   - **Осторожно с тестами-фикстурами:** существующие тесты `search_tools` могут ожидать, что маленький локальный стенд всегда полностью проиндексирован (`index_complete` отсутствует или `true` для готового индекса). Бюджет должен срабатывать только на реально зависших/медленных серверах.
4. **F-09 (мягкое улучшение BM25 для RU/intent без переписывания ранжирования):**
   - Помнить: `read_only` по `readOnlyHint === true` — осознанное решение `agent-proposed` из ADR 0017. **Не менять его молча** (в скилл записать рецепт `server:` и английские ключевые слова).
   - Допустимо в `search.go` на стороне запроса добавить небольшую статическую таблицу синонимов intent-слов (RU→EN и EN-вариации) для токенов запроса: например `вызывает`/`вызовы` → `callers references`, `определение`/`символ` → `definition symbol`, `кто` не расширять (стоп-слово шума), `мёртвый`/`неиспользуемый` → `unused dead unreferenced`. Протестировать, что на синтетическом корпусе из `serena/find_symbol`, `serena/find_referencing_symbols` и `trilium/get_note` запрос «поиск символа в коде» кладёт символьный инструмент выше заметок. Если синонимы вызывают сомнения в ухудшении других запросов — вынести таблицу в отдельный маленький фикс с бенчмарком на 20 контрольных запросов (золотой набор запросов из отчёта `REPORT.md` раздел 1.6).
5. **Часть F-08 (`last_error` при `unloaded`):** в `list_servers` при `state:"unloaded"` не скрывать `last_error` (контракт пары `last_error`/`last_error_at` закреплён в 0017: «успех не очищает» — **не менять это!**), но можно в скилл/описание `list_servers` в Фазе 5 явно написать «`last_error` — последняя зафиксированная ошибка и `last_error_at` её время, она сохраняется после успешной работы и не означает текущую неисправность». Расхождение таймера `mcprig-warm` и `idle_timeout` на хосте — операционное решение владельца (`OnUnitActiveSec` и hot-список серверов не менять самовольно в этом PR).

---

### Фаза 4 — Панель и дисковые артефакты (P-01, P-02, P-03) — независимый пакет `internal/manager` + `internal/toolout`

**Можно запускать параллельно с Фазами 1–2.** Не трогать `internal/mcpserver`.

#### P-02 — пагинация `NextCursor` в панели (`internal/manager/browse.go`, `probe.go`)
- Места: `browse.go:316` (`session.ListTools(ctx, nil)`), `:338` (`ListResources`), `:347` (`ListPrompts`), `:497` (`s.sess.ListTools(callCtx, nil)` в `toolForCall` панельного просмотра), `probe.go:61`.
- Образец правильного цикла уже есть в `internal/mcpserver/entry.go:1384–1401` (`listAllTools` с потолком `maxPages`). Прочитать его и сделать локальный приватный хелпер в `internal/manager` (не экспортируя из `mcpserver` — не пересекаться с другими фазами и не плодить публичный API):
  - цикл с `params.Cursor = cursor`, сбором `append(out, page.Tools...)` и проверкой пустого `NextCursor`;
  - защита от **зацикленного курсора** (`seenCursors map[string]bool` или максимум страниц `maxPages`, как в `entry.go` — при превышении потолка страниц или повторе курсора возвращать **ошибку/флаг усечения**, а не молча отдавать первые страницы как полный каталог!).
- Тест (`internal/manager/browse_pagination_test.go`): поднять локальный фейковый MCP-сервер (`httptest` streamable-http или существующий фикстурный сервер в `internal/manager` тестах — посмотреть хелперы в `internal/manager/panel_audit_test.go:383` и соседних), который на `tools/list` отдаёт страницу 1 (`tool_a`, `nextCursor: "p2"`) и страницу 2 (`tool_b`, `nextCursor: ""`).
  - В `toolForCall` панели инструмент `tool_b` со 2-й страницы должен разрешаться и не давать `errBrowseNoDescriptor`/403 (проверить точный метод вызова через browse-сессию в тесте панели).
  - Повторяющийся курсор (`nextCursor` всегда `"p1"`) завершается ошибкой за ограниченное число запросов, а не виснет.

#### P-01 — фоновая уборка browse-сессий (`internal/manager/browse.go:178–180`, `internal/manager/health.go`)
- Сейчас `b.sweep()` вызывается только в `open` (`:179`) и тестах (`panel_audit_test.go:383`), а `lookup` чистит только запрошенный `id` (`:381–387`).
- Найти фоновый тикер панели в `health.go` (там уже живёт периодическая очистка auth-сессий `auth.sessions.gc()` — посмотреть точное место) и добавить вызов `b.sweep()` (или вызов на том же тике через существующий менеджер browse — проверить, как устроена связь `health.go` с полем browse: при необходимости передать функцию очистки/колбэк или вызвать из того места, где тикер уже знает менеджер).
- Соблюдать потокобезопасность: проверить, что `sweep()` и `lookup()`/`get()` защищены одним mutex структуры `browse` и не вызывают блокирующее сетевое `Close()` под локом в течение долгого времени (посмотреть как `sweep` закрывает сессии сейчас; сохранить текущую дисциплину блокировок `s.refs`).
- Тест без ожидания 15 минут: подложить в структуру browse запись с `used = time.Now().Add(-browseTTL - time.Minute)` и `refs = 0`, вызвать штатный тик/метод очистки (не приватный `sweep` напрямую, если проверяем именно подключение к тикеру, либо тест фоновой функции цикла с инжекцией `now`) — убедиться, что запись удалена и сессия закрыта, а свежая запись (`used = now`, `refs > 0`) не тронута.

#### P-03 — три тихих проглатывания ошибок
1. `internal/manager/skillreload.go:84`: заменить `if _, err := m.rt.Reload(...); err != nil` на приём `out`:
   - проверить точные поля типа `ReloadOutcome` (`git grep -n -A12 "type ReloadOutcome struct" -- internal/manager` — в нашем аудите указаны `Error`/`RestartNeeded`, сверить сигнатуры и как `ReloadOutcome.Error` устроен: строка или `error`!).
   - при `out.Error != ""` (или непустом `err` поля — по факту типа) и/или непустом `out.RestartNeeded` после автообработки: писать `slog.Warn` и возвращать вызывающему `apiSetSkillsApprove` ошибку / `reloadError` (проверить соседние ветки ошибок в `skillreload.go` — какой HTTP-код и формат JSON там принят, не изобретать 200 с ложным успехом).
   - Тест: сценарий, где reload не подтверждён набором (уже есть тесты таймаута reload в `runtime_test.go` или рядом — найти `git grep -n "reloaded.*false\|RestartNeeded" -- internal/manager/*_test.go`) и проверить, что `apiSetSkillsApprove` не отдаёт чистый `{"approved":...}` без сигнала ошибки reload.
2. `internal/manager/runtime.go:306–307` и `:834–843` (там `startLocked`/`waitReload` — точные строки проверить в момент правки):
   - при старте нового процесса набора сбрасывать устаревший nonce (`delete(rt.nonces, set.ID)` под тем же локом `rt`, где защищена карта `nonces`), чтобы `prev.Generation` из старого `reload-status.json` не сравнивался с `Generation == 1` нового процесса.
   - ошибки `_ = os.Remove(ReloadStatusPath(...))` и `ReloadRequestPath` логировать через `slog.Warn`, кроме `errors.Is(err, os.ErrNotExist)` (не срабатывать на отсутствии файла при штатном старте).
   - Тест: сформировать в `ReloadStatusPath` временного набора файл со `nonce = X` и `generation = 5`, инициировать `startLocked` нового процесса (или шаг, который до фикса сохранял `rt.nonces[ID]`), убедиться, что запись `nonces[ID]` очищена/обновлена и ожидание подтверждения не застревает на условии `gen(1) > prev(5)`.
3. `internal/toolout/toolout.go:187–203` (`dirs()`):
   - сейчас `if entries, err := os.ReadDir(filepath.Join(base, "sets")); err == nil` молча теряет ошибку.
   - Сделать возврат/сбор ошибки (например хелпер `dirs()` оставить для `Usage` и добавить `dirsE() ([]string, error)` или вернуть ошибку в `sweepAndLog` через поле/канал — выбрать минимальное по дифу, чтобы сигнатуры, используемые в тестах, по возможности не ломались; проверить `grep -rn "\.dirs()" internal/toolout` — если `dirs()` вызывается в 3 местах, проще добавить ошибку в логгер через существующий `slog.Warn` прямо внутри `else if !errors.Is(err, os.ErrNotExist)` ветки — **это вообще 3 строки без смены сигнатуры `dirs()`!** Но чтобы `sweepAndLog` не рапортовал `Removed=0, err=nil` как чистый проход, лучше вернуть ошибку из sweep — на усмотрение исполнителя, минимум `slog.Warn` с путём и ошибкой обязателен).
   - Тест кроссплатформенный (**не** через `chmod 0000`, который не работает под root в CI и отличается на Windows): создать **обычный файл** с именем `sets` внутри базового каталога `t.TempDir()` → `os.ReadDir` по пути к файлу всегда возвращает ошибку (`ENOTDIR`/`readdirent`), независимо от ОС и root. Проверить, что очистка не падает паникой, а факт ошибки фиксируется (ошибка возвращена или сообщение в тестовом `slog` handler).

---

### Фаза 5 — Описания, встроенный скилл, видимость карантина и мёртвые обёртки *(после мержа Фаз 1–4)*

**Файлы:** `internal/mcpserver/manager.go` (описания мета-инструментов ~строки 780–825), `internal/mcpserver/schema.go` и `search.go` (поля для F-16 и правки `brief`/`signatures` — точные функции найти в `schema.go`/`manager.go` по словам `brief`, `signatures`), `internal/mcpserver/quarantine.go` (текст карантинного отказа), `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` (встроенный скилл, вшивается в бинарник через `//go:embed all:skilldata` в `skills.go:58`), `internal/mcpserver/skills.go` + тесты `LoadSkillsDir`, `codemap.md` (сверить номера строк по итоговому дереву!).

**Проверка пинов на описания до правки `manager.go`:** описания мета-инструментов проверяются тестами (`git grep -n "Preflight checks\|full (default\|unknown keys are listed\|mcprig approve" 13a0b27 -- internal/` и `docs-check`/version-pins — прогнать `grep` без `13a0b27` уже в рабочей ветке!). Все правки описаний должны идти **одним согласованным коммитом вместе с обновлением тестов и `docs/en/` + `docs/ru/`** и строкой в `CHANGELOG.md`.

1. **F-05 (вариант А — рекомендуемый, не ломает ADR 0017):**
   - В начало описания `invoke_command` (`manager.go:788` и далее, английский текст!) добавить короткий блок (не длинный абзац) с 3 формами `catch` в Code Mode и готовым сниппетом обработки:
     - upstream/политика/карантин/preflight при `envelope:true` кидают в Code Mode с `e.message` = JSON конверта (`ok:false`, поле `error`);
     - `strictArgs`/небулев `envelope` и локальная схемная валидация моста кидают обычную строку (не JSON);
     - усечение: проверять `truncated`/`_mcprig_truncated` и при text-cut читать spill-файл (`local_path` в `_mcprig_truncated` или файл из маркера), не парсить обрезанный текст.
   - Синхронно встроить этот короткий блок и правила Playbook из раздела ниже в `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` (сейчас он целиком на английском и ~6 979 символов — дописывать лаконично на английском, чтобы не раздувать ещё сильнее).
   - **Вариант Б** (обёртывание `strictArgs` в `ok:false` конверт при валидном `envelope:true`) — делать **только при наличии явного решения владельца в задании**: тогда написать новый `docs/decisions/00NN-*.md`, меняющий соответствующий пункт 0017 (`human-set`), обновить `TestInvokeCommandEnvelopePreDeferErrorsStayPlain` (`invoke_result_fix_test.go:457`) и `TestInvokeCommandEnvelopeValidationAndStrictArgs` (`invoke_result_test.go:383`): небулев `envelope` оставить plain, а лишние ключи при `envelope:true` проверять на `StructuredContent` конверт с `ok:false` (учесть, что при `strictArgs` до распаковки `in.Server`/`in.CommandName` могут быть не заполнены — извлекать их из сырого `req.Params.Arguments` `map[string]json.RawMessage` для полей `server` и `command_name`/`command` в конверт!). Иначе тест и ADR разойдутся с кодом.

2. **F-06 (текстовые и мелкие UX-правки без ломки формы возврата):**
   - В описании `list_commands` исправить противоречие про `detail`: написать чётко, что **по умолчанию (без `detail` или `detail` по умолчанию compact) `inputSchema` не включается**, а `inputSchema` добавляется только при явном `detail:"full"`. Слова `detail default full` в начале описания удалить/исправить как источник путаницы.
   - `brief`: при усечении описания добавлять многоточие `…` (1 руна, не разрывая руну — резать через `[]rune` или `[]byte` с `utf8.RuneStart` и учесть длину самого `…` в бюджете `brief`, чтобы тесты лимитов `brief` не упали на +1 байт!). Проверить существующие тесты `brief` (`git grep -n "brief" internal/mcpserver/*_test.go`).
   - `signatures`: рядом с required-ключами в скобках добавлять пометку наличия необязательных параметров (например `find_symbol(name_path_pattern, +N optional)` или перечисление `name` + `[optional1, optional2]` — выбрать компактный формат, не раздувающий `signatures` сверх текущего смысла «короткая сигнатура»; проверить тесты, которые проверяют формат `signatures`).
   - Сократить абзац `invoke_command` (~5 290 символов): вынести повторы одного и того же правила в 3 коротких списка (успех, ошибка/конверт, лимиты). **Оставить все точные гарантии из 0017** (7 ключей успеха, 8 ошибки, условия `truncated`, `data` разворачивание, что не ретраится при EOF после отправки, `envelope` не принимается в `invoke_many.calls[i]`) — сокращение только за счёт убирания дублирования, не смысла. Проверить тесты, которые ищут ключевые фразы в описании!
   - Форму возврата `list_commands` (голый массив) и `read_resource` **не менять в этом этапе** — это ломающее изменение для существующих клиентов; описать в описании явно первым предложением: `Returns a bare JSON array of command objects (NOT wrapped in {commands:...}); a text-cut answer is a string with the cut marker.` Это сразу устраняет 80% падений агентов.

3. **F-16 — видимость карантина при выборе инструмента и текст отказа:**
   - Где: `internal/mcpserver/search.go` (сборка элементов `results` `search_tools`), `schema.go`/`manager.go` (`list_commands`, `describe_commands`).
   - Сделать аддитивно и **с минимальным размером ответа**: поле в элементе (например `quarantine` — короткий объект или строка `"pending_approval"`), добавляемое **только когда инструмент реально сейчас заблокирован карантином** (`omitempty`/`nil` — тогда для 99% одобренных инструментов ответы и их размеры вообще не меняются и пины проходят!). Для проверки состояния использовать тот же путь, что `quarantine` (`quarantine.go:215–245`), но **не делать** сетевой `tools/list` ради карантинного поля: читать только кэш дескрипторов и закэшированный `lockFile()` (`quarantine.go:172` — проверить, что `lockFile()` читает диск по mtime/size без сетевых подключений — да, по комментарию `:168` он перечитывает `tools.lock.json` только при смене mtime/size!). Проверить производительность: вызов карантинной проверки не должен самодействовать вызывать `beginProbe`/dial.
   - Текст карантинного отказа: сейчас содержит `одобрите: mcprig approve --set ...` (найти точное место сборки строки через `git grep -n "одобрите:" 13a0b27 -- internal/` — искать `Инструмент изменился` в `internal/toollock` или `quarantine.go`). Заменить хвост для MCP-вызова на нейтральную инструкцию без готовой команды запуска из bash: например `требуется одобрение оператором (в панели управления или владельцем хоста) — агенту не следует одобрять самостоятельно через shell`. Найти все тесты через `grep -rn "одобрите:\|Инструмент изменился" -- '*_test.go'` и обновить их. Проверить, не использует ли панель ту же строку ошибки для кнопки — панельный `browse` имеет свои ошибки (`browse.go`), основной `toollock`/mcpserver используется на вызовах MCP. Секреты в тексте ошибки по-прежнему скрабить (тест `TestQuarantineChangedDescriptorMasksSecretToolName`, `errorscrub_review_test.go:45`, проверяет это!).

4. **Встроенный скилл `skilldata/mcprig-usage/SKILL.md` — вписать проверенный Playbook (F-11…F-15):**
   Добавить лаконичный английский раздел «Daily code-work rules (verified 2026-12-26)»:
   - `invoke_command` ошибки и `envelope` — 3 формы catch (шаблон из отчёта `REPORT.md` раздел 1.5).
   - **Serena:** обязательный `session` не валидируется — можно передать постоянный id сессии без скачивания `initial_instructions` каждый раз; помнить, что `initial_instructions` и `activate_project` переключают **общий активный проект** процесса Serena (перед пачкой символьных вызовов активировать свой проект, не рассчитывать на прошлый вызов); все строки `start_line` и `> N:` в выдаче — **0-based** (`+1` для `file:line` и `read`); для методов Go передавать короткое имя (`invokeCommand`), а не `Manager/invokeCommand`; `activate_project` создаёт `.serena/` в репо и строку в `~/.serena/serena_config.yml`.
   - **socraticode:** всегда `projectPath` (camelCase) и `file` (не `filePath`, не `project_path`); `codebase_impact` может дать ложный «0 — nothing depends on this» (для Go не использовать как доказательство мёртвого кода); «No symbols found in file» может означать, что файл не попал в текущий частичный индекс — сверять `codebase_status` и проверять через `serena`/grep; `codebase_graph_query` по импортам точен только после свежего `codebase_graph_build`.
   - **xerj:** текстовый поиск по логам/докам/чатам/CSV, не ссылки символов кода (`xerj_references` матчит слова в `.md`); задавать конкретный `index` (из `xerj_map`), а не широкий `prefix`.
   - **code-review-graph:** граф строится только через CLI `code-review-graph build` (shell), а не `next_tool_suggestions: ["build_or_update_graph"]` (MCP-инструмента с таким именем нет); инструменты с `readOnlyHint:true` могут создавать `.code-review-graph/graph.db` в репозитории при вызове.
   - **Поиск:** пока `dense`/`rerank` выключены — искать английскими терминами и передавать `server` при известном сервере (в разы быстрее и точнее); `read_only:true` скрывает инструменты без явного `readOnlyHint:true` (включая `socraticode` и `xerj`).

5. **C-01 и C-02 (мёртвый код и карта):**
   - `LoadSkillsDir` (`internal/mcpserver/skills.go:308`): удалить из прод-кода и переписать 6 вызовов в `internal/mcpserver/skills_copy_test.go` (1) и `skills_dir_test.go` (5) на `LoadSkillsRoot` или локальный хелпер в `_test.go`, который открывает путь так же, как ожидает проверяемый тест (прочитать тесты — там могла быть специфика проверки симлинков/прав; сохранить смысл тестов!).
   - `CallbackURL` (`internal/manager/oauth.go:280`): сделать **отдельным маленьким коммитом после Фазы 4** (чтобы не пересекаться в `manager`), переписав 2 вызова в `panel_url_test.go` на `CallbackURLFor` (сверив эквивалентность аргументов в самих тестах).
   - `Store.Save` (`internal/registry/store.go:276`): переписать вызовы в `internal/registry/store_test.go` (2), `internal/registry/durability_phase2_test.go:107` (уточнить точный путь файла через `grep -rn "\.Save()" internal/` в момент правки — ранее субагент указывал эти файлы, проверить каждый перед удалением!) и `internal/manager/lock_test.go:180` на `saveLocked`/штатный метод менеджера или локальный тестовый хелпер. После удаления каждой функции прогнать `go vet`/`go test` соответствующих пакетов.
   - `codemap.md:38` — исправить `runtime.go:740` на **фактическую** строку `func (rt *Runtime) Reload` в итоговом дереве (найти `grep -n "func (rt \*Runtime) Reload" internal/manager/runtime.go` — на `13a0b27` это `771`, после Фазы 4 в `runtime.go` строка сдвинется!). В идеале вместо хрупкого номера оставить точный символ, если формат карты позволяет, или обновить и запустить `node scripts/codemap.mjs update`.
   - `docs/CURRENT-GOAL.md` (статус «0.10.0 ещё не выпущен») — **не править в кодовом PR без владельца**: это внутренний HDAE-документ текущего этапа владельца; упомянуть в финальном отчёте исполнителя владельцу.

---

## 4. Карта приёмки каждого пункта (Definition of Done для исправляющего агента)

1. Каждая закрытая находка подтверждается **новым или обновлённым тестом, который падал бы на старом коде `13a0b27`** (для фиксов контракта по решению владельца — явно сослаться на ADR).
2. Существующие пины контракта (`TestInvokeCommandEnvelopePreDeferErrorsStayPlain` — если выбран вариант А, он должен оставаться зелёным без правок! `TestInvokeCommandAndInvokeManyTruncateParity`, тесты scrub секретов, тесты карантина и lock-файла) зелёные.
3. `go test ./internal/mcpserver ./internal/manager ./internal/toolout ./internal/stats -race -count=1 -p 1 -timeout 20m` — код возврата 0 (приложить команду и отрывок лога).
4. `bash scripts/gate.sh` — код возврата 0 (полная ворота из одной команды, как требует `AGENTS.md`).
5. `docs/en/` и `docs/ru/` обновлены вместе (`bash scripts/docs-check.sh` зелёный), `CHANGELOG.md` `[Unreleased]` содержит строки по закрытым багфиксам (`Fixed`/`Changed`), `codemap.md` обновлён вместе с `node scripts/codemap.mjs update`.
6. Коммиты без `--no-verify`, атомарные по фазам; PR в `dev`; никаких изменений внешних серверов (`SamWaf` и др.), чужих `tools.lock.json` и systemd-таймеров хоста.

---

## 5. Решения, которые исправляющий агент НЕ должен принимать сам за владельца

Вынести владельцу коротким списком в начале работы (или по ходу через интерактивный вопрос, согласно правилам владельца):
1. **F-05:** оставляем ли `strictArgs` с `envelope:true` голым (вариант А — рекомендуемый по умолчанию, без смены 0017) или меняем контракт через новый ADR (вариант Б)?
2. **F-04, шаг 2:** расширяем ли локальный отказ на точные опечатки нормализации регистра/`_` в схемах без `additionalProperties:false` (`project_path`→`projectPath`)? (Базовый фикс `additionalProperties:false` и мёртвой ветки в смешанных ошибках владельца не требует — это закрытие расхождения кода с документацией.)
3. **F-09 (`read_only:true`) и F-06 (голые массивы `list_commands`/`read_resource`):** осознанные контракты (0017 и ранние пины) — оставляем или планируем ломающее изменение отдельно?
4. **Операционное на хосте (не PR):**
   - 4 инструмента `playwright` (`browser_evaluate`, `browser_take_screenshot`, `browser_console_messages`, `browser_network_requests`) находятся в карантине с 25.12 (`approvedAt` 2026-11-16) — владельцу решить в панели, одобрять ли новые схемы (мы проверяли: хэши детерминированные, это реальные новые поля вроде `filename`/`scale`/`all`, а не шум хэша).
   - Таймер `mcprig-warm@main.timer` (`OnUnitActiveSec=10min`) против `idle_timeout` (10 мин): менять ли расписание прогрева на хосте или переходить на точечный hot-список.
   - Удалять ли эту папку отчёта после завершения работы или коммитить в архив `docs/history/audits/`.
