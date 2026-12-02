#!/usr/bin/env python3
"""Тесты статистики agentbench на синтетических данных (только stdlib).

    python3 -m unittest tools/agentbench/test_stats.py -v
"""
from __future__ import annotations

import contextlib
import http.server
import io
import json
import os
import pathlib
import statistics
import subprocess
import sys
import tempfile
import threading
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import stats as S  # noqa: E402
import report as R  # noqa: E402
import figs as F  # noqa: E402
import attribution as A  # noqa: E402


def fake_runs(n_tasks=5, reps=2, arms=("baseline", "improved")):
    runs = []
    for arm in arms:
        for t in range(1, n_tasks + 1):
            for rep in range(reps):
                ok = (t % 2 == 0) if arm == "baseline" else (t % 3 != 0)
                runs.append({
                    "run_id": f"{arm}-t{t:02d}-r{rep}", "arm": arm, "model": "m1",
                    "agent": "build", "tier": "10", "profile": "standard",
                    "task_id": f"t{t:02d}", "type": "T1" if t % 2 else "T2", "rep": rep,
                    "seed": 1, "wall_ms": 1000 + t * 100 + rep * 10,
                    "answer_correct": ok, "called_target": ok,
                    "steps": 1, "meta_calls": 2, "invoke_calls": 1,
                    "failed_calls": 0, "arg_errors": 0,
                    "tokens_in": 1000 + t, "tokens_out": 100,
                })
    return runs


def fake_calls():
    return [
        {"ts": 1, "server": "svc01", "tool": "a", "ms": 12, "failed": False,
         "request_bytes": 10, "response_bytes": 20, "truncated": False},
        {"ts": 2, "server": "svc01", "tool": "b", "ms": 900, "failed": True,
         "error_text": "request timed out", "truncated": False},
        {"ts": 3, "server": "svc02", "tool": "c", "ms": 40, "failed": True,
         "error_text": "invalid arguments: missing field", "truncated": False},
        {"ts": 4, "server": "svc02", "tool": "d", "ms": 40, "failed": False,
         "truncated": True},
    ]


class ZeroDenominatorTest(unittest.TestCase):
    """Нет вердиктных прогонов — «не измерено» (None), а не 0 % и не [0;0]."""

    @staticmethod
    def _runs():
        return [
            {"run_id": "b-t1", "arm": "baseline", "model": "m1", "agent": "build",
             "tier": "10", "profile": "standard", "task_id": "t01",
             "answer_correct": None, "exit_code": -1, "stderr_tail": "timeout 300s"},
            {"run_id": "b-t2", "arm": "baseline", "model": "m1", "agent": "build",
             "tier": "10", "profile": "standard", "task_id": "t02",
             "answer_correct": None, "unverified": True},
        ]

    def test_rate_is_none_and_wilson_absent(self):
        summary = S.analyze(self._runs(), [])
        ov = summary["overall"]
        self.assertEqual(ov["answerable_n"], 0)
        self.assertIsNone(ov["rate"])
        self.assertNotIn("wilson", ov)
        cell = summary["cells"][0]
        self.assertIsNone(cell["rate"])
        self.assertNotIn("wilson", cell)
        arm = summary["arms_summary"][0]
        self.assertIsNone(arm["rate"])
        self.assertNotIn("wilson", arm)

    def test_design_effect_is_none_without_verdicts(self):
        cell = S.analyze(self._runs(), [])["cells"][0]
        self.assertIsNone(cell["design_effect"])

    def test_tasks_total_and_verdict_are_split(self):
        runs = [{"run_id": f"a-t{t}-r{rep}", "arm": "a", "model": "m1", "agent": "build",
                 "tier": "10", "profile": "standard", "type": "T1",
                 "task_id": f"t0{t}", "answer_correct": None if t == 1 else True}
                for t in (1, 2) for rep in range(2)]
        cell = S.cells(runs, {})[0]
        self.assertEqual((cell["tasks_total"], cell["tasks_verdict"]), (2, 1))
        self.assertEqual(cell["n_tasks"], cell["tasks_verdict"])
        arm = S.arm_summary("a", runs)
        self.assertEqual((arm["tasks_total"], arm["tasks_verdict"]), (2, 1))

    def test_report_prints_not_measured(self):
        summary = S.analyze(self._runs(), [])
        text = R.build(".", summary, self._runs(), "figs")
        total = [line for line in text.splitlines() if line.startswith("Успех")][0]
        self.assertIn("— (не измерено)", total)
        self.assertNotIn("0.0 %", total)


class WilsonTest(unittest.TestCase):
    def test_half_sixty(self):
        lo, hi = S.wilson(30, 60)
        self.assertAlmostEqual(lo, 0.375, delta=0.02)
        self.assertAlmostEqual(hi, 0.625, delta=0.02)

    def test_edges(self):
        self.assertEqual(S.wilson(0, 0), [0.0, 1.0])
        lo, hi = S.wilson(0, 10)
        self.assertEqual(lo, 0.0)
        self.assertGreater(hi, 0.0)
        self.assertLess(hi, 1.0)
        lo, hi = S.wilson(10, 10)
        self.assertEqual(hi, 1.0)
        self.assertLess(lo, 1.0)
        self.assertGreater(lo, 0.0)

    def test_cluster_wider_than_naive_when_icc_high(self):
        runs = []
        for t in range(20):
            ok = t % 2 == 0
            for rep in range(10):
                runs.append({"run_id": f"r{t}-{rep}", "arm": "a", "agent": "x", "tier": "10",
                             "profile": "p", "model": "m", "task_id": f"t{t:02d}", "rep": rep,
                             "answer_correct": ok, "wall_ms": 100})
        summary = S.analyze(runs, [])
        naive = summary["overall"]["wilson"]
        cluster = summary["overall"]["cluster_ci"]
        self.assertGreater(cluster[1] - cluster[0], naive[1] - naive[0])
        self.assertEqual(summary["overall"]["n_tasks"], 20)


class McNemarTest(unittest.TestCase):
    def test_exact_seven_three(self):
        self.assertAlmostEqual(S.mcnemar_exact(7, 3), 0.34375, delta=0.01)

    def test_symmetry_and_empty(self):
        self.assertEqual(S.mcnemar_exact(7, 3), S.mcnemar_exact(3, 7))
        self.assertEqual(S.mcnemar_exact(0, 0), 1.0)
        self.assertEqual(S.mcnemar_exact(5, 5), 1.0)

    def test_paired_diff(self):
        diff, ci, note = S.paired_diff(7, 3, 10)
        self.assertAlmostEqual(diff, 0.4)
        self.assertLess(ci[0], diff)
        self.assertGreater(ci[1], diff)
        self.assertIsNone(note)

    def test_paired_diff_clamped_and_none(self):
        diff, ci, note = S.paired_diff(0, 0, 10)
        self.assertEqual((diff, ci), (0.0, None))
        self.assertIn("мало пар", note)
        diff, ci, note = S.paired_diff(1, 1, 2)
        self.assertEqual((diff, ci), (0.0, None))
        # полный дискорданс: [1, 1] был бы ложной точностью
        diff, ci, note = S.paired_diff(20, 0, 20)
        self.assertAlmostEqual(diff, 1.0)
        self.assertIsNone(ci)
        self.assertIn("край", note)

    def test_exact_large_counts_no_overflow(self):
        self.assertEqual(S.mcnemar_exact(512, 512), 1.0)
        self.assertLess(S.mcnemar_exact(600, 400), 1e-9)
        self.assertGreater(S.mcnemar_exact(1024, 0), 0.0)


class BootstrapTest(unittest.TestCase):
    def test_constant(self):
        lo, hi = S.bootstrap_ci([5.0] * 20)
        self.assertEqual((lo, hi), (5.0, 5.0))

    def test_single_cluster_has_no_ci(self):
        runs = [{"task_id": "t1", "arm": "a", "answer_correct": True}]
        ci, n_tasks = S.cluster_bootstrap_ci(runs)
        self.assertEqual(ci, [None, None])
        self.assertEqual(n_tasks, 1)

    def test_seed_reproducible(self):
        vals = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
        self.assertEqual(S.bootstrap_ci(vals), S.bootstrap_ci(vals))

    def test_empty(self):
        self.assertEqual(S.bootstrap_ci([]), [None, None])


