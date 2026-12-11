# Спека: внешние источники скиллов MCP-серверов

**Архив (2026-12-11).** Документ — снимок требований к 0.9.5 на базе 0.9.4
`c66d208`, superseded: часть решений реализована иначе в 0.9.5
(`skills.lock.json` version 2, hash по всему frontmatter). Main-спека OpenSpec
по внешним источникам отложена до закрытия D1–D5: в 0.9.5 не реализованы
R-Q-9, R-Q-11, R-L-2/3/6, R-A-4/5, R-SEC-3. Актуальный контракт —
[docs/en/skills.md](../en/skills.md) и [docs/ru/skills.md](../ru/skills.md);
журнал дефектов — раздел 9 этого файла.

**Статус:** рабочая спека требований к 0.9.5. Источник требований для
отложенной main-спеки OpenSpec `skills-external-sources` (до закрытия D1–D5,
раздел 9); поведение продукта описывают
[skills.md](../en/skills.md) и [configuration.md](../en/configuration.md), эта
страница фиксирует контракт и расхождения реализации с ним.
**Дата:** 2026-12-10.
**База реализации:** `master` `c66d208` (релиз 0.9.4, 2026-12-10); рабочее
дерево спеки — `post-095/spec-skills` от `78be6c6`.
**Провенанс:** `human-set` — пять дефектов живой приёмки 2026-12-10 (ниже,
раздел 9); `agent-proposed` — формулировки требований и тестов; `fixed-by-test` —
только там, где назван существующий тест.

## 1. Задача и границы

Набор отдаёт скиллы двух родов:

- **extension** — сервер сам объявляет расширение
  `io.modelcontextprotocol/skills` и отдаёт скиллы по протоколу;
- **dir** — каталог файлов на диске, который читает сам прокси по полю сервера
  `skillsDir`, без сессии и процесса сервера.

Оба рода живут в одном namespace `skill://mcprig/<server>/<name>/…`, проходят
один карантин, одни копии, права и пределы. Требования ниже относятся к обоим,
если не сказано иное.

### Не-цели

- Наблюдение за каталогом (inotify); перечитывание — старт, SIGHUP/reload и
  чтение по запросу.
- Правка файлов `skillsDir` из панели: каталог только читается.
- Удалённые источники (http, git, npm install), автопоиск каталогов в
  `npx`/`uv`/плагинах.
- Привязка скилла к агенту или ключу: это делают клиент и профили; mcprig
  привязывает скилл к серверу.
- Замена расширения MCP: сервер с расширением продолжает работать как сейчас.

## 2. `skillsDir`: путь

**R-SD-1.** `skillsDir` — строковое поле сервера в `servers.json`, рядом с
`expose`; пустое значение — источника нет. Поле допустимо у stdio- и
url-серверов: каталог читает прокси, сервер к нему отношения не имеет.

**R-SD-2.** Путь абсолютный либо очищенный относительный от каталога набора
`<dataDir>/sets/<id>` (там же, где `servers.json`). Относительный путь не
содержит `..` и должен быть очищен; абсолютный принимается как есть — его
`..`/`./` не переписываются, запрет действует только на запрещённое дерево
(R-SD-5). `~` не раскрывается ни в каком виде.

**R-SD-3.** `${VAR}` раскрывается процессом набора тем же раскрывателем, что
`env`/`headers`. Ссылка `{file:…}` запрещена: это путь, а не секрет. Служебные
переменные менеджера запрещены. Пустое значение `${VAR}` даёт пустой путь —
это «каталог не задан», без ошибки.

**R-SD-4.** Отбиваются как `ConfigError` сервера: NUL-байт, обратный слэш,
путь длиннее 4096 байт, относительный путь с `..`, неочищенный относительный
путь (`./`, двойные и хвостовые слэши). Относительный путь, начинающийся с
`skills-downstream` или `skills.lock.json`, отбивается уже при разборе записи.

**R-SD-5.** Запрещённое дерево: сам каталог набора, любой его предок, каталог
`<setDir>/skills-downstream` и файл `<setDir>/skills.lock.json`. Симлинки
резолвятся; проверка повторяется на каждом чтении, потому что ссылку можно
перенацелить после загрузки конфига. Скилл не должен уметь одобрить сам себя.

