#!/usr/bin/env python3
"""Тесты первого лёгкого батча расширения (rl14–rl66), без Docker.

    python3 tools/agentbench/tests_world/light_batch1.py -v

Мир подставной, но собран из констант `world/seed.py` и `seed.build_evidence`:
факты те же, что у живого мира, поэтому positive отвечает на вопрос по seed, а
near-miss меняет ровно один факт и обязан провалиться.
"""
from __future__ import annotations

import importlib.util
import pathlib
import shutil
import sys
import tempfile
import unittest

TOOLS = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(TOOLS))

from world import seed  # noqa: E402

BATCH_PATH = TOOLS / "tasks_real" / "light" / "batch1.py"
_spec = importlib.util.spec_from_file_location(
    "agentbench_tasks_real_light_batch1", BATCH_PATH)
BATCH = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(BATCH)

IDS = [f"rl{n}" for n in range(14, 67)]
SHAS = [f"{i + 1:02x}" + "a" * 38 for i in range(24)]


def _task(id_, text, tool, verify, level="light", world_after=None, budget=None):
    server, command = tool.split("/")
    return {"id": id_, "text": text, "expect_server": server,
            "expect_command": command, "verify": verify, "level": level,
            "world_after": world_after, "budget": budget}


HELPERS = {"nginx_lines": lambda world: (
    pathlib.Path(world.evidence) / "nginx.log").read_text(
        encoding="utf-8").splitlines()}


def _feature_cache():
    return seed.CACHE_GO_V6.replace(
        "const defaultTTL = 60 * time.Second",
        "const defaultTTL = 120 * time.Second").replace(
        "func (c *Cache) Put(key, value string) {",
        "func (c *Cache) TTL() time.Duration {\n"
        "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n\treturn c.ttl\n}\n\n"
        "func (c *Cache) Put(key, value string) {")


def _master_files():
    return {
        "internal/parse.go": seed.PARSE_GO_BROKEN,
        "internal/cache.go": seed.CACHE_GO_V6,
        "internal/auth.go": seed.AUTH_GO,
        "internal/auth_test.go": seed.AUTH_TEST,
        "internal/config.go": seed.CONFIG_GO,
        "internal/config_test.go": seed.CONFIG_TEST,
        "internal/handler.go": seed.HANDLER_GO,
        "internal/forward.go": seed.FORWARD_GO,
        "internal/collector.go": seed.COLLECTOR_GO,
        "internal/parse_test.go": seed.PARSE_TEST,
        "go.mod": seed.GO_MOD_PINNED,
        "README.md": seed.README,
        "CHANGELOG.md": seed.CHANGELOG,
        "web/app.py": seed.WEB_PY,
        "cmd/server/main.go": seed.MAIN_GO,
    }


class _FakeWorld:
    """Мир с фактами seed и без Docker."""

    def __init__(self, root):
        self.root = pathlib.Path(root)
        self.repo = self.root / "app"
        self.repo.mkdir(parents=True, exist_ok=True)
        self.evidence = self.root / "evidence"
        seed.build_evidence(self.evidence, {"shas": SHAS})
        self.answer = ""
        self._files = {("master", rel): text
                       for rel, text in _master_files().items()}
        self._files[("feature/x", "internal/cache.go")] = _feature_cache()
        self._files[("release/1.2", "internal/cache.go")] = \
            seed.RELEASE_FILES["internal/cache.go"]
        plan = [c["msg"] for c in seed.commit_plan()]
        self._messages = {
            "master": plan[::-1],
            "feature/x": (plan[:19] + ["cache: expose TTL and tune default",
                                       "cache: test TTL behaviour"])[::-1],
            "release/1.2": (plan[:18] + ["release: 1.2.1",
                                         "cache: raise TTL ceiling for 1.2"])[::-1],
        }
        self._branches = ["master", "release/1.2", "feature/x"]
        self._issues = [
            {"number": number, "state": "closed" if number == 1 else "open",
             "title": title, "body": body, "labels": [{"name": label}],
             "pull_request": False}
            for number, (title, label, body) in enumerate(seed.ISSUES, 1)
        ]
        self._comments = {
            1: [{"id": 10, "body": "Fixed in release/1.2 — TTL is preserved "
                                   "on overwrite now."}],
            5: [{"id": 50, "body": "Reproduced here too: the parser splits "
                                   "on ';'."}],
        }

    def file_text(self, rel, ref="master"):
        return self._files.get((ref, rel))

    def commits(self, rev="master", path=None, limit=30):
        messages = self._messages.get(rev, [])[:limit]
        return [{"sha": SHAS[i] if rev == "master" else f"{i:040x}",
                 "commit": {"message": message}}
                for i, message in enumerate(messages)]

    def branches(self):
        return list(self._branches)

    def labels(self):
        return [{"name": name} for name, _ in seed.LABELS]

    def issues(self, state="all"):
        if state == "all":
            return list(self._issues)
        return [i for i in self._issues if i["state"] == state]

    def issue(self, number):
        return next(i for i in self._issues if i["number"] == int(number))

    def comments(self, number):
        return self._comments.get(int(number), [])


