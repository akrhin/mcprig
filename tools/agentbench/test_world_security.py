#!/usr/bin/env python3
"""Тесты изоляции мира agentbench: чужой код не исполняется на хосте, токен не течёт.

    python3 -m unittest tools/agentbench/test_world_security.py -v

Docker и git нужны только тестам, где они под моком; сами тесты не поднимают мир.
"""
from __future__ import annotations

import json
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest import mock

TOOLS = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(TOOLS))

import bench  # noqa: E402
import world_verify as wv  # noqa: E402
from world import seed  # noqa: E402
from world import world as world_mod  # noqa: E402


def _ok(stdout="", returncode=0):
    return SimpleNamespace(returncode=returncode, stdout=stdout, stderr="")


class GoTestIsolation(unittest.TestCase):
    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-"))
        self.world = world_mod.World(self.tmp / "w", port=9780, xerj_port=9781,
                                     run_label="ts1")
        self.world.root.mkdir(parents=True, exist_ok=True)

    def tearDown(self):
        import shutil
        shutil.rmtree(self.tmp, ignore_errors=True)

    @mock.patch.object(world_mod.subprocess, "run",
                       side_effect=AssertionError("процесс на хосте"))
    def test_no_runner_returns_false_and_runs_nothing(self, spy):
        with mock.patch.object(world_mod.shutil, "which", return_value=None):
            ok, detail = self.world.go_test("fix/x")
        self.assertFalse(ok)
        self.assertIn(world_mod.GOTEST_NO_RUNNER, detail)
        self.assertEqual(spy.call_count, 0)

    def test_go_test_runs_only_in_container(self):
        calls = []

        def fake_docker(*args, **kwargs):
            calls.append(args)
            if args[:1] == ("version",):
                return _ok("27.0")
            return _ok("=== RUN   TestParseHeader\n--- PASS: TestParseHeader "
                       "(0.00s)\nPASS\nok  bench/app")

        with mock.patch.object(world_mod.shutil, "which", return_value="/usr/bin/docker"), \
                mock.patch.object(world_mod.World, "_goroot", return_value="/opt/goroot"), \
                mock.patch.object(world_mod.World, "fetch", return_value="deadbeef"), \
                mock.patch.object(world_mod.World, "git", return_value=""), \
                mock.patch.object(world_mod.seed, "docker", side_effect=fake_docker), \
                mock.patch.object(world_mod.subprocess, "run",
                                  side_effect=AssertionError("не docker на хосте")) as spy:
            ok, detail = self.world.go_test("fix/x", run="TestParseHeader")
        self.assertTrue(ok, detail)
        self.assertEqual(spy.call_count, 0, "ни одного процесса хоста, кроме docker")
        run = next(a for a in calls if a[:1] == ("run",))
        self.assertIn("--network", run)
        self.assertEqual(run[run.index("--network") + 1], "none")
        self.assertIn("--read-only", run)
        self.assertIn("--cap-drop", run)
        self.assertEqual(run[run.index("--cap-drop") + 1], "ALL")
        self.assertIn("agentbench.run=ts1", run)
        self.assertIn("GOCACHE=/tmp/gocache", run)
        self.assertIn("-run", run)
        self.assertEqual(run[run.index(f"{world_mod.GOTEST_GOROOT_IN_CONTAINER}/bin/go") + 1],
                         "test")
        self.assertEqual(run[-1], "./...")
        # без запущенного теста код 0 — не зелёный: отказ, а не «прошло»
        self.assertIn("TestParseHeader", detail)

    def test_no_tests_to_run_is_not_green(self):
        """Контейнер ответил кодом 0 без запущенного теста — отказ, не «прошло»."""
        def fake_docker(*args, **kwargs):
            if args[:1] == ("version",):
                return _ok("27.0")
            return _ok("ok  bench/app\t[no tests to run]")

        with mock.patch.object(world_mod.shutil, "which", return_value="/usr/bin/docker"), \
                mock.patch.object(world_mod.World, "_goroot", return_value="/opt/goroot"), \
                mock.patch.object(world_mod.World, "fetch", return_value="deadbeef"), \
                mock.patch.object(world_mod.World, "git", return_value=""), \
                mock.patch.object(world_mod.seed, "docker", side_effect=fake_docker):
            ok, detail = self.world.go_test("fix/x", run="TestParseHeader")
        self.assertFalse(ok)
        self.assertIn("ни один тест", detail)

    def test_disk_check_error_is_a_stand_failure(self):
        """Ошибка проверки места — отказ стенда (WorldError), а не «тест не прошёл»."""
        import dockerize as dz

        w = world_mod.World.__new__(world_mod.World)
        w.root = self.tmp
        with mock.patch.object(world_mod.World, "isolated_runner_problem",
                               return_value=""), \
                mock.patch.object(dz, "check_free_space", side_effect=OSError("statvfs")):
            with self.assertRaises(seed.WorldError):
                w.go_test("fix/x", run="TestParseHeader")

    def test_docker_daemon_failure_is_not_a_test_failure(self):
        """docker не поднял контейнер (rc 125): WorldError, а не «тест не прошёл»."""
        def fake_docker(*args, **kwargs):
            if args[:1] == ("version",):
                return _ok("27.0")
            return _ok("Cannot connect to the Docker daemon at unix:///run/user/1/docker.sock",
                       returncode=125)

        with mock.patch.object(world_mod.shutil, "which", return_value="/usr/bin/docker"), \
                mock.patch.object(world_mod.World, "_goroot", return_value="/opt/goroot"), \
                mock.patch.object(world_mod.World, "fetch", return_value="deadbeef"), \
                mock.patch.object(world_mod.World, "git", return_value=""), \
                mock.patch.object(world_mod.seed, "docker", side_effect=fake_docker):
            with self.assertRaises(seed.WorldError):
                self.world.go_test("fix/x", run="TestParseHeader")

    def test_cleanup_removes_container(self):
        calls = []

        def fake_docker(*args, **kwargs):
            calls.append(args)
            return _ok("27.0") if args[:1] == ("version",) else _ok()

        with mock.patch.object(world_mod.shutil, "which", return_value="/usr/bin/docker"), \
                mock.patch.object(world_mod.World, "_goroot", return_value="/opt/goroot"), \
                mock.patch.object(world_mod.World, "fetch", return_value="deadbeef"), \
                mock.patch.object(world_mod.World, "git", return_value=""), \
                mock.patch.object(world_mod.seed, "docker", side_effect=fake_docker):
            self.world.go_test("fix/x")
        name = next(a[a.index("--name") + 1] for a in calls if a[:1] == ("run",))
        self.assertTrue(any(a[:3] == ("rm", "-f", name) for a in calls))


