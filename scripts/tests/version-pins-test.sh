#!/usr/bin/env bash
# version-pins-test.sh — регрессия bump_version_pins: пины поднимаются,
# историческая проза install.md остаётся как была. Сети не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
source scripts/lib/version-pins.sh

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/docs/en" "$tmp/docs/ru" "$tmp/deploy"

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

cat >"$tmp/README.md" <<'EOF'
curl -LO https://github.com/akrhin/mcprig/releases/download/v0.9.4/mcprig_0.9.4_linux_amd64.tar.gz
tar -xzf mcprig_0.9.4_linux_amd64.tar.gz
EOF
cp "$tmp/README.md" "$tmp/README.ru.md"

cat >"$tmp/docs/en/install.md" <<'EOF'
`mcprig_0.9.4_<os>_<arch>.tar.gz`. Version 0.7.0 shipped as two builds
docker pull ghcr.io/akrhin/mcprig:0.9.4-slim    # pinned release
docker pull ghcr.io/akrhin/mcprig:0.9.4-full
pair (`0.9.4-slim`, `0.9.4-full` are the pair of the current release).
docker build --build-arg VERSION=0.9.4 -t mcprig:slim .
the leading `v` — `0.9.4`, not `v0.9.4`; a value that starts
A registry written before 0.9.4 has no `resume`/`lastState` fields: they read as
`resume: false` and `lastState: ""`, which keeps the 0.9.4 behaviour — only
EOF

cat >"$tmp/docs/ru/install.md" <<'EOF'
`mcprig_0.9.4_<os>_<arch>.tar.gz`. Версия 0.7.0 выходила двумя сборками
docker pull ghcr.io/akrhin/mcprig:0.9.4-slim    # закреплённый релиз
docker pull ghcr.io/akrhin/mcprig:0.9.4-full
(`0.9.4-slim`, `0.9.4-full` — пара текущего релиза).
docker build --build-arg VERSION=0.9.4 -t mcprig:slim .
docker build --build-arg VERSION=0.9.4 --target full -t mcprig:full .
`VERSION` — версия **без** ведущего `v`: `0.9.4`, а не `v0.9.4`; значение с `v` отвергается.
У реестра, записанного до 0.9.4, полей `resume`/`lastState` нет: они читаются
как `resume: false` и `lastState: ""`, и это сохраняет поведение 0.9.4 — решает
EOF

cat >"$tmp/deploy/README.md" <<'EOF'
ghcr.io/akrhin/mcprig:0.9.4-slim, :0.9.4-full
MCPRIG_IMAGE=ghcr.io/akrhin/mcprig:0.9.4-slim
MCPRIG_IMAGE_FULL=ghcr.io/akrhin/mcprig:0.9.4-full
EOF

cat >"$tmp/deploy/docker-compose.yml" <<'EOF'
services:
  demo:
    image: ${MCPRIG_IMAGE:-ghcr.io/akrhin/mcprig:0.9.4}
  ops:
    image: ${MCPRIG_IMAGE_FULL:-ghcr.io/akrhin/mcprig:0.9.4-full}
EOF

cat >"$tmp/server.json" <<'EOF'
{
  "version": "0.9.4",
  "packages": [
    {
      "identifier": "ghcr.io/akrhin/mcprig:0.9.4"
    }
  ]
}
EOF

bump_version_pins "$tmp" 0.9.4 0.9.5

# 1. README: ссылка на релиз и имя архива подняты.
for f in "$tmp/README.md" "$tmp/README.ru.md"; do
  grep -q 'v0.9.5/mcprig_0.9.5_linux_amd64' "$f" || fail "$f: release link not bumped"
done

# 2. install EN/RU: docker-теги обеих сборок, VERSION и версия без ведущего v.
for f in "$tmp/docs/en/install.md" "$tmp/docs/ru/install.md"; do
  grep -q 'mcprig:0.9.5-slim' "$f" || fail "$f: no mcprig:0.9.5-slim"
  grep -q 'mcprig:0.9.5-full' "$f" || fail "$f: no mcprig:0.9.5-full"
  grep -q 'VERSION=0.9.5' "$f" || fail "$f: no VERSION=0.9.5"
done
# shellcheck disable=SC2016 # бэктики — литералы Markdown, не подстановка
grep -q '`0.9.5`, not `v0.9.5`' "$tmp/docs/en/install.md" || fail "install EN: version-without-v phrase not bumped"
# shellcheck disable=SC2016 # бэктики — литералы Markdown, не подстановка
grep -q '`0.9.5`, а не `v0.9.5`' "$tmp/docs/ru/install.md" || fail "install RU: version-without-v phrase not bumped"

# 2b. deploy/README: образы обеих сборок подняты.
grep -q 'mcprig:0.9.5-slim' "$tmp/deploy/README.md" || fail "deploy/README.md: no mcprig:0.9.5-slim"
grep -q 'mcprig:0.9.5-full' "$tmp/deploy/README.md" || fail "deploy/README.md: no mcprig:0.9.5-full"
if grep -q '0.9.4' "$tmp/deploy/README.md"; then fail "deploy/README.md: stale 0.9.4 left"; fi

# 2c. deploy/docker-compose.yml: дефолтные образы обеих сборок подняты.
grep -q 'mcprig:0.9.5}' "$tmp/deploy/docker-compose.yml" || fail "docker-compose.yml: no mcprig:0.9.5 default"
grep -q 'mcprig:0.9.5-full}' "$tmp/deploy/docker-compose.yml" || fail "docker-compose.yml: no mcprig:0.9.5-full default"
if grep -q '0.9.4' "$tmp/deploy/docker-compose.yml"; then fail "docker-compose.yml: stale 0.9.4 left"; fi

# 3. server.json: оба пина подняты, старой версии нет нигде.
grep -q '"version": "0.9.5"' "$tmp/server.json" || fail "server.json: version not bumped"
grep -q 'ghcr.io/akrhin/mcprig:0.9.5' "$tmp/server.json" || fail "server.json: image identifier not bumped"
if grep -q '0.9.4' "$tmp/server.json"; then fail "server.json: stale 0.9.4 left"; fi

# 4. Историческая проза не изменилась и не получила 0.9.5.
grep -q 'before 0.9.4 has no' "$tmp/docs/en/install.md" || fail "install EN: historical prose changed"
grep -q 'keeps the 0.9.4 behaviour' "$tmp/docs/en/install.md" || fail "install EN: historical prose changed"
grep -q 'до 0.9.4' "$tmp/docs/ru/install.md" || fail "install RU: historical prose changed"
grep -q 'поведение 0.9.4' "$tmp/docs/ru/install.md" || fail "install RU: historical prose changed"
if grep -E 'before 0\.9\.4|keeps the 0\.9\.4|до 0\.9\.4|поведение 0\.9\.4' \
  "$tmp/docs/en/install.md" "$tmp/docs/ru/install.md" | grep -q '0\.9\.5'; then
  fail "historical prose picked up 0.9.5"
fi

# 5. В install EN/RU не осталось ни одного старого пина.
for f in "$tmp/docs/en/install.md" "$tmp/docs/ru/install.md"; do
  # shellcheck disable=SC2016 # бэктики — литералы Markdown, не подстановка
  if grep -qE 'mcprig:0\.9\.4|VERSION=0\.9\.4|mcprig_0\.9\.4_|0\.9\.4-(slim|full)|`0\.9\.4`|`v0\.9\.4`' "$f"; then
    fail "$f: stale 0.9.4 pin left"
  fi
done

echo "version-pins test: PASS"
