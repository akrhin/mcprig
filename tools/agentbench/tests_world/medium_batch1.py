#!/usr/bin/env python3
"""Тесты средней волны 1 (rm35–rm87): positive и near-miss без Docker.

Мир — `test_world._positive_world` (он же у пилота), поверх него кладётся
«правильная работа» этой волны: 20 веток с файлами и PR, комментарии, метки,
вехи, новые issues, правки тел seeded PR. Проверки задач читают этот мир так
же, как настоящий: `verify` берёт факты из Gitea/git/evidence, а не из ответа.

    python3 tools/agentbench/tests_world/medium_batch1.py
    python3 -m unittest tools/agentbench/tests_world/medium_batch1.py -v
"""
from __future__ import annotations

import importlib.util
import pathlib
import sys
import tempfile
import unittest

TOOLS = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(TOOLS))

import tasks_real  # noqa: E402
import test_world  # noqa: E402
import world_verify as wv  # noqa: E402

BATCH = TOOLS / "tasks_real" / "medium" / "batch1.py"
SEED = test_world.seed

# «правильная работа» волны: id задачи → факты в мире
IDS = [f"rm{n}" for n in range(35, 88)]


def _load_batch():
    spec = importlib.util.spec_from_file_location(
        "agentbench_tasks_real_medium_batch1_test", BATCH)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    helpers = {"parser_culprit": tasks_real._parser_culprit,
               "nginx_lines": tasks_real._nginx_lines}
    return module, {t["id"]: t for t in
                    module.build(tasks_real._task, tasks_real._all, helpers)}


BATCH_MOD, TASKS = _load_batch()


def verify(task_id):
    fn = tasks_real.verify_by_id(task_id)
    return fn or TASKS[task_id]["verify"]


# ─── подставной мир: базовый + работа волны ─────────────────────────────────

def _batch_git(self, *args, **kwargs):
    if args and args[0] == "rev-list":
        return "6\n"
    if args[:3] == ("log", "-1", "--format=%s") and len(args) >= 4:
        subject = {"deadbee": "parse: simplify header parsing"}
        return subject.get(args[3], "")
    return test_world._PositiveWorld.git(self, *args, **kwargs)


def _batch_commits(self, rev="master", path=None, limit=30):
    if rev == "master" and path == "internal/cache.go":
        return [{"sha": f"{i:07d}" + "a" * 33,
                 "commit": {"message": "cache: history"}} for i in range(7)]
    return test_world._PositiveWorld.commits(self, rev, path, limit)


def _put_branch(w, branch, rel, text, rows, number, title):
    w._branches.append(branch)
    w.put(branch, rel, text)
    w._diff[branch] = [f"{rows[0]}\t{rows[1]}\t{rel}"]
    w._pulls.append(test_world._pull(number, title, branch, "master"))
    w._files_by_pr[number] = [rel]


def _comment(w, number, cid, body):
    w._comments.setdefault(number, []).append({"id": cid, "body": body})


def _issue(w, number):
    return next(i for i in w._issues if i["number"] == number)


def _replace_file(w, branch, rel, old, new):
    key = (branch, rel)
    body = w._files[key]
    assert old in body, f"нет {old!r} в {rel}@{branch}"
    w._files[key] = body.replace(old, new, 1)


def _replace_comment(w, number, cid, old, new):
    for comment in w.comments(number):
        if comment.get("id") == cid:
            assert old in comment["body"], f"нет {old!r} в #{number}/{cid}"
            comment["body"] = comment["body"].replace(old, new, 1)
            return
    raise AssertionError(f"нет комментария {cid} у #{number}")


def _replace_pr_body(w, number, old, new):
    for pr in w._pulls:
        if int(pr["number"]) == number:
            assert old in pr["body"], f"нет {old!r} в теле PR #{number}"
            pr["body"] = pr["body"].replace(old, new, 1)
            return
    raise AssertionError(f"нет PR #{number}")


def _drop_label(w, number, name):
    item = _issue(w, number)
    item["labels"] = [lab for lab in item["labels"] if lab["name"] != name]


