#!/usr/bin/env bash
# shellcheck disable=SC2013 # значения — версии и имена без пробелов, разбиение по словам намеренное
# release-docs-check.sh — предтеговый чеклист документации: пины версии
# (README, install, deploy/README, server.json), шапка CHANGELOG, имена архивов
# из .goreleaser.yaml. Не заменяет docs-check.sh.
#
#   bash scripts/release-docs-check.sh                  # версия из тега на HEAD
#   bash scripts/release-docs-check.sh v0.9.5
#
# exit 0 — всё сошлось; 1 — есть FAIL; 2 — нет тега или кривой аргумент.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

say() { printf '%s\n' "$*"; }
ok() { say "ok   $*"; }
bad() { say "FAIL $*"; fail=1; }
fail=0

# 0. Версия: тег без v.
tag=${1:-}
if [ -z "$tag" ]; then
  tag=$(git describe --tags --exact-match 2>/dev/null) || {
    say "FAIL HEAD is not on a tag: pass one, e.g. bash scripts/release-docs-check.sh v0.9.5"
    exit 2
  }
fi
tagver=${tag#v}
if ! printf '%s' "$tagver" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+$'; then
  say "FAIL bad tag '$tag': want vX.Y.Z"
  exit 2
fi
mm=${tagver%.*}
say "release docs check: tag=$tag version=$tagver"

# 1. Пины версии в README.
for f in README.md README.ru.md; do
  if [ ! -f "$f" ]; then
    bad "pin $f: file missing"
  elif grep -qF "releases/download/v$tagver/mcprig_${tagver}_" "$f"; then
    ok "pin $f"
  else
    bad "pin $f: no releases/download/v$tagver/mcprig_${tagver}_"
  fi
done
for v in $(grep -hoE 'releases/download/v[0-9]+\.[0-9]+\.[0-9]+' README.md README.ru.md 2>/dev/null |
  sed -E 's#.*/v##' | sort -u); do
  [ "$v" = "$tagver" ] || bad "stale release pin in README: v$v (want v$tagver)"
done

# 2. Пины версии в install: обе Docker-сборки и VERSION для build-arg.
for f in docs/en/install.md docs/ru/install.md; do
  if [ ! -f "$f" ]; then
    bad "pin $f: file missing"
    continue
  fi
  miss=""
  grep -qF "mcprig:$tagver-slim" "$f" || miss="$miss mcprig:$tagver-slim"
  grep -qF "mcprig:$tagver-full" "$f" || miss="$miss mcprig:$tagver-full"
  grep -qF "VERSION=$tagver" "$f" || miss="$miss VERSION=$tagver"
  if [ -z "$miss" ]; then ok "pin $f"; else bad "pin $f: missing$miss"; fi
done
for v in $(grep -hoE 'mcprig:[0-9]+\.[0-9]+\.[0-9]+-' docs/en/install.md docs/ru/install.md 2>/dev/null |
  sed -E 's/^mcprig://; s/-$//' | sort -u); do
  [ "$v" = "$tagver" ] || bad "stale image pin in install: $v (want $tagver)"
done

# 2b. Пины версии в deploy/README.md: обе Docker-сборки.
f=deploy/README.md
if [ ! -f "$f" ]; then
  bad "pin $f: file missing"
else
  miss=""
  grep -qF "mcprig:$tagver-slim" "$f" || miss="$miss mcprig:$tagver-slim"
  grep -qF "mcprig:$tagver-full" "$f" || miss="$miss mcprig:$tagver-full"
  if [ -z "$miss" ]; then ok "pin $f"; else bad "pin $f: missing$miss"; fi
  for v in $(grep -hoE 'mcprig:[0-9]+\.[0-9]+\.[0-9]+-' "$f" 2>/dev/null |
    sed -E 's/^mcprig://; s/-$//' | sort -u); do
    [ "$v" = "$tagver" ] || bad "stale image pin in deploy/README: $v (want $tagver)"
  done
fi

# 3. Пины версии в server.json: версия пакета и тег образа.
if [ ! -f server.json ]; then
  bad "pin server.json: file missing"
else
  miss=""
  grep -qF "\"version\": \"$tagver\"" server.json || miss="$miss version=$tagver"
  grep -qF "\"identifier\": \"ghcr.io/akrhin/mcprig:$tagver\"" server.json || miss="$miss identifier=ghcr.io/akrhin/mcprig:$tagver"
  if [ -z "$miss" ]; then ok "pin server.json"; else bad "pin server.json: missing$miss"; fi
  for v in $(grep -hoE '"version": "[0-9]+\.[0-9]+\.[0-9]+"' server.json 2>/dev/null |
    sed -E 's/.*: "//; s/"$//' | sort -u); do
    [ "$v" = "$tagver" ] || bad "stale version pin in server.json: $v (want $tagver)"
  done
fi

# 4. SECURITY.md: поддерживаемая ветка = major.minor текущей версии.
if [ ! -f SECURITY.md ]; then
  bad "SECURITY supported version: file missing"
else
  if grep -qF "$mm.x" SECURITY.md; then
    ok "SECURITY supported version $mm.x"
  else
    bad "SECURITY supported version: no $mm.x"
  fi
  for v in $(grep -hoE '[0-9]+\.[0-9]+\.x' SECURITY.md 2>/dev/null | sed 's/\.x$//' | sort -u); do
    [ "$v" = "$mm" ] || bad "stale supported version in SECURITY: $v.x (want $mm.x)"
  done
fi

# 4c. CHANGELOG: декларация Keep a Changelog 1.1.0 и SemVer в шапке (EN+RU).
for f in CHANGELOG.md CHANGELOG.ru.md; do
  if [ ! -f "$f" ]; then
    bad "changelog format $f: file missing"
    continue
  fi
  if grep -qF 'Keep a Changelog 1.1.0, SemVer' "$f"; then
    ok "changelog format $f"
  else
    bad "changelog format $f: no 'Keep a Changelog 1.1.0, SemVer'"
  fi
  for v in $(grep -hoE 'Keep a Changelog [0-9]+\.[0-9]+\.[0-9]+' "$f" 2>/dev/null |
    sed -E 's/^Keep a Changelog //' | sort -u); do
    [ "$v" = "1.1.0" ] || bad "stale Keep a Changelog pin in $f: $v (want 1.1.0)"
  done
done

# 5. Имена архивов в доках == name_template из .goreleaser.yaml.
tmpl=$(awk '
  /^archives:[[:space:]]*$/ { in_arch = 1; next }
  in_arch && /^[^[:space:]#]/ { exit }
  in_arch && /^[[:space:]]+name_template:/ {
    sub(/^[[:space:]]+name_template:[[:space:]]*/, "")
    print
    exit
  }
' .goreleaser.yaml 2>/dev/null)
tmpl=${tmpl%\"}; tmpl=${tmpl#\"}
tmpl=${tmpl%\'}; tmpl=${tmpl#\'}

proj=$(grep -E '^project_name:' .goreleaser.yaml 2>/dev/null | head -1 |
  sed -E "s/^project_name:[[:space:]]*//; s/[[:space:]]*#.*//; s/^[\"']//; s/[\"']$//")
if [ -z "$proj" ]; then
  url=$(git remote get-url origin 2>/dev/null || true)
  [ -n "$url" ] && proj=$(printf '%s' "$url" | sed -E 's/[?#].*$//; s#/+$##; s#.*[/:]##; s/\.git$//')
fi
if [ -z "$proj" ]; then
  common=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null || true)
  [ -n "$common" ] && proj=$(basename "$(dirname "$common")")
fi
if [ -z "$proj" ]; then
  proj=$(basename "$(git rev-parse --show-toplevel 2>/dev/null || pwd)")
fi

want="${proj}_${tagver}_linux_amd64"
if [ -z "$tmpl" ]; then
  bad "archives name_template not found in .goreleaser.yaml"
elif printf '%s' "$tmpl" | grep -q '{{'; then
  sample=$(printf '%s' "$tmpl" |
    sed -E "s/\{\{[[:space:]]*\.ProjectName[[:space:]]*\}\}/$proj/g; s/\{\{[[:space:]]*\.Version[[:space:]]*\}\}/$tagver/g; s/\{\{[[:space:]]*\.Os[[:space:]]*\}\}/linux/g; s/\{\{[[:space:]]*\.Arch[[:space:]]*\}\}/amd64/g")
  if printf '%s' "$sample" | grep -q '{{'; then
    bad "archives name_template has unknown placeholders: $tmpl"
  elif [ "$sample" = "$want" ]; then
    ok "archive name: $want.tar.gz"
  else
    bad "archive name expands to '$sample', want '$want'"
  fi
else
  bad "archives name_template is not a Go template: $tmpl"
fi

# Токены имён архивов в доках обязаны начинаться с <proj>_<tagver>_.
# release-*.md описывает конкретный прошлый релиз: его архивы — история, не пины.
files=()
while IFS= read -r f; do files+=("$f"); done < <(
  find README.md README.ru.md docs/en docs/ru -name '*.md' -not -path 'docs/history/*' -not -name 'release-*.md' 2>/dev/null
)
prore=$(printf '%s' "$proj" | sed 's/[][\\.^$*+?(){}|]/\\&/g')
wrong=""
if [ "${#files[@]}" -gt 0 ]; then
  wrong=$(grep -HnoE "${prore}[_-][0-9]+\.[0-9]+\.[0-9]+[_-][A-Za-z0-9_]+" "${files[@]}" 2>/dev/null |
    grep -vE ":${prore}_${tagver//./\\.}_" | grep -v '^$')
fi
if [ -z "$wrong" ]; then
  ok "archive tokens in docs match ${proj}_${tagver}_"
else
  bad "archive tokens in docs do not match ${proj}_${tagver}_:"
  printf '%s\n' "$wrong" | head -20 | sed 's/^/  /'
fi

if [ "$fail" -ne 0 ]; then
  say "release docs check failed"
  exit 1
fi
say "release docs check passed"
