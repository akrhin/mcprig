# C7 — CodeQL alert #173

- **Дата:** 2026-12-16
- **Этап:** CodeQL alert #173 — `go/log-injection` (medium, CWE-117),
  `internal/manager/api.go:1536` на `master@1c12531`
- **Ветка:** `openchamber/phase-codeql-173`, база `dev` `0de436b`; коммиты и
  PR ещё не созданы (будут дополнены после коммита/PR)
- **Статус:** фикс, регрессионный тест, ревью и документация готовы;
  финальные локальные ворота, GitHub CI/CodeQL и PR ожидают прогона.
  Alert #173 остаётся open на `master@1c12531` до обновления
  default-ветки; не dismiss'ится, `master`, тег и релиз не трогаются.
  Предыдущая фаза — [C6](C6-phase-5-tests.md).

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

## Доказательства на текущий момент

- **Focused:** `go test ./internal/manager -run
  TestAutostartLogSanitizesStartError -race -count=1 -v` — exit 0, PASS
  (`set_add` 0.05 с, `boot_autostart` 0.07 с).
- **Мутация:** откат фикса в `internal/manager/api.go:399,1800` при
  оставленном тесте — exit 1, FAIL обоих подтестов
  (`err с переводом строки подделал запись журнала`); восстановление —
  снова PASS.
- **Статика/формат:** `gofmt -l` и `git diff --check` — exit 0.
- **Ревью:** arbiter — **PASS** (0 critical/important; 1 minor —
  CHANGELOG/codemap, закрыто этой docs-правкой); paladin — **PASS**
  (security/log-injection); оба не авторы.
- **Прочие сырые `err`:** проверены `internal/manager/runtime.go:349`
  (`platform.Adopt`, не пользовательский ввод) и `internal/manager/api.go:409`
  (`recordLastState`, `id` прошёл `safepath.Name`) — не блокеры, не
  расширялись.

## Ворота (ожидают прогона; дополнить факты после выполнения)

| Команда | rc | Итог |
|---|---|---|
| `make ci` | ожидается | — |
| `bash scripts/gate.sh --full` | ожидается | — |
| GitHub CI/CodeQL и PR | ожидается | — |

Локально после docs-правки прогнаны `bash scripts/docs-check.sh`,
`node scripts/codemap.mjs changes --root ./`, `git diff --check` (итоги —
в отчёте исполнителя и `CURRENT-GOAL.md`).

## Риски и открытые

- Alert #173 останется open на `master@1c12531` до обновления
  default-ветки; закрывается только новым сканированием CodeQL после
  попадания фикса в `master`, вручную не dismiss'ится.
- Коммиты, PR, внешние ворота и GitHub CI/CodeQL ещё не созданы/не
  прогнаны; факты дополняются orchestrator'ом после их выполнения.
- Другие сайты логирования вне alert #173 не расширялись.

## Не-цели

- Изменение контракта API, HTTP-статусов, тела ответа и одноразового токена
  набора.
- Расширение санитизации на прочие `err`-логи (`runtime.go:349`,
  `api.go:409` и др.).
- Правка `master`, тег/релиз, dismiss alert #173.
- Страницы `docs/en|ru`: публичное поведение, команды и конфиг не менялись.
