# 0006 — Фаза 5: тесты, CI и регрессии

- **Дата:** 2026-12-16
- **Статус:** принято, реализовано; финальные локальные ворота на `a4a7f2d`:
  `make ci` — exit 0, 491 с, `CI LOCAL OK`; `bash scripts/gate.sh --full` —
  exit 0, 582 с, `GATE OK (full)`; `go test ./internal/toolout -race -count=1`
  — exit 0, 2 с; мутация M8 ловится (`TestSweepReportsUnreadableSetDir` FAIL,
  exit 1). Повторное ревью proctor и arbiter на `c53829d` — оба PASS (0
  блокеров/major). Ветка `openchamber/phase-5-tests` от `dev` `5ba7e42`:
  `c53829d` (`fix(phase-5): тесты, CI и регрессии — закрыть 7 MEDIUM-гэпов
  аудита`) → `7863162` (docs/HDAE/спеки/codemap) → `a4a7f2d` (`fix(phase-5):
  Windows-совместимый тест ошибки обхода Sweep через readDirHook`) →
  `1a04656` (`docs(phase-5): codemap после readDirHook и финальные факты
  a4a7f2d`). PR [#109](https://github.com/akrhin/mcprig/pull/109) в `dev`
  открыт, не смержен; master, тег и релиз не трогались. GitHub CI на
  `7863162` упал только `windows` (`TestSweepReportsUnreadableSetDir`), на
  `a4a7f2d` (run 49812140019) — `verify`/`acceptance`/`contract-e2e`/
  `sandbox-e2e`/`lint`/`secrets`/`docs`/`vuln`/`web`/`docker`/`windows`/CodeQL
  pass, `macos` отменён раннером инфраструктурно; на финальном HEAD `1a04656`
  GitHub CI run 49817191790 — **все 16 checks pass** (`macos` 5m45s после
  rerun: первый заход отменён инфраструктурно «The job was not acquired by
  Runner of type hosted even after multiple attempts» / capacity macOS arm64,
  повторный запуск успешен; `windows` 3m39s, `verify` 8m36s, `acceptance`
  2m44s, `contract-e2e` 46s, `sandbox-e2e` 44s, `lint` 47s; `secrets`/`docs`/
  `vuln`/`web`/`docker`/CodeQL/review pass). Если после этой docs-правки
  выйдет новый docs-only коммит, его CI идёт отдельно и заранее не
  заявляется. Мерж, тег и релиз не выпускаются.
- **Провенанс:** план фазы и решения — `human-set`; конкретные тесты, швы,
  скрипты и CI-шаги — `agent-proposed`; поведение — `fixed-by-test`
- **Ветка:** `openchamber/phase-5-tests` (база `dev` `5ba7e42`)
- **План:** план исправления аудита 2026-12-15, фаза 5 (7 MEDIUM-гэпов
  аудита `tests.md`)

## Контекст

Фазы 1–4 закрыли безопасность, целостность, платформы и GUI/UX
([0002](0002-phase-1-security.md), [0003](0003-phase-2-integrity.md),
[0004](0004-phase-3-platforms.md), [0005](0005-phase-4-gui.md)). Аудит
`tests.md` от 2026-12-15 нашёл семь MEDIUM-гэпов в тестах и воротах:

- лок каталога данных не проверялся на освобождение при ошибке `New` после
  `lockDataDir` (битый `MCPRIG_PASSWORD_HASH`, сбой `registry.Open` или
  `NewSecrets` из-за `env.json`);
- `oauth.Store` не проверял откат памяти при ошибке записи `Save`/`SaveClient`
  (блокер на месте файла — непустой каталог);
- `fillFromLock` для остановленного набора включал в промт записи
  `toollock.Entry` с `Stale: true`, которые панель уже скрывает;
- bwrap-песочница (`scripts/sandbox-e2e.sh`) не шла в CI;
- три race-теста не проверяли результат (только отсутствие гонки);
- root-skip chmod-тесты (`t.Skip` под root) маскировали проверки жизненного
  цикла и откатов; `internal/toolout/posix_test.go` после замен стал мёртвым;
- контрактный набор с `E2E_AUTH=1` не входил в ворота и CI и не умел входить
  в парольную панель (`POST /api/login`, cookie jar, `Origin`).

Побочно аудит потребовал двух прод-фиксов в поведении: промт остановленного
набора пропускает stale-инструменты, а `scrubDataDir` срезает абсолютный путь
каталога данных и в native-, и в slash-форме (на Windows ошибка `skillsDir`
приходит через `/`). Также в CI `acceptance` не запускал `gui-phase4.cjs`
(остаток фазы 4), а одиночный тайминг-флейк `TestSandboxCallTimeout` ронял
прогон.

## Решения

1. **Лок отпускается при любой ошибке `New` после `lockDataDir`.**
   `internal/manager/lock_test.go`: `TestNewReleasesLockOnAuthError` (битый
   `PasswordHash` — `New` возвращает ошибку с `MCPRIG_PASSWORD_HASH`,
   `manager.pid` остаётся, повторный `New` успешен) и
   `TestNewReleasesLockOnRegistryAndSecretsError` (для `registry.json` и
   `env.json` на месте файла — непустой каталог, `New` падает, после снятия
   блокера повторный `New` успешен; `manager.pid` на месте). Прод-код не
   менялся: он уже отпускал лок в defer, тесты это фиксируют. **Провенанс:**
   `human-set` (гэп аудита), `agent-proposed` (форма тестов),
   `fixed-by-test` (M3).
2. **Откат памяти `oauth.Store` при ошибке записи.** `internal/oauth/store_test.go`:
   `TestStoreSaveRollsBackOnWriteError` и
   `TestStoreSaveClientRollsBackOnWriteError` — непустой каталог на месте
   `oauth.json`/`oauth-clients.json` (rename временного файла не проходит;
   root-proof и Windows-proof), `Save`/`SaveClient` отвечают ошибкой
   `oauth: записать`, старые токен/`ClientInfo` целы, новый ключ не появился,
   `.tmp-*` не осталось, после снятия блокера запись и переоткрытие
   `OpenStore` видят новое значение. **Провенанс:** `human-set` (откат при
   сбое), `agent-proposed` (структурный блокер без chmod),
   `fixed-by-test` (M2, M2b).
3. **Промт остановленного набора не показывает stale.** `internal/manager/prompt.go:226`
   (`fillFromLock`): `if entry.Stale { continue }`. Живые инструменты в
   промте, stale — нет, заметка `набор не запущен, схемы недоступны` на месте.
   Тест `internal/manager/prompt_test.go` `TestSetPromptSkipsStaleTools`.
   **Провенанс:** `human-set` (согласованность с панелью), `agent-proposed`
   (правка), `fixed-by-test` (M1).
4. **Песочница в CI.** `.github/workflows/ci.yml` — job `sandbox-e2e`
   (`ubuntu-latest`, `timeout-minutes: 10`): `apt-get install bubblewrap`,
   `sysctl -w kernel.apparmor_restrict_unprivileged_userns=0 || true`,
   `bash scripts/sandbox-e2e.sh` (скрипт сам валит `SKIP`). Требует
   `bubblewrap`; на macOS/Windows job не гоняется. **Провенанс:**
   `human-set` (ворота), `agent-proposed` (шаги job).
5. **Три race-теста с ассертами.** `internal/manager/panel_audit_test.go`
   `TestStartReadsProcStateUnderLock` (ошибка «нет активного ключа»),
   `internal/mcpserver/reload_test.go` `TestReloadDuringCallsIsRaceFree`
   (atomic-счётчики, успех > 0, контрольный `list_commands` свежим клиентом),
   `internal/mcpserver/toolout_test.go` `TestToolOutURLConcurrentReloadRead`
   (обе ветки `path`/`URL` и допустимый результат в цикле). **Провенанс:**
   `human-set` (ассерты), `agent-proposed` (конкретные проверки),
   `fixed-by-test`.
6. **Структурные замены root-skip chmod-тестов** (без `chmod`/`t.Skip`):
   `internal/mcpserver/quarantine_test.go` (`<lock>.lock` каталог, удалён
   `denyWrite`), `internal/manager/skills_edit_api_test.go`
   `TestSkillDeleteRenameFailureKeepsData` (непустой каталог по trash-пути,
   `ENOTEMPTY` → `500`, `SKILL.md` цел, после снятия — `DELETE 200`),
   `internal/manager/skills_api_test.go`
   `TestSetSkillsServerDirBrokenErrorScrubbed` (обычный файл на месте
   `skillsDir` → `ENOTDIR` в `Errors`, путь срезан; `ToSlash` для Windows;
   плюс `TestScrubDataDirCutsNativeAndSlashPrefix`), `cmd/mcprig/startstatus_test.go`
   `TestStartStatusUnavailablePath` (путь-файл вместо каталога →
   `statusFileFor` ошибка, `PrewarmOnContact` true),
   `internal/registry/store_test.go` `TestFailedWriteKeepsMemory` (непустой
   каталог `registry.json`), `internal/toolout/toolout_test.go`
   `TestSweepReportsUnreadableSetDir` (файл на месте `sets/s1/tool-out`; после
   `a4a7f2d` — через подмену `readDirHook`) и
   `TestSweepReportsRemoveFailure` через шов
   `internal/toolout/toolout.go:204 var removeFileHook = removeFile`,
   `internal/mcpserver/toolout_test.go` `TestTruncateResultRepairsDumpDirPermissions`
   без root-skip. Удалён ставший неиспользуемым `internal/toolout/posix_test.go`.
   **Провенанс:** `human-set` (убрать root-skip), `agent-proposed` (сбои
   структурой), `fixed-by-test` (M6, полный прогон ворот).
7. **Прод-фикс scrub в slash-форме.** `internal/manager/skills.go:201`
   `scrubDataDir(text, dataDir)` срезает `dataDir + os.PathSeparator` и
   `strings.ReplaceAll(dataDir, \, /) + "/"`; `apiSetSkills` (`skills.go:237`)
   применяет его до `config.ScrubSecrets`. Покрыто
   `TestScrubDataDirCutsNativeAndSlashPrefix` и
   `TestSetSkillsServerDirBrokenErrorScrubbed`. **Провенанс:** `human-set`
   (Windows-ошибка приходит с `/`), `agent-proposed` (хелпер),
   `fixed-by-test` (M7, ревью-находка).
8. **Contract suite с `E2E_AUTH=1` в воротах и CI.** `e2e/contract_test.go`:
   cookie jar в `TestMain`; при `E2E_AUTH=1` — `POST /api/login`
   (`E2E_USER`, по умолчанию `admin`; `E2E_PASSWORD` обязателен, без него
   ошибка), `Origin` для небезопасных методов, `TestContractAPIRequiresAuth`
   отдельным анонимным клиентом без jar. `scripts/contract-e2e.sh`:
   пробрасывает `E2E_AUTH`/`E2E_PASSWORD` (уже экспортированные) без передачи
   пароля через argv. `scripts/gate.sh --full` поднимает вторую изолированную
   парольную панель на свободном порту 9130–9189 (не 9190), сбрасывая
   унаследованные `MCPRIG_TEST_PORT_BASE`, `MCPRIG_AUTH`,
   `MCPRIG_PASSWORD_HASH`, `MCPRIG_PROXY_SECRET`, генерирует пароль
   (`openssl rand -hex 16`, fallback `/dev/urandom`), не печатает его, гасит
   обе панели в cleanup. `.github/workflows/ci.yml` — job `contract-e2e`
   (`ubuntu-latest`, сборка `mcprig`, панель на 9150 с `MCPRIG_PASSWORD`,
   ожидание `/healthz`, `E2E_AUTH=1 E2E_PASSWORD`, `scripts/contract-e2e.sh`).
   **Провенанс:** `human-set` (контрактный вход в воротах), `agent-proposed`
   (вход, порт, секрет через env), `fixed-by-test` (M4, standalone прогон).
9. **`gui-phase4.cjs` в CI acceptance.** Job `acceptance` запускает
   `panel.cjs` (28 шагов без `ACC_DAP`) и `gui-phase4.cjs` (17 шагов) на той
   же панели; `timeout-minutes` 8 → 12. **Провенанс:** `human-set` (закрыть
   остаток фазы 4), `agent-proposed` (таймаут), `fixed-by-test`.
10. **Флейк `TestSandboxCallTimeout`.** В
    `internal/mcpserver/sandbox_timeout_test.go` порог удержания `elapsed`
    2500 ms → 3500 ms (spawn bwrap под `-race`); отсутствие таймаута
    по-прежнему ловится ошибкой/`DeadlineExceeded`. **Провенанс:**
    `human-set` (стабилизировать флейк без ослабления смысла),
    `fixed-by-test`.
11. **Windows CI-фикс `a4a7f2d` — `readDirHook` для `Sweep`.** На GitHub CI
    job `windows` упал в `TestSweepReportsUnreadableSetDir`: `ошибка обхода
    потерялась, отчёт: {Removed:1 Freed:10}` (runs 49809903638 / 49812140019):
    Windows `os.ReadDir` на обычном файле вместо каталога не даёт ошибку, так
    что фикстура «файл на месте `sets/s1/tool-out`» не воспроизводила
    unreadable-каталог. В `internal/toolout/toolout.go:207` добавлен шов
    `var readDirHook = os.ReadDir` рядом с `removeFileHook` (`:204`) и
    использован в `sweepDir` (`:209`); `TestSweepReportsUnreadableSetDir`
    переписан через подмену `readDirHook` с
    `fs.PathError{Op:"readdir", Path: setDir, Err: errors.New("injected
    unreadable dir")}`, `t.Cleanup` возвращает шов; тест проверяет
    err/путь, `rep.Removed == 1`, целость `stuck` и удаление `free`.
    Проверено: `go test ./internal/toolout -race -count=1` — exit 0, 2 с;
    мутация M8 (в `Sweep` отключить запись `firstErr`) —
    `TestSweepReportsUnreadableSetDir` FAIL, exit 1
    (`toolout_test.go:195: ошибка обхода потерялась`). **Провенанс:**
    `human-set` (Windows — поддерживаемая цель CI), `agent-proposed`
    (`readDirHook`), `fixed-by-test` (M8, windows job на `a4a7f2d` pass).

## Не-цели

Fuzz-цели и soak-скрипт (опционально, по слову владельца — не запрашивались);
прочие root-skip chmod-тесты вне списка аудита (например
`internal/mcpserver/skills_dir_test.go`, `internal/registry/skills_test.go`) не
трогались; контракт API, поведение прода вне двух названных фиксов,
релиз/тег/публикация.

## Следствия и риски

- **GitHub CI и PR #109:** ветка запушена, PR
  [#109](https://github.com/akrhin/mcprig/pull/109) в `dev` открыт, не
  смержен, master/тег/релиз не трогались. История: на `7863162` CI упал
  только `windows` (`TestSweepReportsUnreadableSetDir`: `ошибка обхода
  потерялась, отчёт: {Removed:1 Freed:10}`), исправлено в `a4a7f2d`; на
  `a4a7f2d` (run 49812140019) pass: `verify`/`acceptance`/`contract-e2e`/
  `sandbox-e2e`/`lint`/`secrets`/`docs`/`vuln`/`web`/`docker`/`windows`/CodeQL,
  job `macos` отменён раннером (аннотация «The job was not acquired by Runner
  of type hosted even after multiple attempts», capacity macOS arm64). На
  финальном HEAD `1a04656` GitHub CI run 49817191790 — **все 16 checks pass**;
  `macos` 5m45s после rerun (повторный запуск успешен), `windows` 3m39s,
  `verify` 8m36s, `acceptance` 2m44s, `contract-e2e` 46s, `sandbox-e2e` 44s,
  `lint` 47s, `secrets`/`docs`/`vuln`/`web`/`docker`/CodeQL/review pass. Если
  после этой docs-правки будет новый docs-only коммит, его CI идёт отдельно и
  не заявляется заранее.
- **Windows/macOS локально не запускались:** Windows job прошёл на `a4a7f2d` и
  `1a04656` после фикса `readDirHook`; `macos` — зелёный на `1a04656` после
  rerun; локально платформенные прогоны не гонялись, кросс-компиляция и ветки
  проверены ревью, Windows-safe пути (`ToSlash`, slash-форма `scrubDataDir`,
  `readDirHook`) покрыты юнит-тестами.
- **`TestSkillDeleteRenameFailureKeepsData`** ожидает `500` для `ENOTEMPTY` и
  не покрывает документированный путь `EACCES`→`409`; фикстура привязана к
  схеме `.deleted-<pid>-<seq+1>` (поведение прода не менялось).
- **Имена `TestQuarantine*` `...WriteError`** теперь моделируют отказ лока
  (`<lock>.lock`), а не права: поведение то же, имя историческое; в
  `quarantine_test.go` остался root/chmod-подтест unreadable lock file вне
  списка аудита.
- **Повторное ревью proctor/arbiter на `c53829d`:** оба **PASS**, 0
  блокеров/major; находки первого раунда (`GAPS FOUND` / `CHANGES REQUIRED`:
  Windows `\` в `skillsDir`-тесте, slash-формы `scrubDataDir`, потеря покрытия
  `Sweep` и `item.Error`, минорные скрипты) закрыты до `c53829d`.
  - **arbiter (PASS):** остаточные minor-риски — `gate.sh` сбрасывает не все
    унаследованные `MCPRIG_*` (например `MCPRIG_USER`/`HOST`/`BIND_IP`/
    `PUBLIC_URL`/`ALLOWED_HOSTS`/`TLS`), в чистом CI и на текущем хосте не
    проявляется; `scrubDataDir` не нормализует `dataDir` с хвостовым
    разделителем (унаследованный край); `TestSkillDeleteRenameFailureKeepsData`
    покрывает только `ENOTEMPTY`; `removeFileHook` — пакетная переменная,
    тесты `internal/toolout` должны оставаться последовательными; docs-коммит
    — отдельный шаг.
  - **proctor (PASS):** 7 MEDIUM-гэпов закрыты содержательно, тесты
    достаточны; остаточные неблокирующие — wiring `item.Error = scrub(item.Error)`
    (`internal/manager/skills.go`) структурно без chmod не воспроизводится
    (helper `scrubDataDir` и серверные ошибки через API покрыты); reload-race
    допускает in-flight ошибки `CallTool` (полная поломка ловится
    `successes==0` и свежим клиентом, частичная деградация — нет);
    `TestSandboxCallTimeout` — порог 3.5 с шире сна фикстуры 3 с (полный отказ
    таймаута ловится `err`/`DeadlineExceeded`/перезаездом сессии), тест всё ещё
    `t.Skipf` без bwrap, а CI job `sandbox-e2e` гоняет `internal/sandbox`, не
    sandbox-тесты `mcpserver`; `TestStartStatusUnavailablePath` не отличает
    ранний `return` до `StartStatus` (унаследовано); `sandbox-e2e.sh` и
    `contract-e2e.sh` пройдут зелёным при `-run` без совпадений (не введено
    этим диффом); `E2E_PASSWORD`/`E2E_USER` в доках исправлены docs-коммитом
    `7863162`.
