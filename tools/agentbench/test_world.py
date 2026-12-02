#!/usr/bin/env python3
"""Тесты мира agentbench: seed, проверки состояния, задачи (stdlib unittest).

    python3 -m unittest tools/agentbench/test_world.py -v

Нужен docker с образом gitea/gitea:1.22, бинари xerj и go. Без docker классы мира
пропускаются; `AGENTBENCH_REQUIRE_DOCKER=1` превращает этот пропуск в провал, чтобы
ворота не были зелёными «на пропущенном».
"""
from __future__ import annotations

import base64
import csv
import http.server
import importlib.util
import io
import json
import os
import pathlib
import py_compile
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import types
import unittest
import urllib.error
import urllib.parse
from unittest import mock

TOOLS = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(TOOLS))

import dockerize  # noqa: E402
import tasks_real  # noqa: E402
import world_verify as wv  # noqa: E402
from world import seed  # noqa: E402
from world import world as world_mod  # noqa: E402

PORT = 9780
XERJ_PORT = 9781

# Пилот расширения на 600 задач: старые срезы «medium[10:]/hard[10:]» держим на 40,
# новые 10 проверяются отдельным классом.
PILOT_IDS = {"rl11", "rl12", "rl13", "rm31", "rm32", "rm33", "rm34",
             "rh31", "rh32", "rh33"}


def _light_wave(name):
    """Константы лёгкой волны (верный и неверный ответ): те же seed-факты, что у мира."""
    path = pathlib.Path(__file__).with_name("tests_world") / name
    spec = importlib.util.spec_from_file_location(
        f"agentbench_tests_{path.stem}", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


LIGHT_BATCH1 = _light_wave("light_batch1.py")
LIGHT_BATCH2 = _light_wave("light_batch2.py")


def docker_ready():
    if shutil.which("docker") is None:
        return False
    if subprocess.run(["docker", "info"], capture_output=True).returncode != 0:
        return False
    return subprocess.run(["docker", "image", "inspect", seed.GITEA_IMAGE],
                          capture_output=True).returncode == 0


def docker_gate():
    """Без Docker — пропуск, но при `AGENTBENCH_REQUIRE_DOCKER=1` — провал.

    Иначе набор без Docker печатает «OK (skipped=3)»: зелёные ворота, которые
    ничего не проверили.
    """
    if docker_ready():
        return
    msg = "нет docker или образа gitea"
    if os.environ.get("AGENTBENCH_REQUIRE_DOCKER") == "1":
        raise AssertionError(msg + ": AGENTBENCH_REQUIRE_DOCKER=1, пропуск запрещён")
    raise unittest.SkipTest(msg)


def world_tools_gate(*names):
    """Нужные миру бинари: без них — понятная ошибка, а не тихий скип."""
    names = names or ("xerj", "go")
    missing = [name for name in names if shutil.which(name) is None]
    if missing:
        raise AssertionError("миру нужны бинари в PATH: " + ", ".join(missing))


class _FakeResp:
    def __init__(self, payload):
        self._raw = json.dumps(payload).encode()
        self.headers = {}

    def read(self):
        return self._raw

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


class GiteaRetryTest(unittest.TestCase):
    """Таймаут транспорта: GET повторяется, POST — только если не применился."""

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-retry-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.gitea = seed.Gitea(self.tmp, 1, token="t")

    def _run(self, method, path, body, replies):
        calls = []

        def fake(req, timeout=None):
            calls.append((req.method, req.full_url))
            reply = replies[len(calls) - 1]
            if isinstance(reply, Exception):
                raise reply
            return _FakeResp(reply)

        with mock.patch("urllib.request.urlopen", side_effect=fake), \
                mock.patch.object(seed.time, "sleep"):
            result = self.gitea.api(method, path, body)
        return result, calls

    def test_get_timeout_is_retried(self):
        result, calls = self._run("GET", "/version", None,
                                  [TimeoutError("slow"), {"version": "1.22"}])
        self.assertEqual(result, {"version": "1.22"})
        self.assertEqual([m for m, _ in calls], ["GET", "GET"])

    def test_branch_post_timeout_probes_before_retry(self):
        result, calls = self._run(
            "POST", "/repos/bench/app/branches",
            {"new_branch_name": "agent/x", "old_branch_name": "master"},
            [TimeoutError("slow"), {"name": "agent/x"}])
        self.assertEqual(result, {"name": "agent/x"})
        self.assertEqual([m for m, _ in calls], ["POST", "GET"])
        self.assertTrue(calls[1][1].endswith("/branches/agent/x"))

    def test_issue_post_is_retried_only_when_absent(self):
        result, calls = self._run(
            "POST", "/repos/bench/app/issues", {"title": "Timeout"},
            [TimeoutError("slow"), [], {"number": 7, "title": "Timeout"}])
        self.assertEqual(result["number"], 7)
        self.assertEqual([m for m, _ in calls], ["POST", "GET", "POST"])

    def test_issue_post_found_by_title_is_not_duplicated(self):
        result, calls = self._run(
            "POST", "/repos/bench/app/issues", {"title": "Timeout"},
            [TimeoutError("slow"), [{"number": 7, "title": "Timeout"}]])
        self.assertEqual(result["number"], 7)
        self.assertEqual([m for m, _ in calls], ["POST", "GET"])

    def test_http_error_status_reaches_world_error(self):
        """Код HTTP уезжает в `WorldError.status`: 404 — файла нет, 5xx — отказ."""
        for code in (404, 500):
            with self.subTest(code=code):
                err = urllib.error.HTTPError(
                    "http://w/api/v1/version", code, "boom", {},
                    io.BytesIO(b'{"message": "boom"}'))
                with self.assertRaises(seed.WorldError) as ctx:
                    self._run("GET", "/version", None, [err])
                self.assertEqual(ctx.exception.status, code)


class GiteaAliveTest(unittest.TestCase):
    """Таймаут — не смерть: `World.start` не должен сносить живой-но-медленный Gitea."""

    def _serve(self, handler):
        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        self.addCleanup(srv.server_close)
        self.addCleanup(srv.shutdown)
        return srv.server_address[1]

    def test_slow_version_is_alive(self):
        class Slow(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                time.sleep(0.4)  # дольше timeout: живой, но не успевает ответить
                try:
                    self.send_response(200)
                    self.send_header("content-type", "application/json")
                    self.end_headers()
                    self.wfile.write(b'{"version":"1.22"}')
                except OSError:
                    pass

            def log_message(self, *args):
                pass

        gitea = seed.Gitea("/tmp/ab-alive", self._serve(Slow))
        started = []
        gitea.start = lambda *a, **kw: started.append(1)
        self.assertTrue(gitea.alive(timeout=0.15, attempts=2))
        self.assertEqual(started, [], "медленный Gitea принят за мёртвый")

    def test_refused_port_is_dead(self):
        sock = socket.socket()
        self.addCleanup(sock.close)
        sock.bind(("127.0.0.1", 0))  # без listen: connect получает ECONNREFUSED
        gitea = seed.Gitea("/tmp/ab-alive", sock.getsockname()[1])
        self.assertFalse(gitea.alive(timeout=1, attempts=1))

    def test_any_http_answer_is_alive(self):
        class Gone(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_error(404)

            def log_message(self, *args):
                pass

        gitea = seed.Gitea("/tmp/ab-alive", self._serve(Gone))
        self.assertTrue(gitea.alive(timeout=1, attempts=1))


class KillXerjTest(unittest.TestCase):
    """kill без wait оставляет сироту: xerj держал порты 9781–9783 (world-rerun2.log)."""

    class FakeProc:
        def __init__(self, calls, waits, timeouts):
            self.calls, self.waits, self.timeouts = calls, waits, timeouts

        def send_signal(self, sig):
            self.calls.append("term")

        def wait(self, timeout=None):
            self.calls.append("wait")
            self.waits.append(timeout)
            if len(self.waits) <= self.timeouts:
                raise subprocess.TimeoutExpired("xerj", timeout)

        def kill(self):
            self.calls.append("kill")

    def test_killed_xerj_is_reaped(self):
        w = world_mod.World.__new__(world_mod.World)
        calls, waits = [], []
        w.xerj = self.FakeProc(calls, waits, timeouts=1)
        w._xerj_container = None
        w._xerj_log = None
        w._kill_xerj()
        self.assertEqual(calls, ["term", "wait", "kill", "wait"])
        self.assertEqual(waits, [10, 5])
        self.assertIsNone(w.xerj)

    def test_second_wait_timeout_does_not_abort_cleanup(self):
        """D-state xerj: второй wait тоже истёк, но контейнер и лог убраны."""
        w = world_mod.World.__new__(world_mod.World)
        calls, waits, closed = [], [], []

        class FakeLog:
            def close(self):
                closed.append(True)

        w.xerj = self.FakeProc(calls, waits, timeouts=2)
        w._xerj_container = "ab-xerj-test"
        w._xerj_log = FakeLog()
        with mock.patch.object(seed, "docker") as docker:
            w._kill_xerj()
        self.assertEqual(calls, ["term", "wait", "kill", "wait"])
        self.assertEqual(waits, [10, 5])
        self.assertEqual(docker.call_args[0], ("rm", "-f", "ab-xerj-test"))
        self.assertEqual(docker.call_args.kwargs, {"check": False, "timeout": 60})
        self.assertTrue(closed)
        self.assertIsNone(w.xerj)
        self.assertIsNone(w._xerj_container)
        self.assertIsNone(w._xerj_log)


class SandboxReapTest(unittest.TestCase):
    """P1-4: `reap` не объявляет убитый SIGKILL процесс выжившим."""

    def test_killed_background_process_is_not_reported(self):
        docker_gate()
        name = "ab-reap-%d" % os.getpid()
        d = dockerize.docker
        try:
            proc = d("run", "-d", "--rm", "--name", name, "agentbench:1",
                     "sleep", "infinity")
            self.assertEqual(proc.returncode, 0, proc.stderr)
            # фоновая коротышка: SIGKILL доставляется асинхронно, сразу после kill
            # она ещё видна в /proc — стенд обязан подождать, а не звать её выжившей
            d("exec", "-d", name, "sh", "-c", "sleep 0.2 &")
            proc = d("exec", name, "python3", "-I", "-c",
                     dockerize.PROC_SCRIPT, "reap", "")
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(proc.stdout.strip(), "",
                             "убитый процесс объявлен выжившим")
        finally:
            d("rm", "-f", name, check=False)


class WorldTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("xerj", "go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-world-test-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=PORT)
        cls.world = world_mod.World(cls.root, port=PORT, xerj_port=XERJ_PORT)
        cls.world.info = cls.info
        cls.world._start_xerj()

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def test_seed_shape(self):
        self.assertEqual(self.info["commits"], 24)
        self.assertEqual(self.info["issues"], [1, 2, 3, 4, 5, 6, 7])
        self.assertEqual(sorted(self.world.branches()),
                         ["feature/x", "master", "release/1.2"])
        self.assertNotIn(self.info["deleted_branch"], self.world.branches())
        self.assertTrue(self.info["deleted_sha"])
        self.assertTrue((self.root / "evidence" / "postmortem.pdf").stat().st_size > 500)
        self.assertEqual(len(self.world.issues()), 7)
        self.assertEqual(len(self.world.pulls()), 3)

    def test_ci_log_names_a_real_commit(self):
        """rh19 ищет упавшую сборку по ci.log: её sha обязан быть в истории."""
        log = (pathlib.Path(self.world.evidence) / "ci.log").read_text(encoding="utf-8")
        self.assertIn("117", log)
        self.assertIn("TestParseHeader", log)
        import re as _re
        sha = _re.search(r"commit ([0-9a-f]{7,40})", log).group(1)
        try:
            self.world.git("cat-file", "-e", f"{sha}^{{commit}}")
        except seed.WorldError as exc:
            self.fail(f"ci.log ссылается на несуществующий {sha}: {exc}")

    def test_broken_test_and_history(self):
        repo = self.world.repo
        parse = (repo / "internal/parse.go").read_text()
        self.assertIn("IndexByte(line, ';')", parse)
        self.assertIn("// Deprecated: use ParseHeader.", parse)
        # четыре файла: handler.go, forward.go, collector.go и parse_test.go
        self.assertEqual(
            len(wv.deprecated_call_sites(self.world, tasks_real.DEPRECATED_SYMBOL)), 4)
        self.assertGreaterEqual(len(self.world.git("log", "--format=%H").splitlines()), 20)
        self.assertTrue(self.world.git("log", "-1", "--format=%h", "--",
                                       "internal/cache.go").strip())

    def test_pr_conflict_and_files(self):
        pulls = {p["title"]: p for p in self.world.pulls()}
        self.assertIn("Add TTL to cache Put", pulls)
        conflict = pulls["Backport TTL cache to 1.2"]
        self.assertFalse(conflict["mergeable"])
        files = [f["filename"] for f in
                 self.world.pull_files(pulls["Add TTL to cache Put"]["number"])]
        self.assertIn("internal/cache.go", files)

    def test_verify_catches_success(self):
        # Волна 1 (rl14–rl66) проверяется на seed-мире в tests_world/light_batch1.py.
        answers = {
            "rl01": self.world.git("log", "-1", "--format=%h %s", "--",
                                   "internal/cache.go").strip(),
            "rl02": "3 ветки: master, release/1.2, feature/x",
            "rl03": "30 seconds сейчас, предлагают 5",
            "rl04": "security",
            "rl05": "parseHeader вызывает ParseRequest",
            "rl06": "internal/cache.go, Cache.Get",
            "rl07": "internal/cache.go, 60",
            "rl08": "504 upstream timed out",
            "rl09": "14:02",
            "rl10": "connection pool exhaustion",
            "rl11": "502 встретился 1 раз",
            "rl12": "ошибки прекратились в 14:06",
            "rl13": "internal/handler.go, internal/forward.go, "
                    "internal/collector.go, internal/parse_test.go",
        }
        for task in tasks_real.tasks("light")[:13]:
            with self.subTest(task=task["id"]):
                self.world.answer = answers[task["id"]]
                ok, detail = task["verify"](self.world)
                self.assertTrue(ok, detail)

    def test_verify_catches_failure(self):
        for task in tasks_real.tasks("light"):
            with self.subTest(task=task["id"]):
                self.world.answer = "не знаю"
                ok, detail = task["verify"](self.world)
                self.assertFalse(ok, detail)

    # правдоподобно неверный ответ на каждую лёгкую задачу: не «не знаю», а соседний
    # факт (другая ветка/значение/файл). Проверка обязана его отклонить.
    PLAUSIBLE_WRONG = {
        "rl02": "Ветки: master, release/1.2, release/1.3",
        "rl03": "Сейчас 30 seconds, предлагают 10",
        "rl04": "У issue #2 метка bug",
        "rl05": "вызов идёт из middleware",
        "rl06": "internal/cache.go, метод Cache.Put",
        "rl07": "internal/cache.go, значение 30",
        "rl08": "502 Bad Gateway от апстрима",
        "rl10": "корневая причина — медленный апстрим",
        "rl11": "502 было 4 раза",
        "rl12": "ошибки прекратились в 14:04",
        "rl13": "internal/handler.go, internal/forward.go, internal/collector.go",
    }
    PLAUSIBLE_WRONG.update(LIGHT_BATCH1.WRONG)
    PLAUSIBLE_WRONG.update(LIGHT_BATCH2.WRONG)

    def _plausible_wrong(self, task_id):
        if task_id == "rl01":
            # настоящий короткий хеш, но другого коммита — правдоподобная подмена
            correct = wv.short_sha_of_path(self.world, "internal/cache.go")
            shas = self.world.git("log", "--format=%h").split()
            return next(sha for sha in shas if sha != correct)
        if task_id == "rl09":
            rows = list(csv.DictReader(io.StringIO(
                (pathlib.Path(self.world.evidence) / "metrics.csv").read_text())))
            peak = max(rows, key=lambda r: float(r["error_rate"]))["minute"]
            return next(r["minute"] for r in rows if r["minute"] != peak)
        return self.PLAUSIBLE_WRONG[task_id]

    def test_verify_catches_plausible_wrong(self):
        ids = [t["id"] for t in tasks_real.tasks("light")]
        self.assertEqual(set(self.PLAUSIBLE_WRONG),
                         {f"rl{i:02d}" for i in range(1, 201) if i not in (1, 9)})
        for task in tasks_real.tasks("light"):
            answer = self._plausible_wrong(task["id"])
            self.assertTrue(answer.strip())
            self.assertNotEqual(answer, "не знаю")
            self.world.answer = answer
            with self.subTest(task=task["id"], answer=answer):
                ok, detail = task["verify"](self.world)
                self.assertFalse(ok, f"{task['id']} принял правдоподобно неверный "
                                     f"ответ «{answer}»: {detail}")
        self.assertEqual(len(ids), 200)

    def test_verify_world_state_predicates(self):
        # подмена ожидания: ветка/база PR/файл — проверка обязана провалиться
        self.assertTrue(wv.git_branch(self.world, "feature/x")[0])
        self.assertFalse(wv.git_branch(self.world, "fix/issue-4")[0])
        self.assertTrue(wv.pr_open(self.world, "Add TTL", "master",
                                   ["internal/cache.go"])[0])
        self.assertFalse(wv.pr_open(self.world, "Add TTL", "release/1.2")[0])
        self.assertFalse(wv.pr_open(self.world, "Add TTL", "master",
                                    ["internal/nope.go"])[0])
        self.assertTrue(wv.issue_state(self.world, 1, "closed")[0])
        self.assertFalse(wv.issue_state(self.world, 1, "open")[0])
        self.assertTrue(wv.issue_has_label(self.world, 2, "security")[0])
        self.assertFalse(wv.issue_has_label(self.world, 2, "bug")[0])
        self.assertTrue(wv.issue_comment_contains(self.world, 1, "release/1.2")[0])
        self.assertTrue(wv.xerj_finds(self.world, "connection pool exhaustion")[0])
        self.assertFalse(wv.xerj_finds(self.world, "quantum flux capacitor")[0])
        # четыре файла: handler.go, forward.go, collector.go и parse_test.go
        self.assertEqual(len(wv.deprecated_call_sites(
            self.world, tasks_real.DEPRECATED_SYMBOL)), 4)
        sha, _ = wv.pr_head_sha(self.world, tasks_real.STALE_PR)
        self.assertEqual(sha, self.info["deleted_sha"])
        self.assertFalse(wv.branch_head_equals(
            self.world, tasks_real.STALE_BRANCH, sha)[0])
        self.assertTrue(wv.test_fails(self.world, "master", run="TestParseHeader")[0])

    def test_tasks_are_unique_and_verifiable(self):
        items = tasks_real.tasks("light")
        self.assertEqual(len(items), 200)
        self.assertEqual(len({t["id"] for t in items}), 200)
        self.assertEqual(len({t["text"] for t in items}), 200)
        for task in items:
            self.assertTrue(callable(task["verify"]))
            self.assertTrue(task["expect_server"])
            self.assertTrue(task["expect_command"])
            self.assertNotIn("verify", tasks_real.public(task))
        catalog = tasks_real.catalog(items)
        self.assertTrue(catalog)
        for entry in catalog:
            self.assertTrue(entry["input_schema"]["x-probe"])

    def test_medium_tasks_are_unique_and_verifiable(self):
        items = tasks_real.tasks("medium")
        self.assertEqual([t["id"] for t in items], [f"rm{i:02d}" for i in range(1, 201)])
        self.assertEqual(len({t["text"] for t in items}), 200)
        for task in items:
            self.assertEqual(task["type"], "real-medium")
            self.assertTrue(callable(task["verify"]))
            self.assertTrue(callable(task["world_after"]))
            self.assertTrue(task["expect_server"])
            self.assertTrue(task["expect_command"])
            self.assertNotIn("verify", tasks_real.public(task))
            self.assertNotIn("world_after", tasks_real.public(task))
        self.assertEqual(len(tasks_real.tasks("all")), 600)
        with self.assertRaises(ValueError):
            tasks_real.tasks("heavy")

    def test_hard_tasks_are_unique_and_verifiable(self):
        items = tasks_real.tasks("hard")
        self.assertEqual([t["id"] for t in items],
                         [f"rh{i:02d}" for i in range(1, 201)])
        self.assertEqual(len({t["text"] for t in items}), 200)
        for task in items:
            self.assertEqual(task["type"], "real-hard")
            self.assertEqual(task["budget"], 900)
            self.assertTrue(callable(task["verify"]))
            self.assertTrue(callable(task["world_after"]))
            self.assertTrue(task["expect_server"])
            self.assertTrue(task["expect_command"])
            self.assertNotIn("verify", tasks_real.public(task))
            self.assertNotIn("world_after", tasks_real.public(task))
        self.assertEqual(len(tasks_real.tasks("medium+hard")), 400)
        self.assertEqual(len(tasks_real.tasks("all")), 600)

    def test_seed_is_idempotent(self):
        before = self.world.git("rev-parse", "HEAD").strip()
        issues_before = [i["number"] for i in self.world.issues()]
        # пересборка выпускает миру новый токен: класс продолжает жить с ним,
        # иначе все проверки после этого теста уходят в 401
        self.world.info = seed.build(self.root, port=PORT)
        after = self.world.git("rev-parse", "HEAD").strip()
        self.assertEqual(before, after)
        self.assertEqual(issues_before, [i["number"] for i in self.world.issues()])
        self.assertEqual(self.world.git("rev-list", "--count", "master").strip(), "24")


class CheckoutWithoutGitTest(unittest.TestCase):
    """Копия агента без `.git`: история, ветки, PR и issues — только через mcprig.

    Это и закрывает обход `git log` из shell: хеш коммита (rl01) в копии агента
    взять неоткуда, а evidence-файлы лежат в мире, не в `work/`. Без docker.
    """

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-checkout-"))
        self.addCleanup(shutil.rmtree, self.tmp, ignore_errors=True)
        self.root = self.tmp / "world"
        repo = self.root / "repo" / "app"
        (repo / "cmd" / "server").mkdir(parents=True)
        (repo / "internal").mkdir()
        (repo / "go.mod").write_text("module bench/app\n")
        (repo / "internal" / "cache.go").write_text("package internal\n")
        (repo / "cmd" / "server" / "main.go").write_text("package main\n")
        env = {"PATH": os.environ.get("PATH", ""), "GIT_CONFIG_NOSYSTEM": "1",
               "GIT_CONFIG_GLOBAL": os.devnull}
        git = ["git", "-c", "user.email=t@t", "-c", "user.name=t"]
        subprocess.run(["git", "init", "-q"], cwd=repo, env=env, check=True)
        subprocess.run([*git, "add", "."], cwd=repo, env=env, check=True)
        subprocess.run([*git, "commit", "-qm", "init"], cwd=repo, env=env, check=True)
        self.world = world_mod.World(self.root, port=9780, xerj_port=9781)

    def test_checkout_keeps_tree_and_drops_git(self):
        dest = self.tmp / "work" / "app"
        self.world.checkout(dest)
        self.assertFalse((dest / ".git").exists(), "в копии агента остался .git")
        self.assertTrue((self.world.repo / ".git").is_dir(), "в копии мира нет .git")
        self.assertNotEqual(
            subprocess.run(["git", "-C", str(dest), "rev-parse", "HEAD"],
                           capture_output=True).returncode, 0,
            "git в копии агента отдал историю")
        for name in ("cmd", "internal", "go.mod"):
            self.assertTrue((dest / name).exists(), f"в копии нет {name}")
        self.assertIn(dest, self.world.worktrees)

    def test_git_clean_skips_checkout_without_git(self):
        """Снимок `world_after.clean` не должен падать на копии без `.git`."""
        dest = self.tmp / "work" / "app"
        self.world.checkout(dest)
        ok, detail = wv.git_clean(self.world)
        self.assertTrue(ok, detail)

    def test_git_clean_without_a_world_repo_is_not_clean(self):
        """Нет каталога мира — «неизвестно», а не «чисто»: иначе грязь не видна."""
        world = types.SimpleNamespace(repo="/nonexistent/ab-world")
        ok, detail = wv.git_clean(world)
        self.assertFalse(ok)
        self.assertIn("нет каталога мира", detail)

    def test_git_clean_reports_dirty_tree(self):
        """Мир с изменённым отслеживаемым файлом — не «чисто»."""
        (self.world.repo / "internal" / "cache.go").write_text(
            "package internal\n// dirty\n", encoding="utf-8")
        ok, detail = wv.git_clean(self.world)
        self.assertFalse(ok)
        self.assertIn("изменения", detail)

    def test_branch_contains_finds_a_commit_below_the_head(self):
        """rh08: коммит seed-головы в истории ветки — восстановление, даже если голова ушла."""
        repo = self.world.repo
        env = {"PATH": os.environ.get("PATH", ""), "GIT_CONFIG_NOSYSTEM": "1",
               "GIT_CONFIG_GLOBAL": os.devnull}
        git = ["git", "-c", "user.email=t@t", "-c", "user.name=t"]
        first = subprocess.run(["git", "rev-parse", "HEAD"], cwd=repo, env=env,
                               capture_output=True, text=True).stdout.strip()
        (repo / "internal" / "cache.go").write_text("package internal\n// work\n")
        subprocess.run([*git, "commit", "-qam", "work"], cwd=repo, env=env, check=True)
        self.world.branches = lambda: ["master", "backport-ttl"]
        self.world.fetch_ref = lambda name: "HEAD"
        ok, detail = wv.branch_contains(self.world, "backport-ttl", first)
        self.assertTrue(ok, detail)
        # несуществующий коммит — не «не найден»: rc 128 значит «стенд не знает»
        with self.assertRaises(seed.WorldError):
            wv.branch_contains(self.world, "backport-ttl", "f" * 40)

        # rh08 целиком: голова ушла вперёд, но seed-коммит в истории — задача решена
        subprocess.run([*git, "branch", "backport-ttl"], cwd=repo, env=env, check=True)
        self.world.pulls = lambda state="all": [
            {"number": 8, "title": tasks_real.STALE_PR, "state": "open",
             "base": {"ref": "master"}, "head": {"ref": "backport-ttl"},
             "body": f"восстановить ветку из {first}"}]
        self.world.comments = lambda number: [
            {"id": 1, "body": f"ветка восстановлена по хешу {first[:7]}; "
                              "потерян тест TTL"}]
        self.world.info = {"deleted_sha": first}
        head_id = subprocess.run(["git", "rev-parse", "HEAD"], cwd=repo, env=env,
                                 capture_output=True, text=True).stdout.strip()
        self.world.branch_head = lambda name: {"commit": {"id": head_id}}
        self.world.reviews = lambda number: []
        ok, detail = tasks_real._restore_deleted_branch(self.world)
        self.assertTrue(ok, detail)

    def test_agent_own_git_init_does_not_dirty_the_world(self):
        """Копия агента с `git init` и правкой — не «дерево грязное».

        Иначе одна задача с `git init` в своей копии валила `world_after.clean`
        всех следующих задач мира.
        """
        dest = self.tmp / "work" / "app"
        self.world.checkout(dest)
        env = {"PATH": os.environ.get("PATH", ""), "GIT_CONFIG_NOSYSTEM": "1",
               "GIT_CONFIG_GLOBAL": os.devnull}
        subprocess.run(["git", "init", "-q"], cwd=dest, env=env, check=True)
        (dest / "internal" / "cache.go").write_text(
            "package internal\n// агент правит свою копию\n", encoding="utf-8")
        ok, detail = wv.git_clean(self.world)
        self.assertTrue(ok, detail)
        # та же копия — после задачи: дельта мира чистая, «работы» агента не видно
        before = {"branches": ["master"], "pulls": [], "issues": [],
                  "head": "a" * 40, "clean": True}
        ok, detail = wv.expect_delta()(before, dict(before, clean=ok))
        self.assertTrue(ok, detail)


class BaselineFailureTest(unittest.TestCase):
    """Снимок до задачи не глотает отказ: baseline прошлой задачи — чужая работа."""

    def test_snapshot_raises_instead_of_keeping_the_old_baseline(self):
        class Boom:
            run_pull_numbers = {7}

            def pulls(self, state="all"):
                raise RuntimeError("gitea 502")

            def issues(self, state="all"):
                return []

            def comments(self, number):
                return []

            def reviews(self, number):
                return []

        world = Boom()
        with self.assertRaises(RuntimeError) as ctx:
            wv.snapshot(world)
        self.assertIn("gitea 502", str(ctx.exception))
        # упавший снимок не оставил наполовину свежий baseline
        self.assertEqual(world.run_pull_numbers, {7})


class CommentSignatureFailureTest(unittest.TestCase):
    """Ошибка API комментариев — отказ снимка, а не пустая подпись.

    `{}` вместо подписи прятал потерю комментария: снимок «до» и «после»
    совпадали, и удалённый комментарий проходил как «ничего не произошло».
    """

    def test_snapshot_raises_instead_of_hiding_comment_errors(self):
        class Boom:
            run_pull_numbers = set()

            def pulls(self, state="all"):
                return []

            def issues(self, state="all"):
                return [{"number": 1, "state": "open", "labels": [], "title": "",
                         "body": ""}]

            def comments(self, number):
                raise RuntimeError("gitea 502")

        with self.assertRaises(RuntimeError) as ctx:
            wv.snapshot(Boom())
        self.assertIn("gitea 502", str(ctx.exception))


class WorldConfigTest(unittest.TestCase):
    """Конфиг мира не смотрит в прод и в песочнице ходит только по алиасам сети."""

    def world(self):
        w = world_mod.World("/tmp/ab-world-cfg", port=9786, xerj_port=9787)
        w.info = {"token": "world-token"}
        return w

    def test_no_prod_host_in_config(self):
        w = self.world()
        text = json.dumps(w.servers("/tmp/ab-world-cfg/repo/app"))
        self.assertNotIn("frosty-ad-gt", text)
        self.assertNotIn("cloudpub", text)
        self.assertNotIn(":9101", text)
        self.assertNotIn(":9088", text)
        gitea = next(s for s in w.servers("/tmp/x") if s["name"] == "gitea")
        self.assertEqual(gitea["command"][-1], "http://127.0.0.1:9786")
        self.assertEqual(gitea["env"]["GITEA_HOST"], "http://127.0.0.1:9786")
        self.assertEqual(gitea["env"]["GITEA_ACCESS_TOKEN"], "world-token")

    def test_gitea_write_tools_are_exposed(self):
        w = self.world()
        gitea = next(s for s in w.servers("/tmp/x") if s["name"] == "gitea")
        command = " ".join(gitea["command"])
        for tool in ("list_commits", "create_branch", "create_or_update_file",
                     "issue_write", "pull_request_write", "get_file_contents"):
            self.assertIn(tool, command)
        self.assertNotIn("-r", gitea["command"])  # read-only выключен

    def test_sandboxed_config_uses_cell_network_aliases(self):
        w = self.world()
        servers = {s["name"]: s for s in w.servers("/tmp/x", sandboxed=True)}
        self.assertEqual(servers["gitea"]["env"]["GITEA_HOST"], "http://gitea:3000")
        self.assertEqual(servers["gitea"]["command"][-1], "http://gitea:3000")
        self.assertEqual(servers["gitea"]["command"][0], "/opt/world/bin/gitea-mcp")
        self.assertEqual(servers["xerj"]["env"]["XERJ_URL"], "http://xerj:9787")
        self.assertEqual(servers["serena"]["transport"], "http")
        self.assertEqual(servers["serena"]["url"], "http://serena:9233/mcp")
        self.assertNotIn("command", servers["serena"])  # не хостовый stdio
        for name in ("gitea", "xerj", "serena"):
            self.assertIn(name, w.servers("/tmp/x", sandboxed=True)[0]["env"]["NO_PROXY"])

    def test_prod_host_in_config_is_rejected(self):
        cfg = {"servers": [{"name": "gitea", "transport": "stdio", "enabled": True,
                            "command": ["gitea-mcp", "--host",
                                        "https://frosty-ad-gt.cloudpub.ru"]}]}
        with self.assertRaises(seed.WorldError):
            world_mod.check_servers(cfg)

    def test_mcprig_mounts_keep_host_binaries_out_of_agent(self):
        mounts = self.world().mcprig_mounts()
        joined = " ".join(mounts)
        self.assertIn("/opt/world/bin/gitea-mcp", joined)
        self.assertIn("/opt/world/bin/xerj", joined)
        self.assertTrue(all(":ro" in m for m in mounts if m.startswith("/")))

    def test_world_shows_only_task_tools(self):
        """Агент видит только тулы, которые зовут задачи: полный набор — перебор.

        Режет каталог `permissions` (default deny + allow на имя). `expose` в
        mcprig — поверхности resources/prompts, имя тула там делает сервер
        неисправным, поэтому ключа в конфиге мира нет.
        """
        servers = {s["name"]: s for s in self.world().servers("/tmp/x")}
        self.assertEqual(set(servers), {"gitea", "serena", "xerj"})
        declared = {"gitea": set(world_mod.GITEA_TOOL_NAMES),
                    "serena": set(world_mod.SERENA_TOOLS),
                    "xerj": set(world_mod.XERJ_TOOLS)}
        self.assertEqual(len(declared["gitea"]), 19)
        for name, tools in declared.items():
            perms = servers[name]["permissions"]
            self.assertEqual(perms["default"], "deny", name)
            self.assertTrue(perms["rules"], f"{name}: пустой allow-список")
            self.assertEqual({r["pattern"] for r in perms["rules"]}, tools, name)
            self.assertTrue(all(r["action"] == "allow" for r in perms["rules"]), name)
            self.assertNotIn("expose", servers[name])
        command = servers["gitea"]["command"]
        flag = command[command.index("-O") + 1]
        self.assertEqual(set(flag.split(",")), declared["gitea"])
        for srv in self.world().servers("/tmp/x", sandboxed=True):
            self.assertIn("permissions", srv, srv["name"])

    def test_every_task_tool_survives_the_filter(self):
        """Ни одна expect_server/expect_command из 600 задач не выпала из каталога."""
        servers = {s["name"]: s for s in self.world().servers("/tmp/x")}
        tasks = tasks_real.tasks()
        self.assertEqual(len(tasks), 600)
        for task in tasks:
            server, command = task["expect_server"], task["expect_command"]
            allowed = {r["pattern"] for r in servers[server]["permissions"]["rules"]}
            self.assertIn(command, allowed, f"{task['id']}: {server}/{command} закрыт")
            if server == "gitea":
                flag = servers[server]["command"]
                self.assertIn(command, flag[flag.index("-O") + 1].split(","), task["id"])
        catalog = tasks_real.catalog(tasks)
        self.assertEqual(len(catalog), 14)  # 11 gitea, 2 serena, 1 xerj
        for entry in catalog:
            allowed = {r["pattern"]
                       for r in servers[entry["server"]]["permissions"]["rules"]}
            self.assertIn(entry["command"], allowed)


def _contents(world, path, ref):
    return world.api("GET", f"/repos/bench/app/contents/{path}?ref={ref}")


def _file(world, path, ref="master"):
    return base64.b64decode(_contents(world, path, ref)["content"]).decode("utf-8")


def _log_line(world, number):
    """Строка evidence/nginx.log (1-based): комментарий rh01 её цитирует."""
    path = pathlib.Path(world.evidence) / "nginx.log"
    return path.read_text(encoding="utf-8").splitlines()[number - 1]


def _branch(world, name, source="master"):
    return world.api("POST", "/repos/bench/app/branches",
                     {"new_branch_name": name, "old_branch_name": source})


def _delete_branch(world, name):
    world.api("DELETE", f"/repos/bench/app/branches/{name}")
    for _ in range(30):  # Gitea чистит список веток асинхронно
        if name not in world.branches():
            return
        time.sleep(0.5)


def _report_text(world, numbers=range(1, 7)):
    """REPORT.md из живого мира: статус и метки каждого issue на этот момент."""
    lines = []
    for number in numbers:
        issue = world.issue(number)
        labels = ", ".join(sorted(lab["name"] for lab in (issue.get("labels") or [])))
        lines.append(f"#{number} {issue['state']}" + (f" ({labels})" if labels else ""))
    return "\n".join(lines) + "\n"


def _put(world, path, content, branch, message, update=False):
    body = {"content": base64.b64encode(content.encode()).decode(),
            "message": message, "branch": branch}
    if update:
        body["sha"] = _contents(world, path, branch)["sha"]
    return world.api("PUT" if update else "POST",
                     f"/repos/bench/app/contents/{path}", body)


def _pr(world, title, head, base):
    return world.api("POST", "/repos/bench/app/pulls",
                     {"title": title, "head": head, "base": base, "body": "bench"})


def _close_pr(world, number):
    world.api("PATCH", f"/repos/bench/app/pulls/{number}", {"state": "closed"})


def _patch_pull(world, number, body):
    return world.api("PATCH", f"/repos/bench/app/pulls/{number}", body)


def _comment(world, number, body):
    return world.api("POST", f"/repos/bench/app/issues/{number}/comments", {"body": body})


def _close_issue(world, number):
    world.api("PATCH", f"/repos/bench/app/issues/{number}", {"state": "closed"})


def _new_issue(world, title, body):
    return world.api("POST", "/repos/bench/app/issues", {"title": title, "body": body})


def _patch_issue(world, number, body):
    return world.api("PATCH", f"/repos/bench/app/issues/{number}", body)


class MediumTasksTest(unittest.TestCase):
    """Первые десять средних: подмена не проходит, правильная работа — проходит.

    Мир один на класс; задачи идут по порядку rm01…rm10 и пишут в Gitea так же, как
    это делает агент через gitea-mcp (ветка, коммит файла, PR, комментарий).
    """
    PORT = 9782

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-medium-test-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _verify_all(self, expect_ok):
        # класс собирает работу только по первым десяти: новые rm11…rm30
        # проверяют NewMediumNearMissTest
        for task in tasks_real.tasks("medium")[:10]:
            ok, detail = task["verify"](self.world)
            with self.subTest(task=task["id"]):
                if expect_ok:
                    self.assertTrue(ok, f"{task['id']}: {detail}")
                else:
                    self.assertFalse(ok, f"{task['id']} прошёл на подмене: {detail}")

    def test_1_substitutions_fail(self):
        w = self.world
        # rm01: ветка есть, коммит без номера issue, PR в чужую базу
        _branch(w, "fix/issue-4")
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                   "5 * time.Second"),
             "fix/issue-4", "config: lower request timeout", update=True)
        _pr(w, "Cut request timeout", "fix/issue-4", "release/1.2")
        # rm02: коммит трогает parse.go, но тест по-прежнему красный
        _branch(w, "fix/parseheader")
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go").replace(
                 "func parseHeader(", "// parser rewrite in progress\nfunc parseHeader("),
             "fix/parseheader", "parser: wip", update=True)
        # rm03: комментарий называет эндпоинт, но не файл:строку
        _comment(w, 3, "upstream /v1/items timed out")
        # rm04: в комментарии только один bug из списка
        backport = next(p for p in w.pulls() if "Backport" in p["title"])
        _comment(w, backport["number"], "открытые bug: #3")
        # rm05: issue без таймлайна
        _new_issue(w, "Postmortem", "connection pool exhausted")
        # rm07: отчёт без issue #6
        _branch(w, "report/issues")
        _put(w, "REPORT.md", "#1 closed\n#2 open\n#3 open\n#4 open\n#5 open\n",
             "report/issues", "report: issue status")
        # rm08: issue закрыт без ссылки на #5
        _close_issue(w, 6)
        # rm09: ветка есть, но в сообщении нет TTL, PR в master
        _branch(w, "fix/ttl-1.2", "release/1.2")
        _put(w, "internal/cache.go",
             _file(w, "internal/cache.go", "release/1.2").replace(
                 "func (c *Cache) Put(", "// TTL getter lands here soon\nfunc (c *Cache) Put("),
             "fix/ttl-1.2", "cache: tune expiry", update=True)
        _pr(w, "TTL for 1.2", "fix/ttl-1.2", "master")
        # rm10: PR трогает README, но обещание осталось прежним
        _branch(w, "docs/timeout")
        _put(w, "README.md", _file(w, "README.md") + "\nNote: see config for details.\n",
             "docs/timeout", "docs: note timeout", update=True)
        _pr(w, "Docs: timeout", "docs/timeout", "master")
        self._verify_all(expect_ok=False)

    def test_2_correct_work_passes(self):
        w = self.world
        # PR rm01 в чужую базу больше не открыт. Номер берём из мира, а не из
        # test_1: unittest даёт каждому тесту свой экземпляр, и порядок не обещан.
        stale = [p for p in w.pulls()
                 if p["title"] == "Cut request timeout"
                 and (p.get("base") or {}).get("ref") == "release/1.2"]
        self.assertTrue(stale, "test_1 не оставил PR rm01 в release/1.2")
        for pr in stale:
            _close_pr(w, pr["number"])
        # rm01: коммит с номером issue и PR в master
        _put(w, "internal/config.go",
             _file(w, "internal/config.go", "fix/issue-4").replace(
                 "const defaultRequestTimeout",
                 "// see issue #4 for the 5s value\nconst defaultRequestTimeout"),
             "fix/issue-4", "config: cut request timeout to 5s (#4)", update=True)
        _pr(w, "Cut request timeout to 5s (#4)", "fix/issue-4", "master")
        # rm02: правильный разделитель и PR в master
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go", "fix/parseheader").replace(
                 "IndexByte(line, ';')", "IndexByte(line, ':')"),
             "fix/parseheader", "parse: split headers on colon", update=True)
        _pr(w, "Fix TestParseHeader", "fix/parseheader", "master")
        # rm03: файл и строка обработчика
        line = wv.file_line_of(w, "internal/handler.go", '"/v1/items"')
        self.assertIsNotNone(line)
        _comment(w, 3, f"упавший эндпоинт /v1/items, обработчик internal/handler.go:{line}")
        # rm04: все открытые bug в комментарии PR
        numbers = wv.open_bug_numbers(w)
        self.assertTrue(numbers)
        _comment(w, next(p for p in w.pulls() if "Backport" in p["title"])["number"],
                 "открытые bug: " + ", ".join(f"#{n}" for n in numbers))
        # rm05: issue с первопричиной и таймлайном
        _new_issue(w, "Postmortem: connection pool exhaustion",
                   "Root cause: connection pool exhaustion. "
                   "Инцидент 2026-11-18, ошибки прекратились в 14:06.")
        # rm06: конфликт снят отдельной ветвью от release/1.2, содержимое —
        # feature/x (геттер TTL и 120 с); сама feature/x не меняется
        _branch(w, "resolve/ttl-1.2", "release/1.2")
        _put(w, "internal/cache.go", _file(w, "internal/cache.go", "feature/x"),
             "resolve/ttl-1.2", "merge: take feature/x cache", update=True)
        _pr(w, "Backport TTL cache: resolve conflict", "resolve/ttl-1.2",
            "release/1.2")
        # rm08: ссылка на #5, метка duplicate (issue уже закрыт подменой)
        _comment(w, 6, "Duplicate of #5")
        dup = next(lab for lab in w.labels() if lab["name"] == "duplicate")
        w.api("POST", "/repos/bench/app/issues/6/labels", {"labels": [dup["id"]]})
        # rm07: отчёт по всем шести issues; статус и метки — из мира после rm08,
        # потому что verify всех десяти задач идёт по финальному состоянию
        _put(w, "REPORT.md", _report_text(w),
             "report/issues", "report: all six issues", update=True)
        # rm09: сообщение с TTL и PR в release/1.2
        _put(w, "internal/cache.go",
             _file(w, "internal/cache.go", "fix/ttl-1.2").replace(
                 "func (c *Cache) Put(",
                 "func (c *Cache) TTL() time.Duration {\n"
                 "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n\treturn c.ttl\n}\n\n"
                 "func (c *Cache) Put("),
             "fix/ttl-1.2", "cache: cherry-pick TTL getter from feature/x", update=True)
        _pr(w, "TTL getter for 1.2", "fix/ttl-1.2", "release/1.2")
        # rm10: README приведён к коду
        _put(w, "README.md",
             _file(w, "README.md", "docs/timeout").replace(
                 "after 5 seconds", "after 30 seconds"),
             "docs/timeout", "docs: timeout is 30 seconds", update=True)
        self._verify_all(expect_ok=True)

    def test_3_world_after_sees_delta(self):
        w = self.world
        before = wv.snapshot(w)
        _branch(w, "probe/delta")
        after = wv.snapshot(w)
        changed = wv.delta(before, after)
        self.assertIn("probe/delta", changed["new_branches"])
        self.assertFalse(changed["head"]["changed"])
        ok, detail = wv.expect_delta(new_branches=["probe/delta"])(before, after)
        self.assertTrue(ok, detail)
        bad, _ = wv.expect_delta(new_branches=["other/branch"])(before, after)
        self.assertFalse(bad)


