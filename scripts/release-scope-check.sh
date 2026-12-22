#!/usr/bin/env bash
# release-scope-check.sh — детерминированная проверка секции CHANGELOG цели
# против предыдущего тега: категории Keep a Changelog, размер, паритет EN/RU
# и соответствие типа версии (PATCH/MINOR/MAJOR) содержимому. Только чтение.
#
#   bash scripts/release-scope-check.sh [--prev-tag vX.Y.Z] [--root DIR] vX.Y.Z
#
# exit 0 — PASS/WARN; 1 — есть FAIL; 2 — ошибка аргументов или разбора.
set -uo pipefail

HARD_MAX_ITEMS=30
HARD_MAX_LINES=200
TARGET_WARN_ITEMS=20
TARGET_WARN_LINES=120
MINOR_MIN_ITEMS=3
EN_RU_COUNT_TOLERANCE=1

say() { printf '%s\n' "$*"; }
ok() { say "PASS $*"; }
warn() { say "WARN $*"; }
bad() { say "FAIL $*"; fail=$((fail + 1)); }
fail=0

usage() {
  cat <<'EOF'
usage: bash scripts/release-scope-check.sh [--prev-tag <vX.Y.Z|X.Y.Z>] [--root <dir>] <vX.Y.Z|X.Y.Z>
EOF
}

prev_arg=""
root=""
target_raw=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --prev-tag)
      [ "$#" -ge 2 ] || { say "FAIL --prev-tag needs a value"; usage >&2; exit 2; }
      prev_arg=$2
      shift 2
      ;;
    --root)
      [ "$#" -ge 2 ] || { say "FAIL --root needs a directory"; usage >&2; exit 2; }
      root=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    -*)
      say "FAIL unknown option: $1"
      usage >&2
      exit 2
      ;;
    *)
      [ -z "$target_raw" ] || { say "FAIL unexpected argument: $1"; usage >&2; exit 2; }
      target_raw=$1
      shift
      ;;
  esac
done
[ -n "$target_raw" ] || { say "FAIL missing target version (want vX.Y.Z)"; usage >&2; exit 2; }

ver=${target_raw#v}
semver_re='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
if ! [[ "$ver" =~ $semver_re ]]; then
  say "FAIL bad target version '$target_raw': want vX.Y.Z or X.Y.Z"
  exit 2
fi

if [ -z "$root" ]; then
  script_dir=$(cd "$(dirname "$0")" && pwd)
  root="$script_dir/.."
fi
if [ ! -d "$root" ]; then
  say "FAIL --root directory not found: $root"
  exit 2
fi
root=$(cd "$root" && pwd)
for f in CHANGELOG.md CHANGELOG.ru.md; do
  if [ ! -f "$root/$f" ]; then
    say "FAIL $root/$f: file missing"
    exit 2
  fi
done

if [ -n "$prev_arg" ]; then
  prev_raw=$prev_arg
else
  prev_raw=$(git -C "$root" describe --tags --abbrev=0 2>/dev/null) || {
    say "FAIL cannot derive previous version: git describe --tags --abbrev=0 failed (pass --prev-tag)"
    exit 2
  }
fi
prev_ver=${prev_raw#v}
if ! [[ "$prev_ver" =~ $semver_re ]]; then
  say "FAIL bad previous version '$prev_raw': want vX.Y.Z or X.Y.Z"
  exit 2
fi

say "release scope check: target=v$ver prev=v$prev_ver"

declare -A en_cats=() ru_cats=()
en_present=0; en_items=0; en_lines=0
ru_present=0; ru_items=0; ru_lines=0
has_breaking=0
breaking_loc=""

internal_marker() { # prints the marker name when the bullet starts with one
  local t=$1 marker
  t=${t#"${t%%[![:space:]]*}"}
  t=${t#\*\*}
  case "$t" in
    *:*) ;;
    *) return 0 ;;
  esac
  marker=${t%%:*}
  marker=${marker%"${marker##*[![:space:]]}"}
  # Explicit variants: ${var,,} does not fold Cyrillic under LC_ALL=C.
  case "$marker" in
    docs|Docs|DOCS|internal|Internal|INTERNAL|ci|Ci|CI|chore|Chore|CHORE|\
    tests|Tests|TESTS|test|Test|TEST|refactor|Refactor|REFACTOR|\
    tooling|Tooling|TOOLING|deps|Deps|DEPS|dependencies|Dependencies|DEPENDENCIES|\
    build|Build|BUILD|тулинг|Тулинг|ТУЛИНГ|\
    документация|Документация|ДОКУМЕНТАЦИЯ|\
    внутреннее|Внутреннее|ВНУТРЕННЕЕ|тесты|Тесты|ТЕСТЫ)
      printf '%s' "$marker"
      ;;
  esac
}

canon_category() { # $1 = en|ru, $2 = heading name -> canonical English name
  case "$1:$2" in
    en:Added|ru:Добавлено) printf 'Added' ;;
    en:Changed|ru:Изменено) printf 'Changed' ;;
    en:Deprecated|ru:Устарело) printf 'Deprecated' ;;
    en:Removed|ru:Удалено) printf 'Removed' ;;
    en:Fixed|ru:Исправлено) printf 'Fixed' ;;
    en:Security|ru:Безопасность) printf 'Security' ;;
  esac
}

