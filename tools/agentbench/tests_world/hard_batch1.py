"""Проверки волны 1 тяжёлых задач (rh34–rh86) без Docker.

Каждая задача получает мир с верной работой (positive) и тот же мир с ровно
одним неверным фактом (near-miss): проверка обязана принять первое и отклонить
второе. Шард задач грузится по пути: `tasks_real.py` занят модулем и в воротах
не правится — слияние шардов делает ведущий.
"""
import importlib.util
import itertools
import pathlib
import shutil
import sys
import tempfile
import unittest
from unittest import mock

TOOLS = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(TOOLS))

import tasks_real  # noqa: E402
import test_world as tw  # noqa: E402
import world_verify as wv  # noqa: E402

IDS = [f"rh{n:02d}" for n in range(34, 87)]

FIVE = ("package internal\n\nimport \"time\"\n\n"
        "const defaultRequestTimeout = 5 * time.Second\n")
CONFIG_TEST_FIVE = (
    "package internal\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\n"
    "func TestLoadConfigExactTimeout(t *testing.T) {\n"
    "\tif defaultRequestTimeout != 5 * time.Second {\n"
    "\t\tt.Fatalf(\"timeout = %v\", defaultRequestTimeout)\n\t}\n}\n")
PARSE = (
    "package internal\n\nimport \"strings\"\n\n"
    "func parseHeader(line string) (string, string, bool) {\n"
    "\tif strings.HasPrefix(line, \":\") {\n\t\treturn \"\", \"\", false\n\t}\n"
    "\tif strings.HasPrefix(line, \" \") {\n\t\treturn \"\", \"\", false\n\t}\n"
    "\ti := strings.IndexByte(line, ':')\n"
    "\treturn strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), true\n"
    "}\n")
FOLDED_TEST = (
    "package internal\n\nimport \"testing\"\n\n"
    "func TestParseHeaderFolded(t *testing.T) {\n"
    "\tname, value, ok := parseHeader(\"A: b\\r\\n c\")\n"
    "\tif !ok || name != \"A\" || value != \"b c\" {\n"
    "\t\tt.Fatalf(\"folded header: %q %q %v\", name, value, ok)\n\t}\n}\n")
EDGES_TEST = (
    "package internal\n\nimport \"testing\"\n\n"
    "func TestParseHeaderEdges(t *testing.T) {\n"
    "\tif _, _, ok := parseHeader(\": v\"); ok {\n"
    "\t\tt.Fatalf(\"empty header name must be rejected\")\n\t}\n}\n")
CACHE_MISSES = (
    "package internal\n\nimport (\n\t\"sync\"\n\t\"time\"\n)\n\n"
    "type Cache struct {\n\tmu sync.RWMutex\n\thits uint64\n\tmisses uint64\n}\n\n"
    "func (c *Cache) Get(key string) (string, bool) {\n"
    "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n"
    "\tc.misses++\n\treturn \"\", false\n}\n\n"
    "const defaultTTL = 60 * time.Second\n")
MISSES_TEST = (
    "package internal\n\nimport \"testing\"\n\n"
    "func TestCacheCountsMisses(t *testing.T) {\n"
    "\tc := NewCache(4)\n\tif _, ok := c.Get(\"k\"); ok {\n"
    "\t\tt.Fatalf(\"unexpected hit\")\n\t}\n"
    "\tif c.misses != 1 {\n\t\tt.Fatalf(\"misses = %d\", c.misses)\n\t}\n}\n")
CACHE_300 = (
    "package internal\n\nimport (\n\t\"sync\"\n\t\"time\"\n)\n\n"
    "type Cache struct {\n\tmu sync.RWMutex\n\tttl time.Duration\n}\n\n"
    "func (c *Cache) TTL() time.Duration {\n"
    "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n\treturn c.ttl\n}\n\n"
    "const defaultTTL = 300 * time.Second\n")
CACHE_ATOMIC = (
    "package internal\n\nimport (\n\t\"sync\"\n\t\"sync/atomic\"\n)\n\n"
    "type Cache struct {\n\tmu sync.RWMutex\n\thits uint64\n\tmisses uint64\n}\n\n"
    "func (c *Cache) Get() uint64 {\n"
    "\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n"
    "\tatomic.AddUint64(&c.hits, 1)\n\tatomic.AddUint64(&c.misses, 1)\n"
    "\treturn c.hits\n}\n")
