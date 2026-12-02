# Аудит кода и провенанса AgentBench-600 (полоса explorer)

Дата: 2026-12-01. Рабочий каталог: /home/sintez/git/mcprig-agent-adoption (HEAD 3914d61).
Сырьё: /tmp/opencode/ab-real600. Репозиторий и сырьё не менялись; артефакты аудита —
/tmp/opencode/audit-600-code/.

## 0. Короткий вывод

- Оба плеча действительно гоняли РАЗНЫЕ бинарники, и improved реально исполнялся:
  601 improved-лог содержит `msg="прогрев:` (фича появилась после v0.6.7), 0 baseline-логов;
  `search_tools` вызван 796 раз в 327 improved-прогонах и 0 раз в baseline.
- Improved = v0.6.7 + 12 312 строк кода ветки (`search_tools`/BM25F, прогрев, preflight,
  detail-уровни, алиасы). Конфиги плеч в каждом прогоне различаются ТОЛЬКО портом и
  адресом xerj своего мира; блок `search` не включён ни у одного плеча.
- sha256 обоих бинарников совпадают с `binaries.sha256`; `go version -m` даёт
  baseline `57a705f` (v0.6.7, modified=false), improved `320026f` (modified=true).
- `vcs.modified=true` у improved — не «другой код»: посимвольное сравнение дизассемблера
  всех 21 989 функций с чистой сборкой `320026f` дало 0 различий (символы, размеры,
  инструкции). Грязное дерево не изменило скомпилированный код.
- Причина нуля — не wiring и не судья: фича исполнялась, её подсказки использовались
  (585/695 поисков с хитами → вызов одного из top-инструментов), но успех не вырос:
  на прогонах, где improved звал search_tools, baseline 284/326 против improved 281/326.
- Судья — не LLM: `--verify world`, вердикт = состояние мира + отсутствие побочных правок;
  `answer_quality=null`, `rubric_sha256=null`, судья-модель не вызывалась ни разу.
- Главный содержательный вывод: задания выдают агенту имя нужного сервера в промпте
  (600/600 задач, `hint` начинается с `expect_server`), поэтому глобальный поиск
  инструментов по набору решает проблему, которой в этих задачах нет.

## 1. Что такое improved vs baseline

### 1.1 Определения в коде
`tools/agentbench/bench.py` (rev 320026f):73-81
```python
BINS = {
    "baseline": pathlib.Path(os.environ.get("MCPRIG_BASELINE", ROOT / "mcprig-baseline")),
    "improved": pathlib.Path(os.environ.get("MCPRIG_IMPROVED", ROOT / "mcprig-improved")),
    "conveyor": pathlib.Path(os.environ.get("MCPRIG_CONVEYOR", ROOT / "mcprig-improved")),
    ...
}
```
`tools/agentbench/bench.py` 838-857 (`arm_config`, docstring): «baseline — бинарь до правок,
improved — бинарь ветки, conveyor — тот же бинарь, что improved, но с конвейером. У improved
конвейера нет никогда»; блок `search` пишется в конфиг только при `arm == "conveyor"`
(bench.py:859-863). То есть **improved = другой Go-бинарь, конфиг тот же**.

Проверка конфигов: diff `servers.json` пары 20261128-025042 и 20261128-051934 — ровно две
строки:
```
140c140  "XERJ_URL": "http://xerj:9781"  →  "http://xerj:9786"
165c165  "port": 9600                    →  9601
```
(порт плеча и порт мира своего плеча; `world.servers(...)` строит мир на плечо). Поиск
блока `"search"` во всех 1207 `servers.json` сырья: 0 вхождений (603 improved, 604 baseline).

### 1.2 Реальный диф кода 57a705f..320026f
`git diff --stat 57a705f..320026f -- internal cmd` (без тестов) — 30 файлов,
+7 697/−140; с тестами `57a705f..3803a40` — 58 файлов, +12 312/−169.
`git diff --stat 3803a40..320026f -- internal cmd` — **пусто** (320026f менял только
`tools/agentbench/` и доки), т.е. код improved = срез 3803a40.