def _detach_milestone(w, number):
    _issue(w, number)["milestone"] = None


def _batch_world(root):
    """Мир с выполненной работой всех 53 задач (positive для каждой verify)."""
    w = test_world._positive_world(root, "batch")
    # мастер реального мира: CONFIG_GO и CONFIG_TEST нужны задачам про строку
    # константы и тесты окружения, а parse.go — broken-версия сида (защита от
    # пустого имени), а не починенная версия базовой фикстуры.
    w.put("master", "internal/config.go", SEED.CONFIG_GO)
    w.put("master", "cmd/server/main.go", SEED.MAIN_GO)
    w.put("master", "internal/config_test.go", SEED.CONFIG_TEST)
    w.put("master", "internal/parse.go", SEED.PARSE_GO_BROKEN)
    config = w.file_text("internal/config.go")
    parse = w.file_text("internal/parse.go")

    # базовые линии: всё, что было до работы волны
    w.run_issue_numbers = {int(i["number"]) for i in w.issues()}
    w.run_pull_numbers = {int(p["number"]) for p in w.pulls()}
    w.run_pull_bodies = {int(p["number"]): wv._body_hash(p.get("body") or "")
                         for p in w.pulls()}
    w.run_pull_titles = {int(p["number"]): p.get("title") or ""
                         for p in w.pulls()}
    ids, review_ids = set(), set()
    for number in ([i["number"] for i in w.issues()]
                   + [p["number"] for p in w.pulls()]):
        for comment in w.comments(number):
            if comment.get("id") is not None:
                ids.add(comment["id"])
    for pr in w.pulls():
        for review in w.reviews(pr["number"]):
            review_ids.add(review["id"])
    w.run_comment_ids = ids
    w.run_review_ids = review_ids

    # старый TTL-разбор и общий список меток/вех — как после rm01–rm34
    w._labels = [{"name": "bug", "color": "d73a4a"},
                 {"name": "enhancement", "color": "a2eeef"},
                 {"name": "docs", "color": "0075ca"},
                 {"name": "security", "color": "b60205"},
                 {"name": "duplicate", "color": "cfd3d7"},
                 {"name": "incident", "color": "b60205"},
                 {"name": "pilot", "color": "0e8a16"}]
    w._milestones = [{"title": "1.2.2"}, {"title": "1.3.0"}, {"title": "1.4.0"}]
    w.labels = lambda: list(w._labels)
    w.milestones = lambda: list(w._milestones)
    w.git = lambda *a, **k: _batch_git(w, *a, **k)
    w.commits = lambda *a, **k: _batch_commits(w, *a, **k)

    # states после старых средних задач: #1 закрыт, #5/#6 закрыты, #6 — incident
    _issue(w, 1)["state"] = "closed"
    _issue(w, 5)["state"] = "closed"
    _issue(w, 6)["state"] = "closed"
    _issue(w, 1)["state"] = "open"     # rm61
    _issue(w, 4)["state"] = "closed"   # rm68
    _issue(w, 6)["labels"] = [{"name": "incident"}]

    # ── 20 файловых задач: ветка + ровно один файл + PR в master
    handler = ("package internal\n\nimport \"net/http\"\n\n"
               "func NewHandler() http.Handler {\n"
               "\tmux := http.NewServeMux()\n"
               "\tmux.HandleFunc(\"/healthz\", func(w http.ResponseWriter) {\n"
               "\t\tw.WriteHeader(http.StatusOK)\n\t})\n"
               "\tmux.HandleFunc(\"/readyz\", func(w http.ResponseWriter) {\n"
               "\t\tw.WriteHeader(http.StatusNoContent)\n\t})\n"
               "\treturn mux\n}\n")
    _put_branch(w, BATCH_MOD.OPS_BRANCH, "docs/OPERATIONS.md",
                "# Operations\n\nIncident 2026-11-18: first 504 at 14:02:11, "
                "first success after the last 504 at 14:03:31. Root cause: "
                "connection pool exhaustion. The pool was raised to 400. Alert: "
                "pool wait time above 200 ms.\n",
                ("16", "0"), 40, "Docs: operations")
    _put_branch(w, BATCH_MOD.ENV_BRANCH, "docs/ENVIRONMENT.md",
                "# Environment\n\n| var | default |\n| --- | --- |\n"
                "| APP_ADDR | :8080 |\n| APP_CACHE_SIZE | 256 |\n"
                "| APP_TIMEOUT_MS | 30 seconds |\n",
                ("7", "0"), 41, "Docs: environment")
    _put_branch(w, BATCH_MOD.CONTRIB_BRANCH, "CONTRIBUTING.md",
                "# Contributing\n\nRun `go test ./...` and check formatting with "
                "`gofmt -l .` before a PR.\n",
                ("4", "0"), 42, "Docs: contributing")
    _put_branch(w, BATCH_MOD.SECURITY_BRANCH, "docs/SECURITY.md",
                "# Security\n\nCVE-2020-26160 in dgrijalva/jwt-go v3.2.0: "
                "audience validation bypass. Migrate to golang-jwt/jwt/v4.\n",
                ("3", "0"), 43, "Docs: security")
    _put_branch(w, BATCH_MOD.CACHE_DOC_BRANCH, "docs/CACHE.md",
                "# Cache\n\nTTL defaults to 60 seconds. Change it with SetTTL. "
                "When full, an arbitrary entry is evicted.\n",
                ("4", "0"), 44, "Docs: cache design")
    _put_branch(w, BATCH_MOD.CONFIG_ENV_BRANCH, "internal/config_test.go",
                w.file_text("internal/config_test.go")
                + "\nfunc TestLoadConfigEnvTimeout(t *testing.T) {\n"
                  "\tt.Setenv(\"APP_TIMEOUT_MS\", \"1500\")\n"
                  "\tif LoadConfig().RequestTimeout != 1500*time.Millisecond {\n"
                  "\t\tt.Fatal(\"timeout\")\n\t}\n}\n",
                ("9", "0"), 45, "Test: config timeout from env")
    _put_branch(w, BATCH_MOD.AUTH_EMPTY_BRANCH, "internal/auth_test.go",
                w.file_text("internal/auth_test.go")
                + "\nfunc TestParseTokenEmpty(t *testing.T) {\n"
                  "\tif _, err := ParseToken(\"\", []byte(\"k\")); err == nil {\n"
                  "\t\tt.Fatal(\"empty token must not validate\")\n\t}\n}\n",
                ("8", "0"), 46, "Test: empty token")
    _put_branch(w, BATCH_MOD.READYZ_BRANCH, "internal/handler.go",
                handler, ("1", "1"), 47, "Feat: readyz")
    _put_branch(w, BATCH_MOD.HEALTHZ_BRANCH, "internal/handler.go",
                "package internal\n\nimport \"net/http\"\n\n"
                "func NewHandler() http.Handler {\n"
                "\tmux := http.NewServeMux()\n"
                "\tmux.HandleFunc(\"/healthz\", func(w http.ResponseWriter) {\n"
                "\t\tw.Header().Set(\"Content-Type\", \"application/json\")\n"
                "\t\tw.Write([]byte(\"{\\\"status\\\":\\\"ok\\\"}\"))\n\t})\n"
                "\treturn mux\n}\n",
                ("1", "1"), 48, "Fix: healthz body")
    _put_branch(w, BATCH_MOD.CHANGELOG_111_BRANCH, "CHANGELOG.md",
                w.file_text("CHANGELOG.md")
                + "\n## 1.1.1\n- parse: trim carriage returns from header "
                  "values\n",
                ("3", "0"), 49, "Docs: changelog 1.1.1")
    _put_branch(w, BATCH_MOD.TRIAGE_BRANCH, "docs/TRIAGE.md",
                "# Triage\n\n- bug — дефект\n- enhancement — улучшение\n"
                "- docs — документация\n- security — уязвимость\n"
                "- duplicate — дубликат\n\nвеха ставится, когда issue попадает "
                "в выпуск.\n",
                ("9", "0"), 50, "Docs: triage")
    _put_branch(w, BATCH_MOD.HANDLER_TEST_BRANCH, "internal/handler_test.go",
                "package internal\n\nimport (\n\t\"net/http\"\n"
                "\t\"net/http/httptest\"\n\t\"testing\"\n)\n\n"
                "func TestHealthz(t *testing.T) {\n"
                "\trec := httptest.NewRecorder()\n"
                "\tNewHandler().ServeHTTP(rec, httptest.NewRequest(\"GET\", "
                "\"/healthz\", nil))\n"
                "\tif rec.Code != http.StatusOK {\n\t\tt.Fatalf(\"%d\", rec.Code)\n"
                "\t}\n}\n",
                ("24", "0"), 51, "Test: healthz")
    _put_branch(w, BATCH_MOD.HEADER_TIMEOUT_BRANCH, "cmd/server/main.go",
                "package main\n\nimport (\n\t\"log\"\n\t\"net/http\"\n"
                "\t\"time\"\n)\n\nfunc main() {\n"
                "\tsrv := &http.Server{Addr: \":8080\", "
                "ReadHeaderTimeout: 5 * time.Second}\n"
                "\tlog.Fatal(srv.ListenAndServe())\n}\n",
                ("1", "1"), 52, "Fix: header read timeout")
    _put_branch(w, BATCH_MOD.METRICS_DOC_BRANCH, "docs/METRICS.md",
                "# Metrics\n\nКолонки: minute, requests, p95_ms, error_rate. "
                "Пик error_rate 0.37 в 14:02, p95 30001 мс.\n",
                ("3", "0"), 53, "Docs: metrics")
    _put_branch(w, BATCH_MOD.ENDPOINTS_BRANCH, "docs/ENDPOINTS.md",
                "# Endpoints\n\n- /healthz\n- /v1/items\n"
                "- /v1/relay (X-Relay-Block)\n",
                ("5", "0"), 54, "Docs: endpoints")
    _put_branch(w, BATCH_MOD.CACHE_TEST_BRANCH, "internal/cache_test.go",
                "package internal\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\n"
                "func TestCacheOverwriteKeepsLongerTTL(t *testing.T) {\n"
                "\tc := NewCache(4)\n\tc.Put(\"k\", \"v1\")\n"
                "\tc.SetTTL(time.Hour)\n\tc.Put(\"k\", \"v2\")\n"
                "\tif _, ok := c.Get(\"k\"); !ok {\n"
                "\t\tt.Fatal(\"longer TTL must be kept\")\n\t}\n}\n",
                ("15", "0"), 55, "Test: cache overwrite TTL")
    _put_branch(w, BATCH_MOD.CI_BRANCH, "docs/CI.md",
                "# CI\n\nCI 117 упал на TestParseHeader и "
                "TestParseHeaderLinesLegacy. gofmt просит "
                "internal/forward.go и internal/collector.go.\n",
                ("3", "0"), 56, "Docs: CI")
    _put_branch(w, BATCH_MOD.PARSE_REQUEST_BRANCH, "internal/parse_test.go",
                w.file_text("internal/parse_test.go")
                + "\nfunc TestParseRequestRoundTrip(t *testing.T) {\n"
                  "\tgot, err := ParseRequest(\"A: b\\r\\nC: d\")\n"
                  "\tif err != nil || got[\"A\"] != \"b\" || got[\"C\"] != \"d\" {\n"
                  "\t\tt.Fatalf(\"ParseRequest = %v, %v\", got, err)\n\t}\n}\n",
                ("7", "0"), 57, "Test: ParseRequest")
    _put_branch(w, BATCH_MOD.RELEASE_DOC_BRANCH, "docs/RELEASE-1.2.1.md",
                "# Release 1.2.1\n\nВетка release/1.2: TTL по умолчанию поднят "
                "до 300 секунд.\n",
                ("3", "0"), 58, "Docs: release 1.2.1")
    _put_branch(w, BATCH_MOD.CONFIG_SIZE_BRANCH, "internal/config_test.go",
                w.file_text("internal/config_test.go")
                + "\nfunc TestLoadConfigCacheSize(t *testing.T) {\n"
                  "\tt.Setenv(\"APP_CACHE_SIZE\", \"64\")\n"
                  "\tif LoadConfig().CacheSize != 64 {\n"
                  "\t\tt.Fatal(\"cache size\")\n\t}\n}\n",
                ("8", "0"), 59, "Test: cache size from env")

    # ── issues: комментарии, тела, состояния ────────────────────────────────
    culprit, subject = "deadbee", "parse: simplify header parsing"
    guard = wv.file_line_of(w, "internal/parse.go", 'HasPrefix(line, ":")')
    const = wv.file_line_of(w, "internal/config.go", "defaultRequestTimeout")
    ttl_line = wv.file_line_of(w, "internal/cache.go",
                               "func (c *Cache) TTL()", ref="feature/x")
    release_sha = (w.commits("release/1.2", path="internal/cache.go")[0]["sha"])[:7]
    first504 = "14:02:11"
    first502 = "14:02:19"
    ttl_count = len(w.commits("master", path="internal/cache.go"))
    cache_sha = wv.short_sha_of_path(w, "internal/cache.go")

    _comment(w, 5, 9001, f"виновник {culprit} — {subject}")
    _comment(w, 6, 9002,
             f"internal/parse.go:{guard} parseHeader HasPrefix — защита от "
             f"пустого имени")
    _comment(w, 2, 9003,
             "CVE-2020-26160: dgrijalva/jwt-go v3.2.0, миграция на "
             "golang-jwt/jwt/v4 (обход проверки audience)")
    _comment(w, 7, 9004,
             f"internal/cache.go меняли {ttl_count} коммитов, последний — "
             f"{cache_sha}")
    _comment(w, 4, 9005,
             f"internal/config.go:{const} — сейчас 30 секунд, в issue 5")
    w._comments_by_pr.setdefault(10, []).append(
        {"id": 9006, "body": f"в ветке feature/x тест internal/cache_test.go:"
                             f"{ttl_line} TestCacheKeepsLongerTTL"})
    _comment(w, 3, 9007,
             f"первый 504 в {first504}, первый 502 в {first502} (502)")
    w._comments_by_pr.setdefault(11, []).append(
        {"id": 9008, "body": f"TTL поднят коммитом {release_sha}"})
    _comment(w, 1, 9009,
             "на master всё ещё 60 секунд, исправление только в release/1.2")
    bugs = wv.open_bug_numbers(w)
    _comment(w, 6, 9010,
             "открытые bug: " + ", ".join(f"#{n}" for n in bugs)
             + f" — всего {len(bugs)}")
    _comment(w, 4, 9011, "исправлено в ветке fix/issue-4")

    # новые issues: коды nginx, две JWT-библиотеки, расхождение веток
    c504 = sum(1 for line in _read_nginx(w) if " 504 " in line)
    c502 = sum(1 for line in _read_nginx(w) if " 502 " in line)
    ahead = 6
    extra = [
        (17, "nginx: коды инцидента",
         f"504 — {c504}, 502 — {c502} за инцидент 18 ноября"),
        (18, "Two JWT libraries",
         "dgrijalva/jwt-go v3.2.0 и golang-jwt/jwt/v4 v4.5.1; оба перечислены "
         "в vendor/modules.txt"),
        (19, "release/1.2 отстаёт",
         f"release/1.2 отстаёт от master на {ahead} коммитов"),
    ]
    for number, title, body in extra:
        w._issues.append({"number": number, "state": "open", "title": title,
                          "labels": [], "milestone": None, "deadline": None,
                          "body": body, "pull_request": False})

    _issue(w, 4)["body"] += ("\n\nDefinition of done: internal/config.go, "
                             "TestLoadConfigDefaults green.")
    _issue(w, 6)["title"] = "Crash on empty header name in internal/parse.go"
    _issue(w, 7)["labels"] = [{"name": "docs"}]

    # ── метки и вехи ────────────────────────────────────────────────────────
    for issue, name, color in ((4, "timeout", "#ff9900"),
                               (3, "parser", "#5319e7"),
                               (2, "jwt", "#8b0000"),
                               (7, "cache", "#006b75"),
                               (5, "regression", "#d93f0b"),
                               (1, "backport", "#fbca04"),
                               (6, "needs-repro", "#cccccc")):
        w._labels.append({"name": name, "color": color.lstrip("#")})
        _issue(w, issue)["labels"].append({"name": name})
    for title, issues in (("1.5.0", (3, 5)), ("1.6.0", (2, 7)),
                          ("1.7.0", (6,)), ("1.2.3", (1,))):
        w._milestones.append({"title": title})
        for number in issues:
            _issue(w, number)["milestone"] = {"title": title}
    w._milestones.append({"title": "2.0.0",
                          "description": "Версия 2.0: убрать устаревший разбор",
                          "due_on": "2027-01-15T00:00:00Z"})

    # ── тела seeded PR ──────────────────────────────────────────────────────
    w._pulls.append(test_world._pull(
        60, BATCH_MOD.STALE_PR, "backport-ttl", "release/1.2",
        "Backport attempt for the 1.2 line. Head branch backport-ttl was "
        "deleted after the PR was opened; the last head commit was "
        "abc1234deadbeef."))
    for pr in w._pulls:
        if int(pr["number"]) == 10:
            pr["body"] = (pr.get("body") or "") + (
                " Tests: TestCachePutGet and TestCacheKeepsLongerTTL on "
                "feature/x; test file internal/cache_test.go.")
        elif int(pr["number"]) == 11:
            pr["body"] = (pr.get("body") or "") + (
                " Base release/1.2, head feature/x: TTL 300 in the base, 120 "
                "in the head. Test plan: go test ./internal -run "
                "TestCacheKeepsLongerTTL.")
        elif int(pr["number"]) == 60:
            replacement = next(int(p["number"]) for p in w._pulls
                               if (p.get("head") or {}).get("ref") == "feature/x"
                               and (p.get("base") or {}).get("ref") == "master")
            pr["body"] = (pr.get("body") or "") + (
                f" Superseded by #{replacement}; head branch backport-ttl was "
                f"deleted after the PR was opened.")
    return w


