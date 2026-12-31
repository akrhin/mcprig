# 0020 — P6 Round 4: исправления по ревью PR #165 на 172b569

- **Дата:** 2026-12-31
- **Статус:** R4 готовится в ветке
  `fix/gpt-audit-code-findings-516ac733` поверх `172b569` (база PR #165 —
  `516ac733`); правки в рабочем дереве, коммит/push/обновление PR #165 и
  полный `gate.sh` — за оркестратором. `master` и теги не трогаются.
- **Провенанс:** находки — три независимых ревью PR #165 на `172b569`
  (`arbiter`, `proctor`, `paladin`) и UX-аудит штатного режима MCP с
  находками B1–B4 (отчёты вне репозитория, в коммит не входят). Вердикты
  подтверждены по коду; исправления и решения по спорным местам —
  `agent-proposed` и `fixed-by-test`; контракт OpenSpec и доки
  синхронизированы (`joint`); тексты, лимиты и имена полей —
  `implementation detail`. Прежние решения владельца из
  [0018](0018-agent-audit-2026-12-26.md) и [0019](0019-gpt-audit-516ac733.md)
  не отменяются; выпуск — только по слову владельца.
- **База:** `172b569` (P6 после CI/мобильного топбара; PR #165, база
  `516ac733`). Предыдущее решение — [0019](0019-gpt-audit-516ac733.md).
- **Предыдущее решение:** [0019](0019-gpt-audit-516ac733.md).

## Контекст

Три ревью PR #165 (`172b569`) вернули CHANGES REQUIRED: утечку секрета-числа
через `envelope.data` (A1), потерю выбранного профиля ключа в UI при
исчезновении профиля (A2), возможность уничтожить raw валидным JSON
day-файла без `triples`/чужого дня (A3), неограниченные ожидания
межпроцессных замков и отзыв ключа без подтверждения доставки (A4),
неотличимые post-commit ошибки reload (A5), конфликт исходов параллельных
прогревов (A6), переиспользование старого экземпляра/id после удаления
(A7), сломанную обратную совместимость `set=all` (A8), TLS-проверку
`doctor` по loopback IP для DNS-only SAN (A9), потерю ошибок/частичности
Calls вне первой страницы (A10) и прочие Medium/Low (A11). UX-аудит
штатного режима MCP подтвердил B1 (`const: null` в preflight), B2 (потерю
нетекстовых блоков в `envelope:true`), B3 (статический риск паники на nil
элементах ресурсов/промптов) и B4 (мёртвые/тестовые обёртки). Все пункты
подтверждены и исправлены, кроме внутренних остатков, перечисленных ниже.

## Ключевые решения

- **A1 — маскировать числовые секреты, сохраняя большие числа.** В
  `redact.Structured`/`SchemaValues`/`Content` JSON-число, чей литерал
  совпадает с секретом из инвентаря (по обычным границам и по эквивалентной
  записи вроде `1e21`/`1e+21`), заменяется строкой `"***"`, чтобы JSON
  оставался валидным в `structuredContent`, `envelope.data`, JSON-тексте и
  FastMCP-обёртках; несекретные числа, включая >2^53, не проходят через
  float64 и остаются точными (`json.Number`). Это расширение маскировки, а
  не отказ от числа: замена на строку сохраняет форму JSON и закрывает
  утечку точного значения. Остаточный риск — эквивалентная числовая запись
  (`1e+21` vs `1e21`) тоже маскируется; это намеренно консервативно.
  — `agent-proposed`/`fixed-by-test`.
- **A2 — исчезнувший профиль ключа — отдельное состояние UI.** В `web/app.js`
  добавлен `keyProfileMissing`: при `profiles: []` или удалении выбранного
  профиля select сохраняет его отключённым пунктом с предупреждением, форма
  не отправляет POST до явного выбора «без профиля»/другого профиля или
  сброса; состояние переживает смену языка и обновление состояния.
  Бэкенд по-прежнему принимает явную выдачу без профиля (пустое тело —
  намеренное действие), поэтому защита живёт в UI; старый клиент/ручной API
  может выдать ключ без профиля, но панель молча не теряет выбор. —
  `agent-proposed`/`fixed-by-test`.
