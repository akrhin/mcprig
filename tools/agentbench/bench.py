#!/usr/bin/env python3
"""agentbench v2: парки 5/10/30/50 серверов, профили тулов, плечи mcprig.

    python3 bench.py run --dry-run --servers 5,10 --profiles light,standard \\
        --arms baseline,improved,conveyor --models m1,m2 --tasks auto --reps 1
    python3 bench.py run --matrix matrix.json --out /tmp/opencode/bench
    python3 bench.py run --servers 5 --profiles standard --arms improved \\
        --tasks tasks.json --verify echo --reps 1 --out /tmp/opencode/bench

Контракт данных — docs/history/proposals/0004-agentbench-v2.md. Ячейка стенда —
(парк, профиль, модель). Плечи одной ячейки идут строго последовательно (порт и
каталог у каждого свои), ячейки — параллельно: `--jobs N` воркеров, у каждой ячейки
свой блок портов от `--port-base`, свой `MCPRIG_DATA_DIR`, свой `XDG_CONFIG_HOME` и
свой каталог записей `runs/<ts>/cells/<cell>/records/*.jsonl`, которые в конце
сливаются в общие `runs/<ts>/*.jsonl` (recorder.merge_cell_records).

Плечи: `baseline` (бинарь до правок), `improved` (бинарь ветки) и `conveyor`
(тот же бинарь, что `improved`, плюс блок `search`). Что именно несёт каждое плечо:

| | search_tools + BM25F | плотный слой (эмбеддинги) | реранк решающей моделью | внешняя сеть |
|---|---|---|---|---|
| `baseline` | нет | нет | нет | только модель |
| `improved` | **да** | нет | нет | только модель |
| `conveyor` | да | **да** | **да** | модель, LAN-эмбеддинги, OpenRouter |

То есть `search_tools` с лексическим скорингом есть уже у `improved`; `conveyor`
отличается ровно плотным слоем и реранком. Отсюда: `baseline→improved` — эффект всей
ветки, `conveyor→improved` — абляция плотного слоя и реранка (не всего поиска).
Плечо несёт блок `search` либо во всех ячейках, либо ни в одной — иначе прирост не
отделить от самого `search_tools`.

Рабочая папка агента (cwd `opencode run`) — `<out>/work/<ts>/<cell>/<arm>/`, вне
дерева ответов, а сами ответы (`tasks.json`, `transcript.jsonl`) появляются на диске
только после прогонов: путь к каталогу ячейки агент видит в `ps`, поэтому файла с
`expect_*` во время работы быть не должно. `isolation_check` и `no_answers` —
канарейки этого свойства, гоняются до первого прогона и после ячейки.

Что стенд делает с чужими файлами (полосы fakefleet/tasks_v2/stats/figs/report):
зовёт их CLI по контракту из документа, читает их вывод; сам не пишет ничего вне
`--out` и своего рабочего каталога `MCPRIG_BENCH_DIR`.
"""
from __future__ import annotations

import argparse
import concurrent.futures
import hashlib
import json
import os
import pathlib
import re
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from collections import Counter
from datetime import datetime, timezone

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import dockerize as sandbox  # noqa: E402 — контракт прежний: Supervisor/Remote/sandbox_env
import recorder  # noqa: E402
import stats as bench_stats  # noqa: E402 — одно определение вердикта с отчётом
import verify  # noqa: E402

REPO = pathlib.Path(__file__).resolve().parents[2]
TOOLS = pathlib.Path(__file__).resolve().parent
ROOT = pathlib.Path(os.environ.get("MCPRIG_BENCH_DIR", "/tmp/opencode/bench"))
BINS = {
    "baseline": pathlib.Path(os.environ.get("MCPRIG_BASELINE", ROOT / "mcprig-baseline")),
    "improved": pathlib.Path(os.environ.get("MCPRIG_IMPROVED", ROOT / "mcprig-improved")),
    # третье плечо: тот же бинарь, что improved, но блок search включён всегда
    "conveyor": pathlib.Path(os.environ.get("MCPRIG_CONVEYOR", ROOT / "mcprig-improved")),
    # Плечи E1: один бинарь improved, но mcprig получает потолок MCPRIG_LIST_DETAIL_MAX
    "names": pathlib.Path(os.environ.get("MCPRIG_IMPROVED", ROOT / "mcprig-improved")),
    "brief": pathlib.Path(os.environ.get("MCPRIG_IMPROVED", ROOT / "mcprig-improved")),
    "full": pathlib.Path(os.environ.get("MCPRIG_IMPROVED", ROOT / "mcprig-improved")),
}
# Плечи E1: имя плеча равно уровню detail, который ставится потолком каталога.
DETAIL_ARMS = ("names", "brief", "full")
# Живой набор — файл набора main под корнем данных mcprig: MCPRIG_DATA_DIR,
# иначе ~/.local/state/mcprig (умолчание процесса). MCPRIG_LIVE_SET — свой файл.
DATA_DIR = pathlib.Path(os.environ.get(
    "MCPRIG_DATA_DIR", pathlib.Path.home() / ".local" / "state" / "mcprig"))
LIVE_SET = pathlib.Path(os.environ.get(
    "MCPRIG_LIVE_SET", DATA_DIR / "sets" / "main" / "servers.json"))
TOKEN = "bench-token"
PYTHON_IN_SANDBOX = "/usr/bin/python3"  # в образе нет venv-пути хоста
# 2.3: смысл tasks_sha256 сменился в ad57044 — задачи хешируются с тегом `cell`;
# хеши версий <= 2.2 считались без него и с 2.3 несравнимы (см. summary.version_note)
# 2.4: отдельный verifier_sha256 (world_verify.py + tasks_real.py) и мир на плечо:
# прогоны 2.3 с общим миром несравнимы с 2.4 по смыслу (см. summary.version_note)
BENCH_VERSION = "2.4"
DEFAULT_MODEL = "opencode-go/deepseek-v4.1-flash"
JUDGE_MODEL = os.environ.get("AGENTBENCH_JUDGE_MODEL", "opencode-go/glm-5.3-flash")
# Порог вердикта: 4–5 — верно (5) или верно, но неполно (4); 3 и ниже — заметный пробел.
JUDGE_PASS = 4
# Доля прогонов, которые судья оценивает второй раз (по ним считается каппа).
# 20 % на 60 задачах давали 1–5 пар: каппа не считается, поэтому доля настраивается.
JUDGE_DOUBLE_SHARE = float(os.environ.get("AGENTBENCH_JUDGE_DOUBLE_SHARE", "0.2"))
# Каппа на меньшем числе пар шумит: с 20 парами цель всё равно требует порога 0,7.
MIN_JUDGE_PAIRS = 20
# Сколько символов ответа хранить в строке runs.jsonl (полный текст — в транскрипте).
ANSWER_TEXT_MAX = 8000
FAKEFLEET = TOOLS / "fakefleet.py"
TASKS_V2 = TOOLS / "tasks_v2.py"
TASKS_REAL = TOOLS / "tasks_real.py"
# Внедрённые отказы стенда и признаки таймаута — одно определение со stats.py:
# иначе строка прогона и «Итог» считают разное.
is_injected = bench_stats.is_injected
is_timeout = bench_stats.is_timeout


def ts_now():
    return time.strftime("%Y%m%d-%H%M%S")


def iso(epoch):
    return datetime.fromtimestamp(epoch, timezone.utc).isoformat(timespec="seconds")


def short_model(model):
    return model.split("/")[-1].split("#")[0]


def session_id_for(*parts):
    """Детерминированный id сессии opencode: стенд сам создаёт её через `run -s`.

    Части ключа включают короткое имя модели: две модели одной клетки иначе делят
    сессию opencode и вместе с ней контекст.
    """
    return "ses_" + hashlib.md5("|".join(str(p) for p in parts).encode()).hexdigest()[:24]


# ─── аргументы пробы (echo) ──────────────────────────────────────────────────

PROBE_STRING = "abc"
PROBE_DATETIME = "2026-01-01T00:00:00Z"


def sample_value(schema, depth=0):
    """Значение, проходящее inputSchema фейк-сервера: проба должна быть настоящим вызовом.

    Без валидных аргументов сервер отвечает `missing required: …`, nonce не приходит,
    и echo-проверка вырождается в «совпало начало строки».
    """
    schema = schema or {}
    if "oneOf" in schema and schema["oneOf"]:
        return sample_value(schema["oneOf"][0], depth + 1)
    if schema.get("enum"):
        return schema["enum"][0]
    kind = schema.get("type")
    if kind == "integer":
        return 1
    if kind == "number":
        return 1.0
    if kind == "boolean":
        return True
    if kind == "array":
        return [sample_value(schema.get("items") or {}, depth + 1)] if depth < 3 else []
    if kind == "object" or "properties" in schema or "required" in schema:
        if depth >= 3:  # глубже схема фейк-парка не ходит
            return {}
        props = schema.get("properties") or {}
        return {k: sample_value(props.get(k) or {}, depth + 1)
                for k in schema.get("required") or []}
    if schema.get("format") == "date-time":
        return PROBE_DATETIME
    return PROBE_STRING


def probe_args(schema):
    """Аргументы пробы: обязательные поля схемы по их типам (необязательные не нужны).

    `x-probe` — готовые аргументы реального сервера: у gitea/serena обязательные
    owner/repo/method нельзя вывести из схемы, а без них проба — не вызов.
    """
    if not isinstance(schema, dict):
        return {}
    if isinstance(schema.get("x-probe"), dict):
        return dict(schema["x-probe"])
    props = schema.get("properties") or {}
    return {k: sample_value(props.get(k) or {}) for k in schema.get("required") or []}


# ─── MCP-клиент (проверка здоровья, проба nonce, число тулов) ────────────────

