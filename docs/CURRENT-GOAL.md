# Текущий этап

**Статус:** фаза 0 плана исправления аудита 2026-12-15 завершена — ворота
зелёные по [checkpoints/C1-phase-0-gates.md](checkpoints/C1-phase-0-gates.md);
0.9.5 выпущен; `master` — `1c12531`, `dev` — `3606583`
**Дата:** 2026-12-15

## Цель этапа

Закрыть ворота фазы 0 плана исправления аудита 2026-12-15: усилить
документационные и кросс-платформенные ворота, починить приёмку панели и
подтвердить зелёный CI и PR. Решения и границы этапа —
[decisions/0001-phase-0-gates.md](decisions/0001-phase-0-gates.md).

## Ворота

```bash
make ci                                      # lint + secrets + gate
bash scripts/gate.sh --full                  # + sandbox-e2e и один прогон приёмки панели
bash scripts/contract-e2e.sh                 # против поднятой панели (E2E_BASE)
bash scripts/docs-check.sh                   # ссылки, пути, сироты, паритет, anchors, TestDocs
GOOS=darwin GOARCH=amd64 go vet ./...        # шаг CI «Кросс-vet тестов (darwin)»
GOOS=darwin GOARCH=arm64 go vet ./...        # компиляция тестов под macOS
```

Результаты прогонов на HEAD `a6a5a62` — в
[checkpoints/C1-phase-0-gates.md](checkpoints/C1-phase-0-gates.md): `make ci`
exit 0, `gate.sh --full` exit 0, Y4 — 6 прогонов с 0 падений (40/40),
`contract-e2e.sh` — 10 PASS / 1 SKIP, `docs-check` — 6 ok.

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS A1
(pipe/watchdog) — фаза 3; тег и публикация релиза в этой фазе не выпускаются.

## Приёмка

Каждая полоса — с тестом и зелёными воротами; ревью не автором изменения.
Итог фазы 0 зафиксирован в checkpoint C1.

## Открытые

- PR #104 (фаза 0, base `dev`) — открыт, ждёт мержа в `dev` и приёмки lead.
- PR #103 (Dependabot bump actions, base `dev`, перенацелен): secrets
  зелёный; в `master` не мержить. Allowlist gitleaks для
  `cmd/mcprig/reload_test.go` (`642ca05`) уже в `dev` и к PR #103 не
  относится.
- Dev-сборка из HEAD `a6a5a62` установлена в `~/.local/bin/mcprig` (версия
  `dev`), `mcprig.service` перезапущен, `/healthz` — ok; бэкап 0.9.5 лежит
  рядом.
- Далее — фаза 1 плана исправления аудита.
