#!/usr/bin/env bash
# dev-real-set-test.sh — регрессия scripts/dev-real-set.sh без живых серверов:
# mktemp-каталог 0700 и trap на ошибке, проверка PID перед kill, порты вне прод.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$PWD
script="$root/scripts/dev-real-set.sh"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-dev-real-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

# 1. Хелперы: свободный порт в dev-диапазоне и проверка PID по EXE.
# shellcheck disable=SC2016 # код выполняется внутри bash -c, $1/$2 — его позиционные аргументы
out=$(bash -c 'source "$1"; free_port 9300 9339' _ "$script")
case "$out" in 93[0-3][0-9]) ;; *) fail "free_port 9300–9339: got '$out'" ;; esac
for p in 9088 9101 9102; do
  [ "$out" != "$p" ] || fail "free_port picked production port $p"
done

sleep 60 &
foreign=$!
# shellcheck disable=SC2016 # код выполняется внутри bash -c, $1/$2 — его позиционные аргументы
if bash -c 'source "$1"; pid_is_stand "$2" /bin/true' _ "$script" "$foreign"; then
  kill "$foreign" 2>/dev/null || true
  wait "$foreign" 2>/dev/null || true
  fail "pid_is_stand accepted foreign pid"
fi
kill "$foreign" 2>/dev/null || true
wait "$foreign" 2>/dev/null || true

# 2. Ошибка сборки после mktemp: каталог 0700, TMPDIR соблюдается, trap удаляет.
fakebin="$tmp/bin"
mkdir -p "$fakebin" "$tmp/tmpdir"
marker="$tmp/go-called"
cat >"$fakebin/go" <<'EOF'
#!/usr/bin/env bash
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out=${2:-}; shift 2 ;; *) shift ;; esac
done
[ -n "$out" ] || exit 1
dir=$(dirname "$out")
stat -c '%a' "$dir" >"$GO_MARKER"
exit 1
EOF
chmod +x "$fakebin/go"
rc=0
PATH="$fakebin:$PATH" TMPDIR="$tmp/tmpdir" XDG_STATE_HOME="$tmp/state" GO_MARKER="$marker" \
  bash "$script" >"$tmp/start.log" 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "failed build: expected non-zero rc"
[ -f "$marker" ] || { cat "$tmp/start.log" >&2; fail "fake go was not called"; }
mode=$(cat "$marker")
[ "$mode" = 700 ] || fail "mktemp dir mode=$mode, want 700"
if [ -n "$(ls -A "$tmp/tmpdir")" ]; then
  ls -la "$tmp/tmpdir" >&2
  fail "mktemp dir not removed by trap after failed build"
fi

# 3. stop не убивает чужой PID из panel.pid и убирает каталог стенда.
state="$tmp/state2"
mkdir -p "$state/mcprig"
data="$tmp/base/mcprig-dev-real.foreign"
mkdir -p "$data"
sleep 60 &
foreign=$!
printf '%s\n' "$foreign" >"$data/panel.pid"
printf '%s\n' "$data" >"$state/mcprig/dev-real-set.path"
XDG_STATE_HOME="$state" bash "$script" stop >"$tmp/stop-foreign.log" 2>&1 ||
  fail "stop foreign: non-zero rc"
kill -0 "$foreign" 2>/dev/null || {
  wait "$foreign" 2>/dev/null || true
  fail "stop killed foreign pid $foreign"
}
kill "$foreign" 2>/dev/null || true
wait "$foreign" 2>/dev/null || true
[ ! -e "$data" ] || fail "stop did not remove stand data dir"
[ ! -e "$state/mcprig/dev-real-set.path" ] || fail "stop did not remove state pointer"

# 4. stop убивает процесс своего mcprig (EXE совпал) и убирает каталог.
data="$tmp/base/mcprig-dev-real.own"
mkdir -p "$data"
cp /bin/sleep "$data/mcprig"
(
  "$data/mcprig" 60 &
  printf '%s\n' "$!" >"$data/panel.pid"
)
own=$(cat "$data/panel.pid")
printf '%s\n' "$data" >"$state/mcprig/dev-real-set.path"
XDG_STATE_HOME="$state" bash "$script" stop >"$tmp/stop-own.log" 2>&1 ||
  fail "stop own: non-zero rc"
if kill -0 "$own" 2>/dev/null; then
  kill "$own" 2>/dev/null || true
  fail "stop did not kill own mcprig pid $own"
fi
[ ! -e "$data" ] || fail "stop did not remove own stand data dir"

# 5. Прод-порт отклоняется до сборки/запуска.
rc=0
PATH="$fakebin:$PATH" SET_PORT=9101 XDG_STATE_HOME="$tmp/state" GO_MARKER="$tmp/prod-go" \
  bash "$script" >"$tmp/prod.log" 2>&1 || rc=$?
[ "$rc" -eq 2 ] || fail "prod port: rc=$rc, want 2"
grep -qF "занят прод-стендом" "$tmp/prod.log" || fail "prod port: no clear refusal"
[ ! -e "$tmp/prod-go" ] || fail "prod port: go build should not have run"

echo "dev-real-set test: PASS"
