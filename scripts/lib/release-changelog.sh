# shellcheck shell=bash
# release-changelog.sh — правка CHANGELOG в scripts/release.sh при выпуске
# версии: секция X.Y.Z и ссылки внизу. Подключать через source; top-level
# сайд-эффектов нет, совместимо с set -euo pipefail; на ошибке зовёт die
# вызывающего скрипта.

# add_changelog_section FILE VER PREV DATE — вставляет "## [VER] - DATE"
# после пустой строки под "## [Unreleased]" и обновляет ссылки внизу:
# [Unreleased] -> compare/vVER...HEAD, [VER] -> compare/vPREV...vVER. Если
# блока ссылок [Unreleased]: нет, файл получает только секцию; повторный
# запуск не дублирует ни секцию, ни ссылку.
add_changelog_section() { # $1 = file, $2 = X.Y.Z, $3 = prev, $4 = date
  local file=$1 ver=$2 prev=$3 date=$4 heading="## [$2] - $4" tmp ver_re
  local have_section=0 have_link=0
  ver_re=${ver//./\\.}
  grep -qF '## [Unreleased]' "$file" || die "$file: no '## [Unreleased]' section"
  if grep -qE "^## \[$ver_re\]" "$file"; then have_section=1; fi
  if grep -qE "^\[$ver_re\]:" "$file"; then have_link=1; fi
  tmp=$(mktemp)
  awk -v ver="$ver" -v prev="$prev" -v heading="$heading" \
    -v have_section="$have_section" -v have_link="$have_link" '
    /^## \[Unreleased\][[:space:]]*$/ {
      print
      seen = 1
      next
    }
    seen && !done && /^[[:space:]]*$/ {
      print
      if (!have_section) { print heading; print "" }
      done = 1
      next
    }
    /^\[Unreleased\]:[[:space:]]*/ {
      url = $0
      sub(/^\[Unreleased\]:[[:space:]]*/, "", url)
      if (index(url, "/compare/") > 0) {
        prefix = url
        sub(/compare\/.*$/, "", prefix)
        print "[Unreleased]: " prefix "compare/v" ver "...HEAD"
        if (!have_link) print "[" ver "]: " prefix "compare/v" prev "...v" ver
        next
      }
      print
      next
    }
    { print }
  ' "$file" >"$tmp"
  cat "$tmp" >"$file"
  rm -f "$tmp"
}
