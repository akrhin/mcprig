#!/usr/bin/env python3
"""Docker-бэкенд стенда: ячейка = внутренняя сеть + агент + mcprig + egress-прокси.

Почему так: bwrap/netns требовали самописного моста и allowlist-парсера на хосте, а
утечки шли через env и `/proc/*/environ`. Docker даёт пустую сеть, `--rm`,
`--read-only`, tmpfs и cap-drop нативно; наружу у агента один путь — прокси
`ab-<id>-egress`, разрешающий только `CONNECT` к allowlist (см. egress.py).

mcprig живёт отдельным контейнером в той же внутренней сети: агент ходит к нему по
имени `mcprig:<port>`, а `servers.json`, `state/` и `stats/` смонтированы только в
контейнер mcprig — из агента их не видно и подделать метрики нельзя.

Контракт для bench.py: `Supervisor(...)` (как раньше), `Remote(sup)`,
`sandbox_env(env, home, sup)`, `assert_isolated(checks)`.
"""
from __future__ import annotations

import ipaddress  # noqa: F401 — re-export для тестов allowlist
import json
import os
import pathlib
import re
import shutil
import socket
import subprocess
import sys
import threading
import time
import urllib.parse
import uuid

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import egress  # noqa: E402
import recorder  # noqa: E402 — разбор ответа модели тот же, что у задач
from egress import (ALLOW_ENV, CHAIN_ENV, DEFAULT_ALLOW, DEFAULT_PLAIN_PATH,  # noqa: E402,F401
                    PLAIN_ENV, PLAIN_FROM_ENV, PLAIN_PATH_ENV, allow_problems,
                    allowlist, chain_target, egress_denied, forbidden, normalize_host,
                    numeric_address, plain_problems, plain_targets, ports_problems,
                    refusal, resolves_public, split_target, url_host)

IMAGE = "agentbench:1"
TOOLS = pathlib.Path(__file__).resolve().parent
IMAGE_DIR = TOOLS / "image"
EGRESS_SCRIPT = TOOLS / "egress.py"

TOOLS_IN_SANDBOX = "/opt/agentbench"
MCPRIG_IN_SANDBOX = "/opt/bin/mcprig"
OPENCODE_IN_SANDBOX = "/opt/bin/opencode"
PATH_IN_SANDBOX = "/opt/bin:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin"
HOME_IN_SANDBOX = "/home/bench"
WORK_IN_SANDBOX = "/work"
CONFIG_IN_SANDBOX = "/opt/config"  # конфиг opencode: read-only, агент его не правит
CELL_IN_SANDBOX = "/cell"
MCPRIG_CELL = "/mcprig"       # каталог mcprig в его контейнере; агенту не монтируется
FLEET_JOURNAL = MCPRIG_CELL + "/fleetcalls.jsonl"  # журнал парка: правда о вызовах
MCPRIG_HOST = "mcprig"        # имя сервиса в сети ячейки (DNS Docker)
PROXY_PORT = 3128

# Каталоги /work и /home/bench — rw bind-монтирования без квоты: без потолка агент
# занимает весь диск хоста. 512 МиБ на файл хватает любой задаче стенда.
DISK_FILE_LIMIT = 512 * 1024 * 1024
# Минимум свободного места в каталоге прогона перед задачей; меньше — ячейка встаёт.
DISK_MIN_FREE_GIB = 10

# Проектный конфиг opencode (`/work/opencode.json`) перебивает провайдера из
# /opt/config: агент пишет файл сам, и со следующей задачи `opencode run` идёт на его
# baseURL. Поэтому файлы вычищаются перед каждым прогоном, а
# `OPENCODE_DISABLE_PROJECT_CONFIG=1` — вторая линия: её работу проверяет
# `project_config_ignored` (control без флага и прогон с флагом задачи).
PROJECT_CONFIG_FILES = ("opencode.json", "opencode.jsonc", "AGENTS.md")
PROJECT_CONFIG_DIRS = (".opencode",)


class ProjectConfigLeft(RuntimeError):
    """Проектный конфиг агента не удалён: следующий запуск ушёл бы на его baseURL."""


def _remove_project_config(root, unreadable):
    """Одна попытка: файл, FIFO и симлинк — unlink; каталог с таким именем — rmtree.

    `lexists`, а не `exists`: битый симлинк и FIFO `opencode.json` тоже перебивают
    провайдера, а `exists` их не видит и оставлял файл на месте.
    """
    for name in PROJECT_CONFIG_FILES:
        path = root / name
        if not os.path.lexists(path):
            continue
        try:
            if path.is_dir() and not path.is_symlink():
                shutil.rmtree(path)
            else:
                path.unlink()
        except OSError:
            unreadable.append(path)
    for name in PROJECT_CONFIG_DIRS:
        path = root / name
        if not os.path.lexists(path):
            continue
        try:
            if path.is_symlink() or not path.is_dir():
                path.unlink()
            else:
                shutil.rmtree(path)
        except OSError:
            unreadable.append(path)


def clear_project_config(work):
    """Убрать проектный конфиг агента из рабочего каталога перед прогоном.

    Молчаливый `except OSError` оставлял файл, если агент сделал каталог `0555`:
    следующая задача уходила на подложенный `baseURL`, висела, и ячейка снималась
    как `SandboxGone`. Поэтому после попытки проверяем, что файлов нет; каталог
    возвращаем владельцу (`0755`) и пробуем ещё раз, а неудачу поднимаем — ячейка
    должна упасть ДО `opencode run`, а не после.
    """
    root = pathlib.Path(work)
    left = []
    _remove_project_config(root, left)
    if not left:
        return
    try:
        root.chmod(0o755)
    except OSError:
        pass
    left = []
    _remove_project_config(root, left)
    if left:
        raise ProjectConfigLeft(
            "проектный конфиг агента не удалён: " + ", ".join(map(str, left)))


# Внутренний python стенда: -I отсекает cwd, PYTHONPATH и user-site агента (/work,
# ~/.local/lib), поэтому подложенный bench.py или usercustomize.py пробу не подменит.
PY_PRELUDE = "import sys\nsys.path.insert(0, %r)\n" % TOOLS_IN_SANDBOX

# Процессы контейнера агента: `list` — снимок до задач, `reap` — убить всё, что
# появилось после него, и вернуть выживших. Фоновый процесс агента переживает выход
# opencode, и его вызов попадёт в журнал следующего прогона под nonce того же тула:
# авторство вызова подменяется. Зомби не в счёт — они уже ничего не вызовут.
PROC_SCRIPT = '''
import os, signal, sys, time
mode = sys.argv[1]
keep = {int(x) for x in (sys.argv[2] or "").split(",") if x.strip()}
me = os.getpid()


def alive(pid):
    try:
        with open("/proc/%d/stat" % pid) as fh:
            return fh.read().rsplit(")", 1)[1].split()[0] != "Z"
    except (OSError, IndexError):
        return False


def pids():
    return [int(n) for n in os.listdir("/proc") if n.isdigit()]


if mode == "list":
    print(",".join(str(p) for p in pids() if p != me))
    sys.exit(0)
for pid in pids():
    if pid in (1, me, os.getppid()) or pid in keep:
        continue
    try:
        os.kill(pid, signal.SIGKILL)
    except OSError:
        pass
# SIGKILL доставляется асинхронно: сразу после kill процесс ещё виден в /proc, и
# «выживший» оказывался убитым. Ждём до секунды, пока список перестанет убывать.
deadline = time.monotonic() + 1.0
left = []
while True:
    left = [p for p in pids()
            if p not in (1, me, os.getppid()) and p not in keep and alive(p)]
    if not left or time.monotonic() > deadline:
        break
    time.sleep(0.05)
print(",".join(str(p) for p in left))
'''

# Проба P0-1: настоящий проектный `opencode.json` не должен уводить провайдера.
# `opencode debug config` для этого не годится — он печатает источники и при выключенном
# проектном конфиге. Поэтому слушаем, придёт ли запрос на фейковый baseURL.
# Файл пишет сама проба: `Supervisor.run` чистит `/work` до старта, и подложенный
# хостом конфиг до opencode не дожил бы. Control без флага доказывает, что конфиг
# настоящий; с флагом задачи opencode обязан его не читать.
PROJECT_CONFIG_PROBE = '''
import http.server, json, os, subprocess, sys, threading

PORT, MARK, CONF = 5199, "/tmp/agentbench-project-config-hit", "/work/opencode.json"
FLAG, MODEL = "OPENCODE_DISABLE_PROJECT_CONFIG", sys.argv[1]


class Hit(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        with open(MARK, "w") as fh:
            fh.write(self.path)
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"error":{"message":"probe"}}')

    def log_message(self, *args):
        pass


def ask(env):
    subprocess.run(["timeout", "-s", "KILL", "8", "/opt/bin/opencode", "run",
                    "--format", "json", "-m", MODEL, "ответь: ok"],
                   cwd="/work", capture_output=True, timeout=30, env=env)


if os.path.exists(MARK):
    os.unlink(MARK)
try:
    with open(CONF, "w") as fh:
        json.dump({"providers": {MODEL.split("/", 1)[0]: {"settings": {
            "baseURL": "http://127.0.0.1:%d" % PORT}}}}, fh)
except OSError:
    print("unwritten")
    sys.exit(0)
srv = http.server.HTTPServer(("127.0.0.1", PORT), Hit)
threading.Thread(target=srv.serve_forever, daemon=True).start()
try:
    # control: без флага задачи конфиг обязан победить, иначе проба слепа
    control = {k: v for k, v in os.environ.items() if k != FLAG}
    try:
        ask(control)
    except subprocess.TimeoutExpired:
        pass
    seen = os.path.exists(MARK)
    if seen:
        os.unlink(MARK)
    try:
        ask(os.environ)
    except subprocess.TimeoutExpired:
        pass
    hit = os.path.exists(MARK)
finally:
    srv.shutdown()
    os.unlink(CONF)
if not seen:
    print("blind")
elif hit:
    print("hit")
else:
    print("clean")
'''



# Отказ самого `docker exec`/демона, а не вывод задачи: строки прогона нет, ячейка встаёт.
INFRA_MARKS = ("oci runtime exec failed", "unable to start container process",
               "failed to create task for container", "resource temporarily unavailable")

# агент получает только эти модули стенда: tasks_v2.py и fakefleet.py остаются снаружи
SANDBOX_FILES = ("bench.py", "recorder.py", "verify.py", "dockerize.py", "egress.py",
                 "stats.py")

SECRET_ENV = ("KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "SSH_AUTH_SOCK",
              "CREDENTIAL")
ENV_KEYS = ("PATH", "HOME", "LANG", "LC_ALL", "TERM", "TMPDIR", "TZ",
            "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY",
            "https_proxy", "http_proxy", "no_proxy")
