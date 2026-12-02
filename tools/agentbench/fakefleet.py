#!/usr/bin/env python3
"""Генератор фейковых MCP-стэков для agentbench v2.

См. docs/history/proposals/0004-agentbench-v2.md, разделы «Фейк-стэки 5/10/30/50»
и «Контракты данных».

Пишет в --dir четыре файла:

  catalog.json     [{"server","command","description","input_schema","domain","verb","noun","scope"}]
  latency.json     {"svc01": {"domain","latency_ms":[lo,hi],"error_rate"}}
  serve_catalog.py stdio MCP-сервер над catalog.json (латентность и отказы по домену)
  servers.json     конфиг mcprig: один stdio-сервер на svcNN, транспорт на --port

Пара серверов связана каталогом: тул на первом отдаёт id (поле `returns: "ids"`),
тул на втором принимает его (`accepts: "id"`). Связь записана явно — в `links` у
каталога и в `related` у объекта, — поэтому у задачи T9 один порядок серверов.

Детерминизм: два запуска с одним --seed дают побайтно тот же catalog.json —
вся случайность идёт из random.Random(seed), обход всегда по спискам.
"""
import argparse
import hashlib
import json
import random
import sys
from pathlib import Path

SCOPES = ["primary", "staging", "archive", "edge", "regional",
          "central", "legacy", "sandbox", "partner", "internal"]

NONCE_SEP = b"\x00"


def nonce_of(catalog_bytes, name):
    """nonce инструмента: первые 6 hex от sha256(catalog.json + NONCE_SEP + имя).

    Одна формула на генератор задач и на сгенерированный serve_catalog.py: иначе
    рубрика судьи называла бы маркер, которого парк не выдаёт.
    """
    return hashlib.sha256(catalog_bytes + NONCE_SEP + name.encode()).hexdigest()[:6]


# домен -> (label, verbs, nouns, latency_ms, error_rate)
DOMAINS = {
    "browser": ("browser automation",
                ["open", "navigate", "click", "fill", "screenshot", "scroll", "select", "close"],
                ["page", "tab", "selector", "form", "frame", "cookie", "element", "dialog",
                 "viewport", "session"],
                (200, 600), 0.01),
    "code": ("source code intelligence",
             ["search", "describe", "inspect", "rename", "refactor", "lint", "build", "review"],
             ["symbol", "function", "reference", "package", "file", "type", "import", "patch",
              "module", "test"],
             (1000, 3000), 0.05),
    "db": ("database",
           ["list", "get", "insert", "update", "delete", "count", "export", "explain"],
           ["table", "row", "index", "view", "column", "query", "migration", "schema",
            "constraint", "sequence"],
           (50, 200), 0.02),
    "git": ("version control",
            ["list", "get", "diff", "commit", "push", "pull", "merge", "blame"],
            ["branch", "commit", "tag", "remote", "diff", "patch", "stash", "release", "pr",
             "issue"],
            (100, 400), 0.02),
    "logs": ("log pipeline",
             ["tail", "grep", "search", "export", "count", "aggregate", "alert", "silence"],
             ["stream", "line", "event", "pattern", "alert", "window", "source", "level",
              "trace", "summary"],
             (100, 400), 0.03),
    "cloud": ("cloud infrastructure",
              ["list", "get", "create", "delete", "scale", "stop", "start", "rotate", "tag"],
              ["instance", "bucket", "volume", "secret", "key", "policy", "role", "snapshot",
               "image", "cluster"],
              (100, 400), 0.03),
    "docs": ("documentation",
             ["list", "get", "create", "update", "search", "publish", "export", "link"],
             ["page", "section", "anchor", "template", "comment", "revision", "space",
              "attachment", "index", "glossary"],
             (100, 400), 0.01),
    "testing": ("test runner",
                ["run", "list", "get", "retry", "report", "skip", "cover", "flake"],
                ["suite", "case", "run", "report", "fixture", "mock", "coverage", "flake",
                 "baseline", "artifact"],
                (100, 400), 0.02),
    "messaging": ("message broker",
                  ["send", "list", "get", "ack", "publish", "subscribe", "purge", "replay"],
                  ["queue", "topic", "message", "channel", "subscription", "consumer",
                   "dead_letter", "header", "batch", "room"],
                  (100, 400), 0.02),
    "files": ("file storage",
              ["list", "get", "upload", "download", "move", "delete", "stat", "checksum"],
              ["file", "directory", "symlink", "archive", "blob", "mount", "permission",
               "quota", "backup", "manifest"],
              (100, 400), 0.01),
}

