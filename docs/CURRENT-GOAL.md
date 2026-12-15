# Текущий этап

**Статус:** фаза 0 плана исправления аудита 2026-12-15; 0.9.5 выпущен; `master` — `1c12531`, `dev` — `3606583`
**Дата:** 2026-12-15

## Цель этапа

Закрыть ворота фазы 0 плана исправления аудита 2026-12-15: усилить
документационные и кросс-платформенные ворота, починить приёмку панели и
подтвердить зелёный CI и PR. Решения и границы этапа —
[decisions/0001-phase-0-gates.md](decisions/0001-phase-0-gates.md).

## Ворота

```bash
make ci                                      # lint + secrets + gate
bash scripts/gate.sh --full                  # + sandbox-e2e, приёмка панели, Y4 5–10 прогонов
bash scripts/contract-e2e.sh                 # против поднятой панели (E2E_BASE)
bash scripts/docs-check.sh                   # ссылки, пути, сироты, паритет, anchors, TestDocs
GOOS=darwin GOARCH=arm64 go vet ./...        # компиляция тестов под darwin (arm64, amd64)
```

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS A1
(pipe/watchdog) — фаза 3; тег и публикация релиза в этой фазе не выпускаются.

## Приёмка

Каждая полоса — с тестом и зелёными воротами; ревью не автором изменения.
Прогоны ворот фиксируются отдельным checkpoint-ом после выполнения.

## Открытые

- `make ci` — зелёный на ветке фазы.
- `bash scripts/gate.sh --full` — приёмка панели Y4 (ожидание окончания
  UI-операции перед `#search-save`) прогнана 5–10 раз подряд.
- `bash scripts/contract-e2e.sh` и `bash scripts/docs-check.sh` — зелёные.
- PR #103 (base `dev`): allowlist gitleaks для `cmd/mcprig/reload_test.go`
  даёт зелёный secrets; в `master` не мержить.
- PR фазы 0 в `dev` после зелёных ворот; локальная dev-сборка из HEAD
  установлена для приёмки.