- **A3 — единая валидация day/month-файлов и raw до подтверждения.**
  `readDayFile`/`readMonthFile`/`validateDayFile`/`validateMonthFile` —
  один путь для Rotate, месячной свёртки, 30d и архива: проверяются
  синтаксис, обязательные поля `day`/`month`/`days`/`triples`, совпадение
  даты/месяца, `triples != nil` (`[]` валиден, отсутствие/`null` — нет).
  Валидный JSON с чужим днём или без `triples` пересобирается из raw;
  raw-сегменты не удаляются и остаются побайтно идентичными, пока запись
  day-файла не подтверждена; при сбое записи `Rotate` возвращает ошибку.
  — `agent-proposed`/`fixed-by-test`.
- **A4 — потолки ожидания замков и безопасный отзыв ключа.**
  `toollock.UpdateContext`/`UpdateSkillsContext` ограничивают ожидание
  меньшим из родительского дедлайна и `defaultLockWait` 10 с (старые
  `Update`/`UpdateSkills` сохраняют ту же обёртку); менеджер вводит
  локальный потолок 10 с (`defaultLockWaitCeiling`, шов
  `lockWaitCeiling`) и `operationTimeout()` для автостарта, reload,
  доставки ключей и `pruneLock`. В `mcpserver` ожидание
  `skills.lock.json` больше не держит `m.lockMu`, а прерванная проверка
  карантина классифицируется как timeout/abort и быстро отказывает
  (включая вложенный `invoke_many`). `apiKeyRevoke` идёт с ограниченным
  контекстом; если обновлённый список ключей не доставлен или не
  подтверждён, набор останавливается (`stopped: true` + `reloadError`),
  поэтому отозванный ключ не продолжает действовать. — `agent-proposed`/
  `fixed-by-test`.
- **A5 — post-commit исход reload.** `servers.json` — точка
  линеаризации. Отмена до записи возвращает отмену и ничего не пишет; после
  успешного коммита **любая** ошибка до сигнала (nonce, запись
  `reload.request`, `SIGHUP`, неподдерживаемый сигнал) возвращает
  committed-исход (`200`, `reloaded:false`,
  `restartNeeded:["process"]`, ошибка `конфигурация набора записана, но
  перезагрузка не применена: …`), а не `error`/`500`. Неподтверждённый ack
  начинается с `применение перезагрузки не подтверждено: …`; `500`
  остаётся только для ошибки до коммита. `reloadBudget` покрывает ожидание
  замка, запись/`pruneLock` и ack от одного дедлайна; закрытый ack-исход
  не начинается заново после `pruneLock`. Запоздалый reload/STOP старого
  экземпляра отвечает `404`. — `agent-proposed`/`fixed-by-test`.
- **A6 — исход прогрева по отпечатку.** В `search.go`/`warm.go` введён
  `warmOutcome` на отпечаток каталога (карта ограничена 8), независимый от
  единственного слота `docs`: таймаут одного отпечатка завершает его
  `warming` без паузы, успех другого не скрывает результат и не оставляет
  ложный `warming`, в любом порядке завершения. — `agent-proposed`/
  `fixed-by-test`.
- **A7 — поколение экземпляра и очистка до публикации.** В
  `registry.Set` добавлено in-memory поле `Instance uint64` (`json:"-"`,
  схема JSON не меняется), монотонное и сохраняемое снимками/UpdateSet.
  Reload/STOP/start проверяют `fresh.Instance == set.Instance` под замком
  набора и отвечают `404` на старом экземпляре; CREATE/DELETE
  сериализованы через `SetLock(candidate)`, а каталог `sets/<id>`
  (включая `oauth.json`) удаляется до публикации записи в реестре; ошибка
  очистки — `409`, старый OAuth не наследуется. — `agent-proposed`/
  `fixed-by-test`.
