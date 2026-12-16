# 0005 — Фаза 4: GUI/UX и доступность панели

- **Дата:** 2026-12-16
- **Статус:** принято, реализовано; на `72f5610` проверки PR #108 все зелёные
  (CodeQL pass, 0 аннотаций, analyze go/js pass, CI jobs windows/macos/verify/
  acceptance/lint/docs/secrets/web/docker/vuln pass, review pass,
  mergeStateStatus CLEAN, actions runs 49774149544 / 49774150048) и локальный
  `make ci` — exit 0, 843 с, `CI LOCAL OK` (`make-ci-codeql.log`); локальный
  `gate.sh --full` на `72f5610` — exit 1, 566 с только на O1-флейке
  `gui-phase4.cjs`, исправлено `9826ad2` (focused `gui-phase4.cjs` ×5 — `17/0`,
  exit 0). Полные локальные ворота на новом HEAD `9826ad2` (+ docs-коммит) и
  финальные PR CI/CodeQL перепроверяются validator — не заявляются зелёными.
  Ветка `openchamber/phase-4-gui`: `3d6e8f7` (`fix(phase-4): GUI/UX и
  доступность панели, OAuth-поля формы, тесты и приёмка`) → `776a9b3`
  (docs/HDAE/PR #108) → `2d6c692` (`fix(phase-4): нормализовать CRLF в
  web-тестах для Windows CI`) → `a99d71d` (docs: Windows CI-фикс, зелёный CI
  run 49765048790 и финальные ссылки) → `a1519f2` (`fix(phase-4): crypto random
  вместо Math.random и чистка gui-phase4.cjs для CodeQL`) → `72f5610`
  (docs(phase-4): CodeQL-фикс a1519f2 и обновление HDAE) → `9826ad2`
  (`fix(phase-4): надёжное сохранение сервера в O1 и диагностика таймаутов
  gui-phase4`) + финальный docs-коммит (docs-only; хэш не фиксируется до
  коммита). PR [#108](https://github.com/akrhin/mcprig/pull/108) в `dev` открыт,
  не смержен; тег и релиз не выпускаются.
- **Провенанс:** решения владельца — `human-set`; разметка/локализация/форма и
  приёмка — `agent-proposed`; регрессионные тесты и наблюдаемое поведение —
  `fixed-by-test`
- **Ветка:** `openchamber/phase-4-gui` (база `dev` `d3e95fc`; `3d6e8f7` →
  `776a9b3` → `2d6c692` → `a99d71d` → `a1519f2` → `72f5610` → `9826ad2` +
  финальный docs-коммит)
- **План:** план исправления аудита 2026-12-15, фаза 4

## Контекст

Фазы 1–3 закрыли безопасность, целостность, жизненный цикл и платформы
([0002](0002-phase-1-security.md), [0003](0003-phase-2-integrity.md),
[0004](0004-phase-3-platforms.md)). В панели оставались разрывы UX и
доступности:

- истёкшая сессия приходила в SPA как сырая строка `HTTP 401`, старые данные и
  открытые диалоги оставались на экране, опрос продолжался;
- страница `/login` была только английской, без тёмной/светлой схемы, без
  ориентиров и без видимого фокуса, а ошибки формы не следовали языку
  страницы;
- блок `oauth` существовал в API и `servers.json`, но не был доступен в форме
  сервера;
- длинная ошибка на вкладке скиллов выталкивала кнопки действий за панель,
  вшитый `mcprig-usage` показывал английское описание в русском UI, одобрение
  скиллов в `?mock=1` не работало;
- на вкладке Tools не было поиска по имени, на узком экране вкладки/страницы
  скрывали полосу прокрутки, KPI рвались, имя инструмента в статистике
  обрезалось, у страниц не было одного `h1`, у `#errbar` — `role=alert`,
  меню оформления не обходилось стрелками, статусбар был `sticky` и накрывал
  контент.

## Решения

1. **Истечение сессии — явное состояние SPA.** `web/app.js`: `get()`
   (`web/app.js:1592`) и `send()` (`web/app.js:1633`) ловят `401` и тело
   `{"login":true}` и бросают `sessionErr()`; `expireSession()`
   (`web/app.js:2210`) останавливает таймеры (`every`, `web/app.js:6278`),
   закрывает диалоги и очищает их поля, сбрасывает наборы/серверы/ключи/рельс,
   прячет статусбар/скрим/эндпоинт и заменяет `#content` экраном
   `#session-expired` с `role="alert"`, `h1` и ссылкой **Войти** на `/login`;
   `fail()` (`web/app.js:2268`) подавляет сырую ошибку. `st.expired` защищает
   рендеры, загрузчики, `route()` и `relang()` (перерисовка сообщения при смене
   языка), `pollAuth` останавливается, поздние ответы отбрасываются. Панель
   сама `/login` не запрашивает — `MCPRIG_AUTH=off` не затрагивается.
   **Провенанс:** `human-set` (не показывать сырой 401, остановить опрос),
   `agent-proposed` (структура экрана), `fixed-by-test`
   (`TestPhase4SessionExpiry`, браузерные S1–S4 в `gui-phase4.cjs`, мутации
   M01–M02, M22–M24).
2. **`/login`: серверный HTML без JS, тема, язык и доступность.**
   `internal/manager/ui.go`: `loginTemplate` (`ui.go:150`), `loginTexts`
   (`ui.go:34`), `loginLang` (`ui.go:117`, `?lang` → скрытое поле `lang` при
   POST → `Accept-Language` с весами `q`, русский при равенстве),
   `acceptLanguage` (`ui.go:69`), `loginPageData` (`ui.go:129`). Тёмная/светлая
   палитра через `prefers-color-scheme`, `color-scheme`, `<html lang>`, skip
   link на `<main>`, `role="alert"` у ошибки, `:focus-visible`, поля и кнопка
   40 px; CSP не меняется (скриптов нет). `internal/manager/api.go`:
   `handleLoginPage` (`api.go:650`) и `handleLogin` (`api.go:674`) отдают
   локализованный HTML на все формы ошибок (пустое поле `400`, битая форма
   `400`, тело > 1 МиБ `413`, неверный пароль `401`, очередь scrypt `429` с
   `Retry-After: 5`, лимит по IP `429` с `Retry-After`), включая заблокированный
   адрес; JSON-клиенты получают прежние JSON-тела и статусы. Для русского
   блока `loginTexts` стоит comment-only `//nolint:gosec // G101: localized
   sign-in UI labels, not credentials` (`ui.go:47`), потому что gosec G101
   принял подписи формы за учётные данные. **Провенанс:** `human-set` (EN/RU,
   доступность, без JS/CSP), `agent-proposed` (порядок языков, разметка),
   `fixed-by-test`
   (`TestLoginPageLocalizationThemeAndA11y`, `TestLoginFormErrorsStayLocalized`,
   `TestLoginBlockedFormStaysLocalizedHTML`,
   `TestLoginMalformedAndOversizedFormStayLocalizedHTML`,
   `TestLoginBusyQueueFormLocalizedHTML`; мутации M03–M05, M20–M21).
3. **OAuth в форме сервера без изменения API.** `web/index.html` — fieldset
   `#sf-oauth` с `data-when="http"` (`oauthDisabled`, `oauthCallbackPort`,
   `oauthRedirectUrl`, `oauthClientId`, `oauthClientSecret`, `oauthScopes`);
   `web/app.js` `fillSrv` (`web/app.js:3395`) и `collectSrv`
   (`web/app.js:3457`): блок уходит только для `http`, при правке маска `***`
   или пустое поле при активном другом поле шлют `***` (сохранить секрет),
   очистка всех полей у существующего сервера с `oauth` шлёт `oauth: null`,
   у `stdio` блок не отправляется; новый сервер литеральные `***` секретом не
   шлёт. В `?mock=1` `mockServer`/`mockServersOut`/`mockServerErr`/`mockSend`
   повторяют полевые правила `config.ParseOAuth` (объект, `callbackPort`
   0–65535, `clientSecret` требует `clientId`), маску `***` и `http`-только
   проверку формы; бэкенд `parseServer` при этом принимает и может сохранить
   блок `oauth` и у `stdio`-сервера, а поток авторизации
   (`POST …/servers/<name>/authorize`) отклоняет не-`http` сервер — это
   отражено в `docs/en/panel.md` и `docs/ru/panel.md`. **Провенанс:**
   `human-set` (API не менять, секрет не светить), `agent-proposed` (набор
   полей и семантика `oauth: null`), `fixed-by-test`
   (`TestPhase4A11yMobileAndOAuth`, O1/O2 в `gui-phase4.cjs`, мутации
   M17–M19, M25–M28, M30–M32).
4. **Скиллы и поиск инструментов.** `web/app.css` задаёт
   `#skills-table, #skills-lock-table { table-layout: fixed }` и ширины колонок
   в сумме 100 %; `#skills-table .cell-reason { min-width: 0 }`; длинное
   описание/ошибка переносится внутри ячейки, кнопки действий остаются внутри
   `.tools-wrap`. `renderSkills` (`web/app.js:5035`) подменяет описание вшитого
   `mcprig-usage` ключом `skills.mcprigUsageDesc` в `DICT` (EN совпадает с
   `SKILL.md`, RU переведён) без правки `SKILL.md`/MCP. В демо `mockSend`
   обрабатывает `POST /api/sets/<id>/skills/approve` (`{server,skill}` и
   `{all:true}`), снимая `pending` и ставя `state: "ok"`. Вкладка Tools:
   `#tools-q` (`index.html`) и `renderTools` (`web/app.js:4392`) фильтруют по
   имени инструмента или сервера без учёта регистра вместе с фильтром
   **Server**; `openTools` (`web/app.js:4439`) сбрасывает запрос. **Провенанс:**
   `human-set` (не менять MCP-описание, починить переполнение), `agent-proposed`
   (ширины колонок, поиск), `fixed-by-test` (`TestPhase4SkillsLayoutAndDescription`,
   `TestPhase4MockSkillsApprove`, `TestPhase4ToolsSearch`; K1/K2/T1, M06–M07,
   M10, M14–M16 в `web/phase4_ui_test.go` и `gui-phase4.cjs`).
5. **Доступность и узкие экраны.** `index.html`: `#errbar role="alert"`,
   `h1` у пяти страниц (`#host-h`, `#sets-h`, `#stats-h`, `#all-srv-h`,
   `#vars-h`), стили `h1` в `app.css`/`win98.css`. `web/app.js`: стрелки
   `ArrowUp`/`ArrowDown` в `#theme-menu` ходят по видимым пунктам, `Escape`
   возвращает фокус на `#theme-btn`. `web/app.css`: статусбар без
   `sticky`/`fixed` (в потоке), у `.pagenav`/`.tabs` на мобильном видимая
   тонкая полоса прокрутки (5 px), `.kpis` — сетка `repeat(2, minmax(0, 1fr))`
   без переносов, имена инструментов в статистике переносятся
   (`white-space: normal; overflow-wrap: anywhere`). **Провенанс:** `human-set`
   (p1 доступности и мобильные 390 px), `agent-proposed` (конкретные правила),
   `fixed-by-test` (`TestPhase4A11yMobileAndOAuth`, A1/A2/G1/M1/Z1–Z3 в
   `gui-phase4.cjs`, мутации M08–M09, M11–M13, M15–M16).
6. **Приёмка.** `scripts/acceptance/gui-phase4.cjs` — 17 браузерных проверок
   (S1–S4 истечение сессии, A1–A2 разметка, G1 статусбар, T1 поиск, M1 меню,
   K1–K2 скиллы, Z1–Z3 мобильные 390 px, O1–O2 OAuth-форма и демо, W1 ошибки
   консоли), требует `ACC_BASE`, `ACC_DAP` не нужен; `scripts/gate.sh --full`
   запускает её на той же панели после `panel.cjs` (40 шагов). Стабильность:
  `panel.cjs` 10/10 прогонов (40/0, 56–61 с), `gui-phase4.cjs` 3/3 (17/0,
  49 с); RU/a11y-скан — 28 аудитов, 0 fails; вход — 61/61 проверок.
  **Провенанс:** `human-set` (ворота `--full`), `agent-proposed` (состав
  проверок), `fixed-by-test` (`TestPhase4GateWiresGUIAcceptance`, M29, прогоны
  17/0 и 40/0).
7. **Документация.** EN/RU `panel.md`, `dev/development.md`,
   `scripts/acceptance/README.md`, `CHANGELOG.md`/`CHANGELOG.ru.md`,
   `docs/anchors.txt` (40 шагов `panel.cjs`), `openspec/specs/panel-auth/spec.md`
   (сценарий локализованной HTML-формы), кодемапы `web/codemap.md`,
   `internal/manager/codemap.md`, корневой `codemap.md`. **Провенанс:**
   `human-set` (EN канон/RU зеркало), `agent-proposed` (тексты).
8. **Правки по ревью.** arbiter (первый раунд CHANGES REQUIRED): очистка/
   `disabled` OAuth (M27), сырой JSON на `429` формы входа (M20–M21), экран
   истечения и остановка `pollAuth` (M22–M24); повтор — PASS / ready to merge
   (minor fallback-текст исправлен, M30–M32). paladin (PASS WITH FINDINGS,
   5 LOW): 1–3 исправлены, 4 — прежнее поведение backend с литеральным `***`
   на прямом `POST`, отмечено риском, 5 — край ссылки `/login` в proxy-only
   режиме, отмечено риском; перепроверено arbiter. proctor (GAPS FOUND →
   PASS): `gui-phase4` в `gate.sh --full`, тесты OAuth undefined, тесты 429
   формы, мутации браузера M22/M30/M31; остаточные неблокирующие — CI-job
   `acceptance` пока не запускает `gui-phase4` (кандидат фазы 5) и
   фиксированные паузы в скриптах. gosec G101 закрыт comment-only
   `//nolint:gosec` в `ui.go:47`.
9. **CI-фикс Windows CRLF (`2d6c692`).** GitHub CI run 49762223505 на
   `776a9b3` прошёл 10/11 jobs, упал только windows: `web/phase4_ui_test.go`
   ожидал LF, а checkout на Windows дал CRLF. В `web/phase4_ui_test.go`
   добавлены `phase4NormalizeEOL`/`phase4ReadFile` и
   `TestPhase4ReadNormalizesLineEndings`; коммит `2d6c692`
   (`fix(phase-4): нормализовать CRLF в web-тестах для Windows CI`). Локально:
   `go test ./web -race -count=1` — exit 0 (включая имитацию CRLF checkout),
   `GOOS=windows go vet ./web` — exit 0, тест входа — exit 0. Новый GitHub CI
   run [49765048790](https://github.com/akrhin/mcprig/actions/runs/49765048790)
   на `2d6c692` — success, все 11 jobs: windows 5m2s, macos 7m10s, acceptance
   1m35s, lint, docs, secrets, verify, web, docker, vuln и др. Финальный
   docs-коммит — docs-only после зелёного CI кода `2d6c692` (прецедент фазы
   3). **Провенанс:** `human-set` (Windows — поддерживаемая цель),
   `fixed-by-test` (тест на CRLF; windows job зелёный).
10. **CodeQL-фикс `a1519f2`.** CodeQL на PR #108 для `a99d71d` дал 4 новых
    алерта в `scripts/acceptance/gui-phase4.cjs`: 3 high «cryptographically
    insecure random number Math.random() in a security context» на строке 697
    (суффиксы имён тестового сервера в O1/O2) и 1 notice «unused variable
    `combo`» на строке 364. В `a1519f2` (`fix(phase-4): crypto random вместо
    Math.random и чистка gui-phase4.cjs для CodeQL`): добавлен
    `const { randomBytes } = require("node:crypto");`, оба
    `Math.random().toString(36).slice(2, 6)` заменены на
    `randomBytes(3).toString("hex")`, неиспользуемая `combo` убрана;
    `Math.random` и `combo` в скрипте отсутствуют. `node --check
    scripts/acceptance/gui-phase4.cjs` — exit 0; 3 изолированных прогона
    `gui-phase4.cjs` на чистой панели `AUTH=off` — каждый `total 17, failed 0`,
    exit 0 (`gui-codeql-runs.log`). Новый CI/CodeQL-статус на `a1519f2`
    отслеживается в PR #108 и пока не заявляется зелёным; полные `make ci` +
    `gate.sh --full` на HEAD `a1519f2` (+ docs-коммит) перепроверяются
    validator. **Провенанс:** `human-set` (CodeQL/PR-чек — ворота),
    `fixed-by-test` (3 прогона 17/0, синтаксис, отсутствие `Math.random`/
    `combo`).
11. **O1-флейк `gate.sh --full` и фикс `9826ad2`.** Локальный
    `bash scripts/gate.sh --full` на `72f5610` — exit 1, 566 с: упал только
    `gui-phase4.cjs` O1 (`сохранение сервера: диалог не закрылся`,
    `saveSrvWait` 9s timeout, `#srv-err` hidden); остальные 16 GUI-шагов и
    `panel.cjs` 40/0/0 прошли, gofmt/build/vet/race/docs-check/version-pins/
    sandbox-e2e прошли; deploy-matrix не запускался из-за обрыва ворот
    (`gate-full-codeql.log`). В `9826ad2` (`fix(phase-4): надёжное сохранение
    сервера в O1 и диагностика таймаутов gui-phase4`) изменён только
    `scripts/acceptance/gui-phase4.cjs`: `saveSrvWait` заменён на `saveSrv` +
    `srvDiag` — ожидание видимой `#srv-save:not([disabled])`,
    `waitForResponse` на POST /api/servers или PUT /api/servers/... вместе с
    кликом (30 с), затем ожидание закрытия диалога или видимой
    `#srv-err`/`#errbar` (15 с), реальные ошибки по-прежнему валят шаг с
    диагностикой; добавлено ожидание `#srv-new` после goto; все 8 сохранений O1
    идут через `saveSrv`. `node --check scripts/acceptance/gui-phase4.cjs` —
    exit 0; 5 изолированных прогонов — каждый `total 17, failed 0`, exit 0
    (`gui-o1-stability.log`). Полные `make ci` + `gate.sh --full` на новом HEAD
    `9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL на новом HEAD
    перепроверяются validator — не заявляются зелёными. **Провенанс:**
    `fixed-by-test` (5 прогонов 17/0, синтаксис), `human-set` (ворота).
    На `72f5610` проверки PR #108 все зелёные (CodeQL pass, 0 аннотаций, analyze
    go/js pass, CI jobs pass, review pass, mergeStateStatus CLEAN, actions runs
    49774149544 / 49774150048), локальный `make ci` — exit 0, 843 с,
    `CI LOCAL OK` (`make-ci-codeql.log`).

## Не-цели

Контракт API: статусы и JSON-тела `/api/login` и `/api/servers` не меняются;
блок `oauth` и его валидация уже существуют на бэкенде, и `parseServer`
принимает `oauth` и у `stdio` (форма его не отправляет, авторизация отклоняет
не-`http`). `SKILL.md` и MCP-описание `mcprig-usage` не меняются. Не
переписывается `panel.cjs` (40 шагов), не добавляются новые фичи вне GUI/UX и
доступности фазы 4, не выпускаются тег/релиз.

## Следствия и риски

- **Известное поведение backend (не менялось):** прямой `POST /api/servers` с
  `oauth.clientSecret: "***"` сохраняет `"***"` буквально, потому что прежнего
  значения нет ([panel-api](../../openspec/specs/panel-api/spec.md)); форма
  нового сервера литеральные `***` не отправляет, а на `PUT` маска сохраняет
  сохранённый секрет. Контракт оставлен как есть, чтобы не ломать JSON-клиентов;
  при необходимости отдельного поведения — отдельная задача.
- **`/login` без JavaScript:** переключатель языка на самой странице не
  рисуется; язык выбирается `?lang`, скрытым полем формы или заголовком
  браузера, а тема — только `prefers-color-scheme` (ручной выбор темы панели
  на `/login` не применяется).
- **Proxy-only режим:** `GET /login` отвечает `404`; экран истёкшей сессии
  всё равно ведёт на `/login` — принятый край (в proxy-only входа по форме
  нет).
- **`startAuth` без `catch`:** отказ `POST …/authorize` не показывается
  плашкой ошибки (остаточный неблокирующий край; сессия и редирект работают).
- **Тайминг-флейк:** один повтор `make ci` упал на `TestSandboxCallTimeout`
  (`2.816473338s` > 2.5 с, не связан с правкой); изолированный прогон exit 0
  (3.279s) и финальный `make ci` exit 0 (440 с) зелёные.
- **CI:** `gate.sh --full` и стабильность `panel.cjs`/`gui-phase4.cjs` зелёные
  локально; CI-job `acceptance` пока запускает только `panel.cjs`, подключение
  `gui-phase4.cjs` в CI — кандидат фазы 5 (неблокирующе).
- **CI/CodeQL и ворота `72f5610`/`9826ad2`:** на `72f5610` проверки PR #108 все
  зелёные (CodeQL pass, 0 аннотаций, analyze go/js pass, CI jobs pass, review
  pass, mergeStateStatus CLEAN, actions runs 49774149544 / 49774150048) и
  локальный `make ci` — exit 0, 843 с, `CI LOCAL OK` (`make-ci-codeql.log`).
  Локальный `gate.sh --full` на `72f5610` — exit 1, 566 с только на O1-флейке
  `gui-phase4.cjs` (`saveSrvWait` 9s timeout, `#srv-err` hidden; 16 остальных
  GUI-шагов и `panel.cjs` 40/0/0 прошли; deploy-matrix не запускался из-за
  обрыва ворот); исправлено `9826ad2` (focused `gui-phase4.cjs` ×5 — `17/0`,
  exit 0, `gui-o1-stability.log`). Полные `make ci` + `gate.sh --full` на новом
  HEAD `9826ad2` (+ docs-коммит) и финальные PR CI/CodeQL на нём перепроверяются
  validator — пока не заявляются зелёными. Более ранние полные прогоны
  относятся к `2d6c692`/`a99d71d` до CodeQL/O1-правок.
- **Демо-режим** по-прежнему живёт в памяти и исчезает при перезагрузке;
  `approve all` и OAuth-валидация в нём — паритет с полевыми правилами
  `ParseOAuth` и маской, а не отдельный контракт.
- **Финальные ворота (2026-12-16):** `gate.sh --full` — exit 0, 556 с,
  `GATE OK (full)` (40/0/0 `panel.cjs` с `ACC_DAP`, 17/0 `gui-phase4.cjs`,
  sandbox-e2e 14/14, deploy-matrix 23/0, docs-check ok, version-pins PASS),
  на дереве до comment-only `//nolint:gosec`; финальный `make ci` после него —
  exit 0, 440 с, `GATE OK` / `CI LOCAL OK` (golangci-lint v2.15.0 `0 issues.`,
  gitleaks 1005 коммитов `no leaks found`, все 24 пакета тестов ok, docs-check
  ok, version-pins PASS); фокусные тесты exit 0 (`validator-focused.log`);
  `docs-check.sh` exit 0; `openspec validate --all` 20/0; `codemap changes` —
  `No changes detected.`; `git diff --check` exit 0. GitHub CI run
  [49765048790](https://github.com/akrhin/mcprig/actions/runs/49765048790) на
  `2d6c692` — success, все 11 jobs (windows 5m2s, macos 7m10s, acceptance
  1m35s, lint, docs, secrets, verify, web, docker, vuln и др.); предыдущий
  run 49762223505 на `776a9b3` — 10/11, только windows падал на CRLF в
  `web/phase4_ui_test.go`, исправлено в `2d6c692`. CodeQL-фикс в `a1519f2`
  (crypto random вместо `Math.random`, удалена неиспользуемая `combo`; на
  `72f5610` PR #108 checks все зелёные, `make ci` exit 0 / 843 с; `gate.sh
  --full` exit 1 / 566 с — только O1-флейк, исправлено `9826ad2`, focused
  `gui-phase4.cjs` ×5 — `17/0`, exit 0). На новом HEAD `9826ad2` (+ docs-коммит)
  полные локальные ворота и финальные PR CI/CodeQL перепроверяются (статус — в
  PR #108, пока не заявляются зелёными). PR
  [#108](https://github.com/akrhin/mcprig/pull/108) в `dev` открыт, не смержен;
  финальный docs-коммит (docs-only), после него дерево чистое (проверяет
  оркестратор/lead); мерж, тег/релиз (не выпускаются) и уборка worktree — за
  lead.