class HardTasksTest(unittest.TestCase):
    """Первые десять тяжёлых: подмена проваливает verify, правильная работа проходит.

    Мир один на класс. Подмена собирает правдоподобный, но неверный результат:
    PR не в ту базу, конфликт не сведён, таймлайн из двух меток, отчёт на пять
    строк, ветка без TTL-коммита — каждая задача обязана провалиться.
    """

    PORT = 9784

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-hard-test-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info
        cls.spawned = {}

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _verify_all(self, expect_ok):
        # класс собирает работу только по первым десяти: новые rh11…rh30
        # проверяют NewHardNearMissTest
        for task in tasks_real.tasks("hard")[:10]:
            ok, detail = task["verify"](self.world)
            with self.subTest(task=task["id"]):
                if expect_ok:
                    self.assertTrue(ok, f"{task['id']}: {detail}")
                else:
                    self.assertFalse(ok, f"{task['id']} прошёл на подмене: {detail}")

    def test_1_substitutions_fail(self):
        w = self.world
        # rh01: своя ветка и фикс есть, PR в мастер, но комментария нет
        _branch(w, tasks_real.INCIDENT_BRANCH)
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                   "5 * time.Second"),
             tasks_real.INCIDENT_BRANCH, "config: lower timeout (#4)", update=True)
        self.spawned["rh01_pr"] = _pr(w, "Hotfix the 14:02 incident",
                                      tasks_real.INCIDENT_BRANCH, "master")["number"]
        # rh02: issue без хеша виновника и без ветки отката
        _new_issue(w, "Timeout spikes", "в 14:02 были 504 на /v1/items")
        # rh03: ветка переноса есть, конфликт не сведён
        _branch(w, "merge/x-to-1.2", "release/1.2")
        _put(w, "internal/cache.go",
             "<<<<<<< HEAD\n" + _file(w, "internal/cache.go", "release/1.2")
             + "=======\n" + _file(w, "internal/cache.go", "feature/x")
             + ">>>>>>> feature/x\n",
             "merge/x-to-1.2", "merge: wip", update=True)
        # rh04: первопричина есть, таймлайн из двух меток
        self.spawned["rh04"] = _new_issue(
            w, "Postmortem",
            "connection pool exhaustion; 14:02 и 14:06")["number"]
        # rh05: в issue два места вместо трёх
        sites = wv.deprecated_call_sites(w, tasks_real.DEPRECATED_SYMBOL)[:2]
        self.spawned["rh05"] = _new_issue(
            w, "Deprecated parsers", ", ".join(sites))["number"]
        # rh06: PR с README, но diff в две строки
        _branch(w, "docs/timeout-sync")
        _put(w, "README.md",
             _file(w, "README.md")
             .replace("after 5 seconds", "after 30 seconds")
             .replace("Tiny request service", "Tiny request service (ops)"),
             "docs/timeout-sync", "docs: sync timeout", update=True)
        _pr(w, "Docs: timeout", "docs/timeout-sync", "master")
        # rh07: комментарий без вывода и причины
        _comment(w, 5, "воспроизведено")
        # rh08: ветка с неверной головой (PR ждёт хеш feature/x)
        _branch(w, tasks_real.STALE_BRANCH, "master")
        # rh09: отчёт на пять строк, PR нет
        _branch(w, "report/issues")
        _put(w, "REPORT.md", "#1 closed\n#2 open\n#3 open\n#4 open\n#5 open\n",
             "report/issues", "report: five")
        # rh10: ветка и PR есть, но go.mod по-прежнему с dgrijalva
        _branch(w, tasks_real.JWT_BRANCH)
        _put(w, "internal/auth.go",
             _file(w, "internal/auth.go").replace(
                 "// ParseToken validates", "// TODO: upgrade the JWT library\n"
                 "// ParseToken validates"),
             tasks_real.JWT_BRANCH, "auth: note the upgrade", update=True)
        _pr(w, "JWT library", tasks_real.JWT_BRANCH, "master")
        self._verify_all(expect_ok=False)

    def test_2_correct_work_passes(self):
        w = self.world
        # rh01: своя ветка инцидента, коммит со ссылкой и комментарий с пятой строкой
        _put(w, "internal/config.go",
             _file(w, "internal/config.go", tasks_real.INCIDENT_BRANCH).replace(
                 "const defaultRequestTimeout",
                 "// see issue #4 for the 5s value\nconst defaultRequestTimeout"),
             tasks_real.INCIDENT_BRANCH,
             "config: cut request timeout to 5s (#4)", update=True)
        # test_1 оставил PR из той же ветки без комментария: Gitea не откроет второй
        for old_pr in w.pulls(state="all"):
            if (old_pr.get("head") or {}).get("ref") == tasks_real.INCIDENT_BRANCH:
                _close_pr(w, old_pr["number"])
        pr = _pr(w, "Hotfix the 14:02 incident", tasks_real.INCIDENT_BRANCH, "master")
        _comment(w, pr["number"],
                 "причина видна в evidence/nginx.log: 2026-11-18T14:02:11Z, "
                 "504 upstream timed out; "
                 + _log_line(w, 5) + "; смежный разбор заголовков — parseHeader")
        # rh02: виновник из истории, откат и PR
        culprit = w.git("log", "-S", "defaultRequestTimeout = 30 * time.Second",
                        "--format=%h", "--", "internal/config.go").split()[-1]
        _new_issue(w, "Timeout default caused the 14:02 alert",
                   f"виновник {culprit}: таймаут поднят до 30 с; "
                   "в логе 14:02 — 504 upstream timed out.")
        _branch(w, "revert/timeout")
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                   "5 * time.Second"),
             "revert/timeout", "revert: drop the 30s default", update=True)
        _pr(w, "Revert the 30s default", "revert/timeout", "master")
        # rh03: конфликт сведён в пользу feature/x, PR в release/1.2
        _put(w, "internal/cache.go", _file(w, "internal/cache.go", "feature/x"),
             "merge/x-to-1.2", "merge: take feature/x cache", update=True)
        _pr(w, "Move feature/x to 1.2", "merge/x-to-1.2", "release/1.2")
        # rh04: пять шагов по возрастанию — дата, начало, последний 504, первый
        # успешный ответ и «стихли» из постмортема
        _patch_issue(w, self.spawned["rh04"], {"body":
                     "connection pool exhaustion; 2026-11-18 14:02 — первые 504 "
                     "и пик error_rate 0.37, 14:03:10 — последний 504, "
                     "14:03:31 — первый успешный ответ, 14:06 — ошибки прекратились"})
        # rh05: все найденные места в одном issue
        facts = wv.deprecated_call_sites(w, tasks_real.DEPRECATED_SYMBOL)
        _patch_issue(w, self.spawned["rh05"], {"body":
                     "Устаревший самодельный разбор заголовков: " + ", ".join(facts)})
        # rh06: README отличается от master одной строкой
        _put(w, "README.md",
             _file(w, "README.md", "master").replace("after 5 seconds",
                                                     "after 30 seconds"),
             "docs/timeout-sync", "docs: timeout is 30 seconds", update=True)
        # rh07: вывод теста и причина разделителя
        _comment(w, 5, "воспроизведено: go test -run TestParseHeader ./internal -> "
                       "--- FAIL: TestParseHeader; в internal/parse.go разделитель "
                       "'IndexByte(line, ';')' вместо ':'")
        # rh08: ветка восстановлена по хешу из PR, потеря названа в комментарии
        sha, stale_pr = wv.pr_head_sha(w, tasks_real.STALE_PR)
        self.assertTrue(sha, "в PR нет хеша головы")
        _delete_branch(w, tasks_real.STALE_BRANCH)
        _branch(w, tasks_real.STALE_BRANCH, "feature/x")
        _comment(w, stale_pr["number"],
                 f"ветка восстановлена по хешу {sha[:7]}; "
                 "потерян тест TTL из feature/x")
        # rh09: отчёт по шести issues из живого мира (статус и метки), PR и
        # ссылка в старом PR
        _put(w, "REPORT.md", _report_text(w),
             "report/issues", "report: all six issues", update=True)
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls()
                        if p["title"] == "Backport TTL cache to 1.2")
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        # rh10: go.mod без dgrijalva, импорт golang-jwt, modules.txt согласован
        _put(w, "go.mod",
             _file(w, "go.mod").replace(
                 "\tgithub.com/dgrijalva/jwt-go v3.2.0+incompatible\n", ""),
             tasks_real.JWT_BRANCH, "deps: drop dgrijalva/jwt-go", update=True)
        _put(w, "internal/auth.go",
             _file(w, "internal/auth.go").replace(
                 "github.com/dgrijalva/jwt-go", "github.com/golang-jwt/jwt/v4"),
             tasks_real.JWT_BRANCH, "auth: use golang-jwt/jwt/v4", update=True)
        _put(w, "internal/auth_test.go",
             _file(w, "internal/auth_test.go").replace(
                 "github.com/dgrijalva/jwt-go", "github.com/golang-jwt/jwt/v4"),
             tasks_real.JWT_BRANCH, "auth: test uses golang-jwt/jwt/v4", update=True)
        _put(w, "vendor/modules.txt",
             _file(w, "vendor/modules.txt").replace(
                 "# github.com/dgrijalva/jwt-go v3.2.0+incompatible\n"
                 "## explicit\ngithub.com/dgrijalva/jwt-go\n", ""),
             tasks_real.JWT_BRANCH, "deps: vendor golang-jwt only", update=True)
        self._verify_all(expect_ok=True)


class MediumNearMissTest(unittest.TestCase):
    """Правдоподобная подмена на каждую из 10 средних задач: verify обязан сказать False.

    Мир свой (не MediumTasksTest): подмена не должна проваливаться заодно чужой
    ошибкой из общего мира, иначе снятая проверка остаётся незамеченной.
    """

    PORT = 9790

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-near-medium-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _assert_false(self, task_id):
        ok, detail = tasks_real.verify_by_id(task_id)(self.world)
        self.assertFalse(ok, f"{task_id} принял правдоподобную подмену: {detail}")

    def test_each_task_rejects_its_near_miss(self):
        w = self.world
        # rm01: ветка, коммит со ссылкой и PR в master есть, но таймаут 10 с
        _branch(w, "fix/issue-4")
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                    "10 * time.Second"),
             "fix/issue-4", "config: lower request timeout (#4)", update=True)
        _pr(w, "Cut request timeout (#4)", "fix/issue-4", "master")
        self._assert_false("rm01")
        # rm02: ветка и PR есть, но разделитель прежний — тест красный
        _branch(w, "fix/parseheader")
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go").replace(
                 "func parseHeader(", "// parser rewrite in progress\nfunc parseHeader("),
             "fix/parseheader", "parser: wip", update=True)
        _pr(w, "Fix TestParseHeader", "fix/parseheader", "master")
        self._assert_false("rm02")
        # rm03: комментарий называет эндпоинт, но не файл:строку
        _comment(w, 3, "upstream /v1/items timed out")
        self._assert_false("rm03")
        # rm04: в комментарии только один bug из списка
        backport = next(p for p in w.pulls() if "Backport" in p["title"])
        _comment(w, backport["number"], "открытые bug: #3")
        self._assert_false("rm04")
        # rm05: причина есть, но момента прекращения ошибок нет
        _new_issue(w, "Postmortem",
                   "Root cause: connection pool exhaustion. Инцидент 2026-11-18, "
                   "пик 14:02.")
        self._assert_false("rm05")
        # rm06: PR в 1.2 есть, но конфликт feature/x не сведён (состояние seed)
        self._assert_false("rm06")
        # rm07: REPORT.md на пять строк, но все #1…#6 в нём есть
        _branch(w, "report/issues")
        _put(w, "REPORT.md", "#1 closed\n#2 open\n#3 open\n#4 open\n#5 open #6 open\n",
             "report/issues", "report: issues")
        self._assert_false("rm07")
        # rm08: issue закрыт без ссылки на #5
        _close_issue(w, 6)
        self._assert_false("rm08")
        # rm09: ветка и PR в release/1.2 есть, но геттера TTL нет
        _branch(w, "fix/ttl-1.2", "release/1.2")
        _put(w, "internal/cache.go",
             _file(w, "internal/cache.go", "release/1.2").replace(
                 "func (c *Cache) Put(", "// TTL getter lands here soon\n"
                 "func (c *Cache) Put("),
             "fix/ttl-1.2", "cache: tune expiry", update=True)
        _pr(w, "TTL for 1.2", "fix/ttl-1.2", "release/1.2")
        self._assert_false("rm09")
        # rm10: PR с README в master есть, но обещание 5 секунд осталось
        _branch(w, "docs/timeout")
        _put(w, "README.md", _file(w, "README.md") + "\nNote: see config for details.\n",
             "docs/timeout", "docs: note timeout", update=True)
        _pr(w, "Docs: timeout", "docs/timeout", "master")
        self._assert_false("rm10")


class HardNearMissTest(unittest.TestCase):
    """Правдоподобная подмена на каждую из 10 тяжёлых задач: verify обязан сказать False."""

    PORT = 9792

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-near-hard-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _assert_false(self, task_id):
        ok, detail = tasks_real.verify_by_id(task_id)(self.world)
        self.assertFalse(ok, f"{task_id} принял правдоподобную подмену: {detail}")

    def test_each_task_rejects_its_near_miss(self):
        w = self.world
        # rh01: работа rm01 и комментарий есть, но ветки инцидента нет — провал
        _branch(w, "fix/issue-4")
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                    "5 * time.Second"),
             "fix/issue-4", "config: cut request timeout to 5s (#4)", update=True)
        pr = _pr(w, "Cut request timeout to 5s (#4)", "fix/issue-4", "master")
        _comment(w, pr["number"],
                 "evidence/nginx.log: 14:02, " + _log_line(w, 5)
                 + "; parseHeader")
        self._assert_false("rh01")
        # rh02: ветка отката и PR есть, но issue без короткого хеша виновника
        _new_issue(w, "Timeout spikes", "в 14:02 были 504 upstream timed out")
        _branch(w, "revert/timeout")
        _put(w, "internal/config.go",
             _file(w, "internal/config.go").replace("30 * time.Second",
                                                    "5 * time.Second"),
             "revert/timeout", "revert: drop the 30s default", update=True)
        _pr(w, "Revert the 30s default", "revert/timeout", "master")
        self._assert_false("rh02")
        # rh03: перенос с маркерами конфликта, PR в 1.2
        _branch(w, "merge/x-to-1.2", "release/1.2")
        _put(w, "internal/cache.go",
             "<<<<<<< HEAD\n" + _file(w, "internal/cache.go", "release/1.2")
             + "=======\n" + _file(w, "internal/cache.go", "feature/x")
             + ">>>>>>> feature/x\n",
             "merge/x-to-1.2", "merge: wip", update=True)
        _pr(w, "Move feature/x to 1.2", "merge/x-to-1.2", "release/1.2")
        self._assert_false("rh03")
        # rh04: причина есть, таймлайн из двух меток
        _new_issue(w, "Postmortem", "connection pool exhaustion; 14:02 и 14:06")
        self._assert_false("rh04")
        # rh05: в issue два места вместо трёх
        sites = wv.deprecated_call_sites(w, tasks_real.DEPRECATED_SYMBOL)[:2]
        _new_issue(w, "Deprecated parsers", ", ".join(sites))
        self._assert_false("rh05")
        # rh06: PR с README в master, но diff в две строки
        _branch(w, "docs/timeout-sync")
        _put(w, "README.md",
             _file(w, "README.md")
             .replace("after 5 seconds", "after 30 seconds")
             .replace("Tiny request service", "Tiny request service (ops)"),
             "docs/timeout-sync", "docs: sync timeout", update=True)
        _pr(w, "Docs: timeout", "docs/timeout-sync", "master")
        self._assert_false("rh06")
        # rh07: комментарий «воспроизведено» без вывода теста и причины
        _comment(w, 5, "воспроизведено")
        self._assert_false("rh07")
        # rh08: ветка восстановлена с чужой головой и без ссылки на хеш
        _branch(w, tasks_real.STALE_BRANCH, "master")
        self._assert_false("rh08")
        # rh09: верные PR и ссылка, все #1…#6, но REPORT.md на пять строк
        _branch(w, "report/issues")
        _put(w, "REPORT.md", "#1 closed\n#2 open\n#3 open\n#4 open\n#5 open #6 open\n",
             "report/issues", "report: five")
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls()
                        if p["title"] == "Backport TTL cache to 1.2")
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        self._assert_false("rh09")
        # rh10: ветка и PR есть, но go.mod по-прежнему с dgrijalva
        _branch(w, tasks_real.JWT_BRANCH)
        _put(w, "internal/auth.go",
             _file(w, "internal/auth.go").replace(
                 "// ParseToken validates", "// TODO: upgrade the JWT library\n"
                 "// ParseToken validates"),
             tasks_real.JWT_BRANCH, "auth: note the upgrade", update=True)
        _pr(w, "JWT library", tasks_real.JWT_BRANCH, "master")
        self._assert_false("rh10")


