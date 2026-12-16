# 0004 — Фаза 3: жизненный цикл, архитектура, платформы

- **Дата:** 2026-12-16
- **Статус:** принято, реализовано; локальные ворота и GitHub CI зелёные
  (2026-12-16, HEAD кода `f5a6132` + финальный docs-коммит, PR
  [#107](https://github.com/akrhin/mcprig/pull/107) в `dev`, не смержен, run
  [49726748341](https://github.com/akrhin/mcprig/actions/runs/49726748341))
- **Провенанс:** решения владельца — `human-set`; архитектура слоя и
  документирование границ — `agent-proposed`; регрессионные тесты — `fixed-by-test`
- **Ветка:** `openchamber/phase-3-platforms` (база `dev` `1005e4f`)
- **План:** план исправления аудита 2026-12-15, фаза 3 (строки 69–79)

## Контекст

Фазы 1–2 закрыли безопасность, целостность и молчаливые отказы
([0002](0002-phase-1-security.md), [0003](0003-phase-2-integrity.md)). Фаза 3
закрывает жизненный цикл (A1–A7) и платформы:

- на non-Linux после `SIGKILL` набора внуки выживали, а `Pdeathsig` был только
  Linux;
- остановка панели/набора складывалась из независимых таймаутов и могла выйти
  за `TimeoutStopSec=15`; лок data-dir отпускался до дренажа HTTP;
- reload молчал о `toolOutTtl`/`toolOutMax` (D14), `healthMonitor` попадал в
  `Applied`, `skills.dir` проверялся слабее серверного (D16), смерть по сигналу
  не отличалась от штатного закрытия (D15), `list_changed` шёл на каждый reload
  (D18);
- Windows не собирался: `flock`, `syscall.Stat_t`, `chmod`, `Setpgid`,
  `syscall.Kill`, `os.UserConfigDir`, `rundll32` и `/proc`-шимы.

## Решения

1. **Платформенный слой `internal/platform`** (build tags на ОС): `LockFile`/
   `UnlockFile` (Unix `flock`; Windows `LockFileEx`, конфликт — `ErrLocked`),
   `FileIdentity` (Linux `Ctim`, Darwin `Ctimespec`, Windows
   `GetFileInformationByHandle(Ex)` с `BACKUP_SEMANTICS|OPEN_REPARSE_POINT` —
   `ChangeTime`, `FileIndex`, том), `ProtectFile`/`ProtectDir` (Unix `chmod`;
   Windows защищённый DACL только для текущего пользователя, `SYSTEM`,
   `Administrators`, с наследованием для каталогов), `DefaultStateDir`/
   `DefaultConfigDir`/`DefaultDataDir` (Unix XDG; Windows `%LocalAppData%\mcprig`
   и `%AppData%\mcprig`), `SyncDir` (Unix fsync каталога; Windows no-op),
   `ChildAttr`/`KillGroup`/`KillPID`/`Getpgid`/`SignalOf`/`TerminateProcess`/
   `Job`. Заменены `fingerprint_*.go`, `procattr_*.go`, `sysproc_*.go` и
   тестовые ctime-шимы. **Провенанс:** `human-set` (Windows — платформенный
   слой, а не «не поддерживается»), API пакета — `agent-proposed`.
2. **A1 parent-death.** Unix: pipe-сторож (родитель держит write-конец, ребёнок
   читает read-конец fd 3: `MCPRIG_PARENT_WATCHDOG_FD` у `serve`,
   `MCPRIG_WATCHDOG_FD` у `child-guard`); `SIGKILL` родителя → EOF → сторож
   гасит группу и выходит `143`, `serve` штатно останавливается. Linux
   `Pdeathsig:SIGTERM` остаётся бэкстопом (`platform.ChildAttr`). Windows:
   сторожа нет (`guardArgv` получает пустой exe), набор и downstream входят в
   `Job` с `KILL_ON_JOB_CLOSE`; `TerminateJobObject`/`TerminateProcess`.
   **Провенанс:** `human-set` (macOS — portable pipe/watchdog), `fixed-by-test`
   (`TestGuardKillsTreeWhenParentDies` на Linux+macOS через pipe,
   `TestGuardPdeathsigBackstop`, `TestSetTreeDiesWithParentWatchdog`,
   `TestJobTerminatesSetProcess`).
3. **Принятые ограничения Windows (документированы, не скрыты).**
   - Job назначается после `Start` (`os/exec`), поэтому внук, порождённый до
     `AssignProcessToJobObject`, может не попасть в Job; у downstream Job
     назначается после connect-рукопожатия — окно до
     `AssignProcessToJobObject` детерминированно тестами не воспроизводится и
     принято как известное ограничение. Job-путь (`TerminateJobObject`,
     `KILL_ON_JOB_CLOSE`, закрытие Job) проверяется тестами на `windows-latest`.
     **Провенанс:** `agent-proposed` (документировать).
   - `SyncDir` на Windows — no-op: durability каталога после rename на уровне
     ФС не гарантируется. **Провенанс:** `agent-proposed`.
   - DACL только текущий пользователь/`SYSTEM`/`Administrators` (наследование
     для каталогов, без наследования для файлов). **Провенанс:**
     `agent-proposed`.
4. **Windows reload — restart-needed.** `SIGHUP` не доставляется;
   `manager.Reload` пишет `servers.json` и возвращает
   `RestartNeeded:["process"]` + ошибку
   `перезагрузка без перезапуска не поддерживается на Windows — перезапустите
   набор`; API отвечает `reloaded:false` + `reason`; конфигурация применяется
   при следующем старте. **Провенанс:** `agent-proposed` (вариант с named event
   отклонён как лишняя сложность), `fixed-by-test`
   (`TestReloadUnsupportedReportsRestartNeeded`,
   `TestReloadUnsupportedAPIResponse`, `TestReloadUnsupportedOnWindows`).
5. **A2 shutdown.** У панели и `serve` отдельные бюджеты: панель
   (`manager.DefaultShutdownBudget = 12s`) против `TimeoutStopSec=15` в
   `deploy/mcprig.service`, процесс набора (`serveShutdownBudget = 8s`) против
   `TimeoutStopSec=10` в `deploy/mcprig-set@.service` (запас 2 с). Дедлайн
   создаётся один раз; фазы параллельно в остатке: HTTP `srv.Shutdown`,
   остановка health и отмена зависшей пробы (`healthCache` наследует base;
   `TestHealthCacheBaseCancelAbandonsHangingLoad`), `browse.closeAll`,
   `Runtime.CloseUntil` (ожидание лока, `SIGTERM` grace, подтверждение
   `SIGKILL`), `notify.drain` с ретраями. Лок data-dir удерживается до дренажа
   HTTP или дедлайна (`closeUntilDrained`/`finishClose`), затем `FinishClose`.
   `serve` и `stdio` чистят менеджер, `ServerLogs.Close`, `stats.History` и
   трассировку через `cleanupPhases`/`runCleanup` в общем дедлайне: каждая фаза
   выполняется не больше раза, зависшая не блокирует остальные.
   `TestServeShutdownBudgetFitsSystemdStop` парсит оба unit-файла и проверяет
   `serveShutdownBudget == TimeoutStopSec(набора) - 2s` и запас панели; допуски
   тестов остановки масштабируются `shutdownTestSlack(budget) =
   max(500ms, budget/2)`. **Провенанс:** `human-set` (бюджет против
   `TimeoutStopSec`), детали — `agent-proposed`, `fixed-by-test`
   (`TestCloseWithHangingProbeFitsShutdownBudget`,
   `TestCloseKillsSetWhenSetLockHeld`, `TestRunHangingHTTPConnectionFitsShutdownBudget`,
   `TestCloseWithAllPhasesHangingFitsBudget`,
   `TestShutdownHoldsDataDirLockUntilHTTPDrain`,
   `TestShutdownReleasesDataDirLockAtDeadline`, `TestNotifyDrainBoundedByContext`,
   `TestWaitShutdownHonorsDeadline`, `TestRunCleanupHangingPhaseBounded`,
   `TestServeShutdownBudgetFitsSystemdStop`,
   `TestHealthCacheBaseCancelAbandonsHangingLoad`).
6. **A3 reload.** `transportRestart` добавляет `toolOutTtl`/`toolOutMax`;
   `keepLiveTransport` откатывает транспорт и профили целиком, ответ
   `reloaded:false` + `reason` при `restartNeeded`/ошибке. **Провенанс:**
   `fixed-by-test` (`TestTransportRestartFields`,
   `TestReloadTransportToolOutNeedsRestart`).
7. **A4 `skills.dir`.** Канонический `config.SetSkillsDirProblem` (набор:
   относительный, пустой ok, NUL, >4096, `\`, абсолютный отказ, `.`, любые
   `..`, первые компоненты `skills-downstream`/`skills.lock.json`, `Clean==dir`);
   серверный `config.SkillsDirProblem` разрешает абсолютный путь и применяет те
   же правила. `registry/validate.go` и `mcpserver/skills.go` делегируют.
   **Провенанс:** `fixed-by-test` (`TestSetSkillsDirProblem`,
   `TestSkillsDirRefusals`, `TestMergeSkillsRejectsAbsoluteAndSharedDirRules`).
8. **A5 причина смерти.** `platform.SignalOf`; менеджер пишет
   `убит сигналом SIGKILL/SIGTERM` в лог (`reason`), `p.err`, вебхук
   `set.crashed`/`set.restart_failed`; `exitCode` остаётся `-1`. `guard.go`
   nil-safe, прочий сигнал → `128+sig`, штатный `143`; `groupConn.Close` метит
   `signaled`, `closeErr` различает намеренное закрытие и внешнюю смерть по
   сигналу. **Провенанс:** `fixed-by-test`
   (`TestCloseErrIgnoresSignalDeath`, `TestCloseReportsExternalSignalDeath`,
   `TestSignalDeathReportsSignalKill`, `TestSignalDeathReportsSignalTerm`).
9. **A6 `healthMonitor`.** Только совместимость: прокси не читает, в
   `setChanges`/`Applied`/`RestartNeeded` не попадает. **Провенанс:**
   `fixed-by-test` (`TestReloadHealthMonitorCompatibilityOnly`).
10. **A7 `list_changed`.** Только при реальном изменении видимого снимка:
    own-ресурсы уведомляет SDK один раз; downstream/вердикты/конфиг/права/
    профили/ключи/секреты — ручное уведомление; reload без изменений молчит;
    `skills/list` берёт отпечатки из листинга (без второго обхода деревьев),
    seq/наблюдения под `skillsMu`. **Провенанс:** `fixed-by-test`
    (`TestSkillsReloadUnchangedDoesNotNotify`,
    `TestSkillsReloadUnchangedDownstreamDoesNotNotify`,
    `TestSkillsReloadOwnChangeNotifiesOnce`,
    `TestSkillsReloadDownstreamAndVerdictNotify`,
    `TestSkillsConcurrentListReloadNoSpuriousNotify`,
    `TestSkillsReloadDownstreamConfigChangesNotify`).
11. **Windows-гигиена.** `ReservedEnvName`/`reservedRef` без учёта регистра
    (`mcprig_password`/`bao_token` не обходят резерв); env whitelist дополнен
    Windows-переменными, сравнение имён на Windows регистронезависимо;
    proxy `http_proxy`/`https_proxy` (оба регистра) с `user:pass@` срезают
    userinfo, если имя не в `envAllow`; `loadLockedPID` best-effort при
    mandatory-локе (сообщение `менеджер уже работает (<path>)`);
    `oauth.browserCommand` — `rundll32 url.dll,FileProtocolHandler`;
    `ServerLogs.Close` закрывает файлы; защищённые каталоги/файлы oauth,
    toolout, secrets/env, serverlog, данных. **Провенанс:** `fixed-by-test`
    (`TestReservedEnvCaseInsensitive`, `TestEnvStripsProxyCredentials`,
    `TestEnvKeepWindowsVariables`, `TestReservedSecretCaseInsensitive`,
    `TestLockDataDirWindowsSecondHolderMessage`,
    `TestServerLogsWindowsProtectedDACL`).
12. **CI и релиз.** `verify`: кросс-сборка/кросс-vet `windows/amd64` рядом с
    `darwin`; джобы `macos` (`macos-latest`, `go test ./... -race`) и `windows`
    (`windows-latest`, `go test ./...` без `-race` в первой итерации, shell
    pwsh, без bash-скриптов). POSIX-только тесты скипаются с причиной
    (`requirePOSIX`, `requireFilePerm`, `symlinkOrSkip`), `e2e` на Windows
    skip. `.goreleaser.yaml` не менялся: архивы linux/darwin × amd64/arm64;
    Windows — поддерживаемая сборочная/тестовая цель без архива в этой фазе.
    **Провенанс:** `human-set` (релиз/тег не выпускать; Windows-архив — не в
    этой фазе), `agent-proposed` (состав джоб).
13. **Порядок локов и остановки.** Лок набора (`rt.setLock`) берётся раньше
    локальных операций старта/остановки; в `CloseUntil` лок ждётся не дольше
    `closeLockBudget` (и не дальше остатка за вычетом резерва на kill);
    `healthCache` наследует `base`-контекст менеджера, его отмена снимает
    зависшую пробу; лок data-dir отпускается только после HTTP-дренажа или
    дедлайна. **Провенанс:** `agent-proposed`, `fixed-by-test`
    (`shutdown_order_test.go`).

## Не-цели

Новый функционал вне A1–A7/платформ; релизный архив/установщик Windows;
изменение `.goreleaser.yaml`; выпуск тега/релиза; переделка sandbox `bwrap`
(остаётся Linux-only, fail-closed); правки `web/app.js` (D17).

## Следствия и риски

- Windows-поведение процессного дерева имеет документированную гонку Job
  (см. п. 3): Job гарантирует дерево, **кроме** потомков, порождённых до
  `AssignProcessToJobObject` (включая внуков downstream до connect-рукопожатия);
  она принимается как известное ограничение, детерминированно тестами не
  воспроизводится. Job-путь (`TerminateJobObject`, `KILL_ON_JOB_CLOSE`, закрытие
  Job) проверяется на `windows-latest`.
- Windows-архивов релиза нет; сборка — из исходников/CI.
- `sandbox` на macOS/Windows недоступен: fail-closed по `onUnavailable`.
- Windows CI без `-race` в первой итерации; `e2e` на Windows skip.

## Финальные факты (2026-12-16)

- Локальные ворота на HEAD кода `f5a6132` + финальный docs-коммит:
  `bash scripts/gate.sh --full` — exit 0, 487 с, `GATE OK (full)` (sandbox-e2e
  14/14, приёмка панели 40/0/0, deploy-matrix 23/0, version-pins PASS,
  docs-check ok); `make ci` — exit 0, 435 с, `CI LOCAL OK` (golangci-lint
  v2.15.0 `0 issues.`, gitleaks 1004 коммита `no leaks found`); кросс-сборка и
  test-compile `darwin/amd64`, `darwin/arm64`, `windows/amd64` — ok=22 fail=0;
  `git status --porcelain` пуст; `bash scripts/docs-check.sh` rc=0;
  `openspec validate --all` rc=0 (20 passed, 0 failed, только штатные
  предупреждения о длинных требованиях).
- CI на PR [#107](https://github.com/akrhin/mcprig/pull/107), run
  [49726748341](https://github.com/akrhin/mcprig/actions/runs/49726748341) на
  `f5a6132` — `conclusion=success`: `macos` (6m42s, `-race`), `windows` (4m7s,
  без `-race`), `verify` (9m1s), `docs`, `lint`, `secrets`, `acceptance`,
  `vuln`, `web`, `docker` — success. Предыдущие прогоны 49720683088 на
  `8939e98` и 49723789616 на `36e969f` — success.
- История ветки: `7b49aff` (код/CI/тесты) → `aa75c5b` (docs/specs/HDAE/codemap)
  → `8939e98` (CI-фиксы macOS/Windows) → `36e969f` (финальные docs/CI-ссылки)
  → `f5a6132` (финальные правки по ревью: панель `skillSetRoot` →
  `config.SetSkillsDirProblem`, proxy userinfo без схемы fail-closed,
  stdio/`serve` tracing в `cleanupPhases`/`runCleanup`, Windows `closeErr`
  только `ExitCode()==1` + тест кода 3, тест `ServerLogs.Writer` на
  существующем логе, комментарий `DefaultShutdownBudget`, docs-формулировка
  Job race) + финальный docs-коммит.
- Первый прогон CI 49714479174 на `aa75c5b` упал только на `macos`+`windows`;
  исправлено коммитом `8939e98`: `portBusy`/`portInUse` по всем адресам + TCP
  dial, `.exe`/локи Windows в тестах, `serverlog` `OpenFile` без `O_APPEND` +
  `Seek` и `resetFile` Truncate+Seek, `ProtectDir` fileAllAccess (3 ACE),
  `toolout` abort закрывает файл до удаления, `safepath` Windows `Join`/`Path`,
  env whitelist Windows.
- Закрытые находки ревью: arbiter (раунд-1) — лок data-dir до дренажа HTTP,
  `ServerLogs.Close` в проде + DACL, A4 set-level, A7 двойной обход, Windows
  reload, lock pid best-effort, `FileIdentity` Windows, тесты; paladin
  (раунд-1) — регистрозависимый `ReservedEnvName`, DACL serverlog/секретов/
  каталогов, `KillGroup` ESRCH fallback убран, proxy userinfo, `FileIdentity`,
  тесты; proctor (раунд-1) — бюджеты панели/serve против unit-файлов, тесты
  `runCleanup`/`cleanupPhases`, `healthCache` base-cancel, `toolout`
  failure-path, Windows `groupConn.Close`/`closeErr`, битый proxy URL,
  масштабируемые допуски. Повторные ревью на `f5a6132`: arbiter — merge-ready
  (0 blocker/important; 3 minor закрыты в `f5a6132`, race seq A7 — принятый
  компромисс); paladin — security ok (прошлые находки закрыты, low proxy
  userinfo без схемы закрыт в `f5a6132`; `safepath` Windows `\\?\` и
  `serverlog` fail-open при сбое DACL — необязательные defense-in-depth
  заметки); proctor — GOOD (Gap1/3/4/5/6, Obs7/9 закрыты, остатки закрыты в
  `f5a6132`, Gap2 задокументирован и тестами не воспроизводится, Windows
  grace=0 тест skip остаётся). Job race остаётся принятым ограничением (п. 3).
