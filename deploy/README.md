# deploy/

Файлы для двух способов установки из `docs/history/decisions/0002-installation.md`.

| файл | что это |
| --- | --- |
| `mcprig-set@.service` | шаблонный юнит: один набор на порту из `servers.json` |
| `mcprig.service` | панель: реестр, супервизия наборов, статистика вызовов |
| `mcprig-warm.service`, `mcprig-warm.timer` | шаблонный прогрев набора раз в 10 минут: первый вызов клиента не платит за холодный кэш |
| `Dockerfile` | два таргета: `slim` (бинарник, `bwrap`, `prlimit`) и `full` (плюс node/npm, python, uv) |
| `docker-compose.yml` | два набора, конфиги смонтированы read-only, состояние в томах |

Песочница (`"sandbox"` у stdio-сервера) требует `bubblewrap` и `prlimit` на
хосте или в образе и разрешённых user-namespace: оба образа везут
`bubblewrap` и `util-linux`, но в rootless Docker namespace-ы закрыты, поэтому
`untrusted`-сервер с `onUnavailable: deny` там стартует только с
`--privileged` (см. `docs/*/install.md`). На хосте поставьте пакеты
`bubblewrap` и `util-linux` и не отключайте userns; проверка — `mcprig doctor`
(раздел «песочница»).

Раскладка на хосте:

```
~/.local/bin/mcprig
~/.config/mcprig/sets/<набор>/servers.json
~/.config/mcprig/sets/<набор>/env          # 0600: transport.authToken и ${VAR}
~/.config/mcprig/panel.env                 # 0600: MCPRIG_PASSWORD, MCPRIG_PROXY_SECRET
~/.local/state/mcprig/                     # токены OAuth, реестр
```

```bash
install -Dm755 mcprig ~/.local/bin/mcprig
install -Dm644 deploy/mcprig-set@.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now mcprig-set@demo.service
```

`~/.config/mcprig/sets/<набор>/env` опционален: юнит читает его с `-`, и без
файла набор стартует (переменных `${VAR}` из него тогда нет, `authToken`
нужен литералом в `servers.json`). Быстрый старт выше файл не создаёт.

В контейнере состояние — том на `/data`: оба образа задают
`MCPRIG_DATA_DIR=/data` в Dockerfile (весь каталог состояния: реестр, ключи,
OAuth-токены, журналы, stats), и `docker-compose.yml` тоже.

## Прогрев набора

`mcprig warm` загружает кэш инструментов набора: `list_servers`, затем один
`list_commands` без `refresh` (с `refresh` кэш, наоборот, сбрасывается).
Таймер ставится на **каждый autostart-набор** — `%i` здесь имя набора:

```bash
install -Dm644 deploy/mcprig-warm.service ~/.config/systemd/user/mcprig-warm@.service
install -Dm644 deploy/mcprig-warm.timer   ~/.config/systemd/user/mcprig-warm@.timer
systemctl --user daemon-reload
systemctl --user enable --now mcprig-warm@example.timer
systemctl --user list-timers 'mcprig-warm*'
```

Проверить, что прогрев идёт:

```bash
journalctl --user -u mcprig-warm@example -n 20  # строка «итог: 1 набор, N инструмент(ов), X мс»
systemctl --user start mcprig-warm@example.service # прогнать немедленно
```

Юнит берёт порт панели из `MCPRIG_PANEL_URL` (в шаблоне —
`http://127.0.0.1:9091`, дефолт панели; при нестандартном `MCPRIG_PORT`
переопредели её в `~/.config/mcprig/panel.env`), пароль
панели — из `~/.config/mcprig/env`, токен набора — из
`~/.config/mcprig/<набор>.token`; набор с `open: true` прогревается без токена.
Вручную то же самое: `mcprig warm --set example` (или `--all --panel <адрес>`).

## Compose

`docker-compose.yml` поднимает два набора: `demo` — удалённый сервер на образе
`slim`, `ops` — stdio-сервер через `npx`, ему нужен образ с node.