Ключевые новые файлы (номера строк — в rev 320026f):
- `internal/mcpserver/search.go:135` `func (m *Manager) searchTools(...)` — весь поиск;
  лексика BM25F: `search.go:220` `corpus := newBM25Corpus(catalog)`, `:223` `corpus.score(...)`,
  `:1056` `newBM25Corpus`, `:1089` `(c *bm25Corpus) score`; плотный слой/реранк включаются
  только при `cfg.Search != nil` (`:245`), которого в прогоне нет.
- `internal/mcpserver/manager.go:785` регистрация tool `"search_tools"`; в v0.6.7 файла
  `internal/mcpserver/search.go` нет вовсе (`git cat-file -e 57a705f:internal/mcpserver/search.go`
  → `fatal: path ... does not exist`).
- `internal/mcpserver/warm.go:139` `prewarm()`, `:210` `prewarmVectors`, `:261` `prewarmCatalog`
  — прогретый каталог (в v0.6.7 нет ни одного вхождения `prewarm`).
- `internal/mcpserver/preflight.go:16` `requiredParams(...)` — неполный вызов обрывается до
  апстрима.
- `internal/mcpserver/hints.go:14` `serverHints`, `:55` `serverAliases` — подсказки/алиасы
  серверов для поиска и `list_servers`.
- `internal/mcpserver/manager.go:769` `"enum": []string{"names","brief","signatures","full"}` —
  уровни detail в `list_commands`; потолок `MCPRIG_LIST_DETAIL_MAX` (manager.go:1143-1152).
- `internal/mcpserver/vectorcache.go`, `internal/config/config.go` (+76), `internal/registry/*`
  (aliases/validate/importexport) — инфраструктура поиска.

Коммиты, разделяющие сборки (`git log --oneline 57a705f..320026f -- . ':(exclude)tools/agentbench'`):
`24d62f8` search_tools, `92379ce` BM25F, `155eb1b` preflight, `b22c21e` detail-уровни,
`1a31077`/`0313de3` прогрев, `73aa91a` vectors cache, `5c73e9c` aliases/quota, `1a8f457` маска
ключа и др.

### 1.3 Отношение к 60-парному прогону
Отчёт 60: improved-бинарь `37d15a28…`, ревизия `eb7e119` (docs/history/agentbench-runs/2026-11-27/ab-real60/report.md:24).
`git log --oneline eb7e119..320026f -- internal cmd`: 5 коммитов; поведенческие
(без тестов): `invokemany.go` 15 строк (квота после локальных проверок), `registry/validate.go`
+7 и `importexport.go` +4 (алиасы реестра), `search.go` +8/−1 (маска rerank-ключа),
`manager.go` +3 (reload сообщает search). То есть **60 и 600 тестировали почти одну и ту же
фичу, но разные сборки**; для search_tools разница — разбор и сохранение алиасов серверов.

## 2. Провенанс бинарников

Реально выполнено:
```
$ sha256sum /tmp/opencode/bench/mcprig-improved /tmp/opencode/bench/mcprig-baseline
fa45c891280caab0c7ce046d599328814709fb457fbb4ad787d46a55065117eb  /tmp/opencode/bench/mcprig-improved
898ca7275eee5507338e0f9e9b22daa938363dba1c2bad53b901e360df865c2d  /tmp/opencode/bench/mcprig-baseline
```
Совпадает с `/tmp/opencode/ab-real600/binaries.sha256` (тот же файл и те же пути) — да.

`go version -m`:
- baseline: `mod github.com/akrhin/mcprig v0.6.7`, `build vcs.revision=57a705fe07c980d7ab319b30ceb9010fbf87edef`,
  `vcs.time=2026-11-18T15:03:07Z`, `vcs.modified=false`, go1.27.4.
  `57a705f` = тег `v0.6.7` (`git log -1 v0.6.7` → `57a705f chore(release): 0.6.7`).
- improved: `mod github.com/akrhin/mcprig v0.6.8-0.20261127222406-320026ff40f9+dirty`,
  `build vcs.revision=320026ff40f908c4819da7af29ef04312325f5a4`, `vcs.time=2026-11-27T22:24:06Z`,
  `vcs.modified=true`; совпадает с `improved.version`.

