#!/usr/bin/env python3
"""Запись трёх потоков agentbench v2: runs.jsonl, calls.jsonl, transcript.jsonl.

Контракт — docs/history/proposals/0004-agentbench-v2.md, раздел «Что записываем».

Источники:
- вызовы MCP — журнал статистики плеча `raw-YYYY-MM-DD.jsonl` из каталога `stats`
  рядом с конфигом набора (`cmd/mcprig/main.go:333`). Читаются только новые строки:
  класс StatsTail запоминает число строк по каждому файлу;
- транскрипт — база opencode `~/.local/share/opencode/opencode.db`, таблица
  `session_message` (тип, seq, data с частями text/reasoning/tool). Сессия
  создаётся стендом заранее (`opencode run -s <id>`), поэтому id известен точно;
- если база недоступна, транскрипт собирается из stdout `opencode run --format json`
  (события `tool_use` и `text`) и помечается `source: "stdout"`.

Токены и стоимость: у `session_message` их нет, поэтому берутся из `step_finish`
(stdout, сумма по шагам) либо из `session_v2` (tokens_input/output/cost) — с полем
`tokens_source`, чтобы в отчёте было видно происхождение.
"""
from __future__ import annotations

import fcntl
import hashlib
import json
import os
import pathlib
import sqlite3
import threading

DB = pathlib.Path(os.environ.get("AGENTBENCH_OPENCODE_DB",
                                 "~/.local/share/opencode/opencode.db")).expanduser()
RESULT_HEAD = 2048  # (байт) сколько текста результата хранить в транскрипте


def sha256(text):
    return hashlib.sha256(text.encode("utf-8", "replace")).hexdigest()


def head(text, limit=RESULT_HEAD):
    """Первые limit байт по границе руны."""
    if len(text) <= limit:
        return text
    cut = limit
    while cut > 0 and (ord(text[cut]) & 0xC0) == 0x80:
        cut -= 1
    return text[:cut]


# ─── три потока ──────────────────────────────────────────────────────────────

class Recorder:
    """Пишет строки в три JSONL одного прогонного каталога.

    Обе полосы (плечи) идут параллельно в одном процессе, поэтому запись под замком:
    иначе строка одного плеча рвётся посреди строки другого.
    """

    def __init__(self, rundir, defer_transcript=False):
        self.dir = pathlib.Path(rundir)
        self.dir.mkdir(parents=True, exist_ok=True)
        self.paths = {name: self.dir / f"{name}.jsonl" for name in ("runs", "calls", "transcript")}
        self.defer_transcript = defer_transcript  # копить в памяти, писать после прогонов
        for name, p in self.paths.items():
            if not (defer_transcript and name == "transcript"):
                p.touch()
        self.lock = threading.Lock()

    def append(self, stream, row):
        if stream == "transcript" and self.defer_transcript:
            defer([row])
            return
        line = json.dumps(row, ensure_ascii=False)
        with self.lock:
            with open(self.paths[stream], "a", encoding="utf-8") as f:
                f.write(line + "\n")

    def run(self, row):
        self.append("runs", row)

    def call(self, row):
        self.append("calls", row)

    def transcript(self, rows, transcript_path=None):
        if self.defer_transcript:
            defer(rows)
            return
        for row in rows:
            self.append("transcript", row)

    def write_json(self, name, value):
        (self.dir / name).write_text(json.dumps(value, ensure_ascii=False, indent=1),
                                     encoding="utf-8")


STREAMS = ("runs", "calls", "transcript")

# Транскрипт — это ответы агента (аргументы и результаты вызовов), поэтому на диск он
# попадает только после прогонов: иначе его находит любой агент по пути из `ps`.
_DEFERRED = []
_DEFERRED_LOCK = threading.Lock()


def defer(rows):
    with _DEFERRED_LOCK:
        _DEFERRED.extend(rows)


def flush(rec):
    """Записать накопленный транскрипт в общий файл прогона; возвращает число строк."""
    with _DEFERRED_LOCK:
        rows, _DEFERRED[:] = list(_DEFERRED), []
    was_deferred, rec.defer_transcript = rec.defer_transcript, False
    try:
        for row in rows:
            rec.append("transcript", row)
    finally:
        rec.defer_transcript = was_deferred
    return len(rows)



