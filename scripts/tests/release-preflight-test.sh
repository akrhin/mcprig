#!/usr/bin/env bash
# release-preflight-test.sh — регрессия предполётных проверок release.sh:
# environment release (required reviewer, can_admins_bypass=false, политика
# ветки master и тега v*) и активный tag ruleset для refs/tags/v*. gh
# подменяется шимом в PATH, jq считает по фикстурам формы GitHub API;
# теги и ветки в настоящем репозитории не создаются.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$PWD

command -v jq >/dev/null 2>&1 || { printf 'FAIL нужен jq\n' >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

bin="$tmp/bin"
mkdir -p "$bin"
cat >"$bin/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [ "${FAKE_GH_FAIL:-0}" = 1 ]; then
  echo "HTTP 503: fake offline" >&2
  exit 1
fi
jq_expr=""
endpoint=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --jq) jq_expr=${2:-}; shift 2 ;;
    -H|--method|-X) shift 2 ;;
    --paginate) shift ;;
    repos/*) endpoint=$1; shift ;;
    *) shift ;;
  esac
done
case "$endpoint" in
  */branches/master/protection) file=protection.json ;;
  */environments/release) file=environment.json ;;
  */environments/release/deployment-branch-policies) file=policies.json ;;
  */rulesets) file=rulesets.json ;;
  */rulesets/*) file="ruleset-${endpoint##*/}.json" ;;
  *) echo "fake gh: unexpected endpoint '$endpoint'" >&2; exit 1 ;;
esac
path="$FAKE_GH_DIR/$file"
[ -f "$path" ] || { echo "HTTP 404: Not Found" >&2; exit 1; }
exec jq -r "$jq_expr" "$path"
EOF
chmod +x "$bin/gh"

write_fixtures() { # $1 = dir
  local dir=$1
  mkdir -p "$dir"
  cat >"$dir/protection.json" <<'EOF'
{"enforce_admins":{"enabled":true},"required_status_checks":{"checks":[{"context":"ci"}],"contexts":["ci"]}}
EOF
  cat >"$dir/environment.json" <<'EOF'
{"name":"release","can_admins_bypass":false,
 "protection_rules":[
   {"type":"required_reviewers","prevent_self_review":false,
    "reviewers":[{"type":"User","reviewer":{"login":"akrhin","id":17483152}}]},
   {"type":"branch_policy"}],
 "deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}
EOF
  cat >"$dir/policies.json" <<'EOF'
{"total_count":2,"branch_policies":[{"name":"master","type":"branch"},{"name":"v*","type":"tag"}]}
EOF
  cat >"$dir/rulesets.json" <<'EOF'
[{"id":29115673,"name":"protect dev","target":"branch","enforcement":"active"},
 {"id":27553037,"name":"protect release tags","target":"tag","enforcement":"active"}]
EOF
  cat >"$dir/ruleset-29115673.json" <<'EOF'
{"id":29115673,"name":"protect dev","target":"branch","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/heads/dev"]}}}
EOF
  cat >"$dir/ruleset-27553037.json" <<'EOF'
{"id":27553037,"name":"protect release tags","target":"tag","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/tags/v*"]}},
 "rules":[{"type":"creation"},{"type":"update"},{"type":"deletion"}]}
EOF
}

case_no=0
dirs=()
make_case() {
  case_no=$((case_no + 1))
  local dir="$tmp/case-$case_no" repo="$tmp/case-$case_no/repo"
  dirs+=("$dir")
  mkdir -p "$repo/scripts/lib"
  cp "$root/scripts/release.sh" "$repo/scripts/release.sh"
  cp "$root/scripts/lib/"*.sh "$repo/scripts/lib/"
  # Заглушки следующих шагов: строгий прогон после preflight должен упасть
  # здесь, не доходя до тега и ворот.
  printf '#!/usr/bin/env bash\necho STUB release-scope-check\nexit 1\n' >"$repo/scripts/release-scope-check.sh"
  printf '#!/usr/bin/env bash\necho STUB release-docs-check\nexit 1\n' >"$repo/scripts/release-docs-check.sh"
  printf '# Changelog\n\n## [Unreleased]\n\n## [0.9.8] - 2026-12-01\n\n### Fixed\n\n- base\n' >"$repo/CHANGELOG.md"
  printf '# Журнал изменений\n\n## [Unreleased]\n\n## [0.9.8] - 2026-12-01\n\n### Fixed\n\n- base\n' >"$repo/CHANGELOG.ru.md"
  for f in README.md README.ru.md docs/en/install.md docs/ru/install.md deploy/README.md SECURITY.md; do
    mkdir -p "$repo/$(dirname "$f")"
    printf '0.9.8\n' >"$repo/$f"
  done
  printf '{"version":"0.9.8"}\n' >"$repo/server.json"
  git -C "$repo" init -q -b master
  git -C "$repo" config user.email test@example.invalid
  git -C "$repo" config user.name test
  git -C "$repo" add -A
  git -C "$repo" commit -qm init
  git -C "$repo" tag -a v0.9.8 -m base
  # Путь заканчивается на akrhin/mcprig, чтобы slug_from_remote дал GitHub slug.
  mkdir -p "$dir/remotes/akrhin"
  git init -q --bare "$dir/remotes/akrhin/mcprig.git"
  git -C "$repo" remote add gh "$dir/remotes/akrhin/mcprig.git"
  git -C "$repo" remote add origin "$dir/remotes/akrhin/mcprig.git"
  git -C "$repo" push -q gh master --tags
  write_fixtures "$dir/fixtures"
}

rc=0
run_release() { # $1 = dir, rest = args
  local dir=$1
  shift
  rc=0
  PATH="$bin:$PATH" FAKE_GH_DIR="$dir/fixtures" bash "$dir/repo/scripts/release.sh" "$@" >"$dir/out.log" 2>&1 || rc=$?
}

