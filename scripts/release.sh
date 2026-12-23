#!/usr/bin/env bash
# release.sh — весь релиз mcprig одной командой, в порядке, которым выпущен 0.9.3.
#
#   scripts/release.sh X.Y.Z [--dry-run] [--no-push]
#
# --dry-run  read-only: печатает план и предполётные проверки, ничего не меняет
#            и не падает на грязном дереве (только предупреждает).
# --no-push  выполняет локальные шаги до ворот включительно и останавливается.
#
# Порядок: preflight → ветка release/X.Y.Z → подъём версии → release-scope-check →
# release-docs-check → коммит и аннотированный тег vX.Y.Z (до ворот: TestDocsVersionPins читает
# git describe --tags --abbrev=0) → ворота → пуш ветки в GitHub → PR в защищённый master →
# ожидание проверок и мерж → пуш тега в GitHub (запускает release workflow) → master и тег
# в Gitea → отчёт. Тег до мержа остаётся только локальным.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
# shellcheck source=scripts/lib/version-pins.sh
# shellcheck disable=SC1091 # путь от корня репозитория: выше cd "$(dirname "$0")/.."
source scripts/lib/version-pins.sh
# shellcheck source=scripts/lib/release-digests.sh
# shellcheck disable=SC1091 # путь от корня репозитория: выше cd "$(dirname "$0")/.."
source scripts/lib/release-digests.sh
# shellcheck source=scripts/lib/release-changelog.sh
# shellcheck disable=SC1091 # путь от корня репозитория: выше cd "$(dirname "$0")/.."
source scripts/lib/release-changelog.sh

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

# owner/repo из remote: scp-подобный git@host:owner/repo, https://, ssh:// с портом.
slug_from_remote() {
  local url repo parent
  url=$(git remote get-url "$1" 2>/dev/null) || return 1
  url=${url%.git}
  case "$url" in
    *://*) ;;
    *:*) url=${url#*:} ;;
  esac
  case "$url" in
    */*) ;;
    *) return 1 ;;
  esac
  repo=${url##*/}
  parent=${url%/*}
  [ -n "$repo" ] && [ -n "$parent" ] || return 1
  printf '%s/%s\n' "${parent##*/}" "$repo"
}

# enforce_admins + число обязательных проверок master, одной строкой @tsv.
protection_tsv() {
  gh api -H 'Accept: application/vnd.github+json' \
    "repos/$1/branches/master/protection" \
    --jq '[(.enforce_admins.enabled // false), ((.required_status_checks.checks // []) | length), ((.required_status_checks.contexts // []) | length)] | @tsv'
}

# environment release: число required reviewers, can_admins_bypass,
# custom_branch_policies — одной строкой @tsv.
environment_tsv() {
  gh api -H 'Accept: application/vnd.github+json' \
    "repos/$1/environments/release" \
    --jq '[((.protection_rules // []) | map(select(.type == "required_reviewers") | (.reviewers // []) | length) | add // 0), (.can_admins_bypass // false), (.deployment_branch_policy.custom_branch_policies // false)] | @tsv'
}

# deployment branch policies environment release: строки "type<TAB>name".
environment_policies() {
  gh api -H 'Accept: application/vnd.github+json' --paginate \
    "repos/$1/environments/release/deployment-branch-policies" \
    --jq '.branch_policies[]? | [.type, .name] | @tsv'
}