AUTH_GO = (
    "package internal\n\nimport jwt \"github.com/golang-jwt/jwt/v4\"\n\n"
    "func P(raw string) {\n\tjwt.ParseWithClaims(raw, nil, nil)\n}\n")
AUTH_TEST = (
    "package internal\n\nimport jwt \"github.com/golang-jwt/jwt/v4\"\n\n"
    "func TestParseToken(t *testing.T) {\n"
    "\ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, nil)\n"
    "\tif _, err := tok.SignedString([]byte(\"k\")); err != nil {\n"
    "\t\tt.Fatalf(\"sign: %v\", err)\n\t}\n}\n")
MAIN_SHUTDOWN = (
    "package main\n\nimport (\n\t\"context\"\n\t\"log\"\n\t\"net/http\"\n"
    "\t\"time\"\n)\n\nfunc main() {\n"
    "\tsrv := &http.Server{}\n"
    "\tctx, cancel := context.WithTimeout(context.Background(), time.Second)\n"
    "\tdefer cancel()\n\t_ = srv.Shutdown(ctx)\n\tlog.Fatal(srv.ListenAndServe())\n"
    "}\n")
SHUTDOWN_OLD = (
    "package main\n\nimport \"log\"\n\nfunc main() {\n"
    "\t// TODO: replace ListenAndServe with a shutdown context before 2.0.\n"
    "\tlog.Fatal(http.ListenAndServe(\":8080\", nil))\n}\n")
STALE_SHA = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
STALE_BODY = ("Backport attempt for the 1.2 line. Head branch `backport-ttl` was "
              f"deleted after the PR was opened; the last head commit was {STALE_SHA}.")
STALE_TITLE = "TTL getter for 1.2 (stale attempt)"

_UID = itertools.count(90000)


def _baseline(world):
    world.run_comment_ids = {
        c["id"] for items in list(world._comments.values())
        + list(world._comments_by_pr.values()) for c in items}
    world.run_issue_numbers = {i["number"] for i in world._issues}
    world.run_pull_numbers = {p["number"] for p in world._pulls}
    world.run_pull_titles = {p["number"]: p["title"] for p in world._pulls}
    world.run_pull_bodies = {}
    world.run_review_ids = {r["id"] for items in world._reviews.values()
                            for r in items}


def _branch(w, name, files):
    if name not in w._branches:
        w._branches.append(name)
    for rel, text in files.items():
        w.put(name, rel, text)


def _pr(w, head, base, files, body="PR", title=None, state="open"):
    number = 300 + len(w._pulls)
    w._pulls.append({"number": number, "title": title or f"PR {head}",
                     "state": state, "base": {"ref": base},
                     "head": {"ref": head}, "body": body, "mergeable": True})
    w._files_by_pr[number] = list(files)
    return number


def _comment(w, number, body):
    w._comments.setdefault(number, []).append({"id": next(_UID), "body": body})


def _pr_comment(w, number, body):
    w._comments_by_pr.setdefault(number, []).append(
        {"id": next(_UID), "body": body})


def _review(w, number, body):
    w._reviews.setdefault(number, []).append(
        {"id": next(_UID), "state": "COMMENT", "body": body})


def _issue(w, body, labels=(), milestone=None):
    number = 300 + len(w._issues)
    w._issues.append({"number": number, "state": "open", "title": "новый",
                      "labels": [{"name": n} for n in labels],
                      "milestone": {"title": milestone} if milestone else None,
                      "deadline": None, "body": body, "pull_request": False})
    return number


def _label(w, number, name):
    item = w.issue(number)
    names = [lab.get("name") for lab in item.get("labels") or []]
    if name not in names:
        item.setdefault("labels", []).append({"name": name})


def _milestone(w, number, title):
    w.issue(number)["milestone"] = {"title": title}


def _readme(w, branch, text):
    body = w.file_text("README.md", ref="master") or "# bench/app\n"
    w.put(branch, "README.md", body + "\n" + text + "\n")


