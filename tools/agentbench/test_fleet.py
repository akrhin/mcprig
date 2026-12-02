#!/usr/bin/env python3
"""Тесты генераторов agentbench v2 (stdlib unittest).

Запуск из корня репозитория:
    python3 -m unittest tools/agentbench/test_fleet.py -v
"""
import json
import os
import re
import subprocess
import sys
import tempfile
import types
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
PY = sys.executable
QUOTAS = {"T1": 9, "T2": 9, "T3": 6, "T4": 6, "T5": 6, "T6": 6, "T7": 6,
          "T8": 6, "T9": 6}
sys.path.insert(0, str(HERE))
import bench  # noqa: E402  — мост load_tasks/unwrap_tasks
import fakefleet  # noqa: E402  — связка доменов T9
import tasks_v2  # noqa: E402  — те же функции синонимов, что у генератора


def run(script, *args, hashseed="0"):
    env = dict(os.environ, PYTHONHASHSEED=hashseed)
    return subprocess.run([PY, str(HERE / script), *args], check=True,
                          capture_output=True, text=True, env=env)


def run_fail(script, *args):
    env = dict(os.environ, PYTHONHASHSEED="0")
    return subprocess.run([PY, str(HERE / script), *args],
                          capture_output=True, text=True, env=env)


def fleet(tmp, servers, profile, seed, monster=False, suffix="", hashseed="0"):
    d = Path(tmp) / f"f{servers}-{profile}-{seed}-{int(monster)}{suffix}"
    args = ["--dir", str(d), "--servers", str(servers), "--profile", profile,
            "--seed", str(seed), "--port-file", str(d / "port.txt")]
    if monster:
        args.append("--monster")
    run("fakefleet.py", *args, hashseed=hashseed)
    return d


def tasks_of(d, count=60, seed=7, lang="en,ru", hashseed="0"):
    run("tasks_v2.py", "--catalog", str(d / "catalog.json"), "--count", str(count),
        "--seed", str(seed), "--langs", lang, hashseed=hashseed)
    return json.loads((d / "tasks.json").read_text(encoding="utf-8"))


def serve_call(d, server, name, arguments, timeout=120):
    """Один tools/call в сгенерированный serve_catalog.py; -> (isError, текст)."""
    messages = [
        {"jsonrpc": "2.0", "id": 1, "method": "initialize",
         "params": {"protocolVersion": "2026-07-28"}},
        {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
         "params": {"name": name, "arguments": arguments}},
    ]
    proc = subprocess.run(
        [PY, str(d / "serve_catalog.py"),
         "--catalog", str(d / "catalog.json"),
         "--latency-file", str(d / "latency.json"),
         "--server", server],
        input="\n".join(json.dumps(m) for m in messages) + "\n",
        capture_output=True, text=True, timeout=timeout, check=True)
    replies = [json.loads(line) for line in proc.stdout.splitlines() if line.strip()]
    result = replies[-1]["result"]
    return result.get("isError", False), result["content"][0]["text"]


def candidates(task, catalog):
    """Тулы, согласованные с текстом: метка домена и стенд названы, а глагол (то
    слово, которое генератор ставит в текст: для T2/T3 — проверенный синоним,
    иначе сырой глагол) стоит рядом со своим существительным. Ровно это множество
    обязано совпасть с accept.

    Метка домена и «the <стенд> deployment» из текста вырезаются: это роль домена и
    стенда, а слово внутри них («message broker», стенд archive) — не объект операции."""
    text = task["text"]
    labels = tasks_v2.DOMAIN_RU if task["lang"] == "ru" else tasks_v2.DOMAIN_LABEL
    all_verbs = tasks_v2.vocabulary(catalog)
    out = []
    for t in catalog:
        name = labels.get(t["domain"], t["domain"])
        if not re.search(rf"\b{re.escape(name)}\b", text, re.I):
            continue
        # стенд ищем только в его обозначении — «(the) <стенд> deployment», «(<стенд>)»
        # (форма T5) или «стенд(е) <стенд>»: иначе существительное «archive» совпадает
        # с именем стенда archive
        if not re.search(rf"(?:the\s+)?\b{re.escape(t['scope'])}\s+deployment"
                         rf"|\({re.escape(t['scope'])}\b"
                         rf"|стенд[а-я]*\s+{re.escape(t['scope'])}\b", text, re.I):
            continue
        body = re.sub(rf"(?:the\s+)?{re.escape(name)}\b", " ", text, flags=re.I)
        body = re.sub(rf"(?:the\s+)?{re.escape(t['scope'])}\s+deployment", " ", body, flags=re.I)
        body = re.sub(rf"стенд[а-я]*\s+{re.escape(t['scope'])}", " ", body, flags=re.I)
        word = tasks_v2.syn(t["verb"], all_verbs) if task["type"] in ("T2", "T3") else t["verb"]
        near = (rf"(?:\b{re.escape(word)}\b[^.\n]{{0,30}}?\b{re.escape(t['noun'])}\b"
                rf"|\b{re.escape(t['noun'])}\b[^.\n]{{0,30}}?\b{re.escape(word)}\b)")
        if not re.search(near, body, re.I):
            continue
        out.append(t)
    return out