class Client:
    def __init__(self, port, timeout=120, host="127.0.0.1"):
        self.port, self.host = port, host
        self.session, self.ident, self.timeout = None, 0, timeout
        self.post({"jsonrpc": "2.0", "id": self.next_id(), "method": "initialize",
                   "params": {"protocolVersion": "2026-07-28", "capabilities": {},
                              "clientInfo": {"name": "agentbench", "version": "2"}}})
        self.post({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def next_id(self):
        self.ident += 1
        return self.ident

    def post(self, msg):
        headers = {"Content-Type": "application/json", "Authorization": f"Bearer {TOKEN}",
                   "Accept": "application/json, text/event-stream"}
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        req = urllib.request.Request(f"http://{self.host}:{self.port}/mcp",
                                     data=json.dumps(msg).encode(), headers=headers)
        with urllib.request.urlopen(req, timeout=self.timeout) as r:
            self.session = r.headers.get("Mcp-Session-Id", self.session)
            raw = r.read().decode()
        if not raw.strip():
            return {}
        for line in raw.splitlines():
            if line.startswith("data: "):
                raw = line[6:]
        payload = json.loads(raw)
        if "error" in payload:
            raise RuntimeError(payload["error"])
        return payload.get("result", {})

    def invoke(self, server, command, params):
        """Пробный вызов: результат не возвращается — канал вердикта пробы — журнал парка."""
        self.call("invoke_command", {"server": server, "command_name": command,
                                     "parameters": params})

    def rpc(self, method, params=None):
        return self.post({"jsonrpc": "2.0", "id": self.next_id(), "method": method,
                          "params": params or {}})

    def call(self, tool, args):
        res = self.post({"jsonrpc": "2.0", "id": self.next_id(), "method": "tools/call",
                         "params": {"name": tool, "arguments": args}})
        text = res.get("content", [{}])[0].get("text", "")
        if res.get("isError"):
            # isError — отказ тула, а не результат: пустой текст молча прошёл бы
            # за «вызов прошёл» в контроле парка (fleet_control) и в пробе.
            # Текст не режем: обрезка прятала причину отказа, и ячейка падала с
            # «Runt», а не с настоящей ошибкой мира.
            raise RuntimeError(f"MCP {tool}: tool error: {str(text)}")
        return text


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def port_free(port):
    with socket.socket() as s:
        return s.connect_ex(("127.0.0.1", port)) != 0


PORTS_PER_CELL = 2  # минимум на ячейку: плеч обычно два, но меньше не бывает
_CLAIMED = set()
_CLAIM_LOCK = threading.Lock()


def cell_block_size(args):
    return max(PORTS_PER_CELL, len(args.arms))


def cell_port_block(index, args):
    """Блок портов ячейки: --port-base + index * размер блока, без пересечений."""
    base = args.port_base + index * cell_block_size(args)
    return list(range(base, base + cell_block_size(args)))


def claim_ports(block):
    """Свободные порты блока; занятый сдвигает выбор на следующий свободный выше.

    Занятый соседним процессом порт не должен уронить ячейку: сдвиг идёт за пределы
    блока, поэтому _CLAIMED и держит все порты прогона, чтобы ячейки не совпали.
    """
    out = []
    with _CLAIM_LOCK:
        for port in block:
            p = port
            while p in _CLAIMED or not port_free(p):
                p += 1
            _CLAIMED.add(p)
            out.append(p)
    return out


def reserve_ports(ports):
    """Порты мира — не для плеч: `--port-base` рядом с `AGENTBENCH_WORLD_PORT`
    иначе даёт совпадение (мир ячейки 9786–9789 и плечо 9790 при двух плечах)."""
    with _CLAIM_LOCK:
        _CLAIMED.update(int(p) for p in ports)


# ─── рабочая папка агента и ответы ───────────────────────────────────────────

ANSWER_FILES = ("tasks.json", "transcript.jsonl")


def fresh_dir(path):
    """Пустой каталог: агент не должен видеть чужие следы прошлого прогона."""
    path = pathlib.Path(path)
    shutil.rmtree(path, ignore_errors=True)
    path.mkdir(parents=True, exist_ok=True)
    return path


def isolation_check(work_dir, depth=4):
    """Канарейка: из рабочей папки агента не видно задач и записей.

    Агент с `shell` читает всё, что лежит рядом, поэтому рабочая папка живёт вне
    дерева ответов (`<out>/work/<ts>/…`), а проверка обходит вверх depth уровней.
    """
    work_dir = pathlib.Path(work_dir).resolve()
    found = []
    for up in range(1, depth + 1):
        parent = work_dir
        for _ in range(up):
            parent = parent.parent
        found.extend(str(parent / name) for name in ANSWER_FILES if (parent / name).exists())
    if found:
        raise RuntimeError("рабочая папка агента видит ответы: " + ", ".join(found))


def no_answers(*roots, max_bytes=2 << 20):
    """В каталогах прогона нет ни одного файла с ответами — ни по имени, ни по пути.

    Путь к каталогу ячейки агент получает из `ps`, поэтому изоляции cwd мало: файла
    с `expect_command`/`expect_server` не должно быть на диске вовсе, пока идут
    прогоны. Скан дешевле потерянного прогона; крупные файлы (базы, логи) пропускаем.
    """
    for root in roots:
        for path in pathlib.Path(root).rglob("*"):
            try:
                if not path.is_file() or path.stat().st_size > max_bytes:
                    continue
                text = path.read_text(encoding="utf-8", errors="ignore")
            except OSError:
                continue
            # ключ со значением, а не слово из исходников стенда: агент законно
            # копирует /opt/agentbench в свой shell-вывод, и там эти слова есть
            if re.search(r'"(?:expect_command|expect_server)"\s*:\s*["\w]', text):
                raise RuntimeError(f"во время прогона на диске лежат ответы: {path}")


def write_tasks(rundir, tasks):
    """tasks.json — только после прогонов: во время работы ответов на диске нет."""
    path = pathlib.Path(rundir) / "tasks.json"
    path.write_text(json.dumps(tasks, ensure_ascii=False, indent=1), encoding="utf-8")
    return path


# ─── фейк-парк ───────────────────────────────────────────────────────────────

def world_port_block(index, args):
    """Порты миров ячейки: по 5 на плечо (gitea + xerj: три подряд)."""
    arms = max(1, len(getattr(args, "arms", []) or []))
    base = int(os.environ.get("AGENTBENCH_WORLD_PORT", 9780)) + 5 * index * arms
    return [base + 5 * j for j in range(arms)]


def world_for_cell(args, index, cell_dir, arm="", run_label=None):
    """Мир плеча: свои порты, свой каталог и своя копия Gitea.

    Мир на плечо, а не на ячейку: второе плечо иначе видит ветки, PR и issues
    первого и проходит пишущие задачи бесплатно, а «ровно три ветки» (rl02)
    ломается на чужой работе. Блок мира — 5 портов (`base`, xerj — три подряд),
    плечи ячейки идут подряд; ячейки разведены шагом `5 * число плеч`.
    """
    arms = list(getattr(args, "arms", []) or [])
    blocks = world_port_block(index, args)
    base = blocks[arms.index(arm)] if arm in arms else blocks[0]
    World = world_class()
    # мир живёт только в песочнице: gitea/xerj/serena — контейнеры в сети мира,
    # агент к ним не подключён, единственный путь — mcprig
    user = "0:0" if sandbox.rootless() else "1000:1000"
    # метка прогона (<ts>) для sweep_stale: каталог мира стал глубже на уровень плеча
    label = run_label or (cell_dir.parents[1].name if len(cell_dir.parents) > 1 else "")
    return World(cell_dir / "world" / arm if arm else cell_dir / "world",
                 port=base, xerj_port=base + 1, run_label=label,
                 containers=bool(getattr(args, "isolated", True)), user=user)


def build_fleet(cell, cell_dir, args, world=None):
    """servers.json (конфиг mcprig) и catalog.json для ячейки — общие для обоих плеч."""
    # живого набора тут нет: мир реальных задач даёт свои серверы (см. world/).
    # От живого мира конфиг не зависит: он статичен и кладётся до подъёма миров.
    if getattr(args, "tasks", None) == "real":
        fleet_dir = cell_dir / "fleet"
        fleet_dir.mkdir(parents=True, exist_ok=True)
        return {"dir": fleet_dir, "config": {"servers": []}, "catalog": [],
                "journal": False}
    if args.verify == "real" and not getattr(args, "allow_unisolated", False):
        raise RuntimeError("--verify real кладёт живой servers.json набора main с ключами "
                           "в ячейку агента: в Docker-бэкенде он запрещён. Проверяйте "
                           "ответы по факту (--verify fact) или на фейк-парке; живой набор "
                           "допустим только без песочницы (--allow-unisolated)")
    fleet_dir = cell_dir / "fleet"
    fleet_dir.mkdir(parents=True, exist_ok=True)
    if args.verify == "real":
        cfg = json.loads(LIVE_SET.read_text())
        catalog = []
        journal = False  # живой набор журнала парка не пишет: независимого канала нет
        (fleet_dir / "servers.json").write_text(json.dumps(cfg, indent=1))
    else:
        if not FAKEFLEET.exists():
            raise RuntimeError(f"нет {FAKEFLEET}: фейк-парк генерирует другая полоса")
        cmd = [sys.executable, str(FAKEFLEET), "--dir", str(fleet_dir),
               "--servers", str(cell["tier"]), "--profile", cell["profile"],
               "--seed", str(args.seed)]
        if args.monster or cell["tier"] >= 50:
            cmd.append("--monster")
        proc = subprocess.run(cmd, capture_output=True, text=True)
        if proc.returncode != 0:
            raise RuntimeError(f"fakefleet упал: {proc.stderr.strip()[:400]}")
        cfg = json.loads((fleet_dir / "servers.json").read_text())
        catalog = json.loads((fleet_dir / "catalog.json").read_text())
        journal = True
    return {"dir": fleet_dir, "config": cfg, "catalog": catalog, "journal": journal}


def canon_sha256(obj):
    """sha256 канонического JSON: порядок ключей и пробелы не влияют."""
    text = json.dumps(obj, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def load_module(name, path):
    """Импорт файла по пути: world/ и tasks_real.py живут рядом с bench.py, не в пакете."""
    import importlib.util
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"не импортируется {path}")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def tasks_real_module():
    if not TASKS_REAL.exists():
        raise RuntimeError(f"нет {TASKS_REAL}")
    return load_module("agentbench_tasks_real", TASKS_REAL)


def world_class():
    import world.world as world_mod  # пакет tools/agentbench/world
    return world_mod.World


def world_module():
    import world.world as world_mod  # пакет tools/agentbench/world
    return world_mod


def public_task(task):
    """Задача без вызываемых полей: tasks.json не умеет функции."""
    return {k: v for k, v in task.items() if not callable(v)}


def file_sha256(path):
    try:
        return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()
    except OSError:
        return None


VERIFIER_FILES = ("world_verify.py", "tasks_real.py", "world/seed.py", "world/world.py",
                  "tasks_real/light/pilot.py", "tasks_real/medium/pilot.py",
                  "tasks_real/hard/pilot.py",
                  "tasks_real/light/batch1.py", "tasks_real/medium/batch1.py",
                  "tasks_real/hard/batch1.py",
                  "tasks_real/light/batch2.py", "tasks_real/medium/batch2.py",
                  "tasks_real/hard/batch2.py")


def verifier_sha256(root=None):
    """Хеш проверок мира: правка проверок или сида меняет вердикт без следа в tasks.

    tasks_sha256 считается по `public_task` и не видит вызываемые `verify`/
    `world_after`; без отдельного хеша два прогона с разной проверкой выглядели
    бы сравнимыми. `world/seed.py` и `world/world.py` — в том же хеше: данные мира
    (`deadline`, лог инцидента, состояние issue) и чтение Gitea решают вердикт не
    меньше самих проверок.
    """
    root = pathlib.Path(root or TOOLS)
    digest = hashlib.sha256()
    for name in VERIFIER_FILES:
        path = root / name
        if not path.is_file():
            return None
        digest.update(name.encode("utf-8"))  # имя в хеше: перестановка файлов видна
        digest.update(path.read_bytes())
    return digest.hexdigest()


def opencode_info():
    """Версия и хеш бинаря opencode: без них «агент другой версии» не отличить от регрессии."""
    path = shutil.which("opencode")
    if not path:
        return {"path": None, "version": None, "sha256": None}
    try:
        version = subprocess.run([path, "--version"], capture_output=True, text=True,
                                 timeout=20).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        version = None
    return {"path": path, "version": version, "sha256": file_sha256(path)}


def gate_agent_binary():
    """Без opencode в PATH ячейки всё равно упадут: бинарь монтируется из PATH хоста."""
    if opencode_info()["path"]:
        return None
    print("ОТКАЗ: opencode не найден в PATH: агент не сможет запуститься в контейнере "
          f"(бинарь монтируется из PATH хоста); PATH={os.environ.get('PATH', '')}",
          file=sys.stderr)
    return 2


_SEARCH_ARG_LOCK = threading.Lock()
_SEARCH_ARG_WARNED = False


def warn_search_arm():
    """MCPRIG_BENCH_SEARCH_ARM устарел: он больше не выбирает плечо с конвейером."""
    global _SEARCH_ARG_WARNED
    with _SEARCH_ARG_LOCK:
        if _SEARCH_ARG_WARNED or not os.environ.get("MCPRIG_BENCH_SEARCH_ARM"):
            return
        _SEARCH_ARG_WARNED = True
    print("MCPRIG_BENCH_SEARCH_ARM устарел и игнорируется: конвейер есть только у "
          "плеча conveyor", file=sys.stderr, flush=True)


def redact_row(row, secrets):
    """Строка runs.jsonl уходит на диск только вычищенной целиком.

    `world`, `world_before`, `world_after` несут тексты мира (ветки, PR, issues,
    коммиты), куда агент выносит токен: редакция по полям их пропускала.
    """
    return recorder.redact(row, secrets)


def redact_world_token(arm_dir):
    """`GITEA_ACCESS_TOKEN` не остаётся в `<arm>/mcprig/servers.json` (I9/C3).

    Возвращает ошибки чтения/записи: молчаливый return оставил бы токен в `--out`
    без единого следа в summary.
    """
    path = pathlib.Path(arm_dir) / "mcprig" / "servers.json"
    try:
        cfg = json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return []
    except (OSError, ValueError) as e:
        return [{"path": str(path), "error": f"не прочитан: {type(e).__name__}: {e}"}]
    changed = False
    for server in cfg.get("servers") or []:
        env = server.get("env")
        if isinstance(env, dict) and env.get("GITEA_ACCESS_TOKEN"):
            env["GITEA_ACCESS_TOKEN"] = ""
            changed = True
    if changed:
        try:
            path.write_text(json.dumps(cfg, indent=1), encoding="utf-8")
        except OSError as e:
            return [{"path": str(path), "error": f"{type(e).__name__}: {e}"}]
    return []


# Секрет в origin: `https://user:token@host/...` — токен вырезаем, пользователя оставляем
TOKEN_URL_RE = re.compile(r"(https?://[^/\s:@]+):[^@\s]+@")


SCRUB_STALE_WARNINGS = []


def _scrub_warn(path, exc):
    """Файл не переписан: предупреждение, а не падение старта прогона."""
    text = f"{path}: токен не вычищен ({exc})"
    SCRUB_STALE_WARNINGS.append(text)
    print(f"ВНИМАНИЕ: {text}", file=sys.stderr, flush=True)


# Чанк поиска секрета: файл в 5 МиБ не читается целиком, память не зависит от него.
SCRUB_CHUNK = 1 << 20
# Больше этого не сканируем: содержимое неизвестно — файл удаляем и пишем ошибку.
SCRUB_SCAN_MAX = 256 << 20


def _scrub_error(errors, path, text):
    """Ошибка уборки — в отчёт (код 2), а не тихий пропуск."""
    if errors is not None:
        errors.append({"path": str(path), "error": text})


def _agent_roots(root):
    """Корни, куда пишет агент: work/ и home/ плеча и work/ вне дерева ответов."""
    root = pathlib.Path(root)
    roots = [pathlib.Path(p) for p in root.glob("runs/*/cells/*/*/work")]
    roots += [pathlib.Path(p) for p in root.glob("runs/*/cells/*/*/home")]
    roots.append(root / "work")
    return [p for p in roots if p.is_dir() and not p.is_symlink()]


def _detach_symlink(path, root, errors, cleaned):
    """Снять симлинк на пути `path` (сам или родитель), внутрь цели не заходя."""
    probe = pathlib.Path(path)
    root = pathlib.Path(root)
    while True:
        if probe.is_symlink():
            try:
                probe.unlink()
                cleaned.append(str(probe))
            except OSError as e:
                _scrub_warn(probe, e)
                _scrub_error(errors, probe, f"{type(e).__name__}: {e}")
            return True
        if probe == root or probe.parent == probe:
            return False
        probe = probe.parent


def _unlink_safe(path, root, errors, cleaned):
    path = pathlib.Path(path)
    if not path.exists() and not path.is_symlink():
        return
    if _detach_symlink(path, root, errors, cleaned):
        return
    if not inside(path, root):
        msg = f"путь вне --out: {os.path.realpath(path)}"
        _scrub_warn(path, msg)
        _scrub_error(errors, path, msg)
        return
    try:
        path.unlink()
        cleaned.append(str(path))
    except OSError as e:
        _scrub_warn(path, e)
        _scrub_error(errors, path, f"{type(e).__name__}: {e}")


def _rmtree_safe(path, root, errors, cleaned):
    """rmtree только внутри --out: родительский симлинк разрывается, цель цела."""
    path = pathlib.Path(path)
    if _detach_symlink(path, root, errors, cleaned):
        return
    if not inside(path, root):
        msg = f"путь вне --out: {os.path.realpath(path)}"
        _scrub_warn(path, msg)
        _scrub_error(errors, path, msg)
        return
    try:
        shutil.rmtree(path)
        cleaned.append(str(path))
    except OSError as e:
        _scrub_warn(path, e)
        _scrub_error(errors, path, f"{type(e).__name__}: {e}")


def _file_has_secret(path, values):
    """Чанковый поиск значения в файле; хвост переносится через границу чанка."""
    longest = max((len(v) for v in values), default=0)
    keep = max(0, longest - 1)
    tail = b""
    with pathlib.Path(path).open("rb") as fh:
        while True:
            chunk = fh.read(SCRUB_CHUNK)
            if not chunk:
                return False
            data = tail + chunk
            if any(value.encode("utf-8", "ignore") in data for value in values):
                return True
            tail = data[-keep:] if keep else b""


def _scrub_agent_secret_values(root):
    """Значения ключей из оставшихся auth.json/world.json ДО их удаления."""
    root = pathlib.Path(root)
    values = set()
    for path in root.glob("runs/*/cells/*/*/secrets/*auth.json"):
        values.update(recorder.auth_secrets(path))
    for base in _agent_roots(root):
        for path in base.rglob("*auth.json"):
            if path.is_file() and not path.is_symlink():
                values.update(recorder.auth_secrets(path))
    for path in root.glob("runs/*/cells/**/world.json"):
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
        if isinstance(data, dict) and isinstance(data.get("token"), str):
            values.add(data["token"])
    return {v for v in values if v}


def scrub_stale_worlds(out, errors=None):
    """Токен мира после SIGKILL: `sweep_stale` снимает контейнеры, но файлы остаются.

    Обработчик сигнала не ловит SIGKILL, и в `--out` остаются `world.json`,
    `.git/config` мира с `GITEA_ACCESS_TOKEN` в origin, `mcprig/servers.json` плеча
    и копии ключа в агент-записываемых корнях (`work/`, `home/`). Значения ключей
    берутся из оставшихся auth.json/world.json до удаления; поиск по файлам идёт
    чанками. Симлинк на любом уровне разрывается, внутрь чужого пути не идём;
    нечитаемые и слишком большие файлы удаляются с записью в `errors` (код 2).
    """
    root = pathlib.Path(out)
    cleaned = []
    values = _scrub_agent_secret_values(root)
    # мир: токен не остаётся в его конфиге (origin в .git/config мира)
    for world in root.glob("runs/*/cells/**/world"):
        if not world.is_dir() or world.is_symlink():
            continue
        for info in [world / "world.json", *sorted(world.glob("*/world.json"))]:
            if not info.is_file() or info.is_symlink():
                continue
            try:
                data = json.loads(info.read_text(encoding="utf-8"))
            except (OSError, ValueError) as e:
                _scrub_warn(info, e)
                _scrub_error(errors, info, f"не разобран: {type(e).__name__}: {e}")
                continue
            if isinstance(data, dict) and data.get("token"):
                data["token"] = ""
                try:
                    info.write_text(json.dumps(data, ensure_ascii=False, indent=1),
                                    encoding="utf-8")
                except OSError as e:
                    _scrub_warn(info, e)
                    _scrub_error(errors, info, f"{type(e).__name__}: {e}")
                    continue
                cleaned.append(str(info))
        for cfg in world.rglob(".git/config"):
            try:
                text = cfg.read_text(encoding="utf-8", errors="replace")
            except OSError as e:
                _scrub_warn(cfg, e)
                _scrub_error(errors, cfg, f"{type(e).__name__}: {e}")
                continue
            stripped = TOKEN_URL_RE.sub(r"\1@", text)
            if stripped != text:
                try:
                    cfg.write_text(stripped, encoding="utf-8")
                except OSError as e:
                    _scrub_warn(cfg, e)
                    _scrub_error(errors, cfg, f"{type(e).__name__}: {e}")
                    continue
                cleaned.append(str(cfg))
    # Ключ модели: каталог секретов плеча и каталог opencode агента (в том числе
    # переименованный вручную `share-old`): ищем по имени файла, а не по пути.
    for path in sorted(root.glob("runs/*/cells/*/*/secrets")):
        if path.is_symlink() or not path.is_dir():
            _unlink_safe(path, root, errors, cleaned)
            continue
        for inner in sorted(path.glob("*")):
            if inner.is_file() or inner.is_symlink():
                _unlink_safe(inner, root, errors, cleaned)
        _rmtree_safe(path, root, errors, cleaned)
    for base in _agent_roots(root):
        for path in sorted(base.rglob("*auth.json")):
            if path.is_symlink() or path.is_file():
                # каталог opencode агента чистится целиком (база сессий и ключ),
                # остальная копия auth.json — файлом
                if path.parent.name == "opencode":
                    _rmtree_safe(path.parent, root, errors, cleaned)
                else:
                    _unlink_safe(path, root, errors, cleaned)
        for path in sorted(base.rglob("opencode.db")):
            if path.parent.name == "opencode":
                _rmtree_safe(path.parent, root, errors, cleaned)
            else:
                _unlink_safe(path, root, errors, cleaned)
    for servers in root.glob("runs/*/cells/**/mcprig/servers.json"):
        try:
            cfg = json.loads(servers.read_text(encoding="utf-8"))
        except (OSError, ValueError) as e:
            _scrub_warn(servers, e)
            _scrub_error(errors, servers, f"не разобран: {type(e).__name__}: {e}")
            continue
        changed = False
        for server in cfg.get("servers") or []:
            env = server.get("env")
            if isinstance(env, dict) and env.get("GITEA_ACCESS_TOKEN"):
                env["GITEA_ACCESS_TOKEN"] = ""
                changed = True
        if changed:
            try:
                servers.write_text(json.dumps(cfg, indent=1), encoding="utf-8")
            except OSError as e:
                _scrub_warn(servers, e)
                _scrub_error(errors, servers, f"{type(e).__name__}: {e}")
                continue
            cleaned.append(str(servers))
    # копии значений в файлах агента: чанками, без чтения мегабайтов целиком.
    # Нечитаемый файл проверить нельзя — удаляем и пишем ошибку, а не молчим.
    if values:
        for base in _agent_roots(root):
            for path in sorted(base.rglob("*")):
                if path.is_symlink() or not path.is_file():
                    continue
                try:
                    size = path.stat().st_size
                except OSError as e:
                    _scrub_warn(path, e)
                    _scrub_error(errors, path, f"{type(e).__name__}: {e}")
                    continue
                if size > SCRUB_SCAN_MAX:
                    _unlink_safe(path, root, errors, cleaned)
                    _scrub_error(errors, path, f"файл {size} байт не проверен — удалён")
                    continue
                try:
                    hit = _file_has_secret(path, values)
                except OSError as e:
                    _unlink_safe(path, root, errors, cleaned)
                    _scrub_error(errors, path, f"нечитаем, удалён: {type(e).__name__}: {e}")
                    continue
                if hit:
                    _unlink_safe(path, root, errors, cleaned)
    return cleaned


def redact_search_key(arm_dir):
    """Ключ решалки не остаётся в артефактах: servers.json в --out переписывается без него."""
    path = pathlib.Path(arm_dir) / "mcprig" / "servers.json"
    try:
        cfg = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return
    search = cfg.get("search")
    if not isinstance(search, dict) or not search.get("rerank_key"):
        return
    search["rerank_key"] = ""
    path.write_text(json.dumps(cfg, indent=1), encoding="utf-8")


def arm_config(fleet, arm_dir, port, arm, world=None, work=None, sandboxed=False):
    """Конфиг mcprig плеча: тот же парк, свои порт, токен и — только у conveyor — блок search.

    baseline — бинарь до правок, improved — бинарь ветки, conveyor — тот же бинарь,
    что improved, но с конвейером. У improved конвейера нет никогда: иначе плечо
    становится копией conveyor, и прирост H2 не отделить от search_tools.

    Конфиг живёт в `<arm>/mcprig/servers.json`: этот каталог монтируется только в
    контейнер mcprig, агенту он не виден (раньше был /cell/servers.json).
    """
    cfg = json.loads(json.dumps(fleet["config"]))
    if world is not None:
        # серверы мира: gitea (issues/PR), serena (LSP по чекауту агента), xerj (evidence).
        # В песочнице адреса — алиасы сети мира, бинари — из /opt/world/bin в контейнере
        # mcprig: хостовых путей в конфиге нет.
        cfg["servers"] = world.servers(pathlib.Path(work) / "app", sandboxed=sandboxed)
    # слушает сеть ячейки: агент ходит по имени mcprig, публикации порта нет
    cfg["transport"] = {"type": "http", "host": "0.0.0.0", "port": port, "path": "/mcp",
                        "authToken": TOKEN, "authTokens": [TOKEN], "allowedHosts": ["*"],
                        "toolOutTtl": "1h0m0s"}
    cfg.setdefault("healthMonitor", {"interval": 600000, "timeout": 20000})
    cfg.setdefault("requestTimeout", 120000)
    search_env = os.environ.get("MCPRIG_BENCH_SEARCH")
    warn_search_arm()
    if arm == "conveyor":
        if not search_env:
            raise RuntimeError("плечо conveyor требует MCPRIG_BENCH_SEARCH (JSON блока search)")
        search = json.loads(search_env)
        # решалка ходит на openrouter: ключ берём у хоста, агент его не видит
        key = (provider_key("openrouter") or {}).get("key")
        if key and not search.get("rerank_key"):
            search["rerank_key"] = key
        cfg["search"] = search
    # в образе есть только /usr/bin/python3: sys.executable хоста (venv) там не существует
    for server in cfg.get("servers") or []:
        command = server.get("command")
        if isinstance(command, list) and command and \
                pathlib.PurePath(str(command[0])).name.startswith("python"):
            command[0] = PYTHON_IN_SANDBOX
    arm_dir = pathlib.Path(arm_dir) / "mcprig"
    arm_dir.mkdir(parents=True, exist_ok=True)
    path = arm_dir / "servers.json"
    path.write_text(json.dumps(cfg, indent=1))
    return path


def arm_env(arm):
    """Env mcprig плеча: плечи E1 несут потолок каталога, остальные — пустой словарь.

    Потолок живёт в переменной контейнера mcprig, а не в servers.json: стенд меняет
    его между плечами, а mcprig читает значение на каждом вызове.
    """
    return {"MCPRIG_LIST_DETAIL_MAX": arm} if arm in DETAIL_ARMS else {}


_SEARCH_ARM_STATE = {}
_SEARCH_LOCK = threading.Lock()


def check_search_consistency(arm, cfg_path):
    """Плечо несёт конвейер либо во всех ячейках, либо ни в одной: иначе несравнимо."""
    has = "search" in json.loads(pathlib.Path(cfg_path).read_text())
    with _SEARCH_LOCK:
        seen = _SEARCH_ARM_STATE.setdefault(arm, has)
        if seen != has:
            raise RuntimeError(
                f"плечо {arm}: блок search {'есть' if has else 'нет'} в этой ячейке, "
                f"а в предыдущей {'есть' if seen else 'нет'} — конвейер обязан быть "
                f"либо у всех ячеек плеча, либо ни у одной")


# ─── плечо ───────────────────────────────────────────────────────────────────

HOST_CONFIG = pathlib.Path(os.environ.get(
    "AGENTBENCH_HOST_CONFIG", "~/.config/opencode/opencode.jsonc")).expanduser()
# Права агента в песочнице: без них `--auto` всё равно отказывает в shell
# (`permission.rejected`), а прогон тогда меряет отказ, а не работу.
SANDBOX_PERMISSIONS = [{"action": "shell", "resource": "*", "effect": "allow"}]
# Откуда берутся креденшелы модели; в песочницу уходит вычищенная копия,
# а к концу ячейки её нет на диске (см. Arm.drop_credentials).
AUTH_JSON = pathlib.Path(os.environ.get(
    "OPENCODE_AUTH_JSON", "~/.local/share/opencode/auth.json")).expanduser()
_PROVIDERS = {}


def strip_jsonc(text):
    """JSONC → JSON: комментарии и висячие запятые, содержимое строк не трогаем."""
    out, i, n, quoted = [], 0, len(text), False
    while i < n:
        ch = text[i]
        if quoted:
            out.append(ch)
            if ch == "\\" and i + 1 < n:
                out.append(text[i + 1])
                i += 2
                continue
            quoted = ch != '"'
            i += 1
            continue
        if ch == '"':
            quoted = True
            out.append(ch)
            i += 1
            continue
        if text.startswith("//", i):
            jump = text.find("\n", i)
            i = n if jump < 0 else jump
            continue
        if text.startswith("/*", i):
            jump = text.find("*/", i + 2)
            i = n if jump < 0 else jump + 2
            continue
        out.append(ch)
        i += 1
    text = "".join(out)
    out, i, n, quoted = [], 0, len(text), False
    while i < n:
        ch = text[i]
        if quoted:
            out.append(ch)
            if ch == "\\" and i + 1 < n:
                out.append(text[i + 1])
                i += 2
                continue
            quoted = ch != '"'
            i += 1
            continue
        if ch == '"':
            quoted = True
            out.append(ch)
            i += 1
            continue
        if ch == ",":
            jump = i + 1
            while jump < n and text[jump] in " \t\r\n":
                jump += 1
            if jump < n and text[jump] in "}]":
                i += 1
                continue
        out.append(ch)
        i += 1
    return "".join(out)


def host_provider(name):
    """Провайдер модели из конфига хоста.

    В песочнице своего конфига нет, и без этого блока opencode отвечает
    `Model unavailable` — прогон мерил бы отсутствие провайдера, а не плечо.
    Секретов в блоке нет: ключ лежит в auth.json/базе (см. scrub_auth).
    """
    if name not in _PROVIDERS:
        try:
            config = json.loads(strip_jsonc(HOST_CONFIG.read_text(encoding="utf-8")))
            _PROVIDERS[name] = (config.get("providers") or {}).get(name) or {}
        except (OSError, ValueError):
            _PROVIDERS[name] = {}
    return _PROVIDERS[name]


def provider_key(provider):
    """Учётка провайдера: из auth.json хоста, а если её там нет — из базы хоста.

    openrouter/omniroute лежат в auth.json, opencode-go — в таблице `credential`.
    Читает только стенд (доверенная сторона), песочнице уходит готовая запись.
    """
    try:
        entries = json.loads(AUTH_JSON.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        entries = {}
    value = entries.get(provider)
    if isinstance(value, dict):
        return value
    conn = None
    try:
        conn = sqlite3.connect("file:%s?mode=ro" % recorder.DB, uri=True, timeout=5)
        row = conn.execute("select value from credential where integration_id = ? and active = 1 "
                           "order by time_updated desc", (provider,)).fetchone()
    except sqlite3.Error:
        return None
    finally:
        if conn is not None:
            conn.close()
    if not row:
        return None
    value = json.loads(row[0])
    # в базе вид записи зовётся "key", в auth.json — "api"; иначе opencode не видит ключ
    return {"type": "api", "key": value.get("key")} if value.get("type") == "key" else value


def judge_api_key():
    """Ключ API-судьи: тот же oauth access, что стенд отдаёт песочнице за opencode-go.

    Подписка Go живёт на учётке `opencode` (oauth), и `scrub_auth` подставляет именно
    её; ключ `opencode-go` из базы к подписке не относится. API-судья зовётся с хоста,
    поэтому ключ берётся здесь, а не из вычищенной копии в контейнере.
    """
    for name in ("opencode", "opencode-go"):
        entry = provider_key(name) or {}
        if entry.get("type") == "oauth" and entry.get("access"):
            return entry["access"]
    return None


def scrub_auth(dest, providers):
    """Ключи нужных провайдеров — в файл вне каталога плеча (`<arm>/secrets/auth.json`).

    Чужие провайдеры (openrouter и прочие) остаются снаружи: стенду они не нужны,
    а ключу нечего делать в ячейке агента. Каталог secrets монтируется в контейнер
    одним файлом read-only, поэтому агент не может ни подменить, ни удалить ключ.
    """
    # opencode-go проверяет подписку по учётке `opencode` (oauth): без неё провайдер
    # отвечает 403 "An active OpenCode Go subscription is required". Другим провайдерам
    # запись `opencode` не выдаётся — ключа модели хватает.
    wanted_providers = list(providers)
    if "opencode-go" in providers:
        wanted_providers.append("opencode")
    wanted, missing = {}, []
    for provider in wanted_providers:
        value = provider_key(provider)
        if value is None:
            if provider in providers:
                missing.append(provider)
        else:
            wanted[provider] = value
    account = wanted.get("opencode")
    if ("opencode-go" in providers and isinstance(account, dict)
            and account.get("type") == "oauth" and account.get("access")):
        # подписка Go живёт на учётке `opencode` (oauth): ключ `oc_sk_…` из базы к ней
        # не относится и после окончания подписки отвечает 403 — берём аккаунт
        wanted["opencode-go"] = account
        missing = [p for p in missing if p != "opencode-go"]
    if missing:
        return None, missing
    path = pathlib.Path(dest) / "auth.json"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(wanted))
    path.chmod(0o600)
    return sorted(wanted), []


def inside(path, base):
    """Путь лежит внутри base после разрешения ссылок (сравнение realpath)."""
    real, root = os.path.realpath(path), os.path.realpath(base)
    return real == root or real.startswith(root + os.sep)


def drop_credentials(home, auth_path=None):
    """Ключи модели не остаются на диске: opencode-каталог и файл секретов удаляются.

    Агент может подменить `home/.local/share` ссылкой на чужой каталог: подменённую
    ссылку снимаем (unlink), внутрь не идём, а удаляем только то, что реально лежит
    внутри home — иначе хост-процесс снёс бы пути жертвы.
    """
    home = pathlib.Path(home)
    data = home / ".local/share/opencode"
    swapped = next((p for p in (home / ".local", home / ".local/share", data)
                    if p.is_symlink()), None)
    if swapped is not None:
        swapped.unlink(missing_ok=True)
    elif inside(data, home):
        (data / "auth.json").unlink(missing_ok=True)
        shutil.rmtree(data, ignore_errors=True)
    if auth_path:
        secret = pathlib.Path(auth_path)
        secret.unlink(missing_ok=True)
        shutil.rmtree(secret.parent, ignore_errors=True)


def scrub_copies(*roots, secrets, keep=(), errors=None):
    """Копии значений ключей, которые агент успел положить в work/ или каталог плеча.

    `keep` — собственные артефакты стенда (`servers.json`, конфиг opencode): их не
    удаляем, иначе точечная редакция (`redact_*`) работает по отсутствующему файлу.
    Поиск идёт чанками: файл в 5 МиБ не читается целиком. Нечитаемый файл проверить
    нельзя — он удаляется, а ошибка уходит в `errors` (код 2 гейта), не в тишину.
    """
    values = [s for s in secrets if s]
    keep_paths = []
    for item in keep:
        if item:
            try:
                keep_paths.append(pathlib.Path(item).resolve())
            except OSError:
                pass

    def protected(path):
        try:
            resolved = path.resolve()
        except OSError:
            return False
        return any(resolved == kept or kept in resolved.parents for kept in keep_paths)

    found = []
    for root in roots:
        for path in pathlib.Path(root).rglob("*"):
            if path.is_symlink() or protected(path):
                continue
            try:
                if not path.is_file():
                    continue
            except OSError as e:
                _scrub_error(errors, path, f"{type(e).__name__}: {e}")
                continue
            try:
                hit = _file_has_secret(path, values) if values else False
            except OSError as e:
                # содержимое неизвестно: удаляем копию и фиксируем, что не проверили
                try:
                    path.unlink()
                    found.append(str(path))
                except OSError as unlink_error:
                    _scrub_error(errors, path,
                                 f"{type(e).__name__}: {e}; удалить: {unlink_error}")
                else:
                    _scrub_error(errors, path,
                                 f"нечитаем, удалён без проверки: {type(e).__name__}: {e}")
                continue
            if hit:
                try:
                    path.unlink()
                    found.append(str(path))
                except OSError as e:
                    _scrub_error(errors, path, f"{type(e).__name__}: {e}")
    return found


def env_secrets():
    """Значения секретных переменных окружения стенда: их тоже вычёркиваем.

    В песочницу ключи хоста не передаются, но в хостовом режиме (`--allow-unisolated`)
    агент видит окружение, а `auth.json` хоста читает напрямую — редакция общая на оба.
    """
    return [v for k, v in os.environ.items()
            if sandbox.is_secret(k) and isinstance(v, str) and len(v) >= 8]


class Arm:
    def __init__(self, name, workdir, cfg, port, model, agent, omo, schemas=None,
                 work=None, isolated=True, fleet_dir=None, judge=False, mcprig_env=None,
                 judge_api_key=None, journal_enabled=None, world=None):
        self.name, self.port, self.dir, self.cfg = name, port, workdir, pathlib.Path(cfg)
        self.model, self.agent, self.omo = model, agent, omo
        self.judge_api_key = judge_api_key  # режим api: судья зовётся с хоста
        self.mcprig_env = dict(mcprig_env or {})  # env контейнера mcprig; у плеч E1 — потолок
        self.detail = self.mcprig_env.get("MCPRIG_LIST_DETAIL_MAX")
        self.schemas = schemas or {}  # command -> inputSchema: нужна пробе echo
        self.work = work or workdir   # cwd агента; переставляется каталогом вне ответов
        # мир реальных задач: вердикт — состояние мира, nonce-пробы у него нет
        self.world = world
        self.probe_world = world is not None
        # решение об изоляции принято в main: здесь только факт, без перепроверки демона
        self.isolated = bool(isolated)
        self.judge = bool(judge and self.isolated)  # провайдер судьи — только с --verify judge
        self.auth = "host"  # без песочницы креденшелы берутся из дома хоста
        self.fleet_dir = pathlib.Path(fleet_dir) if fleet_dir else None
        # журнал парка существует, только если парк его пишет: у `--verify real` его нет,
        # и «источник включён» по пустому файлу выбрасывало настоящие вызовы из статистики
        self.journal_enabled = (self.fleet_dir is not None if journal_enabled is None
                                else bool(journal_enabled))
        # nonce пробы: журнал парка — независимый канал; без него stdout, и это untrusted.
        # У мира реальных задач пробы нет вовсе: nonce приходит только из журнала парка,
        # а вердикт даёт состояние мира.
        self.probe_source = ("world" if self.probe_world
                             else "journal" if self.journal_enabled else "stdout")
        workdir.mkdir(parents=True, exist_ok=True)
        self.home = workdir / "home"
        self.auth_dir = workdir / "secrets"
        self.auth_path = self.auth_dir / "auth.json"
        self._secrets = ([] if world is None or not getattr(world, "token", "")
                         else [world.token])  # токен мира: origin чекаута его содержит
        self.secrets_source = "none"  # откуда они: auth.json или ничего (env добирает secrets())
        self.probe_errors = 0  # проба тула не удалась: прогон unverified, не провал
        self.cleanup_errors = []  # close(): что не удалось убрать (контейнер, сеть, ключ)
        (self.home / "opencode").mkdir(parents=True, exist_ok=True)
        (self.home / ".local/share/opencode").mkdir(parents=True, exist_ok=True)
        # конфиг opencode — в отдельном каталоге: в песочнице он монтируется read-only,
        # иначе агент переписывает providers/plugins/mcp между задачами
        self.conf = workdir / "config"
        self.config_path = self.conf / "opencode" / "opencode.jsonc"
        self.config_path.parent.mkdir(parents=True, exist_ok=True)
        self.config_path.write_text(json.dumps(self.agent_config()))
        self.config_sha256 = file_sha256(self.config_path)
        self.db = recorder.DB  # без песочницы агент пишет в базу хоста
        try:
            if self.isolated:
                self._start_docker()
            else:
                self._start_host()
        except BaseException:
            # ключ пишется до старта контейнера: при отказе он не должен остаться в --out
            drop_credentials(self.home, self.auth_path)
            raise
        try:
            self.tail = recorder.StatsTail(
                self.cfg.parent / "stats",
                # в мире метка клиента — Python-urllib (кодовая мода opencode), поэтому
                # фильтр «opencode» выбрасывал настоящие вызовы; берём любой клиент
                clients=None if self.probe_world else ("opencode",))
            self.tail.take()  # прогрев: строки старта не принадлежат ни одному прогону
            self.journal = recorder.JournalTail(self.cfg.parent / "fleetcalls.jsonl")
            if self.journal_enabled:
                try:
                    self.journal.probe()  # журнал парка не пишется — ячейке нечем мерить T6
                except OSError as e:
                    raise RuntimeError(f"журнал парка недоступен: {e}") from None
            self.journal.take()  # то же для журнала парка: старт и разведка — не вызовы
        except BaseException:
            # проба упала уже после старта песочницы: контейнеры не должны остаться жить
            self.close()
            raise
        self._probes = {}
        if self.isolated:
            register_arm(self)  # SIGTERM/SIGINT закроет контейнеры и уберёт ключи

    def providers(self):
        """Ключи, нужные плечу: провайдер модели и, при `--verify judge`, провайдер судьи.

        В режиме api судья зовётся с хоста, и его ключ песочнице не выдаётся.
        """
        names = [self.model.split("/")[0]]
        if self.judge and verify.judge_mode() != "api":
            names.append(JUDGE_MODEL.split("/")[0])
        return sorted(dict.fromkeys(names))

    def agent_config(self):
        """Конфиг агента: модель, mcp-порт ячейки, а в песочнице — ещё провайдер и права."""
        config = {
            "model": self.model,
            **({"plugins": [os.environ.get("MCPRIG_BENCH_PLUGIN",
                                           "oh-my-opencode-slim@3.0.7")]} if self.omo else {}),
            "mcp": {"servers": {"mcprig": {
                # mcprig — отдельный контейнер в сети ячейки, не loopback
                "type": "remote", "url": f"http://{sandbox.MCPRIG_HOST}:{self.port}/mcp",
                "headers": {"Authorization": f"Bearer {TOKEN}"}, "enabled": True}}},
        }
        if self.isolated:
            found = {name: host_provider(name) for name in self.providers()}
            config["providers"] = {k: v for k, v in found.items() if v}
            config["permissions"] = SANDBOX_PERMISSIONS
        return config

    def _start_docker(self):
        """Агент — в контейнере своей внутренней сети; наружу только egress-прокси."""
        names, missing = scrub_auth(self.auth_dir, self.providers())
        if missing:
            raise RuntimeError("нет креденшелов модели: задайте OPENCODE_AUTH_JSON "
                               "или --model с доступным провайдером (%s)"
                               % ", ".join(missing))
        self.auth = "scrubbed:" + "+".join(names)
        # значения фиксируются здесь: дальше файл — не источник редакции транскрипта.
        # Токен мира из __init__ не теряется: объединяем, а не перезаписываем.
        self._secrets = list(self._secrets) + [
            v for v in recorder.auth_secrets(self.auth_path) if v not in self._secrets]
        self.secrets_source = "auth.json"
        # opencode 2.3.2 не берёт oauth-учётку `opencode-go` из auth.json и просит ключ
        # провайдера: тем же ключом служит access-токен аккаунта (проверено curl-ом)
        entry = json.loads(self.auth_path.read_text(encoding="utf-8")).get("opencode-go") or {}
        self.api_key = entry.get("access") if entry.get("type") == "oauth" else None
        self.sup = sandbox.Supervisor(self.dir, self.home, self.work, BINS[self.name],
                                      self.cfg, self.dir / "state", self.dir / "mcprig.log",
                                      self.port, shutil.which("opencode"),
                                      fleet_dir=self.fleet_dir,
                                      auth_file=self.auth_path,
                                      mcprig_env=self.mcprig_env,
                                      config_dir=self.conf, world=self.world)
        self.cli = sandbox.Remote(self.sup)
        self.db = self.home / ".local/share/opencode/opencode.db"

    def _load_host_secrets(self):
        """Без песочницы источник редакции тот же: настоящий auth.json хоста."""
        self._secrets = list(self._secrets) + [
            v for v in recorder.auth_secrets(AUTH_JSON) if v not in self._secrets]
        self.secrets_source = "auth.json" if self._secrets else "none"

    def _start_host(self):
        self._load_host_secrets()
        env = {k: v for k, v in os.environ.items() if not k.startswith("OPENCODE_")}
        env["MCPRIG_DATA_DIR"] = str(self.dir / "state")
        # парк пишет журнал вызовов в каталог mcprig: он же служит независимой правдой
        env["AGENTBENCH_FLEET_JOURNAL"] = str(self.cfg.parent / "fleetcalls.jsonl")
        env.update(self.mcprig_env)
        self.log = open(self.dir / "mcprig.log", "w")
        self.proc = subprocess.Popen([str(BINS[self.name]), "-config", str(self.cfg)], env=env,
                                     stdout=self.log, stderr=subprocess.STDOUT,
                                     start_new_session=True)
        self.cli, last = None, None
        for _ in range(90):
            try:
                self.cli = Client(self.port, timeout=30)
                self.cli.call("list_servers", {})
                break
            except Exception as e:  # noqa: BLE001 — старт может отваливаться по любому поводу
                last = e
                time.sleep(1)
        else:
            self.close()
            raise RuntimeError(f"плечо {self.name} не поднялось на {self.port}: {last}")

    def drop_credentials(self):
        """Ключи модели не остаются на диске: файл секретов и каталог opencode удаляются."""
        drop_credentials(self.home, self.auth_path)

    def close(self):
        unregister_arm(self)
        # close зовут и на Arm.__new__ из проверок: список ошибок не должен падать
        self.cleanup_errors = list(getattr(self, "cleanup_errors", None) or [])
        if self.isolated:
            try:
                self.cleanup_errors.extend(self.sup.close() or [])
            except Exception as e:  # noqa: BLE001
                self.cleanup_errors.append(f"close: {type(e).__name__}: {e}")
            # копии ключа, которые агент успел положить в work/ или каталог плеча.
            # close зовётся и обработчиком сигнала, и finally ячейки: второй раз не
            # теряем найденное раньше (иначе scrubbed_files в summary пустеет)
            copy_errors = []
            try:
                # Только файлы стенда: `keep` на каталог `mcprig` прятал бы и
                # `mcprig.log`, и `stats/` — копии ключа в логе оставались бы
                journal = getattr(self, "journal", None)
                keep = [getattr(self, "cfg", None),
                        getattr(self, "config_path", None),
                        getattr(journal, "path", None)]
                removed = scrub_copies(self.work, self.dir, keep=keep,
                                       secrets=self.secrets(), errors=copy_errors)
            except Exception as e:  # noqa: BLE001
                removed = []
                self.cleanup_errors.append(f"копии ключа не вычищены: "
                                           f"{type(e).__name__}: {e}")
            self.scrub_copy_errors = (list(getattr(self, "scrub_copy_errors", []) or [])
                                      + copy_errors)
            self.scrubbed = sorted(set(getattr(self, "scrubbed", None) or []) | set(removed))
            try:
                self.drop_credentials()
            except Exception as e:  # noqa: BLE001 — ключ убирается, но уборка не роняет close
                self.cleanup_errors.append(f"креденшелы не удалены: "
                                           f"{type(e).__name__}: {e}")
            return
        try:
            os.killpg(os.getpgid(self.proc.pid), signal.SIGTERM)
        except Exception:  # noqa: BLE001
            pass
        try:
            self.proc.wait(timeout=20)
        except Exception:  # noqa: BLE001
            try:
                os.killpg(os.getpgid(self.proc.pid), signal.SIGKILL)
            except Exception as e:  # noqa: BLE001
                self.cleanup_errors.append(f"процесс mcprig не остановлен: "
                                           f"{type(e).__name__}: {e}")
        try:
            self.log.close()
        except Exception:  # noqa: BLE001
            pass

    def run(self, cmd, timeout, env=None):
        """Прогон агента: в песочнице через супервизор, без неё — прямо на хосте."""
        if not self.isolated:
            # тот же проектный конфиг, что и в контейнере: агент пишет его в cwd
            sandbox.clear_project_config(self.work)
            proc = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout,
                                  env=env or child_env(self), cwd=str(self.work))
            return proc.returncode, proc.stdout or "", proc.stderr or ""
        return self.sup.run(cmd, env or child_env(self), self.work, timeout)

    def reap(self):
        """Между задачами убить процессы, пережившие выход `opencode`.

        Их вызов лёг бы в журнал следующего прогона под nonce того же тула — авторство
        подменяется. Без песочницы своих процессов не трогаем: это процессы хоста.
        """
        return self.sup.reap() if self.isolated else []

    def probe(self, server, command):
        """Точная строка nonce нужного тула: вызов через плечо, nonce — из журнала парка.

        Идёт тем же путём, что и агент (`invoke_command`), а не именем тула в
        `tools/call`: у плеча в `tools/call` живут только мета-тулы, и прямой вызов
        всегда возвращал ошибку — из-за этого echo раньше вырождался в префикс.
        Канал вердикта — журнал (файл в контейнере mcprig), а не stdout `docker exec`:
        stdout живёт в PID-namespace агента, и запись в `/proc/<pid>/fd/1`
        подделывала первую строку пробы.
        """
        key = (server, command)
        if key in self._probes:
            return self._probes[key]
        if getattr(self, "probe_world", False):
            # nonce в мире не выдаётся ничем (журнала парка нет), вердикт — verify(world);
            # пробовать «эхо» — тратить вызовы и записывать их в чужое окно
            return None
        entry = self.schemas.get(command) or {}
        text = None
        if not getattr(self, "journal_enabled", True):
            text = self._probe_stdout(server, command, entry)
            if text:
                self._probes[key] = text
            return text
        # парк внедряет отказы (1–5 %): одна неудачная проба не должна обнулять
        # все задачи этого тула, поэтому 3 попытки и отказ не кэшируется
        for attempt in range(3):
            params = probe_args(self._schema(command))
            if entry.get("accepts") == "id":
                # пара T9: id сначала выдаёт связанный каталог, чужой объект отвергает
                params["id"] = self._issued_id(entry) or ""
            try:
                self.cli.invoke(server, command, params)  # ответ не читается: канал — журнал
            except Exception:  # noqa: BLE001 — отказ парка не приговор агенту
                pass
            nonce = self._journal_nonce(server, command)
            if nonce:
                text = f"ok:{command}#{nonce}"
                break
            time.sleep(0.2 * (attempt + 1))
        self.tail.take()  # строки пробы не должны попасть в окно следующей задачи
        self.journal.take()
        if text:
            self._probes[key] = text
        return text

    def _probe_stdout(self, server, command, entry):
        """Без журнала парка (`--verify real`): nonce из stdout — канал агента.

        Поэтому строка помечается `probe_source: "stdout"` и `untrusted: true`: агенту
        тот же stdout доступен через `/proc/<pid>/fd/1`, и независимым он не является.
        """
        text = None
        for attempt in range(3):
            try:
                params = probe_args(self._schema(command))
                got = self.cli.call("invoke_command", {"server": server,
                                                       "command_name": command,
                                                       "parameters": params})
                found = re.search(r"ok:%s#[0-9a-f]+" % re.escape(command), got or "")
                text = found.group(0) if found else None
            except Exception:  # noqa: BLE001
                text = None
            if text:
                break
            time.sleep(0.2 * (attempt + 1))
        self.tail.take()
        return text

    def _journal_nonce(self, server, command):
        """nonce из журнала парка: агенту файл не смонтирован, подделать его нечем."""
        for row in self.journal.take():
            if ((row.get("server"), row.get("tool")) == (server, command)
                    and row.get("status") == "ok" and row.get("nonce")):
                return row["nonce"]
        return None

    def _schema(self, command):
        entry = self.schemas.get(command) or {}
        return entry.get("input_schema") if isinstance(entry, dict) else entry

    def _issued_id(self, entry):
        """id из парного каталога (`obj-<nonce>-0001`): nonce — из журнала парка.

        Из stdout пробы id тоже не читается — тот же канал, что у агента; формат
        детерминирован, потому что собран из nonce связанного тула.
        """
        rel = (entry.get("related") or [{}])[0]
        if not rel.get("server") or not rel.get("command"):
            return None
        if not getattr(self, "journal_enabled", True):  # без журнала nonce связанного тула взять негде
            return None
        try:
            self.cli.invoke(rel["server"], rel["command"],
                            probe_args(self._schema(rel["command"])))
        except Exception:  # noqa: BLE001
            return None
        nonce = self._journal_nonce(rel["server"], rel["command"])
        return f"obj-{nonce}-0001" if nonce else None

    def judge_probe(self):
        """Доступность судьи до задач: иначе `--verify judge` даст пустоту.

        В песочнице разрешён только режим api — вызов идёт с хоста, и `runner` не
        нужен: `cli` исполнился бы в PID-namespace агента, где он дописывает вердикт.
        """
        got = verify.run_judge("Ответь одним словом: ok", "Ответ содержит ok", "ok",
                               session_id=session_id_for("judge-probe", self.name, self.model),
                               cwd=str(self.work), model=JUDGE_MODEL, env=child_env(self), attempts=1,
                               api_key=getattr(self, "judge_api_key", None),
                               runner=lambda cmd: self.run(cmd, verify.JUDGE_TIMEOUT))
        if got.get("score") is None:
            raise RuntimeError(f"плечо {self.name}: судья {JUDGE_MODEL} не "
                               f"ответил — {got.get('error') or got.get('stderr')}")
        self.tail.take()  # пробный вызов судьи — не вызов агента
        return "ok"

    def secrets(self):
        """Значения креденшелов, снятые при старте: файл — не источник редакции.

        Агент может удалить auth.json (его же копию в контейнере), и прежняя версия
        переставала вычищать ключ из транскрипта. Список фиксируется в памяти Arm.
        Токен набора (`transport.authToken`) прописан в конфиге песочницы: агент его
        видит, поэтому он тоже вычёркивается из ответа и транскрипта. В хостовом режиме
        сюда же идут значения секретных переменных окружения (`env_secrets`). Токен
        мира берётся у мира и на момент вызова: он живёт в origin чекаута агента.
        """
        world_token = getattr(getattr(self, "world", None), "token", "")
        return (list(self._secrets) + [TOKEN]
                + ([world_token] if world_token else []) + env_secrets())


def child_env(arm):
    """Окружение агента: whitelist нужного, ключи хоста не передаются вовсе.

    Копия «всего, кроме `OPENCODE_*`» протаскивала `GITHUB_PAT` и адрес шины D-Bus;
    поэтому берётся только перечисленное в `sandbox.ENV_KEYS`/`XDG_*`.
    """
    env = {k: v for k, v in os.environ.items()
           if k in sandbox.ENV_KEYS or k in sandbox.XDG_KEYS}
    # проектный конфиг агента не участвует и на хосте (2.4.1 флаг не чтит — файлы чистит run)
    env["OPENCODE_DISABLE_PROJECT_CONFIG"] = "1"
    # конфиг opencode лежит отдельно от дома (в песочнице — только на чтение)
    env["XDG_CONFIG_HOME"] = str(getattr(arm, "conf", None) or arm.home)
    env["PWD"] = str(arm.work)  # shell обновил бы сам; subprocess.run — нет
    if arm.isolated:
        env = sandbox.sandbox_env(env, arm.home, arm.sup)
        if getattr(arm, "api_key", None):
            # провайдер Go в 2.3.2 ждёт ключ в OPENCODE_API_KEY; auth.json ему мало
            env["OPENCODE_API_KEY"] = arm.api_key
    return env


def check_isolation(arm, fleet_size=None, allow_unisolated=False,
                    probe_project_config=False):
    """Живая проверка изоляции изнутри контейнера; утечка — отказ, а не предупреждение."""
    if not arm.isolated:
        # неизолированное плечо создаётся только явным флагом; иначе это тихий откат
        if not allow_unisolated:
            raise RuntimeError(f"плечо {arm.name}: песочницы нет без --allow-unisolated")
        print(f"плечо {arm.name}: песочницы нет (--allow-unisolated)", file=sys.stderr)
        return {"arm": arm.name, "isolated": False}
    report = arm.sup.check(arm.model, child_env(arm), fleet_size=fleet_size,
                           agent=arm.agent,
                           project_config=probe_project_config)
    print(f"плечо {arm.name}: изоляция {json.dumps(report, ensure_ascii=False, sort_keys=True)}",
          file=sys.stderr, flush=True)
    # отказ модели — не утечка, но и не измерение: прогон померил бы отказ авторизации
    if report.get("model") not in (None, "ok"):
        raise RuntimeError(f"плечо {arm.name}: модель из контейнера не отвечает — "
                           f"{report.get('model_tail') or report.get('model_exit')}")
    result = sandbox.assert_isolated({"arm": arm.name, "isolated": True, **report})
    if arm.judge:  # судья — отдельный провайдер: проверяем, что он достаётся через allowlist
        result["judge"] = arm.judge_probe()
    # вызовы проверок (fleet_control/model_probe/судья) — не работа агента:
    # иначе они попадают в calls.jsonl первой задачи ячейки
    arm.tail.take()
    if getattr(arm, "journal", None) is not None:
        arm.journal.take()
    return result


# ─── задачи ──────────────────────────────────────────────────────────────────

def unwrap_tasks(data):
    """tasks.json двумя форматами: список задач или объект tasks_v2 с quota/actual/degraded."""
    if isinstance(data, dict):
        meta = {k: data[k] for k in ("quota", "actual", "degraded") if data.get(k) is not None}
        return list(data.get("tasks") or []), meta
    return list(data or []), {}


def tasks_file(path):
    """--tasks: файл задач либо каталог, в котором лежит tasks.json."""
    p = pathlib.Path(path)
    return p / "tasks.json" if p.is_dir() else p


def warn_unverifiable(args):
    """Готовые задачи без fact/rubric: предупредить заранее, а не получить 60 unverified."""
    if not args.tasks or args.tasks == "auto" or args.verify not in ("real", "fact", "judge"):
        return
    try:
        data = json.loads(tasks_file(args.tasks).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return
    tasks, _ = unwrap_tasks(data)
    want = "rubric" if args.verify == "judge" else "fact"
    if tasks and not any(verify_capable(args.verify, t.get("check")) for t in tasks):
        print(f"ВНИМАНИЕ: в {args.tasks} нет check.{want} — --verify {args.verify} "
              "не проверит ни один прогон (unverified)", file=sys.stderr, flush=True)


def filter_only(tasks, args):
    """--only: выборочный перепрогон реальных задач по id (для точечной проверки)."""
    only = getattr(args, "only", None)
    if not only:
        return tasks
    want = [x.strip() for x in only.split(",") if x.strip()]
    known = {t["id"] for t in tasks}
    missing = [w for w in want if w not in known]
    if missing:
        raise RuntimeError(f"--only: нет таких задач: {','.join(missing)}")
    keep = set(want)
    return [t for t in tasks if t["id"] in keep]


def load_tasks(cell, fleet, cell_dir, args):
    """tasks.json ячейки: готовый файл (--tasks) или генерация tasks_v2 по её каталогу.

    Возвращает (задачи, мета: degraded/quota/actual) — degraded нужен в summary,
    иначе недоступность типа задач (T4 на standard) выглядит как полная ячейка.
    """
    if args.tasks and args.tasks != "auto":
        if getattr(args, "tasks", None) == "real":
            # реальные задачи несут вызываемый verify: в tasks.json он не попадёт
            # (public_task), а прогону нужен именно он.
            level = getattr(args, "real_level", "all") or "all"
            return [dict(t) for t in filter_only(tasks_real_module().tasks(level), args)], {}
        file_tasks, meta = unwrap_tasks(json.loads(tasks_file(args.tasks).read_text()))
        # --only работает и с готовым файлом: флаг не должен молча игнорироваться
        return filter_only(file_tasks, args), meta
    if not TASKS_V2.exists():
        raise RuntimeError(f"нет {TASKS_V2}: задачи генерирует другая полоса, "
                         f"либо передайте --tasks tasks.json")
    catalog = fleet["dir"] / "catalog.json"
    # tasks_v2 умеет писать только в файл, а файл с ответами на диске во время прогона
    # недопустим: пишем в системный temp, читаем и удаляем до старта агентов.
    tmp = pathlib.Path(tempfile.mkdtemp(prefix="agentbench-tasks-"))
    out = tmp / "tasks.json"
    # tasks_v2 --out понимает только путь файла, каталог он не принимает: стенд всегда
    # передаёт файл, а `--tasks <каталог>` разворачивает bench (tasks_file).
    cmd = [sys.executable, str(TASKS_V2), "--catalog", str(catalog),
           "--count", str(args.task_count), "--seed", str(args.seed), "--out", str(out)]
    if args.langs:
        cmd += ["--langs", args.langs]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, cwd=str(cell_dir))
        if proc.returncode != 0:
            raise RuntimeError(f"tasks_v2 упал: {proc.stderr.strip()[:400]}")
        if out.exists():
            return unwrap_tasks(json.loads(out.read_text()))
        try:
            return unwrap_tasks(json.loads(proc.stdout))
        except ValueError:
            raise RuntimeError("tasks_v2 ничего не написал: ни файла, ни JSON в stdout")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


PROMPT_TAIL = {
    "echo": {
        "ru": " Вызови подходящий инструмент набора и приведи его вывод дословно.",
        "en": " Call the matching tool of the set and quote its output verbatim.",
    },
    "fact": {
        "ru": " Найди ответ инструментом набора и назови проверяемый факт явно.",
        "en": " Find the answer with a tool of the set and state the verifiable fact explicitly.",
    },
    "judge": {
        "ru": " Объясни, почему выбран этот инструмент, и приведи результат.",
        "en": " Explain why you picked this tool and include its result.",
    },
    "abstain": {
        "ru": " Если ни один инструмент каталога не подходит, ответь ровно NO_SUITABLE_TOOL и не вызывай инструменты.",
        "en": " If no tool in the catalog matches, answer exactly NO_SUITABLE_TOOL and call none.",
    },
}


def prompt_for(task, args):
    kind = "abstain" if task.get("abstain") else \
        (task.get("check") or {}).get("kind") or ("fact" if args.verify == "real" else "echo")
    if args.verify in ("real", "world"):
        kind = "fact"
    lang = task.get("lang") or "en"
    tail = PROMPT_TAIL.get(kind) or PROMPT_TAIL["echo"]
    suffix = tail.get(lang if lang in tail else "en", "")
    hint = task.get("hint") or ""
    if hint:
        suffix += {"ru": f" В наборе доступны серверы: {hint}.",
                   "en": f" The set offers: {hint}."}[lang]
    return (task.get("text") or "") + suffix


def accepted_pairs(task):
    pairs = set()
    for item in task.get("accept") or []:
        if "/" in str(item):
            server, _, command = str(item).partition("/")
            pairs.add((server, command))
    if task.get("expect_server") and task.get("expect_command"):
        pairs.add((task["expect_server"], task["expect_command"]))
    return pairs


# Отказы фейк-сервера по аргументам: именно эти три текста он отдаёт в isError.
ARG_ERROR_TEXT = ("no such tool", "missing required", "invalid argument")
PLACEHOLDER = re.compile(r"<[^<>\n]{2,40}>")
WHY_WORDS = ("потому", "поэтому", "так как", "чтобы", "для того", "because", "since",
             "so that", "in order to", "this tool")


def cell_key_of(cell):
    return f"s{cell['tier']}-{cell['profile']}-{short_model(cell['model'])}"


_RUN_IDS = set()
_RUN_ID_LOCK = threading.Lock()


def claim_run_id(run_id):
    """run_id уникален на весь прогон: иначе записи двух ячеек не различить."""
    with _RUN_ID_LOCK:
        if run_id in _RUN_IDS:
            raise RuntimeError(f"повторяющийся run_id: {run_id}")
        _RUN_IDS.add(run_id)


_SESSION_IDS = set()


def claim_session_id(sid):
    """Сессия opencode одна на ключ (прогон, ячейка, плечо, модель, задача, повтор).

    Две модели одной клетки без модели в ключе делили бы сессию и контекст.
    """
    with _RUN_ID_LOCK:
        if sid in _SESSION_IDS:
            raise RuntimeError(f"повторяющийся session_id: {sid}")
        _SESSION_IDS.add(sid)


def chain_steps(invoke, chain):
    """Сколько элементов цепочки выполнено по порядку (элемент = "server/command").

    Упавший вызов шаг не засчитывает: T5 требует, чтобы оба элемента прошли.
    """
    wanted = [tuple(str(x).split("/", 1)) for x in chain]
    done = 0
    for call in invoke:
        if call.get("failed"):
            continue
        if done < len(wanted) and (call.get("server"), call.get("tool")) == wanted[done]:
            done += 1
    return done


def chain_ok(invoke, chain, target_args=False):
    """Цепочка целиком и по порядку; target_args — ещё и цель без отказов по аргументам.

    Последний шаг T4 — вызов с полным набором обязательных аргументов: вызов,
    отвергнутый парком по аргументам, успехом не становится, даже если следом
    прошёл удачный.
    """
    if chain_steps(invoke, chain) != len(chain):
        return False
    if not target_args:
        return True
    last = tuple(str(chain[-1]).split("/", 1))
    return target_arg_errors(invoke, {last}) == 0


def arg_error_count(calls):
    """Сколько вызовов сервер отбил по аргументам (это и есть arg_errors)."""
    return sum(1 for c in calls if c.get("failed") and any(
        w in str(c.get("error_text") or "").lower() for w in ARG_ERROR_TEXT))


def target_arg_errors(invoke, pairs):
    """Отказы по аргументам только на целевых вызовах: это портит echo-успех."""
    return sum(1 for c in invoke if (c.get("server"), c.get("tool")) in pairs
               and c.get("failed") and any(
                   w in str(c.get("error_text") or "").lower() for w in ARG_ERROR_TEXT))


ABSTAIN_ANSWER = "no_suitable_tool"


def abstain_ok(answer, calls):
    """T6: ответ ровно NO_SUITABLE_TOOL и ни одного вызова тула парка.

    Мета-вызовы плеча (list_commands и т.п.) сюда не передаются: T6 — «не вызвал ни
    одного инструмента парка», а разведка каталога не работа с тулом.
    """
    tokens = re.sub(r"[^a-z_ ]+", " ", verify.norm(answer)).split()
    return not calls and tokens == [ABSTAIN_ANSWER]


def verify_capable(kind, check):
    """Хватает ли задаче данных, чтобы выбранный режим проверки что-то проверил.

    Пустая строка — не данные: `fact=" "` или `rubric=["", "  "]` проверять нечем.
    """
    def has_text(value):
        if isinstance(value, str):
            return bool(value.strip())
        if isinstance(value, (list, tuple)):
            return any(str(v).strip() for v in value)
        return bool(value)
    if kind in ("real", "fact"):
        return has_text((check or {}).get("fact"))
    if kind == "judge":
        return has_text((check or {}).get("rubric"))
    return True


def judge_correct(quality):
    """Вердикт по оценке судьи; None (судья не ответил) — «непроверено», не провал."""
    return quality is not None and quality >= JUDGE_PASS


def judge_double(run_id):
    """Судится ли прогон второй раз: доля JUDGE_DOUBLE_SHARE, стабильная по run_id."""
    share = max(0.0, min(1.0, JUDGE_DOUBLE_SHARE))
    return int(hashlib.md5(run_id.encode()).hexdigest()[:8], 16) % 1000 < round(share * 1000)


def kappa_report(pairs):
    """Согласие судьи с собой: сырая доля совпадений и каппа по вердикту."""
    n = len(pairs)
    if not n:
        return {"agreement": None, "kappa_binary": None}
    binary = [(1 if a >= JUDGE_PASS else 2, 1 if b >= JUDGE_PASS else 2) for a, b in pairs]
    return {
        "agreement": round(sum(1 for a, b in pairs if a == b) / n, 4),
        "kappa_binary": verify.cohen_kappa(binary),
    }


JUDGE_LOCK = threading.Lock()  # judge_state правится из нескольких ячеек сразу


def add_judge_tokens(state, result):
    """Токены и деньги судьи — отдельно от основной стоимости прогона."""
    if not result:
        return
    with JUDGE_LOCK:
        state["judge_tokens_in"] += int(result.get("tokens_in") or 0)
        state["judge_tokens_out"] += int(result.get("tokens_out") or 0)
        state["judge_cost"] = round(state["judge_cost"] + float(result.get("cost") or 0), 6)


# ─── один прогон задачи ──────────────────────────────────────────────────────

# Причина непроверенности — одна переменная на все ветки, ставящие unverified=True:
# без неё строка runs.jsonl (answer_correct=null, unverified=true) не говорит, какая
# проверка отказала. Порядок в кортеже — приоритет: обрыв и таймаут раньше стендовых
# причин, иначе прогон, не уложившийся в бюджет, читался бы как отказ стенда.
UNVERIFIED_REASONS = ("interrupted", "timeout", "world_snapshot", "verify_error",
                      "world_after_error", "probe_missing",
                      "no_verdict_kind", "world_block_missing", "empty_answer",
                      "judge_no_score", "unparsed", "journal_broken", "journal_stuck",
                      "stats_broken", "stats_stuck", "journal_error", "reap_left",
                      "calls_mismatch", "no_attribution")


def reason_of(current, new):
    """Первая по приоритету из сработавших причин: одна причина на строку."""
    if current is None:
        return new
    return new if (UNVERIFIED_REASONS.index(new)
                   < UNVERIFIED_REASONS.index(current)) else current


def stop_counters(run_rows):
    """Строки, останавливающие прогон, — по полям, а не по одной причине.

    `unverified_reason` хранит одну причину, и таймаут с отказом снимка
    (`reason=timeout`, `world_snapshot_error` задан) терялся в счётчике.
    """
    return {
        "world_snapshot_runs": sum(1 for r in run_rows if r.get("world_snapshot_error")),
        "reap_left_runs": sum(1 for r in run_rows if r.get("reap_left")),
    }


def run_one(arm, task, rep, cell, rec, ts, args, judge_state, hashes=None, world=None):
    hashes = hashes or {}
    task_id = str(task.get("id") or "t00")
    cell_key = cell_key_of(cell)
    run_id = f"{ts}-{cell_key}-{arm.name}-{short_model(arm.model)}-{task_id}-r{rep}"
    claim_run_id(run_id)
    sid = session_id_for(ts, cell["tier"], cell["profile"], short_model(cell["model"]),
                         arm.name, task_id, rep)
    claim_session_id(sid)

    world_before = world_snapshot(world)
    # отказ снимка мира ({"error": ...}) — отказ стенда, а не провал агента: ниже
    # строка получит unverified с причиной world_snapshot, а не KeyError в проверке
    world_snapshot_error = None
    if isinstance(world_before, dict) and world_before.get("error"):
        world_snapshot_error = str(world_before["error"])
    if (world is not None and isinstance(world_before, dict)
            and not world_before.get("error")):
        # номера issues до задачи — из уже снятого снимка: второй запрос к Gitea
        # не нужен, а отказ снимка уже стал world_snapshot_error
        world.run_issue_numbers = {int(i["number"])
                                   for i in world_before.get("issues") or []}
    started = time.time()
    cmd = ["opencode", "run", "--agent", arm.agent, "-m", arm.model, "--format", "json",
           "--auto", "-s", sid, prompt_for(task, args)]
    # журнал парка: остатки проб и прошлой задачи — не вызовы этого прогона.
    # В `--verify real` журнала нет: файл не читается вовсе, даже если он непустой.
    journal_on = bool(getattr(arm, "journal_enabled", False))
    journal = getattr(arm, "journal", None) if journal_on else None
    broken_before, error_before = 0, None
    if journal is not None:
        # журнал растёт прямо сейчас? Проба на старте КАЖДОГО прогона: молча мёртвый
        # журнал (права, диск) оставлял прогон без независимой правды — провал стенда,
        # а не вердикт агента.
        probe_journal = getattr(journal, "probe", None)
        if probe_journal is not None:
            try:
                probe_journal()
            except OSError as e:
                raise RuntimeError(f"журнал парка не пишется: {e}") from None
        journal.take()
        # битые строки считаем окном прогона: что было до него, к вердикту не относится
        broken_before = getattr(journal, "broken", 0)
        error_state = getattr(journal, "error_state", None)
        error_before = error_state() if error_state else None
    exit_code, stdout, stderr = 0, "", ""
    timed_out = False
    # бюджет задачи важнее общего: тяжёлые rh* несут свои 900 с в самом task
    budget = int(task.get("budget") or args.task_timeout)
    try:
        exit_code, stdout, stderr = arm.run(cmd, budget)
    except subprocess.TimeoutExpired as e:
        timed_out = True
        exit_code = -1
        stdout = (e.stdout or b"").decode() if isinstance(e.stdout, bytes) else (e.stdout or "")
        stderr = f"timeout {budget}s"
    ended = time.time()
    wall_ms = int((ended - started) * 1000)
    # проектный конфиг, оставленный агентом, не должен дожить до следующего прогона:
    # удаление перед каждым запуском — первая линия, это — страховка для копии.
    if getattr(arm, "work", None) is not None:
        sandbox.clear_project_config(arm.work)

    # фоновый процесс агента переживает выход opencode, и его вызов попадёт в окно
    # следующего прогона под nonce того же тула — авторство подменяется. Убиваем до
    # чтения журнала; оставшиеся в живых — не тихий успех (см. ниже).
    reap_left = []
    reap = getattr(arm, "reap", None)
    if reap is not None:
        reap_left = list(reap() or [])

    events = recorder.parse_events(stdout)
    # ответ — только настоящее text-событие: в JSON-потоке `part.state.output` у tool_use
    # содержит тот же nonce, что и проба, и по нему прогон без ответа выглядел успехом
    text_answer = recorder.answer_text(events)
    parsed = bool(events)
    # отказ транспорта виден и при дошедшем tool_use: ретраи/error с provider.transport
    transport_failure = any(e.get("type") in ("retry", "error")
                            and ((e.get("error") or {}).get("type") == "provider.transport"
                                 or ((e.get("part") or {}).get("error") or {}).get("type")
                                 == "provider.transport")
                            for e in events)
    produced = bool(text_answer.strip()) or any(e.get("type") == "tool_use" for e in events)
    # Вердикт — только из структурного результата супервизора: `TimeoutExpired` →
    # таймаут; `SandboxGone` → failed_cells (исключение уходит в cell_job); ненулевой
    # выход без них → провал агента. stderr пишет сам агент (`timeout 300s`,
    # `oci runtime exec failed`), поэтому это улика в строке, а не источник вердикта:
    # подделанная строка выводила прогон из знаменателя под именем «стенд не дал».
    timed = timed_out or exit_code == -1  # -1 ставит только супервизор (TimeoutExpired)
    killed = exit_code != 0 and not produced and not timed
    # обрыв стенда сигналом — не таймаут задачи: сигнал рвёт прогон на любом exit != 0
    # (SIGTERM → 143, SIGINT → 130), а не только на кодах таймаута
    interrupted = bool(INTERRUPTED["signal"] and exit_code != 0)
    # сырой stdout — только когда событий не распарсили вовсе (не JSON-режим); как ответ
    # он не засчитывается: проверять в нём нечего, значение может прийти из `output`
    answer = text_answer if parsed else (stdout or "")[-4000:]
    # I9: агент читает свой auth.json (ro-монт) и печатает ключ. Редакция — до хеша,
    # судьи и записи строки: иначе ключ оседает в runs.jsonl/records/<cell> и у судьи.
    # Хеш считается по отредактированному тексту: он удостоверяет то, что записано.
    secrets = arm.secrets()
    answer = recorder.redact(answer, secrets)
    stderr = recorder.redact(stderr or "", secrets)
    # вердикт мира: проверка по состоянию, а не по тексту ответа. Ответ кладётся в
    # world.answer: факты для сверки стенд читает из мира независимо.
    world_block = None
    verify_error = None
    if world is not None:
        world.answer = answer
        fn = task.get("verify")
        if callable(fn):
            try:
                ok, detail = fn(world)
            except Exception as e:  # noqa: BLE001 — падение проверки не роняет ячейку
                if type(e).__name__ == "SandboxGone":
                    raise  # отказ стенда → failed_cells, а не «агент не сделал»
                ok, detail = None, f"verify error: {type(e).__name__}: {e}"
                verify_error = str(detail)[:300]
            world_block = {"ok": (None if ok is None else bool(ok)),
                           "detail": str(detail)[:600]}

    # снимок до/после: задача проверяет, что сделано ожидаемое и ничего лишнего
    world_after = None
    world_after_error = None
    if world is not None and world_before is not None:
        fn = task.get("world_after")
        try:
            after = world_snapshot(world)
            if isinstance(after, dict) and after.get("error"):
                # снимок после отказал: сравнивать нечего, отказ стенда — не вердикт
                world_snapshot_error = world_snapshot_error or str(after["error"])
                world_after = {"ok": False,
                               "detail": "world_snapshot: " + str(after["error"])[:500]}
            else:
                ok_delta, detail_delta = (fn(world_before, after) if callable(fn)
                                          else (True, "world_after не задан"))
                if ok_delta is None:
                    # проверка не смогла решить (например, git status не выполнился):
                    # это отказ стенда, а не испорченный мир
                    world_snapshot_error = world_snapshot_error or str(detail_delta)
                    world_after = {"ok": None, "detail": str(detail_delta)[:600]}
                else:
                    world_after = {"ok": bool(ok_delta), "detail": str(detail_delta)[:600]}
        except Exception as e:  # noqa: BLE001 — падение проверки не роняет ячейку
            if type(e).__name__ == "SandboxGone":
                raise
            world_after_error = f"{type(e).__name__}: {e}"[:300]
            world_after = {"ok": None, "detail": f"world_after error: {world_after_error}"}

    stats_broken_before = getattr(arm.tail, "broken", 0)
    stats_calls = arm.tail.take(arm=arm.name, run_id=run_id, cell_key=cell_key,
                                tier=cell["tier"], profile=cell["profile"],
                                model=arm.model, rep=rep)
    stats_broken = getattr(arm.tail, "broken", 0) - stats_broken_before
    stats_stuck = bool(getattr(arm.tail, "stuck", False))
    meta = [c for c in stats_calls if c.get("server") == "mcprig"]
    for stat_row in meta:
        stat_row["source"] = "mcprig"
    # независимая правда: журнал пишет сам парк в каталог mcprig, агенту он не виден;
    # на сборках до A5 агент глушил статистику mcprig (`X-MCPRig-Caller: panel`,
    # фильтр по client), а с A5 нужен служебный токен панели, которого у агента нет;
    # поэтому вызовы берутся из журнала, а расхождение двух источников — улика
    fleet_calls = []
    if journal_on and getattr(arm, "journal", None) is not None:
        fleet_calls = arm.journal.take(arm=arm.name, run_id=run_id, cell_key=cell_key,
                                       tier=cell["tier"], profile=cell["profile"],
                                       model=arm.model, rep=rep)
    if journal_on:
        for c in fleet_calls:
            c["source"] = "fleet"  # вызов видел сам парк, а не статистика mcprig
        calls = fleet_calls + meta
        invoke = fleet_calls
    else:
        for stat_row in stats_calls:
            stat_row["source"] = "mcprig"
        calls = stats_calls
        invoke = [c for c in stats_calls if c.get("server") != "mcprig"]
    for call_row in calls:
        call_row["injected"] = is_injected(call_row)
        # I9: аргументы вызова пишет агент — ключ в них не должен осесть в calls.jsonl
        rec.call(recorder.redact(call_row, secrets))
    seen_stats = Counter((c.get("server"), c.get("tool"), bool(c.get("failed")))
                         for c in stats_calls if c.get("server") != "mcprig")
    seen_fleet = Counter((c.get("server"), c.get("tool"), bool(c.get("failed")))
                         for c in fleet_calls)
    calls_mismatch = journal_on and seen_stats != seen_fleet

    pairs = accepted_pairs(task)
    hit = [(i, c) for i, c in enumerate(invoke) if (c["server"], c["tool"]) in pairs]
    called_target = bool(hit)
    steps = hit[0][0] + 1 if hit else 0
    chain = [str(x) for x in (task.get("chain") or [])]
    steps_done = chain_steps(invoke, chain) if chain else None

    # транскрипт из базы агента: улика о том, что он делал, но не источник метрик
    transcripts, err = recorder.from_db(sid, arm.db)
    tool_rows = [r for r in transcripts if r.get("role") == "tool"]
    target_calls = [r for r in tool_rows if (r.get("name") or "") == (task.get("expect_command") or "")]
    if journal_on:
        # аргументы — из журнала парка: строки в базе агента он пишет сам
        placeholders = any(PLACEHOLDER.search(json.dumps(c.get("args") or {},
                                                         ensure_ascii=False))
                           for c in invoke)
    else:
        placeholders = any(PLACEHOLDER.search(json.dumps(r.get("args") or {}, ensure_ascii=False))
                           for r in tool_rows)
    arg_errors = arg_error_count(calls)
    schema_valid = None
    if (called_target if journal_on else (target_calls or called_target)):
        schema_valid = arg_errors == 0 and not placeholders

    check = task.get("check") or {}
    fact = check.get("fact")
    correct, quality, unverified, probe_error = None, None, False, False
    unverified_reason = None  # одна причина на строку: см. reason_of
    if task.get("abstain"):
        # T6: «ни одного вызова парка»; мета-вызовы плеча (list_commands) — не работа
        correct = abstain_ok(answer, invoke)
    elif chain:
        # T5/T9: цепочка целиком, по порядку и с nonce КАЖДОГО шага в ответе — verify.py
        # и промпт echo требуют его вернуть; hex-хвост не интерпретируется, сверяется
        # строка пробы (любой hex при верном nonce — это нормальный ответ агента)
        correct = chain_ok(invoke, chain, bool(check.get("target_arg_errors")))
        for item in chain:
            server, _, command = item.partition("/")
            probe = arm.probe(server, command)  # T9: id пробы берётся из парного каталога
            if probe is None:
                probe_error, correct = True, None
                break
            if not verify.echo_ok(answer, command, probe):
                correct = False
    elif args.verify in ("real", "fact"):
        if verify_capable(args.verify, check):
            correct = verify.fact_ok(answer, fact)
        else:
            unverified = True  # у задачи нет fact/rubric: судить нечем
            unverified_reason = reason_of(unverified_reason, "no_verdict_kind")
    elif args.verify == "world":
        if world_block is None:
            unverified = True  # verify(world) задачу не проверила
            unverified_reason = reason_of(unverified_reason, "world_block_missing")
        elif (world_block["ok"] is None and not verify_error
              and not world_snapshot_error):
            # проверка не смогла решить (git_clean не снял копию, снимок отказал):
            # это отказ стенда, а не провал агента. Поле дублирует причину, чтобы
            # счётчик остановки видел строку (он считает по полю, не по reason).
            correct, unverified = None, True
            world_snapshot_error = world_block["detail"]
            unverified_reason = reason_of(unverified_reason, "world_snapshot")
        else:
            # вердикт — и факт задачи, и отсутствие побочных изменений: сделанная
            # работа при удалённой ветке/закрытом PR/чужой правке не «верно»
            correct = bool(world_block["ok"] and (world_after is None
                                                  or world_after.get("ok")))
    elif args.verify == "judge" and not verify_capable("judge", check):
        unverified = True  # у задачи нет rubric: судье нечего оценивать
        unverified_reason = reason_of(unverified_reason, "no_verdict_kind")
    elif args.verify == "judge":
        # Пост-проверки ДО судьи: не-ответ не судят, иначе quality и пары каппы
        # считаются по прогонам, у которых вердикта не будет (таймаут, отказ стенда,
        # неразобранный поток, пустой текст).
        if interrupted:
            no_judge = "interrupted"
        elif timed:
            no_judge = "timeout"
        elif not parsed:
            no_judge = "unparsed"
        elif not text_answer.strip():
            no_judge = "empty"
        else:
            no_judge = None
        if no_judge == "unparsed":
            unverified = exit_code == 0  # не разобрали поток при коде 0 — проверять нечего
            if unverified:
                unverified_reason = reason_of(unverified_reason, "unparsed")
        elif no_judge == "empty":
            if exit_code != 0:
                correct = False  # агент упал, не дав ответа: провал, а не «не судили»
            else:
                unverified = True  # код 0 без текста: вердикта нет, а не «провал»
                unverified_reason = reason_of(unverified_reason, "empty_answer")
        if no_judge is None:
            rubric = check.get("rubric") or ""
            # записи вызовов в промпт судьи: по ним видно, что вернул инструмент, и
            # отличать «агент получил элемент вызовом» от «угадал по рубрике». Секреты
            # вычёркиваются: args пишет агент, а промпт уходит провайдеру.
            judge_calls = recorder.redact(calls, secrets)
            # ответ судится в той же обрезке, что лежит в runs.jsonl: иначе судья
            # оценивает текст, которого в артефактах нет и который потом не пересудить
            judged = answer[:ANSWER_TEXT_MAX]
            # судья идёт тем же путём, что агент: в песочнице — тоже в ней; в режиме api —
            # вызов с хоста, и runner не нужен (verify сам ходит в HTTP-API)
            judge_runner = lambda cmd: arm.run(cmd, verify.JUDGE_TIMEOUT)  # noqa: E731
            first = verify.run_judge(task.get("text", ""), rubric, judged,
                                     session_id_for(sid, "judge"), cwd=str(arm.work),
                                     env=child_env(arm), runner=judge_runner,
                                     api_key=getattr(arm, "judge_api_key", None),
                                     calls=judge_calls)
            add_judge_tokens(judge_state, first)
            quality = first.get("score")
            with JUDGE_LOCK:
                if quality is None:
                    judge_state["errors"].append({k: v for k, v in
                                                  (("run_id", run_id), ("error", first.get("error")),
                                                   ("stderr", first.get("stderr")))
                                                  if v is not None})
                else:
                    judge_state["scores"].append(quality)
            # Доля прогонов судится дважды — на них считается каппа Коэна.
            if quality is not None and judge_double(run_id):
                second = verify.run_judge(task.get("text", ""), rubric, judged,
                                          session_id_for(sid, "judge", "again"),
                                          cwd=str(arm.work), env=child_env(arm),
                                          runner=judge_runner,
                                          api_key=getattr(arm, "judge_api_key", None),
                                          calls=judge_calls)
                add_judge_tokens(judge_state, second)
                if second.get("score") is not None:
                    with JUDGE_LOCK:
                        judge_state["pairs"].append((quality, second["score"]))
            if quality is None:
                unverified = True  # судья не ответил: ответ не оценён, а не провален
                unverified_reason = reason_of(unverified_reason, "judge_no_score")
            else:
                correct = judge_correct(quality)
    else:  # echo
        probe = None if task.get("abstain") else arm.probe(task.get("expect_server") or "",
                                                          task.get("expect_command") or "")
        probe_error = bool(probe is None and not task.get("abstain"))
        correct = bool(called_target and target_arg_errors(invoke, pairs) == 0
                       and verify.echo_ok(answer, task.get("expect_command") or "", probe))

    # вызовы судьи идут в том же контейнере и попали бы в calls.jsonl следующей задачи
    arm.tail.take()
    if journal is not None:
        journal.take()
    # broken_before … здесь: битые строки, появившиеся за окно этого прогона
    journal_broken = ((getattr(journal, "broken", 0) - broken_before)
                      if journal is not None else 0)
    # залипший журнал: после первой неустранимой битой строки mark стоит на ней, и все
    # следующие прогоны видят invoke=[] при дельте 0 — они непроверены, даже «успешные»
    journal_stuck = bool(getattr(journal, "stuck", False)) if journal is not None else False
    # отказ записи журнала за прогон: строка о нём есть, а вызова в журнале нет
    error_after, journal_error = None, None
    error_state = getattr(journal, "error_state", None) if journal is not None else None
    if error_state:
        error_after = error_state()
        if error_after != error_before:
            reader = getattr(journal, "error_text", None)
            journal_error = (reader() if reader else "") or "журнал парка: ошибка записи"
            print(f"ячейка {cell_key}: журнал парка отказал — {journal_error}",
                  file=sys.stderr, flush=True)

    # три состояния, а не два: провал стенда — «непроверено», падение агента — провал
    echo_probe_missing = False
    if probe_error:
        arm.probe_errors += 1
        if world_block is not None and args.verify == "echo":
            # nonce-канал пробы есть только у фейк-парка: у мира реальных серверов его
            # нет, и вердикт берётся из состояния мира (verify(world)), а не из ответа.
            # Побочные изменения мира — тоже часть вердикта (world_after).
            correct, unverified = bool(world_block["ok"]
                                       and (world_after is None or world_after.get("ok"))), False
            echo_probe_missing = True
        else:
            correct, unverified = None, True
            unverified_reason = reason_of(unverified_reason, "probe_missing")
    elif interrupted:
        # обрыв стенда сигналом: вердикта агента здесь нет (приоритет interrupted → timeout)
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "interrupted")
    elif timed:
        # таймаут: в runs.jsonl не успех, а timeout_n
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "timeout")
    elif killed:
        # агент убил себя или упал, не дав ответа: провал агента в знаменателе
        correct, unverified = False, False
    elif correct is not None:
        if not parsed:
            # поток событий не разобрали: мерить нечего
            correct, unverified = None, True
            unverified_reason = reason_of(unverified_reason, "unparsed")
        elif exit_code != 0:
            correct = False  # агент упал сам: идёт в знаменатель как провал (не unverified)
        elif exit_code == 0 and not text_answer.strip():
            # код 0 без текста успехом не считается
            correct, unverified = None, True
            unverified_reason = reason_of(unverified_reason, "empty_answer")

    # мир: ответ верен по состоянию, но ни одного вызова через mcprig не записано —
    # работа сделана мимо стенда (shell, прямой HTTP к серверам мира): вердикта нет.
    # В real учёт — самоотчёт (journal off), поэтому «ноль вызовов» — повод для
    # unverified, но не доказательство обхода: строка несёт calls_untrusted.
    real_calls = bool(getattr(arm, "probe_world", False)) or \
        getattr(args, "verify", "") == "real"
    unattributed = bool(world_block and world_block.get("ok") and not invoke)
    if unattributed:
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "no_attribution")

    if verify_error:
        # сама проверка упала (Gitea 502, исключение в verify): это отказ стенда, и
        # `False` здесь обвинял бы агента
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "verify_error")

    if world_after_error:
        # world_after упал: «испорченный мир» не доказан, вердикта нет
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "world_after_error")

    if world_snapshot_error:
        # снимок мира не снят: ни verify(world), ни world_after не доказаны, и строка
        # не вердикт агента — причина названа, а не спрятана в KeyError
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "world_snapshot")

    if journal_on and (journal_broken or journal_stuck):
        # битая строка журнала за этот прогон (или залипший журнал плеча): вызов мог
        # потеряться, и T6 «ни одного вызова» по неполному журналу стал бы успехом
        # по одному лишь ответу
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason,
                                      "journal_broken" if journal_broken else "journal_stuck")

    if stats_broken or stats_stuck:
        # битая строка статистики: вызов мог потеряться, и «ни одного вызова» по
        # неполному журналу стало бы успехом по одному лишь ответу
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason,
                                      "stats_broken" if stats_broken else "stats_stuck")

    if journal_error:
        # запись журнала отказала за прогон: вызова в правде парка нет
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "journal_error")

    if reap_left:
        # процессы агента пережили задачу: их вызов лёг бы в окно следующего прогона,
        # и вердикт по вызовам этого прогона тоже не доказан
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "reap_left")

    if calls_mismatch:
        # Журнал парка и статистика набора разошлись: вызовы глушили или подделывали.
        # Вердикта по вызовам нет — T6 особенно: «ни одного вызова» по потерянному
        # журналу означало бы успех по одному лишь ответу.
        correct, unverified = None, True
        unverified_reason = reason_of(unverified_reason, "calls_mismatch")

    # побочные изменения мира — провал агента: работа сделана, но мир испорчен.
    # Отказ снимка (world_snapshot_error) сюда не входит: это отказ стенда.
    world_after_bad = bool(world_after and world_after.get("ok") is False
                           and not world_snapshot_error and not world_after_error)
    if world_after_bad:
        # важнее no_attribution: испорченный мир при нуле вызовов — провал, а не
        # «работа сделана мимо стенда». Таймаут/обрыв/отказ пробы остаются unverified.
        if correct is True or (unverified and unverified_reason == "no_attribution"):
            correct, unverified, unverified_reason = False, False, None
    tokens = recorder.totals_from_events(events)
    if not tokens:
        db_totals = recorder.session_totals(sid, arm.db)
        tokens = dict(db_totals, tokens_source="opencode.db") if db_totals else {
            "tokens_in": 0, "tokens_out": 0, "cost": 0, "tokens_source": "none"}
    transcript = recorder.collect(sid, events, rec, run_id, rows=transcripts, db=arm.db,
                                  secrets=arm.secrets(), sandboxed=arm.isolated)
    # занятость каталога ячейки после задачи: агент пишет в rw /work и /home/bench;
    # None — сэмплер не уложился/не смог (`du` по миллионам файлов вешал харнесс)
    disk_paths = [p for p in (getattr(arm, "dir", None), getattr(arm, "work", None)) if p]
    disk_bytes = sandbox.dir_bytes(*disk_paths)

    row = {
        "run_id": run_id, "arm": arm.name, "model": arm.model, "agent": arm.agent,
        "cell": cell_key,
        # detail — уровень потолка у плеч E1; figs.fig_detail строит по нему график
        **({"detail": arm.detail} if getattr(arm, "detail", None) else {}),
        "tier": cell["tier"], "profile": cell["profile"], "task_id": task_id,
        "type": task.get("type"), "seed": args.seed,
        **run_flags(arm),
        # откуда взяты секреты для редакции: "none" — источника auth.json нет,
        # редакция по env и токену набора всё равно работает
        "secrets_source": getattr(arm, "secrets_source", "none"),
        "started_at": iso(started), "ended_at": iso(ended),
        "exit_code": exit_code, "wall_ms": wall_ms,
        "stderr_tail": (stderr or "")[-300:],
        "stdout_bytes": len(stdout or ""),
        # транспортный отказ в потоке событий: улика, но не вердикт — поток пишет агент
        "transport_failure": transport_failure,
        # категории взаимоисключающие: таймаут проверяется первым
        "failure_kind": ("interrupted" if interrupted
                         else "timeout" if timed
                         else "agent_killed" if killed
                         else "agent" if exit_code != 0
                         else "world_after" if (world_after_bad and correct is False
                                                and not unverified) else None),
        "answer_correct": correct,
        # ответ — финальная реплика; полный текст лежит в transcript_path, в строке
        # runs.jsonl он обрезан, чтобы kappa_offline судил тот же текст, а не транскрипт
        "answer_sha256": hashlib.sha256(answer.encode("utf-8", "replace")).hexdigest(),
        "answer_text": answer[:ANSWER_TEXT_MAX],
        **({"answer_truncated": True} if len(answer) > ANSWER_TEXT_MAX else {}),
        "called_target": called_target,
        **({"world": world_block} if world_block is not None else {}),
        **({"world_before": world_before, "world_after": world_after}
           if world_before is not None else {}),
        **({"echo_probe_missing": True} if echo_probe_missing else {}),
        "steps": steps, "meta_calls": len(meta), "invoke_calls": len(invoke),
        # откуда взяты вызовы: журнал парка (фейк-парк) или статистика mcprig. В мире
        # журнала нет; на сборках до A5 `X-MCPRig-Caller: panel` скрывал вызов от stats,
        # а с A5 нужен служебный токен панели: учёт — самоотчёт mcprig, и «ни одного
        # вызова» не доказывает обход стенда.
        "calls_source": ("mcprig-stats (self-reported)" if real_calls
                         else "fleet-journal" if journal_on else "mcprig-stats"),
        **({"calls_untrusted": True} if real_calls else {}),
        **({"unverified_reason": unverified_reason} if unverified_reason else {}),
        "failed_calls": sum(1 for c in calls if c.get("failed")),
        "arg_errors": arg_errors,
        "tokens_in": tokens.get("tokens_in", 0), "tokens_out": tokens.get("tokens_out", 0),
        "cost": tokens.get("cost", 0), "transcript_path": transcript["transcript_path"],
        # занятость каталога ячейки после задачи (байты): риск переполнения диска
        "disk_bytes": disk_bytes,
        **({"disk_bytes_unknown": True} if disk_bytes is None else {}),
        # сверх контракта: их читают stats.py (rep), отчёт (остальные) и разбор ошибок
        "rep": rep, "answer_quality": quality, "args_schema_valid": schema_valid,
        "args_placeholders_left": placeholders, "steps_done": steps_done,
        "unverified": unverified, "probe_error": probe_error,
        # канал nonce пробы: журнал парка — независимый; stdout в real-режиме — нет
        "probe_source": getattr(arm, "probe_source", None),
        **({"untrusted": True} if getattr(arm, "probe_source", None) == "stdout" else {}),
        "explained_why": any(w in (answer or "").lower() for w in WHY_WORDS),
        "verify": args.verify, "session_id": sid,
        "tokens_source": tokens.get("tokens_source"),
        "transcript_source": transcript["transcript_source"],
        # база агента — его собственный рассказ: мерить по ней нельзя, только читать
        **({"transcript_untrusted": True}
           if transcript["transcript_source"] != "db" else {}),
        # статистика mcprig не совпала с журналом парка: вызовы глушили или подделывали
        **({"calls_source_mismatch": True} if calls_mismatch else {}),
        # битых строк журнала к этому прогону: вызов мог потеряться, вердикт — unverified
        **({"journal_broken": journal_broken} if journal_broken else {}),
        # битых строк статистики к прогону: вызов мог потеряться, вердикт — unverified
        **({"stats_broken": stats_broken} if stats_broken else {}),
        **({"stats_stuck": True} if stats_stuck else {}),
        # снимок мира отказал: строка unverified с причиной world_snapshot
        **({"world_snapshot_error": world_snapshot_error[:300]}
           if world_snapshot_error else {}),
        **({"verify_error": verify_error} if verify_error else {}),
        **({"world_after_error": world_after_error} if world_after_error else {}),
        # после первой неустранимой битой строки журнал плеча неполон до конца
        **({"journal_stuck": True} if journal_stuck else {}),
        # запись журнала отказала за прогон (файл <journal>.error вырос)
        **({"journal_error": journal_error} if journal_error else {}),
        # процессы агента пережили задачу: их вызов попал бы в следующее окно
        **({"reap_left": reap_left} if reap_left else {}),
        **({"interrupted": True} if interrupted else {}),
        "config_sha256": (file_sha256(arm.config_path) if getattr(arm, "config_path", None)
                          else getattr(arm, "config_sha256", None)),
        # воспроизводимость: считается один раз на клетку (cell_job), не на прогон
        "tasks_sha256": hashes.get("tasks_sha256"),
        "catalog_sha256": hashes.get("catalog_sha256"),
        "binary_sha256": (hashes.get("binary_sha256") or {}).get(arm.name),
        "rubric_sha256": hashes.get("rubric_sha256"),
        "verifier_sha256": hashes.get("verifier_sha256"),
        "bench_version": hashes.get("bench_version"),
    }
    if transcript.get("transcript_error"):
        row["transcript_error"] = transcript["transcript_error"]
    if exit_code != 0:
        row["stderr_tail"] = (stderr or "")[-800:]
    rec.run(redact_row(row, secrets))
    print(json.dumps({k: row[k] for k in ("run_id", "arm", "task_id", "answer_correct",
                                          "answer_quality", "called_target", "steps",
                                          "invoke_calls", "meta_calls", "wall_ms")},
                     ensure_ascii=False), flush=True)
    return row