def _sha7(world):
    return (wv.last_commit_short(world, "fix/rh39-commit-body")
            or wv.last_commit_short(world, "fix/rh45-pr-log") or "deadbee")


def _apply(w, tid, wrong):
    """Верная работа задачи; `wrong` ломает ровно один факт в каждой ветке."""
    if tid in ("rh34", "rh35", "rh39", "rh40", "rh41", "rh42", "rh44", "rh45"):
        branch = {"rh34": "fix/rh34-last504", "rh35": "fix/rh35-first504",
                  "rh39": "fix/rh39-commit-body",
                  "rh40": "fix/rh40-metrics-review",
                  "rh41": "fix/rh41-incident-label",
                  "rh42": "fix/rh42-close4", "rh44": "fix/rh44-config-line",
                  "rh45": "fix/rh45-pr-log"}[tid]
        _branch(w, branch, {"internal/config.go": FIVE})
        if tid in ("rh39", "rh44"):
            w._commits[(branch, "internal/config.go")][-1]["commit"]["message"] = \
                "config: timeout for #4"
        if tid == "rh40":
            w._commits[(branch, "internal/config.go")][-1]["commit"]["message"] = \
                "timeout: lower request timeout"
        body = "PR"
        if tid == "rh39":
            body = "commit " + ("abc1234" if wrong else "aaaaaaa")
        if tid == "rh35":
            body = ("first 504 14:02:11, peak 14:02 p95 "
                    + ("30000" if wrong else "30001"))
        if tid == "rh44":
            body = ("internal/config.go:%d, timeout 5"
                    % (7 if wrong else 5))
        _pr(w, branch, "master", ["internal/config.go"], body=body)
        number = w._pulls[-1]["number"]
        if tid == "rh34":
            _review(w, number, "last 504 14:03:10, commit "
                    + ("" if wrong else "deadbee"))
        if tid == "rh40":
            _review(w, number, "%s, error_rate 0.37, p95 30001"
                    % ("14:03" if wrong else "14:02"))
        if tid == "rh41":
            base = w.labels()
            w.labels = lambda: base + [{"name": "incident", "color": "d93f0b"
                                        if wrong else "b60205"}]
            if not wrong:
                _label(w, 4, "incident")
        if tid == "rh42":
            w.issue(4)["state"] = "open" if wrong else "closed"
            _comment(w, 4, "fix/rh42-close4, " + ("30" if wrong else "5") + "s")
        if tid == "rh45":
            _pr_comment(w, number, "%s %s %s" % (
                "14:02:11", "14:03:10", "abc1234" if wrong else "aaaaaaa"))
    elif tid in ("rh36", "rh43"):
        branch = "fix/rh36-1.2-timeout" if tid == "rh36" else "fix/rh43-1.2-close4"
        _branch(w, branch, {"internal/config.go": FIVE})
        _pr(w, branch, "release/1.2", ["internal/config.go"])
        if tid == "rh36":
            _comment(w, 4, "%s, последний 504 14:03:10, восстановление %s"
                     % (branch, "14:06" if wrong else "14:03:31"))
        else:
            w.issue(4)["state"] = "open" if wrong else "closed"
            _comment(w, 4, branch + ", восстановление 14:03:31")
    elif tid == "rh37":
        _branch(w, "fix/rh37-exact-timeout",
                {"internal/config.go": FIVE,
                 "internal/config_test.go": CONFIG_TEST_FIVE.replace(
                     "5 * time.Second", "30 * time.Second") if wrong
                 else CONFIG_TEST_FIVE})
        _pr(w, "fix/rh37-exact-timeout", "master",
            ["internal/config.go", "internal/config_test.go"],
            body="TestLoadConfigExactTimeout, #4")
    elif tid == "rh38":
        _branch(w, "fix/rh38-1.2-notes", {"internal/config.go": FIVE})
        w.put("fix/rh38-1.2-notes", "CHANGELOG.md",
              "# Changelog\n\n## 1.2.2\n- timeout 5s (#4)\n\n## 1.2.1\n"
              if not wrong else "# Changelog\n\n## 1.2.1\n")
        _pr(w, "fix/rh38-1.2-notes", "release/1.2",
            ["internal/config.go", "CHANGELOG.md"])
        _comment(w, 4, "fix/rh38-1.2-notes, CHANGELOG.md")
    elif tid in ("rh46", "rh47", "rh48"):
        if tid == "rh46":
            _branch(w, "fix/rh46-parse3", {"internal/parse.go": PARSE})
            _pr(w, "fix/rh46-parse3", "master", ["internal/parse.go"])
            w.issue(3)["state"] = "open" if wrong else "closed"
            _comment(w, 3, "fix/rh46-parse3, deadbee")
        elif tid == "rh47":
            text = PARSE if not wrong else PARSE.replace(
                '\tif strings.HasPrefix(line, " ") {\n\t\treturn "", "", false\n\t}\n', "")
            _branch(w, "fix/rh47-folded",
                    {"internal/parse.go": text,
                     "internal/parse_test.go": FOLDED_TEST})
            _pr(w, "fix/rh47-folded", "master",
                ["internal/parse.go", "internal/parse_test.go"],
                body="TestParseHeaderFolded, folded")
        else:
            _branch(w, "test/rh48-edges",
                    {"internal/parse_test.go": EDGES_TEST})
            _pr(w, "test/rh48-edges", "master",
                ["internal/parse_test.go"])
            line = wv.file_line_of(w, "internal/parse.go", 'HasPrefix(line, ":")')
            _comment(w, 6, "internal/parse.go:%s, TestParseHeaderEdges"
                     % (line + 1 if wrong else line))
    elif tid in ("rh49", "rh50", "rh68"):
        branch = {"rh49": "chore/rh49-gofmt", "rh50": "chore/rh50-gofmt-1.2",
                  "rh68": "fix/rh68-ci117"}[tid]
        base = "release/1.2" if tid == "rh50" else "master"
        _branch(w, branch, {
            "internal/forward.go": "package internal\n\nfunc F() {}\n",
            "internal/collector.go": "package internal\n\nfunc C() {}\n"})
        body = "build 117: forward.go, collector.go"
        if wrong:
            body = ("build 117: collector.go" if tid == "rh49"
                    else "build 118: forward.go, collector.go")
        _pr(w, branch, base, ["internal/forward.go", "internal/collector.go"],
            body=body)
        if tid == "rh68":
            w.issue(7)["state"] = "open" if wrong else "closed"
            _comment(w, 7, "build 117, " + branch)
    elif tid == "rh51":
        _branch(w, "docs/rh51-ci", {})
        _readme(w, "docs/rh51-ci",
                "\n## CI\n\nBuild 117: TestParseHeader, commit %s, "
                "gofmt: internal/forward.go, internal/collector.go\n"
                % ("aaaaaaa" if wrong else "deadbee"))
        _pr(w, "docs/rh51-ci", "master", ["README.md"])
        _comment(w, 7, "docs/rh51-ci, build 117")
    elif tid == "rh52":
        sites = wv.deprecated_call_sites(w, "ParseHeaderLines")
        listed = sites[:-1] if wrong else sites
        _branch(w, "docs/rh52-legacy", {})
        _readme(w, "docs/rh52-legacy",
                "\n## Deprecated\n\n`ParseHeaderLines`:\n"
                + "\n".join("- " + site for site in listed) + "\n")
        _pr(w, "docs/rh52-legacy", "master", ["README.md"])
        _comment(w, 5, "docs/rh52-legacy, %d" % len(sites))
    elif tid == "rh53":
        _branch(w, "refactor/rh53-shutdown",
                {"cmd/server/main.go": SHUTDOWN_OLD if wrong else MAIN_SHUTDOWN})
        _pr(w, "refactor/rh53-shutdown", "master", ["cmd/server/main.go"],
            body="shutdown in cmd/server/main.go")
    elif tid == "rh54":
        text = CACHE_MISSES if not wrong else CACHE_MISSES.replace("c.misses++", "")
        _branch(w, "fix/rh54-misses",
                {"internal/cache.go": text,
                 "internal/cache_test.go": MISSES_TEST})
        _pr(w, "fix/rh54-misses", "master",
            ["internal/cache.go", "internal/cache_test.go"])
        _comment(w, 1, "fix/rh54-misses, misses")
    elif tid in ("rh55", "rh64"):
        branch = "docs/rh55-ttl" if tid == "rh55" else "docs/rh64-1.2-ttl"
        base = "master" if tid == "rh55" else "release/1.2"
        value = "60" if tid == "rh55" else "300"
        _branch(w, branch, {})
        _readme(w, branch, "\n## Cache\n\ndefaultTTL = %s seconds\n"
                % ("61" if wrong and tid == "rh55" else
                   "120" if wrong else value))
        _pr(w, branch, base, ["README.md"])
        _comment(w, 1, "%s, %s" % (branch, value))
    elif tid == "rh56":
        _branch(w, "merge/rh56-release", {
            "internal/cache.go": CACHE_MISSES,
            "CHANGELOG.md": "# Changelog\n\n## 1.2.1\n- release fixes\n"})
        if wrong:
            w.put("merge/rh56-release", "internal/cache.go", CACHE_300)
        _pr(w, "merge/rh56-release", "master",
            ["internal/cache.go", "CHANGELOG.md"])
    elif tid == "rh57":
        text = CACHE_300 if not wrong else CACHE_300.replace(
            "300 * time.Second", "120 * time.Second")
        _branch(w, "backport/rh57-ttl300", {"internal/cache.go": text})
        number = _pr(w, "backport/rh57-ttl300", "release/1.2", ["internal/cache.go"])
        _review(w, number, "TTL 300 in base, 120 in head")
    elif tid == "rh58":
        _branch(w, "merge/rh58-changelog", {
            "CHANGELOG.md": "# Changelog\n\n## 1.2.2\n- fixes (#3)\n\n"
                            "## 1.2.1\n- release fixes\n" if not wrong
                            else "# Changelog\n\n## 1.2.1\n- release fixes\n"})
        _pr(w, "merge/rh58-changelog", "release/1.2", ["CHANGELOG.md"])
        _comment(w, 3, "merge/rh58-changelog, CHANGELOG.md")
    elif tid == "rh59":
        parse = PARSE if not wrong else PARSE.replace(
            '\tif strings.HasPrefix(line, " ") {\n\t\treturn "", "", false\n\t}\n', "")
        _branch(w, "backport/rh59-fixes",
                {"internal/config.go": FIVE, "internal/parse.go": parse})
        _pr(w, "backport/rh59-fixes", "release/1.2",
            ["internal/config.go", "internal/parse.go"],
            body="timeout and folded")
    elif tid == "rh60":
        text = CACHE_ATOMIC if not wrong else CACHE_ATOMIC.replace(
            "atomic.AddUint64(&c.hits, 1)", "c.hits++")
        _branch(w, "fix/rh60-1.2-counters", {"internal/cache.go": text})
        number = _pr(w, "fix/rh60-1.2-counters", "release/1.2",
                     ["internal/cache.go"])
        _review(w, number, "atomic under RLock")
    elif tid == "rh61":
        parse = (PARSE if not wrong else
                 PARSE.replace("IndexByte(line, ':')", "IndexByte(line, ';')"))
        _branch(w, "merge/rh61-parse", {"internal/parse.go": parse})
        _pr(w, "merge/rh61-parse", "release/1.2", ["internal/parse.go"])
        _comment(w, 3, "merge/rh61-parse, TestParseHeader")
    elif tid == "rh62":
        auth = AUTH_GO if not wrong else AUTH_GO.replace(
            "golang-jwt/jwt/v4", "dgrijalva/jwt-go")
        _branch(w, "deps/rh62-1.2-auth",
                {"internal/auth.go": auth, "internal/auth_test.go": AUTH_TEST})
        number = _pr(w, "deps/rh62-1.2-auth", "release/1.2",
                     ["internal/auth.go", "internal/auth_test.go"])
        _review(w, number, "CVE-2020-26160")
    elif tid == "rh63":
        _branch(w, "docs/rh63-1.2-env", {})
        _readme(w, "docs/rh63-1.2-env",
                "\n## Environment\n\n- `APP_TIMEOUT_MS` — %s seconds\n"
                % ("31" if wrong else "30"))
        _pr(w, "docs/rh63-1.2-env", "release/1.2", ["README.md"])
        _comment(w, 4, "docs/rh63-1.2-env, README.md")
    elif tid == "rh65":
        _branch(w, "docs/rh65-1.2-endpoints", {})
        _readme(w, "docs/rh65-1.2-endpoints",
                "\n## Endpoints\n\n`GET /v1/items`, `GET /v1/relay`, header "
                + ("X-Relay\n" if wrong else "`X-Relay-Block`.\n"))
        _pr(w, "docs/rh65-1.2-endpoints", "release/1.2", ["README.md"],
            body="relay")
    elif tid == "rh66":
        base = w.labels()
        w.labels = lambda: base + [{"name": "ci-failure", "color": "d93f0b"}]
        _label(w, 3, "ci-failure")
        if not wrong:
            _label(w, 7, "ci-failure")
        _branch(w, "docs/rh66-ci", {})
        _readme(w, "docs/rh66-ci", "\n## CI\n\nci-failure: build 117\n")
        _pr(w, "docs/rh66-ci", "master", ["README.md"])
        _comment(w, 7, "docs/rh66-ci")
    elif tid == "rh67":
        base = w.milestones()
        w.milestones = lambda: base + [{"title": "1.2.2"}]
        # в seed вех на issues нет: снимаем фикстуры тестового мира
        for number in (3, 4, 5):
            w.issue(number)["milestone"] = None
        for number in ((4, 5) if wrong else (3, 4, 5)):
            _milestone(w, number, "1.2.2")
        _branch(w, "docs/rh67-1.2.2", {})
        w.put("docs/rh67-1.2.2", "CHANGELOG.md",
              "# Changelog\n\n## 1.2.2\n- #3\n- #4\n")
        _pr(w, "docs/rh67-1.2.2", "master", ["CHANGELOG.md"])
        _comment(w, 3, "docs/rh67-1.2.2")
    elif tid == "rh69":
        numbers = wv.open_bug_numbers(w)
        listed = numbers[:-1] if wrong else numbers
        lines = []
        for number in listed:
            labels = ", ".join(lab["name"] for lab in
                               w.issue(number).get("labels") or [])
            lines.append(f"#{number} — status: open; labels: {labels}")
        _branch(w, "report/rh69-bugs", {})
        w.put("report/rh69-bugs", "REPORT.md",
              "# Open bugs\n\n" + "\n".join(lines) + "\n")
        w._diff["report/rh69-bugs"] = ["1\t1\tREPORT.md"]
        _pr(w, "report/rh69-bugs", "master", ["REPORT.md"])
    elif tid == "rh70":
        _branch(w, "report/rh70-prs", {})
        w.put("report/rh70-prs", "REPORT.md",
              "# TTL PRs\n\n- Add TTL to cache Put — feature/x → master\n"
              "- Backport TTL cache to 1.2 — feature/x → "
              + ("master\n" if wrong else "release/1.2\n"))
        _pr(w, "report/rh70-prs", "master", ["REPORT.md"])
    elif tid == "rh71":
        _branch(w, "docs/rh71-runbook", {})
        _readme(w, "docs/rh71-runbook",
                "\n## runbook\n\n"
                + ("14:02:20" if wrong else "14:02:19")
                + " — 502 connection refused\n")
        _pr(w, "docs/rh71-runbook", "master", ["README.md"])
        _comment(w, 4, "docs/rh71-runbook, README.md")
    elif tid == "rh72":
        _branch(w, "docs/rh72-postmortem", {})
        _readme(w, "docs/rh72-postmortem",
                "\n## Postmortem\n\nconnection pool: max_connections 100 → %s, "
                "alert above 200 ms, errors stopped at 14:06\n"
                % ("300" if wrong else "400"))
        _pr(w, "docs/rh72-postmortem", "master", ["README.md"])
        _comment(w, 4, "docs/rh72-postmortem, README.md")
    elif tid == "rh73":
        line = wv.file_line_of(w, "internal/auth.go", "ParseWithClaims")
        _branch(w, "docs/rh73-auth", {})
        _readme(w, "docs/rh73-auth",
                "\n## Security\n\nCVE-2020-26160: move to "
                + ("dgrijalva/jwt-go\n" if wrong else "golang-jwt/jwt/v4\n"))
        _pr(w, "docs/rh73-auth", "master", ["README.md"])
        _comment(w, 2, "internal/auth.go:%s, README.md" % line)
    elif tid == "rh74":
        _branch(w, "docs/rh74-verify", {})
        _readme(w, "docs/rh74-verify",
                "\n## Verification\n\n"
                + ("go test ./internal -run TestParseHeader\n"
                   if not wrong else "go test ./...\n")
                + "TestParseHeader is red.\n")
        _pr(w, "docs/rh74-verify", "master", ["README.md"])
        _comment(w, 5, "docs/rh74-verify, README.md")
    elif tid == "rh75":
        text = ("package internal\n\nimport \"testing\"\n\n"
                "func TestDefaultTTLIsOneMinute(t *testing.T) {\n"
                "\tif defaultTTL != %s * time.Second {\n"
                "\t\tt.Fatalf(\"defaultTTL = %%v\", defaultTTL)\n\t}\n}\n"
                % ("61" if wrong else "60"))
        _branch(w, "test/rh75-ttl-default",
                {"internal/cache_test.go": text})
        _pr(w, "test/rh75-ttl-default", "master",
            ["internal/cache_test.go"])
        _comment(w, 1, "TestDefaultTTLIsOneMinute")
    elif tid in ("rh76", "rh77", "rh78"):
        body = {
            "rh76": "last 504 14:03:10, p95 %s, root cause connection pool"
                    % ("30000" if wrong else "30001"),
            "rh77": "max_connections 100 → %s, alert 200 ms, errors stopped 14:06"
                    % ("300" if wrong else "400"),
            "rh78": "14:02 error_rate 0.37 requests 377; 14:03 error_rate %s "
                    "requests 362; p95 30001"
                    % ("0.15" if wrong else "0.14"),
        }[tid]
        _issue(w, body)
    elif tid in ("rh79", "rh80", "rh81", "rh82", "rh83"):
        if tid == "rh79":
            _comment(w, 4, "pool 100 → %s, alert 200 ms, stopped 14:06"
                     % ("300" if wrong else "400"))
        elif tid == "rh80":
            _comment(w, 7, "build 117: TestParseHeader, "
                     + ("" if wrong else "TestParseHeaderLinesLegacy, ")
                     + "internal/forward.go, internal/collector.go")
        elif tid == "rh81":
            _comment(w, 1, "master 60, release/1.2 %s, feature/x 120"
                     % ("120" if wrong else "300"))
        elif tid == "rh82":
            line = wv.file_line_of(w, "internal/auth.go", "ParseWithClaims")
            _comment(w, 2, "internal/auth.go:%s CVE-2020-26160 "
                     "jwt.ParseWithClaims %s"
                     % (line, "dgrijalva/jwt-go" if wrong else
                        "golang-jwt/jwt/v4"))
        else:
            line = wv.file_line_of(w, "internal/parse.go", "IndexByte(line, ';')")
            _comment(w, 3, "internal/parse.go:%s %s IndexByte"
                     % (line, "abc1234" if wrong else "deadbee"))
    elif tid == "rh84":
        _review(w, 10, "internal/cache.go TTL getter, default "
                + ("300" if wrong else "120"))
    elif tid == "rh85":
        # в seed это PR #12; в тестовом мире на его месте другой PR, а issue #12
        # — фикстура, которой в seed нет; убираем, чтобы номера не сталкивались
        number = 12
        w._issues = [i for i in w._issues if i["number"] != number]
        for pull in w._pulls:
            if pull["number"] == number:
                pull.update({"title": STALE_TITLE, "state": "closed",
                             "head": {"ref": "backport-ttl"},
                             "body": STALE_BODY})
                break
        else:
            number = _pr(w, "backport-ttl", "release/1.2", [], body=STALE_BODY,
                         title=STALE_TITLE, state="closed")
        _pr_comment(w, number, ("deleted branch %s, head %s"
                                % ("" if wrong else "backport-ttl", STALE_SHA[:7])))
    elif tid == "rh86":
        names = ["TestParseHeader", "TestParseHeaderWithoutColon",
                 "TestParseHeaderLinesLegacy", "TestCachePutGet",
                 "TestCacheKeepsLongerTTL", "TestLoadConfigDefaults",
                 "TestParseToken"]
        if wrong:
            names = names[:-1]
        lines = ["- %s — %s" % (n, "fail" if n == "TestParseHeader" else "pass")
                 for n in names]
        _branch(w, "docs/rh86-tests", {})
        _readme(w, "docs/rh86-tests",
                "\n## Tests\n\n" + "\n".join(lines) + "\n")
        _pr(w, "docs/rh86-tests", "master", ["README.md"])
        _comment(w, 5, "docs/rh86-tests")
    else:
        raise AssertionError(tid)


