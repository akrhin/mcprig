# C16 — Исправления приёмки Гермеса 0.10.0

- **Дата:** 2026-12-23
- **Этап:** исправления находок приёмки 0.10.0: PR #145/#146/#147/#148,
  #127/#128, #149/#150 смержены; `master` — `87a503d`, `dev` — `a2d8532`.
  Релиз 0.10.0 не выпущен.
- **Статус:** находки первой приёмки закрыты и влиты PR #145/#146 (merge
  `4c49739` / `3c29db2`), далее `dev` обновлён PR #127/#128/#147,
  `master` — PR #148 (`87a503d`). Повторная приёмка Гермеса кандидата
  `87a503d` — PASS (0 BLOCKER/MAJOR, 2 MINOR / 4 NIT); MINOR1 (HDAE-снимок)
  и NIT1–4 закрываются PR `chore/accept-cleanup` → `dev`, MINOR2
  (dependabot #149/#150) решён мержем. 0.10.0 не выпущен — ждёт слова
  владельца. Независимый arbiter первой фазы — PASS (0 блокеров,
  6 minor / 3 nit); замечания #1 (hasRequestBody), #5 (dev-real-set-test в
  `gate.sh`), #6 (HDAE-снимок) и #7 (dry-run список файлов) исправлены.
- **Провенанс:** находки приёмки и вердикт — `human-set`; исправления,
  тесты, скрипты и evidence — `fixed-by-test`; формулировки HDAE —
  `joint`/`agent-proposed`.
- **Ссылки:** решение — [0016](../decisions/0016-acceptance-fixes-0.10.0.md);
  предыдущие — [0015](../decisions/0015-audit-0.10.0.md),
  [C15](C15-audit-0.10.0.md).

## Поправка 2026-12-23 (после мержа и повторной приёмки)