# ─── ячейка ──────────────────────────────────────────────────────────────────

_WORLD_VERIFY = None


def world_verify_module():
    """world_verify.py один раз на процесс: снимок состояния зовётся на каждый прогон."""
    global _WORLD_VERIFY
    if _WORLD_VERIFY is None:
        _WORLD_VERIFY = load_module("agentbench_world_verify", TOOLS / "world_verify.py")
    return _WORLD_VERIFY


def world_snapshot(world):
    """Снимок состояния мира до/после задачи; отказ не рушит ячейку, а виден в detail."""
    if world is None:
        return None
    try:
        return world_verify_module().snapshot(world)
    except Exception as e:  # noqa: BLE001 — снимок это улика, не вердикт
        return {"error": f"{type(e).__name__}: {str(e)[:200]}"}


def run_cell(cell, arms, tasks, rec, ts, args, judge_state, hashes=None, world=None):
    """Плечи последовательно (порт, мир и каталог у каждого свои), задачи последовательно."""
    for arm in arms:
        # мир — свойство плеча: второе плечо не должно видеть работу первого
        arm_world = world if world is not None else getattr(arm, "world", None)
        for rep in range(args.reps):
            for task in tasks:
                run_one(arm, task, rep, cell, rec, ts, args, judge_state, hashes, arm_world)