- **A8 — `set=all` снова агрегат, `id:<id>` — явный набор.**
  `/api/stats` трактует пустой `set`, `*` и `all` как общий срез всех
  наборов с `bySet`; `set=id:<id>` выбирает один набор (включая
  `set=id:all` для legacy-набора `all`); голый id кроме `all`/`*`
  сохранён для совместимости. Панель отправляет `set=*` для агрегата и
  `set=id:all` для legacy-набора; ключ кэша фасетов строится из
  канонического API-селектора, поэтому `all` и `id:all` не сталкиваются.
  Дублирующий сценарий `all` в `panel-api` удалён, OpenSpec и доки
  отражают контракт. — `agent-proposed`/`fixed-by-test`.
- **A9/A11 — TLS-имя отдельно от dial-адреса, bwrap только fail-closed,
  безопасные ошибки OAuth.** `doctor` по-прежнему подключается к loopback,
  но `tls.Config.ServerName` берётся из HTTPS-хоста `MCPRIG_PUBLIC_URL`
  (когда схема `https`), иначе из не-wildcard `MCPRIG_HOST`; верификация
  цепочки/имени не отключается, DNS-only SAN проходит, чужой сертификат —
  проблема. Проблема песочницы (код 1) ставится только включённому серверу
  с `onUnavailable=deny`/по умолчанию; выключенные и `warn`/`allow` дают
  предупреждение и код 0. `oauth.ValidateStore` при битом JSON отдаёт
  только путь/вид и `неверный формат JSON`, не печатает сырое сообщение
  декодера/значение. — `agent-proposed`/`fixed-by-test`.
- **A10 — ошибки Calls отдельно от KPI и честная догрузка.** В панели
  `callsErr`/`callsUnreachable`/`callsErrors` хранятся отдельно от
  KPI/stats; обзор хоста показывает строки с предупреждением partial или
  `Calls are unavailable` вместо `no calls yet`; `loadMoreCalls` переносит
  `errors`/`unreachable` с каждой страницы, сохраняет строки и не считает
  сбойную/частичную страницу концом истории; состояние переживает смену
  языка. Добавлены браузерные сценарии P6R4-A2/A10/Search/Export в
  `panel.cjs` и P6R4-PW1/PW2 в `gui-phase4.cjs`; CI/`gate.sh` передают
  `ACC_LOGIN_PASSWORD`, чтобы PW2 выполнялся. — `agent-proposed`/
  `fixed-by-test`.
- **A11 — BFCache, гонка экспорта, codemap root и подсказка preflight.**
  Logout вызывает очистку `expireSession` (DOM/состояние/секреты/выпущенный
  ключ/`ioData`) до `location.replace('/login')`, поэтому «назад» не
  показывает закэшированную панель. Импорт инвалидирует счётчик запросов
  экспорта (`invalidateIoRegistry`/`ioRegSeq`), и запоздалый ответ до
  импорта не перетирает снимок после импорта. `scripts/codemap.mjs` хранит
  `root: "."` и проверяется новым `scripts/tests/codemap-test.mjs`.
  `declaredParamKey` сохраняет совпавшие с `patternProperties` ключи в
  подсказке. — `agent-proposed`/`fixed-by-test`.
- **B1 — `const: null` в preflight.** `propertyAllowsNull` проверяет
  `const` первым: обязательное свойство с `const: null` принимает
  `{"field": null}` и не считается отсутствующим; другое значение
  отклоняется с `параметр "<name>" ожидался null (const:null), получен
  <kind>`. Preflight не превращён в полный валидатор JSON Schema. —
  `agent-proposed`/`fixed-by-test`.
