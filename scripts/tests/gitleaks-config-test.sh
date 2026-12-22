#!/usr/bin/env bash
# gitleaks-config-test.sh — allowlist в .gitleaks.toml скрывает только
# разрешённые заглушки: условие AND (путь и значение), суженные regex,
# исторические заглушки phase-7 — только в своём коммите.
set -euo pipefail
cd "$(dirname "$0")/../.."
ROOT=$PWD

GL=${GITLEAKS:-}
if [ -z "$GL" ]; then GL=$(command -v gitleaks 2>/dev/null || true); fi
if [ -z "$GL" ] && [ -x "$ROOT/.tmp/ci-tools/gitleaks" ]; then GL=$ROOT/.tmp/ci-tools/gitleaks; fi
if [ -z "$GL" ] && [ -x "$HOME/go/bin/gitleaks" ]; then GL=$HOME/go/bin/gitleaks; fi
if [ -z "$GL" ]; then
  echo "SKIP gitleaks не установлен"
  exit 0
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

write_file() { # $1 = dir, $2 = relpath, $3 = secret
  mkdir -p "$(dirname "$1/$2")"
  printf 'package probe\n\nconst secret = "%s"\n' "$3" >"$1/$2"
}

commit_repo() { # $1 = dir
  git -C "$1" init -q
  git -C "$1" add .
  git -C "$1" -c user.email=test@example.invalid -c user.name=test commit -qm init
}

count_findings() { # $1 = report path
  python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1]))))' "$1"
}

scan_count() { # $1 = repo dir, $2 = report path
  "$GL" git --no-banner --redact --config "$ROOT/.gitleaks.toml" \
    --report-format json --report-path "$2" "$1" >/dev/null 2>&1 || true
  count_findings "$2"
}

# 1. Разрешённые заглушки в разрешённых файлах скрыты.
r="$work/allowed"
write_file "$r" internal/mcpserver/gatelist_test.go sk-live-0123456789
write_file "$r" internal/mcpserver/trace_test.go sk-live-0123456789abcdef
write_file "$r" cmd/mcprig/doctor_test.go 0123456789abcdef
commit_repo "$r"
n=$(scan_count "$r" "$work/allowed.json")
[ "$n" -eq 0 ] || fail "разрешённые заглушки не скрыты (findings=$n)"

# 2. Другой ключ в разрешённом файле ловится: одного пути мало (AND).
r="$work/otherkey"
write_file "$r" internal/mcpserver/gatelist_test.go sk-live-9f8e7d6c5b4a3210
commit_repo "$r"
n=$(scan_count "$r" "$work/otherkey.json")
[ "$n" -eq 1 ] || fail "другой ключ в разрешённом пути не пойман (findings=$n)"

# 2b. Другой ключ в doctor_test тоже ловится.
r="$work/otherdoctor"
write_file "$r" cmd/mcprig/doctor_test.go sk-live-9f8e7d6c5b4a3210
commit_repo "$r"
n=$(scan_count "$r" "$work/otherdoctor.json")
[ "$n" -eq 1 ] || fail "другой ключ в doctor_test не пойман (findings=$n)"

# 3. Та же строка в другом файле ловится: одного regex мало (AND).
r="$work/otherpath"
write_file "$r" internal/other/leak_test.go sk-live-0123456789
commit_repo "$r"
n=$(scan_count "$r" "$work/otherpath.json")
[ "$n" -eq 1 ] || fail "заглушка вне разрешённого пути не поймана (findings=$n)"

# 4. Те же значения phase-7 в новых коммитах ловятся: allowlist привязан к 3f43632.
r="$work/hist"
write_file "$r" internal/manager/phase7_safelog_sites_test.go S3CRET_ECHO_777_LONG
write_file "$r" internal/mcpserver/skills_log_phase7_test.go SKILL_SECRET_SENTINEL_123
commit_repo "$r"
n=$(scan_count "$r" "$work/hist.json")
[ "$n" -eq 2 ] || fail "новые заглушки phase-7 не пойманы (findings=$n)"

# 5. Исторические заглушки в самом коммите 3f43632 скрыты (если коммит есть в клоне).
if git -C "$ROOT" cat-file -e '3f43632999e1e4b59ca7d29aa64a9a7a6eb85c9d^{commit}' 2>/dev/null; then
  "$GL" git --no-banner --redact --config "$ROOT/.gitleaks.toml" \
    --log-opts='-1 3f43632999e1e4b59ca7d29aa64a9a7a6eb85c9d' \
    --report-format json --report-path "$work/commit.json" "$ROOT" >/dev/null 2>&1 || true
  n=$(count_findings "$work/commit.json")
  [ "$n" -eq 0 ] || fail "исторические заглушки в 3f43632 не скрыты (findings=$n)"
else
  echo "skip: коммит 3f43632 отсутствует в клоне"
fi

echo "gitleaks allowlist ok"