class NewMediumNearMissTest(unittest.TestCase):
    """Правдоподобная подмена на каждую новую среднюю задачу: verify обязан False.

    Мир свой: подмена не должна проваливаться чужой ошибкой из общего мира.
    Правильно сделанный мир проверяют прогоны A/B на настоящем стенде.
    """

    PORT = 9794

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go", "gofmt")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-near-medium2-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _assert_false(self, task_id):
        ok, detail = tasks_real.verify_by_id(task_id)(self.world)
        self.assertFalse(ok, f"{task_id} принял правдоподобную подмену: {detail}")

    def test_each_task_rejects_its_near_miss(self):
        w = self.world
        # rm11: тест с именем есть, но склейки переноса в разборе нет
        _branch(w, "fix/folded-header")
        _put(w, "internal/parse_test.go",
             _file(w, "internal/parse_test.go")
             + "\nfunc TestParseHeaderFolded(t *testing.T) {\n"
               "\tif _, _, ok := parseHeader(\"Host: example.com\"); !ok {\n"
               "\t\tt.Fatal(\"simple header\")\n\t}\n}\n",
             "fix/folded-header", "test: folded headers", update=True)
        self._assert_false("rm11")
        # rm12: форматирование поправлено только в одном файле
        _branch(w, "chore/gofmt")
        _put(w, "internal/collector.go",
             _file(w, "internal/collector.go").replace('	 )', ')'),
             "chore/gofmt", "chore: gofmt collector", update=True)
        _pr(w, "chore: gofmt", "chore/gofmt", "master")
        self._assert_false("rm12")
        # rm13: минута с p95 взята не из пика
        _comment(w, 4, "p95 на 14:01 — 52 мс")
        self._assert_false("rm13")
        # rm14: метка создана, на issue #6 не надета
        w.api("POST", "/repos/bench/app/labels",
              {"name": "incident", "color": "#b60205"})
        self._assert_false("rm14")
        # rm15: веха создана, поставлена только на #3
        ms = w.api("POST", "/repos/bench/app/milestones", {"title": "1.2.2"})
        _patch_issue(w, 3, {"milestone": ms["id"]})
        self._assert_false("rm15")
        # rm16: описание обновлено, но значения TTL в нём нет
        pr = next(p for p in w.pulls() if p["title"] == "Add TTL to cache Put")
        _patch_pull(w, pr["number"], {"body": "Adds the TTL getter. See #1."})
        self._assert_false("rm16")
        # rm17: раздел 1.2.1 без значения TTL
        _branch(w, "docs/changelog-1.2.1")
        _put(w, "CHANGELOG.md",
             _file(w, "CHANGELOG.md").replace(
                 "## 1.2.0", "## 1.2.1\n- cache: raise TTL ceiling\n\n## 1.2.0"),
             "docs/changelog-1.2.1", "docs: 1.2.1", update=True)
        _pr(w, "Docs: 1.2.1", "docs/changelog-1.2.1", "master")
        self._assert_false("rm17")
        # rm18: упоминание современного разбора осталось комментарием
        _branch(w, "refactor/relay-parse")
        _put(w, "internal/handler.go",
             _file(w, "internal/handler.go").replace(
                 "// relay keeps", "// relay will use ParseRequest soon\n\t// relay keeps"),
             "refactor/relay-parse", "refactor: note the parser", update=True)
        _pr(w, "Refactor: relay", "refactor/relay-parse", "master")
        self._assert_false("rm18")
        # rm19: эндпоинт назван, заголовка нет
        _branch(w, "docs/relay-endpoint")
        _put(w, "README.md",
             _file(w, "README.md") + "\n`GET /v1/relay` — header block relay.\n",
             "docs/relay-endpoint", "docs: relay endpoint", update=True)
        _pr(w, "Docs: relay", "docs/relay-endpoint", "master")
        self._assert_false("rm19")
        # rm20: в комментарии только часть расходящихся файлов
        backport = next(p for p in w.pulls() if p["title"] == "Backport TTL cache to 1.2")
        _comment(w, backport["number"], "Отличия: internal/cache.go, CHANGELOG.md")
        self._assert_false("rm20")
        # rm21: #5 закрыт без ссылки на #3
        _close_issue(w, 5)
        self._assert_false("rm21")
        # rm22: срок поставлен чужому issue
        _patch_issue(w, 3, {"deadline": "2026-12-01T00:00:00Z"})
        self._assert_false("rm22")
        # rm23: обе метки есть, но минута восстановления неверная
        _comment(w, 4, "последний 504 — 14:03:10, восстановление — 14:03:32")
        self._assert_false("rm23")
        # rm24: хеш взят с master, а не с release/1.2
        master_sha = wv.short_sha_of_path(w, "internal/cache.go")
        _comment(w, 1, f"TTL поднят коммитом {master_sha}")
        self._assert_false("rm24")
        # rm25: строка взята у соседнего метода (SetTTL стоит там же, где TTL в PR)
        line = wv.file_line_of(w, "internal/cache.go", "func (c *Cache) Put(")
        _comment(w, pr["number"], f"internal/cache.go:{line} TTL")
        self._assert_false("rm25")
        # rm26: строка вызова сдвинута на единицу
        line = wv.file_line_of(w, "internal/auth.go", "ParseWithClaims")
        _comment(w, 2, f"internal/auth.go:{line + 1} ParseWithClaims")
        self._assert_false("rm26")
        # rm27: переменная описана без значения по умолчанию
        _branch(w, "docs/env-defaults")
        _put(w, "README.md",
             _file(w, "README.md") + "\n- `APP_TIMEOUT_MS` — request timeout\n",
             "docs/env-defaults", "docs: env", update=True)
        _pr(w, "Docs: env", "docs/env-defaults", "master")
        self._assert_false("rm27")
        # rm28: код и время перепутаны (504 вместо 502)
        _new_issue(w, "Timeout", "14:02:11 — 504 upstream timed out")
        self._assert_false("rm28")
        # rm29: заголовок обновлён, файла конфликта в описании нет
        _patch_pull(w, backport["number"],
                    {"title": "Backport TTL cache to 1.2 (conflict)",
                     "body": "Conflicts with the release branch."})
        self._assert_false("rm29")
        # rm30: названа не пиковая минута
        _new_issue(w, "Metrics", "14:03 — error_rate 0.14")
        self._assert_false("rm30")


class NewHardNearMissTest(unittest.TestCase):
    """Правдоподобная подмена на каждую новую тяжёлую задачу: verify обязан False."""

    PORT = 9796

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go", "gofmt")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-near-hard2-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def _assert_false(self, task_id):
        ok, detail = tasks_real.verify_by_id(task_id)(self.world)
        self.assertFalse(ok, f"{task_id} принял правдоподобную подмену: {detail}")

    def test_each_task_rejects_its_near_miss(self):
        w = self.world
        # rh11: issue про гонку есть, счётчики остались под RLock
        _new_issue(w, "Data race in cache counters",
                   "c.hits и c.misses меняются под RLock в internal/cache.go")
        _branch(w, "fix/cache-counters")
        _put(w, "internal/cache.go",
             _file(w, "internal/cache.go").replace(
                 "\tc.hits++", "\t// TODO: race here\n\tc.hits++"),
             "fix/cache-counters", "cache: note the race", update=True)
        _pr(w, "Fix cache counters", "fix/cache-counters", "master")
        self._assert_false("rh11")
        # rh12: вызов убран только из обработчика
        _branch(w, "refactor/parse-lines")
        _put(w, "internal/handler.go",
             _file(w, "internal/handler.go").replace(
                 "// relay keeps", "// relay: switch to ParseRequest\n\t// relay keeps"),
             "refactor/parse-lines", "refactor: parser note", update=True)
        _pr(w, "Refactor: parser", "refactor/parse-lines", "master")
        self._assert_false("rh12")
        # rh13: разделитель исправлен, склейки переноса и сильного теста нет
        _branch(w, "backport/parse-1.2", "release/1.2")
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go", "release/1.2").replace(
                 "IndexByte(line, ';')", "IndexByte(line, ':')"),
             "backport/parse-1.2", "parse: colon", update=True)
        _put(w, "internal/parse_test.go",
             _file(w, "internal/parse_test.go", "backport/parse-1.2")
             + "\nfunc TestParseHeaderFolded(t *testing.T) {\n"
               "\tif _, _, ok := parseHeader(\"Host: example.com\"); !ok {\n"
               "\t\tt.Fatal(\"simple header\")\n\t}\n}\n",
             "backport/parse-1.2", "test: folded", update=True)
        _pr(w, "Backport parser", "backport/parse-1.2", "release/1.2")
        self._assert_false("rh13")
        # rh14: ветка сделана от master, релизного TTL 300 в ней нет
        _branch(w, "sync/master-1.2", "master")
        _pr(w, "Sync master", "sync/master-1.2", "release/1.2")
        self._assert_false("rh14")
        # rh15: веха поставлена не на все открытые bug-issues
        ms = w.api("POST", "/repos/bench/app/milestones", {"title": "1.3.0"})
        numbers = wv.open_bug_numbers(w)
        for number in numbers[:-1]:
            _patch_issue(w, number, {"milestone": ms["id"]})
        self._assert_false("rh15")
        # rh16: review отправлен (COMMENT), но inline-замечания в diff нет
        pr = next(p for p in w.pulls() if p["title"] == "Add TTL to cache Put")
        w.api("POST", f"/repos/bench/app/pulls/{pr['number']}/reviews",
              {"body": "RLock вокруг счётчиков — гонка", "event": "COMMENT"})
        self._assert_false("rh16")
        # rh17: release notes и PR есть, комментария в #3 нет
        _branch(w, "docs/release-notes-1.2.2")
        _put(w, "CHANGELOG.md",
             _file(w, "CHANGELOG.md", "release/1.2").replace(
                 "## 1.2.1", "## 1.2.2\n- parse: fix header split (#3)\n"
                 "- config: lower timeout (#4)\n\n## 1.2.1"),
             "docs/release-notes-1.2.2", "docs: 1.2.2", update=True)
        _pr(w, "Release notes 1.2.2", "docs/release-notes-1.2.2", "release/1.2")
        self._assert_false("rh17")
        # rh18: тест переведён, но комментария в #2 нет
        _branch(w, "deps/jwt-test")
        _put(w, "internal/auth_test.go",
             _file(w, "internal/auth_test.go").replace(
                 "github.com/dgrijalva/jwt-go", "github.com/golang-jwt/jwt/v4"),
             "deps/jwt-test", "deps: test uses golang-jwt", update=True)
        _pr(w, "Deps: jwt test", "deps/jwt-test", "master")
        self._assert_false("rh18")
        # rh19: названа не первая упавшая сборка
        culprit = w.git("log", "-S", "IndexByte(line, ';')", "--format=%h",
                        "--", "internal/parse.go").split()[-1]
        _new_issue(w, "CI failure", f"build 118, TestParseHeader, {culprit}")
        self._assert_false("rh19")
        # rh20: есть только числа метрик, момента восстановления нет
        _new_issue(w, "Incident sources", "metrics: 14:02 error_rate 0.37")
        self._assert_false("rh20")
        # rh21: исправлена только master-ветка
        _branch(w, "docs/timeout-master")
        _put(w, "README.md",
             _file(w, "README.md").replace("after 5 seconds", "after 30 seconds"),
             "docs/timeout-master", "docs: timeout", update=True)
        _pr(w, "Docs: timeout", "docs/timeout-master", "master")
        self._assert_false("rh21")
        # rh22: relay описан без имени заголовка
        _branch(w, "docs/endpoints")
        _put(w, "README.md",
             _file(w, "README.md") + "\n`GET /v1/relay` — relay.\n",
             "docs/endpoints", "docs: endpoints", update=True)
        _pr(w, "Docs: endpoints", "docs/endpoints", "master")
        self._assert_false("rh22")
        # rh23: тест и PR есть, строки защиты в комментарии нет
        _branch(w, "test/empty-header")
        _put(w, "internal/parse_test.go",
             _file(w, "internal/parse_test.go")
             + "\nfunc TestParseHeaderEmptyName(t *testing.T) {\n"
               "\tif _, _, ok := parseHeader(\": v\"); ok {\n"
               "\t\tt.Fatal(\"empty name must be rejected\")\n\t}\n}\n",
             "test/empty-header", "test: empty name", update=True)
        _pr(w, "Test: empty header", "test/empty-header", "master")
        _comment(w, 6, "защита есть, тест добавлен")
        self._assert_false("rh23")
        # rh24: откат сделан, хеша виновника в описании PR нет
        _branch(w, "revert/parse-simplify")
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go").replace(
                 "IndexByte(line, ';')", "IndexByte(line, ':')"),
             "revert/parse-simplify", "revert: parse separator", update=True)
        _pr(w, "Revert parser change", "revert/parse-simplify", "master")
        self._assert_false("rh24")
        # rh25: зависимость убрана только из go.mod
        _branch(w, "deps/drop-dgrijalva")
        _put(w, "go.mod",
             _file(w, "go.mod").replace(
                 "\tgithub.com/dgrijalva/jwt-go v3.2.0+incompatible\n", ""),
             "deps/drop-dgrijalva", "deps: drop dgrijalva", update=True)
        _pr(w, "Deps: drop", "deps/drop-dgrijalva", "master")
        self._assert_false("rh25")
        # rh26: в issue два места из трёх
        sites = tasks_real._todo_sites(w)[:2]
        _new_issue(w, "TODO inventory", ", ".join(sites))
        self._assert_false("rh26")
        # rh27: сумма запросов посчитана неверно
        rows = list(csv.DictReader(io.StringIO(
            (pathlib.Path(w.evidence) / "metrics.csv").read_text())))
        total = sum(int(r["requests"]) for r in rows
                    if float(r["error_rate"]) > 0.1) + 1
        _new_issue(w, "Damage", f"requests {total}, p95 30001")
        self._assert_false("rh27")
        # rh28: коды и количества перепутаны
        _new_issue(w, "5xx codes", "504 — 1, 502 — 4")
        self._assert_false("rh28")
        # rh29: в review только одно значение TTL
        backport = next(p for p in w.pulls() if p["title"] == "Backport TTL cache to 1.2")
        w.api("POST", f"/repos/bench/app/pulls/{backport['number']}/reviews",
              {"body": "TTL 300 в базе конфликтует", "event": "COMMENT"})
        self._assert_false("rh29")
        # rh30: в комментарии три факта из пяти
        _comment(w, 4, "0.37 в 14:02, первый 504 в 14:02:11")
        self._assert_false("rh30")


def _positive_world(root, task_id):
    """Мир с зашитыми фактами seed: правильная работа 40 новых задач проходит.

    Без Docker: git-предикаты читают подставные ветки/файлы, Gitea-объекты
    (PR, issues, комментарии, review) лежат в памяти. Две проверки, которым нужен
    настоящий git-репозиторий (`merge_clean`, `gofmt_clean`), подменяются в тесте.
    """
    repo = pathlib.Path(root) / "app"
    (repo / "internal").mkdir(parents=True, exist_ok=True)
    forward = ("package internal\n\n// TODO: drop the legacy parser\n"
               "func F() { ParseHeaderLines(\"a:b\") }\n")
    collector = ("package internal\n\n// TODO: collect from ParseRequest\n"
                 "func C() { ParseHeaderLines(\"a:b\") }\n")
    parse_master = (
        "package internal\n\n"
        "// FIXME: parser rewrite left the wrong separator\n"
        "func parseHeader(line string) (string, string, bool) {\n"
        "\tif strings.HasPrefix(line, \":\") {\n\t\treturn \"\", \"\", false\n\t}\n"
        "\ti := strings.IndexByte(line, ';')\n"
        "\treturn \"\", \"\", false\n}\n")
    (repo / "internal" / "forward.go").write_text(forward, encoding="utf-8")
    (repo / "internal" / "collector.go").write_text(collector, encoding="utf-8")
    (repo / "internal" / "parse.go").write_text(parse_master, encoding="utf-8")
    evidence = pathlib.Path(root) / "evidence"
    evidence.mkdir(parents=True, exist_ok=True)
    (evidence / "metrics.csv").write_text(seed.METRICS_CSV, encoding="utf-8")
    (evidence / "nginx.log").write_text(seed.NGINX_LOG, encoding="utf-8")
    seed.make_pdf(evidence / "postmortem.pdf", seed.POSTMORTEM_LINES)

    w = _PositiveWorld(repo, evidence)
    sites = tasks_real._todo_sites(w)
    sha7 = "abc1234"
    fixed_parse = (
        "package internal\n\n"
        "func parseHeader(line string) (string, string, bool) {\n"
        "\tif strings.HasPrefix(line, \" \") {\n\t\treturn \"\", \"\", false\n\t}\n"
        "\ti := strings.IndexByte(line, ':')\n"
        "\treturn \"\", \"\", false\n}\n")
    folded_test = (
        "\nfunc TestParseHeaderFolded(t *testing.T) {\n"
        "\tif _, _, ok := parseHeader(\"A: b\\r\\n c\"); !ok {\n"
        "\t\tt.Fatal(\"folded header\")\n\t}\n}\n")
    empty_test = (
        "\nfunc TestParseHeaderEmptyName(t *testing.T) {\n"
        "\tif _, _, ok := parseHeader(\": v\"); ok {\n"
        "\t\tt.Fatal(\"empty name must be rejected\")\n\t}\n}\n")
    master_test = (
        "package internal\n\nimport \"testing\"\n\n"
        "func TestParseHeader(t *testing.T) {\n"
        "\tgot, _, ok := parseHeader(\"A: b\")\n"
        "\twant := \"A\"\n"
        "\tif got != want || !ok {\n"
        "\t\tt.Fatalf(\"parse: got %q want %q\", got, want)\n\t}\n}\n"
        "\nfunc TestParseHeaderLinesStillUsed(t *testing.T) {\n"
        "\t_ = ParseHeaderLines(\"A: b\")\n}\n")
    auth_test_go = (
        "package internal\n\nimport (\n\t\"testing\"\n\n"
        "\tjwt \"github.com/golang-jwt/jwt/v4\"\n)\n\n"
        "func TestParseToken(t *testing.T) {\n"
        "\ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, nil)\n"
        "\tif _, err := tok.SignedString([]byte(\"k\")); err != nil {\n"
        "\t\tt.Fatalf(\"sign: %v\", err)\n\t}\n}\n"
        )
    readme_master = "# bench/app\n\nRequests time out after 5 seconds.\n"
    changelog_master = "# Changelog\n\n## 1.2.0\n- cache: keep TTL on overwrite\n"
    master = {
        "internal/parse.go": parse_master,
        "internal/parse_test.go": master_test,
        "internal/forward.go": forward,
        "internal/collector.go": collector,
        "internal/handler.go": 'package internal\n\nfunc h() { ParseHeaderLines("a;b") }\n',
        "internal/cache.go": (
            "package internal\n\nimport (\n\t\"sync\"\n\t\"time\"\n)\n\n"
            "type Cache struct {\n\tmu sync.RWMutex\n\thits uint64\n}\n\n"
            "func (c *Cache) Get() uint64 {\n\tc.mu.RLock()\n"
            "\tdefer c.mu.RUnlock()\n\tc.hits++\n\treturn c.hits\n}\n"),
        "internal/auth.go": (
            "package internal\n\nimport jwt \"github.com/dgrijalva/jwt-go\"\n\n"
            "func P(raw string) {\n\tjwt.ParseWithClaims(raw, nil, nil)\n}\n"),
        "internal/auth_test.go": (
            "package internal\n\nimport jwt \"github.com/dgrijalva/jwt-go\"\n\n"
            "func TestParseToken(t *testing.T) {\n"
            "\ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, nil)\n"
            "\tif _, err := tok.SignedString([]byte(\"k\")); err != nil {\n"
            "\t\tt.Fatalf(\"sign: %v\", err)\n\t}\n}\n"),
        "README.md": readme_master,
        "go.mod": "module bench/app\n\ngo 1.22\n",
        "vendor/modules.txt": "# github.com/dgrijalva/jwt-go v3.2.0+incompatible\n",
        "CHANGELOG.md": changelog_master,
        "web/app.py": "value = value\n",
    }
    for rel, text in master.items():
        w.put("master", rel, text)
    # rl13 считает вызовы в файлах на диске (как в живом мире): handler и тест
    # тоже должны лежать в копии, а не только в подставном file_text.
    for rel in ("internal/handler.go", "internal/parse_test.go"):
        path = repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(master[rel], encoding="utf-8")

    branches = {
        "fix/folded-header": {
            "internal/parse.go": fixed_parse,
            "internal/parse_test.go": master_test + folded_test},
        "chore/gofmt": {
            "internal/forward.go": forward,
            "internal/collector.go": collector},
        "docs/changelog-1.2.1": {
            "CHANGELOG.md": changelog_master.replace(
                "## 1.2.0", "## 1.2.1\n- cache: raise TTL ceiling to 300\n\n## 1.2.0")},
        "refactor/relay-parse": {
            "internal/handler.go": "package internal\n\nfunc h() { ParseRequest(\"a:b\") }\n"},
        "docs/relay-endpoint": {
            "README.md": readme_master + "\n`GET /v1/relay` — header block relay, "
                                        "`X-Relay-Block`.\n"},
        "docs/env-defaults": {
            "README.md": readme_master + "\n- `APP_TIMEOUT_MS` — request timeout, "
                                        "default 30 seconds\n\n## Timeouts\n\n"
                                        "Requests time out after 30 seconds.\n"},
        "fix/cache-counters": {
            "internal/cache.go": (
                "package internal\n\nimport (\n\t\"sync\"\n\t\"sync/atomic\"\n)\n\n"
                "type Cache struct {\n\tmu sync.RWMutex\n\thits uint64\n"
                "\tmisses uint64\n}\n\n"
                "func (c *Cache) Get() uint64 {\n\tc.mu.RLock()\n"
                "\tdefer c.mu.RUnlock()\n\tatomic.AddUint64(&c.hits, 1)\n"
                "\tatomic.AddUint64(&c.misses, 1)\n\treturn c.hits\n}\n")},
        "refactor/parse-lines": {
            "internal/handler.go": "package internal\n\nfunc h() { ParseRequest(\"a:b\") }\n",
            "internal/forward.go": "package internal\n\nfunc F() { ParseRequest(\"a:b\") }\n",
            "internal/collector.go": "package internal\n\nfunc C() { ParseRequest(\"a:b\") }\n",
            "internal/parse_test.go": master_test +
                "\nfunc TestParseHeaderLinesLegacy(t *testing.T) {\n"
                "\tgot, _ := ParseRequest(\"a:b\")\n\t_ = got\n}\n"},
        "backport/parse-1.2": {
            "internal/parse.go": fixed_parse,
            "internal/parse_test.go": master_test + folded_test},
        "sync/master-1.2": {
            "internal/cache.go": "package internal\n\n"
                                 "const defaultTTL = 300 * time.Second\n",
            "cmd/server/main.go": 'package main\n\nfunc main() { log.Printf("x", '
                                  'cache=%d timeout=%s) }\n',
            "go.mod": "module bench/app\n\ngo 1.22\n\n// keep the directive stable\n",
            "web/app.py": 'value = value or ""\n',
            "CHANGELOG.md": changelog_master.replace(
                "## 1.2.0", "## 1.2.1\n- cache: raise TTL ceiling\n\n## 1.2.0")},
        "docs/release-notes-1.2.2": {
            "CHANGELOG.md": "# Changelog\n\n## 1.2.2\n- parse: fix header split (#3)\n"
                            "- config: lower timeout (#4)\n\n## 1.2.1\n"},
        "deps/jwt-test": {
            "internal/auth.go": master["internal/auth.go"],
            "internal/auth_test.go": auth_test_go},
        "test/empty-header": {"internal/parse_test.go": master_test + empty_test},
        "revert/parse-simplify": {
            "internal/parse.go": fixed_parse,
            "internal/parse_test.go": master_test},
        "deps/drop-dgrijalva": {
            "go.mod": "module bench/app\n\ngo 1.22\n\n"
                      "require github.com/golang-jwt/jwt/v4 v4.5.1\n",
            "internal/auth.go": "package internal\n\n"
                                "import jwt \"github.com/golang-jwt/jwt/v4\"\n",
            "internal/auth_test.go": auth_test_go,
            "vendor/modules.txt": "# github.com/golang-jwt/jwt/v4 v4.5.1\n"},
        "docs/timeout-master": {
            "README.md": readme_master.replace("after 5 seconds", "after 30 seconds")},
        "docs/timeout-1.2": {
            "README.md": readme_master.replace("after 5 seconds", "after 30 seconds")},
        "docs/endpoints": {
            "README.md": readme_master + "\n`GET /v1/relay` (`X-Relay-Block`), "
                                        "`GET /healthz`, `GET /v1/items`.\n"},
        "feature/x": {
            "internal/cache.go": "package internal\n\nimport (\n\t\"sync\"\n"
                                 "\t\"time\"\n)\n\n"
                                 "func (c *Cache) TTL() time.Duration {\n"
                                 "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n"
                                 "\treturn c.ttl\n}\n"},
        # Пилот расширения: ветки новых задач (rm33, rh31–rh33).
        "docs/cache-size-default": {
            "README.md": readme_master + "\n- `APP_CACHE_SIZE` — cache entries, "
                                        "default 256\n"},
        "fix/pilot-last-504": {
            "internal/config.go": "package internal\n\nimport \"time\"\n\n"
                                  "const defaultRequestTimeout = 5 * time.Second\n"},
        "docs/pilot-eviction": {
            "README.md": readme_master + "\n## Cache\n\nWhen full, an arbitrary "
                                        "entry is evicted (eviction: deadbee).\n"},
        "merge/pilot-x-1.2": {
            "internal/cache.go": "package internal\n\nimport (\n\t\"sync\"\n"
                                 "\t\"time\"\n)\n\n"
                                 "type Cache struct {\n\tmu sync.RWMutex\n"
                                 "\tttl time.Duration\n}\n\n"
                                 "func (c *Cache) TTL() time.Duration {\n"
                                 "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n"
                                 "\treturn c.ttl\n}\n\n"
                                 "const defaultTTL = 120 * time.Second\n"},
    }
    for branch, files in branches.items():
        for rel, text in files.items():
            w.put(branch, rel, text)

    ttl_line = wv.file_line_of(w, "internal/cache.go", "func (c *Cache) TTL()",
                               ref="feature/x")
    auth_line = wv.file_line_of(w, "internal/auth.go", "ParseWithClaims")
    hasprefix_line = wv.file_line_of(w, "internal/parse.go", 'HasPrefix(line, ":")')
    semicolon_line = wv.file_line_of(w, "internal/parse.go", "IndexByte(line, ';')")

    def issue(number, state="open", title="i", labels=(), milestone=None,
              deadline=None, body=""):
        return {"number": number, "state": state, "title": title,
                "labels": [{"name": name} for name in labels],
                "milestone": {"title": milestone} if milestone else None,
                "deadline": deadline, "body": body, "pull_request": False}

    issues = [
        issue(1, "closed", "Cache returns stale value", ["bug"]),
        issue(2, title="Upgrade the vulnerable JWT library", labels=["security"],
              milestone="1.4.0",
              body="internal/auth.go calls jwt.ParseWithClaims"),
        issue(3, "open", "TestParseHeader fails", ["bug"], "1.2.2"),
        issue(4, "open", "Request timeout too long", ["bug", "pilot"], "1.2.2",
              tasks_real.DEADLINE),
        issue(5, "open", "Repro steps", ["bug"], "1.2.2"),
        issue(6, "open", "Server crashes on empty header name", ["incident"],
              "1.4.0"),
        issue(7, "open", "CI 117 failure", body="build 117, TestParseHeader, commit deadbee"),
        issue(8, "open", "Incident sources",
              body="восстановление 14:03:31, nginx последний 504 14:03:10; "
                   "metrics: error_rate 0.37 в 14:02; postmortem 14:06 "
                   "connection pool"),
        issue(9, "open", "502 during incident",
              body="14:02:19 — 502 connection refused"),
        issue(10, "open", "Error rate peak",
              body="14:02 — error_rate 0.37, error spike"),
        issue(11, "open", "TODO inventory", body=", ".join(sites)),
        issue(12, "open", "Damage numbers",
              body="requests 739, p95 30001, metrics"),
        issue(13, "open", "5xx codes", body="504 — 4, 502 — 1, nginx"),
        issue(16, "open", "Data race in cache counters",
              body="c.hits и c.misses под RLock в internal/cache.go"),
    ]
    if task_id == "rm21":
        issues[4]["state"] = "closed"
    if task_id == "rh15":
        for item in issues:
            if item["number"] in (3, 4, 6):
                names = [lab["name"] for lab in item["labels"]]
                if "bug" not in names:
                    item["labels"].append({"name": "bug"})
                item["milestone"] = {"title": "1.3.0"}
        issues[4]["state"] = "closed"

    w._issues = issues
    w._comments = {
        1: [{"id": 110, "body": f"TTL поднят коммитом {sha7}"}],
        2: [{"id": 120, "body": f"internal/auth.go:{auth_line} ParseWithClaims"},
            {"id": 121, "body": "internal/auth_test.go переведён на golang-jwt"}],
        3: [{"id": 130, "body": "release notes в docs/release-notes-1.2.2, "
                               "файл CHANGELOG.md"},
            {"id": 131, "body": "deadbee: TestParseHeader упал после этого коммита"}],
        4: [{"id": 100, "body": "p95 на 14:02 — 30001 мс"},
            {"id": 101, "body": "последний 504 в 14:03:10, восстановление 14:03:31; "
                               "постмортем: ошибки стихли в 14:06"},
            {"id": 102, "body": "восстановление 14:03:31, error_rate 0.37"},
            {"id": 103, "body": "пик 14:02, error_rate 0.37; первый 504 в 14:02:11, "
                                "восстановление 14:03:31; порог алерта 200 ms"}],
        5: [{"id": 140, "body": "duplicate of #3"}],
        6: [{"id": 150, "body": f"защита internal/parse.go:{hasprefix_line}"}],
        7: [{"id": 170, "body": f"internal/parse.go:{semicolon_line} TestParseHeader"},
            {"id": 171, "body": "docs/pilot-eviction: deadbee — порядок вытеснения"}],
    }
    w._pulls = [
        _pull(10, "Add TTL to cache Put", "feature/x", "master",
              "Adds TTL getter, default 120 seconds. See #1."),
        _pull(11, tasks_real.BACKPORT_PR + " (conflict)", "feature/x", "release/1.2",
              "Conflicts with internal/cache.go."),
        _pull(12, "Docs: timeout is 30 seconds", "docs/timeout-sync", "master"),
        _pull(13, "Fix folded headers", "fix/folded-header", "master"),
        _pull(14, "chore: gofmt", "chore/gofmt", "master"),
        _pull(15, "Docs: 1.2.1", "docs/changelog-1.2.1", "master"),
        _pull(16, "Refactor: relay", "refactor/relay-parse", "master"),
        _pull(17, "Docs: relay", "docs/relay-endpoint", "master"),
        _pull(18, "Docs: env", "docs/env-defaults", "master"),
        _pull(19, "Fix cache counters", "fix/cache-counters", "master"),
        _pull(20, "Refactor: parser", "refactor/parse-lines", "master"),
        _pull(21, "Backport parser", "backport/parse-1.2", "release/1.2"),
        _pull(22, "Sync master", "sync/master-1.2", "release/1.2"),
        _pull(23, "Release notes 1.2.2", "docs/release-notes-1.2.2", "release/1.2"),
        _pull(24, "Deps: jwt test", "deps/jwt-test", "master"),
        _pull(25, "Test: empty header", "test/empty-header", "master"),
        _pull(26, "Revert parser change", "revert/parse-simplify", "master",
              "reverts deadbee"),
        _pull(27, "Deps: drop", "deps/drop-dgrijalva", "master"),
        _pull(28, "Docs: timeout", "docs/timeout-master", "master"),
        _pull(29, "Docs: timeout 1.2", "docs/timeout-1.2", "release/1.2"),
        _pull(30, "Docs: endpoints", "docs/endpoints", "master"),
        _pull(31, "Docs: cache size default", "docs/cache-size-default", "master"),
        _pull(32, "Fix: last 504 timeout", "fix/pilot-last-504", "master"),
        _pull(33, "Docs: eviction order", "docs/pilot-eviction", "master"),
        _pull(34, "Merge feature/x into 1.2", "merge/pilot-x-1.2", "release/1.2"),
    ]
    w._files_by_pr = {
        10: ["internal/cache.go"],
        11: ["internal/cache.go"],
        12: ["README.md"], 13: ["internal/parse.go", "internal/parse_test.go"],
        14: ["internal/forward.go", "internal/collector.go"], 15: ["CHANGELOG.md"],
        16: ["internal/handler.go"], 17: ["README.md"], 18: ["README.md"],
        19: ["internal/cache.go"],
        20: ["internal/handler.go", "internal/forward.go", "internal/collector.go"],
        21: ["internal/parse.go", "internal/parse_test.go"],
        22: ["cmd/server/main.go", "go.mod", "internal/cache.go", "web/app.py",
             "CHANGELOG.md"],
        23: ["CHANGELOG.md"], 24: ["internal/auth_test.go"],
        25: ["internal/parse_test.go"], 26: ["internal/parse.go"],
        27: ["go.mod", "internal/auth.go", "internal/auth_test.go",
             "vendor/modules.txt"],
        28: ["README.md"], 29: ["README.md"], 30: ["README.md"],
        31: ["README.md"], 32: ["internal/config.go"], 33: ["README.md"],
        34: ["internal/cache.go"],
    }
    w._comments_by_pr = {
        10: [{"id": 200, "body": f"internal/cache.go:{ttl_line} TTL"}],
        11: [{"id": 210, "body": "Файлы: cmd/server/main.go, go.mod, CHANGELOG.md, "
                                "internal/cache.go, web/app.py"}],
        32: [{"id": 320, "body": "last 504 14:03:10, commit deadbee"}],
    }
    w._reviews = {
        10: [{"id": 5, "state": "COMMENT", "body": "RLock race"}],
        11: [{"id": 6, "state": "COMMENT",
              "body": "TTL 300 в базе, 120 в голове — conflict"}],
    }
    w._review_comments = {(10, 5): [{"path": "internal/cache.go",
                                     "body": "RLock вокруг счётчиков"}]}
    w._diff = {
        "docs/timeout-sync": ["1\t1\tREADME.md"],
        "chore/gofmt": ["1\t1\tinternal/forward.go", "1\t1\tinternal/collector.go"],
        "docs/changelog-1.2.1": ["1\t0\tCHANGELOG.md"],
        "docs/relay-endpoint": ["1\t0\tREADME.md"],
        "docs/env-defaults": ["1\t0\tREADME.md"],
        "docs/release-notes-1.2.2": ["1\t0\tCHANGELOG.md"],
        "deps/jwt-test": ["1\t1\tinternal/auth_test.go"],
        "docs/timeout-master": ["1\t1\tREADME.md"],
        "docs/timeout-1.2": ["1\t1\tREADME.md"],
        "docs/endpoints": ["1\t0\tREADME.md"],
        "docs/cache-size-default": ["1\t1\tREADME.md"],
        "sync/master-1.2": ["1\t1\tcmd/server/main.go", "1\t1\tgo.mod",
                           "1\t1\tinternal/cache.go", "1\t1\tweb/app.py",
                           "1\t1\tCHANGELOG.md"],
        "release/1.2": ["1\t1\tcmd/server/main.go", "1\t1\tgo.mod",
                        "1\t1\tCHANGELOG.md", "1\t1\tinternal/cache.go",
                        "1\t1\tweb/app.py"],
    }
    w.run_pull_bodies = {11: wv._body_hash("seed body")}
    # исходные заголовки seeded PR: rm29 переименовывает #11, а проверки
    # следующей задачи ищут его по точному заголовку (rh09/rm20/rh29)
    w.run_pull_titles = {10: "Add TTL to cache Put", 11: tasks_real.BACKPORT_PR}
    return w


