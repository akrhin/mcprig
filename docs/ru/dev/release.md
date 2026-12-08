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

1. Тег `vX.Y.Z` на `master`, пуш сначала в GitHub, потом в Gitea. Перед тегом
   обязан пройти `bash scripts/release-docs-check.sh vX.Y.Z`: он сверяет пины
   версии, описание обеих сборок в `install.md`, имена архивов с
   `.goreleaser.yaml` и `SECURITY.md`.
2. GitHub `ci` идёт на каждый пуш и pull request: `gofmt`, `go mod tidy -diff`,
   `go vet`, `go build`, кросс-сборка под `darwin/arm64`, `darwin/amd64` и
   `linux/arm64`, `go test ./... -race -count=1 -p 1` с покрытием в артефакте,
   `golangci-lint` (`.golangci.yml`: стандартные линтеры плюс `gosec`,
   `bodyclose`, `errorlint`, `gocritic`, `noctx`, `unparam`), `govulncheck`,
   `gitleaks` по всей истории, `scripts/docs-check.sh`, `node --check web/app.js`.
   `docker build` обеих целей образа идёт только на pull request и только когда
   изменились `Dockerfile`, `.dockerignore`, `.trivyignore`,
   `scripts/image-scan.sh`, `go.mod`/`go.sum` или `docker/` — по тегу образы
   собираются всё равно, и пуш в `master` эту работу не повторяет. Собранные
   образы затем проходит `scripts/image-scan.sh`: находка HIGH или CRITICAL с
   исправимой версией валит pull request.
3. GitHub `codeql` сканирует Go и JavaScript панели на каждый пуш и раз в неделю;
   `.github/codeql/codeql-config.yml` держит вне сканирования сгенерированные
   страницы (`docs/diagrams/`) и макеты интерфейса (`design/ui/`) — это вывод,
   а не код; `dependency-review` валит pull request, который добавляет зависимость с
   уязвимостью высокой важности.
4. GitHub `release` идёт по тегу. `ci` на теги не висит, поэтому проверки
   повторяет сам релизный воркфлоу — `go vet ./...` и
   `go test ./... -race -count=1 -p 1` — и только потом публикует. Затем
   `goreleaser release --clean --skip=publish` собирает четыре платформы и
   `checksums.txt` и сам ничего не публикует, `gh release` создаёт страницу (или
   догружает в неё файлы) и принудительно ставит `--draft=false --latest`, а
   `docker build` собирает `<version>-slim` и `<version>-full` локально.
   Затем `scripts/image-scan.sh` сканирует оба образа и кладёт их CycloneDX SBOM
   в `dist/`; только после зелёного скана `docker push` отправляет
   `<version>-slim`, `<version>-full`, `latest` и `latest-full` в
   `ghcr.io/akrhin/mcprig`, а `gh release upload` прикладывает SBOM рядом с
   архивами. Руками ничего не публикуется. Опубликованный релиз неизменяем:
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
   `scripts/release-notes.sh`; тег сборки вроде `v0.7.0-improved` читает общий
   раздел `## [0.7.0]`.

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
руками: `gh workflow run release.yml -f tag=vX.Y.Z`.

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
  на актуальные `alpine:3.24` или `node:24-alpine`.
- Зависимость внутри npm- или Python-бандла: обновить тег базы; пакета `apk`,
  который можно поднять, там нет.
- Upstream-фикса нет: добавить CVE в `.trivyignore` с комментарием, что её
  несёт, и короткой датой `exp:`. CRITICAL туда не добавлять никогда и не
  понижать важность и не убирать `--ignore-unfixed` ради зелёного прогона.

## Перед тегом

```bash
gofmt -l .                              # пусто
go build ./... && go vet ./...
go test ./... -race -count=1 -p 1       # -p 1: manager и e2e делят тестовые порты 9200-9299
scripts/sandbox-e2e.sh                  # 14/14
goreleaser check
goreleaser release --snapshot --clean   # собрать архивы, ничего не публикуя
```

`goreleaser` на хосте разработки не установлен — настоящую сборку делает CI.

## Строка версии

Версию несёт `-X main.version`; обычный `go build` печатает `dev`. Для образов
передаётся `--build-arg VERSION=0.6.3` — **без** ведущей `v`: значение, которое
начинается с `v`, отвергается и сборка падает.

## Поставить релиз на хост

```bash
tar -xzf mcprig_<version>_linux_amd64.tar.gz
grep 'linux_amd64' checksums.txt | sha256sum -c -
install -m 755 mcprig ~/.local/bin/.mcprig.new
mv -f ~/.local/bin/.mcprig.new ~/.local/bin/mcprig
systemctl --user restart mcprig.service
```

Копирование поверх работающего бинарника даёт `ETXTBSY`; установка под другим
именем с последующим `mv` — нет. Дальше `mcprig doctor` должен закончиться
строкой `итог: 0 проблем`, а каждый набор — ответить своей версией.

## См. также

- [development.md](development.md) — сборка, тесты, живой стенд.
- [install.md](../install.md) — состав архивов, юниты, образы, каталог состояния.
- [troubleshooting.md](../troubleshooting.md) — набор, который не поднялся после перезапуска.