def merge_cell_records(rundir, cells):
    """Слить поячеечные jsonl в общие файлы прогона: одна битая строка — счётчик, не падение.

    Ячейки пишут каждая в свой `cells/<cell>/records/`, поэтому падение одной не
    теряет записи остальных; сливать нужно и после падения, отсюда вызов из finally.
    transcript_path в строках runs переписывается на общий файл — он и есть носитель.
    """
    rundir = pathlib.Path(rundir)
    counts, bad = {}, 0
    for stream in STREAMS:
        dest = rundir / f"{stream}.jsonl"
        # Общий файл пишется во временный и подменяется атомарно: открытие dest на
        # "w" до чтения клеток теряло прошлое содержимое при падении посреди слияния.
        tmp = dest.with_name(dest.name + ".tmp")
        transcript = str(rundir / "transcript.jsonl")
        n = 0
        try:
            with open(tmp, "w", encoding="utf-8") as out:
                for cell in cells:
                    src = rundir / "cells" / cell / "records" / f"{stream}.jsonl"
                    if not src.exists():
                        continue
                    for line in src.read_text(encoding="utf-8", errors="replace").splitlines():
                        line = line.strip()
                        if not line:
                            continue
                        try:
                            row = json.loads(line)
                        except ValueError:
                            bad += 1
                            continue
                        if stream == "runs":
                            row["transcript_path"] = transcript
                        out.write(json.dumps(row, ensure_ascii=False) + "\n")
                        n += 1
            os.replace(tmp, dest)
        except BaseException:
            try:
                tmp.unlink()
            except OSError:
                pass
            raise
        counts[stream] = n
    counts["bad"] = bad
    return counts


# ─── вызовы MCP из журнала статистики плеча ──────────────────────────────────

def _raw_segment_key(path):
    """Ключ сортировки raw-YYYY-MM-DD[.N].jsonl: дата, затем номер сегмента."""
    name = path.name
    mid = name
    if name.startswith("raw-") and name.endswith(".jsonl"):
        mid = name[len("raw-"):-len(".jsonl")]
    day, _, seg = mid.partition(".")
    try:
        seg_num = int(seg) if seg else 0
    except ValueError:
        seg_num = 0
    return (day, seg_num, name)


class StatsTail:
    """Журнал `raw-*.jsonl` плеча: «запомни число строк и читай только новые».

    Строка rawLine (internal/stats/history.go:96): time, client, server, tool, ms,
    failed, err. Байтов запроса/ответа и rerank в журнале нет — в calls.jsonl они
    уходят как null, чтобы не выдавать неизвестное за ноль.

    Сегменты дня пишутся как `raw-YYYY-MM-DD.jsonl` (номер 0) и
    `raw-YYYY-MM-DD.N.jsonl`; читаются в числовом порядке номера, а не в
    лексикографическом (`.10` после `.2`).
    """

    def __init__(self, stats_dir, clients=("opencode",)):
        """clients — подстроки метки клиента; None — брать любой клиент.

        Метка складывается из ключа и User-Agent (internal/stats/client.go), а кодовая
        мода opencode шлёт Python-urllib: в мире реальных задач фильтр «opencode»
        выбрасывал настоящие вызовы агента, и прогон выглядел как «вызовов нет».
        """
        self.dir = pathlib.Path(stats_dir)
        self.clients = clients
        self.mark = {}
        # Битая строка (недописанная запись) ведёт себя как в JournalTail: take
        # останавливается на ней, mark не сдвигается, прогон получает unverified,
        # а не «ни одного вызова». Иначе вызов терялся навсегда.
        self.broken = 0
        self._broken_at = set()
        self.stuck = False

    def _lines(self, path):
        try:
            return path.read_text(encoding="utf-8", errors="replace").splitlines()
        except FileNotFoundError:
            return []

    def take(self, **extra):
        """Новые события журнала с прошлого вызова. extra дописывается в каждую строку.

        bench.py кладёт сюда метки вызова: cell_key, tier, profile, model, rep и
        `injected` (отказ внедрил стенд, а не агент).
        """
        out = []
        broken_here = False
        for path in sorted(self.dir.glob("raw-*.jsonl"), key=_raw_segment_key):
            lines = self._lines(path)
            start = self.mark.get(path.name, 0)
            if len(lines) < start:  # ротация: файл переписан заново
                start = 0
            stop = None
            for index in range(start, len(lines)):
                line = lines[index]
                try:
                    ev = json.loads(line)
                except ValueError:
                    # недописанная или испорченная строка: mark остаётся на ней —
                    # сдвиг через неё потерял бы вызов молча и навсегда
                    stop = index
                    self.stuck = True
                    if index not in self._broken_at:
                        self._broken_at.add(index)
                        self.broken += 1
                    break
                client = str(ev.get("client", ""))
                if self.clients and not any(c in client for c in self.clients):
                    continue  # чужие клиенты (панель, ручные curl) не считаем
                out.append({
                    "ts": ev.get("time"),
                    "server": ev.get("server", ""),
                    "tool": ev.get("tool", ""),
                    "ms": ev.get("ms"),
                    "failed": bool(ev.get("failed")),
                    "error_text": ev.get("err") or None,
                    # журнал этого не хранит — честный null, а не выдуманный ноль
                    "request_bytes": None,
                    "response_bytes": None,
                    "truncated": None,
                    "rerank": None,
                    "rerank_error": None,
                    **extra,
                })
            self.mark[path.name] = len(lines) if stop is None else stop
            broken_here = broken_here or stop is not None
        # недописанная строка дописалась (или журнал ротирован) — журнал снова полон:
        # без сброса всё плечо до конца получало бы stats_stuck, хотя работа видна
        if not broken_here:
            self.stuck = False
        return out