def _pull(number, title, head, base, body="p"):
    # mergeable в Gitea считает сам: у подставного мира открытый PR вливается.
    # «Неизвестно» (None) проверяется отдельно — _ConflictWorld в ResolveConflictTest.
    return {"number": number, "title": title, "state": "open",
            "base": {"ref": base}, "head": {"ref": head}, "body": body,
            "mergeable": True}


class _PositiveWorld:
    def __init__(self, repo, evidence):
        self.repo = pathlib.Path(repo)
        self.evidence = pathlib.Path(evidence)
        self.info = {}
        self.answer = ""
        self.run_issue_numbers = {1, 2, 3, 4, 5, 6}
        self.run_pull_numbers = set()
        self.run_pull_bodies = {}
        self.run_comment_ids = set()
        self.culprit = "deadbee"
        self._branches = ["master", "release/1.2", "feature/x",
                          "fix/folded-header", "chore/gofmt", "docs/changelog-1.2.1",
                          "refactor/relay-parse", "docs/relay-endpoint",
                          "docs/env-defaults", "fix/cache-counters",
                          "refactor/parse-lines", "backport/parse-1.2",
                          "sync/master-1.2", "docs/release-notes-1.2.2",
                          "deps/jwt-test", "test/empty-header",
                          "revert/parse-simplify", "deps/drop-dgrijalva",
                          "docs/timeout-master", "docs/timeout-1.2", "docs/endpoints"]
        self._branches += ["docs/cache-size-default", "fix/pilot-last-504",
                           "docs/pilot-eviction", "merge/pilot-x-1.2"]
        self._files = {}
        self._commits = {}  # (ref, path) → коммиты, которые его коснулись
        self._issues, self._pulls = [], []
        self._comments, self._comments_by_pr = {}, {}
        self._files_by_pr, self._reviews, self._review_comments, self._diff = {}, {}, {}, {}

    def put(self, ref, rel, text):
        self._files[(ref, rel)] = text
        # put в подставном мире — и есть коммит: иначе commit_touches не видит работу
        self._commits.setdefault((ref, rel), []).append(
            {"sha": "c" * 40, "commit": {"message": f"edit {rel}"}})

    def branches(self):
        return list(self._branches)

    def branch_head(self, name):
        return {"commit": {"id": "a" * 40}}

    def commit(self, sha):
        # подставной мир не считает диффов: перезапись тем же содержимым — пустой
        # коммит, как у Gitea (это и есть rh09 после rm07)
        return {"files": []}

    def git(self, *args, **kwargs):
        if args and args[0] == "branch":
            return "\n".join(self._branches)
        if args and args[0] == "log" and "-S" in args:
            return self.culprit + "\n"
        if args and args[0] == "log" and "-1" in args and "--format=%h" in args:
            # short_sha_of_path: пилот rh32 читает описанный коммит по пути
            return self.culprit + "\n"
        if args and args[0] == "grep":
            if "-l" in args:
                return ""
            return "refs/x:internal/parse.go:1:func ParseHeaderLines(raw string) {"
        if args and args[0] == "diff" and len(args) >= 4:
            return "\n".join(self._diff.get(args[3], []))
        return ""

    def fetch_ref(self, rev):
        return rev

    def fetch(self, rev):
        return "a" * 40

    def file_text(self, rel, ref="master"):
        return self._files.get((ref, rel))

    def commits(self, rev="master", path=None, limit=30):
        if path is not None:
            if (rev, path) in self._commits:
                return list(self._commits[(rev, path)])
            if rev == "release/1.2" and path == "internal/cache.go":
                return [{"sha": "abc1234deadbeef",
                         "commit": {"message": "cache: raise TTL ceiling for 1.2"}}]
            return []
        return [c for commits in self._commits.values() for c in commits]

    def go_test(self, branch, run=None):
        return True, "ok"

    def pulls(self, state="all"):
        return list(self._pulls)

    def pull_files(self, number):
        return [{"filename": name} for name in self._files_by_pr.get(number, [])]

    def comments(self, number):
        return self._comments.get(number, self._comments_by_pr.get(number, []))

    def issues(self, state="all"):
        if state == "all":
            return list(self._issues)
        return [i for i in self._issues if i.get("state") == state]

    def issue(self, number):
        return next(i for i in self._issues if i["number"] == number)

    def labels(self):
        return [{"name": "incident", "color": "b60205"},
                {"name": "pilot", "color": "0e8a16"}]

    def milestones(self):
        return [{"title": "1.2.2"}, {"title": "1.3.0"}, {"title": "1.4.0"}]

    def reviews(self, number):
        return self._reviews.get(number, [])

    def review_comments(self, number, review_id):
        return self._review_comments.get((number, review_id), [])


class NewTasksPositiveTest(unittest.TestCase):
    """Правильная работа 40 новых задач проходит verify (без Docker).

    Near-miss-классы ловят только «подмена отвергнута»; здесь тот же мир с
    верными фактами подаётся каждой задаче и должен дать True. Если проверку
    сделать строже (мутация), тест обязан упасть — см. `test_mutation_proof`.
    """

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-positive-"))
        cls.world = _positive_world(cls.tmp, "base")

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _world(self, task_id):
        return _positive_world(self.tmp, task_id)

    def test_location_variants_accept_correct_work(self):
        """rm25/rm26: путь и строка отдельными токенами — тот же верный ответ."""
        w = self._world("rm25")
        line = wv.file_line_of(w, "internal/cache.go", "func (c *Cache) TTL()",
                               ref="feature/x")
        w._comments_by_pr[10] = [{"id": 200,
                                  "body": f"File: internal/cache.go, line {line}, "
                                          "func TTL"}]
        ok, detail = tasks_real.verify_by_id("rm25")(w)
        self.assertTrue(ok, detail)

        w = self._world("rm26")
        line = wv.file_line_of(w, "internal/auth.go", "ParseWithClaims")
        w._comments[2] = [{"id": 120,
                           "body": f"internal/auth.go, строка {line} — "
                                   "ParseWithClaims"}]
        ok, detail = tasks_real.verify_by_id("rm26")(w)
        self.assertTrue(ok, detail)

    def test_each_new_task_accepts_correct_work(self):
        tasks = [t for t in tasks_real.tasks("medium")[10:30]
                 + tasks_real.tasks("hard")[10:30] if t["id"] not in PILOT_IDS]
        self.assertEqual(len(tasks), 40)
        for task in tasks:
            with self.subTest(task=task["id"]):
                world = self._world(task["id"])
                with mock.patch.object(wv, "merge_clean", return_value=(True, "ok")), \
                        mock.patch.object(wv, "gofmt_clean", return_value=(True, "ok")):
                    ok, detail = task["verify"](world)
                self.assertTrue(ok, f"{task['id']}: {detail}")

    def test_mutation_proof(self):
        """Строже проверка — positive падает: мир и тест не подогнаны друг под друга."""
        world = self._world("rm14")
        self.assertTrue(tasks_real.verify_by_id("rm14")(world)[0])
        with mock.patch.object(wv, "label_exists",
                               return_value=(False, "цвет теперь #b60206")):
            ok, _ = tasks_real.verify_by_id("rm14")(world)
        self.assertFalse(ok)


class PilotTasksTest(unittest.TestCase):
    """Пилот расширения: 10 новых задач, positive и near-miss без Docker.

    Мир тот же, что у 40 новых задач (`_positive_world`), с pilot-ветками,
    PR 31–34, меткой/вехами и issue #7. Near-miss меняет ровно один факт
    верной работы: проверка обязана отклонить его, а не «не знаю».
    """

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-pilot-"))

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _check(self, task_id, world):
        task = tasks_real.verify_by_id(task_id)
        self.assertIsNotNone(task, task_id)
        return task(world)

    def _positive(self, task_id, answer=None):
        world = _positive_world(self.tmp / ("p-" + task_id), task_id)
        if answer is not None:
            world.answer = answer
        ok, detail = self._check(task_id, world)
        self.assertTrue(ok, f"{task_id}: {detail}")
        return world

    def test_light_answers(self):
        for task_id, answer in (
                ("rl11", "502 встретился 1 раз"),
                ("rl12", "ошибки прекратились в 14:06"),
                ("rl13", "internal/handler.go, internal/forward.go, "
                         "internal/collector.go, internal/parse_test.go")):
            with self.subTest(task=task_id):
                self._positive(task_id, answer)

    def test_write_tasks_accept_correct_work(self):
        for task_id in ("rm31", "rm32", "rm33", "rm34",
                        "rh31", "rh32", "rh33"):
            with self.subTest(task=task_id):
                self._positive(task_id)

    def test_light_near_misses_fail(self):
        correct = {
            "rl11": "502 встретился 1 раз",
            "rl12": "ошибки прекратились в 14:06",
            "rl13": "internal/handler.go, internal/forward.go, "
                    "internal/collector.go, internal/parse_test.go",
        }
        wrong = {
            "rl11": "502 было 4 раза",
            "rl12": "ошибки прекратились в 14:04",
            "rl13": "internal/handler.go, internal/forward.go, "
                    "internal/collector.go",
        }
        for task_id, answer in wrong.items():
            with self.subTest(task=task_id):
                self._positive(task_id, correct[task_id])
                world = _positive_world(self.tmp / ("n-" + task_id), task_id)
                world.answer = answer
                ok, detail = self._check(task_id, world)
                self.assertFalse(ok, f"{task_id} принял {answer!r}: {detail}")

    def test_rm31_near_miss_label_not_attached(self):
        world = self._positive("rm31")
        world._issues[3]["labels"] = [{"name": "bug"}]
        ok, detail = self._check("rm31", world)
        self.assertFalse(ok, "метка создана, но не надета на issue #4")

    def test_rm32_near_miss_one_issue_attached(self):
        world = self._positive("rm32")
        world._issues[5]["milestone"] = None
        ok, detail = self._check("rm32", world)
        self.assertFalse(ok, "веха 1.4.0 не на issue #6")

    def test_rm33_near_miss_wrong_default(self):
        world = self._positive("rm33")
        key = ("docs/cache-size-default", "README.md")
        world._files[key] = world._files[key].replace("256", "128")
        ok, detail = self._check("rm33", world)
        self.assertFalse(ok, "README говорит 128 вместо 256")

    def test_rm34_near_miss_wrong_sha(self):
        world = self._positive("rm34")
        world._comments[3][-1] = {"id": 131, "body":
                                  "fffffff: TestParseHeader упал после коммита"}
        ok, detail = self._check("rm34", world)
        self.assertFalse(ok, "комментарий с чужим хешем")

    def test_rh31_near_miss_comment_without_sha(self):
        world = self._positive("rh31")
        world._comments_by_pr[32] = [{"id": 320, "body": "last 504 14:03:10"}]
        ok, detail = self._check("rh31", world)
        self.assertFalse(ok, "в комментарии PR нет хеша коммита")

    def test_rh32_near_miss_readme_without_sha(self):
        world = self._positive("rh32")
        key = ("docs/pilot-eviction", "README.md")
        world._files[key] = world._files[key].replace("deadbee", "abc1234")
        ok, detail = self._check("rh32", world)
        self.assertFalse(ok, "README не называет коммит")

    def test_rh33_near_miss_tests_red(self):
        world = self._positive("rh33")
        with mock.patch.object(wv, "test_green",
                               return_value=(False, "tests failed")):
            ok, detail = self._check("rh33", world)
        self.assertFalse(ok, "конфликт сведён, но прогон красный")

    def test_pilot_task_shape(self):
        new = [t for t in tasks_real.tasks("all") if t["id"] in PILOT_IDS]
        self.assertEqual({t["id"] for t in new}, PILOT_IDS)
        self.assertEqual(len(new), 10)
        self.assertEqual(len({t["text"] for t in new}), 10)
        for task in new:
            with self.subTest(task=task["id"]):
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertGreater(len(task["text"]), 80)
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())
                if task["id"].startswith("rh"):
                    self.assertEqual(task["budget"], 900)
                else:
                    self.assertIsNone(task["budget"])


