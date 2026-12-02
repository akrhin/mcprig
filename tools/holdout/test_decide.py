#!/usr/bin/env python3
"""Тесты артефакта decide.py: подпись входов, повторы, ошибки, --force.

Запуск: python3 -m unittest tools.holdout.test_decide -v
Сеть не нужна: `ask` подменяется.
"""
import hashlib
import io
import json
import pathlib
import sys
import tempfile
import unittest
import urllib.error
from contextlib import redirect_stdout
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import decide  # noqa: E402


def sha_of(path):
    return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()


def answer(choice):
    return {"model": "decider-20261112",
            "answers": {"pick": {"type": "choice", "choice": choice,
                                 "probabilities": {choice: 1.0}, "confidence": 0.9}},
            "usage": {"input_tokens": 10, "output_tokens": 1, "cost": 0}}


class DecideTest(unittest.TestCase):
    def _run(self, vectors, ask_return=None, ask_side_effect=None, ask_factory=None,
             repeats=1, out_exists=False):
        tmp = pathlib.Path(tempfile.mkdtemp())
        vec_path = tmp / "vectors.json"
        vec_path.write_text(json.dumps(vectors))
        desc_path = tmp / "desc.json"
        desc_path.write_text(json.dumps([
            {"server": "s", "command": "a", "description": "a tool"},
            {"server": "s", "command": "b", "description": "b tool"},
        ]))
        out = tmp / "out.json"
        if out_exists:
            out.write_text("{}")
        argv = ["decide.py", "--vectors", str(vec_path), "--out", str(out),
                "--descriptions", str(desc_path), "--repeats", str(repeats)]
        if out_exists:
            argv.append("--force")
        kw = {"return_value": ask_return or answer("c00")}
        if ask_side_effect is not None:
            kw = {"side_effect": ask_side_effect}
        if ask_factory is not None:
            kw = {"side_effect": ask_factory(out)}
        with mock.patch.object(decide, "api_key", return_value="k"), \
                mock.patch.object(decide, "ask", **kw), \
                mock.patch.object(sys, "argv", argv), \
                redirect_stdout(io.StringIO()):
            decide.main()
        return json.loads(out.read_text()), vec_path, tmp / "desc.json"

    VECTORS = {
        "tools": [["s", "a", [1.0, 0.0]], ["s", "b", [0.0, 1.0]]],
        "queries": [["want a", "s/a", "en", [1.0, 0.0]],
                    ["want a", "s/a", "ru", [1.0, 0.0]]],
    }

    def test_file_sha256_is_the_file_bytes(self):
        with tempfile.TemporaryDirectory() as d:
            p = pathlib.Path(d) / "x.bin"
            p.write_bytes(b"abc")
            self.assertEqual(decide.file_sha256(p),
                             "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")

    def test_old_vectors_keep_inputs_absent_and_sign_the_file(self):
        """Старые вектора не несут хеша входов: он остаётся None, но файл подписан."""
        meta, vec_path, desc_path = self._run(dict(self.VECTORS))
        self.assertIsNone(meta["inputs_sha256"])
        self.assertTrue(meta["inputs_sha256_absent"])
        self.assertEqual(meta["vectors_sha256"], sha_of(vec_path))
        self.assertEqual(meta["catalog_sha256"], sha_of(desc_path))
        self.assertEqual(meta["model_returned"], ["decider-20261112"])
        self.assertEqual(meta["usage"]["input_tokens"], 20)
        self.assertEqual(meta["errors"], 0)

    def test_embedded_inputs_sha_is_kept(self):
        meta, _, _ = self._run(dict(self.VECTORS, inputs_sha256="f" * 64))
        self.assertEqual(meta["inputs_sha256"], "f" * 64)
        self.assertFalse(meta["inputs_sha256_absent"])

    def test_repeats_record_agreement(self):
        """Первый повтор c00, второй c01: agreement 0.5, запрос попадает в нестабильные."""
        meta, _, _ = self._run(self.VECTORS,
                               ask_side_effect=[answer("c00"), answer("c01"),
                                                answer("c00"), answer("c01")],
                               repeats=2)
        row = meta["rows"][0]
        self.assertEqual(len(row["choices"]), 2)
        self.assertEqual(row["choice"], "s/a")
        self.assertEqual(row["agreement"], 0.5)
        self.assertEqual(meta["unstable"], 2)
        self.assertEqual(meta["stable"], 0)
        self.assertEqual(meta["hit1_choice"], 2)

    def test_http_error_is_a_counted_request_not_a_crash(self):
        err = urllib.error.HTTPError("u", 400, "Bad Request", {}, None)
        meta, _, _ = self._run(self.VECTORS, ask_side_effect=[err, answer("c00")], repeats=1)
        self.assertEqual(meta["errors"], 1)
        self.assertEqual(meta["rows"][0]["errors"], 1)
        self.assertNotIn("choice", meta["rows"][0])

    def test_bad_choice_is_an_error_and_the_run_continues(self):
        """`c99` вне top-2 — строка error, вторая задача всё равно считается; и файл
        существует уже после первого запроса."""
        seen = []

        def factory(out):
            def ask(*_):
                seen.append(json.loads(out.read_text()) if out.exists() else None)
                if len(seen) == 1:
                    return {"model": "m", "answers": {"pick": {
                        "type": "choice", "choice": "c99",
                        "probabilities": {"c99": 1.0}}},
                        "usage": {"input_tokens": 3}}
                return answer("c00")
            return ask

        meta, _, _ = self._run(self.VECTORS, ask_factory=factory)
        self.assertIsNone(seen[0])                      # до первого запроса файла нет
        self.assertEqual(len(seen[1]["rows"]), 1)       # снимок после первого запроса
        self.assertIsNone(seen[1]["finished_at"])
        self.assertEqual(meta["errors"], 1)
        self.assertNotIn("choice", meta["rows"][0])
        self.assertIn("bad answer", meta["rows"][0]["choices"][0]["error"])
        self.assertEqual(meta["rows"][1]["choice"], "s/a")
        self.assertIsNotNone(meta["finished_at"])
        self.assertEqual(meta["usage"]["input_tokens"], 3 + 10)

    def test_repeats_zero_is_rejected(self):
        tmp = pathlib.Path(tempfile.mkdtemp())
        with mock.patch.object(sys, "argv", ["decide.py", "--vectors", str(tmp / "v.json"),
                                             "--out", str(tmp / "out.json"),
                                             "--repeats", "0"]), \
                redirect_stdout(io.StringIO()):
            with self.assertRaises(SystemExit) as cm:
                decide.main()
        self.assertEqual(cm.exception.code, 2)
        self.assertFalse((tmp / "out.json").exists())

    def test_network_error_is_retried(self):
        """URLError — повтор как 5xx: число ретраев и пауза видны в stats."""
        resp = io.BytesIO(json.dumps(answer("c00")).encode())
        stats = {"retries": 0, "retry_sleep_s": 0}
        with mock.patch.object(decide.urllib.request, "urlopen",
                               side_effect=[urllib.error.URLError("net down"), resp]), \
                mock.patch.object(decide.time, "sleep") as slept:
            got = decide.ask("k", {}, stats)
        self.assertEqual(got["model"], "decider-20261112")
        self.assertEqual(stats["retries"], 1)
        self.assertEqual(stats["retry_sleep_s"], 5)
        slept.assert_called_once_with(5)

    def test_client_error_is_not_retried(self):
        stats = {"retries": 0, "retry_sleep_s": 0}
        with mock.patch.object(decide.urllib.request, "urlopen",
                               side_effect=urllib.error.HTTPError("u", 400, "Bad", {}, None)) as u, \
                mock.patch.object(decide.time, "sleep"):
            with self.assertRaises(urllib.error.HTTPError):
                decide.ask("k", {}, stats)
        self.assertEqual(u.call_count, 1)
        self.assertEqual(stats["retries"], 0)

    def test_existing_out_needs_force(self):
        tmp = pathlib.Path(tempfile.mkdtemp())
        out = tmp / "out.json"
        out.write_text("{}")
        with mock.patch.object(sys, "argv", ["decide.py", "--vectors", str(tmp / "v.json"),
                                             "--out", str(out)]), \
                redirect_stdout(io.StringIO()):
            with self.assertRaises(SystemExit) as cm:
                decide.main()
        self.assertEqual(cm.exception.code, 2)
        self.assertEqual(out.read_text(), "{}")


if __name__ == "__main__":
    unittest.main()
