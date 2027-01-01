[← Docs index](../index.md)
[EN](../../en/dev/release.md) · RU

# Выпуск релиза

Что происходит по порядку, когда отправлен тег `vX.Y.Z`, и где ловушки. Что лежит
в архивах и как они ставятся — в [install.md](../install.md); здесь этих чисел
нет.

## Конвейер

Два репозитория, один сборщик. GitHub — источник истины для проверок и релизов;
Gitea держит зеркало кода и запускает ровно один воркфлоу, `images`, потому что
реестр хоста с GitHub недоступен.

1. `scripts/release.sh X.Y.Z` проходит процедуру целиком: режет ветку
   `release/X.Y.Z` от `master`, поднимает пины версии и оба changelog, гоняет
   `bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z` и
   `bash scripts/release-docs-check.sh vX.Y.Z`, коммитит `release: X.Y.Z` и
   ставит аннотированный тег `vX.Y.Z` на этот коммит **до** ворот.
   `TestDocsVersionPins` читает версию релиза из `server.json`, поэтому ворота
   и проверки PR видят новые пины до пуша тега. Затем идут `bash scripts/gate.sh`,
   пуш в GitHub
   только ветки, pull request в `master`, ожидание обязательных проверок и
   мерж. `master` защищён — `enforce_admins` включён, 11 обязательных
   контекстов — поэтому релиз едет веткой и pull request'ом, а не прямым
   пушем. Тег остаётся локальным до мержа: после fast-forward `master` скрипт
   проверяет, что помеченный коммит вошёл в смерженный `master`, и только
   тогда пушит `vX.Y.Z` в GitHub — это запускает release workflow. И только
   после этого `master` и тег уходят в Gitea, которая по тегу запускает
   `images`. Если проверки PR или мерж упали, ничего не опубликовано и тег
   остаётся локальным: чинить на `release/X.Y.Z`, перенести тег
   (`git tag -fa vX.Y.Z -m 'mcprig X.Y.Z'`), перегнать ворота и повторить.
   Если пуш тега упал после мержа, `master` уже смержен, а тег всё ещё локальный:
   повторить `git push gh vX.Y.Z` (затем зеркало в Gitea). Если release workflow
   упал после того, как тег дошёл до GitHub, чинить и перезапускать его либо
   удалить тег и релиз руками; автоматического отката нет.
   `scripts/release.sh X.Y.Z --dry-run` печатает тот же план, read-only
   предполётные проверки и планируемую команду проверки объёма (не
   выполняется) без создания тега и пуша; `--no-push` останавливается после
   ворот. Чеклист — ниже.
2. GitHub `ci` идёт на каждый пуш в `master` или `dev` и на каждый pull request: `gofmt`, `go mod tidy -diff`,
   `go vet`, `go build`, кросс-сборка под `darwin/arm64`, `darwin/amd64`,
   `linux/arm64` и `windows/amd64`, кросс-vet тестов под `darwin/arm64`,
   `darwin/amd64` и `windows/amd64` (`go vet ./...`), `go test ./... -race
   -count=1 -p 1 -timeout 20m` с покрытием в артефакте, джоба `macos` (`macos-latest`, набор с
   race) и джоба `windows` (`windows-latest`, сборка, vet и тесты без `-race` в
   первой итерации), `golangci-lint` (`.golangci.yml`: стандартные линтеры плюс
   `gosec`, `bodyclose`, `errorlint`, `gocritic`, `noctx`, `unparam`),
   `govulncheck`, `gitleaks` по всей истории, `scripts/docs-check.sh`,
   `node --check web/app.js`, job `acceptance` (`panel.cjs`, `gui-phase4.cjs`,
   матрица развёртывания), job `sandbox-e2e` (bubblewrap,
   `scripts/sandbox-e2e.sh`) и job `contract-e2e` (парольная панель и
   `scripts/contract-e2e.sh` с `E2E_AUTH=1`), а также job `docker` на каждом
   pull request и пуше в `master` или `dev`: `scripts/image-smoke.sh --scan` собирает цели
   `slim` и `full`, проверяет `serve --version`, `/healthz` панели и smoke `npx`
   для `full`, затем гоняет `scripts/image-scan.sh`, находка HIGH или CRITICAL с
   исправимой версией валит прогон. `make ci-image` локально использует тот же
   smoke-скрипт.
