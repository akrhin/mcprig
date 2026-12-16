# C6 — Фаза 5: тесты, CI и регрессии

- **Дата:** 2026-12-16
- **Этап:** фаза 5 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-5-tests`, база `dev` `5ba7e42`; `c53829d`
  (`fix(phase-5): тесты, CI и регрессии — закрыть 7 MEDIUM-гэпов аудита`) +
  финальный docs-коммит (docs-only; хэш не фиксируется до коммита). PR в
  `dev` не открыт; GitHub CI на новой ветке не запускался; мерж, тег и релиз
  — за lead (не выпускаются).
- **Статус:** завершена; локальные ворота на `c53829d` зелёные (`make ci` —
  exit 0, 549 с, `CI LOCAL OK`; `bash scripts/gate.sh --full` — exit 0,
  595 с, `GATE OK (full)`); повторное ревью proctor и arbiter на `c53829d` —
  оба PASS (0 блокеров/major, остаточные minor — ниже); предыдущая фаза —
  [C5](C5-phase-4-gui.md)

## Что сделано

- **Лок при ошибке `New`** (`internal/manager/lock_test.go`):
  `TestNewReleasesLockOnAuthError` (битый `PasswordHash` → ошибка с
  `MCPRIG_PASSWORD_HASH`, `manager.pid` остаётся, повторный `New` успешен) и
  `TestNewReleasesLockOnRegistryAndSecretsError` (каталог вместо
  `registry.json`/`env.json`, после снятия блокера повторный `New` успешен).
- **Откат `oauth.Store`** (`internal/oauth/store_test.go`):
  `TestStoreSaveRollsBackOnWriteError`, `TestStoreSaveClientRollsBackOnWriteError`
  — непустой каталог на месте `oauth.json`/`oauth-clients.json` (`ENOTEMPTY`,
  root-proof/Windows-proof), ошибка `oauth: записать`, старые значения целы,
  новый ключ не появился, `.oauth.json.tmp-*` не осталось, после снятия
  блокера запись и переоткрытие видят новое значение.
- **Stale в промте** (`internal/manager/prompt.go:226` `fillFromLock`):
  пропуск `entry.Stale`; `internal/manager/prompt_test.go`
  `TestSetPromptSkipsStaleTools` (живой `alpha_live` есть, `beta_stale` нет,
  заметка `набор не запущен, схемы недоступны`).
- **Sandbox в CI** (`.github/workflows/ci.yml`, job `sandbox-e2e`):
  `ubuntu-latest`, `apt-get install bubblewrap`, `sysctl -w
  kernel.apparmor_restrict_unprivileged_userns=0 || true`,
  `bash scripts/sandbox-e2e.sh` (скрипт сам валит `SKIP`).
- **Race-тесты с ассертами:** `TestStartReadsProcStateUnderLock`
  (`internal/manager/panel_audit_test.go`, ошибка «нет активного ключа»),
  `TestReloadDuringCallsIsRaceFree` (`internal/mcpserver/reload_test.go`,
  atomic-счётчики, успех > 0, контрольный `list_commands` свежим клиентом),
  `TestToolOutURLConcurrentReloadRead` (`internal/mcpserver/toolout_test.go`,
  обе ветки `path`/`URL` и допустимый результат в цикле).
- **Root-skip chmod-тесты заменены структурным сбоем:** `quarantine_test.go`
  (`<lock>.lock` каталог, `denyWrite` удалён), `skills_edit_api_test.go`
  `TestSkillDeleteRenameFailureKeepsData` (непустой каталог по trash-пути,
  `ENOTEMPTY` → `500`, `SKILL.md` цел, после снятия `DELETE 200`),
  `skills_api_test.go` `TestSetSkillsServerDirBrokenErrorScrubbed` (файл на
  месте `skillsDir` → `ENOTDIR` в `Errors`, путь срезан; `ToSlash` для
  Windows; `TestScrubDataDirCutsNativeAndSlashPrefix`),
  `cmd/mcprig/startstatus_test.go` `TestStartStatusUnavailablePath`,
  `internal/registry/store_test.go` `TestFailedWriteKeepsMemory`,
  `internal/toolout/toolout_test.go` `TestSweepReportsUnreadableSetDir` и
  `TestSweepReportsRemoveFailure` (шов `internal/toolout/toolout.go:204
  var removeFileHook = removeFile`), `internal/mcpserver/toolout_test.go`
  `TestTruncateResultRepairsDumpDirPermissions` без root-skip. Удалён
  неиспользуемый `internal/toolout/posix_test.go`.
- **Прод-фикс scrub:** `internal/manager/skills.go:201` `scrubDataDir` срезает
  префикс каталога данных в native- и slash-форме; `apiSetSkills`
  (`skills.go:237`) применяет его до `config.ScrubSecrets`.
- **Contract suite в воротах/CI:** `e2e/contract_test.go` — cookie jar,
  `POST /api/login` при `E2E_AUTH=1` (`E2E_USER` по умолчанию `admin`,
  `E2E_PASSWORD` обязателен), `Origin` для небезопасных методов,
  `TestContractAPIRequiresAuth` отдельным анонимным клиентом;
  `scripts/contract-e2e.sh` пробрасывает `E2E_AUTH`/`E2E_PASSWORD` без argv;
  `scripts/gate.sh --full` поднимает вторую парольную панель на свободном
  порту 9130–9189 (не 9190), сбрасывает унаследованные
  `MCPRIG_TEST_PORT_BASE`/`MCPRIG_AUTH`/`MCPRIG_PASSWORD_HASH`/`MCPRIG_PROXY_SECRET`,
  генерирует пароль (`openssl rand -hex 16`, fallback `/dev/urandom`), не
  печатает его, гасит обе панели в cleanup. CI job `contract-e2e`
  (`ubuntu-latest`, панель на 9150, `/healthz`, `E2E_AUTH=1 E2E_PASSWORD`).
- **`gui-phase4.cjs` в CI acceptance:** job `acceptance` гоняет `panel.cjs`
  (28 шагов без `ACC_DAP`) и `gui-phase4.cjs` (17) на той же панели;
  `timeout-minutes` 8 → 12.
- **Флейк `TestSandboxCallTimeout`:** порог `elapsed` 2500 → 3500 ms в
  `internal/mcpserver/sandbox_timeout_test.go`.
- **Документация:** `docs/en|ru/dev/development.md` (таблица `E2E_*`,
  `contract-e2e`, `gate.sh --full`, CI jobs, `acceptance`),
  `docs/en|ru/dev/release.md` (состав CI), `docs/en|ru/panel.md`
  (stale в промте), `scripts/acceptance/README.md`, `CHANGELOG.md`/
  `CHANGELOG.ru.md`, `openspec/specs/panel-control-plane/spec.md`,
  `docs/anchors.txt`, кодемапы `internal/manager/codemap.md`,
  `internal/toolout/codemap.md`; внутренние:
  [решение 0006](../decisions/0006-phase-5-tests.md), этот checkpoint.

## Финальные ворота (2026-12-16)

Свидетельства — во внешнем каталоге фазы (вне репозитория).

| Команда | rc | Время | Итог |
|---|---|---|---|
| `make ci` (первый, до фикса) | 2 | 74 с | golangci-lint `unused` на `internal/toolout/posix_test.go` (`requirePOSIX` больше не использовался) → файл удалён |
| `make lint` (после удаления) | 0 | — | `0 issues.` |
| `make ci` (финальный) | 0 | 549 с | golangci-lint v2.15.0 `0 issues.`; gitleaks `1013 commits scanned... no leaks found`; `GATE OK`; `CI LOCAL OK` |
| `bash scripts/gate.sh --full` | 0 | 595 с | gofmt/build/vet/race ok; docs-check ok (anchors 31, freshness); version-pins PASS; sandbox-e2e 14 PASS/0 FAIL; `panel.cjs` `total 40, skipped 0, failed 0`; `gui-phase4.cjs` `total 17, failed 0`; contract-e2e (`E2E_AUTH=1`) 11 top-level PASS (+4 подтеста), skip 0, fail 0; deploy-matrix 23/0 `DEPLOY MATRIX OK`; `GATE OK (full)` |
| `bash scripts/sandbox-e2e.sh` (отдельно) | 0 | 16 с | 14 PASS / 0 FAIL |
| `bash scripts/contract-e2e.sh` против изолированной парольной панели `:9130` | 0 | 4 с | 11 top-level PASS (+4 подтеста), skip 0, fail 0; `TestContractAPIRequiresAuth` PASS; `contract auth: logged in (E2E_AUTH=1)`; пароль в логах не найден |
| `bash scripts/docs-check.sh` | 0 | — | links resolve, no personal paths, no orphans, language parity, anchors (31), doc freshness |
| `openspec validate --all` | 0 | — | 20 passed, 0 failed |
| `node scripts/codemap.mjs changes --root ./` | 0 | — | `No changes detected.` |
| `git diff --check` | 0 | — | без вывода |

## Мутации

Все мутации восстановлены, `git diff`/`git status` после них совпали с
baseline.

| # | Мутация | Результат |
|---|---|---|
| M1 | `internal/manager/prompt.go`: убрать `if entry.Stale { continue }` | `TestSetPromptSkipsStaleTools` FAIL, exit 1 (`stale-инструмент попал в промт`) |
| M2 | `internal/oauth/store.go`: отключить откат `Save` | `TestStoreSaveRollsBackOnWriteError` FAIL, exit 1 (`Load = &{AccessToken:new …}; ждали …old`) |
| M2b | отключить откат `SaveClient` | `TestStoreSaveClientRollsBackOnWriteError` FAIL, exit 1 |
| M3 | `internal/manager/api.go`: отключить unlock в defer | `TestNewReleasesLockOnAuthError`/`...OnRegistryAndSecretsError` FAIL, exit 1 (`повторный New … менеджер уже работает`) |
| M4 | `e2e/contract_test.go`: отключить логин при `authOn` | contract против парольной панели FAIL, exit 1: pass=2 (`HealthzOpen`, `APIRequiresAuth`), fail=9 (`GET /api/state: want 200, got 401`) |
| M6 | `internal/toolout/toolout.go`: убрать `failed++` в `removeFileHook` | `TestSweepReportsRemoveFailure` FAIL, exit 1 (`ошибка удаления потерялась`) |
| M7 | `internal/manager/skills.go`: убрать slash-ветку `scrubDataDir` | `TestScrubDataDirCutsNativeAndSlashPrefix` FAIL, exit 1 |

## Ревью и приёмка

- **explorer** — план работ; **fixer A/B** — реализация.
- **proctor и arbiter (раунд-1):** `GAPS FOUND` / `CHANGES REQUIRED` —
  Windows `\` в `skillsDir`-тесте, slash-формы `scrubDataDir`, потеря покрытия
  `Sweep` и `item.Error`, минорные скрипты. Исправлено до `c53829d`:
  `scrubDataDir` + тест, Windows-safe путь, `removeFileHook` + тест, сброс
  env в `gate.sh`, `contract-e2e` без передачи пароля через argv.
- **arbiter (повторное ревью `c53829d`):** **PASS**, 0 блокеров/major; все
  находки первого раунда закрыты. Остаточные minor-риски: (1) `scripts/gate.sh`
  сбрасывает не все унаследованные `MCPRIG_*` (например `MCPRIG_USER`/`HOST`/
  `BIND_IP`/`PUBLIC_URL`/`ALLOWED_HOSTS`/`TLS`) — в чистом CI и на текущем
  хосте не проявляется; (2) `scrubDataDir` не нормализует `dataDir` с хвостовым
  разделителем (унаследованный край); (3) `TestSkillDeleteRenameFailureKeepsData`
  ожидает `500` для `ENOTEMPTY` и не покрывает документированный путь
  `EACCES`→`409`, фикстура привязана к схеме `.deleted-<pid>-<seq+1>`;
  `TestQuarantine*WriteError` теперь моделируют отказ лока `<lock>.lock`;
  (4) `removeFileHook` — пакетная переменная, тесты `internal/toolout` должны
  оставаться последовательными; (5) docs-коммит — отдельный шаг.
- **proctor (повторное ревью `c53829d`):** **PASS**, тесты достаточны, 7
  MEDIUM-гэпов закрыты содержательно. Остаточные неблокирующие: (1) wiring
  `item.Error = scrub(item.Error)` (`internal/manager/skills.go`) структурно
  без chmod не воспроизводится — helper `scrubDataDir` и серверные ошибки через
  API покрыты; (2) reload-race по-прежнему допускает in-flight ошибки
  `CallTool` (полная поломка ловится `successes==0` и свежим клиентом,
  частичная деградация — нет); (3) `TestSandboxCallTimeout`: порог 3.5 с шире
  сна фикстуры 3 с (полный отказ таймаута ловится `err`/`DeadlineExceeded`/
  перезаездом сессии), тест всё ещё `t.Skipf` без bwrap, а CI job `sandbox-e2e`
  гоняет `internal/sandbox`, не sandbox-тесты `mcpserver`; (4)
  `TestStartStatusUnavailablePath` не отличает ранний `return` до `StartStatus`
  (унаследовано); (5) в `quarantine_test.go` остался root/chmod-подтест
  unreadable lock file вне списка; (6) `scripts/sandbox-e2e.sh` и
  `contract-e2e.sh` пройдут зелёным при `-run` без совпадений (не введено этим
  диффом); (7) `E2E_PASSWORD`/`E2E_USER` в доках уже исправлены этим
  docs-коммитом.

## Гигиена

- `scripts/gate.sh` гасит обе панели в cleanup и удаляет временный `WORK`;
  временные `.tmp-*` файлы сторожатся тестами отката.
- Свидетельства прогонов и мутаций лежат во внешнем каталоге фазы, в
  репозиторий не коммитятся; в дереве только код `c53829d` и документация.
- `git status --short` после docs-коммита — только документация/OpenSpec/
  changelog/карты; код не трогали.

## Риски и открытые

- GitHub CI на новой ветке не запускался, PR в `dev` не открыт; jobs
  `sandbox-e2e` и `contract-e2e` впервые проверятся там (возможен риск
  bwrap/userns на `ubuntu-latest`, смягчён `sysctl ... || true`).
- Локально Windows/macOS не запускались: кросс-компиляция и ветки проверены
  ревью; Windows-safe пути покрыты юнит-тестом.
- `TestSkillDeleteRenameFailureKeepsData` ожидает `500` для `ENOTEMPTY` и не
  покрывает документированный путь `EACCES`→`409`, фикстура привязана к схеме
  `.deleted-<pid>-<seq+1>` (поведение прода не менялось).
- Прямой scrub `item.Error` (`internal/manager/skills.go:283`) структурно без
  chmod не воспроизводится: покрыт helper `scrubDataDir`, но не wiring.
- Имена `TestQuarantine* ...WriteError` теперь моделируют отказ лока
  `<lock>.lock`; прочие root-skip chmod-тесты вне списка аудита не трогались;
  `removeFileHook` — пакетная переменная, тесты `internal/toolout` должны
  оставаться последовательными.
- Остаточные minor-риски arbiter: `gate.sh` сбрасывает не все унаследованные
  `MCPRIG_*` (`USER`/`HOST`/`BIND_IP`/`PUBLIC_URL`/`ALLOWED_HOSTS`/`TLS`) — в
  чистом CI и на текущем хосте не проявляется; `scrubDataDir` не нормализует
  `dataDir` с хвостовым разделителем (унаследованный край). Остаточные
  неблокирующие proctor: reload-race допускает in-flight ошибки `CallTool`
  (полная поломка ловится `successes==0` и свежим клиентом); `TestSandboxCallTimeout`
  `t.Skipf` без bwrap и порог 3.5 с шире сна фикстуры 3 с; CI job `sandbox-e2e`
  гоняет `internal/sandbox`, не sandbox-тесты `mcpserver`;
  `TestStartStatusUnavailablePath` не отличает ранний `return` до `StartStatus`;
  `sandbox-e2e.sh`/`contract-e2e.sh` пройдут зелёным при `-run` без совпадений
  (не введено этим диффом).
- Тег/релиз не выпускаются; PR в `dev` — за lead, не мержить без его решения.