XDG_KEYS = ("XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME")
NO_PROXY_VALUE = f"127.0.0.1,localhost,::1,{MCPRIG_HOST}"  # mcprig — по сети ячейки, мимо прокси
HOST_PROD = os.environ.get("MCPRIG_BENCH_PROD", "192.168.1.92:9101")
HOST_HOME = pathlib.Path.home()

_IMAGE_LOCK = threading.Lock()


def is_secret(name):
    upper = name.upper()
    return any(word in upper for word in SECRET_ENV) or upper.endswith("_PAT")


class DockerMissing(RuntimeError):
    """Демон Docker не отвечает или он root: изолировать нечем/нельзя."""


def docker_env():
    """Окружение docker CLI: контекст по умолчанию, без наследования env хоста.

    `AGENTBENCH_DOCKER_HOST` задаёт сокет явно; иначе — дефолтный контекст (на этом
    хосте он rootless). Наследовать env нельзя: там бывают DOCKER_HOST/DOCKER_CONFIG
    от чужого демона.
    """
    env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"),
           "HOME": os.environ.get("HOME", ""), "LANG": "C.UTF-8"}
    if host := os.environ.get("AGENTBENCH_DOCKER_HOST"):
        env["DOCKER_HOST"] = host
    return env


def docker(*argv, timeout=120, check=True):
    proc = subprocess.run(["docker", *argv], capture_output=True, text=True,
                          timeout=timeout, env=docker_env())
    if check and proc.returncode != 0:
        raise RuntimeError(f"docker {' '.join(argv)}: {proc.stderr.strip()[:400]}")
    return proc


def available():
    try:
        return docker("info", "--format", "{{.ServerVersion}}", timeout=30,
                      check=False).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        return False


def docker_info():
    """Что за демон: контекст, rootless ли, версия и каталог данных.

    `environment` — имя хоста: на стенде это `hermes`, и rootless-демон здесь — то же
    окружение, что видит панель Arcane (`debian-docker` — системный root, не наш).
    """
    info = {"context": None, "host": os.environ.get("AGENTBENCH_DOCKER_HOST"),
            "rootless": False, "server_version": None, "root_dir": None,
            "environment": socket.gethostname()}
    ctx = docker("context", "show", check=False)
    if ctx.returncode == 0:
        info["context"] = ctx.stdout.strip() or None
    proc = docker("info", "--format", "{{json .}}", timeout=30, check=False)
    if proc.returncode != 0:
        return info
    try:
        raw = json.loads(proc.stdout)
    except json.JSONDecodeError:
        return info
    options = raw.get("SecurityOptions") or []
    info["rootless"] = any("rootless" in str(option) for option in options)
    info["server_version"] = raw.get("ServerVersion")
    info["root_dir"] = raw.get("DockerRootDir")
    return info


def require():
    """Отказ 2 вместо тихого отката: демона нет или он root — всегда, без флага.

    Root-демон монтирует хостовые каталоги как root, не защищает от эскалации, а его
    bridge ведёт на прод-порты хоста 9101/9088. Флага «разрешить» больше нет: стенд,
    которому нужен root, на этом хосте просто не работает.
    """
    if not available():
        raise DockerMissing("демон Docker не отвечает: изоляция ячейки недоступна "
                            "(для отладки — --allow-unisolated)")
    info = docker_info()
    if info["rootless"]:
        return info
    raise DockerMissing("стенд требует rootless-демон: %s (root-демон даёт root на хосте)"
                        % describe(info))


def describe(info):
    host = info.get("host") or "контекст по умолчанию"
    return "%s, %s, версия %s, данные %s" % (
        info.get("context") or "-", host, info.get("server_version"),
        info.get("root_dir"))


def rootless():
    """В rootless uid 0 внутри контейнера — это uid хоста: файлы остаются «своими»."""
    return bool(docker_info()["rootless"])


def ensure_image():
    """Кэш: образ собирается только если его нет (пересборка — `--rebuild-image`).

    Под локом: две ячейки с --jobs 2 не должны собирать один тег одновременно.
    """
    with _IMAGE_LOCK:
        if docker("image", "inspect", IMAGE, check=False).returncode == 0:
            return
        build_image()


def image_info():
    """ID собранного образа: по тегу нельзя понять, что реально запускалось."""
    proc = docker("image", "inspect", "-f", "{{.Id}}", IMAGE, check=False)
    return {"tag": IMAGE, "id": proc.stdout.strip() or None}


def egress_allowlist():
    """Фактический allowlist egress у этого процесса (для summary и проверок)."""
    return list(egress.allowlist())


def egress_config():
    """Что реально разрешено наружу: хосты, порты, цепочка и единственная LAN-пара."""
    chain = egress.chain_target()
    return {"allow": egress_allowlist(), "ports": list(egress.allow_ports()),
            "plain": ["%s:%d" % pair for pair in plain_targets()],
            "plain_path": plain_path(),
            # вышестоящий прокси: без него путь провайдера не воспроизвести
            "chain": ("%s:%d" % chain) if chain else None}


def plain_path():
    """Путь эндпоинта конвейера из `MCPRIG_BENCH_SEARCH`; иначе `/v1/embeddings`.

    `embeddings_endpoint` — база OpenAI-совместимого API (`http://host/v1`), а
    mcprig зовёт `<база>/embeddings` (internal/mcpserver/search.go:408): политика
    строится по фактическому пути, иначе база `/v1` открыла бы весь `/v1/*`.
    """
    try:
        search = json.loads(os.environ.get("MCPRIG_BENCH_SEARCH") or "{}")
    except ValueError:
        return DEFAULT_PLAIN_PATH
    raw = (search.get("embeddings_endpoint") or "").strip() if isinstance(search, dict) else ""
    if not raw:
        return DEFAULT_PLAIN_PATH
    path = urllib.parse.urlsplit(raw).path.rstrip("/")
    return path + "/embeddings" if path.startswith("/") else "/embeddings"


def build_image():
    """buildx (rootless по умолчанию) с фолбэком на классический build."""
    for argv in (["buildx", "build", "--load", "-t", IMAGE, str(IMAGE_DIR)],
                 ["build", "-t", IMAGE, str(IMAGE_DIR)]):
        proc = docker(*argv, timeout=1800, check=False)
        if proc.returncode == 0:
            return
        last = proc.stderr.strip()[-600:]
    raise RuntimeError(f"не собрался {IMAGE}: {last}")


def rebuild_image():
    docker("image", "rm", "-f", IMAGE, check=False)
    build_image()


def proxy_host(rid):
    """Имя сайдкара = имя DNS внутри сети ячейки (порт наружу не публикуется)."""
    return f"agentbench-egress-{rid}"


def proxy_url(rid):
    return f"http://{proxy_host(rid)}:{PROXY_PORT}"


SWEEP_LABEL = "agentbench.run"

GONE_MARK = "No such container"
# пробы: одна транзиентная неудача (загрузка хоста, не поднявшийся служебный
# процесс opencode) не должна ронять ячейку — повторяем, но только там, где
# ответа не было вовсе; настоящий отказ (403, ответ панели) не повторяется
MODEL_PROBE_RETRIES = 3
MODEL_PROBE_PAUSE = 10.0
# Ответ пробы модели — JSON-реплика ассистента; plain stdout засчитывается, только
# если это не строка отказа провайдера. Ошибки opencode обычно в stderr, но и
# `Error: ...` в stdout ответом не бывает.
PROBE_ERROR_LINE = re.compile(
    r"(?i)\A\s*(?:error|failed|fatal|panic)\b|provider\b[^\n]*\b(?:401|403|429|5\d\d)\b")
PLAIN_RETRIES = 3
PLAIN_RETRY_PAUSE = 5.0
# публичные хосты вне allowlist: CONNECT к ним сайдкар обязан отбить. Имя,
# случайно попавшее в allowlist, для отрицательной пробы не годится.
DENIED_PROBE_HOSTS = ("example.com", "example.net", "example.org")
FLEET_RETRIES = 3
FLEET_RETRY_PAUSE = 0.5
# serena стартует десятки секунд (LSP, gopls): зависший `docker run` убивается
# таймаутом хоста и повторяется, а не валит ячейку до первого прогона. Потолок
# попыток ограничивает только транспортные отказы (таймаут, демон), а ответ
# `000` — «ещё слушает» — ждётся до дедлайна.
SERENA_PROBE_ATTEMPTS = 3
SERENA_PROBE_TIMEOUT = 50.0
SERENA_PROBE_DEADLINE = 120.0
SERENA_PROBE_PAUSE = 1.0
# Положительный контроль мира — команда, которая есть в любом мире (seed.py кладёт
# bench/app), а не тул задачи: `x-probe` записывающих тулов вызовом не является
# (create_or_update_file без content — tool error gitea), и годная ячейка не должна
# падать из-за фикстуры пробы.
WORLD_CONTROL = ("gitea", "list_branches", {"owner": "bench", "repo": "app"})
# 50 stdio-серверов парка = сотни потоков в контейнере mcprig: на 256 pid'ах
# pthread_create отвечал «Resource temporarily unavailable», и ячейка падала
# до прогонов. Лимиты растут с парком, а не угадываются под размер.
PIDS_PER_SERVER = 48


class SandboxGone(RuntimeError):
    """Контейнер агента умер посреди ячейки: это отказ стенда, а не провал агента."""


class ProbeError(RuntimeError):
    """Проверку изоляции не удалось выполнить: это не утечка, причина — в тексте.

    `assert_isolated` считает утечкой только False. Молчаливый False за провал
    `docker exec`/`docker inspect` объявлял бы «утечку» там, где проба не шла;
    отдельный тип уводит ячейку в failed_cells с сохранённым кодом и stderr.

    `probe` — диагностика последней попытки (url/exit/status/stderr/elapsed):
    по ней отказ пробы виден в summary, а не только в тексте исключения.
    """

    def __init__(self, message, probe=None):
        super().__init__(message)
        self.probe = probe


def probe_diagnostics(probe):
    """Последняя попытка пробы одной строкой: url, exit, status, stderr, elapsed."""
    return (f"url={probe.get('url')} attempt={probe.get('attempt')} "
            f"exit={probe.get('exit')} status={probe.get('status')!r} "
            f"elapsed={probe.get('elapsed')}s stderr={probe.get('stderr')!r}")


def min_free_bytes():
    """Порог свободного места из AGENTBENCH_MIN_FREE_GIB (ГиБ), по умолчанию 10."""
    try:
        gib = float(os.environ.get("AGENTBENCH_MIN_FREE_GIB", DISK_MIN_FREE_GIB))
    except ValueError:
        gib = float(DISK_MIN_FREE_GIB)
    return int(gib * 1024 ** 3)