3. GitHub `codeql` сканирует Go и JavaScript панели на пуш в `master`, каждый pull request и раз в неделю;
   `.github/codeql/codeql-config.yml` держит вне сканирования сгенерированные
   страницы (`docs/diagrams/`) и макеты интерфейса (`design/ui/`) — это вывод,
   а не код; `dependency-review` валит pull request, который добавляет зависимость с
   уязвимостью высокой важности.
4. GitHub `release` идёт по тегу. `ci` на теги не висит, поэтому проверки
   повторяет сам релизный воркфлоу — `go vet ./...` и
   `go test ./... -race -count=1 -p 1 -timeout 20m` — и только потом
   публикует. Затем
   `goreleaser release --clean --skip=publish` собирает четыре платформы и
   `checksums.txt` и сам ничего не публикует (архивы остаются linux и darwin на
   amd64 и arm64; Windows собирается из исходников и тестируется в CI, архива в
   этой фазе нет), `gh release` создаёт страницу (или
   догружает в неё файлы) и принудительно ставит `--draft=false --latest`, а
   `docker build` собирает `<version>-slim` и `<version>-full` локально.
   Затем `scripts/image-scan.sh` сканирует оба образа и кладёт их CycloneDX SBOM
   в `dist/`; только после зелёного скана `docker push` отправляет
   `<version>-slim`, `<version>-full`, `latest`, `latest-full` и плоский
   `<version>` (тегуется из `slim`, образ, который называет `server.json`) в
   `ghcr.io/akrhin/mcprig`. Тот же воркфлоу зеркалирует пять тегов, включая
   плоский `<version>`, в Docker Hub (`docker.io/akrhin/mcprig`) при заданном
   `DOCKERHUB_TOKEN` — сбой зеркала не роняет релиз — и после пуша в GHCR
   публикует `server.json` в официальный реестр MCP: у джобы `release` есть
   `id-token: write`, она ставит закреплённый publisher
   (`go install github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21`,
   бинарник `publisher` в `$(go env GOPATH)/bin`) и запускает
   `publisher login github-oidc`, `publisher validate` и
   `publisher publish`. Полное описание репозитория Docker Hub ведётся на
   самом Docker Hub (воркфлоу обновляет только теги) и должно повторять
   `README.md`. Тот же воркфлоу записывает дайджест `@sha256` всех
   пяти тегов в `dist/digests.txt`, дописывает раздел "Container image digests"
   в заметки релиза, а `gh release upload` прикладывает `digests.txt` и SBOM
   рядом с архивами. До любой публикации job аттестует ассеты релиза и
   подписывает дайджесты `slim`/`full` в GHCR keyless-подписью (см. ниже).
   Руками ничего не публикуется. Опубликованный релиз неизменяем:
   повторный прогон читает `.immutable` и пропускает загрузку ассетов, а не
   падает на ней.
5. Gitea `images` идёт по тому же тегу — и только по тегу, ручного запуска у него
   нет — и делает одно: собирает `slim` и `full`, прогоняет тот же scan-gate и
   только потом пушит их в реестр хоста из `secrets.REGISTRY`. Раннер GitHub
   туда не может — `docker login` к этому
   реестру отвечает `403` — поэтому образы для хоста приходят из Gitea, и релиз их
   не ждёт. Без секретов реестра или без docker-сокета в job-контейнере раннера
   воркфлоу пишет об этом и выходит с `0`: зелёный прогон `images` сам по себе не
   доказывает, что образы отправлены.