class JournalTail:
    """Журнал фейк-парка (`fleetcalls.jsonl`): вызовы глазами самого парка.

    На сборках до A5 агент глушил статистику mcprig (`X-MCPRig-Caller: panel`,
    фильтр по `client` в StatsTail); с A5 нужен служебный токен панели, которого
    у агента нет. Поэтому журнал — независимая правда: файл лежит в каталоге
    mcprig, агенту не смонтирован, строку туда пишет только serve_catalog.py.
    """

    def __init__(self, path):
        self.path = pathlib.Path(path)
        self.mark = 0
        # битые строки: недописанная запись теряла вызов молча — по счётчику строка
        # прогона получает unverified, а не вердикт
        self.broken = 0
        self._broken_at = set()
        # залипший журнал: mark стоит на неустранимой битой строке, и все следующие
        # прогоны видят invoke=[] при нулевой дельте. Один раз сломался — неполон до
        # конца плеча: прогоны после этого непроверены, а не «ни одного вызова».
        self.stuck = False

    def exists(self):
        return self.path.exists()

    @property
    def error_path(self):
        return self.path.with_name(self.path.name + ".error")

    def error_state(self):
        """Размер и mtime `<journal>.error`: рост между двумя снимками — отказ записи."""
        try:
            st = self.error_path.stat()
        except OSError:
            return None
        return (st.st_size, st.st_mtime_ns)

    def error_text(self, limit=200):
        """Последняя причина отказа записи журнала — в строку прогона."""
        try:
            lines = self.error_path.read_text(encoding="utf-8", errors="replace").splitlines()
        except OSError:
            return ""
        return (lines[-1].strip() if lines else "")[:limit]

    def probe(self):
        """Журнал действительно пишется? Пробная строка и чтение её назад.

        Стенд зовёт это на старте ячейки: молча нерабочий журнал (права, диск)
        оставил бы T6 без независимой правды. Провал — OSError, не пустой журнал.
        """
        line = '{"probe": true}'
        with self.path.open("a", encoding="utf-8") as fh:
            fd = fh.fileno()
            # блокирующий замок: писатель держит его миллисекунды, а LOCK_NB давал бы
            # ложный провал ячейки; на ФС без замков flock всё равно даёт ENOTSUP/ENOLCK
            fcntl.flock(fd, fcntl.LOCK_EX)
            try:
                fh.write(line + "\n")
                fh.flush()
                os.fsync(fd)
            finally:
                fcntl.flock(fd, fcntl.LOCK_UN)
        if line not in self.path.read_text(encoding="utf-8", errors="replace"):
            raise OSError(f"пробная строка не читается назад: {self.path}")

    def take(self, **extra):
        """Новые вызовы с прошлого take. `extra` дописывается в каждую строку.

        Битая строка (недописанная запись) вызовом не считается и mark через неё не
        сдвигается: сдвиг пропустил бы потерю молча, а следующая строка (склейка с
        остатком) уже не восстановится. `self.broken` считает такие строки.
        """
        try:
            lines = self.path.read_text(encoding="utf-8", errors="replace").splitlines()
        except FileNotFoundError:
            return []
        start = self.mark
        if len(lines) < start:  # журнал переписан заново
            start = 0
        out, stop = [], None
        for index in range(start, len(lines)):
            line = lines[index]
            try:
                ev = json.loads(line)
            except ValueError:
                ev = None
            if not isinstance(ev, dict):
                stop = index  # недописанная или испорченная строка: mark остаётся на ней
                # строка не восстановится сама (файл только дописывается): журнал этого
                # плеча неполон до конца, и прогоны после него непроверены
                self.stuck = True
                if index not in self._broken_at:
                    self._broken_at.add(index)
                    self.broken += 1
                break
            if ev.get("probe"):  # проверка записи журнала, а не вызов парка
                continue
            status = str(ev.get("status") or "")
            out.append({
                "ts": ev.get("ts"),
                "server": ev.get("server", ""),
                "tool": ev.get("tool", ""),
                "ms": ev.get("ms"),
                "failed": status != "ok",
                "error_text": ev.get("error") or None,
                # аргументы — как их получил парк: по ним считаются заглушки и arg_errors
                "args": ev.get("args"),
                "nonce": ev.get("nonce"),
                "status": status,
                "request_bytes": None,
                "response_bytes": None,
                "truncated": None,
                "rerank": None,
                "rerank_error": None,
                **extra,
            })
        self.mark = len(lines) if stop is None else stop
        return out