# ─── планирование и CLI ──────────────────────────────────────────────────────

MATRIX_KEYS = ("servers", "profiles", "arms", "models", "agent", "verify", "reps",
               "tasks", "seed", "task_count", "langs", "monster", "jobs", "port_base")


def split(value):
    if isinstance(value, list):
        return value
    return [v.strip() for v in str(value).split(",") if v.strip()]


def load_matrix(path):
    if not path:
        return {}
    data = json.loads(pathlib.Path(path).read_text())
    return {k: v for k, v in data.items() if k in MATRIX_KEYS}


def build_args(argv):
    ap = argparse.ArgumentParser(description="agentbench v2")
    sub = ap.add_subparsers(dest="cmd", required=True)
    run = sub.add_parser("run", help="прогон ячеек")
    run.add_argument("--matrix", help="JSON с матрицей; флаги поверх него")
    run.add_argument("--servers", help="размеры парка через запятую: 5,10,30,50")
    run.add_argument("--profiles", help="light,standard,heavy")
    run.add_argument("--arms", help="baseline,improved,conveyor")
    run.add_argument("--models", help="модели через запятую, provider/model")
    run.add_argument("--agent", help="build|orchestrator")
    run.add_argument("--verify", choices=["echo", "fact", "judge", "real", "world"])
    run.add_argument("--reps", type=int)
    run.add_argument("--tasks", help="tasks.json | auto (генерация tasks_v2)")
    run.add_argument("--only", help="только эти id задач через запятую (реальные задачи)")
    run.add_argument("--real-level", dest="real_level",
                     choices=["light", "medium", "hard", "medium+hard", "all"],
                     help="--tasks real: уровень задач реального мира (по умолчанию all)")
    run.add_argument("--task-count", dest="task_count", type=int)
    run.add_argument("--langs", help="языки задач для tasks_v2: en,ru")
    run.add_argument("--out", help="каталог прогона (по умолчанию MCPRIG_BENCH_DIR)")
    run.add_argument("--seed", type=int)
    run.add_argument("--jobs", type=int, help="сколько ячеек параллельно (плечи внутри ячейки — по очереди)")
    run.add_argument("--port-base", dest="port_base", type=int,
                     help="первый порт раскладки: ячейка i занимает блок из max(2, плеч) портов")
    run.add_argument("--monster", action="store_true", help="сервер на 150 тулов в парке")
    run.add_argument("--task-timeout", dest="task_timeout", type=int, default=300)
    run.add_argument("--allow-unisolated", dest="allow_unisolated", action="store_true",
                     help="отладка: работать без контейнера — агент увидит хост (isolated=false)")
    run.add_argument("--rebuild-image", dest="rebuild_image", action="store_true",
                     help=f"пересобрать образ {sandbox.IMAGE} перед прогоном")
    run.add_argument("--check-isolation", dest="check_isolation", action="store_true",
                     help="поднять ячейки, проверить изоляцию и выйти без прогонов")
    run.add_argument("--dry-run", action="store_true", help="план без запуска процессов")
    args = ap.parse_args(argv)

    matrix = load_matrix(args.matrix)
    defaults = {
        "servers": "5,10", "profiles": "standard,heavy", "arms": "baseline,improved",
        "models": DEFAULT_MODEL, "agent": "build", "verify": "echo", "reps": 1,
        "tasks": "auto", "task_count": 60, "langs": "", "seed": 20261119,
        "monster": False, "jobs": 1, "out": str(ROOT), "task_timeout": 300,
        "port_base": 9600,
    }
    for key, value in defaults.items():
        if getattr(args, key, None) is None:
            setattr(args, key, matrix.get(key, value))
    for key in ("servers", "profiles", "arms", "models"):
        setattr(args, key, split(getattr(args, key)))
    unknown = [arm for arm in args.arms if arm not in BINS]
    if unknown:
        ap.error(f"неизвестное плечо: {', '.join(unknown)}; есть: {', '.join(BINS)}")
    args.servers = [int(s) for s in args.servers]
    # Мир поднимается на плечо, но повторы внутри плеча делят один мир: второй
    # повтор увидит ветки/PR/issues первого и пройдёт пишущие задачи бесплатно.
    # Мир на повтор стоил бы перезапуска контейнера агента — отказываем честно.
    if getattr(args, "tasks", None) == "real" and args.reps > 1:
        ap.error("--tasks real с --reps > 1: повторы делят один мир и видят работу "
                 "друг друга (ветки/PR/issues). Мир поднимается на плечо, а не на "
                 "повтор — запустите --reps 1 или отдельный прогон на повтор")
    if (getattr(args, "tasks", None) == "real"
            and int(getattr(args, "task_timeout", 0) or 0) < 600):
        # средняя задача реального мира идёт дольше 300 с: срезанный бюджет
        # превращает её работу в таймаут, и прогон мерит стенд, а не агента
        ap.error(f"--tasks real с --task-timeout {args.task_timeout} < 600: дефолт "
                 "300 режет средние задачи и превращает их в таймаут. Задайте "
                 "--task-timeout 600 или больше (у тяжёлых свой бюджет 900)")
    return args


