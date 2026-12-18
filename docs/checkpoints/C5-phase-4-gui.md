# C5 — Фаза 4: GUI/UX и доступность панели

- **Дата:** 2026-12-16
- **Этап:** фаза 4 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-4-gui`, база `dev` `d3e95fc`; `3d6e8f7`
  (`fix(phase-4): GUI/UX и доступность панели, OAuth-поля формы, тесты и
  приёмка`) → `776a9b3` (docs/HDAE/PR #108) → `2d6c692` (`fix(phase-4):
  нормализовать CRLF в web-тестах для Windows CI`) → `a99d71d` (docs: Windows
  CI-фикс, зелёный CI run 49765048790 и финальные ссылки) → `a1519f2`
  (`fix(phase-4): crypto random вместо Math.random и чистка gui-phase4.cjs для
  CodeQL`) → `72f5610` (docs(phase-4): CodeQL-фикс a1519f2 и обновление HDAE) →
  `9826ad2` (`fix(phase-4): надёжное сохранение сервера в O1 и диагностика
  таймаутов gui-phase4`) + финальный docs-коммит (docs-only; хэш не фиксируется
  до коммита). PR [#108](https://github.com/akrhin/mcprig/pull/108) в `dev`
  открыт, не смержен; на `72f5610` проверки PR #108 все зелёные (CodeQL pass
  0 аннотаций, analyze go/js pass, CI jobs windows/macos/verify/acceptance/lint/
  docs/secrets/web/docker/vuln pass, review pass, mergeStateStatus CLEAN,
  actions runs 49774149544 / 49774150048) и локальный `make ci` — exit 0,
  843 с, `CI LOCAL OK`; локальный `gate.sh --full` на `72f5610` — exit 1,
  566 с только на O1-флейке `gui-phase4.cjs`, исправлено `9826ad2` (focused
  `gui-phase4.cjs` ×5 — `17/0`, exit 0); полные локальные ворота на новом HEAD
  `9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL перепроверяются validator —
  не заявляются зелёными; мерж, тег/релиз (не выпускаются) и уборка worktree —
  за lead
