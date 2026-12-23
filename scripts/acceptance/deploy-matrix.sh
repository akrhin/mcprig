#!/usr/bin/env bash
# Приёмка моделей развёртывания: какой адрес обещает маркер усечённого ответа
# /tool-out в каждом варианте — публичный адрес панели, порт прокси, wildcard
# bind, ручной serve с -addr и прежний путь без id набора.
#
#   bash scripts/acceptance/deploy-matrix.sh
#   MCPRIG_BIN=./mcprig bash scripts/acceptance/deploy-matrix.sh  # готовый бинарь
#
# Собирает mcprig и stdio-фикстуру во временном каталоге и гоняет пять моделей
# на портах 9260–9289. Нужны curl, jq, python3.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
cd "$ROOT"
WORK=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-deploy.XXXXXX")
BIN=${MCPRIG_BIN:-$WORK/mcprig}
FIXTURE=$WORK/testmcp
PIDS=()
ok=0
fails=0

cleanup() {
	local rc=$?
	for pid in "${PIDS[@]:-}"; do
		if [ -n "$pid" ]; then
			kill "$pid" 2>/dev/null || true
		fi
	done
	for pid in "${PIDS[@]:-}"; do
		if [ -n "$pid" ]; then
			wait "$pid" 2>/dev/null || true
		fi
	done
	if [ "$rc" -eq 0 ] && [ "$fails" -eq 0 ]; then
		rm -rf "$WORK"
	else
		echo "временный каталог с логами: $WORK" >&2
	fi
}
trap cleanup EXIT
die() { echo "FAIL $*" >&2; exit 1; }
pass() { ok=$((ok + 1)); printf 'ok   %s\n' "$*"; }
bad() { fails=$((fails + 1)); printf 'FAIL %s\n' "$*" >&2; }
expect_eq() {
	local name=$1 want=$2 got=$3
	if [ "$want" = "$got" ]; then pass "$name"; else bad "$name: ожидалось '$want', получено '$got'"; fi
}
expect_re() {
	local name=$1 re=$2 got=$3
	if [[ $got =~ $re ]]; then pass "$name"; else bad "$name: '$got' не подходит под /$re/"; fi
}
port_free() { ! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
require_ports() {
	local p
	for p in "$@"; do
		port_free "$p" || die "порт $p занят — приёмке нужны 9260–9289"
	done
}
wait_health() {
	local url=$1 host=${2:-}
	local args=(-sf -m 1)
	[ -n "$host" ] && args+=(-H "Host: $host")
	for _ in $(seq 1 100); do
		curl "${args[@]}" "$url" >/dev/null 2>&1 && return 0
		sleep 0.1
	done
	return 1
}
stop_pid() {
	local pid=$1
	kill "$pid" 2>/dev/null || true
	for _ in $(seq 1 50); do
		kill -0 "$pid" 2>/dev/null || return 0
		sleep 0.1
	done
	kill -9 "$pid" 2>/dev/null || true
}
api() { # port method path [body] [host]
	local port=$1 method=$2 path=$3 body=${4:-} host=${5:-}
	local args=(-sS -X "$method" "http://127.0.0.1:$port$path" -H 'Content-Type: application/json')
	[ -n "$host" ] && args+=(-H "Host: $host")
	[ -n "$body" ] && args+=(-d "$body")
	curl "${args[@]}"
}
mcp_call() { # port key payload [host]
	local port=$1 key=$2 payload=$3 host=${4:-}
	local args=(-sS -X POST "http://127.0.0.1:$port/mcp" \
		-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
		-H "Authorization: Bearer $key" --data-binary "@$payload")
	[ -n "$host" ] && args+=(-H "Host: $host")
	curl "${args[@]}"
}
marker_of() {
	grep -o 'полный ответ — [^]"]*' "$1" 2>/dev/null | head -1 | sed 's/^полный ответ — //' || true
}
make_payload() { # tag outfile
	python3 - "$1" "$2" <<'PY'
import json, sys
tag, out = sys.argv[1], sys.argv[2]
body = tag * 40000 + "END-" + tag
payload = {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
           "params": {"name": "invoke_command",
                      "arguments": {"server": "fx", "command_name": "echo",
                                    "parameters": {"text": body}}}}
open(out, "w").write(json.dumps(payload))
PY
}
start_panel() { # data port log host env...
	local dir=$1 port=$2 log=$3 host=$4
	shift 4
	mkdir -p "$dir"
	env MCPRIG_DATA_DIR="$dir" MCPRIG_PORT="$port" MCPRIG_AUTH=off \
		MCPRIG_TEST_PORT_BASE=9260 MCPRIG_CLI="$BIN" "$@" \
		"$BIN" panel >"$log" 2>&1 &
	PIDS+=($!)
	wait_health "http://127.0.0.1:$port/healthz" "$host" || die "панель не поднялась на $port (см. $log)"
}
add_fixture() { # panel port [host]
	api "$1" POST /api/servers "{\"name\":\"fx\",\"command\":[\"$FIXTURE\"]}" "${2:-}" |
		jq -e '.name == "fx"' >/dev/null || die "панель $1 не приняла сервер fx"
}
create_set() { # panel port name setport [host]
	api "$1" POST /api/sets "{\"name\":\"$2\",\"servers\":[\"fx\"],\"port\":$3}" "${4:-}" |
		jq -e --arg n "$2" '.id == $n and .port == '"$3" >/dev/null || die "панель $1 не создала набор $2:$3"
}
issue_key() { # panel port set [host]
	api "$1" POST "/api/sets/$2/keys" '' "${3:-}" | jq -er .token
}
start_set() { # panel port set setport [host]
	api "$1" POST "/api/sets/$2/start" '' "${4:-}" | jq -e '.running == true' >/dev/null ||
		die "набор $2 не запустился"
	wait_health "http://127.0.0.1:$3/healthz" "${4:-}" || die "набор $2 не ответил на $3"
}
fetch_dump() { # url key [host]
	local url=$1 key=$2 host=${3:-}
	local args=(-sS -o /dev/null -w '%{http_code}')
	[ -n "$key" ] && args+=(-H "Authorization: Bearer $key")
	[ -n "$host" ] && args+=(-H "Host: $host")
	curl "${args[@]}" "$url"
}

echo "сборка"
[ -n "$BIN" ] && [ -x "$BIN" ] || go build -o "$BIN" ./cmd/mcprig || die "сборка mcprig"
go build -o "$FIXTURE" ./cmd/testmcp || die "сборка testmcp"

# ── S1. PUBLIC_URL https без порта: два набора разведены путём /tool-out/<set>/ ──
echo "S1: PUBLIC_URL https без порта, два набора"
require_ports 9289 9260 9261
mkdir -p "$WORK/s1"
start_panel "$WORK/s1/data" 9289 "$WORK/s1/panel.log" "" \
	MCPRIG_PUBLIC_URL=https://accept.example.invalid
add_fixture 9289
create_set 9289 alpha 9260
create_set 9289 beta 9261
key_a=$(issue_key 9289 alpha || die "S1: ключ alpha")
key_b=$(issue_key 9289 beta || die "S1: ключ beta")
start_set 9289 alpha 9260
start_set 9289 beta 9261
make_payload A "$WORK/s1/alpha.json"
make_payload B "$WORK/s1/beta.json"
mcp_call 9260 "$key_a" "$WORK/s1/alpha.json" >"$WORK/s1/alpha.sse"
mcp_call 9261 "$key_b" "$WORK/s1/beta.json" >"$WORK/s1/beta.sse"
marker_a=$(marker_of "$WORK/s1/alpha.sse")
marker_b=$(marker_of "$WORK/s1/beta.sse")
expect_re "S1 маркер alpha: https, без порта, /tool-out/alpha/" \
	'^https://accept\.example\.invalid/tool-out/alpha/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker_a"
expect_re "S1 маркер beta: https, без порта, /tool-out/beta/" \
	'^https://accept\.example\.invalid/tool-out/beta/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker_b"
if [ -n "$marker_a" ] && [ "$marker_a" != "$marker_b" ]; then
	pass "S1 маркеры наборов различаются"
else
	bad "S1 маркеры наборов совпали: '$marker_a'"
fi
rel_a=${marker_a#https://accept.example.invalid}
rel_b=${marker_b#https://accept.example.invalid}
if [ -n "$rel_a" ] && [ "$rel_a" != "$marker_a" ]; then
	code=$(fetch_dump "http://127.0.0.1:9260$rel_a" "$key_a")
	expect_eq "S1 дамп alpha читается по маркеру" 200 "$code"
	[ "$code" = 200 ] && curl -sS -H "Authorization: Bearer $key_a" "http://127.0.0.1:9260$rel_a" >"$WORK/s1/alpha.txt"
	expect_eq "S1 дамп alpha — свой ответ" "END-A" "$(tail -c 5 "$WORK/s1/alpha.txt" 2>/dev/null || true)"
else
	bad "S1 маркер alpha без пригодного пути"
fi
if [ -n "$rel_b" ] && [ "$rel_b" != "$marker_b" ]; then
	code=$(fetch_dump "http://127.0.0.1:9261$rel_b" "$key_b")
	expect_eq "S1 дамп beta читается по маркеру" 200 "$code"
	[ "$code" = 200 ] && curl -sS -H "Authorization: Bearer $key_b" "http://127.0.0.1:9261$rel_b" >"$WORK/s1/beta.txt"
	expect_eq "S1 дамп beta — свой ответ" "END-B" "$(tail -c 5 "$WORK/s1/beta.txt" 2>/dev/null || true)"
else
	bad "S1 маркер beta без пригодного пути"
fi
panel_code=$(curl -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:9289$rel_a" 2>/dev/null || true)
expect_eq "S1 панель /tool-out не обслуживает" 404 "$panel_code"
stop_pid "${PIDS[-1]}"

# ── S2. PUBLIC_URL с явным портом: порт сохраняется ───────────────────────────
echo "S2: PUBLIC_URL https с портом :8443"
require_ports 9288 9262
mkdir -p "$WORK/s2"
start_panel "$WORK/s2/data" 9288 "$WORK/s2/panel.log" "" \
	MCPRIG_PUBLIC_URL=https://accept.example.invalid:8443
add_fixture 9288
create_set 9288 gamma 9262
key_g=$(issue_key 9288 gamma || die "S2: ключ gamma")
start_set 9288 gamma 9262
make_payload C "$WORK/s2/call.json"
mcp_call 9262 "$key_g" "$WORK/s2/call.json" >"$WORK/s2/resp.sse"
marker=$(marker_of "$WORK/s2/resp.sse")
expect_re "S2 маркер несёт явный порт 8443" \
	'^https://accept\.example\.invalid:8443/tool-out/gamma/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker"
rel=${marker#https://accept.example.invalid:8443}
if [ -n "$rel" ] && [ "$rel" != "$marker" ]; then
	code=$(fetch_dump "http://127.0.0.1:9262$rel" "$key_g")
	expect_eq "S2 дамп читается" 200 "$code"
else
	bad "S2 маркер без пригодного пути: '$marker'"
fi
stop_pid "${PIDS[-1]}"

# ── S3. PUBLIC_URL 0.0.0.0: хост отброшен, маркер из Host ─────────────────────
echo "S3: PUBLIC_URL 0.0.0.0 отброшен, маркер из Host"
require_ports 9287 9263
mkdir -p "$WORK/s3"
HOST=public.accept.example
start_panel "$WORK/s3/data" 9287 "$WORK/s3/panel.log" "$HOST" \
	MCPRIG_PUBLIC_URL=http://0.0.0.0:8080 MCPRIG_ALLOWED_HOSTS="$HOST"
add_fixture 9287 "$HOST"
create_set 9287 delta 9263 "$HOST"
key_d=$(issue_key 9287 delta "$HOST" || die "S3: ключ delta")
start_set 9287 delta 9263 "$HOST"
make_payload D "$WORK/s3/call.json"
mcp_call 9263 "$key_d" "$WORK/s3/call.json" "$HOST:9999" >"$WORK/s3/resp.sse"
marker=$(marker_of "$WORK/s3/resp.sse")
expect_re "S3 маркер: хост из Host, порт слушателя" \
	'^http://public\.accept\.example:9263/tool-out/delta/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker"
case "$marker" in
*0.0.0.0* | *:8080* | *:9999*) bad "S3 в маркере остался публичный/чужой адрес: '$marker'" ;;
*) [ -n "$marker" ] && pass "S3 0.0.0.0, :8080 и чужой порт не просочились" ;;
esac
rel=${marker#http://public.accept.example:9263}
if [ -n "$rel" ] && [ "$rel" != "$marker" ]; then
	code=$(fetch_dump "http://127.0.0.1:9263$rel" "$key_d" "$HOST")
	expect_eq "S3 дамп читается" 200 "$code"
else
	bad "S3 маркер без пригодного пути: '$marker'"
fi
stop_pid "${PIDS[-1]}"

# ── S4. Ручной serve: -addr старше transport.port ─────────────────────────────
echo "S4: serve -addr 127.0.0.1:9266 при transport.port 9265"
require_ports 9265 9266
mkdir -p "$WORK/s4"
printf '%s\n' "{\"transport\":{\"type\":\"http\",\"host\":\"127.0.0.1\",\"port\":9265,\"path\":\"/mcp\",\"authToken\":\"tkn\"},\"servers\":[{\"name\":\"fx\",\"command\":[\"$FIXTURE\"]}]}" >"$WORK/s4/servers.json"
MCPRIG_DATA_DIR="$WORK/s4/data" MCPRIG_TEST_PORT_BASE=9260 \
	"$BIN" serve --config "$WORK/s4/servers.json" -addr 127.0.0.1:9266 >"$WORK/s4/serve.log" 2>&1 &
PIDS+=($!)
wait_health http://127.0.0.1:9266/healthz || die "S4: serve не поднялся на 9266"
make_payload E "$WORK/s4/call.json"
mcp_call 9266 tkn "$WORK/s4/call.json" >"$WORK/s4/resp.sse"
marker=$(marker_of "$WORK/s4/resp.sse")
expect_re "S4 маркер несёт фактический порт 9266" \
	'^http://127\.0\.0\.1:9266/tool-out/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker"
case "$marker" in
*:9265*) bad "S4 маркер назвал transport.port 9265" ;;
*) [ -n "$marker" ] && pass "S4 transport.port 9265 не просочился" ;;
esac
code=$(fetch_dump "$marker" tkn)
expect_eq "S4 дамп читается" 200 "$code"
if [ "$code" = 200 ]; then
	curl -sS -H 'Authorization: Bearer tkn' "$marker" >"$WORK/s4/dump.txt"
	expect_eq "S4 дамп — свой ответ" "END-E" "$(tail -c 5 "$WORK/s4/dump.txt" 2>/dev/null || true)"
fi
stop_pid "${PIDS[-1]}"

# ── S5. Прежний путь без id набора, чужой id, токен и ключ ────────────────────
echo "S5: legacy /tool-out/<dump>, чужой set-id, токен и ключ"
require_ports 9270
mkdir -p "$WORK/s5"
printf '%s\n' "{\"transport\":{\"type\":\"http\",\"host\":\"127.0.0.1\",\"port\":9270,\"path\":\"/mcp\",\"authToken\":\"tkn\"},\"servers\":[{\"name\":\"fx\",\"command\":[\"$FIXTURE\"]}]}" >"$WORK/s5/servers.json"
MCPRIG_DATA_DIR="$WORK/s5/data" MCPRIG_TEST_PORT_BASE=9260 \
	"$BIN" serve --config "$WORK/s5/servers.json" >"$WORK/s5/serve.log" 2>&1 &
PIDS+=($!)
wait_health http://127.0.0.1:9270/healthz || die "S5: serve не поднялся на 9270"
make_payload F "$WORK/s5/call.json"
mcp_call 9270 tkn "$WORK/s5/call.json" >"$WORK/s5/resp.sse"
marker=$(marker_of "$WORK/s5/resp.sse")
expect_re "S5 маркер — прежний путь без id набора" \
	'^http://127\.0\.0\.1:9270/tool-out/[0-9a-f]{16}\?t=[0-9a-f]{32}$' "$marker"
code=$(fetch_dump "$marker" tkn)
expect_eq "S5 legacy-путь читается с ключом и токеном" 200 "$code"
if [ "$code" = 200 ]; then
	curl -sS -H 'Authorization: Bearer tkn' "$marker" >"$WORK/s5/dump.txt"
	expect_eq "S5 дамп — свой ответ" "END-F" "$(tail -c 5 "$WORK/s5/dump.txt" 2>/dev/null || true)"
fi
name=${marker##*/}
name=${name%%\?*}
foreign="http://127.0.0.1:9270/tool-out/other/$name${marker#*"$name"}"
code=$(fetch_dump "$foreign" tkn)
expect_eq "S5 чужой set-id — 404" 404 "$code"
no_token=${marker%%\?*}
code=$(fetch_dump "$no_token" tkn)
expect_eq "S5 без токена — 404" 404 "$code"
code=$(fetch_dump "$marker" "")
expect_eq "S5 без ключа — 401" 401 "$code"
stop_pid "${PIDS[-1]}"

printf '\n%d проверок прошло, %d провалено\n' "$ok" "$fails"
[ "$fails" -eq 0 ] || exit 1
echo "DEPLOY MATRIX OK"