```bash
# образы в GHCR (публично, анонимный pull проверен):
# ghcr.io/akrhin/mcprig:0.10.0-slim, :0.10.0-full и :latest (slim), :latest-full
docker pull ghcr.io/akrhin/mcprig:0.10.0-slim
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig:0.10.0-slim \
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig:0.10.0-full docker compose up -d

# тот же образ по неизменяемому дайджесту (digest — из отчёта релиза или ассета digests.txt):
# docker pull ghcr.io/akrhin/mcprig@sha256:<digest>
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig@sha256:<digest> \
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig@sha256:<digest> docker compose up -d

# либо собрать локально и указать свои теги; без VERSION образ отвечает «dev»
docker build --build-arg VERSION=$(git describe --tags --abbrev=0 | sed 's/^v//') -t mcprig:slim .   # 44 МБ, бинарник + bwrap/prlimit
docker build --build-arg VERSION=$(git describe --tags --abbrev=0 | sed 's/^v//') --target full -t mcprig:full .  # 446 МБ, плюс node/npm, python, uv
MCPRIG_IMAGE=mcprig:slim MCPRIG_IMAGE_FULL=mcprig:full docker compose up -d
```

По умолчанию `docker-compose.yml` берёт закреплённые образы текущего релиза
`ghcr.io/akrhin/mcprig:0.10.0` (slim) и `ghcr.io/akrhin/mcprig:0.10.0-full`
(full); `MCPRIG_IMAGE` и `MCPRIG_IMAGE_FULL` их переопределяют. Дайджест (`@sha256:…`) неизменяем — в
отличие от тега, он всегда указывает на те же байты; отчёт релиза и ассет
`digests.txt` печатают дайджест каждого опубликованного тега GHCR.

Проверено: оба контейнера `healthy`, `demo` отвечает
`list_servers`, `ops` отвечает `Echo: compose ok`. Что важно знать:

- Конфиги наборов лежат в `sets/<набор>/servers.json` и монтируются read-only;
  `sets/<набор>/env` — переменные для `${VAR}` внутри конфига, там же
  `MCPRIG_SET_TOKEN` (замени `change-me-before-exposing`).
- `transport.authToken` обязателен: без него `serve` не стартует
  (`пустой authToken — без авторизации набор не стартует`).
- Порт берётся из `transport.port` конфига, а не из команды: опубликованный
  порт и порт в конфиге должны совпадать. Healthcheck образа смотрит на 9100,
  поэтому у `ops` он переопределён.
- `read_only: true` требует `tmpfs: /tmp:rw,exec` и `HOME` с
  `npm_config_cache` в этом tmpfs: `npx` скачивает и запускает бинарь из
  tmpfs, а без `exec` падает с `mcp-server-everything: Permission denied`.
- Песочнице нужны три вещи: `bwrap` и `prlimit` в образе (несут и `slim`, и
  `full`) и разрешённые unprivileged user namespaces от runtime. На хосте с
  дефолтным seccomp Docker — `--security-opt seccomp=unconfined`. На rootless-
  демоне этого мало: `bwrap` падает с `Can't mount proc on /proc: Operation not
  permitted`, и работать замерено только с `--privileged`; `slim` без node/npm
  и uv, для `npx`/`uvx`-серверов нужен `full`.
- Панель: образы задают `MCPRIG_HOST=0.0.0.0`, публикуйте её на `MCPRIG_PORT`
  (дефолт 9091, поэтому `EXPOSE` — `9091`); на хосте вне Docker `MCPRIG_HOST`
  не задан и панель остаётся на `127.0.0.1`.
- `init: true` в compose стоит намеренно: без init mcprig как PID 1 не реапит
  осиротевших внуков stdio-серверов — они остаются зомби. Для прямого
  `docker run` нужен `--init`.

Юниты проверены `systemd-analyze verify`: ошибок нет, кроме отсутствующего по
пути `/home/<user>/.local/bin/mcprig` — он появится после установки бинарника.
