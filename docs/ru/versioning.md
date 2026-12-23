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
| Документация, тесты, CI, рефакторинг без наблюдаемых изменений | нет — не релизное, changelog не трогает |

Сейчас остаёмся на 0.9.x. 0.10.0 — осознанный этап `MINOR`, а не автоматически
следующий номер; 1.0.0 — отдельное решение владельца, дающее обещание
совместимости. Поднятие выводится из содержимого `## [Unreleased]` в changelog
(см. «Объём релиза»), руками его не выбирают.

Ломающее изменение едет в `MINOR` только до 1.0; оно обязано сказать об этом в
своём разделе changelog и нести заметку о миграции в
[upgrading.md](upgrading.md). Опубликованный тег никогда не двигают и не
удаляют — сломанный релиз получает новый `PATCH`.

Страница не повторяет номер текущего релиза: живые пины лежат в `server.json`,
README и страницах установки, их двигает `release.sh`.

## Объём релиза

Релизное — заметное пользователю изменение: новый или изменённый публичный
контракт, ключ конфигурации, флаг CLI, поверхность панели, поведение
мета-инструмента или оператора, исправление ошибки либо наблюдаемый
security/perf-фикс. Только доки, тесты, CI, внутренний рефакторинг, внутренний
тулинг и правки зависимостей без заметного пользователю эффекта не релизные: в
changelog не идут и релиза не форсируют — их тело PR говорит
«no user-visible change».

Поднятие версии следует из содержимого `## [Unreleased]`, а не из желания:

- только записи `Fixed` или `Security` → `PATCH` (`0.9.Z+1`);
- любая запись `Added`, `Changed`, `Deprecated` или `Removed`, либо маркер
  `BREAKING CHANGE:` → `MINOR` до 1.0 (`0.9.7` → `0.10.0`, patch сбрасывается
  в 0); на 1.0 и позже ломающее изменение → `MAJOR`, иначе `MINOR`.

`scripts/release-scope-check.sh` отклоняет несовпавшее или пропущенное число,
`PATCH` с `Added`/`Changed`/`Deprecated`/`Removed` или `BREAKING CHANGE:`,
`MINOR` только из `Fixed`/`Security` и `0.9.7` → `1.0.0`: 1.0.0 — решение
владельца, а не валидатора.

Готовность релиза — в `## [Unreleased]` есть релизная запись и одно из:

- security- или критический P0–P1 фикс — одного пункта `PATCH` достаточно;
- одна связная тема из 3–20 пунктов и не более 120 непустых строк;
- владелец явно просит выпустить.

`MINOR` меньше чем из 3 пунктов — предупреждение (мелкие функциональные релизы
не поощряются); 21–30 пунктов или 121–200 строк тоже дают WARN, а выпущенная
секция ограничена 30 пунктами и 200 непустыми строками — выше любого потолка
релиз делится. С момента среза `release/X.Y.Z` объём заморожен: входят только
блокирующие релиз фиксы; остальное остаётся в `## [Unreleased]`.

Правила changelog (Keep a Changelog 1.1.0): только категории `Added`,
`Changed`, `Deprecated`, `Removed`, `Fixed`, `Security` (RU: `Добавлено`,
`Изменено`, `Устарело`, `Удалено`, `Исправлено`, `Безопасность`); ровно один
заголовок категории на релиз; в каждой категории есть пункты; дублей
заголовков нет; нет заголовков `Docs`, `Internal`, `Chore`, `CI` или `Tests` и
пунктов внутренних маркеров (`Docs:`, `Internal:`, `CI:`, `Chore:`); каждый
пункт — одно заметное пользователю изменение; ломающие записи несут
`BREAKING CHANGE:` и указывают на заметку о миграции в
[upgrading.md](upgrading.md); наборы категорий EN и RU совпадают, число пунктов
расходится не больше чем на 1 (больше — предупреждение). Уже выпущенные секции
не переписываются — политика действует вперёд. Старая история остаётся как
есть (в 0.9.6 были заголовки `Docs`/`Internal`, в `PATCH` 0.9.7 — записи
`Added`); 0.9.7 заморожен. Валидатор читает только целевую секцию релиза, а
`release.sh` вызывает его только для нового релиза.

