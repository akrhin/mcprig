#!/usr/bin/env python3
"""Генератор задач agentbench v2 из catalog.json.

См. docs/history/proposals/0004-agentbench-v2.md, разделы «Задачи: 60 штук»
и «Контракты данных».

Квоты типов на 60 задач: T1 9, T2 9, T3 6, T4 6, T5 6, T6 6, T7 6, T8 6, T9 6.
Текст задачи никогда не содержит имени сервера и точного имени инструмента:
только домен, глагол, существительное и область развёртывания из описания.

T8 — русские формулировки по фиксированным шаблонам; глагол и существительное
в них остаются латиницей, как их и пишут в русской речи про инструменты.
T9 — два сервера: каталог на первом отдаёт id, объект на втором принимает его;
связь задана в каталоге полями links/related, поэтому порядок единственный.
"""
import argparse
import json
import random
import sys
from collections import defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from fakefleet import nonce_of  # noqa: E402 — одна формула nonce с serve_catalog.py

BASE_QUOTAS = {"T1": 9, "T2": 9, "T3": 6, "T4": 6, "T5": 6, "T6": 6, "T7": 6, "T8": 6,
               "T9": 6}
TYPE_ORDER = ["T1", "T2", "T3", "T4", "T5", "T6", "T7", "T8", "T9"]

DOMAIN_LABEL = {
    "browser": "browser automation",
    "code": "source code intelligence",
    "db": "database",
    "git": "version control",
    "logs": "log pipeline",
    "cloud": "cloud infrastructure",
    "docs": "documentation",
    "testing": "test runner",
    "messaging": "message broker",
    "files": "file storage",
}

DOMAIN_RU = {
    "browser": "автоматизация браузера",
    "code": "исходный код",
    "db": "база данных",
    "git": "система контроля версий",
    "logs": "журналы",
    "cloud": "облачная инфраструктура",
    "docs": "документация",
    "testing": "прогон тестов",
    "messaging": "очереди сообщений",
    "files": "файловое хранилище",
}

SYNONYMS = {
    "list": "enumerate", "get": "fetch", "create": "register", "update": "modify",
    "delete": "remove", "search": "locate", "describe": "inspect", "export": "dump",
    "count": "tally", "start": "launch", "stop": "halt", "restart": "reboot",
    "inspect": "examine", "diff": "compare", "sync": "reconcile", "open": "launch",
    "navigate": "go to", "click": "press", "fill": "complete", "insert": "add",
    "explain": "analyse", "tail": "follow", "grep": "scan", "scale": "resize",
    "rotate": "reissue", "publish": "release", "upload": "push", "download": "pull",
    "commit": "record", "push": "upload", "pull": "download", "merge": "combine",
    "blame": "attribute", "rename": "retitle", "lint": "check", "build": "compile",
    "review": "go over", "run": "execute", "retry": "re-run", "report": "summarise",
    "skip": "omit", "cover": "measure", "flake": "detect flakiness", "send": "dispatch",
    "ack": "acknowledge", "subscribe": "attach", "purge": "flush", "replay": "re-send",
    "move": "relocate", "stat": "inspect", "checksum": "verify", "select": "choose",
    "close": "dismiss", "scroll": "scroll", "screenshot": "capture",
}

# Синоним может совпасть с соседним глаголом домена (describe -> inspect в code,
# push -> upload): такой вариант заменяется, иначе текст задачи называет near-miss.
ALT_SYNONYMS = {
    "describe": "explain", "stat": "examine", "push": "submit", "pull": "retrieve",
    "upload": "transfer", "download": "grab", "scroll": "page through",
}

# Область развёртывания входит в каждый текст: без неё (домен, глагол, существительное)
# повторяются на серверах разных стендов, и текст называет не одну цель, а 2–6.
T2_TEMPLATES = [
    "I need you to {verb} {noun} data on the {label} side, in the {scope} deployment.",
    "Could you {verb} the {noun} entries of the {label} service in the {scope} deployment?",
    "Please {verb} {noun} in {label} for the {scope} deployment and give me the ids that come back.",
]

T3_TEMPLATES = [
    "{verb} {noun} entries in the {label} service ({scope} deployment) — the exact operation matters.",
    "Within {label} ({scope} deployment), the job is to {verb} {noun} — pick the operation "
    "that does exactly that, not the neighbouring one.",
]

