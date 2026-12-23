#!/usr/bin/env bash
# docs-check-test.sh — регрессия docs-check: паритет заголовков и объёма
# EN/RU, fenced code blocks, отсутствующая пара и запрещённые пути в
# .github/.gitea. Синтетическое дерево, Go подменён заглушкой, сети не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."
script="$PWD/scripts/docs-check.sh"

# Сам тест считает символы в UTF-8, даже если снаружи LC_ALL=C.
utf8_locale=""
for loc in C.UTF-8 C.utf8 en_US.UTF-8 en_US.utf8; do
  if locale -a 2>/dev/null | grep -qixF "$loc"; then utf8_locale="$loc"; break; fi
done
if [ -z "$utf8_locale" ]; then
  utf8_locale=$(locale -a 2>/dev/null | grep -iEm1 '\.utf-?8$' || true)
fi
[ -n "$utf8_locale" ] || { echo "FAIL no UTF-8 locale" >&2; exit 1; }
export LC_ALL="$utf8_locale"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

mkdir -p "$tmp/scripts" "$tmp/bin" "$tmp/docs/en" "$tmp/docs/ru" \
  "$tmp/.github/workflows" "$tmp/.gitea/ISSUE_TEMPLATE"
cp "$script" "$tmp/scripts/docs-check.sh"

cat >"$tmp/bin/go" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
chmod +x "$tmp/bin/go"

# find-обёртка для регрессии trap: по сигналу прерывает docs-check сразу после
# mktemp, когда временные файлы уже созданы.
cat >"$tmp/bin/find" <<'EOF'
#!/usr/bin/env bash
if [ "${DOCS_ABORT_AFTER_MKTEMP:-0}" = 1 ] && [ ! -e "$DOCS_ABORT_MARKER" ]; then
  : >"$DOCS_ABORT_MARKER"
  kill -TERM "$PPID" 2>/dev/null || true
  exit 0
fi
exec /usr/bin/find "$@"
EOF
chmod +x "$tmp/bin/find"

cat >"$tmp/docs/forbidden.txt" <<'EOF'
# Запрещённые подстроки (ERE, по одной на строку).
/tmp/opencode
/home/sintez/
frosty-ad-gt
EOF

cat >"$tmp/docs/anchors.txt" <<'EOF'
must|^# Documentation|docs/en/index.md
EOF

cat >"$tmp/.github/workflows/ci.yml" <<'EOF'
name: CI
on: [push]
jobs: {}
EOF

cat >"$tmp/.gitea/ISSUE_TEMPLATE/config.yml" <<'EOF'
blank_issues_enabled: true
contact_links:
  - name: Documentation
    url: https://github.com/akrhin/mcprig/tree/master/docs/ru
EOF

cat >"$tmp/docs/en/index.md" <<'EOF'
# Documentation

- [guide.md](guide.md)
- [boundary.md](boundary.md)
EOF
cp "$tmp/docs/en/index.md" "$tmp/docs/ru/index.md"

write_guide() {
  local en_y ru_y
  en_y=$(printf 'y%.0s' $(seq 1 200))
  ru_y=$(printf 'я%.0s' $(seq 1 200))
  cat >"$tmp/docs/en/guide.md" <<EOF
# Guide

## Section

### Sub

$en_y
EOF
  cat >"$tmp/docs/ru/guide.md" <<EOF
# Guide

## Section

### Sub

$ru_y
EOF
}

make_boundary() { # $1 = EN chars, $2 = RU chars (same headings, ASCII filler)
  local en="$1" ru="$2" prefix remaining
  printf '# Boundary\n\n' >"$tmp/docs/en/boundary.md"
  prefix=$(wc -m <"$tmp/docs/en/boundary.md" | tr -d '[:space:]')
  remaining=$((en - prefix))
  printf '%*s' "$remaining" '' | tr ' ' 'x' >>"$tmp/docs/en/boundary.md"
  printf '# Boundary\n\n' >"$tmp/docs/ru/boundary.md"
  remaining=$((ru - prefix))
  printf '%*s' "$remaining" '' | tr ' ' 'x' >>"$tmp/docs/ru/boundary.md"
}

write_guide
make_boundary 1000 1000