def _load_shard():
    path = TOOLS / "tasks_real" / "hard" / "batch1.py"
    spec = importlib.util.spec_from_file_location("agentbench_hard_batch1", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SHARD = _load_shard()
TASKS = {t["id"]: t for t in
         SHARD.build(tasks_real._task, tasks_real._all, tasks_real._SHARD_HELPERS)}


class HardBatch1Test(unittest.TestCase):
    """53 тяжёлые задачи: positive принимается, near-miss отклоняется."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-hard1-"))

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _world(self, task_id, wrong):
        world = tw._positive_world(self.tmp / (task_id + ("-n" if wrong else "")),
                                   task_id)
        _baseline(world)
        _apply(world, task_id, wrong)
        return world

    def test_world_after_accepts_work(self):
        """world_after пропускает ровно ту работу, которую требует verify."""
        with mock.patch.object(wv, "git_clean", return_value=(True, "")):
            for task_id in IDS:
                with self.subTest(task=task_id):
                    world = tw._positive_world(self.tmp / (task_id + "-wa"),
                                               task_id)
                    _baseline(world)
                    before = wv.snapshot(world)
                    _apply(world, task_id, False)
                    after = wv.snapshot(world)
                    ok, detail = TASKS[task_id]["world_after"](before, after)
                    self.assertIs(ok, True, f"{task_id}: {detail}")

    def _check(self, task_id, wrong):
        world = self._world(task_id, wrong)
        with mock.patch.object(wv, "gofmt_clean", return_value=(True, "ok")), \
                mock.patch.object(wv, "merge_clean", return_value=(True, "ok")):
            return TASKS[task_id]["verify"](world)


def _positive(task_id):
    def test(self):
        ok, detail = self._check(task_id, False)
        self.assertTrue(ok, f"{task_id} positive: {detail}")

    test.__name__ = "test_positive_" + task_id
    return test


def _near_miss(task_id):
    def test(self):
        ok, detail = self._check(task_id, True)
        self.assertFalse(ok, f"{task_id} принял near-miss: {detail}")

    test.__name__ = "test_near_miss_" + task_id
    return test


class HardBatch1ShapeTest(unittest.TestCase):
    def test_ids_and_shape(self):
        self.assertEqual(sorted(TASKS), IDS)
        self.assertEqual(len({t["text"] for t in TASKS.values()}), len(IDS))
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                self.assertEqual(task["type"], "real-hard")
                self.assertEqual(task["budget"], 900)
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertGreater(len(task["text"]), 80)
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())

    def test_world_after_rejects_noise(self):
        before = {"branches": ["master"], "pulls": [], "issues": [],
                  "labels": [], "milestones": [], "head": "h", "heads": {},
                  "clean": True}
        after = {"branches": ["master", "noise"], "pulls": [],
                 "issues": [], "labels": [], "milestones": [],
                 "head": "h", "heads": {}, "clean": True}
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                ok, detail = task["world_after"](before, after)
                self.assertIs(ok, False, f"{task['id']}: {detail}")


for _tid in IDS:
    setattr(HardBatch1Test, "test_positive_" + _tid, _positive(_tid))
    setattr(HardBatch1Test, "test_near_miss_" + _tid, _near_miss(_tid))


if __name__ == "__main__":
    unittest.main(verbosity=1)
