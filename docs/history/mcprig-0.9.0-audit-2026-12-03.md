# Аудит mcprig 0.9.0 — сводный отчёт

**Дата:** 3 декабря 2026. **HEAD:** `be45e1e` (`v0.9.0+11`); Go-код совпадает с тегом `v0.9.0`, различия только в CI, доках, диаграммах и CHANGELOG.
**Первый отчёт (проверка внешнего аудита):** [mcprig-0.9.0-audit-verification-2026-12-03.md](mcprig-0.9.0-audit-verification-2026-12-03.md).

## 1. Вердикт

0.9.0 функционально зрелый: авторизация, панель, MCP, скиллы, поиск, песочница и нагрузка подтверждены. До следующего релиза — **7 P0**: утечки секретов (логи сервера, probe/browse), неполная маска секретов, подделка `X-MCPRig-Caller`, потеря `permissions`/`expose` при экспорте и расхождение probe/browse с набором. Ещё **8 P1** — надёжность и честность API.

Тест-путь сильный: 163 тест-файла, e2e на настоящем бинаре, контракт, bwrap-песочница, приёмка панели, gosec/govulncheck/gitleaks/CodeQL, checksums, защита тегов. Но публикуемый артефакт не smoke-тестируется, а одной локальной команды ворот до этой работы не было; не required только `dependency-review`, а `acceptance` УЖЕ входит в required checks (verified gh api 2026-12-03). `scripts/gate.sh` добавлен и проверен.

| Область | Вердикт |
|---|---|
| Функционал 0.9.0 | Работает; живьём пройдены auth, CRUD, MCP, skills, search, sandbox, битые входы |
| Безопасность | 2 подтверждённые утечки секретов + 2 нарушения инварианта маскировки + подделка служебного заголовка |
| Надёжность | 8 P1: гонки, ротация лога, честность API, экспорт политики |
| Тест-путь | Сильная база; `acceptance` и `dependency-review` не обязательны; артефакт не smoke-тестируется |
| Документация | Дрейф найден и исправлен; `gate.sh` и доки прошли независимое ревью |

## 2. Что и как проверяли

| Полоса | Метод | Объём |
|---|---|---|
| Проверка внешнего аудита | Код, строки, живые вызовы | D1–D5 |
| Security | Чтение `auth.go`, `api.go`, `httplisten.go`, `redact.go`, `secrets.go` | 3 находки |
| Живой backend/MCP | Панель 19988, набор 9185; REST + MCP-протокол | ~90 запросов, матрица PASS |
| Живой UI | Браузер, панель 19989 | 23 сценария |
| Архитектура | Read-only ревью кода | 11 находок |
| Процесс | CI, доки, `gh api`, первоисточники | P0/P1 + таблица стандартов |
| Ворота | `scripts/gate.sh`, `--full`, docs-check | 39/0/0 |

Живой сервис и его данные не менялись. Все находки архитектурной полосы, кроме №1, получены чтением кода и **не воспроизводились живьём**; это отмечено в таблице.

## 3. Реестр дефектов

### P0 — до следующего релиза

| # | Дефект | Где | Доказательство |
|---|---|---|---|
| A1 (D1) | Секрет из `env` сервера виден в `/api/sets/<id>/servers/<name>/logs` | `internal/manager/api.go:1718-1738`, `internal/downstream/serverlog.go:163` | Живьём: `AUDITSECRET_7f3a9c1d` в ответе |
| A2 (D2) | Секрет подставляется в URL и утекает в ошибке probe и browse | `internal/manager/probe.go:33-37`, `internal/manager/browse.go:136` | Живьём: тот же секрет в тексте ошибки |
| A3 (F2) | `Secrets()` собирает только env+headers; секрет в URL/command/args не попадает в маску | `internal/config/secrets.go:13-26` | Код; без этого A2 не закрыть одним `ScrubSecrets` |
| A4 (F1) | `StructuredContent` не маскируется | `internal/mcpserver/redact.go:25-60` | Код; маска только для `TextContent` |
| A5 (F3) | `X-MCPRig-Caller: panel` подделывается любым держателем ключа: полный `/stats` и обход аудита | `internal/httplisten/httplisten.go:324,329-331` | Два независимых ревью |
| A6 | Экспорт набора теряет `permissions` и `expose`; реимпорт снимает deny-правила | `internal/registry/importexport.go:108-145` | Код; импорт поля принимает |
| A7 | Probe/browse живут по другим правилам, чем набор: раскрытие `${VAR}`, нет sandbox-умолчаний, нет OAuth-store | `internal/manager/setconfig.go:377-419`, `internal/config/config.go:655-677`, `internal/downstream/connect.go:279-282` | Код + живой D6 |