**R-SD-6.** Отсутствующий или нечитаемый каталог — ошибка сервера в
`_meta.skills.errors[<server>]`, а не «нет скиллов»: оператор назвал путь, его
исчезновение должно быть видно. Пустой каталог даёт ноль скиллов без ошибки.
Битый `SKILL.md` пропускает только свой скилл с причиной в
`_meta.skills.skipped`; соседние скиллы работают.

**R-SD-7.** `skillsDir` только читается. Ни одного файла в каталоге сервера
mcprig не создаёт и не меняет.

## 3. Формат каталога и frontmatter

**R-FMT-1.** Поддерживаются две раскладки, определяемые по содержимому:

- **родитель скиллов** — `SKILL.md` в каждом прямом подкаталоге: один скилл на
  подкаталог, имя = имя каталога = `frontmatter.name`;
- **один скилл** — `SKILL.md` прямо в `skillsDir`: один скилл, имя берётся из
  `frontmatter.name`, имя каталога игнорируется.

**R-FMT-2.** Во второй раскладке имя каталога может не совпадать с именем
скилла (`assets/skill/` с `name: designer-skill`). URI всегда несёт имя
скилла, а не имя каталога.

**R-FMT-3.** Симлинкованный подкаталог не считается скиллом: обходятся только
настоящие прямые подкаталоги. Симлинк-файл внутри скилла — ресурс, только если
цель остаётся внутри каталога скилла; выходящая ссылка в манифест не попадает.

**R-FMT-4.** Frontmatter — YAML между строками `---`; парсер обязан разбирать
его так же, как клиент (opencode сверяет frontmatter из `skills/list` и
`skills/get` с YAML в `SKILL.md` ключ за ключом). Обязательна поддержка
блочных скаляров `description: >`, `>-`, `|`, `|-` и quoted-значений:
целевой файл socraticode использует `description: >-`. Неизвестные ключи не
отбивают скилл; `": "` внутри значения без кавычек разбирается по правилам
YAML (ошибка — только если YAML невалиден).

**R-FMT-5.** Проверки скилла одинаковы для обеих раскладок: имя 1..64 строчных
Unicode-букв, цифр и неподряд идущих дефисов без дефиса по краям; описание
1..1024 руны; 1..512 файлов, включая `SKILL.md`; не больше 16 MiB суммарно;
digest `sha256:` из 64 строчных hex; каждый путь ресурса очищен, относителен и
лежит внутри каталога скилла.

**R-FMT-6.** Пределы агрегата: 1024 скилла на сервер, 8192 на набор; в
`_meta.skills.skipped` называется не больше 64 индивидуальных отказов, каждый
срез оставляет маркер. Молчаливого среза нет.

## 4. `skillsPriority`: два источника у сервера

**R-PRI-1.** `skillsPriority` принимает `extension` и `dir`; пустое значение
означает `extension`. Любое другое значение — `ConfigError` сервера: тихо
выбрать источник нельзя. Инструменты такого сервера остаются доступны,
скиллы — нет.

**R-PRI-2.** `skillsDir` и `expose: ["skills"]` можно задать вместе. Читается и
отдаётся ровно один источник, выбранный `skillsPriority`; проигравший не
читается, не сканируется и не поднимает сессию. Слияния двух источников нет.

**R-PRI-3.** В `_meta.skills.skipped` при обоих источниках ровно одна запись
уровня сервера с причиной `source ignored by priority`, а не запись на каждый
скилл.

**R-PRI-4.** `skillsDir` не требует `expose`: каталог сам является допуском.
Для extension допуск по-прежнему `expose: ["skills"]`.

**R-PRI-5.** Смена `skillsPriority` переключает отдаваемый манифест. Если его
hash отличается от одобренного, скилл уходит в `seen`/`pending`, а клиент
продолжает получать последнюю одобренную копию до одобрения.

## 5. Карантин и копии

