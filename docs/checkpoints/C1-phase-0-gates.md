# C1 — Фаза 0: ворота пройдены

- **Дата:** 2026-12-15
- **Этап:** фаза 0 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-0-gates`, HEAD `a6a5a62`
- **PR:** #104 (base `dev`, открыт)
- **Статус:** PASS

## Ворота

| проверка | команда / прогон | результат |
| --- | --- | --- |
| `make ci` | `make ci` | exit 0 |
| полные ворота | `bash scripts/gate.sh --full` | exit 0 |
| контракт | `bash scripts/contract-e2e.sh` (изолированная панель, `MCPRIG_AUTH=off`) | exit 0 |
| документация | `bash scripts/docs-check.sh` | exit 0 |

### `make ci` — exit 0

- `golangci-lint` v2.15.0 — 0 issues.
- `gitleaks` v8.30.1 — 978 commits scanned, no leaks found.
- `go test ./... -race -count=1 -p 1` — все пакеты ok (e2e 110.544s,
  manager 123.524s, mcpserver 61.633s).
- `go vet` для linux; darwin `go vet` (шаг CI «Кросс-vet тестов (darwin)» в
  `.github/workflows/ci.yml`) проверен отдельно: `GOOS=darwin` `amd64` и
  `arm64` — exit 0.
- `docs-check` — 6 ok; version-pins test — PASS; `GATE OK`; `CI LOCAL OK`.

### `bash scripts/gate.sh --full` — exit 0

- sandbox-e2e — 14/14 PASS.
- приёмка панели — JSON `total 40`, `skipped 0`, `failed 0`.
- deploy-matrix — 23/23 (`DEPLOY MATRIX OK`).
- `GATE OK (full)`.

### Стабильность Y4 — 6 прогонов, 0 падений

Один прогон приёмки панели в `gate.sh --full` и ещё 5 прогонов подряд на HEAD
`a6a5a62`; каждый прогон на свежем data-dir, порт 9130, порт 9190 свободен.
Все 5 отдельных прогонов — exit 0, `total 40`, `skipped 0`, `failed 0`. Итого
6 прогонов панели на HEAD, 0 падений.

### Контракт — exit 0

Изолированная панель на HEAD `a6a5a62`, порт 9198, `MCPRIG_AUTH=off`:
10 PASS, 1 SKIP (`TestContractAPIRequiresAuth`, требует `E2E_AUTH=1`).

### Документация — exit 0

`bash scripts/docs-check.sh`: links resolve, no personal paths, no orphans,
language parity, anchors (31), doc freshness (code-derived facts).

## Dev-сборка и установка

- Сборка из чистого дерева HEAD `a6a5a62`:
  `go build -o .tmp/phase0-validator/bin-final/mcprig-dev ./cmd/mcprig`.
- `serve --version` — `dev`; sha256
  `61e69a8afe057cf19c51b941ac6b11390aaba5813b9042050c46086b46be143d`.
- Атомарно установлена в `~/.local/bin/mcprig` (0755), sha256 установленного
  совпал.
- Бэкап 0.9.5 — `~/.local/bin/mcprig.bak-0.9.5-phase0-20261215` (sha256
  `a32fed3a010965680578acb29287c49dc13109c123567d64eaf5410a7a81a063`).
- `systemctl --user restart mcprig.service` — exit 0, active/running;
  `/healthz` — HTTP 200 `{"sets":2,"status":"ok"}`; слушают 9088/9101/9102;
  журнал без warning/ошибок.

## PR и решения

- PR #104 (фаза 0) — в `dev`, ожидает мержа и приёмки lead.
- PR #103 (Dependabot bump actions) — перенацелен на `dev`, secrets зелёный;
  в `master` не мержили. Allowlist gitleaks для `cmd/mcprig/reload_test.go`
  (`642ca05`) уже в `dev` и к PR #103 не относится.
- Независимое ревью arbiter: все находки закрыты; добавлены darwin-vet в
  `docs/en/dev/release.md` и этот checkpoint.
- Тег и релиз не выпускались.

## Что не проверено / риски

- Внешние MCP-наборы проверены поверхностно: healthz, порты и журнал;
  глубокая работа через внешние серверы не прогонялась.
- Runtime на macOS и платформенный слой Windows — не проверялись, это фаза 3.
- Контрактный тест `TestContractAPIRequiresAuth` пропущен (`E2E_AUTH=1` не
  выставлялся).
