[← Docs index](../index.md)
[EN](../../en/dev/development.md) · RU

Файл охватывает сборку, тестовые ворота, контрактный набор и живой стенд на
настоящих MCP-серверах.

# Разработка

## Требования

- Go 1.27.5 (`go.mod` просит именно её — в этой версии закрыт GO-2026-6859 в
  `net/http`; при `GOTOOLCHAIN=auto` подходящий тулчейн скачается, если
  установленный старше).
- `bash` и `curl` для скриптов (Unix); сборка и тесты на Go идут и на macOS, и
  на Windows (джоба `windows-latest`), где POSIX-только тесты скипаются с явной
  причиной.
- Необязательно для живого стенда: serena на `127.0.0.1:8899`, `npx` и `xerj`
  в `~/.local/bin`.

## Сборка и тесты

Локальные ворота гоняют сборку, vet, тесты с race, проверку документации и
тесты version-pins / release-changelog-links / release-docs-check /
release-digests / gate-timeout / soak-test одной командой:

```bash
bash scripts/gate.sh        # gofmt, build, vet, тесты с race, docs-check, release-changelog-links, release-docs-check, release-digests, тесты gate-timeout, soak-test
bash scripts/gate.sh --full # + bwrap-песочница, приёмка панели/GUI, contract-e2e, матрица развёртывания, docker build + smoke
```

`--full` требует `playwright@1.65.0`, `axe-core@4.14.1` (глобально или через
`NODE_PATH`) и Docker: он собирает панель и
`cmd/testmcp`, поднимает панель без пароля на свободном порту 9130–9189 для
`panel.cjs` и `gui-phase4.cjs`, затем вторую изолированную панель со
сгенерированным паролем на другом свободном порту того же диапазона для
`gui-phase4.cjs` `/login` (`ACC_LOGIN_BASE`) и `contract-e2e` (`E2E_AUTH=1`),
гоняет матрицу развёртывания, собирает образы `slim` и `full` и запускает их
smoke через `scripts/image-smoke.sh`, и гасит обе панели на выходе.

Шаги сборки и тестов по отдельности:

```bash
go build ./...
go vet ./...
go test ./... -race -count=1 -p 1 -timeout 20m
```

Набор с race — ворота этапа. Он покрывает загрузку конфигурации, оба транспорта,
десять мета-инструментов, разрешения, OAuth против фейкового сервера авторизации,
правила HTTP-транспорта, API менеджера, надзор и статистику.

Платформенные джобы `.github/workflows/ci.yml`: `verify` делает кросс-сборку и
кросс-vet для `darwin/amd64`, `darwin/arm64` и `windows/amd64`; `macos` гоняет
`go build ./...`, `go vet ./...` и `go test ./... -race -count=1 -p 1
-timeout 20m` на `macos-latest`; `windows` — сборку, vet и
`go test ./... -count=1 -p 1 -timeout 20m` на `windows-latest` без `-race` в
первой итерации. POSIX-только тесты скипаются с явной причиной
(`requirePOSIX`, `requireFilePerm`, `symlinkOrSkip`), `e2e` на Windows
скипается, а Windows-тесты платформы (`*_windows_test.go`, Job Object, DACL,
сообщения лока) идут по-настоящему. Job `acceptance` ставит прибитые
`playwright@1.65.0` и `axe-core@4.14.1`, гоняет `panel.cjs` (33 шага без
`ACC_DAP`) и `gui-phase4.cjs` (27 проверок, `ACC_LOGIN_PASSWORD` задан) на
панели без пароля и на второй панели с паролем для `/login`; `sandbox-e2e` ставит bubblewrap на
`ubuntu-latest` и запускает `scripts/sandbox-e2e.sh`, который валит `SKIP`;
`contract-e2e` собирает `mcprig`, поднимает парольную панель на 9150 и гоняет
`scripts/contract-e2e.sh` с `E2E_AUTH=1 E2E_PASSWORD`.