**R-Q-1.** Карантин обязателен и неотключаем: файлы инструмента меняются при
обновлении пакета, подмена не должна доехать до агента молча. Ключ записи —
`<server>/<name>`.

**R-Q-2.** Первое появление скилла одобряется само (`approvedBy: "auto"`) и
копируется.

**R-Q-3.** Изменение манифеста: новый hash пишется в `seen`, скилл читается
`changed`/`pending`; новые байты не отдаются ни в `skills/list`, ни в
`skills/get`, ни в `resources/read`. Клиент получает последнюю одобренную
копию.

**R-Q-4.** Возврат манифеста к одобренному hash сам снимает `seen`.

**R-Q-5.** Битый или незаписываемый `skills.lock.json` — отказ по всем
скиллам, включая копии (fail-closed): решение брать неоткуда.

**R-Q-6.** Один вердикт обслуживает `skills/list`, `skills/get` и
`resources/read`; список не показывает то, чего чтение не отдаст.

**R-Q-7.** Копия — `<setDir>/skills-downstream/<server>/<name>/` плюс маркер
`<name>.mcprig.json` рядом с каталогом. Маркер пишется последним; в нём
одобренный hash, hash всего frontmatter и манифест. Байты каждого файла
сверяются с digest и размером манифеста при каждом чтении; расхождение —
отказ.

**R-Q-8.** Общий бюджет namespace копий — 64 MiB на набор. Копия, которая не
помещается, не пишется (старая остаётся); это видно в логе.

**R-Q-9.** Материализация выполняется на успешном `skills/list`,
`skills/get` или `resources/read` для допущенного манифеста. **Одобрение
обязано материализовать копию само** (см. R-A-3): после ответа approve копия
для одобренного hash уже существует и проверяется, а не появляется «когда-то
после reload». Reload набора downstream не сканирует и копию не пишет. Если
копию записать не удалось (ошибка, бюджет 64 MiB), approve обязан вернуть
ошибку и оставить hash в `pending`: lock не может одобрить версию, копии
которой нет.

**R-Q-10.** Одобренная копия переживает выключенный, сломанный или
недоступный сервер: файлы пришли с диска. Удаление сервера из набора удаляет
его namespace копий; каталог на диске не трогается.

**R-Q-11.** Манифест, который видит клиент, и байты, которые он получает,
обязаны совпадать: `size` и `digest` каждого ресурса описывают ровно те байты,
что ушли в ответ. Маскировка, перекодирование или иное изменение тела скилла
без пересчёта манифеста запрещены (см. R-SEC-3 и дефекты 1–2).

## 6. `skills.lock.json`, hash, approve

**R-L-1.** Файл — `<dataDir>/sets/<id>/skills.lock.json`. Схема:
`{"skills": {"<server>/<name>": {"hash", "seen", "approvedAt", "approvedBy"}}}`.
Отсутствующий файл — «одобрений нет», обычный старт; битый — fail-closed.

**R-L-2.** **Версия формата.** Сейчас поля версии нет: `SkillFile` содержит
только `skills` (`internal/toollock/toollock.go:44-46`). Требование 0.9.5:
явное поле `"version": 1`. Файл без поля читается как версия 1 (обратная
совместимость); неизвестная версия — ошибка и fail-closed, а не тихое
угадывание.

**R-L-3.** Hash одобрения — sha256 канонического JSON `{uri, name,
description, resources[{uri,digest,size}]}`, ресурсы отсортированы по
`(uri, digest, size)`; в lock и в `hash` это 64 строчных hex **без** префикса
`sha256:` (префикс несёт только `digest` ресурса, R-FMT-5). Digest каждого
ресурса — sha256 его сырых байтов. Hash не зависит от порядка файлов у
апстрима. Остальной frontmatter в lock не входит: его закрывает `fullHash`
маркера копии. Байты в hash входят только через digest ресурса.

**R-L-4.** Файл пишут два процесса — набор (замечает изменение) и панель
(одобряет). Единственный писатель — `toollock.UpdateSkills`: межпроцессный
flock на `<path>.lock` плюс атомарная замена файла. Потерянная запись чужого
одобрения запрещена.

