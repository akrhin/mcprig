#!/usr/bin/env python3
"""Тесты драйвера 600-парного прогона: возобновление и фиксация бинарей.

Без Docker, без bench.py и без самих 600 пар:

    python3 -m unittest tools/agentbench/test_run_600.py -v
"""
from __future__ import annotations

import argparse
import contextlib
import glob
import io
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_600 as D  # noqa: E402

BINS = {"baseline": "1" * 64, "improved": "2" * 64}
ARGS = argparse.Namespace(models=D.MODELS, agent="build", seed=D.SEED,
                          verify="world", tasks="real", task_timeout=900)


def pair_rows(task, exit_code=0, answer_correct=True):
    return [{"run_id": f"r-{arm}", "arm": arm, "task_id": task,
             "exit_code": exit_code, "answer_correct": answer_correct}
            for arm in ("baseline", "improved")]


def write_dir(out, name, task, *, binaries=BINS, rows=None, failed=None,
              config=None):
    run_dir = os.path.join(out, "runs", name)
    os.makedirs(run_dir, exist_ok=True)
    summary = {"config": config if config is not None else {"only": task}}
    if binaries is not None:
        summary["hashes"] = {"binary_sha256": binaries}
    if failed is not None:
        summary["failed_cells"] = failed
    with open(os.path.join(run_dir, "summary.json"), "w", encoding="utf-8") as fh:
        json.dump(summary, fh)
    if rows is not None:
        with open(os.path.join(run_dir, "runs.jsonl"), "w", encoding="utf-8") as fh:
            for row in rows:
                fh.write(json.dumps(row) + "\n")
    return run_dir


def attempt_record(out, name, task, *, exit_code=0, error=None):
    """Манифест прошлой попытки: что она записала про каталог."""
    os.makedirs(os.path.join(out, "attempts"), exist_ok=True)
    path = os.path.join(out, "attempts", "20260101T000000Z.json")
    with open(path, "w", encoding="utf-8") as fh:
        json.dump({"ran": [{"task": task, "dir": name, "exit": exit_code,
                            "error": error}]}, fh)
    return path


def agent_failure_rows(task):
    """Пара, где improved упал как агент: та же форма, что остановила 600 на rm109."""
    rows = pair_rows(task, answer_correct=True)
    rows[1].update({"exit_code": 1, "failure_kind": "agent",
                    "answer_correct": False})
    return rows


class ResumePlanTest(unittest.TestCase):
    def test_complete_pair_is_skipped(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=pair_rows("t1"))
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_partial_pair_is_rerun(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=pair_rows("t1")[:1])
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t1"])

    def test_timeout_pair_is_excluded_not_rerun(self):
        """rm37: таймаут одного плеча — пара исключена по prereg, а не перегоняется."""
        rows = pair_rows("t1", answer_correct=True)
        rows[0].update({"exit_code": -1, "failure_kind": "timeout",
                        "answer_correct": None})
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=rows)
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_both_arms_timed_out_is_excluded(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1",
                      rows=pair_rows("t1", exit_code=-1, answer_correct=None))
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_verdictless_row_without_flag_is_rerun(self):
        """Нет вердикта без timeout/unverified — неполная пара, а не исключение."""
        rows = pair_rows("t1")
        rows[0].update({"answer_correct": None})
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=rows)
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t1"])

    def test_agent_failure_is_a_verdict(self):
        """Провал агента (код 1) — вердикт «неудача»: пара полная, не перегоняем."""
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=agent_failure_rows("t1"))
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_unverified_pair_is_excluded_not_rerun(self):
        rows = pair_rows("t1", answer_correct=True)
        rows[1].update({"answer_correct": None, "unverified": True})
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=rows)
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_failed_cell_is_rerun(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=pair_rows("t1"), failed={"c": "boom"})
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertEqual(todo, ["t1"])

    def test_binary_mismatch_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            old = {"baseline": BINS["baseline"], "improved": "9" * 64}
            write_dir(tmp, "a", "t1", binaries=old, rows=pair_rows("t1"))
            with self.assertRaises(D.Refused) as ctx:
                D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertIn("другими бинарями", str(ctx.exception))

    def test_unknown_binary_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", binaries=None, rows=pair_rows("t1"))
            with self.assertRaises(D.Refused) as ctx:
                D.plan(["t1"], D.scan_runs(tmp), BINS)
            self.assertIn("без записи бинарей", str(ctx.exception))

    def test_duplicate_order_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "order.txt")
            with open(path, "w", encoding="utf-8") as fh:
                fh.write("t1\nt2\nt1\n")
            with self.assertRaises(ValueError) as ctx:
                D.read_order(path)
            self.assertIn("повторяются", str(ctx.exception))


