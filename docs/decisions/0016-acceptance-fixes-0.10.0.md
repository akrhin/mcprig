# 0016 — Исправления приёмки Гермеса 0.10.0

- **Дата:** 2026-12-23
- **Статус:** находки первой приёмки закрыты и влиты PR #145/#146; затем
  `dev` обновлён PR #127/#128/#147, а PR #148 (`dev` → `master`) смержен в
  `master` (`87a503d`). Повторная приёмка Гермеса кандидата `87a503d` —
  PASS (0 BLOCKER/MAJOR, 2 MINOR / 4 NIT); MINOR1 (HDAE-снимок) и NIT1–4
  закрываются PR `chore/accept-cleanup` → `dev`, MINOR2 (dependabot
  #149/#150) решён мержем. **0.10.0 не выпущен** — версия 0.9.7, тега и
  релиза нет; выпуск — только по явному слову владельца.
- **Провенанс:** находки и вердикт приёмки, выбор объёма 0.10.0 и решения
  владельца — `human-set`; исправления, тесты, скрипты и снятые evidence —
  `fixed-by-test`; формулировки HDAE — `joint`/`agent-proposed`.
- **Приёмка Гермеса (2026-12-23):** первая — PASS, 0 блокеров, 2 MAJOR /
  16 MINOR / 6 NIT; повторная (кандидат `87a503d`) — PASS, 0 BLOCKER/MAJOR,
  2 MINOR / 4 NIT. Отчёты — внешние артефакты приёмки, в репозиторий не
  входят.
- **База:** на момент фазы — `dev` `4c49739` (merge PR #145 `fix/accept-ui`,
  2026-12-23T12:31:05Z; ранее `d332763` — merge PR #143,
  2026-12-22T22:22:37Z, CI 16/16 pass), `master` — `7a58e89` (merge PR
  #144, 2026-12-22T22:54:58Z). После мержей: `master` — `87a503d`, `dev` —
  `a2d8532` (см. поправку ниже). Предыдущий релиз — `v0.9.7` (`34869cf`).

## Поправка 2026-12-23 (после мержа и повторной приёмки)

- PR #145/#146/#147/#148, #127/#128, #149/#150 смержены; открытых PR и
  issue нет. `master` — `87a503d` (merge PR #148, 2026-12-23), `dev` —
  `a2d8532` (после PR #149/#150).
- Повторная приёмка Гермеса кандидата `87a503d` — PASS, 0 BLOCKER/MAJOR,
  2 MINOR / 4 NIT. MINOR1 (HDAE-снимок) и NIT1–4 (staticcheck SA1019 в
  `internal/manager/browse_scrub_test.go`, shellcheck SC2015 в
  `scripts/acceptance/deploy-matrix.sh`, дрейф codemap, примечание о
  `NODE_PATH` для `gate.sh --full`) закрыты PR `chore/accept-cleanup` → `dev`;
  MINOR2 (dependabot #149/#150) решён мержем.
- Установленный dev-кандидат: `0.10.0-pre.87a503d`, sha256
  `6c99575a506f744bd7a1c6917b7e015a29db9542b933d54421a0788c87bc5abd`, бэкап
  `20261223-170650-accept-0.10.0-pre.87a503d`; `mcprig.service` active.
- **0.10.0 не выпущен:** версия 0.9.7, тега `v0.10.0` и GitHub release нет;
  выпуск — только по явному слову владельца.
- Остатки владельца: SC-03 (Gitea-образы, git-теги и Docker Hub mirror без
  подписи/аттестации), SC-04 (Gitea branch/tag protection), `apk`-пакеты в
  `Dockerfile` без пина версии, обход `protect release tags` админом.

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
  `scripts/tests/dev-real-set-test.sh` (запускается в `gate.sh`).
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
- **UI (влито в ветку merge `496e1aa`):** UI-находки **MAJOR2**
  (контраст отозванного ключа), **MINOR11** (axe/контраст в воротах),
  **MINOR12** (реальный fallback копирования), **MINOR15** (поведенческие
  проверки) закрыты в PR #145 (`fix/accept-ui`, head `b4d078d`, смержен в
  `dev` `4c49739` 2026-12-23T12:31:05Z): `gui-phase4.cjs` — 25 проверок,
  axe-core 4.14.1 X1/X2/X3 (52 + 32 + 8 страниц) и C1; её доказательства —
  в отчёте UI-фазы.

## Не проверено и остатки

- Повторная приёмка (`87a503d`) подтвердила `gate.sh --full` (rc=0, с
  `NODE_PATH` для axe-core 4.14.1) и отсутствие открытых PR/issue;
  HDAE-снимок и NIT1–4 закрываются PR `chore/accept-cleanup` → `dev`, CI —
  на PR.
- 0.10.0 не выпущен: нет подъёма версии, тега `v0.10.0`, GitHub release и
  публикации образов.
- Остатки владельца не имитируются: SC-03 (подписи/аттестации
  Gitea-реестра, git-тегов и Docker Hub mirror), SC-04 (Gitea branch/tag
  protection), обход `protect release tags` администратором, версии `apk` в
  `Dockerfile`.
- Живой OAuth/PKCE-обмен и реальные downstream-серверы в этой фазе не
  перепроверялись; UI-браузерные проверки относятся к PR #145.

## Ссылки

- Предыдущее решение: [0015](0015-audit-0.10.0.md) (аудит 0.10.0, с
  поправкой от 2026-12-23).
- Чекпоинт фазы: [C16](../checkpoints/C16-acceptance-fixes-0.10.0.md).
- Предыдущий чекпоинт: [C15](../checkpoints/C15-audit-0.10.0.md).