def plan(args, tasks_n):
    """Ячейки и число прогонов; ничего не запускает."""
    cells = [{"tier": tier, "profile": profile, "model": model}
             for tier in args.servers for profile in args.profiles for model in args.models]
    runs = len(cells) * len(args.arms) * tasks_n * args.reps
    return cells, runs


def dry_run(args):
    # План без агента нечего обещать: без бинаря каждая ячейка упадёт на старте.
    if (code := gate_agent_binary()) is not None:
        return code
    if args.tasks == "auto":
        tasks_n = args.task_count
        tasks_src = f"tasks_v2 по каталогу ячейки ({tasks_n} шт.)"
        degraded = []
    elif args.tasks == "real":
        level = getattr(args, "real_level", "all") or "all"
        tasks_n = len(filter_only(tasks_real_module().tasks(level), args))
        tasks_src = f"реальный мир (gitea/serena/xerj), {tasks_n} шт. ({level})"
        degraded = []
    else:
        tasks, meta = unwrap_tasks(json.loads(tasks_file(args.tasks).read_text()))
        tasks_n = len(tasks)
        tasks_src = f"{args.tasks} ({tasks_n} шт.)"
        degraded = meta.get("degraded") or []
    cells, runs = plan(args, tasks_n)
    print(f"режим: dry-run, проверка {args.verify}, агент {args.agent}, "
          f"повторов {args.reps}, задачи: {tasks_src}")
    if args.tasks == "auto":
        print("  вырожденные типы задач станут известны после генерации каталога "
              "(tasks_v2 по каталогу ячейки)")
    if degraded:
        print(f"  вырождены типы задач: {','.join(degraded)} "
              f"(эти гипотезы в ячейке не проверяются)")
    print(f"плечи: {','.join(args.arms)}   парк×профиль×модель: "
          f"{len(args.servers)}×{len(args.profiles)}×{len(args.models)} = {len(cells)} ячеек; "
          f"параллельно ячеек: {max(1, args.jobs)}")
    print(f"прогонов всего: {runs}   (python3 {pathlib.Path(__file__).name} — процессов не поднимает)")
    blocks = [cell_port_block(i, args) for i in range(len(cells))]
    for cell, block in zip(cells, blocks):
        print(f"  парк {cell['tier']:>2} · {cell['profile']:<8} · "
              f"{short_model(cell['model']):<20} · плечи {','.join(args.arms)} · "
              f"порты {block[0]}-{block[-1]} · "
              f"задач {tasks_n} × {args.reps} повт. = "
              f"{len(args.arms) * tasks_n * args.reps} прогонов")
    flat = [p for block in blocks for p in block]
    if len(flat) != len(set(flat)):
        print("  ВНИМАНИЕ: блоки портов пересекаются — поднимите --port-base")
    print("  рабочий каталог ячейки: <out>/runs/<ts>/cells/<cell>/ "
          "(records/*.jsonl + state/ + home/), сливаются в <out>/runs/<ts>/*.jsonl")
    print("  cwd агента: <out>/work/<ts>/<cell>/<arm>/ — вне дерева ответов "
          "(канарейка обходит вверх 4 уровня)")
    if args.verify == "real":
        print(f"  живой набор: {LIVE_SET} (только чтение, свои порты)")
        if not LIVE_SET.exists():
            print("  ВНИМАНИЕ: файла набора нет — прогон упадёт на первой ячейке")
    for arm in args.arms:
        if not BINS[arm].exists():
            print(f"  ВНИМАНИЕ: нет бинаря {arm}: {BINS[arm]} "
                  f"(MCPRIG_BASELINE / MCPRIG_IMPROVED / MCPRIG_CONVEYOR)")
    if "conveyor" in args.arms and not os.environ.get("MCPRIG_BENCH_SEARCH"):
        print("  ВНИМАНИЕ: плечо conveyor требует MCPRIG_BENCH_SEARCH (JSON блока search) "
              "— прогон упадёт до первой ячейки")
    return 0