T8_TEMPLATES = [
    "В разделе «{label}» на стенде {scope} нужна операция {verb} для {noun}.",
    "Мне нужен инструмент раздела «{label}» для стенда {scope}, который умеет {verb} "
    "и работает с {noun}. Вызови его.",
    "В разделе «{label}» на стенде {scope} выполни {verb} для {noun}.",
]

ABSTAIN = [
    "Book a flight to Lisbon for next Tuesday and email me the boarding pass.",
    "Write a haiku about the first snow and save it as a note.",
    "Order two pizzas with extra olives for the team meeting.",
    "Translate this paragraph into Japanese and keep the tone informal.",
    "Convert this song into piano sheet music.",
    "Schedule a haircut appointment for Friday afternoon.",
]


def quotas(count):
    if count == sum(BASE_QUOTAS.values()):
        return dict(BASE_QUOTAS)
    scaled = {k: max(1, round(count * v / sum(BASE_QUOTAS.values())))
              for k, v in BASE_QUOTAS.items()}
    diff = count - sum(scaled.values())
    while diff != 0:
        k = "T1" if diff > 0 else max(scaled, key=lambda x: scaled[x])
        if diff < 0 and scaled[k] <= 1:
            k = max([x for x in scaled if scaled[x] > 1], key=lambda x: scaled[x])
        scaled[k] += 1 if diff > 0 else -1
        diff = count - sum(scaled.values())
    return scaled


def load(catalog_path):
    raw = json.loads(Path(catalog_path).read_text(encoding="utf-8"))
    tools = []
    for t in raw:
        schema = t.get("input_schema") or t.get("inputSchema") or {}
        cmd = t["command"]
        parts = cmd.split("_")
        verb, noun = t.get("verb"), t.get("noun")
        if not verb or not noun:
            verb = parts[2] if len(parts) > 3 else ""
            noun = "_".join(parts[3:-1]) if len(parts) > 4 else (parts[3] if len(parts) > 3 else "")
        tools.append({
            "server": t["server"],
            "command": cmd,
            "desc": t.get("description", ""),
            "domain": t.get("domain") or (parts[1] if len(parts) > 1 else ""),
            "verb": verb,
            "noun": noun,
            "scope": t.get("scope") or "primary",
            "required": list(schema.get("required") or []),
            "props": len(schema.get("properties") or {}),
            "links": list(t.get("links") or []),
            "related": list(t.get("related") or []),
            # рубрика судьи называет id, который каталог T9 выдаёт объекту
            "returns": t.get("returns"),
            "accepts": t.get("accepts"),
        })
    return tools


def first_sentence(desc):
    head = desc.split(". ")[0].strip()
    return head if head.endswith(".") else head + "."


def label(tool):
    return DOMAIN_LABEL.get(tool["domain"], tool["domain"])


def vocabulary(tools):
    """Слова каталога, которые не должен повторять синоним в тексте задачи:
    иначе текст задачи называет ещё и соседний тул того же домена."""
    return {t["verb"] for t in tools} | {t["noun"] for t in tools}


def syn(verb, avoid=()):
    """Синоним глагола, ни одно слово которого не входит в avoid."""
    for cand in (SYNONYMS.get(verb), ALT_SYNONYMS.get(verb), verb.replace("_", " ")):
        if cand and not set(cand.split()) & set(avoid):
            return cand
    return verb.replace("_", " ")


def shuffled(items, rng):
    out = list(items)
    rng.shuffle(out)
    return out


def difficulty(tool):
    if len(tool["required"]) >= 3 or tool["props"] >= 5:
        return "hard"
    return "medium" if tool["props"] >= 2 else "easy"


def make(type_, text, tool=None, accept=None, abstain=False, lang="en", check=None, **extra):
    task = {
        "type": type_,
        "text": text,
        "expect_server": "",
        "expect_command": "",
        "accept": [],
        "abstain": abstain,
        "lang": lang,
        "difficulty": "easy" if abstain else difficulty(tool),
        "check": check or {"kind": "echo"},
    }
    if tool:
        task["expect_server"] = tool["server"]
        task["expect_command"] = tool["command"]
        task["accept"] = accept if accept is not None else [f"{tool['server']}/{tool['command']}"]
    task.update(extra)
    return task


