# Участие в разработке

mcprig — проект до 1.0 с одним оператором. Разработка идёт на GitHub
(`akrhin/mcprig`): там дерево, там открывают issue и pull request, там
`.github/workflows/ci.yml` гоняет проверки, а `.github/workflows/release.yml`
режет релиз и публикует архивы и образы. Gitea — зеркало кода; она запускает
один свой воркфлоу, `images` по тегу, потому что реестр хоста с GitHub
недоступен.

Прочитать до первой правки: `AGENTS.md` (правила репозитория),
`docs/CURRENT-GOAL.md` (этап и его ворота), `docs/ru/dev/development.md` (сборка,
тесты, стенд). Поведение берётся из `docs/history/reference/ts-manager-contract.md`;
правка, которая ему противоречит, требует записи в `docs/history/decisions/`.

## Что куда

| Что | Куда |
| --- | --- |
| ошибка или предложение | issue на GitHub, `akrhin/mcprig/issues` |
| проблема безопасности | лично владельцу, не публичным issue |
| вопрос по установке | сначала документация: `docs/ru/` |
| правка | pull request на GitHub в `dev` из ветки, не коммит в `master` или `dev` |

## Issue

Одна проблема — один issue; сначала поищи среди закрытых.

- Заголовок: `область: что не так`, например
  `sandbox: на alpine нет prlimit, падает каждый сервер в песочнице`.
  Области: `panel`, `set`, `stdio`, `sandbox`, `config`, `cli`, `docs`,
  `docker`.
- В теле: что случилось, что ожидалось, как воспроизвести (команды и конфиг,
  где секреты заменены на `<token>`), версия (`mcprig --version` или тег
  образа) и точная строка ошибки. Тексты ошибок русские и ищутся по коду —
  вставляй как есть, не перепечатывай.
- Форма issue спрашивает эти поля; issue без версии и строки ошибки
  возвращается за ними.

## Ветки

- `master` — выпущенное состояние. Туда попадают только pull request из `dev`
  и релизный pull request `release/vX.Y.Z`.
- `dev` — интеграция. Любая правка попадает сначала туда, pull request'ом из
  ветки `<префикс>/<короткое-имя>`, созданной от `dev`.
- После релиза `master` вливается в `dev`, чтобы merge- и релизный коммиты были
  и в интеграции.
- Когда порция готова, `dev` уходит в `master` pull request'ом. Релиз —
  `scripts/release.sh X.Y.Z`: ветка `release/X.Y.Z` от `master`, тег на
  релизном коммите до её pull request — см.
  [release.md](docs/ru/dev/release.md).

## Pull request

- Ветка: `<префикс>/<короткое-имя>`, например `feat/panel-isolation`.
- Коммиты: Conventional Commits с русским заголовком —
  `type(scope): subject`. Типы: `feat`, `fix`, `docs`, `test`, `refactor`,
  `perf`, `chore`, `release`. Один коммит — одно осмысленное изменение.
- Заголовок PR = изменение одной строкой, в той же форме, что коммит: он
  становится заголовком merge-коммита.
- Тело PR: что изменилось и зачем, какие ворота прогнаны и с каким
  результатом, какие доки и changelog тронуты, `Closes #N`.
- `git commit` без `--no-verify`: хук собирает дерево и гоняет тесты.

Ворота перед push:

```bash
bash scripts/gate.sh        # gofmt, build, vet, тесты с race, docs-check
bash scripts/gate.sh --full # + bwrap-песочница и приёмка панели
```

Весь обязательный набор CI гоняется локально одной командой:

```bash
make ci        # golangci-lint + gitleaks по истории + gate
make ci-image  # docker build slim/full + trivy (нужен Docker)
```

`make ci` берёт версии линтера и gitleaks из `.github/workflows/ci.yml`,
ставит их в `.tmp/ci-tools` (первый прогон требует прокси модулей) и запускает
`scripts/gate.sh`. gitleaks читает всю историю: в неглубоком клоне сначала
`git fetch --unshallow`.

Ворота гоняют набор с race и `-p 1`: `internal/manager` и `e2e` поднимают
настоящие наборы в общем тестовом диапазоне 9200–9299 (`MCPRIG_TEST_PORT_BASE`,
по умолчанию 9200) и отбирают порты друг у друга при параллельном прогоне.
Публичный диапазон 9100–9199 остаётся живым наборам. Контрактный набор идёт
против живого панельного сервера:

```bash
E2E_BASE=http://127.0.0.1:9091 ./scripts/contract-e2e.sh
```

Правка поведения обновляет `docs/en/` и `docs/ru/` вместе и добавляет строку в
`CHANGELOG.md` под `## [Unreleased]`. Если обновлять нечего — так и написать в
теле PR.

## Код

- Go в стандартном стиле; новая зависимость требует причины в PR.
- Комментарий объясняет «почему», которого не видно в коде, одной строкой.
- Нетривиальная логика (ветвление, цикл, парсер, всё, что касается токенов,
  авторизации или песочницы) приходит с тестом.