# Имя активного tag ruleset, покрывающего refs/tags/v* и правила
# creation+update+deletion; rc=1, если нет.
release_tags_ruleset() {
  local slug=$1 id name target enforcement includes rules detail
  while IFS=$'\t' read -r id name target enforcement; do
    [ -n "$id" ] || continue
    [ "$target" = tag ] || continue
    [ "$enforcement" = active ] || continue
    detail=$(gh api -H 'Accept: application/vnd.github+json' \
      "repos/$slug/rulesets/$id" \
      --jq '[([.conditions.ref_name.include[]?] | join(",")), ([.rules[]?.type] | join(","))] | @tsv' 2>/dev/null) || continue
    IFS=$'\t' read -r includes rules <<<"$detail"
    case ",$includes," in
      *",refs/tags/v*,"*) ;;
      *) continue ;;
    esac
    case ",$rules," in *",creation,"*) ;; *) continue ;; esac
    case ",$rules," in *",update,"*) ;; *) continue ;; esac
    case ",$rules," in *",deletion,"*) ;; *) continue ;; esac
    printf '%s\n' "$name"; return 0
  done < <(gh api -H 'Accept: application/vnd.github+json' "repos/$slug/rulesets" \
    --jq '.[] | [.id, .name, .target, .enforcement] | @tsv' 2>/dev/null)
  return 1
}