**R-L-5.** Approve доступен из панели и CLI
(`mcprig approve --skill --set <set> <server>/<name>`), пишет
`approvedBy: "panel"`; поле автора из тела запроса не принимается. CLI и
панель идут одним маршрутом.

**R-L-6.** Approve фиксирует ровно ту версию, которую видел человек:
прочитанный при одобрении манифест, его hash и материализованная копия — одна
версия. Если `SKILL.md` изменился между показом и одобрением, approve не
одобряет невиданную версию: ответ — конфликт/«нечего одобрять», запись
остаётся `pending`. Гонка не превращается в `approvedBy: "panel"`.

## 7. Панель и API

**R-A-1.** Поля сервера проходят через серверный API: `POST /api/servers`,
`PUT /api/servers/<name>`, `DELETE /api/servers/<name>`
(`internal/manager/api.go:646-651`). `skillsDir` и `skillsPriority`
сохраняются в реестре и `servers.json`, переживают импорт/экспорт
(`internal/registry/importexport.go:154-159`); неизвестные поля по-прежнему
отбиваются.

**R-A-2.** `GET /api/sets/<id>/skills` — инвентарь. Ответ:
`{"enabled", "dir", "skills": [...], "counts": {"embedded","dir","server",
"downstream","pending","approved"}, "errors": [...], "lock": [...]}`. Строка
`skills` несёт `origin` (`embedded`/`set`/`dir`), `editable`, для `dir` —
`server` и `active`. Строка `lock` несёт `origin` (`copy`/`live`), `pending`,
`source` (`dir`/`extension`), `hash`, `approvedHash`, `state`.

**R-A-3.** `POST /api/sets/<id>/skills/approve` принимает `{server, skill}`
или `{all: true}`, отвечает `{"approved": [...]}`; `409`, когда одобрять
нечего. Ответ отражает фактическое состояние файла после записи. Approve
запускает reload набора, но reload downstream не сканирует и копию не пишет;
approve **не** считается завершённым, пока копия одобренной версии не
материализована и не проверена (R-Q-9, R-L-6).

**R-A-4.** Инвентаризация панели не требует restart набора. До restart
`GET /api/sets/<id>/skills` обязан:

- показывать `pending` для скилла, чей манифест на диске разошёлся с
  одобренным, сравнивая текущий источник с lock, а не ждать, пока процесс
  набора запишет `seen`;
- показывать версию, которая реально отдаётся клиенту (одобренную копию), и
  её размер/digest, а не только размер источника;
- не помечать `active` источник, который проиграл `skillsPriority`.

**R-A-5.** После approve панель и клиент видят одну и ту же одобренную версию;
`origin` строки — `copy` (копия материализована), а не `live`. Окна, в котором
список и чтение расходятся, быть не должно.

**R-A-6.** Форма сервера (`web/index.html:914-921`,
`web/app.js:3183,3210-3211,3270-3272`): поле «каталог скиллов» и выбор
источника; подсказка про абсолютный/относительный путь и `${VAR}`; EN/RU
строки; пустой каталог отправляет `null`, приоритет — только при заданном
каталоге.

## 8. Безопасность

**R-SEC-1.** Карантин и одобрение человеком — граница доверия; копия не
повышает доверия, права `skill:<name>` (серверные, глобальные, профиль ключа)
действуют и на копию.

**R-SEC-2.** Явный секрет в frontmatter (имя поля `AUTHORIZATION`, содержит
`TOKEN`, `KEY`, `SECRET`, `PASSWORD`; значение от 8 символов) — отказ скиллу,
а не маска: клиент сверяет frontmatter дословно.

**R-SEC-3.** **Тело скилла.** Ресурсы скиллов не маскируются: клиент проверяет
размер и digest против манифеста, и любая замена меняет байты. Явный секрет в
тексте — отказ. `ScrubSecrets` остаётся для логов и текстов ошибок, но не для
`Text`/`Blob` ресурса. Если маскировка всё же нужна, она допустима только для
реальных секретов (`${VAR}`-значений) и только с пересчётом манифеста
(`size`/`digest`/hash) по замаскированным байтам; env-значение, не являющееся
секретом, содержимое скилла не меняет.