class CheckCellTest(unittest.TestCase):
    """Стоп — на поломке прибора, а не на провале агента и не на таймауте задачи."""

    def test_agent_failure_cell_passes(self):
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=agent_failure_rows("t1"))
            self.assertIsNone(D.check_cell(run_dir, "t1", BINS, ARGS))

    def test_timeout_arm_is_excluded_not_a_stop(self):
        """rm37: строка timeout — данные: пара исключается, вызов чистый."""
        rows = pair_rows("t1")
        rows[0].update({"exit_code": -1, "failure_kind": "timeout",
                        "answer_correct": None})
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=rows)
            self.assertIsNone(D.check_cell(run_dir, "t1", BINS, ARGS))
            self.assertEqual(D.excluded_pairs(run_dir, "t1"),
                             [{"arm": "baseline", "reason": "timeout"}])

    def test_unverified_arm_is_excluded_not_a_stop(self):
        rows = pair_rows("t1")
        rows[1].update({"answer_correct": None, "unverified": True,
                        "unverified_reason": "empty_answer"})
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=rows)
            self.assertIsNone(D.check_cell(run_dir, "t1", BINS, ARGS))
            self.assertEqual(D.excluded_pairs(run_dir, "t1"),
                             [{"arm": "improved", "reason": "unverified"}])

    def test_harness_failure_stops(self):
        """Отказ стенда — не исключение пары: стоп и разбор прибора."""
        rows = pair_rows("t1")
        rows[0].update({"failure_kind": "harness", "answer_correct": None})
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=rows)
            self.assertIn("пара неполная", D.check_cell(run_dir, "t1", BINS, ARGS))

    def test_missing_row_stops(self):
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=pair_rows("t1")[:1])
            self.assertIn("а не 2", D.check_cell(run_dir, "t1", BINS, ARGS))

    def test_one_arm_twice_stops(self):
        rows = pair_rows("t1")[:1] * 2
        with tempfile.TemporaryDirectory() as tmp:
            run_dir = write_dir(tmp, "a", "t1", rows=rows)
            self.assertIn("пара неполная", D.check_cell(run_dir, "t1", BINS, ARGS))


class StaleAttemptTaintTest(unittest.TestCase):
    """Запись прошлой попытки сверяется с текущими правилами, а не блокирует навсегда."""

    def test_stale_pair_error_does_not_block_complete_pair(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=agent_failure_rows("t1"))
            attempt_record(tmp, "a", "t1",
                           error="пара неполная: у плеча нет вердикта")
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS, ARGS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_stale_pair_error_does_not_block_excluded_pair(self):
        """rm37: запись прежнего кода «пара неполная» не перегоняет исключённую пару."""
        rows = pair_rows("t1")
        rows[0].update({"exit_code": -1, "failure_kind": "timeout",
                        "answer_correct": None})
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=rows)
            attempt_record(tmp, "a", "t1",
                           error="пара неполная: у плеча нет вердикта")
            todo, skipped = D.plan(["t1", "t2"], D.scan_runs(tmp), BINS, ARGS)
            self.assertEqual(todo, ["t2"])
            self.assertEqual([s["task"] for s in skipped], ["t1"])

    def test_failed_call_stays_tainted(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=pair_rows("t1"))
            attempt_record(tmp, "a", "t1", exit_code=2,
                           error="bench.py вернул 2")
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS, ARGS)
            self.assertEqual(todo, ["t1"])

    def test_structural_error_stays_tainted(self):
        rows = pair_rows("t1") + [dict(pair_rows("t1")[0], run_id="dup")]
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=rows)
            attempt_record(tmp, "a", "t1", error="строк в runs.jsonl 3, а не 2")
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS, ARGS)
            self.assertEqual(todo, ["t1"])

    def test_provenance_error_stays_tainted(self):
        with tempfile.TemporaryDirectory() as tmp:
            write_dir(tmp, "a", "t1", rows=pair_rows("t1"),
                      config={"only": "t1", "models": ["other/model"]})
            attempt_record(tmp, "a", "t1", error="summary.json: models другие")
            todo, _ = D.plan(["t1"], D.scan_runs(tmp), BINS, ARGS)
            self.assertEqual(todo, ["t1"])