PROFILES = {"light": (5, 5), "standard": (10, 15), "heavy": (30, 60)}

MONSTER_TOOLS = 150

HEAVY_ORDER = ["id", "mode", "since", "filters", "target", "limit", "offset", "options",
               "dry_run", "concurrency", "timeout_ms", "reason"]

HEAVY_PROPS = {
    "id": {"type": "string", "description": "Resource identifier, uuid or slug"},
    "mode": {"type": "string", "enum": ["preview", "apply", "force"],
             "description": "Execution mode; preview is read-only"},
    "since": {"type": "string", "format": "date-time",
              "description": "RFC3339 lower bound of the result window"},
    "filters": {"type": "object", "description": "Narrowing filters applied before paging",
                "properties": {"until": {"type": "string", "format": "date-time"},
                               "labels": {"type": "array", "items": {"type": "string"}},
                               "owner": {"type": "string"}}},
    "target": {"description": "Plain id or a typed reference",
               "oneOf": [{"type": "string", "description": "Plain id"},
                         {"type": "object",
                          "properties": {"kind": {"type": "string",
                                                  "enum": ["id", "slug", "query"]},
                                         "ref": {"type": "string"}},
                          "required": ["kind", "ref"]}]},
    "limit": {"type": "integer", "minimum": 1, "maximum": 500, "default": 50},
    "offset": {"type": "integer", "minimum": 0, "default": 0},
    "options": {"type": "array", "items": {"type": "string", "enum": ["json", "yaml", "csv"]}},
    "dry_run": {"type": "boolean", "default": True},
    "concurrency": {"type": "integer", "minimum": 1, "maximum": 32, "default": 4},
    "timeout_ms": {"type": "integer", "minimum": 100, "maximum": 600000, "default": 30000},
    "reason": {"type": "string", "description": "Free-form audit note stored with the change"},
}

STANDARD_PROPS = {
    "id": {"type": "string", "description": "Resource identifier"},
    "name": {"type": "string", "description": "Human readable name"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "default": 50},
    "owner": {"type": "string", "description": "Owning team or user"},
    "since": {"type": "string", "format": "date-time"},
    "mode": {"type": "string", "enum": ["preview", "apply"]},
    "tags": {"type": "array", "items": {"type": "string"}},
}
STANDARD_ORDER = ["id", "name", "limit", "owner", "since", "mode", "tags"]

STANDARD_EXTRAS = [
    "Filters accept an owner or a label selector.",
    "Results are paged with limit and offset.",
    "Returns ids, timestamps and the last revision.",
    "Pass mode=preview to validate arguments without side effects.",
]

HEAVY_SENTENCES = [
    "The response carries ids, the current revision and a status per {noun}.",
    "Call it in preview mode first and apply only when the diff matches what you expect.",
    "Filters accept an RFC3339 since boundary, an optional until boundary and label selectors.",
    "Pagination is explicit: limit 1..500 with offset, and a next cursor appears when more rows remain.",
    "Upstream failures come back as 5xx text with isError set; retry once before giving up.",
    "The target argument accepts either a plain id string or an object with kind and ref.",
    "Long responses are truncated unless full is set; the truncation marker names the tool and the byte count.",
    "Rate limits apply per deployment, so serialize bulk operations and keep concurrency at or below eight.",
    "Use dry_run to validate the arguments without side effects, then repeat with dry_run false.",
    "Audit notes are stored with every applied change in the {label} timeline.",
    "This description is deliberately long to imitate playwright and serena payloads in the fleet.",
    "Access is scoped to the {scope} deployment; other deployments stay hidden from this endpoint.",
]