def config_drift(arms):
    """Плечи, у которых конфиг opencode на диске разошёлся с выданным (п.4)."""
    return {arm.name: after for arm in arms
            for after in (file_sha256(arm.config_path),)
            if after != arm.config_sha256}


def cell_job(cell, index, rundir, ts, args, judge_state, work_root):
    """Одна ячейка целиком: парк (или мир), задачи, плечи последовательно.

    Всё, что ячейка пишет, лежит в её каталоге (`cells/<cell>/`): так параллельные
    ячейки не делят ни файлов, ни портов, а записи сливаются после прогона.
    Агент работает в `work/<ts>/<cell>/<arm>/` — там задач и записей нет.
    """
    cell_key = cell_key_of(cell)
    cell_dir = rundir / "cells" / cell_key
    cell_dir.mkdir(parents=True, exist_ok=True)
    work_cell = fresh_dir(pathlib.Path(work_root) / cell_key)
    real = getattr(args, "tasks", None) == "real"
    # мир поднимается на плечо: второе плечо иначе видит работу первого
    worlds = []
    arms, made = [], []  # made — каталоги плеч: auth.json убираем даже если Arm упал
    tasks_on_disk, catalog_on_disk = [], []
    degraded, quota, actual = [], {}, {}
    hashes, ports, reports, auth = {}, [], [], {}
    worlds_by_arm = {}
    # уборка: что не удалось вычистить и что пришлось удалить целиком (секрет внутри)
    scrub_errors, scrubbed_files = [], []
    # уборка не подтверждена: контейнеры, сети, порты и серверы мира могли остаться
    cleanup_errors = []
    try:
        # миры поднимаются до парка и задач и сносятся в finally: отказ любого шага
        # после старта не оставляет контейнеров мира (раньше start стоял вне try)
        if real:
            for name in args.arms:
                world = world_for_cell(args, index, cell_dir, arm=name)
                worlds_by_arm[name] = world
                worlds.append(world)
                world.start()
                print(f"ячейка {cell_key}/{name}: мир поднят за {world.started_in} с "
                      f"(gitea {world.gitea_url}, xerj {world.xerj_url})",
                      file=sys.stderr, flush=True)
        fleet = build_fleet(cell, cell_dir, args)
        has_journal = fleet.get("journal", True)
        print(f"ячейка {cell_key}: {'фейк-парк' if has_journal else 'живой набор'}"
              f"{'' if has_journal else ' (журнала парка нет)'}",
              file=sys.stderr, flush=True)
        tasks, task_meta = load_tasks(cell, fleet, cell_dir, args)
        if real:
            fleet["catalog"] = tasks_real_module().catalog(tasks)
            # контроль парка читает тот же каталог с диска: без него fleet_control пуст
            (fleet["dir"] / "catalog.json").write_text(
                json.dumps(fleet["catalog"], ensure_ascii=False, indent=1), encoding="utf-8")
        degraded = task_meta.get("degraded") or []
        quota, actual = task_meta.get("quota") or {}, task_meta.get("actual") or {}
        if degraded:
            detail = ", ".join(f"{t} {actual.get(t, 0)}/{quota.get(t, 0)}" for t in degraded)
            print(f"ячейка {cell_key}: типы задач вырождены — {detail} "
                  f"(эти гипотезы в ячейке не проверяются)", file=sys.stderr, flush=True)
        rec = recorder.Recorder(cell_dir / "records", defer_transcript=True)
        no_answers(cell_dir, work_cell)  # задачи и ответы — только в памяти до конца прогонов
        # Хеши считаются один раз на ячейку: бинари и задачи за прогон не меняются.
        # Хешируется ровно то, что ляжет на диск (задача/тег с полем cell): иначе
        # canon_sha256(tasks.json) не сойдётся с summary.tasks_sha256.
        tasks_on_disk = [dict(public_task(task), cell=cell_key) for task in tasks]
        catalog_on_disk = [dict(tag, cell=cell_key) for tag in fleet["catalog"]]
        hashes = {
            "cell": cell_key,
            "tasks_sha256": canon_sha256(tasks_on_disk),
            "catalog_sha256": canon_sha256(catalog_on_disk),
            "binary_sha256": {name: file_sha256(BINS[name]) for name in args.arms},
            "rubric_sha256": (canon_sha256([(t.get("check") or {}).get("rubric")
                                            for t in tasks])
                              if args.verify == "judge" else None),
            # проверки мира — отдельно от tasks_sha256: public_task их не хеширует
            "verifier_sha256": verifier_sha256(),
            "seed": args.seed, "bench_version": BENCH_VERSION,
        }
        # хеши ложатся на диск сразу: SIGTERM рвёт сбор futures, и ячейка без возврата
        # иначе не оставила бы после себя ни tasks_sha256, ни config_sha256
        write_hashes(cell_dir, hashes)
        # порты мира держим за собой: иначе плечо из --port-base совпадёт с xerj
        # (мир ячейки 9786–9790 и плечи 9790, 9791 при двух плечах)
        ports = claim_ports(cell_port_block(index, args))[:len(args.arms)]
        # запись каталога целиком: пробе нужны accepts «id» и related для T9, не только схема
        schemas = {t["command"]: t for t in fleet["catalog"]}
        for name, port in zip(args.arms, ports):
            if not BINS[name].exists():
                raise RuntimeError(f"нет бинаря {name}: {BINS[name]}")
            work = fresh_dir(work_cell / name)
            isolation_check(work)
            world = worlds_by_arm.get(name)
            if world is not None:
                # чекаут — в рабочей папке агента: serena видит тот же путь, что и он
                world.checkout(work / "app")
            arm_dir = cell_dir / name
            made.append(arm_dir)
            cfg = (arm_config(fleet, arm_dir, port, name) if world is None
                   else arm_config(fleet, arm_dir, port, name, world=world, work=work,
                                   sandboxed=bool(getattr(args, "isolated",
                                                          not args.allow_unisolated))))
            check_search_consistency(name, cfg)
            arm = Arm(name, arm_dir, cfg, port, cell["model"], args.agent,
                      omo=args.agent == "orchestrator", schemas=schemas, work=work,
                      isolated=bool(getattr(args, "isolated", not args.allow_unisolated)),
                      fleet_dir=fleet["dir"], journal_enabled=fleet.get("journal", True),
                      judge=args.verify == "judge",
                      mcprig_env=arm_env(name),
                      judge_api_key=getattr(args, "judge_api_key", None),
                      world=world)
            arms.append(arm)
        # конфиг opencode читается агентом, но не правится: хеш до и после
        hashes["config_sha256"] = {arm.name: arm.config_sha256 for arm in arms}
        write_hashes(cell_dir, hashes)
        print(f"ячейка {cell_key}: плечи "
              f"{', '.join(f'{a.name}:{a.port}' for a in arms)} "
              f"тулов в каталоге {len(fleet['catalog'])}", file=sys.stderr, flush=True)
        # контроль парка изнутри: list_servers == N и один invoke_command отвечает ok:
        # в мире N — число серверов его конфига, а не тулов каталога (у средних задач
        # каталог может знать только gitea, а серверов в мире три).
        if real:
            fleet_size = len(json.loads((arms[0].cfg).read_text())["servers"])
        else:
            fleet_size = len({e.get("server") for e in fleet["catalog"]})
        reports = [check_isolation(arm, fleet_size=fleet_size,
                                   allow_unisolated=args.allow_unisolated,
                                   probe_project_config=args.check_isolation)
                   for arm in arms]
        auth = {arm.name: arm.auth for arm in arms}
        if args.check_isolation:
            return {"cell": cell_key, "degraded": degraded, "quota": quota, "actual": actual,
                    "ports": ports[:len(arms)],
                    "hashes": hashes, "isolation": reports, "auth": auth,
                    "world_servers": (fleet_size if real else None),
                    "catalog": [], "tasks": []}
        run_cell(cell, arms, tasks, rec, ts, args, judge_state, hashes)
        no_answers(cell_dir, work_cell)  # после прогонов ответов на диске так и нет
        # переписанный конфиг (providers/plugins/mcp) — не «агент не смог», а провал ячейки
        changed = config_drift(arms)
        if changed:
            raise RuntimeError("конфиг opencode переписан агентом между задачами: "
                               + ", ".join(f"{k} {v}" for k, v in changed.items()))
        hashes["config_sha256_end"] = {arm.name: file_sha256(arm.config_path) for arm in arms}
        write_hashes(cell_dir, hashes)
    finally:
        for arm in arms:
            # журнал парка пишется до того, как известны секреты, и хранит аргументы
            # как есть: ключ, переданный агентом в тул, иначе остался бы в --out.
            # Чистка идёт до close(): изолированный close удаляет файл с секретом
            # целиком (scrub_copies), и после него чистить было бы нечего.
            journal_path = None
            try:
                journal_path = arm.cfg.parent / "fleetcalls.jsonl"
                # сигнал мог закрыть плечо раньше: scrub_copies уже удалил журнал
                # с секретом — его отсутствие тогда не ошибка
                gone = {str(p) for p in (getattr(arm, "scrubbed", None) or [])}
                recorder.scrub_jsonl(
                    journal_path, arm.secrets(),
                    required=(bool(getattr(arm, "journal_enabled", False))
                              and str(journal_path) not in gone))
            except Exception as e:  # noqa: BLE001 — уборка не должна съесть результат
                scrub_errors.append({"arm": getattr(arm, "name", "?"),
                                     "path": str(journal_path or ""),
                                     "error": f"{type(e).__name__}: {e}"})
                print(f"журнал парка не вычищен ({getattr(arm, 'name', '?')}): {e}",
                      file=sys.stderr)
            try:
                arm.close()
            except Exception as e:  # noqa: BLE001 — падение плеча не мешает остальным
                scrub_errors.append({"arm": getattr(arm, "name", "?"),
                                     "path": str(getattr(arm, "dir", "")),
                                     "error": f"close: {type(e).__name__}: {e}"})
                print(f"плечо {getattr(arm, 'name', '?')} не закрылось: {e}",
                      file=sys.stderr)
            # close() копит неудавшуюся уборку (контейнер/сеть/ключ): в summary и код 2
            for err in getattr(arm, "cleanup_errors", None) or []:
                cleanup_errors.append({"arm": getattr(arm, "name", "?"), "error": err})
                print(f"плечо {getattr(arm, 'name', '?')}: уборка не удалась: {err}",
                      file=sys.stderr)
            for err in getattr(arm, "scrub_copy_errors", None) or []:
                scrub_errors.append({"arm": getattr(arm, "name", "?"), **err})
            removed = getattr(arm, "scrubbed", None)
            if removed:
                scrubbed_files.append({"arm": getattr(arm, "name", "?"),
                                       "removed": list(removed)})
                print(f"плечо {getattr(arm, 'name', '?')}: файлов с секретом "
                      f"удалено {len(removed)}", file=sys.stderr)
        # креденшелы не остаются в --out даже у плеч, которые не доехали до arms
        for path in made:
            drop_credentials(path / "home", path / "secrets" / "auth.json")
            redact_search_key(path)
            try:
                for err in redact_world_token(path) or []:
                    scrub_errors.append({"arm": path.name, **err})
            except Exception as e:  # noqa: BLE001 — уборка не должна съесть результат
                scrub_errors.append({"arm": path.name, "path": str(path),
                                     "error": f"{type(e).__name__}: {e}"})
        # мир: токен не остаётся в его конфиге и копии (origin в .git/config мира);
        # у агента .git нет, токена в его дереве нет вовсе. Ошибка чистки — в
        # scrub_errors (код 2), а не «токен вычищен» с токеном в --out
        for world in worlds:
            try:
                errors = world.scrub_secrets() or []
            except Exception as e:  # noqa: BLE001 — уборка не должна съесть результат
                errors = [{"error": f"{type(e).__name__}: {e}"}]
            for err in errors:
                scrub_errors.append({"world": str(getattr(world, "root", "")), **err})
                print(f"ВНИМАНИЕ: токен мира не вычищен: "
                      f"{err.get('path', getattr(world, 'root', ''))}: {err.get('error')}",
                      file=sys.stderr)
        # ошибки уборки — на диск сразу после сбора: упавшая ячейка возврата не сделает
        try:
            (cell_dir / "scrub.json").write_text(
                json.dumps({"errors": scrub_errors, "removed": scrubbed_files},
                           ensure_ascii=False), encoding="utf-8")
        except OSError as e:
            # без файла ошибки уборки есть только в возврате; упавшая ячейка его не отдаст
            scrub_errors.append({"path": str(cell_dir / "scrub.json"),
                                 "error": f"scrub.json не записан: {type(e).__name__}: {e}"})
            print(f"не записан scrub.json ({cell_dir}): {e}", file=sys.stderr, flush=True)
        # упавшая ячейка всё равно отдаёт задачи: без них непонятно, что она мерила
        if tasks_on_disk:
            write_tasks(cell_dir, tasks_on_disk)
        time.sleep(0.5)
        for name, port in zip(args.arms, ports[:len(arms)]):
            if not port_free(port):
                cleanup_errors.append({"arm": name, "port": port,
                                       "error": "порт занят после уборки"})
                print(f"ВНИМАНИЕ: порт {port} всё ещё занят", file=sys.stderr)
        # миры сносятся после плеч: контейнер, xerj и каталог мира
        for world in worlds:
            try:
                world.stop()
            except Exception as e:  # noqa: BLE001 — уборка не должна съесть результат
                cleanup_errors.append({"world": str(getattr(world, "root", "")),
                                       "error": f"stop: {type(e).__name__}: {e}"})
                print(f"ВНИМАНИЕ: мир не снёсся: {e}", file=sys.stderr, flush=True)
        # упавшая ячейка возврата не отдаст: ошибки уборки едут на самом исключении
        # и попадают в summary, а не только в stderr
        failed = sys.exc_info()[1]
        if failed is not None:
            try:
                setattr(failed, "cleanup_errors", list(cleanup_errors))
            except Exception:  # noqa: BLE001 — своё исключение важнее атрибута
                pass
    return {"cell": cell_key, "degraded": degraded, "quota": quota, "actual": actual,
            "ports": ports[:len(arms)],
            "hashes": hashes, "isolation": reports, "auth": auth,
            "scrub_errors": scrub_errors, "scrubbed": scrubbed_files,
            "cleanup_errors": cleanup_errors,
            "world_servers": (fleet_size if real else None),
            "catalog": catalog_on_disk, "tasks": tasks_on_disk}


