#!/usr/bin/env bash
# soak-test.sh — регрессия scripts/soak.sh: гарантированный вызов search_tools
# и рост queries-*.jsonl. Нормальный короткий smoke даёт rc 0; копия soak.sh
# с no-op call_search (0 вызовов search_tools) — rc 1; копия, не видящая
# журнал stats (нет роста queries) — rc 1. Мутации живут только в копиях
# scripts/soak.sh во временном каталоге.
set -euo pipefail
cd "$(dirname "$0")/../.."
ROOT=$PWD

tmp=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-soak-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# make_ws создаёт корень с копией scripts/soak.sh и симлинками на остальные
# вершины репозитория: ROOT копии видит тот же Go-модуль.
make_ws() {
  local ws=$1 entry name
  mkdir -p "$ws/scripts"
  for entry in "$ROOT"/*; do
    name=$(basename "$entry")
    [ "$name" = scripts ] && continue
    ln -s "$entry" "$ws/$name"
  done
  cp "$ROOT/scripts/soak.sh" "$ws/scripts/soak.sh"
}

patch_soak() {
  local ws=$1 mode=$2
  WS=$ws MODE=$mode python3 - <<'PY'
import os
path = os.path.join(os.environ["WS"], "scripts", "soak.sh")
src = open(path, encoding="utf-8").read()
mode = os.environ["MODE"]
if mode == "no-search":
    anchor = "    def call_search(self):\n"
    if anchor not in src:
        raise SystemExit("soak-test: нет якоря call_search")
    src = src.replace(anchor, anchor + "        return\n", 1)
elif mode == "no-growth":
    anchor = "os.path.join(a.data_dir, 'sets', 'load', 'stats')"
    if src.count(anchor) < 2:
        raise SystemExit("soak-test: нет якорей stats_dir")
    src = src.replace(anchor, "os.path.join(a.data_dir, 'sets', 'load', 'no-such-stats')")
else:
    raise SystemExit("soak-test: неизвестный режим " + mode)
open(path, "w", encoding="utf-8").write(src)
PY
}

# run_soak печатает rc прогона; вывод soak уходит в log, отчёт — в report.
run_soak() {
  local ws=$1 log=$2 report=$3 rc=0
  (
    cd "$ws"
    SOAK_DURATION=1 SOAK_WORKERS=1 SOAK_PANEL_WORKERS=0 SOAK_INTERVAL=1 SOAK_OUT="$report" \
      bash "$ws/scripts/soak.sh"
  ) >"$log" 2>&1 || rc=$?
  printf '%s' "$rc"
}

check_report() {
  local report=$1 mode=$2
  REPORT=$report MODE=$mode python3 - <<'PY'
import json, os
p = os.environ["REPORT"]
mode = os.environ["MODE"]
with open(p, encoding="utf-8") as f:
    r = json.load(f)
st = r.get("scenarios", {}).get("call/search_tools", {})
errors = r.get("errors", [])
if mode == "normal":
    assert r.get("verdict") == "OK", f"verdict={r.get('verdict')} errors={errors} leaks={r.get('leaks')}"
    assert st.get("count", 0) > 0, "search_tools count == 0"
    assert st.get("failures", 0) == 0, f"search_tools failures={st.get('failures')}"
    q = r.get("metrics", {}).get("files_bytes", {}).get("queries", {})
    assert q.get("growth", 0) > 0, f"queries growth={q.get('growth')} ({q})"
    assert errors == [], f"errors={errors}"
elif mode == "no-search":
    assert r.get("verdict") == "FAIL", f"verdict={r.get('verdict')}"
    assert st.get("count", 0) == 0, f"search_tools count={st.get('count')}, ожидался 0"
    assert any("search_tools" in e and "0 вызовов" in e for e in errors), f"errors={errors}"
elif mode == "no-growth":
    assert r.get("verdict") == "FAIL", f"verdict={r.get('verdict')}"
    assert st.get("count", 0) > 0, f"search_tools count={st.get('count')}"
    assert any("queries-*.jsonl" in e and "не вырос" in e for e in errors), f"errors={errors}"
else:
    raise SystemExit("soak-test: неизвестный режим " + mode)
print(f"ok   {mode}: count={st.get('count', 0)} errors={len(errors)}")
PY
}

# 1. Штатный короткий smoke — rc 0, вызовы search_tools и рост queries.
log="$tmp/normal.log"; report="$tmp/normal.json"
rc=$(run_soak "$ROOT" "$log" "$report")
[ "$rc" = 0 ] || { tail -30 "$log" >&2; fail "normal soak rc=$rc, ожидался 0"; }
grep -q '^SOAK OK' "$log" || { tail -30 "$log" >&2; fail "normal soak без SOAK OK"; }
check_report "$report" normal

# 2. Ноль вызовов search_tools — soak обязан упасть rc 1.
ws="$tmp/no-search"; make_ws "$ws"; patch_soak "$ws" no-search
log="$tmp/no-search.log"; report="$tmp/no-search.json"
rc=$(run_soak "$ws" "$log" "$report")
[ "$rc" = 1 ] || { tail -30 "$log" >&2; fail "no-search soak rc=$rc, ожидался 1"; }
grep -q '^SOAK FAIL' "$log" || { tail -30 "$log" >&2; fail "no-search soak без SOAK FAIL"; }
check_report "$report" no-search

# 3. Вызовы search_tools есть, но журнал queries не растёт — rc 1.
ws="$tmp/no-growth"; make_ws "$ws"; patch_soak "$ws" no-growth
log="$tmp/no-growth.log"; report="$tmp/no-growth.json"
rc=$(run_soak "$ws" "$log" "$report")
[ "$rc" = 1 ] || { tail -30 "$log" >&2; fail "no-growth soak rc=$rc, ожидался 1"; }
grep -q '^SOAK FAIL' "$log" || { tail -30 "$log" >&2; fail "no-growth soak без SOAK FAIL"; }
check_report "$report" no-growth

cat <<'EOF'
soak test: PASS (normal rc 0; no search_tools rc 1; no queries growth rc 1)
EOF
