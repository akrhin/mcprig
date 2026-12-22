#!/usr/bin/env bash
# release-scope-check-test.sh — регрессия release-scope-check на временных
# фикстурах: аргументы, PATCH/MINOR/MAJOR, категории, маркеры, лимиты и
# паритет EN/RU. Сети и git не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
script="$PWD/scripts/release-scope-check.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
root="$tmp/root"
mkdir -p "$root"
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

cur_target=0.9.8
write_pair() { # $1 = EN body after target heading, $2 = RU body, $3 = optional dir
  local en=$1 ru=$2 dir=${3:-$root} t=${cur_target#v}
  printf '# Changelog\n\n## [Unreleased]\n\n## [%s] - 2026-12-22\n\n%s\n' "$t" "$en" >"$dir/CHANGELOG.md"
  printf '# Журнал изменений\n\n## [Unreleased]\n\n## [%s] - 2026-12-22\n\n%s\n' "$t" "$ru" >"$dir/CHANGELOG.ru.md"
}

run() { # $1 = prev, $2 = target
  bash "$script" --prev-tag "$1" --root "$root" "$2"
}

run_lc() { # same as run under the C locale
  LC_ALL=C bash "$script" --prev-tag "$1" --root "$root" "$2"
}

expect_usage() { # $1 = name, $2 = substring, rest = command
  local name=$1 want=$2 rc=0
  shift 2
  "$@" >"$tmp/out.log" 2>&1 || rc=$?
  if [ "$rc" -ne 2 ]; then
    cat "$tmp/out.log" >&2
    fail "$name: exit $rc, want 2"
  fi
  grep -qF -- "$want" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$name: output does not mention '$want'"
  }
}

expect_fail_current() { # $1 = name, $2 = prev, $3 = target, $4 = expected substring, $5 = optional runner
  local name=$1 prev=$2 target=$3 want=$4 runner=${5:-run} rc=0
  "$runner" "$prev" "$target" >"$tmp/out.log" 2>&1 || rc=$?
  if [ "$rc" -ne 1 ]; then
    cat "$tmp/out.log" >&2
    fail "$name: exit $rc, want 1"
  fi
  grep -qF "release scope check failed" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$name: no 'release scope check failed' summary"
  }
  grep -qF -- "$want" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$name: output does not mention '$want'"
  }
}

expect_fail() { # $1 = name, $2 = prev, $3 = target, $4 = EN, $5 = RU, $6 = substring, $7 = optional runner
  cur_target=$3
  write_pair "$4" "$5"
  expect_fail_current "$1" "$2" "$3" "$6" "${7:-run}"
}

expect_pass() { # $1 = name, $2 = prev, $3 = target, $4 = EN, $5 = RU, $6 = optional WARN substring
  local name=$1 prev=$2 target=$3 en=$4 ru=$5 want_warn=${6:-} rc=0
  cur_target=$target
  write_pair "$en" "$ru"
  run "$prev" "$target" >"$tmp/out.log" 2>&1 || rc=$?
  if [ "$rc" -ne 0 ]; then
    cat "$tmp/out.log" >&2
    fail "$name: exit $rc, want 0"
  fi
  grep -qF "release scope check passed" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$name: no 'release scope check passed' summary"
  }
  if [ -n "$want_warn" ]; then
    grep -qF -- "$want_warn" "$tmp/out.log" || {
      cat "$tmp/out.log" >&2
      fail "$name: output does not mention '$want_warn'"
    }
  fi
}

EN_FIXED=$'### Fixed\n\n- Fix a crash.'
RU_FIXED=$'### Исправлено\n\n- Исправить падение.'
EN_SECURITY=$'### Security\n\n- Harden token storage.'
RU_SECURITY=$'### Безопасность\n\n- Защитить хранилище токенов.'

# Baseline valid fixture so argument tests do not trip on missing files.
cur_target=0.9.8
write_pair "$EN_FIXED" "$RU_FIXED"

# --- usage / setup errors: exit 2 ---
expect_usage "no args" "missing target version" bash "$script"
expect_usage "bad target format" "bad target version" bash "$script" --root "$root" 0.9
expect_usage "bad prev-tag format" "bad previous version" bash "$script" --prev-tag nope --root "$root" 0.9.8
expect_usage "unknown flag" "unknown option" bash "$script" --bogus 0.9.8
expect_usage "missing root dir" "root directory not found" bash "$script" --root "$tmp/nope" 0.9.8
expect_usage "prev-tag without value" "--prev-tag needs a value" bash "$script" --prev-tag
mkdir -p "$tmp/empty"
expect_usage "missing changelog files" "CHANGELOG.md: file missing" \
  bash "$script" --prev-tag 0.9.7 --root "$tmp/empty" 0.9.8