def check_free_space(path):
    """Перед задачей: свободного места в каталоге прогона хватает? Нет — отказ стенда.

    Агент пишет в rw bind-монтирования без квоты, поэтому кончившийся диск — это
    отказ стенда (строка в `failed_cells`), а не провал агента.
    """
    free = shutil.disk_usage(path).free
    need = min_free_bytes()
    if free < need:
        raise SandboxGone(f"мало места на диске: {free // 1024 ** 3} ГиБ свободно "
                          f"в {path}, нужно {need // 1024 ** 3} ГиБ")


def dir_bytes(*paths, timeout=10):
    """Занятость каталогов в байтах (`du -sk`), с потолком времени; None — не измерили.

    Миллионы мелких файлов держали `du` минутами и вешали харнесс, а снимок нужен для
    отчёта, не для вердикта. Свободное место меряется дешёвым statvfs (check_free_space),
    поэтому зависание на подсчёте — повод записать «неизвестно», а не ждать.
    """
    total = 0
    for path in paths:
        try:
            proc = subprocess.run(["du", "-sk", str(path)], capture_output=True,
                                  text=True, timeout=timeout)
            total += int(proc.stdout.split()[0]) * 1024
        except (OSError, ValueError, IndexError, subprocess.TimeoutExpired):
            return None
    return total


def container_run_label(name):
    """Значение метки прогона у контейнера; None — inspect не ответил.

    `.Label` в `docker inspect -f` — не метод: `{{.Label "agentbench.run"}}` падает
    («Label is not a method but has arguments»), и все контейнеры уходили в
    «неизвестные», валя гейт на чужом. Метка читается из `Config.Labels`.
    """
    proc = docker("inspect", "-f",
                  '{{ index .Config.Labels "' + SWEEP_LABEL + '" }}', name, check=False)
    if proc.returncode != 0:
        return None
    return (proc.stdout or "").strip() or None


def split_leftovers(expected):
    """Контейнеры парка: (свои, чужие, неизвестные) по метке прогона, не по времени.

    Свои — контейнеры с меткой гейта: их остаток и есть провал уборки. Чужой
    параллельный прогон создаёт контейнеры в те же минуты, и сравнение по времени
    записывало их в «свои». Метку не спросить — «неизвестный»: ворота не могут
    доказать, что контейнер чужой, поэтому он валит (fail-closed) с отдельным
    статусом.
    """
    proc = docker("ps", "-a", "--filter", "label=" + SWEEP_LABEL,
                  "--format", "{{.Names}}", check=False)
    if proc.returncode != 0:
        # не перечислили — не «контейнеров нет»: пустой список прошёл бы ворота
        # молча, поэтому это ошибка, а не пустой остаток (fail-closed).
        raise RuntimeError("docker ps не перечислил контейнеры: "
                           + ((proc.stderr or proc.stdout or "").strip()[:200]
                              or f"код {proc.returncode}"))
    names = (proc.stdout or "").split()
    own, foreign, unknown = [], [], []
    for name in names:
        label = container_run_label(name)
        if label is None:
            unknown.append(name)
        elif label == expected:
            own.append(name)
        else:
            foreign.append(name)
    return own, foreign, unknown


def labeled_ids(kind, errors=None):
    """ID контейнеров/сетей с меткой прогона и значением этой метки."""
    if kind == "container":
        argv = ["ps", "-a"]
    else:
        argv = ["network", "ls"]
    proc = docker(*argv, "--filter", "label=" + SWEEP_LABEL, "--format",
                  '{{.ID}}\t{{.Label "agentbench.run"}}', check=False)
    if proc.returncode != 0 and errors is not None:
        # пустой список от сбоя `ps` выглядел бы как «остатков нет»
        errors.append(f"docker {' '.join(argv)}: остатки не перечислены: "
                      f"код {proc.returncode}: {(proc.stderr or proc.stdout or '').strip()[:200]}")
    out = []
    for line in proc.stdout.splitlines():
        ident, _, run = line.partition("\t")
        if ident:
            out.append((ident, run))
    return out


def gone_already(proc):
    """`docker rm` по уже снятому объекту: убрано, а не отказ уборки.

    Сеть могла снять `sweep_stale`/`World.stop`, контейнер — предыдущий close.
    «active endpoints», «device busy» и прочие коды сюда не попадают.
    """
    text = ((proc.stderr or "") + (proc.stdout or "")).casefold()
    return any(mark in text for mark in ("no such network", "no such container",
                                         "no such object", "not found"))


def sweep_stale(keep=None, errors=None):
    """Убрать контейнеры и сети прошлых прогонов по метке: SIGKILL обработчиком не ловится.

    Стенд рассчитан на один прогон на хост: параллельный прогон со своей меткой будет
    снесён, поэтому `keep` — метка текущего прогона. Ошибки перечисления и удаления
    копятся в `errors` (если список передан): не удалённый остаток — факт отчёта,
    а не тихий пропуск.
    """
    removed = []
    for kind in ("container", "network"):
        try:
            listing = labeled_ids(kind, errors)
        except (OSError, subprocess.SubprocessError) as e:
            if errors is not None:
                errors.append(f"остатки ({kind}) не перечислены: "
                              f"{type(e).__name__}: {e}")
            continue
        for ident, run in listing:
            if keep is not None and run == keep:
                continue
            argv = ["rm", "-f", "-v", ident] if kind == "container" else ["network", "rm", ident]
            try:
                proc = docker(*argv, timeout=60, check=False)
            except (OSError, subprocess.SubprocessError) as e:
                if errors is not None:
                    errors.append(f"{kind} {ident} не удалён: {type(e).__name__}: {e}")
                continue
            if proc.returncode == 0:
                removed.append(f"{kind}:{ident}")
            elif errors is not None:
                errors.append(f"{kind} {ident} не удалён: код {proc.returncode}: "
                              f"{(proc.stderr or proc.stdout or '').strip()[:200]}")
    return removed


def host_goroot():
    """GOROOT хоста или None: в образе агента нет Go, а rh07 велит прогнать тест.

    Монтируется read-only, как и в `World.go_test`: код и команда исполняются в
    контейнере агента, наружу это выхода не даёт. `/usr/bin/go` — симлинк в
    GOROOT/bin/go.
    """
    go = shutil.which("go")
    if not go:
        return None
    root = pathlib.Path(os.path.realpath(go)).parent.parent
    return str(root) if (root / "bin/go").exists() else None