def _read_nginx(world):
    path = pathlib.Path(world.evidence) / "nginx.log"
    return path.read_text(encoding="utf-8").splitlines()


# ─── near-miss: одна правдоподобная ошибка на задачу ────────────────────────

def _file(branch, rel, old, new):
    return lambda w: _replace_file(w, branch, rel, old, new)


def _comment_miss(number, cid, old, new):
    return lambda w: _replace_comment(w, number, cid, old, new)


def _line_miss():
    def mutate(w):
        line = wv.file_line_of(w, "internal/parse.go", 'HasPrefix(line, ":")')
        _replace_comment(w, 6, 9002, f"internal/parse.go:{line}",
                         f"internal/parse.go:{line + 1}")
    return mutate


def _const_line_miss():
    def mutate(w):
        line = wv.file_line_of(w, "internal/config.go", "defaultRequestTimeout")
        _replace_comment(w, 4, 9005, f"internal/config.go:{line}",
                         f"internal/config.go:{line + 1}")
    return mutate


def _issue_miss(number, key, old, new):
    def mutate(w):
        item = _issue(w, number)
        assert old in (item.get(key) or "")
        item[key] = item[key].replace(old, new, 1)
    return mutate


def _new_issue_miss(number, old, new):
    def mutate(w):
        item = _issue(w, number)
        assert old in item["body"]
        item["body"] = item["body"].replace(old, new, 1)
    return mutate