check_limits() { # $1 = file label, $2 = items, $3 = lines
  local f=$1 items=$2 lines=$3
  if [ "$items" -gt "$HARD_MAX_ITEMS" ]; then
    bad "$f: too many items: $items > $HARD_MAX_ITEMS (split the release)"
  elif [ "$items" -gt "$TARGET_WARN_ITEMS" ]; then
    warn "$f: many items: $items > $TARGET_WARN_ITEMS"
  else
    ok "$f: items $items <= $TARGET_WARN_ITEMS"
  fi
  if [ "$lines" -gt "$HARD_MAX_LINES" ]; then
    bad "$f: too many lines: $lines > $HARD_MAX_LINES (split the release)"
  elif [ "$lines" -gt "$TARGET_WARN_LINES" ]; then
    warn "$f: many lines: $lines > $TARGET_WARN_LINES"
  else
    ok "$f: lines $lines <= $TARGET_WARN_LINES"
  fi
}

parse_section() { # $1 = file label, $2 = lang, $3 = path
  local f=$1 lang=$2 path=$3
  local fail_before=$fail
  local present=0 items=0 lines=0
  local kind a b cat_line cat_name canon marker
  local -A seen_cat=()
  local out rc=0

  out=$(awk -v ver="$ver" '
    function flush_cat() {
      if (cur_cat != "") {
        if (cur_items == 0) print "EMPTYCAT\t" cur_cat_line "\t" cur_cat
      }
      cur_cat = ""
    }
    BEGIN {
      escaped = ver
      gsub(/\./, "[.]", escaped)
      head_re = "^## \\[" escaped "\\]( - [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9])?$"
      in_sec = 0; found = 0; cur_cat = ""; cur_cat_line = 0; cur_items = 0
      items = 0; lines = 0
    }
    {
      line = $0
      if (line ~ /^## /) {
        if (in_sec) { flush_cat(); in_sec = 0 }
        if (line ~ head_re) {
          found++
          if (found == 1) { in_sec = 1; print "SECTION\t" NR }
          else { print "DUPSECTION\t" NR }
        }
        next
      }
      if (!in_sec) next
      if (line ~ /^[[:space:]]*$/) next
      lines++
      if (line ~ /^### /) {
        flush_cat()
        name = substr(line, 5)
        sub(/[[:space:]]+$/, "", name)
        cur_cat = name
        cur_cat_line = NR
        cur_items = 0
        print "CAT\t" NR "\t" name
        next
      }
      if (cur_cat == "") {
        print "BEFORE\t" NR
        next
      }
      if (line ~ /^- /) {
        items++
        cur_items++
        print "BULLET\t" NR "\t" substr(line, 3)
        next
      }
      if (line ~ /^[[:space:]]/) {
        print "CONT\t" NR "\t" line
        next
      }
      print "BADLINE\t" NR
    }
    END {
      if (in_sec) flush_cat()
      if (found == 0) print "NOSECTION"
      print "COUNTS\t" items "\t" lines
    }
  ' "$path") || rc=$?
  if [ "$rc" -ne 0 ]; then
    say "FAIL $f: cannot parse (awk exit $rc)"
    exit 2
  fi

  while IFS=$'\t' read -r kind a b; do
    case "$kind" in
      SECTION) present=1 ;;
      NOSECTION) ;;
      DUPSECTION) bad "$f:$a: duplicate section heading for [$ver]" ;;
      CAT)
        cat_line=$a
        cat_name=$b
        canon=$(canon_category "$lang" "$cat_name")
        if [ -z "$canon" ]; then
          bad "$f:$cat_line: forbidden category heading '### $cat_name'"
        else
          if [ -n "${seen_cat[$canon]:-}" ]; then
            bad "$f:$cat_line: duplicate category heading '### $cat_name' (first at line ${seen_cat[$canon]})"
          else
            seen_cat[$canon]=$cat_line
          fi
          if [ "$lang" = en ]; then
            en_cats[$canon]=1
          else
            ru_cats[$canon]=1
          fi
        fi
        ;;
      EMPTYCAT) bad "$f:$a: category '### $b' has no bullet items" ;;
      BEFORE) bad "$f:$a: content before first category heading" ;;
      BADLINE) bad "$f:$a: unexpected content outside a bullet" ;;
      BULLET)
        marker=$(internal_marker "$b")
        if [ -n "$marker" ]; then
          bad "$f:$a: bullet starts with internal marker '$marker:'"
        fi
        if [[ "$b" == *"BREAKING CHANGE:"* ]] && [ "$has_breaking" = 0 ]; then
          has_breaking=1
          breaking_loc="$f:$a"
        fi
        ;;
      CONT)
        if [[ "$b" == *"BREAKING CHANGE:"* ]] && [ "$has_breaking" = 0 ]; then
          has_breaking=1
          breaking_loc="$f:$a"
        fi
        ;;
      COUNTS) items=$a; lines=$b ;;
    esac
  done <<<"$out"

  if [ "$present" = 0 ]; then
    bad "$f: section '## [$ver]' not found"
  elif [ "$items" -eq 0 ]; then
    bad "$f: section [$ver] has no bullet items"
  elif [ "$fail" -eq "$fail_before" ]; then
    ok "$f: section [$ver] valid ($items items, $lines lines)"
  fi

  if [ "$lang" = en ]; then
    en_present=$present; en_items=$items; en_lines=$lines
  else
    ru_present=$present; ru_items=$items; ru_lines=$lines
  fi

  if [ "$present" = 1 ]; then
    check_limits "$f" "$items" "$lines"
  fi
}

