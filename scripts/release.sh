#!/usr/bin/env bash
# release.sh — весь релиз mcprig одной командой, в порядке, которым выпущен 0.9.3.
#
#   scripts/release.sh X.Y.Z [--dry-run] [--no-push]
#
# --dry-run  read-only: печатает план и предполётные проверки, ничего не меняет
#            и не падает на грязном дереве (только предупреждает).
# --no-push  выполняет локальные шаги до ворот включительно и останавливается.
#
# Порядок: preflight → ветка release/X.Y.Z → подъём версии → release-docs-check →
# коммит и аннотированный тег vX.Y.Z (до ворот: TestDocsVersionPins читает
# git describe --tags --abbrev=0) → ворота → пуш ветки и тега в GitHub → PR в
# защищённый master → ожидание проверок и мерж → master и тег в Gitea → отчёт.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
source scripts/lib/version-pins.sh

usage() {
  cat <<'EOF'
usage: scripts/release.sh X.Y.Z [--dry-run] [--no-push]
  --dry-run  print the plan and read-only preflight results; change nothing
  --no-push  run the local steps through the gate, then stop
EOF
}

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
warn() { printf 'WARN %s\n' "$*" >&2; }
die() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# owner/repo из remote: последние два компонента пути (https, ssh и порт).
slug_from_remote() {
  local url repo parent
  url=$(git remote get-url "$1" 2>/dev/null) || return 1
  url=${url%.git}
  repo=${url##*/}
  parent=${url%/*}
  printf '%s/%s\n' "${parent##*/}" "$repo"
}

# enforce_admins + число обязательных проверок master, одной строкой @tsv.
protection_tsv() {
  gh api -H 'Accept: application/vnd.github+json' \
    "repos/$1/branches/master/protection" \
    --jq '[(.enforce_admins.enabled // false), ((.required_status_checks.checks // []) | length), ((.required_status_checks.contexts // []) | length)] | @tsv'
}

# Вставить "## [X.Y.Z] - дата" после пустой строки под "## [Unreleased]".
add_changelog_section() {
  local file=$1 heading=$2 tmp
  grep -qF '## [Unreleased]' "$file" || die "$file: no '## [Unreleased]' section"
  tmp=$(mktemp)
  awk -v heading="$heading" '
    { print }
    /^## \[Unreleased\][[:space:]]*$/ { seen = 1; next }
    seen && !done && /^[[:space:]]*$/ { print heading; print ""; done = 1 }
  ' "$file" >"$tmp"
  cat "$tmp" >"$file"
  rm -f "$tmp"
}

raw=""
dry_run=0
no_push=0
for arg in "$@"; do
  case "$arg" in
    -h|--help) usage; exit 0 ;;
    --dry-run) dry_run=1 ;;
    --no-push) no_push=1 ;;
    -*) usage >&2; die "unknown option: $arg" ;;
    *)
      [ -z "$raw" ] || { usage >&2; die "unexpected argument: $arg"; }
      raw=$arg
      ;;
  esac
done
[ -n "$raw" ] || { usage >&2; exit 2; }