# ─── транскрипт из базы opencode ─────────────────────────────────────────────

def _connect(db=None):
    return sqlite3.connect("file:%s?mode=ro" % (db or DB), uri=True, timeout=5)


def session_exists(session_id, db=None):
    try:
        with _connect(db) as conn:
            row = conn.execute("select 1 from session_v2 where id = ?", (session_id,)).fetchone()
        return row is not None
    except sqlite3.Error:
        return False


def session_totals(session_id, db=None):
    """Итог по сессии: токены и стоимость. Пустой словарь, если базы нет."""
    try:
        with _connect(db) as conn:
            row = conn.execute(
                "select coalesce(tokens_input,0), coalesce(tokens_output,0), "
                "coalesce(tokens_reasoning,0), coalesce(cost,0) from session_v2 where id = ?",
                (session_id,)).fetchone()
    except sqlite3.Error:
        return {}
    if not row:
        return {}
    return {"tokens_in": row[0], "tokens_out": row[1], "tokens_reasoning": row[2], "cost": row[3]}


def _tool_rows(part, seq, source="db"):
    rows = []
    state = part.get("state") or {}
    text = state.get("output") or ""
    if not text:
        content = state.get("content") or []
        text = "".join(c.get("text", "") for c in content if isinstance(c, dict))
    rows.append({
        "role": "tool",
        "name": part.get("name") or part.get("tool"),
        "id": part.get("id"),
        "args": state.get("input"),
        "status": state.get("status"),
        "result_head": head(text),
        "result_bytes": len(text),
        "result_sha256": sha256(text),
        "seq": seq,
        "source": source,
    })
    return rows