6. Примечания к релизу — раздел `CHANGELOG.md` версии тега, его вырезает
   `scripts/release-notes.sh`; скрипт ищет точный раздел `## [tag]`, а суффикс
   сборки вроде `-improved` не поддерживается.

Что держит в безопасности сам конвейер: каждый экшен прибит к SHA коммита с
версией в комментарии, `permissions` — `contents: read`, если джобе не нужно
больше, `persist-credentials: false` не оставляет токен checkout в `.git/config`,
pull request никогда не получает секреты репозитория, а сканеры ставят свои
инструменты (`gitleaks`, `govulncheck`), а не сторонние экшены. Публичные
репозитории на стандартных раннерах не тарифицируются, поэтому проверки не
урезаны ради экономии.

GitHub гейтит мерж в `master` обязательными проверками, `acceptance` в их
числе, поэтому красная приёмка мерж блокирует; `dependency-review` в
обязательные не входит.
Branch protection Gitea не проверен (API отвечает 403); по конфигу мержи там не
гейтятся, и Gitea по тегу запускает только `images`. Релиз можно выпустить и
руками: `gh workflow run release.yml -f tag=vX.Y.Z` (запускать с `master`).
Job `release` привязан к GitHub environment `release`: обязательный ревьюер
должен одобрить запуск до сборки, подписи и любой публикации. Пуш тега `v*` и
`workflow_dispatch` с `master` проходят политики развёртывания; прочие refs
отклоняются. Одобрение — Actions → запуск → Review deployments или через
`GET/POST /repos/akrhin/mcprig/actions/runs/<run_id>/pending_deployments`.

## Аттестации, подписи и release-gate

Каждый экшен воркфлоу прибит к полному SHA коммита. GitHub-релиз покрывают два
keyless-механизма; долговременный ключ не использует ни один из них:

- **Ассеты релиза** получают SLSA build provenance через
  `actions/attest-build-provenance@v4.2.2` (пин по SHA) для `dist/*.tar.gz`,
  `dist/checksums.txt`, `dist/*.cyclonedx.json` и `dist/digests.txt`.
  Аттестации хранятся в API GitHub, не в ассетах релиза и не в OCI-реестре. У
  job есть `attestations: write` и `id-token: write` (последний также служит
  публикатору MCP Registry).
- **Образы GHCR** `slim` и `full` подписываются keyless-подписью `cosign`
  v3.1.7 (`sigstore/cosign-installer` v4.1.4, пин по SHA) по неизменяемому
  дайджесту из `dist/digests.txt`; `:X.Y.Z-slim`, `:X.Y.Z-full`, `:latest`,
  `:latest-full` и плоский `:X.Y.Z` указывают на те же два дайджеста, поэтому
  одна подпись покрывает теги. `cosign sign --yes IMAGE@digest` использует
  GitHub OIDC; `--key` не используется.

Оба шага fail-fast и идут после пуша в GHCR (дайджест уже известен) и до
зеркала Docker Hub, публикации в реестр MCP и страницы релиза GitHub: сбой
аттестации или подписи валит job, поэтому страница релиза и запись в реестре
не публикуются (образы уже лежат в GHCR). При `images_only=true` аттестация
ассетов пропускается, а подпись образов выполняется.

Job `release` привязан к GitHub environment `release` с обязательным ревьюером
(`akrhin`), `can_admins_bypass=false` и политиками развёртывания для ветки
`master` и тега `v*`. Ревьюер должен одобрить запуск до первого шага сборки,
подписи или публикации; пуш тега `v*` и `workflow_dispatch` с `master` проходят
политики, прочие refs отклоняются. Одобрение — Actions → запуск → Review
deployments или через
`GET/POST /repos/akrhin/mcprig/actions/runs/<run_id>/pending_deployments`
(`GET` отдаёт id окружения; `POST` с
`{"environment_ids":[…],"state":"approved"}`). Preflight `scripts/release.sh`
проверяет это через GitHub API (только чтение): environment `release`
существует с хотя бы одним обязательным ревьюером, `can_admins_bypass`
выключен, политики развёртывания допускают ветку `master` и тег `v*`, а
активный tag ruleset покрывает `refs/tags/v*` (создание, изменение и удаление).
В `--dry-run` расхождения — предупреждения и код возврата 0; боевой прогон
останавливается до создания ветки, тега и пушей.

