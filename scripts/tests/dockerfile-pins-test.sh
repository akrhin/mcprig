#!/usr/bin/env bash
# dockerfile-pins-test.sh — каждый FROM в Dockerfile прибит по digest
# (@sha256:<64 hex>): тег можно переписать, digest — нет.
set -euo pipefail
cd "$(dirname "$0")/../.."

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

n=0
bad=0
while IFS= read -r line; do
  n=$((n + 1))
  if ! printf '%s\n' "$line" | grep -Eq '^[[:space:]]*FROM[[:space:]]+[^[:space:]]+@sha256:[0-9a-f]{64}([[:space:]]+AS[[:space:]]+[A-Za-z0-9_-]+)?[[:space:]]*$'; then
    printf '  unpinned: %s\n' "$line" >&2
    bad=$((bad + 1))
  fi
done < <(grep -E '^[[:space:]]*FROM[[:space:]]' Dockerfile || true)

[ "$n" -gt 0 ] || fail "Dockerfile: нет ни одной строки FROM"
[ "$bad" -eq 0 ] || fail "Dockerfile: $bad FROM без digest-пина"
echo "dockerfile FROM pins ok ($n)"
