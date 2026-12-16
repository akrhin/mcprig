# C7 — CodeQL alert #173

- **Дата:** 2026-12-16
- **Этап:** CodeQL alert #173 — `go/log-injection` (medium, CWE-117),
  `internal/manager/api.go:1536` на `master@1c12531`
- **Ветка:** `openchamber/phase-codeql-173`, база `dev` `0de436b`;
  `9166085` (`fix(codeql-173): санитизировать ошибку автостарта в журнале`) →
  `9284cde` (`docs(codeql-173): CHANGELOG, HDAE-записи, CURRENT-GOAL и
  codemap`). PR ещё не создан; GitHub CI/CodeQL не запускались; мерж и
  уборка — за lead.
- **Статус:** фикс, регрессионный тест, ревью, документация и локальные
  финальные ворота на HEAD `9284cde` (дерево чистое) пройдены; PR, GitHub
  CI/CodeQL и закрытие alert ожидают выполнения. Alert #173 остаётся open на
  `master@1c12531` до обновления default-ветки; не dismiss'ится, `master`,
  тег и релиз не трогаются. Предыдущая фаза —
  [C6](C6-phase-5-tests.md).

## Что сделано

- **Санитизация ошибки автостарта в логе** (`internal/manager/api.go`):
  - `:399` (`Manager.Autostart`) и `:1800` (`apiSetAdd`): в
    `m.log.Warn("автостарт набора не удался", "set", safelog.Value(set.ID),
    "err", safelog.Value(err.Error()))` — сырой `err` заменён на
    `safelog.Value(err.Error())`.
  - Номера строк и импорт не менялись; `failSetAdd` получает исходный `err`,
    контракт и поведение API не изменились.
- **Регрессионный тест** (`internal/manager/autostart_test.go:115-171`):
  `TestAutostartLogSanitizesStartError` (строки 117–171) с
  `injected = "boom\nlevel=ERROR msg=\"подделка\"\r"` через `phase2BufferLog`
  и шов `writeAtomic`; подтесты `set add` (`POST /api/sets` с `autostart:
  true` → `500`) и `boot autostart` (`Manager.Autostart`). Проверяет наличие
  предупреждения и причины и отсутствие `\n`/`\r` (в т.ч.
  экранированных) и поддельной строки `\nlevel=ERROR`.
- **Документация:** `CHANGELOG.md`/`CHANGELOG.ru.md` (раздел `Fixed`/
  `Исправлено` под `[Unreleased]`), [решение 0007](../decisions/0007-codeql-173.md),
  этот checkpoint, [CURRENT-GOAL.md](../CURRENT-GOAL.md), обновление
  `.slim/codemap.json`. `internal/manager/codemap.md` не менялся: номера
  строк не сдвинулись, содержательных изменений карты нет.
- **Коммиты:** `9166085` — фикс и тест; `9284cde` — документация, HDAE и
  codemap. Дерево на HEAD `9284cde` чистое (`git status --porcelain` пуст).

## Доказательства

Свидетельства прогонов лежат во внешнем каталоге фазы (вне репозитория); в
репозиторий коммитятся только факты.

- **Focused:** `go test ./internal/manager -run
  TestAutostartLogSanitizesStartError -race -count=1 -v` — exit 0, ~4 с,
  PASS `TestAutostartLogSanitizesStartError` (0.13 с), background PASS
  (`01-focused-race.log`).
- **Мутация:** временно вернуть сырой `err` в `internal/manager/api.go:399,1800`
  при оставленном тесте — exit 1, 12 с, FAIL обоих подтестов
  (`autostart_test.go:146/169: err с переводом строки подделал запись
  журнала`, `02-mutation-focused.log`). Восстановление
  `git checkout -- internal/manager/api.go`, `git diff --quiet` — exit 0;
  focused повторно — exit 0, ~5 с, PASS (`03-restored-focused.log`); дерево
  чистое.
- **Статика/формат:** `gofmt -l` — пусто; `git diff --check` — exit 0.
- **Ревью:** arbiter — **PASS** (0 critical/important; 1 minor —
  CHANGELOG/codemap, закрыто docs-коммитом `9284cde`); paladin — **PASS**
  (security/log-injection); оба не авторы.
- **Прочие сырые `err`:** проверены `internal/manager/runtime.go:349`
  (`platform.Adopt`, не пользовательский ввод) и `internal/manager/api.go:409`
  (`recordLastState`, `id` прошёл `safepath.Name`) — не блокеры, не
  расширялись.
- **Ворота на HEAD `9284cde` (2026-12-16, локально):**

| Команда | rc | Время | Итог |
|---|---|---|---|
| `go test ./internal/manager -run TestAutostartLogSanitizesStartError -race -count=1 -v` | 0 | ~4 с | PASS (0.13 с), background PASS (`01-focused-race.log`) |
| `make ci` | 0 | 545 с | golangci-lint v2.15.0 `0 issues.`; gitleaks v8.30.1 `1020 commits scanned... no leaks found`; все пакеты ok (`internal/manager` 136.414 с, `e2e` 117.348 с); docs-check 6 ok; version-pins PASS; `GATE OK` / `CI LOCAL OK` (`04-make-ci.log`) |
| `bash scripts/gate.sh --full` | 0 | 554 с | sandbox-e2e 14 PASS / 0 FAIL; `panel.cjs` total 40, skipped 0, failed 0; `gui-phase4.cjs` ok S1..S4/A1/A2; contract-e2e (`E2E_AUTH=1`) 14 PASS, `ok e2e 0.359s`; deploy-matrix 23/0 `DEPLOY MATRIX OK`; `GATE OK (full)` (`05-gate-full.log`) |
| `bash scripts/docs-check.sh` | 0 | — | links, paths, orphans, language parity, anchors (35), doc freshness — 6 ok |
| `openspec validate --all` | 0 | — | `Totals: 20 passed, 0 failed (20 items)` |
| `node scripts/codemap.mjs changes --root ./` | 0 | — | `No changes detected.` |
| `git diff --check` | 0 | — | без вывода |
| `git status --porcelain` | 0 | — | пусто |
| `gofmt -l` | 0 | — | пусто |

- **Ожидают выполнения (не заявляются до прогона):** PR в `dev`, GitHub CI
  и CodeQL на HEAD ветки/PR; run id и итог GitHub CI дополняются после
  создания PR. Alert #173 закрывается только новым сканированием CodeQL на
  default-ветке после попадания фикса в `master`.

## Риски и открытые

- Alert #173 останется open на `master@1c12531` до обновления
  default-ветки; вручную не dismiss'ится.
- PR, GitHub CI/CodeQL ещё не созданы/не запускались; факты дополняются
  orchestrator'ом после их выполнения.
- Другие сайты логирования вне alert #173 не расширялись.

## Не-цели

- Изменение контракта API, HTTP-статусов, тела ответа и одноразового токена
  набора.
- Расширение санитизации на прочие `err`-логи (`runtime.go:349`,
  `api.go:409` и др.).
- Правка `master`, тег/релиз, dismiss alert #173.
- Страницы `docs/en|ru`: публичное поведение, команды и конфиг не менялись.