### P1 — следом

| # | Дефект | Где | Доказательство |
|---|---|---|---|
| A8 (D4) | `POST /api/servers` молча игнорирует `set`/`sets` | `internal/manager/api.go:1331-1334`, `internal/registry/validate.go:143-266` | Код; фронт делает два шага |
| A9 (D5) | `requestTimeout` принимается с `200`, но не применяется | `internal/registry/validate.go:357-490`, `internal/manager/api.go:1468-1475` | Код; дефолт `120000` в `setconfig.go:117-118` |
| A10 | DELETE+START набора оставляет процесс-сироту | `internal/manager/api.go:1635-1702`, `internal/manager/runtime.go:151-158` | Код |
| A11 | Сбой ротации лога даёт неограниченный рост `.log.1` | `internal/manager/runtime.go:1124-1140` | Код |
| A12 | `/api/calls` по-разному редактирует данные остановленного и работающего набора | `internal/manager/calls.go:112-124,199-231` | Код |
| A13 | `PATCH` с единственным `search.vector_cache` теряет поле | `internal/registry/validate.go:571-573` | Код |
| A14 | `POST /api/sets/<id>/reload` в окне краха отдаёт 500 вместо `{reloaded:false}` | `internal/manager/api.go:1576-1603` | Код |
| A15 (D3) | `TestSandboxIsolatesStdioServer` ложно падает при `HOME` на обычном хосте | `internal/sandbox/integration_test.go:52-58,81,109` | Воспроизведено через `GOTMPDIR` |

### P2 — UX и доки

| # | Дефект | Где |
|---|---|---|
| A16 | EN-интерфейс показывает русские ошибки API | UI-полоса |
| A17 | Удаление сервера, занятого набором, останавливает набор без предупреждения | UI-полоса; бэкенд описан в `docs/en/panel.md:449` |
| A18 | После revoke баннер «shown once» с мёртвым токеном остаётся | UI-полоса |
| A19 | Пример ошибки `strictArgs` без `timeoutMs`; комментарий `connect.go:30-32` врёт про nil Env | `docs/en/meta-tools.md:345`, `internal/downstream/connect.go:30-32` |

### Не дефекты

- Чистый русский BM25 без стеммера: `символ` в одиночку → `no_match`; ограничение задокументировано в `internal/mcpserver/search.go:1236`.
- Сериализация stdio: сервер с задержкой 50 мс при 20 воркерах даёт p50 ≈ 1008 мс; это потолок одного соединения ≈ 20 RPS, не утечка и не баг.
- `19190` — тестовый хук `MCPRIG_TEST_PORT_BASE` (`internal/registry/types.go:29-33`).
- 5.5 (однажды пустой список серверов) по коду не воспроизвёлся; оставлен как единичный сигнал.
- `RLIMIT_AS=2GiB` и node: гипотеза о поломке опровергнута живым прогоном.

## 4. P0 подробно

### 4.1 Секреты: логи, probe, маска

**A1.** `apiServerLogs` отдаёт кольцо логов без `config.ScrubSecrets`. Сырой stderr пишется в `serverlog.go:163` через `io.MultiWriter` (`connect.go:210-217`). Живой стенд подтвердил: `GET /api/sets/live/servers/stderry/logs` содержит `AUDITSECRET_7f3a9c1d`. Соседние эндпоинты чистые, но защиты в HTTP-слое нет — это пропущенный вызов, а не системное свойство.

**A2.** `expandServer` подставляет секреты в `url`, `command`, `cwd`, ключи `env`, затем `probe`/`browse` кладут `err.Error()` в ответ без скраба. Живьём тот же секрет виден и в probe, и в `/api/browse`.

**A3.** `Secrets()` собирает только значения `env` и `headers`. Секрет в URL или аргументах команды в маску не попадает, поэтому один `ScrubSecrets` в probe закроет только часть A2. Инвентарь секретов должен включать все поля раскрытого сервера, включая URL, command, args и cwd.

**A4.** `redact.go` чистит только `TextContent`; `StructuredContent` проходит насквозь. Нужна маска хотя бы для верхнеуровневого `map[string]any` (и неглубоких вложенных), либо явное ограничение в доках и тест.