`-p 1` обязателен: `internal/manager` и `e2e` поднимают настоящие наборы в общем
тестовом диапазоне 9200–9299 (`MCPRIG_TEST_PORT_BASE`, по умолчанию 9200) и при
параллельном прогоне пакетов отбирают порт друг у друга. Публичный диапазон
9100–9199 остаётся живым наборам. Ворота передают набору с race `-timeout 20m`,
как и CI.

## Локальный CI

`make ci` повторяет обязательные проверки CI одной командой: `golangci-lint` и
`gitleaks` версий из `.github/workflows/ci.yml`, затем `scripts/gate.sh`.
Инструменты собираются в `.tmp/ci-tools` (первый прогон требует прокси
модулей). gitleaks читает всю историю, поэтому в неглубоком клоне сначала
`git fetch --unshallow`. Образы — отдельная цель, ей нужен Docker:
`make ci-image` запускает `scripts/image-smoke.sh --scan`: сборка и smoke
`slim` и `full`, затем ворота Trivy.

## Образы

Обе цели контейнера собираются из одного `Dockerfile`; последняя стадия —
`slim`. `scripts/image-smoke.sh` собирает обе без публикации и гоняет smoke;
без `docker` он падает, а не пропускает шаг:

```bash
bash scripts/image-smoke.sh         # сборка slim/full + smoke
bash scripts/image-smoke.sh --scan  # + ворота Trivy
```

Для каждого образа он проверяет `serve --version`, поднимает `panel` в
отсоединённом контейнере с `MCPRIG_DATA_DIR=/data`, `MCPRIG_AUTH=off`,
`MCPRIG_PORT=9091` и без публикации портов на хост, ждёт до 60 с `/healthz`
внутри контейнера и выполняет команду `HEALTHCHECK` образа (`wget -qO-` на
`9100/healthz` или `9091/healthz`). Образ `full` дополнительно гоняет
`npx -y cowsay hi` — тот путь, которым пользуются серверы на `npx`.
Контейнеры удаляются на выходе; образы `mcprig:ci-slim` и `mcprig:ci-full`
остаются для сканирования. `--scan` запускает `scripts/image-scan.sh` на обоих
образах — тот же сканер `aquasec/trivy:0.69.3` и `.trivyignore`, что в CI и
релизе; находка HIGH или CRITICAL с исправимой версией даёт код `1`, а
`SBOM_DIR=dist` добавляет по CycloneDX SBOM на образ.

`slim` — `alpine:3.25`; `full` добавляет node/npm, Python и uv/uvx на
`node:24-alpine`. Оба runtime-слоя начинаются с `apk upgrade`, поэтому свежая
сборка уже несёт исправления ветки. Что ворота делают при находке — в разделе
релиза [release.md](release.md).

## Документация

```bash
bash scripts/docs-check.sh
```

Ворота документации падают на битой относительной ссылке, пути из
`docs/forbidden.txt`, странице, на которую не ведёт ни одна ссылка, расхождении
списка файлов `docs/en` и `docs/ru`, расхождении структуры заголовков
`docs/en` и `docs/ru` (уровни, порядок или число), отклонении объёма пары
больше чем на 5% по `wc -m`, значении из
`docs/anchors.txt`, которое перестало совпадать с текстом, и на факте, которым
владеет код — число мета-тулов, ключи `config.Config`, версия релиза в доках, —
его заново выводит `go test ./internal/mcpserver -run TestDocs`. Для `docs/history/`
правило путей не действует: датированный аудит хранит команды, с которыми его
запускали. Гоняйте перед pull request, который трогает `docs/`, `README*.md` или
`CONTRIBUTING*.md`.

Полезные узкие прогоны:

```bash
go test ./internal/config -run TestLoad -v
go test ./e2e -run TestLifecycle -v   # панель + набор + stdio-нижестоящий, без подготовки
```

`e2e/lifecycle_test.go` собирает настоящий бинарник и использует
`internal/manager/testdata/fakeset` как нижестоящий сервер, поэтому внешние
службы ему не нужны. Это самый быстрый способ увидеть всю цепочку в работе.