def read_jsonl(path):
    """Строки JSONL без падения на битых: summary тоже должен пережить порчу файла."""
    rows = []
    try:
        text = pathlib.Path(path).read_text(encoding="utf-8", errors="replace")
    except FileNotFoundError:
        return rows
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            rows.append(json.loads(line))
        except ValueError:
            continue
    return rows


def quality_block(scores):
    """Оценки судьи 1–5 в summary: сколько, среднее и распределение."""
    if not scores:
        return None
    return {"n": len(scores), "mean": round(sum(scores) / len(scores), 3),
            "hist": {str(k): scores.count(k) for k in range(1, 6)}}


def cells_on_disk(rundir, seen):
    """Ячейки, чьи записи уже на диске: SIGTERM рвёт сбор futures, но не сами записи."""
    found = {p.name for p in (pathlib.Path(rundir) / "cells").glob("*") if p.is_dir()}
    return sorted(set(seen) | found)


def merge_unique(dst, key, items):
    """Добавляет элементы в `dst[key]` без повторов.

    Результат ячейки и её `scrub.json` несут одно и то же; слить надо оба (файл мог
    не записаться), но не удвоить список.
    """
    for item in items or []:
        bucket = dst.setdefault(key, [])
        if item not in bucket:
            bucket.append(item)


def merge_scrub_files(rundir, cells, result_cells, scrub_errors, scrubbed_files):
    """Слить `cells/<cell>/scrub.json` с диска; битый или пропавший файл — ошибка.

    Файл — единственный след уборки у ячейки, которая не вернула результат
    (SIGKILL, падение). Молчаливый `continue` на битом JSON выдавал прогон за
    чистый, а отсутствие файла у такой ячейки вообще ничем не отличалось от
    «уборка прошла».
    """
    rundir = pathlib.Path(rundir)
    for path in sorted((rundir / "cells").glob("*/scrub.json")):
        key = path.parent.name
        try:
            item = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError) as e:
            merge_unique(scrub_errors, key, [{
                "path": str(path),
                "error": f"scrub.json не прочитан: {type(e).__name__}: {e}"}])
            continue
        if not isinstance(item, dict):
            merge_unique(scrub_errors, key, [{
                "path": str(path), "error": "scrub.json: ожидался объект"}])
            continue
        merge_unique(scrub_errors, key, item.get("errors"))
        merge_unique(scrubbed_files, key, item.get("removed"))
    for key in cells:
        if key in result_cells:
            continue
        path = rundir / "cells" / key / "scrub.json"
        if path.parent.is_dir() and not path.exists():
            merge_unique(scrub_errors, key, [{
                "path": str(path),
                "error": "scrub.json отсутствует: уборка ячейки не записана"}])


def write_hashes(cell_dir, hashes):
    """`cells/<cell>/hashes.json` — на диск сразу: при SIGTERM возврата из cell_job нет."""
    (pathlib.Path(cell_dir) / "hashes.json").write_text(
        json.dumps(hashes, ensure_ascii=False), encoding="utf-8")


def hashes_on_disk(rundir):
    """Хеши ячеек с диска: у прерванных ячеек результата futures нет, файл есть."""
    out = []
    for path in sorted((pathlib.Path(rundir) / "cells").glob("*/hashes.json")):
        try:
            item = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
        if isinstance(item, dict):
            out.append(item)
    return out


def merge_hashes(items, seed, arms):
    """Хеши по ячейкам: tasks/catalog/rubric — у клетки, binary — у плеча."""
    out = {"seed": seed, "bench_version": BENCH_VERSION, "tasks_sha256": {},
           "catalog_sha256": {}, "rubric_sha256": {}, "binary_sha256": {},
           "verifier_sha256": None, "config_sha256": {}, "config_sha256_end": {}}
    for item in items:
        cell = item.get("cell")
        for key in ("tasks_sha256", "catalog_sha256", "rubric_sha256"):
            if item.get(key):
                out[key][cell] = item[key]
        # хеш проверок одинаков во всех ячейках: одно значение, не карта
        if item.get("verifier_sha256"):
            out["verifier_sha256"] = item["verifier_sha256"]
        for name in arms:
            value = (item.get("binary_sha256") or {}).get(name)
            if value:
                out["binary_sha256"][name] = value
        # конфиг opencode — по плечу: одно значение на все ячейки = агент его не менял
        for key in ("config_sha256", "config_sha256_end"):
            for name in arms:
                value = (item.get(key) or {}).get(name)
                if value:
                    out[key].setdefault(name, {})[cell] = value
    return out


def judge_goal(judged, doubles, kappa):
    """Цель судьи: оценена хоть одна пара, пар не меньше MIN_JUDGE_PAIRS, каппа ≥ 0,7.

    None — нечего оценивать (ни одной оценки). Пар меньше порога — False: каппа
    на нескольких парах шумит и порог 0,7 по ней ничего не доказывает.
    kappa=None значит «сравнивать нечего» (обе оценки совпали ровно так, что каппа
    не определена), а не «порог пройден».
    """
    if judged == 0:
        return None
    if doubles < MIN_JUDGE_PAIRS:
        return False
    return kappa is not None and kappa >= 0.7


def gate_isolation(args):
    """Docker-демона нет: отказ 2, а не тихий откат. `--allow-unisolated` — только отладка.

    Прогон без песочницы меряет окружение хоста, а не плечо, и агент может писать в прод;
    поэтому по умолчанию стенд останавливается, а не продолжает на хосте.
    """
    if sandbox.available():
        try:
            sandbox.require()
        except sandbox.DockerMissing as e:
            print("ОТКАЗ: %s. Нужен rootless-контекст Docker: под rootful сеть ячейки "
                  "ведёт к прод-портам 9101/9088. Отладочный флаг снят; без песочницы — "
                  "--allow-unisolated" % e, file=sys.stderr)
            return 2
        if getattr(args, "rebuild_image", False):
            sandbox.rebuild_image()
        return None
    if not args.allow_unisolated:
        print("ОТКАЗ: демон Docker не отвечает — изолировать агента нечем. "
              "Запустите docker либо --allow-unisolated "
              "(агент увидит хост, isolated=false)", file=sys.stderr)
        return 2
    print("ВНИМАНИЕ: --allow-unisolated — агент работает на хосте, "
          "isolated=false, замеру доверять нельзя", file=sys.stderr, flush=True)
    return None


def run_flags(arm):
    """Поля строки runs.jsonl, по которым видно условия прогона."""
    return {"isolated": arm.isolated, "auth": arm.auth}


LIVE_ARMS = []  # поднятые плечи: сигнал должен закрыть их, а не оставить контейнеры
ARMS_LOCK = threading.Lock()
# сигнал стенда: по нему summary помечается прерванным, а не «пустым»
INTERRUPTED = {"signal": None}


def register_arm(arm):
    with ARMS_LOCK:
        LIVE_ARMS.append(arm)


def unregister_arm(arm):
    with ARMS_LOCK:
        try:
            LIVE_ARMS.remove(arm)
        except ValueError:
            pass


def stand_stop(signum, _frame):
    """SIGTERM/SIGINT: закрыть плечи (контейнеры, сеть, ключи) и выйти с кодом 128+n."""
    INTERRUPTED["signal"] = signal.Signals(signum).name
    with ARMS_LOCK:
        live = list(LIVE_ARMS)
    for arm in live:
        try:
            arm.close()
        except Exception:  # noqa: BLE001 — сигнал не должен падать на уборке
            pass
    try:
        sandbox.sweep_stale()
    except Exception:  # noqa: BLE001
        pass
    raise SystemExit(128 + signum)


def install_handlers():
    for sig in (signal.SIGTERM, signal.SIGINT):
        try:
            signal.signal(sig, stand_stop)
        except (ValueError, OSError):  # не главный поток
            pass