**R-SEC-4.** Бинарный blob не переписывается; любое настроенное значение в нём
— отказ.

**R-SEC-5.** Симлинки: `skillsDir` может быть симлинком, его цель резолвится и
проверяется по запрещённому дереву; ресурсы читаются через `os.Root`,
ограниченный каталогом скилла; выходящая ссылка в манифест не попадает;
симлинкованный подкаталог скиллом не считается; проверка повторяется на каждом
чтении.

**R-SEC-6.** Пределы из R-FMT-5/R-FMT-6/R-Q-8 обязательны и не обходятся
копией: 512 файлов и 16 MiB на скилл, 1024 на сервер, 8192 на набор, 64 MiB
копий. Отказ называет причину; тихого среза нет.

## 9. Расхождения с `master` `c66d208` и e2e

Все пять пунктов — живая приёмка 2026-12-10 на установленной 0.9.4: перенос
скиллов socraticode 1.16.2 в набор `main`, источник
`~/.local/share/mcprig/skills-src/socraticode`, копии
`~/.local/state/mcprig/sets/main/skills-downstream/socraticode/`, lock
`~/.local/state/mcprig/sets/main/skills.lock.json`, набор на `:9101`, панель на
`:9088`. Если этих путей сейчас нет, evidence остаётся записью приёмки без
перепроверки.

| # | Требование | Факт 0.9.4 | Код | Статус |
|---|---|---|---|---|
| D1 | R-SEC-3, R-Q-11 | Маска применена к телу скилла: `QDRANT_MODE=external` (8 символов), оба вхождения `external` → `***`; ресурс 7107 Б при манифесте 7117 Б. Клиент: `Failed to load SKILL.md of skill mcprig:socraticode/codebase-management: skill://mcprig/socraticode/codebase-management/SKILL.md is 7107 bytes; the skill entry lists 7117` | `internal/config/secrets.go:48` (порог 8), `:80` (`ScrubSecrets`); `internal/mcpserver/skills_downstream.go:1477`, `internal/mcpserver/skills_copy.go:676`; манифест из сырых байтов — `skills_downstream.go:9-11,734-745` | дефект кода |
| D2 | R-SEC-3, R-Q-11 | Тот же класс: после approve lock hash `7457…`, копия на диске 7190 Б, клиент получил 7148 Б против манифеста 7158 Б: `skill://mcprig/socraticode/codebase-management/SKILL.md is 7148 bytes; the skill entry lists 7158` | те же | дефект кода |
| D3 | R-L-6, R-Q-9 | Правка `SKILL.md` во время approve попала в lock как `approvedBy: "panel"` без явного одобрения этой версии; approve записал hash, для которого копия не материализована (hash `7457…`, копия 7190 Б) | `internal/manager/skills.go:341` (`Approve` берёт `Seen` из lock), `:346-356` (запись и асинхронный reload); материализация только в `skills_copy.go:272,468` на list/get/read | дефект кода |
| D4 | R-A-4 | Pending виден только после restart набора. До restart `GET /api/sets/main/skills` показывает размер источника 21187 и `active`, хотя клиент получает старую одобренную копию; `pending` появляется лишь после restart | `internal/manager/skills.go:176-190` (состояние из lock), `:243-280` (строки из источника), `:298` (`pending` из lock); e2e всегда рестартует — `e2e/skills_test.go:306-310,445-450` | дефект кода + слепое e2e |
| D5 | R-A-5, R-Q-9 | После approve `origin` = `live`: одобренная версия не материализуется на диск; следующая правка до restart даёт расхождение списка и чтения | `internal/manager/skills.go:176-190`; e2e ожидает `live` после approve — `e2e/skills_test.go:354`; approve не зовёт материализатор (`internal/manager/skills.go:341-356`) | дефект кода |

### 9.1. Расхождения в документации