- Дефекты TypeScript-эталона — требования к исправлению, а не поведение для
  копирования: ни одна строка TypeScript сюда не переносится.

## Версионирование

[SemVer](https://semver.org/), `MAJOR.MINOR.PATCH`, в git-теге `vX.Y.Z`.
Версия берётся только из тега: goreleaser подставляет её через
`-X main.version={{ .Version }}`, сборка из исходников печатает `dev`, а
`mcprig --version` (и версия в панели) показывает, что входит в бинарник. В дереве
константы версии нет — вручную поднимать нечего.

До 1.0 числа значат:

| Изменение | Инкремент |
| --- | --- |
| исправление, при котором контракт, ключи конфига и схемы мета-инструментов не меняются | `PATCH` |
| новый мета-инструмент, ключ конфига, флаг, экран панели или поведение, которое оператор заметит | `MINOR` |
| ломающее изменение — переименованный или убранный ключ, несовместимый контракт мета-инструментов или `/mcp`, изменённый дефолт авторизации | `MINOR` до 1.0, `MAJOR` после |
| доки, тесты, CI, рефакторинг без наблюдаемого изменения | `PATCH` или релиза нет вовсе |

Ломающее изменение попадает в `MINOR` только пока проект до 1.0, и оно обязано
сказать об этом в своей секции changelog и нести заметку о миграции. После 1.0
ломающих изменений в миноре нет.

Теги образов следуют релизу: `X.Y.Z-slim` и `X.Y.Z-full`, плюс `latest` и
`latest-full` на самый свежий релиз — никогда на ветку.

Правила:

- Тег ставится на коммит `release: X.Y.Z` (в сообщении нет `v`) и указывает на
  этот коммит, а не на результат мержа в `master`; коммит переносит
  `## [Unreleased]` в `## [X.Y.Z] - YYYY-MM-DD` и оставляет `Unreleased`
  пустым. Больше в этом коммите ничего нет.
- Опубликованный тег не переносится и не удаляется; сломанный релиз получает
  новый `PATCH`.
- `CHANGELOG.md` — единственный источник release notes: Added / Changed /
  Fixed / Removed / Security, важное выше.

## Образы

Два образа, `slim` и `full` (см. [docs/ru/install.md](docs/ru/install.md)), раздаются
из GitHub Container Registry как `ghcr.io/akrhin/mcprig`.

Задача CI по тегу в GitHub собирает и пушит оба (см. ниже). Руками:

```bash
reg=ghcr.io/akrhin/mcprig
ver=$(git describe --tags --abbrev=0 | sed 's/^v//')
for target in slim full; do
  docker build --target "$target" --build-arg VERSION="$ver" \
    --build-arg REVISION="$(git rev-parse --short HEAD)" -t "$reg:$ver-$target" .
  docker push "$reg:$ver-$target"
done
```

Задача CI по тегу `v*` делает то же самое и вдобавок ставит `latest` (slim) и
`latest-full`. Ей нужны секреты `REGISTRY`, `REGISTRY_USER` и
`REGISTRY_PASSWORD`; без них она печатает, что пропустила шаг. Задача идёт до
публикации релиза, поэтому `latest` сдвигается на теге; если релиз приходится
резать заново, `latest` остаётся на прежней версии — переназначь две метки
руками:

```bash
for pair in "slim latest" "full latest-full"; do
  set -- $pair
  docker build --target "$1" --build-arg VERSION="$ver" -t "$reg:$2" .
  docker push "$reg:$2"
done
```

`VERSION` всегда без ведущего `v`; Dockerfile отвергает форму `vX.Y.Z` до сборки.

## Релиз

Релиз режется в GitHub. Тег `v*` запускает `.github/workflows/release.yml`:
проверки, затем goreleaser собирает архивы с `--skip=publish`; `gh` создаёт
страницу релиза и загружает туда архивы и checksums. Образы `slim`/`full` идут
в GHCR, а в Docker Hub — при заданном `DOCKERHUB_TOKEN`; реестр хоста наполняет
только воркфлоу Gitea `images`. Release notes — секция `CHANGELOG.md` этого
тега, срезанная из `## [Unreleased]` коммитом `release:`.

Каждый пуш и каждый pull request гоняет `.github/workflows/ci.yml`: gofmt,
`go mod tidy -diff`, vet, сборку и кросс-сборку, тесты с `-race`,
`golangci-lint`, `govulncheck`, `gitleaks` по всей истории,
`scripts/docs-check.sh`, `node --check web/app.js` и `docker build` обеих целей
образа на pull request, который трогает `Dockerfile`, `.dockerignore`,
`go.mod`/`go.sum` или `docker/`. `codeql.yml` сканирует Go и JavaScript панели;
`dependency-review.yml` валит pull request, который добавляет уязвимую
зависимость. Gitea зеркалит код и запускает один воркфлоу,
`.gitea/workflows/images.yml`: по тегу он собирает образы для реестра хоста;
проверки и релиз остаются на GitHub.
