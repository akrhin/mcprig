# C17 — Единый план агентского UX: P0/P1 реализованы

- **Дата:** 2027-01-01
- **Этап:** ветка `fix/agent-ux-unified-plan` от `gh/dev` `d0d62b4`
  (merge PR #166, P7 `fix/p6-residual-hardening`); HEAD == `d0d62b4` —
  коммита и PR ещё нет, PR пойдёт в `gh/dev`. Релиз не выполняется;
  `master`, теги, хост-конфиг и хост-скиллы не трогаются.
- **Статус:** P0 (M-01/M-02/M-03) и P1-pointer (M-04/M-05/M-09/M-07 п.4)
  реализованы в рабочем дереве; M-06/M-07/M-10/M-11 реализованы, M-12 —
  разгрузка не выполнена, контракт синхронизирован; фаза Docs-final (ADR
  [0021](../decisions/0021-agent-ux-unified-plan.md),
  `docs/CURRENT-GOAL.md`, этот файл) завершена. Focused/package-прогоны и
  финальные ворота Docs-final (validator на итоговом дереве) — PASS;
  полный `gate.sh`/`--full` после P1 не запускался, живая приёмка PLAN §5 —
  впереди (см. «Финальные ворота Docs-final»). Повторные ревью
  arbiter/proctor/paladin (2027-01-02) дали CHANGES REQUIRED; правки по ним
  внесены в код, тесты и документацию (см. «Повторные ревью» ниже).
- **Провенанс:** цель и ограничения — `human-set`; единый план и решения —
  `agent-proposed` ([PLAN.md](../history/audits/2027-01-01-agent-ux-unified/PLAN.md)
  §2/§5, ревью
  [GPT-SOL-REVIEW.md](../history/audits/2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md));
  реализация, тесты и кодировка — `fixed-by-test` (M-01…M-07, M-09, M-10);
  M-11 и эратта M-13 — `docs`; M-12 — `partial`; M-08 — `external`
  ([UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md));
  формулировки HDAE — `joint`.
- **Ссылки:** решение — [0021](../decisions/0021-agent-ux-unified-plan.md);
  план и ревью —
  [PLAN.md](../history/audits/2027-01-01-agent-ux-unified/PLAN.md),
  [GPT-SOL-REVIEW.md](../history/audits/2027-01-01-agent-ux-unified/GPT-SOL-REVIEW.md),
  [UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md),
  [REPORT.md раунда 2](../history/audits/2027-01-01-agent-ux-round2/REPORT.md),
  [REPORT.md раунда 1](../history/audits/2026-12-26-agent-ux/REPORT.md);
  предыдущие — [0020](../decisions/0020-p6-r4-rework.md),
  [C16](C16-acceptance-fixes-0.10.0.md); текущий этап —
  [CURRENT-GOAL](../CURRENT-GOAL.md).

## Capability

Что реально работает в дереве (наблюдаемо через тесты `internal/mcpserver`):

- **Выдача с вложениями (M-01/M-02):** срез ответа `text + image` сохраняет
  влезающие нетекстовые блоки на проводе, превью строится из исходного
  текста (не из сериализованного `CallToolResult` и не из base64);
  `non_text_blocks` конверта считается по оригиналу до среза, а на проводе
  рядом с конвертом остаются только блоки, уцелевшие в срезе (снятый блок —
  в дампе/указателе), и `maxBytes` ограничивает внутренний ответ — обёртка
  `content[0]` может превышать его на поля конверта. Вложенный набор восстанавливает raw-дамп `text+image` без
  `structuredContent`, если дамп подтверждён признаком происхождения
  (sidecar/заголовок) и несёт нетекстовый блок; обычный текстовый JSON
  остаётся текстом.
- **Большой батч `invoke_many` (M-03):** пачка >1 MiB остаётся валидным
  JSON-массивом записей со статусами (`ok`/`error`/`ms`), `result`
  элементов урезается с per-element spill в tool-out, коротким указателем
  или честным маркером; вложение в error-элементе сохраняется; побочные
  вызовы не повторяются.
- **Минимальный `maxBytes` (M-04):** положительный `maxBytes < 256`
  отклоняется до апстрима ошибкой `maxBytes: минимум 256 байт; 0 = по
  умолчанию (каталоги — без лимита)`; семантика `0` сохранена
  (`invoke_command`/`read_resource`/`get_prompt` — дефолт 32768, каталоги —
  без лимита), максимум 1048576. При `maxBytes > 0` на HTTP-наборе или
  локальном пути клиента не помещающийся наихудший маркер отбивается до
  апстрима (`URL/путь выгрузки не помещается … вызов не отправлен`, без
  дампа), `invoke_many` консервативно отбивает каждый элемент; защитный
  fallback после вызова сохраняет дамп/указатель, честно сообщает о
  нехватке лимита без совета повторять вызов и встраивает указатель в
  строковый элемент батча; сбой записи дампа после выполненного апстрима
  сохраняет исход и превью с маркером «вызов выполнен, не повторяйте».
  Структурный срез пропускает деревья глубже 128 уровней и шире 262144
  слотов путей (текстовый fallback с дампом).
- **Указатель на дамп (M-05):** один `toolOutPointer` в
  `_meta["mcprig/tool-out"]` и `envelope.tool_out` (только при наличии
  указателя; структурный срез хранит его в `_mcprig_truncated`) —
  `original_bytes`, `kept_bytes`, `local_path` только локально, `ref`, для
  HTTP `url` и `auth` = `Authorization: Bearer <ключ набора> + ?t=<токен
  выгрузки>`; сам ключ набора не светится. Ручной
  `transport.toolOutBase` валидируется (http/https, хост, без
  userinfo/query/fragment). Защита Bearer + токен (ADR 0017) не ослаблена;
  новый мета-инструмент чтения дампа не вводился.
- **Конверт и стадии (M-09):** 9 базовых ключей (`ok`, `server`,
  `command`, `ms`, `prepare_ms`, `upstream_ms`, `text`, `data`,
  `truncated`) + `error` при отказе + опциональные `tool_out` при наличии
  указателя и `non_text_blocks` (счётчик по оригиналу; на проводе только
  уцелевшие блоки); `maxBytes` ограничивает внутренний результат, обёртка
  `content[0]` может превышать его; `ms` — общее время, `prepare_ms` — подготовка до апстрима (или до
  раннего отказа), `upstream_ms` — попытка апстрима (`callWithRetry`/
  `nestedInvoke` с dial, ретраем, вызовом и маскированием/учётом внутри;
  0, если попытка не началась).
  Таймаут отвязывает зависшую сессию (`dropSessionIf`/`resetIf`) и
  закрывает её в фоне, не обрывая параллельный вызов; следующий клиент
  получает свежую сессию.
- **Алиасы `command`/`command_name` (M-07 п.4):** равные допустимы; разные —
  `command и command_name должны совпадать` (в `invoke_many` с префиксом
  `calls[i]:`); оба отсутствуют — `укажите command_name (или command)`.
- **Скиллы из мета-тулов (M-06):** пустой `list_resources {}` отдаёт
  `hint` про `skills/list` и
  `read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`;
  `notExposed` для `skills` учитывает `skillsDir` и предлагает
  `read_resource` по URI, а не `server`.
- **Preflight (M-07):** простые строковые `enum` отклоняются локально с
  русским списком допустимых значений; неизвестные ключи в схемах с
  объявленными `properties` без `additionalProperties:true` отклоняются
  строго (открыты schema-map, схемы без `properties`, `patternProperties`,
  conditional/$ref/dependent/unevaluated); подсказки не обещают передачу
  неизвестных ключей в апстрим при локальном отказе.
- **Поиск (M-10):** 66 русских словоформ (было 35) при `synonymBoost=0.4`,
  `read_only` не ослаблен, фиксированный RU/EN baseline top-k.

## Что сделано

- **Код (рабочее дерево, без коммита):** `internal/mcpserver/toolout.go`,
  `invoke_result.go`, `invokemany.go`, `nested.go`, `schema.go`,
  `entry.go`, `preflight.go`, `resources.go`, `search.go`, `manager.go`;
  встроенный скилл `internal/mcpserver/skilldata/mcprig-usage/SKILL.md`
  промежуточно сжат 12175 → 11654 Б (−4.3%), затем синхронизация контракта
  ревью дала 13461 Б (+10.6% к базе; разгрузка не выполнена, `references/`
  не выносились, Playbooks/JS-блоки сокращены при сжатии под лимит теста
  14000 Б, description (frontmatter) не изменён); `codemap.md` (`Runtime.Reload` `:958`),
  `internal/mcpserver/codemap.md` (fixer: включая P1 и оставшиеся якоря
  `nested.go`/`toolout_truncate.go`) и `.slim/codemap.json` — согласован:
  `node scripts/codemap.mjs update --root ./` → exit 0,
  `Updated .slim/codemap.json with 153 files`; `node scripts/codemap.mjs
  changes --root ./` → exit 0, `No changes detected.`;
  `node scripts/tests/codemap-test.mjs` → exit 0, `codemap-test: PASS`;
  `docs/en|ru/meta-tools.md`, `docs/en|ru/skills.md`,
  `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]`.
- **Тесты:** `internal/mcpserver/agent_ux_p0_test.go` (19 `TestAgentUXP0*`),
  `agent_ux_p1_test.go` (18 `TestAgentUXP1*`), `agent_ux_m06_test.go` (4),
  `agent_ux_m07_preflight_test.go` (8), `agent_ux_m07_search_test.go` (3);
  правки существующих тестов под новый контракт (`invoke_result_test.go`,
  `invokemany_test.go`, `preflight_*_test.go`, `toolout_*_test.go`,
  `listcommands_test.go`, `tools_test.go`, `meta_schemas_f5_test.go` и др.).
- **Повторные ревью (2027-01-02):** `toolout.go`/`invoke_result.go`/
  `entry.go`/`invokemany.go` — сбой spill после вызова сохраняет исход и
  превью с маркером без повтора, предпроверка локального пути и всех
  элементов батча, встроенный указатель в fallback-элементе,
  `non_text_blocks` по оригиналу при блоках только из среза;
  `toolout_truncate.go` — глубина 128 и бюджет 262144 слотов путей;
  `config.go`/`setconfig.go` — валидация `toolOutBase`; `nested.go` —
  нейтральные ошибки чтения; `manager.go`/`preflight.go` — описания и
  подсказки; синхронизированы SKILL.md, `meta-tools.md` EN/RU, openspec,
  CHANGELOG, тесты. Тесты — `TestAgentUXWideStructuredFallsBackToText`,
  `TestAgentUXDeepDepthBoundary`,
  `TestAgentUXP1M09SlowFailedDialCountsUpstream`,
  `TestRestoreNestedAnswerReadErrorNeutral`,
  `TestLoadTransportToolOutBaseRejectsUnsafe` и границы/локальный путь/
  смешанный батч в `agent_ux_p0_test.go`/`agent_ux_p1_test.go`.
- **Документы этапа:** ADR
  [0021](../decisions/0021-agent-ux-unified-plan.md),
  [CURRENT-GOAL](../CURRENT-GOAL.md) (вершина переведена на текущий этап,
  история P6/P7 отделена), этот чекпоинт; эратта раунда 2 в
  `docs/history/audits/2027-01-01-agent-ux-round2/REPORT.md` и реестр
  [UPSTREAM-NOTES.md](../history/audits/2027-01-01-agent-ux-unified/UPSTREAM-NOTES.md).
- **Аудит-состав Docs-final:** в рабочем дереве 9 неотслеживаемых `.md`
  аудита (раунд 1: `REPORT.md`, `AGENT-BRIEF.md`,
  `evidence/{builtin-mcprig-usage,hunter-errors,janitor-deadcode}.md`;
  раунд 2: `REPORT.md`; unified: `PLAN.md`, `GPT-SOL-REVIEW.md`,
  `UPSTREAM-NOTES.md`); вместе с ADR 0021 это 10 новых `.md` (до C17),
  после C17 — 11 untracked `.md`. Ссылки на них из ADR/CURRENT-GOAL/PLAN/
  UPSTREAM-NOTES/REPORT разрешаются; новых ссылок на иные `.md` нет.

## Ворота и доказательства

Промежуточные focused/package-прогоны полос P0/P1/M-07 (логи — у
validator; это не финальные ворота Docs-final):

| Прогон | Результат |
|---|---|
| focused P0 (`go test ./internal/mcpserver -run 'TestAgentUXP0' -race -count=1`) | `ok …/internal/mcpserver 1.426s` (`focused-agentuxp0.log`) |
| focused P1 | PASS, `ok …/internal/mcpserver 67.869s` (`validator-p1-focused.log`) |
| package `internal/mcpserver` после P1 | `ok …/internal/mcpserver 280.076s` (`validator-p1-full.log`) |
| `internal/httplisten` (tool-out auth) | PASS, `ok …/internal/httplisten 1.146s` (`validator-p1-auth.log`) |
| M-07 search baseline | PASS, `ok …/internal/mcpserver 13.102s` (`m07_final_test.log`) |

Что проверяют автоматические тесты: контракт выдачи и формы ответов на
уровне `internal/mcpserver` (in-process фикстуры), валидацию preflight,
обнаружение скиллов и ранжирование поиска, tool-out через
`internal/httplisten`. Чего они НЕ проверяют: живые апстрим-серверы,
установленную сборку, панель/контракт-e2e/sandbox/deploy-matrix, полный
`gate.sh --full`, CI после пуша.

### Финальные ворота Docs-final

**Контрольный перепрогон на финальном дереве** (validator, после правок
C17/ADR/CURRENT-GOAL по codemap; HEAD `d0d62b4`; `git diff --stat` →
`40 files changed, 2756 insertions(+), 1059 deletions(-)`; `git status
--short` до и после прогона совпал — дерево не менялось) — PASS, все
exit 0:

| Команда | Exit | Результат |
|---|---:|---|
| `bash scripts/docs-check.sh` | 0 | `ok links resolve`, `ok no personal paths`, `ok no orphans`, `ok language parity`, `ok heading structure (21 pairs)`, `ok volume within 5% (wc -m, 21 pairs)`, `ok anchors (35)`, `ok doc freshness (code-derived facts)` |
| `git diff --check` | 0 | пусто |
| `bash scripts/tests/release-changelog-links-test.sh` | 0 | `release-changelog-links test: PASS` |
| `bash scripts/tests/release-docs-check-test.sh` | 0 | `release-docs-check test: PASS` |
| `node scripts/tests/codemap-test.mjs` | 0 | `codemap-test: PASS` |
| `go test ./internal/mcpserver -run 'TestDocs\|TestAgentUXP0\|TestAgentUXP1\|TestToolDefsTDQS' -race -count=1 -v` | 0 | `PASS`, `ok github.com/akrhin/mcprig/internal/mcpserver 40.227s`; RUN=80, `--- PASS`=80 (включая подтесты), FAIL=0, SKIP=0 |

Актуальные логи: `validator-p4-final-2183618/01-docs-check.log`,
`02-diff-check.log`, `03-release-changelog-links-test.log`,
`04-release-docs-check-test.log`, `05-codemap-test.log`,
`06-go-test.log`, `07-untracked-md.log`, `08-diff-stat.log`,
`status-before.txt`/`status-after.txt`, `head.txt`.

`git ls-files --others --exclude-standard -- '*.md'` на финальном дереве →
11 untracked `.md`: C17, ADR 0021 и 9 аудиторских (раунд 1:
`REPORT.md`, `AGENT-BRIEF.md`, `evidence/builtin-mcprig-usage.md`,
`evidence/hunter-errors.md`, `evidence/janitor-deadcode.md`; раунд 2:
`REPORT.md`; unified: `PLAN.md`, `GPT-SOL-REVIEW.md`, `UPSTREAM-NOTES.md`).

**Предварительный прогон** (validator, `validator-p4-2152148`, до
обновления C17) — тоже PASS, все exit 0: `git diff --stat` → `40 files
changed, 2748 insertions(+), 1059 deletions(-)`; `go test` → `PASS`,
`ok … 47.056s`, RUN=80/PASS=80/FAIL=0/SKIP=0; логи
`validator-p4-2152148/01-docs-check.log` … `08-diff-stat.log`,
`status-before.txt`/`status-after.txt`, `head.txt`. Цифры выше (2756
insertions, 40.227s) — актуальные для финального дерева.

`bash scripts/gate.sh` и `bash scripts/gate.sh --full` не запускались —
остаются непроверенными (см. «Не проверено / открытое»). Старые логи
(`validator-p1-focused.log`, `validator-p1-full.log`,
`validator-p1-auth.log`, `m07_final_test.log`) — промежуточные, не
финальные.

## Проверка человеком

1. Просмотреть diff рабочего дерева (`git status --short`, `git diff`) и
   ADR [0021](../decisions/0021-agent-ux-unified-plan.md): реализация P0/P1,
   M-06/M-07/M-10/M-11, частичная M-12, состав документов.
2. Запустить `bash scripts/gate.sh --full` и живой сценарий PLAN §5 на
   установленной dev-сборке (финальные docs-ворота уже пройдены, см.
   выше): screenshot+`maxBytes`/
   `envelope`, nested `text+image` без `structuredContent`, батч >1 MiB,
   enum/неизвестный ключ, скиллы из мета-клиента, tool-out без ФС/с Bearer.
3. Создать PR в `gh/dev`, дождаться CI и ревью; подтвердить, что `master`,
   теги и релиз не затронуты.
4. Отдельной сессией после reload — хост-скиллы и
   `~/.config/opencode/AGENTS.md` (UPSTREAM-NOTES); решения владельца из
   PLAN §7.

## Не проверено / открытое

- Полный `gate.sh`/`--full` после P1 не запускался; есть focused/package-
  прогоны и финальные ворота Docs-final (таблицы выше).
- Коммита и PR ещё нет: HEAD == `gh/dev` `d0d62b4`; PR в `gh/dev`, CI после
  пуша; мерж, версия, тег, релиз — за владельцем.
- Живая приёмка PLAN §5 на установленной сборке не выполнялась.
- Решения владельца PLAN §7: MCP-инструмент чтения дампа (M-05; сейчас
  только указатель и Bearer), контракт `invoke_many` (M-03) в
  MINOR/PATCH, manifest-инструмент скиллов (M-06). Строгий режим
  неизвестных ключей (M-07) реализован.
- Не проверялось живьём: nested `text+image` на реальном стенде (M-02 —
  in-process тесты), батч >1 MiB с реальными побочными эффектами (M-03 —
  тест без записей), SocratiCode `codebase_impact` на точной фикстуре,
  XERJ semantic `query`, QB dry-run маскирование, Fast-Websearch отказ
  всех источников; апстрим-проблемы M-08 не исправлялись и issues не
  создавались.
- Хост-конфиг, хост-скиллы и `~/.config/opencode/AGENTS.md` не трогались.

## Известные ограничения

- Структурный `_mcprig_truncated` не унифицирован: константа
  `truncatedMarker` — `internal/mcpserver/invoke_result.go:187`, а
  структурный срез в `internal/mcpserver/toolout.go` собирает маркер
  отдельно, без общего помощника.
- В `toolOutPointer` (`internal/mcpserver/toolout.go:164-177`) нет поля
  `expires` — TTL выгрузки по указателю не сообщается.
- M-12 открыта: встроенный `mcprig-usage/SKILL.md` промежуточно сжат на
  4.3% (12175 → 11654 Б), затем синхронизация контракта дала 13461 Б
  (+10.6% к базе); разгрузка не выполнена; вынос в `references/` и
  тяжёлые хост-скиллы (например `samwaf`) не делались.
- Аудиторские 9 `.md`, ADR 0021 и C17 пока untracked в рабочем дереве;
  коммит — за оркестратором.
- `docs/en|ru/meta-tools.md`, `docs/en|ru/skills.md`, `CHANGELOG*` и карты
  кода обновлены в том же дереве параллельными полосами; `codemap.md`
  (`Runtime.Reload` `:958`), `internal/mcpserver/codemap.md` (fixer: P1 и
  оставшиеся якоря `nested.go`/`toolout_truncate.go`) и
  `.slim/codemap.json` согласованы: `node scripts/codemap.mjs update
  --root ./` → exit 0, `Updated .slim/codemap.json with 153 files`;
  `node scripts/codemap.mjs changes --root ./` → exit 0,
  `No changes detected.`; `node scripts/tests/codemap-test.mjs` → exit 0,
  `codemap-test: PASS`.
