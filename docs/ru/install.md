[← Docs index](index.md)
[EN](../en/install.md) · RU

Файл охватывает релизные архивы, юниты systemd, Docker и состояние на диске.

# Установка

## Релизные архивы

`.goreleaser.yaml` собирает один статический бинарник на платформу:

| свойство | значение |
| --- | --- |
| ОС / архитектура | linux, darwin × amd64, arm64 |
| архив | `mcprig_<version>_<os>_<arch>.tar.gz` |
| содержимое | `mcprig`, `README.md`, `README.ru.md`, `LICENSE`, `deploy/mcprig.service`, `deploy/mcprig-set@.service`, `deploy/mcprig-warm.service`, `deploy/mcprig-warm.timer` |
| контрольная сумма | `checksums.txt` |
| релиз | воркфлоу GitHub гоняет `goreleaser` с `--skip=publish`: он собирает архивы и `checksums.txt` и сам ничего не публикует; страницу релиза создаёт `gh release`, образы `slim`/`full` и плоский тег `<version>` в GHCR пушит `docker build`, тот же воркфлоу зеркалирует теги в Docker Hub при заданном `DOCKERHUB_TOKEN` и публикует `server.json` в реестр MCP, а реестр хоста получает воркфлоу Gitea `images` по тому же тегу; заметки — раздел `CHANGELOG.md` для тега (`scripts/release-notes.sh`) |
| сборка | `CGO_ENABLED=0`, `-trimpath`, `-s -w -X main.version=<version>` |

Релиз выпускается по тегу `v*` в GitHub (`.github/workflows/release.yml`). `ci` на
теги не висит, поэтому проверки повторяет сам релизный воркфлоу после
`go build ./...`: `go vet ./...` и `go test ./... -race -count=1 -p 1 -timeout 20m`. Затем
`goreleaser release --clean --skip=publish` собирает четыре архива и
`checksums.txt`, `gh release` публикует страницу на
<https://github.com/akrhin/mcprig/releases> (догружая в неё файлы, если тег
переставили), а `docker build`/`docker push` отправляют `<version>-slim`,
`<version>-full`, `latest`, `latest-full` и плоский `<version>` (тегуется из
`slim`) в `ghcr.io/akrhin/mcprig`. Тот же воркфлоу зеркалирует эти теги в
Docker Hub при заданном `DOCKERHUB_TOKEN` и после пуша в GHCR публикует
`server.json` в реестр MCP. Руками ничего публиковать не нужно; ручные команды
`mcp-publisher` ниже — запасной путь.

Тот же тег запускает на Gitea `.gitea/workflows/images.yml`: он собирает обе цели
заново и пушит их в реестр хоста — раннер GitHub туда войти не может. Это
отдельный пуш: релиз на GitHub его не ждёт и о его исходе не сообщает. Тег можно
выпустить и руками: `gh workflow run release.yml -f tag=vX.Y.Z`.

Поддерживаемые платформы: Linux и macOS поставляют релизные архивы и юниты
systemd (Linux); Windows — поддерживаемая цель сборки и тестов: собирается из
исходников (`go build ./cmd/mcprig`) и покрывается слоем платформы и джобой CI
`windows-latest`, но в этой фазе Windows-архива и установщика нет. Песочница
`bwrap` есть только на Linux; на Windows и macOS она недоступна, и сервер
следует своей политике `onUnavailable` (по умолчанию fail-closed `deny`).

```bash
# сборка из исходников на любой поддерживаемой платформе (Go 1.27.5)
CGO_ENABLED=0 go build -trimpath -o mcprig ./cmd/mcprig
```