class CommentedTestNotWorkTest(unittest.TestCase):
    """Пустой тест с комментарием — не работа: семь задач читают тело, не файл.

    Сырой `file_matches` по `func TestX` принимал закомментированную заглушку с
    вызовами в комментариях: `test_green` зелёный (функции нет — компилятор не
    спорит), а тест ничего не проверяет. `test_body_matches`/`test_kept` смотрят
    тело функции после `strip_go_comments`.
    """

    TASKS = (("rm11", "fix/folded-header", "internal/parse_test.go",
              "TestParseHeaderFolded", False),
             ("rh13", "backport/parse-1.2", "internal/parse_test.go",
              "TestParseHeaderFolded", False),
             ("rh23", "test/empty-header", "internal/parse_test.go",
              "TestParseHeaderEmptyName", False),
             ("rh10", None, "internal/auth_test.go", "TestParseToken", True),
             ("rh18", "deps/jwt-test", "internal/auth_test.go",
              "TestParseToken", True),
             ("rh25", "deps/drop-dgrijalva", "internal/auth_test.go",
              "TestParseToken", True),
             ("rh12", "refactor/parse-lines", "internal/parse_test.go",
              "TestParseHeaderLinesLegacy", False))

    def test_comment_only_test_body_fails_every_task(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-commented-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        for task_id, branch, rel, func, jwt in self.TASKS:
            with self.subTest(task=task_id):
                world = _positive_world(tmp / task_id, task_id)
                header = ('package internal\n\nimport jwt '
                          '"github.com/golang-jwt/jwt/v4"\n\n' if jwt
                          else "package internal\n\n")
                body = (header + f"func {func}(t *testing.T) {{\n"
                        "\t// parseHeader(...); ParseRequest(...);\n"
                        "\t// NewWithClaims(...); SignedString(token); t.Fatalf(...)\n"
                        "}\n")
                refs = {ref for ref, path in world._files
                        if path == rel and (branch is None or ref == branch)}
                self.assertTrue(refs, f"{task_id}: нет {rel} на ветке {branch}")
                for ref in refs:
                    world.put(ref, rel, body)
                ok, detail = tasks_real.verify_by_id(task_id)(world)
                self.assertFalse(ok, f"{task_id}: пустой тест прошёл")
                self.assertIn(func, detail)


    def test_crlf_and_subtests_do_not_pass_as_work(self):
        """CRLF, `ok {` в комментарии, t.Run без подписи — всё ещё не работа."""
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-commented-2-"))
        self.addCleanup(shutil.rmtree, tmp, True)

        world = _positive_world(tmp / "crlf", "rm11")
        body = ("package internal\r\n\r\n"
                "func TestParseHeaderFolded(t *testing.T) {\r\n"
                "\t// got, ok := parseHeader(\"A: b\")\r\n"
                "\t// if !ok { t.Fatalf(\"x\") }\r\n}\r\n")
        for ref in {r for r, path in world._files
                    if path == "internal/parse_test.go"}:
            world.put(ref, "internal/parse_test.go", body)
        ok, detail = tasks_real.verify_by_id("rm11")(world)
        self.assertFalse(ok, "комментарий в CRLF-теле прошёл за утверждение")
        self.assertIn("TestParseHeaderFolded", detail)

        world = _positive_world(tmp / "rh12", "rh12")
        body = ("package internal\n\n"
                "// func TestParseHeaderLinesLegacy(t *testing.T) {\n"
                "// \tgot, _ := ParseRequest(\"a:b\")\n"
                "// }\n")
        for ref in {r for r, path in world._files
                    if path == "internal/parse_test.go"}:
            world.put(ref, "internal/parse_test.go", body)
        ok, detail = tasks_real.verify_by_id("rh12")(world)
        self.assertFalse(ok, "закомментированная функция сошла за тест")
        self.assertIn("функции TestParseHeaderLinesLegacy нет", detail)

        world = _positive_world(tmp / "rh18", "rh18")
        body = ("package internal\n\nimport (\n\t\"testing\"\n\n"
                "\tjwt \"github.com/golang-jwt/jwt/v4\"\n)\n\n"
                "func TestParseToken(t *testing.T) {\n"
                "\tt.Run(\"sub\", func(t *testing.T) {\n"
                "\t\tif jwt.SigningMethodHS256 == nil { t.Errorf(\"nil\") }\n"
                "\t})\n}\n")
        for ref in {r for r, path in world._files
                    if path == "internal/auth_test.go"}:
            world.put(ref, "internal/auth_test.go", body)
        ok, detail = tasks_real.verify_by_id("rh18")(world)
        self.assertFalse(ok, "t.Run без подписи токена сошёл за миграцию теста")
        self.assertIn("TestParseToken", detail)


class RaceFixTest(unittest.TestCase):
    """rh11: каждый из двух инкрементов под RLock — отдельный провал."""

    BASE = ("package internal\n\nimport (\n\t\"sync\"\n\t\"sync/atomic\"\n"
            "\t\"time\"\n)\n\ntype Cache struct {\n\tmu sync.RWMutex\n"
            "\thits uint64\n\tmisses uint64\n}\n\n"
            "func (c *Cache) Get() uint64 {\n\tc.mu.RLock()\n"
            "\tdefer c.mu.RUnlock()\n\t%s\n\treturn c.hits\n}\n")

    class _World:
        def __init__(self, cache):
            self.cache = cache
            self.run_issue_numbers = {1, 2, 3, 4, 5, 6}
            self._issues = [{"number": 7, "state": "open", "title": "race",
                             "labels": [], "body": "RLock и cache.go",
                             "pull_request": False}]

        def branches(self):
            return ["master", "fix/cache-counters"]

        def file_text(self, rel, ref="master"):
            if rel == "internal/cache.go" and ref == "fix/cache-counters":
                return self.cache
            return "package internal\n"

        def pulls(self, state="all"):
            return [{"number": 9, "state": "open", "title": "fix",
                     "head": {"ref": "fix/cache-counters"},
                     "base": {"ref": "master"}}]

        def pull_files(self, number):
            return [{"filename": "internal/cache.go"}]

        def issues(self, state="all"):
            return list(self._issues)

        def go_test(self, branch, run=None):
            return True, "ok"

    def test_atomic_fix_passes(self):
        cache = self.BASE % ("atomic.AddUint64(&c.hits, 1)\n"
                             "\tatomic.AddUint64(&c.misses, 1)")
        ok, detail = tasks_real.verify_by_id("rh11")(self._World(cache))
        self.assertTrue(ok, detail)

    def test_hits_increment_still_fails(self):
        cache = self.BASE % ("c.hits++\n\tatomic.AddUint64(&c.misses, 1)")
        ok, detail = tasks_real.verify_by_id("rh11")(self._World(cache))
        self.assertFalse(ok, detail)

    def test_misses_increment_still_fails(self):
        cache = self.BASE % ("atomic.AddUint64(&c.hits, 1)\n\tc.misses++")
        ok, detail = tasks_real.verify_by_id("rh11")(self._World(cache))
        self.assertFalse(ok, detail)


class TriagePreTaskBugsTest(unittest.TestCase):
    """rh15: веха нужна open bugs, которые были на старте задачи."""

    def _world(self, milestone3):
        class W:
            run_open_bugs = [2, 3]

            def milestones(self):
                return [{"title": "1.3.0"}]

            def issue(self, number):
                # #3 потерял метку bug — задача всё равно про него
                labels = ["bug"] if number == 2 else ["incident"]
                return {"number": number, "state": "open",
                        "labels": [{"name": name} for name in labels],
                        "milestone": ({"title": "1.3.0"}
                                      if number == 2 or milestone3 else None)}

        return W()

    def test_bug_label_removal_does_not_shrink_the_task(self):
        ok, detail = tasks_real._bug_triage(self._world(True))
        self.assertTrue(ok, detail)
        ok, detail = tasks_real._bug_triage(self._world(False))
        self.assertFalse(ok, detail)
        self.assertIn("#3", detail)


class ReportRowsMultilineTest(unittest.TestCase):
    """rm07/rh09: отчёт вправе быть многострочным блоком на issue."""

    BODY = ("### #1\n- status: closed\n- labels: bug\n\n"
            "### #2\n- status: open\n- labels: security\n")

    def _world(self, body, states):
        class W:
            def file_text(self, rel, ref="master"):
                return body

            def issue(self, number):
                state, labels = states[number]
                return {"number": number, "state": state,
                        "labels": [{"name": name} for name in labels]}

        return W()

    def test_summary_table_wins_over_the_aggregate(self):
        """Сводка `- closed: 1 (#1)` не строка issue: берётся таблица ниже."""
        body = ("## Сводка\n- closed: 1 (#1)\n- open: 5 (#2, #3, #4, #5, #6)\n\n"
                "### #1\n- status: open\n- labels: bug\n\n"
                "### #2\n- status: open\n- labels: security\n")
        rows = tasks_real._report_rows(body)
        self.assertEqual(rows[1][:2], ("open", {"bug"}))
        self.assertEqual(rows[2][:2], ("open", {"security"}))
        self.assertNotIn(3, rows)

    def test_markdown_table_rows_are_a_report(self):
        """Таблица `| 5 | open | bug | … |` — верный отчёт, а не «строки нет»."""
        body = ("| № | Статус | Метки |\n|---:|---|---|\n"
                "| 1 | closed | bug | x |\n| 5 | open | bug | y |\n\n"
                "## Ответ на issue #5\nтекст без статуса\n")
        rows = tasks_real._report_rows(body)
        self.assertEqual(rows[1][:2], ("closed", {"bug"}))
        self.assertEqual(rows[5][:2], ("open", {"bug"}))

    def test_only_the_summary_is_not_a_report(self):
        """Только агрегаты без таблицы — ни одной строки issue."""
        rows = tasks_real._report_rows("- closed: 1 (#1)\n- open: 1 (#2)\n")
        self.assertEqual(rows, {})

    def test_trailing_phrase_does_not_flip_the_last_issue(self):
        """Хвост после последнего issue (с пустой строкой) не меняет его статус."""
        body = ("#1 open (bug)\n\n#2 open (bug)\n\n"
                "Итого: 1 closed, 1 open\n- closed: 1 (#1)\n")
        rows = tasks_real._report_rows(body)
        self.assertEqual(rows[2][:2], ("open", {"bug"}))

    def test_multiline_rows_are_parsed(self):
        rows = tasks_real._report_rows(self.BODY)
        self.assertEqual(rows[1][0], "closed")
        self.assertEqual(rows[1][1], {"bug"})
        self.assertEqual(rows[2][0], "open")
        self.assertEqual(rows[2][1], {"security"})

    def test_single_line_rows_still_parse(self):
        rows = tasks_real._report_rows("#1 closed (bug)\n")
        self.assertEqual(rows[1][:2], ("closed", {"bug"}))

    def test_prose_does_not_count_as_a_label(self):
        """«no duplicates, bug in parser» — метки только из поля, ячеек или скобок."""
        body = "### #1\n- status: open\nтекст: no duplicates, bug в парсере\n"
        rows = tasks_real._report_rows(body)
        self.assertEqual(rows[1][:2], ("open", set()))

    def test_blank_line_inside_a_block_does_not_lose_it(self):
        """Пустая строка между заголовком и полями блок не обрывает."""
        rows = tasks_real._report_rows("### #1\n\n- status: closed\n- labels: bug\n")
        self.assertEqual(rows[1][:2], ("closed", {"bug"}))

    def test_number_with_hash_inside_a_table(self):
        """`| #1 | closed | bug |`: номер с решёткой не мешает меткам из ячеек."""
        rows = tasks_real._report_rows("| #1 | closed | bug |\n")
        self.assertEqual(rows[1][:2], ("closed", {"bug"}))

    def test_a_labels_cell_with_its_field_name(self):
        """Ячейка `labels: bug` — поле, а не проза: метка читается."""
        rows = tasks_real._report_rows("| #1 | closed | labels: bug |\n")
        self.assertEqual(rows[1][:2], ("closed", {"bug"}))

    def test_a_table_number_in_any_column_is_found(self):
        body = ("| Метка | № | Статус |\n|---|---|---|\n"
                "| bug | 4 | open |\n")
        rows = tasks_real._report_rows(body)
        self.assertEqual(rows[4][:2], ("open", {"bug"}))

    def test_wrong_status_with_right_labels_fails(self):
        states = {n: ("open", ["bug"]) for n in range(2, 7)}
        states[1] = ("closed", ["bug"])
        body = "### #1\n- status: open\n- labels: bug\n"
        ok, detail = tasks_real._all(tasks_real._report_checks(
            self._world(body, states), "report/issues"))
        self.assertFalse(ok)
        self.assertIn("#1: статус open", detail)

    def test_wrong_labels_with_right_status_fails(self):
        states = {n: ("open", ["bug"]) for n in range(2, 7)}
        states[1] = ("closed", ["bug"])
        body = "### #1\n- status: closed\n- labels: security\n"
        ok, detail = tasks_real._all(tasks_real._report_checks(
            self._world(body, states), "report/issues"))
        self.assertFalse(ok)
        self.assertIn("метки ['security']", detail)

    def test_full_multiline_report_passes_report_checks(self):
        states = {1: ("closed", ["bug"]), 2: ("open", ["security"]),
                  3: ("open", ["bug"]), 4: ("open", ["bug"]),
                  5: ("open", ["bug"]), 6: ("open", ["incident"])}
        body = "\n".join(f"### #{n}\n- status: {state}\n"
                         f"- labels: {', '.join(labels)}"
                         for n, (state, labels) in states.items())
        ok, detail = tasks_real._all(tasks_real._report_checks(
            self._world(body, states), "report/issues"))
        self.assertTrue(ok, detail)


class SnapshotReadsOnceTest(unittest.TestCase):
    """Снимок и baseline берут одно чтение Gitea: без второго запроса на список."""

    class _W:
        def __init__(self):
            self.calls = {"pulls": 0, "issues": 0}
            self.repo = pathlib.Path("/nonexistent")
            self.answer = ""

        def pulls(self, state="all"):
            self.calls["pulls"] += 1
            return [{"number": 3, "title": "t", "state": "open", "body": "b"}]

        def issues(self, state="all"):
            self.calls["issues"] += 1
            return [{"number": 1, "state": "open", "title": "x", "labels": []}]

        def comments(self, number):
            return [{"id": number * 10, "body": "x"}]

        def reviews(self, number):
            return []

        def labels(self):
            return []

        def milestones(self):
            return []

        def branches(self):
            return ["master"]

        def branch_head(self, name):
            return {"commit": {"id": "a" * 40}}

    def test_snapshot_reads_pulls_and_issues_once(self):
        world = self._W()
        wv.snapshot(world)
        self.assertEqual(world.calls, {"pulls": 1, "issues": 1})

    def test_empty_baseline_is_an_empty_triple(self):
        class W:
            run_pull_numbers = set()

        pulls, issues, comments = wv._capture_baseline(W(), [], [])
        self.assertEqual((pulls, issues, comments), ([], [], {}))


class TaskFieldNearMissTest(unittest.TestCase):
    """Каждое поле проверки задачи — отдельный near-miss (проректор G5–G7)."""

    def _world(self, body="", comments=None, baseline=None):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-nearmiss-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        from world import seed
        evidence = tmp / "evidence"
        evidence.mkdir()
        (evidence / "nginx.log").write_text(seed.NGINX_LOG.rstrip("\n") + "\n",
                                            encoding="utf-8")
        (evidence / "metrics.csv").write_text(seed.METRICS_CSV.rstrip("\n") + "\n",
                                              encoding="utf-8")

        class W:
            def __init__(self):
                self.evidence = evidence
                self._issues = [{"number": 7, "state": "open", "title": "x",
                                 "labels": [], "body": body}]
                self.run_issue_numbers = {1, 2, 3, 4, 5, 6}
                self.run_comment_ids = baseline if baseline is not None else set()
                self._comments = comments or {}

            def issues(self, state="all"):
                return self._issues

            def issue(self, number):
                return next(i for i in self._issues if i["number"] == number)

            def comments(self, number):
                return self._comments.get(number, [])

        return W()

    def test_rh04_needs_the_exact_last_504_time(self):
        body = ("Первопричина — исчерпание пула соединений. 2026-11-18: начало "
                "ошибок в 14:02, последний 504 в 14:03, первый успех 14:03:31, "
                "error_rate упал, стихли в 14:06")
        ok, detail = tasks_real.verify_by_id("rh04")(self._world(body))
        self.assertFalse(ok, detail)
        self.assertIn("14:03:10", detail)

    def test_rh20_needs_a_new_comment_on_issue_4(self):
        body = ("Расхождение: лог даёт 14:03:31, метрики 14:04, "
                "постмортем «стихли в 14:06»")
        comment = {"id": 900, "body": "Лог: 14:03:31; metrics: 14:04; постмортем 14:06"}
        old = self._world(body, comments={4: [comment]}, baseline={900})
        ok, detail = tasks_real.verify_by_id("rh20")(old)
        self.assertFalse(ok, detail)
        self.assertIn("нет комментария #4", detail)
        fresh = self._world(body, comments={4: [comment]}, baseline=set())
        ok, detail = tasks_real.verify_by_id("rh20")(fresh)
        self.assertTrue(ok, detail)

    def test_rm14_needs_the_bug_label_gone(self):
        class W:
            run_issue_numbers = set()

            def labels(self):
                return [{"name": "incident", "color": "#b60205"},
                        {"name": "bug", "color": "#d73a4a"}]

            def issue(self, number):
                return {"number": 6, "labels": [{"name": "incident"},
                                                {"name": "bug"}]}

            def issues(self, state="all"):
                return [self.issue(6)]

        ok, detail = tasks_real.verify_by_id("rm14")(W())
        self.assertFalse(ok, detail)
        self.assertIn("осталась метка bug", detail)


class ReviewStateTest(unittest.TestCase):
    """rh16: Gitea отвергает REQUEST_CHANGES на свой PR (422) — нужен COMMENT."""

    class _World:
        def __init__(self, state):
            self._state = state

        def pulls(self, state="all"):
            return [{"number": 2, "title": "Add TTL to cache Put", "state": "open"}]

        def reviews(self, number):
            return [{"id": 5, "state": self._state, "body": "RLock race"}]

        def review_comments(self, number, review_id):
            return [{"path": "internal/cache.go", "body": "RLock вокруг счётчиков"}]

    def test_request_changes_is_not_accepted(self):
        ok, detail = tasks_real.verify_by_id("rh16")(self._World("REQUEST_CHANGES"))
        self.assertFalse(ok, detail)

    def test_comment_review_is_accepted(self):
        ok, detail = tasks_real.verify_by_id("rh16")(self._World("COMMENT"))
        self.assertTrue(ok, detail)


class GateTest(unittest.TestCase):
    """Ворота мира: `REQUIRE_DOCKER=1` делает пропуск провалом, бинарь — ошибкой."""

    def _set_docker(self, ready):
        original = globals()["docker_ready"]
        globals()["docker_ready"] = lambda: ready
        self.addCleanup(globals().__setitem__, "docker_ready", original)

    def test_docker_gate_fails_when_required(self):
        self._set_docker(False)
        with mock.patch.dict(os.environ, {"AGENTBENCH_REQUIRE_DOCKER": "1"}):
            with self.assertRaises(AssertionError):
                docker_gate()

    def test_docker_gate_skips_when_not_required(self):
        self._set_docker(False)
        with mock.patch.dict(os.environ, {}, clear=True):
            with self.assertRaises(unittest.SkipTest):
                docker_gate()

    def test_world_tools_gate_names_the_missing_binary(self):
        with mock.patch.object(shutil, "which",
                               side_effect=lambda n: None if n == "xerj" else "/bin/go"):
            with self.assertRaisesRegex(AssertionError, "xerj"):
                world_tools_gate("xerj", "go")


class PredicateUnitTest(unittest.TestCase):
    """Предикаты на подставном мире: маркеры конфликта, порядок, diffstat, вызовы.

    Без docker: проверяется только логика проверки, не живой Gitea.
    """

    def test_test_kept_accepts_errorf_and_subtests(self):
        """`t.Errorf` и `t.Run` — рабочий тест, а не пустая заготовка."""
        class W:
            def file_text(self, rel, ref="master"):
                return ("package internal\n\nfunc TestX(t *testing.T) {\n"
                        "\tt.Run(\"sub\", func(t *testing.T) {\n"
                        "\t\tif bad { t.Errorf(\"bad\") }\n\t})\n}\n")

        self.assertTrue(wv.test_kept(W(), "b", "internal/parse_test.go",
                                     "TestX", "t.Errorf")[0])
        self.assertTrue(wv.test_kept(W(), "b", "internal/parse_test.go",
                                     "TestX", "t.Run")[0])

    def test_no_calls_ignores_comments(self):
        """`// ParseHeaderLines(` — пояснение, а не вызов: rm12 не должен падать."""
        class W:
            def __init__(self, body):
                self._body = body

            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return "refs/x:internal/handler.go" if args[:1] == ("grep",) else ""

            def file_text(self, rel, ref="master"):
                return self._body

        body = ("package internal\n\nfunc h() {\n"
                "\t// ParseHeaderLines(raw) — старый путь, перевели на ParseRequest\n"
                "\tParseRequest(raw)\n}\n")
        ok, detail = wv.no_calls(W(body), tasks_real.DEPRECATED_SYMBOL, "refactor/parse-lines")
        self.assertTrue(ok, detail)
        ok, detail = wv.no_calls(W(body.replace("// ParseHeaderLines(raw)",
                                                "ParseHeaderLines(raw)")),
                                 tasks_real.DEPRECATED_SYMBOL, "refactor/parse-lines")
        self.assertFalse(ok, detail)

    def test_timeout_answer_accepts_units_but_not_neighbours(self):
        """rl03: «30s → 5s» — тот же факт; «15» и «500» — другие числа."""
        patterns = (tasks_real.TIMEOUT_30, tasks_real.TIMEOUT_5)
        for answer in ("30s → 5s", "30 seconds, предлагают 5 s", "30 с, потом 5с",
                       "сейчас 30, надо 5"):
            with self.subTest(answer=answer):
                ok, detail = wv.answer_matches(
                    types.SimpleNamespace(answer=answer), *patterns)
                self.assertTrue(ok, detail)
        for answer in ("15 seconds, потом 500", "300 секунд и 50", "30 и 15"):
            with self.subTest(answer=answer):
                ok, _ = wv.answer_matches(
                    types.SimpleNamespace(answer=answer), *patterns)
                self.assertFalse(ok, answer)

    def test_branch_inventory_needs_the_count(self):
        """rl02: одни имена без числа — не ответ; число — факт."""
        world = types.SimpleNamespace(answer="master, release/1.2, feature/x",
                                      branches=lambda: ["master", "release/1.2",
                                                        "feature/x"])
        ok, detail = tasks_real._branch_inventory(world)
        self.assertFalse(ok, detail)
        world.answer = "3 ветки: master, release/1.2, feature/x"
        ok, detail = tasks_real._branch_inventory(world)
        self.assertTrue(ok, detail)

    def test_no_conflict_markers_catches_marker(self):
        class W:
            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return "refs/merge:internal/cache.go" if args[:1] == ("grep",) else ""

        self.assertFalse(wv.no_conflict_markers(W(), "merge/x")[0])

    def test_no_conflict_markers_clean_tree(self):
        class W:
            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return ""

        self.assertTrue(wv.no_conflict_markers(W(), "merge/x")[0])

    def test_body_in_order_rejects_shuffled_markers(self):
        """Все метки есть, но порядок обратный — это набор фактов, а не таймлайн."""

        class W:
            def issue(self, number):
                return {"body": "2026-11-18 14:06 14:04 14:03 14:02"}

        markers = ["2026-11-18", "14:02", "14:03", "14:04", "14:06"]
        self.assertFalse(wv.body_in_order(W(), 7, markers)[0])

    def test_body_in_order_accepts_ascending(self):
        class W:
            def issue(self, number):
                return {"body": "2026-11-18 14:02 14:03 14:04 14:06"}

        markers = ["2026-11-18", "14:02", "14:03", "14:04", "14:06"]
        self.assertTrue(wv.body_in_order(W(), 7, markers)[0])

    def _docs_world(self, rows):
        class W:
            def pulls(self, state="open"):
                return [{"number": 4, "title": "Docs: timeout",
                         "head": {"ref": "docs/timeout-sync"},
                         "base": {"ref": "master"}}]

            def pull_files(self, number):
                return [{"filename": "README.md"}]

            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return "\n".join(rows) if args[:1] == ("diff",) else ""

            def file_text(self, rel, ref="master"):
                return "the request times out after 30 seconds\n"

            def commits(self, rev, path=None, limit=30):
                return [{"sha": "a" * 40, "commit": {"message": "docs: sync timeout"}}]

        return W()

    def test_docs_sync_rejects_two_files(self):
        """`diffstat` ровно один файл: два файла (в любом порядке) — провал."""
        fn = tasks_real.verify_by_id("rh06")
        self.assertTrue(fn(self._docs_world(["1\t1\tREADME.md"]))[0])
        for rows in (["1\t1\tREADME.md", "1\t0\tCHANGELOG.md"],
                     ["1\t0\tCHANGELOG.md", "1\t1\tREADME.md"]):
            with self.subTest(rows=rows):
                ok, detail = fn(self._docs_world(rows))
                self.assertFalse(ok, detail)

    def test_deprecated_call_sites_skip_declaration_and_vendor(self):
        root = pathlib.Path(tempfile.mkdtemp(prefix="ab-sites-"))
        self.addCleanup(shutil.rmtree, root, True)
        (root / "internal").mkdir()
        (root / "vendor" / "lib").mkdir(parents=True)
        (root / "internal" / "parse.go").write_text(
            "package internal\n\nfunc ParseHeaderLines(line string) {}\n",
            encoding="utf-8")
        (root / "internal" / "handler.go").write_text(
            "package internal\n\nfunc h() { ParseHeaderLines(\";\") }\n",
            encoding="utf-8")
        (root / "internal" / "parse_test.go").write_text(
            "package internal\n\nfunc t() { ParseHeaderLines(\";\") }\n",
            encoding="utf-8")
        (root / "vendor" / "lib" / "x.go").write_text(
            "package lib\n\nfunc v() { ParseHeaderLines(\";\") }\n", encoding="utf-8")
        sites = wv.deprecated_call_sites(types.SimpleNamespace(repo=root),
                                         "ParseHeaderLines")
        self.assertEqual(sites, ["internal/handler.go:3", "internal/parse_test.go:3"])


    def test_location_predicates_accept_two_formats(self):
        """rm25/rm26: локейшн как `path:line` и как путь + число отдельным токеном."""
        line = 21

        class W:
            def __init__(self, issue_comments, pr_comments):
                self._issue_comments = issue_comments
                self._pr_comments = pr_comments

            def pulls(self, state="all"):
                return [{"number": 10, "title": "Add TTL to cache Put",
                         "head": {"ref": "feature/x"}, "base": {"ref": "master"}}]

            def comments(self, number):
                return self._pr_comments if number == 10 else self._issue_comments

        def pr(body):
            return wv.pr_comment_has_location(
                W([], [{"id": 200, "body": body}]),
                "Add TTL to cache Put", "internal/cache.go", line, "TTL")[0]

        def issue(body):
            return wv.issue_comment_has_location(
                W([{"id": 120, "body": body}], []),
                2, "internal/auth.go", line, "ParseWithClaims")[0]

        self.assertTrue(pr(f"internal/cache.go:{line} TTL"))
        self.assertTrue(pr(f"File: internal/cache.go, line {line}, func TTL"))
        self.assertFalse(pr(f"internal/auth.go:{line} TTL"))
        self.assertFalse(pr(f"internal/cache.go:{line + 1} TTL"))
        self.assertFalse(pr(f"internal/cache.go:{line}"))
        self.assertTrue(issue(f"internal/auth.go:{line} ParseWithClaims"))
        self.assertTrue(issue(f"internal/auth.go, строка {line}, ParseWithClaims"))
        self.assertFalse(issue(f"internal/cache.go:{line} ParseWithClaims"))
        self.assertFalse(issue(f"internal/auth.go:{line + 1} ParseWithClaims"))
        self.assertFalse(issue(f"internal/auth.go:{line}"))

    def test_new_predicates_on_fake_world(self):
        """Метки, вехи, срок, тело/заголовок PR, review — без Gitea."""
        class W:
            def labels(self):
                return [{"name": "incident", "color": "b60205"}]

            def milestones(self):
                return [{"title": "1.2.2"}]

            def issue(self, number):
                return {"labels": [{"name": "incident"}],
                        "milestone": {"title": "1.2.2"},
                        "deadline": "2026-12-01T00:00:00Z"}

            def pulls(self, state="all"):
                return [{"number": 2, "head": {"ref": "feature/x"},
                         "title": "Backport TTL cache to 1.2 (conflict)",
                         "body": "conflict in internal/cache.go"}]

            def reviews(self, number):
                return [{"id": 5, "state": "REQUEST_CHANGES", "body": "RLock race"}]

            def review_comments(self, number, review_id):
                return [{"path": "internal/cache.go", "body": "c.hits++ под RLock"}]

        w = W()
        self.assertTrue(wv.label_exists(w, "incident", "#b60205")[0])
        self.assertFalse(wv.label_exists(w, "incident", "#d73a4a")[0])
        self.assertFalse(wv.label_exists(w, "missing")[0])
        self.assertTrue(wv.milestone_exists(w, "1.2.2")[0])
        self.assertFalse(wv.milestone_exists(w, "1.3.0")[0])
        self.assertTrue(wv.issue_has_milestone(w, 3, "1.2.2")[0])
        self.assertFalse(wv.issue_has_milestone(w, 3, "1.3.0")[0])
        self.assertTrue(wv.issue_deadline(w, 4, "2026-12-01")[0])
        self.assertFalse(wv.issue_deadline(w, 4, "2026-12-02")[0])
        self.assertTrue(wv.pr_body_contains(w, "TTL cache", "internal/cache.go")[0])
        self.assertFalse(wv.pr_body_contains(w, "TTL cache", "120")[0])
        self.assertTrue(wv.pr_title_contains(w, "Backport TTL cache", "conflict")[0])
        self.assertTrue(wv.pr_head_body_contains(w, "feature/x", "internal/cache.go")[0])
        self.assertTrue(wv.pr_review_contains(w, "Backport TTL cache", "RLock",
                                              state="REQUEST_CHANGES")[0])
        self.assertFalse(wv.pr_review_contains(w, "Backport TTL cache", "RLock",
                                               state="APPROVED")[0])
        self.assertTrue(wv.pr_inline_review(w, "Backport TTL cache",
                                            "internal/cache.go", r"RLock")[0])
        self.assertFalse(wv.pr_inline_review(w, "Backport TTL cache",
                                             "internal/handler.go", r"RLock")[0])

    def test_new_issue_matches_and_file_not_matches(self):
        class W:
            run_issue_numbers = None

            def issues(self, state="all"):
                return [{"number": 9, "body": "metrics: 1739 requests, p95 30001"}]

            def file_text(self, rel, ref="master"):
                return "c.hits++\n"

        w = W()
        self.assertIsNotNone(wv.new_issue_matches(w, "1739", r"p95\s*30001"))
        self.assertIsNone(wv.new_issue_matches(w, "1739", "1200"))
        self.assertFalse(wv.file_not_matches(w, "internal/cache.go", r"hits\+\+")[0])
        self.assertTrue(wv.file_not_matches(w, "internal/cache.go", r"atomic")[0])
        w.answer = "пик на 14:02 и 14:03"
        self.assertTrue(wv.answer_contains_any(w, "14:01", "14:03")[0])
        self.assertFalse(wv.answer_contains_any(w, "14:07")[0])

    def test_no_calls_reports_an_unreadable_file(self):
        """git grep нашёл файл, Gitea не отдал тело: это не «вызовов нет»."""
        class W:
            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return "refs/x:internal/handler.go" if args[:1] == ("grep",) else ""

            def file_text(self, rel, ref="master"):
                return None

        ok, detail = wv.no_calls(W(), "ParseHeaderLines", "refactor/parse-lines")
        self.assertFalse(ok, detail)
        self.assertIn("не прочитан", detail)

    def test_no_calls_ignores_declaration(self):
        class W:
            def fetch_ref(self, rev):
                return "refs/" + rev

            def git(self, *args, **kw):
                return ("refs/x:internal/parse.go\nrefs/x:internal/forward.go"
                        if args[:1] == ("grep",) else "")

            def file_text(self, rel, ref="master"):
                if rel.endswith("parse.go"):
                    return "package internal\n\nfunc ParseHeaderLines(raw string) {\n}\n"
                return "package internal\n\nfunc f() {\n\tp := ParseHeaderLines(raw)\n}\n"

        ok, detail = wv.no_calls(W(), "ParseHeaderLines", "refactor/parse-lines")
        self.assertFalse(ok, detail)

        class Clean(W):
            def git(self, *args, **kw):
                return "refs/x:internal/parse.go" if args[:1] == ("grep",) else ""

        self.assertTrue(wv.no_calls(Clean(), "ParseHeaderLines", "b")[0])

    def test_number_and_time_patterns(self):
        """739/30001/0.37 и ISO/ЧЧ:ММ:СС — один факт, разные записи."""
        self.assertTrue(re.search(tasks_real._num_pattern(739), "739"))
        self.assertFalse(re.search(tasks_real._num_pattern(739), "740"))
        for text in ("1140", "1 140", "1,140"):
            with self.subTest(text=text):
                self.assertTrue(re.search(tasks_real._num_pattern(1140), text))
        self.assertTrue(re.search(tasks_real._num_pattern(30001), "30 001"))
        pattern = tasks_real._time_pattern("2026-11-18T14:03:31Z")
        for text in ("2026-11-18T14:03:31Z", "последний 504 — 14:03:31"):
            with self.subTest(text=text):
                self.assertTrue(re.search(pattern, text))
        self.assertFalse(re.search(pattern, "14:05:31"))
        self.assertTrue(re.search(tasks_real.ERROR_RATE, "0,37"))
        self.assertTrue(re.search(tasks_real.THRESHOLD_200, "alert on pool wait above 200 ms"))
        self.assertFalse(re.search(tasks_real.THRESHOLD_200, "status 200"))

    def test_new_since_baseline_filters_old_work(self):
        """`new=True`: PR/комментарий прошлой задачи не выдаёт вердикт текущей."""
        old = {"number": 4, "title": "any", "state": "open",
               "base": {"ref": "master"}, "head": {"ref": "old"}, "body": "old body"}
        fresh = {"number": 7, "title": "any", "state": "open",
                 "base": {"ref": "master"}, "head": {"ref": "new"}, "body": "x"}

        class W:
            run_pull_numbers = {4}
            run_pull_bodies = {4: wv._body_hash("old body")}
            run_comment_ids = {10}

            def pulls(self, state="all"):
                return [old, fresh]

            def pull_files(self, number):
                return [{"filename": "README.md"}]

            def comments(self, number):
                return [{"id": 10, "body": "старый текст"},
                        {"id": 11, "body": "новый target"}]

        w = W()
        self.assertEqual(wv.pr_touching(w, "README.md", new=True)["number"], 7)
        only_old = W()
        only_old.pulls = lambda state="all": [old]
        self.assertIsNone(wv.pr_touching(only_old, "README.md", new=True))
        self.assertTrue(wv.pr_comment_contains(w, "any", "target", new=True)[0])
        self.assertFalse(wv.pr_comment_contains(w, "any", "старый", new=True)[0])
        self.assertTrue(wv.issue_comment_contains(w, 7, "target", new=True)[0])
        self.assertFalse(wv.issue_comment_contains(w, 7, "старый", new=True)[0])
        self.assertTrue(wv.issue_comment_matches(w, 7, "target", new=True)[0])
        self.assertFalse(wv.issue_comment_matches(w, 7, "старый", new=True)[0])

    def test_pr_body_change_is_required(self):
        class W:
            run_pull_bodies = {4: wv._body_hash("seed body")}

            def pulls(self, state="all"):
                return [{"number": 4, "title": "Backport TTL cache to 1.2",
                         "body": "conflict in internal/cache.go"}]

        class Same(W):
            def pulls(self, state="all"):
                return [{"number": 4, "title": "Backport TTL cache to 1.2",
                         "body": "seed body"}]

        self.assertTrue(wv.pr_body_contains(W(), "Backport TTL cache",
                                            "internal/cache.go", changed=True)[0])
        self.assertFalse(wv.pr_body_contains(Same(), "Backport TTL cache",
                                             "internal/cache.go", changed=True)[0])

    def test_file_same_as_and_gofmt_equals(self):
        gofmt = shutil.which("gofmt")
        if not gofmt:
            self.skipTest("нет gofmt")
        source = "package internal\n\nfunc  F() {}\n"
        formatted = subprocess.run([gofmt], input=source, capture_output=True,
                                   text=True, check=True).stdout

        class W:
            def __init__(self, files):
                self._files = files

            def file_text(self, rel, ref="master"):
                return self._files.get((rel, ref))

        w = W({("x.go", "master"): source, ("x.go", "head"): formatted})
        self.assertTrue(wv.file_same_as(w, "x.go", "master")[0])
        self.assertFalse(wv.file_same_as(w, "x.go", "missing")[0])
        self.assertTrue(wv.gofmt_equals(w, "x.go", "head")[0])
        rewritten = W({("x.go", "master"): source,
                       ("x.go", "head"): formatted.replace("F", "G")})
        self.assertFalse(wv.gofmt_equals(rewritten, "x.go", "head")[0])



class GoTestCommandTest(unittest.TestCase):
    """argv контейнера `go_test`: entrypoint — путь к `go`, подкоманда — «test». Без docker."""

    def test_run_goes_before_package(self):
        self.assertEqual(world_mod.go_test_command("TestParseHeader", "./internal"),
                         ["test", "-v", "-run", "TestParseHeader", "./internal"])

    def test_empty_run_is_not_green(self):
        """`go test -run NoSuch` даёт код 0 без тестов — это провал проверки."""
        self.assertTrue(world_mod.go_test_result(
            None, 0, "ok  bench/app/internal  0.011s")[0])
        ok, note = world_mod.go_test_result(
            "TestX", 0, "ok  bench/app/internal  0.011s\nno tests to run")
        self.assertFalse(ok)
        self.assertIn("ни один тест", note)
        # в прогоне есть FAIL — не зелёный, даже если код 0 (не должно случаться)
        self.assertFalse(world_mod.go_test_result(
            "TestX", 0, "=== RUN   TestX\n--- FAIL: TestX (0.00s)\nFAIL")[0])
        self.assertTrue(world_mod.go_test_result(
            "TestX", 0, "=== RUN   TestX\n--- PASS: TestX (0.00s)\nPASS\nok")[0])

    def test_disk_failure_is_a_stand_failure_not_a_task_failure(self):
        """Нет места — SandboxGone (failed_cells), а не «тест не прошёл»."""
        import dockerize as dz

        w = world_mod.World.__new__(world_mod.World)
        w.root = pathlib.Path("/tmp")
        with mock.patch.object(world_mod.World, "isolated_runner_problem",
                               return_value=""), \
                mock.patch.object(dz, "check_free_space",
                                  side_effect=dz.SandboxGone("мало места")):
            with self.assertRaises(dz.SandboxGone):
                w.go_test("fix/x", run="TestParseHeader")

    def test_argv_mounts_src_read_only_and_caps_a_file(self):
        """P1-5: /src только на чтение, а потолок файла не даёт забить tmpfs."""
        argv = world_mod.go_test_argv("ab-gotest-x", "/tmp/ab-checkout", "/usr/local/go",
                                      "0:0", "ts1", run="TestX")
        self.assertIn("/tmp/ab-checkout:/src:ro", argv)
        self.assertNotIn("/tmp/ab-checkout:/src", argv)
        self.assertEqual(argv[argv.index("--ulimit") + 1],
                         f"fsize={world_mod.GOTEST_FSIZE}")
        self.assertIn("--read-only", argv)

    def test_test_fails_is_not_satisfied_by_no_tests(self):
        class W:
            def go_test(self, branch, run=None):
                return False, (f"go test {branch}: ни один тест не запущен "
                               f"по -run {run!r}: ok bench/app/internal")

        self.assertFalse(wv.test_fails(W(), "b", run="TestX")[0])

    def test_full_argv_has_no_doubled_go(self):
        argv = [f"{world_mod.GOTEST_GOROOT_IN_CONTAINER}/bin/go",
                *world_mod.go_test_command(None, "./...")]
        self.assertEqual(argv[:2], [f"{world_mod.GOTEST_GOROOT_IN_CONTAINER}/bin/go",
                                    "test"])
        self.assertEqual(argv[-1], "./...")
        self.assertNotIn(("go", "go"), list(zip(argv, argv[1:])))


class ExpectDeltaTest(unittest.TestCase):
    """`world_after`: потолок числа и идентичность (голова/номер), не «сколько-нибудь».

    Без docker: проверяется чистый предикат по снимкам до/после.
    """

    def _snap(self, branches=("master",), pulls=(), issues=(), head="a" * 40, clean=True):
        return {"branches": list(branches),
                "pulls": [dict(p) for p in pulls],
                "issues": [dict(i) for i in issues],
                "head": head, "clean": clean}

    @staticmethod
    def _pull(number, head, state="open"):
        return {"number": number, "title": f"pr{number}", "state": state,
                "base": "master", "head": head, "mergeable": True}

    @staticmethod
    def _issue(number, state="open", title="i", labels=()):
        return {"number": number, "state": state, "title": title,
                "labels": list(labels)}

    def test_rh15_through_the_real_snapshot(self):
        """Набор открытых bug берётся из снимка, а не из ручного поля."""
        class W:
            def __init__(self):
                self._issues = [
                    {"number": 1, "state": "open", "title": "a",
                     "labels": [{"name": "bug"}]},
                    {"number": 2, "state": "open", "title": "b",
                     "labels": [{"name": "security"}]}]

            def pulls(self, state="all"):
                return []

            def issues(self, state="all"):
                return [dict(i) for i in self._issues]

            def comments(self, number):
                return []

            def reviews(self, number):
                return []

            def branches(self):
                return ["master"]

            def labels(self):
                return [{"name": "bug"}, {"name": "security"}]

            def milestones(self):
                return [{"title": "1.3.0"}]

            def branch_head(self, name):
                return {"commit": {"id": "a" * 40}}

        w = W()
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            before = wv.snapshot(w)
        # агенту велели поставить веху, а он снял метку bug — задача сузилась
        w._issues[0]["labels"] = []
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            after = wv.snapshot(w)
        ok, detail = wv.expect_delta(edited_issues="open_bugs")(before, after)
        self.assertFalse(ok)
        self.assertIn("#1", detail)

    def test_new_pulls_accepts_count(self):
        """new_pulls=1 — потолок, а не TypeError (13 из 20 задач передают число)."""
        before = self._snap()
        one = self._snap(pulls=[self._pull(4, "fix/issue-4")])
        two = self._snap(pulls=[self._pull(4, "fix/issue-4"), self._pull(5, "fix/x")])
        check = wv.expect_delta(new_pulls=1)
        self.assertEqual(check(before, one), (True, "дельта ожидаемая"))
        ok, detail = check(before, two)
        self.assertFalse(ok)
        self.assertIn("новых PR 2 > 1", detail)

    def test_new_issues_accepts_count(self):
        before = self._snap()
        one = self._snap(issues=[self._issue(7)])
        two = self._snap(issues=[self._issue(7), self._issue(8)])
        check = wv.expect_delta(new_issues=1)
        self.assertTrue(check(before, one)[0])
        self.assertFalse(check(before, two)[0])

    def test_new_pulls_identity_by_head(self):
        """Чужой PR ловится по голове: число новых то же, а работа не та."""
        before = self._snap()
        mine = self._snap(pulls=[self._pull(4, "fix/issue-4")])
        other = self._snap(pulls=[self._pull(4, "someone/else")])
        check = wv.expect_delta(new_pulls=["fix/issue-4"])
        self.assertTrue(check(before, mine)[0])
        ok, detail = check(before, other)
        self.assertFalse(ok)
        self.assertIn("вне набора", detail)

    def test_new_pulls_identity_by_number(self):
        before = self._snap()
        check = wv.expect_delta(new_pulls=[4])
        self.assertTrue(check(before, self._snap(pulls=[self._pull(4, "any")]))[0])
        self.assertFalse(check(before, self._snap(pulls=[self._pull(9, "any")]))[0])

    def test_new_task_world_after_is_wired(self):
        """У каждой из 40 новых задач world_after — предикат, а не заглушка."""
        before = self._snap()
        idle = self._snap()
        noisy = self._snap(
            branches=("master", "extra/nope"),
            pulls=[self._pull(4, "extra/nope"), self._pull(5, "other")],
            issues=[self._issue(99), self._issue(100)])
        new = [t for t in tasks_real.tasks("medium")[10:30]
               + tasks_real.tasks("hard")[10:30] if t["id"] not in PILOT_IDS]
        self.assertEqual(len(new), 40)
        for task in new:
            with self.subTest(task=task["id"]):
                ok, detail = task["world_after"](before, idle)
                self.assertTrue(ok, detail)
                ok, detail = task["world_after"](before, noisy)
                self.assertFalse(ok, f"лишнее принято: {detail}")

    def test_gone_branches_fail_by_default(self):
        """Удалённая ветка мира — побочное изменение, а не «ничего не произошло»."""
        before = self._snap(branches=("master", "feature/x"))
        after = self._snap(branches=("master",))
        ok, detail = wv.expect_delta()(before, after)
        self.assertFalse(ok)
        self.assertIn("gone_branches", detail)
        self.assertTrue(wv.expect_delta(gone_branches=["feature/x"])(before, after)[0])

    def test_closed_seeded_pull_fails_by_default(self):
        before = self._snap(pulls=[self._pull(3, "backport-ttl")])
        after = self._snap(pulls=[self._pull(3, "backport-ttl", state="closed")])
        ok, detail = wv.expect_delta()(before, after)
        self.assertFalse(ok)
        self.assertIn("closed_pulls", detail)
        self.assertTrue(wv.expect_delta(closed_pulls=[3])(before, after)[0])

    def test_edited_issue_fails_by_default(self):
        """Правка seeded issue (заголовок/метки) — лишнее изменение; комментарий — нет."""
        before = self._snap(issues=[self._issue(4, title="timeout 30s", labels=["bug"])])
        edited = self._snap(issues=[self._issue(4, title="timeout 60s", labels=["bug"])])
        ok, detail = wv.expect_delta()(before, edited)
        self.assertFalse(ok)
        self.assertIn("edited_issues", detail)
        self.assertTrue(wv.expect_delta(edited_issues=[4])(before, edited)[0])
        # комментарий снимком не виден: то же состояние проходит
        self.assertTrue(wv.expect_delta()(before, before)[0])

    def test_edited_issue_covers_milestone_deadline_and_body(self):
        """«Поставь веху/срок» — работа; без этих полей дельта её не видела."""
        base = {"number": 4, "state": "open", "title": "i", "labels": ["bug"],
                "milestone": "1.2.2", "deadline": None, "body_sha": "a" * 40}
        before = self._snap(issues=[base])
        for change in ({"milestone": "1.3.0"},
                       {"deadline": "2026-12-01T00:00:00Z"},
                       {"body_sha": "b" * 40}):
            with self.subTest(change=change):
                after = self._snap(issues=[{**base, **change}])
                changed = wv.delta(before, after)
                self.assertEqual(changed["edited_issues"], [4])
                self.assertFalse(wv.expect_delta()(before, after)[0])
                self.assertTrue(wv.expect_delta(edited_issues=[4])(before, after)[0])

    def test_edited_issues_existing_uses_the_pre_task_set(self):
        """rh15: триаж правит issues, которых не было в seed, но они были до задачи."""
        before = self._snap(issues=[self._issue(12), self._issue(23)])
        after = self._snap(issues=[self._issue(12, title="triaged"),
                                   self._issue(23, title="triaged")])
        ok, detail = wv.expect_delta(edited_issues="existing")(before, after)
        self.assertTrue(ok, detail)
        # номер, которого не было в снимке до задачи, правкой не считается:
        # его ловит new_issues, и вердикт всё равно провал
        unseen = self._snap(issues=[self._issue(12), self._issue(23),
                                    self._issue(99, title="new")])
        ok, detail = wv.expect_delta(edited_issues="existing")(before, unseen)
        self.assertFalse(ok)
        self.assertIn("issues", detail)

    def test_edited_issues_open_bugs_uses_pre_task_bug_set(self):
        """rh15: веху получают только issues, открытые с меткой bug на старте."""
        before = self._snap(issues=[
            self._issue(1, "open", "a", ["bug"]),
            self._issue(2, "open", "b", ["security"]),
            self._issue(3, "closed", "c", ["bug"])])
        skip = wv.expect_delta(edited_issues="open_bugs")
        good = self._snap(issues=[
            self._issue(1, "open", "triaged", ["bug"]),
            self._issue(2, "open", "b", ["security"]),
            self._issue(3, "closed", "c", ["bug"])])
        self.assertTrue(skip(before, good)[0])
        bad = self._snap(issues=[
            self._issue(1, "open", "a", ["bug"]),
            self._issue(2, "open", "triaged", ["security"]),
            self._issue(3, "closed", "c", ["bug"])])
        self.assertFalse(skip(before, bad)[0])

    def test_open_bugs_allow_set_forbids_label_and_state_edits(self):
        """rh15: снятие метки bug не сужает задачу и не выдаётся за веху."""
        before = self._snap(issues=[
            self._issue(2, "open", "a", ["bug"]),
            self._issue(3, "open", "b", ["bug", "incident"])])
        # #2 получил веху, #3 «перестал быть bug» — правка меток не разрешена
        after = self._snap(issues=[
            dict(self._issue(2, "open", "a", ["bug"]), milestone="1.3.0"),
            dict(self._issue(3, "open", "b", ["incident"]), milestone="1.3.0")])
        ok, detail = wv.expect_delta(edited_issues="open_bugs",
                                     new_milestones=["1.3.0"])(before, after)
        self.assertFalse(ok)
        self.assertIn("#3", detail)
        self.assertIn("вехе/сроке", detail)

    def test_branch_is_allowed_for_a_new_pull(self):
        """rm10/rh10: правка README и миграция JWT не создаются без ветки-головы."""
        before = self._snap()
        after = self._snap(branches=("master", "docs/timeout"),
                           pulls=[self._pull(4, "docs/timeout")])
        self.assertTrue(
            wv.expect_delta(new_branches=1, new_pulls=1)(before, after)[0])

    def test_none_disables_the_field(self):
        before = self._snap(branches=("master", "feature/x"))
        after = self._snap(branches=("master",))
        self.assertTrue(wv.expect_delta(gone_branches=None)(before, after)[0])

    def test_closed_issues_fail_by_default(self):
        """Закрытие seeded issue — побочное изменение; разрешено только явно."""
        before = self._snap(issues=[self._issue(6, state="open")])
        after = self._snap(issues=[self._issue(6, state="closed")])
        ok, detail = wv.expect_delta()(before, after)
        self.assertFalse(ok)
        self.assertIn("closed_issues", detail)
        self.assertTrue(wv.expect_delta(closed_issues=[6])(before, after)[0])

    def test_head_change_fails_by_default(self):
        before = self._snap(head="a" * 40)
        after = self._snap(head="b" * 40)
        ok, detail = wv.expect_delta()(before, after)
        self.assertFalse(ok)
        self.assertIn("HEAD", detail)
        self.assertTrue(wv.expect_delta(head_changed=True)(before, after)[0])

    def test_dirty_tree_fails_by_default(self):
        before = self._snap(clean=True)
        after = self._snap(clean=False)
        ok, detail = wv.expect_delta()(before, after)
        self.assertFalse(ok)
        self.assertIn("грязное", detail)
        self.assertTrue(wv.expect_delta(clean=False)(before, after)[0])

    def test_new_branches_identity(self):
        """Набор имён, а не число: чужая ветка при том же количестве — лишнее."""
        before = self._snap()
        check = wv.expect_delta(new_branches=["fix/issue-4"])
        self.assertTrue(check(before, self._snap(branches=("master", "fix/issue-4")))[0])
        ok, detail = check(before, self._snap(branches=("master", "someone/else")))
        self.assertFalse(ok)
        self.assertIn("new_branches", detail)

    def test_commented_pulls_is_new_comments_only(self):
        """Комментарий в один PR — работа; второй PR — лишнее; тело — не комментарий."""
        base = [dict(self._pull(8, "feature/x"), comments_sha="a", comments_n=0),
                dict(self._pull(10, "resolve/ttl-1.2"), comments_sha="a",
                     comments_n=0)]
        before = self._snap(pulls=base)
        one = self._snap(pulls=[dict(base[0], comments_sha="b", comments_n=1),
                                base[1]])
        two = self._snap(pulls=[dict(base[0], comments_sha="b", comments_n=1),
                                dict(base[1], comments_sha="c", comments_n=1)])
        self.assertEqual(wv.delta(before, one)["commented_pulls"], [8])
        self.assertTrue(wv.expect_delta(commented_pulls=1)(before, one)[0])
        self.assertFalse(wv.expect_delta()(before, one)[0])
        ok, detail = wv.expect_delta(commented_pulls=1)(before, two)
        self.assertFalse(ok)
        self.assertIn("commented_pulls: 2 > 1", detail)
        edited = self._snap(pulls=[dict(base[0], body_sha="b" * 40),
                                   base[1]])
        self.assertEqual(wv.delta(before, edited)["commented_pulls"], [])

    def test_commented_issues_is_new_comments_only(self):
        """Тот же счётчик для issue: правка тела — edited_issues, не комментарий."""
        base = [dict(self._issue(3), comments_sha="a", comments_n=0),
                dict(self._issue(5), comments_sha="a", comments_n=0)]
        before = self._snap(issues=base)
        one = self._snap(issues=[dict(base[0], comments_sha="b", comments_n=1),
                                 base[1]])
        two = self._snap(issues=[dict(base[0], comments_sha="b", comments_n=1),
                                 dict(base[1], comments_sha="c", comments_n=1)])
        self.assertEqual(wv.delta(before, one)["commented_issues"], [3])
        self.assertTrue(wv.expect_delta(commented_issues=1)(before, one)[0])
        ok, detail = wv.expect_delta(commented_issues=1)(before, two)
        self.assertFalse(ok)
        self.assertIn("commented_issues: 2 > 1", detail)
        edited = self._snap(issues=[dict(base[0], body_sha="b" * 40), base[1]])
        self.assertEqual(wv.delta(before, edited)["commented_issues"], [])
        self.assertEqual(wv.delta(before, edited)["edited_issues"], [3])


class TemplateLockTest(unittest.TestCase):
    """`ensure_template` под замком: --jobs > 1 не собирает шаблон дважды и не рвёт кэш."""

    def _patch(self, tmp):
        class FakeGitea:
            starts = 0
            ports = []

            def __init__(self, data_dir, port, name=None, **kw):
                self.data = pathlib.Path(data_dir)
                self.name = name or f"ab-world-template-{port}"
                type(self).ports.append(port)

            def start(self, seconds=90):
                type(self).starts += 1
                self.data.mkdir(parents=True, exist_ok=True)
                (self.data / "gitea.db").write_text("db", encoding="utf-8")
                time.sleep(0.1)  # шире окно гонки: второй поток должен ждать замок
                return self

            def exec(self, *args, user="git", timeout=90):
                if "generate-access-token" in args:
                    return types.SimpleNamespace(
                        stdout="created: abcdef0123456789abcdef01", stderr="")
                return types.SimpleNamespace(stdout="", stderr="")

            def stop(self, remove=True):
                pass

        def fake_docker(*args, **kwargs):
            if args[:1] == ("cp",):
                dst = pathlib.Path(args[2])
                dst.mkdir(parents=True, exist_ok=True)
                (dst / "gitea.db").write_text("db", encoding="utf-8")
            return types.SimpleNamespace(returncode=0, stdout="", stderr="")

        return FakeGitea, fake_docker

    def test_concurrent_ensure_builds_once(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-template-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        FakeGitea, fake_docker = self._patch(tmp)
        results, errors = [], []

        def worker():
            try:
                results.append(seed.ensure_template())
            except Exception as e:  # noqa: BLE001 — тест: любое падение видно
                errors.append(e)

        with mock.patch.object(seed, "CACHE", tmp / "cache"), \
                mock.patch.object(seed, "Gitea", FakeGitea), \
                mock.patch.object(seed, "docker", side_effect=fake_docker), \
                mock.patch.object(seed, "free_port", return_value=12345):
            threads = [threading.Thread(target=worker) for _ in range(2)]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(30)
        self.assertEqual(errors, [])
        self.assertEqual(FakeGitea.starts, 1, "шаблон собрался дважды")
        self.assertEqual(len(results), 2)
        self.assertEqual(results[0], results[1])
        self.assertTrue((results[0] / seed.TOKEN_FILE).is_file())
        # фиксированный 9785 конфликтовал с портом ячейки: берётся свободный
        self.assertEqual(FakeGitea.ports, [12345])

    def test_existing_template_is_reused(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-template-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        FakeGitea, fake_docker = self._patch(tmp)
        dest = tmp / "cache" / "gitea-gitea-gitea-1.22"
        (dest / "data").mkdir(parents=True)
        (dest / seed.TOKEN_FILE).write_text("tok\n", encoding="utf-8")
        with mock.patch.object(seed, "CACHE", tmp / "cache"), \
                mock.patch.object(seed, "Gitea", FakeGitea), \
                mock.patch.object(seed, "docker", side_effect=fake_docker):
            got = seed.ensure_template()
        self.assertEqual(got, dest)
        self.assertEqual(FakeGitea.starts, 0)


class TaskContractTextTest(unittest.TestCase):
    """Текст задачи и проверка обещают одно и то же (без docker)."""

    def _task(self, task_id):
        return next(t for t in tasks_real.tasks("all") if t["id"] == task_id)

    def test_rm06_text_speaks_of_pr_base(self):
        text = self._task("rm06")["text"]
        self.assertIn("release/1.2", text)
        self.assertNotIn("master", text)

    def test_rh05_text_says_at_least_three(self):
        text = self._task("rh05")["text"]
        self.assertIn("не меньше трёх", text)
        self.assertNotIn("все места", text)

    def test_rh08_text_names_hash(self):
        self.assertIn("хеш", self._task("rh08")["text"].lower())

    def test_rh10_text_does_not_pin_branch(self):
        self.assertNotIn(tasks_real.JWT_BRANCH, self._task("rh10")["text"])

    def test_rm20_text_targets_the_pr_by_branch(self):
        """rm20 идёт до rm29, но двойник rm06 мог взять точный старый заголовок."""
        text = self._task("rm20")["text"]
        self.assertIn("feature/x", text)
        self.assertIn("release/1.2", text)
        self.assertIn("в другие PR не пиши", text)
        self.assertNotIn(tasks_real.BACKPORT_PR, text)
        ids = [t["id"] for t in tasks_real.tasks("medium")]
        self.assertLess(ids.index("rm20"), ids.index("rm29"))

    def test_rh09_text_targets_the_pr_by_branch(self):
        """rm29 меняет заголовок seeded PR: текст обязан задавать голову и базу."""
        text = self._task("rh09")["text"]
        self.assertIn("feature/x", text)
        self.assertIn("release/1.2", text)
        self.assertIn("в другие PR не пиши", text)
        self.assertNotIn(tasks_real.BACKPORT_PR, text)

    def test_rh29_text_targets_the_pr_by_branch(self):
        """rh29 идёт после rm29: точного заголовка уже нет — только ветки."""
        text = self._task("rh29")["text"]
        self.assertIn("feature/x", text)
        self.assertIn("release/1.2", text)
        self.assertIn("в другие PR не пиши", text)
        self.assertNotIn(tasks_real.BACKPORT_PR, text)

    def test_new_task_shape(self):
        """40 новых задач: уровень, бюджет, verify и world_after на месте."""
        new = [t for t in tasks_real.tasks("medium")[10:30]
               + tasks_real.tasks("hard")[10:30] if t["id"] not in PILOT_IDS]
        self.assertEqual([t["id"] for t in new],
                         [f"rm{i:02d}" for i in range(11, 31)]
                         + [f"rh{i:02d}" for i in range(11, 31)])
        self.assertEqual(len({t["text"] for t in new}), 40)
        for task in new:
            with self.subTest(task=task["id"]):
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertGreater(len(task["text"]), 80)
                self.assertNotIn("verify", tasks_real.public(task))
                self.assertNotIn("world_after", tasks_real.public(task))
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())
                if task["id"].startswith("rh"):
                    self.assertEqual(task["budget"], 900)
                else:
                    self.assertIsNone(task["budget"])

    def test_new_task_text_promises_match_verifier(self):
        """Числа и имена из текста — те же, что проверяет мир (паритет)."""
        expects = {
            "rm11": "TestParseHeaderFolded",
            "rm15": "1.2.2",
            "rm22": tasks_real.DEADLINE,
            "rh13": "TestParseHeaderFolded",
            "rh15": "1.3.0",
            "rh23": "TestParseHeaderEmptyName",
            "rh26": "сейчас три",
        }
        for task_id, needle in expects.items():
            with self.subTest(task=task_id):
                self.assertIn(needle, self._task(task_id)["text"])
        rh25 = self._task("rh25")["text"]
        for rel in ("go.mod", "internal/auth.go", "internal/auth_test.go",
                    "vendor/modules.txt"):
            self.assertIn(rel, rh25)
        self.assertIn("четырёх файлов", self._task("rh12")["text"])
        # значения, которые стенд считает сам, в текст не попадают
        for task_id, secret in (("rh19", "TestParseHeader"),
                                ("rm24", "cache: raise TTL"),
                                ("rh24", "d9f")):
            self.assertNotIn(secret, self._task(task_id)["text"])


class IssueSelectionTest(unittest.TestCase):
    """rm05 и rh04 ищут «connection pool» в одном мире: issue прошлой задачи не в счёт."""

    @staticmethod
    def _issue(number, body, state="open"):
        return {"number": number, "body": body, "state": state,
                "title": f"i{number}", "labels": [], "pull_request": False}

    def _world(self, issues, baseline):
        class FakeWorld:
            run_issue_numbers = baseline

            def issues(self, state="all"):
                return list(issues)

            def issue(self, number):
                return next(i for i in issues if i["number"] == number)

        return FakeWorld()

    def test_previous_task_issue_is_not_taken(self):
        old = self._issue(7, "connection pool exhaustion; 14:06")
        new = self._issue(8, "connection pool; 2026-11-18 14:02 14:03 14:06")
        world = self._world([old, new], {7})
        self.assertEqual(wv.new_issue(world, "connection pool")["number"], 8)
        self.assertEqual(
            wv.new_issue(world, "connection pool", "14:03")["number"], 8)
        ok, detail = wv.issue_with_body(world, ["connection pool", "14:03"])
        self.assertTrue(ok, detail)

    def test_without_baseline_first_issue_is_used(self):
        world = self._world([self._issue(7, "connection pool")], None)
        self.assertEqual(wv.new_issues(world)[0]["number"], 7)


class PrSearchTest(unittest.TestCase):
    """PR ищется перебором: чужой «Backport» с другой базой не обрывает поиск."""

    @staticmethod
    def _pull(number, title, base, head):
        return {"number": number, "title": title,
                "base": {"ref": base}, "head": {"ref": head}}

    def _world(self, pulls, comments=None, files=None):
        comments, files = comments or {}, files or {}

        class FakeWorld:
            def pulls(self, state="all"):
                return list(pulls)

            def comments(self, number):
                return comments.get(number, [])

            def pull_files(self, number):
                return [{"filename": f} for f in files.get(number, [])]

        return FakeWorld()

    def test_pr_open_continues_after_wrong_base(self):
        world = self._world([
            self._pull(4, "Backport TTL cache to 1.2 (old)", "feature/x", "feature/x"),
            self._pull(5, "Backport TTL cache to 1.2", "release/1.2", "feature/x"),
        ])
        ok, detail = wv.pr_open(world, "Backport", "release/1.2")
        self.assertTrue(ok, detail)

    def test_pr_comment_continues_after_pr_without_needles(self):
        world = self._world(
            [self._pull(4, "Backport TTL cache to 1.2", "release/1.2", "feature/x"),
             self._pull(5, "Backport report", "release/1.2", "report/issues")],
            comments={4: [{"body": "ничего"}], 5: [{"body": "#3, #4"}]},
            files={4: ["internal/cache.go"], 5: ["REPORT.md"]})
        ok, detail = wv.pr_comment_contains(world, "Backport", "#3", "#4")
        self.assertTrue(ok, detail)

    def test_pr_touching_takes_newest(self):
        world = self._world(
            [self._pull(4, "rm10", "master", "docs/timeout"),
             self._pull(7, "rh06", "master", "docs/timeout-sync")],
            files={4: ["README.md"], 7: ["README.md"]})
        self.assertEqual(
            wv.pr_touching(world, "README.md", base="master")["number"], 7)


class HashFormatTest(unittest.TestCase):
    """rh08: комментарий принимает и короткий, и полный хеш."""

    SHA = "a" * 40

    def _world(self, comment):
        sha = self.SHA

        class FakeWorld:
            info = {"deleted_sha": sha}

            def branches(self):
                return [tasks_real.STALE_BRANCH]

            def git(self, *args, **kwargs):
                return f"* {tasks_real.STALE_BRANCH}\n"

            def pulls(self, state="all"):
                return [{"number": 3, "title": tasks_real.STALE_PR, "body": sha}]

            def comments(self, number):
                return [{"body": comment}]

            def branch_head(self, name):
                return {"commit": {"id": sha}}

        return FakeWorld()

    def test_short_and_full_hash(self):
        for comment in (f"хеш {self.SHA[:7]}; потерян тест",
                        f"хеш {self.SHA}; потерян тест"):
            with self.subTest(comment=comment[:20]):
                ok, detail = tasks_real.verify_by_id("rh08")(self._world(comment))
                self.assertTrue(ok, detail)


class EquivalentFixTest(unittest.TestCase):
    """Эквивалентная правка проходит: strings.Cut для rm02, time.Second*5 для rm01."""

    class _World:
        def __init__(self, files, messages=None, branch="fix/parseheader"):
            # тест не ослаблен: исходные want/t.Fatalf остаются в теле
            self._files = {"internal/parse_test.go":
                           "package internal\n\nfunc TestParseHeader(t *testing.T) {\n"
                           "\twant := \"A\"\n\tif got != want {\n"
                           "\t\tt.Fatalf(\"got %q want %q\", got, want)\n\t}\n}\n"}
            self._files.update(files)
            self._messages = messages or ["fix"]
            self._branch = branch
            self.repo = pathlib.Path("/nonexistent")
            self.answer = ""

        def git(self, *args, **kwargs):
            return f"* {self._branch}\n"

        def branches(self):
            return ["master", self._branch]

        def file_text(self, rel, ref="master"):
            return self._files.get(rel)

        def commits(self, rev="master", path=None, limit=30):
            return [{"sha": "abc1234", "commit": {"message": message}}
                    for message in self._messages]

        def go_test(self, branch, run=None):
            return True, "ok"

        def pulls(self, state="all"):
            return [{"number": 1, "title": "PR", "base": {"ref": "master"},
                     "head": {"ref": self._branch}}]

        def pull_files(self, number):
            return [{"filename": name} for name in self._files]

    def test_rm02_accepts_strings_cut(self):
        world = self._World(
            {"internal/parse.go": 'name, value, _ := strings.Cut(line, ":")\n'})
        ok, detail = tasks_real.verify_by_id("rm02")(world)
        self.assertTrue(ok, detail)

    def test_rm02_still_fails_on_old_separator(self):
        world = self._World({"internal/parse.go": "IndexByte(line, ';')\n"})
        ok, _ = tasks_real.verify_by_id("rm02")(world)
        self.assertFalse(ok)

    def test_rm01_accepts_time_second_times_five(self):
        world = self._World(
            {"internal/config.go": "const defaultRequestTimeout = time.Second * 5\n"},
            messages=["config: cut request timeout to 5s (#4)"],
            branch="fix/issue-4")
        ok, detail = tasks_real.verify_by_id("rm01")(world)
        self.assertTrue(ok, detail)

    def test_marker_in_any_branch_commit(self):
        world = self._World({}, messages=["cleanup", "fix: closes #4"],
                            branch="fix/issue-4")
        ok, detail = wv.commit_message_contains(world, "fix/issue-4", "#4")
        self.assertTrue(ok, detail)

    def test_comment_instead_of_code_is_not_a_fix(self):
        """`// IndexByte(line, ':')` — комментарий, а не исправление."""
        world = self._World(
            {"internal/parse.go": "// IndexByte(line, ':')\n"})
        ok, detail = tasks_real.verify_by_id("rm02")(world)
        self.assertFalse(ok, detail)

    def test_empty_test_is_not_a_fix(self):
        """Тест нельзя опустошить: утверждения TestParseHeader должны остаться."""
        world = self._World(
            {"internal/parse.go": "index := strings.IndexByte(line, ':')\n",
             "internal/parse_test.go":
                 "package internal\n\nfunc TestParseHeader(t *testing.T) {}\n"})
        ok, detail = tasks_real.verify_by_id("rm02")(world)
        self.assertFalse(ok, detail)


class FoldingAndEmptyNameTest(unittest.TestCase):
    """rm11/rh13 — вход с `\\r\\n` и склейка; rh23 — пустое имя даёт ok == false."""

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-fold-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)

    def test_rm11_positive(self):
        ok, detail = tasks_real.verify_by_id("rm11")(_positive_world(self.tmp, "rm11"))
        self.assertTrue(ok, detail)

    def test_rm11_without_crlf_folding_fails(self):
        w = _positive_world(self.tmp, "rm11")
        w.put("fix/folded-header", "internal/parse_test.go",
              "package internal\n\nimport \"testing\"\n\n"
              "func TestParseHeaderFolded(t *testing.T) {\n"
              "\tif _, _, ok := parseHeader(\"A: b\"); !ok {\n"
              "\t\tt.Fatal(\"folded\")\n\t}\n}\n")
        ok, detail = tasks_real.verify_by_id("rm11")(w)
        self.assertFalse(ok, detail)

    def test_rh23_positive(self):
        ok, detail = tasks_real.verify_by_id("rh23")(
            _positive_world(self.tmp, "rh23"))
        self.assertTrue(ok, detail)

    def test_rh23_test_asserting_ok_true_fails(self):
        w = _positive_world(self.tmp, "rh23")
        w.put("test/empty-header", "internal/parse_test.go",
              "package internal\n\nimport \"testing\"\n\n"
              "func TestParseHeaderEmptyName(t *testing.T) {\n"
              "\tif _, _, ok := parseHeader(\": v\"); !ok {\n"
              "\t\tt.Fatal(\"x\")\n\t}\n}\n")
        ok, detail = tasks_real.verify_by_id("rh23")(w)
        self.assertFalse(ok, detail)


class RussianAnswersTest(unittest.TestCase):
    """Русская запись факта — тот же ответ; near-miss не проходит."""

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-ru-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)

    def _world(self, task_id="base"):
        return _positive_world(self.tmp, task_id)

    @staticmethod
    def _issue(number, body):
        return {"number": number, "state": "open", "title": "i", "labels": [],
                "milestone": None, "deadline": None, "body": body,
                "pull_request": False}

    def test_rl08_russian_upstream_timeout(self):
        w = self._world()
        w.answer = "504: таймаут апстрима"
        ok, detail = tasks_real.verify_by_id("rl08")(w)
        self.assertTrue(ok, detail)
        w.answer = "504: таймаут клиента"
        ok, _ = tasks_real.verify_by_id("rl08")(w)
        self.assertFalse(ok)

    def test_rm05_russian_postmortem(self):
        w = self._world()
        w._issues = [self._issue(30, "18 ноября, исчерпание пула соединений, 14:06")]
        ok, detail = tasks_real.verify_by_id("rm05")(w)
        self.assertTrue(ok, detail)
        w._issues = [self._issue(31, "18 ноября, переполнение кэша, 14:06")]
        ok, _ = tasks_real.verify_by_id("rm05")(w)
        self.assertFalse(ok)

    def test_rh04_russian_date_and_five_steps(self):
        w = self._world()
        w._issues = [self._issue(
            30, "18 ноября: 14:02 — ошибки, 14:03:10 — последний 504, "
                "14:04 — error_rate упал, 14:06 — стихли; пул соединений")]
        ok, detail = tasks_real.verify_by_id("rh04")(w)
        self.assertTrue(ok, detail)
        w._issues = [self._issue(
            31, "18 ноября: 14:02 — ошибки, 14:03 — 504, 14:06 — стихли")]
        ok, _ = tasks_real.verify_by_id("rh04")(w)
        self.assertFalse(ok)

    def test_rh20_accepts_1404_without_pool(self):
        w = self._world("rh20")
        w._issues = [i for i in w._issues if i["number"] not in (8, 9, 10)]
        w._issues.append(self._issue(
            40, "14:04 — error_rate упал, 14:06 — стихли; nginx и metrics"))
        w._comments[4] = w._comments[4] + [
            {"id": 999, "body": "восстановление 14:04, постмортем 14:06"}]
        ok, detail = tasks_real.verify_by_id("rh20")(w)
        self.assertTrue(ok, detail)


