#!/usr/bin/env python3
"""Регрессии второго аудита af8024e: отказ инструмента не вердикт.

    python3 -m unittest tools/agentbench/test_audit2.py -v
"""
from __future__ import annotations

import contextlib
import io
import json
import os
import subprocess
import sys
import tempfile
import types
import unittest
from unittest import mock

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import bench as B  # noqa: E402
import run_600 as D  # noqa: E402
import stats as S  # noqa: E402
import world_verify as wv  # noqa: E402
from world import seed  # noqa: E402
from world import world as world_mod  # noqa: E402

BINS = {"baseline": "1" * 64, "improved": "2" * 64}


def proc(code, out="", err=""):
    return subprocess.CompletedProcess(["git"], code, out, err)


class FakeWorld:
    repo = "/nonexistent/ab-world"

    def __init__(self, code, out="", err="", body=None):
        self.code, self.out, self.err, self.body = code, out, err, body

    def git_proc(self, *args, timeout=60):
        return proc(self.code, self.out, self.err)

    def fetch_ref(self, name):
        return f"refs/{name}"

    def branches(self):
        return ["master", "work"]

    def file_text(self, path, ref="HEAD"):
        return self.body


class GitRcTest(unittest.TestCase):
    """rc 1 — доказанный факт, rc 128 — стенд не знает (исключение, не False)."""

    def test_no_conflict_markers_rc1_is_clean_and_rc128_is_an_error(self):
        ok, detail = wv.no_conflict_markers(FakeWorld(1), "work")
        self.assertTrue(ok, detail)
        with self.assertRaises(seed.WorldError):
            wv.no_conflict_markers(FakeWorld(128, "", "fatal: bad revision"), "work")
        ok, detail = wv.no_conflict_markers(
            FakeWorld(0, "refs/work:internal/x.go\n"), "work")
        self.assertFalse(ok, detail)

    def test_no_calls_rc1_is_clean_and_rc128_is_an_error(self):
        ok, detail = wv.no_calls(FakeWorld(1), "ParseHeaderLines", "work")
        self.assertTrue(ok, detail)
        with self.assertRaises(seed.WorldError):
            wv.no_calls(FakeWorld(128, "", "fatal: bad revision"),
                        "ParseHeaderLines", "work")
        ok, detail = wv.no_calls(
            FakeWorld(0, "refs/work:internal/x.go\n", body="func f() { ParseHeaderLines() }\n"),
            "ParseHeaderLines", "work")
        self.assertFalse(ok, detail)

    def test_diffstat_rc128_is_an_error_not_an_empty_diff(self):
        ok = wv.diffstat(FakeWorld(0, "1\t2\tREADME.md\n"), "master", "work")
        self.assertEqual(ok, [("1", "2", "README.md")])
        with self.assertRaises(seed.WorldError):
            wv.diffstat(FakeWorld(128, "", "fatal: bad revision"), "master", "work")

    def test_branch_contains_rc1_is_false_and_rc128_is_an_error(self):
        world = types.SimpleNamespace(repo="/tmp", branches=lambda: ["work"],
                                      fetch_ref=lambda name: f"refs/{name}")
        with mock.patch.object(wv, "_git_in", return_value=proc(1)):
            ok, _ = wv.branch_contains(world, "work", "a" * 40)
            self.assertFalse(ok)
        with mock.patch.object(wv, "_git_in", return_value=proc(128, "", "fatal")):
            with self.assertRaises(seed.WorldError):
                wv.branch_contains(world, "work", "a" * 40)

    def test_git_clean_failure_is_not_dirty(self):
        with tempfile.TemporaryDirectory() as tmp:
            ok, detail = wv.git_clean(types.SimpleNamespace(repo=tmp))
            self.assertIsNone(ok, detail)
            self.assertIn("не выполнился", detail)

    def test_merge_clean_rc128_is_an_error(self):
        world = types.SimpleNamespace(repo="/tmp",
                                      fetch_ref=lambda name: f"refs/{name}")
        with mock.patch.object(wv, "_git_in", return_value=proc(1)):
            ok, _ = wv.merge_clean(world, "master", "work")
            self.assertFalse(ok)
        with mock.patch.object(wv, "_git_in", return_value=proc(128, "", "fatal")):
            with self.assertRaises(seed.WorldError):
                wv.merge_clean(world, "master", "work")

    def test_gofmt_worktree_failure_is_an_error(self):
        world = types.SimpleNamespace(repo="/tmp", root="/tmp",
                                      fetch=lambda rev: "a" * 40)
        with mock.patch.object(wv.tempfile, "mkdtemp", return_value="/tmp/ab-gofmt-x"), \
                mock.patch.object(wv.pathlib.Path, "rmdir"), \
                mock.patch.object(wv.shutil, "which", return_value="/usr/bin/gofmt"), \
                mock.patch.object(wv, "_git_in", return_value=proc(128, "", "fatal")), \
                mock.patch.object(wv.shutil, "rmtree"):
            with self.assertRaises(seed.WorldError):
                wv.gofmt_clean(world, "work")