class HolmTest(unittest.TestCase):
    def test_known_values(self):
        adj = S.holm([0.01, 0.04, 0.03])
        self.assertAlmostEqual(adj[0], 0.03)
        self.assertAlmostEqual(adj[1], 0.06)
        self.assertAlmostEqual(adj[2], 0.06)

    def test_monotone(self):
        adj = S.holm([0.5, 0.2, 0.001])
        self.assertLessEqual(min(adj), 1.0)
        self.assertAlmostEqual(adj[2], 0.003)

    def test_monotone_sorted_and_order_kept(self):
        raw = [0.04, 0.01, 0.03]
        adj = S.holm(raw)
        self.assertEqual(len(adj), len(raw))
        self.assertAlmostEqual(adj[1], 0.03)   # 0.01·3
        self.assertAlmostEqual(adj[2], 0.06)   # 0.03·2
        self.assertAlmostEqual(adj[0], 0.06)   # 0.04·1, не меньше предыдущей
        self.assertLessEqual(adj[1], adj[2])
        self.assertLessEqual(adj[2], adj[0])
        raw_sorted = [0.01, 0.03, 0.04]
        adj_sorted = S.holm(raw_sorted)
        self.assertAlmostEqual(adj_sorted[0], 0.03)
        self.assertAlmostEqual(adj_sorted[1], 0.06)
        self.assertAlmostEqual(adj_sorted[2], 0.06)
        self.assertEqual(adj[1], adj_sorted[0])
        self.assertEqual(adj[2], adj_sorted[1])
        self.assertEqual(adj[0], adj_sorted[2])


class TaskLevelMcNemarTest(unittest.TestCase):
    """Повторы не должны раздувать значимость: пара считается по задаче."""

    @staticmethod
    def _runs(reps):
        runs = []
        for arm, ok in (("baseline", True), ("improved", False)):
            for t in range(1, 7):
                for rep in range(reps):
                    runs.append({"run_id": f"{arm}-t{t}-r{rep}", "arm": arm,
                                 "model": "m1", "agent": "build", "tier": "10",
                                 "profile": "standard", "task_id": f"t{t:02d}",
                                 "rep": rep, "answer_correct": ok})
        return runs

    def test_reps_do_not_change_p(self):
        def overall(reps):
            tests = S.mcnemar_tests(self._runs(reps), ["baseline", "improved"])
            return [t for t in tests if t["scope"] == "все прогоны"][0]

        t1, t3 = overall(1), overall(3)
        self.assertEqual(t1["n_tasks"], 6)
        self.assertEqual(t3["n_tasks"], 6)
        self.assertEqual(t1["discordant"], 6)
        self.assertAlmostEqual(t1["p_value"], t3["p_value"])
        self.assertIn("n_tasks", t1)
        self.assertNotIn("n_pairs", t1)

    def test_no_discordant_pairs_has_no_ci(self):
        """b=c=0: разница нулевая, но ДИ разницы — не [0;0], а «не оценим»."""
        runs = []
        for arm, ok in (("baseline", True), ("improved", True)):
            for t in range(1, 7):
                runs.append({"run_id": f"{arm}-t{t}", "arm": arm, "model": "m1",
                             "agent": "build", "tier": "10", "profile": "standard",
                             "task_id": f"t{t:02d}", "answer_correct": ok})
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertEqual((test["b"], test["c"]), (0, 0))
        self.assertIsNone(test["diff_ci"])
        self.assertIn("нет дискордантных пар", test["diff_ci_note"])

    def test_few_discordant_pairs_has_no_ci(self):
        """b+c < MIN_BOOTSTRAP_DISCORDANT: бутстрап на трёх парах — не оценка, причина в отчёте."""
        runs = []
        for arm, ok in (("baseline", True), ("improved", False)):
            for t in range(1, 4):
                runs.append({"run_id": f"{arm}-t{t}", "arm": arm, "model": "m1",
                             "agent": "build", "tier": "10", "profile": "standard",
                             "task_id": f"t{t:02d}", "answer_correct": ok})
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertIsNone(test["diff_ci"])
        self.assertIn("b+c=3", test["diff_ci_note"])

    def test_bootstrap_ci_at_eight_discordant_pairs(self):
        """8 дискордантных пар — порог перцентильного бутстрапа (A/B на 60 задачах)."""
        runs = []
        for t in range(1, 11):
            # 2 обе верно, b=3 (только baseline), c=5 (только improved)
            ok = {"baseline": t <= 5, "improved": t <= 2 or t >= 6}
            for arm, val in ok.items():
                runs.append({"run_id": f"{arm}-t{t}", "arm": arm, "model": "m1",
                             "agent": "build", "tier": "5", "profile": "standard",
                             "task_id": f"t{t:02d}", "answer_correct": val})
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertEqual((test["b"], test["c"], test["discordant"]), (3, 5, 8))
        self.assertIsNotNone(test["diff_ci"])

    def test_slices_equal_to_overall_are_not_published(self):
        """Один tier/profile/model/agent — не срез: строка дублировала бы общую."""
        runs = self._runs(1)
        for r in runs:
            task_no = int(r["task_id"][1:])
            r["type"] = "real-medium" if task_no <= 3 else "real-hard"
            if task_no > 3:
                r["answer_correct"] = r["arm"] == "improved"
        scopes = [t["scope"] for t in S.mcnemar_tests(runs, ["baseline", "improved"])]
        self.assertEqual(scopes.count("все прогоны"), 1)
        self.assertIn("type=real-medium", scopes)
        self.assertIn("type=real-hard", scopes)
        for duplicate in ("tier=10", "profile=standard", "model=m1", "agent=build"):
            self.assertNotIn(duplicate, scopes)