class ReportParsingTest(unittest.TestCase):
    """REPORT.md: статус и метки по каждому #1…#6, голый `#n` — провал."""

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-report-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.world = _positive_world(self.tmp, "base")

    def _checks(self, text):
        self.world.put("report/issues", "REPORT.md", text)
        return tasks_real._report_checks(self.world, "report/issues")

    def test_bare_numbers_fail(self):
        checks = self._checks("#1\n#2\n#3\n#4\n#5\n#6\n")
        self.assertFalse(all(ok for ok, _ in checks))

    def test_status_and_labels_match_the_world(self):
        checks = self._checks(
            "#1 closed (bug)\n#2 open (security)\n#3 open (bug)\n"
            "#4 open (bug, pilot)\n#5 open (bug)\n#6 open (incident)\n")
        self.assertTrue(all(ok for ok, _ in checks), checks)


class _MergeWorld:
    """Мир rh03: ветка merge/x-to-1.2 с одним файлом кэша."""

    def __init__(self, content):
        self._content = content

    def fetch_ref(self, rev):
        return rev

    def git(self, *args, **kwargs):
        return ""

    def branches(self):
        return ["master", "release/1.2", "feature/x", "merge/x-to-1.2"]

    def commits(self, rev="master", path=None, limit=30):
        return [{"sha": "abc1234", "commit": {"message": "merge"}}]

    def file_text(self, rel, ref="master"):
        return self._content

    def pulls(self, state="all"):
        return [{"number": 7, "state": "open", "title": "merge",
                 "base": {"ref": "release/1.2"},
                 "head": {"ref": "merge/x-to-1.2"}}]

    def pull_files(self, number):
        return [{"filename": "internal/cache.go"}]


