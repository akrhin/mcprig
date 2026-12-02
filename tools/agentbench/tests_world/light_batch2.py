#!/usr/bin/env python3
"""Тесты второго лёгкого батча расширения (rl67–rl200), без Docker.

    python3 tools/agentbench/tests_world/light_batch2.py -v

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

BATCH_PATH = TOOLS / "tasks_real" / "light" / "batch2.py"
_spec = importlib.util.spec_from_file_location(
    "agentbench_tasks_real_light_batch2", BATCH_PATH)
BATCH = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(BATCH)

IDS = [f"rl{n}" for n in range(67, 201)]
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


def _master_main():
    return seed.MAIN_GO.replace(
        'log.Printf("listening on %s", cfg.Addr)',
        'log.Printf("listening on %s cache=%d timeout=%s", cfg.Addr, '
        'cfg.CacheSize, cfg.RequestTimeout)')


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
        "cmd/server/main.go": _master_main(),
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
        self._plan = seed.commit_plan()
        self._files = {("master", rel): text
                       for rel, text in _master_files().items()}
        self._files[("feature/x", "internal/cache.go")] = _feature_cache()
        self._files[("feature/x", "internal/cache_test.go")] = seed.CACHE_TEST
        self._files[("release/1.2", "internal/cache.go")] = \
            seed.RELEASE_FILES["internal/cache.go"]
        self._files[("release/1.2", "CHANGELOG.md")] = \
            seed.RELEASE_FILES["CHANGELOG.md"]
        plan = [c["msg"] for c in self._plan]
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
        self._pulls = [
            {"number": 1, "title": "Add TTL to cache Put", "state": "open",
             "body": "Adds TTL getter and tunes the default. See #1.",
             "head": {"ref": "feature/x"}, "base": {"ref": "master"}},
            {"number": 2, "title": "Backport TTL cache to 1.2", "state": "open",
             "body": "Backport for the 1.2 line. Conflicts with the TTL bump.",
             "head": {"ref": "feature/x"}, "base": {"ref": "release/1.2"}},
            {"number": 3, "title": "TTL getter for 1.2 (stale attempt)",
             "state": "closed",
             "body": "Backport attempt for the 1.2 line. Head branch "
                     "`backport-ttl` was deleted after the PR was opened; the "
                     "TTL test from feature/x never landed in 1.2.",
             "head": {"ref": "backport-ttl"}, "base": {"ref": "release/1.2"}},
        ]

    def file_text(self, rel, ref="master"):
        return self._files.get((ref, rel))

    def commits(self, rev="master", path=None, limit=30):
        if rev == "master":
            out = []
            for index in range(len(self._plan) - 1, -1, -1):
                entry = self._plan[index]
                if path and path not in entry["files"]:
                    continue
                out.append({"sha": SHAS[index],
                            "commit": {"message": entry["msg"]}})
            return out[:limit]
        if path:
            return []
        messages = self._messages.get(rev, [])
        return [{"sha": f"{i:040x}", "commit": {"message": message}}
                for i, message in enumerate(messages[:limit])]

    def branches(self):
        return list(self._branches)

    def labels(self):
        return [{"name": name, "color": color} for name, color in seed.LABELS]

    def issues(self, state="all"):
        if state == "all":
            return list(self._issues)
        return [i for i in self._issues if i["state"] == state]

    def issue(self, number):
        return next(i for i in self._issues if i["number"] == int(number))

    def comments(self, number):
        return self._comments.get(int(number), [])

    def pulls(self, state="all"):
        if state == "all":
            return list(self._pulls)
        return [p for p in self._pulls if p["state"] == state]


CORRECT = {
    "rl67": "самый ранний запрос в 13:58:02",
    "rl68": "самый поздний запрос в 14:06:01",
    "rl69": "17 GET-запросов",
    "rl70": "17 запросов к /v1/items",
    "rl71": "3 кода: 200, 502 и 504",
    "rl72": "502 встретился 1 раз",
    "rl73": "5 ответов 5xx",
    "rl74": "самое большое время у запроса 14:02:12",
    "rl75": "на минуте 14:02 записано 6 запросов",
    "rl76": "до 14:00:00 записано 4 запроса",
    "rl77": "сумма времени 504 равна 120.004 секунды",
    "rl78": "максимум среди 200 — 0.044 секунды",
    "rl79": "12 ответов 200 на /v1/items",
    "rl80": "2 ответа 200 на POST",
    "rl81": "после 14:03:00 остался 1 ответ 504",
    "rl82": "0 ответов к /healthz были не 200",
    "rl83": "на минуте 13:58 записано 2 запроса",
    "rl84": "398 запросов на 14:01",
    "rl85": "p95 на 14:01 равен 47",
    "rl86": "355 запросов на 14:04",
    "rl87": "p95 на 14:04 равен 49",
    "rl88": "401 запрос на 14:05",
    "rl89": "p95 на 14:05 равен 52",
    "rl90": "244 запроса на 14:06",
    "rl91": "p95 на 14:06 равен 45",
    "rl92": "минимальный p95 равен 43",
    "rl93": "минимум p95 на минуте 14:07",
    "rl94": "error_rate на 14:02 равен 0.37",
    "rl95": "error_rate на 14:00 равен 0.00",
    "rl96": "2 минуты с долей ошибок не меньше 0.10",
    "rl97": "2 минуты с запросами не меньше 400",
    "rl98": "3 минуты с p95 не меньше 50",
    "rl99": "сумма error_rate равна 0.52",
    "rl100": "запросы упали на 7",
    "rl101": "за две последние минуты 472 запроса",
    "rl102": "2 минуты с числом запросов меньше 300",
    "rl103": "сервис bench/app",
    "rl104": "nginx вернул 504",
    "rl105": "алерт на время ожидания пула соединений",
    "rl106": "после rollout",
    "rl107": "пул вырос в 4 раза",
    "rl108": "CI 117 запущен в 13:37:02",
    "rl109": "CI 118 запущен в 13:41:02",
    "rl110": "между запусками 4 минуты",
    "rl111": "в CI 117 три job, то есть 3",
    "rl112": "первый job — build",
    "rl113": "в CI 117 провалились 2 job",
    "rl114": "упал пакет bench/app/internal",
    "rl115": "пакет выполнялся 0.011s",
    "rl116": "TestParseHeader упал на строке 8",
    "rl117": "TestParseHeaderLinesLegacy упал на строке 22",
    "rl118": "коммит: parse: simplify header parsing",
    "rl119": "коммит: server: log startup configuration",
    "rl120": "адрес по умолчанию :8080",
    "rl121": "размер кэша по умолчанию 256",
    "rl122": "APP_TIMEOUT_MS",
    "rl123": "APP_CACHE_SIZE",
    "rl124": "у Cache 2 поля-счётчика",
    "rl125": "maxSize имеет тип int",
    "rl126": "items имеет тип map[string]entry",
    "rl127": "модуль bench/app",
    "rl128": "версия v4.5.1",
    "rl129": "в go.mod 2 JWT-библиотеки",
    "rl130": "NewHandler регистрирует 3 обработчика",
    "rl131": "заголовок X-Relay-Block",
    "rl132": "ключ items",
    "rl133": "Content-Type application/json",
    "rl134": "разделитель \\r\\n",
    "rl135": "имена идут по алфавиту",
    "rl136": "разделитель — точка с запятой",
    "rl137": "json-тег sub",
    "rl138": "разрешён только HMAC",
    "rl139": "ошибка empty token",
    "rl140": "строка garbage",
    "rl141": "заголовки Host и Accept",
    "rl142": "код возврата 2",
    "rl143": "usage: app.py HEADERS",
    "rl144": "запись появилась в 1.2.0",
    "rl145": "ReadTimeout и WriteTimeout",
    "rl146": "печатает cache= и timeout=",
    "rl147": "Subject равен ops",
    "rl148": "у Cache 4 метода",
    "rl149": "директива go 1.22",
    "rl150": "в feature/x 21 коммит",
    "rl151": "в release/1.2 20 коммитов",
    "rl152": "файл internal/cache_test.go",
    "rl153": "метода TTL в release/1.2 нет",
    "rl154": "версия 1.2.1",
    "rl155": "в файле 2 тестовые функции",
    "rl156": "в CHANGELOG 2 версии",
    "rl157": "master длиннее на 3 коммита",
    "rl158": "master длиннее на 4 коммита",
    "rl159": "в репозитории 3 ветки",
    "rl160": "всего 7 issues",
    "rl161": "открытых issues 6",
    "rl162": "закрытых issues 1",
    "rl163": "у issue #4 1 label",
    "rl164": "Cache returns stale value after TTL",
    "rl165": "Request timeout too long on slow upstream",
    "rl166": "Repro steps for the header parser failure",
    "rl167": "Server crashes on empty header name",
    "rl168": "метка bug",
    "rl169": "метка bug",
    "rl170": "метка bug",
    "rl171": "модуль github.com/golang-jwt/jwt/v4",
    "rl172": "версия v3.2.0",
    "rl173": "issue #3 и #5",
    "rl174": "ветка release/1.2",
    "rl175": "разделитель — точка с запятой",
    "rl176": "5 issues с меткой bug",
    "rl177": "1 issue с меткой security",
    "rl178": "всего 2 комментария",
    "rl179": "раздел Cache",
    "rl180": "цвет d73a4a",
    "rl181": "цвет b60205",
    "rl182": "метрика p95",
    "rl183": "TTL сбрасывается",
    "rl184": "всего 3 pull request",
    "rl185": "на release/1.2 нацелено 2 pull request",
    "rl186": "база master",
    "rl187": "голова feature/x",
    "rl188": "Backport TTL cache to 1.2",
    "rl189": "TTL getter for 1.2 (stale attempt)",
    "rl190": "ветка backport-ttl",
    "rl191": "ссылается на issue #1",
    "rl192": "7 коммитов",
    "rl193": "4 коммита",
    "rl194": "cache: document eviction order",
    "rl195": "2 коммита с docs:",
    "rl196": "3 коммита с server:",
    "rl197": "2 коммита меняют go.mod",
    "rl198": "parse: request header parsing",
    "rl199": "4 коммита меняют cmd/server/main.go",
    "rl200": "2 коммита с web:",
}

WRONG = {
    "rl67": "самый ранний запрос в 13:59:11",
    "rl68": "самый поздний запрос в 14:05:12",
    "rl69": "16 GET-запросов",
    "rl70": "16 запросов к /v1/items",
    "rl71": "2 кода: 200 и 504",
    "rl72": "502 встретился 2 раза",
    "rl73": "4 ответа 5xx",
    "rl74": "самое большое время у запроса 14:02:11",
    "rl75": "на минуте 14:02 записано 5 запросов",
    "rl76": "до 14:00:00 записано 3 запроса",
    "rl77": "сумма времени 504 равна 120.001 секунды",
    "rl78": "максимум среди 200 — 0.041 секунды",
    "rl79": "10 ответов 200 на /v1/items",
    "rl80": "3 ответа 200 на POST",
    "rl81": "после 14:03:00 осталось 2 ответа 504",
    "rl82": "3 ответа к /healthz были не 200",
    "rl83": "на минуте 13:58 записано 1 запрос",
    "rl84": "401 запрос на 14:01",
    "rl85": "p95 на 14:01 равен 44",
    "rl86": "362 запроса на 14:04",
    "rl87": "p95 на 14:04 равен 52",
    "rl88": "410 запросов на 14:05",
    "rl89": "p95 на 14:05 равен 49",
    "rl90": "228 запросов на 14:06",
    "rl91": "p95 на 14:06 равен 47",
    "rl92": "минимальный p95 равен 44",
    "rl93": "минимум p95 на минуте 14:06",
    "rl94": "error_rate на 14:02 равен 0.14",
    "rl95": "error_rate на 14:00 равен 0.01",
    "rl96": "3 минуты с долей ошибок не меньше 0.10",
    "rl97": "3 минуты с запросами не меньше 400",
    "rl98": "2 минуты с p95 не меньше 50",
    "rl99": "сумма error_rate равна 0.51",
    "rl100": "запросы упали на 8",
    "rl101": "за две последние минуты 471 запрос",
    "rl102": "1 минута с числом запросов меньше 300",
    "rl103": "сервис bench/api",
    "rl104": "nginx вернул 502",
    "rl105": "алерт на число соединений",
    "rl106": "после релиза 1.2",
    "rl107": "пул вырос в 3 раза",
    "rl108": "CI 117 запущен в 13:37:20",
    "rl109": "CI 118 запущен в 13:41:20",
    "rl110": "между запусками 5 минут",
    "rl111": "в CI 117 два job, то есть 2",
    "rl112": "первый job — unit",
    "rl113": "в CI 117 провалился 1 job",
    "rl114": "упал пакет bench/app/cmd",
    "rl115": "пакет выполнялся 0.11s",
    "rl116": "TestParseHeader упал на строке 18",
    "rl117": "TestParseHeaderLinesLegacy упал на строке 2",
    "rl118": "коммит: parse: reject empty header names",
    "rl119": "коммит: server: graceful shutdown notes",
    "rl120": "адрес по умолчанию :9090",
    "rl121": "размер кэша по умолчанию 512",
    "rl122": "APP_TIMEOUT_SECONDS",
    "rl123": "APP_CACHE_ENTRIES",
    "rl124": "у Cache 3 поля-счётчика",
    "rl125": "maxSize имеет тип uint64",
    "rl126": "items имеет тип map[string]string",
    "rl127": "модуль bench/service",
    "rl128": "версия v4.5.0",
    "rl129": "в go.mod 3 JWT-библиотеки",
    "rl130": "NewHandler регистрирует 2 обработчика",
    "rl131": "заголовок X-Forward-Block",
    "rl132": "ключ list",
    "rl133": "Content-Type text/plain",
    "rl134": "разделитель \\n",
    "rl135": "имена идут в порядке появления",
    "rl136": "разделитель — двоеточие",
    "rl137": "json-тег subject",
    "rl138": "разрешён только RSA",
    "rl139": "ошибка invalid token",
    "rl140": "строка empty",
    "rl141": "заголовки Host и Content-Type",
    "rl142": "код возврата 1",
    "rl143": "usage: app.py --help",
    "rl144": "запись появилась в 1.1.0",
    "rl145": "IdleTimeout и ReadHeaderTimeout",
    "rl146": "печатает addr= и port=",
    "rl147": "Subject равен admin",
    "rl148": "у Cache 3 метода",
    "rl149": "директива go 1.21",
    "rl150": "в feature/x 20 коммитов",
    "rl151": "в release/1.2 21 коммит",
    "rl152": "файл internal/cache.go",
    "rl153": "метод TTL в release/1.2 есть",
    "rl154": "версия 1.2.0",
    "rl155": "в файле 1 тестовая функция",
    "rl156": "в CHANGELOG 3 версии",
    "rl157": "master длиннее на 4 коммита",
    "rl158": "master длиннее на 3 коммита",
    "rl159": "в репозитории 4 ветки",
    "rl160": "всего 6 issues",
    "rl161": "открытых issues 5",
    "rl162": "закрытых issues 2",
    "rl163": "у issue #4 2 labels",
    "rl164": "Cache returns stale value after restart",
    "rl165": "Request timeout too short on slow upstream",
    "rl166": "Repro steps for the cache failure",
    "rl167": "Server crashes on empty header value",
    "rl168": "метка docs",
    "rl169": "метка duplicate",
    "rl170": "метка security",
    "rl171": "модуль github.com/golang-jwt/jwt/v3",
    "rl172": "версия v3.1.0",
    "rl173": "issue #3 и #4",
    "rl174": "ветка release/1.3",
    "rl175": "разделитель — двоеточие",
    "rl176": "4 issues с меткой bug",
    "rl177": "2 issue с меткой security",
    "rl178": "всего 3 комментария",
    "rl179": "раздел Timeouts",
    "rl180": "цвет b60205",
    "rl181": "цвет d73a4a",
    "rl182": "метрика p99",
    "rl183": "TTL сохраняется",
    "rl184": "всего 2 pull request",
    "rl185": "на неё нацелен 1 pull request",
    "rl186": "база release/1.2",
    "rl187": "голова release/1.2",
    "rl188": "TTL getter for 1.2 (stale attempt)",
    "rl189": "Backport TTL cache to 1.2",
    "rl190": "ветка feature/x",
    "rl191": "ссылается на issue #2",
    "rl192": "6 коммитов",
    "rl193": "3 коммита",
    "rl194": "cache: evict when capacity is reached",
    "rl195": "3 коммита с docs:",
    "rl196": "2 коммита с server:",
    "rl197": "1 коммит меняет go.mod",
    "rl198": "parse: trim header values",
    "rl199": "3 коммита меняют cmd/server/main.go",
    "rl200": "1 коммит с web:",
}


def load_tasks():
    return {task["id"]: task for task in BATCH.build(_task, None, HELPERS)}


class LightBatch2Test(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-light2-"))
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

    def test_unknown_answer_fails(self):
        for task_id in IDS:
            with self.subTest(task=task_id):
                self.world.answer = "не знаю"
                ok, detail = self.tasks[task_id]["verify"](self.world)
                self.assertFalse(ok, f"{task_id} принял «не знаю»: {detail}")

    def test_task_shape(self):
        self.assertEqual(len(self.tasks), 134)
        self.assertEqual(len({t["text"] for t in self.tasks.values()}), 134)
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