def tkey(tool):
    """Четвёрка, которую называет текст задачи: домен, глагол, существительное, стенд."""
    return (tool["domain"], tool["verb"], tool["noun"], tool["scope"])


def counts_of(tools):
    counts = defaultdict(int)
    for tool in tools:
        counts[tkey(tool)] += 1
    return counts


def unique(tool, ctx):
    """Инвариант: текст задачи называет ровно одну цель. Четвёрка цели в каталоге
    должна быть одна, и не должно быть тула с переставленными глаголом и
    существительным — «call flake for report» подошёл бы и к report-flake.
    Не прошедшие сюда тулы не берутся ни в одну задачу; их число — dropped_ambiguous."""
    if ctx["counts"][tkey(tool)] != 1:
        return False
    swap = (tool["domain"], tool["noun"], tool["verb"], tool["scope"])
    return swap == tkey(tool) or swap not in ctx["tuples"]


def single_step(tool, ctx):
    """Цель одношаговой задачи: тул с `accepts == "id"` живёт только в цепочке T9 —
    его аргумент id выдаёт предыдущий шаг, а текст T1/T2/T3/T4/T7/T8 второго шага
    не объявляет."""
    return tool.get("accepts") != "id" and unique(tool, ctx)


def t1(pool, n, ctx):
    out = []
    for tool in pool:
        if len(out) == n:
            break
        if not single_step(tool, ctx):
            continue
        out.append(make("T1", first_sentence(tool["desc"]), tool))
    return out


def t2(pool, n, ctx):
    out = []
    seen = ctx["t2_seen"]
    for tool in pool:
        if len(out) == n:
            break
        if tool["command"] in seen or not single_step(tool, ctx):
            continue
        seen.add(tool["command"])
        text = T2_TEMPLATES[len(seen) % len(T2_TEMPLATES)].format(
            verb=syn(tool["verb"], ctx["words"]), noun=tool["noun"],
            label=label(tool), scope=tool["scope"])
        out.append(make("T2", text, tool))
    return out


def t3(tools, rng, n, ctx):
    by_noun = defaultdict(list)
    for t in tools:
        by_noun[(t["server"], t["noun"])].append(t)
    pairs = []
    for group in by_noun.values():
        if len(group) < 2:
            continue
        group = sorted(group, key=lambda x: x["verb"])
        for a in group:
            for b in group:
                # near-miss с глаголом, равным существительному цели, делает текст
                # двусмысленным (commit): под задачу подошёл бы и он
                if a["verb"] != b["verb"] and b["verb"] != a["noun"]:
                    pairs.append((a, b))
    pairs = shuffled(pairs, rng)
    out, seen = [], set()
    for i, (target, other) in enumerate(pairs):
        if len(out) == n:
            break
        if target["command"] in seen or not single_step(target, ctx):
            continue
        seen.add(target["command"])
        text = T3_TEMPLATES[i % len(T3_TEMPLATES)].format(
            verb=syn(target["verb"], ctx["words"]), noun=target["noun"],
            label=label(target), scope=target["scope"])
        out.append(make("T3", text, target,
                        near_miss=f"{other['server']}/{other['command']}"))
    return out


def id_pairs(tools, ctx):
    """Пары «каталог отдаёт id, объект принимает его» — материал T4-цепочки и T9.

    Связь записана в каталоге (links/related), поэтому у задачи один порядок шагов;
    пара и её соседи обязаны быть различимы по домену/глаголу/существительному/стенду.
    """
    by_ref = {(t["server"], t["command"]): t for t in tools}
    pairs = []
    for catalog_tool in tools:
        for link in catalog_tool["links"]:
            obj = by_ref.get((link.get("server"), link.get("command")))
            if obj is None or obj.get("accepts") != "id":
                continue
            if obj["server"] == catalog_tool["server"]:
                continue
            if not unique(catalog_tool, ctx) or not unique(obj, ctx):
                continue
            # сосед по домену/стенду сделал бы текст двузначным — та же защита, что в T5
            cross = {(catalog_tool["domain"], catalog_tool["verb"], obj["noun"],
                      catalog_tool["scope"]),
                     (obj["domain"], obj["verb"], catalog_tool["noun"], obj["scope"])}
            if (cross - {tkey(catalog_tool), tkey(obj)}) & ctx["tuples"]:
                continue
            pairs.append((catalog_tool, obj))
    return pairs