mkdir -p "$tmp/noru"
printf '# Changelog\n\n## [Unreleased]\n' >"$tmp/noru/CHANGELOG.md"
expect_usage "missing RU changelog" "CHANGELOG.ru.md: file missing" \
  bash "$script" --prev-tag 0.9.7 --root "$tmp/noru" 0.9.8

# --- valid PATCH: only Fixed / Security ---
expect_pass "valid PATCH Fixed" v0.9.7 v0.9.8 "$EN_FIXED" "$RU_FIXED"
grep -qF "release scope check: target=v0.9.8 prev=v0.9.7" "$tmp/out.log" || fail "normalized header missing"
grep -qF "PASS version bump v0.9.7 -> v0.9.8 is PATCH" "$tmp/out.log" || fail "PATCH pass line missing"

expect_pass "valid PATCH Security" 0.9.7 0.9.8 "$EN_SECURITY" "$RU_SECURITY" \
  "PASS version bump v0.9.7 -> v0.9.8 is PATCH"

# --- valid MINOR: Added + Fixed ---
EN_MINOR=$'### Added\n\n- Add one thing.\n\n- Add another thing.\n\n### Fixed\n\n- Fix one bug.'
RU_MINOR=$'### Добавлено\n\n- Добавить одну вещь.\n\n- Добавить другую вещь.\n\n### Исправлено\n\n- Исправить одну ошибку.'
expect_pass "valid MINOR Added+Fixed" 0.9.7 0.10.0 "$EN_MINOR" "$RU_MINOR"
grep -qF "PASS version bump v0.9.7 -> v0.10.0 is MINOR" "$tmp/out.log" || fail "MINOR pass line missing"

# --- MINOR with only Fixed fails ---
expect_fail "MINOR only Fixed" 0.9.7 0.10.0 "$EN_FIXED" "$RU_FIXED" \
  "is MINOR but sections have no Added/Changed/Deprecated/Removed category and no BREAKING CHANGE:"

# --- PATCH with Added fails ---
EN_ADDED_FIXED=$'### Added\n\n- Add a feature.\n\n### Fixed\n\n- Fix a bug.'
RU_ADDED_FIXED=$'### Добавлено\n\n- Добавить возможность.\n\n### Исправлено\n\n- Исправить ошибку.'
expect_fail "PATCH with Added" 0.9.7 0.9.8 "$EN_ADDED_FIXED" "$RU_ADDED_FIXED" \
  "is PATCH but sections contain feature categories (Added)"

# --- forbidden categories: Docs / Internal ---
expect_fail "docs-only category" 0.9.7 0.9.8 \
  $'### Docs\n\n- Update the README.' $'### Документация\n\n- Обновить README.' \
  "forbidden category heading '### Docs'"
grep -qF "forbidden category heading '### Документация'" "$tmp/out.log" || fail "RU Docs heading not flagged"

expect_fail "internal category" 0.9.7 0.9.8 \
  $'### Internal\n\n- Tidy the code.' $'### Внутреннее\n\n- Прибрать код.' \
  "forbidden category heading '### Internal'"
grep -qF "forbidden category heading '### Внутреннее'" "$tmp/out.log" || fail "RU Internal heading not flagged"

# --- missing and empty sections ---
printf '# Changelog\n\n## [Unreleased]\n\n## [0.9.7] - 2026-12-22\n\n### Fixed\n\n- Old fix.\n' >"$root/CHANGELOG.md"
cp "$root/CHANGELOG.md" "$root/CHANGELOG.ru.md"
expect_fail_current "missing section" 0.9.7 0.9.8 "section '## [0.9.8]' not found"

printf '# Changelog\n\n## [Unreleased]\n\n## [0.9.8] - 2026-12-22\n\n## [0.9.7] - 2026-12-22\n\n### Fixed\n\n- Old fix.\n' >"$root/CHANGELOG.md"
cp "$root/CHANGELOG.md" "$root/CHANGELOG.ru.md"
expect_fail_current "empty section" 0.9.7 0.9.8 "CHANGELOG.md: section [0.9.8] has no bullet items"

printf '# Changelog\n\n## [Unreleased]\n\n## [0.9.8] - 2026-12-22\n\n### Fixed\n\n- Fix one.\n\n## [0.9.8] - 2026-12-22\n\n### Fixed\n\n- Fix two.\n' >"$root/CHANGELOG.md"
printf '# Журнал изменений\n\n## [Unreleased]\n\n## [0.9.8] - 2026-12-22\n\n### Исправлено\n\n- Исправить раз.\n\n## [0.9.8] - 2026-12-22\n\n### Исправлено\n\n- Исправить два.\n' >"$root/CHANGELOG.ru.md"
expect_fail_current "duplicate section heading" 0.9.7 0.9.8 "duplicate section heading for [0.9.8]"