parse_section "CHANGELOG.md" en "$root/CHANGELOG.md"
parse_section "CHANGELOG.ru.md" ru "$root/CHANGELOG.ru.md"

read -r pmaj pmin ppat <<<"${prev_ver//./ }"
read -r tmaj tmin tpat <<<"${ver//./ }"

if [ "$en_present" = 1 ] && [ "$ru_present" = 1 ]; then
  categories=(Added Changed Deprecated Removed Fixed Security)
  catset_en=""; catset_ru=""
  for c in "${categories[@]}"; do
    [ -n "${en_cats[$c]:-}" ] && catset_en+="${catset_en:+,}$c"
    [ -n "${ru_cats[$c]:-}" ] && catset_ru+="${catset_ru:+,}$c"
  done
  if [ "$catset_en" != "$catset_ru" ]; then
    bad "EN/RU category sets differ: EN=[$catset_en] RU=[$catset_ru]"
  else
    ok "EN/RU category sets match: [$catset_en]"
  fi

  diff=$((en_items - ru_items))
  abs_diff=${diff#-}
  if [ "$abs_diff" -gt "$EN_RU_COUNT_TOLERANCE" ]; then
    warn "EN/RU item counts differ by $abs_diff: EN=$en_items RU=$ru_items (tolerance $EN_RU_COUNT_TOLERANCE)"
  else
    ok "EN/RU item counts match within tolerance $EN_RU_COUNT_TOLERANCE: EN=$en_items RU=$ru_items"
  fi

  bump=""
  if [ "$tmaj" -eq "$pmaj" ] && [ "$tmin" -eq "$pmin" ] && [ "$tpat" -eq $((ppat + 1)) ]; then
    bump=PATCH
  elif [ "$tmaj" -eq "$pmaj" ] && [ "$tmin" -eq $((pmin + 1)) ] && [ "$tpat" -eq 0 ]; then
    bump=MINOR
  elif [ "$tmaj" -eq $((pmaj + 1)) ] && [ "$tmin" -eq 0 ] && [ "$tpat" -eq 0 ]; then
    bump=MAJOR
  fi

  if [ -z "$bump" ]; then
    bad "version bump v$prev_ver -> v$ver: not a valid PATCH/MINOR/MAJOR step"
  else
    has_feature=0; feature_list=""
    for c in Added Changed Deprecated Removed; do
      if [ -n "${en_cats[$c]:-}" ] || [ -n "${ru_cats[$c]:-}" ]; then
        has_feature=1
        feature_list+="${feature_list:+,}$c"
      fi
    done

    case "$bump" in
      PATCH)
        patch_ok=1
        if [ "$has_breaking" = 1 ]; then
          if [ "$pmaj" -eq 0 ]; then
            bad "version bump v$prev_ver -> v$ver is PATCH but contains BREAKING CHANGE: ($breaking_loc); pre-1.0 breaking needs MINOR"
          else
            bad "version bump v$prev_ver -> v$ver is PATCH but contains BREAKING CHANGE: ($breaking_loc); breaking needs MAJOR"
          fi
          patch_ok=0
        fi
        if [ "$has_feature" = 1 ]; then
          bad "version bump v$prev_ver -> v$ver is PATCH but sections contain feature categories ($feature_list); PATCH requires only Fixed/Security"
          patch_ok=0
        fi
        if [ "$patch_ok" = 1 ]; then
          ok "version bump v$prev_ver -> v$ver is PATCH: only Fixed/Security and no BREAKING CHANGE:"
        fi
        ;;
      MINOR)
        minor_ok=1
        if [ "$pmaj" -ge 1 ] && [ "$has_breaking" = 1 ]; then
          bad "version bump v$prev_ver -> v$ver is MINOR but contains BREAKING CHANGE: ($breaking_loc); BREAKING CHANGE requires MAJOR after 1.0"
          minor_ok=0
        fi
        if [ "$has_feature" = 0 ] && [ "$has_breaking" = 0 ]; then
          bad "version bump v$prev_ver -> v$ver is MINOR but sections have no Added/Changed/Deprecated/Removed category and no BREAKING CHANGE:; use PATCH"
          minor_ok=0
        fi
        if [ "$minor_ok" = 1 ]; then
          detail=""
          [ "$has_feature" = 1 ] && detail="feature categories: $feature_list"
          [ "$has_breaking" = 1 ] && detail="${detail:+$detail + }BREAKING CHANGE: at $breaking_loc"
          ok "version bump v$prev_ver -> v$ver is MINOR: $detail"
          if [ "$en_items" -lt "$MINOR_MIN_ITEMS" ]; then
            warn "MINOR release is small: EN has $en_items items < $MINOR_MIN_ITEMS"
          fi
          if [ "$ru_items" -lt "$MINOR_MIN_ITEMS" ]; then
            warn "MINOR release is small: RU has $ru_items items < $MINOR_MIN_ITEMS"
          fi
        fi
        ;;
      MAJOR)
        if [ "$pmaj" -eq 0 ]; then
          bad "version bump v$prev_ver -> v$ver: MAJOR (1.0.0) is a separate owner decision; policy stays 0.x"
        elif [ "$has_breaking" = 0 ]; then
          bad "version bump v$prev_ver -> v$ver is MAJOR but sections have no BREAKING CHANGE:"
        else
          ok "version bump v$prev_ver -> v$ver is MAJOR with BREAKING CHANGE: ($breaking_loc)"
        fi
        ;;
    esac
  fi
fi

if [ "$fail" -ne 0 ]; then
  say "release scope check failed"
  exit 1
fi
say "release scope check passed"
exit 0
