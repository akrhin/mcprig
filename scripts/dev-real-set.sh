#!/usr/bin/env bash
# Живой стенд на настоящих MCP-серверах: панель + открытый набор с serena
# (HTTP, LSP), socraticode (npx, индексация) и xerj (stdio, поиск).
#
#   bash scripts/dev-real-set.sh            # собрать и поднять на свободных портах 9300–9379
#   PANEL_PORT=9310 SET_PORT=9360 bash scripts/dev-real-set.sh
#   bash scripts/dev-real-set.sh stop       # погасить панель и набор
#
# Данные — во временном каталоге mktemp (0700), реестр твой не трогает.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/mcprig"
STATE_FILE="$STATE_DIR/dev-real-set.path"

# free_port START END — первый свободный TCP-порт 127.0.0.1 из диапазона.
port_free() {
	! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null
}
free_port() {
	local start=$1 end=$2 p
	for p in $(seq "$start" "$end"); do
		if port_free "$p"; then
			printf '%s\n' "$p"
			return 0
		fi
	done
	return 1
}

# pid_is_stand PID EXE — процесс PID действительно запущен из EXE стенда.
# Основной путь — /proc/PID/exe (Linux); иначе сверяем командную строку ps.
pid_is_stand() {
	local pid=$1 exe=$2 exe_real expected_real
	case "$pid" in '' | *[!0-9]*) return 1 ;; esac
	kill -0 "$pid" 2>/dev/null || return 1
	if [ -e "/proc/$pid/exe" ]; then
		exe_real=$(readlink -f "/proc/$pid/exe" 2>/dev/null || true)
		expected_real=$(readlink -f "$exe" 2>/dev/null || true)
		[ -n "$exe_real" ] && [ "$exe_real" = "$expected_real" ]
		return $?
	fi
	ps -p "$pid" -o args= 2>/dev/null | grep -Fq -- "$exe"
}