class VerdictTest(unittest.TestCase):
    """Таймаут и непроверенный прогон — не успех и не участник парного теста."""

    @staticmethod
    def _runs(arms=("baseline", "improved"), n_tasks=6, ok=None):
        runs = []
        for arm in arms:
            for t in range(1, n_tasks + 1):
                runs.append({"run_id": f"{arm}-t{t}", "arm": arm, "model": "m1",
                             "agent": "build", "tier": "10", "profile": "standard",
                             "task_id": f"t{t:02d}", "seed": 1,
                             "answer_correct": (arm == "baseline") if ok is None else ok})
        return runs

    def test_run_ok_needs_verdict(self):
        self.assertIsNone(S.run_ok({"answer_correct": True, "exit_code": -1}))
        self.assertIsNone(S.run_ok({"answer_correct": True, "unverified": True}))
        self.assertIsNone(S.run_ok({"called_target": True}))  # вердикта нет — не успех
        self.assertEqual(S.run_ok({"answer_correct": True}), 1)
        self.assertEqual(S.run_ok({"answer_correct": False}), 0)

    def test_harness_failure_leaves_denominator(self):
        """Провал стенда — не «агент не смог»: он вне доли успеха и вне пар.

        `transport_failure` из потока событий — не признак стенда: поток пишет агент,
        поэтому такая строка остаётся провалом агента в знаменателе.
        """
        self.assertIsNone(S.run_ok({"answer_correct": True, "exit_code": 1,
                                     "failure_kind": "harness"}))
        self.assertEqual(S.run_ok({"answer_correct": False, "exit_code": 1,
                                   "transport_failure": True}), 0)
        self.assertEqual(S.run_ok({"answer_correct": False, "exit_code": 1,
                                   "failure_kind": "agent"}), 0)

    def test_agent_failure_is_a_pair_and_counts_as_b(self):
        """Падение агента (код 1) — вердикт «неудача»: пара входит в McNemar (b)."""
        runs = self._runs(n_tasks=1)
        runs[1].update({"exit_code": 1, "failure_kind": "agent"})
        self.assertEqual(S.build_task_pairs(runs, "baseline", "improved"),
                         [(1.0, 0.0)])
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertEqual((test["b"], test["c"], test["n_tasks"]), (1, 0, 1))
        runs = self._runs()
        for r in runs:
            if r["arm"] == "improved":
                r.update({"exit_code": 1, "answer_correct": None,
                          "failure_kind": "harness"})
        vs = S.verdict_stats(runs)
        self.assertEqual(vs["harness_n"], 6)
        self.assertEqual(vs["answerable_n"], 6)
        self.assertEqual(vs["unverified_n"], 0)  # не двойной счёт
        ov = S.analyze(runs, [])["overall"]
        self.assertEqual((ov["answerable_n"], ov["harness_n"]), (6, 6))
        it = S.integrity(runs, [], {})
        self.assertEqual(it["harness_n"], 6)

    def test_timeout_is_not_success_and_not_paired(self):
        runs = self._runs()
        for r in runs:
            if r["arm"] == "improved":
                r["exit_code"] = -1
                r["stderr_tail"] = "timeout 300s"
        summary = S.analyze(runs, [])
        ov = summary["overall"]
        self.assertEqual(ov["n"], 12)
        self.assertEqual(ov["answerable_n"], 6)
        self.assertEqual(ov["k"], 6)          # таймаут не добавил ни успеха, ни провала
        self.assertEqual(ov["timeout_n"], 6)
        self.assertEqual(ov["unverified_n"], 0)
        self.assertAlmostEqual(ov["rate"], 1.0)
        tests = [t for t in summary["mcnemar"] if t["scope"] == "все прогоны"]
        self.assertEqual(tests, [])           # пары без вердикта второй стороны нет

    def test_unverified_is_not_success(self):
        runs = self._runs()
        for r in runs:
            if r["arm"] == "improved":
                r["answer_correct"] = None
                r["unverified"] = True
        summary = S.analyze(runs, [])
        self.assertEqual(summary["overall"]["answerable_n"], 6)
        self.assertEqual(summary["overall"]["unverified_n"], 6)
        self.assertEqual(summary["overall"]["rate"], 1.0)

    def test_unverified_by_reason_sums_to_unverified_n(self):
        """Разбивка рядом с unverified_n: сумма равна ему, старая строка — "unknown"."""
        base = {"arm": "improved", "model": "m1", "agent": "build", "tier": "10",
                "profile": "standard", "answer_correct": None, "unverified": True}
        runs = [dict(base, run_id=f"u{i}", task_id=f"t{i:02d}") for i in range(4)]
        runs[0]["unverified_reason"] = "empty_answer"
        runs[1]["unverified_reason"] = "empty_answer"
        runs[2]["unverified_reason"] = "journal_broken"
        # таймаут — отдельный знаменатель: в разбивку не входит, сумма не двоится
        runs.append(dict(base, run_id="t1", task_id="t09", exit_code=-1))
        ov = S.analyze(runs, [])["overall"]
        self.assertEqual(ov["unverified_by_reason"],
                         {"empty_answer": 2, "journal_broken": 1, "unknown": 1})
        self.assertEqual(sum(ov["unverified_by_reason"].values()), ov["unverified_n"])

    def test_timeout_is_not_counted_twice(self):
        """Строка с failure_kind=harness и маркером таймаута — только таймаут."""
        row = {"run_id": "x-t01", "arm": "improved", "model": "m1", "agent": "build",
               "tier": "10", "profile": "standard", "task_id": "t01", "seed": 1,
               "exit_code": -1, "stderr_tail": "timeout 3s", "stdout_bytes": 0,
               "answer_correct": None, "failure_kind": "harness"}
        self.assertTrue(S.is_timeout(row))
        self.assertFalse(S.is_harness(row))
        vs = S.verdict_stats([row])
        self.assertEqual((vs["timeout_n"], vs["harness_n"]), (1, 0))
        self.assertEqual(vs["answerable_n"] + vs["unverified_n"] + vs["timeout_n"]
                         + vs["harness_n"], vs["n"])
        # без маркера таймаута тот же failure_kind остаётся провалом стенда
        busy = dict(row, exit_code=1, stderr_tail="")
        self.assertTrue(S.is_harness(busy))

    def test_kill_exit_codes_are_not_timeout_by_themselves(self):
        """-1 — таймаут стенда; 137 (SIGKILL) и 124 агента — провал агента (п.1)."""
        self.assertTrue(S.is_timeout({"exit_code": -1}))
        for code in (137, 124):
            self.assertFalse(S.is_timeout({"exit_code": code}), code)
        # текст stderr — канал агента: `timeout 300s` у 137 таймаутом не делает
        self.assertFalse(S.is_timeout({"exit_code": 137, "stderr_tail": "timeout 300s"}))
        self.assertTrue(S.is_timeout({"exit_code": -1, "stderr_tail": "timeout 300s"}))
        # 137 без TimeoutExpired — agent_killed: остаётся в знаменателе, не в timeout_n
        killed = {"run_id": "x-t01", "arm": "improved", "model": "m1", "agent": "build",
                  "tier": "10", "profile": "standard", "task_id": "t01", "seed": 1,
                  "exit_code": 137, "stderr_tail": "", "answer_correct": False,
                  "failure_kind": "agent_killed"}
        self.assertEqual(S.run_ok(killed), 0)
        vs = S.verdict_stats([killed])
        self.assertEqual((vs["timeout_n"], vs["answerable_n"]), (0, 1))

    def test_interrupted_is_not_harness(self):
        """Обрыв стенда — одна категория: transport_failure и 137 не делают его harness."""
        row = {"run_id": "x-t01", "arm": "improved", "model": "m1", "agent": "build",
               "tier": "10", "profile": "standard", "task_id": "t01", "seed": 1,
               "exit_code": 137, "stderr_tail": "", "stdout_bytes": 0,
               "answer_correct": None, "failure_kind": "interrupted",
               "transport_failure": True, "interrupted": True}
        self.assertFalse(S.is_harness(row))
        self.assertFalse(S.is_timeout(row))
        vs = S.verdict_stats([row])
        self.assertEqual((vs["interrupted_n"], vs["harness_n"], vs["timeout_n"]), (1, 0, 0))
        self.assertEqual(vs["answerable_n"] + vs["unverified_n"] + vs["timeout_n"]
                         + vs["harness_n"] + vs["interrupted_n"], vs["n"])


class ExclusionRuleTest(unittest.TestCase):
    """Prereg 600: пара с timeout/unverified в плече выходит из McNemar целиком."""

    @staticmethod
    def _runs(tasks=3, reps=1):
        runs = []
        for t in range(1, tasks + 1):
            for arm in ("baseline", "improved"):
                for rep in range(reps):
                    runs.append({"run_id": f"{arm}-t{t}-r{rep}", "arm": arm, "model": "m1",
                                 "agent": "build", "tier": "10", "profile": "standard",
                                 "seed": 1, "task_id": f"t{t:02d}", "rep": rep,
                                 "answer_correct": True})
        return runs

    def test_exclusion_reason_is_timeout_or_unverified_only(self):
        self.assertEqual(S.exclusion_reason({"exit_code": -1}), "timeout")
        self.assertEqual(S.exclusion_reason({"unverified": True}), "unverified")
        self.assertIsNone(S.exclusion_reason({"answer_correct": True}))
        # поломка прибора — не исключение пары, а причина остановки прогона
        self.assertIsNone(S.exclusion_reason({"failure_kind": "harness"}))
        self.assertIsNone(S.exclusion_reason({"failure_kind": "harness",
                                              "unverified": True}))
        self.assertIsNone(S.exclusion_reason({"interrupted": True}))

    def test_timeout_arm_removes_the_task_from_mcnemar(self):
        runs = self._runs()
        next(r for r in runs if r["task_id"] == "t02"
             and r["arm"] == "baseline").update(
            {"answer_correct": None, "exit_code": -1, "failure_kind": "timeout"})
        self.assertEqual(len(S.build_task_pairs(runs, "baseline", "improved")), 2)
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertEqual(test["n_tasks"], 2)

    def test_one_timed_out_rep_excludes_the_task_not_just_the_rep(self):
        """reps>1: оставшиеся повторы не подменяют правило исключения."""
        runs = self._runs(reps=2)
        next(r for r in runs if r["task_id"] == "t02" and r["arm"] == "baseline"
             and r["rep"] == 0).update(
            {"answer_correct": None, "exit_code": -1, "failure_kind": "timeout"})
        pairs = S.build_task_pairs(runs, "baseline", "improved")
        self.assertEqual(len(pairs), 2)               # не (0.5, 1.0) по t02
        test = [t for t in S.mcnemar_tests(runs, ["baseline", "improved"])
                if t["scope"] == "все прогоны"][0]
        self.assertEqual((test["n_tasks"], test["discordant"]), (2, 0))

    def test_other_arm_still_counted_in_denominators(self):
        """Исключённая пара не выключает само плечо: строка остаётся в счётчиках."""
        runs = self._runs(tasks=1)
        runs[1].update({"answer_correct": None, "unverified": True})
        summary = S.analyze(runs, [])
        self.assertEqual(summary["overall"]["unverified_n"], 1)
        self.assertEqual(summary["overall"]["answerable_n"], 1)
        self.assertEqual(summary["mcnemar"], [])