class ClientIsErrorTest(unittest.TestCase):
    """isError — отказ тула, а не пустой результат: fleet_control не должен пройти."""

    def _client(self):
        client = B.Client.__new__(B.Client)
        client.ident = 0
        return client

    def test_is_error_raises(self):
        client = self._client()
        client.post = lambda payload: {"isError": True,
                                       "content": [{"text": "server exploded"}]}
        with self.assertRaises(RuntimeError) as ctx:
            client.call("invoke_command", {})
        self.assertIn("tool error", str(ctx.exception))
        self.assertIn("server exploded", str(ctx.exception))

    def test_plain_result_returns_text(self):
        client = self._client()
        client.post = lambda payload: {"content": [{"text": "ok"}]}
        self.assertEqual(client.call("invoke_command", {}), "ok")


class HostBinariesTest(unittest.TestCase):
    """Нет бинаря — WorldError, а не пустой docker-том с именем бинаря."""

    def test_missing_binaries_are_refused(self):
        with mock.patch.object(world_mod.shutil, "which", return_value=None):
            with self.assertRaises(seed.WorldError) as ctx:
                world_mod.host_binaries()
        self.assertIn("gitea-mcp", str(ctx.exception))
        self.assertIn("xerj", str(ctx.exception))
        with mock.patch.object(world_mod.shutil, "which", return_value=None):
            with self.assertRaises(seed.WorldError):
                world_mod.World.mcprig_mounts(types.SimpleNamespace())

    def test_found_binaries_become_mount_paths(self):
        with mock.patch.object(world_mod.shutil, "which",
                               side_effect=lambda name: f"/usr/bin/{name}"):
            mounts = world_mod.World.mcprig_mounts(types.SimpleNamespace())
            bins = world_mod.host_binaries()
        self.assertEqual(bins["gitea-mcp"], "/usr/bin/gitea-mcp")
        self.assertEqual(mounts[1], "/usr/bin/gitea-mcp:/opt/world/bin/gitea-mcp:ro")
        self.assertEqual(mounts[3], "/usr/bin/xerj:/opt/world/bin/xerj:ro")


def pair(task):
    return [{"run_id": f"r-{arm}", "arm": arm, "task_id": task,
             "exit_code": 0, "answer_correct": True}
            for arm in ("baseline", "improved")]


def write_run(out, name, task, *, rows=None, summary_extra=None, binaries=BINS):
    run_dir = os.path.join(out, "runs", name)
    os.makedirs(run_dir, exist_ok=True)
    summary = {"config": {"only": task}, "hashes": {"binary_sha256": binaries}}
    summary.update(summary_extra or {})
    with open(os.path.join(run_dir, "summary.json"), "w", encoding="utf-8") as fh:
        json.dump(summary, fh)
    with open(os.path.join(run_dir, "runs.jsonl"), "w", encoding="utf-8") as fh:
        for row in (pair(task) if rows is None else rows):
            fh.write(json.dumps(row) + "\n")
    return run_dir


def write_attempt(out, name, run_dir, exit_code, error=""):
    os.makedirs(os.path.join(out, "attempts"), exist_ok=True)
    with open(os.path.join(out, "attempts", name), "w", encoding="utf-8") as fh:
        json.dump({"ran": [{"task": "t1", "dir": os.path.basename(run_dir),
                            "exit": exit_code, "error": error or None}]}, fh)