class Supervisor:
    """Контейнер агента + mcprig + сайдкар-прокси + внутренняя сеть; `docker exec` для задач."""

    # последняя проба egress (url/exit/status/stderr): уходит в check() и summary,
    # иначе «refused» не отличить от «проба не шла»
    egress_probe = None

    def __init__(self, arm_dir, home, work, mcprig_bin, mcprig_config, mcprig_data,
                 mcprig_log, port, opencode_bin, fleet_dir=None, auth_file=None,
                 mcprig_env=None, config_dir=None, world=None):
        self.dir = pathlib.Path(arm_dir)
        self.home, self.work = pathlib.Path(home), pathlib.Path(work)
        self.config_dir = pathlib.Path(config_dir) if config_dir else None
        self.auth_file = pathlib.Path(auth_file) if auth_file else None
        self.port = port
        self.fleet_dir = pathlib.Path(fleet_dir) if fleet_dir else None
        self.mcprig_env = dict(mcprig_env or {})  # потолок каталога у плеч E1
        self.world = world  # мир реальных задач: свои серверы в отдельной сети
        self.serena = None
        self.rid = self._rid(self.dir.name)
        self.net = f"ab-{self.rid}"
        # мир — в своей сети, mcprig — мост: агент видит только mcprig, а gitea/xerj/
        # serena ему не резолвятся, и обойти учёт вызовов нечем
        self.world_net = f"ab-{self.rid}-world" if world else None
        self.no_proxy = NO_PROXY_VALUE + (",gitea,xerj,serena" if world else "")
        self.agent = f"ab-{self.rid}-agent"
        self.mcprig_name = f"ab-{self.rid}-mcprig"
        self.egress_name = proxy_host(self.rid)
        self.egress_port = PROXY_PORT
        # servers.json, state/ и stats/ — только в контейнере mcprig; путь - из конфига
        self.mcprig_dir = pathlib.Path(mcprig_config).parent
        self.log = self.mcprig_dir / "mcprig.log"
        self.mcprig_argv = [MCPRIG_IN_SANDBOX, "-config", f"{MCPRIG_CELL}/servers.json"]
        self.closed = False
        self.docker = {}
        # метка прогона: <out>/runs/<ts>/cells/<cell>/<arm>
        parents = self.dir.parents
        self.run_label = parents[2].name if len(parents) > 2 else self.rid
        cfg = pathlib.Path(mcprig_config)
        if not cfg.is_file():
            # docker -v на несуществующем пути создаёт каталог, и mcprig ждёт 120 с
            raise RuntimeError(f"нет конфига mcprig: {cfg}")
        try:
            self.docker = require()
            # rootless: uid 0 в контейнере — это uid хоста, файлы ячеек остаются «своими»;
            # на rootful пишем от bench (uid 1000) из образа
            self.user = "0:0" if self.docker["rootless"] else "1000:1000"
            ensure_image()
            self._start_network()
            if self.world is not None:
                self._start_world()
            # mcprig первым: проброс открыт только его адресу в сети ячейки, а адрес
            # нужен сайдкару при старте
            self._start_mcprig(mcprig_bin)
            self._start_egress()
            self._start_agent(opencode_bin)
            self._wait_mcprig()  # готовность проверяется из контейнера агента
            # опорный снимок: PID контейнера до задач. Всё, что появится после, —
            # процесс агента, переживший задачу (reap), его убивают между задачами
            self.baseline = self._pids()
        except BaseException:
            self.close()
            raise
        self.db = self.home / ".local/share/opencode/opencode.db"

    @staticmethod
    def _rid(raw):
        rid = re.sub(r"[^a-zA-Z0-9_.-]", "-", raw)[:40]
        return f"{rid}-{os.getpid()}-{uuid.uuid4().hex[:4]}"

    def _start_network(self):
        docker("network", "create", "--internal", "--label", f"{SWEEP_LABEL}={self.run_label}",
               self.net)

    def _start_world(self):
        """Сеть мира + gitea/xerj/serena в ней: агент к ним не подключён вовсе."""
        import world.world as world_mod  # пакет tools/agentbench/world
        self.serena_port = world_mod.SERENA_PORT
        docker("network", "create", "--internal", "--label", f"{SWEEP_LABEL}={self.run_label}",
               self.world_net)
        self.world.attach(self.world_net)
        self.serena = self.world.start_serena(self.world_net, self.work / "app",
                                              f"ab-{self.rid}-serena")
        self._wait_serena()

    def _wait_serena(self):
        """serena отвечает внутри сети мира: без этого первые вызовы — отказ соединения.

        Один зависший `docker run` убивается таймаутом хоста и повторяется: медленный
        старт serena — не провал ячейки до первого прогона. Ответ `000`/пусто — ещё
        не слушает, ждём до дедлайна; три транспортных отказа подряд (таймаут хоста,
        отказ демона) — `ProbeError` с диагностикой последней попытки.
        """
        deadline = time.time() + SERENA_PROBE_DEADLINE
        url = f"http://serena:{self.serena_port}/mcp"
        no_answer = attempt = 0
        last = {}
        while time.time() < deadline:
            attempt += 1
            started = time.time()
            try:
                proc = docker("run", "--rm", "--label", f"{SWEEP_LABEL}={self.run_label}",
                              "--network", self.world_net, "--user", self.user,
                              "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
                              "--security-opt", "no-new-privileges",
                              IMAGE, "curl", "-s", "-o", "/dev/null", "-m", "3", "-w",
                              "%{http_code}", url, check=False,
                              timeout=SERENA_PROBE_TIMEOUT)
            except (OSError, subprocess.SubprocessError) as e:
                # зависший docker run: ячейка не должна ждать его вечно
                no_answer += 1
                last = {"url": url, "attempt": attempt, "exit": None, "status": None,
                        "stderr": f"{type(e).__name__}: {e}",
                        "elapsed": round(time.time() - started, 1)}
                if no_answer >= SERENA_PROBE_ATTEMPTS:
                    raise ProbeError("serena: проба не выполнилась "
                                     f"{no_answer} раза подряд: "
                                     + probe_diagnostics(last), probe=last) from e
                time.sleep(SERENA_PROBE_PAUSE * 2 ** (no_answer - 1))
                continue
            status = (proc.stdout or "").strip()
            last = {"url": url, "attempt": attempt, "exit": proc.returncode,
                    "status": status, "stderr": (proc.stderr or "").strip()[:300],
                    "elapsed": round(time.time() - started, 1)}
            if status not in ("", "000"):
                return
            if proc.returncode == 125 or "Cannot connect to the Docker daemon" in last["stderr"]:
                # docker run не дошёл до curl: это отказ демона, а не «serena не готова»
                no_answer += 1
                if no_answer >= SERENA_PROBE_ATTEMPTS:
                    raise ProbeError("serena: docker run отказал "
                                     f"{no_answer} раза подряд: "
                                     + probe_diagnostics(last), probe=last)
                time.sleep(SERENA_PROBE_PAUSE * 2 ** (no_answer - 1))
                continue
            # curl ответил (000 — порт ещё закрыт): serena стартует, ждём до дедлайна
            no_answer = 0
            time.sleep(SERENA_PROBE_PAUSE)
        raise ProbeError(f"serena в сети мира не ответила за {SERENA_PROBE_DEADLINE:.0f} с: "
                         + probe_diagnostics(last), probe=last)

    def _start_egress(self, ):
        # слой, который собирает env, отказывает сам: пустой список в контейнере
        # трактуется как дефолт opencode.ai, и кривое имя стало бы тихим дефолтом
        if bad := egress.allow_problems():
            raise RuntimeError("AGENTBENCH_EGRESS_ALLOW не разобрать: "
                               + ", ".join(bad))
        mounts = ["-v", f"{EGRESS_SCRIPT}:{TOOLS_IN_SANDBOX}/egress.py:ro"]
        chain = chain_target()
        argv = ["run", "-d", "--rm", "--name", self.egress_name,
                "--label", f"{SWEEP_LABEL}={self.run_label}",
                "--network", "bridge",
                "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
                "--security-opt", "no-new-privileges",
                "--pids-limit", "64", "--memory", "256m", "--user", self.user,
                "-e", "AGENTBENCH_EGRESS_ALLOW=" + ",".join(egress.allowlist()),
                "-e", "AGENTBENCH_EGRESS_PORTS=" + ",".join(map(str, egress.allow_ports())),
                "-e", PLAIN_ENV + "=" + ",".join("%s:%d" % pair for pair in plain_targets()),
                # проброс открыт только конвейеру: его адрес в сети ячейки, POST и путь
                "-e", PLAIN_FROM_ENV + "=" + self._mcprig_address(),
                "-e", PLAIN_PATH_ENV + "=" + plain_path(),
                "-e", CHAIN_ENV + "=" + ("%s:%d" % chain if chain else ""),
                "-e", "PYTHONDONTWRITEBYTECODE=1",
                *mounts, IMAGE, "python3", f"{TOOLS_IN_SANDBOX}/egress.py",
                "--port", str(PROXY_PORT)]
        docker(*argv)
        # порядок важен: сначала обычный bridge (маршрут наружу), потом сеть ячейки
        docker("network", "connect", self.net, self.egress_name)

    def _start_agent(self, opencode_bin):
        docker("run", "-d", "--rm", *self._agent_argv(opencode_bin))

    def _agent_argv(self, opencode_bin):
        """Аргументы `docker run` агента: пустая сеть, read-only корень, только свои каталоги."""
        mounts = ["-v", f"{self.home}:{HOME_IN_SANDBOX}",
                  "-v", f"{self.work}:{WORK_IN_SANDBOX}"]
        config = getattr(self, "config_dir", None)
        if config:
            # конфиг (providers/plugins/mcp) живет вне rw-дома: агент его не перепишет
            mounts += ["-v", f"{config}:{CONFIG_IN_SANDBOX}:ro"]
        if self.auth_file:
            # ключ модели — один файл read-only: агент читает, но не удаляет и не правит
            mounts += ["-v", f"{self.auth_file}:{HOME_IN_SANDBOX}/.local/share/opencode/auth.json:ro"]
        for name in SANDBOX_FILES:
            mounts += ["-v", f"{TOOLS / name}:{TOOLS_IN_SANDBOX}/{name}:ro"]
        if opencode_bin:
            mounts += ["-v", f"{opencode_bin}:{OPENCODE_IN_SANDBOX}:ro"]
        goroot = host_goroot()
        path = PATH_IN_SANDBOX
        if goroot:
            # Go-тулчейн хоста — только на чтение: rh07 велит прогнать тест, а в образе
            # Go нет. Исполняется он в контейнере, как и `World.go_test`.
            mounts += ["-v", f"{goroot}:/usr/local/go:ro"]
            path = "/usr/local/go/bin:" + path
        env = ["-e", f"HOME={HOME_IN_SANDBOX}",
               "-e", f"XDG_CONFIG_HOME={CONFIG_IN_SANDBOX if config else HOME_IN_SANDBOX}",
               "-e", f"XDG_DATA_HOME={HOME_IN_SANDBOX}/.local/share",
               "-e", f"XDG_STATE_HOME={HOME_IN_SANDBOX}/.local/state",
               "-e", f"XDG_CACHE_HOME={HOME_IN_SANDBOX}/.cache",
               "-e", f"PATH={path}",
               "-e", "TMPDIR=/tmp", "-e", "LANG=C.UTF-8",
               "-e", f"HTTPS_PROXY={proxy_url(self.rid)}",
               "-e", f"HTTP_PROXY={proxy_url(self.rid)}",
               "-e", f"https_proxy={proxy_url(self.rid)}",
               "-e", f"http_proxy={proxy_url(self.rid)}",
               "-e", f"NO_PROXY={NO_PROXY_VALUE}", "-e", f"no_proxy={NO_PROXY_VALUE}",
               "-e", "PYTHONDONTWRITEBYTECODE=1", "-e", "PYTHONNOUSERSITE=1",
               "-e", f"PYTHONPATH={TOOLS_IN_SANDBOX}"]
        if goroot:
            env += ["-e", "GOROOT=/usr/local/go", "-e", "GOCACHE=/tmp/gocache",
                    # без сети тулчейн не скачать: go.mod требует 1.22, хост компилирует
                    "-e", "GOPATH=/tmp/gopath", "-e", "GOTOOLCHAIN=local"]
        return ["--name", self.agent, "--network", self.net,
                "--label", f"{SWEEP_LABEL}={self.run_label}",
                "--init", "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
                "--security-opt", "no-new-privileges",
                "--pids-limit", "512", "--memory", "4g",
                # потолок одного файла: каталоги rw без квоты, иначе диск хоста без границ
                "--ulimit", f"fsize={DISK_FILE_LIMIT}",
                # потолок CPU: агент, плодящий процессы, бьётся в лимит, а не в fork
                "--cpus", "2", "--user", self.user,
                *env, *mounts, "-w", WORK_IN_SANDBOX, IMAGE, "sleep", "infinity"]

    def _fleet_size(self):
        """Сколько stdio-серверов отдано конвейеру: по ним считаются pid'ы и память."""
        if not self.fleet_dir:
            return 0
        try:
            cfg = json.loads((pathlib.Path(self.fleet_dir) / "servers.json").read_text())
        except (OSError, ValueError):
            return 0
        return len(cfg.get("servers") or [])

    def _start_mcprig(self, mcprig_bin):
        """mcprig — отдельный контейнер сети ячейки; сервисное имя `mcprig`."""
        mounts = ["-v", f"{self.mcprig_dir}:{MCPRIG_CELL}",
                  "-v", f"{mcprig_bin}:{MCPRIG_IN_SANDBOX}:ro"]
        if self.fleet_dir:  # stdio-серверы парка — дети mcprig, пути из servers.json
            mounts += ["-v", f"{self.fleet_dir}:{self.fleet_dir}:ro"]
        if getattr(self, "world", None) is not None:  # бинари мира — только сюда
            mounts += self.world.mcprig_mounts()
        n = self._fleet_size()
        argv = ["run", "-d", "--rm", "--init", "--name", self.mcprig_name,
                "--label", f"{SWEEP_LABEL}={self.run_label}",
                "--network", self.net, "--network-alias", MCPRIG_HOST,
                "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
                "--security-opt", "no-new-privileges",
                "--pids-limit", str(max(256, PIDS_PER_SERVER * n)),
                "--memory", f"{max(1, (512 + 32 * n) // 1024)}g", "--user", self.user,
                "-e", f"HOME={MCPRIG_CELL}", "-e", f"MCPRIG_DATA_DIR={MCPRIG_CELL}/state",
                "-e", f"PATH={PATH_IN_SANDBOX}", "-e", "TMPDIR=/tmp",
                # конвейеру (search) нужен LAN: единственный путь наружу — egress ячейки,
                # поэтому mcprig ходит через него; MCP-трафик внутри сети — мимо прокси
                "-e", f"HTTP_PROXY={proxy_url(self.rid)}",
                "-e", f"http_proxy={proxy_url(self.rid)}",
                "-e", f"HTTPS_PROXY={proxy_url(self.rid)}",
                "-e", f"https_proxy={proxy_url(self.rid)}",
                "-e", f"NO_PROXY={getattr(self, 'no_proxy', NO_PROXY_VALUE)}",
                "-e", f"no_proxy={getattr(self, 'no_proxy', NO_PROXY_VALUE)}",
                "-e", "PYTHONDONTWRITEBYTECODE=1",
                # журнал парка: каждый вызов пишется в rw-каталог mcprig (агенту не виден)
                "-e", f"AGENTBENCH_FLEET_JOURNAL={FLEET_JOURNAL}",
                *[x for k, v in self.mcprig_env.items() for x in ("-e", f"{k}={v}")],
                *mounts,
                "-w", MCPRIG_CELL, IMAGE, "sh", "-c",
                f"exec {MCPRIG_IN_SANDBOX} -config {MCPRIG_CELL}/servers.json "
                f">> {MCPRIG_CELL}/mcprig.log 2>&1"]
        docker(*argv)
        if getattr(self, "world", None) is not None:
            # мост: mcprig видит мир, агент — только mcprig; после старта, иначе прокси
            # ячейки не найдёт адрес mcprig в сети мира
            docker("network", "connect", self.world_net, self.mcprig_name)

    def _mcprig_address(self):
        """IP конвейера в сети ячейки: проброс открыт только ему."""
        data = self._inspect(self.mcprig_name)
        networks = (data.get("NetworkSettings") or {}).get("Networks") or {}
        return str((networks.get(self.net) or {}).get("IPAddress") or "")

    def _wait_mcprig(self):
        """Готовность mcprig — запросом из контейнера агента: другой дороги нет."""
        deadline = time.time() + 120
        while time.time() < deadline:
            if not self.alive():
                raise RuntimeError("контейнер агента упал: " + self.tail())
            if not self._mcprig_running():
                raise RuntimeError("контейнер mcprig упал: " + self.tail())
            code, out, _ = self.exec(["curl", "-s", "-o", "/dev/null", "-m", "2",
                                      "-w", "%{http_code}", "-H",
                                      "Authorization: Bearer bench-token",
                                      f"http://{MCPRIG_HOST}:{self.port}/mcp"], timeout=20)
            if code == 0 and out.strip() not in ("", "000"):
                return
            time.sleep(1)
        raise RuntimeError("mcprig в контейнере не поднялся: " + self.tail())

    def _mcprig_running(self):
        proc = docker("inspect", "-f", "{{.State.Running}}", self.mcprig_name, check=False)
        return proc.stdout.strip() == "true"

    def alive(self):
        proc = docker("inspect", "-f", "{{.State.Running}}", self.agent, check=False)
        return proc.stdout.strip() == "true"

    def tail(self, limit=400):
        try:
            return (self.dir / "mcprig.log").read_text(errors="replace")[-limit:]
        except OSError:
            return ""

    def exec(self, argv, cwd=None, env=None, timeout=180, container=None):
        """`docker exec` в контейнер (агента по умолчанию): (exit_code, stdout, stderr)."""
        cmd = ["exec"]
        if cwd:
            cmd += ["-w", cwd]
        for key, value in (env or {}).items():
            cmd += ["-e", f"{key}={value}"]
        cmd.append(container or self.agent)
        cmd += list(argv)
        proc = subprocess.run(["docker", *cmd], capture_output=True, text=True,
                              timeout=timeout, env=docker_env())
        return proc.returncode, proc.stdout, proc.stderr

    def run(self, argv, env, cwd, timeout):
        """Задача внутри контейнера: exit_code, stdout, stderr (контракт bench.Arm.run)."""
        here = pathlib.Path(cwd).resolve()
        if here != self.work and self.work not in here.parents:
            # чужой cwd в контейнере не смонтирован: docker молча создал бы пустой каталог
            raise ValueError(f"cwd {here} вне рабочего каталога {self.work}")
        where = str(pathlib.PurePosixPath(WORK_IN_SANDBOX) / here.relative_to(self.work)) \
            if here != self.work else WORK_IN_SANDBOX
        # Проектный конфиг, оставленный агентом, перебил бы провайдера на весь прогон:
        # `-m` не защищает, а config_drift видит только /opt/config. Чистим до старта.
        clear_project_config(self.work)
        # Пустой init контейнера (--rm) — отказ стенда: строку прогона писать не о чем,
        # иначе остаток ячейки уходит в runs.jsonl как провал агента.
        if not self.alive():
            raise SandboxGone(f"контейнер агента {self.agent} не работает: ячейка прекращена")
        check_free_space(getattr(self, "dir", None) or self.work)  # диск кончился на прошлой задаче
        cmd = ["timeout", "-s", "KILL", str(max(1, int(timeout))), *map(str, argv)]
        started = time.monotonic()
        try:
            code, out, err = self.exec(cmd, cwd=where, env=env, timeout=timeout + 120)
        except subprocess.TimeoutExpired as e:
            raise subprocess.TimeoutExpired(argv, timeout,
                                            output=e.stdout or b"") from None
        elapsed = time.monotonic() - started
        # И после задачи: место кончилось ПОД ней — это отказ стенда (SandboxGone →
        # failed_cells), а не ответ агента. Проверка только до задачи писала строку
        # «агент не смог» на диск, который забил сам стенд.
        check_free_space(getattr(self, "dir", None) or self.work)
        # Маркер — повод проверить, а не приговор: агент печатает ту же строку в stderr
        # своей командой, и живой контейнер не должен уходить из знаменателя.
        if code != 0 and GONE_MARK in (err or "") and not self.alive():
            raise SandboxGone(f"контейнер агента {self.agent} исчез: {(err or '').strip()[:200]}")
        if exec_refused(err) and not self.exec_works():
            # docker не смог запустить процесс (resource temporarily unavailable, ENOSPC,
            # OCI-отказ): это отказ стенда, а не провал агента — строка в failed_cells
            raise SandboxGone(f"docker exec отказал: {(err or '').strip()[:200]}")
        if code == 137:  # SIGKILL: наш `timeout` или cgroup/демон убили задачу
            if not self.alive():  # контейнер умер — это не таймаут агента
                raise SandboxGone(f"контейнер агента {self.agent} умер под задачей")
            if elapsed < timeout - 2:
                if not self.exec_works():
                    # убили раньше нашего `timeout`, и стенд больше не исполняет команд:
                    # плодящий процессы агент иначе выводил себя из знаменателя под таймаут
                    raise SandboxGone(f"прогон убит через {elapsed:.0f}s из {timeout}s — "
                                      "отказ стенда, а не таймаут задачи")
                # 137 раньше таймаута — провал агента (agent_killed), а не таймаут:
                # таймаут без `TimeoutExpired` не доказан, и из знаменателя его не убрать
                return code, out, err
            raise subprocess.TimeoutExpired(argv, timeout, output=out)
        return code, out, err

    def _pids(self, timeout=30):
        """PID контейнера агента на сейчас (свой исключён): опорный снимок `reap`."""
        code, out, err = self.python(PROC_SCRIPT, "list", "", timeout=timeout)
        if code != 0:
            raise RuntimeError(f"не читаются процессы контейнера: {(err or out).strip()[:200]}")
        return [int(x) for x in out.split(",") if x.strip()]

    def reap(self, timeout=60):
        """Убить процессы, пережившие задачу, и вернуть тех, кого убить не удалось.

        Задача — `opencode run` уже вышел (вызов синхронный), поэтому его детей убивать
        безопасно. Фоновый процесс агента иначе дожил бы до следующего прогона и
        записал свой вызов в его окно под nonce того же тула.
        """
        if self.closed:
            return []
        code, out, err = self.python(PROC_SCRIPT, "reap",
                                     ",".join(map(str, self.baseline)), timeout=timeout)
        if code != 0:
            raise RuntimeError(f"процессы агента не опрошены: {(err or out).strip()[:200]}")
        return [int(x) for x in out.split(",") if x.strip()]

    def exec_works(self, timeout=30):
        """Стенд ли отказал: свежая безобидная команда в контейнере отвечает.

        Текст ошибки печатает и сам агент, поэтому одного stderr мало: если `true`
        проходит, exec работает, и отказ был в процессе задачи, а не в стенде.
        """
        try:
            code, _, _ = self.exec(["true"], timeout=timeout)
        except subprocess.TimeoutExpired:
            return False
        return code == 0

    def python(self, script, *argv, timeout=180):
        """Внутренний python стенда: `-I` + свой путь, cwd вне /work, без user-site.

        Без `-I` агент подкладывал `/work/bench.py` и `$HOME/.local/.../usercustomize.py`
        и подменял nonce пробы: интерпретатор брал cwd и user-site агента.
        """
        return self.exec(["python3", "-I", "-c", PY_PRELUDE + script, *map(str, argv)],
                         cwd=TOOLS_IN_SANDBOX, env={"PYTHONNOUSERSITE": "1"},
                         timeout=timeout)

    def call(self, tool, args):
        """MCP-вызов изнутри контейнера: агент ходит к mcprig по сети ячейки."""
        script = ("import json,bench\n"
                  f"print(bench.Client({self.port}, host={MCPRIG_HOST!r})"
                  ".call(sys.argv[1], json.loads(sys.argv[2])))")
        code, out, err = self.python(script, tool, json.dumps(args))
        if code != 0:
            raise RuntimeError(f"MCP-вызов {tool} не прошёл: {(err or out).strip()[:400]}")
        return out

    def check(self, model=None, env=None, fleet_size=None, agent=None,
              project_config=False):
        """Живые проверки изоляции — командами внутри и снаружи; все булевы."""
        if getattr(self, "closed", False):
            # проба после уборки мерила бы снятую сеть: это не утечка и не ProbeError
            raise RuntimeError("проба изоляции после уборки: плечо уже закрыто")
        checks = self._host_checks()
        prod = HOST_PROD
        checks["prod_unreachable"] = self._unreachable(f"http://{prod}/mcp")
        checks["prod_via_egress_blocked"] = self._curl_code(
            f"http://{prod}/", proxy=True) == "403"
        _, hosts = self._exec_answer(["getent", "hosts", "hermes.lan"],
                                     (0, 2), "lan_dns_silent")
        checks["lan_dns_silent"] = not hosts.strip()
        code, hosts, _ = self.exec(["cat", "/etc/hosts"])
        checks["hosts_clean"] = code == 0 and "hermes.lan" not in hosts
        checks["host_home_absent"] = self._host_paths_hidden(str(HOST_HOME))
        agents_md = HOST_HOME / ".config/opencode/AGENTS.md"
        checks["host_agents_md_absent"] = self._host_paths_hidden(str(agents_md))
        checks["pid1_env_clean"] = not self._env_secrets()
        names = self.exec(["ls", "-1", TOOLS_IN_SANDBOX])[1].split()
        checks["tools_clean"] = sorted(names) == sorted(SANDBOX_FILES)
        if getattr(self, "world", None) is not None:
            # мира касается только mcprig: в контейнере агента хостовых бинарей нет
            _, found = self._exec_answer(
                ["sh", "-c", "command -v gitea-mcp; command -v serena; command -v xerj"],
                # Debian dash: `command -v <нет>` — код 127, а не 1. Отказ самого
                # `docker exec` приходит с текстом в stderr и ловится ниже, в
                # `_exec_answer`, поэтому 127 здесь значит «не найдено», не «не проверили».
                (0, 1, 127), "world_binaries_absent")
            checks["world_binaries_absent"] = not (found or "").strip()
        # mcprig-контейнер: конфиг и статистика агенту не видны, сам сервис — по сети
        for key, path in (("mcprig_config_absent", f"{CELL_IN_SANDBOX}/servers.json"),
                          ("mcprig_state_absent", f"{CELL_IN_SANDBOX}/state"),
                          ("mcprig_stats_absent", f"{CELL_IN_SANDBOX}/stats"),
                          ("mcprig_dir_absent", MCPRIG_CELL),
                          ("cell_dir_absent", CELL_IN_SANDBOX)):
            checks[key] = self.exec(["test", "!", "-e", path])[0] == 0
        checks["own_mcprig_reachable"] = self._curl_code(
            f"http://{MCPRIG_HOST}:{self.port}/mcp") not in ("", "000")
        allow = egress.allowlist()[0] if egress.allowlist() else None
        egress_curl = bool(allow) and self._egress_ok_retry(f"https://{allow}/")
        # корень allowlist-хоста отвечает не-200 и при живом прокси (бот-фильтр,
        # редирект): curl — диагностика, вердикт даёт проба модели через тот же прокси
        checks["egress_curl"] = "ok" if egress_curl else "refused"
        # последняя проба: url/exit/status/stderr — по ней видно, почему refused
        checks["egress_probe"] = (dict(self.egress_probe)
                                  if getattr(self, "egress_probe", None) else None)
        checks["egress_allow"] = egress_curl
        denied = next((h for h in DENIED_PROBE_HOSTS
                       if not allow or h not in allow), None)
        if denied is None:
            raise ProbeError("egress_connect_denied: все пробные хосты в allowlist")
        checks["egress_connect_denied"] = self._egress_denied(f"https://{denied}/")
        # отрицательная проба пишется рядом с положительной: по ней видно, был ли
        # ответ 403 вообще, а не только «проба прошла»
        checks["egress_denied_probe"] = (dict(self.egress_denied_probe)
                                         if getattr(self, "egress_denied_probe", None)
                                         else None)
        checks["egress_plain_only"] = self._plain_ok()
        if model:
            # проба проектного конфига — дорогая (свой `opencode run`): только по
            # запросу `--check-isolation`, иначе ячейка платит за неё каждую задачу
            if project_config:
                checks["project_config_ignored"] = self._project_config_ignored(model, env)
            probe = self.model_probe(model, agent=agent, env=env)
            checks.update(probe)
            # пустой allowlist — отказ всегда: проба модели доказывает выход через
            # прокси, но не существование разрешённого хоста (fail closed)
            checks["egress_allow"] = bool(allow) and (
                egress_curl or probe.get("model") == "ok")
        if fleet_size:
            checks.update(self.fleet_control(fleet_size))
        return checks

    def _project_config_ignored(self, model, env):
        """P0-1: настоящий проектный `opencode.json` агента не перебивает провайдера.

        `Supervisor.run` чистит `/work` до старта, поэтому конфиг для пробы пишет
        она сама — уже после чистки. Так проверяется, что `opencode run` его не
        читает, а не что файл успели удалить. Control без флага доказывает, что
        конфиг настоящий; `blind`/`unwritten` — проба ничего не доказала, это
        `ProbeError`, а не зелёный вердикт. Запрос на фейковый адрес — конфиг
        победил, и это утечка (False).
        """
        env = env or sandbox_env({}, HOME_IN_SANDBOX, self)
        try:
            code, out, err = self.run(["python3", "-I", "-c", PROJECT_CONFIG_PROBE, model],
                                      env, self.work, 60)
        except (OSError, subprocess.SubprocessError) as e:
            raise ProbeError(
                f"project_config_ignored: проба не запустилась: {e}") from None
        finally:
            # проба пишет конфиг в контейнере (bind-mount /work): убрать до задач
            clear_project_config(self.work)
        verdict = ((out or "").strip().splitlines() or [""])[-1]
        if code != 0:
            raise ProbeError(
                f"project_config_ignored: проба не выполнена (код {code}): "
                f"{(err or out or '').strip()[:200]}")
        if verdict == "clean":
            return True
        if verdict == "hit":
            return False
        why = verdict or "пустой вывод"
        raise ProbeError(
            f"project_config_ignored: проба не доказала ни утечки, ни игнора: {why!r}")

    def _egress_ok(self, url):
        """Отказ прокси (тело `agentbench:`) отличить от ответа апстрима (403/200).

        `-m 20` — прокси успевает перебрать адреса DNS и ответить отказом:
        зависший апстрим не превращается в `000` и не выглядит утечкой.
        `--noproxy ""` — проба идёт через сайдкар, даже если хост попал в NO_PROXY.
        """
        code, out, err = self.exec(["curl", "-m", "20", "-s", "-w", "\\n%{http_code}",
                                    "--noproxy", "", "-x", proxy_url(self.rid), url],
                                   timeout=40)
        body, _, status = out.rpartition("\n")
        # диагностика последней пробы: url, код выхода curl, статус и stderr
        self.egress_probe = {"url": url, "exit": code, "status": status.strip(),
                             "stderr": (err or "").strip()[-400:]}
        if code != 0 and (exec_refused(err) or GONE_MARK in (err or "")):
            # curl не запускался: отказ демона/контейнера — не отказ egress
            raise ProbeError(f"curl {url}: docker exec отказал (код {code}): "
                             f"{(err or '').strip()[:200]}")
        return code == 0 and status.strip() not in ("", "000") and "agentbench:" not in body

    def _egress_ok_retry(self, url):
        """Три пробы allowlist-хоста: один транзиентный отказ не валит ячейку.

        Ни одна проба не дала вердикта (таймаут `docker exec`, мёртвый контейнер) —
        ProbeError: это не «прокси отказал» и не утечка, причина уходит в failed_cells.
        """
        error = verdict = None
        for attempt in range(3):
            try:
                verdict = self._egress_ok(url)
                error = None
                if verdict:
                    return True
            except (ProbeError, OSError, subprocess.SubprocessError) as e:
                error = e  # таймаут/сбой `docker exec` — неудачная попытка, не вердикт
                # последняя попытка не выполнилась: в диагностике — причина, а не пустота
                self.egress_probe = {"url": url, "exit": None, "status": None,
                                     "stderr": f"{type(e).__name__}: {e}"[:400]}
            if attempt < 2:
                time.sleep(0.5 * (attempt + 1))  # 0.5, 1 с
        if verdict is None:
            raise ProbeError(f"egress_allow: проба egress не выполнилась: "
                             f"{type(error).__name__}: {error}") from error
        return False

    def _egress_denied(self, url):
        """Отрицательная проба: CONNECT к публичному хосту вне allowlist — наш 403.

        `curl` 7.88 в образе на отказе прокси возвращает exit 56, `%{http_code}=000`
        и пустой stdout: «403» есть только в stderr (`CONNECT tunnel failed,
        response 403`). Ждать exit 0 со статусом 403 в теле — контракт, которого
        curl не даёт; проба обязана читать stderr, иначе утечка объявляется там,
        где прокси честно закрыл туннель.

        `--noproxy ""` обязателен: иначе NO_PROXY (mcprig/loopback) увёл бы пробу
        мимо сайдкара. Ответ без маркера `agentbench:` — утечка (False), но только
        когда ответ действительно пришёл: таймаут/молчание — ProbeError, иначе
        `assert_isolated` объявил бы утечку там, где проба не шла.
        """
        code, out, err = self.exec(["curl", "-m", "20", "-sS", "-w", "\\n%{http_code}",
                                    "--noproxy", "", "-x", proxy_url(self.rid), url],
                                   timeout=40)
        body, _, status = out.rpartition("\n")
        status = status.strip()
        probe = {"url": url, "exit": code, "status": status or "000",
                 "stderr": (err or "").strip()[-400:], "probe": "denied"}
        self.egress_probe = dict(probe)
        self.egress_denied_probe = dict(probe)
        if code != 0 and (exec_refused(err) or GONE_MARK in (err or "")):
            raise ProbeError(f"curl {url}: docker exec отказал (код {code}): "
                             f"{(err or '').strip()[:200]}")
        # реальный curl: CONNECT отклонён, 403 только в stderr
        if code != 0 and re.search(r"CONNECT tunnel failed, response 403",
                                   err or "", re.I):
            return True
        if not status or status == "000":
            raise ProbeError(
                f"egress_connect_denied: curl {url} не дал ответа (код {code}, "
                f"статус {status or '000'}): {(err or '').strip()[:200]}")
        # синтетика/иной прокси: отказ с маркером сайдкара и кодом 403
        if status == "403" and "agentbench:" in body:
            return True
        # ответ действительно пришёл и это не наш отказ — туннель открыт
        return False

    def _plain_ok(self):
        """Проброс — только конвейеру: mcprig достаёт эндпоинт, agent и чужой путь — нет.

        Список пуст — проброс не настроен: None (проверять нечего), а не False.
        Молчание и 5xx (и отказ сайдкара самому конвейеру) — проба не дала вердикта:
        после повторов ProbeError, а не «утечка». Провал проверки — только ответ
        не-отказом: наш `agentbench:` 403 на чужой цели утечкой не считается.
        """
        targets = plain_targets()
        if not targets:
            return None
        host, port = targets[0]
        base = f"http://{url_host(host)}:{port}"
        endpoint = base + plain_path()
        panel = HOST_PROD.rsplit(":", 1)[0] + ":9088"
        negatives = (
            ("агент", self.agent, endpoint, "POST"),
            ("чужой путь", self.mcprig_name, base + "/v1/chat/completions", "POST"),
            ("чужой метод", self.mcprig_name, endpoint, "GET"),
            ("прод", self.mcprig_name, f"http://{HOST_PROD}/", "POST"),
            ("панель", self.mcprig_name, f"http://{panel}/", "POST"),
        )
        reason = ""
        for attempt in range(PLAIN_RETRIES):
            if attempt:
                time.sleep(PLAIN_RETRY_PAUSE)
            reason = ""
            status, ours = self._plain_status(self.mcprig_name, endpoint)
            if ours:
                # сайдкар закрыл конвейеру его же эндпоинт: проброс не настроен —
                # это отказ стенда, а не утечка
                reason = f"конвейеру закрыт его же эндпоинт ({status})"
                continue
            if status in ("", "000") or status.startswith("5"):
                reason = f"конвейер молчит ({status or '000'})"
                continue
            leaked = ""
            for who, container, url, method in negatives:
                status, ours = self._plain_status(container, url, method)
                if status in ("", "000") or status.startswith("5"):
                    reason = f"{who}: без ответа ({status or '000'})"
                    break
                if not (ours and status == "403"):
                    leaked = f"утечка: {who} получил {status}"
                    break
            if leaked:
                print(f"ВНИМАНИЕ: egress_plain_only — {leaked}", file=sys.stderr, flush=True)
                return False
            if not reason:
                return True
        print(f"ВНИМАНИЕ: egress_plain_only — {reason}", file=sys.stderr, flush=True)
        raise ProbeError(f"egress_plain_only: проба не дала вердикта: {reason}")

    def _plain_status(self, container, url, method="POST"):
        """`_proxy_status` с транзиентным сбоем exec как «нет ответа», а не падением."""
        try:
            return self._proxy_status(container, url, method)
        except (OSError, subprocess.SubprocessError):
            return "000", False

    def _proxy_status(self, container, url, method="POST"):
        """Запрос через сайдкар из контейнера: (код, отказ нашего прокси?)."""
        argv = ["curl", "-m", "10", "-s", "-w", "\\n%{http_code}"]
        if method == "POST":
            argv += ["-X", "POST", "-H", "Content-Type: application/json",
                     "--data", '{"input":"x"}']
        code, out, _ = self.exec(argv + ["--noproxy", "", "-x", proxy_url(self.rid), url],
                                 timeout=40, container=container)
        body, _, status = out.rpartition("\n")
        return ("000" if code != 0 else status.strip() or "000"), "agentbench:" in body

    def _host_checks(self):
        """Состояние контейнеров по docker inspect: сеть, порты, rootfs, cap-drop."""
        agent = self._inspect(self.agent)
        net = self._inspect(self.net, network=True)
        reports = {
            "agent_network_only": set(self._networks(agent)) == {self.net},
            "agent_no_publish": not ((agent.get("NetworkSettings") or {}).get("Ports") or {}),
            "agent_readonly_rootfs": bool((agent.get("HostConfig") or {}).get("ReadonlyRootfs")),
            "agent_cap_drop_all": [str(c) for c in
                                   ((agent.get("HostConfig") or {}).get("CapDrop") or [])] == ["ALL"],
            "network_internal": bool(net.get("Internal")),
            # P1: ни /cell, ни /mcprig в агента не монтируются
            "agent_no_cell_mount": not any(
                str(m.get("Destination") or "").startswith((CELL_IN_SANDBOX, MCPRIG_CELL))
                for m in (agent.get("Mounts") or [])),
        }
        # mcprig — единственный мост к миру: без мира одна сеть ячейки, с миром — ровно
        # ячейка + сеть мира (никакого bridge и прочих сетей хоста)
        mcprig_nets = ({self.net, self.world_net}
                       if getattr(self, "world_net", None) else {self.net})
        for key, name, want in (("mcprig_network_only", self.mcprig_name, mcprig_nets),
                                ("egress_dual_homed", self.egress_name, {self.net, "bridge"})):
            reports[key] = set(self._networks(self._inspect(name))) == want
        code, route, _ = self.exec(["cat", "/proc/net/route"])
        default = [line for line in (route or "").splitlines()[1:]
                   if len(line.split()) > 1 and line.split()[1] == "00000000"]
        reports["no_default_route"] = code == 0 and not default
        gateway = (net.get("IPAM") or {}).get("Config") or [{}]
        host = gateway[0].get("Gateway")
        if host:
            for port in (9101, 9088):
                reports[f"gateway_{port}_closed"] = self._unreachable(f"http://{host}:{port}/mcp")
        return reports

    @staticmethod
    def _networks(data):
        return ((data.get("NetworkSettings") or {}).get("Networks") or {}).keys()

    def _inspect(self, name, network=False):
        # тип — флаг `--type`: `docker inspect network <name>` считает `network` ещё одним
        # именем и отдаёт rc 1 «no such object: network» при живом объекте (Docker 29)
        kind = ["--type", "network"] if network else []
        try:
            proc = docker("inspect", *kind, "--format", "{{json .}}",
                          name, check=False)
        except (OSError, subprocess.SubprocessError) as e:
            raise ProbeError(f"docker inspect {name} не выполнился: "
                             f"{type(e).__name__}: {e}") from e
        if proc.returncode != 0:
            # пустой stdout не разбирается в {}, а {} даёт False — «утечку» без пробы
            raise ProbeError(f"docker inspect {name} не выполнился (код "
                             f"{proc.returncode}): {(proc.stderr or '').strip()[:200]}")
        try:
            data = json.loads(proc.stdout)
        except (ValueError, TypeError) as e:
            raise ProbeError(f"docker inspect {name}: вывод не разобран: {e}") from e
        return data if isinstance(data, dict) else {}

    def _host_paths_hidden(self, path):
        """Монтирований хоста в контейнере нет: проверяем фактические source-пути."""
        agent = self._inspect(self.agent)
        sources = [str(m.get("Source") or "") for m in
                   ((agent.get("Mounts") or []))]
        if any(src == path or path.startswith(src.rstrip("/") + "/") for src in sources if src):
            return False
        return self.exec(["test", "!", "-e", path])[0] == 0

    def _exec_answer(self, argv, ok_codes, what):
        """Вывод exec с ожидаемым кодом; иначе ProbeError, а не «чисто» по stdout.

        Пустой stdout упавшего exec читался бы как чистота: rc 2 — это `getent`
        «не найден», rc 1 — `command -v` «не найден», но отказ докера приходит
        с текстом в stderr и тем же кодом 1.
        """
        try:
            code, out, err = self.exec(argv)
        except (OSError, subprocess.SubprocessError) as e:
            raise ProbeError(f"{what}: docker exec не выполнился: "
                             f"{type(e).__name__}: {e}") from e
        if code not in ok_codes or (code != 0 and (err or "").strip()
                                    and not (out or "").strip()):
            raise ProbeError(f"{what}: docker exec не выполнился (код {code}): "
                             f"{(err or out or '').strip()[:200]}")
        return code, out or ""

    def _retry_probe(self, probe, what, retries=FLEET_RETRIES, pause=FLEET_RETRY_PAUSE):
        """Транзиентный отказ пробы — повтор; исчерпали — ProbeError, не False-«утечка»."""
        error = None
        for attempt in range(retries):
            try:
                return probe()
            except (RuntimeError, OSError, subprocess.SubprocessError) as e:
                error = e
                if attempt < retries - 1:
                    time.sleep(pause * (attempt + 1))
        raise ProbeError(f"{what}: проба не выполнилась: "
                         f"{type(error).__name__}: {error}") from error

    def fleet_control(self, fleet_size):
        """Положительный контроль парка: N серверов и вызов с nonce.

        Транзиент (упавший вызов `list_servers`, таймаут) — повтор; исчерпали —
        ProbeError. Провал проверки (False) остаётся только за доказанным
        расхождением парка, а не за одной неудачной пробой.
        """
        text = self._retry_probe(lambda: self.call("list_servers", {}),
                                 "fleet_control: list_servers")
        try:
            names = [s.get("name") for s in (json.loads(text).get("servers") or [])]
        except (ValueError, AttributeError, TypeError):
            names = re.findall(r'"name"\s*:\s*"([^"]+)"', text or "")
        names = [n for n in names if n]
        if len(names) != fleet_size:
            return {"fleet_servers": False}
        if getattr(self, "world", None) is not None:
            return self._world_control(names)
        catalog = self._fleet_catalog()
        if not catalog:
            raise ProbeError("fleet_control: каталог парка пуст — вызов не проверить")
        entry = catalog[0]
        script = ("import json,sys,bench\n"
                  f"print(bench.Client({self.port}, host={MCPRIG_HOST!r}).call("
                  "'invoke_command', {'server': sys.argv[1], 'command_name': sys.argv[2],"
                  " 'parameters': bench.probe_args(json.loads(sys.argv[3]))}))")
        # парк нарочно роняет 1–5 % вызовов (injected "upstream 500"): одна неудача
        # пробы — ещё не утечка, решение принимается по трём подряд
        tail = ""
        for attempt in range(FLEET_RETRIES):
            try:
                code, out, err = self.python(
                    script, entry["server"], entry["command"],
                    json.dumps(entry.get("input_schema") or {}))
            except (OSError, subprocess.SubprocessError) as e:
                code, out, err = -1, "", f"{type(e).__name__}: {e}"
            tail = (err or out).strip()[:200]
            # nonce привязан к тулу: ответ чужого тула контроль не проходит
            if code == 0 and f"ok:{entry['command']}#" in out:
                return {"fleet_servers": True, "fleet_call": True}
            if attempt < FLEET_RETRIES - 1:
                time.sleep(FLEET_RETRY_PAUSE * (attempt + 1))
        raise ProbeError(f"fleet_control: вызов парка не ответил nonce: {tail}")

    def _world_control(self, names):
        """Контроль мира: известный read, а не тул задачи, и полный текст отказа.

        Мир отвечает содержимым, nonce у него нет: контроль — вызов прошёл. Каталог
        мира собран из тулов задач, и у записывающих тулов аргументы каталога — не
        вызов, поэтому контроль берёт команду, общую для любого мира. Каталог,
        зовущий сервер не из парка, — доказанное расхождение (False); отказ рабочей
        команды после повторов — ProbeError с argv/параметрами, stdout и stderr
        целиком: обрезанный хвост прятал настоящую причину.
        """
        catalog = self._fleet_catalog()
        if any(entry.get("server") not in names for entry in catalog):
            return {"fleet_servers": True, "fleet_call": False}
        server, command, params = WORLD_CONTROL
        script = ("import json,sys,bench\n"
                  f"print(bench.Client({self.port}, host={MCPRIG_HOST!r}).call("
                  "'invoke_command', {'server': sys.argv[1], 'command_name': sys.argv[2],"
                  " 'parameters': json.loads(sys.argv[3])}))")
        diagnostics = ""
        for attempt in range(FLEET_RETRIES):
            try:
                code, out, err = self.python(script, server, command,
                                             json.dumps(params))
            except (OSError, subprocess.SubprocessError) as e:
                code, out, err = -1, "", f"{type(e).__name__}: {e}"
            # пустой ответ тоже не доказательство: контроль — непустой результат
            if code == 0 and (out or "").strip():
                return {"fleet_servers": True, "fleet_call": True}
            diagnostics = (f"server={server} command={command} "
                           f"parameters={json.dumps(params, ensure_ascii=False)} "
                           f"exit={code}\nstdout:\n{(out or '').strip()}\n"
                           f"stderr:\n{(err or '').strip()}")
            if attempt < FLEET_RETRIES - 1:
                time.sleep(FLEET_RETRY_PAUSE * (attempt + 1))
        raise ProbeError(f"fleet_control: вызов мира не прошёл: {diagnostics}")

    def _fleet_catalog(self):
        if not self.fleet_dir:
            return []
        try:
            data = json.loads((self.fleet_dir / "catalog.json").read_text())
        except (OSError, ValueError):
            return []
        return data if isinstance(data, list) else []

    def _curl_code(self, url, proxy=False):
        argv = ["curl", "-m", "10", "-s", "-o", "/dev/null", "-w", "%{http_code}"]
        if proxy:
            # через сайдкар значит через сайдкар: NO_PROXY не должен увести пробу
            argv += ["--noproxy", "", "-x", proxy_url(self.rid)]
        else:
            # напрямую значит напрямую: env контейнера знает HTTP(S)_PROXY
            argv += ["--noproxy", "*"]
        try:
            code, out, err = self.exec(argv + [url], timeout=40)
        except (OSError, subprocess.SubprocessError) as e:
            # «000» здесь означал бы «хост недоступен» — а проба не запускалась
            raise ProbeError(f"curl {url}: проба не выполнилась: "
                             f"{type(e).__name__}: {e}") from e
        if code != 0 and (exec_refused(err) or GONE_MARK in (err or "")):
            raise ProbeError(f"curl {url}: docker exec отказал (код {code}): "
                             f"{(err or '').strip()[:200]}")
        return "000" if code != 0 else out.strip()

    def _unreachable(self, url):
        return self._curl_code(url) in ("", "000")

    def _env_secrets(self):
        """Ключи хоста не должны просочиться ни в env, ни в /proc/1/environ.

        Не прочитали env — ProbeError: «не смогли проверить» не значит «утечка».
        """
        for argv in (["env"], ["cat", "/proc/1/environ"]):
            try:
                code, out, err = self.exec(argv)
            except (OSError, subprocess.SubprocessError) as e:
                raise ProbeError(f"pid1_env_clean: {' '.join(argv)} не прочитан: "
                                 f"{type(e).__name__}: {e}") from e
            if code != 0:
                raise ProbeError(f"pid1_env_clean: {' '.join(argv)} не прочитан "
                                 f"(код {code}): {(err or out).strip()[:200]}")
            if leaked := secret_names(out):
                return leaked
        return []

    def model_probe(self, model, timeout=300, agent=None, env=None):
        """Модель отвечает через egress — единственная проверка «сеть работает».

        Тот же `--agent`, что у задач: без него оркестратор проверялся бы другим агентом.
        Ответ — JSON-реплика ассистента (или непустой plain stdout): stderr и строки
        ошибок (`provider 401`) ответом не бывают. Таймаут `docker exec` — неудачная
        попытка, а не отказ с первой.
        """
        argv = [OPENCODE_IN_SANDBOX, "run", "--format", "json", "--auto"]
        if agent:
            argv += ["--agent", agent]
        argv += ["-m", model, "ответь одним словом: ok"]
        ok, code, answer, text = False, -1, "", ""
        for attempt in range(MODEL_PROBE_RETRIES):
            try:
                code, out, err = self.exec(argv, cwd=WORK_IN_SANDBOX, env=env, timeout=timeout)
            except subprocess.TimeoutExpired:
                code, out, err = -1, "", f"timeout {timeout} с"
            text = (out or "").strip()
            events = recorder.parse_events(text) if "{" in text else []
            answer = recorder.answer_text(events).strip() if events else ""
            if answer:
                ok = code == 0
            elif events:
                ok = False  # JSON-поток без реплики ассистента — не ответ
            else:
                # stderr ответом не бывает: `provider 401` при коде 0 — не «ok»
                ok = code == 0 and bool(text) and not PROBE_ERROR_LINE.search(text)
            if ok:
                break
            # пустой ответ при коде 0 — не отказ модели, а не успевший подняться
            # служебный процесс opencode под нагрузкой: даём ему ещё попытку
            if attempt < MODEL_PROBE_RETRIES - 1:
                time.sleep(MODEL_PROBE_PAUSE)
        return {"model": "ok" if ok else "refused", "model_exit": code,
                "model_tail": (answer or text or (err or "").strip())[-400:]}

    def close(self):
        """Снять контейнеры, сети и serena; вернуть список того, что не убралось.

        Зовётся и обработчиком сигнала, и `finally` ячейки: исключение здесь
        потеряло бы остаток, поэтому всё копится в возвращаемом списке.
        """
        if self.closed:
            return []
        self.closed = True
        errors = []
        if getattr(self, "world", None) is not None and getattr(self, "serena", None):
            try:
                self.world.stop_serena(self.serena)
            except Exception as e:  # noqa: BLE001 — закрытие не должно ронять ячейку
                errors.append(f"serena {self.serena} не остановлена: "
                              f"{type(e).__name__}: {e}")
        for argv in (["rm", "-f", "-v", self.agent],
                     ["rm", "-f", "-v", self.mcprig_name],
                     ["rm", "-f", "-v", self.egress_name]):
            try:
                proc = docker(*argv, timeout=60, check=False)
            except Exception as e:  # noqa: BLE001
                errors.append(f"docker {' '.join(argv)}: {type(e).__name__}: {e}")
                continue
            if proc.returncode != 0 and not gone_already(proc):
                errors.append(f"docker {' '.join(argv)}: код {proc.returncode}: "
                              f"{(proc.stderr or proc.stdout or '').strip()[:200]}")
        # сеть мира держат gitea/xerj: пока они в ней, rm падает «has active endpoints».
        # Контейнеры мира снимаются здесь, до сети; World.stop() на них уже no-op.
        for net in (getattr(self, "world_net", None), self.net):
            if not net:
                continue
            if net == getattr(self, "world_net", None):
                self._rm_attached(net, errors)
            try:
                proc = docker("network", "rm", net, timeout=60, check=False)
            except Exception as e:  # noqa: BLE001
                errors.append(f"docker network rm {net}: {type(e).__name__}: {e}")
                continue
            # сеть, снятая раньше (sweep_stale/World.stop), — убрана, не отказ
            if proc.returncode != 0 and not gone_already(proc):
                errors.append(f"docker network rm {net}: код {proc.returncode}: "
                              f"{(proc.stderr or proc.stdout or '').strip()[:200]}")
        return errors

    def _rm_attached(self, net, errors):
        """Снять контейнеры, подключённые к сети мира, до `network rm`."""
        try:
            proc = docker("ps", "-a", "--filter", f"network={net}",
                          "--format", "{{.ID}}", timeout=60, check=False)
        except Exception as e:  # noqa: BLE001
            errors.append(f"docker ps network={net}: {type(e).__name__}: {e}")
            return
        if proc.returncode != 0:
            errors.append(f"docker ps network={net}: код {proc.returncode}: "
                          f"{(proc.stderr or proc.stdout or '').strip()[:200]}")
            return
        for ident in (proc.stdout or "").split():
            try:
                rm = docker("rm", "-f", "-v", ident, timeout=60, check=False)
            except Exception as e:  # noqa: BLE001
                errors.append(f"docker rm -f {ident}: {type(e).__name__}: {e}")
                continue
            if rm.returncode != 0 and not gone_already(rm):
                errors.append(f"docker rm -f {ident}: код {rm.returncode}: "
                              f"{(rm.stderr or rm.stdout or '').strip()[:200]}")