# Release-gate в GitHub: environment release (обязательный ревьюер, запрет
# обхода админами, политика master + тег v*) и активный tag ruleset для v*.
# strict=1 — первая ошибка валит запуск (die), strict=0 — только WARN (dry-run).
check_release_gate() {
  local slug=$1 strict=$2 problem env_line nreviewers bypass custom
  local policies ptype pname master_pol=0 vtag_pol=0 ruleset=""
  if [ "$strict" = 1 ]; then problem=die; else problem=warn; fi

  if env_line=$(environment_tsv "$slug" 2>/dev/null); then
    IFS=$'\t' read -r nreviewers bypass custom <<<"$env_line"
    nreviewers=${nreviewers:-0}
    say "environment: reviewers=$nreviewers can_admins_bypass=$bypass custom_branch_policies=$custom"
    [ "$nreviewers" -ge 1 ] ||
      "$problem" "environment 'release' in $slug has no required reviewers; add akrhin in Settings > Environments > release > Required reviewers"
    [ "$bypass" = false ] ||
      "$problem" "environment 'release' in $slug allows admins to bypass protection (can_admins_bypass=$bypass); uncheck 'Allow administrators to bypass configured protection rules' in Settings > Environments > release"
    [ "$custom" = true ] ||
      "$problem" "environment 'release' in $slug has custom_branch_policies=$custom; enable 'Selected branches and tags' so only branch master and tag v* can deploy"
  else
    "$problem" "environment 'release' not found in $slug (gh api repos/$slug/environments/release failed); create it in Settings > Environments with required reviewer akrhin and deployment policies branch master + tag v*"
    return 0
  fi

  if policies=$(environment_policies "$slug" 2>/dev/null); then
    while IFS=$'\t' read -r ptype pname; do
      if [ "$ptype" = branch ] && [ "$pname" = master ]; then master_pol=1; fi
      if [ "$ptype" = tag ] && [ "$pname" = 'v*' ]; then vtag_pol=1; fi
    done <<<"$policies"
    [ "$master_pol" = 1 ] ||
      "$problem" "environment 'release' in $slug: deployment branch policy is missing branch 'master'; add it in Settings > Environments > release > Deployment branches and tags"
    [ "$vtag_pol" = 1 ] ||
      "$problem" "environment 'release' in $slug: deployment branch policy is missing tag 'v*'; add it in Settings > Environments > release > Deployment branches and tags"
  else
    "$problem" "cannot read deployment branch policies of environment 'release' in $slug (gh api repos/$slug/environments/release/deployment-branch-policies failed)"
  fi

  if ruleset=$(release_tags_ruleset "$slug" 2>/dev/null) && [ -n "$ruleset" ]; then
    say "tag ruleset: '$ruleset' active for refs/tags/v*"
  else
    "$problem" "no active tag ruleset for refs/tags/v* in $slug covering creation, update and deletion (missing rules?); enable 'protect release tags' with creation, update, deletion so release tags cannot be moved or deleted"
  fi
  return 0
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
    check_release_gate "$gh_slug" 0
  else
    warn "protection: GitHub slug not derived"
    warn "release gate: GitHub slug not derived"
  fi

  step "2/8 cut branch release/$ver from master"
  say "git switch -c release/$ver"
  step "3/8 bump version ${old:-<unknown>} -> $ver"
  say "CHANGELOG.md, CHANGELOG.ru.md: add '## [$ver] - $(date +%F)' under '## [Unreleased]', update [Unreleased] -> compare/v$ver...HEAD and add [$ver] -> compare/v${old:-<unknown>}...v$ver"
  say "README.md, README.ru.md, docs/en/install.md, docs/ru/install.md, deploy/README.md, deploy/docker-compose.yml, server.json: ${old:-<old>} -> $ver"
  say "SECURITY.md: ${old%.*}.x -> ${ver%.*}.x"
  step "4/8 release scope and docs check"
  say "bash scripts/release-scope-check.sh --prev-tag v${old:-<unknown>} $tag"
  say "  validates the generated [$ver] section against v${old:-<unknown>} (bump, categories, scope) before commit/tag"
  say "bash scripts/release-docs-check.sh $tag"
  step "5/8 commit and tag"
  say "git commit -m 'release: $ver'; git tag -a $tag -m 'mcprig $ver'"
  step "6/8 gate"
  say "bash scripts/gate.sh"
  step "7/8 publish (unless --no-push)"
  say "push release/$ver to gh without the tag, open the PR into master,"
  say "wait for the required checks and merge; only then push $tag to gh,"
  say "and mirror master and $tag to origin"
  say "on failure before merge the tag stays local; after merge a failed tag push is retried by hand"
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
check_release_gate "$gh_slug" 1
say "preflight ok: master $local_master, tag $tag free, enforce_admins=true, required checks $n, release gate ok"

step "2/8 cut branch release/$ver"
git switch -c "release/$ver"

step "3/8 bump version $old -> $ver"
today=$(date +%F)
add_changelog_section CHANGELOG.md "$ver" "$old" "$today"
add_changelog_section CHANGELOG.ru.md "$ver" "$old" "$today"
bump_version_pins . "$old" "$ver"
old_mm=${old%.*}
new_mm=${ver%.*}
old_mm_re=${old_mm//./\\.}
sed -i "s/$old_mm_re\.x/$new_mm.x/g" SECURITY.md

step "4/8 release scope and docs check"
if ! bash scripts/release-scope-check.sh --prev-tag "v$old" "$tag"; then
  die "release scope check failed for $tag against v$old; release stopped before commit/tag"
fi
bash scripts/release-docs-check.sh "$tag"

step "5/8 commit and tag"
git add CHANGELOG.md CHANGELOG.ru.md README.md README.ru.md \
  docs/en/install.md docs/ru/install.md deploy/README.md deploy/docker-compose.yml SECURITY.md server.json
git commit -m "release: $ver"
git tag -a "$tag" -m "mcprig $ver"

step "6/8 gate"
if ! bash scripts/gate.sh; then
  die "gate failed on $tag; the tag is local and nothing was pushed. Fix on release/$ver, re-tag (git tag -f $tag), rerun the gate, then finish the push/PR steps by hand"
fi

if [ "$no_push" = 1 ]; then
  say "local steps done; nothing was pushed."
  say "branch: release/$ver  tag: $tag on $(git rev-parse --short HEAD)"
  say "continue with: git push -u gh release/$ver; open and merge the PR into master; then git push gh $tag && git push origin master && git push origin $tag"
  exit 0
fi

step "7/8 publish"
# Тег остаётся локальным до мержа PR: его пуш запускает release workflow,
# поэтому до мержа не должен уйти в GitHub.
git push -u gh "release/$ver"

body="Release $ver.

- version pins and both changelogs bumped; scripts/release-docs-check.sh $tag passed
- annotated tag $tag on the release commit; bash scripts/gate.sh passed on it

The tag is local until this pull request is merged. After the merge $tag is pushed to GitHub and starts the GitHub release workflow and the Gitea images workflow."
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
git merge-base --is-ancestor "$tag^{commit}" HEAD ||
  die "tag $tag is not in merged gh/master; tag stays local. Fix the merge and push it by hand only when the release commit is in master"
git push gh "$tag"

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