**Порядок фикса:** расширить инвентарь → скрабить логи в `apiServerLogs` → скрабить ошибки probe/browse → покрыть `StructuredContent` → тесты на каждый путь. Панель считается одним оператором, но инвариант «секрет не уходит в браузер» нарушен; при внешнем доступе к панели severity высокая.

### 4.2 Probe/browse ≠ набор

Три расхождения одного корня:

1. `expandServer` раскрывает `command`, `url`, `cwd` и ключи `env`; набор раскрывает только значения `env`/`headers` (`config.go:655-677`), и это записано в `docs/en/configuration.md:297`. Сервер с `url: "https://${API_HOST}/mcp"` проходит Check, но набор диалит литерал `${API_HOST}` и падает.
2. Probe не применяет sandbox-умолчания: `Sandbox.setDefaults` вызывается только в `config.Load` (`config.go:748`). Сервер в наборе работает, probe падает `bwrap: execvp ... No such file or directory`, пока RO не перечислить руками. Browse идёт тем же путём.
3. Probe/browse создают `Connector{Version, Env}` без `Store`; `oauthHandler` возвращает nil при `Store==nil` (`connect.go:279-282`). OAuth-сервер после авторизации в панели всё равно получает 401 в Check/browse; токен лежит в `sets/<id>/oauth.json`, набор его читает.

**Фикс:** одна общая функция подготовки сервера к соединению с семантикой набора (только значения env/headers, reserved-префиксы, sandbox-умолчания, OAuth-store набора), использовать её в set/probe/browse. Тесты: probe-результат совпадает с готовностью набора; OAuth-probe после авторизации; sandbox-probe. Для per-server probe нужен параметр набора или поиск наборов, где сервер используется.

### 4.3 Подделка `X-MCPRig-Caller`

`httplisten.go:329-331` ставит `stats.WithServiceCall` по клиентскому заголовку без проверки источника; `:196-205` по нему отдаёт `rec.Snapshot()` вместо `SnapshotRedacted()`. Любой держатель ключа набора шлёт `X-MCPRig-Caller: panel` и получает метки всех клиентов и тексты ошибок апстримов, а его собственные вызовы не попадают в счётчики. Документация (`docs/en/panel.md:517-519`, `architecture.md:189-190`) обещает обратное.

**Фикс:** служебный секрет набора (генерируется вместе с конфигом, панель передаёт отдельным заголовком) либо всегда отредактированный `/stats` на наборе с полным снимком только по доверенному каналу. Loopback-проверка не спасает: локальный клиент тоже loopback.

### 4.4 Экспорт теряет политику

`exportServer` не отдаёт `permissions` и `expose`, хотя импорт их принимает (`validate.go:143-289`). Бэкап → реимпорт снимает deny-правила; по умолчанию permissions разрешают, поэтому ранее запрещённые инструменты становятся вызываемыми. Это молчаливая потеря политики, хуже несовместимости формата.

**Фикс:** добавить оба поля в экспорт и тест round-trip: сервер с deny-правилом → экспорт → импорт → правило на месте. Если строгая совместимость с lazy-mcp важнее, потеря должна быть явно задокументирована; предпочтительно сохранять.

## 5. P1 кратко

- **A8 (D4):** `POST /api/servers` читает только `name`; `set`/`sets` теряются. Либо применять привязку, либо отвечать `400` на неизвестное поле.
- **A9 (D5):** `requestTimeout` через `PUT /api/sets/<id>` принимается с `200`, но `buildSet` его не читает, в `servers.json` остаётся `120000`. Поле — константа менеджера (`docs/en/architecture.md:81`), поэтому правильный ответ — `400`, а не тихое применение.
- **A10:** `apiSetDelete` делает Stop→DeleteSet→RemoveAll→Forget; параллельный start после Forget создаёт лок и процесс, набор невидим в API, порт занят до рестарта панели.
- **A11:** при сбое открытия нового `.log` writer остаётся на старом fd (`.log.1`), `size` не сброшен, каждый Write пытается ротировать и падает ENOENT; потолок 5 MiB перестаёт действовать.
- **A12:** `/api/calls` редактирует данные только остановленного набора; работающий опрашивается служебным заголовком и отдаёт полный снимок. Один и тот же набор выглядит по-разному.
- **A13:** emptiness-проверка блока `search` не включает `VectorCache`; `PATCH {"search":{"vector_cache":"/path"}}` даёт `Search=nil`.
- **A14:** остановленный набор обработан мягко, но краш в окне между проверкой и `Reload` даёт 500 вместо `{reloaded:false, reason}`.
- **A15:** тест читает `os.Stat($HOME)` дочернего процесса и не отличает RO-bind от пробега; с дефолтным TMPDIR 5/5 PASS, с `GOTMPDIR=$HOME/tmp` — `Home:visible`. Изоляция работает, тест врёт; чинить ожиданием `ENOENT` на `/home` внутри bwrap.