expect_log() { # $1 = dir, $2 = substring
  local dir=$1 want=$2
  grep -qF -- "$want" "$dir/out.log" || {
    cat "$dir/out.log" >&2
    fail "в выводе нет '$want'"
  }
}

new_case() {
  make_case
  dir="${dirs[$((case_no - 1))]}"
}

# --help и офлайн dry-run не должны зависеть от gh.
help_rc=0
bash "$root/scripts/release.sh" --help >"$tmp/help.log" 2>&1 || help_rc=$?
[ "$help_rc" -eq 0 ] || fail "--help: rc $help_rc, want 0"
grep -qF -- '--dry-run' "$tmp/help.log" || fail "--help: нет --dry-run"

new_case
rc=0
PATH="$bin:$PATH" FAKE_GH_FAIL=1 FAKE_GH_DIR="$dir/fixtures" \
  bash "$dir/repo/scripts/release.sh" 9.9.9 --dry-run >"$dir/out.log" 2>&1 || rc=$?
[ "$rc" -eq 0 ] || fail "offline dry-run: rc $rc, want 0"
expect_log "$dir" "WARN protection:"
expect_log "$dir" "dry-run: nothing changed"

# Готовый набор проходит preflight.
new_case
run_release "$dir" 9.9.9 --dry-run
[ "$rc" -eq 0 ] || { cat "$dir/out.log" >&2; fail "happy dry-run: rc $rc"; }
expect_log "$dir" "environment: reviewers=1 can_admins_bypass=false custom_branch_policies=true"
expect_log "$dir" "tag ruleset: 'protect release tags' active for refs/tags/v*"

# Боевой прогон тоже принимает готовый набор: preflight ok, тег не создан.
new_case
run_release "$dir" 9.9.9
expect_log "$dir" "preflight ok:"
expect_log "$dir" "release gate ok"
if git -C "$dir/repo" rev-parse -q --verify refs/tags/v9.9.9 >/dev/null 2>&1; then
  fail "strict dry path создал тег v9.9.9"
fi

# Отрицательные случаи: в dry-run WARN и rc 0, в боевом — FAIL и rc 1.
expect_warn_and_fail() { # $1 = name, $2 = mutate command (dir), $3 = substring
  local name=$1 mutate=$2 want=$3
  new_case
  # shellcheck disable=SC2086 # mutate — простая команда с путём без пробелов
  $mutate "$dir/fixtures"
  run_release "$dir" 9.9.9 --dry-run
  [ "$rc" -eq 0 ] || { cat "$dir/out.log" >&2; fail "$name: dry-run rc $rc, want 0"; }
  expect_log "$dir" "WARN $want"
  run_release "$dir" 9.9.9
  [ "$rc" -eq 1 ] || { cat "$dir/out.log" >&2; fail "$name: strict rc $rc, want 1"; }
  expect_log "$dir" "FAIL $want"
  if git -C "$dir/repo" rev-parse -q --verify refs/tags/v9.9.9 >/dev/null 2>&1; then
    fail "$name: создан тег v9.9.9"
  fi
}

mut_no_reviewer() {
  jq '.protection_rules |= map(if .type == "required_reviewers" then .reviewers = [] else . end)' \
    "$1/environment.json" >"$1/environment.json.new"
  mv "$1/environment.json.new" "$1/environment.json"
}
mut_bypass() {
  jq '.can_admins_bypass = true' "$1/environment.json" >"$1/environment.json.new"
  mv "$1/environment.json.new" "$1/environment.json"
}
mut_no_master() {
  jq '.branch_policies |= map(select(.name != "master")) | .total_count = (.branch_policies | length)' \
    "$1/policies.json" >"$1/policies.json.new"
  mv "$1/policies.json.new" "$1/policies.json"
}
mut_no_vtag() {
  jq '.branch_policies |= map(select(.type != "tag")) | .total_count = (.branch_policies | length)' \
    "$1/policies.json" >"$1/policies.json.new"
  mv "$1/policies.json.new" "$1/policies.json"
}
mut_no_env() { rm -f "$1/environment.json"; }
mut_ruleset_off() {
  jq 'map(if .name == "protect release tags" then .enforcement = "disabled" else . end)' \
    "$1/rulesets.json" >"$1/rulesets.json.new"
  mv "$1/rulesets.json.new" "$1/rulesets.json"
}
mut_ruleset_no_deletion() {
  jq '.rules |= map(select(.type != "deletion"))' \
    "$1/ruleset-27553037.json" >"$1/ruleset-27553037.json.new"
  mv "$1/ruleset-27553037.json.new" "$1/ruleset-27553037.json"
}

expect_warn_and_fail "no reviewer" mut_no_reviewer "environment 'release' in akrhin/mcprig has no required reviewers"
expect_warn_and_fail "bypass" mut_bypass "environment 'release' in akrhin/mcprig allows admins to bypass protection"
expect_warn_and_fail "no master policy" mut_no_master "environment 'release' in akrhin/mcprig: deployment branch policy is missing branch 'master'"
expect_warn_and_fail "no v* policy" mut_no_vtag "environment 'release' in akrhin/mcprig: deployment branch policy is missing tag 'v*'"
expect_warn_and_fail "no env" mut_no_env "environment 'release' not found in akrhin/mcprig"
expect_warn_and_fail "ruleset off" mut_ruleset_off "no active tag ruleset for refs/tags/v* in akrhin/mcprig"
expect_warn_and_fail "ruleset no deletion" mut_ruleset_no_deletion "no active tag ruleset for refs/tags/v* in akrhin/mcprig"

echo "release-preflight test: PASS"