# --- duplicate category ---
expect_fail "duplicate Fixed heading" 0.9.7 0.9.8 \
  $'### Fixed\n\n- Fix one.\n\n### Fixed\n\n- Fix two.' \
  $'### Исправлено\n\n- Исправить раз.\n\n### Исправлено\n\n- Исправить два.' \
  "duplicate category heading '### Fixed'"

# --- category without bullets ---
expect_fail "category without bullets" 0.9.7 0.10.0 \
  $'### Fixed\n\n### Added\n\n- Add one.' \
  $'### Исправлено\n\n### Добавлено\n\n- Добавить одну.' \
  "category '### Fixed' has no bullet items"

# --- internal markers in bullets ---
expect_fail "internal marker bullets" 0.9.7 0.9.8 \
  $'### Fixed\n\n- Docs: rewrite README.\n\n- **Internal:** tidy code.' \
  $'### Исправлено\n\n- Исправить баг.' \
  "bullet starts with internal marker 'Docs:'"
grep -qF "bullet starts with internal marker 'Internal:'" "$tmp/out.log" || fail "Internal marker not flagged"

expect_fail "tooling marker bullets" 0.9.7 0.9.8 \
  $'### Fixed\n\n- Tooling: bump linter.\n\n- Deps: bump module.\n\n- Build: tidy Makefile.' \
  $'### Исправлено\n\n- Исправить раз.\n\n- Исправить два.\n\n- Исправить три.' \
  "bullet starts with internal marker 'Tooling:'"
grep -qF "bullet starts with internal marker 'Deps:'" "$tmp/out.log" || fail "Deps marker not flagged"
grep -qF "bullet starts with internal marker 'Build:'" "$tmp/out.log" || fail "Build marker not flagged"

expect_fail "RU internal markers under LC_ALL=C" 0.9.7 0.9.8 \
  $'### Fixed\n\n- Fix one.\n\n- Fix two.\n\n- Fix three.' \
  $'### Исправлено\n\n- Документация: обновить README.\n\n- Внутреннее: прибрать код.\n\n- Тесты: поправить тесты.' \
  "bullet starts with internal marker 'Документация:'" run_lc
grep -qF "bullet starts with internal marker 'Внутреннее:'" "$tmp/out.log" || fail "RU Внутреннее marker not flagged"
grep -qF "bullet starts with internal marker 'Тесты:'" "$tmp/out.log" || fail "RU Тесты marker not flagged"

# --- BREAKING CHANGE: pre-1.0 MINOR allowed, PATCH fails ---
EN_BREAK=$'### Fixed\n\n- **BREAKING CHANGE:** config key renamed; migrate to new_key.'
RU_BREAK=$'### Исправлено\n\n- **BREAKING CHANGE:** ключ конфига переименован; миграция на new_key.'
expect_pass "breaking pre-1.0 MINOR" 0.9.7 0.10.0 "$EN_BREAK" "$RU_BREAK" \
  "PASS version bump v0.9.7 -> v0.10.0 is MINOR"
grep -qF "WARN MINOR release is small" "$tmp/out.log" || fail "small MINOR warning missing"

expect_fail "breaking pre-1.0 PATCH" 0.9.7 0.9.8 "$EN_BREAK" "$RU_BREAK" \
  "is PATCH but contains BREAKING CHANGE:"

# --- post-1.0 rules ---
expect_pass "breaking 1.x MAJOR" 1.0.0 2.0.0 "$EN_BREAK" "$RU_BREAK" \
  "PASS version bump v1.0.0 -> v2.0.0 is MAJOR"
expect_fail "MAJOR without breaking" 1.0.0 2.0.0 "$EN_FIXED" "$RU_FIXED" \
  "is MAJOR but sections have no BREAKING CHANGE:"
expect_fail "breaking 1.x MINOR" 1.0.0 1.1.0 "$EN_BREAK" "$RU_BREAK" \
  "BREAKING CHANGE requires MAJOR after 1.0"

# --- hard limits ---
en_big=$'### Fixed\n\n'
ru_big=$'### Исправлено\n\n'
for i in $(seq 1 31); do
  en_big+="- Fix issue $i."$'\n'
  ru_big+="- Исправить проблему $i."$'\n'
done
expect_fail "31 items" 0.9.7 0.9.8 "$en_big" "$ru_big" \
  "CHANGELOG.md: too many items: 31 > 30"

en_long=$'### Fixed\n\n'
ru_long=$'### Исправлено\n\n'
for i in $(seq 1 20); do
  en_long+="- Fix issue $i."$'\n'
  ru_long+="- Исправить проблему $i."$'\n'
  for j in $(seq 1 10); do
    en_long+="  continuation $i.$j"$'\n'
    ru_long+="  продолжение $i.$j"$'\n'
  done