- **B2 — конверт сохраняет нетекстовые блоки.** `envelopeResult` оставляет
  `content[0]` JSON-конвертом, а нетекстовые блоки MCP (изображения, аудио,
  встроенные ресурсы) кладёт после него в `content` в исходном порядке и
  добавляет `non_text_blocks: N` только когда такие блоки есть (семь
  базовых ключей; восемь/девять с `error`/`non_text_blocks`). Одинокое
  изображение больше не выглядит пустым `ok: true`; text-only форма не
  меняется; в Code Mode счётчик виден в объекте `r`, в raw — сами блоки.
  — `agent-proposed`/`fixed-by-test`.
- **B3 — nil-элементы не роняют прокси.** `resourcesOf`/`promptsOf`
  проверяют nil ресурс, промпт и аргумент промпта и возвращают локальную
  ошибку сервера (`ресурсы: элемент N пуст`, `промпты: элемент N пуст`,
  `промпты: у <name> аргумент N пуст`); в агрегатном ответе это
  `{"error": …}` сервера. — `agent-proposed`/`fixed-by-test`.
- **B4 — удалены мёртвые/тестовые обёртки без смены правил.**
  `skillsList`/`collectDownstreamSkills`/`runManyCall`/`proxyFailed` и
  лишний аргумент `DenyReasonFor` удалены; тесты вызывают production-путь
  (`skillsListObserved`, `collectDownstreamSkillsObserved`, `runManyCallAt`,
  `proxyFailedLocked`). Правила политики и карантина не менялись. —
  `agent-proposed`/`fixed-by-test`.

## Почему не стали

- Кодировать числовой секрет числом (`***` без кавычек) — нет: это ломает
  JSON; строковое `"***"` валидно в любой позиции и не раскрывает
  значение.
- Отключать `profile` в бэкенде при пустом выборе — нет: явная выдача без
  профиля легитимна; UI должен лишь не терять ранее выбранный профиль
  молча.
- Считать валидный JSON day-файла доказательством свёртки — нет: проверяются
  поля, дата/месяц и непустой `triples`, иначе raw сохраняется.
- Ждать межпроцессный замок бесконечно или держать `m.lockMu` при ожидании
  `skills.lock.json` — нет: потолок 10 с и дедлайн операции, ожидание без
  общего мьютекса.
- Возвращать `500` после коммита `servers.json` — нет: коммит уже виден на
  диске, честный committed-исход `restartNeeded:["process"]` полезнее.
- Превращать `set=all` в выбор набора `all` — нет: это ломает старые
  дашборды; legacy-набор доступен через `id:all`, агрегат остаётся
  `set=all`/`set=*`/пустым.
- Проверять TLS по IP loopback или отключать верификацию — нет: имя
  проверяется по настроенному HTTPS-хосту, dial остаётся loopback.
- Превращать preflight в полный JSON Schema-валидатор — нет: только
  `const: null` и уже описанные простые правила.

## Что сделано в R4

- **Lane S (`internal/redact/**`, `internal/toollock/**`,
  `internal/mcpserver/**`):** A1, A4 (toollock ceiling, skills lockMu,
  nested invoke_many), A6, A11 (pattern hint), M2 active enrichment bound,
  B1, B2, B3; тесты `internal/mcpserver/p6_r4s_test.go`,
  `internal/toollock/p6_ceiling_test.go`, обновлённые тесты redact и
  invoke_result.
- **Lane A (`internal/manager/**`, `internal/registry/**`):** A4 (manager
  ceilings, ключи, `apiKeyRevoke`), A5, A7 (`Set.Instance`, очистка до
  публикации), A8 backend, детерминированный H1-тест без печати ключей;
  `p6_r4_lanea_test.go` и обновлённые lifecycle/stats-тесты.
- **Lane B (`internal/stats/**`, `web/**`, acceptance):** A3 (единая
  валидация day/month, raw), A2, A8 web, A10, A11 (BFCache, экспорт,
  браузерные сценарии); `internal/stats/p6_r4_a3_test.go`,
  `web/p6_r4_lane_b_test.go`, `scripts/acceptance/panel.cjs` (32 сценария
  без `ACC_DAP`), `gui-phase4.cjs` (27 с `ACC_LOGIN_PASSWORD`, 26 без).