Архивы собирает CI: сам `goreleaser` на хосте разработки не установлен.
Собрать тот же бинарник руками:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags)" -o mcprig ./cmd/mcprig
```

Обычный `go build -o mcprig ./cmd/mcprig` даёт `dev` в `mcprig --version`.

## Одна сборка с 0.8.0

С 0.8.0 релиз — одна сборка: архив
`mcprig_0.10.0_<os>_<arch>.tar.gz`. Версия 0.7.0 выходила двумя сборками
(`baseline` и `improved`); чем они отличались и как выбрать, описано в
[release-0.7.0.md](release-0.7.0.md).

## systemd (пользовательские юниты)

Юниты только для Unix (Linux). На Windows панель и `serve` запускаются как
обычные процессы; вместо systemd они используют платформенный слой процессов
(Job Object).

В `deploy/` лежат три юнита и таймер:

| юнит | что запускает | конфигурация |
| --- | --- | --- |
| `mcprig.service` | `mcprig panel` — реестр, надзор, панель | `~/.config/mcprig/panel.env` |
| `mcprig-set@.service` | `mcprig serve --config …` — один набор отдельной службой | `~/.config/mcprig/sets/<set>/servers.json` и `env` |
| `mcprig-warm.service` + `mcprig-warm.timer` | `mcprig warm --set %i` — держит autostart-набор тёплым каждые 10 минут | `~/.config/mcprig/panel.env` и `env` |

`mcprig-warm.*` поставляются шаблонами: ставьте их как `mcprig-warm@.service` и
`mcprig-warm@.timer` — имя набора несёт `@` — и включайте по таймеру на каждый
autostart-набор. Таймер — это прогрев: к флагу `resume` он отношения не имеет, не
поднимает остановленный вручную набор, а resume-набору без `autostart` таймер не
нужен.

`mcprig-set@` — альтернатива панели: набор может работать под systemd без
менеджера. Наборы, запущенные из панели, — дочерние процессы панели, а не юниты
systemd.

Юнит панели задаёт `MCPRIG_HOST=127.0.0.1`, `MCPRIG_PORT=9091` и
`MCPRIG_DATA_DIR=%h/.local/state/mcprig`, затем читает `panel.env` для пароля
или прокси-секрета. `MCPRIG_PORT`, который не является числом или выходит за
1..65535, пишет предупреждение и откатывается к 9091. Юнит набора читает `~/.config/mcprig/sets/%i/env` (держите
его `0600`: там `transport.authToken` и значения `${VAR}`) и запускает
`mcprig serve --config %h/.config/mcprig/sets/%i/servers.json`.

Установка:

```bash
install -Dm755 mcprig ~/.local/bin/mcprig
install -Dm644 deploy/mcprig.service deploy/mcprig-set@.service ~/.config/systemd/user/
install -d -m700 ~/.config/mcprig ~/.local/state/mcprig
printf 'MCPRIG_PASSWORD=%s\n' 'change-me' > ~/.config/mcprig/panel.env
chmod 600 ~/.config/mcprig/panel.env
systemctl --user daemon-reload
systemctl --user enable --now mcprig.service
```

Юниты панели и набора используют `Restart=on-failure`, `NoNewPrivileges=yes` и
`PrivateTmp=yes`; юнит прогрева — `oneshot`, `Restart` у него нет. Панель
останавливается с `TimeoutStopSec=15`, набор — с `TimeoutStopSec=10`; их бюджеты
остановки — `12s` у панели (`DefaultShutdownBudget`) и `8s` у `serve`
(`serveShutdownBudget`, запас 2 с — очистка `serve`/`stdio` идёт ограниченно
через `cleanupPhases`/`runCleanup`), см.
[architecture.md](architecture.md#бюджет-остановки). `systemd-analyze verify` не
сообщает ошибок, кроме пути к ещё не установленному бинарнику.

## Docker

В `Dockerfile` две цели:

| цель | содержимое | нижестоящие |
| --- | --- | --- |
| `slim` (по умолчанию) | бинарник, корневые CA, пользователь без root `10001`, `bwrap` и `prlimit` | stdio-серверы из одного статического бинаря, либо HTTP |
| `full` | `slim` плюс node/npm, python/pip и uv | stdio-серверы, запускаемые через `npx` / `uvx` |

Оба образа опубликованы в GitHub Container Registry — вход не нужен:

```bash
docker pull ghcr.io/akrhin/mcprig:latest        # slim
docker pull ghcr.io/akrhin/mcprig:latest-full   # full
docker pull ghcr.io/akrhin/mcprig:0.10.0-slim    # закреплённый релиз
docker pull ghcr.io/akrhin/mcprig:0.10.0-full
```

`latest` и `latest-full` идут за последним релизом, теги версии закрепляют пару
(`0.10.0-slim`, `0.10.0-full` — пара текущего релиза), а
`deploy/docker-compose.yml` по умолчанию берёт `ghcr.io/akrhin/mcprig:0.10.0` и
`ghcr.io/akrhin/mcprig:0.10.0-full`.

Дайджест (`@sha256:…`) неизменяем: в отличие от тега, он всегда указывает на те
же байты. Отчёт релиза и ассет `digests.txt` перечисляют дайджест каждого
опубликованного тега GHCR; `deploy/docker-compose.yml` по умолчанию берёт
закреплённую пару релиза и принимает `MCPRIG_IMAGE` / `MCPRIG_IMAGE_FULL`.
Чтобы закрепить точный образ, используйте дайджест напрямую или передайте его
в compose:

```bash
docker pull ghcr.io/akrhin/mcprig@sha256:<digest>
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig@sha256:<digest> \
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig@sha256:<digest> docker compose up -d
```

Те же теги — плюс плоский `<version>` (тегуется из `slim`) — зеркалируются в
Docker Hub как `akrhin/mcprig`: там `docker pull` находит образ, которого не
видно в GitHub Container Registry — `docker pull akrhin/mcprig:latest`,
`akrhin/mcprig:latest-full` и `akrhin/mcprig:<version>`.

Либо собрать самому:

```bash
docker build --build-arg VERSION=0.10.0 -t mcprig:slim .
docker build --build-arg VERSION=0.10.0 --target full -t mcprig:full .
docker run --rm --init -p 127.0.0.1:9100:9100 \
  -v "$PWD/servers.json:/config/servers.json:ro" \
  mcprig:slim