## Контрактный набор

`scripts/contract-e2e.sh` гоняет `go test ./e2e -run TestContract` против живого
менеджера:

```bash
E2E_BASE=http://127.0.0.1:9091 ./scripts/contract-e2e.sh
```

| переменная | по умолчанию | значение |
| --- | --- | --- |
| `E2E_BASE` | `http://127.0.0.1:9091` | панель под тестом |
| `E2E_STRICT` | `1` | `1` валит на известных дефектах эталона; `0` понижает их до строк лога |
| `E2E_AUTH` | не задана | `1` входит через `POST /api/login` и проверяет, что анонимный вызов получает `401`; нужна панель под паролем |
| `E2E_USER` | `admin` | имя пользователя при `E2E_AUTH=1` |
| `E2E_PASSWORD` | не задана | пароль при `E2E_AUTH=1`; без него набор падает |

При `E2E_AUTH=1` набор входит один раз (`POST /api/login`), хранит cookie
сессии, шлёт `Origin` на небезопасных методах и проверяет анонимный `401`
отдельным клиентом без cookie jar.

Тот же набор гоняется против эталона на TypeScript (`E2E_STRICT=0`) и против
этого бинарника (`E2E_STRICT=1`). Проверки выведены из
[контракта менеджера на TS](../../history/reference/ts-manager-contract.md) (на русском).

Пустой `E2E_BASE` пропускает набор; при `E2E_STRICT=1` он выходит с ненулевым
кодом, чтобы пропущенный прогон не читался как пройденные ворота.

## Приёмка панели

`scripts/acceptance/panel.cjs` проходит панель с пустого каталога данных и
проверяет 45 сценариев, которые человек делает руками: рейл, темы, навигацию,
наборы, серверы, ключи, инструменты, статистику, журнал, переменные, импорт,
а также сценарии P6R4 про профиль ключа, Calls/статистику, Поиск и Экспорт и
P6R5 про частичные/недоступные/пустые состояния Stats/KPI. 12 сценариев
привязывают stdio MCP-сервер и потому требуют `ACC_DAP`; без него эти шаги
пропускаются со строкой в выводе, остальные 33 шага выполняются. Нужен
Playwright, а панель должна быть пустой и без пароля:

```bash
MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
ACC_BASE=http://127.0.0.1:9131 ACC_DAP=/path/to/stdio-mcp \
  node scripts/acceptance/panel.cjs
```

Упавший шаг печатает рядом состояние браузера, поэтому случайный тайминг
отличим от дефекта. В CI идут 33 шага, которым stdio-сервер не нужен: job
`acceptance` в `.github/workflows/ci.yml` собирает бинарь, поднимает панель на
свободном порту 9100–9189 и парольную панель на втором свободном порту для
`/login`, и ждёт `/healthz`. Кто поменял маршруты или формы
панели и не поправил скрипт, видит красный job, а не устаревший зелёный.

`scripts/acceptance/gui-phase4.cjs` добавляет 27 браузерных проверок (26 без настроенной парольной панели) GUI и
доступности фазы 4: истечение сессии (`401` или ответ `login:true`), `h1` и
`role=alert`, поле поиска по инструментам, статичный статусбар, клавиатурный
обход меню оформления, skip-link с сохранением SPA-маршрута и переводом фокуса
на `main#content` (M2), таблицу скиллов с длинной ошибкой и одобрение в демо,
раскладку на 390 px и цели касания 44 px в темах default и Win98 (mobile)
(Z3b), раскладку вызовов на 768 px RU в dark/light (Z4, без переполнения
страницы), поля OAuth в форме сервера вместе с паритетом демо-режима,
копирование без `navigator.clipboard` через legacy `textarea` + `execCommand`
с copy event и значением `#endpoint` (C1) и матрицу axe-core 4.14.1 по
контрасту и переполнению, везде ноль нарушений: X1 = 13 маршрутов × 4
сочетания темы/языка/ширины (1280 dark EN, 1280 light RU, 375 dark RU,
768 Win98 RU) = 52 страницы; X2 = `#/set/demo/keys` во всех 8 палитрах ×
EN/RU × 1280/375 = 32 страницы; X3 = `/login` EN/RU × dark/light × 1280/375 =
8 сочетаний плюс цели ≥44 px. Нужны Playwright, ровно `axe-core@4.14.1`,
свежая панель без пароля (`ACC_BASE`) и панель с паролем и `/login`
(`ACC_LOGIN_BASE`, GET `/login` должен отдавать форму), оба обязательны
(скрипт не угадывает порты); `ACC_DAP` не используется.
`bash scripts/gate.sh --full` гоняет его после `panel.cjs` с обеими панелями,
передавая `ACC_LOGIN_PASSWORD`, поэтому проверки входа/выхода/BFCache по паролю
выполняются; job `acceptance` в CI делает так же и запускает оба — `panel.cjs`
(33 шага без `ACC_DAP`) и `gui-phase4.cjs` (27 проверок с парольной панелью).

