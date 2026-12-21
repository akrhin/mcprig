[← Индекс документации](../index.md)
[EN](../en/versioning.md) · RU

# Версионирование

Спецификация версионирования: что такое версия продукта, какие поверхности её
несут, кто что поднимает и какие проверки это сторожат. Пошаговая процедура
релиза живёт в [dev/release.md](dev/release.md); эта страница владеет политикой
и картой поверхностей.

## Что считается версией продукта

[SemVer](https://semver.org/) `MAJOR.MINOR.PATCH`, публикуется тегом git
`vX.Y.Z`. Тег — единственный источник версии: константы версии в дереве нет.
`cmd/mcprig/main.go` несёт `var version = "dev"`; релизная сборка штампует её
через `-X main.version={{ .Version }}` в `.goreleaser.yaml`, поэтому обычная
сборка из исходников печатает `dev`. `mcprig --version` печатает голую версию
без ведущего `v` ([cli.md](cli.md)). Образы получают
`--build-arg VERSION=X.Y.Z`; `Dockerfile` отвергает значение с ведущим `v` до
компиляции.

До 1.0 числа означают:

| Изменение | Поднятие |
| --- | --- |
| Фикс, сохраняющий каждый контракт, ключ конфигурации и схему мета-инструмента как были | `PATCH` |
| Новый мета-инструмент, ключ конфигурации, флаг, поверхность панели или заметное оператору изменение поведения | `MINOR` |
| Ломающее изменение: переименованный или удалённый ключ конфигурации, несовместимый мета-инструмент или контракт `/mcp`, изменённый auth-дефолт | `MINOR` до 1.0, `MAJOR` после 1.0 |
| Документация, тесты, CI, рефакторинг без наблюдаемых изменений | `PATCH` или релиза нет вовсе |

Ломающее изменение едет в `MINOR` только до 1.0; оно обязано сказать об этом в
своём разделе changelog и нести заметку о миграции в
[upgrading.md](upgrading.md). Опубликованный тег никогда не двигают и не
удаляют — сломанный релиз получает новый `PATCH`.

Страница не повторяет номер текущего релиза: живые пины лежат в `server.json`,
README и страницах установки, их двигает `release.sh`.

## Как выходит релиз

Релиз выходит только по явному слову владельца; зелёные тесты — не разрешение.
Кто что делает:

1. Владелец даёт слово и номер.
2. `scripts/release.sh X.Y.Z` запускается с `master`: поднимает девять файлов
   (оба changelog, оба README, обе страницы установки, `deploy/README.md`,
   `server.json`, `SECURITY.md`), коммитит `release: X.Y.Z` — больше в этом
   коммите ничего не меняется — и ставит аннотированный тег `vX.Y.Z` на него
   **до** ворот:
   `TestDocsVersionPins` читает `git describe --tags --abbrev=0`, поэтому ворота
   обязаны видеть новый тег. Скрипт гоняет `bash scripts/gate.sh`, пушит ветку
   и тег, открывает PR в `master` и только затем пушит `master` и тег в Gitea.
3. Воркфлоу GitHub `release` собирает архивы и образы, сканирует их, записывает
   дайджесты образов в заметки релиза и `digests.txt` и публикует страницу
   релиза. Заметки — раздел `CHANGELOG.md` для тега, вырезанный
   `scripts/release-notes.sh`.
4. Воркфлоу Gitea `images` собирает те же две цели и наполняет реестр хоста.

Полная процедура, предварительные проверки и ловушки:
[dev/release.md](dev/release.md).

Последний опубликованный релиз: самый новый аннотированный тег `vX.Y.Z` на
своём коммите `release: X.Y.Z`. [dev/release.md](dev/release.md) перечисляет
все теги, которые пушит релизный воркфлоу, включая плоский тег GHCR.
Известных отклонений нет.

## Что на что влияет

Штампуются при сборке, только из тега:

| Поверхность | Где | Кто поднимает | Проверка |
| --- | --- | --- | --- |
| Версия бинарника | `cmd/mcprig/main.go` (`var version`), ldflags `.goreleaser.yaml` | тег, через `-X main.version` | `mcprig --version`; сборка из исходников печатает `dev` |
| Версия сборки образа | `Dockerfile` (`ARG VERSION`) | CI, `--build-arg VERSION` из тега | сборка отвергает ведущий `v` |
| Имена архивов | `.goreleaser.yaml` (`mcprig_X.Y.Z_<os>_<arch>`) | тег | `scripts/release-docs-check.sh` |

Пины в дереве, поднимает `scripts/release.sh` в коммите `release: X.Y.Z`:

| Поверхность | Где | Кто поднимает | Проверка |
| --- | --- | --- | --- |
| Версия пакета и идентификатор образа | `server.json` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Ссылки на архивы `vX.Y.Z` (упоминание образа `latest` не пинуется) | `README.md`, `README.ru.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Пины образов `X.Y.Z-slim`/`-full`, `VERSION=X.Y.Z`, имена архивов | `docs/en/install.md`, `docs/ru/install.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Примеры образов `X.Y.Z-slim`/`-full` | `deploy/README.md` | `release.sh` | `release-docs-check.sh` |
| `## [Unreleased]` → `## [X.Y.Z] - дата` | `CHANGELOG.md`, `CHANGELOG.ru.md` | `release.sh` | `release-notes.sh` читает раздел тега |
| Поддерживаемая ветка `X.Y.x` | `SECURITY.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |

Ручные поверхности — `release.sh` их не трогает:

| Поверхность | Где | Кто поднимает | Проверка |
| --- | --- | --- | --- |
| Разделы миграции под релиз | `docs/en/upgrading.md`, `docs/ru/upgrading.md` | автор, вручную | ревью |
| Образы compose следуют `latest` / `latest-full`, числового пина нет | `deploy/docker-compose.yml` | никто, по замыслу | — |
| Ссылка `releases/latest`, имя образа без тега | `site/index.html` | никто | нет |
| Compare-ссылки внизу (`Unreleased` → последний тег) | `CHANGELOG.md`, `CHANGELOG.ru.md` | вручную | нет |

Внутренние носители — не версия продукта, см. ниже:

| Поверхность | Где | Кто поднимает | Проверка |
| --- | --- | --- | --- |
| `version` формата и `hashVersion` записи в `skills.lock.json` | на набор, в каталоге данных; не коммитится | код пишет версию 2; записи v1 мигрируют при первом появлении | `internal/toollock` |
| Ревизия протокола MCP | по умолчанию `2026-07-28`; stdio-даунстрим запинен на `2025-11-25` (`internal/downstream/connect.go`) | код, с апгрейдами SDK | [architecture.md](architecture.md) |
| Go-тулчейн | `go.mod` (`go 1.27.5`), `GO_VERSION` в CI | вручную, в PR | сборка |

## Каналы и теги образов

Выходят две сборки: `slim` (по умолчанию) и `full`.

| Канал | Теги | Кто наполняет |
| --- | --- | --- |
| GHCR `ghcr.io/akrhin/mcprig` | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full` и плоский `X.Y.Z` (тегуется из `slim`) | воркфлоу GitHub `release` |
| Docker Hub `docker.io/akrhin/mcprig` | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full` и плоский `X.Y.Z` (тегуется из `slim`) | тот же воркфлоу, только при заданном `DOCKERHUB_TOKEN`; сбой зеркала не роняет релиз |
| Реестр хоста | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full` — плоского `X.Y.Z` нет | только воркфлоу Gitea `images` |

Плоский тег существует, потому что `server.json` называет пакет как
`ghcr.io/akrhin/mcprig:X.Y.Z`, и реестр MCP проверяет именно этот тег. Его несут
GHCR и Docker Hub; в реестре хоста плоского тега нет — асимметрия текущего
состояния, а не замысел.

`latest` и `latest-full` всегда указывают на новейший релиз, никогда на ветку.
Плавающего тега `X.Y` нет.

Каждый релиз записывает дайджест (`@sha256:…`) всех пяти тегов GHCR в заметки
релиза и ассет `digests.txt`, а `scripts/release.sh` печатает их в отчёте.
Дайджест неизменяем, а `latest`/`latest-full` остаются значением по умолчанию
для compose и пути установки; override задокументирован в [install.md](install.md)
и `deploy/README.md`.

История: `0.7.0` был единственным исключением с двумя сборками (`0.7.0-baseline`
и `0.7.0-improved`). Эти теги есть в истории git, но текущие скрипты суффикс
сборки уже не обрабатывают: `scripts/release-notes.sh` ищет точный раздел
`## [tag]`, а `release-docs-check.sh` принимает только `X.Y.Z`.

## Отдельные версии внутри продукта

- **`skills.lock.json`** живёт на набор в каталоге данных и не коммитится.
  Версия формата файла — 2, каждая запись несёт `hashVersion` 2
  (`internal/toollock/toollock.go`). Версия живёт на записи, а не только на
  файле: запись, не увиденная после апгрейда, остаётся v1, и её хэш проверяется
  старым каноном; записи v1 мигрируют по одной при первом появлении. Это формат
  лока одобрений, не версия продукта.
- **Ревизия протокола MCP** отдельна от версии продукта. Ревизия провода по
  умолчанию — `2026-07-28`; stdio-даунстримы остаются запиненными на
  `2025-11-25` (`internal/downstream/connect.go`). Поведение провода —
  stateless `POST` (SEP-2567), `subscriptions/listen` (SEP-2575), проброс
  `traceparent` (SEP-414) — описано в [architecture.md](architecture.md).
- **Go-тулчейн**: `go.mod` требует `go 1.27.5`, CI пинует тот же `GO_VERSION`.
  Путь модуля `github.com/akrhin/mcprig` не несёт суффикса `/vN`; Go требует
  его только с v2.
- **Spec-слой**: спеки возможностей живут в `openspec/specs/`; они
  версионируются вместе с репозиторием и `CHANGELOG.md`, отдельной версии
  спецификаций нет.

## Правила для PR

- Запись changelog идёт под `## [Unreleased]` в `CHANGELOG.md` (и его
  RU-зеркале). `CHANGELOG.md` — единственный источник релизных заметок: разделы
  Keep a Changelog Added / Changed / Fixed / Removed / Security, от большего
  импакта к меньшему.
- Никогда не поднимай пины версии в PR. `server.json`, README и страницы
  установки принадлежат `release.sh`; `TestDocsVersionPins` уронит PR, который
  пинует впереди тега.
- Документация, тесты и CI едут как `PATCH` или ждут следующего релиза — своего
  релиза не форсируют.
- Ломающее изменение до 1.0 едет в `MINOR`, говорит об этом в своём разделе
  changelog и несёт заметку о миграции в `upgrading.md`.

## Проверки перед тегом

- `bash scripts/gate.sh` — `gofmt`, `go build`, `go vet`,
  `go test ./... -race -count=1 -p 1 -timeout 20m`, `scripts/docs-check.sh`. `release.sh`
  гоняет ровно это на коммите с тегом.
- `bash scripts/gate.sh --full` — добавляет e2e bwrap-песочницы, приёмку панели
  (Playwright), прогон contract-e2e (парольная панель, `E2E_AUTH=1`), приёмку
  моделей развёртывания и сборку/smoke образов Docker (`scripts/image-smoke.sh`:
  сборка `slim` и `full`, `serve --version`, smoke `/healthz`).
- `bash scripts/contract-e2e.sh` — контракт против замороженного
  TypeScript-эталона. Гоняется локально в `gate.sh --full` и в CI job
  `contract-e2e`; `release.sh` запускает обычный `gate.sh`, поэтому на теге его
  не вызывает.
- Docker smoke — `scripts/image-smoke.sh` (собирает `slim` и `full`, проверяет
  `serve --version`, `/healthz` панели и smoke `npx` для `full`): локально его
  гоняет `gate.sh --full`, CI job `docker` — с `--scan` (тот же smoke плюс
  scan-gate) на каждом PR/push, а `make ci-image` использует его.
- Дополнительная ручная репетиция (`goreleaser` snapshot и прочее):
  [dev/release.md](dev/release.md), «Дополнительные проверки перед релизом».

## Бест-практики и что из них применимо к нам

Разделы выше описывают внедрённое. Этот раздел сверяет спецификацию с
опубликованными практиками. Всё в колонке «Внедрять» — предложение, а не
обязательство: ничего ниже не сделано, если страница выше уже не говорит, что
это внедрено. Колонка «сейчас» — проверенное текущее состояние.

| Практика | Что рекомендует источник | Как у нас сейчас (факт) | Пробел | Внедрять | Цена |
| --- | --- | --- | --- | --- | --- |
| SemVer 0.x ([пункт 4](https://semver.org/#spec-item-4)) | "Major version zero (0.y.z) is for initial development. Anything MAY change at any time." | Более строгое домашнее правило: ломающее = MINOR до 1.0, MAJOR после; changelog обязан сказать об этом и нести заметку о миграции (выше). | Ничего не форсирует заметку. | Сохранить строгое правило; без автоматизации. | Ноль. |
| Единый источник, генерируемые пины ([GoReleaser](https://goreleaser.com/customization/templates/), [release-please](https://github.com/googleapis/release-please)) | Штамповать из одного источника; release-please автоматизирует поднятия и changelog, но "does not handle publication to package managers". | Тег — источник; goreleaser штампует бинарник. `release.sh` гоняет неякорный глобальный `sed` по шести файлам, `SECURITY.md` отдельно; `TestDocsVersionPins` берёт версию из `git describe` и проверяет вхождение. | Сплошной sed может переписать постороннее вхождение; нет якорных шаблонов, ожидаемых чисел совпадений, генерируемого блока пинов. | Да, позже: якорные перезаписи по поверхностям + числа совпадений. Без release-please: история merge-коммитов, двуязычный ручной changelog, релиз под контролем человека. | Средняя: ~20 строк в `release.sh` + счётчики. |
| Неизменяемые теги, дайджесты ([Docker](https://docs.docker.com/build/building/best-practices/)) | Теги изменчивы; дайджест неизменяем. | GHCR несёт `X.Y.Z-slim`/`-full`, `latest`/`latest-full`, плоский `X.Y.Z`; реестр хоста — то же без плоского. Политика запрещает двигать опубликованный тег; реестр это не форсирует. Каждый релиз записывает дайджест `@sha256` каждого тега GHCR в заметки и `digests.txt`, а `release.sh` их печатает; compose следит за `latest` по замыслу. | Нет: дайджесты публикуются с каждым релизом, override `@sha256` задокументирован. | Готово: публиковать дайджест рядом с каждым тегом, документировать override `@sha256`. `latest` сохранить — он нужен пути compose/install. | Малая: вывод отчёта + доки. |
| Провенанс, подписи, SBOM ([SLSA](https://slsa.dev/), [аттестации](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds), [cosign](https://github.com/sigstore/cosign), [CycloneDX](https://cyclonedx.org/)) | Провенанс SLSA L1/L2, аттестации артефактов, keyless-подписи, машиночитаемый SBOM. | Scan-gate Trivy и CycloneDX SBOM есть (`image-scan.sh` пишет, `release.yml` загружает). Образы одноархитектурные linux/amd64 — без buildx, без platforms; архивы покрывают linux/darwin × amd64/arm64. Нет cosign, нет аттестаций, нет `id-token: write` вне `pages.yml`. | Неподписанные, неаттестованные, только amd64 образы. | Подписи + аттестации позже: два шага + `id-token: write`, GHCR публичный. Multi-arch: нет — спроса на arm64-образы нет, архивы покрывают arm64, buildx+QEMU удваивает цену сборки. | Низкая для подписей; высокая для multi-arch. |
| Пины по дайджесту в развёртывании ([Docker](https://docs.docker.com/build/building/best-practices/)) | Пин по дайджесту гарантирует тот же образ, но отказывает от автоматических фиксов. | Compose по умолчанию использует `latest`/`latest-full` и принимает `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL`; override `@sha256` задокументирован, а пины `deploy/README.md` поднимает `release.sh` и проверяет `release-docs-check.sh`. | Нет: дефолтный compose по-прежнему следит за `latest` по замыслу. | Готово: документировать `MCPRIG_IMAGE=…@sha256:…` и включить пин README в релизную проверку; пин по дайджесту не дефолт. | Только доки. |
| Дисциплина changelog ([Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)) | Added/Changed/Deprecated/Removed/Fixed/Security, Unreleased наверху, даты, ссылки на версии; fix→PATCH, feat→MINOR, breaking→MAJOR. | Оба changelog объявляют `Keep a Changelog 1.1.0, SemVer` в шапке, это форсит `release-docs-check.sh`; доминируют Added/Changed/Fixed; встречаются Docs/Internal; Deprecated/Removed/Security не используются; compare-ссылки актуальны (`Unreleased` → последний `vX.Y.Z...HEAD`, все релизные ссылки определены). Subjects в основном conventional, но доминируют merge-коммиты; конфига release-please нет; changelog goreleaser инертен — publish пропущен. | Deprecated/Removed/Security не используются; автоматизация воевала бы с двуязычным ручным changelog. | Готово: декларация в шапке форсится; Deprecated/Removed/Security — по случаю. Нет release-please. | Минуты на фиксы; высокая на автоматизацию. |
| Канал предрелизов ([SemVer пункт 9](https://semver.org/#spec-item-9)) | Идентификаторы `-rc.N`, приоритет ниже релиза. | `release.sh` и `release-docs-check.sh` принимают только `X.Y.Z`; `release-notes.sh` ждёт точный раздел; оба тег-воркфлоу триггерятся на любой `v*` и безоговорочно двигают `latest`/`--latest`. | rc-тег сегодня прошёл бы весь путь публикации и двинул `latest` — или упал бы на шаге заметок. | Позже, только если rc-канал нужен: трогает regex `release.sh`, оба check-скрипта, `release-notes.sh`, guards `latest` в обоих воркфлоу. | Средняя: 5 файлов. |
| Окно поддержки ([политика Go](https://go.dev/doc/devel/release)) | Правила SemVer нет; Go поддерживает релиз, пока не выйдут два более новых мажора. | `SECURITY.md` обещает фиксы только текущему минору (`X.Y.x`), форсят `release-docs-check.sh` и `TestDocsVersionPins`. | У пользователя на прошлом миноре нет пути бэкпортов. | Сейчас без изменений; на 1.0 явно сказать «последний минор + предыдущий минор для security-фиксов». | Ноль сейчас. |
| Политика депрекации ([SemVer пункт 7](https://semver.org/#spec-item-7)) | Депрекация публичного API требует поднятия MINOR; у Keep a Changelog есть категория Deprecated. | Политики нет; только маркеры в коде и доках (написание `namesOnly` для `detail`, депрекации по протоколу) без названного релиза удаления. | Нет окна, нет обещания "deprecated in X, removed in Y". | Позже: один абзац — депрекация в MINOR, `### Deprecated`, удаление не раньше следующего MINOR. Достаточно для одного мейнтейнера. | Низкая. |
| Версия протокола ≠ версия продукта ([MCP](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning)) | Ревизии по дате `YYYY-MM-DD`, поднимаются только при обратно-несовместимых изменениях. | Провод `2026-07-28`, stdio-даунстрим запинен на `2025-11-25`; код не связывает ревизию с `main.version`; эта страница и `architecture.md` уже их разделяют. | По сути нет; `architecture.md` мог бы ссылаться на официальную страницу версионирования. | Без изменений. | Ноль. |

**Приоритет**

- 0.10: якорные перезаписи пинов со счётчиками совпадений в `release.sh`; подписи + аттестации провенанса; абзац о депрекации; rc-канал только если нужен. Ограниченные правки с реальной ценностью; rc требует guards в воркфлоу.
- Позже: multi-arch образы; автоматизация release-please/Conventional Commits; пины по дайджесту как дефолт compose. Цена или конфликт с текущим замыслом.

## См. также

- [dev/release.md](dev/release.md) — процедура релиза, по шагам.
- [install.md](install.md) — архивы, образы, юниты, каталог состояния.
- [cli.md](cli.md) — `--version` и флаги.
- [../../CONTRIBUTING.md](../../CONTRIBUTING.md) — правила участия в проекте.
- [architecture.md](architecture.md) — процессы, HTTP-транспорт, ревизии
  протокола.