Пути сборки (строки в бинаре): baseline — `/tmp/opencode/bench/wt-baseline/...`;
improved — `/home/sintez/git/mcprig-agent-adoption/...` (этот worktree).
`git worktree list`: `wt-baseline 57a705f (detached HEAD)`, `git -C wt-baseline status --porcelain`
пусто → baseline воспроизводим из чистого тега.

Записей сборки нет: `/tmp/opencode/bench/build-*.log` — все 5 файлов 0 байт. Команда/ENV
сборки не зафиксированы.

`vcs.modified=true` проверен по существу: чистая сборка `git archive 320026f` (в
/tmp/opencode/audit-600-code/src320026f) дала бинарь с ТЕМ ЖЕ множеством символов
(21 989), теми же размерами всех 18 971 текстовых символов и побайтово теми же
нормализованными (адреса заменены на ADDR) инструкциями всех функций — «differing funcs: 0».
Ограничение метода: нормализация скрывала hex-константы, поэтому изменение одной константы
тем же размером теоретически не поймано; изменение логики/функций — поймано бы.
Практический вывод: `vcs.modified=true` почти наверняка от untracked-файлов (журналы ворот),
а не от правки Go-кода; но формально предрегистрация требовала `vcs.modified=false` — это
нарушение провенанса, хоть и безвредное.

## 3. Wiring: какой бинарь реально работал в прогонах

Механика (rev 320026f): `bench.py:1294` создаёт `sandbox.Supervisor(..., BINS[self.name], ...)`;
контейнер mcprig монтирует именно этот файл: `dockerize.py:842`
`"-v", f"{mcprig_bin}:{MCPRIG_IN_SANDBOX}:ro"`, команда `dockerize.py:679`
`[MCPRIG_IN_SANDBOX, "-config", f"{MCPRIG_CELL}/servers.json"]`. Хеш фиксируется на старте
из того же `BINS`: `bench.py:2738` `"binary_sha256": {name: file_sha256(BINS[name]) ...}`.
`run_600.check_recorded_binaries` отказывает при смешении бинарей (`run_600.py:315-329`).

Все 1200 строк `runs.csv`: 600 baseline с `898ca727…`, 600 improved с `fa45c891…`, других
значений нет. Дополнительно независимый отпечаток поведения по всем 604 каталогам:
- `прогрев:` в `mcprig.log`: improved 601 лог с прогревом / 2 без (упавшие на старте клетки),
  baseline — **0 из 603**. Фича появилась после v0.6.7, в baseline-бинаре её нет.
- `search_tools` в `calls.jsonl`: improved 796 вызовов в 327 прогонах; baseline — 0.

Пять пар (10 прогонов), логи/порты/хеши:
| run dir | baseline sha | improved sha | baseline port/warm | improved port/warm |
|---|---|---|---|---|
| 20261128-021202 (rm170) | 898ca72… | fa45c89… | 9600 / 0 | 9601 / 3 |
| 20261128-024026 (rh103) | 898ca72… | fa45c89… | 9600 / 0 | 9601 / 3 |
| 20261128-025042 (rl84)  | 898ca72… | fa45c89… | 9600 / 0 | 9601 / 3 |
| 20261128-051934 (rh22)  | 898ca72… | fa45c89… | 9600 / 0 | 9601 / 3 |
| 20261201-021142 (rh93)  | 898ca72… | fa45c89… | 9600 / 0 | 9601 / 3 |

Вывод: гипотеза «оба плеча гоняли один бинарь» отвергнута.

## 4. Было ли улучшение задействовано (exercised)

- `search_tools`: 796 вызовов, 327 improved-прогонов (из 600). В baseline инструмента нет.
- 779 поисков в журналах `queries-*.jsonl`: 695 с хитами, 84 без; `dense:"off"`,
  `rerank:"off"` во всех — работала только лексика (как и задумано для improved).
- 585 из 695 поисков с хитами закончились вызовом одного из top-инструментов позже в том же
  прогоне — подсказка использовалась, а не игнорировалась.