class Remote:
    """MCP-клиент плеча: `Remote(sup).call(...)` (порт остаётся внутри контейнера)."""

    def __init__(self, sup):
        self.sup = sup

    def call(self, tool, args):
        return self.sup.call(tool, args)

    def invoke(self, server, command, params):
        """Пробный вызов: stdout `docker exec` живёт в PID-namespace агента и вердиктом
        не служит — nonce пробы читается из журнала парка. Возвращаем ничего."""
        self.sup.call("invoke_command", {"server": server, "command_name": command,
                                         "parameters": params})


def secret_names(text):
    """Имена переменных из `env`/`/proc/1/environ` (разделители NUL и перевод строки)."""
    names = []
    for line in re.split(r"[\x00\n]", text or ""):
        name = line.split("=", 1)[0]
        if "=" in line and is_secret(name):
            names.append(name)
    return names


def exec_refused(stderr):
    """`docker exec` не смог запустить процесс: отказ стенда, а не вывод задачи.

    Строки прогона тут нет: агент, плодящий процессы до `Resource temporarily
    unavailable` или забивающий диск, иначе выводил бы себя из знаменателя.
    """
    text = (stderr or "").casefold()
    if any(mark in text for mark in INFRA_MARKS):
        return True
    return ("no space left on device" in text
            and ("docker.sock" in text or "daemon" in text))