- **Статус:** завершена; на `72f5610` проверки PR #108 и `make ci` зелёные, а
  `gate.sh --full` упал только на O1-флейке, исправленном в `9826ad2`; полные
  локальные ворота на новом HEAD `9826ad2` (+ docs-коммит) и финальные PR
  CI/CodeQL перепроверяются validator (PR #108, пока не заявляются зелёными);
  ревью закрыты; предыдущая фаза — [C4](C4-phase-3-platforms.md)

## Что сделано

- **Истечение сессии** (`web/app.js`: `get()` `:1592`, `send()` `:1633`,
  `expireSession()` `:2210`, `sessionErr()` `:2261`, `renderExpired()` `:2198`,
  `fail()` `:2268`, `every()` `:6278`; `web/app.css`
  `html.session-expired-shell .app`): `401` из `get()`/`send()` или тело
  `{"login":true}` останавливает таймеры состояния/здоровья/опроса, закрывает
  диалоги и очищает их поля, сбрасывает наборы/серверы/ключи/рельс, прячет
  статусбар/скрим/эндпоинт и показывает экран `#session-expired` с `h1` и
  ссылкой **Войти** на `/login` (`Session expired — sign in again` /
  `Сессия истекла — войдите снова`); сырой `HTTP 401` подавляется, поздние
  ответы/клики/`route()`/`relang()` защищены `st.expired`, `pollAuth`
  останавливается, панель `/login` сама не запрашивает. Тест
  `TestPhase4SessionExpiry` (`web/phase4_ui_test.go`), браузерные S1–S4,
  мутации M01–M02, M22–M24.
- **`/login`** (`internal/manager/ui.go`: `loginData` `:23`, `loginTexts` `:34`,
  `acceptLanguage` `:69`, `loginLang` `:117`, `loginPageData` `:129`,
  `loginTemplate` `:150`, comment-only `//nolint:gosec` `:47`;
  `internal/manager/api.go`: `handleLoginPage` `:650`, `handleLogin` `:674`):
  серверный HTML без JS/CSP-изменений, `prefers-color-scheme` (тёмная/светлая),
  EN/RU по `?lang`, скрытому `lang` в POST и `Accept-Language` (веса `q`,
  русский при равенстве), `<html lang>`, skip-link на `<main>`, `role="alert"`,
  `:focus-visible`, поля и кнопка 40 px; все ошибки формы — локализованный HTML
  (пустое поле `400`, битая форма `400`, тело > 1 МиБ `413`, неверный пароль
  `401`, очередь scrypt `429` `Retry-After: 5`, лимит по IP `429` с
  `Retry-After`), JSON-клиенты сохраняют прежние тела и статусы. Тесты
  `TestLoginPageLocalizationThemeAndA11y`, `TestLoginFormErrorsStayLocalized`,
  `TestLoginBlockedFormStaysLocalizedHTML`,
  `TestLoginMalformedAndOversizedFormStayLocalizedHTML`,
  `TestLoginBusyQueueFormLocalizedHTML` (`internal/manager/login_ui_test.go`),
  мутации M03–M05, M20–M21.
- **OAuth в форме сервера** (`web/index.html` fieldset `#sf-oauth`
  `data-when="http"`; `web/app.js`: `fillSrv` `:3395`, `collectSrv` `:3457`,
  `mockServer` `:1709`, `mockServersOut` `:1701`, `mockServerErr` `:1662`,
  `mockSend` `:1730`): поля `disabled`, `callbackPort`, `redirectUrl`,
  `clientId`, `clientSecret`, `scopes` через запятую; только для `http`;
  на правке `clientSecret` — `***`, пустое поле/`***` при активном другом поле
  шлют `***`, очистка всех полей у существующего сервера с `oauth` шлёт
  `oauth: null`, у `stdio` блок не отправляется; новый сервер литеральные `***`
  не шлёт; демо-режим повторяет полевые правила `ParseOAuth` и маску. Бэкенд
  `parseServer` может принять `oauth` и у `stdio`-сервера, но форма его не
  шлёт, а `/authorize` отклоняет не-`http` (отражено в `docs/en|ru/panel.md`).
  API-контракт не менялся. Тесты `TestPhase4A11yMobileAndOAuth`, O1/O2 в
  `gui-phase4.cjs`, мутации M17–M19, M25–M28, M30–M32.
- **Скиллы и поиск инструментов** (`web/app.css`: fixed-колонки
  `#skills-table, #skills-lock-table` на 100 %, `.cell-reason { min-width: 0 }`;
  `web/index.html` `id="skills-table"`, `#skills-lock-table`, `#tools-q`;
  `web/app.js`: `renderSkills` `:5035` — локализованное описание вшитого
  `mcprig-usage` ключом `skills.mcprigUsageDesc` без правки `SKILL.md`/MCP,
  `mockSend` — одобрение скиллов `{server,skill}`/`{all:true}`, `renderTools`
  `:4392` — поиск по инструменту/серверу вместе с фильтром сервера,
  `openTools` `:4439` сбрасывает поиск). Тесты
  `TestPhase4SkillsLayoutAndDescription`, `TestPhase4MockSkillsApprove`,
  `TestPhase4ToolsSearch`; K1/K2/T1, M06–M07, M10, M14–M16.
- **Доступность и 390 px** (`web/index.html`: `#errbar role="alert"`, `h1` у
  `#host-h`, `#sets-h`, `#stats-h`, `#all-srv-h`, `#vars-h`; `web/app.css` и
  `web/win98.css`: стили `h1`, статичный статусбар, видимая тонкая полоса
  прокрутки `.pagenav`/`.tabs` 5 px, `.kpis` — сетка 2 колонки без переносов,
  перенос имён в статистике; `web/app.js`: `#theme-menu` стрелки
  `ArrowUp`/`ArrowDown` по видимым пунктам, `Escape` возвращает фокус на
  `#theme-btn`). Тест `TestPhase4A11yMobileAndOAuth`; A1/A2/G1/M1/Z1–Z3,
  M08–M09, M11–M13, M15–M16.
- **Приёмка** (`scripts/acceptance/gui-phase4.cjs` — 17 проверок, обязательный
  `ACC_BASE`, без `ACC_DAP`; `scripts/gate.sh` — запуск после `panel.cjs` в
  `--full`): тест `TestPhase4GateWiresGUIAcceptance`, мутация M29.
- **Документация:** EN/RU `docs/en|ru/panel.md`, `docs/en|ru/dev/development.md`,
  `scripts/acceptance/README.md`, `CHANGELOG.md`/`CHANGELOG.ru.md`,
  `docs/anchors.txt` (40 шагов), `openspec/specs/panel-auth/spec.md`
  (локализованная HTML-ошибка формы), кодемапы `web/codemap.md`,
  `internal/manager/codemap.md`, `codemap.md`; внутренние:
  [решение 0005](../decisions/0005-phase-4-gui.md), этот checkpoint.
- **CI-фикс Windows CRLF (`2d6c692`).** GitHub CI run 49762223505 на
  `776a9b3` — 10/11 jobs success, упал только windows: `web/phase4_ui_test.go`
  ожидал LF при CRLF checkout. В `web/phase4_ui_test.go` добавлены
  `phase4NormalizeEOL`/`phase4ReadFile` и `TestPhase4ReadNormalizesLineEndings`;
  коммит `2d6c692` (`fix(phase-4): нормализовать CRLF в web-тестах для Windows
  CI`). Локально: `go test ./web -race -count=1` — exit 0 (включая имитацию
  CRLF checkout), `GOOS=windows go vet ./web` — exit 0, тест входа — exit 0.
  Новый GitHub CI run
  [49765048790](https://github.com/akrhin/mcprig/actions/runs/49765048790) на
  `2d6c692` — success, все 11 jobs: windows 5m2s, macos 7m10s, acceptance
  1m35s, lint, docs, secrets, verify, web, docker, vuln и др. Финальный
  docs-коммит — docs-only после зелёного CI кода `2d6c692` (прецедент фазы 3).
- **CodeQL-фикс (`a1519f2`).** CodeQL на PR #108 для `a99d71d` дал 4 новых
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
  Новый CI/CodeQL-статус на `a1519f2` отслеживается в PR #108 и пока не
  заявляется зелёным; полные `make ci` + `gate.sh --full` на HEAD `a1519f2`
  (+ docs-коммит) перепроверяются validator.
- **O1-флейк `gate.sh --full` и фикс `9826ad2`.** Локальный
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
- **Проверки `72f5610`:** PR #108 checks все зелёные — CodeQL pass, 0 аннотаций
  («No new alerts in code changed by this pull request»), analyze (go) и analyze
  (javascript-typescript) pass, CI jobs windows/macos/verify/acceptance/lint/
  docs/secrets/web/docker/vuln pass, review pass, mergeStateStatus CLEAN
  (actions runs 49774149544 / 49774150048); локальный `make ci` — exit 0,
  843 с, `CI LOCAL OK` (lint 0 issues, gitleaks no leaks, все пакеты ok,
  docs-check ok, version-pins PASS; `make-ci-codeql.log`).

## Финальные ворота (2026-12-16)

| Команда | rc | Время | Итог |
|---|---|---|---|
| `go test ./web ./internal/manager -race -count=1` | 0 | — | `web` 1.248s, `internal/manager` 128.692s; `node --check` обоих JS, `bash -n scripts/gate.sh`, `git diff --check` — exit 0 (`validator-focused.log`, `final-cleanup.log`) |
| `bash scripts/gate.sh --full` | 0 | 556 с | `GATE OK (full)`: все пакеты ok; docs-check ok; version-pins PASS; sandbox-e2e 14/14; `panel.cjs` с `ACC_DAP` `{"total":40,"skipped":0,"failed":0}`; `gui-phase4.cjs` `{"total":17,"failed":0}`; deploy-matrix `23 проверок прошло, 0 провалено` (`DEPLOY MATRIX OK`). На дереве до comment-only `//nolint:gosec` |
| `make ci` (первый) | 2 | 29 с | gosec G101 `internal/manager/ui.go:47` (русские подписи входа) → добавлен comment-only `//nolint:gosec // G101: localized sign-in UI labels, not credentials` |
| `make ci` (повтор) | 2 | 451 с | golangci-lint 0 issues, gitleaks 1005 коммитов `no leaks found`, но одиночный тайминг-флейк `TestSandboxCallTimeout` (удержание `2.816473338s` > 2.5 с), не связан с правкой |
| `go test ./internal/mcpserver -run TestSandboxCallTimeout -race -count=1` | 0 | 3.279s | изолированный прогон зелёный (`sandbox-timeout-isolated.log`) |
| `make ci` (финальный, после nolint) | 0 | 440 с | `GATE OK` / `CI LOCAL OK`: golangci-lint v2.15.0 `0 issues.`; gitleaks 1005 коммитов `no leaks found`; все 24 пакета `go test ./... -race -count=1 -p 1` ok (включая `internal/mcpserver` 70.404s, `web` 1.241s); docs-check ok; version-pins PASS (`make-ci.log`, `make-ci-rerun.log`, `make-ci-rerun2.log`) |
| `go test ./web -race -count=1` (после CRLF-фикса), `GOOS=windows go vet ./web` | 0 | — | включая имитацию CRLF checkout; тест входа — exit 0 |
| GitHub CI run 49762223505 (`776a9b3`) | — | — | 10/11 jobs success; windows упал в `web/phase4_ui_test.go` (ожидался LF, checkout дал CRLF) |
| GitHub CI run 49765048790 (`2d6c692`) | success | — | все 11 jobs success: windows 5m2s, macos 7m10s, acceptance 1m35s, lint, docs, secrets, verify, web, docker, vuln и др.; https://github.com/akrhin/mcprig/actions/runs/49765048790 |
| CodeQL на PR #108 (`a99d71d`) | fail | — | 4 новых алерта в `scripts/acceptance/gui-phase4.cjs`: 3 high `Math.random` на строке 697 (O1/O2) и 1 notice unused `combo` на строке 364 |
| фикс `a1519f2`: `node --check scripts/acceptance/gui-phase4.cjs`, 3 изолированных `gui-phase4.cjs` на чистой `AUTH=off` панели | 0 | — | `Math.random`/`combo` отсутствуют; каждый прогон `{"total":17,"failed":0}`, exit 0 (`gui-codeql-runs.log`) |
| GitHub PR #108 checks на `72f5610` | success | — | CodeQL pass, 0 аннотаций («No new alerts in code changed by this pull request»); analyze (go) + analyze (javascript-typescript) pass; CI jobs windows/macos/verify/acceptance/lint/docs/secrets/web/docker/vuln pass; review pass; mergeStateStatus CLEAN; actions runs 49774149544 / 49774150048 |
| `make ci` на `72f5610` | 0 | 843 с | `CI LOCAL OK`: lint 0 issues, gitleaks no leaks, все пакеты ok, docs-check ok, version-pins PASS (`make-ci-codeql.log`) |
| `gate.sh --full` на `72f5610` | 1 | 566 с | упал только `gui-phase4.cjs` O1: «сохранение сервера: диалог не закрылся» (`saveSrvWait` 9s timeout, `#srv-err` hidden); остальные 16 GUI-шагов и `panel.cjs` 40/0/0 прошли, gofmt/build/vet/race/docs-check/version-pins/sandbox-e2e прошли; deploy-matrix не запускался из-за обрыва ворот (`gate-full-codeql.log`) |
| фикс `9826ad2`: `node --check scripts/acceptance/gui-phase4.cjs`, 5 изолированных `gui-phase4.cjs` на чистой `AUTH=off` панели | 0 | — | `saveSrv`/`srvDiag` вместо `saveSrvWait`; каждый прогон `{"total":17,"failed":0}`, exit 0 (`gui-o1-stability.log`) |
| `panel.cjs`, 10 изолированных прогонов | 0 | 56–61 с | каждый `{"total":40,"skipped":0,"failed":0}` (`panel-stability-summary.txt`, `panel-run-*.log`) |
| `gui-phase4.cjs`, 3 изолированных прогона | 0 | 49 с | каждый `{"total":17,"failed":0,"failedList":[]}` (`gui-stability-summary.txt`, `gui-run-*.log`) |
| `bash scripts/docs-check.sh` | 0 | — | `links resolve`, `no personal paths`, `no orphans`, `language parity`, `anchors (31)`, `doc freshness` |
| `openspec validate --all` | 0 | — | 20 passed, 0 failed (штатные предупреждения о длинных требованиях) |
| `node scripts/codemap.mjs changes --root ./` | 0 | — | `No changes detected.` |
| `git diff --check` | 0 | — | без вывода |

Свидетельства — во внешнем каталоге свидетельств фазы (вне репозитория).
Полные локальные ворота (`make ci` + `gate.sh --full`) на новом HEAD `9826ad2`
(+ docs-коммит) и финальные PR CI/CodeQL на новом HEAD перепроверяются
validator; их результат не заявляется зелёным.

## RU/a11y-скан, вход и скриншоты

- **Скан:** `scan-report.json`/`scan.log` — 28 аудитов маршрут×вьюпорт
  (13 RU-маршрутов на 1280 и 390 плюс EN), `fails: []`: `<html lang="ru">`,
  ровно один видимый `h1`, `<main id="content">`, skip-link, `#errbar
  role="alert"`, без переполнения, без pageerror/console error; 40
  эвристических RU-хитов — все технические идентификаторы/данные (не
  перевод). Клавиатура: skip-link с видимым фокусом, все элементы
  таб-порядка с `:focus-visible`, стрелки меню (`default`↔`win98`), `Escape`
  возвращает фокус на `theme-btn`, диалог держит фокус и возвращает его на
  кнопку. Мобильные 390 px: вкладки `scrollable: true`, `scrollbar-width:
  thin`, webkit height `5px`, KPI без переносов, статусбар `position: static`
  (`footerTop=814`, `mainBottom=814`, `overlaps: false`), имя инструмента в
  статистике переносится (`statsAllNotClipped: true`, первая строка
  `docker_ps · portainer`).
- **Вход и сессия:** панель с паролем — `login.log`/`login-report.json`:
  `checks: 61`, `passCount: 61`, `fails: []`, 8 скриншотов. `/login` EN/RU в
  тёмной и светлой схеме (точные цвета), приоритет `?lang`/скрытого `lang`/
  `Accept-Language` с весами, неверный и пустой вход — локализованный HTML с
  `role=alert`, живое истечение сессии после удаления cookie в RU/EN —
  экран с алертом, старый дашборд убран, ссылка `/login`; в `errors` только
  ожидаемые `Failed to load resource` 401/400 от намеренно неверных/пустых
  входов, pageerror нет.
- **Скриншоты:** 19 PNG в `shots/` (11 скана: `ru-desktop-*`, `en-desktop-home`,
  `ru-mobile-*`; 8 входа: `login-en/ru-dark/light/wrong`, `expired-en/ru`);
  сравнение с прежним каталогом сверки — видимых регрессий нет, исправления
  видны.

## Мутации

`mutation.log` — 34 записи (M01–M32; M17/M18 помечены `SUPERSEDED`, браузерные
M30/M31 дублируют статические), у всех `RESULT: caught` (34/34), финальная
метка `ALL_MUTATIONS_CAUGHT_AND_RESTORED`, ранее
`ROUND2_ALL_MUTATIONS_CAUGHT_AND_RESTORED`. Покрытие: SPA (M01–M02, M22–M24),
`/login` и ошибки формы (M03–M05, M20–M21), скиллы (M06–M07, M14), мобильные
и доступность (M08–M09, M11–M13, M15–M16), поиск (M10), OAuth (M17–M19,
M25–M28, M30–M32), ворота приёмки (M29); браузерные M22/M30/M31 ловят экран
истечения и OAuth-маску в пересобранном бинарнике.

## Ревью и приёмка

- **arbiter (раунд-1 CHANGES REQUIRED):** очистка/`disabled` OAuth, сырой
  JSON на `429` формы входа, экран истечения и остановка `pollAuth` —
  исправлено (M20–M24, M27); повторное ревью — **PASS / ready to merge**
  (minor fallback-текст исправлен, журнал мутаций обновлён M30–M32).
- **paladin (раунд-1 PASS WITH FINDINGS, 5 LOW, high/critical нет):** 1–3
  исправлены; 4 — прежнее поведение backend: прямой `POST /api/servers` с
  `oauth.clientSecret: "***"` сохраняет литерал `***` (отмечено риском);
  5 — в proxy-only режиме ссылка `/login` на экране истёкшей сессии ведёт на
  `404` (отмечено риском); перепроверено arbiter.
- **proctor (раунд-1 GAPS FOUND → повторная оценка PASS):** `gui-phase4`
  подключён в `gate.sh --full`, добавлены тесты OAuth undefined, тесты `429`
  формы, мутации браузера M22/M30/M31; остаточные неблокирующие — CI-job
  `acceptance` пока не запускает `gui-phase4.cjs` (кандидат фазы 5) и
  фиксированные паузы в скриптах.
- **gosec G101:** comment-only `//nolint:gosec // G101: localized sign-in UI
  labels, not credentials` в `internal/manager/ui.go:47`; lint-cleanup —
  `golangci-lint` 0 issues.

## Риски и открытые

- Прямой `POST /api/servers` с `oauth.clientSecret: "***"` по-прежнему
  сохраняет литерал `***` (прежнего значения нет); форма нового сервера его не
  шлёт, на `PUT` маска сохраняет секрет. Контракт не менялся.
- `/login` не имеет переключателя темы/языка в разметке: тема — только
  `prefers-color-scheme`, язык — `?lang`/скрытое поле/`Accept-Language`.
- `startAuth` без `catch`: отказ POST запуска авторизации не показывается
  плашкой (неблокирующий остаток).
- Proxy-only режим: `/login` отвечает `404` (ссылка с экрана истёкшей сессии
  ведёт на `404`).
- `TestSandboxCallTimeout` — одиночный тайминг-флейк (2.816s > 2.5s) в одном
  повторе `make ci`; изолированный прогон и финальный `make ci` зелёные.
- CI-job `acceptance` пока не запускает `gui-phase4.cjs`; фиксированные паузы
  в скриптах приёмки — неблокирующе, кандидаты дальнейших улучшений.
- Код закоммичен (`3d6e8f7` → `776a9b3` → `2d6c692` → `a99d71d` → `a1519f2` →
  `72f5610` → `9826ad2`), PR
  [#108](https://github.com/akrhin/mcprig/pull/108) в `dev` открыт и не
  смержен. На `72f5610` проверки PR #108 все зелёные (CodeQL pass, 0 аннотаций,
  analyze go/js pass, CI jobs pass, review pass, mergeStateStatus CLEAN, actions
  runs 49774149544 / 49774150048) и `make ci` — exit 0, 843 с, `CI LOCAL OK`;
  `gate.sh --full` на `72f5610` — exit 1, 566 с только на O1-флейке, исправлено
  `9826ad2` (focused `gui-phase4.cjs` ×5 — `17/0`, exit 0). Полные локальные
  ворота на новом HEAD `9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL
  перепроверяются (статус — в PR #108, пока не заявляются зелёными).
  Финальный docs-коммит (docs-only, эти записи HDAE) ещё не сделан; после него
  дерево чистое (проверяет оркестратор/lead). Мерж, тег/релиз (не выпускаются)
  и уборка worktree — за lead.