done
expect_fail "221 lines" 0.9.7 0.9.8 "$en_long" "$ru_long" \
  "CHANGELOG.md: too many lines: 221 > 200"

# --- soft limits: WARN but exit 0 ---
en_warn_items=$'### Fixed\n\n'
ru_warn_items=$'### Исправлено\n\n'
for i in $(seq 1 21); do
  en_warn_items+="- Fix issue $i."$'\n'
  ru_warn_items+="- Исправить проблему $i."$'\n'
done
expect_pass "21 items WARN" 0.9.7 0.9.8 "$en_warn_items" "$ru_warn_items" \
  "WARN CHANGELOG.md: many items: 21 > 20"

en_warn_lines=$'### Fixed\n\n'
ru_warn_lines=$'### Исправлено\n\n'
for i in $(seq 1 12); do
  en_warn_lines+="- Fix issue $i."$'\n'
  ru_warn_lines+="- Исправить проблему $i."$'\n'
  for j in $(seq 1 10); do
    en_warn_lines+="  continuation $i.$j"$'\n'
    ru_warn_lines+="  продолжение $i.$j"$'\n'
  done
done
expect_pass "121+ lines WARN" 0.9.7 0.9.8 "$en_warn_lines" "$ru_warn_lines" \
  "WARN CHANGELOG.md: many lines: 133 > 120"

# --- EN/RU mismatch and count tolerance ---
expect_fail "EN/RU category mismatch" 0.9.7 0.10.0 \
  $'### Added\n\n- Add one.' $'### Исправлено\n\n- Исправить одну.' \
  "EN/RU category sets differ: EN=[Added] RU=[Fixed]"

expect_pass "EN/RU count diff WARN" 0.9.7 0.9.8 \
  $'### Fixed\n\n- Fix one.\n\n- Fix two.' \
  $'### Исправлено\n\n- Исправить раз.\n\n- Исправить два.\n\n- Исправить три.\n\n- Исправить четыре.' \
  "WARN EN/RU item counts differ by 2: EN=2 RU=4"

# --- small MINOR warns, 1-2 items ---
expect_pass "small MINOR WARN" 0.9.7 0.10.0 \
  $'### Added\n\n- Add one.\n\n- Add two.' \
  $'### Добавлено\n\n- Добавить раз.\n\n- Добавить два.' \
  "WARN MINOR release is small: EN has 2 items < 3"

# --- bad version transitions ---
expect_fail "0.x to 1.0.0" 0.9.7 1.0.0 "$EN_FIXED" "$RU_FIXED" \
  "MAJOR (1.0.0) is a separate owner decision"
expect_fail "skip 0.10.1" 0.9.7 0.10.1 "$EN_ADDED_FIXED" "$RU_ADDED_FIXED" \
  "not a valid PATCH/MINOR/MAJOR step"
expect_fail "skip 0.11.0" 0.9.7 0.11.0 "$EN_ADDED_FIXED" "$RU_ADDED_FIXED" \
  "not a valid PATCH/MINOR/MAJOR step"

# --- previous version derivation from git describe ---
gitdir="$tmp/gitroot"
mkdir -p "$gitdir"
git_env=(env GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null HOME="$tmp/home" GIT_CEILING_DIRECTORIES="$tmp")
mkdir -p "$tmp/home"
"${git_env[@]}" git -C "$gitdir" init -q
"${git_env[@]}" git -C "$gitdir" -c user.email=test@example.com -c user.name=Test \
  commit --allow-empty -q -m init
"${git_env[@]}" git -C "$gitdir" tag v0.9.7
cur_target=0.9.8
write_pair "$EN_FIXED" "$RU_FIXED" "$gitdir"
rc=0
"${git_env[@]}" bash "$script" --root "$gitdir" v0.9.8 >"$tmp/out.log" 2>&1 || rc=$?
if [ "$rc" -ne 0 ]; then
  cat "$tmp/out.log" >&2
  fail "git prev-tag derivation: exit $rc, want 0"
fi
grep -qF "release scope check: target=v0.9.8 prev=v0.9.7" "$tmp/out.log" ||
  { cat "$tmp/out.log" >&2; fail "git prev-tag derivation: wrong prev in header"; }

nogit="$tmp/nogit"
mkdir -p "$nogit"
cur_target=0.9.8
write_pair "$EN_FIXED" "$RU_FIXED" "$nogit"
expect_usage "no prev-tag outside git" "cannot derive previous version" \
  "${git_env[@]}" bash "$script" --root "$nogit" v0.9.8

echo "release-scope-check test: PASS"
