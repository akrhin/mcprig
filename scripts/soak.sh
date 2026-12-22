#!/usr/bin/env bash
# soak.sh — нагрузочный soak изолированного набора с метриками процесса/файлов.
#
#   bash scripts/soak.sh                     # 60 c, 10 MCP-воркеров
#   SOAK_DURATION=15 SOAK_WORKERS=4 bash scripts/soak.sh
#   bash scripts/soak.sh --duration 120 --workers 10 --interval 3 --out /tmp/soak.json
#
# Поднимает панель и набор load (stdio-фикстура testmcp: echo/fail) на
# свободных портах 21900–21999 (вне 9100–9299 и 9130–9190), гоняет MCP- и
# панельную нагрузку, каждые N секунд снимает RSS/fd/threads/goroutines и
# размеры логов/каталога данных. В конце печатает сводку, пишет JSON при
# --out и выходит ненулевым кодом при ошибках/утечке сверх порогов.
# В MCP-нагрузке search_tools вызывается гарантированно в начале запуска и в
# случайной ветке; ноль вызовов search_tools или отсутствие роста
# queries-*.jsonl между базовой и финальной выборкой — ошибка (rc 1).
#
# Пороги (env): SOAK_MAX_ERROR_RATE=0, SOAK_MAX_RSS_GROWTH_MB=64,
# SOAK_MAX_FD_GROWTH=32, SOAK_MAX_GOROUTINE_GROWTH=32, SOAK_MAX_THREAD_GROWTH=64.
# Не входит в CI по умолчанию: длительная нагрузка — ручной/приёмочный прогон.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)

DURATION=${SOAK_DURATION:-60}
WORKERS=${SOAK_WORKERS:-10}
PANEL_WORKERS=${SOAK_PANEL_WORKERS:-2}
INTERVAL=${SOAK_INTERVAL:-3}
MAX_ERROR_RATE=${SOAK_MAX_ERROR_RATE:-0}
MAX_RSS_GROWTH_MB=${SOAK_MAX_RSS_GROWTH_MB:-64}
MAX_FD_GROWTH=${SOAK_MAX_FD_GROWTH:-32}
MAX_GOROUTINE_GROWTH=${SOAK_MAX_GOROUTINE_GROWTH:-32}
MAX_THREAD_GROWTH=${SOAK_MAX_THREAD_GROWTH:-64}
OUT=${SOAK_OUT:-}

while [ $# -gt 0 ]; do
	case "$1" in
		--duration) DURATION=$2; shift 2 ;;
		--duration=*) DURATION=${1#*=}; shift ;;
		--workers) WORKERS=$2; shift 2 ;;
		--workers=*) WORKERS=${1#*=}; shift ;;
		--interval) INTERVAL=$2; shift 2 ;;
		--interval=*) INTERVAL=${1#*=}; shift ;;
		--out) OUT=$2; shift 2 ;;
		--out=*) OUT=${1#*=}; shift ;;
		-h | --help)
			sed -n '2,18p' "$0"
			exit 0
			;;
		*)
			echo "soak: неизвестный аргумент $1" >&2
			exit 2
			;;
	esac
done

for v in "$DURATION" "$WORKERS" "$PANEL_WORKERS" "$INTERVAL"; do
	case "$v" in
		'' | *[!0-9]*) echo "soak: ожидалось положительное число, получено '$v'" >&2; exit 2 ;;
	esac