Проверка релиза после публикации:

```bash
# ассеты релиза (провенанс лежит в API GitHub)
gh attestation verify dist/checksums.txt --repo akrhin/mcprig \
  --signer-workflow akrhin/mcprig/.github/workflows/release.yml
# строгая привязка к тегу:
gh attestation verify dist/checksums.txt --repo akrhin/mcprig \
  --cert-identity 'https://github.com/akrhin/mcprig/.github/workflows/release.yml@refs/tags/vX.Y.Z'

# дайджест GHCR (keyless cosign; identity пуша тега)
cosign verify ghcr.io/akrhin/mcprig:X.Y.Z-slim@sha256:<digest> \
  --certificate-identity 'https://github.com/akrhin/mcprig/.github/workflows/release.yml@refs/tags/vX.Y.Z' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
# identity workflow_dispatch несёт ref запуска, например refs/heads/master:
cosign verify ghcr.io/akrhin/mcprig:X.Y.Z-slim@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/akrhin/mcprig/\.github/workflows/release\.yml@refs/(tags/v[^/]+|heads/.+)$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`gh attestation verify oci://ghcr.io/akrhin/mcprig:<tag>` не применим:
провенанс в OCI-реестр не пушится (`push-to-registry` выключен; доверие GHCR
даёт подпись cosign). Ruleset `protect release tags` (`target=tag`,
`refs/tags/v*`, active, создание/изменение/удаление) уже существовал;
environment и preflight закрывают release-gate.

Остатки у владельца (не имитируются): образы в реестре Gitea
(`.gitea/workflows/images.yml`) без keyless-подписи и аттестации (нужен ключ
или решение по OIDC); git-теги аннотированные, но не подписаны GPG/SSH (нужен
ключ и политика); зеркало Docker Hub не подписано (отдельное решение); пакеты
`apk` в `Dockerfile` не запинены по версии (граница — дайджест базового
образа); branch/tag protection в Gitea не проверен (API отвечает 403) и не
настроен; ruleset `protect release tags` по-прежнему допускает обход роли
администратора (возможное отдельное ужесточение).

## Чеклист релиза

`scripts/release.sh X.Y.Z` — это чеклист, выполняемый по порядку; он
неинтерактивен, допускает необязательную ведущую `v` и отказывается работать с
уже существующим тегом. `--dry-run` показывает планируемую команду проверки
объёма (не выполняется) без создания тега и пуша.

```bash
scripts/release.sh 0.9.4 --dry-run   # read-only план и предполётные проверки, exit 0
scripts/release.sh 0.9.4             # вся процедура
scripts/release.sh 0.9.4 --no-push   # локальные шаги до ворот включительно
```

Восемь шагов скрипта:

1. **Предполётные проверки.** `HEAD` на `master`, чистое рабочее дерево,
   локальный `master` равен `git ls-remote gh refs/heads/master`, тег `vX.Y.Z`
   отсутствует локально и на GitHub, `master` защищён: `enforce_admins` включён
   и есть хотя бы одна обязательная проверка (скрипт печатает их число). Он же
   через GitHub API (только чтение) проверяет release-gate: environment
   `release` существует с хотя бы одним обязательным ревьюером,
   `can_admins_bypass` выключен, политики развёртывания допускают ветку
   `master` и тег `v*`, а активный tag ruleset покрывает `refs/tags/v*`
   (создание, изменение и удаление). В `--dry-run` расхождения —
   предупреждения и код возврата 0; боевой прогон останавливается до создания
   ветки, тега и пушей. Любое расхождение останавливает прогон.