```

Точка входа образа — `mcprig`; команда по умолчанию —
`serve --config /config/servers.json`; адрес берётся из `transport.host` и `transport.port` — в конфиге должно стоять `0.0.0.0` и тот порт, который вы публикуете. Флаг `--init` обязателен: без процесса init с PID 1 `docker kill -9` оставляет stdio-детей набора сиротами, а с `--init` init их снимает. Переносите флаг и в скрипт-обёртку, и в compose-файл. `VERSION` — версия **без** ведущего `v`: `0.10.0`, а не `v0.10.0`; значение с `v` отвергается, и сборка падает. Рабочий каталог —
`/data`, владелец — uid 10001; оба образа задают `MCPRIG_DATA_DIR=/data` в
`Dockerfile`, поэтому смонтированный туда том сохраняет весь каталог состояния —
реестр, ключи, OAuth-токены, журналы и stats — между перезапусками, а
`-e MCPRIG_DATA_DIR=/data` не нужен. История вызовов (`stats/`),
`runtime.status` и хвосты stderr серверов (`serverlogs/`) лежат там же, поэтому
read-only `/config` их не теряет. Оба образа задают `MCPRIG_HOST=0.0.0.0`, поэтому панель внутри
контейнера слушает все интерфейсы: публикуйте её на `MCPRIG_PORT` (по умолчанию
9091, `deploy/docker-compose.yml` держит набор `ops` на 9101). Вне Docker
`MCPRIG_HOST` не задан, и панель остаётся на `127.0.0.1` — не переносите
контейнерное значение в systemd-юнит хоста.

Healthcheck образа спрашивает набор на `http://127.0.0.1:9100/healthz`, а если
тот не отвечает — панель на `http://127.0.0.1:9091/healthz`, так что контейнер
`healthy`, когда отвечает **любой** из них; второй адрес — запасной для
контейнера с одной панелью. Проверка рассчитана на порты по умолчанию, при другом
`transport.port` или `MCPRIG_PORT` задайте `--health-cmd` или healthcheck в
compose.

`deploy/docker-compose.yml` запускает два набора (`demo` на 9100, `ops` на 9101)
из закреплённых образов текущего релиза `ghcr.io/akrhin/mcprig:0.10.0` (slim) и
`ghcr.io/akrhin/mcprig:0.10.0-full`, монтирует каждый `servers.json` только для
чтения и держит состояние в именованных томах.