def from_db(session_id, db=None):
    """Полный лог сессии из `session_message`. ([], reason) при неудаче."""
    try:
        conn = _connect(db)
    except sqlite3.Error as e:
        return [], "open db: %s" % e
    try:
        rows = conn.execute(
            "select type, seq, data from session_message where session_id = ? order by seq, id",
            (session_id,)).fetchall()
    except sqlite3.Error as e:
        return [], "query: %s" % e
    finally:
        conn.close()

    out = []
    for typ, seq, data in rows:
        try:
            body = json.loads(data)
        except ValueError:
            continue
        if typ == "user":
            out.append({"role": "user", "seq": seq, "text": body.get("text", ""),
                        "source": "db"})
        elif typ == "assistant":
            text, reasoning, tools = [], [], []
            for part in body.get("content") or []:
                kind = part.get("type")
                if kind == "text":
                    text.append(part.get("text", ""))
                elif kind == "reasoning":
                    reasoning.append(part.get("text", ""))
                elif kind == "tool":
                    tools.extend(_tool_rows(part, seq))
            out.append({"role": "assistant", "seq": seq, "text": "".join(text),
                        "reasoning": "".join(reasoning) or None,
                        "model": body.get("model"), "agent": body.get("agent"),
                        "tokens": None,  # session_message токенов не хранит
                        "source": "db"})
            out.extend(tools)
        # system/synthetic/idle и прочее в транскрипт не идут: это не диалог
    return out, None


def from_stdout(events):
    """Транскрипт из потока `opencode run --format json` (events — разобранные строки)."""
    out = []
    for i, ev in enumerate(events):
        part = ev.get("part") or {}
        if ev.get("type") == "tool_use":
            out.extend(_tool_rows({"name": part.get("tool"), "id": part.get("id"),
                                   "state": part.get("state")}, i, source="stdout"))
        elif ev.get("type") == "text" and part.get("text"):
            out.append({"role": "assistant", "seq": i, "text": part["text"], "source": "stdout"})
    return out


