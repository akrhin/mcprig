# Текущий этап

**Статус:** фаза 3 плана исправления аудита 2026-12-15 — жизненный цикл,
архитектура, платформы — завершена, ворота зелёные (2026-12-16). См.
[checkpoints/C4-phase-3-platforms.md](checkpoints/C4-phase-3-platforms.md),
решения — в [decisions/0004-phase-3-platforms.md](decisions/0004-phase-3-platforms.md).
Ветка `openchamber/phase-3-platforms` (база `dev` `1005e4f`): HEAD кода
`f5a6132` + финальный docs-коммит; PR [#107](https://github.com/akrhin/mcprig/pull/107)
в `dev`, не смержен. Тег и релиз не выпускаются. PR/мерж/релиз и уборка
worktree — за lead.

**Дата:** 2026-12-16

## Цель этапа

Закрыть фазу 3 плана: родительскую смерть на non-Linux (portable pipe-сторож
на Unix, Linux `Pdeathsig` как бэкстоп, Job Object на Windows), shutdown-бюджеты
против `TimeoutStopSec` (панель 12 с / 15 с, `serve` 8 с / 10 с) с удержанием
лока data-dir до дренажа HTTP и ограниченной очисткой `cleanupPhases`/`runCleanup`,
применение/отчёт `toolOutTtl`/`toolOutMax` при reload, единый
path-validator `skills.dir`, причину смерти по сигналу, `healthMonitor` только
для совместимости, `list_changed` только при изменении снимка, платформенный
слой `internal/platform` (Windows/macOS/Linux), сборку и тесты на
`windows-latest`/`macos-latest` с кросс-vet, документирование принятых
ограничений Windows (Job race, `SyncDir` no-op, reload = restart-needed,
`bwrap` только Linux). Решения и границы —
[decisions/0004-phase-3-platforms.md](decisions/0004-phase-3-platforms.md).

## Ворота

```bash
go test ./... -race -count=1 -p 1          # полный набор с гонками; -p 1 обязателен
make ci                                    # lint + secrets + gate
bash scripts/gate.sh --full                # + sandbox-e2e и приёмка панели
bash scripts/docs-check.sh                 # ссылки, пути, сироты, паритет, anchors, TestDocs
openspec validate --all                    # спецификации: 20 passed, 0 failed
go test ./internal/mcpserver -run TestDocs -count=1
GOOS=darwin GOARCH=amd64 go vet ./...      # кросс-vet тестов
GOOS=darwin GOARCH=arm64 go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
git status --porcelain                     # чисто после коммита (проверяет lead)
```

CI (`.github/workflows/ci.yml`): `verify` — кросс-сборка и кросс-vet
`darwin/amd64`, `darwin/arm64`, `windows/amd64`; джобы `macos` (`macos-latest`,
`go test ./... -race -count=1 -p 1`) и `windows` (`windows-latest`, `go test
./... -count=1 -p 1` без `-race` в первой итерации).

Финальные факты на HEAD кода `f5a6132` + финальный docs-коммит (2026-12-16):

- `bash scripts/gate.sh --full` — exit 0, 487 с, `GATE OK (full)`: gofmt/build/vet
  ок; `go test ./... -race -count=1 -p 1` все пакеты ok; docs-check ok;
  version-pins PASS; sandbox-e2e 14/14; приёмка панели
  `{"total":40,"skipped":0,"failed":0}`; deploy-matrix 23/0.
- `make ci` — exit 0, 435 с, `CI LOCAL OK`: golangci-lint v2.15.0 `0 issues.`,
  gitleaks (1004 коммита) `no leaks found`, gate.sh `GATE OK`, version-pins
  `PASS`.
- Кросс-компиляция тестов: `darwin/amd64` и `darwin/arm64` — go vet/build rc=0,
  test-compile ok=22 fail=0; `windows/amd64` — go vet/build rc=0, test-compile
  ok=22 fail=0.
- `git status --porcelain` после прогона пуст; `bash scripts/docs-check.sh` rc=0;
  `openspec validate --all` rc=0 (20 passed, 0 failed, только штатные
  предупреждения о длинных требованиях).
- GitHub CI, PR #107, run
  [49726748341](https://github.com/akrhin/mcprig/actions/runs/49726748341) на
  `f5a6132` — `conclusion=success`: job `macos` (6m42s,
  [job/153183012225](https://github.com/akrhin/mcprig/actions/runs/49726748341/job/153183012225)),
  job `windows` (4m7s,
  [job/153183012199](https://github.com/akrhin/mcprig/actions/runs/49726748341/job/153183012199)),
  verify (9m1s), docs, lint, secrets, acceptance, vuln, web, docker — success.
  Предыдущие прогоны на `8939e98` (49720683088) и `36e969f` (49723789616) —
  success.
- История ветки: `7b49aff` (код/CI/тесты) → `aa75c5b` (docs/specs/HDAE/codemap)
  → `8939e98` (CI-фиксы macOS/Windows) → `36e969f` (финальные docs/CI-ссылки)
  → `f5a6132` `fix(phase-3): финальные правки по ревью (skills.dir, proxy,
  stdio tracing, closeErr, тесты)`: панель `skillSetRoot` →
  `config.SetSkillsDirProblem`, proxy userinfo без схемы fail-closed,
  stdio/serve tracing в `cleanupPhases`/`runCleanup`, Windows `closeErr` только
  `ExitCode()==1` + тест кода 3, тест `ServerLogs.Writer` на существующем логе,
  комментарий `DefaultShutdownBudget`, docs-формулировка Job race. Затем —
  финальный docs-коммит.
- Первый прогон CI 49714479174 на `aa75c5b` упал только на `macos`+`windows`;
  исправлено коммитом `8939e98` (`fix(phase-3): исправить macOS/Windows
  провалы CI`): portBusy/portInUse (проба по всем локальным адресам + TCP
  dial), `.exe`/локи в тестах Windows, serverlog `OpenFile` без `O_APPEND` +
  `Seek` и `resetFile` Truncate+Seek, `ProtectDir` fileAllAccess (3 ACE),
  toolout abort закрывает файл до удаления, `safepath` Windows `Join`/`Path`,
  env whitelist Windows, `connect_test` `.exe`.

## Не-цели

Новые фичи вне A1–A7 и платформ; релиз, тег и публикация в этой фазе не
выпускаются; релизный архив/установщик Windows не добавляется
(`.goreleaser.yaml` остаётся linux/darwin × amd64/arm64); `sandbox` `bwrap`
остаётся Linux-only; правки `web/app.js` (D17) не входят.

## Приёмка

Полосы A1–A7 и платформенные фиксы — с регрессионными тестами и mutation
evidence (перечислены в
[checkpoints/C4-phase-3-platforms.md](checkpoints/C4-phase-3-platforms.md),
логи — во внешнем каталоге свидетельств фазы вне репозитория); ревью — не
автором изменения: arbiter, paladin, proctor (раунд-1 «нужны правки»; повторные
ревью на `f5a6132`: arbiter — merge-ready, 0 blocker/important, 3 minor закрыты
в `f5a6132`; paladin — security ok, прошлые находки закрыты; proctor — GOOD,
Gap1/3/4/5/6 и Obs7/9 закрыты, Gap2 задокументирован, Windows grace=0 тест
skip остаётся) и documenter-live. Документация EN/RU,
`CHANGELOG.md`/`CHANGELOG.ru.md`, `docs/debts.md`, `openspec/specs` и кодемапы
обновлены.

## Открытые

- PR #107 в `dev`: мерж, тег/релиз (не выпускаются) и уборка worktree — за
  lead.
- Свидетельства мутаций — во внешнем каталоге свидетельств фазы (вне
  репозитория); в документации только перечень тестов.
- F3 закрыл замечания proctor: бюджеты разделены (панель 12 с против
  `TimeoutStopSec=15`, `serve` 8 с против `TimeoutStopSec=10`, тест парсит оба
  unit-файла), очистка вынесена в `cleanupPhases`/`runCleanup`, добавлены тесты
  `TestRunCleanupHangingPhaseBounded`, `TestHealthCacheBaseCancelAbandonsHangingLoad`,
  `TestTruncateResultLeavesNoFileOnWriteError`/`...OnCloseError`,
  `TestWindowsGroupConnCloseKillsTreeAndClosesJob`,
  `TestCloseErrWindowsInitiatedExitCodeOne`,
  `TestEnvDropsMalformedProxyWithCredentials`; допуски остановки масштабируются
  `shutdownTestSlack`. Gap 2 (Job после Start/connect) остаётся известным
  ограничением: Job не обещает потомков, порождённых до
  `AssignProcessToJobObject`.
