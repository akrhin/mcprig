#!/usr/bin/env bash
# gate.sh — локальные ворота одной командой.
#
#   bash scripts/gate.sh          gofmt, build, vet, тесты с -race, docs-check
#                                 и его тест, version-pins, release-scope-check,
#                                 release-docs-check, release-changelog-links,
#                                 release-digests, gate-timeout, attestations и
#                                 release-preflight тесты
#   bash scripts/gate.sh --full   то же + bwrap-песочница, приёмка панели
#                                 (panel.cjs + gui-phase4.cjs), contract-e2e
#                                 (E2E_AUTH=1), deploy-matrix и docker build +
#                                 smoke образов slim/full (нужен Docker)
#   GATE_COVER=<файл> bash scripts/gate.sh — тесты с -coverprofile и итог покрытия
#
# Приёмке нужны Playwright и axe-core@4.14.1. Она собирает панель и stdio-фикстуру testmcp,
# поднимает панель без пароля на свободном порту 9130–9189 (живые наборы на
# 9100–9110 не задеваются, 9190 остаётся свободным для набора beta), гоняет
# panel.cjs и gui-phase4.cjs (axe-core матрица и /login) и гасит стенд на выходе.
# Парольная панель на втором свободном порту из того же диапазона нужна
# gui-phase4 (ACC_LOGIN_BASE) и contract-e2e (E2E_AUTH=1).
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

# Ворота не наследуют пользовательское окружение mcprig: MCPRIG_PORT, логин,
# пароль и TLS-переменные из шелла или прошлого прогона не должны менять
# диапазон портов и поведение тестов — как в чистом CI.
for name in $(compgen -e MCPRIG_ || true); do unset "$name"; done

FULL=0
case "${1:-}" in
  "") ;;
  --full) FULL=1 ;;
  -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
  *) echo "usage: bash scripts/gate.sh [--full]" >&2; exit 2 ;;
esac

WORK=""
PANEL_PID=""
PANEL2_PID=""
cleanup() {
  if [ -n "$PANEL_PID" ]; then
    kill "$PANEL_PID" 2>/dev/null || true
    wait "$PANEL_PID" 2>/dev/null || true
  fi
  if [ -n "$PANEL2_PID" ]; then
    kill "$PANEL2_PID" 2>/dev/null || true
    wait "$PANEL2_PID" 2>/dev/null || true
  fi
  [ -n "$WORK" ] && rm -rf "$WORK"
}
trap cleanup EXIT

say() { printf '\n== %s\n' "$*"; }
die() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

say "gofmt"
gofmt_out=$(gofmt -l .) || die "gofmt не запустился"
# Шаблон agentbench — скопированная фикстура, .tmp — царапки сессий: не наш код.
gofmt_out=$(printf '%s\n' "$gofmt_out" | grep -vE '^(tools/agentbench/world/template/vendor/|\.tmp/)' || true)
if [ -n "$gofmt_out" ]; then
  printf '%s\n' "$gofmt_out" | sed 's/^/  /' >&2
  die "gofmt: файлы надо отформатировать"
fi

say "go build"
go build ./... || die "go build"

say "go vet"
go vet ./... || die "go vet"

say "go test (race, -p 1)"
if [ -n "${GATE_COVER:-}" ]; then
  go test ./... -race -count=1 -p 1 -timeout 20m -covermode=atomic -coverprofile="$GATE_COVER" || die "go test"
  go tool cover -func="$GATE_COVER" | tail -1
else
  go test ./... -race -count=1 -p 1 -timeout 20m || die "go test"
fi

say "docs-check"
bash scripts/docs-check.sh || die "docs-check"

say "docs-check test"
bash scripts/tests/docs-check-test.sh || die "docs-check test"

say "version-pins test"
bash scripts/tests/version-pins-test.sh || die "version-pins test"

say "release-docs-check test"
bash scripts/tests/release-docs-check-test.sh || die "release-docs-check test"

say "release-scope check test"
bash scripts/tests/release-scope-check-test.sh || die "release-scope check test"

say "image-scan pins test"
bash scripts/tests/image-scan-test.sh || die "image-scan pins test"

say "release-changelog-links test"
bash scripts/tests/release-changelog-links-test.sh || die "release-changelog-links test"

say "dockerfile FROM pins test"
bash scripts/tests/dockerfile-pins-test.sh || die "dockerfile FROM pins test"

say "gitleaks allowlist test"
bash scripts/tests/gitleaks-config-test.sh || die "gitleaks allowlist test"

say "release-digests test"
bash scripts/tests/release-digests-test.sh || die "release-digests test"

say "attestations test"
bash scripts/tests/attestations-test.sh || die "attestations test"

say "release-preflight test"
bash scripts/tests/release-preflight-test.sh || die "release-preflight test"

say "dev-real-set test"
bash scripts/tests/dev-real-set-test.sh || die "dev-real-set test"

say "gate-timeout test"
bash scripts/tests/gate-timeout-test.sh || die "gate-timeout test"

say "shellcheck test"
bash scripts/tests/shellcheck-test.sh || die "shellcheck test"

say "soak test"
bash scripts/tests/soak-test.sh || die "soak test"