def tool_count(profile, rng):
    if profile == "light":
        return PROFILES["light"][0]
    return rng.randint(*PROFILES[profile])


def _phrase(verb):
    return verb.replace("_", " ")


def desc_light(verb, noun, label, scope, rng):
    return (f"{_phrase(verb).capitalize()} {noun} entries of the {label} service "
            f"in the {scope} deployment. Returns the {noun} ids with their current status.")


def desc_standard(verb, noun, label, scope, rng):
    return (f"{_phrase(verb).capitalize()} {noun} entries of the {label} service "
            f"in the {scope} deployment. {rng.choice(STANDARD_EXTRAS)}")


def desc_heavy(verb, noun, label, scope, rng):
    target = rng.randint(320, 700)
    parts = [f"{_phrase(verb).capitalize()} {noun} entries of the {label} service in the "
             f"{scope} deployment and return ids, revision and status."]
    pool = [s.format(noun=noun, label=label, scope=scope) for s in HEAVY_SENTENCES]
    i = 0
    while len(" ".join(parts)) < target:
        parts.append(pool[i % len(pool)])
        i += 1
    text = " ".join(parts)
    if len(text) > 800:
        text = text[:799].rsplit(" ", 1)[0].rstrip(",.;") + "."
    return text


def schema_light(rng):
    return {"type": "object",
            "properties": {"id": {"type": "string", "description": "Resource identifier"}},
            "required": ["id"]}


def schema_standard(rng):
    n = rng.randint(1, 3)
    chosen = rng.sample(STANDARD_ORDER, n)
    props = {k: dict(STANDARD_PROPS[k]) for k in STANDARD_ORDER if k in chosen}
    required = [chosen[0]]
    return {"type": "object", "properties": props, "required": required}


def schema_heavy(rng):
    n = rng.randint(4, 10)
    optional = HEAVY_ORDER[3:]
    extra = rng.sample(optional, n - 3)
    order = [k for k in HEAVY_ORDER if k in ("id", "mode", "since") or k in extra]
    props = {k: dict(HEAVY_PROPS[k]) for k in order}
    return {"type": "object", "properties": props, "required": ["id", "mode", "since"]}


SHARED_PAIRS = 6  # ровно столько пар T7 нужно, чтобы найти тул на двух серверах одного домена

# Межсерверные пары T9: каталог в первом домене, объект по его id — во втором.
# Домены связаны по смыслу (код -> документация, база -> журналы), а не случайны.
RELATED_DOMAINS = [("browser", "code"), ("code", "docs"), ("git", "code"), ("db", "logs"),
                   ("cloud", "files"), ("messaging", "logs"), ("testing", "code"),
                   ("docs", "files"), ("browser", "docs")]
MAX_LINKS = 8


