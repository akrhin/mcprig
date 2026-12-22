#!/usr/bin/env bash
# image-scan-test.sh — Trivy прибит по digest, непинованный TRIVY_IMAGE из env
# игнорируется с предупреждением. Docker не нужен.
set -euo pipefail
cd "$(dirname "$0")/../.."

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

grep -Eq "^TRIVY_IMAGE_PINNED='aquasec/trivy:0\.69\.3@sha256:[0-9a-f]{64}'$" scripts/image-scan.sh ||
  fail "scripts/image-scan.sh: нет digest-пина aquasec/trivy:0.69.3"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

set +e
TRIVY_IMAGE='aquasec/trivy:latest' bash scripts/image-scan.sh >/dev/null 2>"$tmp/unpinned.err"
rc=$?
set -e
[ "$rc" -eq 2 ] || fail "непинованный TRIVY_IMAGE: ожидался rc=2 (usage), получен $rc"
grep -q "TRIVY_IMAGE='aquasec/trivy:latest' без digest-пина" "$tmp/unpinned.err" ||
  fail "непинованный TRIVY_IMAGE: нет предупреждения в stderr"

pin=$(sed -n "s/^TRIVY_IMAGE_PINNED='\(.*\)'$/\1/p" scripts/image-scan.sh | head -1)
set +e
TRIVY_IMAGE="$pin" bash scripts/image-scan.sh >/dev/null 2>"$tmp/pinned.err"
rc=$?
set -e
[ "$rc" -eq 2 ] || fail "пинованный TRIVY_IMAGE: ожидался rc=2 (usage), получен $rc"
if grep -q 'WARN' "$tmp/pinned.err"; then
  fail "пинованный TRIVY_IMAGE: неожиданное предупреждение: $(cat "$tmp/pinned.err")"
fi

echo "image-scan pins ok"