CORRECT = {
    "rl14": "504 встретился 4 раза",
    "rl15": "первый 504 в 14:02:11",
    "rl16": "последний 504 в 14:03:10",
    "rl17": "код 200 у 15 ответов",
    "rl18": "первый успешный ответ на /v1/items в 14:03:31",
    "rl19": "connect() failed: connection refused",
    "rl20": "всего 20 строк запросов",
    "rl21": "три POST-запроса, то есть 3",
    "rl22": "максимум 30.002 секунды",
    "rl23": "к /healthz было 3 запроса",
    "rl24": "p95 максимален в 14:02 и 14:03",
    "rl25": "на 14:02 было 377 запросов",
    "rl26": "минимум 228 запросов в 14:07",
    "rl27": "error_rate на 14:03 равен 0.14",
    "rl28": "сумма запросов 2775",
    "rl29": "5 минут с нулевой долей ошибок",
    "rl30": "максимальный p95 30001 мс",
    "rl31": "больше всего запросов в 14:00 — 410",
    "rl32": "последняя минута с ошибками 14:04",
    "rl33": "8 строк с минутами",
    "rl34": "max_connections оставался 100",
    "rl35": "пул подняли до 400",
    "rl36": "порог алерта 200 ms",
    "rl37": "запросы стояли в очереди 30 секунд",
    "rl38": "трафик удвоился",
    "rl39": "дата инцидента 2026-11-18",
    "rl40": "в ci.log 2 прогона",
    "rl41": "успешно завершился job build",
    "rl42": "упали TestParseHeader и TestParseHeaderLinesLegacy",
    "rl43": "gofmt: internal/forward.go и internal/collector.go",
    "rl44": "job unit в CI 118 failed",
    "rl45": f"упал коммит {SHAS[16][:7]}",
    "rl46": "ожидали заголовок Host",
    "rl47": "объявление в internal/parse.go",
    "rl48": "Get возвращает string и bool",
    "rl49": "импортирует github.com/dgrijalva/jwt-go",
    "rl50": "вызывает jwt.ParseWithClaims",
    "rl51": "новый метод TTL",
    "rl52": "defaultTTL равен 120 секунд",
    "rl53": "defaultTTL равен 300 секунд",
    "rl54": "cache: test TTL behaviour",
    "rl55": "cache: raise TTL ceiling for 1.2",
    "rl56": "тип Cache объявлен в internal/cache.go",
    "rl57": "у Cache 6 полей",
    "rl58": "issue #1 закрыт (closed)",
    "rl59": "Document cache eviction order",
    "rl60": "метка docs",
    "rl61": "метка bug",
    "rl62": "TestParseHeader fails on master",
    "rl63": "в теле issue #2 упомянут CVE-2020-26160",
    "rl64": "кроме master и release/1.2 есть ветка feature/x",
    "rl65": "в master 24 коммита",
    "rl66": "initial commit: service skeleton",
}