if [ "$FULL" = 1 ]; then
  say "sandbox-e2e"
  bash scripts/sandbox-e2e.sh || die "sandbox-e2e"

  say "приёмка панели"
  global=$(npm root -g 2>/dev/null || true)
  for mod in playwright axe-core; do
    if ! node -e "require.resolve('$mod')" >/dev/null 2>&1; then
      if [ -n "$global" ] && NODE_PATH="$global${NODE_PATH:+:$NODE_PATH}" node -e "require.resolve('$mod')" >/dev/null 2>&1; then
        export NODE_PATH="$global${NODE_PATH:+:$NODE_PATH}"
      else
        die "приёмка панели: нужен node с модулем $mod — npm i -g playwright@1.65.0 axe-core@4.14.1 (или NODE_PATH=...)"
      fi
    fi
  done
  axe_version=$(node -e 'process.stdout.write(require("axe-core/package.json").version)' 2>/dev/null || true)
  [ "$axe_version" = "4.14.1" ] ||
    die "приёмка панели: нужен axe-core@4.14.1, найден ${axe_version:-нет} — npm i -g axe-core@4.14.1 (или NODE_PATH=...)"

  WORK=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-gate.XXXXXX") || die "mktemp"
  mkdir -p "$WORK/data"
  go build -o "$WORK/mcprig" ./cmd/mcprig || die "сборка панели"
  go build -o "$WORK/testmcp" ./cmd/testmcp || die "сборка testmcp"

  # beta в panel.cjs жёстко берёт 9190 и проверяет отказ, если порт занят.
  if (exec 3<>"/dev/tcp/127.0.0.1/9190") 2>/dev/null; then
    die "порт 9190 занят — scripts/acceptance/panel.cjs использует его для набора beta"
  fi

  PORT=$(for p in $(seq 9130 9189); do
    (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null || { echo "$p"; break; }
  done)
  [ -n "$PORT" ] || die "нет свободного порта панели в 9130–9189"

  # Приёмка панели рассчитана на штатный диапазон 9100–9199 (beta — 9190);
  # сдвинутая тестовая база (9400 при занятых 9200–9299) ломает этот шаг.
  MCPRIG_DATA_DIR="$WORK/data" MCPRIG_TEST_PORT_BASE='' MCPRIG_AUTH=off MCPRIG_PORT="$PORT" \
    "$WORK/mcprig" panel >"$WORK/panel.log" 2>&1 &
  PANEL_PID=$!

  up=0
  for _ in $(seq 60); do
    if curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then up=1; break; fi
    sleep 0.5
  done
  if [ "$up" != 1 ]; then
    tail -20 "$WORK/panel.log" >&2
    die "панель не ответила на /healthz (порт $PORT)"
  fi

  ACC_BASE="http://127.0.0.1:$PORT" ACC_DAP="$WORK/testmcp" \
    node scripts/acceptance/panel.cjs || { tail -20 "$WORK/panel.log" >&2; die "приёмка панели"; }

  say "парольная панель для gui-phase4 (/login) и contract-e2e"
  PORT2=$(for p in $(seq 9130 9189); do
    [ "$p" = "$PORT" ] && continue
    (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null || { echo "$p"; break; }
  done)
  [ -n "$PORT2" ] || die "нет свободного второго порта панели в 9130–9189 (gui-phase4 / contract-e2e)"

  PASS=$(openssl rand -hex 16 2>/dev/null || true)
  if [ -z "$PASS" ]; then
    PASS=$(od -An -N16 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n' || true)
  fi
  [ -n "$PASS" ] || die "не удалось сгенерировать пароль парольной панели"

  mkdir -p "$WORK/contract-data"
  MCPRIG_DATA_DIR="$WORK/contract-data" MCPRIG_TEST_PORT_BASE='' \
    MCPRIG_AUTH='' MCPRIG_PASSWORD_HASH='' MCPRIG_PROXY_SECRET='' \
    MCPRIG_PASSWORD="$PASS" MCPRIG_PORT="$PORT2" \
    "$WORK/mcprig" panel >"$WORK/contract-panel.log" 2>&1 &
  PANEL2_PID=$!

  up=0
  for _ in $(seq 60); do
    if curl -fsS "http://127.0.0.1:$PORT2/healthz" >/dev/null 2>&1; then up=1; break; fi
    sleep 0.5
  done
  if [ "$up" != 1 ]; then
    tail -20 "$WORK/contract-panel.log" >&2
    die "парольная панель не ответила на /healthz (порт $PORT2)"
  fi

  say "GUI-приёмка (gui-phase4.cjs)"
  ACC_BASE="http://127.0.0.1:$PORT" ACC_LOGIN_BASE="http://127.0.0.1:$PORT2" ACC_LOGIN_PASSWORD="$PASS" \
    node scripts/acceptance/gui-phase4.cjs ||
    { tail -20 "$WORK/panel.log" "$WORK/contract-panel.log" >&2; die "GUI-приёмка (gui-phase4.cjs)"; }

  say "contract-e2e (та же парольная панель, E2E_AUTH=1)"
  E2E_BASE="http://127.0.0.1:$PORT2" E2E_AUTH=1 E2E_PASSWORD="$PASS" \
    bash scripts/contract-e2e.sh || { tail -20 "$WORK/contract-panel.log" >&2; die "contract-e2e"; }

  say "приёмка моделей развёртывания"
  MCPRIG_BIN="$WORK/mcprig" bash scripts/acceptance/deploy-matrix.sh ||
    die "приёмка моделей развёртывания"

  say "docker build + smoke образов"
  bash scripts/image-smoke.sh || die "docker build + smoke образов"
fi

printf '\nGATE OK%s\n' "$([ "$FULL" = 1 ] && echo ' (full)')"