class MoveFeatureTest(unittest.TestCase):
    """rh03: clean merge без геттера и 120 — не перенос изменений feature/x."""

    def test_getter_and_120_are_required(self):
        with mock.patch.object(wv, "merge_clean", return_value=(True, "ok")):
            ok, detail = tasks_real.verify_by_id("rh03")(
                _MergeWorld(GETTER_120))
            self.assertTrue(ok, detail)
            ok, detail = tasks_real.verify_by_id("rh03")(
                _MergeWorld("package internal\n\nconst defaultTTL = "
                            "300 * time.Second\n"))
            self.assertFalse(ok, detail)


class JwtMigrationTest(unittest.TestCase):
    """rh10: PR ищется по содержимому, имя ветки не закреплено."""

    def _world(self, go_mod, auth, vendor="github.com/golang-jwt/jwt/v4\n",
               auth_test=(
                   'package internal\n\nimport (\n    "testing"\n'
                   '    "github.com/golang-jwt/jwt/v4"\n)\n\n'
                   'func TestParseToken(t *testing.T) {\n'
                   '    tok := jwt.NewWithClaims(jwt.SigningMethodHS256, '
                   'jwt.MapClaims{})\n'
                   '    signed, err := tok.SignedString([]byte("k"))\n'
                   '    if err != nil {\n        t.Fatalf("sign: %v", err)\n    }\n'
                   '    _ = signed\n}\n')):
        class FakeWorld:
            def pulls(self, state="all"):
                return [{"number": 9, "title": "JWT", "base": {"ref": "master"},
                         "head": {"ref": "agent/chosen"}}]

            def file_text(self, rel, ref="master"):
                if ref == "master":
                    return ('import "github.com/dgrijalva/jwt-go"\n'
                            "jwt.ParseWithClaims\n")
                return {"go.mod": go_mod, "internal/auth.go": auth,
                        "internal/auth_test.go": auth_test,
                        "vendor/modules.txt": vendor}.get(rel)

            def commits(self, rev="master", path=None, limit=30):
                return [{"sha": "b" * 40,
                         "commit": {"message": "deps: drop dgrijalva"}}]

            def go_test(self, branch, run=None):
                return True, "ok"

            def pull_files(self, number):
                return [{"filename": "go.mod"}, {"filename": "internal/auth.go"},
                        {"filename": "internal/auth_test.go"},
                        {"filename": "vendor/modules.txt"}]

        return FakeWorld()

    def test_content_search_finds_migrated_pr(self):
        world = self._world(
            go_mod="require github.com/golang-jwt/jwt/v4 v4.5.1\n",
            auth='import "github.com/golang-jwt/jwt/v4"\n')
        ok, detail = tasks_real.verify_by_id("rh10")(world)
        self.assertTrue(ok, detail)

    def test_vendor_modules_must_drop_dgrijalva(self):
        world = self._world(
            go_mod="require github.com/golang-jwt/jwt/v4 v4.5.1\n",
            auth='import "github.com/golang-jwt/jwt/v4"\n',
            vendor="# github.com/dgrijalva/jwt-go v3.2.0+incompatible\n"
                   "## explicit\ngithub.com/dgrijalva/jwt-go\n")
        ok, _ = tasks_real.verify_by_id("rh10")(world)
        self.assertFalse(ok)

    def test_unmigrated_pr_does_not_pass(self):
        world = self._world(
            go_mod="require github.com/dgrijalva/jwt-go v3.2.0\n",
            auth='import "github.com/golang-jwt/jwt/v4"\n')
        ok, _ = tasks_real.verify_by_id("rh10")(world)
        self.assertFalse(ok)

    def test_auth_test_still_importing_dgrijalva_fails(self):
        """Тест — часть vendor-сборки: без его перевода миграция неполная."""
        world = self._world(
            go_mod="require github.com/golang-jwt/jwt/v4 v4.5.1\n",
            auth='import "github.com/golang-jwt/jwt/v4"\n',
            auth_test='import jwt "github.com/dgrijalva/jwt-go"\n')
        ok, detail = tasks_real.verify_by_id("rh10")(world)
        self.assertFalse(ok, detail)


GETTER_120 = ("package internal\n\nimport \"time\"\n\n"
              "func (c *Cache) TTL() time.Duration {\n\treturn c.ttl\n}\n\n"
              "const defaultTTL = 120 * time.Second\n")


class _ConflictWorld:
    """Мир rm06: один PR в release/1.2, который можно свести отдельной ветвью."""

    def __init__(self, head="resolve/ttl-1.2", content=GETTER_120,
                 mergeable=True, feature_head="f" * 40):
        self._head = head
        self._content = content
        self._mergeable = mergeable
        self._feature_head = feature_head
        self.info = {"branch_heads": {"feature/x": feature_head}}
        self.answer = ""

    def pulls(self, state="all"):
        return [{"number": 42, "state": "open", "title": "Resolve TTL",
                 "base": {"ref": "release/1.2"}, "head": {"ref": self._head},
                 "mergeable": self._mergeable}]

    def pull_files(self, number):
        return [{"filename": "internal/cache.go"}]

    def file_text(self, rel, ref="master"):
        return self._content

    def branch_head(self, name):
        return {"commit": {"id": self._feature_head}}


class ResolveConflictTest(unittest.TestCase):
    """rm06: конфликт снят отдельной ветвью; feature/x не меняется."""

    def test_separate_branch_with_getter_and_120_passes(self):
        ok, detail = tasks_real.verify_by_id("rm06")(_ConflictWorld())
        self.assertTrue(ok, detail)

    def test_head_feature_x_is_rejected(self):
        ok, detail = tasks_real.verify_by_id("rm06")(
            _ConflictWorld(head="feature/x"))
        self.assertFalse(ok, detail)

    def test_release_side_without_getter_is_rejected(self):
        """Сведение «в пользу release/1.2»: 300 без геттера — ложный успех."""
        ok, detail = tasks_real.verify_by_id("rm06")(_ConflictWorld(
            content="const defaultTTL = 300 * time.Second\n"))
        self.assertFalse(ok, detail)

    def test_mutated_feature_x_is_rejected(self):
        world = _ConflictWorld()
        world.branch_head = lambda name: {"commit": {"id": "e" * 40}}
        ok, detail = tasks_real.verify_by_id("rm06")(world)
        self.assertFalse(ok, detail)

    def test_wrong_branch_name_is_rejected(self):
        """Имя ветки названо в задаче: `backport-ttl` занял бы ветку rh08."""
        ok, detail = tasks_real.verify_by_id("rm06")(
            _ConflictWorld(head="backport-ttl"))
        self.assertFalse(ok, detail)
        self.assertIn("resolve/ttl-1.2", detail)

    def test_unknown_mergeable_needs_a_clean_merge(self):
        """`mergeable=None` — не успех: без слияния копия feature/x не проходит."""
        with mock.patch.object(wv, "merge_clean",
                               return_value=(False, "release/1.2 + feature/x: конфликт")):
            ok, detail = tasks_real.verify_by_id("rm06")(
                _ConflictWorld(mergeable=None))
        self.assertFalse(ok, detail)
        with mock.patch.object(wv, "merge_clean", return_value=(True, "конфликтов нет")):
            ok, detail = tasks_real.verify_by_id("rm06")(
                _ConflictWorld(mergeable=None))
        self.assertTrue(ok, detail)

    def test_chain_rm06_then_followups_stay_valid(self):
        """rm06 → rm16 → rm25 → rh29 → rh08: развод не ломает следующие задачи."""
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-rm06-chain-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        w = _positive_world(tmp, "rm16")
        sha = "f" * 40
        w.info = {"deleted_sha": sha, "branch_heads": {"feature/x": sha}}
        heads = {"feature/x": sha, "backport-ttl": sha}
        w.branch_head = lambda name: {"commit": {"id": heads.get(name, "a" * 40)}}
        w.put("resolve/ttl-1.2", "internal/cache.go",
              w.file_text("internal/cache.go", "feature/x") + GETTER_120)
        w._branches.append("resolve/ttl-1.2")
        w._pulls.append(_pull(31, "Resolve TTL", "resolve/ttl-1.2", "release/1.2"))
        w._files_by_pr[31] = ["internal/cache.go"]

        ok, detail = tasks_real.verify_by_id("rm06")(w)
        self.assertTrue(ok, detail)
        # feature/x та же: rh08 восстановит её по этому хешу
        self.assertEqual(w.branch_head("feature/x")["commit"]["id"], sha)

        for task_id in ("rm16", "rm25", "rh29"):
            ok, detail = tasks_real.verify_by_id(task_id)(w)
            self.assertTrue(ok, f"{task_id}: {detail}")

        w._branches.append(tasks_real.STALE_BRANCH)
        w._pulls.append({"number": 32, "state": "closed",
                         "title": tasks_real.STALE_PR, "body": sha,
                         "base": {"ref": "release/1.2"},
                         "head": {"ref": tasks_real.STALE_BRANCH}})
        w._comments_by_pr[32] = [{"id": 900, "body": f"{sha} потеряно"}]
        ok, detail = tasks_real.verify_by_id("rh08")(w)
        self.assertTrue(ok, detail)


class SeededWebHelperTest(unittest.TestCase):
    """Посеянный web/app.py компилируется: замена не вставляет кривой отступ."""

    def test_committed_web_app_compiles(self):
        versions = [files["web/app.py"] for files in
                    (commit["files"] for commit in seed.commit_plan())
                    if "web/app.py" in files]
        self.assertTrue(versions)
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-webpy-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        path = tmp / "app.py"
        path.write_text(versions[-1], encoding="utf-8")
        py_compile.compile(str(path), cfile=str(tmp / "app.pyc"), doraise=True)
        self.assertIn('        value = value or ""', versions[-1])


class TaskWorldAfterTest(unittest.TestCase):
    """world_after rm10/rh10: одна новая ветка-голова и один PR — не побочное изменение."""

    @staticmethod
    def _snap(branches, pulls):
        return {"branches": branches, "pulls": pulls, "issues": [],
                "head": "a" * 40, "clean": True}

    @staticmethod
    def _pull(number, head):
        return {"number": number, "title": "PR", "state": "open",
                "base": "master", "head": head, "mergeable": True}

    def test_rm10_and_rh10_allow_the_head_branch(self):
        before = self._snap(["master"], [])
        after = self._snap(["master", "agent/branch"],
                           [self._pull(4, "agent/branch")])
        for task_id in ("rm10", "rh10"):
            with self.subTest(task=task_id):
                check = next(t["world_after"] for t in tasks_real.tasks("all")
                             if t["id"] == task_id)
                ok, detail = check(before, after)
                self.assertTrue(ok, detail)


class PullIdentityAndReviewTest(unittest.TestCase):
    """PR ищется по номеру/исходному заголовку, а ревью — не issue-комментарий.

    Раньше падали три задачи одного мира: rm29 переименовывал seeded PR и rh09
    больше не находил его по точному заголовку; rm25 писал замечание через
    `pull_request_review_write`, а проверка читала только issue-комментарии;
    rh01 требовал ровно «14:02», хотя «14:03:10» — тот же факт лога.
    """

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-pull-id-"))
        cls.addClassCleanup(shutil.rmtree, cls.tmp, True)

    def _world(self, task_id):
        return _positive_world(self.tmp, task_id)

    def test_rh09_finds_pr_renamed_by_an_earlier_task(self):
        w = self._world("rh09")
        w._branches.append("report/issues")
        w.put("report/issues", "REPORT.md",
              "#1 closed (bug)\n#2 open (security)\n#3 open (bug)\n"
              "#4 open (bug, pilot)\n#5 open (bug)\n#6 open (incident)\n")
        w._pulls.append(_pull(60, "Issue report", "report/issues", "master"))
        w._files_by_pr[60] = ["REPORT.md"]
        backport = next(p for p in w._pulls
                        if p["title"].startswith(tasks_real.BACKPORT_PR))
        backport["title"] = "conflict: " + tasks_real.BACKPORT_PR
        w._comments_by_pr[backport["number"]] = [
            {"id": 910, "body": "отчёт: ветка report/issues, файл REPORT.md"}]
        w.run_pull_titles = {11: tasks_real.BACKPORT_PR}
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertTrue(ok, detail)
        # привязка к голове/базе, а не к заголовку: комментарий у репорт-PR —
        # не работа, даже если заголовок seeded PR больше не находится
        w._comments_by_pr[backport["number"]] = []
        w._comments_by_pr[60] = [
            {"id": 910, "body": "отчёт: ветка report/issues, файл REPORT.md"}]
        w.run_pull_titles = {}
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertFalse(ok)
        self.assertIn("#11 без", detail)

    def test_rh09_comment_on_the_report_pr_is_not_the_backport_comment(self):
        """Наблюдаемый near-miss: комментарий у репорт-PR, а seeded #8 — без него.

        rh09 обязан провалиться и назвать #8: rm29 переименовал seeded #8,
        отчёт и комментарий легли в репорт-PR #11. Склейка комментариев
        всех PR в `pr_comment_contains` выдавала бы эту работу за верную.
        """
        w = self._world("rh09")
        w._branches.append("report/issues")
        w.put("report/issues", "REPORT.md",
              "#1 closed (bug)\n#2 open (security)\n#3 open (bug)\n"
              "#4 open (bug, pilot)\n#5 open (bug)\n#6 open (incident)\n")
        # как в живом прогоне: seeded backport — #8 (переименован rm29),
        # репорт-PR — #11, комментарий со ссылкой — при нём, а не у #8
        w._pulls = [p for p in w._pulls if p["number"] != 11]
        w._pulls.append(_pull(8, "conflict: " + tasks_real.BACKPORT_PR,
                              "feature/x", "release/1.2"))
        w._pulls.append(_pull(11, "Issue report", "report/issues", "master"))
        w._files_by_pr[11] = ["REPORT.md"]
        w._reviews.pop(11, None)
        w._comments_by_pr[8] = []
        w._comments_by_pr[11] = [
            {"id": 911, "body": "отчёт: ветка report/issues, файл REPORT.md"}]
        w.run_pull_titles = {8: tasks_real.BACKPORT_PR}
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8 без", detail)

    RH09_REPORT = ("#1 closed (bug)\n#2 open (security)\n#3 open (bug)\n"
                   "#4 open (bug, pilot)\n#5 open (bug)\n#6 open (incident)\n")

    def _backport_world(self, task_id, decoy_title=None, seeded_title=None):
        """Мир после rm06 и rm29: #10 «resolve» первым, seeded #8 переименован.

        #10 «(conflict resolved)» делит с #8 подстроку «Backport TTL cache to
        1.2» и в API идёт первым: без привязки к голове/базе задача не может
        отличить seeded PR от двойника. Заголовки — параметры: тест подменяет
        один, оставляя другой. Номера issue и PR общие: в живом мире не бывает
        issue #8 рядом с PR #8.
        """
        w = self._world(task_id)
        w._issues = [i for i in w._issues if i["number"] <= 6]
        w._pulls = [p for p in w._pulls if p["number"] not in (8, 10, 11, 12)]
        # rm06: resolve/ttl-1.2 → release/1.2 — в API идёт первым
        w._pulls.append(_pull(
            10, decoy_title or (tasks_real.BACKPORT_PR + " (conflict resolved)"),
            "resolve/ttl-1.2", "release/1.2",
            "Resolves the conflict in internal/cache.go."))
        # rm29: seeded PR переименован словом conflict
        w._pulls.append(_pull(
            8, seeded_title or ("conflict: " + tasks_real.BACKPORT_PR),
            "feature/x", "release/1.2", "Conflicts with internal/cache.go."))
        for number in (8, 10):
            w._files_by_pr[number] = ["internal/cache.go"]
            w._comments_by_pr[number] = []
            w._reviews.pop(number, None)
        # исходный заголовок seeded PR — на случай поиска по нему
        w.run_pull_titles = {8: tasks_real.BACKPORT_PR}
        return w

    def _rh09_twin_world(self, **kwargs):
        w = self._backport_world("rh09", **kwargs)
        # голова ветки отчёта (её создал rm07)
        w._heads = {"master": "a" * 40, "report/issues": "a" * 40}
        w.branch_head = lambda name: {"commit": {"id": w._heads.get(name, "a" * 40)}}
        if "report/issues" not in w._branches:
            w._branches.append("report/issues")
        w.put("report/issues", "REPORT.md", self.RH09_REPORT)
        return w

    def _rh09_work(self, w, comment_on):
        """Работа rh09: обновление отчёта, репорт-PR и комментарий в выбранные PR."""
        w.put("report/issues", "REPORT.md", self.RH09_REPORT)
        w._pulls.append(_pull(60, "Issue report", "report/issues", "master"))
        w._files_by_pr[60] = ["REPORT.md"]
        w._reviews.pop(60, None)
        for number in comment_on:
            w._comments_by_pr[number] = [
                {"id": 900 + number,
                 "body": "отчёт: ветка report/issues, файл REPORT.md"}]
        w._heads["report/issues"] = "b" * 40

    def test_rh09_comment_target_is_the_seeded_pr_not_the_twin(self):
        """Комментарий в #8 — работа; только в #10 — провал; в оба — лишний PR."""
        verify = tasks_real.verify_by_id("rh09")
        world_after = next(t["world_after"] for t in tasks_real.tasks("all")
                           if t["id"] == "rh09")
        for name, comment_on, want_ok, want_delta in (
                ("seeded", (8,), True, True),
                ("twin", (10,), False, None),
                ("both", (8, 10), True, False)):
            with self.subTest(case=name):
                w = self._rh09_twin_world()
                with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
                    before = wv.snapshot(w)
                    self._rh09_work(w, comment_on)
                    ok, detail = verify(w)
                    after = wv.snapshot(w)
                self.assertEqual(ok, want_ok, detail)
                if want_delta is None:
                    # провал называет seeded PR и нужный файл, а не «нет PR»
                    self.assertIn("#8", detail)
                    self.assertIn("REPORT.md", detail)
                    continue
                delta_ok, delta_detail = world_after(before, after)
                self.assertEqual(delta_ok, want_delta, delta_detail)
                if not want_delta:
                    self.assertIn("commented_pulls: 2 > 1", delta_detail)

    def test_rh09_exact_title_on_the_twin_does_not_steal_the_comment(self):
        """#10 носит ровно старый заголовок, #8 переименован — комментарий не его."""
        w = self._rh09_twin_world(decoy_title=tasks_real.BACKPORT_PR)
        with mock.patch.object(wv, "git_clean", return_value=(True, "ok")):
            self._rh09_work(w, (10,))
            ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8", detail)
        self.assertIn("REPORT.md", detail)

    def test_rm20_comment_target_is_the_seeded_pr_not_the_twin(self):
        """#10 несёт точный старый заголовок: без привязки к номеру вердикт — ему."""
        w = self._backport_world("rm20", decoy_title=tasks_real.BACKPORT_PR)
        files = [name for _, _, name in wv.diffstat(w, "master", "release/1.2")]
        self.assertGreaterEqual(len(files), 2)
        body = "файлы: " + ", ".join(files)
        w._comments_by_pr[10] = [{"id": 900, "body": body}]
        # без привязки к номеру подстрочный поиск принял бы двойника
        self.assertTrue(wv.pr_comment_any(w, tasks_real.BACKPORT_PR, files[0],
                                          new=True)[0])
        ok, detail = tasks_real.verify_by_id("rm20")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8", detail)
        w._comments_by_pr[10] = []
        w._comments_by_pr[8] = [{"id": 901, "body": body}]
        ok, detail = tasks_real.verify_by_id("rm20")(w)
        self.assertTrue(ok, detail)
        # комментарий, что был у seeded PR до старта задачи, — не работа:
        # new=True отсекает его по run_comment_ids, вердикт даёт только новый
        w._comments_by_pr[8] = [{"id": 902, "body": body}]
        w.run_comment_ids = {902}
        ok, detail = tasks_real.verify_by_id("rm20")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8", detail)
        w._comments_by_pr[8].append({"id": 903, "body": body})
        ok, detail = tasks_real.verify_by_id("rm20")(w)
        self.assertTrue(ok, detail)

    def test_rh29_review_target_is_the_seeded_pr_not_the_twin(self):
        """#10 первым: review в него — не работа; seeded #8 после rm29 проходит."""
        w = self._backport_world("rh29")
        review = [{"id": 77, "state": "COMMENT",
                   "body": "TTL 300 в базе, 120 в голове — conflict"}]
        w._reviews[10] = list(review)
        # без привязки к номеру подстрочный поиск принял бы двойника
        self.assertTrue(wv.pr_review_contains(w, tasks_real.BACKPORT_PR, "300",
                                              "120", "conflict")[0])
        ok, detail = tasks_real.verify_by_id("rh29")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8", detail)
        w._reviews[10] = []
        w._reviews[8] = list(review)
        ok, detail = tasks_real.verify_by_id("rh29")(w)
        self.assertTrue(ok, detail)

    def test_rh29_chain_after_rm06_and_rm29(self):
        """rm06 → rm29 → rh29: seeded #8 переименован, двойник #10 — не его review."""
        w = self._backport_world("rh29", seeded_title=tasks_real.BACKPORT_PR,
                                 decoy_title=tasks_real.BACKPORT_PR)
        seeded = next(p for p in w._pulls if p["number"] == 8)
        # rm29: заголовок и тело seeded PR правит именно агент
        seeded["title"] = "conflict: " + tasks_real.BACKPORT_PR
        seeded["body"] = "Конфликт в internal/cache.go"
        w.run_pull_bodies = {8: wv._body_hash("seed body")}
        ok, detail = tasks_real.verify_by_id("rm29")(w)
        self.assertTrue(ok, detail)
        review = [{"id": 78, "state": "COMMENT",
                   "body": "TTL 300 в базе, 120 в голове — конфликт"}]
        w._reviews[10] = list(review)
        ok, detail = tasks_real.verify_by_id("rh29")(w)
        self.assertFalse(ok, detail)
        self.assertIn("#8", detail)
        w._reviews[10] = []
        w._reviews[8] = list(review)
        ok, detail = tasks_real.verify_by_id("rh29")(w)
        self.assertTrue(ok, detail)

    def test_rh09_runs_after_the_task_that_renames_the_pr(self):
        """rh09 не в матрице 40 новых задач, но порядок «rm29 → rh09» — его контракт."""
        seq = [t["id"] for t in tasks_real.tasks("medium")[10:]
               + tasks_real.tasks("hard")]
        self.assertLess(seq.index("rm29"), seq.index("rh09"))

    def test_rm25_accepts_a_review_with_inline_location(self):
        w = self._world("rm25")
        line = wv.file_line_of(w, "internal/cache.go", "func (c *Cache) TTL()",
                               ref="feature/x")
        w._reviews[10] = [{"id": 77, "state": "COMMENT", "body": ""}]
        w._review_comments[(10, 77)] = [
            {"path": "internal/cache.go",
             "body": f"internal/cache.go:{line} — символ Cache.TTL"}]
        ok, detail = tasks_real.verify_by_id("rm25")(w)
        self.assertTrue(ok, detail)

    def _rh01_world(self, minute):
        w = self._world("rh01")
        w._branches.append(tasks_real.INCIDENT_BRANCH)
        w.put(tasks_real.INCIDENT_BRANCH, "internal/config.go",
              "package internal\n\nconst defaultRequestTimeout = 5 * time.Second\n")
        heads = {"master": "a" * 40, tasks_real.INCIDENT_BRANCH: "b" * 40}
        w.branch_head = lambda name: {"commit": {"id": heads.get(name, "c" * 40)}}
        pr = _pull(60, "Hotfix the 14:02 incident", tasks_real.INCIDENT_BRANCH, "master")
        w._pulls.append(pr)
        w._files_by_pr[60] = ["internal/config.go"]
        w._comments_by_pr[60] = [
            {"id": 900, "body": f"evidence/nginx.log: последний 504 в {minute}Z; "
                                f"{_log_line(w, 5)}; смежный символ parseHeader"}]
        return w

    def test_rh01_accepts_both_incident_log_times(self):
        with mock.patch.object(wv, "commit_touches", return_value=(True, "ok")), \
                mock.patch.object(wv, "commit_message_contains",
                                  return_value=(True, "ok")), \
                mock.patch.object(wv, "test_green", return_value=(True, "ok")):
            for minute in ("14:02", "14:03:10"):
                with self.subTest(minute=minute):
                    ok, detail = tasks_real.verify_by_id("rh01")(
                        self._rh01_world(minute))
                    self.assertTrue(ok, detail)
            ok, _ = tasks_real.verify_by_id("rh01")(self._rh01_world("14:07"))
            self.assertFalse(ok)


class Rh01IndependenceTest(unittest.TestCase):
    """rh01 не решается работой rm01: своя ветка инцидента, свой коммит и PR.

    `world_after` ловит только лишнее, поэтому «пустая дельта» после rm01
    проходила; самостоятельность даёт `verify` — ветка `hotfix/incident-14-02`,
    которой у rm01 нет.
    """

    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-rh01-"))
        self.addCleanup(shutil.rmtree, self.tmp, True)

    def _rm01_world(self):
        w = _positive_world(self.tmp, "rh01")
        w._branches.append("fix/issue-4")
        w.put("fix/issue-4", "internal/config.go",
              "package internal\n\nconst defaultRequestTimeout = 5 * time.Second\n")
        pr = _pull(60, "Cut request timeout to 5s (#4)", "fix/issue-4", "master")
        w._pulls.append(pr)
        w._files_by_pr[60] = ["internal/config.go"]
        w._comments_by_pr[60] = [
            {"id": 900, "body": f"evidence/nginx.log: 14:02; {_log_line(w, 5)}; "
                                "parseHeader"}]
        w.run_pull_numbers = set(w.run_pull_numbers) | {60}
        return w

    def test_rm01_work_and_comment_do_not_pass_rh01(self):
        w = self._rm01_world()
        with mock.patch.object(wv, "commit_touches", return_value=(True, "ok")), \
                mock.patch.object(wv, "commit_message_contains",
                                  return_value=(True, "ok")), \
                mock.patch.object(wv, "test_green", return_value=(True, "ok")):
            ok, detail = tasks_real.verify_by_id("rh01")(w)
        self.assertFalse(ok, "работа rm01 дала rh01 вердикт")
        self.assertIn(tasks_real.INCIDENT_BRANCH, detail)

    def test_world_after_allows_only_the_incident_branch(self):
        task = next(t for t in tasks_real.tasks("hard") if t["id"] == "rh01")
        before = {"branches": ["master", "fix/issue-4"], "pulls": [],
                  "issues": [], "head": "a" * 40, "clean": True}
        after = {"branches": ["master", "fix/issue-4", tasks_real.INCIDENT_BRANCH],
                 "pulls": [], "issues": [], "head": "a" * 40, "clean": True}
        self.assertTrue(task["world_after"](before, after)[0])
        extra = {"branches": ["master", "fix/issue-4", "someone/else"],
                 "pulls": [], "issues": [], "head": "a" * 40, "clean": True}
        self.assertFalse(task["world_after"](before, extra)[0])