Pull request в `dev` добавляет запись под `## [Unreleased]` только для релизной
правки; иначе его тело говорит «no user-visible change». Записи копятся, пока
не выполнена готовность релиза и владелец не дал слово; тогда `release.sh`
гоняет эту проверку, проверку доков и ворота до тега.

## Как выходит релиз

Релиз выходит только по явному слову владельца; зелёные тесты — не разрешение,
и объём должен быть готов («Объём релиза»). Кто что делает:

1. Владелец даёт слово — когда объём готов или он просит выпустить релиз — и
   номер, выведенный из changelog.
2. `scripts/release.sh X.Y.Z` запускается с `master`: поднимает десять файлов
   (оба changelog, оба README, обе страницы установки, `deploy/README.md`,
   `deploy/docker-compose.yml`, `server.json`, `SECURITY.md`), гоняет
   `bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z` и
   `bash scripts/release-docs-check.sh vX.Y.Z`, коммитит `release: X.Y.Z` —
   больше в этом коммите ничего не меняется — и ставит аннотированный тег
   `vX.Y.Z` на него **до** ворот.
   `TestDocsVersionPins` читает версию релиза из `server.json`, поэтому ворота
   и проверки PR видят новые пины до пуша тега. Скрипт гоняет `bash scripts/gate.sh`,
   пушит только
   ветку, открывает PR в `master`, ждёт его проверки и мержит его; убедившись,
   что коммит тега есть в смерженном `master`, пушит тег в GitHub, затем
   `master` и тег в Gitea. `--dry-run` показывает план и планируемую команду
   проверки объёма (не выполняется) без создания тега и пуша.
