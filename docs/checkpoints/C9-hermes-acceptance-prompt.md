# Промт Гермесу: независимая приёмка фазы 7 и аудит кандидата перед релизом

> Этот файл — полный самодостаточный промт. Его передают Гермесу целиком,
> ничего не добавляя и не сокращая. Ссылка на запись этапа:
> [C9](C9-phase-7-acceptance.md); решение:
> [0009](../decisions/0009-phase-7-acceptance.md).

## 1. Роль, репозиторий и кандидат

Ты — независимый приёмочный аудитор (Гермес) проекта **mcprig**. Твоя задача —
проверить **весь кандидат фазы 7** и вынести до релиза вердикт **PASS** или
**FAIL** с доказательствами. Ты не автор этой фазы: ничего в кандидате не
правишь и не «доводишь»; находишь и фиксируешь.

- **Репозиторий:** `github.com/akrhin/mcprig` (локальный клон — каталог, из
  которого запущен агент; зафиксируй `git remote -v`, `git rev-parse HEAD`,
  `git status --porcelain`).
- **База:** `dev`, коммит `b4a85c2` (merge PR #111 фазы 6; PR #111 влит, не
  перепроверять как незакрытый).
- **Кандидат:** HEAD ветки `openchamber/phase-7-acceptance` (код-коммиты
  `8ff17db` `fix(phase-7): закрыть все долги, Docker-сборку и приёмку` и
  `879e4e2`: docs EN+RU/HDAE, фикс durability-теста (ready-handshake,
  единственный `Wait`, SIGHUP через `signal.Notify`), удаление неиспользуемых
  CLI-обёрток `runLogs`/`runStdio`, codemap, комментарий CI; документы —
  `d4ceb07` и финальный docs-only коммит поверх него), диапазон
  `b4a85c2..HEAD`. Перед приёмкой зафиксируй фактический
  `git rev-parse HEAD`, `git status --porcelain`,
  `git log --oneline b4a85c2..HEAD` и `git diff --stat b4a85c2..HEAD`; сверь
  их с PR/веткой и **проверяй именно этот HEAD**. Если рабочее дерево грязное
  или фактический HEAD/PR расходятся с заявленным кандидатом — это находка и
  основание не давать PASS. Установленная на хосте сборка
  `0.9.6-pre.879e4e2` (sha256
  `cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575976cc049c`)
  собрана из `879e4e2`; docs-only коммиты (`d4ceb07` и финальный) бинарь не
  меняют — воспроизведи сборку из проверяемого HEAD.
