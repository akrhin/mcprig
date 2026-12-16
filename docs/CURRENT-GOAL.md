# Текущий этап

**Статус:** фаза 4 плана исправления аудита 2026-12-15 — GUI/UX и
доступность панели — завершена, локальные ворота и GitHub CI зелёные (2026-12-16).
Ветка `openchamber/phase-4-gui` от `dev` `d3e95fc`: `3d6e8f7` (`fix(phase-4):
GUI/UX и доступность панели, OAuth-поля формы, тесты и приёмка`) → `776a9b3`
(docs/HDAE/PR #108) → `2d6c692` (`fix(phase-4): нормализовать CRLF в
web-тестах для Windows CI`) → `a99d71d` (docs: Windows CI-фикс, зелёный CI run
49765048790 и финальные ссылки) → `a1519f2` (`fix(phase-4): crypto random
вместо Math.random и чистка gui-phase4.cjs для CodeQL`) → `72f5610`
(docs(phase-4): CodeQL-фикс a1519f2 и обновление HDAE) → `9826ad2`
(`fix(phase-4): надёжное сохранение сервера в O1 и диагностика таймаутов
gui-phase4`) + финальный docs-коммит (docs-only; хэш не фиксируется до
коммита).
PR [#108](https://github.com/akrhin/mcprig/pull/108) в `dev` открыт, не смержен.
На `72f5610` все проверки PR #108 зелёные: CodeQL pass и 0 аннотаций («No new
alerts in code changed by this pull request»), analyze (go) и analyze
(javascript-typescript) pass, CI jobs (windows/macos/verify/acceptance/lint/docs/
secrets/web/docker/vuln) pass, review pass, mergeStateStatus CLEAN (actions runs
49774149544 / 49774150048); локальный `make ci` на `72f5610` — exit 0, 843 с,
`CI LOCAL OK` (`make-ci-codeql.log`). Локальный `gate.sh --full` на `72f5610` —
exit 1, 566 с, только O1-флейк `gui-phase4.cjs` (`сохранение сервера: диалог не
закрылся`), исправлено в `9826ad2`; полные локальные ворота на новом HEAD
`9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL на нём перепроверяются
validator — не заявляются зелёными. См.
[decisions/0005-phase-4-gui.md](decisions/0005-phase-4-gui.md),
[checkpoints/C5-phase-4-gui.md](checkpoints/C5-phase-4-gui.md). Мерж, тег и
релиз (не выпускаются) и уборка worktree — за lead.

**Дата:** 2026-12-16

## Цель этапа

Закрыть фазу 4 плана: истечение сессии панели без сырой ошибки `HTTP 401`
(`401` из `get()`/`send()` или тело `{"login":true}` останавливает опрос,
закрывает диалоги и заменяет старые данные локализованным экраном с ссылкой
на `/login`); серверная страница `/login` с тёмной/светлой схемой по
`prefers-color-scheme`, EN/RU по `?lang`, скрытому `lang` и
`Accept-Language`, skip-link, `<main>`, `role=alert`, `:focus-visible`, 40 px
и локализованными HTML-ошибками формы при неизменном JSON-контракте
`/api/login`; поля существующего `oauth` в форме сервера (поле только у
`http`, маска `***` и сохранение секрета, очистка блока через `oauth: null`),
паритет демо-режима; вкладка скиллов без вылезающих за панель кнопок при
длинной ошибке, локализованное описание вшитого `mcprig-usage` без правки
`SKILL.md`/MCP и одобрение в демо-режиме; поиск по инструментам во вкладке
Tools; доступность и мобильные 390 px (`h1` на пяти страницах, `role=alert` у
`#errbar`, стрелки в меню оформления и возврат фокуса по `Escape`, статичный
статусбар, видимая полоса прокрутки вкладок/страниц, сетка KPI 2×2, перенос
имён инструментов в статистике); приёмка `scripts/acceptance/gui-phase4.cjs`
(17 браузерных проверок) в `scripts/gate.sh --full` после `panel.cjs`
(40 шагов, 28 без `ACC_DAP`). Решения и границы —
[decisions/0005-phase-4-gui.md](decisions/0005-phase-4-gui.md).

## Ворота

```bash
go test ./web ./internal/manager -race -count=1
bash scripts/gate.sh --full                # включает panel.cjs (40 шагов) и gui-phase4.cjs (17)
make ci                                    # lint + secrets + gate
bash scripts/docs-check.sh                 # ссылки, пути, сироты, паритет, anchors, TestDocs
openspec validate --all
node scripts/codemap.mjs changes --root ./
git status --porcelain                     # после финального docs-коммита дерево чистое (проверяет оркестратор/lead)
```

## Финальные факты (2026-12-16)

Дерево — HEAD кода `9826ad2` + финальный docs-коммит (docs-only; локальные
полные `make ci` + `gate.sh --full` на HEAD `9826ad2` (+ docs-коммит) и
финальные PR CI/CodeQL на новом HEAD перепроверяются validator и не
выдумываются; подтверждённые факты `72f5610`: PR checks все зелёные, `make ci`
exit 0 / 843 с, `gate.sh --full` exit 1 / 566 с только на O1-флейке, исправлено
`9826ad2`, focused `gui-phase4.cjs` ×5 — `17/0`, exit 0); свидетельства — во
внешнем каталоге свидетельств фазы (вне репозитория).

- **GitHub CI:** run
  [49765048790](https://github.com/akrhin/mcprig/actions/runs/49765048790) на
  `2d6c692` — success, все 11 jobs: windows 5m2s, macos 7m10s, acceptance
  1m35s, lint, docs, secrets, verify, web, docker, vuln и др. Предыдущий run
  49762223505 на `776a9b3` — 10/11 jobs success, упал только windows в
  `web/phase4_ui_test.go`: проверка ожидала LF, а checkout дал CRLF.
  Исправлено в `2d6c692` (`fix(phase-4): нормализовать CRLF в web-тестах для
  Windows CI`): в `web/phase4_ui_test.go` добавлены `phase4NormalizeEOL`/
  `phase4ReadFile` и `TestPhase4ReadNormalizesLineEndings`. Локально после
  фикса: `go test ./web -race -count=1` — exit 0 (включая имитацию CRLF
  checkout), `GOOS=windows go vet ./web` — exit 0, тест входа — exit 0.
  Финальный docs-коммит — только документация/HDAE после зелёного CI кода
  `2d6c692` (прецедент фазы 3).
- **CodeQL-фикс (`a1519f2`):** CodeQL на PR #108 для `a99d71d` дал 4 новых
  алерта в `scripts/acceptance/gui-phase4.cjs`: 3 high «cryptographically
  insecure random number Math.random() in a security context» на строке 697
  (суффиксы имён тестового сервера в O1/O2) и 1 notice «unused variable
  `combo`» на строке 364. В `a1519f2` (`fix(phase-4): crypto random вместо
  Math.random и чистка gui-phase4.cjs для CodeQL`): добавлен
  `const { randomBytes } = require("node:crypto");`, оба
  `Math.random().toString(36).slice(2, 6)` заменены на
  `randomBytes(3).toString("hex")`, неиспользуемая `combo` убрана; `Math.random`
  и `combo` в скрипте отсутствуют. `node --check scripts/acceptance/gui-phase4.cjs`
  — exit 0; 3 изолированных прогона `gui-phase4.cjs` на чистой панели
  `AUTH=off` — каждый `total 17, failed 0`, exit 0 (`gui-codeql-runs.log`).
  На `72f5610` (с CodeQL-фиксом) все проверки PR #108 зелёные: CodeQL pass,
  0 аннотаций («No new alerts in code changed by this pull request»), analyze
  (go) и analyze (javascript-typescript) pass, CI jobs (windows/macos/verify/
  acceptance/lint/docs/secrets/web/docker/vuln) pass, review pass,
  mergeStateStatus CLEAN (actions runs 49774149544 / 49774150048). Локальный
  `make ci` на `72f5610` — exit 0, 843 с, `CI LOCAL OK` (lint 0 issues, gitleaks
  no leaks, все пакеты ok, docs-check ok, version-pins PASS;
  `make-ci-codeql.log`).
- **O1-флейк `gate.sh --full` и фикс `9826ad2`:** локальный
  `bash scripts/gate.sh --full` на `72f5610` — exit 1, 566 с: упал только
  `gui-phase4.cjs` O1 (`сохранение сервера: диалог не закрылся`, `saveSrvWait`
  9s timeout, `#srv-err` hidden); остальные 16 GUI-шагов и `panel.cjs` 40/0/0
  прошли, gofmt/build/vet/race/docs-check/version-pins/sandbox-e2e прошли;
  deploy-matrix не запускался из-за обрыва ворот (`gate-full-codeql.log`).
  В `9826ad2` (`fix(phase-4): надёжное сохранение сервера в O1 и диагностика
  таймаутов gui-phase4`) изменён только `scripts/acceptance/gui-phase4.cjs`:
  `saveSrvWait` заменён на `saveSrv` + `srvDiag` — ожидание видимой
  `#srv-save:not([disabled])`, `waitForResponse` на POST /api/servers или PUT
  /api/servers/... вместе с кликом (30 с), затем ожидание закрытия диалога или
  видимой `#srv-err`/`#errbar` (15 с), реальные ошибки по-прежнему валят шаг с
  диагностикой; добавлено ожидание `#srv-new` после goto; все 8 сохранений O1
  идут через `saveSrv`. `node --check scripts/acceptance/gui-phase4.cjs` —
  exit 0; 5 изолированных прогонов — каждый `total 17, failed 0`, exit 0
  (`gui-o1-stability.log`). Полные `make ci` + `gate.sh --full` на новом HEAD
  `9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL на новом HEAD
  перепроверяются validator — не заявляются зелёными.
- **Фокусные тесты и синтаксис:** `go test ./web ./internal/manager -race
  -count=1` — exit 0 (`web` 1.248s, `internal/manager` 128.692s); `node
  --check web/app.js`, `node --check scripts/acceptance/gui-phase4.cjs`,
  `bash -n scripts/gate.sh`, `git diff --check` — exit 0
  (`validator-focused.log`, `final-cleanup.log`).
- **`bash scripts/gate.sh --full`** — exit 0, 556 с, `GATE OK (full)`: gofmt/
  build/vet ок; `go test ./... -race -count=1 -p 1` все пакеты ok; docs-check
  ok; version-pins PASS; sandbox-e2e 14/14 (`ИТОГ: все проверки прошли`);
  приёмка панели `panel.cjs` с `ACC_DAP`: `{"total":40,"skipped":0,"failed":0,
  "failedList":[]}`; `gui-phase4.cjs`: `{"total":17,"failed":0,
  "failedList":[]}`; deploy-matrix 23/0 (`23 проверок прошло, 0 провалено`,
  `DEPLOY MATRIX OK`). Прогон сделан на дереве до финальной comment-only
  правки `//nolint:gosec` (см. ниже); финальный `make ci` прогнал полный
  набор тестов/lint/docs-check/version-pins уже после неё.
- **`make ci`:** первый прогон — exit 2, 29 с: gosec G101 на
  `internal/manager/ui.go:47` (русские подписи входа); добавлен comment-only
  `//nolint:gosec // G101: localized sign-in UI labels, not credentials`.
  Повтор — exit 2, 451 с: `golangci-lint` 0 issues, gitleaks 1005 коммитов
  `no leaks found`, но одиночный тайминг-флейк `TestSandboxCallTimeout`
  (`2.816473338s` > 2.5 с, не связан с правкой). Изолированный
  `go test ./internal/mcpserver -run TestSandboxCallTimeout -race -count=1` —
  exit 0 (3.279s). Финальный `make ci` — exit 0, 440 с, `GATE OK` / `CI LOCAL
  OK`: golangci-lint v2.15.0 `0 issues.`, gitleaks 1005 коммитов `no leaks
  found`, весь `go test ./... -race -count=1 -p 1` ok (24 пакета, включая
  `internal/mcpserver` 70.404s и `web` 1.241s), docs-check ok, version-pins
  PASS. Полный набор приёмки остаётся за `gate-full.log` (
  `make-ci.log`, `make-ci-rerun.log`, `make-ci-rerun2.log`,
  `sandbox-timeout-isolated.log`).
- **Стабильность приёмки:** `panel.cjs` — 10 изолированных прогонов, все
  exit 0, каждый `total 40, skipped 0, failed 0`, 56–61 с
  (`panel-stability-summary.txt`, `panel-run-*.log`); `gui-phase4.cjs` — 3
  изолированных прогона, все exit 0, каждый `total 17, failed 0`, 49 с
  (`gui-stability-summary.txt`, `gui-run-*.log`).
- **RU/a11y-скан:** 28 аудитов маршрут×вьюпорт (13 RU-маршрутов на 1280 и
  390 плюс EN), 0 fails (`scan-report.json`, `scan.log`): `<html lang="ru">`,
  один видимый `h1`, `<main id="content">`, skip-link, `#errbar role="alert"`,
  без горизонтального переполнения, без pageerror/console error; 40
  эвристических RU-хитов — все технические идентификаторы/данные. Клавиатура:
  skip-link с видимым фокусом, все элементы таб-порядка с `:focus-visible`,
  стрелки меню и `Escape` возвращают фокус, диалог держит фокус. Мобильные
  390 px: вкладки прокручиваются с тонкой видимой полосой 5 px, KPI без
  переносов, статусбар статичен и не перекрывает контент (`footerTop=814`,
  `mainBottom=814`), имя инструмента в статистике видно целиком.
- **Вход и истечение сессии:** панель с паролем — 61/61 проверок, `fails: []`,
  8 скриншотов (`login-report.json`, `login.log`): `/login` EN/RU в тёмной и
  светлой схеме, приоритет `?lang`/скрытого `lang`/`Accept-Language`, неверный
  и пустой вход — локализованный HTML с `role=alert`, живое истечение сессии
  после удаления cookie в RU/EN показывает экран с алертом, старый дашборд
  убран, ссылка ведёт на `/login`; pageerror нет (в console errors только
  ожидаемые `Failed to load resource` 401/400 от намеренно неверных/пустых
  входов).
- **Скриншоты:** 19 PNG (11 скана + 8 входа) в `shots/`; сравнение с прежним
  каталогом сверки — видимых регрессий нет, исправления видны
  ([C5](checkpoints/C5-phase-4-gui.md)).
- **Мутации:** `mutation.log` — 34 записи (M01–M32; M17/M18 помечены
  `SUPERSEDED`, браузерные M30/M31 дублируют статические), у всех
  `RESULT: caught`, финальная метка `ALL_MUTATIONS_CAUGHT_AND_RESTORED`;
  браузерные M22/M30/M31 ловят истечение экрана и OAuth-маску в живом
  бинарнике.
- **Ревью:** paladin — первый вердикт PASS WITH FINDINGS (5 LOW: 1–3
  исправлены, 4 — прежнее поведение backend с литеральным `***` на прямом
  `POST`, отмечено риском, 5 — край ссылки `/login` в proxy-only, отмечено
  риском), перепроверено arbiter; arbiter — сначала CHANGES REQUIRED (очистка/
  `disabled` OAuth, сырой JSON на `429` формы входа, экран истечения/pollAuth),
  после правок повторный вердикт PASS / ready to merge (minor fallback-текст
  исправлен, журнал мутаций обновлён M30–M32); proctor — сначала GAPS FOUND,
  повторная оценка PASS (`gui-phase4` подключён в `gate.sh --full`, тесты
  OAuth undefined, тесты 429 формы, мутации браузера M22/M30/M31; остаточные
  неблокирующие: CI-job `acceptance` пока не запускает `gui-phase4` —
  кандидат фазы 5, в скриптах есть фиксированные паузы).
- **Документация и спеки:** `bash scripts/docs-check.sh` — exit 0 (`links
  resolve`, `no personal paths`, `no orphans`, `language parity`, `anchors
  (31)`, `doc freshness`); `openspec validate --all` — exit 0 (20 passed,
  0 failed, только штатные предупреждения о длинных требованиях);
  `node scripts/codemap.mjs changes --root ./` — `No changes detected.`;
  `git diff --check` — exit 0.

## Не-цели

Изменение контракта API и статусов `/api/login` для JSON-клиентов, а также
контракта `POST`/`PUT /api/servers` (блок `oauth` и его поля уже существуют;
меняется только форма панели); изменение `SKILL.md` и MCP-описания
`mcprig-usage`; новые фичи вне GUI/UX и доступности фазы 4; релиз, тег и
публикация не выпускаются; `panel.cjs` не переписывается, только подключается
новая приёмка.

## Приёмка

Правки покрыты регрессионными тестами (`web/phase4_ui_test.go`,
`internal/manager/login_ui_test.go`) и mutation/browser-свидетельствами во
внешнем каталоге фазы; `gui-phase4.cjs` покрывает истечение сессии, разметку и
доступность, поиск инструментов, меню оформления, таблицу скиллов и
одобрение в демо, 390 px, OAuth-форму и паритет демо-режима. Ревью arbiter/
paladin/proctor закрыты (см. выше и
[checkpoints/C5-phase-4-gui.md](checkpoints/C5-phase-4-gui.md)).

## Открытые

- Коммиты `3d6e8f7` → `776a9b3` → `2d6c692` → `a99d71d` → `a1519f2` →
  `72f5610` → `9826ad2` в ветке `openchamber/phase-4-gui` и PR
  [#108](https://github.com/akrhin/mcprig/pull/108) в `dev` созданы; PR открыт
  и не смержен. Финальный docs-коммит (docs-only) ещё не сделан; после него
  дерево чистое (проверяет оркестратор/lead). На новом HEAD `9826ad2`
  (+ docs-коммит) полные локальные ворота и финальные PR CI/CodeQL
  перепроверяются (статус — в PR #108, пока не заявляются зелёными). Мерж,
  тег/релиз (не выпускаются) и уборка worktree — за lead.
- Известные остаточные риски: прямой `POST /api/servers` с
  `oauth.clientSecret: "***"` сохраняет `***` буквально (прежнее поведение
  backend, контракт не менялся; форма нового сервера его не шлёт); у
  `startAuth` нет `catch` — отказ POST запуска авторизации не показывается
  плашкой; в proxy-only режиме страница `/login` отвечает `404`, поэтому
  ссылка с экрана истёкшей сессии ведёт на `404`; одиночный тайминг-флейк
  `TestSandboxCallTimeout` (2.816s > 2.5s) на первом повторе `make ci`
  (изолированный прогон и финальный `make ci` зелёные); CI-job `acceptance`
  пока не запускает `gui-phase4.cjs` (кандидат фазы 5).
- Свидетельства мутаций/прогонов — во внешнем каталоге свидетельств фазы (вне
  репозитория); в документации только перечень тестов и факты логов.