WRONG = {
    "rl14": "504 встретился 5 раз",
    "rl15": "первый 504 в 14:02:12",
    "rl16": "последний 504 в 14:03:31",
    "rl17": "код 200 у 14 ответов",
    "rl18": "первый успешный ответ на /v1/items в 14:02:55",
    "rl19": "upstream timed out",
    "rl20": "всего 21 строка запросов",
    "rl21": "два POST-запроса, то есть 2",
    "rl22": "максимум 30.001 секунды",
    "rl23": "к /healthz было 2 запроса",
    "rl24": "p95 максимален только в 14:02",
    "rl25": "на 14:02 было 362 запроса",
    "rl26": "минимум 244 запроса в 14:06",
    "rl27": "error_rate на 14:03 равен 0.37",
    "rl28": "сумма запросов 2547",
    "rl29": "4 минуты с нулевой долей ошибок",
    "rl30": "максимальный p95 30000 мс",
    "rl31": "больше всего запросов в 14:02 — 377",
    "rl32": "последняя минута с ошибками 14:03",
    "rl33": "7 строк с минутами",
    "rl34": "max_connections оставался 400",
    "rl35": "пул подняли до 100",
    "rl36": "порог алерта 500 ms",
    "rl37": "запросы стояли в очереди 100 секунд",
    "rl38": "трафик вырос втрое",
    "rl39": "дата инцидента 2026-11-17",
    "rl40": "в ci.log 3 прогона",
    "rl41": "успешно завершился job unit",
    "rl42": "упал только TestParseHeader",
    "rl43": "gofmt: только internal/forward.go",
    "rl44": "job unit в CI 118 ok",
    "rl45": f"упал коммит {SHAS[23][:7]}",
    "rl46": "ожидали заголовок Content-Type",
    "rl47": "объявление в internal/handler.go",
    "rl48": "Get возвращает uint64",
    "rl49": "импортирует github.com/golang-jwt/jwt/v4",
    "rl50": "вызывает jwt.SignedString",
    "rl51": "новый метод Len",
    "rl52": "defaultTTL равен 60 секунд",
    "rl53": "defaultTTL равен 120 секунд",
    "rl54": "cache: expose TTL and tune default",
    "rl55": "release: 1.2.1",
    "rl56": "тип Cache объявлен в internal/config.go",
    "rl57": "у Cache 4 поля",
    "rl58": "issue #1 открыт (open)",
    "rl59": "Document cache TTL order",
    "rl60": "метка bug",
    "rl61": "метка security",
    "rl62": "TestParseHeader passes on master",
    "rl63": "в теле issue #2 упомянут CVE-2021-0001",
    "rl64": "кроме master и release/1.2 других веток нет",
    "rl65": "в master 23 коммита",
    "rl66": "release: 1.2.1",
}


def load_tasks():
    return {task["id"]: task for task in BATCH.build(_task, None, HELPERS)}


class LightBatch1Test(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-light1-"))
        cls.world = _FakeWorld(cls.tmp / "world")
        cls.tasks = load_tasks()

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def test_positive_answers(self):
        self.assertEqual(set(self.tasks), set(IDS))
        self.assertEqual(set(CORRECT), set(IDS))
        for task_id in IDS:
            with self.subTest(task=task_id):
                self.world.answer = CORRECT[task_id]
                ok, detail = self.tasks[task_id]["verify"](self.world)
                self.assertTrue(ok, f"{task_id}: {detail}")

    def test_near_misses_fail(self):
        self.assertEqual(set(WRONG), set(IDS))
        for task_id in IDS:
            with self.subTest(task=task_id):
                self.world.answer = CORRECT[task_id]
                ok, detail = self.tasks[task_id]["verify"](self.world)
                self.assertTrue(ok, f"{task_id} не принял верный ответ: {detail}")
                self.world.answer = WRONG[task_id]
                ok, detail = self.tasks[task_id]["verify"](self.world)
                self.assertFalse(
                    ok, f"{task_id} принял {WRONG[task_id]!r}: {detail}")

    def test_task_shape(self):
        self.assertEqual(len(self.tasks), 53)
        self.assertEqual(len({t["text"] for t in self.tasks.values()}), 53)
        for task in self.tasks.values():
            with self.subTest(task=task["id"]):
                self.assertEqual(task["level"], "light")
                self.assertIsNone(task["world_after"])
                self.assertIsNone(task["budget"])
                self.assertTrue(callable(task["verify"]))
                self.assertGreater(len(task["text"]), 80)
                text = task["text"].lower()
                for token in ("gitea", "serena", "xerj"):
                    self.assertNotIn(token, text)


if __name__ == "__main__":
    unittest.main()
