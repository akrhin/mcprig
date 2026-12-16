# Текущий этап

**Статус:** этап «CodeQL alert #173» (`go/log-injection`, medium, CWE-117,
`internal/manager/api.go:1536` на `master@1c12531`) — фикс, регрессионный
тест, ревью и документация готовы в ветке `openchamber/phase-codeql-173`
(база `dev` `0de436b`); коммит, PR, финальные локальные ворота и GitHub
CI/CodeQL ещё впереди. Alert #173 остаётся open на `master@1c12531` до
обновления default-ветки; не dismiss'ится, `master`, тег и релиз не
трогаются. См. [decisions/0007-codeql-173.md](decisions/0007-codeql-173.md),
[checkpoints/C7-codeql-173.md](checkpoints/C7-codeql-173.md). Предыдущая
фаза 5 завершена ([C6](checkpoints/C6-phase-5-tests.md)).

**Дата:** 2026-12-16

## Цель этапа

Устранить CodeQL alert #173 без изменения контракта API:

- оба предупреждения `автостарт набора не удался` в
  `internal/manager/api.go:399` (`Manager.Autostart`) и `:1800` (`apiSetAdd`)
  передают текст ошибки через `safelog.Value(err.Error())`, поэтому CR/LF из
  ошибки запуска не подделывают запись журнала; `failSetAdd` по-прежнему
  получает исходный `err`;
- регрессионный тест `TestAutostartLogSanitizesStartError`
  (`internal/manager/autostart_test.go:115-171`) покрывает оба сайта через
  шов `writeAtomic`: `set add` (`POST /api/sets` с `autostart: true` → `500`)
  и `boot autostart` (`Manager.Autostart`), проверяет отсутствие `\n`/`\r` и
  поддельной строки `\nlevel=ERROR` в `slog TextHandler`;
- документация: `CHANGELOG.md`/`CHANGELOG.ru.md`, решение 0007, checkpoint
  C7, этот файл, `.slim/codemap.json`. `docs/en|ru` не менялись: публичный
  API, команды, конфиг и наблюдаемое поведение прежние.

## Ворота

```bash
go test ./internal/manager -run TestAutostartLogSanitizesStartError -race -count=1 -v
make ci                                    # golangci-lint + gitleaks + gate
bash scripts/gate.sh --full                # + sandbox-e2e, panel.cjs, gui-phase4.cjs, contract-e2e, deploy-matrix
bash scripts/docs-check.sh                 # ссылки, пути, сироты, паритет, anchors, TestDocs
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
git status --porcelain                     # после финального docs-коммита дерево чистое
```

Внешние ворота: коммит/PR в `dev`, GitHub CI (включая CodeQL) на реальном
HEAD; результат фиксируется после прогона.

## Факты на текущий момент

- **Focused:** `go test ./internal/manager -run
  TestAutostartLogSanitizesStartError -race -count=1 -v` — exit 0, PASS
  (`set_add` 0.05 с, `boot_autostart` 0.07 с).
- **Мутация:** откат фикса в `api.go:399,1800` при оставленном тесте —
  exit 1, FAIL обоих подтестов (`err с переводом строки подделал запись
  журнала`); восстановление — снова PASS.
- **Статика/формат:** `gofmt -l` и `git diff --check` — exit 0.
- **Ревью:** arbiter — **PASS** (0 critical/important; 1 minor —
  CHANGELOG/codemap, закрыто docs-правкой); paladin — **PASS**
  (security/log-injection); оба не авторы.
- **Прочие сырые `err`:** `internal/manager/runtime.go:349`
  (`platform.Adopt`, не пользовательский ввод) и `internal/manager/api.go:409`
  (`recordLastState`, `id` прошёл `safepath.Name`) проверены — не блокеры,
  не расширялись.

## Финальные факты (дополняется после ворот и PR)

Коммит, PR, результаты `make ci`, `bash scripts/gate.sh --full`, GitHub
CI/CodeQL (и итог `docs-check.sh`/`openspec validate --all`/`codemap changes`
на финальном дереве) ещё не внесены — блок заполняется orchestrator'ом
после их выполнения. Не дописывать сюда результаты до реального прогона.

## Не-цели

- Изменение контракта API, HTTP-статусов, тела ответа и одноразового токена
  набора.
- Расширение санитизации на прочие `err`-логи (`runtime.go:349`,
  `api.go:409` и др.).
- Правка `master`, тег/релиз/публикация, dismiss alert #173.
- Правка `docs/en|ru`: публичное поведение, команды и конфиг не менялись.

## Приёмка

Регрессия `TestAutostartLogSanitizesStartError` покрывает оба сайта
(`api.go:399,1800`) с mutation-свидетельством; ревью arbiter и paladin —
PASS (не авторы). Финальная приёмка — после зелёных `make ci`,
`gate.sh --full` и GitHub CI/CodeQL на HEAD ветки и свежего сканирования
CodeQL на default-ветке после мержа в `dev`/`master`.

## Открытые

- Коммит(ы), PR в `dev` и GitHub CI/CodeQL — ожидают выполнения; факты
  дополняются в [C7](checkpoints/C7-codeql-173.md) и блоке выше.
- Alert #173 остаётся open на `master@1c12531` до обновления default-ветки;
  не dismiss'ится.
- `master`, тег и релиз не трогаются; мерж и уборка — за lead.