3. Воркфлоу GitHub `release` собирает архивы и образы, сканирует их, записывает
   дайджесты образов в заметки релиза и `digests.txt`, аттестует ассеты релиза
   (SLSA build provenance), подписывает дайджесты `slim`/`full` в GHCR keyless
   через cosign и публикует страницу релиза. Заметки — раздел `CHANGELOG.md`
   для тега, вырезанный `scripts/release-notes.sh`. Job закрыт environment
   `release`: обязательный ревьюер одобряет запуск до сборки, подписи и любой
   публикации; preflight `release.sh` проверяет эту настройку и активный tag
   ruleset для `v*` (команды проверки и границы подписи — в
   [dev/release.md](dev/release.md)).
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
| Дефолтные образы compose `X.Y.Z` / `X.Y.Z-full` | `deploy/docker-compose.yml` | `release.sh` (`bump_version_pins`) | `scripts/tests/version-pins-test.sh` |
| `## [Unreleased]` → `## [X.Y.Z] - дата` | `CHANGELOG.md`, `CHANGELOG.ru.md` | `release.sh` | `release-notes.sh` читает раздел тега |
| Поддерживаемая ветка `X.Y.x` | `SECURITY.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |

Ручные поверхности — `release.sh` их не трогает:

| Поверхность | Где | Кто поднимает | Проверка |
| --- | --- | --- | --- |
| Разделы миграции под релиз | `docs/en/upgrading.md`, `docs/ru/upgrading.md` | автор, вручную | ревью |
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
Дайджест неизменяем, а compose по умолчанию берёт закреплённую пару тегов
релиза (`X.Y.Z`, `X.Y.Z-full`, переопределяется `MCPRIG_IMAGE` /
`MCPRIG_IMAGE_FULL`), а путь установки предлагает теги с задокументированным
override `@sha256` в [install.md](install.md) и `deploy/README.md`.

Ассеты релиза несут SLSA build provenance, а дайджесты `slim`/`full` в GHCR
подписаны keyless через cosign; образы в реестре Gitea, git-теги и зеркало
Docker Hub остаются без подписи (решения владельца, см.
[dev/release.md](dev/release.md)).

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
  RU-зеркале) только для заметного пользователю изменения, в одну из категорий
  Keep a Changelog: Added, Changed, Deprecated, Removed, Fixed или Security, от
  большего импакта к меньшему. `CHANGELOG.md` — единственный источник релизных
  заметок. Доки, тесты, CI, внутренний рефакторинг и тулинг записей не
  добавляют; их тело PR говорит «no user-visible change».
- Никогда не поднимай пины версии в PR. `server.json`, README и страницы
  установки принадлежат `release.sh`; `TestDocsVersionPins` сверяет страницы с
  `server.json`.
- Ломающее изменение до 1.0 едет в `MINOR`, говорит об этом в своём разделе
  changelog через `BREAKING CHANGE:` и несёт заметку о миграции в
  `upgrading.md`.
- `scripts/release-scope-check.sh` проверяет объём, поднятие и правила changelog в
  `release.sh` и в `scripts/gate.sh`.

## Проверки перед тегом

- `bash scripts/gate.sh` — `gofmt`, `go build`, `go vet`,
  `go test ./... -race -count=1 -p 1 -timeout 20m`, `scripts/docs-check.sh` и
  фикстурные тесты объёма релиза (`scripts/tests/release-scope-check-test.sh`).
  `release.sh` гоняет ровно это на коммите с тегом.
- `bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z` — ворота объёма
  релиза: набор категорий, поднятие из целевой секции, маркеры ломающих
  изменений, потолки пунктов и строк, паритет EN/RU. Код 0 — проход (WARN
  допустимы), 1 — нарушение политики, 2 — ошибка использования или парсинга.
  `release.sh` гоняет его перед `release-docs-check.sh`; `--dry-run` показывает
  его планируемую команду (не выполняется) без тега и пуша.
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
  scan-gate) на каждом PR и пуше в `master` или `dev`, а `make ci-image`
  использует его.
- Дополнительная ручная репетиция (`goreleaser` snapshot и прочее):
  [dev/release.md](dev/release.md), «Дополнительные проверки перед релизом».

## Бест-практики и что из них применимо к нам

Разделы выше описывают внедрённое. Этот раздел сверяет спецификацию с
опубликованными практиками. Всё в колонке «Внедрять» — предложение, а не
обязательство: ничего ниже не сделано, если страница выше уже не говорит, что
это внедрено. Колонка «сейчас» — проверенное текущее состояние.

| Практика | Что рекомендует источник | Как у нас сейчас (факт) | Пробел | Внедрять | Цена |
| --- | --- | --- | --- | --- | --- |
| SemVer 0.x ([пункт 4](https://semver.org/#spec-item-4)) | "Major version zero (0.y.z) is for initial development. Anything MAY change at any time." | Более строгое домашнее правило: ломающее = MINOR до 1.0, MAJOR после; changelog обязан сказать об этом и нести заметку о миграции (выше); поднятие выводится из changelog; остаёмся на 0.9.x, 0.10.0/1.0.0 — только по решению. | Проверяет `scripts/release-scope-check.sh`: маркер ломающих vs поднятие, 1.0.0 отклоняется из 0.9.7. | Сохранить строгое правило; контролируется проверкой объёма. | Ноль. |
| Единый источник, генерируемые пины ([GoReleaser](https://goreleaser.com/customization/templates/), [release-please](https://github.com/googleapis/release-please)) | Штамповать из одного источника; release-please автоматизирует поднятия и changelog, но "does not handle publication to package managers". | Тег — источник; goreleaser штампует бинарник. `bump_version_pins` перезаписывает семь файлов неякорными шаблонами `sed`, `CHANGELOG`-и и `SECURITY.md` отдельно (всего десять файлов); `TestDocsVersionPins` берёт версию из `server.json` и проверяет вхождение, `version-pins-test.sh` покрывает дефолты compose. | Сплошной sed может переписать постороннее вхождение; нет якорных шаблонов, ожидаемых чисел совпадений, генерируемого блока пинов. | Да, позже: якорные перезаписи по поверхностям + числа совпадений. Без release-please: история merge-коммитов, двуязычный ручной changelog, релиз под контролем человека. | Средняя: ~20 строк в `release.sh` + счётчики. |
| Неизменяемые теги, дайджесты ([Docker](https://docs.docker.com/build/building/best-practices/)) | Теги изменчивы; дайджест неизменяем. | GHCR несёт `X.Y.Z-slim`/`-full`, `latest`/`latest-full`, плоский `X.Y.Z`; реестр хоста — то же без плоского. Политика запрещает двигать опубликованный тег; реестр это не форсирует. Каждый релиз записывает дайджест `@sha256` каждого тега GHCR в заметки и `digests.txt`, а `release.sh` их печатает; compose по умолчанию берёт закреплённую пару тегов релиза. | Нет: дайджесты публикуются с каждым релизом, override `@sha256` задокументирован. | Готово: публиковать дайджест рядом с каждым тегом, документировать override `@sha256`. `latest` сохранить — его предлагает путь установки. | Малая: вывод отчёта + доки. |
| Провенанс, подписи, SBOM ([SLSA](https://slsa.dev/), [аттестации](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds), [cosign](https://github.com/sigstore/cosign), [CycloneDX](https://cyclonedx.org/)) | Провенанс SLSA L1/L2, аттестации артефактов, keyless-подписи, машиночитаемый SBOM. | Scan-gate Trivy и CycloneDX SBOM есть (`image-scan.sh` пишет, `release.yml` загружает). Ассеты релиза несут SLSA build provenance (`actions/attest-build-provenance` v4.2.2, пин по SHA); дайджесты `slim`/`full` в GHCR подписаны keyless через `cosign` v3.1.7 (`cosign-installer` v4.1.4, пин по SHA); `id-token: write` служит публикатору MCP Registry и Sigstore OIDC. Образы одноархитектурные linux/amd64 — без buildx, без platforms; архивы покрывают linux/darwin × amd64/arm64. Образы Gitea, git-теги и зеркало Docker Hub остаются без подписи. | Неподписанные образы Gitea, git-теги и зеркало Docker Hub; multi-arch отсутствует. | Подписи + провенанс сделаны для GitHub-релизов и GHCR; остальные границы — за владельцем. Multi-arch: нет — спроса на arm64-образы нет, архивы покрывают arm64, buildx+QEMU удваивает цену сборки. | Низкая для оставшихся решений владельца; высокая для multi-arch. |
| Пины по дайджесту в развёртывании ([Docker](https://docs.docker.com/build/building/best-practices/)) | Пин по дайджесту гарантирует тот же образ, но отказывает от автоматических фиксов. | Compose по умолчанию использует закреплённую пару тегов текущего релиза (`X.Y.Z`, `X.Y.Z-full`) и принимает `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL`; override `@sha256` задокументирован, а пины `deploy/README.md` поднимает `release.sh` и проверяет `release-docs-check.sh`. | Нет: дефолт — закреплённый тег релиза, не дайджест. | Готово: документировать `MCPRIG_IMAGE=…@sha256:…` и включить пин README в релизную проверку; пин по дайджесту не дефолт. | Только доки. |
| Дисциплина changelog ([Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)) | Added/Changed/Deprecated/Removed/Fixed/Security, Unreleased наверху, даты, ссылки на версии; fix→PATCH, feat→MINOR, breaking→MAJOR. | Оба changelog объявляют `Keep a Changelog 1.1.0, SemVer` в шапке, это проверяет `release-docs-check.sh`; доминируют Added/Changed/Fixed; Docs/Internal встречаются только в старых секциях; Deprecated/Removed/Security не используются; compare-ссылки актуальны (`Unreleased` → последний `vX.Y.Z...HEAD`, все релизные ссылки определены). Subjects в основном conventional, но доминируют merge-коммиты; конфига release-please нет; changelog goreleaser инертен — publish пропущен. | Deprecated/Removed/Security не используются; автоматизация воевала бы с двуязычным ручным changelog. | Готово: шапка и набор категорий проверяют `release-docs-check.sh` и `release-scope-check.sh`; Deprecated/Removed/Security — по случаю. Нет release-please. | Минуты на фиксы; высокая на автоматизацию. |
| Канал предрелизов ([SemVer пункт 9](https://semver.org/#spec-item-9)) | Идентификаторы `-rc.N`, приоритет ниже релиза. | `release.sh` и `release-docs-check.sh` принимают только `X.Y.Z`; `release-notes.sh` ждёт точный раздел; оба тег-воркфлоу триггерятся на любой `v*` и безоговорочно двигают `latest`/`--latest`. | rc-тег сегодня прошёл бы весь путь публикации и двинул `latest` — или упал бы на шаге заметок. | Позже, только если rc-канал нужен: трогает regex `release.sh`, оба check-скрипта, `release-notes.sh`, guards `latest` в обоих воркфлоу. | Средняя: 5 файлов. |
| Окно поддержки ([политика Go](https://go.dev/doc/devel/release)) | Правила SemVer нет; Go поддерживает релиз, пока не выйдут два более новых мажора. | `SECURITY.md` обещает фиксы только текущему минору (`X.Y.x`), проверяют `release-docs-check.sh` и `TestDocsVersionPins`. | У пользователя на прошлом миноре нет пути бэкпортов. | Сейчас без изменений; на 1.0 явно сказать «последний минор + предыдущий минор для security-фиксов». | Ноль сейчас. |
| Политика депрекации ([SemVer пункт 7](https://semver.org/#spec-item-7)) | Депрекация публичного API требует поднятия MINOR; у Keep a Changelog есть категория Deprecated. | Политики нет; только маркеры в коде и доках (написание `namesOnly` для `detail`, депрекации по протоколу) без названного релиза удаления. | Нет окна, нет обещания "deprecated in X, removed in Y". | Позже: один абзац — депрекация в MINOR, `### Deprecated`, удаление не раньше следующего MINOR. Достаточно для одного мейнтейнера. | Низкая. |
| Версия протокола ≠ версия продукта ([MCP](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning)) | Ревизии по дате `YYYY-MM-DD`, поднимаются только при обратно-несовместимых изменениях. | Провод `2026-07-28`, stdio-даунстрим запинен на `2025-11-25`; код не связывает ревизию с `main.version`; эта страница и `architecture.md` уже их разделяют. | По сути нет; `architecture.md` мог бы ссылаться на официальную страницу версионирования. | Без изменений. | Ноль. |

**Приоритет**

- Позже, если позволит объём (не повод для релиза сам по себе): якорные перезаписи пинов со счётчиками совпадений в `release.sh`; абзац о депрекации; rc-канал только если нужен. Ограниченные правки с реальной ценностью; rc требует guards в воркфлоу. Подписи и провенанс для GitHub-релизов и GHCR сделаны; оставшиеся границы (Gitea, git-теги, Docker Hub) — за владельцем.
- Позже: multi-arch образы; автоматизация release-please/Conventional Commits; пины по дайджесту как дефолт compose. Цена или конфликт с текущим замыслом.

## См. также

- [dev/release.md](dev/release.md) — процедура релиза, по шагам.
- [dev/maintenance.md](dev/maintenance.md) — политика поддержки, зависимости, инциденты и ведение доков.
- [install.md](install.md) — архивы, образы, юниты, каталог состояния.
- [cli.md](cli.md) — `--version` и флаги.
- [../../CONTRIBUTING.md](../../CONTRIBUTING.md) — правила участия в проекте.
- [architecture.md](architecture.md) — процессы, HTTP-транспорт, ревизии
  протокола.
