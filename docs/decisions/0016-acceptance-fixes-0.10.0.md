# 0016 — Исправления приёмки Гермеса 0.10.0

- **Дата:** 2026-12-23
- **Статус:** ветка `fix/accept-backend` от `dev` `d332763` → `dev` (backend,
  security, infra, docs, CHANGELOG); UI-исправления идут параллельной веткой
  `fix/accept-ui` → `dev`. **0.10.0 не выпущен** — версия не поднималась,
  тега и релиза нет; выпуск — после слияния веток и явного слова владельца.
- **Провенанс:** находки и вердикт приёмки, выбор объёма 0.10.0 и решения
  владельца — `human-set`; исправления, тесты, скрипты и снятые evidence —
  `fixed-by-test`; формулировки HDAE — `joint`/`agent-proposed`.
- **Приёмка Гермеса (2026-12-23):** PASS, 0 блокеров, 2 MAJOR / 16 MINOR /
  6 NIT. Отчёт — внешний артефакт приёмки, в репозиторий не входит.
- **База:** `dev` — `d332763` (merge PR #143, 2026-12-22T22:22:37Z, CI
  16/16 pass), `master` — `7a58e89` (merge PR #144, 2026-12-22T22:54:58Z).
  Предыдущий релиз — `v0.9.7` (`34869cf`).

## Что сделано

### Backend и security (`fix/accept-backend`)

- **MAJOR1 — маскировка метаданных апстрима.** Общий пакет
  `internal/redact`; `internal/mcpserver` чистит метаданные на
  `list_commands`, `describe_commands`, `search_tools`, `list_resources`,
  `list_prompts`, `list_servers` и вложенных записях: имена, описания, URI,
  MIME-типы, метаданные и значения/умолчания JSON Schema заменяются на
  `***`, ключи и корректная форма JSON Schema сохраняются.
- **MINOR1 — browse-просмотрщик панели.** `internal/manager/browse.go`
  использует общий `internal/redact` для всех типов MCP `Content`, а также
  `ResourceContents` (URI, MIME-тип, текст, метаданные; blob не меняется).
- **MINOR3 — обход лимита proxy-secret через loopback XFF.**
  `internal/manager/auth.go`: для `proxyLimitKey` заголовок
  `X-Forwarded-For` принимается только при сокетном пире, явно
  перечисленном в `MCPRIG_TRUSTED_PROXIES`; один loopback не доверяется —
  заголовок игнорируется, неудачи делят сокетную корзину. Лимит входа,
  `clientIP` и `trustsProxy` сохраняют прежнюю семантику loopback-or-trusted.
- **MINOR4 — симлинки в HTTP-выдаче tool-out.**
  `internal/httplisten/httplisten.go`: `toolOutHandler` читает `.owner` и
  тело только через `toolout.TrustedDir` + `os.OpenRoot`/`Lstat`, отвергая
  симлинки и не-обычные файлы (`404`); истёкшая выгрузка по-прежнему `410`.
- **MINOR8 — OAuth `authorize` раскрывает ссылки на секреты.**
  `internal/manager/oauth.go`: `authorize` прогоняет `expandServer` до
  `authorizeConnect`, поэтому `${VAR}`/`{file:...}` разворачиваются.
- **MINOR9 — хвост статистики без загрузки окна в память.**
  `internal/stats/history.go`: `TailFromDir` читает сырые сегменты от новых к
  старым, ограничивает выборку min-heap по `limit`, а `fileCache` ограничен
  64 MiB.
- **MINOR10 — медленное тело запроса.** Введены дедлайны чтения тела: 5 с
  для API панели и 10 с для слушателя набора, без обрыва SSE и долгих
  вызовов MCP (`internal/manager/api.go`, `internal/httplisten/httplisten.go`).
- **NIT3 — callback URL OAuth.** `internal/manager/oauth.go`: IPv6-литерал
  заключается в скобки, wildcard (`0.0.0.0`, `::`) заменяется LAN IPv4,
  loopback (`127.0.0.1`, `::1`, `localhost`) остаётся loopback,
  `MCPRIG_PUBLIC_URL` приоритетнее.

### Скрипты, документация и CHANGELOG

- **MINOR5 — живой стенд.** `scripts/dev-real-set.sh`: свободные порты
  9300–9339 (панель) и 9340–9379 (набор), `mktemp -d` с каталогом
  `mcprig-dev-real.XXXXXX` и указателем в state, запрет прод-портов
  9088/9101/9102, проверка PID через `/proc/$pid/exe` перед `stop`; добавлен
  `scripts/tests/dev-real-set-test.sh` (в `gate.sh` пока не включён).
- **MINOR6 — SSH-remote в `scripts/release.sh`.** `slug_from_remote`
  разбирает scp-синтаксис `git@host:owner/repo.git`.
- **MINOR7 — тег релиза после мержа.** `scripts/release.sh` пушит только
  ветку, открывает и мержит PR, проверяет, что коммит тега есть в
  смерженном `master`, и лишь затем пушит тег в GitHub и `master` с тегом в
  Gitea.
- **MINOR2 — правило PR для `master`.** Настройка GitHub включена:
  `required_pull_request_reviews` с `required_approving_review_count: 0`,
  `enforce_admins: true` (проверено `gh api` 2026-12-23). Реальный снимок
  доступа — `human-set`, настройка не воспроизводится кодом.
- **MINOR16 — герметичность ворот по `TMPDIR`.** `scripts/sandbox-e2e.sh`
  использует каталог в `/tmp` (или иной безопасный корень) вместо
  наследуемого `$HOME`-временного каталога, поэтому `$HOME` не протекает в
  bwrap; `scripts/acceptance/deploy-matrix.sh` чистит `SC2034`.
- **NIT1 — закреплённые образы compose.** `deploy/docker-compose.yml` по
  умолчанию берёт `ghcr.io/akrhin/mcprig:0.9.7` и `:0.9.7-full`
  (`MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` переопределяют); пины обновляет
  `scripts/release.sh`, проверяет `scripts/tests/version-pins-test.sh`.
- **NIT2 — временные файлы `scripts/docs-check.sh`** убираются `trap` при
  аварийном выходе.
- **MINOR13/MINOR14/NIT5 и документация приёмки:** `docs/CURRENT-GOAL.md`
  приведён к фактам после мержа #143/#144; `0015`/`C15` помечены как снимок
  до мержа с датированной поправкой; `CHANGELOG.ru.md` восстановил условие
  про игнорирование XFF недоверенного пира; EN/RU синхронизированы
  (`panel.md`, `cli.md`, `meta-tools.md`, `dev/development.md`,
  `install.md`, `versioning.md`, `deploy/README.md`,
  `docs/dev-real-servers.md`): 44 px, лимитер, callback URL, маскировка
  метаданных и browse, tool-out, дедлайны тел, статистика, compose-пины,
  новые порты/каталог стенда. `[Unreleased]` — 20 пунктов, 120 непустых
  строк в EN и 119 в RU; симуляция
  `release-scope-check.sh --prev-tag v0.9.7 0.10.0` — PASS MINOR.
- **Вне этой ветки:** UI-находки **MAJOR2** (контраст отозванного ключа),
  **MINOR11** (axe/контраст в воротах), **MINOR12** (реальный fallback
  копирования), **MINOR15** (поведенческие проверки) закрывает параллельная
  ветка `fix/accept-ui` (PR #145, head `b4d078d`): `gui-phase4.cjs` — 25
  проверок, axe-core 4.14.1 X1/X2/X3 (52 + 32 + 8 страниц) и C1; её
  доказательства — в её отчёте.

## Не проверено и остатки

- Ветка `fix/accept-backend` не сливается в `dev` до приёмки обеих веток;
  полный `scripts/gate.sh --full` и CI — на итоговом слиянии, в этой фазе
  гоняются назначенные проверки документации/объёма (см. [C16](../checkpoints/C16-acceptance-fixes-0.10.0.md)).
- 0.10.0 не выпущен: нет подъёма версии, тега `v0.10.0`, GitHub release и
  публикации образов.
- Остатки владельца не имитируются: подписи Gitea-реестра, git-тегов и
  Docker Hub mirror, Gitea branch/tag protection, обход `protect release
  tags` администратором, версии `apk` в `Dockerfile`, dependabot PR #127/#128.
- Живой OAuth/PKCE-обмен и реальные downstream-серверы в этой фазе не
  перепроверялись; UI-браузерные проверки относятся к `fix/accept-ui`.

## Ссылки

- Предыдущее решение: [0015](0015-audit-0.10.0.md) (аудит 0.10.0, с
  поправкой от 2026-12-23).
- Чекпоинт фазы: [C16](../checkpoints/C16-acceptance-fixes-0.10.0.md).
- Предыдущий чекпоинт: [C15](../checkpoints/C15-audit-0.10.0.md).