Замерено (rootless Docker 29.9.3): `docker build .` без `--target` даёт `slim` — 44 МБ,
бинарь, корневые сертификаты, `bwrap` и `prlimit`; `--target full` добавляет
node/npm, python/pip и uv/uvx и весит 446 МБ. Передавайте релиз в сборку, иначе
бинарь внутри образа отвечает `dev`:
`docker build --build-arg VERSION=$(git describe --tags --abbrev=0 | sed 's/^v//') -t mcprig:slim .`
Оба образа запускались: `slim` отдал удалённую `serena` через сеть
хоста и ответил `find_symbol` через `invoke_command`, healthcheck — `ok`.

`"sandbox": {}` работает в обоих образах: они несут `bubblewrap` для `bwrap` и
`util-linux` для `prlimit` (бинарь запускается по имени, значит должен быть в
`PATH`). Среда выполнения при этом обязана разрешать unprivileged user namespaces; на
хосте с дефолтным seccomp Docker — `--security-opt seccomp=unconfined`. На
rootless-демоне этого мало: `bwrap` падает с `Can't mount proc on /proc:
Operation not permitted`, и замерено рабочим только `--privileged`. `slim` без
node/npm и uv: серверу на `npx` или `uvx` нужен `full`. Сервер с тегом
`untrusted` при умолчании `onUnavailable: deny` по-прежнему не запустится,
если `bwrap` не работает вовсе; серверов без тега это не касается.

## Реестр MCP