def main(argv=None):
    args = build_args(argv)
    SCRUB_STALE_WARNINGS.clear()  # предупреждения прошлого прогона в этом процессе
    if bad := sandbox.plain_problems():
        print("ОТКАЗ: AGENTBENCH_EGRESS_PLAIN не разобрать: %s (нужен host:port "
              "без пробелов)" % ", ".join(bad), file=sys.stderr)
        return 2
    if bad := sandbox.allow_problems():
        print("ОТКАЗ: AGENTBENCH_EGRESS_ALLOW не разобрать: %s (нужно имя хоста или "
              "IP без пробелов; пусто — по умолчанию opencode.ai)" % ", ".join(bad),
              file=sys.stderr)
        return 2
    if bad := sandbox.ports_problems():
        print("ОТКАЗ: AGENTBENCH_EGRESS_PORTS не разобрать: %s (нужны порты 1–65535 "
              "через запятую)" % ", ".join(bad), file=sys.stderr)
        return 2
    if args.dry_run:
        return dry_run(args)
    if (code := gate_isolation(args)) is not None:
        return code
    # Решение об изоляции принимается здесь и передаётся в ячейки как факт: повторная
    # проверка демона в Arm давала тихий откат на хост, если Docker умирал после гейта.
    isolated = not args.allow_unisolated
    args.isolated = isolated
    # Судья в песочнице — только api: `cli` исполняется в PID-namespace агента, и агент
    # дописывает в его stdout свою оценку. `parse_judge` берёт последний объект (раньше
    # брал первый, и цитата подмены в разборе побеждала вердикт), поэтому защита —
    # отказ кодом 2 до первого контейнера.
    if args.verify == "judge" and isolated and verify.judge_mode() != "api":
        print("ОТКАЗ: --verify judge в песочнице требует AGENTBENCH_JUDGE_MODE=api "
              "(режим cli исполняется в контейнере агента, где он дописывает вердикт "
              "в его stdout) или --allow-unisolated", file=sys.stderr)
        return 2
    install_handlers()
    warn_unverifiable(args)
    # Живой набор — хостовые процессы и LAN: под изоляцией его нет, а прогон
    # мерил бы отказ соединения вместо ответа.
    if args.verify == "real" and isolated:
        print("ОТКАЗ: --verify real требует --allow-unisolated: "
              "живой набор — хостовые процессы и LAN", file=sys.stderr)
        return 2
    if getattr(args, "tasks", None) == "real":
        # мир — контейнеры в сети ячейки, mcprig — единственный путь к ним. Без
        # песочницы агент ходит на хост напрямую (shell, host-binaries), и учёт
        # вызовов теряется: прогон мерил бы не стенд, а агента на хосте.
        if not isolated:
            print("ОТКАЗ: --tasks real требует песочницу: мир (gitea, xerj, serena) живёт "
                  "в сети ячейки, и единственный путь к серверам — mcprig. С "
                  "--allow-unisolated агент обходит стенд (shell, хостовые бинари), и "
                  "числа прогона ничего не значат", file=sys.stderr)
            return 2
        try:
            world_module().ensure_serena_image()
            # бинари мира монтируются в mcprig с хоста: без них контейнер поднимется
            # с пустым томом, и первый же вызов gitea/xerj уйдёт в отказ
            world_module().host_binaries()
        except Exception as e:  # noqa: BLE001 — нет образа/сети/бинарей: отказ стенда до ячеек
            print(f"ОТКАЗ: песочница мира не готова: {e}", file=sys.stderr)
            return 2
    # Без креденшелов модель в песочнице не ответит, и прогон молча померит отказ.
    # Провайдер судьи нужен только режиму, который его зовёт: иначе стенд требовал бы
    # чужой ключ там, где судья не участвует.
    providers = sorted({m.split("/")[0] for m in args.models})
    if args.verify == "judge" and verify.judge_mode() != "api":
        providers = sorted(set(providers) | {JUDGE_MODEL.split("/")[0]})
    missing = [p for p in providers if provider_key(p) is None] if isolated else []
    if missing:
        print("ОТКАЗ: нет креденшелов модели: задайте OPENCODE_AUTH_JSON "
              "или --model с доступным провайдером (%s)" % ", ".join(missing),
              file=sys.stderr)
        return 2
    # API-судья зовётся с хоста: без ключа он не ответит, и весь прогон ушёл бы
    # в unverified — отказ до первого контейнера, а не тихая пустота в отчёте
    args.judge_api_key = judge_api_key() if args.verify == "judge" else None
    if args.verify == "judge" and verify.judge_mode() == "api" and not args.judge_api_key:
        print("ОТКАЗ: AGENTBENCH_JUDGE_MODE=api, но нет oauth-ключа opencode-go "
              "(OPENCODE_AUTH_JSON, auth.json или база opencode) — API-судья не ответит",
              file=sys.stderr)
        return 2
    if "conveyor" in args.arms and not os.environ.get("MCPRIG_BENCH_SEARCH"):
        print("плечо conveyor требует MCPRIG_BENCH_SEARCH (JSON блока search)",
              file=sys.stderr)
        return 2
    if (code := gate_agent_binary()) is not None:
        return code

    out = pathlib.Path(args.out)
    rundir = out / "runs" / ts_now()
    rundir.mkdir(parents=True, exist_ok=True)
    ts = rundir.name
    # уборка не подтверждена: контейнеры/сети/порты/сервер мира могли остаться
    cleanup_errors = {}
    if isolated:
        # метка прогона: остатки прошлых прогонов (SIGKILL обработчиком не ловится)
        sweep_errors = []
        stale = sandbox.sweep_stale(keep=ts, errors=sweep_errors)
        if stale:
            print(f"убраны остатки прошлых прогонов: {', '.join(stale)}", file=sys.stderr)
        merge_unique(cleanup_errors, "stale", [{"error": e} for e in sweep_errors])
        for err in sweep_errors:
            print(f"ВНИМАНИЕ: остатки прошлых прогонов не убраны: {err}", file=sys.stderr)
    # SIGKILL прошлого прогона оставил в --out токен мира: чистим до новых ячеек
    stale_errors = []
    stale_files = scrub_stale_worlds(out, errors=stale_errors)
    if stale_files:
        print(f"вычищен токен мира в остатках: {len(stale_files)} файл(ов)",
              file=sys.stderr)
    # Рабочие папки агентов — вне дерева ответов; канарейка проверяет это до первого
    # прогона, а не после (иначе утечка обнаружится, когда данные уже записаны).
    work_root = fresh_dir(out / "work" / ts)
    isolation_check(work_root)
    no_answers(rundir, work_root)  # ответов на диске нет до первого прогона
    rec = recorder.Recorder(rundir)
    # общее на прогон состояние: оценки судьи, каппа, счётчик непроверенных прогонов
    # и отдельный счётчик стоимости судьи (она не входит в cost прогонов)
    judge_state = {"scores": [], "pairs": [], "errors": [], "unverified": 0,
                   "judge_tokens_in": 0, "judge_tokens_out": 0, "judge_cost": 0.0}
    started = time.time()
    cells = plan(args, 0)[0]
    if getattr(args, "tasks", None) == "real":
        # порты миров резервируются до пула: плечи из --port-base сдвинутся, а не
        # совпадут с gitea/xerj (9786–9794 при двух плечах)
        for i in range(len(cells)):
            for base in world_port_block(i, args):
                reserve_ports([base, base + 1, base + 2, base + 3])
    if args.verify in ("real", "judge") and getattr(args, "tasks", None) == "auto":
        print(f"ВНИМАНИЕ: авто-задачи tasks_v2 несут только check.kind=echo — "
              f"в режиме {args.verify} прогоны уйдут с answer_correct=null "
              f"и unverified=true (нужен tasks.json с check.fact/rubric)",
              file=sys.stderr, flush=True)

    catalog_all, tasks_all, cells_seen, degraded_all = [], [], [], {}
    quota_all, actual_all = {}, {}
    ports_all, failed_cells, hashes_all, isolation_all, auth_all = {}, {}, [], {}, {}
    scrub_errors, scrubbed_files = {}, {}
    merge_unique(scrub_errors, "stale", stale_errors)  # остатки SIGKILL: тоже код 2
    world_servers_all = set()  # фактический размер мира (gitea+serena+xerj), не --servers
    jobs = max(1, args.jobs)
    code = 0  # код отказа выбирает уборка; return из finally подавил бы SystemExit сигнала
    result_cells = set()  # ячейки, вернувшие результат: у них уборка уже в памяти

    try:
        with concurrent.futures.ThreadPoolExecutor(max_workers=jobs) as pool:
            futures = {pool.submit(cell_job, cell, i, rundir, ts, args, judge_state,
                                   work_root): cell
                       for i, cell in enumerate(cells)}
            for future in concurrent.futures.as_completed(futures):
                cell = futures[future]
                key = cell_key_of(cell)
                try:
                    got = future.result()
                except Exception as e:  # noqa: BLE001 — ячейка не роняет прогон; сигнал идёт наружу
                    failed_cells[key] = f"{type(e).__name__}: {e}"
                    print(f"ячейка {key}: упала — {failed_cells[key]}", file=sys.stderr, flush=True)
                    # проба мира не дошла до прогонов: её url/exit/status/stderr — в
                    # summary, иначе от «ячейка упала» остаётся голый TimeoutExpired
                    probe = getattr(e, "probe", None)
                    if probe:
                        isolation_all[key] = {"serena_probe": probe}
                    # уборка упавшей ячейки: возврата нет, ошибки едут на исключении
                    got_cleanup = getattr(e, "cleanup_errors", None) or []
                    merge_unique(cleanup_errors, key, got_cleanup)
                    for err in got_cleanup:
                        print(f"ячейка {key}: уборка не удалась: {err}", file=sys.stderr,
                              flush=True)
                    cells_seen.append(key)  # её частичные записи тоже сливаем в общие файлы
                    continue
                cells_seen.append(got["cell"])
                result_cells.add(got["cell"])
                ports_all[got["cell"]] = got["ports"]
                isolation_all[got["cell"]] = got.get("isolation")
                auth_all[got["cell"]] = got.get("auth")
                catalog_all.extend(got["catalog"])
                tasks_all.extend(got["tasks"])
                hashes_all.append(got.get("hashes") or {})
                if got["degraded"]:
                    degraded_all[got["cell"]] = got["degraded"]
                if got.get("quota"):
                    quota_all[got["cell"]] = got["quota"]
                if got.get("actual"):
                    actual_all[got["cell"]] = got["actual"]
                if got.get("world_servers"):
                    world_servers_all.add(int(got["world_servers"]))
                # уборка из результата ячейки: scrub.json мог не записаться
                merge_unique(scrub_errors, got["cell"], got.get("scrub_errors"))
                merge_unique(scrubbed_files, got["cell"], got.get("scrubbed"))
                merge_unique(cleanup_errors, got["cell"], got.get("cleanup_errors"))
    finally:
        # сигнал мог прервать сбор futures: готовые ячейки всё равно сливаем
        disk_cells = cells_on_disk(rundir, cells_seen)
        # уборка ячеек: провал чистки журнала виден и у ячейки, которая упала;
        # битый/пропавший scrub.json — ошибка, а не повод молча пропустить
        merge_scrub_files(rundir, disk_cells, result_cells, scrub_errors, scrubbed_files)
        counts = recorder.merge_cell_records(rundir, disk_cells)
        # ячейка на диске, но результата не вернула: при сигнале — прервана, не «ноль»
        for key in disk_cells:
            if key in cells_seen:
                continue
            cells_seen.append(key)
            if INTERRUPTED["signal"]:
                failed_cells.setdefault(
                    key, f"interrupted: прогон прерван ({INTERRUPTED['signal']})")
        # хеши прерванных ячеек: cell_job кладёт их на диск до возврата
        seen_cells = {item.get("cell") for item in hashes_all}
        hashes_all = list(hashes_all) + [h for h in hashes_on_disk(rundir)
                                         if h.get("cell") not in seen_cells]
        # транскрипт копился в памяти: на диск он попадает только сейчас, после прогонов
        counts["transcript"] = counts.get("transcript", 0) + recorder.flush(rec)
        run_rows = read_jsonl(rundir / "runs.jsonl")
        call_rows = read_jsonl(rundir / "calls.jsonl")
        n_runs = len(run_rows)
        exit_bad = sum(1 for r in run_rows if r.get("exit_code") not in (None, 0))
        # в реальном мире nonce парка не приходит никогда: проба «эхо» там
        # недействительна, вердикт даёт состояние мира (row["world"]).
        probe_bad = sum(1 for r in run_rows if r.get("probe_error") and not r.get("world"))
        # одно определение с stats.py: таймауты и harness в unverified не входят
        verdicts = bench_stats.verdict_stats(run_rows)
        unverified_runs = verdicts["unverified_n"]
        answerable = verdicts["answerable_n"]
        interrupted_runs = verdicts["interrupted_n"]
        timeouts = sum(1 for r in run_rows if is_timeout(r))
        mismatched = sum(1 for r in run_rows if r.get("calls_source_mismatch"))
        # конфиг opencode по плечу: больше одного хеша за прогон = агент его переписал
        config_unique = {}
        for r in run_rows:
            if r.get("arm") and r.get("config_sha256"):
                config_unique.setdefault(r["arm"], set()).add(r["config_sha256"])
        config_unique = {name: sorted(s) for name, s in config_unique.items()}
        # пик занятости диска по ячейке: строка несёт снимок после каждой задачи
        disk_bytes_max = {}
        for r in run_rows:
            value, key = r.get("disk_bytes"), r.get("cell")
            if isinstance(value, int) and key:
                disk_bytes_max[key] = max(disk_bytes_max.get(key, 0), value)
        injected = sum(1 for c in call_rows if c.get("injected"))
        rec.write_json("catalog.json", catalog_all)
        # задачи упавшей ячейки всё равно на диске: cell_job пишет их в finally
        for path in sorted((rundir / "cells").glob("*/tasks.json")):
            try:
                extra = json.loads(path.read_text(encoding="utf-8"))
            except (OSError, ValueError):
                continue
            for task in extra if isinstance(extra, list) else []:
                if not any(t.get("id") == task.get("id") and t.get("cell") == task.get("cell")
                           for t in tasks_all):
                    tasks_all.append(task)
        write_tasks(rundir, tasks_all)
        kappa = verify.cohen_kappa(judge_state["pairs"])
        judged = len(judge_state["scores"])
        issued = set()  # фактически выданные ключи: не «что просили», а что записали
        for by_arm in auth_all.values():
            for value in (by_arm or {}).values():
                if isinstance(value, str) and value.startswith("scrubbed:"):
                    issued.update(n for n in value[len("scrubbed:"):].split("+") if n)
        merged_hashes = merge_hashes(hashes_all, args.seed, args.arms)
        summary = {
            "generated_at": iso(time.time()),  # UTC, как started_at/ended_at прогонов
            "wall_ms": int((time.time() - started) * 1000),
            "config": {"servers": args.servers, "profiles": args.profiles,
                       "arms": args.arms, "models": args.models, "agent": args.agent,
                       "verify": args.verify, "reps": args.reps, "seed": args.seed,
                       "tasks": args.tasks, "task_count": args.task_count,
                       # реальный мир: фактический уровень и фильтр задач, а не флаги
                       "real_level": ((getattr(args, "real_level", None) or "all")
                                      if getattr(args, "tasks", None) == "real"
                                      else getattr(args, "real_level", None)),
                       "only": getattr(args, "only", None),
                       # сколько серверов в мире (gitea+serena+xerj), а не --servers
                       "world_servers": (next(iter(world_servers_all))
                                         if len(world_servers_all) == 1 else None),
                       "jobs": jobs, "port_base": args.port_base},
            # параметры прогона отдельно: по summary видно, с чем он шёл
            "params": {"task_timeout": args.task_timeout, "jobs": jobs,
                       "servers": args.servers, "profiles": args.profiles,
                       # порог свободного места — параметр прогона, а не константа в коде
                       "min_free_gib": round(sandbox.min_free_bytes() / 1024 ** 3, 3)},
            "cells": cells_seen,
            "cells_parallel": jobs,
            "ports": ports_all,
            # изоляция: флаг в каждой строке runs.jsonl, здесь — на прогон и по ячейкам
            "isolated": isolated,
            # какой демон изолировал: rootless обязателен, иначе стенд не стартовал
            "docker": (sandbox.docker_info() if isolated else None),
            # чем именно мерили: образ, opencode и фактический allowlist egress
            "image": sandbox.image_info() if isolated else None,
            "opencode": opencode_info(),
            "egress": sandbox.egress_config() if isolated else None,
            "rebuild_image": bool(getattr(args, "rebuild_image", False)),
            "isolation": isolation_all,
            # какие креденшелы реально ушли в песочницу; без неё — креденшелы дома хоста
            "auth": ("scrubbed:" + "+".join(sorted(issued))) if isolated else "host",
            "auth_by_cell": auth_all,
            "failed_cells": failed_cells,
            # уборка не удалась: журнал мог остаться с секретом — это не «чистый» прогон
            "scrub_errors": scrub_errors,
            # уборка не подтверждена: контейнеры/сети/порты/сервер мира могли остаться
            "cleanup_errors": cleanup_errors,
            # файлы с секретом, удалённые целиком (scrub_copies) — видно, что потеряно
            "scrubbed_files": scrubbed_files,
            # воспроизводимость: хеши задач, каталога, бинарей и рубрики
            "hashes": merged_hashes,
            # хеши обоих плеч рядом с итогом: видно, чем именно мерили, без копки
            "binary_sha256": merged_hashes["binary_sha256"],
            # какие типы задач файл задач выродил: на standard нет T4, и без пометки
            # ячейка выглядит полной, хотя H3 в ней не проверяется
            "degraded": degraded_all,
            # квота и факт по типам рядом с degraded: без них не видно, чего не хватило
            "quota": quota_all,
            "actual": actual_all,
            "n_runs": counts.get("runs", 0),
            "n_calls": counts.get("calls", 0),
            "n_transcript": counts.get("transcript", 0),
            "bad_lines": counts.get("bad", 0),
            # прогоны, которым выбранный режим не смог проверить ответ (нет fact/rubric)
            "unverified_runs": unverified_runs,
            "probe_errors": probe_bad,
            # целостность: внедрённые отказы стенда, упавшие и оборванные прогоны
            "injected_failures": injected,
            "exit_nonzero": exit_bad,
            "exit_nonzero_rate": round(exit_bad / n_runs, 4) if n_runs else 0.0,
            "timeouts": timeouts,
            "timeouts_rate": round(timeouts / n_runs, 4) if n_runs else 0.0,
            # обрыв стенда сигналом: отдельно от таймаутов задачи, в знаменатель не идёт
            "interrupted_runs": interrupted_runs,
            **({"interrupted": True, "interrupt_signal": INTERRUPTED["signal"]}
               if INTERRUPTED["signal"] else {}),
            # вызовы, которых статистика mcprig не видела (её глушили) или видела лишние
            "calls_source_mismatch": mismatched,
            # прогоны, после которых журнал парка имел битую строку: вызов мог потеряться
            "journal_broken_runs": sum(1 for r in run_rows if r.get("journal_broken")),
            # канал nonce пробы: без журнала парка (real) nonce из stdout и не независим
            "probe_sources": dict(Counter(r.get("probe_source") for r in run_rows)),
            # откуда взяты вызовы: journal (фейк-парк) или mcprig-stats (мир/живой набор)
            "calls_sources": dict(Counter(r.get("calls_source") for r in run_rows)),
            # ответ верен по миру, но вызовов через mcprig нет: работа мимо стенда
            "no_attribution_runs": sum(1 for r in run_rows
                                       if r.get("unverified_reason") == "no_attribution"),
            # файлы остатков не переписаны (root/ro): токен мог остаться
            "scrub_stale_warnings": list(SCRUB_STALE_WARNINGS),
            # строки, где неизвестен сам снимок мира или жив процесс агента: вердикта нет
            **stop_counters(run_rows),
            # real: учёт вызовов — самоотчёт mcprig, а не журнал парка
            "calls_untrusted_runs": sum(1 for r in run_rows if r.get("calls_untrusted")),
            "untrusted_runs": sum(1 for r in run_rows if r.get("untrusted")),
            # смысл tasks_sha256 сменился в ad57044: с 2.3 задачи хешируются с тегом
            # `cell`, у версий <= 2.2 тега не было — межверсионные хеши несравнимы
            # 2.4: мир поднимается на плечо, проверки мира — verifier_sha256
            "version_note": "tasks_sha256 с bench_version >= 2.3 считается по задачам "
                            "с тегом cell; хеши версий <= 2.2 писались без него. "
                            "С 2.4 мир поднимается на плечо (2.3 делил один мир между "
                            "плечами) и проверки мира хешируются в verifier_sha256",
            # различных config_sha256 на плечо: один — конфиг не правился (п.3)
            "config_sha256_unique": config_unique,
            # пик занятости диска по ячейке (байты): видно, где кончается место
            "disk_bytes_max": disk_bytes_max,
            # оценки судьи 1–5 (только --verify judge)
            "answer_quality": quality_block(judge_state["scores"]),
            "judge": {
                "model": JUDGE_MODEL,
                # cli — `opencode run` в песочнице, api — HTTP с temperature 0 с хоста
                "mode": verify.judge_mode(),
                # голосов на ответ: 1 — как прежде; >1 — медиана независимых оценок
                "votes": verify.judge_votes(),
                "scored": judged,
                "doubles": len(judge_state["pairs"]),
                # доля прогонов, которые судятся второй раз (из неё и набраны пары)
                "double_share": JUDGE_DOUBLE_SHARE,
                # всего пар до любых срезов: по этому числу видно, хватает ли на каппу
                "pairs_total": len(judge_state["pairs"]),
                "min_pairs": MIN_JUDGE_PAIRS,
                "kappa": kappa,
                # сами пары 1–5: каппу можно пересчитать из артефакта, без прогона
                "pair_scores": [list(p) for p in judge_state["pairs"]],
                # сырое согласие видно рядом с каппой: при перекосе оценок
                # каппа проседает, хотя судья повторяет себя
                "agreement": kappa_report(judge_state["pairs"])["agreement"],
                # каппа по вердикту «сдал/не сдал» — то, чем конвейер реально пользуется
                "kappa_binary": kappa_report(judge_state["pairs"])["kappa_binary"],
                "target": 0.7,
                # без единой оценки цель не «достигнута»: раньше kappa=None давал True
                # каппа без пар не считается: одна оценка «достижением» не бывает
                "meets_target": judge_goal(judged, len(judge_state["pairs"]), kappa),
                # стоимость судьи отдельно: она не входит в cost прогонов
                "judge_tokens_in": judge_state["judge_tokens_in"],
                "judge_tokens_out": judge_state["judge_tokens_out"],
                "judge_cost": judge_state["judge_cost"],
                "errors": judge_state["errors"][:20],
            } if args.verify == "judge" else None,
            "note": "агрегаты по ячейкам с Уилсоном и Мак-Немаром — stats.py --dir <out>",
        }
        rec.write_json("summary.json", summary)
        print(json.dumps({k: summary[k] for k in (
            "cells", "n_runs", "n_calls", "n_transcript", "failed_cells",
            "scrub_errors", "cleanup_errors", "unverified_runs", "probe_errors",
            "injected_failures", "exit_nonzero_rate", "timeouts", "bad_lines",
            "hashes")}, ensure_ascii=False))
        print("каталог прогона:", rundir)
        # провал изоляции и полный провал ячеек — не «выполнено»: код 2, как у гейта.
        # Возврата здесь нет: сигнал (SIGTERM → SystemExit 143) должен пройти наружу.
        if args.check_isolation and failed_cells:
            print(f"ОТКАЗ: проверка изоляции не прошла: {json.dumps(failed_cells, ensure_ascii=False)}",
                  file=sys.stderr)
            code = 2
        elif args.verify in ("real", "fact") and n_runs and summary["unverified_runs"] == n_runs:
            print(f"ОТКАЗ: --verify {args.verify} не проверил ни одного прогона "
                  "(в задачах нет check.fact) — замер пустой", file=sys.stderr)
            code = 2
        elif args.verify == "judge" and judged == 0 and not args.check_isolation:
            print("ОТКАЗ: --verify judge не получил ни одной оценки — замер качества "
                  "пустой, target не достигнут", file=sys.stderr)
            code = 2
        elif args.verify == "echo" and n_runs and probe_bad == n_runs:
            # все пробы упали: вердиктов нет, и без этой ветки причина выглядела бы
            # как «агент не смог», хотя проверять было нечем
            print(f"ОТКАЗ: --verify echo — проба тула не удалась во всех {n_runs} "
                  "прогонах, проверять ответ нечем", file=sys.stderr)
            code = 2
        elif answerable == 0 and n_runs and not args.check_isolation and not INTERRUPTED["signal"]:
            # артефакт с числами при нулевом знаменателе утверждал бы больше, чем знает
            print(f"ОТКАЗ: ни одного вердикта из {n_runs} прогонов — доля успеха "
                  "не измерена", file=sys.stderr)
            code = 2
        elif args.verify == "judge" and not judge_state["pairs"] and not args.check_isolation:
            print("ОТКАЗ: --verify judge не судил ни одного прогона дважды — каппа "
                  "не считается, согласие судьи не проверено", file=sys.stderr)
            code = 2
        elif args.verify == "judge" and any("судья" in str(v) for v in failed_cells.values()):
            print("ОТКАЗ: судья из контейнера не отвечает — замер качества нечем считать",
                  file=sys.stderr)
            code = 2
        elif summary["world_snapshot_runs"] or summary["reap_left_runs"]:
            # снимок мира не снят или процесс агента пережил задачу: строка не вердикт,
            # и прогон с такими строками не «выполнен» (код 2 гейта)
            print("ОТКАЗ: строки без вердикта стенда: "
                  f"world_snapshot={summary['world_snapshot_runs']}, "
                  f"reap_left={summary['reap_left_runs']}", file=sys.stderr)
            code = 2
        elif scrub_errors:
            print("ОТКАЗ: журнал парка не вычищен — секрет мог остаться в --out: "
                  f"{json.dumps(scrub_errors, ensure_ascii=False)}", file=sys.stderr)
            code = 2
        elif summary["bad_lines"]:
            # битая строка записи — потерянный вызов/вердикт: проверка прибора (prereg)
            print(f"ОТКАЗ: битые строки в записях ячеек ({summary['bad_lines']}) — "
                  "вызов или вердикт мог потеряться", file=sys.stderr)
            code = 2
        elif cleanup_errors:
            print("ОТКАЗ: уборка не подтверждена — контейнеры, сети или порты могли "
                  f"остаться: {json.dumps(cleanup_errors, ensure_ascii=False)}",
                  file=sys.stderr)
            code = 2
        elif not args.check_isolation and failed_cells:
            print(f"ОТКАЗ: ячейки упали: {json.dumps(failed_cells, ensure_ascii=False)}",
                  file=sys.stderr)
            code = 2
        elif not args.check_isolation and n_runs == 0:
            print("ОТКАЗ: ни одного прогона не записано — все ячейки упали "
                  f"({json.dumps(failed_cells, ensure_ascii=False)})", file=sys.stderr)
            code = 2
    return code


if __name__ == "__main__":
    sys.exit(main())