2. **Ветка.** `git switch -c release/X.Y.Z` от `master`.
3. **Подъём версии.** Старая версия берётся из
   `git describe --tags --abbrev=0`. `## [X.Y.Z] - YYYY-MM-DD` встаёт под
   `## [Unreleased]` в `CHANGELOG.md` и `CHANGELOG.ru.md`, а блок ссылок внизу
   обновляется: `[Unreleased]` ведёт на `compare/vX.Y.Z...HEAD`, `[X.Y.Z]`
   добавляется как `compare/vPREV...vX.Y.Z` (повторный запуск ничего не
   дублирует); старая версия заменяется в `README.md`, `README.ru.md`,
   `docs/en/install.md`, `docs/ru/install.md`, `deploy/README.md`,
   `deploy/docker-compose.yml` и `server.json`; `SECURITY.md` переходит на
   `X.Y.x`.
4. **Проверка объёма и документации.** `bash scripts/release-scope-check.sh
   --prev-tag vPREV vX.Y.Z` проверяет целевую секцию changelog: набор
   категорий, поднятие из её содержимого, маркеры `BREAKING CHANGE:`, потолки
   пунктов и строк и паритет EN/RU; затем `bash scripts/release-docs-check.sh
   vX.Y.Z` проверяет пины версии (README, страницы установки,
   `deploy/README.md`, `server.json`), строку `Keep a Changelog 1.1.0, SemVer` в
   обоих changelog и имена архивов с `.goreleaser.yaml` и `SECURITY.md`. Провал
   останавливает прогон до коммита и тега.
5. **Коммит и тег.** Десять файлов коммитятся как `release: X.Y.Z` (без `v` в
   сообщении), аннотированный тег `vX.Y.Z` ставится на этот коммит, а не на
   результат мержа.
6. **Ворота.** `bash scripts/gate.sh` (без `--full`) на помеченном коммите.
   Красные ворота останавливают прогон до любого пуша; тег остаётся локальным.
7. **Публикация.** Пуш в GitHub только `release/X.Y.Z`, pull request в
   `master`, ожидание обязательных проверок и мерж; затем fetch,
   fast-forward `master`, проверка, что помеченный коммит вошёл в смерженный
   `master`, и пуш `vX.Y.Z` в GitHub; только после этого `master` и тег уходят
   в Gitea. Если проверки или мерж упали, тег остаётся локальным: чинить на
   `release/X.Y.Z`, перенести тег (`git tag -fa vX.Y.Z -m 'mcprig X.Y.Z'`),
   перегнать ворота и повторить. Если пуш тега упал после мержа, `master`
   смержен, а тег локальный: повторить `git push gh vX.Y.Z` (затем зеркало в
   Gitea). Если release workflow упал после того, как тег дошёл до GitHub,
   чинить и перезапускать его либо удалить тег и релиз руками;
   автоматического отката нет.
8. **Отчёт.** Ожидание `gh release view vX.Y.Z`, URL релиза и имена ассетов
   (включая `digests.txt`), ожидаемые теги GHCR — включая плоский `X.Y.Z` — с
   их дайджестами `@sha256` и, best effort, прогон `images` в Gitea. Падение
   отчёта релиз не валит.

## Что входит в релиз

Входит только заметное пользователю изменение: новый или изменённый публичный
контракт, ключ конфигурации, флаг CLI, поверхность панели, поведение
мета-инструмента или оператора, исправление ошибки либо наблюдаемый
security/perf-фикс. Доки, тесты, CI, внутренний рефакторинг, тулинг и правки
зависимостей в changelog не идут и релиза не форсируют. Исправленные и
принятые дефекты P0 и P1 — релизные; P2 остаётся в бэклоге до следующего
релиза.