- По типам задач (improved, с поиском / всего): light 150/200, medium 101/200, hard 75/200.
- Успех на подмножестве, где improved ЗВАЛ search_tools (парно с baseline):
  - light: baseline 149/150, improved 148/150;
  - medium: baseline 90/101, improved 84/101;
  - hard: baseline 45/75, improved 49/75;
  - всего: baseline 284/326, improved 281/326.
  Т.е. даже на затронутой поверхности выигрыша нет (medium хуже на 6).
- Почему затронутая поверхность не даёт эффекта: промпт каждой задачи уже называет сервер —
  `bench.py:1710` добавляет `В наборе доступны серверы: {hint}`, а `hint` всех 600 задач
  начинается с `expect_server` (проверено по 600 уникальным `tasks.json`; gitea 476, xerj 91,
  serena 33). Глобальный поиск «какой сервер нужен» не нужен; остаётся выбор инструмента
  внутри одного сервера (gitea — 19 команд, см. `-O ...` в servers.json), где агент и так
  зовёт `describe_commands`/`list_commands`.

## 5. Семантика судьи/вердикта

- `conditions.json`: `"verify": "world"`. LLM-судья не участвовал: `answer_quality=null` у
  всех 1200 строк, `rubric_sha256` пуст в каждом summary, судья-модель
  (`AGENTBENCH_JUDGE_MODEL`) не вызывалась.
- Вердикт (bench.py rev 320026f:2140-2158):
  `correct = bool(world_block["ok"] and (world_after is None or world_after.get("ok")))`;
  `world_block["ok"] is None` + нет ошибки проверки → `correct=None, unverified=True`
  (отказ прибора, не провал агента).
- `stats.run_ok` (stats.py:198): `None` для harness/timeout/unverified; иначе 1/0 по
  `answer_correct`; `is_timeout` — только `exit_code == -1` (stats.py:245).
- Пост-600 коммиты не меняют вердикт:
  - `a47c1b6` — контроль мира зовёт `gitea/list_branches` вместо task-инструмента
    (`WORLD_CONTROL` в dockerize.py), это setup/проба, не вердикт;
  - `1a62af8` — повтор пробы готовности serena (`dockerize.py`), не вердикт;
  - `c88f8eb` — `measured()` в run_600.py теперь равен `stats.run_ok(row) is not None`:
    падение агента = вердикт «неудача», как и требует предрегистрация («Падения агента …
    засчитываются как неудача»); это не маскировка, а исполнение prereg;
  - `70f9a68` — `exclusion_reason`/`pair_exclusion`: таймаут/непроверенное исключают пару
    целиком, а не останавливают прогон.
  Все четыре — после `320026f`, поэтому к бинарю отношения не имеют; `verifier_sha256`
  во всех этих ревизиях один и тот же (см. ниже), т.е. проверки мира они не трогали.
- Симметрия: `exit_code=1`, `failure_kind=agent` — 12/12 у обоих плеч; таймаут — по 1
  (одна и та же исключённая пара). «agent failure = valid false» не мог избирательно
  погасить разницу.
- `verifier_sha256` = `9612c52…`; пересчёт по файлам проверок на ревизиях 320026f, a47c1b6,
  1a62af8, c88f8eb, 70f9a68, 3914d61 — одинаковый `9612c522…`; на 3803a40 — `99c47a21…`
  (старый). Это совпадает с «Поправкой» в prereg (git show 320026f -- docs/history/agentbench-600pair-prereg-2026-11-27.md):
  хеш изменён осознанно до данных, после аудита af8024e.

## 6. Дефекты improved, которые могли нейтрализовать эффект

- Фича не выключена: `search_tools` регистрируется безусловно (`manager.go:785`), лексика
  работает без блока `search` (search.go:220-223); профилей в конфиге нет, все инструменты
  видны. Прогрев отработал (601 лог).
- Конфиг подхватывается: mcprig стартует с `-config /mcprig/servers.json`, смонтированным из
  каталога плеча; `config_sha256 == config_sha256_end` во всех 601 summary, где мир
  закрылся; у 3 прерванных клеток `end=None` (всего 4 каталога помечены `failed_cells`,
  в сводку они не идут).