# safe_stand_dir DIR — только абсолютный путь к каталогу mcprig-dev-real.*
# без .. (защита от подмены указателя в state-файле).
safe_stand_dir() {
	local dir=$1
	case "$dir" in /*) ;; *) return 1 ;; esac
	case "$dir" in */mcprig-dev-real.*) ;; *) return 1 ;; esac
	case "/$dir/" in */../*) return 1 ;; esac
	return 0
}

recorded_data() {
	local dir
	[ -f "$STATE_FILE" ] && [ ! -L "$STATE_FILE" ] || return 1
	dir=$(head -n1 "$STATE_FILE" 2>/dev/null || true)
	safe_stand_dir "$dir" || return 1
	printf '%s\n' "$dir"
}

stop_data() {
	local dir=$1 pid_file="$1/panel.pid" pid exe="$1/mcprig"
	safe_stand_dir "$dir" || return 1
	if [ -f "$pid_file" ] && [ ! -L "$pid_file" ]; then
		pid=$(head -n1 "$pid_file" 2>/dev/null || true)
		if pid_is_stand "$pid" "$exe"; then
			kill "$pid" 2>/dev/null || true
			for _ in $(seq 1 50); do
				kill -0 "$pid" 2>/dev/null || break
				sleep 0.1
			done
		fi
		rm -f -- "$pid_file"
	fi
	rm -rf -- "$dir"
}

# cleanup снимает недостроенный стенд и временный каталог; успешный стенд
# остаётся жить (STARTED=1), его гасит `stop`.
STARTED=0
PANEL_PID=""
DATA=""
cleanup() {
	if [ "$STARTED" != 1 ]; then
		if [ -n "$PANEL_PID" ] && pid_is_stand "$PANEL_PID" "$DATA/mcprig"; then
			kill "$PANEL_PID" 2>/dev/null || true
		fi
		if [ -n "$DATA" ] && safe_stand_dir "$DATA"; then
			rm -rf -- "$DATA"
		fi
	fi
}

main() {
	local mode=${1:-} panel_port set_port p old_dir
	umask 077
	if [ "$mode" = stop ]; then
		if old_dir=$(recorded_data); then
			stop_data "$old_dir"
			rm -f -- "$STATE_FILE"
		fi
		echo "стенд погашен"
		return 0
	fi

	# Прошлый стенд гасим только после проверки PID/EXE в stop_data.
	if old_dir=$(recorded_data); then
		stop_data "$old_dir"
		rm -f -- "$STATE_FILE"
	fi

	panel_port=${PANEL_PORT:-}
	set_port=${SET_PORT:-}
	if [ -z "$panel_port" ]; then
		panel_port=$(free_port 9300 9339) || {
			echo "нет свободного порта панели в 9300–9339" >&2
			return 1
		}
	fi
	if [ -z "$set_port" ]; then
		set_port=$(free_port 9340 9379) || {
			echo "нет свободного порта набора в 9340–9379" >&2
			return 1
		}
	fi
	case "$panel_port" in '' | *[!0-9]*) echo "PANEL_PORT: ожидалось число, получено '$panel_port'" >&2; return 2 ;; esac
	case "$set_port" in '' | *[!0-9]*) echo "SET_PORT: ожидалось число, получено '$set_port'" >&2; return 2 ;; esac
	if [ "$panel_port" = "$set_port" ]; then
		echo "PANEL_PORT и SET_PORT совпадают ($panel_port)" >&2
		return 2
	fi
	for p in "$panel_port" "$set_port"; do
		case "$p" in
		9088 | 9101 | 9102)
			echo "порт $p занят прод-стендом (9088/9101/9102) — выбери другой" >&2
			return 2
			;;
		esac
	done

	trap cleanup EXIT
	DATA=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-dev-real.XXXXXX")
	local bin="$DATA/mcprig"
	go build -o "$bin" "$ROOT/cmd/mcprig"

	# setsid: стенд должен пережить завершение вызывающей оболочки.
	MCPRIG_DATA_DIR="$DATA" MCPRIG_PORT="$panel_port" MCPRIG_AUTH=off \
		MCPRIG_CLI="$bin" MCPRIG_BIND_IP=127.0.0.1 \
		setsid "$bin" panel >"$DATA/panel.log" 2>&1 < /dev/null &
	PANEL_PID=$!
	printf '%s\n' "$PANEL_PID" >"$DATA/panel.pid"

	local up=0
	for _ in $(seq 1 100); do
		if curl -sf -m 1 "http://127.0.0.1:$panel_port/healthz" >/dev/null 2>&1; then
			up=1
			break
		fi
		pid_is_stand "$PANEL_PID" "$bin" || break
		sleep 0.1
	done
	if [ "$up" != 1 ] || ! pid_is_stand "$PANEL_PID" "$bin"; then
		echo "панель не поднялась на $panel_port (порт занят?) — см. $DATA/panel.log" >&2
		return 1
	fi

	api() { curl -s -X"$1" "http://127.0.0.1:$panel_port$2" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
	api POST /api/servers '{"name":"serena","url":"http://127.0.0.1:8899/mcp"}' >/dev/null
	api POST /api/servers '{"name":"socraticode","command":["npx","-y","socraticode@1.16.1"]}' >/dev/null
	api POST /api/servers "{\"name\":\"xerj\",\"command\":[\"$HOME/.local/bin/xerj\",\"mcp\"]}" >/dev/null
	api POST /api/sets "{\"name\":\"real\",\"servers\":[\"serena\",\"socraticode\",\"xerj\"],\"open\":true,\"port\":$set_port}" >/dev/null
	api POST /api/sets/real/start '' >/dev/null

	mkdir -p "$STATE_DIR"
	printf '%s\n' "$DATA" >"$STATE_FILE"
	STARTED=1

	cat <<EOF
панель:  http://127.0.0.1:$panel_port   (auth off, данные $DATA)
набор:   http://127.0.0.1:$set_port/mcp  (открытый, без ключа)
лог:     $DATA/sets/real/mcprig.log

пример:
  curl -s -XPOST http://127.0.0.1:$set_port/mcp \\
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \\
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"invoke_command","arguments":{"server":"serena","command_name":"activate_project","parameters":{"project":"$ROOT"}}}}'

погасить: bash scripts/dev-real-set.sh stop
EOF
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
	main "$@"
fi