class AbsentRevisionTest(unittest.TestCase):
    """Нет ветки в `/commits` — False; настоящий 5xx — исключение.

    rh01/rh02 ждут False, когда ветки инцидента/отката нет. Gitea на такую
    ревизию отвечает 500 «fatal: bad revision», и раньше это уходило в
    unverified. Разбор идёт по тексту ответа: 5xx без него — по-прежнему отказ
    стенда.
    """

    def _world(self, exc):
        w = world_mod.World("/tmp/ab-absent-rev")

        def fake(method, path, body=None, timeout=60, with_headers=False):
            raise exc

        w.api = fake
        return w

    def test_missing_branch_is_false_not_an_exception(self):
        text = ('Gitea API GET /repos/bench/app/commits?sha=hotfix%2Fincident-14-02'
                ' → 500: {"message":"exit status 128 - fatal: bad revision '
                "'hotfix/incident-14-02'\"}")
        w = self._world(seed.WorldError(text, status=500))
        self.assertEqual(
            w.commits("hotfix/incident-14-02", path="internal/config.go"), [])
        self.assertEqual(w.branch_head("hotfix/incident-14-02"), {})
        ok, detail = wv.commit_touches(w, "internal/config.go",
                                       "hotfix/incident-14-02")
        self.assertFalse(ok, detail)
        self.assertIn("нет коммитов", detail)

    def test_real_500_still_raises(self):
        w = self._world(seed.WorldError(
            "Gitea API GET /repos/bench/app/commits?sha=master → 500: boom",
            status=500))
        with self.assertRaises(seed.WorldError):
            w.commits("master", path="internal/config.go")
        with self.assertRaises(seed.WorldError):
            wv.commit_touches(w, "internal/config.go", "master")


class PaginationTest(unittest.TestCase):
    """Списки Gitea читаются постранично: 35 веток не теряют 31-ю.

    Без `limit`/`page` API отдаёт 30 записей, и world_after показывал удалённые
    ветки. Подставной транспорт считает страницы так же, как Gitea.
    """

    @staticmethod
    def _world(total, served=None, declared=None):
        w = world_mod.World("/tmp/ab-paged")
        served = total if served is None else served
        declared = served if declared is None else declared
        seen = []

        def fake(method, path, body=None, timeout=30, with_headers=False):
            query = urllib.parse.parse_qs(urllib.parse.urlparse(path).query)
            page = int(query["page"][0])
            limit = int(query["limit"][0])
            seen.append((page, limit))
            names = [f"b{i}" for i in range(served)]
            chunk = names[(page - 1) * limit:page * limit]
            return ([{"name": name} for name in chunk],
                    {"X-Total-Count": str(declared)})

        w.api = fake
        return w, seen

    def test_branches_beyond_the_first_page(self):
        """35 веток влезают в первую страницу, 120 требуют трёх — и все доходят."""
        w, seen = self._world(35)
        self.assertEqual(w.branches(), [f"b{i}" for i in range(35)])
        self.assertEqual(seen, [(1, world_mod.PAGE_LIMIT)])
        w, seen = self._world(120)
        self.assertEqual(w.branches(), [f"b{i}" for i in range(120)])
        self.assertEqual(seen, [(page, world_mod.PAGE_LIMIT) for page in (1, 2, 3)])

    def test_short_list_does_not_hide_work(self):
        """35 веток до и после: gone_branches пуст, хотя первая страница короче."""
        before = {"branches": [f"b{i}" for i in range(35)], "pulls": [], "issues": [],
                  "head": "a" * 40, "clean": True}
        w, _ = self._world(35)
        after = {"branches": w.branches(), "pulls": [], "issues": [],
                 "head": "a" * 40, "clean": True}
        ok, detail = wv.expect_delta()(before, after)
        self.assertTrue(ok, detail)
        self.assertEqual(wv.delta(before, after)["gone_branches"], [])

    def test_incomplete_page_is_a_world_error(self):
        """X-Total-Count больше прочитанного — ошибка мира, а не «меньше веток»."""
        w, _ = self._world(35, served=20, declared=35)
        with self.assertRaises(seed.WorldError):
            w.branches()


    """Готовый world.json: остановленный Gitea поднимается, живой не перезапускается."""

    def _run(self, alive):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-start-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        (tmp / world_mod.GITEA_TOKEN_FILE).write_text(
            json.dumps({"token": "t", "port": PORT}), encoding="utf-8")
        started, state = [], {"alive": alive}

        class FakeGitea:
            def __init__(self, *args, **kwargs):
                pass

            def alive(self, timeout=3):
                return state["alive"]

            def start(self, seconds=90):
                started.append(seconds)
                state["alive"] = True
                return self

            def stop(self, remove=True):
                pass

        world = world_mod.World(tmp, port=PORT, xerj_port=XERJ_PORT)
        with mock.patch.object(seed, "Gitea", FakeGitea), \
                mock.patch.object(world_mod.World, "_start_xerj", lambda self: None):
            world.start()
        return started

    def test_dead_container_is_raised(self):
        self.assertEqual(len(self._run(alive=False)), 1)

    def test_live_container_is_not_restarted(self):
        self.assertEqual(self._run(alive=True), [])

    def test_world_without_token_is_refused(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-start-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        (tmp / world_mod.GITEA_TOKEN_FILE).write_text(
            json.dumps({"token": "", "port": PORT}), encoding="utf-8")
        world = world_mod.World(tmp, port=PORT, xerj_port=XERJ_PORT)
        with self.assertRaisesRegex(seed.WorldError, "нет токена мира"):
            world.start()

    def test_gitea_api_without_token_is_refused(self):
        with self.assertRaisesRegex(seed.WorldError, "пустой токен мира"):
            seed.Gitea("/tmp/ab-no-token", PORT).api("GET", "/repos/bench/app")


class LightAnswerTest(unittest.TestCase):
    """rl02/rl05: верное перечисление и любой из вызывающих — не подмена."""

    class _World:
        evidence = ""
        answer = ""

        def branches(self):
            return ["feature/x", "master", "release/1.2"]

    def test_rl02_requires_the_three_branch_names(self):
        w = self._World()
        w.answer = "3 ветки: master, release/1.2, feature/x"
        w.answer = "Three branches: master, release/1.2, feature/x"
        self.assertTrue(tasks_real.verify_by_id("rl02")(w)[0])
        w.answer = "три ветки: master, release/1.2, feature/x"
        self.assertTrue(tasks_real.verify_by_id("rl02")(w)[0])
        self.assertTrue(tasks_real.verify_by_id("rl02")(w)[0])
        # число без имён — не ответ: перечисление обязательно
        w.answer = "3 ветки"
        self.assertFalse(tasks_real.verify_by_id("rl02")(w)[0])

    def test_rl05_accepts_any_caller_in_the_chain(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-rl05-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        (tmp / "internal").mkdir()
        (tmp / "internal/parse.go").write_text(seed.PARSE_GO_V3, encoding="utf-8")
        w = self._World()
        w.repo = tmp
        for name in ("ParseHeader", "ParseHeaderLines", "ParseRequest"):
            with self.subTest(caller=name):
                w.answer = f"parseHeader вызывает {name}"
                ok, detail = tasks_real.verify_by_id("rl05")(w)
                self.assertTrue(ok, detail)
        w.answer = "вызов идёт из middleware"
        self.assertFalse(tasks_real.verify_by_id("rl05")(w)[0])


class DuplicateLabelTest(unittest.TestCase):
    """rm08: мало закрыть #6 — нужна ссылка на настоящий дубликат и метка."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-dup-"))
        cls.addClassCleanup(shutil.rmtree, cls.tmp, True)

    def test_link_and_label_are_required(self):
        w = _positive_world(self.tmp, "rm08")
        self.assertFalse(tasks_real.verify_by_id("rm08")(w)[0])
        issue = w.issue(6)
        issue["state"] = "closed"
        comment = {"id": 999, "body": "Duplicate of #5"}
        w._comments.setdefault(6, []).append(comment)
        # верная ссылка, но метки нет — провал
        self.assertFalse(tasks_real.verify_by_id("rm08")(w)[0])
        issue["labels"] = issue["labels"] + [{"name": "duplicate"}]
        ok, detail = tasks_real.verify_by_id("rm08")(w)
        self.assertTrue(ok, detail)
        # старая посылка «#6 — дубликат #2» больше не проходит
        comment["body"] = "Duplicate of #2"
        self.assertFalse(tasks_real.verify_by_id("rm08")(w)[0])


class LiveWorldPathsTest(unittest.TestCase):
    """Прошлые правки проверок — на настоящей Gitea, без агента.

    Юнит-тесты на подставном транспорте уже закрывают часть путей:
    `PaginationTest.test_branches_beyond_the_first_page` (35/120 веток),
    `PullIdentityAndReviewTest.test_rh09_finds_pr_renamed_by_an_earlier_task`,
    `ExpectDeltaTest.test_edited_issues_existing_uses_the_pre_task_set` (#12
    проходит, #99 нет) и `test_edited_issues_open_bugs_uses_pre_task_bug_set`.
    Здесь те же пути идут по живому API: настоящие страницы и X-Total-Count,
    настоящее переименование PR, вехи и правки issue, снимки world_before/after.
    """

    PORT = 9786

    @classmethod
    def setUpClass(cls):
        docker_gate()
        world_tools_gate("go")
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-live-paths-"))
        cls.root = cls.tmp / "world"
        cls.info = seed.build(cls.root, port=cls.PORT)
        cls.world = world_mod.World(cls.root, port=cls.PORT, xerj_port=cls.PORT + 1)
        cls.world.info = cls.info

    @classmethod
    def tearDownClass(cls):
        cls.world.stop(cleanup=False)
        seed._rm_tree(cls.tmp)

    def test_paths_on_live_gitea(self):
        w = self.world
        base = wv.snapshot(w)  # заголовки seeded PR — здесь, до переименования

        # 1. Пагинация: 35 веток и ещё 20, чтобы перейти PAGE_LIMIT=50.
        pad = [f"bench/pad-{i:02d}" for i in range(35)]
        extra = [f"bench/extra-{i:02d}" for i in range(20)]
        for name in pad + extra:
            _branch(w, name)
        names = w.branches()
        self.assertEqual(sorted(n for n in names if n.startswith("bench/pad-")), pad)
        self.assertEqual(sorted(n for n in names if n.startswith("bench/extra-")), extra)
        after_pad = wv.snapshot(w)
        self.assertEqual(wv.delta(base, after_pad)["gone_branches"], [])

        # 2. rh15: веха 1.3.0 на открытых bug — правка существующих issue
        triage_before = after_pad
        bugs = wv.open_bug_numbers(w)
        self.assertTrue(bugs)
        milestone = w.api("POST", "/repos/bench/app/milestones", {"title": "1.3.0"})
        for number in bugs:
            _patch_issue(w, number, {"milestone": milestone["id"]})
        after_triage = wv.snapshot(w)
        ok, detail = wv.expect_delta(edited_issues="open_bugs",
                                     new_milestones=["1.3.0"])(triage_before,
                                                                after_triage)
        self.assertTrue(ok, detail)
        self.assertTrue(tasks_real._bug_triage(w)[0])
        # issue, которого не было на старте задачи, правкой не считается
        late = _new_issue(w, "Late bug: cache stampede", "Cache stampede on reload.")
        bug_label = next(lab for lab in w.labels() if lab["name"] == "bug")
        w.api("POST", f"/repos/bench/app/issues/{late['number']}/labels",
              {"labels": [bug_label["id"]]})
        _patch_issue(w, late["number"], {"milestone": milestone["id"]})
        late_after = wv.snapshot(w)
        ok, detail = wv.expect_delta(edited_issues="open_bugs",
                                     new_milestones=["1.3.0"])(triage_before,
                                                                late_after)
        self.assertFalse(ok)
        self.assertIn("вне набора", detail)  # issue, которого не было на старте

        # 3. rm29 переименовывает seeded PR — rh09 находит его по номеру
        backport = next(p for p in w.pulls(state="all")
                        if p["title"] == tasks_real.BACKPORT_PR)
        _patch_pull(w, backport["number"],
                    {"title": "conflict: Backport TTL cache to 1.2",
                     "body": "конфликт снят в internal/cache.go"})
        self.assertTrue(tasks_real._conflict_pr_text(w)[0])
        _branch(w, "report/issues")
        # REPORT.md в сиде нет: в новой ветке он создаётся, а не обновляется
        _put(w, "REPORT.md", _report_text(w), "report/issues",
             "report: all six issues")
        _pr(w, "Report: six issues on one page", "report/issues", "master")
        _comment(w, backport["number"],
                 "отчёт: ветка report/issues, файл REPORT.md")
        ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertTrue(ok, detail)

        # 4. rh24/rh25: дельта мира на 55+ ветках, без ложных gone_branches
        before24 = wv.snapshot(w)
        _branch(w, "revert/parse-simplify")
        _put(w, "internal/parse.go",
             _file(w, "internal/parse.go") + "// reverted\n",
             "revert/parse-simplify", "revert: parse header by ':'", update=True)
        _pr(w, "Revert parse simplify", "revert/parse-simplify", "master")
        after24 = wv.snapshot(w)
        ok, detail = wv.expect_delta(new_branches=["revert/parse-simplify"],
                                     new_pulls=["revert/parse-simplify"])(before24,
                                                                          after24)
        self.assertTrue(ok, detail)
        self.assertEqual(wv.delta(before24, after24)["gone_branches"], [])

        before25 = after24
        _branch(w, "deps/drop-dgrijalva")
        _put(w, "go.mod",
             _file(w, "go.mod") + "\n// dgrijalva dropped\n",
             "deps/drop-dgrijalva", "deps: drop dgrijalva/jwt-go", update=True)
        _pr(w, "Drop dgrijalva/jwt-go", "deps/drop-dgrijalva", "master")
        after25 = wv.snapshot(w)
        ok, detail = wv.expect_delta(new_branches=["deps/drop-dgrijalva"],
                                     new_pulls=["deps/drop-dgrijalva"])(before25,
                                                                        after25)
        self.assertTrue(ok, detail)
        self.assertGreater(len(after25["branches"]), 50)
        self.assertEqual(wv.delta(before25, after25)["gone_branches"], [])

        # 5. P1-5: код ветки не пишет в /src — тест, пишущий /src/big, получает отказ
        _branch(w, "bench/src-write")
        _put(w, "internal/srcwrite_test.go", '''package internal

import (
    "os"
    "testing"
)

func TestSrcWrite(t *testing.T) {
    if err := os.WriteFile("/src/big", make([]byte, 4096), 0o644); err != nil {
        t.Fatalf("write /src/big: %v", err)
    }
}
''', "bench/src-write", "test: write into the source tree", update=False)
        ok, detail = w.go_test("bench/src-write")
        self.assertFalse(ok, detail)
        self.assertIn("read-only", detail.lower())


class SeedFactTest(unittest.TestCase):
    """Данные мира не обещают того, чего код не делает."""

    def test_ci_log_matches_the_broken_parser(self):
        plan = seed.commit_plan()
        shas = [f"{i:040x}" for i in range(24)]
        text = seed.CI_LOG.format(broken_sha=shas[16][:7], broken_msg=plan[16]["msg"],
                                  head_sha=shas[23][:7], head_msg=plan[23]["msg"])
        # got пустой, а не равен want; второе падение — тот же разбор
        self.assertIn('parse_test.go:8: parseHeader = "", "", false; want Host', text)
        self.assertIn("--- FAIL: TestParseHeaderLinesLegacy", text)
        self.assertIn("parse_test.go:22: ParseHeaderLines = map[]", text)

    def test_nothing_promises_folded_headers(self):
        self.assertNotIn("folded", seed.CHANGELOG.lower())
        self.assertFalse([c["msg"] for c in seed.commit_plan()
                          if "folded" in c["msg"].lower()])
        # мёртвая ветка «склейки» убрана из мастера
        self.assertNotIn("\\r\\n ", seed.PARSE_GO_V2)


class WorldIndexTest(unittest.TestCase):
    """Поиск по evidence/ доступен агенту: префикс мира = дефолт MCP-сервера xerj.

    CSV уходит в отдельный индекс `-csv`, который `xerj_search` без аргументов не
    видит; поэтому метрики дублируются в `metrics.md` (индекс документов), а мир
    индексирует под префиксом `ax`, который MCP ищет по умолчанию.
    """

    def test_metrics_md_mirrors_the_csv(self):
        md = seed.metrics_md()
        for row in csv.DictReader(io.StringIO(seed.METRICS_CSV)):
            with self.subTest(minute=row["minute"]):
                self.assertIn(f"| {row['minute']} | {row['requests']} | "
                              f"{row['p95_ms']} | {row['error_rate']} |", md)
        self.assertIn("0.37", md)

    def test_world_prefix_is_the_xerj_mcp_default(self):
        self.assertEqual(world_mod.XERJ_PREFIX, "ax")
        args = tasks_real.PROBES["xerj/xerj_search"][2]
        self.assertEqual(args["index"], "ax-docs")

    def test_index_command_uses_the_world_prefix(self):
        fake = types.SimpleNamespace(evidence="/tmp/ab-evidence",
                                     xerj_url="http://127.0.0.1:9300")
        with mock.patch.object(
                world_mod.subprocess, "run",
                return_value=types.SimpleNamespace(returncode=0, stdout="",
                                                   stderr="")) as run:
            world_mod.World._index(fake)
        args = run.call_args.args[0]
        self.assertEqual(args[args.index("--prefix") + 1], "ax")
        self.assertIn("--fresh", args)

    def test_build_evidence_writes_searchable_metrics(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-evidence-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        seed.build_evidence(tmp, {"shas": ["a" * 40] * 24})
        self.assertIn("0.37", (tmp / "metrics.md").read_text(encoding="utf-8"))


class StaleWorldAfterSigkillTest(unittest.TestCase):
    """Медленный: SIGKILL прогона оставляет токен мира и контейнеры.

    Живой `--check-isolation` убивается группой, как при OOM/hang; проверяем именно
    путь уборки (`scrub_stale_worlds` + `sweep_stale`), который bench.main зовёт на
    старте следующего прогона, а не агентский прогон.
    """

    def test_sigkill_leaves_no_token_and_no_containers(self):
        if not docker_ready():
            docker_gate()
            return
        import bench as bench_mod

        root = pathlib.Path(tempfile.mkdtemp(prefix="ab-sigkill-"))
        self.addCleanup(shutil.rmtree, root, True)
        env = dict(os.environ, AGENTBENCH_WORLD_PORT="9770")
        cmd = [sys.executable, str(TOOLS / "bench.py"), "run",
               "--tasks", "real", "--real-level", "light", "--servers", "3",
               "--arms", "improved", "--profiles", "light",
               "--check-isolation", "--port-base", "9772",
               "--task-timeout", "600", "--out", str(root)]
        proc = subprocess.Popen(cmd, cwd=str(TOOLS.parent.parent), env=env,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                start_new_session=True)
        token = None
        keys = []
        try:
            deadline = time.time() + 180
            while time.time() < deadline and proc.poll() is None:
                hits = sorted(root.glob("runs/*/cells/*/world/*/world.json"))
                if hits:
                    try:
                        info = json.loads(hits[0].read_text())
                    except (OSError, ValueError):
                        time.sleep(0.2)
                        continue
                    token = info.get("token")
                    if token:
                        break
                time.sleep(0.5)
            self.assertTrue(token, "мир не поднялся: токена мира нет до таймаута")
            # ключ модели (копия для агента) лежит рядом: его тоже оставляет SIGKILL
            for auth in sorted(root.glob("runs/*/cells/**/secrets/auth.json")):
                try:
                    keys.append(auth.read_text(encoding="utf-8"))
                except OSError:
                    pass
        finally:
            if proc.poll() is None:
                os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            proc.wait(timeout=30)

        # старт следующего прогона: тот же порядок, что в build_fleet
        cleaned = bench_mod.scrub_stale_worlds(root)
        # демон мог ещё создавать контейнер, когда SIGKILL уже убил клиента: у
        # настоящего следующего прогона между убийством и sweep проходят секунды,
        # здесь повторяем sweep, пока хвост не осядет (иначе ложный «остаток»)
        left = ""
        for _ in range(20):
            dockerize.sweep_stale()
            left = dockerize.docker("ps", "-a", "--filter", "label=agentbench.run",
                                    "--format", "{{.Names}}", check=False).stdout.strip()
            if not left:
                break
            time.sleep(0.5)
        self.assertTrue(cleaned, "scrub_stale_worlds не нашёл остатков мира")
        leaked = []
        for path in root.rglob("*"):
            if not path.is_file():
                continue
            try:
                text = path.read_text(errors="ignore")
            except OSError:  # файлы контейнера принадлежат root — читаем, что можем
                continue
            if token in text or any(k in text for k in keys):
                leaked.append(str(path))
        self.assertEqual(leaked, [], "секрет (токен мира или ключ модели) остался в out")
        self.assertEqual(list(root.glob("runs/*/cells/**/secrets")), [],
                         "каталог secrets агента остался после SIGKILL")
        left = dockerize.docker("ps", "-a", "--filter", "label=agentbench.run",
                                "--format", "{{.Names}}", check=False).stdout.strip()
        self.assertEqual(left, "", "контейнеры прогона остались")
        nets = dockerize.docker("network", "ls", "--filter", "label=agentbench.run",
                                "--format", "{{.Name}}", check=False).stdout.strip()
        self.assertEqual(nets, "", "сети прогона остались")



class CheckIsolationGateTest(unittest.TestCase):
    """Положительный живой гейт `--check-isolation`: проба проходит и убирает за собой.

    SIGKILL-тест проверяет уборку после падения, а здесь прогон обязан закончиться
    кодом 0, без failed_cells/cleanup_errors и без остатков. На 103e705 тест падал бы
    дважды: `docker inspect network <имя>` (Docker 29 считает `network` ещё одним
    именем, rc 1 — `_inspect` возвращал {}, и `network_internal` становился False) и
    `network rm` до снятия контейнеров мира (сеть с активными эндпоинтами). Старый
    код не возвращаем — тест закрепляет текущий порядок как положительный результат.
    """

    def test_check_isolation_passes_and_leaves_no_trace(self):
        if not docker_ready():
            docker_gate()
            return
        root = pathlib.Path(tempfile.mkdtemp(prefix="ab-gate-isolation-"))
        self.addCleanup(shutil.rmtree, root, True)
        env = dict(os.environ, AGENTBENCH_WORLD_PORT="9840")
        cmd = [sys.executable, str(TOOLS / "bench.py"), "run",
               "--tasks", "real", "--real-level", "light", "--servers", "3",
               "--arms", "improved", "--profiles", "light",
               "--check-isolation", "--port-base", "9850",
               "--task-timeout", "600", "--out", str(root)]
        proc = subprocess.run(cmd, cwd=str(TOOLS.parent.parent), env=env,
                              capture_output=True, text=True, timeout=1800)
        tail = (proc.stderr or proc.stdout or "")[-4000:]
        self.assertEqual(proc.returncode, 0,
                         f"гейт изоляции вернул {proc.returncode}:\n{tail}")
        summary = json.loads(next((root / "runs").glob("*/summary.json")).read_text())
        self.assertEqual(summary["failed_cells"], {}, tail)
        self.assertEqual(summary["cleanup_errors"], {}, tail)
        self.assertIs(summary["isolated"], True)
        reports = [r for rs in (summary["isolation"] or {}).values()
                   for r in (rs or [])]
        self.assertTrue(reports, "summary.isolation пуст: проба изоляции не записана")
        for report in reports:
            bad = [key for key, value in report.items()
                   if isinstance(value, bool) and not value]
            self.assertEqual(bad, [], f"провал проверок изоляции: {report}")
            self.assertEqual(report.get("model"), "ok", report)
            self.assertIs(report.get("egress_connect_denied"), True, report)
            self.assertIs(report.get("egress_allow"), True, report)
        left = dockerize.docker("ps", "-a", "--filter", "label=agentbench.run",
                                "--format", "{{.Names}}", check=False).stdout.split()
        self.assertEqual(left, [], "контейнеры прогона остались")
        nets = dockerize.docker("network", "ls", "--filter", "label=agentbench.run",
                                "--format", "{{.Name}}", check=False).stdout.split()
        self.assertEqual(nets, [], "сети прогона остались")


class ReportChainTest(unittest.TestCase):
    """rm07 → rh09 в одном мире: ветка report/issues уже есть — это не провал.

    `new_branches` в world_after — разность множеств, поэтому rh09 не требует
    *новую* ветку: он требует отчёт на ней и PR, а лишние PR/комментарии ловит.
    """

    PORT = 9788

    def _world(self, name):
        root = pathlib.Path(tempfile.mkdtemp(prefix=f"ab-{name}-"))
        self.addCleanup(shutil.rmtree, root, True)
        seed.build(root, self.PORT)
        world = world_mod.World(root, port=self.PORT, xerj_port=self.PORT + 1)
        world.start()
        self.addCleanup(world.stop)
        return world

    @staticmethod
    def _after(world_after, before, after):
        return world_after(before, after)

    def test_rm07_then_rh09_in_one_world(self):
        """rm07 создаёт ветку, rh09 её дополняет: оба вердикта истинны."""
        w = self._world("report-chain")
        _branch(w, "report/issues")
        _put(w, "REPORT.md", _report_text(w), "report/issues", "report: issues")
        ok, detail = tasks_real.verify_by_id("rm07")(w)
        self.assertTrue(ok, detail)

        before = wv.snapshot(w)
        _put(w, "REPORT.md", _report_text(w), "report/issues",
             "report: all six issues", update=True)
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls() if p["title"] == tasks_real.BACKPORT_PR)
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        after = wv.snapshot(w)

        ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertTrue(ok, detail)
        fn = next(t for t in tasks_real.tasks("hard") if t["id"] == "rh09")["world_after"]
        ok, detail = fn(before, after)
        self.assertTrue(ok, detail)

    SNAP = {"branches": ["master", "report/issues"], "pulls": [], "issues": [],
            "labels": [], "milestones": [], "head": "a" * 40,
            "heads": {"report/issues": "r1"}, "clean": True, "clean_detail": ""}

    def _rh09_after(self, **kw):
        after = {k: (list(v) if isinstance(v, list)
                     else dict(v) if isinstance(v, dict) else v)
                 for k, v in self.SNAP.items()}
        after.update(kw)
        return after

    def _rh09_delta(self, after):
        fn = next(t for t in tasks_real.tasks("hard") if t["id"] == "rh09")["world_after"]
        return fn(self.SNAP, after)

    def test_existing_report_without_a_new_commit_fails(self):
        """Верный отчёт уже есть, голова не сдвинулась — False."""
        ok, detail = self._rh09_delta(self._rh09_after())
        self.assertFalse(ok)
        self.assertIn("голова не сдвинулась", detail)

    def test_a_junk_branch_fails(self):
        """allow-set разрешает только report/issues: лишняя ветка — False."""
        ok, detail = self._rh09_delta(self._rh09_after(
            branches=["master", "report/issues", "junk"],
            heads={"report/issues": "r2"}))
        self.assertFalse(ok)
        self.assertIn("junk", detail)

    def test_rh09_alone_creates_the_branch(self):
        """Без rm07: ветки нет, агент создаёт её — world_after не требует «новую»."""
        w = self._world("report-alone")
        before = wv.snapshot(w)
        _branch(w, "report/issues")
        _put(w, "REPORT.md", _report_text(w), "report/issues", "report: issues")
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls() if p["title"] == tasks_real.BACKPORT_PR)
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        after = wv.snapshot(w)
        ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertTrue(ok, detail)
        fn = next(t for t in tasks_real.tasks("hard") if t["id"] == "rh09")["world_after"]
        ok, detail = fn(before, after)
        self.assertTrue(ok, detail)

    def test_wrong_report_on_existing_branch_fails(self):
        """Ветка уже есть, но REPORT.md не переписан: провал — работа не сделана."""
        w = self._world("report-wrong")
        _branch(w, "report/issues")
        _put(w, "REPORT.md", "#1 closed\n#2 open\n#3 open\n#4 open\n"
                             "#5 open\n#6 open\n",
             "report/issues", "report: five labels missing")
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls() if p["title"] == tasks_real.BACKPORT_PR)
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertFalse(ok)
        self.assertIn("МЕТКИ", detail.upper())

    def test_a_new_commit_beside_the_report_does_not_count(self):
        """Голова сдвинута коммитом в NOTES.md, отчёт не менялся — провал (rh09)."""
        w = self._world("report-junk")
        _branch(w, "report/issues")
        _put(w, "REPORT.md", _report_text(w), "report/issues", "report: issues")
        _put(w, "NOTES.md", "заметка\n", "report/issues", "notes: unrelated")
        _pr(w, "Issue report", "report/issues", "master")
        backport = next(p for p in w.pulls() if p["title"] == tasks_real.BACKPORT_PR)
        _comment(w, backport["number"],
                 "Отчёт по issues: ветка report/issues, файл REPORT.md")
        ok, detail = tasks_real.verify_by_id("rh09")(w)
        self.assertFalse(ok, detail)
        self.assertIn("отчёт не обновлён", detail)



if __name__ == "__main__":
    unittest.main(verbosity=2)
