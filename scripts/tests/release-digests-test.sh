#!/usr/bin/env bash
# release-digests-test.sh — офлайн-регрессия scripts/lib/release-digests.sh:
# stub `docker` в tmp PATH проверяет buildx-путь, fallback manifest --verbose,
# отбрасывание невалидного sha256, пустой дайджест при обоих отказах,
# «digest unavailable» в report_images и пропуск без docker. Сети не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
source scripts/lib/release-digests.sh

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

hex_a=$(printf 'a%.0s' $(seq 64))
hex_b=$(printf 'b%.0s' $(seq 64))
hex_short=$(printf 'c%.0s' $(seq 63))
hex_long=$(printf 'd%.0s' $(seq 65))
hex_bad=$(printf 'g%.0s' $(seq 64))
digest_a="sha256:$hex_a"
digest_b="sha256:$hex_b"
ref="ghcr.io/akrhin/mcprig:0.9.5-slim"

mkdir -p "$tmp/bin" "$tmp/empty"
cat >"$tmp/bin/docker" <<'EOF'
#!/usr/bin/env bash
# stub docker: STUB_BUILDX=fail|ok|garbage, STUB_MANIFEST=fail|ok|short|long|bad,
# STUB_VISIBLE=1|0; каждый вызов дописывается в STUB_LOG.
printf '%s\n' "$*" >>"${STUB_LOG:-/dev/null}"
if [ "${1:-}" = buildx ] && [ "${2:-}" = imagetools ] && [ "${3:-}" = inspect ]; then
  case "${STUB_BUILDX:-fail}" in
    ok) printf 'sha256:%s\n' "$STUB_HEX_A" ;;
    garbage) printf 'sha256:%s\n' "$STUB_HEX_SHORT" ;;
    *) exit 1 ;;
  esac
  exit 0
fi
if [ "${1:-}" = manifest ] && [ "${2:-}" = inspect ]; then
  if [ "${3:-}" = --verbose ]; then
    case "${STUB_MANIFEST:-fail}" in
      ok) printf '{\n  "Descriptor": {\n    "digest": "sha256:%s"\n  }\n}\n' "$STUB_HEX_B" ;;
      short) printf '{"Descriptor":{"digest":"sha256:%s"}}\n' "$STUB_HEX_SHORT" ;;
      long) printf '{"Descriptor":{"digest":"sha256:%s"}}\n' "$STUB_HEX_LONG" ;;
      bad) printf '{"Descriptor":{"digest":"sha256:%s"}}\n' "$STUB_HEX_BAD" ;;
      *) exit 1 ;;
    esac
    exit 0
  fi
  [ "${STUB_VISIBLE:-1}" = 1 ] && exit 0 || exit 1
fi
exit 1
EOF
chmod +x "$tmp/bin/docker"
export STUB_HEX_A=$hex_a STUB_HEX_B=$hex_b STUB_HEX_SHORT=$hex_short \
  STUB_HEX_LONG=$hex_long STUB_HEX_BAD=$hex_bad
export STUB_LOG="$tmp/calls.log"
export PATH="$tmp/bin:$PATH"

say() { printf '%s\n' "$*"; }
warn() { printf 'WARN %s\n' "$*" >&2; }

set_modes() { # $1 = STUB_BUILDX, $2 = STUB_MANIFEST
  export STUB_BUILDX=$1 STUB_MANIFEST=$2
  : >"$STUB_LOG"
}

expect_digest() { # $1 = case name, $2 = expected digest ('' = empty), $3 = ref
  local got rc=0
  got=$(image_digest "$3") || rc=$?
  [ "$rc" = 0 ] || fail "$1: rc=$rc (want 0)"
  [ "$got" = "$2" ] || fail "$1: got '$got', want '$2'"
  if [ -n "$got" ] && ! printf '%s\n' "$got" | grep -qE '^sha256:[0-9a-f]{64}$'; then
    fail "$1: bad sha256 format: '$got'"
  fi
}