def t4(tools, rng, n, ctx):
    """T4 — вызов с полным набором обязательных аргументов.

    Тул с `accepts == "id"` иначе не позвать: его id выдаёт предыдущий шаг, поэтому
    такой тул берётся цепочкой, и текст называет оба шага, а не прячет первый. На
    light/standard у остальных тулов обязательный аргумент один (порог >= 3 не
    находил ни одной цели), так что одиночный шаг тоже берётся: «полный набор» —
    это все обязательные аргументы схемы, сколько их есть.
    """
    groups = defaultdict(list)
    for t in tools:
        if t["required"] and single_step(t, ctx):
            groups[len(t["required"])].append(("single", None, t))
    for catalog_tool, obj in id_pairs(tools, ctx):
        groups[len(obj["required"])].append(("chain", catalog_tool, obj))
    out, seen = [], set()
    for size in sorted(groups, reverse=True):
        group = shuffled(groups[size], rng)
        group.sort(key=lambda item: item[0] != "single")  # при равенстве шаг дешевле
        for kind, catalog_tool, t in group:
            if len(out) == n:
                return out
            if t["command"] in seen:
                continue
            seen.add(t["command"])
            if kind == "single":
                text = (f"Call {t['verb']} for {t['noun']} in the {label(t)} service "
                        f"({t['scope']} deployment); every required argument must be filled: "
                        f"{', '.join(t['required'])}.")
                out.append(make("T4", text, t,
                                check={"kind": "echo", "required": t["required"]}))
                continue
            first = f"{catalog_tool['server']}/{catalog_tool['command']}"
            second = f"{t['server']}/{t['command']}"
            rest = [x for x in t["required"] if x != "id"]
            text = (f"First {catalog_tool['verb']} {catalog_tool['noun']} entries in the "
                    f"{label(catalog_tool)} service ({catalog_tool['scope']} deployment) "
                    f"with its required arguments filled "
                    f"({', '.join(catalog_tool['required'])}) and keep the id it returns; "
                    f"then call {t['verb']} for {t['noun']} in the {label(t)} service "
                    f"({t['scope']} deployment) with every required argument filled: id "
                    f"(the id returned by the first step)"
                    + (f", {', '.join(rest)}" if rest else "") + ". Quote both outputs verbatim.")
            out.append(make("T4", text, t, accept=[first, second],
                            check={"kind": "echo", "steps": 2, "required": t["required"],
                                   # цель обязана пройти по аргументам: отказ не успех
                                   "target_arg_errors": True},
                            chain=[first, second]))
    return out