Релиз выходит, когда в `## [Unreleased]` есть релизная запись и выполнено одно
из: security- или критический P0–P1 фикс (одного пункта `PATCH` достаточно);
одна связная тема из 3–20 пунктов и не более 120 непустых строк; либо владелец
явно просит выпустить. Жёсткий потолок: 30 пунктов или 200 непустых строк в
выпущенной секции — выше него релиз делится. С момента среза `release/X.Y.Z`
объём заморожен: входят только блокирующие релиз фиксы; остальное остаётся в
Unreleased. Старые секции не переписываются: опубликованные секции заморожены,
политика действует вперёд. Поднятие версии и правила changelog:
[versioning.md](../versioning.md).

## Scan-gate образов

Одна команда гоняет ворота везде — `bash scripts/image-scan.sh <image>...` —
Trivy 0.69.3 в контейнере `aquasec/trivy:0.69.3` с `image --scanners vuln
--severity HIGH,CRITICAL --ignore-unfixed --exit-code 1`. Образ отдаётся Trivy
файлом (`docker save` в заранее созданный контейнер и `docker cp`), а не через
docker-сокет: сокет не смонтирован в контейнер Trivy, а путь внутри
job-контейнера Gitea на хосте не существует. Находка HIGH или CRITICAL с
исправимой версией валит шаг: `ci` блокирует pull request, а `release` и
Gitea `images` останавливаются до
`docker login` — уязвимый образ не попадает в реестр.

В `.trivyignore` ровно один класс исключений: 20 HIGH в `tar` 7.5.22, который
npm кладёт в бандл внутри `node:24-alpine`. Upstream 8.0.x уже существует, но
npm 11.21.x несёт 7.5.22: обновление — после релиза npm. У каждой записи
стоит `exp:2027-03-01`: после этой даты Trivy снова её показывает, ворота
падают, и исключение приходится пересмотреть.
CRITICAL не игнорируется никогда.

`.github/workflows/image-scan.yml` каждую неделю пересобирает обе цели из
`master` и гоняет те же ворота без пуша: CVE появляются в базовом образе и
npm-бандле без коммита в репозиторий, и PR-сборка их не увидит. Красный
недельный прогон — сигнал.

Собственный скан Docker Hub у опубликованных тегов даёт другую, бо́льшую
цифру: он ругается на бандл pip, хотя Python в образе уже не доверяет
скомпрометированному сертификату (`CVE-2026-115557`), и переносит CVE пакета
на образ, где нужного бинарника нет (`sqlite3` CLI, `httpd` из busybox OpenRC).
Такую строку стоит брать как зацепку, а не как приговор: сверить установленную
версию с secdb Alpine и проверить, есть ли бинарник в образе.

Когда ворота упали:

- Пакет из базового образа: сначала пересобрать — `apk upgrade` в обоих
  runtime-слоях уже забирает исправления ветки. Если не хватило, перевести базу
  на актуальные `alpine:3.25` или `node:24-alpine`.
- Зависимость внутри npm- или Python-бандла: обновить тег базы; пакета `apk`,
  который можно поднять, там нет.
- Upstream-фикса нет: добавить CVE в `.trivyignore` с комментарием, что её
  несёт, и короткой датой `exp:`. CRITICAL туда не добавлять никогда и не
  понижать важность и не убирать `--ignore-unfixed` ради зелёного прогона.

## Дополнительные проверки перед релизом

Помимо `scripts/gate.sh`, релиз можно прогнать руками:

```bash
gofmt -l .                              # пусто
go build ./... && go vet ./...
go test ./... -race -count=1 -p 1 -timeout 20m # -p 1: manager и e2e делят тестовые порты 9200-9299
scripts/sandbox-e2e.sh                  # 15/15
goreleaser check
goreleaser release --snapshot --clean   # собрать архивы, ничего не публикуя
```

`goreleaser` на хосте разработки не установлен — настоящую сборку делает CI.

## Приёмка до релиза

Релиз принимается на хосте до тега, а не после. Владелец запускает её, когда
`dev` готов по функциям:

1. **Кандидат из `dev`.** Ветка от `gh/dev`, затем `go build ./...` и
   `bash scripts/gate.sh --full` (песочница, приёмка панели/GUI, contract-e2e,
   модели развёртывания, сборка и smoke образов). Команда, код возврата и лог
   фиксируются.
2. **Установка поверх текущего релиза.** Бинарник, реестр, `env`/`seed.json`
   панели и systemd-юнит сохраняются в
   `$MCPRIG_DATA_DIR/backups/<время>-accept-<версия>/`. Кандидат собирается с
   `-X main.version=<версия>-pre.<sha>`, ставится под временным именем,
   `mv -f` поверх `~/.local/bin/mcprig`, затем
   `systemctl --user restart mcprig.service`. Ничего не удаляется.
3. **Приёмка на установленной сборке.** `mcprig --version`, `mcprig doctor`
   (`итог: 0 проблем`), `/healthz` панели и каждого набора, один стоп и старт
   каждого autostart-набора, `list_servers`, `list_commands` и `search_tools`
   по Streamable HTTP с ключом набора, список переменных без значений и
   журнал службы без новых `ERROR`/`WARN` и без
   `закрытие менеджера … signal: killed`.
4. **Панель.** Headless-браузер обходит Обзор, Наборы, Обзор набора, Серверы,
   Инструменты, Поиск, Скиллы, Вызовы, Ключи, Журнал, Все серверы,
   Переменные и Статистику в EN и RU, темах dark и w98, ширинах 375, 768 и
   1280: без ошибок консоли, без 404 ассета и без горизонтального
   переполнения. Демонстрационный GIF переснимается
   `design/ui/capture-demo.cjs`.
5. **Ledger.** У каждой находки есть важность, `file:line`, воспроизведение и
   предложение. Блокер чинится в той же ветке с тестом, и затронутые ворота
   перегоняются.
6. **Передача.** Только после этого промт приёмки уходит Гермесу. Проваленный
   обход чинится до тега, а не после. Отчёт прогона лежит в
   `docs/history/audits/`.

## Строка версии

Версию несёт `-X main.version`; обычный `go build` печатает `dev`. Для образов
передаётся `--build-arg VERSION=0.6.3` — **без** ведущей `v`: значение, которое
начинается с `v`, отвергается и сборка падает.

## Установка после релиза

Бинарник берётся из релиза на GitHub, а не собирается локально: обычный
`go build` печатает `dev`, потому что версию штампует `-X main.version` только
релизная сборка; локальная сборка — для предполётных проверок и больше ни для
чего.

```bash
ver=X.Y.Z
gh release download "v$ver" --pattern "mcprig_${ver}_linux_amd64.tar.gz" --pattern checksums.txt
grep 'linux_amd64' checksums.txt | sha256sum -c -
tar -xzf "mcprig_${ver}_linux_amd64.tar.gz"
./mcprig --version                      # версия релиза, не dev
go version -m ./mcprig                  # модуль и тулчейн сборки
install -m 755 mcprig ~/.local/bin/.mcprig.new
mv -f ~/.local/bin/.mcprig.new ~/.local/bin/mcprig
systemctl --user restart mcprig.service
mcprig doctor
```

Копирование поверх работающего бинарника даёт `ETXTBSY`; установка под другим
именем с последующим `mv` — нет. Дальше `mcprig doctor` должен закончиться
строкой `итог: 0 проблем`, а каждый набор — ответить своей версией.

## См. также

- [versioning.md](../versioning.md) — что считается версией продукта, карта поверхностей и правила для PR.
- [development.md](development.md) — сборка, тесты, живой стенд.
- [maintenance.md](maintenance.md) — владение, поддержка, зависимости и жизнь после релиза.
- [install.md](../install.md) — состав архивов, юниты, образы, каталог состояния.
- [troubleshooting.md](../troubleshooting.md) — набор, который не поднялся после перезапуска.
