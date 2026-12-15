#!/usr/bin/env bash
# gate.sh — локальные ворота одной командой.
#
#   bash scripts/gate.sh          gofmt, build, vet, тесты с -race, docs-check
#   bash scripts/gate.sh --full   то же + bwrap-песочница и приёмка панели
#   GATE_COVER=<файл> bash scripts/gate.sh — тесты с -coverprofile и итог покрытия
#
# Приёмке нужен Playwright. Она собирает панель и stdio-фикстуру testmcp,
# поднимает панель без пароля на свободном порту 9130–9189 (живые наборы на
# 9100–9110 не задеваются, 9190 остаётся свободным для набора beta), гоняет
# 40 шагов и гасит стенд на выходе.
set -uo pipefail
cd "$(dirname "$0")/.."

FULL=0
case "${1:-}" in
  "") ;;
  --full) FULL=1 ;;
  -h|--help) sed -n '2,11p' "$0"; exit 0 ;;
  *) echo "usage: bash scripts/gate.sh [--full]" >&2; exit 2 ;;
esac

WORK=""
PANEL_PID=""
cleanup() {
  if [ -n "$PANEL_PID" ]; then
    kill "$PANEL_PID" 2>/dev/null || true
    wait "$PANEL_PID" 2>/dev/null || true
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

say "go vet (darwin)"
# go build не компилирует _test.go, а тесты обращаются к полям ОС
# (syscall.Stat_t.Ctim на linux / Ctimespec на darwin): кросс-vet ловит это локально.
for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch go vet ./... || die "go vet darwin/$arch"
done

say "go test (race, -p 1)"
if [ -n "${GATE_COVER:-}" ]; then
  go test ./... -race -count=1 -p 1 -covermode=atomic -coverprofile="$GATE_COVER" || die "go test"
  go tool cover -func="$GATE_COVER" | tail -1
else
  go test ./... -race -count=1 -p 1 || die "go test"
fi

say "docs-check"
bash scripts/docs-check.sh || die "docs-check"

say "version-pins test"
bash scripts/tests/version-pins-test.sh || die "version-pins test"

if [ "$FULL" = 1 ]; then
  say "sandbox-e2e"
  bash scripts/sandbox-e2e.sh || die "sandbox-e2e"

  say "приёмка панели"
  if ! node -e 'require.resolve("playwright")' >/dev/null 2>&1; then
    global=$(npm root -g 2>/dev/null || true)
    if [ -n "$global" ] && NODE_PATH="$global" node -e 'require.resolve("playwright")' >/dev/null 2>&1; then
      export NODE_PATH="$global"
    else
      die "приёмка панели: нужен node с модулем playwright — npm i -g playwright@1.65.0"
    fi
  fi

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
  MCPRIG_DATA_DIR="$WORK/data" MCPRIG_TEST_PORT_BASE= MCPRIG_AUTH=off MCPRIG_PORT="$PORT" \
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

  say "приёмка моделей развёртывания"
  MCPRIG_BIN="$WORK/mcprig" bash scripts/acceptance/deploy-matrix.sh ||
    die "приёмка моделей развёртывания"
fi

printf '\nGATE OK%s\n' "$([ "$FULL" = 1 ] && echo ' (full)')"
