# 0021 — Единый план агентского UX: P0/P1 реализованы, Docs-final пройдена

- **Дата:** 2027-01-01; финальная приёмка — 2027-01-02
- **Статус:** ветка `fix/agent-ux-unified-plan` от `gh/dev` `d0d62b4`
  (merge PR #166); коммиты `bebc465` (`feat(agent-ux): единый план
  контракта мета-тулов M-01..M-13`), `d8de035` (`fix(mcprig): замечания CI
  lint/gitleaks и финальная приёмка в доках`), `958f77f` (`test(mcprig):
  платформо-устойчивый maxBytes и gitleaksignore для истории`) — HEAD
  `958f77f`; PR [#169](https://github.com/akrhin/mcprig/pull/169) — OPEN,
  MERGEABLE, base `gh/dev`, head `fix/agent-ux-unified-plan` (не мержился).
  P0 (M-01/M-02/M-03), P1-pointer (M-04/M-05/M-09/M-07 п.4) и
  M-06/M-07/M-10/M-11 реализованы и закоммичены (`bebc465`), M-12 —
  частично; фаза Docs-final (этот ADR, [CURRENT-GOAL](../CURRENT-GOAL.md),
  [C17](../checkpoints/C17-agent-ux-unified-plan.md)) завершена; поверх неё
  правки по повторным ревью arbiter/proctor/paladin (2027-01-02) внесены в
  код, тесты и документацию (см. «Повторные ревью» ниже). Финальные
  ворота Docs-final пройдены validator на итоговом дереве (`docs-check.sh`,
  `git diff --check`, release-тесты, `codemap-test.mjs` и `go test -race`
  по `TestDocs|TestAgentUXP0|TestAgentUXP1|TestToolDefsTDQS` — PASS; см.
  C17). Финальная приёмка 2027-01-02 (оркестратор): `bash scripts/gate.sh`
  и `bash scripts/gate.sh --full` — EXIT=0 на `d8de035` (full — axe-core@4.14.1
  во временном `NODE_PATH`, хост не менялся; песочница все прошла, панель
  45/45, GUI 27/27, contract-e2e PASS, deploy-matrix OK, image smoke OK);
  живая приёмка PLAN §5 на бинаре из `958f77f` — PASS (13 проверок); CI
  PR #169 run `53240918727` на `958f77f` — все 16 проверок PASS; на
  `958f77f` локальный gate-958 упал только на известных тайминг-флейках
  `internal/manager` под внешней нагрузкой хоста (corp-messager jest ~88%
  CPU), изолированный `go test ./internal/manager -race` — PASS, CI
  verify — PASS; `958f77f` меняет только тесты (`.gitleaksignore`,
  `agent_ux_p0_test.go`, `agent_ux_p1_test.go`). Финальные ревью — arbiter
  APPROVE WITH MINOR, proctor APPROVE WITH MINOR/ADEQUATE, paladin APPROVE;
  прежние blocker/major закрыты. `master`, `dev`, теги, релиз, хост-конфиг
  и хост-скиллы не трогались; мерж PR и релиз — за владельцем.
- **Провенанс:** цель и рамки этапа — `human-set` (постановка владельца и
  unified-плана); решения M-01…M-07, M-09, M-10 — `agent-proposed` из
  [PLAN.md](../history/audits/2027-01-01-agent-ux-unified/PLAN.md) §2/§5,
  подтверждены независимым ревью
  [GPT-SOL-REVIEW.md](../history/audits/2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md)
  и тестами (`fixed-by-test`); M-11 и эратта M-13 — `docs`; M-12 —
  `partial`; M-08 — `external` (реестр
  [UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md),
  не задачи ядра); ограничения этапа — `human-set`; формулировки,
  заголовки и состав записей — `implementation detail`. Прежние решения
  [0017](0017-agent-defects-fixes.md)–[0020](0020-p6-r4-rework.md) не
  отменяются; выпуск — только по слову владельца.
- **База:** ветка `fix/agent-ux-unified-plan` от `gh/dev` `d0d62b4`
  (merge PR #166, P7 `fix/p6-residual-hardening`). Предыдущее решение —
  [0020](0020-p6-r4-rework.md).
- **Предыдущее решение:** [0020](0020-p6-r4-rework.md).

## Контекст

Три источника — раунд 1 (`2026-12-26`, аудит агентских дефектов), раунд 2
(`2027-01-01`, расширенные живые тесты на 0.11.0 с зеркалом и записью) и
независимое ревью GPT Sol (`openai/gpt-6.2-sol#high`) — объединены в
[PLAN.md](../history/audits/2027-01-01-agent-ux-unified/PLAN.md). Консенсус
оценки после снятия ошибочных утверждений раунда 2: GPT Sol — 3,3/5, наша
скорректированная — 3,0/5, общий ежедневный UX — ~3,1/5. Ошибочные
утверждения раунда 2 перечислены в эррате
[REPORT.md раунда 2](../history/audits/2027-01-01-agent-ux-round2/REPORT.md)
(§4.2 плана). Внешние/апстрим-проблемы отделены от ядра mcprig в
[UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md)
и не являются задачами ядра.

**Цель этапа словами плана:** закрыть остаточные проблемы, которые агент
видит как дефекты mcprig, — в порядке приоритетов PLAN §6: сначала P0
контракта выдачи (M-01/M-02/M-03: пост-обработка, вложенный набор, батч),
затем восстановление, обнаружение скиллов и валидация (M-04…M-07), потом
диагностика и апстримы (M-09…M-12). Главный риск — пост-обработка
успешного ответа: при срезе может теряться вложение, ломаться форма JSON и
теряться статусы элементов батча после уже выполненных действий, поэтому
слепой повтор побочных эффектов опаснее «нет ответа».

## Ключевые решения

- **M-01 — срез сохраняет влезающие нетекстовые блоки и превью исходного
  текста.** При `maxBytes` на ответе с нетекстовыми блоками на проводе
  остаются блоки, помещающиеся в бюджет; превью среза строится из
  исходного текста (не из сериализованного `CallToolResult` и не из
  base64); не поместившийся блок остаётся цел в дампе. Конверт считает
  `non_text_blocks` по исходному результату до среза, но несёт рядом
  только блоки, оставшиеся в срезе (снятый блок остаётся в дампе/указателе).
  `maxBytes` ограничивает внутренний результат до сборки конверта; сам
  конверт не режется, поэтому `content[0]` может превышать `maxBytes` на
  поля обёртки — это явное ограничение конверта, а не общий лимит ответа.
  Ворота: direct/nested, envelope/no-envelope, `text+image`
  без/со `structuredContent`, до/после лимита, raw MCP и Code Mode. —
  `fixed-by-test`.
- **M-02 — вложенный набор восстанавливает raw-дамп `text+image` без
  `structuredContent`.** Признак происхождения дампа (sidecar/заголовок)
  не ослабляется; дамп без `structuredContent` принимается только при
  наличии нетекстового блока, обычный текстовый JSON остаётся текстом. —
  `fixed-by-test`.
- **M-03 — большой батч `invoke_many` сохраняет форму и статусы.** Под
  общим потолком 1 MiB ответ остаётся валидным JSON-массивом, у всех
  элементов сохраняются `ok`/`error`/`ms`; `result` элементов урезается или
  выгружается с указателем. Вложение элемента батча не теряется молча — при
  срезе и без него есть явная форма/указатель. Формат всех массивов на
  объекты не меняется (F-05, вариант A; иначе — отдельный ADR). Ворота:
  пачка >1 MiB остаётся валидным JSON, все статусы на месте, побочные
  эффекты не повторяются; тест на `structuredContent+image` в элементе.
  — `fixed-by-test`, вето владельца на смену формата массивов.
- **M-04 — минимальный `maxBytes` 256 байт.** Положительный `maxBytes < 256`
  отклоняется до апстрима ошибкой `maxBytes: минимум 256 байт; 0 = по
  умолчанию (каталоги — без лимита)`; семантика `0` сохранена
  (`invoke_command`/`read_resource`/`get_prompt` — дефолт 32768, каталоги —
  без лимита), максимум 1048576. При `maxBytes > 0` и HTTP-наборе
  (`ToolOutURL`) или локальном клиенте (маркер несёт путь дампа) вызов
  отбивается до апстрима, если компактный наихудший маркер не помещается в
  лимит (`maxBytes: URL/путь выгрузки не помещается … вызов не отправлен`);
  `invoke_many` консервативно отбивает так каждый элемент до вызова, так
  как URL/путь и лимит общие; защитный fallback после вызова сохраняет дамп
  и `_meta` и честно сообщает, что указатель не помещается, без совета
  повторять вызов (в строковом элементе батча указатель встраивается). —
  `fixed-by-test`.
- **M-05 — единый машиночитаемый указатель на дамп и явная инструкция
  Bearer.** Указатель один — `toolOutPointer`: `original_bytes`,
  `kept_bytes`, `local_path` только для локальных клиентов, `ref`, для
  HTTP `url`/`auth` = `Authorization: Bearer <ключ набора> + ?t=<токен
  выгрузки>`; ключ набора не светится. Он лежит в raw `_meta["mcprig/tool-out"]`
  для text spill и raw/mixed fallback и копируется в `envelope.tool_out`,
  когда есть; структурный срез хранит указатель только в
  `_mcprig_truncated` и не ставит `tool_out`. Ручной
  `transport.toolOutBase` валидируется (абсолютный http/https, хост, без
  userinfo/query/fragment), невалидный отклоняется или отбрасывается.
  Защита tool-out (Bearer + токен `t`, ADR 0017) не ослабляется,
  URL не становится самостоятельным ключом. Новый мета-инструмент чтения
  дампа не вводился. Ворота: свой/чужой ключ, отсутствующий токен,
  истёкший дамп; локальный и удалённый клиент; raw MCP и Code Mode. —
  `agent-proposed`/`fixed-by-test`; решение о мета-инструменте — за
  владельцем.
- **M-06 — обнаружение скиллов из мета-тулов без нового
  manifest-инструмента и без смены `skills/get`.** Новый
  манифест-мета-инструмент не вводится; пустой `list_resources {}` несёт
  `hint` про `skills/list` (свои + downstream), а `notExposed` учитывает
  `skillsDir`, а не только `expose`, и для `skill://` предлагает
  `read_resource({uri:...})`, а не `server`. `skills/get` не меняется: по
  спеке это манифест `{uri,frontmatter,resources}`, байты — через
  `resources/read`; три поверхности (`list_resources`, `resources/list`,
  `skills/list`) остаются как есть и не считаются split-brain. Ворота:
  own/dir/live/approved-copy скиллы, старый и новый протокол, свой/чужой
  ключ. — `agent-proposed`/`fixed-by-test`; вариант без нового инструмента
  — `joint`/выбор в рамках плана.
- **M-07 — валидация простых enum и строгий отказ по неизвестным ключам.**
  Простые строковые `enum` проверяются до апстрима с русским списком
  допустимых значений. Для схем с объявленными `properties` и без
  `additionalProperties:true` неизвестный ключ отклоняется строго (с
  подсказкой), а не молча пропускается; открытыми остаются schema-map, схемы
  без `properties`, `patternProperties`, conditional/$ref/dependent/
  unevaluated-конструкции. Алиасы в прокси не добавляются (в том числе
  `environment` → `id` для Arcane); формулировки подсказок приведены к
  фактическому исходу (`уйдут как есть` при локальном отказе, сообщение для
  разных `command`/`command_name` — `command и command_name должны
  совпадать`, в `invoke_many` с префиксом `calls[i]:`; при отсутствии обоих
  — `укажите command_name (или command)`). Ворота: живые
  gitea/raven/designer enum, gitea `filePath`, `invoke_many` с опечаткой и
  лишним ключом; regression-тесты preflight. — `agent-proposed`/
  `fixed-by-test`; строгий режим — `human-set` в рамках этого выбора.
- **M-09 — стадии `ms` и изоляция сброса сессии.** `raw.ms` и
  `envelope.ms` измеряют разные стадии — они разделены явно: `ms` — общее
  время вызова, `prepare_ms` — подготовка до апстрима (или до раннего
  отказа), `upstream_ms` — попытка апстрима (`callWithRetry`/`nestedInvoke`
  вместе с dial, ретраем, вызовом и маскированием/учётом внутри неё; 0,
  если попытка не началась). Сброс
  сессии после таймаута (`dropSessionIf`/`resetIf`) отвязывает зависшую
  сессию сразу и закрывает её в фоне, не обрывая параллельный вызов;
  следующий клиент получает свежую сессию. Старый p95 и цифры R1 не
  перетолковываются без нового замера. — `agent-proposed`/`fixed-by-test`.
- **M-10 — русские словоформы поиска без ослабления `read_only`.** Таблица
  русских словоформ расширена с 35 до 66 форм (группы search/log/deploy/
  symbol/definition/declaration/callers/references/unused), вес второго
  прохода `synonymBoost=0.4` без изменений; ranking оценивается на
  фиксированном RU/EN-наборе задач, `read_only` не ослабляется. —
  `fixed-by-test`.
- **M-12 — разгрузка встроенного скилла не выполнена, контракт
  синхронизирован.** Промежуточное сжатие
  `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` было 12175 → 11654 Б
  (−4.3%), затем синхронизация контракта по ревью (включая повторные правки)
  дала 13461 Б (+10.6% к базе); `references/` не выносились (тест требует
  ровно один ресурс), Playbooks/JS-блоки сокращены при сжатии под лимит
  теста 14000 Б, description (frontmatter) не изменён; хост-скиллы
  (включая тяжёлые) не трогались. — `partial`; разгрузка открыта.
- **Ограничения этапа.** Ветка — от `gh/dev` `d0d62b4`, PR — в `gh/dev`;
  без релиза, тега и мержа в `master`/`dev` в рамках этой работы. Хост-конфиг
  и хост-скиллы не трогаются (отдельная сессия после reload, см.
  UPSTREAM-NOTES.md); чужие issues не создаются; апстримы не «починены»
  заявлениями. В docs-фазе Go-код не правится. Выдуманные замеры, номера
  прогонов и обещания запрещены. — `human-set`.

## Почему не стали

- Менять все массивы ответов на объекты — нет: F-05 закреплён как вариант A,
  смена формата ломает клиентов и требует отдельного ADR.
- Делать URL tool-out самостоятельным ключом или снимать Bearer — нет: это
  намеренная защита (ADR 0017), а не дефект безопасности; проблема была в
  непонятном агенту маршруте (M-05).
- Вводить новый мета-инструмент чтения дампа и новый manifest-инструмент
  скиллов — нет без слова владельца; достаточно указателя/подсказки и
  исправленного `notExposed`.
- Менять `skills/get` или переименовывать поверхности скиллов — нет:
  контракт и документация корректны, реальная дыра была в M-06.
- Добавлять алиасы (`environment` → `id`, старые имена параметров) в прокси
  ради устаревших инструкций — нет: инструкции правятся по фактическим
  схемам, прокси не нормализует.
- Превращать preflight в полный JSON Schema-валидатор — нет: простые
  строковые enum и политика неизвестных ключей по `additionalProperties`,
  не больше.
- Нормализовать ответы апстрим-серверов в прокси — нет: §3 плана чинится в
  серверах/хосте/скиллах; здесь только реестр
  [UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md).
- Пересчитывать старые p95/объёмы R1 — нет: без нового замера на актуальной
  сборке цифры не переносятся.

## Что сделано

В ветке `fix/agent-ux-unified-plan` (закоммичено в `bebc465`, затем
`d8de035` и `958f77f`; PR #169):

- **P0 (M-01/M-02/M-03), `fixed-by-test`:** `internal/mcpserver/toolout.go`,
  `invoke_result.go`, `nested.go`, `invokemany.go` — единый поток усечения;
  превью среза из исходного текста; влезающие нетекстовые блоки остаются на
  проводе; `non_text_blocks` конверта считается по оригиналу до среза, а на
  проводе рядом с конвертом остаются только блоки среза; вложенный raw-дамп без `structuredContent`
  принимается при нетекстовом блоке (проверка происхождения не ослаблена);
  `invoke_many` >1 MiB — валидный JSON-массив со статусами и per-element
  spill/указателем/маркерами, вложение в error-элементе сохраняется,
  побочные вызовы не повторяются. Тесты —
  `internal/mcpserver/agent_ux_p0_test.go` (19 `TestAgentUXP0*`).
- **P1-pointer (M-04/M-05/M-09/M-07 п.4), `fixed-by-test`:**
  `toolout.go` — единый `toolOutPointer` (`original_bytes`, `kept_bytes`,
  `local_path` только локально, `ref`, HTTP `url`/`auth` =
  `Authorization: Bearer <ключ набора> + ?t=<токен выгрузки>`; ключ не
  светится) в `_meta["mcprig/tool-out"]` для text spill и raw/mixed
  fallback; `schema.go` — `minMaxBytes = 256`, ошибка `maxBytes: минимум
  256 байт; 0 = по умолчанию (каталоги — без лимита)`, максимум 1048576,
  семантика `0` сохранена; `invoke_result.go` — конверт 9 базовых ключей
  (`ok`, `server`, `command`, `ms`, `prepare_ms`, `upstream_ms`, `text`,
  `data`, `truncated`) + `error` при отказе + опциональные `tool_out` при
  наличии указателя и `non_text_blocks`; `ms` общее, `prepare_ms`/
  `upstream_ms` разделены (попытка включает dial/ретрай/вызов/учёт, 0 если
  не началась); `entry.go` — стадии вызова, предпроверка marker-бюджета до
  апстрима (HTTP URL и локальный путь; в `invoke_many` — каждый элемент)
  и сообщение `command и command_name должны совпадать` (`invoke_many` —
  `calls[i]: command и command_name должны совпадать`; оба отсутствуют —
  `укажите command_name (или command)`); `toolout_truncate.go` — порог
  глубины JSON 128 и бюджет 262144 слотов путей перед структурным обходом
  (глубже/шире — текстовый fallback с дампом); сбой записи дампа после
  выполненного апстрима возвращает превью с маркером `полный ответ не
  сохранён — ошибка выгрузки; вызов выполнен, не повторяйте`, сохраняя
  исход; `nested.go`/`toolout.go`/`invokemany.go` — нейтральные клиентские
  ошибки без абсолютных путей и `PathError`; `manager.go`/`resources.go` —
  описания, диапазон `256..1048576` и фактическое определение
  `upstream_ms`. Тесты — `internal/mcpserver/agent_ux_p1_test.go` (18
  `TestAgentUXP1*`), включая таймаут: сброс зависшей сессии отвязывает её и
  закрывает в фоне, не обрывая параллельный вызов.
- **M-06, `fixed-by-test`:** `internal/mcpserver/resources.go` — пустой
  `list_resources {}` несёт `hint` про `skills/list` и
  `read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`;
  `notExposed` для `skills` учитывает `skillsDir` и предлагает
  `read_resource` по URI, а не `server`. Тесты —
  `internal/mcpserver/agent_ux_m06_test.go` (4).
- **M-07, `fixed-by-test`:** `internal/mcpserver/preflight.go` — простые
  строковые `enum` отклоняются локально с русским списком допустимых
  значений; неизвестные ключи в схемах с объявленными `properties` без
  `additionalProperties:true` отклоняются строго (открыты schema-map, схемы
  без `properties`, `patternProperties`, conditional/$ref/dependent/
  unevaluated); подсказки не обещают передачу неизвестных ключей в апстрим
  при локальном отказе. Тесты —
  `internal/mcpserver/agent_ux_m07_preflight_test.go` (8).
- **M-10, `fixed-by-test`:** `internal/mcpserver/search.go` — таблица
  русских словоформ 66 форм (было 35), `synonymBoost=0.4`, `read_only` не
  ослаблен, фиксированный RU/EN baseline top-k. Тесты —
  `internal/mcpserver/agent_ux_m07_search_test.go` (3).
- **M-11, `docs`:** `codemap.md` — ссылка `internal/manager/runtime.go:861`
  исправлена на фактическую `Runtime.Reload` `:958`; карты
  `internal/mcpserver/codemap.md` (включая P1 и оставшиеся якоря
  `nested.go`/`toolout_truncate.go`) и `.slim/codemap.json` обновлены под
  изменения кода и согласованы: `node scripts/codemap.mjs update
  --root ./` → exit 0, `Updated .slim/codemap.json with 153 files`;
  `node scripts/codemap.mjs changes --root ./` → exit 0,
  `No changes detected.`; `node scripts/tests/codemap-test.mjs` → exit 0,
  `codemap-test: PASS`. `docs/en|ru/meta-tools.md` и `docs/en|ru/skills.md`
  синхронизированы с новыми контрактами (`maxBytes` 256..1048576, конверт
  и стадии, указатель, подсказка скиллов, enum/unknown-keys),
  `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]`.
- **M-12, `partial`:** встроенный
  `internal/mcpserver/skilldata/mcprig-usage/SKILL.md` промежуточно сжат
  12175 → 11654 Б (−4.3%), затем синхронизация контракта ревью дала 13461 Б
  (+10.6% к базе); разгрузка не выполнена, контракт синхронизирован;
  `references/` не выносились (тест требует ровно 1 ресурс),
  Playbooks/JS-блоки сокращены при сжатии под лимит теста 14000 Б, description
  (frontmatter) не изменён; хост-скиллы не трогались.
- **M-13 и аудит, `docs`:** `docs/history/audits/2027-01-01-agent-ux-round2/REPORT.md`
  — эратта к раунду 2 (§4.2 плана); `UPSTREAM-NOTES.md` — реестр
  внешних/апстрим-проблем (§3 плана); 9 аудиторских `.md` (раунды 1–2 и
  unified `PLAN.md`/`GPT-SOL-REVIEW.md`/`UPSTREAM-NOTES.md`), ADR 0021 и
  C17 — всего 11 `.md`, закоммичены в `bebc465` (не untracked); ссылки на
  них разрешаются; 6 тяжёлых файлов аудита остаются untracked и в коммиты
  не входят.
- **Повторные ревью (2027-01-02), `fixed-by-test`/`docs`:** после
  CHANGES REQUIRED от arbiter, proctor и paladin исправлены сбой spill после
  вызова (сохранение исхода апстрима), предпроверка локального пути и
  консервативный отказ всего батча, бюджет структурного обхода (глубина 128
  и 262144 слотов путей), честный защитный маркер со встроенным указателем в
  `invoke_many`, явное ограничение конверта по `maxBytes`, валидация
  `toolOutBase`, нейтральные клиентские ошибки чтения вложенного дампа;
  синхронизированы SKILL.md, `meta-tools.md` (EN/RU), openspec-требования,
  CHANGELOG и тесты. — `fixed-by-test`.
- **Этап документов:** этот ADR, [CURRENT-GOAL](../CURRENT-GOAL.md),
  [C17](../checkpoints/C17-agent-ux-unified-plan.md).

## Не проверено и остатки

- Финальная приёмка 2027-01-02: `bash scripts/gate.sh` и
  `bash scripts/gate.sh --full` — EXIT=0 на `d8de035` (sandbox-e2e,
  `panel.cjs` + `gui-phase4.cjs` 45/45, GUI 27/27, contract-e2e,
  deploy-matrix, docker build + smoke — OK; полный прогон с axe-core@4.14.1
  во временном `NODE_PATH`, хост не менялся; логи `gate-final.log`,
  `gate-full-final.log`). На `958f77f` локальный gate-958 упал только на
  известных тайминг-флейках `internal/manager` (reload-бюджет под внешней
  нагрузкой хоста: corp-messager jest ~88% CPU); изолированный
  `go test ./internal/manager -race` — PASS, CI verify — PASS; `958f77f`
  меняет только тесты. Подробности — в
  [C17](../checkpoints/C17-agent-ux-unified-plan.md).
- PR [#169](https://github.com/akrhin/mcprig/pull/169) — OPEN, MERGEABLE,
  base `gh/dev`, head `fix/agent-ux-unified-plan` (HEAD `958f77f`); CI run
  `53240918727` на `958f77f` — все 16 проверок PASS (verify, lint, secrets,
  acceptance, macos, windows, docker, contract-e2e, sandbox-e2e, docs, web,
  vuln, CodeQL, dependency-review, review); не мержился; мерж, подъём
  версии, тег и релиз — за владельцем.
- Живая приёмка PLAN §5 выполнена 2027-01-02 на бинаре из `958f77f` — PASS
  (13 проверок, `live-scenario-958.log`: initialize; MCP без токена 401;
  tools/list 10; list_commands; envelope+tool_out; GET /tool-out с Bearer+t
  200, без Authorization 401, без t отказ; maxBytes < 256 отказ; preflight
  unknown key отказ; invoke_many >1 MiB — валидный JSON с 2 ok; skills
  resource read 13461 Б; read_resource meta-tool; list_resources hint;
  набор остановлен).
- Структурный `_mcprig_truncated` не унифицирован: константа
  `truncatedMarker` — `internal/mcpserver/invoke_result.go:187`, а
  структурный срез в `internal/mcpserver/toolout.go` собирает маркер
  отдельно, без общего помощника/типа.
- В `toolOutPointer` (`internal/mcpserver/toolout.go:164-177`) нет поля
  `expires` — TTL выгрузки по указателю не сообщается.
- M-12 открыта: встроенный `mcprig-usage` промежуточно сжат на 4,3%, затем
  синхронизация контракта дала 13461 Б (+10,6% к базе), разгрузка не
  выполнена; тяжёлые хост-скиллы (например `samwaf`) и вынос в
  `references/` не делались.
- Открытые решения владельца (PLAN §7): нужен ли MCP-инструмент чтения
  дампа (M-05; сейчас только указатель и Bearer), допустимо ли менять
  контракт `invoke_many` (M-03 — формат массива F-05 вариант A сохранён) в
  MINOR/PATCH, нужен ли manifest-инструмент скиллов (M-06 — не вводился);
  строгий режим неизвестных ключей (M-07) реализован как `human-set` в
  рамках этого выбора.
- Не проверялось живьём: nested `text+image` без структуры на реальном
  стенде (M-02 — тесты in-process), батч >1 MiB с реальными побочными
  эффектами (M-03 — тест без реальных записей), SocratiCode
  `codebase_impact` на точной фикстуре, XERJ semantic `query`,
  QB dry-run маскирование, Fast-Websearch отказ всех источников.
- Хост-конфиг, хост-скиллы и `~/.config/opencode/AGENTS.md` не трогались;
  апстрим-проблемы M-08 сведены в UPSTREAM-NOTES, чужие issues не
  создавались.

## Ссылки

- План и ревью: [PLAN.md](../history/audits/2027-01-01-agent-ux-unified/PLAN.md),
  [GPT-SOL-REVIEW.md](../history/audits/2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md),
  [UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md),
  [REPORT.md раунда 2](../history/audits/2027-01-01-agent-ux-round2/REPORT.md),
  [REPORT.md раунда 1](../history/audits/2026-12-26-agent-ux/REPORT.md).
- Предыдущие решения: [0020](0020-p6-r4-rework.md),
  [0019](0019-gpt-audit-516ac733.md),
  [0018](0018-agent-audit-2026-12-26.md),
  [0017](0017-agent-defects-fixes.md).
- Текущий этап: [CURRENT-GOAL](../CURRENT-GOAL.md), приёмка —
  [C17](../checkpoints/C17-agent-ux-unified-plan.md).
- Контракт мета-инструментов и скиллов: [meta-tools](../en/meta-tools.md),
  [skills](../en/skills.md).