done
if [ "$DURATION" -le 0 ] || [ "$WORKERS" -le 0 ] || [ "$INTERVAL" -le 0 ]; then
	echo "soak: duration/workers/interval должны быть > 0" >&2
	exit 2
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/mcprig-soak.XXXXXX")
PANEL_PID=""
PANEL_PORT=""
# Стенд не наследует пользовательское окружение mcprig: MCPRIG_HOST=0.0.0.0,
# MCPRIG_ALLOWED_HOSTS, MCPRIG_PUBLIC_URL и MCPRIG_TLS_* из шелла не должны
# открывать auth-off панель soak на LAN или менять её URL/TLS.
for name in $(compgen -e MCPRIG_ || true); do unset "$name"; done
# shellcheck disable=SC2317,SC2329 # cleanup вызывается из trap EXIT
cleanup() {
	if [ -n "$PANEL_PID" ]; then
		if [ -n "$PANEL_PORT" ]; then
			curl -fsS -m 1 -X POST "http://127.0.0.1:$PANEL_PORT/api/sets/load/stop" >/dev/null 2>&1 || true
		fi
		kill "$PANEL_PID" 2>/dev/null || true
		for _ in $(seq 1 30); do
			kill -0 "$PANEL_PID" 2>/dev/null || break
			sleep 0.1
		done
		kill -9 "$PANEL_PID" 2>/dev/null || true
		wait "$PANEL_PID" 2>/dev/null || true
	fi
	# Добить осиротевшие бинари стенда (панель могла не успеть погасить набор).
	python3 - "$WORK" 2>/dev/null <<'PY' || true
import os, signal, sys
work = sys.argv[1]
markers = (work + "/mcprig", work + "/testmcp")
for name in os.listdir('/proc'):
    if not name.isdigit():
        continue
    try:
        cmd = open(f'/proc/{name}/cmdline', 'rb').read().replace(b'\x00', b' ').decode('utf-8', 'replace')
    except OSError:
        continue
    if any(m in cmd for m in markers):
        try:
            os.kill(int(name), signal.SIGKILL)
        except OSError:
            pass
PY
	case "$WORK" in
		"${TMPDIR:-/tmp}"/mcprig-soak.*)
			rm -rf -- "$WORK"
			;;
	esac
}
trap cleanup EXIT

PORTS=$(python3 - <<'PY'
import socket
ports = []
for p in range(21900, 22000):
    s = socket.socket()
    try:
        s.bind(("127.0.0.1", p))
        s.close()
        ports.append(p)
        if len(ports) == 3:
            break
    except OSError:
        s.close()
print(" ".join(map(str, ports)))
PY
)
read -r PANEL_PORT SET_PORT PPROF_PORT <<EOF
$PORTS
EOF
if [ -z "${PPROF_PORT:-}" ]; then
	echo "soak: нет трёх свободных портов в 21900–21999" >&2
	exit 1
fi

go build -o "$WORK/mcprig" "$ROOT/cmd/mcprig"
go build -o "$WORK/testmcp" "$ROOT/cmd/testmcp"
mkdir -p "$WORK/data"

MCPRIG_DATA_DIR="$WORK/data" MCPRIG_AUTH=off MCPRIG_PORT="$PANEL_PORT" \
	MCPRIG_HOST=127.0.0.1 MCPRIG_BIND_IP=127.0.0.1 MCPRIG_TEST_PORT_BASE=21900 \
	MCPRIG_PPROF="127.0.0.1:$PPROF_PORT" \
	"$WORK/mcprig" panel >"$WORK/panel.log" 2>&1 &
PANEL_PID=$!

up=0
for _ in $(seq 1 100); do
	if curl -fsS -m 1 "http://127.0.0.1:$PANEL_PORT/healthz" >/dev/null 2>&1; then
		up=1
		break
	fi
	sleep 0.1
done
if [ "$up" != 1 ] || ! kill -0 "$PANEL_PID" 2>/dev/null; then
	echo "soak: панель не поднялась на порту $PANEL_PORT" >&2
	tail -20 "$WORK/panel.log" >&2 || true
	exit 1
fi