- **Lane D (`cmd/mcprig/doctor.go`, `internal/oauth/store.go`,
  `internal/config/permissions.go`, `internal/mcpserver/*`,
  `scripts/codemap.mjs`):** A9 (TLS ServerName, bwrap warn/problem,
  OAuth безопасная категория), A11 relative codemap root +
  `scripts/tests/codemap-test.mjs`, B4 cleanup; `p6_doctor_test.go`,
  `p6_validate_test.go`.
- **Документация/контракты:** `docs/en|ru/panel.md`, `cli.md`,
  `meta-tools.md`, `docs/en|ru/dev/development.md` (счётчики приёмки и
  `ACC_LOGIN_PASSWORD`), OpenSpec (`statistics-history`, `panel-api`,
  `panel-control-plane`, `cli-contract`, `mcp-proxy`,
  `manager-lifecycle`, `search-pipeline`), `CHANGELOG.md`/`CHANGELOG.ru.md`
  под `## [Unreleased]`, `docs/CURRENT-GOAL.md`, этот ADR и codemap-карты.

## Не проверено и остатки

- Коммит/push R4, обновление PR #165, полный `gate.sh` и CI 16/16, ревью
  заново — за оркестратором и lead. `docs-check.sh`,
  `docs-check-test.sh`, `openspec validate --all` (20/0, strict 57=57),
  `node scripts/tests/codemap-test.mjs` и `codemap.mjs changes` прогнаны
  документером отдельно.
- A2: бэкенд не отличает намеренную выдачу без профиля от молчаливой потери
  выбора; защита реализована в UI (`keyProfileMissing`), ручной API может
  выдать ключ без `profile` как раньше.
- A1: маскировка сравнивает числовые литералы также по значению
  (`big.Rat`), поэтому эквивалентная запись (`1e+21`) маскируется наравне с
  `1e21`; это консервативно и покрыто тестами.
- A5: отдельного машинного флага для post-commit исхода нет — контракт
  остаётся текстом ошибки + `restartNeeded:["process"]`, как в
  `panel-api`.
- A7: `Set.Instance` только в памяти и не сериализуется; после рестарта
  менеджера идентичность экземпляра не переживает процесс (что
  соответствует цели — старые HTTP-снимки живут только в нынешнем
  процессе).
- B3: проверка nil-элементов статическая/локальная; воспроизведённого
  падения на живом апстриме не было.
- B4: удаление мёртвых обёрток и лишнего аргумента правил не меняет;
  собственного пользовательского эффекта нет.
- `scripts/acceptance/README.md` (вне объёма правок R4) упоминает старые
  счётчики шагов; актуальные числа отражены в
  `docs/en|ru/dev/development.md`.
- Выпуск следующей версии, тег и установка — только по явному слову
  владельца.

## Ссылки

- Предыдущие решения: [0019](0019-gpt-audit-516ac733.md),
  [0018](0018-agent-audit-2026-12-26.md).
- Текущий этап: [CURRENT-GOAL](../CURRENT-GOAL.md).
- Контракт мета-инструментов: [meta-tools](../en/meta-tools.md).
- Спецификации: [statistics-history](../../openspec/specs/statistics-history/spec.md),
  [panel-api](../../openspec/specs/panel-api/spec.md),
  [panel-control-plane](../../openspec/specs/panel-control-plane/spec.md),
  [cli-contract](../../openspec/specs/cli-contract/spec.md),
  [mcp-proxy](../../openspec/specs/mcp-proxy/spec.md),
  [manager-lifecycle](../../openspec/specs/manager-lifecycle/spec.md),
  [search-pipeline](../../openspec/specs/search-pipeline/spec.md).
