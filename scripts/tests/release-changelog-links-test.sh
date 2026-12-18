#!/usr/bin/env bash
# release-changelog-links-test.sh — регрессия add_changelog_section:
# секция X.Y.Z встаёт под [Unreleased], ссылки внизу обновляются
# ([Unreleased] -> compare/vX.Y.Z...HEAD, [X.Y.Z] -> compare/vPREV...vX.Y.Z),
# повторный запуск идемпотентен, файл без блока ссылок не получает новых.
# Сети и git-релиза не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
source scripts/lib/release-changelog.sh

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }
die() { fail "$*"; }

write_changelog() {
  cat >"$1" <<'EOF'
# Changelog

Format: Keep a Changelog 1.1.0, SemVer.

## [Unreleased]

### Added

- pending change

## [0.9.5] - 2026-11-30

### Added

- shipped change

[Unreleased]: https://github.com/akrhin/mcprig/compare/v0.9.5...HEAD
[0.9.5]: https://github.com/akrhin/mcprig/compare/v0.9.4...v0.9.5
[0.9.4]: https://github.com/akrhin/mcprig/compare/v0.9.3...v0.9.4
EOF
}

check_updated() { # $1 = file
  local f=$1
  [ "$(grep -c '^## \[0\.9\.6\] - 2026-12-18$' "$f")" = 1 ] ||
    fail "$f: expected one 0.9.6 heading"
  [ "$(sed -n '/^## \[Unreleased\]$/{n;n;p;q;}' "$f")" = "## [0.9.6] - 2026-12-18" ] ||
    fail "$f: 0.9.6 heading is not right under [Unreleased]"
  grep -qF '[Unreleased]: https://github.com/akrhin/mcprig/compare/v0.9.6...HEAD' "$f" ||
    fail "$f: [Unreleased] link not bumped to v0.9.6...HEAD"
  if grep -qF 'compare/v0.9.5...HEAD' "$f"; then
    fail "$f: stale [Unreleased] compare/v0.9.5...HEAD left"
  fi
  grep -qF '[0.9.6]: https://github.com/akrhin/mcprig/compare/v0.9.5...v0.9.6' "$f" ||
    fail "$f: [0.9.6] link missing or wrong"
  [ "$(grep -c '^\[0\.9\.6\]:' "$f")" = 1 ] || fail "$f: duplicated [0.9.6] link"
  [ "$(grep -c '^\[0\.9\.5\]:' "$f")" = 1 ] || fail "$f: duplicated [0.9.5] link"
  [ "$(grep -c '^\[0\.9\.4\]:' "$f")" = 1 ] || fail "$f: duplicated [0.9.4] link"
  [ "$(grep -A1 '^\[Unreleased\]:' "$f" | tail -n 1)" = \
    "[0.9.6]: https://github.com/akrhin/mcprig/compare/v0.9.5...v0.9.6" ] ||
    fail "$f: [0.9.6] link is not right after [Unreleased]"
  grep -qF '[0.9.5]: https://github.com/akrhin/mcprig/compare/v0.9.4...v0.9.5' "$f" ||
    fail "$f: old [0.9.5] link changed"
}

for name in CHANGELOG.md CHANGELOG.ru.md; do
  f="$tmp/$name"
  write_changelog "$f"
  add_changelog_section "$f" 0.9.6 0.9.5 2026-12-18
  check_updated "$f"
  cp "$f" "$f.once"
  add_changelog_section "$f" 0.9.6 0.9.5 2026-12-18
  cmp -s "$f.once" "$f" || fail "$name: second add_changelog_section is not idempotent"
done

# Файл без блока ссылок: секция добавляется, новых ссылок не появляется.
nolinks="$tmp/CHANGELOG-nolinks.md"
write_changelog "$nolinks"
grep -v '^\[Unreleased\]:\|^\[0\.9\.' "$nolinks" >"$nolinks.tmp"
mv "$nolinks.tmp" "$nolinks"
add_changelog_section "$nolinks" 0.9.6 0.9.5 2026-12-18
[ "$(grep -c '^## \[0\.9\.6\] - 2026-12-18$' "$nolinks")" = 1 ] ||
  fail "$nolinks: 0.9.6 heading missing"
if grep -q '^\[Unreleased\]:\|^\[0\.9\.6\]:' "$nolinks"; then
  fail "$nolinks: links invented in a file without a link block"
fi

echo "release-changelog-links test: PASS"
