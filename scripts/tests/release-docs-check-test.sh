#!/usr/bin/env bash
# release-docs-check-test.sh — регрессия release-docs-check: синтетика
# v0.9.5 проходит, а без строки Keep a Changelog 1.1.0, SemVer или с устаревшим
# пином deploy/README.md скрипт падает. Сети не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
script="$PWD/scripts/release-docs-check.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

mkdir -p "$tmp/scripts" "$tmp/docs/en" "$tmp/docs/ru" "$tmp/deploy"
cp "$script" "$tmp/scripts/release-docs-check.sh"

cat >"$tmp/.goreleaser.yaml" <<'EOF'
project_name: mcprig
archives:
  - id: default
    name_template: "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}"
EOF

cat >"$tmp/README.md" <<'EOF'
curl -LO https://github.com/akrhin/mcprig/releases/download/v0.9.5/mcprig_0.9.5_linux_amd64.tar.gz
EOF
cp "$tmp/README.md" "$tmp/README.ru.md"

cat >"$tmp/docs/en/install.md" <<'EOF'
docker pull ghcr.io/akrhin/mcprig:0.9.5-slim
docker pull ghcr.io/akrhin/mcprig:0.9.5-full
docker build --build-arg VERSION=0.9.5 -t mcprig:slim .
EOF
cp "$tmp/docs/en/install.md" "$tmp/docs/ru/install.md"

cat >"$tmp/deploy/README.md" <<'EOF'
# ghcr.io/akrhin/mcprig:0.9.5-slim, :0.9.5-full
docker pull ghcr.io/akrhin/mcprig:0.9.5-slim
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig:0.9.5-slim \
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig:0.9.5-full docker compose up -d
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig@sha256:<digest> docker compose up -d
EOF

cat >"$tmp/server.json" <<'EOF'
{
  "version": "0.9.5",
  "packages": [
    {
      "identifier": "ghcr.io/akrhin/mcprig:0.9.5"
    }
  ]
}
EOF

printf 'Supported versions: 0.9.x.\n' >"$tmp/SECURITY.md"

cat >"$tmp/CHANGELOG.md" <<'EOF'
# Changelog

Format: Keep a Changelog 1.1.0, SemVer — https://keepachangelog.com/en/1.1.0/.

## [Unreleased]
EOF
cp "$tmp/CHANGELOG.md" "$tmp/CHANGELOG.ru.md"

run() { bash "$tmp/scripts/release-docs-check.sh" v0.9.5; }

if ! run >"$tmp/ok.log" 2>&1; then
  cat "$tmp/ok.log" >&2
  fail "baseline: release-docs-check failed"
fi

expect_fail() { # $1 = what broke, $2 = expected FAIL substring
  if run >"$tmp/out.log" 2>&1; then
    cat "$tmp/out.log" >&2
    fail "$1: expected release-docs-check to fail"
  fi
  grep -qF "$2" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$1: FAIL output does not mention '$2'"
  }
}

cp "$tmp/deploy/README.md" "$tmp/deploy/README.md.ok"
sed -i 's/mcprig:0\.9\.5-slim/mcprig:0.9.4-slim/g; s/mcprig:0\.9\.5-full/mcprig:0.9.4-full/g' \
  "$tmp/deploy/README.md"
expect_fail "stale deploy/README pin" "stale image pin in deploy/README: 0.9.4"
cp "$tmp/deploy/README.md.ok" "$tmp/deploy/README.md"

sed -i 's/mcprig:0\.9\.5-slim/mcprig:latest/' "$tmp/deploy/README.md"
expect_fail "missing deploy/README pin" "pin deploy/README.md: missing"
cp "$tmp/deploy/README.md.ok" "$tmp/deploy/README.md"

cp "$tmp/CHANGELOG.md" "$tmp/CHANGELOG.md.ok"
grep -v 'Keep a Changelog 1.1.0, SemVer' "$tmp/CHANGELOG.md.ok" >"$tmp/CHANGELOG.md"
expect_fail "missing changelog header" "changelog format CHANGELOG.md: no 'Keep a Changelog 1.1.0, SemVer'"
mv "$tmp/CHANGELOG.md.ok" "$tmp/CHANGELOG.md"

cp "$tmp/CHANGELOG.ru.md" "$tmp/CHANGELOG.ru.md.ok"
sed -i 's/Keep a Changelog 1\.1\.0, SemVer/Keep a Changelog 1.0.0, SemVer/' "$tmp/CHANGELOG.ru.md"
expect_fail "wrong Keep a Changelog pin" "stale Keep a Changelog pin in CHANGELOG.ru.md: 1.0.0"
mv "$tmp/CHANGELOG.ru.md.ok" "$tmp/CHANGELOG.ru.md"

echo "release-docs-check test: PASS"