class RefusedAttemptTest(unittest.TestCase):
    """Отказ до прогонов оставляет манифест попытки, а не молчание."""

    def test_binary_mismatch_is_refused_and_recorded(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = os.path.join(tmp, "out")
            write_dir(out, "a", "t1",
                      binaries={"baseline": BINS["baseline"], "improved": "9" * 64},
                      rows=pair_rows("t1"))
            order = os.path.join(tmp, "order.txt")
            with open(order, "w", encoding="utf-8") as fh:
                fh.write("t1\n")
            baseline = os.path.join(tmp, "mcprig-baseline")
            improved = os.path.join(tmp, "mcprig-improved")
            with open(baseline, "wb") as fh:
                fh.write(b"baseline-bytes")
            with open(improved, "wb") as fh:
                fh.write(b"improved-bytes")
            err = io.StringIO()
            with contextlib.redirect_stdout(io.StringIO()), \
                    contextlib.redirect_stderr(err):
                code = D.main(["--out", out, "--order", order,
                               "--baseline", baseline, "--improved", improved])
            self.assertEqual(code, 2)
            self.assertIn("ОТКАЗ", err.getvalue())
            manifests = glob.glob(os.path.join(out, "attempts", "*.json"))
            self.assertEqual(len(manifests), 1)
            with open(manifests[0], encoding="utf-8") as fh:
                manifest = json.load(fh)
            self.assertEqual(manifest["status"], "refused")
            self.assertIn("другими бинарями", manifest["error"])
            self.assertEqual(manifest["binaries"]["baseline"],
                             D.sha256_file(baseline))
            self.assertEqual(manifest["order"]["n"], 1)
            self.assertTrue(manifest["finished_at"])


class ResumeEndToEndTest(unittest.TestCase):
    """Первый прогон падает на «плохой» задаче: стоп; второй — возобновляет с неё.

    Таймаут пары (`slow`) стоп не даёт: пара записывается исключённой и при
    возобновлении не перегоняется.
    """

    FAKE_BENCH = '''\
import json, os, sys, time
args = sys.argv[1:]
task = args[args.index("--only") + 1]
out = args[args.index("--out") + 1]
with open(os.path.join(out, "bench_invocations.jsonl"), "a") as fh:
    fh.write(json.dumps({"argv": sys.argv, "executable": sys.executable,
                         "env": {"MCPRIG_BASELINE": os.environ.get("MCPRIG_BASELINE"),
                                 "MCPRIG_IMPROVED": os.environ.get("MCPRIG_IMPROVED")}}
                        ) + "\\n")
fail = task == "bad" and os.path.exists(os.path.join(out, "fail_once"))
run_dir = os.path.join(out, "runs", "%020d" % time.time_ns())
os.makedirs(run_dir)
with open(os.path.join(run_dir, "runs.jsonl"), "w") as fh:
    for arm in ("baseline", "improved"):
        row = {"run_id": task + arm, "arm": arm, "task_id": task,
               "exit_code": 1 if fail else 0,
               "answer_correct": None if fail else True}
        if task == "slow" and arm == "baseline":
            row.update({"exit_code": -1, "failure_kind": "timeout",
                        "answer_correct": None})
        fh.write(json.dumps(row) + "\\n")
with open(os.path.join(run_dir, "summary.json"), "w") as fh:
    json.dump({"config": {"only": task}, "hashes": {"binary_sha256": BINARIES},
               "failed_cells": {"c": "boom"} if fail else {}}, fh)
sys.exit(2 if fail else 0)
'''

    def test_stop_on_failed_cell_then_resume(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = os.path.join(tmp, "out")
            os.makedirs(out)
            open(os.path.join(out, "fail_once"), "w").close()
            order = os.path.join(tmp, "order.txt")
            with open(order, "w", encoding="utf-8") as fh:
                fh.write("t1\nslow\nbad\nt3\n")
            baseline = os.path.join(tmp, "mcprig-baseline")
            improved = os.path.join(tmp, "mcprig-improved")
            with open(baseline, "wb") as fh:
                fh.write(b"baseline-bytes")
            with open(improved, "wb") as fh:
                fh.write(b"improved-bytes")
            binaries = {"baseline": D.sha256_file(baseline),
                        "improved": D.sha256_file(improved)}
            bench = os.path.join(tmp, "fake_bench.py")
            with open(bench, "w", encoding="utf-8") as fh:
                fh.write(self.FAKE_BENCH.replace("BINARIES", json.dumps(binaries)))
            argv = ["--out", out, "--order", order, "--baseline", baseline,
                    "--improved", improved, "--bench", bench]

            def run():
                before = set(glob.glob(os.path.join(out, "attempts", "*.json")))
                with contextlib.redirect_stdout(io.StringIO()), \
                        contextlib.redirect_stderr(io.StringIO()):
                    code = D.main(argv)
                new = sorted(set(glob.glob(os.path.join(out, "attempts", "*.json")))
                             - before)
                self.assertEqual(len(new), 1)
                with open(new[0], encoding="utf-8") as fh:
                    return code, json.load(fh)

            code, manifest = run()
            self.assertEqual(code, 3)
            self.assertEqual(manifest["status"], "stopped")
            self.assertEqual([r["task"] for r in manifest["ran"]], ["t1", "slow", "bad"])
            self.assertEqual(manifest["pending"], ["t3"])
            self.assertIn("boom", manifest["error"])
            self.assertEqual(
                [{k: v for k, v in e.items() if k != "dir"} for e in manifest["excluded"]],
                [{"task": "slow", "arm": "baseline", "reason": "timeout"}])

            # bench_cmd: точные флаги и env-переменные бинарей, как их видит bench.py
            with open(os.path.join(out, "bench_invocations.jsonl"),
                      encoding="utf-8") as fh:
                calls = [json.loads(line) for line in fh if line.strip()]
            self.assertEqual(calls[0]["argv"], [
                bench, "run", "--servers", "3", "--profiles", "light",
                "--arms", D.ARMS, "--models", D.MODELS, "--agent", "build",
                "--verify", "world", "--tasks", "real", "--seed", str(D.SEED),
                "--only", "t1", "--reps", "1", "--task-timeout", "900",
                "--jobs", "1", "--out", out])
            for call in calls:
                self.assertEqual(call["executable"], sys.executable)
                self.assertEqual(call["env"]["MCPRIG_BASELINE"],
                                 os.path.abspath(baseline))
                self.assertEqual(call["env"]["MCPRIG_IMPROVED"],
                                 os.path.abspath(improved))

            os.remove(os.path.join(out, "fail_once"))
            code, manifest = run()
            self.assertEqual(code, 0)
            self.assertEqual(manifest["status"], "done")
            self.assertEqual([s["task"] for s in manifest["skipped"]], ["t1", "slow"])
            self.assertEqual([r["task"] for r in manifest["ran"]], ["bad", "t3"])
            self.assertEqual(manifest["pending"], [])
            self.assertEqual(manifest["excluded"], [])
            with open(os.path.join(out, "bench_invocations.jsonl"),
                      encoding="utf-8") as fh:
                tasks = []
                for line in fh:
                    if line.strip():
                        argv = json.loads(line)["argv"]
                        tasks.append(argv[argv.index("--only") + 1])
            # slow вызван один раз: исключённую пару возобновление не перегоняет
            self.assertEqual(tasks, ["t1", "slow", "bad", "bad", "t3"])


if __name__ == "__main__":
    unittest.main()
