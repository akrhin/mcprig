# Текущий этап

**Статус:** фаза 3 плана исправления аудита 2026-12-15 — жизненный цикл,
архитектура, платформы — реализована и проходит локальные проверки; финальные
ворота и CI-ссылки дописываются после прогона. См.
[checkpoints/C4-phase-3-platforms.md](checkpoints/C4-phase-3-platforms.md),
решения — в [decisions/0004-phase-3-platforms.md](decisions/0004-phase-3-platforms.md).
Ветка `openchamber/phase-3-platforms` (база `dev` `1005e4f`); PR в `dev` открывается,
тег и релиз не выпускаются. PR/мерж/релиз и уборка worktree после мержа — за lead.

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

Локальные факты на момент написания: `bash scripts/gate.sh --full` — PASS
(`sandbox-e2e` 14/14, приёмка панели 40/0/0, deploy-matrix 23/0); кросс-vet
`darwin/amd64`, `darwin/arm64`, `windows/amd64` — PASS (22/22 пакетов
test-compile). Финальные цифры (`go test -race`, `make ci`, `docs-check`,
`openspec validate --all`) и ссылки на CI-прогоны `macos`/`windows`
дописываются после финального прогона.

## Не-цели

Новые фичи вне A1–A7 и платформ; релиз, тег и публикация в этой фазе не
выпускаются; релизный архив/установщик Windows не добавляется
(`.goreleaser.yaml` остаётся linux/darwin × amd64/arm64); `sandbox` `bwrap`
остаётся Linux-only; правки `web/app.js` (D17) не входят.

## Приёмка

Полосы A1–A7 и платформенные фиксы — с регрессионными тестами и mutation
evidence (перечислены в
[checkpoints/C4-phase-3-platforms.md](checkpoints/C4-phase-3-platforms.md));
ревью — не автором изменения (arbiter, paladin, proctor; отчёты в финальном
виде прикладываются оркестратором). Документация EN/RU, `CHANGELOG.md`/
`CHANGELOG.ru.md`, `docs/debts.md`, `openspec/specs` и кодемапы обновлены.

## Открытые

- PR в `dev`, мерж, CI-прогон `macos`/`windows` и финальные цифры ворот — за
  lead/оркестратором; тег и релиз не выпускались.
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