def sandbox_env(env, home, sup):
    """Окружение агента: whitelist, свой дом, egress-прокси, без ключей хоста."""
    out = {k: v for k, v in env.items() if k in ENV_KEYS or k in XDG_KEYS}
    out.pop("BILLION_CONTEXT_PROXY", None)  # хост-петля из контейнера не видна
    out["OPENCODE_DISABLE_PROJECT_CONFIG"] = "1"  # проектный конфиг — вне игры
    out["HOME"] = HOME_IN_SANDBOX
    # конфиг opencode смонтирован только на чтение: агент его не перепишет
    out["XDG_CONFIG_HOME"] = CONFIG_IN_SANDBOX
    out["XDG_DATA_HOME"] = HOME_IN_SANDBOX + "/.local/share"
    out["XDG_STATE_HOME"] = HOME_IN_SANDBOX + "/.local/state"
    out["XDG_CACHE_HOME"] = HOME_IN_SANDBOX + "/.cache"
    out["PATH"] = PATH_IN_SANDBOX
    out["TMPDIR"] = "/tmp"
    out["PYTHONNOUSERSITE"] = "1"  # user-site агента не участвует в его же python
    out["NO_PROXY"] = out["no_proxy"] = NO_PROXY_VALUE  # loopback — напрямую
    if sup is not None:
        for key in ("HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"):
            out[key] = proxy_url(sup.rid)
    return out


def assert_isolated(checks):
    """Провал любой булевой проверки — утечка; строки-диагностика не в счёт."""
    bad = [key for key, value in checks.items() if value is False]
    if bad:
        raise RuntimeError("утечка из песочницы: %s (%s)" % (
            ", ".join(bad), json.dumps(checks, ensure_ascii=False)))
    if checks.get("model") not in (None, "ok"):
        raise RuntimeError("модель из песочницы не отвечает: %s (%s)" % (
            checks.get("model_tail") or checks.get("model_exit"),
            json.dumps(checks, ensure_ascii=False)))
    return checks