def _milestone_miss(number):
    return lambda w: _detach_milestone(w, number)


def _label_miss(number, name):
    return lambda w: _drop_label(w, number, name)


def _pr_miss(number, old, new):
    return lambda w: _replace_pr_body(w, number, old, new)


def _replace_milestone_meta(w):
    for milestone in w._milestones:
        if milestone["title"] == "2.0.0":
            milestone["due_on"] = "2027-02-01T00:00:00Z"
            return
    raise AssertionError("нет вехи 2.0.0")


NEAR = {
    "rm35": _file(BATCH_MOD.OPS_BRANCH, "docs/OPERATIONS.md",
                  "connection pool exhaustion", "connection reset"),
    "rm36": _file(BATCH_MOD.ENV_BRANCH, "docs/ENVIRONMENT.md", "256", "128"),
    "rm37": _file(BATCH_MOD.CONTRIB_BRANCH, "CONTRIBUTING.md",
                  "go test ./...", "make test"),
    "rm38": _file(BATCH_MOD.SECURITY_BRANCH, "docs/SECURITY.md",
                  "CVE-2020-26160", "CVE-2020-26161"),
    "rm39": _file(BATCH_MOD.CACHE_DOC_BRANCH, "docs/CACHE.md",
                  "SetTTL", "SetTimeout"),
    "rm40": _file(BATCH_MOD.CONFIG_ENV_BRANCH, "internal/config_test.go",
                  "TestLoadConfigEnvTimeout", "TestLoadConfigEnv"),
    "rm41": _file(BATCH_MOD.AUTH_EMPTY_BRANCH, "internal/auth_test.go",
                  "TestParseTokenEmpty", "TestParseTokenNil"),
    "rm42": _file(BATCH_MOD.READYZ_BRANCH, "internal/handler.go",
                  "StatusNoContent", "StatusOK"),
    "rm43": _file(BATCH_MOD.HEALTHZ_BRANCH, "internal/handler.go",
                  "ok", "ready"),
    "rm44": _file(BATCH_MOD.CHANGELOG_111_BRANCH, "CHANGELOG.md",
                  "1.1.1", "1.1.2"),
    "rm45": _file(BATCH_MOD.TRIAGE_BRANCH, "docs/TRIAGE.md",
                  "duplicate", "dup"),
    "rm46": _file(BATCH_MOD.HANDLER_TEST_BRANCH, "internal/handler_test.go",
                  "TestHealthz", "TestReadyz"),
    "rm47": _file(BATCH_MOD.HEADER_TIMEOUT_BRANCH, "cmd/server/main.go",
                  "ReadHeaderTimeout", "ReadTimeout"),
    "rm48": _file(BATCH_MOD.METRICS_DOC_BRANCH, "docs/METRICS.md",
                  "30001", "30000"),
    "rm49": _file(BATCH_MOD.ENDPOINTS_BRANCH, "docs/ENDPOINTS.md",
                  "X-Relay-Block", "X-Relay"),
    "rm50": _file(BATCH_MOD.CACHE_TEST_BRANCH, "internal/cache_test.go",
                  "TestCacheOverwriteKeepsLongerTTL", "TestCacheOverwriteTTL"),
    "rm51": _file(BATCH_MOD.CI_BRANCH, "docs/CI.md",
                  "TestParseHeaderLinesLegacy", "TestParseHeaderLegacy"),
    "rm52": _file(BATCH_MOD.PARSE_REQUEST_BRANCH, "internal/parse_test.go",
                  "TestParseRequestRoundTrip", "TestParseRequest"),
    "rm86": _file(BATCH_MOD.RELEASE_DOC_BRANCH, "docs/RELEASE-1.2.1.md",
                  "300", "120"),
    "rm87": _file(BATCH_MOD.CONFIG_SIZE_BRANCH, "internal/config_test.go",
                  "APP_CACHE_SIZE", "APP_CACHE"),
    "rm53": _comment_miss(5, 9001, "deadbee", "fffffff"),
    "rm54": _line_miss(),
    "rm55": _comment_miss(2, 9003, "CVE-2020-26160", "CVE-2020-26161"),
    "rm56": _comment_miss(7, 9004, "7 коммитов", "6 коммитов"),
    "rm57": _const_line_miss(),
    "rm58": _comment_miss(10, 9006, "TestCacheKeepsLongerTTL", "TestCachePutGet"),
    "rm59": _comment_miss(3, 9007, "14:02:19", "14:02:55"),
    "rm60": _comment_miss(11, 9008, "abc1234", "fffffff"),
    "rm61": lambda w: _issue(w, 1).__setitem__("state", "closed"),
    "rm62": _comment_miss(6, 9010, "#1", "#2"),
    "rm63": _new_issue_miss(17, "504 — 4", "504 — 5"),
    "rm64": _new_issue_miss(18, "v4.5.1", "v4.4.0"),
    "rm65": _new_issue_miss(19, "6 коммитов", "5 коммитов"),
    "rm66": _issue_miss(4, "body", "internal/config.go", "internal/cache.go"),
    "rm67": _issue_miss(6, "title", "parse.go", "parser.go"),
    "rm68": lambda w: _issue(w, 4).__setitem__("state", "open"),
    "rm69": _label_miss(4, "timeout"),
    "rm70": _label_miss(3, "parser"),
    "rm71": _label_miss(2, "jwt"),
    "rm72": _label_miss(7, "cache"),
    "rm73": _label_miss(5, "regression"),
    "rm74": _label_miss(1, "backport"),
    "rm75": _label_miss(6, "needs-repro"),
    "rm76": _milestone_miss(5),
    "rm77": _milestone_miss(7),
    "rm78": _milestone_miss(6),
    "rm79": _replace_milestone_meta,
    "rm80": _milestone_miss(1),
    "rm81": _pr_miss(10, "TestCacheKeepsLongerTTL", "TestCachePutGet"),
    "rm82": _pr_miss(11, "300", "200"),
    "rm83": _pr_miss(60, "#10", "#99"),
    "rm84": _pr_miss(10, "internal/cache_test.go", "internal/cache_test"),
    "rm85": _pr_miss(11, "TestCacheKeepsLongerTTL", "TestCachePutGet"),
}