### Приёмка моделей развёртывания

`scripts/acceptance/deploy-matrix.sh` закрывает то, чего обход панели не
видит, — какой адрес обещает маркер усечённого ответа `/tool-out`. Пять
сценариев идут на настоящих процессах по портам 9260–9289: публичный адрес с
явным портом и без, неопределённый хост `0.0.0.0` (маркер берёт `Host`
запроса), ручной `serve -addr` не равный `transport.port`, прежний путь без id
набора плюс чужой set-id, отсутствующий токен и отсутствующий ключ. Скрипт
собирает `mcprig` и stdio-фикстуру во временном каталоге, ему нужны `curl`,
`jq` и `python3`:

```bash
bash scripts/acceptance/deploy-matrix.sh
MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh  # готовый бинарь
```

Его гоняют job `acceptance` в CI и `bash scripts/gate.sh --full`.

## Фаззинг и soak

Fuzz-цели покрывают парсеры: `FuzzConfigLoad` (`internal/config`),
`FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` и
`FuzzCallbackQuery` (`internal/oauth`). Сиды лежат в
`testdata/fuzz/<FuzzName>/` внутри пакета
(`internal/config/testdata/fuzz/…`,
`internal/mcpserver/testdata/fuzz/…`, `internal/oauth/testdata/fuzz/…`) и
гоняются обычным `go test`; целям не нужны сеть и порты. Короткий локальный
прогон:

```bash
go test ./internal/config -run '^$' -fuzz '^FuzzConfigLoad$' -fuzztime=5s
bash scripts/soak.sh
```

`scripts/soak.sh` (`make soak`) собирает `mcprig` и фикстуру `testmcp`,
поднимает изолированную панель с `auth=off` и открытый набор на свободных
портах 21900–21999 (`MCPRIG_TEST_PORT_BASE=21900`, вне диапазонов CI
9100–9299), гонит MCP- и панельную нагрузку `SOAK_DURATION` секунд с
`SOAK_WORKERS` MCP-воркерами (по умолчанию 60 с и 10; ещё
`SOAK_PANEL_WORKERS`, `SOAK_INTERVAL`). Каждый MCP-воркер начинает с
детерминированного вызова `search_tools` до случайной нагрузки, поэтому вызовы
есть в каждом запуске; ноль вызовов `search_tools` или отсутствие роста
`queries-*.jsonl` между базовой и финальной выборками (после паузы settle)
даёт ненулевой код. Каждые `SOAK_INTERVAL` секунд снимает RSS дерева процессов,
открытые fd, потоки, горутины через pprof и размеры
каталога данных, журналов статистики, журнала набора, лога сервера и панели.
Печатает запросы, rps, долю ошибок, p50/p95/p99/max задержки, метрики
начало→конец, рост файлов и вердикт по утечке, пишет JSON в `SOAK_OUT`,
гасит набор и панель и удаляет временный каталог. Пороги:
`SOAK_MAX_ERROR_RATE` (0), `SOAK_MAX_RSS_GROWTH_MB` (64),
`SOAK_MAX_FD_GROWTH` (32), `SOAK_MAX_GOROUTINE_GROWTH` (32),
`SOAK_MAX_THREAD_GROWTH` (64); их превышение или упавший запрос даёт
ненулевой код возврата. Сам soak не входит в обычный CI: это ручная и
приёмочная проверка; короткая регрессия `scripts/tests/soak-test.sh` идёт в
воротах.