def pair_sequence(verbs, nouns):
    """Пары домена: общие для всех серверов (первые SHARED_PAIRS) и хвост.

    Общие пары одинаковы на всех серверах домена — из них T7 берёт один и тот же
    тул на двух серверах. Собираются так, чтобы соседи делили существительное
    (два глагола на noun): без этого у light из пяти тулов не набрать T3.
    Хвост сервер обходит с круговым сдвигом, поэтому пары внутри сервера не
    повторяются, пока хватает материала.
    """
    shared = [(verbs[i % len(verbs)], nouns[i // 2]) for i in range(SHARED_PAIRS)]
    tail = [p for p in ((v, n) for v in verbs for n in nouns) if p not in set(shared)]
    return shared, tail


def add_variant(desc, k):
    """Различитель для тулов сверх числа пар: вариант ставится в начало, чтобы
    первое предложение (из него собирается T1) тоже было уникальным."""
    tag = f"Variant {k} of this endpoint serving a different resource class: "
    if len(tag) + len(desc) <= 800:
        return tag + desc
    room = 800 - len(tag) - 2
    return tag + desc[:room].rsplit(" ", 1)[0].rstrip(",.;") + "."


def resolve_schema(schema):
    """Схема пары T9: `id` обязателен и принимается только выданный каталогом."""
    out = json.loads(json.dumps(schema))
    props = out.setdefault("properties", {})
    props.setdefault("id", {"type": "string", "description": "Identifier issued by the catalog tool"})
    required = list(out.get("required") or [])
    if "id" not in required:
        required.insert(0, "id")
    out["required"] = required
    return out


def add_links(catalog, meta, describe, schema_of, rng, monsters=()):
    """Межсерверная связка T9: сервер-каталог отдаёт id, сервер-объект принимает его.

    Пара — разные серверы из RELATED_DOMAINS, связь записана в links/related, чтобы
    порядок был единственным. Монстр-сервер не участвует: тест держит на нём 150 тулов.
    """
    used = set(monsters)
    pairs = []
    for domain_a, domain_b in RELATED_DOMAINS:
        for a in [s for s in meta if meta[s]["domain"] == domain_a and s not in used]:
            # один и тот же стенд с обеих сторон: чужой стенд из второй половины
            # текста иначе совпадёт с третьим сервером того же домена (проверка
            # candidates в test_fleet ищет метку домена и стенд по всему тексту)
            b = next((s for s in meta
                      if meta[s]["domain"] == domain_b and s not in used
                      and s != a and meta[s]["scope"] == meta[a]["scope"]), None)
            if b is None:
                continue
            used.update((a, b))
            pairs.append((a, b))
            break
        if len(pairs) == MAX_LINKS:
            break
    for a, b in pairs:
        ma, mb = meta[a], meta[b]
        nouns_a, nouns_b = DOMAINS[ma["domain"]][2], DOMAINS[mb["domain"]][2]
        noun_a = nouns_a[ma["idx"] % len(nouns_a)]
        noun_b = nouns_b[mb["idx"] % len(nouns_b)]
        cmd_a = f"{a}_{ma['domain']}_catalog_{noun_a}_{ma['count']}"
        cmd_b = f"{b}_{mb['domain']}_resolve_{noun_b}_{mb['count']}"
        catalog.append({
            "server": a, "command": cmd_a,
            "description": describe("catalog", noun_a, DOMAINS[ma["domain"]][0],
                                    ma["scope"], rng),
            "input_schema": schema_of(rng), "domain": ma["domain"],
            "verb": "catalog", "noun": noun_a, "scope": ma["scope"],
            "returns": "ids", "links": [{"server": b, "command": cmd_b}],
        })
        catalog.append({
            "server": b, "command": cmd_b,
            "description": describe("resolve", noun_b, DOMAINS[mb["domain"]][0],
                                    mb["scope"], rng),
            "input_schema": resolve_schema(schema_of(rng)), "domain": mb["domain"],
            "verb": "resolve", "noun": noun_b, "scope": mb["scope"],
            "accepts": "id", "related": [{"server": a, "command": cmd_a}],
        })


def build_catalog(servers_n, profile, domains, monster, seed):
    rng = random.Random(seed)
    catalog, latency, meta = [], {}, {}
    schema_of = {"light": schema_light, "standard": schema_standard,
                 "heavy": schema_heavy}[profile]
    describe = {"light": desc_light, "standard": desc_standard,
                "heavy": desc_heavy}[profile]
    # домены повторяются уже на малых N: два сервера одного домена — материал для T7
    cycle = min(len(domains), max(2, -(-servers_n // 2)))
    for idx in range(1, servers_n + 1):
        sname = f"svc{idx:02d}"
        domain = domains[(idx - 1) % cycle]
        label, verbs, nouns, lat_ms, err = DOMAINS[domain]
        scope = SCOPES[((idx - 1) // cycle) % len(SCOPES)]
        count = MONSTER_TOOLS if (monster and idx == 1) else tool_count(profile, rng)
        latency[sname] = {"domain": domain, "latency_ms": list(lat_ms), "error_rate": err}
        meta[sname] = {"idx": idx, "domain": domain, "scope": scope, "count": count}
        shared, tail = pair_sequence(verbs, nouns)
        head = shared[:count]
        start = (idx - 1) % len(tail)
        seen = {}
        for i in range(count):
            if i < len(head):
                verb, noun = head[i]
            else:
                verb, noun = tail[(start + i - len(head)) % len(tail)]
            seen[(verb, noun)] = seen.get((verb, noun), 0) + 1
            desc = describe(verb, noun, label, scope, rng)
            if seen[(verb, noun)] > 1:
                desc = add_variant(desc, seen[(verb, noun)])
            catalog.append({
                "server": sname,
                "command": f"{sname}_{domain}_{verb}_{noun}_{i}",
                "description": desc,
                "input_schema": schema_of(rng),
                "domain": domain,
                "verb": verb,
                "noun": noun,
                "scope": scope,
            })
    add_links(catalog, meta, describe, schema_of, rng,
              monsters=("svc01",) if monster else ())
    return catalog, latency


SERVE_SRC = '''#!/usr/bin/env python3
"""stdio MCP над catalog.json: латентность и отказы по домену, проверка аргументов по
inputSchema (no such tool / missing required / invalid argument), ответ ok:<tool>#<nonce>."""
import argparse
import datetime
import fcntl
import hashlib
import json
import os
import random
import sys
import time

p = argparse.ArgumentParser()
p.add_argument("--catalog", required=True)
p.add_argument("--latency-file", required=True)
p.add_argument("--server", required=True)
a = p.parse_args()

raw = json.load(open(a.catalog, encoding="utf-8"))
lat = json.load(open(a.latency_file, encoding="utf-8"))[a.server]
mine = [t for t in raw if t["server"] == a.server]
tools = [{"name": t["command"], "description": t["description"],
          "inputSchema": t["input_schema"]} for t in mine]
schemas = {t["command"]: t["input_schema"] for t in mine}
returns = {t["command"]: t.get("returns") for t in mine}
accepts = {t["command"]: t.get("accepts") for t in mine}
rng = random.Random()
catalog_bytes = open(a.catalog, "rb").read()
JOURNAL = os.environ.get("AGENTBENCH_FLEET_JOURNAL") or ""
JOURNAL_WARNED = False


def tool_nonce(name):
    """nonce на инструмент, а не на парк: ответ чужого тула нужную строку не даёт.

    Формула должна совпадать с nonce_of в fakefleet.py (его зовёт tasks_v2 для рубрики).
    """
    return hashlib.sha256(catalog_bytes + b"\\x00" + name.encode()).hexdigest()[:6]


# id выдан каталогом конкретного тула; объект на другом сервере принимает его же,
# поэтому множество собирается по всему каталогу
issued = {"obj-%s-0001" % tool_nonce(t["command"]) for t in raw if t.get("returns") == "ids"}


def journal(tool, args, status, ms, error):
    """Журнал парка: независимая правда о вызовах — статистику mcprig агент глушит.

    Возвращает причину, если строка не легла ЦЕЛИКОМ: короткая запись теряла вызов
    молча, и T6 видел «ни одного вызова» там, где вызов был.
    """
    global JOURNAL_WARNED
    if not JOURNAL:
        return None
    line = json.dumps({"ts": time.time(), "server": a.server, "tool": tool,
                       "args": args, "ms": round(ms, 1), "status": status,
                       "nonce": tool_nonce(tool), "error": error}, ensure_ascii=False)
    data = (line + "\\n").encode("utf-8")
    try:
        fd = os.open(JOURNAL, os.O_RDWR | os.O_APPEND | os.O_CREAT, 0o644)
        try:
            # журнал общий на 30 серверов: размер, запись и откат — под одним замком,
            # иначе откат срезал бы строку, которую сосед дописал между ними
            fcntl.flock(fd, fcntl.LOCK_EX)
            size = os.fstat(fd).st_size
            try:
                wrote = os.write(fd, data)
                if wrote != len(data):
                    raise OSError("короткая запись журнала: %d из %d байт" % (wrote, len(data)))
            except OSError as write_err:
                # частичная строка осталась бы хвостом: читатель встал бы на ней навсегда
                # и считал все следующие вызовы пропавшими — откат до длины перед записью
                try:
                    os.ftruncate(fd, size)
                except OSError as rollback_err:
                    # причина уйдёт в <journal>.error и в текст отказа клиенту
                    raise OSError("%s; откат не удался: %s"
                                  % (write_err, rollback_err)) from write_err
                raise
        finally:
            os.close(fd)
    except OSError as e:
        # причина — в <journal>.error и stderr: стенд на старте ячейки увидит нерабочий
        # журнал; клиенту отдаётся отказ (ниже), «ok» без строки журнала был бы ложью
        if not JOURNAL_WARNED:
            JOURNAL_WARNED = True
            try:
                fd = os.open(JOURNAL + ".error", os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o644)
                try:
                    os.write(fd, (str(e) + "\\n").encode("utf-8"))
                finally:
                    os.close(fd)
            except OSError:
                pass
            sys.stderr.write("журнал парка: %s\\n" % e)
            sys.stderr.flush()
        return str(e)
    return None

TYPES = {"string": str, "object": dict, "array": list, "boolean": bool,
         "integer": int, "number": (int, float)}


def check_object(prefix, schema, value):
    for req in schema.get("required") or []:
        if req not in value:
            return "missing required: " + (prefix + "." + req if prefix else req)
    for key, sub in (schema.get("properties") or {}).items():
        if key in value:
            err = check_value(prefix + "." + key if prefix else key, sub, value[key])
            if err:
                return err
    return None


def valid_datetime(text):
    """RFC3339: дата, время и смещение обязательны, 'garbage' и '2026-01-01' — нет."""
    try:
        stamp = datetime.datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return False
    return stamp.tzinfo is not None and "T" in text


def check_value(name, schema, value):
    if "oneOf" in schema:
        matched = sum(1 for branch in schema["oneOf"]
                      if check_value(name, branch, value) is None)
        if matched != 1:
            return "invalid argument: " + name
        return None
    kind = schema.get("type")
    if kind in TYPES:
        ok = isinstance(value, TYPES[kind])
        if kind in ("integer", "number") and isinstance(value, bool):
            ok = False
        if not ok:
            return "invalid argument: " + name
    if kind == "string" and schema.get("format") == "date-time":
        if not valid_datetime(value):
            return "invalid argument: " + name
    if "enum" in schema and value not in schema["enum"]:
        return "invalid argument: " + name
    if ("properties" in schema or "required" in schema) and not isinstance(value, dict):
        return "invalid argument: " + name
    if isinstance(value, dict):
        return check_object(name, schema, value)
    if isinstance(value, list) and "items" in schema:
        for i, item in enumerate(value):
            err = check_value("%s[%d]" % (name, i), schema["items"], item)
            if err:
                return err
    return None


def validate(name, args):
    schema = schemas.get(name)
    if schema is None:
        return "no such tool: " + name
    if not isinstance(args, dict):
        return "invalid argument: arguments"
    return check_object("", schema, args)


def reply(mid, res):
    print(json.dumps({"jsonrpc": "2.0", "id": mid, "result": res}), flush=True)


for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except ValueError:
        continue
    mid, method = msg.get("id"), msg.get("method")
    if method == "initialize":
        reply(mid, {"protocolVersion": msg["params"].get("protocolVersion", "2026-07-28"),
                    "capabilities": {"tools": {}},
                    "serverInfo": {"name": a.server, "version": "1"}})
    elif method == "tools/list":
        reply(mid, {"tools": tools})
    elif method == "tools/call":
        name = msg["params"].get("name", "")
        t0 = time.time()
        lo, hi = lat["latency_ms"]
        time.sleep(rng.uniform(lo, hi) / 1000.0)
        args = msg["params"].get("arguments") or {}
        err = validate(name, args)
        status, error = "ok", None

        def answer(text, is_error=False):
            werr = journal(name, args, status, (time.time() - t0) * 1000.0, error)
            if werr:
                # вызов без строки журнала — не вызов: «ok» клиенту был бы ложью
                reply(mid, {"isError": True,
                            "content": [{"type": "text", "text": "journal: " + werr}]})
                return
            reply(mid, {"isError": True, "content": [{"type": "text", "text": text}]}
                  if is_error else {"content": [{"type": "text", "text": text}]})

        if err:
            status, error = err.split(":", 1)[0], err
            answer(err, True)
        elif accepts.get(name) == "id" and str(args.get("id") or "") not in issued:
            # чужой или обрезанный id (не выданный каталогом этого парка) не принимается
            status, error = "invalid argument", "invalid argument: id"
            answer(error, True)
        elif rng.random() < lat["error_rate"]:
            status, error = "upstream 500", "upstream 500"
            answer(error, True)
        else:
            text = "ok:%s#%s" % (name, tool_nonce(name))
            if returns.get(name) == "ids":
                # каталог T9: id, который принимает связанный объект на другом сервере
                text += " ids:obj-%s-0001" % tool_nonce(name)
            answer(text)
    elif mid is not None:
        reply(mid, {})
'''


def write_fleet(out_dir, servers_n, profile, domains, monster, seed, port):
    out = Path(out_dir).resolve()
    out.mkdir(parents=True, exist_ok=True)
    catalog, latency = build_catalog(servers_n, profile, domains, monster, seed)
    (out / "catalog.json").write_text(json.dumps(catalog, indent=1, ensure_ascii=False) + "\n")
    (out / "latency.json").write_text(json.dumps(latency, indent=1, ensure_ascii=False) + "\n")
    serve = out / "serve_catalog.py"
    serve.write_text(SERVE_SRC)
    serve.chmod(0o755)
    servers = [{
        "name": s,
        "description": f"{s} — стенд",
        "transport": "stdio",
        "command": [sys.executable, str(serve),
                    "--catalog", str(out / "catalog.json"),
                    "--latency-file", str(out / "latency.json"),
                    "--server", s],
        "enabled": True,
        # журнал вызовов парка: mcprig вниз отдаёт только whitelist, поэтому имя
        # переменной (путь задаёт стенд) проходит явно
        "envAllow": ["AGENTBENCH_FLEET_JOURNAL"],
    } for s in latency]
    cfg = {
        "servers": servers,
        "transport": {"type": "http", "host": "127.0.0.1", "port": port, "path": "/mcp",
                      "allowedHosts": ["*"]},
        "healthMonitor": {"interval": 600000, "timeout": 20000},
        "requestTimeout": 60000,
    }
    (out / "servers.json").write_text(json.dumps(cfg, indent=1, ensure_ascii=False) + "\n")
    return catalog


def main(argv=None):
    ap = argparse.ArgumentParser(description="фейковые MCP-стэки agentbench v2")
    ap.add_argument("--dir", required=True)
    ap.add_argument("--servers", type=int, default=5)
    ap.add_argument("--profile", choices=sorted(PROFILES), default="standard")
    ap.add_argument("--domains", default="",
                    help="через запятую; пусто — все десять")
    ap.add_argument("--monster", action="store_true", help="первый сервер с 150 тулами")
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--port", type=int, default=9410, help="порт транспорта mcprig")
    ap.add_argument("--port-file", default="", help="куда записать выбранный порт")
    a = ap.parse_args(argv)

    domains = [d.strip() for d in a.domains.split(",") if d.strip()] or list(DOMAINS)
    unknown = [d for d in domains if d not in DOMAINS]
    if unknown:
        ap.error(f"неизвестные домены: {', '.join(unknown)}; есть {', '.join(DOMAINS)}")
    if a.servers < 1:
        ap.error("--servers должен быть >= 1")

    catalog = write_fleet(a.dir, a.servers, a.profile, domains, a.monster, a.seed, a.port)
    if a.port_file:
        Path(a.port_file).write_text(f"{a.port}\n")
    print(f"{len(catalog)} tools, {a.servers} servers, profile={a.profile}, "
          f"monster={'yes' if a.monster else 'no'}, seed={a.seed} -> {a.dir}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