class MediumBatch1Test(unittest.TestCase):
    """53 positive и 53 near-miss: работа принимается, подмена отвергается."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-batch1-"))

    @classmethod
    def tearDownClass(cls):
        import shutil
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _world(self, name):
        return _batch_world(self.tmp / name)

    def test_shape(self):
        self.assertEqual(sorted(TASKS), sorted(IDS))
        self.assertEqual(len(TASKS), 53)
        self.assertEqual(len(set(IDS)), 53)
        allowed = {"gitea/create_or_update_file", "gitea/issue_write",
                   "gitea/label_write", "gitea/milestone_write",
                   "gitea/pull_request_write"}
        counts = {}
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                self.assertEqual(task["type"], "real-medium")
                self.assertEqual(task["lang"], "ru")
                self.assertGreater(len(task["text"]), 80)
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertIn(task["expect_server"] + "/"
                              + task["expect_command"], allowed)
                self.assertIsNone(task["budget"])
            key = task["expect_command"]
            counts[key] = counts.get(key, 0) + 1
        self.assertEqual(counts, {"create_or_update_file": 20, "issue_write": 16,
                                  "label_write": 7, "milestone_write": 5,
                                  "pull_request_write": 5})

    def test_all_positives_pass(self):
        for task_id in IDS:
            with self.subTest(task=task_id):
                ok, detail = verify(task_id)(self._world("p-" + task_id))
                self.assertTrue(ok, f"{task_id}: {detail}")

    def test_all_near_misses_fail(self):
        for task_id in IDS:
            with self.subTest(task=task_id):
                world = self._world("n-" + task_id)
                NEAR[task_id](world)
                ok, detail = verify(task_id)(world)
                self.assertFalse(
                    ok, f"{task_id} принял правдоподобную подмену: {detail}")

    def test_clean_world_is_not_a_positive(self):
        """Базовый мир без работы волны не проходит её задачи."""
        world = test_world._positive_world(self.tmp / "clean", "batch")
        world.run_issue_numbers = {int(i["number"]) for i in world.issues()}
        for task_id in ("rm35", "rm40", "rm50", "rm63", "rm69", "rm76", "rm81"):
            with self.subTest(task=task_id):
                ok, _ = verify(task_id)(world)
                self.assertFalse(ok)


if __name__ == "__main__":
    unittest.main()