class ResumeTaintTest(unittest.TestCase):
    """Возобновление видит exit 2 и грязные поля summary, а не только failed_cells."""

    def test_cleanup_errors_are_rerun(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1", summary_extra={"cleanup_errors": ["x"]})
            runs = D.scan_runs(tmp)
            self.assertIn("cleanup_errors", runs[0]["tainted"])
            todo, skipped = D.plan(["t1"], runs, BINS)
            self.assertEqual((todo, skipped), (["t1"], []))

    def test_exit_two_attempt_taints_the_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_run(tmp, "a", "t1")
            write_attempt(tmp, "1.json", run_dir, 2, "bench.py вернул 2")
            runs = D.scan_runs(tmp)
            task, failed, reason = runs[0]["call_taint"]
            self.assertTrue(failed)
            self.assertIn("вернул 2", reason)
            todo, _ = D.plan(["t1"], runs, BINS)
            self.assertEqual(todo, ["t1"])

    def test_clean_pair_is_skipped(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1")
            todo, skipped = D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertEqual((todo, len(skipped)), ([], 1))

    def test_verifier_hash_mismatch_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1", summary_extra={
                "hashes": {"binary_sha256": BINS, "verifier_sha256": "b" * 64}})
            runs = D.scan_runs(tmp)
            with mock.patch.object(D, "VERIFIER_SHA256", "a" * 64):
                with self.assertRaises(D.Refused):
                    D.plan(["t1"], runs, BINS)

    def test_summary_provenance_mismatch_is_an_error(self):
        args = types.SimpleNamespace(models="m1", agent="build", seed=1,
                                     task_timeout=900)
        data = {"config": {"models": ["other"], "agent": "build", "seed": 1}}
        self.assertIn("models", D.check_provenance(data, args))
        self.assertIsNone(D.check_provenance({"config": {}}, args))
        self.assertIsNone(D.check_provenance({}, args))


class StatsDuplicateTest(unittest.TestCase):
    """Частичный/грязный дубль вытесняется полным; два годных — по-прежнему отказ."""

    def test_partial_duplicate_is_superseded(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1", rows=[{"run_id": "r", "arm": "improved",
                                             "task_id": "t1", "answer_correct": True}])
            write_run(tmp, "b", "t1")
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                paths, _ = S.find_inputs(tmp)
            self.assertEqual(paths, [os.path.join(tmp, "runs", "b", "runs.jsonl")])
            self.assertIn("пара неполная", err.getvalue())

    def test_dirty_duplicate_is_superseded(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1", summary_extra={"cleanup_errors": ["x"]})
            write_run(tmp, "b", "t1")
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                paths, _ = S.find_inputs(tmp)
            self.assertEqual(paths, [os.path.join(tmp, "runs", "b", "runs.jsonl")])
            self.assertIn("не чист", err.getvalue())

    def test_two_clean_complete_duplicates_still_refuse(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1")
            write_run(tmp, "b", "t1")
            with self.assertRaises(ValueError) as ctx:
                S.find_inputs(tmp)
            self.assertIn("посчитана дважды", str(ctx.exception))


class StatsAggregationTest(unittest.TestCase):
    """--dir складывает счётчики и ошибки всех вошедших прогонов, а не одного."""

    def _two(self, tmp):
        write_run(tmp, "a", "t1", summary_extra={
            "n_transcript": 1, "cleanup_errors": ["boom"]})
        write_run(tmp, "b", "t2", summary_extra={
            "n_transcript": 2, "bad_lines": 3})
        used, problems = [], []
        with contextlib.redirect_stderr(io.StringIO()):
            runs_paths, _ = S.find_inputs(tmp, used, problems)
        return used, problems, runs_paths

    def test_metadata_sums_and_keeps_errors(self):
        with tempfile.TemporaryDirectory() as tmp:
            used, _, _ = self._two(tmp)
            meta = S.bench_metadata(tmp, used)
            self.assertEqual(meta["n_transcript"], 3)
            self.assertEqual(meta["bad_lines"], 3)
            self.assertTrue(any("boom" in item for item in meta["cleanup_errors"]))

    def test_main_fails_on_instrumentation_errors(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._two(tmp)
            err = io.StringIO()
            with contextlib.redirect_stderr(err), \
                    contextlib.redirect_stdout(io.StringIO()):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 2, err.getvalue())
            with open(os.path.join(tmp, "stats.json"), encoding="utf-8") as fh:
                data = json.load(fh)
            self.assertTrue(data["instrumentation_problems"])
            self.assertIn("cleanup_errors", " ".join(data["instrumentation_problems"]))

    def test_problems_from_skipped_dir_are_reported(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_run(tmp, "a", "t1")
            bad = write_run(tmp, "b", "t2")
            with open(os.path.join(bad, "summary.json"), encoding="utf-8") as fh:
                data = json.load(fh)
            data["failed_cells"] = {"c": "boom"}
            data["cleanup_errors"] = ["x"]
            with open(os.path.join(bad, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump(data, fh)
            used, problems = [], []
            with contextlib.redirect_stderr(io.StringIO()):
                S.find_inputs(tmp, used, problems)
            self.assertTrue(any("ячейка упала" in item for item in problems))


if __name__ == "__main__":
    unittest.main()