class SeedKeyTest(unittest.TestCase):
    """Один task_id при двух seed — две разные задачи, а не одна склеенная пара."""

    def test_two_seeds_give_two_pairs(self):
        runs = []
        for seed in (1, 2):
            for arm, ok in (("baseline", True), ("improved", False)):
                for t in range(1, 4):
                    runs.append({"run_id": f"s{seed}-{arm}-t{t}", "arm": arm, "model": "m1",
                                 "agent": "build", "tier": "10", "profile": "standard",
                                 "task_id": f"t{t:02d}", "seed": seed, "answer_correct": ok})
        pairs = S.build_task_pairs(runs, "baseline", "improved")
        self.assertEqual(len(pairs), 6)   # 3 задачи × 2 seed


class IccTest(unittest.TestCase):
    def test_perfect_agreement(self):
        rows = []
        for task, ok in (("a", 1), ("b", 1), ("c", 0), ("d", 0)):
            for rep in range(3):
                rows.append({"task_id": task, "answer_correct": ok, "rep": rep})
        v = S.icc_decompose(rows)
        self.assertIsNotNone(v)
        self.assertEqual(v["method"], "two-way")
        self.assertAlmostEqual(v["icc"], 1.0, delta=1e-9)
        self.assertAlmostEqual(v["share"]["task"], 1.0, delta=1e-9)

    def test_no_repeats(self):
        rows = [{"task_id": "a", "answer_correct": 1},
                {"task_id": "b", "answer_correct": 0}]
        v = S.icc_decompose(rows)
        self.assertIsNone(v["icc"])
        self.assertEqual(v["dropped"], 2)
        self.assertEqual(v["tasks"], 0)
        self.assertEqual(v["dropped_tasks"], ["a", "b"])

    def test_dropped_tasks_make_method_one_way(self):
        rows = []
        for rep, ok in enumerate((1, 1)):
            rows.append({"task_id": "a", "rep": rep, "answer_correct": ok})
        for rep, ok in enumerate((1, 0)):
            rows.append({"task_id": "b", "rep": rep, "answer_correct": ok})
        rows.append({"task_id": "c", "rep": 0, "answer_correct": 1})
        v = S.icc_decompose(rows)
        self.assertEqual(v["dropped"], 1)
        self.assertEqual(v["tasks"], 2)
        self.assertEqual(v["method"], "one-way")
        self.assertIsNotNone(v["icc"])


class ErrorClassTest(unittest.TestCase):
    def test_classes(self):
        self.assertEqual(S.classify_call({"failed": True, "error_text": "deadline exceeded"}),
                         "timeout")
        self.assertEqual(S.classify_call({"failed": True, "error_text": "connection refused"}),
                         "transport")
        self.assertEqual(S.classify_call({"failed": True, "error_text": "invalid schema"}),
                         "arguments")
        self.assertEqual(S.classify_call({"failed": True, "error_text": "HTTP 503"}),
                         "server")
        self.assertEqual(S.classify_call({"failed": True, "error_text": "boom"}), "other")
        self.assertIsNone(S.classify_call({"failed": False}))
        self.assertEqual(S.classify_call({"failed": False, "truncated": True}), "truncated")


