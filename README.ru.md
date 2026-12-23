<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="design/mcprig/logo-hand-dark.png">
    <img src="design/mcprig/logo-hand-light.png" width="220" alt="mcprig">
  </picture>
</p>

# mcprig

Один статический бинарник на Go, который обслуживает много MCP-серверов через одну точку входа, с веб-панелью.

[![release](https://img.shields.io/github/v/release/akrhin/mcprig)](https://github.com/akrhin/mcprig/releases) [![license](https://img.shields.io/github/license/akrhin/mcprig)](LICENSE) [![go](https://img.shields.io/badge/go-1.27-blue)](go.mod)

Клиент, который ходит в десяток MCP-серверов, платит за десяток списков
инструментов в контексте ещё до первого вопроса. mcprig убирает их за десять
мета-тулов, собирает серверы в именованные наборы, держит каждый набор отдельным
процессом со своим портом и ключом и управляет реестром из веб-панели.

**Документация:** [docs/ru](docs/ru/index.md) — установка, конфигурация, CLI, панель,
мета-тулы, архитектура. English: [docs/en](docs/en/index.md).

- Десять мета-тулов вместо всего каталога инструментов — `search_tools`
  превращает задачу словами в готовые вызовы
- Скиллы: набор отдаёт свои (вшитые и из каталога данных), скиллы из
  `skillsDir` сервера и скиллы нижестоящих серверов; изменившийся скилл
  сервера или нижестоящего ждёт одобрения, одобренные копии хранятся
- Одна точка входа и один ключ на набор
- Реестр, ключи и живой поток вызовов в панели
- Состав набора, импорт и экспорт, готовый промт для агента из инструментов набора
- Песочница для stdio-серверов, OAuth для удалённых
- Один статический бинарник без зависимостей времени выполнения

## Быстрый старт

Архивы релиза есть для linux и darwin на amd64 и arm64; Windows поддерживается
сборкой из исходников (`go build ./cmd/mcprig`) и тестируется на `windows-latest`,
отдельного архива в этой фазе нет. Linux amd64:

```bash
curl -LO https://github.com/akrhin/mcprig/releases/download/v0.10.0/mcprig_0.10.0_linux_amd64.tar.gz
tar -xzf mcprig_0.10.0_linux_amd64.tar.gz
MCPRIG_PASSWORD=change-me ./mcprig panel
```

Откройте <http://localhost:9091>, войдите как `admin`, добавьте сервер, добавьте
набор с этим сервером, нажмите **Start**, затем создайте ключ набора. Панель
показывает токен один раз; сохраните его туда, куда смотрит только владелец:

```bash
umask 077; printf '%s' '<token>' > demo.key
```

![mcprig panel](design/ui/demo.gif)

*Панель: набор запускается, его 25 инструментов появляются, выдаётся ключ; вызов агента попадает в живой хвост.*

Docker работает так же и не требует Go: `docker pull ghcr.io/akrhin/mcprig:latest`
(`latest-full` добавляет node и python для `npx`/`uvx`-серверов). Юниты systemd,
состав архива и каталог состояния: [docs/ru/install.md](docs/ru/install.md).

## Подключение клиента

`init` печатает фрагмент для конфигурации самого клиента и никогда её не правит:

```bash
./mcprig init --client claude --set demo \
  --remote http://127.0.0.1:9100/mcp --key-file ./demo.key
```

```json
{
  "mcpServers": {
    "mcprig-demo": {
      "type": "http",
      "url": "http://127.0.0.1:9100/mcp",
      "headers": {
        "Authorization": "Bearer <token>"
      }
    }
  }
}
```

`--client opencode` печатает JSON с корнем `mcp`, `--client codex` — таблицу TOML.
Порт в адресе — свой у набора: он виден чипом в шапке набора, а полный адрес — в
топбаре ([docs/ru/panel.md](docs/ru/panel.md#что-показывает)). Если клиент сам
запускает бинарник, вместо `--remote` передайте `--config` с
`servers.json` этого набора: фрагмент будет запускать `mcprig stdio` без порта и
без ключа. Панель пишет конфиг набора в каталог состояния —
`$MCPRIG_DATA_DIR/sets/demo/servers.json`, где `MCPRIG_DATA_DIR` по умолчанию
равен `~/.local/state/mcprig`; а `~/.config/mcprig/sets/demo/servers.json` —
файл, с которым работает юнит `mcprig-set@`
([docs/ru/install.md](docs/ru/install.md#состояние-на-диске)). Обе формы с
реальным выводом: [docs/ru/cli.md](docs/ru/cli.md#init).

## Архитектура

Клиент → одна точка входа набора → десять мета-тулов (шесть работают с серверами,
четыре обслуживают ресурсы и промты) → нижестоящие серверы этого
набора. Панель держит по одному процессу `mcprig serve` на набор, поэтому
перезапуск или падение одного набора не задевает остальные. Каждая схема ниже
открывается интерактивно (темы, зум, экспорт PNG/SVG) по клику, а спецификация,
из которой она генерируется, лежит рядом как `.json`.

<details>
<summary>Архитектура: клиент, набор, серверы, панель, файлы состояния</summary>

[![архитектура mcprig](docs/diagrams/mcprig.architecture.ru.png)](docs/diagrams/mcprig.architecture.ru.html)

</details>

<details>
<summary>С прокси и без него: чем платит контекст и что получает оператор</summary>

[![с прокси и без](docs/diagrams/mcprig.why.ru.png)](docs/diagrams/mcprig.why.ru.html)

</details>

<details>
<summary>Что умеет один бинарник: сервер, защита, наблюдение, управление</summary>

[![что умеет один бинарник](docs/diagrams/mcprig.capabilities.ru.png)](docs/diagrams/mcprig.capabilities.ru.html)

</details>

Сравнение с другими прокси и слабые места — [docs/ru/alternatives.md](docs/ru/alternatives.md).

| | mcprig | Docker MCP Gateway | MetaMCP | 1mcp | sparfenyuk/mcp-proxy |
| --- | --- | --- | --- | --- | --- |
| поставка | один статический бинарник на Go | плагин Docker CLI, серверы как контейнеры | compose с Postgres | npm, Node | Python, PyPI |
| много серверов за одной точкой входа | да, своя у каждого набора | да | да, по пространству имён на endpoint | да | нет, один сервер на процесс |
| что видит клиент | десять мета-тулов | весь каталог | весь каталог | весь каталог или три ленивых инструмента | весь каталог |
| веб-панель | да | нет, Docker Desktop | да | в документации нет | нет |
| песочница для stdio-серверов | bubblewrap | изоляция контейнером | не заявлена | не заявлена | нет |
| состояние на 2026-12-11 | активен | активен | архивирован 2026-11-12 | активен | активен |

Строки взяты из README самих проектов, не из запущенных экземпляров; «не
заявлена» значит, что README об этом не пишет. Источники и оговорки —
[docs/ru/alternatives.md](docs/ru/alternatives.md).

## Конфигурация

Набор — это один `servers.json` в формате lazy-mcp, читаемый как есть: `servers[]`
с `command` или `url`, плюс `env`, `headers`, `sandbox`, `transport`,
`permissions`. Панель пишет тот же файл для наборов, которыми управляет, так что
конфигурация ручная и конфигурация из браузера — не два разных формата.

`"sandbox": {}` ставит stdio-сервер под `bubblewrap`: корень только на чтение, без
`/home`, без сети, лимиты через `prlimit`. Сервер с тегом `untrusted` без песочницы не
запустится. Справочник полей и чего песочница не ограничивает:
[docs/ru/configuration.md](docs/ru/configuration.md).

## Безопасность по умолчанию

Набор без `authToken` отказывается стартовать, если не открыт явно; сравнение
пароля панели занимает одинаковое время, с ограничением попыток по IP; токен один раз
отдаётся целиком, дальше — префиксом. Режимы авторизации, политика `Host`,
правила `permissions`, лимиты и потолок тела 4 МиБ:
[docs/ru/configuration.md](docs/ru/configuration.md) и
[docs/ru/panel.md](docs/ru/panel.md).

## Сборки релиза

С `0.8.0` — один продукт и одна сборка. Версия `0.7.0` выходила двумя сборками,
**baseline** и **improved**; это история, она описана в
[docs/ru/release-0.7.0.md](docs/ru/release-0.7.0.md).

## Состояние

До 1.0, один оператор: одна панель, один пароль, без ролей пользователей. Справка
CLI и строки логов — на русском.

Issues и pull requests — см. [CONTRIBUTING.ru.md](CONTRIBUTING.ru.md). Об
уязвимостях: [SECURITY.md](SECURITY.md).

## Лицензия

MIT, см. [LICENSE](LICENSE).

---

[English](README.md) · [Русский](README.ru.md)