def auth_secrets(path):
    """Значения креденшелов из auth.json плеча: их не место в транскрипте."""
    try:
        data = json.loads(pathlib.Path(path).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return []
    values = []

    def walk(node):
        if isinstance(node, dict):
            for key, value in node.items():
                if key in ("key", "access", "refresh", "token", "password") \
                        and isinstance(value, str) and len(value) >= 8:
                    values.append(value)
                else:
                    walk(value)
        elif isinstance(node, list):
            for item in node:
                walk(item)

    walk(data)
    return values


def redact(node, secrets):
    """Рекурсивно заменяет значения секретов на `[secret:auth]` (строки, dict, списки)."""
    if not secrets:
        return node
    if isinstance(node, str):
        for secret in secrets:
            node = node.replace(secret, "[secret:auth]")
        return node
    if isinstance(node, dict):
        return {k: redact(v, secrets) for k, v in node.items()}
    if isinstance(node, list):
        return [redact(item, secrets) for item in node]
    return node


def scrub_jsonl(path, secrets, required=False):
    """Вычёркивает секреты в jsonl-файле на месте, под тем же flock, что у писателя.

    Журнал парка пишется до того, как известны секреты, и хранит аргументы как есть:
    агент, передавший ключ аргументом, оставил бы его в `--out` открытым текстом.
    Замена файла (`os.replace`) теряет строку писателя, открывшего старый inode,
    поэтому правится тот же файл: `serve_catalog.py` берёт тот же `flock`.
    Неразбираемая строка остаётся уликой, но значение секрета из неё тоже уходит.
    `required` — журнал обязан существовать (включён, а файла нет — это ошибка).
    Возвращает число изменённых строк; 0 — менять нечего, файл не тронут.
    """
    path = pathlib.Path(path)
    values = [s for s in secrets if s]
    if not values:
        if required and not path.is_file():
            raise RuntimeError(f"журнал парка не найден: {path}")
        return 0
    if not path.is_file():
        if required:
            raise RuntimeError(f"журнал парка не найден: {path}")
        return 0
    fd = os.open(str(path), os.O_RDWR)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        chunks = []
        while chunk := os.read(fd, 1 << 20):
            chunks.append(chunk)
        original = b"".join(chunks)
        # делим только по "\n": splitlines() рвёт строку на U+2028/U+2029/U+0085,
        # и число строк в журнале менялось бы от содержимого значения
        raw_lines = original.decode("utf-8", "replace").split("\n")
        if raw_lines and raw_lines[-1] == "":
            raw_lines.pop()  # хвостовой перевод строки не делает лишнюю строку
        lines, changed = [], 0
        for raw in (line[:-1] if line.endswith("\r") else line for line in raw_lines):
            try:
                item = json.loads(raw)
            except ValueError:
                fixed = redact(raw, values)  # улика остаётся, значение ключа — нет
            else:
                fixed = json.dumps(redact(item, values), ensure_ascii=False)
            changed += fixed != raw
            lines.append(fixed)
        # скан остатка — до раннего выхода: `redact` не трогает ключи JSON, и секрет
        # в имени поля давал бы changed=0 при живом секрете в строке
        leaked = sum(1 for line in lines if any(v in line for v in values))
        if leaked:
            raise RuntimeError(f"секрет остался в журнале {path}: "
                               f"строк {leaked} из {len(lines)}")
        if changed == 0:
            return 0
        data = ("\n".join(lines) + ("\n" if lines else "")).encode("utf-8")

        def write_all(payload):
            os.lseek(fd, 0, os.SEEK_SET)
            os.ftruncate(fd, 0)
            view = memoryview(payload)
            while view:
                view = view[os.write(fd, view):]

        try:
            write_all(data)
            os.fsync(fd)
        except OSError as e:
            try:  # недописанный журнал вернуть к исходному, если диск ещё принимает
                write_all(original)
                os.fsync(fd)
            except OSError:
                pass
            raise RuntimeError(f"журнал {path} не перезаписан "
                               f"(строк {len(lines)}): {e}") from e
        return changed
    finally:
        try:
            fcntl.flock(fd, fcntl.LOCK_UN)
        except OSError:
            pass
        os.close(fd)


def collect(session_id, stdout_events, rec, run_id, rows=None, db=None, secrets=None,
            sandboxed=False):
    """Пишет транскрипт прогона и возвращает (source, path, error).

    `secrets` — значения из auth.json плеча: агент с shell может их прочитать, и без
    вычёркивания ключ оказался бы в transcript.jsonl.
    `sandboxed` — база принадлежит агенту: её строки он пишет сам, это улика, а не метрика.
    """
    err = None
    if rows is None:
        if session_id:
            rows, err = from_db(session_id, db)
        else:
            rows = []
    source = "sandbox-db" if sandboxed else "db"
    if not rows:
        rows = from_stdout(stdout_events or [])
        source = "stdout" if not sandboxed else "sandbox-stdout"
    for row in rows:
        rec.append("transcript", redact({"run_id": run_id, **row}, secrets or []))
    path = str(rec.paths["transcript"])
    return {"transcript_source": source, "transcript_error": err, "transcript_path": path}


# ─── разбор stdout `opencode run --format json` ──────────────────────────────

def parse_events(stdout):
    """Строки JSON-потока; всё, что не JSON (логи, предупреждения), пропускается."""
    events = []
    for line in (stdout or "").splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            events.append(json.loads(line))
        except ValueError:
            continue
    return events


def answer_text(events):
    """Ответ — финальная реплика ассистента, а не склейка всего хода.

    Реплики различаются по `part.messageID`; пустая финальная не ответ — берётся
    предыдущая непустая. Событие без messageID — отдельная реплика: склейка всех
    таких событий в одну отдавала последним блоком весь ход целиком.
    """
    replies = []  # [(message_id, text)]
    for ev in events:
        if ev.get("type") != "text":
            continue
        part = ev.get("part") or {}
        mid = part.get("messageID") or ev.get("messageID")
        text = part.get("text") or ""
        if mid is not None and replies and replies[-1][0] == mid:
            replies[-1][1] += text
        else:
            replies.append([mid, text])
    for _, text in reversed(replies):
        if text.strip():
            return text
    return ""


def totals_from_events(events):
    """Токены и стоимость — сумма по событиям step_finish."""
    tin = tout = cost = 0
    seen = False
    for ev in events:
        part = ev.get("part") or {}
        tokens = part.get("tokens")
        if ev.get("type") != "step_finish" or not tokens:
            continue
        seen = True
        tin += int(tokens.get("input") or 0)
        tout += int(tokens.get("output") or 0)
        cost += float(part.get("cost") or 0)
    if not seen:
        return {}
    return {"tokens_in": tin, "tokens_out": tout, "cost": cost, "tokens_source": "stdout"}