class BenchMetadataTest(unittest.TestCase):
    def test_flat_summary(self):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump({"n_transcript": 7}, fh)
            self.assertEqual(S.bench_metadata(tmp)["n_transcript"], 7)

    def test_nested_runs_layout(self):
        with tempfile.TemporaryDirectory() as tmp:
            sub = os.path.join(tmp, "runs", "20260101-000000")
            os.makedirs(sub)
            with open(os.path.join(sub, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump({"n_transcript": 3, "degraded": {"c": ["T4"]}}, fh)
            meta = S.bench_metadata(tmp)
            self.assertEqual(meta["n_transcript"], 3)
            self.assertEqual(meta["degraded"], {"c": ["T4"]})
            self.assertEqual(meta["path"], os.path.join(sub, "summary.json"))

    def test_several_takes_newest_with_warning(self):
        with tempfile.TemporaryDirectory() as tmp:
            old = os.path.join(tmp, "runs", "20260101-000000")
            new = os.path.join(tmp, "runs", "20260102-000000")
            for d, n in ((old, 1), (new, 2)):
                os.makedirs(d)
                with open(os.path.join(d, "summary.json"), "w", encoding="utf-8") as fh:
                    json.dump({"n_transcript": n}, fh)
            os.utime(os.path.join(old, "summary.json"), (1000, 1000))
            os.utime(os.path.join(new, "summary.json"), (2000, 2000))
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                meta = S.bench_metadata(tmp)
            self.assertEqual(meta["n_transcript"], 2)
            self.assertIn("взят самый свежий", err.getvalue())

    def test_ambiguous_time_is_an_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            for name in ("a", "b"):
                d = os.path.join(tmp, "runs", name)
                os.makedirs(d)
                with open(os.path.join(d, "summary.json"), "w", encoding="utf-8") as fh:
                    json.dump({}, fh)
                os.utime(os.path.join(d, "summary.json"), (1500, 1500))
            with self.assertRaises(ValueError) as ctx:
                S.bench_metadata(tmp)
            self.assertIn("не выбрать", str(ctx.exception))


class RunDirMixTest(unittest.TestCase):
    """--dir с несколькими runs/*: совместимые складываются, разные — отказ."""

    @staticmethod
    def _run(directory, seed=1, isolated=True, mtime=1000, task=None,
             binary="b" * 64, tasks_sha="a"):
        os.makedirs(directory)
        arms = ("baseline", "improved") if task else ("improved",)
        with open(os.path.join(directory, "runs.jsonl"), "w", encoding="utf-8") as fh:
            for arm in arms:
                row = {"run_id": f"r-{arm}", "arm": arm, "answer_correct": True,
                       "isolated": isolated}
                if task:
                    row["task_id"] = task
                fh.write(json.dumps(row) + "\n")
        with open(os.path.join(directory, "summary.json"), "w", encoding="utf-8") as fh:
            json.dump({"config": {"seed": seed, "arms": list(arms), "models": ["m1"],
                                  "only": task},
                       "hashes": {"tasks_sha256": {"c": tasks_sha},
                                  "binary_sha256": {"improved": binary}},
                       "isolated": isolated}, fh)
        os.utime(os.path.join(directory, "summary.json"), (mtime, mtime))

    def test_different_runs_are_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._run(os.path.join(tmp, "runs", "a"), seed=1, mtime=1000)
            self._run(os.path.join(tmp, "runs", "b"), seed=2, mtime=2000)
            err = io.StringIO()
            with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 2)
            self.assertIn("разными условиями", err.getvalue())

    def test_different_binary_is_refused(self):
        """Сменившийся бинарь — другие условия: сводка по двум бинарям не считается."""
        with tempfile.TemporaryDirectory() as tmp:
            self._run(os.path.join(tmp, "runs", "a"), binary="a" * 64)
            self._run(os.path.join(tmp, "runs", "b"), binary="b" * 64)
            with self.assertRaises(ValueError) as ctx:
                S.find_inputs(tmp)
            self.assertIn("binary_sha256", str(ctx.exception))

    def test_same_conditions_merge(self):
        """Два каталога одних условий (разные tasks_sha256 от --only) — одна сводка."""
        with tempfile.TemporaryDirectory() as tmp:
            a = os.path.join(tmp, "runs", "a")
            b = os.path.join(tmp, "runs", "b")
            self._run(a, tasks_sha="a", mtime=1000)
            self._run(b, tasks_sha="b", mtime=2000)
            paths, _ = S.find_inputs(tmp)
            self.assertEqual(paths, [os.path.join(a, "runs.jsonl"),
                                     os.path.join(b, "runs.jsonl")])

    def test_single_task_dirs_aggregate(self):
        """Раскладка 600 пар: по каталогу на задачу, строки сводятся вместе."""
        with tempfile.TemporaryDirectory() as tmp:
            self._run(os.path.join(tmp, "runs", "a"), task="t1", tasks_sha="a", mtime=1000)
            self._run(os.path.join(tmp, "runs", "b"), task="t2", tasks_sha="b", mtime=2000)
            with contextlib.redirect_stdout(io.StringIO()), \
                    contextlib.redirect_stderr(io.StringIO()):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 0)
            with open(os.path.join(tmp, "stats.json"), encoding="utf-8") as fh:
                data = json.load(fh)
            self.assertEqual(data["n_runs"], 4)
            self.assertEqual(data["n_tasks"], 2)

    def test_failed_cell_dir_is_skipped(self):
        with tempfile.TemporaryDirectory() as tmp:
            good = os.path.join(tmp, "runs", "a")
            bad = os.path.join(tmp, "runs", "b")
            self._run(good, task="t1")
            self._run(bad, task="t2")
            with open(os.path.join(bad, "summary.json"), encoding="utf-8") as fh:
                data = json.load(fh)
            data["failed_cells"] = {"c": "RuntimeError: boom"}
            with open(os.path.join(bad, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump(data, fh)
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                paths, _ = S.find_inputs(tmp)
            self.assertEqual(paths, [os.path.join(good, "runs.jsonl")])
            self.assertIn("ячейка упала", err.getvalue())

    def test_duplicate_task_is_refused(self):
        """Одна задача дважды = 1201 строка вместо 1200 — сводке верить нельзя."""
        with tempfile.TemporaryDirectory() as tmp:
            self._run(os.path.join(tmp, "runs", "a"), task="t1")
            self._run(os.path.join(tmp, "runs", "b"), task="t1", tasks_sha="b")
            with self.assertRaises(ValueError) as ctx:
                S.find_inputs(tmp)
            self.assertIn("посчитана дважды", str(ctx.exception))


class EndToEndTest(unittest.TestCase):
    def test_analyze_and_files(self):
        runs = fake_runs()
        calls = fake_calls()
        summary = S.analyze(runs, calls)
        self.assertEqual(summary["n_runs"], len(runs))
        self.assertEqual(summary["overall"]["n"], len(runs))
        self.assertTrue(summary["cells"])
        self.assertTrue(summary["mcnemar"])
        for t in summary["mcnemar"]:
            self.assertGreaterEqual(t["p_value"], 0.0)
            self.assertLessEqual(t["p_value"], 1.0)
            self.assertIn("p_holm", t)
        self.assertIn("icc", summary)
        self.assertEqual(summary["errors"]["by_class"]["timeout"], 1)
        self.assertEqual(summary["errors"]["by_class"]["arguments"], 1)
        self.assertEqual(summary["errors"]["by_class"]["truncated"], 1)

    def test_main_writes_outputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            runs = fake_runs()
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for r in runs:
                    fh.write(json.dumps(r, ensure_ascii=False) + "\n")
            with open(os.path.join(tmp, "calls.jsonl"), "w", encoding="utf-8") as fh:
                for c in fake_calls():
                    fh.write(json.dumps(c) + "\n")
            code = S.main(["--dir", tmp])
            self.assertEqual(code, 0)
            for name in ("stats.json", "runs.csv"):
                self.assertTrue(os.path.exists(os.path.join(tmp, name)), name)
            with open(os.path.join(tmp, "stats.json"), encoding="utf-8") as fh:
                data = json.load(fh)
            self.assertEqual(data["n_runs"], len(runs))
            self.assertEqual(data["params"]["boot"], S.BOOT)
            with open(os.path.join(tmp, "runs.csv"), encoding="utf-8") as fh:
                header = fh.readline()
            self.assertIn("run_id", header)
            self.assertIn("wall_ms", header)

    def test_cells_include_agent(self):
        runs = fake_runs()
        extra = []
        for r in runs[:4]:
            r2 = dict(r)
            r2["agent"] = "other"
            r2["run_id"] = r["run_id"] + "-o"
            extra.append(r2)
        summary = S.analyze(runs + extra, [])
        self.assertEqual(sorted(summary["agents"]), ["build", "other"])
        self.assertEqual({c["agent"] for c in summary["cells"]}, {"build", "other"})

    def test_nested_run_dirs(self):
        with tempfile.TemporaryDirectory() as tmp:
            sub = os.path.join(tmp, "runs", "20260101-000000")
            os.makedirs(sub)
            with open(os.path.join(sub, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for r in fake_runs():
                    fh.write(json.dumps(r) + "\n")
            with open(os.path.join(sub, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump({"config": {"seed": 1}}, fh)
            paths, _ = S.find_inputs(tmp)
            self.assertEqual(paths, [os.path.join(sub, "runs.jsonl")])

    def test_empty_runs_file_returns_two(self):
        with tempfile.TemporaryDirectory() as tmp:
            open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8").close()
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 2)
            self.assertIn("прогонов нет", err.getvalue())
            self.assertFalse(os.path.exists(os.path.join(tmp, "stats.json")))

    def test_token_source_none_is_unknown(self):
        runs = [{"tokens_source": "none", "tokens_in": 0, "tokens_out": 0, "cost": 0},
                {"tokens_source": "stdout", "tokens_in": 10, "tokens_out": 5, "cost": 0.002}]
        t = S.token_stats(runs)
        self.assertEqual(t["n_with_source"], 1)
        self.assertEqual(t["n_without_source"], 1)
        self.assertEqual(t["tokens_in"], 10)
        self.assertAlmostEqual(t["cost"], 0.002)

    def test_token_source_missing_is_unknown(self):
        """Поля tokens_source нет — источник неизвестен, а не «ноль токенов» (п.5)."""
        t = S.token_stats([{"tokens_in": 7, "tokens_out": 1, "cost": 0.001}])
        self.assertEqual(t["n_with_source"], 0)
        self.assertEqual(t["n_without_source"], 1)
        self.assertIsNone(t["tokens_in"])
        self.assertIsNone(t["tokens_out"])
        self.assertIsNone(t["cost"])

    def test_integrity_counts_injected_failures(self):
        """injected — только отказы парка; invalid argument — ошибка агента."""
        calls = [{"failed": True, "error_text": "upstream 500 boom"},
                 {"failed": True, "error_text": "Upstream 500 boom"},
                 {"failed": True, "error_text": "invalid argument: x"},
                 {"failed": True, "error_text": "boom"},
                 {"failed": False}]
        runs = [{"unverified": True, "exit_code": 0}]
        it = S.integrity(runs, calls, {"n_transcript": 2}, 3)
        self.assertEqual(it["injected_failures"], 2)  # регистр не меняет вердикт
        self.assertEqual(it["bad_lines"], 3)
        self.assertEqual(it["n_transcript"], 2)
        self.assertEqual(it["unverified_runs"], 1)

    def test_quantile_and_median(self):
        vals = list(range(1, 101))
        self.assertEqual(S.quantile(vals, 0.5), 50)
        self.assertEqual(S.quantile(vals, 0.95), 95)
        self.assertAlmostEqual(statistics.median(vals), 50.5)


class ReportTest(unittest.TestCase):
    def _write(self, tmp, bench_summary=None):
        with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
            for r in fake_runs():
                fh.write(json.dumps(r) + "\n")
        with open(os.path.join(tmp, "calls.jsonl"), "w", encoding="utf-8") as fh:
            for c in fake_calls():
                fh.write(json.dumps(c) + "\n")
        if bench_summary is not None:
            with open(os.path.join(tmp, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump(bench_summary, fh)

    def test_report_with_bench_summary(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._write(tmp, {
                "config": {"verify": "real"}, "cells": {}, "n_runs": 20, "n_calls": 4,
                "n_transcript": 20, "judge": {"kappa": 0.71},
                "degraded": {"s5-heavy-m1": ["T4"], "s10-heavy-m1": ["T5"]},
                "verify": "real",
            })
            self.assertEqual(S.main(["--dir", tmp]), 0)
            self.assertEqual(R.main(["--dir", tmp]), 0)
            with open(os.path.join(tmp, "report.md"), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("деградаций 2 ячеек", text)
            self.assertIn("s5-heavy-m1: T4", text)
            self.assertNotIn("{'s5-heavy-m1'", text)
            self.assertIn("каппа судьи 0.710", text)
            self.assertIn("10000 ресэмплов", text)
            self.assertIn(str(S.SEED), text)
            self.assertIn("| плечо |", text)
            self.assertNotIn("Серверы синтетические", text)

    def test_report_single_task_says_ci_unestimable(self):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for r in fake_runs(n_tasks=1):
                    fh.write(json.dumps(r) + "\n")
            self.assertEqual(S.main(["--dir", tmp]), 0)
            self.assertEqual(R.main(["--dir", tmp]), 0)
            with open(os.path.join(tmp, "report.md"), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("ДИ не оценим: одна задача", text)

    def test_verdict_line_names_harness(self):
        """B = T + U + H: harness-прогоны тоже без вердикта и должны быть названы."""
        line = R.verdict_line({"n": 240, "answerable_n": 237, "timeout_n": 2,
                               "unverified_n": 0, "harness_n": 1})
        self.assertIn("из 240 прогонов 3 без вердикта", line)
        self.assertIn("таймаут 2", line)
        self.assertIn("непроверено 0", line)
        self.assertIn("harness 1", line)
        self.assertIn("считается по 237", line)

    def test_verdict_line_omits_zero_harness(self):
        line = R.verdict_line({"n": 10, "answerable_n": 8, "timeout_n": 2,
                               "unverified_n": 0, "harness_n": 0})
        self.assertNotIn("harness", line)

    def test_report_truncated_unknown(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._write(tmp)
            calls = [dict(c, truncated=None) for c in fake_calls()]
            with open(os.path.join(tmp, "calls.jsonl"), "w", encoding="utf-8") as fh:
                for c in calls:
                    fh.write(json.dumps(c) + "\n")
            self.assertEqual(S.main(["--dir", tmp]), 0)
            self.assertEqual(R.main(["--dir", tmp]), 0)
            with open(os.path.join(tmp, "report.md"), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("усечённых ответов н/д", text)

    def test_report_verdict_hashes_and_judge_cost(self):
        with tempfile.TemporaryDirectory() as tmp:
            runs = fake_runs()
            runs[0] = dict(runs[0], exit_code=-1, stderr_tail="timeout 300s")
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for r in runs:
                    fh.write(json.dumps(r) + "\n")
            with open(os.path.join(tmp, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump({
                    "config": {"verify": "judge"},
                    "judge": {"kappa": 0.8, "model": "opencode-go/glm-5.3-flash",
                              "judge_tokens_in": 900, "judge_tokens_out": 120,
                              "judge_cost": 0.0123},
                    "hashes": {"seed": 1, "bench_version": "2.2",
                               "tasks_sha256": {"c1": "a" * 64},
                               "catalog_sha256": {"c1": "b" * 64},
                               "binary_sha256": {"baseline": "c" * 64,
                                                 "improved": "d" * 64},
                               "rubric_sha256": {"c1": "e" * 64}},
                }, fh)
            self.assertEqual(S.main(["--dir", tmp]), 0)
            self.assertEqual(R.main(["--dir", tmp]), 0)
            with open(os.path.join(tmp, "report.md"), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("без вердикта (таймаут 1, непроверено 0)", text)
            self.assertIn("tasks/catalog/binary/rubric sha256", text)
            self.assertIn("Судья opencode-go/glm-5.3-flash", text)
            self.assertIn("0.0123", text)
            self.assertIn("seed 1, bench 2.2", text)

    def test_report_requires_stats(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._write(tmp)
            self.assertEqual(R.main(["--dir", tmp]), 2)
            self.assertFalse(os.path.exists(os.path.join(tmp, "report.md")))

    def test_report_empty_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(R.main(["--dir", tmp]), 0)
            with open(os.path.join(tmp, "report.md"), encoding="utf-8") as fh:
                text = fh.read()
            self.assertIn("Прогонов нет", text)
            self.assertNotIn("0 из 0", text)


class ZeroDenominatorMainTest(unittest.TestCase):
    """Ноль вердиктов: stats.json пишется, но код 2 и «нет вердиктов», без traceback (п.2)."""

    def test_no_verdicts_returns_two_and_writes_stats(self):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for i in range(3):
                    fh.write(json.dumps({"run_id": f"t{i}", "arm": "a", "model": "m1",
                                         "agent": "build", "task_id": f"t0{i}",
                                         "answer_correct": None, "exit_code": -1,
                                         "stderr_tail": "timeout 10s"}) + "\n")
            out, err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 2)
            self.assertTrue(os.path.exists(os.path.join(tmp, "stats.json")))
            self.assertIn("нет вердиктов", out.getvalue())


class InterruptedCategoryTest(unittest.TestCase):
    """Обрыв стенда — категория публикации: сумма всех == n, в отчёте назван (п.4)."""

    def _summary(self):
        base = {"arm": "a", "model": "m1", "agent": "build"}
        runs = [
            dict(base, run_id="ok1", task_id="t1", answer_correct=True),
            dict(base, run_id="bad1", task_id="t2", answer_correct=False),
            dict(base, run_id="to1", task_id="t3", answer_correct=None, exit_code=-1,
                 stderr_tail="timeout 10s"),
            dict(base, run_id="h1", task_id="t4", answer_correct=None,
                 failure_kind="harness"),
            dict(base, run_id="u1", task_id="t5", answer_correct=None, unverified=True),
            dict(base, run_id="i1", task_id="t6", answer_correct=None, exit_code=143,
                 interrupted=True, failure_kind="interrupted"),
        ]
        return S.analyze(runs, []), runs

    def test_categories_sum_to_n(self):
        summary, _ = self._summary()
        ov = summary["overall"]
        total = (ov["answerable_n"] + ov["timeout_n"] + ov["harness_n"]
                 + ov["interrupted_n"] + ov["unverified_n"])
        self.assertEqual(total, ov["n"])
        self.assertEqual(ov["interrupted_n"], 1)
        for row in summary["cells"] + summary["arms_summary"]:
            self.assertEqual(row["interrupted_n"], 1)

    def test_report_names_interrupted(self):
        summary, runs = self._summary()
        text = R.build(".", summary, runs, "figs")
        self.assertIn("обрыв стенда", text)

    def test_integrity_carries_interrupted(self):
        summary, _ = self._summary()
        self.assertEqual(summary["integrity"]["interrupted_n"], 1)


class DesignEffectRepsTest(unittest.TestCase):
    """reps — повторы на задачу среди вердиктных прогонов, а не все строки (п.10)."""

    def test_reps_count_answerable_runs(self):
        runs = []
        for t in range(2):
            for rep in range(4):
                verdict = rep == 0
                runs.append({"run_id": f"r{t}{rep}", "arm": "a", "agent": "build",
                             "model": "m1", "tier": "10", "profile": "standard",
                             "task_id": f"t{t}",
                             "answer_correct": True if verdict else None,
                             **({} if verdict else {"unverified": True})})
        icc_map = {S.icc_lookup_key("a", "build", "m1"): {"icc": 0.5}}
        cell = S.cells(runs, icc_map)[0]
        self.assertEqual(cell["answerable_n"], 2)
        self.assertEqual(cell["reps"], 1.0)
        self.assertEqual(cell["design_effect"], 1.0)


class ReportKappaHashesTest(unittest.TestCase):
    """Рядом с каппой — цель и порог пар; пустые хеши названы (п.9)."""

    def test_kappa_shows_target_and_min_pairs(self):
        bench = {"judge": {"kappa": 0.42, "pairs_total": 3, "min_pairs": 5,
                           "meets_target": False, "target": 0.7}}
        text = "\n".join(R.bench_block(bench))
        self.assertIn("пар 3", text)
        self.assertIn("нужно ≥ 5", text)
        self.assertIn("не достигнута", text)

    def test_judge_says_self_agreement_not_validity(self):
        """Каппа 1.0 на перекошенной выборке — повторяемость, а не валидность (п.4)."""
        pairs = [[5, 5]] * 40 + [[2, 2]]
        bench = {"judge": {"kappa": 1.0, "agreement": 1.0, "pairs_total": 41,
                           "min_pairs": 20, "meets_target": True, "target": 0.7,
                           "pair_scores": pairs}}
        text = "\n".join(R.bench_block(bench))
        self.assertIn("самосогласие судьи: 41/41", text)
        self.assertIn("temperature 0", text)
        self.assertIn("каппа 1.000 при случайном согласии 0.952", text)
        self.assertIn("это повторяемость, а не валидность", text)
        self.assertIn("оценок 1, 3, 4 в выборке нет", text)

    def test_tokens_unknown_print_na(self):
        """Нет источника токенов — «н/д», а не 0 (п.5)."""
        text = "\n".join(R.cost_block({"tokens": {"tokens_in": None, "tokens_out": None,
                                                  "cost": None, "n_with_source": 0,
                                                  "n_without_source": 3}}, {}))
        self.assertIn("токенов вход н/д", text)
        self.assertIn("выход н/д", text)

    def test_empty_hashes_named(self):
        text = "\n".join(R.hashes_block({"present": True}))
        self.assertIn("входы не зафиксированы", text)


class SummaryAbsentTest(unittest.TestCase):
    """Нет summary.json — это «н/д», а не измеренные нули (находка 1)."""

    def test_integrity_none_without_summary(self):
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [], {})
        self.assertIsNone(it["failed_cells"])
        self.assertIsNone(it["degraded"])

    def test_integrity_empty_dict_when_summary_present(self):
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [],
                         {"present": True, "failed_cells": {}, "degraded": {}})
        self.assertEqual(it["failed_cells"], {})
        self.assertEqual(it["degraded"], {})

    def test_integrity_partial_summary_is_unknown_not_zero(self):
        """Частичный summary.json (`{}` или без поля) — «н/д», не «ноль упавших» (п.5)."""
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [],
                         {"present": True})
        self.assertIsNone(it["failed_cells"])
        self.assertIsNone(it["degraded"])
        self.assertIsNone(it["probe_sources"])
        self.assertIsNone(it["journal_broken_runs"])
        self.assertIsNone(it["untrusted_runs"])
        self.assertIsNone(it["calls_source_mismatch"])

    def test_integrity_carries_verdict_source(self):
        """Источник вердикта и расхождения журнала доходят до отчёта (п.4)."""
        bench = {"present": True, "probe_sources": {"journal": 60, "stdout": 2},
                 "calls_source_mismatch": 1, "journal_broken_runs": 0,
                 "untrusted_runs": 2}
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [], bench)
        self.assertEqual(it["probe_sources"], {"journal": 60, "stdout": 2})
        self.assertEqual(it["calls_source_mismatch"], 1)
        self.assertEqual(it["journal_broken_runs"], 0)
        self.assertEqual(it["untrusted_runs"], 2)
        text = "\n".join(R.integrity_block(it))
        self.assertIn("Источник вердикта: journal 60, stdout 2", text)
        self.assertIn("расхождений источников 1", text)
        self.assertIn("untrusted 2", text)

    def test_integrity_names_self_reported_calls(self):
        """P1-3: real без журнала парка — учёт по самоотчёту, и отчёт это говорит."""
        bench = {"present": True, "probe_sources": {"world": 3},
                 "calls_source_mismatch": 0, "journal_broken_runs": 0,
                 "calls_untrusted_runs": 3, "untrusted_runs": 0}
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [], bench)
        self.assertEqual(it["calls_untrusted_runs"], 3)
        text = "\n".join(R.integrity_block(it))
        self.assertIn("самоотчёту", text)
        self.assertIn("не доказывает обход стенда", text)

    def test_integrity_source_unknown_without_summary(self):
        """Нет summary.json — источник вердикта «н/д», а не «0 расхождений» (п.4)."""
        it = S.integrity([{"run_id": "r1", "answer_correct": True}], [], {})
        text = "\n".join(R.integrity_block(it))
        self.assertIn("Источник вердикта: н/д", text)
        self.assertIn("расхождений источников н/д", text)
        self.assertIn("untrusted н/д", text)

    def test_report_hashes_not_fixed_without_summary(self):
        text = "\n".join(R.hashes_block({}))
        self.assertIn("входы не зафиксированы", text)
        self.assertIn("summary.json нет", text)

    def test_report_hashes_accept_string_verifier_sha(self):
        """`verifier_sha256` — строка: отчёт не падает на `values("…")`."""
        text = "\n".join(R.hashes_block({"present": True,
                                         "hashes": {"verifier_sha256": "a" * 64}}))
        self.assertIn("входы зафиксированы", text)
        self.assertIn("aaaaaaaaaaaa", text)

    def test_report_hashes_not_fixed_when_only_seed(self):
        text = "\n".join(R.hashes_block({"present": True, "hashes": {"seed": 1}}))
        self.assertIn("входы не зафиксированы", text)
        self.assertNotIn("входы зафиксированы", text)

    def test_report_cost_judge_unknown_without_summary(self):
        text = "\n".join(R.cost_block({"tokens": {}, "verify": ["judge"]}, {}))
        self.assertIn("стоимость н/д", text)
        self.assertNotIn("нулевая", text)

    def test_report_cost_judge_mode_without_metadata(self):
        text = "\n".join(R.cost_block({"tokens": {}, "verify": ["judge"]},
                                      {"present": True}))
        self.assertIn("стоимость н/д", text)


class ZeroCallsRateTest(unittest.TestCase):
    """Ноль вызовов — доля отказов «н/д», а не 0 % (находка 6)."""

    def test_failed_rate_none_without_calls(self):
        self.assertIsNone(S.error_stats([], [])["failed_rate"])

    def test_report_failed_rate_not_available(self):
        text = R.errors_block(S.error_stats([], []))
        self.assertIn("(н/д)", text)
        self.assertNotIn("0.0 %", text)


class HarnessCategoryMainTest(unittest.TestCase):
    """CLI называет harness, и сумма категорий сходится с n (находка 2)."""

    def test_cli_names_harness_and_sums_to_n(self):
        rows = [
            {"run_id": "ok", "arm": "a", "task_id": "t1", "answer_correct": True},
            {"run_id": "h", "arm": "a", "task_id": "t2", "answer_correct": None,
             "failure_kind": "harness"},
            {"run_id": "u", "arm": "a", "task_id": "t3", "answer_correct": None,
             "unverified": True},
        ]
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                for r in rows:
                    fh.write(json.dumps(r) + "\n")
            out, err = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = S.main(["--dir", tmp])
            self.assertEqual(code, 0)
            self.assertIn("harness 1", out.getvalue())
            self.assertNotIn("предупреждение", err.getvalue())


class NoTasksMessageTest(unittest.TestCase):
    """n_tasks=0 — «задач нет», а не «одна задача»; reps без задач — None (3, 5)."""

    def test_cli_zero_tasks_not_one_task(self):
        runs = [{"run_id": "a", "arm": "a", "task_id": "t1", "answer_correct": None,
                 "unverified": True}]
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                fh.write(json.dumps(runs[0]) + "\n")
            out = io.StringIO()
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(io.StringIO()):
                S.main(["--dir", tmp])
            self.assertIn("задач нет", out.getvalue())
            self.assertNotIn("одна задача", out.getvalue())

    def test_reps_none_without_tasks(self):
        cell = S.cells([{"run_id": "a", "arm": "a", "task_id": "t1",
                         "answer_correct": None, "unverified": True}], {})[0]
        self.assertIsNone(cell["reps"])
        self.assertIsNone(cell["design_effect"])


class RatingByCategoryTest(unittest.TestCase):
    """rating_by_* публикует harness/interrupted, категории сходятся с n (находка 4)."""

    def test_rating_by_carries_categories(self):
        base = {"arm": "a", "agent": "build", "tier": "10"}
        runs = [
            dict(base, run_id="ok", answer_correct=True),
            dict(base, run_id="to", answer_correct=None, exit_code=-1,
                 stderr_tail="timeout 10s"),
            dict(base, run_id="h", answer_correct=None, failure_kind="harness"),
            dict(base, run_id="i", answer_correct=None, interrupted=True,
                 failure_kind="interrupted"),
            dict(base, run_id="u", answer_correct=None, unverified=True),
        ]
        row = S.rating_by(runs, "tier")[0]
        self.assertEqual(row["harness_n"], 1)
        self.assertEqual(row["interrupted_n"], 1)
        total = (row["answerable_n"] + row["timeout_n"] + row["harness_n"]
                 + row["interrupted_n"] + row["unverified_n"])
        self.assertEqual(total, row["n"])


class BootValidationTest(unittest.TestCase):
    """--boot 0 — понятная ошибка и код 2, а не IndexError (находка 7)."""

    def test_main_rejects_zero_boot(self):
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                fh.write(json.dumps({"run_id": "r1", "arm": "a",
                                     "answer_correct": True}) + "\n")
            err = io.StringIO()
            with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(err):
                code = S.main(["--dir", tmp, "--boot", "0"])
            self.assertEqual(code, 2)
            self.assertIn("--boot", err.getvalue())
            self.assertFalse(os.path.exists(os.path.join(tmp, "stats.json")))

    def test_bootstrap_functions_reject_zero(self):
        rows = [{"task_id": "t1", "answer_correct": True},
                {"task_id": "t2", "answer_correct": False}]
        with self.assertRaises(ValueError):
            S.cluster_bootstrap_ci(rows, boot=0)
        with self.assertRaises(ValueError):
            S.bootstrap_mean_ci([1.0, 2.0, 3.0], boot=0)


class MixedConditionsLoadTest(unittest.TestCase):
    """report/figs на смешанных условиях — ошибка с кодом 2, не traceback (8)."""

    def _mixed(self, tmp):
        for name, seed in (("a", 1), ("b", 2)):
            d = os.path.join(tmp, "runs", name)
            os.makedirs(d)
            with open(os.path.join(d, "runs.jsonl"), "w", encoding="utf-8") as fh:
                fh.write(json.dumps({"run_id": "r1", "arm": "improved",
                                     "answer_correct": True}) + "\n")
            with open(os.path.join(d, "summary.json"), "w", encoding="utf-8") as fh:
                json.dump({"config": {"seed": seed, "arms": ["improved"],
                                      "models": ["m1"]},
                           "hashes": {"tasks_sha256": {"c": "a" * 64}},
                           "isolated": True}, fh)
        os.utime(os.path.join(tmp, "runs", "a", "summary.json"), (1000, 1000))
        os.utime(os.path.join(tmp, "runs", "b", "summary.json"), (2000, 2000))

    def test_report_load_returns_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._mixed(tmp)
            summary, runs, err = R.load(tmp)
            self.assertIsNone(summary)
            self.assertIn("разными условиями", err)
            with contextlib.redirect_stderr(io.StringIO()), \
                    contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(R.main(["--dir", tmp]), 2)

    def test_figs_load_returns_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._mixed(tmp)
            data, runs, calls, err = F.load(tmp)
            self.assertIsNone(data)
            self.assertIn("разными условиями", err)


class AttributionMissingCallsTest(unittest.TestCase):
    """Нет calls.jsonl — «файла нет», стена 0 — без деления на ноль (находка 10)."""

    def test_read_missing_returns_none(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertIsNone(A.read(pathlib.Path(tmp) / "calls.jsonl"))
            empty = pathlib.Path(tmp) / "empty.jsonl"
            empty.write_text("", encoding="utf-8")
            self.assertEqual(A.read(empty), [])

    def test_main_without_calls_and_zero_wall(self):
        script = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                              "attribution.py")
        with tempfile.TemporaryDirectory() as tmp:
            with open(os.path.join(tmp, "runs.jsonl"), "w", encoding="utf-8") as fh:
                fh.write(json.dumps({"run_id": "r1", "wall_ms": 0,
                                     "answer_correct": True}) + "\n")
            proc = subprocess.run([sys.executable, script, tmp],
                                  capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertIn("calls.jsonl нет", proc.stdout)
            self.assertIn("проценты не считаются", proc.stdout)


class E1VolStatusTest(unittest.TestCase):
    """Ответ 500 от list_commands — ошибка, а не «объём каталога» (находка 11)."""

    def test_error_status_refused(self):
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_POST(self):
                body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
                req = json.loads(body or b"{}")
                method = req.get("method")
                if method == "initialize":
                    self.send_response(200)
                    self.send_header("Mcp-Session-Id", "s1")
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    self.wfile.write(b'{"jsonrpc":"2.0","id":1,"result":{}}')
                elif method == "notifications/initialized":
                    self.send_response(202)
                    self.end_headers()
                else:
                    self.send_response(500)
                    self.end_headers()
                    self.wfile.write(b"internal error")

            def log_message(self, *args):
                pass

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        port = server.server_address[1]
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            script = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                  "e1vol.py")
            with tempfile.TemporaryDirectory() as tmp:
                fake_bin = os.path.join(tmp, "fakebin")
                with open(fake_bin, "w", encoding="utf-8") as fh:
                    fh.write("#!/bin/sh\nsleep 30\n")
                os.chmod(fake_bin, 0o755)
                out_path = os.path.join(tmp, "bytes.json")
                proc = subprocess.run(
                    [sys.executable, script, "--bin", fake_bin, "--config", "x",
                     "--data-dir", tmp, "--out", out_path, "--port", str(port)],
                    capture_output=True, text=True, timeout=60)
                self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
                self.assertIn("HTTP 500", proc.stderr)
                self.assertFalse(os.path.exists(out_path))
        finally:
            server.shutdown()
            server.server_close()


class StaleStatsTest(unittest.TestCase):
    """Неудачный пересчёт уводит прежний stats.json в .stale (находка 12)."""

    def _run(self, d, seed):
        os.makedirs(d)
        with open(os.path.join(d, "runs.jsonl"), "w", encoding="utf-8") as fh:
            fh.write(json.dumps({"run_id": "r1", "arm": "improved",
                                 "answer_correct": True}) + "\n")
        with open(os.path.join(d, "summary.json"), "w", encoding="utf-8") as fh:
            json.dump({"config": {"seed": seed, "arms": ["improved"],
                                  "models": ["m1"]},
                       "hashes": {"tasks_sha256": {"c": "a" * 64}},
                       "isolated": True}, fh)

    def test_previous_stats_moved_to_stale(self):
        with tempfile.TemporaryDirectory() as tmp:
            self._run(os.path.join(tmp, "runs", "a"), 1)
            with contextlib.redirect_stdout(io.StringIO()), \
                    contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(S.main(["--dir", tmp]), 0)
            stats_path = os.path.join(tmp, "stats.json")
            self.assertTrue(os.path.exists(stats_path))
            # второй прогон с другими условиями — пересчёт должен упасть
            self._run(os.path.join(tmp, "runs", "b"), 2)
            os.utime(os.path.join(tmp, "runs", "a", "summary.json"), (1000, 1000))
            os.utime(os.path.join(tmp, "runs", "b", "summary.json"), (2000, 2000))
            with contextlib.redirect_stdout(io.StringIO()), \
                    contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(S.main(["--dir", tmp]), 2)
            self.assertFalse(os.path.exists(stats_path))
            self.assertTrue(os.path.exists(stats_path + ".stale"))


if __name__ == "__main__":
    unittest.main()