## 6. Что работает

- **Auth:** без сессии 401; 6 промахов → 429 с `Retry-After`; спуфинг `X-Forwarded-For` не обходит счётчик; CSRF/Origin; CSP/nosniff; прокси-режим; `auth=off`.
- **Панель:** CRUD набора 35/35; серверы, probe, logs, calls/stats, env, export/import, keys — PASS.
- **MCP:** initialize/tools/list/call, resources/read скилла, search EN, list_commands, invoke_many, timeoutMs, truncation 32884 байт + tool-out, permissions, sandbox, битые входы 21/21 — PASS.
- **Скиллы:** 17/17, валидация имён/путей/base64/дублей, YAML-инъекция экранируется.
- **Поиск:** EN-топ-1 осмысленный; кириллица — точное слово, стеммера нет (задокументировано).
- **Нагрузка (по отчёту внешнего аудита, независимо не перемерялась):** 3 200 вызовов, 0 ошибок, пик RSS 39 МБ, память возвращается; `search_tools` 413–463 RPS, эхо `invoke_command` 802 RPS, ответ 1 МБ 82,9 RPS. Медленный stdio-сервер упирается в одно соединение.
- **UI:** 23 сценария PASS.
- **Тест-база:** 163 тест-файла, unit + e2e + contract + sandbox + acceptance.

## 7. Процесс и стандарты

### Что было и что исправлено

| Пробел | Статус |
|---|---|
| Нет одной локальной команды ворот | Закрыт: `scripts/gate.sh` (default: gofmt/build/vet/тесты `-race -p 1`/docs-check; `--full`: + sandbox-e2e + приёмка 39 шагов) |
| `acceptance` в required checks | Закрыт: УЖЕ в required checks (verified gh api 2026-12-03, 10 контекстов); открыт только `dependency-review` |
| `dependency-review` не в required | Открыт; отдельное решение |
| Релизный артефакт не smoke-тестируется | Открыт; DORA-рекомендация, не must |
| Дрейф доков: acceptance 38/11/26, тестовые порты | Исправлен: 39/12/27, 9200–9299, `9130–9189` для `--full` |
| Устаревшие «CI в Gitea», «ни один форж не гейтит» | Исправлено; Gitea branch protection честно помечен как непроверенный (403) |
| Нет секции 0.9.0 в upgrading | Исправлено |
| Нет правила «dev-билд → проверка → релиз по слову» | Добавлено в глобальный `AGENTS.md` |

`scripts/gate.sh` и правки доков прошли независимое ревью: первый заход — FAIL по одному must-fix (доки `--full` говорили 9100–9189, скрипт сканирует 9130–9189), после правки — **PASS**. Дефолтные ворота зелёные; `--full` дал 39/0/0 до финальных правок docs/help/gofmt, после них перезапускался только default.

### Стандарты: что обязательно, что наша оценка

| Практика | Источник | У нас | Вердикт |
|---|---|---|---|
| Хотя бы одна обязательная проверка, запрет force-push/delete | GitHub Docs, OpenSSF Scorecard | 10 required checks, `dependency-review` не required (acceptance входит); force-push/delete закрыты | must — закрыт |
| `acceptance` в required | GitHub Docs (required check — единственный механизм блокировки) | есть (verified gh api 2026-12-03) | **should** — закрыт |
| Immutable release | SemVer §3, 12-factor, GitHub immutable releases | не включено | **should** (владелец разрешил) |
| Smoke опубликованного артефакта | DORA deployment automation | нет | **should** по DORA, не must |
| Signed releases / SBOM | Scorecard `Signed-Releases`, `SBOM` | нет | **should** по Scorecard, не закон |
| `enforce_admins` / пустые bypass-акторы | GitHub Docs, Scorecard | не подтверждено | **should** проверить |
| «Все CI-джобы обязательны» | GitHub Docs | — | **не требование**; skippable required блокирует PR |
| 70/20/10 | Google Testing Blog | — | эвристика, не стандарт |
| Порог покрытия | Go docs | печатается, порога нет | наша оценка |
| `-race` | Go docs | есть | закрыт |
| SemVer / Keep a Changelog | semver.org, keepachangelog.com | есть | закрыт |
| NIST SSDF | SP 800-218 | gosec/govulncheck/gitleaks/CodeQL/checksums | волонтёрно; пробелы — signed/SBOM |
| Reproducible builds | reproducible-builds.org | не настроено | nice-to-have |