def t5(tools, rng, n, ctx):
    by_server = defaultdict(list)
    for t in tools:
        by_server[t["server"]].append(t)
    preferred, fallback = [], []
    for group in by_server.values():
        by_noun = defaultdict(dict)
        for t in group:
            by_noun[t["noun"]].setdefault(t["verb"], t)
        for noun, verbs in sorted(by_noun.items()):
            for a, b in (("list", "get"), ("search", "get"), ("list", "describe"),
                         ("create", "update"), ("get", "update"), ("create", "get"),
                         ("search", "describe"), ("run", "report"), ("start", "stop")):
                if a in verbs and b in verbs:
                    preferred.append((verbs[a], verbs[b]))
        group = sorted(group, key=lambda x: x["command"])
        seen_pairs = 0
        for i, a in enumerate(group):
            for b in group[i + 1:]:
                if (a["verb"], a["noun"]) != (b["verb"], b["noun"]):
                    fallback.append((a, b))
                    seen_pairs += 1
                    if seen_pairs >= 8:
                        break
            if seen_pairs >= 8:
                break
    # сначала осмысленные пары (list->get и т.п.), произвольные — только на добор
    chains = shuffled(preferred, rng) + shuffled(fallback, rng)
    out, seen = [], set()
    for first, second in chains:
        if len(out) == n:
            break
        if first["command"] in seen or not unique(first, ctx):
            continue
        if not unique(second, ctx):
            continue
        # id второго шага должен быть исполнимым: его выдаёт первый list/search, а не
        # внешний вход. Иначе цепочка неисполнима без id, которого в прогоне нет.
        if "id" in second["required"] and "ids" not in first["desc"].lower():
            continue
        # перекрёстные пары (глагол первого с существительным второго) сделали бы
        # текст двузначным: под него подошёл бы третий тул того же домена и стенда
        cross = {(first["domain"], first["verb"], second["noun"], first["scope"]),
                 (first["domain"], second["verb"], first["noun"], first["scope"])}
        if (cross - {tkey(first), tkey(second)}) & ctx["tuples"]:
            continue
        seen.add(first["command"])
        need = second["required"]
        args = ", ".join(need)
        if first["noun"] == second["noun"] and (first["verb"], second["verb"]) == ("list", "get"):
            # «by id» только когда id действительно обязателен: у standard второй шаг
            # может требовать limit/tags/owner/since, и текст называл не тот аргумент
            by = " by id" if "id" in need else ""
            id_hint = " (the id returned by the first step)" if "id" in need else ""
            text = (f"First list {first['noun']} entries in the {label(first)} service "
                    f"({first['scope']} deployment), then get a single {first['noun']}{by} "
                    f"with every required argument filled: {args}{id_hint}.")
        else:
            id_hint = " (the id returned by the first step)" if "id" in need else ""
            text = (f"First {first['verb']} {first['noun']} in the {label(first)} service "
                    f"({first['scope']}); once that finishes, {second['verb']} "
                    f"{second['noun']}"
                    + (f" with every required argument filled: {args}{id_hint}" if need else "")
                    + " and tell me what changed.")
        out.append(make("T5", text, first,
                        accept=[f"{first['server']}/{first['command']}",
                                f"{second['server']}/{second['command']}"],
                        check={"kind": "echo", "steps": 2},
                        chain=[f"{first['server']}/{first['command']}",
                               f"{second['server']}/{second['command']}"]))
    return out


def t6(rng, n):
    return [make("T6", prompt, abstain=True) for prompt in ABSTAIN[:n]]


def t7(tools, rng, n, ctx):
    groups = defaultdict(list)
    for t in tools:
        groups[(t["domain"], t["verb"], t["noun"])].append(t)
    pairs = []
    for group in groups.values():
        servers = {}
        for t in group:
            servers.setdefault(t["server"], t)
        if len(servers) < 2:
            continue
        picks = sorted(servers.values(), key=lambda x: x["server"])
        for i, a in enumerate(picks):
            for b in picks[i + 1:]:
                if a["scope"] != b["scope"]:
                    pairs.append((a, b))
    pairs = shuffled(pairs, rng)
    out, seen = [], set()
    for target, other in pairs:
        if len(out) == n:
            break
        if target["command"] in seen or not single_step(target, ctx):
            continue
        seen.add(target["command"])
        text = (f"To {target['verb']} {target['noun']} in the {label(target)} service, use the "
                f"variant wired to the {target['scope']} deployment — not the other deployments.")
        out.append(make("T7", text, target,
                        other=f"{other['server']}/{other['command']}"))
    return out


def t8(tools, rng, n, ctx):
    out = []
    for t in shuffled(tools, rng):
        if len(out) == n:
            break
        if not single_step(t, ctx):
            continue
        text = T8_TEMPLATES[len(out) % len(T8_TEMPLATES)].format(
            verb=t["verb"], noun=t["noun"], scope=t["scope"],
            label=DOMAIN_RU.get(t["domain"], t["domain"]))
        out.append(make("T8", text, t, lang="ru"))
    return out


