#!/usr/bin/env bash
# image-smoke.sh — сборка образов slim/full без публикации и их smoke.
#
#   bash scripts/image-smoke.sh         сборка slim/full + smoke обоих образов
#   bash scripts/image-smoke.sh --scan  то же + scan-gate (scripts/image-scan.sh)
#
# Собирает цели slim и full (теги mcprig:ci-slim / mcprig:ci-full, в реестр
# ничего не публикует), печатает версию бинарника, поднимает панель внутри
# контейнера без публикации портов на хост, ждёт /healthz и проверяет команду
# HEALTHCHECK образа и npx-путь full. Контейнеры удаляются на выходе.
# Без docker — FAIL (не SKIP). VERSION/REVISION (по умолчанию dev) — build-args.
set -euo pipefail
cd "$(dirname "$0")/.."

SCAN=0
case "${1:-}" in
  "") ;;
  --scan) SCAN=1 ;;
  -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
  *) echo "usage: bash scripts/image-smoke.sh [--scan]" >&2; exit 2 ;;
esac

say() { printf '\n== %s\n' "$*"; }
die() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

command -v docker >/dev/null 2>&1 || die "нужен docker (образы без него не проверить)"

VERSION=${VERSION:-dev}
REVISION=${REVISION:-dev}

CONTAINER=""
cleanup() {
  if [ -n "$CONTAINER" ]; then
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

build_start=$SECONDS
for target in slim full; do
  say "docker build $target"
  t0=$SECONDS
  docker build --target "$target" \
    --build-arg VERSION="$VERSION" --build-arg REVISION="$REVISION" \
    -t "mcprig:ci-$target" . || die "docker build $target"
  echo "ok   mcprig:ci-$target ($((SECONDS - t0))s)"
done
echo "build: $((SECONDS - build_start))s"

for target in slim full; do
  image="mcprig:ci-$target"
  say "smoke $target: serve --version"
  ver=$(docker run --rm "$image" serve --version 2>&1) || die "smoke $target: serve --version"
  printf '%s\n' "$ver"

  say "smoke $target: panel /healthz + HEALTHCHECK"
  CONTAINER="mcprig-smoke-$target-$$"
  docker run -d --name "$CONTAINER" \
    -e MCPRIG_DATA_DIR=/data -e MCPRIG_AUTH=off -e MCPRIG_PORT=9091 \
    "$image" panel >/dev/null || die "smoke $target: запуск панели"

  up=0
  for _ in $(seq 60); do
    if docker exec "$CONTAINER" wget -qO- http://127.0.0.1:9091/healthz >/dev/null 2>&1; then
      up=1
      break
    fi
    sleep 1
  done
  if [ "$up" != 1 ]; then
    docker logs "$CONTAINER" >&2 || true
    die "smoke $target: панель не ответила на /healthz за 60 с"
  fi
  # Ровно команда из HEALTHCHECK: набор на 9100, панель на 9091.
  hc=$(docker exec "$CONTAINER" sh -c \
    'wget -qO- http://127.0.0.1:9100/healthz || wget -qO- http://127.0.0.1:9091/healthz') ||
    die "smoke $target: HEALTHCHECK"
  printf 'healthz: %s\n' "$hc"

  cleanup
  CONTAINER=""
done

say "smoke full: npx cowsay"
docker run --rm --entrypoint npx mcprig:ci-full -y cowsay hi || die "smoke full: npx cowsay"

if [ "$SCAN" = 1 ]; then
  say "scan-gate"
  bash scripts/image-scan.sh mcprig:ci-slim mcprig:ci-full || die "scan-gate"
fi

printf '\nIMAGE SMOKE OK\n'