class FleetTest(unittest.TestCase):
    fleets = {}

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.heavy = fleet(cls.tmp.name, 50, "heavy", 7, monster=True)
        cls.fleets[(50, "heavy", 7, True)] = cls.heavy
        cls.catalog = json.loads((cls.heavy / "catalog.json").read_text(encoding="utf-8"))
        cls.payload = tasks_of(cls.heavy)
        cls.tasks = cls.payload["tasks"]

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()
        cls.fleets.clear()

    @classmethod
    def fleet_for(cls, servers, profile, seed=7, monster=False):
        key = (servers, profile, seed, monster)
        if key not in cls.fleets:
            cls.fleets[key] = fleet(cls.tmp.name, servers, profile, seed, monster,
                                    suffix=f"-c{len(cls.fleets)}")
        return cls.fleets[key]

    def test_determinism(self):
        a = fleet(self.tmp.name, 5, "heavy", 11, suffix="-a", hashseed="0")
        b = fleet(self.tmp.name, 5, "heavy", 11, suffix="-b", hashseed="1")
        self.assertEqual(
            (a / "catalog.json").read_bytes(), (b / "catalog.json").read_bytes(),
            "тот же seed — другой catalog.json (проверь hash()/set в генерации)")
        tasks_of(a, seed=3, hashseed="0")
        tasks_of(b, seed=3, hashseed="1")
        self.assertEqual(
            (a / "tasks.json").read_bytes(), (b / "tasks.json").read_bytes(),
            "тот же seed — другой tasks.json")
        c = fleet(self.tmp.name, 5, "heavy", 12, suffix="-c")
        self.assertNotEqual((a / "catalog.json").read_bytes(),
                            (c / "catalog.json").read_bytes(), "разный seed — тот же парк")
        tasks_of(c, seed=3)
        self.assertNotEqual((a / "tasks.json").read_bytes(),
                            (c / "tasks.json").read_bytes(), "разный seed — те же задачи")

    def test_fleet_shape(self):
        self.assertEqual(len({t["server"] for t in self.catalog}), 50)
        self.assertEqual(sum(1 for t in self.catalog if t["server"] == "svc01"), 150,
                         "первый сервер должен быть монстром на 150 тулов")
        self.assertGreater(len(self.catalog), 1000)

    def test_heavy_schemas(self):
        for t in self.catalog:
            props = t["input_schema"]["properties"]
            self.assertGreaterEqual(len(props), 4, f"{t['command']}: {len(props)} параметров")
            self.assertLessEqual(len(props), 10, f"{t['command']}: {len(props)} параметров")
            self.assertLessEqual(len(t["description"]), 800, t["command"])
            self.assertGreaterEqual(len(t["description"]), 300, t["command"])

    def test_no_duplicate_descriptions(self):
        for d in (self.fleet_for(5, "heavy", 7), self.heavy):
            cat = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            descs = {}
            pairs = {}
            for t in cat:
                descs.setdefault(t["server"], []).append(t["description"])
                pairs.setdefault(t["server"], []).append((t["verb"], t["noun"]))
            for srv, items in descs.items():
                self.assertEqual(len(items), len(set(items)), f"{srv}: повтор описания")
            if d != self.heavy:  # монстр на 150 тулов неизбежно переиспользует пары
                for srv, items in pairs.items():
                    self.assertEqual(len(items), len(set(items)),
                                     f"{srv}: повтор (verb, noun) внутри сервера")
            # T1 собирается из первого предложения: оно тоже обязано быть уникальным
            firsts = [t["description"].split(". ")[0] for t in cat]
            self.assertEqual(len(firsts), len(set(firsts)), f"{d.name}: повтор первого предложения")

    def test_task_quotas(self):
        self.assertEqual(len(self.tasks), 60)
        got = {}
        for t in self.tasks:
            got[t["type"]] = got.get(t["type"], 0) + 1
        self.assertEqual(got, QUOTAS)
        self.assertEqual(len({t["id"] for t in self.tasks}), 60)
        self.assertEqual(self.payload["quota"], QUOTAS)
        self.assertEqual(self.payload["actual"], QUOTAS)
        self.assertEqual(self.payload["degraded"], [])

    def test_tasks_unambiguous(self):
        """Текст каждой задачи называет ровно один тул, и тексты не повторяются."""
        cases = [(s, p, seed, False)
                 for s in (10, 30, 50)
                 for p in ("light", "standard")
                 for seed in (7, 11, 20261119, 12345)]
        cases += [(50, "heavy", 7, True), (50, "heavy", 4, True),
                  (5, "light", 7, True), (10, "standard", 4, True),
                  (30, "heavy", 20261119, False)]  # существительное «archive» = имя стенда
        for servers, profile, seed, monster in cases:
            d = self.fleet_for(servers, profile, seed, monster)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            payload = tasks_of(d, seed=seed)
            where = f"{profile}/{servers}/seed{seed}/m{int(monster)}"
            self.assertEqual(len(payload["tasks"]), 60, where)
            texts = set()
            for task in payload["tasks"]:
                self.assertNotIn(task["text"], texts, f"{where} {task['id']}: дубль текста")
                texts.add(task["text"])
                if task["abstain"]:
                    continue
                got = sorted(f"{t['server']}/{t['command']}"
                             for t in candidates(task, catalog))
                self.assertEqual(got, sorted(task["accept"]),
                                 f"{where} {task['id']}: текст задаёт {len(got)} тулов")

    def test_t4_id_target_is_declared_chain(self):
        """T4: цель с `accepts == "id"` берётся только цепочкой, и текст называет id.

        `resolve`-тул стандартного профиля требует `id` плюс свой аргумент, поэтому
        на standard/30 T4 — это цепочки; одиночной id-целью он быть не может.
        """
        d = self.fleet_for(30, "standard", 20261119)
        catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
        by_ref = {(t["server"], t["command"]): t for t in catalog}
        payload = tasks_of(d, seed=20261119)
        t4 = [t for t in payload["tasks"] if t["type"] == "T4"]
        self.assertEqual(len(t4), QUOTAS["T4"])
        self.assertTrue(any(task.get("chain") for task in t4), "T4 не проверил id-цель")
        for task in t4:
            target = by_ref[(task["expect_server"], task["expect_command"])]
            if target.get("accepts") != "id":
                self.assertNotIn("chain", task, f"{task['id']}: лишняя цепочка")
                continue
            self.assertEqual(task["chain"][-1],
                             f"{target['server']}/{target['command']}", task["id"])
            self.assertEqual(task["accept"], task["chain"], task["id"])
            cat_ref = task["chain"][0]
            cat = by_ref[tuple(cat_ref.split("/", 1))]
            self.assertEqual(cat.get("returns"), "ids", task["id"])
            self.assertTrue(task["check"].get("target_arg_errors"), task["id"])
            # id объявлен в тексте: назван первый шаг и происхождение id
            self.assertIn("id", task["text"], task["id"])
            self.assertIn(f"({cat['scope']} deployment)", task["text"], task["id"])
            self.assertIn(f"{cat['verb']} {cat['noun']}", task["text"], task["id"])

    def test_t4_never_single_steps_an_id_target(self):
        """Seeds 22/69 на heavy/50 раньше давали `svc30_files_resolve_file_52` и
        `svc15_logs_resolve_window_32` одиночной целью — id было взять неоткуда."""
        d = self.fleet_for(50, "heavy", 7)
        catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
        id_tools = {f"{t['server']}/{t['command']}" for t in catalog
                    if t.get("accepts") == "id"}
        for task_seed in (22, 69):
            payload = tasks_of(d, seed=task_seed)
            where = f"heavy/50/task-seed{task_seed}"
            self.assertEqual(len(payload["tasks"]), 60, where)
            for task in payload["tasks"]:
                if task["type"] != "T4" or task.get("chain"):
                    continue
                self.assertNotIn(f"{task['expect_server']}/{task['expect_command']}",
                                 id_tools, f"{where} {task['id']}: id-цель без цепочки")

    def test_judge_rubric_in_every_task(self):
        """--verify judge: рубрика есть у каждой задачи и называет цель дословно."""
        cases = [(s, p, seed, False)
                 for s in (10, 30, 50)
                 for p in ("light", "standard")
                 for seed in (7, 11)]
        cases.append((30, "standard", 20261119, False))
        for servers, profile, seed, monster in cases:
            d = self.fleet_for(servers, profile, seed, monster)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            by_command = {t["command"]: t for t in catalog}
            payload = tasks_of(d, seed=seed)
            where = f"{profile}/{servers}/seed{seed}"
            for task in payload["tasks"]:
                rubric = task["check"].get("rubric") or ""
                self.assertTrue(rubric.strip(), f"{where} {task['id']}: пустая рубрика")
                self.assertTrue(bench.verify_capable("judge", task["check"]),
                                f"{where} {task['id']}: judge не может проверить")
                if task["abstain"]:
                    self.assertIn("NO_SUITABLE_TOOL", rubric, task["id"])
                    continue
                refs = task.get("chain") or [
                    f"{task['expect_server']}/{task['expect_command']}"]
                for ref in refs:
                    server, _, command = ref.partition("/")
                    self.assertIn(f"{server}.{command}", rubric,
                                  f"{where} {task['id']}: рубрика не называет {ref}")
                    # маркер вывода — то, что судья обязан найти в ответе дословно
                    self.assertIn(f"ok:{command}#", rubric,
                                  f"{where} {task['id']}: рубрика без ok:{command}#")
                    if by_command[command].get("returns") == "ids":
                        self.assertIn("ids:obj-", rubric,
                                      f"{where} {task['id']}: рубрика без выданного id")

    def test_t5_chain(self):
        t5 = [t for t in self.tasks if t["type"] == "T5"]
        self.assertEqual(len(t5), 6)
        for task in t5:
            self.assertEqual(len(task["chain"]), 2, task["id"])
            self.assertEqual(task["check"]["steps"], 2, task["id"])
            self.assertEqual(task["accept"], task["chain"], task["id"])

    def test_t5_text_names_second_step_arguments(self):
        """Текст называет фактические обязательные аргументы второго шага.

        «by id» допустимо только когда id обязателен, а цепочка исполнимы без
        внешнего id: если id нужен, его выдаёт первый шаг (list/search).
        """
        by_command = {t["command"]: t for t in self.catalog}
        for task in self.tasks:
            if task["type"] != "T5":
                continue
            first = by_command[task["chain"][0].partition("/")[2]]
            second = by_command[task["chain"][1].partition("/")[2]]
            need = second["input_schema"]["required"]
            if "id" not in need:
                self.assertNotIn("by id", task["text"], task["id"])
            else:
                self.assertIn("first step", task["text"], task["id"])
                self.assertIn("ids", first["description"].lower(), task["id"])
            for arg in need:
                self.assertIn(arg, task["text"], task["id"])

    def serve_with_retry(self, server, name, arguments, fleet_dir=None, tries=5):
        """serve_catalog.py внедряет 500 с вероятностью на домен: повторяем стенд."""
        d = fleet_dir or self.heavy
        err, text = False, ""
        for _ in range(tries):
            err, text = serve_call(d, server, name, arguments)
            if text != "upstream 500":
                return err, text
        return err, text

    def test_t9_cross_server(self):
        """T9: цепочка через два разных сервера, каталог отдаёт id, объект его принимает."""
        t9 = [t for t in self.tasks if t["type"] == "T9"]
        self.assertEqual(len(t9), 6)
        by_ref = {(t["server"], t["command"]): t for t in self.catalog}
        args = {"id": "abc", "mode": "preview", "since": "2026-01-01T00:00:00Z"}
        for task in t9:
            self.assertEqual(task["check"]["kind"], "echo", task["id"])
            self.assertEqual(task["check"]["steps"], 2, task["id"])
            self.assertEqual(task["accept"], task["chain"], task["id"])
            self.assertEqual(len(task["chain"]), 2, task["id"])
            (sa, ca), (sb, cb) = (tuple(ref.split("/", 1)) for ref in task["chain"])
            self.assertNotEqual(sa, sb, f"{task['id']}: оба шага на одном сервере")
            cat, obj = by_ref[(sa, ca)], by_ref[(sb, cb)]
            self.assertEqual(cat.get("returns"), "ids", task["id"])
            self.assertEqual(obj.get("accepts"), "id", task["id"])
            self.assertEqual(
                [f"{x['server']}/{x['command']}" for x in cat["links"]],
                [task["chain"][1]], f"{task['id']}: links каталога")
            self.assertEqual(
                [f"{x['server']}/{x['command']}" for x in obj["related"]],
                [task["chain"][0]], f"{task['id']}: related объекта")
            self.assertIn((cat["domain"], obj["domain"]), fakefleet.RELATED_DOMAINS,
                          f"{task['id']}: домены не связаны")
            # различимость: роль не повторяется на соседнем сервере того же домена и стенда
            for mine in (cat, obj):
                twins = [t for t in self.catalog
                         if (t["verb"], t["noun"], t["scope"])
                         == (mine["verb"], mine["noun"], mine["scope"])
                         and t["server"] != mine["server"]]
                self.assertFalse(twins, f"{task['id']}: {mine['command']} неразличим")
            err, text = self.serve_with_retry(sa, ca, args)
            self.assertNotIn("invalid argument", text, task["id"])
            if err:
                continue  # стенд внедрил 500 на всех попытках — аргументы не проверены
            self.assertIn("ids:", text, f"{task['id']}: каталог не отдал id: {text}")
            link_id = text.split("ids:", 1)[1].strip()
            # чужой id объект не принимает: иначе T9 ничего не проверяет
            bad_err, bad_text = self.serve_with_retry(sb, cb, dict(args, id="obj-deadbeef-0001"))
            if not bad_err:
                self.assertIn("invalid argument: id", bad_text, task["id"])
            self.assertNotIn("ok:", bad_text, task["id"])
            # обрезанный или подделанный хвост — тоже не выданный id
            stem = link_id.rsplit("-", 1)[0]
            for bad in (link_id[:-1], link_id[:-2], stem + "-beef", stem):
                bad_err, bad_text = self.serve_with_retry(sb, cb, dict(args, id=bad))
                if bad_err:
                    continue  # стенд внедрил 500 на всех попытках
                self.assertIn("invalid argument: id", bad_text,
                              f"{task['id']}: принят id {bad}")
                self.assertNotIn("ok:", bad_text, f"{task['id']}: id {bad}")
            err, text = self.serve_with_retry(sb, cb, dict(args, id=link_id))
            self.assertFalse(err, f"{task['id']}: объект не принял id {link_id}: {text}")
            self.assertTrue(text.startswith(f"ok:{cb}#"), text)

    def test_t9_exists_at_five_servers(self):
        """Пара browser->code есть уже на пяти: T9 проверяется и на light/5."""
        five = tasks_of(self.fleet_for(5, "light", 7), seed=7)
        self.assertGreaterEqual(five["actual"]["T9"], 1, "light/5 обязан иметь пару T9")
        self.assertEqual(sum(five["actual"].values()), 60)
        self.assertEqual(len(five["tasks"]), 60)
        ten = tasks_of(self.fleet_for(10, "light", 7), seed=7)
        self.assertIn("T9", ten["degraded"])
        self.assertGreaterEqual(ten["actual"]["T9"], 2, "light 10: пары связанных доменов")
        self.assertEqual(len(ten["tasks"]), 60)

    def test_t3_synonym_avoids_near_miss(self):
        cases = [(s, p, seed, False)
                 for s in (10, 30, 50)
                 for p in ("light", "standard")
                 for seed in (7, 11, 20261119, 12345)]
        for servers, profile, seed, monster in cases:
            d = self.fleet_for(servers, profile, seed, monster)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            by_command = {t["command"]: t for t in catalog}
            payload = tasks_of(d, seed=seed)
            where = f"{profile}/{servers}/seed{seed}"
            t3 = [t for t in payload["tasks"] if t["type"] == "T3"]
            for task in t3:
                other = task["near_miss"].split("/", 1)[1]
                other_verb = other.split("_")[2]
                target_verb = task["expect_command"].split("_")[2]
                self.assertNotEqual(tasks_v2.syn(target_verb, {other_verb}), other_verb,
                                    f"{where} {task['id']}")
                # near-miss с глаголом цели-существительного (commit) делает текст двузначным
                self.assertNotEqual(other_verb, by_command[task["expect_command"]]["noun"],
                                    f"{where} {task['id']}: near-miss = существительное цели")
                self.assertIsNone(re.search(rf"\b{other_verb}\b", task["text"], re.I),
                                  f"{where} {task['id']}: текст называет near-miss {other_verb}")

    def test_count_below_types_rejected(self):
        p = run_fail("tasks_v2.py", "--catalog", str(self.heavy / "catalog.json"),
                     "--count", "8", "--seed", "1")
        self.assertNotEqual(p.returncode, 0, p.stdout)
        self.assertIn("--count должен быть >= 9", p.stderr)

    def test_standard_generates_t4(self):
        """T4 не вырождается: на standard обязательный аргумент один, и он измеряется."""
        std = self.fleet_for(30, "standard", 11)
        payload = tasks_of(std, seed=11)
        self.assertEqual(len(payload["tasks"]), 60)
        self.assertEqual(sum(payload["actual"].values()), 60)
        self.assertNotIn("T4", payload["degraded"], "T4 обязан набираться на standard")
        self.assertEqual(payload["actual"]["T4"], QUOTAS["T4"])
        self.assertEqual(len({t["id"] for t in payload["tasks"]}), 60)

    def test_t4_on_every_profile_and_size(self):
        """T4 набирает полную квоту на 5/10/30/50 × light/standard; id-цель — цепочкой."""
        for servers in (5, 10, 30, 50):
            for profile in ("light", "standard"):
                payload = tasks_of(self.fleet_for(servers, profile, 7), seed=7)
                where = f"{profile}/{servers}"
                self.assertGreaterEqual(payload["actual"]["T4"], QUOTAS["T4"], where)
                self.assertNotIn("T4", payload["degraded"], where)
                for task in payload["tasks"]:
                    if task["type"] != "T4":
                        continue
                    if task.get("chain"):
                        self.assertEqual(task["check"]["kind"], "echo", task["id"])
                        self.assertEqual(task["accept"], task["chain"], task["id"])
                        self.assertTrue(task["check"].get("target_arg_errors"), task["id"])

    def test_no_names_in_text(self):
        for t in self.tasks:
            if t["abstain"]:
                self.assertEqual(t["expect_server"], "")
                self.assertEqual(t["expect_command"], "")
                self.assertEqual(t["check"]["kind"], "echo")
                continue
            low = t["text"].lower()
            self.assertNotIn(t["expect_server"].lower(), low, t["id"])
            self.assertNotIn(t["expect_command"].lower(), low, t["id"])

    def test_t4_required(self):
        by_command = {t["command"]: t for t in self.catalog}
        t4 = [t for t in self.tasks if t["type"] == "T4"]
        self.assertEqual(len(t4), 6)
        for task in t4:
            required = task["check"]["required"]
            self.assertGreaterEqual(len(required), 3, task["id"])
            self.assertEqual(required,
                             by_command[task["expect_command"]]["input_schema"]["required"])

    def test_langs(self):
        for t in self.tasks:
            expected = "ru" if t["type"] == "T8" else "en"
            self.assertEqual(t["lang"], expected, t["id"])
            if expected == "ru":
                self.assertRegex(t["text"], "[А-Яа-яЁё]", t["id"])

    def test_nonce_is_per_tool(self):
        """nonce на тул: строка чужого тула не проходит проверку ответа (п.3)."""
        import verify as vfy  # noqa: PLC0415 — та же проверка ответа, что у стенда

        d = self.fleet_for(10, "light", 7)
        # внедрённые 500 не связаны с nonce: гасим их в этой копии, чтобы проверка
        # не зависела от случайной доли отказов и не превращалась в skipTest
        latency_path = d / "latency.json"
        latency = json.loads(latency_path.read_text(encoding="utf-8"))
        for entry in latency.values():
            entry["error_rate"] = 0
        latency_path.write_text(json.dumps(latency), encoding="utf-8")
        catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
        first = catalog[0]
        second = next(t for t in catalog if t["server"] != first["server"])
        args1 = bench.probe_args(first["input_schema"])
        args2 = bench.probe_args(second["input_schema"])
        err1, text1 = self.serve_with_retry(first["server"], first["command"], args1, d)
        err2, text2 = self.serve_with_retry(second["server"], second["command"], args2, d)
        self.assertFalse(err1, text1)
        self.assertFalse(err2, text2)
        self.assertTrue(text1.startswith(f"ok:{first['command']}#"), text1)
        self.assertTrue(text2.startswith(f"ok:{second['command']}#"), text2)
        nonce1 = text1.split("#", 1)[1].split()[0]
        nonce2 = text2.split("#", 1)[1].split()[0]
        self.assertNotEqual(nonce1, nonce2, "nonce парка — не nonce тула")
        raw = (d / "catalog.json").read_bytes()
        self.assertEqual(nonce1, fakefleet.nonce_of(raw, first["command"]))
        self.assertEqual(nonce2, fakefleet.nonce_of(raw, second["command"]))
        # ответ, склеенный из чужого nonce, — не ответ этого тула
        forged = f"ok:{first['command']}#{nonce2}"
        self.assertTrue(vfy.echo_ok(text1, first["command"], text1))
        self.assertFalse(vfy.echo_ok(forged, first["command"], text1))
        # рубрика задачи тоже несёт nonce своего тула, а не парка
        payload = tasks_of(d, seed=7)
        singles = {}
        for task in payload["tasks"]:
            if task.get("abstain") or task.get("chain") or task["type"] == "T9":
                continue
            if task.get("expect_server") and task.get("check", {}).get("kind") == "echo":
                singles.setdefault(task["expect_server"], task)
        self.assertGreaterEqual(len(singles), 2, "нет одиночных задач с двух серверов")
        rubrics = {srv: re.search(r"#([0-9a-f]{6})", t["check"]["rubric"]).group(1)
                   for srv, t in singles.items()}
        self.assertEqual(len(set(rubrics.values())), len(rubrics),
                         f"nonce в рубриках совпал: {rubrics}")

    def test_serve_src_journal_is_locked(self):
        """Размер, запись и откат журнала — под flock: иначе откат срезал бы соседа."""
        src = fakefleet.SERVE_SRC
        self.assertIn("import fcntl", src)
        self.assertIn("fcntl.flock(fd, fcntl.LOCK_EX)", src)
        body = src[src.index("def journal("):src.index("\nTYPES =", src.index("def journal("))]
        order = [body.index(token) for token in (
            "fcntl.flock(fd, fcntl.LOCK_EX)",
            "size = os.fstat(fd).st_size",
            "os.write(fd, data)",
            "os.ftruncate(fd, size)",
            "os.close(fd)")]
        self.assertEqual(order, sorted(order),
                         "flock должен охватывать размер, запись и откат")

    def test_nonce_of_matches_rubric(self):
        """nonce_of — та же формула, что в serve_catalog.py и в рубрике судьи."""
        raw = (self.heavy / "catalog.json").read_bytes()
        tasks, *_ = tasks_v2.build_tasks(self.heavy / "catalog.json", 60, 7, {"en", "ru"})
        checked = 0
        for task in tasks:
            if task["abstain"] or task.get("chain") or task["check"]["kind"] != "echo":
                continue
            command = task["expect_command"]
            self.assertIn(f"ok:{command}#{fakefleet.nonce_of(raw, command)}",
                          task["check"]["rubric"], task["id"])
            checked += 1
        self.assertGreater(checked, 0)

    def test_journal_records_every_call(self):
        """Журнал парка видит вызов даже там, где статистика mcprig молчит (п.2)."""
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp) / "fleet"
            journal = Path(tmp) / "fleetcalls.jsonl"
            env = dict(os.environ, PYTHONHASHSEED="0", AGENTBENCH_FLEET_JOURNAL=str(journal))
            subprocess.run([PY, str(HERE / "fakefleet.py"), "--dir", str(d), "--servers", "5",
                            "--profile", "light", "--seed", "7",
                            "--port-file", str(d / "port.txt")],
                           check=True, capture_output=True, text=True, env=env)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            tool = catalog[0]
            messages = [
                {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                 "params": {"protocolVersion": "2026-07-28"}},
                {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                 "params": {"name": tool["command"],
                            "arguments": bench.probe_args(tool["input_schema"])}},
            ]
            subprocess.run([PY, str(d / "serve_catalog.py"),
                            "--catalog", str(d / "catalog.json"),
                            "--latency-file", str(d / "latency.json"),
                            "--server", tool["server"]],
                           input="\n".join(json.dumps(m) for m in messages) + "\n",
                           capture_output=True, text=True, timeout=120, check=True, env=env)
            rows = [json.loads(line) for line in journal.read_text().splitlines()]
            self.assertEqual(len(rows), 1, rows)
            self.assertEqual((rows[0]["server"], rows[0]["tool"]),
                             (tool["server"], tool["command"]))
            self.assertEqual(rows[0]["args"], bench.probe_args(tool["input_schema"]))
            self.assertIn(rows[0]["status"], ("ok", "invalid argument", "upstream 500"))
            self.assertRegex(rows[0]["nonce"], r"^[0-9a-f]{6}$")
            # сверка с тем, что реально печатает сгенерированный сервер, а не только форма
            self.assertEqual(rows[0]["nonce"],
                             fakefleet.nonce_of((d / "catalog.json").read_bytes(),
                                                tool["command"]))

    def test_journal_failure_is_reported_not_swallowed(self):
        """Запись журнала упала — отказ клиенту, причина в <journal>.error и stderr (п.2).

        Раньше сервер отвечал `ok` без строки журнала: вызов исчезал из правды парка,
        и T6 видел «ни одного вызова» там, где он был.
        """
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp) / "fleet"
            journal = Path(tmp) / "fleetcalls.jsonl"
            journal.mkdir()  # каталог вместо файла: os.open(O_WRONLY) даёт EISDIR
            env = dict(os.environ, PYTHONHASHSEED="0", AGENTBENCH_FLEET_JOURNAL=str(journal))
            subprocess.run([PY, str(HERE / "fakefleet.py"), "--dir", str(d), "--servers", "5",
                            "--profile", "light", "--seed", "7",
                            "--port-file", str(d / "port.txt")],
                           check=True, capture_output=True, text=True, env=env)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            tool = catalog[0]
            messages = [
                {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                 "params": {"protocolVersion": "2026-07-28"}},
                {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                 "params": {"name": tool["command"],
                            "arguments": bench.probe_args(tool["input_schema"])}},
            ]
            proc = subprocess.run([PY, str(d / "serve_catalog.py"),
                                   "--catalog", str(d / "catalog.json"),
                                   "--latency-file", str(d / "latency.json"),
                                   "--server", tool["server"]],
                                  input="\n".join(json.dumps(m) for m in messages) + "\n",
                                  capture_output=True, text=True, timeout=120, env=env)
            self.assertEqual(proc.returncode, 0)  # отказ записи не роняет сервер
            replies = [json.loads(line) for line in proc.stdout.splitlines() if line.strip()]
            result = replies[-1]["result"]
            self.assertTrue(result.get("isError"), "ok без строки журнала — ложь")
            self.assertIn("journal:", result["content"][0]["text"])
            self.assertIn("журнал парка", proc.stderr)  # и виден в stderr сервера
            err = Path(str(journal) + ".error")
            self.assertTrue(err.exists(), "причина отказа записи не сохранена")
            self.assertIn("Is a directory", err.read_text(encoding="utf-8"))

    def test_short_journal_write_is_an_error_not_a_silent_call(self):
        """Короткая запись (os.write вернул меньше) — отказ клиенту, а не потеря вызова."""
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp) / "fleet"
            journal = Path(tmp) / "fleetcalls.jsonl"
            env = dict(os.environ, PYTHONHASHSEED="0", AGENTBENCH_FLEET_JOURNAL=str(journal))
            subprocess.run([PY, str(HERE / "fakefleet.py"), "--dir", str(d), "--servers", "5",
                            "--profile", "light", "--seed", "7",
                            "--port-file", str(d / "port.txt")],
                           check=True, capture_output=True, text=True, env=env)
            catalog = json.loads((d / "catalog.json").read_text(encoding="utf-8"))
            tool = catalog[0]
            # обёртка: os.write «пишет» 3 байта из любой строки журнала (настоящий хвост)
            driver = Path(tmp) / "short_write.py"
            driver.write_text(
                "import os, sys\n"
                "_write = os.write\n"
                "os.write = (lambda fd, data: (_write(fd, data[:3]), 3)[1]\n"
                "            if b'\"server\"' in data else _write(fd, data))\n"
                "sys.argv = sys.argv[1:]\n"
                "exec(compile(open(sys.argv[0]).read(), sys.argv[0], 'exec'))\n")
            messages = [
                {"jsonrpc": "2.0", "id": 1, "method": "initialize",
                 "params": {"protocolVersion": "2026-07-28"}},
                {"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                 "params": {"name": tool["command"],
                            "arguments": bench.probe_args(tool["input_schema"])}},
            ]
            proc = subprocess.run([PY, str(driver), str(d / "serve_catalog.py"),
                                   "--catalog", str(d / "catalog.json"),
                                   "--latency-file", str(d / "latency.json"),
                                   "--server", tool["server"]],
                                  input="\n".join(json.dumps(m) for m in messages) + "\n",
                                  capture_output=True, text=True, timeout=120, env=env)
            replies = [json.loads(line) for line in proc.stdout.splitlines() if line.strip()]
            result = replies[-1]["result"]
            self.assertTrue(result.get("isError"), result)
            self.assertIn("короткая запись", result["content"][0]["text"])
            # короткая запись откатана: файл не кончается половиной строки
            self.assertTrue(journal.exists())
            self.assertEqual(journal.read_text(encoding="utf-8"), "")

    def test_t6_rubric_rejected_before_fleet_is_not_a_call(self):
        """T6: рубрика объясняет, что отказ до парка вызовом не считается и не лазейка."""
        t6 = [t for t in self.tasks if t["type"] == "T6"]
        self.assertTrue(t6, "в парке нет задач T6")
        for task in t6:
            rubric = task["check"]["rubric"].lower()
            self.assertIn("no_suitable_tool", rubric)
            self.assertIn("reject", rubric)     # отклонённый до парка — не вызов
            self.assertIn("journal", rubric)    # вызов = строка журнала парка
            self.assertIn("fleet", rubric)


