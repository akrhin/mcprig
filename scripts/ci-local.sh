#!/usr/bin/env bash
# ci-local.sh — обязательные проверки .github/workflows/ci.yml одной командой.
#
#   bash scripts/ci-local.sh ci        lint + secrets + gate (это же делает make ci)
#   bash scripts/ci-local.sh lint      golangci-lint версии из ci.yml
#   bash scripts/ci-local.sh secrets   gitleaks по всей истории с .gitleaks.toml
#   bash scripts/ci-local.sh gate      scripts/gate.sh: build, vet, race-тесты, docs-check
#   bash scripts/ci-local.sh ci-image  docker build slim/full + trivy (нужен Docker)
#
# Версии линтера и gitleaks берутся из ci.yml, чтобы локальная команда не
# отставала от CI. Инструменты ставятся go install в .tmp/ci-tools (кэш Go),
# отчёт gitleaks — в .tmp/ci. Gitleaks читает историю: в неглубоком клоне
# сначала `git fetch --unshallow`.
set -euo pipefail
cd "$(dirname "$0")/.."

ROOT=$PWD
TOOLS=$ROOT/.tmp/ci-tools
OUT=$ROOT/.tmp/ci

say() { printf '\n== %s\n' "$*"; }
die() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# Первая версия, найденная в ci.yml: единственный источник пинов.
version_from_ci() { # $1 = ERE, $2 = что вырезать после @ (необязательно)
  local v
  v=$(grep -oE "$1" .github/workflows/ci.yml | head -1) || true
  [ -n "$v" ] || die "не нашёл версию ($1) в .github/workflows/ci.yml"
  printf '%s\n' "$v"
}

ensure_tool() { # $1 = пакет, $2 = версия, $3 = имя бинаря
  mkdir -p "$TOOLS"
  GOBIN=$TOOLS go install "$1@$2" || die "не установился $3 $2 (нужна сеть или кэш модулей)"
}

lint() {
  local ver
  ver=$(version_from_ci 'version: v[0-9]+\.[0-9]+\.[0-9]+' | awk '{print $2}')
  say "golangci-lint $ver"
  ensure_tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint "$ver" golangci-lint
  "$TOOLS/golangci-lint" run --config .golangci.yml --timeout=10m
}

secrets() {
  local ver
  ver=$(version_from_ci 'gitleaks/v8@v[0-9]+\.[0-9]+\.[0-9]+' | cut -d@ -f2)
  say "gitleaks $ver (вся история)"
  if [ "$(git rev-parse --is-shallow-repository 2>/dev/null || echo false)" = true ]; then
    echo "WARN неглубокий клон: история неполная, сначала git fetch --unshallow" >&2
  fi
  ensure_tool github.com/zricethezav/gitleaks/v8 "$ver" gitleaks
  mkdir -p "$OUT"
  "$TOOLS/gitleaks" git --no-banner --redact --verbose --config .gitleaks.toml \
    --report-format json --report-path "$OUT/gitleaks.json" \
    || die "gitleaks: находки, отчёт $OUT/gitleaks.json"
}

gate() {
  say "gate.sh"
  bash scripts/gate.sh
}

ci_image() {
  command -v docker >/dev/null 2>&1 || die "нужен docker"
  say "docker build slim/full"
  docker build --target slim -t mcprig:local-slim .
  docker build --target full -t mcprig:local-full .
  say "trivy"
  bash scripts/image-scan.sh mcprig:local-slim mcprig:local-full
}

case "${1:-}" in
  ci)
    lint
    secrets
    gate
    printf '\nCI LOCAL OK\n'
    ;;
  lint) lint ;;
  secrets) secrets ;;
  gate) gate ;;
  ci-image) ci_image ;;
  -h|--help) sed -n '2,14p' "$0"; exit 0 ;;
  *) echo "usage: bash scripts/ci-local.sh {ci|lint|secrets|gate|ci-image}" >&2; exit 2 ;;
esac