api() {
	local method="$1" path="$2" payload="${3:-}" out code
	if [ -n "$payload" ]; then
		out=$(curl -sS -m 10 -w '\n%{http_code}' -X "$method" "http://127.0.0.1:$PANEL_PORT$path" \
			-H 'Content-Type: application/json' -d "$payload") || {
			echo "soak: $method $path: сеть недоступна" >&2
			exit 1
		}
	else
		out=$(curl -sS -m 10 -w '\n%{http_code}' -X "$method" "http://127.0.0.1:$PANEL_PORT$path") || {
			echo "soak: $method $path: сеть недоступна" >&2
			exit 1
		}
	fi
	code=${out##*$'\n'}
	if [ "$code" -lt 200 ] || [ "$code" -ge 300 ]; then
		echo "soak: $method $path -> HTTP $code: ${out%$'\n'*}" >&2
		exit 1
	fi
}
api POST /api/servers "{\"name\":\"fix\",\"command\":[\"$WORK/testmcp\"]}"
api POST /api/sets "{\"name\":\"load\",\"servers\":[\"fix\"],\"open\":true,\"port\":$SET_PORT}"
api POST /api/sets/load/start

cat >"$WORK/driver.py" <<'PY'
import argparse, heapq, http.client, json, os, random, threading, time, urllib.request

ap = argparse.ArgumentParser()
ap.add_argument('--duration', type=float, required=True)
ap.add_argument('--workers', type=int, required=True)
ap.add_argument('--panel-workers', type=int, default=2)
ap.add_argument('--interval', type=float, required=True)
ap.add_argument('--set-port', type=int, required=True)
ap.add_argument('--panel-port', type=int, required=True)
ap.add_argument('--pprof-port', type=int, required=True)
ap.add_argument('--panel-pid', type=int, required=True)
ap.add_argument('--data-dir', required=True)
ap.add_argument('--work-dir', required=True)
ap.add_argument('--max-error-rate', type=float, default=0.0)
ap.add_argument('--max-rss-growth-mb', type=float, default=64.0)
ap.add_argument('--max-fd-growth', type=int, default=32)
ap.add_argument('--max-goroutine-growth', type=int, default=32)
ap.add_argument('--max-thread-growth', type=int, default=64)
ap.add_argument('--out', default='')
a = ap.parse_args()

lock = threading.Lock()
results = {}
stop = threading.Event()

def rec(key, ok, ms, detail=''):
    with lock:
        r = results.setdefault(key, {'lat': [], 'fail': 0, 'sample': ''})
        r['lat'].append(ms)
        if not ok:
            r['fail'] += 1
            if not r['sample'] and detail:
                r['sample'] = detail[:200]

class McpWorker(threading.Thread):
    def __init__(self, i):
        super().__init__(daemon=True)
        self.i = i
        self.conn = http.client.HTTPConnection('127.0.0.1', a.set_port, timeout=15)
        self.n = 0

    def request(self, key, payload, expect_error=False):
        hdrs = {'Content-Type': 'application/json', 'Accept': 'application/json, text/event-stream'}
        data = json.dumps(payload)
        t0 = time.perf_counter()
        try:
            self.conn.request('POST', '/mcp', body=data, headers=hdrs)
            r = self.conn.getresponse()
            body = r.read()
            ms = (time.perf_counter() - t0) * 1000
            if r.status != 200:
                rec(key, False, ms, f'HTTP {r.status}: {body[:120]!r}')
                return
            text = body.decode('utf-8', 'replace')
            is_err = ('"error"' in text[:200]) or ('isError":true' in text)
            if expect_error:
                rec(key, is_err, ms, '' if is_err else 'expected error, got: ' + text[:160])
            else:
                ok = '"jsonrpc":"2.0"' in text and '"id"' in text and '"result"' in text and not is_err
                rec(key, ok, ms, '' if ok else text[:160])
        except Exception as e:
            ms = (time.perf_counter() - t0) * 1000
            rec(key, False, ms, repr(e))
            try:
                self.conn.close()
            except Exception:
                pass
            self.conn = http.client.HTTPConnection('127.0.0.1', a.set_port, timeout=15)

    def call_search(self):
        self.request('call/search_tools', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
            'params': {'name': 'search_tools', 'arguments': {'query': f'find symbol {self.n}'}}})

    def run(self):
        first = True
        while not stop.is_set():
            self.n += 1
            if first:
                first = False
                self.call_search()
                continue
            scenario = random.random()
            if scenario < 0.30:
                self.request('tools/list', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/list', 'params': {}})
            elif scenario < 0.48:
                self.request('call/list_commands', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
                    'params': {'name': 'list_commands', 'arguments': {'server': 'fix'}}})
            elif scenario < 0.68:
                self.request('call/echo', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
                    'params': {'name': 'invoke_command', 'arguments': {'server': 'fix', 'command_name': 'echo',
                        'parameters': {'text': f'load-{self.i}-{self.n}'}}}})
            elif scenario < 0.78:
                self.call_search()
            elif scenario < 0.88:
                self.request('call/fail-tool', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
                    'params': {'name': 'invoke_command', 'arguments': {'server': 'fix', 'command_name': 'fail',
                        'parameters': {}}}}, expect_error=True)
            elif scenario < 0.94:
                self.request('call/unknown-tool', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
                    'params': {'name': 'no_such_tool', 'arguments': {}}}, expect_error=True)
            else:
                self.request('call/unknown-server', {'jsonrpc': '2.0', 'id': self.n, 'method': 'tools/call',
                    'params': {'name': 'list_commands', 'arguments': {'server': 'ghost'}}}, expect_error=True)