- Кэш/порядок инициализации: плотный слой и реранк выключены, `vectorcache` не участвует
  (`dense:"off"` в журналах); лексический путь читает каталог через `serverTools` на каждый
  вызов, стейл-кэша в замере нет.
- Побочные эффекты improved: `failed_calls` 934 против 929, `arg_errors` 0/0, `steps`
  6811 против 6934, `tokens_in` 17.67M против 17.08M — измеримой регрессии инструментов нет.
- Реальная разница в исходах — не инструменты, а `world_after` (побочные правки мира):
  14 improved против 10 baseline; плюс medium −5 успехов. Это шум/поведение агента, не
  «фича не подключена».

## 7. Причинный вывод (ранжирование гипотез)

1. **(c) Бенчмарк нечувствителен к улучшенной поверхности — основная.** 600/600 промптов
   называют нужный сервер (`hint` = `expect_server`), набор — 3 сервера, gitea 19 команд.
   Улучшение адресует выбор сервера/инструмента в большом мультисерверном наборе; здесь
   этого выбора нет. Согласуется с тем, что даже в 326 прогонах с реальным вызовом
   search_tools разницы нет (284→281).
2. **(a) Улучшение реально неэффективно на этих заданиях.** Фича исполнялась (796 вызовов,
   585/695 подсказок реализованы), но прирост нулевой/отрицательный (medium used 90→84).
   Отделить от (c) трудно; вместе они объясняют −1.0 п.п. как шум/потолок (light 98.5 %).
3. **(d) Судья/подсчёт гасит эффект — маловероятно.** Вердикт детерминированный (мир),
   LLM-судьи нет; пост-600 фиксы симметричны (agent-фейлы 12/12, одна исключённая пара);
   verifier один и тот же у всех ревизий прогона.
4. **(e) Манипуляция данными — свидетельств нет.** sha256 совпадают реально; improved
   побайтово совпадает по коду с чистой сборкой 320026f; 1200/1200 строк `runs.csv`
   согласуются с сырыми `runs.jsonl` (0 расхождений по `binary_sha256`), дубликатов задач
   нет (2 лишние строки — перезапуск пары rh22, в сводку попала полная пара). Нарушения
   процесса есть, но не подделка: `vcs.modified=true` вопреки prereg; 5 пустых
   build-логов; прогон шёл через ~6 ревизий харнесса (attempts 20261127T231158Z …
   20261130T064530Z) — вердикт-файлы при этом не менялись.
5. **(b) Улучшение не подключено — отвергнуто.** См. §3: разные бинарники, прогрев только
   у improved, search_tools 796 вызовов, конфиги различаются лишь портами.

### Оговорки, которые обязан учесть отчёт
- 60-парный +6.67 п.п. получен ДРУГОЙ сборкой (`eb7e119`, sha `37d15a28…`), отличающейся от
  600-й на 5 коммитов, включая фикс алиасов реестра (`5c73e9c`), который напрямую влияет на
  `search_tools`. Это не «тот же бинарь на другом n».
- Харнесс менялся между попытками (a47c1b6/1a62af8/c88f8eb/70f9a68), но проверки мира
  (`verifier_sha256`) не менялись; влияет на политику остановки/исключения, не на вердикт.
- `vcs.modified=true`: доказано, что скомпилированный код идентичен чистой сборке 320026f,
  но воспроизвести байт-в-байт нельзя (пути сборки в бинаре + нет лога сборки).

## 8. Воспроизводимость проверок аудита (команды)

```
sha256sum /tmp/opencode/bench/mcprig-improved /tmp/opencode/bench/mcprig-baseline
go version -m /tmp/opencode/bench/mcprig-baseline   # vcs.revision=57a705f, modified=false
go version -m /tmp/opencode/bench/mcprig-improved   # vcs.revision=320026f, modified=true
git archive 320026f | tar -x -C /tmp/opencode/audit-600-code/src320026f && (cd ... && go build ./cmd/mcprig)
# сравнение: 21 989 функций, 0 различий, все размеры текстовых символов совпали
```
