# C4 — Фаза 3: жизненный цикл, архитектура, платформы

- **Дата:** 2026-12-16
- **Этап:** фаза 3 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-3-platforms`, база `dev` `1005e4f`; коммит,
  PR в `dev` и мерж — за lead; тег и релиз не выпускаются
- **Статус:** реализация и локальные проверки; финальные ворота и CI-ссылки
  дописываются после прогона (см. раздел ниже)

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
  назначения, может ускользнуть — документировано, проверяется на
  `windows-latest`.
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

## Ворота (локальные факты на момент написания)

- `bash scripts/gate.sh --full` — PASS: `sandbox-e2e` 14/14, приёмка панели
  40/0/0, deploy-matrix 23/0.
- Кросс-vet `darwin/amd64`, `darwin/arm64`, `windows/amd64` — PASS (22/22
  пакетов компилируются с тестами).
- `make ci` после закрытия 5 lint-замечаний F1/F2 — финальный прогон
  дописывается после запуска.
- `bash scripts/docs-check.sh`, `openspec validate --all`, `go test
  ./internal/mcpserver -run TestDocs -count=1` — дописываются после финального
  прогона документации.

## Ревью и финальные ворота

- **Ревью:** arbiter, paladin, proctor — отчёты в финальном виде прикладываются
  оркестратором; proctor на момент написания ещё идёт. Свидетельства мутаций
  по A1–A7 и платформенным фиксам собраны в локальных/субагентских прогонах
  (кратко перечислены выше в тестах; логи — во внешнем каталоге свидетельств
  сессии, вне репозитория).
- **Финальные цифры и CI-ссылки:** места для них — здесь. После финального
  прогона дописать: итог `go test ./... -race -count=1 -p 1`, итог `make ci`,
  `gate.sh --full`, `docs-check`, `openspec validate --all`, статусы/ссылки
  джоб `macos` и `windows` на GitHub.

## Риски и открытые

- **Windows Job race:** Job назначается после `Start`, downstream — после
  connect-рукопожатия; внук, порождённый до `AssignProcessToJobObject`, может не
  попасть в Job — Job не обещает всех внуков без этой оговорки
  (документировано в decisions/architecture/troubleshooting, проверяется на
  `windows-latest`).
- **`SyncDir` на Windows — no-op:** durability каталога после rename не
  гарантируется на уровне ФС (документировано).
- **`sandbox` `bwrap`** только Linux; на macOS/Windows fail-closed по
  `onUnavailable`, `untrusted` не стартует.
- **Windows e2e и часть POSIX-тестов** скипаются; `TestGuard*` на Windows не
  запускается, вместо него Job/Terminate-тесты.
- **Открытые задачи:** PR в `dev`, мерж, тег/релиз (не выпускается), уборка
  worktree — за lead; финальные CI-ссылки `macos`/`windows` и цифры `make ci`
  дописываются после прогона.
