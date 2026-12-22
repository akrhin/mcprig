#!/usr/bin/env bash
# image-scan.sh — один сканер образов для всех мест: PR, релиз и недельный
# прогон. Trivy идёт контейнером aquasec/trivy:0.69.3, прибитым по digest
# (тег можно переписать, digest — нет), поэтому docker.sock
# внутрь не монтируется. Образ отдаётся файлом: docker cp переносит его через
# API демона, а не через путь на хосте — иначе в job-контейнере Gitea (act
# runner) внутренний путь не существует на хосте.
#
#   bash scripts/image-scan.sh mcprig:local-slim mcprig:local-full
#   SBOM_DIR=dist bash scripts/image-scan.sh mcprig:0.9.0-slim  # + CycloneDX
#
# Падение на любой находке HIGH/CRITICAL с исправимой версией: exit 1.
# Единственное исключение — .trivyignore (npm-bundled tar), с датой exp.
set -euo pipefail
cd "$(dirname "$0")/.."

TRIVY_IMAGE_PINNED='aquasec/trivy:0.69.3@sha256:bcc376de8d77cfe086a917230e818dc9f8528e3c852f7b1aff648949b6258d1c'
TRIVY_IMAGE=${TRIVY_IMAGE:-}
if [ -n "$TRIVY_IMAGE" ]; then
  if ! printf '%s' "$TRIVY_IMAGE" | grep -qE '@sha256:[0-9a-f]{64}$'; then
    echo "WARN TRIVY_IMAGE='$TRIVY_IMAGE' без digest-пина — использую $TRIVY_IMAGE_PINNED" >&2
    TRIVY_IMAGE=$TRIVY_IMAGE_PINNED
  fi
else
  TRIVY_IMAGE=$TRIVY_IMAGE_PINNED
fi
TRIVY_CACHE_VOLUME=${TRIVY_CACHE_VOLUME:-mcprig-trivy-cache}

if [ $# -eq 0 ]; then
  echo "usage: $0 <image> [image ...]" >&2
  exit 2
fi

tmp=$(mktemp -d)
cid=
# shellcheck disable=SC2317,SC2329 # cleanup вызывается из trap EXIT
cleanup() {
  rm -rf "$tmp"
  if [ -n "$cid" ]; then docker rm -f "$cid" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

# start_trivy <image-tar> <trivy args...>: контейнер создаётся заранее, чтобы
# docker cp положил файлы через API демона, а не через путь на хосте.
start_trivy() {
  local tar=$1
  shift
  cid=$(docker create -v "$TRIVY_CACHE_VOLUME:/root/.cache" "$TRIVY_IMAGE" "$@")
  docker cp "$tar" "$cid:/tmp/image.tar"
  if [ -f .trivyignore ]; then docker cp .trivyignore "$cid:/tmp/.trivyignore"; fi
}

rc=0
for image in "$@"; do
  echo "==> trivy: $image"
  tar="$tmp/image.tar"
  docker save "$image" -o "$tar"

  start_trivy "$tar" image --input /tmp/image.tar \
    --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed \
    --ignorefile /tmp/.trivyignore --exit-code 1
  if docker start -a "$cid"; then
    echo "ok   $image: нет находок HIGH/CRITICAL"
  else
    echo "FAIL $image: находки HIGH/CRITICAL (см. вывод trivy)" >&2
    rc=1
  fi
  docker rm -f "$cid" >/dev/null
  cid=

  if [ -n "${SBOM_DIR:-}" ]; then
    mkdir -p "$SBOM_DIR"
    name=$(printf '%s' "$image" | tr '/:@' '____')
    start_trivy "$tar" image --input /tmp/image.tar \
      --format cyclonedx --output /tmp/sbom.json
    docker start -a "$cid" >/dev/null
    docker cp "$cid:/tmp/sbom.json" "$SBOM_DIR/$name.cyclonedx.json"
    docker rm -f "$cid" >/dev/null
    cid=
  fi
done
exit "$rc"