- PR #145/#146/#147/#148, #127/#128, #149/#150 смержены; открытых PR и
  issue нет. `master` — `87a503d` (merge PR #148, 2026-12-23), `dev` —
  `a2d8532` (после PR #149/#150).
- Повторная приёмка Гермеса кандидата `87a503d` — PASS, 0 BLOCKER/MAJOR,
  2 MINOR / 4 NIT; `gate.sh --full` с `NODE_PATH` (axe-core 4.14.1) — rc=0,
  `GATE OK (full)`. MINOR1 (HDAE-снимок) и NIT1–4 (staticcheck SA1019 в
  `internal/manager/browse_scrub_test.go`, shellcheck SC2015 в
  `scripts/acceptance/deploy-matrix.sh`, дрейф codemap, примечание о
  `NODE_PATH` для `gate.sh --full`) закрыты PR `chore/accept-cleanup` →
  `dev`; MINOR2 (dependabot #149/#150) решён мержем.
- Установленный dev-кандидат: `0.10.0-pre.87a503d`, sha256
  `6c99575a506f744bd7a1c6917b7e015a29db9542b933d54421a0788c87bc5abd`, бэкап
  `20261223-170650-accept-0.10.0-pre.87a503d`; `mcprig.service` active.
- **0.10.0 не выпущен:** версия 0.9.7, тега `v0.10.0` и GitHub release нет;
  выпуск — только по явному слову владельца.
- Остатки владельца: SC-03 (Gitea-образы, git-теги и Docker Hub mirror без
  подписи/аттестации), SC-04 (Gitea branch/tag protection), `apk`-пакеты в
  `Dockerfile` без пина версии, обход `protect release tags` админом.

## Что сделано

- **Приёмка Гермеса (2026-12-23):** PASS, 0 блокеров, 2 MAJOR / 16 MINOR /
  6 NIT. База на момент первой приёмки: `dev` `d332763` (PR #143, CI 16/16),
  `master` `7a58e89` (PR #144); тогда были открыты только dependabot
  #127/#128.
- **Backend/security (`fix/accept-backend`):** MAJOR1 (общий
  `internal/redact`, маскировка метаданных всех листингов и вложенных
  записей), MINOR1 (browse панели через общий scrubber для всех `Content` и
  `ResourceContents`), MINOR3 (лимитер proxy-secret доверяет XFF только
  явному `MCPRIG_TRUSTED_PROXIES`), MINOR4 (`/tool-out` читает только
  обычные файлы через `TrustedDir`/`os.OpenRoot`), MINOR8 (`authorize`
  раскрывает `${VAR}`/`{file:...}`), MINOR9 (`TailFromDir` потоковый,
  min-heap, кэш 64 MiB), MINOR10 (дедлайны тела 5 с панель / 10 с набор),
  NIT3 (callback IPv6/wildcard/loopback/`PUBLIC_URL`).
- **Инфраструктура/скрипты:** MINOR5 (`dev-real-set.sh` свободные порты,
  `mktemp`, проверка PID, тест `scripts/tests/dev-real-set-test.sh` в
  `gate.sh`),
  MINOR6 (SSH slug), MINOR7 (тег после мержа PR), MINOR16 (`sandbox-e2e.sh`
  не зависит от `$HOME` в `TMPDIR`; `deploy-matrix.sh` без `SC2034`),
  NIT1 (compose пины `0.9.7`/`0.9.7-full`), NIT2 (`trap` в `docs-check.sh`).
- **Документы:** MINOR13 (`CURRENT-GOAL`, поправки в `0015`/`C15`),
  MINOR14 (RU-Changelog восстановил условие про XFF недоверенного пира),
  NIT5 (44 px в `panel.md` и `dev/development.md`), актуализированы
  `cli.md`, `meta-tools.md`, `install.md`, `versioning.md`,
  `deploy/README.md`, `docs/dev-real-servers.md`; `[Unreleased]` — 20
  пунктов / 120 строк EN, 119 RU; симуляция
  `release-scope-check.sh --prev-tag v0.9.7 0.10.0` — PASS MINOR.
- **UI (влито merge `496e1aa`):** MAJOR2, MINOR11, MINOR12, MINOR15 — PR
  #145 `fix/accept-ui` (head `b4d078d`, смержен в `dev` `4c49739`
  2026-12-23T12:31:05Z); `gui-phase4.cjs` — 25 проверок, axe-core 4.14.1
  X1/X2/X3 (52 + 32 + 8 страниц, ноль нарушений), C1 (legacy `textarea` +
  `execCommand`) и `ACC_LOGIN_BASE`; evidence в отчёте UI-фазы.

## Доказательства

| Находка | fail-before | pass-after | Evidence |
|---|---|---|---|
| MAJOR1 | `TestAuditToolMetadataSecretLeak` FAIL: `list_commands leaked=true`, секрет в `description` | PASS; `targeted-mcpserver` `ok …/internal/mcpserver` | `evidence/MAJOR1/{fail-before.log,pass-after.log,targeted-mcpserver.log}` |
| MINOR1 | `TestAuditBrowsePromptScrub` FAIL: `AUDIT-LEAK: non-text prompt content not scrubbed` | PASS: текст/ссылки замаскированы `***`; `targeted-manager` `ok` | `evidence/MINOR1/{fail-before.log,pass-after.log,targeted-manager.log}` |
| MINOR3 | лог до фикса: ротация XFF с loopback обходила лимит | `TestProxySecretLimitLoopbackIgnoresXFFRotation`, `…ExplicitTrustedProxyPerClient` PASS, rc0 | `evidence/minor3-xff-limit/{fail-before.log,pass-after.log}` |
| MINOR4 | лог до фикса: симлинк выгрузки читался | `TestToolOutRefusesSymlinkDump`, `…Owner`, `…RegularServedAndExpiredGone` PASS, rc0 | `evidence/minor4-toolout-symlink/{fail-before.log,pass-after.log}` |
| MINOR8 | `TestAuthorizeExpandsSecretRefsBeforeConnect` FAIL до фикса | оба теста `Authorize*` PASS, rc0 | `evidence/minor8-oauth-expand/{fail-before.log,pass-after.log}` |
| MINOR9 | `TestTailFromDirBoundedMemory` FAIL: 18 330 728 байт heap при потолке 4 194 304 | `TestTailFromDirBoundedMemory`, `TestTailFromDir`, seq-тесты PASS, rc0 | `evidence/MINOR9-stats-tail/{fail-before.log,pass-after.log}` |
| MINOR10 | `TestPanelSlowJSONBodyIsCut` / `TestSlowMCPBodyIsCut` FAIL до фикса | оба PASS, `LongMCPToolSurvivesBodyTimeout` PASS, rc0 | `evidence/minor10-body-timeout/{fail-before.log,pass-after.log}` |
| NIT3 | `TestCallbackURLFormatsHostsAndPreservesLoopback` FAIL до фикса | PASS, rc0 | `evidence/nit3-callback-url/{fail-before.log,pass-after.log}` |
| MINOR5 | старый скрипт: `SET_PORT=9101`, чужой PID гасился | `dev-real-set-test.sh`: `PASS`, rc0 (в т.ч. с `TMPDIR` внутри `$HOME`) | `evidence/item1/{fail-before.log,pass-after.log}` |
| MINOR6 | `slug_from_remote 'git@github.com:akrhin/mcprig.git'` дал `git@github.com:akrhin/mcprig` | `release-preflight-test.sh: PASS`, rc0 | `evidence/item2/{fail-before.log,pass-after.log}` |
| MINOR7 | тег пушился до PR-мержа (снимок smoke) | `release-preflight-test.sh: PASS`; `docs-check.sh` rc0 | `evidence/item3/{fail-before.log,pass-after.log,docs-shellcheck.log}` |
| MINOR16 | `sandbox-e2e.sh` с `TMPDIR` в `$HOME`: `FAIL …$HOME виден — stat прошёл` | `PASS …$HOME не виден`, остальные проверки PASS | `evidence/item4/{fail-before.log,pass-after.log}` |
| NIT1 | compose: `:latest`, `:latest-full` | `version-pins-test.sh: PASS`; в compose `0.9.7`/`0.9.7-full` | `evidence/item5/{fail-before.log,pass-after.log}` |
| NIT2 | аварийный выход `docs-check`: `temp files left in TMPDIR: 1` | `temp files left in TMPDIR: 0`, `docs-check-test.sh: PASS` | `evidence/item6/{fail-before.log,pass-after.log}` |
| NIT4 | `shellcheck deploy-matrix.sh`: `SC2034` (`i appears unused`) | `shellcheck …` rc0 | `evidence/item7/{fail-before.log,pass-after.log}` |
| MINOR2 | `master`: `reviews: null` по отчёту приёмки | `gh api …/branches/master/protection`: `required_approving_review_count: 0`, `enforce_admins: true` (проверено 2026-12-23) | read-only `gh api`, внешний факт |
| MINOR13/14, NIT5 | HDAE устарел, RU-пункт XFF без условия, 40 px в доках | HDAE обновлены, RU/EN паритет, 44 px; см. проверки ниже | этот файл, `docs/CURRENT-GOAL.md` |

## Проверки документации и объёма

- `bash scripts/docs-check.sh` — rc=0: `links resolve`, `no personal
  paths`, `no orphans`, `language parity`, `heading structure (21 pairs)`,
  `volume within 5% (wc -m, 21 pairs)`, `anchors (35)`, `doc freshness`.
- Симуляция `bash scripts/release-scope-check.sh --prev-tag v0.9.7 --root
  <копия> 0.10.0` — rc=0: `PASS CHANGELOG.md: section [0.10.0] valid
  (20 items, 120 lines)`, `PASS CHANGELOG.ru.md: … (20 items, 119 lines)`,
  `PASS EN/RU category sets match: [Added,Changed,Fixed,Security]`,
  `PASS EN/RU item counts match within tolerance 1: EN=20 RU=20`,
  `PASS version bump v0.9.7 -> v0.10.0 is MINOR`; `release scope check
  passed`.
- `git diff --check` — rc=0.

## Не проверено / открытое

- Повторная приёмка кандидата `87a503d` (2026-12-23): PASS, 0 BLOCKER/MAJOR,
  2 MINOR / 4 NIT; `gate.sh --full` с `NODE_PATH` (axe-core 4.14.1) — rc=0,
  `GATE OK (full)`. MINOR1 (HDAE-снимок) и NIT1–4 закрываются PR
  `chore/accept-cleanup` → `dev`; MINOR2 (dependabot #149/#150) решён мержем.
- UI-находки (MAJOR2, MINOR11, MINOR12, MINOR15) и браузерные проверки —
  в PR #145 `fix/accept-ui`, влитом в ветку merge `496e1aa`; в этом
  чекпоинте не перепроверялись, кроме сверки документации.
- 0.10.0 не выпущен: версия 0.9.7, тега `v0.10.0`, GitHub release и
  публикации образов нет; выпуск только по явному слову владельца.
- Остатки владельца: SC-03 (Gitea/Docker Hub/git-теги без подписи), SC-04
  (Gitea protection), обход `protect release tags` админом, `apk`-версии.