`server.json` в корне репозитория — запись для официального
[реестра MCP](https://registry.modelcontextprotocol.io): имя
`io.github.akrhin/mcprig`, OCI-пакет `ghcr.io/akrhin/mcprig:<версия>` и
транспорт `stdio` с `--config /config/servers.json`, то есть клиент монтирует
свой `servers.json` по этому пути.

Право на образ реестр проверяет по метке `io.modelcontextprotocol.server.name`
в образе, поэтому опубликовать можно только образ из релиза, чей `Dockerfile`
эту метку несёт. Воркфлоу `release` публикует `server.json` автоматически на
каждом теге `v*`, после пуша в GHCR: у джобы есть `id-token: write`, она ставит
закреплённый publisher
(`go install github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21`),
который собирает бинарник `publisher` в `$(go env GOPATH)/bin`, и
запускает `publisher login github-oidc`, `publisher validate` и
`publisher publish`. Личность подтверждает GitHub OIDC; дополнительных
секретов не нужно. `version` в `server.json` и плоский тег образа в
`identifier` двигаются вместе с релизом.

Ручная публикация остаётся запасным путём, из корня репозитория (релизный
бинарник — `mcp-publisher`; `go install` собирает `publisher`):

```bash
mcp-publisher login github     # device flow, один раз
mcp-publisher validate         # проверяет server.json в рабочем каталоге
mcp-publisher publish
```

## Состояние на диске

`MCPRIG_DATA_DIR` задаёт каталог состояния. По умолчанию:

| процесс | по умолчанию |
| --- | --- |
| `panel` | `$XDG_STATE_HOME/mcprig`, иначе `~/.local/state/mcprig`; на Windows `%LocalAppData%\mcprig` |
| `serve`, `stdio` | то же правило; `~/.local/state/mcprig` (на Windows `%LocalAppData%\mcprig`) |
| образы контейнеров (`slim`, `full`) | `/data` — `MCPRIG_DATA_DIR=/data` задан в `Dockerfile` |

Каталог конфигурации по умолчанию — `os.UserConfigDir()/mcprig`:
`~/.config/mcprig` на Linux, `~/Library/Application Support/mcprig` на macOS,
`%AppData%\mcprig` на Windows.

Каталог создаётся с правами `0700`. На Windows та же защита — защищённый DACL:
только текущий пользователь, `SYSTEM` и `Administrators`, с наследованием для
каталогов и без наследования для файлов; `env.json`, `oauth.json`, конфиг
набора, логи, tool-out и каталоги данных приводятся к нему (`ProtectFile` /
`ProtectDir`). На Unix файлы — `0600`, каталоги — `0700`, как в таблице ниже.
Что там лежит:

| путь | содержимое | режим |
| --- | --- | --- |
| `registry.json` | серверы, наборы, ключи, распределитель портов; у набора ещё `autostart`, `resume` и служебное `lastState`, которое пишет менеджер | `0600` |
| `registry.json.bak` | предыдущий `registry.json`, перезаписывается при каждом сохранении | `0600` |
| `registry.json.corrupt-<unix>` | реестр, который не разобрался, отложенный в сторону | как записан |
| `env.json` | переменные под управлением панели (плоские строки) | `0600` |
| `manager.pid` | pid панели, держащей лок; на штатной остановке файл пуст, после SIGKILL pid может устареть — решает эксклюзивная блокировка, а не pid; вторая панель отказывается стартовать (на Unix `flock`/`LockFileEx` на Windows; на Windows обязательная блокировка может не дать прочитать pid, и тогда ошибка называет только каталог данных) | `0600` |
| `sets/<id>/servers.json` | материализованная конфигурация, которую читает процесс набора | `0600` |
| `sets/<id>/mcprig.log` | лог набора; ротируется в `.log.1` при 5 МиБ | `0600` |
| `sets/<id>/stats/` | история вызовов и посуточные `raw-*.jsonl` этого набора | `0600` |
| `sets/<id>/tool-out/` | усечённые тела ответов, по файлу на каждый | `0600` |
| `sets/<id>/oauth.json` | токены доступа и обновления для OAuth-нижестоящих этого набора | `0600` |
| `sets/<id>/oauth-clients.json` | данные динамической регистрации клиентов этого набора | `0600` |
| `oauth.json` | токены доступа и обновления для OAuth-нижестоящих отдельного процесса `serve`/`stdio` | `0600` |
| `oauth-clients.json` | данные динамической регистрации клиентов отдельного процесса `serve`/`stdio` | `0600` |

У реестра, записанного до 0.9.4, полей `resume`/`lastState` нет: они читаются
как `resume: false` и `lastState: ""`, и это сохраняет поведение 0.9.4 — решает
только `autostart`. Версия самого `registry.json` не меняется.

При заданном `MCPRIG_DATA_DIR` standalone `serve` держит историю вызовов в
`stats/`, состояние прогрева и поиска в `runtime.status`, а stderr каждого
сервера — в `serverlogs/<name>.log`; файлы — `0600`. У набора под панелью они
лежат в `sets/<id>/`.

Набор, запущенный панелью, получает `MCPRIG_DATA_DIR=<data>/sets/<id>`, поэтому
его OAuth-файлы лежат в `sets/<id>/`. Файлы `oauth*.json` в корне относятся к
процессам `serve`/`stdio`, запущенным с корневым каталогом состояния.

`registry.json`, `env.json`, `sets/<id>/servers.json` и OAuth-файлы пишутся
через временный файл и переименование, поэтому падение не оставляет
полузаписанного файла. Лог набора и история вызовов дописываются на месте
(`O_APPEND`, `0600`) и могут кончаться неполной последней строкой. Не копируйте
`registry.json`, пока панель работает.

На Windows fsync каталога после rename — no-op (`platform.SyncDir`): durability
каталога на уровне ФС не гарантируется, поэтому при сбое питания последний
rename может не сохраниться, хотя сам файл до rename сброшен на диск.

OAuth-файлы заменяются без `fsync`: падение машины может потерять последний
записанный токен, и следующий вызов авторизуется заново. `fsync` на загруженном
диске занимает секунды, а запись идёт внутри того connect, который бы встал.

## См. также

- [configuration.md](configuration.md) — `servers.json`, из которого живёт набор.
- [cli.md](cli.md) — `panel`, `doctor`, `warm` и флаги, с которыми юниты запускают бинарник.
- [dev/release.md](dev/release.md) — как собираются архивы релиза.
- [troubleshooting.md](troubleshooting.md) — когда юнит не поднимается.