Главная поправка к первой оценке: «acceptance не required» и «артефакт не smoke-тестируется» — это **should**, а не «must по стандарту»; первая часть оказалась ошибкой аудита — `acceptance` уже в required (закрыт, verified gh api 2026-12-03), не required только `dependency-review`. Метки P0 в процессной части были инженерным суждением. Продуктовые P0 (секреты, stats, экспорт, parity) остаются P0.

## 8. План

1. **Отчёт** — этот документ; решения владельца зафиксированы.
2. **Release-гейты:** `acceptance` в required checks — закрыт (verified gh api 2026-12-03); остаётся включить immutable releases, проверить `enforce_admins`/bypass и отдельно решить по `dependency-review`.
3. **P0-фиксы (после отчёта):**
   - секреты: инвентарь всех полей → скраб логов → скраб probe/browse → `StructuredContent`;
   - stats: служебный секрет набора или всегда redacted;
   - экспорт: `permissions`/`expose` + round-trip;
   - probe/browse: общая подготовка с семантикой набора, sandbox-умолчания, OAuth-store.
4. **P1:** DELETE+START, ротация лога, `set`/`sets` и `requestTimeout` (400), calls, `vector_cache`, reload, sandbox-тест.
5. **P2:** i18n ошибок, предупреждение при удалении сервера, баннер отозванного ключа, доки.
6. **Позже:** SBOM/подпись, порог покрытия, fuzzing, reproducible builds.
7. **Релиз:** только после `bash scripts/gate.sh --full`, smoke опубликованного артефакта и явного слова владельца.

## 9. Не проверено

- Архитектурные находки A8–A14, A19 — чтение кода, не живое воспроизведение; A1/A2/A5 подтверждены живьём или двумя ревью.
- OAuth-probe живьём не воспроизведён (только код); approve изменённого инструмента, Prompt-страница, импорт файла, clipboard, профили ключей, OpenBao, downstream-карантин скиллов — вне живого UI-прогона.
- Нагрузка и BM25-фикстура внешнего аудита независимо не перемерялись; живьём проверены функциональные пути и лимиты.
- Gitea branch protection — API 403; GitHub required checks — подтверждены `gh api`, но admin bypass и immutable releases ещё не включены.
- `--full` не перезапускался после финальных правок docs/help/gofmt; default gate зелёный.
- P0-фиксы не начаты — по решению владельца сначала отчёт.

## 10. Артефакты

- `scripts/gate.sh` — новые ворота; изменения доков, anchors, CHANGELOG, upgrading, CONTRIBUTING — в рабочем дереве, **не закоммичены**.
- `docs/history/mcprig-0.9.0-audit-verification-2026-12-03.md` — проверка внешнего аудита.
- `docs/history/mcprig-0.9.0-audit-2026-12-03.md` — этот отчёт.
- `/tmp/opencode/mcprig-live/evidence/` — живой стенд (панель 19988, набор 9185).
- `/tmp/mcaudit` — стенд внешнего аудита (по отчёту Hermes).

## 11. Источники

- GitHub Docs, protected branches: <https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches>
- GitHub Docs, immutable releases: <https://docs.github.com/en/code-security/supply-chain-security/understanding-your-software-supply-chain/immutable-releases>
- SLSA levels: <https://slsa.dev/spec/v1.1/levels>
- DORA, deployment automation: <https://dora.dev/capabilities/deployment-automation/>
- OpenSSF Scorecard checks: <https://github.com/ossf/scorecard/blob/main/docs/checks.md>
- NIST SSDF SP 800-218: <https://csrc.nist.gov/pubs/sp/800/218/final>
- Semantic Versioning 2.0.0: <https://semver.org/spec/v2.0.0.html>
- Keep a Changelog 1.1.0: <https://keepachangelog.com/en/1.1.0/>
- Go race detector: <https://go.dev/doc/articles/race_detector>
- Go fuzzing: <https://go.dev/doc/fuzz/>
- Reproducible builds: <https://reproducible-builds.org/docs/definition/>
- 12-factor, build-release-run: <https://12factor.net/build-release-run>
- Google Testing Blog, test pyramid: <https://testing.googleblog.com/2015/04/just-say-no-to-more-end-to-end-tests.html>