- `docs/history/skills-server-dir-design-2026-12-09.md:3` — «предложение, не
  реализовано»; фактически фича в 0.9.4 (`CHANGELOG.md:25-39`,
  [skills.md](../en/skills.md#server-skills-from-a-directory-skillsdir)).
- Там же `:61-63,248-250` — `skillsDir` и `expose` объявлены
  взаимоисключающими; реализовано обратное: оба допустимы, выбирает
  `skillsPriority` ([skills.md](../en/skills.md#priority-between-sources),
  `internal/config/config.go:877-884`).
- Там же `:146-165` — парсер понимает только `key: value` и двойные кавычки;
  фактически frontmatter разбирается YAML-парсером
  (`internal/mcpserver/skills.go:488`), блочные скаляры поддержаны и покрыты
  `TestSkillFrontmatterSocraticode` (`internal/mcpserver/skills_test.go:615`).
- `docs/en/panel.md:328-340` и [skills.md](../en/skills.md#quarantine-and-copies)
  обещают `pending` у изменившегося манифеста; без restart набора он не
  появляется (D4). Документация описывает желаемое, не фактическое.
- `docs/en/skills.md:322-325` — «An approval … materializes the manifest and
  its files»; approve копию не материализует (D3, D5).
- `docs/en/skills.md:431` — «relative to the set's **data directory**»; код
  резолвит от каталога набора `<dataDir>/sets/<id>`
  (`internal/config/config.go:1294-1297`). Формулировку надо выровнять.
- `docs/en/skills.md:545` — пример `~/.npm/_npx/…`; `~` не раскрывается
  (`web/index.html:916`, тест `internal/config/skillsdir_test.go:75-91`), и
  путь уйдёт в `<setDir>/~/.npm/...`. Пример надо переписать на абсолютный
  путь или `$HOME`.
- Вне этой спеки: определения ссылок CHANGELOG обрываются на `0.9.1`
  (`CHANGELOG.md:2001`), `[0.9.2]`–`[0.9.4]` отсутствуют. README к 0.9.4
  актуален; CHANGELOG — отдельная задача.

## 10. Тесты и ворота

### 10.1. Обязательные регрессии по дефектам

| # | Тест | Что проверяет |
|---|---|---|
| T1 | `skill body is not masked` (новый, `internal/mcpserver`) | В SKILL.md есть env-значение от 8 символов: отданные байты равны исходным, `size`/`digest` совпадают с манифестом, клиент загружает скилл без `Failed to load` |
| T2 | `approve materializes approved copy` (расширить `TestSkillCopyMaterializedOnApproval`, `internal/mcpserver/skills_copy_test.go:81`) | После approve lock hash, marker hash и байты копии — одна версия; чтение отдаёт её |
| T3 | `approve race keeps pending` (новый, `internal/manager`) | Правка SKILL.md между чтением и approve: ответ конфликт/пусто, в lock нет `approvedBy: "panel"` для невиданной версии, состояние `pending` |
| T4 | `panel inventory pending before restart` (новый, `internal/manager`/`e2e`) | Правка источника без restart: `GET /api/sets/<id>/skills` показывает `pending` и размер отдаваемой копии; источник 21187 не выдаётся за отдаваемую версию |
| T5 | `approve origin copy and list/read agree` (новый, `internal/manager`/`e2e`) | После approve `origin=copy`, список и чтение — одобренная версия; следующая правка уходит в `pending`, копия продолжает отдаваться |

### 10.2. Существующее покрытие

- Загрузчик и раскладки: `TestLoadSkillsDir`, `TestSkillsDirListAndRead`,
  `TestSkillsDirSingleSkill`, `TestSkillsDirBrokenNeighbor`,
  `TestSkillsDirMissingIsError`, `TestSkillsDirEmpty`
  (`internal/mcpserver/skills_dir_test.go`, `skills_downstream_test.go`).
- Frontmatter: `TestSkillFrontmatterBlockScalars`, `TestSkillFrontmatterLegacyForms`,
  `TestSkillFrontmatterErrors`, `TestSkillFrontmatterSocraticode`
  (`skills_test.go:423-615`).
- Приоритет: `TestSkillsPriorityExtensionIgnoresDir`,
  `TestSkillsPriorityDirIgnoresExtension`, `TestSkillsDirQuarantinePriorityFlip`.
- Карантин: `TestSkillsQuarantineFirstSightAutoApproved`,
  `TestSkillsQuarantineChangedManifestRefused`,
  `TestSkillsQuarantineRevertAllows`, `TestSkillsQuarantineCorruptFileRefused`,
  `TestSkillsDirQuarantineApproveFlow`, `TestSkillsDirBrokenLockDeniesGetAndRead`.
- Копии: `TestSkillCopyMaterializedOnApproval` (сейчас без approve-гонки),
  `TestSkillCopyServesPreviousOnManifestChange`, `TestSkillCopyRefusesBrokenLock`,
  `TestSkillCopyReturnToApprovedHash`, `TestSkillCopyBudgetExcludesReplacedCopy`,
  `TestMaterializeSkillFromDir`, `TestSkillCopyMarkerTamperRefused`.
- Чтение: `TestSkillsReadRefusesDigestMismatch`, `TestSkillsReadRefusesSecret`,
  `TestSkillsDirStaleManifestRefused`, `TestSkillsDirReadMaterializesCopy`.
- Безопасность/пределы: `TestSkillsDirSymlinkConfinement`,
  `TestSkillsDirForbiddenRetargetAfterLoad`, `TestSkillsLimitsBoundary`,
  `TestSkillsCaps`, `TestSkillsDirPerSkillLimit`, `TestSkillDirPathRejectsEscape`,
  `TestSkillsDirSecrets`, `TestSkillsReadGateByPermission`.
- E2E: `e2e/skills_test.go` — lifecycle набора и скиллов; сейчас каждый сценарий
  после правки делает `restart` (`:306-310`, `:445-450`), поэтому D4 и D5 не
  ловятся. Требование: добавить путь без restart.

### 10.3. Ворота

```bash
bash scripts/gate.sh              # gofmt, build, vet, race -p 1, docs-check
bash scripts/gate.sh --full       # + sandbox-e2e и приёмка панели
bash scripts/docs-check.sh        # ссылки, личные пути, сироты, паритет, якоря, TestDocs*
go test ./internal/mcpserver -run 'TestDocs|TestSkill|TestSkills' -count=1
```

Этап 0.9.5 закрыт только на установленной dev-сборке: живой сценарий —
opencode с `experimental.mcp_skills: true` и `pool: false` читает
`skill://mcprig/socraticode/codebase-management/SKILL.md` без расхождения
размера и без ручного restart после approve. Юнит-зелёный без этого сценария
не приёмка (D4/D5).

### 10.4. Evidence приёмки 0.9.4

| # | Где требование | Где тест |
|---|---|---|
| 1 | R-SEC-3, R-Q-11 | T1; существующие `TestSkillCopySecrets`, `TestSkillsDirSecrets` не покрывают длину |
| 2 | R-Q-11 | T1/T2 (сверка lock/copy/манифеста) |
| 3 | R-L-6, R-Q-9 | T3; `TestSkillCopyMaterializedOnApproval` расширить |
| 4 | R-A-4 | T4; e2e без restart |
| 5 | R-A-5, R-Q-9 | T5; заменить ожидание `origin=live` в `e2e/skills_test.go:354` |

## 11. README и версия

`README.md:34-35` и `README.ru.md:34-35` уже указывают `v0.9.4` /
`mcprig_0.9.4_linux_amd64.tar.gz`; бейдж релиза динамический
(`github/v/release`), бейдж `go-1.27` соответствует `go.mod:3` (`go 1.27.4`),
ссылки релиза ведут на актуальный релиз. Правка README не требуется.
Исторические `0.8.0`/`0.7.0` в README — история, не пин.

## См. также

- [skills.md](../en/skills.md) — продуктное описание скиллов и `skillsDir`.
- [configuration.md](../en/configuration.md) — поля `skillsDir` и `skillsPriority`.
- [panel.md](../en/panel.md) — вкладка Skills и API инвентаря.
- [cli.md](../en/cli.md#approve) — `mcprig approve --skill`.
- [skills-server-dir-design-2026-12-09.md](./skills-server-dir-design-2026-12-09.md)
  — исходное ТЗ (историческое; статус и часть решений устарели).