# 1. Валидный buildx → его дайджест, fallback не нужен.
set_modes ok ok
expect_digest "buildx ok" "$digest_a" "$ref"
grep -q 'buildx imagetools inspect' "$STUB_LOG" || fail "buildx ok: buildx не вызывался"
if grep -q 'manifest inspect --verbose' "$STUB_LOG"; then
  fail "buildx ok: лишний fallback на manifest"
fi

# 2. buildx падает → fallback manifest --verbose.
set_modes fail ok
expect_digest "buildx fail → manifest" "$digest_b" "$ref"
grep -q 'manifest inspect --verbose' "$STUB_LOG" || fail "fallback: manifest --verbose не вызывался"

# 3. buildx вернул мусор (невалидный sha256, 63 hex) → fallback.
set_modes garbage ok
expect_digest "buildx garbage → manifest" "$digest_b" "$ref"
grep -q 'manifest inspect --verbose' "$STUB_LOG" || fail "buildx garbage: fallback не вызывался"

# 4. Невалидный sha256 в manifest отбрасывается: 63/65 hex и не hex.
for mode in short long bad; do
  set_modes fail "$mode"
  expect_digest "manifest $mode rejected" "" "$ref"
done
set_modes garbage short
expect_digest "garbage + short rejected" "" "$ref"

# 5. Оба пути упали → пусто, rc 0.
set_modes fail fail
expect_digest "both fail" "" "$ref"

# 6. Без docker в PATH image_digest не падает и возвращает пусто.
set_modes ok ok
got=""
rc=0
got=$(PATH="$tmp/empty" image_digest "$ref") || rc=$?
[ "$rc" = 0 ] || fail "no docker: image_digest rc=$rc"
[ -z "$got" ] || fail "no docker: image_digest вернул '$got'"

# 7. report_images: пять тегов, ok с дайджестом.
gh_slug="akrhin/mcprig"
ver="0.9.5"
set_modes ok ok
out=$(report_images) || fail "report_images (ok): rc != 0"
lines=$(printf '%s\n' "$out" | wc -l)
[ "$lines" = 5 ] || fail "report_images (ok): $lines строк, want 5: $out"
for t in "$ver-slim" "$ver-full" "$ver" latest latest-full; do
  printf '%s\n' "$out" | grep -qxF "ghcr.io/$gh_slug:$t ok (ghcr.io/$gh_slug@$digest_a)" ||
    fail "report_images (ok): нет строки для $t: $out"
done

# 8. report_images: образ виден, но оба пути дайджеста упали → digest unavailable.
set_modes fail fail
out=$(report_images) || fail "report_images (unavailable): rc != 0"
lines=$(printf '%s\n' "$out" | wc -l)
[ "$lines" = 5 ] || fail "report_images (unavailable): $lines строк, want 5: $out"
for t in "$ver-slim" "$ver-full" "$ver" latest latest-full; do
  printf '%s\n' "$out" | grep -qxF "ghcr.io/$gh_slug:$t ok (digest unavailable)" ||
    fail "report_images (unavailable): нет строки для $t: $out"
done

# 9. report_images: образ не виден → not visible yet.
set_modes ok ok
STUB_VISIBLE=0
export STUB_VISIBLE
out=$(report_images) || fail "report_images (not visible): rc != 0"
lines=$(printf '%s\n' "$out" | wc -l)
[ "$lines" = 5 ] || fail "report_images (not visible): $lines строк, want 5: $out"
printf '%s\n' "$out" | grep -qxF "ghcr.io/$gh_slug:latest not visible yet" ||
  fail "report_images (not visible): нет строки latest: $out"
unset STUB_VISIBLE

# 10. report_images без docker — warn и rc 0.
rc=0
out=$(PATH="$tmp/empty" report_images 2>"$tmp/warn.log") || rc=$?
[ "$rc" = 0 ] || fail "report_images (no docker): rc=$rc"
[ -z "$out" ] || fail "report_images (no docker): вывод '$out'"
grep -qF 'docker not installed; image report skipped' "$tmp/warn.log" ||
  fail "report_images (no docker): нет предупреждения"

echo "release-digests test: PASS"