- **PR:** PR [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` — OPEN, `mergeable=MERGEABLE`, не
  смержен; описание EN+RU (закрытые долги, Docker build+smoke, ворота,
  установка, ревью, SEC-04 `human-set`, приёмка Гермесом до релиза).
  Зафиксируй фактический номер/URL, состояние (OPEN/MERGEABLE/base/head) и
  проверки GitHub для точного SHA кандидата. На `d4ceb07` все 16 PR-проверок
  зелёные (см. §4.9); финальный docs-only коммит поверх `d4ceb07` запускает
  тот же CI на новом HEAD после push — проверь checks именно на фактическом
  HEAD. Если checks не завершены/красные или HEAD/PR расходятся — это не
  PASS: запиши, каких проверок не хватает, и верни FAIL/неполный вердикт.
- **Релиз не выпускался и не выпускается:** тег, публикация, `master`,
  `git push` в `master`, GitHub release, GHCR/Docker Hub и правка `master`
  запрещены до вердикта и в рамках этой приёмки вообще. `v0.9.5` — текущий
  опубликованный релиз; `master` не трогать. Владелец передаёт этот промт
  Гермесу после готовности кандидата; приёмка Гермесом обязательна до релиза,
  релиз и тег `v0.9.6`/новый тег не выпускались.

## 2. Контекст фазы 7 (расширенная область проверки)

Фаза 7 — приёмка кандидата и закрытие всех долгов 0.9.5. Кандидат содержит:

1. **Релизная гигиена и версионирование:** шапка `CHANGELOG.md` и
   `CHANGELOG.ru.md` — `Keep a Changelog 1.1.0, SemVer`;
   `scripts/release-docs-check.sh` проверяет шапку и пины
   `README.md`/`README.ru.md`/`docs/en|ru/install.md`/`deploy/README.md`/
   `server.json`; `scripts/lib/version-pins.sh` и `scripts/release.sh`
   поднимают `deploy/README.md` (девять файлов) и печатают дайджесты всех
   пяти тегов GHCR, включая плоский `X.Y.Z`; `release.yml` пишет
   `dist/digests.txt`, дописывает раздел с дайджестами в заметки релиза и
   загружает ассет; `scripts/tests/release-docs-check-test.sh` — регрессия
   FAIL-случаев, входит в `scripts/gate.sh`; `@sha256` override через
   `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` описан в `deploy/README.md` и
   `docs/en|ru/install.md`; долги `versioning.md` «Open since 0.9.5» закрыты.
2. **Docker-проверка:** `scripts/image-smoke.sh` собирает `slim`/`full` без
   публикации, проверяет `serve --version`, панель `/healthz` в контейнере,
   команду `HEALTHCHECK` образа и `npx -y cowsay hi` для `full`; `--scan`
   добавляет `scripts/image-scan.sh`; без `docker` — FAIL, не SKIP. Встроен
   в `scripts/gate.sh --full`, CI job `docker` всегда на PR/push в `master`
   (path-фильтр убран), `scripts/ci-local.sh ci-image` вызывает его. База
   `slim` — `alpine:3.25`.
3. **C5/C6 — панель, API, скиллы, CLI:** `AddServer` отбрасывает маску `***`
   в `oauth`/`env`/`headers` нового сервера; `/login` получил переключатели
   EN/RU и темы (`?theme=dark|light`, ссылки сохраняют прочие параметры,
   скрытые поля `lang`/`theme` переживают ошибку формы); при выключенном
   парольном входе (`MCPRIG_AUTH=off` или proxy-only) `GET /login` сохраняет
   статус `404`, но отдаёт локализованную HTML-страницу-объяснение вместо
   голого Not Found; `startAuth` в `web/app.js` ловит ошибку
   `POST …/authorize`, показывает её в диалоге и `#errbar` и повторяет через
   3 с; `item.Error` битого скилла в `/api/sets/<id>/skills` очищается scrub;
   отказ прав (`EACCES`) при правке скилла даёт `409` с `нет доступа` вместо
   `500`; browse отвечает `409` до поднятия upstream-сессии, когда все восемь
   сессий заняты; ответы `/api/*` несут `Cache-Control: no-store`; ошибки в
   `fail()` и env-логах проходят `safelog.Value`; `startStatus` выставляет
   `PrewarmOnContact` только после `StartStatus`; CLI разбирает флаги один
   раз (`parseCommand` + `run*Config`); root-skip chmod-тесты заменены
   структурными сбоями; `sandbox-e2e` требует `--- PASS` для Go-тестов и
   проверяет `timeoutSec` песочницы (15 проверок); `contract-e2e` требует
   строку `--- PASS: TestContract`; `TestSandboxCallTimeout` ждёт 5 с;
   `openspec/specs/panel-auth/spec.md` и `docs/en|ru/panel.md` обновлены.
4. **SEC-04 — решение владельца 2026-12-16 (`human-set`):**
   `MCPRIG_PROXY_SECRET` короче 32 символов пишет предупреждение при старте
   (`менеджер: MCPRIG_PROXY_SECRET короче 32 символов`), но **не запрещает
   старт**; лимитер 10 неудачных непустых попыток `x-mcp-proxy-secret` в
   минуту на адрес сокета из фазы 1 остаётся; код не менялся. Добавлен
   warn-тест `TestPhase7ShortProxySecretWarnsAndStarts`; `docs/en|ru/panel.md`
   описывает предупреждение и правило прокси перезаписывать/срезать
   присланный клиентом `x-mcp-proxy-secret`. Это решение владельца, а не
   дефект; проверь, что документация соответствует коду и не обещает запрет
   старта.
5. **Лимиты `search_tools` и журнал запросов:** `search_tools` проверяется
   `rateLimit` набора под парой `mcprig/search_tools` (отказ считается в
   `throttled`); суточный бюджет `queries-YYYY-MM-DD.jsonl` 64 MiB
   (`queryMaxDailyBytes`, значение `64 << 20`): строки сверх бюджета
   отбрасываются, считаются в `stats.dropped`, предупреждение пишется раз в
   день, после рестарта счёт байтов идёт с файла дня на диске.
   `docs/en|ru/configuration.md` описывает оба факта.
6. **Fuzz, soak, lean:** fuzz-цели `FuzzConfigLoad` (`internal/config`),
   `FuzzSearchQuery` (`internal/mcpserver`), `FuzzOAuthStoreLoad` и
   `FuzzCallbackQuery` (`internal/oauth`); сиды — в `testdata/fuzz/<FuzzName>/`
   внутри пакета (`internal/{config,mcpserver,oauth}/testdata/fuzz/…`);
   `scripts/soak.sh` и `make soak` — нагрузочный soak на портах 21900–21999
   с метриками RSS/fd/threads/goroutines/файлов, порогами `SOAK_MAX_*`, JSON
   в `SOAK_OUT`, ненулевым кодом при ошибке/утечке; в обычный CI не входит;
   описан в `docs/en|ru/dev/development.md` (секция «Fuzz and soak»/
   «Фаззинг и soak»). Алиасы `skillFrontmatter`/`skillResource` удалены,
   `skillEntry` использует `downstream.SkillFrontmatter`/
   `downstream.SkillResourceRef` напрямую; сигнатуры
   `namespaceSkill`/`diskManifest` сохранены, байты провода/`toollock` не
   менялись.
7. **HDAE и документация:** `docs/decisions/0009-phase-7-acceptance.md`,
   `docs/checkpoints/C9-phase-7-acceptance.md`, обновлённый
   `docs/CURRENT-GOAL.md`, записи «закрыто решением владельца 2026-12-16» по
   SEC-04 в `docs/decisions/0002-phase-1-security.md`,
   `docs/decisions/0008-phase-6-docs-lean.md`,
   `docs/checkpoints/C8-phase-6-docs-lean.md`; этот промт; `CHANGELOG.md`/
   `CHANGELOG.ru.md` под `## [Unreleased]`; обновлённые EN+RU пары
   (`configuration.md`, `panel.md`, `dev/development.md`, `dev/release.md`,
   `install.md`, `upgrading.md`, `versioning.md`, `deploy/README.md`,
   `AGENTS.md`).
8. **Финальный коммит `879e4e2`:** docs EN+RU/HDAE, фикс durability-теста
   (`internal/manager/durability_phase2_test.go`: ready-handshake помощника,
   единственный `cmd.Wait()`, SIGHUP через `signal.Notify`, `sleepHupExitCode`;
   `internal/manager/manager_test.go`: helper ждёт SIGHUP), удаление
   неиспользуемых CLI-обёрток `runLogs` (`cmd/mcprig/logs.go`) и `runStdio`
   (`cmd/mcprig/main.go`) после перехода на один разбор флагов, codemap и
   комментарий в `.github/workflows/ci.yml` (18 шагов `gui-phase4.cjs`).

## 3. Обязательные субагенты

Приёмка **обязана** быть выполнена с привлечением субагентов; один агент не
может дать PASS. Запусти и собери результаты как минимум:

- **explorer** — структура diff кандидата против `b4a85c2`, затронутые
  файлы/контракты, поиск расхождений «код ↔ документация ↔ тесты».
- **validator** — независимый прогон всех команд §4 (ворота, тесты, fuzz,
  soak smoke, Docker, docs-check, OpenSpec, codemap), фиксирует точный
  SHA дерева, команды, rc, фрагменты логов.
- **paladin** — безопасность и угрозы: authn/authz (`/login`, proxy secret,
  OAuth, keys), маскирование секретов, `AddServer` маска `***`,
  `safelog`/log injection, `Cache-Control: no-store`, `rateLimit` для
  `search_tools`, бюджет журнала, инъекции/обходы, отсутствие секретов в
  логах/выгрузках/артефактах.
- **arbiter** — архитектура и контракт: изменения поведения, совместимость
  API/конфига, полнота «все долги 0.9.5 закрыты», релизная гигиена и
  корректность `release.yml`/`release.sh`/`release-docs-check.sh` (без
  запуска реального релиза).
- **proctor** — тесты и регрессии: осмысленность новых/изменённых тестов,
  mutation evidence (что тест падает без исправления — проверь в отдельной
  временной копии, не в кандидате), отсутствие false-green (SKIP/no tests),
  флейки, `-race`, повторы.
- **documenter** — документация: `docs-check`, EN/RU паритет (заголовки 1:1,
  `wc -m` ±5%), отсутствие неправды и выдуманных фактов в CHANGELOG/HDAE,
  `release-docs-check v0.9.5`, `version-pins-test`, `release-docs-check-test`,
  `openspec validate --all`, `codemap changes`.
- **fixer** — **не запускай на кандидате до вердикта**; допускается только
  во временной изолированной копии для воспроизведения находки и проверки
  mutation evidence. Любая правка вердикта — за lead, не за Гермесом.

Каждый субагент обязан вернуть команду, код возврата и отрывок лога; отчёт
субагента без evidence не принимается. Ты синтезируешь результаты сам и
отвечаешь за итоговый вердикт.

## 4. Что проверить (полный список)

### 4.1. Целостность кандидата и запрет релиза

- `git rev-parse HEAD`, `git status --porcelain`, `git branch --show-current`,
  `git log --oneline -5`, `git diff --stat b4a85c2..HEAD`; проверь, что
  изменённые файлы соответствуют §2 и нет посторонних/случайных правок.
- Ожидаемые файлы финального коммита `879e4e2`: docs EN+RU/HDAE, `cmd/mcprig/logs.go`
  и `cmd/mcprig/main.go` (удаление неиспользуемых обёрток `runLogs`/`runStdio`),
  `internal/manager/durability_phase2_test.go` и `internal/manager/manager_test.go`
  (ready-handshake, единственный `Wait`, SIGHUP через `signal.Notify`),
  `.github/workflows/ci.yml` (комментарий про 18 шагов), codemap — это части
  кандидата, а не посторонние правки.
- `git tag --points-at HEAD` и `git log --oneline -3 master` — `master` и тег
  `v0.9.5` не тронуты, новых тегов нет.
- Убедись, что никто не запускал релиз/публикацию: нет новых GHCR/Docker Hub
  тегов, нет `gh release create`/загрузки ассетов, `deploy/README.md` и
  `server.json` указывают на `0.9.5`.

### 4.2. Сборка, полные ворота и CI-скрипты (локально)

Зафиксируй SHA и окружение (`go version`, `docker version`, свободные порты):

```bash
go build ./...
go vet ./...
go test ./... -race -count=1 -p 1
bash scripts/docs-check.sh
bash scripts/release-docs-check.sh v0.9.5
bash scripts/tests/version-pins-test.sh
bash scripts/tests/release-docs-check-test.sh
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
make ci
```

Затем полные ворота **три раза подряд** (ловля флейков, Y4 40/40):

```bash
bash scripts/gate.sh --full   # прогон 1
bash scripts/gate.sh --full   # прогон 2
bash scripts/gate.sh --full   # прогон 3
```

Требования: rc=0 у всех команд; в `gate.sh --full` — `GATE OK (full)`,
`panel.cjs` — 40/40 (включая Y4), `gui-phase4.cjs` — все сценарии включая O3,
`contract-e2e` с `E2E_AUTH=1`, `sandbox-e2e` — 15/15 PASS (без SKIP),
deploy-matrix — PASS, `image-smoke` (Docker build + smoke) — PASS. Отдельно:

```bash
# отдельный contract-e2e требует поднятой парольной панели на E2E_BASE
# (по умолчанию http://127.0.0.1:9091), E2E_AUTH=1 и E2E_PASSWORD (E2E_USER,
# по умолчанию admin); проще взять прогон из gate.sh --full:
# E2E_BASE=http://127.0.0.1:<port> E2E_AUTH=1 E2E_PASSWORD=… bash scripts/contract-e2e.sh
bash scripts/sandbox-e2e.sh
MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh   # или из gate
bash scripts/image-smoke.sh
bash scripts/image-smoke.sh --scan  # если Trivy/сеть доступны; иначе явно пометить
```

Проверь, что `panel.cjs`/`gui-phase4.cjs`/`sandbox-e2e.sh`/`contract-e2e.sh`
не дают ложный успех на SKIP/`no tests to run` (guard'ы на месте и работают).

### 4.3. Документация, EN/RU и OpenSpec

- `bash scripts/docs-check.sh`: `links resolve`, `no personal paths`,
  `no orphans`, `language parity`, `anchors`, `doc freshness` — all ok, rc0.
- Паритет EN/RU всех изменённых пар: заголовки 1:1 по числу и уровню,
  `wc -m` в пределах ±5%; проверь `configuration.md`, `panel.md`,
  `dev/development.md`, `dev/release.md`, `install.md`, `upgrading.md`,
  `versioning.md` (и `CHANGELOG.md`/`CHANGELOG.ru.md` — зеркальность
  разделов и записей).
- `docs/CURRENT-GOAL.md`, `docs/decisions/0009-phase-7-acceptance.md`,
  `docs/checkpoints/C9-phase-7-acceptance.md`: нет выдуманных фактов CI/ворот
  (локальные прогоны, PR #112 и CI на `d4ceb07` записаны фактами; приёмка
  Гермесом помечена как ожидающая), есть ссылка на этот промт, SEC-04 —
  решение владельца `human-set`, релиз не выпускался.
- `docs/decisions/0002-phase-1-security.md`, `0008-...`, `C8-...`: SEC-04
  помечен «закрыто решением владельца 2026-12-16», нет старого
  `needs-decision` как открытого.
- `openspec validate --all` rc0, `docs/history/index.md` цел (если в него
  добавлялась строка) и нет битых ссылок.
- Сверь документацию с кодом по изменённой области: `configuration.md`
  (rateLimit/search_tools, 64 MiB queries), `panel.md` (`/login` switches,
  proxy-only 404 page, <32 warn, proxy header strip), `dev/development.md`
  (fuzz/soak, image-smoke), `dev/release.md`/`versioning.md`/`install.md`/
  `deploy/README.md` (digests, `@sha256`, 9 файлов, пины).
- `CHANGELOG.md`/`CHANGELOG.ru.md` `## [Unreleased]`: отражены все изменения
  фазы 7, без дублей и без записей о невыпущенном релизе.

### 4.4. Fuzz и soak smoke

```bash
go test ./internal/config -run '^$' -fuzz '^FuzzConfigLoad$' -fuzztime=5s
go test ./internal/mcpserver -run '^$' -fuzz '^FuzzSearchQuery$' -fuzztime=5s
go test ./internal/oauth -run '^$' -fuzz '^FuzzOAuthStoreLoad$' -fuzztime=5s
go test ./internal/oauth -run '^$' -fuzz '^FuzzCallbackQuery$' -fuzztime=5s
SOAK_DURATION=15 SOAK_WORKERS=4 SOAK_INTERVAL=1 SOAK_OUT="$PWD/.tmp/hermes-soak.json" bash scripts/soak.sh
```

(длительность smoke достаточна для проверки запуска/инструментов; полный soak
не заменяет приёмку). Зафиксируй rc, вердикт `SOAK OK/FAIL`, метрики и путь
JSON; временный JSON убери после отчёта (или оставь вне репозитория и укажи).
Если `soak.sh` или fuzz не запускаются — P1/P2 с причиной.

### 4.5. Безопасность и угрозы

Проверь отдельно по коду + живому стенду (paladin):

- `/login`: тема/язык сохраняются, `404` proxy-only отдаёт локализованную
  HTML-страницу без формы, `405` на прочие методы; нет отражённого XSS в
  `lang`/`theme`/`next`/ошибках; CSP/заголовки на месте.
- `AddServer` с `***` не сохраняет маску в `registry.json`; маска в
  `POST /api/servers` не утекает в ответ; OAuth/env/headers маскируются.
- `Cache-Control: no-store` на всех `/api/*`, включая 404/500.
- `safelog.Value` на `err` в `fail()` и env-логах: проверь CR/LF-инъекцию
  (в тесте и, если возможно, на живом логе).
- `search_tools` под `rateLimit` (`mcprig/search_tools`), отказ `throttled`
  и 429/ошибка с текстом; `perTool` остаётся рабочим.
- `queries-*.jsonl` 64 MiB/сутки: лишние строки не пишутся, `stats.dropped`
  растёт, предупреждение логируется, поиск не блокируется, после рестарта
  файл не растёт сверх бюджета; права файлов 0600.
- SEC-04: короткий `MCPRIG_PROXY_SECRET` — предупреждение, старт не
  запрещён, лимитер 10/мин работает (429 + Retry-After, общая корзина по
  адресу сокета, заголовок без секрета не затронут); документация не врёт.
- Секреты не попадают в логи/CHANGELOG/ответы/выгрузки; `make ci` gitleaks
  чистый; `git grep` по добавленным строкам не находит токенов/ключей.
- Dockerfile/образы: нет секретов в слоях, `--scan` (если доступен) —
  HIGH/CRITICAL с исправимой версией валит.

### 4.6. Регрессии и mutation evidence

- Для ключевых исправлений проверь, что тест действительно ловит поломку
  (в отдельной временной копии репозитория: правку в кандидате не делай):
  `AddServer` маска `***` (`TestAddServerDropsMaskedValues`),
  `item.Error` scrub (`TestSetSkillsScrubsItemError`),
  `EACCES`→`409` (`TestSkillFsPermissionMapsToConflict`),
  browse precheck (`TestPhase2BrowseOpenAllBusyRejected`),
  `no-store` (`TestPhase7APIResponsesNoStore`),
  `safelog` (`TestPhase7FailAndEnvLogsSanitizeError`),
  `search_tools` rateLimit (`TestRateLimitCoversSearchTools`),
  queries бюджет (`TestQueriesLogRespectsDailyBudget`),
  login switches/proxy-only page (`TestLoginPageLanguageAndThemeSwitches`,
  `TestAuthOffWithCredentialsUsesModeNone`), `startAuth` O3 в GUI,
  SEC-04 warn (`TestPhase7ShortProxySecretWarnsAndStarts`).
- Проверь root-skip/структурные тесты (без `t.Skip` под root), race-тесты,
  reload race expected-refusal, timeout песочницы 5 с, `contract-e2e` guard.
- Зафиксируй мутации/падающие тесты в ledger с evidence (команда, rc, лог).

### 4.7. Установка кандидата на хост и пользовательский сценарий

Это живая приёмка на хосте, где работает mcprig (если хост/сервисы
недоступны — явно напиши «не проверено — недоступно» и причину; PASS без
этого раздела невозможен):

1. **Сборка из проверяемого HEAD:** собери бинарник из кандидата с
   `-X main.version=<version>-pre.<sha>` (version — например
   `0.9.6-pre` или как принято в `docs/en/dev/release.md`; не выдавай за
   релиз). Проверь `go version -m`.
2. **Бэкап и атомарная установка:** сохрани установленный бинарник,
   `registry.json`, `env`/`seed.json` панели и systemd-юнит в
   `$MCPRIG_DATA_DIR/backups/<timestamp>-accept-<version>/`; поставь
   кандидата временным именем и атомарно `mv -f` на место
   (`~/.local/bin/mcprig`, если он там установлен — сверь `which mcprig` и
   юнит); `systemctl --user restart mcprig.service`; проверь
   `systemctl --user is-active mcprig.service` и журнал
   `journalctl --user -u mcprig.service -n 100 --no-pager`.
3. **CLI и состояние:** `mcprig --version` (или `mcprig serve --version`,
   если бинарник не принимает `--version`; зафиксируй), `mcprig doctor`
   (`итог: 0 проблем` или объясни), `mcprig status`, `/healthz` панели и
   каждого набора, `ss -ltnp`/`ss -ltnup` — порты панели/наборов на месте,
   нет лишних/занятых чужих портов.
4. **Наборы и ключи:** перечисли `GET /api/state` / `mcprig status`; сделай
   stop/start каждого autostart-набора (или безопасный рабочий набор);
   проверь перезагрузку набора без перезапуска: кнопка/маршрут панели
   `POST /api/sets/<id>/reload` или SIGHUP процессу набора (отдельной
   команды `mcprig reload` в CLI нет — сверься с `docs/en|ru/cli.md`),
   подтверди в ответе/статусе `reloaded:true` (или `restartNeeded` без
   ошибки), а после reload — работающие порт, ключ и инструменты набора;
   проверь выдачу/работу ключа (без ключа — `401`, с ключом — `200`;
   создание/удаление временного ключа только если это безопасно и с
   уборкой), список переменных без значений.
5. **MCP-тулы:** по Streamable HTTP с ключом набора (`POST /mcp`) выполни
   `tools/list`, `list_servers`, `list_commands`, `search_tools`, а также
   `invoke_command` на `echo`-инструменте (из имеющегося набора или
   временного набора на свободном порту с фикстурой `testmcp`; после —
   останови и удали временный набор/сервер, порт освободи). Проверь
   `tools/call` `tools/list`/`search_tools` на ошибки формата и секреты в
   ответах.
6. **OAuth/TLS callback/redirect_uri + refresh:** на живом стенде, если он
   доступен (Keycloak/провайдер или `scripts/dev-real-set.sh`/живой набор с
   OAuth): проверь redirect_uri (`http(s)://<panel host>:<port>/oauth/callback`,
   `https` при собственном TLS панели, `MCPRIG_PUBLIC_URL` главнее), маршрут
   `/oauth/callback` (state, без сессии браузера), обмен кода и refresh
   (включая `offline_access`/роль Keycloak, если применимо), а также
   `mcprig doctor` и панель authorize-статус. На хосте фазы внешний
   OAuth/Keycloak-стенд отсутствует: известные локальные доказательства —
   TLS-панель `:9133` + stub AS `:9132` (`redirect_uri` https, DCR,
   callback 400 на неизвестный state/`access_denied`) и unit
   `go test ./internal/downstream -run TestOAuthFlowAgainstFakeAS -v -count=1`
   PASS (flow+refresh против fake AS); живой обмен кода и refresh через
   реального провайдера не проверялись. Если живого OAuth-провайдера нет —
   перечисли, что именно не проверено и почему; не выдумывай результат.
   TLS-панель (cert/key) проверь на временном инстансе, если возможно, без
   поломки рабочей.
7. **Панель и GUI EN/RU:** headless-браузер (Playwright или `panel.cjs`/
   `gui-phase4.cjs` + ручной обход) в EN и RU, темы dark/light (и w98, если
   доступно), ширины **1280** и **390** px (при возможности также 768 и
   375): страницы Overview, Sets, набор Overview/Servers/Tools/Search/
   Skills/Calls/Keys/Logs, All servers, Variables, Statistics, `/login` с
   переключателями EN/RU/темы, proxy-only страница-объяснение. Требования:
   нет ошибок консоли, нет 404 ассетов, нет горизонтального переполнения,
   один видимый `h1`, skip-link, `role="alert"`, видимый `:focus-visible`,
   клавиатурная навигация (Tab/Shift+Tab/Enter/Escape/стрелки в меню
   оформления), цели не меньше 40 px (по якорям проекта).
8. **Логи и здоровье:** в журнале панели/наборов после рестарта и сценария
   нет новых `ERROR`/`WARN`, нет `закрытие менеджера … signal: killed`,
   нет утечек секретов; `/healthz` зелёный.
9. **Уборка:** удали временные наборы/серверы/ключи/порты/контейнеры/
   каталоги, которые создал; останови временные инстансы; восстанови
   прежний бинарник из бэкапа, если lead не попросил оставить кандидата
   (зафиксируй решение и путь бэкапа). Оставь `mcprig.service` в рабочем
   состоянии (`systemctl --user is-active mcprig.service` → `active`).

### 4.8. Docker

- `bash scripts/image-smoke.sh`: сборка `slim` и `full`, `serve --version`,
  `/healthz` и `HEALTHCHECK`, `npx -y cowsay hi` — rc0, `IMAGE SMOKE OK`.
- `bash scripts/image-smoke.sh --scan` — если Trivy/сеть доступны; иначе
  явно пометь unavailable and why.
- Проверь `.github/workflows/ci.yml` job `docker`: без `if`-фильтра по
  путям, запускает `scripts/image-smoke.sh --scan`; `make ci-image` ведёт в
  тот же smoke. Образы/контейнеры после проверки убери (`docker rmi`/`rm`
  только созданные тобой `mcprig:ci-*`/`mcprig-smoke-*`).

### 4.9. CI (GitHub)

- Для точного SHA кандидата: `gh pr checks 112 --watch` или
  `gh api`/`gh run list --commit <sha>`; ждать все зелёные checks. Известные
  результаты на `d4ceb07`: все 16 PR-проверок `state success` — 12 jobs
  `ci.yml` (`verify` 8m20s, `macos` 8m46s после rerun, `windows` 5m10s,
  `lint` 51s, `vuln` 42s, `secrets` 46s, `docs` 51s, `web` 6s,
  `acceptance` 2m32s, `sandbox-e2e` 1m0s, `contract-e2e` 1m43s, `docker`
  1m9s; run `49940796293`); CodeQL `analyze (go)` 8m54s +
  `analyze (javascript-typescript)` 59s + aggregate CodeQL (run
  `49940796332`); `review` (`dependency-review`) 8s (run `49940796303`).
  `dependabot-automerge` в PR-проверках отсутствует: workflow с
  `if: github.actor == 'dependabot[bot]' …` для обычного PR не запускается.
  Первая попытка `macos` (job `153928001268`) была cancelled через 15m1s
  из-за инфраструктуры GitHub (annotation `The job was not acquired by
  Runner of type hosted even after multiple attempts`, notice о capacity
  constraints macOS arm64), не из-за кода; после
  `gh run rerun 49940796293 --failed` `macos` прошёл success за 8m46s (job
  `153936538802`), остальные jobs стали success. Подтверди фактические
  run id, длительности, статусы на проверяемом HEAD; `macos`, `windows`,
  CodeQL и `docker` обязательны.
- Если checks на фактическом HEAD не завершены/красные или расходятся с
  заявленным списком — это не PASS: запиши, каких проверок не хватает, и
  верни FAIL/неполный вердикт с точным перечнем.
- Проверь, что CI не содержит дыр (path-фильтр Docker убран, `docker` не
  пропускается на push в `master`, release-workflow не запускался).

## 5. Формат находок и вердикта

Каждая находка — отдельная запись:

```
ID: H-<номер>
Severity: P1 | P2 | P3
Title: <кратко>
file:line: <точный путь:строка> (или шаг воспроизведения, если не код)
Воспроизведение: <команда/шаги, окружение, SHA>
Ожидалось / Фактически: <конкретно; для чисел — значения и механизм>
Evidence: <фрагмент вывода/лога, rc, ссылка на лог вне репозитория>
Предлагаемое исправление: <кратко, без правки кандидата>
Блокер релиза: да/нет
```

- **P1** — блокер релиза: дыра безопасности/утечка секретов/потеря данных,
  красные ворота/CI, сломанный пользовательский сценарий, ложный успех
  (SKIP/`no tests to run` как PASS), расхождение документации с кодом в
  наблюдаемом поведении, невыполненное требование фазы 7, невозможность
  воспроизвести установленную сборку из HEAD.
- **P2** — серьёзный дефект, требующий исправления до релиза или явного
  решения владельца (флейк, неполное покрытие, неточность документации не в
  критичном месте, неполная уборка, отсутствие проверки живого стенда).
- **P3** — мелочь/стилистика/улучшение, не блокирует релиз.

Итог — отдельный блок в начале и конце отчёта:

- **Вердикт: PASS или FAIL** (при любой P1 — только FAIL; если что-то не
  проверено из-за недоступности — явно перечисли и реши, достаточно ли этого
  для PASS; для релиза требуется полная проверка).
- **Проверяемое дерево:** SHA, ветка, грязное/чистое, PR/URL.
- **Команды и результаты:** таблица «команда | rc | время | итог/фрагмент»
  по всем §4.
- **Findings ledger:** все P1/P2/P3 (или «не найдено» с перечнем
  проверенного).
- **Не проверено / недоступно:** список с причинами (например, живой
  OAuth-провайдер, Trivy-сеть).
- **Уборка и откат:** что удалено, какой бэкап и где лежит, состояние
  `mcprig.service` после приёмки.
- **Рекомендация по релизу:** можно ли выпускать тег/релиз после устранения
  находок; напоминание: релиз выпускает владелец/lead после PASS, не Гермес.

## 6. Запреты и правила

- **Запрещено:** выпускать релиз/тег/публикацию (`git tag`, `git push`
  тега/`master`, `gh release create`, `docker push`, GHCR/Docker Hub),
  править `master`, коммитить/пушить/править файлы кандидата, «чинить»
  находки в кандидате до вердикта, удалять чужие наборы/бэкапы/контейнеры,
  публиковать отчёт во внешние каналы, выдумывать результат непроверенного.
- **Разрешено:** читать репозиторий и логи, запускать ворота/тесты/fuzz/soak
  smoke/Docker-smoke, поднимать временные инстансы/наборы/контейнеры на
  свободных портах вне рабочих, устанавливать кандидата на хост по
  процедуре §4.7 с бэкапом и возвратом, писать временные evidence-файлы вне
  репозитория (`mktemp -d`), отвечать отчётом в чат (и, если попросят,
  положить отчёт файлом вне репозитория или по указанному пути).
- После проверки **убери за собой**: временные каталоги, наборы, ключи,
  контейнеры/образы `mcprig:ci-*`, фоновые процессы; проверь,
  `mcprig.service` активен и хост не сломан; сообщи, что убрано.
- Если субагент недоступен/упал — запиши это явно в отчёт и не подменяй
  молча; отсутствие обязательного субагента — риск для PASS.
- В отчёте используй только проверяемые факты и точные значения; всё
  непроверенное помечай «не проверено» с причиной.

**Верни: вердикт PASS/FAIL, полный отчёт по §5 и подтверждение уборки.**