class PanelWorker(threading.Thread):
    def __init__(self, i):
        super().__init__(daemon=True)
        self.i = i
        self.conn = http.client.HTTPConnection('127.0.0.1', a.panel_port, timeout=10)
        self.n = 0

    def run(self):
        paths = ['/api/sets', '/api/sets/load/servers', '/healthz', '/api/sets/load/logs?lines=20']
        while not stop.is_set():
            self.n += 1
            p = random.choice(paths)
            t0 = time.perf_counter()
            try:
                self.conn.request('GET', p)
                r = self.conn.getresponse()
                r.read()
                ms = (time.perf_counter() - t0) * 1000
                rec('panel ' + p.split('?')[0], r.status == 200, ms, '' if r.status == 200 else f'HTTP {r.status}')
            except Exception as e:
                ms = (time.perf_counter() - t0) * 1000
                rec('panel ' + p.split('?')[0], False, ms, repr(e))
                try:
                    self.conn.close()
                except Exception:
                    pass
                self.conn = http.client.HTTPConnection('127.0.0.1', a.panel_port, timeout=10)

def probe_mcp(timeout=20.0):
    payload = json.dumps({'jsonrpc': '2.0', 'id': 1, 'method': 'tools/list', 'params': {}})
    hdrs = {'Content-Type': 'application/json', 'Accept': 'application/json, text/event-stream'}
    deadline = time.time() + timeout
    last = ''
    while time.time() < deadline:
        conn = http.client.HTTPConnection('127.0.0.1', a.set_port, timeout=5)
        try:
            conn.request('POST', '/mcp', body=payload, headers=hdrs)
            r = conn.getresponse()
            body = r.read()
            if r.status == 200 and b'"result"' in body:
                return True
            last = f'HTTP {r.status}: {body[:160]!r}'
        except Exception as e:
            last = repr(e)
        finally:
            conn.close()
        time.sleep(0.25)
    print('soak: набор не ответил на tools/list: ' + last, flush=True)
    return False

def descendants(root_pid):
    kids = {}
    for name in os.listdir('/proc'):
        if not name.isdigit():
            continue
        try:
            data = open(f'/proc/{name}/stat', 'rb').read().decode('latin1')
            rp = data.rfind(')')
            rest = data[rp + 2:].split()
            ppid = int(rest[1])
            kids.setdefault(ppid, []).append(int(name))
        except Exception:
            pass
    out = []
    stack = [root_pid]
    while stack:
        p = stack.pop()
        for c in kids.get(p, []):
            out.append(c)
            stack.append(c)
    return out

def proc_stat(pid):
    try:
        status = open(f'/proc/{pid}/status').read()
        rss = threads = 0
        for line in status.splitlines():
            if line.startswith('VmRSS:'):
                rss = int(line.split()[1])
            elif line.startswith('Threads:'):
                threads = int(line.split()[1])
        fds = len(os.listdir(f'/proc/{pid}/fd'))
        return {'rss_kb': rss, 'threads': threads, 'fds': fds}
    except Exception:
        return None

def goroutines(port):
    try:
        with urllib.request.urlopen(f'http://127.0.0.1:{port}/debug/pprof/goroutine?debug=1', timeout=2) as r:
            first = r.readline().decode('utf-8', 'replace')
        return int(first.rsplit('total ', 1)[1].strip().split()[0])
    except Exception:
        return None

def dir_size(path):
    total = n = 0
    for root, dirs, files in os.walk(path):
        for f in files:
            try:
                total += os.path.getsize(os.path.join(root, f))
                n += 1
            except OSError:
                pass
    return total, n