## Живой стенд

`scripts/dev-real-set.sh` собирает бинарник, поднимает панель с выключенной
аутентификацией, добавляет три настоящих сервера, создаёт открытый набор и
запускает его:

```bash
bash scripts/dev-real-set.sh
# панель:  http://127.0.0.1:<свободный 9300–9339>      (аутентификация выключена, данные .../mcprig-dev-real.XXXXXX)
# набор:   http://127.0.0.1:<свободный 9340–9379>/mcp  (открыт, без ключа)
# лог:     <данные>/sets/real/mcprig.log
bash scripts/dev-real-set.sh stop
```

| переменная | по умолчанию | значение |
| --- | --- | --- |
| `PANEL_PORT` | первый свободный в `9300–9339` | порт панели |
| `SET_PORT` | первый свободный в `9340–9379` | порт набора |
| `DATA` | свежий `mktemp -d` `mcprig-dev-real.XXXXXX` (`0700`) | каталог состояния, pid-файл и бинарник; путь хранится в `$XDG_STATE_HOME/mcprig/dev-real-set.path` |

Скрипт не даёт занять прод-порты `9088`/`9101`/`9102`; `stop` читает
записанный путь, сверяет PID с бинарником стенда через `/proc/<pid>/exe` (или
`ps`, где недоступно) и только потом гасит процесс. Его регрессия —
`scripts/tests/dev-real-set-test.sh`

Скрипт регистрирует:

| сервер | как подключается |
| --- | --- |
| `serena` | `http://127.0.0.1:8899/mcp` |
| `socraticode` | `npx -y socraticode@1.16.1` |
| `xerj` | `$HOME/.local/bin/xerj mcp` |

Для него должны быть доступны все три; иначе набор всё равно стартует, а эти
серверы показываются нездоровыми. Печатаемый пример вызывает `activate_project`
через `invoke_command` и возвращает корень репозитория. `stop` убивает панель по
её pid-файлу; набор выходит вместе с панелью.

Логи: панель пишет `$DATA/panel.log`, набор пишет
`$DATA/sets/real/mcprig.log`.

## Релизная сборка

`.goreleaser.yaml` — определение релиза (`goreleaser release --snapshot
--clean` для локальной проверки). Архивы собирает и публикует CI по тегу `v*`;
заметки релиза — раздел `CHANGELOG.md` для тега
через `scripts/release-notes.sh`. Сам `goreleaser` на хосте разработки не
установлен. Каждый пуш в `master` или `dev` и каждый pull request гоняет `.github/workflows/ci.yml` —
те же проверки, что у конвейера тега, без `goreleaser`, плюс кросс-сборка под
`darwin` и `linux/arm64` и `windows/amd64`, плюс шаг CI с `go vet` под
`darwin/amd64`, `darwin/arm64` и `windows/amd64`: тесты тоже используют поля ОС,
а `go build` не компилирует тесты. Джобы `macos` и `windows` гоняют набор на
настоящих раннерах (Windows без `-race` в первой итерации, POSIX-только тесты
скипаются с причиной). Job `docker` собирает `slim` и `full`, гоняет их smoke
и скан Trivy на каждом pull request и пуше в `master` или `dev`. Gitea держит зеркало и
собирает только образы; полный список проверок — в [release.md](release.md).

## См. также

- [release.md](release.md) — тег → CI → архивы → зеркало, чек-листом.
- [maintenance.md](maintenance.md) — поддержка, зависимости, инциденты и ведение доков.
- [install.md](../install.md) — что в релизных архивах и как они ставятся.
- [architecture.md](../architecture.md) — что делают процессы во время работы.