ver=${raw#v}
[[ "$ver" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { usage >&2; die "bad version '$raw': want X.Y.Z"; }
tag="v$ver"

if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
  die "tag $tag already exists"
fi

gh_slug=""
gh_slug=$(slug_from_remote gh) || warn "cannot derive GitHub slug from remote 'gh'"
origin_slug=""
origin_slug=$(slug_from_remote origin) || warn "cannot derive Gitea slug from remote 'origin'"

old=""
old=$(git describe --tags --abbrev=0 2>/dev/null) || old=""
old=${old#v}
if [ -n "$old" ] && ! [[ "$old" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  old=""
fi

if [ "$dry_run" = 1 ]; then
  step "1/8 preflight (read-only)"
  branch=$(git rev-parse --abbrev-ref HEAD 2>/dev/null) || branch="?"
  say "branch: $branch$([ "$branch" = master ] && echo '' || echo ' (the real run wants master)')"

  dirty=$(git status --porcelain)
  if [ -z "$dirty" ]; then
    say "working tree: clean"
  else
    warn "working tree: $(printf '%s\n' "$dirty" | wc -l) changed path(s); the real run stops here"
  fi

  local_master=""
  local_master=$(git rev-parse master 2>/dev/null) || local_master=""
  remote_master=""
  remote_master=$(git ls-remote gh refs/heads/master 2>/dev/null | cut -f1) || remote_master=""
  if [ -n "$remote_master" ]; then
    if [ "$local_master" = "$remote_master" ]; then
      say "master: local ${local_master:-?} == gh/master"
    else
      warn "master: local ${local_master:-?} != gh/master $remote_master"
    fi
  else
    warn "master: git ls-remote gh refs/heads/master failed"
  fi

  remote_tag=""
  remote_tag=$(git ls-remote --tags gh "refs/tags/$tag" 2>/dev/null | cut -f1) || remote_tag=""
  if [ -n "$remote_tag" ]; then
    die "tag $tag already exists on gh"
  fi
  say "tag $tag: absent locally and on gh"

  if [ -n "$gh_slug" ]; then
    if prot=$(protection_tsv "$gh_slug" 2>/dev/null); then
      IFS=$'\t' read -r enforce nchecks ncontexts <<<"$prot"
      nchecks=${nchecks:-0}
      ncontexts=${ncontexts:-0}
      n=$nchecks
      [ "$ncontexts" -gt "$n" ] && n=$ncontexts
      say "protection: enforce_admins=$enforce required_checks=$n"
      [ "$enforce" = true ] || warn "enforce_admins is '$enforce'"
      [ "$n" -ge 1 ] || warn "no required checks"
    else
      warn "protection: gh api repos/$gh_slug/branches/master/protection failed"
    fi
  else
    warn "protection: GitHub slug not derived"
  fi

  step "2/8 cut branch release/$ver from master"
  say "git switch -c release/$ver"
  step "3/8 bump version ${old:-<unknown>} -> $ver"
  say "CHANGELOG.md, CHANGELOG.ru.md: add '## [$ver] - $(date +%F)' under '## [Unreleased]'"
  say "README.md, README.ru.md, docs/en/install.md, docs/ru/install.md, deploy/README.md, server.json: ${old:-<old>} -> $ver"
  say "SECURITY.md: ${old%.*}.x -> ${ver%.*}.x"
  step "4/8 release docs check"
  say "bash scripts/release-docs-check.sh $tag"
  step "5/8 commit and tag"
  say "git commit -m 'release: $ver'; git tag -a $tag -m 'mcprig $ver'"
  step "6/8 gate"
  say "bash scripts/gate.sh"
  step "7/8 publish (unless --no-push)"
  say "push release/$ver and $tag to gh, open the PR into master,"
  say "wait for the required checks, merge, then push master and $tag to origin"
  step "8/8 report"
  say "GitHub release URL and assets (including digests.txt), expected GHCR tags with digests, Gitea 'images' run"
  say "dry-run: nothing changed"
  exit 0
fi

[ -n "$gh_slug" ] || die "no 'gh' remote with owner/repo"
[ -n "$origin_slug" ] || die "no 'origin' remote with owner/repo"
command -v gh >/dev/null 2>&1 || die "gh CLI not found"
[ -n "$old" ] || die "no base version: git describe --tags --abbrev=0 returned nothing"

step "1/8 preflight"
branch=$(git rev-parse --abbrev-ref HEAD)
[ "$branch" = master ] || die "HEAD is on '$branch', want master"
dirty=$(git status --porcelain)
if [ -n "$dirty" ]; then
  printf '%s\n' "$dirty" >&2
  die "working tree is not clean"
fi
local_master=$(git rev-parse master)
remote_master=$(git ls-remote gh refs/heads/master | cut -f1) || die "cannot read master from gh"
[ -n "$remote_master" ] || die "cannot read master from gh"
[ "$local_master" = "$remote_master" ] || die "local master $local_master != gh/master $remote_master; fetch and fast-forward first"
remote_tag=$(git ls-remote --tags gh "refs/tags/$tag" | cut -f1) || die "cannot read tags from gh"
[ -z "$remote_tag" ] || die "tag $tag already exists on gh"
prot=$(protection_tsv "$gh_slug") || die "cannot read branch protection for $gh_slug/master"
IFS=$'\t' read -r enforce nchecks ncontexts <<<"$prot"
nchecks=${nchecks:-0}
ncontexts=${ncontexts:-0}
n=$nchecks
[ "$ncontexts" -gt "$n" ] && n=$ncontexts
[ "$enforce" = true ] || die "enforce_admins is '$enforce' on $gh_slug/master"
[ "$n" -ge 1 ] || die "no required checks on $gh_slug/master"
say "preflight ok: master $local_master, tag $tag free, enforce_admins=true, required checks $n"

step "2/8 cut branch release/$ver"
git switch -c "release/$ver"

step "3/8 bump version $old -> $ver"
today=$(date +%F)
heading="## [$ver] - $today"
add_changelog_section CHANGELOG.md "$heading"
add_changelog_section CHANGELOG.ru.md "$heading"
bump_version_pins . "$old" "$ver"
old_mm=${old%.*}
new_mm=${ver%.*}
old_mm_re=${old_mm//./\\.}
sed -i "s/$old_mm_re\.x/$new_mm.x/g" SECURITY.md

step "4/8 release docs check"
bash scripts/release-docs-check.sh "$tag"

step "5/8 commit and tag"
git add CHANGELOG.md CHANGELOG.ru.md README.md README.ru.md \
  docs/en/install.md docs/ru/install.md deploy/README.md SECURITY.md server.json
git commit -m "release: $ver"
git tag -a "$tag" -m "mcprig $ver"

step "6/8 gate"
if ! bash scripts/gate.sh; then
  die "gate failed on $tag; the tag is local and nothing was pushed. Fix on release/$ver, re-tag (git tag -f $tag), rerun the gate, then finish the push/PR steps by hand"
fi

if [ "$no_push" = 1 ]; then
  say "local steps done; nothing was pushed."
  say "branch: release/$ver  tag: $tag on $(git rev-parse --short HEAD)"
  say "continue with: git push -u gh release/$ver && git push gh $tag"
  exit 0
fi

step "7/8 publish"
git push -u gh "release/$ver"
git push gh "$tag"

body="Release $ver.

- version pins and both changelogs bumped; scripts/release-docs-check.sh $tag passed
- annotated tag $tag on the release commit; bash scripts/gate.sh passed on it

Merge to publish: the tag push starts the GitHub release workflow and the Gitea images workflow."
pr_url=$(gh pr create --base master --head "release/$ver" --title "release: $ver" --body "$body")
pr=${pr_url##*/}
printf '%s' "$pr" | grep -qE '^[0-9]+$' || die "cannot parse PR number from '$pr_url'"
say "PR #$pr: $pr_url"

for _ in $(seq 1 30); do
  if gh pr checks "$pr" --json name --jq 'length' 2>/dev/null | grep -q '^[1-9]'; then
    break
  fi
  sleep 10
done
gh pr checks "$pr" --watch --fail-fast
gh pr merge "$pr" --merge

git fetch gh master
git switch master
git merge --ff-only gh/master
git push origin master
git push origin "$tag"

step "8/8 report"
report_release() {
  local out
  for _ in $(seq 1 30); do
    if out=$(gh release view "$tag" --json url,assets --jq '.url, (.assets[].name)' 2>/dev/null); then
      say "GitHub release:"
      printf '%s\n' "$out" | sed 's/^/  /'
      return 0
    fi
    sleep 30
  done
  warn "GitHub release $tag not visible after 15 minutes"
  return 0
}

image_digest() { # $1 = image:tag; echoes sha256:... or nothing
  local ref=$1 out
  command -v docker >/dev/null 2>&1 || return 0
  out=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}' 2>/dev/null) || out=""
  out=$(printf '%s' "$out" | tr -d '[:space:]')
  if printf '%s' "$out" | grep -qE '^sha256:[0-9a-f]{64}$'; then
    printf '%s\n' "$out"
    return 0
  fi
  out=$(docker manifest inspect --verbose "$ref" 2>/dev/null) || out=""
  if [[ "$out" =~ \"digest\"[[:space:]]*:[[:space:]]*\"(sha256:[0-9a-f]{64})\" ]]; then
    printf '%s\n' "${BASH_REMATCH[1]}"
  fi
  return 0
}

report_images() {
  local image="ghcr.io/$gh_slug" t digest
  if ! command -v docker >/dev/null 2>&1; then
    warn "docker not installed; image report skipped"
    return 0
  fi
  for t in "$ver-slim" "$ver-full" "$ver" latest latest-full; do
    if docker manifest inspect "$image:$t" >/dev/null 2>&1; then
      digest=$(image_digest "$image:$t")
      if [ -n "$digest" ]; then
        say "$image:$t ok ($image@$digest)"
      else
        say "$image:$t ok (digest unavailable)"
      fi
    else
      say "$image:$t not visible yet"
    fi
  done
  return 0
}

report_gitea() {
  if ! command -v tea >/dev/null 2>&1; then
    warn "tea not installed; the Gitea 'images' run was not checked"
    return 0
  fi
  say "Gitea runs (best effort), workflow: images"
  timeout 30 tea actions runs list -r "$origin_slug" --limit 5 2>&1 | sed 's/^/  /' ||
    warn "tea actions runs list failed"
  return 0
}

report_release || true
report_images || true
report_gitea || true
say "release $tag published"