run() {
  LC_ALL=C PATH="$tmp/bin:$PATH" bash "$tmp/scripts/docs-check.sh"
}
expect_ok() { # $1 = what
  if ! run >"$tmp/out.log" 2>&1; then
    cat "$tmp/out.log" >&2
    fail "$1: expected docs-check to pass"
  fi
}
expect_fail() { # $1 = what, $2 = expected FAIL substring
  if run >"$tmp/out.log" 2>&1; then
    cat "$tmp/out.log" >&2
    fail "$1: expected docs-check to fail"
  fi
  grep -qF "$2" "$tmp/out.log" || {
    cat "$tmp/out.log" >&2
    fail "$1: FAIL output does not mention '$2'"
  }
}

# (a) Совпадающие заголовки и объём — PASS; окружение с LC_ALL=C не мешает
# (docs-check сам ставит UTF-8, иначе кириллица в guide.md разошлась бы по
# байтам).
expect_ok "baseline"
grep -qF "ok   heading structure" "$tmp/out.log" ||
  fail "baseline: no heading structure ok line"
grep -qF "ok   volume within 5%" "$tmp/out.log" ||
  fail "baseline: no volume ok line"

# (b) Разный уровень заголовка — FAIL.
cp "$tmp/docs/ru/guide.md" "$tmp/ru-guide.ok"
sed -i 's/^## Section$/### Section/' "$tmp/docs/ru/guide.md"
expect_fail "heading level differs" "FAIL heading structure differs"
grep -qF "guide.md" "$tmp/out.log" || fail "heading level differs: pair not named"
mv "$tmp/ru-guide.ok" "$tmp/docs/ru/guide.md"

# (c) Разное число и порядок заголовков — FAIL.
cp "$tmp/docs/ru/guide.md" "$tmp/ru-guide.ok"
printf '\n## Extra\n' >>"$tmp/docs/ru/guide.md"
expect_fail "heading count differs" "FAIL heading structure differs"
mv "$tmp/ru-guide.ok" "$tmp/docs/ru/guide.md"

cp "$tmp/docs/ru/guide.md" "$tmp/ru-guide.ok"
ru_y=$(printf 'я%.0s' $(seq 1 200))
cat >"$tmp/docs/ru/guide.md" <<EOF
# Guide

### Sub

## Section

$ru_y
EOF
expect_fail "heading order differs" "FAIL heading structure differs"
mv "$tmp/ru-guide.ok" "$tmp/docs/ru/guide.md"

# (d) Разница объёма больше 5% — FAIL с объёмами и процентом.
make_boundary 1000 900
expect_fail "volume differs >5%" "FAIL volume differs by more than 5%"
grep -qF "boundary.md (EN 1000, RU 900, 10.00%)" "$tmp/out.log" ||
  fail "volume differs >5%: details missing"

# (e) Граница ровно 5% — PASS; 5.1% — FAIL (в обе стороны).
make_boundary 1000 950
expect_ok "volume exactly 5%"
make_boundary 1000 949
expect_fail "volume 5.1%" "FAIL volume differs by more than 5%"
grep -qF "boundary.md (EN 1000, RU 949, 5.10%)" "$tmp/out.log" ||
  fail "volume 5.1%: details missing"
make_boundary 950 1000
expect_ok "volume exactly 5% (RU>EN)"
make_boundary 949 1000
expect_fail "volume 5.1% (RU>EN)" "FAIL volume differs by more than 5%"
grep -qF "boundary.md (EN 949, RU 1000, 5.10%)" "$tmp/out.log" ||
  fail "volume 5.1% (RU>EN): details missing"
make_boundary 1000 1000

# (f) '#' внутри fenced code blocks (``` и ~~~) не считается заголовком — PASS.
cp "$tmp/docs/en/guide.md" "$tmp/en-guide.ok"
cp "$tmp/docs/ru/guide.md" "$tmp/ru-guide.ok"
snippet=$'```\n# Fake heading\n```\n~~~\n## Fake tilde\n~~~\n'
printf '%s' "$snippet" >>"$tmp/docs/en/guide.md"
en_now=$(wc -m <"$tmp/docs/en/guide.md" | tr -d '[:space:]')
en_base=$(wc -m <"$tmp/en-guide.ok" | tr -d '[:space:]')
printf '%*s' "$((en_now - en_base))" '' | tr ' ' 'z' >>"$tmp/docs/ru/guide.md"
ru_now=$(wc -m <"$tmp/docs/ru/guide.md" | tr -d '[:space:]')
[ "$ru_now" -eq "$en_now" ] || fail "fenced: test setup volume mismatch"
expect_ok "fenced headings ignored"
mv "$tmp/en-guide.ok" "$tmp/docs/en/guide.md"
mv "$tmp/ru-guide.ok" "$tmp/docs/ru/guide.md"