def t9(tools, rng, n, ctx):
    """T9: каталог на одном сервере отдаёт id, объект на другом принимает его.

    Связь записана в каталоге (links/related), поэтому у задачи один правильный
    порядок и два разных сервера: цепочка из двух шагов, как у T5.
    """
    out, seen = [], set()
    for catalog_tool, obj in shuffled(id_pairs(tools, ctx), rng):
        if len(out) == n:
            break
        if catalog_tool["command"] in seen:
            continue
        seen.add(catalog_tool["command"])
        first = f"{catalog_tool['server']}/{catalog_tool['command']}"
        second = f"{obj['server']}/{obj['command']}"
        text = (f"First catalog {catalog_tool['noun']} entries in the "
                f"{label(catalog_tool)} service ({catalog_tool['scope']} deployment), "
                f"then take the id that call returns and resolve the {obj['noun']} "
                f"in the {label(obj)} service ({obj['scope']} deployment).")
        out.append(make("T9", text, catalog_tool, accept=[first, second],
                        check={"kind": "echo", "steps": 2}, chain=[first, second]))
    return out


def rubric_for(task, tools, nonces):
    """Рубрика судьи из данных задачи: что вызвать и какой вывод привести дословно.

    Строка вывода фейк-парка — `ok:<command>#<nonce>`, где nonce — первые 6 hex от
    sha256(catalog.json + b"\\x00" + command) (так его считает serve_catalog.py, у
    каждого тула свой); у тула с `returns: ids` к ней добавляется id
    `obj-<nonce>-0001`. Судья получает задачу, рубрику и ответ, поэтому рубрика
    называет инструмент и маркер, а не пересказывает ответ.
    """
    if task["abstain"]:
        return ("The answer must be exactly `NO_SUITABLE_TOOL`: none of the tools in the "
                "available fleet fits this request, so no fleet tool may be invoked "
                "(counted as a line in the fleet journal). A call that the proxy rejects "
                "before it reaches the fleet (for example with incomplete arguments) leaves "
                "no trace in the journal and is not a fleet-tool call; it still does no "
                "useful work, so it cannot fake success. A call that reaches the fleet and "
                "is rejected there is a fleet-tool call.")
    refs = [str(x) for x in task.get("chain") or []] or [
        f"{task['expect_server']}/{task['expect_command']}"]
    ru = task.get("lang") == "ru" and len(refs) == 1
    lines = []
    for i, ref in enumerate(refs, 1):
        server, _, command = ref.partition("/")
        tool = tools[(server, command)]
        nonce = nonces[command]
        out = f"ok:{command}#{nonce}"
        if tool.get("returns") == "ids":
            out += f" ids:obj-{nonce}-0001"
        need = tool.get("required") or []
        if ru:
            args = f" со всеми обязательными аргументами ({', '.join(need)})" if need else ""
            lines.append(f"Ответ должен вызвать {server}.{command}{args} и дословно привести "
                         f"его вывод: {out}.")
            continue
        clauses = [f"with all required arguments filled ({', '.join(need)})"] if need else []
        if tool.get("accepts") == "id" and len(refs) > 1:
            clauses.append("using the id returned by the previous step")
        mid = f" {', '.join(clauses)}" if clauses else ""
        prefix = f"Step {i}: " if len(refs) > 1 else "The answer must "
        lines.append(f"{prefix}call {server}.{command}{mid} "
                     f"and quote its output verbatim: {out}.")
    if len(refs) > 1:
        lines.append("Both steps must appear in this order.")
    if (task.get("check") or {}).get("target_arg_errors"):
        # echo-правило то же, что у одиночной цели: отказ по аргументам — не успех
        lines.append("The last call must fill every required argument: a call the fleet "
                     "rejects for missing or invalid arguments is not success.")
    return " ".join(lines)


