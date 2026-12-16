# C4 — Фаза 3: жизненный цикл, архитектура, платформы

- **Дата:** 2026-12-16
- **Этап:** фаза 3 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-3-platforms`, база `dev` `1005e4f`; код
  `8939e98` + финальный docs-коммит, PR
  [#107](https://github.com/akrhin/mcprig/pull/107) в `dev`; мерж — за lead;
  тег и релиз не выпускаются
- **Статус:** завершена, локальные ворота и GitHub CI зелёные (2026-12-16)
- **Хронология:** `7b49aff` (код/CI/тесты) → `aa75c5b`
  (docs/specs/HDAE/codemap) → `8939e98` (`fix(phase-3): исправить
  macOS/Windows провалы CI`) + финальный docs-коммит

## Что сделано

- **Платформенный слой `internal/platform`** (новый пакет, build tags):
  `LockFile`/`UnlockFile` (Unix `flock`; Windows `LockFileEx`, `ErrLocked`),
  `FileIdentity` (Linux `Ctim`, Darwin `Ctimespec`, Windows
  `CreateFile(BACKUP_SEMANTICS|OPEN_REPARSE_POINT)` + `GetFileInformationByHandle(Ex)`
  → `ChangeTime`, `FileIndex`, том), `ProtectFile`/`ProtectDir` (Unix `chmod`;
  Windows protected DACL: текущий пользователь, `SYSTEM`, `Administrators`,
  наследование для каталогов), `DefaultStateDir`/`DefaultConfigDir`/
  `DefaultDataDir` (Unix XDG; Windows `%LocalAppData%\mcprig` /
  `%AppData%\mcprig`), `SyncDir` (Unix fsync; Windows no-op),
  `ChildAttr`/`KillGroup`/`KillPID`/`Getpgid`/`SignalOf`/`TerminateProcess`/
  `Job`. Удалены `fingerprint_*.go`, `procattr_*.go`, `sysproc_*.go`,
  тестовые ctime-шимы `skills_downstream_ctime_{darwin,linux}_test.go`.
- **A1 parent-death.** Unix pipe-сторож: родитель держит write-конец, ребёнок
  читает read-конец fd 3 (`MCPRIG_PARENT_WATCHDOG_FD` у `serve`,
  `MCPRIG_WATCHDOG_FD` у `child-guard`); внешний `SIGKILL` родителя → EOF →
  сторож гасит группу и выходит `143`, `serve` штатно останавливается. Linux
  `Pdeathsig:SIGTERM` — бэкстоп. Тест
  `TestGuardKillsTreeWhenParentDies` работает на Linux и macOS через pipe;
  отдельный Linux-тест `TestGuardPdeathsigBackstop`. Windows: сторожа нет,
  сервер/набор входят в `Job` с `KILL_ON_JOB_CLOSE`
  (`TestStartLockedPassesWatchdogPipe`, `TestSetTreeDiesWithParentWatchdog`,
  `TestJobTerminatesSetProcess`). Известное ограничение: Job назначается после
  `Start`, а downstream — после connect-рукопожатия; внук, порождённый до
  назначения, может ускользнуть — документировано, детерминированно тестами не
  воспроизводится. Job-путь (`TerminateJobObject`, `KILL_ON_JOB_CLOSE`,
  закрытие Job) проверяется тестами на `windows-latest`.
- **A2 shutdown.** Бюджеты разделены: панель — `DefaultShutdownBudget = 12s`
  против `TimeoutStopSec=15`, `serve` — `serveShutdownBudget = 8s` против
  `TimeoutStopSec=10` (запас 2 с); `TestServeShutdownBudgetFitsSystemdStop`
  парсит оба unit-файла и проверяет оба числа. Один дедлайн на сигнал, фазы
  параллельно: HTTP `srv.Shutdown`, `stopHealthLoop` + отмена зависшей
  health-пробы (`healthCache` наследует base-контекст, проба в горутине;
  `TestHealthCacheBaseCancelAbandonsHangingLoad`), `browse.closeAll`,
  `Runtime.CloseUntil` (ожидание лока, `SIGTERM` grace, подтверждение `SIGKILL`
  в остатке), `notify.drain`/вебхуки с ретраями по остатку. Лок data-dir
  удерживается до дренажа HTTP-хендлеров или дедлайна
  (`closeUntilDrained`/`finishClose`/`shutdownWith`), затем отпускается. `serve`
  и `stdio`: `cleanupPhases`/`runCleanup` закрывают менеджер,
  `ServerLogs.Close`, `stats.History` и трассировку в общем дедлайне (каждая
  фаза не больше раза, зависшая не блокирует остальные;
  `TestRunCleanupHangingPhaseBounded`); `ServerLogs.Close` закрывает файлы
  (нужно на Windows, чтобы удалить каталог набора). Допуски тестов остановки
  масштабируются `shutdownTestSlack(budget) = max(500ms, budget/2)` в
  shutdown/order/notify-тестах. Тесты:
  `TestCloseWithHangingProbeFitsShutdownBudget`,
  `TestCloseKillsSetWhenSetLockHeld`, `TestRunHangingHTTPConnectionFitsShutdownBudget`,
  `TestCloseWithAllPhasesHangingFitsBudget`,
  `TestShutdownHoldsDataDirLockUntilHTTPDrain`,
  `TestShutdownReleasesDataDirLockAtDeadline`, `TestNotifyDrainBoundedByContext`,
  `TestWaitShutdownHonorsDeadline`, `TestRunCleanupHangingPhaseBounded`,
  `TestServeShutdownBudgetFitsSystemdStop`,
  `TestHealthCacheBaseCancelAbandonsHangingLoad`.
- **A3 reload.** `transportRestart` добавляет `toolOutTtl`/`toolOutMax`;
  `keepLiveTransport` не скрывает неприменённое; API `reloaded:false` +
  `reason`, set view `reloadError` при `restartNeeded`. Тесты:
  `TestTransportRestartFields`, `TestReloadTransportToolOutNeedsRestart`.
- **A4 `skills.dir`.** Канонические `config.SetSkillsDirProblem` (набор:
  относительный, пусто ok, NUL, >4096, `\`, абсолютный отказ, `.`, любые `..`,
  первые компоненты `skills-downstream`/`skills.lock.json`, `Clean==dir`) и
  `config.SkillsDirProblem` (сервер: абсолютный разрешён + те же правила);
  `registry/validate.go` и `mcpserver/skills.go` делегируют, тексты ошибок
  сохранены. Тесты: `TestSetSkillsDirProblem`, `TestSkillsDirRefusals`,
  `TestMergeSkillsRejectsAbsoluteAndSharedDirRules`.
- **A5 причина смерти.** `platform.SignalOf(ProcessState)` → причина
  `убит сигналом SIGKILL/SIGTERM` в лог (`reason`), `p.err`, вебхуки
  `set.crashed`/`set.restart_failed`; `exitCode` остаётся `-1`. `guard.go`
  nil-safe, прочий сигнал → `128+sig`, штатный `143`; `groupConn.Close` метит
  `signaled`, `closeErr` различает намеренный `Close` и внешнюю смерть по
  сигналу. Тесты: `TestGuardDiesBySignalOnChildSignal`,
  `TestCloseErrIgnoresSignalDeath`, `TestCloseReportsExternalSignalDeath`,
  `TestSignalDeathReportsSignalKill`, `TestSignalDeathReportsSignalTerm`.
- **A6 `healthMonitor`.** Только совместимость: не читается, убран из
  `setChanges`/`Applied`, не добавляется в `RestartNeeded`. Тест:
  `TestReloadHealthMonitorCompatibilityOnly`.
- **A7 `list_changed`.** Только при реальном изменении видимого снимка:
  own-ресурсы уведомляет SDK один раз; downstream/вердикты/конфиг скилл-серверов/
  права/профили/ключи/секреты — ручное уведомление; reload без изменений
  молчит; `skills/list` строит отпечатки из уже прочитанного листинга (без
  второго обхода деревьев); seq/наблюдения под `skillsMu` против ложных
  уведомлений при конкурентных list/reload. Тесты:
  `TestSkillsReloadUnchangedDoesNotNotify`,
  `TestSkillsReloadUnchangedDownstreamDoesNotNotify`,
  `TestSkillsReloadOwnChangeNotifiesOnce`,
  `TestSkillsReloadDownstreamAndVerdictNotify`,
  `TestSkillsConcurrentListReloadNoSpuriousNotify`,
  `TestSkillsReloadDownstreamConfigChangesNotify`.
- **Windows.** `ReservedEnvName`/`reservedRef` без учёта регистра
  (`mcprig_password`/`bao_token` не обходят резерв); env whitelist дополнен
  Windows-переменными, сравнение имён на Windows регистронезависимо; proxy
  `http_proxy`/`https_proxy` (в обоих регистрах) с `user:pass@` срезают
  userinfo, если имя не перечислено в `envAllow`; `loadLockedPID` best-effort
  при mandatory-локе → `менеджер уже работает (<path>)`; `Reload` на Windows —
  `RestartNeeded:["process"]` + ошибка, API `reloaded:false`+`reason`;
  `oauth.browserCommand` — `rundll32 url.dll,FileProtocolHandler`; `ServerLogs.Close`
  закрывает файлы (вызывают `Manager.Close` и cleanup); oauth/skills toolout
  пути/каталоги защищены DACL. Тесты:
  `TestReservedEnvCaseInsensitive`, `TestEnvStripsProxyCredentials`,
  `TestEnvKeepWindowsVariables`, `TestReservedSecretCaseInsensitive`,
  `TestLockDataDirWindowsSecondHolderMessage`,
  `TestServerLogsWindowsProtectedDACL`, `TestReloadUnsupportedOnWindows`.
- **Darwin.** ctime/inode через `platform.FileIdentity`; `/proc`-зависимые тесты
  переносимы/скипаются; sandbox `bwrap` остаётся Linux-only (fail-closed).
- **CI (`.github/workflows/ci.yml`).** `verify` добавляет
  `GOOS=windows GOARCH=amd64 go build/vet ./...` рядом с darwin cross-build/vet;
  новые джобы `macos` (`macos-latest`, timeout 45, checkout pin, `GO_VERSION`,
  кэш, `go build ./...`, `go vet ./...`, `go test ./... -race -count=1 -p 1
  -timeout 20m`) и `windows` (`windows-latest`, аналогично, `go test ./... -count=1
  -p 1 -timeout 20m` без `-race` в первой итерации, shell pwsh, без
  bash-скриптов). POSIX-only тесты скипаются с причиной; платформенные
  Windows-тесты идут; `e2e` на Windows skip. Wine smoke в CI не добавлен.
- **Релиз.** `.goreleaser.yaml` не менялся: linux/darwin × amd64/arm64;
  Windows — поддерживаемая сборочная/тестовая цель, не релизный архив в этой
  фазе; тег/релиз не выпускаются.
- **Документация.** EN/RU `architecture.md`, `install.md`, `configuration.md`,
  `skills.md`, `cli.md`, `panel.md`, `troubleshooting.md`, `upgrading.md`,
  `dev/development.md`, `dev/release.md`; `README.md`/`README.ru.md`;
  `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]`; `docs/debts.md`
  (D14, D15, D16, D18 закрыты; D17 не трогался). Спецификации
  `openspec/specs`: `manager-lifecycle`, `config-format`, `skills-extension`,
  `registry-ports`, `install-upgrade`, `cli-contract`, `panel-api`. Внутренние:
  [решение 0004](../decisions/0004-phase-3-platforms.md), этот checkpoint.
- **Кодемапы.** `internal/platform/codemap.md` создан; обновлены корневой
  `codemap.md`, `cmd/mcprig/codemap.md`, `internal/{atomicfile,config,downstream,manager,mcpserver,oauth,registry,toollock}/codemap.md`;
  `.slim/codemap.json` обновлён `node scripts/codemap.mjs update --root ./`.
- **CI-фиксы `8939e98` (найдены CI, не локально).** Первый прогон CI
  49714479174 на `aa75c5b` упал только на `macos`+`windows`. Исправлено:
  - `portBusy`/`portInUse` — проба по всем локальным адресам + TCP dial
    (macOS/Windows wildcard против конкретного адреса);
  - `fakeset`/mcprig с `.exe` и `lockedPID` на Windows; `connect_test` `.exe`;
  - `serverlog` `OpenFile` без `O_APPEND` + `Seek`, `resetFile` —
    Truncate+Seek (Windows);
  - `ProtectDir` — fileAllAccess вместо `GENERIC_ALL` (3 ACE без раздвоения);
  - `toolout` abort закрывает файл до удаления;
  - `safepath` — Windows `Join`/`Path`;
  - env whitelist — регистронезависимые имена на Windows;
  - codemap обновлён.

## Финальные ворота (HEAD `8939e98`, 2026-12-16)

| Команда | rc | Время | Итог |
|---|---|---|---|
| `bash scripts/gate.sh --full` | 0 | 485 с | `GATE OK (full)`: gofmt/build/vet ок; `go test ./... -race -count=1 -p 1` все пакеты ok (e2e 110.8 с, manager 130.0 с, mcpserver 72.9 с); docs-check ok; version-pins PASS; sandbox-e2e 14/14; приёмка панели `{"total":40,"skipped":0,"failed":0}`; deploy-matrix 23/0 `DEPLOY MATRIX OK` |
| `make ci` | 0 | 441 с | `CI LOCAL OK`: golangci-lint v2.15.0 `0 issues.`; gitleaks v8.30.1 1002 коммита / 40.65 MB `no leaks found`; gate.sh `GATE OK`; version-pins `PASS` |
| `GOOS=darwin GOARCH=amd64` | 0 | — | go vet rc=0, go build rc=0, test-compile ok=22 fail=0 |
| `GOOS=darwin GOARCH=arm64` | 0 | — | go vet rc=0, go build rc=0, test-compile ok=22 fail=0 |
| `GOOS=windows GOARCH=amd64` | 0 | — | go vet rc=0, go build rc=0, test-compile ok=22 fail=0 |
| `git status --porcelain` | 0 | — | пусто после прогона |

GitHub CI на PR [#107](https://github.com/akrhin/mcprig/pull/107), run
[49720683088](https://github.com/akrhin/mcprig/actions/runs/49720683088) на
`8939e98` — `conclusion=success`:

- job `macos` (`macos-latest`, реальный `go test ./... -race -count=1 -p 1
  -timeout 20m`) — success, 7m9s,
  [job/153163238193](https://github.com/akrhin/mcprig/actions/runs/49720683088/job/153163238193);
- job `windows` (`windows-latest`, реальный `go test ./... -count=1 -p 1
  -timeout 20m`) — success, 4m6s,
  [job/153163237881](https://github.com/akrhin/mcprig/actions/runs/49720683088/job/153163237881);
- также success: verify, lint, vuln, secrets, docs, web, acceptance, docker.

## Ревью и приёмка

- **arbiter (раунд-1 «нужны правки»).** Major: Job race Windows
  (задокументировано как известное ограничение); снятие лока data-dir до
  дренажа HTTP (исправлено: `closeUntilDrained`/`finishClose`, лок до
  Shutdown/дедлайна, `shutdown_order_test.go`); `ServerLogs.Close` в проде +
  DACL (исправлено: `ProtectDir`/`ProtectFile`, тесты). Minor: A4 set-level
  (`SetSkillsDirProblem`), A7 двойной обход (исправлено), Windows reload
  (restart-needed, `reloaded:false`), lock pid best-effort, `FileIdentity`
  Windows reparse/каталоги, тесты. Повторное ревью — в финальном отчёте.
- **paladin (раунд-1 «нужны правки», high/critical нет).** Medium:
  регистрозависимый `ReservedEnvName`/обход секретов на Windows (исправлено:
  `ReservedEnvName` `EqualFold` + тесты config/manager/downstream); medium-low:
  DACL serverlog/секретов/каталогов (`ProtectFile`/`ProtectDir` + тесты);
  low: Job race, `KillGroup` fallback ESRCH (убран), proxy userinfo (срезается
  без `envAllow`, тесты), `SyncDir` Windows no-op (задокументировано),
  `FileIdentity` (исправлено). Повторное ревью — в финальном отчёте.
- **proctor (раунд-1 NEEDS WORK, без blocker).** Gap 1: serve-бюджет 12 с
  против `TimeoutStopSec=10` — исправлено: панель `DefaultShutdownBudget=12s`
  против `mcprig.service` 15 с, `serveShutdownBudget=8s` против
  `mcprig-set@.service` 10 с, тест парсит оба unit-файла. Gap 2: Job race —
  задокументировано как известное ограничение (Job назначается после
  `Start`/`Connect`; потомки, порождённые до `AssignProcessToJobObject`, могут
  не попасть в Job, детерминированно тестами не воспроизводится; Job-путь
  проверяется на `windows-latest`). Gap 3–7: тесты
  `runCleanup`/`cleanupPhases` с зависшими фазами, `healthCache` base-cancel,
  `toolout` failure-path восстановлен, Windows `groupConn.Close`/`closeErr`,
  битый proxy URL, масштабируемые допуски времени. Повторное ревью — в
  финальном отчёте.
- **documenter-live:** финальный проход — HDAE-доки, CHANGELOG EN+RU, паритет
  языков, `docs-check`, `TestDocs`, `openspec validate --all`.
- **Mutation evidence:** по A1–A7 и платформенным фиксам собраны в
  локальных/субагентских прогонах (регрессионные тесты перечислены выше; логи
  — во внешнем каталоге свидетельств фазы, вне репозитория).

## Риски и открытые

- **Windows Job race:** Job назначается после `Start`, downstream — после
  connect-рукопожатия; внук, порождённый до `AssignProcessToJobObject`, может не
  попасть в Job — Job не обещает всех внуков без этой оговорки
  (документировано в decisions/architecture/troubleshooting; Job-путь
  проверяется на `windows-latest`, окно гонки — принятое ограничение,
  детерминированно тестами не воспроизводится).
- **`SyncDir` на Windows — no-op:** durability каталога после rename не
  гарантируется на уровне ФС (документировано).
- **`sandbox` `bwrap`** только Linux; на macOS/Windows fail-closed по
  `onUnavailable`, `untrusted` не стартует.
- **Windows e2e и часть POSIX-тестов** скипаются; `TestGuard*` на Windows не
  запускается, вместо него Job/Terminate-тесты.
- **Известные ограничения (приняты и документированы):** Windows Job race;
  `SyncDir` Windows no-op (durability каталога после rename не гарантируется на
  уровне ФС); Windows reload = restart-needed (`SIGHUP` не доставляется);
  `sandbox` `bwrap` только Linux; `e2e` на Windows skip; Windows CI без `-race`
  в первой итерации; `.goreleaser` архивы остаются linux/darwin (Windows —
  сборочная/тестовая цель, не релизный архив).
- **Открытые задачи:** PR
  [#107](https://github.com/akrhin/mcprig/pull/107) в `dev` — мерж за lead;
  тег/релиз не выпускаются; уборка worktree — за lead после мержа.
