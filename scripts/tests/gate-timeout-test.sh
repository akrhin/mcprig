#!/usr/bin/env bash
# gate-timeout-test.sh — регрессия: -timeout у go test в scripts/gate.sh
# и .github/workflows/release.yml совпадает с CI (.github/workflows/ci.yml).
# Сети и Go не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# Строка с настоящим вызовом go test: начало строки, после разделителя команд,
# run: или env/присваивания; упоминания в say и комментариях не считаются.
line_re='(^[[:space:]]*|[;&|][[:space:]]*|run:[[:space:]]*)((env[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]+[[:space:]]+)+)?go test\b'
# Полный токен -timeout с единицами Go: 20m, 1m30s, 20ms — не обрезаются до 20m.
duration_re='-timeout[[:space:]]+[0-9]+(ns|us|µs|ms|s|m|h)([0-9]+(ns|us|µs|ms|s|m|h))*\b'

# Комментарии (# …) не команды: «run: go test» или «&& go test» в тексте
# комментария не считается вызовом.
go_test_lines() {
  sed -E 's/(^|[[:space:]])#.*$//' -- "$1" | grep -E -- "$line_re" || true
}
timeouts() { grep -oE -- "$duration_re" | sort -u || true; }

# Регрессия: комментарии с run: go test / && go test / | go test не ловятся,
# а настоящая команда с комментарием в конце по-прежнему видна.
fixture=$(mktemp)
trap 'rm -f "$fixture"' EXIT
cat >"$fixture" <<'EOF'
# run: go test ./... -race -count=1 -p 1 -timeout 20m
# && go test ./... -race -count=1 -p 1
  # foo | go test ./...
EOF
[ -z "$(go_test_lines "$fixture")" ] || fail "комментарий принят за go test: $(go_test_lines "$fixture")"
cat >"$fixture" <<'EOF'
run: go test ./... -race -count=1 -p 1 -timeout 20m # comment
EOF
[ "$(go_test_lines "$fixture" | timeouts)" = "-timeout 20m" ] || fail "потерян go test с комментарием в конце"

files=".github/workflows/ci.yml scripts/gate.sh .github/workflows/release.yml"

# Эталон — все строки go test в ci.yml: у каждой свой -timeout, значения одни.
ci_lines=$(go_test_lines .github/workflows/ci.yml)
[ -n "$ci_lines" ] || fail "ci.yml: нет go test"
ci=""
while IFS= read -r line; do
  got=$(printf '%s\n' "$line" | timeouts)
  [ -n "$got" ] || fail "ci.yml: go test без -timeout: $line"
  if [ -z "$ci" ]; then
    ci=$got
  elif [ "$got" != "$ci" ]; then
    fail "ci.yml: разные -timeout у go test: $ci и $got: $line"
  fi
done <<<"$ci_lines"

# В каждом файле есть go test, и каждая его строка сверяется с эталоном ci.yml.
for f in $files; do
  lines=$(go_test_lines "$f")
  [ -n "$lines" ] || fail "$f: нет go test"
  while IFS= read -r line; do
    got=$(printf '%s\n' "$line" | timeouts)
    [ -n "$got" ] || fail "$f: go test без -timeout: $line"
    [ "$got" = "$ci" ] || fail "$f: go test с $got, а в CI $ci: $line"
  done <<<"$lines"
done

echo "gate-timeout test: PASS"
