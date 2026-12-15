#!/usr/bin/env python3
"""Тесты recorder.StatsTail: числовой порядок сегментов raw-YYYY-MM-DD[.N].jsonl.

Запуск: python3 -m unittest tools/agentbench/test_recorder_phase2.py -v
"""
import json
import pathlib
import shutil
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import recorder  # noqa: E402


class StatsTailSegmentOrderTest(unittest.TestCase):
    def test_segments_read_in_numeric_order(self):
        d = pathlib.Path(tempfile.mkdtemp(prefix="ab-stats-seg-"))
        self.addCleanup(shutil.rmtree, d, True)
        names = ["raw-2026-11-22.jsonl"] + [
            f"raw-2026-11-22.{n}.jsonl" for n in (1, 2, 10, 11)
        ]
        for i, name in enumerate(names):
            row = {"time": "2026-11-22T21:33:04+03:00", "client": "opencode/2.3.2",
                   "server": "gitea", "tool": f"t{i}", "ms": i + 1, "failed": False}
            (d / name).write_text(json.dumps(row) + "\n", encoding="utf-8")
        rows = recorder.StatsTail(d, clients=None).take()
        self.assertEqual([r["tool"] for r in rows], ["t0", "t1", "t2", "t3", "t4"])


if __name__ == "__main__":
    unittest.main()