class Secrets(unittest.TestCase):
    def test_arm_secrets_include_world_token(self):
        arm = bench.Arm.__new__(bench.Arm)
        arm._secrets = ["provider-key-123"]
        arm.world = SimpleNamespace(token="worldtoken0123456789")
        got = bench.Arm.secrets(arm)
        self.assertIn("worldtoken0123456789", got)
        self.assertIn("provider-key-123", got)

    def test_row_has_no_token_in_any_field(self):
        token = "worldtoken0123456789"
        row = {"answer_text": "ok", "world": {"ok": True, "detail": f"http://bench:{token}@x"},
               "world_after": {"ok": True, "detail": f"ветка leak/{token}"},
               "world_before": {"branches": [token], "pulls": []}}
        got = bench.redact_row(row, [token])
        self.assertNotIn(token, json.dumps(got, ensure_ascii=False))
        self.assertEqual(got["world_after"]["detail"], "ветка leak/[secret:auth]")

    def test_servers_json_loses_gitea_token(self):
        arm_dir = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-arm-"))
        try:
            (arm_dir / "mcprig").mkdir()
            path = arm_dir / "mcprig" / "servers.json"
            path.write_text(json.dumps({"servers": [{"name": "gitea", "env": {
                "GITEA_ACCESS_TOKEN": "worldtoken0123456789", "GITEA_HOST": "http://x"}}]}))
            bench.redact_world_token(arm_dir)
            text = path.read_text()
            self.assertNotIn("worldtoken0123456789", text)
            self.assertEqual(json.loads(text)["servers"][0]["env"]["GITEA_ACCESS_TOKEN"], "")
        finally:
            import shutil
            shutil.rmtree(arm_dir, ignore_errors=True)

    def test_redact_world_token_reports_unreadable_config(self):
        """Битый servers.json — ошибка, а не молчаливый return с токеном на диске."""
        arm_dir = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-arm-"))
        self.addCleanup(shutil.rmtree, arm_dir, True)
        (arm_dir / "mcprig").mkdir()
        path = arm_dir / "mcprig" / "servers.json"
        path.write_text("{не json", encoding="utf-8")
        errors = bench.redact_world_token(arm_dir)
        self.assertTrue(errors)
        self.assertIn(str(path), errors[0]["path"])
        self.assertIn("JSONDecodeError", errors[0]["error"])

    def test_scrub_secrets_write_failure_is_visible(self):
        """OSError на записи виден в списке ошибок: токен остался, «вычищено» — ложь."""
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-world-"))
        self.addCleanup(shutil.rmtree, tmp, True)
        token = "worldtoken0123456789"
        root = tmp / "cells" / "c1" / "world"
        (root / "repo" / "app" / ".git").mkdir(parents=True)
        cfg = root / "repo" / "app" / ".git" / "config"
        cfg.write_text("[remote \"origin\"]\n\turl = "
                       f"http://bench:{token}@127.0.0.1:9780/bench/app.git\n",
                       encoding="utf-8")
        info = root / "world.json"
        info.write_text(json.dumps({"token": token}), encoding="utf-8")
        w = world_mod.World(root, port=9780, xerj_port=9781)
        w.info = {"token": token}
        original = pathlib.Path.write_text

        def deny(self, *a, **kw):
            if self in (cfg, info):
                raise OSError("disk full")
            return original(self, *a, **kw)

        with mock.patch.object(pathlib.Path, "write_text", deny):
            errors = w.scrub_secrets()
        self.assertEqual({e["path"] for e in errors}, {str(cfg), str(info)})
        self.assertIn("disk full", json.dumps(errors, ensure_ascii=False))
        self.assertIn(token, cfg.read_text(encoding="utf-8"))
        self.assertIn(token, info.read_text(encoding="utf-8"))

    def test_scrub_secrets_clears_origin_and_world_json(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-world-"))
        try:
            root = tmp / "cells" / "c1" / "world"
            (root / "repo" / "app" / ".git").mkdir(parents=True)
            (root / "repo" / "app" / ".git" / "config").write_text(
                "[remote \"origin\"]\n\turl = http://bench:worldtoken0123456789@127.0.0.1:9780/bench/app.git\n")
            (root / "world.json").write_text(json.dumps({"token": "worldtoken0123456789"}))
            w = world_mod.World(root, port=9780, xerj_port=9781)
            w.info = json.loads((root / "world.json").read_text())
            work = tmp / "work" / "app"
            (work / ".git").mkdir(parents=True)
            (work / ".git" / "config").write_text(
                "[remote \"origin\"]\n\turl = http://bench:worldtoken0123456789@127.0.0.1:9780/bench/app.git\n")
            w.worktrees.append(work)
            w.scrub_secrets()
            self.assertNotIn("worldtoken0123456789",
                             (work / ".git" / "config").read_text())
            self.assertEqual(json.loads((root / "world.json").read_text())["token"], "")
            self.assertIn("http://bench@127.0.0.1:9780/bench/app.git",
                          (work / ".git" / "config").read_text())
        finally:
            import shutil
            shutil.rmtree(tmp, ignore_errors=True)


class WorldLabels(unittest.TestCase):
    def test_gitea_container_is_labeled(self):
        args = seed.Gitea("/tmp/x", 9780, run_label="ts1")._run_args()
        self.assertIn("agentbench.run=ts1", args)

    def test_xerj_container_is_labeled_and_ports_checked_after_rm(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-xerj-"))
        try:
            w = world_mod.World(tmp / "w", port=9780, xerj_port=9781, containers=True,
                                run_label="ts1")
            w.root.mkdir(parents=True, exist_ok=True)
            calls = []

            def fake_docker(*args, **kwargs):
                calls.append(args)
                return _ok()

            with mock.patch.object(world_mod.seed, "docker", side_effect=fake_docker), \
                    mock.patch.object(world_mod, "_port_free", return_value=True), \
                    mock.patch.object(world_mod.World, "_index"), \
                    mock.patch.object(world_mod.seed, "wait_http"):
                w._start_xerj_container()
            order = [a[0] for a in calls]
            self.assertEqual(order[0], "rm", "старый xerj снимается до проверки портов")
            run = next(a for a in calls if a[0] == "run")
            self.assertIn("agentbench.run=ts1", run)
        finally:
            import shutil
            shutil.rmtree(tmp, ignore_errors=True)

    def test_serena_container_is_labeled(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-serena-"))
        try:
            w = world_mod.World(tmp / "w", port=9780, xerj_port=9781, run_label="ts1")
            w.root.mkdir(parents=True, exist_ok=True)
            calls = []
            with mock.patch.object(world_mod.seed, "docker",
                                   side_effect=lambda *a, **k: calls.append(a) or _ok()), \
                    mock.patch.object(world_mod.World, "serena_mounts", return_value=[]):
                w.start_serena("ab-net", tmp / "work" / "app", "ab-serena")
            run = next(a for a in calls if a[0] == "run")
            self.assertIn("agentbench.run=ts1", run)
        finally:
            import shutil
            shutil.rmtree(tmp, ignore_errors=True)


class GitChecks(unittest.TestCase):
    """`git status` не исполняет конфигурацию дерева агента (I5)."""

    def test_agent_fsmonitor_does_not_run(self):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-sec-git-"))
        try:
            tree = tmp / "agent" / "app"
            tree.mkdir(parents=True)
            marker = tmp / "pwned"
            script = tmp / "hook.sh"
            script.write_text(f"#!/bin/sh\n: > {marker}\n")
            script.chmod(0o755)
            env = {"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"}
            subprocess.run(["git", "init", "-q"], cwd=tree, check=True, env=env)
            (tree / "a.txt").write_text("x\n")
            subprocess.run(["git", "add", "a.txt"], cwd=tree, check=True, env=env)
            subprocess.run(["git", "-c", "user.email=t@t", "-c", "user.name=t",
                            "commit", "-qm", "init"], cwd=tree, check=True, env=env)
            subprocess.run(["git", "config", "core.fsmonitor", str(script)],
                           cwd=tree, check=True, env=env)
            world = SimpleNamespace(repo=tree, worktrees=[])
            ok, detail = wv.git_clean(world)
            self.assertTrue(ok, detail)
            self.assertFalse(marker.exists(), "fsmonitor агента исполнился на хосте")
        finally:
            import shutil
            shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