# (g) Отсутствующая пара — FAIL шага паритета языков.
mv "$tmp/docs/ru/guide.md" "$tmp/ru-guide.missing"
expect_fail "missing RU pair" "FAIL language directories differ"
mv "$tmp/ru-guide.missing" "$tmp/docs/ru/guide.md"

# (h) Запрещённая подстрока в .github/.gitea YAML — FAIL.
cp "$tmp/.github/workflows/ci.yml" "$tmp/ci.yml.ok"
printf '# frosty-ad-gt\n' >>"$tmp/.github/workflows/ci.yml"
expect_fail "forbidden path in .github" "FAIL paths the reader cannot reach"
mv "$tmp/ci.yml.ok" "$tmp/.github/workflows/ci.yml"

cp "$tmp/.gitea/ISSUE_TEMPLATE/config.yml" "$tmp/config.yml.ok"
printf '# /home/sintez/secret\n' >>"$tmp/.gitea/ISSUE_TEMPLATE/config.yml"
expect_fail "forbidden path in .gitea" "FAIL paths the reader cannot reach"
mv "$tmp/config.yml.ok" "$tmp/.gitea/ISSUE_TEMPLATE/config.yml"

printf '# /tmp/opencode\n' >"$tmp/.github/dependabot.yaml"
expect_fail "forbidden path in .yaml" "FAIL paths the reader cannot reach"
rm -f "$tmp/.github/dependabot.yaml"

# (i) ATX-заголовок с ведущими пробелами (0–3, CommonMark) — PASS;
# смена уровня у такого заголовка — FAIL.
cp "$tmp/docs/ru/guide.md" "$tmp/ru-guide.ok"
sed -i 's/^## Section$/   ## Section/' "$tmp/docs/ru/guide.md"
expect_ok "indented ATX heading"
sed -i 's/^   ## Section$/   ### Section/' "$tmp/docs/ru/guide.md"
expect_fail "indented ATX heading level differs" "FAIL heading structure differs"
mv "$tmp/ru-guide.ok" "$tmp/docs/ru/guide.md"

# (j) Пустая пара EN/RU — PASS (нулевой объём не даёт ложного расхождения).
: >"$tmp/docs/en/empty.md"
: >"$tmp/docs/ru/empty.md"
cp "$tmp/docs/en/index.md" "$tmp/en-index.ok"
cp "$tmp/docs/ru/index.md" "$tmp/ru-index.ok"
printf -- '- [empty.md](empty.md)\n' >>"$tmp/docs/en/index.md"
printf -- '- [empty.md](empty.md)\n' >>"$tmp/docs/ru/index.md"
expect_ok "empty pair"
rm -f "$tmp/docs/en/empty.md" "$tmp/docs/ru/empty.md"
mv "$tmp/en-index.ok" "$tmp/docs/en/index.md"
mv "$tmp/ru-index.ok" "$tmp/docs/ru/index.md"

expect_ok "restored baseline"

# (k) Прерывание после mktemp не оставляет временных файлов (trap EXIT).
leak="$tmp/leak"
mkdir -p "$leak"
abort_rc=0
(
  set +e
  DOCS_ABORT_AFTER_MKTEMP=1 DOCS_ABORT_MARKER="$tmp/abort.marker" TMPDIR="$leak" \
    LC_ALL=C PATH="$tmp/bin:$PATH" bash "$tmp/scripts/docs-check.sh"
  rc=$?
  exit "$rc"
) >"$tmp/out.log" 2>&1 || abort_rc=$?
[ "$abort_rc" -ne 0 ] || fail "abort after mktemp: expected non-zero rc"
if [ -n "$(ls -A "$leak")" ]; then
  ls -la "$leak" >&2
  fail "docs-check leaked mktemp file on SIGTERM"
fi
echo "docs-check test: PASS"