def files_size(directory, prefix, suffix):
    total = n = 0
    try:
        for name in os.listdir(directory):
            if name.startswith(prefix) and name.endswith(suffix):
                try:
                    total += os.path.getsize(os.path.join(directory, name))
                    n += 1
                except OSError:
                    pass
    except OSError:
        pass
    return total, n

def file_size(path):
    try:
        return os.path.getsize(path)
    except OSError:
        return 0

def sample():
    has_panel = os.path.exists(f'/proc/{a.panel_pid}')
    pids = ([a.panel_pid] if has_panel else []) + descendants(a.panel_pid)
    rss_kb = fds = threads = alive_procs = 0
    for pid in pids:
        st = proc_stat(pid)
        if st:
            alive_procs += 1
            rss_kb += st['rss_kb']
            fds += st['fds']
            threads += st['threads']
    data_bytes, data_files = dir_size(a.data_dir)
    stats_dir = os.path.join(a.data_dir, 'sets', 'load', 'stats')
    stats_bytes, stats_files = dir_size(stats_dir)
    raw_bytes, raw_files = files_size(stats_dir, 'raw-', '.jsonl')
    query_bytes, query_files = files_size(stats_dir, 'queries-', '.jsonl')
    return {
        't': round(time.monotonic() - t0, 2),
        'alive': has_panel,
        'procs': alive_procs,
        'rss_mb': round(rss_kb / 1024.0, 2),
        'fds': fds,
        'threads': threads,
        'goroutines': goroutines(a.pprof_port),
        'data_bytes': data_bytes,
        'data_files': data_files,
        'stats_bytes': stats_bytes,
        'stats_files': stats_files,
        'raw_bytes': raw_bytes,
        'raw_files': raw_files,
        'query_bytes': query_bytes,
        'query_files': query_files,
        'panel_log': file_size(os.path.join(a.work_dir, 'panel.log')),
        'set_log': file_size(os.path.join(a.data_dir, 'sets', 'load', 'mcprig.log')),
        'testmcp_log': file_size(os.path.join(a.data_dir, 'sets', 'load', 'serverlogs', 'fix.log')),
    }

if not probe_mcp():
    raise SystemExit(2)

threads = [McpWorker(i) for i in range(a.workers)] + [PanelWorker(i) for i in range(a.panel_workers)]
# Длительность отсчитывается от старта нагрузки, а не от probe_mcp: иначе
# короткий прогон тратит бюджет на ожидание готовности набора.
t0 = time.monotonic()
# Базовая выборка снимается до старта воркеров: гарантированные вызовы
# search_tools в начале запуска обязаны попасть в рост queries-*.jsonl.
samples = [sample()]
for t in threads:
    t.start()
while True:
    now = time.monotonic() - t0
    if now >= a.duration:
        break
    time.sleep(max(0.05, min(a.interval, a.duration - now)))
    if time.monotonic() - t0 < a.duration:
        samples.append(sample())
stop.set()
for t in threads:
    t.join(timeout=30)
search_calls = len(results.get('call/search_tools', {}).get('lat', []))
if search_calls > 0:
    # Писатель History асинхронный: последние строки queries-*.jsonl
    # доезжают из очереди уже после остановки воркеров. Ждём settle до ~2с,
    # чтобы финальный sample видел их, а проверка роста осталась строгой.
    stats_dir = os.path.join(a.data_dir, 'sets', 'load', 'stats')
    deadline = time.monotonic() + 2.0
    prev = files_size(stats_dir, 'queries-', '.jsonl')
    stable_since = None
    while time.monotonic() < deadline:
        time.sleep(0.1)
        cur = files_size(stats_dir, 'queries-', '.jsonl')
        if cur == prev:
            if stable_since is None:
                stable_since = time.monotonic()
            elif time.monotonic() - stable_since >= 0.3:
                break
        else:
            prev = cur
            stable_since = None
samples.append(sample())
elapsed = max(0.001, time.monotonic() - t0)

def pct(vals, p):
    if not vals:
        return None
    k = max(0, min(len(vals) - 1, int(round((p / 100.0) * (len(vals) - 1)))))
    return round(vals[k], 2)