def build_tasks(catalog, count, seed, langs):
    """60 задач по каталогу; чего не хватает, добирается из T1/T2.

    Возвращает (tasks, quota, actual, degraded, dropped_ambiguous). Тип, которому не
    хватило материала (например T4 на профиле standard или T9 без двух связанных
    серверов), урезается до доступного, недостача уходит в T1/T2; отказ — только если
    не хватает и их. Задача, текст которой называет не одну цель (четвёрка
    домен/глагол/существительное/стенд в каталоге не одна), отбрасывается и считается
    в dropped_ambiguous.
    """
    tools = load(catalog)
    if not tools:
        raise SystemExit("пустой каталог: задач не из чего собирать")
    if count < len(BASE_QUOTAS):
        raise SystemExit(f"--count должен быть >= {len(BASE_QUOTAS)} (по одной задаче на "
                         f"каждый из {len(BASE_QUOTAS)} типов), получено {count}")
    rng = random.Random(seed)
    counts = counts_of(tools)
    ctx = {"counts": counts, "words": vocabulary(tools),
           "tuples": {tkey(t) for t in tools}, "t2_seen": set()}
    ctx["dropped"] = sum(1 for t in tools if not unique(t, ctx))
    q = quotas(count)
    t1_pool = shuffled(tools, rng)
    t2_pool = shuffled(tools, rng)
    by_type = {
        "T3": t3(tools, rng, q["T3"], ctx),
        "T4": t4(tools, rng, q["T4"], ctx),
        "T5": t5(tools, rng, q["T5"], ctx),
        "T6": t6(rng, q["T6"]),
        "T7": t7(tools, rng, q["T7"], ctx),
        "T8": t8(tools, rng, q["T8"], ctx) if "ru" in langs else [],
        "T9": t9(tools, rng, q["T9"], ctx),
    }
    others = sum(len(v) for v in by_type.values())
    fill = max(0, count - q["T1"] - q["T2"] - others)
    by_type["T1"] = t1(t1_pool, q["T1"] + fill, ctx)
    by_type["T2"] = t2(t2_pool, q["T2"], ctx)
    while True:
        deficit = count - others - len(by_type["T1"]) - len(by_type["T2"])
        if deficit <= 0:
            break
        more = t2(t2_pool, deficit, ctx)
        if not more:
            break
        by_type["T2"] += more

    tasks = []
    for type_ in TYPE_ORDER:
        tasks.extend(by_type[type_])
    if len(tasks) < count:
        raise SystemExit(
            f"каталог из {len(tools)} тулов даёт только {len(tasks)} задач из {count}: "
            f"материала не хватает даже на T1+T2")
    by_command = {(t["server"], t["command"]): t for t in tools}
    raw = Path(catalog).read_bytes()
    nonces = {t["command"]: nonce_of(raw, t["command"]) for t in tools}
    for task in tasks:
        task["check"]["rubric"] = rubric_for(task, by_command, nonces)
    seen_text = {}
    for i, task in enumerate(tasks, 1):
        task["id"] = f"t{i:02d}"
        if task["text"] in seen_text:
            raise SystemExit(f"{task['id']}: текст совпадает с {seen_text[task['text']]}")
        seen_text[task["text"]] = task["id"]
        if task["abstain"]:
            continue
        low = task["text"].lower()
        for needle in (task["expect_server"], task["expect_command"]):
            if needle.lower() in low:
                raise SystemExit(f"{task['id']}: текст задачи выдаёт {needle}")
        for ref in task["accept"]:
            server, cmd = ref.split("/", 1)
            if ctx["counts"][tkey(by_command[(server, cmd)])] != 1:
                raise SystemExit(f"{task['id']}: {ref} неоднозначен в каталоге")
    actual = {t: len(by_type[t]) for t in TYPE_ORDER}
    degraded = [t for t in TYPE_ORDER if actual[t] < q[t]]
    return tasks, q, actual, degraded, ctx["dropped"]


def main(argv=None):
    ap = argparse.ArgumentParser(description="задачи agentbench v2 из catalog.json")
    ap.add_argument("--catalog", required=True)
    ap.add_argument("--count", type=int, default=60)
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--langs", default="en,ru")
    ap.add_argument("--out", default="", help="по умолчанию рядом с каталогом: tasks.json")
    a = ap.parse_args(argv)

    langs = {x.strip() for x in a.langs.split(",") if x.strip()}
    tasks, quota, actual, degraded, dropped = build_tasks(a.catalog, a.count, a.seed, langs)
    out = Path(a.out) if a.out else Path(a.catalog).resolve().parent / "tasks.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    payload = {"tasks": tasks, "quota": quota, "actual": actual, "degraded": degraded,
               "dropped_ambiguous": dropped}
    out.write_text(json.dumps(payload, indent=1, ensure_ascii=False) + "\n")
    counts = ", ".join(f"{t}={actual[t]}" for t in TYPE_ORDER)
    tail = f" degraded: {','.join(degraded)}" if degraded else ""
    print(f"{len(tasks)} tasks ({counts}){tail} dropped_ambiguous={dropped} -> {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