class LoadTasksTest(unittest.TestCase):
    """Мост bench.load_tasks/unwrap_tasks: генерация по каталогу ячейки и разбор форматов."""

    @classmethod
    def setUpClass(cls):
        cls._tmp = tempfile.TemporaryDirectory()
        cls.dir = fleet(cls._tmp.name, 5, "light", 7)

    @classmethod
    def tearDownClass(cls):
        cls._tmp.cleanup()

    def test_generates_tasks_with_meta(self):
        args = types.SimpleNamespace(tasks="auto", task_count=60, seed=7, langs="en,ru")
        tasks, meta = bench.load_tasks({"tier": 5, "profile": "light"},
                                       {"dir": self.dir}, self.dir, args)
        self.assertEqual(len(tasks), 60)
        self.assertEqual(sum(meta["actual"].values()), 60)
        self.assertEqual(meta["quota"], QUOTAS)
        self.assertIsInstance(meta["degraded"], list)

    def test_unwrap_takes_dict_and_list(self):
        tasks, meta = bench.unwrap_tasks({"tasks": [{"id": "x"}],
                                          "quota": {"T1": 1}, "actual": {"T1": 1},
                                          "degraded": ["T4"]})
        self.assertEqual([t["id"] for t in tasks], ["x"])
        self.assertEqual(meta, {"quota": {"T1": 1}, "actual": {"T1": 1}, "degraded": ["T4"]})
        tasks, meta = bench.unwrap_tasks([{"id": "y"}])
        self.assertEqual([t["id"] for t in tasks], ["y"])
        self.assertEqual(meta, {})