scenarios = {}
total_requests = total_failures = 0
lat_lists = []
for key, st in sorted(results.items()):
    lats = sorted(st['lat'])
    n, f = len(lats), st['fail']
    total_requests += n
    total_failures += f
    scenarios[key] = {
        'count': n,
        'failures': f,
        'error_rate': round(f / n, 6) if n else None,
        'p50_ms': pct(lats, 50),
        'p95_ms': pct(lats, 95),
        'p99_ms': pct(lats, 99),
        'max_ms': round(max(lats), 2) if lats else None,
        'sample_failure': st['sample'] or None,
    }
    if lats:
        lat_lists.append(lats)
merged = list(heapq.merge(*lat_lists)) if lat_lists else []

warmup = min(2.0, max(0.3, a.duration * 0.2))
# Последняя выборка — финальная точка сравнения, а не baseline: на короткой
# длительности другого семпла после warmup может не быть.
base = next((s for s in samples[:-1] if s['t'] >= warmup), samples[0])
last = samples[-1]

def delta(a0, b0):
    if a0 is None or b0 is None:
        return None
    return round(b0 - a0, 2)

leaks = []
if delta(base['rss_mb'], last['rss_mb']) is not None and last['rss_mb'] - base['rss_mb'] > a.max_rss_growth_mb:
    leaks.append(f"RSS +{last['rss_mb'] - base['rss_mb']:.2f} MB > порога {a.max_rss_growth_mb} MB")
if last['fds'] - base['fds'] > a.max_fd_growth:
    leaks.append(f"fd +{last['fds'] - base['fds']} > порога {a.max_fd_growth}")
if last['threads'] - base['threads'] > a.max_thread_growth:
    leaks.append(f"threads +{last['threads'] - base['threads']} > порога {a.max_thread_growth}")
if base['goroutines'] is not None and last['goroutines'] is not None and \
        last['goroutines'] - base['goroutines'] > a.max_goroutine_growth:
    leaks.append(f"goroutines +{last['goroutines'] - base['goroutines']} > порога {a.max_goroutine_growth}")

errors = []
max_fail = int(a.max_error_rate * total_requests)
if total_requests == 0:
    errors.append('выполнено 0 запросов — нагрузка не пошла')
elif total_failures > max_fail:
    errors.append(f"ошибок {total_failures} при пороге {max_fail} (error_rate {a.max_error_rate})")
dead = [s['t'] for s in samples if not s['alive']]
if dead:
    errors.append(f"процесс панели умер на t={dead[0]} с")
query_growth = last['query_bytes'] - base['query_bytes']
if search_calls == 0:
    errors.append('search_tools не вызывался ни разу (0 вызовов) — soak не проверил поиск')
elif query_growth <= 0:
    errors.append(
        f"search_tools вызван {search_calls} раз, но журнал queries-*.jsonl не вырос: "
        f"{base['query_bytes']}->{last['query_bytes']} байт "
        f"(files {base['query_files']}->{last['query_files']})"
    )

