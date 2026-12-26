# Текущий этап

**Статус (2026-12-23):** **повторная приёмка кандидата 0.10.0 `87a503d`
пройдена (PASS; 0 BLOCKER/MAJOR, 2 MINOR / 4 NIT); идёт закрытие
неблокирующих замечаний** — PR `chore/accept-cleanup` → `dev` (HDAE-снимок и
NIT1–4). **0.10.0 не выпущен** — версия 0.9.7, тега и релиза нет; выпуск —
только по явному слову владельца.

## Факты после повторной приёмки Гермеса (2026-12-23)

- `master` — `87a503d` (merge PR
  [#148](https://github.com/akrhin/mcprig/pull/148), 2026-12-23T14:06:34Z;
  предыдущий `7a58e89` — merge PR
  [#144](https://github.com/akrhin/mcprig/pull/144), 2026-12-22T22:54:58Z).
- `dev` — `a2d8532` (merge PR
  [#150](https://github.com/akrhin/mcprig/pull/150), 2026-12-23T14:53:30Z;
  перед ним `be18a75` — merge PR
  [#149](https://github.com/akrhin/mcprig/pull/149), `becf475` — merge PR
  [#147](https://github.com/akrhin/mcprig/pull/147), `3c29db2` — merge PR
  [#146](https://github.com/akrhin/mcprig/pull/146), `4c49739` — merge PR
  [#145](https://github.com/akrhin/mcprig/pull/145)).
- Смержены PR #145/#146/#147/#148, #127/#128, #149/#150; открытых PR и
  issue нет.
- Защита `master` включает `required_pull_request_reviews`
  (`required_approving_review_count: 0`) и `enforce_admins: true` (проверено
  `gh api` 2026-12-23).
- **Повторная приёмка Гермеса кандидата `87a503d` (2026-12-23):** PASS,
  0 BLOCKER/MAJOR, 2 MINOR / 4 NIT. MINOR1 (устаревший HDAE-снимок) и
  NIT1–4 (staticcheck в тесте, shellcheck в `deploy-matrix.sh`, дрейф
  codemap, примечание о `NODE_PATH` в описании ворот) закрываются этим PR;
  MINOR2 (dependabot #149/#150) решён мержем. Отчёт — внешний артефакт, в
  репозиторий не входит.
- **Установленный dev-кандидат:** `0.10.0-pre.87a503d`, sha256
  `6c99575a506f744bd7a1c6917b7e015a29db9542b933d54421a0788c87bc5abd`,
  бэкап `20261223-170650-accept-0.10.0-pre.87a503d`; `mcprig.service` active.
- Предыдущая приёмка (кандидат `7a58e89`): PASS, 0 блокеров, 2 MAJOR /
  16 MINOR / 6 NIT; исправления — PR #145/#146 (см. 0016/C16). Предыдущая
  фаза аудита и долгов: PR #139/#140/#141 (влиты в `dev` и `master`), фаза
  долгов PR #143 влита в `dev` (`d332763`); решение —
  [0015](decisions/0015-audit-0.10.0.md), чекпоинт —
  [C15](checkpoints/C15-audit-0.10.0.md), с датированной поправкой о мерже.
- Предыдущий релиз — `v0.9.7` (`34869cf`, published 2026-12-21T22:38:26Z).

## Закрытые находки приёмки 0.10.0 (влиты в `dev`/`master`)

### Backend/security/infra/docs (влито PR #146 → `dev`)

- **MAJOR1:** общий `internal/redact`; маскировка метаданных апстрима в
  `list_commands`, `describe_commands`, `search_tools`, `list_resources`,
  `list_prompts`, `list_servers` и вложенных записях (имена, описания, URI,
  MIME-типы, метаданные, значения/умолчания JSON Schema → `***`; ключи и
  форма схемы сохранены).
- **MINOR1:** browse-просмотрщик панели (`internal/manager/browse.go`)
  использует общий scrubber для всех MCP `Content` и `ResourceContents`
  (blob не трогается).
- **MINOR3:** лимитер proxy-secret доверяет `X-Forwarded-For` только от
  сокетного пира, явно перечисленного в `MCPRIG_TRUSTED_PROXIES`; loopback
  без списка заголовок игнорирует и делит сокетную корзину; лимит входа,
  `clientIP` и `trustsProxy` сохраняют loopback-or-trusted.
- **MINOR4:** HTTP-выдача `/tool-out` читает `.owner` и тело только как
  обычные файлы через `toolout.TrustedDir` + `os.OpenRoot`/`Lstat`;
  симлинки/не-обычные файлы — `404`, истёкшие — `410`.
- **MINOR8:** OAuth `authorize` раскрывает `${VAR}`/`{file:...}` через
  `expandServer` до `authorizeConnect`.
- **MINOR9:** `TailFromDir` читает сырые сегменты от новых к старым,
  ограничивает выборку min-heap, кэш разобранных файлов — 64 MiB.
- **MINOR10:** дедлайны чтения тела: 5 с API панели, 10 с слушателя набора,
  без обрыва SSE и долгих вызовов MCP.
- **NIT3:** callback URL: IPv6 в скобках, wildcard `0.0.0.0`/`::` → LAN
  IPv4, loopback остаётся loopback, `MCPRIG_PUBLIC_URL` приоритетнее.
- **Скрипты/инфра:** MINOR5 (`dev-real-set.sh`: свободные порты
  9300–9339/9340–9379, `mktemp`, `/proc/$pid/exe`, запрет прод-портов,
  `scripts/tests/dev-real-set-test.sh` в `gate.sh`), MINOR6 (SSH slug в `release.sh`),
  MINOR7 (тег пушится после мержа PR и проверки коммита в `master`),
  MINOR16 (`sandbox-e2e.sh` герметичен по `TMPDIR`, `deploy-matrix.sh` без
  `SC2034`), NIT1 (compose пины `0.9.7`/`0.9.7-full`), NIT2 (`trap` в
  `docs-check.sh`).
- **Документы/CHANGELOG:** MINOR13 (этот файл, поправки в 0015/C15),
  MINOR14 (RU-Changelog: условие про XFF недоверенного пира восстановлено),
  NIT5 (44 px в `panel.md`/`dev/development.md`); EN/RU синхронизированы
  (`panel.md`, `cli.md`, `meta-tools.md`, `dev/development.md`,
  `install.md`, `versioning.md`, `deploy/README.md`,
  `docs/dev-real-servers.md`); `[Unreleased]` — 20 пунктов, 120 непустых
  строк EN / 119 RU; симуляция `release-scope-check.sh --prev-tag v0.9.7
  0.10.0` — PASS MINOR.
- **MINOR2:** правило PR для `master` включено и проверено read-only
  (`required_approving_review_count: 0`, `enforce_admins: true`).

### UI (`fix/accept-ui`, PR #145 смержен в `dev` `4c49739`)

- **MAJOR2:** контраст строки отозванного ключа (пунктирная рамка и
  зачёркнутое имя вместо `opacity`, WCAG AA во всех палитрах).
- **MINOR11:** axe-core 4.14.1 в `gui-phase4.cjs`/воротах (матрица
  13 маршрутов × 4 = 52, 8 палитр × EN/RU × 1280/375 = 32, `/login` × 8).
- **MINOR12:** реальный fallback копирования (`textarea` +
  `execCommand('copy')` без Clipboard API).
- **MINOR15:** поведенческие Playwright/axe-проверки вместо только
  source-substring.
- `scripts/acceptance/gui-phase4.cjs` — 25 браузерных проверок, включая
  axe-core 4.14.1 X1/X2/X3 (52 + 32 + 8 страниц, ноль нарушений) и C1
  (копирование через legacy `textarea` + `execCommand` без Clipboard API);
  ворота `gate.sh --full` и CI поднимают две панели (`ACC_BASE` и
  `ACC_LOGIN_BASE` для `/login`). PR #145 влит в `fix/accept-backend`
  merge-коммитом `496e1aa`; доказательства — в отчёте UI-фазы.

## Цель этапа

Закрыть находки приёмки Гермеса 0.10.0 (2 MAJOR, 16 MINOR, 6 NIT) в двух
ветках, синхронизировать EN/RU документацию, CHANGELOG и HDAE-записи
[0016](decisions/0016-acceptance-fixes-0.10.0.md),
[C16](checkpoints/C16-acceptance-fixes-0.10.0.md), подготовить 0.10.0 к
решению владельца. Сделано: PR #145/#146/#147/#148 влиты, повторная приёмка
`87a503d` — PASS; осталось закрыть HDAE-снимок и NIT1–4 в PR
`chore/accept-cleanup` → `dev`. Выпуск 0.10.0 — только по явному слову
владельца.

## Ворота

```bash
bash scripts/docs-check.sh
node scripts/codemap.mjs changes --root .
bash scripts/tests/shellcheck-test.sh
go test ./internal/manager -run 'Scrub|Browse' -count=1
git diff --check
```

Повторная приёмка (2026-12-23, кандидат `87a503d`): `gate.sh --full` с
`NODE_PATH` (axe-core 4.14.1) — rc=0, `GATE OK (full)`, axe-матрица 0
нарушений; `docs-check.sh` — rc=0 (21 пара EN/RU), симуляция
`release-scope-check.sh --prev-tag v0.9.7 0.10.0` — PASS MINOR. В PR
`chore/accept-cleanup` прогнаны `docs-check.sh`, shellcheck (включая
`scripts/acceptance/*.sh`), целевые тесты `internal/manager`,
`staticcheck`/`golangci-lint`, `codemap.mjs changes` и `git diff --check`;
CI — на PR.

## Факты на текущий момент

- **Ветки:** `master` — `87a503d` (принятый кандидат, merge PR #148);
  `dev` — `a2d8532` (после PR #149/#150); задача закрытия замечаний —
  `chore/accept-cleanup` от `dev` `a2d8532`, PR → `dev`; `master` получает
  только `dev`.
- **Ревью/ворота:** повторная приёмка Гермеса — PASS; полный `gate.sh --full`
  — rc=0 на кандидате `87a503d`; проверки PR `chore/accept-cleanup` — см.
  выше, CI на PR.
- **Релиз:** 0.10.0 не выпущен (версия 0.9.7, тег/релиз отсутствуют);
  установленный dev-кандидат — `0.10.0-pre.87a503d`.
- **Открытые PR:** нет.
- **Остатки владельцу:** SC-03 (Gitea-образы, git-теги и Docker Hub mirror
  без подписи/аттестации), SC-04 (Gitea branch/tag protection не настроен/
  не проверен), `apk`-пакеты в `Dockerfile` не запинены по версии, обход
  `protect release tags` админом можно ужесточить.

## Приёмка

Кандидат `87a503d` принят Гермесом (PASS, неблокирующие замечания
устраняются в PR `chore/accept-cleanup`); 0.10.0 не выпущен — решение и
выпуск только по явному слову владельца. Свидетельства фазы —
[C16](checkpoints/C16-acceptance-fixes-0.10.0.md), решение —
[0016](decisions/0016-acceptance-fixes-0.10.0.md).

Предыдущие приёмки и выпуски:
- фаза 7 и релиз 0.9.6 — [0009](decisions/0009-phase-7-acceptance.md)–
  [0014](decisions/0014-release-0.9.6.md) и
  [C9](checkpoints/C9-phase-7-acceptance.md)–
  [C14](checkpoints/C14-release-0.9.6.md), включая промт
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md);
- фазы 0–6 — [0001](decisions/0001-phase-0-gates.md)–
  [0008](decisions/0008-phase-6-docs-lean.md),
  [C1](checkpoints/C1-phase-0-gates.md)–
  [C8](checkpoints/C8-phase-6-docs-lean.md).

## Не-цели

- Выпуск 0.10.0 без явного слова владельца; подъём версии, тег, GitHub
  release и публикация образов в этой фазе не выполняются.
- Подпись/аттестация Gitea-реестра, GPG/SSH-подпись git-тегов, подпись
  Docker Hub mirror и пиннинг `apk`-пакетов в `Dockerfile` — решения
  владельца, не имитируются; Gitea branch/tag protection (SC-04) не
  настраивался.
- Переписывание замороженных секций changelog (0.9.7 и старше) и старых
  HDAE-записей; выдумывание номеров CI-прогонов и дат — только
  зафиксированные факты (в 0015/C15 добавлены датированные поправки, а не
  переписан снимок).
- Изменение поведения продукта в PR `chore/accept-cleanup` (только HDAE,
  тест, скрипт и документация).

## Открытые

- PR `chore/accept-cleanup` → `dev`: HDAE-снимок и NIT1–4; CI на PR.
- После мержа — выпуск 0.10.0 только по явному слову владельца.
- Остатки владельца: SC-03 (Gitea-образы, git-теги, Docker Hub mirror),
  SC-04 (Gitea protection), `apk`-версии, bypass админа tag ruleset.

## История фаз (сжато)

- Фазы 0–6: [0001](decisions/0001-phase-0-gates.md)–
  [0008](decisions/0008-phase-6-docs-lean.md),
  [C1](checkpoints/C1-phase-0-gates.md)–
  [C8](checkpoints/C8-phase-6-docs-lean.md).
- Фаза 7 и выпуск 0.9.6: [0009](decisions/0009-phase-7-acceptance.md)–
  [0014](decisions/0014-release-0.9.6.md),
  [C9](checkpoints/C9-phase-7-acceptance.md)–
  [C14](checkpoints/C14-release-0.9.6.md); релиз 0.9.6 выпущен 2026-12-18.
- Релиз 0.9.7 (`v0.9.7`, `34869cf`, published 2026-12-21T22:38:26Z); затем
  аудит 0.10.0: PR #139/#140 (исправления) и #141 (`dev` → `master`), фаза
  долгов `fix/audit-debts` — PR #143 влит в `dev` (`d332763`), PR #144 —
  в `master` (`7a58e89`); см. [0015](decisions/0015-audit-0.10.0.md),
  [C15](checkpoints/C15-audit-0.10.0.md).
- Приёмка Гермеса и исправления 2026-12-23 (кандидаты `7a58e89` и
  `87a503d`), включая повторную приёмку и PR `chore/accept-cleanup`, — см.
  [0016](decisions/0016-acceptance-fixes-0.10.0.md),
  [C16](checkpoints/C16-acceptance-fixes-0.10.0.md).
- Аудит агентских дефектов 2026-12-25 и исправления 2026-12-26 (фазы F1–F5:
  усечение, поиск, секреты, здоровье/конверт/таймауты, схемы и описания) — см.
  [0017](decisions/0017-agent-defects-fixes.md).