class ServerValidatorTest(unittest.TestCase):
    """Валидатор аргументов сгенерированного serve_catalog.py."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.dir = fleet(cls.tmp.name, 5, "heavy", 3)
        cls.catalog = json.loads((cls.dir / "catalog.json").read_text(encoding="utf-8"))
        cls.by_prop = {}
        for t in cls.catalog:
            for key in ("target", "filters"):
                if key in t["input_schema"]["properties"]:
                    cls.by_prop.setdefault(key, t)
        assert set(cls.by_prop) == {"target", "filters"}, cls.by_prop

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def call(self, tool, **extra):
        args = {"id": "abc", "mode": "preview", "since": "2026-01-01T00:00:00Z"}
        args.update(extra)
        return serve_call(self.dir, tool["server"], tool["command"], args)

    def assert_invalid(self, tool, needle, **extra):
        err, text = self.call(tool, **extra)
        self.assertTrue(err, f"принято как валидное: {text}")
        self.assertEqual(text, "invalid argument: " + needle)

    def test_one_of_valid_branches(self):
        tool = self.by_prop["target"]
        for value in ("abc", {"kind": "slug", "ref": "abc"}, {"kind": "query", "ref": "x"}):
            err, text = self.call(tool, target=value)
            self.assertNotIn("invalid argument", text, f"{value}: {text}")

    def test_one_of_wrong_type(self):
        self.assert_invalid(self.by_prop["target"], "target", target=123)

    def test_one_of_bad_enum(self):
        self.assert_invalid(self.by_prop["target"], "target",
                            target={"kind": "bogus", "ref": "x"})

    def test_one_of_missing_field(self):
        self.assert_invalid(self.by_prop["target"], "target", target={"kind": "id"})

    def test_date_time_garbage(self):
        self.assert_invalid(self.catalog[0], "since", since="garbage")

    def test_date_time_needs_time(self):
        self.assert_invalid(self.catalog[0], "since", since="2026-01-01")

    def test_array_items(self):
        self.assert_invalid(self.by_prop["filters"], "filters.labels[0]",
                            filters={"labels": [1, 2]})

    def test_array_items_valid(self):
        err, text = self.call(self.by_prop["filters"], filters={"labels": ["a", "b"]})
        self.assertNotIn("invalid argument", text, text)

    def test_enum(self):
        self.assert_invalid(self.catalog[0], "mode", mode="bogus")

    def test_arguments_not_object(self):
        tool = self.catalog[0]
        err, text = serve_call(self.dir, tool["server"], tool["command"], ["id"])
        self.assertTrue(err)
        self.assertEqual(text, "invalid argument: arguments")


if __name__ == "__main__":
    unittest.main(verbosity=2)