report = {
    'duration_s': round(elapsed, 2),
    'workers': a.workers,
    'panel_workers': a.panel_workers,
    'interval_s': a.interval,
    'total_requests': total_requests,
    'rps': round(total_requests / elapsed, 1),
    'total_failures': total_failures,
    'error_rate': round(total_failures / total_requests, 6) if total_requests else None,
    'latency_ms': {
        'p50': pct(merged, 50),
        'p95': pct(merged, 95),
        'p99': pct(merged, 99),
        'max': round(max(merged), 2) if merged else None,
    },
    'scenarios': scenarios,
    'metrics': {
        'samples': len(samples),
        'baseline_t': base['t'],
        'final_t': last['t'],
        'procs_end': last['procs'],
        'rss_mb': {'start': base['rss_mb'], 'end': last['rss_mb'], 'growth': delta(base['rss_mb'], last['rss_mb'])},
        'fds': {'start': base['fds'], 'end': last['fds'], 'max': max(s['fds'] for s in samples),
                'growth': last['fds'] - base['fds']},
        'threads': {'start': base['threads'], 'end': last['threads'],
                    'growth': last['threads'] - base['threads']},
        'goroutines': {'start': base['goroutines'], 'end': last['goroutines'],
                       'growth': delta(base['goroutines'], last['goroutines'])},
        'files_bytes': {
            'data': {'start': base['data_bytes'], 'end': last['data_bytes'], 'growth': last['data_bytes'] - base['data_bytes'],
                     'files': last['data_files']},
            'stats': {'start': base['stats_bytes'], 'end': last['stats_bytes'], 'growth': last['stats_bytes'] - base['stats_bytes'],
                      'files': last['stats_files']},
            'raw': {'start': base['raw_bytes'], 'end': last['raw_bytes'], 'growth': last['raw_bytes'] - base['raw_bytes'],
                    'files': last['raw_files']},
            'queries': {'start': base['query_bytes'], 'end': last['query_bytes'],
                        'growth': last['query_bytes'] - base['query_bytes'], 'files': last['query_files']},
            'panel_log': {'start': base['panel_log'], 'end': last['panel_log'],
                          'growth': last['panel_log'] - base['panel_log']},
            'set_log': {'start': base['set_log'], 'end': last['set_log'], 'growth': last['set_log'] - base['set_log']},
            'testmcp_log': {'start': base['testmcp_log'], 'end': last['testmcp_log'],
                            'growth': last['testmcp_log'] - base['testmcp_log']},
        },
    },
    'leaks': leaks,
    'errors': errors,
    'verdict': 'OK' if not leaks and not errors else 'FAIL',
}

lat = report['latency_ms']
fm = report['metrics']['files_bytes']
print(f"SOAK {report['verdict']}: duration={report['duration_s']}s workers={a.workers} requests={total_requests} "
      f"rps={report['rps']} failures={total_failures} error_rate={report['error_rate']}")
print(f"latency_ms p50={lat['p50']} p95={lat['p95']} p99={lat['p99']} max={lat['max']}")
print(f"procs={last['procs']} rss_mb={base['rss_mb']}->{last['rss_mb']} "
      f"(+{delta(base['rss_mb'], last['rss_mb'])} MB) fds={base['fds']}->{last['fds']} "
      f"threads={base['threads']}->{last['threads']} goroutines={base['goroutines']}->{last['goroutines']}")
print(f"files_bytes data={base['data_bytes']}->{last['data_bytes']} (+{last['data_bytes'] - base['data_bytes']})")
print(f"data_bytes {base['data_bytes']}->{last['data_bytes']} (+{last['data_bytes'] - base['data_bytes']}) "
      f"raw {base['raw_bytes']}->{last['raw_bytes']} queries {base['query_bytes']}->{last['query_bytes']} "
      f"set_log={last['set_log']} panel_log={last['panel_log']}")
for item in leaks:
    print('LEAK:', item)
for item in errors:
    print('ERROR:', item)
if a.out:
    os.makedirs(os.path.dirname(os.path.abspath(a.out)), exist_ok=True)
    with open(a.out, 'w') as f:
        json.dump(report, f, ensure_ascii=False, indent=2)
    print('report:', a.out)
if leaks or errors:
    raise SystemExit(1)
PY

rc=0
python3 "$WORK/driver.py" \
	--duration "$DURATION" --workers "$WORKERS" --panel-workers "$PANEL_WORKERS" \
	--interval "$INTERVAL" --set-port "$SET_PORT" --panel-port "$PANEL_PORT" \
	--pprof-port "$PPROF_PORT" --panel-pid "$PANEL_PID" --data-dir "$WORK/data" \
	--work-dir "$WORK" --max-error-rate "$MAX_ERROR_RATE" \
	--max-rss-growth-mb "$MAX_RSS_GROWTH_MB" --max-fd-growth "$MAX_FD_GROWTH" \
	--max-goroutine-growth "$MAX_GOROUTINE_GROWTH" --max-thread-growth "$MAX_THREAD_GROWTH" \
	--out "$OUT" || rc=$?
if [ "$rc" -ne 0 ]; then
	echo "soak: провал (rc=$rc)" >&2
	tail -10 "$WORK/panel.log" >&2 || true
fi
exit "$rc"
