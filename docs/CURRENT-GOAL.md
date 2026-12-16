# Текущий этап

**Статус:** этап «CodeQL alert #173» (`go/log-injection`, medium, CWE-117,
`internal/manager/api.go:1536` на `master@1c12531`) — фикс, регрессионный
тест, ревью, документация, локальные финальные ворота на HEAD `9284cde` и
GitHub CI/CodeQL на `aa5dc0d` зелёные. Ветка `openchamber/phase-codeql-173`
(база `dev` `0de436b`): `9166085` (`fix(codeql-173): санитизировать ошибку
автостарта в журнале`) → `9284cde` (`docs(codeql-173): CHANGELOG,
HDAE-записи, CURRENT-GOAL и codemap`) → `aa5dc0d` (docs фактов локальных
ворот). PR [#110](https://github.com/akrhin/mcprig/pull/110) в `dev` открыт
(EN+RU описание), не смержен; head на момент CI
`aa5dc0d35ae13c51b27d733a702a373138270fe9`. Alert #173 остаётся open на
`master@1c12531` (`internal/manager/api.go:1536`) до обновления
default-ветки; не dismiss'ится, `master`, тег и релиз не трогаются. См.
[decisions/0007-codeql-173.md](decisions/0007-codeql-173.md),
[checkpoints/C7-codeql-173.md](checkpoints/C7-codeql-173.md). Предыдущая
фаза 5 завершена ([C6](checkpoints/C6-phase-5-tests.md)). После этого
docs-обновления будет ещё один docs-only коммит в этой же ветке — его CI
идёт отдельно и заранее не заявляется.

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

Внешние ворота: PR #110 в `dev`, GitHub CI (включая CodeQL) на HEAD ветки;
итоги — в разделе ниже.

## Факты на текущий момент

Локальные финальные ворота на HEAD `9284cde` (2026-12-16, дерево чистое);
свидетельства прогонов — во внешнем каталоге фазы (вне репозитория).
GitHub CI/CodeQL — на HEAD `aa5dc0d`.

- **Focused:** `go test ./internal/manager -run
  TestAutostartLogSanitizesStartError -race -count=1 -v` — exit 0, ~4 с,
  PASS `TestAutostartLogSanitizesStartError` (0.13 с), background PASS
  (`01-focused-race.log`).
- **Мутация:** временно сырой `err` на `api.go:399,1800` при оставленном
  тесте — exit 1, 12 с, FAIL обоих подтестов
  (`autostart_test.go:146/169: err с переводом строки подделал запись
  журнала`, `02-mutation-focused.log`); восстановление
  `git checkout -- internal/manager/api.go`, `git diff --quiet` — exit 0;
  focused повторно — exit 0, ~5 с, PASS (`03-restored-focused.log`); дерево
  чистое.
- **`make ci`:** exit 0, 545 с: golangci-lint v2.15.0 `0 issues.`; gitleaks
  v8.30.1 `1020 commits scanned... no leaks found`; все пакеты ok
  (`internal/manager` 136.414 с, `e2e` 117.348 с); docs-check 6 ok;
  version-pins PASS; `GATE OK` / `CI LOCAL OK` (`04-make-ci.log`).
- **`bash scripts/gate.sh --full`:** exit 0, 554 с: sandbox-e2e 14 PASS /
  0 FAIL; `panel.cjs` total 40, skipped 0, failed 0; `gui-phase4.cjs`
  ok S1..S4/A1/A2; contract-e2e (`E2E_AUTH=1`) 14 PASS, `ok e2e 0.359s`;
  deploy-matrix 23/0 `DEPLOY MATRIX OK`; `GATE OK (full)`
  (`05-gate-full.log`).
- **Документация/формат:** `bash scripts/docs-check.sh` — exit 0, 6 ok,
  anchors 35; `openspec validate --all` — exit 0, `Totals: 20 passed,
  0 failed (20 items)`; `node scripts/codemap.mjs changes --root ./` —
  exit 0, `No changes detected.`; `git diff --check` — exit 0;
  `git status --porcelain` — пусто; `gofmt -l` — пусто.
- **Ревью:** arbiter — **PASS** (0 critical/important; 1 minor —
  CHANGELOG/codemap, закрыто docs-коммитом `9284cde`); paladin — **PASS**
  (security/log-injection); оба не авторы.
- **Прочие сырые `err`:** `internal/manager/runtime.go:349`
  (`platform.Adopt`, не пользовательский ввод) и `internal/manager/api.go:409`
  (`recordLastState`, `id` прошёл `safepath.Name`) проверены — не блокеры,
  не расширялись.

## Финальные факты GitHub CI/PR (2026-12-16)

- **PR:** [#110](https://github.com/akrhin/mcprig/pull/110) в `dev` открыт
  (EN+RU описание), не смержен; head на момент CI
  `aa5dc0d35ae13c51b27d733a702a373138270fe9`; `master`, тег и релиз не
  трогались; мерж и уборка — за lead.
- **GitHub CI run 49839713834 (PR #110): все 16 checks pass:**
  `verify` 9m12s; `macos` 9m2s (первая попытка отменена инфраструктурой
  GitHub «The job was not acquired by Runner of type hosted even after
  multiple attempts» / capacity constraint за 15m1s, первый rerun тоже
  отменён инфраструктурой ~15m, второй rerun успешен 9m2s); `windows` 7m9s;
  `acceptance` 2m46s; `contract-e2e` 55s; `sandbox-e2e` 51s; `lint` 1m3s;
  `secrets` 56s; `docs` 48s; `vuln` 37s; `web` 15s; `docker` 7s; `review`
  pass; `CodeQL` pass; `analyze (go)` 10m9s pass; `analyze
  (javascript-typescript)` 54s pass.
- **CodeQL/analyze check-runs на `aa5dc0d`:** 0 annotations (0 новых
  аннотаций на изменённых строках).
- **Alert #173:** остаётся `state=open`, `ref=refs/heads/master`,
  `commit=1c1253133b136f7ef1ef443e4123eb6502a49305`,
  `path internal/manager/api.go line 1536` — до обновления default-ветки;
  не dismiss'ился.
- **Docs-only коммит:** после этого обновления документации будет ещё один
  docs-only коммит в этой же ветке; его CI идёт отдельно и заранее не
  заявляется (как в фазе 5). При необходимости факты нового CI дополняются
  сюда после его прогона.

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
PASS (не авторы). Локальные финальные ворота на `9284cde` пройдены: `make
ci` (545 с), `gate.sh --full` (554 с), focused `-race` PASS. GitHub CI
run 49839713834 на `aa5dc0d` — все 16 checks pass; CodeQL/analyze на
`aa5dc0d` — 0 annotations. Alert #173 закрывается только новым
сканированием CodeQL на default-ветке после мержа фикса в `master`;
PR #110 пока не смержен.

## Открытые

- PR [#110](https://github.com/akrhin/mcprig/pull/110) в `dev` открыт, не
  смержен; `master`, тег и релиз не трогаются; мерж и уборка — за lead.
- Alert #173 остаётся open на `master@1c12531` до обновления default-ветки;
  не dismiss'ится.
- После этого docs-обновления будет отдельный docs-only коммит; его GitHub
  CI идёт отдельно и заранее не заявляется.
